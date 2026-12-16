package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const backupMarker = ".warden-backup.id"

type DiskRow struct {
	Name   string
	Size   string
	Model  string
	Role   string // SYSTEM | BACKUP | OTHER | EMPTY
	Detail string
}

type Snapshot struct {
	ID      string   `json:"short_id"`
	Time    string   `json:"time"`
	Tags    []string `json:"tags"`
	Paths   []string `json:"paths"`
	Summary struct {
		TotalBytesProcessed int64 `json:"total_bytes_processed"`
	} `json:"summary"` // puede venir vacío según la versión de restic — se trata como opcional
	WhenAgo  string // calculado: "hace 2 horas"
	WhenFull string // calculado: fecha+hora legible
}

type BackupsView struct {
	Disks          []DiskRow
	BackupMount    string // "" si no hay ninguno montado
	Snapshots      []Snapshot
	FilesCount     int
	DBCount        int
	LastBackup     string // "hace 2 horas"
	LastBackupFull string // "23 Jun 2026, 13:45"
	AgeLevel       string // ok | warn | crit — semáforo de antigüedad
	RepoSize       string // tamaño total del repositorio restic
	SnapshotsErr   string

	TimerInstalled bool
	TimerActive    bool
	TimerNext      string // próxima ejecución, legible
	TimerLast      string // última ejecución que el timer disparó, legible
	HasBackupDisk  bool   // ya hay un disco con el marcador de warden — activar el timer no preguntará nada
	DiskMounted    bool   // hay un disco de backup MONTADO ahora mismo
	MissingPass    bool   // el passfile de restic no existe — mostrar formulario para ingresarlo
	VerifyOK       string // fecha del último restic check exitoso ("" = ninguno registrado)

	BackupRuns []BackupRun // cada corrida real (files+db juntos), para elegir cuál restaurar

	Apps []BackupAppRow // qué apps respalda el backup automático (con su toggle)
}

// BackupAppRow: una app del catálogo en la sección "Qué se respalda".
type BackupAppRow struct {
	Tag       string
	Name      string
	Initial   string
	PathCount int
	HasDB     bool
	BacksUp   bool // tiene rutas o BD que respaldar; false = kind:none (no aplica)
	Included  bool // entra al backup automático (no fue excluida a mano)
	WarnData  bool // excluida PERO respaldaría datos → mostrar aviso ⚠
}

// backupDisabledTags lee /etc/warden/backup-disabled (un tag por línea): los
// componentes que el usuario sacó del backup automático. Mismo archivo que
// lee modules/backup.sh.
// backupDisabledFile: las apps excluidas del backup, una por línea (lo escribe
// 'warden backup-toggle'). Variable para que los tests no lean /etc.
var backupDisabledFile = "/etc/warden/backup-disabled"

func backupDisabledTags() map[string]bool {
	out := map[string]bool{}
	b, err := os.ReadFile(backupDisabledFile)
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(b), "\n") {
		if t := strings.TrimSpace(line); t != "" {
			out[t] = true
		}
	}
	return out
}

// BackupRun: una corrida real de 'warden backup' — agrupa el snapshot de
// archivos y el de BD que se generaron juntos (siempre van pegados en el
// tiempo, uno justo después del otro). Restaurar siempre "lo más
// reciente" es una trampa real: si el backup automático corrió justo
// después de reinstalar una app (antes de que tuviera datos), ESE
// snapshot vacío se vuelve "el más nuevo" y tapa a uno viejo con
// contenido real — por eso se puede elegir cualquier corrida, no solo
// la última.
type BackupRun struct {
	FilesID, DBID     string
	WhenFull, WhenAgo string
	FilesSize, DBSize string // "" si la versión de restic no reporta tamaño
	Paths             []string
}

// systemDiskName replica bin/warden:system_disk() — el disco que contiene '/'.
func systemDiskName() string {
	out, err := exec.Command("findmnt", "-no", "SOURCE", "/").Output()
	if err != nil {
		return ""
	}
	src := strings.TrimSpace(string(out))
	chain, err := exec.Command("lsblk", "-snpo", "NAME", src).Output()
	if err != nil {
		return ""
	}
	lines := strings.Fields(strings.TrimSpace(string(chain)))
	if len(lines) == 0 {
		return ""
	}
	last := lines[len(lines)-1]
	parts := strings.Split(last, "/")
	return parts[len(parts)-1]
}

func listDisks() []DiskRow {
	out, err := exec.Command("lsblk", "-dpno", "NAME,SIZE,TYPE,MODEL").Output()
	if err != nil {
		return nil
	}
	sysd := systemDiskName()
	var rows []DiskRow
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || f[2] != "disk" {
			continue
		}
		name, size, model := f[0], f[1], strings.Join(f[3:], " ")
		role, detail := classifyDisk(name, sysd)
		rows = append(rows, DiskRow{Name: name, Size: size, Model: model, Role: role, Detail: detail})
	}
	return rows
}

func classifyDisk(disk, sysd string) (role, detail string) {
	short := disk[strings.LastIndex(disk, "/")+1:]
	if short == sysd {
		return "SYSTEM", "disco del sistema (/)"
	}
	if mp, id := diskMarkerMount(disk); mp != "" {
		return "BACKUP", "backup warden · montado en " + mp + " · id=" + id
	}
	if diskHasFS(disk) {
		return "OTHER", "tiene datos (no es backup warden)"
	}
	return "EMPTY", "vacío / sin formato"
}

func diskMarkerMount(disk string) (mount, id string) {
	out, err := exec.Command("lsblk", "-rpno", "NAME,MOUNTPOINT", disk).Output()
	if err != nil {
		return "", ""
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		mp := f[1]
		markerPath := mp + "/" + backupMarker
		if b, err := os.ReadFile(markerPath); err == nil {
			return mp, strings.TrimSpace(string(b))
		}
	}
	return "", ""
}

func diskHasFS(disk string) bool {
	out, err := exec.Command("lsblk", "-rpno", "FSTYPE", disk).Output()
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) != ""
}

func backupMount() string { return envOr("WARDEN_BACKUP_MOUNT", "/mnt/warden-backup") }

func resticPassFile() string {
	return envOr("RESTIC_PASS_FILE", "/root/.warden-restic-password")
}

// timerInfo lee el estado real de warden-backup.timer — no asume nada: si
// el timer no existe (porque este server nunca corrió 'warden register'),
// se reporta tal cual, sin fingir un estado.
func timerInfo() (installed, active bool, next, last string) {
	out, err := exec.Command("systemctl", "show", "warden-backup.timer",
		"--property=LoadState,ActiveState,NextElapseUSecRealtime,LastTriggerUSec").Output()
	if err != nil {
		return false, false, "", ""
	}
	props := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		kv := strings.SplitN(line, "=", 2)
		if len(kv) == 2 {
			props[kv[0]] = kv[1]
		}
	}
	installed = props["LoadState"] == "loaded"
	active = props["ActiveState"] == "active"
	next = parseTimerTime(props["NextElapseUSecRealtime"])
	last = parseTimerTime(props["LastTriggerUSec"])
	return
}

// parseTimerTime convierte el valor de NextElapseUSecRealtime/LastTriggerUSec
// a hora local. systemctl puede devolver microsegundos desde epoch O una
// cadena formateada en UTC ("Thu 2026-06-26 04:00:00 UTC") — los dos casos
// se manejan explícitamente para mostrar siempre la hora del servidor.
func parseTimerTime(raw string) string {
	if raw == "" || raw == "n/a" {
		return ""
	}
	// Caso 1: microsegundos desde epoch (entero)
	if usec, err := strconv.ParseInt(raw, 10, 64); err == nil && usec > 0 {
		return time.UnixMicro(usec).Local().Format("02 Jan, 15:04")
	}
	// Caso 2: texto de systemctl. El día puede venir en inglés ("Thu ...") o en
	// el idioma del sistema ("jue ..."): si no entra con el día, se prueba sin
	// él; fecha, hora y zona siempre vienen en formato estándar.
	if t, ok := parseFirst(raw, "Mon 2006-01-02 15:04:05 MST", "Mon 2006-01-02 15:04:05 -0700"); ok {
		return t
	}
	if fields := strings.Fields(raw); len(fields) >= 3 {
		if t, ok := parseFirst(strings.Join(fields[1:], " "),
			"2006-01-02 15:04:05 MST", "2006-01-02 15:04:05 -0700", "2006-01-02 15:04:05"); ok {
			return t
		}
	}
	return raw
}

// parseFirst prueba los formatos en orden y devuelve la hora local del primero
// que entra.
func parseFirst(raw string, layouts ...string) (string, bool) {
	for _, l := range layouts {
		if t, err := time.Parse(l, raw); err == nil {
			return t.Local().Format("02 Jan, 15:04"), true
		}
	}
	return "", false
}

func repoSizeHuman(repo string) string {
	out, err := exec.Command("du", "-sh", repo).Output()
	if err != nil {
		return ""
	}
	f := strings.Fields(string(out))
	if len(f) == 0 {
		return ""
	}
	return f[0]
}

func ageLevel(t time.Time) string { return ageLevelOf(time.Since(t)) }

func ageLevelOf(age time.Duration) string {
	switch {
	case age > 72*time.Hour:
		return "crit"
	case age > 24*time.Hour:
		return "warn"
	default:
		return "ok"
	}
}

func humanAgo(t time.Time) string { return humanAgoOf(time.Since(t)) }

func humanAgoOf(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "hace instantes"
	case d < time.Hour:
		return fmt.Sprintf("hace %d min", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("hace %d h", int(d.Hours()))
	default:
		return fmt.Sprintf("hace %d días", int(d.Hours()/24))
	}
}

// verifyOKFile lo escribe 'warden verify' (VERIFY_OK_FILE en backup.sh) con
// la fecha del último check exitoso. Variable para que los tests no lean /var.
var verifyOKFile = "/var/lib/warden/verify-ok"

func (s *server) gatherBackupsView() BackupsView {
	v := BackupsView{Disks: listDisks(), BackupMount: backupMount()}
	v.TimerInstalled, v.TimerActive, v.TimerNext, v.TimerLast = timerInfo()
	if b, err := os.ReadFile(verifyOKFile); err == nil {
		v.VerifyOK = strings.TrimSpace(string(b))
	}
	// Se arma siempre, aunque no haya disco/repo todavía.
	if comps, err := listComponentsMerged(s.catalogDirs()); err == nil {
		v.Apps = backupAppRows(comps, readContainers(), backupDisabledTags())
	}
	v.HasBackupDisk = hasBackupDisk(v.Disks)
	v.DiskMounted = backupDiskMounted(v.BackupMount)
	s.snapshotsSection(&v, v.BackupMount+"/restic-repo", resticPassFile())
	return v
}

// snapshotsSection completa la parte del repositorio: tamaño, si falta la
// clave, y los snapshots. Cada paso necesita el anterior: sin repo no hay
// nada que mostrar, sin clave ni Docker no se puede leer.
func (s *server) snapshotsSection(v *BackupsView, repo, passfile string) {
	if _, err := os.Stat(repo); err != nil {
		return
	}
	v.RepoSize = repoSizeHuman(repo)
	if _, err := os.Stat(passfile); err != nil {
		v.MissingPass = true
		return
	}
	if _, err := exec.LookPath("docker"); err != nil {
		v.SnapshotsErr = "Falta Docker instalado (restic corre en un contenedor) — corré 'sudo ./bootstrap.sh' primero."
		return
	}
	snaps, size, snapErr := s.cachedSnapshots(repo, passfile)
	v.RepoSize = size
	if snapErr != "" {
		v.SnapshotsErr = snapErr
		return
	}
	applySnapshots(v, snaps)
}

// backupAppRows arma "Qué se respalda": las apps del catálogo con su toggle.
// Solo las realmente instaladas (con contenedor en Docker, corriendo o no),
// igual que el Catálogo: las del catálogo-base que nunca se instalaron en este
// server no aparecen. Las de CI/CD quedan fuera, igual que en backup.sh.
func backupAppRows(comps []*Component, containers []Container, disabled map[string]bool) []BackupAppRow {
	existsByName := map[string]bool{}
	for _, c := range containers {
		existsByName[c.Name] = true
	}
	var rows []BackupAppRow
	for _, c := range comps {
		if c.IsDeployed() {
			continue
		}
		cname := c.Container
		if cname == "" {
			cname = c.Tag
		}
		if !existsByName[cname] && !hasAnyPrefixed(containers, c.Tag+"-") {
			continue
		}
		backsUp := len(c.Paths) > 0 || c.DBType != ""
		included := !disabled[c.Tag]
		rows = append(rows, BackupAppRow{
			Tag: c.Tag, Name: c.Name, Initial: firstLetter(c.Name),
			PathCount: len(c.Paths), HasDB: c.DBType != "",
			BacksUp: backsUp, Included: included,
			WarnData: backsUp && !included,
		})
	}
	return rows
}

func hasBackupDisk(disks []DiskRow) bool {
	for _, d := range disks {
		if d.Role == "BACKUP" {
			return true
		}
	}
	return false
}

// backupDiskMounted: ¿hay un disco de backup de warden montado ahora mismo?
func backupDiskMounted(mount string) bool {
	out, err := exec.Command("findmnt", "-no", "SOURCE", mount).Output()
	if err != nil || strings.TrimSpace(string(out)) == "" {
		return false
	}
	_, err = os.Stat(mount + "/" + backupMarker)
	return err == nil
}

// cachedSnapshots lee los snapshots con restic (en Docker), con un caché de
// 60 s: la página se refresca seguido y restic tarda. Devuelve también el
// tamaño del repo y el error a mostrar ("" si salió bien).
func (s *server) cachedSnapshots(repo, passfile string) ([]Snapshot, string, string) {
	const snapTTL = 60 * time.Second
	s.snapMu.Lock()
	if time.Since(s.snapCacheAt) < snapTTL {
		// Copia: applySnapshots escribe en cada snapshot y otra visita puede
		// estar leyendo la misma lista del caché al mismo tiempo.
		snaps, size, snapErr := append([]Snapshot(nil), s.snapCached...), s.snapCacheSize, s.snapCacheErr
		s.snapMu.Unlock()
		return snaps, size, snapErr
	}
	s.snapMu.Unlock()

	size := repoSizeHuman(repo)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", "run", "--rm",
		"-e", "RESTIC_PASSWORD_FILE=/pass",
		"-v", passfile+":/pass:ro",
		"-v", repo+":/repo",
		"restic/restic", "-r", "/repo", "snapshots", "--json").Output()
	var snaps []Snapshot
	var snapErr string
	if err != nil {
		detail := err.Error()
		if ee, ok := err.(*exec.ExitError); ok && len(ee.Stderr) > 0 {
			detail = strings.TrimSpace(string(ee.Stderr))
		}
		snapErr = "No pude leer los snapshots: " + detail
	} else if err2 := json.Unmarshal(out, &snaps); err2 != nil {
		snapErr = "Error al parsear snapshots."
	}
	s.snapMu.Lock()
	s.snapCached, s.snapCacheErr, s.snapCacheSize, s.snapCacheAt = snaps, snapErr, size, time.Now()
	s.snapMu.Unlock()
	return append([]Snapshot(nil), snaps...), size, snapErr
}

// applySnapshots completa la vista con lo que devolvió restic: fecha legible
// de cada snapshot, conteo por tipo, último backup con su semáforo y las
// corridas (files+db) para elegir cuál restaurar.
func applySnapshots(v *BackupsView, snaps []Snapshot) {
	for i, sn := range snaps {
		if t, err := time.Parse(time.RFC3339Nano, sn.Time); err == nil {
			snaps[i].WhenAgo = humanAgo(t)
			snaps[i].WhenFull = t.Local().Format("02 Jan 2006, 15:04")
		}
		for _, tag := range sn.Tags {
			if tag == "files" {
				v.FilesCount++
			} else if tag == "db" {
				v.DBCount++
			}
		}
	}
	v.Snapshots = snaps
	if len(snaps) > 0 {
		last := snaps[len(snaps)-1]
		v.LastBackup = last.WhenAgo
		v.LastBackupFull = last.WhenFull
		if t, err := time.Parse(time.RFC3339Nano, last.Time); err == nil {
			v.AgeLevel = ageLevel(t)
		}
	}
	v.BackupRuns = groupBackupRuns(snaps)
}

func (s *server) invalidateSnapCache() {
	s.snapMu.Lock()
	s.snapCacheAt = time.Time{}
	s.snapMu.Unlock()
}

// groupBackupRuns empareja cada snapshot de "files" con el de "db" más
// cercano en el tiempo (siempre se generan juntos, segundos aparte, en
// la misma corrida de 'warden backup') — para que el panel pueda ofrecer
// "restaurar desde esta corrida" sin asumir que la más reciente es la
// que tiene contenido real.
func groupBackupRuns(snaps []Snapshot) []BackupRun {
	var filesSnaps, dbSnaps []Snapshot
	for _, sn := range snaps {
		for _, tag := range sn.Tags {
			if tag == "files" {
				filesSnaps = append(filesSnaps, sn)
			} else if tag == "db" {
				dbSnaps = append(dbSnaps, sn)
			}
		}
	}
	var runs []BackupRun
	// Recorre de atrás para adelante: más reciente primero, el usuario decide
	// cuál usar, no se le impone.
	for i := len(filesSnaps) - 1; i >= 0; i-- {
		fs := filesSnaps[i]
		ft, err := time.Parse(time.RFC3339Nano, fs.Time)
		if err != nil {
			continue
		}
		run := BackupRun{FilesID: fs.ID, WhenFull: fs.WhenFull, WhenAgo: fs.WhenAgo, Paths: fs.Paths,
			FilesSize: snapSize(fs)}
		if db, ok := closestDB(ft, dbSnaps); ok {
			run.DBID, run.DBSize = db.ID, snapSize(db)
		}
		runs = append(runs, run)
	}
	return runs
}

// closestDB: el "compañero" de db, el más cercano en el tiempo, si está a
// menos de 1 minuto.
func closestDB(ft time.Time, dbSnaps []Snapshot) (Snapshot, bool) {
	var best Snapshot
	bestDiff := time.Hour
	for _, ds := range dbSnaps {
		dt, err := time.Parse(time.RFC3339Nano, ds.Time)
		if err != nil {
			continue
		}
		diff := dt.Sub(ft).Abs()
		if diff < bestDiff {
			bestDiff, best = diff, ds
		}
	}
	return best, bestDiff <= time.Minute
}

// snapSize: el tamaño procesado, o "" si restic no lo informó.
func snapSize(sn Snapshot) string {
	if sn.Summary.TotalBytesProcessed > 0 {
		return humanBytes(sn.Summary.TotalBytesProcessed)
	}
	return ""
}

func (s *server) handleBackupsPage(w http.ResponseWriter, r *http.Request) {
	render(w, "backups.html", map[string]any{
		"Page": "backups", "AdminUnlocked": s.isAdmin(r),
	})
}

func (s *server) handleBackupsContent(w http.ResponseWriter, r *http.Request) {
	render(w, "backups_fragment.html", map[string]any{"B": s.gatherBackupsView()})
}

// handleBackupToggle invierte el estado de backup de una app: si está
// incluida la excluye y viceversa. Delega en 'warden backup-toggle' para
// no duplicar la lógica del archivo de estado.
func (s *server) handleBackupToggle(w http.ResponseWriter, r *http.Request) {
	tag := strings.TrimSpace(r.FormValue("tag"))
	if tag == "" {
		render(w, "backups_fragment.html", map[string]any{"B": s.gatherBackupsView(), "Err": "Falta el tag."})
		return
	}
	action := "off" // por defecto excluir; si ya estaba excluida, la incluimos
	if backupDisabledTags()[tag] {
		action = "on"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	out, err := s.runWarden(ctx, "backup-toggle", tag, action)
	data := map[string]any{"B": s.gatherBackupsView()}
	if err != nil {
		data["Err"] = "No pude cambiar el backup de '" + tag + "': " + strings.TrimSpace(out)
	}
	render(w, "backups_fragment.html", data)
}

// Un backup real puede tardar varios minutos — mucho más que el
// WriteTimeout del servidor HTTP (30s). Corre en segundo plano; el botón
// solo lo dispara y avisa, sin bloquear la página.
func (s *server) handleBackupNow(w http.ResponseWriter, r *http.Request) {
	if !s.backupProc.start() {
		render(w, "backups_fragment.html", map[string]any{"B": s.gatherBackupsView(), "Running": true})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	go func() {
		defer cancel()
		runInBackground(ctx, &s.backupProc, "sudo", s.wardenBin, "backup")
		s.invalidateSnapCache()
	}()
	render(w, "backups_fragment.html", map[string]any{"B": s.gatherBackupsView(), "Running": true})
}

// Activar el timer es rápido y seguro de ejecutar sin TTY SOLO si ya hay un
// disco de backup detectado (si no, 'warden register' pregunta cuál usar —
// el botón ni aparece en ese caso, ver gatherBackupsView/HasBackupDisk).
func (s *server) handleRegisterTimer(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	out, err := s.runWarden(ctx, "register")
	data := map[string]any{"B": s.gatherBackupsView()}
	if err != nil {
		data["Err"] = "Falló: " + out
	}
	render(w, "backups_fragment.html", data)
}

// --- Gestión de disco desde el panel ---

func diskFirstPart(dev string) string {
	for _, p := range []string{dev + "p1", dev + "1"} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func (s *server) handleDiskMount(w http.ResponseWriter, r *http.Request) {
	dev := strings.TrimSpace(r.FormValue("dev"))
	if dev == "" || !strings.HasPrefix(dev, "/dev/") {
		s.renderBackupsErr(w, "Disco inválido.")
		return
	}
	mount := backupMount()
	if out, err := exec.Command("findmnt", "-no", "SOURCE", mount).Output(); err == nil {
		if strings.TrimSpace(string(out)) != "" {
			s.renderBackupsErr(w, "Ya hay un disco montado en "+mount+". Desmontalo primero.")
			return
		}
	}
	part := diskFirstPart(dev)
	if part == "" {
		s.renderBackupsErr(w, "No encontré partición en "+dev+". Preparalo primero.")
		return
	}
	if err := os.MkdirAll(mount, 0755); err != nil {
		s.renderBackupsErr(w, "No pude crear "+mount+": "+err.Error())
		return
	}
	if out, err := exec.Command("mount", part, mount).CombinedOutput(); err != nil {
		s.renderBackupsErr(w, "Error al montar: "+strings.TrimSpace(string(out)))
		return
	}
	data := map[string]any{"B": s.gatherBackupsView(), "Msg": "Disco montado en " + mount + "."}
	render(w, "backups_fragment.html", data)
}

func (s *server) handleDiskUnmount(w http.ResponseWriter, r *http.Request) {
	mount := backupMount()
	if out, err := exec.Command("umount", mount).CombinedOutput(); err != nil {
		s.renderBackupsErr(w, "Error al desmontar: "+strings.TrimSpace(string(out)))
		return
	}
	data := map[string]any{"B": s.gatherBackupsView(), "Msg": "Disco desmontado de " + mount + "."}
	render(w, "backups_fragment.html", data)
}

// handleDiskPrepare corre en background porque parted+mkfs puede tardar
// más que el WriteTimeout HTTP (30s) en un disco grande.
// diskNotPreparable: solo se prepara un disco entero de listDisks que esté
// vacío o con datos ajenos, y nunca si no se sabe cuál es el del sistema.
func diskNotPreparable(dev string) string {
	if systemDiskName() == "" {
		return "No pude averiguar cuál es el disco del sistema, así que no preparo ninguno."
	}
	for _, d := range listDisks() {
		if d.Name != dev {
			continue
		}
		switch d.Role {
		case "EMPTY", "OTHER":
			return ""
		case "SYSTEM":
			return dev + " es el disco del sistema — no lo toco."
		}
	}
	return dev + " no es un disco que se pueda preparar."
}

func (s *server) handleDiskPrepare(w http.ResponseWriter, r *http.Request) {
	dev := strings.TrimSpace(r.FormValue("dev"))
	if dev == "" || !strings.HasPrefix(dev, "/dev/") {
		s.renderBackupsErr(w, "Disco inválido.")
		return
	}
	if msg := diskNotPreparable(dev); msg != "" {
		s.renderBackupsErr(w, msg)
		return
	}
	if !s.diskPrep.start() {
		render(w, "disk_prep_log.html", map[string]any{"Running": true})
		return
	}
	ctx, cancel := bgCtx3min()
	go func() {
		defer cancel()
		runDiskPrepare(ctx, &s.diskPrep, dev, backupMount(), resticPassFile())
		s.invalidateSnapCache()
	}()
	render(w, "disk_prep_log.html", map[string]any{"Running": true})
}

func runDiskPrepare(ctx context.Context, proc *bgProcess, dev, mount, passfile string) {
	defer proc.finish()
	logf := func(msg string) { proc.Write([]byte(msg + "\n")) } //nolint:errcheck
	if err := prepareDisk(ctx, logf, dev, mount, passfile); err != nil {
		logf(err.Error())
		return
	}
	pass, err := os.ReadFile(passfile)
	if err != nil {
		logf("ERROR: no pude leer la clave en " + passfile + ": " + err.Error())
		return
	}
	for _, l := range []string{"",
		"══════════════════════════════════════════",
		"  CLAVE DE CIFRADO DEL BACKUP:",
		"  " + strings.TrimSpace(string(pass)),
		"══════════════════════════════════════════",
		"  Sin esta clave NO podés restaurar aunque tengas el disco.",
		"  Guardala en un gestor de contraseñas.",
		"",
		"Disco listo. Activá el backup automático con el botón de arriba."} {
		logf(l)
	}
}

// partitionSettle: cuánto esperar a que el kernel vea la partición nueva.
var partitionSettle = time.Second

// prepareDisk: particiona, formatea, monta, deja el marcador y la carpeta del
// repo, y genera la clave si no existe. Corta en el primer paso que falla.
func prepareDisk(ctx context.Context, logf func(string), dev, mount, passfile string) error {
	logf("Particionando " + dev + " (GPT)...")
	if out, err := exec.CommandContext(ctx, "parted", "-s", dev, "mklabel", "gpt", "mkpart", "primary", "ext4", "0%", "100%").CombinedOutput(); err != nil {
		return fmt.Errorf("ERROR: %s — %v", strings.TrimSpace(string(out)), err)
	}
	time.Sleep(partitionSettle)
	part := diskFirstPart(dev)
	if part == "" {
		return errors.New("ERROR: no apareció la partición en " + dev)
	}
	logf("Formateando " + part + " como ext4...")
	if out, err := exec.CommandContext(ctx, "mkfs.ext4", "-F", "-q", part).CombinedOutput(); err != nil {
		return errors.New("ERROR al formatear: " + strings.TrimSpace(string(out)))
	}
	logf("Montando en " + mount + "...")
	exec.CommandContext(ctx, "umount", mount).Run() //nolint:errcheck
	if err := os.MkdirAll(mount, 0755); err != nil {
		return errors.New("ERROR: no pude crear " + mount)
	}
	if out, err := exec.Command("mount", part, mount).CombinedOutput(); err != nil {
		return errors.New("ERROR al montar: " + strings.TrimSpace(string(out)))
	}
	logf("Escribiendo marcador warden...")
	writeDiskMarker(mount)
	if _, err := os.Stat(passfile); err == nil {
		return nil
	}
	logf("Generando clave restic en " + passfile + "...")
	out, err := exec.Command("openssl", "rand", "-base64", "32").Output()
	if err != nil {
		return errors.New("ERROR al generar clave: " + err.Error())
	}
	os.WriteFile(passfile, out, 0600) //nolint:errcheck
	return nil
}

// writeDiskMarker deja el id del disco (para reconocerlo al enchufarlo) y la
// carpeta del repo de restic.
func writeDiskMarker(mount string) {
	uuidOut, _ := exec.Command("uuidgen").Output()
	if len(strings.TrimSpace(string(uuidOut))) == 0 {
		uuidOut, _ = os.ReadFile("/proc/sys/kernel/random/uuid")
	}
	os.WriteFile(mount+"/"+backupMarker, []byte(strings.TrimSpace(string(uuidOut))+"\n"), 0644) //nolint:errcheck
	os.MkdirAll(mount+"/restic-repo", 0755)                                                     //nolint:errcheck
}

func (s *server) handleSetPassfile(w http.ResponseWriter, r *http.Request) {
	pass := strings.TrimSpace(r.FormValue("passphrase"))
	if pass == "" {
		s.renderBackupsErr(w, "La clave no puede estar vacía.")
		return
	}

	// Validar contra el repo antes de guardar permanentemente.
	repo := backupMount() + "/restic-repo"
	if _, err := os.Stat(repo); err == nil {
		tmp, err := os.CreateTemp("", "warden-pass-*")
		if err == nil {
			tmp.WriteString(pass + "\n")
			tmp.Close()
			defer os.Remove(tmp.Name())

			ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
			defer cancel()
			out, err := exec.CommandContext(ctx, "docker", "run", "--rm",
				"-e", "RESTIC_PASSWORD_FILE=/pass",
				"-v", tmp.Name()+":/pass:ro",
				"-v", repo+":/repo:ro",
				"restic/restic", "-r", "/repo", "snapshots", "--no-lock", "--json").CombinedOutput()
			if err != nil {
				detail := strings.TrimSpace(string(out))
				if strings.Contains(detail, "wrong password") || strings.Contains(detail, "MAC verification") {
					s.renderBackupsErr(w, "Clave incorrecta — no coincide con la del repositorio. Revisá que la copiaste bien.")
				} else {
					s.renderBackupsErr(w, "No pude verificar la clave: "+detail)
				}
				return
			}
		}
	}

	pf := resticPassFile()
	if err := os.WriteFile(pf, []byte(pass+"\n"), 0600); err != nil {
		s.renderBackupsErr(w, "No pude guardar la clave en "+pf+": "+err.Error())
		return
	}
	data := map[string]any{"B": s.gatherBackupsView(), "Msg": "Clave verificada y guardada. Ya podés ver los snapshots."}
	render(w, "backups_fragment.html", data)
}

func (s *server) renderBackupsErr(w http.ResponseWriter, msg string) {
	render(w, "backups_fragment.html", map[string]any{"B": s.gatherBackupsView(), "Err": msg})
}
