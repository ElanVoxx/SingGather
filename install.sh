#!/usr/bin/env bash
set -euo pipefail
umask 077
[[ $EUID == 0 ]] || { echo '请使用 root'; exit 1; }
exec </dev/tty
echo 'SingboxGather | 1 面板   2 Agent'
read -rp '选择服务: ' role
case $role in
  1) service=panel;; 2) service=agent;; *) exit 1;;
esac
name=sg-$service
dir=/opt/singboxgather/$service
image=singboxgather:local
src=$(cd -- "$(dirname -- "$0")" && pwd)
echo '1 完整安装   2 更新   3 完整卸载   4 重置管理密码'
read -rp '选择操作: ' op
build(){
  if ! command -v docker >/dev/null; then
    apt-get update
    apt-get install -y docker.io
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
  read -rsp '新管理密码 (至少 12 位): ' pass; echo
  read -rsp '重复密码: ' check; echo
  [[ $pass == "$check" ]] || { echo '密码不一致'; exit 1; }
  printf '%s\n' "$pass" | docker run --rm -i -v "$dir:/app/data" "$1" python panel.py password
}
launch(){
  docker run -d --name "$1" --restart unless-stopped --network host --security-opt no-new-privileges --cap-drop ALL --cap-add NET_BIND_SERVICE --env-file "$dir/settings" -v "$dir:/app/data" "$image" python "$service.py" || return 1
  sleep 3
  [[ $(docker inspect -f '{{.State.Running}}:{{.RestartCount}}' "$1") == true:0 ]]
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
      read -rp '面板 HTTPS 地址: ' panel
      read -rsp 'Agent 令牌: ' token; echo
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
echo '完成'

