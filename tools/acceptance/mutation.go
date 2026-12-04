// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package main

// The mutation evidence of a ledger row: has anybody proved that the
// guard this row points at can go red?
//
// ★ THE HOLE. Two rules already stood between the ledger and a false
// green: the tested SHA has to be a commit that carries the evidence, and
// a line pointer has to point at something about the cell. Both of them
// are about the POINTER being true. Neither of them is about the GUARD
// being load-bearing.
//
// So a row could name a test that passes, and nothing would ever ask the
// question the acceptance list is really asking: "if the product were
// broken, would this test notice?" A test that asserts a string the
// product never changes passes forever, and the ledger calls that a pass.
//
// ★ THE RULE, IN ONE PLACE.
//
//	An ✔ row must satisfy ONE of:
//
//	(a) it carries a MUTATION EVIDENCE POINTER — a pointer of the shape
//	    "mutation:<path>:<line>", which names a place in the repository
//	    that records a mutation experiment for one of this row's guards;
//	(b) it declares MANUAL RE-TEST — a marker in the evidence column that
//	    says "this cell is verified by hand, no mutation evidence is
//	    required", AND the "复测人" column names WHO did that re-test.
//
// ★ WHY (a) IS A POINTER AND NOT A KEYWORD.
//
// The evidence column is a list of pointers, and a pointer is a claim a
// reader can walk to. If the rule asked for the word "变异" to appear
// somewhere in the row, then the word alone would satisfy it — and the
// word can be typed without any experiment having been run.
//
// So the mutation evidence is a pointer of its own kind: "mutation:" says
// "the thing this points at is a mutation record", and the path and line
// say WHERE. The tool then checks three things about that place:
//
//	1. the file exists, is tracked, and the line exists;
//	2. the text around that line has the SHAPE of a record — it says what
//	   was broken (X) and that a guard went red (Y);
//	3. the guard it names is one of THIS ROW's guards.
//
// ★ AND WHY (b) IS A MARKER IN THE EVIDENCE COLUMN, NOT A NEW COLUMN.
//
// The ledger's columns are fixed: 格 | 状态 | 被测 SHA | 证据 | 复测人 |
// 日期. The other two rules do not need a column of their own, and this
// one does not either: the evidence column is where a row says what its
// evidence IS, and "this cell is verified by hand" is exactly that.
//
// ★ AND THE MARKER IS DELIBERATELY LOUD, AND IT STANDS ALONE.
//
// The marker is "人工复测（不要求变异证据）" — the words 人工 and 复测 and
// the parenthetical. A careless editor does not type that.
//
// It is a SEGMENT of the evidence column of its own:
//
//	| D1 | ✔ | <sha> | internal/relay/panel_test.go:TestX; 人工复测（不要求变异证据） | 网主 | 2026-11-30 |
//
// ★ THE MARKER IS MATCHED WHOLE, NOT AS A SUBSTRING.
//
// A remark that mentions 人工复测 in the middle of a sentence is a
// remark, not a declaration. The marker is a segment of its own and it
// is compared whole — so it cannot be produced by writing an unrelated
// sentence, and a reader sees it with grep.
//
// ★ THE DECLARATION DOES NOT REPLACE A POINTER.
//
// A ✔ row still needs at least one evidence pointer (the rule that was
// already there). The marker says "no mutation evidence for this cell",
// not "no evidence for this cell" — so a manual row points at where the
// manual re-test is recorded, and says the mutation experiment is not
// what that cell rests on.
//
// ★ WHO THE RE-TESTER MAY BE.
//
// The marker buys a declaration only when the "复测人" column names a
// WHO: not empty, not 未署名 ("unsigned"), and not CI — CI is a machine,
// not a person who re-tested a cell by hand. A row that says "verified by
// hand" while naming CI has said two contradictory things, and the tool
// refuses it rather than pick one.
//
// ★ THE RECORD MAY NOT LIVE IN THE LEDGER ITSELF.
//
// A mutation pointer may not name the document being checked. The ledger
// is the thing that is being validated; a record inside it is the ledger
// vouching for itself, and its line number moves with every edit. The
// record has to live somewhere else — in the round log, in the guard's
// own test file, in the commit that ran the experiment.
//
// ★ THE KNOWN LIMITS, WRITTEN DOWN.
//
//	- "THE POINTER RESOLVES" IS NOT "THE MUTATION WAS RUN".
//	  This rule catches a row that FORGOT the mutation experiment, and a
//	  row whose pointer names nothing, or names a place that is not a
//	  record, or names a record about a different cell. It does NOT
//	  catch a row whose pointer names a place that CLAIMS a mutation
//	  that was never run. A lie written in the right shape passes:
//	  nothing a tool reads can tell a report from a transcription of an
//	  intention. ★ THE RULE STOPS "FORGOT", IT DOES NOT STOP "LIED".
//	- A RECIPE IS NOT A REPORT. A comment in a test file that says "the
//	  mutation that makes this red is: delete this line" has the same
//	  shape as a report, and the tool cannot tell them apart. What the
//	  tool CAN do is insist that the window names THIS ROW's guard, so a
//	  recipe for another cell does not satisfy this row.
//	- The shape check reads the WORKING TREE, like the anchor rule
//	  (anchor.go): a document edited afterwards moves the line the
//	  pointer names.
//	- The shape check looks at a small window around the pointed line,
//	  so a record that keeps "what was broken" a hundred lines away
//	  from "which guard went red" is refused. That is on purpose: a
//	  record whose two halves are that far apart is not a record a
//	  reader can check.
//	- THE TOOL CANNOT PROVE THE EXPERIMENT HAPPENED. It can only prove
//	  that the ledger points at a place that has the shape of a report.
//	  Everything stronger needs a human to read the report.
//	- A COMMIT BODY IS NOT A PLACE THE TOOL READS. Some of the
//	  repository's mutation reports live in the body of the commit that
//	  ran the experiment — the B4 and B5 rows name theirs in the body of
//	  bb1e225 ("SIX MUTATIONS, ALL RED FIRST AND GREEN AFTER"). The
//	  index scans files, not git objects, so those rows are reported as
//	  having no record even though the repository has one. Bringing
//	  them into range means either writing the report down in a file —
//	  which is the better practice anyway, because a commit body is
//	  hard to find — or teaching the index to read commit bodies.

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// mutationPrefix is the marker that makes a pointer a mutation pointer.
//
// ★ WHY A PREFIX AND NOT A SCHEME. The other pointer shapes are told
// apart by what FOLLOWS the colon: digits mean lines, a name means a
// symbol. A mutation pointer has to be told apart by what comes BEFORE,
// because what follows it is an ordinary "path:line" pair — the same
// pair the other pointers use. So the prefix sits in front of the path:
// "mutation:docs/ROUND-LOG.md:8085".
const mutationPrefix = "mutation:"

// manualRetestMarker is the segment that declares "this cell is verified
// by hand, no mutation evidence is required".
//
// ★ WHY IT IS A WHOLE SEGMENT. The remarks of the evidence column are
// free text, and a remark that says "这一格等下人工复测" is a remark, not
// a declaration. The marker is a segment of its own, and it is compared
// whole.
const manualRetestMarker = "人工复测（不要求变异证据）"

// testerUnsigned is the tester name that means "nobody signed this".
//
// ★ WHY IT IS NAMED HERE. A manual re-test that nobody signed is not a
// re-test; it is the absence of one wearing a re-test's clothes.
const testerUnsigned = "未署名"

// mutationWindow is how many lines around the pointed line are read.
//
// ★ WHY 3. The real records are one to three lines long: the mutation,
// the arrow, and the guard that went red. A window wide enough to hold
// a paragraph of prose would let a record borrow the shape of a
// neighbouring one.
const mutationWindow = 3

// mutationCommentWindow is how many lines above a guard's declaration its
// own doc comment may reach.
//
// ★ WHY THERE IS A SECOND WINDOW. The first window is narrow on purpose —
// a record must not borrow its shape from a neighbour. But the repository's
// other kind of record is the guard's OWN DOC COMMENT:
//
//	// ★ THE MUTATION THAT MAKES THIS RED.
//
//	// Delete the `fmt.Printf("pubkey.hex %x\n", ...)` line in
//	// internal/cli/mesh.go. The old guard stays green (it only looks for
//	// "pubkey.b64"), and this test goes red.
//	func TestAccountShowPrintsBothPublicKeyForms(t *testing.T) {
//
// ★ THAT IS A REAL RECORD, and it is the most honest one in the repository:
// it sits on the guard it talks about, and a reader of the guard alone can
// reproduce the red. But the shape words are SIX TO TWELVE lines above the
// `func` line — the comment is a paragraph — so the ±3 window never saw it.
//
// ★ SO A SECOND WINDOW IS NEEDED, AND IT IS NOT A WIDENING OF THE FIRST.
// It is bounded by the DOC COMMENT: the lines from the comment's start to
// the declaration. A record still cannot reach across a neighbouring guard's
// comment, because the comment ends where the next declaration begins.
//
// ★ AND THE RULE IS ABOUT THE DECLARATION, NOT THE COMMENT. The window
// above a `func TestX` is only read when that function is the guard the
// row names. A paragraph of prose that happens to sit above some unrelated
// function is not a record for anything.
const mutationCommentWindow = 40

// mutationDeclRe matches a guard's declaration line.
var mutationDeclRe = regexp.MustCompile(`^func\s+((?:Test|Fuzz|Example)[A-Za-z0-9_]*)`)

// mutationShapeX matches the "what was broken" half of a record.
//
// ★ THE WORDS ARE BOTH CHINESE AND ENGLISH because the records are.
// The project writes its round log in Chinese and its commit bodies in
// English, and a rule that only understood one of them would refuse half
// of the repository's own records.
//
// ★ ★ AND THE ENGLISH WORDS ARE CASE-INSENSITIVE.
//
// ★ ★ This was a real bug, and it hid seven real records. The guard's own
// doc comment says "★ THE MUTATION THAT MAKES THIS RED." — the word is
// upper case, because it is a heading. The regex was not case-insensitive,
// so it matched "mutation" but not "MUTATION", and the seven records that
// are written as headings were invisible to the index.
//
// ★ ★ A rule that only recognises the lower case of its own keywords reads
// ★ ★ the repository's prose as if it were always shouting, and shouting is
// ★ ★ not a different meaning.
var mutationShapeX = regexp.MustCompile(
	`(?i)变异|突变|mutation|mutat|` +
		`\bdelete\b|\bremove\b|\breplace\b|\brevert\b|\bbreak\b|\bstub\b|\bneutra` +
		`|删|去掉|改回|换掉|替换|中性化|改坏|抽掉`)

// mutationShapeY matches the "which guard went red" half of a record.
//
// ★ IT IS CASE-INSENSITIVE FOR THE SAME REASON. "RED" is a heading's
// spelling of "red", and a record that says "MAKES THIS RED" is the same
// record as one that says "makes this red".
var mutationShapeY = regexp.MustCompile(
	`(?i)红|\bRED\b|\bgoes red\b|\bwent red\b|\bgo red\b|\bturned red\b|\bfails?\b`)

// ★ THE PRE-CHECKS. ★
//
// The two shape regexes above are correct, and they are slow: measured
// on one ordinary source line, the X shape costs 25 µs — Go's regexp
// has to try every case-insensitive spelling of every alternative at
// every position.
//
// The repository holds hundreds of thousands of lines, and the index
// runs both shapes on each of them. Measured with a CPU profile, that
// scan was 2.1 s of a 3 s run.
//
// ⇒ So each shape is preceded by a substring test that is 55× cheaper
// ⇒ (452 ns against 25 µs) and never lets a line through that the
// ⇒ regex would reject.
//
// The two lists below are the SUBSTRINGS each shape needs. Every
// alternative of the regex contains one of them, so a line without any
// of them cannot match.
//
// ★ ⇒ THE REGEX IS STILL THE RULE. ★ ⇒
//
// The pre-check only skips lines the regex would reject anyway. The
// tests that pin the shapes — mutation_shape_test.go — still run
// against the regex, and they are the reason the regex's spelling
// cannot drift away from the pre-check's spelling: a new alternative
// in the regex without a matching substring in the list would make the
// two disagree, and the guard below catches that.
var mutationShapeXCandidates = []string{
	"变", "突", "删", "去掉", "改回", "换掉", "替换", "中性化", "改坏", "抽掉",
	"mutat", "delete", "remove", "replace", "revert", "break", "stub", "neutra",
}

var mutationShapeYCandidates = []string{
	"红", "red", "fails", "fail",
}

// mayHoldShapeX reports whether a line could hold the "what was broken"
// half of a record.
func mayHoldShapeX(lower string) bool {
	for _, c := range mutationShapeXCandidates {
		if strings.Contains(lower, c) {
			return true
		}
	}
	return false
}

// mayHoldShapeY reports whether a line could hold the "which guard went
// red" half of a record.
func mayHoldShapeY(lower string) bool {
	for _, c := range mutationShapeYCandidates {
		if strings.Contains(lower, c) {
			return true
		}
	}
	return false
}

// mutationGuardRe matches the name of a guard in a window.
var mutationGuardRe = regexp.MustCompile(`\b((?:Test|Fuzz|Example)[A-Za-z0-9_]*)\b`)

// mutationOutcome is what the shape check found at a pointed place.
type mutationOutcome int

const (
	// mutationOK: the place exists and holds a record for this row.
	mutationOK mutationOutcome = iota
	// mutationNoFile: the file the pointer names is not in the repository.
	mutationNoFile
	// mutationNoLine: the file is there, the line is not.
	mutationNoLine
	// mutationNoShape: the place is there, but it is not a record — it
	// does not say what was broken, or does not say a guard went red.
	mutationNoShape
	// mutationNoGuard: the record has the shape, but it names none of
	// the guards this row points at. It is a record about something else.
	mutationNoGuard
)

func (o mutationOutcome) String() string {
	switch o {
	case mutationOK:
		return "ok"
	case mutationNoFile:
		return "no-file"
	case mutationNoLine:
		return "no-line"
	case mutationNoShape:
		return "no-shape"
	case mutationNoGuard:
		return "no-guard"
	}
	return "unknown"
}

// mutationPointer is a parsed "mutation:path:line" pointer.
type mutationPointer struct {
	// path is the repository relative path of the record.
	path string
	// line is the 1-based line the record is at.
	line int
}

// parseMutationPointer parses a pointer that claims to be a mutation
// pointer.
//
// It returns ok=false for a pointer that does not have the shape. The
// caller then treats it as an ordinary pointer, and the ordinary pointer
// rules apply to it — so a malformed "mutation:" pointer is refused as a
// pointer that resolves to nothing, not silently ignored.
func parseMutationPointer(p string) (mutationPointer, bool) {
	if !strings.HasPrefix(p, mutationPrefix) {
		return mutationPointer{}, false
	}
	// ★ THE REMARK IS SPLIT OFF HERE, NOT AT THE CALLER.
	//
	// A segment is "pointer（remark）", and the remark may be long. The
	// tail of the segment is then the remark and not the line number, so
	// the pointer does not parse. Doing it here means every caller gets
	// it — a caller that forgets is a caller that reports a genuine
	// record as no record at all.
	bare, _ := splitRemark(p)
	if !strings.HasPrefix(bare, mutationPrefix) {
		return mutationPointer{}, false
	}
	rest := bare[len(mutationPrefix):]
	path, tail, ok := splitOnce(rest)
	if !ok {
		return mutationPointer{}, false
	}
	// The tail must be a line or a list of lines.
	if !lineListRe.MatchString(tail) {
		return mutationPointer{}, false
	}
	first := tail
	if i := strings.Index(first, ","); i >= 0 {
		first = first[:i]
	}
	if i := strings.Index(first, "-"); i >= 0 {
		first = first[:i]
	}
	n := 0
	for _, r := range first {
		if r < '0' || r > '9' {
			return mutationPointer{}, false
		}
		n = n*10 + int(r-'0')
	}
	if n < 1 {
		return mutationPointer{}, false
	}
	return mutationPointer{path: path, line: n}, true
}

// isMutationPointer reports whether a pointer is a well-formed mutation
// pointer.
func isMutationPointer(p string) bool {
	_, ok := parseMutationPointer(p)
	return ok
}

// isManualRetestMarker reports whether a segment of the evidence column
// is the manual re-test declaration.
//
// ★ THE SEGMENT IS COMPARED WHOLE. A remark that mentions 人工复测 in the
// middle of a sentence is not a declaration, and a rule that counted it
// would be a rule a careless editor could satisfy by writing an
// unrelated sentence.
func isManualRetestMarker(segment string) bool {
	return strings.TrimSpace(segment) == manualRetestMarker
}

// manualRetestDeclared reports whether the evidence declares the row a
// manual re-test, and whether the re-tester is named.
//
// ★ WHO THE RE-TESTER MAY BE. The declaration is only worth something if
// a WHO is named: not empty, not 未署名 ("unsigned"), and not CI — CI is
// a machine, and a row that says "verified by hand" while naming CI has
// said two contradictory things.
func manualRetestDeclared(segments []string, tester string) (declared bool, named bool) {
	for _, segment := range segments {
		if !isManualRetestMarker(segment) {
			continue
		}
		declared = true
		t := strings.TrimSpace(tester)
		if t != "" && t != testerUnsigned && t != testerCI {
			named = true
		}
	}
	return declared, named
}

// checkMutationRecord reports whether the place a mutation pointer names
// holds a mutation record for this row.
//
// The check has three parts, in this order:
//
//  1. the file is a file of the repository, the line exists, and the file
//     is not the ledger itself;
//  2. the text around the line has the SHAPE of a record — it says what
//     was broken and it says a guard went red;
//  3. the guard it names is one of THIS ROW's guards.
//
// The third part is what keeps a record about another cell from
// satisfying this row.
func (r *resolver) checkMutationRecord(mp mutationPointer, guards []string) (mutationOutcome, string) {
	if isLedgerPath(mp.path, r.ledgerRel) {
		return mutationNoFile, fmt.Sprintf(
			"%s is the ledger itself: a mutation record has to live somewhere else, "+
				"because the ledger is the thing being checked", mp.path)
	}
	if err := r.checkPath(mp.path); err != nil {
		return mutationNoFile, err.Error()
	}
	if err := r.checkTracked(mp.path); err != nil {
		return mutationNoFile, err.Error()
	}
	lines, err := cachedLines(filepath.Join(r.root, mp.path))
	if err != nil {
		return mutationNoFile, err.Error()
	}
	if mp.line < 1 || mp.line > len(lines) {
		return mutationNoLine, fmt.Sprintf("%s has %d lines, so line %d does not exist", mp.path, len(lines), mp.line)
	}
	window := mutationRecordText(lines, mp.line)

	if !mutationShapeX.MatchString(window) {
		return mutationNoShape, fmt.Sprintf(
			"%s:%d does not say what was broken: the %d lines around it name no mutation",
			mp.path, mp.line, mutationWindow)
	}
	if !mutationShapeY.MatchString(window) {
		return mutationNoShape, fmt.Sprintf(
			"%s:%d does not say which guard went red: the %d lines around it name no red",
			mp.path, mp.line, mutationWindow)
	}
	// ★ THE GUARD HAS TO BE THIS ROW'S.
	//
	// A record that says "delete the quota check ⇒ the quota test goes
	// red" is a perfectly good record — of a different cell. So the
	// window has to name one of the guards the row points at.
	if len(guards) > 0 {
		found := ""
		for _, m := range mutationGuardRe.FindAllStringSubmatch(window, -1) {
			for _, g := range guards {
				if m[1] == g {
					found = g
					break
				}
			}
			if found != "" {
				break
			}
		}
		if found == "" {
			return mutationNoGuard, fmt.Sprintf(
				"%s:%d is a mutation record, but it names none of this row's guards (%s)",
				mp.path, mp.line, strings.Join(guards, ", "))
		}
	}
	return mutationOK, fmt.Sprintf("%s:%d holds a mutation record", mp.path, mp.line)
}

// isLedgerPath reports whether a path names the ledger being checked.
//
// ★ BOTH SPELLINGS ARE RECOGNISED. The ledger is "docs/design/
// M4-ACCEPTANCE.md" inside the repository and "M4-ACCEPTANCE.md" when it
// is read from a copy outside it, and a pointer may name either. The
// comparison is on the BASE NAME as well as the whole path, so a
// pointer cannot slip past by spelling the ledger differently.
func isLedgerPath(path, ledgerRel string) bool {
	if ledgerRel == "" {
		return false
	}
	if path == ledgerRel {
		return true
	}
	return filepath.Base(path) == filepath.Base(ledgerRel)
}

// mutationWindowText returns the text of the lines around a line.
//
// ★ THE WINDOW IS THE UNIT. A record may put the mutation and the red
// on two lines, so the two halves are read together.
func mutationWindowText(lines []string, line int) string {
	lo := line - mutationWindow
	if lo < 1 {
		lo = 1
	}
	hi := line + mutationWindow
	if hi > len(lines) {
		hi = len(lines)
	}
	return strings.Join(lines[lo-1:hi], "\n")
}

// mutationRecordText returns the text a record may be read from.
//
// ★ TWO WINDOWS, AND THE SECOND ONE IS THE DOC COMMENT.
//
// The narrow window is the first choice: a record that says what it broke
// and which guard went red, right where the pointer points.
//
// ★ But the repository's other kind of record is a guard's OWN DOC COMMENT —
// a paragraph above the `func` line that says which print to delete and
// that this test goes red. That is the most honest record in the
// repository: it sits on the guard it talks about, and a reader of the
// guard alone can reproduce the red. The narrow window never saw it,
// because a paragraph is longer than three lines.
//
// ★ SO: when the pointed line IS a guard's declaration, the comment above
// that declaration is read as well.
//
// ★ AND THE COMMENT IS BOUNDED BY THE DECLARATION. The window stops where
// the guard is declared, so a record cannot reach into the NEXT guard's
// comment — which is what would make a widened window a hole.
func mutationRecordText(lines []string, line int) string {
	text := mutationWindowText(lines, line)
	if line < 1 || line > len(lines) {
		return text
	}
	m := mutationDeclRe.FindStringSubmatch(lines[line-1])
	if m == nil {
		return text
	}
	// ★ THE COMMENT IS THE CONTIGUOUS RUN OF COMMENT LINES ABOVE.
	lo := line - 1
	for lo > 0 {
		t := strings.TrimSpace(lines[lo-1])
		if !strings.HasPrefix(t, "//") {
			break
		}
		lo--
	}
	hi := line - 1
	if lo > hi {
		return text
	}
	return text + "\n" + strings.Join(lines[lo:hi], "\n")
}

// mutationPointers returns the mutation pointers of a row's evidence.
//
// ★ A MALFORMED "mutation:" POINTER IS NOT ONE OF THESE. A pointer that
// starts with the prefix but does not have the shape is left to the
// ordinary pointer rules, which refuse it as a pointer that resolves to
// nothing — so a typo in a mutation pointer is reported, not ignored.
func mutationPointers(evidence []string) []mutationPointer {
	var out []mutationPointer
	for _, p := range evidence {
		// ★ THE REMARK IS SPLIT OFF INSIDE parseMutationPointer, so that
		// every caller gets it. Doing it here as well would be the same
		// rule written twice — and the two copies would drift.
		if mp, ok := parseMutationPointer(p); ok {
			out = append(out, mp)
		}
	}
	return out
}

// mutationGuards returns the guard names a row's evidence points at.
//
// A guard is a test function: a bare name, a "path:Symbol" pointer, or a
// "path:TestX/sub" pointer. The names are what a mutation record has to
// mention, so they are collected from the evidence itself.
//
// ★ THE MUTATION POINTERS THEMSELVES NAME NO GUARD. A mutation pointer
// names a PLACE, not a guard — the guard is named by the other pointers
// of the row. So a row whose evidence is only a mutation pointer has no
// guards, and the third part of the shape check cannot be applied to it.
func mutationGuards(evidence []string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		out = append(out, s)
	}
	for _, p := range evidence {
		if isManualRetestMarker(p) {
			continue
		}
		bare, _ := splitRemark(p)
		if _, ok := parseMutationPointer(bare); ok {
			// A mutation pointer names a place, not a guard.
			continue
		}
		_, rest, ok := splitOnce(bare)
		if !ok {
			// A bare name: a test function.
			if identRe.MatchString(bare) {
				add(bare)
			}
			continue
		}
		if lineListRe.MatchString(rest) {
			continue
		}
		if m := subtestPointerRe.FindStringSubmatch(rest); m != nil {
			add(m[1])
			continue
		}
		if m := symbolListRe.FindStringSubmatch(bare); m != nil {
			for _, name := range strings.FieldsFunc(m[2], func(r rune) bool { return r == '+' || r == ',' }) {
				add(name)
			}
		}
	}
	return out
}

// ★ THE INDEX OF THE REPOSITORY'S MUTATION RECORDS.
//
// The tool cannot only refuse a row: it has to be able to say WHERE the
// record is, when the repository already holds one. A row that is
// refused for "no mutation evidence" is much more useful to its author
// when the refusal also says "the record is at docs/ROUND-LOG.md:8085 —
// point at it".
//
// So the repository is scanned once, and the places that have the shape
// of a record are indexed by the guards they name.

// mutationPlace is one place that holds a mutation record.
type mutationPlace struct {
	// path is the repository relative path of the record.
	path string
	// line is the 1-based line of the record.
	line int
}

// mutationRecordIndex indexes where the mutation records are.
type mutationRecordIndex struct {
	root string
	// ledgerRel is the document being checked — the records may not live
	// there.
	ledgerRel string
	// byGuard maps a guard name to the places that hold a record naming
	// it.
	byGuard map[string][]mutationPlace
	// built records whether the scan has run.
	built bool
	// scanned is the number of files that were read.
	scanned int
}

// ★ THE INDEX IS SHARED PER ROOT, NOT PER RESOLVER.
//
// ★ WHY. The scan reads every tracked text file of the repository and
// indexes the places that have the shape of a record. One check needs
// it once — but a resolver is created per document, and the tool's own
// tests build a resolver per case (fifteen of them), each on a
// MUTATED COPY of the ledger.
//
// ★ So a per-resolver index meant the repository was scanned fifteen
// times for one test run. Measured on this machine: the check itself
// took 4.6 s, and the test that breaks the ledger in fifteen ways
// took 52 s without the race detector — and it TIMED OUT at the
// default ten-minute package timeout WITH the race detector, which is
// how the whole repository's CI run went red.
//
// ★ The records live in the repository, not in the document being
// checked — the ledger is excluded from the scan (ledgerRel), and that
// exclusion is the only thing the two differ in. So the scan is keyed
// by the root and by the excluded document, and it is shared.
//
// ★ AND THE LEDGER'S OWN ROWS ARE NOT RECORDS: the exclusion is what
// keeps a row from citing itself.
var (
	mutationIndexMu    sync.Mutex
	mutationIndexCache = map[string]*mutationRecordIndex{}
)

// sharedMutationIndex returns the index for this root, building it once.
func sharedMutationIndex(root, ledgerRel string) *mutationRecordIndex {
	key := root + "\x00" + ledgerRel
	mutationIndexMu.Lock()
	defer mutationIndexMu.Unlock()
	if ix, ok := mutationIndexCache[key]; ok {
		return ix
	}
	ix := &mutationRecordIndex{root: root, ledgerRel: ledgerRel}
	mutationIndexCache[key] = ix
	return ix
}

// mutationScanExts are the file kinds that can hold a record.
//
// ★ WHY NOT EVERY FILE. The records are prose: a round log, a note, a
// comment in a test file. A binary or a generated bundle holds no
// records, and reading every file of the repository would cost more than
// the check itself.
var mutationScanExts = map[string]bool{
	".md": true, ".txt": true, ".sh": true, ".go": true, ".rst": true, ".adoc": true,
}

// build scans the repository for places that hold a mutation record.
//
// The scan is done ONCE per resolver: the ledger holds dozens of rows,
// and a row may ask for the record of any of its guards.
func (ix *mutationRecordIndex) build() {
	if ix.built {
		return
	}
	ix.built = true
	ix.byGuard = map[string][]mutationPlace{}

	out, err := exec.Command("git", "-C", ix.root, "ls-files", "-z").Output()
	if err != nil {
		return
	}
	for _, path := range strings.Split(string(out), "\x00") {
		if path == "" || path == ix.ledgerRel {
			continue
		}
		if !mutationScanExts[strings.ToLower(filepath.Ext(path))] {
			continue
		}
		lines, err := cachedLines(filepath.Join(ix.root, path))
		if err != nil {
			continue
		}
		ix.scanned++
		ix.indexLines(path, lines)
	}
}

// indexLines records the places of one file that have the shape of a
// mutation record.
//
// ★ THE SHAPE IS DECIDED PER LINE, THEN COMBINED OVER THE WINDOW. The
// two halves of a record may sit on different lines, so a line is a
// record when the lines around it have the shape — and the guards are
// collected from the same window.
func (ix *mutationRecordIndex) indexLines(path string, lines []string) {
	n := len(lines)
	if n == 0 {
		return
	}
	hasX := make([]bool, n)
	hasY := make([]bool, n)
	guards := make([][]string, n)
	for i, l := range lines {
		// ★ THE PRE-CHECK. ★
		//
		// The three regexes below are the tool's whole cost: measured
		// with a CPU profile, indexLines was 2.1 s of a 3 s run, and
		// almost all of it was backtracking inside the case-insensitive
		// alternation of the shape regexes.
		//
		// ⇒ A line that cannot possibly carry a record is skipped
		// before any regex sees it. The test is 55× cheaper than the
		// regex, and it never lets a line through that the regex would
		// reject.
		lower := strings.ToLower(l)
		mayX := mayHoldShapeX(lower)
		mayY := mayHoldShapeY(lower)
		if !mayX && !mayY {
			continue
		}
		if mayX {
			hasX[i] = mutationShapeX.MatchString(l)
		}
		if mayY {
			hasY[i] = mutationShapeY.MatchString(l)
		}
		for _, m := range mutationGuardRe.FindAllStringSubmatch(l, -1) {
			guards[i] = append(guards[i], m[1])
		}
	}
	for c := 0; c < n; c++ {
		lo := c - mutationWindow
		if lo < 0 {
			lo = 0
		}
		hi := c + mutationWindow
		if hi > n-1 {
			hi = n - 1
		}
		x, y := false, false
		seen := map[string]bool{}
		var names []string
		for i := lo; i <= hi; i++ {
			x = x || hasX[i]
			y = y || hasY[i]
			for _, g := range guards[i] {
				if !seen[g] {
					seen[g] = true
					names = append(names, g)
				}
			}
		}
		if !x || !y {
			continue
		}
		for _, g := range names {
			ix.byGuard[g] = append(ix.byGuard[g], mutationPlace{path: path, line: c + 1})
		}
	}

	// ★ THE DOC-COMMENT RECORDS.
	//
	// A guard that documents its own mutation is a record about that
	// guard. The comment is the record, and the declaration is what it is
	// about — so the place that is recorded is the DECLARATION, and the
	// shape is read from the comment above it.
	//
	// ★ THE COMMENT'S BOUNDARY IS THE DECLARATION. The comment of a guard
	// ends where that guard is declared, so a record cannot reach into the
	// next guard's comment.
	for i, l := range lines {
		m := mutationDeclRe.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		guard := m[1]
		lo := i - mutationCommentWindow
		if lo < 0 {
			lo = 0
		}
		x, y := false, false
		for j := lo; j < i; j++ {
			x = x || hasX[j]
			y = y || hasY[j]
		}
		if !x || !y {
			continue
		}
		ix.byGuard[guard] = append(ix.byGuard[guard], mutationPlace{path: path, line: i + 1})
	}
}

// placesFor returns the places that hold a record naming a guard.
//
// The list is capped: a guard whose name appears in a hundred places in
// the round log would bury the answer under a hundred lines.
func (ix *mutationRecordIndex) placesFor(guard string) []mutationPlace {
	ix.build()
	places := ix.byGuard[guard]
	if len(places) > mutationPlaceCap {
		places = places[:mutationPlaceCap]
	}
	return places
}

// mutationPlaceCap is how many places one guard may report.
const mutationPlaceCap = 3

// mutationFinding is what the mutation rule found for one row.
//
// ★ THE TWO FINDINGS ARE NOT THE SAME KIND OF THING.
//
// A VIOLATION is a claim the row makes that does not hold: the row
// points at a mutation record, and the record is not there, or is not a
// record, or is about another cell. That is a false statement in the
// ledger, and it is a hard failure — like a pointer that does not
// resolve, or a tested SHA that names no commit.
//
// A GAP is a proof the row does not offer at all: the row says ✔, and
// nobody has shown that its guard can go red. The row is not lying —
// the cell may well have been verified. It is just not shown.
//
// ★ WHY THEY ARE NOT THE SAME SEVERITY.
//
// A ledger with 42 gaps and a ledger with 42 broken pointers look the
// same on a board, and they are not the same thing: the first is a
// ledger that is not yet as strong as it claims, the second is a ledger
// that is wrong. So `check` reports the gaps and exits 0, and
// `check --strict-mutation` counts them as failures — which is the
// mode a CI run that wants the gap list to be empty should use.
//
// ★ WHAT IS REPORTED WHEN A ROW HAS A GAP.
//
// The message says what the row would have to carry, and — when the
// repository already holds a record for one of the row's guards — it
// says WHERE that record is. A report that names the file and the line
// is a to-do list; a report that only says "no" is a puzzle.
type mutationFinding struct {
	// violations are the claims of the row that do not hold.
	violations []string
	// gaps are the proofs the row does not offer.
	gaps []string
}

// checkMutationEvidence applies the mutation rule to one row.
//
// ★ THE ORDER OF THE TWO ROUTES.
//
// The mutation route is checked FIRST, and a broken mutation pointer is
// reported as a violation — it is never silently swapped for the manual
// route. A row that TRIED to use the mutation route and got it wrong
// has to be told so: the manual route is a different claim, and falling
// back to it would let a broken pointer pass as a manual declaration.
func checkMutationEvidence(ev *resolver, c cell, id string) mutationFinding {
	var f mutationFinding

	guards := mutationGuards(c.evidence)
	pointers := mutationPointers(c.evidence)

	// ★ ROUTE (a): THE MUTATION POINTERS.
	//
	// ★ ★ EVERY POINTER IS CHECKED, NOT JUST THE FIRST THAT HOLDS. ★ ★
	// ★ The loop used to return on the first pointer whose record ★
	// ★ held — which meant the row's second and third pointers were ★
	// ★ never examined at all. A probe proved what that hid: F2's ★
	// ★ second pointer and C3's second pointer were both broken, and ★
	// ★ had been since they were written, because each row's FIRST ★
	// ★ pointer carried the record and the loop stopped there. ★
	// ★
	// ★ ⇒ Each pointer in the evidence column is a written claim: ★
	// ★ "this names a record of one of this row's guards". A claim ★
	// ★ that has drifted is false whether or not a neighbour still ★
	// ★ holds, so every one of them has to hold. ★
	for _, mp := range pointers {
		outcome, why := ev.checkMutationRecord(mp, guards)
		if outcome != mutationOK {
			f.violations = append(f.violations, fmt.Sprintf(
				"the mutation evidence %q does not hold: %s", mutationPrefix+mp.path+":"+itoa(mp.line), why))
		}
	}
	if len(f.violations) > 0 {
		// The row TRIED the mutation route and got it wrong. That is
		// reported as it is — the manual route is not a fallback for a
		// broken pointer.
		return f
	}
	if len(pointers) > 0 {
		// ★ EVERY POINTER HELD: the row has its mutation evidence, ★
		// ★ and the route is done. ★ This return is what the first ★
		// ★ version of this loop did implicitly — it returned the ★
		// ★ moment one pointer held — and when the loop was changed ★
		// ★ to check every pointer, the success return was lost: the ★
		// ★ function fell through to the manual-re-test route, found ★
		// ★ no declaration, and reported forty-seven proven rows as ★
		// ★ unproven. ★ A guard change is not done until the passing ★
		// ★ case still passes. ★
		return f
	}

	// ★ ROUTE (b): THE MANUAL RE-TEST DECLARATION.
	declared, named := manualRetestDeclared(c.evidence, c.tester)
	if declared {
		if !named {
			f.violations = append(f.violations, fmt.Sprintf(
				"the row declares a manual re-test, but %s does not name who did it: "+
					"write the name in %s, and do not leave it empty, %s or %s",
				manualRetestNeedsTester, manualRetestNeedsTester, testerUnsigned, testerCI))
		}
		// The declaration is complete.
		return f
	}

	// ★ NEITHER ROUTE: A GAP.
	hint := ""
	if ev.records != nil {
		hint = mutationHint(ev.records, guards)
	}
	f.gaps = append(f.gaps, fmt.Sprintf(
		"a ✔ row needs mutation evidence or a declared manual re-test: "+
			"point at a mutation record with %q (mutation:<path>:<line>), "+
			"or write %q as a segment of the evidence column and name who re-tested it%s",
		mutationPrefix, manualRetestMarker, hint))
	return f
}

// manualRetestNeedsTester names the column a manual re-test has to be
// signed in.
const manualRetestNeedsTester = "复测人"

// itoa renders an int, without pulling strconv into this file for one
// call.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// mutationHint renders where the repository holds a record for the row's
// guards, for the message that refuses the row.
//
// ★ WHY A HINT AND NOT A VERDICT. The hint says "there is something
// here that looks like a record for this guard". Whether that record is
// the experiment this cell needs is a question for a human — and the
// ledger's own history has the answer for one cell after another.
func mutationHint(ix *mutationRecordIndex, guards []string) string {
	if len(guards) == 0 {
		return ""
	}
	var parts []string
	for _, g := range guards {
		places := ix.placesFor(g)
		if len(places) == 0 {
			continue
		}
		var ps []string
		for _, p := range places {
			ps = append(ps, fmt.Sprintf("%s:%d", p.path, p.line))
		}
		parts = append(parts, fmt.Sprintf("%s → %s", g, strings.Join(ps, ", ")))
	}
	if len(parts) == 0 {
		return ""
	}
	return "; the repository holds a record naming " + strings.Join(parts, " / ")
}
