// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package relay

// The panel's probe action: POST /api/probe measures the anchor's real
// latency to one member, on demand.
//
// The roster already carries each member's SELF-REPORTED anchor round-trip
// (rtt_micros, the member's own heartbeat measurement). That number is one
// beat stale and measured with the member's clock. This endpoint is the
// operator's "measure it again NOW, from HERE" — the anchor dials the
// member's announced endpoint over QUIC (internal/mesh's own DialDirect,
// the same mutually-authenticated handshake a real transfer would use) and
// times it.
//
// Honesty rules this file enforces:
//
//   - A member that announced no endpoint is NOT probed over a relay and
//     NOT given a made-up number. The anchor cannot single-handedly time
//     a hop it cannot dial; the answer is the reason, not a plausible
//     value.
//   - The measured number is the dial's own duration — QUIC handshake plus
//     the hello/ok round trip over the established connection. It is
//     reported as what it is, never dressed up as a pure ICMP-style RTT.

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
	"github.com/muzimu217/container-mesh/internal/mesh"
)

// probeBudget bounds one probe from the HTTP request's arrival to the
// dial's verdict. It must stay well inside a browser fetch's patience, and
// it must not let one dead endpoint's handshake timeout (20 s) hold the
// operator's click hostage: whichever endpoint is first, the whole probe
// ends within this budget.
const probeBudget = 10 * time.Second

// probeInFlight guards against stacked probes. A probe is a real QUIC
// dial: two clicks must not open two dials to the same member (or to two
// members on a slow link) when one honest measurement at a time is all the
// panel can display anyway.
var probeInFlight atomic.Bool

// ProbeResult is the JSON body of POST /api/probe.
//
// Reachable=false carries the dial's own failure text in Error — the
// operator sees the real reason, never a substitute number.
type ProbeResult struct {
	DeviceID identity.DeviceID `json:"device_id"`
	// Reachable is true only when the anchor's QUIC dial to the member's
	// announced endpoint completed the handshake and the hello/ok exchange.
	Reachable bool `json:"reachable"`
	// RttMS is the dial's measured duration in milliseconds. Valid only
	// when Reachable is true; zero otherwise (a failed dial has no time to
	// report, and reporting one would be inventing it).
	RttMS float64 `json:"rtt_ms"`
	// MeasuredAt is the UTC instant the measurement finished.
	MeasuredAt string `json:"measured_at"`
	// Error is the dial's failure text when Reachable is false; empty on
	// success.
	Error string `json:"error,omitempty"`
}

// SetProbeDevice installs the anchor's own member identity as the probe's
// dialing end. Without it the endpoint stays mounted but refuses to run:
// a dial must present a member certificate, and the anchor's panel token
// is not one.
func (s *Server) SetProbeDevice(dev *identity.Device) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.probeDev = dev
}

// handleAPIProbe serves POST /api/probe?device=<deviceID>.
//
// Authentication reuses the panel's gate exactly (panelAuthorized): same
// token, same header-only rule, same constant-time compare, same
// WWW-Authenticate challenge naming the scheme the endpoint actually
// reads. Rate limiting rides the same gate: failed token attempts spend
// the panel's strict guess bucket, an accepted request spends the panel's
// read bucket (one budget for the whole panel surface per IP — see the
// constants in panel.go).
func (s *Server) handleAPIProbe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	ip := s.apiReads.clientIP(r)
	if !s.panelAuthorized(r) {
		if ok, retry := s.apiFails.chargeRate(ip); !ok {
			s.apiTooMany(w, ip, whyRate, retry, panelFailedTokenBudget)
			return
		}
		// Same challenge and body as /api/mesh: the hint names the header
		// the endpoint reads, so a client that follows it gets through on
		// the second try instead of a second 401.
		w.Header().Set("WWW-Authenticate", `X-Panel-Token realm="cmesh panel"`)
		http.Error(w, "panel token required: send the X-Panel-Token header", http.StatusUnauthorized)
		return
	}
	if ok, why, retry := s.apiReads.acquireRetry(ip); !ok {
		s.apiTooMany(w, ip, why, retry, panelReadBudget)
		return
	}
	defer s.apiReads.release(ip)
	s.mu.Lock()
	members := s.discoMembers
	disco := s.disco
	dev := s.probeDev
	s.mu.Unlock()
	if members == nil || disco == nil {
		http.Error(w, "discovery is not enabled on this node", http.StatusNotFound)
		return
	}
	if dev == nil {
		http.Error(w, "this node has no probe identity installed (the anchor's own member device was not set); the probe endpoint cannot dial without it", http.StatusServiceUnavailable)
		return
	}
	raw := strings.TrimSpace(r.URL.Query().Get("device"))
	if raw == "" {
		http.Error(w, "missing device parameter: POST /api/probe?device=<deviceID>", http.StatusBadRequest)
		return
	}
	target := identity.DeviceID(raw)
	if !target.Valid() {
		http.Error(w, "malformed device id", http.StatusBadRequest)
		return
	}
	// The candidate list is the ONLINE view's announced endpoints, the same
	// rows the panel displays. An offline member was swept out of that view
	// together with its endpoints, so both "never announced" and "offline"
	// land here as the same honest refusal.
	var endpoints []string
	for _, m := range disco.Snapshot() {
		if m.DeviceID == target {
			endpoints = m.Endpoints
			break
		}
	}
	if len(endpoints) == 0 {
		http.Error(w, probeNoEndpointMsg, http.StatusUnprocessableEntity)
		return
	}
	if !probeInFlight.CompareAndSwap(false, true) {
		http.Error(w, "a probe is already running; wait for it to finish", http.StatusTooManyRequests)
		return
	}
	defer probeInFlight.Store(false)

	ctx, cancel := context.WithTimeout(r.Context(), probeBudget)
	defer cancel()
	started := time.Now()
	link, err := mesh.DialDirect(ctx, mesh.DialConfig{
		Device:    dev,
		Resolver:  mesh.MemberListAdapter{List: members},
		Target:    target,
		Endpoints: endpoints,
		// A probe session is a ping: the lightest kind the receiver's
		// dispatch accepts, and the one a member already serves for the
		// CLI's own status probe.
		Kind: mesh.KindPing,
		// Keep the per-attempt budget inside the caller's: the endpoint
		// loop would otherwise give each endpoint the 30 s default and the
		// request would outlive the browser.
		HandshakeTimeout: probeBudget - time.Second,
	})
	elapsed := time.Since(started)
	if link != nil {
		defer link.Close()
	}
	res := ProbeResult{
		DeviceID:   target,
		Reachable:  err == nil,
		MeasuredAt: time.Now().UTC().Format(time.RFC3339),
	}
	if err != nil {
		res.Error = err.Error()
	} else {
		res.RttMS = float64(elapsed.Microseconds()) / 1000
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(res)
}

// probeNoEndpointMsg is the refusal a target without announced endpoints
// gets. It is a named constant so the handler and the guard test cannot
// drift apart: the test pins the exact sentence the panel displays.
const probeNoEndpointMsg = "该成员无公告端点，经锚点中转，锚点无法单测其对端延迟"
