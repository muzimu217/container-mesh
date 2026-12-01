// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package main

// The guard of the board's GIT facts.
//
// ★ WHY THIS FILE EXISTS.
//
// The board's ledger numbers are generated and compared byte for byte
// (board_test.go). Its GIT facts were not: the stamp said "本地 = 远端"
// and "远端 main 34fb7de（develop 领先 299 笔）" while the repository
// was seven commits ahead of origin/develop and 335 commits ahead of
// origin/main.
//
// ★ ⇒ Both numbers were FALSE, and neither was wrong by accident: they
// ★ ⇒ were true when they were written and the tree moved on. That is
// ★ ⇒ the exact failure the ledger numbers were fixed for — a
// ★ ⇒ hand-written number that nothing compares with anything.
//
// ★ ⇒ WHY THIS IS A SEPARATE FILE AND NOT A REGION.
//
// A region is compared byte for byte with what the tool prints, and the
// tool prints the same bytes on every machine. The git facts are not
// like that: "本地领先远端 7 笔" is true on my working tree and false
// in a clean checkout of the same commit (nothing is ahead of
// anything there). So a region would either churn on every commit or
// lie in CI.
//
// ★ ⇒ ⇒ THE CLAIM IS NOT THE NUMBER, IT IS THE SHAPE.
//
// This guard checks that the board's git facts agree with what git
// says RIGHT NOW, on this machine, in this working tree — and it
// skips when the machine cannot answer (a clone without the remote
// refs, a shallow checkout, a source tree with no .git). What it
// refuses is a board that claims to be in sync with the remote when
// the local tip is ahead of it, and a board whose "ahead of main"
// count does not match git's.
//
// ★ ⇒ THE LOCAL CLAIM IS THE ONE THAT MATTERS.
//
// "本地 = 远端" is a claim about the sealing condition of M4: the
// stage closes when the remote tip equals the local tip. A board that
// says the two are equal while they are not tells the reader that the
// condition is met when it is not.

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// gitFact is one number the board states about the repository.
type gitFact struct {
	// remote is the ref the fact is about.
	remote string
	// label is what the board calls the fact.
	label string
}

// gitFactsOfTheRepository asks git what is true about this working
// tree.
//
// Every question is asked with the same mechanism the tool uses for
// the ledger's SHA rules, so a machine that cannot answer simply
// produces no facts and no complaint.
type gitFactValue struct {
	// remoteSHA is the tip of the remote branch.
	remoteSHA string
	// ahead is how many commits the local tip is ahead of it.
	ahead int
	// known says whether git answered at all.
	known bool
}

// readRepoFile reads one file of the repository.
func readRepoFile(t *testing.T, root, relPath string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, relPath))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// gitFactOf asks git about one remote branch.
func gitFactOf(root, remote string) gitFactValue {
	out, err := exec.Command("git", "-C", root, "rev-parse", "--verify", "--quiet", remote+"^{commit}").Output()
	if err != nil {
		// The remote ref is not here (a clone without it, a shallow
		// checkout, a source tarball). The board's claim cannot be
		// checked here, and it is not the board's fault.
		return gitFactValue{}
	}
	sha := strings.TrimSpace(string(out))
	if sha == "" {
		return gitFactValue{}
	}
	count, err := exec.Command("git", "-C", root, "rev-list", "--count", remote+"..HEAD").Output()
	if err != nil {
		return gitFactValue{remoteSHA: sha}
	}
	n, cerr := strconv.Atoi(strings.TrimSpace(string(count)))
	if cerr != nil {
		return gitFactValue{remoteSHA: sha}
	}
	return gitFactValue{remoteSHA: sha, ahead: n, known: true}
}

// boardLocalClaimRe finds the sentence the board uses to say that the
// local tree and the remote are in the same state.
var boardLocalClaimRe = regexp.MustCompile(`本地\s*=\s*远端`)

// kpiLocalClaimRe finds the same sentence in the KPI board.
var kpiLocalClaimRe = regexp.MustCompile(`本地与远端一致`)

// boardAheadCountRe finds a FROZEN count of commits — "领先 299 笔".
//
// ★ ⇒ ★ A FROZEN COUNT IS THE DEFECT, NOT THE CLAIM. ★ ⇒
// ★ ⇒ The first version of this guard compared the number in the
// ★ ⇒ board with git's number. It went red on its own: one commit
// ★ ⇒ later, the count was one short — because a commit had been
// ★ ⇒ made. That is the point: a count in a document is a snapshot,
// ★ ⇒ and the snapshot rots the moment the tree moves.
//
// ★ ⇒ So the board does not carry the count. It carries the COMMAND
// ★ ⇒ that produces it, and the guard checks that the command is
// ★ ⇒ there — so a reader can always get the live number, and there
// ★ ⇒ is no number to rot.
var boardAheadCountRe = regexp.MustCompile(`领先\s*(\d+)\s*笔`)

// boardAheadCommandRe finds the command the board points the reader
// at for the live count.
var boardAheadCommandRe = regexp.MustCompile(`git rev-list --count origin/(develop|main)\.\.HEAD`)

// ★ THE DOCUMENTS THAT STATE THE GIT FACTS.
//
// The board and the KPI board both open with "where the repository
// stands", and both stated the same two facts — the remote tip and
// how far ahead the local tree is. Both went stale the same way.
//
// ★ ⇒ The KPI board is checked by the same two rules, because it is
// ★ ⇒ the same claim: it is the document the owner reads first.
var gitFactDocuments = []struct {
	// relPath is where the document lives.
	relPath string
	// localClaimRe finds its "the local tree is the remote" sentence.
	localClaimRe *regexp.Regexp
}{
	{relPath: filepath.Join("docs", "project-dashboard.html"), localClaimRe: boardLocalClaimRe},
	{relPath: filepath.Join("docs", "DEV-KPI.md"), localClaimRe: kpiLocalClaimRe},
}

// TestTheBoardDoesNotClaimTheLocalTreeIsTheRemote: the board must not
// say "本地 = 远端" while the local tip is ahead of the remote.
//
// ★ THE MUTATION THAT MAKES THIS RED.
//
// Commit one file, do not push, and leave the board's sentence alone.
// The board keeps saying the local tree IS the remote — which is the
// sentence the reader checks before believing that M4's sealing
// condition (remote tip = local tip) is met.
func TestTheBoardDoesNotClaimTheLocalTreeIsTheRemote(t *testing.T) {
	root := repoRoot(t)

	fact := gitFactOf(root, "origin/develop")
	if !fact.known {
		t.Skip("this clone has no origin/develop to compare with")
	}

	if fact.ahead == 0 {
		// The two really are the same commit; the documents may say so.
		return
	}

	for _, doc := range gitFactDocuments {
		text := readRepoFile(t, root, doc.relPath)
		if !doc.localClaimRe.MatchString(text) {
			continue
		}
		t.Fatalf("%s says the local tree IS the remote, but the local tip is "+
			"%d commit(s) ahead of origin/develop (%s).\n"+
			"A document that says the two are the same tells the reader that M4's "+
			"sealing condition (remote tip = local tip) is met when it is not.\n"+
			"Either push, or write the truth: 本地领先远端 %d 笔.",
			doc.relPath, fact.ahead, fact.remoteSHA[:7], fact.ahead)
	}
}

// TestTheBoardAheadCountMatchesGit: the number of commits the board
// states for "ahead of main" must be git's number.
//
// ★ WHY THE COUNT AND NOT THE SHA.
//
// The SHA of the remote tip is a fact about a moment that a reader
// cannot verify from the board — it changes. The COUNT is what
// drifts silently: "develop 领先 299 笔" was written when it was 299,
// and the tree moved, and the number stayed.
//
// ★ ⇒ ⇒ SO THE GUARD CHECKS THE SHAPE, NOT THE NUMBER.
//
// ★ ⇒ A document that carries a frozen count cannot be checked: the
// ★ ⇒ count is a snapshot, and it is wrong the moment the next commit
// ★ ⇒ lands. The first version of this guard compared the number with
// ★ ⇒ git's number and went red on its own, one commit later.
//
// ★ ⇒ What a document CAN carry is the COMMAND that produces the live
// ★ ⇒ number, and what it must NOT carry is a frozen one. So this
// ★ ⇒ guard refuses a frozen count and requires the command.
//
// ★ ⇒ THE MUTATION THAT MAKES THIS RED.
//
// Put "领先 299 笔" back into the board. Nothing else in the
// repository changes, and nothing else notices.
func TestTheBoardPointsAtTheCommandInsteadOfAFrozenCount(t *testing.T) {
	root := repoRoot(t)

	for _, doc := range gitFactDocuments {
		text := readRepoFile(t, root, doc.relPath)
		if m := boardAheadCountRe.FindStringSubmatch(text); m != nil {
			t.Fatalf("%s carries a frozen count: \"领先 %s 笔\".\n"+
				"A number in a document is a snapshot, and it rots the moment the tree "+
				"moves — that is how \"领先 299 笔\" outlived the commit it was true for.\n"+
				"Carry the command instead: git rev-list --count origin/main..HEAD",
				doc.relPath, m[1])
		}
		if !boardAheadCommandRe.MatchString(text) {
			t.Fatalf("%s states no count of commits ahead, and points the reader at no "+
				"command that produces one.\nThe document must either name the live "+
				"number's command (git rev-list --count origin/main..HEAD) or not claim "+
				"a number at all.", doc.relPath)
		}
	}
}
