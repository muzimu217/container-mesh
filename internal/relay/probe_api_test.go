// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package relay

// Guards for the panel's on-demand probe endpoint (POST /api/probe).
//
// Three properties, each pinned by one test:
//
//   - the probe rides the panel's token gate: no token, no probe, and the
//     401 must name the scheme the endpoint actually reads (the panel's
//     own 401 style — Round 154's second-401 lesson);
//   - a member without announced endpoints is NEVER answered with a
//     number. The honest refusal is the product; a plausible-looking RTT
//     would be a fiction the operator acts on;
//   - when the target IS dialable, the endpoint does the real thing: a
//     real QUIC dial against a real member listener, a measured time, and
//     reachable=true only for a completed handshake.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/discovery"
	"github.com/muzimu217/container-mesh/internal/identity"
	"github.com/muzimu217/container-mesh/internal/mesh"
)

// TestProbeRequiresToken pins the token gate on the probe endpoint, in the
// same style as the panel's own guard (TestPanelDataRequiresToken): the
// status is 401, the challenge names X-Panel-Token (the scheme the
// endpoint reads, not one it ignores), the body names the header and
// carries no roster data.
//
// ★ THE MUTATION THAT MAKES THIS RED: delete the panelAuthorized block at
// the top of handleAPIProbe. The endpoint then dials whoever the caller
// names — an unauthenticated network-reachability oracle aimed at the
// operator's members — and this test fails on the first assertion
// ("unauthenticated /api/probe returned 200, want 401").
func TestProbeRequiresToken(t *testing.T) {
	ts, _, devs, _, _ := probeStack(t, "s3cret-token")

	url := ts.URL + "/api/probe?device=" + devs[1].ID().String()
	resp, err := http.Post(url, "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /api/probe returned %d, want 401", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if strings.Contains(string(body), devs[1].ID().String()) {
		t.Fatalf("the 401 body echoed roster data: %s", body)
	}

	// The challenge must name the scheme the endpoint accepts — the panel
	// 401 advertised Bearer once and an external tester followed the hint
	// into a second 401 (Round 154). The probe reuses the panel's exact
	// challenge for the same reason.
	if ch := resp.Header.Get("WWW-Authenticate"); !strings.Contains(ch, "X-Panel-Token") || strings.Contains(ch, "Bearer") {
		t.Fatalf("the 401 challenge does not match the accepted scheme: %q (want X-Panel-Token, no Bearer)", ch)
	}
	if !strings.Contains(string(body), "X-Panel-Token") {
		t.Fatalf("the 401 body does not name the X-Panel-Token header: %s", body)
	}

	// Only POST probes. A GET must not fall through to the dial path.
	get, err := http.Get(ts.URL + "/api/probe?device=" + devs[1].ID().String())
	if err != nil {
		t.Fatal(err)
	}
	defer get.Body.Close()
	if get.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET /api/probe returned %d, want 405", get.StatusCode)
	}
}

// TestProbeRefusesEndpointlessTargetHonest pins the honesty rule: a member
// that announced no endpoint gets the explicit refusal — the anchor cannot
// single-handedly time a hop it cannot dial, and a relayed path would
// measure the anchor to ITSELF. The response must carry the refusal
// sentence and must NOT carry any measurement field that could be mistaken
// for a real one.
func TestProbeRefusesEndpointlessTargetHonest(t *testing.T) {
	ts, _, devs, _, disco := probeStack(t, "tok")

	// The second member is in the roster but announces EMPTY endpoints —
	// exactly the pure-outbound shape the panel labels "relay".
	now := time.Now().UTC()
	disco.Register(discovery.MemberAnnounce{
		DeviceID:  devs[1].ID(),
		Endpoints: []string{},
		Timestamp: now,
	}, now)

	req, err := http.NewRequest(http.MethodPost,
		ts.URL+"/api/probe?device="+devs[1].ID().String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Panel-Token", "tok")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnprocessableEntity {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("an endpointless member was probed (HTTP %d, body %q); want 422 with the honest refusal", resp.StatusCode, body)
	}
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), probeNoEndpointMsg) {
		t.Fatalf("the refusal does not carry the honest sentence %q: %s", probeNoEndpointMsg, body)
	}
	// The refusal must not smuggle a measurement: no rtt, no reachable
	// flag the dashboard could render as a real datum.
	for _, fabricated := range []string{"rtt_ms", "reachable"} {
		if strings.Contains(string(body), fabricated) {
			t.Fatalf("the refusal carries a measurement-shaped field %q: %s", fabricated, body)
		}
	}
}

// TestProbeMeasuresRealDial is the happy path against the REAL thing: the
// target runs a genuine mesh direct-link listener on localhost, its
// endpoint is the announced one, and the probe must report reachable=true
// with a positive measured time. reachable=true may only mean "the QUIC
// handshake and the hello/ok exchange completed" — against a listener that
// never existed, this test would fail, and so would the claim.
func TestProbeMeasuresRealDial(t *testing.T) {
	ts, _, devs, members, disco := probeStack(t, "tok")

	// The target member serves real QUIC on a loopback port, pinning
	// peers against the same roster the anchor resolves with.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ln, err := mesh.NewListener(ctx, mesh.ListenerConfig{
		Device:  devs[1],
		Members: mesh.MemberListAdapter{List: members},
		Addrs:   []string{"127.0.0.1:0"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	// Announce the REAL bound endpoint, the same heartbeat the product
	// sends.
	now := time.Now().UTC()
	disco.Register(discovery.MemberAnnounce{
		DeviceID:  devs[1].ID(),
		Endpoints: ln.BoundAddrs(),
		Timestamp: now,
	}, now)

	req, err := http.NewRequest(http.MethodPost,
		ts.URL+"/api/probe?device="+devs[1].ID().String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Panel-Token", "tok")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("POST /api/probe returned %d, want 200: %s", resp.StatusCode, body)
	}
	var res ProbeResult
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		t.Fatalf("the probe response is not the documented shape: %v", err)
	}
	if res.DeviceID != devs[1].ID() {
		t.Fatalf("the result names device %s, want %s", res.DeviceID, devs[1].ID())
	}
	if !res.Reachable {
		t.Fatalf("a live member listener was reported unreachable: error=%q", res.Error)
	}
	if res.RttMS <= 0 {
		t.Fatalf("a successful dial reported rtt_ms=%v; a real measurement is positive", res.RttMS)
	}
	if _, err := time.Parse(time.RFC3339, res.MeasuredAt); err != nil {
		t.Fatalf("measured_at is not RFC3339: %q (%v)", res.MeasuredAt, err)
	}
	if res.Error != "" {
		t.Fatalf("a successful probe carries an error text: %q", res.Error)
	}
}

// probeStack builds the panel + discovery stack with the anchor's OWN
// device installed as the probe identity (what serve-discovery does with
// SetProbeDevice): two certified members, discovery enabled, a token.
// Returns the discovery node so tests can register heartbeats the way the
// members' own announce loop would.
func probeStack(t *testing.T, token string) (*httptest.Server, *identity.Account, []*identity.Device, *identity.MemberList, *discovery.Node) {
	t.Helper()
	acc, err := identity.GenerateAccount()
	if err != nil {
		t.Fatal(err)
	}
	members := identity.NewMemberList(acc.ID())
	var devs []*identity.Device
	for i := 0; i < 2; i++ {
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
		devs = append(devs, dev)
	}
	srv := New(Config{PanelToken: token, AnchorDeviceID: devs[0].ID()})
	srv.SetProbeDevice(devs[0])
	disco := srv.EnableDiscovery(members)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	t.Cleanup(srv.StopDiscovery)
	return ts, acc, devs, members, disco
}
