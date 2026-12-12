// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package mesh

// Remote command execution over a REAL direct link: the real listener, the
// real TLS-pinned QUIC handshake, the real SendExec on the caller's side.
//
// The session tests (execcmd_test.go) prove the handler; these prove the
// transport around it — that the exit frame survives a real stream, that a
// refusal is the same answer when it travels, and that a caller going away is
// noticed on a real connection.

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// chanWriter hands each write to the test as it arrives.
type chanWriter struct{ ch chan []byte }

func (w *chanWriter) Write(p []byte) (int, error) {
	w.ch <- append([]byte(nil), p...)
	return len(p), nil
}

// execDialFromBob is the caller's dial config: bob asks aline for a session.
func execDialFromBob(f *directFixture, eps []string) DialConfig {
	return DialConfig{
		Device:           f.bob,
		Resolver:         MemberListAdapter{List: f.members},
		Target:           f.aline.ID(),
		Endpoints:        eps,
		HandshakeTimeout: 10 * time.Second,
	}
}

// startNoExecListener is aline's listener, started with exec off.
func startNoExecListener(t *testing.T, f *directFixture) *Listener {
	t.Helper()
	l, err := NewListener(context.Background(), ListenerConfig{
		Device:       f.aline,
		Members:      MemberListAdapter{List: f.members},
		Addrs:        []string{"127.0.0.1:0"},
		ExecDisabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)
	return l
}

// TestExecOverADirectLink: the whole round trip over a real link — output
// both ways, the exit code, and `established` fired once the request is out.
func TestExecOverADirectLink(t *testing.T) {
	helperMemberEnv(t, 7)
	f := newDirectFixture(t)
	l := startListener(t, f)
	var out, errb bytes.Buffer
	established := 0
	ctx, cancel := context.WithTimeout(context.Background(), execTestBudget)
	defer cancel()
	code, err := SendExec(ctx, execDialFromBob(f, l.BoundAddrs()), helperArgv("echo", "over the wire"), &out, &errb, func() { established++ })
	if err != nil {
		t.Fatalf("exec over a direct link: %v", err)
	}
	if code != 7 || out.String() != "out over the wire\n" || errb.String() != "err over the wire\n" {
		t.Fatalf("got code %d, stdout %q, stderr %q", code, out.String(), errb.String())
	}
	if established != 1 {
		t.Fatalf("`established` fired %d times, want once", established)
	}
}

// TestExecIsRefusedOverADirectLinkByANoExecMember: the session-level refusal
// is the same answer when it travels over a real link, and nothing runs.
func TestExecIsRefusedOverADirectLinkByANoExecMember(t *testing.T) {
	helperMemberEnv(t, 0)
	probe := filepath.Join(t.TempDir(), "probe")
	f := newDirectFixture(t)
	l := startNoExecListener(t, f)
	var out, errb bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), execTestBudget)
	defer cancel()
	code, err := SendExec(ctx, execDialFromBob(f, l.BoundAddrs()), helperArgv("touch", probe), &out, &errb, nil)
	if err != nil {
		t.Fatalf("a refusal is an answer, not a failed session: %v", err)
	}
	if code != execExitRefused || !strings.Contains(errb.String(), "--no-exec") || out.Len() != 0 {
		t.Fatalf("got code %d, stdout %q, stderr %q; want 126 and the flag on stderr", code, out.String(), errb.String())
	}
	if _, err := os.Stat(probe); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a no-exec member ran the program over a direct link (probe: %v)", err)
	}
}

// TestExecAnswerFromAMemberThatCannotExecNamesUpgrade: a member that takes
// the hello and closes the stream — a cmesh older than remote exec — gets an
// answer that says what happened and how to check. "Unexpected EOF" alone
// sends the operator looking for a network fault.
func TestExecAnswerFromAMemberThatCannotExecNamesUpgrade(t *testing.T) {
	code, err := readExecAnswer(identity.DeviceID("dev000000000001"), bufio.NewReader(strings.NewReader("")), nil, nil)
	if err == nil {
		t.Fatal("a session that closed without an answer was reported as a success")
	}
	if code != ExecExitUnreachable {
		t.Fatalf("a session that could not be run reported exit code %d, want %d", code, ExecExitUnreachable)
	}
	for _, want := range []string{"closed the session without answering", "cmesh run dev000000000001 @info"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the answer does not say %q:\n%v", want, err)
		}
	}
}

// TestExecAnswerThatIsCutShortIsNotAnExitCode: output that ends before the
// exit frame is an error, never a zero exit code read out of an empty frame.
func TestExecAnswerThatIsCutShortIsNotAnExitCode(t *testing.T) {
	var out bytes.Buffer
	// One stdout frame, then the stream ends.
	var stream bytes.Buffer
	if err := writeExecFrame(&stream, ExecTagOut, []byte("partial")); err != nil {
		t.Fatal(err)
	}
	code, err := readExecAnswer(identity.DeviceID("dev000000000001"), bufio.NewReader(&stream), &out, nil)
	if err == nil || !strings.Contains(err.Error(), "after 1 frame(s)") || code != ExecExitUnreachable {
		t.Fatalf("a cut-short answer returned code %d, %v; want %d and the error that counts the frames", code, err, ExecExitUnreachable)
	}
	if out.String() != "partial" {
		t.Fatalf("the output before the cut was dropped: %q", out.String())
	}
}
