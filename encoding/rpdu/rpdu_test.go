// SPDX-License-Identifier: MIT

package rpdu_test

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/gomaja/go-sms/encoding/rpdu"
)

// TS 24.011 tables 7.4–7.8. The TPDU is opaque at this layer.
var vectors = []struct {
	wire []byte
	p    rpdu.RPDU
}{
	{[]byte{0, 255, 0, 3, 0x91, 0x21, 0xf3, 2, 1, 2}, rpdu.RPDU{Type: rpdu.DataMO, Reference: 255, Destination: []byte{0x91, 0x21, 0xf3}, UserData: []byte{1, 2}}},
	{[]byte{1, 3, 2, 0x81, 0x21, 0, 1, 0}, rpdu.RPDU{Type: rpdu.DataMT, Reference: 3, Originator: []byte{0x81, 0x21}, UserData: []byte{0}}},
	{[]byte{2, 4, 0x41, 2, 0, 0}, rpdu.RPDU{Type: rpdu.AckMO, Reference: 4, UserData: []byte{0, 0}}},
	{[]byte{3, 5}, rpdu.RPDU{Type: rpdu.AckMT, Reference: 5}},
	{[]byte{4, 6, 2, 22, 0xff, 0x41, 3, 0, 0xd4, 0}, rpdu.RPDU{Type: rpdu.ErrorMO, Reference: 6, Cause: 22, Diagnostic: []byte{0xff}, UserData: []byte{0, 0xd4, 0}}},
	{[]byte{5, 7, 1, 41}, rpdu.RPDU{Type: rpdu.ErrorMT, Reference: 7, Cause: 41}},
	{[]byte{6, 0}, rpdu.RPDU{Type: rpdu.SMMA}},
}

func TestFrames(t *testing.T) {
	var got rpdu.RPDU
	for _, v := range vectors {
		in := bytes.Clone(v.wire)
		err := got.UnmarshalBinary(in)
		clear(in)
		if err != nil || !reflect.DeepEqual(got, v.p) {
			t.Fatalf("%x: %+v %v", v.wire, got, err)
		}
		out, err := got.MarshalBinary()
		if err != nil || !bytes.Equal(out, v.wire) {
			t.Fatalf("%x encoded %x %v", v.wire, out, err)
		}
		clear(out)
		if !reflect.DeepEqual(got, v.p) {
			t.Fatal("output overwrote frame")
		}
	}
}

func TestInvalidFrames(t *testing.T) {
	for _, b := range [][]byte{
		nil, {0}, {7, 0}, {0, 1, 0, 0, 1, 0}, {0, 1, 0, 1, 0x91, 1, 0}, {0, 1, 0, 2, 0x11, 1, 1, 0},
		{0, 1, 0, 2, 0x91, 0x1f, 1, 0}, {1, 1, 3, 0x91, 0xf1, 0x32, 0, 1, 0},
		{1, 0, 0, 2, 0x91, 0x21, 1, 0}, {1, 1, 2, 0x91, 0x21, 0, 0},
		{0, 1, 0, 2, 0x91, 0x21, 2, 1}, {4, 0, 0}, {5, 0, 2, 22}, {4, 0, 1, 128},
		{3, 0, 0x41, 3, 1, 2}, {2, 0, 0x41}, {6, 0, 0x20, 1},
	} {
		p := rpdu.RPDU{Reference: 99}
		if err := p.UnmarshalBinary(b); err == nil || p.Reference != 99 {
			t.Errorf("accepted or committed %x", b)
		}
	}
	for _, p := range []rpdu.RPDU{
		{Type: 7}, {Type: rpdu.AckMO, UserData: make([]byte, 233)}, {Type: rpdu.ErrorMO, Diagnostic: []byte{1, 2}},
		{Type: rpdu.SMMA, UserData: []byte{1}}, {Type: rpdu.AckMT, Cause: 1}, {Type: rpdu.ErrorMT, Cause: 128},
		{Type: rpdu.DataMT, Originator: append([]byte{0x91}, make([]byte, 11)...), UserData: []byte{1}},
	} {
		if b, err := p.MarshalBinary(); err == nil || b != nil {
			t.Errorf("encoded invalid %+v", p)
		}
	}
}

func TestReceiveExtensions(t *testing.T) {
	// Both addresses are permitted on reception under §7.3.1.
	var p rpdu.RPDU
	if err := p.UnmarshalBinary([]byte{0xf8, 1, 2, 0x91, 1, 2, 0x91, 2, 1, 0}); err != nil || len(p.Originator) != 2 || len(p.Destination) != 2 {
		t.Fatal(p, err)
	}
	if _, err := p.MarshalBinary(); err == nil {
		t.Fatal("originated a dual-address frame")
	}
	// An extended cause LV is consumed in full before the next TLV.
	b := []byte{5, 0, 3, 41, 7, 8, 0x80, 0x43, 1, 3, 0x41, 1, 4, 0x41, 1, 5}
	if err := p.UnmarshalBinary(b); err != nil || p.Cause != 41 || !bytes.Equal(p.Diagnostic, []byte{7}) || !bytes.Equal(p.UserData, []byte{4}) {
		t.Fatal(p, err)
	}
	// TS 24.008 §8.7.1: an empty optional RP-User-Data IE is treated as absent.
	if err := p.UnmarshalBinary([]byte{2, 1, 0x41, 0}); err != nil || p.Type != rpdu.AckMO || p.Reference != 1 || p.UserData != nil {
		t.Fatalf("empty optional RP-User-Data: %+v, %v", p, err)
	}
}

// TS 24.011 §7.3.1: phase 2 receivers shall not reject RP-DATA carrying an
// unused non-SC address, even when that address is not valid BCD.
func TestUnusedAddress(t *testing.T) {
	for _, b := range [][]byte{
		{0, 1, 1, 0x81, 2, 0x91, 0x21, 1, 0}, // MO
		{1, 1, 2, 0x91, 0x21, 1, 0x81, 1, 0}, // MT
	} {
		if err := new(rpdu.RPDU).UnmarshalBinary(b); err != nil {
			t.Errorf("%x: %v", b, err)
		}
	}
}

func TestMaxData(t *testing.T) {
	p := rpdu.RPDU{Type: rpdu.DataMO, Destination: append([]byte{0x91}, make([]byte, 10)...), UserData: make([]byte, 232)}
	b, err := p.MarshalBinary()
	if err != nil || len(b) != 248 || b[3] != 11 || b[15] != 232 {
		t.Fatal(len(b), err)
	}
	var q rpdu.RPDU
	if err := q.UnmarshalBinary(b); err != nil || !reflect.DeepEqual(p, q) {
		t.Fatal(q, err)
	}
}

func FuzzRPDU(f *testing.F) {
	for _, v := range vectors {
		f.Add(v.wire)
	}
	f.Fuzz(func(t *testing.T, wire []byte) {
		var p, q rpdu.RPDU
		in := bytes.Clone(wire)
		if err := p.UnmarshalBinary(in); err != nil {
			return
		}
		if p.Reference != wire[1] || byte(p.Type) != wire[0]&7 {
			t.Fatal("header mismatch")
		}
		if p.Type == rpdu.DataMO {
			p.Originator = nil
		}
		if p.Type == rpdu.DataMT {
			p.Destination = nil
		}
		b, err := p.MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}
		clear(in)
		if err := q.UnmarshalBinary(b); err != nil || !reflect.DeepEqual(p, q) {
			t.Fatalf("unstable frame %x: %v", b, err)
		}
	})
}

func BenchmarkRPDU(b *testing.B) {
	for _, tc := range []struct {
		name string
		p    rpdu.RPDU
	}{
		{"Data", rpdu.RPDU{Type: rpdu.DataMT, Originator: []byte{0x91, 0x21, 0xf3}, UserData: make([]byte, 156)}},
		{"Ack", vectors[2].p}, {"Error", vectors[4].p}, {"SMMA", vectors[6].p},
	} {
		wire, err := tc.p.MarshalBinary()
		if err != nil {
			b.Fatal(err)
		}
		b.Run("Marshal/"+tc.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if _, err := tc.p.MarshalBinary(); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("Unmarshal/"+tc.name, func(b *testing.B) {
			var p rpdu.RPDU
			for i := 0; i < b.N; i++ {
				if err := p.UnmarshalBinary(wire); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
