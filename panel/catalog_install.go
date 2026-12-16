package main

import (
	"net/http"
	"strings"
)

// installProcs: instalar varios componentes del catálogo sin que sus logs se pisen.
var installProcs procsByTag

// handleCatalogInstallStart: instala UN componente del catálogo genérico
// (ej. filebrowser) con un click — corre 'warden install-component <tag>',
// que es 'warden_stack_install' (modules/stacks.sh): crea sus carpetas de
// datos, genera secretos si necesita, y levanta su docker-compose. Nunca
// pregunta nada de forma interactiva, seguro de correr así.
func (s *server) handleCatalogInstallStart(w http.ResponseWriter, r *http.Request) {
	tag := strings.TrimSpace(r.PathValue("tag"))
	if tag == "" {
		http.Error(w, "Falta el tag.", http.StatusBadRequest)
		return
	}
	proc := installProcs.get(tag)
	if proc.start() {
		go func() {
			ctx, cancel := bgCtx3min()
			defer cancel()
			runInBackground(ctx, proc, "sudo", s.wardenBin, "install-component", tag)
		}()
	}
	s.renderCatalogInstallLog(w, tag)
}

func (s *server) handleCatalogInstallPoll(w http.ResponseWriter, r *http.Request) {
	s.renderCatalogInstallLog(w, strings.TrimSpace(r.URL.Query().Get("tag")))
}

func (s *server) renderCatalogInstallLog(w http.ResponseWriter, tag string) {
	logText, running, done := installProcs.get(tag).snapshot()
	render(w, "catalog_install_log.html", map[string]any{
		"Tag": tag, "Log": logText, "Running": running, "Done": done,
	})
}
