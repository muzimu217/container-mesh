// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package main

// Guards for the release manifest (F9).
//
// SHA256SUMS is the only thing a downloader can check, so the manifest
// has to be checked HERE as well:
//
//   - every line must carry the digest OF THE FILE IT NAMES;
//   - the set of names in the manifest must be exactly the set of files
//     in the release, minus SHA256SUMS itself.
//
// ★ WHY COUNTING THE LINES IS NOT ENOUGH.
//
// The manifest is generated, so its line count is the asset count by
// construction: seven lines can be seven digests of seven files that
// exist, or seven digests of seven names that do not, or seven digests
// that belong to a different set of files, and the count is the same in
// all three cases. A guard that only counts lines therefore proves
// nothing about the manifest a user downloads.
//
// ★ AND WHY THE TWO HALVES ARE SEPARATE GUARDS.
//
// A manifest can be perfectly complete and still lie about the digests
// (the right names, the wrong sums), and it can have correct digests
// for a set of names that does not match the release (the right sums,
// the wrong files). Each half has its own way of being wrong, so each
// half has its own guard — and each of them is shown to be able to go
// red in tools/mkrelease/mutation_test.go.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// manifestLine is one parsed line of a SHA256SUMS file.
type manifestLine struct {
	// sum is the digest the manifest claims for the file.
	sum string
	// name is the file name the digest belongs to.
	name string
}

// readManifest parses the SHA256SUMS of a release directory.
//
// A line that is not "<digest>  <name>" is a broken manifest, so it is a
// hard failure here rather than a line that is skipped: a line the parser
// cannot read is a line the user cannot use either.
func readManifest(t *testing.T, dir string) []manifestLine {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "SHA256SUMS"))
	if err != nil {
		t.Fatalf("read SHA256SUMS: %v", err)
	}
	var out []manifestLine
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			t.Fatalf("SHA256SUMS has a line that is not \"<digest>  <name>\": %q", line)
		}
		out = append(out, manifestLine{
			sum:  strings.ToLower(fields[0]),
			name: strings.TrimPrefix(fields[1], "*"),
		})
	}
	return out
}

// sampleRelease assembles a small release and returns its output
// directory.
//
// The release holds two binaries, their two latest aliases, their two
// archives and the installer — seven assets plus the manifest itself.
func sampleRelease(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	out := filepath.Join(root, "out")
	writeBinary(t, bin, "cmesh-v1.0.0-linux-amd64")
	writeBinary(t, bin, "cmesh-v1.0.0-darwin-arm64")
	installer := filepath.Join(root, "install.sh")
	if err := os.WriteFile(installer, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := assemble(bin, out, "v1.0.0", installer, ""); err != nil {
		t.Fatalf("the release failed: %v", err)
	}
	return out
}

// TestTheManifestDigestsMatchEveryArtefact: EVERY line of SHA256SUMS must
// carry the digest of the file that line names.
//
// This is the half of the acceptance criterion that counts nothing. The
// digest in the manifest is recomputed from the file that is actually in
// the release directory, and the two must be equal — for every line, not
// for the first one and not for the count.
func TestTheManifestDigestsMatchEveryArtefact(t *testing.T) {
	out := sampleRelease(t)
	lines := readManifest(t, out)
	if len(lines) == 0 {
		t.Fatal("the manifest is empty, so it guards nothing")
	}
	for _, l := range lines {
		got, err := sha256File(filepath.Join(out, l.name))
		if err != nil {
			t.Errorf("SHA256SUMS names %s, which is not a file of the release: %v", l.name, err)
			continue
		}
		if got != l.sum {
			t.Errorf("SHA256SUMS says %s is %s, but the file in the release hashes to %s",
				l.name, l.sum, got)
		}
	}
}

// TestTheManifestNamesExactlyTheArtefacts: the names in the manifest must
// be exactly the files of the release, minus the manifest itself.
//
// Three separate failures are caught here:
//
//   - a DANGLING line: the manifest names a file the release does not
//     ship, so a user who checks the download finds nothing;
//   - a MISSING line: the release ships a file the manifest does not
//     name, so a user who checks the download cannot check that file at
//     all;
//   - the manifest listing ITSELF, which is the one name it must not
//     carry — its own digest cannot be inside itself.
func TestTheManifestNamesExactlyTheArtefacts(t *testing.T) {
	out := sampleRelease(t)
	lines := readManifest(t, out)

	listed := map[string]bool{}
	for _, l := range lines {
		if listed[l.name] {
			t.Errorf("SHA256SUMS lists %s twice", l.name)
		}
		listed[l.name] = true
	}
	if listed["SHA256SUMS"] {
		t.Error("SHA256SUMS lists itself: the manifest must not carry its own name")
	}

	entries, err := os.ReadDir(out)
	if err != nil {
		t.Fatal(err)
	}
	onDisk := map[string]bool{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		onDisk[e.Name()] = true
	}

	for name := range listed {
		if !onDisk[name] {
			t.Errorf("SHA256SUMS has a dangling line: it names %s, which the release does not ship", name)
		}
	}
	for name := range onDisk {
		if name == "SHA256SUMS" {
			continue
		}
		if !listed[name] {
			t.Errorf("the release ships %s, but SHA256SUMS does not list it", name)
		}
	}
	if want := len(onDisk) - 1; len(lines) != want {
		t.Errorf("SHA256SUMS has %d lines, want %d (the assets minus the manifest itself)", len(lines), want)
	}
}
