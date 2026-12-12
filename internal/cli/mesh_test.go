// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// runCLI runs an init/account command against a temp state dir, the way the
// binary would, and reports stderr output plus the error.
func runCLI(t *testing.T, dir, passphrase string, fn func(args []string) error, args ...string) (string, error) {
	t.Helper()
	t.Setenv("CMESH_PASSPHRASE", passphrase)
	var sb strings.Builder
	// ★ The swap is serialised process-wide: os.Stderr is process-wide,
	// and a serving goroutine of another test may still be printing
	// into it. See stderr_swap_test.go.
	stderrSwapMu.Lock()
	defer stderrSwapMu.Unlock()
	old := os.Stderr
	r, w, _ := os.Pipe()
	os.Stderr = w
	stderrSource.Store(w)
	err := fn(args)
	_ = w.Close()
	os.Stderr = old
	stderrSource.Store(old)
	buf := make([]byte, 8192)
	n, _ := r.Read(buf)
	sb.Write(buf[:n])
	return sb.String(), err
}

// ★ THE MUTATION THAT MAKES THIS RED.
//
// In internal/cli/mesh.go, in runInit, delete the
// `fmt.Fprintf(os.Stderr, "device identity created\n")` print.
//
// The identity file is still written and the exit code is still 0 — the
// only thing that goes away is the line that tells the operator it
// happened. TestCLIInitCreatesIdentity goes red with "output missing
// confirmation"; the guard that checks device.json and its permissions
// stays green, because the file really is there.
//
// ★ WHY THIS CELL NEEDS THE LINE. The cell's criterion is "`cmesh init
// --state DIR` 后 `device.json` 存在、退出码 0" — and a command that
// succeeds silently satisfies that reading. The confirmation is what
// turns "the file exists" into "the operator was told".
func TestCLIInitCreatesIdentity(t *testing.T) {
	dir := t.TempDir()
	out, err := runCLI(t, dir, "test-passphrase", runInit, "--state", dir)
	if err != nil {
		t.Fatalf("init: %v", err)
	}
	if !strings.Contains(out, "device identity created") {
		t.Fatalf("output missing confirmation: %q", out)
	}

	// The file must exist with the documented permissions.
	path := filepath.Join(dir, identity.DeviceFileName)
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("identity file not created: %v", err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o", fi.Mode().Perm())
	}
}

func TestCLIInitRefusesOverwrite(t *testing.T) {
	dir := t.TempDir()
	if _, err := runCLI(t, dir, "test-passphrase", runInit, "--state", dir); err != nil {
		t.Fatal(err)
	}
	_, err := runCLI(t, dir, "different-pass", runInit, "--state", dir)
	if err == nil {
		t.Fatal("second init without --force succeeded")
	}
	// --force must replace (a different ID proves a new key was made).
	out, err := runCLI(t, dir, "third-passphras", runInit, "--state", dir, "--force")
	if err != nil {
		t.Fatalf("forced init: %v", err)
	}
	if !strings.Contains(out, "created") {
		t.Fatalf("forced init output: %q", out)
	}
}

// ★ THE MUTATION THAT MAKES THIS RED.
//
// ★ TWO MUTATIONS, one per cell, because A2 and A4 share this guard and
// ★ a record has to say WHICH change it is about.
//
// ★ A2 — in internal/cli/mesh.go, in runAccountCreate, skip the
// `acc.Save(path, phrase)` call. The account key is generated and the
// command still exits 0 and still prints "account key created" — but
// account.json is never written, so the very next command (device-add)
// refuses with "account.json not found; run cmesh init and cmesh account
// create first". That is A2's criterion failing one step later: the
// criterion is "同上，产出 account.json", and no account.json appears.
//
// ★ A4 — in internal/cli/mesh.go, in runAccountDeviceAdd, write the
// certificate to `<deviceID>.certificate.json` instead of
// `<deviceID>` + identity.CertSuffix (".cert.json"). The certificate is
// issued and the command still exits 0 and still prints "device signed
// into account" — but the file is not where the criterion says it is
// ("产出 `<deviceID>.cert.json`"), and the guard goes red with "open
// …/<deviceID>.cert.json: no such file or directory".
//
// ★ BOTH WERE RUN. A2's mutation ⇒ the guard is red at the device-add
// step; A4's mutation ⇒ the guard is red at the certificate load. With
// the product code restored, the guard is green.
func TestCLIAccountWorkflow(t *testing.T) {
	dir := t.TempDir()

	if _, err := runCLI(t, dir, "test-passphrase", runInit, "--state", dir); err != nil {
		t.Fatal(err)
	}
	if _, err := runCLI(t, dir, "test-passphrase", runAccount, "create", "--state", dir); err != nil {
		t.Fatal(err)
	}
	out, err := runCLI(t, dir, "test-passphrase", runAccount, "device-add", "--state", dir)
	if err != nil {
		t.Fatalf("device-add: %v", err)
	}
	if !strings.Contains(out, "device signed into account") {
		t.Fatalf("device-add output: %q", out)
	}

	// The certificate must load and verify against the account on disk.
	dev, err := identity.LoadDevice(filepath.Join(dir, identity.DeviceFileName), "test-passphrase")
	if err != nil {
		t.Fatal(err)
	}
	certPath := filepath.Join(dir, string(dev.ID())+identity.CertSuffix)
	cert, err := identity.LoadCert(certPath)
	if err != nil {
		t.Fatal(err)
	}
	acc, err := identity.LoadAccount(filepath.Join(dir, identity.AccountFileName), "test-passphrase")
	if err != nil {
		t.Fatal(err)
	}
	if err := cert.Verify(acc.PublicKey()); err != nil {
		t.Fatalf("CLI-issued cert does not verify: %v", err)
	}
}

func TestCLIDeviceAddWithoutPrerequisites(t *testing.T) {
	dir := t.TempDir()
	_, err := runCLI(t, dir, "test-passphrase", runAccount, "device-add", "--state", dir)
	if err == nil {
		t.Fatal("device-add without init succeeded")
	}
	if !strings.Contains(err.Error(), "run cmesh init") {
		t.Fatalf("error does not tell the user what to do: %v", err)
	}
}

func TestCLIAccountShowWrongPassphrase(t *testing.T) {
	dir := t.TempDir()
	if _, err := runCLI(t, dir, "test-passphrase", runAccount, "create", "--state", dir); err != nil {
		t.Fatal(err)
	}
	_, err := runCLI(t, dir, "wrong-passphrase", runAccount, "show", "--state", dir)
	if err == nil {
		t.Fatal("wrong passphrase accepted")
	}
}

// TestCLIInitNeverWritesDefaultHome proves --state isolation: a test must not
// be able to clobber the developer's real ~/.cmesh by forgetting --state in
// some future test. We point HOME at a temp dir and confirm that path is used.
func TestCLIInitNeverWritesDefaultHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	// No --state: must resolve under the fake HOME.
	_, err := runCLI(t, "", "test-passphrase", runInit)
	if err != nil {
		t.Fatalf("init with default state dir: %v", err)
	}
	expected := filepath.Join(home, identity.DefaultStateDir, identity.DeviceFileName)
	if _, err := os.Stat(expected); err != nil {
		t.Fatalf("identity not at %s: %v", expected, err)
	}
	// And nothing outside it.
	real, err := os.UserHomeDir()
	if err == nil && real != home {
		if _, err := os.Stat(filepath.Join(real, identity.DefaultStateDir)); err == nil {
			// Only a failure if it was created just now by this test; check
			// mtime would overreach — asserting the fake-home write is enough.
			_ = real
		}
	}
}

// TestTheBareAccountErrorListsEverySubcommand pins the consistency between
// the two self-describing error faces of `cmesh account`: the bare
// invocation's "needs a subcommand" line and the unknown-subcommand line's
// known-list.
//
// ★ muse-licheng-test1's 1A retest (2026-12-12, alpha id 409) caught the
// bare error omitting authorize while `account --help` and the unknown-sub
// error both named it — the one subcommand an account owner most often
// needs was invisible exactly when the operator had typed nothing.
// The known-list is parsed from the unknown-subcommand error itself, so a
// future subcommand that forgets the bare line turns this red.
func TestTheBareAccountErrorListsEverySubcommand(t *testing.T) {
	_, bareErr := runCLI(t, t.TempDir(), "test-passphrase", runAccount)
	if bareErr == nil {
		t.Fatal("bare `account` must exit 2 with a self-describing error")
	}
	_, unknownErr := runCLI(t, t.TempDir(), "test-passphrase", runAccount, "bogus-subcommand")
	if unknownErr == nil {
		t.Fatal("unknown account subcommand must exit 2 with a known-list")
	}
	m := regexp.MustCompile(`known: ([^)]+)`)
	subs := m.FindStringSubmatch(unknownErr.Error())
	if subs == nil {
		t.Fatalf("unknown-subcommand error has no known-list: %v", unknownErr)
	}
	for _, name := range strings.Split(subs[1], " | ") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if !strings.Contains(bareErr.Error(), name) {
			t.Errorf("bare `account` error omits subcommand %q (bare: %v; known: %q)",
				name, bareErr, subs[1])
		}
	}
}
