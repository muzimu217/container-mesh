// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package main

// The guard of the mutation-evidence rule.
//
// ★ THE GUARD MUST BE ABLE TO FAIL. A rule nobody checked is a
// declaration. So the rule is checked twice: once against a row that
// SATISFIES it (which must be accepted), and once against rows that
// break it in each of its ways (which must be refused, with the reason
// named).
//
// ★ THE LEDGER OF THE REPOSITORY IS NOT USED AS THE POSITIVE CASE.
//
// The real ledger does not satisfy this rule yet — that is the POINT of
// the rule, and the report of which rows lack mutation evidence is a
// product of this tool. So the positive case is built here, from a copy
// of the real ledger whose one row is given the evidence the rule asks
// for.
//
// ★ NO FILE IS WRITTEN. The record the positive case points at is a
// record the REPOSITORY already holds — the tool must work against the
// repository as it is, and a test that writes its own fixture into
// docs/ would race with whoever is editing the document.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// mutationGuardWithRecord is a guard of the repository that has a
// mutation record about it, and the row that points at it.
//
// ★ WHY THESE TWO. The rule insists that a record names one of the
// ROW's guards, so the positive case needs a row and a record that
// agree. D3's guard has a record in the round log, and D3's row points
// at that guard.
const (
	mutationGuardWithRecord = "TestCockpitLivePathNamesNoUnknownIdentity"
	mutationRowWithRecord   = "D3"
)

// findMutationRecord returns the file and the line of a mutation record
// that names a guard.
//
// ★ THE RECORD IS FOUND, NOT WRITTEN. The tool's rule is about places
// that ALREADY hold a record, so the test uses one that is already
// there — and it finds it by the rule's own criteria, so the test
// cannot drift away from what the rule accepts.
func findMutationRecord(t *testing.T, guard string) (string, int) {
	t.Helper()
	root := repoRoot(t)
	entries, err := os.ReadDir(filepath.Join(root, "docs"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		rel := "docs/" + e.Name()
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			continue
		}
		lines := strings.Split(string(b), "\n")
		for i := range lines {
			lo := i - mutationWindow
			if lo < 0 {
				lo = 0
			}
			hi := i + mutationWindow
			if hi > len(lines)-1 {
				hi = len(lines) - 1
			}
			window := strings.Join(lines[lo:hi+1], "\n")
			if !mutationShapeX.MatchString(window) || !mutationShapeY.MatchString(window) {
				continue
			}
			if !strings.Contains(window, guard) {
				continue
			}
			return rel, i + 1
		}
	}
	t.Fatalf("the repository holds no mutation record naming %s: "+
		"the positive case of the rule has nothing to point at", guard)
	return "", 0
}

// withShapeFixture writes a line into a file of the test's own and
// returns its path and its line number.
//
// ★ WHY A FILE OF THE TEST'S OWN. The negative cases of the shape check
// need a place that has ONE half of the shape and not the other — and
// the repository holds no such place, because every place that says
// "the guard went red" also says what was broken. So the fixture is
// written, and it is removed again when the test ends.
//
// ★ WHY A .go FILE. The file has to be one the rule is willing to
// read — a record is prose, and the rule reads the prose files of the
// repository.
func withShapeFixture(t *testing.T, text string) (string, int) {
	t.Helper()
	root := repoRoot(t)
	// ★ A TRACKED FILE. The rule refuses a pointer at a file the
	// repository does not carry — the same rule every other pointer
	// obeys — so a fixture in a new file would be refused for THAT
	// reason, and the case would prove nothing about the shape.
	//
	// So the fixture is appended to a file the repository already
	// carries, and the file is put back as it was afterwards.
	//
	// ★ ★ AND THE FILE IS NOT THE ROUND LOG.
	//
	// The rule reads a window of ±3 lines around the pointed line. The
	// round log's tail is written by the round that is running — and it
	// talks about mutation records, so the window bled into prose that
	// says "变异" and the case under test (a place that says a guard
	// went red but NOT what was broken) was accepted for the wrong
	// reason. The fixture needs a file whose neighbourhood cannot
	// change under it.
	rel := "tools/acceptance/mutation_fixture.md"
	path := filepath.Join(root, rel)
	before, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			t.Fatal(err)
		}
		// The file does not exist yet: create it, and remove it after.
		if err := os.WriteFile(path, []byte(text+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Remove(path); err != nil {
				t.Fatalf("the fixture file was not removed: %v", err)
			}
			// ★ ★ THE INDEX ENTRY MUST GO TOO.
			//
			// `git add -N` leaves an intent-to-add entry behind, and the
			// file is not in HEAD — so removing only the file from the
			// disk leaves the index holding a path that does not exist.
			// That shows up as a staged deletion in `git status`, and it
			// is the kind of thing that gets committed by accident.
			rm := exec.Command("git", "-C", root, "rm", "--cached", "--force", "--", rel)
			if out, err := rm.CombinedOutput(); err != nil {
				t.Fatalf("the fixture's index entry was not removed: %v: %s", err, out)
			}
		})
		// The rule refuses a pointer at a file git does not carry, so
		// the fixture has to be tracked for the case to mean anything.
		// `git add -N` makes it visible to `git ls-files` without
		// committing it.
		add := exec.Command("git", "-C", root, "add", "-N", "--", rel)
		if out, err := add.CombinedOutput(); err != nil {
			t.Fatalf("the fixture file could not be staged for the rule to see it: %v: %s", err, out)
		}
		return rel, 1
	}
	t.Cleanup(func() {
		if err := os.WriteFile(path, before, 0o644); err != nil {
			t.Fatalf("the fixture file was not restored: %v", err)
		}
	})
	text2 := string(before)
	line := strings.Count(text2, "\n") + 1
	patched := strings.TrimRight(text2, "\n") + "\n\n" + text + "\n"
	if err := os.WriteFile(path, []byte(patched), 0o644); err != nil {
		t.Fatal(err)
	}
	return rel, line
}

// TestTheMutationRuleAcceptsARowThatPointsAtARecord: the positive case.
//
// ★ THE POINT OF THE RULE. A row that points at a place holding a
// mutation record — for one of ITS OWN guards — is accepted.
func TestTheMutationRuleAcceptsARowThatPointsAtARecord(t *testing.T) {
	path, line := findMutationRecord(t, mutationGuardWithRecord)
	pointer := mutationPrefix + path + ":" + itoa(line)

	mutated := mutateRow(t, readDoc(t), mutationRowWithRecord, func(cells []string) []string {
		cells[3] = cells[3] + "; " + pointer
		return cells
	})
	msgs := violationsOfRow(t, mutated, mutationRowWithRecord)
	for _, m := range msgs {
		if strings.Contains(m, "mutation") {
			t.Fatalf("the row that points at a mutation record was refused:\n%s",
				strings.Join(msgs, "\n"))
		}
	}
}

// TestTheMutationRuleRefusesARowWithoutARecord: the negative case.
//
// ★ THE HOLE THIS CLOSES. Before this rule, a ✔ row needed a SHA, a
// tester, a date and at least one evidence pointer — and nothing asked
// whether the guard could go red. A row naming a test that passes, and
// that would keep passing if the product were broken, was a full green.
//
// So the row is refused, and the refusal names the rule.
func TestTheMutationRuleRefusesARowWithoutARecord(t *testing.T) {
	mutated := mutateRow(t, readDoc(t), mutationRowWithRecord, func(cells []string) []string {
		// The evidence is a plain pointer: it resolves, and it says
		// nothing about a mutation.
		cells[3] = "internal/relay/cockpit_test.go:" + mutationGuardWithRecord
		return cells
	})
	msgs := gapsOfRow(t, mutated, mutationRowWithRecord)
	if len(msgs) == 0 {
		t.Fatal("a ✔ row without mutation evidence was not reported: " +
			"the check cannot tell a guard that can go red from one that cannot")
	}
	joined := strings.Join(msgs, "\n")
	if !strings.Contains(joined, "mutation evidence") {
		t.Fatalf("the row was reported, but not for that reason:\n%s", joined)
	}
	if !strings.Contains(joined, ": cell "+mutationRowWithRecord+":") {
		t.Fatalf("the report does not point at the row:\n%s", joined)
	}
}

// TestTheMutationRuleRefusesARecordThatIsNotARecord: the pointer has to
// point at a record, not at a place.
//
// ★ A POINTER THAT NAMES NOTHING IS A CLAIM WITHOUT A WITNESS, exactly
// like every other pointer. And a pointer at a line that is not a
// record is a claim about a place that does not say what was broken.
func TestTheMutationRuleRefusesARecordThatIsNotARecord(t *testing.T) {
	base := readDoc(t)

	cases := []struct {
		name   string
		mutate func(t *testing.T, text string) string
		want   string
	}{
		{
			name: "a file that does not exist",
			want: "does not hold",
			mutate: func(t *testing.T, text string) string {
				return mutateRow(t, text, mutationRowWithRecord, func(cells []string) []string {
					cells[3] = "internal/relay/cockpit_test.go:" + mutationGuardWithRecord +
						"; " + mutationPrefix + "docs/NOSUCHFILE.md:10"
					return cells
				})
			},
		},
		{
			name: "a line that does not exist",
			want: "does not hold",
			mutate: func(t *testing.T, text string) string {
				return mutateRow(t, text, mutationRowWithRecord, func(cells []string) []string {
					cells[3] = "internal/relay/cockpit_test.go:" + mutationGuardWithRecord +
						"; " + mutationPrefix + "docs/ROUND-LOG.md:999999"
					return cells
				})
			},
		},
		{
			name: "a line that is not a record",
			want: "does not hold",
			mutate: func(t *testing.T, text string) string {
				return mutateRow(t, text, mutationRowWithRecord, func(cells []string) []string {
					cells[3] = "internal/relay/cockpit_test.go:" + mutationGuardWithRecord +
						"; " + mutationPrefix + "docs/ROUND-LOG.md:1"
					return cells
				})
			},
		},
		{
			// ★ THE HALF OF THE SHAPE THAT SAYS WHAT WAS BROKEN.
			//
			// The place names the guard and says that a guard went red,
			// but it does not say WHAT was broken — so it is not a record
			// of an experiment, it is a remark about one. The rule has to
			// refuse it, and that refusal is what stops the X-half of
			// the shape check from being dead code.
			//
			// ★ WHY THE FIXTURE IS WRITTEN BY THE TEST. The repository
			// holds no place that has the red witness and the guard but
			// not the mutation — every place that says "the guard went
			// red" also says what was broken. So the negative case has to
			// be built, and it is built in a file of the test's own.
			name: "a place that says a guard went red but not what was broken",
			want: "does not say what was broken",
			mutate: func(t *testing.T, text string) string {
				path, line := withShapeFixture(t,
					"★ 这个守卫 "+mutationGuardWithRecord+" 会立刻红，★ 而这里只说了结果")
				return mutateRow(t, text, mutationRowWithRecord, func(cells []string) []string {
					cells[3] = "internal/relay/cockpit_test.go:" + mutationGuardWithRecord +
						"; " + mutationPrefix + path + ":" + itoa(line)
					return cells
				})
			},
		},
		{
			// ★ THE OTHER HALF: A PLACE THAT SAYS WHAT WAS BROKEN BUT NOT
			// THAT A GUARD WENT RED.
			//
			// The recipe is the failure mode the project has been bitten
			// by: "the mutation that makes this red is: delete this line"
			// is a PLAN, and a plan written down is not an experiment
			// that was run.
			name: "a place that says what was broken but not that a guard went red",
			want: "does not say which guard went red",
			mutate: func(t *testing.T, text string) string {
				path, line := withShapeFixture(t,
					"★ 变异验证：删掉 `Seal`/`Open` 的加密（这是要做的事，不是做过的事）")
				return mutateRow(t, text, mutationRowWithRecord, func(cells []string) []string {
					cells[3] = "internal/relay/cockpit_test.go:" + mutationGuardWithRecord +
						"; " + mutationPrefix + path + ":" + itoa(line)
					return cells
				})
			},
		},
		{
			name: "a record about another cell's guard",
			want: "names none of this row's guards",
			mutate: func(t *testing.T, text string) string {
				path, line := findMutationRecord(t, "TestChainSendToReceiverPrintsItsArrivalAndTheDigestMatches")
				return mutateRow(t, text, mutationRowWithRecord, func(cells []string) []string {
					cells[3] = "internal/relay/cockpit_test.go:" + mutationGuardWithRecord +
						"; " + mutationPrefix + path + ":" + itoa(line)
					return cells
				})
			},
		},
		{
			name: "a record inside the ledger itself",
			want: "the ledger itself",
			mutate: func(t *testing.T, text string) string {
				return mutateRow(t, text, mutationRowWithRecord, func(cells []string) []string {
					cells[3] = "internal/relay/cockpit_test.go:" + mutationGuardWithRecord +
						"; " + mutationPrefix + docRelPath + ":1"
					return cells
				})
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mutated := tc.mutate(t, base)
			msgs := violationsOfRow(t, mutated, mutationRowWithRecord)
			if len(msgs) == 0 {
				t.Fatal("the broken mutation pointer was accepted")
			}
			joined := strings.Join(msgs, "\n")
			if !strings.Contains(joined, tc.want) {
				t.Fatalf("the row was refused, but not for that reason (%q):\n%s", tc.want, joined)
			}
		})
	}
}

// TestTheManualReTestDeclarationNeedsAWho: the manual route.
//
// ★ THE ROUTE. A cell whose criterion cannot be settled by a mutation
// experiment — a real browser, a reboot, a real public network — can say
// so, and name the person who re-tested it by hand. The declaration is
// not a way to skip the rule: it is a different claim, and it has to be
// signed.
func TestTheManualReTestDeclarationNeedsAWho(t *testing.T) {
	base := readDoc(t)

	withMarker := func(t *testing.T, text string, tester string) string {
		return mutateRow(t, text, mutationRowWithRecord, func(cells []string) []string {
			cells[3] = "internal/relay/cockpit_test.go:" + mutationGuardWithRecord + "; " + manualRetestMarker
			cells[4] = tester
			return cells
		})
	}

	// ★ THE POSITIVE CASE: the marker and a name.
	signed := withMarker(t, base, "网主")
	msgs := violationsOfRow(t, signed, mutationRowWithRecord)
	for _, m := range msgs {
		if strings.Contains(m, "mutation evidence") {
			t.Fatalf("a row that declares a manual re-test and names the re-tester was refused:\n%s",
				strings.Join(msgs, "\n"))
		}
	}

	// ★ THE NEGATIVE CASES: no name, an unsigned name, and CI.
	//
	// ★ A MISSING WHO IS A VIOLATION, NOT A GAP. The row says "verified
	// by hand" and names nobody — that is a claim that does not hold, so
	// it is a hard failure, and `check` refuses the ledger over it.
	for _, tester := range []string{"", testerUnsigned, testerCI} {
		t.Run("tester="+tester, func(t *testing.T) {
			unsigned := withMarker(t, base, tester)
			msgs := violationsOfRow(t, unsigned, mutationRowWithRecord)
			if len(msgs) == 0 {
				t.Fatalf("a manual re-test signed by %q was accepted", tester)
			}
			joined := strings.Join(msgs, "\n")
			if !strings.Contains(joined, "does not name who did it") {
				t.Fatalf("the row was refused, but not for that reason:\n%s", joined)
			}
		})
	}

	// ★ THE MARKER MUST BE A SEGMENT OF ITS OWN. A remark that mentions
	// it in the middle of a sentence is a remark, not a declaration.
	mentioned := mutateRow(t, base, mutationRowWithRecord, func(cells []string) []string {
		cells[3] = "internal/relay/cockpit_test.go:" + mutationGuardWithRecord +
			"（这一格等下" + manualRetestMarker + "再说）"
		cells[4] = "网主"
		return cells
	})
	msgs = gapsOfRow(t, mentioned, mutationRowWithRecord)
	if len(msgs) == 0 {
		t.Fatal("a remark that mentions the marker was accepted as a declaration: " +
			"the marker has to be a segment of its own")
	}
}

// TestTheMutationRuleDoesNotApplyToTheOtherMarks: only a ✔ row needs
// mutation evidence.
//
// ★ A ROW THAT IS NOT A PASS HAS NO CLAIM TO SUPPORT. A ◐ row says what
// is missing; it does not say the cell was verified. So the rule must
// not touch it.
func TestTheMutationRuleDoesNotApplyToTheOtherMarks(t *testing.T) {
	base := readDoc(t)
	for _, mark := range []string{markPart, markFail, markNone} {
		t.Run(mark, func(t *testing.T) {
			mutated := mutateRow(t, base, mutationRowWithRecord, func(cells []string) []string {
				cells[1] = mark + " " + stateSep + " 缺一条变异证据"
				cells[2] = ""
				cells[3] = "internal/relay/cockpit_test.go:" + mutationGuardWithRecord
				cells[4] = ""
				cells[5] = ""
				return cells
			})
			msgs := violationsOfRow(t, mutated, mutationRowWithRecord)
			for _, m := range msgs {
				if strings.Contains(m, "mutation evidence") {
					t.Fatalf("a %s row was asked for mutation evidence:\n%s", mark,
						strings.Join(msgs, "\n"))
				}
			}
		})
	}
}

// gapsOfRow returns the messages about ONE row that lacks mutation
// evidence.
//
// ★ THE OTHER HALF OF THE RULE. A row with no mutation record and no
// declared manual re-test is a GAP — reported by `check`, refused only
// by `check --strict-mutation`. It is not a broken claim.
func gapsOfRow(t *testing.T, text, id string) []string {
	t.Helper()
	all := gapsOf(t, text)
	var out []string
	for _, m := range all {
		if strings.Contains(m, ": cell "+id+":") {
			out = append(out, m)
		}
	}
	return out
}

// violationsOfRow runs the validation over a document and returns the
// messages about ONE row.
//
// ★ WHY ONE ROW. The real ledger does not satisfy this rule yet, so
// validating the whole document would drown the case under the other
// rows' refusals. The rule is checked per row, and the row's own
// messages are what the case is about.
func violationsOfRow(t *testing.T, text, id string) []string {
	t.Helper()
	all := violationsOf(t, text)
	var out []string
	for _, m := range all {
		if strings.Contains(m, ": cell "+id+":") {
			out = append(out, m)
		}
	}
	return out
}
