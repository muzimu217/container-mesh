// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

// The run verbs' guard, end to end with the real binary: what a peer can
// and cannot read through `cmesh run @cat/@ls`, and what a --no-exec
// member answers. The red arm is the defect the 12-18 sweep registered
// (run verbs read arbitrary filesystem paths, --no-exec did not gate
// them); each refusal here sits next to a control that proves the same
// verb still works inside its fence, so a refusal can never be read as
// "run is broken here".

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// runFrom runs the real `cmesh run` from one member's state directory.
func runFrom(t *testing.T, fromDir string, target identity.DeviceID, verb string, args ...string) m4Result {
	t.Helper()
	argv := append([]string{"run", "--state", fromDir, "--device-passphrase", m4Pass,
		"--timeout", "30s", target.String(), verb}, args...)
	return m4Run(t, m4PrivateEnv(), argv...)
}

// runUntil runs the verb until it exits with wantCode, or the budget runs
// out — the same retry shape execUntil uses, because a member that just
// joined is not in the caller's verified view yet.
func runUntil(t *testing.T, what string, fromDir string, target identity.DeviceID, wantCode int, verb string, args ...string) m4Result {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	var last m4Result
	for {
		last = runFrom(t, fromDir, target, verb, args...)
		if last.ExitCode == wantCode {
			return last
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: the verb never exited %d.\nlast exit: %d\nstdout:\n%s\nstderr:\n%s",
				what, wantCode, last.ExitCode, last.Stdout, last.Stderr)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// seedShare creates the member's share root with one readable file and a
// symlink that escapes it, and returns the escape target's sentinel text.
func seedShare(t *testing.T, dir string) (inside, outside, secret string) {
	t.Helper()
	share := filepath.Join(dir, "share")
	if err := os.MkdirAll(share, 0o755); err != nil {
		t.Fatal(err)
	}
	inside = "share-root contents\n"
	if err := os.WriteFile(filepath.Join(share, "hello.txt"), []byte(inside), 0o644); err != nil {
		t.Fatal(err)
	}
	outside = "outside the share root\n"
	secret = filepath.Join(dir, "secret.txt")
	if err := os.WriteFile(secret, []byte(outside), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(share, "sneak")); err != nil {
		t.Fatal(err)
	}
	return inside, outside, secret
}

func TestRunCatIsFencedIntoTheShareRoot(t *testing.T) {
	n := startExecNet(t)
	_, dir, dev := chainCredJoin(t, false, n.cred, "--listen", "127.0.0.1:0")
	inside, outside, secret := seedShare(t, dir)

	// Control: a relative path inside the root reads fine.
	got := runUntil(t, "the in-root cat answered", dir, dev, 0, "@cat", "hello.txt")
	if !strings.Contains(got.Stdout, inside) {
		t.Fatalf("@cat inside the share root returned other content:\n%s", got.Stdout)
	}

	// An absolute path is refused — the old behavior read /etc/passwd.
	got = runUntil(t, "the absolute-path cat was refused", dir, dev, 1, "@cat", secret)
	if !strings.Contains(got.Stderr, "relative to the share root") {
		t.Fatalf("@cat of an absolute path was not refused with the reason:\n%s", got.Stderr)
	}
	if strings.Contains(got.Stdout, outside) {
		t.Fatalf("@cat of an absolute path LEAKED the outside file:\n%s", got.Stdout)
	}

	// A symlink planted in the root that points out is refused too.
	got = runUntil(t, "the escaping symlink cat was refused", dir, dev, 1, "@cat", "sneak")
	if !strings.Contains(got.Stderr, "escapes the share root") {
		t.Fatalf("@cat through an escaping symlink was not refused with the reason:\n%s", got.Stderr)
	}

	// A directory is refused too, and the refusal says why. @cat of one
	// used to exit 0 and print nothing: the open succeeds, the read fails
	// with EISDIR, the loop dropped that error and the exit frame said
	// success — the same answer an empty file gives. The fence itself is
	// in (the IsRegular refusal in internal/mesh/exec.go); what this block
	// adds is the process-level view of it, and the refusal's shape. The
	// red arm is that refusal switched off.
	sub := filepath.Join(dir, "share", "docs")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "inner.txt"), []byte("inside the directory\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	shareRoot, err := filepath.EvalSymlinks(filepath.Join(dir, "share"))
	if err != nil {
		t.Fatal(err)
	}
	// A subdirectory, then the share root itself.
	for _, asked := range []string{"docs", "."} {
		got = runUntil(t, "the directory cat was refused: "+asked, dir, dev, 1, "@cat", asked)
		refusal := ""
		for _, l := range strings.Split(got.Stderr, "\n") {
			if strings.Contains(l, "is not a regular file") {
				refusal = l
				break
			}
		}
		if refusal == "" {
			t.Fatalf("@cat %s (a directory) was not refused with the reason:\n%s", asked, got.Stderr)
		}
		if !strings.Contains(refusal, asked+" is not a regular file") {
			t.Fatalf("@cat %s (a directory) was refused without naming the path that was asked for:\n%s",
				asked, refusal)
		}
		// The refusal is the whole answer. Nothing on stdout, and no
		// entry name or file content anywhere — a listing is @ls's
		// answer, never a refusal's.
		if got.Stdout != "" {
			t.Fatalf("@cat %s (a directory) wrote to stdout:\n%s", asked, got.Stdout)
		}
		if out := got.Stdout + got.Stderr; strings.Contains(out, "inner.txt") || strings.Contains(out, "hello.txt") ||
			strings.Contains(out, "inside the directory") {
			t.Fatalf("@cat %s (a directory) leaked what is in it:\n%s", asked, out)
		}
		// And the reason names the path as asked and no other: not one
		// path separator in it, so not the member's own path to its
		// share root, resolved or not.
		if strings.ContainsAny(refusal, "/\\") {
			t.Fatalf("@cat %s (a directory) named a path of the member's own instead of the one asked for "+
				"(its share root is %s):\n%s", asked, shareRoot, refusal)
		}
	}

	// The directory is not out of reach: listing it is @ls's job. The
	// refusal above is @cat's, not the fence's.
	got = runUntil(t, "the in-root directory ls answered", dir, dev, 0, "@ls", "docs")
	if !strings.Contains(got.Stdout, "inner.txt") {
		t.Fatalf("@ls of a directory inside the share root did not list inner.txt:\n%s", got.Stdout)
	}

	// @ls fences the same way: the root itself lists, escapes refuse.
	got = runUntil(t, "the in-root ls answered", dir, dev, 0, "@ls")
	if !strings.Contains(got.Stdout, "hello.txt") {
		t.Fatalf("@ls of the root did not list hello.txt:\n%s", got.Stdout)
	}
	_ = runUntil(t, "the escaping ls was refused", dir, dev, 1, "@ls", "..")
	_ = runUntil(t, "the absolute ls was refused", dir, dev, 1, "@ls", "/etc")
}

func TestRunIsRefusedByAMemberThatJoinedWithNoExec(t *testing.T) {
	n := startExecNet(t)
	_, dir, dev := chainCredJoin(t, false, n.cred, "--no-exec", "--listen", "127.0.0.1:0")
	seedShare(t, dir)

	got := runUntil(t, "the no-exec run was refused", dir, dev, 126, "@info")
	if !strings.Contains(got.Stdout+got.Stderr, "--no-exec") {
		t.Fatalf("the run refusal did not name --no-exec:\nstdout:\n%s\nstderr:\n%s", got.Stdout, got.Stderr)
	}
	// @cat is fenced twice over on this member: the refusal comes first.
	got = runUntil(t, "the no-exec cat was refused", dir, dev, 126, "@cat", "hello.txt")
	if strings.Contains(got.Stdout, "share-root contents") {
		t.Fatalf("a --no-exec member served @cat anyway:\n%s", got.Stdout)
	}
}
