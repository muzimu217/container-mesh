// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package main

// The tested SHA of a ledger row: the commit the row claims the test was
// run on.
//
// ★ THE RULE, IN ONE PLACE. A row that carries a SHA says "this was tested
// on THAT commit". The rule makes that claim checkable:
//
//	1. the SHA resolves to a commit of this repository;
//	2. that commit CARRIES the evidence the row points at — the file the
//	   evidence names has to exist in that commit's tree.
//
// ★ WHY #2 IS AT THE LEVEL OF THE FILE, AND NOT OF THE CONTENT.
//
// A row's evidence names a test file. The rule asks the commit to carry
// that file. It does NOT ask the commit to carry that file's current
// content, and it does NOT ask the commit to define the test function.
//
// The reason is the practice the ledger records: the "tested SHA" of a row
// is the commit at which the guard was WRITTEN, and the guard's file keeps
// changing afterwards. A rule that demanded the commit to hold the test
// symbol would refuse every row whose guard was extended later — and the
// ledger's own D2 row is the record of that mistake happening once already
// (the SHA held "b2cea76", a commit that did not carry
// TestPanelPayloadMatchesRoster; the cell was demoted, the SHA was
// corrected).
//
// So the rule is the strongest one that does not refuse the legitimate
// case: "the guard was written at that commit" — the file is there.
//
// ★ WHAT IT CATCHES. A row whose SHA names a commit that does not exist, or
// a commit that predates the guard, is a claim without a witness: the tool
// used to accept "deadbee" and any other string of hex digits.
//
// ★ THE LIMIT, STATED PLAINLY. The commit must be reachable from this
// clone. A CI runner that checks out a shallow history (fetch-depth 1)
// does not have the old commits, so the rule cannot be evaluated there and
// the check has to be skipped rather than fail. The tool therefore
// REPORTS the SHA it could not check, and reports it as a skip, not as a
// broken row.

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

// shaState is what the check of one row's tested SHA found.
type shaState int

const (
	// shaOK: the SHA resolves, and it carries the evidence the row names.
	shaOK shaState = iota
	// shaUnresolved: the SHA is not a commit of this repository.
	shaUnresolved
	// shaMissingEvidence: the commit does not carry a file the row's
	// evidence names.
	shaMissingEvidence
	// shaUnknowable: the commit is not in this clone, so the rule cannot be
	// evaluated. This is the shallow-clone case.
	shaUnknowable
)

func (s shaState) String() string {
	switch s {
	case shaOK:
		return "ok"
	case shaUnresolved:
		return "unresolved"
	case shaMissingEvidence:
		return "missing-evidence"
	case shaUnknowable:
		return "unknowable"
	}
	return "unknown"
}

// shaCheck is the result of checking one row's tested SHA.
type shaCheck struct {
	state shaState
	// commit is the full SHA the row's SHA resolved to, when it resolved.
	commit string
	// missing holds the evidence paths the commit does not carry.
	missing []string
	// why explains a state that is not ok.
	why string
}

// shaChecker answers what a commit of this repository carries.
//
// The answers are cached: the ledger holds 52 rows, and asking git about
// the same commit once per row would spawn a subprocess per row.
type shaChecker struct {
	root string
	// resolved maps a SHA as written in the ledger to the commit it names
	// ("" when it names none).
	resolved map[string]string
	// unresolvable holds the SHAs this clone cannot answer for.
	unresolvable map[string]bool
	// carried maps "commit:path" to whether that commit carries that path.
	carried map[string]bool
	// trees maps a commit to the paths it carries, asked once each.
	trees map[string]map[string]bool
	// shallow records whether this clone is shallow.
	shallow bool
	// shallowKnown records whether the shallow question has been asked.
	shallowKnown bool
}

// ★ THE CHECKER IS SHARED PER ROOT, NOT PER RESOLVER.
//
// ★ WHY. It answers two questions with git: does this SHA name a commit
// of this repository, and does that commit carry that file. Both are
// properties of the REPOSITORY, not of the document being checked.
//
// ★ And the resolver is created per document — the tool's own tests
// build one per case, each on a MUTATED COPY of the ledger — so a
// per-resolver checker meant the same `git cat-file` questions were
// asked again and again. Measured on this machine: the test that
// breaks the ledger in fifteen ways took 52 s without the race
// detector, and TIMED OUT at the default ten-minute package timeout
// WITH the race detector — which is how the repository's CI run went
// red.
//
// ★ The answers are keyed by the root, so one checkout gets one
// checker. A worktree the tests mutate is a DIFFERENT directory, so it
// gets a different one — the cache cannot hand a checkout the answer
// about another checkout.
var (
	shaCheckerMu    sync.Mutex
	shaCheckerCache = map[string]*shaChecker{}
)

// newSHAChecker returns a checker for the repository at root.
func newSHAChecker(root string) *shaChecker {
	shaCheckerMu.Lock()
	defer shaCheckerMu.Unlock()
	if c, ok := shaCheckerCache[root]; ok {
		return c
	}
	c := &shaChecker{
		root:         root,
		resolved:     map[string]string{},
		unresolvable: map[string]bool{},
		carried:      map[string]bool{},
	}
	shaCheckerCache[root] = c
	return c
}

// resolve turns a SHA as written in the ledger into the full commit it
// names.
//
// The ledger writes short SHAs (7 hex digits), so the SHA is completed with
// the unique object it abbreviates. A SHA that names no object of this
// repository does not resolve — that is the "deadbee" case.
//
// The three answers are kept apart, because they mean different things:
//
//   - a commit: the SHA is real;
//   - "not found, and this clone is shallow": the SHA may well be real, but
//     this clone cannot say so (the CI shallow case);
//   - "not found, and this clone has the whole history": the SHA is made up.
func (c *shaChecker) resolve(sha string) (commit string, unknown bool) {
	if full, ok := c.resolved[sha]; ok {
		return full, false
	}
	if c.unresolvable[sha] {
		return "", c.cloneIsShallow()
	}
	out, err := exec.Command("git", "-C", c.root, "rev-parse", "--verify", "--quiet", sha+"^{commit}").Output()
	if err == nil {
		full := strings.TrimSpace(string(out))
		c.resolved[sha] = full
		return full, false
	}
	// The commit is not in this clone. Is that because it does not exist,
	// or because this clone does not carry it?
	c.unresolvable[sha] = true
	return "", c.cloneIsShallow()
}

// cloneIsShallow reports whether this clone carries the whole history.
//
// A shallow clone is the CI case: `actions/checkout` checks out with
// fetch-depth 1 by default, so the old commits are simply not there.
//
// The check is deliberately cheap and conservative: it asks git whether the
// repository is shallow. If git cannot answer, the clone is treated as
// complete, because a false "complete" only makes the rule stricter.
func (c *shaChecker) cloneIsShallow() bool {
	if c.shallowKnown {
		return c.shallow
	}
	out, err := exec.Command("git", "-C", c.root, "rev-parse", "--is-shallow-repository").Output()
	if err != nil {
		c.shallowKnown = true
		c.shallow = false
		return false
	}
	c.shallowKnown = true
	c.shallow = strings.TrimSpace(string(out)) == "true"
	return c.shallow
}

// carries reports whether the commit holds the file at the repository
// relative path.
//
// `git cat-file -e <commit>:<path>` is the question: does that tree have
// that blob?
func (c *shaChecker) carries(commit, path string) bool {
	key := commit + ":" + path
	if got, ok := c.carried[key]; ok {
		return got
	}
	// ★ ONE GIT PROCESS FOR ALL THE FILES OF ONE COMMIT.
	//
	// The ledger names about fifty evidence files, and each one was
	// checked with its own `git cat-file -e` — 16 ms each, so most of
	// what was left of a validation's second.
	//
	// ⇒ The commit's tree is asked for ONCE, and the answer is a set.
	if c.trees == nil {
		c.trees = map[string]map[string]bool{}
	}
	tree, ok := c.trees[commit]
	if !ok {
		tree = c.treeOf(commit)
		c.trees[commit] = tree
	}
	got := tree[path]
	c.carried[key] = got
	return got
}

// treeOf reports the paths a commit carries.
//
// A commit that cannot be read yields an empty set: nothing is carried
// by it here, which is the direction that makes a row's claim fail
// rather than pass.
func (c *shaChecker) treeOf(commit string) map[string]bool {
	set := map[string]bool{}
	out, err := exec.Command("git", "-C", c.root, "ls-tree", "-r", "--name-only", "-z", commit).Output()
	if err != nil {
		return set
	}
	for _, name := range strings.Split(string(out), "\x00") {
		if name != "" {
			set[name] = true
		}
	}
	return set
}

// check examines one row's tested SHA against the evidence the row names.
//
// The evidence paths are the ones the resolver already understood: a
// pointer at a test function names the file the function lives in, and a
// pointer at a file names the file itself. A row whose evidence names no
// file at all (a pointer at a document that is not tracked, say) is left
// to the evidence rule, which reports it.
func (c *shaChecker) check(sha string, evidenceFiles []string) shaCheck {
	if sha == "" {
		// No SHA: the state rule already says whether one is needed.
		return shaCheck{state: shaOK}
	}
	commit, unknown := c.resolve(sha)
	if unknown {
		return shaCheck{
			state: shaUnknowable,
			why:   fmt.Sprintf("the tested SHA %s is not in this clone (it is a shallow checkout), so it cannot be checked here", sha),
		}
	}
	if commit == "" {
		return shaCheck{
			state: shaUnresolved,
			why:   fmt.Sprintf("the tested SHA %s is not a commit of this repository", sha),
		}
	}
	var missing []string
	for _, f := range evidenceFiles {
		if !c.carries(commit, f) {
			missing = append(missing, f)
		}
	}
	if len(missing) > 0 {
		return shaCheck{
			state:   shaMissingEvidence,
			commit:  commit,
			missing: missing,
			why: fmt.Sprintf("the tested SHA %s (%s) does not carry %s: the evidence the row names is not in that commit",
				sha, commit, strings.Join(missing, ", ")),
		}
	}
	return shaCheck{state: shaOK, commit: commit}
}

// evidenceFiles returns the repository relative paths the evidence
// pointers of a row name.
//
// The pointers are resolved by the resolver, so a pointer at a test
// function contributes the file that function lives in — the file the
// commit has to carry — and a pointer at a file contributes the file
// itself.
func (r *resolver) evidenceFiles(pointers []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range pointers {
		bare, _ := splitRemark(p)
		// ★ A MUTATION POINTER NAMES NO FILE TO CARRY.
		//
		// The "tested SHA" column says "the guard was written at that
		// commit". A mutation record is not the guard — it is the report
		// of an experiment run AGAINST the guard, and it usually lands in
		// a document that was written long after the commit. So the
		// commit is not required to carry it: asking for that would
		// refuse every legitimate row whose record was written later.
		if isMutationPointer(bare) {
			continue
		}
		path, rest, ok := splitOnce(bare)
		if !ok {
			// A bare name: a test function, or a file.
			if file, ok := r.tests[bare]; ok {
				rel := r.rel(file)
				if !seen[rel] {
					seen[rel] = true
					out = append(out, rel)
				}
				continue
			}
			if fileExists(filepath.Join(r.root, bare)) && !seen[bare] {
				seen[bare] = true
				out = append(out, bare)
			}
			continue
		}
		if lineListRe.MatchString(rest) {
			// "path:12" — a line of that file.
			if !seen[path] {
				seen[path] = true
				out = append(out, path)
			}
			continue
		}
		if m := subtestPointerRe.FindStringSubmatch(rest); m != nil {
			// "path:TestX/sub" — the file that holds the parent.
			if !seen[path] {
				seen[path] = true
				out = append(out, path)
			}
			continue
		}
		if m := symbolListRe.FindStringSubmatch(bare); m != nil {
			// "path:Symbol" — the file that holds the symbol.
			if !seen[m[1]] {
				seen[m[1]] = true
				out = append(out, m[1])
			}
			continue
		}
	}
	return out
}
