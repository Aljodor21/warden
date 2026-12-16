package main

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// La Tienda baja las plantillas una vez por hora: solo las apps de un
// contenedor con imagen, y una plantilla rota no tumba las demás.
func TestStoreTemplatesCached(t *testing.T) {
	var visitas atomic.Int32
	cuerpo := `{"templates":[
		{"type":1,"title":"Nginx","image":"nginx"},
		{"type":1,"title":"Sin imagen"},
		{"type":2,"title":"Stack","image":"x"},
		{"type":"roto"},
		{"type":1,"title":"Redis","image":"redis"}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		visitas.Add(1)
		w.Write([]byte(cuerpo))
	}))
	defer srv.Close()
	viejo := storeTemplatesURL
	storeTemplatesURL = srv.URL
	t.Cleanup(func() { storeTemplatesURL = viejo })

	s := &server{}
	tpls, err := s.storeTemplatesCached()
	if err != nil || len(tpls) != 2 || tpls[0].Title != "Nginx" || tpls[1].Title != "Redis" {
		t.Fatalf("plantillas: %+v %v", tpls, err)
	}
	s.storeTemplatesCached()
	if visitas.Load() != 1 {
		t.Errorf("dentro de la hora no vuelve a bajarlas: %d visitas", visitas.Load())
	}

	cuerpo = "404: Not Found"
	if _, err := (&server{}).storeTemplatesCached(); err == nil {
		t.Error("una respuesta que no es JSON debe dar error")
	}
	srv.Close()
	if _, err := (&server{}).storeTemplatesCached(); err == nil {
		t.Error("sin red debe dar error")
	}
}
