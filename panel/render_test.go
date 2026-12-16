package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestNASPageRendersCleanly verifica que la página NAS renderiza sin que
// queden referencias rotas (el bug real que encontramos: $store de Alpine
// no existe fuera de directivas Alpine, así que el viejo diseño "candado
// por acción" via hx-on rompía en silencio). El diseño actual usa una
// sesión de admin por cookie en vez de pedir la clave en cada botón.
func TestNASPageRendersCleanly(t *testing.T) {
	var buf bytes.Buffer
	data := map[string]any{"Page": "nas", "Users": []string{"warden", "maria"}, "AdminUnlocked": false}
	if err := tmpl.ExecuteTemplate(&buf, "nas.html", data); err != nil {
		t.Fatalf("render falló: %v", err)
	}
	html := buf.String()
	if strings.Contains(html, "$store") {
		t.Error("$store no debería aparecer — el candado ahora es una sesión por cookie, no un modal de Alpine")
	}
	if !strings.Contains(html, `id="admin-modal"`) {
		t.Error("no encontré el modal de admin en la nav")
	}
}

// TestAdminSessionLifecycle prueba el ciclo completo: bloqueado por defecto,
// clave incorrecta rechazada, clave correcta desbloquea, y sin la cookie
// (= cerrar el navegador) vuelve a pedirla — el comportamiento que Al pidió.
func TestAdminSessionLifecycle(t *testing.T) {
	s := &server{passwordHash: sha256Hex("abc123"), adminSess: newAdminSessions()}

	req := httptest.NewRequest("GET", "/", nil)
	if s.isAdmin(req) {
		t.Fatal("no debería estar admin sin cookie")
	}

	rec := httptest.NewRecorder()
	unlockReq := httptest.NewRequest("POST", "/admin/unlock", strings.NewReader("pass=mal"))
	unlockReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	s.handleAdminUnlock(rec, unlockReq)
	if strings.Contains(rec.Body.String(), "unlocked") {
		t.Fatal("una clave incorrecta no debería desbloquear nada")
	}

	rec2 := httptest.NewRecorder()
	unlockReq2 := httptest.NewRequest("POST", "/admin/unlock", strings.NewReader("pass=abc123"))
	unlockReq2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	s.handleAdminUnlock(rec2, unlockReq2)
	cookies := rec2.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("clave correcta debería haber puesto una cookie de sesión")
	}
	cookie := cookies[0]
	if cookie.Expires.IsZero() == false || cookie.MaxAge != 0 {
		t.Errorf("la cookie debe ser de SESIÓN (sin Expires/MaxAge) para que se borre al cerrar el navegador, tiene Expires=%v MaxAge=%d", cookie.Expires, cookie.MaxAge)
	}

	reqWithCookie := httptest.NewRequest("GET", "/", nil)
	reqWithCookie.AddCookie(cookie)
	if !s.isAdmin(reqWithCookie) {
		t.Fatal("con la cookie de la sesión desbloqueada, isAdmin debería ser true")
	}

	reqNoCookie := httptest.NewRequest("GET", "/", nil)
	if s.isAdmin(reqNoCookie) {
		t.Fatal("sin la cookie (otra sesión/navegador cerrado) debería volver a pedir la clave")
	}
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// TestNewDeployDonePageHasRunnerForm: al guardar una app de CI/CD el panel muestra los próximos
// pasos, y ahí vive el formulario para registrar el runner (no hay otro lugar donde hacerlo).
func TestNewDeployDonePageHasRunnerForm(t *testing.T) {
	var buf bytes.Buffer
	data := map[string]any{
		"Page": "catalog", "AdminUnlocked": true, "Name": "Mi App", "Install": "https://github.com/u/mi-app",
		"Tag": "mi-app", "Container": "mi-app", "Port": "8085", "Published": true,
	}
	if err := tmpl.ExecuteTemplate(&buf, "new_deploy_done.html", data); err != nil {
		t.Fatalf("render falló: %v", err)
	}
	html := buf.String()
	if !strings.Contains(html, `hx-post="/runner/register"`) {
		t.Error("falta el formulario para registrar el runner")
	}
	if !strings.Contains(html, "https://github.com/u/mi-app") {
		t.Error("el repo debería viajar en el formulario del runner")
	}
}

// TestNewDeployDoneHidesRunnerFormWhenRegistered: si el repo ya tiene runner, la pantalla lo dice y
// no ofrece registrar otro.
func TestNewDeployDoneHidesRunnerFormWhenRegistered(t *testing.T) {
	base := func() map[string]any {
		return map[string]any{
			"Page": "catalog", "AdminUnlocked": true, "Name": "Mi App", "Install": "https://github.com/u/mi-app",
			"Tag": "mi-app", "Container": "mi-app", "Port": "8085",
		}
	}
	render1 := func(data map[string]any) string {
		var buf bytes.Buffer
		if err := tmpl.ExecuteTemplate(&buf, "new_deploy_done.html", data); err != nil {
			t.Fatalf("render falló: %v", err)
		}
		return buf.String()
	}
	with := base()
	with["RunnerFound"], with["RunnerService"] = true, "actions.runner.u-mi-app.srv-runner.service"
	html := render1(with)
	if strings.Contains(html, `hx-post="/runner/register"`) {
		t.Error("con runner registrado no debe ofrecerse el formulario")
	}
	if !strings.Contains(html, "Ya hay un runner registrado") {
		t.Error("debe avisar que ya hay un runner")
	}
	if !strings.Contains(render1(base()), `hx-post="/runner/register"`) {
		t.Error("sin runner debe ofrecerse el formulario")
	}
}

// La tarjeta de red de Sistema: si WARDEN_LAN ya no es la red real, avisa y
// ofrece aplicar la detectada; si coincide, no ofrece nada.
func TestSystemFragmentAvisaCambioDeRed(t *testing.T) {
	render := func(sys SystemView) string {
		var buf bytes.Buffer
		if err := tmpl.ExecuteTemplate(&buf, "system_fragment.html", map[string]any{"Sys": sys}); err != nil {
			t.Fatalf("render falló: %v", err)
		}
		return buf.String()
	}
	cambio := render(SystemView{Lan: lanStatus{Configurada: "192.168.1.0/24", Detectada: "192.168.0.0/24"}})
	for _, want := range []string{"La red cambió", "192.168.1.0/24", `hx-post="/system/lan-apply"`, "Aplicar 192.168.0.0/24", `hx-post="/system/watch-install"`} {
		if !strings.Contains(cambio, want) {
			t.Errorf("con la red cambiada falta %q", want)
		}
	}
	igual := render(SystemView{Lan: lanStatus{Configurada: "192.168.0.0/24", Detectada: "192.168.0.0/24", Coincide: true}, WatchActivo: true})
	if strings.Contains(igual, "/system/lan-apply") || strings.Contains(igual, "/system/watch-install") {
		t.Error("con la red correcta y los avisos activos no debe ofrecer botones")
	}
}

// Backups muestra la fecha del último restic check exitoso.
func TestBackupsMuestraUltimaVerificacion(t *testing.T) {
	for _, c := range []struct{ ok, want string }{{"2026-12-08 04:01:12", "2026-12-08 04:01:12"}, {"", "todavía ninguna"}} {
		var buf bytes.Buffer
		data := map[string]any{"B": BackupsView{TimerInstalled: true, TimerActive: true, VerifyOK: c.ok}}
		if err := tmpl.ExecuteTemplate(&buf, "backups_fragment.html", data); err != nil {
			t.Fatalf("render falló: %v", err)
		}
		if !strings.Contains(buf.String(), c.want) {
			t.Errorf("con VerifyOK=%q falta %q", c.ok, c.want)
		}
	}
}

// La tarjeta de horario siempre muestra el aviso del BIOS, y el botón
// Desactivar solo cuando está activo.
func TestSystemFragmentHorario(t *testing.T) {
	render := func(h horarioStatus) string {
		var buf bytes.Buffer
		if err := tmpl.ExecuteTemplate(&buf, "system_fragment.html", map[string]any{"Sys": SystemView{Horario: h}}); err != nil {
			t.Fatalf("render falló: %v", err)
		}
		return buf.String()
	}
	apagado := render(horarioStatus{})
	for _, want := range []string{"Deep Sleep Control = Disabled", "Auto On Time = Disabled", `hx-post="/system/horario" hx-include="#horario-horas"`, "Desactivado"} {
		if !strings.Contains(apagado, want) {
			t.Errorf("desactivado: falta %q", want)
		}
	}
	if strings.Contains(apagado, "/system/horario-off") {
		t.Error("desactivado no debe ofrecer Desactivar")
	}
	activo := render(horarioStatus{Activo: true, Apagar: "23:30", Prender: "07:00"})
	for _, want := range []string{"/system/horario-off", "<strong>23:30</strong>", `value="07:00"`} {
		if !strings.Contains(activo, want) {
			t.Errorf("activo: falta %q", want)
		}
	}
}

// Catálogo: el botón Actualizar solo sale con versión nueva.
func TestListaBotonActualizar(t *testing.T) {
	type row struct {
		*Component
		Running      bool
		Update       string
		Fallo        bool
		Actualizando bool
	}
	renderF := func(admin bool, update string, fallo bool) string {
		var buf bytes.Buffer
		data := map[string]any{"Page": "catalog", "AdminUnlocked": admin, "Revisado": "2026-12-08 07:30",
			"Installed": []row{{&Component{Tag: "immich", Name: "Immich"}, true, update, fallo, false}}}
		if err := tmpl.ExecuteTemplate(&buf, "list.html", data); err != nil {
			t.Fatalf("render falló: %v", err)
		}
		return buf.String()
	}
	render := func(admin bool, update string) string { return renderF(admin, update, false) }
	nueva := render(true, "nueva")
	for _, want := range []string{"versión nueva", `hx-post="/app/immich/update"`, "2026-12-08 07:30", `hx-post="/updates/check"`} {
		if !strings.Contains(nueva, want) {
			t.Errorf("con versión nueva falta %q", want)
		}
	}
	// Sin modo admin el botón sigue activo: al tocarlo el servidor responde 403
	// y el aviso sale junto al botón. Un botón apagado no decía nada en el celular.
	sinAdmin := render(false, "nueva")
	if !strings.Contains(sinAdmin, `hx-post="/app/immich/update"`) || strings.Contains(sinAdmin, "disabled title") {
		t.Error("sin modo admin el botón Actualizar debe seguir activo")
	}
	if !strings.Contains(sinAdmin, `onclick="document.getElementById('admin-modal').showModal()">Publicar`) {
		t.Error("sin modo admin Publicar debe pedir la clave")
	}
	aldia := render(true, "aldia")
	if strings.Contains(aldia, "/app/immich/update") || !strings.Contains(aldia, "Al día") {
		t.Error("al día no debe ofrecer Actualizar")
	}
	if strings.Contains(render(true, ""), "/app/immich/update") {
		t.Error("sin revisar no debe ofrecer Actualizar")
	}
	// Docker Hub limitó: conserva el botón y avisa que no se pudo revisar.
	if f := renderF(true, "nueva", true); !strings.Contains(f, "/app/immich/update") || !strings.Contains(f, "no se pudo revisar ahora") {
		t.Error("con la revisión fallida debe conservar Actualizar y avisar")
	}
	if !strings.Contains(renderF(true, "", true), "no se pudo revisar") {
		t.Error("sin datos y con fallo debe decir que no se pudo revisar")
	}
}

func TestUpdatesEstado(t *testing.T) {
	var u updatesState
	if err := json.Unmarshal([]byte(`{"apps":{"immich":"nueva","ntfy":"aldia","viejo":true},"sin_revisar":["adguard"]}`), &u); err != nil {
		t.Fatal(err)
	}
	if u.estado("immich") != "nueva" || u.estado("ntfy") != "aldia" || u.estado("viejo") != "nueva" || u.estado("otra") != "" {
		t.Errorf("estado mal: %q %q %q %q", u.estado("immich"), u.estado("ntfy"), u.estado("viejo"), u.estado("otra"))
	}
	if !u.fallo("adguard") || u.fallo("immich") {
		t.Error("sin_revisar mal leído")
	}
}
