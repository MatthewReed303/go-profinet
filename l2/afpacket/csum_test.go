// SPDX-License-Identifier: MIT

//go:build linux

package afpacket

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// segment returns an Ethernet frame (with the tags given) carrying an IPv4
// packet of protocol proto and the segment seg, the segment's checksum
// field holding what the kernel leaves there for the hardware.
func segment(tags [][2]byte, proto byte, seg []byte, flagsFrag uint16) []byte {
	f := make([]byte, 12, 64+len(seg))
	for _, t := range tags {
		f = append(f, t[0], t[1], 0, 5)
	}
	f = append(f, 0x08, 0x00)
	ip := []byte{0x45, 0, 0, 0, 0, 1, 0, 0, 64, proto, 0, 0, 172, 30, 77, 162, 172, 30, 77, 161}
	binary.BigEndian.PutUint16(ip[2:], uint16(20+len(seg)))
	binary.BigEndian.PutUint16(ip[6:], flagsFrag)
	f = append(append(f, ip...), seg...)
	return append(f, 0, 0, 0, 0) // padding after the IP packet
}

// verifies reports whether the segment's checksum checks: the sum over the
// pseudo-header and the segment is all ones.
func verifies(ip []byte) bool {
	ihl := int(ip[0]&0x0F) * 4
	seg := ip[ihl:binary.BigEndian.Uint16(ip[2:])]
	pseudo := append(append([]byte{}, ip[12:20]...), 0, ip[9], byte(len(seg)>>8), byte(len(seg)))
	var sum uint32
	b := append(pseudo, seg...)
	if len(b)%2 == 1 {
		b = append(b, 0)
	}
	for i := 0; i < len(b); i += 2 {
		sum += uint32(binary.BigEndian.Uint16(b[i:]))
	}
	for sum > 0xFFFF {
		sum = sum>>16 + sum&0xFFFF
	}
	return sum == 0xFFFF
}

func TestCompleteChecksum(t *testing.T) {
	udp := []byte{0xC0, 0x01, 0x88, 0x94, 0, 13, 0x12, 0x34, 'P', 'N', 'I', 'O', '!'}
	tcp := append([]byte{0xC0, 0x01, 0, 80, 0, 0, 0, 1, 0, 0, 0, 0, 0x50, 0x02, 0xFF, 0xFF, 0xAB, 0xCD, 0, 0}, 'x', 'y')
	for _, c := range []struct {
		name  string
		tags  [][2]byte
		proto byte
		seg   []byte
		at    int
	}{
		{"UDP", nil, 17, udp, 6},
		{"UDP behind a VLAN tag", [][2]byte{{0x81, 0x00}}, 17, udp, 6},
		{"UDP behind two tags", [][2]byte{{0x88, 0xA8}, {0x81, 0x00}}, 17, udp, 6},
		{"TCP", nil, 6, tcp, 16},
	} {
		f := segment(c.tags, c.proto, append([]byte{}, c.seg...), 0x4000) // DF
		completeChecksum(f)
		ip := f[14+4*len(c.tags):]
		if !verifies(ip) {
			t.Errorf("%s: the checksum does not check: % x", c.name, ip[20+c.at:22+c.at])
		}
		if !bytes.Equal(f[len(f)-4:], []byte{0, 0, 0, 0}) {
			t.Errorf("%s: the padding changed", c.name)
		}
	}

	// A computed zero is sent as all ones in UDP.
	zero := []byte{0, 0, 0, 0, 0, 8, 0, 0}
	f := segment(nil, 17, zero, 0)
	ip := f[14:]
	completeChecksum(f)
	if !verifies(ip) {
		t.Fatalf("UDP with no data: % x", ip[26:28])
	}
	// Pick the ports so that the sum is all ones, then the checksum is 0xFFFF.
	binary.BigEndian.PutUint16(ip[20:], 0)
	binary.BigEndian.PutUint16(ip[22:], 0)
	var s uint32 = 0xAC1E + 0x4DA2 + 0xAC1E + 0x4DA1 + 17 + 8 + 8
	for s > 0xFFFF {
		s = s>>16 + s&0xFFFF
	}
	binary.BigEndian.PutUint16(ip[20:], uint16(0xFFFF-s))
	completeChecksum(f)
	if got := binary.BigEndian.Uint16(ip[26:]); got != 0xFFFF {
		t.Fatalf("UDP checksum %#04x, want 0xffff for a computed zero", got)
	}

	// Left as they are: a fragment, another protocol, IPv6, a frame cut short.
	for _, c := range []struct {
		name string
		f    []byte
	}{
		{"a first fragment", segment(nil, 17, append([]byte{}, udp...), 0x2000)},
		{"a later fragment", segment(nil, 17, append([]byte{}, udp...), 0x0010)},
		{"ICMP", segment(nil, 1, append([]byte{}, udp...), 0)},
		{"three tags", segment([][2]byte{{0x88, 0xA8}, {0x81, 0x00}, {0x81, 0x00}}, 17, append([]byte{}, udp...), 0)},
		{"IPv6", append(make([]byte, 12), 0x86, 0xDD, 0x60, 0, 0, 0)},
		{"cut short", segment(nil, 17, append([]byte{}, udp...), 0)[:30]},
		{"short UDP", segment(nil, 17, []byte{1, 2, 3}, 0)},
		{"short TCP", segment(nil, 6, append([]byte{}, udp...), 0)},
		{"no EtherType", make([]byte, 13)},
	} {
		before := append([]byte{}, c.f...)
		completeChecksum(c.f)
		if !bytes.Equal(before, c.f) {
			t.Errorf("%s: changed", c.name)
		}
	}
}

func TestAuxStatus(t *testing.T) {
	if s, ok := auxStatus(auxCmsg(tpStatusCsumNotReady|tpStatusVLANValid, 5, 0)); !ok || s&tpStatusCsumNotReady == 0 {
		t.Fatalf("%#x %v", s, ok)
	}
	if _, ok := auxStatus([]byte{1, 2}); ok {
		t.Fatal("status from a short buffer")
	}
}

// FuzzCompleteChecksum: any frame is safe to complete. completeChecksum
// changes at most the two octets of one checksum field, keeps the length,
// and a second call changes nothing more (the checksum it wrote checks).
func FuzzCompleteChecksum(f *testing.F) {
	udp := []byte{0xC0, 0x01, 0x88, 0x94, 0, 13, 0x12, 0x34, 'P', 'N', 'I', 'O', '!'}
	f.Add(segment(nil, 17, append([]byte{}, udp...), 0x4000))
	f.Add(segment([][2]byte{{0x81, 0x00}}, 17, append([]byte{}, udp...), 0))
	f.Add(segment([][2]byte{{0x88, 0xA8}, {0x81, 0x00}}, 6, make([]byte, 24), 0))
	f.Add(segment(nil, 17, []byte{1, 2, 3}, 0x2000))
	f.Add(append(make([]byte, 12), 0x86, 0xDD, 0x60, 0, 0, 0))
	f.Fuzz(func(t *testing.T, frame []byte) {
		before := append([]byte{}, frame...)
		completeChecksum(frame)
		if len(frame) != len(before) {
			t.Fatal("length changed")
		}
		var diff []int
		for i := range frame {
			if frame[i] != before[i] {
				diff = append(diff, i)
			}
		}
		if len(diff) > 2 || (len(diff) == 2 && diff[1] != diff[0]+1) {
			t.Fatalf("changed octets %v", diff)
		}
		once := append([]byte{}, frame...)
		completeChecksum(frame)
		if !bytes.Equal(once, frame) {
			t.Fatal("a second completion changed the frame")
		}
	})
}
