// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package mesh

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
	"github.com/muzimu217/container-mesh/internal/selfupdate"
	"github.com/muzimu217/container-mesh/internal/version"
)

// ★ M5-29 GUARDS: THE TRIGGER CARRIES A VERSION AND NOTHING ELSE. ★
//
// A member that has not opted in (--update-ack) refuses, naming the
// flag. A member that opted in fetches the release from ITS OWN source,
// and the trigger cannot hand it bytes or a URL. The update channel is
// DECOUPLED from --no-exec (R-6.9): the locked-down-but-current
// combination is the point of the separate flag.

// updateFixture is a member listener plus a fake release server. The
// member's "binary" is a file in binDir — NOT the test binary, which
// nothing here may touch (the applier seam points at it).
type updateFixture struct {
	f        *directFixture
	eps      []string
	audits   chan string
	release  *fakeReleaseServer
	fakeExe  string
	oldBytes []byte
	stateDir string
	restore  func()
}

// newUpdateFixture stands the member up with the given config bits.
func newUpdateFixture(t *testing.T, ack, execDisabled bool) *updateFixture {
	t.Helper()
	u := &updateFixture{f: newDirectFixture(t)}
	u.audits = make(chan string, 8)
	binDir := t.TempDir()
	u.fakeExe = filepath.Join(binDir, "cmesh")
	u.oldBytes = fakeUpdateImage("THE OLD BUILD")
	if err := os.WriteFile(u.fakeExe, u.oldBytes, 0o755); err != nil {
		t.Fatal(err)
	}
	u.stateDir = t.TempDir()
	u.release = newFakeReleaseServer(t, "v1.0.1", fakeUpdateImage("THE NEW BUILD"))

	// The test binary reports "dev"; a member refuses a remote update
	// when its own version is not a release. The fixture stamps a
	// release so the apply path is reachable, and restores it after.
	old := version.Version
	version.Version = "v1.0.0"
	u.restore = func() { version.Version = old }
	t.Cleanup(u.restore)

	seam := newUpdateApplier
	newUpdateApplier = func(cfg ListenerConfig) (*selfupdate.Applier, error) {
		return &selfupdate.Applier{
			Exe:       u.fakeExe,
			StateDir:  u.stateDir,
			Source:    u.release.srv.URL + "/download",
			Transport: u.release.srv.Client().Transport,
		}, nil
	}
	t.Cleanup(func() { newUpdateApplier = seam })

	l, err := NewListener(context.Background(), ListenerConfig{
		Device:         u.f.aline,
		Members:        MemberListAdapter{List: u.f.members},
		Addrs:          []string{"127.0.0.1:0"},
		UpdateAck:      ack,
		ExecDisabled:   execDisabled,
		UpdateSource:   u.release.srv.URL + "/download",
		UpdateStateDir: u.stateDir,
		OnUpdate: func(from identity.DeviceID, what string) {
			u.audits <- string(from) + " " + what
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)
	u.eps = l.BoundAddrs()
	return u
}

// trigger drives SendUpdate the way the CLI does.
func (u *updateFixture) trigger(t *testing.T, target string, check bool, timeout time.Duration) (int, string, error) {
	t.Helper()
	var out strings.Builder
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	code, err := SendUpdate(ctx, DialConfig{
		Device:    u.f.bob,
		Resolver:  MemberListAdapter{List: u.f.members},
		Target:    u.f.aline.ID(),
		Endpoints: u.eps,
	}, target, check, &out)
	return code, out.String(), err
}

func (u *updateFixture) audit(t *testing.T) string {
	t.Helper()
	select {
	case a := <-u.audits:
		return a
	case <-time.After(5 * time.Second):
		t.Fatal("no update audit record within 5s")
		return ""
	}
}

func TestUpdateRefusedWithoutTheFlag(t *testing.T) {
	u := newUpdateFixture(t, false, false)
	code, out, err := u.trigger(t, "v1.0.1", false, 30*time.Second)
	if err != nil {
		t.Fatalf("SendUpdate: %v", err)
	}
	if code != updateExitRefused {
		t.Errorf("exit code = %d; want the refusal code %d", code, updateExitRefused)
	}
	if !strings.Contains(out, "--update-ack") {
		t.Errorf("the refusal does not name the flag that would change it:\n%s", out)
	}
	// Audited even so.
	if a := u.audit(t); !strings.Contains(a, "refused") {
		t.Errorf("audit = %q; want the refusal recorded", a)
	}
	// And nothing moved.
	if b, _ := os.ReadFile(u.fakeExe); !bytes.Equal(b, u.oldBytes) {
		t.Errorf("the binary was touched by a refused update")
	}
	if _, err := os.Stat(filepath.Join(u.stateDir, "update.pending.json")); err == nil {
		t.Errorf("a marker was written by a refused update")
	}
}

func TestUpdateCheckVerifiesWithoutSwapping(t *testing.T) {
	u := newUpdateFixture(t, true, false)
	code, out, err := u.trigger(t, "v1.0.1", true, 60*time.Second)
	if err != nil {
		t.Fatalf("SendUpdate: %v", err)
	}
	if code != 0 {
		t.Errorf("exit code = %d; want 0\n%s", code, out)
	}
	for _, want := range []string{"manifest", "download", "verify", "format", "check ok"} {
		if !strings.Contains(out, want) {
			t.Errorf("the progress never mentioned %q:\n%s", want, out)
		}
	}
	if b, _ := os.ReadFile(u.fakeExe); !bytes.Equal(b, u.oldBytes) {
		t.Errorf("a CHECK modified the binary")
	}
	if _, err := os.Stat(filepath.Join(u.stateDir, "update.pending.json")); err == nil {
		t.Errorf("a CHECK wrote an update marker")
	}
	if _, err := os.Stat(selfupdate.PrevPath(u.fakeExe)); err == nil {
		t.Errorf("a CHECK created a rollback copy")
	}
	if a := u.audit(t); !strings.Contains(a, "check of v1.0.1") {
		t.Errorf("audit = %q; want the check recorded with the requester", a)
	}
}

func TestUpdateAppliesSwapsAndAuditsTheRequester(t *testing.T) {
	u := newUpdateFixture(t, true, false)
	code, out, err := u.trigger(t, "v1.0.1", false, 60*time.Second)
	if err != nil {
		t.Fatalf("SendUpdate: %v\n%s", err, out)
	}
	if code != selfupdate.RestartExitCode {
		t.Errorf("exit code = %d; want the restart code %d\n%s", code, selfupdate.RestartExitCode, out)
	}
	newSum := sha256.Sum256(u.release.assetBytes)
	if !strings.Contains(out, fmt.Sprintf("sha256 %s", hex.EncodeToString(newSum[:])[:12])) {
		t.Errorf("the final progress does not name the installed digest:\n%s", out)
	}
	if b, _ := os.ReadFile(u.fakeExe); !bytes.Equal(b, u.release.assetBytes) {
		t.Errorf("the binary at the member's path is not the release asset")
	}
	if old, _ := os.ReadFile(selfupdate.PrevPath(u.fakeExe)); !bytes.Equal(old, u.oldBytes) {
		t.Errorf("the rollback copy does not hold the previous build")
	}
	// The marker is for the member's fake binary, not this test
	// process — read the file and check the digest it names.
	blob, err := os.ReadFile(filepath.Join(u.stateDir, "update.pending.json"))
	if err != nil {
		t.Fatalf("no pending marker after the swap: %v", err)
	}
	var m struct {
		Version string `json:"version"`
		From    string `json:"from"`
		SHA256  string `json:"sha256"`
	}
	if json.Unmarshal(blob, &m) != nil || m.Version != "v1.0.1" || m.From != "v1.0.0" {
		t.Fatalf("marker = %s", blob)
	}
	sum := sha256.Sum256(u.release.assetBytes)
	if m.SHA256 != hex.EncodeToString(sum[:]) {
		t.Errorf("marker digest = %s; want the release asset's", m.SHA256)
	}
	if a := u.audit(t); !strings.Contains(a, "update to v1.0.1") {
		t.Errorf("audit = %q; want the update recorded with the requester", a)
	}
}

// ★ THE DECOUPLING GUARD (R-6.9): --no-exec refuses remote COMMANDS and
// must NOT refuse updates. The locked-down-but-current member is the
// reason the consent flags are separate.
func TestUpdateIsAcceptedOnANoExecMember(t *testing.T) {
	u := newUpdateFixture(t, true, true)
	code, out, err := u.trigger(t, "v1.0.1", true, 60*time.Second)
	if err != nil {
		t.Fatalf("SendUpdate: %v", err)
	}
	if code != 0 {
		t.Errorf("a --no-exec member refused a check: exit %d\n%s", code, out)
	}
	if a := u.audit(t); !strings.Contains(a, "check of") {
		t.Errorf("audit = %q", a)
	}
}

func TestUpdateReportsFailuresThroughTheProgressStream(t *testing.T) {
	u := newUpdateFixture(t, true, false)
	// The release has no build for this platform: the manifest stage
	// refuses, nothing changes, and the reason rides the stream.
	u.release.noAsset = true
	code, out, err := u.trigger(t, "v1.0.1", false, 60*time.Second)
	if err != nil {
		t.Fatalf("SendUpdate: %v", err)
	}
	if code != updateExitFailed {
		t.Errorf("exit code = %d; want the failure code\n%s", code, out)
	}
	if !strings.Contains(out, "update failed") || !strings.Contains(out, "manifest") {
		t.Errorf("the failure reason did not reach the trigger:\n%s", out)
	}
	if b, _ := os.ReadFile(u.fakeExe); !bytes.Equal(b, u.oldBytes) {
		t.Errorf("a failed update modified the binary")
	}
}

func TestUpdateRefusesABadRequest(t *testing.T) {
	u := newUpdateFixture(t, true, false)
	// An empty target is a bad request, refused before anything runs.
	code, out, err := u.trigger(t, "", false, 30*time.Second)
	if err != nil {
		t.Fatalf("SendUpdate: %v", err)
	}
	if code != updateExitRefused {
		t.Errorf("exit code = %d; want the bad-request refusal\n%s", code, out)
	}
	if !strings.Contains(out, "names no version") {
		t.Errorf("the refusal does not say what was wrong:\n%s", out)
	}
	if a := u.audit(t); !strings.Contains(a, "bad request") {
		t.Errorf("audit = %q; want the attempt recorded", a)
	}
}

func TestUpdateTargetMustBeAReleaseVersion(t *testing.T) {
	u := newUpdateFixture(t, true, false)
	code, out, err := u.trigger(t, "r172-d1650f3", false, 30*time.Second)
	if err != nil {
		t.Fatalf("SendUpdate: %v", err)
	}
	if code != updateExitFailed {
		t.Errorf("exit code = %d; want the failure code\n%s", code, out)
	}
	if !strings.Contains(out, "not a release version") {
		t.Errorf("the refusal does not explain itself:\n%s", out)
	}
}

// ---- the fake release server and the fake images -------------------------

// fakeUpdateImage is a file that passes selfupdate.CheckFormat on this
// platform (the same shape selfupdate's own tests use, kept separate so
// the two packages' fixtures do not drift together by accident).
func fakeUpdateImage(marker string) []byte {
	var head []byte
	switch runtime.GOOS {
	case "linux":
		head = make([]byte, 20)
		copy(head, "\x7fELF")
		head[4] = 2
		head[5] = 1
		machine := uint16(0xB7)
		if runtime.GOARCH == "amd64" {
			machine = 0x3E
		}
		head[18], head[19] = byte(machine), byte(machine>>8)
	case "darwin":
		head = make([]byte, 8)
		copy(head, "\xcf\xfa\xed\xfe")
		cpu := uint32(0x0100000C)
		if runtime.GOARCH == "amd64" {
			cpu = 0x01000007
		}
		head[4], head[5], head[6], head[7] = byte(cpu), byte(cpu>>8), byte(cpu>>16), byte(cpu>>24)
	case "windows":
		head = make([]byte, 70)
		copy(head, "MZ")
		head[60], head[61], head[62], head[63] = 64, 0, 0, 0
		copy(head[64:], "PE\x00\x00")
		machine := uint16(0xAA64)
		if runtime.GOARCH == "amd64" {
			machine = 0x8664
		}
		head[68], head[69] = byte(machine), byte(machine>>8)
	}
	body := append(append([]byte{}, head...), []byte(marker)...)
	for len(body) < selfupdate.MaxAssetBytes/4 {
		body = append(body, 0)
	}
	return body
}

// fakeReleaseServer serves one release: SHA256SUMS and the platform
// asset, under selfupdate's URL shape.
type fakeReleaseServer struct {
	srv        *httptest.Server
	target     string
	asset      string
	assetBytes []byte
	noAsset    bool
}

func newFakeReleaseServer(t *testing.T, target string, asset []byte) *fakeReleaseServer {
	t.Helper()
	r := &fakeReleaseServer{target: target, asset: selfupdate.AssetName(target), assetBytes: asset}
	sum := sha256.Sum256(asset)
	sums := hex.EncodeToString(sum[:]) + "  cmesh-" + target + "-linux-otherarch\n" +
		hex.EncodeToString(sum[:]) + "  " + r.asset + "\n"
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch {
		case strings.HasSuffix(req.URL.Path, "/SHA256SUMS"):
			w.Write([]byte(sums))
		case strings.HasSuffix(req.URL.Path, "/"+r.asset) && !r.noAsset:
			w.Write(r.assetBytes)
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(r.srv.Close)
	return r
}
