#!/usr/bin/env bash
# modules/nas.sh — gestión de usuarios del NAS genérico (Samba).
#
#   warden nas adduser <nombre> [clave]   — crea un usuario (clave aleatoria si no se da)
#   warden nas passwd  <nombre> [clave]   — cambia la clave de un usuario
#   warden nas deluser <nombre>           — elimina un usuario (no el 'warden' por defecto)
#   warden nas users                      — lista los usuarios (sin mostrar claves)
#
# Los usuarios viven en /etc/warden/nas/users.txt (nombre:clave, 600).
# Cada cambio regenera el override de compose y reinicia el contenedor 'nas'.

NAS_DIR="/etc/warden/nas"
NAS_USERS_FILE="$NAS_DIR/users.txt"
NAS_OVERRIDE="$NAS_DIR/docker-compose.override.yml"

_nas_seed() {
  mkdir -p "$NAS_DIR"
  [ -f "$NAS_USERS_FILE" ] && return 0
  local pass
  pass="$(grep '^NAS_PASSWORD=' /etc/warden/secrets/nas.env 2>/dev/null | cut -d= -f2)"
  [ -n "$pass" ] || pass="$(openssl rand -hex 16)"
  echo "warden:$pass" > "$NAS_USERS_FILE"
  chmod 600 "$NAS_USERS_FILE"
}

# Opciones del share: las mismas que tenía con dperson/samba (papelera .deleted,
# compatibilidad con macOS, archivos 0664 / carpetas 0775 del grupo smb).
NAS_SHARE_OPTS='read only = no; force user = warden; force group = smb; create mask = 0664; directory mask = 0775; force create mode = 0664; force directory mode = 0775; vfs objects = catia fruit recycle streams_xattr; recycle:repository = .deleted; recycle:keeptree = yes; recycle:versions = yes; recycle:maxsize = 0; veto files = /.apdisk/.DS_Store/.TemporaryItems/.Trashes/desktop.ini/ehthumbs.db/Network Trash Folder/Temporary Items/Thumbs.db/; delete veto files = yes'

# Nombres: van en el nombre de una variable (ACCOUNT_<nombre>) y en sed.
_nas_name_ok() { [[ "$1" =~ ^[a-z][a-z0-9_]{0,31}$ ]] || { warn "Nombre inválido '$1': minúsculas, números y _ (empieza con letra)"; return 1; }; }
# Claves: la imagen separa cuentas por espacios e interpreta \ ; compose interpola $.
_nas_pass_ok() { [[ "$1" =~ ^[A-Za-z0-9._@#%+=,!?*:/-]+$ ]] || { warn "Clave inválida: usá letras, números y . _ @ # % + = , ! ? * : / - (sin espacios)"; return 1; }; }

# Regenera el override (usuarios + share) y aplica con el instalador genérico.
# Formato de ghcr.io/servercontainers/samba: ACCOUNT_<nombre>=<clave> y
# SAMBA_VOLUME_CONFIG_<x>="[share]; opción = valor; ..." (';' = salto de línea).
_nas_apply() {
  local name pass valid=()
  while IFS=: read -r name pass; do
    [ -n "$name" ] || continue
    _nas_name_ok "$name" && _nas_pass_ok "$pass" || die "Usuario '$name' en $NAS_USERS_FILE: cambiale la clave con 'warden nas passwd $name'"
  done < "$NAS_USERS_FILE"
  {
    echo "services:"
    echo "  nas:"
    echo "    environment:"
    while IFS=: read -r name pass; do
      [ -n "$name" ] || continue
      echo "      ACCOUNT_$name: '$pass'"
      valid+=("$name")
    done < "$NAS_USERS_FILE"
    echo "      SAMBA_VOLUME_CONFIG_warden: '[warden]; path = /shares/warden; $NAS_SHARE_OPTS; valid users = ${valid[*]}'"
  } > "$NAS_OVERRIDE"
  chmod 600 "$NAS_OVERRIDE"

  # La imagen no arregla permisos: la carpeta tiene que ser escribible por el
  # grupo smb (101). En una instalación nueva Docker la crea como root.
  local share="${WARDEN_DATA:-/srv/warden}/nas"
  if [ "${WARDEN_DRY_RUN:-0}" != 1 ]; then
    mkdir -p "$share" && chgrp 101 "$share" && chmod g+rwxs "$share"
  fi

  warden_stack_install nas
}

# Reaplica el override actual (útil tras un fallo, sin re-agregar usuarios).
warden_nas_reload() { _nas_seed; _nas_apply; ok "NAS reaplicado"; }

warden_nas_adduser() {
  local name="$1" pass="${2:-$(openssl rand -hex 12)}"
  [ -n "$name" ] || { warn "Uso: warden nas adduser <nombre> [clave]"; return 1; }
  _nas_name_ok "$name" && _nas_pass_ok "$pass" || return 1
  _nas_seed
  grep -q "^$name:" "$NAS_USERS_FILE" && { warn "'$name' ya existe (usá: warden nas passwd $name)"; return 1; }
  echo "$name:$pass" >> "$NAS_USERS_FILE"
  _nas_apply
  ok "Usuario '$name' creado. Clave: $pass"
}

warden_nas_passwd() {
  local name="$1" pass="${2:-$(openssl rand -hex 12)}"
  [ -n "$name" ] || { warn "Uso: warden nas passwd <nombre> [clave]"; return 1; }
  _nas_name_ok "$name" && _nas_pass_ok "$pass" || return 1
  _nas_seed
  grep -q "^$name:" "$NAS_USERS_FILE" || { warn "No existe '$name' (usá: warden nas adduser)"; return 1; }
  sed -i "s/^$name:.*/$name:$pass/" "$NAS_USERS_FILE"
  _nas_apply
  ok "Clave de '$name' actualizada: $pass"
}

warden_nas_deluser() {
  local name="$1"
  [ -n "$name" ] || { warn "Uso: warden nas deluser <nombre>"; return 1; }
  _nas_name_ok "$name" || return 1
  [ "$name" = warden ] && { warn "No se puede borrar el usuario por defecto 'warden'"; return 1; }
  _nas_seed
  sed -i "/^$name:/d" "$NAS_USERS_FILE"
  _nas_apply
  ok "Usuario '$name' eliminado"
}

warden_nas_users() {
  _nas_seed
  if [ "${1:-}" = "-v" ] || [ "${1:-}" = "--show" ]; then
    cat "$NAS_USERS_FILE"   # nombre:clave
  else
    cut -d: -f1 "$NAS_USERS_FILE"
  fi
}
