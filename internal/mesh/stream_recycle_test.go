// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package mesh

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
	"github.com/quic-go/quic-go"
)

// TestAcceptedStreamsAreClosedSoTheConnectionKeepsServing pins the
// stream-recycling contract of the LISTENER side: after the handler for a
// session returns, the accepted stream must be closed, so quic-go sends
// MAX_STREAMS replenishment and the peer can keep opening streams on the
// same connection.
//
// The listener's accept loop used to close a stream only on the ERROR
// path; the success path dropped it open (send side never FIN'd), so the
// peer's stream counter climbed one per session and every 101st session
// on a long-lived connection blocked forever. Same shape on the join
// connection of the relay trunk (relaytrunk.go's accept loop), where the
// gated profile cell (TestProfileTrunkTheJoinConnectionRunsOutOfStreamCredit)
// measured it as "the join connection ran out of stream credit".
func TestAcceptedStreamsAreClosedSoTheConnectionKeepsServing(t *testing.T) {
	f := newBigFileFixture(t)
	f.startHub(t)

	// The client is alice, dialing raw QUIC with the same device-TLS the
	// product uses: her certificate, and the server's certificate pinned
	// against the member view (deviceTLS), so both directions verify.
	cert, err := f.alice.TLSCertificate()
	if err != nil {
		t.Fatal(err)
	}
	resolver := MemberListAdapter{List: f.members}
	want, err := resolver.KeyFor(f.hub.ID())
	if err != nil {
		t.Fatal(err)
	}
	pin := func(id identity.DeviceID, pub ed25519.PublicKey) error {
		if id != f.hub.ID() {
			return fmt.Errorf("dial reached %s, want %s", id, f.hub.ID())
		}
		if !ed25519KeysEqual(pub, want) {
			return fmt.Errorf("the hub\u2019s certificate key does not match the member view")
		}
		return nil
	}
	tlsCfg, err := deviceTLS(&cert, pin)
	if err != nil {
		t.Fatal(err)
	}
	udp, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4zero})
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	tr := quic.Transport{Conn: udp}
	qc, err := tr.Dial(context.Background(),
		mustUDPAddr(t, f.hubAddr), tlsCfg, &quic.Config{
			MaxIdleTimeout:       30 * time.Second,
			HandshakeIdleTimeout: 10 * time.Second,
		})
	if err != nil {
		t.Fatal(err)
	}
	defer qc.CloseWithError(0, "done")

	const rounds = 120
	for i := 1; i <= rounds; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		st, err := qc.OpenStreamSync(ctx)
		cancel()
		if err != nil {
			t.Fatalf("stream %d of %d could not be opened: %v", i, rounds, err)
		}
		hello, err := json.Marshal(Hello{Proto: ProtoID, Kind: KindPing, Time: time.Now()})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.Write(append(hello, '\n')); err != nil {
			t.Fatalf("stream %d: hello write: %v", i, err)
		}
		br := bufio.NewReader(st)
		_ = st.SetReadDeadline(time.Now().Add(5 * time.Second))
		line, err := readLine(br, MaxHelloBytes)
		if err != nil || string(line) != "ok" {
			t.Fatalf("stream %d: hello reply %q (err %v)", i, string(line), err)
		}
		ping := make([]byte, pingRecordSize)
		for j := range ping {
			ping[j] = byte(i)
		}
		if _, err := st.Write(ping); err != nil {
			t.Fatalf("stream %d: ping write: %v", i, err)
		}
		if _, err := ioReadFull(br, ping); err != nil {
			t.Fatalf("stream %d: echo read: %v", i, err)
		}
		_ = st.SetReadDeadline(time.Time{})
		if err := st.Close(); err != nil {
			t.Fatalf("stream %d: close: %v", i, err)
		}
	}
}

func mustUDPAddr(t *testing.T, addr string) *net.UDPAddr {
	t.Helper()
	a, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// ioReadFull is io.ReadFull spelled through the test's own buffered reader.
func ioReadFull(br *bufio.Reader, buf []byte) (int, error) {
	n := 0
	for n < len(buf) {
		k, err := br.Read(buf[n:])
		n += k
		if err != nil {
			return n, err
		}
	}
	return n, nil
}
