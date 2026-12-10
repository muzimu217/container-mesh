// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package relay

// Guards for the two-layer install's binary side (TWO-LAYER-INSTALL §①).
//
// Four things are pinned here:
//
//  1. PM-1 — the core binary embeds NO frontend assets. The interface is an
//     optional display layer; a third-party interface depends only on the
//     versioned /api/mesh contract, never on bytes inside the binary.
//  2. The honest 404 — with --panel but without a Web layer, /panel answers
//     404 + JSON (error=web_ui_not_installed) and says how to fix it, never
//     a 308, never a 500, never a host path (PM-R2).
//  3. The dynamic Web root — installing the Web layer after the anchor has
//     started takes effect on the next request, without a restart.
//  4. The Web root is a security boundary — path traversal and symlink
//     escapes out of the root are refused at the OS layer (os.Root).

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// TestCoreBinaryEmbedsNoFrontendAssets is the PM-1 guard: the product
// binary ships no frontend at all.
//
// ★ THE MUTATION THAT MAKES THIS RED.
//
// Re-add the embed — `//go:embed all:cockpit-dist` in internal/relay/
// assets.go (or `//go:embed panel.html` in panel.go) and rebuild — and the
// compiled binary carries the panel's page titles byte for byte again: the
// title scan below goes red ("the product binary contains the frontend
// string ..."), and the source scan goes red with it ("internal/relay
// carries a //go:embed directive").
//
// The scan runs on the BUILT ./cmd/cm — the thing an external tester runs
// `strings` on — not on the sources, so a string the Go side prints is just
// as much a violation as an embedded artifact.
func TestCoreBinaryEmbedsNoFrontendAssets(t *testing.T) {
	bin := buildProductBinary(t)

	// The two pages' titles: the cockpit's built index.html and the
	// lightweight panel page. With the embed in place both are inside the
	// binary verbatim; with PM-1 neither is anywhere in it.
	for _, needle := range []string{
		"<title>cmesh — 容器与设备私有组网客户端</title>",
		"<title>cmesh · 网络驾驶舱</title>",
		"容器与设备私有组网客户端",
		"网络驾驶舱",
	} {
		if n := bytes.Count(bin, []byte(needle)); n > 0 {
			t.Errorf("the product binary contains the frontend string %q (%d hit(s)): "+
				"the interface is an optional display layer, the core binary must not embed it "+
				"(PM-1, docs/PLAN.md §10)", needle, n)
		}
	}

	// And the source-side half of PM-1: internal/relay carries ZERO
	// //go:embed directives. An embed that only moved to another file in
	// the package is the same violation one commit later.
	directive := regexp.MustCompile(`(?m)^//go:embed\s`)
	root := filepath.Join(repoRoot(t), "internal", "relay")
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if directive.Match(data) {
			t.Errorf("%s carries a //go:embed directive: internal/relay must embed nothing (PM-1)", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// noFollowClient refuses to follow redirects, so a test sees the response
// the server actually wrote — a 308 stays a 308 instead of arriving as the
// 200 behind it.
func noFollowClient() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
}

// webUINotInstalledDoc is the shape of the honest 404 body.
type webUINotInstalledDoc struct {
	Error string `json:"error"`
	Hint  string `json:"hint"`
	API   string `json:"api"`
}

// assertWebUINotInstalled checks one response against the honest-404
// contract: 404 (never 308, never 500), no-store, JSON naming
// web_ui_not_installed, a hint naming the REAL --web-root install path
// (never the phantom --with-web flag that does not exist), the api
// pointer, and no host path anywhere in the body.
func assertWebUINotInstalled(t *testing.T, resp *http.Response, forbiddenPaths ...string) {
	t.Helper()
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET returned %d, want 404 — the no-Web-layer answer is a plain 404, "+
			"never a 308 redirect and never a 500", resp.StatusCode)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store — a cached not-installed answer would "+
			"outlive the actual install", cc)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Errorf("Content-Type = %q, want JSON — the hint must be machine-readable", ct)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var doc webUINotInstalledDoc
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("the 404 body is not JSON: %v\nbody: %.200s", err, body)
	}
	if doc.Error != "web_ui_not_installed" {
		t.Errorf("error = %q, want web_ui_not_installed", doc.Error)
	}
	if !strings.Contains(doc.Hint, "Web 界面未安装") || !strings.Contains(doc.Hint, "--web-root") || strings.Contains(doc.Hint, "--with-web") {
		t.Errorf("hint = %q, want the --web-root install hint (「Web 界面未安装…--web-root…」) — "+
			"a --with-web reference is the retired phantom flag that never existed", doc.Hint)
	}
	if doc.API != "/api/mesh" {
		t.Errorf("api = %q, want /api/mesh — the 404 must point at the interface that IS there", doc.API)
	}
	// The body must not leak host paths (R-2.4: the response describes the
	// product, not the machine it runs on).
	for _, p := range forbiddenPaths {
		if strings.Contains(string(body), p) {
			t.Errorf("the 404 body leaks the host path %q: %s", p, body)
		}
	}
}

// TestPanelWithoutWebRootReturnsHonest404JSON: --panel without a Web layer
// is an honest 404, everywhere under /panel.
//
// ★ THE MUTATIONS THAT MAKE THIS RED.
//
//   - Redirect instead: in internal/relay/assets.go, move the /panel → 308
//     branch in handleCockpit ABOVE the not-installed check — /panel then
//     answers 308 and this test goes red ("GET returned 308, want 404").
//   - A 500 instead: change writeWebUINotInstalled's status to
//     http.StatusInternalServerError — red ("GET returned 500, want 404").
//   - Drop the hint: remove the 「Web 界面未安装，使用 --with-web 安装」
//     sentence from the body — red ("hint = ... want the --with-web install
//     hint").
//   - Leak the path: append the Web root path to the body — red ("the 404
//     body leaks the host path").
//
// The second server below is the case where a path COULD leak: its Web root
// is configured (a late install is coming) but not on disk yet. The answer
// must be identical to the unconfigured one — minus, in both cases, any
// trace of where the Web layer would live.
func TestPanelWithoutWebRootReturnsHonest404JSON(t *testing.T) {
	members := identity.NewMemberList("acct")

	srv := New(Config{PanelToken: "tok"})
	srv.EnableDiscovery(members)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	defer srv.StopDiscovery()

	lateRoot := filepath.Join(t.TempDir(), "web")
	srv2 := New(Config{PanelToken: "tok"})
	srv2.SetWebRoot(lateRoot)
	srv2.EnableDiscovery(members)
	ts2 := httptest.NewServer(srv2.Handler())
	defer ts2.Close()
	defer srv2.StopDiscovery()

	client := noFollowClient()
	for _, tc := range []struct {
		ts  *httptest.Server
		job string
	}{
		{ts, "unconfigured"},
		{ts2, "configured-but-not-installed"},
	} {
		for _, p := range []string{"/panel", "/panel/", "/panel-lite", "/panel/assets/index-x.js", "/panel/some/route"} {
			t.Run(tc.job+" "+p, func(t *testing.T) {
				resp, err := client.Get(tc.ts.URL + p)
				if err != nil {
					t.Fatal(err)
				}
				assertWebUINotInstalled(t, resp, lateRoot, os.TempDir())
			})
		}
	}

	// /api/mesh is COMPLETELY unaffected: 401 without the token, 200 with
	// it — the data surface works on a node that has no Web layer at all.
	for _, tc := range []struct {
		ts  *httptest.Server
		job string
	}{
		{ts, "unconfigured"},
		{ts2, "configured-but-not-installed"},
	} {
		resp, err := http.Get(tc.ts.URL + "/api/mesh")
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("unauthenticated /api/mesh (%s) returned %d, want 401", tc.job, resp.StatusCode)
		}
		if !strings.Contains(string(body), "X-Panel-Token") {
			t.Errorf("the 401 challenge does not name the header scheme: %.200s", body)
		}
		req, _ := http.NewRequest(http.MethodGet, tc.ts.URL+"/api/mesh", nil)
		req.Header.Set("X-Panel-Token", "tok")
		resp, err = http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ = io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("authenticated /api/mesh (%s) returned %d, want 200 — the Web layer's absence "+
				"must not touch the data surface", tc.job, resp.StatusCode)
		}
		if !strings.Contains(string(body), `"summary"`) {
			t.Errorf("authenticated /api/mesh (%s) does not look like the roster: %.200s", tc.job, body)
		}
	}
}

// TestCockpitDynamicWebRootFollowsLateInstall: installing the Web layer
// while the anchor runs takes effect on the NEXT request, without a
// restart.
//
// ★ THE MUTATION THAT MAKES THIS RED.
//
// Cache the failure: in internal/relay/assets.go, make openWebRoot (or
// SetWebRoot) resolve the Web layer ONCE and remember the miss — a sticky
// "not installed" verdict, an *os.Root opened at startup, or the FS handle
// cached in SetWebRoot — so a directory that appears later is never
// re-checked. The late-install step below then still reads 404 ("GET
// /panel/ after install returned 404, want 200") and the test goes red.
func TestCockpitDynamicWebRootFollowsLateInstall(t *testing.T) {
	root := filepath.Join(t.TempDir(), "web")
	members := identity.NewMemberList("acct")
	srv := New(Config{PanelToken: "tok"})
	srv.SetWebRoot(root)
	srv.EnableDiscovery(members)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	defer srv.StopDiscovery()

	client := noFollowClient()
	for _, p := range []string{"/panel", "/panel/"} {
		resp, err := client.Get(ts.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		assertWebUINotInstalled(t, resp, root)
	}

	// THE LATE INSTALL: the Web layer lands on disk while the anchor runs —
	// the --web-only flow, or the managed layout flipping `current/web`
	// (a symlink the root path may BE) to a version that now has one.
	if err := os.MkdirAll(filepath.Join(root, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "index.html"),
		[]byte("<!doctype html><html><body><div id=\"root\">LATE-INSTALL-INDEX</div></body></html>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "assets", "app.js"),
		[]byte("console.log('LATE-INSTALL-JS');\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// /panel/ — 200 on the very next request, no restart.
	resp, err := http.Get(ts.URL + "/panel/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /panel/ after install returned %d, want 200 — the Web root must be "+
			"re-opened per request, not cached at startup", resp.StatusCode)
	}
	if !strings.Contains(string(body), "LATE-INSTALL-INDEX") {
		t.Errorf("the served page is not the late-installed index.html: %.200s", body)
	}
	// The banner's URL — /panel, no slash — redirects into the mounted app.
	resp, err = http.Get(ts.URL + "/panel")
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "LATE-INSTALL-INDEX") {
		t.Errorf("GET /panel after install = %d, want 200 via the 308; body %.120s", resp.StatusCode, body)
	}
	// And an asset through the mount.
	resp, err = http.Get(ts.URL + "/panel/assets/app.js")
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "LATE-INSTALL-JS") {
		t.Errorf("GET /panel/assets/app.js after install = %d, want 200; body %.120s", resp.StatusCode, body)
	}

	// MISSING ASSET: a .js that is not there is a plain 404 — never the
	// index.html fallback, which would answer a script URL with HTML.
	resp, err = client.Get(ts.URL + "/panel/assets/nope-missing.js")
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET a missing asset = %d, want 404 (an asset is never replaced by index.html)", resp.StatusCode)
	}
	if strings.Contains(string(body), "LATE-INSTALL-INDEX") {
		t.Errorf("a missing asset was answered with index.html: %q — the SPA fallback must not swallow assets", body)
	}
	// UNKNOWN SUBPATH without an extension is the single-page app's own
	// route: it falls back to index.html.
	resp, err = client.Get(ts.URL + "/panel/some/unknown/route")
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "LATE-INSTALL-INDEX") {
		t.Errorf("GET an unknown extension-less route = %d, want 200 with index.html (SPA fallback); body %.120s",
			resp.StatusCode, body)
	}
}

// TestCockpitRefusesPathTraversalAndSymlinkEscape: the Web root is a
// boundary. `..` chains, percent-encoded traversal and symlinks pointing
// out of the tree are all refused, and nothing outside the root is ever
// served.
//
// ★ THE MUTATION THAT MAKES THIS RED.
//
// Fall back to a bare join: in internal/relay/assets.go, replace the
// os.Root open in readWebUIFile with
//
//	data, err := os.ReadFile(filepath.Join(s.currentWebRoot(), name))
//
// — the symlink cases then serve OUTSIDE-SECRET and the test goes red
// ("the body carries bytes from outside the Web root").
func TestCockpitRefusesPathTraversalAndSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outsideFile := filepath.Join(t.TempDir(), "secret.txt")
	const secret = "OUTSIDE-SECRET-7f3a"
	if err := os.WriteFile(outsideFile, []byte(secret), 0o644); err != nil {
		t.Fatal(err)
	}
	outsideDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(outsideDir, "inner.txt"), []byte(secret), 0o644); err != nil {
		t.Fatal(err)
	}

	files := map[string]string{
		"index.html":    "<!doctype html><html><body><div id=\"root\">INDEX-INSIDE</div></body></html>",
		"assets/app.js": "console.log('APP-JS');",
	}
	for name, body := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Three escape attempts on disk: a symlinked file at the top, a
	// symlinked file under assets/, and a symlinked directory hop.
	for _, link := range [][2]string{
		{"escape.txt", outsideFile},
		{"assets/escape.js", outsideFile},
		{"linked-dir", outsideDir},
	} {
		if err := os.Symlink(link[1], filepath.Join(root, link[0])); err != nil {
			t.Fatal(err)
		}
	}

	members := identity.NewMemberList("acct")
	srv := New(Config{PanelToken: "tok"})
	srv.SetWebRoot(root)
	srv.EnableDiscovery(members)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	defer srv.StopDiscovery()

	// Positive control: the SAME root serves its own assets fine — the
	// refusals below are the boundary working, not everything 404ing.
	resp, err := http.Get(ts.URL + "/panel/assets/app.js")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "APP-JS") {
		t.Fatalf("positive control failed: GET /panel/assets/app.js = %d (%.120s), want 200 with the asset",
			resp.StatusCode, body)
	}

	t.Run("raw traversal into the handler", func(t *testing.T) {
		// Straight into the handler, bypassing ServeMux's automatic path
		// cleaning — the handler's own fs.ValidPath / os.Root defenses must
		// hold on their own.
		for _, target := range []string{"/panel/../../secret.txt", "/panel/assets/../../../secret.txt"} {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, target, nil)
			srv.handleCockpit(rec, req)
			if rec.Code == http.StatusOK || strings.Contains(rec.Body.String(), secret) {
				t.Errorf("GET %s = %d (%.120s): the Web root was escaped", target, rec.Code, rec.Body.String())
			}
		}
	})

	t.Run("encoded traversal through the mux", func(t *testing.T) {
		client := noFollowClient()
		for _, target := range []string{
			"/panel/%2e%2e/%2e%2e/secret.txt",
			"/panel/assets/%2e%2e/%2e%2e/%2e%2e/secret.txt",
		} {
			resp, err := client.Get(ts.URL + target)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK || strings.Contains(string(body), secret) {
				t.Errorf("GET %s = %d (%.120s): the encoded traversal was served", target, resp.StatusCode, body)
			}
		}
	})

	t.Run("symlink escape", func(t *testing.T) {
		for _, p := range []string{"/panel/escape.txt", "/panel/assets/escape.js", "/panel/linked-dir/inner.txt"} {
			resp, err := http.Get(ts.URL + p)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK || strings.Contains(string(body), secret) {
				t.Errorf("GET %s = %d (%.120s): bytes from outside the Web root were served", p, resp.StatusCode, body)
			}
		}
	})
}

// fixtureWebRoot builds a minimal Web layer on disk for the SERVING-layer
// tests. These fixtures deliberately do not depend on a Node build: the
// artifact audits (the D3/D4 guards) read web/dist and skip loudly when it
// is not built, but "can the anchor serve a Web root at all" must stay
// testable everywhere, CI included (TWO-LAYER-INSTALL §⑤.2, R3).
func fixtureWebRoot(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// fixtureWebLayer is the minimal shape of a built web layer: an index that
// references its own local asset, the asset, and the lightweight panel
// page. The serving tests below read exactly these.
func fixtureWebLayer() map[string]string {
	return map[string]string{
		"index.html": "<!doctype html>\n<html lang=\"zh-CN\">\n<head>\n<meta charset=\"utf-8\">\n" +
			"<title>cmesh — 容器与设备私有组网客户端</title>\n</head>\n<body>\n<div id=\"root\"></div>\n" +
			"<script type=\"module\" src=\"./assets/index-fixture.js\"></script>\n</body>\n</html>\n",
		"assets/index-fixture.js": "fetch('/api/mesh',{headers:{'X-Panel-Token':localStorage.getItem('cmesh-panel-token')||''}});\n",
		"panel-lite.html": "<!doctype html>\n<html lang=\"zh-CN\">\n<head>\n<meta charset=\"utf-8\">\n" +
			"<title>cmesh · 网络驾驶舱</title>\n</head>\n<body>\n<div id=\"panel-root\"></div>\n</body>\n</html>\n",
	}
}
