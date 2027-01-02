// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package mesh

// M5-29: THE REMOTE TRIGGER — one member tells another to update itself.
//
// The session carries a VERSION and nothing else. The receiving member
// fetches the release from ITS OWN configured source, verifies it
// against that release's checksum list, swaps its binary and restarts
// under its supervisor (internal/selfupdate). The trigger cannot hand
// over bytes, a URL or a command: it picks which official release the
// member moves to, and everything after that decision is the member's
// own, locally verified work.
//
// Consent is explicit and separate (R-6.9: the update channel is
// DECOUPLED from the exec switch):
//
//   - a member takes update sessions only when it was started with
//     --update-ack (ListenerConfig.UpdateAck). Default is refuse, with
//     a message that names the flag — the same shape as exec's
//     refusal, a different flag.
//   - --no-exec does NOT refuse updates. A member that takes no remote
//     commands may still be told to update itself; that is exactly the
//     combination "locked down, but kept current" (decisions.md D87).
//
// The wire is the run verb's shapes: a request line, text progress
// frames, an exit frame. `--check` runs every step up to and including
// the format check and touches nothing — the trigger can ask a member
// whether an update would succeed before committing it.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
	"unicode/utf8"

	"github.com/muzimu217/container-mesh/internal/identity"
	"github.com/muzimu217/container-mesh/internal/selfupdate"
)

// KindUpdate asks a member to update its own binary.
const KindUpdate = "update"

// UpdateRequest opens an update session.
type UpdateRequest struct {
	// Target is the release version to move to (vX.Y.Z).
	Target string `json:"target"`
	// Check runs everything but the swap and the restart.
	Check bool `json:"check,omitempty"`
}

// update timeouts. The whole session is bounded by the caller's
// context; these bound the individual reads, so a member that stops
// talking surfaces instead of wedging the trigger.
const (
	updateRequestTimeout = 10 * time.Second
	updateFrameTimeout   = 2 * time.Minute // a slow download is normal; a silent member is not
	// updateExitRefused: the member does not take remote updates. The
	// exec family's refusal code (126) with its own message.
	updateExitRefused = 126
	// updateExitFailed: the update was accepted and then failed. Every
	// pre-swap failure leaves the member untouched, so this is "try
	// again / read the reason", not "the member is broken".
	updateExitFailed = 1
)

// updateRefusedMessage names the flag behind the refusal, the same
// shape as the exec and run refusals.
const updateRefusedMessage = "update refused: this member does not accept remote updates (it was not started with --update-ack)\n"

// updateFrame is one progress frame: a tag byte, then text.
const (
	updateTagProgress = 'P'
	updateTagExit     = 'X'
)

func writeUpdateFrame(w io.Writer, tag byte, text string) error {
	return writeFrame(w, append([]byte{tag}, text...))
}

func writeUpdateExit(w io.Writer, code int) error {
	return writeFrame(w, []byte{updateTagExit, byte(code), 0, 0, 0})
}

func readUpdateFrame(br *bufio.Reader) (byte, string, error) {
	frame, err := readFrame(br, maxRunFrame)
	if err != nil {
		return 0, "", err
	}
	if len(frame) == 0 {
		return 0, "", errors.New("mesh: empty update frame")
	}
	return frame[0], string(frame[1:]), nil
}

// receiveUpdate serves one update session.
//
// The requester's identity is stamped into the member's own audit
// record through OnUpdate before any work starts — the member logs WHO
// asked even when the answer is a refusal, because an update attempt
// is worth a line whatever the outcome.
func receiveUpdate(peerID identity.DeviceID, br *bufio.Reader, st Session, cfg ListenerConfig) error {
	_ = st.SetReadDeadline(time.Now().Add(updateRequestTimeout))
	line, err := readLine(br, maxRunArgv)
	_ = st.SetReadDeadline(time.Time{})
	if !cfg.UpdateAck {
		// Refused before the request is unpacked, like the exec refusal:
		// what an update-closed member answers does not depend on what
		// was asked.
		fail := func() {
			_ = writeUpdateFrame(st, updateTagProgress, updateRefusedMessage)
			_ = writeUpdateExit(st, updateExitRefused)
		}
		if cfg.OnUpdate != nil {
			cfg.OnUpdate(peerID, "refused: not started with --update-ack")
		}
		fail()
		if err != nil {
			return fmt.Errorf("mesh: update request: %w", err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("mesh: update request: %w", err)
	}
	if !utf8.Valid(line) {
		return refusedUpdate(st, updateExitRefused, "update: bad request: the request is not valid UTF-8\n", peerID, cfg)
	}
	var req UpdateRequest
	if err := json.Unmarshal(line, &req); err != nil || req.Target == "" {
		return refusedUpdate(st, updateExitRefused, "update: bad request: it names no version\n", peerID, cfg)
	}
	verb := "update to " + req.Target
	if req.Check {
		verb = "check of " + req.Target
	}
	if cfg.OnUpdate != nil {
		cfg.OnUpdate(peerID, verb)
	}

	// The swap needs the binary directory writable by this user, the
	// state dir for the bookkeeping, and a source — the member's own
	// configuration supplies all three; the request supplies only the
	// version.
	applier, err := newMemberApplier(cfg)
	if err != nil {
		_ = writeUpdateFrame(st, updateTagProgress, "update: "+err.Error()+"\n")
		_ = writeUpdateExit(st, updateExitFailed)
		return nil
	}

	progress := func(p selfupdate.Progress) {
		_ = writeUpdateFrame(st, updateTagProgress, p.Stage+": "+p.Detail+"\n")
	}

	// The session is one shot: the context is the caller's (the link's
	// read path), and a lost link must not leave the member half-updated
	// — it cannot: every step before the swap is reversible by deletion,
	// and the swap itself is atomic.
	if req.Check {
		if _, err := applier.Check(context.Background(), req.Target, progress); err != nil {
			_ = writeUpdateFrame(st, updateTagProgress, "check failed: "+err.Error()+"\n")
			_ = writeUpdateExit(st, updateExitFailed)
			return nil
		}
		_ = writeUpdateFrame(st, updateTagProgress, "check ok: the update would be fetched, verified and installed (nothing was changed)\n")
		_ = writeUpdateExit(st, 0)
		return nil
	}

	res, err := applier.Apply(context.Background(), req.Target, string(peerID), progress)
	if err != nil {
		_ = writeUpdateFrame(st, updateTagProgress, "update failed: "+err.Error()+"\n")
		_ = writeUpdateExit(st, updateExitFailed)
		return nil
	}

	// Swapped. The exit frame is the LAST thing written, because what
	// follows is the end of this process: the member leaves the network
	// and exits with RestartExitCode, and its supervisor starts the new
	// build. A member with no supervisor goes down here, and the trigger
	// says so — that is the deal --update-ack signs up for, and it is
	// why the flag exists at all.
	_ = writeUpdateFrame(st, updateTagProgress,
		fmt.Sprintf("installed %s (sha256 %s…); leaving the network now — the member must be restarted by its supervisor (exit code %d)\n",
			res.Version, res.SHA256[:12], selfupdate.RestartExitCode))
	_ = writeUpdateExit(st, selfupdate.RestartExitCode)
	if cfg.OnLeaveForUpdate != nil {
		// Asynchronous, so the exit frame is flushed before the
		// departure begins.
		go cfg.OnLeaveForUpdate(res.Version)
	}
	return errLeaveForUpdate
}

// errLeaveForUpdate tells the session's caller (the listener and the
// trunk) that the process is about to exit on purpose: the error must
// not be reported as a failure of the member.
var errLeaveForUpdate = errors.New("mesh: leaving for an update")

// IsLeaveForUpdate reports whether err is the deliberate exit of an
// updated member.
func IsLeaveForUpdate(err error) bool { return errors.Is(err, errLeaveForUpdate) }

// refusedUpdate answers a malformed request; the peer is audited even
// here — a malformed update attempt is still an update attempt.
func refusedUpdate(st Session, code int, msg string, peerID identity.DeviceID, cfg ListenerConfig) error {
	if cfg.OnUpdate != nil {
		cfg.OnUpdate(peerID, "bad request")
	}
	_ = writeUpdateFrame(st, updateTagProgress, msg)
	_ = writeUpdateExit(st, code)
	return nil
}

// SendUpdate asks a member to update itself and streams its progress
// to this process's stderr, returning the member's exit code.
//
// The member's exit code RestartExitCode means the swap is DONE and the
// member is walking out of the network to be restarted; any supervisor
// watching it brings the new build up. 0 means the check passed
// (--check). Anything else is a failure whose reason was streamed here.
func SendUpdate(ctx context.Context, cfg DialConfig, target string, check bool, out io.Writer) (int, error) {
	if out == nil {
		out = io.Discard
	}
	cfg.Kind = KindUpdate
	link, _, err := dialViaPicker(ctx, cfg)
	if err != nil {
		return 2, err
	}
	defer link.Close()

	req, err := json.Marshal(UpdateRequest{Target: target, Check: check})
	if err != nil {
		return 2, err
	}
	if _, err := fmt.Fprintf(link.Session(), "%s\n", req); err != nil {
		return 2, fmt.Errorf("mesh: send update request: %w", err)
	}

	for {
		_ = link.Session().SetReadDeadline(time.Now().Add(updateFrameTimeout))
		tag, text, err := readUpdateFrame(link.br)
		_ = link.Session().SetReadDeadline(time.Time{})
		if err != nil {
			// A member that swapped successfully exits without another
			// word after its exit frame; a stream that ends with NO exit
			// frame means it went away mid-update — the member is
			// untouched (pre-swap) or restarting (post-swap), and the
			// difference is one `status` away.
			return 2, fmt.Errorf("mesh: update stream ended before the member's verdict: %w", err)
		}
		switch tag {
		case updateTagProgress:
			fmt.Fprint(out, text)
		case updateTagExit:
			if len(text) != 4 {
				return 2, errors.New("mesh: bad update exit frame")
			}
			return int(text[0]), nil
		default:
			return 2, fmt.Errorf("mesh: unknown update frame tag %q", tag)
		}
	}
}

// newMemberApplier builds the selfupdate.Applier a member serves
// updates through. The binary directory must be writable by the
// member's own user — the same constraint the exec family states as
// "the member runs as its own user". The variable is the seam the tests
// replace: a session test must not swap the test binary.
var newUpdateApplier = func(cfg ListenerConfig) (*selfupdate.Applier, error) {
	return selfupdate.NewApplier(cfg.UpdateStateDir, cfg.UpdateSource, nil)
}

func newMemberApplier(cfg ListenerConfig) (*selfupdate.Applier, error) {
	return newUpdateApplier(cfg)
}
