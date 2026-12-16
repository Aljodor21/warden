#!/usr/bin/env bash
# modules/updates.sh — saber qué apps tienen versión nueva y actualizarlas.
#
# 'warden updates' compara, por cada contenedor de las apps que instala
# warden, la imagen que está corriendo con la que hoy publica el registro para
# ese mismo tag (sin descargar nada: solo el digest). Guarda el resultado en
# UPDATES_FILE, que lee el panel para activar el botón Actualizar.
# 'warden update <tag>' baja la imagen nueva, hace backup y recrea la app.
# Nunca se actualiza nada solo: el botón lo aprieta el usuario.
#
# Docker Hub limita las consultas sin cuenta. Si una consulta falla, la app
# conserva el último estado conocido y queda marcada en "sin_revisar".

UPDATES_FILE="/var/lib/warden/updates.json"

declare -gA UPD_STATE=()  # tag -> nueva | aldia
declare -gA UPD_FAIL=()   # tag -> 1 si la última consulta falló

# Lee UPDATES_FILE. Acepta también el formato viejo ("tag":true/false).
_updates_load() {
  UPD_STATE=(); UPD_FAIL=()
  local json kv t v
  json="$(cat "$UPDATES_FILE" 2>/dev/null)" || return 0
  while read -r kv; do
    [ -n "$kv" ] || continue
    t="${kv%%\":*}"; t="${t#\"}"; v="${kv#*:}"; v="${v//\"/}"
    case "$v" in true) v=nueva ;; false) v=aldia ;; esac
    UPD_STATE[$t]="$v"
  done < <(grep -oE '"[A-Za-z0-9_-]+":("(nueva|aldia)"|true|false)' <<<"$json")
  while read -r t; do
    [ -n "$t" ] && UPD_FAIL[$t]=1
  done < <(sed -nE 's/.*"sin_revisar":\[([^]]*)\].*/\1/p' <<<"$json" | tr ',' '\n' | tr -d '" ')
}

_updates_save() {
  [ "${WARDEN_DRY_RUN:-0}" = 1 ] && return 0
  local t apps="" fail=""
  for t in "${!UPD_STATE[@]}"; do apps+="${apps:+,}\"$t\":\"${UPD_STATE[$t]}\""; done
  for t in "${!UPD_FAIL[@]}"; do fail+="${fail:+,}\"$t\""; done
  mkdir -p "$(dirname "$UPDATES_FILE")"
  printf '{"revisado":"%s","apps":{%s},"sin_revisar":[%s]}\n' "$(date '+%F %R')" "$apps" "$fail" > "$UPDATES_FILE.tmp"
  chmod 644 "$UPDATES_FILE.tmp"
  mv "$UPDATES_FILE.tmp" "$UPDATES_FILE"
}

# Contenedores (nombre) levantados con ese docker-compose. El label trae la
# ruta absoluta del compose (y del override, separado por coma, si hay).
_updates_containers() {
  docker ps -a --format '{{.Names}}|{{.Label "com.docker.compose.project.config_files"}}' 2>/dev/null \
    | awk -F'|' -v c="$1" 'index($2, c) == 1 { print $1 }'
}

# Imagen con la que se creó el contenedor, si se puede consultar en un
# registro (no construida en el server ni fijada por digest). Se mira la imagen
# local con ese nombre y no la que corre el contenedor: cuando el nombre pasa a
# una versión nueva, la vieja se queda sin digests y el contenedor atrasado
# parecería construido en el server (así quedó docmost-redis, siempre en "?").
_updates_ref() {
  local ref
  ref="$(docker inspect -f '{{.Config.Image}}' "$1" 2>/dev/null)" || return 1
  case "$ref" in *@sha256:*) return 1 ;; esac
  [ -n "$(docker image inspect -f '{{range .RepoDigests}}{{println .}}{{end}}' "$ref" 2>/dev/null)" ] || return 1
  echo "$ref"
}

# _updates_container_state <contenedor> — imprime nueva | aldia | ? (no se
# pudo saber: imagen local, fijada por digest, sin red o registro bloqueado).
_updates_container_state() {
  local ref id digests remote
  ref="$(_updates_ref "$1")" || { echo "?"; return; }
  id="$(docker inspect -f '{{.Image}}' "$1")"
  digests="$(docker image inspect -f '{{range .RepoDigests}}{{println .}}{{end}}' "$id" 2>/dev/null)"
  remote="$(timeout 60 docker buildx imagetools inspect "$ref" --format '{{.Manifest.Digest}}' 2>/dev/null)"
  [[ "$remote" == sha256:* ]] || { echo "?"; return; }
  if grep -q "@$remote\$" <<<"$digests"; then echo aldia; else echo nueva; fi
}

# _updates_app_state <tag> — nueva si algún contenedor de la app tiene imagen
# nueva, aldia si todos están al día, ? si no se pudo saber, vacío si la app
# no está instalada o se despliega por CI/CD.
_updates_app_state() {
  catalog_load "$1" || return 0
  is_deployed_install "${COMP_INSTALL:-}" && return 0
  [ -n "${COMP_INSTALL:-}" ] || return 0
  local c st res="" n=0
  while read -r c; do
    [ -n "$c" ] || continue
    n=$((n + 1))
    st="$(_updates_container_state "$c")"
    case "$st" in
      nueva) res=nueva ;;
      "?")   [ "$res" = nueva ] || res="?" ;;
      aldia) [ -n "$res" ] || res=aldia ;;
    esac
  done < <(_updates_containers "$WARDEN_ROOT/$COMP_INSTALL")
  [ "$n" -gt 0 ] && echo "$res"
}

# warden updates — revisa todas las apps, guarda UPDATES_FILE y avisa por
# ntfy (una vez) de las que recién tienen versión nueva.
warden_updates_check() {
  local tag name st nuevas=""
  _updates_load
  while IFS='|' read -r tag _ _ _; do
    [ -n "$tag" ] || continue
    st="$( _updates_app_state "$tag" )"
    name="$( catalog_load "$tag" && printf '%s' "$COMP_NAME" )"
    case "$st" in
      nueva|aldia)
        [ "$st" = nueva ] && [ "${UPD_STATE[$tag]:-}" != nueva ] && nuevas+="${nuevas:+, }$name"
        UPD_STATE[$tag]="$st"; unset 'UPD_FAIL[$tag]'
        printf '  %-20s %s\n' "$tag" "$([ "$st" = nueva ] && echo 'versión nueva' || echo 'al día')" ;;
      "?")
        UPD_FAIL[$tag]=1   # conserva el último estado conocido
        printf '  %-20s no se pudo revisar (queda: %s)\n' "$tag" "${UPD_STATE[$tag]:-sin datos}" ;;
      "")
        unset 'UPD_STATE[$tag]' 'UPD_FAIL[$tag]' ;;  # ya no está instalada
    esac
  done < <(catalog_each)
  _updates_save
  [ -z "$nuevas" ] || warden_notify "Hay versiones nuevas" "$nuevas. Actualizalas desde el panel (Catálogo)." "default"
}

# warden update <tag> — imagen nueva, backup, recrear y comprobar que arranca
# con esa imagen.
warden_update() {
  local tag="${1:-}" i st c ref
  [ -n "$tag" ] || die "Uso: warden update <tag>"
  catalog_load "$tag" || die "La app '$tag' no está en el catálogo"
  is_deployed_install "${COMP_INSTALL:-}" && die "$COMP_NAME se despliega desde su repo: se actualiza haciendo push."
  local name="$COMP_NAME" container="${COMP_CONTAINER:-$tag}"
  local -a conts=() refs=()
  while read -r c; do
    [ -n "$c" ] || continue
    conts+=("$c")
    ref="$(_updates_ref "$c")" && refs+=("$ref")
  done < <(_updates_containers "$WARDEN_ROOT/$COMP_INSTALL")

  # Primero la descarga: si Docker Hub la bloquea, la app ni se toca.
  log "Bajando la versión nueva de $name"
  for ref in "${refs[@]}"; do
    if ! docker pull -q "$ref"; then
      warden_notify "Actualización no hecha" "No se pudo descargar la versión nueva de $name (registro bloqueado o sin red). Sigue con la versión anterior y funcionando." "default"
      die "No se pudo descargar $ref: $name sigue con la versión anterior, sin cambios. Probá en un rato."
    fi
  done

  log "Backup antes de actualizar"
  if ! ( warden_backup ); then
    warden_notify "Actualización cancelada" "No se actualizó $name porque el backup previo falló." "high"
    die "El backup falló: no actualizo $name"
  fi

  log "Recreando $name con la versión nueva"
  if ! WARDEN_SKIP_PULL=1 WARDEN_FORCE_RECREATE=1 warden_stack_install "$tag"; then
    warden_notify "Actualización fallida" "$name no se pudo recrear. Revisá los logs en el panel." "high"
    die "No se pudo recrear $name"
  fi

  # Algunas apps migran su base al arrancar (Immich, Docmost): hasta 5 min.
  log "Esperando a que $name arranque"
  for i in $(seq 1 60); do
    st="$(docker inspect -f '{{.State.Status}}|{{if .State.Health}}{{.State.Health.Status}}{{end}}' "$container" 2>/dev/null)"
    case "$st" in "running|"|"running|healthy") break ;; esac
    sleep 5
  done
  case "$st" in
    "running|"|"running|healthy") ;;
    *) warden_notify "Actualización con problemas" "$name no quedó corriendo después de actualizar ($st). El backup de antes está en el disco." "high"
       die "$name no quedó corriendo ($st)" ;;
  esac

  # Cada contenedor tiene que estar corriendo la imagen recién bajada.
  for c in "${conts[@]}"; do
    ref="$(docker inspect -f '{{.Config.Image}}' "$c" 2>/dev/null)" || continue
    if [ "$(docker inspect -f '{{.Image}}' "$c")" != "$(docker image inspect -f '{{.Id}}' "$ref" 2>/dev/null)" ]; then
      warden_notify "Actualización con problemas" "$name arrancó, pero $c sigue con la imagen anterior." "high"
      die "$c sigue con la imagen anterior"
    fi
  done

  # Lo recién bajado es lo último publicado: al día sin volver a consultar.
  _updates_load
  UPD_STATE[$tag]=aldia; unset 'UPD_FAIL[$tag]'
  _updates_save
  warden_notify "App actualizada" "$name quedó actualizada y corriendo." "low"
  ok "$name actualizada"
}
