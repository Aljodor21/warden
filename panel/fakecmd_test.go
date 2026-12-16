package main

import (
	"os"
	"path/filepath"
	"testing"
)

// fakeCmd pone un comando falso en el PATH solo durante el test: un script sh
// con el cuerpo dado. Sirve para probar qué hace el panel con la salida de
// docker, tailscale o findmnt sin tenerlos ni tocar el sistema.
func fakeCmd(t *testing.T, name, body string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// sinCmd deja el PATH sin nada, para el caso "no está instalado".
func sinCmd(t *testing.T) { t.Setenv("PATH", t.TempDir()) }
