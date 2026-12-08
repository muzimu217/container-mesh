// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package relay

// The panel's geo surface: a member that announced a location shows it in
// /api/mesh and in the cockpit view model; a member that did not keeps the
// honest 未登记, and neither case leaks or invents geography.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/discovery"
)

// TestPanelPayloadCarriesAnnouncedGeo pins that a member's signed geo
// announce reaches the panel payload verbatim.
func TestPanelPayloadCarriesAnnouncedGeo(t *testing.T) {
	ts, _, devs, members := panelStack(t, "tok")
	// The stack's server is not returned, so announce through the relay's
	// own register endpoint like a real member would.
	now := time.Now().UTC()
	a := discovery.MemberAnnounce{
		DeviceID:  devs[1].ID(),
		GeoRegion: "广东",
		GeoCity:   "Shenzhen",
		GeoLat:    22.5431,
		GeoLng:    114.0579,
		Timestamp: now,
	}
	// Sign against the member key the panel stack verifies with.
	_ = members
	sig := a.Sign(devs[1])
	if err := a.Validate(devs[1].PublicKey(), sig, now); err != nil {
		t.Fatalf("self-check: %v", err)
	}
	body := mustJSON(t, discovery.RegisterRequest{Announce: a, Sig: sig})
	resp, err := http.Post(ts.URL+"/mesh/register", "application/json", body)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("register returned %d, want 200", resp.StatusCode)
	}

	data := fetchPanelData(t, ts, "tok")
	var row *CockpitMember
	for i := range data.Members {
		if data.Members[i].DeviceID == devs[1].ID().String() {
			row = &data.Members[i]
		}
	}
	if row == nil {
		t.Fatal("the geo-announcing member is not in the payload")
	}
	if row.GeoCity != "Shenzhen" || row.GeoLat != 22.5431 || row.GeoLng != 114.0579 {
		t.Fatalf("payload row geo = %q %v,%v, want Shenzhen 22.5431,114.0579",
			row.GeoCity, row.GeoLat, row.GeoLng)
	}
	if row.GeoCoordLabel == "" || row.GeoCoordLabel == "地理未登记 · 节点未上报位置" {
		t.Fatalf("payload row reports 未登记 for a located member: %q", row.GeoCoordLabel)
	}
}

// TestPanelWithoutGeoStillShowsNotRegistered pins backward compatibility: a
// member that announced no location keeps geo_city = 未登记 and the cockpit
// keeps the honest empty state.
func TestPanelWithoutGeoStillShowsNotRegistered(t *testing.T) {
	ts, _, devs, _ := panelStack(t, "tok")
	// No announce at all: the member has no geo state.
	data := fetchPanelData(t, ts, "tok")
	var row *CockpitMember
	for i := range data.Members {
		if data.Members[i].DeviceID == devs[1].ID().String() {
			row = &data.Members[i]
		}
	}
	if row == nil {
		t.Fatal("the member is not in the payload")
	}
	if row.GeoCity != notRegistered {
		t.Fatalf("cockpit geo_city = %q, want %q for an unlocated member", row.GeoCity, notRegistered)
	}
	if row.GeoLat != 0 || row.GeoLng != 0 {
		t.Fatalf("cockpit pins an unlocated member at %v,%v; want 0,0", row.GeoLat, row.GeoLng)
	}
	for _, m := range data.Members {
		if m.GeoCity != notRegistered {
			t.Fatalf("cockpit geo_city = %q, want %q for an unlocated member", m.GeoCity, notRegistered)
		}
	}
}

func fetchPanelData(t *testing.T, ts *httptest.Server, token string) MeshResponse {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, ts.URL+"/api/mesh", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Panel-Token", token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("authenticated /api/mesh returned %d, want 200", resp.StatusCode)
	}
	var data MeshResponse
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		t.Fatal(err)
	}
	return data
}

func mustJSON(t *testing.T, v any) *bytes.Reader {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(b)
}
