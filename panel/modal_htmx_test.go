package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// Toda página que trae el modal de admin carga htmx: sin htmx el formulario
// del modal se envía como un GET común y la clave queda en la URL.
func TestPaginasConModalCarganHtmx(t *testing.T) {
	s := catalogoTemporal(t)
	for _, ruta := range []string{"/", "/catalog", "/about", "/appearance", "/system", "/backups", "/nas", "/tienda", "/files", "/edit/x", "/new/install"} {
		rec := httptest.NewRecorder()
		s.routes().ServeHTTP(rec, httptest.NewRequest("GET", ruta, nil))
		b := rec.Body.String()
		if strings.Contains(b, `id="admin-modal"`) && !strings.Contains(b, "/static/htmx.min.js") {
			t.Errorf("%s trae el modal de admin sin htmx", ruta)
		}
	}
}
