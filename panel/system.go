package main

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const ageKeyPath = "/etc/warden/age.key"

type SystemView struct {
	TailscaleInstalled       bool
	TailscaleConnected       bool
	TailscaleIP              string
	TailscaleExitNode        bool
	TailscaleSubnetActive    bool
	TailscaleSubnet          string
	TailscaleSuggestedSubnet string

	AgeKeyExists           bool
	SecretsExist           bool // hay al menos un *.tar.age guardado
	SecretsCount           int
	CloudflareSet          bool     // /etc/cloudflared/config.yml existe (hay túnel)
	CloudflareID           string   // ID del túnel configurado, si hay uno
	CloudflareHosts        []string // hostnames que el túnel sirve (vault.midominio.com, ...)
	CloudflareTunnelDomain string   // dominio EXACTO al que está atado el túnel (del cert.pem)
	CloudflareZones        []string // dominios de tu cuenta (vía API token) — fallback si no detectamos el exacto
	CloudflareTokenSet     bool     // hay un API Token guardado (para borrar registros DNS)
	Runners                []RunnerInfo

	Timezone string // zona horaria activa del sistema (IANA)
	UseLocal bool   // los links del dashboard usan hostname.local (modo LAN/mDNS)

	NtfyURL     string // URL del servidor ntfy configurado (vacío = sin alertas)
	NtfyRunning bool   // el contenedor ntfy está corriendo en este server

	Lan         lanStatus // WARDEN_LAN contra la red real (vacío si 'warden lan' falló)
	WatchActivo bool      // warden-watch.timer corre: avisa caídas y cambios de red

	Horario horarioStatus // apagado/encendido automático
}

// ContainerMem: una fila de 'docker stats' — cuánta RAM usa un contenedor
// puntual, para responder "¿cuánto le agregó X al total?" en vez de solo
// ver el total general del sistema (que ya se ve en el Dashboard).
type ContainerMem struct {
	Name  string
	Mem   string
	bytes int64
}

func tailscaleConnected() bool {
	out, err := exec.Command("tailscale", "ip", "-4").Output()
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) != ""
}

func (s *server) gatherSystemView() SystemView {
	v := SystemView{}
	tailscaleSection(&v)

	if _, err := os.Stat(ageKeyPath); err == nil {
		v.AgeKeyExists = true
	}
	v.CloudflareSet = cloudflareConfigured()
	v.CloudflareID = cloudflareTunnelID()
	v.CloudflareHosts = cloudflareIngressHosts()
	v.CloudflareTokenSet = cloudflareTokenExists()
	v.CloudflareTunnelDomain, v.CloudflareZones = cloudflareDomain(
		v.CloudflareSet, v.CloudflareTokenSet, v.CloudflareHosts, cloudflareTunnelDomain, cloudflareZones)
	v.Runners = listRunners()
	v.SecretsCount = secretsCount(s.siteSecretsDir())
	v.SecretsExist = v.SecretsCount > 0

	v.Timezone = systemTimezone()
	v.UseLocal = useLocalSuffix()
	ntfySection(&v)

	v.Lan, _ = s.lanStatus()
	v.WatchActivo = watchTimerActive()
	v.Horario = s.horarioStatus()
	return v
}

// tailscaleSection: instalado, conectado (con su IP) y, si está conectado,
// los toggles de exit node y subnet router que guarda warden.
func tailscaleSection(v *SystemView) {
	if _, err := exec.LookPath("tailscale"); err != nil {
		return
	}
	v.TailscaleInstalled = true
	out, err := exec.Command("tailscale", "ip", "-4").Output()
	ip := strings.TrimSpace(string(out))
	if err != nil || ip == "" {
		return
	}
	v.TailscaleConnected = true
	v.TailscaleIP = ip
	if _, err := os.Stat(tailscaleExitFile); err == nil {
		v.TailscaleExitNode = true
	}
	if b, err := os.ReadFile(tailscaleSubnetFile); err == nil {
		if sub := strings.TrimSpace(string(b)); sub != "" {
			v.TailscaleSubnetActive = true
			v.TailscaleSubnet = sub
		}
	}
	v.TailscaleSuggestedSubnet = detectLocalSubnet()
}

// cloudflareDomain decide el dominio del túnel: primero de los hosts que ya
// sirve (sin red, instantáneo); si no hay hosts (túnel recién creado) y hay
// token, de la API; si la API tampoco lo sabe, devuelve las zonas de la cuenta
// para que el usuario elija.
func cloudflareDomain(set, tokenSet bool, hosts []string, apiDomain func() string, zones func() []string) (string, []string) {
	if !set {
		return "", nil
	}
	domain := ""
	if len(hosts) > 0 {
		domain = rootDomainFromHost(hosts[0])
	}
	if domain != "" || !tokenSet {
		return domain, nil
	}
	if domain = apiDomain(); domain != "" {
		return domain, nil
	}
	return "", zones()
}

// secretsCount: cuántos respaldos cifrados de credenciales (*.tar.age) hay.
func secretsCount(dir string) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tar.age") {
			n++
		}
	}
	return n
}

// ntfySection: si ntfy corre y todavía no hay URL guardada, la detecta y la
// guarda (así las alertas funcionan sin configurar nada).
func ntfySection(v *SystemView) {
	v.NtfyRunning = ntfyContainerRunning()
	v.NtfyURL = ntfyConfiguredURL()
	if v.NtfyRunning && v.NtfyURL == "" {
		if detected := ntfyDetectURL(); detected != "" {
			_ = os.MkdirAll(filepath.Dir(ntfyURLFile), 0o755)
			_ = os.WriteFile(ntfyURLFile, []byte(detected+"\n"), 0o644)
			v.NtfyURL = detected
		}
	}
}

// Archivos de estado que comparten warden (bash) y el panel. Son variables
// y no constantes para que los tests usen una carpeta temporal y no /etc.
var (
	ntfyURLFile         = "/etc/warden/ntfy-url"
	tailscaleExitFile   = "/etc/warden/tailscale-exitnode"
	tailscaleSubnetFile = "/etc/warden/tailscale-subnet"
)

func ntfyConfiguredURL() string {
	b, err := os.ReadFile(ntfyURLFile)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func ntfyContainerRunning() bool {
	out, err := exec.Command("docker", "inspect", "--format", "{{.State.Status}}", "ntfy").Output()
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) == "running"
}

// ntfyDetectURL lee el puerto publicado del contenedor ntfy y devuelve
// la URL local. Sin esto, el usuario tendría que escribir la URL a mano
// aunque ntfy ya esté corriendo en el mismo server.
func ntfyDetectURL() string {
	out, err := exec.Command("docker", "inspect", "--format",
		`{{range $p, $b := .NetworkSettings.Ports}}{{if $b}}{{(index $b 0).HostPort}}{{end}}{{end}}`,
		"ntfy").Output()
	if err != nil {
		return ""
	}
	port := strings.TrimSpace(string(out))
	if port == "" {
		return ""
	}
	return "http://localhost:" + port
}

func (s *server) handleNtfyURLSave(w http.ResponseWriter, r *http.Request) {
	url := strings.TrimSpace(r.FormValue("ntfy_url"))
	if url == "" {
		_ = os.Remove(ntfyURLFile)
	} else {
		_ = os.MkdirAll(filepath.Dir(ntfyURLFile), 0o755)
		_ = os.WriteFile(ntfyURLFile, []byte(url+"\n"), 0o644)
	}
	withSys := func() map[string]any { return map[string]any{"Sys": s.gatherSystemView()} }
	render(w, "system_fragment.html", withSys())
}

func (s *server) handleNtfyTest(w http.ResponseWriter, r *http.Request) {
	url := ntfyConfiguredURL()
	msg := "Sin URL configurada."
	if url != "" {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		req, err := newNtfyRequest(ctx, url, "warden — prueba", "Las alertas push están funcionando correctamente.")
		if err == nil {
			resp, err2 := (&http.Client{}).Do(req)
			if err2 == nil {
				resp.Body.Close()
				msg = "Notificación enviada a " + url + "/warden"
			} else {
				msg = "Error al enviar: " + err2.Error()
			}
		}
	}
	withSys := func() map[string]any {
		d := map[string]any{"Sys": s.gatherSystemView()}
		d["NtfyMsg"] = msg
		return d
	}
	render(w, "system_fragment.html", withSys())
}

func (s *server) handleNtfyInstall(w http.ResponseWriter, r *http.Request) {
	if s.ntfyProc.start() {
		go func() {
			defer s.ntfyProc.finish()
			ctx, cancel := bgCtx3min()
			defer cancel()
			runInBackground(ctx, &s.ntfyProc, "sudo", s.wardenBin, "ntfy")
		}()
	}
	s.renderNtfyLog(w)
}

func (s *server) handleNtfyInstallLog(w http.ResponseWriter, r *http.Request) {
	s.renderNtfyLog(w)
}

func (s *server) renderNtfyLog(w http.ResponseWriter) {
	logText, running, done := s.ntfyProc.snapshot()
	success := done &&
		!strings.Contains(logText, "\n! ") && !strings.HasPrefix(logText, "! ") &&
		!strings.Contains(logText, "command not found") &&
		!strings.Contains(logText, "not found") &&
		!strings.Contains(logText, "Error") && !strings.Contains(logText, "error")
	// Éxito: refrescar toda la sección para que muestre ntfy como activo.
	if success {
		w.Header().Set("HX-Retarget", "#system-status")
		w.Header().Set("HX-Reswap", "innerHTML")
		render(w, "system_fragment.html", map[string]any{"Sys": s.gatherSystemView()})
		return
	}
	render(w, "ntfy_log.html", map[string]any{"Log": logText, "Running": running, "Done": done, "Success": false})
}

// newNtfyRequest arma la petición HTTP para ntfy sin dependencia externa.
func newNtfyRequest(ctx context.Context, serverURL, title, body string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, serverURL+"/warden", strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Title", title)
	req.Header.Set("Priority", "default")
	req.Header.Set("Tags", "bell")
	return req, nil
}

// handleLocalToggle activa/desactiva el modo ".local" en los links del
// dashboard (para acceder desde la LAN por mDNS; por Tailscale, nombre pelado).
func (s *server) handleLocalToggle(w http.ResponseWriter, r *http.Request) {
	const f = "/etc/warden/use-local"
	if useLocalSuffix() {
		_ = os.Remove(f)
	} else {
		_ = os.MkdirAll("/etc/warden", 0o755)
		_ = os.WriteFile(f, []byte("1\n"), 0o644)
	}
	s.renderSystemAction(w, "Modo de acceso actualizado — recargá el Dashboard para ver los links nuevos.", nil)
}

func (s *server) handleSystemMem(w http.ResponseWriter, r *http.Request) {
	panelBytes := panelMemBytes()
	containers := containerMemStats()
	total := panelBytes
	for _, c := range containers {
		total += c.bytes
	}
	render(w, "system_mem.html", map[string]any{
		"PanelMem":    humanBytes(panelBytes),
		"Containers":  containers,
		"TotalMemAll": humanBytes(total),
	})
}

func systemTimezone() string {
	b, err := os.ReadFile("/etc/timezone")
	if err == nil {
		if tz := strings.TrimSpace(string(b)); tz != "" {
			return tz
		}
	}
	out, err := exec.Command("timedatectl", "show", "--value", "-p", "Timezone").Output()
	if err == nil {
		if tz := strings.TrimSpace(string(out)); tz != "" {
			return tz
		}
	}
	return "UTC"
}

// panelMemBytes: RAM (RSS) del propio proceso warden-panel — vive nativo en
// el host, no en un contenedor, así que no aparece en 'docker stats'.
func panelMemBytes() int64 {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				kb, _ := strconv.ParseInt(fields[1], 10, 64)
				return kb * 1024
			}
		}
	}
	return 0
}

// containerMemStats: cuánta RAM usa cada contenedor corriendo — responde
// "¿cuánto le suma X al total?" en vez de solo el porcentaje general del
// sistema que ya se ve en el Dashboard.
func containerMemStats() []ContainerMem {
	out, err := exec.Command("docker", "stats", "--no-stream", "--format", "{{.Name}}\t{{.MemUsage}}").Output()
	if err != nil {
		return nil
	}
	var rows []ContainerMem
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 {
			continue
		}
		// MemUsage viene como "12.34MiB / 1.944GiB" — solo nos importa el usado.
		used := strings.TrimSpace(strings.SplitN(parts[1], "/", 2)[0])
		b := parseDockerMem(used)
		rows = append(rows, ContainerMem{Name: parts[0], Mem: used, bytes: b})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].bytes > rows[j].bytes })
	return rows
}

// parseDockerMem convierte "12.34MiB" / "512KiB" / "1.2GiB" a bytes.
// El orden de los sufijos importa: "B" también coincide con el final de
// "MiB"/"GiB" — hay que probar los más largos primero (un map, al iterar
// en orden no garantizado, puede chequear "B" antes que "MiB" y truncar
// mal el número).
func parseDockerMem(s string) int64 {
	type unit struct {
		suffix string
		mult   float64
	}
	units := []unit{
		{"TiB", 1 << 40}, {"GiB", 1 << 30}, {"MiB", 1 << 20}, {"KiB", 1 << 10}, {"B", 1},
	}
	for _, u := range units {
		if strings.HasSuffix(s, u.suffix) {
			numStr := strings.TrimSuffix(s, u.suffix)
			n, err := strconv.ParseFloat(numStr, 64)
			if err != nil {
				return 0
			}
			return int64(n * u.mult)
		}
	}
	return 0
}

func detectLocalSubnet() string {
	out, err := exec.Command("ip", "route", "show", "scope", "link").Output()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		skip := false
		for _, bad := range []string{"lo ", "docker", "br-", "veth", "tailscale", "169."} {
			if strings.Contains(line, bad) {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) > 0 && strings.Contains(fields[0], "/") {
			return fields[0]
		}
	}
	return ""
}

func (s *server) siteSecretsDir() string {
	return s.root + "/site/secrets" // modules/secrets.sh: SECRETS_DIR = $WARDEN_ROOT/site/secrets
}

func (s *server) handleSystem(w http.ResponseWriter, r *http.Request) {
	render(w, "system.html", map[string]any{
		"Page": "system", "AdminUnlocked": s.isAdmin(r), "Sys": s.gatherSystemView(),
	})
}

func (s *server) handleVPNExitNode(w http.ResponseWriter, r *http.Request) {
	action := r.FormValue("action") // "on" o "off"
	if action != "on" && action != "off" {
		s.renderSystemErr(w, "Acción inválida.")
		return
	}
	s.wardenAction(w, r, 30*time.Second, "vpn", "exit-node", action)
}

func (s *server) handleVPNSubnet(w http.ResponseWriter, r *http.Request) {
	action := r.FormValue("action") // "on" o "off"
	if action != "on" && action != "off" {
		s.renderSystemErr(w, "Acción inválida.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if action == "on" {
		subnet := strings.TrimSpace(r.FormValue("subnet"))
		if subnet == "" {
			s.renderSystemErr(w, "La subred no puede estar vacía.")
			return
		}
		out, err := s.runWarden(ctx, "vpn", "subnet", "on", subnet)
		s.renderSystemAction(w, out, err)
		return
	}
	out, err := s.runWarden(ctx, "vpn", "subnet", "off")
	s.renderSystemAction(w, out, err)
}

func (s *server) handleCloudflareReset(w http.ResponseWriter, r *http.Request) {
	s.wardenAction(w, r, 60*time.Second, "cloudflare-reset") // delete+cleanup tarda un poco
}

func (s *server) handleVPNInstall(w http.ResponseWriter, r *http.Request) {
	if s.vpnProc.start() {
		go func() {
			defer s.vpnProc.finish()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			runInBackground(ctx, &s.vpnProc, "sudo", s.wardenBin, "vpn")
		}()
	}
	s.renderVPNLog(w)
}

func (s *server) handleVPNLog(w http.ResponseWriter, r *http.Request) {
	s.renderVPNLog(w)
}

func (s *server) renderVPNLog(w http.ResponseWriter) {
	logText, running, done := s.vpnProc.snapshot()
	// Si terminó y tailscale ya está conectado, refrescar toda la sección.
	if done && tailscaleConnected() {
		w.Header().Set("HX-Retarget", "#system-status")
		w.Header().Set("HX-Reswap", "innerHTML")
		render(w, "system_fragment.html", map[string]any{"Sys": s.gatherSystemView()})
		return
	}
	render(w, "vpn_log.html", map[string]any{"Log": logText, "Running": running, "Done": done})
}

func (s *server) handleSecretsInit(w http.ResponseWriter, r *http.Request) {
	s.wardenAction(w, r, 20*time.Second, "secrets", "init")
}

func (s *server) handleSecretsSave(w http.ResponseWriter, r *http.Request) {
	s.wardenAction(w, r, 20*time.Second, "secrets", "save")
}

// renderSystemErr y renderSystemOK redibujan Sistema con el resultado de una
// acción (el navegador lo mueve encima de la fila del botón).
func (s *server) renderSystemErr(w http.ResponseWriter, msg string) {
	render(w, "system_fragment.html", map[string]any{"Sys": s.gatherSystemView(), "Err": msg})
}

func (s *server) renderSystemOK(w http.ResponseWriter, msg string) {
	render(w, "system_fragment.html", map[string]any{"Sys": s.gatherSystemView(), "Output": msg})
}

// wardenStep corre 'warden <args>' y redibuja Sistema: okMsg si salió bien, o
// errPrefix con la salida de warden si falló.
func (s *server) wardenStep(w http.ResponseWriter, timeout time.Duration, errPrefix, okMsg string, args ...string) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if out, err := s.runWarden(ctx, args...); err != nil {
		s.renderSystemErr(w, errPrefix+strings.TrimSpace(out))
		return
	}
	s.renderSystemOK(w, okMsg)
}

// wardenAction corre 'warden <args>' y muestra su salida tal cual (con
// "Falló:" si salió mal).
func (s *server) wardenAction(w http.ResponseWriter, r *http.Request, timeout time.Duration, args ...string) {
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	out, err := s.runWarden(ctx, args...)
	s.renderSystemAction(w, out, err)
}

func (s *server) renderSystemAction(w http.ResponseWriter, out string, err error) {
	data := map[string]any{"Sys": s.gatherSystemView(), "Output": strings.TrimSpace(out)}
	if err != nil {
		data["Err"] = "Falló: " + out
	}
	render(w, "system_fragment.html", data)
}

func (s *server) handleReset(w http.ResponseWriter, r *http.Request) {
	if r.FormValue("confirm") != "BORRAR" {
		s.renderSystemErr(w, "Confirmación incorrecta.")
		return
	}
	if !s.resetProc.start() {
		render(w, "reset_log.html", map[string]any{"Running": true})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	go func() {
		defer cancel()
		runInBackground(ctx, &s.resetProc, "sudo", s.wardenBin, "reset", "--yes")
	}()
	render(w, "reset_log.html", map[string]any{"Running": true})
}

func (s *server) handleSetTimezone(w http.ResponseWriter, r *http.Request) {
	tz := strings.TrimSpace(r.FormValue("tz"))
	loc, err := time.LoadLocation(tz)
	if err != nil || tz == "" {
		s.renderSystemErr(w, "Zona horaria inválida: "+tz)
		return
	}
	if out, err := exec.Command("sudo", "timedatectl", "set-timezone", tz).CombinedOutput(); err != nil {
		s.renderSystemErr(w, "Error al cambiar zona: "+strings.TrimSpace(string(out)))
		return
	}
	time.Local = loc
	s.renderSystemOK(w, "Zona horaria cambiada a "+tz)
}
