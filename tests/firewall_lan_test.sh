#!/usr/bin/env bash
# Pruebas de la normalizacion y validacion de redes de modules/firewall.sh.
# Correr: bash tests/firewall_lan_test.sh
set -u
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck source=/dev/null
source "$HERE/lib/core.sh"
# shellcheck source=/dev/null
source "$HERE/modules/firewall.sh"

fallas=0
igual() { # <descripcion> <obtenido> <esperado>
  if [ "$2" = "$3" ]; then printf ' ok   %s\n' "$1"
  else printf ' FAIL %s: obtuve %q, esperaba %q\n' "$1" "$2" "$3"; fallas=$((fallas + 1)); fi
}
estado() { "$@" >/dev/null 2>&1 && echo si || echo no; }

# La red vieja de site.conf es una IP con prefijo, no una red.
igual "ip de host a red /24"   "$(_lan_network 192.168.1.27/24)" "192.168.1.0/24"
igual "red ya normalizada"     "$(_lan_network 192.168.0.0/24)"  "192.168.0.0/24"
igual "prefijo /20"            "$(_lan_network 10.20.37.9/20)"   "10.20.32.0/20"
igual "/32"                    "$(_lan_network 192.168.0.242/32)" "192.168.0.242/32"
igual "octeto fuera de rango"  "$(estado _lan_network 192.168.0.300/24)" no
igual "prefijo fuera de rango" "$(estado _lan_network 192.168.0.0/33)"   no
igual "sin prefijo"            "$(estado _lan_network 192.168.0.1)"      no
igual "inyeccion de shell"     "$(estado _lan_network "192.168.0.0/24'; reboot; '")" no

igual "192.168/16 privada"     "$(estado _lan_is_private 192.168.0.0/24)" si
igual "10/8 privada"           "$(estado _lan_is_private 10.0.0.0/8)"     si
igual "172.16/12 privada"      "$(estado _lan_is_private 172.20.0.0/16)"  si
igual "172.32 no es privada"   "$(estado _lan_is_private 172.32.0.0/16)"  no
igual "red publica"            "$(estado _lan_is_private 8.8.8.0/24)"     no
igual "todo internet"          "$(estado _lan_is_private 0.0.0.0/0)"      no
igual "192.0/8 cubre publicas" "$(estado _lan_is_private 192.168.0.0/8)"  no

# _firewall_lan_drop borra SOLO las reglas de LAN de warden, y ufw renumera
# despues de cada delete. ufw falso con la salida real de 'ufw status numbered'.
REGLAS=(
  "Anywhere on tailscale0      ALLOW IN    Anywhere"
  "22/tcp                     ALLOW IN    192.168.1.0/24             # SSH LAN"
  "80/tcp                     ALLOW IN    192.168.1.0/24             # warden panel"
  "5432/tcp                   ALLOW IN    100.64.0.0/10              # mi regla a mano"
  "9090/tcp                   ALLOW IN    192.168.1.0/24             # warden panel"
)
ufw() {
  if [ "$1" = status ]; then
    local i; for i in "${!REGLAS[@]}"; do printf '[%2d] %s\n' $((i + 1)) "${REGLAS[$i]}"; done
  elif [ "$1" = --force ] && [ "$2" = delete ]; then
    unset 'REGLAS[$(( $3 - 1 ))]'; REGLAS=("${REGLAS[@]}")
  fi
}
WARDEN_DRY_RUN=0
_firewall_lan_drop
igual "quedan solo las reglas ajenas" "${#REGLAS[@]}" 2
igual "la de tailscale sigue"         "$(printf '%s\n' "${REGLAS[@]}" | grep -c tailscale0)" 1
igual "la regla a mano sigue"         "$(printf '%s\n' "${REGLAS[@]}" | grep -c 'mi regla a mano')" 1

[ "$fallas" -eq 0 ] && echo "todo ok" || { echo "$fallas fallas"; exit 1; }
