// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package relay

// The payload must say what cmesh does NOT know, and never dress the
// absence up as a measurement. This is the Go half of acceptance cell D6;
// the rendering half (what a browser actually shows) is separately and
// manually verified.

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// TestThePayloadSaysNotCollectedInsteadOfAFakeZero pins the two halves of
// the honesty contract for the panel payload:
//
//  1. Every field the product does not collect carries the exact
//     "not collected" sentence — never a plausible-looking measurement.
//     The defect this closes (doubao's find, fixed in
//     cockpit_model.go but never re-tested) showed a real "0.0 MB/s"
//     on the aggregate cards: a value that LOOKS measured, for a thing
//     cmesh has never measured.
//  2. The whole payload, marshalled, contains no throughput unit at all.
//     cmesh does not profile bandwidth; a payload that cannot say
//     "MB/s" cannot show a fake "0.0 MB/s".
//
// The loop walks a THREE-SHAPE roster on purpose: an anchor, a reachable
// member (endpoints announced), and an unreachable one — the falsified
// value must not be able to hide in any one shape.
func TestThePayloadSaysNotCollectedInsteadOfAFakeZero(t *testing.T) {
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
	}

	payload := buildCockpitPayload(rows, identity.DeviceID("acct0000000000000000000000000000000000000000000000000000000000"), 7, time.Now(), true, 0)
	if len(payload.Members) != len(rows) {
		t.Fatalf("the payload carries %d member(s), the roster has %d", len(payload.Members), len(rows))
	}

	uncollected := []string{
		"Runtime", "Image", "Privileges", "InboundPorts",
		"UserSpaceSocket", "OSArch", "CPULimit", "MemoryLimit", "Workdir",
	}
	for i := range payload.Members {
		m := payload.Members[i]
		cc := m.ContainerConfig
		for _, field := range uncollected {
			got := map[string]string{
				"Runtime": cc.Runtime, "Image": cc.Image, "Privileges": cc.Privileges,
				"InboundPorts": cc.InboundPorts, "UserSpaceSocket": cc.UserSpaceSocket,
				"OSArch": cc.OSArch, "CPULimit": cc.CPULimit,
				"MemoryLimit": cc.MemoryLimit, "Workdir": cc.Workdir,
			}[field]
			if got != notCollected {
				t.Errorf("%s (%s): container_config.%s = %q, want the exact sentence %q — a field cmesh does not collect must SAY so",
					m.DisplayName, m.DeviceID, field, got, notCollected)
			}
		}
		if cc.CapNetAdmin || cc.TUNDevice {
			t.Errorf("%s: container_config carries capabilities (cap_net_admin=%v, tun=%v) that cmesh never probed",
				m.DisplayName, cc.CapNetAdmin, cc.TUNDevice)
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
}
