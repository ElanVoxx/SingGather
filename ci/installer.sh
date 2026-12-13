#!/usr/bin/env bash
# Run only in a disposable Linux CI runner. Never touches a real deployment.
set -Eeuo pipefail
trap 'echo "::error::Installer regression failed near line $LINENO"' ERR
[[ ${GITHUB_ACTIONS:-} == true && ! -e /opt/singgather && ! -e /opt/singboxgather && ! -e /var/backups/singgather ]]
export SG_IMAGE=local:sg-v2 SG_UFW=off
menu(){ printf '%s\n' "$@" | bash install.sh --stdin; }
check(){ for i in $(seq 1 20); do if docker exec sg-panel sg-server health;then return 0;fi; sleep 1;done;return 1; }
menu 1 1 18742 'test-demo-only' 'test-demo-only'
check
menu 1 6
snapshot=$(basename "$(find /var/backups/singgather -name 'snapshot-*' -type d -print -quit)")
menu 1 4 'test-second-only' 'test-second-only'
menu 1 7 "$snapshot" RESTORE
check
menu 1 2
check
# An invalid candidate must fail before replacing the running SQLite installation.
if printf '1\n2\n' | SG_IMAGE=local:sg bash install.sh --stdin; then echo 'Expected rollback'; exit 1; fi
check
menu 1 3 DELETE
# Migrate the real v1 fixture created in the preceding PostgreSQL test.
docker stop sg-next >/dev/null
mkdir -p /opt/singgather/{panel,postgres/socket}
docker run --rm -v legacy-files:/legacy:ro -v /opt/singgather/panel:/dest sg sh -ec 'cp -a /legacy/. /dest/'
echo PORT=18743 >/opt/singgather/panel/settings
docker run -d --name sg-postgres --label sg.managed=postgres --network none -e POSTGRES_USER=sgcontrol -e POSTGRES_PASSWORD="$(openssl rand -hex 24)" -v /opt/singgather/postgres/socket:/var/run/postgresql postgres:17-alpine
for i in $(seq 1 40); do docker exec sg-postgres pg_isready -U sgcontrol && break; sleep 1; done
docker exec -i sg-postgres pg_restore -U sgcontrol --exit-on-error --no-owner -d sgcontrol < /tmp/sg-roundtrip.dump
docker run -d --name sg-panel --network host --env-file /opt/singgather/panel/settings -v /opt/singgather/panel:/app/data -v /opt/singgather/postgres/socket:/sg-db:ro -e 'DATABASE_URL=host=/sg-db user=sgcontrol dbname=sgcontrol sslmode=disable' sg
for i in $(seq 1 25); do curl -fsS http://127.0.0.1:18743/healthz && break; sleep 1; done
curl -fsS http://127.0.0.1:18743/healthz
menu 1 2
check
test -s /opt/singgather/panel/singgather.sqlite
test "$(docker inspect -f '{{.State.Running}}' sg-postgres)" == false
docker exec sg-panel sg-server verify
