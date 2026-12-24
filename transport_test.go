// SPDX-License-Identifier: MIT

package sms_test

import (
	"bytes"
	"testing"

	"github.com/gomaja/go-sms"
	"github.com/gomaja/go-sms/encoding/cpdu"
	"github.com/gomaja/go-sms/encoding/rpdu"
	"github.com/gomaja/go-sms/encoding/tpdu"
)

// TS 31.111 §7.1.1.1 and TS 31.115 §§4.1–4.5 specify the SMS envelope.
// Treat ETSI TS 102 225 §5 packets and TS 102 226 §5 data as opaque octets.
func FuzzTransportDownload(f *testing.F) {
	for flags := range 8 {
		for _, n := range []int{0, 1, 131, 132, 133, 134, 140, 267} {
			f.Add(byte(flags), bytes.Repeat([]byte{0xff}, n))
		}
	}
	f.Fuzz(func(t *testing.T, flags byte, raw []byte) {
		raw = raw[:min(len(raw), 4096)]
		id := byte(0x70)
		kind := tpdu.SmsDeliver
		r := rpdu.RPDU{Type: rpdu.DataMT, Originator: []byte{0x91, 0x21, 0xf3}}
		if flags&1 != 0 {
			id, kind = 0x71, tpdu.SmsSubmit
			r = rpdu.RPDU{Type: rpdu.DataMO, Destination: r.Originator}
		}
		port := tpdu.InformationElement{ID: 4, Data: []byte{240, 241}}
		if flags&2 != 0 {
			port = tpdu.InformationElement{ID: 5, Data: []byte{0x3e, 0x80, 0x3e, 0x81}}
		}
		h := tpdu.UserDataHeader{{ID: id}, port}
		p, err := tpdu.New(kind, tpdu.DcsUSIMDataDownload, tpdu.WithUDH(h))
		if err != nil {
			t.Fatal(err)
		}
		p.SetPID(0x7f)
		var options []tpdu.SegmentationOption
		if flags&4 != 0 {
			options = append(options, tpdu.With16BitConcatRef)
		}
		input := bytes.Clone(raw)
		parts, err := p.Segment(input, options...)
		if err != nil {
			t.Fatal(err)
		}
		clear(input)
		c := sms.NewCollector(sms.WithReassemblyTimeout(0))
		defer c.Close()
		var result []*tpdu.TPDU
		for i := len(parts) - 1; i >= 0; i-- {
			r.Reference = byte(i)
			r.UserData, err = parts[i].MarshalBinary()
			if err != nil {
				t.Fatal(err)
			}
			if r.UserData[0]&0x40 == 0 {
				t.Fatal("missing UDHI")
			}
			if id == 0x71 {
				r.UserData[0] &^= 0x40
			} // UICC response, TS 31.115 §4.1
			b, err := r.MarshalBinary()
			if err != nil {
				t.Fatal(err)
			}
			cp := cpdu.CPDU{Type: cpdu.Data, TI: flags % 7, UserData: b}
			wire, err := cp.MarshalBinary()
			if err != nil {
				t.Fatal(err)
			}
			var frame cpdu.CPDU
			if err := frame.UnmarshalBinary(wire); err != nil {
				t.Fatal(err)
			}
			clear(wire)
			var relay rpdu.RPDU
			if err := relay.UnmarshalBinary(frame.UserData); err != nil {
				t.Fatal(err)
			}
			clear(frame.UserData)
			if relay.Type != r.Type || relay.Reference != byte(i) {
				t.Fatal("wrong relay header")
			}
			q := tpdu.TPDU{Direction: kind.Direction()}
			if err := q.UnmarshalBinary(relay.UserData); err != nil {
				t.Fatal(err)
			}
			clear(relay.UserData)
			if id == 0x71 {
				h, payload, err := tpdu.ParseUserDataAssumingHeader(q.UD)
				if err != nil {
					t.Fatal(err)
				}
				q.SetUDH(h)
				q.SetUD(payload)
			}
			if q.PID != 0x7f || q.DCS != 0xf6 || q.DCS.Class() != tpdu.MClass2 {
				t.Fatal("lost download routing")
			}
			if ie, ok := q.UDH.IE(id); ok != (i == 0) || len(ie.Data) != 0 {
				t.Fatal("wrong packet identifier")
			}
			if ie, ok := q.UDH.IE(port.ID); !ok || !bytes.Equal(ie.Data, port.Data) {
				t.Fatal("lost port addressing")
			}
			if ci, ok := q.ConcatInfo(); ok != (len(parts) > 1) || ok && (ci.Seqno != i+1 || ci.Total != len(parts) || ci.Ref16Bit != (flags&4 != 0)) {
				t.Fatal("wrong concatenation IE")
			}
			result, err = c.Collect(&q, sms.WithOriginator("test"))
			if err != nil {
				t.Fatal(err)
			}
			clear(q.UD)
			for _, ie := range q.UDH {
				clear(ie.Data)
			}
		}
		if !sms.IsCompleteMessage(result) {
			t.Fatal("incomplete download")
		}
		out, err := sms.Decode(result)
		if err != nil || !bytes.Equal(out, raw) {
			t.Fatalf("download changed: %v", err)
		}
	})
}

// TS 24.011 §§7.2.1, 7.3.3–4 and TS 23.040 §§9.2.2.1a, 9.2.2.2a.
// The same TP-MTI has different layouts according to the enclosing RP
// message. Exercise complete wire images, including the mandatory TP-SCTS
// of a submit report and the TP-FCS of a negative report.
func TestTransportReports(t *testing.T) {
	for _, tc := range []struct {
		wire  []byte
		relay rpdu.Type
		form  tpdu.SmsType
		fcs   byte
	}{
		{[]byte{0x99, 1, 6, 2, 42, 0x41, 2, 0, 0}, rpdu.AckMO, tpdu.SmsDeliverReport, 0},
		{[]byte{0x99, 1, 9, 4, 42, 1, 22, 0x41, 3, 0, 0xd0, 0}, rpdu.ErrorMO, tpdu.SmsDeliverReport, 0xd0},
		{[]byte{0x99, 1, 13, 3, 42, 0x41, 9, 1, 0, 0x42, 0x20, 0x92, 0, 0, 0, 0}, rpdu.AckMT, tpdu.SmsSubmitReport, 0},
		{[]byte{0x99, 1, 16, 5, 42, 1, 41, 0x41, 10, 1, 0xc0, 0, 0x42, 0x20, 0x92, 0, 0, 0, 0}, rpdu.ErrorMT, tpdu.SmsSubmitReport, 0xc0},
	} {
		var cp cpdu.CPDU
		if err := cp.UnmarshalBinary(tc.wire); err != nil || cp.Type != cpdu.Data || !cp.Reply || cp.TI != 1 {
			t.Fatalf("CP %x: %+v %v", tc.wire, cp, err)
		}
		var rp rpdu.RPDU
		if err := rp.UnmarshalBinary(cp.UserData); err != nil || rp.Type != tc.relay || rp.Reference != 42 {
			t.Fatalf("RP %x: %+v %v", cp.UserData, rp, err)
		}
		var opts []sms.UnmarshalOption
		if rp.Type == rpdu.AckMO || rp.Type == rpdu.ErrorMO {
			opts = append(opts, sms.AsMO)
		}
		if rp.Type == rpdu.ErrorMO || rp.Type == rpdu.ErrorMT {
			opts = append(opts, sms.AsRPError)
		}
		p, err := sms.Unmarshal(rp.UserData, opts...)
		if err != nil || p.SmsType() != tc.form || p.FCS != tc.fcs {
			t.Fatalf("TP %x: %+v %v", rp.UserData, p, err)
		}
		rp.UserData, err = p.MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}
		cp.UserData, err = rp.MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}
		got, err := cp.MarshalBinary()
		if err != nil || !bytes.Equal(got, tc.wire) {
			t.Fatalf("%x became %x: %v", tc.wire, got, err)
		}
	}
}
