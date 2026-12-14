// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package mesh

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"fmt"
	"net"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quic-go/quic-go"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// TestTLSResumptionWouldBypassTheIdentityPin — the M5-17 probe-count
// measurement, kept as a permanent record (the paving half of M5-17; the
// cross-network half waits for M5-16).
//
// deviceTLS deliberately keeps every resumption surface off, and the
// tripwire TestProductionTLSKeepsSessionResumptionOff pins that. THIS test
// measures what a handshake consults when the surfaces are switched ON,
// in three arms:
//
//	product arm  — QUIC, server requires a client certificate, real pins
//	control arm  — QUIC, same rig with chain requirements dropped
//	tcp control  — plain TLS over TCP, chain-free (does this Go resume at all)
//
// Measured gates this record stands on (go1.27.2, read from the stdlib
// source, handshake_client.go / handshake_server_tls13.go):
//   - the CLIENT consults its cache only when its own
//     SessionTicketsDisabled is false AND a ClientSessionCache is set;
//   - the SERVER sends no tickets in the first flight when it requests a
//     client certificate (the product shape);
//   - under QUIC, the Go TLS layer never auto-issues tickets —
//     quic-go's 0-RTT machinery calls QUICConn.SendSessionTicket itself.
//
// Counters sit behind atomics: handshake goroutines write while the test
// reads (the relay log capture raced in its first version for the same
// reason).
type resumeProbe struct {
	getCertCalls atomic.Int32 // server: GetCertificate invocations
	serverPins   atomic.Int32 // server: VerifyConnection invocations
	clientPins   atomic.Int32 // client: VerifyConnection invocations
}

func TestTLSResumptionWouldBypassTheIdentityPin(t *testing.T) {
	t.Run("product arm: client certificate required", func(t *testing.T) {
		dial2Err, getCert, cliPin, srvPin := runResumeArm(t, tls.RequireAnyClientCert, false)
		if dial2Err != nil {
			t.Fatalf("MEASURED: the second dial was rejected (err=%v) while GetCertificate=%d clientPin=%d serverPin=%d — record the rejection reason before trusting this arm", dial2Err, getCert, cliPin, srvPin)
		}
		// The measured stack contract: dial 2 resumed (GetCertificate was
		// not re-consulted) while BOTH identity pins re-fired and passed.
		// The pins can only pass a resumed handshake through the session's
		// stored chain — deviceTLS's shell rejects an empty one — so
		// "dial 2 usable + pins counted twice" is itself the proof that
		// VerifyConnection re-validated the peer identity on resumption.
		if getCert != 1 || cliPin != 2 || srvPin != 2 {
			t.Fatalf("MEASURED: the resumed dial did not match the recorded stack contract (GetCertificate=%d clientPin=%d serverPin=%d) — the stack moved; re-run the probe and re-record before trusting this arm", getCert, cliPin, srvPin)
		}
		t.Logf("MEASURED (product arm): the second dial RESUMED — GetCertificate was never re-consulted (count=%d), but BOTH identity pins re-fired (clientPin=%d serverPin=%d) over the session's stored chain and re-validated the peer. What resumption skips is per-hello SNI selection — that is the cross-network half waiting for M5-16, not a pin bypass", getCert, cliPin, srvPin)
	})

	t.Run("control arm: chain requirements dropped", func(t *testing.T) {
		dial2Err, getCert, cliPin, srvPin := runResumeArm(t, tls.NoClientCert, true)
		if dial2Err != nil {
			t.Fatalf("MEASURED: the chain-free control failed to dial twice (%v) — the rig never observed resumption under QUIC; re-check ticket delivery before trusting this record", dial2Err)
		}
		// Decisive: a resumed handshake completed WITHOUT a single
		// GetCertificate call. The stub pins counted twice too, which
		// corroborates that VerifyConnection itself runs on resumptions —
		// the chain-free stub just has nothing to reject.
		if getCert != 1 || cliPin != 2 || srvPin != 2 {
			t.Fatalf("MEASURED: the control arm did not match the recorded stack contract (GetCertificate=%d clientPin=%d serverPin=%d) — the stack moved; re-run the probe and re-record", getCert, cliPin, srvPin)
		}
		t.Logf("MEASURED (control arm): the resumed handshake completed WITHOUT a single GetCertificate call (count=%d clientPin=%d serverPin=%d) — per-hello certificate selection does not happen on resumption; the SNI invariant cannot live in GetCertificate alone", getCert, cliPin, srvPin)
	})

	t.Run("tcp control: plain TLS resumption", func(t *testing.T) {
		dial2Err, getCert, cliPin, srvPin := runResumeArmTCP(t)
		if dial2Err != nil {
			t.Fatalf("MEASURED: plain TLS failed the second dial (%v) — resumption mechanics did not run on go%s at all; re-run this probe on a stack that resumes before trusting it", dial2Err, runtime.Version())
		}
		if getCert != 1 || cliPin != 2 || srvPin != 2 {
			t.Fatalf("MEASURED: plain TLS did not match the recorded stack contract (GetCertificate=%d clientPin=%d serverPin=%d)", getCert, cliPin, srvPin)
		}
		t.Logf("MEASURED (tcp control): plain TLS resumed and skipped GetCertificate (count=%d clientPin=%d serverPin=%d) — the skip is a TLS-layer fact, not a quic-go artifact", getCert, cliPin, srvPin)
	})
}

// runResumeArm builds one two-dial QUIC measurement rig and returns the
// second dial's outcome plus the three counters. chainFreePins replaces
// both VerifyConnection callbacks with counting stubs so the control arm
// can actually complete a resumed handshake (the real product pins reject
// the empty peer chain a resumed handshake carries).
func runResumeArm(t *testing.T, clientAuth tls.ClientAuthType, chainFreePins bool) (dial2Err error, getCert, cliPin, srvPin int32) {
	t.Helper()
	probe := &resumeProbe{}
	srvCert, cliCert, srvPub, cliPub := probeIdentities(t)

	srvCfg, err := deviceTLS(&srvCert, func(_ identity.DeviceID, pub ed25519.PublicKey) error {
		probe.serverPins.Add(1)
		if !chainFreePins && !ed25519KeysEqual(pub, cliPub) {
			return errProbeKeyMismatch
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	srvCfg.ClientAuth = clientAuth
	if chainFreePins {
		// deviceTLS's VerifyConnection shell hard-rejects an empty peer
		// chain; the control arm must not inherit it (measured: with it,
		// the first chain-free control dial timed out while the client
		// waited on an aborted handshake). The stub keeps the COUNT.
		srvCfg.VerifyConnection = func(cs tls.ConnectionState) error {
			probe.serverPins.Add(1)
			return nil
		}
	}
	srvCfg.SessionTicketsDisabled = false // the measurement needs tickets ON
	srvCfg.GetCertificate = func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
		probe.getCertCalls.Add(1)
		return &srvCert, nil
	}

	cliCfg, err := deviceTLS(&cliCert, func(_ identity.DeviceID, pub ed25519.PublicKey) error {
		probe.clientPins.Add(1)
		if !chainFreePins && !ed25519KeysEqual(pub, srvPub) {
			return errProbeKeyMismatch
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if chainFreePins {
		cliCfg.VerifyConnection = func(cs tls.ConnectionState) error {
			probe.clientPins.Add(1)
			return nil
		}
	}
	// The client gate: loadSession bails when the CLIENT's own
	// SessionTicketsDisabled is set (handshake_client.go:359) — the first
	// version of this rig forgot that and measured nothing.
	cliCfg.SessionTicketsDisabled = false
	cliCfg.ClientSessionCache = tls.NewLRUClientSessionCache(8)

	udp, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := quic.Listen(udp, srvCfg, quicConfig())
	if err != nil {
		t.Fatal(err)
	}
	raddr := udp.LocalAddr().(*net.UDPAddr)

	// Accept loop: count every accepted connection and echo one byte per
	// accepted stream, so a dial that "completed" must also be a usable
	// link — the probe must not mistake a half-open handshake for a
	// resumed one.
	accepted := make(chan struct{}, 8)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for {
			conn, err := ln.Accept(ctx)
			if err != nil {
				return
			}
			accepted <- struct{}{}
			go func() {
				st, err := conn.AcceptStream(ctx)
				if err != nil {
					return
				}
				buf := make([]byte, 1)
				if n, err := st.Read(buf); err == nil && n == 1 {
					_, _ = st.Write(buf)
				}
			}()
		}
	}()

	dialOnce := func(tag string) error {
		cudp, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
		if err != nil {
			t.Fatal(err)
		}
		dctx, dcancel := context.WithTimeout(ctx, 10*time.Second)
		defer dcancel()
		// The M5-16 dialer puts the target identity into SNI; without an
		// SNI the Go server never consults GetCertificate (it falls back
		// to the fixed Certificates list) and the measurement would count
		// nothing. Clone keeps the SHARED ClientSessionCache pointer.
		dialCfg := cliCfg.Clone()
		dialCfg.ServerName = "m5-17-probe.test"
		conn, err := quic.Dial(dctx, cudp, raddr, dialCfg, quicConfig())
		if err != nil {
			_ = cudp.Close()
			return fmt.Errorf("%s: handshake: %w", tag, err)
		}
		select {
		case <-accepted:
		case <-time.After(5 * time.Second):
			_ = conn.CloseWithError(0, "")
			_ = cudp.Close()
			return fmt.Errorf("%s: the listener never accepted the connection", tag)
		}
		st, err := conn.OpenStreamSync(dctx)
		if err != nil {
			_ = conn.CloseWithError(0, "")
			_ = cudp.Close()
			return fmt.Errorf("%s: open stream: %w", tag, err)
		}
		if _, err := st.Write([]byte("x")); err != nil {
			_ = conn.CloseWithError(0, "")
			_ = cudp.Close()
			return fmt.Errorf("%s: write probe: %w", tag, err)
		}
		one := make([]byte, 1)
		if err := st.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
			return fmt.Errorf("%s: read deadline: %w", tag, err)
		}
		if n, err := st.Read(one); err != nil || n != 1 {
			_ = conn.CloseWithError(0, "")
			_ = cudp.Close()
			return fmt.Errorf("%s: echo probe: n=%d err=%v", tag, n, err)
		}
		// Hold the link briefly so any session ticket has time to land in
		// the client cache before this link closes.
		time.Sleep(300 * time.Millisecond)
		_ = conn.CloseWithError(0, "")
		_ = cudp.Close()
		return nil
	}

	if err := dialOnce("fresh dial 1"); err != nil {
		t.Fatal(err)
	}
	if got := probe.getCertCalls.Load(); got != 1 {
		t.Fatalf("rig sanity: a fresh handshake made %d GetCertificate calls, want 1", got)
	}
	if got := probe.clientPins.Load(); got != 1 {
		t.Fatalf("rig sanity: the client pin fired %d times on the fresh handshake, want 1", got)
	}
	if got := probe.serverPins.Load(); got != 1 {
		t.Fatalf("rig sanity: the server pin fired %d times on the fresh handshake, want 1", got)
	}

	dial2Err = dialOnce("dial 2 (same client session cache)")
	return dial2Err, probe.getCertCalls.Load(), probe.clientPins.Load(), probe.serverPins.Load()
}

// runResumeArmTCP is the base-line control on PLAIN TLS over TCP loopback:
// same product constructor, chain-free both sides, tickets and cache on.
// It proves the resumption mechanics themselves work on this Go, so the
// QUIC arms' outcome is not confounded with "this Go never resumes".
func runResumeArmTCP(t *testing.T) (dial2Err error, getCert, cliPin, srvPin int32) {
	t.Helper()
	probe := &resumeProbe{}
	srvCert, cliCert, srvPub, _ := probeIdentities(t)

	srvCfg, err := deviceTLS(&srvCert, func(_ identity.DeviceID, _ ed25519.PublicKey) error {
		probe.serverPins.Add(1)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// Chain-free server (deviceTLS's VerifyConnection shell would reject
	// the empty chain; measured on the QUIC control arm).
	srvCfg.ClientAuth = tls.NoClientCert
	srvCfg.VerifyConnection = func(cs tls.ConnectionState) error {
		probe.serverPins.Add(1)
		return nil
	}
	srvCfg.SessionTicketsDisabled = false
	srvCfg.GetCertificate = func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
		probe.getCertCalls.Add(1)
		return &srvCert, nil
	}

	cliCfg, err := deviceTLS(&cliCert, func(_ identity.DeviceID, pub ed25519.PublicKey) error {
		probe.clientPins.Add(1)
		if !ed25519KeysEqual(pub, srvPub) {
			return errProbeKeyMismatch
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// Chain-free client pin: a resumed handshake carries no server
	// certificate, and the product pin would reject it before the
	// measurement could observe what resumption consults.
	cliCfg.VerifyConnection = func(cs tls.ConnectionState) error {
		probe.clientPins.Add(1)
		return nil
	}
	cliCfg.SessionTicketsDisabled = false
	cliCfg.ClientSessionCache = tls.NewLRUClientSessionCache(8)

	tcpLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer tcpLn.Close()
	go func() {
		for {
			raw, err := tcpLn.Accept()
			if err != nil {
				return
			}
			go func() {
				sc := tls.Server(raw, srvCfg)
				if sc.Handshake() != nil {
					return
				}
				buf := make([]byte, 1)
				if n, err := sc.Read(buf); err == nil && n == 1 {
					_, _ = sc.Write(buf)
				}
			}()
		}
	}()

	dialOnce := func(tag string) error {
		dialCfg := cliCfg.Clone()
		dialCfg.ServerName = "m5-17-probe.test"
		tc, err := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", tcpLn.Addr().String(), dialCfg)
		if err != nil {
			return fmt.Errorf("%s: handshake: %w", tag, err)
		}
		if _, err := tc.Write([]byte("x")); err != nil {
			_ = tc.Close()
			return fmt.Errorf("%s: write probe: %w", tag, err)
		}
		one := make([]byte, 1)
		if err := tc.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
			_ = tc.Close()
			return fmt.Errorf("%s: read deadline: %w", tag, err)
		}
		if n, err := tc.Read(one); err != nil || n != 1 {
			_ = tc.Close()
			return fmt.Errorf("%s: echo probe: n=%d err=%v", tag, n, err)
		}
		time.Sleep(300 * time.Millisecond) // let the ticket land in the cache
		_ = tc.Close()
		return nil
	}

	if err := dialOnce("fresh dial 1"); err != nil {
		t.Fatal(err)
	}
	if got := probe.getCertCalls.Load(); got != 1 {
		t.Fatalf("rig sanity: a fresh handshake made %d GetCertificate calls, want 1", got)
	}
	if got := probe.clientPins.Load(); got != 1 {
		t.Fatalf("rig sanity: the client pin fired %d times on the fresh handshake, want 1", got)
	}

	dial2Err = dialOnce("dial 2 (same client session cache)")
	return dial2Err, probe.getCertCalls.Load(), probe.clientPins.Load(), probe.serverPins.Load()
}

// probeIdentities mints a fresh server/client identity pair for one arm.
func probeIdentities(t *testing.T) (srvCert, cliCert tls.Certificate, srvPub, cliPub ed25519.PublicKey) {
	t.Helper()
	srvDev, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	srvCert, err = srvDev.TLSCertificate()
	if err != nil {
		t.Fatal(err)
	}
	cliDev, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	cliCert, err = cliDev.TLSCertificate()
	if err != nil {
		t.Fatal(err)
	}
	srvPriv, ok := srvCert.PrivateKey.(ed25519.PrivateKey)
	if !ok {
		t.Fatalf("server key is %T, want ed25519.PrivateKey", srvCert.PrivateKey)
	}
	srvPub = srvPriv.Public().(ed25519.PublicKey)
	cliPriv, ok := cliCert.PrivateKey.(ed25519.PrivateKey)
	if !ok {
		t.Fatalf("client key is %T, want ed25519.PrivateKey", cliCert.PrivateKey)
	}
	cliPub = cliPriv.Public().(ed25519.PublicKey)
	return srvCert, cliCert, srvPub, cliPub
}

// errProbeKeyMismatch is the pin-rejection reason for the probe rig.
var errProbeKeyMismatch = errString("probe: peer key does not match the rig identity")

type errString string

func (e errString) Error() string { return string(e) }
