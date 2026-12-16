package main

import (
	"reflect"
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
