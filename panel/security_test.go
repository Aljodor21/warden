package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Lo que se escribe en el formulario de una app termina en un .component del
// que warden hace source como root. Ningun campo puede ejecutarse al cargarlo,
// y todo tiene que volver igual (salvo los saltos de linea, que se aplanan).
func TestComponentFileNoEjecutaNadaAlHacerSource(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("sin bash no se puede probar el source")
	}
	dir := t.TempDir()
	marca := filepath.Join(dir, "EJECUTADO")
	ataque := "Mi app $(touch " + marca + ") `touch " + marca + "` \\\" fin\\"
	c := &Component{
		Tag: "demo", Kind: "none", Comment: "comentario\nCOMP_NAME=\"$(touch " + marca + ")\"",
		Name: ataque, Note: "precio $5 y \"comillas\"", Paths: []string{"/srv/$(touch " + marca + ")"},
	}
	f := filepath.Join(dir, "demo.component")
	if err := writeComponentFile(f, c); err != nil {
		t.Fatal(err)
	}

	out, err := exec.Command(bash, "-c", `source "$1"; printf '%s\n%s\n%s' "$COMP_NAME" "$COMP_NOTE" "${COMP_PATHS[0]}"`, "_", f).CombinedOutput()
	if err != nil {
		t.Fatalf("bash no pudo cargar el archivo: %v\n%s", err, out)
	}
	if _, err := os.Stat(marca); err == nil {
		t.Fatal("un campo se EJECUTO al hacer source del .component")
	}
	want := ataque + "\n" + c.Note + "\n" + c.Paths[0]
	if string(out) != want {
		t.Errorf("bash leyo otra cosa:\n got %q\nwant %q", out, want)
	}

	// El parser del panel tiene que leer lo mismo que bash.
	back, err := parseComponentFile(f)
	if err != nil {
		t.Fatal(err)
	}
	if back.Name != c.Name || back.Note != c.Note || back.Paths[0] != c.Paths[0] {
		t.Errorf("ida y vuelta distinta: %+v", back)
	}
	if strings.Contains(back.Comment, "\n") || back.Name != ataque {
		t.Errorf("el salto de linea del comentario se colo como otra linea: %+v", back)
	}
}

func TestGuardarAppPideAdmin(t *testing.T) {
	root := t.TempDir()
	s := &server{root: root, siteCatalogDir: root + "/site/catalog", adminSess: newAdminSessions(), passwordHash: "x"}
	mux := s.routes()

	for _, ruta := range []string{"/edit/demo", "/new/install", "/new/deploy", "/publish"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", ruta, strings.NewReader("tag=demo&name=x&kind=none"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s sin modo admin devolvio %d, esperaba 403", ruta, rec.Code)
		}
	}
	if _, err := os.Stat(s.siteCatalogDir + "/demo.component"); err == nil {
		t.Error("sin modo admin no se debe escribir ningun .component")
	}
}

func TestSameOriginCortaCSRF(t *testing.T) {
	h := sameOrigin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }))
	casos := []struct {
		metodo, origin, referer string
		want                    int
	}{
		{"POST", "http://uburoom", "", http.StatusOK},
		{"POST", "", "http://uburoom/catalog", http.StatusOK},
		{"POST", "", "", http.StatusOK}, // curl o script local: no hay navegador ajeno
		{"POST", "https://malo.example", "", http.StatusForbidden},
		{"POST", "null", "", http.StatusForbidden},
		{"POST", "", "https://malo.example/x", http.StatusForbidden},
		{"POST", "http://uburoom.evil", "", http.StatusForbidden},
		{"GET", "https://malo.example", "", http.StatusOK}, // los GET no cambian nada
	}
	for _, c := range casos {
		req := httptest.NewRequest(c.metodo, "http://uburoom/edit/demo", nil)
		if c.origin != "" {
			req.Header.Set("Origin", c.origin)
		}
		if c.referer != "" {
			req.Header.Set("Referer", c.referer)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("%s origin=%q referer=%q: %d, esperaba %d", c.metodo, c.origin, c.referer, rec.Code, c.want)
		}
	}
}

// Sin modo admin, un botón que lo necesita tiene que avisar junto al botón:
// 403 con el texto y la marca X-Warden-Admin para que el navegador abra la
// ventana de la clave. Antes se redibujaba la sección con el aviso arriba de
// todo (o no salía nada) y parecía que el botón no hacía nada.
func TestAccionSinAdminAvisaJuntoAlBoton(t *testing.T) {
	s := &server{root: t.TempDir(), adminSess: newAdminSessions(), passwordHash: "x"}
	h := s.routes()
	rutas := []string{
		"/app/immich/update", "/updates/check", "/system/horario", "/system/horario-off",
		"/system/ntfy-test", "/backups/set-passfile", "/backups/now", "/nas/add",
		"/tienda/install", "/backups/restore", "/system/vpn", "/edit/immich/compose",
		"/edit/immich", "/new/install", "/new/deploy", "/publish", "/app/immich/env",
	}
	for _, ruta := range rutas {
		req := httptest.NewRequest("POST", ruta, strings.NewReader("apagar=23:30&prender=07:00"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("HX-Request", "true")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden || rec.Header().Get("X-Warden-Admin") != "1" ||
			!strings.Contains(rec.Body.String(), "modo admin") {
			t.Errorf("%s sin admin: código %d, X-Warden-Admin=%q, cuerpo %.80q",
				ruta, rec.Code, rec.Header().Get("X-Warden-Admin"), rec.Body.String())
		}
	}
}

// Guardar una app desde el panel no puede borrar COMP_CF_BLOCK: el formulario
// no tiene ese campo, y perderlo volvería a publicar /admin en internet.
func TestGuardarAppConservaCFBlock(t *testing.T) {
	root := t.TempDir()
	s := &server{root: root, siteCatalogDir: root + "/site/catalog", repoCatalogDir: root + "/catalog", adminSess: newAdminSessions()}
	for _, d := range []string{s.siteCatalogDir, s.repoCatalogDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	orig := &Component{Tag: "vault", Name: "Vault", Kind: "none", CFPort: "8222", CFBlock: []string{"/admin"}}
	if err := writeComponentFile(s.siteCatalogDir+"/vault.component", orig); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /edit/{tag}", s.handleEditSave)
	req := httptest.NewRequest("POST", "/edit/vault", strings.NewReader("tag=vault&name=Vault+editada&kind=none&cfport=8222"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	mux.ServeHTTP(httptest.NewRecorder(), req)

	back, err := parseComponentFile(s.siteCatalogDir + "/vault.component")
	if err != nil {
		t.Fatal(err)
	}
	if back.Name != "Vault editada" {
		t.Fatalf("no se guardó la edición: %+v", back)
	}
	if len(back.CFBlock) != 1 || back.CFBlock[0] != "/admin" {
		t.Errorf("se perdió COMP_CF_BLOCK al guardar: %q", back.CFBlock)
	}
}
