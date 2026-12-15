// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package mesh

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
	"github.com/quic-go/quic-go"
)

// ★ M5-26 期 1 GUARDS: THE STRIPE MUST ASSEMBLE, FALL BACK, AND SHARE.
//
// The design (design/M5-26-AGGREGATION.md §5) pins three behaviours for
// the minimal closed loop:
//
//	G2 — chunks arriving OUT OF ORDER assemble to the source's sha256;
//	G3 — a peer that does not know the kind gets a single-stream send,
//	     with no .part residue;
//	G4 — BOTH connections carry chunks (a serial sender is the defect).
//
// A fourth property is unit-level: the ledger refuses a second connection
// whose header disagrees with the open transfer, starts every transfer
// CLEAN (a stale partial for the name is reset), and refuses duplicate
// chunks (a repeated index would break the completion count).

// aggSessionStream builds one connection's wire shape: the header line,
// then chunks, then the worker's end marker.
func aggSessionStream(t *testing.T, h aggHeader, chunks []aggChunk) []byte {
	t.Helper()
	hdr, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	out.Write(hdr)
	out.WriteByte('\n')
	for _, c := range chunks {
		chd, err := json.Marshal(aggChunkHeader{Index: c.index, Len: int64(len(c.data))})
		if err != nil {
			t.Fatal(err)
		}
		out.Write(chd)
		out.WriteByte('\n')
		out.Write(c.data)
	}
	end, err := json.Marshal(aggEndHeader{End: true})
	if err != nil {
		t.Fatal(err)
	}
	out.Write(end)
	out.WriteByte('\n')
	return out.Bytes()
}

type aggChunk struct {
	index int64
	data  []byte
}

// serveAggSession runs receiveFileAgg the way the listener does.
func serveAggSession(cfg ListenerConfig, peer identity.DeviceID, stream []byte) (*fileTestSession, error) {
	st := &fileTestSession{}
	err := receiveFileAgg(peer, bufio.NewReader(bytes.NewReader(stream)), st, cfg)
	return st, err
}

// TestAggReassemblesChunksDeliveredOutOfOrder (G2): connection A carries
// chunk 1, connection B carries chunks 0 and 2. No interleaving of those
// payloads can produce the source order, so however the sessions schedule,
// the assembler sees an out-of-order chunk — and the file it publishes
// must still be the source, byte for byte.
func TestAggReassemblesChunksDeliveredOutOfOrder(t *testing.T) {
	inbox := t.TempDir()
	body := []byte("0123456789")
	sum := sha256.Sum256(body)
	h := aggHeader{
		TransferID: "order-0000000",
		Name:       "striped.bin",
		Size:       int64(len(body)),
		SHA256:     fmt.Sprintf("%x", sum[:]),
		ChunkSize:  4,
	}
	cfg := ListenerConfig{InboxDir: inbox, Agg: newAggLedger()}
	peer := identity.DeviceID("peer00000000000")

	// A: chunk 1 only. It cannot complete alone, so its session parks on
	// the verdict wait until B finishes the bitmap.
	streamA := aggSessionStream(t, h, []aggChunk{{index: 1, data: body[4:8]}})
	errA := make(chan error, 1)
	go func() {
		_, err := serveAggSession(cfg, peer, streamA)
		errA <- err
	}()

	// B: chunks 0 and 2 — the main goroutine, so the arrival order across
	// the two sessions is settled by whoever runs, and BOTH orders are
	// out of order.
	streamB := aggSessionStream(t, h, []aggChunk{
		{index: 0, data: body[0:4]},
		{index: 2, data: body[8:10]},
	})
	stB, errB := serveAggSession(cfg, peer, streamB)
	if errB != nil {
		t.Fatalf("the completing session failed: %v (reply %q)", errB, stB.String())
	}
	if got := stB.String(); !strings.Contains(got, "done "+h.SHA256) {
		t.Fatalf("the completing session answered %q, want the done verdict", got)
	}
	if err := <-errA; err != nil {
		t.Fatalf("the other session failed after completion: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(inbox, "striped.bin"))
	if err != nil {
		t.Fatalf("the assembled file is missing: %v", err)
	}
	if !bytes.Equal(got, body) {
		t.Fatalf("the assembled file is %q, want %q", got, body)
	}
	if _, err := os.Stat(filepath.Join(inbox, "striped.bin.part")); err == nil {
		t.Fatalf("the partial survived a completed transfer")
	}
}

// TestAggJoinRejectsAMismatchedHeader: the connections of ONE transfer
// must agree on the file. A header that disagrees with the open transfer
// — a different size, digest or chunk shape under the same id — is
// refused, or connection 2 could steer the assembled file.
func TestAggJoinRejectsAMismatchedHeader(t *testing.T) {
	inbox := t.TempDir()
	sum := sha256.Sum256([]byte("payload"))
	h := aggHeader{
		TransferID: "match-0000000",
		Name:       "same.bin",
		Size:       7,
		SHA256:     fmt.Sprintf("%x", sum[:]),
		ChunkSize:  4,
	}
	ledger := newAggLedger()
	if _, err := ledger.join(h, inbox, identity.DeviceID("p1"), nil); err != nil {
		t.Fatalf("the first join failed: %v", err)
	}
	other := h
	other.Size = 8
	if _, err := ledger.join(other, inbox, identity.DeviceID("p2"), nil); err == nil {
		t.Fatal("a header that disagrees with the open transfer was accepted")
	}
}

// TestAggJoinResetsAStalePart: a fresh transfer starts CLEAN. A partial
// left by an abandoned stripe (or an interrupted single-stream send)
// cannot serve a new ledger — its holes are invisible — so the join must
// remove it before the fd exists.
func TestAggJoinResetsAStalePart(t *testing.T) {
	inbox := t.TempDir()
	sum := sha256.Sum256([]byte("fresh"))
	h := aggHeader{
		TransferID: "clean-0000000",
		Name:       "reset.bin",
		Size:       5,
		SHA256:     fmt.Sprintf("%x", sum[:]),
		ChunkSize:  4,
	}
	stale := filepath.Join(inbox, "reset.bin.part")
	if err := os.WriteFile(stale, []byte("stale bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	tr, err := newAggLedger().join(h, inbox, identity.DeviceID("p"), nil)
	if err != nil {
		t.Fatalf("the join failed: %v", err)
	}
	info, err := tr.f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != 0 {
		t.Fatalf("the fresh transfer opened %d stale bytes, want an empty file", info.Size())
	}
}

// TestAggRecordRefusesADuplicate: the sender never re-sends inside one
// transfer. A repeated index would double-count the completion ledger and
// the bitmap would say "full" while a chunk is missing.
func TestAggRecordRefusesADuplicate(t *testing.T) {
	inbox := t.TempDir()
	sum := sha256.Sum256([]byte("dedupe"))
	h := aggHeader{
		TransferID: "dup-00000000",
		Name:       "once.bin",
		Size:       8,
		SHA256:     fmt.Sprintf("%x", sum[:]),
		ChunkSize:  4,
	}
	tr, err := newAggLedger().join(h, inbox, identity.DeviceID("p"), nil)
	if err != nil {
		t.Fatalf("the join failed: %v", err)
	}
	if err := tr.record(0, 1); err != nil {
		t.Fatalf("the first landing was refused: %v", err)
	}
	if err := tr.record(0, 2); err == nil {
		t.Fatal("a duplicate chunk was accepted")
	}
}

// oldPeerListener serves KindFile and NOTHING else, the way a listener
// built before KindFileAgg did: an unknown kind is refused at the hello
// and the stream is closed WITHOUT a reply line. Everything else about it
// is the real machinery — the same device identity, TLS and dispatch the
// product uses.
func oldPeerListener(t *testing.T, f *directFixture, inbox string, saved chan<- string) []string {
	t.Helper()
	cert, err := f.aline.TLSCertificate()
	if err != nil {
		t.Fatal(err)
	}
	tlsCfg, err := deviceTLS(&cert, func(identity.DeviceID, ed25519.PublicKey) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	tlsCfg.NextProtos = []string{directALPN}
	udp, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := quic.Listen(udp, tlsCfg, quicConfig())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close(); udp.Close() })
	ctx := context.Background()
	go func() {
		for {
			conn, err := ln.Accept(ctx)
			if err != nil {
				return
			}
			go func(conn *quic.Conn) {
				st, err := conn.AcceptStream(ctx)
				if err != nil {
					return
				}
				line, err := readLine(bufio.NewReader(st), MaxHelloBytes)
				if err != nil {
					return
				}
				var hh Hello
				if json.Unmarshal(line, &hh) != nil {
					return
				}
				// ★ THE OLD DISPATCH LIST — no KindFileAgg. An unknown
				// kind errors out BEFORE any answer is written, which is
				// exactly the shape the sender's fallback must absorb.
				if hh.Kind != KindFile {
					return
				}
				if _, err := fmt.Fprintln(st, "ok"); err != nil {
					return
				}
				sess := quicSession{st: st, conn: conn}
				_ = ServeRelayedSession(KindFile, f.bob.ID(), sess, ListenerConfig{
					InboxDir: inbox,
					OnFile: func(from identity.DeviceID, path string, h FileHeader) {
						if saved != nil {
							saved <- path
						}
					},
				})
			}(conn)
		}
	}()
	return []string{udp.LocalAddr().String()}
}

// TestAggFallsBackWhenThePeerDoesNotKnowTheKind (G3): the agg attempt
// dies at the old peer's hello, and the WHOLE transfer must then go out
// the single-stream way — delivered, verified, with no .part residue and
// no error to the caller.
func TestAggFallsBackWhenThePeerDoesNotKnowTheKind(t *testing.T) {
	f := newDirectFixture(t)
	inbox := t.TempDir()
	saved := make(chan string, 1)
	eps := oldPeerListener(t, f, inbox, saved)

	src := filepath.Join(t.TempDir(), "plain.bin")
	body := []byte("the single-stream fallback carries this")
	if err := os.WriteFile(src, body, 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	h, err := SendFileAgg(ctx, DialConfig{
		Device:    f.bob,
		Resolver:  MemberListAdapter{List: f.members},
		Target:    f.aline.ID(),
		Endpoints: eps,
	}, src, 2)
	if err != nil {
		t.Fatalf("SendFileAgg against a peer without the kind failed: %v", err)
	}
	if h.SHA256 != fmt.Sprintf("%x", sha256.Sum256(body)) {
		t.Fatal("the fallback sent a different digest")
	}
	select {
	case path := <-saved:
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, body) {
			t.Fatalf("the delivered file differs from the source")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("OnFile never fired")
	}
	if _, err := os.Stat(filepath.Join(inbox, "plain.bin.part")); err == nil {
		t.Fatalf("a .part survived the fallback — the single-stream path publishes by rename")
	}
}

// TestAggCarriesChunksOnBothConnections (G4): with two connections open,
// BOTH must carry chunks. A sender that feeds its workers one after
// another (or a ledger that only ever records one connection) makes the
// stripe pointless — the guard reads the per-connection counts the ledger
// kept while the transfer was live.
func TestAggCarriesChunksOnBothConnections(t *testing.T) {
	f := newDirectFixture(t)
	inbox := t.TempDir()
	ledger := newAggLedger()
	saved := make(chan string, 1)
	var counts map[int64]int64
	l, err := NewListener(context.Background(), ListenerConfig{
		Device:   f.aline,
		Members:  MemberListAdapter{List: f.members},
		Addrs:    []string{"127.0.0.1:0"},
		InboxDir: inbox,
		Agg:      ledger,
		OnFile: func(from identity.DeviceID, path string, h FileHeader) {
			// The callback runs inside finalize — before either session
			// can return and drop the ledger entry — so this snapshot is
			// the transfer's own bookkeeping.
			ledger.mu.Lock()
			for _, tr := range ledger.transfers {
				tr.perMu.Lock()
				counts = make(map[int64]int64, len(tr.sessions))
				for id, n := range tr.sessions {
					counts[id] = n
				}
				tr.perMu.Unlock()
			}
			ledger.mu.Unlock()
			saved <- path
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)

	src := filepath.Join(t.TempDir(), "striped.bin")
	body := make([]byte, 8<<20)
	if _, err := rand.Read(body); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, body, 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	h, err := SendFileAgg(ctx, DialConfig{
		Device:    f.bob,
		Resolver:  MemberListAdapter{List: f.members},
		Target:    f.aline.ID(),
		Endpoints: l.BoundAddrs(),
	}, src, 2)
	if err != nil {
		t.Fatalf("SendFileAgg over two connections failed: %v", err)
	}
	if h.SHA256 != fmt.Sprintf("%x", sha256.Sum256(body)) {
		t.Fatal("the sender-side digest does not match the source")
	}
	select {
	case path := <-saved:
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, body) {
			t.Fatalf("the assembled file differs from the source")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("OnFile never fired")
	}
	if len(counts) != 2 {
		t.Fatalf("the ledger saw %d connections, want 2", len(counts))
	}
	for id, n := range counts {
		if n == 0 {
			t.Fatalf("connection %d carried zero chunks — the sender fed its "+
				"workers serially and the stripe is decoration", id)
		}
	}
}

// TestServeSessionRoutesFileAgg: the dispatch table must reach the agg
// receiver. A config without a ledger gets THAT receiver's own refusal —
// the dispatch default would have said "unknown hello kind" instead.
func TestServeSessionRoutesFileAgg(t *testing.T) {
	st := &fileTestSession{}
	err := serveSession(KindFileAgg, identity.DeviceID("peer00000000000"),
		bufio.NewReader(bytes.NewReader(nil)), st, ListenerConfig{InboxDir: t.TempDir()})
	if err == nil {
		t.Fatal("the agg session succeeded without a ledger")
	}
	if !strings.Contains(err.Error(), "ledger") {
		t.Fatalf("the error is %v — the dispatch did not reach receiveFileAgg", err)
	}
}
