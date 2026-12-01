// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ★ ★ ★ THE TOOL CHECKS ITSELF.
//
// ★ ★ ★ The rule "a ✔ row needs mutation evidence" produced two forms of
// ★ ★ ★ "silently blind" in one round, and both had the same shape:
//
// ★ ★ ★   1. the shape regex did not match the spelling the repository
// ★ ★ ★      actually uses ("THE MUTATION" is a heading, so it is capital);
// ★ ★ ★   2. the window could not reach a record that lives in a guard's
// ★ ★ ★      own doc comment.
//
// ★ ★ ★ Both hid REAL records, and the rule reported the rows as having
// ★ ★ ★ no evidence — which reads as "the evidence was never written".
// ★ ★ ★ A rule that is quietly blind is worse than no rule.
//
// ★ ★ ★ ⇒ SO THE TOOL NOW CHECKS ITS OWN EYES. Every ✔ row that has a
// ★ ★ ★ mutation pointer IS a record the tool has already accepted — and
// ★ ★ ★ a row whose pointer the tool can no longer resolve is the
// ★ ★ ★ signature of blindness (the pointer drifted, or the shape moved).
//
// ★ ★ ★ The self-check is a spot check: it samples rows, re-resolves
// ★ ★ ★ their pointers, and reports the ones that no longer hold.
//
// ★ ★ ★ ★ AND THE DEEPER POINT: a row whose evidence names a guard the
// ★ ★ ★ INDEX cannot find is a record the index does not know about. The
// ★ ★ ★ tool can still accept such a row (it reads the pointed place
// ★ ★ ★ directly), but its HINT cannot offer it to anyone else — so the
// ★ ★ ★ evidence is one person deep. Reporting that is how the next
// ★ ★ ★ blind spot gets found before it costs somebody a day.

// selfCheckSampleSize is how many rows the self-check samples.
//
// ★ WHY A SAMPLE AND NOT ALL. The self-check runs on every `check`, and
// the point of a sample is that it is cheap enough to always run. A
// blind spot that hides one row out of forty-one is still found by a
// sample of three, because the rows are not independent — the blind
// spot is a property of the SHAPE, not of the row.
const selfCheckSampleSize = 3

// selfCheckResult is what the self-check found.
type selfCheckResult struct {
	// sampled is how many rows were looked at.
	sampled int
	// broken lists the pointers that no longer resolve.
	broken []violation
	// unseen lists the records the index cannot find — evidence that
	// works but is one person deep.
	unseen []string
}

// selfCheckRow is one row the self-check looks at.
type selfCheckRow struct {
	id string
	// line is the row's line in the ledger.
	line int
	// pointers are the mutation pointers the row carries.
	pointers []mutationPointer
	// guards are the guard names the row's evidence names.
	guards []string
}

// collectSelfCheckRows reads the ledger's RAW rows.
//
// ★ ★ WHY THE RAW ROWS AND NOT THE VALIDATED CELLS. ★ ★ ★ A pointer
// ★ ★ that no longer resolves is a VIOLATION — so the row never reaches
// ★ ★ the validated cells, and a self-check that looked at those would
// ★ ★ ★ never see the very breakage it is looking for. ★ ★ ★
// ★ ★ ★ ⇒ The self-check reads the rows as they are written, the way a
// ★ ★ ★ reader of the ledger does.
func collectSelfCheckRows(doc *document) []selfCheckRow {
	var out []selfCheckRow
	for _, r := range doc.rows {
		if len(r.cells) < 6 {
			continue
		}
		id := strings.TrimSpace(r.cells[0])
		if id == "" || id == "格" {
			continue
		}
		// ★ ONLY THE ✔ ROWS. A row that is not ✔ claims nothing about
		// ★ its guard being load-bearing.
		if !strings.Contains(r.cells[1], "✔") {
			continue
		}
		evidence := splitEvidence(r.cells[3])
		pointers := mutationPointers(evidence)
		if len(pointers) == 0 {
			continue
		}
		out = append(out, selfCheckRow{
			id:       id,
			line:     r.lineNo,
			pointers: pointers,
			guards:   mutationGuards(evidence),
		})
	}
	return out
}

// runSelfCheck re-resolves a sample of the rows' mutation pointers.
//
// ★ WHAT IT IS NOT. It is not a second implementation of the rule — the
// rule is implemented once, in checkMutationRecord. This calls the same
// code, so a self-check that passed while the rule was blind would be
// useless. What it adds is the SAMPLE and the SECOND question: not "does
// this pointer hold" but "does the tool's index know about this record".
func runSelfCheck(ev *resolver, doc *document) selfCheckResult {
	var res selfCheckResult

	rows := collectSelfCheckRows(doc)
	if len(rows) == 0 {
		return res
	}

	// ★ THE SAMPLE IS SPREAD OVER THE ROWS, NOT THE FIRST FEW.
	//
	// ★ The first few rows are the ones a change is most likely to touch
	// ★ — so a sample of the first three would only ever re-find what is
	// ★ already broken. Taking every N-th row spreads the sample over
	// ★ the whole ledger, and that is where an unreached shape hides.
	//
	// ★ ★ AND THE TAIL IS INCLUDED. A stride alone skips the end: with
	// ★ ★ forty pointed rows and a sample of three, the stride lands on
	// ★ ★ rows 0, 13 and 26 — and the last row is never looked at. That
	// ★ ★ was a real gap, and the guard that found it is
	// ★ ★ `TestTheSelfCheckSpreadsItsSample`.
	//
	// ★ ★ ⇒ THE SAMPLE IS: the stride's rows, plus the LAST row, and
	// ★ ★ the first if the stride did not reach it. The last row matters
	// ★ ★ most — it is where a newly written record lands.
	sort.Slice(rows, func(i, j int) bool { return rows[i].id < rows[j].id })
	step := len(rows) / selfCheckSampleSize
	if step < 1 {
		step = 1
	}
	seenRow := map[int]bool{}
	picked := make([]selfCheckRow, 0, selfCheckSampleSize+2)
	add := func(i int) {
		if i < 0 || i >= len(rows) || seenRow[i] {
			return
		}
		seenRow[i] = true
		picked = append(picked, rows[i])
	}
	for i := 0; i < len(rows) && len(picked) < selfCheckSampleSize; i += step {
		add(i)
	}
	// ★ THE TAIL. The last row is where a newly written record lands.
	add(len(rows) - 1)
	// ★ AND THE HEAD, if the stride did not reach it.
	add(0)
	res.sampled = len(picked)

	for _, r := range picked {
		for _, mp := range r.pointers {
			outcome, why := ev.checkMutationRecord(mp, r.guards)
			if outcome != mutationOK {
				res.broken = append(res.broken, violation{
					doc:  doc,
					line: r.line,
					cell: r.id,
					msg: "the mutation pointer " + mutationPrefix + mp.path + ":" + itoa(mp.line) +
						" does not hold: " + why,
				})
				continue
			}
			// ★ THE SECOND QUESTION. Does the INDEX know about this record?
			//
			// ★ If it does not, the row is still valid — the rule read the
			// ★ place directly — but the tool's HINT cannot offer it to
			// ★ anyone else, and the next blind spot has no anchor to
			// ★ compare against. That is worth saying out loud.
			if ev.records == nil || len(r.guards) == 0 {
				continue
			}
			found := false
			for _, g := range r.guards {
				if len(ev.records.placesFor(g)) > 0 {
					found = true
					break
				}
			}
			if !found {
				res.unseen = append(res.unseen,
					"cell "+r.id+": the record at "+mp.path+":"+itoa(mp.line)+
						" holds, but the index does not know about it — "+
						"the hint cannot offer this evidence to anyone else")
			}
		}
	}
	return res
}

// cmdSelfCheck runs the self-check on its own.
//
// ★ WHY A SEPARATE COMMAND. The self-check answers "can the tool still
// see what it accepted?" — which is a question about the tool, not about
// the ledger. `check` answers the second one. Keeping them apart means
// neither can hide the other's failure.
func cmdSelfCheck(args []string, stdout io.Writer) error {
	fs := newFlagSet("selfcheck")
	doc := docFlag(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return &usageError{errors.New("selfcheck takes no positional argument")}
	}
	parsed, ev, _, violations, err := load(*doc)
	if err != nil {
		return err
	}
	if len(violations) > 0 {
		return &ledgerError{violations: violations}
	}
	res := runSelfCheck(ev, parsed)
	fmt.Fprintf(stdout, "self-check: sampled %d rows of %s\n", res.sampled, parsed.name)
	for _, u := range res.unseen {
		fmt.Fprintf(stdout, "  ★ UNSEEN: %s\n", u)
	}
	if len(res.broken) > 0 {
		for _, b := range res.broken {
			fmt.Fprintf(stdout, "  ★ ★ BROKEN: %s\n", b.String())
		}
		return &ledgerError{violations: res.broken}
	}
	fmt.Fprintf(stdout, "ok: the tool can still see the records it accepted\n")
	return nil
}

// ★ THE COVERAGE NOTE.
//
// ★ ★ The blind spots of round 135 were SHAPE problems: the index matched
// ★ ★ a narrow set of spellings. A way to catch the next one is to count
// ★ ★ what the repository holds against what the index knows — and to
// ★ ★ report the ratio. If the repository holds MANY places that carry
// ★ ★ both halves of the shape while the index knows only a few, then
// ★ ★ the index is reading a narrower set of shapes than the repository
// ★ ★ uses.
//
// ★ ★ That is a count, and a count of the wrong shape is a weak signal —
// ★ ★ so it is a NOTE, never a failure. Its value is that it changes when
// ★ ★ the repository's writing style changes, which is exactly when the
// ★ ★ index would need to be taught the new shape.
func indexCoverageNote(ix *mutationRecordIndex, root string) string {
	if ix == nil {
		return ""
	}
	var files, blocks int
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			if info.Name() == ".git" || info.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		if !mutationScanExts[ext] {
			return nil
		}
		files++
		body, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		for _, l := range strings.Split(string(body), "\n") {
			if mutationShapeX.MatchString(l) && mutationShapeY.MatchString(l) {
				blocks++
			}
		}
		return nil
	})
	if err != nil {
		return ""
	}
	return "note: the repository holds " + itoa(blocks) + " lines that carry both halves of " +
		"the shape, across " + itoa(files) + " files; the index knows " +
		itoa(len(ix.byGuard)) + " guards by name"
}
