// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package relay

// The panel's team (用户组) surface: the payload carries one team summary
// per registered team plus the synthetic 未归属 row, and the numbers come
// from the server — the panel never counts anything itself. 口径 fixed:
// registered = online + offline.

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/discovery"
	"github.com/muzimu217/container-mesh/internal/identity"
)

// panelTeamStack builds a stack whose account has one team with one
// assigned device. It reuses panelStack's shape (anchor = devs[0],
// member = devs[1]) and installs the verified team state on the node.
func panelTeamStack(t *testing.T, token string) (*httptest.Server, *Server, *identity.Device, *identity.Device) {
	t.Helper()
	acc, err := identity.GenerateAccount()
	if err != nil {
		t.Fatal(err)
	}
	members := identity.NewMemberList(acc.ID())
	var devs []*identity.Device
	for i := 0; i < 2; i++ {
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
		devs = append(devs, dev)
	}
	srv := New(Config{PanelToken: token, AnchorDeviceID: devs[0].ID()})
	srv.EnableDiscovery(members)
	t.Cleanup(srv.StopDiscovery)

	team := &identity.Team{TeamID: "team-alpha", Name: "TEAM-ALPHA", CreatedAt: time.Now().UTC()}
	ta := &identity.TeamAssignment{
		Version:    identity.TeamAssignmentVersion,
		TeamID:     "team-alpha",
		AccountPub: acc.PublicKey(),
		DeviceID:   devs[1].ID(),
		IssuedAt:   time.Now().UTC(),
	}
	if err := acc.SignTeamAssignment(ta); err != nil {
		t.Fatal(err)
	}
	if err := srv.SetDiscoveryTeams([]*identity.Team{team}, []*identity.TeamAssignment{ta}); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, srv, devs[0], devs[1]
}

func announceAs(t *testing.T, ts *httptest.Server, a discovery.MemberAnnounce, dev *identity.Device) {
	t.Helper()
	sig := a.Sign(dev)
	resp, err := http.Post(ts.URL+"/mesh/register", "application/json",
		mustJSON(t, discovery.RegisterRequest{Announce: a, Sig: sig}))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("register returned %d, want 200", resp.StatusCode)
	}
}

// TestPanelCarriesTeamSummaryAndMemberTeam pins: the teams array carries
// the group summary for a registered team, and the member rows (both the
// flat row and the cockpit row) carry the verified team.
func TestPanelCarriesTeamSummaryAndMemberTeam(t *testing.T) {
	ts, _, _, dev1 := panelTeamStack(t, "tok")
	announceAs(t, ts, discovery.MemberAnnounce{
		DeviceID:  dev1.ID(),
		TeamID:    "team-alpha",
		TeamName:  "TEAM-ALPHA",
		Timestamp: time.Now().UTC(),
	}, dev1)

	data := fetchPanelData(t, ts, "tok")
	var alpha *PanelTeam
	for i := range data.Teams {
		if data.Teams[i].TeamID == "team-alpha" {
			alpha = &data.Teams[i]
		}
	}
	if alpha == nil {
		t.Fatalf("the teams summary is missing team-alpha: %+v", data.Teams)
	}
	if alpha.TeamName != "TEAM-ALPHA" {
		t.Fatalf("team name = %q, want TEAM-ALPHA", alpha.TeamName)
	}
	if alpha.Registered != 1 {
		t.Fatalf("team registered = %d, want 1 (口径: registered counts the assigned member)", alpha.Registered)
	}
	var cockpit *CockpitMember
	for i := range data.Members {
		if data.Members[i].TeamID == "team-alpha" {
			cockpit = &data.Members[i]
		}
	}
	if cockpit == nil {
		t.Fatal("no member row carries team-alpha")
	}
	if cockpit.TeamName != "TEAM-ALPHA" {
		t.Fatalf("cockpit member team_name = %q, want TEAM-ALPHA", cockpit.TeamName)
	}
}

// TestPanelUnassignedBucketForOldDevices pins the compatibility rule: a
// device that never announced a team (the old-client shape) appears in the
// synthetic 未归属 row — never in a default group.
func TestPanelUnassignedBucketForOldDevices(t *testing.T) {
	ts, _, dev0, _ := panelTeamStack(t, "tok")
	announceAs(t, ts, discovery.MemberAnnounce{
		DeviceID:  dev0.ID(),
		Timestamp: time.Now().UTC(),
	}, dev0)

	data := fetchPanelData(t, ts, "tok")
	var unassigned *PanelTeam
	for i := range data.Teams {
		if data.Teams[i].Unassigned {
			unassigned = &data.Teams[i]
		}
	}
	if unassigned == nil {
		t.Fatal("no 未归属 row for an unassigned device")
	}
	if unassigned.TeamID != "" {
		t.Fatalf("the unassigned row must carry an empty team_id, got %q", unassigned.TeamID)
	}
	if unassigned.Registered < 1 {
		t.Fatalf("the unassigned row is empty: %+v", unassigned)
	}
}
