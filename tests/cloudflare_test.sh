#!/usr/bin/env bash
# Pruebas de las rutas bloqueadas en el tunel (COMP_CF_BLOCK).
# Correr: bash tests/cloudflare_test.sh
set -u
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck source=/dev/null
source "$HERE/lib/core.sh"
# shellcheck source=/dev/null
source "$HERE/modules/cloudflare.sh"

fallas=0
igual() { # <descripcion> <obtenido> <esperado>
  if [ "$2" = "$3" ]; then printf ' ok   %s\n' "$1"
  else printf ' FAIL %s: obtuve %q, esperaba %q\n' "$1" "$2" "$3"; fallas=$((fallas + 1)); fi
}

igual "/admin da 404 en el tunel" "$(_cf_block_rules vault.ejemplo.com /admin)" \
"  - hostname: vault.ejemplo.com
    path: ^/admin
    service: http_status:404"
igual "sin rutas no agrega nada" "$(_cf_block_rules vault.ejemplo.com)" ""
igual "salto de linea no inyecta YAML" "$(_cf_block_rules h $'/x\n  - hostname: otro' 2>/dev/null)" ""
igual "regex no es una ruta"     "$(_cf_block_rules h '.*' 2>/dev/null)" ""

[ "$fallas" -eq 0 ] && echo "todo ok" || { echo "$fallas fallas"; exit 1; }
