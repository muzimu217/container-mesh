// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestAuthorizeLandsTheCertificateWhereTheAnchorLooksForIt pins where
// `cmesh account authorize` puts the certificate it issues.
//
// ★ THE DEFECT. ★
//
// The anchor adopts certificates that appear in <state>/certs/ — the
// watcher is internal/cli/discovery.go's watchApprovals. A certificate
// written to the state ROOT is never adopted.
//
// `account authorize` used to write to the state root and then tell the
// operator to "drop it into that host's certs directory". That
// instruction is right when the account holder is a DIFFERENT machine
// from the anchor — the certificate has to be carried over.
//
// ★ ⇒ It is wrong when the account holder IS the anchor, which is the
// ★ ⇒ single-machine shape: `serve-discovery` on the same box as the
// ★ ⇒ account. There the operator has to copy the file by hand, and
// ★ ⇒ the join sits waiting for approval until they do.
//
// ★ ⇒ Two independent testers hit it on v1.0.0-rc3, from different
// ★ ⇒ machines, and reported it the same way: the certificate landed in
// ★ ⇒ the state root, the anchor did not adopt it, and the joiner
// ★ ⇒ waited.
//
// ★ THE MUTATION THAT MAKES THIS RED.
//
// Take the `certs/` lookup out of the default path — write to the state
// root as before. The certificate lands beside the account file, the
// anchor never adopts it, and this test fails.
//
// ★ ★ And the guard is about the CERTIFICATE'S PLACE, not about a line
// ★ ★ of output: the file is where it is, and that is the property.
func TestAuthorizeLandsTheCertificateWhereTheAnchorLooksForIt(t *testing.T) {
	dir := t.TempDir()

	// The anchor's shape: the state directory has a certs/ directory,
	// which is exactly what serve-discovery creates and watches.
	certsDir := filepath.Join(dir, "certs")
	if err := os.MkdirAll(certsDir, 0o700); err != nil {
		t.Fatal(err)
	}

	pass := "authorize-certs-test-pass"
	if err := Run([]string{"init", "--state", dir, "--passphrase", pass}); err != nil {
		t.Fatalf("init: %v", err)
	}
	if err := Run([]string{"account", "create", "--state", dir, "--passphrase", pass}); err != nil {
		t.Fatalf("account create: %v", err)
	}
	if err := Run([]string{"account", "device-add", "--state", dir,
		"--device-passphrase", pass, "--account-passphrase", pass}); err != nil {
		t.Fatalf("device-add: %v", err)
	}

	// A second device's public key — the one a joiner hands over.
	other := t.TempDir()
	if err := Run([]string{"init", "--state", other, "--passphrase", pass}); err != nil {
		t.Fatalf("init the joiner: %v", err)
	}
	pub := captureStdout(t, func() {
		if err := Run([]string{"show-pub", "--state", other, "--device-passphrase", pass}); err != nil {
			t.Fatalf("show-pub: %v", err)
		}
	})
	pubLine := ""
	for _, line := range strings.Split(pub, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if i := strings.Index(line, ":"); i >= 0 {
			line = strings.TrimSpace(line[i+1:])
		}
		if line != "" {
			pubLine = line
			break
		}
	}
	if pubLine == "" {
		t.Fatalf("show-pub printed no key:\n%s", pub)
	}

	captureStderrFor(t, func() {
		if err := Run([]string{"account", "authorize", "--state", dir,
			"--account-passphrase", pass, "--pub", pubLine}); err != nil {
			t.Fatalf("account authorize: %v", err)
		}
	})

	// ★ THE CERTIFICATE MUST BE IN THE DIRECTORY THE ANCHOR WATCHES.
	entries, err := os.ReadDir(certsDir)
	if err != nil {
		t.Fatal(err)
	}
	found := ""
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".cert.json") {
			found = e.Name()
		}
	}
	if found == "" {
		rootEntries, _ := os.ReadDir(dir)
		var names []string
		for _, e := range rootEntries {
			if strings.HasSuffix(e.Name(), ".cert.json") {
				names = append(names, e.Name())
			}
		}
		t.Fatalf("the certificate did not land in the anchor's certs directory (%s).\n"+
			"It is in the state root instead: %v\n"+
			"An anchor only adopts certificates that appear in certs/, so a join "+
			"waits for approval until an operator copies the file by hand.",
			certsDir, names)
	}
}

// TestAuthorizeKeepsTheStateRootWhenThereIsNoAnchor: the certificate
// goes where it always went when the account holder is a DIFFERENT
// machine from the anchor, and the operator is told to carry it over.
//
// ★ ★ The fix must not move the certificate on a box that is NOT an
// ★ ★ anchor — there is nothing to hand it to but another machine, and
// ★ ★ the state root is the obvious place to pick it up from. ★ ★
func TestAuthorizeKeepsTheStateRootWhenThereIsNoAnchor(t *testing.T) {
	dir := t.TempDir() // ★ no certs/ directory: this box is not an anchor.

	pass := "authorize-noanchor-test-pass"
	if err := Run([]string{"init", "--state", dir, "--passphrase", pass}); err != nil {
		t.Fatalf("init: %v", err)
	}
	if err := Run([]string{"account", "create", "--state", dir, "--passphrase", pass}); err != nil {
		t.Fatalf("account create: %v", err)
	}
	if err := Run([]string{"account", "device-add", "--state", dir,
		"--device-passphrase", pass, "--account-passphrase", pass}); err != nil {
		t.Fatalf("device-add: %v", err)
	}

	other := t.TempDir()
	if err := Run([]string{"init", "--state", other, "--passphrase", pass}); err != nil {
		t.Fatalf("init the joiner: %v", err)
	}
	pub := captureStdout(t, func() {
		if err := Run([]string{"show-pub", "--state", other, "--device-passphrase", pass}); err != nil {
			t.Fatalf("show-pub: %v", err)
		}
	})
	pubLine := ""
	for _, line := range strings.Split(pub, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if i := strings.Index(line, ":"); i >= 0 {
			line = strings.TrimSpace(line[i+1:])
		}
		if line != "" {
			pubLine = line
			break
		}
	}
	if pubLine == "" {
		t.Fatalf("show-pub printed no key:\n%s", pub)
	}

	captureStderrFor(t, func() {
		if err := Run([]string{"account", "authorize", "--state", dir,
			"--account-passphrase", pass, "--pub", pubLine}); err != nil {
			t.Fatalf("account authorize: %v", err)
		}
	})

	rootEntries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	found := ""
	for _, e := range rootEntries {
		if strings.HasSuffix(e.Name(), ".cert.json") {
			found = e.Name()
		}
	}
	if found == "" {
		t.Fatal("the certificate is not in the state root: on a machine that is not " +
			"an anchor there is nothing else to hand it to")
	}
}
