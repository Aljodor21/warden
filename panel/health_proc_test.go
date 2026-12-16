package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// procFalso arma un /proc y un os-release de ejemplo en una carpeta temporal.
func procFalso(t *testing.T, archivos map[string]string) {
	t.Helper()
	dir := t.TempDir()
	viejoProc, viejoOS := procDir, osReleaseFile
	procDir, osReleaseFile = filepath.Join(dir, "proc"), filepath.Join(dir, "os-release")
	t.Cleanup(func() { procDir, osReleaseFile = viejoProc, viejoOS })
	for nombre, cuerpo := range archivos {
		p := filepath.Join(procDir, nombre)
		if nombre == "os-release" {
			p = osReleaseFile
		}
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte(cuerpo), 0o644)
	}
}

// Sin los archivos (otro sistema, permisos): valores vacíos, nunca un error.
func TestLectoresSinArchivos(t *testing.T) {
	procFalso(t, nil)
	if readUptime() != 0 || readLoad() != [3]float64{} || readMem() != (MemInfo{}) || readPhysRAMKB() != 0 ||
		readNets() != nil || readCoreStat() != nil || osPretty() != "Linux" {
		t.Error("sin archivos todo debe quedar vacío")
	}
}

func TestLectoresDeProc(t *testing.T) {
	procFalso(t, map[string]string{
		"uptime":  "93784.52 350000.10\n",
		"loadavg": "0.52 1.25 2.00 2/900 12345\n",
		"meminfo": "MemTotal:       16000000 kB\nMemFree:         1000000 kB\nMemAvailable:   12000000 kB\nRaro\nHugePages_Total:       0\n",
		// 2 regiones de RAM de 8 GiB cada una = 16 GiB, más que MemTotal.
		"iomem":      "00000000-00000fff : Reserved\n00001000-200000fff : System RAM\n  01000000-01ffffff : Kernel code\n300000000-4ffffffff : System RAM\nzzzz-yyyy : System RAM\nzzzz-0fff : System RAM\nsinguion : System RAM\n",
		"net/dev":    "Inter-|   Receive\n face |bytes    packets\n    lo: 999 0 0 0 0 0 0 0 999 0 0 0 0 0 0 0\n  enp1s0: 1000 10 0 0 0 0 0 0 2000 20 0 0 0 0 0 0\n corta: 1 2 3\n  eth9: 1 2 3 4 5 6 7 8 9\n",
		"stat":       "cpu  100 0 100 800 0 0 0 0 0 0\ncpu0 1 2 3 4 5 6 7 8 9 10\ncpu1 50 0 50 0 0 0 0 0\nintr 1 2 3 4 5 6\ncpu2\ncpu3 1 2 3 4\n",
		"os-release": "NAME=\"Ubuntu\"\nPRETTY_NAME=\"Ubuntu 24.04.1 LTS\"\n",
	})
	if got := readUptime(); got != 93784 {
		t.Errorf("uptime: %d", got)
	}
	if got := readLoad(); got != [3]float64{0.52, 1.25, 2} {
		t.Errorf("carga: %v", got)
	}
	if got := readPhysRAMKB(); got != (0x200000fff-0x1000+1+0x4ffffffff-0x300000000+1)/1024 {
		t.Errorf("RAM física: %d", got)
	}
	if got := readMem(); got.AvailKB != 12000000 || got.UsedKB != 4000000 || got.TotalKB != readPhysRAMKB() {
		t.Errorf("memoria (total = la física, que es mayor): %+v", got)
	}
	if got := readNets(); !reflect.DeepEqual(got, []NetInfo{{Iface: "enp1s0", Rx: 1000, Tx: 2000}, {Iface: "eth9", Rx: 1, Tx: 9}}) {
		t.Errorf("red: %+v", got)
	}
	if got := readCoreStat(); !reflect.DeepEqual(got, []CoreStat{{Idle: 9, Total: 36}, {Idle: 0, Total: 100}, {Idle: 4, Total: 10}}) {
		t.Errorf("núcleos: %+v", got)
	}
	if got := osPretty(); got != "Ubuntu 24.04.1 LTS" {
		t.Errorf("sistema: %q", got)
	}
}

// Sin la RAM física (iomem ilegible sin root), el total es MemTotal.
func TestReadMemSinIomem(t *testing.T) {
	procFalso(t, map[string]string{"meminfo": "MemTotal: 8000 kB\nMemAvailable: 2000\n"})
	if got := readMem(); got != (MemInfo{TotalKB: 8000, UsedKB: 6000, AvailKB: 2000}) {
		t.Errorf("memoria: %+v", got)
	}
	procFalso(t, map[string]string{"uptime": "", "loadavg": "0.5", "os-release": "NAME=x\n"})
	if readUptime() != 0 || readLoad() != [3]float64{0.5, 0, 0} || osPretty() != "Linux" {
		t.Error("archivos cortos o sin PRETTY_NAME")
	}
}

// El uso de cada núcleo sale de comparar dos lecturas de /proc/stat.
func TestCoreRates(t *testing.T) {
	procFalso(t, map[string]string{"stat": "cpu0 0 0 0 100 0 0 0 0\ncpu1 0 0 0 100 0 0 0 0\ncpu2 0 0 0 0 0 0 0 0\n"})
	s := &server{}
	if s.coreRates() != nil {
		t.Error("la primera lectura no tiene con qué comparar")
	}
	// cpu0: 95 de 100 ocupado; cpu1: 50 de 100; cpu2: sin cambios.
	procFalso(t, map[string]string{"stat": "cpu0 95 0 0 105 0 0 0 0\ncpu1 50 0 0 150 0 0 0 0\ncpu2 0 0 0 0 0 0 0 0\n"})
	want := []CoreLoad{{N: 0, Pct: 95, Level: "crit", Color: "#f87171"}, {N: 1, Pct: 50, Level: "ok", Color: "#38bdf8"}, {N: 2, Pct: 0, Level: "ok", Color: "#38bdf8"}}
	if got := s.coreRates(); !reflect.DeepEqual(got, want) {
		t.Errorf("núcleos:\n%+v\nesperaba\n%+v", got, want)
	}
	// Contadores que bajan (reinicio, otro CPU): se recorta a 0..100. cpu0: el
	// total sube 10 pero idle sube 105; cpu1: el idle baja; cpu2: sube 1 ocupado.
	procFalso(t, map[string]string{"stat": "cpu0 0 0 0 210 0 0 0 0\ncpu1 300 0 0 0 0 0 0 0\ncpu2 1 0 0 0 0 0 0 0\n"})
	if got := s.coreRates(); got[0].Pct != 0 || got[1].Pct != 100 || got[2].Pct != 100 {
		t.Errorf("recorte: %+v", got)
	}
	// Si cambia la cantidad de núcleos, no se compara.
	procFalso(t, map[string]string{"stat": "cpu0 1 0 0 1 0 0 0 0\n"})
	if s.coreRates() != nil {
		t.Error("con otra cantidad de núcleos no se compara")
	}
}

func TestReadDisksYProcesos(t *testing.T) {
	sinCmd(t)
	if readDisks() != nil || readTopProcs() != nil {
		t.Error("sin df ni ps")
	}
	fakeCmd(t, "df", `printf 'Filesystem 1-blocks Used Available Capacity Mounted on\n/dev/nvme0n1p2 1000 250 750 25%% /\ntmpfs 10 1 9 10%% /run\n/dev/sda1 2000 1800 200 90%% /mnt/warden-backup\n/dev/corta 1\n'`)
	want := []DiskInfo{{Mount: "/", Total: 1000, Used: 250, Pct: 25}, {Mount: "/mnt/warden-backup", Total: 2000, Used: 1800, Pct: 90}}
	if got := readDisks(); !reflect.DeepEqual(got, want) {
		t.Errorf("discos: %+v", got)
	}
	fakeCmd(t, "ps", `echo "PID COMMAND %CPU %MEM"; echo "1 restic 350.0 2.0"; echo "corta"; i=2; while [ $i -le 12 ]; do echo "$i proc$i 1.0 0.1"; i=$((i+1)); done`)
	procs := readTopProcs()
	if len(procs) != 10 || procs[0] != (ProcRow{Pid: 1, Name: "restic", CPU: "350.0", Mem: "2.0", CPUPct: 100}) || procs[9].Name != "proc10" {
		t.Errorf("procesos (10 como mucho, CPU tope 100): %d %+v", len(procs), procs)
	}
}

func TestHumanRateYUptime(t *testing.T) {
	for bps, want := range map[float64]string{0: "0 B/s", 1023: "1023 B/s", 1024: "1 KB/s", 1024*1024 - 1: "1024 KB/s", 1024 * 1024: "1.0 MB/s"} {
		if got := humanRate(bps); got != want {
			t.Errorf("humanRate(%v) = %q, esperaba %q", bps, got, want)
		}
	}
	for s, want := range map[int64]string{59: "0m", 60: "1m", 3600: "1h 0m", 3660: "1h 1m", 86400: "1d 0h", 90000: "1d 1h"} {
		if got := humanUptime(s); got != want {
			t.Errorf("humanUptime(%d) = %q, esperaba %q", s, got, want)
		}
	}
}

// El gráfico de red: líneas y polígonos escalados al máximo de las muestras.
func TestComputeSparkline(t *testing.T) {
	if computeSparkline(nil) != (NetSparkline{}) {
		t.Error("sin muestras, sin gráfico")
	}
	got := computeSparkline([]NetSample{{DownBps: 0, UpBps: 1024}, {DownBps: 2048, UpBps: 0}})
	want := NetSparkline{
		DownLine: "0.0,60.0 400.0,4.8", UpLine: "0.0,32.4 400.0,60.0",
		DownPoly: "0.0,60.0 0.0,60.0 400.0,4.8 400.0,60.0", UpPoly: "0.0,60.0 0.0,32.4 400.0,60.0 400.0,60.0",
		MaxLabel: "2 KB/s",
	}
	if got != want {
		t.Errorf("gráfico:\n%+v\nesperaba\n%+v", got, want)
	}
	if got := computeSparkline([]NetSample{{}}); got.DownLine != "0.0,60.0" || got.MaxLabel != "1 B/s" {
		t.Errorf("una muestra en cero: %+v", got)
	}
}

// Los niveles de los medidores: 70 % ya es aviso y 90 % crítico.
func TestLevel(t *testing.T) {
	for pct, want := range map[int]string{0: "ok", 69: "ok", 70: "warn", 89: "warn", 90: "crit", 100: "crit"} {
		if got := level(pct); got != want {
			t.Errorf("level(%d) = %q, esperaba %q", pct, got, want)
		}
	}
}

// Los contenedores según docker ps: nombre, si corre y el estado legible.
func TestReadContainers(t *testing.T) {
	sinCmd(t)
	if readContainers() != nil {
		t.Error("sin docker")
	}
	fakeCmd(t, "docker", `printf 'docmost\trunning\tUp 2 hours\nviejo\texited\tExited (0) 3 days ago\n\nroto\n'`)
	want := []Container{{Name: "docmost", Status: "Up 2 hours", Up: true}, {Name: "viejo", Status: "Exited (0) 3 days ago"}}
	if got := readContainers(); !reflect.DeepEqual(got, want) {
		t.Errorf("contenedores: %+v", got)
	}
}
