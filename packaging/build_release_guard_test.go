// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package packaging

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestTheReleaseBuilderRefusesTheOutputDirectoriesItMustNotDelete
// runs packaging/build_release_test.sh.
//
// WHY IT IS A SHELL TEST AND NOT A GO ONE.
//
// The rule being guarded lives in a shell script, and the script's own
// shape (a positional argument that becomes an `rm -rf` target) is a
// shell-shaped problem. So the test is written in shell, in the repo's
// existing convention (packaging/install_test.sh), and this Go test is
// the thing that makes CI run it.
//
// The assertions are NOT here: they are in the shell file, where the
// refusal messages can be read as an operator reads them.
//
// The Go side has two jobs: RUN IT, and fail if it does not pass — a
// missing file must fail here too, otherwise a deleted shell test would
// silently stop guarding anything.
//
// AND IT HANDS THE TEST A SCRATCH DIRECTORY. The shell test runs the
// builder against real system paths, so it is written to be unable to
// delete anything: the builder only ever reaches an `rm` that logs the
// request instead of performing it. The one directory the test writes to
// is this one, and Go removes it — a test about a destructive delete
// carries no delete of its own.
func TestTheReleaseBuilderRefusesTheOutputDirectoriesItMustNotDelete(t *testing.T) {
	cmd := exec.Command("bash", "packaging/build_release_test.sh")
	cmd.Dir = repoRoot(t)
	cmd.Env = append(os.Environ(), "CMESH_BUILD_TEST_SCRATCH="+t.TempDir())
	out, err := cmd.CombinedOutput()

	if err != nil {
		t.Fatalf("the release builder's guard did not hold:\n%s", out)
	}
	if !strings.Contains(string(out), "packaging build-release tests: ok") {
		t.Fatalf("the shell test did not report success:\n%s", out)
	}
}

// TestTheReleaseBuilderShipsCleanBinariesAndRefusesADirtyBuild runs the
// real builder end to end and then breaks a copy of it.
//
// WHY THIS EXISTS. The shell test above proves the builder's
// output-directory whitelist by never letting it reach a real build: its
// PATH has no `go` in it. That is right for a test about a destructive
// delete, and it means nothing exercised the build itself — the flags at
// the build() call were free to drift with no test the wiser. Measured on
// 2026-12-13, a plain `go build ./cmd/cm` (no -trimpath) carries 200
// strings with the builder's absolute /Users/<user>/... paths in it, so
// those flags are load bearing and this test is their guard.
//
// THE GREEN HALF runs the builder as a release runs it and then asserts,
// on every produced binary, what a tester with `strings` would assert:
// -trimpath recorded in the build settings, no DWARF sections left, no
// /Users/ or /home/ strings, and the -X version stamp present.
//
// THE RED HALF copies the tree, drops -trimpath from the copy's build()
// line, and runs the copy. The builder must refuse to release it — and
// the copy is where the mutation lives, so the working tree is never
// broken (the same rule mutation_test.go works by).
func TestTheReleaseBuilderShipsCleanBinariesAndRefusesADirtyBuild(t *testing.T) {
	root := repoRoot(t)

	// THE GREEN HALF. The builder deletes its output directory, so the
	// output goes under a temporary directory of its own — the whitelist
	// the shell test guards compares TMPDIR against the output, resolved
	// physically, and t.TempDir() satisfies both.
	tmp := t.TempDir()
	out := filepath.Join(tmp, "release-out")
	version := "v0.0.0-hygiene"
	cmd := exec.Command("bash", "packaging/build-release.sh", version, out)
	cmd.Dir = root
	cmd.Env = append(testEnv(), "TMPDIR="+tmp)
	outBytes, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the release builder failed end to end:\n%s", outBytes)
	}
	if !strings.Contains(string(outBytes), "release hygiene gate: 6 binaries checked") {
		t.Fatalf("the builder did not report its release hygiene gate checking all six binaries:\n%s", outBytes)
	}
	entries, readErr := os.ReadDir(filepath.Join(out, "bin"))
	if readErr != nil {
		t.Fatalf("read the built binaries: %v", readErr)
	}
	if len(entries) == 0 {
		t.Fatalf("the builder produced no binaries:\n%s", outBytes)
	}
	for _, entry := range entries {
		assertCleanBinary(t, filepath.Join(out, "bin", entry.Name()), version)
	}

	// THE RED HALF. The copy lives under packaging/ so the builder's
	// `cd "$(dirname "$0")/.."` lands on a real repository root, and the
	// build needs only the Go sources — copyRepoForMutation already
	// skips what a build does not read.
	mutRoot := t.TempDir()
	copyRepoForMutation(t, root, mutRoot)
	builderPath := filepath.Join(mutRoot, "packaging", "build-release.sh")
	raw, readErr := os.ReadFile(builderPath)
	if readErr != nil {
		t.Fatalf("read the copied builder: %v", readErr)
	}
	target := "go build -trimpath -ldflags"
	if !strings.Contains(string(raw), target) {
		t.Fatalf("the mutation target is not in the builder: %s", target)
	}
	mutated := strings.Replace(string(raw), target, "go build -ldflags", 1)
	if err := os.WriteFile(builderPath, []byte(mutated), 0o755); err != nil {
		t.Fatalf("write the mutated builder: %v", err)
	}

	mutOut := filepath.Join(t.TempDir(), "release-out")
	dirty := exec.Command("bash", "packaging/build-release.sh", version, mutOut)
	dirty.Dir = mutRoot
	dirty.Env = append(testEnv(), "TMPDIR="+filepath.Dir(mutOut))
	dirtyOut, err := dirty.CombinedOutput()
	if err == nil {
		t.Fatalf("the mutated builder RELEASED a binary built without -trimpath: "+
			"the hygiene gate did not refuse it.\n--- builder output ---\n%s", dirtyOut)
	}
	if !strings.Contains(string(dirtyOut), "refusing to release") {
		t.Fatalf("the mutated builder failed, but not by the hygiene gate's refusal:\n%s", dirtyOut)
	}

	// THE EMPTY-LOOP HALF. The release-hygiene-gate ledger mutation
	// empties the gate's iteration list, and a gate that walked nothing
	// must not wave the release through unexamined: the build list above
	// the gate produces six binaries, so a count that is not six is a
	// build that was not checked. The copy below empties the loop the
	// same way the ledger entry does, and the builder must refuse on the
	// count alone.
	emptyRoot := t.TempDir()
	copyRepoForMutation(t, root, emptyRoot)
	emptyBuilder := filepath.Join(emptyRoot, "packaging", "build-release.sh")
	emptyRaw, readErr := os.ReadFile(emptyBuilder)
	if readErr != nil {
		t.Fatalf("read the copied builder: %v", readErr)
	}
	loopTarget := `for bin in "$BIN"/cmesh-*; do`
	if !strings.Contains(string(emptyRaw), loopTarget) {
		t.Fatalf("the mutation target is not in the builder: %s", loopTarget)
	}
	emptied := strings.Replace(string(emptyRaw), loopTarget, "for bin in $(true); do", 1)
	if err := os.WriteFile(emptyBuilder, []byte(emptied), 0o755); err != nil {
		t.Fatalf("write the emptied builder: %v", err)
	}
	emptyOut := filepath.Join(t.TempDir(), "release-out")
	empty := exec.Command("bash", "packaging/build-release.sh", version, emptyOut)
	empty.Dir = emptyRoot
	empty.Env = append(testEnv(), "TMPDIR="+filepath.Dir(emptyOut))
	emptyBytes, err := empty.CombinedOutput()
	if err == nil {
		t.Fatalf("the emptied gate released without checking a single binary:\n%s", emptyBytes)
	}
	if !strings.Contains(string(emptyBytes), "checked 0 binaries") {
		t.Fatalf("the emptied builder failed, but not by the count check's refusal:\n%s", emptyBytes)
	}

	// THE REPOSITORY-FENCE HALF. The whitelist accepts anything under the
	// temporary directory in use, so on a checkout that lives under one —
	// this copy does — "." names the checkout itself and the delete line
	// would take the repository. The fence must refuse that before the
	// whitelist decides. The builder runs behind the same stub-rm barrier
	// the shell test uses (a PATH holding an rm that logs instead of
	// deleting, plus the read-only commands the refusal path needs), so
	// neither half of this proof deletes anything: the broken half logs a
	// delete request, the fixed half never reaches rm.
	fenceTmp := t.TempDir()
	fenceRoot := filepath.Join(fenceTmp, "repo-copy")
	copyRepoForMutation(t, root, fenceRoot)
	stub := filepath.Join(t.TempDir(), "stub")
	if err := os.MkdirAll(stub, 0o755); err != nil {
		t.Fatalf("mkdir the stub PATH: %v", err)
	}
	deleteLog := filepath.Join(stub, "delete-requests.log")
	for _, c := range []string{"dirname", "basename", "grep"} {
		linked := false
		for _, cand := range []string{"/usr/bin/" + c, "/bin/" + c} {
			if info, statErr := os.Stat(cand); statErr == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
				if linkErr := os.Symlink(cand, filepath.Join(stub, c)); linkErr == nil {
					linked = true
					break
				}
			}
		}
		if !linked {
			t.Fatalf("no read-only %s found for the stub PATH", c)
		}
	}
	rmStub := "#!/bin/sh\n" +
		"# Not rm: it writes down what it was asked to delete, and deletes nothing.\n" +
		"printf '%s\\n' \"rm $*\" >> \"$CMESH_DELETE_LOG\"\n" +
		"exit 127\n"
	if err := os.WriteFile(filepath.Join(stub, "rm"), []byte(rmStub), 0o755); err != nil {
		t.Fatalf("write the stub rm: %v", err)
	}

	fenced := exec.Command("bash", "packaging/build-release.sh", version, ".")
	fenced.Dir = fenceRoot
	fenced.Env = []string{
		"PATH=" + stub,
		"CMESH_DELETE_LOG=" + deleteLog,
		"TMPDIR=" + fenceTmp,
	}
	fenceBytes, fenceErr := fenced.CombinedOutput()
	if fenceErr == nil {
		t.Fatalf("the builder ACCEPTED an output directory that is the repository itself: "+
			"the whitelist accepted it because the copy lives under the temporary directory in use:\n%s", fenceBytes)
	}
	if !strings.Contains(string(fenceBytes), "rm -rf would delete the repository") {
		logged, _ := os.ReadFile(deleteLog)
		t.Fatalf("the whitelist accepted \".\" for a copy that lives under the temporary directory in use: "+
			"the builder reached its delete line (stub-logged, nothing deleted) instead of refusing:\n"+
			"--- builder output ---\n%s\n--- delete requests ---\n%s", fenceBytes, logged)
	}
	var exitErr *exec.ExitError
	if !errors.As(fenceErr, &exitErr) || exitErr.ExitCode() != 2 {
		t.Fatalf("the repository fence refused with an unexpected exit: %v\n%s", fenceErr, fenceBytes)
	}
	logged, readErr := os.ReadFile(deleteLog)
	if readErr == nil && len(strings.TrimSpace(string(logged))) != 0 {
		t.Fatalf("the fence refused, but a delete request was logged first: %s", logged)
	}
	if _, statErr := os.Stat(filepath.Join(fenceRoot, "go.mod")); statErr != nil {
		t.Fatalf("the repository copy did not survive the fence run: %v", statErr)
	}
}

// assertCleanBinary asserts on one produced binary what a release tester
// asserts with `strings` and `go version -m`.
//
// Each half is measured, not assumed (go1.27, 2026-12-13):
//   - `-trimpath=true` is what `go version -m` records for a -trimpath
//     build, and records nothing for a plain one.
//   - `-w` is the DWARF half of `-s -w`: an unstripped binary carries the
//     section names debug_info / debug_abbrev, a stripped one carries
//     neither. (The `-s` half has no portable probe: on Mach-O the linker
//     keeps a minimal symbol table even when stripped, so `go tool nm`
//     still succeeds on a darwin binary built with -s -w.)
//   - the `-X` stamp puts the version string in the binary's data, where
//     a byte search finds it.
//   - a plain build embeds builder-absolute paths; a -trimpath build has
//     none (200 vs 0 on this repository).
func assertCleanBinary(t *testing.T, path, version string) {
	t.Helper()
	mOut, err := exec.Command("go", "version", "-m", path).CombinedOutput()
	if err != nil {
		t.Fatalf("go version -m %s: %v\n%s", path, err, mOut)
	}
	if !strings.Contains(string(mOut), "-trimpath=true") {
		t.Fatalf("%s: the build settings do not record -trimpath=true:\n%s", path, mOut)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	for _, dwarf := range []string{"debug_info", "debug_abbrev"} {
		if bytes.Contains(raw, []byte(dwarf)) {
			t.Fatalf("%s: carries %s; it was not built with -ldflags \"-s -w\"", path, dwarf)
		}
	}
	for _, builderPath := range []string{"/Users/", "/home/"} {
		if bytes.Contains(raw, []byte(builderPath)) {
			t.Fatalf("%s: embeds an absolute builder path (%s)", path, builderPath)
		}
	}
	if !bytes.Contains(raw, []byte(version)) {
		t.Fatalf("%s: does not carry the -X version stamp (%s)", path, version)
	}
}

// testEnv is the environment the builder runs under: the resources throttle,
// with any inherited GOFLAGS dropped so the throttle cannot be doubled.
func testEnv() []string {
	env := make([]string, 0, len(os.Environ())+1)
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "GOFLAGS=") {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "GOFLAGS=-p=2")
}
