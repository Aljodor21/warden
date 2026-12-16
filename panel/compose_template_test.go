package main

import (
	"encoding/json"
	"testing"
)

// La Tienda convierte una plantilla de Portainer en un docker-compose que
// después adapta el importador: puertos (tcp y udp, en texto o en objeto),
// volúmenes con nombre y las variables con valor por defecto.
func TestComposeFromTemplate(t *testing.T) {
	tpl := portainerTemplate{
		Image: "lscr.io/linuxserver/syncthing:latest",
		Ports: []json.RawMessage{
			json.RawMessage(`"8384:8384/tcp"`),
			json.RawMessage(`"21027:21027/udp"`),
			json.RawMessage(`{"22000/tcp":"22000"}`),
			json.RawMessage(`"9000"`),
			json.RawMessage(`{}`),
		},
		Volumes: []portainerVolume{{Container: "/config"}, {Container: ""}, {Container: "/data"}},
		Env: []portainerEnv{
			{Name: "PUID", Default: "1000"},
			{Name: "SIN_VALOR"},
			{Name: "", Default: "huérfana"},
			{Name: "LEMA", Default: "dice \"hola\"\ny chao"},
		},
	}
	want := `services:
  syncthing:
    image: lscr.io/linuxserver/syncthing:latest
    ports:
      - "8384:8384"
      - "21027:21027/udp"
      - "22000:22000"
      - "9000:9000"
    volumes:
      - "syncthing-vol0:/config"
      - "syncthing-vol2:/data"
    environment:
      PUID: "1000"
      LEMA: "dice \"hola\" y chao"
volumes:
  syncthing-vol0:
  syncthing-vol2:
`
	if got := composeFromTemplate(tpl, "syncthing"); got != want {
		t.Errorf("compose completo:\n%s\nesperaba:\n%s", got, want)
	}

	// Solo la imagen: sin secciones vacías.
	if got := composeFromTemplate(portainerTemplate{Image: "nginx"}, "web"); got != "services:\n  web:\n    image: nginx\n" {
		t.Errorf("solo imagen:\n%s", got)
	}
	// Volúmenes sin ruta de contenedor no generan secciones.
	if got := composeFromTemplate(portainerTemplate{Image: "nginx", Volumes: []portainerVolume{{}}}, "web"); got != "services:\n  web:\n    image: nginx\n" {
		t.Errorf("volumen vacío:\n%s", got)
	}
}
