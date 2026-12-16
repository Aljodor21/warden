package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fondosTemporales arma una carpeta de fondos con una subcarpeta, imágenes,
// un archivo que no es imagen y un enlace que apunta afuera.
func fondosTemporales(t *testing.T) (fondos, afuera string) {
	t.Helper()
	dir := t.TempDir()
	fondos, afuera = filepath.Join(dir, "wallpapers"), filepath.Join(dir, "secreto.png")
	_ = os.MkdirAll(filepath.Join(fondos, "playas"), 0o755)
	_ = os.WriteFile(filepath.Join(fondos, "montaña.jpg"), []byte("JPG"), 0o644)
	_ = os.WriteFile(filepath.Join(fondos, "playas", "ola.PNG"), []byte("PNG"), 0o644)
	_ = os.WriteFile(filepath.Join(fondos, "notas.txt"), []byte("texto"), 0o644)
	_ = os.WriteFile(afuera, []byte("CLAVE"), 0o600)
	_ = os.Symlink(afuera, filepath.Join(fondos, "trampa.png"))
	viejo := wallpapersDir
	wallpapersDir = fondos
	t.Cleanup(func() { wallpapersDir = viejo })
	return fondos, afuera
}

func pedir(s *server, ruta string, admin bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", ruta, nil)
	if admin {
		req.AddCookie(&http.Cookie{Name: adminCookie, Value: s.adminSess.issue()})
	}
	rec := httptest.NewRecorder()
	s.routes().ServeHTTP(rec, req)
	return rec
}

// Servir una imagen: solo imágenes de la carpeta de fondos (o sus
// subcarpetas). Nada de afuera, ni por ruta ni por un enlace. No pide admin:
// el fondo elegido se carga en todas las páginas.
func TestServirImagenDelServidor(t *testing.T) {
	fondos, afuera := fondosTemporales(t)
	s := &server{passwordHash: "con-clave", adminSess: newAdminSessions()}
	q := func(dir, name string) string {
		return "/appearance/server-image-file?dir=" + url.QueryEscape(dir) + "&name=" + url.QueryEscape(name)
	}
	if rec := pedir(s, q(fondos, "montaña.jpg"), false); rec.Code != 200 || rec.Body.String() != "JPG" {
		t.Errorf("imagen de la carpeta: %d %q", rec.Code, rec.Body.String())
	}
	if rec := pedir(s, q(filepath.Join(fondos, "playas"), "ola.PNG"), false); rec.Code != 200 || rec.Body.String() != "PNG" {
		t.Errorf("imagen de una subcarpeta: %d", rec.Code)
	}
	for _, c := range [][2]string{
		{"/etc", "hostname"},
		{filepath.Dir(afuera), filepath.Base(afuera)},
		{fondos + "/..", filepath.Base(afuera)},
		{fondos, "notas.txt"},
		{fondos, "trampa.png"},
		{fondos, "../secreto.png"},
		{fondos, "playas"},
		{fondos, ""},
		{"", "montaña.jpg"},
	} {
		if rec := pedir(s, q(c[0], c[1]), true); rec.Code != 404 || strings.Contains(rec.Body.String(), "CLAVE") {
			t.Errorf("dir=%q name=%q: %d, esperaba 404", c[0], c[1], rec.Code)
		}
	}
}

// Listar imágenes: pide admin y solo dentro de la carpeta de fondos.
func TestListarImagenesDelServidor(t *testing.T) {
	fondos, _ := fondosTemporales(t)
	s := &server{passwordHash: "con-clave", adminSess: newAdminSessions()}
	listar := func(dir string, admin bool) *httptest.ResponseRecorder {
		return pedir(s, "/appearance/server-images?dir="+url.QueryEscape(dir), admin)
	}
	if rec := listar(fondos, false); rec.Code != 403 {
		t.Errorf("sin admin: %d, esperaba 403", rec.Code)
	}
	rec := listar("", true)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"montaña.jpg"`) || strings.Contains(rec.Body.String(), "notas.txt") {
		t.Errorf("la carpeta de fondos por defecto: %d %s", rec.Code, rec.Body.String())
	}
	if rec := listar(filepath.Join(fondos, "playas"), true); !strings.Contains(rec.Body.String(), `"ola.PNG"`) {
		t.Errorf("subcarpeta: %s", rec.Body.String())
	}
	for _, malo := range []string{"/etc", fondos + "/..", "/"} {
		if rec := listar(malo, true); rec.Code != 400 || strings.Contains(rec.Body.String(), `"files"`) {
			t.Errorf("dir %q: %d %s", malo, rec.Code, rec.Body.String())
		}
	}
}
