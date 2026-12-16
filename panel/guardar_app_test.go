package main

import (
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// catalogoTemporal: un warden con catálogo del repo y del sitio en una carpeta
// temporal, sin clave de admin (desbloqueado) y con un warden falso.
func catalogoTemporal(t *testing.T) *server {
	t.Helper()
	root := t.TempDir()
	s := &server{root: root, repoCatalogDir: filepath.Join(root, "catalog"), siteCatalogDir: filepath.Join(root, "site", "catalog"), adminSess: newAdminSessions()}
	_ = os.MkdirAll(s.repoCatalogDir, 0o755)
	_ = os.MkdirAll(s.siteCatalogDir, 0o755)
	wardenFalso(t, s)
	return s
}

func conTunel(t *testing.T, hay bool) {
	t.Helper()
	viejo := cloudflaredConfig
	cloudflaredConfig = filepath.Join(t.TempDir(), "config.yml")
	if hay {
		_ = os.WriteFile(cloudflaredConfig, nil, 0o644)
	}
	t.Cleanup(func() { cloudflaredConfig = viejo })
}

func postForm(s *server, ruta string, v url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", ruta, strings.NewReader(v.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	s.routes().ServeHTTP(rec, req)
	return rec
}

func leerComp(t *testing.T, s *server, tag string) *Component {
	t.Helper()
	c, err := parseComponentFile(filepath.Join(s.siteCatalogDir, tag+".component"))
	if err != nil {
		t.Fatalf("no quedó guardada %s: %v", tag, err)
	}
	return c
}

func TestGuardarAppTagInvalido(t *testing.T) {
	s := catalogoTemporal(t)
	defer func() {
		a, _ := os.ReadDir(s.siteCatalogDir)
		b, _ := os.ReadDir(s.repoCatalogDir)
		if f := append(a, b...); len(f) != 0 {
			t.Errorf("con un tag inválido no se guarda nada: %v", f)
		}
	}()
	for _, tag := range []string{"", "a b", "a/b", "a.b", "a\tb", "a\\b", "..", "a\x00b"} {
		for _, ruta := range []string{"/new/deploy", "/edit/x"} {
			if ruta == "/edit/x" {
				if tag == "" {
					continue // en /edit el tag sale de la ruta
				}
				ruta = "/edit/" + url.PathEscape(tag)
			}
			// 400, o 301 cuando el router de Go limpia un /edit/.. antes de llegar.
			if rec := postForm(s, ruta, url.Values{"tag": {tag}}); rec.Code != 400 && rec.Code != 301 {
				t.Errorf("%s con tag %q: %d, esperaba 400", ruta, tag, rec.Code)
			}
		}
	}
}

// Agregar una app desplegada por CI/CD: queda en site/catalog, fuera del
// backup, con el contenedor igual al tag si no se dice otro.
func TestNuevoDespliegue(t *testing.T) {
	s := catalogoTemporal(t)
	conTunel(t, false)
	rec := postForm(s, "/new/deploy", url.Values{"tag": {"portafolio"}, "name": {"Portafolio"}, "install": {" https://github.com/x/portafolio "}, "cfport": {"4321"}, "cfhost": {"yo.ejemplo.co"}})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Portafolio") {
		t.Fatalf("guardar: %d", rec.Code)
	}
	c := leerComp(t, s, "portafolio")
	if c.Kind != "none" || c.Container != "portafolio" || c.Install != "https://github.com/x/portafolio" || c.CFPort != "4321" || c.CFHost != "" || !strings.Contains(c.Note, "CI/CD") {
		t.Errorf("sin túnel no guarda subdominio, y el resto sí: %+v", c)
	}

	_ = writeComponentFile(filepath.Join(s.repoCatalogDir, "kuma.component"), &Component{Tag: "kuma", Name: "Kuma", CFPort: "3001"})
	if rec := postForm(s, "/new/deploy", url.Values{"tag": {"otra"}, "cfport": {"3001"}}); rec.Code != 409 || !strings.Contains(rec.Body.String(), "El puerto 3001 ya lo usa 'kuma'") {
		t.Errorf("puerto ocupado: %d %q", rec.Code, rec.Body.String())
	}

	conTunel(t, true)
	llamadas := filepath.Join(t.TempDir(), "llamadas")
	_ = os.WriteFile(s.wardenBin, []byte("#!/bin/sh\necho \"$*\" >> "+llamadas+"\n"), 0o755)
	postForm(s, "/new/deploy", url.Values{"tag": {"blog"}, "container": {"blog-web"}, "cfhost": {"blog.ejemplo.co"}})
	if c := leerComp(t, s, "blog"); c.CFHost != "blog.ejemplo.co" || c.Container != "blog-web" {
		t.Errorf("con túnel guarda el subdominio: %+v", c)
	}
	for i := 0; i < 50; i++ {
		if b, _ := os.ReadFile(llamadas); string(b) == "publish\n" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Error("con subdominio debe publicar el túnel en segundo plano")
}

// Editar una app: guarda en site/catalog, conserva el bloqueo de rutas del
// túnel que ya tenía (el formulario no lo trae) y publica si tiene subdominio.
func TestEditarApp(t *testing.T) {
	s := catalogoTemporal(t)
	conTunel(t, false)
	_ = writeComponentFile(filepath.Join(s.repoCatalogDir, "vault.component"), &Component{Tag: "vault", CFBlock: []string{"/admin"}})
	rec := postForm(s, "/edit/vault", url.Values{"name": {"Vault"}, "kind": {"files"}, "paths": {"/a\n/b"}, "cfhost": {"v.ejemplo.co"}, "cfport": {"8222"}})
	if rec.Code != 303 || rec.Header().Get("Location") != "/catalog" {
		t.Fatalf("guardar: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	c := leerComp(t, s, "vault")
	if c.Name != "Vault" || c.Kind != "files" || len(c.Paths) != 2 || c.CFHost != "" || c.CFPort != "8222" || len(c.CFBlock) != 1 || c.CFBlock[0] != "/admin" {
		t.Errorf("guardado (sin túnel, con el bloqueo del repo): %+v", c)
	}

	// El del sitio manda sobre el del repo.
	_ = writeComponentFile(filepath.Join(s.siteCatalogDir, "vault.component"), &Component{Tag: "vault", CFBlock: []string{"/sitio"}})
	postForm(s, "/edit/vault", url.Values{"name": {"Vault"}})
	if c := leerComp(t, s, "vault"); len(c.CFBlock) != 1 || c.CFBlock[0] != "/sitio" {
		t.Errorf("bloqueo del sitio: %+v", c.CFBlock)
	}

	conTunel(t, true)
	t.Setenv("WARDEN_SALIDA", "1")
	rec = postForm(s, "/edit/vault", url.Values{"cfhost": {"v.ejemplo.co"}})
	if rec.Code != 500 || !strings.Contains(rec.Body.String(), "Guardado, pero falló al publicar el túnel: salida de warden publish") {
		t.Errorf("publicar falla: %d %q", rec.Code, rec.Body.String())
	}
	if c := leerComp(t, s, "vault"); c.CFHost != "v.ejemplo.co" {
		t.Errorf("con túnel queda el subdominio aunque falle publicar: %+v", c)
	}
	t.Setenv("WARDEN_SALIDA", "0")
	if rec := postForm(s, "/edit/vault", url.Values{"cfhost": {"v.ejemplo.co"}}); rec.Code != 303 {
		t.Errorf("publicar bien: %d", rec.Code)
	}

	// Sin tag en la ruta sale del formulario.
	if rec := postForm(s, "/edit/", url.Values{"tag": {"nuevo"}}); rec.Code == 303 {
		leerComp(t, s, "nuevo")
	}
}
