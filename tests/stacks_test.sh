#!/usr/bin/env bash
# Pruebas de modules/stacks.sh en modo dry-run (no toca docker).
# Correr: bash tests/stacks_test.sh
set -u
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck source=/dev/null
source "$HERE/lib/core.sh"
# shellcheck source=/dev/null
source "$HERE/modules/stacks.sh"

fallas=0
igual() { # <descripcion> <obtenido> <esperado>
  if [ "$2" = "$3" ]; then printf ' ok   %s\n' "$1"
  else printf ' FAIL %s: obtuve %q, esperaba %q\n' "$1" "$2" "$3"; fallas=$((fallas + 1)); fi
}
tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/stacks/app"; : > "$tmp/stacks/app/docker-compose.yml"
WARDEN_ROOT="$tmp"; WARDEN_DRY_RUN=1
catalog_load() { COMP_NAME="App"; COMP_INSTALL="stacks/app/docker-compose.yml"; COMP_PATHS=(); COMP_SECRETS=(); }

igual "instalación normal: up -d sin forzar" \
  "$(warden_stack_install app 2>&1 | grep -c 'up -d$')" 1
# 'warden update' fuerza: Compose v5 no recrea solo porque la imagen local cambió.
igual "WARDEN_FORCE_RECREATE=1: recrea" \
  "$(WARDEN_FORCE_RECREATE=1 warden_stack_install app 2>&1 | grep -c 'up -d --force-recreate$')" 1

[ "$fallas" -eq 0 ] && echo "todo ok" || { echo "$fallas fallas"; exit 1; }
