// SPDX-License-Identifier: MIT

package tpdu_test

import (
	"bytes"
	"testing"

	"github.com/gomaja/go-sms/encoding/tpdu"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 3GPP TS 31.115 Sections 4.3 (Figure 2) and 4.5. The packet contents
// are opaque to the TPDU layer.
func TestSegmentToolkit(t *testing.T) {
	for _, tc := range []struct {
		name    string
		id      byte
		ref16   bool
		headers []string
		lengths []int
	}{
		{"single", 0x70, false, []string{"02 70 00"}, []int{137}},
		{"single16", 0x71, true, []string{"02 71 00"}, []int{137}},
		{"two", 0x70, false, []string{"07 00 03 34 02 01 70 00", "05 00 03 34 02 02"}, []int{132, 6}},
		{"two16", 0x71, true, []string{"08 08 04 12 34 02 01 71 00", "06 08 04 12 34 02 02"}, []int{131, 7}},
		{"full", 0x71, false, []string{"07 00 03 34 02 01 71 00", "05 00 03 34 02 02"}, []int{132, 134}},
		{"full16", 0x70, true, []string{"08 08 04 12 34 02 01 70 00", "06 08 04 12 34 02 02"}, []int{131, 133}},
		{"figure2", 0x70, false, []string{"07 00 03 34 03 01 70 00", "05 00 03 34 03 02", "05 00 03 34 03 03"}, []int{132, 134, 34}},
		{"three16", 0x71, true, []string{"08 08 04 12 34 03 01 71 00", "06 08 04 12 34 03 02", "06 08 04 12 34 03 03"}, []int{131, 133, 36}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := tpdu.NewSubmit(tpdu.DcsUSIMDataDownload, tpdu.WithUDH(tpdu.UserDataHeader{{ID: tc.id}}))
			require.NoError(t, err)
			ref := &counter{c: 0x1233}
			opts := []tpdu.SegmentationOption{tpdu.WithConcatRef(ref)}
			if tc.ref16 {
				opts = append(opts, tpdu.With16BitConcatRef)
			}
			size := 0
			for _, n := range tc.lengths {
				size += n
			}
			msg := make([]byte, size)
			for i := range msg {
				msg[i] = byte(i)
			}
			parts, err := p.Segment(msg, opts...)
			require.NoError(t, err)
			require.Len(t, parts, len(tc.lengths))
			if len(parts) == 1 {
				assert.Equal(t, 0x1233, ref.c)
			} else {
				assert.Equal(t, 0x1234, ref.c)
			}
			for i, part := range parts {
				n := tc.lengths[i]
				h := unhex(t, tc.headers[i])
				assert.True(t, part.UDHI())
				assert.Equal(t, tpdu.MaxUDL-len(h), part.UDBlockSize())
				assert.Equal(t, tpdu.UserData(msg[:n]), part.UD)
				assert.Equal(t, n, cap(part.UD))
				assert.Equal(t, byte(i), part.MR)
				wire, err := part.MarshalBinary()
				require.NoError(t, err)
				want := append([]byte{byte(len(h) + n)}, h...)
				want = append(want, msg[:n]...)
				require.GreaterOrEqual(t, len(wire), len(want))
				assert.Equal(t, want, wire[len(wire)-len(want):])
				msg = msg[n:]
			}
		})
	}
}

// A proprietary IE keeps the split tests independent of the binary-only
// Command and Response Packet identifiers.
// The first-only IE rule applies independently of the DCS (3GPP TS 23.040
// Section 9.2.3.24.7). Exercise both splits, including a second boundary
// shifted by a short first segment. Secured SMS-PP itself uses 8-bit data
// (3GPP TS 31.115 Section 4.1).
func TestSegmentToolkitCoding(t *testing.T) {
	for _, tc := range []struct {
		name     string
		dcs      tpdu.DCS
		ref16    bool
		sequence string
		offsets  []int
		lengths  []int
	}{
		{"7bit", 0, false, "", nil, []int{150, 153, 97}},
		{"7bit odd escapes", 0, false, "\x1b\x1b\x1b\x65", []int{147, 299}, []int{149, 152, 99}},
		{"7bit paired escapes", 0, false, "\x1b\x1b", []int{148, 301}, []int{150, 153, 97}},
		{"7bit ref16", 0, true, "\x1b\x65", []int{148, 299}, []int{148, 151, 101}},
		{"ucs2", 0x08, false, "", nil, []int{132, 134, 134}},
		{"ucs2 pairs", 0x08, false, "\xd8\x3d\xde\x01", []int{130, 262}, []int{130, 132, 134, 4}},
		{"ucs2 exact fit", 0x08, false, "\xd8\x3d\xde\x01", []int{128, 262}, []int{132, 134, 134}},
		{"ucs2 ref16", 0x08, true, "\xd8\x3d\xde\x01", []int{128, 258}, []int{128, 130, 132, 10}},
		{"compressed", 0x20, false, "\xd8\x1b\xde\x01", []int{130, 264}, []int{132, 134, 134}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg := make([]byte, 400)
			for _, offset := range tc.offsets {
				copy(msg[offset:], tc.sequence)
			}
			p, err := tpdu.NewDeliver(tc.dcs, tpdu.WithUDH(tpdu.UserDataHeader{{ID: 0x7e}}))
			require.NoError(t, err)
			var opts []tpdu.SegmentationOption
			if tc.ref16 {
				opts = append(opts, tpdu.With16BitConcatRef)
			}
			parts, err := p.Segment(msg, opts...)
			require.NoError(t, err)
			require.Equal(t, len(tc.lengths), len(parts))
			for i, part := range parts {
				n := tc.lengths[i]
				require.Equal(t, n, len(part.UD))
				assert.Equal(t, n, cap(part.UD))
				wire, err := part.MarshalBinary()
				require.NoError(t, err)
				var got tpdu.TPDU
				require.NoError(t, got.UnmarshalBinary(wire))
				assert.Equal(t, tpdu.UserData(msg[:n]), got.UD)
				msg = msg[n:]
				ci, err := got.UDH[0].ConcatInfo()
				require.NoError(t, err)
				assert.Equal(t, tpdu.ConcatInfo{Ref: 1, Ref16Bit: tc.ref16, Total: len(parts), Seqno: i + 1}, ci)
				if i == 0 {
					assert.Equal(t, p.UDH, got.UDH[1:])
				} else {
					assert.Len(t, got.UDH, 1)
				}
			}
			assert.Empty(t, msg)
		})
	}
}

func TestSegmentSecuredPacketCoding(t *testing.T) {
	for _, id := range []byte{tpdu.IEICommandPacket, tpdu.IEIResponsePacket} {
		for _, dcs := range []tpdu.DCS{0, 0x08, 0x20, 0x24, 0x28, 0x80, 0xe0, 0xf2} {
			p, err := tpdu.NewSubmit(dcs, tpdu.WithUDH(tpdu.UserDataHeader{{ID: id}}))
			require.NoError(t, err)
			for _, n := range []int{0, 2, 300} {
				requireSegmentFailure(t, *p, make([]byte, n), tpdu.NewEncodeError("udh", tpdu.ErrInvalid))
			}
		}
		// Inspection and forwarding preserve an incoming UCS2 packet.
		wire := []byte{0x41, 0, 2, 0x91, 0x21, 0, 8, 5, 2, id, 0, 0, 'A'}
		p := tpdu.TPDU{Direction: tpdu.MO}
		_, err := p.Inspect(wire)
		require.NoError(t, err)
		require.Equal(t, id, p.UDH[0].ID)
		out, err := p.MarshalBinary()
		require.NoError(t, err)
		require.Equal(t, wire, out)
	}
}

func TestSegmentToolkitCommand(t *testing.T) {
	for _, id := range []byte{tpdu.IEICommandPacket, tpdu.IEIResponsePacket} {
		p, err := tpdu.NewCommand(tpdu.DCS(0x24), tpdu.WithUDH(tpdu.UserDataHeader{{ID: id}}))
		require.NoError(t, err)
		parts, err := p.Segment([]byte{0xff, 0x00})
		require.NoError(t, err)
		require.Len(t, parts, 1)
		wire, err := parts[0].MarshalBinary()
		require.NoError(t, err)
		assert.Equal(t, []byte{0x42, 0, 0, 0, 0, 0, 0, 5, 2, id, 0, 0xff, 0}, wire)

		p.UDH[0].Data = []byte{1}
		requireSegmentFailure(t, *p, nil, tpdu.NewEncodeError("udh", tpdu.ErrInvalid))
	}
}

func TestSegmentToolkitMixed(t *testing.T) {
	h := tpdu.UserDataHeader{{ID: 0x6f, Data: []byte{1}}, {ID: 0x70}, {ID: 0x80}, {ID: 0x7f}}
	p, err := tpdu.NewDeliver(tpdu.Dcs8BitData, tpdu.WithUDH(h))
	require.NoError(t, err)
	parts, err := p.Segment(make([]byte, 254))
	require.NoError(t, err)
	require.Len(t, parts, 2)
	assert.Equal(t, h, p.UDH)
	assert.Len(t, parts[0].UD, 125)
	assert.Len(t, parts[1].UD, 129)
	assert.Equal(t, h, parts[0].UDH[1:])
	assert.Equal(t, tpdu.UserDataHeader{h[0], h[2]}, parts[1].UDH[1:])
}

// With only one septet or one UCS2 unit left in segment 1, an escape
// sequence or surrogate pair can still fit in a continuation.
func TestSegmentToolkitMinimalRoom(t *testing.T) {
	for _, tc := range []struct {
		name         string
		dcs          tpdu.DCS
		padding      int
		single, pair string
	}{
		{"7bit", 0, 129, "A", "\x1b\x65"},
		{"ucs2", 0x08, 128, "\x00A", "\xd8\x3d\xde\x01"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := tpdu.NewSubmit(tc.dcs, tpdu.WithUDH(tpdu.UserDataHeader{
				{ID: 0x80, Data: make([]byte, tc.padding)}, {ID: 0x7e},
			}))
			require.NoError(t, err)
			tail := bytes.Repeat([]byte(tc.single), 4)
			msg := append([]byte(tc.single+tc.pair), tail...)
			parts, err := p.Segment(msg)
			require.NoError(t, err)
			require.Greater(t, len(parts), 1)
			assert.Equal(t, tc.single, string(parts[0].UD))
			assert.True(t, bytes.HasPrefix(parts[1].UD, []byte(tc.pair)))
			parts, err = p.Segment(append([]byte(tc.pair+tc.single), tail...))
			require.ErrorIs(t, err, tpdu.ErrOverlength)
			assert.Nil(t, parts)
		})
	}
}

func TestSegmentToolkitBoundaryLimit(t *testing.T) {
	// The message would fit exactly in 255 segments if the escape at
	// the end of segment 2 could be separated from the following septet.
	p, err := tpdu.NewSubmit(tpdu.WithUDH(tpdu.UserDataHeader{{ID: 0x7e}}))
	require.NoError(t, err)
	msg := make([]byte, 150+254*153)
	msg[150+152], msg[150+153] = 0x1b, 0x65
	ref, mr := &counter{}, &counter{}
	parts, err := p.Segment(msg, tpdu.WithConcatRef(ref), tpdu.WithMR(mr))
	require.ErrorIs(t, err, tpdu.ErrTooManySegments)
	assert.Nil(t, parts)
	assert.Zero(t, ref.c)
	assert.Zero(t, mr.c)
	parts, err = p.Segment(msg[:len(msg)-1])
	require.NoError(t, err)
	require.Len(t, parts, 255)
	assert.Len(t, parts[1].UD, 152)
	assert.Len(t, parts[254].UD, 153)
}

func TestSegmentToolkitLimit(t *testing.T) {
	for _, ref16 := range []bool{false, true} {
		p, err := tpdu.NewSubmit(tpdu.Dcs8BitData, tpdu.WithUDH(tpdu.UserDataHeader{{ID: 0x71}}))
		require.NoError(t, err)
		mr, ref := &counter{}, &counter{}
		opts := []tpdu.SegmentationOption{tpdu.WithMR(mr), tpdu.WithConcatRef(ref)}
		n := 132 + 254*134
		if ref16 {
			opts = append(opts, tpdu.With16BitConcatRef)
			n = 131 + 254*133
		}
		parts, err := p.Segment(make([]byte, n+1), opts...)
		require.ErrorIs(t, err, tpdu.ErrTooManySegments)
		assert.Nil(t, parts)
		assert.Zero(t, mr.c)
		assert.Zero(t, ref.c)
		parts, err = p.Segment(make([]byte, n), opts...)
		require.NoError(t, err)
		require.Len(t, parts, 255)
		ci, ok := parts[254].ConcatInfo()
		require.True(t, ok)
		assert.Equal(t, tpdu.ConcatInfo{Ref: 1, Ref16Bit: ref16, Total: 255, Seqno: 255}, ci)
		assert.Equal(t, 255, mr.c)
		assert.Equal(t, 1, ref.c)
	}
}

func TestToolkitConstants(t *testing.T) {
	assert.Equal(t, []byte{0x70, 0x71, 0x70, 0x7f}, []byte{
		tpdu.IEICommandPacket, tpdu.IEIResponsePacket,
		tpdu.IEISIMToolkitSecurityHeaderMin, tpdu.IEISIMToolkitSecurityHeaderMax,
	})
	for id := range 256 {
		assert.Equal(t, id >= 0x70 && id <= 0x7f, tpdu.IsToolkitSecurityHeader(byte(id)), "IEI %02x", id)
	}
	assert.Equal(t, []byte{0x7d, 0x7e, 0x7f}, []byte{tpdu.PIDMEDownload, tpdu.PIDMEDePersonalization, tpdu.PIDUSIMDataDownload})
	assert.Equal(t, []byte{0xd0, 0xd1, 0xd2, 0xd3, 0xd4, 0xd5}, []byte{
		tpdu.FCSUSIMSMSStorageFull, tpdu.FCSNoSMSStorageCapabilityInUSIM, tpdu.FCSErrorInMS,
		tpdu.FCSMemoryCapacityExceeded, tpdu.FCSUSIMToolkitBusy, tpdu.FCSUSIMDataDownloadError,
	})
	assert.Equal(t, tpdu.DCS(0xf6), tpdu.DcsUSIMDataDownload)
	assert.Equal(t, tpdu.Alpha8Bit, tpdu.DcsUSIMDataDownload.Alphabet())
	assert.Equal(t, tpdu.MClass2, tpdu.DcsUSIMDataDownload.Class())
	assert.False(t, tpdu.DcsUSIMDataDownload.Compressed())
}

func TestNewDeliverReport(t *testing.T) {
	p, err := tpdu.NewDeliverReport()
	require.NoError(t, err)
	assert.Equal(t, tpdu.SmsDeliverReport, p.SmsType())
	assert.Equal(t, tpdu.RPAck, p.RPMessage)
	p, err = tpdu.NewDeliverReport(tpdu.RPMessage(-1))
	require.ErrorIs(t, err, tpdu.ErrInvalid)
	assert.Nil(t, p)

	// A UICC response carries its header in TP-UD with TP-UDHI clear
	// (3GPP TS 31.115 Sections 4.1 and 4.4). The ME copies the original
	// PID and DCS into the RP-ACK (3GPP TS 31.111 Section 7.1.1.1).
	por := unhex(t, "00 0b 0a 01 02 03 00 00 00 00 01 00 00")
	for _, tc := range []struct {
		rp     tpdu.RPMessage
		fcs    byte
		prefix string
	}{
		{tpdu.RPAck, 0, "00 07 7f f6 10 02 71 00"},
		// Codec coverage only. The SMS-PP procedure above returns the
		// response data in RP-ACK, including for 62 XX, 63 XX and 6F XX.
		{tpdu.RPError, tpdu.FCSUSIMDataDownloadError, "00 d5 07 7f f6 10 02 71 00"},
	} {
		t.Run(tc.rp.String(), func(t *testing.T) {
			report, err := tpdu.NewDeliverReport(tc.rp, tpdu.DcsUSIMDataDownload)
			require.NoError(t, err)
			report.SetPID(tpdu.PIDUSIMDataDownload)
			report.FCS = tc.fcs
			report.SetUD(append([]byte{2, 0x71, 0}, por...))
			wire, err := report.MarshalBinary()
			require.NoError(t, err)
			assert.Equal(t, append(unhex(t, tc.prefix), por...), wire)
			got := tpdu.TPDU{Direction: tpdu.MO, RPMessage: tc.rp}
			require.NoError(t, got.UnmarshalBinary(wire))
			assert.Equal(t, tc.fcs, got.FCS)
			assert.Equal(t, tpdu.PIDUSIMDataDownload, got.PID)
			assert.Equal(t, tpdu.DcsUSIMDataDownload, got.DCS)
			assert.Equal(t, tpdu.SmsDeliverReport, got.SmsType())
			assert.False(t, got.UDHI())
			assert.Nil(t, got.UDH)
			h, data, err := tpdu.ParseUserDataAssumingHeader(got.UD)
			require.NoError(t, err)
			assert.Equal(t, tpdu.UserDataHeader{{ID: tpdu.IEIResponsePacket}}, h)
			assert.Equal(t, tpdu.UserData(por), data)
			again, err := got.MarshalBinary()
			require.NoError(t, err)
			assert.Equal(t, wire, again)
		})
	}
}

// For UICC status 93 00 the ME may retry or report Toolkit Busy
// (3GPP TS 31.111 Section 7.1.1.1 and 3GPP TS 23.040 Section 9.2.3.22).
func TestDeliverReportToolkitBusy(t *testing.T) {
	report, err := tpdu.NewDeliverReport(tpdu.RPError)
	require.NoError(t, err)
	report.FCS = tpdu.FCSUSIMToolkitBusy
	wire, err := report.MarshalBinary()
	require.NoError(t, err)
	assert.Equal(t, unhex(t, "00 d4 00"), wire)
	got := tpdu.TPDU{Direction: tpdu.MO, RPMessage: tpdu.RPError}
	require.NoError(t, got.UnmarshalBinary(wire))
	assert.Equal(t, tpdu.FCSUSIMToolkitBusy, got.FailureCause())
	assert.Nil(t, got.UD)
}

func TestParseUserDataAssumingHeader(t *testing.T) {
	for _, tc := range []struct {
		name string
		ud   []byte
		err  error
	}{
		{"missing UDHL", nil, tpdu.ErrUnderflow},
		{"short UDH", []byte{3, 0x71, 0}, tpdu.ErrUnderflow},
		{"max UDHL", []byte{255, 0, 0}, tpdu.ErrUnderflow},
		{"missing IEDL", []byte{1, 0x71, 0}, tpdu.ErrInvalid},
		{"IE crosses UDHL", []byte{2, 0x71, 1, 0xaa}, tpdu.ErrInvalid},
		{"trailing IEI", []byte{3, 0x71, 0, 0x70, 0}, tpdu.ErrInvalid},
		{"oversize", make([]byte, 160), tpdu.ErrOverlength},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, data, err := tpdu.ParseUserDataAssumingHeader(tc.ud)
			assert.ErrorIs(t, err, tc.err)
			assert.Nil(t, h)
			assert.Nil(t, data)
		})
	}
	h, data, err := tpdu.ParseUserDataAssumingHeader(make([]byte, 159))
	require.NoError(t, err)
	assert.Equal(t, tpdu.UserDataHeader{}, h)
	assert.Len(t, data, 158)

	// The bytes following TP-UD in a receive buffer are outside the payload.
	buf := unhex(t, "07 00 03 34 03 01 71 00 de ad ff")
	h, data, err = tpdu.ParseUserDataAssumingHeader(buf[:10])
	require.NoError(t, err)
	assert.Equal(t, tpdu.UserDataHeader{
		{ID: tpdu.IEIConcat8Bit, Data: []byte{0x34, 3, 1}},
		{ID: tpdu.IEIResponsePacket},
	}, h)
	require.Equal(t, tpdu.UserData{0xde, 0xad}, data)
	assert.Equal(t, 2, cap(data))
	assert.NotSame(t, &buf[8], &data[0])
	assert.Equal(t, tpdu.UserData{0xde, 0xad, 0}, append(data, 0))
	assert.Equal(t, byte(0xff), buf[10])
}

func FuzzParseUserDataAssumingHeader(f *testing.F) {
	for _, seed := range []string{
		"", "00", "02 71 00", "02 71 00 de ad",
		"07 00 03 34 03 01 71 00 80", "06 08 04 12 34 03 02 ff",
		"ff", "01 71 00", "02 71 01 ff", "03 71 00 00",
	} {
		f.Add(unhex(f, seed))
	}
	f.Add(make([]byte, 159))
	f.Add(make([]byte, 160))
	f.Fuzz(func(t *testing.T, ud []byte) {
		h, data, err := tpdu.ParseUserDataAssumingHeader(ud)
		// Walk the length octets independently. No IE can consume payload.
		valid := len(ud) > 0 && len(ud) <= 159 && int(ud[0]) < len(ud)
		if valid {
			end := 1 + int(ud[0])
			for i := 1; i < end; {
				if end-i < 2 || int(ud[i+1]) > end-i-2 {
					valid = false
					break
				}
				i += 2 + int(ud[i+1])
			}
		}
		if !valid {
			require.Error(t, err)
			require.Nil(t, h)
			require.Nil(t, data)
			return
		}
		require.NoError(t, err)
		wire, err := h.MarshalBinary()
		require.NoError(t, err)
		require.Equal(t, 1+int(ud[0]), len(wire))
		require.Equal(t, len(data), cap(data))
		require.Equal(t, ud, append(wire, data...))
	})
}

func FuzzSegmentToolkit(f *testing.F) {
	for _, n := range []int{0, 137, 138, 264, 265, 266, 267, 300} {
		f.Add(byte(0x70), false, make([]byte, n))
		f.Add(byte(0x71), true, make([]byte, n))
	}
	f.Fuzz(func(t *testing.T, id byte, ref16 bool, msg []byte) {
		id = 0x70 | (id & 0x0f)
		p, err := tpdu.NewSubmit(tpdu.DcsUSIMDataDownload, tpdu.WithUDH(tpdu.UserDataHeader{{ID: id}}))
		require.NoError(t, err)
		var opts []tpdu.SegmentationOption
		first, next := 132, 134
		if ref16 {
			opts = append(opts, tpdu.With16BitConcatRef)
			first, next = 131, 133
		}
		parts, err := p.Segment(msg, opts...)
		if len(msg) > first+254*next {
			require.ErrorIs(t, err, tpdu.ErrTooManySegments)
			require.Nil(t, parts)
			return
		}
		require.NoError(t, err)
		if len(msg) <= 137 {
			require.Len(t, parts, 1)
			require.Equal(t, p.UDH, parts[0].UDH)
			require.True(t, bytes.Equal(msg, parts[0].UD))
			return
		}
		require.Len(t, parts, 1+(len(msg)-first+next-1)/next)
		for i, part := range parts {
			ci, ok := part.ConcatInfo()
			require.True(t, ok)
			require.Equal(t, tpdu.ConcatInfo{Ref: 1, Ref16Bit: ref16, Total: len(parts), Seqno: i + 1}, ci)
			n := min(next, len(msg))
			if i == 0 {
				n = first
				require.Len(t, part.UDH, 2)
				require.Equal(t, id, part.UDH[1].ID)
			} else {
				require.Len(t, part.UDH, 1)
			}
			require.Equal(t, tpdu.UserData(msg[:n]), part.UD)
			msg = msg[n:]
		}
		require.Empty(t, msg)
	})
}
