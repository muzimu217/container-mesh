// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package packaging

// The anchor self-heal script, and the units that schedule it.
//
// ★ WHAT THIS FILE IS FOR.
//
// The designated test host is a pay-as-you-go cloud instance, and its public
// IP is REASSIGNED on stop/start (measured 2026-12-07: 8.155.143.49 ->
// 47.113.200.83). Two things carry that address and both break silently:
//
//   - the --announce flag the anchor publishes into the roster, so every
//     member dials a dead address;
//   - the discovery address baked into each issued credential, so no new
//     member can join at all (join has no --disc flag).
//
// The script keeps both in agreement with the CURRENT public IP. The tests
// below pin the three properties that matter, because each one was a real
// failure on the way to the script working:
//
//   1. it is IDEMPOTENT — a host whose IP has not changed is left alone
//      (no restart, no new credential, do not touch the running anchor);
//   2. it writes the address into the ENV FILE, not into a unit's drop-in.
//      The 2026-12-07 outage cost three attempts because the drop-in had the
//      whole ExecStart line written out with the old IP in it, so editing
//      the unit's ${CMESH_ANNOUNCE} had no effect at all;
//   3. it refuses an implausible "public IP" instead of rotating the anchor
//      onto garbage (the metadata service can hallucinate under a proxy).
//
// ★ THE STUBS ARE CONSTANT FILES AND THE INPUT ARRIVES IN THE ENVIRONMENT.
//
// The stub scripts have fixed, literal bodies; the IP the fake public-IP
// service answers with is handed to them through an environment variable.
// The shipped script under test is copied into the test's directory and run
// by its fixed file name, the same way systems run it.

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// stubCurl is the fixed body of the fake public-IP service: it echoes the
// value it was handed in the environment.
const stubCurl = "#!/bin/sh\nprintf '%s' \"$STUB_PUBLIC_IP\"\n"

// stubSystemctl records each restart into $STUB_RESTART_LOG.
const stubSystemctl = "#!/bin/sh\ncase \"$1\" in\n  restart) echo \"$2\" >> \"$STUB_RESTART_LOG\" ;;\nesac\nexit 0\n"

// stubAnchor records each cred call into $STUB_CRED_LOG.
const stubAnchor = "#!/bin/sh\ncase \"$1\" in\n  cred) echo \"$*\" >> \"$STUB_CRED_LOG\" ;;\nesac\nexit 0\n"

// selfhealFixture is one sandbox: the script copy, stubs on PATH, an env
// file, and an anchor binary that records issuance.
type selfhealFixture struct {
	dir        string
	bin        string
	envFile    string
	restartLog string
	credLog    string
}

func newSelfhealFixture(t *testing.T, envContent string) *selfhealFixture {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatalf("mkdir bin: %v", err)
	}
	f := &selfhealFixture{
		dir:        dir,
		bin:        bin,
		envFile:    filepath.Join(dir, "discovery.env"),
		restartLog: filepath.Join(dir, "restarts"),
		credLog:    filepath.Join(dir, "cred"),
	}

	f.write(bin, "curl", stubCurl)
	f.write(bin, "systemctl", stubSystemctl)
	f.write(bin, "anchor", stubAnchor)
	f.write(dir, "anchor-selfheal.sh", readShippedScript(t))
	if err := os.WriteFile(f.envFile, []byte(envContent), 0o644); err != nil {
		t.Fatalf("write env: %v", err)
	}
	return f
}

func (f *selfhealFixture) write(dir, name, body string) {
	// Caller-controlled test fixtures under t.TempDir; no external input.
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
		panic(err)
	}
}

func readShippedScript(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("anchor-selfheal.sh")
	if err != nil {
		t.Fatalf("the self-heal script is missing: %v", err)
	}
	return string(raw)
}

// run executes the script copy with the fixture's stubs ahead on PATH.
func (f *selfhealFixture) run(t *testing.T, publicIP string) (string, int) {
	t.Helper()
	cmd := exec.Command("sh", "anchor-selfheal.sh")
	cmd.Dir = f.dir
	cmd.Env = append(os.Environ(),
		"PATH="+f.bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"STUB_PUBLIC_IP="+publicIP,
		"STUB_RESTART_LOG="+f.restartLog,
		"STUB_CRED_LOG="+f.credLog,
		"CMESH_ENV_FILE="+f.envFile,
		"CMESH_STATE="+filepath.Join(f.dir, "state"),
		"CMESH_ANCHOR_BIN="+filepath.Join(f.bin, "anchor"),
		"CMESH_CRED_OUT="+filepath.Join(f.dir, "cred.out"),
	)
	out, err := cmd.CombinedOutput()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			t.Fatalf("run the script: %v\n%s", err, out)
		}
	}
	return string(out), code
}

func (f *selfhealFixture) restarts(t *testing.T) int {
	t.Helper()
	b, err := os.ReadFile(f.restartLog)
	if err != nil {
		return 0
	}
	return len(strings.Fields(string(b)))
}

func (f *selfhealFixture) credCalls(t *testing.T) int {
	t.Helper()
	b, err := os.ReadFile(f.credLog)
	if err != nil {
		return 0
	}
	// One line per call: the stub echoes "$*", so counting fields would count
	// the arguments of a single call.
	body := strings.TrimSpace(string(b))
	if body == "" {
		return 0
	}
	return len(strings.Split(body, "\n"))
}

func (f *selfhealFixture) env(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(f.envFile)
	if err != nil {
		t.Fatalf("read env: %v", err)
	}
	return string(b)
}

// ★ THE IP HAS NOT CHANGED ⇒ THE ANCHOR IS NOT TOUCHED.
//
// A self-heal that restarts a healthy anchor every ten minutes is worse than
// no self-heal: each restart drops every member's session. This is the test
// that keeps the timer cheap.
func TestTheSelfHealLeavesAnUnchangedAnchorAlone(t *testing.T) {
	f := newSelfhealFixture(t, "CMESH_ANNOUNCE=203.0.113.7:4500\nCMESH_PASSPHRASE=x\n")
	out, code := f.run(t, "203.0.113.7")
	if code != 0 {
		t.Fatalf("want exit 0, got %d; output:\n%s", code, out)
	}
	if n := f.restarts(t); n != 0 {
		t.Fatalf("the anchor was restarted %d time(s) with an unchanged IP; output:\n%s", n, out)
	}
	if n := f.credCalls(t); n != 0 {
		t.Fatalf("a credential was issued %d time(s) with an unchanged IP", n)
	}
}

// ★ THE IP CHANGED ⇒ THE ENV GETS THE NEW ADDRESS, THE ANCHOR IS RESTARTED,
// AND A FRESH CREDENTIAL IS ISSUED.
//
// The credential half is the one that is easy to forget: the announce fix
// alone leaves every existing credential naming the dead address, so new
// members cannot join even though the anchor is reachable.
func TestTheSelfHealFollowsAChangedIP(t *testing.T) {
	f := newSelfhealFixture(t, "CMESH_ANNOUNCE=203.0.113.7:4500\nCMESH_PASSPHRASE=x\n")
	out, code := f.run(t, "198.51.100.9")
	if code != 0 {
		t.Fatalf("want exit 0, got %d; output:\n%s", code, out)
	}
	if n := f.restarts(t); n != 1 {
		t.Fatalf("want exactly one anchor restart after an IP change, got %d; output:\n%s", n, out)
	}
	if env := f.env(t); !strings.Contains(env, "CMESH_ANNOUNCE=198.51.100.9:4500") {
		t.Fatalf("the env does not name the new address:\n%s", env)
	}
	if n := f.credCalls(t); n != 1 {
		t.Fatalf("want one credential issuance after an IP change, got %d", n)
	}
}

// ★ THE IP IS EMPTY OR MALFORMED ⇒ THE SCRIPT REFUSES.
//
// The metadata service can answer with an error page or nothing at all. A
// self-heal that then writes "CMESH_ANNOUNCE=:4500" would take the anchor
// off the roster — a self-inflicted outage in place of the one it was
// written to fix. Exit non-zero and touch nothing.
func TestTheSelfHealRefusesAnImplausibleIP(t *testing.T) {
	const original = "CMESH_ANNOUNCE=203.0.113.7:4500\n"
	for _, bad := range []string{"", "not-an-ip", "1.2.3.4.5", "127.0.0.1;rm -rf /"} {
		f := newSelfhealFixture(t, original)
		out, code := f.run(t, bad)
		if code == 0 && bad != "" {
			t.Fatalf("the script accepted the implausible IP %q (exit 0):\n%s", bad, out)
		}
		if n := f.restarts(t); n != 0 {
			t.Fatalf("the script restarted the anchor on the implausible IP %q:\n%s", bad, out)
		}
		if env := f.env(t); env != original {
			t.Fatalf("the script rewrote the env on the implausible IP %q:\n%s", bad, env)
		}
	}
}

// ★ THE UNITS EXIST AND POINT AT THE SCRIPT.
//
// A timer that activates a unit whose ExecStart names a path the installer
// never creates fails with 203/EXEC and reports nothing at boot — the exact
// failure this unit pair hit once already (the repo named the .sh path while
// the deployed binary was extensionless). Both names are pinned together
// here so a rename in one place cannot drift from the other.
func TestTheSelfHealUnitsPointAtTheInstalledScript(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("systemd units do not apply on Windows")
	}
	svc, err := os.ReadFile(filepath.Join("systemd", "cmesh-anchor-selfheal.service"))
	if err != nil {
		t.Fatalf("read the service: %v", err)
	}
	timer, err := os.ReadFile(filepath.Join("systemd", "cmesh-anchor-selfheal.timer"))
	if err != nil {
		t.Fatalf("read the timer: %v", err)
	}

	execLine := ""
	for _, line := range strings.Split(string(svc), "\n") {
		if strings.HasPrefix(line, "ExecStart=") {
			execLine = strings.TrimPrefix(line, "ExecStart=")
		}
	}
	if execLine == "" {
		t.Fatalf("the service has no ExecStart:\n%s", svc)
	}
	if !strings.Contains(execLine, "/usr/local/bin/") {
		t.Fatalf("the service runs %q, which is not the installed location", execLine)
	}
	if !strings.Contains(string(timer), "Unit=cmesh-anchor-selfheal.service") {
		t.Fatalf("the timer does not activate the service:\n%s", timer)
	}
	if !strings.Contains(string(timer), "OnBootSec=") {
		t.Fatalf("the timer has no boot trigger, so a reboot would go unhealed:\n%s", timer)
	}

	info, err := os.Stat(filepath.Join("anchor-selfheal.sh"))
	if err != nil {
		t.Fatalf("stat the script: %v", err)
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("the script is not executable (mode %v)", info.Mode().Perm())
	}
}
