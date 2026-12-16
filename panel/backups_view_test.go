package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// "Qué se respalda": solo apps instaladas en este server (su contenedor existe,
// o uno con su tag de prefijo), sin las de CI/CD, y con el aviso cuando una app
// con datos quedó fuera del backup.
func TestBackupAppRows(t *testing.T) {
	comps := []*Component{
		{Tag: "immich", Name: "Immich", Container: "immich_server", Paths: []string{"/a", "/b"}, DBType: "postgres"},
		{Tag: "docmost", Name: "docmost", Container: "docmost", Paths: []string{"/c"}},
		{Tag: "excalidraw", Name: "Excalidraw"},
		{Tag: "nunca", Name: "Nunca instalada", Container: "nunca", Paths: []string{"/d"}},
		{Tag: "nas", Name: "NAS", Paths: []string{"/e"}},
		{Tag: "camino", Name: "Camino", Container: "camino", Install: "https://github.com/u/camino"},
	}
	containers := []Container{{Name: "immich_server"}, {Name: "docmost"}, {Name: "excalidraw"}, {Name: "nas-samba"}, {Name: "camino"}}
	got := backupAppRows(comps, containers, map[string]bool{"docmost": true})
	want := []BackupAppRow{
		{Tag: "immich", Name: "Immich", Initial: "I", PathCount: 2, HasDB: true, BacksUp: true, Included: true},
		{Tag: "docmost", Name: "docmost", Initial: "D", PathCount: 1, BacksUp: true, Included: false, WarnData: true},
		{Tag: "excalidraw", Name: "Excalidraw", Initial: "E", Included: true},
		{Tag: "nas", Name: "NAS", Initial: "N", PathCount: 1, BacksUp: true, Included: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("filas distintas:\n got %+v\nwant %+v", got, want)
	}
}

// Los snapshots que devuelve restic se cuentan por tipo, el último define
// "hace cuánto" y el semáforo, y se agrupan por corrida para restaurar.
func TestApplySnapshots(t *testing.T) {
	hace := func(d time.Duration) string { return time.Now().Add(-d).UTC().Format(time.RFC3339Nano) }
	snaps := []Snapshot{
		{ID: "f1", Time: hace(30 * time.Hour), Tags: []string{"files"}},
		{ID: "d1", Time: hace(30*time.Hour - 10*time.Second), Tags: []string{"db"}},
		{ID: "f2", Time: hace(2 * time.Hour), Tags: []string{"files"}},
		{ID: "d2", Time: hace(2*time.Hour - 10*time.Second), Tags: []string{"db"}},
	}
	var v BackupsView
	applySnapshots(&v, snaps)
	if v.FilesCount != 2 || v.DBCount != 2 {
		t.Errorf("conteo: files=%d db=%d", v.FilesCount, v.DBCount)
	}
	if v.LastBackup != "hace 1 h" || v.AgeLevel != "ok" || v.LastBackupFull == "" {
		t.Errorf("último: %q %q %q", v.LastBackup, v.AgeLevel, v.LastBackupFull)
	}
	if len(v.Snapshots) != 4 || v.Snapshots[0].WhenAgo != "hace 1 días" {
		t.Errorf("snapshots sin fecha legible: %+v", v.Snapshots)
	}
	if len(v.BackupRuns) != 2 {
		t.Errorf("corridas: %d", len(v.BackupRuns))
	}

	var uno BackupsView
	applySnapshots(&uno, snaps[:1])
	if uno.LastBackup != "hace 1 días" || uno.AgeLevel != "warn" {
		t.Errorf("con un solo snapshot también hay último backup: %q %q", uno.LastBackup, uno.AgeLevel)
	}

	var vacia BackupsView
	applySnapshots(&vacia, nil)
	if vacia.LastBackup != "" || vacia.AgeLevel != "" || vacia.BackupRuns != nil {
		t.Errorf("sin snapshots no debe inventar un último backup: %+v", vacia)
	}
}

// Dos visitas a Backups al mismo tiempo no pueden escribir sobre la misma lista
// del caché (applySnapshots completa las fechas de cada snapshot). Correr con -race.
func TestCachedSnapshotsNoCompartenLista(t *testing.T) {
	s := &server{snapCached: []Snapshot{{ID: "a", Time: time.Now().UTC().Format(time.RFC3339Nano), Tags: []string{"files"}}}, snapCacheAt: time.Now()}
	listo := make(chan bool)
	for i := 0; i < 2; i++ {
		go func() {
			snaps, _, _ := s.cachedSnapshots("/no", "/no")
			var v BackupsView
			applySnapshots(&v, snaps)
			listo <- true
		}()
	}
	<-listo
	<-listo
}

func TestHasBackupDisk(t *testing.T) {
	if hasBackupDisk([]DiskRow{{Role: "SYSTEM"}, {Role: "OTHER"}}) {
		t.Error("sin disco BACKUP dijo que había")
	}
	if !hasBackupDisk([]DiskRow{{Role: "SYSTEM"}, {Role: "BACKUP"}}) {
		t.Error("con disco BACKUP dijo que no había")
	}
}

// El disco de backup cuenta como montado si findmnt ve algo en la ruta y
// además tiene la marca de warden (no cualquier disco montado ahí).
func TestBackupDiskMounted(t *testing.T) {
	mount := t.TempDir()
	fakeCmd(t, "findmnt", "echo /dev/sdb1")
	if backupDiskMounted(mount) {
		t.Error("montado pero sin la marca de warden no cuenta")
	}
	if err := os.WriteFile(filepath.Join(mount, backupMarker), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !backupDiskMounted(mount) {
		t.Error("montado y con marca debería contar")
	}
	fakeCmd(t, "findmnt", "true") // findmnt sin salida: no hay nada montado
	if backupDiskMounted(mount) {
		t.Error("findmnt sin salida no cuenta como montado")
	}
	fakeCmd(t, "findmnt", "exit 1")
	if backupDiskMounted(mount) {
		t.Error("sin nada montado no cuenta aunque quede la marca en la carpeta")
	}
}

// La sección del repositorio, paso a paso: sin repo nada; sin clave, pedirla;
// sin Docker, decirlo; con todo, los snapshots que devuelve restic, y si
// restic falla, su error tal cual.
func TestSnapshotsSection(t *testing.T) {
	dir := t.TempDir()
	repo, pass := filepath.Join(dir, "restic-repo"), filepath.Join(dir, "pass")
	s := &server{}

	var v BackupsView
	s.snapshotsSection(&v, repo, pass)
	if v.MissingPass || v.SnapshotsErr != "" || v.RepoSize != "" {
		t.Errorf("sin repo no debe mostrar nada: %+v", v)
	}

	if err := os.Mkdir(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	v = BackupsView{}
	s.snapshotsSection(&v, repo, pass)
	if !v.MissingPass {
		t.Error("con repo y sin clave debe pedir la clave")
	}

	if err := os.WriteFile(pass, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sinCmd(t)
	v = BackupsView{}
	s.snapshotsSection(&v, repo, pass)
	if !strings.Contains(v.SnapshotsErr, "Falta Docker") {
		t.Errorf("sin docker: %q", v.SnapshotsErr)
	}

	ahora := time.Now().UTC().Format(time.RFC3339Nano)
	fakeCmd(t, "docker", `echo '[{"short_id":"f1","time":"`+ahora+`","tags":["files"]},{"short_id":"d1","time":"`+ahora+`","tags":["db"]}]'`)
	fakeCmd(t, "du", `echo "12G	$3"`)
	v = BackupsView{}
	s.snapshotsSection(&v, repo, pass)
	if v.SnapshotsErr != "" || v.FilesCount != 1 || v.DBCount != 1 || v.RepoSize != "12G" || v.LastBackup == "" {
		t.Errorf("con restic: %+v", v)
	}

	s.invalidateSnapCache()
	fakeCmd(t, "docker", "echo 'Fatal: wrong password or no key found' >&2; exit 1")
	v = BackupsView{}
	s.snapshotsSection(&v, repo, pass)
	if v.SnapshotsErr != "No pude leer los snapshots: Fatal: wrong password or no key found" {
		t.Errorf("error de restic: %q", v.SnapshotsErr)
	}

	// restic falla sin decir nada: se muestra al menos el código de salida.
	s.invalidateSnapCache()
	fakeCmd(t, "docker", "exit 3")
	v = BackupsView{}
	s.snapshotsSection(&v, repo, pass)
	if v.SnapshotsErr != "No pude leer los snapshots: exit status 3" {
		t.Errorf("restic mudo: %q", v.SnapshotsErr)
	}
	s.invalidateSnapCache()
	fakeCmd(t, "docker", "printf x >&2; exit 1")
	v = BackupsView{}
	s.snapshotsSection(&v, repo, pass)
	if v.SnapshotsErr != "No pude leer los snapshots: x" {
		t.Errorf("restic con un mensaje corto: %q", v.SnapshotsErr)
	}

	s.invalidateSnapCache()
	fakeCmd(t, "docker", "echo basura")
	v = BackupsView{}
	s.snapshotsSection(&v, repo, pass)
	if v.SnapshotsErr != "Error al parsear snapshots." {
		t.Errorf("salida rara: %q", v.SnapshotsErr)
	}
}

// La página entera: el catálogo y los contenedores que reporta docker arman
// "Qué se respalda", y sin repositorio en el disco no hay sección de snapshots.
func TestGatherBackupsView(t *testing.T) {
	root := t.TempDir()
	s := &server{root: root, repoCatalogDir: root + "/catalog", siteCatalogDir: root + "/site/catalog"}
	for _, d := range []string{s.repoCatalogDir, s.siteCatalogDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []*Component{
		{Tag: "immich", Name: "Immich", Kind: "none", Container: "immich_server", Paths: []string{"/srv/immich"}},
		{Tag: "vieja", Name: "Vieja", Kind: "none", Container: "vieja"},
	} {
		if err := writeComponentFile(s.siteCatalogDir+"/"+c.Tag+".component", c); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("WARDEN_BACKUP_MOUNT", filepath.Join(root, "sin-disco"))
	viejo := verifyOKFile
	verifyOKFile = filepath.Join(root, "verify-ok")
	t.Cleanup(func() { verifyOKFile = viejo })
	if err := os.WriteFile(verifyOKFile, []byte("2026-12-15 04:00\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fakeCmd(t, "docker", `printf 'immich_server\trunning\tUp 2 hours\n'`)
	for _, c := range []string{"lsblk", "systemctl", "findmnt"} {
		fakeCmd(t, c, "exit 1")
	}
	v := s.gatherBackupsView()
	if len(v.Apps) != 1 || v.Apps[0].Tag != "immich" || !v.Apps[0].Included {
		t.Errorf("Qué se respalda: %+v", v.Apps)
	}
	if v.VerifyOK != "2026-12-15 04:00" {
		t.Errorf("último check: %q", v.VerifyOK)
	}
	if v.DiskMounted || v.RepoSize != "" || v.MissingPass || v.Snapshots != nil {
		t.Errorf("sin disco no debe haber repositorio: %+v", v)
	}
}

// La página de Backups se refresca seguido y restic tarda: dentro de los 60 s
// del caché, otra visita no vuelve a correr restic.
func TestCachedSnapshotsUsaElCache(t *testing.T) {
	cuenta := filepath.Join(t.TempDir(), "llamadas")
	fakeCmd(t, "docker", "echo x >> "+cuenta+"; echo '[]'")
	fakeCmd(t, "du", "echo 1G")
	s := &server{}
	s.cachedSnapshots("/repo", "/pass")
	s.cachedSnapshots("/repo", "/pass")
	if b, _ := os.ReadFile(cuenta); strings.Count(string(b), "x") != 1 {
		t.Errorf("restic corrió %d veces, esperaba 1", strings.Count(string(b), "x"))
	}
}
