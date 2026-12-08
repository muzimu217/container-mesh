// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package discovery_test

// The geo collection contract: a member MAY report where it is, the report
// is signed like every other announce field, the member view carries it
// onward, and a member that reported nothing keeps the exact old view
// shape — 未登记 downstream, no geo keys on the wire.

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/discovery"
	"github.com/muzimu217/container-mesh/internal/identity"
)

// geoTestSetup builds a one-member roster with its own discovery node.
func geoTestSetup(t *testing.T) (*identity.MemberList, *identity.Device, *discovery.Node) {
	t.Helper()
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
	return members, dev, discovery.NewNode(members)
}

// TestAnAnnouncedGeoReachesTheMemberView pins the happy path: an announce
// with geo fields records the location, and BuildSnapshot's member view
// carries it to every member.
func TestAnAnnouncedGeoReachesTheMemberView(t *testing.T) {
	members, dev, node := geoTestSetup(t)

	now := time.Now().UTC()
	a := discovery.MemberAnnounce{
		DeviceID:  dev.ID(),
		Endpoints: []string{"198.51.100.9:7000"},
		GeoRegion: "广东",
		GeoCity:   "Shenzhen",
		GeoLat:    22.5431,
		GeoLng:    114.0579,
		Timestamp: now,
	}
	node.Register(a, now)

	g, ok := node.Geo(dev.ID())
	if !ok {
		t.Fatal("the node lost the reported location")
	}
	if g.Region != "广东" || g.City != "Shenzhen" || g.Lat != 22.5431 || g.Lng != 114.0579 {
		t.Fatalf("the node holds geo %+v, want Shenzhen/广东 at 22.5431,114.0579", g)
	}

	snap := discovery.BuildSnapshot(members, node, now)
	mv, ok := snap.Members[dev.ID()]
	if !ok {
		t.Fatal("the member is not in the snapshot")
	}
	if mv.GeoCity != "Shenzhen" || mv.GeoRegion != "广东" || mv.GeoLat != 22.5431 || mv.GeoLng != 114.0579 {
		t.Fatalf("the member view carries geo %q/%q %v,%v, want the announced Shenzhen record",
			mv.GeoRegion, mv.GeoCity, mv.GeoLat, mv.GeoLng)
	}
}

// TestAMemberWithoutGeoShowsNothing pins the backward-compatible shape: a
// member that never reported a location produces a member view with NO geo
// keys at all — byte-identical JSON to what the pre-geo protocol sent.
func TestAMemberWithoutGeoShowsNothing(t *testing.T) {
	members, dev, node := geoTestSetup(t)

	now := time.Now().UTC()
	node.Register(discovery.MemberAnnounce{
		DeviceID:  dev.ID(),
		Endpoints: []string{"198.51.100.9:7000"},
		Timestamp: now,
	}, now)

	if _, ok := node.Geo(dev.ID()); ok {
		t.Fatal("a member that never announced a location reports one")
	}
	snap := discovery.BuildSnapshot(members, node, now)
	mv := snap.Members[dev.ID()]
	b, err := json.Marshal(mv)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"geo_region", "geo_city", "geo_lat", "geo_lng"} {
		if strings.Contains(string(b), `"`+key+`"`) {
			t.Fatalf("the member view of a geo-less member carries %s: %s", key, b)
		}
	}
}

// TestGeoKeysOmitWhenEmpty pins that an announce WITHOUT geo carries no geo
// JSON keys at all: the signature is computed over a re-marshal, so an old
// anchor verifying a geo-less announce must get the exact bytes it always
// did (C-4: no version bump, no broken signature).
func TestGeoKeysOmitWhenEmpty(t *testing.T) {
	a := discovery.MemberAnnounce{
		DeviceID:  identity.DeviceID("0123456789abcdef"),
		Timestamp: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	b, _ := json.Marshal(a)
	if strings.Contains(string(b), "geo_") {
		t.Fatalf("an announce without geo carries geo keys: %s", b)
	}
}

// TestGeoSignatureCoversNewFields pins that the geo fields are inside the
// signed range: editing a captured announce's location breaks the signature.
// The check runs through the node's real Validate path, which is what the
// wire actually enforces.
func TestGeoSignatureCoversNewFields(t *testing.T) {
	dev, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	a := discovery.MemberAnnounce{
		DeviceID:  dev.ID(),
		Timestamp: now,
		GeoRegion: "广东",
		GeoCity:   "Shenzhen",
		GeoLat:    22.5431,
		GeoLng:    114.0579,
	}
	sig := a.Sign(dev)
	if err := a.Validate(dev.PublicKey(), sig, now); err != nil {
		t.Fatalf("a valid signed announce with geo fields was rejected: %v", err)
	}
	// Tamper with the city: the node must refuse it.
	a2 := a
	a2.GeoCity = "Shanghai"
	if err := a2.Validate(dev.PublicKey(), sig, now); err == nil {
		t.Fatal("a forged location passed the announce signature")
	}
}
