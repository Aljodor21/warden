package main

import (
	"context"
	"net/http"
	"os/exec"
	"sync"
	"time"
)

// bgCtx10min: tope de seguridad para procesos que esperan algo del usuario
// (ej. completar un login en el navegador) — si nadie lo termina, no queda
// corriendo para siempre.
func bgCtx10min() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 10*time.Minute)
}

// bgCtx3min: tope para procesos que NO esperan a un humano, solo pueden
// tardar por red/descarga (ej. registrar un runner).
func bgCtx3min() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 3*time.Minute)
}

// runInBackground corre un comando volcando su stdout/stderr en vivo al
// bgProcess (para que el panel lo muestre con polling), y marca 'done'
// al terminar. cmd.Stdin queda en nil (sin TTY) a propósito.
func runInBackground(ctx context.Context, proc *bgProcess, name string, args ...string) {
	defer proc.finish()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = nil
	cmd.Stdout = proc
	cmd.Stderr = proc
	_ = cmd.Run()
}

// renderLog dibuja el log de una tarea en segundo plano con su template: lo
// escrito hasta ahora y si sigue corriendo (mientras corre, se refresca solo).
func (b *bgProcess) renderLog(w http.ResponseWriter, tmpl string) {
	logText, running, done := b.snapshot()
	render(w, tmpl, map[string]any{"Log": logText, "Running": running, "Done": done})
}

// logHandler es la ruta GET que consulta ese log mientras la tarea corre.
func (b *bgProcess) logHandler(tmpl string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { b.renderLog(w, tmpl) }
}

// procsByTag guarda una tarea en segundo plano por app (instalar, actualizar):
// la misma app da siempre la misma tarea, así un segundo clic no lanza otra, y
// apps distintas no se pisan los logs.
type procsByTag struct {
	mu sync.Mutex
	m  map[string]*bgProcess
}

func (p *procsByTag) get(tag string) *bgProcess {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.m == nil {
		p.m = map[string]*bgProcess{}
	}
	b, ok := p.m[tag]
	if !ok {
		b = &bgProcess{}
		p.m[tag] = b
	}
	return b
}
