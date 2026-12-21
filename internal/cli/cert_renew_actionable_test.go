// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

// M5-18, second cut: a failed renewal says WHY, in the category the operator
// acts on, and names the command to run next; and a device that comes back
// from an outage longer than its certificate's validity gets the same
// rejoin command the 401 hint already carries.
//
// THE TWO GAPS THESE GUARDS CLOSE.
//
//   - "certificate renewal failed (%v); will retry" was the whole of what a
//     member printed for every failure that was neither an expired nor a
//     revoked credential. The raw error names an address or quotes the
//     node's sentence; it does not say whether the device should wait for
//     the node or call the owner, and it never said what to run.
//
//   - fc694f1 gates its 401 hint on JOINED — c.Joined() in the announce
//     loop. That is the right gate for a device that falls out while its
//     process is up, and the wrong one for the outage the hint describes: a
//     device offline longer than its certificate's validity comes back in a
//     FRESH process, where Joined() stays false for good (a lapsed
//     certificate is dropped from every view the node pushes). The process
//     that most needs the hint was the one that never printed it.

import (
	"context"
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
	"github.com/muzimu217/container-mesh/internal/identity"
	"github.com/muzimu217/container-mesh/internal/relay"
	"github.com/muzimu217/container-mesh/internal/wsconn"
)

const renewPass = "renew-guard-pass"

// renewRejoin is the command shape every cause must hand over. It is typed
// out here on purpose: the guard pins the VALUE, so a change to the shape in
// the product — another flag, another order — is red here instead of being
// quietly re-derived from the product's own constant.
const renewRejoin = "cmesh join --state <dir> --cred-file <credential>"

// ---------------------------------------------------------------------------
// Fixtures. They are this file's own on purpose: startMultiNetAnchor and
// roundTripFunc live in files this change must not touch, and a guard that
// borrows another change's symbols turns red for reasons that are not its
// own.
// ---------------------------------------------------------------------------

// renewRoundTrip is a transport the tests shape by hand.
type renewRoundTrip func(*http.Request) (*http.Response, error)

func (f renewRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// renewRouteTransport routes a logical discovery host to a loopback anchor,
// for the HTTP register and the members stream alike. Production keeps its
// egress policy; a test that opts into a loopback anchor has to drop it.
func renewRouteTransport(t *testing.T, routes map[string]string) discoveryClientTransport {
	t.Helper()
	base := http.DefaultTransport
	return discoveryClientTransport{
		httpClient: &http.Client{Transport: renewRoundTrip(func(r *http.Request) (*http.Response, error) {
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

// renewAnchor is one loopback discovery anchor with its own account, roster
// and enrollment endpoint — one NETWORK for these guards.
type renewAnchor struct {
	members *identity.MemberList
	target  string // 127.0.0.1:port, where the logical host is routed
	cred    *credential.Credential
	credStr string
}

// newRenewAnchor starts an anchor. issuer signs the fixture credential;
// verifier is the account whose key the enrollment endpoint trusts — the
// same account for a healthy anchor, another one for an anchor that
// refuses every credential as "rejected". Nil means a fresh account.
func newRenewAnchor(t *testing.T, issuer, verifier *identity.Account, maxDevices int) *renewAnchor {
	t.Helper()
	return newRenewAnchorHosted(t, issuer, verifier, maxDevices, "mesh.example")
}

// newRenewAnchorHosted is newRenewAnchor under a different logical
// discovery hostname: the fixture credential carries `host` instead of
// mesh.example. The hostname is what renewRouteTransport routes by, so a
// guard that joins TWO networks in one process needs two names to tell its
// anchors apart.
func newRenewAnchorHosted(t *testing.T, issuer, verifier *identity.Account, maxDevices int, host string) *renewAnchor {
	t.Helper()
	var err error
	if issuer == nil {
		if issuer, err = identity.GenerateAccount(); err != nil {
			t.Fatal(err)
		}
	}
	if verifier == nil {
		verifier = issuer
	}
	members := identity.NewMemberList(issuer.ID())
	srv := relay.New(relay.DefaultConfig())
	srv.EnableDiscovery(members)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	t.Cleanup(srv.StopDiscovery)

	membersPath := filepath.Join(t.TempDir(), "members.json")
	if err := members.SaveMembers(membersPath); err != nil {
		t.Fatal(err)
	}
	installEnrollHandler(srv, membersPath, members, verifier.PublicKey())

	_, port, err := net.SplitHostPort(ts.Listener.Addr().String())
	if err != nil {
		t.Fatalf("cannot read the anchor's port: %v", err)
	}
	// logical is what the fixture credential carries: host:port.
	logical := net.JoinHostPort(host, port)
	anchor := &renewAnchor{members: members, target: net.JoinHostPort("127.0.0.1", port)}
	cred, err := credential.Create(issuer, []string{logical}, time.Hour, maxDevices, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	anchor.cred = cred
	if anchor.credStr, err = credential.Encode(cred); err != nil {
		t.Fatal(err)
	}
	return anchor
}

// transport routes the credential's logical discovery host to this anchor.
func (a *renewAnchor) transport(t *testing.T) http.RoundTripper {
	t.Helper()
	return renewRouteTransport(t, map[string]string{"mesh.example": a.target}).httpClient.Transport
}

// renewIssue issues a fixture credential and returns it the way the product
// holds one: decoded from the string, not the Create result.
func renewIssue(t *testing.T, ttl time.Duration, issuedAt time.Time) (*credential.Credential, string) {
	t.Helper()
	acc, err := identity.GenerateAccount()
	if err != nil {
		t.Fatal(err)
	}
	cred, err := credential.Create(acc, []string{"mesh.example:1"}, ttl, 5, issuedAt)
	if err != nil {
		t.Fatal(err)
	}
	credStr, err := credential.Encode(cred)
	if err != nil {
		t.Fatal(err)
	}
	return renewCredential(t, credStr), credStr
}

func renewCredential(t *testing.T, credStr string) *credential.Credential {
	t.Helper()
	parsed, err := credential.Decode(credStr)
	if err != nil {
		t.Fatalf("the fixture credential does not decode: %v", err)
	}
	return parsed
}

func renewDevice(t *testing.T) *identity.Device {
	t.Helper()
	dev, err := ensureDeviceIdentity(t.TempDir(), renewPass)
	if err != nil {
		t.Fatalf("could not create the device identity: %v", err)
	}
	return dev
}

// renewSavedEntry is the saved configuration's record of how the device
// joined a state directory's default network.
func renewSavedEntry(t *testing.T, dir string) string {
	t.Helper()
	blob, err := os.ReadFile(filepath.Join(dir, "discovery.json"))
	if err != nil {
		t.Fatalf("the state directory holds no saved join configuration: %v", err)
	}
	var cfg discoveryConfig
	if err := json.Unmarshal(blob, &cfg); err != nil {
		t.Fatalf("the saved join configuration does not parse: %v", err)
	}
	return cfg.Invite
}

// renewAssertNoCredential fails when the output carries the credential, in
// whole or in its secret half. The failure says so without repeating it.
func renewAssertNoCredential(t *testing.T, out, credStr string) {
	t.Helper()
	secret := credStr[strings.LastIndex(credStr, ".")+1:]
	if strings.Contains(out, credStr) || (secret != "" && strings.Contains(out, secret)) {
		t.Fatal("the output carries the credential: the advice names the shape of a command, never the credential itself")
	}
}

// ---------------------------------------------------------------------------
// THE ADVICE TEXT, BY CAUSE.
// ---------------------------------------------------------------------------

// TestRenewalFailureAdviceNamesTheCauseAndTheCommand pins the advice per
// cause: the category the line names, the command it hands over, and —
// because the categories are what make the advice worth reading — the OTHER
// categories' words it must not say. An unreachable node is not the owner's
// to fix, and a refusal is not cured by cmesh doctor.
func TestRenewalFailureAdviceNamesTheCauseAndTheCommand(t *testing.T) {
	tests := []struct {
		name    string
		err     error
		want    []string
		notWant []string
	}{
		{
			name: "no node answered",
			err: fmt.Errorf("%w: %w", errEnrollUnreachable,
				errors.New("mesh.example:4500: dial tcp 203.0.113.7:4500: connect: connection refused")),
			want:    []string{"cause: the discovery node did not answer", "cmesh doctor", renewRejoin},
			notWant: []string{"account owner"},
		},
		{
			name: "the node said no: the quota is full",
			err: fmt.Errorf("%w: %s", errEnrollRefused,
				"credential quota exhausted: 3 of 3 devices already joined with it"),
			want:    []string{"cause: the credential's device quota is full", "cmesh cred create --disc host:port --max-devices <count>", renewRejoin},
			notWant: []string{"cmesh doctor"},
		},
		{
			name: "the node said no: anything else",
			err: fmt.Errorf("%w: %s", errEnrollRefused,
				"credential rejected: identity: delegation is for account a, not b"),
			want:    []string{"cause: the discovery node refused the renewal: credential rejected:", "account owner's to fix", renewRejoin},
			notWant: []string{"cmesh doctor"},
		},
		{
			name:    "a failure with no category yet",
			err:     errors.New("not an enrollment error at all"),
			want:    []string{"cannot classify", renewRejoin},
			notWant: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := certRenewFailureAdvice(tt.err)
			for _, want := range tt.want {
				if !strings.Contains(got, want) {
					t.Fatalf("the advice is missing %q:\n%s", want, got)
				}
			}
			for _, banned := range tt.notWant {
				if strings.Contains(got, banned) {
					t.Fatalf("the advice for this cause must not say %q — that is another cause's next step:\n%s", banned, got)
				}
			}
		})
	}
}

// ---------------------------------------------------------------------------
// THE LOOP PRINTS IT — each cause produced the way the product meets it.
// ---------------------------------------------------------------------------

// renewFixture is what the renewal loop runs with, the cause already in
// place.
type renewFixture struct {
	cred      *credential.Credential
	credStr   string
	dev       *identity.Device
	transport http.RoundTripper
}

// TestTheRenewalLoopPrintsTheAdviceForItsCause runs certRenewLoop against
// each cause, produced the way the product meets it: a transport that
// cannot dial, a real anchor answering with its real refusal, a real
// revocation, a credential the clock has passed. What is pinned is the
// operator's side — the category the block names and the command it hands
// over — and that the credential is nowhere in it.
//
// ★ THE MUTATIONS THAT MAKE THIS RED. ★ Drop the advice from the
// "certificate renewal failed … will retry" print in certRenewLoop: the
// first three rows lose their cause and their command. Change the command
// shape in rejoinCommand: every row loses its last line. Return the plain
// fmt.Errorf("enrollment refused: %s", …) again in enrollWithCredentialUsing:
// the two refused rows fall into the unclassified cause.
func TestTheRenewalLoopPrintsTheAdviceForItsCause(t *testing.T) {
	tests := []struct {
		name     string
		setup    func(t *testing.T) renewFixture
		head     string
		terminal bool
		want     []string
	}{
		{
			name: "no node answered",
			setup: func(t *testing.T) renewFixture {
				cred, credStr := renewIssue(t, time.Hour, time.Now().UTC())
				transport := renewRoundTrip(func(*http.Request) (*http.Response, error) {
					return nil, errors.New("dial tcp 203.0.113.7:4500: connect: connection refused")
				})
				return renewFixture{cred: cred, credStr: credStr, dev: renewDevice(t), transport: transport}
			},
			head:     "certificate renewal failed (",
			terminal: false,
			want: []string{
				"cause: the discovery node did not answer",
				"stays a member until its current certificate lapses",
				"cmesh doctor",
				renewRejoin,
			},
		},
		{
			name: "the node said no: the quota is full",
			setup: func(t *testing.T) renewFixture {
				// Quota 1: one slot, and the device under test holds it.
				anchor := newRenewAnchor(t, nil, nil, 1)
				dev := renewDevice(t)
				parsed := renewCredential(t, anchor.credStr)
				transport := anchor.transport(t)
				ctx := context.Background()
				if err := enrollWithCredentialUsing(ctx, parsed, dev, transport); err != nil {
					t.Fatalf("the first enrollment failed: %v", err)
				}
				// The anchor loses the device from its roster — a roster
				// restored from an older copy does exactly this — and
				// another device takes the freed slot. The device's next
				// renewal now counts as a NEW device on a full credential.
				if err := anchor.members.Remove(dev.ID()); err != nil {
					t.Fatal(err)
				}
				if err := enrollWithCredentialUsing(ctx, parsed, renewDevice(t), transport); err != nil {
					t.Fatalf("the other device could not take the freed slot: %v", err)
				}
				return renewFixture{cred: parsed, credStr: anchor.credStr, dev: dev, transport: transport}
			},
			head:     "certificate renewal failed (",
			terminal: false,
			want: []string{
				"cause: the credential's device quota is full",
				"cmesh cred create --disc host:port --max-devices <count>",
				renewRejoin,
			},
		},
		{
			name: "the node said no: anything else",
			setup: func(t *testing.T) renewFixture {
				// The anchor trusts ANOTHER account's key — it restarted
				// under one — so this credential fails on its signature.
				issuer, err := identity.GenerateAccount()
				if err != nil {
					t.Fatal(err)
				}
				verifier, err := identity.GenerateAccount()
				if err != nil {
					t.Fatal(err)
				}
				anchor := newRenewAnchor(t, issuer, verifier, 5)
				return renewFixture{
					cred:      renewCredential(t, anchor.credStr),
					credStr:   anchor.credStr,
					dev:       renewDevice(t),
					transport: anchor.transport(t),
				}
			},
			head:     "certificate renewal failed (",
			terminal: false,
			want: []string{
				"cause: the discovery node refused the renewal: credential rejected:",
				"account owner's to fix",
				renewRejoin,
			},
		},
		{
			name: "the owner revoked the credential",
			setup: func(t *testing.T) renewFixture {
				anchor := newRenewAnchor(t, nil, nil, 5)
				dev := renewDevice(t)
				parsed := renewCredential(t, anchor.credStr)
				transport := anchor.transport(t)
				if err := enrollWithCredentialUsing(context.Background(), parsed, dev, transport); err != nil {
					t.Fatalf("the first enrollment failed: %v", err)
				}
				// The owner turns the key off; the enroll handler refuses
				// every later request with the revoked refusal.
				if _, err := anchor.members.RevokeCredential(parsed.Public.ID); err != nil {
					t.Fatal(err)
				}
				return renewFixture{cred: parsed, credStr: anchor.credStr, dev: dev, transport: transport}
			},
			head:     "certificate renewal stopped: ",
			terminal: true,
			want: []string{
				"revoked by the owner",
				"To rejoin with a NEW credential",
				renewRejoin,
			},
		},
		{
			name: "the credential expired",
			setup: func(t *testing.T) renewFixture {
				// Issued two hours ago for one hour: the clock has passed
				// it. No anchor is involved — the loop never gets to ask.
				cred, credStr := renewIssue(t, time.Hour, time.Now().UTC().Add(-2*time.Hour))
				return renewFixture{cred: cred, credStr: credStr, dev: renewDevice(t), transport: nil}
			},
			head:     "credential expired at ",
			terminal: true,
			want: []string{
				"membership ends when its certificate lapses",
				"To rejoin with a NEW credential",
				renewRejoin,
			},
		},
	}

	oldHook := certRenewIntervalHook
	certRenewIntervalHook = func(time.Duration) time.Duration { return 200 * time.Millisecond }
	defer func() { certRenewIntervalHook = oldHook }()

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := tt.setup(t)
			stderr := newLiveStderr(t)
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() {
				certRenewLoop(ctx, fx.cred, fx.dev, fx.transport)
				close(done)
			}()
			// Registered after the capture, so it runs before the capture's
			// own cleanup (cleanups are last-in, first-out): the loop has
			// returned before os.Stderr is restored underneath it.
			t.Cleanup(func() {
				cancel()
				select {
				case <-done:
				case <-time.After(10 * time.Second):
					t.Error("the renewal loop did not stop")
				}
			})

			// The command line is the LAST line of every block: once it is
			// in the capture, the whole block has been written.
			if out := stderr.waitFor(t, "    "+renewRejoin, 15*time.Second); out == "" {
				t.Fatalf("the renewal loop never printed the rejoin command; stderr:\n%s", stderr.String())
			}
			if tt.terminal {
				select {
				case <-done:
				case <-time.After(10 * time.Second):
					t.Fatal("the loop kept running after a cause that cannot be retried")
				}
			} else {
				select {
				case <-done:
					t.Fatal("the loop gave up instead of retrying a failure the device can outlive")
				default:
				}
				cancel()
				select {
				case <-done:
				case <-time.After(10 * time.Second):
					t.Fatal("the renewal loop did not stop when its context ended")
				}
			}

			out := stderr.String()
			if !strings.Contains(out, tt.head) {
				t.Fatalf("the block does not open with %q; stderr:\n%s", tt.head, out)
			}
			for _, want := range tt.want {
				if !strings.Contains(out, want) {
					t.Fatalf("the renewal output is missing %q; stderr:\n%s", want, out)
				}
			}
			renewAssertNoCredential(t, out, fx.credStr)
		})
	}
}

// ---------------------------------------------------------------------------
// WHICH DEVICES THE 401 HINT IS FOR.
// ---------------------------------------------------------------------------

// TestSavedJoinRecordSaysWhetherTheDeviceEnrolledWithACredential pins the
// truth table behind ClientConfig.JoinedBefore. Wrong one way, a device
// whose certificate lapsed offline restarts into 401s with no next step;
// wrong the other way, an invite device waiting for approval is told to
// fetch a credential it was never given.
//
// The saved entry is a literal in every row, not the product's constant:
// the marker's VALUE is what has been on disk since the first credential
// join, and a guard that read it back from credentialMarker would follow a
// rename into green while every existing state directory said otherwise.
func TestSavedJoinRecordSaysWhetherTheDeviceEnrolledWithACredential(t *testing.T) {
	tests := []struct {
		name       string
		network    string
		savedEntry string
		want       bool
	}{
		{
			name:       "a named network joins by credential only",
			network:    "beta",
			savedEntry: "",
			want:       true,
		},
		{
			name:       "the default network carries the credential marker",
			network:    "default",
			savedEntry: "credential",
			want:       true,
		},
		{
			name:       "a file from before the scrub still holds the credential itself",
			network:    "default",
			savedEntry: "cmesh1.not-a-real-public-half.not-a-real-secret-half",
			want:       true,
		},
		{
			name:       "the default network joined through an invite",
			network:    "default",
			savedEntry: "cmesh://join?account=abc&disc=mesh.example%3A4500",
			want:       false,
		},
		{
			name:       "the default network with nothing recorded",
			network:    "default",
			savedEntry: "",
			want:       false,
		},
		{
			name:       "an unnamed network is the default one",
			network:    "",
			savedEntry: "credential",
			want:       true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := joinedByCredentialRecord(tt.network, tt.savedEntry); got != tt.want {
				t.Fatalf("joinedByCredentialRecord(%q, %q) = %v, want %v", tt.network, tt.savedEntry, got, tt.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// THE OUTAGE, END TO END: a bare re-entry after the certificate lapsed.
// ---------------------------------------------------------------------------

// renewJoin is one resident join started in-process.
type renewJoin struct {
	done chan struct{}
	err  error // set before done closes
}

// renewJoins hands every join the test starts a lifetime of its own, so a
// phase can be ended without a signal reaching the whole test binary.
type renewJoins struct {
	mu      sync.Mutex
	cancels []context.CancelFunc
	runs    []*renewJoin
}

func useRenewJoins(t *testing.T) *renewJoins {
	t.Helper()
	j := &renewJoins{}
	oldLife := joinLifetimeHook
	joinLifetimeHook = func() (context.Context, context.CancelFunc) {
		ctx, cancel := context.WithCancel(context.Background())
		j.mu.Lock()
		j.cancels = append(j.cancels, cancel)
		j.mu.Unlock()
		return ctx, cancel
	}
	t.Cleanup(func() {
		joinLifetimeHook = oldLife
		j.stop(t)
	})
	return j
}

func (j *renewJoins) start(args []string) *renewJoin {
	run := &renewJoin{done: make(chan struct{})}
	j.mu.Lock()
	j.runs = append(j.runs, run)
	j.mu.Unlock()
	go func() {
		run.err = Run(args)
		close(run.done)
	}()
	return run
}

// stop ends every join still running and waits for each to return. A join
// that ended with an error fails the test: none of these joins has a
// reason to.
func (j *renewJoins) stop(t *testing.T) {
	t.Helper()
	j.mu.Lock()
	cancels := append([]context.CancelFunc(nil), j.cancels...)
	runs := append([]*renewJoin(nil), j.runs...)
	j.cancels, j.runs = nil, nil
	j.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	deadline := time.Now().Add(30 * time.Second)
	for _, run := range runs {
		select {
		case <-run.done:
		case <-time.After(time.Until(deadline)):
			t.Fatal("a join did not return after its lifetime ended")
		}
		if run.err != nil {
			t.Fatalf("the join returned an error: %v", run.err)
		}
	}
}

// renewWaitFor polls cond until it holds; a join that ends first aborts the
// wait with its error instead of burning the budget.
func renewWaitFor(t *testing.T, what string, budget time.Duration, run *renewJoin, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(budget)
	for time.Now().Before(deadline) {
		select {
		case <-run.done:
			t.Fatalf("%s: the join ended early: %v", what, run.err)
		default:
		}
		if cond() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// TestBareReentryAfterALapsedCertificateNamesTheRejoinCommand is the outage
// end to end, on the files the real join wrote.
//
// A device joins with a credential, goes offline for two days against a
// 24 h certificate, and its member process is started again WITHOUT one
// (`cmesh join --state <dir>`). The renewal loop only runs while the
// process is up, so nothing renewed, and the anchor now answers every
// heartbeat with 401. This process is the one that needs the rejoin command
// — and it used to print nothing but "announce failed" lines, because it
// had never been joined itself.
//
// ★ THE MUTATIONS THAT MAKE THIS RED. ★ Pass c.Joined() alone to
// NotAMemberHint in internal/discovery/client.go (drop || c.cfg.JoinedBefore):
// the hint is gated off again and the wait times out. Pass false for
// JoinedBefore in runJoinNetworkGroup: same. Write the saved configuration
// back without its Invite (Invite: ""): the hint still prints on THIS
// re-entry and the record is gone, which the last check catches — the next
// restart would be back to a silent 401.
func TestBareReentryAfterALapsedCertificateNamesTheRejoinCommand(t *testing.T) {
	// The capture comes first, so it is released LAST (cleanups are
	// last-in, first-out) — after the joins have stopped and the transport
	// hook is back. The hook is installed before any join exists and
	// restored only after the last one is gone.
	stderr := newLiveStderr(t)
	anchor := newRenewAnchor(t, nil, nil, 5)
	oldTransport := discoveryClientTransportHook
	discoveryClientTransportHook = renewRouteTransport(t, map[string]string{"mesh.example": anchor.target})
	t.Cleanup(func() { discoveryClientTransportHook = oldTransport })
	joins := useRenewJoins(t)

	// --- The join, for real: `cmesh join --cred` writes the state a member
	// keeps. The identity is created first so the device ID is known.
	root := t.TempDir()
	dev, err := ensureDeviceIdentity(root, renewPass)
	if err != nil {
		t.Fatalf("could not create the device identity: %v", err)
	}
	first := joins.start([]string{"join", "--state", root, "--device-passphrase", renewPass, "--cred", anchor.credStr})
	renewWaitFor(t, "the credential join to enrol the device", 30*time.Second, first,
		func() bool { return anchor.members.Contains(dev.ID()) })
	joins.stop(t)
	if got := renewSavedEntry(t, root); got != "credential" {
		t.Fatalf("the credential join did not record how it joined (saved entry %q): a re-entry could not tell a credential device from an invite one", got)
	}

	// --- The outage: two days offline against a 24 h certificate. The
	// renewal loop only runs while the process is up, so what the anchor
	// is left holding is exactly this — the same device key, a certificate
	// minted 48 h ago under the production TTL, lapsed for a day.
	lapsed, err := anchor.cred.MintCert(dev.PublicKey(), credential.DefaultCertTTL, time.Now().UTC().Add(-48*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err := anchor.members.Add(*lapsed); err != nil {
		t.Fatal(err)
	}

	// --- The return: the member process starts again with no credential.
	reentry := joins.start([]string{"join", "--state", root, "--device-passphrase", renewPass})
	out := stderr.waitFor(t, renewRejoin, 30*time.Second)
	if out == "" {
		// Two different failures share this timeout; say which one it is.
		select {
		case <-reentry.done:
			t.Fatalf("the bare re-entry ended on its own instead of staying a member process: %v", reentry.err)
		default:
		}
	}
	joins.stop(t)
	if out == "" {
		t.Fatalf("a bare re-entry after a lapsed certificate printed no rejoin command; stderr:\n%s", stderr.String())
	}
	// The same guidance fc694f1 wrote for a device that falls out mid-run:
	// the status, the rule, the command, and the promise about the key.
	for _, want := range []string{"401 not a member", "re-enroll with the SAME state directory", "the device key is kept", renewRejoin} {
		if !strings.Contains(out, want) {
			t.Fatalf("the re-entry's hint is missing %q; stderr:\n%s", want, out)
		}
	}
	renewAssertNoCredential(t, stderr.String(), anchor.credStr)

	// The re-entry writes the configuration back. It must keep the record
	// of how this device joined: erase it, and the NEXT restart reads an
	// unmarked file, stays silent again, and the fix holds for exactly one
	// restart.
	if got := renewSavedEntry(t, root); got != "credential" {
		t.Fatalf("the re-entry erased the record of how this device joined (saved entry %q): the next restart would be back to a silent 401", got)
	}
}

// TestBareReentryInAMultiNetworkJoinNamesTheRejoinCommand is the same outage
// as the guard above, on the spelling that guard never exercises: ONE
// process joining TWO networks, the default one by credential
// (`--network default=<credential>`), the other by name.
//
// The single-network `--cred` path and a lone `--network <name>=<credential>`
// take the legacy join, which writes the credential marker into the saved
// configuration. A MULTI-network join runs every network through
// runJoinNetworkGroup — and that path's entry branch used to save an EMPTY
// invite for the default network, because only the re-entry branch ever
// touched savedEntry there. The first bare restart of this shape re-entered
// a default network whose record said nothing, joinedByCredentialRecord
// answered false, and the 401 hint stayed gated off: the member sat in
// "announce failed" lines with the rejoin command one gate away.
//
// ★ THE MUTATION THAT MAKES THIS RED. ★ Drop `savedEntry = credentialMarker`
// from runJoinNetworkGroup's entry branch in internal/cli/joinnetwork.go:
// the saved configuration below keeps an empty invite, the re-entry's
// JoinedBefore goes false, and the wait for the hint times out.
//
// The named network needs no guarding here — joinedByCredentialRecord
// answers true for one BY CONSTRUCTION, before it reads any record — but it
// is half of the spelling, so it rides along: its enrollment proves the
// process really is the multi-network one, and its presence proves a
// healthy sibling does not keep the broken one from asking for help.
func TestBareReentryInAMultiNetworkJoinNamesTheRejoinCommand(t *testing.T) {
	// The capture comes first, so it is released LAST (cleanups are
	// last-in, first-out) — after the joins have stopped and the transport
	// hook is back. The hook is installed before any join exists and
	// restored only after the last one is gone.
	stderr := newLiveStderr(t)
	// Two networks, two anchors, two logical hostnames: the routes map has
	// to tell them apart, or every join lands on whichever anchor the map
	// collapsed them to.
	anchor := newRenewAnchorHosted(t, nil, nil, 5, "mesh.example")
	beta := newRenewAnchorHosted(t, nil, nil, 5, "beta.example")
	oldTransport := discoveryClientTransportHook
	discoveryClientTransportHook = renewRouteTransport(t, map[string]string{
		"mesh.example": anchor.target,
		"beta.example": beta.target,
	})
	t.Cleanup(func() { discoveryClientTransportHook = oldTransport })
	joins := useRenewJoins(t)

	// --- The join, for real: one process, two networks, each introduced by
	// its own credential. The identities exist BEFORE the join so the test
	// knows both device IDs: the default network's identity lives in the
	// state root, the named one in its groups/ subdirectory — and
	// ensureDeviceIdentity loads an identity it finds instead of minting a
	// fresh one.
	root := t.TempDir()
	dev, err := ensureDeviceIdentity(root, renewPass)
	if err != nil {
		t.Fatalf("could not create the device identity: %v", err)
	}
	betaDir := filepath.Join(root, "groups", "beta")
	betaDev, err := ensureDeviceIdentity(betaDir, renewPass)
	if err != nil {
		t.Fatalf("could not create beta's device identity: %v", err)
	}
	first := joins.start([]string{
		"join", "--state", root, "--device-passphrase", renewPass,
		"--network", "default=" + anchor.credStr,
		"--network", "beta=" + beta.credStr,
	})
	renewWaitFor(t, "the default network to enrol its device", 30*time.Second, first,
		func() bool { return anchor.members.Contains(dev.ID()) })
	renewWaitFor(t, "beta to enrol its device", 30*time.Second, first,
		func() bool { return beta.members.Contains(betaDev.ID()) })
	joins.stop(t)
	if got := renewSavedEntry(t, root); got != "credential" {
		t.Fatalf("the multi-network credential join did not record how it joined (saved entry %q): a bare re-entry could not tell a credential device from an invite one", got)
	}

	// --- The outage: the default network's device was offline for two days
	// against a 24 h certificate. Beta's device stays valid on purpose: the
	// healthy sibling must not be the point of the test, only the company.
	lapsed, err := anchor.cred.MintCert(dev.PublicKey(), credential.DefaultCertTTL, time.Now().UTC().Add(-48*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err := anchor.members.Add(*lapsed); err != nil {
		t.Fatal(err)
	}

	// --- The return: the member process starts again with no credential
	// and brings BOTH networks back (`cmesh join --state <dir>` re-enters
	// every saved network).
	reentry := joins.start([]string{"join", "--state", root, "--device-passphrase", renewPass})
	out := stderr.waitFor(t, renewRejoin, 30*time.Second)
	if out == "" {
		// Two different failures share this timeout; say which one it is.
		select {
		case <-reentry.done:
			t.Fatalf("the bare re-entry ended on its own instead of staying a member process: %v", reentry.err)
		default:
		}
	}
	joins.stop(t)
	if out == "" {
		t.Fatalf("a bare re-entry after a lapsed certificate printed no rejoin command; stderr:\n%s", stderr.String())
	}
	// The same guidance fc694f1 wrote for a device that falls out mid-run:
	// the status, the rule, the command, and the promise about the key.
	for _, want := range []string{"401 not a member", "re-enroll with the SAME state directory", "the device key is kept", renewRejoin} {
		if !strings.Contains(out, want) {
			t.Fatalf("the re-entry's hint is missing %q; stderr:\n%s", want, out)
		}
	}
	renewAssertNoCredential(t, stderr.String(), anchor.credStr)
	renewAssertNoCredential(t, stderr.String(), beta.credStr)

	// The re-entry writes both configurations back. The default network's
	// record must survive the write-back: erase it, and the NEXT restart
	// reads an unmarked file and is back to a silent 401.
	if got := renewSavedEntry(t, root); got != "credential" {
		t.Fatalf("the re-entry erased the record of how this device joined (saved entry %q): the next restart would be back to a silent 401", got)
	}
}
