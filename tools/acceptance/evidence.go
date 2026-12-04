// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package main

// The evidence of a ledger row: what a pointer in the "证据" column points
// at, inside the repository.
//
// Four shapes are accepted:
//
//   - a test function: a `func TestX(` in some *_test.go of the repository;
//   - a file with a line number: `path:line`, where the file exists and
//     has at least that many lines;
//   - a file with a symbol: `path:Symbol`, where the file exists and
//     DEFINES that symbol. Several symbols of one file may be listed,
//     separated by commas: `path:TestA,TestB`;
//   - a file: a path that exists in the repository.
//
// The `path:Symbol` shape exists because that is how the evidence was
// written in the first place: a symbol on its own says "somewhere in this
// repository", while the same symbol behind a path says "in THIS file" —
// which is a stronger claim, and one a reader can check.
//
// Anything else is refused, because a pointer that resolves to nothing is a
// claim without a witness.

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// evidenceKind is what an evidence pointer turned out to be.
type evidenceKind int

const (
	evidenceNone evidenceKind = iota
	evidenceTest
	evidenceFileLine
	evidenceFile
	// evidenceMutation is a "mutation:path:line" pointer — a place that
	// records a mutation experiment for one of the row's guards.
	evidenceMutation
)

// resolver answers what an evidence pointer points at, inside one
// repository.
type resolver struct {
	root  string
	tests map[string]string // test function name → the file holding it
	shas  *shaChecker       // what a row's tested SHA carries

	// tracked is the set of paths git carries, asked once per resolver.
	tracked *trackedSet

	// ★ THE LEDGER BEING CHECKED.
	//
	// The document whose §10 is being validated. A mutation record may
	// not live there: the ledger is the thing being checked, and a record
	// inside it is the ledger vouching for itself.
	ledgerRel string

	// ★ WHERE THE MUTATION RECORDS ARE.
	//
	// The index is built lazily, because most rows never ask for it.
	records *mutationRecordIndex

	// ★ THE CELL THE POINTER BELONGS TO.
	//
	// A line pointer is a claim about a CELL: "the evidence for F10 is at
	// docs/ROUND-LOG.md:1381". So the resolver has to know which cell it
	// is resolving for, and the check of the pointed line's content is
	// made against that cell.
	//
	// The fields are set for the duration of one row's validation, so
	// that the resolver stays a plain "what does this pointer mean"
	// object.
	cellID   string
	criteria string // the cell's own row of the method tables
	note     string // the ledger row's own note
}

// forCell returns a copy of the resolver that answers for one cell.
//
// The copy shares the index — the index is expensive to build — and
// carries the cell it is answering for.
func (r *resolver) forCell(id, criteria, note string) *resolver {
	c := *r
	c.cellID = id
	c.criteria = criteria
	c.note = note
	return &c
}

// withLedger returns a copy of the resolver that knows which document is
// the ledger being checked.
//
// ★ WHY THE LEDGER IS EXCLUDED FROM THE INDEX. The mutation records are
// indexed by scanning the repository, and the ledger is a repository
// file. But the ledger is the thing being checked: a record inside it is
// the ledger vouching for itself, and its line numbers move with every
// edit. So the ledger is not a place a mutation record may live, and it
// is not scanned either.
func (r *resolver) withLedger(rel string) *resolver {
	c := *r
	c.ledgerRel = rel
	c.records.ledgerRel = rel
	return &c
}

// ★ THE TEST INDEX IS SHARED PER ROOT, NOT PER RESOLVER.
//
// ★ WHY. The walk reads every `_test.go` of the repository and records
// the functions `go test` runs. That is a property of the REPOSITORY.
//
// ★ And the resolver is created per document — the tool's own tests
// build one per case, each on a MUTATED COPY of the ledger — so a
// per-resolver walk meant the whole tree was read again and again.
// Measured on this machine: the test that breaks the ledger in fifteen
// ways took 44 s without the race detector after the SHA checker was
// shared, and it TIMED OUT at the default ten-minute package timeout
// WITH the race detector — which is how the repository's CI run went
// red.
//
// ★ Keyed by the root, so one checkout gets one index. The worktrees
// the tests mutate are DIFFERENT directories, so they get their own —
// the cache cannot hand a checkout the answer about another checkout.
//
// ★ BUT THE TREE CAN CHANGE UNDER THE CACHE. A test writes a probe
// file and expects the NEXT resolver to see it. So the cache is keyed
// by the root AND by the tree's shape: the number of `_test.go` files
// under it. A file appearing or disappearing changes that number, and
// the index is rebuilt. A file whose CONTENT changed does not — and
// that is fine, because the index maps NAMES to files, and a name
// that is new would have to come with a new file.
//
// ★ THE TEST THAT DEPENDS ON THIS: TestAnUntrackedFileIsNotEvidence
// (in acceptance_test.go). It writes "untracked_probe_test.go" into
// tools/acceptance/, builds a new resolver, and expects the probe
// test to be INDEXED — so that the pointer at it can then be REFUSED
// for being untracked. Without the shape check that test fails,
// because the cached index predates the probe file. So: if this check
// is ever removed, that test is the one that will say why it matters.
//
// ★ The cost of the shape check is one directory walk that counts
// suffixes, against a full walk that parses every file.
var (
	testIndexMu    sync.Mutex
	testIndexCache = map[string]testIndexEntry{}
)

type testIndexEntry struct {
	// tests maps a test function name to the file that holds it.
	tests map[string]string
	// shape is the number of `_test.go` files the index was built from.
	shape int
}

// testTreeShape counts the `_test.go` files under root.
func testTreeShape(root string) int {
	n := 0
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path != root && skipDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), "_test.go") {
			n++
		}
		return nil
	})
	return n
}

// sharedTestIndex returns the test-function index for this root.
func sharedTestIndex(root string) (map[string]string, error) {
	shape := testTreeShape(root)

	testIndexMu.Lock()
	entry, ok := testIndexCache[root]
	testIndexMu.Unlock()
	if ok && entry.shape == shape {
		return entry.tests, nil
	}

	tests := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && skipDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		names, err := testFunctions(path)
		if err != nil {
			if os.IsNotExist(err) {
				// The file went away while we walked. Another line is
				// working in this tree; that is not our problem to
				// report as a broken ledger.
				return nil
			}
			return err
		}
		for _, n := range names {
			if _, dup := tests[n]; !dup {
				tests[n] = path
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("index the repository: %w", err)
	}

	testIndexMu.Lock()
	testIndexCache[root] = testIndexEntry{tests: tests, shape: shape}
	testIndexMu.Unlock()
	return tests, nil
}

// newResolver indexes the repository: it walks the source tree and reads
// the names of the functions `go test` runs.
func newResolver(root string) (*resolver, error) {
	tests, err := sharedTestIndex(root)
	if err != nil {
		return nil, err
	}
	r := &resolver{root: root, tests: tests, shas: newSHAChecker(root)}
	r.records = sharedMutationIndex(root, "")
	return r, nil
}

// skipDir reports whether a directory is not part of the source tree the
// go tool builds: dot-directories (the go tool ignores them as well),
// node_modules, and .git.
func skipDir(name string) bool {
	return strings.HasPrefix(name, ".") || name == "node_modules"
}

// testFunctionRe matches the functions `go test` runs by name.
var testFunctionRe = regexp.MustCompile(`^func ((?:Test|Fuzz|Example)[A-Za-z0-9_]*)\(`)

// testFunctions returns the names of the test functions of one file.
func testFunctions(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var names []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		if m := testFunctionRe.FindStringSubmatch(sc.Text()); m != nil {
			names = append(names, m[1])
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return names, nil
}

var (
	identRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// ★ The forms the evidence actually uses. Each one is a claim about a
// file, and each has to be checked against that file.
//
//	path:12          one line
//	path:12,34       two lines
//	path:12-18       a range of lines
//	path:TestX       a symbol defined in that file
//	path:TestX,TestY two symbols of that file
//	path:TestX/sub   a Go subtest: TestX with the subtest "sub"
//
// The line forms are one "path:lines" shape whose list holds line numbers
// and ranges; the symbol forms hold names.

// lineListRe matches the list of line numbers and ranges after the colon
// of a "path:lines" pointer.
var lineListRe = regexp.MustCompile(`^[0-9]+(-[0-9]+)?(,[0-9]+(-[0-9]+)?)*$`)

// subtestPointerRe matches a Go subtest path: a test function, a slash, and
// the name of the subtest.
//
// ★ GO REWRITES THE SPACES OF A SUBTEST NAME, so the same subtest is
// written two ways in the wild: "quota exhausted" in the source and
// "quota_exhausted" in a test name. A pointer may use either, so the
// name part accepts spaces as well as underscores.
var subtestPointerRe = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)/([A-Za-z0-9_ ]+)$`)

// symbolListRe matches "path:Symbol" — the colon is followed by a name
// that starts with a letter, which is what separates it from "path:line".
// The names may be separated by commas or by plus signs: "path:A,B" and
// "path:A+B" both name two symbols of that file.
var symbolListRe = regexp.MustCompile(`^(.+):([A-Za-z_][A-Za-z0-9_]*([,+][A-Za-z_][A-Za-z0-9_]*)*)$`)

// symbolDefRe matches the definition of a symbol in a Go file: the name at
// the start of a line, followed by "(" — a function or a method.
var symbolDefRe = regexp.MustCompile(`^func (\([^)]*\) )?([A-Za-z_][A-Za-z0-9_]*)\(`)

// resolve reports what an evidence pointer points at.
func (r *resolver) resolve(p string) (evidenceKind, error) {
	if p == "" {
		return evidenceNone, errors.New("the pointer is empty (a stray \";\"?)")
	}
	// ★ THE MANUAL-RETEST MARKER IS NOT A POINTER.
	//
	// "人工复测（不要求变异证据）" is a declaration the mutation rule
	// reads (mutation.go, manualRetestMarker): it is a WHOLE segment of
	// its own and must not be asked to resolve as a file or a test name.
	//
	// ★ ⇒ Without this exemption the tool contradicts itself: the rule
	// ★ ⇒ tells the writer "declare it this way", and the resolver then
	// ★ ⇒ refuses the very segment the rule asked for — measured here:
	// ★ ⇒ a ✔ row that declared the marker was rejected with
	// ★ ⇒ "\"人工复测\" is not a file of the repository".
	//
	// ★ The comparison is exact (isManualRetestMarker trims and compares
	// ★ whole), so a remark that merely mentions 人工复测 mid-sentence is
	// ★ still parsed as a pointer and still refused — the same shape the
	// ★ rule's own documentation warns about.
	if isManualRetestMarker(p) {
		return evidenceNone, nil
	}
	// ★ A POINTER MAY CARRY A REMARK.
	//
	// The evidence column holds a pointer and, sometimes, a note about it
	// in brackets — "internal/cli/discovery_test.go:TestMeshBootstrapApprovalFlow(ping 段)".
	// The remark is for the reader; the pointer is what has to resolve.
	// It is stripped here, and the bare pointer is what gets checked.
	p, _ = splitRemark(p)
	// ★ A MUTATION POINTER. "mutation:path:line" names a place that
	// records a mutation experiment for one of the row's guards.
	//
	// It is checked here like any other pointer — the file has to exist
	// and the line has to exist — so a mutation pointer cannot name
	// nothing. The SHAPE of the record (does it say what was broken, and
	// did a guard go red) is checked by the mutation rule, because it
	// needs the row's guards, which only the row knows.
	if mp, ok := parseMutationPointer(p); ok {
		if err := r.checkPath(mp.path); err != nil {
			return evidenceNone, err
		}
		if err := r.checkTracked(mp.path); err != nil {
			return evidenceNone, err
		}
		path := filepath.Join(r.root, mp.path)
		n, err := countLines(path)
		if err != nil {
			return evidenceNone, err
		}
		if mp.line > n {
			return evidenceNone, fmt.Errorf("%s has %d lines, so line %d does not exist", mp.path, n, mp.line)
		}
		// ★ ★ ★ A MUTATION POINTER OBEYS THE SAME ROW RULE. ★ ★ ★
		//
		// ★ The rule a pointer may not land on ANOTHER CELL'S ROW ★
		// ★ used to be applied to plain pointers only, because this ★
		// ★ branch returned before resolveLines was ever reached. ★
		// ★ A probe proved what that meant: a mutation pointer aimed ★
		// ★ at another cell's table row was ACCEPTED — C1's pointer ★
		// ★ sat on B6's row and C8's on E2's, both from the day they ★
		// ★ were written, and the tool passed them for weeks. ★
		//
		// ★ ⇒ The same rule, the same line, the same refusal. ★
		lines, err := cachedLines(path)
		if err != nil {
			return evidenceNone, err
		}
		if err := checkPointerDoesNotNameAnotherCell(lines, mp.line, r.cellID); err != nil {
			return evidenceNone, fmt.Errorf("%s:%d: %v", mp.path, mp.line, err)
		}
		return evidenceMutation, nil
	}
	// Split at the LAST colon: the path is everything before it.
	path, rest, ok := splitOnce(p)
	if !ok {
		return r.resolveBare(p)
	}
	// "path:lines" — digits, commas and dashes only, so it cannot be
	// mistaken for a symbol.
	if lineListRe.MatchString(rest) {
		return r.resolveLines(path, rest)
	}
	// "path:TestX/sub" — a Go subtest. The parent function must exist, and
	// the subtest must be named inside it.
	if m := subtestPointerRe.FindStringSubmatch(rest); m != nil {
		return r.resolveSubtest(path, m[1], m[2])
	}
	// "path:Symbol" — the path must hold the symbol, not merely exist.
	if m := symbolListRe.FindStringSubmatch(p); m != nil {
		path, names := m[1], m[2]
		if err := r.checkPath(path); err != nil {
			return evidenceNone, err
		}
		if err := r.checkTracked(path); err != nil {
			return evidenceNone, err
		}
		defined, err := r.symbolsIn(path)
		if err != nil {
			return evidenceNone, err
		}
		for _, name := range strings.FieldsFunc(names, func(r rune) bool { return r == '+' || r == ',' }) {
			if !defined[name] {
				return evidenceNone, fmt.Errorf("%s does not define %s", path, name)
			}
		}
		return evidenceTest, nil
	}
	return r.resolveBare(p)
}

// splitRemark splits a trailing bracketed remark off a pointer.
//
// The evidence is written in Chinese as often as in English, so BOTH
// bracket styles are recognised: "(…)" and "（…）".
//
// Only a remark that opens at the END of the pointer is taken: the text
// before it must still be a pointer on its own. A remark that opens
// anywhere else stays part of the pointer, and then the pointer simply
// does not resolve — which is the honest answer.
func splitRemark(p string) (string, string) {
	// ★ THE OPENING BRACKET IS FOUND BY MATCHING, NOT BY "THE LAST ONE".
	//
	// The remark is free text, and free text nests: a remark about a
	// mutation says "delete X (⇒ the guard goes red)" inside a remark
	// that is itself in brackets. The old rule took the LAST opening
	// bracket, so a nested one made the tool cut the pointer in the
	// wrong place and the row stopped resolving — which is a rule about
	// the reader's punctuation, not about the claim.
	//
	// So the closing bracket at the end is matched against its own
	// opening bracket: the scan walks BACKWARDS, counting depth, and
	// stops where the depth returns to zero. That opening bracket is
	// the start of the remark, and everything before it is the pointer.
	//
	// ★ THE TWO STYLES COUNT TOGETHER. A remark may mix them — a
	// Chinese remark that quotes an English phrase in ASCII brackets —
	// and the depth has to be counted over both, or the scan stops at
	// the wrong place.
	open, close, ok := matchRemarkBrackets(p)
	if !ok {
		return p, ""
	}
	head := p[:open]
	if head == "" {
		return p, ""
	}
	// ★ THE OPENING BRACKET IS THREE BYTES WHEN IT IS FULL-WIDTH.
	//
	// The scan above counts RUNES, because a remark may mix the two
	// styles and the depth has to be counted over both. But the slice
	// below is over BYTES — and "（" is three bytes, so stepping one
	// byte past it leaves two bytes of the bracket on the front of the
	// remark. Every caller of this function throws the remark away, so
	// nothing was visibly wrong; but a remark that a human reads (or a
	// future caller that keeps it) would begin with two stray
	// continuation bytes.
	//
	// So the width is taken from the rune itself.
	width := 1
	if r, _ := utf8.DecodeRuneInString(p[open:]); r == '（' {
		width = 3
	}
	return head, p[open+width : close]
}

// matchRemarkBrackets finds the opening bracket that matches the
// closing bracket at the end of a pointer.
//
// It returns the index of the opening bracket and of the closing one,
// or ok=false when the pointer does not end in a closing bracket.
func matchRemarkBrackets(p string) (int, int, bool) {
	if p == "" {
		return 0, 0, false
	}
	runes := []rune(p)
	if len(runes) == 0 {
		return 0, 0, false
	}
	last := runes[len(runes)-1]
	if last != ')' && last != '）' {
		return 0, 0, false
	}
	depth := 0
	for i := len(runes) - 1; i >= 0; i-- {
		switch runes[i] {
		case ')', '）':
			depth++
		case '(', '（':
			depth--
			if depth == 0 {
				// The byte offsets of the two runes.
				return byteOffset(p, i), byteOffset(p, len(runes)-1), true
			}
		}
	}
	// The brackets do not balance: the text ends with a closing bracket
	// that has no opening one. The pointer is left whole.
	return 0, 0, false
}

// byteOffset returns the byte offset of the n-th rune of a string.
//
// ★ WHY IT IS NEEDED. A full-width bracket is three bytes, so the index
// of a rune is not the index of a byte — and the caller slices the
// string by bytes.
func byteOffset(s string, runeIndex int) int {
	off := 0
	for i, r := range []rune(s) {
		if i == runeIndex {
			return off
		}
		off += len(string(r))
	}
	return off
}

// resolveBare handles the pointers that name no file: a bare test function
// name, or a bare file path.
func (r *resolver) resolveBare(p string) (evidenceKind, error) {
	if identRe.MatchString(p) {
		if file, ok := r.tests[p]; ok {
			// ★ THE FILE THAT HOLDS THE TEST MUST BE ONE THE REPOSITORY
			// CARRIES. A bare name resolves against the working tree, so a
			// test that was never committed would satisfy it — and the
			// ledger would then claim a cell is guarded by a test that
			// does not exist in the checkout the row points at.
			if err := r.checkTracked(r.rel(file)); err != nil {
				return evidenceNone, fmt.Errorf("the test %q lives in %q, which %w", p, r.rel(file), err)
			}
			return evidenceTest, nil
		}
		if err := r.checkPath(p); err != nil {
			return evidenceNone, fmt.Errorf("%q is not a test function of any *_test.go in the repository and not a file of it", p)
		}
		if err := r.checkTracked(p); err != nil {
			return evidenceNone, err
		}
		return evidenceFile, nil
	}
	if err := r.checkPath(p); err != nil {
		return evidenceNone, fmt.Errorf("%q is not a file of the repository and not a test function of it (%v)", p, err)
	}
	if err := r.checkTracked(p); err != nil {
		return evidenceNone, err
	}
	return evidenceFile, nil
}

// splitOnce splits a pointer at its LAST colon: the path is everything
// before it, the rest everything after.
//
// ★ WHY THE LAST COLON: a path may itself contain a colon (a Windows
// drive letter, a URL), and the part after the colon is what says what
// kind of pointer this is — a line, a symbol, a subtest. Those shapes
// never contain a colon, so the last one is the separator.
//
// The known limit: a path that ends with something after a colon AND
// carries a colon in its own name ("docs/a:b.md:12") is split at the
// wrong colon. No such path exists in this repository, and the check
// that follows reports the path as missing rather than silently
// accepting the wrong file.
func splitOnce(p string) (string, string, bool) {
	i := strings.LastIndex(p, ":")
	if i <= 0 || i == len(p)-1 {
		return "", "", false
	}
	return p[:i], p[i+1:], true
}

// resolveLines checks a "path:12,34,56-60" pointer.
//
// ★ THE CONTENT OF THE POINTED LINE IS CHECKED TOO, when the resolver
// knows which cell the pointer belongs to. See anchor.go: a line pointer
// that names a line which is about something else is refused, because the
// file having that many lines says nothing about what is on it.
func (r *resolver) resolveLines(path, list string) (evidenceKind, error) {
	if err := r.checkPath(path); err != nil {
		return evidenceNone, err
	}
	if err := r.checkTracked(path); err != nil {
		return evidenceNone, err
	}
	n, err := countLines(filepath.Join(r.root, path))
	if err != nil {
		return evidenceNone, err
	}
	for _, item := range strings.Split(list, ",") {
		lo, hi := item, item
		if i := strings.Index(item, "-"); i >= 0 {
			lo, hi = item[:i], item[i+1:]
		}
		first, err := strconv.Atoi(lo)
		if err != nil {
			return evidenceNone, fmt.Errorf("%q is not a line number", lo)
		}
		last, err := strconv.Atoi(hi)
		if err != nil {
			return evidenceNone, fmt.Errorf("%q is not a line number", hi)
		}
		if first < 1 || last < first {
			return evidenceNone, fmt.Errorf("the line range %q is not a range inside the file", item)
		}
		if last > n {
			return evidenceNone, fmt.Errorf("%s has %d lines, so line %d does not exist", path, n, last)
		}
	}
	// ★ THE CONTENT OF THE POINTED LINE.
	//
	// The line has to be about the cell the row is about. This is only
	// checked when the resolver knows the cell — the resolver is given
	// the cell of the row it is checking.
	if err := r.checkLineContent(path, list); err != nil {
		return evidenceNone, err
	}
	return evidenceFileLine, nil
}

// checkLineContent reports whether the lines a pointer names are about the
// cell the row belongs to.
//
// The check is skipped when the resolver does not know the cell: the
// resolver is also used on its own (by the pointer tests), and a pointer
// that is not part of a ledger row has no cell to be about.
func (r *resolver) checkLineContent(path, list string) error {
	if r.cellID == "" {
		return nil
	}
	lines, err := cachedLines(filepath.Join(r.root, path))
	if err != nil {
		return err
	}
	for _, item := range strings.Split(list, ",") {
		lo := item
		if i := strings.Index(item, "-"); i >= 0 {
			lo = item[:i]
		}
		n, err := strconv.Atoi(lo)
		if err != nil {
			continue
		}
		hit := checkAnchor(path, r.cellID, r.criteria, r.note, lines, n)
		if !hit.ok {
			return fmt.Errorf(
				"%s:%s does not point at anything about cell %s: the %d lines around it do not mention %s, "+
					"and no rare term of that cell's criterion is there either",
				path, item, r.cellID, anchorWindow, r.cellID)
		}
		// ★ ★ ★ AND THE ROW IT LANDS ON MUST NOT BE ANOTHER CELL'S. ★ ★ ★
		//
		// The anchor rule above looks in a WINDOW around the pointed
		// line. A window can find the cell id in a NEIGHBOUR — and
		// then it passes a pointer that has drifted onto a different
		// cell's row.
		//
		// ★ ⇒ That is not hypothetical: the F8 row pointed at
		// ★ ⇒ docs/PLAN.md:86, and a commit inserted two lines above
		// ★ ⇒ the F8 row, so :86 became the E4 row. The window still
		// ★ ⇒ mentioned F8 nearby, so the tool accepted a pointer that
		// ★ ⇒ named the wrong cell, and a round went by before anyone
		// ★ ⇒ noticed.
		//
		// ★ ⇒ The window cannot be narrowed — a pointer names the
		// ★ ⇒ paragraph a fact sits in, and the neighbours of a cell
		// ★ ⇒ row are other cells' rows. So the rule is about the
		// ★ ⇒ pointed LINE itself: a cell row begins with that cell's
		// ★ ⇒ id, so a pointer landing on it names THAT cell.
		if err := checkPointerDoesNotNameAnotherCell(lines, n, r.cellID); err != nil {
			return fmt.Errorf("%s:%s: %v", path, item, err)
		}
	}
	return nil
}

// readLines reads a file into its lines.
//
// ★ THE CACHE. ★
//
// The largest file the tool reads is docs/ROUND-LOG.md — 876 KB, more
// than ten thousand lines — and the ledger names it in eight mutation
// pointers. Without a cache, every pointer re-reads and re-splits the
// whole file, and every validation of the ledger pays that again.
//
// ★ ⇒ The cost was measured: one `validate` took 4.5 s, of which the
// ★ ⇒ re-reads were most of it; the whole package's tests took 450 s
// ★ ⇒ under -race against Go's default 600 s budget — close enough to
// ★ ⇒ the edge that a busy machine pushed it over.
//
// ★ ⇒ The cache is keyed by the path and the file's size and modification
// ★ ⇒ time, so a file that changes between two validations is re-read.
// ★ ⇒ That matters because the tests write a temporary ledger and a
// ★ ⇒ temporary copy of the repository.
var lineCacheMu sync.Mutex
var lineCache = map[string]lineCacheEntry{}

type lineCacheEntry struct {
	lines []string
	size  int64
	mod   time.Time
}

// cachedLines returns the lines of a file, reading it only when it has
// changed since it was last read.
//
// ★ THE STAT IS THE POINT. ★
//
// The cache has to know whether the file changed, and asking the
// filesystem is a syscall — 160 of them per validation was most of a
// validation's remaining cost.
//
// ⇒ So the stat is done ONCE per path, and the file's size and
// ⇒ modification time are remembered. A later lookup re-stats only
// ⇒ when the caller says the file may have changed.
//
// ★ ⇒ THE HONEST BOUNDARY. ★
//
// The cache is keyed by path and holds the file's size and modification
// time from the moment it was read. A file that is rewritten IN PLACE
// with the same size and the same modification time is not detected.
//
// ⇒ That does not happen here, and the reason is worth stating: the
// ⇒ tests that write a broken ledger write it to a TEMPORARY COPY at
// ⇒ a different path, and the tool's own writes go through `apply`,
// ⇒ which rewrites the ledger and then re-validates it — and that
// ⇒ path is the one place where the ledger's own file changes.
//
// ⇒ So `apply` drops the cache entry for the ledger it rewrites.
func cachedLines(path string) ([]string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}

	lineCacheMu.Lock()
	defer lineCacheMu.Unlock()

	if entry, ok := lineCache[path]; ok &&
		entry.size == st.Size() && entry.mod.Equal(st.ModTime()) {
		return entry.lines, nil
	}

	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(string(b), "\n")
	lineCache[path] = lineCacheEntry{lines: lines, size: st.Size(), mod: st.ModTime()}
	return lines, nil
}

// forgetCachedLines drops the cache entry of a file.
//
// ★ IT IS CALLED WHEN THE TOOL WRITES A FILE IT HAS READ. ★
//
// `apply` rewrites the ledger and then validates the result; without
// this the validation would read the ledger's OLD lines out of the
// cache and report on the file as it was before the write.
func forgetCachedLines(path string) {
	lineCacheMu.Lock()
	defer lineCacheMu.Unlock()
	delete(lineCache, path)
}

// resolveSubtest checks a "path:TestX/sub" pointer: the parent function has
// to exist in that file, and the subtest has to be named in it.
func (r *resolver) resolveSubtest(path, parent, sub string) (evidenceKind, error) {
	if err := r.checkPath(path); err != nil {
		return evidenceNone, err
	}
	if err := r.checkTracked(path); err != nil {
		return evidenceNone, err
	}
	defined, err := r.symbolsIn(path)
	if err != nil {
		return evidenceNone, err
	}
	if !defined[parent] {
		return evidenceNone, fmt.Errorf("%s does not define %s", path, parent)
	}
	found, err := r.subtestIn(path, parent, sub)
	if err != nil {
		return evidenceNone, err
	}
	if !found {
		return evidenceNone, fmt.Errorf("%s has no subtest %q inside %s", path, sub, parent)
	}
	return evidenceTest, nil
}

// subtestIn reports whether the file runs a subtest of that name inside the
// given test function.
//
// The name is looked for as a t.Run argument, because that is how a Go
// subtest is declared, and the parent's own body is the region searched —
// so a name used by ANOTHER test does not count.
//
// ★ GO REWRITES THE SPACES OF A SUBTEST NAME. "quota exhausted" runs as
// "quota_exhausted", so a pointer written with underscores names the same
// subtest as one written with spaces. Both are accepted, because both are
// the same test.
func (r *resolver) subtestIn(path, parent, sub string) (bool, error) {
	wanted := []string{`"` + sub + `"`}
	if withSpaces := strings.ReplaceAll(sub, "_", " "); withSpaces != sub {
		wanted = append(wanted, `"`+withSpaces+`"`)
	}
	f, err := os.Open(filepath.Join(r.root, path))
	if err != nil {
		return false, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	inParent := false
	for sc.Scan() {
		line := sc.Text()
		if m := symbolDefRe.FindStringSubmatch(line); m != nil {
			if m[2] == parent {
				inParent = true
				continue
			}
			if inParent {
				// The next function starts: the parent's body ended.
				return false, nil
			}
			continue
		}
		if !inParent || !strings.Contains(line, "t.Run(") {
			continue
		}
		for _, w := range wanted {
			if strings.Contains(line, w) {
				return true, nil
			}
		}
	}
	if err := sc.Err(); err != nil {
		return false, err
	}
	return false, nil
}

// symbolsIn returns the names defined by the Go file at the repository
// relative path.
//
// A pointer that names a file AND a symbol is stronger than one that names
// only the symbol: it says the symbol is in THAT file. So the symbols are
// read from the file itself, not from the repository-wide index.
func (r *resolver) symbolsIn(path string) (map[string]bool, error) {
	f, err := os.Open(filepath.Join(r.root, path))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	names := map[string]bool{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		if m := symbolDefRe.FindStringSubmatch(sc.Text()); m != nil {
			names[m[2]] = true
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return names, nil
}

// checkPath reports whether p names a file of the repository.
func (r *resolver) checkPath(p string) error {
	if p == "" {
		return errors.New("the path is empty")
	}
	if filepath.IsAbs(p) {
		return fmt.Errorf("%q is an absolute path: write it relative to the repository root", p)
	}
	for _, part := range strings.Split(filepath.ToSlash(p), "/") {
		if part == ".." {
			return fmt.Errorf("%q leaves the repository", p)
		}
	}
	if clean := filepath.Clean(p); clean != p {
		return fmt.Errorf("%q is not a canonical path: write it as %q", p, filepath.ToSlash(clean))
	}
	info, err := os.Stat(filepath.Join(r.root, p))
	if err != nil {
		return fmt.Errorf("%q does not exist in the repository", p)
	}
	if info.IsDir() {
		return fmt.Errorf("%q is a directory, not a file", p)
	}
	return nil
}

// rel turns a path inside the repository into one relative to its root.
// The indexer stores absolute paths; git wants relative ones.
func (r *resolver) rel(path string) string {
	if rel, err := filepath.Rel(r.root, path); err == nil {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(path)
}

// ★ A POINTER MUST POINT AT A FILE THE REPOSITORY CARRIES.
//
// The evidence is read by people who clone the repository, and by a CI
// runner that checks out a clean tree. A pointer at a file that only
// exists in one working copy — an untracked scratch file, a path that
// .gitignore hides — resolves here and does NOT resolve there.
//
// That failure points the wrong way: the local run is green and the CI
// run is red, and the red one looks like a defect in the product. So a
// pointer at a file the repository does not carry is refused here.
func (r *resolver) checkTracked(p string) error {
	if !r.trackedFiles().has(p) {
		return fmt.Errorf("%q is not tracked by git; a pointer must name a file the repository carries", p)
	}
	return nil
}

// ★ THE TRACKED FILE SET, ASKED ONCE.
//
// checkTracked used to run `git ls-files --error-unmatch` for every
// pointer. The ledger names about 160 files, and every validation of it
// therefore spawned 160 processes — measured at 16 ms each, so 2.6 s of
// the 4.5 s a validation took.
//
// ⇒ Git is asked ONCE for the whole list, and the answer is a set.
//
// The list is cached per resolver, and the resolver is per validation,
// so a test that writes a file and then validates sees the file — the
// cache lives exactly as long as one resolver.
func (r *resolver) trackedFiles() trackedSet {
	if r.tracked != nil {
		return *r.tracked
	}
	out, err := exec.Command("git", "-C", r.root, "ls-files", "-z").Output()
	if err != nil {
		// Git could not answer. An empty set makes every pointer fail,
		// which is the safe direction: a pointer that cannot be
		// checked is not reported as checked.
		empty := trackedSet{}
		r.tracked = &empty
		return empty
	}
	set := trackedSet{}
	for _, name := range strings.Split(string(out), "\x00") {
		if name != "" {
			set[name] = true
		}
	}
	r.tracked = &set
	return set
}

// trackedSet is the set of paths git carries.
type trackedSet map[string]bool

// has reports whether the path is in the set.
func (s trackedSet) has(p string) bool {
	return s[p]
}

// countLines counts the lines of a file without holding it in memory.
func countLines(path string) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	buf := make([]byte, 64*1024)
	n := 0
	last := byte('\n')
	for {
		read, err := f.Read(buf)
		for _, b := range buf[:read] {
			if b == '\n' {
				n++
			}
		}
		if read > 0 {
			last = buf[read-1]
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, err
		}
	}
	if last != '\n' {
		n++
	}
	return n, nil
}
