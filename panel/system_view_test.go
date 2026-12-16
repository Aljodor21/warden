package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// El dominio del túnel sale de los hosts que ya sirve (sin red). Solo si no hay
// hosts y hay token se pregunta a la API, y si la API no lo sabe se ofrecen las
// zonas de la cuenta para elegir.
func TestCloudflareDomain(t *testing.T) {
	llamadas := 0
	api := func(dom string) func() string { return func() string { llamadas++; return dom } }
	zonas := func() []string { return []string{"a.com", "b.com"} }
	casos := []struct {
		nombre         string
		set, token     bool
		hosts          []string
		apiDom         string
		dominio        string
		zonas          []string
		consultasA_API int
	}{
		{"sin túnel", false, true, nil, "x.com", "", nil, 0},
		{"de los hosts, sin red", true, true, []string{"vault.servelejo.site"}, "otro.com", "servelejo.site", nil, 0},
		{"túnel nuevo: pregunta a la API", true, true, nil, "servelejo.site", "servelejo.site", nil, 1},
		{"la API no sabe: ofrece zonas", true, true, nil, "", "", []string{"a.com", "b.com"}, 1},
		{"sin token no consulta", true, false, nil, "x.com", "", nil, 0},
	}
	for _, c := range casos {
		llamadas = 0
		dom, zs := cloudflareDomain(c.set, c.token, c.hosts, api(c.apiDom), zonas)
		if dom != c.dominio || !reflect.DeepEqual(zs, c.zonas) || llamadas != c.consultasA_API {
			t.Errorf("%s: dominio %q zonas %v consultas %d", c.nombre, dom, zs, llamadas)
		}
	}
}

func TestSecretsCount(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"2026-12-01.tar.age", "2026-12-08.tar.age", "notas.txt"} {
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if n := secretsCount(dir); n != 2 {
		t.Errorf("contó %d respaldos, esperaba 2", n)
	}
	if n := secretsCount(filepath.Join(dir, "no-existe")); n != 0 {
		t.Errorf("sin carpeta: %d", n)
	}
}

// estadoTemporal apunta los archivos de estado de /etc/warden a una carpeta
// del test: ningún test puede leer ni escribir el /etc de verdad.
func estadoTemporal(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	viejos := []string{ntfyURLFile, tailscaleExitFile, tailscaleSubnetFile}
	ntfyURLFile = filepath.Join(dir, "warden", "ntfy-url")
	tailscaleExitFile = filepath.Join(dir, "warden", "tailscale-exitnode")
	tailscaleSubnetFile = filepath.Join(dir, "warden", "tailscale-subnet")
	t.Cleanup(func() { ntfyURLFile, tailscaleExitFile, tailscaleSubnetFile = viejos[0], viejos[1], viejos[2] })
	return filepath.Join(dir, "warden")
}

// Tailscale: no instalado, instalado sin conectar (falla o no da IP), y
// conectado con su IP y los toggles que guarda warden.
func TestTailscaleSection(t *testing.T) {
	etc := estadoTemporal(t)
	sinCmd(t)
	var v SystemView
	tailscaleSection(&v)
	if v.TailscaleInstalled {
		t.Error("sin tailscale en el PATH no está instalado")
	}

	for _, cuerpo := range []string{"exit 1", "true"} {
		fakeCmd(t, "tailscale", cuerpo)
		v = SystemView{}
		tailscaleSection(&v)
		if !v.TailscaleInstalled || v.TailscaleConnected {
			t.Errorf("tailscale %q: instalado pero sin conectar: %+v", cuerpo, v)
		}
	}

	fakeCmd(t, "tailscale", "echo 100.101.102.103")
	fakeCmd(t, "ip", "echo '192.168.0.0/24 dev enp1s0 proto kernel scope link src 192.168.0.242'")
	v = SystemView{}
	tailscaleSection(&v)
	if !v.TailscaleConnected || v.TailscaleIP != "100.101.102.103" || v.TailscaleSuggestedSubnet != "192.168.0.0/24" ||
		v.TailscaleExitNode || v.TailscaleSubnetActive {
		t.Errorf("conectado, sin toggles: %+v", v)
	}

	if err := os.MkdirAll(etc, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(tailscaleExitFile, nil, 0o644)
	_ = os.WriteFile(tailscaleSubnetFile, []byte("192.168.0.0/24\n"), 0o644)
	v = SystemView{}
	tailscaleSection(&v)
	if !v.TailscaleExitNode || !v.TailscaleSubnetActive || v.TailscaleSubnet != "192.168.0.0/24" {
		t.Errorf("con exit node y subnet: %+v", v)
	}
}

// ntfy: si corre y no hay URL guardada, la detecta del puerto publicado y la
// guarda; apagado no detecta nada; con URL guardada la respeta.
func TestNtfySection(t *testing.T) {
	estadoTemporal(t)
	fakeCmd(t, "docker", `case "$3" in *Status*) echo "$NTFY_ESTADO" ;; *) echo 8080 ;; esac`)

	t.Setenv("NTFY_ESTADO", "exited")
	var v SystemView
	ntfySection(&v)
	if v.NtfyRunning || v.NtfyURL != "" {
		t.Errorf("apagado no debe detectar URL: %+v", v)
	}

	t.Setenv("NTFY_ESTADO", "running")
	v = SystemView{}
	ntfySection(&v)
	if !v.NtfyRunning || v.NtfyURL != "http://localhost:8080" || ntfyConfiguredURL() != "http://localhost:8080" {
		t.Errorf("corriendo sin URL: debe detectarla y guardarla: %+v (guardada %q)", v, ntfyConfiguredURL())
	}

	_ = os.WriteFile(ntfyURLFile, []byte("http://uburoom:8080\n"), 0o644)
	v = SystemView{}
	ntfySection(&v)
	if v.NtfyURL != "http://uburoom:8080" {
		t.Errorf("con URL guardada debe respetarla: %q", v.NtfyURL)
	}
}
