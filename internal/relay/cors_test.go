// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package relay

// The panel's room switcher (钥匙串): one panel page holds keys for several
// rooms and reads each room's anchor cross-origin. The CORS surface exists
// exactly for that and nowhere else:
//
//   - /api/* answers the headers and the OPTIONS preflight (a preflight
//     carries no credentials by definition, so it must be answered before
//     the token gate);
//   - everything else — the WS path, /mesh/* registration, /dashboard,
//     /status — never answers cross-origin;
//   - CORS changes who may READ an answer in a browser; the data itself
//     stays token-gated, so a fixed "*" grants nothing a stolen token
//     could not fetch directly. A refused key (401) must still carry the
//     header, or the browser could not read the refusal to show it.

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestPanelCSPDropsScriptInline(t *testing.T) {
	ts, _, _, _ := panelStack(t, "test-token")
	res, err := ts.Client().Get(ts.URL + "/panel/")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET /panel/: got %d want 200", res.StatusCode)
	}
	csp := res.Header.Get("Content-Security-Policy")
	if csp == "" {
		t.Fatal("GET /panel/: Content-Security-Policy missing")
	}
	// script-src 'unsafe-inline' zeroes the CSP's second line of defense: the
	// built app ships no inline scripts (verified at build time), so any
	// future injection regression would be instantly executable and able to
	// read every key in the keyring's localStorage. Styles need
	// 'unsafe-inline' and keep it; scripts do not.
	var scriptSrc string
	for _, dir := range strings.Split(csp, ";") {
		if strings.HasPrefix(strings.TrimSpace(dir), "script-src") {
			scriptSrc = dir
		}
	}
	if scriptSrc == "" {
		t.Fatalf("CSP has no script-src directive, got: %s", csp)
	}
	if strings.Contains(scriptSrc, "unsafe-inline") {
		t.Errorf("script-src must not allow 'unsafe-inline', got: %s", scriptSrc)
	}
}

func TestPanelAPIAnswersCORSTheKeyringNeeds(t *testing.T) {
	ts, _, _, _ := panelStack(t, "test-token")
	client := &http.Client{Timeout: 5 * time.Second}

	// The preflight for the panel's own request shape: a custom
	// X-Panel-Token header on a GET. Answered without any token, 204.
	req, err := http.NewRequest(http.MethodOptions, ts.URL+"/api/mesh", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("OPTIONS /api/mesh: got %d want 204 (body %q)", res.StatusCode, body)
	}
	if res.Header.Get("Access-Control-Allow-Origin") == "" {
		t.Error("OPTIONS /api/mesh: Access-Control-Allow-Origin missing")
	}
	if !strings.Contains(res.Header.Get("Access-Control-Allow-Headers"), "X-Panel-Token") {
		t.Errorf("OPTIONS /api/mesh: Access-Control-Allow-Headers = %q, must name X-Panel-Token", res.Header.Get("Access-Control-Allow-Headers"))
	}

	// A real, entitled read carries the header so the cross-origin panel
	// can read the roster it holds the key for.
	req, err = http.NewRequest(http.MethodGet, ts.URL+"/api/mesh", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Panel-Token", "test-token")
	res, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/mesh with key: got %d want 200", res.StatusCode)
	}
	if res.Header.Get("Access-Control-Allow-Origin") == "" {
		t.Error("GET /api/mesh with key: Access-Control-Allow-Origin missing")
	}

	// CORS is not an auth bypass: a wrong key is still refused — and the
	// refusal itself carries the header, or the browser could not read it
	// and the panel would show a bare network error instead of the honest
	// "钥匙未被接受".
	req, err = http.NewRequest(http.MethodGet, ts.URL+"/api/mesh", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Panel-Token", "wrong-token")
	res, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET /api/mesh with wrong key: got %d want 401", res.StatusCode)
	}
	if res.Header.Get("Access-Control-Allow-Origin") == "" {
		t.Error("GET /api/mesh with wrong key: refusal must still be CORS-readable")
	}

	// The scope guard: everything outside /api/ stays off the CORS surface.
	for _, path := range []string{"/status", "/dashboard", "/"} {
		res, err := client.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.Header.Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s: answered with Access-Control-Allow-Origin; CORS is /api/-scoped only", path)
		}
	}
}
