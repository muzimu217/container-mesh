// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package mesh

// THE CAPTURE APPARATUS for the E4 wire guard.
//
// WHAT THIS IS. A real packet capture: libpcap's own file format, written
// by tcpdump, read back and decoded here. Nothing in this file knows about
// the mesh — it is a generic "did these bytes cross the wire in the clear"
// instrument, and the guard that USES it is the one that knows what the
// bytes should have looked like.
//
// WHY IT EXISTS. The E4 criterion asks for a NIC capture: the plaintext
// must appear ZERO times, and there must be a POSITIVE CONTROL proving the
// capture can see plaintext when plaintext is there. The repository had
// neither — only in-process doubles that read the bytes on a pipe.
//
// WHY A HAND-ROLLED READER. The format is a fixed 24-byte global header
// followed by per-packet headers and payloads, and the only thing this
// needs from it is "give me the TCP payload bytes of every packet, in
// order, per flow". Pulling in a pcap library for that would add a
// dependency to a repository whose CI runs `go mod download` on every
// push, for a format that is deliberately frozen.
//
// THE REASSEMBLY IS NOT OPTIONAL. A TCP stream is a byte stream: the
// marker can straddle a segment boundary, and a guard that searched each
// packet's payload separately would MISS a plaintext that happened to be
// split — which is exactly the kind of miss that makes a guard look green
// while it is blind. So the segments are merged by sequence number before
// the search, and the search is over the reassembled stream.
//
// WHAT THE REASSEMBLY DOES NOT DO. It does not handle sequence-number
// wraparound (a 4 GiB transfer would wrap; the test moves kilobytes), and
// it does not re-request a gap (a gap is a lost segment, and the bytes
// after it are still searched, so a marker straddling a gap is found as
// long as it does not straddle the gap itself).

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"sort"
)

// wirePcap is a decoded libpcap capture file.
type wirePcap struct {
	// linkType is the datalink type of the capture (the global header's
	// last field). 1 is Ethernet, which is what tcpdump reports for a
	// Linux loopback capture.
	linkType uint32
	// packets holds each captured packet's bytes, in capture order.
	packets [][]byte
	// path is where the file was read from. It is reported so a failure
	// can be looked at.
	path string
}

// wireReadPcap reads and decodes a libpcap capture file.
//
// It accepts both byte orders and both timestamp precisions, because
// libpcap writes the native order of the machine that produced the file
// and this reader must not depend on which one that was.
func wireReadPcap(path string) (*wirePcap, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(raw) < 24 {
		return nil, fmt.Errorf("mesh: the capture file is %d bytes, too short to hold a pcap header", len(raw))
	}
	var order binary.ByteOrder
	switch binary.BigEndian.Uint32(raw[0:4]) {
	case 0xa1b2c3d4:
		order = binary.BigEndian
	case 0xd4c3b2a1:
		order = binary.LittleEndian
	case 0xa1b23c4d:
		order = binary.BigEndian
	case 0x4d3cb2a1:
		order = binary.LittleEndian
	default:
		return nil, fmt.Errorf("mesh: the capture file does not start with a pcap magic number (%08x)", raw[0:4])
	}
	p := &wirePcap{
		linkType: order.Uint32(raw[20:24]),
		path:     path,
	}
	off := 24
	for off+16 <= len(raw) {
		incl := int(order.Uint32(raw[off+8 : off+12]))
		off += 16
		if incl < 0 || off+incl > len(raw) {
			// A truncated tail: a capture that was still being written
			// when the reader looked. Everything before it is intact.
			break
		}
		pkt := make([]byte, incl)
		copy(pkt, raw[off:off+incl])
		p.packets = append(p.packets, pkt)
		off += incl
	}
	return p, nil
}

// wireTCPSegment is one TCP segment's payload, with its sequence number.
type wireTCPSegment struct {
	seq     uint32
	payload []byte
}

// wireTCPFlow is one direction of one TCP conversation.
type wireTCPFlow struct {
	// key names the flow: "srcIP:srcPort->dstIP:dstPort".
	key string
	// segs are the payloads, in capture order.
	segs []wireTCPSegment
}

// reassembled merges the flow's segments into one byte stream.
//
// Overlapping segments (a retransmission) contribute only their new
// bytes, and a segment that starts before the stream's current end and
// ends after it contributes its tail. A GAP (a segment that starts after
// the current end) is not an error: the bytes after it are still appended,
// so a marker that does not straddle the gap is still found.
func (f *wireTCPFlow) reassembled() []byte {
	segs := make([]wireTCPSegment, len(f.segs))
	copy(segs, f.segs)
	sort.Slice(segs, func(i, j int) bool { return segs[i].seq < segs[j].seq })
	var out []byte
	var next uint32
	haveNext := false
	for _, s := range segs {
		if len(s.payload) == 0 {
			continue
		}
		if !haveNext {
			next = s.seq
			haveNext = true
		}
		if s.seq >= next {
			out = append(out, s.payload...)
			next = s.seq + uint32(len(s.payload))
			continue
		}
		end := s.seq + uint32(len(s.payload))
		if end > next {
			out = append(out, s.payload[next-s.seq:]...)
			next = end
		}
	}
	return out
}

// wireUDPPacket is one captured UDP datagram.
type wireUDPPacket struct {
	src     net.IP
	dst     net.IP
	sport   uint16
	dport   uint16
	payload []byte
}

// tcpFlows decodes every TCP flow in the capture.
func (p *wirePcap) tcpFlows() []*wireTCPFlow {
	flows := map[string]*wireTCPFlow{}
	for _, pkt := range p.packets {
		d, ok := wireDecodePacket(p.linkType, pkt)
		if !ok || d.proto != wireProtoTCP || len(d.payload) == 0 {
			continue
		}
		key := fmt.Sprintf("%s:%d->%s:%d", d.src, d.sport, d.dst, d.dport)
		f, ok := flows[key]
		if !ok {
			f = &wireTCPFlow{key: key}
			flows[key] = f
		}
		f.segs = append(f.segs, wireTCPSegment{seq: d.seq, payload: d.payload})
	}
	out := make([]*wireTCPFlow, 0, len(flows))
	for _, f := range flows {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].key < out[j].key })
	return out
}

// udpPackets returns every captured UDP datagram.
func (p *wirePcap) udpPackets() []wireUDPPacket {
	var out []wireUDPPacket
	for _, pkt := range p.packets {
		d, ok := wireDecodePacket(p.linkType, pkt)
		if !ok || d.proto != wireProtoUDP {
			continue
		}
		out = append(out, wireUDPPacket{
			src: d.src, dst: d.dst, sport: d.sport, dport: d.dport, payload: d.payload,
		})
	}
	return out
}

// tcpPortCount reports how many captured TCP packets involve the given
// port, in either direction.
//
// It is the NON-VACUITY check. "The plaintext was not found" is only
// meaningful if the capture actually held the traffic: a capture of the
// wrong interface, or one that started too late, holds nothing and would
// report "not found" for everything. So the guard asserts that the port
// it expected the traffic on WAS seen.
func (p *wirePcap) tcpPortCount(port uint16) int {
	n := 0
	for _, pkt := range p.packets {
		d, ok := wireDecodePacket(p.linkType, pkt)
		if !ok || d.proto != wireProtoTCP {
			continue
		}
		if d.sport == port || d.dport == port {
			n++
		}
	}
	return n
}

// udpPortCount reports how many captured UDP packets involve the given
// port, in either direction.
//
// The NON-VACUITY check for the QUIC path: the relay's legs are UDP, so
// without this a "0 plaintexts" verdict on the shipped path would be
// indistinguishable from "the capture saw no UDP at all".
func (p *wirePcap) udpPortCount(port uint16) int {
	n := 0
	for _, pkt := range p.packets {
		d, ok := wireDecodePacket(p.linkType, pkt)
		if !ok || d.proto != wireProtoUDP {
			continue
		}
		if d.sport == port || d.dport == port {
			n++
		}
	}
	return n
}

// find reports whether the needle appears in any TCP stream or any UDP
// payload of the capture, and names where it was found.
//
// It returns the name of the stream or "udp packet N" that held it. A
// caller that wants to say WHERE the plaintext was must be able to say
// so, or the finding is not actionable.
func (p *wirePcap) find(needle []byte) (string, bool) {
	for _, f := range p.tcpFlows() {
		if bytes.Contains(f.reassembled(), needle) {
			return f.key, true
		}
	}
	for i, d := range p.udpPackets() {
		if bytes.Contains(d.payload, needle) {
			return fmt.Sprintf("udp packet %d (%s:%d->%s:%d)", i+1, d.src, d.sport, d.dst, d.dport), true
		}
	}
	return "", false
}

// The IP protocol numbers this reader cares about.
const (
	wireProtoTCP = 6
	wireProtoUDP = 17
)

// wireDecodedPacket is one decoded captured packet.
type wireDecodedPacket struct {
	src     net.IP
	dst     net.IP
	proto   int
	payload []byte
	sport   uint16
	dport   uint16
	seq     uint32
}

// wireDecodePacket decodes one captured packet down to its transport
// payload.
//
// The link layer is one of the handful libpcap produces: Ethernet (1),
// BSD loopback (0), Linux cooked v1 (113), Linux cooked v2 (276) or raw
// IP (101). The network layer is IPv4 or IPv6.
//
// It returns the source and destination addresses, the IP protocol
// number, the transport payload, the transport ports and the TCP
// sequence number (zero for UDP).
func wireDecodePacket(linkType uint32, pkt []byte) (wireDecodedPacket, bool) {
	var d wireDecodedPacket
	body := pkt
	switch linkType {
	case 1: // EN10MB (Ethernet) — what tcpdump reports for a Linux loopback capture.
		if len(body) < 14 {
			return d, false
		}
		ethType := binary.BigEndian.Uint16(body[12:14])
		off := 14
		for ethType == 0x8100 || ethType == 0x88a8 { // VLAN tags.
			if len(body) < off+4 {
				return d, false
			}
			ethType = binary.BigEndian.Uint16(body[off+2 : off+4])
			off += 4
		}
		if ethType != 0x0800 && ethType != 0x86dd {
			return d, false
		}
		body = body[off:]
	case 0: // NULL (BSD loopback): a 4-byte address family.
		if len(body) < 4 {
			return d, false
		}
		body = body[4:]
	case 113: // LINUX_SLL: a 16-byte cooked header.
		if len(body) < 16 {
			return d, false
		}
		protoType := binary.BigEndian.Uint16(body[14:16])
		if protoType != 0x0800 && protoType != 0x86dd {
			return d, false
		}
		body = body[16:]
	case 276: // LINUX_SLL2: a 20-byte cooked header.
		if len(body) < 20 {
			return d, false
		}
		protoType := binary.BigEndian.Uint16(body[0:2])
		if protoType != 0x0800 && protoType != 0x86dd {
			return d, false
		}
		body = body[20:]
	case 101: // RAW: the packet IS the IP packet.
	default:
		return d, false
	}

	if len(body) < 1 {
		return d, false
	}
	switch body[0] >> 4 {
	case 4: // IPv4
		if len(body) < 20 {
			return d, false
		}
		ihl := int(body[0]&0x0f) * 4
		if ihl < 20 || len(body) < ihl {
			return d, false
		}
		d.proto = int(body[9])
		d.src = net.IP(append([]byte(nil), body[12:16]...))
		d.dst = net.IP(append([]byte(nil), body[16:20]...))
		body = body[ihl:]
	case 6: // IPv6
		if len(body) < 40 {
			return d, false
		}
		d.proto = int(body[6])
		d.src = net.IP(append([]byte(nil), body[8:24]...))
		d.dst = net.IP(append([]byte(nil), body[24:40]...))
		body = body[40:]
	default:
		return d, false
	}

	switch d.proto {
	case wireProtoTCP:
		if len(body) < 20 {
			return d, false
		}
		d.sport = binary.BigEndian.Uint16(body[0:2])
		d.dport = binary.BigEndian.Uint16(body[2:4])
		d.seq = binary.BigEndian.Uint32(body[4:8])
		dataOff := int(body[12]>>4) * 4
		if dataOff < 20 || len(body) < dataOff {
			return d, false
		}
		d.payload = body[dataOff:]
	case wireProtoUDP:
		if len(body) < 8 {
			return d, false
		}
		d.sport = binary.BigEndian.Uint16(body[0:2])
		d.dport = binary.BigEndian.Uint16(body[2:4])
		d.payload = body[8:]
	default:
		return d, false
	}
	return d, true
}
