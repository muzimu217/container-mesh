// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

// Guards for `cmesh verify` (F2).
//
// The acceptance criterion for this command is exact: a matching file is
// rc=0, a tampered file is rc=1 and is REFUSED.
//
// ★ WHY THE EXISTING TESTS WERE NOT ENOUGH.
//
// The tests in verify_test.go assert that an error came back. That is
// satisfied by ANY non-zero exit code — including 2, which is the code
// this CLI uses for a USAGE error (a bad command line). So the existing
// tests could not tell "the command refused a tampered file" from "the
// command rejected my arguments", and the criterion names the difference.
//
// ★ THE TWO EXIT CODES ARE A CONTRACT.
//
//	0 — the file matches the published digest;
//	1 — a runtime failure: the file does not match, or cannot be read;
//	2 — a usage error: the command line itself is wrong.
//
// So the guards here pin BOTH ends: rc=1 for a tampered file, and rc=2
// for a usage error. If the two codes were ever swapped, one of the two
// would go red — which is the point of pinning both.
//
// ★ AND THE COMMAND FORM THE CRITERION NAMES.
//
// The criterion writes the command as `cmesh verify --file PATH --sha256
// HEX`. The --sha256 branch had no test at all: every test used the
// --checksums SHA256SUMS branch. A branch with no test is a branch whose
// exit code nobody has ever seen.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// verifyExitCode returns the exit code the CLI would exit with for err.
//
// The code has to come from the ExitError the command returns, because
// that is what the process turns into an exit status. A plain error
// carries no code at all, so the helper fails the test when the command
// did not return an ExitError — a failure that has no exit code is not a
// refusal the user can act on.
func verifyExitCode(t *testing.T, err error) int {
	t.Helper()
	if err == nil {
		t.Fatal("the command succeeded, so there is no exit code to check")
	}
	var ee ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("the failure is not an ExitError, so it carries no exit code: %T: %v", err, err)
	}
	return ee.Code
}

// writeVerifiedFile writes a payload and returns its path and its digest.
func writeVerifiedFile(t *testing.T, dir, name string, payload []byte) (string, string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, payload, 0o755); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(payload)
	return path, hex.EncodeToString(sum[:])
}

// TestVerifyTamperedDigestExitsWithCodeOne: a file whose digest does not
// match must be refused with exit code 1 — the runtime failure code —
// and not with 2, the usage error code.
//
// Both command forms are covered, because both have their own branch in
// runVerify and each branch carries its own exit code.
func TestVerifyTamperedDigestExitsWithCodeOne(t *testing.T) {
	dir := t.TempDir()
	target, digest := writeVerifiedFile(t, dir, "cmesh-latest-linux-amd64", []byte("binary payload"))
	other := strings.Repeat("0", 64)
	if other == digest {
		t.Fatal("the fixture digest is the wrong one")
	}
	sums := filepath.Join(dir, "SHA256SUMS")
	if err := os.WriteFile(sums, []byte(other+"  cmesh-latest-linux-amd64\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// The --checksums form.
	err := Run([]string{"verify", "--file", target, "--checksums", sums})
	if err == nil {
		t.Fatal("verify accepted a file whose digest does not match")
	}
	if code := verifyExitCode(t, err); code != 1 {
		t.Fatalf("a tampered file exited %d, want 1 (1 is a runtime failure, 2 is a usage error)", code)
	}
	if !strings.Contains(err.Error(), "mismatch") {
		t.Fatalf("the refusal does not say what went wrong: %v", err)
	}

	// The --sha256 form — the command line the acceptance criterion names.
	err = Run([]string{"verify", "--file", target, "--sha256", other})
	if err == nil {
		t.Fatal("verify accepted a file whose digest does not match")
	}
	if code := verifyExitCode(t, err); code != 1 {
		t.Fatalf("a tampered file exited %d, want 1 (1 is a runtime failure, 2 is a usage error)", code)
	}
}

// TestVerifyAcceptsTheSha256ArgumentForm: the command form the acceptance
// criterion names — `cmesh verify --file PATH --sha256 HEX` — must accept
// a matching file with exit code 0.
//
// This branch had no test at all: every other test used --checksums.
func TestVerifyAcceptsTheSha256ArgumentForm(t *testing.T) {
	dir := t.TempDir()
	target, digest := writeVerifiedFile(t, dir, "cmesh-v1.0.0-rc2-linux-amd64", []byte("binary payload"))

	out := captureStdout(t, func() {
		if err := Run([]string{"verify", "--file", target, "--sha256", digest}); err != nil {
			t.Fatalf("verify rejected a matching file: %v", err)
		}
	})
	if !strings.Contains(out, "ok") {
		t.Fatalf("verify output does not report success: %q", out)
	}
	if !strings.Contains(out, digest) {
		t.Fatalf("verify output does not carry the digest it verified: %q", out)
	}
}

// TestVerifyUsageErrorsExitWithCodeTwo: a wrong command line must exit
// with 2, not with 1.
//
// This is the other end of the contract the acceptance criterion names.
// Without it, "exits 1" could be satisfied by a command that treats
// every failure as a usage error — and the criterion would still be met
// by a command that cannot tell the two apart.
func TestVerifyUsageErrorsExitWithCodeTwo(t *testing.T) {
	dir := t.TempDir()
	target, _ := writeVerifiedFile(t, dir, "cmesh", []byte("x"))

	for _, args := range [][]string{
		{"verify"},                               // no file
		{"verify", "--file", target},             // nothing to verify against
		{"verify", "--file", target, "--sha256"}, // the digest is missing
	} {
		err := Run(args)
		if err == nil {
			t.Fatalf("verify accepted the wrong command line: %v", args)
		}
		if code := verifyExitCode(t, err); code != 2 {
			t.Fatalf("verify exited %d for the wrong command line %v, want 2 (a usage error)", code, args)
		}
	}
}

// TestVerifyRefusesToRunAFileWhoseDigestDoesNotMatch: the other half of
// the criterion — the command REFUSES.
//
// The file under test is an executable script that leaves a marker
// behind. If any part of the verify path ever ran the file it verifies,
// the marker would appear. So the marker staying absent is the proof
// that a tampered file is refused and not executed — and that verify
// only ever reads what it verifies.
//
// ★ BOTH COMMAND FORMS ARE COVERED, because each form has its own
// branch in runVerify, and a refusal that only one of them makes is not
// a refusal.
func TestVerifyRefusesToRunAFileWhoseDigestDoesNotMatch(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "the-file-was-executed")
	target := filepath.Join(dir, "cmesh-latest-linux-amd64")
	script := "#!/bin/sh\ntouch '" + marker + "'\n"
	if err := os.WriteFile(target, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	wrong := strings.Repeat("0", 64)
	sums := filepath.Join(dir, "SHA256SUMS")
	if err := os.WriteFile(sums, []byte(wrong+"  cmesh-latest-linux-amd64\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, form := range [][]string{
		{"verify", "--file", target, "--checksums", sums},
		{"verify", "--file", target, "--sha256", wrong},
	} {
		err := Run(form)
		if err == nil {
			t.Fatalf("verify accepted a file whose digest does not match: %v", form)
		}
		if code := verifyExitCode(t, err); code != 1 {
			t.Fatalf("a tampered file exited %d, want 1: %v", code, form)
		}
		if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
			t.Fatalf("verify RAN the file it was verifying: the marker %s exists", marker)
		}
	}
}
