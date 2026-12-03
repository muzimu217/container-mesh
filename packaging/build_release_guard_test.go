// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package packaging_test

import (
	"os/exec"
	"strings"
	"testing"
)

// TestTheReleaseBuilderRefusesTheOutputDirectoriesItMustNotDelete
// runs packaging/build_release_test.sh.
//
// ★ WHY IT IS A SHELL TEST AND NOT A GO ONE. ★
//
// ★ The rule being guarded lives in a shell script, and the script's
// ★ own shape (a positional argument that becomes an `rm -rf` target)
// ★ is a shell-shaped problem. So the test is written in shell, in the
// ★ repo's existing convention (packaging/install_test.sh), and this
// ★ Go test is the thing that makes CI run it.
//
// ★ ⇒ The assertions are NOT here: they are in the shell file, where
// ★ ⇒ the refusal messages can be read as an operator reads them.
//
// ★ ⇒ The Go side has one job: RUN IT, and fail if it does not pass.
// ★ ⇒ And a missing file must fail here too — otherwise a deleted
// ★ ⇒ shell test would silently stop guarding anything.
func TestTheReleaseBuilderRefusesTheOutputDirectoriesItMustNotDelete(t *testing.T) {
	cmd := exec.Command("bash", "packaging/build_release_test.sh")
	cmd.Dir = repoRoot(t)
	out, err := cmd.CombinedOutput()

	if err != nil {
		t.Fatalf("the release builder's guard did not hold:\n%s", out)
	}
	if !strings.Contains(string(out), "packaging build-release tests: ok") {
		t.Fatalf("the shell test did not report success:\n%s", out)
	}
}
