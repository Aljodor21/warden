package main

import (
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
)

// wardenNAS: un warden falso para 'warden nas'. FALLA_NAS=1 hace fallar todo.
func wardenNAS(t *testing.T, s *server) {
	t.Helper()
	_ = os.WriteFile(s.wardenBin, []byte(`#!/bin/sh
[ "$FALLA_NAS" = 1 ] && { echo "samba no responde"; exit 1; }
case "$2 $3" in
"users ") printf 'alejo\n\n  mama  \n' ;;
"users -v") printf 'alejo:clave-alejo\nmama: clave mama \nalejo2:otra\n' ;;
adduser*) echo "Usuario $3 creado" ;;
esac
`), 0o755)
}

func TestNASUsuarios(t *testing.T) {
	s := catalogoTemporal(t)
	wardenNAS(t, s)
	if got := s.nasUsers(); !reflect.DeepEqual(got, []string{"alejo", "mama"}) {
		t.Errorf("usuarios: %v", got)
	}
	t.Setenv("FALLA_NAS", "1")
	if s.nasUsers() != nil {
		t.Error("si warden falla no hay lista")
	}
}

// Crear usuario: nombre sin espacios, barras ni dos puntos; la clave es
// opcional (warden genera una).
func TestNASAgregar(t *testing.T) {
	s := catalogoTemporal(t)
	wardenNAS(t, s)
	agregar := func(v url.Values) string { return postForm(s, "/nas/add", v).Body.String() }
	for _, malo := range []string{"", "con espacio", "a/b", "a:b", "a\tb"} {
		if !strings.Contains(agregar(url.Values{"name": {malo}}), "Nombre de usuario inválido.") {
			t.Errorf("nombre %q", malo)
		}
	}
	if b := agregar(url.Values{"name": {" tio "}}); !strings.Contains(b, "Usuario tio creado") || !strings.Contains(b, "mama") {
		t.Error("crear sin clave")
	}
	t.Setenv("FALLA_NAS", "1")
	if !strings.Contains(agregar(url.Values{"name": {"tio"}, "pass": {"x"}}), "No se pudo crear el usuario: samba no responde") {
		t.Error("warden falla")
	}
}

// La clave que se pasa llega a warden como cuarto argumento.
func TestNASAgregarConClave(t *testing.T) {
	s := catalogoTemporal(t)
	args := s.wardenBin + ".args"
	_ = os.WriteFile(s.wardenBin, []byte("#!/bin/sh\necho \"$*\" >> "+args+"\n"), 0o755)
	postForm(s, "/nas/add", url.Values{"name": {"tio"}, "pass": {" secreta "}})
	if b, _ := os.ReadFile(args); !strings.HasPrefix(string(b), "nas adduser tio secreta\n") {
		t.Errorf("argumentos: %q", b)
	}
}

// Ver la clave de un usuario: la de ese nombre exacto (no la de alejo2).
func TestNASVerClave(t *testing.T) {
	s := catalogoTemporal(t)
	wardenNAS(t, s)
	ver := func(n string) string { return postForm(s, "/nas/reveal", url.Values{"name": {n}}).Body.String() }
	if b := ver("alejo"); !strings.Contains(b, "clave-alejo") || strings.Contains(b, "otra") {
		t.Errorf("alejo:\n%.300s", b)
	}
	if b := ver("mama"); !strings.Contains(b, "clave mama") {
		t.Error("clave con espacios, recortada")
	}
	if b := ver("nadie"); strings.Contains(b, "clave") {
		t.Errorf("usuario que no existe: sin clave\n%.300s", b)
	}
	t.Setenv("FALLA_NAS", "1")
	if !strings.Contains(ver("alejo"), "No pude leer las claves.") {
		t.Error("warden falla")
	}
}
