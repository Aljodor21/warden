package main

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

// systemctl da la hora del timer en microsegundos o como texto en UTC, con el
// día en inglés o en el idioma del sistema; el panel la muestra en hora local.
func TestParseTimerTime(t *testing.T) {
	viejo := time.Local
	time.Local = time.FixedZone("COT", -5*3600)
	t.Cleanup(func() { time.Local = viejo })
	casos := map[string]string{
		"":                              "",
		"n/a":                           "",
		"1781841600000000":              "18 Jun, 23:00",
		"0":                             "0",
		"1":                             "31 Dec, 19:00",
		"Thu 2026-06-26 04:00:00 UTC":   "25 Jun, 23:00",
		"Thu 2026-06-26 04:00:00 +0000": "25 Jun, 23:00",
		"jue 2026-06-26 04:00:00 UTC":   "25 Jun, 23:00",
		"jue 2026-06-26 04:00:00 -0500": "26 Jun, 04:00",
		"jue 2026-06-26 04:00:00":       "25 Jun, 23:00",
		" jue  2026-06-26 04:00:00 UTC": "25 Jun, 23:00",
		"algo raro":                     "algo raro",
		"jue 2026-06-26":                "jue 2026-06-26",
		"jue 26/06/2026 04:00:00 UTC":   "jue 26/06/2026 04:00:00 UTC",
	}
	for raw, want := range casos {
		if got := parseTimerTime(raw); got != want {
			t.Errorf("parseTimerTime(%q) = %q, esperaba %q", raw, got, want)
		}
	}
}

func certConToken(json string) string {
	b := base64.StdEncoding.EncodeToString([]byte(json))
	return "basura antes\n-----BEGIN ARGO TUNNEL TOKEN-----\n" + b[:10] + "\n" + b[10:] + "\n-----END ARGO TUNNEL TOKEN-----\n"
}

// El cert.pem de cloudflared trae el zoneID del dominio elegido en el login,
// en base64 y con saltos de línea. Cualquier cosa rara: sin zona.
func TestZoneIDFromCert(t *testing.T) {
	casos := map[string]string{
		certConToken(`{"zoneID":"abc123","accountID":"x"}`):                       "abc123",
		certConToken(`{"zone_id":"def456"}`):                                      "def456",
		certConToken(`{"zoneID":7,"zone_id":"ghi789"}`):                           "ghi789",
		certConToken(`{"ZONEID":"mayus"}`):                                        "",
		certConToken(`{"accountID":"x"}`):                                         "",
		certConToken(`no es json`):                                                "",
		"-----BEGIN ARGO TUNNEL TOKEN-----\n%%%\n-----END ARGO TUNNEL TOKEN-----": "",
		"-----END ARGO TUNNEL TOKEN----- -----BEGIN ARGO TUNNEL TOKEN-----":       "",
		"": "",
		strings.TrimPrefix(certConToken(`{"zoneID":"alinicio"}`), "basura antes\n"): "alinicio",
	}
	for pem, want := range casos {
		if got := zoneIDFromCert(pem); got != want {
			t.Errorf("zoneIDFromCert(%.60q) = %q, esperaba %q", pem, got, want)
		}
	}
}
