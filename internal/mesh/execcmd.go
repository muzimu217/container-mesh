// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package mesh

// Remote command execution: the session kind behind `cmesh exec`.
//
// The built-in verbs (exec.go) are read-only by construction — no verb can
// change the member it runs on. This is the other thing: an approved member
// names a program, and the receiving member starts it. Three facts make that
// acceptable, and each one is a line of code below rather than a promise:
//
//   - WHO may ask was settled before this code runs. The session is
//     authenticated by the member view (mTLS on a direct link, the signed
//     end-to-end handshake on a relayed one); a stranger cannot reach here.
//   - WHAT runs is exactly the argv that was sent. No shell reads it, so no
//     quoting, substitution or expansion can turn one command into two.
//   - THE MEMBER CAN REFUSE EVERYTHING. ListenerConfig.ExecDisabled answers
//     every request with exit code 126 and starts nothing — without even
//     unpacking what was asked.
//
// The wire is the run verbs' wire: one JSON request line (ExecRequest), then
// frames — 'O' stdout, 'E' stderr, 'X' the exit code as 4 big-endian bytes.
// The two output streams stay apart all the way to the caller's stdout and
// stderr.
//
// v1 has no stdin and no terminal: the program reads EOF from stdin at once.
//
// HOW A COMMAND ENDS. There are two ways, and they are not symmetric:
//
//   - It finishes on its own. Its exit code goes to the caller, and anything
//     it left running in the background keeps running: starting a service is
//     a legitimate thing to ask a member to do. The exit code is sent when
//     the command's OUTPUT closes — which is when the command exits, unless
//     a background process it started is still holding the pipes. That is
//     how ssh behaves too, and it is why such a process should send its
//     output somewhere else: until it exits or lets go, the session is still
//     open, and a caller that gives up meanwhile takes it down with the
//     command's process group.
//   - The caller goes away — its connection dies, it half-closes the
//     session, or a write of its output fails. The command's whole process
//     group is killed, so a remote process never outlives the member that
//     asked for it unnoticed. A descendant that moved itself into a group
//     of its own (a daemon) is out of the group and out of reach; on Windows
//     only the command itself can be ended (execproc_windows.go).
//
// THE ONE STATE THE SECOND RULE DOES NOT REACH. A command that closes both
// of its output pipes and keeps running (a server that redirects its own
// logging away) is waited for, because its exit code is still owed to the
// caller — and from the moment the wait begins it is no longer stopped when
// the caller goes away: see execProcess for why nothing may be signalled
// then. Such a command is left to finish on its own.

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// How a request that never became a process is answered. The codes are the
// shell's, so an operator reads them the way they read any other command;
// the stderr frame that comes with each one says which of the three it was.
const (
	// execExitRefused: the member was started with --no-exec, or the program
	// is there and may not be run (the shell's "permission denied").
	execExitRefused = 126
	// execExitNotFound: there is no such program on the member.
	execExitNotFound = 127
	// execExitBadRequest: the request names no program, or is not text the
	// member can read as it was sent.
	execExitBadRequest = 2
)

// ExecExitUnreachable is how "the command could not be run" is told from the
// command's own answer: no session could be opened, the stream broke before
// the exit code arrived, a frame made no sense. It is ssh's number for a
// connection that failed, so a script never reads a dead network as a
// program's exit status — and 2 stays what it is everywhere else, a usage
// error.
const ExecExitUnreachable = 255

// execRequestTimeout bounds the wait for the request line, so a session that
// is opened and never used does not hold its handler forever. It is a
// variable only so a test can shorten it.
var execRequestTimeout = 10 * time.Second

// execOutputChunk is how much output one frame carries.
const execOutputChunk = 32 << 10

// execDrainGrace is how long the output pumps get after the command was cut
// short before their pipes are closed for them. The kill ends the process
// group, which normally closes both pipes at once; only a descendant that
// left the group AND kept the output open keeps one in use past this. It is a
// variable only so a test can shorten it.
var execDrainGrace = execKillGrace

// execRefusedMessage names the flag behind the refusal: the caller's operator
// cannot see the member's command line, so the answer is where they look.
const execRefusedMessage = "exec refused: this member does not accept remote commands (it was started with --no-exec)\n"

// errExecCallerGone is how a command ended when its caller did. Nobody is
// left to be told, so it goes to the session's own log (the relay's too).
var errExecCallerGone = errors.New("exec: the caller went away, so its command was stopped")

// receiveExec serves one exec session: it reads the request, starts the
// program and streams its output back until the command ends.
func receiveExec(peerID identity.DeviceID, br *bufio.Reader, st Session, cfg ListenerConfig) error {
	// The request line is read before anything is decided, refusal included:
	// the caller's write then always completes, so it reads an answer instead
	// of finding a closed stream.
	_ = st.SetReadDeadline(time.Now().Add(execRequestTimeout))
	line, err := readLine(br, maxExecArgvBytes)
	_ = st.SetReadDeadline(time.Time{})
	if cfg.ExecDisabled {
		// Not even unpacked: what a member with exec off answers does not
		// depend on what was asked — not even on whether it could be read.
		// A line that is over the cap is refused like any other, so the
		// caller reads 126 and the reason instead of a stream that just ends.
		refused := refuseExec(st, execExitRefused, execRefusedMessage)
		if err != nil {
			return fmt.Errorf("mesh: exec request: %w", err)
		}
		return refused
	}
	if err != nil {
		return fmt.Errorf("mesh: exec request: %w", err)
	}
	if !utf8.Valid(line) {
		// The wire carries UTF-8, and a JSON decoder that meets any other
		// byte quietly substitutes U+FFFD — the command would then run with
		// words nobody sent, and report success. SendExec refuses such words
		// before dialling; this is the member's own check, for any other
		// caller. It has to be made on the raw line: once decoded, the
		// substituted string is valid UTF-8 and the original is gone.
		return refuseExec(st, execExitBadRequest, "exec: bad request: the request is not valid UTF-8\n")
	}
	var req ExecRequest
	if err := json.Unmarshal(line, &req); err != nil || len(req.Command) == 0 || req.Command[0] == "" {
		return refuseExec(st, execExitBadRequest, "exec: bad request: it names no program\n")
	}
	for i, arg := range req.Command {
		if strings.ContainsRune(arg, 0) {
			// A NUL cannot be an argument on any platform this runs on. Said
			// here because the start would only report "invalid argument".
			return refuseExec(st, execExitBadRequest, fmt.Sprintf("exec: bad request: argument %d contains a NUL byte\n", i))
		}
	}
	if cfg.OnExec != nil {
		cfg.OnExec(peerID, req.Command)
	}
	cmd, stdout, stderr, err := startExecProcess(req.Command, execEnvironment())
	if err != nil {
		// os/exec's errors already say "exec: "; one prefix is enough.
		return refuseExec(st, execStartExitCode(err), "exec: "+strings.TrimPrefix(err.Error(), "exec: ")+"\n")
	}
	return streamExec(br, st, newExecProcess(cmd), stdout, stderr)
}

// refuseExec answers a request that will not become a process: the reason on
// stderr, then the exit code.
func refuseExec(st Session, code int, reason string) error {
	frames := &execFrames{st: st}
	if err := frames.write(ExecTagErr, []byte(reason), execKillGrace); err != nil {
		return err
	}
	return frames.write(ExecTagExit, execExitPayload(code), execKillGrace)
}

// execExitPayload is the body of an exit frame.
func execExitPayload(code int) []byte {
	var p [4]byte
	binary.BigEndian.PutUint32(p[:], uint32(code))
	return p[:]
}

// execStartExitCode reads a failed start the way a shell reads one.
func execStartExitCode(err error) int {
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
		return execExitNotFound
	}
	return execExitRefused
}

// streamExec runs a started command to its end and streams its output.
//
// Three goroutines watch the command, and which of them finishes first
// decides how it ends:
//
//   - two pumps carry stdout and stderr to the caller. When both return, the
//     command has exited and its output is closed.
//   - one watcher reads the caller's side of the session, which carries
//     nothing after the request. When that read ends — the connection died,
//     the caller half-closed — the caller is gone.
//
// If the pumps finish first, the exit code is sent and the command is left
// alone: background processes it started keep running. If the caller goes
// first — or a write fails, which means the same thing — cutShort kills the
// process group.
func streamExec(br *bufio.Reader, st Session, p *execProcess, stdout, stderr io.ReadCloser) error {
	cut := make(chan struct{})
	var cutOnce sync.Once
	// cutShort ends the command and the session together, once. The session
	// is ended both ways so that a pump blocked in a write to a caller that
	// stopped reading returns now instead of waiting for a peer that is gone.
	cutShort := func() {
		cutOnce.Do(func() {
			// Before the wait, never after: see execProcess.
			p.kill()
			_ = abortSession(st)
			close(cut)
		})
	}
	frames := &execFrames{st: st, onFail: cutShort}

	var pumps sync.WaitGroup
	pumps.Add(2)
	go func() {
		defer pumps.Done()
		pumpExecOutput(stdout, ExecTagOut, frames)
	}()
	go func() {
		defer pumps.Done()
		pumpExecOutput(stderr, ExecTagErr, frames)
	}()
	pumped := make(chan struct{})
	go func() {
		pumps.Wait()
		close(pumped)
	}()
	go func() {
		// Bytes are discarded rather than read as a signal: this version of
		// the protocol has no input after the request, but a caller that
		// sends some is not the same as a caller that is gone.
		_, _ = io.Copy(io.Discard, br)
		cutShort()
	}()

	select {
	case <-pumped:
	case <-cut:
		select {
		case <-pumped:
		case <-time.After(execDrainGrace):
			// The process group is dead and a pipe is still open: something
			// that outlived the group is holding it. Close this end, so the
			// pump lets go of it.
			_ = stdout.Close()
			_ = stderr.Close()
			<-pumped
		}
	}

	state, err := p.wait()
	select {
	case <-cut:
		return errExecCallerGone
	default:
	}
	// A non-zero exit is the command's answer, not a failure to read it.
	// Wait reports it as an error all the same, and treating that error as
	// the handler's left the caller without an exit frame for every command
	// that did not exit 0.
	var exited *exec.ExitError
	if err != nil && !errors.As(err, &exited) {
		return fmt.Errorf("mesh: exec: wait: %w", err)
	}
	code := 1
	if state != nil {
		code = execExitCode(state)
	}
	return frames.write(ExecTagExit, execExitPayload(code), execKillGrace)
}

// pumpExecOutput carries one output pipe to the caller until the pipe closes
// or the session stops taking writes.
func pumpExecOutput(rd io.Reader, tag byte, frames *execFrames) {
	buf := make([]byte, execOutputChunk)
	for {
		n, rerr := rd.Read(buf)
		if n > 0 {
			if frames.write(tag, buf[:n], 0) != nil {
				return
			}
		}
		if rerr != nil {
			return
		}
	}
}

// execExitCode is the command's exit code as a shell reports it. exitCodeOf
// already maps a signal to 128 + its number; a status outside 0..255 (Windows
// passes the process's raw status through) is folded into 255.
func execExitCode(ps *os.ProcessState) int {
	code := exitCodeOf(ps)
	if code < 0 || code > 255 {
		return 255
	}
	return code
}

// execFrames writes the frames of one exec session.
type execFrames struct {
	st Session
	// mu keeps the two writes of one frame together: stdout and stderr are
	// pumped by two goroutines, and a frame cut in half by a frame of the
	// other stream cannot be read at the caller.
	mu sync.Mutex
	// onFail is called when a write fails. It is set only while a command is
	// running, and it is what stops that command.
	onFail func()
}

// write sends one frame. timeout bounds the write (0 = not at all).
//
// Output frames are deliberately not bounded: a caller that reads slowly is
// applying back-pressure, and the command should feel it rather than be
// killed for it. A frame that answers a request is bounded, because nothing
// is running that could feel anything.
func (f *execFrames) write(tag byte, payload []byte, timeout time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if timeout > 0 {
		_ = f.st.SetWriteDeadline(time.Now().Add(timeout))
	} else {
		_ = f.st.SetWriteDeadline(time.Time{})
	}
	err := writeExecFrame(f.st, tag, payload)
	if err != nil && f.onFail != nil {
		f.onFail()
	}
	return err
}

// execProcess is a started command, with the one rule its two endings must
// respect: the process group may be signalled only BEFORE the wait begins.
// After Wait returns the command has been reaped and its id may belong to an
// unrelated process — signalling it then could kill a stranger.
type execProcess struct {
	cmd *exec.Cmd
	mu  sync.Mutex
	// live is true from the start until the wait begins.
	live bool
}

func newExecProcess(cmd *exec.Cmd) *execProcess {
	return &execProcess{cmd: cmd, live: true}
}

// kill ends the command's whole process group, unless the wait has begun.
func (p *execProcess) kill() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.live {
		return
	}
	killProcessTree(p.cmd)
}

// wait reaps the command and reports how it ended. From here on kill does
// nothing.
func (p *execProcess) wait() (*os.ProcessState, error) {
	p.mu.Lock()
	p.live = false
	p.mu.Unlock()
	err := p.cmd.Wait()
	return p.cmd.ProcessState, err
}

// execHiddenEnv are the variables that carry this member's own secrets: the
// passphrase that opens its device key, the credential it joined with, the
// panel token and the pairing code of the relay path. A remote command runs
// as this member's user, in this member's environment — except for these:
// the environment is the first thing `env`, a crash report or a log uploader
// prints.
//
// TestExecHiddenEnvCoversEveryVariableTheProductReads (execcmd_test.go) holds
// this list complete against the sources, so a secret added later cannot be
// inherited by accident.
var execHiddenEnv = []string{"CMESH_PASSPHRASE", "CMESH_CRED", "CMESH_PANEL_TOKEN", "CMESH_CODE"}

// execEnvironment is the environment a remote command runs in: this member's
// own, without execHiddenEnv.
func execEnvironment() []string {
	env := os.Environ()
	out := make([]string, 0, len(env))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		// EqualFold, not ==: environment names are case-insensitive on
		// Windows, so there cmesh_passphrase IS CMESH_PASSPHRASE.
		if execEnvHidden(name) {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func execEnvHidden(name string) bool {
	for _, hidden := range execHiddenEnv {
		if strings.EqualFold(name, hidden) {
			return true
		}
	}
	return false
}

// SendExec runs argv on a member and streams the output to out and errw
// (nil = this process's stdout and stderr), returning the remote exit code.
//
// established, when not nil, is called once the session is open and the
// request is on its way: the moment a caller's own timeout stops being about
// connecting and would start cutting into the command's runtime.
//
// Cancelling ctx ends the session, which stops the remote command.
func SendExec(ctx context.Context, cfg DialConfig, argv []string, out, errw io.Writer, established func()) (int, error) {
	for i, arg := range argv {
		// JSON carries only valid UTF-8; anything else would reach the
		// member with its bad bytes replaced, and the command would run
		// with arguments nobody typed.
		if !utf8.ValidString(arg) {
			return execExitBadRequest, fmt.Errorf("mesh: argument %d is not valid UTF-8, so it cannot be sent unchanged", i)
		}
		if strings.ContainsRune(arg, 0) {
			return execExitBadRequest, fmt.Errorf("mesh: argument %d contains a NUL byte", i)
		}
	}
	if len(argv) == 0 || argv[0] == "" {
		return execExitBadRequest, errors.New("mesh: exec needs a program to run")
	}
	req, err := json.Marshal(ExecRequest{Command: argv})
	if err != nil {
		return execExitBadRequest, err
	}
	// The member reads the line with its newline, so that byte counts too.
	if len(req)+1 > maxExecArgvBytes {
		return execExitBadRequest, fmt.Errorf("mesh: the command is %d bytes; a member accepts %d", len(req), maxExecArgvBytes-1)
	}
	if out == nil {
		out = os.Stdout
	}
	if errw == nil {
		errw = os.Stderr
	}
	cfg.Kind = KindExec
	link, _, err := dialViaPicker(ctx, cfg)
	if err != nil {
		return ExecExitUnreachable, err
	}
	var closeOnce sync.Once
	closeLink := func() { closeOnce.Do(func() { _ = link.Close() }) }
	defer closeLink()
	// Cancelling the context ends the link: the command's own read below is
	// not context-aware, and closing the session is also what tells the
	// member to stop the command.
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			closeLink()
		case <-done:
		}
	}()
	if _, err := fmt.Fprintf(link.Session(), "%s\n", req); err != nil {
		return ExecExitUnreachable, fmt.Errorf("mesh: send request: %w", err)
	}
	if established != nil {
		established()
	}
	code, err := readExecAnswer(cfg.Target, link.br, out, errw)
	if err != nil && ctx.Err() != nil {
		return ExecExitUnreachable, ctx.Err()
	}
	return code, err
}

// readExecAnswer carries the member's answer to out and errw until the exit
// frame, and returns the exit code.
func readExecAnswer(target identity.DeviceID, br *bufio.Reader, out, errw io.Writer) (int, error) {
	frames := 0
	for {
		tag, payload, err := readExecFrame(br)
		if err != nil {
			if frames == 0 {
				// The member took the hello and then closed the stream.
				// That is exactly what a cmesh older than remote exec does:
				// it knows the session kind and has no handler for it.
				return ExecExitUnreachable, fmt.Errorf(
					"mesh: %s closed the session without answering (no output, no exit code): %w "+
						"— a member running a cmesh without remote exec does this; `cmesh run %s @info` prints its version",
					target, err, target)
			}
			return ExecExitUnreachable, fmt.Errorf("mesh: the session ended before the command's exit code arrived, after %d frame(s): %w", frames, err)
		}
		frames++
		switch tag {
		case ExecTagOut:
			_, _ = out.Write(payload)
		case ExecTagErr:
			_, _ = errw.Write(payload)
		case ExecTagExit:
			if len(payload) < 4 {
				return ExecExitUnreachable, errors.New("mesh: bad exit frame")
			}
			code := int(binary.BigEndian.Uint32(payload))
			if code < 0 || code > 255 {
				// A status is one byte wide; anything larger is not a
				// program's exit code but a number to pass to os.Exit — and
				// on a 32-bit build a value past the sign bit turns
				// negative on the way.
				code = 255
			}
			return code, nil
		default:
			return ExecExitUnreachable, fmt.Errorf("mesh: unknown exec frame tag %q", tag)
		}
	}
}
