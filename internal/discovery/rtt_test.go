package discovery

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// TestTheMeasuredRttRidesTheSignedAnnounce pins that the measured anchor
// RTT is inside the signed range: editing a captured announce's latency
// breaks the signature. This is the flattery guard — a forged announce
// must not be able to make a member look faster (or slower) than its
// heartbeats actually measure.
//
// ★ THE MUTATION THAT MAKES THIS RED. In internal/discovery/member.go,
// drop RttMicros from signable() — remove the field from the anonymous
// signing struct and a.RttMicros from the conversion literal. The
// tampered announce below then validates ("a forged latency passed the
// announce signature") and this guard goes red.
func TestTheMeasuredRttRidesTheSignedAnnounce(t *testing.T) {
	dev, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	a := MemberAnnounce{
		DeviceID:  dev.ID(),
		Timestamp: now,
		RttMicros: 23000,
	}
	sig := a.Sign(dev)
	if err := a.Validate(dev.PublicKey(), sig, now); err != nil {
		t.Fatalf("a valid signed announce with a measured RTT was rejected: %v", err)
	}
	a2 := a
	a2.RttMicros = 3 // 3µs: flatter the map
	if err := a2.Validate(dev.PublicKey(), sig, now); err == nil {
		t.Fatal("a forged latency passed the announce signature")
	}
}

// TestTheMeasuredRttReachesTheViewAndSticks pins the node-side contract:
// an announce with a measured RTT records it and the member view carries
// it; a later beat WITHOUT a number keeps the last measured value (a beat
// that did not complete is not a new measurement), and the view of a
// member that never measured carries no rtt_micros key at all.
func TestTheMeasuredRttReachesTheViewAndSticks(t *testing.T) {
	members, dev, node := envTestSetup(t)

	now := time.Now().UTC()
	node.Register(MemberAnnounce{
		DeviceID:  dev.ID(),
		Endpoints: []string{"198.51.100.9:7000"},
		Timestamp: now,
		RttMicros: 23000,
	}, now)

	if got := node.Rtt(dev.ID()); got != 23000 {
		t.Fatalf("the node holds rtt %d, want 23000", got)
	}
	snap := BuildSnapshot(members, node, now)
	mv := snap.Members[dev.ID()]
	if mv.RttMicros != 23000 {
		t.Fatalf("the member view carries rtt %d, want 23000", mv.RttMicros)
	}

	// A beat with no number is not a new measurement: the last measured
	// value stays.
	later := now.Add(time.Minute)
	node.Register(MemberAnnounce{
		DeviceID:  dev.ID(),
		Endpoints: []string{"198.51.100.9:7000"},
		Timestamp: later,
	}, later)
	if got := node.Rtt(dev.ID()); got != 23000 {
		t.Fatalf("an unnumbered beat wiped the last measurement (%d), want it kept", got)
	}

	// And a member that never measured carries no key at all.
	_, dev2, node2 := envTestSetup(t)
	node2.Register(MemberAnnounce{
		DeviceID:  dev2.ID(),
		Endpoints: []string{"198.51.100.9:7000"},
		Timestamp: now,
	}, now)
	snap2 := BuildSnapshot(members, node2, now)
	b, err := json.Marshal(snap2.Members[dev2.ID()])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "rtt_micros") {
		t.Fatalf("the view of a member that never measured carries rtt_micros: %s", b)
	}
}
