package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// cfZonas: una API de Cloudflare falsa que responde /zones y /zones/<id>.
// FALLA_CF=1 responde success=false.
func cfZonas(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ok := os.Getenv("FALLA_CF") != "1"
		switch r.URL.Path {
		case "/zones":
			json.NewEncoder(w).Encode(map[string]any{"success": ok, "result": []map[string]string{{"name": "ejemplo.co"}, {"name": ""}, {"name": "otro.site"}}})
		case "/zones/zona-del-cert":
			json.NewEncoder(w).Encode(map[string]any{"success": ok, "result": map[string]string{"name": "ejemplo.co"}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	withFakeCloudflareToken(t, srv.URL)
}

func TestCloudflareZones(t *testing.T) {
	sinTokenCF(t)
	if cloudflareZones() != nil {
		t.Error("sin token no hay zonas")
	}
	cfZonas(t)
	if got := cloudflareZones(); !reflect.DeepEqual(got, []string{"ejemplo.co", "otro.site"}) {
		t.Errorf("zonas: %v", got)
	}
	t.Setenv("FALLA_CF", "1")
	if cloudflareZones() != nil {
		t.Error("la API dice que falló")
	}
}

// El dominio del túnel: el zoneID del cert.pem, resuelto a nombre con la API.
func TestCloudflareTunnelDomain(t *testing.T) {
	dir := t.TempDir()
	viejo := cloudflaredCerts
	cloudflaredCerts = []string{filepath.Join(dir, "no-hay.pem"), filepath.Join(dir, "cert.pem")}
	t.Cleanup(func() { cloudflaredCerts = viejo })

	cfZonas(t)
	if cloudflareTunnelDomain() != "" {
		t.Error("sin cert no hay dominio")
	}
	_ = os.WriteFile(cloudflaredCerts[1], []byte(certConToken(`{"zoneID":"zona-del-cert"}`)), 0o600)
	if got := cloudflareTunnelDomain(); got != "ejemplo.co" {
		t.Errorf("dominio: %q", got)
	}
	t.Setenv("FALLA_CF", "1")
	if cloudflareTunnelDomain() != "" {
		t.Error("la API dice que falló")
	}
	t.Setenv("FALLA_CF", "0")
	_ = os.WriteFile(cloudflaredCerts[1], []byte(certConToken(`{"zoneID":"otra-zona"}`)), 0o600)
	if cloudflareTunnelDomain() != "" {
		t.Error("zona que la API no conoce")
	}
	_ = os.WriteFile(cloudflaredCerts[1], []byte(certConToken(`{"zoneID":"zona-del-cert"}`)), 0o600)
	sinTokenCF(t)
	if cloudflareTunnelDomain() != "" {
		t.Error("sin token no se puede preguntar")
	}
}

// Los subdominios publicados en el túnel, según config.yml de cloudflared.
func TestCloudflareIngressHosts(t *testing.T) {
	conTunel(t, false)
	if cloudflareIngressHosts() != nil {
		t.Error("sin config no hay hosts")
	}
	_ = os.WriteFile(cloudflaredConfig, []byte("tunnel: abc\ningress:\n  - hostname: docs.ejemplo.co\n    service: http://localhost:3000\n  - hostname:\n  -  hostname: raro\n  - hostname: vault.ejemplo.co\n  - service: http_status:404\n"), 0o644)
	if got := cloudflareIngressHosts(); !reflect.DeepEqual(got, []string{"docs.ejemplo.co", "vault.ejemplo.co"}) {
		t.Errorf("hosts: %v", got)
	}
}

func TestGuardarTokenCloudflare(t *testing.T) {
	s := catalogoTemporal(t)
	cfZonas(t)
	guardar := func(tok string) string {
		return postForm(s, "/system/cloudflare-token", url.Values{"token": {tok}}).Body.String()
	}
	if !strings.Contains(guardar("  "), "El token no puede estar vacío.") {
		t.Error("token vacío")
	}
	if !strings.Contains(guardar(" nuevo "), "Token guardado.") {
		t.Error("guardar")
	}
	if tok, _ := readCloudflareToken(); tok != "nuevo" {
		t.Errorf("token: %q", tok)
	}
	archivo := filepath.Join(t.TempDir(), "archivo")
	_ = os.WriteFile(archivo, nil, 0o644)
	cfTokenPathVar = filepath.Join(archivo, "token")
	if !strings.Contains(guardar("x"), "No pude guardar el token: ") {
		t.Error("no se puede guardar")
	}
}

func TestCloudflareTunnelID(t *testing.T) {
	conTunel(t, false)
	if cloudflareTunnelID() != "" {
		t.Error("sin config")
	}
	_ = os.WriteFile(cloudflaredConfig, []byte("credentials-file: x\ntunnel: 1234-abcd \n"), 0o644)
	if got := cloudflareTunnelID(); got != "1234-abcd" {
		t.Errorf("túnel: %q", got)
	}
	_ = os.WriteFile(cloudflaredConfig, []byte("ingress: []\n"), 0o644)
	if cloudflareTunnelID() != "" {
		t.Error("config sin túnel")
	}
}
