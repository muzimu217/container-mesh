// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

// ★ THE SECOND HALF OF B2: WITH NO PROBE, EVERY MEMBER ROW MUST SAY `unknown`.
//
// The acceptance cell (docs/design/M4-ACCEPTANCE.md §2.2) is a CONJUNCTION:
//
//	`status --probe <id>` → `reachability=direct` 或 `relay`；
//	**无 probe 时必须是 `unknown`，不得伪造**
//
// The first half was pinned by the live probe test
// (internal/cli/acceptance_more_test.go,
// TestStatusProbeOnALivePeerReportsDirectReachability). The second half was
// pinned by internal/cli/status_test.go, TestTheStatusHelperSaysUnknownOnItsOwn
// — and that test asserts a PURE FUNCTION:
//
//	statusReachability(_ discovery.MemberView) string   // status.go:204-206
//
// The function IGNORES its argument and returns `unknown` unconditionally, so
// the test is TRUE no matter what the CLI prints. It proves "this function
// returns unknown", not "the CLI does not fabricate a reachability".
//
// ★ WHY THE REAL COMMAND IS THE ONLY PLACE THIS CAN BE JUDGED.
//
// The value an operator reads is the value `cmesh status` PRINTS. The two
// places that decide it are:
//
//	status.go:117   Reachability: statusReachability(mv)   ← the default
//	status.go:128   row.Reachability, row.ProbeError = probeMember(...)  ← only for --probe
//
// A mutation of line 117 (the default) — for example writing
// `Reachability: reachabilityDirect` — leaves the pure function alone, so the
// old test stays GREEN while the command starts telling every operator that
// every member is directly reachable. That is the exact risk this guard
// closes, and it is why the guard runs the real binary against a live
// session with real members and reads every member line.
//
// ★ THE FIXTURE IS THE PACKAGE'S OWN.
//
// newM4LiveMembers (internal/cli/acceptance_more_test.go) starts a REAL
// anchor process and REAL member processes whose members announce real UDP
// endpoints. That matters: a live peer with a dialable endpoint is precisely
// the situation in which "direct" looks plausible enough for someone to
// write it down. The guard therefore asserts on a session where "direct"
// would be a lie.
//
// ★ THE MUTATION RECORD (mutation record, 2026-11-30, run for real).
//
//   mutation: internal/cli/status.go:205 — `return reachabilityUnknown`
//   became `return reachabilityDirect` (the no-probe default now claims a
//   transport nobody measured).
//   result: TestStatusWithoutProbeReportsUnknownForEveryMember goes RED —
//   every member row printed reachability=direct.
//
//   mutation: internal/cli/status.go:117 — `Reachability: statusReachability(mv)`
//   became `Reachability: reachabilityDirect`.
//   result: TestStatusWithoutProbeReportsUnknownForEveryMember goes RED again,
//   while TestTheStatusHelperSaysUnknownOnItsOwn stays GREEN — the pure function
//   still returns unknown, so the old guard cannot see the fabrication. That
//   is the hole this file fills.

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// ★ 变异记录 — B2（2026-11-30，真实环境跑过；变异只做在临时副本里）。
//
//	mutation: internal/cli/status.go:117
//	  把 `Reachability: statusReachability(mv)` 换成 `Reachability: reachabilityDirect`
//	  （无 probe 时也伪造 direct）⇒ TestStatusWithoutProbeReportsUnknownForEveryMember
//	  goes RED：每个成员行都打印 reachability=direct；而旧的
//	  TestTheStatusHelperSaysUnknownOnItsOwn 仍然 GREEN（它只测纯函数）。
//
//	第二个变异：internal/cli/status.go:205
//	  把 `return reachabilityUnknown` 换成 `return reachabilityDirect`
//	  ⇒ TestStatusWithoutProbeReportsUnknownForEveryMember goes RED，
//	    TestTheStatusHelperSaysUnknownOnItsOwn 也一起 RED。

// TestStatusWithoutProbeReportsUnknownForEveryMember pins the second half of
// the B2 cell at the RUNTIME.
//
// The acceptance cell says: with no probe the reachability MUST be unknown,
// and it must not be fabricated. So the guard runs the real `cmesh status`
// binary against a live session and checks EVERY member row it prints.
//
// ★ EVERY ROW, NOT ONE ROW.
//
// A guard that looked at a single member line would be satisfied by a
// command that fabricates for one member and is honest for the rest — and
// which member is "the rest" depends on the sort order. So the guard counts
// the member rows, requires the live network's members to be among them, and
// then checks each one.
func TestStatusWithoutProbeReportsUnknownForEveryMember(t *testing.T) {
	a, members := newM4LiveMembers(t, 2)

	res := m4Run(t, m4PrivateEnv(), "status",
		"--state", members[0].dir, "--device-passphrase", m4Pass, "--timeout", "15s")
	if res.ExitCode != 0 {
		t.Fatalf("cmesh status exited %d, want 0.\nstdout:\n%s\nstderr:\n%s",
			res.ExitCode, res.Stdout, res.Stderr)
	}

	rows := b2MemberRows(res.Stdout)
	if len(rows) < 3 {
		t.Fatalf("the status output lists %d member rows, want at least 3 "+
			"(the anchor and the two live members).\nA guard that saw fewer rows "+
			"would be asserting on nothing.\nstdout:\n%s", len(rows), res.Stdout)
	}

	// ★ THE CHECK ITSELF: every member row must say unknown.
	for _, row := range rows {
		got := b2Reachability(row)
		if got != reachabilityUnknown {
			t.Fatalf("a member row reports reachability=%q, want %q.\n"+
				"The B2 cell says: without a probe the reachability must be unknown, "+
				"and it must not be fabricated — discovery proves membership, not a "+
				"transport.\nrow: %s\nfull output:\n%s", got, reachabilityUnknown, row, res.Stdout)
		}
	}

	// The live network's members must actually be in those rows, or the
	// check above proved nothing about the network under test.
	for _, id := range []identity.DeviceID{a.dev, members[0].dev, members[1].dev} {
		if m4StatusRow(res.Stdout, id) == "" {
			t.Fatalf("the status output does not list the member %s.\nstdout:\n%s", id, res.Stdout)
		}
	}

	// The JSON form is the same contract for machines, and it is a separate
	// serialisation of the same rows.
	resJSON := m4Run(t, m4PrivateEnv(), "status",
		"--state", members[0].dir, "--device-passphrase", m4Pass, "--timeout", "15s", "--json")
	if resJSON.ExitCode != 0 {
		t.Fatalf("cmesh status --json exited %d, want 0.\nstdout:\n%s\nstderr:\n%s",
			resJSON.ExitCode, resJSON.Stdout, resJSON.Stderr)
	}
	var doc struct {
		Members []struct {
			DeviceID     string `json:"device_id"`
			Reachability string `json:"reachability"`
		} `json:"members"`
	}
	if err := json.Unmarshal([]byte(resJSON.Stdout), &doc); err != nil {
		t.Fatalf("the status JSON does not parse: %v\nstdout:\n%s", err, resJSON.Stdout)
	}
	if len(doc.Members) < 3 {
		t.Fatalf("the status JSON lists %d members, want at least 3.\nstdout:\n%s", len(doc.Members), resJSON.Stdout)
	}
	for _, m := range doc.Members {
		if m.Reachability != reachabilityUnknown {
			t.Fatalf("member %s reports reachability=%q in the JSON, want %q.\n"+
				"The B2 cell says the same thing to machines that it says to people.\nstdout:\n%s",
				m.DeviceID, m.Reachability, reachabilityUnknown, resJSON.Stdout)
		}
	}
}

// b2MemberRows returns the member lines of a `cmesh status` output.
//
// The header line ("account: ... view: ... online: n/m") is not indented;
// every member line is printed as "  <id> <state> reachability=...".
func b2MemberRows(out string) []string {
	var rows []string
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "  ") && strings.TrimSpace(line) != "" {
			rows = append(rows, line)
		}
	}
	return rows
}

// b2Reachability returns the reachability value a member row carries.
func b2Reachability(row string) string {
	const key = "reachability="
	i := strings.Index(row, key)
	if i < 0 {
		return ""
	}
	rest := row[i+len(key):]
	if j := strings.IndexAny(rest, " \t"); j >= 0 {
		rest = rest[:j]
	}
	return rest
}
