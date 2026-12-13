#!/usr/bin/env bash
# Run only in a disposable Linux CI runner. Never touches a real deployment.
set -Eeuo pipefail
trap 'echo "::error::Installer regression failed near line $LINENO"' ERR
[[ ${GITHUB_ACTIONS:-} == true && ! -e /opt/singgather && ! -e /opt/singboxgather && ! -e /var/backups/singgather ]]
export SG_IMAGE=local:sg-release SG_UFW=off
menu(){ printf '%s\n' "$@" | bash install.sh --stdin; }
check(){ for i in $(seq 1 20); do if docker exec sg-panel sg-server health;then return 0;fi; sleep 1;done;return 1; }
menu 1 1 18742 'test-demo-only' 'test-demo-only'
check
bash install.sh --backup
snapshot=$(basename "$(find /var/backups/singgather -name 'snapshot-*' -type d -print -quit)")
menu 1 4 'test-second-only' 'test-second-only'
printf '%s\n' "$snapshot" RESTORE | bash install.sh --restore
check
menu 1 2
check
# An invalid candidate must fail before replacing the running SQLite installation.
# Force a failed staging check using a snapshot with invalid contents.
invalid=$(mktemp -d /var/backups/singgather/snapshot-XXXXXXXX)
printf 'not a database' > "$invalid/singgather.sqlite"
echo PORT=18742 > "$invalid/settings"
(cd "$invalid" && sha256sum settings singgather.sqlite > SHA256SUMS)
if printf '%s\n' "${invalid##*/}" RESTORE | bash install.sh --restore; then echo 'Expected rollback'; exit 1; fi
check
menu 1 3 DELETE
