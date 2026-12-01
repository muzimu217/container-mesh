// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package main

// The content of a line pointer: does the line the ledger points at talk
// about the cell the row is about?
//
// ★ THE HOLE. A pointer of the shape "path:1437" used to be checked for
// ONE thing only: that the file exists and has at least 1437 lines. So a
// row could point at line 1437 of a document, and that line could be about
// something else entirely — the check could not tell. The ledger could
// claim "the evidence is at docs/ROUND-LOG.md:1437" and point at a line
// about a release tag.
//
// ★ THE RULE. The pointed line has to be NEAR a line that mentions the
// cell — near meaning "within the same window". Two signals count:
//
//	1. the cell id itself ("F10") appears within the window;
//	2. a TOPIC TERM of the cell — a word from the cell's own row of the
//	   method tables, or from the row's own note — appears within the
//	   window, AND that term is RARE in the pointed file.
//
// ★ WHY THE SECOND SIGNAL NEEDS THE RARITY FILTER. Without it the rule
// is worthless: "mesh" and "ping" occur in hundreds of lines of
// docs/ROUND-LOG.md, so a window that contains one of them says nothing
// about which cell the pointer is about. A term that occurs in a handful
// of lines of the file — "tcpdump", "reboot", "逐字节相" — is a term that
// marks a PLACE in that file, and a window that contains it is a window
// about that place.
//
// ★ THE KNOWN LIMITS, WRITTEN DOWN.
//
//	- A pointer to a file that is ABOUT several cells passes if it is
//	  near any of them. The rule cannot tell "this line is about F10" from
//	  "this line is about F8" — it only asks "is this line about one of
//	  the cells this row is about".
//	- A cell whose topic terms are all COMMON in the pointed file (a cell
//	  whose vocabulary is "mesh", "ping", "test") has no rare term, and
//	  only the cell id can carry it. Such a row needs its pointer to be
//	  near a mention of the cell id.
//	- The rule reads the WORKING TREE, not the commit the row names. A
//	  document that is edited afterwards moves the line the pointer
//	  names — the rule then reports what it finds at that line number
//	  today. That is the honest answer: the pointer is a claim about the
//	  document as it is now.
//	- A window is a window, not a section. A pointer that names a line
//	  one line away from a matching line passes, even when the pointer
//	  itself was meant for a different fact in the same neighbourhood.

import (
	"regexp"
	"strings"
)

// anchorWindow is how many lines around the pointed line are searched.
//
// ★ WHY 25. The real ledger's own pointers are neighbourhood pointers:
// the F8 row points at docs/DEV-KPI.md:319, and the line that says
// "reboot" is line 318 — one line away. The window has to be wide enough
// for a pointer that names the paragraph a fact sits in, and narrow
// enough that a pointer at the top of a long document is not accepted
// because the document mentions the cell somewhere.
const anchorWindow = 25

// anchorRareDivisor is the divisor of the "rare in this file" threshold.
//
// A term is rare when it occurs in at most 1/anchorRareDivisor of the
// file's lines, and never in more than anchorRareMax lines. A file of
// 8000 lines then allows a term up to 40 times; a file of 400 lines
// allows 8.
//
// ★ THE FLOOR MATTERS. A SHORT DOCUMENT has few lines, so a proportional
// threshold alone would reject every term in it — docs/PLAN.md holds
// "reboot" 7 times in 430 lines, and a threshold of 430/200 would be 2,
// so "reboot" would not count as rare and the F8 row's pointer at
// docs/PLAN.md would be refused for the wrong reason. The threshold is
// therefore the LARGER of the proportional bound and a floor of 8: a
// term that occurs up to 8 times in a document marks a place in it.
const (
	anchorRareDivisor = 200
	anchorRareMax     = 40
	anchorRareFloor   = 8
)

// anchorStopWords are the words that say nothing about a cell.
//
// They are the glue of the documents: "the", "must", "test", "file". A
// window that contains one of them is not about anything.
var anchorStopWords = map[string]bool{
	"the": true, "and": true, "for": true, "with": true, "that": true,
	"this": true, "from": true, "must": true, "have": true, "name": true,
	"file": true, "line": true, "case": true, "only": true, "also": true,
	"same": true, "used": true, "user": true, "when": true, "then": true,
	"than": true, "they": true, "them": true, "here": true, "both": true,
	"each": true, "some": true, "more": true, "most": true, "much": true,
	"many": true, "make": true, "made": true, "uses": true, "http": true,
	"https": true, "real": true, "once": true, "time": true, "part": true,
	"kind": true, "sort": true, "type": true, "test": true, "tests": true,
	"docs": true, "code": true, "data": true, "path": true, "row": true,
	"cell": true, "mark": true, "note": true, "sha": true, "git": true,
	"commit": true, "done": true, "does": true, "true": true, "false": true,
	"none": true, "want": true, "need": true, "needs": true,
	"without": true, "into": true, "over": true, "under": true, "about": true,
	"after": true, "before": true, "first": true, "last": true, "next": true,
	"prev": true, "list": true, "table": true, "section": true, "page": true,
	"new": true, "old": true, "now": true, "not": true, "out": true, "its": true,
}

// anchorFileRefRe matches a file reference inside a text: "docs/PLAN.md",
// "internal/cli/mesh_test.go". A file name says which FILE a fact is
// about, not what the fact is, so it is not a topic term.
var anchorFileRefRe = regexp.MustCompile(`[\w./-]*\.(?:md|go|sh|html|yml|yaml|json|txt|service|conf)\b`)

// anchorCJKRe matches a run of Chinese text.
//
// The class is written with the literal characters: Go's regexp package
// does not understand the \u escape.
var anchorCJKRe = regexp.MustCompile(`[一-鿿㐀-䶿豈-﫿]+`)

// anchorCJKGram is the length of the Chinese n-gram the rule looks for.
//
// Chinese has no spaces, so a word cannot be cut out by whitespace. A
// four-character gram is the smallest unit that is specific enough:
// "端到端加" names the thing, while "的" and "了" name nothing.
const anchorCJKGram = 4

// anchorTopics returns the topic terms of a cell: the words of its own
// row of the method tables, plus the words of the ledger row's own note.
//
// The cell id is NOT a topic term — it is checked separately, because it
// is a different kind of signal (it names the cell outright rather than
// describing what the cell is about).
func anchorTopics(criteria, note string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		out = append(out, s)
	}

	text := anchorFileRefRe.ReplaceAllString(criteria+" "+note, " ")
	for _, w := range regexp.MustCompile(`[A-Za-z0-9][A-Za-z0-9_]{3,}`).FindAllString(text, -1) {
		lw := strings.ToLower(w)
		if len(lw) < 4 || anchorStopWords[lw] {
			continue
		}
		add(lw)
	}
	for _, run := range anchorCJKRe.FindAllString(text, -1) {
		// ★ THE GRAM IS CUT ON RUNES, NOT ON BYTES. A Chinese character
		// is three bytes, so cutting four bytes out of a run lands in
		// the middle of a character and yields a term that is not a
		// word — and a term that matches nothing, or matches by
		// accident. The gram is four CHARACTERS.
		runes := []rune(run)
		for i := 0; i+anchorCJKGram <= len(runes); i++ {
			add(string(runes[i : i+anchorCJKGram]))
		}
	}
	return out
}

// anchorCellIDRe matches a mention of a cell id: "F10", but not "F100".
//
// ★ THE PATTERN IS BUILT BY HAND, not with a regular expression: Go's
// regexp package has no lookaround, and the boundary matters — "F10" has
// to be a cell id, not the tail of "XF10" or the head of "F100".
func anchorCellIDRe(cellID string) *regexp.Regexp {
	return regexp.MustCompile(`(^|[^A-Za-z0-9])` + regexp.QuoteMeta(strings.ToUpper(cellID)) + `([^0-9]|$)`)
}

// anchorHit is what the content check found for one pointer.
type anchorHit struct {
	// ok reports whether the pointed line is near a line that mentions the
	// cell.
	ok bool
	// why names the signal that carried it, for the message.
	why string
}

// checkAnchor reports whether the line a pointer names is about the cell
// the row is about.
//
// The check is made against the file as it is in the working tree.
func checkAnchor(path, cellID, criteria, note string, lines []string, lineNo int) anchorHit {
	if lineNo < 1 || lineNo > len(lines) {
		// The resolver has already reported a line that does not exist.
		return anchorHit{ok: true}
	}
	lo := lineNo - anchorWindow
	if lo < 1 {
		lo = 1
	}
	hi := lineNo + anchorWindow
	if hi > len(lines) {
		hi = len(lines)
	}
	window := strings.Join(lines[lo-1:hi], "\n")

	// Signal 1: the cell id itself.
	if anchorCellIDRe(cellID).MatchString(window) {
		return anchorHit{ok: true, why: "the window mentions " + cellID}
	}

	// Signal 2: a topic term of the cell, rare in this file.
	topics := anchorTopics(criteria, note)
	if len(topics) == 0 {
		// The cell has no usable vocabulary: there is nothing to check
		// against, so the pointer is not refused for want of a signal.
		return anchorHit{ok: true, why: "the cell has no topic terms to check against"}
	}
	rareMax := len(lines) / anchorRareDivisor
	if rareMax > anchorRareMax {
		rareMax = anchorRareMax
	}
	if rareMax < anchorRareFloor {
		rareMax = anchorRareFloor
	}
	for _, t := range topics {
		if anchorTermCount(lines, t) > rareMax {
			continue
		}
		if strings.Contains(window, t) {
			return anchorHit{ok: true, why: "the window mentions " + quoteTerm(t)}
		}
	}
	return anchorHit{ok: false}
}

// quoteTerm renders a topic term for a message.
func quoteTerm(t string) string {
	if len(t) > 12 {
		return fmtQuote(t[:12]) + "…"
	}
	return fmtQuote(t)
}

// fmtQuote quotes a string for a message.
func fmtQuote(s string) string {
	return "\"" + s + "\""
}

// anchorTermCount counts the lines of the file that contain the term.
//
// A Chinese term is counted by plain containment; an ASCII term is
// counted as a whole word, so "link" does not match "linked". Go's regexp
// package has no lookaround, so the word boundary is written out.
func anchorTermCount(lines []string, term string) int {
	n := 0
	if isASCIIWord(term) {
		for _, l := range lines {
			if containsWord(l, term) {
				n++
			}
		}
		return n
	}
	for _, l := range lines {
		if strings.Contains(l, term) {
			n++
		}
	}
	return n
}

// containsWord reports whether the line holds the term as a whole word.
//
// The word characters around the term must not be letters or digits, so
// "link" does not match "linked" and "reboot" does not match "rebootx".
//
// ★ THE TERM IS LOCATED, NOT GUESSED AT. ★
//
// The obvious implementation tests every position of the line and
// compares the bytes there — one slice comparison per position. The
// term is located once with strings.Index, and only the positions where
// it actually starts are examined.
//
// Measured: the anchor check was the last hot spot of a validation
// (210 ms of a 470 ms pass), and the repository's largest file is
// docs/ROUND-LOG.md — 876 KB.
func containsWord(line, term string) bool {
	if term == "" {
		return false
	}
	for i := 0; i+len(term) <= len(line); {
		j := strings.Index(line[i:], term)
		if j < 0 {
			return false
		}
		at := i + j
		beforeOK := at == 0 || !isWordByte(line[at-1])
		after := at + len(term)
		afterOK := after >= len(line) || !isWordByte(line[after])
		if beforeOK && afterOK {
			return true
		}
		i = at + 1
	}
	return false
}

// isWordByte reports whether the byte is a letter or a digit.
func isWordByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_'
}

// isASCIIWord reports whether the term is a plain ASCII word.
func isASCIIWord(s string) bool {
	for _, r := range s {
		if r > 127 {
			return false
		}
	}
	return true
}
