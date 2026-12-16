package main

import (
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func actualizacionesTemporales(t *testing.T, json string) {
	t.Helper()
	viejo := updatesFile
	updatesFile = filepath.Join(t.TempDir(), "updates.json")
	_ = os.WriteFile(updatesFile, []byte(json), 0o644)
	t.Cleanup(func() { updatesFile = viejo })
}

func getRuta(s *server, ruta string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	s.routes().ServeHTTP(rec, httptest.NewRequest("GET", ruta, nil))
	return rec
}

// La lista de Apps: lo que corre más lo tuyo (site/catalog) aunque esté caído;
// las recetas genéricas del repo que no están instaladas no aparecen.
func TestListaDeApps(t *testing.T) {
	s := catalogoTemporal(t)
	fakeCmd(t, "docker", `printf 'kuma\n'`)
	actualizacionesTemporales(t, `{"apps":{"kuma":"nueva","caida":true},"sin_revisar":["caida"]}`)
	_ = writeComponentFile(filepath.Join(s.repoCatalogDir, "kuma.component"), &Component{Tag: "kuma", Name: "Uptime Kuma", Container: "kuma"})
	_ = writeComponentFile(filepath.Join(s.repoCatalogDir, "noinstalada.component"), &Component{Tag: "noinstalada", Name: "No Instalada", Container: "noinstalada"})
	_ = writeComponentFile(filepath.Join(s.siteCatalogDir, "caida.component"), &Component{Tag: "caida", Name: "Mi App Caida", Container: "caida"})
	_ = writeComponentFile(filepath.Join(s.siteCatalogDir, "portafolio.component"), &Component{Tag: "portafolio", Name: "Portafolio CI", Install: "https://github.com/x/p"})
	rec := getRuta(s, "/catalog")
	body := rec.Body.String()
	if rec.Code != 200 {
		t.Fatalf("lista: %d", rec.Code)
	}
	for _, debe := range []string{"Uptime Kuma", "Mi App Caida", "Portafolio CI"} {
		if !strings.Contains(body, debe) {
			t.Errorf("la lista debe mostrar %q", debe)
		}
	}
	if strings.Contains(body, "No Instalada") {
		t.Error("una receta del repo sin instalar no va en la lista")
	}
	if !strings.Contains(body, "update-btn-kuma") || !strings.Contains(body, "versión nueva") {
		t.Error("kuma tiene versión nueva")
	}
}

// Editar: muestra la receta, sus puertos y el compose; una app que no existe
// es 404.
func TestFormularioEditar(t *testing.T) {
	s := catalogoTemporal(t)
	fakeCmd(t, "docker", `echo '3001/tcp -> 0.0.0.0:3001'`)
	_ = os.MkdirAll(filepath.Join(s.root, "stacks"), 0o755)
	_ = os.WriteFile(filepath.Join(s.root, "stacks", "kuma.yml"), []byte("services:\n  kuma-marca-del-test:\n"), 0o644)
	_ = writeComponentFile(filepath.Join(s.repoCatalogDir, "kuma.component"), &Component{Tag: "kuma", Name: "Uptime Kuma", Container: "kuma", Install: "stacks/kuma.yml"})
	_ = writeComponentFile(filepath.Join(s.repoCatalogDir, "sincompose.component"), &Component{Tag: "sincompose", Name: "Sin Compose", Install: "stacks/no-existe.yml"})

	body := getRuta(s, "/edit/kuma").Body.String()
	for _, debe := range []string{"Uptime Kuma", "kuma-marca-del-test", `name="compose_content"`, "stacks/kuma.yml", "3001"} {
		if !strings.Contains(body, debe) {
			t.Errorf("editar kuma debe mostrar %q", debe)
		}
	}
	if body := getRuta(s, "/edit/sincompose").Body.String(); !strings.Contains(body, "Sin Compose") || strings.Contains(body, `name="compose_content"`) {
		t.Error("sin archivo compose no hay editor de compose")
	}
	if body := getRuta(s, "/new/install").Body.String(); !strings.Contains(body, "<h1>Nueva app</h1>") || !strings.Contains(body, `action="/new/install"`) {
		t.Error("el formulario de app nueva")
	}
	if body := getRuta(s, "/edit/kuma").Body.String(); strings.Contains(body, "Nueva app") {
		t.Error("editar no es el formulario de app nueva")
	}
	if rec := getRuta(s, "/edit/noexiste"); rec.Code != 404 {
		t.Errorf("app que no existe: %d", rec.Code)
	}
}

// Guardar el compose desde el editor: solo .yml/.yaml sin "..", dentro de la
// carpeta de warden.
func TestGuardarCompose(t *testing.T) {
	s := catalogoTemporal(t)
	_ = os.MkdirAll(filepath.Join(s.root, "stacks"), 0o755)
	for _, mala := range []string{"", "../fuera.yml", "stacks/x.txt", "stacks/../../x.yml"} {
		if rec := postForm(s, "/edit/kuma/compose", url.Values{"compose_path": {mala}, "compose_content": {"x"}}); rec.Code != 400 {
			t.Errorf("ruta %q: %d, esperaba 400", mala, rec.Code)
		}
	}
	rec := postForm(s, "/edit/kuma/compose", url.Values{"compose_path": {"stacks/kuma.yaml"}, "compose_content": {"services: {}\n"}})
	if rec.Code != 303 || rec.Header().Get("Location") != "/edit/kuma?saved=compose" {
		t.Errorf("guardar: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if b, _ := os.ReadFile(filepath.Join(s.root, "stacks", "kuma.yaml")); string(b) != "services: {}\n" {
		t.Errorf("contenido: %q", b)
	}
	if rec := postForm(s, "/edit/kuma/compose", url.Values{"compose_path": {"no-existe/x.yml"}}); rec.Code != 500 {
		t.Errorf("carpeta que no existe: %d", rec.Code)
	}
}
