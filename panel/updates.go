package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// updatesFile lo escribe 'warden updates' (una vez al día desde watch, o con
// el botón Revisar ahora).
const updatesFile = "/var/lib/warden/updates.json"

type updatesState struct {
	Revisado   string         `json:"revisado"`
	Apps       map[string]any `json:"apps"`        // "nueva" | "aldia" (o true/false en el formato viejo)
	SinRevisar []string       `json:"sin_revisar"` // la última consulta falló (ej. Docker Hub limitó)
}

func readUpdates() updatesState {
	var st updatesState
	if b, err := os.ReadFile(updatesFile); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	return st
}

// estado para la lista: "nueva", "aldia" o "" (sin datos).
func (u updatesState) estado(tag string) string {
	switch v := u.Apps[tag].(type) {
	case string:
		if v == "nueva" || v == "aldia" {
			return v
		}
	case bool:
		if v {
			return "nueva"
		}
		return "aldia"
	}
	return ""
}

func (u updatesState) fallo(tag string) bool {
	for _, t := range u.SinRevisar {
		if t == tag {
			return true
		}
	}
	return false
}

var (
	updateMu    sync.Mutex
	updateProcs = map[string]*bgProcess{}
)

func updateProc(tag string) *bgProcess {
	updateMu.Lock()
	defer updateMu.Unlock()
	p, ok := updateProcs[tag]
	if !ok {
		p = &bgProcess{}
		updateProcs[tag] = p
	}
	return p
}

// handleUpdateStart corre 'warden update <tag>' en segundo plano: backup,
// imagen nueva, recrear y esperar a que arranque. Puede tardar varios minutos
// (descarga + migraciones), por eso el tope es de 30 y no de 3.
func (s *server) handleUpdateStart(w http.ResponseWriter, r *http.Request) {
	tag := r.PathValue("tag")
	if !validTag(tag) {
		http.Error(w, "tag inválido", http.StatusBadRequest)
		return
	}
	proc := updateProc(tag)
	if proc.start() {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
			defer cancel()
			runInBackground(ctx, proc, "sudo", s.wardenBin, "update", tag)
		}()
	}
	renderUpdateLog(w, tag)
}

func (s *server) handleUpdatePoll(w http.ResponseWriter, r *http.Request) {
	tag := strings.TrimSpace(r.URL.Query().Get("tag"))
	if !validTag(tag) {
		http.Error(w, "tag inválido", http.StatusBadRequest)
		return
	}
	renderUpdateLog(w, tag)
}

func renderUpdateLog(w http.ResponseWriter, tag string) {
	logText, running, done := updateProc(tag).snapshot()
	ok := strings.HasSuffix(strings.TrimSpace(logText), "actualizada") // última línea de 'warden update' cuando sale bien
	boton := ""                                                        // sin tarea (ej. el panel se reinició): el botón queda como estaba
	switch {
	case running:
		boton = "corriendo"
	case done && ok:
		boton = "aldia"
	case done:
		boton = "nueva" // falló: se puede reintentar
	}
	render(w, "update_log.html", map[string]any{
		"Tag": tag, "Log": logText, "Running": running, "Done": done, "OK": ok, "Boton": boton,
	})
}

// handleUpdatesCheck: botón "Revisar ahora". Solo consulta los registros
// (unos segundos por imagen) y recarga la lista.
func (s *server) handleUpdatesCheck(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	if out, err := s.runWarden(ctx, "updates"); err != nil {
		render(w, "err_inline.html", map[string]any{"Err": "No se pudo revisar: " + strings.TrimSpace(out)})
		return
	}
	w.Header().Set("HX-Refresh", "true")
}
