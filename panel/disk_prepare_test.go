package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// discoFalso: parted, mkfs.ext4, umount, mount, uuidgen y openssl falsos que
// anotan cada llamada en un archivo; el "disco" es un archivo en una carpeta
// temporal. FALLA=<comando> hace fallar ese comando.
func discoFalso(t *testing.T) (dev, mount, passfile, llamadas string) {
	t.Helper()
	viejo := partitionSettle
	partitionSettle = 0
	t.Cleanup(func() { partitionSettle = viejo })
	dir := t.TempDir()
	llamadas = filepath.Join(dir, "llamadas")
	sinCmd(t)
	for _, c := range []string{"parted", "mkfs.ext4", "umount", "mount"} {
		fakeCmd(t, c, `echo "`+c+` $*" >> `+llamadas+`; if [ "$FALLA" = "`+c+`" ]; then echo "salió mal `+c+`"; exit 1; fi`)
	}
	fakeCmd(t, "uuidgen", "echo 1234-abcd")
	fakeCmd(t, "openssl", `echo "openssl $*" >> `+llamadas+`; [ "$FALLA" = openssl ] && exit 1; echo CLAVENUEVA`)
	dev = filepath.Join(dir, "sdz")
	_ = os.WriteFile(dev+"1", nil, 0o644)
	return dev, filepath.Join(dir, "mnt"), filepath.Join(dir, "pass"), llamadas
}

func prepararDisco(t *testing.T, dev, mount, passfile string) string {
	t.Helper()
	var proc bgProcess
	proc.start()
	runDiskPrepare(context.Background(), &proc, dev, mount, passfile)
	log, running, done := proc.snapshot()
	if running || !done {
		t.Errorf("la tarea debe quedar terminada: running=%v done=%v", running, done)
	}
	return log
}

// Preparar el disco: particiona, formatea, monta, deja el marcador y la
// carpeta del repo, genera la clave si no hay y la muestra una vez.
func TestRunDiskPrepareBien(t *testing.T) {
	dev, mount, passfile, llamadas := discoFalso(t)
	log := prepararDisco(t, dev, mount, passfile)
	b, _ := os.ReadFile(llamadas)
	want := "parted -s " + dev + " mklabel gpt mkpart primary ext4 0% 100%\nmkfs.ext4 -F -q " + dev + "1\numount " + mount + "\nmount " + dev + "1 " + mount + "\nopenssl rand -base64 32\n"
	if string(b) != want {
		t.Errorf("comandos:\n%s\nesperaba:\n%s", b, want)
	}
	if m, _ := os.ReadFile(filepath.Join(mount, backupMarker)); string(m) != "1234-abcd\n" {
		t.Errorf("marcador: %q", m)
	}
	if fi, err := os.Stat(filepath.Join(mount, "restic-repo")); err != nil || !fi.IsDir() {
		t.Error("falta la carpeta del repo")
	}
	if fi, err := os.Stat(passfile); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("la clave debe quedar con permisos 600: %v", err)
	}
	for _, s := range []string{"Particionando " + dev, "Formateando " + dev + "1", "Montando en " + mount, "  CLAVENUEVA\n", "Disco listo."} {
		if !strings.Contains(log, s) {
			t.Errorf("el log no dice %q:\n%s", s, log)
		}
	}
}

// Con una clave ya guardada no se genera otra: se muestra la que había.
func TestRunDiskPrepareRespetaLaClave(t *testing.T) {
	dev, mount, passfile, llamadas := discoFalso(t)
	_ = os.WriteFile(passfile, []byte("CLAVEVIEJA\n"), 0o600)
	log := prepararDisco(t, dev, mount, passfile)
	if b, _ := os.ReadFile(llamadas); strings.Contains(string(b), "openssl") {
		t.Error("no debe generar otra clave")
	}
	if !strings.Contains(log, "  CLAVEVIEJA\n") {
		t.Errorf("debe mostrar la clave guardada:\n%s", log)
	}
}

// Cada paso que falla corta ahí, avisa por qué y no sigue con el siguiente.
func TestRunDiskPrepareFalla(t *testing.T) {
	casos := []struct{ falla, aviso, noSigue string }{
		{"parted", "ERROR: salió mal parted — exit status 1", "mkfs.ext4"},
		{"mkfs.ext4", "ERROR al formatear: salió mal mkfs.ext4", "mount "},
		{"mount", "ERROR al montar: salió mal mount", "openssl"},
		{"openssl", "ERROR al generar clave: exit status 1", "Disco listo"},
	}
	for _, c := range casos {
		dev, mount, passfile, llamadas := discoFalso(t)
		t.Setenv("FALLA", c.falla)
		log := prepararDisco(t, dev, mount, passfile)
		b, _ := os.ReadFile(llamadas)
		if !strings.Contains(log, c.aviso) || strings.Contains(log, "Disco listo") {
			t.Errorf("%s: el log no avisa %q:\n%s", c.falla, c.aviso, log)
		}
		if strings.Contains(string(b)+log, c.noSigue) && c.falla != "openssl" {
			t.Errorf("%s: siguió con %q:\n%s", c.falla, c.noSigue, b)
		}
	}

	dev, mount, passfile, _ := discoFalso(t)
	_ = os.Remove(dev + "1")
	if log := prepararDisco(t, dev, mount, passfile); !strings.Contains(log, "ERROR: no apareció la partición en "+dev) {
		t.Errorf("sin partición:\n%s", log)
	}
}

// Si la clave existe pero no se puede leer, se avisa en vez de mostrar vacío.
func TestRunDiskPrepareClaveIlegible(t *testing.T) {
	dev, mount, passfile, _ := discoFalso(t)
	_ = os.Mkdir(passfile, 0o755)
	if log := prepararDisco(t, dev, mount, passfile); !strings.Contains(log, "ERROR: no pude leer la clave en "+passfile) || strings.Contains(log, "Disco listo") {
		t.Errorf("clave ilegible:\n%s", log)
	}
}
