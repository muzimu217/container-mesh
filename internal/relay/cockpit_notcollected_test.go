// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package relay

// The payload must say what cmesh does NOT know by OMITTING it, never by
// dressing the absence up as a measurement — and never again by printing
// a row of "未采集" for a fact cmesh never measured. This is the Go half
// of acceptance cell D6; the rendering half (what a browser actually
// shows) is separately and manually verified.
//
// The contract changed on the owner's 2026-12-09 order (采集+简化): the
// environment block used to carry twelve hardcoded 未采集 rows for facts
// cmesh never profiled; now a member's environment block exists ONLY when
// the member itself announced one (MemberEnv), and the fields that cannot
// be honestly collected from inside a member process (image name, CPU
// quota) were deleted from the schema outright.

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/discovery"
	"github.com/muzimu217/container-mesh/internal/identity"
)

// TestThePayloadOmitsWhatItNeverMeasured pins the two halves of the
// honesty contract for the panel payload:
//
//  1. A member that announced NO environment carries no container_config
//     key at all — the old shape (twelve hardcoded 未采集 rows) was noise
//     that drowned the honest answer. The defect this closes: a payload
//     that LOOKS like it profiled the device.
//  2. A member that DID announce an environment carries its own values
//     verbatim, and nothing else — the report is the member's, not the
//     panel's invention.
//
// The loop walks a FOUR-SHAPE roster on purpose: an anchor without env, a
// reachable member without env, an unreachable one without env, and one
// member with a full report — absence must not be able to hide in any
// shape, and presence must not be swallowed.
func TestThePayloadOmitsWhatItNeverMeasured(t *testing.T) {
	no := false
	reported := &discovery.MemberEnv{
		Version:        "abc1234",
		Runtime:        "docker",
		Root:           &no,
		CapNetAdmin:    &no,
		Tun:            &no,
		MemMaxBytes:    4 * 1024 * 1024 * 1024,
		Workdir:        "/srv/mesh",
		OSArch:         "linux/amd64",
		Hostname:       "mesh-node-1",
		CPUCores:       8,
		MemTotalBytes:  16 * 1024 * 1024 * 1024,
		DiskTotalBytes: 512 * 1024 * 1024 * 1024,
	}
	rows := []PanelMember{
		{
			DeviceID: identity.DeviceID("anchor00000000000000000000000000000000000000000000000000000000"),
			Name:     "the-anchor", IsAnchor: true, IsLocal: true,
			Online: true, Transport: "direct", EnvNote: "anchor",
		},
		{
			DeviceID: identity.DeviceID("member00000000000000000000000000000000000000000000000000000000"),
			Name:     "reachable-member",
			Online:   true, Transport: "direct", Endpoints: []string{"127.0.0.1:40001"}, EnvNote: "member",
		},
		{
			DeviceID: identity.DeviceID("quiet000000000000000000000000000000000000000000000000000000000"),
			Name:     "unreachable-member",
			Online:   false, Transport: "relay", EnvNote: "member",
		},
		{
			DeviceID: identity.DeviceID("report00000000000000000000000000000000000000000000000000000000"),
			Name:     "env-reporter", Online: true, Transport: "direct",
			Endpoints: []string{"127.0.0.1:40002"}, EnvNote: "member", Env: reported,
		},
	}

	payload := buildCockpitPayload(rows, identity.DeviceID("acct0000000000000000000000000000000000000000000000000000000000"), 7, time.Now(), true, 0, "")
	if len(payload.Members) != len(rows) {
		t.Fatalf("the payload carries %d member(s), the roster has %d", len(payload.Members), len(rows))
	}

	for i := range payload.Members {
		m := payload.Members[i]
		if m.DeviceID == "report00000000000000000000000000000000000000000000000000000000" {
			// The reporting member's block is its OWN report, verbatim.
			if m.ContainerConfig == nil {
				t.Fatalf("%s announced an environment but the payload carries none", m.DisplayName)
			}
			cc := m.ContainerConfig
			if cc.Runtime != "docker" || cc.Version != "abc1234" || cc.OSArch != "linux/amd64" || cc.Workdir != "/srv/mesh" {
				t.Fatalf("%s: container_config drifted from the member's own report: %+v", m.DisplayName, cc)
			}
			// The static hardware spec passes through verbatim too: the
			// member measured it once at join; the panel must not lose or
			// round it.
			if cc.Hostname != "mesh-node-1" || cc.CPUCores != 8 || cc.MemTotalBytes != 16*1024*1024*1024 || cc.DiskTotalBytes != 512*1024*1024*1024 {
				t.Fatalf("%s: container_config lost the static spec: %+v", m.DisplayName, cc)
			}
			if (cc.Root != nil && *cc.Root) || (cc.CapNetAdmin != nil && *cc.CapNetAdmin) || (cc.TUNDevice != nil && *cc.TUNDevice) {
				t.Fatalf("%s: container_config claims privileges the member did not report: %+v", m.DisplayName, cc)
			}
			// The reported-false facts must survive serialization: a plain
			// bool with omitempty would erase them, making "reported no"
			// indistinguishable from "never reported".
			if cc.Root == nil || cc.CapNetAdmin == nil || cc.TUNDevice == nil {
				t.Fatalf("%s: the member reported root/caps/tun but the payload lost some: %+v", m.DisplayName, cc)
			}
			if cc.MemoryLimit != "4096 MiB" {
				t.Fatalf("%s: memory limit %q, want 4096 MiB (the member's own cgroup report)", m.DisplayName, cc.MemoryLimit)
			}
			continue
		}
		// Every member WITHOUT a report carries no environment block —
		// the key is omitted, not filled with "not collected" rows.
		if m.ContainerConfig != nil {
			t.Errorf("%s (%s) never announced an environment but the payload carries container_config %+v — absence must be an omitted key, not rows of 未采集",
				m.DisplayName, m.DeviceID, m.ContainerConfig)
		}
		if m.GeoCity != notRegistered {
			t.Errorf("%s: geo_city = %q, want %q — cmesh does not know where a device is",
				m.DisplayName, m.GeoCity, notRegistered)
		}
	}

	// The payload, as the browser will receive it, must contain no
	// throughput unit anywhere. Nothing in cmesh measures bandwidth, so
	// any "MB/s"-shaped string is by construction a fabricated reading.
	blob, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	text := string(blob)
	for _, unit := range []string{"MB/s", "MiB/s", "KB/s", "KiB/s", "GB/s", "GiB/s"} {
		if strings.Contains(text, unit) {
			t.Errorf("the payload contains %q — cmesh does not measure throughput, so any rate in the payload is a fabricated number: %s",
				unit, text)
		}
	}
	// The retired 未采集 rows must not return through a side door: the
	// environment fields that cannot be honestly collected (image, CPU
	// quota) were deleted from the schema, so their keys must never
	// appear in any payload.
	for _, retired := range []string{"\"image\"", "\"cpu_limit\"", "\"whitelist_cmds\"", "\"inbound_ports\"", "\"userspace_socket\"", "\"privileges\""} {
		if strings.Contains(text, retired) {
			t.Errorf("the payload carries retired key %s — the fields cmesh cannot honestly collect were deleted from the schema on the owner's 2026-12-09 order", retired)
		}
	}
}
