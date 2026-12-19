// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package mesh

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// ★ M5-27 GUARDS: THE PULL MUST BE CONTAINED, RESUMABLE, AND VERIFIED.
//
// The design (M5-27-GET-RESUME.md §6) pins the behaviours this file
// drives. The security guards come FIRST because the pull direction
// reads the SOURCE's filesystem: containment (G1) and deny-by-default
// (G2) are what make a read primitive safe to expose at all.

// newGetSourceListener stands up a real listener whose share root is
// shareDir, returning the endpoints the puller dials.
func newGetSourceListener(t *testing.T, f *directFixture, shareDir string, got chan<- string) []string {
	t.Helper()
	l, err := NewListener(context.Background(), ListenerConfig{
		Device:    f.aline,
		Members:   MemberListAdapter{List: f.members},
		Addrs:     []string{"127.0.0.1:0"},
		ShareRoot: shareDir,
		OnGet: func(from identity.DeviceID, remotePath, verdict string) {
			if got != nil {
				got <- remotePath + " " + verdict
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)
	return l.BoundAddrs()
}

// pull drives SendGetFile the way the CLI does.
func pull(t *testing.T, f *directFixture, eps []string, remote, out string, force bool, timeout time.Duration) (GetResult, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return SendGetFile(ctx, DialConfig{
		Device:    f.bob,
		Resolver:  MemberListAdapter{List: f.members},
		Target:    f.aline.ID(),
		Endpoints: eps,
	}, remote, out, force)
}

// TestGetRefusesSymlinkEscape (G1): a link inside the share root that
// points outside it must not become a read. The containment resolves the
// WHOLE chain and refuses anything that lands off the root.
func TestGetRefusesSymlinkEscape(t *testing.T) {
	f := newDirectFixture(t)
	share := t.TempDir()
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("the secret outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(share, "innocent")); err != nil {
		t.Fatal(err)
	}
	eps := newGetSourceListener(t, f, share, nil)

	out := filepath.Join(t.TempDir(), "stolen")
	_, err := pull(t, f, eps, "innocent", out, false, 20*time.Second)
	if err == nil {
		t.Fatal("a symlink that escapes the share root was served")
	}
	if !strings.Contains(err.Error(), "escapes the share root") {
		t.Fatalf("the refusal does not name the containment: %v", err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("the escaped read left a file behind: %v", err)
	}
}

// TestGetRefusesAbsolutePathAndTraversal (G1's sibling): absolute paths
// and ../ climbs are refused before the filesystem is touched.
func TestGetRefusesAbsolutePathAndTraversal(t *testing.T) {
	for _, req := range []string{"/etc/passwd", "../../etc/passwd", "sub/../../escape"} {
		if _, err := resolveSharePath("get", t.TempDir(), req); err == nil {
			t.Fatalf("the request %q was accepted", req)
		}
	}
}

// TestGetRefusedWithoutShareRoot (G2): deny-by-default. A listener with
// no share root refuses every pull — and the proof it is load-bearing is
// a PROBE file in the source's own working directory: with the default
// removed (the mutation), a cwd-relative fallback would serve that probe
// to anyone who asks for its name.
func TestGetRefusedWithoutShareRoot(t *testing.T) {
	f := newDirectFixture(t)
	probe := fmt.Sprintf("get-default-deny-probe-%d", time.Now().UnixNano())
	if err := os.WriteFile(probe, []byte("the cwd probe"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(probe) })
	l, err := NewListener(context.Background(), ListenerConfig{
		Device:   f.aline,
		Members:  MemberListAdapter{List: f.members},
		Addrs:    []string{"127.0.0.1:0"},
		InboxDir: t.TempDir(),
		// no ShareRoot: the deny-by-default shape
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)

	out := filepath.Join(t.TempDir(), "out")
	_, err = pull(t, f, l.BoundAddrs(), probe, out, false, 20*time.Second)
	if err == nil {
		t.Fatalf("a pull against a listener with no share root SUCCEEDED and served the cwd probe %s", probe)
	}
	if !strings.Contains(err.Error(), "no --share-root configured") {
		t.Fatalf("the refusal does not say how to open a share root: %v", err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("the refused pull left a file behind: %v", err)
	}
}

// TestGetOffsetHandshakeServesExactlyTheTail (G3): the request's offset
// comes back as ServeFrom and the body is EXACTLY file[offset:].
func TestGetOffsetHandshakeServesExactlyTheTail(t *testing.T) {
	share := t.TempDir()
	body := []byte("0123456789abcdef")
	if err := os.WriteFile(filepath.Join(share, "tail.bin"), body, 0o600); err != nil {
		t.Fatal(err)
	}

	// Drive the source side directly: a request for offset 6 must answer
	// a manifest with ServeFrom=6 and a body of the LAST 10 bytes.
	h := aggSessionStreamLikePull(t, "tail.bin", 6)
	stream := &fileTestSession{}
	// The harness's input ends after the request line, so the session's
	// verdict read gets EOF — expected. What the test pins is the REPLY:
	// the manifest's fields and the body served from the offset.
	_ = receiveGet(identity.DeviceID("peer00000000000"),
		bufio.NewReader(bytes.NewReader(h)), stream,
		ListenerConfig{ShareRoot: share})
	reply := stream.String()
	if !strings.HasPrefix(reply, "{") {
		t.Fatalf("the reply does not open with the manifest: %q", reply)
	}
	var manifest PullManifest
	line := strings.SplitN(strings.TrimSpace(reply), "\n", 2)[0]
	if err := json.Unmarshal([]byte(line), &manifest); err != nil {
		t.Fatalf("the manifest is not JSON: %q", line)
	}
	if manifest.ServeFrom != 6 || manifest.Size != int64(len(body)) {
		t.Fatalf("the manifest is %+v, want ServeFrom=6 Size=%d", manifest, len(body))
	}
	want := fmt.Sprintf("%x", sha256.Sum256(body))
	if manifest.SHA256 != want {
		t.Fatalf("the manifest digest is %s, want %s", manifest.SHA256, want)
	}
	// And the body must be EXACTLY file[6:].
	parts := strings.SplitN(strings.TrimSpace(reply), "\n", 2)
	if len(parts) < 2 || parts[1] != string(body[6:]) {
		t.Fatalf("the served body is %q, want %q", parts[1:], string(body[6:]))
	}
}

// aggSessionStreamLikePull builds a pull-request line, the shape the
// puller's first write takes on the wire.
func aggSessionStreamLikePull(t *testing.T, path string, resume int64) []byte {
	t.Helper()
	req, err := json.Marshal(PullRequest{Path: path, ResumeFrom: resume})
	if err != nil {
		t.Fatal(err)
	}
	out := append([]byte{}, req...)
	out = append(out, '\n')
	return out
}

// pullUntilPartial starts a pull and CANCELS it the moment the .part
// passes minBytes — a deterministic mid-body truncation, no timing
// guess. The returned error is the interrupted attempt's.
func pullUntilPartial(t *testing.T, f *directFixture, eps []string, remote, out string, minBytes int64) error {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := SendGetFile(ctx, DialConfig{
			Device:    f.bob,
			Resolver:  MemberListAdapter{List: f.members},
			Target:    f.aline.ID(),
			Endpoints: eps,
		}, remote, out, false)
		done <- err
	}()
	deadline := time.Now().Add(30 * time.Second)
	for {
		if info, err := os.Stat(out + ".part"); err == nil && info.Size() >= minBytes {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("the pull ended before reaching a partial state: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("the pull never wrote enough bytes to truncate")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	return <-done
}

// TestGetInterruptThenResumeDeliversVerifiedBytes (G5, direct): a body
// that stops mid-transfer leaves .part + .part.meta; the re-run resumes
// and the published file matches the source byte for byte.
func TestGetInterruptThenResumeDeliversVerifiedBytes(t *testing.T) {
	f := newDirectFixture(t)
	share := t.TempDir()
	body := make([]byte, 8<<20)
	if _, err := rand.Read(body); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(share, "big.bin"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	eps := newGetSourceListener(t, f, share, nil)

	out := filepath.Join(t.TempDir(), "big.bin")
	// Attempt one: cancelled once the .part is provably mid-body.
	if err := pullUntilPartial(t, f, eps, "big.bin", out, 1<<20); err == nil {
		t.Fatal("the truncated pull succeeded")
	}
	part := out + ".part"
	info, err := os.Stat(part)
	if err != nil {
		t.Fatalf("the interrupted pull left no .part to resume from: %v", err)
	}
	if info.Size() == 0 || info.Size() >= int64(len(body)) {
		t.Fatalf("the .part is %d bytes — not a partial state", info.Size())
	}
	if _, err := os.Stat(part + ".meta"); err != nil {
		t.Fatalf("the interrupted pull left no .part.meta to verify the resume against: %v", err)
	}
	// Attempt two: the full pull resumes and completes.
	res, err := pull(t, f, eps, "big.bin", out, false, 120*time.Second)
	if err != nil {
		t.Fatalf("the resuming pull failed: %v", err)
	}
	if res.ResumeFrom == 0 {
		t.Fatalf("the second pull restarted from zero — the .part was not resumed")
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("the published file is missing: %v", err)
	}
	if !bytes.Equal(got, body) {
		t.Fatalf("the published file differs from the source")
	}
	if _, err := os.Stat(part); !os.IsNotExist(err) {
		t.Fatalf("the .part survived a completed pull")
	}
}

// TestGetRestartWhenTheSourceChanged (G4): bytes taken from an OLD
// source must not be spliced onto a NEW one. The meta mismatch forces
// the clean restart, and the final file is the NEW source, verified.
func TestGetRestartWhenTheSourceChanged(t *testing.T) {
	f := newDirectFixture(t)
	share := t.TempDir()
	path := filepath.Join(share, "moving.bin")
	old := make([]byte, 8<<20)
	if _, err := rand.Read(old); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, old, 0o600); err != nil {
		t.Fatal(err)
	}
	eps := newGetSourceListener(t, f, share, nil)

	out := filepath.Join(t.TempDir(), "moving.bin")
	if err := pullUntilPartial(t, f, eps, "moving.bin", out, 1<<20); err == nil {
		t.Fatal("the truncated pull succeeded")
	}
	// The source changes between attempts — same name, new contents.
	fresh := make([]byte, 8<<20)
	if _, err := rand.Read(fresh); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, fresh, 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := pull(t, f, eps, "moving.bin", out, false, 120*time.Second)
	if err != nil {
		t.Fatalf("the pull after the source change failed: %v", err)
	}
	if res.ResumeFrom != 0 {
		t.Fatalf("ResumeFrom is %d — stale bytes were spliced onto the new source", res.ResumeFrom)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, fresh) {
		t.Fatalf("the published file is not the NEW source")
	}
}

// TestGetNoClobberAndForce (G6): an existing --out refuses without
// --force and is replaced with it — the pull mirrors the push's
// Round-99 rule.
func TestGetNoClobberAndForce(t *testing.T) {
	f := newDirectFixture(t)
	share := t.TempDir()
	if err := os.WriteFile(filepath.Join(share, "report.bin"), []byte("the pulled body"), 0o600); err != nil {
		t.Fatal(err)
	}
	eps := newGetSourceListener(t, f, share, nil)
	out := filepath.Join(t.TempDir(), "report.bin")
	if err := os.WriteFile(out, []byte("the ORIGINAL local file"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := pull(t, f, eps, "report.bin", out, false, 20*time.Second); err == nil {
		t.Fatal("the pull replaced --out without --force")
	}
	got, err := os.ReadFile(out)
	if err != nil || string(got) != "the ORIGINAL local file" {
		t.Fatalf("the local file changed without --force: %q (%v)", got, err)
	}
	if _, err := pull(t, f, eps, "report.bin", out, true, 20*time.Second); err != nil {
		t.Fatalf("the forced pull failed: %v", err)
	}
	got, err = os.ReadFile(out)
	if err != nil || string(got) != "the pulled body" {
		t.Fatalf("the forced pull did not replace the file: %q (%v)", got, err)
	}
}

// TestGetVerdictIsAudited (OnGet symmetry): the source records who
// pulled what and how it ended — the mirror of OnFile for what leaves.
func TestGetVerdictIsAudited(t *testing.T) {
	f := newDirectFixture(t)
	share := t.TempDir()
	if err := os.WriteFile(filepath.Join(share, "audited.bin"), []byte("audited"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := make(chan string, 1)
	eps := newGetSourceListener(t, f, share, got)
	out := filepath.Join(t.TempDir(), "audited.bin")
	if _, err := pull(t, f, eps, "audited.bin", out, false, 20*time.Second); err != nil {
		t.Fatal(err)
	}
	select {
	case line := <-got:
		if !strings.Contains(line, "audited.bin") || !strings.Contains(line, "done") {
			t.Fatalf("the audit line is %q, want the path and the done verdict", line)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("OnGet never fired")
	}
}

// TestGetRefusesAnOutThatIsPart (the CLI-layer rule the mesh layer
// enforces): an --out ending in .part would write into the puller's own
// bookkeeping.
func TestGetRefusesAnOutThatIsPart(t *testing.T) {
	f := newDirectFixture(t)
	share := t.TempDir()
	if err := os.WriteFile(filepath.Join(share, "x.bin"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	eps := newGetSourceListener(t, f, share, nil)
	_, err := pull(t, f, eps, "x.bin", filepath.Join(t.TempDir(), "x.bin.part"), false, 5*time.Second)
	if err == nil || !strings.Contains(err.Error(), ".part") {
		t.Fatalf("an --out ending in .part was accepted: %v", err)
	}
}
