#!/usr/bin/env bash
# Pruebas del aviso del Subnet Router de Tailscale (_watch_tailscale).
# Correr: bash tests/tailscale_watch_test.sh
set -u
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck source=/dev/null
source "$HERE/lib/core.sh"
# shellcheck source=/dev/null
source "$HERE/modules/watch.sh"

fallas=0
igual() { # <descripcion> <obtenido> <esperado>
  if [ "$2" = "$3" ]; then printf ' ok   %s\n' "$1"
  else printf ' FAIL %s: obtuve %q, esperaba %q\n' "$1" "$2" "$3"; fallas=$((fallas + 1)); fi
}
tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
WATCH_STATE_DIR="$tmp"; TAILSCALE_SUBNET_FILE="$tmp/subnet"; AVISOS="$tmp/avisos"; : > "$AVISOS"

RED="192.168.0.0/24"; RUTAS='"192.168.0.0/24"'; TS_OK=1
warden_lan_detect() { echo "$RED"; }
has() { return 0; }
hostname() { echo servidor; }
tailscale() { [ "$TS_OK" = 1 ] || return 1; printf '{\n  "Self": {\n    "PrimaryRoutes": [\n      %s\n    ]\n  }\n}\n' "$RUTAS"; }
warden_notify() { echo "$1|$2" >> "$AVISOS"; }
avisos() { wc -l < "$AVISOS" | tr -d ' '; }

_watch_tailscale
igual "sin Subnet Router: no avisa"          "$(avisos)" 0

echo "192.168.0.0/24" > "$TAILSCALE_SUBNET_FILE"
_watch_tailscale
igual "ruta igual y aprobada: no avisa"      "$(avisos)" 0

RED="192.168.1.0/24"
_watch_tailscale
igual "cambió la red: avisa"                 "$(tail -1 "$AVISOS" | cut -d'|' -f1)" "Tailscale tiene la red vieja"
igual "el aviso nombra las dos redes"        "$(tail -1 "$AVISOS" | grep -c 'anuncia 192.168.0.0/24, pero el servidor ahora está en 192.168.1.0/24')" 1
_watch_tailscale
igual "no repite el mismo aviso"             "$(avisos)" 1

echo "192.168.1.0/24" > "$TAILSCALE_SUBNET_FILE"
_watch_tailscale
igual "ruta nueva sin aprobar: avisa"        "$(tail -1 "$AVISOS" | cut -d'|' -f1)" "Ruta de Tailscale sin aprobar"
igual "dice dónde aprobar con el equipo"     "$(tail -1 "$AVISOS" | grep -c '(servidor, Edit route settings)')" 1
_watch_tailscale
igual "tampoco lo repite"                    "$(avisos)" 2

RUTAS='"192.168.1.0/24"'
_watch_tailscale
igual "aprobada: no avisa y limpia"          "$(avisos)/$(ls "$tmp" | grep -c '^tailscale$')" "2/0"

RUTAS=''
TS_OK=0
_watch_tailscale
igual "tailscale no responde: no avisa"      "$(avisos)" 2
TS_OK=1

RUTAS='"10.0.1.0/24", "192.168.10.0/24"'
_watch_tailscale
igual "otra ruta parecida no cuenta"         "$(avisos)" 3

[ "$fallas" -eq 0 ] && echo "todo ok" || { echo "$fallas fallas"; exit 1; }
