// SPDX-License-Identifier: MIT

package tpdu_test

import (
	"bytes"
	"log/slog"
	"testing"

	"github.com/gomaja/go-sms/encoding/tpdu"
	"github.com/stretchr/testify/require"
)

func TestRedactedSummary(t *testing.T) {
	p := tpdu.TPDU{
		Direction: tpdu.MO, FirstOctet: 0x41, DCS: 4,
		OA: tpdu.Address{Addr: "555001111"}, DA: tpdu.Address{Addr: "555002222"}, RA: tpdu.Address{Addr: "555003333"},
		UD:  []byte("private text"),
		UDH: tpdu.UserDataHeader{{ID: 0, Data: []byte{237, 3, 2}}, {ID: 0x70}, {ID: 0x80, Data: []byte("secret")}},
	}
	s := p.Summary()
	require.Equal(t, tpdu.Summary{Type: tpdu.SmsSubmit, DCS: 4, UDLength: 12, HeaderBytes: 16, IECount: 3, Segmented: true, Sequence: 2, Total: 3}, s)
	require.Equal(t, "SmsSubmit dcs=0x04 ud_length=12 header_bytes=16 ie_count=3 segmented=true sequence=2 total=3", s.String())
	require.Equal(t, "[0x00(3) 0x70(0) 0x80(6)]", p.UDH.Summary())
	require.Equal(t, slog.KindGroup, s.LogValue().Kind())
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	logger.Info("decoded", "sms", s)
	require.Contains(t, buf.String(), `"sms":{"type":"SmsSubmit","dcs":4,"ud_length":12,"header_bytes":16,"ie_count":3,"segmented":true,"sequence":2,"total":3}`)
	for _, secret := range []string{p.OA.Addr, p.DA.Addr, p.RA.Addr, "private text", "secret", "237", "ed0302", "736563726574"} {
		require.NotContains(t, s.String()+p.UDH.Summary()+buf.String(), secret)
	}
	p.UDH = nil
	require.Equal(t, "[]", p.UDH.Summary())
	require.Equal(t, tpdu.Summary{Type: tpdu.SmsSubmit, DCS: 4, UDLength: 12}, p.Summary())
	p.SetUDH(tpdu.UserDataHeader{})
	require.Equal(t, 1, p.Summary().HeaderBytes)
	p.SetUDH(tpdu.UserDataHeader{{ID: 0, Data: []byte{1, 2, 0}}})
	require.False(t, p.Summary().Segmented)
	require.Zero(t, p.Summary().Total)
	require.NoError(t, p.UnmarshalBinary(unhex(t, "41 00 04 91 3619 00 04 06 05 04 01 03 01 02")))
	require.Equal(t, 6, p.Summary().HeaderBytes)
	require.Zero(t, p.Summary().IECount)
}

func TestDiagnosticStrings(t *testing.T) {
	ci := tpdu.ConcatInfo{Ref: 12, Seqno: 1, Total: 3}
	require.Equal(t, "ref=12 (8-bit) 1/3", ci.String())
	ci.Ref16Bit = true
	require.Equal(t, "ref=12 (16-bit) 1/3", ci.String())
	require.Equal(t, "0x41 MTI=1 UDHI=true", tpdu.FirstOctet(0x41).String())
	d := tpdu.Departure{Err: tpdu.NewDecodeError("SmsSubmit.da.addr", 4, tpdu.ErrUnderflow), Rejected: true}
	require.Equal(t, "field=SmsSubmit.da.addr offset=4 rejected=true err=underflow", d.String())
}
