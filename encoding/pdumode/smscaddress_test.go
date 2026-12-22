// SPDX-License-Identifier: MIT

package pdumode_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/gomaja/go-sms/encoding/pdumode"
	"github.com/gomaja/go-sms/encoding/semioctet"
	"github.com/gomaja/go-sms/encoding/tpdu"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// smscFromNumber returns an SMSCAddress set up the way a caller would, with
// the SetNumber method promoted from tpdu.Address.
func smscFromNumber(number string) pdumode.SMSCAddress {
	var a pdumode.SMSCAddress
	a.SetNumber(number)
	return a
}

func TestSMSCAddressMarshalBinary(t *testing.T) {
	patterns := []struct {
		name string
		in   pdumode.SMSCAddress
		out  []byte
		err  error
	}{
		{
			"empty",
			pdumode.SMSCAddress{},
			[]byte{0},
			nil,
		},
		{
			"number",
			pdumode.SMSCAddress{
				Address: tpdu.Address{Addr: "61409865629", TOA: 0x91},
			},
			[]byte{7, 0x91, 0x16, 0x04, 0x89, 0x56, 0x26, 0xf9},
			nil,
		},
		{
			"present number",
			pdumode.SMSCAddress{
				Address: tpdu.Address{Addr: "61409865629", TOA: 0x91},
				Present: true,
			},
			[]byte{7, 0x91, 0x16, 0x04, 0x89, 0x56, 0x26, 0xf9},
			nil,
		},
		{
			"only toa",
			pdumode.SMSCAddress{
				Address: tpdu.Address{TOA: 0x91},
				Present: true,
			},
			nil,
			tpdu.NewEncodeError("addr", tpdu.ErrInvalid),
		},
		{
			"absent with toa",
			pdumode.SMSCAddress{
				Address: tpdu.Address{TOA: 0x91},
			},
			[]byte{0},
			nil,
		},
		// 3GPP TS 27.005 Section 3.1: <tosca> defaults as <toda> does,
		// "when first character of <da> is + (IRA 43) default is 145,
		// otherwise default is 129".
		{
			"set number",
			smscFromNumber("+61409865629"),
			[]byte{7, 0x91, 0x16, 0x04, 0x89, 0x56, 0x26, 0xf9},
			nil,
		},
		{
			"set number without plus",
			smscFromNumber("0409865629"),
			[]byte{6, 0x81, 0x40, 0x90, 0x68, 0x65, 0x92},
			nil,
		},
		{
			"toa without bit 7",
			pdumode.SMSCAddress{
				Address: tpdu.Address{Addr: "61409865629", TOA: 0x11},
			},
			[]byte{7, 0x91, 0x16, 0x04, 0x89, 0x56, 0x26, 0xf9},
			nil,
		},
		{
			"only zero toa",
			pdumode.SMSCAddress{Present: true},
			nil,
			tpdu.NewEncodeError("addr", tpdu.ErrInvalid),
		},
		{
			"number alphabet",
			pdumode.SMSCAddress{
				Address: tpdu.Address{Addr: "0123456789*#abc", TOA: 0x91},
			},
			[]byte{9, 0x91, 0x10, 0x32, 0x54, 0x76, 0x98, 0xba, 0xdc, 0xfe},
			nil,
		},
		{
			"alpha",
			pdumode.SMSCAddress{
				Address: tpdu.Address{Addr: "messages", TOA: 0xd1},
			},
			nil,
			tpdu.NewEncodeError("addr", semioctet.ErrInvalidDigit(0x6d)),
		},
		{
			"invalid number",
			pdumode.SMSCAddress{
				Address: tpdu.Address{Addr: "6140f98656", TOA: 0x91},
			},
			nil,
			tpdu.NewEncodeError("addr", semioctet.ErrInvalidDigit('f')),
		},
		{
			"max length",
			pdumode.SMSCAddress{
				Address: tpdu.Address{Addr: "12345678901234567890", TOA: 0x91},
			},
			[]byte{
				11, 0x91, 0x21, 0x43, 0x65, 0x87, 0x09, 0x21, 0x43, 0x65,
				0x87, 0x09,
			},
			nil,
		},
		{
			"overlength",
			pdumode.SMSCAddress{
				Address: tpdu.Address{Addr: "123456789012345678901", TOA: 0x91},
			},
			nil,
			tpdu.NewEncodeError("addr", tpdu.ErrOverlength),
		},
		{
			"length octet wrap",
			pdumode.SMSCAddress{
				Address: tpdu.Address{Addr: strings.Repeat("1", 510), TOA: 0x91},
			},
			nil,
			tpdu.NewEncodeError("addr", tpdu.ErrOverlength),
		},
	}
	for _, p := range patterns {
		f := func(t *testing.T) {
			b, err := p.in.MarshalBinary()
			assert.Equal(t, p.err, err)
			assert.Equal(t, p.out, b)
		}
		t.Run(p.name, f)
	}
}

func TestSMSCAddressUnmarshalBinary(t *testing.T) {
	patterns := []struct {
		name string
		in   []byte
		out  pdumode.SMSCAddress
		n    int
		err  error
	}{
		{
			"nil",
			nil,
			pdumode.SMSCAddress{},
			0,
			tpdu.NewDecodeError("length", 0, tpdu.ErrUnderflow),
		},
		{
			"only toa",
			[]byte{1, 0},
			pdumode.SMSCAddress{Present: true},
			2,
			nil,
		},
		{
			"only international toa",
			[]byte{1, 0x91, 0x01},
			pdumode.SMSCAddress{
				Address: tpdu.Address{TOA: 0x91},
				Present: true,
			},
			2,
			nil,
		},
		{
			"only fill",
			[]byte{2, 0x91, 0xff},
			pdumode.SMSCAddress{
				Address: tpdu.Address{TOA: 0x91},
				Present: true,
			},
			3,
			nil,
		},
		{
			"number",
			[]byte{7, 0x91, 0x16, 0x04, 0x89, 0x56, 0x26, 0xf9},
			pdumode.SMSCAddress{
				Address: tpdu.Address{Addr: "61409865629", TOA: 0x91},
				Present: true,
			},
			8,
			nil,
		},
		{
			"number alphabet",
			[]byte{9, 0x91, 0x10, 0x32, 0x54, 0x76, 0x98, 0xba, 0xdc, 0xfe},
			pdumode.SMSCAddress{
				Address: tpdu.Address{Addr: "0123456789*#abc", TOA: 0x91},
				Present: true,
			},
			10,
			nil,
		},
		{
			"alpha",
			[]byte{8, 0xd1, 0xED, 0xF2, 0x7C, 0x1E, 0x3E, 0x97, 0xE7},
			pdumode.SMSCAddress{
				Address: tpdu.Address{Addr: "bc2a7c1c3797c", TOA: 0xd1},
				Present: true,
			},
			9,
			nil,
		},
		{
			"toa without bit 7",
			[]byte{7, 0x11, 0x16, 0x04, 0x89, 0x56, 0x26, 0xf9},
			pdumode.SMSCAddress{
				Address: tpdu.Address{Addr: "61409865629", TOA: 0x11},
				Present: true,
			},
			8,
			nil,
		},
		{
			"zero length",
			[]byte{0},
			pdumode.SMSCAddress{},
			1,
			nil,
		},
		{
			"short number",
			[]byte{11, 0x91, 0x16, 0x04, 0x89, 0x56},
			pdumode.SMSCAddress{},
			6,
			tpdu.NewDecodeError("addr", 2, tpdu.ErrUnderflow),
		},
		{
			"short number pad",
			[]byte{11, 0x91, 0x16, 0x04, 0x89, 0x56, 0x97, 0xf7},
			pdumode.SMSCAddress{},
			8,
			tpdu.NewDecodeError("addr", 2, tpdu.ErrUnderflow),
		},
		{
			"max length",
			[]byte{
				11, 0x91, 0x21, 0x43, 0x65, 0x87, 0x09, 0x21, 0x43, 0x65,
				0x87, 0x09, 0x01,
			},
			pdumode.SMSCAddress{
				Address: tpdu.Address{Addr: "12345678901234567890", TOA: 0x91},
				Present: true,
			},
			12,
			nil,
		},
		{
			"overlength",
			[]byte{
				12, 0x91, 0x21, 0x43, 0x65, 0x87, 0x09, 0x21, 0x43, 0x65,
				0x87, 0x09, 0xf1,
			},
			pdumode.SMSCAddress{},
			1,
			tpdu.NewDecodeError("length", 0, tpdu.ErrOverlength),
		},
		{
			"overlength max",
			append([]byte{0xff, 0x91}, bytes.Repeat([]byte{0x11}, 254)...),
			pdumode.SMSCAddress{},
			1,
			tpdu.NewDecodeError("length", 0, tpdu.ErrOverlength),
		},
		{
			"underflow alpha",
			[]byte{5, 0xd1, 0xCF, 0xE5, 0x39},
			pdumode.SMSCAddress{},
			5,
			tpdu.NewDecodeError("addr", 2, tpdu.ErrUnderflow),
		},
		{
			"underflow toa",
			[]byte{1},
			pdumode.SMSCAddress{},
			1,
			tpdu.NewDecodeError("toa", 1, tpdu.ErrUnderflow),
		},
	}
	for _, p := range patterns {
		f := func(t *testing.T) {
			a := pdumode.SMSCAddress{}
			n, err := a.UnmarshalBinary(p.in)
			assert.Equal(t, p.err, err)
			assert.Equal(t, p.n, n)
			assert.Equal(t, p.out, a)

			// Decoding into a used value must give the same result.
			u := pdumode.SMSCAddress{
				Address: tpdu.Address{Addr: "639170000293", TOA: 0x91},
				Present: true,
			}
			n, err = u.UnmarshalBinary(p.in)
			assert.Equal(t, p.err, err)
			assert.Equal(t, p.n, n)
			assert.Equal(t, p.out, u)
		}
		t.Run(p.name, f)
	}
}

// TestSMSCAddressRoundTrip checks that a decoded address marshals back to
// the same field, and in particular that an address with a TOA but no digits
// is kept for inspection but cannot marshal to length 1 or silently select
// the default SMSC with length 0 (TS 24.011 8.2.5.1 and 8.2.5.2; TS 27.005
// 4.3: "the SMSC address set with command Service Centre Address +CSCA is used").
func TestSMSCAddressRoundTrip(t *testing.T) {
	patterns := []struct {
		name string
		in   []byte
		out  []byte
	}{
		{"default", []byte{0}, []byte{0}},
		{"only toa", []byte{1, 0x91}, nil},
		{"only unknown toa", []byte{1, 0x81}, nil},
		{"only zero toa", []byte{1, 0x00}, nil},
		{
			"toa without bit 7",
			[]byte{7, 0x11, 0x16, 0x04, 0x89, 0x56, 0x26, 0xf9},
			[]byte{7, 0x91, 0x16, 0x04, 0x89, 0x56, 0x26, 0xf9},
		},
		{"only fill", []byte{2, 0x91, 0xff}, nil},
		{
			"number",
			[]byte{7, 0x91, 0x16, 0x04, 0x89, 0x56, 0x26, 0xf9},
			[]byte{7, 0x91, 0x16, 0x04, 0x89, 0x56, 0x26, 0xf9},
		},
	}
	for _, p := range patterns {
		f := func(t *testing.T) {
			var a pdumode.SMSCAddress
			n, err := a.UnmarshalBinary(p.in)
			require.NoError(t, err)
			require.Equal(t, len(p.in), n)
			b, err := a.MarshalBinary()
			if p.out == nil {
				assert.Equal(t, tpdu.NewEncodeError("addr", tpdu.ErrInvalid), err)
				assert.True(t, a.Present)
				assert.Empty(t, a.Addr)
				assert.Equal(t, p.in[1], a.TOA)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, p.out, b)

			pdu, err := pdumode.UnmarshalBinary(append(p.in, 0x01, 0x00))
			require.NoError(t, err)
			b, err = pdu.MarshalBinary()
			if p.out == nil {
				assert.Equal(t, tpdu.NewEncodeError("addr", tpdu.ErrInvalid), err)
				assert.Nil(t, b)
				h, err := pdu.MarshalHexString()
				assert.Equal(t, tpdu.NewEncodeError("addr", tpdu.ErrInvalid), err)
				assert.Empty(t, h)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, append(p.out, 0x01, 0x00), b)
		}
		t.Run(p.name, f)
	}
}

// smscSeeds are SMSC fields, and PDUs, used to seed the fuzz tests.
var smscSeeds = [][]byte{
	{},
	{0},
	{1},
	{1, 0},
	{1, 0x91},
	{2, 0x91, 0xff},
	{7, 0x91, 0x16, 0x04, 0x89, 0x56, 0x26, 0xf9},
	{7, 0x11, 0x16, 0x04, 0x89, 0x56, 0x26, 0xf9},
	{9, 0x91, 0x10, 0x32, 0x54, 0x76, 0x98, 0xba, 0xdc, 0xfe},
	{8, 0xd1, 0xED, 0xF2, 0x7C, 0x1E, 0x3E, 0x97, 0xE7},
	{11, 0x91, 0x16, 0x04, 0x89, 0x56},
	{11, 0x91, 0x21, 0x43, 0x65, 0x87, 0x09, 0x21, 0x43, 0x65, 0x87, 0x09},
	{12, 0x91, 0x21, 0x43, 0x65, 0x87, 0x09, 0x21, 0x43, 0x65, 0x87, 0x09, 0xf1},
	{0x07, 0x91, 0x36, 0x19, 0x07, 0x00, 0x20, 0x39, 0x01, 0x02, 0x03},
}

// FuzzSMSCAddressUnmarshalBinary checks which fields UnmarshalBinary accepts,
// that a failed decode leaves the address empty, and that every decoded
// address with digits marshals to a field that decodes to the same address,
// with only bit 7 of the TOA set. A present address without digits cannot
// marshal: TS 24.011 Sections 8.2.5.1 and 8.2.5.2 give a minimum length of 2.
func FuzzSMSCAddressUnmarshalBinary(f *testing.F) {
	for _, s := range smscSeeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src []byte) {
		a := pdumode.SMSCAddress{
			Address: tpdu.Address{Addr: "639170000293", TOA: 0x91},
			Present: true,
		}
		n, err := a.UnmarshalBinary(src)

		switch {
		case len(src) == 0:
			require.Equal(t, tpdu.NewDecodeError("length", 0, tpdu.ErrUnderflow), err)
			require.Equal(t, 0, n)
		case src[0] > 11:
			require.Equal(t, tpdu.NewDecodeError("length", 0, tpdu.ErrOverlength), err)
			require.Equal(t, 1, n)
		case src[0] == 0:
			require.NoError(t, err)
			require.Equal(t, 1, n)
		case len(src) < 2:
			require.Equal(t, tpdu.NewDecodeError("toa", 1, tpdu.ErrUnderflow), err)
			require.Equal(t, 1, n)
		case len(src) < 1+int(src[0]):
			require.Equal(t, tpdu.NewDecodeError("addr", 2, tpdu.ErrUnderflow), err)
			require.Equal(t, len(src), n)
		default:
			require.NoError(t, err)
			require.Equal(t, 1+int(src[0]), n)
			require.True(t, a.Present)
			require.Equal(t, src[1], a.TOA)
			require.LessOrEqual(t, len(a.Addr), 2*(int(src[0])-1))
		}
		if err != nil || src[0] == 0 {
			require.Equal(t, pdumode.SMSCAddress{}, a)
			if err != nil {
				return
			}
		}

		b, err := a.MarshalBinary()
		if a.Present && a.Addr == "" {
			require.Equal(t, tpdu.NewEncodeError("addr", tpdu.ErrInvalid), err)
			require.Nil(t, b)
			return
		}
		require.NoError(t, err)
		var c pdumode.SMSCAddress
		cn, err := c.UnmarshalBinary(b)
		require.NoError(t, err)
		require.Equal(t, len(b), cn)
		want := a
		if want.Present {
			want.TOA |= 0x80
		}
		assert.Equal(t, want, c)
		b2, err := c.MarshalBinary()
		require.NoError(t, err)
		assert.Equal(t, b, b2)
	})
}

func TestSMSCAddressLimitsAndFraming(t *testing.T) {
	a := smscFromNumber("!" + strings.Repeat("1", 1<<20))
	_, err := a.MarshalBinary()
	require.Equal(t, tpdu.NewEncodeError("addr", tpdu.ErrOverlength), err)
	// The SMSC length counts octets and includes a single TOA, even for 0xf1.
	a.Address = tpdu.Address{TOA: 0xf1, ExtendedTOA: 0x90, Addr: "112*"}
	wire, err := a.MarshalBinary()
	require.NoError(t, err)
	require.Equal(t, []byte{3, 0xf1, 0x11, 0xa2}, wire)
	n, err := a.UnmarshalBinary(wire)
	require.NoError(t, err)
	require.Equal(t, 4, n)
	require.Equal(t, tpdu.Address{TOA: 0xf1, Addr: "112*"}, a.Address)
}
