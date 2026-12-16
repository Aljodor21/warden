#!/usr/bin/env bash
# Pruebas de modules/updates.sh con un docker falso.
# Correr: bash tests/updates_test.sh
set -u
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck source=/dev/null
source "$HERE/lib/core.sh"
# shellcheck source=/dev/null
source "$HERE/modules/updates.sh"

fallas=0
igual() { # <descripcion> <obtenido> <esperado>
  if [ "$2" = "$3" ]; then printf ' ok   %s\n' "$1"
  else printf ' FAIL %s: obtuve %q, esperaba %q\n' "$1" "$2" "$3"; fallas=$((fallas + 1)); fi
}
tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
UPDATES_FILE="$tmp/updates.json"
LLAMADAS="$tmp/llamadas"

# Contenedor -> "imagen configurada|id que corre|digests locales|digest remoto"
declare -A FAKE=(
  [aldia]="app/x:latest|id1|app/x@sha256:aaa|sha256:aaa"
  [nueva]="app/y:latest|id2|app/y@sha256:old|sha256:new"
  [local]="mi-build:latest|id3||"
  [fijada]="app/z@sha256:zzz|id4|app/z@sha256:zzz|sha256:otra"
  [sinred]="app/w:latest|id5|app/w@sha256:www|"
  [atrasada]="app/r:8|id6||sha256:r8nueva"   # su imagen quedó sin nombre ni digests
)
# Digests de la imagen local con ese nombre, cuando no es la del contenedor
# (el nombre ya apunta a una versión más nueva que la que corre).
declare -A TAG_DIGESTS=( [app/r:8]="app/r@sha256:r8nueva" )
declare -A TAG_ID=()   # imagen -> id local actual (después de un pull)
PULL_OK=1; STATUS="running|"
docker() {
  local f k
  case "$1 $2" in
    "inspect -f")
      case "$3" in *State*) echo "$STATUS"; return ;; esac
      IFS='|' read -r -a f <<<"${FAKE[$4]:-}"; [ -n "${f[0]:-}" ] || return 1
      case "$3" in *Config.Image*) echo "${f[0]}" ;; *) echo "${f[1]}" ;; esac ;;
    "image inspect")
      if [ "$4" = '{{.Id}}' ]; then echo "${TAG_ID[$5]:-}"; return; fi
      if [ -n "${TAG_DIGESTS[$5]:-}" ]; then echo "${TAG_DIGESTS[$5]}"; return; fi
      for k in "${!FAKE[@]}"; do IFS='|' read -r -a f <<<"${FAKE[$k]}"
        { [ "${f[1]}" = "$5" ] || [ "${f[0]}" = "$5" ]; } && [ -n "${f[2]}" ] && echo "${f[2]}"; done ;;
    "buildx imagetools")
      for k in "${!FAKE[@]}"; do IFS='|' read -r -a f <<<"${FAKE[$k]}"
        [ "${f[0]}" = "$4" ] && { [ -n "${f[3]}" ] && printf '%s' "${f[3]}" || return 1; }; done ;;
    "ps -a") printf '%s\n' "${PS_OUT:-}" ;;
    "pull -q") echo "pull $3" >> "$LLAMADAS"; [ "$PULL_OK" = 1 ] ;;
  esac
}
timeout() { shift; "$@"; }
sleep() { :; }
warden_notify() { echo "notify $1" >> "$LLAMADAS"; }

igual "misma imagen que el registro"   "$(_updates_container_state aldia)"  aldia
igual "el registro tiene otra"         "$(_updates_container_state nueva)"  nueva
igual "imagen construida en el server" "$(_updates_container_state local)"  "?"
igual "fijada por digest"              "$(_updates_container_state fijada)" "?"
igual "sin red o bloqueado"            "$(_updates_container_state sinred)" "?"
# Caso docmost-redis: el nombre ya apunta a otra versión y la imagen que corre
# se quedó sin digests. Es una app atrasada, no una imagen construida en el server.
igual "contenedor atrasado"            "$(_updates_container_state atrasada)" nueva

WARDEN_ROOT=/w
catalog_load() { COMP_NAME="App $1"; COMP_INSTALL="stacks/$1/docker-compose.yml"; COMP_CONTAINER="${CONT:-$1}"; }
is_deployed_install() { [[ "$1" == http* ]]; }
catalog_each() { printf '%s|x|x|x\n' app otra; }
PS_OUT="aldia|/w/stacks/app/docker-compose.yml
nueva|/w/stacks/app/docker-compose.yml,/etc/warden/app/override.yml
local|/w/stacks/otra/docker-compose.yml"
igual "un contenedor nuevo marca la app" "$(_updates_app_state app)" nueva
PS_OUT="aldia|/w/stacks/app/docker-compose.yml"
igual "todos al día"                     "$(_updates_app_state app)" aldia
PS_OUT=""
igual "app no instalada"                 "$(_updates_app_state app)" ""

# Si la consulta falla, se conserva el último estado conocido.
echo '{"revisado":"x","apps":{"app":true,"otra":false},"sin_revisar":[]}' > "$UPDATES_FILE"
_updates_load
igual "lee el formato viejo" "${UPD_STATE[app]}/${UPD_STATE[otra]}" "nueva/aldia"
PS_OUT="sinred|/w/stacks/app/docker-compose.yml
aldia|/w/stacks/otra/docker-compose.yml"
warden_updates_check >/dev/null
igual "bloqueado: conserva 'nueva'"   "$(grep -o '"app":"[a-z]*"' "$UPDATES_FILE")" '"app":"nueva"'
igual "y queda en sin_revisar"        "$(grep -o '"sin_revisar":\[[^]]*\]' "$UPDATES_FILE")" '"sin_revisar":["app"]'
igual "la otra se revisó"             "$(grep -o '"otra":"[a-z]*"' "$UPDATES_FILE")" '"otra":"aldia"'

# warden update
CONT=nueva; PS_OUT="nueva|/w/stacks/app/docker-compose.yml"
warden_backup() { echo backup >> "$LLAMADAS"; return 0; }
warden_stack_install() { echo "install skip=${WARDEN_SKIP_PULL:-0} force=${WARDEN_FORCE_RECREATE:-0}" >> "$LLAMADAS"; }

: > "$LLAMADAS"; PULL_OK=0
( warden_update app ) >/dev/null 2>&1
igual "descarga bloqueada: ni backup ni recrear" "$(grep -cE '^(backup|install)' "$LLAMADAS")" 0
igual "y avisa que no se hizo"                   "$(grep -c '^notify Actualización no hecha' "$LLAMADAS")" 1
PULL_OK=1

: > "$LLAMADAS"
warden_backup() { echo backup >> "$LLAMADAS"; return 1; }
( warden_update app ) >/dev/null 2>&1
igual "backup fallido: no recrea" "$(grep -c '^install' "$LLAMADAS")" 0
warden_backup() { echo backup >> "$LLAMADAS"; return 0; }

: > "$LLAMADAS"; TAG_ID[app/y:latest]=id-nuevo
( warden_update app ) >/dev/null 2>&1
igual "quedó con la imagen vieja: lo detecta" "$(grep -c '^notify Actualización con problemas' "$LLAMADAS")" 1

: > "$LLAMADAS"; TAG_ID[app/y:latest]=id2
out="$( ( warden_update app ) 2>&1 )"
igual "bien: recrea a la fuerza sin volver a descargar" "$(grep -c '^install skip=1 force=1$' "$LLAMADAS")" 1
igual "termina en 'actualizada'"            "$(tail -n1 <<<"$out" | grep -c 'actualizada$')" 1
igual "y queda al día sin consultar"        "$(grep -o '"app":"[a-z]*"' "$UPDATES_FILE")" '"app":"aldia"'

# El contenedor atrasado también se baja antes del backup.
PS_OUT="nueva|/w/stacks/app/docker-compose.yml
atrasada|/w/stacks/app/docker-compose.yml"
: > "$LLAMADAS"
( warden_update app ) >/dev/null 2>&1
igual "baja también la imagen del atrasado" "$(grep -c '^pull app/r:8$' "$LLAMADAS")" 1

catalog_load() { COMP_NAME="Camino"; COMP_INSTALL="https://github.com/u/camino"; }
: > "$LLAMADAS"
( warden_update camino ) >/dev/null 2>&1
igual "app de CI/CD: no hace nada" "$(wc -l < "$LLAMADAS" | tr -d ' ')" 0

[ "$fallas" -eq 0 ] && echo "todo ok" || { echo "$fallas fallas"; exit 1; }
