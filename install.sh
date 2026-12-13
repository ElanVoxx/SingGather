#!/usr/bin/env bash
set -euo pipefail
umask 077
base_dir=/opt/singgather
if [[ -d /opt/singboxgather ]];then
  [[ ! -e /opt/singgather ]] || { echo '检测到两套数据目录，请先核对安装路径';exit 1; }
  base_dir=/opt/singboxgather
fi
[[ ! -L $base_dir ]] || { echo '安装目录不能是符号链接';exit 1; }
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
  [[ ! -f $base_dir/agent/settings ]] || { echo 'Agent 已存在，请通过 SSH 使用菜单更新'; exit 1; }
  SG_IMAGE=ghcr.io/elanvoxx/singgather:v1.0.0
else
  exec </dev/tty
  echo 'SingGather · 星聚 | 1 面板   2 Agent'
  read -rp '选择服务 [1，0 退出]: ' role
  role=${role:-1}
  [[ $role != 0 ]] || exit 0
fi
case $role in
  1) service=panel;; 2) service=agent;; *) exit 1;;
esac
name=sg-$service
dir=$base_dir/$service
image=singgather:local
src=$(cd -- "$(dirname -- "$0")" && pwd)
if [[ ${1:-} != --enroll ]]; then
  if [[ $role == 1 ]]; then
    echo '1 完整安装   2 更新面板及内置 Agent   3 完整卸载   4 重置管理密码   5 仅更新 sing-box   6 备份   7 恢复'
  else
    echo '1 安装 Agent   2 更新 Agent   3 卸载 Agent'
  fi
  read -rp '选择操作 [1，0 返回]: ' op
  op=${op:-1}
  if [[ $op == 0 ]]; then exec bash "$0"; fi
fi
if [[ -z ${SG_IMAGE:-} && ! -f $src/Dockerfile ]]; then SG_IMAGE=ghcr.io/elanvoxx/singgather:v1.0.0; fi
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
    if ! docker pull "$SG_IMAGE"; then
      [[ $SG_IMAGE == ghcr.io/elanvoxx/singgather:v1.0.0 && $(uname -m) == x86_64 ]] || return 1
      local tmpdir archive=singgather-linux-amd64.tar.gz source=https://github.com/ElanVoxx/SingboxGather/releases/download/v1.0.0
      tmpdir=$(mktemp -d)
      echo '镜像仓库不可用，改用相同版本的 GitHub Release 离线镜像。'
      (cd "$tmpdir" && curl -fLsS --retry 3 "$source/SHA256SUMS" -o SHA256SUMS &&
        curl -fLsS --retry 3 "$source/$archive" -o "$archive" &&
        sha256sum --check --ignore-missing SHA256SUMS && docker load -i "$archive") || return 1
      rm -f -- "$tmpdir/$archive" "$tmpdir/SHA256SUMS"; rmdir "$tmpdir"
    fi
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
  existing=''
  if command -v docker >/dev/null; then
    existing=$(docker ps -a --format '{{.Names}} {{.Image}}' | awk '$1=="sing-box" || $2 ~ /(^|\/)sing-box([:@]|$)/')
  fi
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

# The native Agent runs sing-box as an unprivileged child. No Docker socket,
# package installation, remote update endpoint, or root service commands.
# Host only. Never mount the Docker socket or grant the Agent NET_ADMIN.
setup_ufw(){
  local unit=/etc/systemd/system/sg-ufw helper=/usr/local/lib/sg-ufw scope=$1
  if [[ ${SG_UFW:-auto} == off ]]; then remove_ufw "$scope"; return 0; fi
  if [[ ! -x /usr/sbin/ufw || ! -x /usr/bin/python3 || ! -d /run/systemd/system ]] || ! command -v ss >/dev/null ||
     systemctl is-active --quiet firewalld.service nftables.service netfilter-persistent.service ||
     ! LC_ALL=C /usr/sbin/ufw status | grep -x 'Status: active' >/dev/null; then
    if [[ -f /etc/sg-ufw/$scope && -f $helper ]]; then
      systemctl disable --now sg-ufw.timer
      echo '已有联动已暂停，未更改防火墙规则。'
    fi
    echo '未使用独立 UFW 或缺少依赖，跳过端口联动。'; return 0
  fi
  [[ -d /usr/local/lib ]] || install -d -m755 /usr/local/lib
  install -d -m700 /etc/sg-ufw
  cat > "$helper.new" <<'PYUFW'
#!/usr/bin/python3 -I
import json, os, re, stat, subprocess
from pathlib import Path

ROOT = Path("/etc/sg-ufw")
BASE = Path("/opt/singboxgather") if Path("/opt/singboxgather").is_dir() else Path("/opt/singgather")
SOURCES = {
    "panel": BASE / "panel/local",
    "agent": Path("/var/lib/sg-agent"),
}
TAG = "SingboxGather-auto"


def run(*args):
    return subprocess.check_output(
        args,
        text=True,
        timeout=20,
        env={"LC_ALL": "C", "PATH": "/usr/sbin:/usr/bin:/sbin:/bin"},
    )


def read_ports(folder):
    if not folder.exists() or (folder / "paused").exists():
        return set()
    if folder.resolve() != folder:
        raise ValueError("unexpected symlink")
    try:
        fd = os.open(folder / "live.json", os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    except FileNotFoundError:
        return set()
    with os.fdopen(fd, "rb") as f:
        if not stat.S_ISREG(os.fstat(fd).st_mode):
            raise ValueError("not a regular file")
        raw = f.read(4194305)
        if len(raw) > 4194304:
            raise ValueError("config too large")
        ins = json.loads(raw)["inbounds"]
    if not isinstance(ins, list):
        raise ValueError("invalid inbounds")
    ports = set()
    for row in ins:
        port = row["listen_port"]
        if (
            type(port) is not int
            or not 1 <= port <= 65535
            or row["type"] not in ("vless", "shadowsocks")
        ):
            raise ValueError("invalid listener")
        ports.add(port)
    return ports


def managed_pid(pid, port, configured):
    # Match both the executable and the actual configuration directory, including bind mounts.
    proc = Path('/proc') / pid
    try:
        args = (proc / 'cmdline').read_bytes().split(b'\0')
        if args[1:3] != [b'run',b'-c'] or len(args)<4: return False
        path = Path(os.fsdecode(args[3]))
        if path.name not in ('new.json','live.json'): return False
        base = proc / 'root' if path.is_absolute() else proc / 'cwd'
        directory = base / str(path.parent).lstrip('/')
        for scope, ports in configured.items():
            if port not in ports or not directory.samefile(SOURCES[scope]): continue
            binary = BASE/'native/bin/sing-box' if scope=='agent' else proc/'root/usr/local/bin/sing-box'
            if (proc/'exe').samefile(binary): return True
    except OSError: pass
    return False


def listeners(text,configured):
    active, blocked = set(), {22, 8090}
    for line in text.splitlines():
        fields = line.split(None, 6)
        if len(fields) < 6:
            continue
        port = fields[4].rsplit(":", 1)[-1]
        if not port.isdecimal():
            continue
        names = set(re.findall(r'\("([^"]+)"', fields[6] if len(fields) > 6 else ""))
        pids = re.findall(r"pid=(\d+)",line)
        if names == {"sing-box"} and pids and all(managed_pid(pid,int(port),configured) for pid in pids):
            if fields[0] == "tcp":
                active.add(int(port))
        else:
            blocked.add(int(port))
    return active, blocked


def plan(status, wanted, active, blocked):
    owned, manual, foreign = set(), set(), set()
    for line in status.splitlines():
        rule, _, comment = line.partition("#")
        rule = rule.strip()
        if not re.match(r"^\d", rule):
            continue
        port = int(re.match(r"\d+", rule)[0])
        if comment.strip() == TAG and re.fullmatch(
            r"\d+(?: \(v6\))?\s+ALLOW(?: IN)?\s+Anywhere(?: \(v6\))?\s*", rule
        ):
            owned.add(port)
        else:
            for start, end in re.findall(
                r"(\d+)(?::(\d+))?", rule.split()[0].split("/")[0]
            ):
                manual.update(
                    p for p in wanted | owned if int(start) <= p <= int(end or start)
                )
            manual.add(port)
            if re.fullmatch(r"\d+(?: \(v6\))?\s+ALLOW(?: IN)?\s+Anywhere(?: \(v6\))?", rule):
                foreign.add(port)
    needed = (wanted & active) - blocked
    return (
        sorted(needed - owned - manual),
        sorted(owned - needed - foreign),
        sorted(wanted & (blocked | manual)),
    )


def standalone():
    if not Path('/usr/sbin/ufw').is_file(): return False
    check=subprocess.run(['systemctl','is-active','--quiet','firewalld.service','nftables.service','netfilter-persistent.service'],timeout=5)
    return check.returncode in (3,4)


def main():
    if not standalone():return
    status = run("/usr/sbin/ufw", "status")
    if status.startswith("Status: inactive"):
        if not any((ROOT / s).exists() for s in SOURCES):
            raise RuntimeError(
                "UFW inactive: check remaining SingboxGather-auto rules before enabling"
            )
        return
    if not status.startswith("Status: active"):
        raise ValueError("unexpected UFW status")
    wanted = set()
    configured = {}
    for scope, folder in SOURCES.items():
        if (ROOT / scope).is_file():
            configured[scope]=read_ports(folder)
            wanted.update(configured[scope])
    if not wanted and TAG not in status:
        return
    active, blocked = listeners(run("ss", "-H", "-lntup"),configured)
    # Do not close the previous rule during a short core restart or rollback.
    missing = wanted - active - blocked
    for p in (ROOT / "panel", ROOT / "agent"):
        if p.exists():
            blocked.update(int(x) for x in p.read_text().split() if x.isdecimal())
    add, remove, skip = plan(status, wanted, active, blocked)
    remove = [p for p in remove if p not in missing]
    notice = ROOT / "skipped"
    if not notice.exists() or notice.read_text() != str(skip):
        if skip:
            print("Protected or manually managed ports:", skip)
        notice.write_text(str(skip))
    # Remove stale access even if a different new rule fails.
    for port in remove:
        print("UFW delete", port, run("/usr/sbin/ufw", "delete", "allow", str(port)))
    for port in add:
        print(
            "UFW allow", port, run("/usr/sbin/ufw", "allow", str(port), "comment", TAG)
        )


if __name__ == "__main__":
    main()
PYUFW
  chmod 755 "$helper.new"
  mv -f "$helper.new" "$helper"
  cat > "$unit.service" <<'SGSERVICE'
[Unit]
Description=SingGather local UFW reconciliation
After=ufw.service
[Service]
Type=oneshot
ExecStart=/usr/local/lib/sg-ufw
UMask=0077
NoNewPrivileges=yes
PrivateTmp=yes
ProtectHome=yes
TimeoutStartSec=120
SGSERVICE
  cat > "$unit.timer" <<'SGTIMER'
[Unit]
Description=Sync SingboxGather listener rules
[Timer]
OnActiveSec=2s
OnUnitInactiveSec=20s
AccuracySec=2s
[Install]
WantedBy=timers.target
SGTIMER
  chmod 644 "$unit.service" "$unit.timer"
  if [[ $scope == panel ]]; then
    sed -n 's/^PORT=\([0-9]*\)$/\1/p' $base_dir/panel/settings > /etc/sg-ufw/panel
  else
    touch /etc/sg-ufw/agent
  fi
  systemctl daemon-reload
  systemctl enable --now sg-ufw.timer
  echo 'UFW 端口联动已配置，查看日志：journalctl -u sg-ufw.service -n 20'
}
remove_ufw(){
  [[ -f /etc/sg-ufw/$1 ]] || return 0
  rm -f -- "/etc/sg-ufw/$1"
  systemctl restart sg-ufw.service || { echo 'UFW 清理未完成，保留定时重试'; return 0; }
  if [[ ! -f /etc/sg-ufw/panel && ! -f /etc/sg-ufw/agent ]]; then
    systemctl disable --now sg-ufw.timer
    rm -f -- /etc/sg-ufw/skipped /usr/local/lib/sg-ufw /etc/systemd/system/sg-ufw.{service,timer}
    systemctl daemon-reload
  fi
}

native_agent(){
  local home=$base_dir/native service=sg-agent.service unitfile=/etc/systemd/system/sg-agent.service
  local legacy=$base_dir/agent arch stage mode=$op
  [[ -d /run/systemd/system ]] || { echo '原生 Agent 需要 systemd（推荐 Debian 13）'; return 1; }
  [[ ! -L $base_dir && ! -L $home && ! -L $unitfile ]] || return 1
  if [[ -e $unitfile ]] && ! grep -q '^# SingboxGather native$' "$unitfile"; then echo '已存在其他同名服务，未修改'; return 1; fi
  if [[ $mode == 3 ]]; then
    [[ -f $unitfile ]] || { echo '未安装原生 Agent'; return 1; }
    read -rp '永久移除原生 Agent、专用核心及本机配置？输入 DELETE: ' yes
    [[ $yes == DELETE ]] || return 1
    systemctl disable --now "$service"
    rm -f -- "$unitfile"
    systemctl daemon-reload
    rm -rf -- "${base_dir:?}/native" /var/lib/sg-agent
    echo '已移除原生 Agent，未修改 Docker 或其他服务';return
  fi
  case $(uname -m) in x86_64) arch=amd64;; aarch64|arm64) arch=arm64;; *) echo '不支持的架构';return 1;; esac
  for tool in curl sha256sum tar; do command -v "$tool" >/dev/null || { echo "请先安装 $tool";return 1; };done
  stage=$(mktemp -d)
  # Use a global for the EXIT trap, even after this function returns.
  SG_STAGE=$stage
  trap 'rm -rf -- "${SG_STAGE:?}"' EXIT
  if [[ $mode == 2 && ! -f $unitfile && -f $legacy/settings ]]; then mode=6; fi
  if [[ $mode == 2 ]]; then
    [[ -f $unitfile && -f $home/settings ]] || { echo '尚未安装 Agent，请选择安装'; return 1; }
    local file=sg-agent
    fetch_native_agent
    install -m755 "$stage/$file" "$home/bin/$file.next"
    cp -p "$home/bin/$file" "$home/bin/$file.prev"
    mv -f "$home/bin/$file.next" "$home/bin/$file"
    if systemctl restart "$service" && wait_native; then echo '更新成功';return;fi
    mv -f "$home/bin/$file.prev" "$home/bin/$file"
    systemctl restart "$service"; echo '未确认同步，已回退原程序';return 1
  fi
  [[ $mode == 1 || $mode == 6 ]] || return 1
  [[ ! -e $unitfile && ! -e $home && ! -e /var/lib/sg-agent ]] || { echo '已有原生安装或残留目录，请检查后重试';return 1; }
  if [[ $mode == 6 ]]; then
    [[ -f $legacy/settings ]] && docker inspect sg-agent >/dev/null || { echo '未找到旧 Docker Agent'; return 1; }
    [[ $(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/app/data"}}{{.Source}}{{end}}{{end}}' sg-agent) == "$legacy" ]] || { echo '非标准挂载，停止迁移';return 1; }
    read -rp '将保留旧容器和原配置，切换时短暂断流。输入 MIGRATE: ' yes
    [[ $yes == MIGRATE ]] || return 1
    panel=$(sed -n 's/^PANEL=//p' "$legacy/settings")
    token=$(sed -n 's/^TOKEN=//p' "$legacy/settings")
    [[ $panel == https://* && $token =~ ^[A-Za-z0-9_-]{43}$ ]] || return 1
    local original
    original=$(docker inspect -f '{{.HostConfig.RestartPolicy.Name}}' sg-agent)
    local current
    current=$(docker exec sg-agent sing-box version | awk 'NR==1{print $3}')
    [[ $current =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || return 1
    fetch_native_core "$current"
  else
    [[ ! -f $legacy/settings ]] || { echo '检测到 Docker Agent，请选择更新进行迁移';return 1; }
    [[ -n ${ticket:-} ]] || { echo '首次安装请使用面板生成的接入命令。';return 1; }
    fetch_native_core 1.14.9
  fi
  fetch_native_agent
  if ! id sg-agent >/dev/null 2>&1; then
    useradd -r -U -s /usr/sbin/nologin -d /var/lib/sg-agent sg-agent
  fi
  [[ $(id -u sg-agent) != 0 && $(id -gn sg-agent) == sg-agent ]] || return 1
  if [[ -d $base_dir ]] && ! runuser -u sg-agent -- test -x $base_dir;then
    echo 'sg-agent 无法进入安装目录，请先检查目录权限'; return 1
  fi
  if [[ $mode == 1 ]]; then
    token=$(curl -fsS --max-time 20 --data "$ticket" "$panel/install") || { echo '无法兑换凭证，请检查域名或重新生成';return 1; }
    [[ $token =~ ^[A-Za-z0-9_-]{43}$ ]] || return 1
    migrate_host
  fi
  if [[ ! -d $base_dir ]]; then install -d -m755 $base_dir; fi
  install -d -m755 "$home" "$home/bin"
  install -m755 "$stage/sing-box" "$stage/sg-agent" "$home/bin/"
  install -d -m700 -o sg-agent -g sg-agent /var/lib/sg-agent
  printf 'PANEL=%s\nTOKEN=%s\n' "$panel" "$token" > "$home/settings"
  cat > "$unitfile" <<UNIT
# SingboxGather native
[Unit]
Description=SingGather native Agent
After=network-online.target
Wants=network-online.target
[Service]
User=sg-agent
Group=sg-agent
EnvironmentFile=$base_dir/native/settings
ExecStart=$base_dir/native/bin/sg-agent
WorkingDirectory=/var/lib/sg-agent
StateDirectory=sg-agent
StateDirectoryMode=0700
RuntimeDirectory=sg-agent
RuntimeDirectoryMode=0700
UMask=0077
Restart=always
RestartSec=5
TimeoutStopSec=35
KillMode=mixed
NoNewPrivileges=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectSystem=strict
ProtectHome=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
AmbientCapabilities=CAP_NET_BIND_SERVICE
[Install]
WantedBy=multi-user.target
UNIT
  chmod 644 "$unitfile"
  systemctl daemon-reload
  if [[ $mode == 6 ]]; then
    for file in live.json paused;do
      if [[ -f $legacy/$file ]];then install -o sg-agent -g sg-agent -m600 "$legacy/$file" "/var/lib/sg-agent/$file";fi
    done
    docker update --restart=no sg-agent >/dev/null
    if ! docker stop sg-agent;then
      docker update --restart="$original" sg-agent >/dev/null
      return 1
    fi
  fi
  if systemctl enable --now "$service" && wait_native; then
    if [[ $mode == 1 ]]; then finish_migration;fi
    echo '原生 Agent 已上线。查看日志：journalctl -u sg-agent -n 50';return
  fi
  journalctl -u sg-agent -n 10 --no-pager || true
  if [[ $mode == 6 ]]; then
    systemctl disable --now "$service"
    docker update --restart="$original" sg-agent >/dev/null
    docker start sg-agent
    echo '迁移失败，已恢复旧容器。原生服务已停用，请检查后用 3 清理原生安装。'
  elif [[ $was_active == 1 ]]; then
    systemctl disable --now "$service"
    systemctl start sing-box.service
  else
    echo '尚未确认同步。请检查 HTTPS /agent/ws 与 journalctl -u sg-agent。'
  fi
  return 1
}
wait_native(){
  for ((i=0;i<30;i++));do
    if systemctl is-active --quiet sg-agent && [[ -f /run/sg-agent/ready ]];then return 0;fi
    sleep 2
  done
  return 1
}
fetch_native_agent(){
  local base=https://github.com/ElanVoxx/SingboxGather/releases/download/v1.0.0 file=sg-agent-linux-$arch
  curl -fsSL --retry 3 "$base/$file" -o "$stage/sg-agent"
  curl -fsSL --retry 3 "$base/SHA256SUMS" -o "$stage/checksums"
  local sum
  sum=$(awk -v f="$file" '$2==f {print $1}' "$stage/checksums")
  [[ $sum =~ ^[0-9a-f]{64}$ ]] || return 1
  printf '%s  %s\n' "$sum" "$stage/sg-agent" | sha256sum -c -
}
fetch_native_core(){
  local version=$1 sum file=sing-box-$1-linux-$arch
  case $version-$arch in
    1.14.9-amd64) sum=24cadd90f6907ea0c5786a7dd61a3bfc1aa6b6fd0c4455fcf8737b57f6018f33;;
    1.14.9-arm64) sum=4b5430e10694163a03abe0781213a4e1d9120394c21b65edcd6337d1b3a0d505;;
    *) read -rp '输入该架构官方 .tar.gz 的 SHA256 校验值: ' sum </dev/tty;;
  esac
  [[ $sum =~ ^[0-9a-f]{64}$ ]] || return 1
  curl -fsSL --retry 3 "https://github.com/SagerNet/sing-box/releases/download/v$version/$file.tar.gz" -o "$stage/core.tgz"
  printf '%s  %s\n' "$sum" "$stage/core.tgz" | sha256sum -c -
  tar -xOzf "$stage/core.tgz" "$file/sing-box" > "$stage/sing-box"
  chmod 755 "$stage/sing-box"
  [[ $("$stage/sing-box" version | awk 'NR==1{print $3}') == "$version" ]] || return 1
}

if [[ $role == 2 ]]; then
  case $op in
    1)
      if [[ ${1:-} != --enroll ]]; then
        echo '请从面板「服务器」复制一次性安装命令，粘贴后将只读取面板地址和接入码。'
        IFS= read -rs -p '安装命令（回车取消）：' enrollment; echo
        [[ -n $enrollment ]] || exit 0
        pattern='--enroll (https://[a-zA-Z0-9.-]+(:[0-9]{1,5})?) (code=[A-Za-z0-9_-]{43})[)]?$'
        [[ $enrollment =~ $pattern ]] || { echo '无法识别安装命令，请从面板重新复制';exit 1; }
        panel=${BASH_REMATCH[1]}
        ticket=${BASH_REMATCH[3]}
        unset enrollment
      fi;;
    2|3) ;;
    *) echo '请选择安装、更新或卸载'; exit 1;;
  esac
  native_agent
  if [[ $op == 3 ]]; then remove_ufw agent; else setup_ufw agent; fi
  exit 0
fi

# PostgreSQL is reachable only through the private Unix socket mount.
database(){
  local db=$base_dir/postgres
  install -d -m700 "$db"
  if [[ ! -d $db/socket ]];then install -d -m700 "$db/socket";fi
  if [[ ! -s $db/env ]];then
    printf 'POSTGRES_USER=sgcontrol\nPOSTGRES_DB=sgcontrol\nPOSTGRES_PASSWORD=%s\n' "$(od -An -N32 -tx1 /dev/urandom | tr -d ' \n')" > "$db/env"
  fi
  if docker inspect sg-postgres >/dev/null 2>&1;then
    [[ $(docker inspect -f '{{index .Config.Labels "sg.managed"}}' sg-postgres) == postgres ]] || { echo '已有同名非本项目数据库';return 1; }
    docker start sg-postgres >/dev/null
  else
    docker run -d --restart always --name sg-postgres --label sg.managed=postgres --network none \
      --env-file "$db/env" -v "$db/data:/var/lib/postgresql/data" -v "$db/socket:/var/run/postgresql" postgres:17-alpine
  fi
  for ((i=0;i<45;i++)); do
    if docker exec sg-postgres pg_isready -U sgcontrol -d sgcontrol -q;then return 0;fi
    sleep 1
  done
  echo 'PostgreSQL 未就绪，未切换面板';return 1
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
  local database_name=sgcontrol
  if [[ -f $dir/db-name ]];then database_name=$(cat "$dir/db-name");fi
  [[ $database_name =~ ^sgcontrol(_[a-zA-Z0-9]{8})?$ ]] || return 1
  docker run -d --name "$1" --restart always "${core_args[@]}" --network host \
    --security-opt no-new-privileges --cap-drop ALL --cap-add NET_BIND_SERVICE \
    --env-file "$dir/settings" -e "DATABASE_URL=host=/sg-db user=sgcontrol dbname=$database_name sslmode=disable" \
    -v $base_dir/postgres/socket:/sg-db:ro -v "$dir:/app/data" "$image" || return 1
  for ((i=0;i<25;i++));do
    if docker exec "$1" python -c 'import os,urllib.request; urllib.request.build_opener(urllib.request.ProxyHandler({})).open("http://127.0.0.1:"+os.environ["PORT"]+"/healthz",timeout=4).close()' 2>/dev/null; then return 0;fi
    sleep 2
  done
  docker logs --tail 12 "$1" >&2 || true
  return 1
}
replace_service(){
  local backup_name="$name-old" candidate="$name-next" old_id
  old_id=$(docker inspect -f '{{.Id}}' "$name")
  if docker container inspect "$backup_name" >/dev/null 2>&1 || docker container inspect "$candidate" >/dev/null 2>&1; then
    echo "已有未完成的更新，请先检查 $backup_name 和 $candidate，原服务未停止。" >&2
    return 1
  fi
  # Reserve the backup name before stopping the working container.
  docker rename "$old_id" "$backup_name" || return 1
  if [[ ${restoring:-0} != 1 ]] && ! docker stop "$old_id"; then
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
  if [[ ${restoring:-0} != 1 ]]; then docker start "$old_id"; fi
  return 1
}

# Backups are local, contain credentials, and never include PostgreSQL's raw files.
backup_panel(){
  local out was_running database_name=sgcontrol
  if [[ -f $dir/db-name ]];then database_name=$(cat "$dir/db-name");fi
  [[ $database_name =~ ^sgcontrol(_[a-zA-Z0-9]{8})?$ ]] || return 1
  [[ -f $dir/auth.json && -f $dir/settings ]] || { echo '未找到面板数据';return 1; }
  install -d -m700 /var/backups/singgather
  out=$(mktemp -d /var/backups/singgather/snapshot-XXXXXXXX)
  was_running=$(docker inspect -f '{{.State.Running}}' "$name")
  if [[ $was_running == true ]];then docker stop "$name" >/dev/null; fi
  if ! (set -e; docker exec sg-postgres pg_dump -U sgcontrol -d "$database_name" -Fc > "$out/control.dump" &&
    docker exec -i sg-postgres pg_restore --list < "$out/control.dump" >/dev/null &&
    tar -C "$dir" -czf "$out/panel.tgz" . &&
    cd "$out" && sha256sum control.dump panel.tgz > SHA256SUMS);then
    if [[ $was_running == true ]];then docker start "$name" >/dev/null;fi
    echo '备份未完成，请检查磁盘及数据库';return 1
  fi
  if [[ $was_running == true ]];then docker start "$name" >/dev/null;fi
  echo "已备份到 $out（含密钥，请妥善保管）"
}
restore_panel(){
  local input staging previous target
  read -rp '本机备份目录名称（snapshot-...）：' input
  [[ $input =~ ^snapshot-[[:alnum:]]{8}$ ]] || return 1
  input=/var/backups/singgather/$input
  [[ -d $input && ! -L $input && -f $input/SHA256SUMS ]] || return 1
  (cd "$input" && sha256sum -c SHA256SUMS)
  read -rp '将替换面板数据，请确认备份来自本人，输入 RESTORE：' confirm
  [[ $confirm == RESTORE ]] || return 1
  staging=$(mktemp -d "$base_dir/restore-XXXXXXXX")
  tar --no-same-owner -xzf "$input/panel.tgz" -C "$staging"
  [[ -f $staging/auth.json && -f $staging/settings && ! -L $staging/settings && ! -L $staging/auth.json ]] || return 1
  target=$(docker inspect -f '{{.Image}}' "$name")
  backup_panel
  local db_name=sgcontrol_${staging: -8} restoring=1 bin
  docker exec sg-postgres createdb -U sgcontrol "$db_name"
  docker exec -i sg-postgres pg_restore -U sgcontrol --exit-on-error --no-owner -d "$db_name" < "$input/control.dump"
  docker exec sg-postgres psql -U sgcontrol -d "$db_name" -v ON_ERROR_STOP=1 -c 'SELECT count(*) FROM sg_state'
  printf '%s\n' "$db_name" > "$staging/db-name"
  previous="$base_dir/previous-${staging: -8}"
  [[ ! -e $previous ]] || return 1
  image=$target
  bin=$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/usr/local/bin/sing-box"}}{{.Source}}{{end}}{{end}}' "$name")
  if [[ -n $bin ]]; then
    [[ $bin == "$dir"/sing-box-* && -f $bin ]] || return 1
    install -m755 "$bin" "$staging/${bin##*/}"
    core_args=(-v "$bin:/usr/local/bin/sing-box:ro")
  fi
  docker stop "$name" >/dev/null
  if ! mv -- "$dir" "$previous";then docker start "$name";return 1;fi
  if ! mv -- "$staging" "$dir";then mv -- "$previous" "$dir";docker start "$name";return 1;fi
  if replace_service;then echo "恢复完成，原数据库未覆盖，原面板保留在 $previous";return;fi
  mv -- "$dir" "$staging"; mv -- "$previous" "$dir"
  docker start "$name";echo '恢复失败，已切回原数据';return 1
}

case $op in
  6) backup_panel;;
  7) restore_panel;;
  1)
    [[ ! -f $dir/settings ]] || { echo '已安装，请使用更新'; exit 1; }
    build
    if docker container inspect "$name" >/dev/null 2>&1; then
      echo "同名容器 $name 已存在，未修改现有服务。"; exit 1
    fi
    install -d -m700 "$dir"
    prepare_core
    read -rp '本机面板端口 [8090]: ' port
    port=${port:-8090}
    [[ $port =~ ^[1-9][0-9]{0,4}$ && $port -le 65535 ]] || exit 1
    database
    password "$image"
    echo "PORT=$port" > "$dir/settings"
    launch "$name"
    echo "面板: http://127.0.0.1:$port";;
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
      if [[ -d $src/.git && -z ${SG_IMAGE:-} ]]; then git -C "$src" pull --ff-only; fi
      build
      keep_core
    fi
    database
    if [[ -f $dir/nodes.json && ! -f $dir/nodes.pre-postgres.json ]];then cp -p "$dir/nodes.json" "$dir/nodes.pre-postgres.json"; fi
    replace_service;;
  3)
    read -rp "永久删除 $name、项目 PostgreSQL 及全部面板数据？输入 DELETE: " yes
    [[ $yes == DELETE ]] || exit 1
    docker info >/dev/null
    if docker inspect "$name" >/dev/null 2>&1; then docker rm -f "$name"; fi
    [[ ! -L $base_dir && ! -L $dir ]] || exit 1
    if docker inspect sg-postgres >/dev/null 2>&1;then
      [[ $(docker inspect -f '{{index .Config.Labels "sg.managed"}}' sg-postgres) == postgres ]] || exit 1
      docker rm -f sg-postgres
    fi
    rm -rf -- "${base_dir:?}/panel" "${base_dir:?}/postgres"
    docker image rm "$image" 2>/dev/null || true;;
  4)
    [[ $role == 1 ]] || { echo '仅面板支持'; exit 1; }
    password "$(docker inspect -f '{{.Image}}' "$name")"
    docker restart "$name";;
  *) exit 1;;
esac
if [[ $op == 3 ]]; then remove_ufw panel; fi
if [[ -n ${generated:-} ]]; then printf '随机管理密码（仅显示一次，请保存）：%s\n' "$generated"; fi
if [[ $op == 1 || $op == 2 || $op == 7 ]]; then setup_ufw panel; fi
echo '完成'

