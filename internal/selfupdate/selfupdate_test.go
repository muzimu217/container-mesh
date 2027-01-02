// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package selfupdate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/version"
)

// ★ M5-29 GUARDS: A REMOTE TRIGGER MAY ONLY MOVE A MEMBER FORWARD, TO
// BYTES THE RELEASE LISTS, AND NOTHING MAY BE LEFT HALF DONE. ★
//
// Each test below drives the real Apply against a fake release server
// and a fake "binary" (a file with this platform's executable header),
// then reads the disk back: what changed, what must not have.

// fakeImage is a file that passes CheckFormat on this platform: the
// platform's header, then a marker string, then padding past the
// minimum asset size.
func fakeImage(marker string) []byte {
	var head []byte
	switch runtime.GOOS {
	case "linux":
		head = make([]byte, 20)
		copy(head, "\x7fELF")
		head[4] = 2
		head[5] = 1
		machine := uint16(machineCodes["linux/"+runtime.GOARCH])
		head[18], head[19] = byte(machine), byte(machine>>8)
	case "darwin":
		head = make([]byte, 8)
		copy(head, "\xcf\xfa\xed\xfe")
		cpu := machineCodes["darwin/"+runtime.GOARCH]
		head[4], head[5], head[6], head[7] = byte(cpu), byte(cpu>>8), byte(cpu>>16), byte(cpu>>24)
	case "windows":
		head = make([]byte, 70)
		copy(head, "MZ")
		head[60], head[61], head[62], head[63] = 64, 0, 0, 0
		copy(head[64:], "PE\x00\x00")
		machine := uint16(machineCodes["windows/"+runtime.GOARCH])
		head[68], head[69] = byte(machine), byte(machine>>8)
	}
	body := append(append([]byte{}, head...), []byte(marker)...)
	for len(body) < minAssetBytes+17 {
		body = append(body, 0)
	}
	return body
}

// release is a fake release server: one version, one asset per
// platform, a SHA256SUMS that lists them.
type release struct {
	srv    *httptest.Server
	target string
	asset  string
	assetB []byte // what is actually served under the asset's name
	sum    string // what the manifest lists for it
	// sums lists something other than the asset (a release without a
	// build for this platform).
	noAsset bool
	// noManifest makes SHA256SUMS a 404.
	noManifest bool
}

func newRelease(t *testing.T, target string, asset []byte) *release {
	t.Helper()
	r := &release{target: target, asset: AssetName(target), assetB: asset}
	sum := sha256.Sum256(asset)
	r.sum = hex.EncodeToString(sum[:])
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		dir := "/" + target + "/"
		switch {
		case r.noManifest && strings.HasSuffix(req.URL.Path, "/SHA256SUMS"):
			http.NotFound(w, req)
		case strings.HasSuffix(req.URL.Path, "/SHA256SUMS"):
			// The manifest is fixed at creation: what is SERVED under the
			// asset's name may change under it (the tamper test).
			fmt.Fprintf(w, "%s  cmesh-%s-linux-otherarch\n", r.sum, target)
			if !r.noAsset {
				fmt.Fprintf(w, "%s  %s\n", r.sum, r.asset)
			}
		case req.URL.Path == "/download"+dir+r.asset:
			w.Write(r.assetB)
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *release) applier(t *testing.T, exe, stateDir string) *Applier {
	t.Helper()
	return &Applier{
		Exe:       exe,
		StateDir:  stateDir,
		Source:    r.srv.URL + "/download",
		Transport: r.srv.Client().Transport,
	}
}

// install is a fake member installation: a binary file, a state
// directory, and the running version stamped as v1.0.0.
type install struct {
	dir     string
	exe     string
	old     []byte
	stateIn string
}

func newInstall(t *testing.T) *install {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	in := &install{dir: dir, exe: filepath.Join(dir, "cmesh"), old: fakeImage("THE OLD BUILD")}
	if err := os.WriteFile(in.exe, in.old, 0o755); err != nil {
		t.Fatal(err)
	}
	prev := version.Version
	version.Version = "v1.0.0"
	t.Cleanup(func() { version.Version = prev })
	return in
}

func (in *install) state(t *testing.T) string {
	t.Helper()
	if in.stateIn == "" {
		in.stateIn = filepath.Join(t.TempDir(), "state")
	}
	return in.stateIn
}

func (in *install) bytes(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// untouched asserts the installation is exactly as it was: the binary,
// no rollback copy, no marker, no download left behind.
func (in *install) untouched(t *testing.T, stateDir string) {
	t.Helper()
	if got := in.bytes(t, in.exe); !bytes.Equal(got, in.old) {
		t.Errorf("the running binary was modified by a failed update")
	}
	for _, p := range []string{PrevPath(in.exe), markerPath(bookkeepingDir(stateDir))} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s exists after a failed update; nothing should have been left behind", p)
		}
	}
	ents, _ := os.ReadDir(in.dir)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".cmesh.update-") {
			t.Errorf("the download %s was left behind", e.Name())
		}
	}
}

func TestApplyInstallsTheListedBytesAndKeepsTheRollbackCopy(t *testing.T) {
	in := newInstall(t)
	state := in.state(t)
	newB := fakeImage("THE NEW BUILD")
	rel := newRelease(t, "v1.0.1", newB)

	var stages []string
	res, err := rel.applier(t, in.exe, state).Apply(context.Background(), "v1.0.1", "requester-dev", func(p Progress) {
		stages = append(stages, p.Stage)
	})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	// The steps ran in the requirement's order.
	want := []string{"manifest", "download", "verify", "format", "swap"}
	var uniq []string
	for _, st := range stages {
		if len(uniq) == 0 || uniq[len(uniq)-1] != st {
			uniq = append(uniq, st)
		}
	}
	if strings.Join(uniq, ",") != strings.Join(want, ",") {
		t.Errorf("steps = %v, want %v", uniq, want)
	}
	// The binary at the path is the new build; the old bytes are the
	// rollback copy.
	if got := in.bytes(t, in.exe); !bytes.Equal(got, newB) {
		t.Errorf("the binary at %s is not the release asset", in.exe)
	}
	if got := in.bytes(t, PrevPath(in.exe)); !bytes.Equal(got, in.old) {
		t.Errorf("the rollback copy does not hold the previous build")
	}
	if fi, _ := os.Stat(in.exe); fi.Mode().Perm()&0o700 != 0o700 {
		t.Errorf("the installed binary is %v; the member's own user must be able to run it", fi.Mode())
	}
	// The marker describes exactly what is on disk.
	m := readMarker(state)
	if m == nil {
		t.Fatal("no pending marker after a swap")
	}
	sum := sha256.Sum256(newB)
	if m.Version != "v1.0.1" || m.SHA256 != hex.EncodeToString(sum[:]) || m.From != "v1.0.0" || m.Requester != "requester-dev" || m.Boots != 0 {
		t.Errorf("marker = %+v", *m)
	}
	if !markerMatches(m, in.exe) {
		t.Errorf("the marker does not describe the installed binary")
	}
	if res.Prev != PrevPath(in.exe) || res.Version != "v1.0.1" || res.SHA256 != m.SHA256 || res.Size != int64(len(newB)) {
		t.Errorf("result = %+v", *res)
	}
	// The download is gone; the history has the swap.
	if ents, _ := os.ReadDir(in.dir); len(ents) != 2 {
		t.Errorf("the binary directory holds %d entries; want the binary and its rollback copy", len(ents))
	}
	if e := lastEntry(state); e == nil || e.Event != EventSwapped || e.Version != "v1.0.1" {
		t.Errorf("history's last entry = %+v; want the swap", e)
	}
}

func TestApplyRefusesBytesThatDoNotMatchTheManifest(t *testing.T) {
	in := newInstall(t)
	state := in.state(t)
	rel := newRelease(t, "v1.0.1", fakeImage("THE LISTED BUILD"))
	// The server serves OTHER bytes under the listed name.
	rel.assetB = fakeImage("TAMPERED BUILD")
	_, err := rel.applier(t, in.exe, state).Apply(context.Background(), "v1.0.1", "req", nil)
	var uerr *Error
	if !errors.As(err, &uerr) || uerr.Stage != "verify" {
		t.Fatalf("err = %v; want a verify-stage failure", err)
	}
	in.untouched(t, state)
}

func TestApplyRefusesAReleaseWithoutThisPlatform(t *testing.T) {
	in := newInstall(t)
	state := in.state(t)
	rel := newRelease(t, "v1.0.1", fakeImage("THE NEW BUILD"))
	rel.noAsset = true
	_, err := rel.applier(t, in.exe, state).Apply(context.Background(), "v1.0.1", "req", nil)
	var uerr *Error
	if !errors.As(err, &uerr) || uerr.Stage != "manifest" {
		t.Fatalf("err = %v; want a manifest-stage failure", err)
	}
	in.untouched(t, state)
}

func TestApplyRefusesAMissingManifest(t *testing.T) {
	in := newInstall(t)
	state := in.state(t)
	rel := newRelease(t, "v1.0.1", fakeImage("THE NEW BUILD"))
	rel.noManifest = true
	_, err := rel.applier(t, in.exe, state).Apply(context.Background(), "v1.0.1", "req", nil)
	var uerr *Error
	if !errors.As(err, &uerr) || uerr.Stage != "manifest" {
		t.Fatalf("err = %v; want a manifest-stage failure", err)
	}
	in.untouched(t, state)
}

func TestApplyRefusesBytesThatAreNotAnExecutableImage(t *testing.T) {
	in := newInstall(t)
	state := in.state(t)
	// Listed in the manifest, hashed correctly — and an HTML page.
	page := bytes.Repeat([]byte("<html>not a binary</html>"), minAssetBytes/8)
	rel := newRelease(t, "v1.0.1", page)
	_, err := rel.applier(t, in.exe, state).Apply(context.Background(), "v1.0.1", "req", nil)
	var uerr *Error
	if !errors.As(err, &uerr) || uerr.Stage != "format" {
		t.Fatalf("err = %v; want a format-stage failure", err)
	}
	in.untouched(t, state)
}

func TestApplyOnlyMovesForward(t *testing.T) {
	for _, tc := range []struct{ own, target string }{
		{"v1.0.0", "v1.0.0"},          // the same
		{"v1.0.0", "v0.9.9"},          // older
		{"v1.0.0", "latest"},          // not a version
		{"v1.0.0", "v1.0.x"},          // not a version
		{"dev", "v1.0.1"},             // this build is not a release
		{"r172-d1650f3", "v1.0.1"},    // a development stamp
		{"v1.0.0-rc10", "v1.0.0-rc9"}, // a prerelease "downgrade"
	} {
		in := newInstall(t)
		state := in.state(t)
		version.Version = tc.own
		rel := newRelease(t, "v1.0.1", fakeImage("THE NEW BUILD"))
		if tc.target == "latest" || tc.target == "v1.0.x" {
			rel.noManifest = true // nothing may even be fetched
		}
		_, err := rel.applier(t, in.exe, state).Apply(context.Background(), tc.target, "req", nil)
		var uerr *Error
		if !errors.As(err, &uerr) || uerr.Stage != "request" {
			t.Errorf("own %q → target %q: err = %v; want a request-stage refusal", tc.own, tc.target, err)
		}
		in.untouched(t, state)
	}
	// rc10 IS forward from rc9.
	in := newInstall(t)
	version.Version = "v1.0.0-rc9"
	rel := newRelease(t, "v1.0.0-rc10", fakeImage("THE RC10 BUILD"))
	if _, err := rel.applier(t, in.exe, in.state(t)).Apply(context.Background(), "v1.0.0-rc10", "req", nil); err != nil {
		t.Errorf("rc9 → rc10 was refused: %v", err)
	}
}

func TestApplyRefusesABinaryDirectoryItCannotWrite(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes through a read-only directory")
	}
	in := newInstall(t)
	state := in.state(t)
	if err := os.Chmod(in.dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(in.dir, 0o755) })
	rel := newRelease(t, "v1.0.1", fakeImage("THE NEW BUILD"))
	_, err := rel.applier(t, in.exe, state).Apply(context.Background(), "v1.0.1", "req", nil)
	var uerr *Error
	if !errors.As(err, &uerr) || uerr.Stage != "download" {
		t.Fatalf("err = %v; want a download-stage failure naming the directory", err)
	}
	if !strings.Contains(err.Error(), "writable by the member's own user") {
		t.Errorf("the refusal does not say what to do: %v", err)
	}
	in.untouched(t, state)
}

// blockingTransport holds the FIRST request until gate closes, so a
// second Apply can be started while the first is in flight.
type blockingTransport struct {
	rt   http.RoundTripper
	gate chan struct{}
	once sync.Once
}

func (b *blockingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	b.once.Do(func() { <-b.gate })
	return b.rt.RoundTrip(r)
}

func TestASecondUpdateWhileOneRunsIsRefused(t *testing.T) {
	in := newInstall(t)
	state := in.state(t)
	rel := newRelease(t, "v1.0.1", fakeImage("THE NEW BUILD"))
	bt := &blockingTransport{rt: rel.srv.Client().Transport, gate: make(chan struct{})}
	a := &Applier{Exe: in.exe, StateDir: state, Source: rel.srv.URL + "/download", Transport: bt}
	done := make(chan error, 1)
	go func() {
		_, err := a.Apply(context.Background(), "v1.0.1", "req", nil)
		done <- err
	}()
	deadline := time.Now().Add(5 * time.Second)
	for !inProgress.Load() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	_, err := a.Apply(context.Background(), "v1.0.2", "req", nil)
	if !errors.Is(err, ErrInProgress) {
		t.Errorf("second concurrent Apply: err = %v; want ErrInProgress", err)
	}
	close(bt.gate)
	if err := <-done; err != nil {
		t.Fatalf("first Apply: %v", err)
	}
	if inProgress.Load() {
		t.Errorf("the in-progress guard was not released")
	}
}

// ---- the restart half ----------------------------------------------------

func applied(t *testing.T, in *install, state string) {
	t.Helper()
	rel := newRelease(t, "v1.0.1", fakeImage("THE NEW BUILD"))
	if _, err := rel.applier(t, in.exe, state).Apply(context.Background(), "v1.0.1", "req", nil); err != nil {
		t.Fatalf("Apply: %v", err)
	}
}

func TestBootCountsStartsAndRollsBackOnTheSecond(t *testing.T) {
	in := newInstall(t)
	state := in.state(t)
	applied(t, in, state)

	st := &State{Exe: in.exe, Dir: state}
	first := st.InspectBoot()
	if first.Marker == nil || first.Marker.Boots != 1 || first.Rollback {
		t.Fatalf("first start: %+v; want a pending marker at its first start", first)
	}
	// The count is persisted before anything else runs.
	if readMarker(state).Boots != 1 {
		t.Fatalf("the start count was not saved")
	}
	second := st.InspectBoot()
	if second.Marker == nil || second.Marker.Boots != 2 || !second.Rollback {
		t.Fatalf("second start: %+v; want the rollback flag at the second start", second)
	}
	e, err := st.Rollback(second, "started twice without confirming")
	if err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	if e.Event != EventRolledBack || e.Reason != "started twice without confirming" || e.Version != "v1.0.1" {
		t.Errorf("rollback entry = %+v", *e)
	}
	// The previous build is back; the new one is gone from the path.
	if got := in.bytes(t, in.exe); !bytes.Equal(got, in.old) {
		t.Errorf("the rollback did not put the previous build back")
	}
	if _, err := os.Stat(PrevPath(in.exe)); err == nil {
		t.Errorf("the rollback copy is still there after it was restored")
	}
	if readMarker(state) != nil {
		t.Errorf("the marker survives a rollback")
	}
	if last := lastEntry(state); last == nil || last.Event != EventRolledBack {
		t.Errorf("history's last entry = %+v; want the rollback", last)
	}
	// The next start is told why it is back — once.
	next := st.InspectBoot()
	if next.Notice == nil || next.Notice.Event != EventRolledBack || next.Marker != nil {
		t.Errorf("the start after a rollback: %+v; want the notice and no marker", next)
	}
	if again := st.InspectBoot(); again.Notice != nil {
		t.Errorf("the rollback notice is reported more than once")
	}
}

func TestConfirmClosesTheMarkerAndKeepsTheRollbackCopy(t *testing.T) {
	in := newInstall(t)
	state := in.state(t)
	applied(t, in, state)
	st := &State{Exe: in.exe, Dir: state}
	_ = st.InspectBoot()

	e, err := st.Confirm()
	if err != nil || e == nil || e.Event != EventConfirmed || e.Version != "v1.0.1" || e.From != "v1.0.0" {
		t.Fatalf("Confirm = %+v, %v; want a confirmed entry", e, err)
	}
	if readMarker(state) != nil {
		t.Errorf("the marker survives a confirmation")
	}
	if got := in.bytes(t, PrevPath(in.exe)); !bytes.Equal(got, in.old) {
		t.Errorf("the rollback copy must stay after a confirmation (it is the manual rollback point)")
	}
	if last := lastEntry(state); last == nil || last.Event != EventConfirmed {
		t.Errorf("history's last entry = %+v; want the confirmation", last)
	}
	// Confirming again is a no-op, not an error.
	if e, err := st.Confirm(); e != nil || err != nil {
		t.Errorf("Confirm with nothing pending = %+v, %v", e, err)
	}
}

func TestAMarkerThatDoesNotDescribeTheBinaryIsDiscarded(t *testing.T) {
	in := newInstall(t)
	state := in.state(t)
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	// A marker for a swap that never completed: the digest is not the
	// binary's.
	sum := sha256.Sum256(fakeImage("SOMETHING ELSE"))
	m := Marker{Version: "v1.0.1", SHA256: hex.EncodeToString(sum[:]), From: "v1.0.0", Exe: in.exe, Prev: PrevPath(in.exe)}
	if err := writeJSONAtomic(markerPath(state), &m); err != nil {
		t.Fatal(err)
	}
	b := (&State{Exe: in.exe, Dir: state}).InspectBoot()
	if b.Marker != nil || b.Rollback {
		t.Fatalf("a marker that does not describe the binary was acted on: %+v", b)
	}
	if _, err := os.Stat(markerPath(state)); err == nil {
		t.Errorf("the stale marker was left in place")
	}
	if last := lastEntry(state); last == nil || last.Event != EventCleared {
		t.Errorf("history's last entry = %+v; want the cleared record", last)
	}
	// And the previous build is exactly as it was.
	if got := in.bytes(t, in.exe); !bytes.Equal(got, in.old) {
		t.Errorf("the binary was modified")
	}
}

func TestFailStartupRollsBackOnlyWhileAnUpdateIsPending(t *testing.T) {
	in := newInstall(t)
	state := in.state(t)
	cause := errors.New("bind: address already in use")
	st := &State{Exe: in.exe, Dir: state}

	// Nothing pending: the cause is the caller's, unchanged.
	rb, err := st.FailStartup(cause)
	if rb != nil || !errors.Is(err, cause) {
		t.Fatalf("no update pending: %+v, %v; want the cause unchanged", rb, err)
	}

	applied(t, in, state)
	_ = st.InspectBoot()
	rb, err = st.FailStartup(cause)
	if err != nil {
		t.Fatalf("FailStartup: %v", err)
	}
	if rb == nil || rb.Event != EventRolledBack || !strings.Contains(rb.Reason, "bind: address already in use") {
		t.Fatalf("rollback entry = %+v; want the startup failure recorded", rb)
	}
	if got := in.bytes(t, in.exe); !bytes.Equal(got, in.old) {
		t.Errorf("the previous build was not put back")
	}
	if readMarker(state) != nil {
		t.Errorf("the marker survives the rollback")
	}
}

func TestRollbackNeedsItsRollbackCopy(t *testing.T) {
	in := newInstall(t)
	state := in.state(t)
	applied(t, in, state)
	os.Remove(PrevPath(in.exe))
	st := &State{Exe: in.exe, Dir: state}
	b := st.InspectBoot()
	if _, err := st.Rollback(b, "test"); err == nil {
		t.Errorf("Rollback succeeded without a rollback copy")
	}
	// The marker stays: the state is still "pending", and the operator
	// is told rather than left with a silently cleared record.
	if readMarker(state) == nil {
		t.Errorf("a failed rollback cleared the marker")
	}
}

func TestStatusOfReportsWhatIsOnDisk(t *testing.T) {
	in := newInstall(t)
	state := in.state(t)
	s := (&State{Exe: in.exe, Dir: state}).Status(true)
	if s.Version != "v1.0.0" || !s.Release || !s.Disabled || s.Pending != nil || s.Prev != "" {
		t.Errorf("fresh status = %+v", s)
	}
	applied(t, in, state)
	s = (&State{Exe: in.exe, Dir: state}).Status(false)
	if s.Pending == nil || s.Pending.Version != "v1.0.1" || s.Prev != PrevPath(in.exe) {
		t.Errorf("status after a swap = %+v", s)
	}
	if s.Last == nil || s.Last.Event != EventSwapped {
		t.Errorf("status after a swap: last = %+v", s.Last)
	}
	version.Version = "dev"
	if s := (&State{Exe: in.exe, Dir: state}).Status(false); s.Release {
		t.Errorf("a development stamp reported as a release")
	}
}

func TestCheckFormatReadsTheHeader(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if err := CheckFormat(write("ok", fakeImage("X"))); err != nil {
		t.Errorf("this platform's image was refused: %v", err)
	}
	if err := CheckFormat(write("empty", nil)); err == nil {
		t.Errorf("an empty file passed")
	}
	if err := CheckFormat(write("short", fakeImage("X")[:4])); err == nil {
		t.Errorf("a truncated header passed")
	}
	if err := CheckFormat(write("text", bytes.Repeat([]byte("hello world, this is not a binary"), 100))); err == nil {
		t.Errorf("a text file passed")
	}
	// An image for ANOTHER machine of the same OS.
	other := fakeImage("X")
	switch runtime.GOOS {
	case "linux":
		other[18], other[19] = 0x28, 0x00 // ARM (32-bit)
	case "darwin":
		other[4], other[5], other[6], other[7] = 7, 0, 0, 0 // i386-era cpu type
	case "windows":
		other[68], other[69] = 0x4C, 0x01 // i386
	}
	if err := CheckFormat(write("other", other)); err == nil {
		t.Errorf("another machine's image passed")
	}
}

func TestManifestDigestMatchesOnlyTheExactAssetName(t *testing.T) {
	asset := "cmesh-v1.0.0-linux-amd64"
	sumA := strings.Repeat("a", 64)
	sumB := strings.Repeat("b", 64)
	body := strings.Join([]string{
		sumA + "  cmesh-v1.0.0-darwin-arm64",
		sumA + "  cmesh-v1.0.0-linux-amd64.tar.gz", // a prefix is not a match
		sumB + "  " + asset,
		sumA + " * cmesh-v1.0.0-windows-amd64.exe", // the ` *` variant
		"", "# comment line that is not a record",
	}, "\n") + "\r\n"
	got, err := manifestDigest(body, asset)
	if err != nil || got != sumB {
		t.Fatalf("manifestDigest = %q, %v; want the exact line's digest", got, err)
	}
	if _, err := manifestDigest(body, "cmesh-v1.0.0-linux-arm64"); err == nil {
		t.Errorf("an asset missing from the manifest was accepted")
	}
	if _, err := manifestDigest(strings.Repeat("z", 64)+"  "+asset, asset); err == nil {
		t.Errorf("a non-hex digest was accepted")
	}
}

func TestApplyRefusesAnUndersizedAsset(t *testing.T) {
	in := newInstall(t)
	state := in.state(t)
	small := fakeImage("X")[:minAssetBytes-1]
	rel := newRelease(t, "v1.0.1", small)
	_, err := rel.applier(t, in.exe, state).Apply(context.Background(), "v1.0.1", "req", nil)
	var uerr *Error
	if !errors.As(err, &uerr) || uerr.Stage != "verify" {
		t.Fatalf("err = %v; want a verify-stage refusal of an undersized asset", err)
	}
	in.untouched(t, state)
}

func TestUndoRestoresThePreviousBuild(t *testing.T) {
	in := newInstall(t)
	state := in.state(t)
	applied(t, in, state)
	res := &Result{Version: "v1.0.1", From: "v1.0.0", Prev: PrevPath(in.exe)}
	if err := (&Applier{Exe: in.exe, StateDir: state}).Undo(res, "no supervisor"); err != nil {
		t.Fatalf("Undo: %v", err)
	}
	if got := in.bytes(t, in.exe); !bytes.Equal(got, in.old) {
		t.Errorf("Undo did not restore the previous build")
	}
	if readMarker(state) != nil {
		t.Errorf("the marker survives Undo")
	}
}

func TestGetRefusesAnOversizedBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(bytes.Repeat([]byte("x"), 4096))
	}))
	defer srv.Close()
	a := &Applier{Transport: srv.Client().Transport}
	var buf bytes.Buffer
	n, err := a.get(context.Background(), srv.Client(), srv.URL, &buf, 1024)
	if err == nil || n != 1025 {
		t.Errorf("oversized body: n=%d err=%v; want a refusal at cap+1", n, err)
	}
	if buf.Len() != 1025 {
		t.Errorf("oversized body wrote %d bytes; the cap must bound what is written", buf.Len())
	}
}

func TestGetReportsNon200(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusForbidden)
	}))
	defer srv.Close()
	a := &Applier{Transport: srv.Client().Transport}
	_, err := a.get(context.Background(), srv.Client(), srv.URL, io.Discard, 1024)
	if err == nil || !strings.Contains(err.Error(), "HTTP 403") {
		t.Errorf("err = %v; want the HTTP status named", err)
	}
}
