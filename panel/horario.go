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
		render(w, "system_fragment.html", map[string]any{"Sys": s.gatherSystemView(), "Err": "Poné dos horas distintas en formato HH:MM."})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if out, err := s.runWarden(ctx, "horario", "on", apagar, prender); err != nil {
		render(w, "system_fragment.html", map[string]any{"Sys": s.gatherSystemView(), "Err": "No se pudo activar el horario: " + strings.TrimSpace(out)})
		return
	}
	render(w, "system_fragment.html", map[string]any{"Sys": s.gatherSystemView(), "Output": "Horario activo: se apaga a las " + apagar + " y prende a las " + prender + "."})
}

func (s *server) handleHorarioOff(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if out, err := s.runWarden(ctx, "horario", "off"); err != nil {
		render(w, "system_fragment.html", map[string]any{"Sys": s.gatherSystemView(), "Err": "No se pudo desactivar: " + strings.TrimSpace(out)})
		return
	}
	render(w, "system_fragment.html", map[string]any{"Sys": s.gatherSystemView(), "Output": "Horario desactivado: el servidor queda prendido siempre."})
}
