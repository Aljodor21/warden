#!/usr/bin/env bash
# Pruebas de warden backup con un docker falso.
# Correr: bash tests/backup_test.sh
set -u
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck source=/dev/null
source "$HERE/lib/core.sh"
# shellcheck source=/dev/null
source "$HERE/modules/backup.sh"

fallas=0
igual() { # <descripcion> <obtenido> <esperado>
  if [ "$2" = "$3" ]; then printf ' ok   %s\n' "$1"
  else printf ' FAIL %s: obtuve %q, esperaba %q\n' "$1" "$2" "$3"; fallas=$((fallas + 1)); fi
}
tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/mnt/restic-repo" "$tmp/datos"; : > "$tmp/pass"
WARDEN_BACKUP_MOUNT="$tmp/mnt"; RESTIC_PASS_FILE="$tmp/pass"; BACKUP_DISABLED_FILE="$tmp/no"
LLAMADAS="$tmp/llamadas"; : > "$LLAMADAS"
docker() { echo "docker $*" >> "$LLAMADAS"; }
catalog_each() { echo "app|x|x|x"; }
catalog_load() { COMP_PATHS=("$tmp/datos"); COMP_EXCLUDES=(); COMP_DB_TYPE=""; COMP_INSTALL="stacks/app/docker-compose.yml"; }
is_deployed_install() { return 1; }
warden_notify() { :; }

warden_backup >/dev/null 2>&1
host="$(uname -n)"
# restic busca el snapshot anterior (parent) por nombre de equipo + rutas. Sin
# --hostname cada contenedor tiene un nombre al azar: nunca lo encuentra y
# relee todo (en uburoom, 173 GB en ~7 min cada hora).
igual "backup de archivos con el nombre del equipo" \
  "$(grep -c -- "--hostname $host .*backup --tag files" "$LLAMADAS")" 1
igual "backup de dumps con el nombre del equipo" \
  "$(grep -c -- "--hostname $host .*backup --tag db" "$LLAMADAS")" 1

[ "$fallas" -eq 0 ] && echo "todo ok" || { echo "$fallas fallas"; exit 1; }
