package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Cada tarea en segundo plano tiene su ruta de log: muestra lo que la tarea
// escribió hasta ahora, con su propio template.
func TestLogsDeTareas(t *testing.T) {
	s := &server{adminSess: newAdminSessions()}
	h := s.routes()
	casos := []struct {
		ruta string
		proc *bgProcess
	}{
		{"/backups/now-log", &s.backupProc},
		{"/backups/disk/prepare-log", &s.diskPrep},
		{"/publish-log", &s.publishProc},
		{"/system/reset-log", &s.resetProc},
		{"/tienda/import-log", &s.tiendaProc},
		{"/system/cloudflare-log", &s.cfInit},
		{"/backups/restore-log", &s.restoreProc},
		{"/runner/register-log", &s.runnerReg},
	}
	for _, c := range casos {
		c.proc.start()
		c.proc.Write([]byte("paso de prueba en " + c.ruta + "\n"))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", c.ruta, nil))
		cuerpo := rec.Body.String()
		if rec.Code != 200 || !strings.Contains(cuerpo, "paso de prueba en "+c.ruta) || !strings.Contains(cuerpo, `hx-trigger="every`) {
			t.Errorf("%s corriendo: %d %.200q", c.ruta, rec.Code, cuerpo)
		}
		c.proc.finish()
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", c.ruta, nil))
		if strings.Contains(rec.Body.String(), `hx-trigger="every`) {
			t.Errorf("%s terminado: no debe seguir refrescándose", c.ruta)
		}
	}
}

// wardenFalso deja el PATH con solo un sudo y un warden falsos: el warden
// imprime sus argumentos y sale con $WARDEN_SALIDA. Nada más del sistema corre.
func wardenFalso(t *testing.T, s *server) {
	t.Helper()
	sinCmd(t)
	fakeCmd(t, "sudo", `exec "$@"`)
	dir := t.TempDir()
	s.wardenBin = filepath.Join(dir, "warden")
	if err := os.WriteFile(s.wardenBin, []byte("#!/bin/sh\necho \"salida de warden $*\"\nexit ${WARDEN_SALIDA:-0}\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// Los botones de Sistema corren 'warden ...' y redibujan la sección con lo que
// pasó: el mensaje de éxito, o el error con la salida de warden.
func TestBotonesDeSistema(t *testing.T) {
	s := &server{root: t.TempDir(), adminSess: newAdminSessions()}
	wardenFalso(t, s)
	h := s.routes()
	casos := []struct{ ruta, bien, mal string }{
		{"/system/horario-off", "Horario desactivado", "No se pudo desactivar: salida de warden horario off"},
		{"/system/watch-install", "Avisos automáticos activos", "No se pudieron activar los avisos: salida de warden watch install"},
		{"/system/secrets-init", "salida de warden secrets init", "Falló: salida de warden secrets init"},
		{"/system/secrets-save", "salida de warden secrets save", "Falló: salida de warden secrets save"},
		{"/system/cloudflare-reset", "salida de warden cloudflare-reset", "Falló: salida de warden cloudflare-reset"},
		{"/system/horario", "Horario activo: se apaga a las 23:30 y prende a las 07:00.", "No se pudo activar el horario: salida de warden horario on 23:30 07:00"},
	}
	for _, c := range casos {
		for _, salida := range []string{"0", "1"} {
			t.Setenv("WARDEN_SALIDA", salida)
			req := httptest.NewRequest("POST", c.ruta, strings.NewReader("apagar=23:30&prender=07:00"))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			want := c.bien
			if salida == "1" {
				want = c.mal
			}
			if !strings.Contains(rec.Body.String(), want) {
				t.Errorf("%s con salida %s: no dice %q", c.ruta, salida, want)
			}
		}
	}
}

func TestHumanBytes(t *testing.T) {
	for n, want := range map[int64]string{0: "0 B", 1023: "1023 B", 1024: "1.0 KB", 1536: "1.5 KB", 5 << 30: "5.0 GB"} {
		if got := humanBytes(n); got != want {
			t.Errorf("humanBytes(%d) = %q, esperaba %q", n, got, want)
		}
	}
}
