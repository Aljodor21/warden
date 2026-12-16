package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Component refleja un archivo site/catalog/<tag>.component.
// Solo conocemos los campos del formato de warden — nada mágico.
type Component struct {
	Tag         string // nombre de archivo sin .component (clave real)
	Comment     string // primera línea "# ..." si existía
	Name        string
	Kind        string
	Paths       []string
	Excludes    []string
	DBType      string
	DBContainer string
	DBName      string
	DBUser      string
	Install     string
	Container   string
	Secrets     []string
	Icon        string
	CFHost      string
	CFPort      string
	CFBlock     []string // rutas que el túnel devuelve como 404 (ej. /admin)
	Note        string
}

// IsDeployed: la app vive en su propio repo y se levanta vía CI/CD (el
// runner hace el build+up) — warden solo la publica/respalda, no la
// instala. Si COMP_INSTALL apunta a un docker-compose.yml DENTRO del repo
// de warden, en cambio, es una app que warden instala y administra entera.
func (c *Component) IsDeployed() bool {
	return strings.HasPrefix(c.Install, "http://") ||
		strings.HasPrefix(c.Install, "https://") ||
		strings.HasPrefix(c.Install, "git@")
}

// Permite un comentario inline después del valor (válido en bash, ej.
// COMP_CONTAINER="excalidraw"   # contenedor principal) — sin esto, esas
// líneas no calzaban y el campo quedaba vacío en silencio.
var scalarRe = regexp.MustCompile(`^(COMP_[A-Z_]+)="(.*)"\s*(#.*)?$`)
var arrayStartRe = regexp.MustCompile(`^(COMP_[A-Z_]+)=\((.*)$`)
var quotedItemRe = regexp.MustCompile(`"((?:[^"\\]|\\.)*)"`)

// parseComponentFile lee un .component y devuelve su Component.
func parseComponentFile(path string) (*Component, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	p := newComponentParser()
	sc := bufio.NewScanner(f)
	for first := true; sc.Scan(); first = false {
		// Tolerar indentación accidental (común al pegar contenido en una
		// terminal con prompt multilínea, o al editar a mano) — sin esto,
		// CUALQUIER espacio antes de "COMP_X=..." hace que el campo entero
		// quede vacío EN SILENCIO (^ ancla el regex al borde exacto de la
		// línea). Bug real visto: un archivo con 2 espacios de indentación
		// en TODAS sus líneas hacía que el avatar de esa app saliera "?"
		// (nombre vacío) sin ningún error visible.
		line := strings.TrimLeft(sc.Text(), " \t")
		if t := strings.TrimSpace(line); first && strings.HasPrefix(t, "#") {
			p.c.Comment = strings.TrimSpace(strings.TrimPrefix(t, "#"))
			continue
		}
		p.feed(line)
	}
	return p.c, sc.Err()
}

// componentParser lee un .component línea por línea. Un array puede abrirse
// en una línea y cerrarse varias líneas después: open guarda cuál está abierto.
type componentParser struct {
	c       *Component
	scalars map[string]*string
	arrays  map[string]*[]string
	open    string
	buf     strings.Builder
}

func newComponentParser() *componentParser {
	c := &Component{}
	return &componentParser{
		c: c,
		scalars: map[string]*string{
			"COMP_TAG":          &c.Tag,
			"COMP_NAME":         &c.Name,
			"COMP_KIND":         &c.Kind,
			"COMP_DB_TYPE":      &c.DBType,
			"COMP_DB_CONTAINER": &c.DBContainer,
			"COMP_DB_NAME":      &c.DBName,
			"COMP_DB_USER":      &c.DBUser,
			"COMP_INSTALL":      &c.Install,
			"COMP_CONTAINER":    &c.Container,
			"COMP_ICON":         &c.Icon,
			"COMP_CF_HOST":      &c.CFHost,
			"COMP_CF_PORT":      &c.CFPort,
			"COMP_NOTE":         &c.Note,
		},
		arrays: map[string]*[]string{
			"COMP_PATHS":    &c.Paths,
			"COMP_EXCLUDES": &c.Excludes,
			"COMP_SECRETS":  &c.Secrets,
			"COMP_CF_BLOCK": &c.CFBlock,
		},
	}
}

func (p *componentParser) feed(line string) {
	if p.open != "" {
		p.buf.WriteString(" ")
		p.buf.WriteString(line)
		if strings.Contains(line, ")") {
			p.setArray(p.open, p.buf.String())
			p.open = ""
			p.buf.Reset()
		}
		return
	}
	if m := arrayStartRe.FindStringSubmatch(line); m != nil {
		if strings.Contains(m[2], ")") {
			p.setArray(m[1], m[2])
		} else {
			p.open = m[1]
			p.buf.WriteString(m[2])
		}
		return
	}
	if m := scalarRe.FindStringSubmatch(line); m != nil {
		if dst, ok := p.scalars[m[1]]; ok {
			*dst = unescape(m[2])
		}
	}
}

func (p *componentParser) setArray(key, text string) {
	if dst, ok := p.arrays[key]; ok {
		*dst = extractQuoted(text)
	}
}

func extractQuoted(s string) []string {
	var out []string
	for _, m := range quotedItemRe.FindAllStringSubmatch(s, -1) {
		out = append(out, unescape(m[1]))
	}
	return out
}

// Dentro de comillas dobles bash todavia interpreta \ $ ` y ", asi que hay que
// escapar los cuatro: warden hace source de los .component como root, y un
// "$(...)" sin escapar en cualquier campo se ejecutaria. Los saltos de linea se
// aplanan porque el formato es un campo por linea.
var (
	bashEscaper   = strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`, "`", "\\`", "\r", " ", "\n", " ")
	bashUnescaper = strings.NewReplacer(`\\`, `\`, `\"`, `"`, `\$`, `$`, "\\`", "`")
)

func unescape(s string) string { return bashUnescaper.Replace(s) }

func escape(s string) string { return bashEscaper.Replace(s) }

// writeComponentFile regenera el archivo .component de forma determinista.
func writeComponentFile(path string, c *Component) error {
	var b strings.Builder
	if c.Comment != "" {
		fmt.Fprintf(&b, "# %s\n", strings.NewReplacer("\r", " ", "\n", " ").Replace(c.Comment))
	}
	fmt.Fprintf(&b, "COMP_NAME=\"%s\"\n", escape(c.Name))
	fmt.Fprintf(&b, "COMP_TAG=\"%s\"\n", escape(c.Tag))
	fmt.Fprintf(&b, "COMP_KIND=\"%s\"\n", escape(c.Kind))
	writeArray(&b, "COMP_PATHS", c.Paths)
	writeArray(&b, "COMP_EXCLUDES", c.Excludes)
	fmt.Fprintf(&b, "COMP_DB_TYPE=\"%s\"\n", escape(c.DBType))
	fmt.Fprintf(&b, "COMP_DB_CONTAINER=\"%s\"\n", escape(c.DBContainer))
	fmt.Fprintf(&b, "COMP_DB_NAME=\"%s\"\n", escape(c.DBName))
	fmt.Fprintf(&b, "COMP_DB_USER=\"%s\"\n", escape(c.DBUser))
	fmt.Fprintf(&b, "COMP_INSTALL=\"%s\"\n", escape(c.Install))
	fmt.Fprintf(&b, "COMP_CONTAINER=\"%s\"\n", escape(c.Container))
	writeArray(&b, "COMP_SECRETS", c.Secrets)
	fmt.Fprintf(&b, "COMP_ICON=\"%s\"\n", escape(c.Icon))
	fmt.Fprintf(&b, "COMP_CF_HOST=\"%s\"\n", escape(c.CFHost))
	fmt.Fprintf(&b, "COMP_CF_PORT=\"%s\"\n", escape(c.CFPort))
	if len(c.CFBlock) > 0 {
		writeArray(&b, "COMP_CF_BLOCK", c.CFBlock)
	}
	fmt.Fprintf(&b, "COMP_NOTE=\"%s\"\n", escape(c.Note))
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(b.String()), 0644)
}

func writeArray(b *strings.Builder, key string, items []string) {
	if len(items) == 0 {
		fmt.Fprintf(b, "%s=()\n", key)
		return
	}
	fmt.Fprintf(b, "%s=(\n", key)
	for _, it := range items {
		fmt.Fprintf(b, "  \"%s\"\n", escape(it))
	}
	fmt.Fprintf(b, ")\n")
}

// listComponentsOne lee todos los .component de UN directorio.
func listComponentsOne(dir string) ([]*Component, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []*Component
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".component") {
			continue
		}
		c, err := parseComponentFile(dir + "/" + e.Name())
		if err != nil {
			continue
		}
		if c.Tag == "" { // el archivo no definía COMP_TAG explícito
			c.Tag = strings.TrimSuffix(e.Name(), ".component")
		}
		out = append(out, c)
	}
	return out, nil
}

// listComponentsMerged combina varias carpetas de catálogo, en el MISMO
// orden de prioridad que lib/catalog.sh: las carpetas se procesan en orden,
// y si un tag se repite, la última carpeta (normalmente site/catalog) gana
// — así el catálogo genérico del repo y el de tu sitio se ven como uno solo.
func listComponentsMerged(dirs []string) ([]*Component, error) {
	byTag := map[string]*Component{}
	var order []string
	for _, dir := range dirs {
		comps, err := listComponentsOne(dir)
		if err != nil {
			return nil, err
		}
		for _, c := range comps {
			if _, exists := byTag[c.Tag]; !exists {
				order = append(order, c.Tag)
			}
			byTag[c.Tag] = c // último gana
		}
	}
	out := make([]*Component, 0, len(order))
	for _, tag := range order {
		out = append(out, byTag[tag])
	}
	// Orden alfabético por nombre — la fusión de carpetas no tiene un orden
	// natural (depende del orden del filesystem), así que sin esto la lista
	// se ve "desordenada" para quien la mira.
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}
