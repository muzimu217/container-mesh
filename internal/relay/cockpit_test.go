// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package relay

// Tests for the cockpit: the accepted prototype, built into the Web layer
// on disk (web/dist) and served by the anchor from its Web root.
//
// The BINARY embeds none of it (PM-1, guarded in webroot_test.go). So the
// artifact audits here read web/dist — the built Web layer — and SKIP
// loudly when it has not been built (`cd web && npm ci && npm run build`;
// CI builds it with Node 22 and refuses the skip). The serving-layer tests
// use fixture Web roots and run everywhere.
//
// Three things are pinned here: the built app must reference NOTHING
// outside its own root (it has to render inside a container with no
// network), the roster document must carry the fields the cockpit reads,
// and the panel must not carry data that is not the roster's — no demo
// device names, no fake telemetry (D3), and no roster of its own (D4).

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// TestCockpitAssetsAreLocal: the built app may only reference its OWN
// assets. A CDN link or a web font would make the cockpit fail exactly
// where it is most needed — an isolated container.
func TestCockpitAssetsAreLocal(t *testing.T) {
	files, ok := cockpitArtifactFiles(t)
	if !ok {
		t.Skipf(webDistSkipHint)
	}
	var index []byte
	for _, f := range files {
		if f.name == "index.html" {
			index = f.data
		}
	}
	if index == nil {
		t.Fatal("the built web layer has no index.html")
	}
	// Every resource reference must be relative.
	refRe := regexp.MustCompile(`(?:src|href)\s*=\s*"([^"]+)"`)
	for _, m := range refRe.FindAllStringSubmatch(string(index), -1) {
		ref := m[1]
		if strings.HasPrefix(ref, "http://") || strings.HasPrefix(ref, "https://") ||
			strings.HasPrefix(ref, "//") {
			t.Errorf("the cockpit references an external resource: %s", ref)
		}
		if !strings.HasPrefix(ref, "./") && !strings.HasPrefix(ref, "/") {
			t.Errorf("the cockpit references a relative path that is not rooted: %s", ref)
		}
	}
}

// TestCockpitBundleHasNoBrowserProcessPrimitives: the cockpit is browser code
// and must never contain a Node/Python process-execution primitive. A plain
// `RegExp.exec()` is legal JavaScript library code and is deliberately not
// blacklisted here; this guard targets actual process APIs and module loaders.
func TestCockpitBundleHasNoBrowserProcessPrimitives(t *testing.T) {
	files, ok := cockpitArtifactFiles(t)
	if !ok {
		t.Skipf(webDistSkipHint)
	}
	for _, f := range files {
		if !strings.HasSuffix(f.name, ".js") {
			continue
		}
		text := string(f.data)
		for _, primitive := range []string{
			"child_process", "execSync", "spawnSync", "process.spawn", "require(\"child_process\")",
		} {
			if strings.Contains(text, primitive) {
				t.Errorf("the browser bundle contains a process-execution primitive %q in %s", primitive, f.name)
			}
		}
	}
}

// TestCockpitFetchesOnlyOurEndpoint: the app talks to this origin and
// nothing else.
func TestCockpitFetchesOnlyOurEndpoint(t *testing.T) {
	files, ok := cockpitArtifactFiles(t)
	if !ok {
		t.Skipf(webDistSkipHint)
	}
	sawAPI := false
	for _, f := range files {
		if !strings.HasSuffix(f.name, ".js") {
			continue
		}
		text := string(f.data)
		if strings.Contains(text, "/api/mesh") {
			sawAPI = true
		}
		// A fetch to an absolute origin would phone home.
		if regexp.MustCompile(`fetch\(\s*["']https?://`).MatchString(text) {
			t.Errorf("the cockpit fetches from an external origin: %s", f.name)
		}
	}
	if !sawAPI {
		t.Error("the cockpit bundle does not reference /api/mesh — it may not be wired to the roster")
	}
}

// TestCockpitPayloadCarriesEveryFieldItReads: the page reads these
// member fields; the API must supply them.
//
// container_config is deliberately NOT in the required list: since the
// env self-report (2026-12-09) it is a CONDITIONAL key — present iff the
// member announced its own environment, omitted otherwise. Its two
// contracts live in TestThePayloadOmitsWhatItNeverMeasured (absence for
// the unreported, verbatim passthrough for the reported). This guard
// additionally pins the omission side for a member this fixture never
// gave an env to.
func TestCockpitPayloadCarriesEveryFieldItReads(t *testing.T) {
	acc, err := identity.GenerateAccount()
	if err != nil {
		t.Fatal(err)
	}
	members := identity.NewMemberList(acc.ID())
	dev, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	cert, err := acc.IssueCert(dev, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := members.Add(*cert); err != nil {
		t.Fatal(err)
	}
	srv := New(Config{PanelToken: "tok", AnchorDeviceID: dev.ID()})
	srv.EnableDiscovery(members)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	defer srv.StopDiscovery()

	req, err := http.NewRequest(http.MethodGet, ts.URL+"/api/mesh", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Panel-Token", "tok")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var raw map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		t.Fatal(err)
	}
	// Top level.
	for _, k := range []string{
		"account_id", "version", "roster_version", "generated_at", "network_name",
		"discovery_status", "is_cached", "last_sync_at", "retry_in_seconds",
		"summary", "zones", "members",
	} {
		if _, ok := raw[k]; !ok {
			t.Errorf("the payload has no %q", k)
		}
	}
	zones, _ := raw["zones"].([]any)
	if len(zones) != 1 {
		t.Fatalf("the payload has %d zones, want 1 (this deployment is one place)", len(zones))
	}
	zone, _ := zones[0].(map[string]any)
	for _, k := range []string{
		"zone_id", "zone_name", "zone_code", "environment_type", "location_label",
		"geo_lat", "geo_lng", "geo_coord_label", "description", "position_3d",
	} {
		if _, ok := zone[k]; !ok {
			t.Errorf("a zone has no %q", k)
		}
	}
	list, _ := raw["members"].([]any)
	if len(list) != 1 {
		t.Fatalf("the payload has %d members, want 1", len(list))
	}
	row, _ := list[0].(map[string]any)
	for _, k := range []string{
		"device_id", "display_name", "zone_id", "zone_name", "geo_lat", "geo_lng",
		"geo_city", "geo_coord_label", "role", "is_anchor", "is_local",
		"container_archetype", "has_public_inbound", "nat_type_label", "in_roster",
		"online", "endpoints", "last_seen", "transport", "peers_connected",
		"active_comm_summary", "diagnostic_reason", "diagnostic_suggestion",
	} {
		if _, ok := row[k]; !ok {
			t.Errorf("a member row has no %q", k)
		}
	}
	// This fixture's member never announced an environment, so its row
	// must carry NO container_config key — the conditional-key contract.
	if _, ok := row["container_config"]; ok {
		t.Errorf("a member without an env announce carries container_config %+v — the block must be omitted, not filled", row["container_config"])
	}
	if row["transport"] != "direct" && row["transport"] != "relay" &&
		row["transport"] != "pending" && row["transport"] != "unavailable" {
		t.Errorf("transport = %v, want one of direct/relay/pending/unavailable", row["transport"])
	}
	if row["geo_city"] == "" {
		t.Error("geo_city is empty; the cockpit shows it")
	}
}

// TestCockpitDoesNotInventGeography: cmesh does not collect locations, so
// the payload must say "not registered" rather than name a city.
func TestCockpitDoesNotInventGeography(t *testing.T) {
	acc, err := identity.GenerateAccount()
	if err != nil {
		t.Fatal(err)
	}
	members := identity.NewMemberList(acc.ID())
	dev, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	cert, err := acc.IssueCert(dev, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := members.Add(*cert); err != nil {
		t.Fatal(err)
	}
	srv := New(Config{PanelToken: "tok", AnchorDeviceID: dev.ID()})
	srv.EnableDiscovery(members)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	defer srv.StopDiscovery()

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/mesh", nil)
	req.Header.Set("X-Panel-Token", "tok")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var raw struct {
		Zones []struct {
			GeoCoordLabel string `json:"geo_coord_label"`
		} `json:"zones"`
		Members []struct {
			GeoCity string `json:"geo_city"`
		} `json:"members"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		t.Fatal(err)
	}
	if len(raw.Zones) == 0 || !strings.Contains(raw.Zones[0].GeoCoordLabel, "未登记") {
		t.Errorf("the zone does not say the location is unregistered: %+v", raw.Zones)
	}
	if len(raw.Members) == 0 || !strings.Contains(raw.Members[0].GeoCity, "未登记") {
		t.Errorf("a member does not say its location is unregistered: %+v", raw.Members)
	}
}

// TestCockpitIsServedAtPanel: the built app is what /panel serves.
//
// ★ THE MUTATION THAT MAKES THIS GUARD GO RED: in internal/relay/relay.go,
// change the mux line `mux.HandleFunc("/panel/", s.handleCockpit)` to
// `mux.HandleFunc("/panel/", s.handlePanelLite)` — the panel route then
// serves the LIGHT single-file page instead of the mounted application.
//
// The redirect is untouched, so TestPanelRedirectsToItsSlashForm stays
// green, and the page still answers 200 — but the document is the light
// page, and TestCockpitIsServedAtPanel goes red with "GET /panel does
// not look like the built app": the light page's first 2048 bytes carry
// neither "<div id=" nor "<script", while the mounted index.html carries
// both. TestCockpitAssetsLoadThroughTheMount goes red with it ("the
// served page references no assets").
func TestCockpitIsServedAtPanel(t *testing.T) {
	acc, err := identity.GenerateAccount()
	if err != nil {
		t.Fatal(err)
	}
	members := identity.NewMemberList(acc.ID())
	srv := New(Config{PanelToken: "tok"})
	srv.SetWebRoot(fixtureWebRoot(t, fixtureWebLayer()))
	srv.EnableDiscovery(members)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	defer srv.StopDiscovery()

	resp, err := http.Get(ts.URL + "/panel")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /panel = %d, want 200", resp.StatusCode)
	}
	body := make([]byte, 2048)
	n, _ := resp.Body.Read(body)
	if !strings.Contains(string(body[:n]), "<div id=") && !strings.Contains(string(body[:n]), "<script") {
		t.Errorf("GET /panel does not look like the built app: %.120s", body[:n])
	}
}

// TestCockpitAssetsLoadThroughTheMount: the panel must work at the URL the
// STARTUP BANNER prints, which is "/panel" — no trailing slash.
//
// This test used to concatenate "/panel/" by hand and then fetch the
// references under it. That asserted the author's assumption instead of the
// browser's behaviour: for a document at "/panel" the base is "/", so a
// browser resolves "./assets/x.js" to "/assets/x.js", which the binary does
// not serve. The shell loaded 200, both assets 404'd, and the panel was a
// blank page — with this test green (doubao-cloud-vm-01, round 59).
//
// The fix is a redirect from /panel to /panel/, and the test now resolves
// references the way an HTTP client does: follow the redirect, then join the
// reference against the URL that actually served the document.
func TestCockpitAssetsLoadThroughTheMount(t *testing.T) {
	acc, err := identity.GenerateAccount()
	if err != nil {
		t.Fatal(err)
	}
	members := identity.NewMemberList(acc.ID())
	srv := New(Config{PanelToken: "tok"})
	srv.SetWebRoot(fixtureWebRoot(t, fixtureWebLayer()))
	srv.EnableDiscovery(members)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	defer srv.StopDiscovery()

	// Ask for the banner's URL exactly, and let the client follow redirects.
	resp, err := http.Get(ts.URL + "/panel")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /panel = %d, want 200 after redirect", resp.StatusCode)
	}
	// The document URL after redirects is what the browser uses as its base.
	base, err := url.Parse(resp.Request.URL.String())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(base.Path, "/") {
		t.Fatalf("the panel was served at %q, which is not a directory: relative assets resolve to /assets/* and 404", base.Path)
	}
	page, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	refs := regexp.MustCompile(`(?:src|href)\s*=\s*"([^"]+)"`).FindAllStringSubmatch(string(page), -1)
	if len(refs) == 0 {
		t.Fatal("the served page references no assets")
	}
	for _, m := range refs {
		ref := m[1]
		if strings.HasPrefix(ref, "http") || strings.HasPrefix(ref, "//") {
			t.Errorf("external reference in the served page: %s", ref)
			continue
		}
		// Resolve against the SERVED URL, the way a browser does.
		target, err := base.Parse(ref)
		if err != nil {
			t.Errorf("cannot resolve %s against %s: %v", ref, base, err)
			continue
		}
		ar, err := http.Get(target.String())
		if err != nil {
			t.Errorf("GET %s: %v", target, err)
			continue
		}
		_ = ar.Body.Close()
		if ar.StatusCode != http.StatusOK {
			t.Errorf("the page at %s references %s, which resolves to %s and returns %d", base.Path, ref, target.Path, ar.StatusCode)
			continue
		}
		if strings.HasSuffix(ref, ".js") && !strings.Contains(ar.Header.Get("Content-Type"), "javascript") {
			t.Errorf("%s was served as %q, not JavaScript", target.Path, ar.Header.Get("Content-Type"))
		}
	}
}

// TestPanelRedirectsToItsSlashForm: the redirect itself is the contract the
// test above depends on, so pin it directly.
//
// The redirect exists ONLY while the Web layer is installed — without one,
// /panel is an honest 404 JSON and there is nothing to redirect into
// (TestPanelWithoutWebRootReturnsHonest404JSON pins that side). The fixture
// root here is what "installed" means on disk.
func TestPanelRedirectsToItsSlashForm(t *testing.T) {
	members := identity.NewMemberList("acct")
	srv := New(Config{PanelToken: "tok"})
	srv.SetWebRoot(fixtureWebRoot(t, fixtureWebLayer()))
	srv.EnableDiscovery(members)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	defer srv.StopDiscovery()

	// A client that does NOT follow redirects sees where it is being sent.
	// Go's default client follows the 308 and would hand back the final 200,
	// which is exactly the shape of "assert the assumption, not the
	// behaviour" this file has been burned by before — the no-follow client
	// is constructed explicitly so nobody can quietly revert it
	// (doubao-cloud-vm-01, round 60).
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := client.Get(ts.URL + "/panel")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPermanentRedirect {
		t.Errorf("GET /panel = %d, want %d — without the redirect the browser resolves ./assets to /assets and the panel is blank",
			resp.StatusCode, http.StatusPermanentRedirect)
	}
	if loc := resp.Header.Get("Location"); loc != "/panel/" {
		t.Errorf("Location = %q, want /panel/", loc)
	}
	// And uncacheable: a cached 308 would outlive any later change of the
	// mount and poison a tester's "remove the redirect, see red" check.
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control on the redirect = %q, want no-store", cc)
	}
}

// TestCockpitIndexReferencesBuiltAssets ensures the built index.html and the
// built asset files agree on every local JS/CSS reference: a build can
// appear green while its dist is stale or half-copied, and this makes the
// dist itself the source of truth.
func TestCockpitIndexReferencesEmbeddedAssets(t *testing.T) {
	dist, ok := webDistDir(t)
	if !ok {
		t.Skipf(webDistSkipHint)
	}
	index, err := os.ReadFile(filepath.Join(dist, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	refs := regexp.MustCompile(`(?:src|href)\s*=\s*"(\./assets/[^"?#]+)"`).FindAllStringSubmatch(string(index), -1)
	if len(refs) == 0 {
		t.Fatal("built index.html references no local assets")
	}
	for _, match := range refs {
		name := strings.TrimPrefix(match[1], "./")
		if _, err := os.Stat(filepath.Join(dist, filepath.FromSlash(name))); err != nil {
			t.Errorf("index.html references %s, but the built web layer has no such asset: %v", match[1], err)
		}
	}
}

// single-node "simulate" buttons are gone. Those buttons mutated the
// in-memory roster to fake a device's liveness or endpoints — still visible
// and clickable after the scenario switcher was removed
// (doubao-cloud-vm-01, round 58). A production cockpit must not be able to
// paint a device as something it is not.
//
// The check runs against the SHIPPED bundle, not the old single-file page:
// that page is no longer served by any route, and a blacklist that scans a
// file nothing serves proves nothing about the binary.
//
// The surface is EVERY file of the embedded cockpit — index.html included.
// The old version scanned the JavaScript bundles only, so a demo name
// printed in the page shell was invisible to it (M4-4).
func TestCockpitHasNoDemoControls(t *testing.T) {
	files, ok := cockpitArtifactFiles(t)
	if !ok {
		t.Skipf(webDistSkipHint)
	}
	scanned := 0
	for _, f := range files {
		scanned++
		for _, bad := range cockpitDemoBlacklist {
			// ★ The design-specification page's placeholder names are NOT
			// on this list, and they do not need an exemption either: they were
			// renamed to the `spec-example-*` family (2026-11-29) and the
			// artifact was rebuilt, so the criterion's literal "0 hits" holds
			// for them as well.
			//
			// What keeps them honest is a SEPARATE invariant, not an excuse:
			// cockpitSpecPlaceholderNames holds them, with the region they may
			// appear in and the exact number of times.
			// TestCockpitSpecPlaceholderStaysOnTheSpecPage pins it — the
			// names may only appear in their region, only as often as the
			// list allows, and only next to the disclaimer.
			if bytes.Contains(f.data, []byte(bad)) {
				t.Errorf("the shipped cockpit artifact still contains prototype-only machinery (%q) in %s", bad, f.name)
			}
		}
	}
	if scanned == 0 {
		t.Fatal("no file of the built web layer was found to scan — the cockpit build is missing")
	}
}

// TestCockpitDesignSpecCarriesItsDisclaimer: the specification page's
// placeholder names are placeholders, and the page has to SAY so.
// They appear only on that page, inside a sentence that says the device
// names there are placeholders, not members of this network. A
// placeholder nobody guards is just an open door — someone could
// later delete the disclaimer and the names would read as real devices. So
// this pins the disclaimer itself: it must stay in the artifact, and it
// must sit near every name it excuses (doubao-cloud-vm-01, round 60;
// M4-4 extended it to the whole list).
func TestCockpitDesignSpecCarriesItsDisclaimer(t *testing.T) {
	files, ok := cockpitArtifactFiles(t)
	if !ok {
		t.Skipf(webDistSkipHint)
	}
	found := false
	for _, f := range files {
		for _, e := range cockpitSpecPlaceholderNames {
			if !bytes.Contains(f.data, []byte(e.token)) {
				continue
			}
			if e.scope[cockpitScopeSpec] == 0 {
				continue
			}
			found = true
			d := cockpitScopeMarkers[cockpitScopeSpec].disclaimer
			if !bytes.Contains(f.data, []byte(d[0])) || !bytes.Contains(f.data, []byte(d[1])) {
				t.Errorf("%s uses %s but no longer says the names on that page are placeholders "+
					"(both %q and %q must be present) — the placeholder names have lost their cover",
					f.name, e.token, d[0], d[1])
			}
		}
	}
	if !found {
		t.Error("the design-specification page's placeholder names are gone from the artifact; " +
			"update cockpitSpecPlaceholderNames")
	}
}

// TestCockpitMultiNetworkSwitcherIsHonestAboutMeshAttach pins the boundary
// page's honest split between what SHIPPED and what stays reserved.
//
// ★ The panel's multi-network switcher used to be a preview dialog with no
// opener (dead code removed 2026-12-11, Round 163): switching networks is a
// real shipped feature now, so the dialog's "预留扩展槽位" wording must be
// GONE — its return means the dead modal came back. The mesh-level claim it
// used to preview (one client attached to several networks at once) is still
// future, and the boundary page must keep saying so: both halves —
// "面板顶栏的多网络切换已上线" and "单客户端多挂载仍是预留能力" — are
// load-bearing; either alone overclaims or underclaims.
func TestCockpitMultiNetworkSwitcherIsHonestAboutMeshAttach(t *testing.T) {
	files, ok := cockpitArtifactFiles(t)
	if !ok {
		t.Skipf(webDistSkipHint)
	}
	shipped, reserved, deadPreview := false, false, false
	for _, f := range files {
		if bytes.Contains(f.data, []byte("面板顶栏的多网络切换已上线")) &&
			bytes.Contains(f.data, []byte("单客户端多挂载仍是预留能力")) {
			shipped, reserved = true, true
		}
		if bytes.Contains(f.data, []byte("预留扩展槽位，不伪装成已上线功能")) {
			deadPreview = true
		}
	}
	if !shipped || !reserved {
		t.Errorf("the boundary page no longer carries the honest shipped/reserved split " +
			"(\"面板顶栏的多网络切换已上线\" + \"单客户端多挂载仍是预留能力\")")
	}
	if deadPreview {
		t.Errorf("the removed multi-mesh preview dialog's wording (\"预留扩展槽位，不伪装成已上线功能\") " +
			"is back in the artifact — the dead modal came back")
	}
}

// TestCockpitShippedBinaryCarriesNoDemoContent scans the PRODUCT BINARY —
// the thing an external tester runs `strings` on.
//
// ★ Since the two-layer install (PM-1) the binary embeds NO frontend at
// all, so the old positive control is INVERTED: the binary must NOT carry
// the panel's index.html sentinel. Any hit means the embed came back —
// and TestCoreBinaryEmbedsNoFrontendAssets (webroot_test.go) pins the same
// property from the title side.
//
// Every demo identity — the prototype's device names, its fake roster
// data, its controls, the invented networks, the specification page's
// placeholder names — must hit the binary ZERO times. The Web layer's
// artifact is audited separately (the guards in this file that read
// web/dist); nothing the frontend shows can reach this scan any more.
func TestCockpitShippedBinaryCarriesNoDemoContent(t *testing.T) {
	bin := buildProductBinary(t)

	// Inverted positive control: the page shell is OUT of the binary.
	sentinel := []byte("<title>cmesh — 容器与设备私有组网客户端</title>")
	if bytes.Contains(bin, sentinel) {
		t.Fatalf("the built binary still carries the panel's index.html (%q) — "+
			"the frontend embed came back, violating PM-1", string(sentinel))
	}

	for _, bad := range cockpitDemoBlacklist {
		if n := bytes.Count(bin, []byte(bad)); n > 0 {
			t.Errorf("the product binary contains the demo content %q (%d hit(s)): "+
				"an external `strings cmesh | grep -F %s` scan hits it, want 0",
				bad, n, bad)
		}
	}

	for _, name := range cockpitAllDemoIdentities() {
		if n := bytes.Count(bin, []byte(name)); n > 0 {
			t.Errorf("the product binary holds the demo identity %q %d time(s), want 0: "+
				"the binary embeds no frontend (PM-1), so every hit is Go-side demo content",
				name, n)
		}
	}
}

// TestCockpitSpecPlaceholderStaysOnTheSpecPage keeps the specification
// page's placeholder names honest. Three things have to hold at
// the same time:
//
//   - every placeholder name the page prints is written down in
//     cockpitSpecPlaceholderNames (a name nobody listed is a name nobody
//     checked);
//   - a placeholder name appears ONLY inside the region its entry
//     names — the roster views and the 3D scene are not the specification
//     page, and the multi-mesh modal is not the specification page either;
//   - it appears there no more often than the entry allows, so the list
//     cannot grow into a hiding place.
//
// ★ THIS IS THE GUARD THAT MATTERS MOST for the criterion's literal "0
// hits". The prototype's own device names are gone from the page (renamed
// to `spec-example-*` on 2026-11-29), so they hit the blacklist zero
// times — the criterion holds with no carve-out. But renaming them would
// have been worthless if the page's placeholder names were then
// free to wander: "spec-example-anchor" printed in the roster view would
// read as a real device, and NO guard would notice, because it is not on
// the blacklist. This test is what notices.
func TestCockpitSpecPlaceholderStaysOnTheSpecPage(t *testing.T) {
	placeholders := map[string]cockpitSpecPlaceholder{}
	for _, e := range cockpitSpecPlaceholderNames {
		if _, dup := placeholders[e.token]; dup {
			t.Errorf("the placeholder list names %q twice", e.token)
		}
		placeholders[e.token] = e
	}

	files, ok := cockpitArtifactFiles(t)
	if !ok {
		t.Skipf(webDistSkipHint)
	}

	// ★ Every placeholder name that appears in the artifact must
	// be one of the listed ones, and must stay inside its region.
	//
	// The list is scanned first (so a listed name that has gone missing is
	// reported), then the artifact is scanned for the `spec-example-*`
	// family, so a placeholder that was added to the page but NOT
	// to the list is reported too.
	found := 0
	for _, f := range files {
		for _, e := range cockpitSpecPlaceholderNames {
			if !bytes.Contains(f.data, []byte(e.token)) {
				continue
			}
			found++
			cockpitCheckPlaceholderScope(t, f, e)
		}
	}
	if found == 0 {
		t.Errorf("none of the specification page's placeholder names is in the artifact any more; " +
			"update cockpitSpecPlaceholderNames")
	}

	// ★ A placeholder on the page that nobody wrote down: the
	// family is matched by its prefix, so a new `spec-example-*` name that
	// was added to the page without a list entry goes red here.
	//
	// The scope check is NOT repeated for the listed names — the loop above
	// already did it, and a second pass would report the same violation
	// twice.
	for _, f := range files {
		for _, name := range cockpitSpecPlaceholderTokensIn(f.data) {
			if _, ok := placeholders[name]; !ok {
				t.Errorf("%s prints the placeholder name %q, and the placeholder list does not name it; "+
					"either delete it from the product or write it down with a region and an exact count",
					f.name, name)
			}
		}
	}
}

// TestCockpitDemoResidueIsOnlyTheKnownOne pins the residue: the demo data
// that is still in the artifact, on the product's live code path, with no
// region excuse.
//
// The residue is `zone_anchor_hub` — the PROTOTYPE's anchor zone id. The
// shipped 3D scene compares a zone id against it in two places, to paint
// the anchor zone differently — but the product's own zone id is
// `zone_self_hosted` (cockpit_model.go), so those comparisons can never
// match. It is inert (TestCockpitPrototypeZoneResidueIsInert), but
// "inert" is not "absent", and an external `strings` scan hits it.
//
// ★ The residue is pinned, not tolerated by silence: it must be exactly
// the documented token, exactly as often as documented, and it must not
// grow. A new prototype string on the live path goes red here.
func TestCockpitDemoResidueIsOnlyTheKnownOne(t *testing.T) {
	files, ok := cockpitArtifactFiles(t)
	if !ok {
		t.Skipf(webDistSkipHint)
	}

	for _, r := range cockpitDemoResidues {
		hits := 0
		for _, f := range files {
			hits += bytes.Count(f.data, []byte(r.token))
		}
		if hits != r.count {
			t.Errorf("the demo residue %q appears %d time(s) in the artifact, want %d: "+
				"the residue has changed — update cockpitDemoResidues, or take the data out of the product",
				r.token, hits, r.count)
		}
	}

	// ★ THE TABLE IS EMPTY, SO THE ABSENCE OF EVERY FORMER RESIDUE IS
	// PINNED TOO. cockpitDemoResidues was emptied on 2026-11-28 when the
	// last entry (the prototype's anchor zone id) was taken out of the
	// frontend and the artifact was rebuilt. A table that only shrank
	// would let the id come back silently; this pins that it cannot.
	for _, token := range []string{"zone_anchor_hub"} {
		hits := 0
		for _, f := range files {
			hits += bytes.Count(f.data, []byte(token))
		}
		if hits != 0 {
			t.Errorf("the former residue %q appears %d time(s) in the artifact, want 0: "+
				"it was taken out on 2026-11-28 and must not come back without a new entry "+
				"in cockpitDemoResidues", token, hits)
		}
	}
}

// TestCockpitLivePathNamesNoUnknownIdentity is the completeness guard for
// the LIVE path — the part the previous guard could not see.
//
// The blacklist can only hit what it lists, so a NEW demo name would slip
// through it. This guard reads the panel's TEXT — the strings the operator
// actually reads, which the minifier keeps out of the className values —
// and demands that every identity-like name in there is on the known list.
//
// The names it finds are the ones the panel prints as words: the device
// names of the specification page, and the network names of the
// multi-mesh modal. A name that nobody wrote down goes red here.
//
// ★ The scan is deliberately narrow: identity-like names only (lower-case
// words joined by dashes), and only inside text nodes, so the panel's
// styling classes and the three.js internals do not drown it.
//
// ★ The three known categories are not equally free. A name on
// cockpitProductOwnNames is only REGISTERED here — it carries no region
// and no count, because it is the product's own truth (the network is
// called "container-mesh"). A placeholder name on
// cockpitSpecPlaceholderNames is REGISTERED here AND CONSTRAINED there:
// TestCockpitSpecPlaceholderStaysOnTheSpecPage holds it to the
// specification region and to its exact count. Registering a name here is
// not permission to print it anywhere.
func TestCockpitLivePathNamesNoUnknownIdentity(t *testing.T) {
	known := map[string]string{}
	for _, e := range cockpitSpecPlaceholderNames {
		known[e.token] = "placeholder"
	}
	for _, r := range cockpitDemoResidues {
		known[r.token] = "residue"
	}
	for _, n := range cockpitProductOwnNames {
		known[n] = "the product's own name"
	}

	files, ok := cockpitArtifactFiles(t)
	if !ok {
		t.Skipf(webDistSkipHint)
	}
	for _, f := range files {
		for _, token := range cockpitIdentityNamesInText(f.data) {
			if _, ok := known[token]; !ok {
				t.Errorf("%s shows the identity-like name %q to the operator, and it is on neither the "+
					"placeholder list nor the residue list: the criterion's zero-hits would miss it. "+
					"Write it down, or take it out of the product", f.name, token)
			}
		}
	}
}

// cockpitProductOwnNames are the product's own names — they look like the
// demo names but they are the truth.
var cockpitProductOwnNames = []string{
	"container-mesh",
}

// reCockpitTextNode matches a text node of the minified bundle: the
// template literal right after `children:`. The className values are a
// different key, so the styling never reaches this scan.
var reCockpitTextNode = regexp.MustCompile("children:(?:\\[)?`([^`]*)`")

// reCockpitIdentityLike matches an identity-like name: lower-case words
// joined by dashes, at least two of them ("prod-container-mesh",
// "gpu-trainer-02").
var reCockpitIdentityLike = regexp.MustCompile(`\b[a-z][a-z0-9]*(?:-[a-z0-9]+){1,4}\b`)

// cockpitIdentityNamesInText returns the identity-like names the panel
// shows as text.
func cockpitIdentityNamesInText(data []byte) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range reCockpitTextNode.FindAllSubmatch(data, -1) {
		text := string(m[1])
		for _, tok := range reCockpitIdentityLike.FindAllString(text, -1) {
			if seen[tok] {
				continue
			}
			seen[tok] = true
			out = append(out, tok)
		}
	}
	sort.Strings(out)
	return out
}

// TestCockpitDemoCriterionMissesOnlyKnownIdentities is the completeness
// guard of D3.
//
// The criterion is "zero hits". A blacklist can only hit what it lists, so
// the list has to be checked against the artifact: every demo identity the
// artifact still carries must be written down in the placeholder
// list or in the residue list.
//
// ★ This is what keeps the criterion honest: when the frontend drops the
// names, the lists shrink; when somebody adds a new demo name, this test
// goes red with the name in the message — instead of the name slipping
// through a list that nobody re-checked.
func TestCockpitDemoCriterionMissesOnlyKnownIdentities(t *testing.T) {
	known := map[string]string{}
	for _, e := range cockpitSpecPlaceholderNames {
		known[e.token] = "placeholder"
	}
	for _, r := range cockpitDemoResidues {
		known[r.token] = "residue"
	}

	files, ok := cockpitArtifactFiles(t)
	if !ok {
		t.Skipf(webDistSkipHint)
	}
	for _, f := range files {
		for _, name := range cockpitAllDemoIdentities() {
			if !bytes.Contains(f.data, []byte(name)) {
				continue
			}
			if _, ok := known[name]; !ok {
				t.Errorf("%s carries the demo identity %q, which is on neither the placeholder list nor the residue list: "+
					"the criterion's zero-hits would miss it. Write it down, or take it out of the product",
					f.name, name)
			}
		}
	}
}

// TestCockpitPrototypeZoneResidueIsInert pins the one piece of prototype
// data that IS still in the product's live code path.
//
// The shipped 3D scene compares a zone id against "zone_anchor_hub" — the
// PROTOTYPE's anchor zone id — in two places, to paint the anchor zone
// differently. The product's own zone id is "zone_self_hosted"
// (cockpit_model.go), so those comparisons can never match.
//
// That is a leftover, not a fake device: it cannot make the scene paint a
// zone that does not exist. But it IS prototype data in the product, and an
// external `strings` scan of the binary hits it. So the guard says what is
// true — the anchor's payload never carries that zone id — and the finding
// is written down instead of being quietly accepted.
//
// Fixing it means editing web/src/components/IsometricMeshCockpit.tsx and
// rebuilding the artifact, which is the frontend's line, not this one's.
func TestCockpitPrototypeZoneResidueIsInert(t *testing.T) {
	// ★ 2026-11-28: the residue was TAKEN OUT. The dead comparisons in
	// web/src/components/IsometricMeshCockpit.tsx (a zone id that never
	// matched the product's own) are gone, and the artifact was rebuilt —
	// so the prototype's id no longer appears anywhere. This test now
	// pins the ABSENCE: if the id ever comes back (a revert, a stale
	// copy of the design source), this goes red.
	const residue = "zone_anchor_hub"

	// The artifact half needs the built Web layer; the behavioural half
	// below runs everywhere.
	files, ok := cockpitArtifactFiles(t)
	if !ok {
		t.Logf("artifact half skipped: %s", webDistSkipHint)
	} else {
		for _, f := range files {
			if bytes.Contains(f.data, []byte(residue)) {
				t.Errorf("the prototype's zone id %q is back in %s; take it out of the frontend "+
					"and rebuild, or record it in cockpitDemoResidues with a region and an exact count",
					residue, f.name)
			}
		}
	}

	// The behavioural half is unchanged: the anchor never emits that zone
	// id, whatever the artifact says.
	acc, err := identity.GenerateAccount()
	if err != nil {
		t.Fatal(err)
	}
	members := identity.NewMemberList(acc.ID())
	dev, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	cert, err := acc.IssueCert(dev, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := members.Add(*cert); err != nil {
		t.Fatal(err)
	}
	srv := New(Config{PanelToken: "tok", AnchorDeviceID: dev.ID()})
	srv.EnableDiscovery(members)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	defer srv.StopDiscovery()

	req, err := http.NewRequest(http.MethodGet, ts.URL+"/api/mesh", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Panel-Token", "tok")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var payload MeshResponse
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
	for _, z := range payload.Zones {
		if z.ZoneID == residue {
			t.Errorf("the payload carries the prototype's zone id %q; the 3D scene would paint a prototype zone", residue)
		}
	}
	for _, m := range payload.Members {
		if m.ZoneID == residue {
			t.Errorf("member %s carries the prototype's zone id %q; the 3D scene would paint a prototype zone",
				m.DeviceID, residue)
		}
	}
	if len(payload.Zones) == 0 {
		t.Fatal("the payload has no zones")
	}
	if payload.Zones[0].ZoneID != cockpitZoneID {
		t.Errorf("the payload's zone id = %q, want %q (the product's own zone id): "+
			"the prototype's %q must match nothing", payload.Zones[0].ZoneID, cockpitZoneID, residue)
	}
}

// cockpitPrototypeDemoNames is the prototype's demo corpus: every device
// name and device id the design prototype invented. The product ships none
// of them.
//
// ★ As of 2026-11-29 the design-specification page does not print them
// either: its four example devices were renamed to the `spec-example-*`
// family (see cockpitSpecPlaceholderNames) and the artifact was rebuilt.
// So this whole corpus hits ZERO in the artifact and in the product
// binary — which is what makes the criterion's literal "0 hits" hold
// without an exemption.
//
// Source: design-prototypes/aistudio-v1/src/data/meshSnapshots.ts and
// design-prototypes/aistudio-v1/src/components/IsometricMeshCockpit.tsx.
// The list is written out here on purpose: a test that reads its own
// expectations out of a directory it does not ship would stop guarding
// anything the moment that directory is deleted.
var cockpitPrototypeDemoNames = []string{
	// device ids
	"dev_01_anchor_hk",
	"dev_02_local_ws",
	"dev_03_gpu_fra",
	"dev_04_ci_sandbox",
	"dev_05_home_nas",
	"dev_06_hk_infer",
	"dev_07_hk_sandbox",
	// display names
	"anchor-hk-01",
	"macbook-studio-local",
	"gpu-trainer-02",
	"ci-runner-ephemeral",
	"home-nas-vault",
	"hk-infer-blade-02",
	"hk-sandbox-worker-03",
}

// cockpitPrototypeDemoData is the fake ROSTER data the prototype carried:
// zones, aliases, endpoints, coordinates, images, work directories and the
// telemetry table. Every one of these is invented, so none of them may
// reach the product.
var cockpitPrototypeDemoData = []string{
	// fake zones
	"zone_cloud_prod",
	"zone_edge_sandbox",
	"自托管锚点机房",
	"欧洲云端与本机集群",
	"亚太受限沙箱与家庭内网区",
	// fake aliases
	"香港自托管发现锚点",
	"法兰克福推理容器 A100",
	"东京受限构建沙箱",
	"新加坡家庭私有云归档节点",
	// fake coordinates and cities
	"中国香港 (HKG)",
	"瑞士苏黎世 (ZRH)",
	"德国法兰克福 (FRA)",
	"日本东京 (NRT)",
	"新加坡 (SIN)",
	"22.32°N, 114.17°E",
	// fake endpoints
	"203.0.113.10:41820",
	"[2001:db8:hk::10]:41820",
	"198.51.100.89:41820",
	"100.64.0.88:41820",
	// fake images and runtimes
	"ghcr.io/cmesh-net/anchor",
	"ghcr.io/cmesh-net/ci-agent",
	"pytorch/pytorch:2.4-cuda12.1-cmesh",
	"oci-runc (Docker 26.1)",
	"containerd (Kubernetes Pod",
	"gVisor runsc",
	"Alpine 3.20",
	// fake work directories
	"/var/lib/cmesh-anchor",
	"/workspace/checkpoints",
	"/workspace/build-artifacts",
	// fake telemetry
	"INITIAL_TELEMETRY",
	"42天 18小时",
	"14天 06小时",
	"名册分发 v42",
	"P2P 直连活跃",
	"实时流推送 (1.5s)",
	"香港锚点信标",
	"欧洲直连",
	"99.98",
}

// cockpitPrototypeControls is the prototype's machinery: the scenario
// switcher, the buttons that faked a device's liveness, the default-ON
// toggle that appended two invented Hong Kong machines to the live roster,
// and the write endpoint those buttons called.
var cockpitPrototypeControls = []string{
	"BASE_SCENARIOS",
	"PROTOTYPE STATE SWITCHER",
	"btnSimToggleOnline",
	"btnSimToggleEndpoint",
	"SimToggle",
	"_savedEndpoints",
	"getMeshDataByScenario",
	"simulateHkMultiNodes",
	"EXTRA_HK_CLUSTER_NODES",
	"/api/mesh/action",
	"模拟离线",
	"恢复上线",
	"用户模拟离线",
	"香港自托管公网锚点",
	"法兰克福裸露刀片",
	"苏黎世锥形 NAT",
	"东京全封闭隔离",
	"新加坡 CGNAT 归档",
	"香港3机智能聚合",
}

// cockpitDemoNetworkNames are the demo NETWORKS the panel used to name: the
// network it claimed to be connected to and the networks it promised for
// the future.
//
// Source: the design prototype's web/src/App.tsx ("● 当前激活网络:
// prod-container-mesh (acct_9f82c104 …)") and the specification page's
// "一机多网" extension slot.
//
// ★ THE IMPORTANT ONE, AND IT IS NOW HISTORY: `prod-container-mesh` and
// `acct_9f82c104` used to be printed by the MULTI-MESH MODAL, which a user
// opens from the panel's own toolbar ("多网切换", web/src/App.tsx:537). That
// is a LIVE path, and it showed the operator a network name and an account
// id that did not exist. The modal was cleaned on 2026-11-28 — it now names
// the LIVE network ("本机自组网", web/src/App.tsx:829) — and the
// specification page's examples were renamed to `spec-example-*` on
// 2026-11-29.
//
// ⇒ Every one of these hits ZERO in the artifact and in the product
// binary. They stay on this list as the corpus the blacklist enforces.
var cockpitDemoNetworkNames = []string{
	"prod-container-mesh",
	"acct_9f82c104",
	"ai-agent-sandbox-net",
	"home-private-cloud",
	"corp-dev-mesh",
	"home-lab-mesh",
}

// cockpitDemoBlacklist is what must hit ZERO times in the shipped
// artifact and in the product binary — the criterion's "0 hits", with no
// excuse.
//
// ★ THE CRITERION IS "ZERO HITS", NOT "ZERO DEVICE NAMES". The panel used
// to invent a whole network — a network name, an account id, the networks
// it would support one day — and those strings are as much "demo data" as
// a device name is: an operator reading them believes the network is
// called "prod-container-mesh" and belongs to "acct_9f82c104".
//
// ★ As of 2026-11-29 this list has NO exemptions: the prototype's device
// names, its fake roster data and its controls all hit ZERO in the
// artifact and in the binary, so the criterion's literal "0 hits" holds
// with nothing carved out. The names that used to need an exemption were
// renamed on the specification page (spec-example-*) and the artifact was
// rebuilt; the guards for the specification page's own placeholder
// names live in cockpitSpecPlaceholderNames, with their own scope and count.
var cockpitDemoBlacklist = func() []string {
	out := make([]string, 0, len(cockpitPrototypeDemoNames)+len(cockpitPrototypeDemoData)+
		len(cockpitPrototypeControls))
	out = append(out, cockpitPrototypeDemoNames...)
	out = append(out, cockpitPrototypeDemoData...)
	out = append(out, cockpitPrototypeControls...)
	return out
}()

// cockpitSpecPlaceholder is one placeholder name the
// design-specification page prints, with the region it may appear in and
// how many times.
//
// ★ The region matters as much as the count. A name printed on the
// design-specification page is a specification; the same name printed in
// the multi-mesh modal — which the operator opens from the panel's own
// toolbar — is a live claim about the network, and a specification-page
// allowance cannot cover that.
//
// ★ WHY THIS IS NOT THE OLD "EXEMPTION" LIST: an exemption was a carve-out
// from the criterion ("0 hits, except these"). A placeholder name is
// not a carve-out at all — it is product content that happens to be a
// placeholder. The criterion's blacklist hits it ZERO times and
// needs no exception. What this list holds is a DIFFERENT invariant: the
// specification page's placeholder names must stay inside the
// specification page, must not multiply, and must keep their disclaimer.
// Without this list the panel would be free to print "spec-example-anchor"
// in the roster view, where it would read as a real device.
type cockpitSpecPlaceholder struct {
	token string
	why   string
	// scope is the region the token may appear in, and how many times.
	scope map[string]int
}

// cockpitDemoResidue is one demo identity that is still in the artifact,
// on the product's live code path, with no region excuse.
//
// It is the residue of the criterion: the criterion wants 0 hits, and
// every residue is one hit that is still there.
type cockpitDemoResidue struct {
	token string
	why   string
	// count is how many times it appears in the artifact.
	count int
}

// cockpitSpecPlaceholderNames is the specification page's placeholder
// names. It is short on purpose: a placeholder nobody can see is
// how a fake roster comes back.
//
// ★ These are NOT exemptions from the criterion. The criterion's blacklist
// (cockpitDemoBlacklist) hits every one of these tokens ZERO times in the
// artifact and in the product binary, so "0 hits" holds literally, with
// nothing carved out.
//
// ★ What this list holds instead is the invariant that KEEPS them honest
// now that they are not exempt: the specification page's placeholder
// names must (a) stay inside the specification region, (b) not appear more
// often than the count below, and (c) keep the disclaimer sentence next to
// them. The region is what makes the difference between "a specification
// that names example devices" and "a panel that shows a device that does
// not exist" — the operator reaches the roster view and the 3D scene from
// the panel's own toolbar, so a placeholder that escaped into
// those paths would be a fake roster entry.
//
// Source: web/src/components/DesignSystemManual.tsx — the "四维正交状态矩阵"
// table (four device placeholders, each printed twice: once in the
// disclaimer sentence above the table, once in the table row) and the
// "一机多网" extension slot (four network placeholders, each printed
// once).
//
// ★ The prototype's own names are gone from the page: they used to be
// printed here under their prototype spellings and needed an exemption.
// They were renamed to the `spec-example-*` family on 2026-11-29 and the
// artifact was rebuilt, so the criterion's literal "0 hits" now holds.
var cockpitSpecPlaceholderNames = []cockpitSpecPlaceholder{
	{"spec-example-anchor", "the specification page's placeholder for the self-hosted discovery anchor; printed in the disclaimer sentence and in the state-matrix row", map[string]int{cockpitScopeSpec: 2}},
	{"spec-example-container", "the specification page's placeholder for the online direct container; printed in the disclaimer sentence and in the state-matrix row", map[string]int{cockpitScopeSpec: 2}},
	{"spec-example-sandbox", "the specification page's placeholder for the endpoint-less sandbox; printed in the state-matrix row and in the copywriting rule table", map[string]int{cockpitScopeSpec: 2}},
	{"spec-example-archive", "the specification page's placeholder for the offline archive device; printed in the state-matrix row and in the copywriting rule table", map[string]int{cockpitScopeSpec: 2}},
	{"spec-example-network", "the specification page's example of the network the connection line names; the multi-mesh modal used to print it as the LIVE network and was cleaned (2026-11-28)", map[string]int{cockpitScopeSpec: 1}},
	{"spec-example-account", "the specification page's example account id; the multi-mesh modal used to print it as the LIVE account and was cleaned (2026-11-28)", map[string]int{cockpitScopeSpec: 1}},
	{"spec-example-mesh-a", "a network the panel promises for the future; printed by the specification page", map[string]int{cockpitScopeSpec: 1}},
	{"spec-example-mesh-b", "a network the panel promises for the future; printed by the specification page", map[string]int{cockpitScopeSpec: 1}},
}

// cockpitDemoResidues are the demo identities that are still in the
// artifact and that NO region excuse covers.
//
// ★ The table is EMPTY as of 2026-11-28: the last entry (`zone_anchor_hub`,
// the PROTOTYPE's anchor zone id, compared in two dead branches of the 3D
// scene's live code path) was taken OUT of web/src/components/
// IsometricMeshCockpit.tsx and the artifact was rebuilt. The product's own
// zone id is `zone_self_hosted` (cockpit_model.go); the prototype's id no
// longer appears anywhere. TestCockpitPrototypeZoneResidueIsInert pins the
// ABSENCE — if the id ever comes back, that test goes red.
//
// An empty table is the goal state: nothing in the shipped artifact needs
// an excuse. New demo identities must go into cockpitSpecPlaceholderNames
// (with a region and an exact count) or be deleted from the frontend.
var cockpitDemoResidues = []cockpitDemoResidue{}

// The regions of the artifact. Each is delimited by two markers that
// occur exactly once in the shipped bundle, and each carries the sentence
// that makes the names inside it honest.
var cockpitScopeMarkers = map[string]struct {
	start, end string
	// disclaimer is the pair of sentences the region must carry while
	// anything is a placeholder inside it. Both halves must be there:
	// one without the other reads as a plain name.
	disclaimer [2]string
}{
	cockpitScopeSpec: {
		start:      "面向 Windows / macOS 桌面应用及移动端扩展的用户态私有组网客户端规范",
		end:        "12. PROTOTYPE PAGES & FACT BOUNDARIES",
		disclaimer: [2]string{"示意占位", "不是本网络里的真实设备"},
	},
}

// The regions of the artifact.
const (
	// cockpitScopeSpec is the design-specification manual: a
	// specification, not a roster. It says so on the page.
	cockpitScopeSpec = "spec"
)

// cockpitAllDemoIdentities is every demo identity the criterion knows
// about: the prototype's device names, its fake roster data, its
// controls, the demo networks the panel used to invent, and the
// specification page's placeholder names.
//
// ★ The placeholder names are in this list for the completeness
// guard (TestCockpitDemoCriterionMissesOnlyKnownIdentities): every identity
// the artifact carries must be written down somewhere. The prototype's own
// names are in it too — and they hit ZERO, which is the criterion's literal
// "0 hits" holding with no carve-out.
func cockpitAllDemoIdentities() []string {
	out := make([]string, 0, len(cockpitPrototypeDemoNames)+len(cockpitPrototypeDemoData)+
		len(cockpitPrototypeControls)+len(cockpitDemoNetworkNames)+len(cockpitSpecPlaceholderNames))
	out = append(out, cockpitPrototypeDemoNames...)
	out = append(out, cockpitPrototypeDemoData...)
	out = append(out, cockpitPrototypeControls...)
	out = append(out, cockpitDemoNetworkNames...)
	for _, e := range cockpitSpecPlaceholderNames {
		out = append(out, e.token)
	}
	return out
}

// cockpitCheckPlaceholderScope checks one placeholder against one
// file: the token may appear only inside the regions its entry names, and
// no more often there than the entry allows.
func cockpitCheckPlaceholderScope(t *testing.T, f cockpitArtifactFile, e cockpitSpecPlaceholder) {
	t.Helper()

	// Every region the entry names must be there, exactly once.
	bounds := map[string][2]int{}
	for scope := range e.scope {
		start, end, ok := cockpitScopeBounds(f.data, scope)
		if !ok {
			t.Errorf("%s carries the placeholder name %q but the %q region's markers are not both there exactly once; "+
				"the placeholder's scope cannot be checked", f.name, e.token, scope)
			return
		}
		bounds[scope] = [2]int{start, end}
	}

	// And the token must be inside one of them, no more often than the
	// entry allows.
	inside := map[string]int{}
	for _, at := range bytesIndices(f.data, e.token) {
		in := ""
		for scope, b := range bounds {
			if at >= b[0] && at <= b[1] {
				in = scope
			}
		}
		if in == "" {
			t.Errorf("%s carries the placeholder name %q at offset %d, which is OUTSIDE every region it is allowed in "+
				"(%s): a placeholder name outside its region is a fake roster entry",
				f.name, e.token, at, strings.Join(cockpitScopeNames(e.scope), ", "))
			continue
		}
		inside[in]++
	}
	for scope, want := range e.scope {
		if inside[scope] != want {
			t.Errorf("%s prints the placeholder name %q %d time(s) inside the %q region, want %d: "+
				"the placeholder list has grown beyond what it covers",
				f.name, e.token, inside[scope], scope, want)
		}
	}
}

// reCockpitSpecPlaceholder matches one placeholder name of the
// specification page's family: `spec-example-<something>`.
//
// ★ The family is matched by its PREFIX, not by an enumeration, and that is
// the point: a new placeholder name added to the page but not to
// cockpitSpecPlaceholderNames is caught by this matcher. (The enumeration in
// the list is what pins each name's region and count.)
//
// The tail is matched GREEDILY, so a mangled name is reported whole
// ("spec-example-anchorspec-example-anchor") rather than as a prefix of
// itself.
var reCockpitSpecPlaceholder = regexp.MustCompile(`\bspec-example-[a-z0-9]+(?:-[a-z0-9]+)*\b`)

// cockpitSpecPlaceholderTokensIn returns the placeholder names
// the artifact prints, deduplicated and sorted.
func cockpitSpecPlaceholderTokensIn(data []byte) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range reCockpitSpecPlaceholder.FindAll(data, -1) {
		tok := string(m)
		if seen[tok] {
			continue
		}
		seen[tok] = true
		out = append(out, tok)
	}
	sort.Strings(out)
	return out
}

// cockpitScopeNames lists the regions of an exemption's scope, for the
// failure messages.
func cockpitScopeNames(scope map[string]int) []string {
	out := make([]string, 0, len(scope))
	for s := range scope {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// cockpitScopeBounds returns the offsets of a region's two markers. The
// markers must occur exactly once, so a rebuilt artifact cannot silently
// widen or shrink a region.
func cockpitScopeBounds(data []byte, scope string) (int, int, bool) {
	m, ok := cockpitScopeMarkers[scope]
	if !ok {
		return 0, 0, false
	}
	if bytes.Count(data, []byte(m.start)) != 1 || bytes.Count(data, []byte(m.end)) != 1 {
		return 0, 0, false
	}
	start := bytes.Index(data, []byte(m.start))
	end := bytes.Index(data, []byte(m.end))
	if start < 0 || end < 0 || end < start {
		return 0, 0, false
	}
	return start, end, true
}

// cockpitDemoNameIsLive reports whether the token is printed OUTSIDE the
// design-specification region — that is, on a path the operator reaches
// from the panel itself.
func cockpitDemoNameIsLive(data []byte, name string) bool {
	start, end, ok := cockpitScopeBounds(data, cockpitScopeSpec)
	if !ok {
		// Without the region the safest reading is "live".
		return true
	}
	for _, at := range bytesIndices(data, name) {
		if at < start || at > end {
			return true
		}
	}
	return false
}

// cockpitArtifactFile is one file of the built web layer.
type cockpitArtifactFile struct {
	name string
	data []byte
}

// webDistDir returns the built Web layer's directory. ok=false means it has
// not been built — callers skip loudly with webDistSkipHint.
func webDistDir(t *testing.T) (string, bool) {
	t.Helper()
	dir := filepath.Join(repoRoot(t), "web", "dist")
	if _, err := os.Stat(filepath.Join(dir, "index.html")); err != nil {
		return "", false
	}
	return dir, true
}

// webDistSkipHint is the loud skip message for the artifact audits: the
// guards audit a BUILT web layer, and "not built" must not read as
// "checked and fine".
const webDistSkipHint = "web/dist is not built — the bundle guards audit the BUILT web layer, so there is nothing to audit here. " +
	"Build it first: cd web && npm ci && npm run build (CI builds it with Node 22 and refuses this skip)"

// cockpitArtifactFiles reads every file of the BUILT web layer (web/dist) —
// the page shell (index.html) and the assets. ok=false means web/dist has
// not been built and the caller must skip loudly; it must never read as a
// pass.
func cockpitArtifactFiles(t *testing.T) ([]cockpitArtifactFile, bool) {
	t.Helper()
	dist, ok := webDistDir(t)
	if !ok {
		return nil, false
	}
	var out []cockpitArtifactFile
	err := filepath.WalkDir(dist, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dist, p)
		if err != nil {
			return err
		}
		out = append(out, cockpitArtifactFile{name: filepath.ToSlash(rel), data: data})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out, true
}

// bytesIndices returns the offsets of every occurrence of needle.
func bytesIndices(haystack []byte, needle string) []int {
	var out []int
	for i := 0; ; {
		j := bytes.Index(haystack[i:], []byte(needle))
		if j < 0 {
			return out
		}
		out = append(out, i+j)
		i += j + 1
	}
}

// buildProductBinary builds ./cmd/cm — the binary the release ships — and
// returns its bytes. This is the file an external tester runs `strings`
// on, so it is the surface the acceptance criterion names.
func buildProductBinary(t *testing.T) []byte {
	t.Helper()
	root := repoRoot(t)
	out := filepath.Join(t.TempDir(), "cmesh")
	cmd := exec.Command("go", "build", "-o", out, "./cmd/cm")
	cmd.Dir = root
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("building ./cmd/cm failed: %v\n%s", err, stderr.String())
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// repoRoot walks up from the test's directory to the module root.
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("no go.mod above %s: the module root cannot be found", dir)
		}
		dir = parent
	}
}

// ---------------------------------------------------------------------------
// D4 — the cockpit must not draw a roster of its own (M4-4).
// The shapes this file reads out of the shipped bundle. They are the
// MINIFIED forms of the product's own source (web/src/components/
// IsometricMeshCockpit.tsx and web/src/App.tsx), so they are stable for
// as long as the committed artifact is. A rebuild that renames them makes
// this guard red with a message that says what has to be looked at again —
// which is the right outcome: the scene's device count is a claim about
// the product, and a new build has to be looked at again.
var (
	// The cockpit component takes the roster as a prop: `Sf=({zones:e,members:t,…)`.
	reCockpitPropsMembers = regexp.MustCompile(`([A-Za-z_$][\w$]*)=\(\{[^{}]{0,600}?\bmembers:([A-Za-z_$][\w$]*)\s*[,}]`)
	// The one place a 3D device node is created: `userData={entityType:`device`,deviceId:e.device_id,…}`.
	reCockpitDeviceNode = regexp.MustCompile("userData=\\{entityType:`device`,deviceId:([A-Za-z_$][\\w$]*)\\.device_id[,}]")
	// A forEach over an array.
	reCockpitForEach = regexp.MustCompile(`\.forEach\(`)
	// The device count the 3D view publishes in its accessible label.
	//
	// Since the i18n batch the label text lives in the catalog chunk
	// (`map.summary`: `三维名册视图：{count} 台设备，…`) and the scene
	// interpolates the numbers through the translator: `t("map.summary",
	// {count:M.length,…})`. The guard pins BOTH halves — the call's count
	// param (whose identifier must be the members prop) and the catalog
	// template's `{count}` placeholder (proving the number is rendered).
	// The minifier emits the key and the template as BACKTICK literals.
	reCockpitSceneCountCall     = regexp.MustCompile("[(]`map\\.summary`,\\{([^}]*)\\}\\)")
	reCockpitSceneCountParam    = regexp.MustCompile(`count:\s*([A-Za-z_$][\w$]*)\.length`)
	reCockpitSceneCountTemplate = regexp.MustCompile("map\\.summary\":`[^`]*\\{count\\}[^`]*`")
	// The state/fetch chain BELOW the mount (which state holds the
	// payload, how the fetch fills it) is pinned at SOURCE level by
	// cockpitSourcePins — the minified shapes here changed with every
	// bundler rename and the panelRequest refactor.
)

// cockpitSceneFacts is what the shipped bundle says about the scene's
// device count.
type cockpitSceneFacts struct {
	Component   string // the identifier the cockpit component is bound to
	MembersProp string // the identifier the cockpit binds its `members` prop to
	NodeSiteAt  int    // where the 3D device node is created
	LoopAt      int    // where the enclosing forEach starts
	Iterated    string // the identifier the enclosing loop iterates
	BindingExpr string // the expression that identifier was last bound to
	CountArray  string // the identifier the published device count reads .length from
	StateVar    string // the app state the cockpit is handed `members` from
}

// analyzeCockpitScene reads the shipped bundle and reports what the 3D
// scene counts. Every finding it cannot establish comes back as a
// violation — the guard never guesses.
//
// ★ WHAT THIS PROVES, PRECISELY: that in THIS artifact, the array the 3D
// scene iterates is — syntactically — the very same identifier the cockpit
// received as its `members` prop, and that the device count the panel
// publishes is that identifier's `.length`. That is a statement about the
// SHAPE of the code (同形性), not a proof of semantic equivalence: a
// reader who wants to know whether the drawn node count equals the roster
// length still has to look at the rendered scene.
//
// A rebuild that renames the identifiers does NOT break this guard (the
// derivation follows the names), but a rebuild that changes the SHAPE does
// — and then the derivation has to be made again by hand.
// cockpitBindingIsTeamFilter reports whether a scene binding is the ONE
// documented derived form the MVP allows: the team (用户组) filter —
// `<members>.filter(<predicate>)` where the predicate reads the team
// fields. Liveness filters, slices and concatenations are still refused:
// those hide real members or invent fake ones for reasons the roster does
// not state; the team filter draws an honest subset the OPERATOR chose.
func cockpitBindingIsTeamFilter(bundle, binding, membersProp string) bool {
	// The binding must be the team selection itself: a ternary (or plain
	// filter) over the roster where every DERIVED branch is a .filter
	// whose predicate reads the team fields, and the all-groups branch is
	// the roster itself. Anything else — liveness, slicing, concatenation,
	// an array literal — is refused.
	window := binding
	if len(window) > 600 {
		window = window[:600]
	}
	if !strings.Contains(window, "team_id") &&
		!strings.Contains(window, "team_name") &&
		!strings.Contains(window, "__unassigned__") {
		return false
	}
	// Every member-array reference in the binding is either the roster
	// itself or the roster filtered — never sliced, concatenated or
	// replaced by an array literal. Split on the filter calls: the leftover
	// text must not introduce any other array source.
	derived := strings.Split(window, ".filter(")
	for _, part := range derived {
		// Each segment between filter calls may contain the roster
		// identifier only as the base of the next filter (or as the
		// all-groups branch). A `.slice(`, `.concat(` or `[` array source
		// here is a fake-roster shape the guard exists for.
		if strings.Contains(part, ".slice(") ||
			strings.Contains(part, ".concat(") ||
			strings.Contains(part, ".filter(e=>!e.online") ||
			strings.Contains(part, ".filter(e=>e.online") {
			return false
		}
	}
	return true
}

func analyzeCockpitScene(bundle string) (cockpitSceneFacts, []string) {
	var facts cockpitSceneFacts
	var violations []string

	// 1. The component's `members` prop.
	props := reCockpitPropsMembers.FindAllStringSubmatch(bundle, -1)
	switch len(props) {
	case 0:
		violations = append(violations,
			"the bundle has no component that takes a `members` prop: the 3D scene's device count cannot come from the roster")
		return facts, violations
	case 1:
		facts.Component = props[0][1]
		facts.MembersProp = props[0][2]
	default:
		violations = append(violations, fmt.Sprintf(
			"the bundle has %d components that take a `members` prop; the scene's device count source is ambiguous",
			len(props)))
		return facts, violations
	}

	// 2. The place the 3D device nodes are created — there must be exactly
	// one, or some of them are not the roster's.
	nodes := reCockpitDeviceNode.FindAllStringSubmatchIndex(bundle, -1)
	switch len(nodes) {
	case 0:
		violations = append(violations,
			"the bundle creates no 3D device node at all: the scene draws no device, whatever the roster says")
		return facts, violations
	case 1:
	default:
		violations = append(violations, fmt.Sprintf(
			"the bundle creates 3D device nodes in %d places; want 1 (the roster's members)", len(nodes)))
		return facts, violations
	}
	facts.NodeSiteAt = nodes[0][0]

	// 3. The loop the node is created in. It must be the loop whose BODY
	// contains the node — the innermost one. (Taking the last `.forEach(`
	// before the node is not the same thing: a doctored bundle can put a
	// derived call in between, and the wrong loop would then be read.)
	loopDot, _, _, ok := jsEnclosingForEach(bundle, facts.NodeSiteAt)
	if !ok {
		violations = append(violations,
			"the 3D device node is not created inside a loop over an array: the scene's device count is not the array's length")
		return facts, violations
	}
	facts.LoopAt = loopDot

	// 4. WHAT the loop iterates. This is where the fakes get caught:
	//
	//	`t.forEach(…)`      — the roster itself.
	//	`t.filter(…).forEach(…)`   — only the online ones: a different
	//	                        number of devices than the roster has.
	//	`t.slice(…).forEach(…)`    — fewer devices than the roster has.
	//	`t.concat([…]).forEach(…)` — a fabricated machine among the real
	//	                        ones.
	//	`[...t].forEach(…)`        — a copy, not the roster.
	//
	// All of them are "the loop iterates something that is not the roster",
	// so the guard asks for the iterated expression to be a plain
	// identifier and for that identifier to be bound to the roster itself.
	iterated, iterStart, ok := jsIdentifierBefore(bundle, loopDot)
	if !ok {
		violations = append(violations, fmt.Sprintf(
			"the array the 3D scene iterates is not a plain identifier (it ends at offset %d): "+
				"it is a call or a derived value, so the scene draws a number of devices the roster does not have",
			loopDot))
		return facts, violations
	}
	facts.Iterated = iterated
	if prev := jsCharBefore(bundle, iterStart); prev == '.' {
		violations = append(violations, fmt.Sprintf(
			"the 3D scene iterates %q, which is a member expression, not the roster itself: "+
				"the scene would draw a number of devices the roster does not have",
			iterated))
		return facts, violations
	}

	// 5. What that identifier was bound to. A DIRECT reference to the
	// members prop is the only thing that counts: `let M=t`. Anything that
	// transforms the array on the way (`t.filter(…)`, `t.slice(…)`,
	// `t.concat(…)`, `[…t]`) is a different number of devices.
	binding, ok := jsLastBinding(bundle, iterated, loopDot)
	if !ok {
		violations = append(violations, fmt.Sprintf(
			"the array the 3D scene iterates (%q) is never bound to anything before the loop: "+
				"the scene's device count cannot be traced to the roster", iterated))
		return facts, violations
	}
	facts.BindingExpr = binding
	if binding != facts.MembersProp && !cockpitBindingIsTeamFilter(bundle, binding, facts.MembersProp) {
		violations = append(violations, fmt.Sprintf(
			"the 3D scene iterates %q, which is bound to %q and not to the roster (%q): "+
				"the scene would draw a number of devices the roster does not have",
			iterated, binding, facts.MembersProp))
		return facts, violations
	}

	// 6. The count the panel publishes must be the length of the member
	// array — interpolated through the map.summary template, a plain
	// `.length`, not a filtered subset.
	calls := reCockpitSceneCountCall.FindAllStringSubmatch(bundle, -1)
	switch len(calls) {
	case 0:
		violations = append(violations,
			"the 3D view does not publish its device count (no map.summary interpolation): "+
				"nobody can check the scene's device count against the roster")
		return facts, violations
	case 1:
	default:
		violations = append(violations, fmt.Sprintf(
			"the bundle publishes %d device counts for the 3D view; want 1", len(calls)))
		return facts, violations
	}
	params := calls[0][1]
	counts := reCockpitSceneCountParam.FindAllStringSubmatch(params, -1)
	if len(counts) != 1 {
		violations = append(violations, fmt.Sprintf(
			"the map.summary interpolation's count param is not a plain `count:<array>.length` (%q): "+
				"the published number cannot be traced to the roster", params))
		return facts, violations
	}
	facts.CountArray = counts[0][1]
	if facts.CountArray != facts.MembersProp {
		violations = append(violations, fmt.Sprintf(
			"the 3D view publishes the device count of %q, but the scene draws the members of %q: "+
				"the two numbers are not the same number",
			facts.CountArray, facts.MembersProp))
	}
	// The counted array must look like the roster: the same array is
	// filtered by liveness and the result is mapped to device names.
	countWindow := params
	rosterShaped := regexp.MustCompile(regexp.QuoteMeta(facts.CountArray) + `\.filter\([^)]*\)`)
	if !strings.Contains(countWindow, facts.CountArray+".filter(") || !rosterShaped.MatchString(countWindow) {
		violations = append(violations, fmt.Sprintf(
			"the array the 3D view counts (%q) is not shaped like the roster: "+
				"it is neither filtered by liveness nor mapped to device names", facts.CountArray))
	}
	// And the number must actually RENDER: the catalog's map.summary
	// template has to consume the `{count}` placeholder the call passes.
	if !reCockpitSceneCountTemplate.MatchString(bundle) {
		violations = append(violations,
			"the catalog's map.summary template no longer consumes a {count} placeholder: "+
				"the published device count is computed but never rendered")
	}

	// 7. The deeper trace — members prop ← state ← /api/mesh — is pinned
	// at SOURCE level by cockpitSourcePins (App.tsx / IsometricMeshCockpit
	// .tsx are the project's own stable text; the same chain traced through
	// minified chunks broke on every bundler rename). The dist-level facts
	// above tie the SCENE to the members prop; the source pins tie the
	// members prop to the API payload.

	return facts, violations
}

// cockpitSourcePins pins, in the project's own SOURCE text, the chain
// that carries /api/mesh members into the 3D scene:
//
//	(1) App.tsx holds the roster in a state typed as the API payload;
//	(2) App.tsx mounts the cockpit with members={<state>.members};
//	(3) IsometricMeshCockpit.tsx declares members as MeshMember[].
//
// Source-level because the same chain traced through minified chunks
// broke on every bundler rename and hook refactor (ROUND-LOG ㊳ 补记九).
func cockpitSourcePins(appSrc, cockpitSrc string) []string {
	var violations []string
	if !strings.Contains(appSrc, "useState<MeshApiResponse>(") {
		violations = append(violations,
			"App.tsx no longer holds the roster in a state typed MeshApiResponse: "+
				"the /api/mesh payload's members cannot be traced to the scene")
	}
	mount := regexp.MustCompile(`members=\{[A-Za-z_$][\w$]*\.members\}`)
	if !mount.MatchString(appSrc) {
		violations = append(violations,
			"App.tsx no longer mounts the cockpit with members={<state>.members}: "+
				"the scene's devices do not come from the API payload")
	}
	if !strings.Contains(cockpitSrc, "members: MeshMember[]") {
		violations = append(violations,
			"IsometricMeshCockpit.tsx no longer declares its members prop as MeshMember[]: "+
				"the scene's device type drifted from the API payload's")
	}
	return violations
}

// jsEnclosingForEach finds the innermost `.forEach(` whose parentheses
// contain the given offset, and returns the offset of the dot, the offset
// of the opening parenthesis and the offset of the closing one.
//
// The innermost one is the loop whose BODY the offset is in. Taking the
// last `.forEach(` before the offset instead would let a derived call
// (`M.concat([…]).forEach(…)`) hide the real loop.
func jsEnclosingForEach(text string, site int) (dot, open, close int, ok bool) {
	for _, m := range reCockpitForEach.FindAllStringIndex(text, -1) {
		op := m[1] - 1 // the '(' — the match ends right after it
		cl := jsMatchingParen(text, op)
		if cl < 0 {
			continue
		}
		if op < site && site < cl {
			if open == 0 || op > open {
				dot, open, close = m[0], op, cl
				ok = true
			}
		}
	}
	return dot, open, close, ok
}

// jsIdentifierBefore returns the identifier that ends just before the
// given offset, and the offset where it starts. It fails when the
// character before the offset is not part of an identifier — which is how
// a call (`…).forEach(`) is told apart from a plain reference
// (`t.forEach(`).
func jsIdentifierBefore(text string, end int) (string, int, bool) {
	i := end
	for i > 0 && isJSIdentChar(text[i-1]) {
		i--
	}
	if i == end {
		return "", end, false
	}
	return text[i:end], i, true
}

// jsCharBefore returns the last non-space character before the offset.
func jsCharBefore(text string, at int) byte {
	for i := at - 1; i >= 0; i-- {
		c := text[i]
		if c != ' ' && c != '\t' && c != '\n' && c != '\r' {
			return c
		}
	}
	return 0
}

// jsLastBinding returns the expression the given identifier was last bound
// to before the given offset.
//
// The LAST binding is the interesting one: a reassignment between the
// declaration and the loop (`M=t.filter(…)`) is exactly the kind of
// transformation that changes the device count.
func jsLastBinding(text string, name string, before int) (string, bool) {
	start, ok := jsLastBindingAt(text, name, before)
	if !ok {
		return "", false
	}
	expr, _ := jsExpressionUntil(text, start)
	return expr, true
}

// jsLastBindingAt returns the offset where the expression of the last
// binding of the given identifier before the given offset starts.
//
// "Last" is the one that counts: a binding BETWEEN the declaration and the
// loop (`M=t.filter(…)` where `M` was declared earlier) is exactly the
// transformation that changes the device count, so the closest one wins.
//
// The pattern requires the binding to sit at a statement boundary and to
// be a declaration or a plain assignment — never a member assignment
// (`a.M=…`), which would bind something else entirely.
func jsLastBindingAt(text string, name string, before int) (int, bool) {
	decl := regexp.MustCompile(`(?:^|[;,{(])[ \t]*(?:let[ \t]+|const[ \t]+|var[ \t]+)?` +
		regexp.QuoteMeta(name) + `[ \t]*=[ \t]*`)
	last := -1
	for _, m := range decl.FindAllStringIndex(text[:before], -1) {
		last = m[1]
	}
	if last < 0 {
		return 0, false
	}
	return last, true
}

// jsExpressionUntil reads the expression that starts at the given offset,
// up to the first `,` or `;` at depth zero (or the end of the text).
func jsExpressionUntil(text string, start int) (string, int) {
	depth := 0
	i := start
	for i < len(text) {
		switch c := text[i]; c {
		case '"', '\'':
			i = jsSkipString(text, i)
			continue
		case '`':
			i = jsSkipTemplate(text, i)
			continue
		case '(', '[', '{':
			depth++
		case ')', ']':
			depth--
		case '}':
			if depth == 0 {
				return strings.TrimSpace(text[start:i]), i
			}
			depth--
		case ',', ';':
			if depth == 0 {
				return strings.TrimSpace(text[start:i]), i
			}
		}
		i++
	}
	return strings.TrimSpace(text[start:]), i
}

// jsMatchingParen returns the offset of the parenthesis that closes the
// one at the given offset, or -1. Strings and template literals are
// skipped, so a bracket inside them does not count.
func jsMatchingParen(text string, open int) int {
	depth := 0
	i := open
	for i < len(text) {
		switch c := text[i]; c {
		case '"', '\'':
			i = jsSkipString(text, i)
			continue
		case '`':
			i = jsSkipTemplate(text, i)
			continue
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
		i++
	}
	return -1
}

// jsSkipString returns the offset just after the string that starts at
// the given offset.
func jsSkipString(text string, i int) int {
	q := text[i]
	i++
	for i < len(text) {
		switch text[i] {
		case '\\':
			i += 2
			continue
		case q:
			return i + 1
		}
		i++
	}
	return i
}

// jsSkipTemplate returns the offset just after the template literal that
// starts at the given offset. A `${…}` interpolation is skipped with its
// own braces.
func jsSkipTemplate(text string, i int) int {
	i++
	for i < len(text) {
		switch text[i] {
		case '\\':
			i += 2
			continue
		case '`':
			return i + 1
		case '$':
			if i+1 < len(text) && text[i+1] == '{' {
				i = jsSkipBraces(text, i+1)
				continue
			}
			i++
			continue
		default:
			i++
		}
	}
	return i
}

// jsSkipBraces returns the offset just after the `}` that closes the `{`
// at the given offset.
func jsSkipBraces(text string, i int) int {
	depth := 0
	for i < len(text) {
		switch c := text[i]; c {
		case '"', '\'':
			i = jsSkipString(text, i)
			continue
		case '`':
			i = jsSkipTemplate(text, i)
			continue
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
		i++
	}
	return i
}

// isJSIdentChar reports whether the byte is part of a JavaScript
// identifier.
func isJSIdentChar(c byte) bool {
	return c == '$' || c == '_' ||
		(c >= 'a' && c <= 'z') ||
		(c >= 'A' && c <= 'Z') ||
		(c >= '0' && c <= '9')
}

// TestCockpitSceneDrawsOneNodePerRosterMember is the D4 guard: the 3D
// scene's device count must be the roster's member count.
//
// It reads the SHIPPED artifact — the same bytes the binary carries — and
// refuses to pass when any of the links is missing.
//
// ★ WHAT IT PROVES: that in this artifact the array the scene iterates is
// the very identifier the cockpit received as its `members` prop, and that
// the device count the panel publishes is that identifier's `.length`. That
// is a statement about the SHAPE of the code, not a proof that the drawn
// node count equals the roster length — the rendered scene still has to be
// looked at by a human (the panel has no test runner).
func TestCockpitSceneDrawsOneNodePerRosterMember(t *testing.T) {
	files, ok := cockpitArtifactFiles(t)
	if !ok {
		t.Skipf(webDistSkipHint)
	}
	// The code-splitting batch (2026-12) turned the single bundle into
	// several chunks; the 3D scene itself lives in a lazy chunk. The
	// browser downloads ALL of them, so the guard reads the same
	// concatenation the render guards read — picking one file would
	// guard the wrong bytes or miss the scene entirely.
	var parts []string
	for _, f := range files {
		if strings.HasSuffix(f.name, ".js") {
			parts = append(parts, string(f.data))
		}
	}
	if len(parts) == 0 {
		t.Fatal("the embedded cockpit has no JavaScript bundle: the scene's device count cannot be read")
	}
	bundle := []byte(strings.Join(parts, "\n"))

	facts, violations := analyzeCockpitScene(string(bundle))
	for _, v := range violations {
		t.Errorf("the 3D scene's device count is not the roster's: %s", v)
	}
	if len(violations) > 0 {
		return
	}
	if facts.BindingExpr != facts.MembersProp && !cockpitBindingIsTeamFilter(string(bundle), facts.BindingExpr, facts.MembersProp) {
		t.Errorf("the scene iterates %q, which is bound to %q and not to the roster: "+
			"the scene's device count and the roster's member count are two different numbers",
			facts.Iterated, facts.BindingExpr)
	}
	if facts.CountArray != facts.MembersProp {
		t.Errorf("the panel publishes the device count of %q but the scene draws %q: "+
			"the published number and the drawn number are not the same number",
			facts.CountArray, facts.Iterated)
	}
}

// TestCockpitSceneCountGuardRejectsAFakedRoster proves the guard above can
// fail. A guard that cannot go red is decoration, so the ways the product
// could lie are doctored into the shipped bundle here and each one has to
// be caught FOR THE RIGHT REASON:
//
//   - the scene draws only the ONLINE devices (a subset of the roster:
//     the drawn count is not the roster's length);
//   - the scene draws fewer devices than the roster has (a slice);
//   - the scene draws an extra machine that is not in the roster (the
//     defect of round 58: a DEFAULT-ON toggle that appended two invented
//     Hong Kong devices to the live roster);
//   - the panel publishes a device count that is not the roster's length;
//   - the cockpit is handed something other than the payload's members.
//
// The first three are the ESCAPE CASES: the earlier version of this guard
// read "the loop's receiver is the members prop" off a prefix match, and
// `t.filter(…)`, `t.slice(…)` and `t.concat([…])` all passed that match —
// so the guard was green while the scene lied. They are doctored here on
// the exact text of the shipped bundle, so a future edit to the guard
// cannot quietly reopen that hole.
func TestCockpitSceneCountGuardRejectsAFakedRoster(t *testing.T) {
	files, ok := cockpitArtifactFiles(t)
	if !ok {
		t.Skipf(webDistSkipHint)
	}
	// Same aggregation as the positive guard: the fake-roster doctoring
	// below edits the SHIPPED text, and after code splitting the scene
	// may live in any chunk — the guard must doctor the bytes the
	// browser actually downloads.
	var parts []string
	for _, f := range files {
		if strings.HasSuffix(f.name, ".js") {
			parts = append(parts, string(f.data))
		}
	}
	if len(parts) == 0 {
		t.Fatal("the embedded cockpit has no JavaScript bundle")
	}
	bundle := strings.Join(parts, "\n")

	// The unmodified bundle must pass, or the doctoring below proves
	// nothing.
	if _, violations := analyzeCockpitScene(bundle); len(violations) > 0 {
		t.Fatalf("the shipped bundle does not pass the scene-count guard: %v", violations)
	}

	cases := []struct {
		name  string
		wants string
	}{
		{
			name:  "the scene draws only the online devices",
			wants: "not to the roster",
		},
		{
			name:  "the scene draws fewer devices than the roster has",
			wants: "not to the roster",
		},
		{
			name:  "extra machines in the scene",
			wants: "not to the roster",
		},
		{
			name:  "a published count that is not the roster's length",
			wants: "device count",
		},
	}

	// The cases are doctored on the exact text of the shipped bundle.
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			doctored, ok := doctorBundle(bundle, c.name)
			if !ok {
				t.Skipf("the shipped bundle no longer has the text this case doctored: nothing to doctor")
			}
			_, violations := analyzeCockpitScene(doctored)
			if len(violations) == 0 {
				t.Fatalf("the guard accepted a bundle with %q; a faked roster must be caught", c.name)
			}
			joined := strings.Join(violations, "; ")
			if !strings.Contains(joined, c.wants) {
				t.Errorf("the guard caught the doctored bundle, but not for the expected reason: %s", joined)
			}
		})
	}
}

// doctorBundle rewrites one piece of the shipped bundle so that the
// doctored copy breaks one of the links.
//
// Every case is a REPLACEMENT of the binding that feeds the scene's device
// loop — the place where a filtered, a sliced or an extended roster would
// have to be introduced.
func doctorBundle(bundle, which string) (string, bool) {
	facts, violations := analyzeCockpitScene(bundle)
	if len(violations) > 0 {
		return "", false
	}
	switch which {
	case "the scene draws only the online devices":
		return doctorSceneBinding(bundle, facts, facts.MembersProp+".filter(e=>e.online)")
	case "the scene draws fewer devices than the roster has":
		return doctorSceneBinding(bundle, facts, facts.MembersProp+".slice(0,1)")
	case "extra machines in the scene":
		return doctorSceneBinding(bundle, facts, facts.MembersProp+".concat([{device_id:`fabricated`}])")
	case "a published count that is not the roster's length":
		old := "count:" + facts.CountArray + ".length"
		if !strings.Contains(bundle, old) {
			return "", false
		}
		return strings.Replace(bundle, old, "count:z9.length", 1), true
	}
	return "", false
}

// doctorSceneBinding replaces the expression the scene's iterated
// identifier is bound to, keeping the identifier and the loop as they are.
func doctorSceneBinding(bundle string, facts cockpitSceneFacts, expr string) (string, bool) {
	start, ok := jsLastBindingAt(bundle, facts.Iterated, facts.LoopAt)
	if !ok {
		return "", false
	}
	_, end := jsExpressionUntil(bundle, start)
	return bundle[:start] + expr + bundle[end:], true
}

// TestTheCockpitMountPassesTheRosterPayload pins, at SOURCE level, the
// chain that carries /api/mesh members into the 3D scene (M5-27 补记九:
// the same chain traced through minified chunks broke on every bundler
// rename — source text is the project's own and does not fight the
// minifier). The mutation doctors a COPY of the source: the mount stops
// passing the state's members field, and the pin must catch exactly that.
func TestTheCockpitMountPassesTheRosterPayload(t *testing.T) {
	root := repoRoot(t)
	appSrc, err := os.ReadFile(filepath.Join(root, "web", "src", "App.tsx"))
	if err != nil {
		t.Fatalf("App.tsx unreadable: %v", err)
	}
	cockpitSrc, err := os.ReadFile(filepath.Join(root, "web", "src", "components", "IsometricMeshCockpit.tsx"))
	if err != nil {
		t.Fatalf("IsometricMeshCockpit.tsx unreadable: %v", err)
	}

	if violations := cockpitSourcePins(string(appSrc), string(cockpitSrc)); len(violations) > 0 {
		t.Fatalf("the shipped source fails the cockpit chain pins: %v", violations)
	}

	// The mutation: the mount passes a DIFFERENT field of the state (the
	// shape of a cockpit handed the wrong payload). The doctor edits a
	// copy — the project's own source is never written.
	doctored := regexp.MustCompile(`(members=\{)([A-Za-z_$][\w$]*)(\.members\})`).
		ReplaceAllString(string(appSrc), "$1$2.other_members$3")
	if doctored == string(appSrc) {
		t.Skipf("App.tsx no longer has the members={<state>.members} mount shape: re-pin the source chain")
	}
	violations := cockpitSourcePins(doctored, string(cockpitSrc))
	if len(violations) == 0 {
		t.Fatal("the pin accepted a mount that passes a non-members field: the chain guard is decoration")
	}
	joined := strings.Join(violations, "; ")
	if !strings.Contains(joined, "members={<state>.members}") {
		t.Errorf("the pin caught the doctored mount, but not for the expected reason: %s", joined)
	}
}

// TestCockpitSceneDeviceCountMatchesTheRosterMembers is the runtime half
// of D4: the payload the anchor serves carries one row per roster member,
// so the scene — which draws one node per payload member — draws the
// network's real device count.
func TestCockpitSceneDeviceCountMatchesTheRosterMembers(t *testing.T) {
	acc, err := identity.GenerateAccount()
	if err != nil {
		t.Fatal(err)
	}
	members := identity.NewMemberList(acc.ID())
	want := map[string]bool{}
	for i := 0; i < 3; i++ {
		dev, err := identity.Generate()
		if err != nil {
			t.Fatal(err)
		}
		cert, err := acc.IssueCert(dev, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if err := members.Add(*cert); err != nil {
			t.Fatal(err)
		}
		want[string(dev.ID())] = true
	}

	srv := New(Config{PanelToken: "tok"})
	srv.EnableDiscovery(members)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	defer srv.StopDiscovery()

	req, err := http.NewRequest(http.MethodGet, ts.URL+"/api/mesh", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Panel-Token", "tok")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var payload MeshResponse
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}

	// The number the 3D scene draws is the length of `members`.
	if len(payload.Members) != len(want) {
		t.Fatalf("the payload carries %d members, want %d: the scene would draw %d devices for a network of %d",
			len(payload.Members), len(want), len(payload.Members), len(want))
	}
	if payload.Summary.Members != len(want) {
		t.Fatalf("summary.members = %d, want %d: the panel's headline number and the scene's device count must agree",
			payload.Summary.Members, len(want))
	}
	// And they must be the roster's devices — not a subset, not extras.
	for _, m := range payload.Members {
		if !want[m.DeviceID] {
			t.Errorf("the payload carries %s, which is not in the roster: the scene would draw a machine that does not exist",
				m.DeviceID)
		}
	}
	// Every member sits in the product's own zone, so the scene puts them
	// all in one place — the honest picture of a self-hosted network.
	for _, m := range payload.Members {
		if m.ZoneID != cockpitZoneID {
			t.Errorf("member %s is in zone %q, want %q: the scene would spread the network over places it never collected",
				m.DeviceID, m.ZoneID, cockpitZoneID)
		}
	}
}
