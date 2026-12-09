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

# Contenedor -> "imagen configurada|id|digests locales|digest remoto"
declare -A FAKE=(
  [aldia]="app/x:latest|id1|app/x@sha256:aaa|sha256:aaa"
  [nueva]="app/y:latest|id2|app/y@sha256:old|sha256:new"
  [local]="mi-build:latest|id3||"
  [fijada]="app/z@sha256:zzz|id4|app/z@sha256:zzz|sha256:otra"
  [sinred]="app/w:latest|id5|app/w@sha256:www|"
)
docker() {
  local f
  case "$1 $2" in
    "inspect -f")
      IFS='|' read -r -a f <<<"${FAKE[$4]:-}"; [ -n "${f[0]:-}" ] || return 1
      case "$3" in *Config.Image*) echo "${f[0]}" ;; *) echo "${f[1]}" ;; esac ;;
    "image inspect")
      local k; for k in "${!FAKE[@]}"; do IFS='|' read -r -a f <<<"${FAKE[$k]}"
        [ "${f[1]}" = "$5" ] && [ -n "${f[2]}" ] && echo "${f[2]}"; done ;;
    "buildx imagetools")
      local k; for k in "${!FAKE[@]}"; do IFS='|' read -r -a f <<<"${FAKE[$k]}"
        [ "${f[0]}" = "$4" ] && { [ -n "${f[3]}" ] && printf '%s' "${f[3]}" || return 1; }; done ;;
    "ps -a") printf '%s\n' "${PS_OUT:-}" ;;
  esac
}
timeout() { shift; "$@"; }

igual "misma imagen que el registro"  "$(_updates_container_state aldia)"  aldia
igual "el registro tiene otra"        "$(_updates_container_state nueva)"  nueva
igual "imagen construida en el server" "$(_updates_container_state local)" "?"
igual "fijada por digest"             "$(_updates_container_state fijada)" "?"
igual "sin red"                       "$(_updates_container_state sinred)" "?"

# Una app con varios contenedores: basta uno con versión nueva.
WARDEN_ROOT=/w
catalog_load() { COMP_NAME="App $1"; COMP_INSTALL="stacks/$1/docker-compose.yml"; COMP_CONTAINER="$1"; }
is_deployed_install() { [[ "$1" == http* ]]; }
PS_OUT="aldia|/w/stacks/app/docker-compose.yml
nueva|/w/stacks/app/docker-compose.yml,/etc/warden/app/override.yml
local|/w/stacks/otra/docker-compose.yml"
igual "un contenedor nuevo marca la app" "$(_updates_app_state app)" nueva
PS_OUT="aldia|/w/stacks/app/docker-compose.yml"
igual "todos al día"                     "$(_updates_app_state app)" aldia
PS_OUT=""
igual "app no instalada"                 "$(_updates_app_state app)" ""

# warden update: si el backup falla, no se toca la app.
LLAMADAS="$(mktemp)"; trap 'rm -f "$LLAMADAS"' EXIT
warden_backup() { echo backup >> "$LLAMADAS"; return 1; }
warden_stack_install() { echo install >> "$LLAMADAS"; }
warden_notify() { echo "notify $1" >> "$LLAMADAS"; }
( warden_update app ) >/dev/null 2>&1
igual "backup fallido: no actualiza" "$(grep -c '^install' "$LLAMADAS")" 0
igual "y avisa"                      "$(grep -c '^notify Actualización cancelada' "$LLAMADAS")" 1
catalog_load() { COMP_NAME="Camino"; COMP_INSTALL="https://github.com/u/camino"; }
: > "$LLAMADAS"
( warden_update camino ) >/dev/null 2>&1
igual "app de CI/CD: no hace nada"   "$(wc -l < "$LLAMADAS" | tr -d ' ')" 0

[ "$fallas" -eq 0 ] && echo "todo ok" || { echo "$fallas fallas"; exit 1; }
