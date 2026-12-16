package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os/exec"
	"strings"
	"time"
)

// lanStatus es lo que imprime 'warden lan'.
type lanStatus struct {
	Configurada string `json:"configurada"`
	Detectada   string `json:"detectada"`
	Coincide    bool   `json:"coincide"`
}

func (s *server) lanStatus() (lanStatus, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var st lanStatus
	out, err := s.runWarden(ctx, "lan")
	if err != nil {
		return st, err
	}
	err = json.Unmarshal([]byte(strings.TrimSpace(out)), &st)
	return st, err
}

func watchTimerActive() bool {
	return exec.Command("systemctl", "is-active", "--quiet", "warden-watch.timer").Run() == nil
}

// handleLanApply aplica la red DETECTADA en el servidor. A propósito no lee
// ninguna red del formulario: la única red que se puede aplicar desde el
// panel es la que el propio servidor ve, y 'warden firewall' además rechaza
// todo lo que no sea una red privada.
func (s *server) handleLanApply(w http.ResponseWriter, r *http.Request) {
	st, err := s.lanStatus()
	if err != nil || st.Detectada == "" {
		s.renderSystemErr(w, "No pude detectar la red del servidor.")
		return
	}
	s.wardenStep(w, 60*time.Second, "No se pudo aplicar la red: ",
		"Firewall actualizado para "+st.Detectada, "firewall", "--lan", st.Detectada)
}

func (s *server) handleWatchInstall(w http.ResponseWriter, r *http.Request) {
	s.wardenStep(w, 30*time.Second, "No se pudieron activar los avisos: ",
		"Avisos automáticos activos (cada 5 min).", "watch", "install")
}
