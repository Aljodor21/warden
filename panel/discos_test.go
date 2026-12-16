package main

import (
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// lsblkFalso responde como lsblk según los argumentos. MNT es la carpeta
// donde está montado /dev/sdb1 (con el marcador de backup) y el sistema vive
// en un LVM sobre nvme0n1.
func lsblkFalso(t *testing.T, mnt string) {
	t.Helper()
	fakeCmd(t, "findmnt", `[ "$3" = / ] && echo /dev/mapper/vg-root`)
	fakeCmd(t, "lsblk", `case "$1 $2" in
"-snpo NAME") printf '/dev/mapper/vg-root\n/dev/nvme0n1p3\n/dev/nvme0n1\n' ;;
"-dpno NAME,SIZE,TYPE,MODEL") printf '/dev/nvme0n1 476.9G disk Samsung SSD 980\n/dev/sdb 1.8T disk\n/dev/sdc 931G disk WD Blue\n/dev/sdd 64G disk\n/dev/sr0 1024M rom DVD\n/dev/raro\n' ;;
"-rpno NAME,MOUNTPOINT") case "$3" in /dev/sdb) printf '/dev/sdb\n/dev/sdb1 `+mnt+`\n' ;; *) echo "$3" ;; esac ;;
"-rpno FSTYPE") [ "$3" = /dev/sdc ] && echo ext4 ;;
esac`)
}

// La lista de discos de Backups: el del sistema, el de backup (por su
// marcador), uno con datos y uno vacío; lo que no es disco no aparece.
func TestListDisks(t *testing.T) {
	sinCmd(t)
	if listDisks() != nil || systemDiskName() != "" {
		t.Error("sin lsblk no hay discos")
	}
	mnt := t.TempDir()
	_ = os.WriteFile(filepath.Join(mnt, backupMarker), []byte("id-123\n"), 0o644)
	lsblkFalso(t, mnt)
	if got := systemDiskName(); got != "nvme0n1" {
		t.Errorf("disco del sistema (debajo del LVM): %q", got)
	}
	want := []DiskRow{
		{Name: "/dev/nvme0n1", Size: "476.9G", Model: "Samsung SSD 980", Role: "SYSTEM", Detail: "disco del sistema (/)"},
		{Name: "/dev/sdb", Size: "1.8T", Role: "BACKUP", Detail: "backup warden · montado en " + mnt + " · id=id-123"},
		{Name: "/dev/sdc", Size: "931G", Model: "WD Blue", Role: "OTHER", Detail: "tiene datos (no es backup warden)"},
		{Name: "/dev/sdd", Size: "64G", Role: "EMPTY", Detail: "vacío / sin formato"},
	}
	if got := listDisks(); !reflect.DeepEqual(got, want) {
		t.Errorf("discos:\n%+v\nesperaba\n%+v", got, want)
	}
}

func TestSystemDiskNameFallas(t *testing.T) {
	sinCmd(t)
	fakeCmd(t, "findmnt", "echo /dev/sda2")
	if systemDiskName() != "" {
		t.Error("sin lsblk")
	}
	fakeCmd(t, "lsblk", "true")
	if systemDiskName() != "" {
		t.Error("lsblk sin salida")
	}
}

// Incluir o excluir una app del backup: invierte lo que hay en el archivo.
func TestBackupToggle(t *testing.T) {
	s := catalogoTemporal(t)
	t.Setenv("WARDEN_BACKUP_MOUNT", filepath.Join(t.TempDir(), "sin-disco"))
	viejo := backupDisabledFile
	backupDisabledFile = filepath.Join(t.TempDir(), "backup-disabled")
	t.Cleanup(func() { backupDisabledFile = viejo })
	_ = os.WriteFile(backupDisabledFile, []byte("immich\n\n"), 0o644)

	if b := postForm(s, "/backups/toggle", url.Values{"tag": {" "}}).Body.String(); !strings.Contains(b, "Falta el tag.") {
		t.Error("sin tag")
	}
	for tag, accion := range map[string]string{"immich": "on", "docmost": "off"} {
		t.Setenv("WARDEN_SALIDA", "1")
		b := postForm(s, "/backups/toggle", url.Values{"tag": {tag}}).Body.String()
		if want := "No pude cambiar el backup de &#39;" + tag + "&#39;: salida de warden backup-toggle " + tag + " " + accion; !strings.Contains(b, want) {
			t.Errorf("%s: esperaba %q", tag, want)
		}
		t.Setenv("WARDEN_SALIDA", "0")
		if b := postForm(s, "/backups/toggle", url.Values{"tag": {tag}}).Body.String(); strings.Contains(b, "No pude cambiar") {
			t.Errorf("%s bien: no debe mostrar error", tag)
		}
	}
}

// Montar el disco de backup: valida el disco, no pisa uno ya montado, pide la
// partición y avisa si mount falla.
func TestMontarDisco(t *testing.T) {
	s := catalogoTemporal(t)
	dir := t.TempDir()
	mount := filepath.Join(dir, "mnt")
	t.Setenv("WARDEN_BACKUP_MOUNT", mount)
	fakeCmd(t, "findmnt", `echo "$MONTADO"`)
	fakeCmd(t, "mount", `[ "$FALLA" = mount ] && { echo "no se pudo"; exit 1; }; true`)
	montar := func(d string) string { return postForm(s, "/backups/disk/mount", url.Values{"dev": {d}}).Body.String() }

	if !strings.Contains(montar("sdb"), "Disco inválido.") || !strings.Contains(montar(""), "Disco inválido.") {
		t.Error("disco inválido")
	}
	t.Setenv("MONTADO", "/dev/sdx1")
	if !strings.Contains(montar("/dev/sdb"), "Ya hay un disco montado en "+mount) {
		t.Error("ya montado")
	}
	t.Setenv("MONTADO", "")
	// dev de prueba: /dev/<algo> no existe acá, así que se usa la ruta del
	// archivo con el prefijo que exige el handler.
	if !strings.Contains(montar("/dev/no-existe-en-test"), "No encontré partición en /dev/no-existe-en-test") {
		t.Error("sin partición")
	}
	// diskFirstPart busca la partición en /dev de verdad, donde un test no
	// puede crear archivos: /dev/tty tiene su "partición" /dev/tty1 en
	// cualquier Linux con consola. mount es falso: no se monta nada.
	if _, err := os.Stat("/dev/tty1"); err != nil {
		t.Skip("no hay /dev/tty1 para simular la partición")
	}
	t.Setenv("FALLA", "mount")
	if b := montar("/dev/tty"); !strings.Contains(b, "Error al montar: no se pudo") {
		t.Errorf("mount falla:\n%.300s", b)
	}
	t.Setenv("FALLA", "")
	if b := montar("/dev/tty"); !strings.Contains(b, "Disco montado en "+mount+".") {
		t.Errorf("montar bien:\n%.300s", b)
	}
	_ = os.RemoveAll(mount)
	_ = os.WriteFile(mount, nil, 0o644) // la carpeta de montaje es un archivo
	if b := montar("/dev/tty"); !strings.Contains(b, "No pude crear "+mount) {
		t.Errorf("carpeta de montaje imposible:\n%.300s", b)
	}
}

// Preparar disco: valida el disco, nunca toca el del sistema y no lanza dos
// preparaciones a la vez.
func TestPrepararDiscoHandler(t *testing.T) {
	s := catalogoTemporal(t)
	t.Setenv("WARDEN_BACKUP_MOUNT", filepath.Join(t.TempDir(), "mnt"))
	lsblkFalso(t, t.TempDir())
	preparar := func(d string) string {
		return postForm(s, "/backups/disk/prepare", url.Values{"dev": {d}}).Body.String()
	}
	if !strings.Contains(preparar("sdb"), "Disco inválido.") {
		t.Error("disco inválido")
	}
	if !strings.Contains(preparar("/dev/nvme0n1"), "/dev/nvme0n1 es el disco del sistema — no lo toco.") {
		t.Error("debe negarse con el disco del sistema")
	}
	// Lanza la preparación. En este test no hay parted en el PATH (solo
	// comandos falsos), así que la tarea arranca y falla en el primer paso.
	if b := preparar("/dev/sdd"); !strings.Contains(b, `hx-trigger="every`) {
		t.Errorf("muestra el progreso:\n%.300s", b)
	}
	if log := esperarTarea(t, &s.diskPrep); !strings.Contains(log, "Particionando /dev/sdd") || !strings.Contains(log, "ERROR") {
		t.Errorf("la tarea debe haber corrido sobre /dev/sdd:\n%s", log)
	}

	s.diskPrep.start() // ya hay una corriendo: no lanza otra
	if b := preparar("/dev/sdb"); !strings.Contains(b, `hx-trigger="every`) {
		t.Errorf("con una en curso muestra su progreso:\n%.300s", b)
	}
	time.Sleep(50 * time.Millisecond)
	if log, _, _ := s.diskPrep.snapshot(); strings.Contains(log, "/dev/sdb") {
		t.Errorf("no debe lanzar otra preparación:\n%s", log)
	}
	s.diskPrep.finish()
}

// Guardar la clave del repo: se verifica contra el repo antes de guardarla;
// sin repo todavía se guarda directo.
func TestGuardarClaveRestic(t *testing.T) {
	s := catalogoTemporal(t)
	mount := t.TempDir()
	t.Setenv("WARDEN_BACKUP_MOUNT", mount)
	pass := filepath.Join(t.TempDir(), "pass")
	t.Setenv("RESTIC_PASS_FILE", pass)
	fakeCmd(t, "docker", `case "$RESTIC" in
mal) echo "Fatal: wrong password or no key found"; exit 1 ;;
roto) echo "repo dañado"; exit 1 ;;
*) echo "[]" ;;
esac`)
	guardar := func(p string) string {
		return postForm(s, "/backups/set-passfile", url.Values{"passphrase": {p}}).Body.String()
	}

	if !strings.Contains(guardar("  "), "La clave no puede estar vacía.") {
		t.Error("clave vacía")
	}
	if !strings.Contains(guardar("sin-repo"), "Clave verificada y guardada.") {
		t.Error("sin repo se guarda directo")
	}
	if b, _ := os.ReadFile(pass); string(b) != "sin-repo\n" {
		t.Errorf("clave guardada: %q", b)
	}

	_ = os.MkdirAll(filepath.Join(mount, "restic-repo"), 0o755)
	t.Setenv("RESTIC", "mal")
	if !strings.Contains(guardar("otra"), "Clave incorrecta") {
		t.Error("clave que no abre el repo")
	}
	t.Setenv("RESTIC", "roto")
	if !strings.Contains(guardar("otra"), "No pude verificar la clave: repo dañado") {
		t.Error("repo que falla por otra cosa")
	}
	if b, _ := os.ReadFile(pass); string(b) != "sin-repo\n" {
		t.Errorf("una clave que no se verificó no pisa la guardada: %q", b)
	}
	t.Setenv("RESTIC", "")
	if !strings.Contains(guardar(" buena "), "Clave verificada y guardada.") {
		t.Error("clave que abre el repo")
	}
	if fi, _ := os.Stat(pass); fi.Mode().Perm() != 0o600 {
		t.Errorf("permisos de la clave: %v", fi.Mode().Perm())
	}

	t.Setenv("RESTIC_PASS_FILE", filepath.Join(pass, "dentro-de-un-archivo"))
	if !strings.Contains(guardar("buena"), "No pude guardar la clave en ") {
		t.Error("clave que no se puede guardar")
	}
}

// Preparar solo acepta un disco entero de la lista que esté vacío o con
// datos ajenos; si no sabe cuál es el del sistema, no prepara ninguno.
func TestPrepararDiscoSoloDeLaLista(t *testing.T) {
	s := catalogoTemporal(t)
	mnt := t.TempDir()
	t.Setenv("WARDEN_BACKUP_MOUNT", mnt)
	lsblkFalso(t, mnt)
	preparar := func(d string) string {
		return postForm(s, "/backups/disk/prepare", url.Values{"dev": {d}}).Body.String()
	}
	for dev, want := range map[string]string{
		"/dev/nvme0n1p3": "/dev/nvme0n1p3 no es un disco que se pueda preparar.",
		"/dev/sdx":       "/dev/sdx no es un disco que se pueda preparar.",
		"/dev/sr0":       "/dev/sr0 no es un disco que se pueda preparar.",
	} {
		if b := preparar(dev); !strings.Contains(b, want) {
			t.Errorf("%s: esperaba %q en\n%.300s", dev, want, b)
		}
	}
	fakeCmd(t, "findmnt", "exit 1")
	if b := preparar("/dev/sdd"); !strings.Contains(b, "No pude averiguar cuál es el disco del sistema") {
		t.Errorf("sin disco del sistema conocido:\n%.300s", b)
	}
	if s.diskPrep.start() {
		s.diskPrep.finish()
	} else {
		t.Error("no debía arrancar ninguna preparación")
	}
}
