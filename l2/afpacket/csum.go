// SPDX-License-Identifier: MIT

//go:build linux

package afpacket

import "encoding/binary"

// completeChecksum computes the transport checksum of an IPv4 UDP or TCP
// segment in frame (an Ethernet frame, with up to two VLAN tags) whose
// checksum the kernel left to the hardware (TP_STATUS_CSUMNOTREADY): the
// frame then reads as a network interface would have sent it, and a
// receiver that checks the checksum (package netstack) takes it. Anything
// else, a fragment or a frame cut short, is left as it is.
func completeChecksum(frame []byte) {
	off := 12
	for tags := 0; ; tags++ {
		if len(frame) < off+2 {
			return
		}
		t := binary.BigEndian.Uint16(frame[off:])
		if t == 0x0800 {
			break
		}
		if (t != 0x8100 && t != 0x88A8) || tags == 2 {
			return
		}
		off += 4
	}
	ip := frame[off+2:]
	if len(ip) < 20 || ip[0]>>4 != 4 {
		return
	}
	ihl := int(ip[0]&0x0F) * 4
	total := int(binary.BigEndian.Uint16(ip[2:]))
	if ihl < 20 || total < ihl || total > len(ip) {
		return
	}
	if binary.BigEndian.Uint16(ip[6:])&0x3FFF != 0 { // more fragments, or a fragment offset
		return
	}
	seg := ip[ihl:total]
	var at int
	switch ip[9] {
	case 17: // UDP
		if len(seg) < 8 {
			return
		}
		at = 6
	case 6: // TCP
		if len(seg) < 20 {
			return
		}
		at = 16
	default:
		return
	}
	seg[at], seg[at+1] = 0, 0
	sum := uint32(binary.BigEndian.Uint16(ip[12:])) + uint32(binary.BigEndian.Uint16(ip[14:])) +
		uint32(binary.BigEndian.Uint16(ip[16:])) + uint32(binary.BigEndian.Uint16(ip[18:])) +
		uint32(ip[9]) + uint32(len(seg))
	for i := 0; i+1 < len(seg); i += 2 {
		sum += uint32(binary.BigEndian.Uint16(seg[i:]))
	}
	if len(seg)%2 == 1 {
		sum += uint32(seg[len(seg)-1]) << 8
	}
	for sum > 0xFFFF {
		sum = sum>>16 + sum&0xFFFF
	}
	c := ^uint16(sum)
	if c == 0 && ip[9] == 17 { // UDP sends a computed zero as all ones (RFC 768)
		c = 0xFFFF
	}
	binary.BigEndian.PutUint16(seg[at:], c)
}
