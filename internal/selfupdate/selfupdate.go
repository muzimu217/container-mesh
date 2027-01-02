// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

// Package selfupdate replaces THIS process's binary with an official
// release build (M5-29 / R-6.9 ①).
//
// The sequence is the requirement's, in order, and every check happens
// BEFORE the running binary is touched:
//
//	manifest   fetch the release's SHA256SUMS for the target version
//	download   fetch this platform's asset next to the running binary
//	verify     the asset's sha256 must equal the manifest line
//	format     the bytes must be an executable image for this platform
//	swap       atomically move it over the running binary; the old bytes
//	           stay beside it as the rollback copy (<exe>.prev)
//	restart    the member leaves the network and exits with
//	           RestartExitCode; its supervisor starts the new build
//
// A failure in any step before the swap leaves the running binary and
// every file it owns exactly as they were. The downloaded bytes are
// never executed by this process — they are checked by digest and by
// format, and the first time they run is the restart. After the swap a
// pending marker drives the restart: the new build confirms itself once
// it is running as a member, and a build that cannot get that far is
// rolled back to the rollback copy (see boot.go).
//
// Trust boundary: the bytes are trusted because their digest is listed
// in the manifest of the configured release source, fetched over TLS.
// The source is the member's own configuration — a remote trigger names
// a VERSION, never a URL — so the trigger can choose which official
// release to move to, and nothing else.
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
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/muzimu217/container-mesh/internal/version"
)

// DefaultSource is the official release download base. A fork or a
// mirror overrides it (join --update-source / CMESH_UPDATE_SOURCE).
const DefaultSource = "https://github.com/muzimu217/container-mesh/releases/download"

// Limits. The binary is a few tens of MiB; a body past the cap is not
// one of ours.
const (
	// MaxAssetBytes caps one downloaded asset.
	MaxAssetBytes = 128 << 20
	// MaxManifestBytes caps the SHA256SUMS file.
	MaxManifestBytes = 1 << 20
	// minAssetBytes is below any real cmesh build: an error page saved
	// under an asset's name is caught here, before any hashing.
	minAssetBytes = 1 << 20
	// fetchTimeout bounds connecting and waiting for headers on each
	// request; the body is bounded by the caller's context.
	fetchTimeout = 30 * time.Second
)

// ErrInProgress says another update of this process is already running.
var ErrInProgress = errors.New("an update is already in progress")

// Error is a failed step. Stage names the step, so the operator hears
// WHERE it broke and not only that it did.
type Error struct {
	Stage string
	Err   error
}

func (e *Error) Error() string { return e.Stage + ": " + e.Err.Error() }
func (e *Error) Unwrap() error { return e.Err }

func fail(stage string, format string, args ...any) error {
	return &Error{Stage: stage, Err: fmt.Errorf(format, args...)}
}

// Progress is one step reported while an update runs.
type Progress struct {
	Stage  string `json:"stage"`
	Detail string `json:"detail"`
}

// Result is what a completed swap reports. The process is still the OLD
// binary when Apply returns; Restart is what replaces it.
type Result struct {
	Version string
	SHA256  string
	From    string
	Size    int64
	Prev    string
}

// Applier updates the binary of the process that calls it. The
// Transport field is the seam the tests replace; everything else is real.
type Applier struct {
	// Exe is the path of the running binary.
	Exe string
	// StateDir holds the update bookkeeping (marker, history); empty
	// puts it beside the binary.
	StateDir string
	// Source is the release base URL; empty = DefaultSource.
	Source string
	// Transport fetches the release files; nil = the default client.
	Transport http.RoundTripper
}

// NewApplier resolves the running binary's path. On Linux a binary that
// was replaced on disk reports "<path> (deleted)" — the suffix is
// stripped, because the PATH is what is being replaced, not the inode.
func NewApplier(stateDir, source string, transport http.RoundTripper) (*Applier, error) {
	exe, err := CurrentExe()
	if err != nil {
		return nil, fail("locate", "cannot find this binary's path: %w", err)
	}
	return &Applier{Exe: exe, StateDir: stateDir, Source: source, Transport: transport}, nil
}

// CurrentExe is the path of the running binary, symlinks resolved and
// without Linux's " (deleted)" marker.
func CurrentExe() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	exe = strings.TrimSuffix(exe, " (deleted)")
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return exe, nil
}

func (a *Applier) source() string {
	if s := strings.TrimSpace(a.Source); s != "" {
		return strings.TrimRight(s, "/")
	}
	return DefaultSource
}

// AssetName is the release asset for this platform (tools/mkrelease's
// naming): cmesh-<version>-<os>-<arch>[.exe].
func AssetName(target string) string {
	name := "cmesh-" + target + "-" + runtime.GOOS + "-" + runtime.GOARCH
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return name
}

// TempPath is where the download lands: beside the binary, so the swap
// is a rename on one filesystem. The .exe suffix on Windows is what
// makes a file there executable; the name is ours by construction.
func TempPath(exe, target string) string {
	name := "." + filepath.Base(exe) + ".update-" + target + ".tmp"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(filepath.Dir(exe), name)
}

// PrevPath is the rollback copy of exe.
func PrevPath(exe string) string { return exe + ".prev" }

// inProgress is the process-wide guard: two triggers at once would race
// the rename.
var inProgress atomic.Bool

// Apply fetches, verifies and swaps in the target release. The notify
// callback receives each step as it completes; nil is silent.
func (a *Applier) Apply(ctx context.Context, target, requester string, notify func(Progress)) (*Result, error) {
	return a.apply(ctx, target, requester, false, notify)
}

// Check runs every step of an update up to and including the format
// check, and touches nothing: the same release is fetched, verified and
// inspected, then the download is deleted. It answers "would an update
// to this version succeed here" without committing one.
func (a *Applier) Check(ctx context.Context, target string, notify func(Progress)) (*Result, error) {
	return a.apply(ctx, target, "", true, notify)
}

func (a *Applier) apply(ctx context.Context, target, requester string, checkOnly bool, notify func(Progress)) (*Result, error) {
	step := func(stage, format string, args ...any) {
		if notify != nil {
			notify(Progress{Stage: stage, Detail: fmt.Sprintf(format, args...)})
		}
	}
	if !version.IsRelease(target) {
		return nil, fail("request", "%q is not a release version (expected vX.Y.Z)", target)
	}
	if !version.IsRelease(version.Version) {
		return nil, fail("request", "this build reports version %q, which is not a release version; it is updated by hand", version.Version)
	}
	cmp, err := version.Compare(target, version.Version)
	if err != nil {
		return nil, fail("request", "%v", err)
	}
	if cmp <= 0 {
		return nil, fail("request", "version %s is not newer than the running %s; a remote update only moves forward (downgrade and reinstall are the operator's, by hand)", target, version.Version)
	}
	if !inProgress.CompareAndSwap(false, true) {
		return nil, &Error{Stage: "request", Err: ErrInProgress}
	}
	defer inProgress.Store(false)

	info, err := os.Stat(a.Exe)
	if err != nil {
		return nil, fail("locate", "cannot stat the running binary %s: %w", a.Exe, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fail("locate", "%s is not a regular file", a.Exe)
	}
	asset := AssetName(target)
	client := &http.Client{Transport: a.Transport}
	if a.Transport == nil {
		client.Transport = defaultTransport()
	}

	// 1. The manifest of the TARGET release: it is the only thing the
	//    bytes are trusted against.
	step("manifest", "fetching the checksum list for %s", target)
	want, err := a.fetchManifest(ctx, client, target, asset)
	if err != nil {
		return nil, err
	}
	step("manifest", "checksum %s…  %s", want[:16], asset)

	// 2. The asset.
	tmp := TempPath(a.Exe, target)
	_ = os.Remove(tmp)
	step("download", "downloading %s", asset)
	got, size, err := a.download(ctx, client, target, asset, tmp)
	if err != nil {
		_ = os.Remove(tmp)
		return nil, err
	}
	step("download", "%d bytes", size)

	// 3. The digest.
	if got != want {
		_ = os.Remove(tmp)
		return nil, fail("verify", "sha256 mismatch: manifest %s, downloaded %s — nothing was changed", want, got)
	}
	step("verify", "sha256 matches the release manifest")

	// 4. The bytes must be an executable image for THIS platform.
	if err := CheckFormat(tmp); err != nil {
		_ = os.Remove(tmp)
		return nil, fail("format", "%v — nothing was changed", err)
	}
	step("format", "%s/%s executable image", runtime.GOOS, runtime.GOARCH)

	// The check ends here: everything it did is reversible by deletion,
	// and the download goes now.
	if checkOnly {
		_ = os.Remove(tmp)
		return &Result{Version: target, SHA256: want, Size: size}, nil
	}

	if err := os.Chmod(tmp, info.Mode().Perm()|0o700); err != nil {
		_ = os.Remove(tmp)
		return nil, fail("swap", "cannot make the downloaded binary executable: %w", err)
	}

	// 5. Bookkeeping first, then the swap: a marker whose digest does
	//    not match the binary is discarded at the next start, while a
	//    swapped binary without a marker has no rollback protection.
	prev := PrevPath(a.Exe)
	m := Marker{
		Version: target, SHA256: want, From: version.Version, Requester: requester,
		Prev: prev, Exe: a.Exe, StartedAt: time.Now().UTC(),
	}
	if err := a.writeMarker(&m); err != nil {
		_ = os.Remove(tmp)
		return nil, err
	}
	if err := swapBinary(a.Exe, tmp, prev); err != nil {
		_ = a.removeMarker()
		_ = os.Remove(tmp)
		return nil, fail("swap", "%w — the running binary is unchanged", err)
	}
	step("swap", "installed; the previous build is kept at %s", prev)
	return &Result{Version: target, SHA256: want, From: m.From, Size: size, Prev: prev}, nil
}

// Undo puts the rollback copy back after a swap whose restart could
// not be requested, and records why. It is the caller's answer when
// nothing will start the new build — no supervisor to exit into.
func (a *Applier) Undo(res *Result, reason string) error {
	if err := restorePrev(a.Exe, res.Prev); err != nil {
		return err
	}
	a.appendHistory(Entry{Event: EventRolledBack, Version: res.Version, From: res.From, SHA256: res.SHA256, Reason: reason})
	return a.removeMarker()
}

// fetchManifest returns the manifest digest of asset in the target
// release. The asset must be listed: a release without a build for this
// platform is refused, never substituted.
func (a *Applier) fetchManifest(ctx context.Context, client *http.Client, target, asset string) (string, error) {
	var buf bytes.Buffer
	if _, err := a.get(ctx, client, a.source()+"/"+target+"/SHA256SUMS", &buf, MaxManifestBytes); err != nil {
		return "", &Error{Stage: "manifest", Err: err}
	}
	sum, err := manifestDigest(buf.String(), asset)
	if err != nil {
		return "", &Error{Stage: "manifest", Err: err}
	}
	return sum, nil
}

// manifestDigest finds asset's sha256 in a SHA256SUMS body. The format
// is tools/mkrelease's — "<hex>  <name>", one per line — and the ` *`
// variant some sha256 tools write is accepted too. Only an EXACT name
// match counts: "cmesh-v1.0.0-linux-amd64" must not be satisfied by
// "cmesh-v1.0.0-linux-amd64.tar.gz".
func manifestDigest(body, asset string) (string, error) {
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimRight(line, "\r")
		if len(line) < 67 || line[64] != ' ' {
			continue
		}
		sum, name := line[:64], strings.TrimLeft(line[64:], " *")
		if name != asset {
			continue
		}
		if _, err := hex.DecodeString(sum); err != nil {
			return "", fmt.Errorf("the checksum for %s in the release manifest is not a sha256 digest", asset)
		}
		return sum, nil
	}
	return "", fmt.Errorf("the release has no %s build (this machine is %s/%s)", asset, runtime.GOOS, runtime.GOARCH)
}

// download fetches the asset into dst and returns its digest and size.
func (a *Applier) download(ctx context.Context, client *http.Client, target, asset, dst string) (string, int64, error) {
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
	if err != nil {
		return "", 0, fail("download", "cannot write beside the running binary (%s): %w — the directory must be writable by the member's own user", filepath.Dir(dst), err)
	}
	hash := sha256.New()
	n, err := a.get(ctx, client, a.source()+"/"+target+"/"+asset, io.MultiWriter(f, hash), MaxAssetBytes)
	cerr := f.Close()
	if err != nil {
		return "", 0, &Error{Stage: "download", Err: err}
	}
	if cerr != nil {
		return "", 0, fail("download", "writing %s: %w", dst, cerr)
	}
	if n < minAssetBytes {
		return "", 0, fail("verify", "the downloaded asset is %d bytes, too small to be a cmesh binary — nothing was changed", n)
	}
	return hex.EncodeToString(hash.Sum(nil)), n, nil
}

// get does one GET and streams the body into dst, refusing a body past
// cap. Connecting and waiting for the headers are bounded by the
// transport (its ResponseHeaderTimeout); the body is bounded by ctx.
func (a *Applier) get(ctx context.Context, client *http.Client, url string, dst io.Writer, cap int64) (int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", "cmesh/"+version.Version)
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("HTTP %d from %s", resp.StatusCode, url)
	}
	n, err := io.Copy(dst, io.LimitReader(resp.Body, cap+1))
	if err != nil {
		return n, err
	}
	if n > cap {
		return n, fmt.Errorf("the response from %s is larger than %d bytes", url, cap)
	}
	return n, nil
}
