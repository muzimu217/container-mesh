// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

// M5-16 阶段一守卫：单进程多网纯出站。
//
// 一台机器的一个 cmesh 进程同时加入两个网络（每网一张凭证、一套身份），
// 两个回环锚点各认各的名册；跨网拨号被拒（ErrAuth，与拨错机器同形）；
// 出站命令（mesh ping / msg / send-to / run / bench）对各网成员全通；
// 进程退出时逐网 graceful leave，裸 join 从每网已存配置重入两网。
//
// 拓扑：
//
//	anchor A (mesh.example:PA) ←── m2A（网络 A 成员，带监听）
//	anchor B (mesh2.example:PB) ←── m2B（网络 B 成员，带监听）
//	X：一次 join 挂两网（--network a=<credA> --network b=@<credFileB>），
//	   状态分别落在 <root>/groups/a 与 <root>/groups/b
//
// 安全线：A 网身份不出现在 B 网的任何握手里——X 的 A 网设备证书交给 B 网
// 成员的监听器时被对端 pin 拒绝（ErrAuth）；A 网会话的视图里也查不到 B 网
// 成员（ErrAuth，出握手前）。

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/credential"
	"github.com/muzimu217/container-mesh/internal/discovery"
	"github.com/muzimu217/container-mesh/internal/identity"
	"github.com/muzimu217/container-mesh/internal/mesh"
	"github.com/muzimu217/container-mesh/internal/relay"
	"github.com/muzimu217/container-mesh/internal/wsconn"
)

const multiNetPass = "multi-net-pass"

// multiNetTarget turns an httptest server URL into the host:port the
// transport rewrites the logical hosts onto.
func multiNetTarget(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		panic(err)
	}
	return u.Host
}

// multiNetAnchor is one loopback discovery anchor with its own account,
// roster and enrollment endpoint — one NETWORK in the test.
type multiNetAnchor struct {
	acc        *identity.Account
	members    *identity.MemberList
	membersDir string
	srv        *relay.Server
	ts         *httptest.Server
	target     string // 127.0.0.1:port the logical host maps to
	logical    string // mesh.example:port (what credentials and invites carry)
	cred       *credential.Credential
	credStr    string
}

func startMultiNetAnchor(t *testing.T, logicalHost string) *multiNetAnchor {
	t.Helper()
	acc, err := identity.GenerateAccount()
	if err != nil {
		t.Fatal(err)
	}
	members := identity.NewMemberList(acc.ID())
	srv := relay.New(relay.DefaultConfig())
	srv.EnableDiscovery(members)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	t.Cleanup(srv.StopDiscovery)

	membersDir := t.TempDir()
	membersPath := filepath.Join(membersDir, "members.json")
	if err := members.SaveMembers(membersPath); err != nil {
		t.Fatal(err)
	}
	installEnrollHandler(srv, membersPath, members, acc.PublicKey())

	target := multiNetTarget(ts.URL)
	_, port, err := net.SplitHostPort(target)
	if err != nil {
		t.Fatalf("cannot read the anchor port from %s: %v", ts.URL, err)
	}
	anchor := &multiNetAnchor{
		acc:        acc,
		members:    members,
		membersDir: membersDir,
		srv:        srv,
		ts:         ts,
		target:     target,
		logical:    net.JoinHostPort(logicalHost, port),
	}
	cred, err := credential.Create(acc, []string{anchor.logical}, time.Hour, 8, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	anchor.cred = cred
	credStr, err := credential.Encode(cred)
	if err != nil {
		t.Fatal(err)
	}
	anchor.credStr = credStr
	return anchor
}

// multiNetDiscoveryTransport routes BOTH logical anchor hosts to their
// loopback targets. Production keeps the egress policy; a test that opts
// into loopback anchors has to drop it explicitly (same convention as
// meshDiscoveryTestTransport).
func multiNetDiscoveryTransport(t *testing.T, routes map[string]string) discoveryClientTransport {
	t.Helper()
	base := http.DefaultTransport
	return discoveryClientTransport{
		httpClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			u := *r.URL
			if target, ok := routes[u.Hostname()]; ok {
				u.Host = target
			}
			request := r.Clone(r.Context())
			request.URL = &u
			request.Host = u.Host
			return base.RoundTrip(request)
		})},
		webSocketDial: func(ctx context.Context, opts wsconn.DialOptions) (*wsconn.Conn, error) {
			u, err := url.Parse(opts.URL)
			if err != nil {
				return nil, err
			}
			if target, ok := routes[u.Hostname()]; ok {
				u.Host = target
			}
			opts.URL = u.String()
			opts.EgressPolicy = nil
			return wsconn.Dial(ctx, opts)
		},
	}
}

// staticKeyResolver answers exactly one device's key. It models what a
// cross-network dialer CAN know (the target's public key is a public member
// field) and nothing else; the rejection under test is the LISTENER's pin
// against its own network's roster.
type staticKeyResolver struct {
	id  identity.DeviceID
	key ed25519.PublicKey
}

func (r staticKeyResolver) KeyFor(id identity.DeviceID) (ed25519.PublicKey, error) {
	if id == r.id {
		return r.key, nil
	}
	return nil, fmt.Errorf("mesh: this resolver only answers for %s", r.id)
}

// multiNetStatusDoc is the shape the multi-network `status --json` must
// keep: one entry per network, each carrying the per-network facts the
// panel (phase two) will consume.
type multiNetStatusDoc struct {
	Networks []multiNetStatusNet `json:"networks"`
}

type multiNetStatusNet struct {
	Network       string                 `json:"network"`
	AccountID     string                 `json:"account_id"`
	Version       uint64                 `json:"version"`
	Online        int                    `json:"online"`
	CurrentDevice string                 `json:"current_device_id"`
	Error         string                 `json:"error,omitempty"`
	Members       []multiNetStatusMember `json:"members"`
}

type multiNetStatusMember struct {
	DeviceID string `json:"device_id"`
	Online   bool   `json:"online"`
}

func (n multiNetStatusNet) has(id string) bool {
	for _, m := range n.Members {
		if m.DeviceID == id {
			return true
		}
	}
	return false
}

func (n multiNetStatusNet) hasOnline(id string) bool {
	for _, m := range n.Members {
		if m.DeviceID == id && m.Online {
			return true
		}
	}
	return false
}

// runStatusMultiJSON runs `cmesh status --state root --json`; it tolerates a
// failing snapshot (exit 1) by returning the error, so the wait loops can
// poll while the networks are still coming up.
func runStatusMultiJSON(t *testing.T, root string) (*multiNetStatusDoc, error) {
	t.Helper()
	var out string
	var runErr error
	out = captureStdout(t, func() {
		runErr = Run([]string{"status", "--state", root, "--json",
			"--device-passphrase", multiNetPass})
	})
	if runErr != nil {
		return nil, runErr
	}
	var doc multiNetStatusDoc
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		return nil, fmt.Errorf("status --json is not the multi-network document: %w (raw: %s)", err, out)
	}
	return &doc, nil
}

// captureRunOK runs one CLI command, fails the test when it errors, and
// returns what it printed on stdout. `run` reports the REMOTE exit code as
// its own (ExitError{Code: 0} is success — `cm` turns it into exit status 0,
// not an error); a test helper must do the same.
func captureRunOK(t *testing.T, what string, args []string) string {
	t.Helper()
	return captureStdout(t, func() {
		err := Run(args)
		if err == nil {
			return
		}
		var exit ExitError
		if errors.As(err, &exit) && exit.Code == 0 {
			return
		}
		t.Fatalf("%s: %v", what, err)
	})
}

// joinRun is one resident join this test starts through goJoin.
//
// done is CLOSED when the join's Run has returned, never sent to: a closed
// channel can be received from any number of times, so the test body and
// the cleanup's drain both see the same return of the same join. The
// buffered one-shot channel this replaces could be received exactly once —
// the body took the multi-network join's result, and the drain then waited
// on the emptied channel until its whole budget had gone, with nothing left
// to arrive. err is written before done is closed and read only after.
type joinRun struct {
	done chan struct{}
	err  error
}

// outcome reports without blocking whether the join has returned, and
// carries its error once it has.
func (j *joinRun) outcome() (ended bool, err error) {
	select {
	case <-j.done:
		return true, j.err
	default:
		return false, nil
	}
}

func TestMultiNetworkOneProcessTwoGroupsOutbound(t *testing.T) {
	anchorA := startMultiNetAnchor(t, "mesh.example")
	anchorB := startMultiNetAnchor(t, "mesh2.example")

	oldTransport := discoveryClientTransportHook
	discoveryClientTransportHook = multiNetDiscoveryTransport(t, map[string]string{
		"mesh.example":  anchorA.target,
		"mesh2.example": anchorB.target,
	})
	t.Cleanup(func() { discoveryClientTransportHook = oldTransport })

	// ★ Receiver-side message evidence. The sender's "delivered" line is a
	// claim; the hook sees what actually arrived at the receiving join.
	var msgMu sync.Mutex
	var arrived []string
	oldMsgHook := inboundMessageHook
	inboundMessageHook = func(from identity.DeviceID, text string) {
		msgMu.Lock()
		arrived = append(arrived, fmt.Sprintf("%s|%s", from, text))
		msgMu.Unlock()
	}
	t.Cleanup(func() { inboundMessageHook = oldMsgHook })

	// ★ Join lifetime plumbing. Every join in this test (the two member
	// machines and the multi-network process) is resident; the hook hands
	// each its own context so a phase can be ended without the others.
	var lifeMu sync.Mutex
	var lifeCancels []context.CancelFunc
	var joinDones []*joinRun
	oldLife := joinLifetimeHook
	joinLifetimeHook = func() (context.Context, context.CancelFunc) {
		ctx, cancel := context.WithCancel(context.Background())
		lifeMu.Lock()
		lifeCancels = append(lifeCancels, cancel)
		lifeMu.Unlock()
		return ctx, cancel
	}
	goJoin := func(args []string) *joinRun {
		run := &joinRun{done: make(chan struct{})}
		lifeMu.Lock()
		joinDones = append(joinDones, run)
		lifeMu.Unlock()
		go func() {
			run.err = Run(args)
			close(run.done)
		}()
		return run
	}
	stopAllJoins := func() {
		lifeMu.Lock()
		cancels := append([]context.CancelFunc(nil), lifeCancels...)
		lifeCancels = nil
		lifeMu.Unlock()
		for _, cancel := range cancels {
			cancel()
		}
	}
	t.Cleanup(func() {
		joinLifetimeHook = oldLife
		stopAllJoins()
		lifeMu.Lock()
		dones := append([]*joinRun(nil), joinDones...)
		joinDones = nil
		lifeMu.Unlock()
		// The budget starts here, at the drain, and no join's lifetime is
		// cancelled later than this point: the ones the test body stopped
		// were cancelled earlier and have had longer, the rest are
		// cancelled by the stopAllJoins right above. Every join this test
		// started is in dones — the member machines, whose result the body
		// never takes, and the multi-network joins, whose result it does.
		drainBudget := 20 * time.Second
		deadline := time.Now().Add(drainBudget)
		for i, run := range dones {
			select {
			case <-run.done:
			case <-time.After(time.Until(deadline)):
				// A join that outlives its cancelled lifetime outlives the
				// fixtures too — the transport hook, the anchors, the state
				// directories. Walking away here without a word hid exactly
				// that: the test passed with a member still running behind it.
				t.Errorf("drain: join %d of %d did not return within %s of its "+
					"lifetime being cancelled", i+1, len(dones), drainBudget)
				return
			}
		}
	})

	// waitFor polls cond until it holds; a join named in failOn that ENDS
	// early aborts the wait with its error instead of burning the budget.
	waitFor := func(what string, budget time.Duration, failOn []*joinRun, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(budget)
		for time.Now().Before(deadline) {
			for _, run := range failOn {
				if ended, err := run.outcome(); ended {
					t.Fatalf("%s: a join ended early: %v", what, err)
				}
			}
			if cond() {
				return
			}
			time.Sleep(150 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", what)
	}

	// --- The two member machines: one per network, each with a listener.
	startMember := func(anchor *multiNetAnchor) (string, identity.DeviceID) {
		t.Helper()
		dir := t.TempDir()
		dev, err := ensureDeviceIdentity(dir, multiNetPass)
		if err != nil {
			t.Fatal(err)
		}
		// The invite path needs no enrollment: the device is signed into
		// the roster here, so its first announce is already approved.
		cert, err := anchor.acc.IssueCert(dev, 24*time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if err := anchor.members.Add(*cert); err != nil {
			t.Fatal(err)
		}
		membersPath := filepath.Join(anchor.membersDir, "members.json")
		if err := anchor.members.SaveMembers(membersPath); err != nil {
			t.Fatal(err)
		}
		inv, err := discovery.EncodeInvite(discovery.Invite{
			AccountID:      anchor.acc.ID(),
			AccountPub:     anchor.acc.PublicKey(),
			DiscoveryAddrs: []string{anchor.logical},
			IssuedAt:       time.Now(),
		})
		if err != nil {
			t.Fatal(err)
		}
		goJoin([]string{"join", "--state", dir, "--device-passphrase", multiNetPass,
			"--listen", "127.0.0.1:0", "--endpoint", "127.0.0.1:0", "--timeout", "60s", inv})
		return dir, dev.ID()
	}
	m2aDir, m2a := startMember(anchorA)
	m2bDir, m2b := startMember(anchorB)

	// --- THE multi-network process: one join, two networks, one process.
	root := t.TempDir()
	credFileB := filepath.Join(t.TempDir(), "netb.cred")
	if err := os.WriteFile(credFileB, []byte(anchorB.credStr), 0o600); err != nil {
		t.Fatal(err)
	}
	xJoin := goJoin([]string{
		"join", "--state", root, "--device-passphrase", multiNetPass,
		"--network", "a=" + anchorA.credStr,
		"--network", "b=@" + credFileB,
	})

	groupDir := func(name string) string { return filepath.Join(root, "groups", name) }
	groupDeviceID := func(name string) identity.DeviceID {
		t.Helper()
		dev, err := identity.LoadDevice(identity.IdentityPath(groupDir(name), identity.DeviceFileName), multiNetPass)
		if err != nil {
			t.Fatalf("the %s group's device identity is unreadable: %v", name, err)
		}
		return dev.ID()
	}

	waitFor("the two group identities to be created", 30*time.Second,
		[]*joinRun{xJoin}, func() bool {
			_, errA := os.Stat(filepath.Join(groupDir("a"), "device.json"))
			_, errB := os.Stat(filepath.Join(groupDir("b"), "device.json"))
			return errA == nil && errB == nil
		})
	xa := groupDeviceID("a")
	xb := groupDeviceID("b")
	if xa == xb {
		t.Fatalf("both groups minted the SAME device identity (%s); one machine must hold one key per network", xa)
	}

	waitFor("both networks' views to carry two online members", 120*time.Second,
		[]*joinRun{xJoin}, func() bool {
			doc, err := runStatusMultiJSON(t, root)
			if err != nil {
				return false
			}
			if len(doc.Networks) != 2 {
				return false
			}
			for _, n := range doc.Networks {
				if n.Error != "" || n.Online != 2 || len(n.Members) != 2 {
					return false
				}
			}
			return true
		})

	// --- MH-1: the state layout is per-network, and nothing crosses.
	if _, err := os.Stat(filepath.Join(root, "discovery.json")); err == nil {
		t.Fatalf("the multi-network join wrote %s: multi-network state must live under groups/, not the old single-network layout",
			filepath.Join(root, "discovery.json"))
	}
	for _, want := range []struct {
		name     string
		addrHost string
	}{{"a", "mesh.example"}, {"b", "mesh2.example"}} {
		cfg, err := loadDiscoveryConfig(t, groupDir(want.name))
		if err != nil {
			t.Fatalf("group %s has no saved configuration: %v", want.name, err)
		}
		found := false
		for _, addr := range cfg.DiscoveryAddrs {
			if host, _, err := net.SplitHostPort(addr); err == nil && host == want.addrHost {
				found = true
			}
		}
		if !found {
			t.Fatalf("group %s's saved addresses %v do not name its own anchor host %s",
				want.name, cfg.DiscoveryAddrs, want.addrHost)
		}
	}

	// --- MH-1: the anchor rosters are disjoint, and each holds its own.
	if !anchorA.members.Contains(xa) || !anchorA.members.Contains(m2a) {
		t.Fatalf("network A's roster does not hold its own members (xa=%s m2a=%s)", xa, m2a)
	}
	if anchorA.members.Contains(xb) || anchorA.members.Contains(m2b) {
		t.Fatalf("network A's roster leaked network B identities (xb=%s m2b=%s)", xb, m2b)
	}
	if !anchorB.members.Contains(xb) || !anchorB.members.Contains(m2b) {
		t.Fatalf("network B's roster does not hold its own members (xb=%s m2b=%s)", xb, m2b)
	}
	if anchorB.members.Contains(xa) || anchorB.members.Contains(m2a) {
		t.Fatalf("network B's roster leaked network A identities (xa=%s m2a=%s)", xa, m2a)
	}

	// --- MH-3: the status report is split by network; each entry carries
	// its own account, view, members and THIS machine's identity for that
	// network.
	doc, err := runStatusMultiJSON(t, root)
	if err != nil {
		t.Fatalf("status --json on a two-network machine failed: %v", err)
	}
	if len(doc.Networks) != 2 {
		t.Fatalf("status --json reports %d networks, want 2 (a, b)", len(doc.Networks))
	}
	seen := map[string]bool{}
	for _, n := range doc.Networks {
		seen[n.Network] = true
		if n.Error != "" {
			t.Fatalf("network %s reports an error: %s", n.Network, n.Error)
		}
	}
	if !seen["a"] || !seen["b"] {
		t.Fatalf("status --json is missing a network (got %v)", seen)
	}
	for _, n := range doc.Networks {
		wantSelf, wantMember, wantAccount := xa, m2a, anchorA.acc.ID().String()
		foreign1, foreign2 := xb, m2b
		if n.Network == "b" {
			wantSelf, wantMember, wantAccount = xb, m2b, anchorB.acc.ID().String()
			foreign1, foreign2 = xa, m2a
		}
		if n.CurrentDevice != wantSelf.String() {
			t.Errorf("network %s reports current_device_id %s, want this machine's %s identity",
				n.Network, n.CurrentDevice, wantSelf)
		}
		if n.AccountID != wantAccount {
			t.Errorf("network %s reports account %s, want %s", n.Network, n.AccountID, wantAccount)
		}
		if !n.has(wantSelf.String()) || !n.has(wantMember.String()) {
			t.Errorf("network %s's members miss its own pair (want %s and %s)",
				n.Network, wantSelf, wantMember)
		}
		if n.has(foreign1.String()) || n.has(foreign2.String()) {
			t.Errorf("network %s's members contain foreign identities (%s / %s)",
				n.Network, foreign1, foreign2)
		}
		if !n.hasOnline(wantSelf.String()) || !n.hasOnline(wantMember.String()) {
			t.Errorf("network %s's online set misses its own members", n.Network)
		}
	}

	// --- Security line: cross-network dials are rejected with ErrAuth, the
	// same shape as dialing the wrong machine.
	//
	// Shape 1 — network A's own session: B's member is not even in its
	// view, so the resolver refuses to produce a key to pin (ErrAuth
	// before any packet leaves).
	actx, acancel := context.WithTimeout(context.Background(), 20*time.Second)
	sessA, err := openMeshSession(actx, groupDir("a"), multiNetPass, nil)
	if err != nil {
		t.Fatalf("network A session: %v", err)
	}
	m2bEps := func() []string {
		t.Helper()
		cfg, err := loadDiscoveryConfig(t, m2bDir)
		if err != nil {
			t.Fatalf("network B member's saved configuration: %v", err)
		}
		if len(cfg.Endpoints) == 0 {
			t.Fatal("network B member announced no endpoints; the cross-network dial test needs a real target address")
		}
		return cfg.Endpoints
	}()
	_, err = mesh.DialDirect(actx, mesh.DialConfig{
		Device:    sessA.dev,
		Resolver:  sessA.resolver,
		Target:    m2b,
		Endpoints: m2bEps,
	})
	acancel()
	if !errors.Is(err, mesh.ErrAuth) {
		t.Fatalf("dialing another network's member from network A's session: got %v, want ErrAuth", err)
	}

	// Shape 2 — the handshake itself. The dialer KNOWS m2b's public key
	// (a public member field), so the client-side pin passes; the
	// rejection must come from m2b's LISTENER, which pins the dialer's
	// certificate against network B's roster. That is the invariant: an
	// identity of network A never completes a network B handshake.
	m2bCert, ok := anchorB.members.Get(m2b)
	if !ok {
		t.Fatalf("network B's roster lost its member %s", m2b)
	}
	hctx, hcancel := context.WithTimeout(context.Background(), 30*time.Second)
	_, err = mesh.DialDirect(hctx, mesh.DialConfig{
		Device:    sessA.dev,
		Resolver:  staticKeyResolver{id: m2b, key: ed25519.PublicKey(m2bCert.Cert.DevicePub)},
		Target:    m2b,
		Endpoints: m2bEps,
		Kind:      mesh.KindPing,
	})
	hcancel()
	if !errors.Is(err, mesh.ErrAuth) {
		t.Fatalf("cross-network handshake with a resolvable target key: got %v, want ErrAuth (the listener must refuse a foreign identity)", err)
	}

	// --- MH-4: the outbound commands work against BOTH networks' members.
	for _, leg := range []struct {
		name   string
		target identity.DeviceID
	}{
		{"a", m2a},
		{"b", m2b},
	} {
		// ping
		pingOut := captureRunOK(t, "mesh ping (network "+leg.name+")", []string{
			"mesh", "ping", "--state", root, "--network", leg.name,
			"--device-passphrase", multiNetPass, "--count", "3", "--timeout", "45s",
			leg.target.String(),
		})
		if !strings.Contains(pingOut, "3/3 pings") {
			t.Fatalf("mesh ping on network %s did not get a full run: %s", leg.name, pingOut)
		}

		// msg — the receiver's join prints it live; the hook saw it arrive.
		text := fmt.Sprintf("hello-network-%s", leg.name)
		captureRunOK(t, "msg (network "+leg.name+")", []string{
			"msg", "--state", root, "--network", leg.name,
			"--device-passphrase", multiNetPass, "--text", text,
			leg.target.String(),
		})
		waitFor("the message to arrive at the network "+leg.name+" member", 15*time.Second,
			[]*joinRun{xJoin}, func() bool {
				msgMu.Lock()
				defer msgMu.Unlock()
				for _, m := range arrived {
					// The hook's `from` is the SENDER (this machine's
					// identity in that network); the text is unique per leg.
					if strings.Contains(m, text) {
						return true
					}
				}
				return false
			})

		// send-to — the receiver saves it into ITS inbox.
		payload := filepath.Join(t.TempDir(), "payload-"+leg.name+".txt")
		body := fmt.Sprintf("payload for network %s", leg.name)
		if err := os.WriteFile(payload, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		captureRunOK(t, "send-to (network "+leg.name+")", []string{
			"send-to", "--state", root, "--network", leg.name,
			"--device-passphrase", multiNetPass, "--file", payload,
			leg.target.String(),
		})

		// run
		runOut := captureRunOK(t, "run @info (network "+leg.name+")", []string{
			"run", "--state", root, "--network", leg.name,
			"--device-passphrase", multiNetPass, leg.target.String(), "@info",
		})
		if !strings.Contains(runOut, "hostname") || !strings.Contains(runOut, "version") {
			t.Fatalf("run @info on network %s printed an unexpected report: %s", leg.name, runOut)
		}

		// bench
		benchOut := captureRunOK(t, "bench (network "+leg.name+")", []string{
			"bench", "--state", root, "--network", leg.name,
			"--device-passphrase", multiNetPass, "--size", "1MB", "--timeout", "60s",
			leg.target.String(),
		})
		if !strings.Contains(benchOut, "throughput_each=") {
			t.Fatalf("bench on network %s printed no throughput: %s", leg.name, benchOut)
		}
	}

	// The sent files landed on the RECEIVING member machines, in their own
	// inboxes, with the sent bytes.
	for _, leg := range []struct {
		name string
		dir  string
	}{{"a", m2aDir}, {"b", m2bDir}} {
		saved := filepath.Join(leg.dir, "inbox", "payload-"+leg.name+".txt")
		blob, err := os.ReadFile(saved)
		if err != nil {
			t.Fatalf("the file sent over network %s never landed at %s: %v", leg.name, saved, err)
		}
		if string(blob) != fmt.Sprintf("payload for network %s", leg.name) {
			t.Fatalf("the file sent over network %s arrived corrupted: %q", leg.name, blob)
		}
	}

	// --- 退网 / 重连: the process leaves BOTH networks gracefully when its
	// lifetime ends, the memberships survive, and a bare join re-enters
	// both networks from the saved per-network configurations.
	stopAllJoins()
	select {
	case <-xJoin.done:
		if err := xJoin.err; err != nil {
			t.Fatalf("the multi-network join ended with an error on shutdown: %v", err)
		}
	case <-time.After(25 * time.Second):
		t.Fatal("the multi-network join did not end after its lifetime context was cancelled")
	}
	if !anchorA.members.Contains(xa) || !anchorB.members.Contains(xb) {
		t.Fatal("leaving the networks erased the memberships; leaving takes presence offline, never the roster entry")
	}

	xJoin2 := goJoin([]string{"join", "--state", root, "--device-passphrase", multiNetPass})
	waitFor("the bare rejoin to put this machine back online in BOTH networks", 120*time.Second,
		[]*joinRun{xJoin2}, func() bool {
			doc, err := runStatusMultiJSON(t, root)
			if err != nil {
				return false
			}
			if len(doc.Networks) != 2 {
				return false
			}
			for _, n := range doc.Networks {
				if n.Error != "" || !n.hasOnline(n.CurrentDevice) {
					return false
				}
			}
			return true
		})
	stopAllJoins()
	select {
	case <-xJoin2.done:
		if err := xJoin2.err; err != nil {
			t.Fatalf("the bare rejoin ended with an error on shutdown: %v", err)
		}
	case <-time.After(25 * time.Second):
		t.Fatal("the bare rejoin did not end after its lifetime context was cancelled")
	}
}
