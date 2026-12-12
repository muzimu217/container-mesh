// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package mesh

// Remote command execution over a REAL relay: alice asks, the trunk carries,
// bob serves. bob is a pure-outbound member here exactly as in the product —
// it joined the trunk and has no listener — so the ONLY way a command can
// reach it is the relayed session. That is the third place --no-exec has to
// hold (the other two are the two listeners).

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// newRelayExecFixture is the three nodes with the trunk's listener up.
func newRelayExecFixture(t *testing.T) *bigFileFixture {
	t.Helper()
	f := newBigFileFixture(t)
	f.startHub(t)
	return f
}

// joinBobForExec joins bob to the trunk and serves every relayed session
// with the REAL dispatch, under the listener config the test names.
func (f *bigFileFixture) joinBobForExec(t *testing.T, cfg ListenerConfig) {
	t.Helper()
	dialJoinUntilJoined(t, 45*time.Second, func() bool { return f.joiners.Count() > 0 }, RelayJoinConfig{
		Device:    f.bob,
		Resolver:  MemberListAdapter{List: f.members},
		Trunk:     f.hub.ID(),
		Endpoints: []string{f.hubAddr},
		OnSession: func(sess Session, requester identity.DeviceID, kind string) error {
			return ServeRelayedSession(kind, requester, sess, cfg)
		},
	})
}

// execFromAlice asks bob to run argv, through the trunk.
func (f *bigFileFixture) execFromAlice(ctx context.Context, argv []string, out, errw io.Writer, established func()) (int, error) {
	return SendExec(ctx, DialConfig{
		Device:   f.alice,
		Resolver: MemberListAdapter{List: f.members},
		Target:   f.bob.ID(),
		Picker:   f.relayOnlyPicker(),
	}, argv, out, errw, established)
}

// relayTestCtx bounds a relayed exec: it waits on three real handshakes.
func relayTestCtx(t *testing.T) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 60*time.Second)
}

// TestExecOverARelay: the whole round trip through a trunk — a member with
// no listener of its own is still a place a command can run.
func TestExecOverARelay(t *testing.T) {
	helperMemberEnv(t, 7)
	f := newRelayExecFixture(t)
	f.joinBobForExec(t, ListenerConfig{})
	var out, errb bytes.Buffer
	ctx, cancel := relayTestCtx(t)
	defer cancel()
	code, err := f.execFromAlice(ctx, helperArgv("echo", "through the trunk"), &out, &errb, nil)
	if err != nil {
		t.Fatalf("exec over a relay: %v", err)
	}
	if code != 7 || out.String() != "out through the trunk\n" || errb.String() != "err through the trunk\n" {
		t.Fatalf("got code %d, stdout %q, stderr %q", code, out.String(), errb.String())
	}
}

// TestExecIsRefusedOverARelayByANoExecMember: --no-exec reaches the relayed
// session too. The direct path has no way in (bob has no listener), so this
// can only pass through the config the trunk join serves with.
//
// ★ THE MUTATION THAT MAKES THIS RED. ★
//
// This is the mesh-level shape of the CLI's third site. In the CLI, drop
// `ExecDisabled: execDisabled` from joinRelayTrunk's ListenerConfig
// (internal/cli/discovery.go): a member joined with --no-exec AND
// --relay-trunk then runs every command that arrives through the trunk. The
// CLI guard TestExecIsRefusedOverATrunkByANoExecMember goes red there.
func TestExecIsRefusedOverARelayByANoExecMember(t *testing.T) {
	helperMemberEnv(t, 0)
	probe := filepath.Join(t.TempDir(), "probe")
	f := newRelayExecFixture(t)
	f.joinBobForExec(t, ListenerConfig{ExecDisabled: true})
	var out, errb bytes.Buffer
	ctx, cancel := relayTestCtx(t)
	defer cancel()
	code, err := f.execFromAlice(ctx, helperArgv("touch", probe), &out, &errb, nil)
	if err != nil {
		t.Fatalf("a refusal is an answer, not a failed session: %v", err)
	}
	if code != execExitRefused || !strings.Contains(errb.String(), "--no-exec") || out.Len() != 0 {
		t.Fatalf("got code %d, stdout %q, stderr %q; want 126 and the flag on stderr", code, out.String(), errb.String())
	}
	if _, err := os.Stat(probe); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a no-exec member ran the program that arrived through a trunk (probe: %v)", err)
	}
}
