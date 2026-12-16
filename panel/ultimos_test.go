package main

import (
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// El contenedor de una app: el declarado en su receta (la del sitio manda);
// sin receta o sin contenedor declarado, el tag.
func TestContainerForTag(t *testing.T) {
	s := catalogoTemporal(t)
	_ = writeComponentFile(filepath.Join(s.repoCatalogDir, "immich.component"), &Component{Tag: "immich", Container: "immich_server"})
	_ = writeComponentFile(filepath.Join(s.siteCatalogDir, "kuma.component"), &Component{Tag: "kuma"})
	_ = writeComponentFile(filepath.Join(s.repoCatalogDir, "kuma.component"), &Component{Tag: "kuma", Container: "uptime-kuma"})
	for tag, want := range map[string]string{"immich": "immich_server", "kuma": "uptime-kuma", "nada": "nada"} {
		if got := s.containerForTag(tag); got != want {
			t.Errorf("containerForTag(%q) = %q, esperaba %q", tag, got, want)
		}
	}
}

// Leer una carpeta del catálogo: solo los .component; el tag sale del nombre
// del archivo si no lo declara; una carpeta que no existe no es error.
func TestListComponentsOne(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "docmost.component"), []byte("COMP_NAME=\"Docmost\"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "otra.component"), []byte("COMP_TAG=\"tag-propio\"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "LEEME.md"), nil, 0o644)
	_ = os.Mkdir(filepath.Join(dir, "carpeta.component"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "ilegible.component"), nil, 0o000)
	comps, err := listComponentsOne(dir)
	var tags []string
	for _, c := range comps {
		tags = append(tags, c.Tag)
	}
	if err != nil || !reflect.DeepEqual(tags, []string{"docmost", "tag-propio"}) {
		t.Errorf("tags: %v %v", tags, err)
	}
	if comps, err := listComponentsOne(filepath.Join(dir, "no-existe")); comps != nil || err != nil {
		t.Errorf("carpeta que no existe: %v %v", comps, err)
	}
	if _, err := listComponentsOne(filepath.Join(dir, "LEEME.md")); err == nil {
		t.Error("un archivo en vez de carpeta es error")
	}
}

// Guardar el .env: rechaza el carácter nulo y avisa si no puede crear la
// carpeta.
func TestSaveEnvRechazos(t *testing.T) {
	s := &server{root: t.TempDir()}
	if err := s.saveEnv("app", "A=1\x00"); err == nil || !strings.Contains(err.Error(), "caracteres no válidos") {
		t.Errorf("nulo: %v", err)
	}
	if err := s.saveEnv("app", strings.Repeat("A", maxEnvBytes+10)); err == nil || !strings.Contains(err.Error(), "demasiado grande") {
		t.Errorf("grande: %v", err)
	}
	if err := s.saveEnv("app", strings.Repeat("A", maxEnvBytes-1)); err != nil {
		t.Errorf("justo debajo del máximo: %v", err)
	}
	_ = os.RemoveAll(s.envDir())
	_ = os.MkdirAll(filepath.Dir(s.envDir()), 0o755)
	_ = os.WriteFile(s.envDir(), nil, 0o644) // la carpeta es un archivo
	if err := s.saveEnv("app", "A=1"); err == nil {
		t.Error("sin carpeta posible debe dar error")
	}
}

// wardenArgs: warden falso que anota sus argumentos y si WARDEN_RESTORE_AUTO
// llegó; env real (lo usa restaurar) disponible en el PATH falso.
func wardenArgs(t *testing.T, s *server) func() string {
	t.Helper()
	f := filepath.Join(t.TempDir(), "args")
	_ = os.WriteFile(s.wardenBin, []byte("#!/bin/sh\necho \"$* auto=$WARDEN_RESTORE_AUTO\" >> "+f+"\n"), 0o755)
	fakeCmd(t, "env", `exec /usr/bin/env "$@"`)
	return func() string { b, _ := os.ReadFile(f); return string(b) }
}

// Las acciones largas corren 'warden ...' en segundo plano con los argumentos
// del formulario; las que necesitan datos los piden antes.
func TestAccionesEnSegundoPlano(t *testing.T) {
	s := catalogoTemporal(t)
	args := wardenArgs(t, s)
	viejo := restoreAutoFlagFile
	restoreAutoFlagFile = filepath.Join(t.TempDir(), "restore-auto")
	t.Cleanup(func() { restoreAutoFlagFile = viejo })

	if rec := postForm(s, "/backups/restore-from", url.Values{"db_id": {"d1"}}); rec.Code != 400 {
		t.Errorf("restaurar sin snapshot de archivos: %d", rec.Code)
	}
	postForm(s, "/backups/restore-from", url.Values{"files_id": {" f1 "}, "db_id": {"d1"}})
	esperarTarea(t, &s.restoreProc)
	postForm(s, "/backups/restore-from", url.Values{"files_id": {"f2"}})
	esperarTarea(t, &s.restoreProc)
	if fileExists(restoreAutoFlagFile) {
		t.Error("al terminar se quita la marca de restauración automática")
	}

	if b := postForm(s, "/runner/register", url.Values{"install": {"https://github.com/x/y"}}).Body.String(); !strings.Contains(b, "Faltan la URL del repo o el token.") {
		t.Error("runner sin token")
	}
	postForm(s, "/runner/register", url.Values{"install": {" https://github.com/x/y "}, "token": {" TOK "}})
	esperarTarea(t, &s.runnerReg)

	postForm(s, "/catalog/install/kuma", nil)
	esperarTarea(t, installProcs.get("kuma"))

	if rec := postForm(s, "/app/a.b/update", nil); rec.Code != 400 {
		t.Errorf("actualizar con tag inválido: %d", rec.Code)
	}
	postForm(s, "/app/kuma/update", nil)
	esperarTarea(t, updateProcs.get("kuma"))

	want := "restore --files-snapshot f1 --db-snapshot d1 auto=1\n" +
		"restore --files-snapshot f2 auto=1\n" +
		"runner https://github.com/x/y TOK auto=\n" +
		"install-component kuma auto=\n" +
		"update kuma auto=\n"
	if got := args(); got != want {
		t.Errorf("comandos:\n%s\nesperaba:\n%s", got, want)
	}
}

// Los puertos usados por las apps del catálogo, para no repetir.
func TestUsedPorts(t *testing.T) {
	s := catalogoTemporal(t)
	_ = writeComponentFile(filepath.Join(s.repoCatalogDir, "kuma.component"), &Component{Tag: "kuma", Name: "Kuma", CFPort: "3001"})
	_ = writeComponentFile(filepath.Join(s.repoCatalogDir, "sinpuerto.component"), &Component{Tag: "sinpuerto"})
	if got := s.usedPorts(); !reflect.DeepEqual(got, []UsedPort{{Port: "3001", Tag: "kuma", Name: "Kuma"}}) {
		t.Errorf("puertos: %+v", got)
	}
	_ = os.Chmod(s.siteCatalogDir, 0o000)
	defer os.Chmod(s.siteCatalogDir, 0o755)
	if s.usedPorts() != nil {
		t.Error("si no se puede leer el catálogo, nada")
	}
}

// Los atajos del dashboard: Cockpit si su socket está activo; Backrest y
// ntfy si sus contenedores corren.
func TestGatherTools(t *testing.T) {
	sinCmd(t)
	cs := []Container{{Name: "backrest", Up: true}, {Name: "ntfy", Up: false}}
	if got := gatherTools(cs, "uburoom"); !reflect.DeepEqual(got, []ToolLink{{Name: "Backrest", URL: "http://uburoom:9898"}}) {
		t.Errorf("sin cockpit: %+v", got)
	}
	fakeCmd(t, "systemctl", "echo active")
	cs[1].Up = true
	want := []ToolLink{{Name: "Cockpit", URL: "https://uburoom:9090"}, {Name: "Backrest", URL: "http://uburoom:9898"}, {Name: "ntfy", URL: "http://uburoom:8080"}}
	if got := gatherTools(cs, "uburoom"); !reflect.DeepEqual(got, want) {
		t.Errorf("con todo: %+v", got)
	}
	fakeCmd(t, "systemctl", "true")
	if got := gatherTools(nil, "h"); got != nil {
		t.Errorf("systemctl sin salida no cuenta como activo: %+v", got)
	}
}

// Dos restauraciones a la vez: la marca sigue puesta hasta que termina la
// última.
func TestMarcaDeRestauracion(t *testing.T) {
	viejo := restoreAutoFlagFile
	restoreAutoFlagFile = filepath.Join(t.TempDir(), "restore-auto")
	t.Cleanup(func() { restoreAutoFlagFile = viejo })
	acquireRestoreAutoFlag()
	acquireRestoreAutoFlag()
	releaseRestoreAutoFlag()
	if !fileExists(restoreAutoFlagFile) {
		t.Error("con otra restauración corriendo la marca sigue")
	}
	releaseRestoreAutoFlag()
	if fileExists(restoreAutoFlagFile) {
		t.Error("al terminar la última se quita")
	}
	releaseRestoreAutoFlag() // de más: no queda negativo
	acquireRestoreAutoFlag()
	releaseRestoreAutoFlag()
	if fileExists(restoreAutoFlagFile) {
		t.Error("un release de más no debe dejar la marca pegada")
	}
}
