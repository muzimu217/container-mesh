// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/discovery"
	"github.com/muzimu217/container-mesh/internal/identity"
	"github.com/muzimu217/container-mesh/internal/mesh"
)

func TestNetworkTrunkUsageBeforeEnrollment(t *testing.T) {
	const id = "abc234567abc2345"
	for _, args := range [][]string{
		{"--network-trunk", "a=relay.example:4500," + id},
		{"--network", "a=@missing", "--network-trunk", "b=relay.example:4500," + id},
		{"--network", "a=@missing", "--network-trunk", "a=relay.example:4500," + id, "--relay-trunk", "other.example:4500"},
		{"--network", "a", "--network", "a", "--network-trunk", "a=relay.example:4500," + id},
	} {
		root := t.TempDir()
		err := Run(append([]string{"join", "--state", root, "--device-passphrase", multiNetPass}, args...))
		var exit ExitError
		if !errors.As(err, &exit) || exit.Code != 2 || !strings.Contains(err.Error(), "--network") {
			t.Errorf("%v: expected network usage error before reading any files, got %v", args, err)
		}
	}
	for _, ep := range []string{"no-port", ":4500", "host:0", "host:65536", "host:abc", "bad host:12", "https://host:443"} {
		if _, _, _, err := parseJoinNetworkTrunk("a=" + ep + "," + id); err == nil {
			t.Errorf("accepted invalid relay endpoint %q", ep)
		}
	}
	if _, _, _, err := parseJoinNetworkTrunk("a=[2001:db8::1]:4500," + id); err != nil {
		t.Errorf("bracketed IPv6: %v", err)
	}
}

// The receiver joins two networks without a listener. Only B has a relay.
// Dropping the first registration before restarting rules out stale delivery.
func TestMultiNetworkTrunkDeliveryAfterRejoin(t *testing.T) {
	t.Run("two networks", func(t *testing.T) { checkTrunkRejoin(t, true) })
	t.Run("single named network", func(t *testing.T) { checkTrunkRejoin(t, false) })
}

func checkTrunkRejoin(t *testing.T, dual bool) {
	t.Helper()
	t.Setenv("CMESH_CRED", "")
	a := startMultiNetAnchor(t, "a.example")
	b := startMultiNetAnchor(t, "b.example")
	oldTransport, oldLife := discoveryClientTransportHook, joinLifetimeHook
	discoveryClientTransportHook = multiNetDiscoveryTransport(t, map[string]string{"a.example": a.target, "b.example": b.target})
	t.Cleanup(func() { discoveryClientTransportHook, joinLifetimeHook = oldTransport, oldLife })

	// Issue separate devices for the relay and the sender on B's roster.
	add := func() *identity.Device {
		t.Helper()
		dev, err := identity.Generate()
		if err != nil {
			t.Fatal(err)
		}
		cert, err := b.acc.IssueCert(dev, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if err := b.members.Add(*cert); err != nil {
			t.Fatal(err)
		}
		return dev
	}
	anchor, sender := add(), add()
	if err := b.members.SaveMembers(filepath.Join(b.membersDir, "members.json")); err != nil {
		t.Fatal(err)
	}
	senderDir := t.TempDir()
	if err := sender.Save(filepath.Join(senderDir, "device.json"), multiNetPass); err != nil {
		t.Fatal(err)
	}
	if _, err := saveDiscoveryConfig(senderDir, discoveryConfig{AccountID: b.acc.ID().String(), AccountPub: b.acc.PublicKey(), DiscoveryAddrs: []string{b.logical}}); err != nil {
		t.Fatal(err)
	}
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
	now := time.Now().UTC()
	b.srv.DiscoNode().Register(discovery.MemberAnnounce{DeviceID: anchor.ID(), Timestamp: now, Endpoints: eps, RelayEndpoints: eps}, now)
	root := t.TempDir()
	bDir := filepath.Join(root, "groups", "b")
	var target identity.DeviceID
	logs := newLiveStderr(t)
	for _, step := range []string{"first", "restart"} {
		args := []string{"join", "--state", root, "--device-passphrase", multiNetPass}
		if step == "first" {
			if dual {
				args = append(args, "--network", "a="+a.credStr)
			}
			args = append(args, "--network", "b="+b.credStr,
				"--network-trunk", "b="+eps[0]+","+anchor.ID().String(), "--no-exec")
		}
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
		joinLifetimeHook = func() (context.Context, context.CancelFunc) { return ctx, cancel }
		done := make(chan struct{})
		var joinErr error
		started := time.Now()
		go func() { defer close(done); joinErr = Run(args) }()
		t.Cleanup(func() { cancel(); <-done })
		for joins.Count() != 1 {
			select {
			case <-done:
				t.Fatalf("%s: join ended before relay registration: %v", step, joinErr)
			case <-time.After(50 * time.Millisecond):
			}
		}
		registered := time.Since(started)
		if dual {
			for len(a.srv.DiscoNode().Snapshot()) == 0 {
				select {
				case <-done:
					t.Fatalf("%s: join ended before A announced: %v", step, joinErr)
				case <-time.After(50 * time.Millisecond):
				}
			}
		}
		id := loadJoinerDevice(t, bDir, multiNetPass)
		if step == "restart" && target != id {
			t.Fatalf("restart changed device from %s to %s", target, id)
		}
		target = id
		if a.members.Contains(target) || len(b.srv.DiscoNode().Endpoints(target)) != 0 {
			t.Fatal("B's device must have no direct endpoint and no membership in A")
		}
		ping := captureRunOK(t, "relay ping", []string{"mesh", "ping", "--state", senderDir, "--device-passphrase", multiNetPass, "--count", "1", "--timeout", "10s", target.String()})
		if !strings.Contains(ping, "link=relay via="+anchor.ID().String()) {
			t.Fatalf("%s: wrong path: %s", step, ping)
		}
		t.Logf("%s registered_ms=%d first_ping_ms=%d", step, registered.Milliseconds(), time.Since(started).Milliseconds())
		if dual && step == "restart" {
			checkRelayFileReplacement(t, senderDir, root, target)
		}
		name := step + ".txt"
		path := filepath.Join(senderDir, name)
		if err := os.WriteFile(path, []byte(step), 0o600); err != nil {
			t.Fatal(err)
		}
		captureRunOK(t, "send-to", []string{"send-to", "--state", senderDir, "--device-passphrase", multiNetPass, "--file", path, target.String()})
		if data, err := os.ReadFile(filepath.Join(bDir, "inbox", name)); err != nil || string(data) != step {
			t.Fatalf("%s: B inbox = %q, %v", step, data, err)
		}
		if _, err := os.Stat(filepath.Join(root, "groups", "a", "inbox", name)); !os.IsNotExist(err) {
			t.Fatalf("%s: unexpected A inbox result: %v", step, err)
		}
		var exit ExitError
		err := Run([]string{"exec", "--state", senderDir, "--device-passphrase", multiNetPass,
			"--timeout", "10s", target.String(), "--", "echo", "unexpected"})
		if !errors.As(err, &exit) || exit.Code != 126 {
			t.Fatalf("%s: expected --no-exec refusal (126), got %v", step, err)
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
		data, err := os.ReadFile(filepath.Join(bDir, "discovery.json"))
		if err != nil {
			t.Fatal(err)
		}
		var saved struct {
			NoExec bool `json:"no_exec"`
		}
		if err := json.Unmarshal(data, &saved); err != nil || !saved.NoExec {
			t.Fatalf("%s: lost --no-exec in saved configuration: %v", step, err)
		}
	}
	// Measure latency for comparison, but assert on the cause of the delay.
	if n := strings.Count(logs.String(), "no verified member view yet"); n > 0 {
		t.Errorf("trunk started before discovery supplied a member view (%d attempts)", n)
	}
}

func checkRelayFileReplacement(t *testing.T, senderDir, root string, target identity.DeviceID) {
	t.Helper()
	const name = "unaligned.bin"
	source := filepath.Join(senderDir, name)
	dest := filepath.Join(root, "groups", "b", "inbox", name)
	send := func(payload string, force bool) error {
		t.Helper()
		if err := os.WriteFile(source, []byte(payload), 0o600); err != nil {
			t.Fatal(err)
		}
		args := []string{"send-to", "--state", senderDir, "--device-passphrase", multiNetPass, "--timeout", "15s", "--file", source}
		if force {
			args = append(args, "--force")
		}
		return Run(append(args, target.String()))
	}
	verify := func(want string) {
		t.Helper()
		if got, err := os.ReadFile(dest); err != nil || string(got) != want {
			t.Fatalf("B received %d bytes, want exact %d-byte payload: %v", len(got), len(want), err)
		}
		for _, path := range []string{dest + ".part", filepath.Join(root, "groups", "a", "inbox", name)} {
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("expected %s to be absent: %v", path, err)
			}
		}
	}
	original := strings.Repeat("abcd", 1024) + "!"
	if err := send(original, false); err != nil {
		t.Fatal(err)
	}
	verify(original)
	var exit ExitError
	if err := send("B", false); !errors.As(err, &exit) || exit.Code != 1 || !strings.Contains(err.Error(), "already has a file named") {
		t.Fatalf("expected duplicate refusal, got %v", err)
	}
	verify(original)
	if err := send("B", true); err != nil {
		t.Fatal(err)
	}
	verify("B")
}
