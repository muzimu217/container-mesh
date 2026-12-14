// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package relay

// Guards for the trusted-proxy WIRING, not the header logic: the clientIP
// rules themselves are pinned in limiter_test.go against standalone
// limiters. What this file pins is that a Config.TrustedProxies list given
// to New() reaches EVERY limiter on the server, so one server answers "who
// is this request from" identically on /ws, /mesh/* and the panel API — a
// caller whose proxy list reached one limiter but not the other would get
// two different budget keys for the same request.

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestPairingLimiterHonoursConfiguredProxies: with a loopback proxy
// trusted, a request from the proxy address that carries a forwarded client
// address is keyed on the FORWARDED address in the pairing limiter, and two
// forwarded clients behind one proxy do not drain each other's /ws budget.
// Lightest honest form: a request-level check through clientIP and the
// budget calls on s.limiter — no WebSocket handshake.
//
// ★ THE MUTATION THAT MAKES THIS RED: drop the setTrustedProxies call for
// srv.limiter in New(); the pairing limiter then keys on the socket
// address, and the second forwarded client inherits the first one's
// drained budget.
func TestPairingLimiterHonoursConfiguredProxies(t *testing.T) {
	// 5 connections/min: a budget small enough to drain in this test.
	srv := New(Config{TrustedProxies: []string{"127.0.0.1"}, ConnectRatePerMin: 5})

	fromProxy := func(xff string) string {
		req := httptest.NewRequest(http.MethodGet, "/ws?room=x&role=A", nil)
		req.RemoteAddr = "127.0.0.1:40000"
		req.Header.Set("X-Forwarded-For", xff)
		return srv.limiter.clientIP(req)
	}

	// The proxy is trusted: the budget key is the forwarded address, not
	// the proxy's socket address.
	if got := fromProxy("203.0.113.10"); got != "203.0.113.10" {
		t.Fatalf("clientIP behind a configured proxy = %q, want the forwarded 203.0.113.10", got)
	}

	// One forwarded client drains its /ws budget (5/min; the refill within
	// this loop is a fraction of one token)...
	first := fromProxy("203.0.113.10")
	for i := 0; i < 5; i++ {
		if !srv.limiter.acquire(first) {
			t.Fatalf("connect %d from the first forwarded client was refused on a fresh budget", i+1)
		}
		srv.limiter.release(first)
	}

	// ...and a second client behind the SAME proxy address must not
	// inherit that drained budget.
	second := fromProxy("203.0.113.11")
	if second == first {
		t.Fatal("both forwarded clients keyed to one budget; the proxy list did not reach the pairing limiter")
	}
	if !srv.limiter.acquire(second) {
		t.Fatalf("a second forwarded client behind the same proxy was refused: its /ws budget was consumed by the first client's flood")
	}
	srv.limiter.release(second)
}
