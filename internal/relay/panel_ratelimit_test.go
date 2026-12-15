// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package relay

// Guards for the panel read API's per-IP budgets (GET /api/mesh, POST
// /api/probe).
//
// The arithmetic behind the budgets, so a future reader can re-derive them:
//
//   - The heaviest legitimate cadence is one panel page polling every 5s,
//     one request per tick: 12 reads/min per client (panel-lite.html's
//     POLL_MS and the cockpit's LIVE_POLL_MS are both 5000; the probe is
//     an operator click, single-flight server-side). The read budget is
//     240/min per IP — 20x that — so a real panel never sees a 429 while
//     a scripted flood drains the burst quickly.
//   - Failed token attempts spend a second, strict bucket (10/min per IP):
//     a human retyping a token fits, an online guessing run does not.
//   - Both buckets key on the same trusted-proxy-aware client address the
//     /ws limiter uses, so a spoofed X-Forwarded-For buys nothing from an
//     untrusted peer.
//
// Every request below goes through srv.Handler() with a recorder and no
// network: the remote address is set per request, so per-IP behavior is
// deterministic without opening sockets.

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// panelRateStack builds a token-enabled panel stack for rate-limit guards.
func panelRateStack(t *testing.T, token string) http.Handler {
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
	srv := New(Config{PanelToken: token, AnchorDeviceID: dev.ID()})
	srv.EnableDiscovery(members)
	t.Cleanup(srv.StopDiscovery)
	return srv.Handler()
}

// apiMeshGet issues one GET /api/mesh from ip, with or without a token.
func apiMeshGet(h http.Handler, ip, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/mesh", nil)
	req.RemoteAddr = ip
	if token != "" {
		req.Header.Set("X-Panel-Token", token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// apiMeshPost issues one POST to path from ip, with or without a token.
func apiMeshPost(h http.Handler, path, ip, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, nil)
	req.RemoteAddr = ip
	if token != "" {
		req.Header.Set("X-Panel-Token", token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestPanelAPIWrongTokenFloodTurns429: the first wrong-token attempts get
// the honest 401; once the failed-attempt bucket is dry the answer flips to
// 429 with Retry-After, so guessing the token online is bounded per address
// instead of free forever.
//
// ★ THE MUTATIONS THAT MAKE THIS RED:
//   - delete the failed-attempt charge in handleAPIMesh (free guessing):
//     every attempt answers 401 and the loop never sees a 429;
//   - delete the whole budget block (no limiting at all): same outcome.
func TestPanelAPIWrongTokenFloodTurns429(t *testing.T) {
	h := panelRateStack(t, "s3cret-token")

	const ip = "203.0.113.10:1000"
	seen401, first429 := 0, -1
	for i := 0; i < 15; i++ {
		rec := apiMeshGet(h, ip, "wrong")
		switch rec.Code {
		case http.StatusUnauthorized:
			seen401++
		case http.StatusTooManyRequests:
			first429 = i
			body := rec.Body.String()
			if !strings.Contains(body, "too many failed token attempts") {
				t.Fatalf("the 429 body %q does not name the failed-token budget", body)
			}
			if ra := rec.Header().Get("Retry-After"); ra == "" {
				t.Fatal("the 429 carries no Retry-After")
			}
			i = 15 // stop the loop; the checks below judge the transition
		default:
			t.Fatalf("wrong-token attempt %d returned %d, want 401 or 429", i+1, rec.Code)
		}
	}
	if first429 < 0 {
		t.Fatalf("a flood of %d wrong-token attempts never got a 429 (all 401): failed attempts are unbudgeted", 15)
	}
	if seen401 == 0 {
		t.Fatal("the budget refused the FIRST attempt; a lone mistyped token must still get the honest 401")
	}
}

// TestPanelAPIUnauthenticatedProbeSharesTheFailedBudget: the probe endpoint
// rides the same panel gate, so the failed-attempt bucket must cover it too
// — a guesser must not get a second 401-forever budget by switching paths.
//
// ★ THE MUTATION THAT MAKES THIS RED: remove the failed-attempt charge from
// handleAPIProbe; the probe then answers 401 to every attempt regardless of
// the mesh endpoint's budget.
func TestPanelAPIUnauthenticatedProbeSharesTheFailedBudget(t *testing.T) {
	h := panelRateStack(t, "s3cret-token")

	const ip = "203.0.113.10:1000"
	// Drain the failed-attempt bucket through /api/mesh.
	for i := 0; i < 15; i++ {
		if rec := apiMeshGet(h, ip, "wrong"); rec.Code == http.StatusTooManyRequests {
			break
		}
	}
	// The probe must refuse with 429 (budget), not 401 (as if unlimited).
	rec := apiMeshPost(h, "/api/probe?device=abcdef", ip, "wrong")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("unauthenticated /api/probe after the failed budget ran dry returned %d, want 429", rec.Code)
	}
	if ra := rec.Header().Get("Retry-After"); ra == "" {
		t.Fatal("the probe's 429 carries no Retry-After")
	}
}

// TestPanelAPIAuthenticatedFloodTurns429: 240 reads/min per IP is the
// budget — 20x the heaviest real panel (12/min). A valid-token flood
// drains it and is then told to slow down, with a Retry-After the client
// can act on.
//
// ★ THE MUTATION THAT MAKES THIS RED: delete the read-budget block in
// handleAPIMesh; the flood then reads 200 forever.
func TestPanelAPIAuthenticatedFloodTurns429(t *testing.T) {
	h := panelRateStack(t, "tok")

	const ip = "203.0.113.10:1000"
	first429 := -1
	// 300 attempts: the budget holds 240 and the wall-clock refill during
	// the loop adds only a few tokens, so the refusal must land well
	// inside this cap.
	for i := 0; i < 300; i++ {
		rec := apiMeshGet(h, ip, "tok")
		if rec.Code == http.StatusOK {
			continue
		}
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("authenticated read %d returned %d, want 200 or 429", i+1, rec.Code)
		}
		first429 = i
		if body := rec.Body.String(); !strings.Contains(body, "too many requests") {
			t.Fatalf("the 429 body %q does not name the read budget", body)
		}
		ra := rec.Header().Get("Retry-After")
		if ra == "" {
			t.Fatal("the 429 carries no Retry-After")
		}
		if secs, err := strconv.Atoi(ra); err != nil || secs < 1 {
			t.Fatalf("Retry-After = %q, want an integer of at least 1 second", ra)
		}
		break
	}
	if first429 < 0 {
		t.Fatal("300 authenticated reads never got a 429: the panel read API is unbudgeted")
	}
}

// TestPanelAPIBudgetIsPerIP: one address draining its budget must not
// touch another's — the buckets key on the client address like every
// other budget on this server.
//
// ★ THE MUTATION THAT MAKES THIS RED: key the panel budgets on a constant
// (share one bucket across all IPs); the second address is then refused
// by the first address's flood.
func TestPanelAPIBudgetIsPerIP(t *testing.T) {
	h := panelRateStack(t, "tok")

	dry := ""
	for i := 0; i < 300; i++ {
		if rec := apiMeshGet(h, "203.0.113.10:1000", "tok"); rec.Code != http.StatusOK {
			dry = "203.0.113.10"
			break
		}
	}
	if dry == "" {
		t.Fatal("the first IP's flood never exhausted anything; cannot judge per-IP behavior")
	}
	if rec := apiMeshGet(h, "198.51.100.20:1000", "tok"); rec.Code != http.StatusOK {
		t.Fatalf("a fresh address got %d while another address's budget was dry: the bucket is shared, not per-IP", rec.Code)
	}
}

// TestPanelAPISpoofedXFFBuysNothing: an untrusted peer that invents a fresh
// X-Forwarded-For per request must still be throttled on its socket address
// — forwarded headers are only believed from trusted proxies (the same
// rule the /ws limiter enforces, pinned in limiter_test.go).
//
// ★ THE MUTATION THAT MAKES THIS RED: trust the forwarded header
// unconditionally when charging the panel budgets; every request then
// claims a fresh identity and the loop never sees a 429.
func TestPanelAPISpoofedXFFBuysNothing(t *testing.T) {
	h := panelRateStack(t, "s3cret-token")

	const peer = "198.51.100.7:1234"
	for i := 0; i < 15; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/mesh", nil)
		req.RemoteAddr = peer
		// A different claimed address every time.
		req.Header.Set("X-Forwarded-For", fmt.Sprintf("10.9.9.%d", i+1))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		// The honest budget: the first ten attempts are 401s on the socket
		// address's failed bucket, the eleventh is 429. If the forged
		// header were believed instead, every request would claim a fresh
		// identity and the flood would go on getting 401s forever.
		if i < 10 {
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("forged-XFF attempt %d got %d, want the honest 401", i+1, rec.Code)
			}
			continue
		}
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("forged-XFF flood attempt %d got %d, want 429 from the real budget: forged headers bought budget", i+1, rec.Code)
		}
	}
}

// TestPanelAPIProbeSharesTheReadBudget: /api/mesh and /api/probe are one
// panel surface with one per-IP read budget — a client that has drained
// its budget must not get fresh reads by switching endpoint.
//
// ★ THE MUTATION THAT MAKES THIS RED: give the probe its own limiter (or
// none); after the mesh flood the probe answers its normal non-429 status
// (503 here, the stack has no probe identity) instead of 429.
func TestPanelAPIProbeSharesTheReadBudget(t *testing.T) {
	h := panelRateStack(t, "tok")

	const ip = "203.0.113.10:1000"
	for i := 0; i < 300; i++ {
		if rec := apiMeshGet(h, ip, "tok"); rec.Code == http.StatusTooManyRequests {
			rec := apiMeshPost(h, "/api/probe?device=abcdef", ip, "tok")
			if rec.Code != http.StatusTooManyRequests {
				t.Fatalf("/api/probe returned %d while the shared read budget was dry, want 429", rec.Code)
			}
			if ra := rec.Header().Get("Retry-After"); ra == "" {
				t.Fatal("the probe's 429 carries no Retry-After")
			}
			return
		}
	}
	t.Fatal("300 authenticated reads never got a 429; the shared-budget check could not run")
}

// TestPanelAPILegitCadenceNeverLimited is the other side of the arithmetic:
// the budget must never touch a real panel. The heaviest legitimate load is
// one page polling every 5s — 12 reads/min per client (panel-lite.html and
// the cockpit both poll at 5000ms) — so this runs that cadence from two
// panel tabs behind one office address (24 reads/min through that address's
// single budget, still 10x headroom) for ten SIMULATED minutes on the
// limiter's injectable clock and refuses to see a single 429. It cannot go
// red on the un-limited base (nothing refuses anything there); it goes red
// the day someone tightens the budget below the real cadence the panel
// needs.
func TestPanelAPILegitCadenceNeverLimited(t *testing.T) {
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
	srv := New(Config{PanelToken: "tok", AnchorDeviceID: dev.ID()})
	srv.EnableDiscovery(members)
	t.Cleanup(srv.StopDiscovery)

	// The injectable clock: the poll loop advances simulated time; no test
	// sleeps.
	now := time.Unix(0, 0)
	clock := func() time.Time { return now }
	srv.apiReads.now = clock
	srv.apiFails.now = clock
	h := srv.Handler()

	// 120 polls at 5s each = 600 simulated seconds. Two panel tabs are
	// open behind one office address, so they share that address's budget:
	// 24 reads/min against a 240/min bucket — 10x headroom for the
	// heaviest realistic load on one address.
	const officeIP = "203.0.113.10:1000"
	for i := 0; i < 120; i++ {
		rec := apiMeshGet(h, officeIP, "tok")
		if rec.Code != http.StatusOK {
			t.Fatalf("legitimate poll %d (t=%ds, tab %d) got %d with Retry-After %q: the budget touches a real panel",
				i+1, 5*i, i%2+1, rec.Code, rec.Header().Get("Retry-After"))
		}
		now = now.Add(5 * time.Second)
	}
}

// TestPanelAPIHonoursTrustedProxyXFF extends the /ws trusted-proxy tests
// (limiter_test.go) to the panel path: behind a configured proxy the budgets
// key on the FORWARDED client address, so two real panels reaching the node
// through one proxy cannot drain each other's budget. The mirror image — an
// untrusted peer must not gain budget by forging the header — is pinned by
// TestPanelAPISpoofedXFFBuysNothing above.
func TestPanelAPIHonoursTrustedProxyXFF(t *testing.T) {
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
	srv := New(Config{PanelToken: "tok", AnchorDeviceID: dev.ID()})
	srv.EnableDiscovery(members)
	t.Cleanup(srv.StopDiscovery)
	// nginx on loopback: the proxy address is trusted, the forwarded one is
	// the budget's key.
	if err := srv.apiReads.setTrustedProxies([]string{"127.0.0.1"}); err != nil {
		t.Fatal(err)
	}
	if err := srv.apiFails.setTrustedProxies([]string{"127.0.0.1"}); err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()

	meshGet := func(xff string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/mesh", nil)
		req.RemoteAddr = "127.0.0.1:40000"
		req.Header.Set("X-Forwarded-For", xff)
		req.Header.Set("X-Panel-Token", "tok")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	dry := false
	for i := 0; i < 300; i++ {
		if rec := meshGet("203.0.113.10"); rec.Code != http.StatusOK {
			dry = true
			break
		}
	}
	if !dry {
		t.Fatal("the forwarded client's flood never exhausted anything; cannot judge proxy-keyed budgets")
	}
	if rec := meshGet("203.0.113.11"); rec.Code != http.StatusOK {
		t.Fatalf("a second client behind the same proxy got %d: its budget was consumed by the first client's flood", rec.Code)
	}
}
