// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package relay

// Guards for the panel's browser login gate (POST /api/login, POST
// /api/logout) and the dual-credential panelAuthorized behind it.
//
// Every token and password in this file is generated at runtime from the
// CSPRNG — no credential literal belongs in a source file, even a test.
//
// Every request goes through srv.Handler() with a recorder and no
// network, exactly like the rate-limit guards in panel_ratelimit_test.go.

import (
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// randomTestSecret returns a fresh random credential for one test run.
func randomTestSecret(t *testing.T) string {
	t.Helper()
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

// newPanelMembers builds a one-member roster for a panel stack, returning
// the list and the member's own device id (the anchor row's label).
func newPanelMembers(t *testing.T) (*identity.MemberList, identity.DeviceID) {
	t.Helper()
	acc, err := identity.GenerateAccount()
	if err != nil {
		t.Fatal(err)
	}
	members := identity.NewMemberList(acc.ID())
	dev, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	cert, err := acc.IssueCert(dev, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := members.Add(*cert); err != nil {
		t.Fatal(err)
	}
	return members, dev.ID()
}

// panelLoginStack builds a token+password panel stack. The token and the
// password are runtime-random; the caller needs both to exercise the two
// credential channels.
func panelLoginStack(t *testing.T) (*Server, string, string) {
	t.Helper()
	token := randomTestSecret(t)
	password := randomTestSecret(t)
	members, devID := newPanelMembers(t)
	srv := New(Config{PanelToken: token, PanelPassword: password, AnchorDeviceID: devID})
	srv.EnableDiscovery(members)
	t.Cleanup(srv.StopDiscovery)
	return srv, token, password
}

// panelLoginPost issues one POST with the given body from ip.
func panelLoginPost(h http.Handler, path, ip, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.RemoteAddr = ip
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// meshWithCookie issues one GET /api/mesh carrying a session cookie.
func meshWithCookie(h http.Handler, ip, cookieValue string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/mesh", nil)
	req.RemoteAddr = ip
	req.AddCookie(&http.Cookie{Name: panelSessionCookie, Value: cookieValue})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// sessionCookieOf extracts the login gate's cookie from a login response.
func sessionCookieOf(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == panelSessionCookie {
			return c
		}
	}
	t.Fatalf("the login response set no %s cookie", panelSessionCookie)
	return nil
}

// TestPanelLoginIssuesCookieAndOpensDualChannel: a correct password gets
// {"ok":true} and a session cookie with the documented attributes; the
// cookie alone reads /api/mesh; the X-Panel-Token header alone still does.
//
// ★ THE MUTATIONS THAT MAKE THIS RED:
//   - drop HttpOnly (or flip SameSite/Max-Age): the attribute checks fail;
//   - skip the session insert (or break the cookie lookup): the mesh read
//     with the cookie answers 401;
//   - revert panelAuthorized to token-only: the same read fails.
func TestPanelLoginIssuesCookieAndOpensDualChannel(t *testing.T) {
	srv, token, password := panelLoginStack(t)
	h := srv.Handler()

	rec := panelLoginPost(h, "/api/login", "203.0.113.10:1000",
		fmt.Sprintf(`{"account":"ops","password":%q}`, password))
	if rec.Code != http.StatusOK {
		t.Fatalf("a correct password got %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	var ok struct {
		OK bool `json:"ok"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ok); err != nil || !ok.OK {
		t.Fatalf("the 200 body is not {\"ok\":true}: %q", rec.Body.String())
	}
	c := sessionCookieOf(t, rec)
	if !c.HttpOnly {
		t.Fatal("the session cookie is not HttpOnly; page scripts could read the login state")
	}
	if c.SameSite != http.SameSiteLaxMode {
		t.Fatalf("the session cookie SameSite = %v, want Lax", c.SameSite)
	}
	if c.Path != "/" {
		t.Fatalf("the session cookie Path = %q, want /", c.Path)
	}
	if c.MaxAge != int(panelSessionTTL/time.Second) {
		t.Fatalf("the session cookie Max-Age = %d, want %d (7 days)", c.MaxAge, int(panelSessionTTL/time.Second))
	}
	if c.Secure {
		t.Fatal("a plaintext request must not get a Secure cookie: the browser would refuse it")
	}
	if len(c.Value) != 48 {
		t.Fatalf("the session id is %d chars, want 48 (32 random bytes hex)", len(c.Value))
	}
	if got := meshWithCookie(h, "203.0.113.10:1000", c.Value); got.Code != http.StatusOK {
		t.Fatalf("GET /api/mesh with the session cookie got %d, want 200 (body %q)", got.Code, got.Body.String())
	}
	if got := apiMeshGet(h, "203.0.113.10:1000", token); got.Code != http.StatusOK {
		t.Fatalf("GET /api/mesh with X-Panel-Token got %d: the token channel must keep working unchanged", got.Code)
	}
}

// TestPanelLoginCookieSecureOnlyOnTLS: the Secure attribute is set exactly
// when the request arrived over TLS — a plaintext deployment needs the
// cookie to be accepted at all, a TLS deployment needs it to never ride
// plaintext.
func TestPanelLoginCookieSecureOnlyOnTLS(t *testing.T) {
	srv, _, password := panelLoginStack(t)
	h := srv.Handler()

	req := httptest.NewRequest(http.MethodPost, "/api/login",
		strings.NewReader(fmt.Sprintf(`{"password":%q}`, password)))
	req.RemoteAddr = "203.0.113.10:1000"
	req.TLS = &tls.ConnectionState{}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("a correct password over TLS got %d, want 200", rec.Code)
	}
	if c := sessionCookieOf(t, rec); !c.Secure {
		t.Fatal("a login over TLS set no Secure attribute on the session cookie")
	}
}

// TestPanelLoginWrongPasswordChargesThen429: a wrong password gets the
// honest 401 (plain text, no Retry-After — nothing to retry into); once
// the failed-attempt bucket runs dry the answer flips to 429 + Retry-After
// with the frontend's exact budget string. The budget is SHARED with token
// guessing: after the password flood dries it, a wrong-token /api/mesh is
// 429 too — one IP gets one strict budget, not one per lane.
//
// ★ THE MUTATIONS THAT MAKE THIS RED:
//   - delete the failed-attempt charge in handleAPILogin: every attempt
//     answers 401 and no 429 ever arrives;
//   - charge a separate bucket for login: the wrong-token request after
//     the flood would get a fresh 401 instead of the shared 429.
func TestPanelLoginWrongPasswordChargesThen429(t *testing.T) {
	srv, token, password := panelLoginStack(t)
	h := srv.Handler()

	const ip = "203.0.113.10:1000"
	first := panelLoginPost(h, "/api/login", ip, fmt.Sprintf(`{"password":%q}`, password+"-wrong"))
	if first.Code != http.StatusUnauthorized {
		t.Fatalf("a wrong password got %d, want 401", first.Code)
	}
	if ra := first.Header().Get("Retry-After"); ra != "" {
		t.Fatalf("the 401 carries Retry-After %q: only the 429 may tell a client to retry", ra)
	}
	saw429 := false
	for i := 0; i < 15 && !saw429; i++ {
		rec := panelLoginPost(h, "/api/login", ip, fmt.Sprintf(`{"password":%q}`, password+"-wrong"))
		switch rec.Code {
		case http.StatusUnauthorized:
		case http.StatusTooManyRequests:
			saw429 = true
			if body := rec.Body.String(); !strings.Contains(body, "too many failed token attempts") {
				t.Fatalf("the login 429 body %q does not name the failed-attempt budget the frontend branches on", body)
			}
			if ra := rec.Header().Get("Retry-After"); ra == "" {
				t.Fatal("the login 429 carries no Retry-After")
			}
		default:
			t.Fatalf("wrong-password attempt %d got %d, want 401 or 429", i+1, rec.Code)
		}
	}
	if !saw429 {
		t.Fatal("15 wrong passwords never got a 429: password guessing is unbudgeted")
	}
	// One IP, one strict budget: the dry login bucket must refuse a
	// wrong-token read too.
	rec := apiMeshGet(h, ip, token+"-wrong")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("a wrong-token read after the password flood got %d, want the shared 429", rec.Code)
	}
	// A different IP is untouched.
	if rec := panelLoginPost(h, "/api/login", "198.51.100.20:1000", `{"password":"x"}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("a fresh IP's wrong password got %d, want its own honest 401", rec.Code)
	}
}

// TestPanelLoginIgnoresAccount: the deployment has one credential. A login
// with a wrong account but the right password succeeds; one with a right
// account and no password fails — account is accepted, never judged.
func TestPanelLoginIgnoresAccount(t *testing.T) {
	srv, _, password := panelLoginStack(t)
	h := srv.Handler()

	rec := panelLoginPost(h, "/api/login", "203.0.113.10:1000",
		fmt.Sprintf(`{"account":"nobody-else","password":%q}`, password))
	if rec.Code != http.StatusOK {
		t.Fatalf("the right password with a foreign account got %d, want 200: account must not be judged", rec.Code)
	}
	rec = panelLoginPost(h, "/api/login", "203.0.113.10:1000", `{"account":"admin"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("an account with no password got %d, want 401", rec.Code)
	}
}

// TestPanelLogoutDeletesSessionAndIsIdempotent: logout kills the session
// server-side, expires the cookie, still answers 200 with no cookie, and
// costs no budget.
//
// ★ THE MUTATIONS THAT MAKE THIS RED: answer logout without deleting the
// session (the mesh read after logout would stay 200).
func TestPanelLogoutDeletesSessionAndIsIdempotent(t *testing.T) {
	srv, _, password := panelLoginStack(t)
	h := srv.Handler()

	const ip = "203.0.113.10:1000"
	rec := panelLoginPost(h, "/api/login", ip, fmt.Sprintf(`{"password":%q}`, password))
	c := sessionCookieOf(t, rec)
	if got := meshWithCookie(h, ip, c.Value); got.Code != http.StatusOK {
		t.Fatalf("pre-logout mesh read got %d, want 200", got.Code)
	}
	out := panelLoginPost(h, "/api/logout", ip, "")
	if out.Code != http.StatusOK {
		t.Fatalf("logout got %d, want 200", out.Code)
	}
	var ok struct {
		OK bool `json:"ok"`
	}
	if err := json.Unmarshal(out.Body.Bytes(), &ok); err != nil || !ok.OK {
		t.Fatalf("the logout body is not {\"ok\":true}: %q", out.Body.String())
	}
	if got := meshWithCookie(h, ip, c.Value); got.Code != http.StatusUnauthorized {
		t.Fatalf("the mesh read after logout got %d: the session survived logout", got.Code)
	}
	// Expire cookie present in the response.
	gone := false
	for _, cc := range out.Result().Cookies() {
		if cc.Name == panelSessionCookie && cc.MaxAge < 0 {
			gone = true
		}
	}
	if !gone {
		t.Fatal("logout set no Max-Age=0 cookie: the browser would keep the dead session id")
	}
	// Idempotent: a logout with no session at all is still 200.
	if out := panelLoginPost(h, "/api/logout", ip, ""); out.Code != http.StatusOK {
		t.Fatalf("a sessionless logout got %d, want the idempotent 200", out.Code)
	}
}

// TestPanelNoPasswordKeepsTokenOnlyGate: without a configured password the
// login routes do not exist (honest 404), a cookie authorizes nothing, and
// the token-only behavior is byte for byte what it was.
//
// ★ THE MUTATION THAT MAKES THIS RED: mount the login routes regardless
// (or accept cookies without a password): the 404s and the 401 flip.
func TestPanelNoPasswordKeepsTokenOnlyGate(t *testing.T) {
	token := randomTestSecret(t)
	members, devID := newPanelMembers(t)
	srv := New(Config{PanelToken: token, AnchorDeviceID: devID})
	srv.EnableDiscovery(members)
	t.Cleanup(srv.StopDiscovery)
	h := srv.Handler()

	if rec := panelLoginPost(h, "/api/login", "203.0.113.10:1000", `{"password":"x"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("POST /api/login without a configured password got %d, want the honest 404", rec.Code)
	}
	if rec := panelLoginPost(h, "/api/logout", "203.0.113.10:1000", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("POST /api/logout without a configured password got %d, want the honest 404", rec.Code)
	}
	if got := meshWithCookie(h, "203.0.113.10:1000", randomTestSecret(t)); got.Code != http.StatusUnauthorized {
		t.Fatalf("a cookie against a token-only node got %d: a session must authorize nothing without a login gate", got.Code)
	}
	if got := apiMeshGet(h, "203.0.113.10:1000", token); got.Code != http.StatusOK {
		t.Fatalf("the token read got %d: the original behavior must stay byte for byte", got.Code)
	}
	wrong := apiMeshGet(h, "203.0.113.10:1000", token+"-wrong")
	if wrong.Code != http.StatusUnauthorized {
		t.Fatalf("a wrong token got %d, want 401", wrong.Code)
	}
	if ch := wrong.Header().Get("WWW-Authenticate"); ch != `X-Panel-Token realm="cmesh panel"` {
		t.Fatalf("the WWW-Authenticate challenge changed: %q", ch)
	}
}

// TestPanelLoginRotationKillsOldSession: logging in again while still
// holding a session must retire the old one — session-fixation hygiene.
//
// ★ THE MUTATION THAT MAKES THIS RED: skip the old-session delete in
// issuePanelSession; the first cookie would keep reading the mesh.
func TestPanelLoginRotationKillsOldSession(t *testing.T) {
	srv, _, password := panelLoginStack(t)
	h := srv.Handler()

	const ip = "203.0.113.10:1000"
	first := sessionCookieOf(t, panelLoginPost(h, "/api/login", ip, fmt.Sprintf(`{"password":%q}`, password)))
	body := fmt.Sprintf(`{"password":%q}`, password)
	again := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(body))
	again.RemoteAddr = ip
	again.AddCookie(first)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, again)
	if rec.Code != http.StatusOK {
		t.Fatalf("re-login with a valid session got %d, want 200", rec.Code)
	}
	second := sessionCookieOf(t, rec)
	if second.Value == first.Value {
		t.Fatal("re-login reissued the same session id")
	}
	if got := meshWithCookie(h, ip, first.Value); got.Code != http.StatusUnauthorized {
		t.Fatalf("the OLD session still reads the mesh after re-login (got %d): rotation did not retire it", got.Code)
	}
	if got := meshWithCookie(h, ip, second.Value); got.Code != http.StatusOK {
		t.Fatalf("the NEW session got %d after re-login, want 200", got.Code)
	}
}

// TestPanelExpiredSessionFailsAndSweeps: an expired session authorizes
// nothing, and the maintenance sweep removes it from the table.
//
// ★ THE MUTATIONS THAT MAKE THIS RED:
//   - drop the expiry comparison in panelAuthorized: the expired session
//     reads the mesh;
//   - drop the sweep: the table keeps the expired entry.
func TestPanelExpiredSessionFailsAndSweeps(t *testing.T) {
	srv, _, _ := panelLoginStack(t)
	h := srv.Handler()

	id, _ := srv.issuePanelSession("", time.Now().Add(-time.Second))
	if got := meshWithCookie(h, "203.0.113.10:1000", id); got.Code != http.StatusUnauthorized {
		t.Fatalf("an expired session read the mesh (got %d), want 401", got.Code)
	}
	srv.sweepPanelSessions()
	srv.mu.Lock()
	n := len(srv.panelSessions)
	srv.mu.Unlock()
	if n != 0 {
		t.Fatalf("after sweeping, %d session(s) remain: expired entries are never dropped", n)
	}
}

// TestPanelSessionCapEvictsSoonestExpiry: at the 4096-entry cap the
// soonest-expiring session is the one evicted — hygiene only, since
// creating a session already required the password.
//
// ★ THE MUTATIONS THAT MAKE THIS RED:
//   - drop the cap: the table grows past maxPanelSessions;
//   - evict a random (or the newest) entry instead of the soonest
//     expiry: the witness id disappears early or survives too long.
func TestPanelSessionCapEvictsSoonestExpiry(t *testing.T) {
	srv, _, _ := panelLoginStack(t)

	// Fill the table with sessions expiring one minute apart; remember the
	// very first (soonest-expiring) id as the eviction witness.
	now := time.Now()
	witness := ""
	for i := 0; i < maxPanelSessions; i++ {
		id, _ := srv.issuePanelSession("", now.Add(time.Duration(i+1)*time.Minute))
		if i == 0 {
			witness = id
		}
	}
	// One more: the table is full, the witness (soonest expiry) must go.
	srv.issuePanelSession("", now.Add(30*24*time.Hour))
	srv.mu.Lock()
	n := len(srv.panelSessions)
	_, witnessAlive := srv.panelSessions[witness]
	srv.mu.Unlock()
	if n != maxPanelSessions {
		t.Fatalf("the table holds %d sessions, want the cap %d", n, maxPanelSessions)
	}
	if witnessAlive {
		t.Fatal("the soonest-expiring session survived a full-table insert: eviction picked the wrong victim")
	}
}

// TestPanelRestartInvalidatesSessions: the table is in-memory only — a
// fresh server (the process-restart shape) with the SAME password must
// reject every previously issued session.
func TestPanelRestartInvalidatesSessions(t *testing.T) {
	srv, _, password := panelLoginStack(t)
	h := srv.Handler()
	c := sessionCookieOf(t, panelLoginPost(h, "/api/login", "203.0.113.10:1000", fmt.Sprintf(`{"password":%q}`, password)))

	// The restarted process: same password, brand-new table.
	members, devID := newPanelMembers(t)
	srv2 := New(Config{PanelToken: randomTestSecret(t), PanelPassword: password, AnchorDeviceID: devID})
	srv2.EnableDiscovery(members)
	t.Cleanup(srv2.StopDiscovery)
	h2 := srv2.Handler()
	if got := meshWithCookie(h2, "203.0.113.10:1000", c.Value); got.Code != http.StatusUnauthorized {
		t.Fatalf("a session from the \"previous process\" read the new one (got %d): the table is not process-local", got.Code)
	}
}

// TestPanelLoginAndLogoutArePostOnly: both routes answer 405 to a GET —
// the method contract is part of the endpoints' shape.
func TestPanelLoginAndLogoutArePostOnly(t *testing.T) {
	srv, _, _ := panelLoginStack(t)
	h := srv.Handler()
	for _, path := range []string{"/api/login", "/api/logout"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = "203.0.113.10:1000"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("GET %s got %d, want 405", path, rec.Code)
		}
	}
}

// TestPanelCookieOpensProbeGateToo: /api/probe inherits the dual gate — a
// session cookie passes it exactly like a token does. This stack has no
// probe identity, so a passing request stops at the honest 503; failing
// the gate would be 401.
func TestPanelCookieOpensProbeGateToo(t *testing.T) {
	srv, _, password := panelLoginStack(t)
	h := srv.Handler()

	c := sessionCookieOf(t, panelLoginPost(h, "/api/login", "203.0.113.10:1000", fmt.Sprintf(`{"password":%q}`, password)))
	req := httptest.NewRequest(http.MethodPost, "/api/probe?device=abcdef", nil)
	req.RemoteAddr = "203.0.113.10:1000"
	req.AddCookie(c)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code == http.StatusUnauthorized {
		t.Fatal("a valid session cookie did not open /api/probe: the dual gate did not inherit")
	}
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("a cookie-authenticated probe got %d, want the no-probe-identity 503", rec.Code)
	}
}
