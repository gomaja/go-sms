// SPDX-License-Identifier: MIT

package cpdu_test

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/gomaja/go-sms/encoding/cpdu"
)

var vectors = []struct {
	wire []byte
	p    cpdu.CPDU
}{
	{[]byte{0x69, 1, 2, 6, 0}, cpdu.CPDU{Type: cpdu.Data, TI: 6, UserData: []byte{6, 0}}},
	{[]byte{0x89, 4}, cpdu.CPDU{Type: cpdu.Ack, Reply: true}},
	{[]byte{0xa9, 0x10, 97}, cpdu.CPDU{Type: cpdu.Error, Reply: true, TI: 2, Cause: 97}},
}

func TestFrames(t *testing.T) {
	var p cpdu.CPDU
	for _, v := range vectors {
		in := bytes.Clone(v.wire)
		err := p.UnmarshalBinary(in)
		clear(in)
		if err != nil || !reflect.DeepEqual(p, v.p) {
			t.Fatalf("%x: %+v %v", v.wire, p, err)
		}
		out, err := p.MarshalBinary()
		if err != nil || !bytes.Equal(out, v.wire) {
			t.Fatalf("%x encoded %x %v", v.wire, out, err)
		}
	}
	for _, b := range [][]byte{nil, {9}, {8, 4}, {0x79, 4}, {0xf9, 4}, {9, 2}, {9, 1}, {9, 1, 0}, {9, 1, 1, 6}, {9, 1, 3, 6, 0}, {9, 4, 0}, {9, 16}, {9, 16, 128}} {
		p := cpdu.CPDU{TI: 4}
		if err := p.UnmarshalBinary(b); err == nil || p.TI != 4 {
			t.Errorf("accepted or committed %x", b)
		}
	}
	for _, p := range []cpdu.CPDU{{}, {Type: cpdu.Data, UserData: make([]byte, 249)}, {Type: cpdu.Ack, TI: 7}, {Type: cpdu.Ack, Cause: 1}, {Type: cpdu.Error, UserData: []byte{1}}, {Type: cpdu.Error, Cause: 128}} {
		if b, err := p.MarshalBinary(); err == nil || b != nil {
			t.Errorf("encoded invalid %+v", p)
		}
	}
}

func TestExtensions(t *testing.T) {
	var p cpdu.CPDU
	if err := p.UnmarshalBinary([]byte{9, 16, 1, 0x80, 0x43, 1, 0}); err != nil || p.Cause != 1 || p.EffectiveCause() != 111 {
		t.Fatal(p, err)
	}
	for _, cause := range []byte{17, 22, 81, 95, 96, 97, 98, 99, 111} {
		p.Cause = cause
		if p.EffectiveCause() != cause {
			t.Fatal(cause)
		}
	}
	b := append([]byte{9, 1, 249}, make([]byte, 249)...)
	if err := p.UnmarshalBinary(b); err != nil || len(p.UserData) != 248 || p.EffectiveCause() != 0 {
		t.Fatal(p, err)
	}
	if err := p.UnmarshalBinary(b[:len(b)-1]); err == nil {
		t.Fatal("missing advertised extension octet")
	}
	out, err := p.MarshalBinary()
	if err != nil || len(out) != 251 || out[2] != 248 {
		t.Fatal(len(out), err)
	}
}

func FuzzCPDU(f *testing.F) {
	for _, v := range vectors {
		f.Add(v.wire)
	}
	f.Fuzz(func(t *testing.T, wire []byte) {
		var p, q cpdu.CPDU
		in := bytes.Clone(wire)
		if err := p.UnmarshalBinary(in); err != nil {
			return
		}
		b, err := p.MarshalBinary()
		if err != nil || !bytes.Equal(b[:2], wire[:2]) {
			t.Fatalf("invalid header: %x %v", b, err)
		}
		clear(in)
		if err := q.UnmarshalBinary(b); err != nil || !reflect.DeepEqual(p, q) {
			t.Fatalf("unstable frame %x: %v", b, err)
		}
	})
}

func BenchmarkCPDU(b *testing.B) {
	for _, tc := range []struct {
		name string
		p    cpdu.CPDU
	}{
		{"Data", cpdu.CPDU{Type: cpdu.Data, UserData: make([]byte, 164)}},
		{"Ack", vectors[1].p}, {"Error", vectors[2].p},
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
			var p cpdu.CPDU
			for i := 0; i < b.N; i++ {
				if err := p.UnmarshalBinary(wire); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
