package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// Fuente de la tienda: colección agregada de plantillas de Portainer — UN solo
// JSON con cientos de apps, cada una con ícono, descripción, imagen, puertos y
// volúmenes. La usamos para llenar la grilla, y al instalar generamos un
// docker-compose desde esos campos que el importador (modules/import.sh)
// adapta al formato de warden.
// Variable para que los tests usen un servidor local.
var storeTemplatesURL = "https://raw.githubusercontent.com/Lissy93/portainer-templates/main/templates.json"

type portainerTemplate struct {
	Type        int               `json:"type"`
	Title       string            `json:"title"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Logo        string            `json:"logo"`
	Categories  []string          `json:"categories"`
	Image       string            `json:"image"`
	Ports       []json.RawMessage `json:"ports"` // "8080:80/tcp" o {"80/tcp":"8080"}
	Volumes     []portainerVolume `json:"volumes"`
	Env         []portainerEnv    `json:"env"`
}

type portainerVolume struct {
	Container string `json:"container"`
}

type portainerEnv struct {
	Name    string `json:"name"`
	Default string `json:"default"`
}

// StoreApp: una app lista para la grilla.
type StoreApp struct {
	Title       string
	Description string
	Logo        string
	Category    string
	Tag         string
	Search      string // título+categoría en minúsculas, para el filtro del buscador
	Installed   bool   // ya está instalada (contenedor corriendo o en tu site/catalog)
}

// installedTags: apps que el usuario ya tiene. Cuenta lo que está en SU
// site/catalog (lo importado) + lo que está corriendo ahora en Docker. NO
// cuenta las recetas del repo (esas están disponibles, no instaladas).
func (s *server) installedTags() map[string]bool {
	set := map[string]bool{}
	if comps, err := listComponentsOne(s.siteCatalogDir); err == nil {
		for _, c := range comps {
			set[c.Tag] = true
		}
	}
	for name := range runningContainers() {
		set[name] = true
	}
	return set
}

var storeSlugRe = regexp.MustCompile(`[^a-z0-9]+`)

func storeSlug(s string) string {
	return strings.Trim(storeSlugRe.ReplaceAllString(strings.ToLower(s), "-"), "-")
}

// storeTemplatesCached baja y parsea las plantillas (solo type 1: apps de un
// contenedor). Caché de 1h para no golpear la red en cada carga.
func (s *server) storeTemplatesCached() ([]portainerTemplate, error) {
	s.storeMu.Lock()
	defer s.storeMu.Unlock()
	if s.storeTemplates != nil && time.Since(s.storeFetchedAt) < time.Hour {
		return s.storeTemplates, nil
	}
	body, err := fetchStoreTemplates()
	if err != nil {
		return nil, err
	}
	out, err := parseStoreTemplates(body)
	if err != nil {
		return nil, err
	}
	s.storeTemplates, s.storeFetchedAt = out, time.Now()
	return out, nil
}

func fetchStoreTemplates() ([]byte, error) {
	req, err := http.NewRequest("GET", storeTemplatesURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := cfHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(io.LimitReader(resp.Body, 10<<20)) // tope 10MB
}

// parseStoreTemplates: parseo tolerante, cada entrada por separado salteando
// las malformadas, así una plantilla rota no tumba toda la tienda. Solo type 1
// (apps de un contenedor) con imagen.
func parseStoreTemplates(body []byte) ([]portainerTemplate, error) {
	var wrap struct {
		Templates []json.RawMessage `json:"templates"`
	}
	if err := json.Unmarshal(body, &wrap); err != nil {
		return nil, err
	}
	var out []portainerTemplate
	for _, raw := range wrap.Templates {
		var t portainerTemplate
		if json.Unmarshal(raw, &t) == nil && t.Type == 1 && t.Image != "" {
			out = append(out, t)
		}
	}
	return out, nil
}

// storeApps arma la lista para la grilla (deduplicada por tag).
func (s *server) storeApps() ([]StoreApp, error) {
	tpls, err := s.storeTemplatesCached()
	if err != nil {
		return nil, err
	}
	installed := s.installedTags()
	seen := map[string]bool{}
	var apps []StoreApp
	for _, t := range tpls {
		tag := storeSlug(t.Name)
		if tag == "" {
			tag = storeSlug(t.Title)
		}
		if tag == "" || seen[tag] {
			continue
		}
		seen[tag] = true
		cat := ""
		if len(t.Categories) > 0 {
			cat = t.Categories[0]
		}
		apps = append(apps, StoreApp{
			Title: t.Title, Description: t.Description, Logo: t.Logo,
			Category: cat, Tag: tag,
			Search:    strings.ToLower(t.Title + " " + cat),
			Installed: installed[tag],
		})
	}
	return apps, nil
}

// storeTemplateByTag busca la plantilla cuyo slug coincide con el tag.
func (s *server) storeTemplateByTag(tag string) *portainerTemplate {
	tpls, err := s.storeTemplatesCached()
	if err != nil {
		return nil
	}
	for i := range tpls {
		if storeSlug(tpls[i].Name) == tag || storeSlug(tpls[i].Title) == tag {
			return &tpls[i]
		}
	}
	return nil
}

// composeFromTemplate genera un docker-compose mínimo desde los campos de la
// plantilla, para que el importador lo adapte (puerto libre, datos, kind).
func composeFromTemplate(t portainerTemplate, tag string) string {
	var b strings.Builder
	b.WriteString("services:\n  " + tag + ":\n    image: " + t.Image + "\n")
	vols, named := templateVolumes(t.Volumes, tag)
	writeSection(&b, "    ports:\n", templatePorts(t.Ports))
	writeSection(&b, "    volumes:\n", vols)
	writeSection(&b, "    environment:\n", templateEnv(t.Env))
	writeSection(&b, "volumes:\n", named)
	return b.String()
}

// writeSection escribe el encabezado y sus líneas, o nada si no hay líneas:
// el compose no lleva secciones vacías.
func writeSection(b *strings.Builder, header string, lines []string) {
	if len(lines) == 0 {
		return
	}
	b.WriteString(header)
	for _, l := range lines {
		b.WriteString(l)
	}
}

// templatePorts: "host:contenedor" por puerto, con /udp cuando aplica.
func templatePorts(ports []json.RawMessage) []string {
	var lines []string
	for _, raw := range ports {
		h, c, proto := parsePortRaw(raw)
		if c == "" {
			continue
		}
		m := h + ":" + c
		if proto == "udp" {
			m += "/udp"
		}
		lines = append(lines, fmt.Sprintf("      - \"%s\"\n", m))
	}
	return lines
}

// templateVolumes: un volumen con nombre <tag>-vol<i> por cada ruta del
// contenedor; devuelve las líneas del servicio y los nombres a declarar.
func templateVolumes(vols []portainerVolume, tag string) (lines, named []string) {
	for i, v := range vols {
		if v.Container == "" {
			continue
		}
		vn := fmt.Sprintf("%s-vol%d", tag, i)
		lines = append(lines, fmt.Sprintf("      - \"%s:%s\"\n", vn, v.Container))
		named = append(named, "  "+vn+":\n")
	}
	return lines, named
}

// templateEnv: solo las variables que traen valor por defecto.
func templateEnv(env []portainerEnv) []string {
	var lines []string
	for _, e := range env {
		if e.Name != "" && e.Default != "" {
			lines = append(lines, fmt.Sprintf("      %s: \"%s\"\n", e.Name, escapeYAMLValue(e.Default)))
		}
	}
	return lines
}

// parsePortRaw parsea UN puerto de Portainer (string "8080:80/tcp" o objeto
// {"80/tcp":"8080"}) y devuelve host, contenedor y protocolo.
func parsePortRaw(raw json.RawMessage) (host, container, proto string) {
	var str string
	if json.Unmarshal(raw, &str) == nil {
		return parsePortString(str)
	}
	var m map[string]string
	if json.Unmarshal(raw, &m) == nil {
		for k, v := range m {
			c, p := splitProto(k)
			if c != "" {
				if v == "" {
					v = c
				}
				return v, c, p
			}
		}
	}
	return "", "", ""
}

func parsePortString(s string) (host, container, proto string) {
	var port string
	port, proto = splitProto(strings.TrimSpace(s))
	parts := strings.Split(port, ":")
	switch len(parts) {
	case 1:
		return parts[0], parts[0], proto
	case 2:
		return parts[0], parts[1], proto
	case 3: // ip:host:container
		return parts[1], parts[2], proto
	}
	return "", "", proto
}

// splitProto separa "80/tcp" en ("80", "tcp"). Sin sufijo → tcp.
func splitProto(s string) (port, proto string) {
	if i := strings.IndexByte(s, '/'); i >= 0 {
		return s[:i], s[i+1:]
	}
	return s, "tcp"
}

func escapeYAMLValue(s string) string {
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, "\"", "\\\"")
	s = strings.ReplaceAll(s, "\n", " ")
	return s
}
