// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package main

import (
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// ★ ★ THE SELF-CHECK MUST BE ABLE TO FAIL.
//
// ★ ★ A self-check that cannot fail says nothing. And this one exists
// ★ ★ because the tool was quietly blind twice in one round — so the
// ★ ★ guard has to prove it would notice.

// selfCheckOf runs the self-check against a ledger text.
func selfCheckOf(t *testing.T, text string) selfCheckResult {
	t.Helper()
	name := docRelPath
	doc, err := parseDocument(text, filepath.Join(repoRoot(t), docRelPath), name)
	if err != nil {
		t.Fatalf("the ledger could not be read: %v", err)
	}
	ev, err := newResolver(repoRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	return runSelfCheck(ev, doc)
}

// TestTheSelfCheckNoticesABrokenPointer is the negative case.
//
// ★ ★ The scenario: a pointer that no longer resolves, because the file
// ★ ★ it names is gone. That is what a blind tool cannot see — it accepts
// ★ ★ the pointer because it never re-reads the place.
func TestTheSelfCheckNoticesABrokenPointer(t *testing.T) {
	base := readDoc(t)

	// ★ ★ WHICH ROW TO BREAK. The self-check SAMPLES, so breaking a row
	// ★ ★ that the sample does not reach would prove nothing — the test
	// ★ ★ would pass for the wrong reason. So the row that is broken is
	// ★ ★ the one the sample actually picks.
	//
	// ★ ★ ⇒ The test computes the sample's rows the same way the check
	// ★ ★ does, and breaks the first of them.
	victim := theSampledRow(t, base)
	t.Logf("breaking the pointer of the sampled row %s", victim)

	mutated := mutateRow(t, base, victim, func(cells []string) []string {
		cells[3] = "internal/relay/cockpit_test.go:" + mutationGuardWithRecord +
			"; " + mutationPrefix + "docs/NOSUCHFILE.md:10"
		return cells
	})

	res := selfCheckOf(t, mutated)
	if len(res.broken) == 0 {
		t.Fatal("the self-check did not notice a broken pointer: " +
			"a tool that cannot see its own breakage is the same blind spot " +
			"that cost round 135 two days")
	}
	var msgs []string
	for _, v := range res.broken {
		msgs = append(msgs, v.String())
	}
	joined := strings.Join(msgs, "\n")
	if !strings.Contains(joined, "does not hold") {
		t.Fatalf("the self-check reported the breakage, but not as a broken pointer:\n%s", joined)
	}
}

// TestTheSelfCheckAcceptsTheLedgerItself is the positive case.
//
// ★ ★ The tool's own ledger must pass its own self-check. If it does
// ★ ★ not, then the self-check is measuring something other than the
// ★ ★ tool's ability to see.
func TestTheSelfCheckAcceptsTheLedgerItself(t *testing.T) {
	res := selfCheckOf(t, readDoc(t))
	if len(res.broken) > 0 {
		var msgs []string
		for _, v := range res.broken {
			msgs = append(msgs, v.String())
		}
		t.Fatalf("the self-check refused the repository's own ledger:\n%s",
			strings.Join(msgs, "\n"))
	}
	if res.sampled == 0 {
		t.Fatal("the self-check sampled nothing: " +
			"a check that looks at no rows proves nothing")
	}
}

// TestTheSelfCheckSpreadsItsSample is about the SAMPLE, not the check.
//
// ★ ★ ★ WHY THIS MATTERS. The sample is the part that can hide a blind
// ★ ★ ★ spot: if the self-check always looked at the first three rows,
// ★ ★ ★ then a shape that only the LAST rows use would never be
// ★ ★ ★ examined. So the sample has to be spread.
//
// ★ ★ ★ The test asserts the spread, because a sample that collapses
// ★ ★ ★ to the head of the list is the same defect in a new place.
func TestTheSelfCheckSpreadsItsSample(t *testing.T) {
	text := readDoc(t)
	doc, err := parseDocument(text, filepath.Join(repoRoot(t), docRelPath), docRelPath)
	if err != nil {
		t.Fatal(err)
	}
	// ★ THE ROWS THAT CARRY A POINTER, in order.
	var pointed []string
	for _, r := range collectSelfCheckRows(doc) {
		pointed = append(pointed, r.id)
	}
	if len(pointed) < 4 {
		t.Skip("the ledger has too few pointed rows to test the spread")
	}

	// ★ THE SAMPLE MUST NOT BE THE HEAD OF THE LIST.
	//
	// ★ The rows that carry a pointer, sorted by id — and the sample is
	// ★ every N-th of them. The assertion: the sample is not the first
	// ★ few, because the head is where a change is most likely to land
	// ★ and therefore where the self-check has the least to find.
	ev, err := newResolver(repoRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	res := runSelfCheck(ev, doc)
	if res.sampled >= len(pointed) {
		t.Fatalf("the self-check sampled %d of %d pointed rows: "+
			"it is not a sample any more", res.sampled, len(pointed))
	}
	// ★ ★ AND THE SAMPLE MUST REACH THE TAIL. ★ ★
	//
	// ★ ★ The assertion is about BEHAVIOUR, not about the stride: the
	// ★ ★ last pointed row must be one the self-check LOOKED AT. ★ ★
	// ★ ★ A stride alone skipped the tail — with forty pointed rows and
	// ★ ★ a sample of three, the stride landed on rows 0, 13 and 26, and
	// ★ ★ row 40 was never examined. ★ ★ And the tail is exactly where a
	// ★ ★ newly written record lands. ★ ★
	//
	// ★ ★ ⇒ The way to assert it is to break the LAST row's pointer and
	// ★ ★ require the self-check to notice. ★ ★ That tests the
	// ★ ★ behaviour, not the arithmetic — and an arithmetic test would
	// ★ ★ pass for the wrong reason the moment the sampling changed.
	last := pointed[len(pointed)-1]
	mutated := mutateRow(t, text, last, func(cells []string) []string {
		cells[3] = cells[3] + "; " + mutationPrefix + "docs/NOSUCHFILE.md:10"
		return cells
	})
	mutatedDoc, err := parseDocument(mutated, filepath.Join(repoRoot(t), docRelPath), docRelPath)
	if err != nil {
		t.Fatal(err)
	}
	res2 := runSelfCheck(ev, mutatedDoc)
	if len(res2.broken) == 0 {
		t.Fatalf("the self-check did not look at the LAST pointed row (%s): "+
			"the sample's stride skips the tail, and the tail is where a "+
			"newly written record lands", last)
	}
}

// theSampledRow returns the id of the first row the self-check samples.
//
// ★ THE SAME ORDERING THE CHECK USES. The check sorts the rows with a
// pointer by id and takes every N-th — so the test has to ask the same
// question the same way, or it breaks a row nobody looks at.
func theSampledRow(t *testing.T, text string) string {
	t.Helper()
	doc, err := parseDocument(text, filepath.Join(repoRoot(t), docRelPath), docRelPath)
	if err != nil {
		t.Fatal(err)
	}
	var pointed []string
	for _, r := range collectSelfCheckRows(doc) {
		pointed = append(pointed, r.id)
	}
	if len(pointed) == 0 {
		t.Skip("the ledger has no pointed rows")
	}
	sort.Strings(pointed)
	return pointed[0]
}
