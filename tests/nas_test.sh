#!/usr/bin/env bash
# Pruebas de modules/nas.sh (override para ghcr.io/servercontainers/samba).
# Correr: bash tests/nas_test.sh
set -u
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck source=/dev/null
source "$HERE/lib/core.sh"
# shellcheck source=/dev/null
source "$HERE/modules/nas.sh"

fallas=0
igual() { # <descripcion> <obtenido> <esperado>
  if [ "$2" = "$3" ]; then printf ' ok   %s\n' "$1"
  else printf ' FAIL %s: obtuve %q, esperaba %q\n' "$1" "$2" "$3"; fallas=$((fallas + 1)); fi
}
tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
NAS_DIR="$tmp"; NAS_USERS_FILE="$tmp/users.txt"; NAS_OVERRIDE="$tmp/override.yml"
export WARDEN_DRY_RUN=1
INSTALLS=0
warden_stack_install() { INSTALLS=$((INSTALLS + 1)); }

echo "warden:abc123" > "$NAS_USERS_FILE"
warden_nas_adduser alejo 'Clave.Segura-1' >/dev/null 2>&1
igual "adduser aplica"               "$INSTALLS" 1
igual "cuenta warden"                "$(grep -c "ACCOUNT_warden: 'abc123'" "$NAS_OVERRIDE")" 1
igual "cuenta alejo"                 "$(grep -c "ACCOUNT_alejo: 'Clave.Segura-1'" "$NAS_OVERRIDE")" 1
igual "valid users con los dos"      "$(grep -o 'valid users = [a-z ]*' "$NAS_OVERRIDE")" "valid users = warden alejo"
igual "sin flags de dperson"         "$(grep -c 'command:' "$NAS_OVERRIDE")" 0
igual "override privado"             "$(stat -c %a "$NAS_OVERRIDE")" 600

igual "nombre con mayúscula: no"     "$(warden_nas_adduser Pepe x >/dev/null 2>&1; echo $?)" 1
igual "nombre con ; : no"            "$(warden_nas_adduser 'a;b' x >/dev/null 2>&1; echo $?)" 1
igual "clave con espacio: no"        "$(warden_nas_adduser pepe 'a b' >/dev/null 2>&1; echo $?)" 1
igual "clave con \$: no"             "$(warden_nas_adduser pepe 'a$HOME' >/dev/null 2>&1; echo $?)" 1
igual "clave con comilla: no"        "$(warden_nas_adduser pepe "a'b" >/dev/null 2>&1; echo $?)" 1
igual "rechazados no tocan nada"     "$INSTALLS" 1
igual "clave aleatoria es válida"    "$(_nas_pass_ok "$(openssl rand -hex 12)" && echo si)" si

warden_nas_passwd alejo 'Otra#2' >/dev/null 2>&1
igual "passwd cambia la clave"       "$(grep -c "ACCOUNT_alejo: 'Otra#2'" "$NAS_OVERRIDE")" 1
warden_nas_deluser alejo >/dev/null 2>&1
igual "deluser la saca"              "$(grep -c ACCOUNT_alejo "$NAS_OVERRIDE")/$(grep -o 'valid users = [a-z ]*' "$NAS_OVERRIDE")" "0/valid users = warden"
igual "warden no se borra"           "$(warden_nas_deluser warden >/dev/null 2>&1; echo $?)" 1

echo "viejo:con espacio" >> "$NAS_USERS_FILE"
igual "clave vieja inválida: no aplica" "$( (_nas_apply) >/dev/null 2>&1; echo $?)" 1

# post-install detecta el override de dperson para migrarlo.
printf 'services:\n  nas:\n    command:\n      - "-p"\n' > "$tmp/viejo.yml"
igual "detecta override viejo"       "$(grep -q '^    command:' "$tmp/viejo.yml" && echo si)" si
igual "el nuevo no se toma por viejo" "$(grep -q '^    command:' "$NAS_OVERRIDE" && echo si || echo no)" no

[ "$fallas" -eq 0 ] && echo "todo ok" || { echo "$fallas fallas"; exit 1; }
