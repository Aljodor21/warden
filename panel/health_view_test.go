package main

import (
	"reflect"
	"testing"
)

// CPU: la carga de 1 min sobre los núcleos, tope 100 %, y sin núcleos 0.
func TestCPUGauge(t *testing.T) {
	g := cpuGauge(Health{Cores: 4, Load: [3]float64{3, 0, 0}})
	if g.Pct != 75 || g.Level != "warn" || g.Color != "#f59e0b" || g.Detail != "3.00 carga · 4 núcleos" || g.Arc != 0.75*188.5 {
		t.Errorf("75 %%: %+v", g)
	}
	if g := cpuGauge(Health{Cores: 2, Load: [3]float64{9, 0, 0}}); g.Pct != 100 || g.Level != "crit" {
		t.Errorf("tope 100: %+v", g)
	}
	if g := cpuGauge(Health{Cores: 1, Load: [3]float64{0.5, 0, 0}}); g.Pct != 50 {
		t.Errorf("un núcleo: %+v", g)
	}
	if g := cpuGauge(Health{Cores: 0, Load: [3]float64{1, 0, 0}}); g.Pct != 0 || g.Level != "ok" {
		t.Errorf("sin núcleos: %+v", g)
	}
}

func TestRAMGauge(t *testing.T) {
	g := ramGauge(MemInfo{TotalKB: 16 << 20, UsedKB: 4 << 20, AvailKB: 12 << 20})
	want := Gauge{Label: "RAM", Pct: 25, FreePct: 75, Level: "ok", Detail: "4.0 GB", FreeStr: "12.0 GB", TotalStr: "16.0 GB", Arc: 0.25 * 188.5, Color: "#38bdf8"}
	if g != want {
		t.Errorf("RAM:\n%+v\nesperaba\n%+v", g, want)
	}
	if g := ramGauge(MemInfo{TotalKB: 1, UsedKB: 1, AvailKB: 1}); g.Pct != 100 || g.FreePct != 100 {
		t.Errorf("1 KB: %+v", g)
	}
	if g := ramGauge(MemInfo{}); g.Pct != 0 || g.FreePct != 0 {
		t.Errorf("sin datos de memoria: %+v", g)
	}
}

func TestDiskGauges(t *testing.T) {
	gs := diskGauges([]DiskInfo{{Mount: "/", Total: 100 << 30, Used: 95 << 30, Pct: 95}})
	want := []Gauge{{Label: "/", Pct: 95, Level: "crit", Detail: "95.0 GB / 100.0 GB", Arc: 0.95 * 188.5, Color: "#f87171"}}
	if !reflect.DeepEqual(gs, want) {
		t.Errorf("discos: %+v", gs)
	}
	if diskGauges(nil) != nil {
		t.Error("sin discos, sin medidores")
	}
}

// Las apps se cuentan y se separan en instaladas por warden y desplegadas por
// CI/CD; los contenedores sueltos se cuentan aparte.
func TestSortApps(t *testing.T) {
	var v HealthView
	apps := []AppCard{{Tag: "a", Up: true}, {Tag: "b", Deployed: true, Up: true}, {Tag: "c"}}
	sortApps(&v, apps, []Container{{Name: "x", Up: true}, {Name: "y"}})
	if v.TotalCount != 3 || v.UpCount != 2 || len(v.InstalledApps) != 2 || len(v.DeployedApps) != 1 || v.DeployedApps[0].Tag != "b" ||
		v.OthersTotal != 2 || v.OthersUp != 1 || len(v.Others) != 2 {
		t.Errorf("conteo: %+v", v)
	}
}

// El historial de red guarda las últimas 40 muestras, de la más vieja a la
// más nueva.
func TestRecordNetSample(t *testing.T) {
	s := &server{}
	if got := s.recordNetSample(1, 2); !reflect.DeepEqual(got, []NetSample{{1, 2}}) {
		t.Errorf("primera muestra: %+v", got)
	}
	var got []NetSample
	for i := 2; i <= 45; i++ {
		got = s.recordNetSample(float64(i), 0)
	}
	if len(got) != 40 || got[0].DownBps != 6 || got[39].DownBps != 45 {
		t.Errorf("con 45 muestras: %d, primera %v, última %v", len(got), got[0].DownBps, got[len(got)-1].DownBps)
	}
}
