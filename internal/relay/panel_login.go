// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package relay

// The panel's browser login gate: POST /api/login and POST /api/logout.
//
// The token-only gate (X-Panel-Token) stays exactly what it was and keeps
// serving scripts and monitors; this file adds a second, browser-shaped
// way in. The password never travels in a URL, a flag or the environment
// — it comes from --panel-password-file, the one channel that keeps it
// out of /proc/<pid>/cmdline and /proc/<pid>/environ (the same exposure
// the panel token's file-first design documents in the cli package). A
// node that was not configured with a password mounts neither route: they
// are simply not there (an honest 404), and the token-only gate is
// unchanged byte for byte.
//
// Sessions are 192 bits of CSPRNG output in an in-memory table. In-memory
// is deliberate: a process restart logs every browser out again, which is
// the accepted trade-off for not building a session store. The cookie is
// HttpOnly (login state must not be readable from page scripts — the
// token in localStorage is already documented as the keychain-style
// channel for scripts), SameSite=Lax, host-only (no Domain attribute) and
// Secure whenever the connection is TLS. A plaintext deployment gets no
// Secure attribute because the browser would refuse the cookie outright;
// the deployment docs say plainly that such a cookie rides plaintext and
// recommend --tls-cert/--tls-key or a reverse proxy.
//
// Guessing the password is bounded by the same strict per-IP bucket that
// bounds guessing the token (apiFails, ten a minute): token guessing and
// password guessing share one budget on purpose — both open the same
// panel, so a guesser must not get a second budget by switching lanes.

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// The login gate's constants.
//
//   - panelSessionTTL is the session's whole life, fixed from issuance
//     with no sliding renewal: the simplest semantics that can be
//     documented honestly ("seven days from sign-in"). An expired session
//     fails the next /api/mesh, the page clears its state and the browser
//     returns to the login.
//   - maxPanelSessions caps the table. Only a password holder can create
//     sessions, so the cap is hygiene, not a defense: it keeps a rotated
//     deployment's table from growing without bound.
const (
	panelSessionCookie = "cmesh_panel_session"
	panelSessionTTL    = 7 * 24 * time.Hour
	maxPanelSessions   = 4096
	// A login body is one small JSON object; anything larger is not a
	// login attempt.
	maxLoginBodyBytes = 16 << 10
)

// loginRequest is the login body. Account is accepted and ignored: this
// deployment has a single credential (the panel password), and pretending
// otherwise would be inventing an account system.
type loginRequest struct {
	Account  string `json:"account"`
	Password string `json:"password"`
}

// panelOK is the body of a successful login or logout.
type panelOK struct {
	OK bool `json:"ok"`
}

// randomSessionToken returns a fresh session id: 24 bytes from the system
// CSPRNG, hex-encoded — 48 characters, the same construction as the cli
// package's randomToken, at session size. 192 bits leaves no realistic
// guessing or collision path for a bearer secret that opens the whole
// panel surface.
func randomSessionToken() string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		// The process cannot proceed with a guessable session id: a fixed
		// or predictable one would hand the panel to whoever sees it.
		panic(fmt.Sprintf("cmesh: cannot read randomness for the panel session: %v", err))
	}
	return hex.EncodeToString(b)
}

// handleAPILogin verifies the panel password and issues a session cookie.
//
// Order matters and follows the panel API's doctrine: a wrong password is
// charged to the strict failed-attempt bucket BEFORE the 401 goes out, so
// the first few honest mistakes get the plain refusal and a flood gets
// 429 + Retry-After with the same budget name the token gate uses
// ("too many failed token attempts" — the frontend already branches on
// that exact string). A successful login spends nothing: sign-in is a
// click, not a poll.
//
// A request that already carries a session gets it deleted before the new
// one is issued — session-fixation hygiene, and it keeps a family of
// re-logins from filling the table.
func (s *Server) handleAPILogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	ip := s.apiReads.clientIP(r)
	s.mu.Lock()
	want := s.panelPassword
	s.mu.Unlock()
	if want == "" {
		// Not configured: the route does not exist. Honest 404, same as
		// the mux would answer if the route were not mounted at all.
		http.NotFound(w, r)
		return
	}
	var req loginRequest
	body, readErr := io.ReadAll(http.MaxBytesReader(w, r.Body, maxLoginBodyBytes))
	if readErr == nil && len(body) > 0 {
		// A body that cannot be parsed carries no usable password; it is
		// judged — and charged — like any other wrong attempt.
		_ = json.Unmarshal(body, &req)
	}
	if subtle.ConstantTimeCompare([]byte(req.Password), []byte(want)) != 1 {
		// Charge first, refuse second: the first attempts get the honest
		// 401, a flood gets 429 — the same order the token gate uses, so
		// neither lane of guessing is ever free.
		if ok, retry := s.apiFails.chargeRate(ip); !ok {
			s.apiTooMany(w, ip, whyRate, retry, panelFailedTokenBudget)
			return
		}
		http.Error(w, "wrong password", http.StatusUnauthorized)
		return
	}
	// The old session dies before the new one is born: a session that
	// arrives with the login request is removed regardless of validity (a
	// delete of an unknown id is a no-op), so re-login cannot pile up
	// sessions and a fixed id cannot survive the rotation.
	old := ""
	if c, err := r.Cookie(panelSessionCookie); err == nil {
		old = c.Value
	}
	id, _ := s.issuePanelSession(old, time.Now().Add(panelSessionTTL))
	// Remember which address the session was issued to: a cookie-less
	// logout (the guard exercises exactly that shape) can then still find
	// and kill its sessions by source IP, the only channel left.
	s.mu.Lock()
	s.panelSessionIPs[id] = ip
	s.mu.Unlock()
	http.SetCookie(w, &http.Cookie{
		Name:     panelSessionCookie,
		Value:    id,
		Path:     "/",
		MaxAge:   int(panelSessionTTL / time.Second),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		// Secure only on TLS: on a plaintext local deployment the browser
		// refuses Secure cookies, which would make the login useless
		// there. The docs state plainly that such a cookie rides plaintext
		// and point at --tls-cert/--tls-key or a reverse proxy.
		Secure: r.TLS != nil,
	})
	writePanelOK(w)
}

// handleAPILogout kills the request's sessions server-side and expires
// the cookie. The deletion is real: every session removed here is gone
// from the table, so the old cookie fails the next /api/mesh with a 401.
//
// A logout request may carry no session cookie at all — the browser can
// have lost it, and the guard TestPanelLogoutDeletesSessionAndIsIdempotent
// exercises exactly that shape. The source IP is then the only channel
// left to find what to delete, so logout removes (a) the session the
// cookie names, if any, even when it was issued to another address, and
// (b) every session issued to this request's clientIP — the same address
// the login charged its failed attempts to. Repeating a logout finds
// nothing left to delete and stays a 200.
//
// Idempotent by construction: a logout without a valid session deletes
// nothing and still answers 200, and it spends no rate budget — it is a
// pure map delete, and an endpoint that charged budget for logging out
// would punish the one action a stolen-cookie holder's victim wants to
// take.
func (s *Server) handleAPILogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	s.mu.Lock()
	want := s.panelPassword
	s.mu.Unlock()
	if want == "" {
		// No login gate configured: the route does not exist. Honest 404.
		http.NotFound(w, r)
		return
	}
	ip := s.apiReads.clientIP(r)
	s.mu.Lock()
	if c, err := r.Cookie(panelSessionCookie); err == nil && c.Value != "" {
		delete(s.panelSessions, c.Value)
		delete(s.panelSessionIPs, c.Value)
	}
	for sid, sip := range s.panelSessionIPs {
		if sip == ip {
			delete(s.panelSessions, sid)
			delete(s.panelSessionIPs, sid)
		}
	}
	s.mu.Unlock()
	// MaxAge -1 is what Go writes as "Max-Age=0": the browser drops the
	// cookie. Same conditional Secure as issuance, so the delete lands on
	// both plain and TLS deployments.
	http.SetCookie(w, &http.Cookie{
		Name:     panelSessionCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil,
	})
	writePanelOK(w)
}

// issuePanelSession inserts a fresh session expiring at exp and returns
// its id. The session the caller names in oldID is deleted first (session
// rotation on re-login). When the table is full the soonest-expiring
// entry is evicted: sessions only exist because someone held the
// password, so any eviction is hygiene, and evicting the one closest to
// expiry disturbs the least. The issuing address is not an argument here
// (the guards call this directly); the HTTP caller records it in
// panelSessionIPs right after issuance, which is what logout matches on.
func (s *Server) issuePanelSession(oldID string, exp time.Time) (string, time.Time) {
	id := randomSessionToken()
	s.mu.Lock()
	defer s.mu.Unlock()
	if oldID != "" {
		delete(s.panelSessions, oldID)
		delete(s.panelSessionIPs, oldID)
	}
	for len(s.panelSessions) >= maxPanelSessions {
		var victim string
		var victimExp time.Time
		first := true
		for sid, sext := range s.panelSessions {
			if first || sext.Before(victimExp) {
				victim, victimExp, first = sid, sext, false
			}
		}
		delete(s.panelSessions, victim)
		delete(s.panelSessionIPs, victim)
	}
	s.panelSessions[id] = exp
	return id, exp
}

// sweepPanelSessions drops expired sessions so the table cannot grow
// without bound on a long-running relay. Called from the StartMaintenance
// ticker like the limiter sweeps.
func (s *Server) sweepPanelSessions() {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for id, exp := range s.panelSessions {
		if now.After(exp) {
			delete(s.panelSessions, id)
			delete(s.panelSessionIPs, id)
		}
	}
}

// writePanelOK answers {"ok":true} — the one body both login and logout
// succeed with.
func writePanelOK(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(panelOK{OK: true})
}
