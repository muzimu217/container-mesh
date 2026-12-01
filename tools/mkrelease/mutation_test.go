// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package main

// ★ THE MUTATION EVIDENCE FOR THE RELEASE MANIFEST (F9).
//
// ★ THE HOLE.
//
// A manifest guard that counts lines cannot tell a manifest of real
// digests from a manifest of invented ones. So the manifest was checked
// by its line count, and a defect in the digest computation — the one
// thing the manifest is FOR — passed unnoticed.
//
// ★ WHAT THIS FILE DOES.
//
// Each defect of the manifest generator is reverted, in a COPY of the
// package, and the guard that must catch it MUST GO RED. A mutation
// that survives is the important failure: it means the guard does not
// guard, and the report would be claiming a guarantee that does not
// exist.
//
// ★ WHY IT IS OPT-IN.
//
// Each mutation runs `go test`, which takes seconds. So it runs when
// CMESH_MUTATION_CHECK=1 and SKIPS with an explanation otherwise — the
// same convention as packaging/mutation_test.go. The skip is loud on
// purpose: a silently skipped check is a check nobody runs.
//
// ★ WHY IT RUNS ON A COPY.
//
// The mutation reverts the implementation, so the tree under test is
// temporarily broken. Running it in place would leave the repository
// broken if the run was interrupted, and a failing mutation would look
// like a failing build.
//
// ★ WHY THE COPY IS JUST THIS PACKAGE.
//
// The package depends on the standard library only, so the copy is a
// directory with the .go files and a one-line go.mod. Nothing has to be
// downloaded to build it.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// manifestMutation is one reverted defect and the guard that must catch
// it.
type manifestMutation struct {
	// name identifies the mutation in the report.
	name string
	// file is the file to mutate, relative to the package directory.
	file string
	// old is the text to look for.
	old string
	// new is the text to replace it with.
	new string
	// testName is the -run pattern of the guard that must go RED.
	testName string
	// blindTestName is a -run pattern of a guard that does NOT catch this
	// defect — the check that was blind to it. It is run too, and what it
	// does is reported, because "the old guard stayed green" is the proof
	// that the new guard covers something the old one did not.
	blindTestName string
}

// manifestMutations are the reverted defects of the manifest generator
// and the guards that must catch them.
func manifestMutations() []manifestMutation {
	return []manifestMutation{
		{
			// mutation: writeSums replaces the digest of every file with
			// a constant, so the manifest claims a checksum no file has.
			// The guard goes RED: TestTheManifestDigestsMatchEveryArtefact
			// — every line of the manifest disagrees with the file it names.
			// The old guard was blind to it: TestAssembleProducesCompleteRelease
			// only counts the lines, and the count does not change.
			name: "manifest-digest-constant",
			file: "main.go",
			old: `		sum, err := sha256File(filepath.Join(dir, name))
		if err != nil {
			return err
		}`,
			new: `		sum := strings.Repeat("0", 64)
		if _, err := sha256File(filepath.Join(dir, name)); err != nil {
			return err
		}`,
			testName:      "TestTheManifestDigestsMatchEveryArtefact",
			blindTestName: "TestAssembleProducesCompleteRelease",
		},
		{
			// mutation: writeSums writes a name that no file has, so the
			// manifest is a list of dangling lines.
			// The guard goes RED: TestTheManifestNamesExactlyTheArtefacts
			// — the manifest names files the release does not ship.
			// The old guard was blind to it: TestAssembleProducesCompleteRelease
			// only counts the lines, and the count does not change.
			name:          "manifest-dangling-name",
			file:          "main.go",
			old:           `		fmt.Fprintf(&b, "%s  %s\n", sum, name)`,
			new:           `		fmt.Fprintf(&b, "%s  %s\n", sum, name+".missing")`,
			testName:      "TestTheManifestNamesExactlyTheArtefacts",
			blindTestName: "TestAssembleProducesCompleteRelease",
		},
	}
}

// TestTheManifestGuardsCatchTheirMutations reverts each defect of the
// manifest generator and requires the matching guard to go RED.
//
// A mutation that SURVIVES is the important failure: it means the guard
// named in the report does not actually guard the defect, and the report
// would be claiming a guarantee that does not exist.
func TestTheManifestGuardsCatchTheirMutations(t *testing.T) {
	if os.Getenv("CMESH_MUTATION_CHECK") != "1" {
		t.Skip("the mutation check reverts each defect and re-runs the suite; " +
			"run it with CMESH_MUTATION_CHECK=1")
	}

	src, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range manifestMutations() {
		t.Run(m.name, func(t *testing.T) {
			dir := t.TempDir()
			copyPackageForMutation(t, src, dir)

			applyManifestMutation(t, filepath.Join(dir, m.file), m.old, m.new)

			out, err := runGoTest(t, dir, m.testName)
			if err == nil {
				t.Fatalf("the mutation SURVIVED: %s stayed GREEN after the defect "+
					"was reverted, so the test does not guard it.\n--- output ---\n%s",
					m.testName, out)
			}
			if !strings.Contains(out, "FAIL") {
				t.Fatalf("the mutation did not fail the way a test failure should "+
					"(the command failed for another reason): %v\n--- output ---\n%s",
					err, out)
			}
			t.Logf("the mutation was caught: %s went RED as it must", m.testName)
			t.Logf("--- the failing run of %s ---\n%s", m.testName, out)

			if m.blindTestName == "" {
				return
			}
			blindOut, blindErr := runGoTest(t, dir, m.blindTestName)
			if blindErr != nil {
				t.Logf("%s also went RED under this mutation:\n%s", m.blindTestName, blindOut)
				return
			}
			t.Logf("%s stayed GREEN under this mutation — it never covered this defect",
				m.blindTestName)
		})
	}
}

// runGoTest runs `go test . -run <pattern>` inside dir and returns the
// combined output.
func runGoTest(t *testing.T, dir, pattern string) (string, error) {
	t.Helper()
	cmd := exec.Command("go", "test", ".", "-run", pattern, "-count=1")
	cmd.Dir = dir
	// The package depends on the standard library only, so nothing has to
	// be fetched: the proxy is switched off to make that a guarantee
	// rather than a hope.
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOPROXY=off")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// applyManifestMutation replaces text in a file, failing the test when
// the text is not there.
//
// A mutation whose target is missing did not happen, and a mutation that
// did not happen would make the check pass for the wrong reason.
func applyManifestMutation(t *testing.T, path, old, new string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if !strings.Contains(string(raw), old) {
		t.Fatalf("the mutation target is not in %s:\n%s", path, old)
	}
	out := strings.Replace(string(raw), old, new, 1)
	if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// copyPackageForMutation copies the package into a directory that can be
// built on its own.
//
// The copy holds the .go files and a go.mod with no requirements, so the
// standard library is all it needs.
func copyPackageForMutation(t *testing.T, src, dst string) {
	t.Helper()
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatalf("read %s: %v", src, err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", e.Name(), err)
		}
		if err := os.WriteFile(filepath.Join(dst, e.Name()), raw, 0o644); err != nil {
			t.Fatalf("write %s: %v", e.Name(), err)
		}
	}
	goMod := "module mkrelease\n\ngo 1.24.0\n"
	if err := os.WriteFile(filepath.Join(dst, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
}
