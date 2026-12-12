#!/usr/bin/env bash
# modules/firewall.sh — firewall equilibrado con ufw.
#
# OJO: Docker NO respeta ufw para los puertos que publica. Las BD se cierran
# fijando el bind a 127.0.0.1 en el compose, no con reglas de ufw.

# Comentarios con los que warden marca sus reglas de LAN. 'warden firewall'
# borra SOLO estas al cambiar de red: las reglas que agregues a mano quedan.
FIREWALL_LAN_COMMENTS='SSH LAN|warden panel|Samba LAN'

warden_firewall_install() {
  ensure_pkg ufw ufw
  local lan="${WARDEN_LAN:-}"

  log "Aplicando política equilibrada de ufw"
  run "ufw --force reset"
  run "ufw default deny incoming"
  run "ufw default allow outgoing"

  # VPN de confianza: acceso total por Tailscale (si está).
  if ip link show tailscale0 >/dev/null 2>&1; then
    run "ufw allow in on tailscale0"
  fi

  if [ -n "$lan" ]; then
    _firewall_lan_allow "$lan"
  else
    warn "WARDEN_LAN no definido en site.conf — permito SSH desde cualquier lado para no dejarte afuera."
    run "ufw allow 22/tcp"
  fi

  run "ufw --force enable"
  ok "Firewall activo (equilibrado). Las BD se cierran en el compose, no en ufw."
}

# Abre a la LAN el SSH, los paneles de warden y Samba (si corre en el host).
_firewall_lan_allow() {
  local lan="$1" p
  run "ufw allow from '$lan' to any port 22 proto tcp comment 'SSH LAN'"
  # 8090: UpSnap, que usa la red del host y por eso no lo abre Docker.
  for p in 80 9090 7575 9898 8080 8090; do
    run "ufw allow from '$lan' to any port $p proto tcp comment 'warden panel'"
  done
  if command -v smbd >/dev/null 2>&1; then
    run "ufw allow from '$lan' to any port 139,445 proto tcp comment 'Samba LAN'"
  fi
}

# Borra las reglas de LAN que puso warden (por comentario), de a una: ufw
# renumera después de cada delete, así que siempre se toma la primera.
_firewall_lan_drop() {
  local n
  if [ "$WARDEN_DRY_RUN" = 1 ]; then
    printf '   [dry-run] borrar reglas de ufw con comentario: %s\n' "$FIREWALL_LAN_COMMENTS"
    return 0
  fi
  while n="$(ufw status numbered 2>/dev/null \
               | grep -E "# ($FIREWALL_LAN_COMMENTS)\$" | head -n 1 \
               | sed -E 's/^\[ *([0-9]+)\].*/\1/')" && [ -n "$n" ]; do
    ufw --force delete "$n" >/dev/null || die "No pude borrar la regla $n de ufw"
  done
}

# _lan_network <ip/bits> — devuelve la red (192.168.1.27/24 -> 192.168.1.0/24).
# Falla si no es una IPv4 con prefijo válido.
_lan_network() {
  local cidr="$1" ip bits a b c d n mask
  [[ "$cidr" =~ ^([0-9]{1,3})\.([0-9]{1,3})\.([0-9]{1,3})\.([0-9]{1,3})/([0-9]{1,2})$ ]] || return 1
  a="${BASH_REMATCH[1]}" b="${BASH_REMATCH[2]}" c="${BASH_REMATCH[3]}" d="${BASH_REMATCH[4]}" bits="${BASH_REMATCH[5]}"
  for ip in "$a" "$b" "$c" "$d"; do [ "$ip" -le 255 ] || return 1; done
  [ "$bits" -le 32 ] || return 1
  n=$(( (a << 24) | (b << 16) | (c << 8) | d ))
  mask=$(( bits == 0 ? 0 : (0xFFFFFFFF << (32 - bits)) & 0xFFFFFFFF ))
  n=$(( n & mask ))
  printf '%d.%d.%d.%d/%d\n' $(( n >> 24 & 255 )) $(( n >> 16 & 255 )) $(( n >> 8 & 255 )) $(( n & 255 )) "$bits"
}

# Solo redes privadas (10/8, 172.16/12, 192.168/16) y no más grandes que /8:
# abrirle el panel y el SSH a una red pública sería abrirlos a internet.
_lan_is_private() {
  local net; net="$(_lan_network "$1")" || return 1
  local bits="${net#*/}"
  [ "$bits" -ge 8 ] || return 1
  case "$net" in
    10.*) return 0 ;;
    192.168.*) [ "$bits" -ge 16 ] ;;
    172.*)
      local o2="${net#172.}"; o2="${o2%%.*}"
      [ "$o2" -ge 16 ] && [ "$o2" -le 31 ] && [ "$bits" -ge 12 ] ;;
    *) return 1 ;;
  esac
}

# Red real de la interfaz que tiene la ruta por defecto (la de la casa), ya
# normalizada. Vacío si no hay ruta por defecto.
warden_lan_detect() {
  local dev addr
  dev="$(ip -4 route show default 2>/dev/null | awk '{for (i = 1; i < NF; i++) if ($i == "dev") { print $(i + 1); exit }}')"
  [ -n "$dev" ] || return 1
  addr="$(ip -4 -o addr show dev "$dev" scope global 2>/dev/null | awk '{print $4; exit}')"
  [ -n "$addr" ] || return 1
  _lan_network "$addr"
}

# Verdadero si WARDEN_LAN es la red en la que está el servidor ahora.
_lan_coincide() {
  local conf
  conf="$(_lan_network "${WARDEN_LAN:-}")" || return 1
  [ "$conf" = "$(warden_lan_detect)" ]
}

# warden lan — JSON con la red configurada (WARDEN_LAN) y la detectada. Solo
# lee: lo usan el panel, 'warden watch' y 'warden doctor'.
warden_lan_status() {
  local conf="" det="" coincide=false
  [ -n "${WARDEN_LAN:-}" ] && conf="$(_lan_network "$WARDEN_LAN" || true)"
  det="$(warden_lan_detect || true)"
  [ -n "$det" ] && [ "$conf" = "$det" ] && coincide=true
  printf '{"configurada":"%s","detectada":"%s","coincide":%s}\n' "$conf" "$det" "$coincide"
}

# warden firewall [--lan <red>] — vuelve a aplicar las reglas de LAN de warden.
# Con --lan, primero guarda esa red en site.conf. Sin reset de ufw: borra solo
# las reglas viejas de warden y crea las nuevas, así no hay un instante con el
# firewall apagado ni se pierden reglas agregadas a mano.
warden_firewall() {
  local nueva=""
  if [ "${1:-}" = "--lan" ]; then
    [ -n "${2:-}" ] || die "Uso: warden firewall --lan <red>   (ej. 192.168.0.0/24)"
    nueva="$(_lan_network "$2")" || die "Red inválida: $2 (ej. 192.168.0.0/24)"
    _lan_is_private "$nueva" || die "$nueva no es una red privada (10/8, 172.16/12, 192.168/16): no abro el panel ni el SSH a eso."
  elif [ -n "${1:-}" ]; then
    die "Uso: warden firewall [--lan <red>]"
  fi

  if ! ufw status 2>/dev/null | grep -q 'Status: active'; then
    warn "ufw no está activo: aplico la política completa."
    [ -n "$nueva" ] && WARDEN_LAN="$nueva"
    [ -n "$nueva" ] && _site_conf_set WARDEN_LAN "$nueva"
    warden_firewall_install
    return
  fi

  if [ -n "$nueva" ]; then
    _site_conf_set WARDEN_LAN "$nueva"
    WARDEN_LAN="$nueva"
  fi
  local lan="${WARDEN_LAN:-}"
  [ -n "$lan" ] || die "WARDEN_LAN no está definido: usá  warden firewall --lan <red>"
  lan="$(_lan_network "$lan")" || die "WARDEN_LAN inválido en site.conf: $WARDEN_LAN"

  log "Reglas de LAN de warden → $lan"
  _firewall_lan_drop
  _firewall_lan_allow "$lan"
  ok "Firewall actualizado: panel, SSH y Samba abiertos para $lan"
}

# _site_conf_set <CLAVE> <valor> — reemplaza (o agrega) CLAVE="valor" en
# site/site.conf. El valor ya viene validado por quien llama.
_site_conf_set() {
  local key="$1" val="$2" f="$WARDEN_ROOT/site/site.conf"
  [ -f "$f" ] || die "No existe $f"
  backup_file "$f"
  if grep -q "^$key=" "$f"; then
    run "sed -i 's|^$key=.*|$key=\"$val\"|' '$f'"
  else
    run "printf '%s=\"%s\"\n' '$key' '$val' >> '$f'"
  fi
}
