// SPDX-License-Identifier: MIT

package tpdu_test

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/gomaja/go-sms/encoding/gsm7"
	"github.com/gomaja/go-sms/encoding/tpdu"
	"github.com/stretchr/testify/require"
)

func TestContinuationHeader(t *testing.T) {
	require.Equal(t, byte(0x09), tpdu.IEIWCMP)
	require.Equal(t, byte(0x26), tpdu.IEIFiller)
	for _, h := range []tpdu.UserDataHeader{nil, {}, {{ID: 0x80, Data: []byte{}}, {ID: 0x81}}} {
		require.Equal(t, h, h.Clone())
		require.Equal(t, h, h.ContinuationHeader())
		require.False(t, h.HasToolkitSecurityHeader())
	}
	for id := byte(0x70); id <= 0x7f; id++ {
		h := tpdu.UserDataHeader{{ID: id}}
		require.True(t, h.HasToolkitSecurityHeader())
		require.Equal(t, tpdu.UserDataHeader{}, h.ContinuationHeader())
	}
	h := tpdu.UserDataHeader{{ID: 0x6f, Data: []byte{1}}, {ID: 0x22}, {ID: 0x70}, {ID: 0x80, Data: []byte{2}}, {ID: 0x7f}}
	want := tpdu.UserDataHeader{{ID: 0x6f, Data: []byte{1}}, {ID: 0x80, Data: []byte{2}}}
	clone, rest := h.Clone(), h.ContinuationHeader()
	require.Equal(t, want, rest)
	require.Equal(t, h, clone)
	clone[0].Data[0]++
	rest[1].Data[0]++
	rest[0].ID++
	require.Equal(t, want, tpdu.UserDataHeader{h[0], h[3]})
	require.False(t, tpdu.UserDataHeader{{ID: 0x22}}.HasToolkitSecurityHeader())
}

func TestSegmentHeaderOwnership(t *testing.T) {
	for _, toolkit := range []bool{false, true} {
		for _, size := range []int{1, 300} {
			h := tpdu.UserDataHeader{{ID: 5, Data: []byte{1, 2, 3, 4}}}
			if toolkit {
				h = append(h, tpdu.InformationElement{ID: tpdu.IEICommandPacket})
			}
			p, err := tpdu.NewSubmit(tpdu.Dcs8BitData, tpdu.WithUDH(h))
			require.NoError(t, err)
			parts, err := p.Segment(make([]byte, size))
			require.NoError(t, err)
			for i := range parts {
				port, ok := parts[i].UDH.IE(5)
				require.True(t, ok)
				require.Equal(t, []byte{1, 2, 3, 4}, port.Data)
				port.Data[0]++
				require.Equal(t, []byte{1, 2, 3, 4}, p.UDH[0].Data)
			}
		}
	}
}

func TestSegmentReplyAddress(t *testing.T) {
	// TS 23.040 Section 9.2.3.24.10.1.17 limits the alternate Reply Address
	// to the first segment. Only the Toolkit changes concat IE ordering.
	reply := tpdu.InformationElement{ID: tpdu.IEIReplyAddress, Data: []byte{2, 0x91, 0x21}}
	p, err := tpdu.NewSubmit(tpdu.Dcs8BitData, tpdu.WithUDH(tpdu.UserDataHeader{reply}))
	require.NoError(t, err)
	msg := bytes.Repeat([]byte{0xab}, 263)
	parts, err := p.Segment(msg)
	require.NoError(t, err)
	require.Len(t, parts, 2)
	for i, header := range [][]byte{
		{10, 0x22, 3, 2, 0x91, 0x21, 0, 3, 1, 2, 1},
		{5, 0, 3, 1, 2, 2},
	} {
		wire, err := parts[i].MarshalBinary()
		require.NoError(t, err)
		require.Equal(t, header, wire[len(wire)-140:len(wire)-140+len(header)])
		require.Len(t, parts[i].UD, 140-len(header))
	}
	p.SetUDH(tpdu.UserDataHeader{reply, {ID: 0x80}, {ID: tpdu.IEIResponsePacket}})
	parts, err = p.Segment(msg)
	require.NoError(t, err)
	require.Len(t, parts, 3)
	require.Equal(t, p.UDH, parts[0].UDH[1:])
	for _, part := range parts {
		require.Equal(t, tpdu.IEIConcat8Bit, part.UDH[0].ID)
	}
	for _, part := range parts[1:] {
		require.Equal(t, tpdu.UserDataHeader{{ID: 0x80}}, part.UDH[1:])
	}
}

func requireSegmentFailure(t *testing.T, p tpdu.TPDU, msg []byte, want error) {
	t.Helper()
	mr, ref := &counter{}, &counter{}
	parts, err := p.Segment(msg, tpdu.WithMR(mr), tpdu.WithConcatRef(ref))
	require.Equal(t, want, err)
	require.Nil(t, parts)
	require.Zero(t, mr.c)
	require.Zero(t, ref.c)
}

func TestSegmentUnsafeTemplates(t *testing.T) {
	for _, tc := range []struct {
		id    byte
		data  []byte
		cause error
	}{
		{0, nil, tpdu.ErrPresegmentedHeader},
		{8, []byte{1}, tpdu.ErrPresegmentedHeader},
		{0, []byte{1, 2, 1}, tpdu.ErrPresegmentedHeader},
		{8, []byte{0, 1, 2, 1}, tpdu.ErrPresegmentedHeader},
		{0x70, []byte{1}, tpdu.ErrInvalid},
		{0x71, []byte{2}, tpdu.ErrInvalid},
		{0x72, []byte{1}, tpdu.ErrInvalid},
		{0x7f, []byte{1}, tpdu.ErrInvalid},
	} {
		t.Run(fmt.Sprintf("%02x/%x", tc.id, tc.data), func(t *testing.T) {
			h := tpdu.UserDataHeader{{ID: 0x80}, {ID: tc.id, Data: tc.data}}
			p, err := tpdu.NewSubmit(tpdu.Dcs8BitData, tpdu.WithUDH(h))
			require.NoError(t, err)
			for _, n := range []int{0, 1, p.UDBlockSize(), p.UDBlockSize() + 1} {
				requireSegmentFailure(t, *p, make([]byte, n), tpdu.NewEncodeError("udh", tc.cause))
			}
			// Segmentation policy must not affect inspection or forwarding.
			raw, err := h.MarshalBinary()
			require.NoError(t, err)
			var decoded tpdu.UserDataHeader
			n, err := decoded.UnmarshalBinary(raw)
			require.NoError(t, err)
			require.Equal(t, len(raw), n)
			require.Equal(t, tc.id, decoded[1].ID)
			require.True(t, bytes.Equal(tc.data, decoded[1].Data))
			wire, err := p.MarshalBinary()
			require.NoError(t, err)
			q := tpdu.TPDU{Direction: tpdu.MO}
			require.NoError(t, q.UnmarshalBinary(wire))
			require.Equal(t, decoded, q.UDH)
			forwarded, err := q.MarshalBinary()
			require.NoError(t, err)
			require.Equal(t, wire, forwarded)
		})
	}
}

func TestSegmentSpecificHeaders(t *testing.T) {
	ids := []byte{0x20}
	for id := byte(0x0a); id <= 0x1a; id++ {
		ids = append(ids, id)
	}
	for _, id := range ids {
		t.Run(fmt.Sprintf("%02x", id), func(t *testing.T) {
			p, err := tpdu.NewSubmit(tpdu.Dcs8BitData, tpdu.WithUDH(tpdu.UserDataHeader{{ID: 0x80}, {ID: id}}))
			require.NoError(t, err)
			single, err := p.Segment(make([]byte, p.UDBlockSize()))
			require.NoError(t, err)
			require.Len(t, single, 1)
			require.Equal(t, p.UDH, single[0].UDH)
			requireSegmentFailure(t, *p, make([]byte, p.UDBlockSize()+1), tpdu.NewEncodeError("udh", tpdu.ErrSegmentSpecificHeader))
		})
	}
	// Non-splittable types never enter multipart segmentation; an overlength
	// payload reports the TPDU's ud ErrOverlength even with segment-specific IEs.
	sr, err := tpdu.NewStatusReport(tpdu.Dcs8BitData, tpdu.WithUDH(tpdu.UserDataHeader{{ID: tpdu.IEIEmailHeader, Data: []byte{4}}}))
	require.NoError(t, err)
	requireSegmentFailure(t, *sr, make([]byte, sr.UDBlockSize()+1), tpdu.NewEncodeError("SmsStatusReport", tpdu.NewEncodeError("ud", tpdu.ErrOverlength)))
}

func TestSegmentIgnoredHeader(t *testing.T) {
	// UDHL includes an incomplete final IE. The receiver retains the raw bytes.
	wire := []byte{0x41, 0, 0, 0x91, 0, 4, 4, 2, 0x80, 1, 0x42}
	p := tpdu.TPDU{Direction: tpdu.MO}
	require.NoError(t, p.UnmarshalBinary(wire))
	require.Equal(t, tpdu.UserDataHeader{}, p.UDH)
	q := p.Clone()
	single, err := q.Segment(q.UD)
	require.NoError(t, err)
	require.Len(t, single, 1)
	got, err := single[0].MarshalBinary()
	require.NoError(t, err)
	require.Equal(t, wire, got)
	msg := make([]byte, 141)
	requireSegmentFailure(t, q, msg, tpdu.NewEncodeError("udh", tpdu.ErrIgnoredHeader))
	q.SetUDH(nil)
	parts, err := q.Segment(msg)
	require.NoError(t, err)
	require.Len(t, parts, 2)
	requireSegmentFailure(t, p, msg, tpdu.NewEncodeError("udh", tpdu.ErrIgnoredHeader))
}

func TestSegmentEarlyBound(t *testing.T) {
	h := tpdu.UserDataHeader{{ID: 0x80, Data: make([]byte, 131)}}
	p, err := tpdu.NewSubmit(tpdu.Dcs8BitData, tpdu.WithUDH(h))
	require.NoError(t, err)
	parts, err := p.Segment(make([]byte, 255))
	require.NoError(t, err)
	require.Len(t, parts, 255)
	require.Len(t, parts[254].UD, 1)
	tooMany := tpdu.NewEncodeError("sm", tpdu.ErrTooManySegments)

	// With one septet per segment, attempting cut 256 would fail on ESC.
	// The bound must win before that cut, but after full septet validation.
	binary := *p
	p.SetDCS(0)
	msg := append(make([]byte, 255), 0x1b, 'e')
	requireSegmentFailure(t, *p, msg, tooMany)
	requireSegmentFailure(t, binary, make([]byte, 10<<20), tooMany)
	msg[256] = 0xff
	requireSegmentFailure(t, *p, msg, tpdu.NewEncodeError("sm", gsm7.ErrInvalidSeptet{Offset: 256, Septet: 0xff}))
	requireSegmentFailure(t, *p, append(make([]byte, 20), 0x1b, 'e'), tpdu.NewEncodeError("udh", tpdu.ErrOverlength))
}

func FuzzContinuationHeader(f *testing.F) {
	f.Add([]byte{0x70, 0x80, 0x22, 0x7f, 0x81})
	f.Add([]byte{0x22})
	f.Add([]byte{0x6f, 0x80})
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, ids []byte) {
		ids = ids[:min(256, len(ids))]
		h := make(tpdu.UserDataHeader, len(ids))
		want := tpdu.UserDataHeader{}
		toolkit := false
		for i, id := range ids {
			h[i] = tpdu.InformationElement{ID: id, Data: []byte{byte(i)}}
			if id >= 0x70 && id <= 0x7f {
				toolkit = true
			} else if id != 0x22 {
				want = append(want, tpdu.InformationElement{ID: id, Data: []byte{byte(i)}})
			}
		}
		require.Equal(t, toolkit, h.HasToolkitSecurityHeader())
		rest := h.ContinuationHeader()
		require.Equal(t, want, rest)
		for i := range rest {
			rest[i].ID++
			rest[i].Data[0]++
		}
		for i, id := range ids {
			if h[i].ID != id || h[i].Data[0] != byte(i) {
				t.Fatal("continuation changed the source header")
			}
		}
	})
}

func FuzzSegmentHeaders(f *testing.F) {
	for _, id := range []byte{0, 8, 0x0a, 0x1a, 0x20, 0x22, 0x70, 0x71, 0x7f, 0x80} {
		f.Add(id, byte(0), false, uint16(263))
		f.Add(id, byte(1), true, uint16(1))
	}
	f.Fuzz(func(t *testing.T, id, pad byte, ref16 bool, size uint16) {
		data := make([]byte, int(pad)%125)
		ie := tpdu.InformationElement{ID: id, Data: data}
		p, err := tpdu.NewSubmit(tpdu.Dcs8BitData, tpdu.WithUDH(tpdu.UserDataHeader{{ID: 0x81}, ie}))
		require.NoError(t, err)
		before := p.Clone()
		msg := make([]byte, int(size)%1024)
		multi := len(msg) > 135-len(data)
		var cause error
		switch {
		case id == 0 || id == 8:
			cause = tpdu.ErrPresegmentedHeader
		case id >= 0x70 && id <= 0x7f && len(data) > 0:
			cause = tpdu.ErrInvalid
		case multi && (id == 0x20 || id >= 0x0a && id <= 0x1a):
			cause = tpdu.ErrSegmentSpecificHeader
		}
		mr, ref := &counter{}, &counter{}
		opts := []tpdu.SegmentationOption{tpdu.WithMR(mr), tpdu.WithConcatRef(ref)}
		overhead := 5
		concat := byte(0)
		if ref16 {
			opts = append(opts, tpdu.With16BitConcatRef)
			overhead, concat = 6, 8
		}
		parts, err := p.Segment(msg, opts...)
		require.Equal(t, before, *p)
		if cause != nil {
			require.Equal(t, tpdu.NewEncodeError("udh", cause), err)
			require.Nil(t, parts)
			require.Zero(t, mr.c)
			require.Zero(t, ref.c)
			return
		}
		require.NoError(t, err)
		require.Equal(t, len(parts), mr.c)
		if !multi {
			require.Len(t, parts, 1)
			require.Zero(t, ref.c)
			require.Equal(t, p.UDH, parts[0].UDH)
			require.True(t, bytes.Equal(msg, parts[0].UD))
			return
		}
		require.Equal(t, 1, ref.c)
		toolkit := id >= 0x70 && id <= 0x7f
		first := 135 - len(data) - overhead
		next := first
		if id == 0x22 || toolkit {
			next += 2 + len(data)
		}
		require.Len(t, parts, 1+(len(msg)-first+next-1)/next)
		for i, part := range parts {
			header := part.UDH
			want := p.UDH
			room := first
			if i > 0 {
				room = next
				if id == 0x22 || toolkit {
					want = want[:1]
				}
			}
			if toolkit {
				require.Equal(t, concat, header[0].ID)
				header = header[1:]
			} else {
				require.Equal(t, concat, header[len(header)-1].ID)
				header = header[:len(header)-1]
			}
			require.Equal(t, want, header)
			require.Len(t, part.UD, min(room, len(msg)))
			msg = msg[len(part.UD):]
		}
		require.Empty(t, msg)
	})
}
