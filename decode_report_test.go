// SPDX-License-Identifier: MIT

package sms_test

import (
	"encoding/binary"
	"testing"

	"github.com/gomaja/go-sms"
	"github.com/gomaja/go-sms/encoding/gsm7"
	"github.com/gomaja/go-sms/encoding/gsm7/charset"
	"github.com/gomaja/go-sms/encoding/tpdu"
	"github.com/gomaja/go-sms/encoding/ucs2"
	"github.com/stretchr/testify/require"
)

func TestDecodeUserDataReport(t *testing.T) {
	h := tpdu.UserDataHeader{lockingIE(charset.Turkish), lockingIE(255)}
	for _, tc := range []struct {
		name string
		opts []tpdu.UDDecodeOption
		want string
	}{
		{"default", nil, "ì "},
		{"last supported", []tpdu.UDDecodeOption{tpdu.WithAllCharsets}, "ı "},
		{"reset", []tpdu.UDDecodeOption{tpdu.WithAllCharsets, tpdu.WithDefaultCharset}, "ì "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ud := tpdu.UserData{7, 0x1b}
			msg, g, u, err := tpdu.DecodeUserDataReport(ud, h, tpdu.Alpha7Bit, tc.opts...)
			require.NoError(t, err)
			require.Equal(t, tc.want, string(msg))
			require.Equal(t, []gsm7.Replacement{{Offset: 1, Septet: 0x1b, Rule: gsm7.DanglingEscape, Rune: ' '}}, g)
			require.Nil(t, u)
			plain, err := tpdu.DecodeUserData(ud, h, tpdu.Alpha7Bit, tc.opts...)
			require.NoError(t, err)
			require.Equal(t, plain, msg)
		})
	}
	raw := tpdu.UserData{0xff}
	msg, g, u, err := tpdu.DecodeUserDataReport(raw, h, tpdu.Alpha8Bit)
	require.NoError(t, err)
	require.NotSame(t, &raw[0], &msg[0])
	require.Nil(t, g)
	require.Nil(t, u)
	for _, tail := range [][]byte{{0xd8, 1}, {0x42}} {
		ud := append(tpdu.UserData{0, 65, 0xdc, 1}, tail...)
		msg, g, u, err := tpdu.DecodeUserDataReport(ud, nil, tpdu.AlphaUCS2)
		plain, plainErr := tpdu.DecodeUserData(ud, nil, tpdu.AlphaUCS2)
		require.Equal(t, plainErr, err)
		require.Equal(t, plain, msg)
		require.Equal(t, "A�", string(msg))
		require.Nil(t, g)
		require.Equal(t, []ucs2.Replacement{{Offset: 2, Unit: 0xdc01}}, u)
		if len(tail) == 1 {
			require.ErrorIs(t, err, ucs2.ErrInvalidLength)
		} else {
			require.Equal(t, ucs2.ErrDanglingSurrogate(tail), err)
		}
	}
}

func utf16Segment(units ...uint16) *tpdu.TPDU {
	p := &tpdu.TPDU{DCS: tpdu.DcsUCS2Data}
	for _, unit := range units {
		p.UD = binary.BigEndian.AppendUint16(p.UD, unit)
	}
	return p
}

func TestDecodeReport(t *testing.T) {
	const high, low = 0xd83d, 0xde01
	u := utf16Segment
	first := sms.SegmentDecodeReport{Segment: 1, UCS2: []ucs2.Replacement{{Offset: 2, Unit: high}}}
	second := sms.SegmentDecodeReport{Segment: 2, UCS2: []ucs2.Replacement{{Offset: 2, Unit: low}}}
	escaped := sms.SegmentDecodeReport{Segment: 2, GSM7: []gsm7.Replacement{{Septet: 0x1b, Rule: gsm7.DanglingEscape, Rune: ' '}}}
	command, err := tpdu.NewCommand()
	require.NoError(t, err)
	command.DCS = 0x20
	command.UD = []byte{0xff}
	for _, tc := range []struct {
		name         string
		parts        []*tpdu.TPDU
		text         string
		replacements []sms.SegmentDecodeReport
		pairs        []sms.SplitSurrogate
		err          error
	}{
		{"plain", []*tpdu.TPDU{{UD: []byte("ok")}}, "ok", nil, nil, nil},
		{"GSM7", []*tpdu.TPDU{{UD: []byte("ok")}, {UD: []byte{0x1b}}}, "ok ", []sms.SegmentDecodeReport{escaped}, nil, nil},
		{"command and binary", []*tpdu.TPDU{command, {DCS: tpdu.Dcs8BitData, UD: []byte{0xfe}}}, "\xff\xfe", nil, nil, nil},
		{"split", []*tpdu.TPDU{u('a', high), u(low, low)}, "a😁�", []sms.SegmentDecodeReport{second}, []sms.SplitSurrogate{{HighSegment: 1, HighOffset: 2, LowSegment: 2}}, nil},
		{"empty and chained", []*tpdu.TPDU{u('a', high), u(), u(), u(low, high), u(low)}, "a😁😁", nil, []sms.SplitSurrogate{
			{HighSegment: 1, HighOffset: 2, LowSegment: 4}, {HighSegment: 4, HighOffset: 2, LowSegment: 5},
		}, nil},
		{"non-low", []*tpdu.TPDU{u('a', high), u('b', low)}, "a�b�", []sms.SegmentDecodeReport{first, second}, nil, nil},
		{"high after high", []*tpdu.TPDU{u('a', high), u(high), u(low)}, "a�😁", []sms.SegmentDecodeReport{first}, []sms.SplitSurrogate{{HighSegment: 2, LowSegment: 3}}, nil},
		{"mixed", []*tpdu.TPDU{u('a', high), {UD: []byte{0x1b}}}, "a� ", []sms.SegmentDecodeReport{first, escaped}, nil, nil},
		{"empty binary interrupts", []*tpdu.TPDU{u('a', high), {DCS: tpdu.Dcs8BitData}, u(low)}, "a��", []sms.SegmentDecodeReport{first, {Segment: 3, UCS2: []ucs2.Replacement{{Unit: low}}}}, nil, nil},
		{"end", []*tpdu.TPDU{u('a', high), u()}, "a�", []sms.SegmentDecodeReport{first}, nil, nil},
		{"merge same segment", []*tpdu.TPDU{u(low, high), u(), u('a')}, "��a", []sms.SegmentDecodeReport{{Segment: 1, UCS2: []ucs2.Replacement{{Unit: low}, {Unit: high, Offset: 2}}}}, nil, nil},
		{"odd after carry", []*tpdu.TPDU{u('a', high), {DCS: tpdu.DcsUCS2Data, UD: []byte{0xdc}}}, "", []sms.SegmentDecodeReport{first}, nil, ucs2.ErrInvalidLength},
		{"missing", []*tpdu.TPDU{nil}, "", nil, nil, sms.ErrMissingSegment},
		{"compressed", []*tpdu.TPDU{{DCS: 0x20}}, "", nil, nil, sms.ErrCompressedUserData},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plain, plainErr := sms.Decode(tc.parts)
			msg, report, err := sms.DecodeReport(tc.parts)
			require.Equal(t, plainErr, err)
			require.ErrorIs(t, err, tc.err)
			require.Equal(t, plain, msg)
			require.Equal(t, tc.text, string(msg))
			require.Equal(t, sms.DecodeDiagnostics{Segments: tc.replacements, SplitSurrogates: tc.pairs}, report)
		})
	}
}

func FuzzDecodeReport(f *testing.F) {
	// Each control byte carries an alphabet in its low bits and a length.
	f.Add([]byte{8, 'a', 27, 4, 0xff})
	f.Add([]byte{9, 0xd8, 0x3d, 1, 17, 0xde, 1, 0xdc, 0})
	f.Add([]byte{9, 0xd8, 0, 9, 0, 65, 6, 0xff})
	f.Add([]byte{9, 0xd8, 0, 5, 0xdc})
	f.Fuzz(func(t *testing.T, data []byte) {
		var parts []*tpdu.TPDU
		for len(data) > 0 && len(parts) < 64 {
			ctrl := data[0]
			n := min(int(ctrl>>2), len(data)-1)
			p := &tpdu.TPDU{UD: data[1 : 1+n]}
			data = data[1+n:]
			switch ctrl & 3 {
			case 1:
				p.DCS = tpdu.DcsUCS2Data
			case 2:
				p.DCS = tpdu.Dcs8BitData
			case 3:
				p.UDH = tpdu.UserDataHeader{lockingIE(charset.Turkish)}
			}
			parts = append(parts, p)
		}
		plain, plainErr := sms.Decode(parts)
		got, d, err := sms.DecodeReport(parts)
		require.Equal(t, plainErr, err)
		require.Equal(t, plain, got)
		last := 0
		for _, r := range d.Segments {
			if r.Segment <= last || len(r.GSM7)+len(r.UCS2) == 0 {
				t.Fatal(r)
			}
			last = r.Segment
			p := parts[last-1]
			off := -1
			for _, g := range r.GSM7 {
				if p.Alphabet() != tpdu.Alpha7Bit || g.Offset <= off || p.UD[g.Offset] != g.Septet {
					t.Fatal(g)
				}
				off = g.Offset
			}
			for _, u := range r.UCS2 {
				if p.Alphabet() != tpdu.AlphaUCS2 || u.Offset <= off || u.Offset%2 != 0 || binary.BigEndian.Uint16(p.UD[u.Offset:]) != u.Unit {
					t.Fatal(u)
				}
				off = u.Offset
			}
		}
		for _, pair := range d.SplitSurrogates {
			hi, lo := parts[pair.HighSegment-1], parts[pair.LowSegment-1]
			h, l := binary.BigEndian.Uint16(hi.UD[pair.HighOffset:]), binary.BigEndian.Uint16(lo.UD)
			if pair.HighSegment >= pair.LowSegment || pair.HighOffset != len(hi.UD)-2 || pair.LowOffset != 0 || h>>10 != 0x36 || l>>10 != 0x37 {
				t.Fatal(pair)
			}
			for _, p := range parts[pair.HighSegment : pair.LowSegment-1] {
				if p.Alphabet() != tpdu.AlphaUCS2 || len(p.UD) != 0 {
					t.Fatal(pair)
				}
			}
		}
	})
}
