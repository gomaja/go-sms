// SPDX-License-Identifier: MIT

package tpdu_test

import (
	"fmt"
	"testing"

	"github.com/gomaja/go-sms/encoding/tpdu"
)

func BenchmarkAddress(b *testing.B) {
	for _, tc := range []struct {
		name string
		a    tpdu.Address
	}{
		{"Numeric", tpdu.Address{TOA: 0x91, Addr: "123456789012345"}},
		{"Alphanumeric", tpdu.Address{TOA: 0xd0, Addr: "Example"}},
		{"Emergency", tpdu.Address{TOA: 0xf0, ExtendedTOA: 0x90, Addr: "112*1"}},
	} {
		wire, err := tc.a.MarshalBinary()
		if err != nil {
			b.Fatal(err)
		}
		b.Run("Marshal/"+tc.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if _, err := tc.a.MarshalBinary(); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("Unmarshal/"+tc.name, func(b *testing.B) {
			var dst tpdu.Address
			for i := 0; i < b.N; i++ {
				if _, err := dst.UnmarshalBinary(wire); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkTPDU(b *testing.B) {
	for _, tc := range []struct {
		name, wire string
		dir        tpdu.Direction
	}{
		{"Submit", "01 01 05 91 21 43 f5 00 00 0b c8329bfd06dddf723619", tpdu.MO},
		{"Deliver", "00 04 91 3619 00 04 51507132200523 03 414243", tpdu.MT},
		{"Report", "00 06 04 03 414243", tpdu.MO},
	} {
		wire := unhex(b, tc.wire)
		p := tpdu.TPDU{Direction: tc.dir}
		if ds, err := p.Inspect(wire); err != nil || len(ds) != 0 {
			b.Fatalf("%s: %v %v", tc.name, ds, err)
		}
		b.Run("Marshal/"+tc.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if _, err := p.MarshalBinary(); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("Unmarshal/"+tc.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if err := p.UnmarshalBinary(wire); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("Inspect/"+tc.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if _, err := p.Inspect(wire); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkMarshalAddress(b *testing.B) {
	addr := tpdu.Address{TOA: 0xd0, Addr: "Example"}
	for _, tc := range []struct {
		name string
		p    tpdu.TPDU
	}{
		{"Command", tpdu.TPDU{Direction: tpdu.MO, FirstOctet: 2, DA: addr, UD: []byte("cmd")}},
		{"StatusReport", tpdu.TPDU{Direction: tpdu.MT, FirstOctet: 2, RA: addr, DCS: tpdu.Dcs8BitData, UD: []byte("ack")}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if _, err := tc.p.MarshalBinary(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkSegment(b *testing.B) {
	p, err := tpdu.NewSubmit(tpdu.Dcs8BitData)
	if err != nil {
		b.Fatal(err)
	}
	for _, n := range []int{1, 2, 10, 255} {
		msg := make([]byte, 134*n)
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if parts, err := p.Segment(msg); err != nil || len(parts) != n {
					b.Fatalf("%d segments: %v", len(parts), err)
				}
			}
		})
	}
	p.SetUDH(tpdu.UserDataHeader{{ID: 0x70}})
	for _, tc := range []struct {
		first, next int
		opts        []tpdu.SegmentationOption
	}{
		{132, 134, nil}, {131, 133, []tpdu.SegmentationOption{tpdu.With16BitConcatRef}},
	} {
		msg := make([]byte, tc.first+tc.next)
		parts, err := p.Segment(msg, tc.opts...)
		if err != nil || len(parts) != 2 || len(parts[0].UD) != tc.first || len(parts[1].UD) != tc.next {
			b.Fatalf("unexpected OTA split: %v", err)
		}
		b.Run(fmt.Sprintf("OTA/%d-%d", tc.first, tc.next), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if _, err := p.Segment(msg, tc.opts...); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkSplitUserDataWithLimits(b *testing.B) {
	for _, limits := range [][2]int{{132, 134}, {131, 133}} {
		first, next := limits[0], limits[1]
		msg := make([]byte, first+9*next)
		b.Run(fmt.Sprintf("%d-%d", first, next), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if _, err := tpdu.SplitUserDataWithLimits(msg, tpdu.Alpha8Bit, first, next); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// Empty input isolates language selection from allocation of the UTF-8 output.
func BenchmarkDecodeUserDataNLI(b *testing.B) {
	header := tpdu.UserDataHeader{{ID: 0x25, Data: []byte{1}}, {ID: 0x24, Data: []byte{1}}}
	for _, tc := range []struct {
		name string
		ud   tpdu.UserData
	}{
		{"Selection", nil}, {"Text", tpdu.UserData{7, 0x1b, 0x69}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if _, err := tpdu.DecodeUserData(tc.ud, header, tpdu.Alpha7Bit, tpdu.WithAllCharsets); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
