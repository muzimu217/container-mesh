// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

// ★ THE MUTATION EVIDENCE FOR `cmesh verify` (F2).
//
// ★ THE HOLE.
//
// The verify tests asserted that an error came back. Any non-zero exit
// code satisfies that — including 2, the code this CLI uses for a USAGE
// error. So the exit code the acceptance criterion names (rc=1 for a
// tampered file) was never pinned, and a defect that turned the refusal
// into a usage error would have passed every test.
//
// ★ WHAT THIS FILE DOES.
//
// Each defect of the verify command is reverted, in a COPY of the
// repository, and the guard that must catch it MUST GO RED. A mutation
// that survives is the important failure: it means the guard does not
// guard, and the report would be claiming a guarantee that does not
// exist.
//
// ★ WHY IT IS OPT-IN.
//
// Each mutation runs `go test`, which takes seconds. So it runs when
// CMESH_MUTATION_CHECK=1 and SKIPS with an explanation otherwise — the
// same convention as packaging/mutation_test.go.
//
// ★ WHY IT RUNS ON A COPY.
//
// The mutation reverts the implementation, so the tree under test is
// temporarily broken. Running it in place would leave the repository
// broken if the run was interrupted, and a failing mutation would look
// like a failing build. The working tree is never touched.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// verifyMutation is one reverted defect and the guard that must catch it.
type verifyMutation struct {
	// name identifies the mutation in the report.
	name string
	// file is the path of the file to mutate, relative to the repo root.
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

// verifyMutations are the reverted defects of `cmesh verify` and the
// guards that must catch them.
func verifyMutations() []verifyMutation {
	return []verifyMutation{
		{
			// mutation: the --sha256 branch answers a digest that does not
			// match with the usage error code 2 instead of the runtime
			// failure code 1.
			// The guard goes RED: TestVerifyTamperedDigestExitsWithCodeOne
			// — a tampered file exits 2, so the criterion's rc=1 is not met.
			// The old guard was blind to it: TestVerifyRejectsMismatchedDigest
			// only asserts that an error came back, and 2 is an error too.
			name: "verify-sha256-mismatch-exit-code",
			file: "internal/cli/verify.go",
			old: `		if expected != sum {
			return ExitError{Code: 1, Err: fmt.Errorf(
				"checksum mismatch for %s\n  expected %s\n  actual   %s\nThe file does NOT match the published digest — do not run it",
				*file, expected, sum)}`,
			new: `		if expected != sum {
			return ExitError{Code: 2, Err: fmt.Errorf(
				"checksum mismatch for %s\n  expected %s\n  actual   %s\nThe file does NOT match the published digest — do not run it",
				*file, expected, sum)}`,
			testName:      "TestVerifyTamperedDigestExitsWithCodeOne",
			blindTestName: "TestVerifyRejectsMismatchedDigest",
		},
		{
			// mutation: the --checksums branch answers a digest that does
			// not match with the usage error code 2 instead of the runtime
			// failure code 1.
			// The guard goes RED: TestVerifyTamperedDigestExitsWithCodeOne
			// — a tampered file exits 2, so the criterion's rc=1 is not met.
			// The old guard was blind to it: TestVerifyRejectsMismatchedDigest
			// only asserts that an error came back, and 2 is an error too.
			name: "verify-checksums-mismatch-exit-code",
			file: "internal/cli/verify.go",
			old: `		if expected != sum {
			return ExitError{Code: 1, Err: fmt.Errorf(
				"checksum mismatch for %s\n  expected %s (%s)\n  actual   %s\nThe file does NOT match the published digest — do not run it",
				*file, expected, name, sum)}`,
			new: `		if expected != sum {
			return ExitError{Code: 2, Err: fmt.Errorf(
				"checksum mismatch for %s\n  expected %s (%s)\n  actual   %s\nThe file does NOT match the published digest — do not run it",
				*file, expected, name, sum)}`,
			testName:      "TestVerifyTamperedDigestExitsWithCodeOne",
			blindTestName: "TestVerifyRejectsMismatchedDigest",
		},
		{
			// mutation: the --sha256 branch compares the digest with the
			// wrong polarity, so a file that does NOT match is accepted.
			// The guard goes RED: TestVerifyRefusesToRunAFileWhoseDigestDoesNotMatch
			// — the tampered file is accepted, so nothing is refused.
			// The refusal guard goes RED with it:
			// TestVerifyTamperedDigestExitsWithCodeOne — there is no exit
			// code to check, because the command did not fail.
			name: "verify-refusal-removed",
			file: "internal/cli/verify.go",
			old: `		if expected != sum {
			return ExitError{Code: 1, Err: fmt.Errorf(
				"checksum mismatch for %s\n  expected %s\n  actual   %s\nThe file does NOT match the published digest — do not run it",
				*file, expected, sum)}`,
			new: `		if expected == sum {
			return ExitError{Code: 1, Err: fmt.Errorf(
				"checksum mismatch for %s\n  expected %s\n  actual   %s\nThe file does NOT match the published digest — do not run it",
				*file, expected, sum)}`,
			testName: "TestVerifyRefusesToRunAFileWhoseDigestDoesNotMatch",
		},
		{
			// mutation: the --checksums branch compares the digest with
			// the wrong polarity, so a file that does NOT match is
			// accepted.
			// The guard goes RED: TestVerifyRefusesToRunAFileWhoseDigestDoesNotMatch
			// — the tampered file is accepted, so nothing is refused.
			// The refusal guard goes RED with it:
			// TestVerifyTamperedDigestExitsWithCodeOne — there is no exit
			// code to check, because the command did not fail.
			name: "verify-checksums-refusal-removed",
			file: "internal/cli/verify.go",
			old: `		if expected != sum {
			return ExitError{Code: 1, Err: fmt.Errorf(
				"checksum mismatch for %s\n  expected %s (%s)\n  actual   %s\nThe file does NOT match the published digest — do not run it",
				*file, expected, name, sum)}`,
			new: `		if expected == sum {
			return ExitError{Code: 1, Err: fmt.Errorf(
				"checksum mismatch for %s\n  expected %s (%s)\n  actual   %s\nThe file does NOT match the published digest — do not run it",
				*file, expected, name, sum)}`,
			testName: "TestVerifyRefusesToRunAFileWhoseDigestDoesNotMatch",
		},
		{
			// mutation: a USAGE error answers with the runtime failure
			// code 1 instead of the usage error code 2.
			//
			// ★ ★ WHY THIS ONE IS HERE AND NOT WITH THE OTHERS. ★ ★ The
			// ★ ★ criterion has two codes in it: "rc=1 (and rc=2 is a
			// ★ ★ usage error)". ★ ★ The mutations above prove that the
			// ★ ★ mismatch answers 1 — ★ ★ but nothing proved that a
			// ★ ★ usage error answers 2. ★ ★ ★ So the boundary between
			// ★ ★ the two codes was unproven, ★ ★ and a command that
			// ★ ★ answered 1 for a wrong command line would have passed
			// ★ ★ every guard in the file.
			//
			// The guard goes RED: TestVerifyUsageErrorsExitWithCodeTwo
			// — verify exits 1 for the wrong command line, want 2.
			//
			// ★ ★ AND THE OLD GUARD IS BLIND TO IT: ★ ★
			// TestVerifyRejectsMismatchedDigest only asserts that an
			// error came back, and 1 is an error too.
			name: "verify-usage-error-exit-code",
			file: "internal/cli/verify.go",
			old: `	if err := fs.Parse(args); err != nil {
		return ExitError{Code: 2, Err: err}
	}
	if *file == "" {
		return ExitError{Code: 2, Err: errors.New(
			"usage: cmesh verify --file PATH [--checksums SHA256SUMS] [--expect NAME] | --sha256 HEX")}
	}`,
			new: `	if err := fs.Parse(args); err != nil {
		return ExitError{Code: 1, Err: err}
	}
	if *file == "" {
		return ExitError{Code: 1, Err: errors.New(
			"usage: cmesh verify --file PATH [--checksums SHA256SUMS] [--expect NAME] | --sha256 HEX")}
	}`,
			testName:      "TestVerifyUsageErrorsExitWithCodeTwo",
			blindTestName: "TestVerifyRejectsMismatchedDigest",
		},
	}
}

// TestTheVerifyGuardsCatchTheirMutations reverts each defect of
// `cmesh verify` and requires the matching guard to go RED.
//
// A mutation that SURVIVES is the important failure: it means the guard
// named in the report does not actually guard the defect, and the report
// would be claiming a guarantee that does not exist.
func TestTheVerifyGuardsCatchTheirMutations(t *testing.T) {
	if os.Getenv("CMESH_MUTATION_CHECK") != "1" {
		t.Skip("the mutation check reverts each defect and re-runs the suite; " +
			"run it with CMESH_MUTATION_CHECK=1")
	}

	root := verifyRepoRoot(t)
	for _, m := range verifyMutations() {
		t.Run(m.name, func(t *testing.T) {
			dir := t.TempDir()
			copyRepoForVerifyMutation(t, root, dir)

			applyVerifyMutation(t, filepath.Join(dir, m.file), m.old, m.new)

			out, err := runVerifyGoTest(t, dir, m.testName)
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
			blindOut, blindErr := runVerifyGoTest(t, dir, m.blindTestName)
			if blindErr != nil {
				t.Logf("%s also went RED under this mutation:\n%s", m.blindTestName, blindOut)
				return
			}
			t.Logf("%s stayed GREEN under this mutation — it never covered this defect",
				m.blindTestName)
		})
	}
}

// verifyRepoRoot returns the repository root, derived from the working
// directory of the test binary (which is the package directory).
func verifyRepoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	// This package lives at <root>/internal/cli/.
	return filepath.Dir(filepath.Dir(wd))
}

// runVerifyGoTest runs `go test ./internal/cli/ -run <pattern>` inside
// dir and returns the combined output.
func runVerifyGoTest(t *testing.T, dir, pattern string) (string, error) {
	t.Helper()
	cmd := exec.Command("go", "test", "./internal/cli/", "-run", pattern, "-count=1")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// applyVerifyMutation replaces text in a file, failing the test when the
// text is not there.
//
// A mutation whose target is missing did not happen, and a mutation that
// did not happen would make the check pass for the wrong reason.
func applyVerifyMutation(t *testing.T, path, old, new string) {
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

// copyRepoForVerifyMutation copies the parts of the repository a mutation
// test needs.
//
// The heavy directories (the git objects, the web assets, the release
// staging tree) are skipped: they are large, they are not compiled by the
// package under test, and copying them would make the check slow for no
// benefit.
func copyRepoForVerifyMutation(t *testing.T, src, dst string) {
	t.Helper()
	skip := map[string]bool{
		".git": true, "dist": true, "web": true, "out": true,
		"node_modules": true, "marketing": true, ".zcode": true,
	}
	err := filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, relErr := filepath.Rel(src, path)
		if relErr != nil {
			return relErr
		}
		if rel == "." {
			return nil
		}
		top := strings.SplitN(rel, string(os.PathSeparator), 2)[0]
		if skip[top] {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		return os.WriteFile(target, raw, info.Mode().Perm())
	})
	if err != nil {
		t.Fatalf("copy the repository: %v", err)
	}
}
