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
	"time"
)

// dockerAnotador: un docker falso que anota cada llamada; si FALLA_DOCKER=1 falla.
func dockerAnotador(t *testing.T) (llamadas func() string) {
	t.Helper()
	f := filepath.Join(t.TempDir(), "llamadas")
	fakeCmd(t, "docker", `echo "docker $*" >> `+f+`; [ "$FALLA_DOCKER" = 1 ] && exit 1; exit 0`)
	return func() string { b, _ := os.ReadFile(f); return string(b) }
}

func secretosTemporales(t *testing.T) string {
	t.Helper()
	viejo := secretsEnvDir
	secretsEnvDir = t.TempDir()
	t.Cleanup(func() { secretsEnvDir = viejo })
	return secretsEnvDir
}

// Borrar una app: compose down (con sus secretos si tiene), o docker rm si no
// hay compose o falla; borra el stack importado pero nunca una receta del repo;
// una app desplegada por CI/CD no se toca.
func TestStopAndCleanApp(t *testing.T) {
	s := catalogoTemporal(t)
	sec := secretosTemporales(t)
	llamadas := dockerAnotador(t)
	stack := filepath.Join(s.root, "site", "stacks", "kuma")
	_ = os.MkdirAll(stack, 0o755)
	_ = os.WriteFile(filepath.Join(stack, "docker-compose.yml"), nil, 0o644)

	s.stopAndCleanApp(&Component{Install: "https://github.com/x/y", Container: "y"}, "y")
	if llamadas() != "" {
		t.Errorf("una app desplegada por CI/CD no se toca: %q", llamadas())
	}

	s.stopAndCleanApp(&Component{Install: "site/stacks/kuma/docker-compose.yml", Container: "kuma"}, "kuma")
	if want := "docker compose -f " + stack + "/docker-compose.yml down --rmi all --volumes\n"; llamadas() != want {
		t.Errorf("compose:\n%s\nesperaba\n%s", llamadas(), want)
	}
	if _, err := os.Stat(stack); !os.IsNotExist(err) {
		t.Error("el stack importado debe borrarse")
	}

	repo := filepath.Join(s.root, "stacks", "immich.yml")
	_ = os.MkdirAll(filepath.Dir(repo), 0o755)
	_ = os.WriteFile(repo, nil, 0o644)
	_ = os.WriteFile(filepath.Join(sec, "immich.env"), nil, 0o600)
	t.Setenv("FALLA_DOCKER", "1")
	before := llamadas()
	s.stopAndCleanApp(&Component{Install: "stacks/immich.yml", Container: "immich_server"}, "immich")
	want := "docker compose -f " + repo + " --env-file " + sec + "/immich.env down --rmi all --volumes\ndocker rm -f immich_server\n"
	if got := strings.TrimPrefix(llamadas(), before); got != want {
		t.Errorf("compose que falla, con secretos:\n%s\nesperaba\n%s", got, want)
	}
	if _, err := os.Stat(repo); err != nil {
		t.Error("una receta del repo nunca se borra")
	}

	t.Setenv("FALLA_DOCKER", "0")
	before = llamadas()
	s.stopAndCleanApp(&Component{Container: "suelto"}, "suelto")
	s.stopAndCleanApp(&Component{Install: "site/stacks/nada/docker-compose.yml"}, "nada")
	if got := strings.TrimPrefix(llamadas(), before); got != "docker rm -f suelto\n" {
		t.Errorf("sin compose: %q", got)
	}
}

func cfBorrador(t *testing.T) *bool {
	t.Helper()
	borro := new(bool)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "DELETE":
			*borro = true
			json.NewEncoder(w).Encode(map[string]any{"success": true})
		case strings.Contains(r.URL.Path, "dns_records"):
			json.NewEncoder(w).Encode(map[string]any{"success": true, "result": []map[string]string{{"id": "r1"}}})
		default:
			json.NewEncoder(w).Encode(map[string]any{"success": true, "result": []map[string]string{{"id": "z1", "name": "ejemplo.co"}}})
		}
	}))
	t.Cleanup(srv.Close)
	withFakeCloudflareToken(t, srv.URL)
	return borro
}

func sinTokenCF(t *testing.T) {
	t.Helper()
	viejo := cfTokenPathVar
	cfTokenPathVar = filepath.Join(t.TempDir(), "no-hay")
	t.Cleanup(func() { cfTokenPathVar = viejo })
}

// Borrar desde el panel: solo apps de site/catalog; si tiene subdominio y no
// hay token pide el token (o seguir sin borrar el DNS); con token borra el
// registro DNS y republica el túnel.
func TestBorrarApp(t *testing.T) {
	s := catalogoTemporal(t)
	dockerAnotador(t)
	sinTokenCF(t)
	comp := func(c *Component) string {
		p := filepath.Join(s.siteCatalogDir, c.Tag+".component")
		_ = writeComponentFile(p, c)
		return p
	}
	_ = writeComponentFile(filepath.Join(s.repoCatalogDir, "generica.component"), &Component{Tag: "generica"})
	if rec := postForm(s, "/delete/generica", nil); rec.Code != 403 {
		t.Errorf("una receta del repo no se borra: %d", rec.Code)
	}

	p := comp(&Component{Tag: "simple", Name: "Simple"})
	rec := postForm(s, "/delete/simple", nil)
	if _, err := os.Stat(p); !os.IsNotExist(err) || rec.Code != 200 || !strings.Contains(rec.Body.String(), "Simple") {
		t.Errorf("borrar sin subdominio: %d", rec.Code)
	}

	p = comp(&Component{Tag: "web", Name: "Web", CFHost: "web.ejemplo.co"})
	rec = postForm(s, "/delete/web", nil)
	if _, err := os.Stat(p); err != nil || !strings.Contains(rec.Body.String(), "web.ejemplo.co") {
		t.Errorf("con subdominio y sin token debe pedir el token sin borrar nada: %v", err)
	}
	rec = postForm(s, "/delete/web", url.Values{"skip_token": {"1"}})
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Error("seguir sin token debe borrar igual")
	}
	if b := rec.Body.String(); !strings.Contains(b, "salida de warden publish") || strings.Contains(b, "No pude actualizar el túnel") {
		t.Errorf("al borrar una app con subdominio se republica el túnel:\n%s", b)
	}

	// Si el archivo no se puede borrar, se avisa.
	p = comp(&Component{Tag: "trabada", Name: "Trabada"})
	_ = os.Chmod(s.siteCatalogDir, 0o555)
	rec = postForm(s, "/delete/trabada", nil)
	_ = os.Chmod(s.siteCatalogDir, 0o755)
	if rec.Code != 500 || !strings.Contains(rec.Body.String(), "No pude borrar el archivo: ") {
		t.Errorf("archivo que no se puede borrar: %d %q", rec.Code, rec.Body.String())
	}
	if rec := postForm(s, "/delete/trabada", nil); strings.Contains(rec.Body.String(), "No pude actualizar el túnel") || strings.Contains(rec.Body.String(), "salida de warden publish") {
		t.Error("sin subdominio no se republica nada")
	}

	if rec := postForm(s, "/delete/web/with-token", url.Values{"token": {" "}}); rec.Code != 400 {
		t.Errorf("token vacío: %d", rec.Code)
	}
	archivo := filepath.Join(t.TempDir(), "archivo")
	_ = os.WriteFile(archivo, nil, 0o644)
	cfTokenPathVar = filepath.Join(archivo, "token") // carpeta que es un archivo: no se puede guardar
	if rec := postForm(s, "/delete/web/with-token", url.Values{"token": {"tok"}}); rec.Code != 500 || !strings.Contains(rec.Body.String(), "No pude guardar el token: ") {
		t.Errorf("token que no se puede guardar: %d", rec.Code)
	}
	borro := cfBorrador(t)
	if rec := postForm(s, "/delete/noexiste/with-token", url.Values{"token": {"tok"}}); rec.Code != 404 {
		t.Errorf("app que ya no está: %d", rec.Code)
	}
	p = comp(&Component{Tag: "blog", Name: "Blog", CFHost: "blog.ejemplo.co"})
	postForm(s, "/delete/blog/with-token", url.Values{"token": {"tok-nuevo"}})
	if _, err := os.Stat(p); !os.IsNotExist(err) || !*borro {
		t.Errorf("con token: borra la app (%v) y el DNS (%v)", err, *borro)
	}
	if tok, _ := readCloudflareToken(); tok != "tok-nuevo" {
		t.Errorf("el token queda guardado para la próxima: %q", tok)
	}
}

func TestContainerPortsYCorriendo(t *testing.T) {
	sinCmd(t)
	if containerPorts("x") != nil || containerPorts("") != nil || len(runningContainers()) != 0 {
		t.Error("sin docker")
	}
	fakeCmd(t, "docker", `case "$1" in
port) printf '53/tcp -> 0.0.0.0:54\n53/tcp -> [::]:54\n53/udp -> 0.0.0.0:54\nraro\n80/tcp -> sinpuerto\n80/tcp -> 0.0.0.0:\n' ;;
ps) printf 'docmost\n\n  kuma  \n' ;;
esac`)
	want := []PortMap{{Host: "54", Container: "53", Proto: "tcp"}, {Host: "54", Container: "53", Proto: "udp"}}
	if got := containerPorts("adguard"); !reflect.DeepEqual(got, want) {
		t.Errorf("puertos (ipv4 e ipv6 una sola vez): %+v", got)
	}
	if got := runningContainers(); !reflect.DeepEqual(got, map[string]bool{"docmost": true, "kuma": true}) {
		t.Errorf("corriendo: %v", got)
	}
}

// La velocidad de red: bytes de diferencia entre dos lecturas sobre el tiempo
// que pasó; la primera lectura y los contadores que bajan dan 0.
func TestNetRates(t *testing.T) {
	s := &server{}
	if d, u := s.netRates(Health{Nets: []NetInfo{{Rx: 1000, Tx: 500}}}); d != 0 || u != 0 {
		t.Errorf("primera lectura: %v %v", d, u)
	}
	s.lastNetTime = time.Now().Add(-2 * time.Second)
	d, u := s.netRates(Health{Nets: []NetInfo{{Rx: 3000, Tx: 600}, {Rx: 1000, Tx: 100}}})
	if d < 1400 || d > 1500 || u < 95 || u > 100 {
		t.Errorf("dos interfaces en 2 s: %v %v", d, u)
	}
	s.lastNetTime = time.Now().Add(-500 * time.Millisecond)
	if d, _ := s.netRates(Health{Nets: []NetInfo{{Rx: 4100, Tx: 700}}}); d < 50 || d > 200 { // margen por si la máquina va lenta
		t.Errorf("medio segundo: %v", d)
	}
	s.lastNetTime = time.Now().Add(-time.Second)
	if d, u := s.netRates(Health{Nets: []NetInfo{{Rx: 10, Tx: 10}}}); d != 0 || u != 0 {
		t.Errorf("contadores que bajan: %v %v", d, u)
	}
}
