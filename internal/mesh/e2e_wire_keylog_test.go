// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

//go:build linux

package mesh

// THE E4 STRIPPING GUARD: take the TLS layer OFF the shipped relay path
// with the real handshake keys, and attribute the absence of business
// plaintext to the END-TO-END SEAL rather than to TLS.
//
// THE GAP THIS CLOSES. The existing three-arm guard
// (TestWireCaptureFindsNoPlaintextOnTheRelayDataPath) captures the shipped
// QUIC/TLS path and finds the marker 0 times — and its mutation experiment
// (docs/ROUND-LOG.md Round 132 §二) showed that removing the seal's
// AES-GCM does NOT change that: Arm A stayed at 0 hits under the mutation,
// because TLS hides everything below it. So Arm A's "0 hits" has two
// possible readings — "the seal holds" and "TLS would hide the plaintext
// anyway" — and a NIC capture alone cannot tell them apart. THE GUARD
// BELOW TELLS THEM APART: it logs the TLS session secrets through the
// product's own handshakes, takes the TLS layer off the capture with
// those keys (the standard QUIC interop workflow: pcap + NSS keylog +
// tshark), and looks at what is INSIDE.
//
// THE HOOK. Every mesh direct-link and trunk TLS handshake in the
// repository is built by deviceTLS (internal/mesh/direct.go). The guard
// publishes an io.Writer to the package-level tlsKeyLogHook, and
// deviceTLS — and only deviceTLS, at one nil check — hands it to
// crypto/tls as KeyLogWriter, so every handshake on the trunk path writes
// its secrets in NSS keylog format. In a production binary nothing is
// installed: no environment switch, no writer, no key ever reaches a
// disk. Known boundary, recorded in the design (docs/ROUND-LOG.md §68⑤):
// the p2pquic package (its own TLS setup) and the relay WSS client are
// NOT covered by the hook — what this guard claims is the TRUNK path,
// which is what E4's criterion is about, and the shipped-relay fixture
// below exercises exactly that path end to end.
//
// TWO ARMS, ONE CAPTURE, ONE KEYLOG.
//
//	ARM 1 — the shipped carrier, the REAL seal: after stripping TLS the
//	        marker must still NOT appear, because it is sealed INSIDE the
//	        relay frame. Its 0-hit is now attributable: the same capture,
//	        the same keys, the same analyzer CAN see into the frames.
//
//	ARM 2 — the shipped carrier with the seal NEUTRALIZED in-process
//	        (wireNeutralizeSeal, the same identity AEAD the cleartext
//	        guard's positive control uses): after stripping TLS the marker
//	        MUST appear — the relay frame carries the plaintext, and the
//	        stripped capture must see it. This is the positive control:
//	        it proves the stripping analyzer is not blind, which is what
//	        makes Arm 1's 0-hit worth something.
//
// Arm 1 + Arm 2 together say: with the TLS layer removed and the keys in
// the analyst's hands, the only thing standing between the business
// payload and the wire is the end-to-end seal — not TLS. That closes the
// ambiguity Round 132 exposed.
//
// THE STRUCTURE ASSERTIONS. A 0-hit could also mean "we looked at
// nothing". So Arm 1 also asserts, over the stripped bytes, that the
// RELAY FRAME STRUCTURE is plainly visible: the 0xC7 magic and the relay
// frame type bytes, the OPEN record carrying From and To, and the length
// invariant of the seal — one FrameMeshRelayData record whose payload is
// exactly the marker plus 28 bytes (the 12-byte nonce and the 16-byte
// GCM tag), opening with the zero nonce of a fresh counter. The analyst
// sees the frames, sees who they are for, sees their lengths — and still
// does not see the plaintext.
//
// THE DEVICE-ERROR DISCIPLINE. The apparatus can fail in ways that would
// masquerade as a pass: a keys.log that never received a traffic secret,
// a decryption that yields nothing. Those are DEVICE ERRORS, numbered as
// the guard's exit-code semantics (0 = found, 1 = not found, 2 = device
// error), and a device error FAILS the guard loudly — it is never allowed
// to become a green "not found".

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/muzimu217/container-mesh/internal/wire"
)

// ---------------------------------------------------------------------------
// THE KEYLOG SINK.
//
// The writer the handshakes log their secrets to.
//
// crypto/tls treats a KeyLogWriter error as FATAL TO THE HANDSHAKE. The
// sink's contract is therefore: NEVER return an error. If the file write
// fails for any reason — the file is closed under a late handshake
// goroutine, the disk is full — the handshake must still succeed; losing
// keylog lines may invalidate the EVIDENCE, never the PRODUCT.
// ---------------------------------------------------------------------------

type wireKeylogSink struct {
	mu   sync.Mutex
	file *os.File
	// n counts the bytes the handshakes handed the sink, so the guard
	// can assert the hook actually FIRED.
	n int
}

func (s *wireKeylogSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.n += len(p)
	if s.file != nil {
		// The error is swallowed ON PURPOSE — see the type comment.
		_, _ = s.file.Write(p)
	}
	return len(p), nil
}

func (s *wireKeylogSink) written() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.n
}

func (s *wireKeylogSink) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file != nil {
		_ = s.file.Close()
		s.file = nil
	}
}

// wireInstallKeylogHook installs the sink as the package's TLS keylog
// hook and registers its removal. The file is opened by the caller.
func wireInstallKeylogHook(t *testing.T, sink *wireKeylogSink) {
	t.Helper()
	var w io.Writer = sink
	tlsKeyLogHook.Store(&w)
	t.Cleanup(func() {
		tlsKeyLogHook.Store(nil)
		sink.close()
	})
}

// ---------------------------------------------------------------------------
// THE STRIPPING ANALYZER.
//
// tshark + the keylog: the standard QUIC interop-decryption workflow. The
// artifacts (pcap + keys.log) are real files kept for human review, and
// the analysis is a real tshark run over them — not an in-process
// reconstruction of what Wireshark would say.
// ---------------------------------------------------------------------------

// The tshark fields that carry the decrypted QUIC stream bytes: per
// packet, one row per STREAM frame, naming the UDP flow (which pins the
// QUIC connection), the stream id, the byte offset in that stream, and
// the frame's decrypted payload.
const (
	wireStripFieldUDPStream = "udp.stream"
	wireStripFieldStreamID  = "quic.stream.stream_id"
	wireStripFieldOffset    = "quic.stream.offset"
	wireStripFieldData      = "quic.stream_data"
)

// wireStrippedStream is one decrypted QUIC stream, reassembled by offset.
type wireStrippedStream struct {
	label string
	data  []byte
}

// wireStrippingVerdict is the result of one marker search over the
// stripped bytes, numbered as the guard's exit codes.
type wireStrippingVerdict int

const (
	wireStrippingFound       wireStrippingVerdict = 0 // the marker IS in the stripped layer
	wireStrippingNotFound    wireStrippingVerdict = 1 // the marker is not
	wireStrippingDeviceError wireStrippingVerdict = 2 // the apparatus itself is broken
)

// wireStripTshark runs tshark over the capture with the keylog and
// returns the decrypted streams, reassembled per (UDP flow, QUIC stream)
// by byte offset — the same discipline as the pcap reader's TCP
// reassembly: a marker is allowed to straddle a STREAM frame boundary.
func wireStripTshark(t *testing.T, pcapPath, keylogPath string) ([]wireStrippedStream, error) {
	t.Helper()
	tsharkPath, err := exec.LookPath("tshark")
	if err != nil {
		return nil, fmt.Errorf("tshark is not on PATH (the E4 stripping guard needs it to take the TLS layer off): %w", err)
	}
	cmd := exec.Command(tsharkPath,
		"-r", pcapPath,
		"-o", "tls.keylog_file:"+keylogPath,
		"-Y", "quic.stream_data",
		"-T", "fields",
		"-e", wireStripFieldUDPStream,
		"-e", wireStripFieldStreamID,
		"-e", wireStripFieldOffset,
		"-e", wireStripFieldData,
		"-E", "separator=\t",
		"-E", "occurrence=a",
		"-E", "aggregator=;",
		"-E", "quote=n",
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("tshark failed: %v: %s", err, strings.TrimSpace(stderr.String()))
	}

	// chunks[flow] collects one decrypted fragment per (offset, bytes).
	type fragment struct {
		off  uint64
		data []byte
	}
	chunks := map[string][]fragment{}
	for _, line := range strings.Split(stdout.String(), "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) != 4 {
			return nil, fmt.Errorf("tshark row has %d fields, want 4: %q", len(parts), line)
		}
		ids := strings.Split(parts[1], ";")
		offs := strings.Split(parts[2], ";")
		datas := strings.Split(parts[3], ";")
		if len(ids) != len(datas) {
			return nil, fmt.Errorf("tshark row's stream-id and data lists disagree (%d vs %d): %q", len(ids), len(datas), line)
		}
		for i := range ids {
			data, derr := hex.DecodeString(strings.ReplaceAll(datas[i], ":", ""))
			if derr != nil {
				return nil, fmt.Errorf("tshark row's stream data is not hex (%q): %v", datas[i], derr)
			}
			if len(data) == 0 {
				continue
			}
			var off uint64
			if i < len(offs) {
				off, _ = strconv.ParseUint(strings.TrimSpace(offs[i]), 10, 64)
			}
			label := "udp.stream " + parts[0] + " quic stream " + ids[i]
			chunks[label] = append(chunks[label], fragment{off: off, data: data})
		}
	}

	var out []wireStrippedStream
	for _, label := range wireSortedKeys(chunks) {
		frs := chunks[label]
		sort.Slice(frs, func(i, j int) bool { return frs[i].off < frs[j].off })
		var buf []byte
		for _, fr := range frs {
			if uint64(len(buf)) >= fr.off+uint64(len(fr.data)) {
				continue // already covered: a retransmission of seen bytes
			}
			if fr.off > uint64(len(buf)) {
				// A gap stays a gap (the bytes after it are still
				// searched); stream data on a QUIC stream is ordered, so
				// gaps here mean lost packets, which loopback does not
				// produce.
				buf = append(buf, make([]byte, fr.off-uint64(len(buf)))...)
			}
			buf = append(buf, fr.data[uint64(len(buf))-fr.off:]...)
		}
		if len(buf) > 0 {
			out = append(out, wireStrippedStream{label: label, data: buf})
		}
	}
	return out, nil
}

// wireSortedKeys returns the map's keys in a stable order, so the guard's
// verdicts do not depend on Go's map iteration order.
func wireSortedKeys[V any](m map[string][]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// wireStrippingSearch looks for one marker over the stripped streams and
// returns the exit-code verdict with the place it was found.
func wireStrippingSearch(streams []wireStrippedStream, marker []byte) (wireStrippingVerdict, string) {
	if len(streams) == 0 {
		return wireStrippingDeviceError, "the stripped capture holds no decrypted stream data at all"
	}
	for _, s := range streams {
		if bytes.Contains(s.data, marker) {
			return wireStrippingFound, s.label
		}
	}
	return wireStrippingNotFound, ""
}

// ---------------------------------------------------------------------------
// THE RELAY-FRAME READER.
//
// What the analyst sees in the stripped bytes, so a 0-hit is a
// looked-and-did-not-find rather than a blind spot: the relay frames are
// plainly visible once TLS is off — their magic, their type bytes, who
// they are for, and how long their sealed payloads are.
// ---------------------------------------------------------------------------

// The seal's own overhead on the wire (internal/mesh/session.go): Seal
// prepends the 12-byte counter nonce and the AEAD appends the 16-byte GCM
// tag, so one sealed payload is exactly len(plaintext) + 28.
const (
	wireSealNonceSize = 12
	wireSealOverhead  = wireSealNonceSize + 16
)

// wireRelayFrameSpan is one byte span of a stripped stream that parses as
// a binary relay frame (relayframe.go's 24-byte fixed header + meta +
// payload).
type wireRelayFrameSpan struct {
	stream  string
	off     int
	typ     uint8
	flags   uint8
	payload []byte
}

// wireRelayFramesIn walks one stripped stream and returns every span that
// parses as a binary relay frame: the 0xC7 magic, version 1, a type the
// product knows, and header lengths that fit the remaining bytes. The
// walk resynchronizes after any byte that is not a frame — the records
// ride length-prefixed, so the 4 prefix bytes between records are simply
// skipped.
func wireRelayFramesIn(stream string, data []byte) []wireRelayFrameSpan {
	var out []wireRelayFrameSpan
	for i := 0; i+relayFrameHeaderSize <= len(data); {
		if data[i] != relayFrameMagic || data[i+1] != relayFrameVersion {
			i++
			continue
		}
		typ := data[i+relayFrameOffType]
		if typ == 0 || typ > uint8(wire.FrameMeshRelayStreamDone) {
			i++
			continue
		}
		metaLen := binary.BigEndian.Uint32(data[i+relayFrameOffMeta:])
		payloadLen := binary.BigEndian.Uint32(data[i+relayFrameOffPayload:])
		total := relayFrameHeaderSize + int(metaLen) + int(payloadLen)
		if total > len(data)-i {
			i++
			continue
		}
		out = append(out, wireRelayFrameSpan{
			stream:  stream,
			off:     i,
			typ:     typ,
			flags:   data[i+relayFrameOffFlags],
			payload: data[i+relayFrameHeaderSize+int(metaLen) : i+total],
		})
		i += total
	}
	return out
}

// wireAllZero reports whether every byte is zero.
func wireAllZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

// ---------------------------------------------------------------------------
// THE GUARD.
// ---------------------------------------------------------------------------

// TestWireKeylogStripsTLSAndFindsPlaintextOnlyWhereTheSealIsGone is the
// E4 stripping guard. See the file comment for the two arms and the
// attribution they close.
//
// ★ ★ THE MUTATION THAT MAKES THIS GUARD GO RED. ★ ★
//
// MUTATION: strip the AES-GCM from the E2E seal — in a SCRATCH COPY of the
// tree, neutralize Seal/Open (internal/mesh/session.go, the relayRecord
// seal/open pair) so frames keep their nonce framework but the payload
// goes through unchanged. Apply it to BOTH ends (the requester and the
// target run the same file).
//
// Under that mutation ARM 1 (the shipped carrier with the real seal)
// FAILS: the marker "CMESH-E4-PLAINTEXT-CANARY-…" IS found in the
// TLS-decrypted stream data — the guard's own verdict line reads
// "THE PLAINTEXT WAS UNDER TLS … the end-to-end seal is the only thing
// left between the business payload and the wire — and it did not hold."
// Measured 2026-12-07 on golang:1.24 Linux (tcpdump + tshark 4.4.19):
// test FAIL at 1.82s, exit code 1, while ARM 2 in the same run still
// passes — the red is the seal mutation's doing, not a broken harness.
//
// ★ AND THE CONTROL RUN BEFORE THE MUTATION: the unmutated tree passes
// both arms (ARM 1: marker 0 times in the decrypted layer, relay frames
// readable, length invariant intact; ARM 2: marker found), so the red
// above is attributable to the mutation alone. A mutation that leaves
// this guard GREEN would mean the guard does not actually depend on the
// seal — exactly the Round 132 ambiguity this file exists to close.
func TestWireKeylogStripsTLSAndFindsPlaintextOnlyWhereTheSealIsGone(t *testing.T) {
	iface := wireCaptureIface()

	marker := wireMarker()
	realMarker := []byte(marker + "-ARM-1-REAL-SEAL")
	neutralMarker := []byte(marker + "-ARM-2-SEAL-NEUTRALIZED")

	dir := t.TempDir()
	keylogPath := filepath.Join(dir, "keys.log")
	sink := &wireKeylogSink{}
	f, err := os.OpenFile(keylogPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatalf("the keylog file could not be opened: %v", err)
	}
	sink.file = f

	// The capture is started BEFORE any traffic, the hook is installed
	// BEFORE any handshake, and both cover EVERY arm in this test.
	capture := wireCaptureStart(t, iface)
	wireInstallKeylogHook(t, sink)

	// ARM 2 — the shipped carrier, the seal neutralized in-process: the
	// positive control. It runs FIRST on purpose: if the stripping
	// analyzer cannot see plaintext that really is inside the frames,
	// nothing else this guard says is worth anything.
	neutralFixture := newWireFixture(t)
	neutralPort := wireShippedRelay(t, neutralFixture, neutralMarker, true)

	// ARM 1 — the shipped carrier, the REAL seal. It runs on the same
	// capture, under the same hook: its relays' handshakes write their
	// secrets into the same keys.log, and the only difference from Arm 2
	// is that its end-to-end layer is the product's own AES-GCM seal.
	realFixture := newWireFixture(t)
	realPort := wireShippedRelay(t, realFixture, realMarker, false)

	path, summary := capture.stop(t)

	p, err := wireReadPcap(path)
	if err != nil {
		t.Fatalf("the capture file could not be read: %v", err)
	}
	t.Logf("the capture file: %s (%d bytes), %d packets", path, wireFileSize(path), len(p.packets))
	t.Logf("tcpdump said: %s", strings.TrimSpace(summary))

	// The artifacts are COPIED out of the test's temporary directories so
	// they survive the test and can be re-analyzed by hand: a pcap plus a
	// keys.log is exactly the evidence bundle a human re-runs tshark on.
	kept := filepath.Join(wireArtifactDir(), fmt.Sprintf("cmesh-e4-keylog-%d.pcap", os.Getpid()))
	if data, rerr := os.ReadFile(path); rerr == nil {
		if werr := os.WriteFile(kept, data, 0o644); werr == nil {
			t.Logf("the capture file was kept at %s", kept)
		}
	}

	// DEVICE CHECKS. Any failure here is exit-code 2: the apparatus is
	// broken, and the guard must say so loudly instead of reporting a
	// green "not found" that would mean nothing.
	if len(p.packets) == 0 {
		t.Fatalf("DEVICE ERROR (exit 2): the capture on %s holds no packets at all (tcpdump said: %s)", iface, strings.TrimSpace(summary))
	}
	if n := p.udpPortCount(neutralPort); n == 0 {
		t.Fatalf("DEVICE ERROR (exit 2): the capture holds no UDP traffic on the relay's port %d, so it was not on the data path", neutralPort)
	}
	if sink.written() == 0 {
		t.Fatalf("DEVICE ERROR (exit 2): the keylog hook never received a byte — no handshake wrote its secrets, so there is nothing to strip TLS with")
	}
	keylogRaw, err := os.ReadFile(keylogPath)
	if err != nil {
		t.Fatalf("DEVICE ERROR (exit 2): the keylog file could not be read back: %v", err)
	}
	if len(keylogRaw) == 0 {
		t.Fatalf("DEVICE ERROR (exit 2): the keylog file is empty although the hook received %d bytes", sink.written())
	}
	// A keys.log without TRAFFIC_SECRET_0 has no 1-RTT keys, and without
	// a 1-RTT key the application data — the relay frames — stays
	// encrypted: the "stripped" capture would be as dark as the raw one.
	if !bytes.Contains(keylogRaw, []byte("TRAFFIC_SECRET_0")) {
		t.Fatalf("DEVICE ERROR (exit 2): the keylog holds no TRAFFIC_SECRET_0 line (%d bytes, %d lines), so the application data cannot be decrypted", len(keylogRaw), bytes.Count(keylogRaw, []byte("\n")))
	}
	t.Logf("the keylog: %s (%d bytes, %d keylog lines, %d TRAFFIC_SECRET_0 lines), the hook received %d bytes",
		keylogPath, len(keylogRaw), bytes.Count(keylogRaw, []byte("\n")),
		bytes.Count(keylogRaw, []byte("TRAFFIC_SECRET_0")), sink.written())
	keptKeys := filepath.Join(wireArtifactDir(), fmt.Sprintf("cmesh-e4-keylog-%d.keys.log", os.Getpid()))
	if werr := os.WriteFile(keptKeys, keylogRaw, 0o644); werr == nil {
		t.Logf("the keylog file was kept at %s", keptKeys)
	}

	// THE STRIP: take the TLS layer off with the real keys.
	streams, err := wireStripTshark(t, path, keylogPath)
	if err != nil {
		t.Fatalf("DEVICE ERROR (exit 2): the stripping analysis failed: %v", err)
	}
	total := 0
	for _, s := range streams {
		total += len(s.data)
	}
	if len(streams) == 0 {
		t.Fatalf("DEVICE ERROR (exit 2): the keylog decryption yielded no stream data — the TLS layer did not come off")
	}
	t.Logf("the stripped capture: %d decrypted streams, %d bytes of plaintext inside TLS", len(streams), total)

	// ARM 2 — the positive control: the marker MUST be there.
	verdict, where := wireStrippingSearch(streams, neutralMarker)
	if verdict == wireStrippingDeviceError {
		t.Fatalf("DEVICE ERROR (exit 2): %s", where)
	}
	if verdict != wireStrippingFound {
		t.Fatalf("ARM 2: THE POSITIVE CONTROL FAILED: the marker %q is NOT in the TLS-decrypted stream data (%d streams, %d bytes). "+
			"The stripping analyzer cannot see plaintext that really rides the relay frames under TLS, so every "+
			"0-hit this guard reports is worthless. keys.log: %s", neutralMarker, len(streams), total, keylogPath)
	}
	t.Logf("ARM 2 (the shipped carrier, the seal neutralized): the marker %q WAS found in the decrypted layer (%s) "+
		"— the stripping analyzer sees plaintext when plaintext is inside the frames", neutralMarker, where)

	// NON-VACUITY for Arm 1's own leg: the capture held its traffic too.
	if n := p.udpPortCount(realPort); n == 0 {
		t.Fatalf("DEVICE ERROR (exit 2): the capture holds no UDP traffic on Arm 1's relay port %d, so its verdict below would be vacuous", realPort)
	}

	// ARM 1 — the shipped carrier with the REAL seal: after the strip the
	// marker must STILL be absent, and NOW the absence is attributable.
	// Arm 2 proved that the same capture, the same keys and the same
	// analyzer see INSIDE the relay frames of the same path; so a 0-hit
	// here can no longer be TLS hiding the plaintext — the TLS layer is
	// gone, its keys are in this test's hands, and what is left between
	// the marker and the analyst is the end-to-end seal alone.
	verdict1, where1 := wireStrippingSearch(streams, realMarker)
	if verdict1 == wireStrippingDeviceError {
		t.Fatalf("DEVICE ERROR (exit 2): %s", where1)
	}
	if verdict1 == wireStrippingFound {
		t.Fatalf("ARM 1: THE PLAINTEXT WAS UNDER TLS: the marker %q appeared in the TLS-decrypted stream data (%s). "+
			"With the TLS layer stripped and the handshake keys public, the end-to-end seal is the only thing left "+
			"between the business payload and the wire — and it did not hold.", realMarker, where1)
	}
	t.Logf("ARM 1 (the shipped carrier, the real seal): the marker %q appeared 0 times in the decrypted layer "+
		"(%d streams, %d bytes) — the silence is the seal's, not TLS's", realMarker, len(streams), total)

	// THE STRUCTURE, so Arm 1's 0-hit is a LOOKED-AND-DID-NOT-FIND. Over
	// the same stripped bytes the analyst must see the relay frames
	// plainly: the 0xC7 records with their type bytes, the OPEN record
	// naming the two ends of the relay — and, for the marker's own
	// record, the seal's length invariant: one FrameMeshRelayData frame
	// whose payload is exactly the marker plus 28 bytes (the 12-byte
	// counter nonce and the 16-byte GCM tag), opening with the all-zero
	// nonce of a fresh counter.
	var frames []wireRelayFrameSpan
	var sawFrom, sawTo bool
	for _, s := range streams {
		frames = append(frames, wireRelayFramesIn(s.label, s.data)...)
		if bytes.Contains(s.data, []byte(realFixture.alice.ID())) {
			sawFrom = true
		}
		if bytes.Contains(s.data, []byte(realFixture.bob.ID())) {
			sawTo = true
		}
	}
	if len(frames) == 0 {
		t.Fatalf("DEVICE ERROR (exit 2): the decrypted layer holds no parsable relay frame although it is plain " +
			"enough to carry Arm 2's marker — the frame reader is broken")
	}
	if !sawFrom || !sawTo {
		t.Fatalf("DEVICE ERROR (exit 2): the relay frames' endpoints are not visible in the decrypted layer "+
			"(From %s seen: %v, To %s seen: %v), so the OPEN record is not readable", realFixture.alice.ID(), sawFrom, realFixture.bob.ID(), sawTo)
	}
	t.Logf("the structure: %d relay frames are readable in the decrypted layer; the OPEN record names "+
		"From=%s and To=%s", len(frames), realFixture.alice.ID(), realFixture.bob.ID())

	dataFrames := 0
	sawSealed := false
	for _, fr := range frames {
		if fr.typ != uint8(wire.FrameMeshRelayData) {
			continue
		}
		dataFrames++
		if len(fr.payload) == len(realMarker)+wireSealOverhead && wireAllZero(fr.payload[:wireSealNonceSize]) {
			sawSealed = true
		}
	}
	if dataFrames == 0 {
		t.Fatalf("DEVICE ERROR (exit 2): the decrypted layer holds no FrameMeshRelayData record although the " +
			"marker crossed it in both arms — the frame reader is broken")
	}
	if !sawSealed {
		t.Fatalf("ARM 1: THE SEAL'S LENGTH INVARIANT IS NOT ON THE WIRE: no FrameMeshRelayData frame in the "+
			"decrypted layer carries a payload of exactly len(marker)+%d = %d bytes opening with the zero nonce "+
			"(%d data frames seen), so the marker did not cross as a sealed record and there is nothing to attribute",
			wireSealOverhead, len(realMarker)+wireSealOverhead, dataFrames)
	}
	t.Logf("the invariant: a FrameMeshRelayData frame carries exactly %d bytes (%d marker + 12 nonce + 16 GCM tag) "+
		"opening with the zero nonce of a fresh counter — sealed, not plaintext", len(realMarker)+wireSealOverhead, len(realMarker))
}
