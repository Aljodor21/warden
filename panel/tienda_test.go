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
)

// tiendaFalsa sirve estas plantillas como si fueran las de la Tienda.
func tiendaFalsa(t *testing.T, cuerpo string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(cuerpo)) }))
	t.Cleanup(srv.Close)
	viejo := storeTemplatesURL
	storeTemplatesURL = srv.URL
	t.Cleanup(func() { storeTemplatesURL = viejo })
}

const plantillas = `{"templates":[
	{"type":1,"name":"uptime-kuma","title":"Uptime Kuma","categories":["Monitoreo","Otra"],"image":"louislam/uptime-kuma"},
	{"type":1,"title":"Jelly Fin!","image":"jellyfin/jellyfin"},
	{"type":1,"title":"Uptime Kuma","name":"uptime-kuma","image":"duplicada"},
	{"type":1,"title":"!!!","image":"sin-slug"},
	{"type":1,"name":"ntfy","title":"ntfy","categories":["Avisos"],"image":"binwiederhier/ntfy"}]}`

// La grilla de la Tienda: una entrada por slug, con su categoría y si ya la
// tenés (en site/catalog o corriendo).
func TestStoreApps(t *testing.T) {
	s := catalogoTemporal(t)
	tiendaFalsa(t, plantillas)
	fakeCmd(t, "docker", `echo ntfy`)
	_ = writeComponentFile(filepath.Join(s.siteCatalogDir, "jelly-fin.component"), &Component{Tag: "jelly-fin"})
	if got := s.installedTags(); !reflect.DeepEqual(got, map[string]bool{"jelly-fin": true, "ntfy": true}) {
		t.Errorf("instaladas: %v", got)
	}
	apps, err := s.storeApps()
	want := []StoreApp{
		{Title: "Uptime Kuma", Category: "Monitoreo", Tag: "uptime-kuma", Search: "uptime kuma monitoreo"},
		{Title: "Jelly Fin!", Tag: "jelly-fin", Search: "jelly fin! ", Installed: true},
		{Title: "ntfy", Category: "Avisos", Tag: "ntfy", Search: "ntfy avisos", Installed: true},
	}
	if err != nil || !reflect.DeepEqual(apps, want) {
		t.Errorf("grilla:\n%+v\nesperaba\n%+v (%v)", apps, want, err)
	}
	if tpl := s.storeTemplateByTag("jelly-fin"); tpl == nil || tpl.Image != "jellyfin/jellyfin" {
		t.Errorf("por slug del título: %+v", tpl)
	}
	if tpl := s.storeTemplateByTag("uptime-kuma"); tpl == nil || tpl.Image != "louislam/uptime-kuma" {
		t.Errorf("por slug del nombre, la primera: %+v", tpl)
	}
	if s.storeTemplateByTag("no-existe") != nil {
		t.Error("tag que no está")
	}

	sinRed := &server{}
	storeTemplatesURL = "http://127.0.0.1:1"
	if _, err := sinRed.storeApps(); err == nil || sinRed.storeTemplateByTag("ntfy") != nil {
		t.Error("sin red: error y sin plantilla")
	}
}

// wardenQueAnota: el warden falso anota sus argumentos y guarda una copia del
// último compose que recibió 'warden import'; IMPORT_FALLA=1 lo hace fallar.
func wardenQueAnota(t *testing.T, s *server) (llamadas, compose func() string) {
	t.Helper()
	f := filepath.Join(t.TempDir(), "llamadas")
	_ = os.WriteFile(s.wardenBin, []byte("#!/bin/sh\necho \"$*\" >> "+f+"\nif [ \"$1\" = import ]; then [ -f \"$2\" ] && /bin/cp \"$2\" "+f+".compose; [ \"$IMPORT_FALLA\" = 1 ] && exit 1; fi\nexit 0\n"), 0o755)
	leer := func(p string) func() string { return func() string { b, _ := os.ReadFile(p); return string(b) } }
	return leer(f), leer(f + ".compose")
}

// Importar a mano: pide tag y compose o URL; importa y después instala; si
// importar falla no instala; el compose temporal se borra al terminar.
func TestTiendaImportar(t *testing.T) {
	s := catalogoTemporal(t)
	llamadas, compose := wardenQueAnota(t, s)
	importar := func(v url.Values) string { return postForm(s, "/tienda/import", v).Body.String() }
	if !strings.Contains(importar(url.Values{"url": {"https://x/c.yml"}}), "Poné un nombre/tag para la app.") {
		t.Error("sin tag")
	}
	if !strings.Contains(importar(url.Values{"tag": {"app"}}), "Pegá el compose o una URL.") {
		t.Error("sin compose ni URL")
	}

	importar(url.Values{"tag": {"web"}, "url": {" https://x/c.yml "}})
	esperarTarea(t, &s.tiendaProc)
	if got := llamadas(); got != "import https://x/c.yml web\ninstall-component web\n" {
		t.Errorf("por URL:\n%s", got)
	}

	t.Setenv("IMPORT_FALLA", "1")
	before := llamadas()
	importar(url.Values{"tag": {"web2"}, "compose": {"services:\n  web2:\n    image: nginx\n"}})
	esperarTarea(t, &s.tiendaProc)
	got := strings.TrimPrefix(llamadas(), before)
	if !strings.HasPrefix(got, "import ") || !strings.HasSuffix(got, " web2\n") || strings.Contains(got, "install-component") {
		t.Errorf("importar falla: no instala:\n%s", got)
	}
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "no-existe"))
	if b := importar(url.Values{"tag": {"web3"}, "compose": {"x"}}); !strings.Contains(b, "No pude crear el archivo temporal: ") {
		t.Errorf("sin carpeta temporal:\n%.200s", b)
	}
	if compose() != "services:\n  web2:\n    image: nginx" {
		t.Errorf("el compose pegado llega tal cual (sin espacios de más): %q", compose())
	}
	if tmp := strings.Fields(got)[1]; fileExists(tmp) {
		t.Errorf("el compose temporal debe borrarse: %s", tmp)
	}
}

// Instalar desde la grilla: si ya hay receta con ese tag solo instala; si no,
// importa el compose armado desde la plantilla.
func TestTiendaInstalar(t *testing.T) {
	s := catalogoTemporal(t)
	tiendaFalsa(t, plantillas)
	llamadas, compose := wardenQueAnota(t, s)
	instalar := func(tag string) string { return postForm(s, "/tienda/install", url.Values{"tag": {tag}}).Body.String() }
	if !strings.Contains(instalar(""), "Falta el tag de la app.") || !strings.Contains(instalar("no-existe"), "No encontré esa app en la tienda.") {
		t.Error("tag vacío o que no está")
	}
	_ = writeComponentFile(filepath.Join(s.repoCatalogDir, "ntfy.component"), &Component{Tag: "ntfy"})
	instalar("ntfy")
	esperarTarea(t, &s.tiendaProc)
	if got := llamadas(); got != "install-component ntfy\n" {
		t.Errorf("con receta solo instala:\n%s", got)
	}
	instalar("uptime-kuma")
	esperarTarea(t, &s.tiendaProc)
	if got := llamadas(); !strings.Contains(got, " uptime-kuma\ninstall-component uptime-kuma\n") {
		t.Errorf("sin receta importa y después instala:\n%s", got)
	}
	if !strings.Contains(compose(), "image: louislam/uptime-kuma") {
		t.Errorf("importa el compose armado desde la plantilla:\n%s", compose())
	}
}
