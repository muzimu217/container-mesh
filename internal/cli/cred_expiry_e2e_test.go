// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

// ★ A9: A CREDENTIAL'S EXPIRY MUST TAKE EFFECT — END TO END.
//
// The acceptance cell (docs/design/M4-ACCEPTANCE.md §2.1) says:
//
//	A9 | 凭证过期生效 | 用 `--ttl 1m` 的凭证，过期后入网被拒
//
// The old guard (internal/cli/enroll_test.go:136-144) called the admission
// function IN PROCESS with a clock that had been moved two hours forward:
//
//	res := enrollDevice(members, acc.PublicKey(), req, now.Add(2*time.Hour))
//
// That proves the decision function reads the clock it is handed. It does
// NOT prove the contract the cell names, because:
//
//   - the clock was MOVED, not ALLOWED TO PASS. Nothing elapsed; the test
//     decided that two hours had gone by;
//   - there was no real anchor process, no HTTP `/mesh/enroll`, and no real
//     `join` command — the whole chain an operator's device walks was absent;
//   - the members list was an in-memory object, so "入网被拒" (refused
//     admission to the network) was only ever a return value.
//
// ★ WHY THE EXPIRY MUST BE REAL TIME HERE.
//
// The credential's expiry is a SIGNED field: the account signs the
// delegation, and ExpiresAt is inside the signed body (internal/identity/
// delegation.go: the Signable form covers IssuedAt and ExpiresAt). So a
// credential cannot be "expired early" — it expires when the wall clock
// passes the instant the account signed. A test that hands the admission
// function a different `now` is not testing expiry at all; it is testing
// the test's own arithmetic. The only way to prove the contract is to let
// the clock pass and to walk the same path a device walks.
//
// ★ WHY TWO PHASES, AND WHY THE FIRST ONE IS THE AUTHORITY.
//
// Phase 1 is the NODE's contract: the real anchor process, over real HTTP,
// refuses to admit a device that presents an expired credential. The node
// is the authority — the client's own checks are a convenience, and a client
// that does not check (a different implementation, a script, a future
// client) must still be turned away. internal/cli/join_cred.go says so in
// the product's own words: "the node's check is the real one".
//
// Phase 2 is the OPERATOR's contract: the real `cmesh join --cred` command,
// on a real network, refuses an expired credential and says so.
//
// ★ THE TTL, AND WHY NO ENV GATE IS NEEDED.
//
// The credential package imposes no lower bound on the TTL: credential.Create
// only treats a non-positive TTL as "use the default", so ANY positive
// duration is accepted (internal/credential/credential.go). The smallest TTL
// the CLI can be asked for is therefore one second, and this file asks for
// a few seconds so the machine is not racing the clock. The wait is REAL
// time: the credential's own ExpiresAt is read back and the test waits for
// the wall clock to pass it.
//
// CMESH_EXPIRED_CRED_TTL overrides the TTL for a tester who wants the
// literal `--ttl 1m` of the acceptance cell (the test then waits a minute).
//
// ★ WHY THE ROSTER IS CHECKED AND NOT ONLY THE EXIT CODE.
//
// "Refused" has to mean "did not get into the network". The anchor's roster
// file is the network's membership, so the guard reads it before and after
// and requires it to be unchanged — an exit code alone would also be
// satisfied by a command that failed for an unrelated reason.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/credential"
	"github.com/muzimu217/container-mesh/internal/discovery"
	"github.com/muzimu217/container-mesh/internal/identity"
)

// a9DefaultTTL is the lifetime of the fixture credential.
//
// It is short on purpose: the contract is about the expiry TAKING EFFECT,
// not about a particular number of minutes, and a short TTL keeps the real
// wait in the test's budget.
const a9DefaultTTL = 3 * time.Second

// a9TTL returns the TTL the fixture credential is issued with.
func a9TTL(t *testing.T) time.Duration {
	t.Helper()
	raw := strings.TrimSpace(os.Getenv("CMESH_EXPIRED_CRED_TTL"))
	if raw == "" {
		return a9DefaultTTL
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		t.Fatalf("CMESH_EXPIRED_CRED_TTL=%q is not a duration: %v", raw, err)
	}
	return d
}

// a9WaitUntilExpired waits for the credential's own expiry to pass.
//
// The wait is on the CONDITION (the wall clock is past ExpiresAt), not on a
// fixed sleep, and it is REAL time: nothing in this process decides that
// time has passed.
//
// ★ THE MARGIN, AND WHY IT IS NOT ZERO.
//
// The credential's expiry is judged against the wall clock, and the
// judgement happens in the ANCHOR's process — a different process from
// this one. On one machine the two clocks are the same clock, so the
// condition below is exact. But if this guard ever runs with the anchor
// in its own namespace, or on another host, the two processes read two
// clocks: an NTP step or a container clock offset between them would
// make "exactly at the expiry line" a coin flip.
//
// So the wait goes a full second PAST the expiry. The credential is
// short-lived (a few seconds), so a second of margin costs a second of
// test time and buys the boundary out of the test's space: the request
// that follows is unambiguously on the expired side.
func a9WaitUntilExpired(t *testing.T, c *credential.Credential) {
	t.Helper()
	expires := c.Public.ExpiresAt
	const margin = time.Second
	deadline := time.Now().Add(2 * time.Minute)
	for {
		if time.Now().UTC().After(expires.Add(margin)) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the credential did not expire within the budget (expires at %s)", expires)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// a9AnchorRosterIDs returns the device IDs on the anchor's roster file.
func a9AnchorRosterIDs(t *testing.T, a *m4Anchor) []string {
	t.Helper()
	path := filepath.Join(a.dir, identity.MembersFileName)
	m, err := identity.LoadMembers(path)
	if err != nil {
		t.Fatalf("the anchor's roster %s does not load: %v", path, err)
	}
	ids := m.IDs()
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, string(id))
	}
	sort.Strings(out)
	return out
}

// TestExpiredCredentialIsRefusedEndToEnd pins A9 at the runtime.
//
// The cell says: with a credential that has expired, joining the network is
// REFUSED. The guard walks the path an operator's device walks:
//
//   - a REAL anchor process (newM4Anchor) with the account key mounted, so
//     the enrollment endpoint is live;
//   - a REAL credential, issued by the real `cmesh cred create` against that
//     anchor's account, with a short TTL;
//   - REAL TIME passing until the credential's own ExpiresAt is behind us;
//   - the anchor's REAL HTTP `/mesh/enroll` endpoint, asked directly;
//   - and the REAL `cmesh join --cred` binary, run as its own process.
//
// And then it checks what the node holds and what the operator sees: a
// refusal that says the credential EXPIRED (not "unknown", not "quota", not
// "revoked"), and a network that did not grow by a member.
func TestExpiredCredentialIsRefusedEndToEnd(t *testing.T) {
	a := newM4Anchor(t)
	env := m4PrivateEnv()

	cred := m4MakeCredential(t, a, 5, a9TTL(t))
	parsed, err := credential.Decode(cred)
	if err != nil {
		t.Fatalf("the issued credential does not decode: %v", err)
	}

	// ★ REAL TIME. The clock is not moved anywhere in this test.
	a9WaitUntilExpired(t, parsed)

	before := a9AnchorRosterIDs(t, a)

	// ─────────────────────────────────────────────────────────────────────
	// PHASE 1 — THE NODE'S CONTRACT: the anchor refuses the enrolment.
	// ─────────────────────────────────────────────────────────────────────
	//
	// The device presents the expired credential together with a FRESH
	// certificate signed by the credential's delegator (the delegator key is
	// inside the credential string the holder was given — that is the
	// product's design: possession of the string is authority, bounded by its
	// expiry).
	//
	// The certificate is minted with a full hour of life, so the certificate
	// is NOT the reason for a refusal: the ONLY thing wrong with the request
	// is that the CREDENTIAL expired. If the anchor admits this device, an
	// expired credential is still a working key.
	dev, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	cert, err := parsed.MintCert(dev.PublicKey(), time.Hour, time.Now().UTC())
	if err != nil {
		t.Fatalf("the delegator could not mint a certificate: %v", err)
	}
	pub, err := parsed.PublicPart()
	if err != nil {
		t.Fatalf("the credential's public half does not render: %v", err)
	}
	body, err := discovery.EncodeEnrollRequest(discovery.EnrollRequest{
		Credential: pub,
		Cert:       *cert,
	})
	if err != nil {
		t.Fatalf("the enrolment request does not encode: %v", err)
	}

	resp, err := http.Post(a.base+"/mesh/enroll", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("the anchor's enrollment endpoint did not answer: %v", err)
	}
	defer resp.Body.Close()
	// ★ THE WHOLE BODY, NOT ONE READ.
	//
	// A single Read on an HTTP body is not guaranteed to return all of it:
	// the reader may hand back what has arrived so far. A short read here
	// would leave the JSON truncated, the unmarshal would fail, and the
	// guard would go red for a reason that has nothing to do with the
	// cell. The product reads its own answers the same way — see
	// internal/cli/join_cred.go: io.ReadAll(io.LimitReader(resp.Body, …)).
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
	if err != nil {
		t.Fatalf("the anchor's answer could not be read: %v", err)
	}
	var answer discovery.EnrollResponse
	if err := json.Unmarshal(raw, &answer); err != nil {
		t.Fatalf("the anchor's answer does not parse: %v\nbody: %s", err, raw)
	}

	if answer.OK {
		t.Fatalf("the anchor ADMITTED a device presenting a credential that expired at %s.\n"+
			"The A9 cell says an expired credential must not join the network; the node "+
			"is the authority, and a client that does not check the clock must still be "+
			"turned away.\nanswer: %+v", parsed.Public.ExpiresAt, answer)
	}
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("the anchor answered HTTP %d for an expired credential, want %d.\n"+
			"answer: %+v", resp.StatusCode, http.StatusForbidden, answer)
	}
	if !strings.Contains(strings.ToLower(answer.Message), "expired") {
		t.Fatalf("the anchor refused the expired credential but did not say that it EXPIRED.\n"+
			"message: %q", answer.Message)
	}

	// ─────────────────────────────────────────────────────────────────────
	// PHASE 2 — THE OPERATOR'S CONTRACT: `cmesh join --cred` refuses.
	// ─────────────────────────────────────────────────────────────────────
	dir := t.TempDir()
	res := m4Run(t, env, "join", "--state", dir,
		"--device-passphrase", m4Pass, "--once", "--cred", cred)
	if res.ExitCode == 0 {
		t.Fatalf("cmesh join --cred exited 0 with a credential that expired at %s.\n"+
			"The A9 cell says an expired credential must be refused.\nstdout:\n%s\nstderr:\n%s",
			parsed.Public.ExpiresAt, res.Stdout, res.Stderr)
	}
	t.Logf("cmesh join --cred refused the expired credential with:\n%s", strings.TrimSpace(res.Stderr))

	// ★ THE WORDING. "Refused" is not enough: the operator has to be told
	// WHY, and the reason here is expiry.
	if !strings.Contains(strings.ToLower(res.Stderr), "expired") {
		t.Fatalf("cmesh join --cred refused an expired credential (exit %d) but did not "+
			"say that it EXPIRED.\nAn operator who cannot tell expiry from a revoked "+
			"credential cannot act on the message.\nstderr:\n%s", res.ExitCode, res.Stderr)
	}

	// ─────────────────────────────────────────────────────────────────────
	// AND THE NETWORK DID NOT GROW. The refusal is about admission, so the
	// roster must be exactly what it was.
	// ─────────────────────────────────────────────────────────────────────
	after := a9AnchorRosterIDs(t, a)
	if strings.Join(before, ",") != strings.Join(after, ",") {
		t.Fatalf("the network changed while an expired credential was being refused.\n"+
			"before: %v\nafter:  %v", before, after)
	}

	// The anchor never admitted anything either: its own log would say so.
	if strings.Contains(a.stderr.String(), "enrolled device") {
		t.Fatalf("the anchor logged an enrolment while an expired credential was refused.\n"+
			"anchor stderr:\n%s", a.stderr.String())
	}
	if strings.Contains(a.stderr.String(), fmt.Sprintf("enrolled device %s", dev.ID())) {
		t.Fatalf("the anchor logged the enrolment of the expired credential's device.\n"+
			"anchor stderr:\n%s", a.stderr.String())
	}
}

// ★ 变异记录 — A9（2026-11-30，真实环境跑过；变异只做在临时副本里）。
//
//	mutation: internal/identity/delegation.go:125
//	  把 `if now.After(d.ExpiresAt)` 中性化（过期判定失效）。
//	  ⇒ TestExpiredCredentialIsRefusedEndToEnd goes RED：
//	    锚点对已过期凭证回了 HTTP 200 / ok:true，设备进了网络。
//
//	★ 另一个变异（单独做，不足以让守卫红）：
//	  internal/cli/join_cred.go:127 —— 把客户端的
//	  `ExpiresAt.Before(time.Now())` 中性化。
//	  ⇒ 守卫仍然 GREEN：客户端在更早的一处就拒了
//	    （internal/cli/discovery.go:847 的 cred.Verify），所以这一处不是承重的。
//	    两处一起中性化（delegation.go:125 + join_cred.go:127）时守卫才 RED，
//	    而且红的正是 phase 1：锚点收下了已过期的凭证。
//	  ★ 这条是顺带查出来的产品事实，不是本格的要求：
//	    客户端的过期自检在两处，锚点的过期判定只有一处 —— 而只有那一处是
//	    「入网」的闸门。
