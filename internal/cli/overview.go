// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

// `cmesh overview`: the member-side local overview page — one small web
// page answering "which networks does this machine hold, and how does each
// look", with a top switcher between them (the user-facing face of one
// machine, several networks: a network here is exactly the "用户组" a
// member joined, each with its own device identity and its own state
// under groups/<name>/).
//
// SAME SOURCE AS STATUS. The page renders gatherStatusReports — the very
// collector `cmesh status` runs — so the browser view and the CLI view
// cannot drift: a network whose anchor is down is one Error field on both,
// in red on the page, on its own line in the terminal. status stays the
// CLI summary; overview is the same facts through a browser, re-gathered
// on every request (nothing is cached between requests).
//
// WHY THE PAGE IS AN INLINE STRING, and why that does not undo PM-1.
// PM-1 moved the ANCHOR's cockpit out of the binary because it is a ~1 MB
// compressed JS application that most relay nodes never serve. This page
// is the opposite trade: a few KB of hand-written, uncompressed HTML plus
// vanilla JS — no npm, no build step, no second file to install — served
// only by a command a member starts on purpose. Inlining buys "the
// overview needs no web root and no install step" at a cost the binary
// barely notices. If it ever grows a build step, it moves out to disk the
// way the cockpit did.
//
// Loopback is a REFUSAL, not a default: the page shows every network's
// state — the same surface `cmesh status --json` prints on this machine —
// so an operator who points --addr at a non-loopback host gets an error
// and nothing is listened on. A refused bind leaves the port closed.

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

// defaultOverviewAddr is where the overview serves by default. Loopback
// and fixed: the page is this machine's own dashboard, not a service, and
// a fixed default makes the printed URL predictable.
const defaultOverviewAddr = "127.0.0.1:7899"

// overviewFocusQuery is the query parameter that focuses one network
// (?net=<name>) — the "switch account" control at the top of the page.
// An unknown name falls back to every network plus a notice, never to a
// blank page.
const overviewFocusQuery = "net"

// overviewDocument is the /api/overview JSON: one entry per network this
// state root holds. It carries the COUNTS a glance needs, not the member
// rows — the full roster stays `cmesh status --json`'s job. It cannot
// carry a credential, a passphrase or a device private key: the collector
// reads the state files to open sessions, and its reports hold only view
// facts (network name, counts, the per-network error).
type overviewDocument struct {
	GeneratedAt time.Time `json:"generated_at"`
	// Error is a WHOLE-document failure (the state root itself is
	// unreadable). A per-network problem lives on that network's entry.
	Error    string            `json:"error,omitempty"`
	Networks []overviewNetwork `json:"networks"`
}

// overviewNetwork is one network's slice of the overview. An Error and
// the counts are mutually exclusive on purpose: a network whose view
// could not be gathered carries the reason and NO counts — a member
// count for a view that never arrived would be an invented fact.
type overviewNetwork struct {
	Network string `json:"network"`
	Error   string `json:"error,omitempty"`
	// AccountID and Version identify the verified view; empty and zero
	// when the view was not gathered.
	AccountID string `json:"account_id,omitempty"`
	Version   uint64 `json:"version,omitempty"`
	// The counts, omitted entirely when the view was not gathered.
	Online        int `json:"online,omitempty"`
	Members       int `json:"members,omitempty"`
	WithEndpoints int `json:"members_with_endpoints,omitempty"`
}

// runOverview serves the local overview page until interrupted.
func runOverview(args []string) error {
	fs := flag.NewFlagSet("overview", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	state := fs.String("state", "", "state directory (default ~/.cmesh)")
	pass := fs.String("device-passphrase", "", "passphrase for the device files (for scripting)")
	addr := fs.String("addr", defaultOverviewAddr, "loopback address to serve on (any non-loopback bind is refused)")
	timeout := fs.Duration("timeout", defaultStatusSnapshotTimeout, "budget for each network's verified snapshot, per refresh")
	if err := fs.Parse(args); err != nil {
		return ExitError{Code: 2, Err: err}
	}
	// The refusal happens BEFORE anything is listened on — a bad --addr
	// exits with the port closed, not with a server that binds first and
	// apologises after.
	bind, err := loopbackListenAddr(*addr)
	if err != nil {
		return ExitError{Code: 2, Err: err}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := serveOverview(ctx, bind, *state, *pass, *timeout); err != nil {
		return ExitError{Code: 1, Err: err}
	}
	return nil
}

// loopbackListenAddr validates an --addr for the overview and returns the
// address to bind.
//
// The refusal is the feature: the page shows every network's state, so it
// must not listen on anything a neighbour can reach. An EMPTY host
// (":7899") binds every interface and is refused like any other
// non-loopback host. localhost is resolved to 127.0.0.1 at bind time —
// the name can resolve to either stack, and the printed URL should name
// what actually listens.
func loopbackListenAddr(addr string) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("overview --addr %q is not host:port: %w", addr, err)
	}
	switch host {
	case "127.0.0.1", "::1":
	case "localhost":
		host = "127.0.0.1"
	default:
		return "", fmt.Errorf(
			"overview refuses to bind %q: the page shows this machine's whole multi-network state, "+
				"so it serves on the loopback interface only (127.0.0.1, ::1 or localhost)", addr)
	}
	return net.JoinHostPort(host, port), nil
}

// serveOverview runs the overview HTTP server until ctx is done. addr
// must already be loopback-validated (loopbackListenAddr) — the command
// refuses non-loopback binds before this is reached.
func serveOverview(ctx context.Context, addr, state, pass string, timeout time.Duration) error {
	srv := &http.Server{
		Addr:    addr,
		Handler: (&overviewServer{state: state, pass: pass, timeout: timeout}).handler(),
		// The only expected client is this machine's browser, but a
		// half-open connection should not hold a header read forever.
		ReadHeaderTimeout: 10 * time.Second,
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("overview: %w", err)
	}
	fmt.Fprintf(os.Stdout, "listening on http://%s\n", addr)
	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ln) }()
	select {
	case <-ctx.Done():
		// The drain is BOUNDED on purpose. A client (Go's own transport
		// among them) can park a connection it dialled but never sent a
		// request on; such a connection sits in StateNew on this side, and
		// Shutdown would hold the stop for its full five-second force-idle
		// rule waiting for it. Half a second of grace covers any in-flight
		// response on a loopback page; whatever is left is dropped — the
		// operator asked the process to stop, not to finish serving.
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			srv.Close()
		}
		return nil
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

// overviewServer serves the overview page and its JSON against one state
// root. Values are read per request, so state changes are visible without
// a restart.
type overviewServer struct {
	state   string
	pass    string
	timeout time.Duration
}

func (s *overviewServer) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handlePage)
	mux.HandleFunc("/api/overview", s.handleJSON)
	return mux
}

// setOverviewHeaders is common to both answers: no caching (the data is
// "now"), and a CSP that allows only this origin plus the page's own
// inline script and style — the page fetches /api/overview and nothing
// else.
func setOverviewHeaders(w http.ResponseWriter, ctype string) {
	w.Header().Set("Content-Type", ctype)
	// The page and the JSON are the only two answers this server gives;
	// nosniff keeps a mistyped body from being promoted into something
	// executable by a curious client.
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy",
		"default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; img-src 'self' data:")
}

// collect gathers the per-network facts fresh for ONE request: the same
// collector `cmesh status` runs, with no probe and the multi-network
// contract (a network's failure is that network's Error, never a hidden
// network). The subtitle's promise — refresh re-reads — is a promise
// about this function, which is why nothing is cached.
func (s *overviewServer) collect() overviewDocument {
	root, err := stateDir(s.state)
	if err != nil {
		return overviewDocument{Error: err.Error(), Networks: []overviewNetwork{}}
	}
	nets, err := enumerateStateNetworks(root)
	if err != nil {
		return overviewDocument{Error: err.Error(), Networks: []overviewNetwork{}}
	}
	reports, _, _ := gatherStatusReports(nets, statusGatherOptions{
		Pass:    s.pass,
		Timeout: s.timeout,
	})
	return overviewDocumentFromReports(reports, time.Now().UTC())
}

// overviewDocumentFromReports maps status's per-network reports onto the
// overview's counts. A report with an Error keeps the error and gets NO
// counts: the view was not gathered, so a member count would be invented.
func overviewDocumentFromReports(reports []networkStatusReport, now time.Time) overviewDocument {
	doc := overviewDocument{GeneratedAt: now, Networks: make([]overviewNetwork, 0, len(reports))}
	for _, r := range reports {
		n := overviewNetwork{Network: r.Network, Error: r.Error}
		if r.Error == "" {
			n.AccountID = r.AccountID.String()
			n.Version = r.Version
			n.Members = len(r.Members)
			n.Online = r.Online
			for _, m := range r.Members {
				if len(m.Endpoints) > 0 {
					n.WithEndpoints++
				}
			}
		}
		doc.Networks = append(doc.Networks, n)
	}
	return doc
}

func (s *overviewServer) handlePage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	doc := s.collect()
	page := renderOverviewPage(doc, strings.TrimSpace(r.URL.Query().Get(overviewFocusQuery)))
	setOverviewHeaders(w, "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write([]byte(page))
}

func (s *overviewServer) handleJSON(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	blob, err := json.MarshalIndent(s.collect(), "", "  ")
	if err != nil {
		http.Error(w, "overview: "+err.Error(), http.StatusInternalServerError)
		return
	}
	setOverviewHeaders(w, "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(blob)
}

// overviewStatusLine is the one-line summary a card carries: counts when
// the view was gathered, the network's own error when it was not. The
// inline script rebuilds this exact shape from /api/overview, so the two
// must stay in sync — the page still works with the script disabled, the
// script only makes the line fresher than the server render.
func overviewStatusLine(n overviewNetwork) string {
	if n.Error != "" {
		return "错误：" + n.Error
	}
	parts := []string{
		fmt.Sprintf("成员 %d · 在线 %d", n.Members, n.Online),
		"锚点正常",
	}
	if n.Version > 0 {
		parts = append(parts, fmt.Sprintf("视图 v%d", n.Version))
	}
	parts = append(parts, fmt.Sprintf("端点 %d/%d", n.WithEndpoints, n.Members))
	return strings.Join(parts, " · ")
}

// renderOverviewPage renders the whole page server-side: shell, switcher,
// notices, and the cards with the values collect() just gathered. The
// inline script re-fetches /api/overview and updates one line per card in
// place; when the SET of visible networks changes under a rendered page
// it reloads, because a count update cannot express "a network was joined
// or left".
func renderOverviewPage(doc overviewDocument, focus string) string {
	focusKnown := focus == ""
	var focused overviewNetwork
	for _, n := range doc.Networks {
		if focus != "" && n.Network == focus {
			focusKnown = true
			focused = n
		}
	}
	visible := make([]string, 0, len(doc.Networks))
	cards := doc.Networks
	if focusKnown && focus != "" {
		cards = []overviewNetwork{focused}
	}
	for _, n := range cards {
		visible = append(visible, n.Network)
	}

	var b strings.Builder
	b.WriteString(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>cmesh 总览</title>
<style>
body{font-family:system-ui,sans-serif;margin:0 auto;max-width:720px;padding:16px;color:#1a1a1a;background:#fafafa}
h1{font-size:1.4rem;margin:0}
.sub{color:#666;font-size:.9rem;margin:.4rem 0}
button{font:inherit;padding:4px 14px;border:1px solid #ccc;border-radius:6px;background:#fff;cursor:pointer}
.switcher{display:flex;flex-wrap:wrap;gap:8px;margin:12px 0}
.tab{padding:4px 12px;border:1px solid #ccc;border-radius:16px;text-decoration:none;color:#333;background:#fff}
.tab.active{background:#1a1a1a;color:#fff;border-color:#1a1a1a}
.card{border:1px solid #ddd;border-radius:8px;padding:12px 16px;margin:12px 0;background:#fff}
.card.focused{border-color:#1a1a1a;box-shadow:0 0 0 2px #1a1a1a}
.card.err{border-color:#b00020}
.card h2{font-size:1.05rem;margin:0 0 8px}
.badge{font-size:.75rem;background:#1a1a1a;color:#fff;border-radius:4px;padding:1px 6px;vertical-align:middle;margin-left:6px}
.line{margin:0;color:#333}
.err-text{color:#b00020}
.notice{background:#fff3cd;border:1px solid #e0c36a;border-radius:8px;padding:10px 14px}
.empty{border:1px dashed #bbb;border-radius:8px;padding:24px;text-align:center;color:#555}
</style>
</head>
<body>
<header>
<h1>cmesh 总览</h1>
<p class="sub">数据来自本机的多网状态目录，每次刷新都重新读取；本页只监听本机回环地址。</p>
<p class="sub"><span id="updated"></span><button id="reload" type="button">刷新</button></p>
`)
	renderOverviewSwitcher(&b, doc, focus)
	b.WriteString("</header>\n<main>\n")
	if doc.Error != "" {
		b.WriteString(`<p class="notice err-text">读取状态目录失败：` + html.EscapeString(doc.Error) + "</p>\n")
	}
	if focus != "" && !focusKnown {
		b.WriteString(`<p class="notice">本机未加入网络 ` + html.EscapeString(focus) +
			`：下面显示已加入的全部网络。</p>` + "\n")
	}
	if len(doc.Networks) == 0 {
		b.WriteString(`<div class="empty">
<p>本机尚未加入任何网络。</p>
<p>加入第一个网络：<code>cmesh join --network 名字=凭证</code>（或用邀请串，详见 <code>cmesh join --help</code>）。</p>
</div>
`)
	}
	for _, n := range cards {
		renderOverviewCard(&b, n, focusKnown && focus != "")
	}
	b.WriteString(`</main>
<script>
'use strict';
var VISIBLE = ` + string(mustOverviewJSON(visible)) + `;
function line(n) {
  if (n.error) { return '错误：' + n.error; }
  var parts = ['成员 ' + n.members + ' · 在线 ' + n.online, '锚点正常'];
  if (n.version) { parts.push('视图 v' + n.version); }
  parts.push('端点 ' + (n.members_with_endpoints || 0) + '/' + n.members);
  return parts.join(' · ');
}
function refresh() {
  fetch('/api/overview').then(function (r) {
    if (!r.ok) { throw new Error('http ' + r.status); }
    return r.json();
  }).then(function (doc) {
    var shown = (doc.networks || []).filter(function (n) {
      return VISIBLE.indexOf(n.network) !== -1;
    });
    var cards = {};
    Array.prototype.forEach.call(document.querySelectorAll('article[data-net]'), function (c) {
      cards[c.getAttribute('data-net')] = c;
    });
    var reload = shown.length !== Object.keys(cards).length;
    shown.forEach(function (n) {
      var card = cards[n.network];
      if (!card) { reload = true; return; }
      var el = card.querySelector('[data-line]');
      if (!el) { return; }
      el.textContent = line(n);
      el.className = n.error ? 'line err-text' : 'line';
    });
    if (reload) { location.reload(); return; }
    var t = document.getElementById('updated');
    if (t) { t.textContent = '已刷新 ' + new Date().toLocaleTimeString(); }
  }).catch(function () {});
}
refresh();
document.getElementById('reload').addEventListener('click', refresh);
</script>
</body>
</html>
`)
	return b.String()
}

// renderOverviewSwitcher is the "switch account" row: 全部 plus one tab
// per joined network. Every network is equal here — the state root's own
// directory is a network named "default" like any other, with no
// privilege beyond its position.
func renderOverviewSwitcher(b *strings.Builder, doc overviewDocument, focus string) {
	if len(doc.Networks) == 0 {
		return
	}
	b.WriteString(`<nav class="switcher" aria-label="网络切换">`)
	active := " active"
	if focus != "" {
		active = ""
	}
	b.WriteString(`<a class="tab` + active + `" href="/">全部</a>`)
	for _, n := range doc.Networks {
		a := ""
		if n.Network == focus {
			a = " active"
		}
		href := "/?" + overviewFocusQuery + "=" + url.PathEscape(n.Network)
		b.WriteString(`<a class="tab` + a + `" href="` + html.EscapeString(href) + `">` +
			html.EscapeString(n.Network) + `</a>`)
	}
	b.WriteString("</nav>\n")
}

// renderOverviewCard is one network's card: name, the status line, and —
// when this page focuses that network — the focus marker. An errored
// network keeps its card and the reason in red: a down anchor is a fact
// about that network, not a reason to hide it.
func renderOverviewCard(b *strings.Builder, n overviewNetwork, focused bool) {
	class := "card"
	if focused {
		class += " focused"
	}
	if n.Error != "" {
		class += " err"
	}
	b.WriteString(`<article class="` + class + `" data-net="` + html.EscapeString(n.Network) + `">`)
	b.WriteString("<h2>" + html.EscapeString(n.Network))
	if focused {
		b.WriteString(`<span class="badge">聚焦</span>`)
	}
	b.WriteString("</h2>\n")
	lineClass := "line"
	if n.Error != "" {
		lineClass = "line err-text"
	}
	b.WriteString(`<p class="` + lineClass + `" data-line="` + html.EscapeString(n.Network) + `">` +
		html.EscapeString(overviewStatusLine(n)) + "</p>\n")
	b.WriteString("</article>\n")
}

// mustOverviewJSON marshals a small server-chosen value for the inline
// script. The inputs are network names this binary enumerated itself, so
// a marshal error is a programming error, not a runtime condition.
func mustOverviewJSON(v any) []byte {
	blob, err := json.Marshal(v)
	if err != nil {
		panic("cmesh: the overview page data cannot marshal: " + err.Error())
	}
	return blob
}
