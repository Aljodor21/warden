#!/usr/bin/env bash
# Tras instalar UpSnap: genera (una vez) la llave para apagar equipos por SSH,
# abre el 8090 a la red de la casa y muestra qué pegar en Windows.
set -u
ROOT="${WARDEN_ROOT:-$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)}"
KEY_DIR=/etc/warden/upsnap/ssh
KEY="$KEY_DIR/id_ed25519"

mkdir -p "$KEY_DIR" && chmod 700 "$KEY_DIR"
[ -f "$KEY" ] || ssh-keygen -q -t ed25519 -N "" -C "upsnap-$(hostname)" -f "$KEY"
chmod 600 "$KEY"

# Red del host = sin puerto publicado por Docker: el firewall sí lo filtra.
if command -v ufw >/dev/null 2>&1; then
  # shellcheck source=/dev/null
  [ -f "$ROOT/site/site.conf" ] && source "$ROOT/site/site.conf"
  # shellcheck source=/dev/null
  source "$ROOT/lib/core.sh"
  # shellcheck source=/dev/null
  source "$ROOT/modules/firewall.sh"
  lan="$(_lan_network "${WARDEN_LAN:-}" 2>/dev/null || warden_lan_detect 2>/dev/null)"
  [ -n "$lan" ] && ufw allow from "$lan" to any port 8090 proto tcp comment 'warden panel' >/dev/null
fi

ip="$(hostname -I 2>/dev/null | awk '{print $1}')"
cat <<MSG

   UpSnap: http://${ip:-<ip-del-server>}:8090
     Entrá ya y creá el usuario admin (el primero que entra lo crea).

   Para apagar un Windows desde UpSnap:
     1. En Windows (Terminal como administrador), activá OpenSSH Server y pegá
        en C:\\ProgramData\\ssh\\administrators_authorized_keys esta línea
        (solo sirve para apagar):
        command="shutdown /s /t 0",no-port-forwarding,no-agent-forwarding,no-X11-forwarding,no-pty $(cat "$KEY.pub")
     2. En UpSnap, en el equipo, "Shutdown command":
        ssh -i /keys/id_ed25519 -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=/app/pb_data/known_hosts <usuario>@<ip-del-equipo>
MSG
