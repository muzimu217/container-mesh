// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package main

// The board regions.
//
// ★ WHY THE BOARD HAS REGIONS.
//
// docs/project-dashboard.html shows the numbers of the acceptance ledger
// in more than one place: the stamp at the top of the page, the status
// card of the first screen, the milestone card. One of those places —
// the block between <!-- ledger:begin --> and <!-- ledger:end --> — is
// generated and guarded. The others were written by hand, and a
// hand-written number drifts: the ledger moved from ✔41 to ✔45 while
// the stamp kept saying "✔ 42 / ◐ 9" and the milestone card kept
// saying "✔ 41 / ◐ 10". Nothing caught it, because nothing compared
// them with anything.
//
// So the tool renders those numbers too, the board says where they
// belong, and a guard compares every marked region byte for byte with
// what the tool prints — the same shape as the ledger block.
//
// A region is a pair of comments and the bytes between them:
//
//	<!-- board:stamp:begin -->…<!-- board:stamp:end -->
//
// The markers may sit on their own lines (a whole card) or inside one
// line (a number inside a sentence). The BODY of a region is the bytes
// between the markers; when the markers are on their own lines, the
// newlines that end those lines are not part of the body.
//
// ★ WHAT IS NOT IN A REGION.
//
// The prose of the milestone cards — what each milestone delivered — is
// written by hand and stays that way. A region holds numbers and the
// labels that carry them; the sentences around them are the board's
// own words.

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// boardRelPath is where the board lives inside the repository.
var boardRelPath = filepath.Join("docs", "project-dashboard.html")

// boardFacts is everything the board's numbers are derived from.
//
// It is a plain value, computed once from the ledger, so that a region
// is a pure function of the ledger — the same ledger always renders the
// same bytes, and the board can be compared with the tool.
type boardFacts struct {
	total   tally
	guarded int
	// unproven counts the ✔ cells that have not been shown to be
	// load-bearing (no mutation record, no declared manual re-test).
	unproven int
}

// boardFactsOf derives the facts from the cells of a ledger.
func boardFactsOf(cells []cell, unproven []violation) boardFacts {
	f := boardFacts{unproven: len(unproven)}
	for _, c := range cells {
		f.total.add(c.mark)
		if c.mark == markPass && c.guarded {
			f.guarded++
		}
	}
	return f
}

// counts renders the four numbers as the board shows them.
func (f *boardFacts) counts() string {
	return fmt.Sprintf("✔ %d / ◐ %d / ✘ %d / 未验 %d", f.total.pass, f.total.part, f.total.fail, f.total.none)
}

// gap is the number of cells that still have to be shown to be passed
// before the grid is closed: the sealing condition is "✔ = 52".
func (f *boardFacts) gap() int {
	gap := wantCells - f.total.pass
	if gap < 0 {
		return 0
	}
	return gap
}

// percent is the share of the grid that is passed.
func (f *boardFacts) percent() string {
	return percent(f.total.pass, f.total.total())
}

// evidenceClause says whether every ✔ cell has been shown to be
// load-bearing.
//
// ★ THE CLAIM IS EARNED. A sentence that says "every ✔ cell carries a
// mutation record" is true only while the number of unproven cells is
// zero — so the sentence is chosen by the number, and the board never
// states it when it does not hold.
func (f *boardFacts) evidenceClause() string {
	if f.unproven == 0 {
		return fmt.Sprintf("<b>%d 个 ✔ 格全部有变异证据</b>（★ 缺证明 %d）", f.total.pass, f.unproven)
	}
	return fmt.Sprintf("<b>还有 %d 个 ✔ 格没有被证明是承重的</b>（★ 缺证明 %d）", f.unproven, f.unproven)
}

// boardRegion is one marked region of the board.
type boardRegion struct {
	name string
	// render returns the body of the region: the bytes that go between
	// the two markers.
	render func(*boardFacts) string
}

// boardRegions are the regions the tool owns, in the order they appear
// in the board.
//
// ★ THE LIST IS THE CONTRACT. A region that is not in this list is not
// checked, so a region is added here and nowhere else — and the guard
// refuses a board that carries a marker pair this list does not know,
// so a typo in a marker cannot quietly turn a region off.
var boardRegions = []boardRegion{
	{name: "stamp", render: renderStamp},
	{name: "first-screen", render: renderFirstScreen},
	{name: "milestone-progress", render: renderMilestoneProgress},
	{name: "milestone-note", render: renderMilestoneNote},
	{name: "milestone-ledger", render: renderMilestoneLedger},
}

// boardBegin is the marker that opens a region.
func boardBegin(name string) string { return "<!-- board:" + name + ":begin -->" }

// boardEnd is the marker that closes a region.
func boardEnd(name string) string { return "<!-- board:" + name + ":end -->" }

// findBoardRegion returns the region of that name.
func findBoardRegion(name string) (boardRegion, bool) {
	for _, r := range boardRegions {
		if r.name == name {
			return r, true
		}
	}
	return boardRegion{}, false
}

// renderStamp renders the ledger line of the stamp at the top of the
// board.
//
// It is the first thing the reader sees, and it was the worst offender:
// the stamp said "✔ 42 / ◐ 9 / 未验 1" while the ledger said "✔ 45 /
// ◐ 6 / ✘ 0 / 未验 1".
func renderStamp(f *boardFacts) string {
	return fmt.Sprintf("<b>%s</b>（离封口条件「✔ = %d」还差 <b>%d 格</b>）", f.counts(), wantCells, f.gap())
}

// renderFirstScreen renders the status card of the first screen.
//
// ★ THE FIRST SCREEN IS GENERATED, NOT DESCRIBED. The daily round
// notes under it keep their own numbers — they are the history of the
// rounds and they stay the board's own words — but the CURRENT state
// that opens the screen is read out of the ledger, so it cannot be
// stale without the guard going red.
func renderFirstScreen(f *boardFacts) string {
	var b strings.Builder
	b.WriteString("    <div class=\"card\" style=\"margin-bottom:12px\">\n")
	fmt.Fprintf(&b, "      <div class=\"section-head\" style=\"margin-bottom:4px\"><h3 style=\"margin:0;font-size:14px\">验收台账现值</h3><span class=\"pill yellow\">离封口还差 %d 格</span></div>\n", f.gap())
	fmt.Fprintf(&b, "      <div class=\"progress\"><i style=\"width:%s\"></i></div>\n", f.percent())
	fmt.Fprintf(&b, "      <p class=\"muted\" style=\"font-size:12px;margin:8px 0 0\">%s · 共 %d 格 · %d 格带 CI 守卫<br>%s<br>数据来自 docs/design/M4-ACCEPTANCE.md §10（<code>go run ./tools/acceptance board</code>）</p>\n",
		f.counts(), f.total.total(), f.guarded, f.evidenceClause())
	b.WriteString("    </div>")
	return b.String()
}

// renderMilestoneProgress renders the progress bar of the milestone
// card.
//
// The bar is the ledger's share of the grid, so it is the ledger's
// number and not a hand-typed percentage.
func renderMilestoneProgress(f *boardFacts) string {
	return fmt.Sprintf("<div class=\"progress\"><i style=\"width:%s\"></i></div>", f.percent())
}

// renderMilestoneNote renders the line under the milestone card's
// progress bar: what the bar means, in numbers.
func renderMilestoneNote(f *boardFacts) string {
	evidence := fmt.Sprintf("★ <b>而 %d 个 ✔ 格现在每一格都带实测的变异证据</b>（★ 缺证明 %d）。", f.total.pass, f.unproven)
	if f.unproven > 0 {
		evidence = fmt.Sprintf("★ <b>而还有 %d 个 ✔ 格没有被证明是承重的</b>（★ 缺证明 %d）。", f.unproven, f.unproven)
	}
	return fmt.Sprintf("    <p class=\"muted\" style=\"margin:4px 0 0;font-size:11px\">进度条 = 验收台账已证实的格数（%d / %d = %s）；%s</p>",
		f.total.pass, f.total.total(), f.percent(), evidence)
}

// renderMilestoneLedger renders the ledger line of the milestone card:
// the current four numbers and the number of cells still missing.
func renderMilestoneLedger(f *boardFacts) string {
	return fmt.Sprintf("<b>现值 %s</b>（离封口还差 <b>%d 格</b>）· %s", f.counts(), f.gap(), f.evidenceClause())
}

// extractBoardRegion returns the body of a marked region: the bytes
// between the two markers.
//
// The body is taken BYTE for byte, so the fragment the tool prints is
// pasted as it is and the board and the tool cannot drift apart
// silently.
//
// When the markers sit on their own lines, the newlines that end those
// lines are not part of the body — so the body of a block region is
// the lines between the marker lines, and the body of a region inside
// one line is the bytes between the markers.
func extractBoardRegion(text, name string) (body string, ok bool) {
	begin, end := boardBegin(name), boardEnd(name)
	i := strings.Index(text, begin)
	if i < 0 {
		return "", false
	}
	rest := text[i+len(begin):]
	j := strings.Index(rest, end)
	if j < 0 {
		return "", false
	}
	raw := rest[:j]
	if strings.HasPrefix(raw, "\n") && strings.HasSuffix(raw, "\n") {
		raw = raw[1 : len(raw)-1]
	}
	return raw, true
}

// countMarkers returns how many times a marker appears in the text.
func countMarkers(text, marker string) int {
	return strings.Count(text, marker)
}

// replaceBoardRegion writes a new body into a marked region and returns
// the new text.
//
// The shape of the region is kept: a block region keeps its newlines,
// a region inside one line keeps being inside one line.
func replaceBoardRegion(text, name, body string) (string, error) {
	begin, end := boardBegin(name), boardEnd(name)
	i := strings.Index(text, begin)
	if i < 0 {
		return "", fmt.Errorf("the board has no %s", begin)
	}
	rest := text[i+len(begin):]
	j := strings.Index(rest, end)
	if j < 0 {
		return "", fmt.Errorf("the board has no %s", end)
	}
	raw := rest[:j]
	newRaw := body
	if strings.HasPrefix(raw, "\n") && strings.HasSuffix(raw, "\n") {
		newRaw = "\n" + body + "\n"
	}
	return text[:i+len(begin)] + newRaw + rest[j:], nil
}

// cmdBoard prints — or writes — the board's generated regions.
//
// ★ THE COMMAND DOES NOT CHANGE THE `dashboard` COMMAND. The ledger
// block has its own command and its own guard, and that command's
// output is compared byte for byte by the CI: adding regions to it
// would have moved a block that is already guarded. So this is a new
// command, and the two never share a byte.
//
// Usage:
//
//	go run ./tools/acceptance board                 # every region, with headers
//	go run ./tools/acceptance board --list          # the names of the regions
//	go run ./tools/acceptance board --region stamp  # the body of one region
//	go run ./tools/acceptance board --write         # rewrite the board in place
func cmdBoard(args []string, stdout io.Writer) error {
	fs := newFlagSet("board")
	doc := docFlag(fs)
	list := fs.Bool("list", false, "print the names of the regions")
	region := fs.String("region", "", "print the body of one region")
	write := fs.Bool("write", false, "rewrite the marked regions of the board")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return &usageError{errors.New("board takes no positional argument")}
	}
	if *region != "" && *write {
		return &usageError{errors.New("--region and --write cannot be combined")}
	}
	if *region != "" && *list {
		return &usageError{errors.New("--region and --list cannot be combined")}
	}
	if *list {
		for _, r := range boardRegions {
			fmt.Fprintln(stdout, r.name)
		}
		return nil
	}

	root, err := findRepoRoot("")
	if err != nil {
		return err
	}
	parsed, _, cells, violations, err := load(*doc)
	if err != nil {
		return err
	}
	if len(violations) > 0 {
		return &ledgerError{violations: violations}
	}
	facts := boardFactsOf(cells, parsed.unproven)

	if *region != "" {
		r, ok := findBoardRegion(*region)
		if !ok {
			return &usageError{fmt.Errorf("no region is named %q", *region)}
		}
		fmt.Fprint(stdout, r.render(&facts))
		return nil
	}

	if *write {
		return writeBoard(root, &facts, stdout)
	}

	for _, r := range boardRegions {
		fmt.Fprintf(stdout, "===== board:%s =====\n", r.name)
		fmt.Fprint(stdout, r.render(&facts))
		fmt.Fprintln(stdout)
	}
	return nil
}

// writeBoard rewrites every marked region of the board in place.
//
// The file is written through a temporary file and a rename, so a
// failure never leaves half a board behind.
func writeBoard(root string, facts *boardFacts, stdout io.Writer) error {
	path := filepath.Join(root, boardRelPath)
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	text := string(raw)
	for _, r := range boardRegions {
		text, err = replaceBoardRegion(text, r.name, r.render(facts))
		if err != nil {
			return fmt.Errorf("%s: %w", boardRelPath, err)
		}
	}
	if text == string(raw) {
		fmt.Fprintf(stdout, "ok %s: %d region(s), already up to date\n", boardRelPath, len(boardRegions))
		return nil
	}
	if err := writeFileAtomic(path, []byte(text)); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "wrote %s: %d region(s) regenerated\n", boardRelPath, len(boardRegions))
	return nil
}
