package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func (s *server) handleThemes(w http.ResponseWriter, r *http.Request) {
	render(w, "themes.html", map[string]any{"Page": "themes"})
}

// handleServerImages lista archivos de imagen en un directorio del servidor.
// wallpapersDir: la única carpeta de la que el panel lista y sirve imágenes de
// fondo. El panel corre como root: sin este límite, ?dir= y ?name= leían
// cualquier archivo del servidor.
var wallpapersDir = "/srv/warden/wallpapers"

var wallpaperExts = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".webp": true, ".gif": true}

// insideWallpapers resuelve la ruta (enlaces incluidos) y la devuelve solo si
// queda dentro de wallpapersDir: un enlace puesto ahí no puede apuntar afuera.
func insideWallpapers(p string) (string, bool) {
	base, err := filepath.EvalSymlinks(wallpapersDir)
	if err != nil {
		return "", false
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(base, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return "", false
	}
	return real, true
}

func (s *server) handleServerImages(w http.ResponseWriter, r *http.Request) {
	dir := r.URL.Query().Get("dir")
	if dir == "" {
		dir = wallpapersDir
	}
	w.Header().Set("Content-Type", "application/json")
	real, ok := insideWallpapers(filepath.Clean(dir))
	var entries []os.DirEntry
	var err error
	if ok {
		entries, err = os.ReadDir(real)
	}
	if !ok || err != nil {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{"error": "Solo se pueden ver imágenes dentro de " + wallpapersDir + "."})
		return
	}
	files := []string{}
	for _, e := range entries {
		if !e.IsDir() && wallpaperExts[strings.ToLower(filepath.Ext(e.Name()))] {
			files = append(files, e.Name())
		}
	}
	json.NewEncoder(w).Encode(map[string]any{"dir": dir, "files": files})
}

// handleServerImageFile sirve una imagen de la carpeta de fondos. No pide
// admin porque el fondo elegido se carga en todas las páginas; por eso mismo
// solo sale una imagen que esté dentro de wallpapersDir.
func (s *server) handleServerImageFile(w http.ResponseWriter, r *http.Request) {
	dir, name := r.URL.Query().Get("dir"), r.URL.Query().Get("name")
	if dir == "" || name == "" || name != filepath.Base(name) || !wallpaperExts[strings.ToLower(filepath.Ext(name))] {
		http.NotFound(w, r)
		return
	}
	real, ok := insideWallpapers(filepath.Join(filepath.Clean(dir), name))
	if fi, err := os.Stat(real); !ok || err != nil || !fi.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, real)
}
