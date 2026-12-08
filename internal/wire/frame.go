// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

// Package wire defines the binary framing used between two container-mesh peers.
//
// Every frame travels inside an encrypted envelope (see package secure) and is
// carried by the relay as an opaque binary WebSocket message. The relay never
// parses these bytes.
package wire

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// Version is the on-the-wire protocol version. Bump on any incompatible change.
const Version = 1

// MaxPayload is the largest payload a single frame may carry.
const MaxPayload = 1 << 20 // 1 MiB

// FrameType identifies what a frame means.
type FrameType uint8

const (
	// FrameHello is exchanged right after the encrypted channel is up. It
	// carries the protocol version and a human readable peer name.
	FrameHello FrameType = iota + 1
	// FrameMsg is a small user message. Payload is raw UTF-8 text.
	FrameMsg
	// FrameFileOffer announces a file: name, size, sha256.
	FrameFileOffer
	// FrameFileAccept accepts an offer and states where to resume from.
	FrameFileAccept
	// FrameFileReject rejects an offer with a reason string.
	FrameFileReject
	// FrameFileChunk carries file bytes: offset(8) || data.
	FrameFileChunk
	// FrameFileAck reports durable progress: next-offset(8).
	//
	// Reserved. The current transport is TCP-backed WebSocket, which already
	// guarantees ordered, reliable delivery, so per-chunk acknowledgement would
	// add round trips for nothing. The type is defined so a future UDP/QUIC
	// data plane can negotiate real backpressure without a version bump.
	FrameFileAck
	// FrameFileDone tells the receiver all bytes were sent: sha256(32).
	FrameFileDone
	// FrameFileResult reports the receiver's verification result.
	FrameFileResult
	// FrameError reports a protocol level error.
	FrameError
	// FramePing is a keepalive.
	FramePing
	// FramePong answers FramePing.
	FramePong
	// FrameP2POffer advertises this peer's UDP candidates and session id.
	// It travels inside the encrypted channel, so the relay cannot forge or
	// rewrite candidates to force traffic through itself.
	FrameP2POffer
	// FrameP2PAnswer reports the peer's candidates (and, after punching, the
	// address that worked).
	FrameP2PAnswer
	// FrameMuxStart is the barrier that ends bootstrap mode. Each side sends
	// one after the direct-path negotiation finishes; from the moment both have
	// arrived, every frame is FrameStreamData and the record pump owns the
	// channel.
	FrameMuxStart
	// FrameStreamData carries opaque bytes of the multiplexed byte stream. The
	// Stream field is deliberately left zero: multiplexing belongs to yamux, and
	// reusing wire.Frame.Stream would create a second, conflicting stream id.
	FrameStreamData
	// FrameForwardListen asks the peer to host listeners for -R. Payload is
	// JSON {"specs":[{"id","host","port"}]}.
	//
	// It travels on the control stream, not on a stream of its own: it is a
	// one-shot control message, and peer.Session already dispatches by type.
	FrameForwardListen
	// FrameForwardListenResult answers it. Payload is JSON
	// {"results":[{"id","status","message"}]}.
	FrameForwardListenResult
	// FrameMeshRelayOpen asks the relay member (the "trunk") to relay a
	// session from one member to another. It is the mesh's own relay, not
	// the pairing relay: the requester and the target are two DIFFERENT
	// members, and the trunk is a third member that forwards between them.
	//
	// Appended at the end on purpose: the numbers of the frames above are
	// on the wire, and a peer dispatches on the type byte.
	FrameMeshRelayOpen
	// FrameMeshRelayAnswer answers FrameMeshRelayOpen: granted or refused,
	// with a reason the requester can show.
	FrameMeshRelayAnswer
	// FrameMeshRelayData carries the opaque bytes of a relayed session.
	//
	// It is the DATA plane of the mesh's own relay: the trunk moves these
	// bytes between two other members without being able to read them (the
	// end-to-end layer is inside the payload). The Stream field carries
	// the relay session id, so several relays can share one connection
	// without their bytes getting mixed up.
	//
	// Appended at the end on purpose: the numbers of the frames above are
	// on the wire, and a peer dispatches on the type byte.
	FrameMeshRelayData
	// FrameMeshRelayClose tears a relayed session down. Payload is JSON
	// {"reason":"..."}.
	//
	// It exists as its own type (rather than as a flag on the data frame)
	// so a close is never mistaken for data, and so a peer that sees a
	// close can drop the session without having to parse a payload.
	FrameMeshRelayClose
	// FrameMeshRelayHello carries the END-TO-END handshake of a relayed
	// session: the ephemeral public key of one end, its device ID, a
	// timestamp and a signature over the transcript.
	//
	// It is a separate type from the data frame on purpose: the handshake
	// is exchanged ONCE per session and in the clear (it is not secret —
	// it is signed), while the data frames carry ciphertext. Letting the
	// two share a type would make the first frame of a session ambiguous.
	FrameMeshRelayHello
	// FrameMeshRelayJoin announces that a member is connected to the
	// anchor and is willing to RECEIVE relayed sessions.
	//
	// It is what makes a pure-outbound member reachable: it dials the
	// anchor (it has no inbound port of its own) and stays connected, and
	// the anchor opens the relay stream back to it over that connection.
	// Payload is JSON {"device":"<deviceID>"}.
	FrameMeshRelayJoin
	// FrameMeshRelayStreamDone tells the member that ONE relayed
	// session's stream on its join connection is over. The payload is
	// that stream's QUIC stream id: 8 bytes, big endian, nothing else —
	// no flags, no meta block.
	//
	// It is the trunk's RECEIPT for a finished relay. The member's join
	// loop reads it and cancels the named stream's receive side, which
	// is the only way that stream can complete when nobody on the
	// member consumes its end: the relayed session's handler may have
	// returned long before the trunk's FIN arrived, and a stream whose
	// end nobody reads is never deleted, so its credit never comes back
	// — after a hundred relays to one member the trunk could no longer
	// open the hundred and first.
	//
	// It travels on the join's CONTROL stream only. It never appears on
	// a relayed session's stream and never in the handshake sequence: a
	// peer that finds it there tears the flow down, and that is exactly
	// where it must never be.
	//
	// A peer that does not know the type reads a record with an unknown
	// type byte and does with it what it does with every unknown
	// record: nothing. That is what makes the type safe to add without
	// a version bump — and the type is appended at the end on purpose:
	// the numbers of the frames above are on the wire, and a peer
	// dispatches on the type byte.
	FrameMeshRelayStreamDone
)

// MaxStreamData bounds one FrameStreamData payload.
//
// 32 KiB, not peer.ChunkSize's 512 KiB. The 512 KiB figure came from loopback
// throughput (D11: 539.3 vs 211.9 MiB/s), and optimising for it makes every
// other stream on the connection wait behind a whole record: 250 ms on a
// 2 MiB/s link versus 15.6 ms here. AEAD still runs at 1408 MB/s at this size
// [measured], so nothing is lost by shrinking it — the write side recovers the
// syscall count by batching 16 records into one transport write.
const MaxStreamData = 32 << 10

// String makes logs readable.
func (t FrameType) String() string {
	switch t {
	case FrameHello:
		return "hello"
	case FrameMsg:
		return "msg"
	case FrameFileOffer:
		return "file-offer"
	case FrameFileAccept:
		return "file-accept"
	case FrameFileReject:
		return "file-reject"
	case FrameFileChunk:
		return "file-chunk"
	case FrameFileAck:
		return "file-ack"
	case FrameFileDone:
		return "file-done"
	case FrameFileResult:
		return "file-result"
	case FrameError:
		return "error"
	case FramePing:
		return "ping"
	case FramePong:
		return "pong"
	case FrameP2POffer:
		return "p2p-offer"
	case FrameP2PAnswer:
		return "p2p-answer"
	case FrameMuxStart:
		return "mux-start"
	case FrameStreamData:
		return "stream-data"
	case FrameForwardListen:
		return "forward-listen"
	case FrameForwardListenResult:
		return "forward-listen-result"
	case FrameMeshRelayOpen:
		return "mesh-relay-open"
	case FrameMeshRelayAnswer:
		return "mesh-relay-answer"
	case FrameMeshRelayData:
		return "mesh-relay-data"
	case FrameMeshRelayClose:
		return "mesh-relay-close"
	case FrameMeshRelayHello:
		return "mesh-relay-hello"
	case FrameMeshRelayJoin:
		return "mesh-relay-join"
	case FrameMeshRelayStreamDone:
		return "mesh-relay-stream-done"
	default:
		return fmt.Sprintf("frame(%d)", uint8(t))
	}
}

// HeaderSize is the fixed size of a frame header.
const HeaderSize = 10 // type(1) + flags(1) + stream(4) + length(4)

// Frame is one protocol message.
type Frame struct {
	Type    FrameType
	Flags   uint8
	Stream  uint32
	Payload []byte
}

// ErrFrameTooLarge is returned when a frame claims a payload above MaxPayload.
var ErrFrameTooLarge = errors.New("wire: frame payload too large")

// Encode appends the binary representation of f to dst.
func (f *Frame) Encode(dst []byte) ([]byte, error) {
	if len(f.Payload) > MaxPayload {
		return dst, ErrFrameTooLarge
	}
	var hdr [HeaderSize]byte
	hdr[0] = byte(f.Type)
	hdr[1] = f.Flags
	binary.BigEndian.PutUint32(hdr[2:6], f.Stream)
	binary.BigEndian.PutUint32(hdr[6:10], uint32(len(f.Payload)))
	dst = append(dst, hdr[:]...)
	dst = append(dst, f.Payload...)
	return dst, nil
}

// DecodeFrame reads exactly one frame from r.
func DecodeFrame(r io.Reader) (*Frame, error) {
	var hdr [HeaderSize]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(hdr[6:10])
	if n > MaxPayload {
		return nil, fmt.Errorf("%w: %d bytes", ErrFrameTooLarge, n)
	}
	f := &Frame{
		Type:   FrameType(hdr[0]),
		Flags:  hdr[1],
		Stream: binary.BigEndian.Uint32(hdr[2:6]),
	}
	if n > 0 {
		f.Payload = make([]byte, n)
		if _, err := io.ReadFull(r, f.Payload); err != nil {
			return nil, err
		}
	}
	return f, nil
}

// DecodeFrameBytes decodes a frame from a complete byte slice.
func DecodeFrameBytes(b []byte) (*Frame, error) {
	if len(b) < HeaderSize {
		return nil, fmt.Errorf("wire: short frame: %d bytes", len(b))
	}
	n := binary.BigEndian.Uint32(b[6:10])
	// Check the declared size against the limit before comparing it to the
	// actual buffer length, so an attacker-supplied header is rejected on the
	// cheap test first.
	if n > MaxPayload {
		return nil, fmt.Errorf("%w: %d bytes", ErrFrameTooLarge, n)
	}
	if int(n) != len(b)-HeaderSize {
		return nil, fmt.Errorf("wire: length mismatch: header %d, body %d", n, len(b)-HeaderSize)
	}
	f := &Frame{
		Type:    FrameType(b[0]),
		Flags:   b[1],
		Stream:  binary.BigEndian.Uint32(b[2:6]),
		Payload: b[HeaderSize:],
	}
	return f, nil
}

// ---- Payload helpers -------------------------------------------------------

// ChunkHeaderSize is the offset prefix of a FrameFileChunk payload.
const ChunkHeaderSize = 8

// EncodeChunk builds a file-chunk payload.
func EncodeChunk(offset int64, data []byte) []byte {
	out := make([]byte, ChunkHeaderSize+len(data))
	binary.BigEndian.PutUint64(out[:ChunkHeaderSize], uint64(offset))
	copy(out[ChunkHeaderSize:], data)
	return out
}

// DecodeChunk splits a file-chunk payload.
func DecodeChunk(p []byte) (offset int64, data []byte, err error) {
	if len(p) < ChunkHeaderSize {
		return 0, nil, errors.New("wire: short chunk payload")
	}
	off := binary.BigEndian.Uint64(p[:ChunkHeaderSize])
	if off > 1<<62 {
		return 0, nil, errors.New("wire: chunk offset out of range")
	}
	return int64(off), p[ChunkHeaderSize:], nil
}

// EncodeUint64 is a convenience for single-value payloads.
func EncodeUint64(v uint64) []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, v)
	return b
}

// DecodeUint64 is the inverse of EncodeUint64.
func DecodeUint64(p []byte) (uint64, error) {
	if len(p) != 8 {
		return 0, fmt.Errorf("wire: expected 8 byte payload, got %d", len(p))
	}
	return binary.BigEndian.Uint64(p), nil
}

// FileOffer is the decoded FrameFileOffer payload.
type FileOffer struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// FileAccept is the decoded FrameFileAccept payload.
type FileAccept struct {
	ResumeFrom int64 `json:"resume_from"`
}

// FileResult is the decoded FrameFileResult payload.
type FileResult struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

// P2PCandidate is one address a peer might be reachable at.
type P2PCandidate struct {
	Addr string `json:"addr"`
	Kind string `json:"kind"` // local | stun
}

// P2POffer is the decoded FrameP2POffer payload.
type P2POffer struct {
	// SessionID isolates this attempt from other sessions on the same port.
	SessionID uint64 `json:"sid"`
	// Candidates are addresses to punch toward, highest priority first.
	Candidates []P2PCandidate `json:"candidates"`
	// Nonce lets each side derive the same conn id without another round trip.
	Nonce string `json:"nonce,omitempty"`
}

// P2PAnswer is the decoded FrameP2PAnswer payload.
type P2PAnswer struct {
	SessionID  uint64         `json:"sid"`
	Candidates []P2PCandidate `json:"candidates"`
	// Chosen is set by the side that completed punching: the address that
	// answered, so the peer knows where to send data.
	Chosen string `json:"chosen,omitempty"`
	// OK reports whether the sender believes a direct path is established.
	OK bool `json:"ok"`
}
