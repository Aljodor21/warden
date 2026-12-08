#!/usr/bin/env bash
# Pruebas de modules/horario.sh. Correr: bash tests/horario_test.sh
set -u
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck source=/dev/null
source "$HERE/lib/core.sh"
# shellcheck source=/dev/null
source "$HERE/modules/horario.sh"

fallas=0
igual() { # <descripcion> <obtenido> <esperado>
  if [ "$2" = "$3" ]; then printf ' ok   %s\n' "$1"
  else printf ' FAIL %s: obtuve %q, esperaba %q\n' "$1" "$2" "$3"; fallas=$((fallas + 1)); fi
}
estado() { "$@" >/dev/null 2>&1 && echo si || echo no; }
export TZ=America/Bogota

igual "07:00 valida"    "$(estado _horario_hora_ok 07:00)" si
igual "23:59 valida"    "$(estado _horario_hora_ok 23:59)" si
igual "24:00 no"        "$(estado _horario_hora_ok 24:00)" no
igual "7:00 sin cero"   "$(estado _horario_hora_ok 7:00)"  no
igual "inyeccion"       "$(estado _horario_hora_ok "07:00; reboot")" no

ahora="$(date -d '2026-12-08 23:30' +%s)"
igual "prender 07:00 es manana" "$(date -d "@$(_horario_proximo 07:00 "$ahora")" '+%F %R')" "2026-12-09 07:00"
igual "23:45 es hoy"            "$(date -d "@$(_horario_proximo 23:45 "$ahora")" '+%F %R')" "2026-12-08 23:45"
igual "la misma hora es manana" "$(date -d "@$(_horario_proximo 23:30 "$ahora")" '+%F %R')" "2026-12-09 23:30"

# warden horario apagar con systemctl, rtcwake y ntfy falsos.
tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
HORARIO_FILE="$tmp/horario"
printf 'APAGAR="23:30"\nPRENDER="07:00"\n' > "$HORARIO_FILE"
WARDEN_DRY_RUN=0
LLAMADAS="$tmp/llamadas"
systemctl() { echo "systemctl $*" >> "$LLAMADAS"; [ "$1" != is-active ]; }
warden_notify() { echo "notify $1" >> "$LLAMADAS"; }
sleep() { :; }

rtcwake() { echo "rtcwake $*" >> "$LLAMADAS"; }
( warden_horario_apagar ) >/dev/null 2>&1
igual "programa el RTC en UTC"  "$(grep -c '^rtcwake -m no -u -t ' "$LLAMADAS")" 1
igual "apaga"                   "$(grep -c '^systemctl poweroff' "$LLAMADAS")" 1

: > "$LLAMADAS"
rtcwake() { echo "rtcwake $*" >> "$LLAMADAS"; return 1; }
( warden_horario_apagar ) >/dev/null 2>&1
igual "sin alarma NO apaga"     "$(grep -c '^systemctl poweroff' "$LLAMADAS")" 0
igual "y avisa"                 "$(grep -c '^notify Apagado cancelado' "$LLAMADAS")" 1

: > "$LLAMADAS"
rm "$HORARIO_FILE"
( warden_horario_apagar ) >/dev/null 2>&1
igual "horario off: NO apaga"   "$(grep -c '^systemctl poweroff' "$LLAMADAS" || true)" 0

[ "$fallas" -eq 0 ] && echo "todo ok" || { echo "$fallas fallas"; exit 1; }
