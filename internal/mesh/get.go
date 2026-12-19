// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package mesh

// M5-27: THE PULL DIRECTION — `cmesh get` asks a member to SEND a file.
//
// send-to pushes INTO a member's inbox; get READS from a member's
// share root. The two are different powers: a push writes into
// bookkeeping the receiver controls, a pull reads the source's actual
// filesystem — so the source side defaults to DENY (no share root
// configured = every request refused with an actionable message; the
// operator widens it with --share-root, explicitly). This default is the
// opposite of exec's and is recorded in decisions with the reasoning: a
// read primitive scripts into a bulk exfiltration tool far more easily
// than an exec channel does.
//
// The wire is send-to's shapes reversed (design M5-27-GET-RESUME.md §1):
// a request line, a manifest line, a bare body, a verdict line. Resume
// rides the same two lines — no binary frames. Both carriers (the direct
// hello dispatch and the relay's open-record kind, which the trunk passes
// through verbatim) reach the same handler, because the business layer
// only ever sees a Session.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// KindFileGet pulls a file FROM a member. The source side validates the
// request against its share root; the pulling side verifies the manifest
// digest before anything is published.
const KindFileGet = "file-get"

// ErrGetSourceChanged says the source file is not the one an interrupted
// pull was taking: the caller deletes its local bookkeeping and redials
// with a zero offset rather than splice two files together.
var ErrGetSourceChanged = errors.New("mesh: the source file changed since the interrupted pull")

// PullRequest opens a get session: which file, and where the puller
// already has bytes.
type PullRequest struct {
	Path       string `json:"path"`
	ResumeFrom int64  `json:"resume_from,omitempty"`
}

// PullManifest is the source's answer: the file's identity and the
// offset it will actually stream from. ServeFrom clamps an out-of-range
// ResumeFrom instead of failing — a stale .part is the puller's
// bookkeeping problem, and the manifest comparison below catches it.
type PullManifest struct {
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
	ServeFrom int64  `json:"serve_from,omitempty"`
}

// resolveSharePath turns a requested path into one that provably lives
// inside the share root. EvalSymlinks resolves the WHOLE chain — a
// symlink planted inside the root that points at /etc/shadow resolves
// OUTSIDE it and is refused here, which is the containment that makes a
// read primitive safe to expose.
func resolveSharePath(verb, root, requested string) (string, error) {
	if requested == "" {
		return "", errors.New("mesh: " + verb + " needs a path")
	}
	if filepath.IsAbs(requested) {
		return "", fmt.Errorf("mesh: %s paths are relative to the share root", verb)
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	candidate := filepath.Join(absRoot, filepath.Clean(requested))
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", fmt.Errorf("mesh: %s %s: %w", verb, requested, err)
	}
	resolvedRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return "", err
	}
	if resolved != resolvedRoot && !strings.HasPrefix(resolved, resolvedRoot+string(filepath.Separator)) {
		return "", fmt.Errorf("mesh: %s %s escapes the share root", verb, requested)
	}
	return resolved, nil
}

// receiveGet serves ONE pull request: validate, manifest, stream from the
// agreed offset, and record the puller's verdict through OnGet.
//
// Deny-by-default is the contract: no share root configured means every
// request is refused, with the message that says how to open one.
func receiveGet(peerID identity.DeviceID, br *bufio.Reader, st Session, cfg ListenerConfig) error {
	if cfg.ShareRoot == "" {
		fmt.Fprintln(st, "err: this member shares no files (no --share-root configured)")
		return errors.New("mesh: get refused, no share root configured")
	}
	if _, err := os.Stat(cfg.ShareRoot); os.IsNotExist(err) {
		fmt.Fprintf(st, "err: share root %s does not exist (create it or pass --share-root)\n", cfg.ShareRoot)
		return fmt.Errorf("mesh: get refused, share root %s does not exist", cfg.ShareRoot)
	}
	cap := cfg.MaxFileBytes
	if cap <= 0 {
		cap = MaxFileBytes
	}
	_ = st.SetReadDeadline(time.Now().Add(fileAckTimeout))
	line, err := readLine(br, MaxHelloBytes)
	if err != nil {
		return err
	}
	_ = st.SetReadDeadline(time.Time{})
	var req PullRequest
	if err := json.Unmarshal(line, &req); err != nil {
		fmt.Fprintln(st, "err: bad pull request")
		return errors.New("mesh: bad pull request")
	}
	path, err := resolveSharePath("get", cfg.ShareRoot, req.Path)
	if err != nil {
		fmt.Fprintf(st, "err: %v\n", err)
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		fmt.Fprintf(st, "err: %v\n", err)
		return fmt.Errorf("mesh: get %s: %w", req.Path, err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		fmt.Fprintf(st, "err: %s is not a regular file\n", req.Path)
		return fmt.Errorf("mesh: get %s: not a regular file", req.Path)
	}
	if info.Size() > cap {
		fmt.Fprintf(st, "err: file exceeds receiver cap (%d > %d)\n", info.Size(), cap)
		return fmt.Errorf("mesh: get %s: %d bytes exceeds cap %d", req.Path, info.Size(), cap)
	}
	// The whole-file manifest is computed once per request: it IS the
	// transfer's terminal verification target, so no extra IO is spent on
	// it here (design §4).
	hash := sha256.New()
	if _, err := io.Copy(hash, io.NewSectionReader(f, 0, info.Size())); err != nil {
		return err
	}
	serveFrom := req.ResumeFrom
	if serveFrom < 0 || serveFrom > info.Size() {
		serveFrom = 0
	}
	manifest := PullManifest{
		Name:      filepath.Base(path),
		Size:      info.Size(),
		SHA256:    fmt.Sprintf("%x", hash.Sum(nil)),
		ServeFrom: serveFrom,
	}
	mline, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(st, "%s\n", mline); err != nil {
		return err
	}
	if serveFrom > 0 {
		if _, err := f.Seek(serveFrom, io.SeekStart); err != nil {
			return err
		}
	}
	// The body streams with the same chunked writes and rolling deadline
	// a push uses, so a dead puller surfaces within a minute of the last
	// progress. The puller reads an EXACT byte count (it knows the size
	// from the manifest), so no half-close is needed to end the body —
	// and this side's send direction must STAY OPEN for the ack line
	// after the verdict.
	if err := sendFileBody(context.Background(), st, f, info.Size()-serveFrom); err != nil {
		return fmt.Errorf("mesh: get %s: stream body: %w", req.Path, err)
	}

	_ = st.SetReadDeadline(time.Now().Add(fileVerdictTimeout))
	verdict, err := readLine(br, MaxHelloBytes)
	if err != nil {
		// The puller's outcome is the audit record even when its verdict
		// line never lands (a link that died in the last round trip): an
		// audit that only fires on success is a log that lies by omission.
		if cfg.OnGet != nil {
			cfg.OnGet(peerID, req.Path, fmt.Sprintf("no verdict: %v", err))
		}
		return fmt.Errorf("mesh: read pull verdict: %w", err)
	}
	if cfg.OnGet != nil {
		cfg.OnGet(peerID, req.Path, string(verdict))
	}
	// ACK the verdict: the puller must not close the link until the audit
	// has landed — a QUIC connection close discards in-flight stream
	// bytes, so "the puller saw our FIN" is not enough (that FIN left
	// before the verdict was even written). The ack line is the sync
	// point; the half-close after it ends this side cleanly.
	if _, err := fmt.Fprintln(st, "ok"); err != nil {
		return err
	}
	_ = st.Close()
	if !bytes.HasPrefix(verdict, []byte("done ")) {
		return fmt.Errorf("mesh: puller reported: %s", verdict)
	}
	return nil
}

// GetResult is what a completed pull reports to its caller.
type GetResult struct {
	Name       string
	Size       int64
	SHA256     string
	ResumeFrom int64
}

// recvFileBody receives the pull's body with the READ-side mirror of
// sendFileBody's rolling deadline: each chunk arms a fresh deadline, so
// a source that stops mid-transfer surfaces within a minute of the last
// progress instead of blocking on one giant read. The caller's own
// budget (ctx.Deadline) binds too — whichever is earlier wins the chunk.
func recvFileBody(ctx context.Context, st Session, br *bufio.Reader, dst io.Writer, size int64) error {
	buf := make([]byte, fileChunkSize)
	remaining := size
	for remaining > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := remaining
		if n > fileChunkSize {
			n = fileChunkSize
		}
		deadline := time.Now().Add(fileChunkWriteTimeout)
		if end, ok := ctx.Deadline(); ok && end.Before(deadline) {
			deadline = end
		}
		_ = st.SetReadDeadline(deadline)
		if _, err := io.ReadFull(br, buf[:n]); err != nil {
			return err
		}
		if _, err := dst.Write(buf[:n]); err != nil {
			return err
		}
		remaining -= n
	}
	_ = st.SetReadDeadline(time.Time{})
	return nil
}

// SendGetFile pulls `remote` (a path inside the TARGET's share root)
// into `out` on this machine, resuming from a local .part when one is
// there and its recorded digest still matches the source's manifest.
//
// The .part.meta sidecar carries the LAST attempt's manifest: it is what
// makes "the bytes on disk belong to the file I was pulling" checkable
// across process restarts, exactly the job the push ack's prefix hash
// does for pushes. A mismatch is a SOURCE CHANGE, and the answer is a
// clean restart — one redial with a zero offset, never a splice.
func SendGetFile(ctx context.Context, cfg DialConfig, remote, out string, force bool) (GetResult, error) {
	if remote == "" || out == "" {
		return GetResult{}, errors.New("mesh: get needs --remote and --out")
	}
	if strings.HasSuffix(strings.ToLower(out), ".part") {
		return GetResult{}, errors.New("mesh: refusing an --out that ends in .part (the puller's own bookkeeping suffix)")
	}
	if !force {
		if _, err := os.Stat(out); err == nil {
			return GetResult{}, fmt.Errorf("%s already exists (use --force to replace it)", out)
		} else if !os.IsNotExist(err) {
			return GetResult{}, err
		}
	}
	partPath := out + ".part"
	metaPath := partPath + ".meta"

	// What the LAST attempt left behind: the .part's size is the resume
	// offer; the meta is the identity check that happens once the
	// manifest arrives.
	resume := int64(0)
	if info, err := os.Stat(partPath); err == nil && info.Mode().IsRegular() {
		resume = info.Size()
	} else {
		// No usable part: stale bookkeeping goes now, not mid-handshake.
		_ = os.Remove(partPath)
		_ = os.Remove(metaPath)
	}

	res, err := getAttempt(ctx, cfg, remote, out, partPath, metaPath, force, resume)
	if errors.Is(err, ErrGetSourceChanged) {
		// The source moved under us. One clean retry from zero — bounded,
		// because a source that changes between attempts changes again
		// during them and the final hash will say so.
		_ = os.Remove(partPath)
		_ = os.Remove(metaPath)
		res, err = getAttempt(ctx, cfg, remote, out, partPath, metaPath, force, 0)
	}
	return res, err
}

// getAttempt runs ONE pull session: dial, request, manifest, body from
// the agreed offset, digest verdict, publish.
func getAttempt(ctx context.Context, cfg DialConfig, remote, out, partPath, metaPath string, force bool, resume int64) (GetResult, error) {
	cfg.Kind = KindFileGet
	link, _, err := dialViaPicker(ctx, cfg)
	if err != nil {
		return GetResult{}, err
	}
	defer link.Close()

	req, err := json.Marshal(PullRequest{Path: remote, ResumeFrom: resume})
	if err != nil {
		return GetResult{}, err
	}
	if _, err := fmt.Fprintf(link.Session(), "%s\n", req); err != nil {
		return GetResult{}, fmt.Errorf("mesh: send pull request: %w", err)
	}
	_ = link.Session().SetReadDeadline(time.Now().Add(fileAckTimeout))
	mline, err := readLine(link.br, MaxHelloBytes)
	if err != nil {
		return GetResult{}, fmt.Errorf("mesh: read pull manifest: %w", err)
	}
	_ = link.Session().SetReadDeadline(time.Time{})
	if bytes.HasPrefix(mline, []byte("err:")) {
		return GetResult{}, fmt.Errorf("remote refused: %s", mline)
	}
	var manifest PullManifest
	if err := json.Unmarshal(mline, &manifest); err != nil || manifest.Name == "" || manifest.Size < 0 || len(manifest.SHA256) != sha256.Size*2 {
		return GetResult{}, errors.New("mesh: bad pull manifest")
	}
	if manifest.ServeFrom < 0 || manifest.ServeFrom > manifest.Size {
		return GetResult{}, errors.New("mesh: bad serve offset in the manifest")
	}

	// The source clamped our offer; its count is the one that counts (it
	// is the one streaming). A clamp below what we offered truncates the
	// stale tail off the local part.
	if resume > manifest.ServeFrom {
		resume = manifest.ServeFrom
		if err := os.Truncate(partPath, resume); err != nil {
			return GetResult{}, err
		}
	}
	// RESUME IDENTITY: bytes on disk only continue a file the manifest
	// still describes. The meta sidecar holds the interrupted attempt's
	// manifest; anything else — no meta, different digest, different size,
	// resume past what the source offered — restarts from zero.
	if resume > 0 {
		valid := false
		if metaRaw, err := os.ReadFile(metaPath); err == nil {
			var meta PullManifest
			if json.Unmarshal(metaRaw, &meta) == nil && meta.SHA256 == manifest.SHA256 && meta.Size == manifest.Size {
				valid = true
			}
		}
		if !valid {
			return GetResult{}, ErrGetSourceChanged
		}
	}

	part, err := os.OpenFile(partPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return GetResult{}, err
	}
	hash := sha256.New()
	if resume > 0 {
		// The prefix already on disk is part of the digest — read it
		// through a section reader BEFORE positioning for the appends.
		if _, err := io.CopyN(hash, io.NewSectionReader(part, 0, resume), resume); err != nil {
			part.Close()
			return GetResult{}, fmt.Errorf("mesh: resume prefix unreadable: %w", err)
		}
		if _, err := part.Seek(resume, io.SeekStart); err != nil {
			part.Close()
			return GetResult{}, err
		}
	}
	if err := recvFileBody(ctx, link.Session(), link.br, io.MultiWriter(part, hash), manifest.Size-resume); err != nil {
		part.Close()
		// The manifest sidecar is written BEFORE returning, so the next
		// attempt can compare identities across the restart.
		_ = os.WriteFile(metaPath, mline, 0o600)
		return GetResult{ResumeFrom: resume}, fmt.Errorf(
			"mesh: transfer interrupted at %d/%d — re-run to resume: %w", resume, manifest.Size, err)
	}
	if err := part.Close(); err != nil {
		return GetResult{}, err
	}
	got := fmt.Sprintf("%x", hash.Sum(nil))
	if got != manifest.SHA256 {
		// A digest that does not match is not a resumable state: the next
		// attempt must start from zero, so the bookkeeping goes NOW.
		_ = os.Remove(partPath)
		_ = os.Remove(metaPath)
		return GetResult{}, fmt.Errorf(
			"mesh: pull integrity check failed (got %s, manifest %s)", got, manifest.SHA256)
	}
	if _, err := fmt.Fprintf(link.Session(), "done %s\n", manifest.SHA256); err != nil {
		return GetResult{}, fmt.Errorf("mesh: send pull verdict: %w", err)
	}
	// The verdict is the last line the SOURCE audits — and a QUIC
	// connection close discards in-flight stream bytes, so the puller
	// must NOT close until the source has consumed the verdict. The
	// source's "ok" ack line is that confirmation; wait for it, bounded.
	_ = link.Session().SetReadDeadline(time.Now().Add(fileVerdictTimeout))
	ack, err := readLine(link.br, MaxHelloBytes)
	if err != nil {
		return GetResult{}, fmt.Errorf("mesh: read pull ack: %w", err)
	}
	_ = link.Session().SetReadDeadline(time.Time{})
	if !bytes.Equal(bytes.TrimSpace(ack), []byte("ok")) {
		return GetResult{}, fmt.Errorf("mesh: bad pull ack: %s", ack)
	}
	if err := publishMeshNoClobber(partPath, out, force); err != nil {
		// The verified bytes stay in the .part: a retry that clears the
		// conflict (--force) resumes from them instead of re-pulling.
		return GetResult{}, err
	}
	_ = os.Remove(metaPath)
	return GetResult{Name: manifest.Name, Size: manifest.Size, SHA256: manifest.SHA256, ResumeFrom: resume}, nil
}
