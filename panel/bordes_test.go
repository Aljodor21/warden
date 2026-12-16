package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Los límites exactos: 24 h todavía es "ok" y 72 h todavía "warn".
func TestAgeLevelBordes(t *testing.T) {
	for d, want := range map[time.Duration]string{24 * time.Hour: "ok", 24*time.Hour + 1: "warn", 72 * time.Hour: "warn", 72*time.Hour + 1: "crit"} {
		if got := ageLevelOf(d); got != want {
			t.Errorf("ageLevelOf(%v) = %q, esperaba %q", d, got, want)
		}
	}
}

func TestHumanAgoBordes(t *testing.T) {
	for d, want := range map[time.Duration]string{
		time.Minute - 1: "hace instantes", time.Minute: "hace 1 min",
		time.Hour - 1: "hace 59 min", time.Hour: "hace 1 h",
		24*time.Hour - 1: "hace 23 h", 24 * time.Hour: "hace 1 días",
	} {
		if got := humanAgoOf(d); got != want {
			t.Errorf("humanAgoOf(%v) = %q, esperaba %q", d, got, want)
		}
	}
}

func snapEn(id, tag string, seg int, bytes int64) Snapshot {
	sn := Snapshot{ID: id, Tags: []string{tag}, Time: time.Date(2026, 12, 15, 4, 0, seg, 0, time.UTC).Format(time.RFC3339Nano)}
	sn.Summary.TotalBytesProcessed = bytes
	return sn
}

// db a exactamente 1 minuto todavía es de la misma corrida; con dos a la
// misma distancia gana el primero; tamaño 0 no se muestra.
func TestGroupBackupRunsBordes(t *testing.T) {
	runs := groupBackupRuns([]Snapshot{snapEn("f", "files", 0, 1), snapEn("d1", "db", 60, 0)})
	if len(runs) != 1 || runs[0].DBID != "d1" || runs[0].FilesSize != "1 B" || runs[0].DBSize != "" {
		t.Errorf("db a 1 minuto justo: %+v", runs)
	}
	runs = groupBackupRuns([]Snapshot{snapEn("f", "files", 30, 0), snapEn("antes", "db", 20, 0), snapEn("despues", "db", 40, 0)})
	if runs[0].DBID != "antes" || runs[0].FilesSize != "" {
		t.Errorf("empate de distancia: %+v", runs)
	}
}

// Solo la primera línea puede ser el comentario de la app; un array puede ir
// en una sola línea.
func TestParseComponentComentarioYArrayEnLinea(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.component")
	_ = os.WriteFile(p, []byte("# primero\nCOMP_PATHS=(\"/a\" \"/b\")\n# segundo\n"), 0o644)
	c, _ := parseComponentFile(p)
	if c.Comment != "primero" || len(c.Paths) != 2 || c.Paths[1] != "/b" {
		t.Errorf("comentario y array: %+v", c)
	}
	_ = os.WriteFile(p, []byte("COMP_NAME=\"a\"\n# no es el comentario\n"), 0o644)
	if c, _ := parseComponentFile(p); c.Comment != "" {
		t.Errorf("un # que no está en la primera línea no es el comentario: %q", c.Comment)
	}
}

// El marcador usa lo que da uuidgen, aunque sea corto; si no da nada, el uuid
// del kernel.
func TestWriteDiskMarker(t *testing.T) {
	mnt := t.TempDir()
	sinCmd(t)
	fakeCmd(t, "uuidgen", "echo z")
	writeDiskMarker(mnt)
	if b, _ := os.ReadFile(filepath.Join(mnt, backupMarker)); string(b) != "z\n" {
		t.Errorf("uuid corto: %q", b)
	}
	fakeCmd(t, "uuidgen", "true")
	writeDiskMarker(mnt)
	if b, _ := os.ReadFile(filepath.Join(mnt, backupMarker)); len(strings.TrimSpace(string(b))) != 36 {
		t.Errorf("sin uuidgen debe usar el del kernel: %q", b)
	}
}

// Si la tienda bajó una lista vacía, no se cachea: la próxima visita reintenta.
func TestStoreTemplatesVaciaNoSeCachea(t *testing.T) {
	var visitas atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		visitas.Add(1)
		w.Write([]byte(`{"templates":[]}`))
	}))
	defer srv.Close()
	viejo := storeTemplatesURL
	storeTemplatesURL = srv.URL
	t.Cleanup(func() { storeTemplatesURL = viejo })
	s := &server{}
	s.storeTemplatesCached()
	s.storeTemplatesCached()
	if visitas.Load() != 2 {
		t.Errorf("lista vacía: %d visitas, esperaba 2", visitas.Load())
	}
}

// El timer del backup según systemctl: instalado, activo y sus horas.
func TestTimerInfo(t *testing.T) {
	sinCmd(t)
	if i, a, n, l := timerInfo(); i || a || n != "" || l != "" {
		t.Errorf("sin systemctl: %v %v %q %q", i, a, n, l)
	}
	fakeCmd(t, "systemctl", `printf 'LoadState=loaded\nActiveState=active\nNextElapseUSecRealtime=n/a\nLastTriggerUSec=\nRaro\n'`)
	if i, a, n, l := timerInfo(); !i || !a || n != "" || l != "" {
		t.Errorf("instalado y activo: %v %v %q %q", i, a, n, l)
	}
	fakeCmd(t, "systemctl", `printf 'LoadState=not-found\nActiveState=inactive\nNextElapseUSecRealtime=algo=raro\n'`)
	if i, a, n, _ := timerInfo(); i || a || n != "algo=raro" {
		t.Errorf("no instalado: %v %v %q", i, a, n)
	}
}

// La red de la casa: la primera ruta con máscara que no sea de docker,
// tailscale, loopback ni link-local.
func TestDetectLocalSubnet(t *testing.T) {
	sinCmd(t)
	if detectLocalSubnet() != "" {
		t.Error("sin ip no hay red")
	}
	fakeCmd(t, "ip", `printf '\n172.17.0.0/16 dev docker0 proto kernel\n169.254.0.0/16 dev enp1s0\n192.168.0.1 dev enp1s0 proto dhcp\n192.168.0.0/24 dev enp1s0 proto kernel scope link src 192.168.0.242\n10.0.0.0/8 dev wlan0\n'`)
	if got := detectLocalSubnet(); got != "192.168.0.0/24" {
		t.Errorf("red: %q", got)
	}
	fakeCmd(t, "ip", `echo '100.64.0.0/10 dev tailscale0'`)
	if got := detectLocalSubnet(); got != "" {
		t.Errorf("solo tailscale: %q", got)
	}
}
