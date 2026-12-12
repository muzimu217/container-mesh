// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package mesh

// Tests for remote command execution (execcmd.go).
//
// ★ THE PROGRAM THESE TESTS ASK A MEMBER TO RUN IS THIS TEST BINARY. ★
//
// helperArgv names os.Executable() with -test.run=TestExecHelperProcess, so
// nothing here depends on a program that exists on every platform — and no
// test starts a process itself. The product does (startExecProcess), which is
// exactly the code under test.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// execTestBudget is how long a test waits for the member to answer or
// return. It waits on a real process starting and exiting under a whole
// package's load, so it is generous on purpose.
const execTestBudget = 15 * time.Second

// TestExecHelperProcess is not a test. It is the program the exec tests ask
// a member to run, in whatever shape the request names:
//
//	echo       print each word to stdout and to stderr, exit CMESH_EXEC_HELPER_CODE
//	env        print the marker and every secret variable that IS set
//	touch      create each file named, exit 0
//	heartbeat  append a byte to the first file named every 50 ms, never exit
//
// It only acts when the member passed CMESH_EXEC_HELPER=1 through its own
// environment, which is also proof that the environment was inherited.
func TestExecHelperProcess(t *testing.T) {
	if os.Getenv("CMESH_EXEC_HELPER") != "1" {
		return
	}
	// os.Args is exactly the argv the request carried (helperArgv): the two
	// flags, the mode, then the words.
	argv := os.Args[1:]
	mode, rest := "", []string{}
	if len(argv) >= 3 {
		mode, rest = argv[2], argv[3:]
	}
	switch mode {
	case "echo":
		for _, w := range rest {
			fmt.Printf("out %s\n", w)
			fmt.Fprintf(os.Stderr, "err %s\n", w)
		}
	case "env":
		if v, ok := os.LookupEnv("CMESH_EXEC_MARKER"); ok {
			fmt.Printf("marker=%s\n", v)
		}
		for _, name := range execHiddenEnv {
			if v, ok := os.LookupEnv(name); ok {
				fmt.Printf("%s=%s\n", name, v)
			}
		}
	case "touch":
		for _, p := range rest {
			if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
				os.Exit(3)
			}
		}
	case "heartbeat":
		for {
			f, err := os.OpenFile(rest[0], os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
			if err != nil {
				os.Exit(3)
			}
			_, _ = f.Write([]byte{'x'})
			_ = f.Close()
			time.Sleep(50 * time.Millisecond)
		}
	}
	code, _ := strconv.Atoi(os.Getenv("CMESH_EXEC_HELPER_CODE"))
	os.Exit(code)
}

// helperArgv is the argv that runs TestExecHelperProcess in a mode.
func helperArgv(mode string, words ...string) []string {
	exe, err := os.Executable()
	if err != nil {
		panic("os.Executable: " + err.Error())
	}
	// The mode is a plain word between the flags and the words on purpose:
	// flag parsing stops at it, so a word that starts with "-" is an
	// argument and not a flag of the test binary.
	return append([]string{exe, "-test.run=TestExecHelperProcess", "-test.paniconexit0=false", mode}, words...)
}

// helperMemberEnv makes the test process a member that passes the helper its
// marker.
func helperMemberEnv(t *testing.T, exitCode int) {
	t.Helper()
	t.Setenv("CMESH_EXEC_HELPER", "1")
	t.Setenv("CMESH_EXEC_MARKER", "kept")
	t.Setenv("CMESH_EXEC_HELPER_CODE", strconv.Itoa(exitCode))
}

// execTestSession is one exec session over the in-memory session pair: the
// member serves on one end — through the REAL dispatch, serveSession — and
// the test is the caller on the other.
type execTestSession struct {
	t      *testing.T
	caller *memSession
	member *memSession
	br     *bufio.Reader
	served chan error
}

func startExecSession(t *testing.T, cfg ListenerConfig) *execTestSession {
	t.Helper()
	caller, member := newMemSessionPair()
	s := &execTestSession{
		t:      t,
		caller: caller,
		member: member,
		br:     bufio.NewReader(caller),
		served: make(chan error, 1),
	}
	go func() {
		s.served <- serveSession(KindExec, identity.DeviceID("peer00000000000"), bufio.NewReader(member), member, cfg)
	}()
	return s
}

func (s *execTestSession) request(argv []string) {
	s.t.Helper()
	req, err := json.Marshal(ExecRequest{Command: argv})
	if err != nil {
		s.t.Fatal(err)
	}
	if _, err := fmt.Fprintf(s.caller, "%s\n", req); err != nil {
		s.t.Fatal(err)
	}
}

func (s *execTestSession) frame() (byte, []byte) {
	s.t.Helper()
	_ = s.caller.SetReadDeadline(time.Now().Add(execTestBudget))
	tag, payload, err := readExecFrame(s.br)
	if err != nil {
		s.t.Fatalf("read a frame: %v", err)
	}
	return tag, payload
}

// answer reads frames until the exit frame.
func (s *execTestSession) answer() (stdout, stderr []byte, code int) {
	s.t.Helper()
	for {
		tag, payload := s.frame()
		switch tag {
		case ExecTagOut:
			stdout = append(stdout, payload...)
		case ExecTagErr:
			stderr = append(stderr, payload...)
		case ExecTagExit:
			return stdout, stderr, int(binary.BigEndian.Uint32(payload))
		default:
			s.t.Fatalf("unknown frame tag %q", tag)
		}
	}
}

func (s *execTestSession) servedErr() error {
	s.t.Helper()
	select {
	case err := <-s.served:
		return err
	case <-time.After(execTestBudget):
		s.t.Fatal("the member's exec handler did not return")
		return nil
	}
}

// TestExecRefusedStartsNothing: a member started with exec off answers every
// request with 126 and a reason that names the flag — and starts nothing.
//
// ★ THE MUTATION THAT MAKES THIS RED. ★
//
// In receiveExec, drop the `if cfg.ExecDisabled` branch. The frames then look
// like a normal run and the probe file appears.
func TestExecRefusedStartsNothing(t *testing.T) {
	probe := filepath.Join(t.TempDir(), "probe")
	var noted []string
	s := startExecSession(t, ListenerConfig{
		ExecDisabled: true,
		OnExec:       func(identity.DeviceID, []string) { noted = append(noted, "called") },
	})
	s.request(helperArgv("touch", probe))
	stdout, stderr, code := s.answer()
	if code != execExitRefused {
		t.Fatalf("exit code = %d, want %d for a member with exec off", code, execExitRefused)
	}
	if !strings.Contains(string(stderr), "--no-exec") {
		t.Fatalf("the refusal does not name the flag:\n%s", stderr)
	}
	if len(stdout) != 0 {
		t.Fatalf("a refused request produced stdout:\n%s", stdout)
	}
	if err := s.servedErr(); err != nil {
		t.Fatalf("a refusal is an answer, not a handler failure: %v", err)
	}
	if _, err := os.Stat(probe); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the member refused the request and ran the program anyway (probe: %v)", err)
	}
	if len(noted) != 0 {
		t.Fatal("OnExec fired for a request that was refused")
	}
}

// TestExecRefusalDoesNotReadTheRequest: what a member with exec off answers
// does not depend on what was asked. A line that is not a request at all —
// or one too long to be read as a line — gets the same 126, not a parsing
// error and not a stream that simply ends.
//
// ★ THE MUTATION THAT MAKES THIS RED. ★
//
// In receiveExec, move the json.Unmarshal above the ExecDisabled check. The
// malformed line is then answered with 2. Move the `if err != nil` return
// above the ExecDisabled check instead, and the over-cap line gets no
// refusal at all.
func TestExecRefusalDoesNotReadTheRequest(t *testing.T) {
	lines := map[string]string{
		"not a request at all": "this is not a request at all",
		"over the cap":         strings.Repeat("x", maxExecArgvBytes+10),
	}
	for name, line := range lines {
		t.Run(name, func(t *testing.T) {
			s := startExecSession(t, ListenerConfig{ExecDisabled: true})
			if _, err := fmt.Fprint(s.caller, line+"\n"); err != nil {
				t.Fatal(err)
			}
			_, stderr, code := s.answer()
			if code != execExitRefused || !strings.Contains(string(stderr), "--no-exec") {
				t.Fatalf("got code %d and %q on a no-exec member, want the refusal", code, stderr)
			}
		})
	}
}

// TestExecRefusesARequestThatIsNotUTF8: the wire carries UTF-8, and a JSON
// decoder that meets any other byte substitutes U+FFFD without a word — the
// command would run with words nobody sent, and report success. The member
// refuses such a request itself; SendExec's own check only covers callers
// that use SendExec.
//
// ★ THE MUTATION THAT MAKES THIS RED. ★
//
// In receiveExec, drop the `utf8.Valid(line)` check. The probe file appears,
// written by a command whose argument was changed on the way in.
func TestExecRefusesARequestThatIsNotUTF8(t *testing.T) {
	probe := filepath.Join(t.TempDir(), "probe")
	s := startExecSession(t, ListenerConfig{})
	// A request with one byte that is not text, spliced into the JSON by
	// hand: no Go string can be sent that way, and that is the point.
	if _, err := s.caller.Write([]byte("{\"command\":[\"touch\",\"" + "\xff" + probe + "\"]}\n")); err != nil {
		t.Fatal(err)
	}
	_, stderr, code := s.answer()
	if code != execExitBadRequest || !strings.Contains(string(stderr), "UTF-8") {
		t.Fatalf("a request that is not UTF-8 got code %d and %q, want a bad request that says UTF-8", code, stderr)
	}
	if _, err := os.Stat(probe); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the member ran a command whose argument it could not read as sent (probe: %v)", err)
	}
	if err := s.servedErr(); err != nil {
		t.Fatalf("a refused request is an answer, not a handler failure: %v", err)
	}
}

// TestExecRunsTheWordsItWasSent: the program is started with exactly the argv
// sent, stdout and stderr come back apart, and the exit code is the program's.
//
// Every word in the list is something a shell would change — expand, split,
// run, or strip. They all have to arrive as they were typed, which is what
// "no shell on the member" means.
//
// ★ THE MUTATION THAT MAKES THIS RED. ★
//
// In startExecProcess, join argv into one string and run it through sh -c.
// "$HOME" turns into a path, "$(echo pwned)" runs, and the output is no
// longer what was sent.
func TestExecRunsTheWordsItWasSent(t *testing.T) {
	words := []string{
		"plain",
		"two  spaces",
		`"double quoted"`,
		"'single quoted'",
		"$HOME",
		"$(echo pwned)",
		"`echo pwned`",
		"a; echo pwned",
		"a | cat",
		"a && echo pwned",
		"*",
		"~/x",
		"-n",
		"中文 参数",
		"trailing space ",
	}
	helperMemberEnv(t, 7)
	var gotArgv []string
	var gotFrom identity.DeviceID
	s := startExecSession(t, ListenerConfig{OnExec: func(from identity.DeviceID, argv []string) {
		gotFrom, gotArgv = from, argv
	}})
	s.request(helperArgv("echo", words...))
	stdout, stderr, code := s.answer()
	var wantOut, wantErr strings.Builder
	for _, w := range words {
		wantOut.WriteString("out " + w + "\n")
		wantErr.WriteString("err " + w + "\n")
	}
	if string(stdout) != wantOut.String() {
		t.Fatalf("stdout came back changed.\n got: %q\nwant: %q", stdout, wantOut.String())
	}
	if string(stderr) != wantErr.String() {
		t.Fatalf("stderr came back changed.\n got: %q\nwant: %q", stderr, wantErr.String())
	}
	if code != 7 {
		t.Fatalf("exit code = %d, want the program's own 7", code)
	}
	if err := s.servedErr(); err != nil {
		t.Fatalf("a command that ran and exited is not a handler failure: %v", err)
	}
	if gotFrom != identity.DeviceID("peer00000000000") {
		t.Fatalf("OnExec was told the caller is %q", gotFrom)
	}
	if want := helperArgv("echo", words...); fmt.Sprint(gotArgv) != fmt.Sprint(want) {
		t.Fatalf("the member started\n %v\nand was sent\n %v", gotArgv, want)
	}
}

// TestExecInheritsTheEnvironmentMinusTheSecrets: a command runs in the
// member's own environment — the control proves that — and never sees the
// variables that carry the member's secrets.
//
// ★ THE MUTATION THAT MAKES THIS RED. ★
//
// In receiveExec, pass os.Environ() to startExecProcess instead of
// execEnvironment(). The secrets print.
func TestExecInheritsTheEnvironmentMinusTheSecrets(t *testing.T) {
	for _, name := range execHiddenEnv {
		t.Setenv(name, "leak-"+name)
	}
	helperMemberEnv(t, 0)
	s := startExecSession(t, ListenerConfig{})
	s.request(helperArgv("env"))
	stdout, _, code := s.answer()
	if code != 0 || !bytes.Contains(stdout, []byte("marker=kept")) {
		t.Fatalf("the command did not inherit the member's environment (code %d, output %q)", code, stdout)
	}
	for _, name := range execHiddenEnv {
		if bytes.Contains(stdout, []byte("leak-"+name)) {
			t.Fatalf("the command saw %s, which is the member's secret:\n%s", name, stdout)
		}
	}
}

// TestExecHiddenEnvCoversEveryVariableTheProductReads holds execHiddenEnv
// complete against the sources. A remote command inherits every CMESH_
// variable the product reads unless that variable is hidden, so a secret
// added later would be inherited by accident — unless adding it also means
// naming it here.
//
// ★ THE MUTATION THAT MAKES THIS RED. ★
//
// Remove "CMESH_PANEL_TOKEN" from execHiddenEnv: the second half goes red
// (a variable the product reads is no longer hidden). Add a new
// os.Getenv("CMESH_SOMETHING") to any product file without classifying it
// here: the first half goes red.
func TestExecHiddenEnvCoversEveryVariableTheProductReads(t *testing.T) {
	// execSafeEnv are the CMESH_ variables the product reads that carry no
	// secret, with the reason a remote command may see them.
	execSafeEnv := map[string]string{
		"CMESH_ALLOW_PRIVATE_DISCOVERY": "a deployment switch (allow private anchor addresses), not a credential",
		"CMESH_RELAY":                   "the default relay address; a destination, not a credential",
		"CMESH_WEB_ROOT":                "where the panel's assets live; a path",
	}
	read := cmeshVariablesTheProductReads(t)
	if len(read) == 0 {
		t.Fatal("the scan found no CMESH_ variable in the product sources; the scan itself is broken")
	}
	for name := range read {
		if execEnvHidden(name) {
			continue
		}
		if _, ok := execSafeEnv[name]; !ok {
			t.Errorf("the product reads %s, and a remote command inherits it: hide it in execHiddenEnv, "+
				"or list it in this test with the reason it is not a secret", name)
		}
	}
	for _, name := range execHiddenEnv {
		if _, ok := read[name]; !ok {
			t.Errorf("execHiddenEnv hides %s, which nothing in the product reads any more", name)
		}
	}
}

// cmeshEnvPattern matches a CMESH_ variable read through the environment.
var cmeshEnvPattern = regexp.MustCompile(`(?:Getenv|LookupEnv)\("(CMESH_[A-Z0-9_]+)"`)

// cmeshVariablesTheProductReads scans the product sources (every non-test
// file under internal/ and cmd/) for CMESH_ variables read through the
// environment.
func cmeshVariablesTheProductReads(t *testing.T) map[string]bool {
	t.Helper()
	found := map[string]bool{}
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join("..", "..", dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, m := range cmeshEnvPattern.FindAllStringSubmatch(string(src), -1) {
				found[m[1]] = true
			}
			return nil
		})
		if err != nil {
			t.Fatalf("scanning %s: %v", dir, err)
		}
	}
	return found
}

// TestExecAnswersWhenTheProgramCannotStart: a program that is not there, or
// may not be run, is answered the way a shell answers it — 127 and 126 — and
// a request that names no program is a usage error. Nothing is left running
// in any of these cases: there was nothing to start.
func TestExecAnswersWhenTheProgramCannotStart(t *testing.T) {
	dir := t.TempDir()
	locked := filepath.Join(dir, "not-executable")
	if err := os.WriteFile(locked, []byte("#!/not/a/real/interpreter\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		argv []string
		want int
	}{
		{"not on the PATH", []string{"cmesh-no-such-program-0000"}, execExitNotFound},
		{"no such file", []string{filepath.Join(dir, "missing")}, execExitNotFound},
		{"not executable", []string{locked}, execExitRefused},
		{"empty argv", nil, execExitBadRequest},
		{"empty program", []string{""}, execExitBadRequest},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := startExecSession(t, ListenerConfig{})
			s.request(c.argv)
			_, stderr, code := s.answer()
			if code != c.want {
				t.Fatalf("exit code = %d, want %d (stderr %q)", code, c.want, stderr)
			}
			if len(stderr) == 0 {
				t.Fatal("the answer carries no reason on stderr")
			}
			if err := s.servedErr(); err != nil {
				t.Fatalf("a program that could not start is an answer, not a handler failure: %v", err)
			}
		})
	}
}

// TestExecRefusesANulByteInAnArgument: a NUL cannot be an argument anywhere
// this runs, and the request is answered with that reason instead of a start
// that would only fail with "invalid argument".
func TestExecRefusesANulByteInAnArgument(t *testing.T) {
	s := startExecSession(t, ListenerConfig{})
	s.request([]string{"echo", "a\x00b"})
	_, stderr, code := s.answer()
	if code != execExitBadRequest || !strings.Contains(string(stderr), "NUL") {
		t.Fatalf("a NUL in an argument got code %d and %q, want a bad request that says NUL", code, stderr)
	}
}

// TestExecRequestCapIsWhereItSays: a request of exactly one byte under the
// cap is served, and one at the cap is not. (The cap counts the newline that
// ends the line.)
func TestExecRequestCapIsWhereItSays(t *testing.T) {
	cases := []struct {
		name   string
		total  int
		served bool
	}{
		{"one byte under the cap", maxExecArgvBytes - 1, true},
		{"at the cap", maxExecArgvBytes, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			helperMemberEnv(t, 0)
			s := startExecSession(t, ListenerConfig{})
			s.request(requestOfLength(t, c.total))
			if c.served {
				if _, _, code := s.answer(); code != 0 {
					t.Fatalf("a request of %d bytes was not served normally: exit code %d", c.total, code)
				}
				if err := s.servedErr(); err != nil {
					t.Fatal(err)
				}
				return
			}
			if err := s.servedErr(); err == nil || !strings.Contains(err.Error(), "too long") {
				t.Fatalf("a request of %d bytes ended the session with %v, want the line-too-long error", c.total, err)
			}
		})
	}
}

// requestOfLength builds an echo request whose JSON line is exactly n bytes.
func requestOfLength(t *testing.T, n int) []string {
	t.Helper()
	argv := helperArgv("echo", "")
	base := len(mustJSON(t, ExecRequest{Command: argv}))
	argv[len(argv)-1] = strings.Repeat("x", n-base)
	if got := len(mustJSON(t, ExecRequest{Command: argv})); got != n {
		t.Fatalf("built a request of %d bytes, wanted %d", got, n)
	}
	return argv
}

// TestExecGivesUpOnASessionThatNeverAsks: a session opened and never used
// does not hold its handler forever.
func TestExecGivesUpOnASessionThatNeverAsks(t *testing.T) {
	old := execRequestTimeout
	execRequestTimeout = 150 * time.Millisecond
	t.Cleanup(func() { execRequestTimeout = old })
	started := time.Now()
	s := startExecSession(t, ListenerConfig{})
	err := s.servedErr()
	if err == nil {
		t.Fatal("a session that never sent a request was served without an error")
	}
	if took := time.Since(started); took > execTestBudget {
		t.Fatalf("the handler waited %s for a request that never came", took)
	}
}

// TestExecLetsGoOfAPipeHeldOpenAfterTheKill: when the caller is gone the
// command is killed — and if something that outlived the process group still
// holds an output pipe, the handler lets go of the pipe after the grace
// instead of waiting for a process that will never exit.
//
// The pipe is a stand-in here (a reader that ends only when it is closed):
// making a real process leave the group AND keep the pipe needs a daemon,
// and the handler cannot tell the two apart.
//
// ★ THE MUTATION THAT MAKES THIS RED. ★
//
// In streamExec, remove the `case <-time.After(execDrainGrace)` branch. The
// stdout pump never returns, and this test runs into its budget.
func TestExecLetsGoOfAPipeHeldOpenAfterTheKill(t *testing.T) {
	old := execDrainGrace
	execDrainGrace = 200 * time.Millisecond
	t.Cleanup(func() { execDrainGrace = old })

	helperMemberEnv(t, 0)
	// A real command that exits at once, with its stdout replaced.
	cmd, stdout, stderr, err := startExecProcess(helperArgv("echo"), execEnvironment())
	if err != nil {
		t.Fatal(err)
	}
	_ = stdout.Close()
	held := newHeldReader()

	_, member := newMemSessionPair()
	done := make(chan error, 1)
	go func() {
		done <- streamExec(bufio.NewReader(member), member, newExecProcess(cmd), held, stderr)
	}()
	// The caller goes away: it half-closes, which is an end of the member's
	// read side.
	if err := streamCallerGone(member); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, errExecCallerGone) {
			t.Fatalf("the handler returned %v, want the caller-gone error", err)
		}
	case <-time.After(execTestBudget):
		t.Fatal("the handler is still waiting on a pipe nobody is writing to")
	}
	if !held.wasClosed() {
		t.Fatal("the handler returned without closing the pipe it was held by")
	}
}

// streamCallerGone ends the caller's side of member's session: the peer it
// is wired to half-closes.
func streamCallerGone(member *memSession) error {
	return member.peer.Close()
}

// heldReader is a pipe that never ends until it is closed.
type heldReader struct {
	closed chan struct{}
	once   sync.Once
}

func newHeldReader() *heldReader { return &heldReader{closed: make(chan struct{})} }

func (h *heldReader) Read([]byte) (int, error) {
	<-h.closed
	return 0, fs.ErrClosed
}

func (h *heldReader) Close() error {
	h.once.Do(func() { close(h.closed) })
	return nil
}

func (h *heldReader) wasClosed() bool {
	select {
	case <-h.closed:
		return true
	default:
		return false
	}
}

// TestSendExecRefusesWhatItCannotSendUnchanged: the caller's own checks,
// made before anything is dialled.
func TestSendExecRefusesWhatItCannotSendUnchanged(t *testing.T) {
	cases := []struct {
		name string
		argv []string
	}{
		{"no program", nil},
		{"empty program", []string{""}},
		{"a NUL", []string{"echo", "a\x00b"}},
		{"invalid UTF-8", []string{"echo", "a\xffb"}},
		{"over the cap", []string{"echo", strings.Repeat("x", maxExecArgvBytes)}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// A zero DialConfig cannot dial anything: reaching the dial
			// would panic, and that is the point of passing it.
			code, err := SendExec(context.Background(), DialConfig{}, c.argv, nil, nil, nil)
			if err == nil || code != execExitBadRequest {
				t.Fatalf("got code %d, err %v; want a local refusal with %d", code, err, execExitBadRequest)
			}
		})
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
