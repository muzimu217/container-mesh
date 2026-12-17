package cli

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestGetOverATrunkServesTheShareRoot pins the share root on the TRUNK's
// serving path.
//
// THE DEFECT (580, external tester, 2/2 reproduced): the trunk's
// ListenerConfig carried no ShareRoot, so receiveGet saw an empty root and
// refused EVERY relayed pull with "this member shares no files (no
// --share-root configured)" — even a member joined with an explicit
// --share-root. The direct listener passed the root through; the trunk did
// not. The broken shape is the one the trunk exists for: a pure-outbound
// member (no --listen) whose only door is the trunk could not be pulled
// from at all, so the relay path of M5-27 was dead on arrival.
//
// THE FIX: joinRelayTrunk's config carries the same root the direct
// listener was given (join_cred/discovery pass getShareRoot; the
// multi-network groups use their own <state>/share).
//
// ★ THE MUTATION THAT MAKES THIS RED. ★
//
// In joinRelayTrunk (internal/cli/discovery.go), drop
// `ShareRoot: shareRoot` from the ListenerConfig: the pull is refused with
// the exact message the tester captured, and this test goes red on the
// rc=1 + message assertion below.
//
// The shape mirrors TestExecIsRefusedOverATrunkByANoExecMember: a real
// anchor + trunk, a resident serving member joined --relay-trunk (pure
// outbound, no --listen — the trunk is its only door), and a real `cmesh
// get` from a second member.
func TestGetOverATrunkServesTheShareRoot(t *testing.T) {
	n := startExecNet(t, "--relay-trunk")

	// The serving member: pure outbound, no listener, trunk only. Its
	// share root is the join's default <state>/share (no --share-root on
	// purpose: the DEFAULT must reach the trunk too, not just an explicit
	// flag).
	member, dev := n.execDialer(t, "--relay-trunk", n.addr, "--relay-trunk-id", n.dev.String())
	share := filepath.Join(member.dir, "share")
	if err := os.MkdirAll(share, 0o700); err != nil {
		t.Fatal(err)
	}
	payload := make([]byte, 64<<10)
	if _, err := rand.Read(payload); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(share, "trunkme.bin"), payload, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(payload)
	wantSum := hex.EncodeToString(sum[:])

	commander := n.execCommander(t)

	// The pull: the real `cmesh get`, until the serving member is in the
	// caller's verified view.
	deadline := time.Now().Add(90 * time.Second)
	var last m4Result
	for {
		out := filepath.Join(t.TempDir(), "trunkme.bin")
		last = m4Run(t, m4PrivateEnv(), "get", "--state", commander,
			"--device-passphrase", m4Pass, "--remote", "trunkme.bin",
			"--out", out, "--timeout", "45s", dev.String())
		if last.ExitCode == 0 {
			got, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			gotSum := sha256.Sum256(got)
			if hex.EncodeToString(gotSum[:]) != wantSum {
				t.Fatalf("the pulled bytes do not match the source (sha256 %s…)", hex.EncodeToString(gotSum[:])[:12])
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("a relayed get was refused on a member whose join named a trunk and whose share root exists.\n"+
				"last exit: %d\nstderr:\n%s\n\n"+
				"if the stderr says the member shares no files, the trunk's ListenerConfig lost its ShareRoot — "+
				"the exact 580 defect", last.ExitCode, last.Stderr)
		}
		time.Sleep(500 * time.Millisecond)
	}

	// The refusal message must never appear on the success path — it is
	// the signature of the defect coming back through a different door.
	if strings.Contains(last.Stderr, "shares no files") {
		t.Fatalf("the pull succeeded only after the source claimed to share no files: %q", last.Stderr)
	}
}
