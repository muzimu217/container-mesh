// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package selfupdate

// The restart half of an update: what the NEW process does when it
// comes up, and what puts the previous build back when it cannot.
//
// A member is restarted by its supervisor, never by this code: after
// the swap the member leaves the network and exits with
// RestartExitCode, and whatever keeps the member running (a systemd
// unit with Restart=, a container restart policy) starts the new build.
// A process cannot hand its own place to a new binary without spawning
// or exec'ing it, and this package does neither — the restart is the
// supervisor's one job. A member that nothing supervises has to be
// started again by hand after an update; that is said in the CLI's
// output, not hidden.
//
// The bookkeeping lives in the state directory (update.pending.json,
// update.history.jsonl, update.rollback-notice.json). A pending marker
// says "the binary at Exe is the release named Version, and it has not
// confirmed yet". Three events close it:
//
//	confirmed     the new build joined the network as a member
//	rolled-back   the new build did not get that far, and the previous
//	              build (Exe.prev) was put back on disk
//	cleared       the marker did not describe the binary that is
//	              running (a swap that never completed, a binary moved
//	              by hand)
//
// Rollback has two triggers, both automatic:
//
//   - the join START fails while the marker is pending (FailStartup):
//     the error is the new build's; the previous build is put back on
//     disk and the process exits with RestartExitCode, so a supervised
//     member is running the old build again on the next start;
//   - the new build starts, never confirms, and is started AGAIN
//     (InspectBoot): a crash cannot be caught in-process, but the
//     second start is the evidence of one. Boots counts starts; two
//     without a confirmation roll back.
//
// A marker is only trusted when the binary on disk hashes to the digest
// it records: bookkeeping that does not describe reality is discarded,
// never acted on.
//
// What is NOT covered, and is said to be: a new build that crashes at
// start on a machine where nothing restarts it. The rollback copy stays
// on disk (Exe.prev), the next start rolls back, and putting it back by
// hand is one mv.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/muzimu217/container-mesh/internal/version"
)

// RestartExitCode is the exit code a member uses when it leaves so that
// its supervisor starts the new build. It is non-zero on purpose: the
// shipped units restart on failure (Restart=on-failure), and a clean
// exit would simply stop the member.
const RestartExitCode = 3

const (
	markerFile  = "update.pending.json"
	historyFile = "update.history.jsonl"
	noticeFile  = "update.rollback-notice.json"

	// maxRollbackStarts is the start count at which a pending marker
	// means "this build never confirmed": the first start is the one
	// after the swap, the second is a restart after it went away.
	maxRollbackStarts = 2
)

// History events.
const (
	EventSwapped    = "swapped"
	EventConfirmed  = "confirmed"
	EventRolledBack = "rolled-back"
	EventCleared    = "cleared"
)

// Marker is the pending update: what is installed, where the previous
// build is, and how many times it has been started.
type Marker struct {
	Version   string    `json:"version"`
	SHA256    string    `json:"sha256"`
	From      string    `json:"from"`
	Requester string    `json:"requester,omitempty"`
	Exe       string    `json:"exe"`
	Prev      string    `json:"prev"`
	StartedAt time.Time `json:"started_at"`
	Boots     int       `json:"boots"`
}

// Entry is one line of the history: the audit trail of updates on this
// member, appended and never rewritten.
type Entry struct {
	Event     string    `json:"event"`
	Version   string    `json:"version"`
	From      string    `json:"from,omitempty"`
	SHA256    string    `json:"sha256,omitempty"`
	Requester string    `json:"requester,omitempty"`
	Reason    string    `json:"reason,omitempty"`
	At        time.Time `json:"at"`
}

// Status is what a `status` question answers: the running version, a
// pending marker, the rollback copy, and the last history entry.
type Status struct {
	Version  string  `json:"version"`
	Release  bool    `json:"release"`
	Pending  *Marker `json:"pending,omitempty"`
	Prev     string  `json:"prev,omitempty"`
	Last     *Entry  `json:"last,omitempty"`
	Disabled bool    `json:"disabled"`
}

// Boot is what a process learns about itself at start.
type Boot struct {
	// Exe is the running binary's path.
	Exe string
	// Dir is the bookkeeping directory.
	Dir string
	// Marker is the pending update, when one describes THIS binary.
	Marker *Marker
	// Rollback is set when the marker says the new build never
	// confirmed: the previous build must be put back before serving.
	Rollback bool
	// Notice is the record of a rollback that happened just before this
	// start — this process is the previous build, brought back. It is
	// consumed here (read and removed), so it is reported exactly once.
	Notice *Entry
}

// bookkeepingDir is where the marker and the history live.
func bookkeepingDir(stateDir string) string {
	if stateDir != "" {
		return stateDir
	}
	exe, err := CurrentExe()
	if err != nil {
		return "."
	}
	return filepath.Dir(exe)
}

func (a *Applier) bookkeepingDir() string { return bookkeepingDir(a.StateDir) }

func markerPath(dir string) string    { return filepath.Join(dir, markerFile) }
func historyPath(dir string) string   { return filepath.Join(dir, historyFile) }
func noticePath(dir string) string    { return filepath.Join(dir, noticeFile) }
func (a *Applier) markerPath() string { return markerPath(a.bookkeepingDir()) }

// writeJSONAtomic writes v as JSON through a temporary file and a
// rename, so a crash mid-write never leaves a half marker behind.
func writeJSONAtomic(path string, v any) error {
	blob, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(blob, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func readMarker(dir string) *Marker {
	blob, err := os.ReadFile(markerPath(dir))
	if err != nil {
		return nil
	}
	var m Marker
	if json.Unmarshal(blob, &m) != nil || m.Version == "" || m.SHA256 == "" || m.Exe == "" {
		return nil
	}
	return &m
}

func (a *Applier) writeMarker(m *Marker) error {
	if err := writeJSONAtomic(a.markerPath(), m); err != nil {
		return fail("swap", "cannot write the update marker: %w", err)
	}
	a.appendHistory(Entry{Event: EventSwapped, Version: m.Version, From: m.From, SHA256: m.SHA256, Requester: m.Requester})
	return nil
}

func (a *Applier) removeMarker() error { return os.Remove(a.markerPath()) }

// appendHistory adds one line to the audit trail. A history that cannot
// be written is not an update failure; the error is returned so the
// caller can log it.
func (a *Applier) appendHistory(e Entry) error {
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}
	blob, err := json.Marshal(e)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(historyPath(a.bookkeepingDir()), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(blob, '\n'))
	return err
}

// lastEntry is the last line of the history.
func lastEntry(dir string) *Entry {
	blob, err := os.ReadFile(historyPath(dir))
	if err != nil || len(blob) == 0 {
		return nil
	}
	start := 0
	var last *Entry
	for i := 0; i <= len(blob); i++ {
		if i != len(blob) && blob[i] != '\n' {
			continue
		}
		if i > start {
			var e Entry
			if json.Unmarshal(blob[start:i], &e) == nil && e.Event != "" {
				last = &e
			}
		}
		start = i + 1
	}
	return last
}

// fileSHA256 hashes a file whole.
func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// markerMatches reports whether m describes the binary at exe: same
// paths, and the bytes hash to the recorded digest.
func markerMatches(m *Marker, exe string) bool {
	if m.Exe != exe || m.Prev != PrevPath(exe) {
		return false
	}
	got, err := fileSHA256(exe)
	return err == nil && got == m.SHA256
}

// State is this process's update bookkeeping: its binary and the
// directory the marker and the history live in.
type State struct {
	Exe string
	Dir string
}

// Open resolves the running binary and its bookkeeping directory.
func Open(stateDir string) (*State, error) {
	exe, err := CurrentExe()
	if err != nil {
		return nil, fail("locate", "cannot find this binary's path: %w", err)
	}
	return &State{Exe: exe, Dir: bookkeepingDir(stateDir)}, nil
}

// InspectBoot reads the bookkeeping for the process that is starting.
//
// A valid pending marker's start count is incremented and saved here —
// BEFORE anything else runs — because "started twice without confirming"
// is the crash evidence this start acts on.
func (s *State) InspectBoot() Boot {
	b := Boot{Dir: s.Dir}
	// A rollback notice is for whoever starts next: this process.
	if blob, err := os.ReadFile(noticePath(s.Dir)); err == nil {
		var e Entry
		if json.Unmarshal(blob, &e) == nil && e.Event == EventRolledBack {
			b.Notice = &e
		}
		_ = os.Remove(noticePath(s.Dir))
	}
	a := &Applier{Exe: s.Exe, StateDir: s.Dir}
	m := readMarker(s.Dir)
	if m == nil {
		return b
	}
	if !markerMatches(m, s.Exe) {
		// Not about this binary: a swap that did not complete, or a
		// binary moved by hand. Discard it and say so in the history.
		_ = a.removeMarker()
		_ = a.appendHistory(Entry{Event: EventCleared, Version: m.Version, SHA256: m.SHA256,
			Reason: "the marker did not describe the running binary (incomplete swap, or the binary was moved by hand)"})
		return b
	}
	m.Boots++
	_ = writeJSONAtomic(markerPath(s.Dir), m)
	b.Marker = m
	b.Rollback = m.Boots >= maxRollbackStarts
	return b
}

// Confirm closes a pending update as successful: the new build is
// running as a member. It returns the confirmed entry, or nil when
// nothing was pending.
func (s *State) Confirm() (*Entry, error) {
	a := &Applier{Exe: s.Exe, StateDir: s.Dir}
	m := readMarker(s.Dir)
	if m == nil {
		return nil, nil
	}
	if !markerMatches(m, s.Exe) {
		_ = a.removeMarker()
		return nil, nil
	}
	e := Entry{Event: EventConfirmed, Version: m.Version, From: m.From, SHA256: m.SHA256, Requester: m.Requester}
	if err := a.appendHistory(e); err != nil {
		return nil, err
	}
	if err := a.removeMarker(); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	return &e, nil
}

// rollback puts the previous build back on disk, records why, and
// leaves the notice the next start reports.
func (s *State) rollback(m *Marker, reason string) (*Entry, error) {
	if err := restorePrev(s.Exe, m.Prev); err != nil {
		return nil, err
	}
	a := &Applier{Exe: s.Exe, StateDir: s.Dir}
	e := Entry{Event: EventRolledBack, Version: m.Version, From: m.From, SHA256: m.SHA256, Requester: m.Requester, Reason: reason, At: time.Now().UTC()}
	if err := a.appendHistory(e); err != nil {
		return nil, err
	}
	if err := writeJSONAtomic(noticePath(s.Dir), &e); err != nil {
		return nil, err
	}
	if err := a.removeMarker(); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	return &e, nil
}

// Rollback is the second-start path: the new build never confirmed and
// was started again, so the previous build is put back on disk. The
// caller then exits with RestartExitCode — this process is still the
// new build in memory, and must not keep serving.
func (s *State) Rollback(b Boot, reason string) (*Entry, error) {
	if b.Marker == nil {
		return nil, errors.New("selfupdate: no pending update to roll back")
	}
	e, err := s.rollback(b.Marker, reason)
	if err != nil {
		return nil, fmt.Errorf("putting the previous build back: %w", err)
	}
	return e, nil
}

// FailStartup handles a join that failed to start while an update is
// pending. When nothing is pending the cause is returned unchanged and
// rolledBack is nil: a plain failure. When an update is pending the
// previous build is put back on disk, rolledBack says why, and the
// caller exits with RestartExitCode. A non-nil err means the rollback
// itself failed and the cause is still the thing to report.
func (s *State) FailStartup(cause error) (rolledBack *Entry, err error) {
	b := s.InspectBoot()
	if b.Marker == nil {
		return nil, cause
	}
	e, rerr := s.rollback(b.Marker, "the new build failed to start: "+cause.Error())
	if rerr != nil {
		return nil, fmt.Errorf("update to %s failed to start (%v), and putting the previous build back failed: %w", b.Marker.Version, cause, rerr)
	}
	return e, nil
}

// Status answers the `status` question for this process.
func (s *State) Status(disabled bool) Status {
	st := Status{Version: version.Version, Release: version.IsRelease(version.Version), Disabled: disabled, Last: lastEntry(s.Dir)}
	if _, err := os.Stat(PrevPath(s.Exe)); err == nil {
		st.Prev = PrevPath(s.Exe)
	}
	if m := readMarker(s.Dir); m != nil && markerMatches(m, s.Exe) {
		st.Pending = m
	}
	return st
}

// defaultTransport is the outbound HTTP transport when the caller gives
// none: direct (no environment proxy — the CLI's convention), verified
// TLS, bounded waits.
func defaultTransport() http.RoundTripper {
	dialer := &net.Dialer{Timeout: fetchTimeout, KeepAlive: 30 * time.Second}
	return &http.Transport{
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   fetchTimeout,
		ResponseHeaderTimeout: fetchTimeout,
		MaxIdleConns:          2,
		IdleConnTimeout:       30 * time.Second,
	}
}
