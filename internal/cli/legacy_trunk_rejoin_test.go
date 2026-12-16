// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

// The 553 report (new container agent, 3/3 reproduced): a PURE-OUTBOUND
// member joined with the legacy single-network flags (--cred-file +
// --relay-trunk/--relay-trunk-id) keeps the trunk alive for the life of
// the process, but a bare rejoin loses it — the trunk flags never reached
// discovery.json, so the member came back unreachable. The named-network
// path (--network + --network-trunk) persists its trunk; the legacy path
// must do the same, because a pure-outbound member cannot re-run
// --cred-file: the credential's device quota is already spent on this
// very device ("credential quota exhausted: 1 of 1 devices").

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/discovery"
	"github.com/muzimu217/container-mesh/internal/identity"
	"github.com/muzimu217/container-mesh/internal/mesh"
)

func TestLegacyTrunkJoinsPersistAndSurviveABareRejoin(t *testing.T) {
	t.Setenv("CMESH_CRED", "")
	b := startMultiNetAnchor(t, "b.example")
	oldTransport, oldLife := discoveryClientTransportHook, joinLifetimeHook
	discoveryClientTransportHook = multiNetDiscoveryTransport(t, map[string]string{"b.example": b.target})
	t.Cleanup(func() { discoveryClientTransportHook, joinLifetimeHook = oldTransport, oldLife })

	// Issue the anchor's trunk device on its own roster.
	anchor, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	cert, err := b.acc.IssueCert(anchor, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.members.Add(*cert); err != nil {
		t.Fatal(err)
	}
	if err := b.members.SaveMembers(filepath.Join(b.membersDir, "members.json")); err != nil {
		t.Fatal(err)
	}

	// The anchor carries the relay trunk exactly like checkTrunkRejoin does.
	members := relayMembersResolver{srv: b.srv}
	joins := mesh.NewJoinerTable()
	trunk, err := mesh.NewRelayTrunk(mesh.RelayTrunkConfig{Self: anchor.ID(), Members: members, Enabled: true, Joiners: joins})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(trunk.Shutdown)
	listener, err := mesh.NewRelayListener(t.Context(), mesh.RelayListenerConfig{
		Device: anchor, Members: members, Addrs: []string{"127.0.0.1:0"}, Trunk: trunk, Joiners: joins,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(listener.Close)
	eps := listener.BoundAddrs()
	b.srv.DiscoNode().Register(discoveryMemberAnnounce(t, anchor.ID(), eps), time.Now().UTC())

	root := t.TempDir()
	credPath := filepath.Join(root, "entry.cred")
	if err := os.WriteFile(credPath, []byte(b.credStr), 0o600); err != nil {
		t.Fatal(err)
	}

	// The trunk fields the 553 report needs in discovery.json. The walk
	// deliberately does not guess the layout: a single-network join may
	// keep its config at the state root or under groups/<name>.
	type savedCfg struct {
		TrunkEndpoint string `json:"trunk_endpoint"`
		TrunkID       string `json:"trunk_id"`
		NoExec        bool   `json:"no_exec"`
	}
	readSaved := func(step string) savedCfg {
		t.Helper()
		var out savedCfg
		found := false
		walkErr := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || d.Name() != "discovery.json" {
				return err
			}
			found = true
			blob, rerr := os.ReadFile(p)
			if rerr != nil {
				return rerr
			}
			return json.Unmarshal(blob, &out)
		})
		if walkErr != nil || !found {
			t.Fatalf("%s: no saved discovery config under %s: %v", step, root, walkErr)
		}
		return out
	}
	var target identity.DeviceID
	for _, step := range []string{"first", "restart"} {
		args := []string{"join", "--state", root, "--device-passphrase", multiNetPass}
		if step == "first" {
			args = append(args, "--cred-file", credPath,
				"--relay-trunk", eps[0], "--relay-trunk-id", anchor.ID().String(), "--no-exec")
		}
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
		joinLifetimeHook = func() (context.Context, context.CancelFunc) { return ctx, cancel }
		done := make(chan struct{})
		var joinErr error
		go func() { defer close(done); joinErr = Run(args) }()
		t.Cleanup(func() { cancel(); <-done })
		for joins.Count() != 1 {
			select {
			case <-done:
				t.Fatalf("%s: join ended before the trunk registered: %v", step, joinErr)
			case <-time.After(50 * time.Millisecond):
			}
		}
		id := findJoinedDevice(t, root, multiNetPass)
		if step == "restart" && target != id {
			t.Fatalf("restart changed device from %s to %s", target, id)
		}
		target = id
		saved := readSaved(step)
		if saved.TrunkEndpoint != eps[0] || saved.TrunkID != anchor.ID().String() {
			t.Fatalf("%s: the legacy trunk did not persist: endpoint=%q id=%q (want %q / %s)",
				step, saved.TrunkEndpoint, saved.TrunkID, eps[0], anchor.ID())
		}
		if !saved.NoExec {
			t.Fatalf("%s: --no-exec did not persist", step)
		}
		cancel()
		<-done
		if joinErr != nil {
			t.Fatalf("%s: leave: %v", step, joinErr)
		}
		deadline := time.Now().Add(15 * time.Second)
		for joins.Count() != 0 {
			if time.Now().After(deadline) {
				t.Fatalf("%s: trunk still registered after leave", step)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
}

// findJoinedDevice locates the member's device.json wherever the single-
// network layout keeps it and returns the device ID it decrypts to.
func findJoinedDevice(t *testing.T, root, pass string) identity.DeviceID {
	t.Helper()
	var out identity.DeviceID
	found := false
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "device.json" {
			return err
		}
		found = true
		dev, lerr := identity.LoadDevice(p, pass)
		if lerr != nil {
			return lerr
		}
		out = dev.ID()
		return nil
	})
	if err != nil || !found {
		t.Fatalf("no device.json under %s: %v", root, err)
	}
	return out
}

// discoveryMemberAnnounce shapes the anchor's announcement the way the
// other trunk fixtures do.
func discoveryMemberAnnounce(t *testing.T, id identity.DeviceID, eps []string) discovery.MemberAnnounce {
	t.Helper()
	now := time.Now().UTC()
	return discovery.MemberAnnounce{DeviceID: id, Timestamp: now, Endpoints: eps, RelayEndpoints: eps}
}
