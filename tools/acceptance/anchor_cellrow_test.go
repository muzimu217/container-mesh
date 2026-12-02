// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// ★ ★ ★ THE TESTS FOR THE POINTER-DRIFT RULE. ★ ★ ★
//
// ★ THE RULE ITSELF lives in anchor_cellrow.go. ★
//
// ★ ★ These tests are here because of the oldest lesson in this
// ★ ★ project: a rule that cannot fail is a declaration, not a rule.
// ★ ★ ⇒ Each one must be shown to go RED on a broken ledger. ★ ★

// TestAPointerMustNotLandOnAnotherCellsRow: a line pointer that names a
// cell row of a DIFFERENT cell is refused.
//
// ★ THE MUTATION THAT MAKES THIS RED.
//
// Take a live row's pointer and move it two lines so that it lands on
// the neighbouring row's cell id. Nothing else in the repository
// changes, and the anchor rule — whose window still mentions the cell
// id — accepts it.
func TestAPointerMustNotLandOnAnotherCellsRow(t *testing.T) {
	root := repoRoot(t)

	ledger := readRepoFile(t, root, filepath.Join("docs", "design", "M4-ACCEPTANCE.md"))

	// The rows of the method tables: every line that begins a cell row.
	type rowAt struct {
		cellID string
		line   int
	}
	var rows []rowAt
	for i, line := range strings.Split(ledger, "\n") {
		m := tableRowCellRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		rows = append(rows, rowAt{cellID: m[1], line: i + 1})
	}
	if len(rows) < 2 {
		t.Fatalf("the ledger has %d cell rows; this guard needs at least 2 to have a neighbour", len(rows))
	}

	// ★ Find a pair of ADJACENT rows whose ids differ: the pointer
	// drifts from one to the other by a small number of lines.
	var pairA, pairB rowAt
	found := false
	for i := 0; i+1 < len(rows); i++ {
		if rows[i].cellID != rows[i+1].cellID && rows[i+1].line-rows[i].line <= 4 {
			pairA, pairB = rows[i], rows[i+1]
			found = true
			break
		}
	}
	if !found {
		t.Skip("the ledger has no two adjacent cell rows of different cells")
	}

	t.Logf("the neighbouring rows: %s at line %d, %s at line %d",
		pairA.cellID, pairA.line, pairB.cellID, pairB.line)

	// ★ The rule: a pointer at pairB.line, checked for pairA.cellID, is
	// ★ about pairB — not about pairA.
	lines := strings.Split(ledger, "\n")
	hit := checkAnchor("docs/design/M4-ACCEPTANCE.md", pairA.cellID,
		"the criterion of "+pairA.cellID, "", lines, pairB.line)
	if !hit.ok {
		// The anchor rule already refuses it: that is the case where the
		// window does not carry the cell id. Fine — the rule under test
		// is about the OTHER case.
		t.Skip("the anchor window already refuses this pointer; this guard covers the case it misses")
	}

	// ★ ⇒ ⇒ The drift is what the rule must catch, and the anchor rule
	// ★ ⇒ ⇒ accepted it. So the guard must be the one to refuse it.
	if err := checkPointerDoesNotNameAnotherCell(lines, pairB.line, pairA.cellID); err == nil {
		t.Fatalf("a pointer at line %d names cell %s, but the row there is %s's — "+
			"the drift is accepted.\n"+
			"The anchor window found the cell id NEAR the pointer and passed it, "+
			"while the line it names is another cell's row.\n"+
			"row at %d: %s",
			pairB.line, pairA.cellID, pairB.cellID, pairB.line,
			strings.TrimSpace(lines[pairB.line-1]))
	}
}

// TestTheGuardAcceptsAPointerThatNamesItsOwnRow: the rule must not
// refuse a pointer that lands on its own cell's row.
//
// ★ A GUARD THAT REFUSES EVERYTHING IS NOT A GUARD. ★
func TestTheGuardAcceptsAPointerThatNamesItsOwnRow(t *testing.T) {
	root := repoRoot(t)
	ledger := readRepoFile(t, root, filepath.Join("docs", "design", "M4-ACCEPTANCE.md"))
	lines := strings.Split(ledger, "\n")

	found := 0
	for i, line := range lines {
		m := tableRowCellRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if err := checkPointerDoesNotNameAnotherCell(lines, i+1, m[1]); err != nil {
			t.Fatalf("a pointer at line %d names cell %s and the row there is %s's — "+
				"but the rule refused it:\n%v", i+1, m[1], m[1], err)
		}
		found++
	}
	if found == 0 {
		t.Skip("the ledger has no cell rows to check")
	}
	t.Logf("%d cell rows checked; every one that names its own cell is accepted", found)
}

// TestTheRuleNeedsTheRowsOwnID: the rule must not fire on a line that
// is not a cell row at all.
//
// ★ The ledger's §10 table has rows whose first column is a CELL ID —
// ★ but other tables in the same document have rows whose first column
// ★ is something else, and a pointer into those is fine. ★
func TestTheRuleNeedsTheRowsOwnID(t *testing.T) {
	root := repoRoot(t)
	ledger := readRepoFile(t, root, filepath.Join("docs", "design", "M4-ACCEPTANCE.md"))
	lines := strings.Split(ledger, "\n")

	// A line that is not a cell row: the ledger's own title line.
	if err := checkPointerDoesNotNameAnotherCell(lines, 1, "F8"); err != nil {
		t.Fatalf("the rule refused a pointer at a line that is not a cell row:\n%v", err)
	}
}
