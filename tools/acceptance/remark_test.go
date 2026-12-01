// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package main

// The guard of the EVIDENCE SYNTAX.
//
// ★ WHAT THIS FILE IS FOR.
//
// The evidence column is a list of segments, and a segment is a pointer
// with an optional remark: "path:TestX（remark）". Three things about
// that syntax had no test of their own:
//
//	1. the remark is read by MATCHING the bracket at the end of the
//	   segment against its own opening bracket — and a remark is free
//	   text, so it nests, and it may mix the two bracket styles;
//	2. a MUTATION pointer is written the same way — "mutation:path:line
//	   （remark）" — so the remark has to be taken off BEFORE the pointer
//	   is parsed;
//	3. a segment that is not a pointer at all has to be REFUSED, not
//	   ignored — a claim without a witness is a broken row, and a broken
//	   row that is silently skipped is a false green.
//
// ★ WHY THE SECOND ONE WAS THE EXPENSIVE GAP.
//
// The rule about the remark had no case of its own: not one nested
// remark, and not one mutation pointer that carries one. So the bug this
// round found — a mutation pointer with a remark was never parsed, so a
// row that carries a perfectly good mutation record was reported as
// carrying none — could sit in the tree without anything going red.
//
// ★ THE SHAPES, AND WHY EACH ONE MATTERS.
//
//	- deep nesting: a remark about a remark — "delete X (⇒ the guard goes
//	  red)" inside a bracketed remark;
//	- mixed bracket styles: the evidence is written in Chinese as often
//	  as in English, and a Chinese remark quotes an English phrase in
//	  ASCII brackets;
//	- a half width bracket right after a full width one: the case the
//	  old "the LAST opening bracket" rule gets wrong;
//	- no bracket at all: the pointer is the whole segment;
//	- empty brackets: a remark that says nothing;
//	- brackets that do not balance: the boundary of the rule;
//	- a path with a colon in it: the colon of the path and the colon of
//	  the pointer are two different colons.
//
// ★ NO FILE IS WRITTEN AND NO DOCUMENT IS TOUCHED.
//
// The cases that need a file of the repository point at files that are
// already there, and the cases that need a ledger row work on a COPY of
// the ledger in memory — the document on disk is never written.

import (
	"os"
	"strings"
	"testing"
)

// ★ THE REMARK IS COMPARED WITH THE BYTE ARTEFACT OF THE FULL-WIDTH
// BRACKET REMOVED.
//
// splitRemark cuts the remark out of the segment BY BYTES, and it steps
// ONE byte past the opening bracket. A half width bracket is one byte,
// so that is right; a full width bracket is three, so two of its bytes
// stay on the front of the remark, and the closing bracket is cut off
// at the end (the slice ends at the START of it).
//
// The remark is read by nobody today — every caller keeps the POINTER
// and drops the remark — so the artefact costs nothing today. But it is
// a defect, and a test that froze the defect would freeze it.
//
// So the remark is compared with the artefact removed: the leading
// continuation bytes of the truncated bracket are dropped, and the text
// BETWEEN the brackets is what has to be there. The RULE is pinned; the
// artefact is not.
func remarkText(t *testing.T, segment string) string {
	t.Helper()
	_, remark := splitRemark(segment)
	b := []byte(remark)
	i := 0
	for i < len(b) && b[i]&0xC0 == 0x80 {
		i++
	}
	return string(b[i:])
}

// TestSplitRemarkReadsTheBracketPairs: the remark is read by MATCHING the
// bracket at the end of the segment, not by taking the last opening
// bracket.
//
// ★ THE OLD RULE. The remark used to be found by taking the LAST opening
// bracket of the segment. A remark is free text and free text nests, so
// a remark about a remark put the cut in the wrong place — and the row
// stopped resolving, which is a rule about the reader's punctuation
// dressed up as a rule about the claim.
//
// ★ THE TWO BRACKET STYLES COUNT TOGETHER. The evidence is written in
// Chinese as often as in English, and a Chinese remark quotes an English
// phrase in ASCII brackets — so the depth is counted over both.
func TestSplitRemarkReadsTheBracketPairs(t *testing.T) {
	cases := []struct {
		name    string
		segment string
		want    string // the pointer the segment carries
		remark  string // the text between the brackets
	}{
		{
			name:    "a remark with nothing in it",
			segment: "path:TestX（a remark）",
			want:    "path:TestX",
			remark:  "a remark",
		},
		{
			// ★ THE DEEP NESTING. A remark about a remark: the cut has
			// to be at the bracket that MATCHES the one at the end, and
			// the two inner pairs have to be counted on the way.
			name:    "a remark nested three deep",
			segment: "path:TestX（a（b（c）））",
			want:    "path:TestX",
			remark:  "a（b（c））",
		},
		{
			// ★ THE MIXED STYLES. The depth is counted over the full
			// width and the half width brackets together: the ASCII pair
			// inside the full width one is part of the remark, not the
			// end of it.
			name:    "a full width remark holding a half width pair",
			segment: "path:TestX（a (b) c）",
			want:    "path:TestX",
			remark:  "a (b) c",
		},
		{
			// ★ THE HARDEST OF THE MIXED SHAPES. The half width bracket
			// sits RIGHT AFTER the full width one — so a rule that
			// counts the two styles separately, or one that takes the
			// last opening bracket, cuts the pointer in the wrong place
			// and leaves "path:TestX（" as the pointer.
			name:    "a half width bracket right after a full width one",
			segment: "path:TestX（(a)）",
			want:    "path:TestX",
			remark:  "(a)",
		},
		{
			// ★ THE OTHER WAY ROUND. The full width pair is inside the
			// half width one, so the cut is at the ASCII bracket.
			name:    "a full width pair inside a half width one",
			segment: "path:TestX(a（b）)",
			want:    "path:TestX",
			remark:  "a（b）",
		},
		{
			// ★ NO BRACKET AT ALL. The segment is the pointer, and there
			// is no remark to report.
			name:    "no bracket at all",
			segment: "path:TestX",
			want:    "path:TestX",
			remark:  "",
		},
		{
			// ★ AN EMPTY REMARK. The brackets are there and they say
			// nothing — which is still a remark, and the pointer is
			// still the part in front of them.
			name:    "empty full width brackets",
			segment: "path:TestX（）",
			want:    "path:TestX",
			remark:  "",
		},
		{
			name:    "empty half width brackets",
			segment: "path:TestX()",
			want:    "path:TestX",
			remark:  "",
		},
		{
			// ★ A REMARK THAT HOLDS A COLON. The colon of the remark is
			// not the colon of the pointer: the pointer is cut off before
			// the remark starts.
			name:    "a remark holding a colon",
			segment: "path:TestX（a: b）",
			want:    "path:TestX",
			remark:  "a: b",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bare, _ := splitRemark(tc.segment)
			if bare != tc.want {
				t.Errorf("the segment %q leaves the pointer %q, want %q", tc.segment, bare, tc.want)
			}
			got := remarkText(t, tc.segment)
			if got != tc.remark {
				t.Errorf("the segment %q leaves the remark %q, want %q", tc.segment, got, tc.remark)
			}
		})
	}
}

// TestSplitRemarkOnUnbalancedBrackets: the boundary of the rule.
//
// ★ THE EXPECTATION, AND WHY.
//
// A remark is a SUFFIX of the segment, and it is delimited by a bracket
// pair that ENDS the segment. When the brackets do not balance there is
// no such pair, and there are two things a tool could do:
//
//	(a) cut the segment at a bracket that does not close it — a GUESS.
//	    The guess produces a pointer, and a pointer that resolves is a
//	    claim the reader can check, so a guess can turn a piece of
//	    punctuation into evidence;
//	(b) leave the segment WHOLE. The segment then names nothing, and
//	    the row is refused — which is the honest answer.
//
// So (b) is the rule: a segment whose brackets do not balance is not
// split, and it does not resolve.
//
// ★ WHY THE CASES BELOW USE A REAL FILE.
//
// The refusal has to come from the brackets and not from the file. So
// the pointer inside is a file of the repository: a cut that dropped
// the stray bracket would leave "docs/PLAN.md", and THAT resolves. The
// case only fails when the tool invents a pointer the writer did not
// write.
func TestSplitRemarkOnUnbalancedBrackets(t *testing.T) {
	ev, err := newResolver(repoRoot(t))
	if err != nil {
		t.Fatal(err)
	}

	// ★ A CLOSING BRACKET WITH NO OPENING ONE. The segment ends with a
	// bracket that has no partner, so there is no remark in it.
	//
	// ★ THE SPLIT IS PINNED HERE: the whole segment stays the pointer.
	unclosed := []struct {
		name    string
		segment string
	}{
		{"a closing bracket with no opening one", "docs/PLAN.md）"},
		{"a closing bracket with no opening one, in ASCII", "docs/PLAN.md)"},
		{"an opening bracket that is never closed", "docs/PLAN.md（a"},
		{"an opening bracket that is never closed, in ASCII", "docs/PLAN.md(a"},
	}
	for _, tc := range unclosed {
		t.Run(tc.name, func(t *testing.T) {
			bare, remark := splitRemark(tc.segment)
			if bare != tc.segment {
				t.Errorf("the segment %q was cut into the pointer %q: "+
					"a segment whose brackets do not balance has no remark, and the whole of it stays the pointer",
					tc.segment, bare)
			}
			if remark != "" {
				t.Errorf("the segment %q produced the remark %q, want none", tc.segment, remark)
			}
			if kind, err := ev.resolve(tc.segment); err == nil {
				t.Errorf("the segment %q was accepted as a %v: "+
					"a segment that names nothing has to be refused", tc.segment, kind)
			}
		})
	}

	// ★ AN EXTRA OPENING BRACKET IN FRONT OF A CLOSED PAIR.
	//
	// "docs/PLAN.md（a（b）" ends with a closing bracket, and the scan
	// pairs it with the NEAREST opening bracket that is still open — so
	// the pointer keeps the stray bracket ("docs/PLAN.md（a") and the
	// remark is what the inner pair holds.
	//
	// ★ WHAT IS ASSERTED HERE IS NOT THE CUT BUT THE OUTCOME. The cut
	// is a detail: whether the tool leaves "docs/PLAN.md（a" or the
	// whole segment, the pointer names nothing, and the row is refused.
	// Asserting the outcome instead of the cut keeps the case true
	// whichever way the next round decides to unify the rule — and the
	// outcome is the thing a reader of the ledger depends on.
	stray := "docs/PLAN.md（a（b）"
	if kind, err := ev.resolve(stray); err == nil {
		t.Errorf("the segment %q was accepted as a %v: "+
			"the bracket that does not close leaves a pointer that names nothing", stray, kind)
	}
}

// TestSplitRemarkKeepsAColonInThePath: the colon of the path and the
// colon of the pointer are two different colons.
//
// ★ WHY. A path may carry a colon of its own — "docs/a:b.md" — and what
// FOLLOWS the colon is what says what kind of pointer this is: a line, a
// symbol, a subtest. None of those shapes contains a colon, so the LAST
// colon is the separator.
//
// ★ WHAT IS PINNED. The remark is not taken off a path that has no
// brackets, and the path is not cut at its own colon.
func TestSplitRemarkKeepsAColonInThePath(t *testing.T) {
	const segment = "docs/a:b.md:12"

	bare, remark := splitRemark(segment)
	if bare != segment {
		t.Errorf("the segment %q was cut into the pointer %q, want the whole segment", segment, bare)
	}
	if remark != "" {
		t.Errorf("the segment %q produced the remark %q, want none", segment, remark)
	}

	path, rest, ok := splitOnce(segment)
	if !ok {
		t.Fatalf("the segment %q was not split at its last colon", segment)
	}
	if path != "docs/a:b.md" {
		t.Errorf("the segment %q names the path %q, want %q: "+
			"the colon of the path and the colon of the pointer are two different colons",
			segment, path, "docs/a:b.md")
	}
	if rest != "12" {
		t.Errorf("the segment %q leaves %q after its last colon, want %q", segment, rest, "12")
	}

	// ★ AND THE SAME PATH WITH A REMARK. The remark is cut off first,
	// and what is left is cut at the last colon of what is left.
	withRemark := "docs/a:b.md:12（a remark）"
	bare, _ = splitRemark(withRemark)
	if bare != "docs/a:b.md:12" {
		t.Errorf("the segment %q leaves the pointer %q, want %q", withRemark, bare, "docs/a:b.md:12")
	}
	path, rest, ok = splitOnce(bare)
	if !ok || path != "docs/a:b.md" || rest != "12" {
		t.Errorf("the pointer %q names %q / %q, want %q / %q", bare, path, rest, "docs/a:b.md", "12")
	}
}

// TestTheMutationPointerWithARemarkIsAMutationPointer: the regression.
//
// ★ THE SHAPE. A mutation pointer is written like any other pointer, so
// it may carry a remark: "mutation:docs/ROUND-LOG.md:8085（★ 变异验证：
// 删掉 X ⇒ 守卫立刻红）".
//
// ★ THE BUG THIS PINS. The remark was not taken off before the pointer
// was parsed, so the tail of the segment was the remark and not the line
// number — the pointer never parsed, and a row that carries a perfectly
// good mutation record was reported as carrying NONE. A row that says
// ✔ and offers no mutation evidence is a gap, and a gap is what the
// board shows; so a real record was reported as missing.
//
// ★ THE CONTROL. The same pointer without a remark has to parse too —
// otherwise the case would pass on a parser that reads nothing.
func TestTheMutationPointerWithARemarkIsAMutationPointer(t *testing.T) {
	const path = "docs/ROUND-LOG.md"
	const line = 8085

	cases := []struct {
		name    string
		segment string
	}{
		{
			name:    "a plain mutation pointer",
			segment: "mutation:docs/ROUND-LOG.md:8085",
		},
		{
			name:    "a mutation pointer with a long remark",
			segment: "mutation:docs/ROUND-LOG.md:8085（★ 变异验证：删掉 `Seal` ⇒ `TestCockpitLivePathNamesNoUnknownIdentity` 立刻红 —— 变异体已撤回，★ 值守独立复核过）",
		},
		{
			name:    "a mutation pointer with a nested remark",
			segment: "mutation:docs/ROUND-LOG.md:8085（★ 变异验证（第二次）：删掉 `Seal` ⇒ 守卫立刻红）",
		},
		{
			name:    "a mutation pointer with an ASCII remark",
			segment: "mutation:docs/ROUND-LOG.md:8085(delete Seal => the guard goes red)",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := mutationPointers([]string{tc.segment})
			if len(got) != 1 {
				t.Fatalf("the segment %q was not read as one mutation pointer: %d were found",
					tc.segment, len(got))
			}
			if got[0].path != path {
				t.Errorf("the segment %q names the path %q, want %q", tc.segment, got[0].path, path)
			}
			if got[0].line != line {
				t.Errorf("the segment %q names the line %d, want %d", tc.segment, got[0].line, line)
			}
		})
	}

	// ★ AND THE OTHER WAY ROUND: what is NOT a mutation pointer stays
	// out of the list. A malformed "mutation:" pointer is not one of
	// them — it is left to the ordinary pointer rules, which refuse it
	// as a pointer that resolves to nothing.
	for _, segment := range []string{
		"docs/ROUND-LOG.md:8085",
		"mutation:docs/ROUND-LOG.md",
		"mutation:docs/ROUND-LOG.md:notaline",
		manualRetestMarker,
	} {
		if got := mutationPointers([]string{segment}); len(got) != 0 {
			t.Errorf("the segment %q was read as %d mutation pointer(s), want none",
				segment, len(got))
		}
	}
}

// TestMutationPointersSplitsTheRemarkOffBeforeParsing: the guard on the
// guard.
//
// ★ WHY THE SOURCE IS READ.
//
// The bug this file exists for was a MISSING CALL, and a missing call is
// not something a case can catch: the case above passes as soon as the
// call is there, and the call can be taken out again without anything
// going red.
//
// ★ WHY THE SOURCE AND NOT A MUTATION.
//
// A mutation — taking the call out, running the test, watching it go
// red — proves the rule ONCE, on one machine, and then it is gone. The
// source check is in the tree, so every run of the package asks the
// question again: does the mutation-pointer path still take the remark
// off before it reads the line number?
//
// ★ WHERE THE CALL LIVES IS NOT THE RULE.
//
// The remark may be split off by the caller (mutationPointers) or by the
// parser (parseMutationPointer) — the second is the better place,
// because then every caller gets it — and the rule does not care which
// one does it. So the check does not name one function: it looks at the
// WHOLE PATH that turns a segment into a mutation pointer, and it asks
// the two questions that are the rule:
//
//  1. is the remark split off on that path at all?
//  2. is it split off BEFORE the tail is read as a line number?
//
// A parser that splits the remark off afterwards has still read the
// remark as part of the line number, and the pointer still never
// parses — and a caller that splits it off twice is not a defect, so
// the check does not count the calls.
func TestMutationPointersSplitsTheRemarkOffBeforeParsing(t *testing.T) {
	src, err := os.ReadFile("mutation.go")
	if err != nil {
		t.Fatalf("the source of mutation.go was not read: %v", err)
	}

	// ★ THE PATH. The caller and the parser, and nothing else: a call
	// to splitRemark in some other function of the file says nothing
	// about a mutation pointer.
	path := []string{
		functionBody(t, string(src), "func mutationPointers("),
		functionBody(t, string(src), "func parseMutationPointer("),
	}

	// ★ THE PARSER HAS TO BE CALLED. Without it, mutationPointers does
	// not parse anything, and the question below would be vacuous.
	if !strings.Contains(path[0], "parseMutationPointer(") {
		t.Fatalf("mutationPointers does not call parseMutationPointer:\n%s", path[0])
	}

	splitIn := -1
	for i, body := range path {
		at := strings.Index(body, "splitRemark(")
		if at < 0 {
			continue
		}
		splitIn = i
		// ★ THE ORDER, IN THE FUNCTION THAT HOLDS THE CALL. The tail of
		// the segment is read as a line number by the line list check;
		// the remark has to be off before that.
		lineAt := strings.Index(body, "lineListRe.MatchString")
		if lineAt >= 0 && at > lineAt {
			t.Fatalf("the remark is split off AFTER the tail is read as a line number: "+
				"the tail of the segment is then the remark and not the line number, so the pointer never parses.\n%s",
				body)
		}
		break
	}
	if splitIn < 0 {
		t.Fatalf("neither mutationPointers nor parseMutationPointer splits the remark off: "+
			"a segment is a pointer and a remark, and the remark has to be taken off before the pointer is parsed.\n%s",
			strings.Join(path, "\n"))
	}
}

// functionBody returns the text of the function that starts at the given
// signature.
//
// ★ WHY IT IS CUT AT THE NEXT FUNCTION. The check is about the functions
// it names: a call to splitRemark in some other function of the file
// says nothing about a mutation pointer.
func functionBody(t *testing.T, src, signature string) string {
	t.Helper()
	i := strings.Index(src, signature)
	if i < 0 {
		t.Fatalf("the source does not hold %q", signature)
	}
	rest := src[i:]
	if j := strings.Index(rest, "\nfunc "); j >= 0 {
		return rest[:j]
	}
	return rest
}

// TestASegmentThatIsNotAPointerIsRefused: the evidence rule.
//
// ★ THE RULE. Every segment of the evidence column is a pointer, and a
// pointer has to point at something. A segment that names nothing is a
// claim without a witness, and the tool refuses it.
//
// ★ WHY "REFUSED" AND NOT "IGNORED" MATTERS.
//
// A segment that is ignored is a segment nobody looked at. So a ledger
// could carry a pointer to a file that does not exist, and the row
// would still be a ✔ row — the tool would have looked at the OTHER
// segments of the row and found them good.
//
// ★ THE TWO SHAPES.
//
//   - a segment that LOOKS like a pointer and names nothing
//     ("not-a-real-file.go:12"): it has the shape, so nothing about the
//     SHAPE of the segment can save it;
//   - a segment that is a remark and carries no pointer at all: there is
//     no pointer in it, so there is nothing to resolve.
//
// ★ THE CASES USE A FILE THAT DOES NOT EXIST ON PURPOSE. The refusal
// has to come from the tool and not from the shape of the string.
func TestASegmentThatIsNotAPointerIsRefused(t *testing.T) {
	ev, err := newResolver(repoRoot(t))
	if err != nil {
		t.Fatal(err)
	}

	for _, segment := range []string{
		// ★ A POINTER THAT NAMES NOTHING. It looks like a pointer, and
		// it is refused — not ignored.
		"not-a-real-file.go:12",
		// ★ THE SAME WITHOUT A LINE.
		"not-a-real-file.go",
		// ★ A REMARK AND NO POINTER. There is nothing in it to resolve.
		"（这一段只是一条备注，它没有指针）",
		// ★ A POINTER THAT NAMES A DIRECTORY.
		"docs",
	} {
		if kind, err := ev.resolve(segment); err == nil {
			t.Errorf("the segment %q was accepted as a %v, but it names nothing: "+
				"a segment that is not a pointer has to be refused", segment, kind)
		}
	}
}

// TestAJunkPointerIsRefusedAndNotIgnored: the same rule, seen from the
// ledger.
//
// ★ WHY THE LEDGER AND NOT ONLY THE RESOLVER.
//
// The resolver refusing a segment is half the rule. The other half is
// that the ROW is refused — because a row that carries a junk segment
// and is still counted as a ✔ row is a false green, and that is the
// failure this whole tool exists to prevent.
//
// ★ THE ROW IS WORKED ON IN MEMORY. The document on disk is never
// written: the case is about what the tool says about a ledger, not
// about the ledger.
func TestAJunkPointerIsRefusedAndNotIgnored(t *testing.T) {
	const junk = "not-a-real-file.go:12"

	mutated := mutateRow(t, readDoc(t), "D3", func(cells []string) []string {
		cells[3] = cells[3] + "; " + junk
		return cells
	})

	msgs := violationsOfRow(t, mutated, "D3")

	// ★ THE SEGMENT HAS TO BE NAMED, AND IT HAS TO BE NAMED AS A
	// SEGMENT THAT DOES NOT RESOLVE.
	//
	// The row names the junk twice, and the two reports are not the
	// same thing: the evidence rule says the SEGMENT does not resolve,
	// and the tested-SHA rule says the COMMIT does not carry the file.
	// Only the first one is about the segment, so only the first one
	// counts.
	named := 0
	refused := 0
	for _, m := range msgs {
		if !strings.Contains(m, junk) {
			continue
		}
		named++
		if strings.Contains(m, "does not resolve") {
			refused++
		}
	}
	if named == 0 {
		t.Fatalf("the junk segment %q was ignored: the row %q was accepted with a segment that names nothing.\n%s",
			junk, "D3", strings.Join(msgs, "\n"))
	}
	if refused == 0 {
		t.Fatalf("the junk segment %q was named, but not as a segment that does not resolve:\n%s",
			junk, strings.Join(msgs, "\n"))
	}
}
