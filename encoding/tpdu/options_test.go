// Use of this source code is governed by an MIT-style
// license that can be found in the LICENSE file.

package tpdu_test

import (
	"testing"

	"github.com/gomaja/go-sms/encoding/tpdu"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWithDA(t *testing.T) {
	addr := tpdu.NewAddress(tpdu.FromNumber("12345"))
	s, err := tpdu.New(tpdu.WithDA(addr))
	require.Nil(t, err)
	assert.Equal(t, addr, s.DA)
}

func TestWithOA(t *testing.T) {
	addr := tpdu.NewAddress(tpdu.FromNumber("12345"))
	s, err := tpdu.New(tpdu.WithOA(addr))
	require.Nil(t, err)
	assert.Equal(t, addr, s.OA)
}

func TestWithUDH(t *testing.T) {
	udh := tpdu.UserDataHeader{
		tpdu.InformationElement{ID: 0, Data: []byte{3, 2, 1}},
	}
	s, err := tpdu.New(tpdu.WithUDH(udh))
	require.Nil(t, err)
	assert.Equal(t, udh, s.UDH)
	// TS 23.040 9.2.3.23: the TP-UDHI indicates the header.
	assert.True(t, s.UDHI())
	assert.True(t, s.PI.UDL())

	s, err = tpdu.NewSubmit(tpdu.WithUDH(udh), tpdu.Dcs8BitData)
	require.Nil(t, err)
	s.UD = []byte("hi")
	b, err := s.MarshalBinary()
	require.Nil(t, err)
	d := tpdu.TPDU{Direction: tpdu.MO}
	require.Nil(t, unmarshalTPDU(t, &d, b))
	assert.Equal(t, udh, d.UDH)
	assert.Equal(t, []byte("hi"), []byte(d.UD))
	assert.Equal(t, s.FirstOctet, d.FirstOctet)

	s, err = tpdu.New(tpdu.WithUDH(udh), tpdu.WithUDH(nil))
	require.Nil(t, err)
	assert.Nil(t, s.UDH)
	assert.False(t, s.UDHI())
}

// The UDH is copied when the option is made and when it is applied, so a
// change to the caller's UDH, or to that of a TPDU it was applied to, does
// not reach the option.
func TestWithUDHCopies(t *testing.T) {
	udh := tpdu.UserDataHeader{{ID: 0x05, Data: []byte{0x0b, 0x84, 0x00, 0xf1}}}
	want := tpdu.UserDataHeader{{ID: 0x05, Data: []byte{0x0b, 0x84, 0x00, 0xf1}}}
	o := tpdu.WithUDH(udh)
	udh[0].Data[3] = 0x42
	var a, b tpdu.TPDU
	require.NoError(t, o.ApplyTPDUOption(&a))
	assert.Equal(t, want, a.UDH)
	a.UDH[0].Data[3] = 0x43
	require.NoError(t, o.ApplyTPDUOption(&b))
	assert.Equal(t, want, b.UDH)

	// an empty UDH, which is marshalled as a TP-UDHL of 0, stays empty
	require.NoError(t, tpdu.WithUDH(tpdu.UserDataHeader{}).ApplyTPDUOption(&a))
	assert.NotNil(t, a.UDH)
	assert.Empty(t, a.UDH)
	require.NoError(t, tpdu.WithUDH(nil).ApplyTPDUOption(&a))
	assert.Nil(t, a.UDH)
}

func TestWithMTI(t *testing.T) {
	s, err := tpdu.New(tpdu.MtSubmit)
	require.Nil(t, err)
	assert.Equal(t, tpdu.MtSubmit, s.MTI())
	s, err = tpdu.New(tpdu.MtReserved)
	require.Nil(t, err)
	assert.Equal(t, tpdu.MtReserved, s.MTI())
	// TS 23.040 9.2.3.1: the TP-MTI is a 2-bit field.
	for _, mti := range []tpdu.MessageType{-1, 4, 5} {
		s, err = tpdu.New(mti)
		assert.Equal(t, tpdu.ErrInvalid, err)
		assert.Nil(t, s)
	}
}

func TestWithDirection(t *testing.T) {
	s, err := tpdu.New(tpdu.MO)
	require.Nil(t, err)
	assert.Equal(t, tpdu.MO, s.Direction)
	s, err = tpdu.New(tpdu.MT)
	require.Nil(t, err)
	assert.Equal(t, tpdu.MT, s.Direction)
	// A TPDU is carried either to or from the MS, so any other Direction is
	// rejected, as it would otherwise be ORed into the type.
	for _, d := range []tpdu.Direction{-1, 2, 3, 4} {
		s, err = tpdu.New(d)
		assert.Equal(t, tpdu.ErrInvalid, err, "%d", d)
		assert.Nil(t, s)
	}
}

func TestReportAndCommandConstructors(t *testing.T) {
	for _, tc := range []struct {
		typ     tpdu.SmsType
		newTPDU func(...tpdu.Option) (*tpdu.TPDU, error)
	}{
		{tpdu.SmsSubmitReport, tpdu.NewSubmitReport},
		{tpdu.SmsStatusReport, tpdu.NewStatusReport},
		{tpdu.SmsCommand, tpdu.NewCommand},
	} {
		t.Run(tc.typ.String(), func(t *testing.T) {
			p, err := tc.newTPDU()
			require.NoError(t, err)
			require.Equal(t, tc.typ, p.SmsType())
			require.Equal(t, tpdu.RPAck, p.RPMessage)
			bad, err := tc.newTPDU(tpdu.Direction(-1))
			require.ErrorIs(t, err, tpdu.ErrInvalid)
			require.Nil(t, bad)
		})
	}

	report, err := tpdu.NewSubmitReport(tpdu.RPError)
	require.NoError(t, err)
	require.Equal(t, tpdu.RPError, report.RPMessage)
	report.FCS = 0xd0
	wire, err := report.MarshalBinary()
	require.NoError(t, err)
	require.Equal(t, []byte{1, 0xd0, 0}, wire[:3])

	addr := tpdu.NewAddress(tpdu.FromNumber("+1234"))
	status, err := tpdu.NewStatusReport(tpdu.WithRA(addr))
	require.NoError(t, err)
	require.Equal(t, addr, status.RA)
	wire, err = status.MarshalBinary()
	require.NoError(t, err)
	require.Equal(t, []byte{2, 0, 4, 0x91, 0x21, 0x43}, wire[:6])

	cmd, err := tpdu.NewCommand()
	require.NoError(t, err)
	require.Equal(t, tpdu.Address{}, cmd.DA)
	wire, err = cmd.MarshalBinary()
	require.NoError(t, err)
	// 3GPP TS 23.040 Section 9.2.2.4 note 4. Both length and TOA are zero.
	require.Equal(t, []byte{2, 0, 0, 0, 0, 0, 0, 0}, wire)
	cmd, err = tpdu.NewCommand(tpdu.WithDA(addr))
	require.NoError(t, err)
	require.Equal(t, addr, cmd.DA)
	wire, err = cmd.MarshalBinary()
	require.NoError(t, err)
	require.Equal(t, []byte{2, 0, 0, 0, 0, 4, 0x91, 0x21, 0x43, 0}, wire)
}
