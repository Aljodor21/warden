package main

import (
	"bytes"
	"net/http/httptest"
	"strings"
	"testing"
)

// Mientras 'warden update' corre en segundo plano, el botón no puede volver a
// ofrecer Actualizar: ni al refrescarse el log ni al recargar el Catálogo.
// Al terminar muestra el resultado: Al día, o Actualizar de nuevo si falló.
func TestBotonActualizarSigueLaTarea(t *testing.T) {
	s := &server{}
	poll := func(tag string) string {
		rec := httptest.NewRecorder()
		s.handleUpdatePoll(rec, httptest.NewRequest("GET", "/app/update-log?tag="+tag, nil))
		return rec.Body.String()
	}
	p := updateProcs.get("demo-upd")
	p.start()
	corriendo := poll("demo-upd")
	if !strings.Contains(corriendo, `id="update-btn-demo-upd" hx-swap-oob="true"`) ||
		!strings.Contains(corriendo, "Actualizando…") || strings.Contains(corriendo, `hx-post="/app/demo-upd/update"`) {
		t.Errorf("corriendo: el botón debe quedar en Actualizando…, sin poder relanzar:\n%s", corriendo)
	}

	p.Write([]byte(" ✓ Demo actualizada\n"))
	p.finish()
	if bien := poll("demo-upd"); !strings.Contains(bien, "Al día") || strings.Contains(bien, `hx-post="/app/demo-upd/update"`) {
		t.Errorf("terminó bien: el botón debe quedar en Al día:\n%s", bien)
	}

	p.start()
	p.Write([]byte(" ✗ docmost-redis sigue con la imagen anterior\n"))
	p.finish()
	if mal := poll("demo-upd"); !strings.Contains(mal, `hx-post="/app/demo-upd/update"`) {
		t.Errorf("falló: debe ofrecer Actualizar otra vez:\n%s", mal)
	}

	// Recargar el Catálogo en medio de la actualización.
	type row struct {
		*Component
		Running, Fallo bool
		Update         string
		Actualizando   bool
	}
	var buf bytes.Buffer
	data := map[string]any{"Page": "catalog", "AdminUnlocked": true,
		"Installed": []row{{Component: &Component{Tag: "immich", Name: "Immich"}, Running: true, Update: "nueva", Actualizando: true}}}
	if err := tmpl.ExecuteTemplate(&buf, "list.html", data); err != nil {
		t.Fatal(err)
	}
	lista := buf.String()
	if !strings.Contains(lista, "Actualizando…") || strings.Contains(lista, `hx-post="/app/immich/update"`) ||
		!strings.Contains(lista, `hx-get="/app/update-log?tag=immich"`) || strings.Contains(lista, "hx-swap-oob") {
		t.Errorf("recargado en medio: debe verse el progreso y no Actualizar:\n%s", lista)
	}
}
