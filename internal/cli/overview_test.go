// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

// Guards for `cmesh overview`, the member-side local overview page.
//
// The page and its JSON are a SECOND surface over the same per-network
// facts `cmesh status` reports, so the guards here are about what a
// surface must never do:
//
//	① the page is loopback-only BY REFUSAL — a non-loopback --addr exits
//	  non-zero and leaves the port closed, because the page shows the
//	  machine's whole multi-network state;
//	② an empty state root gets an honest empty state with a join hint —
//	  never a fabricated "0 members" that looks like data;
//	③ no credential, passphrase or key material reaches either surface —
//	  the fixture below plants a marker credential and joins with a
//	  marker passphrase, and both surfaces are swept for them;
//	④ the switcher: ?net=<joined> focuses that one network (and marks the
//	  card), ?net=<unknown> renders EVERY network plus an explicit "not
//	  joined" notice — never a blank page;
//	⑤ the hand-written HTML stays tag-balanced in every render shape
//	  (multi-network, focused, empty), because a page that eats the rest
//	  of the document is a page that can silently hide cards.
//
// The fixtures are real state roots (real encrypted device identities,
// real discovery configs) whose anchors are loopback addresses the
// egress policy refuses — the collector fails fast per network and the
// network shows up as an errored card, which is exactly the shape the
// page must render honestly.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// startOverviewServer starts the real overview server against a state
// root on a free loopback port, waits until it answers, and returns its
// base URL. It stops when the test ends.
func startOverviewServer(t *testing.T, root, pass string, timeout time.Duration) string {
	t.Helper()
	bind, err := loopbackListenAddr(freePort(t))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serveOverview(ctx, bind, root, pass, timeout) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("the overview server did not stop after its context was cancelled")
		}
	})
	base := "http://" + bind
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(base + "/api/overview")
		if err == nil {
			resp.Body.Close()
			return base
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the overview server never answered on its own port")
	return ""
}

// overviewFetch gets one URL from a running overview server and returns
// the body of a 200 answer.
func overviewFetch(t *testing.T, url string) string {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s = %d: %s", url, resp.StatusCode, body)
	}
	return string(body)
}

// overviewFixtureRoot builds a state root with the named networks joined:
// each has a REAL encrypted device identity (pass is its passphrase) and
// a saved discovery config pointing at a loopback anchor, which the
// egress policy refuses — so the collector reports the network with an
// error and no view, deterministically and without touching a real
// anchor.
func overviewFixtureRoot(t *testing.T, pass string, names ...string) string {
	t.Helper()
	acc, err := identity.GenerateAccount()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for _, name := range names {
		dir := filepath.Join(root, "groups", name)
		if _, err := ensureDeviceIdentity(dir, pass); err != nil {
			t.Fatalf("the %s fixture device identity: %v", name, err)
		}
		cfg := map[string]any{
			"account_id":      acc.ID().String(),
			"account_pub":     acc.PublicKey(),
			"discovery_addrs": []string{"127.0.0.1:1"},
			"saved_at":        time.Now().UTC().Format(time.RFC3339),
		}
		blob, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "discovery.json"), blob, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// TestOverviewRefusesNonLoopbackBindAndListensNowhere is guard ①.
//
// ★ THE MUTATION THAT MAKES THIS RED.
//
// In internal/cli/overview.go, make loopbackListenAddr's default branch
// accept: `return net.JoinHostPort(host, port), nil`. The refusal
// disappears, runOverview goes on to serve on the requested address, and
// this test goes red twice over: the watchdog kills the wait ("is still
// running: it is serving") on 0.0.0.0 and on the wildcard form, and the
// dial after the return finds a listener.
func TestOverviewRefusesNonLoopbackBindAndListensNowhere(t *testing.T) {
	root := t.TempDir()
	// Positive control: the loopback spellings are accepted, and the
	// printed URL names what actually listens.
	bare := strings.TrimPrefix(freePort(t), "127.0.0.1")
	got, err := loopbackListenAddr("localhost" + bare)
	if err != nil || got != "127.0.0.1"+bare {
		t.Fatalf("loopbackListenAddr(localhost%s) = %q, %v; want %q with no error", bare, got, err, "127.0.0.1"+bare)
	}
	// The refusals: a wildcard bind, a LAN address, and the empty host
	// (which binds every interface and is the sneakest of the three).
	for _, host := range []string{"0.0.0.0", "192.168.1.5", ""} {
		port := strings.TrimPrefix(freePort(t), "127.0.0.1")
		addr := host + port
		done := make(chan error, 1)
		go func() {
			done <- Run([]string{"overview", "--state", root, "--device-passphrase", "x", "--addr", addr})
		}()
		var runErr error
		select {
		case runErr = <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("overview --addr %s is still running: it is serving, so the loopback refusal is gone", addr)
		}
		var exit ExitError
		if !errors.As(runErr, &exit) || exit.Code == 0 {
			t.Fatalf("overview --addr %s: got %v, want a non-zero exit refusal", addr, runErr)
		}
		if !strings.Contains(runErr.Error(), "loopback") {
			t.Fatalf("overview --addr %s: the refusal %v does not name the loopback rule", addr, runErr)
		}
		// Nothing is listening: a refused bind must leave the port closed,
		// not open a server that merely complains.
		conn, derr := net.DialTimeout("tcp", "127.0.0.1"+port, 300*time.Millisecond)
		if derr == nil {
			conn.Close()
			t.Fatalf("overview --addr %s: something is listening on 127.0.0.1%s after the refusal", addr, port)
		}
	}
}

// TestOverviewEmptyStateSaysSoAndPointsAtJoin is guard ②.
//
// ★ THE MUTATION THAT MAKES THIS RED.
//
// In renderOverviewPage, replace the empty-state block with a card loop
// over a fabricated zero-count network (or simply delete the block): the
// page loses 未加入任何网络 and the join hint, and — in the fabricated
// variant — sprouts 成员 0, which this test refuses to call data.
func TestOverviewEmptyStateSaysSoAndPointsAtJoin(t *testing.T) {
	t.Setenv("CMESH_ALLOW_PRIVATE_DISCOVERY", "")
	base := startOverviewServer(t, t.TempDir(), "unused-pass", 300*time.Millisecond)
	page := overviewFetch(t, base+"/")
	if !strings.Contains(page, "未加入任何网络") {
		t.Fatalf("the empty state does not say nothing is joined:\n%s", page)
	}
	if !strings.Contains(page, "cmesh join") {
		t.Fatalf("the empty state has no join hint:\n%s", page)
	}
	// The honesty line: an empty machine renders NO counts at all. A zero
	// that was never measured would read like a fact about a network.
	if strings.Contains(page, "成员 0") || strings.Contains(page, "在线 0") {
		t.Fatalf("the empty state invented zero counts:\n%s", page)
	}
	if strings.Contains(page, "data-net=") {
		t.Fatalf("an empty machine rendered network cards:\n%s", page)
	}
	var doc overviewDocument
	if err := json.Unmarshal([]byte(overviewFetch(t, base+"/api/overview")), &doc); err != nil {
		t.Fatalf("the overview JSON does not parse: %v", err)
	}
	if len(doc.Networks) != 0 {
		t.Fatalf("an empty state root reported %v", doc.Networks)
	}
}

// TestOverviewLeaksNoCredentialOrPassphrase is guard ③.
//
// The fixture plants a marker credential in the saved configuration's
// invite field (where a careless writer would put it) and joins with a
// marker passphrase (the passphrase IS used, to load the device key).
// Both surfaces — the page and the JSON — are then swept for both
// markers.
//
// ★ THE MUTATION THAT MAKES THIS RED.
//
// Add the gathered config to a surface — e.g. let collect() copy
// `rep.statusReport` fields from anywhere in the state directory, or
// append err.Error() from the config DECODE path into the document's
// Error field — and the sweep finds the marker. The data-net assertion
// first proves the fixture network really rendered, so a mutation that
// skips collection cannot green the sweep by rendering nothing.
func TestOverviewLeaksNoCredentialOrPassphrase(t *testing.T) {
	t.Setenv("CMESH_ALLOW_PRIVATE_DISCOVERY", "")
	const credMarker = "cmesh1.OVERVIEW-LEAK-CRED-MARKER.aaa"
	const passMarker = "overview-leak-pass-marker"
	root := overviewFixtureRoot(t, passMarker, "leaknet")
	// Plant the credential marker where the state keeps its entry string.
	cfgPath := filepath.Join(root, "groups", "leaknet", "discovery.json")
	blob, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(blob, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg["invite"] = credMarker
	if blob, err = json.Marshal(cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, blob, 0o600); err != nil {
		t.Fatal(err)
	}

	base := startOverviewServer(t, root, passMarker, 300*time.Millisecond)
	page := overviewFetch(t, base+"/")
	api := overviewFetch(t, base+"/api/overview")

	// The fixture network really rendered: the sweep below is about what
	// travels WITH it, not about an empty page that trivially holds no
	// secret.
	if !strings.Contains(page, `data-net="leaknet"`) {
		t.Fatalf("the fixture network never rendered, so the sweep proves nothing:\n%s", page)
	}
	for _, surface := range []string{page, api} {
		for _, secret := range []string{credMarker, passMarker} {
			if strings.Contains(surface, secret) {
				t.Fatalf("the overview leaked %q through a surface:\n%.400s", secret, surface)
			}
		}
	}
	// And the network's own failure is the only thing the card carries:
	// the anchor refusal, in red, without any invented view.
	if !strings.Contains(page, "err-text") {
		t.Fatalf("the errored network did not render its error in red:\n%s", page)
	}
}

// TestOverviewSwitcherFocusesAndFallsBackHonestly is guard ④.
//
// ★ THE MUTATION THAT MAKES THIS RED.
//
// Make the focused page render nothing (drop the focused card), or make
// the unknown-name branch return early instead of falling back to every
// network: the focused assertion loses its card and marker, and the
// unknown assertion loses its networks or its 未加入 notice.
func TestOverviewSwitcherFocusesAndFallsBackHonestly(t *testing.T) {
	t.Setenv("CMESH_ALLOW_PRIVATE_DISCOVERY", "")
	root := overviewFixtureRoot(t, "switch-pass", "alpha", "beta")
	base := startOverviewServer(t, root, "switch-pass", 300*time.Millisecond)

	all := overviewFetch(t, base+"/")
	if !strings.Contains(all, `data-net="alpha"`) || !strings.Contains(all, `data-net="beta"`) {
		t.Fatalf("the overview page does not render every joined network:\n%s", all)
	}

	focused := overviewFetch(t, base+"/?net=alpha")
	// The focused card may also carry "err" (the fixture's anchor refuses),
	// so the marker is matched as a class-list prefix, not a whole class.
	if !strings.Contains(focused, `class="card focused`) || !strings.Contains(focused, `data-net="alpha"`) {
		t.Fatalf("?net=alpha does not render the alpha card with its focus marker:\n%s", focused)
	}
	if !strings.Contains(focused, "聚焦") {
		t.Fatalf("?net=alpha has no focus marker on the card:\n%s", focused)
	}
	if strings.Contains(focused, `data-net="beta"`) {
		t.Fatalf("?net=alpha must focus ONE network, not also render beta:\n%s", focused)
	}

	unknown := overviewFetch(t, base+"/?net=nonexistent")
	if !strings.Contains(unknown, `data-net="alpha"`) || !strings.Contains(unknown, `data-net="beta"`) {
		t.Fatalf("an unknown focus must still render every joined network:\n%s", unknown)
	}
	if !strings.Contains(unknown, "未加入") {
		t.Fatalf("an unknown focus must say the machine is not in that network:\n%s", unknown)
	}
}

// checkHTMLBalance walks rendered markup the way the HTML tokenizer does:
// <script> and <style> bodies are raw text, comments are skipped, void
// elements never open, and every other start tag must be closed in order.
// It returns "" when the document is balanced, and the problem otherwise.
// Hand-written on purpose: the page's whole promise is "no build step",
// so its guard adds no dependency either.
func checkHTMLBalance(page string) string {
	voidTags := map[string]bool{
		"meta": true, "link": true, "br": true, "hr": true, "img": true, "input": true,
	}
	var stack []string
	raw := "" // inside <script>/<style> until its own closing tag
	for i := 0; i < len(page); {
		if raw != "" {
			closeAt := strings.Index(page[i:], "</"+raw+">")
			if closeAt < 0 {
				return fmt.Sprintf("<%s> is never closed", raw)
			}
			i += closeAt + len(raw) + 3
			// The raw element was pushed when it opened; skipping its body
			// must also close it, or every later tag matches against it.
			if len(stack) > 0 && stack[len(stack)-1] == raw {
				stack = stack[:len(stack)-1]
			}
			raw = ""
			continue
		}
		lt := strings.IndexByte(page[i:], '<')
		if lt < 0 {
			break
		}
		i += lt
		if strings.HasPrefix(page[i:], "<!--") {
			end := strings.Index(page[i:], "-->")
			if end < 0 {
				return "unterminated comment"
			}
			i += end + 3
			continue
		}
		end := strings.IndexByte(page[i:], '>')
		if end < 0 {
			return fmt.Sprintf("unterminated tag at offset %d", i)
		}
		tag := page[i+1 : i+end]
		i += end + 1
		if strings.HasPrefix(tag, "!") || strings.HasPrefix(tag, "?") {
			continue // doctype and processing instructions never open
		}
		fields := strings.Fields(tag)
		if len(fields) == 0 {
			return fmt.Sprintf("empty tag at offset %d", i)
		}
		name := strings.ToLower(fields[0])
		if strings.HasPrefix(tag, "/") {
			name = strings.TrimPrefix(name, "/")
			if len(stack) == 0 || stack[len(stack)-1] != name {
				want := "nothing open"
				if len(stack) > 0 {
					want = "<" + stack[len(stack)-1] + ">"
				}
				return fmt.Sprintf("closing </%s> does not match %s", name, want)
			}
			stack = stack[:len(stack)-1]
			continue
		}
		if voidTags[name] || strings.HasSuffix(tag, "/") {
			continue
		}
		stack = append(stack, name)
		if name == "script" || name == "style" {
			raw = name
		}
	}
	if len(stack) > 0 {
		return fmt.Sprintf("<%s> is never closed", stack[len(stack)-1])
	}
	return ""
}

// TestOverviewHTMLStaysBalanced is guard ⑤: every render shape —
// multi-network, focused, unknown-focus, empty — must be a well-formed
// document. A swallowed </main> or an unclosed card would let one bad
// render eat the rest of the page.
//
// ★ THE MUTATION THAT MAKES THIS RED.
//
// Drop the closing "</article>\n" from renderOverviewCard (the classic
// copy-paste casualty): the multi-network and focused pages go red with
// "<article> is never closed", while the empty page stays green — which
// is why the guard renders all the shapes and not just one.
func TestOverviewHTMLStaysBalanced(t *testing.T) {
	t.Setenv("CMESH_ALLOW_PRIVATE_DISCOVERY", "")
	root := overviewFixtureRoot(t, "balance-pass", "one", "two")
	base := startOverviewServer(t, root, "balance-pass", 300*time.Millisecond)
	emptyBase := startOverviewServer(t, t.TempDir(), "balance-pass", 300*time.Millisecond)
	pages := []struct {
		name string
		body string
	}{
		{"multi-network page", overviewFetch(t, base+"/")},
		{"focused page", overviewFetch(t, base+"/?net=one")},
		{"unknown-focus page", overviewFetch(t, base+"/?net=zzz")},
		{"empty page", overviewFetch(t, emptyBase+"/")},
	}
	for _, p := range pages {
		if problem := checkHTMLBalance(p.body); problem != "" {
			t.Errorf("the %s is not balanced: %s", p.name, problem)
		}
	}
}

// TestOverviewDocumentFromReportsCountsErroredViewsHonest pins the
// mapping from status's per-network reports onto the overview JSON: a
// healthy network carries its counts, an errored network carries ONLY the
// error — the JSON must not even contain zero counts for a view that was
// never gathered (the counts key itself is absent, not 0).
func TestOverviewDocumentFromReportsCountsErroredViewsHonest(t *testing.T) {
	reports := []networkStatusReport{
		{Network: "healthy", statusReport: statusReport{
			AccountID: identity.DeviceID("acct123456789012"),
			Version:   9,
			Online:    1,
			Members: []statusMember{
				{DeviceID: identity.DeviceID("aaaa123456789012"), Online: true, Endpoints: []string{"10.0.0.1:9001"}},
				{DeviceID: identity.DeviceID("bbbb123456789012"), Online: false},
			},
		}},
		{Network: "down", Error: "no member view within 5s (discovery node unreachable, or not approved yet?)"},
	}
	doc := overviewDocumentFromReports(reports, time.Unix(0, 0).UTC())
	if len(doc.Networks) != 2 {
		t.Fatalf("the overview mapped %d networks, want 2", len(doc.Networks))
	}
	healthy := doc.Networks[0]
	if healthy.Network != "healthy" || healthy.Members != 2 || healthy.Online != 1 || healthy.WithEndpoints != 1 {
		t.Fatalf("the healthy network mapped wrong: %+v", healthy)
	}
	if healthy.AccountID != "acct123456789012" || healthy.Version != 9 {
		t.Fatalf("the healthy network lost its view identity: %+v", healthy)
	}
	down := doc.Networks[1]
	if down.Error == "" {
		t.Fatal("the errored network lost its error")
	}
	if down.Members != 0 || down.Online != 0 || down.WithEndpoints != 0 || down.AccountID != "" || down.Version != 0 {
		t.Fatalf("the errored network invented a view: %+v", down)
	}
	blob, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	// omitempty is load-bearing: an absent key is "not gathered", a 0
	// would be "measured empty".
	for _, key := range []string{`"members":0`, `"online":0`, `"account_id":""`} {
		if strings.Contains(string(blob), key) {
			t.Fatalf("the errored network's JSON carries a fabricated %s: %s", key, blob)
		}
	}
}
