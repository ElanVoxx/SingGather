#!/usr/bin/env bash
set -euo pipefail
umask 077
generated=
# Use the official stable image as a binary source, not a second daemon.
core_args=()
prepare_core(){
  local source=$image cid tmp version
  # Fresh installs use the tested core already bundled in the app image.
  if [[ -n ${1:-} ]]; then
    source="ghcr.io/sagernet/sing-box:$1"
    docker pull "$source"
  fi
  cid=$(docker create "$source" version)
  tmp=$(mktemp "$dir/.sb.XXXXXX")
  if ! docker cp "$cid:/usr/local/bin/sing-box" "$tmp"; then
    docker rm "$cid" >/dev/null; rm -f -- "$tmp"; return 1
  fi
  docker rm "$cid" >/dev/null
  chmod 755 "$tmp"
  version=$(docker run --rm -v "$tmp:/usr/local/bin/sing-box:ro" "$image" sing-box version | awk 'NR==1{print $3}')
  [[ -z ${1:-} || v$version == "$1" ]] || { echo '核心版本不匹配'; return 1; }
  [[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo '未取得官方稳定版本'; return 1; }
  mv -f -- "$tmp" "$dir/sing-box-$version"
  core_args=(-v "$dir/sing-box-$version:/usr/local/bin/sing-box:ro")
  echo "官方 sing-box $version 已就绪"
}

# Keep the installed core during application upgrades, even on older installations.
keep_core(){
  local tmp current mounted
  mounted=$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/usr/local/bin/sing-box"}}{{.Source}}{{end}}{{end}}' "$name")
  if [[ -n $mounted ]]; then
    [[ -f $mounted && -x $mounted ]] || { echo '现有核心文件不存在，请先选择 5 更新核心'; return 1; }
    core_args=(-v "$mounted:/usr/local/bin/sing-box:ro")
  else
    tmp=$(mktemp "$dir/.sb.XXXXXX")
    docker cp -L "$name:/usr/local/bin/sing-box" "$tmp"
    chmod 755 "$tmp"
    current=$(docker run --rm -v "$tmp:/usr/local/bin/sing-box:ro" "$image" sing-box version | awk 'NR==1{print $3}')
    [[ $current =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || return 1
    mv -f -- "$tmp" "$dir/sing-box-$current"
    core_args=(-v "$dir/sing-box-$current:/usr/local/bin/sing-box:ro")
  fi
  docker run --rm "${core_args[@]}" "$image" sing-box version
}

if [[ ${1:-} == --verify-core ]]; then
  dir=$(mktemp -d)
  image=sg
  prepare_core
  name=$(docker create "${core_args[@]}" "$image")
  before=${core_args[1]}
  core_args=()
  keep_core
  [[ ${core_args[1]} == "$before" ]]
  docker rm "$name" >/dev/null
  name=$(docker create "$image")
  keep_core
  docker rm "$name" >/dev/null
  docker run --rm "${core_args[@]}" "$image" python -m unittest test_app.Cases.test_local_apply test_app.Cases.test_routes
  exit 0
fi
[[ $EUID == 0 ]] || { echo '请使用 root'; exit 1; }
if [[ ${1:-} == --enroll ]]; then
  role=2
  op=1
  panel=${2:-}
  ticket=${3:-}
  [[ $panel =~ ^https://[a-zA-Z0-9.-]+(:[0-9]{1,5})?$ && $ticket =~ ^code=[A-Za-z0-9_-]{43}$ ]] || { echo '安装参数无效，请在面板重新生成命令'; exit 1; }
  [[ ! -f /opt/singboxgather/agent/settings ]] || { echo 'Agent 已存在，请通过 SSH 使用菜单更新'; exit 1; }
  SG_IMAGE=ghcr.io/elanvoxx/singboxgather:latest
else
  exec </dev/tty
  echo 'SingboxGather | 1 面板   2 Agent'
  read -rp '选择服务 [1，0 退出]: ' role
  role=${role:-1}
  [[ $role != 0 ]] || exit 0
fi
case $role in
  1) service=panel;; 2) service=agent;; *) exit 1;;
esac
name=sg-$service
dir=/opt/singboxgather/$service
image=singboxgather:local
src=$(cd -- "$(dirname -- "$0")" && pwd)
if [[ ${1:-} != --enroll ]]; then
  if [[ $role == 1 ]]; then
    echo '1 完整安装   2 更新面板及内置 Agent   3 完整卸载   4 重置管理密码   5 仅更新 sing-box'
  else
    echo '1 完整安装   2 更新 Agent   3 完整卸载   5 仅更新 sing-box'
  fi
  read -rp '选择操作 [1，0 返回]: ' op
  op=${op:-1}
  if [[ $op == 0 ]]; then exec bash "$0"; fi
fi
if [[ -z ${SG_IMAGE:-} && ! -f $src/Dockerfile ]]; then SG_IMAGE=ghcr.io/elanvoxx/singboxgather:latest; fi
build(){
  if ! command -v docker >/dev/null; then
    echo '正在安装 Docker；若 dpkg 正忙，将等待最多 300 秒。'
    apt-get update
    DEBIAN_FRONTEND=noninteractive apt-get -o DPkg::Lock::Timeout=300 install -y docker.io || {
      echo 'Docker 安装未完成，尚未兑换接入码。若提示锁被占用，请等待系统更新结束，不要删除锁文件。' >&2
      exit 1
    }
    systemctl enable --now docker
  fi
  if [[ -n ${SG_IMAGE:-} ]]; then
    docker pull "$SG_IMAGE"
    docker tag "$SG_IMAGE" "$image"
  else
    docker build --pull -t "$image" "$src"
  fi
  if command -v systemctl >/dev/null && systemctl cat docker.service >/dev/null 2>&1; then
    systemctl enable docker.service
  fi
}

pkg='' unit='' bin='' backup='' was_active=0
migrate_host(){
  local existing confirm path
  existing=$(docker ps -a --format '{{.Names}} {{.Image}}' | awk '$1=="sing-box" || $2 ~ /(^|\/)sing-box([:@]|$)/')
  if [[ -n $existing ]]; then
    printf '检测到其他 sing-box 容器，请先备份并手动迁移，未移除：\n%s\n' "$existing"
    return 1
  fi
  if command -v dpkg-query >/dev/null; then
    for path in sing-box sing-box-beta; do
      if [[ $(dpkg-query -W -f='${Status}' "$path" 2>/dev/null || true) == 'install ok installed' ]]; then pkg=$path; break; fi
    done
  fi
  if command -v systemctl >/dev/null; then
    unit=$(systemctl show sing-box.service -p FragmentPath --value 2>/dev/null || true)
  fi
  bin=$(command -v sing-box || true)
  if [[ -n $bin && -z $unit ]] && command -v pgrep >/dev/null && pgrep -x sing-box >/dev/null; then
    echo '检测到非标准运行中的 sing-box，请先手动停止并备份'; return 1
  fi
  if [[ -z $bin && -z $unit && -z $pkg ]]; then echo '未检测到宿主机 sing-box'; return; fi
  printf '检测到已有 sing-box：包=%s 服务=%s 程序=%s\n' "$pkg" "$unit" "$bin"
  case $bin in ''|/usr/bin/sing-box|/usr/local/bin/sing-box) ;; *) echo '非标准安装，请先手动迁移'; return 1;; esac
  case $unit in ''|/etc/systemd/system/sing-box.service|/lib/systemd/system/sing-box.service|/usr/lib/systemd/system/sing-box.service) ;; *) echo '自定义服务，请先手动迁移'; return 1;; esac
  if [[ -z $pkg && -n $bin ]] && ! "$bin" version | grep -q '^sing-box version '; then echo '无法确认程序来源'; return 1; fi
  echo '将备份标准配置并卸载旧服务，现有连接会中断。旧线路不会自动导入。'
  read -rp '确认接管请输入 MIGRATE，其他输入取消: ' confirm </dev/tty
  [[ $confirm == MIGRATE ]] || { echo '已取消，未更改旧服务'; return 1; }
  backup=$(mktemp -d /root/sg-backup-XXXXXXXX)
  echo "旧配置备份：$backup"
  for path in /etc/sing-box /var/lib/sing-box /etc/systemd/system/sing-box.service.d "$unit" "$bin"; do
    if [[ -n $path && -e $path ]]; then cp -a --parents -- "$path" "$backup/"; fi
  done
  if [[ -n $unit ]] && systemctl is-active --quiet sing-box.service; then
    systemctl stop sing-box.service
    was_active=1
  fi
}
finish_migration(){
  local path
  [[ -n $backup ]] || return 0
  if [[ -n $unit ]]; then systemctl disable sing-box.service; fi
  if [[ -n $pkg ]]; then dpkg --purge "$pkg"; fi
  if [[ -n $bin && -e $bin ]]; then mv -- "$bin" "$backup/original-binary"; fi
  if [[ -n $unit && -e $unit ]]; then mv -- "$unit" "$backup/original-unit"; fi
  for path in /etc/sing-box /var/lib/sing-box /etc/systemd/system/sing-box.service.d; do
    if [[ -e $path ]]; then mv -- "$path" "$backup/remaining-${path//\//_}"; fi
  done
  if [[ -n $unit ]]; then systemctl daemon-reload; fi
}

password(){
  read -rsp '新管理密码 (至少 12 位，回车随机生成): ' pass; echo
  if [[ -z $pass ]]; then
    pass=$(od -An -N18 -tx1 /dev/urandom | tr -d ' \n')
    generated=$pass
  else
    read -rsp '重复密码: ' check; echo
    [[ $pass == "$check" ]] || { echo '密码不一致'; exit 1; }
  fi
  printf '%s\n' "$pass" | docker run --rm -i -v "$dir:/app/data" "$1" python panel.py password
}
launch(){
  docker run -d --name "$1" --restart always "${core_args[@]}" --network host --security-opt no-new-privileges --cap-drop ALL --cap-add NET_BIND_SERVICE --env-file "$dir/settings" -v "$dir:/app/data" "$image" python "$service.py" || return 1
  sleep 3
  [[ $(docker inspect -f '{{.State.Running}}:{{.RestartCount}}' "$1") == true:0 ]] || return 1
  if [[ $service == panel ]]; then
    docker exec "$1" python -c 'import os,urllib.request; urllib.request.build_opener(urllib.request.ProxyHandler({})).open("http://127.0.0.1:"+os.environ["PORT"]+"/healthz",timeout=5).close()' || return 1
  else
    echo '正在等待面板确认首次同步…'
    for ((i=0; i<20; i++)); do
      if docker exec "$1" sh -c 'test -f /tmp/sg-synced'; then
        echo '面板已确认心跳，Agent 已应用配置'
        return 0
      fi
      sleep 2
    done
    echo '未确认同步，请检查以下日志（403：检查绑定或反代；证书/DNS 错误：检查面板域名）' >&2
    docker logs --tail 12 "$1" >&2 || true
    return 1
  fi
}
replace_service(){
  local backup_name="$name-old" candidate="$name-next" old_id
  old_id=$(docker inspect -f '{{.Id}}' "$name")
  if docker container inspect "$backup_name" >/dev/null 2>&1 || docker container inspect "$candidate" >/dev/null 2>&1; then
    echo "已有未完成的更新，请先检查 $backup_name 和 $candidate，原服务未停止。" >&2
    return 1
  fi
  # Reserve the backup name before stopping the working container.
  docker rename "$old_id" "$backup_name"
  if ! docker stop "$old_id"; then
    docker rename "$old_id" "$name"
    return 1
  fi
  if launch "$candidate" && docker rename "$candidate" "$name"; then
    docker rm "$old_id"
    return 0
  fi
  echo '新容器未就绪，正在恢复旧容器' >&2
  docker rm -f "$candidate" >/dev/null 2>&1 || true
  docker rename "$old_id" "$name"
  docker start "$old_id"
  return 1
}

case $op in
  1)
    [[ ! -f $dir/settings ]] || { echo '已安装，请使用更新'; exit 1; }
    build
    if docker container inspect "$name" >/dev/null 2>&1; then
      echo "同名容器 $name 已存在，未修改现有服务。"; exit 1
    fi
    install -d -m700 "$dir"
    prepare_core
    if [[ $role == 1 ]]; then
      read -rp '本机面板端口 [8090]: ' port
      port=${port:-8090}
      [[ $port =~ ^[1-9][0-9]{0,4}$ && $port -le 65535 ]] || exit 1
      password "$image"
      echo "PORT=$port" > "$dir/settings"
      echo "面板: http://127.0.0.1:$port"
    else
      if [[ ${1:-} == --enroll ]]; then
        # Only redeem after Docker and the core are ready, before stopping any host service.
        token=$(curl -fsS --max-time 20 --data "$ticket" "$panel/install") || {
          echo '接入码兑换失败，请检查面板连接；如已过期或使用过，请重新生成安装命令。' >&2
          exit 1
        }
        [[ $token =~ ^[A-Za-z0-9_-]{43}$ ]] || { echo '面板返回非令牌数据，已拒绝'; exit 1; }
      else
        read -rp '面板 HTTPS 地址: ' panel
        read -rsp 'Agent 令牌: ' token; echo
      fi
      [[ $panel == https://* && $token =~ ^[A-Za-z0-9_-]{43}$ ]] || exit 1
    fi
    if [[ $role == 2 ]]; then
      migrate_host
      printf 'PANEL=%s\nTOKEN=%s\n' "$panel" "$token" > "$dir/settings"
      if ! launch "$name"; then
        if [[ $was_active == 1 ]]; then
          docker update --restart=no "$name" || true
          docker stop "$name" || true
          systemctl start sing-box.service
          echo '同步失败，已尝试恢复原服务，请检查 sg-agent 日志。'
        fi
        exit 1
      fi
      finish_migration
    else
      launch "$name"
    fi;;
  2|5)
    docker inspect "$name" >/dev/null
    if [[ $op == 5 ]]; then
      image=$(docker inspect -f '{{.Image}}' "$name")
      read -rp '输入确认要安装的稳定核心版本（如 1.14.9，回车取消）: ' requested
      [[ -n $requested ]] || exit 0
      [[ $requested =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo '版本号无效'; exit 1; }
      prepare_core "v$requested"
      config=live.json
      if [[ $role == 1 ]]; then config=local/live.json; fi
      if [[ -f $dir/$config ]]; then
        docker run --rm --network host "${core_args[@]}" -v "$dir:/app/data:ro" "$image" sing-box check -c "/app/data/$config"
      fi
    else
      if [[ -d $src/.git ]]; then git -C "$src" pull --ff-only; fi
      build
      keep_core
    fi
    replace_service;;
  3)
    read -rp "永久删除 $name 容器和 $dir 数据？输入 DELETE: " yes
    [[ $yes == DELETE ]] || exit 1
    docker info >/dev/null
    if docker inspect "$name" >/dev/null 2>&1; then docker rm -f "$name"; fi
    [[ ! -L /opt/singboxgather && ! -L $dir ]] || exit 1
    rm -rf -- "$dir"
    docker image rm "$image" 2>/dev/null || true;;
  4)
    [[ $role == 1 ]] || { echo '仅面板支持'; exit 1; }
    password "$(docker inspect -f '{{.Image}}' "$name")"
    docker restart "$name";;
  *) exit 1;;
esac
if [[ -n ${generated:-} ]]; then printf '随机管理密码（仅显示一次，请保存）：%s\n' "$generated"; fi
echo '完成'

