// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package relay

// The visualization panel's data surface.
//
// The panel is the product's face: "how many of my devices are online right
// now". Two rules shape this file:
//
//   - The page itself carries NO data. GET /panel serves a static shell
//     (read from the Web layer on disk — the binary embeds nothing, PM-1);
//     the numbers come from GET /api/mesh, which is protected by a token.
//     An unauthenticated fetch of the shell reveals nothing about the
//     network.
//   - The roster is never exposed to a non-member. R-2.4 says the discovery
//     layer must not let outsiders enumerate the network, and the panel is
//     the easiest way to break that rule by accident.

import (
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/muzimu217/container-mesh/internal/discovery"
	"github.com/muzimu217/container-mesh/internal/identity"
)

// PanelMember is one device's row in the panel payload.
//
// The field set is a superset of two consumers:
//   - the lightweight panel page (device_id, online, endpoints, last_seen,
//     is_anchor) and the API contract documented in the product brief;
//   - the accepted cockpit prototype, whose view model adds a display name,
//     a role label, whether the row is the local device, the transport it
//     is reachable over, and a pre-rendered relative time.
//
// The prototype's names are emitted verbatim, so its rendering code works
// against the live payload unchanged — that was the point of aligning them
// here rather than translating in the browser.
type PanelMember struct {
	DeviceID  identity.DeviceID `json:"device_id"`
	Online    bool              `json:"online"`
	Endpoints []string          `json:"endpoints"`
	// LastSeen is always present: a consumer must not have to guess
	// whether an absent key means "never" or "not implemented". It is
	// empty for a device that has never announced.
	LastSeen string `json:"last_seen"`
	IsAnchor bool   `json:"is_anchor"`

	// Name is the label shown for the device: its self-reported display
	// name when the signed announce carried one, the device ID otherwise.
	Name string `json:"name"`
	// Env is the member's OPTIONAL self-reported runtime environment,
	// passed through from its signed announce. Nil (no key) for a member
	// that never reported — the panel hides its environment block
	// instead of rendering empty rows.
	Env *discovery.MemberEnv `json:"env,omitempty"`
	// RttMicros is the member's measured anchor round-trip from its
	// signed announce; 0 (no key) until its first heartbeat completes.
	RttMicros int64 `json:"rtt_micros,omitempty"`
	// RoleLabel describes what the device is in this network.
	RoleLabel string `json:"role_label"`
	// IsLocal marks the device running this view (the anchor itself).
	IsLocal bool `json:"is_local"`
	// Transport is how the device is reachable: "direct" when it announced
	// endpoints, "relay" when it has none and must be reached through
	// another member.
	Transport string `json:"transport"`
	// EnvNote is one short human sentence about the device. The cockpit
	// shows it next to the selected node; it must describe what we actually
	// know, never a plausible-sounding guess.
	EnvNote string `json:"env_note"`
	// LastSeenRel is the relative form of LastSeen, pre-rendered so every
	// consumer phrases it the same way.
	LastSeenRel string `json:"last_seen_rel"`

	// GeoRegion/GeoCity/GeoLat/GeoLng are the device's self-reported
	// location as announced in its signed heartbeats. All zero/empty means
	// the device did not report a location and consumers show 未登记.
	GeoRegion string  `json:"geo_region,omitempty"`
	GeoCity   string  `json:"geo_city,omitempty"`
	GeoLat    float64 `json:"geo_lat,omitempty"`
	GeoLng    float64 `json:"geo_lng,omitempty"`

	// TeamID/TeamName are the device's VERIFIED team membership (用户组),
	// backed by the account's signed team assignment. Empty means 未归属
	// (unassigned) — old devices, unassigned devices, and claims without a
	// valid assignment all show as unassigned; there is no default group.
	TeamID   string `json:"team_id,omitempty"`
	TeamName string `json:"team_name,omitempty"`
}

// PanelSummary carries the two numbers the product leads with.
type PanelSummary struct {
	Members int `json:"members"`
	Online  int `json:"online"`
}

// PanelTeam is one team's summary row in the payload. The numbers are
// computed on the SERVER from the same roster the members[] rows come
// from — the panel never counts anything itself. 口径: Registered =
// Online + Offline.
type PanelTeam struct {
	TeamID     string `json:"team_id"`
	TeamName   string `json:"team_name"`
	Registered int    `json:"registered"`
	Online     int    `json:"online"`
	Offline    int    `json:"offline"`
	// GeoSummary is a short human phrase about where the team's members
	// are, built from their reported locations (未登记 when none).
	GeoSummary string `json:"geo_summary"`
	// Unassigned marks the synthetic 未归属 row (empty TeamID): the
	// client needs no special case to know which filter value it maps to.
	Unassigned bool `json:"unassigned,omitempty"`
}

// PanelData is the whole payload of GET /api/mesh.
type PanelData struct {
	AccountID   identity.DeviceID `json:"account_id"`
	Version     uint64            `json:"version"`
	GeneratedAt string            `json:"generated_at"`
	Summary     PanelSummary      `json:"summary"`
	Members     []PanelMember     `json:"members"`

	// RosterVersion is the same counter as Version under the name the
	// accepted cockpit prototype uses.
	RosterVersion uint64 `json:"roster_version"`
	// NetworkName labels the network in the cockpit. It is the
	// operator-set --network-name when one was given, the account ID
	// otherwise — the mesh has no naming service, and an operator who
	// never names the network keeps the exact panel it always had.
	NetworkName string `json:"network_name"`
}

// The panel read API's per-IP budgets.
//
// The heaviest legitimate cadence is one panel page polling every 5s, one
// request per tick: 12 reads/min per client (panel-lite.html's POLL_MS and
// the cockpit's LIVE_POLL_MS are both 5000; the probe is an operator click
// and single-flight server-side). apiReadsPerMin is 20x that — a real
// panel never sees a 429, while a scripted flood drains the burst in
// seconds. Failed token attempts get their own strict bucket: ten a minute
// is far beyond a human retyping a credential and hopeless against a
// random token, so guessing online buys nothing.
const (
	apiReadsPerMin        = 240
	apiReadsInflight      = 8
	apiFailedTokensPerMin = 10
)

// The budget names are what the 429 body and log line distinguish: the two
// buckets need different client reactions (back off and retry vs. fix the
// token).
const (
	panelReadBudget        = "panel reads"
	panelFailedTokenBudget = "failed token attempts"
)

// apiTooMany answers a refused panel API request: 429 with Retry-After and
// a body naming the budget that refused it.
func (s *Server) apiTooMany(w http.ResponseWriter, ip, why string, retry time.Duration, budget string) {
	if retry < time.Second {
		retry = time.Second
	}
	secs := int(retry / time.Second)
	if retry%time.Second != 0 {
		secs++
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	// The body names the budget in the /ws convention ("too many requests"
	// for a dry bucket, "too many connections" for the in-flight cap); the
	// failed-token bucket gets its own name so a misconfigured panel is not
	// told to back off when the token is what is wrong. The log line has
	// the ip and the reason — never the token itself.
	body := "too many requests"
	if budget == panelFailedTokenBudget {
		body = "too many failed token attempts"
	}
	if why == whyConcurrency {
		body = "too many connections"
	}
	s.log.Warn("panel api rate limited", "ip", ip, "budget", budget, "why", why)
	http.Error(w, body, http.StatusTooManyRequests)
}

// SetPanelToken enables the panel's data surface at runtime.
//
// The relay mounts /panel and /api/mesh when discovery is enabled, but the
// data endpoint stays closed until a token is set: a node that was not
// asked for a panel must not leak its roster to whoever finds the port.
func (s *Server) SetPanelToken(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.panelToken = token
}

// SetDiscoveryTeams installs the account owner's verified team state on
// the discovery node. See discovery.Node.SetTeamMembership: every
// assignment's signature is verified before anything swaps in, and a bad
// record refuses the WHOLE update (all-or-nothing) so a tampered file
// cannot leave half a registry behind.
func (s *Server) SetDiscoveryTeams(teams []*identity.Team, assignments []*identity.TeamAssignment) error {
	s.mu.Lock()
	disco := s.disco
	s.mu.Unlock()
	if disco == nil {
		return fmt.Errorf("discovery is not enabled on this node")
	}
	return disco.SetTeamMembership(teams, assignments)
}

// SetAnchorDeviceID marks the discovery node's own row in the panel.
func (s *Server) SetAnchorDeviceID(id identity.DeviceID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.anchorDeviceID = id
}

// SetNetworkName gives the panel's top-bar label its operator-facing
// text. Empty keeps the account-ID label, which is what the panel showed
// before the flag existed.
func (s *Server) SetNetworkName(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.networkName = name
}

// relativeTime renders a timestamp the way the cockpit shows it.
func relativeTime(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < 10*time.Second:
		return "刚刚"
	case d < time.Minute:
		return fmt.Sprintf("%d 秒前", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d 分钟前", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d 小时前", int(d.Hours()))
	default:
		return fmt.Sprintf("%d 天前", int(d.Hours()/24))
	}
}

// handlePanelLite serves the lightweight single-file page.
//
// The page lives in the Web layer on disk (panel-lite.html, next to
// index.html — the vite build copies it from web/public). Without a Web
// layer the answer is the same honest 404 JSON as /panel: there is no
// embedded fallback in the binary (PM-1), and pretending there was a page
// would be worse than saying there is none.
func (s *Server) handlePanelLite(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	fsRoot, ok := s.openWebRoot(w)
	if !ok {
		return
	}
	defer fsRoot.Close()
	data, _, ok := s.readWebUIFile(w, r, fsRoot, "panel-lite.html", false)
	if !ok {
		return
	}
	s.serveEmbedded(w, r, data)
}

// serveEmbedded writes an embedded page with the headers every panel
// needs: no-store (the page embeds a token gate, not a snapshot), a strict
// CSP (no external anything), and a content type.
func (s *Server) serveEmbedded(w http.ResponseWriter, r *http.Request, body []byte) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// The shell is embedded in the binary; it must never be cached stale
	// next to a newer one, but it also never contains data.
	w.Header().Set("Cache-Control", "no-store")
	// The lite shell has two generations on disk in the field: the older
	// one is a single file with an inline script, the current build emits
	// same-origin module scripts under /panel/assets. Both must load from
	// the SAME binary during a rolling upgrade, so the policy allows the
	// page's own origin and inline scripts — still nothing external, and
	// connect-src stays 'self': the token gate's fetches are the only
	// network the shell needs.
	w.Header().Set("Content-Security-Policy",
		"default-src 'none'; style-src 'unsafe-inline'; script-src 'self' 'unsafe-inline'; connect-src 'self'; img-src 'self' data:")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(body)
}

// handleAPIMesh serves the live roster.
//
// Authentication: the panel token, in the X-Panel-Token header only —
// a query parameter would leak the token into access logs and Referers
// (see panelAuthorized below). The comparison is constant time so a
// wrong token cannot be probed byte by byte.
//
// Rate limiting: per-IP budgets (apiReadsPerMin and apiFailedTokensPerMin,
// defined with the budget constants above). A failed token attempt spends
// the strict guess bucket before the 401 goes out; an authenticated read
// spends the generous read bucket, and building the whole roster payload is
// bounded per address like every other read on this server.
func (s *Server) handleAPIMesh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	ip := s.apiReads.clientIP(r)
	if !s.panelAuthorized(r) {
		// A failed attempt is charged before the 401: the first few wrong
		// tokens still get the honest refusal, a flood of them gets 429.
		if ok, retry := s.apiFails.chargeRate(ip); !ok {
			s.apiTooMany(w, ip, whyRate, retry, panelFailedTokenBudget)
			return
		}
		// 401 with a hint: the operator needs to know a token is missing,
		// not that the endpoint is forbidden.
		//
		// ★ THE CHALLENGE NAMES THE SCHEME THE ENDPOINT ACTUALLY ACCEPTS.
		// It used to advertise `Bearer` — a scheme this endpoint does not
		// read (it takes the custom X-Panel-Token header) — so a client
		// that followed the hint got a second 401. An external tester
		// walked exactly that path (Round 154). RFC 9110 allows any
		// auth-scheme token in the challenge; this one names the header
		// the endpoint wants, and the body says the same thing.
		w.Header().Set("WWW-Authenticate", `X-Panel-Token realm="cmesh panel"`)
		http.Error(w, "panel token required: send the X-Panel-Token header", http.StatusUnauthorized)
		return
	}
	if ok, why, retry := s.apiReads.acquireRetry(ip); !ok {
		s.apiTooMany(w, ip, why, retry, panelReadBudget)
		return
	}
	defer s.apiReads.release(ip)
	s.mu.Lock()
	members := s.discoMembers
	disco := s.disco
	anchorID := s.anchorDeviceID
	networkName := s.networkName
	s.mu.Unlock()
	if members == nil || disco == nil {
		http.Error(w, "discovery is not enabled on this node", http.StatusNotFound)
		return
	}

	nameLabel := networkName
	if nameLabel == "" {
		nameLabel = string(members.AccountID)
	}
	data := PanelData{
		AccountID:     members.AccountID,
		Version:       members.CurrentVersion(),
		RosterVersion: members.CurrentVersion(),
		NetworkName:   nameLabel,
		GeneratedAt:   time.Now().UTC().Format(time.RFC3339),
	}
	online := map[identity.DeviceID]bool{}
	endpoints := map[identity.DeviceID][]string{}
	geo := map[identity.DeviceID]discovery.GeoInfo{}
	for _, m := range disco.Snapshot() {
		online[m.DeviceID] = true
		endpoints[m.DeviceID] = m.Endpoints
	}
	// The location claims live in the node's announcement state, keyed by
	// device; they are read once per payload build.
	if disco != nil {
		for _, id := range disco.GeoIDs() {
			if g, ok := disco.Geo(id); ok {
				geo[id] = g
			}
		}
	}
	// Team state is verified assignment state like the names: read once
	// per payload build.
	teamsByID := map[string]*discovery.TeamMembership{}
	for _, t := range disco.TeamRegistry() {
		teamsByID[t.TeamID] = &discovery.TeamMembership{TeamID: t.TeamID, TeamName: t.Name}
	}
	teamOf := map[identity.DeviceID]discovery.TeamMembership{}
	// ids is read below from members.IDs(); gather team state after that
	// declaration to keep one pass over the roster.
	ids := members.IDs()
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		if tm, ok := disco.TeamOf(id); ok {
			teamOf[id] = tm
		}
	}
	for _, id := range ids {
		mm, ok := members.Get(id)
		if !ok {
			continue // the list changed under us; the next poll is correct
		}
		// An EXPIRED certificate is not a member any more, and the
		// member view already agrees: the snapshot leaves expired
		// certificates out (internal/discovery/snapshot.go). The panel
		// used to count them, so it reported a network bigger than the
		// one the members actually see — measured on the real machine:
		// the panel said 51 members while the members' own view said
		// 23, because 28 of the roster's certificates had lapsed.
		//
		// The two numbers must not disagree: the operator asks the panel
		// how big the network is, and that is the number they get.
		if mm.Cert.Expired(time.Now()) {
			continue
		}
		row := PanelMember{
			DeviceID:  id,
			Online:    online[id],
			Endpoints: endpoints[id],
			IsAnchor:  id == anchorID,
		}
		if g, ok := geo[id]; ok {
			row.GeoRegion, row.GeoCity, row.GeoLat, row.GeoLng = g.Region, g.City, g.Lat, g.Lng
		}
		if tm, ok := teamOf[id]; ok {
			row.TeamID, row.TeamName = tm.TeamID, tm.TeamName
			if tn, ok := teamsByID[tm.TeamID]; ok && tn != nil && tn.TeamName != "" {
				row.TeamName = tn.TeamName
			}
		}
		if row.Endpoints == nil {
			row.Endpoints = []string{}
		}
		// The label is the member's self-reported display name when its
		// signed announce carried one; the device ID remains the fallback.
		// The mesh has no naming service, and a made-up name would be a
		// fiction — but a name the member itself announced is its own.
		row.Name = id.String()
		if dn := disco.DisplayName(id); dn != "" {
			row.Name = dn
		}
		// The environment report rides the row when the member announced
		// one; the panel decides how to render its absence (hide, not
		// fill with "not collected").
		row.Env = disco.Env(id)
		// The probe datum rides with it: the member's own measured
		// anchor round-trip.
		row.RttMicros = disco.Rtt(id)
		switch {
		case row.IsAnchor:
			row.RoleLabel = "中转节点 / 发现节点"
		case row.Online:
			row.RoleLabel = "网络成员"
		default:
			row.RoleLabel = "网络成员（当前离线，仍在名册）"
		}
		// The anchor is the device running this view.
		row.IsLocal = row.IsAnchor
		// A device that announced endpoints is reachable directly; one that
		// announced none has to be reached through another member.
		if len(row.Endpoints) > 0 {
			row.Transport = "direct"
		} else {
			row.Transport = "relay"
		}
		// LastSeenAt survives the detach, so an offline member still says
		// when it was last around.
		if t, ok := disco.LastSeenAt(id); ok && !t.IsZero() {
			row.LastSeen = t.UTC().Format(time.RFC3339)
			row.LastSeenRel = relativeTime(t)
		} else {
			row.LastSeenRel = "未知"
		}
		// One honest sentence about the device — the cockpit shows it
		// next to the selected node.
		switch {
		case row.IsAnchor:
			row.EnvNote = "中转节点 · 本机发现节点"
		case !row.Online:
			row.EnvNote = "当前离线 · 仍保留名册席位（最后在线 " + row.LastSeenRel + "）"
		case row.Transport == "relay":
			row.EnvNote = "无直连端点 · 经其他成员中转可达"
		default:
			row.EnvNote = fmt.Sprintf("直连可达 · 已公告 %d 个端点", len(row.Endpoints))
		}
		data.Members = append(data.Members, row)
		if row.Online {
			data.Summary.Online++
		}
	}
	data.Summary.Members = len(data.Members)

	// The team summaries come from the SAME rows the members[] array
	// carries — one count per team, computed where the roster is built so
	// the panel cannot disagree with the payload it reads. 口径 fixed:
	// registered = online + offline.
	teamStats := map[string]*PanelTeam{}
	getStat := func(teamID, teamName string, unassigned bool) *PanelTeam {
		if st, ok := teamStats[teamID]; ok {
			return st
		}
		st := &PanelTeam{TeamID: teamID, TeamName: teamName, Unassigned: unassigned}
		teamStats[teamID] = st
		return st
	}
	for _, t := range disco.TeamRegistry() {
		getStat(t.TeamID, t.Name, false)
	}
	unassignedGeo := map[string]int{}
	for _, row := range data.Members {
		geoLabel := row.GeoCity
		if geoLabel == "" {
			geoLabel = row.GeoRegion
		}
		if geoLabel == "" {
			geoLabel = notRegistered
		}
		if row.TeamID == "" {
			unassignedGeo[geoLabel]++
			continue
		}
		st := getStat(row.TeamID, row.TeamName, false)
		st.Registered++
		if row.Online {
			st.Online++
		} else {
			st.Offline++
		}
		st.GeoSummary = appendGeoSummary(st.GeoSummary, geoLabel, notRegistered)
	}
	var outTeams []PanelTeam
	if len(teamStats) > 0 {
		for _, st := range teamStats {
			if st.Registered > 0 || st.TeamID != "" {
				outTeams = append(outTeams, *st)
			}
		}
		sort.Slice(outTeams, func(i, j int) bool {
			if outTeams[i].TeamID == "" {
				return false
			}
			if outTeams[j].TeamID == "" {
				return true
			}
			return outTeams[i].TeamID < outTeams[j].TeamID
		})
	}
	// The synthetic 未归属 row appears only when someone is actually
	// unassigned — and its Offline count is derived, not guessed: a device
	// unassigned now may have been online a second ago (口径 still holds).
	// Every member row without a team counts here.
	if len(unassignedGeo) > 0 || countUnassigned(data.Members) > 0 {
		u := PanelTeam{TeamID: "", TeamName: "未归属", Unassigned: true, GeoSummary: geoSummaryFromCounts(unassignedGeo)}
		for _, row := range data.Members {
			if row.TeamID == "" {
				u.Registered++
				if row.Online {
					u.Online++
				} else {
					u.Offline++
				}
			}
		}
		outTeams = append(outTeams, u)
	}
	responseTeams := outTeams

	// ONE response shape for both views. The cockpit reads zones,
	// archetypes and per-device diagnostics; the light page reads the flat
	// fields. Merging them into one document means the two interfaces can
	// never disagree about the same roster — and the cockpit's member model
	// is a superset of what the light page needs, so one members[] array
	// serves both.
	response := MeshResponse{
		AccountID:       data.AccountID,
		Version:         data.Version,
		GeneratedAt:     data.GeneratedAt,
		Summary:         data.Summary,
		NetworkName:     nameLabel,
		RosterVersion:   data.Version,
		DiscoveryStatus: "connected",
		IsCached:        false,
		LastSyncAt:      data.GeneratedAt,
		Teams:           responseTeams,
	}
	cockpit := buildCockpitPayload(data.Members, members.AccountID, data.Version, time.Now().UTC(), true, 0, nameLabel)
	response.Zones = cockpit.Zones
	response.Members = cockpit.Members

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(response)
}

// MeshResponse is the roster document both interfaces read.
//
// It is deliberately one shape: the light page and the cockpit must never
// see different numbers for the same network.
type MeshResponse struct {
	// Flat fields (the light page).
	AccountID   identity.DeviceID `json:"account_id"`
	Version     uint64            `json:"version"`
	GeneratedAt string            `json:"generated_at"`
	Summary     PanelSummary      `json:"summary"`

	// Cockpit fields.
	NetworkName     string          `json:"network_name"`
	RosterVersion   uint64          `json:"roster_version"`
	DiscoveryStatus string          `json:"discovery_status"`
	IsCached        bool            `json:"is_cached"`
	LastSyncAt      string          `json:"last_sync_at"`
	RetryInSeconds  *int            `json:"retry_in_seconds"`
	Zones           []CockpitZone   `json:"zones"`
	Members         []CockpitMember `json:"members"`

	// Teams is the group summary (one row per registered team plus the
	// synthetic 未归属 row when any member is unassigned). The panel's
	// group filter and summary cards read THIS, not their own counting.
	Teams []PanelTeam `json:"teams,omitempty"`
}

// panelAuthorized reports whether the request may read the panel's data
// surface, by either of two credentials:
//
//   - the panel token in the X-Panel-Token header, compared in constant
//     time — the original path, byte for byte unchanged, and the one
//     scripts and monitors use; or
//   - a valid browser-login session cookie, looked up by id with a plain
//     map hit and an expiry comparison. No constant-time care applies
//     here: the session id is 192 bits of CSPRNG output, not a password
//     the client chose — it cannot be guessed, so there is nothing for a
//     timing side channel to leak.
//
// The token is accepted in the HEADER only. A query parameter would put it
// into the node's access log and into any Referer the browser sends — and
// the panel's own page keeps it in localStorage and sends the header, so
// nothing legitimate needs the query form (oh-no-agent round 56 flagged the
// mismatch with the documented "the token never travels in a URL").
//
// Without a configured login password the cookie channel is never
// consulted: the gate behaves exactly as it did before the login existed.
func (s *Server) panelAuthorized(r *http.Request) bool {
	s.mu.Lock()
	want := s.panelToken
	pw := s.panelPassword
	s.mu.Unlock()
	if want == "" {
		// No token configured: the panel data surface stays closed. A
		// node that was not explicitly given a token must not leak the
		// roster to anyone who finds the port.
		return false
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Panel-Token")), []byte(want)) == 1 {
		return true
	}
	if pw == "" {
		// No login gate configured: the header was the only credential and
		// it did not match.
		return false
	}
	c, err := r.Cookie(panelSessionCookie)
	if err != nil || c.Value == "" {
		return false
	}
	s.mu.Lock()
	exp, ok := s.panelSessions[c.Value]
	s.mu.Unlock()
	if !ok {
		return false
	}
	return time.Now().Before(exp)
}

// countUnassigned counts member rows without a verified team.
func countUnassigned(rows []PanelMember) int {
	n := 0
	for _, r := range rows {
		if r.TeamID == "" {
			n++
		}
	}
	return n
}

// appendGeoSummary adds one location label to a "广东 · Shenzhen" style
// summary, bounded to three labels (a summary is a phrase, not a census).
func appendGeoSummary(summary, label, notRegisteredLabel string) string {
	if label == notRegisteredLabel {
		return summary
	}
	if summary == "" {
		return label
	}
	if strings.Contains(summary, label) {
		return summary
	}
	if len(strings.Split(summary, " · ")) >= 3 {
		return summary
	}
	return summary + " · " + label
}

// geoSummaryFromCounts renders the unassigned row's geo summary the same
// way, from the counted labels.
func geoSummaryFromCounts(counts map[string]int) string {
	labels := make([]string, 0, len(counts))
	for label := range counts {
		if label != notRegistered {
			labels = append(labels, label)
		}
	}
	sort.Strings(labels)
	if len(labels) > 3 {
		labels = labels[:3]
	}
	return strings.Join(labels, " · ")
}
