#!/usr/bin/env bash
# Pruebas de warden verify: distinguir candado de dano, y dias sin un check OK.
# Correr: bash tests/verify_test.sh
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
estado() { "$@" >/dev/null 2>&1 && echo si || echo no; }

# Salida real de uburoom (2026-12-07) con el candado viejo del 2026-11-10.
candado='repo already locked, waiting up to 0s for the lock
unable to create lock in backend: repository is already locked by PID 1 on 30696ddb3d94 by root (UID 0, GID 0)
lock was created at 2026-11-10 20:00:20 (649h4m30.706652235s ago)'
dano='load indexes
check all packs
pack 3f2a1b: not referenced in any index
error: pack 9c0d: does not exist
Fatal: repository contains errors'
igual "candado no es dano"   "$(estado _verify_era_candado "$candado")" si
igual "errores reales son dano" "$(estado _verify_era_candado "$dano")"  no

tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
VERIFY_OK_FILE="$tmp/verify-ok"
igual "sin check OK registrado" "$(estado verify_dias_sin_ok)" no
touch -d '5 days ago' "$VERIFY_OK_FILE"
igual "hace 5 dias"             "$(verify_dias_sin_ok)" 5
touch "$VERIFY_OK_FILE"
igual "hoy"                     "$(verify_dias_sin_ok)" 0

[ "$fallas" -eq 0 ] && echo "todo ok" || { echo "$fallas fallas"; exit 1; }
