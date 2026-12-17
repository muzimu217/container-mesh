package cli

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/credential"
	"github.com/muzimu217/container-mesh/internal/identity"
	"github.com/muzimu217/container-mesh/internal/relay"
)

// TestRenewalStopsWhenTheCredentialIsRevoked pins the renewal loop's
// second terminal state (M5-18 second slice).
//
// THE SHAPE. The renewal loop used to have exactly one terminal state —
// the credential's own expiry. Every other failure retried after 30 s.
// But an anchor's "credential X has been revoked; ask the owner for a
// new one" refusal is just as terminal: the owner turned the key off,
// and no amount of retrying changes that answer. The old loop hammered
// the anchor with the same refusal every 30 s for the rest of the
// process's life, one "certificate renewal failed ... will retry" line
// at a time, while the one sentence the operator needed — the credential
// is OFF, rejoin with a new one — never appeared.
//
// Now a revoked refusal stops the loop and names the rejoin command.
//
// ★ THE MUTATION THAT MAKES THIS RED. ★ Delete the
// `strings.Contains(err.Error(), "has been revoked")` branch in
// certRenewLoop: the loop never returns (the harness times out waiting
// for done) and the actionable line never prints.
func TestRenewalStopsWhenTheCredentialIsRevoked(t *testing.T) {
	acc, err := identity.GenerateAccount()
	if err != nil {
		t.Fatal(err)
	}
	srv := relay.New(relay.DefaultConfig())
	members := identity.NewMemberList(acc.ID())
	srv.EnableDiscovery(members)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	defer srv.StopDiscovery()

	cred, err := credential.Create(acc, []string{"mesh.example:1"}, time.Hour, 5, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	credStr, err := credential.Encode(cred)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := credential.Decode(credStr)
	if err != nil {
		t.Fatal(err)
	}

	membersPath := filepath.Join(t.TempDir(), "members.json")
	if err := members.SaveMembers(membersPath); err != nil {
		t.Fatal(err)
	}
	installEnrollHandler(srv, membersPath, members, acc.PublicKey())

	dir := t.TempDir()
	dev, err := ensureDeviceIdentity(dir, "test-pass")
	if err != nil {
		t.Fatal(err)
	}
	transport := testEnrollmentTransport(t, ts.URL)

	// First enrollment lands the delegation in the roster (a renewal is
	// what will be refused a moment later).
	if err := enrollWithCredentialUsing(context.Background(), parsed, dev, transport); err != nil {
		t.Fatalf("the first enrollment failed: %v", err)
	}

	// The owner turns the key off. RevokeCredential puts the id on the
	// revocation list without needing to kick anyone — the enroll handler
	// answers every later request with the revoked refusal.
	if _, err := members.RevokeCredential(parsed.Public.ID); err != nil {
		t.Fatal(err)
	}

	// The renewal loop, compressed. On the revoked refusal it must STOP —
	// return — instead of retrying until the test's budget dies.
	oldHook := certRenewIntervalHook
	certRenewIntervalHook = func(time.Duration) time.Duration { return 300 * time.Millisecond }
	defer func() { certRenewIntervalHook = oldHook }()

	stderr := newLiveStderr(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		certRenewLoop(ctx, parsed, dev, transport)
		close(done)
	}()

	deadline := time.Now().Add(20 * time.Second)
	select {
	case <-done:
		// The loop ended on the revoked refusal — the wanted shape.
	case <-time.After(deadline.Sub(time.Now())):
		cancel()
		t.Fatal("the renewal loop kept retrying after a REVOKED refusal: " +
			"the owner's off must be as terminal as an expired credential")
	}
	cancel()

	// The stop block races the pipe drain; waitFor gives the reader a
	// budget instead of reading a half-drained buffer.
	out := stderr.waitFor(t, "certificate renewal stopped", 5*time.Second)
	if !strings.Contains(out, "has been revoked") {
		t.Fatalf("the stop does not carry the anchor's refusal verbatim; stderr:\n%s", out)
	}
	if !strings.Contains(out, "cred-file") {
		t.Fatalf("the stop does not name the rejoin command; stderr:\n%s", out)
	}
}
