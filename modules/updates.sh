#!/usr/bin/env bash
# modules/updates.sh — saber qué apps tienen versión nueva y actualizarlas.
#
# 'warden updates' compara, por cada contenedor de las apps que instala
# warden, la imagen que está corriendo con la que hoy publica el registro para
# ese mismo tag (sin descargar nada: solo el digest). Guarda el resultado en
# UPDATES_FILE, que lee el panel para activar el botón Actualizar.
# 'warden update <tag>' hace backup, baja la imagen nueva y recrea la app.
# Nunca se actualiza nada solo: el botón lo aprieta el usuario.

UPDATES_FILE="/var/lib/warden/updates.json"

# Contenedores (nombre) levantados con ese docker-compose. El label trae la
# ruta absoluta del compose (y del override, separado por coma, si hay).
_updates_containers() {
  docker ps -a --format '{{.Names}}|{{.Label "com.docker.compose.project.config_files"}}' 2>/dev/null \
    | awk -F'|' -v c="$1" 'index($2, c) == 1 { print $1 }'
}

# _updates_container_state <contenedor> — imprime nueva | aldia | ? (no se
# pudo saber: imagen construida en el server, fijada por digest o sin red).
_updates_container_state() {
  local ref id digests remote
  ref="$(docker inspect -f '{{.Config.Image}}' "$1" 2>/dev/null)" || { echo "?"; return; }
  id="$(docker inspect -f '{{.Image}}' "$1")"
  case "$ref" in *@sha256:*) echo "?"; return ;; esac
  digests="$(docker image inspect -f '{{range .RepoDigests}}{{println .}}{{end}}' "$id" 2>/dev/null)"
  [ -n "$digests" ] || { echo "?"; return; }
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
  local tag name st antes json="" nuevas="" sep=""
  antes="$(cat "$UPDATES_FILE" 2>/dev/null)"
  while IFS='|' read -r tag _ _ _; do
    [ -n "$tag" ] || continue
    st="$( _updates_app_state "$tag" )"
    name="$( catalog_load "$tag" && printf '%s' "$COMP_NAME" )"
    case "$st" in
      nueva) json+="$sep\"$tag\":true"; sep=","
             printf '  %-20s versión nueva\n' "$tag"
             grep -q "\"$tag\":true" <<<"$antes" || nuevas+="${nuevas:+, }$name" ;;
      aldia) json+="$sep\"$tag\":false"; sep=","
             printf '  %-20s al día\n' "$tag" ;;
      "?")   printf '  %-20s no se pudo revisar\n' "$tag" ;;
    esac
  done < <(catalog_each)

  [ "${WARDEN_DRY_RUN:-0}" = 1 ] && return 0
  mkdir -p "$(dirname "$UPDATES_FILE")"
  printf '{"revisado":"%s","apps":{%s}}\n' "$(date '+%F %R')" "$json" > "$UPDATES_FILE.tmp"
  chmod 644 "$UPDATES_FILE.tmp"
  mv "$UPDATES_FILE.tmp" "$UPDATES_FILE"
  [ -z "$nuevas" ] || warden_notify "Hay versiones nuevas" "$nuevas. Actualizalas desde el panel (Catálogo)." "default"
}

# warden update <tag> — backup, imagen nueva, recrear y comprobar que arranca.
warden_update() {
  local tag="${1:-}" i st
  [ -n "$tag" ] || die "Uso: warden update <tag>"
  catalog_load "$tag" || die "La app '$tag' no está en el catálogo"
  is_deployed_install "${COMP_INSTALL:-}" && die "$COMP_NAME se despliega desde su repo: se actualiza haciendo push."
  local name="$COMP_NAME" container="${COMP_CONTAINER:-$tag}"

  log "Backup antes de actualizar"
  if ! ( warden_backup ); then
    warden_notify "Actualización cancelada" "No se actualizó $name porque el backup previo falló." "high"
    die "El backup falló: no actualizo $name"
  fi

  log "Bajando la versión nueva de $name y recreando"
  if ! warden_stack_install "$tag"; then
    warden_notify "Actualización fallida" "$name no se pudo recrear. Revisá los logs en el panel." "high"
    die "No se pudo recrear $name"
  fi

  # Algunas apps migran su base al arrancar (Immich, Docmost): hasta 5 min.
  log "Esperando a que $name arranque"
  for i in $(seq 1 60); do
    st="$(docker inspect -f '{{.State.Status}}|{{if .State.Health}}{{.State.Health.Status}}{{end}}' "$container" 2>/dev/null)"
    case "$st" in
      "running|"|"running|healthy") break ;;
    esac
    sleep 5
  done
  case "$st" in
    "running|"|"running|healthy") ;;
    *) warden_notify "Actualización con problemas" "$name no quedó corriendo después de actualizar ($st). El backup de antes está en el disco." "high"
       die "$name no quedó corriendo ($st)" ;;
  esac

  warden_updates_check >/dev/null
  warden_notify "App actualizada" "$name quedó actualizada y corriendo." "low"
  ok "$name actualizada"
}
