package main

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// horarioStatus es lo que imprime 'warden horario'.
type horarioStatus struct {
	Activo  bool   `json:"activo"`
	Apagar  string `json:"apagar"`
	Prender string `json:"prender"`
}

var horaRe = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

func (s *server) horarioStatus() horarioStatus {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var st horarioStatus
	if out, err := s.runWarden(ctx, "horario"); err == nil {
		_ = json.Unmarshal([]byte(strings.TrimSpace(out)), &st)
	}
	return st
}

func (s *server) handleHorarioOn(w http.ResponseWriter, r *http.Request) {
	apagar, prender := r.FormValue("apagar"), r.FormValue("prender")
	if !horaRe.MatchString(apagar) || !horaRe.MatchString(prender) || apagar == prender {
		s.renderSystemErr(w, "Poné dos horas distintas en formato HH:MM.")
		return
	}
	s.wardenStep(w, 30*time.Second, "No se pudo activar el horario: ",
		"Horario activo: se apaga a las "+apagar+" y prende a las "+prender+".", "horario", "on", apagar, prender)
}

func (s *server) handleHorarioOff(w http.ResponseWriter, r *http.Request) {
	s.wardenStep(w, 30*time.Second, "No se pudo desactivar: ",
		"Horario desactivado: el servidor queda prendido siempre.", "horario", "off")
}
