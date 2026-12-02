// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package main

import (
	"regexp"
	"strings"
)

// ★ ★ ★ A POINTER MUST NOT LAND ON ANOTHER CELL'S ROW. ★ ★ ★
//
// ★ THE INCIDENT. ★
//
// The F8 row's evidence column pointed at docs/PLAN.md:86. A commit
// (499090f) inserted two lines above the F8 row, so F8 moved to :88 —
// and :86 became the E4 row.
//
// ★ ⇒ The pointer was accepted. WHY: the anchor window is ±25 lines,
// ★ ⇒ and the E4 row that took its place is itself a cell row — so
// ★ ⇒ the window still mentioned "F8" somewhere (in the row's own
// ★ ⇒ criteria column, or in the note below it).
//
// ★ ⇒ ⇒ SO THE WINDOW FOUND THE CELL ID NEAR THE POINTER, AND THE
// ★ ⇒ ⇒ POINTER WAS POINTING AT A DIFFERENT CELL.
//
// ★ WHY THIS IS A SEPARATE RULE, NOT A NARROWER WINDOW.
//
// The window cannot be narrowed: a pointer names a paragraph a fact
// sits in, and the F8 paragraph is a table row whose neighbours are
// other cells' rows. Narrowing the window would refuse legitimate
// pointers.
//
// ★ ⇒ ⇒ SO THE RULE IS ABOUT WHAT THE POINTERED LINE ITSELF IS.
//
// ★ A ledger document's tables have one row per cell, and each row
// ★ STARTS with that cell's id. A pointer that lands on the id column
// ★ of a row names THAT cell. If it is a different cell, the pointer
// ★ drifted — no window can rescue it, because the line it names is
// ★ about something else.

// tableRowCellRe matches the first column of a cell row: "| D4 |" or
// "| **F8** |".
var tableRowCellRe = regexp.MustCompile(`^\|\s*\*{0,2}([A-F][0-9]+)\*{0,2}\s*\|`)

// checkPointerDoesNotNameAnotherCell refuses a pointer whose line is the
// row of a DIFFERENT cell.
//
// ★ THE SHAPE OF THE RULE. ★
//
// ★ A cell row starts with the cell's id in the first column. When the
// ★ pointed line is such a row, it is ABOUT that cell — so a pointer
// ★ there that claims a different cell has drifted.
//
// ★ ★ And the drift is not a matter of taste: it is the thing that
// ★ ★ happened to the F8 row, and the tool did not notice for a
// ★ ★ round. ★ ★
func checkPointerDoesNotNameAnotherCell(lines []string, lineNo int, cellID string) error {
	if lineNo < 1 || lineNo > len(lines) {
		return nil
	}
	m := tableRowCellRe.FindStringSubmatch(lines[lineNo-1])
	if m == nil {
		// Not a cell row: the rule has nothing to say about it.
		return nil
	}
	rowCell := strings.ToUpper(m[1])
	if rowCell == strings.ToUpper(cellID) {
		return nil
	}
	return &pointerNamesAnotherCellError{
		pointedCell: cellID,
		rowCell:     rowCell,
		line:        lineNo,
	}
}

// pointerNamesAnotherCellError says the pointer names a cell the line
// is not about.
type pointerNamesAnotherCellError struct {
	pointedCell string
	rowCell     string
	line        int
}

func (e *pointerNamesAnotherCellError) Error() string {
	return "the pointer names cell " + e.pointedCell +
		", but that line is the row of cell " + e.rowCell +
		" — the pointer drifted onto another cell's row"
}
