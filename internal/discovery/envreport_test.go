package discovery

import (
	"encoding/json"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// envTestSetup is the one-member fixture shared by the env guards.
func envTestSetup(t *testing.T) (*identity.MemberList, *identity.Device, *Node) {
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
	return members, dev, NewNode(members)
}

// TestTheEnvReportRidesTheSignedAnnounce pins that the environment report
// is inside the signed range: editing a captured announce's environment
// breaks the signature. The check runs through the node's real Validate
// path. This is the privilege-fraud guard — a forged announce must not be
// able to claim the device runs with fewer privileges than it does.
//
// ★ THE MUTATION THAT MAKES THIS RED. In internal/discovery/member.go,
// drop Env from signable() — remove the field from the anonymous signing
// struct and a.Env from the conversion literal. The tampered announce
// below then validates ("a forged environment passed the announce
// signature") and this guard goes red.
func TestTheEnvReportRidesTheSignedAnnounce(t *testing.T) {
	dev, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	no := false
	yes := true
	a := MemberAnnounce{
		DeviceID:  dev.ID(),
		Timestamp: now,
		Env: &MemberEnv{
			Version: "abc1234",
			Runtime: "docker",
			Root:    &no,
		},
	}
	sig := a.Sign(dev)
	if err := a.Validate(dev.PublicKey(), sig, now); err != nil {
		t.Fatalf("a valid signed announce with an environment report was rejected: %v", err)
	}
	// Tamper with the report: the node must refuse it.
	a2 := a
	a2.Env = &MemberEnv{Version: "abc1234", Runtime: "docker", Root: &yes}
	if err := a2.Validate(dev.PublicKey(), sig, now); err == nil {
		t.Fatal("a forged environment passed the announce signature")
	}
}

// TestAMemberWithoutEnvCarriesNoKey pins the backward-compatible shape:
// a member that never reported an environment produces an announce and a
// member view with NO env key at all — byte-identical JSON to what the
// pre-env protocol sent (C-4: no version bump, no broken signature).
func TestAMemberWithoutEnvCarriesNoKey(t *testing.T) {
	members, dev, node := envTestSetup(t)

	now := time.Now().UTC()
	node.Register(MemberAnnounce{
		DeviceID:  dev.ID(),
		Endpoints: []string{"198.51.100.9:7000"},
		Timestamp: now,
	}, now)

	if got := node.Env(dev.ID()); got != nil {
		t.Fatalf("a member that never announced an environment reports %+v", got)
	}
	snap := BuildSnapshot(members, node, now)
	mv := snap.Members[dev.ID()]
	if mv.Env != nil {
		t.Fatalf("the member view of an env-less member carries env %+v", mv.Env)
	}
	b, err := json.Marshal(mv)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"env"`) {
		t.Fatalf("the member view of an env-less member carries the env key: %s", b)
	}
}

// TestTheEnvReportReachesTheMemberView pins the happy path: an announce
// with an environment report records it, the member view carries it
// verbatim, and a later announce WITHOUT one clears it — a device that
// stops reporting its environment loses the block instead of keeping
// stale facts pinned forever.
func TestTheEnvReportReachesTheMemberView(t *testing.T) {
	members, dev, node := envTestSetup(t)

	no := false
	now := time.Now().UTC()
	node.Register(MemberAnnounce{
		DeviceID:  dev.ID(),
		Endpoints: []string{"198.51.100.9:7000"},
		Timestamp: now,
		Env: &MemberEnv{
			Version:        "abc1234",
			Runtime:        "docker",
			Root:           &no,
			MemMaxBytes:    4 * 1024 * 1024 * 1024,
			Workdir:        "/srv/mesh",
			Hostname:       "mesh-node-1",
			CPUCores:       8,
			MemTotalBytes:  16 * 1024 * 1024 * 1024,
			DiskTotalBytes: 512 * 1024 * 1024 * 1024,
		},
	}, now)

	got := node.Env(dev.ID())
	if got == nil || got.Version != "abc1234" || got.Runtime != "docker" || got.Workdir != "/srv/mesh" {
		t.Fatalf("the node lost the reported environment: %+v", got)
	}
	if got.Hostname != "mesh-node-1" || got.CPUCores != 8 || got.MemTotalBytes != 16*1024*1024*1024 || got.DiskTotalBytes != 512*1024*1024*1024 {
		t.Fatalf("the node lost the reported static spec: %+v", got)
	}
	snap := BuildSnapshot(members, node, now)
	mv, ok := snap.Members[dev.ID()]
	if !ok || mv.Env == nil || mv.Env.MemMaxBytes != 4*1024*1024*1024 {
		t.Fatalf("the member view lost the environment report: %+v", mv.Env)
	}
	if mv.Env.Hostname != "mesh-node-1" || mv.Env.CPUCores != 8 || mv.Env.MemTotalBytes != 16*1024*1024*1024 || mv.Env.DiskTotalBytes != 512*1024*1024*1024 {
		t.Fatalf("the member view lost the static spec: %+v", mv.Env)
	}

	// The newest announce wins; nil clears the old one.
	later := now.Add(time.Minute)
	node.Register(MemberAnnounce{
		DeviceID:  dev.ID(),
		Endpoints: []string{"198.51.100.9:7000"},
		Timestamp: later,
	}, later)
	if got := node.Env(dev.ID()); got != nil {
		t.Fatalf("an env-less announce left the old report in place: %+v", got)
	}
}

// TestTheCollectedEnvReportIsHonestOnThisPlatform pins the collector's
// platform honesty: on THIS platform, every key the platform cannot
// provide is ABSENT from the marshalled report — the reader can tell
// "not reported here" from "reported false". It also pins the fields
// every platform has (version, os/arch, workdir, hostname, core count)
// and the static spec reads this platform does have (memory/disk totals
// on Linux and macOS).
func TestTheCollectedEnvReportIsHonestOnThisPlatform(t *testing.T) {
	env := CollectEnvReport("test-build")
	if env == nil {
		t.Fatal("CollectEnvReport returned nil")
	}
	if env.Version != "test-build" {
		t.Fatalf("the report carries version %q, want test-build", env.Version)
	}
	if env.OSArch != runtime.GOOS+"/"+runtime.GOARCH {
		t.Fatalf("the report carries os/arch %q, want %s/%s", env.OSArch, runtime.GOOS, runtime.GOARCH)
	}
	if env.Workdir == "" {
		t.Fatal("the report carries no working directory")
	}
	// The static spec facts every platform can measure must carry real
	// values here — a hostname is not optional on any OS, and a machine
	// with zero CPUs cannot be running this test.
	if env.Hostname == "" {
		t.Fatal("the report carries no hostname — os.Hostname works on every platform")
	}
	if env.CPUCores <= 0 {
		t.Fatalf("the report carries cpu_cores %d, want > 0", env.CPUCores)
	}
	b, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	switch runtime.GOOS {
	case "linux", "darwin":
		// Both platforms have a readable memory-total source
		// (/proc/meminfo, sysctl hw.memsize) and a statfs-able workdir.
		if env.MemTotalBytes == 0 {
			t.Fatalf("on %s the report carries no mem_total_bytes — the platform has a readable source", runtime.GOOS)
		}
		if env.DiskTotalBytes == 0 {
			t.Fatalf("on %s the report carries no disk_total_bytes — statfs on the workdir works here", runtime.GOOS)
		}
		for _, key := range []string{"hostname", "cpu_cores", "mem_total_bytes", "disk_total_bytes"} {
			if !strings.Contains(string(b), key) {
				t.Fatalf("on %s the marshalled report lost the %s key: %s", runtime.GOOS, key, b)
			}
		}
	default:
		// Platforms without a spec source (Windows and the rest): the keys
		// must be ABSENT, not zero-filled — the reader must be able to
		// tell "not reported on this platform" from a machine claiming no
		// memory.
		for _, key := range []string{"mem_total_bytes", "disk_total_bytes"} {
			if strings.Contains(string(b), key) {
				t.Fatalf("on %s the report carries %s — a fact this platform cannot provide must have no key: %s",
					runtime.GOOS, key, b)
			}
		}
	}
	if runtime.GOOS != "linux" {
		// Capabilities and cgroup limits are Linux reads: on any other
		// platform the keys must be ABSENT, not false/zero — the reader
		// must be able to tell "not reported on this platform" from a
		// container claiming zero caps.
		for _, key := range []string{"cap_net_admin", `"tun"`, "mem_max_bytes"} {
			if strings.Contains(string(b), key) {
				t.Fatalf("on %s the report carries %s — a fact this platform cannot provide must have no key: %s",
					runtime.GOOS, key, b)
			}
		}
	}
}

// TestTheStaticSpecRidesTheSignedAnnounce pins that the static hardware
// spec (hostname, cores, total memory, state-directory disk) is inside
// the signed range. The env block travels as ONE pointer that signable()
// marshals wholesale, so a new MemberEnv field is covered without touching
// the signing struct — this test fails if that ever stops being true.
//
// ★ THE MUTATION THAT MAKES THIS RED. In internal/discovery/member.go,
// stop marshalling Env (or a spec field within it) into signable — the
// tampered announces below then validate and this guard goes red.
func TestTheStaticSpecRidesTheSignedAnnounce(t *testing.T) {
	dev, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	a := MemberAnnounce{
		DeviceID:  dev.ID(),
		Timestamp: now,
		Env: &MemberEnv{
			Hostname:       "mesh-node-1",
			CPUCores:       8,
			MemTotalBytes:  16 * 1024 * 1024 * 1024,
			DiskTotalBytes: 512 * 1024 * 1024 * 1024,
		},
	}
	sig := a.Sign(dev)
	if err := a.Validate(dev.PublicKey(), sig, now); err != nil {
		t.Fatalf("a valid signed announce with a static spec was rejected: %v", err)
	}
	// Every spec field must be tamper-proof: editing any one of them in a
	// captured announce breaks the signature. (A spec claim — "I have 8
	// cores and half a terabyte" — is as forgeable a lie as a privilege
	// claim, so it gets the same protection.)
	for name, mutate := range map[string]func(e *MemberEnv){
		"hostname":         func(e *MemberEnv) { e.Hostname = "evil-node" },
		"cpu_cores":        func(e *MemberEnv) { e.CPUCores = 64 },
		"mem_total_bytes":  func(e *MemberEnv) { e.MemTotalBytes = 1 << 40 },
		"disk_total_bytes": func(e *MemberEnv) { e.DiskTotalBytes = 1 << 42 },
	} {
		tampered := *a.Env
		mutate(&tampered)
		a2 := a
		a2.Env = &tampered
		if err := a2.Validate(dev.PublicKey(), sig, now); err == nil {
			t.Fatalf("a forged %s passed the announce signature", name)
		}
	}
}
