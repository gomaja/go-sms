// SPDX-License-Identifier: MIT

package tpdu_test

import (
	"bytes"
	"sync"
	"testing"
	"time"

	"github.com/gomaja/go-sms/encoding/gsm7"
	"github.com/gomaja/go-sms/encoding/tpdu"
)

func TestOwnedFields(t *testing.T) {
	src := []byte{0xab, 0xcd}
	h := tpdu.UserDataHeader{{ID: 4, Data: src}}
	var p tpdu.TPDU
	p.SetUD(src)
	p.SetUDH(h)
	plain, err := tpdu.DecodeUserData(src, nil, tpdu.Alpha8Bit)
	if err != nil {
		t.Fatal(err)
	}
	clear(src)
	h[0].ID = 5
	if p.UDH[0].ID != 4 || p.UDH[0].Data[0] != 0xab || p.UD[0] != 0xab || plain[0] != 0xab {
		t.Fatal("data retained caller storage")
	}
	ie, ok := p.UDH.IE(4)
	if !ok {
		t.Fatal("missing IE")
	}
	ie.Data[0]++
	p.UDH.IEs(4)[0].Data[1]++
	if !bytes.Equal(p.UDH[0].Data, []byte{0xab, 0xcd}) {
		t.Fatal("IE data changed through a result")
	}
}

// All representable time zone offsets in TS 23.040 §9.2.3.11, with the
// sign in bit 3. Exercise first use from several concurrent decoders.
func TestTimestampZonesConcurrent(t *testing.T) {
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for q := -79; q <= 79; q++ {
				a := q
				if a < 0 {
					a = -a
				}
				sign := 0
				if q < 0 {
					sign = 8
				}
				src := []byte{0x42, 0x20, 0x92, 0x32, 0x95, 0x95, byte(a%10<<4 | sign | a/10)}
				var ts tpdu.Timestamp
				if err := ts.UnmarshalBinary(src); err != nil {
					t.Error(err)
					return
				}
				_, offset := ts.Zone()
				b, err := ts.MarshalBinary()
				if offset != q*900 || err != nil || !bytes.Equal(b, src) {
					t.Errorf("zone %d: %v %x %v", q, ts, b, err)
					return
				}
			}
		}()
	}
	wg.Wait()
}

// TS 23.040 §9.2.3.12.1 gives four disjoint grids. Verify the transition
// from days to weeks as well as both forms of the relative value.
func TestRelativeGrid(t *testing.T) {
	for n := range 256 {
		var want time.Duration
		switch {
		case n < 144:
			want = time.Duration(n+1) * 5 * time.Minute
		case n < 168:
			want = 12*time.Hour + time.Duration(n-143)*30*time.Minute
		case n < 197:
			want = time.Duration(n-166) * 24 * time.Hour
		default:
			want = time.Duration(n-192) * 7 * 24 * time.Hour
		}
		for _, format := range []tpdu.ValidityPeriodFormat{tpdu.VpfRelative, tpdu.VpfEnhanced} {
			b := []byte{byte(n)}
			if format == tpdu.VpfEnhanced {
				b = []byte{0x41, byte(n), 0, 0, 0, 0, 0}
			}
			var vp tpdu.ValidityPeriod
			if _, err := vp.UnmarshalBinary(b, format); err != nil {
				t.Fatal(err)
			}
			if vp.Duration != want {
				t.Fatalf("%x: decoded %v, want %v", b, vp.Duration, want)
			}
			wire, err := vp.MarshalBinary()
			if err != nil || !bytes.Equal(b, wire) {
				t.Fatalf("%x: %x %v", b, wire, err)
			}
		}
	}
}

// Exercise the sender independently of received frame validity. All six
// forms have distinct prefixes and different room for their user data.
func FuzzMarshalFields(f *testing.F) {
	for i := range 6 {
		f.Add(byte(i), byte(0), false, []byte("abcdef\r"))
		f.Add(byte(i), byte(4), true, []byte{0, 255, 1, 2})
		f.Add(byte(i), byte(8), true, []byte{0xd8, 0x3d, 0xde, 0})
	}
	f.Fuzz(func(t *testing.T, typ, dcs byte, header bool, body []byte) {
		st := tpdu.SmsType(typ % 6)
		p, err := tpdu.New(st, tpdu.DCS(dcs))
		if err != nil {
			t.Fatal(err)
		}
		if header {
			p.SetUDH(tpdu.UserDataHeader{{ID: 0x80, Data: make([]byte, int(typ)%7)}})
		}
		if st == tpdu.SmsSubmitReport || st == tpdu.SmsDeliverReport {
			if typ&8 != 0 {
				p.RPMessage = tpdu.RPError
				p.FCS = 0xd4
			}
			p.PIExt = make([]byte, typ%4)
		}
		p.UD = body[:min(len(body), 200)]
		b, err := p.MarshalBinary()
		if err != nil {
			alpha := p.Alphabet()
			if len(p.UD) > p.UDBlockSize() || !p.DCS.Compressed() && alpha == tpdu.AlphaUCS2 && len(p.UD)%2 != 0 {
				return
			}
			if !p.DCS.Compressed() && alpha == tpdu.Alpha7Bit {
				for _, s := range p.UD {
					if s > 127 {
						return
					}
				}
			}
			t.Fatalf("unexpected marshal error: %v", err)
		}
		q := tpdu.TPDU{Direction: p.Direction, RPMessage: p.RPMessage}
		if err := q.UnmarshalBinary(b); err != nil || !bytes.Equal(p.UD, q.UD) || q.SmsType() != st {
			t.Fatalf("payload changed: %x %v", b, err)
		}
		out, err := q.MarshalBinary()
		if err != nil || !bytes.Equal(b, out) {
			t.Fatalf("%x became %x: %v", b, out, err)
		}
	})
}

// TP-UDL counts the padded header and unpacked septets. Unlike USSD, SMS
// retains a real trailing CR even when the spare bits could hold a septet
// (TS 23.038 §6.1.2.1.1 and TS 23.040 §§9.2.3.16, 9.2.3.24.15–16).
func FuzzLanguageHeaderPacking(f *testing.F) {
	for i := range 7 {
		f.Add(byte(i), byte(1), byte(2), []byte{7, 0x1b, 0x41, 0x1b, 0x1b, 0, 13})
	}
	f.Fuzz(func(t *testing.T, padding, locking, shift byte, raw []byte) {
		locking %= 14
		shift %= 14
		h := tpdu.UserDataHeader{{ID: 0x25, Data: []byte{locking}}, {ID: 0x24, Data: []byte{shift}}, {ID: 0x80, Data: make([]byte, padding%7)}}
		p, err := tpdu.NewSubmit(tpdu.WithUDH(h))
		if err != nil {
			t.Fatal(err)
		}
		p.UD = bytes.Clone(raw[:min(len(raw), p.UDBlockSize())])
		for i := range p.UD {
			p.UD[i] &= 127
		}
		b, err := p.MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}
		n := 9 + int(padding%7)
		udl := (8*n+6)/7 + len(p.UD)
		if b[0] != 0x41 || int(b[6]) != udl || len(b) != 7+(7*udl+7)/8 {
			t.Fatalf("bad UDL %x", b)
		}
		// Check the wire bit by bit, including both ends of the packed data.
		for bit := n * 8; bit < (len(b)-7)*8; bit++ {
			j := bit - (udl-len(p.UD))*7
			var want byte
			if j >= 0 && j < 7*len(p.UD) {
				want = p.UD[j/7] >> (j % 7) & 1
			}
			if b[7+bit/8]>>(bit%8)&1 != want {
				t.Fatalf("bit %d", bit)
			}
		}
		q := tpdu.TPDU{Direction: tpdu.MO}
		if err := q.UnmarshalBinary(b); err != nil {
			t.Fatal(err)
		}
		got, err := tpdu.DecodeUserData(q.UD, q.UDH, tpdu.Alpha7Bit, tpdu.WithAllCharsets)
		want, refErr := gsm7.Decode(p.UD, gsm7.WithCharset(int(locking)), gsm7.WithExtCharset(int(shift)))
		if err != nil || refErr != nil || !bytes.Equal(got, want) || !bytes.Equal(p.UD, q.UD) {
			t.Fatalf("NLI %d/%d: %x != %x", locking, shift, got, want)
		}
	})
}
