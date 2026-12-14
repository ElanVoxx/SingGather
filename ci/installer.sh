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
for arg in --backup --restore;do
  if bash install.sh "$arg";then echo 'Unexpected SSH backup command';exit 1;fi
done
menu 1 4 'test-second-only' 'test-second-only'
check
# Verify the local core survives an upgrade with a persisted pause marker.
python3 - <<'PY'
import http.cookiejar,urllib.request,urllib.parse,json,time
client=urllib.request.build_opener(urllib.request.ProxyHandler({}),urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar(policy=http.cookiejar.DefaultCookiePolicy(secure_protocols=('http',)))))
def call(path,**args):
 with client.open('http://127.0.0.1:18742/api/'+path,urllib.parse.urlencode(args).encode() if args else None,timeout=4) as res:return json.load(res)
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
for i in 1 2;do menu 1 2;check;clean;done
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
menu 1 3 DELETE
