package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// La memoria de los contenedores, de mayor a menor, según docker stats.
func TestContainerMemStats(t *testing.T) {
	sinCmd(t)
	if containerMemStats() != nil {
		t.Error("sin docker")
	}
	fakeCmd(t, "docker", `printf 'kuma\t12.5MiB / 1.9GiB\nimmich\t1.2GiB / 1.9GiB\n\nroto\nredis\t800KiB / 1.9GiB\n'`)
	var nombres, mems []string
	for _, c := range containerMemStats() {
		nombres, mems = append(nombres, c.Name), append(mems, c.Mem)
	}
	if !reflect.DeepEqual(nombres, []string{"immich", "kuma", "redis"}) || !reflect.DeepEqual(mems, []string{"1.2GiB", "12.5MiB", "800KiB"}) {
		t.Errorf("orden por memoria: %v %v", nombres, mems)
	}
}

func TestPanelMemBytes(t *testing.T) {
	procFalso(t, map[string]string{"self/status": "Name:\tpanel\nVmRSS:\t   20480 kB\n"})
	if got := panelMemBytes(); got != 20480*1024 {
		t.Errorf("memoria del panel: %d", got)
	}
	procFalso(t, map[string]string{"self/status": "VmRSS: 7\n"})
	if panelMemBytes() != 7*1024 {
		t.Error("VmRSS sin unidad")
	}
	procFalso(t, map[string]string{"self/status": "Name:\tpanel\nVmRSS:\n"})
	if panelMemBytes() != 0 {
		t.Error("VmRSS sin valor")
	}
	procFalso(t, nil)
	if panelMemBytes() != 0 {
		t.Error("sin archivo")
	}
}

// Borrar todo pide escribir BORRAR, corre 'warden reset --yes' en segundo
// plano y no lanza dos a la vez.
func TestResetHandler(t *testing.T) {
	s := catalogoTemporal(t)
	if b := postForm(s, "/system/reset", url.Values{"confirm": {"borrar"}}).Body.String(); !strings.Contains(b, "Confirmación incorrecta.") {
		t.Error("confirmación incorrecta")
	}
	if log, _, _ := s.resetProc.snapshot(); log != "" {
		t.Errorf("sin confirmar no corre nada: %q", log)
	}
	if b := postForm(s, "/system/reset", url.Values{"confirm": {"BORRAR"}}).Body.String(); !strings.Contains(b, `hx-trigger="every`) {
		t.Error("al lanzarlo muestra el progreso")
	}
	if log := esperarTarea(t, &s.resetProc); !strings.Contains(log, "salida de warden reset --yes") {
		t.Errorf("debe correr warden reset --yes:\n%s", log)
	}
	s.resetProc.start()
	if b := postForm(s, "/system/reset", url.Values{"confirm": {"BORRAR"}}).Body.String(); !strings.Contains(b, `hx-trigger="every`) {
		t.Error("con uno en curso muestra su progreso")
	}
	s.resetProc.finish()
}

// Cambiar la zona horaria: valida el nombre, la aplica con timedatectl y la
// usa el panel desde ese momento.
func TestZonaHoraria(t *testing.T) {
	s := catalogoTemporal(t)
	viejo := time.Local
	t.Cleanup(func() { time.Local = viejo })
	fakeCmd(t, "timedatectl", `[ "$FALLA" = 1 ] && { echo "sin permiso"; exit 1; }; true`)
	for _, mala := range []string{"", "Marte/Olympus"} {
		if b := postForm(s, "/system/timezone", url.Values{"tz": {mala}}).Body.String(); !strings.Contains(b, "Zona horaria inválida: "+mala) {
			t.Errorf("zona %q", mala)
		}
	}
	t.Setenv("FALLA", "1")
	if b := postForm(s, "/system/timezone", url.Values{"tz": {"America/Bogota"}}).Body.String(); !strings.Contains(b, "Error al cambiar zona: sin permiso") || time.Local.String() == "America/Bogota" {
		t.Error("timedatectl falla: no cambia nada")
	}
	t.Setenv("FALLA", "0")
	if b := postForm(s, "/system/timezone", url.Values{"tz": {"America/Bogota"}}).Body.String(); !strings.Contains(b, "Zona horaria cambiada a America/Bogota") || time.Local.String() != "America/Bogota" {
		t.Errorf("cambiar zona: %v", time.Local)
	}
}

// Probar ntfy: manda la notificación a <url>/warden con su título.
func TestNtfyTest(t *testing.T) {
	estadoTemporal(t)
	s := catalogoTemporal(t)
	if b := postForm(s, "/system/ntfy-test", nil).Body.String(); !strings.Contains(b, "Sin URL configurada.") {
		t.Error("sin URL")
	}
	var titulo, ruta string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		titulo, ruta = r.Header.Get("Title"), r.URL.Path
	}))
	_ = os.MkdirAll(filepath.Dir(ntfyURLFile), 0o755)
	_ = os.WriteFile(ntfyURLFile, []byte(srv.URL+"\n"), 0o644)
	if b := postForm(s, "/system/ntfy-test", nil).Body.String(); !strings.Contains(b, "Notificación enviada a "+srv.URL+"/warden") || ruta != "/warden" || titulo != "warden — prueba" {
		t.Errorf("enviar: ruta %q título %q", ruta, titulo)
	}
	srv.Close()
	if b := postForm(s, "/system/ntfy-test", nil).Body.String(); !strings.Contains(b, "Error al enviar: ") {
		t.Error("ntfy caído")
	}
	_ = os.WriteFile(ntfyURLFile, []byte("http://con espacio\n"), 0o644)
	if b := postForm(s, "/system/ntfy-test", nil).Body.String(); !strings.Contains(b, "Sin URL configurada.") {
		t.Error("URL que no se puede usar: queda el aviso de sin URL")
	}
}

// El log de instalar ntfy: si terminó bien, redibuja toda la sección; si hubo
// un error (o sigue corriendo), muestra el log.
func TestNtfyLog(t *testing.T) {
	s := catalogoTemporal(t)
	ver := func() *httptest.ResponseRecorder { return getRuta(s, "/system/ntfy-install-log") }
	s.ntfyProc.start()
	s.ntfyProc.Write([]byte("Instalando ntfy...\n"))
	if rec := ver(); rec.Header().Get("HX-Retarget") != "" || !strings.Contains(rec.Body.String(), "Instalando ntfy") {
		t.Error("corriendo: muestra el log")
	}
	s.ntfyProc.finish()
	if rec := ver(); rec.Header().Get("HX-Retarget") != "#system-status" || rec.Header().Get("HX-Reswap") != "innerHTML" {
		t.Error("terminó bien: redibuja la sección")
	}
	for _, malo := range []string{"! no pude bajar la imagen\n", "paso\n! falló\n", "docker: command not found\n", "image not found\n", "Error: x\n", "error de red\n"} {
		s.ntfyProc.start()
		s.ntfyProc.Write([]byte(malo))
		s.ntfyProc.finish()
		if rec := ver(); rec.Header().Get("HX-Retarget") != "" || !strings.Contains(rec.Body.String(), "Algo falló") {
			t.Errorf("log con error %q: no debe darlo por bueno", malo)
		}
	}
}

// El log de la VPN: si terminó y tailscale ya conectó, redibuja la sección.
func TestVPNLog(t *testing.T) {
	s := catalogoTemporal(t)
	fakeCmd(t, "tailscale", `[ "$CONECTADO" = 1 ] && echo 100.64.0.1; true`)
	s.vpnProc.start()
	s.vpnProc.Write([]byte("Abrí este link para entrar\n"))
	s.vpnProc.finish()
	if rec := getRuta(s, "/system/vpn-log"); rec.Header().Get("HX-Retarget") != "" || !strings.Contains(rec.Body.String(), "Abrí este link") {
		t.Error("terminó sin conectar: muestra el log")
	}
	t.Setenv("CONECTADO", "1")
	if rec := getRuta(s, "/system/vpn-log"); rec.Header().Get("HX-Retarget") != "#system-status" {
		t.Error("conectado: redibuja la sección")
	}
	s.vpnProc.start()
	if rec := getRuta(s, "/system/vpn-log"); rec.Header().Get("HX-Retarget") != "" {
		t.Error("corriendo: todavía no redibuja aunque tailscale ya responda")
	}
	s.vpnProc.finish()
}

// esperarTarea espera a que una tarea en segundo plano termine y devuelve su
// log; falla si no termina en 2 s.
func esperarTarea(t *testing.T, b *bgProcess) string {
	t.Helper()
	for i := 0; i < 200; i++ {
		if log, _, done := b.snapshot(); done {
			return log
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("la tarea no terminó")
	return ""
}
