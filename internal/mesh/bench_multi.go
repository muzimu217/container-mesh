// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package mesh

// M5 prototype: N parallel bench flows, to measure whether aggregating
// throughput over several QUIC flows beats the single-flow number on a
// lossy path.
//
// WHY THIS EXISTS. The real-WAN single-flow bench between this Mac and the
// Shenzhen anchor measured 0.14 MiB/s at p50 RTT 78ms with 3% loss, and the
// per-connection counters showed cwnd_mean ≈ 14 KiB: one QUIC flow's
// congestion window collapses under loss and never rebuilds, because every
// new loss cuts it again before it recovers. The loopback ceiling is
// ~67 MiB/s, so the code is not the limit — the single shared congestion
// window is.
//
// The candidate fix is aggregate parallelism. Two shapes exist, and they are
// NOT equivalent:
//
//   - BenchMultiConns: N INDEPENDENT QUIC connections, one bench stream
//     each. QUIC keeps congestion state per CONNECTION, so this path runs
//     N congestion windows that grow and recover independently. On a lossy
//     path the expected aggregate is ≈ N × single, because a loss event
//     cuts only the connection that saw it.
//
//   - BenchMultiStreams: ONE QUIC connection carrying N bench streams.
//     All streams of a connection share that connection's ONE congestion
//     window, so this shape cannot bypass single-cwnd collapse: a loss
//     still cuts the shared window and every stream stalls with it.
//     Measured anyway, because the difference between the two shapes is
//     exactly what the M5 decision needs.
//
// This file is measurement code, not product: it calls the existing bench
// paths and adds nothing to the send-to / message / file main path. No
// product file was changed to add it.
//
// The measured ablation lives in bench_multi_test.go (loopback cells,
// shaped-wire cells, and the conclusions in the test-comment block).

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/quic-go/quic-go"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// BenchMultiMode selects how the N flows are established.
type BenchMultiMode string

const (
	// BenchMultiConns: N independent QUIC connections, each carrying one
	// bench stream. N independent congestion windows.
	BenchMultiConns BenchMultiMode = "conns"
	// BenchMultiStreams: one QUIC connection carrying N bench streams
	// OVERLAPPING — all streams are opened up front and their frames are
	// in flight together. One shared congestion window. This shape needs
	// the answering side to serve streams CONCURRENTLY: against a serial
	// responder the streams are dead weight (see BenchMultiStreamsSerial).
	BenchMultiStreams BenchMultiMode = "streams"
	// BenchMultiStreamsSerial: one QUIC connection carrying N bench
	// streams ONE AT A TIME — flow i's stream is opened only after flow
	// i-1's bench finished. This is what the PRODUCT responder can do
	// today (its connection loop serves one stream to completion before
	// accepting the next), so this shape measures the stream shape's
	// honest baseline against the product: N sequential benches sharing
	// one connection, aggregate ≈ the single-flow number.
	BenchMultiStreamsSerial BenchMultiMode = "streams-serial"
)

// BenchMultiConfig describes one N-flow aggregation run. Size and
// RateBytesPerSecond apply PER FLOW, each direction, exactly as they apply
// to a single BenchConfig.
type BenchMultiConfig struct {
	// Mode picks the flow shape (see the constants).
	Mode BenchMultiMode
	// Flows is N. 1 is legal and degenerates to a single-flow bench.
	Flows int
	// Size is the per-flow, per-direction byte count.
	Size int64
	// RateBytesPerSecond caps each flow's each direction; 0 = uncapped.
	RateBytesPerSecond int64
	// Stagger, when positive, delays flow i's start by i×Stagger. Dialing
	// N handshakes at one real peer in the same instant is a burst the
	// peer did not agree to; the ablation runs stagger by default so the
	// flows arrive as an overlapping set, not one dial flood.
	Stagger time.Duration
	// DialConn, when set, replaces the plain dial for EVERY flow: each
	// flow gets a fresh PacketConn from it (its own UDP socket, wrapped or
	// not) and dials Endpoints[0] over it. The loss-ablation tests use
	// this to run the flows over a shaped wire (delay + drop) so the
	// lossy-WAN behaviour is measurable without a real WAN. Nil in every
	// normal use: the flows then dial exactly like RunBench does.
	DialConn func() (net.PacketConn, error)
}

// BenchMultiStats reports one completed N-flow run.
//
// Duration is the WALL time from the first flow's start to the last flow's
// end. ThroughputMiBPerSec is therefore an AGGREGATE number: all flows'
// application bytes (both directions) divided by that wall time. It is the
// number to compare against the single-flow bench's throughput × N.
type BenchMultiStats struct {
	Mode                BenchMultiMode
	Flows               int
	SizePerFlow         int64
	Duration            time.Duration
	SentBytes           int64 // sum over flows, one direction
	ReceivedBytes       int64 // sum over flows, other direction
	TotalBytes          int64 // SentBytes + ReceivedBytes
	ThroughputMiBPerSec float64
	// PerFlow holds each flow's own BenchStats, in flow order.
	PerFlow []BenchStats
	// PerFlowCwndMean holds each flow's mean congestion window in bytes,
	// 0 when that flow's connection could not be instrumented. For
	// BenchMultiStreams every entry describes the SAME connection, so the
	// entries repeat one value; that repetition is the point (one window).
	PerFlowCwndMean []uint64
	// PacketsLost sums the flows' declared-lost packet counts. It is nil
	// unless EVERY flow's connection could be instrumented — nil means
	// "not measured", never zero. For BenchMultiStreams the per-connection
	// count would be over-counted if summed, so it is reported only for
	// the mode where flow ↔ connection is 1:1.
	PacketsLost *uint64
	// MeanCwnd is the mean of PerFlowCwndMean, nil when any flow is
	// uninstrumented.
	MeanCwnd *uint64
}

// RunBenchMulti runs N bench flows and reports the aggregate.
//
// The dial configuration is the single-flow bench's: every flow dials the
// same target the same way, so the ONLY variable between a single-flow run
// (Flows: 1) and an N-flow run is N itself.
func RunBenchMulti(ctx context.Context, cfg DialConfig, m BenchMultiConfig) (BenchMultiStats, error) {
	if err := validateBenchMultiConfig(m); err != nil {
		return BenchMultiStats{}, err
	}
	cfg.Kind = KindBench
	switch m.Mode {
	case BenchMultiConns:
		return runBenchMultiConns(ctx, cfg, m)
	case BenchMultiStreams:
		return runBenchMultiStreams(ctx, cfg, m)
	case BenchMultiStreamsSerial:
		return runBenchMultiStreamsSerial(ctx, cfg, m)
	default:
		return BenchMultiStats{}, fmt.Errorf("mesh: unknown bench-multi mode %q", m.Mode)
	}
}

func validateBenchMultiConfig(m BenchMultiConfig) error {
	if m.Flows < 1 {
		return errors.New("mesh: bench-multi needs at least one flow")
	}
	if m.Flows > 64 {
		// The prototype's ceiling keeps a mistyped N from turning into a
		// dial flood against a real peer.
		return errors.New("mesh: bench-multi caps flows at 64")
	}
	if m.Mode != BenchMultiConns && m.Mode != BenchMultiStreams && m.Mode != BenchMultiStreamsSerial {
		return fmt.Errorf("mesh: bench-multi mode must be %q, %q or %q", BenchMultiConns, BenchMultiStreams, BenchMultiStreamsSerial)
	}
	// The per-flow config is validated by the same rule the single bench
	// uses, so a size the product's bench would refuse stays refused here.
	return validateBenchConfig(BenchConfig{Size: m.Size, RateBytesPerSecond: m.RateBytesPerSecond})
}

// runBenchMultiConns starts N independent bench sessions, one per
// connection, and waits for all of them.
//
// Each flow gets exactly what a single-flow bench gets: its own dial, its
// own handshake, its own connection, its own loss accounting. Nothing is
// shared between flows except the wall clock.
func runBenchMultiConns(ctx context.Context, cfg DialConfig, m BenchMultiConfig) (BenchMultiStats, error) {
	perFlow := make([]BenchStats, m.Flows)
	errs := make([]error, m.Flows)
	started := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < m.Flows; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if m.Stagger > 0 && i > 0 {
				timer := time.NewTimer(time.Duration(i) * m.Stagger)
				select {
				case <-ctx.Done():
					timer.Stop()
					errs[i] = ctx.Err()
					return
				case <-timer.C:
				}
			}
			stats, err := runBenchOneConnFlow(ctx, cfg, m)
			perFlow[i], errs[i] = stats, err
		}(i)
	}
	wg.Wait()
	return benchMultiResult(BenchMultiConns, m, perFlow, errs, time.Since(started))
}

// runBenchOneConnFlow runs ONE connection's bench exchange.
//
// Plain path: RunBenchWithPath, byte-for-byte the single bench's steps.
// DialConn path: the same steps performed over a caller-supplied
// PacketConn, so the flow can ride a shaped wire without touching the
// product dial.
func runBenchOneConnFlow(ctx context.Context, cfg DialConfig, m BenchMultiConfig) (BenchStats, error) {
	if m.DialConn == nil {
		stats, _, err := RunBenchWithPath(ctx, cfg, BenchConfig{
			Size:               m.Size,
			RateBytesPerSecond: m.RateBytesPerSecond,
		})
		return stats, err
	}
	link, err := dialBenchLink(ctx, cfg, m)
	if err != nil {
		return BenchStats{}, err
	}
	defer link.close()
	return runBenchExchange(ctx, link, m.Size, m.RateBytesPerSecond)
}

// benchLink is the prototype's own view of one established bench
// connection. It exists because the DialConn path cannot build the
// product's Link (that one owns a *net.UDPConn specifically); the fields
// it needs from a link are exactly these.
type benchLink struct {
	qc    *quic.Conn
	sess  Session
	br    *bufio.Reader
	close func() error
}

// dialBenchLink establishes one bench connection. Without DialConn this is
// the product dial (dialViaPicker, which is also what makes the RELAY path
// reachable); with DialConn the connection is dialed over a fresh
// PacketConn from the factory, pinned to the target's member-view key
// exactly like DialDirect pins it.
func dialBenchLink(ctx context.Context, cfg DialConfig, m BenchMultiConfig) (*benchLink, error) {
	if m.DialConn == nil {
		link, _, err := dialViaPicker(ctx, cfg)
		if err != nil {
			return nil, err
		}
		return &benchLink{
			qc:   link.qc,
			sess: link.Session(),
			br:   link.Reader(),
			close: func() error {
				return link.Close()
			},
		}, nil
	}
	if len(cfg.Endpoints) == 0 {
		return nil, fmt.Errorf("%w: mesh: %s has no endpoint to dial the shaped wire with", ErrNoRoute, cfg.Target)
	}
	wantKey, err := cfg.Resolver.KeyFor(cfg.Target)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrAuth, err)
	}
	cert, err := cfg.Device.TLSCertificate()
	if err != nil {
		return nil, err
	}
	pin := func(id identity.DeviceID, pub ed25519.PublicKey) error {
		if id != cfg.Target {
			return fmt.Errorf("mesh: endpoint answered as %s, not %s", id, cfg.Target)
		}
		if !ed25519KeysEqual(pub, wantKey) {
			return errors.New("mesh: peer certificate key does not match the member view")
		}
		return nil
	}
	tlsCfg, err := deviceTLS(&cert, pin)
	if err != nil {
		return nil, err
	}
	pc, err := m.DialConn()
	if err != nil {
		return nil, fmt.Errorf("mesh: shaped-wire conn: %w", err)
	}
	addr, err := net.ResolveUDPAddr("udp", cfg.Endpoints[0])
	if err != nil {
		_ = pc.Close()
		return nil, fmt.Errorf("mesh: bad endpoint %q: %w", cfg.Endpoints[0], err)
	}
	timeout := cfg.HandshakeTimeout
	if timeout <= 0 {
		timeout = quicHandshakeTimeout + 10*time.Second
	}
	hctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	qc, err := quic.Dial(hctx, pc, addr, tlsCfg, quicConfig())
	if err != nil {
		_ = pc.Close()
		return nil, fmt.Errorf("mesh: shaped-wire dial %s: %w", addr, err)
	}
	st, err := qc.OpenStreamSync(hctx)
	if err != nil {
		_ = qc.CloseWithError(0, "abandoned")
		_ = pc.Close()
		return nil, fmt.Errorf("open stream: %w", err)
	}
	hello := Hello{Proto: ProtoID, Kind: KindBench, Time: time.Now().UTC()}
	line, err := json.Marshal(hello)
	if err != nil {
		return nil, err
	}
	if _, err := fmt.Fprintf(st, "%s\n", line); err != nil {
		_ = qc.CloseWithError(0, "abandoned")
		_ = pc.Close()
		return nil, fmt.Errorf("send hello: %w", err)
	}
	_ = st.SetReadDeadline(time.Now().Add(10 * time.Second))
	br := bufio.NewReader(st)
	ack, err := readLine(br, MaxHelloBytes)
	if err != nil {
		_ = qc.CloseWithError(0, "abandoned")
		_ = pc.Close()
		return nil, fmt.Errorf("read ack: %w", err)
	}
	if string(ack) != "ok" {
		_ = qc.CloseWithError(0, "abandoned")
		_ = pc.Close()
		return nil, newRefused("listener refused: %s", ack)
	}
	_ = st.SetReadDeadline(time.Time{})
	return &benchLink{
		qc:   qc,
		sess: quicSession{st: st, conn: qc},
		br:   br,
		close: func() error {
			_ = qc.CloseWithError(0, "done")
			return pc.Close()
		},
	}, nil
}

// runBenchExchange performs the bench request exchange and the frame
// transfer on an established link, and reports the link's own loss
// picture — the same post-transfer read RunBenchWithPath does.
func runBenchExchange(ctx context.Context, link *benchLink, size, rate int64) (BenchStats, error) {
	req, err := json.Marshal(benchRequest{Size: size, RateBytesPerSecond: rate})
	if err != nil {
		return BenchStats{}, err
	}
	if _, err := fmt.Fprintf(link.sess, "%s\n", req); err != nil {
		return BenchStats{}, fmt.Errorf("mesh: send bench request: %w", err)
	}
	_ = link.sess.SetReadDeadline(time.Now().Add(10 * time.Second))
	ack, err := readLine(link.br, MaxHelloBytes)
	if err != nil {
		return BenchStats{}, fmt.Errorf("mesh: read bench ack: %w", err)
	}
	if string(ack) != "ok" {
		return BenchStats{}, fmt.Errorf("mesh: bench refused: %s", ack)
	}
	_ = link.sess.SetReadDeadline(time.Time{})
	stats, err := runBenchStream(ctx, link.sess, link.br, BenchConfig{Size: size, RateBytesPerSecond: rate})
	if err != nil {
		return BenchStats{}, err
	}
	stats.Loss = lossOf(link.qc)
	if stats.Loss != nil {
		lost := stats.Loss.PacketsLost
		stats.PacketsLost = &lost
	}
	return stats, nil
}

// benchStreamExchange performs one bench session's request exchange and
// frame transfer on ONE stream: request → ok → frames. It is the piece of
// RunBenchWithPath that happens after the dial, factored out so the
// stream shapes can run it on any number of streams of one connection.
func benchStreamExchange(ctx context.Context, sess Session, br *bufio.Reader, req []byte, m BenchMultiConfig, ackWait time.Duration) (BenchStats, error) {
	if _, err := fmt.Fprintf(sess, "%s\n", req); err != nil {
		return BenchStats{}, fmt.Errorf("mesh: send bench request: %w", err)
	}
	_ = sess.SetReadDeadline(time.Now().Add(ackWait))
	ack, err := readLine(br, MaxHelloBytes)
	if err != nil {
		return BenchStats{}, fmt.Errorf("mesh: read bench ack: %w", err)
	}
	if string(ack) != "ok" {
		return BenchStats{}, fmt.Errorf("mesh: bench refused: %s", ack)
	}
	_ = sess.SetReadDeadline(time.Time{})
	return runBenchStream(ctx, sess, br, BenchConfig{
		Size:               m.Size,
		RateBytesPerSecond: m.RateBytesPerSecond,
	})
}

// benchStreamsOnLink runs m.Flows bench exchanges over ONE already-dialed
// connection and folds them into the aggregate. opener decides WHEN each
// stream is opened:
//
//   - overlapping (BenchMultiStreams): every stream opens up front, so the
//     frames of all N benches are in flight together. Legal only against
//     a responder that serves streams concurrently.
//   - pipelined (BenchMultiStreamsSerial): flow i's stream opens only
//     after flow i-1's bench finished, which is what the product's serial
//     connection loop requires anyway.
//
// Both shapes share one congestion window and one loss picture, so the
// aggregate's PacketsLost stays nil (summing one connection's counters N
// times would fabricate N× the loss); the cwnd column repeats the ONE
// connection's mean.
func benchStreamsOnLink(ctx context.Context, mode BenchMultiMode, link *benchLink, m BenchMultiConfig) (BenchMultiStats, error) {
	req, err := json.Marshal(benchRequest{
		Size:               m.Size,
		RateBytesPerSecond: m.RateBytesPerSecond,
	})
	if err != nil {
		return BenchMultiStats{}, err
	}

	perFlow := make([]BenchStats, m.Flows)
	errs := make([]error, m.Flows)
	// The ack budget scales with N for the pipelined shape: flow i's
	// "ok" arrives only after flows 1..i-1 finished their transfers. The
	// overlapping shape gets each ack immediately and never waits out
	// this budget.
	ackWait := 10*time.Second + time.Duration(m.Flows)*20*time.Second

	started := time.Now()
	if mode == BenchMultiStreams {
		// Overlapping: open every stream first, then run every bench.
		// Splitting the phases keeps the frames' start as simultaneous
		// as the dialer can make them.
		sessions := make([]Session, m.Flows)
		readers := make([]*bufio.Reader, m.Flows)
		sessions[0], readers[0] = link.sess, link.br
		for i := 1; i < m.Flows; i++ {
			sess, br, err := openBenchStream(ctx, link.qc, req)
			if err != nil {
				return BenchMultiStats{}, fmt.Errorf("mesh: bench-multi flow %d: %w", i+1, err)
			}
			sessions[i], readers[i] = sess, br
		}
		var wg sync.WaitGroup
		for i := 0; i < m.Flows; i++ {
			wg.Add(1)
			go func(i int, sess Session, br *bufio.Reader) {
				defer wg.Done()
				perFlow[i], errs[i] = benchStreamExchange(ctx, sess, br, req, m, ackWait)
			}(i, sessions[i], readers[i])
		}
		wg.Wait()
	} else {
		// Pipelined: each flow's stream opens when its turn comes, so a
		// serial responder reads the hello fresh (inside the Skew
		// window) instead of letting it age in a queue.
		for i := 0; i < m.Flows; i++ {
			var sess Session
			var br *bufio.Reader
			if i == 0 {
				sess, br = link.sess, link.br
			} else {
				sess, br, err = openBenchStream(ctx, link.qc, req)
				if err != nil {
					errs[i] = fmt.Errorf("mesh: open bench stream: %w", err)
					break
				}
			}
			perFlow[i], errs[i] = benchStreamExchange(ctx, sess, br, req, m, ackWait)
			if errs[i] != nil {
				break
			}
		}
	}
	wall := time.Since(started)

	stats, err := benchMultiResult(mode, m, perFlow, errs, wall)
	if err != nil {
		return BenchMultiStats{}, err
	}
	// One connection → one loss picture, reported once. The cwnd entries
	// are filled per flow but all describe that same connection.
	if loss := lossOf(link.qc); loss != nil {
		for i := range stats.PerFlowCwndMean {
			stats.PerFlowCwndMean[i] = loss.CwndMean
		}
		mean := loss.CwndMean
		stats.MeanCwnd = &mean
	}
	return stats, nil
}

// runBenchMultiStreams opens ONE connection and N overlapping bench
// streams on it (see BenchMultiStreams). Needs a concurrent responder;
// against the product's serial responder use BenchMultiStreamsSerial.
func runBenchMultiStreams(ctx context.Context, cfg DialConfig, m BenchMultiConfig) (BenchMultiStats, error) {
	link, err := dialBenchLink(ctx, cfg, m)
	if err != nil {
		return BenchMultiStats{}, err
	}
	defer link.close()
	return benchStreamsOnLink(ctx, BenchMultiStreams, link, m)
}

// runBenchMultiStreamsSerial runs N benches one after another on ONE
// connection (see BenchMultiStreamsSerial). This is the stream shape's
// honest baseline against the product as it exists today.
func runBenchMultiStreamsSerial(ctx context.Context, cfg DialConfig, m BenchMultiConfig) (BenchMultiStats, error) {
	link, err := dialBenchLink(ctx, cfg, m)
	if err != nil {
		return BenchMultiStats{}, err
	}
	defer link.close()
	return benchStreamsOnLink(ctx, BenchMultiStreamsSerial, link, m)
}

// openBenchStream opens one more bench session on an EXISTING connection:
// a fresh stream, a fresh hello, the hello ack. The bench request exchange
// is left to the caller so all flows start their frames together.
func openBenchStream(ctx context.Context, qc *quic.Conn, req []byte) (Session, *bufio.Reader, error) {
	st, err := qc.OpenStreamSync(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("open stream: %w", err)
	}
	hello := Hello{Proto: ProtoID, Kind: KindBench, Time: time.Now().UTC()}
	line, err := json.Marshal(hello)
	if err != nil {
		return nil, nil, err
	}
	if _, err := fmt.Fprintf(st, "%s\n", line); err != nil {
		return nil, nil, fmt.Errorf("send hello: %w", err)
	}
	_ = st.SetReadDeadline(time.Now().Add(10 * time.Second))
	br := bufio.NewReader(st)
	ack, err := readLine(br, MaxHelloBytes)
	if err != nil {
		return nil, nil, fmt.Errorf("read ack: %w", err)
	}
	if string(ack) != "ok" {
		return nil, nil, fmt.Errorf("listener refused: %s", ack)
	}
	_ = st.SetReadDeadline(time.Time{})
	return quicSession{st: st, conn: qc}, br, nil
}

// benchMultiResult folds the per-flow outcomes into the aggregate.
func benchMultiResult(mode BenchMultiMode, m BenchMultiConfig, perFlow []BenchStats, errs []error, wall time.Duration) (BenchMultiStats, error) {
	for i, err := range errs {
		if err != nil {
			return BenchMultiStats{}, fmt.Errorf("mesh: bench-multi flow %d/%d: %w", i+1, m.Flows, err)
		}
	}
	stats := BenchMultiStats{
		Mode:        mode,
		Flows:       m.Flows,
		SizePerFlow: m.Size,
		Duration:    wall,
		PerFlow:     perFlow,
	}
	instrumented := true
	var cwndSum uint64
	for _, s := range perFlow {
		stats.SentBytes += s.SentBytes
		stats.ReceivedBytes += s.ReceivedBytes
		if s.Loss != nil {
			lost := s.Loss.PacketsLost
			if stats.PacketsLost == nil {
				stats.PacketsLost = new(uint64)
			}
			*stats.PacketsLost += lost
			stats.PerFlowCwndMean = append(stats.PerFlowCwndMean, s.Loss.CwndMean)
			cwndSum += s.Loss.CwndMean
		} else {
			instrumented = false
			stats.PerFlowCwndMean = append(stats.PerFlowCwndMean, 0)
		}
	}
	// Summing per-connection loss counts is only meaningful when flow ↔
	// connection is 1:1; the stream shapes carry one connection, and their
	// caller fills the cwnd column itself from that one connection.
	if !instrumented || mode == BenchMultiStreams || mode == BenchMultiStreamsSerial {
		stats.PacketsLost = nil
		stats.MeanCwnd = nil
	} else {
		mean := cwndSum / uint64(len(perFlow))
		stats.MeanCwnd = &mean
	}
	stats.TotalBytes = stats.SentBytes + stats.ReceivedBytes
	if wall > 0 {
		stats.ThroughputMiBPerSec = float64(stats.TotalBytes) / wall.Seconds() / (1 << 20)
	}
	return stats, nil
}

// FormatBenchMultiStats renders one aggregate line plus the per-flow cwnd
// column, so an ablation log shows the aggregate AND its parts.
func FormatBenchMultiStats(s BenchMultiStats) string {
	line := fmt.Sprintf("mode=%s flows=%d size_per_flow=%s wall=%s aggregate=%.2fMiB/s total=%s lost=",
		s.Mode, s.Flows, benchMiB(s.SizePerFlow), s.Duration.Round(time.Millisecond),
		s.ThroughputMiBPerSec, benchMiB(s.TotalBytes))
	if s.PacketsLost == nil {
		line += "n/a"
	} else {
		line += fmt.Sprintf("%d", *s.PacketsLost)
	}
	line += " cwnd_mean_per_flow=["
	for i, c := range s.PerFlowCwndMean {
		if i > 0 {
			line += " "
		}
		line += fmt.Sprintf("%dKiB", c>>10)
	}
	line += "]"
	return line
}

func benchMiB(b int64) string {
	return fmt.Sprintf("%.1fMiB", float64(b)/(1<<20))
}
