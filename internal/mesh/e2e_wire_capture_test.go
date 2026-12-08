// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package mesh

// THE E4 WIRE GUARD: a real packet capture of the relay trunk's data
// path.
//
// WHAT THE CRITERION ASKS (docs/design/M4-ACCEPTANCE.md §2.5, row E4):
//
//	tcpdump 抓包，明文出现 0 次；正向对照（不加密时能抓到）
//
// Two halves, and the second one is the half that was never done:
//
//   - The NEGATIVE half: the plaintext must appear ZERO times in the
//     capture of a real relay.
//   - The POSITIVE half: the same capture apparatus, on the same
//     topology, must SEE the plaintext when the plaintext is there.
//
// THE POSITIVE CONTROL IS THE POINT. A capture that finds nothing proves
// nothing unless the apparatus is shown to be able to find something. A
// guard that only ever says "0 plaintexts found" is indistinguishable
// from a guard whose capture file is empty, whose filter matches no
// packets, or whose interface was the wrong one. So the guard also
// asserts NON-VACUITY: the ports it expected the traffic on must be
// visible in the capture.
//
// ★★ THE DECISIVE ARCHITECTURAL FACT, AND WHY THE GUARD RUNS THE RELAY
// TWICE, OVER TWO CARRIERS.
//
// The end-to-end seal lives in the RELAY FRAME (internal/mesh/relaytrunk.go,
// sealAndWriteRelayDataAs) and the relay frame rides on QUIC/TLS
// (internal/mesh/direct.go: deviceTLS and quic.Listen). So the layer stack
// on the wire is:
//
//	business plaintext
//	  → E2E seal (AES-GCM)         ← relaytrunk.go: sealAndWriteRelayDataAs
//	  → relay frame
//	  → QUIC stream
//	  → TLS 1.3                    ← direct.go: deviceTLS
//	  → UDP
//	  → NIC
//
// THE SEAL IS ABOVE TLS. So on the shipped path the wire carries TLS
// ciphertext no matter what the seal does: "turn the end-to-end
// encryption off and you will see the plaintext on the wire" is
// ARCHITECTURALLY UNREACHABLE. A NIC capture on the shipped path
// therefore proves that TLS works, and says NOTHING about the
// end-to-end layer.
//
// WHICH IS WHY THE GUARD RUNS THE RELAY TWICE, OVER TWO CARRIERS:
//
//	ARM A — the SHIPPED carrier (real QUIC/TLS): the marker must NOT
//	        appear in the capture. This is the criterion's literal
//	        wording, on the real product path.
//
//	ARM B — a CLEARTEXT carrier (plain TCP, no TLS), same relay
//	        protocol, same relay frames, same REAL end-to-end seal: the
//	        marker must STILL not appear. Here nothing is below the seal
//	        but the seal itself, so the marker being absent is
//	        attributable to the END-TO-END LAYER, not to TLS.
//
//	ARM C — the same CLEARTEXT carrier with the seal NEUTRALIZED: the
//	        marker MUST appear. This is the positive control: the same
//	        apparatus, the same interface, the same capture file — and
//	        it does see plaintext when plaintext is on the wire.
//
// Arm C is the positive control in its strongest form: it is the
// PRODUCT'S OWN relay stack (OpenRelay, RelayTrunk, ServeRelayTarget,
// the relay frame format) with exactly one layer removed, so the
// plaintext that appears is the business payload of a real relayed
// session, in the product's own record framing, over a real socket.
//
// ★ WHAT THIS DOES AND DOES NOT REPRESENT. It is a real NIC-level
// capture (a real tcpdump, a real libpcap file, a real reassembly) of
// the real product's bytes — but on LOOPBACK, in ONE process, on ONE
// host. It is NOT a capture of a relay crossing a physical network
// between two machines, and a loopback capture is NOT a substitute for
// the authorized-host capture the criterion's own wording asks for
// ("网卡抓包权限", "需网主授权"). What it does establish is that the
// capture apparatus, the marker search and the non-vacuity checks work,
// and that the end-to-end layer — not TLS — is what keeps the business
// payload out of the clear.
//
// THE MUTATION EXPERIMENT. The guard is only worth something if it goes
// RED when the product is broken. The mutation is in the PRODUCT source:
// internal/mesh/session.go's Seal and Open are turned into a
// pass-through, which removes the end-to-end encryption while leaving
// the nonce framing — and so the whole protocol — working. Under that
// mutation Arm B's marker appears on the cleartext carrier and the guard
// MUST fail. The mutation is done in a scratch copy of the tree, never in
// the repository, and is reverted after the experiment.

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
	"github.com/muzimu217/container-mesh/internal/wire"
)

// ---------------------------------------------------------------------------
// THE MARKER.
//
// A marker is a high-entropy ASCII string that appears NOWHERE else in
// the product or in the test suite. If the capture contains it, the
// business plaintext crossed the captured interface.
//
// It is ASCII on purpose: the search is a byte search, so the marker
// works for TCP and UDP alike, and a human reading the pcap with
// tcpdump can SEE it in the hex dump.
//
// The marker is unique per test run, so two runs cannot be confused and
// a stale capture file cannot satisfy a later run.
const wireMarkerPrefix = "CMESH-E4-PLAINTEXT-CANARY-"

// wireMarker builds the marker for this run.
func wireMarker() string {
	return fmt.Sprintf("%s%d-%d", wireMarkerPrefix, os.Getpid(), time.Now().UnixNano())
}

// ---------------------------------------------------------------------------
// THE CAPTURE DEVICE.
//
// An external tcpdump, started before the traffic and stopped after it,
// writing a libpcap file that this test reads back.
//
// WHY AN EXTERNAL PROCESS AND NOT A GO PACKET SOCKET. Because the
// criterion says "tcpdump 抓包". The evidence should be the evidence the
// criterion names: a real tcpdump's own file, read back by a real
// decoder. A Go AF_PACKET socket would be a different tool producing a
// different artifact.
//
// tcpdump is run with -U (packet-buffered writes), so the file is
// readable the moment tcpdump is stopped, and with a snaplen of 0 (no
// truncation) — a truncated segment could hide a plaintext that
// straddled the truncation point, and the guard's negative half would
// then be a false negative.
type wireCapture struct {
	// path is the capture file.
	path string
	// cmd is the tcpdump process.
	cmd *exec.Cmd
	// out collects tcpdump's stderr, which carries the "N packets
	// captured" summary the criterion's evidence wants.
	out *strings.Builder
	mu  sync.Mutex
	// done is closed when the stderr reader has finished.
	done chan struct{}
	// stopped guards against a double stop.
	stopped bool
}

// wireCaptureIface is the interface the capture watches.
//
// The whole test runs on loopback, so the loopback interface is where
// every byte of the relay crossed. It is overridable so the same guard
// can be pointed at a real NIC on a host that has one.
func wireCaptureIface() string {
	if iface := os.Getenv("CMESH_WIRE_CAPTURE_IFACE"); iface != "" {
		return iface
	}
	return "lo"
}

// wireCaptureStart starts tcpdump on the given interface.
//
// It SKIPS when the capture cannot run — no tcpdump, no permission to
// open the capture device, or a platform this guard does not decode. A
// guard that skips must say so loudly: a silently skipped guard is a
// guard nobody trusts, and the E4 ledger's rule for that is
// "未验 — 缺环境", never a silent pass.
func wireCaptureStart(t *testing.T, iface string) *wireCapture {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skipf("the E4 wire guard decodes Linux loopback captures only; on %s it has no capture to take", runtime.GOOS)
	}
	tcpdump, err := exec.LookPath("tcpdump")
	if err != nil {
		t.Skipf("the E4 wire guard needs tcpdump on PATH to take a real capture: %v", err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "wire.pcap")
	c := &wireCapture{path: path, out: &strings.Builder{}, done: make(chan struct{})}
	// -U: flush each packet to the file (so the file is complete when
	// tcpdump stops). -s 0: no snaplen truncation. -n: no name
	// resolution (no DNS traffic of its own in the capture).
	cmd := exec.Command(tcpdump, "-i", iface, "-U", "-s", "0", "-n", "-w", path)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatalf("the capture's stderr pipe could not be opened: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Skipf("the E4 wire guard needs to run tcpdump on %s: %v", iface, err)
	}
	c.cmd = cmd
	go func() {
		defer close(c.done)
		buf := make([]byte, 4096)
		for {
			n, err := stderr.Read(buf)
			if n > 0 {
				c.mu.Lock()
				c.out.Write(buf[:n])
				c.mu.Unlock()
			}
			if err != nil {
				return
			}
		}
	}()
	// tcpdump prints its banner once it is listening. Waiting for it is
	// what makes the capture reliable: without the wait the first
	// packets can be missed, and a capture that missed the traffic would
	// report "no plaintext" for the wrong reason.
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		banner := c.out.String()
		c.mu.Unlock()
		if strings.Contains(banner, "listening on") {
			return c
		}
		select {
		case <-c.done:
			// tcpdump exited: it could not open the device.
			c.mu.Lock()
			why := c.out.String()
			c.mu.Unlock()
			_ = c.cmd.Process.Kill()
			_ = c.cmd.Wait()
			t.Skipf("the E4 wire guard could not capture on %s: %s", iface, strings.TrimSpace(why))
		case <-time.After(100 * time.Millisecond):
		}
	}
	c.mu.Lock()
	banner := c.out.String()
	c.mu.Unlock()
	t.Skipf("the E4 wire guard's tcpdump never reported that it was listening on %s: %s", iface, strings.TrimSpace(banner))
	return nil
}

// stop ends the capture and returns the capture file's path and tcpdump's
// own summary.
//
// ★ THE SETTLE WINDOW IS NOT COSMETIC. tcpdump reads packets from the
// kernel in a loop, and its SIGINT handler leaves that loop at once — so
// a SIGINT that arrives while the kernel buffer still holds the traffic
// loses it. The kernel counter ("N packets received by filter") goes up
// while the file stays empty, and the capture reports "0 packets
// captured" for a run that plainly had traffic.
//
// The window is what lets tcpdump drain the buffer and WRITE it (the
// file is packet-buffered, so every packet reaches the file as it is
// read). Without it the guard's negative half would be green for the
// wrong reason, and its positive control would be the only thing that
// noticed.
func (c *wireCapture) stop(t *testing.T) (string, string) {
	t.Helper()
	c.mu.Lock()
	if c.stopped {
		c.mu.Unlock()
		return c.path, c.out.String()
	}
	c.stopped = true
	c.mu.Unlock()
	// Let tcpdump drain the kernel buffer and write the packets out.
	time.Sleep(wireCaptureSettle)
	// SIGINT: tcpdump's own shutdown, so it flushes the file and prints
	// its packet summary.
	if c.cmd.Process != nil {
		_ = c.cmd.Process.Signal(os.Interrupt)
	}
	done := make(chan error, 1)
	go func() { done <- c.cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		_ = c.cmd.Process.Kill()
		<-done
	}
	<-c.done
	c.mu.Lock()
	summary := c.out.String()
	c.mu.Unlock()
	return c.path, summary
}

// wireCaptureSettle is how long the capture is left running after the
// traffic, so tcpdump drains the kernel buffer into the file.
//
// It is a floor, not a fixed wait for a fixed load: the guard checks
// afterwards that the capture really holds the traffic it expected (see
// the non-vacuity assertions), so a too-short window shows up as a
// failure rather than as a silent pass.
const wireCaptureSettle = 1500 * time.Millisecond

// ---------------------------------------------------------------------------
// THE CLEARTEXT CARRIER.
//
// A Session over a plain TCP connection.
//
// It exists because the seal has to be observable on the wire, and TLS
// hides everything below it. The Session interface is the product's own
// transport seam — "the transport is a detail the business code never
// names" (internal/mesh/session.go) — so the relay protocol, the relay
// frames, the trunk's splice and the end-to-end handshake all run over
// it unchanged.
//
// The half-close matters: the Session contract says Close() ends the
// SEND side only, and the relay's splice depends on it (a direction
// ends when its peer half-closed, and the far side may still answer).
type wireTCPSession struct {
	conn *net.TCPConn
}

func (s *wireTCPSession) Read(p []byte) (int, error)  { return s.conn.Read(p) }
func (s *wireTCPSession) Write(p []byte) (int, error) { return s.conn.Write(p) }

// Close half-closes: a FIN on the send side, the read side stays open.
func (s *wireTCPSession) Close() error { return s.conn.CloseWrite() }

func (s *wireTCPSession) SetReadDeadline(t time.Time) error  { return s.conn.SetReadDeadline(t) }
func (s *wireTCPSession) SetWriteDeadline(t time.Time) error { return s.conn.SetWriteDeadline(t) }

// Abort ends the session on BOTH sides.
func (s *wireTCPSession) Abort() error { return s.conn.Close() }

// wireTCPDialer is the trunk's way to reach the target over the
// cleartext carrier.
//
// It is the product's own RelayJoiner seam (the interface the trunk
// uses to open a dedicated session to a joined member), with a cleartext
// TCP dial in place of the QUIC one.
type wireTCPDialer struct {
	addr string
}

// Open opens a dedicated cleartext session to the member.
func (d *wireTCPDialer) Open(ctx context.Context, id identity.DeviceID) (Session, error) {
	dialer := net.Dialer{}
	conn, err := dialer.DialContext(ctx, "tcp", d.addr)
	if err != nil {
		return nil, err
	}
	return &wireTCPSession{conn: conn.(*net.TCPConn)}, nil
}

// wireConnSet holds connections that must outlive the goroutine that
// accepted them.
//
// The relay's target session OWNS its connection until the relay ends:
// the trunk writes the OPEN record onto it, then splices the requester's
// records against it, and only then does the session close. A goroutine
// that closed the connection on its way out would cut the payload off
// before it was read — which is exactly what the first run of this
// guard did.
type wireConnSet struct {
	mu    sync.Mutex
	conns []net.Conn
}

func (s *wireConnSet) add(c net.Conn) {
	s.mu.Lock()
	s.conns = append(s.conns, c)
	s.mu.Unlock()
}

func (s *wireConnSet) closeAll() {
	s.mu.Lock()
	conns := s.conns
	s.conns = nil
	s.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
}

// wireIdentityAEAD is a cipher.AEAD that does not encrypt.
//
// It is the in-test equivalent of the mutation: the end-to-end layer
// becomes a pass-through while the nonce framing — and so the whole
// protocol — keeps working. Arm C uses it to put the business payload
// on the wire in the clear, which is what makes the capture's
// sensitivity observable.
type wireIdentityAEAD struct{}

func (wireIdentityAEAD) NonceSize() int { return 12 }
func (wireIdentityAEAD) Overhead() int  { return 0 }

func (wireIdentityAEAD) Seal(dst, nonce, plaintext, additionalData []byte) []byte {
	return append(append([]byte{}, dst...), plaintext...)
}

func (wireIdentityAEAD) Open(dst, nonce, ciphertext, additionalData []byte) ([]byte, error) {
	return append([]byte{}, ciphertext...), nil
}

// wireNeutralizeSeal turns the end-to-end session's AEADs into a
// pass-through.
//
// The session's mutex is taken because Seal and Open take it too, and
// the relay is live while this runs.
func wireNeutralizeSeal(sess Session) {
	switch s := sess.(type) {
	case *relaySession:
		s.e2e.mu.Lock()
		s.e2e.send = wireIdentityAEAD{}
		s.e2e.recv = wireIdentityAEAD{}
		s.e2e.mu.Unlock()
	case *relayTargetSession:
		s.e2e.mu.Lock()
		s.e2e.send = wireIdentityAEAD{}
		s.e2e.recv = wireIdentityAEAD{}
		s.e2e.mu.Unlock()
	}
}

// ---------------------------------------------------------------------------
// THE CLEAR-TEXT-CARRIER RELAY.
//
// The product's relay path over plain TCP: the real OpenRelay, the real
// RelayTrunk, the real relay frames, the real end-to-end handshake and
// the real seal — with the carrier's TLS replaced by cleartext TCP.
//
// It returns the local ports the relay used, so the guard can assert
// NON-VACUITY: the capture must hold traffic on those ports.
// ---------------------------------------------------------------------------

// wireCleartextRelay runs one relayed exchange over the cleartext
// carrier.
//
// When neutralizeSeal is true the end-to-end seal is replaced by the
// identity AEAD, so the business payload crosses the wire in the clear.
// That is Arm C, the positive control.
func wireCleartextRelay(t *testing.T, f *wireFixture, plaintext []byte, neutralizeSeal bool) (hubPort, bobPort uint16) {
	t.Helper()

	// bob: the target. It accepts the trunk's dedicated session and
	// serves the relayed session with the product's own target code.
	bobLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("the target's listener could not bind: %v", err)
	}
	t.Cleanup(func() { _ = bobLn.Close() })
	bobPort = uint16(bobLn.Addr().(*net.TCPAddr).Port)

	targetSessions := make(chan Session, 4)
	// The accepted connections outlive the goroutine that accepts them:
	// the target's session OWNS the connection until the relay ends, and
	// closing it here would cut the payload off before it was read.
	accepted := &wireConnSet{}
	t.Cleanup(accepted.closeAll)
	go func() {
		for {
			conn, err := bobLn.Accept()
			if err != nil {
				return
			}
			accepted.add(conn)
			go func() {
				sess := &wireTCPSession{conn: conn.(*net.TCPConn)}
				br := bufio.NewReader(sess)
				format, ferr := relayFormatOfSession(sess)
				if ferr != nil {
					return
				}
				// The trunk writes the OPEN record towards the target
				// first — the product's serveRelayedSession reads it
				// here too.
				open, oerr := readRelayRecordAs(br, format)
				if oerr != nil {
					return
				}
				if open.Type != uint8(wire.FrameMeshRelayOpen) {
					return
				}
				key, kerr := MemberListAdapter{List: f.members}.KeyFor(open.From)
				if kerr != nil {
					return
				}
				tsess, terr := ServeRelayTarget(sess, newFramedRecordReader(br, format), RelayTargetConfig{
					Device:       f.bob,
					Requester:    open.From,
					RequesterKey: key,
				})
				if terr != nil {
					return
				}
				if neutralizeSeal {
					wireNeutralizeSeal(tsess)
				}
				targetSessions <- tsess
			}()
		}
	}()

	// hub: the trunk. It serves the requester's leg and opens a
	// dedicated session to the target.
	joiners := NewJoinerTable()
	trunk, err := NewRelayTrunk(RelayTrunkConfig{
		Self:    f.hub.ID(),
		Members: MemberListAdapter{List: f.members},
		Enabled: true,
		Joiners: joiners,
	})
	if err != nil {
		t.Fatal(err)
	}
	hubLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("the trunk's listener could not bind: %v", err)
	}
	t.Cleanup(func() { _ = hubLn.Close() })
	hubPort = uint16(hubLn.Addr().(*net.TCPAddr).Port)

	joiner := &wireTCPDialer{addr: bobLn.Addr().String()}
	go func() {
		for {
			conn, err := hubLn.Accept()
			if err != nil {
				return
			}
			accepted.add(conn)
			go func() {
				// The trunk OWNS both legs of the flow it splices and
				// closes them when the flow ends, so this goroutine must
				// not close the connection itself.
				_ = trunk.ServeRequester(context.Background(), &wireTCPSession{conn: conn.(*net.TCPConn)}, joiner)
			}()
		}
	}()

	// alice: the requester. It is the product's own OpenRelay.
	openCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	sess, err := OpenRelay(openCtx, RelayRequesterConfig{
		Device:    f.alice,
		Resolver:  MemberListAdapter{List: f.members},
		Target:    f.bob.ID(),
		Kind:      KindPing,
		TargetKey: f.bob.PublicKey(),
		Relay:     f.hub.ID(),
		Dial: func(ctx context.Context, relay identity.DeviceID, endpoints []string) (Session, error) {
			d := net.Dialer{}
			conn, derr := d.DialContext(ctx, "tcp", hubLn.Addr().String())
			if derr != nil {
				return nil, derr
			}
			return &wireTCPSession{conn: conn.(*net.TCPConn)}, nil
		},
	})
	if err != nil {
		t.Fatalf("the relayed session could not be opened over the cleartext carrier: %v", err)
	}
	defer sess.Close()
	if neutralizeSeal {
		wireNeutralizeSeal(sess)
	}

	var targetSess Session
	select {
	case targetSess = <-targetSessions:
	case <-time.After(relayHandshakeWait):
		t.Fatal("the target never received the relayed session")
	}

	if _, err := sess.Write(plaintext); err != nil {
		t.Fatalf("the payload could not be written through the relay: %v", err)
	}
	buf := make([]byte, len(plaintext))
	_ = targetSess.SetReadDeadline(time.Now().Add(20 * time.Second))
	n, err := targetSess.Read(buf)
	if err != nil {
		t.Fatalf("the target could not read the relayed payload: %v", err)
	}
	if string(buf[:n]) != string(plaintext) {
		t.Fatalf("the target read %q, want %q", buf[:n], plaintext)
	}
	return hubPort, bobPort
}

// ---------------------------------------------------------------------------
// THE SHIPPED-CARRIER RELAY.
//
// The product's real path: a real relay listener, a real QUIC/TLS
// connection, a real joined target, a real end-to-end handshake. This is
// Arm A, the criterion's literal wording.
//
// It reuses the relay listener fixture that already exists in this
// package (relaytrunk_listener_test.go), so the shipped path under test
// is the shipped path — not a reconstruction of it.
// ---------------------------------------------------------------------------

// wireShippedRelay runs one relayed exchange over the shipped carrier.
//
// When neutralizeSeal is true the end-to-end seal on BOTH ends of the
// relayed session is replaced by the identity AEAD after the session is
// established (the same seam the cleartext guard uses), so the business
// payload rides the relay frames in the clear — under TLS, but not under
// the seal. The E4 stripping guard's positive control uses that: it takes
// the TLS layer off with the real handshake keys and expects the payload
// to be there. The relay path itself — dial, join, open, splice — is
// untouched either way.
//
// It returns the hub's UDP port, so the guard can assert that the
// capture really held the relay's QUIC traffic.
func wireShippedRelay(t *testing.T, f *wireFixture, plaintext []byte, neutralizeSeal bool) uint16 {
	t.Helper()

	_, joiners, hubAddr := wireStartTrunk(t, f)

	targetSessions := make(chan Session, 4)
	dialJoinUntilJoined(t, 60*time.Second, func() bool { return joiners.Count() > 0 }, RelayJoinConfig{
		Device:    f.bob,
		Resolver:  MemberListAdapter{List: f.members},
		Trunk:     f.hub.ID(),
		Endpoints: []string{hubAddr},
		OnSession: func(sess Session, requester identity.DeviceID, kind string) error {
			targetSessions <- sess
			// The handler must NOT read the session: the test owns it
			// from here on, and the handler reading it would eat the
			// payload the guard is looking for.
			return nil
		},
	})

	openCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	sess, err := OpenRelay(openCtx, RelayRequesterConfig{
		Device:    f.alice,
		Resolver:  MemberListAdapter{List: f.members},
		Target:    f.bob.ID(),
		Kind:      KindPing,
		TargetKey: f.bob.PublicKey(),
		Relay:     f.hub.ID(),
		Dial: func(ctx context.Context, relay identity.DeviceID, endpoints []string) (Session, error) {
			link, err := DialRelaySession(ctx, f.alice, MemberListAdapter{List: f.members}, relay, []string{hubAddr})
			if err != nil {
				return nil, err
			}
			return link.Session(), nil
		},
	})
	if err != nil {
		t.Fatalf("the relayed session could not be opened: %v", err)
	}
	defer sess.Close()

	var targetSess Session
	select {
	case targetSess = <-targetSessions:
	case <-time.After(relayHandshakeWait):
		t.Fatal("the target never received the relayed session")
	}
	if targetSess == nil {
		t.Fatal("the target received a nil session")
	}
	if neutralizeSeal {
		wireNeutralizeSeal(sess)
		wireNeutralizeSeal(targetSess)
	}

	if _, err := sess.Write(plaintext); err != nil {
		t.Fatalf("the payload could not be written through the relay: %v", err)
	}
	buf := make([]byte, len(plaintext))
	_ = targetSess.SetReadDeadline(time.Now().Add(20 * time.Second))
	n, err := targetSess.Read(buf)
	if err != nil {
		t.Fatalf("the target could not read the relayed payload: %v", err)
	}
	if string(buf[:n]) != string(plaintext) {
		t.Fatalf("the target read %q, want %q", buf[:n], plaintext)
	}

	_, portStr, err := net.SplitHostPort(hubAddr)
	if err != nil {
		t.Fatalf("the hub's address %q could not be split: %v", hubAddr, err)
	}
	var port uint16
	if _, err := fmt.Sscanf(portStr, "%d", &port); err != nil {
		t.Fatalf("the hub's port %q could not be parsed: %v", portStr, err)
	}
	return port
}

// ---------------------------------------------------------------------------
// THE FIXTURE.
// ---------------------------------------------------------------------------

// wireFixture is the three-node mesh the guard runs the relay on.
type wireFixture struct {
	acc     *identity.Account
	members *identity.MemberList
	hub     *identity.Device // the trunk
	alice   *identity.Device // the requester
	bob     *identity.Device // the target
}

// newWireFixture builds the three devices and the member view.
func newWireFixture(t testing.TB) *wireFixture {
	t.Helper()
	acc, err := identity.GenerateAccount()
	if err != nil {
		t.Fatal(err)
	}
	f := &wireFixture{acc: acc, members: identity.NewMemberList(acc.ID())}
	for _, slot := range []struct {
		dev **identity.Device
	}{
		{&f.hub}, {&f.alice}, {&f.bob},
	} {
		dev, err := identity.Generate()
		if err != nil {
			t.Fatal(err)
		}
		cert, err := acc.IssueCert(dev, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.members.Add(*cert); err != nil {
			t.Fatal(err)
		}
		*slot.dev = dev
	}
	return f
}

// wireStartTrunk starts the relay trunk's QUIC listener on loopback.
//
// It returns the trunk, the joiners table and the hub's address.
func wireStartTrunk(t *testing.T, f *wireFixture) (*RelayTrunk, *JoinerTable, string) {
	t.Helper()
	joiners := NewJoinerTable()
	trunk, err := NewRelayTrunk(RelayTrunkConfig{
		Self:    f.hub.ID(),
		Members: MemberListAdapter{List: f.members},
		Enabled: true,
		Joiners: joiners,
	})
	if err != nil {
		t.Fatal(err)
	}
	listener, err := NewRelayListener(context.Background(), RelayListenerConfig{
		Device:  f.hub,
		Members: MemberListAdapter{List: f.members},
		Addrs:   []string{"127.0.0.1:0"},
		Trunk:   trunk,
		Joiners: joiners,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(listener.Close)
	return trunk, joiners, listener.BoundAddrs()[0]
}

// ---------------------------------------------------------------------------
// THE GUARD.
//
// One capture, three arms, one verdict.
//
// The arms share the capture file, the interface, the marker search and
// the non-vacuity checks — so the positive control is a control of the
// negative arms and not a separate experiment.
// ---------------------------------------------------------------------------

// TestWireCaptureFindsNoPlaintextOnTheRelayDataPath is the E4 guard.
//
// ARM A (the shipped QUIC/TLS carrier): the marker must NOT appear.
//
// ARM B (a cleartext TCP carrier, the REAL end-to-end seal): the marker
// must STILL not appear — here the seal is the only thing between the
// business payload and the wire.
//
// ARM C (the same cleartext carrier with the seal neutralized): the
// marker MUST appear. This is the positive control: it proves the
// capture really can see the business plaintext of a real relayed
// session, so Arms A and B are measuring something.
func TestWireCaptureFindsNoPlaintextOnTheRelayDataPath(t *testing.T) {
	iface := wireCaptureIface()

	marker := wireMarker()
	shippedMarker := []byte(marker + "-ARM-A-SHIPPED-QUIC")
	sealedMarker := []byte(marker + "-ARM-B-CLEARTEXT-SEALED")
	plainMarker := []byte(marker + "-ARM-C-CLEARTEXT-UNSEALED")

	// The capture is started BEFORE the traffic and stopped AFTER it, so
	// every byte of every arm is inside the capture.
	capture := wireCaptureStart(t, iface)

	// ARM A — the shipped path.
	shippedFixture := newWireFixture(t)
	shippedPort := wireShippedRelay(t, shippedFixture, shippedMarker, false)

	// ARM B — the same relay protocol over a cleartext carrier, with the
	// product's real end-to-end seal.
	sealedFixture := newWireFixture(t)
	sealedHubPort, sealedBobPort := wireCleartextRelay(t, sealedFixture, sealedMarker, false)

	// ARM C — the same thing with the seal neutralized: the positive
	// control.
	plainFixture := newWireFixture(t)
	plainHubPort, plainBobPort := wireCleartextRelay(t, plainFixture, plainMarker, true)

	path, summary := capture.stop(t)
	p, err := wireReadPcap(path)
	if err != nil {
		t.Fatalf("the capture file could not be read: %v", err)
	}
	// The capture file is COPIED out of the test's temporary directory,
	// so the artifact survives the test and can be checked by something
	// that is not this guard — a different reader, a human with
	// tcpdump. A capture nobody else can open is not evidence.
	//
	// CMESH_E4_ARTIFACT_DIR says where to put it; the default is the
	// system temp directory. In a container it is how the capture gets
	// out for the operator to inspect.
	kept := filepath.Join(wireArtifactDir(), fmt.Sprintf("cmesh-e4-wire-%d.pcap", os.Getpid()))
	if data, rerr := os.ReadFile(path); rerr == nil {
		if werr := os.WriteFile(kept, data, 0o644); werr == nil {
			t.Logf("the capture file was kept at %s", kept)
		}
	}
	t.Logf("the capture file: %s (%d bytes), %d packets", path, wireFileSize(path), len(p.packets))
	t.Logf("tcpdump said: %s", strings.TrimSpace(summary))

	if len(p.packets) == 0 {
		// The capture RAN (tcpdump printed its banner and reported the
		// packets the kernel handed it), so an empty file is a FAILED
		// capture, not a missing environment. Reporting it as a skip
		// would be the worst of both: the ledger would say "未验"
		// when the truth is "the apparatus broke".
		t.Fatalf("the capture on %s holds no packets at all, so it proves nothing (tcpdump said: %s). "+
			"The capture ran, so this is a failure of the capture, not a missing environment.",
			iface, strings.TrimSpace(summary))
	}

	// NON-VACUITY: the capture must hold the traffic of every arm. A
	// capture of the wrong interface, or one that started too late,
	// holds nothing and would report "not found" for everything.
	if n := p.udpPortCount(shippedPort); n == 0 {
		t.Fatalf("the capture holds no UDP traffic on the shipped relay's port %d: the capture was not on the "+
			"data path, so Arm A's verdict below would be vacuous", shippedPort)
	}
	if n := p.tcpPortCount(sealedHubPort); n == 0 {
		t.Fatalf("the capture holds no TCP traffic on the cleartext relay's port %d: the capture was not on the "+
			"data path, so Arm B's verdict below would be vacuous", sealedHubPort)
	}
	if n := p.tcpPortCount(plainHubPort); n == 0 {
		t.Fatalf("the capture holds no TCP traffic on the positive control's port %d: the capture was not on the "+
			"data path, so Arm C's verdict below would be vacuous", plainHubPort)
	}
	t.Logf("non-vacuity: the capture holds %d UDP packets on the shipped port %d, %d TCP packets on the "+
		"sealed relay's port %d (bob %d), and %d TCP packets on the unsealed relay's port %d (bob %d)",
		p.udpPortCount(shippedPort), shippedPort,
		p.tcpPortCount(sealedHubPort), sealedHubPort, p.tcpPortCount(sealedBobPort),
		p.tcpPortCount(plainHubPort), plainHubPort, p.tcpPortCount(plainBobPort))

	// ARM A — the shipped path.
	if where, found := p.find(shippedMarker); found {
		t.Fatalf("ARM A: THE PLAINTEXT WAS ON THE WIRE: the marker %q appeared in %s. The shipped relay path "+
			"put business plaintext on the captured interface (%s).", shippedMarker, where, path)
	}
	t.Logf("ARM A (the shipped QUIC/TLS path): the marker %q appeared 0 times", shippedMarker)

	// ARM B — the cleartext carrier with the real seal.
	if where, found := p.find(sealedMarker); found {
		t.Fatalf("ARM B: THE PLAINTEXT WAS ON THE WIRE: the marker %q appeared in %s. With no TLS under it, "+
			"the end-to-end seal is the only thing between the business payload and the wire — and it did not "+
			"hold (%s).", sealedMarker, where, path)
	}
	t.Logf("ARM B (the cleartext carrier, the real end-to-end seal): the marker %q appeared 0 times", sealedMarker)

	// ARM C — the positive control.
	where, found := p.find(plainMarker)
	if !found {
		t.Fatalf("ARM C: THE POSITIVE CONTROL FAILED: the marker %q was NOT found in the capture (%s, %d packets). "+
			"The capture cannot see the business plaintext of a real relayed session, so the verdicts above "+
			"prove nothing. tcpdump said: %s", plainMarker, path, len(p.packets), strings.TrimSpace(summary))
	}
	t.Logf("ARM C (the positive control): the marker %q WAS found in %s — the capture does see the business "+
		"plaintext when it is on the wire", plainMarker, where)
}

// wireArtifactDir is where the capture file is kept for inspection.
//
// CMESH_E4_ARTIFACT_DIR points it at a mountable directory (a container
// volume), so the pcap can be read by something other than this guard.
func wireArtifactDir() string {
	if dir := os.Getenv("CMESH_E4_ARTIFACT_DIR"); dir != "" {
		return dir
	}
	return os.TempDir()
}

// wireFileSize reports a file's size, for the evidence line.
func wireFileSize(path string) int64 {
	st, err := os.Stat(path)
	if err != nil {
		return -1
	}
	return st.Size()
}
