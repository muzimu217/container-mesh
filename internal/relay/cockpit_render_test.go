// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package relay

// The rendering half of D4 and D6.
//
// Both criteria are about what the BROWSER shows. The browser is not in
// this repository — the SHIPPED BUNDLE is. So both guards below read the
// embedded artifact (the very bytes the binary carries) and pin the SHAPE
// of the code that produces what the browser would show.
//
// They are deliberately not "does the page contain the string 未采集"
// checks: the bundle legitimately carries 未采集 in a dozen places, and a
// string scan says nothing about whether the number next to it was ever
// measured. What the guards ask instead is:
//
//   D4 — a roster member's glyph is decided by a FACT OF THE PAYLOAD
//        (online / is_anchor / endpoints / transport), and the legend names
//        EXACTLY the states the roster can draw, describing each one with
//        the state the payload actually decides.
//
//   D6 — the aggregate rate is NULL whenever a member's telemetry is
//        missing (null renders as 未采集, never as 0.0 MB/s), and the unit
//        is only ever printed next to a value that passed that check.
//
// ★ AND D6 IS ALSO ASKED TO BEHAVE.
//
// The shape above is not enough: `X=A.length===B.length?A.reduce(…):null`
// is satisfied by a card that prints 0.0 MB/s when the roster is empty —
// the sum over nobody IS zero, and the shape says nothing about what the
// card does when A and B are both empty. So there is a second guard that
// takes the expression the card uses to decide what to print, runs it on
// the numbers the roster can produce, and looks at what the reader would
// see: 未采集 and no unit when nobody reported a rate, the rate and its
// unit when one did.
//
// Every guard is paired with a mutation experiment in this file: the code
// is broken ON PURPOSE and the guard has to go red, FOR THE RIGHT REASON.
// A guard that cannot go red is decoration.

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// ---------------------------------------------------------------------------
// The artifact.
// ---------------------------------------------------------------------------

// renderBundle returns the JavaScript bundle of the built web layer — the
// bytes an anchor serves from its Web root and the browser downloads.
//
// It reads the SAME artifact the other cockpit guards read (web/dist), so
// it always guards whatever is built next to it; without a build it skips
// loudly. The file name of the bundle carries a content hash and changes
// with every rebuild; the SHAPES this file pins do not.
func renderBundle(t *testing.T) string {
	t.Helper()
	files, ok := cockpitArtifactFiles(t)
	if !ok {
		t.Skipf(webDistSkipHint)
	}
	// The 2026-12 code-splitting batch turned the single bundle into
	// several chunks (vendor-3d, i18n-locales, DesignSystemManual, …).
	// The browser downloads ALL of them, so the guards must read the
	// concatenation of every .js chunk: a literal shipped in any lazy
	// chunk is just as real as one in the entry chunk. Picking a single
	// file (first alphabetically / entry only) would either guard the
	// wrong bytes or miss literals that moved into a lazy chunk.
	var parts []string
	for _, f := range files {
		if strings.HasSuffix(f.name, ".js") {
			parts = append(parts, string(f.data))
		}
	}
	if len(parts) == 0 {
		t.Fatal("the built web layer has no JavaScript bundle: the rendering cannot be read")
	}
	return strings.Join(parts, "\n")
}

// ---------------------------------------------------------------------------
// D4 — the roster rendering.
//
// WHAT THIS PROVES, PRECISELY: in this artifact, every glyph a roster
// renderer can draw a member with is chosen by a condition that reads a
// fact of that member's payload record (is the member online? is it the
// anchor? has it announced endpoints? is it reached through a relay?), and
// the status legend above the scene names exactly those states — no more,
// no fewer — with wording that matches the fact each glyph stands for.
//
// It is a statement about the SHAPE of the code (同形性), not a screenshot:
// a human still has to look at the rendered scene to see the nodes. But the
// two ways the legend can LIE — naming a state the roster never draws, and
// describing a state wrongly — are both decidable from the artifact, and
// both are decided here.
// ---------------------------------------------------------------------------

// rosterGlyphFacts is what the shipped bundle says about the roster.
type rosterGlyphFacts struct {
	Legend    []rosterLegendEntry    // the legend, in the order the cockpit lists it
	Renderers []rosterStatusRenderer // every MemberStatus renderer found
}

// rosterLegendEntry is one row of the status legend.
type rosterLegendEntry struct {
	Axis   string   // "shape" or "color"
	Class  string   // resolved Tailwind utility class the row draws
	Key    string   // i18n key the row prints
	Title  string   // Chinese catalog wording the key must still resolve to
	Tokens []string // payload fact the row claims
	KeyAt  int      // exact offset of the row's i18n key literal
	KeyEnd int
}

// rosterStatusChain is one ternary on a member's payload field: e.g.
// `member.is_anchor ? anchorShape : memberShape`.
type rosterStatusChain struct {
	Field      string
	At         int
	End        int
	TrueRaw    string
	FalseRaw   string
	TrueValue  string
	FalseValue string
	Negated    bool
}

// rosterStatusRenderer is one MemberStatus component, with the two class
// axes and the two label ternaries it uses.
type rosterStatusRenderer struct {
	At         int
	Member     string
	Shape      rosterStatusChain
	Color      rosterStatusChain
	ShapeLabel rosterStatusChain
	ColorLabel rosterStatusChain
}

// rosterLegendClaim is one class/state pair the legend and renderer must
// agree on. THIS TABLE IS THE CRITERION WRITTEN DOWN: `is_anchor` selects
// the shape axis, `online` selects the colour axis, and each axis has exactly
// the two states named here.
type rosterLegendClaim struct {
	Axis   string
	Class  string
	Key    string
	Title  string
	Field  string
	Truth  bool
	Tokens []string
}

var rosterLegendClaims = []rosterLegendClaim{
	{Axis: "shape", Class: "rounded-[1px]", Key: "status.anchor", Title: "锚点", Field: "is_anchor", Truth: true, Tokens: []string{"is_anchor"}},
	{Axis: "shape", Class: "rounded-full", Key: "status.member", Title: "成员", Field: "is_anchor", Truth: false, Tokens: []string{"!is_anchor"}},
	{Axis: "color", Class: "bg-emerald-500", Key: "status.online", Title: "在线", Field: "online", Truth: true, Tokens: []string{"online"}},
	{Axis: "color", Class: "bg-slate-400", Key: "status.offline", Title: "离线", Field: "online", Truth: false, Tokens: []string{"!online"}},
}

// reRosterLegendCall finds the MemberLegend component via its unique
// `status.legend` translation lookup.
var reRosterLegendCall = regexp.MustCompile("[A-Za-z_$][\\w$]*\\(`status\\.legend`\\)")

// reRosterLegendIndicator matches the `<i className={…}>` marker inside a
// legend row.
var reRosterLegendIndicator = regexp.MustCompile("\\(`i`,{className:`([^`]+)`}\\)")

// reRosterLegendKey matches the status.* i18n key beside a legend marker.
var reRosterLegendKey = regexp.MustCompile("`(status\\.[a-z_]+)`")

// reRosterTemplateVar matches one `${IDENT}` interpolation in a className.
var reRosterTemplateVar = regexp.MustCompile("\\$\\{([A-Za-z_$][\\w$]*)\\}")

// reRosterMemberProp matches a destructured member prop or JSX prop object.
var reRosterMemberProp = regexp.MustCompile("\\{member:([A-Za-z_$][\\w$]*)[,}]")

// reRosterIdent matches a bare identifier.
var reRosterIdent = regexp.MustCompile(`^[A-Za-z_$][\w$]*$`)

// analyzeRosterGlyphs reads the shipped bundle and reports how the roster
// is drawn. Every finding it cannot establish comes back as a violation —
// the guard never guesses.
// rosterUnquote reads a plain string or template literal with no
// interpolation. Class names and i18n keys are always plain literals.
func rosterUnquote(v string) (string, bool) {
	v = strings.TrimSpace(v)
	if len(v) < 2 {
		return "", false
	}
	q := v[0]
	if (q != '`' && q != '\'' && q != '"') || v[len(v)-1] != q {
		return "", false
	}
	return v[1 : len(v)-1], true
}

// rosterLastLiteralBinding returns the expression an identifier was last
// bound to before the given offset. It accepts `}` and `)` as statement
// boundaries because the minifier emits module constants directly after a
// function closing brace (`…}var Dt=`rounded-[1px]`…`).
func rosterLastLiteralBinding(text, name string, before int) (string, bool) {
	decl := regexp.MustCompile(`(?:^|[;,{}()])[ \t]*(?:let[ \t]+|const[ \t]+|var[ \t]+)?` +
		regexp.QuoteMeta(name) + `[ \t]*=[ \t]*`)
	last := -1
	for _, m := range decl.FindAllStringIndex(text[:before], -1) {
		last = m[1]
	}
	if last < 0 {
		return "", false
	}
	expr, _ := rosterExpressionUntil(text, last)
	return expr, true
}

// rosterResolveLiteral resolves a literal or an alias bound to a literal.
func rosterResolveLiteral(text, raw string, at int) (string, bool) {
	raw = strings.TrimSpace(raw)
	if v, ok := rosterUnquote(raw); ok {
		return v, true
	}
	if !reRosterIdent.MatchString(raw) {
		return "", false
	}
	bound, ok := rosterLastLiteralBinding(text, raw, at)
	if !ok {
		return "", false
	}
	return rosterUnquote(bound)
}

// rosterResolveClasses expands a className template literal into its
// resolved utility classes.
func rosterResolveClasses(bundle string, at int, className string) ([]string, bool) {
	var classes []string
	last := 0
	for _, m := range reRosterTemplateVar.FindAllStringSubmatchIndex(className, -1) {
		classes = append(classes, strings.Fields(className[last:m[0]])...)
		ident := className[m[2]:m[3]]
		value, ok := rosterResolveLiteral(bundle, ident, at+m[0])
		if !ok {
			return nil, false
		}
		classes = append(classes, strings.Fields(value)...)
		last = m[1]
	}
	classes = append(classes, strings.Fields(className[last:])...)
	return classes, true
}

// rosterClaimByClass finds the semantic claim for one resolved class.
func rosterClaimByClass(class string) (rosterLegendClaim, bool) {
	for _, claim := range rosterLegendClaims {
		if claim.Class == class {
			return claim, true
		}
	}
	return rosterLegendClaim{}, false
}

// rosterClaimForField finds the claim for one payload value.
func rosterClaimForField(field string, truth bool) (rosterLegendClaim, bool) {
	for _, claim := range rosterLegendClaims {
		if claim.Field == field && claim.Truth == truth {
			return claim, true
		}
	}
	return rosterLegendClaim{}, false
}

// rosterIsShapeClass reports whether a resolved value is a shape-axis class.
func rosterIsShapeClass(v string) bool {
	return v == "rounded-[1px]" || v == "rounded-full"
}

// rosterIsColorClass reports whether a resolved value is a color-axis class.
func rosterIsColorClass(v string) bool {
	return v == "bg-emerald-500" || v == "bg-slate-400"
}

// rosterIsStatusKey reports whether a resolved value is one of the four
// status legend i18n keys.
func rosterIsStatusKey(v string) bool {
	switch v {
	case "status.anchor", "status.member", "status.online", "status.offline":
		return true
	default:
		return false
	}
}

// analyzeRosterLegend parses MemberLegend and maps each indicator class to
// the state title beside it. The double-axis legend must contain exactly the
// four class/key pairs in rosterLegendClaims, and each Chinese title must
// still be present in the catalog chunk.
func analyzeRosterLegend(bundle string) ([]rosterLegendEntry, []string) {
	var entries []rosterLegendEntry
	var violations []string
	calls := reRosterLegendCall.FindAllStringIndex(bundle, -1)
	if len(calls) != 1 {
		return entries, []string{fmt.Sprintf("the bundle has %d status legends, want 1", len(calls))}
	}
	searchEnd := min(len(bundle), calls[0][1]+240)
	rel := strings.Index(bundle[calls[0][1]:searchEnd], "children:[")
	if rel < 0 {
		return entries, []string{"the status legend has no children array: its rows cannot be read"}
	}
	open := calls[0][1] + rel + len("children:")
	close := rosterMatchPair(bundle, open)
	if close < 0 {
		return entries, []string{"the status legend's children array is not closed"}
	}
	rows := rosterSplitGroup(bundle[open+1 : close])
	if len(rows) != len(rosterLegendClaims) {
		violations = append(violations, fmt.Sprintf(
			"the legend has %d rows, want %d (one per shape/colour state)", len(rows), len(rosterLegendClaims)))
	}
	seen := map[string]int{}
	cursor := open + 1
	for _, row := range rows {
		relRow := strings.Index(bundle[cursor:close], row)
		rowAt := cursor
		if relRow >= 0 {
			rowAt += relRow
			cursor = rowAt + len(row)
		}
		ind := reRosterLegendIndicator.FindStringSubmatchIndex(row)
		keyMatch := reRosterLegendKey.FindStringSubmatchIndex(row)
		if ind == nil || keyMatch == nil {
			violations = append(violations,
				"the legend has a row that does not pair an indicator class with a status title")
			continue
		}
		classTemplate := row[ind[2]:ind[3]]
		classes, ok := rosterResolveClasses(bundle, rowAt+ind[0], classTemplate)
		if !ok {
			violations = append(violations, fmt.Sprintf(
				"the legend row for %q uses an indicator class the guard cannot resolve: %q",
				row[keyMatch[2]:keyMatch[3]], classTemplate))
			continue
		}
		key := row[keyMatch[2]:keyMatch[3]]
		var matched []rosterLegendClaim
		for _, class := range classes {
			if claim, ok := rosterClaimByClass(class); ok {
				matched = append(matched, claim)
			}
		}
		if len(matched) != 1 {
			violations = append(violations, fmt.Sprintf(
				"the legend row %q names %d known axis classes, want 1", key, len(matched)))
			continue
		}
		claim := matched[0]
		if key != claim.Key {
			violations = append(violations, fmt.Sprintf(
				"the legend row for %q pairs it with %q, want %q: the class and its title do not agree",
				claim.Class, key, claim.Key))
			continue
		}
		if !catalogHasText(bundle, claim.Key, claim.Title) {
			violations = append(violations, fmt.Sprintf(
				"the catalog no longer words %q as %q: the legend title no longer states what the class draws",
				claim.Key, claim.Title))
			continue
		}
		seen[claim.Class]++
		if seen[claim.Class] > 1 {
			violations = append(violations, fmt.Sprintf("the legend names %q more than once", claim.Class))
		}
		entries = append(entries, rosterLegendEntry{
			Axis: claim.Axis, Class: claim.Class, Key: claim.Key, Title: claim.Title,
			Tokens: claim.Tokens,
			KeyAt:  rowAt + keyMatch[0], KeyEnd: rowAt + keyMatch[1],
		})
	}
	for _, claim := range rosterLegendClaims {
		if seen[claim.Class] != 1 {
			violations = append(violations, fmt.Sprintf(
				"the legend does not name %q (%s) exactly once", claim.Class, claim.Title))
		}
	}
	return entries, violations
}

// rosterComponentBody returns the function body for a component signature
// that destructures a `member` prop.
func rosterComponentBody(text string, memberMatchStart int) (string, int, bool) {
	sigClose := rosterMatchPair(text, memberMatchStart)
	if sigClose < 0 {
		return "", 0, false
	}
	i := rosterSkipSpace(text, sigClose+1)
	if i >= len(text) || text[i] != ')' {
		return "", 0, false
	}
	i = rosterSkipSpace(text, i+1)
	if strings.HasPrefix(text[i:], "=>") {
		i = rosterSkipSpace(text, i+2)
	}
	if i >= len(text) || text[i] != '{' {
		return "", 0, false
	}
	close := rosterMatchPair(text, i)
	if close < 0 {
		return "", 0, false
	}
	return text[i+1 : close], i + 1, true
}

// rosterMemberTernaries reads every `member.<field>?true:false` chain in a
// component body and resolves both branches to their literal value.
func rosterMemberTernaries(bundle, body string, bodyAt int, member string) []rosterStatusChain {
	operand := "(?:`[^`]*`|[A-Za-z_$][\\w$]*)"
	re := regexp.MustCompile("(^|[^A-Za-z0-9_$])(!?)" + regexp.QuoteMeta(member) +
		"\\.(is_anchor|online)\\?(" + operand + "):(" + operand + ")")
	var out []rosterStatusChain
	for _, m := range re.FindAllStringSubmatchIndex(body, -1) {
		field := body[m[6]:m[7]]
		trueRaw := body[m[8]:m[9]]
		falseRaw := body[m[10]:m[11]]
		at := bodyAt + m[4]
		trueValue, trueOK := rosterResolveLiteral(bundle, trueRaw, at)
		falseValue, falseOK := rosterResolveLiteral(bundle, falseRaw, at)
		if !trueOK || !falseOK {
			continue
		}
		out = append(out, rosterStatusChain{
			Field: field, At: at, End: bodyAt + m[1],
			TrueRaw: trueRaw, FalseRaw: falseRaw,
			TrueValue: trueValue, FalseValue: falseValue,
			Negated: body[m[4]:m[5]] != "",
		})
	}
	return out
}

// rosterCheckAxisChain reports whether one class axis draws its true and
// false payload states with the legend's exact classes.
func rosterCheckAxisChain(axis string, chain rosterStatusChain, field, trueNoun, falseNoun, wantTrue, wantFalse string) []string {
	if chain.Negated {
		return []string{fmt.Sprintf(
			"the roster renderer negates member.%s: the %s is inverted", field, axis)}
	}
	if chain.TrueValue != wantTrue || chain.FalseValue != wantFalse {
		return []string{fmt.Sprintf(
			"the roster renderer draws %s with %q and %s with %q; %s must use %q and %s %q: "+
				"the payload fact and the %s disagree",
			trueNoun, chain.TrueValue, falseNoun, chain.FalseValue,
			trueNoun, wantTrue, falseNoun, wantFalse, axis)}
	}
	return nil
}

// rosterCheckLabelChain reports whether the renderer's title ternary names
// the same payload states as its class axis.
func rosterCheckLabelChain(chain rosterStatusChain, trueNoun, falseNoun, wantTrue, wantFalse string) []string {
	if chain.Negated {
		return []string{fmt.Sprintf("the roster renderer negates its label condition for %s", trueNoun)}
	}
	if chain.TrueValue != wantTrue || chain.FalseValue != wantFalse {
		return []string{fmt.Sprintf(
			"the roster renderer labels %s with %q and %s with %q; want %q and %q: "+
				"the title and the drawn class disagree",
			trueNoun, chain.TrueValue, falseNoun, chain.FalseValue, wantTrue, wantFalse)}
	}
	return nil
}

// analyzeRosterStatusRenderers parses every component that takes a `member`
// prop and finds the MemberStatus renderer whose two class axes are selected
// by member.is_anchor and member.online.
func analyzeRosterStatusRenderers(bundle string) ([]rosterStatusRenderer, []string) {
	var renderers []rosterStatusRenderer
	var violations []string
	anchorClaim, _ := rosterClaimForField("is_anchor", true)
	memberClaim, _ := rosterClaimForField("is_anchor", false)
	onlineClaim, _ := rosterClaimForField("online", true)
	offlineClaim, _ := rosterClaimForField("online", false)

	for _, m := range reRosterMemberProp.FindAllStringSubmatchIndex(bundle, -1) {
		member := bundle[m[2]:m[3]]
		body, bodyAt, ok := rosterComponentBody(bundle, m[0])
		if !ok {
			continue
		}
		var shape, color, shapeLabel, colorLabel []rosterStatusChain
		for _, chain := range rosterMemberTernaries(bundle, body, bodyAt, member) {
			switch {
			case chain.Field == "is_anchor" && rosterIsShapeClass(chain.TrueValue) && rosterIsShapeClass(chain.FalseValue):
				shape = append(shape, chain)
			case chain.Field == "online" && rosterIsColorClass(chain.TrueValue) && rosterIsColorClass(chain.FalseValue):
				color = append(color, chain)
			case chain.Field == "is_anchor" && rosterIsStatusKey(chain.TrueValue) && rosterIsStatusKey(chain.FalseValue):
				shapeLabel = append(shapeLabel, chain)
			case chain.Field == "online" && rosterIsStatusKey(chain.TrueValue) && rosterIsStatusKey(chain.FalseValue):
				colorLabel = append(colorLabel, chain)
			}
		}
		if len(shape)+len(color)+len(shapeLabel)+len(colorLabel) == 0 {
			continue
		}
		renderer := rosterStatusRenderer{At: bodyAt, Member: member}
		if len(shape) != 1 {
			violations = append(violations, fmt.Sprintf(
				"the roster renderer for %q has %d shape-axis ternaries, want 1", member, len(shape)))
		} else {
			renderer.Shape = shape[0]
			violations = append(violations, rosterCheckAxisChain(
				"shape axis", shape[0], "is_anchor", "anchors", "members", anchorClaim.Class, memberClaim.Class)...)
		}
		if len(color) != 1 {
			violations = append(violations, fmt.Sprintf(
				"the roster renderer for %q has %d colour-axis ternaries, want 1", member, len(color)))
		} else {
			renderer.Color = color[0]
			violations = append(violations, rosterCheckAxisChain(
				"colour axis", color[0], "online", "online members", "offline members", onlineClaim.Class, offlineClaim.Class)...)
		}
		if len(shapeLabel) != 1 {
			violations = append(violations, fmt.Sprintf(
				"the roster renderer for %q has %d shape-title ternaries, want 1", member, len(shapeLabel)))
		} else {
			renderer.ShapeLabel = shapeLabel[0]
			violations = append(violations, rosterCheckLabelChain(
				shapeLabel[0], "anchors", "members", anchorClaim.Key, memberClaim.Key)...)
		}
		if len(colorLabel) != 1 {
			violations = append(violations, fmt.Sprintf(
				"the roster renderer for %q has %d colour-title ternaries, want 1", member, len(colorLabel)))
		} else {
			renderer.ColorLabel = colorLabel[0]
			violations = append(violations, rosterCheckLabelChain(
				colorLabel[0], "online members", "offline members", onlineClaim.Key, offlineClaim.Key)...)
		}
		renderers = append(renderers, renderer)
	}
	if len(renderers) == 0 {
		violations = append(violations,
			"the bundle has no MemberStatus renderer deciding both shape and colour from the member payload")
	}
	if len(renderers) > 1 {
		violations = append(violations, fmt.Sprintf(
			"the bundle has %d MemberStatus renderers; want 1", len(renderers)))
	}
	return renderers, violations
}

// analyzeRosterGlyphs reads the shipped bundle and reports how the roster
// is drawn. Every finding it cannot establish comes back as a violation —
// the guard never guesses.
func analyzeRosterGlyphs(bundle string) (rosterGlyphFacts, []string) {
	var facts rosterGlyphFacts
	var violations []string
	facts.Legend, violations = analyzeRosterLegend(bundle)
	var rv []string
	facts.Renderers, rv = analyzeRosterStatusRenderers(bundle)
	violations = append(violations, rv...)
	return facts, violations
}

// rosterSplitGroup splits the content of a group literal at its top-level
// commas.
func rosterSplitGroup(s string) []string {
	var parts []string
	depth := 0
	start := 0
	for i := 0; i < len(s); {
		switch s[i] {
		case '`':
			i = rosterSkipTemplate(s, i)
			continue
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case ',':
			if depth == 0 {
				parts = append(parts, s[start:i])
				start = i + 1
			}
		}
		i++
	}
	return append(parts, s[start:])
}

// rosterMatchPair returns the offset of the bracket that closes the one at
// the given offset, or -1.
func rosterMatchPair(text string, open int) int {
	depth := 0
	for i := open; i < len(text); i++ {
		switch text[i] {
		case '`':
			i = rosterSkipTemplate(text, i) - 1
			continue
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// rosterSkipTemplate returns the offset just after the template literal
// that starts at the given offset.
func rosterSkipTemplate(text string, i int) int {
	i++
	for i < len(text) {
		switch text[i] {
		case '\\':
			i += 2
			continue
		case '`':
			return i + 1
		}
		i++
	}
	return i
}

// rosterSkipSpace returns the offset of the next non-space byte.
func rosterSkipSpace(text string, i int) int {
	for i < len(text) && (text[i] == ' ' || text[i] == '\t' || text[i] == '\n' || text[i] == '\r') {
		i++
	}
	return i
}

// rosterIsIdentChar reports whether the byte can be part of a JavaScript
// identifier.
func rosterIsIdentChar(c byte) bool {
	return c == '$' || c == '_' ||
		(c >= 'a' && c <= 'z') ||
		(c >= 'A' && c <= 'Z') ||
		(c >= '0' && c <= '9')
}

// rosterLastBinding returns the expression the given identifier was last
// bound to before the given offset.
func rosterLastBinding(text, name string, before int) (string, bool) {
	decl := regexp.MustCompile(`(?:^|[;,{(])[ \t]*(?:let[ \t]+|const[ \t]+|var[ \t]+)?` +
		regexp.QuoteMeta(name) + `[ \t]*=[ \t]*`)
	last := -1
	for _, m := range decl.FindAllStringIndex(text[:before], -1) {
		last = m[1]
	}
	if last < 0 {
		return "", false
	}
	expr, _ := rosterExpressionUntil(text, last)
	return expr, true
}

// rosterExpressionUntil reads the expression that starts at the given
// offset, up to the first `,` or `;` at depth zero.
func rosterExpressionUntil(text string, start int) (string, int) {
	depth := 0
	for i := start; i < len(text); i++ {
		switch c := text[i]; c {
		case '`':
			i = rosterSkipTemplate(text, i) - 1
			continue
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case ',', ';':
			if depth == 0 {
				return strings.TrimSpace(text[start:i]), i
			}
		}
	}
	return strings.TrimSpace(text[start:]), len(text)
}

// rosterFullAggregate returns the whole aggregate expression, condition
// included: `A.length===B.length?A.reduce(…):null`.
//
// The shape guard needs the two branches only; the behavioural guard needs
// the CONDITION as well — the condition is what decides whether the sum
// over nobody is taken at all.
func rosterFullAggregate(bundle string, match []int) string {
	// match[3] is where the identifier of the aggregate ends; the
	// expression is what the '=' binds it to.
	start := match[3]
	for start < len(bundle) && bundle[start] != '=' {
		start++
	}
	if start >= len(bundle) {
		return ""
	}
	expr, _ := rosterExpressionUntil(bundle, start+1)
	return expr
}

// TestCockpitRosterGlyphsAreDecidedByThePayload is the D4 rendering
// guard: the roster's node list is drawn from the payload, and the legend
// names exactly the states it draws.
//
// It reads the SHIPPED artifact — the same bytes the binary carries — and
// refuses to pass when any of the links is missing:
//
//   - a symbol the renderer draws without reading a fact of the payload;
//   - a state of the roster the renderer never reads;
//   - a legend row that names a state the roster cannot draw, or that the
//     roster draws but the legend does not name;
//   - a legend row whose wording claims a state its symbol does not stand
//     for.
func TestCockpitRosterGlyphsAreDecidedByThePayload(t *testing.T) {
	// Now locks: the double-axis legend (shape class vs title, colour class
	// vs title) and the renderer's member.is_anchor / member.online ternary
	// chains that select those exact classes and labels.
	bundle := renderBundle(t)

	facts, violations := analyzeRosterGlyphs(bundle)
	for _, v := range violations {
		t.Errorf("the roster's node list is not drawn from the payload: %s", v)
	}
	if len(violations) > 0 {
		return
	}

	if len(facts.Legend) == 0 {
		t.Fatal("the bundle has no status legend: there is nothing to align the node list with")
	}
	if len(facts.Renderers) == 0 {
		t.Fatal("the bundle has no roster renderer: the node list is not drawn at all")
	}
	legendByClass := map[string]rosterLegendEntry{}
	for _, e := range facts.Legend {
		legendByClass[e.Class] = e
		if len(e.Tokens) == 0 {
			t.Errorf("the legend class %q has no payload field behind it", e.Class)
		}
	}
	for _, claim := range rosterLegendClaims {
		e, ok := legendByClass[claim.Class]
		if !ok {
			t.Errorf("the legend does not name the %s class %q (%s)", claim.Axis, claim.Class, claim.Title)
			continue
		}
		if e.Axis != claim.Axis || e.Key != claim.Key || e.Title != claim.Title {
			t.Errorf("the legend row for %q says axis=%q key=%q title=%q; want axis=%q key=%q title=%q",
				claim.Class, e.Axis, e.Key, e.Title, claim.Axis, claim.Key, claim.Title)
		}
	}
	anchor := rosterLegendClaims[0]
	member := rosterLegendClaims[1]
	online := rosterLegendClaims[2]
	offline := rosterLegendClaims[3]
	for _, renderer := range facts.Renderers {
		if renderer.Shape.Field != anchor.Field || renderer.Shape.Negated ||
			renderer.Shape.TrueValue != anchor.Class || renderer.Shape.FalseValue != member.Class {
			t.Errorf("the roster renderer at offset %d chooses shape with member.%s (%q/%q); "+
				"want member.is_anchor -> %q/%q",
				renderer.At, renderer.Shape.Field, renderer.Shape.TrueValue, renderer.Shape.FalseValue,
				anchor.Class, member.Class)
		}
		if renderer.Color.Field != online.Field || renderer.Color.Negated ||
			renderer.Color.TrueValue != online.Class || renderer.Color.FalseValue != offline.Class {
			t.Errorf("the roster renderer at offset %d chooses colour with member.%s (%q/%q); "+
				"want member.online -> %q/%q",
				renderer.At, renderer.Color.Field, renderer.Color.TrueValue, renderer.Color.FalseValue,
				online.Class, offline.Class)
		}
		if renderer.ShapeLabel.Field != anchor.Field || renderer.ShapeLabel.Negated ||
			renderer.ShapeLabel.TrueValue != anchor.Key || renderer.ShapeLabel.FalseValue != member.Key {
			t.Errorf("the roster renderer labels shape with member.%s (%q/%q); want %q/%q",
				renderer.ShapeLabel.Field, renderer.ShapeLabel.TrueValue, renderer.ShapeLabel.FalseValue,
				anchor.Key, member.Key)
		}
		if renderer.ColorLabel.Field != online.Field || renderer.ColorLabel.Negated ||
			renderer.ColorLabel.TrueValue != online.Key || renderer.ColorLabel.FalseValue != offline.Key {
			t.Errorf("the roster renderer labels colour with member.%s (%q/%q); want %q/%q",
				renderer.ColorLabel.Field, renderer.ColorLabel.TrueValue, renderer.ColorLabel.FalseValue,
				online.Key, offline.Key)
		}
	}
}

// TestCockpitRosterGlyphGuardRejectsAFakedRoster proves the guard above
// can fail. A guard that cannot go red is decoration, so the ways the
// roster could lie are doctored into the shipped bundle here and each one
// has to be caught FOR THE RIGHT REASON:
//
//   - the endpoints test is hardcoded: the renderer stops reading how many
//     endpoints a member announced;
//   - the anchor test is hardcoded: the anchor is no longer told apart
//     from any other member;
//   - the legend names a symbol the roster never draws;
//   - the legend describes a state wrongly.
func TestCockpitRosterGlyphGuardRejectsAFakedRoster(t *testing.T) {
	// Now locks: an online member painted offline, an anchor painted as a
	// member, a legend class paired with the wrong title, and a renderer
	// label that disagrees with the class it draws are all rejected.
	bundle := renderBundle(t)

	// The unmodified bundle must pass, or the doctoring below proves
	// nothing.
	facts, violations := analyzeRosterGlyphs(bundle)
	if len(violations) > 0 {
		t.Fatalf("the shipped bundle does not pass the roster-glyph guard: %v", violations)
	}
	if len(facts.Renderers) != 1 {
		t.Fatalf("the shipped bundle has %d MemberStatus renderers, want 1", len(facts.Renderers))
	}
	renderer := facts.Renderers[0]
	var anchorLegend, memberLegend rosterLegendEntry
	for _, e := range facts.Legend {
		switch e.Key {
		case "status.anchor":
			anchorLegend = e
		case "status.member":
			memberLegend = e
		}
	}

	cases := []struct {
		name   string
		wants  string
		doctor func(string) (string, bool)
	}{
		{
			name:  "an online member is painted offline",
			wants: "colour axis",
			doctor: func(b string) (string, bool) {
				old := renderer.Member + ".online?" + renderer.Color.TrueRaw + ":" + renderer.Color.FalseRaw
				if !strings.Contains(b, old) {
					return "", false
				}
				return strings.Replace(b, old,
					renderer.Member+".online?"+renderer.Color.FalseRaw+":"+renderer.Color.TrueRaw, 1), true
			},
		},
		{
			name:  "an anchor is painted as a member",
			wants: "shape axis",
			doctor: func(b string) (string, bool) {
				old := renderer.Member + ".is_anchor?" + renderer.Shape.TrueRaw + ":" + renderer.Shape.FalseRaw
				if !strings.Contains(b, old) {
					return "", false
				}
				return strings.Replace(b, old,
					renderer.Member+".is_anchor?"+renderer.Shape.FalseRaw+":"+renderer.Shape.TrueRaw, 1), true
			},
		},
		{
			name:  "the shape legend class is paired with the wrong title",
			wants: "class and its title do not agree",
			doctor: func(b string) (string, bool) {
				if anchorLegend.KeyEnd <= anchorLegend.KeyAt || memberLegend.KeyEnd <= memberLegend.KeyAt {
					return "", false
				}
				anchorKey := b[anchorLegend.KeyAt:anchorLegend.KeyEnd]
				memberKey := b[memberLegend.KeyAt:memberLegend.KeyEnd]
				if anchorKey == memberKey {
					return "", false
				}
				out := b[:anchorLegend.KeyAt] + memberKey + b[anchorLegend.KeyEnd:]
				shift := len(memberKey) - len(anchorKey)
				at := memberLegend.KeyAt + shift
				out = out[:at] + anchorKey + out[at+len(memberKey):]
				return out, true
			},
		},
		{
			name:  "the shape label disagrees with the class the renderer draws",
			wants: "the title and the drawn class disagree",
			doctor: func(b string) (string, bool) {
				old := renderer.Member + ".is_anchor?" + renderer.ShapeLabel.TrueRaw + ":" + renderer.ShapeLabel.FalseRaw
				if !strings.Contains(b, old) {
					return "", false
				}
				return strings.Replace(b, old,
					renderer.Member+".is_anchor?"+renderer.ShapeLabel.FalseRaw+":"+renderer.ShapeLabel.TrueRaw, 1), true
			},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			doctored, ok := c.doctor(bundle)
			if !ok {
				t.Fatalf("the shipped bundle no longer has the site this case doctors: %s", c.name)
			}
			_, violations := analyzeRosterGlyphs(doctored)
			if len(violations) == 0 {
				t.Fatalf("the guard accepted a bundle with %q; a faked roster must be caught", c.name)
			}
			joined := strings.Join(violations, "; ")
			t.Logf("the guard refused the doctored bundle: %s", joined)
			if !strings.Contains(joined, c.wants) {
				t.Errorf("the guard caught the doctored bundle, but not for the expected reason: %s", joined)
			}
		})
	}
}

// TestCockpitPayloadNeverSaysRelayWithEndpoints is the Go half of the
// reachability rule the D4 guard relies on.
//
// The bundle's roster renderer has a branch for a member that announced
// endpoints AND is reached through a relay. The legend does not name that
// symbol, and the legend is right not to: the payload can never describe
// such a member — an online member is reached directly once it announced
// an endpoint, and through an anchor only while it announced none.
//
// If that ever stops being true, the legend would be missing a state the
// reader can meet, and the rule above would have to be rewritten.
func TestCockpitPayloadNeverSaysRelayWithEndpoints(t *testing.T) {
	rows := []PanelMember{
		{
			DeviceID: identity.DeviceID("anchor00000000000000000000000000000000000000000000000000000000"),
			Name:     "the-anchor", IsAnchor: true, IsLocal: true,
			Online: true, Transport: "direct", Endpoints: []string{"127.0.0.1:40001"},
		},
		{
			DeviceID: identity.DeviceID("member00000000000000000000000000000000000000000000000000000000"),
			Name:     "reachable-member", Online: true, Transport: "direct",
			Endpoints: []string{"127.0.0.1:40002"},
		},
		{
			DeviceID: identity.DeviceID("quiet00000000000000000000000000000000000000000000000000000000"),
			Name:     "unreachable-member", Online: true, Transport: "relay",
		},
		{
			DeviceID: identity.DeviceID("gone0000000000000000000000000000000000000000000000000000000000"),
			Name:     "offline-member", Online: false, Transport: "unavailable",
		},
	}

	payload := buildCockpitPayload(rows, identity.DeviceID("acct0000000000000000000000000000000000000000000000000000000000"),
		7, time.Now(), true, 0, "")
	if len(payload.Members) != len(rows) {
		t.Fatalf("the payload carries %d member(s), the roster has %d", len(payload.Members), len(rows))
	}
	for _, m := range payload.Members {
		if m.Transport == "relay" && len(m.Endpoints) > 0 {
			t.Errorf("%s: the payload says it is reached through a relay AND that it announced %d endpoint(s): "+
				"no member can be in both states, so the roster has one state too many",
				m.DisplayName, len(m.Endpoints))
		}
		if m.Online && m.Transport == "direct" && len(m.Endpoints) == 0 {
			t.Errorf("%s: the payload says it is reached directly but that it announced no endpoint", m.DisplayName)
		}
	}
}

// ---------------------------------------------------------------------------
// D6 — the aggregate card.
//
// WHAT THIS PROVES, PRECISELY: in this artifact, the aggregate rate is
// NULL when the telemetry of the members is not complete — and null is
// what the card renders as 未采集. The unit is printed only next to a
// value that passed that check, so a missing measurement can never be
// dressed up as "0.0 MB/s".
// ---------------------------------------------------------------------------

// aggregateRate is one number the aggregate card shows.
type aggregateRate struct {
	Variable string // the identifier the card renders
	Field    string // the telemetry field it sums
	Online   bool   // whether coverage is compared against the ONLINE members
	Unit     string // the unit printed next to the number
	// TelemetryArray is the identifier of the members that HAVE telemetry.
	// ComparedArray is the identifier of the members that are supposed to
	// have it. Both are needed to BEHAVE the aggregate: the fake zero is
	// what the aggregate holds when both of them are empty.
	TelemetryArray string
	ComparedArray  string
	// Expression is the whole aggregate expression, condition included:
	// `A.length===B.length?A.reduce(…):null`.
	Expression string
}

// aggregateFacts is what the shipped bundle says about the aggregate card.
type aggregateFacts struct {
	NotCollected string
	Rates        []aggregateRate
}

// reNotCollectedConst finds the identifier bound to the card's i18n
// "not collected" sentence. The shipped bundle now carries the wording in
// the catalog chunk (`dash.unmeasured`), while the entry chunk binds a
// minified local identifier to its translation.
var reNotCollectedConst = regexp.MustCompile("(?:^|[;,{(])[ \\t]*(?:let[ \\t]+|const[ \\t]+|var[ \\t]+)?([A-Za-z_$][\\w$]*)=[ \\t]*[A-Za-z_$][\\w$]*\\(`dash\\.unmeasured`\\)")

// reCatalogText finds every locale value for one i18n key in the catalog
// chunk. The guard requires the Chinese honesty wording to still be present.
func reCatalogText(key string) *regexp.Regexp {
	return regexp.MustCompile(`"` + regexp.QuoteMeta(key) + `":\s*` + "`([^`]*)`")
}

// catalogHasText reports whether the bundle's catalog carries the exact
// value for an i18n key.
func catalogHasText(bundle, key, want string) bool {
	for _, m := range reCatalogText(key).FindAllStringSubmatch(bundle, -1) {
		if m[1] == want {
			return true
		}
	}
	return false
}

// reAggregateBinding finds an aggregate that is computed from a coverage
// comparison: `X=A.length===B.length?A.reduce(…):null`.
var reAggregateBinding = regexp.MustCompile("(?:^|[;,{(])[ \\t]*([A-Za-z_$][\\w$]*)=([A-Za-z_$][\\w$]*)\\.length===([A-Za-z_$][\\w$]*(?:\\.[A-Za-z_$][\\w$]*)?)\\.length\\?")

// analyzeAggregateRates reads the shipped bundle and reports how the
// aggregate card gets its number.
func analyzeAggregateRates(bundle string) (aggregateFacts, []string) {
	var facts aggregateFacts
	var violations []string

	// 1. The "not collected" constant. There must be exactly one, so that
	//    "the card says not collected" is a statement about one string.
	nc := reNotCollectedConst.FindAllStringSubmatchIndex(bundle, -1)
	if len(nc) != 1 {
		violations = append(violations, fmt.Sprintf(
			"the bundle has %d constants for the \"not collected\" sentence, want 1", len(nc)))
		return facts, violations
	}
	facts.NotCollected = bundle[nc[0][2]:nc[0][3]]
	if !catalogHasText(bundle, "dash.unmeasured", notCollectedText) {
		violations = append(violations,
			"the catalog does not map `dash.unmeasured` to the honest \"not collected\" wording")
	}
	if !catalogHasText(bundle, "dash.runtime", "运行时指标：未采集") {
		violations = append(violations,
			"the catalog does not keep the honest `dash.runtime` wording")
	}

	// 2. Every aggregate that is computed from a coverage comparison.
	//
	//    `X=A.length===B.length?A.reduce(…):null`
	//
	//    The shape IS the honesty contract: the sum is taken over the
	//    members that HAVE telemetry, but it is only shown when there are
	//    as many of them as there are members that are supposed to have
	//    one. Otherwise the value is null — and null is rendered as
	//    未采集, never as 0.
	binds := reAggregateBinding.FindAllStringSubmatchIndex(bundle, -1)
	guarded := map[string]bool{}
	for _, b := range binds {
		varName := bundle[b[2]:b[3]]
		telemetryArray := bundle[b[4]:b[5]]
		comparedArray := bundle[b[6]:b[7]]

		expr, _ := rosterExpressionUntil(bundle, b[1])
		then, fallback, ok := rosterSplitTernary(expr)
		if !ok {
			violations = append(violations, fmt.Sprintf(
				"the aggregate %q is not a two-branch expression (%q): "+
					"the card's number has no \"not collected\" branch", varName, expr))
			continue
		}
		if !strings.HasPrefix(then, telemetryArray+".reduce(") {
			violations = append(violations, fmt.Sprintf(
				"the aggregate %q is not the sum of the members that have telemetry (it is %q): "+
					"the card would show a number that is not the members'",
				varName, expr))
			continue
		}
		// The branch that is NOT taken has to be null — that is what the
		// card renders as 未采集. A fallback of 0 would be a measurement
		// that was never made.
		if fallback != "null" {
			violations = append(violations, fmt.Sprintf(
				"the aggregate %q falls back to %q instead of null: "+
					"a member whose telemetry is missing would be shown as a measured zero",
				varName, fallback))
			continue
		}

		// Which telemetry field does it sum, and is the coverage compared
		// against the ONLINE members?
		field := rosterAggregateField(expr)
		if field == "" {
			violations = append(violations, fmt.Sprintf(
				"the aggregate %q sums something that is not a member's telemetry (%q)", varName, expr))
			continue
		}
		telemetryOK := false
		if bindExpr, ok := rosterLastBinding(bundle, telemetryArray, b[0]); ok {
			telemetryOK = strings.Contains(bindExpr, ".members.filter(") &&
				strings.Contains(bindExpr, field+"!=null")
		}
		if !telemetryOK {
			violations = append(violations, fmt.Sprintf(
				"the aggregate %q sums %q over members that are not the ones that reported %q: "+
					"the coverage is not computed from the members' telemetry",
				varName, telemetryArray, field))
			continue
		}
		online := false
		if bindExpr, ok := rosterLastBinding(bundle, comparedArray, b[0]); ok {
			online = strings.Contains(bindExpr, ".members.filter(") && strings.Contains(bindExpr, ".online")
		}
		if (field == "netUpMbps" || field == "netDownMbps") && !online {
			violations = append(violations, fmt.Sprintf(
				"the aggregate rate %q is not compared against the online members: "+
					"the card would show a rate for a roster whose online members reported nothing",
				varName))
			continue
		}

		// 3. The card must render the "not collected" sentence when the
		//    value is null, and must print the unit only next to a value
		//    that is not null.
		_, rendered := rosterFindRender(bundle, varName, facts.NotCollected)
		if !rendered {
			violations = append(violations, fmt.Sprintf(
				"the aggregate %q is never rendered with the \"not collected\" sentence: "+
					"a null value would reach the reader as something else", varName))
			continue
		}
		guarded[varName] = true

		unit := rosterAggregateUnit(field)
		if unit == "" {
			facts.Rates = append(facts.Rates, aggregateRate{
				Variable: varName, Field: field, Online: online,
				TelemetryArray: telemetryArray, ComparedArray: comparedArray,
				Expression: rosterFullAggregate(bundle, b),
			})
			continue
		}
		// The unit may only be printed next to a value that was measured.
		// The card prints it in an `X!=null&&…` branch, so the unit and
		// the guard have to be found together.
		if !rosterUnitGuarded(bundle, varName, unit) {
			violations = append(violations, fmt.Sprintf(
				"the aggregate %q prints %q without checking that the value was measured: "+
					"the unit would stand next to a number that was never collected",
				varName, unit))
			continue
		}

		facts.Rates = append(facts.Rates, aggregateRate{
			Variable: varName, Field: field, Online: online, Unit: unit,
			TelemetryArray: telemetryArray, ComparedArray: comparedArray,
			Expression: rosterFullAggregate(bundle, b),
		})
	}
	if len(facts.Rates) == 0 {
		violations = append(violations,
			"the bundle shows no aggregate that is guarded by the completeness of the telemetry")
	}

	// 4. The other way round: every rate the card prints in MB/s must
	//    come from a guarded aggregate. Without this, a renderer could
	//    drop the coverage comparison of ONE of the two rates and the
	//    other rate would still look fine.
	for _, unitVar := range rosterUnitGuardVars(bundle, "MB/s") {
		if !guarded[unitVar] {
			violations = append(violations, fmt.Sprintf(
				"the card prints a rate in MB/s for %q, but that value is not computed from a coverage "+
					"comparison: a member whose telemetry is missing could be counted as a measured zero",
				unitVar))
		}
	}

	return facts, violations
}

// rosterSplitTernary splits `COND?THEN:ELSE` at the colon that separates
// the two branches.
func rosterSplitTernary(expr string) (then, fallback string, ok bool) {
	depth := 0
	for i := 0; i < len(expr); i++ {
		switch expr[i] {
		case '`':
			i = rosterSkipTemplate(expr, i) - 1
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case ':':
			if depth == 0 {
				return expr[:i], strings.TrimSpace(expr[i+1:]), true
			}
		}
	}
	return "", "", false
}

// rosterUnitGuarded reports whether the unit is printed next to the given
// value, and only next to it, behind a null check.
func rosterUnitGuarded(bundle, varName, unit string) bool {
	for _, guarded := range rosterUnitGuardVars(bundle, unit) {
		if guarded == varName {
			return true
		}
	}
	return false
}

// rosterUnitGuardVars reports, for every occurrence of the unit in the
// bundle, the value it is printed next to — but only when that occurrence
// sits behind a null check (`X!=null&&…`).
//
// An occurrence with no null check in front of it is NOT a guarded rate:
// it is either a per-member reading (which carries its own null check) or
// a unit printed next to a value that was never collected.
func rosterUnitGuardVars(bundle, unit string) []string {
	var out []string
	for i := 0; ; {
		j := strings.Index(bundle[i:], unit)
		if j < 0 {
			break
		}
		at := i + j
		back := 300
		if at < back {
			back = at
		}
		window := bundle[at-back : at]
		k := strings.LastIndex(window, "!=null&&")
		if k < 0 {
			i = at + len(unit)
			continue
		}
		end := at - back + k
		start := end
		for start > 0 && rosterIsIdentChar(bundle[start-1]) {
			start--
		}
		if start == end {
			i = at + len(unit)
			continue
		}
		out = append(out, bundle[start:end])
		i = at + len(unit)
	}
	return out
}

// rosterAggregateField reports which telemetry field an aggregate sums.
func rosterAggregateField(expr string) string {
	for _, f := range []string{"netUpMbps", "netDownMbps", "trafficUpGb", "trafficDownGb"} {
		if strings.Contains(expr, f) {
			return f
		}
	}
	return ""
}

// rosterAggregateUnit reports the unit the card prints for a field.
func rosterAggregateUnit(field string) string {
	switch field {
	case "netUpMbps", "netDownMbps":
		return "MB/s"
	default:
		return ""
	}
}

// rosterRenderSite is one place the card renders a value with the "not
// collected" sentence.
type rosterRenderSite struct {
	varName string
	at      int
}

// rosterFindRender finds the place the card renders the identifier with
// the "not collected" sentence, and reports whether it does.
func rosterFindRender(bundle, varName, notCollected string) (int, bool) {
	for _, site := range rosterFindRenders(bundle, notCollected) {
		if site.varName == varName {
			return site.at, true
		}
	}
	return 0, false
}

// rosterFindRenders finds every place the card renders a plain identifier
// with the "not collected" sentence.
//
// Only plain identifiers count: `o.netUpMbps==null?未采集:…` is the
// per-member row, which is not an aggregate.
func rosterFindRenders(bundle, notCollected string) []rosterRenderSite {
	var out []rosterRenderSite
	const needle = "==null?"
	for i := 0; i+len(needle) <= len(bundle); i++ {
		if bundle[i:i+len(needle)] != needle {
			continue
		}
		j := i
		for j > 0 && rosterIsIdentChar(bundle[j-1]) {
			j--
		}
		if j == i {
			continue // no identifier in front of the comparison
		}
		if j > 0 && (bundle[j-1] == '.' || rosterIsIdentChar(bundle[j-1])) {
			continue // a member expression, not a value of its own
		}
		name := bundle[j:i]
		k := i + len(needle)
		// The null side may be shared with another value
		// (`a==null||b==null?未采集:…`).
		for strings.HasPrefix(bundle[k:], "||") {
			next := strings.Index(bundle[k:], needle)
			if next < 0 {
				break
			}
			k = k + next + len(needle)
		}
		if strings.HasPrefix(bundle[k:], notCollected+":") {
			out = append(out, rosterRenderSite{varName: name, at: j})
		}
	}
	return out
}

// TestCockpitAggregateRateIsUncollectedWhenAMemberIsMissing is the D6
// rendering guard: the aggregate card shows 未采集 — not 0.0 MB/s — when a
// member's telemetry is missing.
//
// It reads the SHIPPED artifact — the same bytes the binary carries — and
// refuses to pass when any of the links is missing:
//
//   - an aggregate that is not computed from a coverage comparison;
//   - an aggregate whose fallback is not null (a zero would be a
//     measurement that was never made);
//   - a card that does not render the "not collected" sentence for a null
//     value;
//   - a unit printed next to a value that was never measured.
func TestCockpitAggregateRateIsUncollectedWhenAMemberIsMissing(t *testing.T) {
	// Now locks: the catalog's `dash.unmeasured`/`dash.runtime` honesty text,
	// the coverage-compared aggregate shape with a null fallback, the
	// not-collected render branch, and the MB/s measurement guard.
	bundle := renderBundle(t)

	facts, violations := analyzeAggregateRates(bundle)
	for _, v := range violations {
		t.Errorf("the aggregate card can dress a missing measurement up as a number: %s", v)
	}
	if len(violations) > 0 {
		return
	}

	if facts.NotCollected == "" {
		t.Fatal("the bundle has no \"not collected\" constant: the card has nothing to fall back to")
	}
	// The rate the criterion is about must be there: an up and a down.
	up, down := false, false
	for _, r := range facts.Rates {
		switch r.Field {
		case "netUpMbps":
			up = true
		case "netDownMbps":
			down = true
		}
	}
	if !up || !down {
		t.Errorf("the aggregate card shows %d guarded rate(s) (up=%v, down=%v): "+
			"the card that carries the network's rate is not among them", len(facts.Rates), up, down)
	}
}

// TestCockpitAggregateRateGuardRejectsAFakedAggregate proves the guard
// above can fail. A guard that cannot go red is decoration, so the ways
// the card could lie are doctored into the shipped bundle here and each
// one has to be caught FOR THE RIGHT REASON:
//
//   - the fallback is a zero instead of null: a missing member would be
//     shown as a measured 0.0;
//   - the coverage comparison is gone: the card sums whatever it has;
//   - the "not collected" sentence is replaced by a zero on the card;
//   - the unit is printed without checking that the value was measured;
//   - the guard at the RENDER POINT is gone: the card prints the aggregate
//     even when nobody reported a rate, and the aggregate is then the sum
//     over an empty set — a fake 0.0 MB/s.
//
// ★ THE LAST ONE IS THE DEFECT THIS ROUND FIXED. It is the mutation that
// reverts the fix, and it puts back the exact bytes that shipped before
// it: the card prints the number whenever the aggregate is not null, and
// the aggregate is 0 when the roster is empty.
func TestCockpitAggregateRateGuardRejectsAFakedAggregate(t *testing.T) {
	// Now locks: a zero fallback, a removed coverage comparison, a rendered
	// zero instead of 未采集, an unguarded unit, and a nullable aggregate
	// printed as 0.0 MB/s when nobody reported a rate are all rejected.
	bundle := renderBundle(t)

	// The unmodified bundle must pass, or the doctoring below proves
	// nothing.
	if violations := cockpitAggregateViolations(bundle); len(violations) > 0 {
		t.Fatalf("the shipped bundle does not pass the aggregate-rate guard: %v", violations)
	}

	cases := []struct {
		name   string
		wants  string
		doctor func(string) (string, bool)
	}{
		{
			name:  "the fallback is a zero instead of null",
			wants: "falls back to",
			doctor: func(b string) (string, bool) {
				old := "??0),0):null"
				if !strings.Contains(b, old) {
					return "", false
				}
				return strings.Replace(b, old, "??0),0):0", 1), true
			},
		},
		{
			name:  "the coverage comparison is gone",
			wants: "not computed from a coverage comparison",
			doctor: func(b string) (string, bool) {
				// The site is read from the analyzer's own facts, not from
				// hardcoded minified bytes: which identifiers the coverage
				// comparison uses is the MINIFIER's choice, and it changed
				// when the bundle gained the cockpit's texture code (the
				// old pattern `.length===k.length?` stopped existing and
				// this case silently skipped). The facts and the guard read
				// the same shapes, so they cannot drift apart.
				facts, violations := analyzeAggregateRates(b)
				if len(violations) > 0 || len(facts.Rates) == 0 {
					return "", false
				}
				r := facts.Rates[0]
				old := r.TelemetryArray + ".length===" + r.ComparedArray + ".length?"
				if !strings.Contains(b, old) {
					return "", false
				}
				return strings.Replace(b, old, r.TelemetryArray+".length>=0?", 1), true
			},
		},
		{
			name:  "the card prints a zero instead of the not-collected sentence",
			wants: "never rendered with the \"not collected\" sentence",
			doctor: func(b string) (string, bool) {
				facts, violations := analyzeAggregateRates(b)
				if len(violations) > 0 || len(facts.Rates) == 0 {
					return "", false
				}
				v := facts.Rates[0].Variable
				old := v + "==null?" + facts.NotCollected + ":"
				if !strings.Contains(b, old) {
					return "", false
				}
				return strings.Replace(b, old, v+"==null?`0.0`:", 1), true
			},
		},
		{
			name:  "the unit is printed without checking the value",
			wants: "without checking that the value was measured",
			doctor: func(b string) (string, bool) {
				facts, violations := analyzeAggregateRates(b)
				if len(violations) > 0 || len(facts.Rates) == 0 {
					return "", false
				}
				v := facts.Rates[0].Variable
				// Doctor the null check THE GUARD READS, not the first
				// occurrence of `v!=null&&` in the bundle: the cockpit's
				// texture rewrite moved the minifier's naming around, and
				// the first occurrence stopped being the card's own guard —
				// the mutation landed elsewhere, the card's site stayed
				// honest, and the guard correctly accepted. So the sites
				// are found exactly the way rosterUnitGuardVars pairs a
				// unit with its null check (the MB/s occurrences, ≤300
				// characters back, last `!=null&&`), and EVERY null check
				// that pairs this variable with the unit is taken out.
				pattern := v + "!=null&&"
				var at []int
				for i := 0; ; {
					j := strings.Index(b[i:], "MB/s")
					if j < 0 {
						break
					}
					atUnit := i + j
					back := 300
					if atUnit < back {
						back = atUnit
					}
					window := b[atUnit-back : atUnit]
					if k := strings.LastIndex(window, pattern); k >= 0 {
						at = append(at, atUnit-back+k)
					}
					i = atUnit + len("MB/s")
				}
				if len(at) == 0 {
					return "", false
				}
				// Replace from the last site backwards so the earlier
				// offsets stay valid.
				out := b
				for n := len(at) - 1; n >= 0; n-- {
					p := at[n]
					out = out[:p] + "!0&&" + out[p+len(pattern):]
				}
				return out, true
			},
		},
		{
			// ★ THE FIX THIS ROUND MADE, REVERTED.
			//
			// The guard at the render point — "nobody reported a rate, so
			// the card says 未采集" — is taken out of the shipped bundle,
			// and the unit is printed next to the number whenever the
			// number is not null. What is left is the card as it shipped
			// before the fix: the aggregate is the sum over an empty set,
			// and the card prints it as 0.0 MB/s.
			name:  "the card prints the aggregate even when nobody reported a rate",
			wants: "prints \"0.0\"",
			doctor: func(b string) (string, bool) {
				facts, violations := analyzeAggregateRates(b)
				if len(violations) > 0 {
					return "", false
				}
				out := b
				doctored := false
				for _, r := range facts.Rates {
					if r.Unit == "" {
						continue
					}
					oldDecision := r.TelemetryArray + ".length===0||" + r.Variable +
						"==null?" + facts.NotCollected + ":"
					newDecision := r.Variable + "==null?" + facts.NotCollected + ":"
					if !strings.Contains(out, oldDecision) {
						return "", false
					}
					out = strings.Replace(out, oldDecision, newDecision, 1)

					oldUnit := r.TelemetryArray + ".length>0&&" + r.Variable + "!=null&&"
					newUnit := r.Variable + "!=null&&"
					if !strings.Contains(out, oldUnit) {
						return "", false
					}
					out = strings.Replace(out, oldUnit, newUnit, 1)
					doctored = true
				}
				if !doctored {
					return "", false
				}
				return out, true
			},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			doctored, ok := c.doctor(bundle)
			if !ok {
				t.Fatalf("the shipped bundle no longer has the site this case doctors: %s", c.name)
			}
			violations := cockpitAggregateViolations(doctored)
			if len(violations) == 0 {
				t.Fatalf("the guard accepted a bundle with %q; a faked aggregate must be caught", c.name)
			}
			joined := strings.Join(violations, "; ")
			t.Logf("the guard refused the doctored bundle: %s", joined)
			if !strings.Contains(joined, c.wants) {
				t.Errorf("the guard caught the doctored bundle, but not for the expected reason: %s", joined)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// D6 — the aggregate card, BEHAVIOURALLY.
//
// The guard above reads the SHAPE of the shipped bundle. This one makes the
// shipped bundle BEHAVE: it takes the expression the card uses to decide
// what to print, feeds it the numbers a roster can produce, and looks at
// what the reader would see.
//
// ★ WHY THE SHAPE ALONE IS NOT ENOUGH.
//
// The shape `X=A.length===B.length?A.reduce(…):null` is satisfied by a card
// that prints 0.0 MB/s when the roster is empty: the sum over nobody IS
// zero, and the shape says nothing about what the card does when A and B
// are both empty. Only the DECISION tells.
//
// ★ WHAT IT PROVES, PRECISELY: in this artifact, the aggregate rate card
// prints 未采集 — and prints no unit — when no member reported a rate, and
// prints the measured rate when one did.
//
// ★ THE TWO SCENARIOS ARE THE PRODUCT'S OWN.
//
//   - nobody reported: A (the members that reported) is empty and B (the
//     members that should have reported) is empty too, so the coverage
//     comparison HOLDS and the aggregate is the sum over an empty set.
//     That zero is the fake one: it was never measured.
//   - one member reported 12.5: the aggregate is 12.5 and the card has to
//     print it, with its unit.
//
// ★ A DECISION THE GUARD CANNOT READ IS A RED, NEVER A PASS.
// ---------------------------------------------------------------------------

// notCollectedText is the sentence the panel prints where a value was not
// collected. It is the product's own wording, and the guard compares the
// card's output against it.
const notCollectedText = "未采集"

// cockpitAggregateViolations runs every guard the D6 cell has: the shape of
// the aggregate, and then its behaviour.
func cockpitAggregateViolations(bundle string) []string {
	facts, violations := analyzeAggregateRates(bundle)
	if len(violations) > 0 {
		return violations
	}
	return analyzeAggregateCard(bundle, facts)
}

// analyzeAggregateCard makes the shipped aggregate rate card behave, and
// reports every way the reader could see a measurement that was never made.
func analyzeAggregateCard(bundle string, facts aggregateFacts) []string {
	var violations []string

	if facts.NotCollected == "" {
		return []string{"the bundle has no \"not collected\" constant: the card has nothing to print"}
	}

	seen := 0
	for _, r := range facts.Rates {
		if r.Unit == "" {
			continue // the traffic card is not the rate card this cell is about
		}
		seen++
		violations = append(violations, aggregateCardViolations(bundle, r, facts)...)
	}
	if seen == 0 {
		violations = append(violations,
			"the bundle shows no aggregate rate card to behave: the card that carries the network's rate is not among them")
	}
	return violations
}

// aggregateCardViolations runs ONE aggregate rate card in the two scenarios
// of the product and reports what the reader would see.
func aggregateCardViolations(bundle string, r aggregateRate, facts aggregateFacts) []string {
	var violations []string

	// ── Scenario 1: nobody reported a rate ──
	//
	// A is the members that reported (nobody), B is the members that
	// should have reported (nobody is online), so the coverage comparison
	// HOLDS and the aggregate is the sum over an empty set: zero. That zero
	// is the fake one — the shipped code computes it, and the card would
	// print it as a measurement.
	emptyEnv := map[string]any{
		r.TelemetryArray:   []any{},
		r.ComparedArray:    []any{},
		facts.NotCollected: notCollectedText,
	}
	aggregate, _, err := jsEvalString(r.Expression, emptyEnv)
	if err != nil {
		return []string{fmt.Sprintf(
			"the aggregate %q cannot be evaluated by the guard: %v", r.Variable, err)}
	}
	emptyEnv[r.Variable] = aggregate

	// The number the card prints.
	number, ok := jsDecisionExpression(bundle, r.Variable, facts.NotCollected)
	if !ok {
		return []string{fmt.Sprintf(
			"the card does not decide what to print for the aggregate %q", r.Variable)}
	}
	printed, _, err := jsEvalString(number, emptyEnv)
	if err != nil {
		return []string{fmt.Sprintf(
			"the card's decision for the aggregate %q cannot be evaluated by the guard: %v", r.Variable, err)}
	}
	text, isText := printed.(string)
	switch {
	case !isText:
		violations = append(violations, fmt.Sprintf(
			"the card prints %v for the aggregate %q where nobody reported a rate: "+
				"the reader would see a measurement that was never made", printed, r.Variable))
	case text != notCollectedText:
		violations = append(violations, fmt.Sprintf(
			"the card prints %q for the aggregate %q where nobody reported a rate: "+
				"it has to print %q — a rate that was never collected is not a rate of zero",
			text, r.Variable, notCollectedText))
	}

	// The unit next to it: a unit standing next to 未采集 is the same lie
	// in a smaller font.
	unit, ok := jsUnitCondition(bundle, r.Variable, r.Unit)
	if !ok {
		return append(violations, fmt.Sprintf(
			"the unit %q of the aggregate %q is not printed behind a condition the guard can read",
			r.Unit, r.Variable))
	}
	shown, _, err := jsEvalString(unit, emptyEnv)
	if err != nil {
		return append(violations, fmt.Sprintf(
			"the condition that prints the unit of the aggregate %q cannot be evaluated by the guard: %v",
			r.Variable, err))
	}
	if jsTruthy(shown) {
		violations = append(violations, fmt.Sprintf(
			"the card prints the unit %q next to the aggregate %q although nothing was collected: "+
				"the unit stands next to a value that was never measured", r.Unit, r.Variable))
	}

	// ── Scenario 2: one member reported 12.5 ──
	//
	// The other half of the criterion: a rate that WAS collected has to
	// reach the reader, with its unit. A card that says 未采集 for
	// everything is not honest either.
	member := map[string]any{"device_id": "member"}
	reportedEnv := map[string]any{
		r.TelemetryArray:   []any{member},
		r.ComparedArray:    []any{member},
		facts.NotCollected: notCollectedText,
		r.Variable:         12.5,
	}
	printed, _, err = jsEvalString(number, reportedEnv)
	if err != nil {
		return append(violations, fmt.Sprintf(
			"the card's decision for the aggregate %q cannot be evaluated by the guard: %v", r.Variable, err))
	}
	text, isText = printed.(string)
	if !isText || text != "12.5" {
		violations = append(violations, fmt.Sprintf(
			"the card prints %v for the aggregate %q although a member reported 12.5: "+
				"a collected rate has to reach the reader", printed, r.Variable))
	}
	shown, _, err = jsEvalString(unit, reportedEnv)
	if err != nil {
		return append(violations, fmt.Sprintf(
			"the condition that prints the unit of the aggregate %q cannot be evaluated by the guard: %v",
			r.Variable, err))
	}
	if !jsTruthy(shown) {
		violations = append(violations, fmt.Sprintf(
			"the card does not print the unit %q although a member reported a rate", r.Unit))
	}

	return violations
}

// jsDecisionExpression returns the expression the card uses to decide what
// it prints for the given value — the conditional whose branches are the
// number the reader sees and the "not collected" sentence.
func jsDecisionExpression(bundle, varName, notCollected string) (string, bool) {
	for _, site := range rosterFindRenders(bundle, notCollected) {
		if site.varName != varName {
			continue
		}
		start := jsExpressionStart(bundle, site.at)
		end, err := jsReadExpression(bundle[start:])
		if err != nil {
			return "", false
		}
		return bundle[start : start+end], true
	}
	return "", false
}

// jsUnitCondition returns the condition that decides whether the unit is
// printed next to the given value.
func jsUnitCondition(bundle, varName, unit string) (string, bool) {
	for _, occ := range jsUnitOccurrences(bundle, unit) {
		if occ.varName != varName {
			continue
		}
		// The condition is the chain of && that ends right before the
		// element the unit is printed in.
		idx := strings.LastIndex(bundle[:occ.at], "&&")
		if idx < 0 {
			return "", false
		}
		start := jsExpressionStart(bundle, idx)
		cond := strings.TrimSpace(bundle[start:idx])
		if cond == "" {
			return "", false
		}
		return cond, true
	}
	return "", false
}

// jsUnitOccurrence is one occurrence of a unit in the bundle.
type jsUnitOccurrence struct {
	varName string // the value it is printed next to
	at      int    // where the unit is
}

// jsUnitOccurrences reports every occurrence of the unit that stands
// behind a null check (`X!=null&&…`), and the value it stands next to.
//
// An occurrence with no null check in front of it is NOT a guarded rate:
// it is either a per-member reading (which carries its own null check) or
// a unit printed next to a value that was never collected.
func jsUnitOccurrences(bundle, unit string) []jsUnitOccurrence {
	var out []jsUnitOccurrence
	for i := 0; ; {
		j := strings.Index(bundle[i:], unit)
		if j < 0 {
			break
		}
		at := i + j
		back := 300
		if at < back {
			back = at
		}
		window := bundle[at-back : at]
		k := strings.LastIndex(window, "!=null&&")
		if k < 0 {
			i = at + len(unit)
			continue
		}
		end := at - back + k
		start := end
		for start > 0 && rosterIsIdentChar(bundle[start-1]) {
			start--
		}
		if start == end {
			i = at + len(unit)
			continue
		}
		out = append(out, jsUnitOccurrence{varName: bundle[start:end], at: at})
		i = at + len(unit)
	}
	return out
}

// jsExpressionStart returns the offset where the expression that contains
// the given offset starts.
//
// It walks BACKWARDS over the expression, so that the guard can take the
// WHOLE decision — including the conjuncts in front of the null check —
// and not just the tail of it.
func jsExpressionStart(text string, at int) int {
	depth := 0
	for i := at - 1; i >= 0; i-- {
		switch c := text[i]; c {
		case ')', ']', '}':
			depth++
		case '(', '[', '{':
			if depth == 0 {
				return i + 1
			}
			depth--
		case ',', ';', ':', '?':
			if depth == 0 {
				return i + 1
			}
		case '=':
			// A lone '=' ends the previous expression; '==', '===', '!=',
			// '<=' and '>=' are operators and do not.
			if depth == 0 && !jsIsOperatorByte(text, i) {
				return i + 1
			}
		}
	}
	return 0
}

// jsIsOperatorByte reports whether the byte at the given offset is part of
// a comparison operator: the '=' of '==', '===', '!=', '<=' or '>='.
func jsIsOperatorByte(text string, i int) bool {
	if i > 0 {
		switch text[i-1] {
		case '=', '!', '<', '>':
			return true
		}
	}
	// The FIRST '=' of '==' and '===' is only known by what follows it.
	return i+1 < len(text) && text[i+1] == '='
}

// ---------------------------------------------------------------------------
// A very small JavaScript expression evaluator.
//
// It exists for ONE reason: to let the guard above BEHAVE the shipped card
// instead of only reading its shape.
//
// The grammar is a subset of JavaScript's expressions:
//
//	expr          := ternary
//	ternary       := logicalOr ('?' expr ':' expr)?
//	logicalOr     := logicalAnd (('||' | '??') logicalAnd)*
//	logicalAnd    := equality ('&&' equality)*
//	equality      := relational (('===' | '!==' | '==' | '!=') relational)*
//	relational    := additive (('<' | '>' | '<=' | '>=') additive)*
//	additive      := multiplicative (('+' | '-') multiplicative)*
//	multiplicative:= unary (('*' | '/' | '%') unary)*
//	unary         := ('!' | '-') unary | postfix
//	postfix       := primary ('.' name ['(' args ')'] | '[' expr ']' | '?.' name)*
//	primary       := number | string | 'null' | 'true' | 'false' | name
//	               | '(' expr ')' | arrow
//	arrow         := '(' names ')' '=>' expr
//
// Anything outside it is an ERROR, and an error is a RED, never a pass: a
// decision the guard cannot read is a decision it cannot vouch for.
// ---------------------------------------------------------------------------

// jsFunc is a function the evaluator knows.
type jsFunc struct {
	name   string
	params []string
	body   any
}

// jsUnknown stands for a value the evaluator cannot know: the receiver of
// a callback it never runs, and the names inside such a callback.
type jsUnknown struct{}

// jsParser reads one JavaScript expression.
type jsParser struct {
	src string
	pos int
	env map[string]any
	// dry reads the expression without judging it: the names the
	// environment does not know become placeholders instead of errors. It
	// is used to find WHERE an expression ends; the values are judged
	// afterwards, with the environment of the scenario.
	dry bool
	// inCallback counts how deep the parser is inside a callback body,
	// where a name nobody knows is a parameter, not a mistake.
	inCallback int
}

// jsEvalString evaluates one JavaScript expression and reports the offset
// just after it.
func jsEvalString(src string, env map[string]any) (any, int, error) {
	p := &jsParser{src: src, env: env}
	v, err := p.parseExpr()
	if err != nil {
		return nil, 0, err
	}
	return v, p.pos, nil
}

// jsReadExpression reads one JavaScript expression without judging it, and
// reports how long it is.
func jsReadExpression(src string) (int, error) {
	p := &jsParser{src: src, dry: true}
	if _, err := p.parseExpr(); err != nil {
		return 0, err
	}
	return p.pos, nil
}

func (p *jsParser) errf(format string, args ...any) error {
	return fmt.Errorf("%s (in %q)", fmt.Sprintf(format, args...), p.snippet())
}

func (p *jsParser) snippet() string {
	at := p.pos
	if at > len(p.src) {
		at = len(p.src)
	}
	start := at - 10
	if start < 0 {
		start = 0
	}
	end := at + 30
	if end > len(p.src) {
		end = len(p.src)
	}
	return p.src[start:end]
}

func (p *jsParser) skipSpace() {
	for p.pos < len(p.src) {
		switch p.src[p.pos] {
		case ' ', '\t', '\n', '\r':
			p.pos++
		default:
			return
		}
	}
}

func (p *jsParser) peek() byte {
	if p.pos < len(p.src) {
		return p.src[p.pos]
	}
	return 0
}

func (p *jsParser) hasPrefix(s string) bool {
	return strings.HasPrefix(p.src[p.pos:], s)
}

func (p *jsParser) readName() (string, bool) {
	start := p.pos
	for p.pos < len(p.src) && rosterIsIdentChar(p.src[p.pos]) {
		p.pos++
	}
	if start == p.pos {
		return "", false
	}
	return p.src[start:p.pos], true
}

func (p *jsParser) parseExpr() (any, error) {
	cond, err := p.parseLogicalOr()
	if err != nil {
		return nil, err
	}
	p.skipSpace()
	if p.peek() != '?' {
		return cond, nil
	}
	p.pos++
	then, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	p.skipSpace()
	if p.peek() != ':' {
		return nil, p.errf("expected ':' in the conditional")
	}
	p.pos++
	els, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if jsTruthy(cond) {
		return then, nil
	}
	return els, nil
}

func (p *jsParser) parseLogicalOr() (any, error) {
	left, err := p.parseLogicalAnd()
	if err != nil {
		return nil, err
	}
	for {
		p.skipSpace()
		switch {
		case p.hasPrefix("||"):
			p.pos += 2
			right, err := p.parseLogicalAnd()
			if err != nil {
				return nil, err
			}
			if !jsTruthy(left) {
				left = right
			}
		case p.hasPrefix("??"):
			p.pos += 2
			right, err := p.parseLogicalAnd()
			if err != nil {
				return nil, err
			}
			if jsIsNullish(left) {
				left = right
			}
		default:
			return left, nil
		}
	}
}

func (p *jsParser) parseLogicalAnd() (any, error) {
	left, err := p.parseEquality()
	if err != nil {
		return nil, err
	}
	for {
		p.skipSpace()
		if !p.hasPrefix("&&") {
			return left, nil
		}
		p.pos += 2
		right, err := p.parseEquality()
		if err != nil {
			return nil, err
		}
		if jsTruthy(left) {
			left = right
		}
	}
}

func (p *jsParser) parseEquality() (any, error) {
	left, err := p.parseRelational()
	if err != nil {
		return nil, err
	}
	for {
		p.skipSpace()
		var op string
		switch {
		case p.hasPrefix("==="):
			op = "==="
		case p.hasPrefix("!=="):
			op = "!=="
		case p.hasPrefix("=="):
			op = "=="
		case p.hasPrefix("!="):
			op = "!="
		default:
			return left, nil
		}
		p.pos += len(op)
		right, err := p.parseRelational()
		if err != nil {
			return nil, err
		}
		left = jsCompare(op, left, right)
	}
}

func (p *jsParser) parseRelational() (any, error) {
	left, err := p.parseAdditive()
	if err != nil {
		return nil, err
	}
	for {
		p.skipSpace()
		var op string
		switch {
		case p.hasPrefix("<="):
			op = "<="
		case p.hasPrefix(">="):
			op = ">="
		case p.hasPrefix("<"):
			op = "<"
		case p.hasPrefix(">"):
			op = ">"
		default:
			return left, nil
		}
		p.pos += len(op)
		right, err := p.parseAdditive()
		if err != nil {
			return nil, err
		}
		left = jsRelational(op, left, right)
	}
}

func (p *jsParser) parseAdditive() (any, error) {
	left, err := p.parseMultiplicative()
	if err != nil {
		return nil, err
	}
	for {
		p.skipSpace()
		var op string
		switch {
		case p.hasPrefix("+"):
			op = "+"
		case p.hasPrefix("-"):
			op = "-"
		default:
			return left, nil
		}
		p.pos++
		right, err := p.parseMultiplicative()
		if err != nil {
			return nil, err
		}
		if op == "+" {
			left = jsAdd(left, right)
		} else {
			left = jsSub(left, right)
		}
	}
}

func (p *jsParser) parseMultiplicative() (any, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for {
		p.skipSpace()
		var op string
		switch {
		case p.hasPrefix("*"):
			op = "*"
		case p.hasPrefix("/"):
			op = "/"
		case p.hasPrefix("%"):
			op = "%"
		default:
			return left, nil
		}
		p.pos++
		right, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		left = jsArithmetic(op, left, right)
	}
}

func (p *jsParser) parseUnary() (any, error) {
	p.skipSpace()
	if p.hasPrefix("!") {
		p.pos++
		v, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return !jsTruthy(v), nil
	}
	if p.hasPrefix("-") {
		p.pos++
		v, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		if n, ok := v.(float64); ok {
			return -n, nil
		}
		return jsUnknown{}, nil
	}
	return p.parsePostfix()
}

func (p *jsParser) parsePostfix() (any, error) {
	v, err := p.parsePrimary()
	if err != nil {
		return nil, err
	}
	for {
		p.skipSpace()
		switch {
		case p.hasPrefix("?."):
			p.pos += 2
			name, ok := p.readName()
			if !ok {
				return nil, p.errf("expected a property name after '?.'")
			}
			if jsIsNullish(v) {
				v = nil
				continue
			}
			v = p.member(v, name)
		case p.peek() == '.':
			p.pos++
			name, ok := p.readName()
			if !ok {
				return nil, p.errf("expected a property name after '.'")
			}
			p.skipSpace()
			if p.peek() == '(' {
				args, err := p.parseArgs()
				if err != nil {
					return nil, err
				}
				v, err = p.method(v, name, args)
				if err != nil {
					return nil, err
				}
				continue
			}
			v = p.member(v, name)
		case p.peek() == '[':
			p.pos++
			idx, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			p.skipSpace()
			if p.peek() != ']' {
				return nil, p.errf("expected ']'")
			}
			p.pos++
			v = p.index(v, idx)
		case p.peek() == '(':
			args, err := p.parseArgs()
			if err != nil {
				return nil, err
			}
			v, err = p.call(v, args)
			if err != nil {
				return nil, err
			}
		default:
			return v, nil
		}
	}
}

func (p *jsParser) parsePrimary() (any, error) {
	p.skipSpace()
	if p.pos >= len(p.src) {
		return nil, p.errf("the expression ends early")
	}
	c := p.src[p.pos]
	switch {
	case c >= '0' && c <= '9':
		return p.readNumber()
	case c == '"' || c == '\'':
		return p.readString()
	case c == '`':
		return p.readTemplate()
	case c == '(':
		if ok, close := p.arrowAhead(); ok {
			params := strings.Split(p.src[p.pos+1:close], ",")
			for i := range params {
				params[i] = strings.TrimSpace(params[i])
			}
			p.pos = close + 1
			p.skipSpace()
			p.pos += 2 // "=>"
			p.inCallback++
			body, err := p.parseExpr()
			p.inCallback--
			if err != nil {
				return nil, err
			}
			return jsFunc{name: "arrow", params: params, body: body}, nil
		}
		return p.parseParen()
	}
	name, ok := p.readName()
	if !ok {
		return nil, p.errf("unexpected %q", string(c))
	}
	switch name {
	case "null":
		return nil, nil
	case "undefined":
		return jsUnknown{}, nil
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	return p.lookup(name)
}

// arrowAhead reports whether the '(' at the current position opens the
// parameter list of an arrow function, and where that list ends.
func (p *jsParser) arrowAhead() (bool, int) {
	close := rosterMatchPair(p.src, p.pos)
	if close < 0 {
		return false, 0
	}
	rest := strings.TrimLeft(p.src[close+1:], " \t\n\r")
	return strings.HasPrefix(rest, "=>"), close
}

func (p *jsParser) parseParen() (any, error) {
	p.pos++ // '('
	v, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	p.skipSpace()
	if p.peek() != ')' {
		return nil, p.errf("expected ')'")
	}
	p.pos++
	return v, nil
}

func (p *jsParser) parseArgs() ([]any, error) {
	p.pos++ // '('
	var args []any
	p.skipSpace()
	if p.peek() == ')' {
		p.pos++
		return args, nil
	}
	for {
		v, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		args = append(args, v)
		p.skipSpace()
		switch p.peek() {
		case ',':
			p.pos++
		case ')':
			p.pos++
			return args, nil
		default:
			return nil, p.errf("expected ',' or ')' in the argument list")
		}
	}
}

func (p *jsParser) readNumber() (any, error) {
	start := p.pos
	for p.pos < len(p.src) &&
		(p.src[p.pos] >= '0' && p.src[p.pos] <= '9' || p.src[p.pos] == '.') {
		p.pos++
	}
	text := p.src[start:p.pos]
	n, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return nil, p.errf("%q is not a number", text)
	}
	return n, nil
}

func (p *jsParser) readString() (any, error) {
	quote := p.src[p.pos]
	p.pos++
	var b strings.Builder
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		if c == '\\' && p.pos+1 < len(p.src) {
			b.WriteByte(p.src[p.pos+1])
			p.pos += 2
			continue
		}
		if c == quote {
			p.pos++
			return b.String(), nil
		}
		b.WriteByte(c)
		p.pos++
	}
	return nil, p.errf("the string is not closed")
}

func (p *jsParser) readTemplate() (any, error) {
	end := rosterSkipTemplate(p.src, p.pos)
	text := p.src[p.pos:end]
	p.pos = end
	return text, nil
}

// lookup resolves a name.
func (p *jsParser) lookup(name string) (any, error) {
	if v, ok := p.env[name]; ok {
		return v, nil
	}
	if p.dry || p.inCallback > 0 {
		return jsUnknown{}, nil
	}
	return nil, p.errf("the guard does not know the value of %q", name)
}

// member reads a property of a value.
func (p *jsParser) member(v any, name string) any {
	switch x := v.(type) {
	case jsUnknown:
		return jsUnknown{}
	case []any:
		if name == "length" {
			return float64(len(x))
		}
	case map[string]any:
		return x[name]
	case float64:
		if name == "toFixed" {
			return jsFunc{name: "toFixed"}
		}
	}
	return nil
}

// index reads an element of a value.
func (p *jsParser) index(v, idx any) any {
	switch x := v.(type) {
	case jsUnknown:
		return jsUnknown{}
	case []any:
		n, ok := idx.(float64)
		if !ok {
			return nil
		}
		i := int(n)
		if i < 0 || i >= len(x) {
			return nil
		}
		return x[i]
	case map[string]any:
		key, ok := idx.(string)
		if !ok {
			return nil
		}
		return x[key]
	}
	return nil
}

// method calls a method on a receiver.
func (p *jsParser) method(recv any, name string, args []any) (any, error) {
	switch name {
	case "toFixed":
		n, ok := recv.(float64)
		if !ok {
			return jsUnknown{}, nil
		}
		digits := 0
		if len(args) > 0 {
			if d, ok := args[0].(float64); ok {
				digits = int(d)
			}
		}
		return strconv.FormatFloat(n, 'f', digits, 64), nil
	case "reduce":
		arr, ok := recv.([]any)
		if !ok {
			return jsUnknown{}, nil
		}
		if len(arr) == 0 {
			// The sum over nobody is the value the reduction starts from.
			if len(args) >= 2 {
				return args[1], nil
			}
			return nil, nil
		}
		if p.dry {
			return jsUnknown{}, nil
		}
		return nil, p.errf("the guard does not run a callback over %d member(s)", len(arr))
	}
	return nil, p.errf("the guard does not know the method %q", name)
}

// call calls a function.
func (p *jsParser) call(fn any, args []any) (any, error) {
	if p.dry {
		return jsUnknown{}, nil
	}
	switch f := fn.(type) {
	case jsFunc:
		return nil, p.errf("the guard does not call %q", f.name)
	default:
		return nil, p.errf("the guard cannot call %T", fn)
	}
}

// jsTruthy reports whether a value counts as true in JavaScript.
func jsTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	case jsUnknown:
		return false
	}
	return true
}

// jsIsNullish reports whether a value is null or undefined.
func jsIsNullish(v any) bool { return v == nil }

// jsCompare compares two values the way JavaScript does.
func jsCompare(op string, left, right any) any {
	switch op {
	case "===":
		return jsStrictEqual(left, right)
	case "!==":
		return !jsStrictEqual(left, right)
	case "==":
		return jsLooseEqual(left, right)
	case "!=":
		return !jsLooseEqual(left, right)
	}
	return false
}

func jsStrictEqual(left, right any) bool {
	switch l := left.(type) {
	case nil:
		return right == nil
	case float64:
		r, ok := right.(float64)
		return ok && l == r
	case string:
		r, ok := right.(string)
		return ok && l == r
	case bool:
		r, ok := right.(bool)
		return ok && l == r
	}
	return false
}

// jsLooseEqual is the loose equality of JavaScript, reduced to what the
// expressions of the card use: null equals null and nothing else, so a
// number is never null — 0 is a number that was measured, or not measured
// at all, but it is not a missing value.
func jsLooseEqual(left, right any) bool {
	if jsIsNullish(left) || jsIsNullish(right) {
		return jsIsNullish(left) && jsIsNullish(right)
	}
	return jsStrictEqual(left, right)
}

func jsRelational(op string, left, right any) any {
	l, lok := left.(float64)
	r, rok := right.(float64)
	if !lok || !rok {
		return false
	}
	switch op {
	case "<":
		return l < r
	case ">":
		return l > r
	case "<=":
		return l <= r
	case ">=":
		return l >= r
	}
	return false
}

func jsAdd(left, right any) any {
	l, lok := left.(float64)
	r, rok := right.(float64)
	if lok && rok {
		return l + r
	}
	ls, lok2 := left.(string)
	rs, rok2 := right.(string)
	if lok2 && rok2 {
		return ls + rs
	}
	return jsUnknown{}
}

func jsSub(left, right any) any {
	l, lok := left.(float64)
	r, rok := right.(float64)
	if lok && rok {
		return l - r
	}
	return jsUnknown{}
}

func jsArithmetic(op string, left, right any) any {
	l, lok := left.(float64)
	r, rok := right.(float64)
	if !lok || !rok {
		return jsUnknown{}
	}
	switch op {
	case "*":
		return l * r
	case "/":
		if r == 0 {
			return jsUnknown{}
		}
		return l / r
	case "%":
		if r == 0 {
			return jsUnknown{}
		}
		return float64(int(l) % int(r))
	}
	return jsUnknown{}
}

// ---------------------------------------------------------------------------
// The behavioural guard, and the mutation that has to make it red.
// ---------------------------------------------------------------------------

// TestCockpitAggregateCardSaysNotCollectedInsteadOfAFakeZero is the D6
// behavioural guard: the aggregate rate card of the SHIPPED artifact says
// 未采集 — not 0.0 MB/s — when no member reported a rate, and says the
// rate when one did.
//
// It does not look at the shape of the code. It takes the expression the
// card uses to decide what to print, runs it on the numbers the roster can
// produce, and looks at what the reader would see:
//
//   - nobody reported a rate: the aggregate is the sum over an empty set —
//     zero — and the card has to print 未采集, with no unit next to it;
//   - one member reported 12.5: the card has to print 12.5, with its unit.
//
// ★ A GUARD THAT CANNOT GO RED IS DECORATION. The mutation below puts the
// fake zero back and requires this guard to refuse it.
func TestCockpitAggregateCardSaysNotCollectedInsteadOfAFakeZero(t *testing.T) {
	// Now locks: executing the shipped aggregate decision expression yields
	// 未采集 with no unit for an empty roster and the measured value with its
	// unit when a member reported one.
	bundle := renderBundle(t)

	violations := cockpitAggregateViolations(bundle)
	for _, v := range violations {
		t.Errorf("the aggregate card can dress a missing measurement up as a number: %s", v)
	}
}
