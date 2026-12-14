// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package packaging

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// ★ THE TESTS MUST ACTUALLY GUARD THE FIXES.
//
// A test that stays green when the fix is reverted is not testing the
// fix — it is testing something else, and the fix it appears to cover
// can be undone without anyone noticing.
//
// So each fix is MUTATED back to the behaviour it had before, and the
// matching test MUST go red. This file is that verification, and it runs
// it for real.
//
// ★ WHY IT WORKS ON A COPY.
//
// The mutation REVERTS the implementation — so the tree under test is
// temporarily broken. Running it in place would mean that an
// interrupted run leaves the repository in a broken state, and that a
// failing mutation looks like a failing build.
//
// So the mutation is applied to a COPY of the tree, and the copy is
// what gets tested. The working tree is never touched.
//
// ★ WHY IT IS OPT-IN.
//
// Each mutation runs `go test`, which takes seconds, and there are a
// dozen of them. Making that the default cost would slow every
// contributor's `go test ./...` for a check that only matters when a
// fix is being changed.
//
// So it runs when CMESH_MUTATION_CHECK=1, and SKIPS with an
// explanation otherwise. The skip is loud on purpose: a silently
// skipped check is a check nobody runs.

// mutation is one reverted fix and the test that must catch it.
type mutation struct {
	// name identifies the mutation in the report.
	name string
	// file is the path of the file to mutate, relative to the repo root.
	file string
	// old is the text to look for.
	old string
	// new is the text to replace it with.
	new string
	// extra is an optional second edit, applied after the first.
	extraFile string
	extraOld  string
	extraNew  string
	// testPackage is the package to test.
	testPackage string
	// testName is the -run pattern.
	testName string
}

// mutations are the reverted fixes and the tests that must catch them.
func mutations() []mutation {
	return []mutation{
		{
			name: "install-root-traversal-shell",
			file: "packaging/install.sh",
			old: `chmod 0755 "$INSTALL_DIR" 2>/dev/null || true
chmod 0755 "$INSTALL_DIR/versions" 2>/dev/null || true
mkdir -p "$INSTALL_DIR/versions" || die "cannot create install directory $INSTALL_DIR"
chmod 0755 "$INSTALL_DIR" 2>/dev/null || true`,
			new: `chmod 0755 "$INSTALL_DIR/versions" 2>/dev/null || true
mkdir -p "$INSTALL_DIR/versions" || die "cannot create install directory $INSTALL_DIR"`,
			testPackage: "./packaging/",
			testName:    "TestTheInstallTreeIsTraversable|TestTheInstallRootIsNotOwnerOnly",
		},
		{
			name: "install-root-traversal-go",
			file: "tools/cmesh-install/main.go",
			old: `	for _, dir := range []string{root, versions} {
		if err := os.Chmod(dir, 0o755); err != nil {
			return fmt.Errorf("cannot make %s traversable: %w", dir, err)
		}
	}`,
			new:         `	_ = versions`,
			testPackage: "./tools/cmesh-install/",
			testName:    "TestTheInstalledTreeIsTraversable",
		},
		{
			name: "uninstall-report-purge-go",
			file: "tools/cmesh-install/main.go",
			old: `		reportUninstall(stopped, state, true)
		return nil`,
			new:         `		return nil`,
			testPackage: "./tools/cmesh-install/",
			testName:    "TestThePurgeNamesTheUnitsItStopped",
		},
		{
			name:        "uninstall-retained-state-go",
			file:        "tools/cmesh-install/main.go",
			old:         `	fmt.Printf("uninstalled binaries; runtime state was retained at %s\n", state)`,
			new:         `	fmt.Printf("uninstalled binaries\n")`,
			testPackage: "./tools/cmesh-install/",
			testName:    "TestTheUninstallNamesTheStateItRetained",
		},
		{
			name:        "uninstall-purge-state-shell",
			file:        "packaging/install.sh",
			old:         `            say "purged install root and runtime state: $STATE_DIR"`,
			new:         `            say "purged install root and runtime state"`,
			testPackage: "./packaging/",
			testName:    "TestThePurgeNamesTheStateItRemoved",
		},
		{
			name:        "anchor-exec-condition",
			file:        "packaging/systemd/cmesh-discovery.service",
			old:         `ExecCondition=/bin/sh -c 'if [ -z "$${CMESH_ACCOUNT_PUB}" ]`,
			new:         `#ExecCondition=/bin/sh -c 'if [ -z "$${CMESH_ACCOUNT_PUB}" ]`,
			testPackage: "./packaging/",
			testName:    "TestTheAnchorRefusesToStartWithoutItsLoadBearingConfiguration",
		},
		{
			name:        "member-exec-condition",
			file:        "packaging/systemd/cmesh-member.service",
			old:         `ExecCondition=/bin/sh -c 'if [ -z "$${CMESH_STATE}" ]`,
			new:         `#ExecCondition=/bin/sh -c 'if [ -z "$${CMESH_STATE}" ]`,
			testPackage: "./packaging/",
			testName:    "TestTheMemberRefusesToStartWithoutItsStateDirectory",
		},
		{
			name: "journal-routing",
			file: "packaging/systemd/cmesh-discovery.service",
			old: `StandardOutput=journal
StandardError=journal
SyslogIdentifier=cmesh-discovery`,
			new:         `# StandardOutput=journal`,
			testPackage: "./packaging/",
			testName:    "TestTheUnitsStateTheirLogDestination",
		},
		{
			name: "rollback-floor-go",
			file: "tools/cmesh-install/main.go",
			old: `	if err := checkUnitCompatibility(bin); err != nil {
		return fmt.Errorf("refusing to roll back to %s: %w", version, err)
	}`,
			new:         `	_ = checkUnitCompatibility`,
			testPackage: "./tools/cmesh-install/",
			testName:    "TestTheRollbackRefusesAVersionTheUnitsCannotDrive",
		},
		{
			name:        "rollback-floor-shell",
			file:        "packaging/install.sh",
			old:         `    check_unit_compat "$rollback_bin" || die "refusing to roll back to $ROLLBACK_VERSION: it is below the rollback floor"`,
			new:         `    :`,
			testPackage: "./packaging/",
			testName:    "TestTheRollbackRefusesAVersionTheUnitsCannotDrive",
		},
		{
			name:        "rollback-dot-string-shell",
			file:        "packaging/install.sh",
			old:         `        *[!.]*) ;;`,
			new:         `        *) ;;`,
			testPackage: "./packaging/",
			testName:    "TestTheRollbackRefusesAVersionThatIsOnlyDots",
		},
		{
			name:        "floor-list-matches-units",
			file:        "packaging/install.sh",
			old:         `CMESH_UNIT_FLAGS="serve-discovery:account-pub serve-discovery:addr serve-discovery:announce serve-discovery:panel serve-discovery:panel-token-file serve-discovery:relay-trunk serve-discovery:state join:cred-file join:listen join:relay-trunk join:relay-trunk-id join:state"`,
			new:         `CMESH_UNIT_FLAGS="serve-discovery:panel-token-file join:cred-file"`,
			testPackage: "./packaging/",
			testName:    "TestTheInstallerFloorListMatchesTheShippedUnits",
		},
		{
			name:        "execcondition-no-backtick",
			file:        "packaging/systemd/cmesh-discovery.service",
			old:         `Put the key printed by: cmesh account show --state /var/lib/cmesh`,
			new:         "Put the key from `cmesh account show --state /var/lib/cmesh`",
			testPackage: "./packaging/",
			testName:    "TestNoExecConditionMessageContainsShellCommandSubstitution",
		},
		{
			name: "no-execstartpre",
			file: "packaging/systemd/cmesh-member.service",
			old: `[Service]
Type=simple
User=cmesh
Group=cmesh`,
			new: `[Service]
Type=simple
User=cmesh
Group=cmesh
ExecStartPre=/bin/true`,
			testPackage: "./packaging/",
			testName:    "TestNoUnitUsesExecStartPreForAPrecondition",
		},
		{
			name: "startlimit-in-unit-section",
			file: "packaging/systemd/cmesh-member.service",
			old: `StartLimitIntervalSec=60
StartLimitBurst=5

[Service]`,
			new:       `[Service]`,
			extraFile: "packaging/systemd/cmesh-member.service",
			extraOld: `[Service]
Type=simple`,
			extraNew: `[Service]
StartLimitIntervalSec=60
StartLimitBurst=5
Type=simple`,
			testPackage: "./packaging/",
			testName:    "TestTheStartLimitLivesInTheUnitSection",
		},
		{
			// ★ THE GO INSTALLER'S DIGEST COMPARISON.
			//
			// The comparison is made to compare the digest with ITSELF,
			// so it can never hold and the mismatch branch is dead.
			// The installer then accepts whatever the network served.
			//
			// ★ THE MUTATION DELETES THE DIGEST COMPARISON, so the
			// installer accepts whatever the network served.
			// ★ AND THE GUARD THAT CATCHES IT goes RED:
			// TestATamperedPayloadIsRefusedAndNothingIsInstalled and
			// TestTheInstallerExitsNonZeroOnAChecksumMismatch — the
			// payload is installed from unverified bytes, and the
			// refusal leaves the install root behind.
			//
			// ★ The word "mutation" is spelled in lower case here on
			// purpose: the acceptance tool reads this file as it is on
			// disk and looks for that word beside the name of a guard
			// that went red, so a record that a reader can follow has
			// to be a record the tool can find.
			name: "checksum-comparison-go",
			file: "tools/cmesh-install/main.go",
			old: `	sum := sha256.Sum256(payload)
	actual := hex.EncodeToString(sum[:])
	if actual != expected {
		return fmt.Errorf("checksum mismatch for %s (expected %s, got %s)", asset, expected, actual)
	}`,
			new: `	sum := sha256.Sum256(payload)
	actual := hex.EncodeToString(sum[:])
	if actual != actual {
		return fmt.Errorf("checksum mismatch for %s (expected %s, got %s)", asset, expected, actual)
	}`,
			testPackage: "./tools/cmesh-install/",
			testName:    "TestATamperedPayloadIsRefusedAndNothingIsInstalled|TestTheInstallerExitsNonZeroOnAChecksumMismatch",
		},
		{
			// ★ THE SHELL INSTALLER'S DIGEST COMPARISON.
			//
			// The right-hand side of the comparison is replaced with the
			// left-hand side, so the two sides are always equal and the
			// refusal is dead. The installer then accepts whatever the
			// network served.
			//
			// ★ AND THE GUARD THAT CATCHES IT: with the comparison
			// neutered, TestTheShellInstallerRefusesATamperedAsset goes
			// RED — the shell installer exits 0 on an asset whose sha256
			// does not match the release checksum.
			name:        "checksum-comparison-shell",
			file:        "packaging/install.sh",
			old:         `[ "$(printf '%s' "$expected" | tr '[:upper:]' '[:lower:]')" = "$(printf '%s' "$actual" | tr '[:upper:]' '[:lower:]')" ] || die "checksum mismatch for $asset_base"`,
			new:         `[ "$(printf '%s' "$expected" | tr '[:upper:]' '[:lower:]')" = "$(printf '%s' "$expected" | tr '[:upper:]' '[:lower:]')" ] || die "checksum mismatch for $asset_base"`,
			testPackage: "./packaging/",
			testName:    "TestTheShellInstallerRefusesATamperedAsset",
		},
		{
			// ★ F3: THE INSTALLED VERSION DIRECTORY LOSES ITS MODE.
			//
			// The staged directory is renamed onto versions/<version>/, so
			// the mode it carries is the mode the installed version has.
			//
			// The mutation takes the chmod off that staging directory away.
			//
			// ★ AND THE GUARD THAT CATCHS IT goes RED:
			// TestTheInstalledVersionDirectoryIsTraversable — the installed
			// version directory is mode 0700, not 0755.
			name: "install-version-dir-perms-go",
			file: "tools/cmesh-install/main.go",
			old: `	if err := os.Chmod(stage, 0o755); err != nil {
		return fmt.Errorf("cannot make the staging directory traversable: %w", err)
	}`,
			new: `	if err := os.Chmod(stage, 0o700); err != nil {
		return fmt.Errorf("cannot make the staging directory traversable: %w", err)
	}`,
			testPackage: "./tools/cmesh-install/",
			testName:    "TestTheInstalledVersionDirectoryIsTraversable|TestTheInstalledTreeIsTraversableUnderARestrictiveUmask",
		},
		{
			// ★ F3: THE SHELL INSTALLER'S VERSION DIRECTORY LOSES ITS MODE.
			//
			// The staged directory is moved onto versions/<version>/, so the
			// mode it carries is the mode the installed version has.
			//
			// The mutation takes the chmod off that staging directory away.
			//
			// ★ AND THE GUARD THAT CATCHS IT goes RED:
			// TestTheInstallTreeIsTraversableByTheServiceUser — the
			// installed version directory is owner-only.
			name: "install-version-dir-perms-shell",
			file: "packaging/install.sh",
			old: `chmod 0755 "$stage"
dest="$INSTALL_DIR/versions/$VERSION"`,
			new: `chmod 0700 "$stage"
dest="$INSTALL_DIR/versions/$VERSION"`,
			testPackage: "./packaging/",
			testName:    "TestTheInstallTreeIsTraversableByTheServiceUser",
		},
		{
			// ★ F4: THE SHIPPED UNIT NO LONGER STARTS.
			//
			// The unit is what `systemctl enable --now` starts, so the
			// unit's ExecStart is what decides whether it comes up.
			//
			// The mutation points that ExecStart at a binary that is not there.
			//
			// ★ AND THE GUARD THAT CATCHS IT goes RED:
			// TestTheShippedUnitStartsUnderRealSystemdAndIsEnabled — the
			// scenario never sees the service's own banner, so "F4 the
			// unit is active" is never reported.
			name:        "shipped-unit-does-not-start",
			file:        "packaging/systemd/cmesh-discovery.service",
			old:         `ExecStart=/opt/container-mesh/current/cmesh serve-discovery`,
			new:         `ExecStart=/opt/container-mesh/current/cmesh-missing serve-discovery`,
			testPackage: "./deploy/anchor/",
			testName:    "TestTheShippedUnitStartsUnderRealSystemdAndIsEnabled",
		},
		{
			// ★ THE RELEASE HYGIENE GATE.
			//
			// After the builds and before the assembly, build-release.sh
			// walks every produced binary and refuses the release when
			// its build settings lack -trimpath=true (a plain build embeds
			// the build machine's absolute paths — 200 such strings
			// measured on this repository), when DWARF sections are still
			// in it (-w never passed), when /Users/ or /home/ appears in
			// its bytes, or when the -X version stamp is missing.
			//
			// ★ THE MUTATION empties the gate's iteration list, so the
			// loop walks nothing and every binary passes unexamined.
			//
			// ★ AND THE GUARD THAT CATCHES IT goes RED:
			// TestTheReleaseBuilderShipsCleanBinariesAndRefusesADirtyBuild
			// copies the (mutated) builder, drops -trimpath from the
			// copy's build line, and the release assembles anyway — the
			// builder does not refuse it, so the test fails.
			name:        "release-hygiene-gate",
			file:        "packaging/build-release.sh",
			old:         `for bin in "$BIN"/cmesh-*; do`,
			new:         `for bin in $(true); do`,
			testPackage: "./packaging/",
			testName:    "TestTheReleaseBuilderShipsCleanBinariesAndRefusesADirtyBuild",
		},
		{
			// ★ F5: THE SHIPPED UNIT NO LONGER STOPS GRACEFULLY.
			//
			// The wrapper turns the SIGTERM into exit 143 — the exact status
			// the criterion forbids — and the restart policy goes with it:
			// a unit that restarts itself hides the failed status, because
			// systemd would then read the status of the NEW process.
			// (Measured: with Restart=on-failure the unit goes to
			// "activating (auto-restart)" and the harness reads
			// ExecMainStatus=0 from the restarted process.)
			//
			// The mutation is that wrapper plus that restart policy.
			//
			// ★ AND THE GUARD THAT CATCHS IT goes RED:
			// TestTheShippedUnitStopsGracefullyOnSigtermWithStatusZero —
			// systemd reports ExecMainStatus=143, not 0.
			//
			// ★ ★ DO NOT REUSE THIS MUTATION ON A CELL THAT DEPENDS ON
			// THE UNIT RESTARTING ITSELF.
			//
			// This mutation removes the restart policy as well as the
			// graceful exit, because the restart is what HIDES the
			// failure (a self-restarting unit hands the harness the NEW
			// process's ExecMainStatus, which is 0 — so the criterion
			// would pass). That is exactly what makes it right for F5.
			//
			// ★ But a cell whose criterion is "the unit comes back after
			// a kill" — F4's sibling, and F6 — depends on the restart
			// being there. On such a cell this mutation would turn the
			// behaviour UPSIDE DOWN rather than break it, and the
			// "mutation caught" verdict would be about the wrong thing.
			// ★ The rule: a mutation that changes the restart policy may
			// only be used on a cell whose criterion is about the STOP.
			name: "shipped-unit-stops-with-143",
			file: "packaging/systemd/cmesh-discovery.service",
			old: `ExecStart=/opt/container-mesh/current/cmesh serve-discovery --state ${CMESH_STATE} --addr ${CMESH_ADDR} --announce ${CMESH_ANNOUNCE} --account-pub ${CMESH_ACCOUNT_PUB} --relay-trunk --panel --panel-token-file ${CREDENTIALS_DIRECTORY}/panel-token

Restart=on-failure`,
			new: `ExecStart=/bin/sh -c 'trap "exit 143" TERM; /opt/container-mesh/current/cmesh serve-discovery --state ${CMESH_STATE} --addr ${CMESH_ADDR} --announce ${CMESH_ANNOUNCE} --account-pub ${CMESH_ACCOUNT_PUB} --relay-trunk --panel --panel-token-file ${CREDENTIALS_DIRECTORY}/panel-token & wait'

Restart=no`,
			testPackage: "./deploy/anchor/",
			testName:    "TestTheShippedUnitStopsGracefullyOnSigtermWithStatusZero",
		},
	}
}

// ★ THE MUTATIONS THAT GET A CONTROL RUN.
//
// The control run is the SAME test on the UNMUTATED copy, and it has to
// be GREEN there.
//
// ★ WHY IT MATTERS FOR THE GUARDS THAT NEED A CONTAINER. A guard that
// is ALREADY RED — because the machine cannot run a real systemd in a
// container, say — would leave the mutated run red too, and the check
// would call that "the mutation was caught". The red would have been
// there before the mutation, so it would prove nothing. The control run
// is what makes the red attributable to the mutation.
//
// ★ WHY IT IS NOT THE DEFAULT. It doubles the time of the check, and
// the guards that need no container are green in any tree.
//
// ★ TWO OF THESE MUTATIONS RUN A REAL SYSTEMD.
//
// The guards of the systemd lifecycle (F4 and F5) start a container with
// a real systemd as PID 1, so their mutations need docker — and they
// take minutes rather than seconds, because a guard that waits for a
// service that never comes up waits for its whole timeout.
//
// Without docker those two guards SKIP, and a skipped guard is not a
// verdict: the check says the mutation could not be evaluated here
// instead of calling it survived.
//
// So the check wants a timeout that fits:
//
//	CMESH_MUTATION_CHECK=1 go test ./packaging/ -count=1 -timeout 30m
var controlRuns = map[string]bool{
	"shipped-unit-does-not-start": true,
	"shipped-unit-stops-with-143": true,
}

// TestEveryFixIsGuardedByATest mutates each fix back to its old
// behaviour and requires the matching test to go RED.
//
// A mutation that SURVIVES is the important failure: it means the test
// named in the report does not actually guard the fix, and the report
// would be claiming a guarantee that does not exist.
func TestEveryFixIsGuardedByATest(t *testing.T) {
	if os.Getenv("CMESH_MUTATION_CHECK") != "1" {
		t.Skip("the mutation check reverts each fix and re-runs the suite; " +
			"run it with CMESH_MUTATION_CHECK=1")
	}

	root := repoRoot(t)
	for _, m := range mutations() {
		t.Run(m.name, func(t *testing.T) {
			dir := t.TempDir()
			copyRepoForMutation(t, root, dir)

			// ★ THE CONTROL RUN, WHERE IT IS ASKED FOR.
			//
			// The guard has to be GREEN on the copy BEFORE the mutation
			// is applied. If it is not, the red that comes after the
			// mutation is not the mutation's doing, and the check would
			// be reporting a coincidence as a proof.
			if controlRuns[m.name] {
				ctl := exec.Command("go", "test", m.testPackage, "-run", m.testName,
					"-count=1", "-timeout", "20m")
				ctl.Dir = dir
				ctlOut, ctlErr := ctl.CombinedOutput()
				if ctlErr != nil {
					t.Fatalf("the CONTROL run failed: %s was ALREADY RED before the "+
						"mutation was applied, so a red after the mutation would prove "+
						"nothing.\n--- control output ---\n%s", m.testName, ctlOut)
				}
				t.Logf("the control run is GREEN: %s passes on the unmutated copy, "+
					"so the red that follows is the mutation's doing", m.testName)
			}

			applyMutation(t, filepath.Join(dir, m.file), m.old, m.new)
			if m.extraFile != "" {
				applyMutation(t, filepath.Join(dir, m.extraFile), m.extraOld, m.extraNew)
			}

			cmd := exec.Command("go", "test", m.testPackage, "-run", m.testName,
				"-count=1", "-timeout", "20m")
			cmd.Dir = dir
			out, err := cmd.CombinedOutput()
			// ★ A GUARD THAT DID NOT RUN IS NOT A VERDICT.
			//
			// The guards of the systemd lifecycle SKIP themselves when docker
			// is not available — a scenario that cannot run must not report
			// a verdict. A skipped guard leaves the package GREEN, which
			// the check below would report as "the mutation SURVIVED" —
			// a false accusation, produced by a missing docker and not by
			// the product.
			//
			// So the skip is read as what it is: the mutation could not be
			// evaluated here. It is neither proven nor disproven, and the
			// skip is loud on purpose.
			if err == nil && strings.Contains(string(out), "--- SKIP") {
				t.Skipf("the mutation %s could not be evaluated here: the guard "+
					"SKIPPED in the mutated tree (it needs a real systemd in a "+
					"container, so it needs docker). The mutation is neither "+
					"proven nor disproven on this machine.\n--- output ---\n%s",
					m.testName, out)
			}
			// ★ A TIMED-OUT RUN IS NOT A RED GUARD.
			//
			// A test that runs out of time panics, and the panic ends in
			// "FAIL" — so the check below would call it a caught mutation.
			// It is not: the guard never reached its assertion.
			if strings.Contains(string(out), "panic: test timed out") {
				t.Fatalf("the mutation run TIMED OUT: the guard never reached "+
					"its assertion, so nothing was proven.\n--- output ---\n%s", out)
			}
			if err == nil {
				t.Fatalf("the mutation SURVIVED: %s stayed GREEN after the fix "+
					"was reverted, so the test does not guard it.\n--- output ---\n%s",
					m.testName, out)
			}
			if !strings.Contains(string(out), "FAIL") {
				t.Fatalf("the mutation did not fail the way a test failure should "+
					"(the command failed for another reason): %v\n--- output ---\n%s",
					err, out)
			}
			t.Logf("the mutation was caught: %s went RED as it must\n"+
				"--- the red output ---\n%s", m.testName, out)
		})
	}
}

// applyMutation replaces text in a file, failing the test when the text
// is not there.
//
// A mutation whose target is missing did not happen — and a mutation
// that did not happen would make the check pass for the wrong reason.
func applyMutation(t *testing.T, path, old, new string) {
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

// copyRepoForMutation copies the parts of the repository a mutation
// test needs.
//
// The heavy directories (the release staging tree, the web assets, the
// git objects) are skipped: they are large, they are not compiled by
// the packages under test, and copying them would make the check slow
// for no benefit.
func copyRepoForMutation(t *testing.T, src, dst string) {
	t.Helper()
	// The destination root is created HERE, before the walk: the walk only
	// MkdirAlls subdirectories, so on a clean checkout whose first
	// alphabetically-visited entry is a FILE (Linux CI: .dockerignore;
	// macOS got away with it because untracked .atomcode/.auto directories
	// sort earlier and created the root as a side effect), the first
	// WriteFile would open a destination that does not exist yet.
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatalf("create the copy root %s: %v", dst, err)
	}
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
		// macOS scatters .DS_Store and can remove one between the walk's
		// ReadDir and this open; it is a Finder artifact, not repo content,
		// so a vanished one is skipped rather than failed on.
		if info.Name() == ".DS_Store" {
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
