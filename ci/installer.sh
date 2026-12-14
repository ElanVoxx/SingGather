#!/usr/bin/env bash
# Run only in a disposable Linux CI runner. Never touches a real deployment.
set -Eeuo pipefail
trap 'echo "::error::Installer regression failed near line $LINENO"' ERR
[[ ${GITHUB_ACTIONS:-} == true && ! -e /opt/singgather && ! -e /opt/singboxgather && ! -e /var/backups/singgather ]]
export SG_IMAGE=local:sg-release SG_UFW=off
menu(){ printf '%s\n' "$@" | bash install.sh --stdin; }
check(){ for i in $(seq 1 20); do if docker exec sg-panel sg-server health;then return 0;fi; sleep 1;done;return 1; }
if menu 1 1 18742 wrong;then echo 'Short password accepted';exit 1;fi
[[ ! -e /opt/singgather/panel/singgather.sqlite ]]
menu 1 1 18742 short 'test-demo-only' 'test-demo-only'
[[ $(docker inspect -f '{{.HostConfig.LogConfig.Type}}' sg-panel) == json-file ]]
check
entry=$(docker exec sg-panel sg-server entry)
[[ $entry =~ ^/[0-9a-f]{32}/$ ]]
export SG_TEST_ENTRY=$entry
menu 1 5 | grep -Fx "$entry"
for arg in --backup --restore;do
  if bash install.sh "$arg";then echo 'Unexpected SSH backup command';exit 1;fi
done
menu 1 4 'test-second-only' 'test-second-only'
check
# Verify the local core survives an upgrade with a persisted pause marker.
python3 - <<'PY'
import os,http.cookiejar,urllib.request,urllib.parse,json,time
client=urllib.request.build_opener(urllib.request.ProxyHandler({}),urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar(policy=http.cookiejar.DefaultCookiePolicy(secure_protocols=('http',)))))
def call(path,**args):
 with client.open('http://127.0.0.1:18742'+os.environ['SG_TEST_ENTRY']+'api/'+path,urllib.parse.urlencode(args).encode() if args else None,timeout=4) as res:return json.load(res)
key=call('login',csrf=call('session')['csrf'],password='test-second-only')['csrf']
call('change',csrf=key,op='local')
for i in range(80):
 if call('status')['states']['local']=='已同步':break
 time.sleep(.25)
call('change',csrf=key,op='control',id='local',cmd='pause')
for i in range(80):
 if call('status')['cores']['local']['state']=='paused':break
 time.sleep(.25)
else:raise RuntimeError('pause failed')
PY
sha256sum /opt/singgather/panel/local/live.json >/tmp/sg-live.sha
clean(){
  [[ ! -e /var/backups/singgather ]]
  [[ -z $(find /opt/singgather -maxdepth 1 \( -name 'stage-*' -o -name 'previous-*' \) -print -quit) ]]
  sha256sum -c /tmp/sg-live.sha
  test -f /opt/singgather/panel/local/paused
}
for i in 1 2;do menu 1 2;check;clean;[[ $(docker exec sg-panel sg-server entry) == "$entry" ]];done
# Fail after the candidate has started, then exercise a failed rollback as well.
orig=$(docker inspect -f '{{.Id}}' sg-panel)
shim=$(mktemp -d)
export REAL_DOCKER=$(command -v docker)
cat >"$shim/docker" <<'SH'
#!/bin/bash
if [[ $* == 'rename sg-panel-next sg-panel' ]];then exit 1;fi
if [[ $* == 'start sg-panel' && ${FAIL_RESTART:-} == yes ]];then exit 1;fi
exec "$REAL_DOCKER" "$@"
SH
chmod 700 "$shim/docker"
if PATH="$shim:$PATH" menu 1 2;then echo 'Expected rollback';exit 1;fi
check;clean
[[ $(docker inspect -f '{{.Id}}' sg-panel) == "$orig" ]]
if PATH="$shim:$PATH" FAIL_RESTART=yes menu 1 2;then echo 'Expected failed rollback';exit 1;fi
[[ $(docker inspect -f '{{.State.Running}}' sg-panel) == false ]]
test -s /opt/singgather/stage-????????/failed/singgather.sqlite
test -s /opt/singgather/panel/singgather.sqlite
docker start sg-panel
check
# Disposable runner only: use real systemd units but never touch the firewall.
[[ ! -e /etc/sg-ufw && ! -e /usr/local/lib/sg-ufw && ! -e /etc/systemd/system/sg-ufw.timer && ! -e /etc/systemd/system/sg-ufw.service ]]
[[ ! -e /etc/systemd/system/sg-agent.service && ! -e /var/lib/sg-agent && ! -e /root/sg.sh ]]
if getent passwd sg-agent;then exit 1;fi
fixture(){
  mkdir -p /etc/sg-ufw
  printf '%s\n' '#!/bin/sh' '# SingboxGather-auto' 'exit 1' >/usr/local/lib/sg-ufw
  chmod 755 /usr/local/lib/sg-ufw
  sed -n "/<<'SGSERVICE'/,/^SGSERVICE$/p" install.sh | sed '1d;$d' >/etc/systemd/system/sg-ufw.service
  sed -n "/<<'SGTIMER'/,/^SGTIMER$/p" install.sh | sed '1d;$d' >/etc/systemd/system/sg-ufw.timer
  systemctl daemon-reload
  systemctl enable --now sg-ufw.timer
}
no_ufw(){
  [[ ! -e /etc/sg-ufw && ! -e /usr/local/lib/sg-ufw && ! -e /etc/systemd/system/sg-ufw.timer && ! -e /etc/systemd/system/sg-ufw.service && ! -L /etc/systemd/system/timers.target.wants/sg-ufw.timer ]]
  if systemctl is-active --quiet sg-ufw.timer;then exit 1;fi
}
fixture
touch /etc/sg-ufw/{panel,agent,skipped}
mkdir -p /opt/singgather/{agent,native} /var/lib/sg-agent
touch /opt/singgather/{agent,native}/settings
useradd -r -U -s /usr/sbin/nologin -d /var/lib/sg-agent sg-agent
cp /tmp/sg-agent.service /etc/systemd/system/
systemctl daemon-reload
systemctl enable sg-agent.service
docker create --name sg-agent-old -v /opt/singgather/agent:/app/data sg-release
menu 2 3 DELETE
check
systemctl is-active --quiet sg-ufw.timer
[[ -f /etc/sg-ufw/panel && ! -e /etc/sg-ufw/agent && ! -e /etc/systemd/system/sg-agent.service && ! -e /var/lib/sg-agent && ! -e /opt/singgather/native && ! -e /opt/singgather/agent ]]
if getent passwd sg-agent || docker container inspect sg-agent-old >/dev/null 2>&1;then exit 1;fi
menu 1 3 DELETE
no_ufw
[[ ! -e /opt/singgather/panel ]]
# Missing programs and markers: repeat both removals against orphan timers.
for role in 1 2;do
  fixture
  sed "s/@VERSION@/$(cat VERSION)/g" install.sh >/root/sg.sh
  printf '%s\n' "$role" 3 DELETE | bash /root/sg.sh --stdin
  [[ ! -e /root/sg.sh ]]
  no_ufw
done
