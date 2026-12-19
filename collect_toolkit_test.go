// SPDX-License-Identifier: MIT

package sms_test

import (
	"testing"

	"github.com/gomaja/go-sms"
	"github.com/gomaja/go-sms/encoding/tpdu"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 3GPP TS 31.115 Sections 4.1, 4.3 and 4.5. The segment with the
// packet identifier may arrive last.
func TestCollectorToolkit(t *testing.T) {
	msg := make([]byte, 300)
	for i := range msg {
		msg[i] = byte(i)
	}
	for _, tc := range []struct {
		st tpdu.SmsType
		id byte
	}{
		{tpdu.SmsDeliver, tpdu.IEICommandPacket},
		{tpdu.SmsSubmit, tpdu.IEIResponsePacket},
	} {
		t.Run(tc.st.String(), func(t *testing.T) {
			c := sms.NewCollector()
			defer c.Close()
			addr := tpdu.NewAddress(tpdu.FromNumber("+1234"))
			p, err := tpdu.New(tc.st, tpdu.WithDA(addr), tpdu.WithOA(addr), tpdu.DcsUSIMDataDownload,
				tpdu.WithUDH(tpdu.UserDataHeader{{ID: tc.id}}))
			require.NoError(t, err)
			p.SetPID(tpdu.PIDUSIMDataDownload)
			parts, err := p.Segment(msg)
			require.NoError(t, err)
			require.Len(t, parts, 3)
			var complete []*tpdu.TPDU
			for _, i := range []int{2, 1, 0} {
				wire, err := parts[i].MarshalBinary()
				require.NoError(t, err)
				if tc.st == tpdu.SmsSubmit {
					// The UICC cannot signal TP-UDHI to the ME.
					wire[0] &^= tpdu.FoUDHI
				}
				got := tpdu.TPDU{Direction: p.Direction}
				require.NoError(t, got.UnmarshalBinary(wire))
				if tc.st == tpdu.SmsSubmit {
					require.Nil(t, got.UDH)
					h, data, err := tpdu.ParseUserDataAssumingHeader(got.UD)
					require.NoError(t, err)
					got.SetUDH(h)
					got.SetUD(data)
				}
				_, present := got.UDH.IE(tc.id)
				assert.Equal(t, i == 0, present)
				complete, err = c.Collect(&got, collectOptions(&got)...)
				require.NoError(t, err)
				if i != 0 {
					require.Nil(t, complete)
				}
			}
			require.Len(t, complete, 3)
			require.True(t, sms.IsCompleteMessage(complete))
			out, err := sms.Decode(complete)
			require.NoError(t, err)
			assert.Equal(t, msg, out)
		})
	}
}
