package main

import (
	"reflect"
	"testing"
)

// El dashboard agrupa los contenedores por app del catálogo: una tarjeta por
// app (con sus satélites adentro) y el resto en la lista técnica.
func TestAppCards(t *testing.T) {
	comps := []*Component{
		{Tag: "docmost", Name: "Docmost", CFPort: "3000"}, // sin COMP_CONTAINER: lo adivina por prefijo
		{Tag: "vaultwarden", Name: "vaultwarden", Container: "vaultwarden", CFHost: "vault.ejemplo.co", CFPort: "8081"},
		{Tag: "filebrowser", Name: "FileBrowser", Container: "filebrowser", CFPort: "8090"},
		{Tag: "immich", Name: "Immich", Container: "immich_server", CFPort: "2283"}, // declarado pero no instalado
		{Tag: "kuma", Name: "Uptime Kuma"},
		{Tag: "outline", Name: "Outline", Container: "outline-app"}, // sin contenedores
		{Tag: "ntfy", Name: "ntfy", CFPort: "8080"},                 // contenedor con el nombre del tag, apagado
		{Tag: "portafolio", Name: "portafolio", Container: "portafolio", Install: "https://github.com/x/portafolio"},
	}
	containers := []Container{
		{Name: "docmost-app", Up: false},
		{Name: "docmost-redis", Up: true},
		{Name: "vaultwarden", Up: true},
		{Name: "filebrowser", Up: true},
		{Name: "ntfy", Up: false},
		{Name: "portainer", Up: true},
		{Name: "portafolio", Up: true},
		{Name: "outline-app", Up: true},
		{Name: "outline-postgres", Up: true},
	}
	apps, others := appCards(comps, containers, "uburoom")
	want := []AppCard{
		{Tag: "docmost", Name: "Docmost", Up: true, Link: "http://uburoom:3000", Initial: "D"},
		{Tag: "vaultwarden", Name: "vaultwarden", Up: true, Link: "https://vault.ejemplo.co", Initial: "V"},
		{Tag: "filebrowser", Name: "FileBrowser", Up: true, Link: "", Initial: "F"},
		{Tag: "outline", Name: "Outline", Up: true, Initial: "O"},
		{Tag: "ntfy", Name: "ntfy", Up: false, Link: "http://uburoom:8080", Initial: "N"},
		{Tag: "portafolio", Name: "portafolio", Up: true, Initial: "P", Deployed: true},
	}
	if !reflect.DeepEqual(apps, want) {
		t.Errorf("tarjetas:\n%+v\nesperaba:\n%+v", apps, want)
	}
	if !reflect.DeepEqual(others, []Container{{Name: "portainer", Up: true}}) {
		t.Errorf("sueltos: %+v", others)
	}
}
