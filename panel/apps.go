package main

import (
	"os"
	"os/exec"
	"strings"
)

// useLocalSuffix: ¿el usuario activó el modo ".local"? (para acceder por mDNS
// desde la LAN de casa; por Tailscale se usa el nombre pelado).
func useLocalSuffix() bool { return fileExists("/etc/warden/use-local") }

// linkHost devuelve el hostname para los links del dashboard, con ".local" si
// ese modo está activo.
func linkHost() string {
	h, _ := os.Hostname()
	if useLocalSuffix() {
		return h + ".local"
	}
	return h
}

// PortMap: un puerto que un contenedor publica al host (host→contenedor).
type PortMap struct {
	Host      string
	Container string
	Proto     string
}

// containerPorts lee los puertos que un contenedor publica al host ('docker
// port'), para el selector de "a qué puerto apunta el link" en Catálogo→editar.
func containerPorts(container string) []PortMap {
	if container == "" {
		return nil
	}
	out, err := exec.Command("docker", "port", container).Output()
	if err != nil {
		return nil
	}
	var ports []PortMap
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		// formato: "53/tcp -> 0.0.0.0:54"
		parts := strings.SplitN(line, " -> ", 2)
		if len(parts) != 2 {
			continue
		}
		cp, proto := splitProto(strings.TrimSpace(parts[0]))
		hp := parts[1]
		i := strings.LastIndex(hp, ":")
		if i < 0 {
			continue
		}
		host := strings.TrimSpace(hp[i+1:])
		key := host + "->" + cp + "/" + proto
		if host == "" || cp == "" || seen[key] {
			continue // 'docker port' lista ipv4 e ipv6 por separado
		}
		seen[key] = true
		ports = append(ports, PortMap{Host: host, Container: cp, Proto: proto})
	}
	return ports
}

// AppCard es una app real (del catálogo) con su estado y su link directo —
// NO un contenedor crudo. Una app puede tener varios contenedores satélite
// (ej. docmost + docmost-postgres + docmost-redis); acá se agrupan bajo UNA
// sola tarjeta clickeable, en vez de mostrar cada contenedor suelto.
type AppCard struct {
	Tag      string
	Name     string
	Up       bool
	Link     string
	Initial  string // letra para el avatar tipográfico (sin íconos genéricos)
	Deployed bool   // true = vive en su propio repo, vía CI/CD (no la instala warden)
}

// buildAppView separa los contenedores en (a) los que pertenecen a una app
// del catálogo -> AppCards clickeables, y (b) el resto -> lista cruda para
// quien quiera el detalle técnico (sin mezclarlos).
func (s *server) buildAppView(containers []Container) (apps []AppCard, others []Container) {
	comps, _ := listComponentsMerged(s.catalogDirs())
	return appCards(comps, containers, linkHost())
}

// appCards hace una tarjeta por app instalada; sus contenedores satélite
// (docmost-postgres, immich-redis...) quedan dentro y no en la lista suelta.
func appCards(comps []*Component, containers []Container, host string) (apps []AppCard, others []Container) {
	upByName := map[string]bool{}
	existsByName := map[string]bool{}
	for _, c := range containers {
		upByName[c.Name] = c.Up
		existsByName[c.Name] = true
	}
	claimed := map[string]bool{}
	for _, c := range comps {
		container, ok := appContainer(c, existsByName, containers)
		if !ok {
			continue
		}
		apps = append(apps, AppCard{
			Tag: c.Tag, Name: c.Name, Up: upByName[container] || hasAnyRunning(containers, c.Tag+"-"),
			Link: appLink(c, host), Initial: firstLetter(c.Name), Deployed: c.IsDeployed(),
		})
		for _, cc := range containers {
			if cc.Name == container || strings.HasPrefix(cc.Name, c.Tag+"-") || strings.HasPrefix(cc.Name, container) {
				claimed[cc.Name] = true
			}
		}
	}
	for _, cc := range containers {
		if !claimed[cc.Name] {
			others = append(others, cc)
		}
	}
	return apps, others
}

// appContainer: el contenedor principal de la app, y false si no está
// instalada. COMP_CONTAINER es opcional en catálogos viejos: si falta, vale un
// contenedor con el nombre del tag o que empiece con "tag-" (el patrón de
// docker compose <tag>-<servicio>). Si está declarado pero no hay ningún
// contenedor real, la app no se muestra como instalada.
func appContainer(c *Component, existsByName map[string]bool, containers []Container) (string, bool) {
	prefixed := hasAnyPrefixed(containers, c.Tag+"-")
	if c.Container == "" {
		return c.Tag, existsByName[c.Tag] || prefixed
	}
	return c.Container, existsByName[c.Container] || prefixed
}

// appLink: con subdominio propio (túnel de Cloudflare), HTTPS directo, incluso
// para kind=files (Vaultwarden exige HTTPS). FileBrowser se sirve dentro del
// panel (pestaña Archivos) y no tiene URL propia. El resto, por su puerto.
func appLink(c *Component, host string) string {
	switch {
	case c.CFHost != "":
		return "https://" + c.CFHost
	case c.Tag == "filebrowser":
		return ""
	case c.CFPort != "":
		return "http://" + host + ":" + c.CFPort
	}
	return ""
}

func hasAnyPrefixed(containers []Container, prefix string) bool {
	for _, c := range containers {
		if strings.HasPrefix(c.Name, prefix) {
			return true
		}
	}
	return false
}

func hasAnyRunning(containers []Container, prefix string) bool {
	for _, c := range containers {
		if strings.HasPrefix(c.Name, prefix) && c.Up {
			return true
		}
	}
	return false
}

func firstLetter(s string) string {
	for _, r := range s {
		return strings.ToUpper(string(r))
	}
	return "?"
}
