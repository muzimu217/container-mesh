// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

// ★ THE FIVE M4 CELLS THAT WERE ONLY HALF-PINNED — THE MISSING HALVES.
//
// The acceptance list (docs/design/M4-ACCEPTANCE.md §2.1–§2.3) had five
// cells whose ledger row said ◐ — one half of the judgement was pinned,
// the other half had no assertion anywhere. This file pins the MISSING
// half of each, at the CLI layer, with real processes:
//
//	B6  send-to: the SENDER half was pinned (internal/cli/
//	    acceptance_runtime_test.go: "receiver verified", receiver's inbox
//	    byte-equal). Missing: the RECEIVER's own arrival line —
//	    `📬 from <id>` (internal/cli/discovery.go, the OnFile handlers) —
//	    and the check that the digest the SENDER printed equals the
//	    digest of the bytes on disk.
//	E2  pure-outbound trunk join: the mesh layer pinned the contract the
//	    two flags drive (TestAPureOutboundMemberJoinsTheTrunkWithBothFlags
//	    in internal/mesh). Missing: the CLI join actually ACCEPTING
//	    --relay-trunk/--relay-trunk-id on a real command line and the
//	    joined member actually becoming reachable THROUGH the trunk.
//	E3  relayed transport: ping, msg and run were pinned through a real
//	    trunk (m4acceptance_runtime_test.go). Missing: `send-to` through
//	    the relay — sender verified, receiver line, bytes intact.
//	C1  revocation teardown: the mesh layer pinned "member vanishes from
//	    the roster → established direct session dies". Missing: the
//	    WHOLE CHAIN with the real commands — a real `cred revoke`
//	    subprocess writes the roster, the real anchor hot-reloads it,
//	    and the established direct session of the revoked member dies.
//	C8  relay quota: --relay-max-streams was pinned
//	    (TestTheRelayQuotaFlagsConstrainTheAnchorsTrunk). Missing: the
//	    --relay-max-bytes-per-sec half — the rate flag must have an
//	    effect an operator can observe.
//
// ★ THE FIXTURES ARE THE PACKAGE'S OWN.
//
// Every fixture here reuses the helpers the package already runs its
// M4 acceptance on (m4Binary/m4Run/m4StartMember/m4MakeCredential/
// m4PrivateEnv/newM4Anchor/newM4LiveMembers/newM4CLIRelayFixture). The
// only new fixtures are two anchors the existing builders do not build:
// one with --relay-trunk on the ANCHOR side (E2), one with the rate cap
// on the anchor's trunk (C8).
//
// ★ THE RED-GREEN DISCIPLINE.
//
// Each test names the mutation that makes it red, and each was seen RED
// against that mutation before it was seen green:
//
//	B6  delete the `📬 from …` print in the join's listener OnFile
//	    (internal/cli/discovery.go, runJoin's ListenerConfig) — the file
//	    still arrives, the sender still says "receiver verified", and
//	    every existing guard stays green; only the receiver's line is
//	    gone.
//	E2  drop the `go joinRelayTrunk(...)` call in runJoin
//	    (internal/cli/discovery.go). The join still approves, the argv
//	    still carries both flags — and the member is unreachable through
//	    the trunk, so the relayed ping never succeeds.
//	E3  drop `Picker: sess.picker()` from runSendTo's DialConfig
//	    (internal/cli/meshcmd.go). The pure-outbound target has no
//	    endpoints, so without the picker's relay candidates the send
//	    fails outright.
//	C1  make runCredRevoke skip `m.SaveMembersMerged(path)`
//	    (internal/cli/cred.go). The command still prints "device(s)
//	    left the network", but the roster file never changes, the
//	    anchor never reloads, and the revoked member's session runs to
//	    its natural end.
//	C8  hard-wire `MaxBytesPerSec: 0` (the 50 MiB/s default) where
//	    serve-discovery passes *relayMaxBytesPerSec into the trunk
//	    quota (internal/cli/discovery.go). The flag still parses, the
//	    bad value is still a usage error — and the bucket never drains,
//	    so nothing is ever refused for rate.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
	"github.com/muzimu217/container-mesh/internal/mesh"
)

// ---------------------------------------------------------------------------
// HELPERS.
// ---------------------------------------------------------------------------

// chainProc is one real product process whose streams the test keeps.
//
// m4StartMember captures only stderr and discards stdout; the C1 test
// needs the ping's stdout (the summary line lives there), so this
// starter keeps both.
//
// done is CLOSED when cmd.Wait has returned, and the exit status is
// read from waitErr afterwards. A closed channel serves any number of
// receivers — the test body and the cleanup both wait on it, which a
// single-send channel cannot (the second receive would block forever).
type chainProc struct {
	cmd     *exec.Cmd
	stdout  *syncBuffer
	stderr  *syncBuffer
	done    chan struct{}
	waitErr error
}

// chainStart runs the real binary as a resident process.
func chainStart(t *testing.T, args ...string) *chainProc {
	t.Helper()
	cmd := exec.Command(m4Binary(t), args...)
	cmd.Env = append(os.Environ(), m4PrivateEnv()...)
	stdout, stderr := &syncBuffer{}, &syncBuffer{}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p := &chainProc{cmd: cmd, stdout: stdout, stderr: stderr, done: make(chan struct{})}
	go func() {
		p.waitErr = cmd.Wait()
		close(p.done)
	}()
	t.Cleanup(func() {
		select {
		case <-p.done:
			return
		default:
		}
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-p.done:
		case <-time.After(15 * time.Second):
			_ = cmd.Process.Kill()
			<-p.done
		}
	})
	return p
}

// exitCode returns the process's exit status once it has exited.
func (p *chainProc) exitCode() int {
	var ee *exec.ExitError
	if errors.As(p.waitErr, &ee) {
		return ee.ExitCode()
	}
	if p.waitErr == nil {
		return 0
	}
	return -1
}

// chainProcessArgv reads the full command line of a running process.
//
// The E2 cell is about the operator's own command: the join the tester
// really runs must carry both trunk flags. The argv is read back from
// the OS, so it is what the process was ACTUALLY started with — not a
// copy of the test's argument slice.
func chainProcessArgv(t *testing.T, pid int) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the argv check reads the unix process table")
	}
	out, err := exec.Command("ps", "-ww", "-o", "command=", "-p", strconv.Itoa(pid)).CombinedOutput()
	if err != nil {
		t.Fatalf("ps -p %d: %v\n%s", pid, err, out)
	}
	return strings.TrimSpace(string(out))
}

// chainMakeCredential issues a credential through the real command and
// returns the string AND the id — the id is what `cred revoke` needs,
// and it is printed on the command's stderr, not on stdout.
func chainMakeCredential(t *testing.T, a *m4Anchor, maxDevices int, ttl time.Duration) (cred, credID string) {
	t.Helper()
	res := m4Run(t, m4PrivateEnv(), "cred", "create", "--state", a.dir,
		"--account-passphrase", m4Pass, "--disc", a.disc,
		"--ttl", ttl.String(), "--max-devices", fmt.Sprint(maxDevices))
	if res.ExitCode != 0 {
		t.Fatalf("cred create exited %d:\n%s", res.ExitCode, res.Stderr)
	}
	cred = strings.TrimSpace(res.Stdout)
	if cred == "" {
		t.Fatal("cred create printed no credential")
	}
	for _, line := range strings.Split(res.Stderr, "\n") {
		if i := strings.Index(line, "credential id: "); i >= 0 {
			if fields := strings.Fields(line[i+len("credential id: "):]); len(fields) > 0 {
				credID = fields[0]
			}
		}
	}
	if credID == "" {
		t.Fatalf("cred create printed no credential id on stderr:\n%s", res.Stderr)
	}
	return cred, credID
}

// chainCredJoin starts one REAL resident member that joins through a
// team credential, and waits for the approval line.
//
// The credential path is the one-command join: no invite, no manual
// authorization. The member is resident (no --once) unless once is set.
func chainCredJoin(t *testing.T, once bool, cred string, extraArgs ...string) (*m4Member, string, identity.DeviceID) {
	t.Helper()
	dir := t.TempDir()
	args := []string{"join", "--state", dir, "--device-passphrase", m4Pass}
	args = append(args, extraArgs...)
	if once {
		args = append(args, "--once")
	}
	args = append(args, "--timeout", "120s", "--cred", cred)
	join := m4StartMember(t, dir, args...)
	m4WaitFor(t, "the member was approved", 90*time.Second, func() bool {
		return strings.Contains(join.stderr.String(), "approved: this device is now a member")
	})
	if !strings.Contains(join.stderr.String(), "Enrolled with a team credential") {
		t.Fatalf("the credential join did not say it enrolled with a team credential:\n%s",
			join.stderr.String())
	}
	return join, dir, m4LoadDevice(t, dir, m4Pass)
}

// chainSenderDigest extracts the hex digest the sender printed.
//
// The line is `  sha256 <hex> — receiver verified`; the hex is the
// digest the RECEIVER verified, and the cell's judgement is that it
// equals the digest of the bytes that were actually sent.
func chainSenderDigest(out string) string {
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "sha256" {
			return fields[1]
		}
	}
	return ""
}

// chainDigestOf is the sha256 hex of a byte slice, in the form the
// product prints.
func chainDigestOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// chainNewAnchorWithTrunk starts a REAL anchor process whose trunk
// switch is ON.
//
// newM4Anchor serves discovery, enrollment and the panel, but no
// trunk — the E2 cell needs the anchor to ACCEPT a trunk join, so this
// builder passes --relay-trunk as well.
func chainNewAnchorWithTrunk(t *testing.T) *m4Anchor {
	t.Helper()
	return chainNewAnchorWithTrunkLine(t, "pubkey.hex ")
}

// chainNewAnchorWithTrunkLine is chainNewAnchorWithTrunk with the caller
// choosing which key line of `account show` the anchor is started with.
func chainNewAnchorWithTrunkLine(t *testing.T, keyLine string) *m4Anchor {
	t.Helper()
	dir := t.TempDir()
	env := m4PrivateEnv()

	m4Run(t, env, "init", "--state", dir, "--passphrase", m4Pass)
	m4Run(t, env, "account", "create", "--state", dir, "--passphrase", m4Pass)
	m4Run(t, env, "account", "device-add", "--state", dir,
		"--device-passphrase", m4Pass, "--account-passphrase", m4Pass)

	shown := m4Run(t, env, "account", "show", "--state", dir,
		"--account-passphrase", m4Pass)
	accountPub := ""
	for _, line := range strings.Split(shown.Stdout, "\n") {
		if strings.HasPrefix(line, keyLine) {
			accountPub = strings.TrimSpace(strings.TrimPrefix(line, keyLine))
		}
	}
	if accountPub == "" {
		t.Fatalf("the anchor's account show printed no %q line:\n%s", keyLine, shown.Stdout)
	}

	addr := m4FreePort(t)
	disc := addr
	args := []string{"serve-discovery", "--state", dir,
		"--device-passphrase", m4Pass, "--addr", addr, "--announce", disc,
		"--account-pub", accountPub,
		"--relay-trunk",
		"--panel", "--panel-token", m4PanelToken}
	cmd := exec.Command(m4Binary(t), args...)
	cmd.Env = append(os.Environ(), env...)
	stderr := &syncBuffer{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	a := &m4Anchor{
		dir:     dir,
		pass:    m4Pass,
		addr:    addr,
		disc:    disc,
		base:    "http://" + addr,
		account: accountPub,
		cmd:     cmd,
		stderr:  stderr,
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		_ = cmd.Wait()
	})

	deadline := time.Now().Add(30 * time.Second)
	for {
		resp, err := http.Get(a.base + "/healthz")
		if err == nil {
			resp.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the anchor never came up: %v\n%s", err, stderr.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
	a.dev = m4LoadDevice(t, dir, m4Pass)
	return a
}

// TestTheAnchorTakesTheBase64LineOfAccountShow pins the other half of a
// promise the flag makes in its own help: --account-pub takes the account
// key "base64 or hex", and `cmesh account show` prints both lines.
//
// Every test in this package that starts a real anchor handed it the hex
// line, so the base64 line had no test that read it. An external tester
// reported that the base64 line left enrollment disabled and the join got
// an HTTP 404. It did not reproduce here: an anchor started with the
// pubkey.b64 line installs enrollment, and a member joins through a
// credential exactly as it does against the hex line.
func TestTheAnchorTakesTheBase64LineOfAccountShow(t *testing.T) {
	a := chainNewAnchorWithTrunkLine(t, "pubkey.b64 ")
	if strings.Contains(a.stderr.String(), "credential enrollment disabled") {
		t.Fatalf("an anchor started with the pubkey.b64 line says enrollment is disabled:\n%s",
			a.stderr.String())
	}
	cred, _ := chainMakeCredential(t, a, 1, time.Hour)
	chainCredJoin(t, false, cred)
}

// chainNewRelayFixtureWithRate is newM4CLIRelayFixtureWithQuota with the
// RATE cap instead of the stream cap: the anchor process is started with
// --relay-max-bytes-per-sec, so the trunk's token bucket runs at the
// cap the operator asked for.
func chainNewRelayFixtureWithRate(t *testing.T, bytesPerSec int) *m4CLIRelayFixture {
	t.Helper()
	ownerDir := t.TempDir()
	pass := m4Pass

	mustRun(t, "init", "--state", ownerDir, "--passphrase", pass)
	mustRun(t, "account", "create", "--state", ownerDir, "--passphrase", pass)
	mustRun(t, "account", "device-add", "--state", ownerDir,
		"--device-passphrase", pass, "--account-passphrase", pass)

	discAddr := freePort(t)
	_, udpPort, _ := net.SplitHostPort(discAddr)
	announce := net.JoinHostPort("127.0.0.1", udpPort)
	go func() {
		_ = Run([]string{"serve-discovery", "--state", ownerDir, "--addr", discAddr,
			"--announce", announce, "--relay-trunk",
			"--device-passphrase", pass,
			"--relay-max-bytes-per-sec", fmt.Sprint(bytesPerSec)})
	}()
	base := "http://" + discAddr
	deadline := time.Now().Add(20 * time.Second)
	for {
		resp, err := http.Get(base + "/healthz")
		if err == nil {
			resp.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the anchor never came up: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}

	oldTransport := discoveryClientTransportHook
	discoveryClientTransportHook = meshDiscoveryTestTransport(t, base)
	t.Cleanup(func() { discoveryClientTransportHook = oldTransport })
	logicalDiscAddr := "mesh.example:" + strings.TrimPrefix(discAddr, "127.0.0.1:")

	invite := strings.TrimSpace(mustRun(t, "invite", "--state", ownerDir,
		"--account-passphrase", pass, "--disc", logicalDiscAddr))

	f := &m4CLIRelayFixture{
		ownerDir:  ownerDir,
		pass:      pass,
		ownerDev:  loadJoinerDevice(t, ownerDir, pass),
		relayAddr: announce,
		invite:    invite,
	}
	f.requesterDir, f.requesterDev = f.joinMember(t, "requester")
	f.peerDir, f.peerDev = f.joinMember(t, "peer")
	f.waitForAnchorRelayEndpoint(t, 45*time.Second)
	f.waitForRelayReachable(t, 120*time.Second)
	return f
}

// ---------------------------------------------------------------------------
// B6: THE RECEIVER MUST SAY WHAT ARRIVED, AND THE DIGESTS MUST MATCH.
// ---------------------------------------------------------------------------

// TestSendToReceiverPrintsItsArrivalAndTheDigestMatches pins the
// receiver half of B6 at the RUNTIME.
//
// The acceptance cell says: 发送端 `receiver verified` + sha256；接收端
// 打印 `📬 from …` 且本地 sha256 逐字节相等.
//
// The sender half was already pinned (TestSendToReportsTheReceiver-
// VerifiedTheBytes: "receiver verified", and the receiver's inbox holds
// the exact bytes). What NO test asserted:
//
//  1. the RECEIVER's own arrival line — `📬 from <id>` — the only
//     output the receiver's operator gets; and
//  2. that the digest the SENDER printed is the digest of the bytes
//     that were actually sent (the sender's line was never compared
//     with anything computed outside the product).
//
// ★ THE MUTATION THAT MAKES THIS RED.
//
// In internal/cli/discovery.go, delete the `📬 from %s: …` print in the
// JOIN's listener OnFile (the runJoin ListenerConfig — the receiver of
// a direct-link file). The file still lands, the sender still reports
// "receiver verified", every existing guard stays green — and the
// receiver's operator gets nothing at all.
func TestChainSendToReceiverPrintsItsArrivalAndTheDigestMatches(t *testing.T) {
	_, members := newM4LiveMembers(t, 2)
	sender, receiver := members[0], members[1]

	// A payload whose digest matters: the test computes it INDEPENDENTLY
	// of the product, so a product that prints something else is caught.
	payload := make([]byte, 96*1024)
	for i := range payload {
		payload[i] = byte(i * 31 % 251)
	}
	name := "b6-receiver-line.bin"
	src := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(src, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	wantDigest := chainDigestOf(payload)

	// The real send-to, as the operator runs it.
	res := m4Run(t, m4PrivateEnv(), "send-to",
		"--state", sender.dir, "--device-passphrase", m4Pass,
		"--file", src, receiver.dev.String())
	if res.ExitCode != 0 {
		t.Fatalf("send-to exited %d, want 0.\nstdout:\n%s\nstderr:\n%s",
			res.ExitCode, res.Stdout, res.Stderr)
	}

	// The sender's digest must be the digest of the bytes that were sent
	// — compared against the test's own sha256, not against the
	// product's own claim about itself.
	gotDigest := chainSenderDigest(res.Stderr)
	if gotDigest == "" {
		t.Fatalf("send-to printed no sha256 line:\n%s", res.Stderr)
	}
	if gotDigest != wantDigest {
		t.Fatalf("the sender's digest %s is not the digest of the bytes that "+
			"were sent (%s): the reported verification is not about these bytes",
			gotDigest, wantDigest)
	}
	if !strings.Contains(res.Stderr, "receiver verified") {
		t.Fatalf("send-to did not report the receiver's verification:\n%s", res.Stderr)
	}

	// The RECEIVER's own line — the half that had no assertion. The
	// receiver is a real join process, and its stderr is where its
	// operator reads.
	m4WaitFor(t, "the receiver printed its 📬 arrival line", 30*time.Second, func() bool {
		return strings.Contains(receiver.member.stderr.String(), "📬 from "+sender.dev.String())
	})
	receiverOut := receiver.member.stderr.String()
	if !strings.Contains(receiverOut, "📬 from "+sender.dev.String()) {
		t.Fatalf("the receiver never printed its \"📬 from\" line — the receiving "+
			"operator has no record that anything arrived.\nsender said:\n%s\n"+
			"receiver stderr:\n%s", res.Stderr, receiverOut)
	}
	// And the receiver's own digest prefix must name the SAME bytes.
	if !strings.Contains(receiverOut, "sha256 "+wantDigest[:12]) {
		t.Fatalf("the receiver's arrival line does not carry the digest prefix %s:\n%s",
			wantDigest[:12], receiverOut)
	}

	// And the bytes on the receiver's disk are the bytes that were sent.
	if !waitForInboxFile(t, receiver.dir, name, payload, 20*time.Second) {
		t.Fatalf("the receiver's inbox does not hold the bytes that were sent (inbox: %v)",
			listInbox(t, receiver.dir))
	}
}

// ---------------------------------------------------------------------------
// E2: THE JOIN MUST CARRY THE TRUNK FLAGS AND JOIN THE TRUNK.
// ---------------------------------------------------------------------------

// TestARealJoinCarriesTheTrunkFlagsAndJoinsTheTrunk pins the CLI half of
// E2 at the RUNTIME.
//
// The acceptance cell says: 纯出站成员 `join --relay-trunk <锚点可达地址>
// --relay-trunk-id <锚点deviceID>`.
//
// The mesh layer pinned what the flags DRIVE
// (TestAPureOutboundMemberJoinsTheTrunkWithBothFlags). What was missing
// at the CLI layer:
//
//  1. a REAL join process whose command line carries BOTH flags with
//     the values an operator passes (read back from the OS process
//     table, not from the test's argument slice); and
//  2. the joined member being REACHABLE THROUGH the trunk — the effect
//     the flags exist for. The argv alone cannot prove honouring: the
//     process argv is the caller's own input, so a join that parsed the
//     flags and then dropped them would still "carry" them. The ping
//     through the trunk is the fact; the argv is the command shape.
//
// ★ THE MUTATION THAT MAKES THIS RED.
//
// In internal/cli/discovery.go, drop the `go joinRelayTrunk(...)` call
// in runJoin. The join still enrolls and approves, the argv still shows
// both flags — and the pure-outbound member is reachable through
// NOTHING, so the relayed ping never succeeds and this test goes red.
func TestChainJoinCarriesTheTrunkFlagsAndJoinsTheTrunk(t *testing.T) {
	a := chainNewAnchorWithTrunk(t)
	cred, _ := chainMakeCredential(t, a, 5, time.Hour)

	// The pure-outbound member: joins through the credential AND the
	// trunk, in the shape the acceptance list's E2 cell names.
	join, _, devA := chainCredJoin(t, false, cred,
		"--relay-trunk", a.disc, "--relay-trunk-id", a.dev.String())

	// ① The join process's REAL command line carries both flags, with
	// the anchor's address and the anchor's device ID as the values.
	argv := chainProcessArgv(t, join.cmd.Process.Pid)
	if !strings.Contains(argv, "--relay-trunk") || !strings.Contains(argv, "--relay-trunk-id") {
		t.Fatalf("the join process's command line does not carry the trunk flags:\n%s", argv)
	}
	if !strings.Contains(argv, "--relay-trunk "+a.disc) {
		t.Fatalf("the join's --relay-trunk value is not the anchor's address %s:\n%s", a.disc, argv)
	}
	if !strings.Contains(argv, "--relay-trunk-id "+a.dev.String()) {
		t.Fatalf("the join's --relay-trunk-id value is not the anchor's device ID %s:\n%s",
			a.dev, argv)
	}

	// A second member, also through the credential. It runs the ping,
	// because the anchor cannot initiate (the discovery node has no
	// discovery.json of its own).
	_, dirB, devB := chainCredJoin(t, true, cred)

	// ② The pure-outbound member is reachable THROUGH the trunk. The
	// direct path has nothing to dial (the member announced no
	// endpoints), so a succeeding ping IS the trunk working — and the
	// `link=relay via=` clause names the anchor that carried it.
	deadline := time.Now().Add(90 * time.Second)
	var last m4Result
	for {
		last = m4Run(t, m4PrivateEnv(), "mesh", "ping",
			"--state", dirB, "--device-passphrase", m4Pass,
			"--count", "2", "--interval", "150ms", "--timeout", "30s",
			devA.String())
		if last.ExitCode == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the pure-outbound member %s never became reachable through the "+
				"trunk within %s (last ping: exit %d\nstdout:\n%s\nstderr:\n%s)\n"+
				"the member's own join stderr:\n%s",
				devA, 90*time.Second, last.ExitCode, last.Stdout, last.Stderr,
				join.stderr.String())
		}
		time.Sleep(1 * time.Second)
	}
	if !strings.Contains(last.Stdout, "link=relay via="+a.dev.String()) {
		t.Fatalf("the ping to the trunk-joined member %s did not go through the "+
			"anchor's trunk.\nwant: link=relay via=%s\ngot:\n%s\ncaller device: %s",
			devA, a.dev, last.Stdout, devB)
	}
}

// ---------------------------------------------------------------------------
// E3: `send-to` MUST WORK THROUGH THE RELAY.
// ---------------------------------------------------------------------------

// TestSendToDeliversThroughTheRelayToAPureOutboundPeer pins E3's missing
// quarter at the RUNTIME.
//
// The acceptance cell says: mesh ping / msg / run @info / send-to 全部
// 走中转且成功. ping, msg and run were pinned through a real trunk
// (TestTheRelayedPingRunsTheCommandAndPrintsTheLine,
// TestMsgAndRunGoThroughTheRelay); `send-to` through the relay had no
// CLI-level assertion at all — only a mesh-layer file test with its own
// fixture.
//
// The fixture here is the same one the msg/run guard uses: an anchor
// with a trunk and TWO PURE-OUTBOUND members, so the direct path has
// nothing to dial and the relay is the only way through.
//
// ★ THE MUTATION THAT MAKES THIS RED.
//
// In internal/cli/meshcmd.go, drop `Picker: sess.picker()` from
// runSendTo's DialConfig. The pure-outbound target announces no
// endpoints, so without the picker's relay candidates the send fails
// outright — and this test goes red.
func TestChainSendToDeliversThroughTheRelayToAPureOutboundPeer(t *testing.T) {
	f := newM4CLIRelayFixture(t)

	payload := make([]byte, 300*1024+7)
	for i := range payload {
		payload[i] = byte(i * 17 % 253)
	}
	name := "e3-relayed.bin"
	src := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(src, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	wantDigest := chainDigestOf(payload)

	// The sender's report and the receiver's arrival line both land on
	// the process stderr (the members run in process), so both are read
	// from the live capture — the receiver prints a moment after the
	// sender's receipt.
	live := newLiveStderr(t)
	sendDone := make(chan error, 1)
	go func() {
		sendDone <- runSendTo([]string{
			"--state", f.requesterDir,
			"--device-passphrase", f.pass,
			"--file", src,
			f.peerDev.String(),
		})
	}()

	out := live.waitFor(t, "receiver verified", 90*time.Second)
	if out == "" {
		if err := <-sendDone; err != nil {
			t.Fatalf("send-to over the relay failed: %v\ncaptured:\n%s", err, live.String())
		}
		t.Fatalf("send-to over the relay did not report the receiver's verification:\n%s",
			live.String())
	}
	gotDigest := chainSenderDigest(out)
	if gotDigest != wantDigest {
		t.Fatalf("the sender's digest %s is not the digest of the bytes that were "+
			"sent (%s):\n%s", gotDigest, wantDigest, out)
	}

	// The RECEIVER's side: the pure-outbound member's trunk join serves
	// the relayed session, and its OnFile prints the arrival line.
	m4WaitFor(t, "the relayed receiver printed its 📬 arrival line", 30*time.Second, func() bool {
		return strings.Contains(live.String(), "📬 from "+f.requesterDev.String())
	})
	if !strings.Contains(live.String(), "📬 from "+f.requesterDev.String()) {
		t.Fatalf("the relayed file never produced the receiver's \"📬 from\" line:\n%s",
			live.String())
	}

	// And the bytes are on the receiver's disk, intact.
	if err := <-sendDone; err != nil {
		t.Fatalf("send-to over the relay failed: %v\ncaptured:\n%s", err, live.String())
	}
	if !waitForInboxFile(t, f.peerDir, name, payload, 20*time.Second) {
		t.Fatalf("the relayed file did not land in the receiver's inbox byte-for-byte "+
			"(inbox: %v)", listInbox(t, f.peerDir))
	}
}

// ---------------------------------------------------------------------------
// C1: THE WHOLE REVOCATION CHAIN, WITH THE REAL COMMANDS.
// ---------------------------------------------------------------------------

// c1ChainBudget is the requirement's own grace bound (R-1.3: 30 s) plus
// the room the extra real processes need. It bounds a WAIT — the test
// returns the moment the condition holds — and is never compared with a
// measured duration.
const c1ChainBudget = 45 * time.Second

// TestCredRevokeTearsDownAnEstablishedDirectSessionThroughTheAnchor pins
// the CLI chain of C1 at the RUNTIME.
//
// The acceptance cell says: 撤销后既有会话在一个推送往返内被销毁. The
// mesh layer pinned the last hop (roster loses the member → established
// direct session dies). The chain the OPERATOR actually runs is longer:
//
//	real `cred revoke`  →  the roster FILE on the anchor
//	→  the anchor hot-reloads it  →  the established direct session dies
//
// and no test ran that chain: the existing guards either edited the
// roster file directly (TestARevokedDeviceIsToldItWasRemoved) or worked
// at the mesh layer with their own roster. This test runs the real
// `cred revoke` subprocess against a real anchor, with a REAL exchange
// in flight over a direct link, and asserts:
//
//  1. the revoke reports the member it kicked;
//  2. the roster file no longer holds the member;
//  3. the anchor's own view stops listing the member as online;
//  4. the IN-FLIGHT direct exchange DIES before its natural end — the
//     ping is sized to outlive the whole test (1000 pings at 200 ms is
//     over three minutes of samples), so an early exit with a partial
//     count is the teardown, not the transfer finishing.
//
// ★ THE MUTATION THAT MAKES THIS RED.
//
// In internal/cli/cred.go, make runCredRevoke skip the
// `m.SaveMembersMerged(path)` call. The command still exits 0 and still
// prints "device(s) left the network" — but the roster file never
// changes, the anchor never reloads, and the revoked member's ping runs
// past the budget, so this test goes red.
func TestChainCredRevokeTearsDownAnEstablishedDirectSessionThroughTheAnchor(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the process-level check uses unix process semantics")
	}
	a := newM4Anchor(t)
	cred, credID := chainMakeCredential(t, a, 5, time.Hour)

	// The member whose session is about to die. The credential path
	// creates the identity, so one command joins it.
	_, dirA, devA := chainCredJoin(t, false, cred)

	// THE CONTROL: a direct exchange with the anchor works BEFORE the
	// revocation — otherwise "it stopped working" would be true from the
	// start and the test would measure nothing.
	control := m4Run(t, m4PrivateEnv(), "mesh", "ping",
		"--state", dirA, "--device-passphrase", m4Pass,
		"--count", "2", "--interval", "150ms", "--timeout", "30s",
		a.dev.String())
	if control.ExitCode != 0 {
		t.Fatalf("the direct ping to the anchor never worked, so the teardown "+
			"below would prove nothing.\nstdout:\n%s\nstderr:\n%s",
			control.Stdout, control.Stderr)
	}

	// The EXCHANGE THAT MUST BE TORN DOWN: sized to outlive the whole
	// test (1000 samples at 200 ms is over three minutes; the teardown
	// budget below is 45 s). The member keeps pinging the anchor over
	// one established direct session.
	long := chainStart(t, "mesh", "ping",
		"--state", dirA, "--device-passphrase", m4Pass,
		"--count", "1000", "--interval", "200ms", "--timeout", "300s",
		a.dev.String())
	// A setup grace — the dial happens on loopback within moments — so
	// the revocation cannot outrun the session it is supposed to kill.
	// This is sequencing, not a judgement; the assertion below checks
	// the ping's own output to tell a torn-down exchange from a refused
	// dial.
	time.Sleep(3 * time.Second)
	select {
	case <-long.done:
		t.Fatalf("the long ping exited before the revocation (exit %d): the fixture "+
			"cannot prove a teardown of a session that was never established.\n"+
			"stdout:\n%s\nstderr:\n%s", long.exitCode(), long.stdout.String(), long.stderr.String())
	default:
	}

	// THE REAL COMMAND: `cred revoke` on the anchor, as the operator
	// runs it — no passphrase, no direct roster edit.
	res := m4Run(t, m4PrivateEnv(), "cred", "revoke",
		"--state", a.dir, "--cred-id", credID)
	if res.ExitCode != 0 {
		t.Fatalf("cred revoke exited %d:\n%s", res.ExitCode, res.Stderr)
	}
	if !strings.Contains(res.Stderr, "device(s) left the network") {
		t.Fatalf("cred revoke did not report the devices it kicked:\n%s", res.Stderr)
	}
	if !strings.Contains(res.Stderr, devA.String()) {
		t.Fatalf("cred revoke did not name the member %s it kicked:\n%s", devA, res.Stderr)
	}
	if !strings.Contains(res.Stderr, "hot-reloads the file") {
		t.Fatalf("cred revoke did not say the anchor picks the change up from the "+
			"roster file:\n%s", res.Stderr)
	}

	// ① The roster file: the member is gone from it.
	m4WaitFor(t, "the roster file lost the revoked member", 10*time.Second, func() bool {
		m, err := identity.LoadMembers(filepath.Join(a.dir, identity.MembersFileName))
		if err != nil {
			return false
		}
		return !m.Contains(devA)
	})
	if m, err := identity.LoadMembers(filepath.Join(a.dir, identity.MembersFileName)); err == nil && m.Contains(devA) {
		t.Fatalf("the roster file still holds the revoked member %s", devA)
	}

	// ② The anchor's own view: the member is no longer online.
	start := time.Now()
	m4WaitFor(t, "the anchor's view stopped showing the revoked member online",
		30*time.Second, func() bool { return !m4AnchorOnline(a, devA) })
	t.Logf("the anchor's view converged to not-online in %s", time.Since(start))

	// ③ The in-flight exchange: dead before its natural end, with a
	// PARTIAL count — "stopped after N/M packets" with N ≥ 1 proves the
	// session was established and then destroyed (a refused dial never
	// starts an exchange, and a surviving session never stops early).
	select {
	case <-long.done:
		exitCode := long.exitCode()
		if exitCode == 0 {
			t.Fatalf("the revoked member's in-flight direct exchange ran to its natural "+
				"end (exit %d): the revocation did not tear the session down.\n"+
				"stdout:\n%s\nstderr:\n%s", exitCode, long.stdout.String(), long.stderr.String())
		}
		out := long.stderr.String()
		i := strings.Index(out, "stopped after ")
		if i < 0 {
			t.Fatalf("the exchange died without the product saying how far it got — "+
				"the operator cannot tell a teardown from a refused dial.\nstderr:\n%s", out)
		}
		n := -1
		if rest := out[i+len("stopped after "):]; len(rest) > 0 {
			if j := strings.Index(rest, "/"); j > 0 {
				n, _ = strconv.Atoi(rest[:j])
			}
		}
		if n < 1 {
			t.Fatalf("the exchange stopped after %d packets: it never established, so "+
				"this run proves a refused dial, not a teardown.\nstderr:\n%s", n, out)
		}
		t.Logf("the established direct session died after %d of 1000 packets, %s after the revoke",
			n, time.Since(start))
	case <-time.After(c1ChainBudget):
		t.Fatalf("the revoked member's in-flight direct exchange was still running %s "+
			"after `cred revoke`: the chain (command → roster file → hot reload → teardown) "+
			"never fired.\nstdout so far:\n%s", c1ChainBudget, long.stdout.String())
	}
}

// ---------------------------------------------------------------------------
// C8: THE RATE CAP MUST HAVE AN OBSERVABLE EFFECT.
// ---------------------------------------------------------------------------

// chainRateCap is the anchor's forwarding cap for the C8 test: 512 KiB/s
// — one per cent of the 50 MiB/s default, and comfortably above one
// relay record (1 MiB records are paced two seconds apart at this cap,
// which keeps the flow's idle gaps inside the trunk's ten-second idle
// grace — a cap that small would starve the flow into a teardown and
// measure the idle watch instead of the quota).
const chainRateCap = 512 << 10

// TestTheRateQuotaFlagThrottlesTheAnchorsTrunk pins C8's rate half at
// the RUNTIME.
//
// The acceptance cell says: `--relay-max-streams` /
// `--relay-max-bytes-per-sec` 生效；超限报 `quota exceeded`. The stream
// half was pinned (TestTheRelayQuotaFlagsConstrainTheAnchorsTrunk); the
// rate half had only a flag-parsing test.
//
// ★ THE JUDGEMENT, AND WHY IT IS BEHAVIOURAL, NOT A CLOCK.
//
// The rate quota is a THROTTLE, not a kill switch (the bucket paces
// records; the old "tear the flow down at the cap" behaviour is the
// regression the bucket replaced). So "the flag works" has two
// behavioural halves, and neither needs a wall-clock threshold:
//
//  1. SATURATION: while one transfer runs at the tiny cap, the node's
//     forwarding budget is spent — and a NEW relay through the same
//     anchor is REFUSED with the quota class (`quota exceeded`, naming
//     the rate quota). A refusal can only happen when the bucket the
//     flag sized has actually been drained, so this proves the flag
//     reached the trunk. The wait is bounded; the refusal itself is the
//     assertion.
//  2. THROTTLE, NOT KILL: the capped transfer still COMPLETES, byte for
//     byte. A cap that killed the flow would fail this half.
//
// ★ THE MUTATION THAT MAKES THIS RED.
//
// In internal/cli/discovery.go, hard-wire the trunk quota's
// MaxBytesPerSec to 0 (the 50 MiB/s default) instead of
// *relayMaxBytesPerSec. The flag still parses, a bad value is still a
// usage error — and 6 MiB never drain a 50 MiB/s bucket, so nothing is
// refused and this test goes red at the saturation half.
func TestChainTheRateQuotaFlagThrottlesTheAnchorsTrunk(t *testing.T) {
	f := chainNewRelayFixtureWithRate(t, chainRateCap)

	// The transfer that drains the bucket: six records' worth of bytes
	// through the relay at 512 KiB/s. The sender runs as the REAL
	// command; the receiver is the pure-outbound peer's trunk join.
	payload := make([]byte, 6<<20)
	for i := range payload {
		payload[i] = byte(i * 13 % 249)
	}
	name := "c8-paced.bin"
	src := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(src, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	wantDigest := chainDigestOf(payload)

	live := newLiveStderr(t)
	sendStart := time.Now()
	sendDone := make(chan error, 1)
	go func() {
		sendDone <- runSendTo([]string{
			"--state", f.requesterDir,
			"--device-passphrase", f.pass,
			"--file", src,
			f.peerDev.String(),
		})
	}()

	// ① SATURATION: while the cap paces the transfer, a new relay through
	// the anchor is refused with the quota class. Polled, because the
	// refusal window opens and closes with the bucket's refill; the
	// budget bounds the wait, and the refusal is the assertion.
	deadline := time.Now().Add(35 * time.Second)
	var quotaErr error
	for time.Now().Before(deadline) {
		err := runMeshPing([]string{
			"--state", f.requesterDir,
			"--device-passphrase", f.pass,
			"--count", "1", "--interval", "150ms", "--timeout", "20s",
			f.peerDev.String(),
		})
		if err != nil && errors.Is(err, mesh.ErrQuota) {
			quotaErr = err
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if quotaErr == nil {
		t.Fatalf("no relay was refused while the anchor forwarded at a %d B/s cap: "+
			"the --relay-max-bytes-per-sec flag has no effect on the trunk's bucket",
			chainRateCap)
	}
	if !strings.Contains(quotaErr.Error(), "quota exceeded") {
		t.Fatalf("the refusal does not carry the `quota exceeded` wording the cell "+
			"names: %v", quotaErr)
	}
	// The refusal must name the FORWARDING BUDGET (the rate), not the
	// stream count — the two dimensions refuse with different words, and
	// only one of them is this cell's missing half. The trunk has two
	// rate-refusal sites (the admission check and the requester's own
	// pre-check); both name the budget.
	msg := quotaErr.Error()
	rateNamed := strings.Contains(msg, "forwarding budget") || strings.Contains(msg, "rate quota")
	streamWording := strings.Contains(msg, "as many relays") || strings.Contains(msg, "already carrying")
	if !rateNamed || streamWording {
		t.Fatalf("the refusal does not name the RATE quota (an operator cannot tell "+
			"it from the stream quota): %v", quotaErr)
	}

	// ② THROTTLE, NOT KILL: the capped transfer completes, byte for byte.
	// The budget bounds the wait; the completion and the digest are the
	// assertions. The elapsed time is logged, never judged.
	select {
	case err := <-sendDone:
		if err != nil {
			t.Fatalf("the capped transfer FAILED instead of being throttled: the rate "+
				"quota is a rate, not a file-size limit.\ncaptured:\n%s", live.String())
		}
	case <-time.After(120 * time.Second):
		t.Fatalf("the capped transfer never completed within %s: the rate quota must "+
			"throttle, not stall forever.\ncaptured:\n%s", 120*time.Second, live.String())
	}
	t.Logf("the %d-byte transfer completed under a %d B/s cap in %s",
		len(payload), chainRateCap, time.Since(sendStart))
	out := live.waitFor(t, "receiver verified", 10*time.Second)
	if out == "" {
		t.Fatalf("the capped transfer completed without reporting the receiver's "+
			"verification:\n%s", live.String())
	}
	if got := chainSenderDigest(out); got != wantDigest {
		t.Fatalf("the sender's digest %s is not the digest of the bytes that were "+
			"sent (%s)", got, wantDigest)
	}
	if !waitForInboxFile(t, f.peerDir, name, payload, 30*time.Second) {
		t.Fatalf("the throttled file did not land in the receiver's inbox byte-for-byte "+
			"(inbox: %v)", listInbox(t, f.peerDir))
	}
}
