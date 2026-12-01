// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// ★ ★ THE TWO DEFECTS THIS FILE GUARDS.
//
// ★ ★ Both were found by the rule itself failing to see records that were
// ★ ★ there — and both were invisible for the same reason: a rule that
// ★ ★ cannot see a record looks exactly like a record that does not exist.
//
// ★ ★ 1. THE SHAPE WAS CASE-SENSITIVE. The guard's own doc comment says
// ★ ★    "★ THE MUTATION THAT MAKES THIS RED." — the word is a HEADING, so
// ★ ★    it is upper case. The regex matched "mutation" and not "MUTATION",
// ★ ★    and seven real records were invisible to the index.
//
// ★ ★ 2. THE WINDOW WAS TOO NARROW FOR A DOC COMMENT. The other kind of
// ★ ★    record is the guard's own doc comment: a paragraph above the
// ★ ★    `func` line that says which print to delete and that this test
// ★ ★    goes red. The ±3-line window never saw it, because a paragraph is
// ★ ★    longer than three lines.
//
// ★ ★ A RULE THAT IS SILENTLY BLIND IS WORSE THAN NO RULE: it reports a
// ★ ★ gap that is not there, and the reader concludes that the evidence
// ★ ★ was never written.

// TestTheShapeRecognisesTheUpperCaseSpelling pins the first defect.
//
// ★ THE CASE. "THE MUTATION THAT MAKES THIS RED" is a heading, and a
// heading is written in capitals. The rule has to read it.
func TestTheShapeRecognisesTheUpperCaseSpelling(t *testing.T) {
	cases := []struct {
		text string
		want bool
	}{
		{"// ★ THE MUTATION THAT MAKES THIS RED.", true},
		{"// ★ THE MUTATION THAT MAKES THIS RED", true},
		{"// The Mutation That Makes This Red", true},
		{"// ★ 变异验证：删掉那行打印 ⇒ 守卫红", true},
		{"// the mutation that makes this red", true},
		// ★ A LINE THAT SAYS NEITHER HALF MUST STILL SAY NEITHER.
		{"// The guard stays green because the code was never changed.", false},
	}
	for _, c := range cases {
		got := mutationShapeX.MatchString(c.text) && mutationShapeY.MatchString(c.text)
		if got != c.want {
			t.Errorf("the shape of %q: got %v, want %v", c.text, got, c.want)
		}
	}
}

// TestTheShapeIsCaseInsensitiveAboutItsOwnKeywords is the narrower
// statement of the same defect: the two halves must not depend on the
// spelling of the heading.
//
// ★ WHY IT IS A SEPARATE TEST. The first one checks a sentence. This one
// checks the two halves separately, so a failure says WHICH half lost the
// case — and the two halves are matched by two different regexes.
func TestTheShapeIsCaseInsensitiveAboutItsOwnKeywords(t *testing.T) {
	// ★ THE X HALF: "what was broken".
	for _, text := range []string{
		"★ THE MUTATION THAT MAKES THIS RED",
		"★ the mutation that makes this red",
		"★ The Mutation That Makes This Red",
	} {
		if !mutationShapeX.MatchString(text) {
			t.Errorf("the shape did not recognise %q as saying what was broken", text)
		}
	}
	// ★ THE Y HALF: "which guard went red".
	for _, text := range []string{
		"★ THE MUTATION THAT MAKES THIS RED",
		"★ the mutation that makes this red",
		"★ The Mutation That Makes This Red",
	} {
		if !mutationShapeY.MatchString(text) {
			t.Errorf("the shape did not recognise %q as saying a guard went red", text)
		}
	}
}

// TestAGuardsOwnDocCommentIsARecord pins the second defect.
//
// ★ THE POINT. The repository's other kind of mutation record is the
// guard's OWN doc comment:
//
//	// ★ THE MUTATION THAT MAKES THIS RED.
//
//	// Delete the `fmt.Printf("pubkey.hex %x\n", ...)` line in
//	// internal/cli/mesh.go. The old guard stays green, and this test goes red.
//	func TestAccountShowPrintsBothPublicKeyForms(t *testing.T) {
//
// ★ The shape words are SIX TO TWELVE lines above the declaration, so the
// ±3 window never saw them. The comment is the record, and it is bounded
// by the declaration — so a widened window cannot reach into the next
// guard's comment.
func TestAGuardsOwnDocCommentIsARecord(t *testing.T) {
	root := repoRoot(t)

	// ★ A FIXTURE GUARD WITH A DOC COMMENT. The comment is deliberately
	// longer than the ±3 window, because that is the shape that was
	// invisible.
	const guardName = "TestTheDocCommentFixtureGuard"
	rel := "tools/acceptance/doccomment_fixture_test.go"
	path := filepath.Join(root, rel)
	// ★ ★ A LINGERING FIXTURE MUST NOT SILENCE THIS GUARD. ★ ★
	//
	// ★ This test used to skip when the fixture file was already there.
	// ★ A run that was killed — the machine restarted, an agent was
	// ★ reaped — left the fixture behind, and from then on the guard
	// ★ skipped on EVERY run.
	//
	// ★ ★ AND A SKIP IS GREEN IN GO. ★ ★ So a guard that stopped
	// ★ running entirely painted the whole gate green without saying
	// ★ so, and this is the very guard that proves a doc comment
	// ★ longer than the ±3 window is visible to the rule — the shape
	// ★ that blinded the tool once before.
	//
	// ★ ⇒ So a lingering fixture is removed and the guard runs.
	if _, err := os.Stat(path); err == nil {
		if err := os.Remove(path); err != nil {
			t.Fatalf("the lingering fixture could not be removed: %v", err)
		}
		// The fixture was staged for the rule to see it; unstaging it
		// leaves the repository as it was.
		rm := exec.Command("git", "-C", root, "rm", "--cached", "--force", "--", rel)
		_ = rm.Run()
	}
	body := `package main

import "testing"

// ★ THE MUTATION THAT MAKES THIS RED.
//
// Delete the line in internal/cli/mesh.go. The old guard stays green, and
// this test goes red.
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
func ` + guardName + `(t *testing.T) {
	_ = t
}
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Remove(path); err != nil {
			t.Fatalf("the fixture file was not removed: %v", err)
		}
		// The fixture was staged for the rule to see it; unstaging it
		// leaves the repository as it was.
		rm := exec.Command("git", "-C", root, "rm", "--cached", "--force", "--", rel)
		_ = rm.Run()
	})
	add := exec.Command("git", "-C", root, "add", "-N", "--", rel)
	if out, err := add.CombinedOutput(); err != nil {
		t.Fatalf("the fixture file could not be staged: %v: %s", err, out)
	}

	// ★ THE INDEX MUST FIND IT.
	ix := sharedMutationIndex(root, "docs/design/M4-ACCEPTANCE.md")
	ix.build()
	places := ix.placesFor(guardName)
	if len(places) == 0 {
		t.Fatal("the index did not find the guard's own doc comment: " +
			"a record that sits on the guard it talks about is the most honest " +
			"record there is, and the rule has to be able to see it")
	}
	found := false
	for _, p := range places {
		if p.path == rel {
			found = true
		}
	}
	if !found {
		t.Fatalf("the record was found, but not in the fixture file: %v", places)
	}

	// ★ AND THE CHECK MUST ACCEPT A POINTER AT IT.
	lines, err := readLines(path)
	if err != nil {
		t.Fatal(err)
	}
	decl := 0
	for i, l := range lines {
		if strings.HasPrefix(l, "func "+guardName+"(") {
			decl = i + 1
			break
		}
	}
	if decl == 0 {
		t.Fatal("the fixture's declaration was not found")
	}
	window := mutationRecordText(lines, decl)
	if !mutationShapeX.MatchString(window) {
		t.Error("the record text of the guard's doc comment does not say what was broken")
	}
	if !mutationShapeY.MatchString(window) {
		t.Error("the record text of the guard's doc comment does not say a guard went red")
	}
}

// TestTheDocCommentWindowCannotReachIntoTheNextGuard pins the boundary.
//
// ★ THE HOLE THIS CLOSES. The doc comment window is wider than the ±3
// window, so it has to be bounded — otherwise a record could borrow the
// shape of the NEXT guard's comment, and a pointer at one guard would
// be accepted because of what another guard's comment says.
//
// ★ The boundary is the declaration: the comment of a guard ends where
// that guard is declared.
func TestTheDocCommentWindowCannotReachIntoTheNextGuard(t *testing.T) {
	root := repoRoot(t)
	const firstGuard = "TestTheFirstFixtureGuard"
	const secondGuard = "TestTheSecondFixtureGuard"
	rel := "tools/acceptance/doccomment_boundary_test.go"
	path := filepath.Join(root, rel)
	body := `package main

import "testing"

// ★ THE MUTATION THAT MAKES THIS RED.
//
// Delete the line in internal/cli/mesh.go. The old guard stays green, and
// this test goes red.
func ` + firstGuard + `(t *testing.T) {
	_ = t
}

// A comment about the second guard that says nothing about a mutation.
// It mentions a guard and it mentions the code, and it is NOT a record.
func ` + secondGuard + `(t *testing.T) {
	_ = t
}
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Remove(path); err != nil {
			t.Fatalf("the fixture file was not removed: %v", err)
		}
		rm := exec.Command("git", "-C", root, "rm", "--cached", "--force", "--", rel)
		_ = rm.Run()
	})
	add := exec.Command("git", "-C", root, "add", "-N", "--", rel)
	if out, err := add.CombinedOutput(); err != nil {
		t.Fatalf("the fixture file could not be staged: %v: %s", err, out)
	}

	ix := sharedMutationIndex(root, "docs/design/M4-ACCEPTANCE.md")
	ix.build()
	places := ix.placesFor(secondGuard)
	for _, p := range places {
		if p.path == rel {
			t.Fatalf("the second guard was indexed as holding a record: %v — "+
				"the doc comment of the FIRST guard leaked into it", p)
		}
	}
}
