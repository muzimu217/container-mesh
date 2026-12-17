package cli

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/credential"
	"github.com/muzimu217/container-mesh/internal/discovery"
	"github.com/muzimu217/container-mesh/internal/identity"
	"github.com/muzimu217/container-mesh/internal/relay"
)

// TestAFullCredentialStillRenewsItsOwnDevices pins the quota carve-out for
// certificate renewal.
//
// The quota check used to run BEFORE the roster add with no exception, so
// a credential whose devices had filled every slot refused its OWN
// devices' renewals: certRenewLoop (which re-enrolls the same device key)
// got "credential quota exhausted" and kept retrying until the 24 h
// certificate lapsed — the quota turned the renewal loop into a countdown
// for exactly the credentials that were fully used. MemberList.Add
// refreshes a same-key record in place and consumes no slot, so letting
// an existing device through the quota check changes nothing about how
// many devices may join; it only stops the count from gating a refresh.
//
// The test fills a quota-1 credential with one device (the normal join),
// then re-enrolls THAT device with an expiring certificate — the shape
// certRenewLoop produces after an offline day. The renewal must succeed
// and refresh the roster record; a genuinely new device must still be
// refused with the quota message.
func TestAFullCredentialStillRenewsItsOwnDevices(t *testing.T) {
	acc, err := identity.GenerateAccount()
	if err != nil {
		t.Fatal(err)
	}
	srv := relay.New(relay.DefaultConfig())
	members := identity.NewMemberList(acc.ID())
	srv.EnableDiscovery(members)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	defer srv.StopDiscovery()

	// Quota 1: the credential holds exactly one device, and that device is
	// the one that must keep renewing.
	cred, err := credential.Create(acc, []string{"mesh.example:1"}, 24*time.Hour, 1, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	credStr, err := credential.Encode(cred)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := credential.Decode(credStr)
	if err != nil {
		t.Fatal(err)
	}

	membersPath := filepath.Join(t.TempDir(), "members.json")
	if err := members.SaveMembers(membersPath); err != nil {
		t.Fatal(err)
	}
	installEnrollHandler(srv, membersPath, members, acc.PublicKey())

	dir := t.TempDir()
	dev, err := ensureDeviceIdentity(dir, "test-pass")
	if err != nil {
		t.Fatal(err)
	}
	transport := testEnrollmentTransport(t, ts.URL)

	// First enrollment: the device takes the credential's only slot.
	if err := enrollWithCredentialUsing(context.Background(), parsed, dev, transport); err != nil {
		t.Fatalf("the first enrollment failed: %v", err)
	}

	// The renewal shape: the SAME device key, with a certificate that is
	// about to lapse (certRenewLoop re-mints this every 6 h under the
	// fixed interval). The quota is full — one device, quota 1 — and the
	// renewal must go through anyway.
	soon := time.Now().UTC().Add(time.Hour)
	renewalCert, err := parsed.MintCert(dev.PublicKey(), time.Until(soon), soon.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if renewalCert.ExpiresAt.After(soon) {
		renewalCert.ExpiresAt = soon
	}
	pub, err := parsed.PublicPart()
	if err != nil {
		t.Fatal(err)
	}
	req := discovery.EnrollRequest{Credential: pub, Cert: *renewalCert}

	res := enrollDevice(members, acc.PublicKey(), req, time.Now().UTC())
	if !res.OK {
		t.Fatalf("the renewal of an enrolled device was refused on a full credential: %s\n"+
			"the quota must not gate a same-key refresh: MemberList.Add refreshes in place, "+
			"so the refusal only ever produced a lapsed certificate and a 401", res.Message)
	}
	mm, ok := members.Get(dev.ID())
	if !ok {
		t.Fatal("the device vanished from the roster during the renewal")
	}
	if mm.Cert.Expired(time.Now().UTC()) {
		t.Fatal("the roster certificate was not refreshed by the renewal")
	}

	// The carve-out must not open the door to a NEW device: a second key
	// on the same full credential is still refused.
	otherDir := t.TempDir()
	other, err := ensureDeviceIdentity(otherDir, "test-pass")
	if err != nil {
		t.Fatal(err)
	}
	otherCert, err := parsed.MintCert(other.PublicKey(), time.Hour, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	otherReq := discovery.EnrollRequest{Credential: pub, Cert: *otherCert}
	res = enrollDevice(members, acc.PublicKey(), otherReq, time.Now().UTC())
	if res.OK {
		t.Fatal("a new device joined past a full quota: the carve-out must cover renewals only")
	}
	if want := "credential quota exhausted"; len(res.Message) == 0 || res.Message[:len(want)] != want {
		t.Fatalf("the new device was refused for the wrong reason: %q", res.Message)
	}
	if got := members.Count(); got != 1 {
		t.Fatalf("the roster holds %d members, want 1 (a renewal is a refresh, not a second member)", got)
	}
}
