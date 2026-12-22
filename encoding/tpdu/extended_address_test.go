// SPDX-License-Identifier: MIT

package tpdu_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/gomaja/go-sms/encoding/tpdu"
	"github.com/stretchr/testify/require"
)

// 3GPP TS 23.040 V20.1.0 §§9.1.2.3, 9.1.2.5 and 9.2.3.8.
func TestEmergencyAddress(t *testing.T) {
	for _, tc := range []struct{ number, category, wire string }{
		{"112", "", "04 f0 90 11 a2"},
		{"", "1", "02 f0 90 1a"},
		{"112", "1", "05 f0 90 11 a2 f1"},
		{"001", "02", "06 f0 90 00 a1 20"},
		{"12345678901234567", "", "12 f0 90 21 43 65 87 09 21 43 65 a7"},
	} {
		a, err := tpdu.NewEmergencyAddress(tc.number, tc.category)
		require.NoError(t, err)
		require.Equal(t, tc.number+"*"+tc.category, a.Number())
		wire, err := a.MarshalBinary()
		require.NoError(t, err)
		require.Equal(t, unhex(t, tc.wire), wire)
		var got tpdu.Address
		n, err := got.UnmarshalBinary(append(wire, 0xee))
		require.NoError(t, err)
		require.Equal(t, len(wire), n)
		require.Equal(t, a, got)
	}
	for _, tc := range [][2]string{{"", ""}, {"+112", "1"}, {"112", "*"}, {"12#", ""}, {"", "a"}, {"١", "2"}, {"", "０"}} {
		_, err := tpdu.NewEmergencyAddress(tc[0], tc[1])
		require.ErrorIs(t, err, tpdu.ErrInvalid)
	}
	for _, tc := range [][2]string{{strings.Repeat("1", 18), ""}, {"1", strings.Repeat("2", 17)}} {
		_, err := tpdu.NewEmergencyAddress(tc[0], tc[1])
		require.ErrorIs(t, err, tpdu.ErrOverlength)
	}
}

func TestExtendedAddress(t *testing.T) {
	var a tpdu.Address
	for i := 0; i < 8; i++ {
		require.NoError(t, a.SetExtendedTypeOfNumber(tpdu.ExtendedTypeOfNumber(i)))
		require.Equal(t, byte(0x80|i<<4), a.ExtendedTOA)
	}
	for i := 0; i < 8; i++ {
		raw := byte(0x80 | i<<4 | 0xd)
		wire := []byte{4, 0xf1, raw, 0x11, 0xa2}
		n, err := a.UnmarshalBinary(wire)
		require.NoError(t, err)
		require.Equal(t, 5, n)
		require.Equal(t, tpdu.Address{TOA: 0xf1, ExtendedTOA: raw, Addr: "112*"}, a)
		ton, ok := a.ExtendedTypeOfNumber()
		require.True(t, ok)
		want := tpdu.ExtendedTonUnknown
		switch i {
		case 1:
			want = tpdu.ExtendedTonEmergency
		case 7:
			want = tpdu.ExtendedTonExtension
		}
		require.Equal(t, want, ton)
		b, err := a.MarshalBinary()
		require.NoError(t, err)
		require.Equal(t, wire, b)
	}
	for i := 0; i < 16; i++ {
		a.TOA = byte(i)
		require.NoError(t, a.SetExtendedTypeOfNumber(tpdu.ExtendedTonEmergency))
		require.Equal(t, byte(0xf0+i), a.TOA)
		require.Equal(t, byte(0x90), a.ExtendedTOA)
		require.Equal(t, tpdu.NumberingPlan(i), a.NumberingPlan())
		want := tpdu.NumberingPlan(i)
		if i == 2 || i == 7 || i >= 11 {
			want = tpdu.NpUnknown
		}
		require.Equal(t, want, a.EffectiveNumberingPlan())
	}
	before := a
	require.ErrorIs(t, a.SetExtendedTypeOfNumber(8), tpdu.ErrInvalid)
	require.Equal(t, before, a)
	a.SetTypeOfNumber(tpdu.TonNational)
	require.Zero(t, a.ExtendedTOA)
	ton, ok := a.ExtendedTypeOfNumber()
	require.False(t, ok)
	require.Equal(t, tpdu.ExtendedTonUnknown, ton)
	a.ExtendedTOA = 0x90
	_, err := a.MarshalBinary()
	require.Equal(t, tpdu.NewEncodeError("addr", tpdu.ErrInvalid), err)
	a = before
	a.SetNumber("+12")
	require.Equal(t, tpdu.Address{TOA: 0x91, Addr: "12"}, a)
	a = before
	_, err = a.UnmarshalBinary([]byte{2, 0x81, 0x21})
	require.NoError(t, err)
	require.Zero(t, a.ExtendedTOA)
	a = before
	_, err = a.UnmarshalBinary([]byte{4, 0xf1})
	require.Equal(t, tpdu.NewDecodeError("addr", 2, tpdu.ErrUnderflow), err)
	require.Equal(t, tpdu.Address{}, a)
	a = before
	_, err = a.UnmarshalBinary([]byte{19, 0xf1})
	require.Equal(t, tpdu.NewDecodeError("addr", 0, tpdu.ErrOverlength), err)
	require.Equal(t, tpdu.Address{}, a)
	a = before
	a.Addr = strings.Repeat("1", 19)
	_, err = a.MarshalBinary()
	require.ErrorIs(t, err, tpdu.ErrOverlength)
}

func TestExtendedAddressAlignment(t *testing.T) {
	for _, l := range []int{4, 18, 19, 21, 255} {
		wire := []byte{1, 0, byte(l), 0xf1, 0x90}
		value := bytes.Repeat([]byte{0x11}, (l+1)/2)
		if l == 4 {
			value[1] = 0xa2
		}
		if l%2 != 0 {
			value[len(value)-1] |= 0xf0
		}
		wire = append(wire, value...)
		wire = append(wire, 0x7f, 4, 1, 0x41)
		p := tpdu.TPDU{Direction: tpdu.MO}
		err := p.UnmarshalBinary(wire)
		ds, gotErr := p.Inspect(wire)
		require.Equal(t, err, gotErr)
		if l > 18 {
			require.Equal(t, tpdu.NewDecodeError("SmsSubmit.da.addr", 2, tpdu.ErrOverlength), err)
			require.Equal(t, []tpdu.Departure{{Err: err, Rejected: true}}, ds)
		} else {
			require.NoError(t, err)
			require.Empty(t, ds)
			b, err := p.MarshalBinary()
			require.NoError(t, err)
			require.Equal(t, wire, b)
		}
		require.Equal(t, byte(0x90), p.DA.ExtendedTOA)
		require.Len(t, p.DA.Addr, l)
		if l == 4 {
			require.Equal(t, "112*", p.DA.Addr)
		}
		require.Equal(t, byte(0x7f), p.PID)
		require.Equal(t, tpdu.DCS(4), p.DCS)
		require.Equal(t, tpdu.UserData{0x41}, p.UD)
	}
}

func TestExtendedAddressInIE(t *testing.T) {
	a := tpdu.Address{TOA: 0xf1, ExtendedTOA: 0x90, Addr: "112*"}
	ie := tpdu.InformationElement{ID: tpdu.IEIReplyAddress, Data: unhex(t, "04 f1 90 11 a2")}
	got, err := ie.ReplyAddress()
	require.NoError(t, err)
	require.Equal(t, a, got)
	ie.Data = []byte{19, 0xf1, 0x90}
	_, err = ie.ReplyAddress()
	require.ErrorIs(t, err, tpdu.ErrOverlength)
	ie.Data = []byte{4, 0xf1, 0x90, 0x11}
	_, err = ie.ReplyAddress()
	require.ErrorIs(t, err, tpdu.ErrUnderflow)
	ie = tpdu.InformationElement{ID: tpdu.IEIEnhancedVoiceMail, Data: unhex(t, "00 04 f1 90 11 a2 07 01 12 34 05 00 02 f0 90 1a")}
	v, err := ie.EnhancedVoiceMail()
	require.NoError(t, err)
	require.Equal(t, a, v.AccessAddress)
	require.Equal(t, 7, v.VoiceMessages)
	require.Len(t, v.Notifications, 1)
	require.Equal(t, tpdu.Address{TOA: 0xf0, ExtendedTOA: 0x90, Addr: "*1"}, v.Notifications[0].CallingLineIdentity)
}

func FuzzExtendedAddress(f *testing.F) {
	f.Add([]byte{4, 0xf1, 0x90, 0x11, 0xa2})
	f.Add([]byte{0, 0xff})
	f.Add([]byte{1, 0x70, 0xb7, 0xf3})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) < 2 {
			return
		}
		src := bytes.Clone(data[:min(len(data), 132)])
		src[1] |= 0x70
		var a tpdu.Address
		n, err := a.UnmarshalBinary(src)
		if err != nil {
			return
		}
		if n != 3+(int(src[0])+1)/2 || n > 12 || n > len(src) || a.TOA != src[1] || a.ExtendedTOA != src[2] || len(a.Addr) != int(src[0]) {
			t.Fatalf("bad decode: %d %#v", n, a)
		}
		// Fill can be normalized, so compare decoded values.
		wire, err := a.MarshalBinary()
		require.NoError(t, err)
		var b tpdu.Address
		m, err := b.UnmarshalBinary(wire)
		require.NoError(t, err)
		require.Equal(t, n, m)
		require.Equal(t, a, b)
	})
}

func FuzzExtendedAddressInIE(f *testing.F) {
	f.Add([]byte{4, 0xf1, 0x90, 0x11, 0xa2})
	f.Add([]byte{2, 0xf0, 0x90, 0x1a, 0xff})
	f.Add([]byte{1, 0xf0})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) < 2 {
			return
		}
		src := bytes.Clone(data[:min(len(data), 250)])
		src[1] |= 0x70
		var a tpdu.Address
		n, err := a.UnmarshalBinary(src)
		reply := tpdu.InformationElement{ID: tpdu.IEIReplyAddress, Data: src}
		got, re := reply.ReplyAddress()
		vm := tpdu.InformationElement{ID: tpdu.IEIEnhancedVoiceMail, Data: append(append([]byte{0}, src...), 7, 0)}
		v, ve := vm.EnhancedVoiceMail()
		valid := err == nil && n == len(src)
		if (re == nil) != valid || valid && (got != a || ve != nil || v.VoiceMessages != 7) ||
			ve == nil && (err != nil || v.AccessAddress != a) {
			t.Fatalf("address %x: %v, reply %v, voicemail %v", src, err, re, ve)
		}
	})
}
