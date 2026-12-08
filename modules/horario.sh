#!/usr/bin/env bash
# modules/horario.sh — apagado automático a una hora y encendido a otra.
#
# El encendido lo hace el reloj del hardware (RTC): antes de apagar, rtcwake
# deja programada la alarma y el BIOS prende el equipo a esa hora. Necesita en
# el BIOS: Deep Sleep Control = Disabled y Auto On Time = Disabled (si no, el
# BIOS lo prende por su cuenta además de la alarma: encendido doble).
#
# Estado: /etc/warden/horario (existe = activo), con APAGAR y PRENDER en HH:MM.

HORARIO_FILE="/etc/warden/horario"
HORARIO_UNIT="/etc/systemd/system/warden-horario"

# ¿HH:MM válido (00:00 a 23:59)?
_horario_hora_ok() {
  [[ "$1" =~ ^([01][0-9]|2[0-3]):[0-5][0-9]$ ]]
}

# _horario_proximo <HH:MM> [ahora-epoch] — epoch de la próxima vez que el reloj
# marque esa hora (hoy si todavía no pasó, si no mañana).
_horario_proximo() {
  local ahora="${2:-$(date +%s)}" t
  t="$(date -d "$(date -d "@$ahora" +%F) $1" +%s)" || return 1
  [ "$t" -gt "$ahora" ] || t="$(date -d "$(date -d "@$ahora" +%F) $1 tomorrow" +%s)"
  echo "$t"
}

# warden horario — JSON con el estado. Solo lee: lo usa el panel.
warden_horario_status() {
  local APAGAR="" PRENDER="" activo=false
  if [ -f "$HORARIO_FILE" ]; then
    # shellcheck source=/dev/null
    . "$HORARIO_FILE"
    activo=true
  fi
  printf '{"activo":%s,"apagar":"%s","prender":"%s"}\n' "$activo" "$APAGAR" "$PRENDER"
}

# warden horario on <apagar HH:MM> <prender HH:MM>
warden_horario_on() {
  local apagar="${1:-}" prender="${2:-}"
  _horario_hora_ok "$apagar" && _horario_hora_ok "$prender" \
    || die "Uso: warden horario on <apagar HH:MM> <prender HH:MM>   (ej. 23:30 07:00)"
  [ "$apagar" != "$prender" ] || die "La hora de apagar y la de prender no pueden ser la misma."
  [ -w /sys/class/rtc/rtc0/wakealarm ] || [ "${WARDEN_DRY_RUN:-0}" = 1 ] \
    || die "Este equipo no tiene un reloj RTC con alarma (/sys/class/rtc/rtc0/wakealarm)."

  run "mkdir -p /etc/warden"
  run "printf 'APAGAR=\"%s\"\nPRENDER=\"%s\"\n' '$apagar' '$prender' > '$HORARIO_FILE'"
  if [ "${WARDEN_DRY_RUN:-0}" != 1 ]; then
    cat > "$HORARIO_UNIT.service" <<EOF
[Unit]
Description=warden horario: apagar y programar el encendido

[Service]
Type=oneshot
ExecStart=/usr/local/bin/warden horario apagar
EOF
    # Sin Persistent a propósito: si el equipo prende después de la hora de
    # apagar, un Persistent=true lo apagaría apenas arranca.
    cat > "$HORARIO_UNIT.timer" <<EOF
[Unit]
Description=warden horario: apagar a las $apagar

[Timer]
OnCalendar=*-*-* $apagar:00

[Install]
WantedBy=timers.target
EOF
  fi
  run "systemctl daemon-reload"
  run "systemctl enable --now warden-horario.timer"
  ok "Horario activo: se apaga a las $apagar y prende a las $prender."
  warn "Revisá el BIOS: Deep Sleep Control = Disabled y Auto On Time = Disabled."
}

# warden horario off — apaga el horario y borra la alarma que haya quedado.
warden_horario_off() {
  run "systemctl disable --now warden-horario.timer 2>/dev/null || true"
  run "rm -f '$HORARIO_UNIT.timer' '$HORARIO_UNIT.service' '$HORARIO_FILE'"
  run "systemctl daemon-reload"
  run "rtcwake -m disable >/dev/null 2>&1 || true"
  ok "Horario desactivado: el servidor queda prendido siempre."
}

# warden horario apagar — lo corre el timer. Espera a que termine un backup en
# curso, programa la alarma del RTC y apaga.
warden_horario_apagar() {
  [ -f "$HORARIO_FILE" ] || die "El horario no está activo."
  local PRENDER="" i despertar
  # shellcheck source=/dev/null
  . "$HORARIO_FILE"
  _horario_hora_ok "$PRENDER" || die "PRENDER inválido en $HORARIO_FILE"

  # Cortar un backup a la mitad deja un candado de restic; esperar hasta 1 h.
  for i in $(seq 1 120); do
    systemctl is-active --quiet warden-backup.service || break
    [ "$i" = 1 ] && log "Hay un backup corriendo: espero a que termine"
    sleep 30
  done

  despertar="$(_horario_proximo "$PRENDER")" || die "No pude calcular la hora de encendido"
  # -m no: solo programa la alarma, no suspende. -u: el RTC está en UTC.
  if ! run "rtcwake -m no -u -t $despertar"; then
    warden_notify "Apagado cancelado" "No pude programar el encendido de las $PRENDER, así que no apago." "high" "warning"
    die "rtcwake falló: no apago para no dejar el servidor apagado sin encendido programado"
  fi
  warden_notify "Apagando el servidor" "Vuelve a prender a las $PRENDER." "low" "zzz"
  log "Apagando; prende $(date -d "@$despertar" '+%F %R')"
  run "systemctl poweroff"
}

# warden horario [on <apagar> <prender> | off | apagar]
warden_horario() {
  case "${1:-}" in
    "")     warden_horario_status ;;
    on)     warden_horario_on "${2:-}" "${3:-}" ;;
    off)    warden_horario_off ;;
    apagar) warden_horario_apagar ;;
    *)      die "Uso: warden horario [on <apagar HH:MM> <prender HH:MM> | off]" ;;
  esac
}
