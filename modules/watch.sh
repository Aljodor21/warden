#!/usr/bin/env bash
# modules/watch.sh — monitorea contenedores del catálogo y alerta por ntfy
# si alguno cae o entra en restart loop.
#
# El estado entre corridas vive en /run/warden-watch/ (volátil: se limpia al
# reiniciar, que es exactamente lo que queremos — un reinicio del server no
# dispara alertas de "app caída").

WATCH_STATE_DIR="/run/warden-watch"

warden_watch() {
  mkdir -p "$WATCH_STATE_DIR"

  local tag container status prev_status state_file
  while IFS='|' read -r tag _ _ _; do
    [ -n "$tag" ] || continue
    catalog_load "$tag" || continue

    # Saltar apps de CI/CD — las maneja GitHub Actions, no warden.
    is_deployed_install "${COMP_INSTALL:-}" && continue

    container="${COMP_CONTAINER:-$tag}"
    [ -n "$container" ] || continue

    status="$(docker inspect --format '{{.State.Status}}' "$container" 2>/dev/null)"
    [ -n "$status" ] || continue  # no está instalado — ignorar

    state_file="$WATCH_STATE_DIR/$tag"
    prev_status="$(cat "$state_file" 2>/dev/null || echo "ok")"

    case "$status" in
      running)
        if [ "$prev_status" = "alerted" ]; then
          warden_notify "$COMP_NAME se recuperó" \
            "El contenedor '$container' volvió a estar activo." \
            "default"
        fi
        echo "ok" > "$state_file"
        ;;
      restarting|exited|dead)
        if [ "$prev_status" != "alerted" ]; then
          warden_notify "$COMP_NAME caído" \
            "El contenedor '$container' está en estado '$status'. Revisá con: docker logs $container" \
            "high"
          echo "alerted" > "$state_file"
        fi
        ;;
    esac
  done < <(catalog_each)

  _watch_lan
  _watch_tailscale
  _watch_verify
  _watch_updates
}

# Avisa UNA vez cuando la red del servidor deja de coincidir con WARDEN_LAN
# (cambio de router, de modo, de subred). Sin esto el firewall sigue abierto
# para una red que ya no existe y la casa queda afuera sin que nadie avise.
_watch_lan() {
  local det conf state="$WATCH_STATE_DIR/lan"
  [ -n "${WARDEN_LAN:-}" ] || return 0
  det="$(warden_lan_detect)" || return 0
  conf="$(_lan_network "$WARDEN_LAN")" || return 0
  if [ "$det" = "$conf" ]; then
    rm -f "$state"
    return 0
  fi
  [ "$(cat "$state" 2>/dev/null)" = "$det" ] && return 0
  warden_notify "La red del servidor cambió" \
    "El firewall está abierto para $conf, pero el servidor ahora está en $det. Aplicá la red nueva en el panel (Sistema) o con: sudo warden firewall --lan $det" \
    "high"
  echo "$det" > "$state"
}

# Avisa UNA vez si el Subnet Router de Tailscale quedó con otra red (cambio de
# router) o si su ruta está anunciada pero sin aprobar en Tailscale: en los dos
# casos el acceso remoto a la casa no funciona y nada más lo dice. Solo avisa.
_watch_tailscale() {
  local det route json key title msg state="$WATCH_STATE_DIR/tailscale"
  [ -f "$TAILSCALE_SUBNET_FILE" ] && has tailscale || return 0
  route="$(cat "$TAILSCALE_SUBNET_FILE")"
  det="$(warden_lan_detect)" || return 0
  json="$(tailscale status --json --peers=false 2>/dev/null)" || return 0  # caído o sin sesión: no se sabe
  if [ "$det" != "$route" ]; then
    key="red:$det"; title="Tailscale tiene la red vieja"
    msg="El Subnet Router anuncia $route, pero el servidor ahora está en $det. Cambialo en el panel (Sistema, Subnet Router) y aprobá la ruta nueva en login.tailscale.com/admin/machines"
  elif ! _tailscale_ruta_aprobada "$route" <<<"$json"; then
    key="aprobar:$route"; title="Ruta de Tailscale sin aprobar"
    msg="El Subnet Router anuncia $route, pero Tailscale no la aprobó: desde afuera no se llega a la red de la casa. Aprobala en login.tailscale.com/admin/machines ($(hostname), Edit route settings)"
  else
    rm -f "$state"
    return 0
  fi
  [ "$(cat "$state" 2>/dev/null)" = "$key" ] && return 0
  warden_notify "$title" "$msg" "high"
  echo "$key" > "$state"
}

# Verdadero si Tailscale ya sirve esa ruta (aprobada en la consola).
# Lee 'tailscale status --json' por stdin.
_tailscale_ruta_aprobada() {
  tr -d ' \n\t' | grep -o '"PrimaryRoutes":\[[^]]*\]' | grep -qF "\"$1\""
}

# Instala el timer de systemd para monitoreo continuo (cada 5 min).
warden_watch_install() {
  local src="$WARDEN_ROOT/backup/systemd" u
  for u in warden-watch.service warden-watch.timer; do
    run "install -m 644 '$src/$u' '/etc/systemd/system/$u'"
  done
  run "systemctl daemon-reload"
  run "systemctl enable --now warden-watch.timer"
  ok "Monitor de contenedores activo (cada 5 min)"
}

# Avisa una vez por día si pasan más de VERIFY_MAX_DAYS sin un restic check
# exitoso: cubre el check que falla por candado, el timer apagado y el server
# apagado a las 4am. Sin archivo todavía (instalación nueva) no avisa.
_watch_verify() {
  local dias hoy state="$WATCH_STATE_DIR/verify"
  dias="$(verify_dias_sin_ok)" || return 0
  [ "$dias" -gt "$VERIFY_MAX_DAYS" ] || { rm -f "$state"; return 0; }
  hoy="$(date +%F)"
  [ "$(cat "$state" 2>/dev/null)" = "$hoy" ] && return 0
  warden_notify "Backup sin verificar" \
    "Hace $dias días que restic check no termina bien (último OK: $(cat "$VERIFY_OK_FILE")). Revisá: journalctl -u warden-verify" \
    "high"
  echo "$hoy" > "$state"
}

# Revisa versiones nuevas una vez al día (watch corre cada 5 min y ya está
# activo en todos los servers, así no hace falta otro timer).
_watch_updates() {
  local f="$UPDATES_FILE"
  [ -f "$f" ] && [ $(( $(date +%s) - $(stat -c %Y "$f") )) -lt 72000 ] && return 0
  warden_updates_check >/dev/null 2>&1 || true
}
