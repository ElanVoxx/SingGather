#!/usr/bin/env bash
set -euo pipefail
umask 077
generated=
[[ $EUID == 0 ]] || { echo '请使用 root'; exit 1; }
if [[ ${1:-} == --enroll ]]; then
  role=2
  op=1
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
echo '1 完整安装   2 更新   3 完整卸载   4 重置管理密码'
read -rp '选择操作 [1，0 返回]: ' op
op=${op:-1}
if [[ $op == 0 ]]; then exec bash "$0"; fi
fi
if [[ -z ${SG_IMAGE:-} && ! -f $src/Dockerfile ]]; then SG_IMAGE=ghcr.io/elanvoxx/singboxgather:latest; fi
build(){
  if ! command -v docker >/dev/null; then
    apt-get update
    DEBIAN_FRONTEND=noninteractive apt-get install -y docker.io
    systemctl enable --now docker
  fi
  if [[ -n ${SG_IMAGE:-} ]]; then
    docker pull "$SG_IMAGE"
    docker tag "$SG_IMAGE" "$image"
  else
    docker build --pull -t "$image" "$src"
  fi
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
  docker run -d --name "$1" --restart unless-stopped --network host --security-opt no-new-privileges --cap-drop ALL --cap-add NET_BIND_SERVICE --env-file "$dir/settings" -v "$dir:/app/data" "$image" python "$service.py" || return 1
  sleep 3
  [[ $(docker inspect -f '{{.State.Running}}:{{.RestartCount}}' "$1") == true:0 ]] || return 1
  if [[ $service == agent ]]; then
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
case $op in
  1)
    [[ ! -f $dir/settings ]] || { echo '已安装，请使用更新'; exit 1; }
    build
    install -d -m700 "$dir"
    if [[ $role == 1 ]]; then
      read -rp '本机面板端口 [8090]: ' port
      port=${port:-8090}
      [[ $port =~ ^[1-9][0-9]{0,4}$ && $port -le 65535 ]] || exit 1
      password "$image"
      echo "PORT=$port" > "$dir/settings"
      echo "面板: http://127.0.0.1:$port"
    else
      if [[ ${1:-} != --enroll ]]; then
      read -rp '面板 HTTPS 地址: ' panel
      read -rsp 'Agent 令牌: ' token; echo
      fi
      [[ $panel == https://* && $token =~ ^[A-Za-z0-9_-]{43}$ ]] || exit 1
      printf 'PANEL=%s\nTOKEN=%s\n' "$panel" "$token" > "$dir/settings"
    fi
    launch "$name";;
  2)
    docker inspect "$name" >/dev/null
    if [[ -d $src/.git ]]; then git -C "$src" pull --ff-only; fi
    build
    docker stop "$name"
    docker rename "$name" "$name-old"
    if launch "$name"; then docker rm "$name-old"; else
      docker rm -f "$name" || true
      docker rename "$name-old" "$name"
      docker start "$name"
      exit 1
    fi;;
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

