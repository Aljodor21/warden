#!/usr/bin/env bash
# modules/backup.sh — backup genérico guiado por el catálogo.
#   Para CADA componente del catálogo: dumpea su BD (si tiene) y junta sus
#   rutas de archivos. Luego respalda todo con restic (en Docker), montando
#   cada ruta tal cual para guardar la ruta REAL (restaurar en sitio).

# Lista de componentes que el usuario excluyó del backup automático (un tag
# por línea). La togglean el panel y 'warden backup-toggle'. Mismo patrón que
# los toggles de la VPN (/etc/warden/tailscale-*): estado en un archivo simple
# que sobrevive a 'git pull' y no toca el catálogo.
BACKUP_DISABLED_FILE="/etc/warden/backup-disabled"

# ¿Este tag está excluido del backup?
_backup_is_disabled() {
  [ -f "$BACKUP_DISABLED_FILE" ] || return 1
  grep -qxF "$1" "$BACKUP_DISABLED_FILE"
}

warden_backup() {
  local mount repo dumps passfile dry
  mount="${WARDEN_BACKUP_MOUNT:-/mnt/warden-backup}"
  repo="$mount/restic-repo"
  dumps="$mount/_dumps"
  passfile="${RESTIC_PASS_FILE:-/root/.warden-restic-password}"
  dry="${WARDEN_DRY_RUN:-0}"

  if [ ! -d "$repo" ]; then
    warden_notify "Backup fallido" "No hay repositorio en $repo. ¿Está montado el disco de backup?" "high"
    die "No hay repositorio en $repo (¿montaste el disco de backup?)"
  fi
  if [ ! -f "$passfile" ]; then
    warden_notify "Backup fallido" "Falta la contraseña restic ($passfile)." "high"
    die "Falta la contraseña restic ($passfile)"
  fi
  mkdir -p "$dumps"

  # --- Recorrer el catálogo: juntar rutas (+exclusiones) y dumpear BD ---
  local file_paths=() exclude_args=() exclude_count=0 tag p pass
  while IFS='|' read -r tag _ _ _; do
    [ -n "$tag" ] || continue
    catalog_load "$tag" || continue
    # Las apps de CI/CD (su propio repo git) quedan fuera del backup
    # automático a propósito — ya tienen suficiente configuración separada
    # (túnel, runner); si necesitan respaldo, se agrega a mano.
    is_deployed_install "${COMP_INSTALL:-}" && continue
    # Excluido a mano por el usuario (desde el panel o 'warden backup-toggle').
    if _backup_is_disabled "$tag"; then
      log "Saltando '$tag' (excluido del backup por el usuario)"
      continue
    fi
    for p in "${COMP_PATHS[@]:-}"; do
      [ -n "$p" ] && [ -e "$p" ] && file_paths+=("$p")
    done
    for p in "${COMP_EXCLUDES[@]:-}"; do
      [ -n "$p" ] && { exclude_args+=(--exclude "$p"); exclude_count=$((exclude_count+1)); }
    done
    if [ "${COMP_DB_TYPE:-}" = postgres ] && [ -n "${COMP_DB_CONTAINER:-}" ] \
       && docker ps --format '{{.Names}}' | grep -qx "$COMP_DB_CONTAINER"; then
      log "Dump BD ${COMP_DB_NAME} (${COMP_DB_CONTAINER})"
      pass="$(docker exec "$COMP_DB_CONTAINER" printenv POSTGRES_PASSWORD 2>/dev/null || true)"
      if [ "$dry" = 1 ]; then
        echo "   [dry-run] pg_dump $COMP_DB_NAME -> $dumps/$COMP_DB_NAME.sql"
      else
        # --clean --if-exists: el dump incluye un DROP antes de cada CREATE.
        # Sin esto, restaurar sobre una BD recién instalada (con su esquema
        # inicial + un usuario admin default) choca: los CREATE fallan con
        # "already exists" y los INSERT/COPY de los datos reales fallan por
        # conflictos de FK contra ese esquema inicial — la app queda "viva"
        # pero casi sin datos reales, en silencio (visto en vivo con Immich).
        docker exec -e PGPASSWORD="$pass" "$COMP_DB_CONTAINER" \
          pg_dump -U "$COMP_DB_USER" -d "$COMP_DB_NAME" --clean --if-exists > "$dumps/$COMP_DB_NAME.sql"
      fi
    fi
  done < <(catalog_each)

  # --- restic en Docker (cada ruta real montada -> snapshot con ruta real) ---
  # --hostname: restic busca el snapshot anterior por equipo + rutas para leer
  # solo lo que cambió. Sin esto cada contenedor tiene un nombre al azar, nunca
  # lo encuentra y relee todo (en uburoom, 173 GB en ~7 min por backup).
  local base=(docker run --rm --hostname "$(uname -n)" -e RESTIC_PASSWORD_FILE=/pass
              -v "$passfile:/pass:ro" -v "$repo:/repo")
  local vargs=()
  for p in "${file_paths[@]:-}"; do [ -n "$p" ] && vargs+=(-v "$p:$p:ro"); done

  if ! "${base[@]}" restic/restic -r /repo cat config >/dev/null 2>&1; then
    log "Inicializando repositorio restic"
    [ "$dry" = 1 ] && echo "   [dry-run] restic init" || "${base[@]}" restic/restic -r /repo init
  fi

  if [ "${#file_paths[@]}" -gt 0 ]; then
    log "Backup de archivos (${#file_paths[@]} rutas${exclude_count:+, $exclude_count exclusiones})"
    if [ "$dry" = 1 ]; then
      printf '   [dry-run] restic backup --tag files'; printf ' %q' "${exclude_args[@]}" "${file_paths[@]}"; echo
    else
      "${base[@]}" "${vargs[@]}" restic/restic -r /repo backup --tag files "${exclude_args[@]}" "${file_paths[@]}"
    fi
  fi

  log "Backup de dumps de BD"
  if [ "$dry" = 1 ]; then
    echo "   [dry-run] restic backup --tag db /dumps"
  else
    "${base[@]}" -v "$dumps:/dumps:ro" restic/restic -r /repo backup --tag db /dumps
  fi

  rm -rf "$dumps"
  ok "Backup completo en $repo"
  warden_notify "Backup completado" "Snapshot guardado correctamente. Repositorio: $repo" "default"
}

# Fecha (mtime) del último restic check exitoso. La leen watch, doctor y el panel.
VERIFY_OK_FILE="/var/lib/warden/verify-ok"
VERIFY_MAX_DAYS=3

# warden_verify — comprueba la integridad del repositorio (restic check).
warden_verify() {
  local mount repo passfile out rc=0
  mount="${WARDEN_BACKUP_MOUNT:-/mnt/warden-backup}"
  repo="$mount/restic-repo"
  passfile="${RESTIC_PASS_FILE:-/root/.warden-restic-password}"
  [ -d "$repo" ]     || die "No hay repositorio en $repo"
  [ -f "$passfile" ] || die "Falta la contraseña restic ($passfile)"
  local r=(docker run --rm -e RESTIC_PASSWORD_FILE=/pass -v "$passfile:/pass:ro" -v "$repo:/repo" restic/restic -r /repo)

  # Un restic que muere a la mitad (apagón, contenedor matado) deja su candado
  # y el check, que pide uno exclusivo, falla para siempre. unlock solo borra
  # candados viejos (30 min sin refrescar): el de un backup en curso queda.
  log "Quitando candados viejos (restic unlock)"
  "${r[@]}" unlock || warn "restic unlock falló; sigo con el check"

  log "Verificando integridad (restic check)"
  # --retry-lock: si justo corre el backup de la hora, espera a que termine.
  out="$("${r[@]}" check --retry-lock 20m 2>&1)" || rc=$?
  printf '%s\n' "$out"
  if [ "$rc" -ne 0 ]; then
    if _verify_era_candado "$out"; then
      # No es daño: no se pudo revisar. Si se repite, watch avisa a los 3 días.
      die "restic check no pudo tomar el candado del repositorio (no es daño). Se reintenta en la próxima corrida."
    fi
    warden_notify "Backup dañado" "restic check encontró errores en $repo. Revisá: journalctl -u warden-verify" "urgent"
    die "restic check falló — el repositorio puede estar dañado"
  fi
  mkdir -p "$(dirname "$VERIFY_OK_FILE")"
  date '+%F %T' > "$VERIFY_OK_FILE"
  chmod 644 "$VERIFY_OK_FILE"
  ok "Repositorio íntegro"
  warden_notify "Verificación OK" "El repositorio de backup está íntegro." "low"
}

# ¿El check falló por un candado y no por errores en los datos?
_verify_era_candado() {
  grep -qE "repository is already locked|unable to create lock" <<<"$1"
}

# Días desde el último check exitoso; falla si nunca hubo uno.
verify_dias_sin_ok() {
  [ -f "$VERIFY_OK_FILE" ] || return 1
  echo $(( ( $(date +%s) - $(stat -c %Y "$VERIFY_OK_FILE") ) / 86400 ))
}

# warden_backup_toggle <tag> <on|off> — incluye (on) o excluye (off) un
# componente del backup automático. El estado vive en BACKUP_DISABLED_FILE;
# 'off' agrega el tag a la lista, 'on' lo saca.
warden_backup_toggle() {
  local tag="$1" action="$2"
  [ -n "$tag" ] || die "Falta el tag. Uso: warden backup-toggle <tag> on|off"
  catalog_load "$tag" || die "El componente '$tag' no está en el catálogo"
  mkdir -p /etc/warden
  case "$action" in
    on)
      # Incluir = sacarlo de la lista de excluidos (si estaba).
      if [ -f "$BACKUP_DISABLED_FILE" ]; then
        grep -vxF "$tag" "$BACKUP_DISABLED_FILE" > "$BACKUP_DISABLED_FILE.tmp" || true
        mv "$BACKUP_DISABLED_FILE.tmp" "$BACKUP_DISABLED_FILE"
      fi
      ok "'$tag' se INCLUYE en el backup automático"
      ;;
    off)
      # Excluir = agregarlo a la lista (si no estaba ya).
      touch "$BACKUP_DISABLED_FILE"
      grep -qxF "$tag" "$BACKUP_DISABLED_FILE" || echo "$tag" >> "$BACKUP_DISABLED_FILE"
      ok "'$tag' se EXCLUYE del backup automático"
      ;;
    *) die "Uso: warden backup-toggle <tag> on|off" ;;
  esac
}
