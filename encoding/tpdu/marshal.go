// SPDX-License-Identifier: MIT

package tpdu

import "github.com/gomaja/go-sms/encoding/gsm7"

// MarshalBinary marshals a SMS TPDU into the corresponding byte array.
//
// The type of TPDU is determined by the TP-MTI of the FirstOctet and the
// Direction, and, for the reports, the RPMessage.
//
// The fields are authoritative, so the flag bits that say whether a field is
// present, or how it is coded, are derived from the field rather than taken
// from the FirstOctet or PI, and the TPDU marshalled is always consistent:
//
//   - TP-UDHI is set if the UDH is not nil, as the UDH is then written, and
//     cleared if the UDH is nil and the UD is not empty, as the UD is then
//     written without a header. An empty, but not nil, UDH is written as a
//     TP-UDHL of 0.
//   - TP-VPF of an SMS-SUBMIT is the Format of the VP.
//   - In the TP-PI of a report, PiPID is set if the PID is not 0, PiDCS if
//     the DCS is not 0, so the UD is never encoded with a DCS the receiver
//     would not see, and PiUDL if there is a UDH or UD. The extension bits
//     are set from the PIExt.
//
// A bit that describes a field that is not written, as TP-UDHI does when
// there is no UD, or a PI bit whose field holds 0, is marshalled as held, as
// are the bits that describe no field, such as the reserved PI bits.
//
// So a TPDU that was unmarshalled, and not changed since, marshals back to
// the octets it came from, other than these, which are marshalled in the
// form 3GPP TS 23.040 has a sender use:
//
//   - The octets that follow the TP-UD of a report with a reserved TP-PI
//     bit set, which were discarded (Section 9.2.3.27).
//   - The fill bits that follow a UDH in GSM 7 bit user data, and the unused
//     bits that follow its last septet, which a receiver ignores, and are
//     marshalled as zero (Sections 9.2.2.1 and 9.2.3.24).
//   - The TP-UDL of GSM 7 bit user data that holds only a UDH, if it counts
//     fewer septets than the UDH and its fill bits, which is marshalled as
//     the count Section 9.2.3.16 gives. UnmarshalBinary refuses such data
//     if the header and its fill bits would exceed the TP-UD room.
//   - An address in another form than the one it marshals to: one with a
//     fill semi-octet, 1111, before its last, or with a last fill semi-octet
//     other than 1111 (Section 9.1.2.3), or an alphanumeric one whose
//     Address-Length counts more semi-octets than its septets use, whose
//     unused bits are not zero (Section 9.1.2.5), or that has an escape with
//     no character, which is decoded as a substitute (3GPP TS 23.038
//     Sections 6.2.1 and 6.2.1.1), as Address.UnmarshalBinary describes.
//   - The numbering plan of an alphanumeric address, which is marshalled as
//     0000 (Section 9.1.2.5: "bits 3,2,1,0 are reserved and shall be
//     transmitted as 0000"), as Address.MarshalBinary describes.
//
// MarshalBinary does not change the TPDU.
func (t *TPDU) MarshalBinary() (dst []byte, err error) {
	st := smsType(t.FirstOctet.MTI(), t.Direction)
	w := t.withDerivedFlags(st)
	switch st {
	case SmsDeliver:
		dst, err = w.marshalDeliver()
	case SmsDeliverReport:
		dst, err = w.marshalDeliverReport()
	case SmsSubmitReport:
		dst, err = w.marshalSubmitReport()
	case SmsSubmit:
		dst, err = w.marshalSubmit()
	case SmsStatusReport:
		dst, err = w.marshalStatusReport()
	case SmsCommand:
		dst, err = w.marshalCommand()
	default:
		return nil, ErrUnsupportedSmsType(st)
	}
	if err != nil {
		err = NewEncodeError(st.String(), err)
	}
	return
}

// withDerivedFlags returns a copy of the TPDU with the TP-UDHI and TP-PI bits
// derived from the fields they describe, as described for MarshalBinary.
//
// The TP-VPF is derived by marshalSubmit, once the VP has been validated.
func (t *TPDU) withDerivedFlags(st SmsType) *TPDU {
	w := *t
	// 3GPP TS 23.040 Section 9.2.3.23: TP-UDHI "1 The beginning of the TP-UD
	// field contains a Header in addition to the short message."
	switch {
	case w.UDH != nil:
		w.FirstOctet |= FoUDHI
	case len(w.UD) > 0:
		w.FirstOctet &^= FoUDHI
	}
	switch st {
	case SmsDeliverReport, SmsSubmitReport, SmsStatusReport:
		// 3GPP TS 23.040 Section 9.2.3.27: "If the TP-UDL bit is set to "1"
		// but the TP-DCS bit is set to "0" then the receiving entity shall
		// for TP-DCS assume a value of 0x00".
		if w.PID != 0 {
			w.PI |= PiPID
		}
		if w.DCS != 0 {
			w.PI |= PiDCS
		}
		if w.UDH != nil || len(w.UD) > 0 {
			w.PI |= PiUDL
		}
	}
	return &w
}

func (t *TPDU) marshalCommand() ([]byte, error) {
	da, err := t.DA.MarshalBinary()
	if err != nil {
		return nil, NewEncodeError("da", err)
	}
	// The TP-CDL and TP-CD are coded as a TP-UDL and TP-UD of 8 bit data, so
	// the TP-CD may start with a header, as 3GPP TS 23.040 Section 9.2.2.4
	// says of the TP-UDHI: "Parameter indicating that the TP-CD field
	// contains a Header".
	cd, err := t.encodeUserData()
	if err != nil {
		return nil, NewEncodeError("ud", err)
	}
	b := make([]byte, 0, 5+len(da)+len(cd))
	b = append(b, byte(t.FirstOctet), t.MR, t.PID, t.CT, t.MN)
	b = append(b, da...)
	b = append(b, cd...)
	return b, nil
}

func (t *TPDU) marshalDeliver() ([]byte, error) {
	oa, err := t.OA.MarshalBinary()
	if err != nil {
		return nil, NewEncodeError("oa", err)
	}
	scts, err := t.SCTS.MarshalBinary()
	if err != nil {
		return nil, NewEncodeError("scts", err)
	}
	ud, err := t.encodeUserData()
	if err != nil {
		return nil, NewEncodeError("ud", err)
	}
	l := 3 + len(oa) + len(scts) + len(ud)
	b := make([]byte, 0, l)
	b = append(b, byte(t.FirstOctet))
	b = append(b, oa...)
	b = append(b, t.PID, byte(t.DCS))
	b = append(b, scts...)
	b = append(b, ud...)
	return b, nil
}

func (t *TPDU) marshalDeliverReport() ([]byte, error) {
	fcs, err := t.rpFCS()
	if err != nil {
		return nil, err
	}
	if t.keepsUnexamined() {
		return t.withUnexamined(fcs), nil
	}
	pi := t.piOctets()
	opt, err := t.marshalOptionals(PI(pi[0]))
	if err != nil {
		return nil, err
	}
	b := make([]byte, 0, 1+len(fcs)+len(pi)+len(opt))
	b = append(b, byte(t.FirstOctet))
	b = append(b, fcs...)
	b = append(b, pi...)
	b = append(b, opt...)
	return b, nil
}

// piOctets returns the octets of the TP-PI, which are the PI followed by the
// PIExt.
//
// 3GPP TS 23.040 Section 9.2.3.27: "The most significant bit in octet 1 and
// any other TP-PI octets which may be added later is reserved as an extension
// bit which when set to a 1 shall indicate that another TP-PI octet follows
// immediately afterwards." So the extension bit of each octet is set exactly
// when another octet follows, whatever the PI and PIExt hold.
func (t *TPDU) piOctets() []byte {
	b := make([]byte, 0, 1+len(t.PIExt))
	b = append(b, byte(t.PI))
	b = append(b, t.PIExt...)
	for i := range b {
		b[i] &^= PiExt
		if i < len(b)-1 {
			b[i] |= PiExt
		}
	}
	return b
}

// marshalOptionals returns the TP-PID, TP-DCS, TP-UDL and TP-UD fields of a
// report, those that follow the TP-PI and its TP-SCTS, that are announced by
// the pi.
func (t *TPDU) marshalOptionals(pi PI) ([]byte, error) {
	room := t.maxUDOctets()
	if !pi.UDL() {
		room++ // the TP-UDL is absent
	}
	if room < 0 {
		return nil, NewEncodeError("pi", ErrOverlength)
	}
	var b []byte
	if pi.PID() {
		b = append(b, t.PID)
	}
	if pi.DCS() {
		b = append(b, byte(t.DCS))
	}
	if pi.UDL() {
		ud, err := t.encodeUserData()
		if err != nil {
			return nil, NewEncodeError("ud", err)
		}
		b = append(b, ud...)
	}
	return b, nil
}

func (t *TPDU) marshalStatusReport() ([]byte, error) {
	ra, err := t.RA.MarshalBinary()
	if err != nil {
		return nil, NewEncodeError("ra", err)
	}
	scts, err := t.SCTS.MarshalBinary()
	if err != nil {
		return nil, NewEncodeError("scts", err)
	}
	dt, err := t.DT.MarshalBinary()
	if err != nil {
		return nil, NewEncodeError("dt", err)
	}
	pi := t.piOctets()
	opt, err := t.marshalOptionals(PI(pi[0]))
	if err != nil {
		return nil, err
	}
	b := make([]byte, 0, 3+len(ra)+len(scts)+len(dt)+len(pi)+len(opt))
	b = append(b, byte(t.FirstOctet), t.MR)
	b = append(b, ra...)
	b = append(b, scts...)
	b = append(b, dt...)
	b = append(b, t.ST)
	// 3GPP TS 23.040 Section 9.2.2.3: the TP-PI is "Mandatory if any of the
	// optional parameters following TP-PI is present, otherwise optional."
	if len(pi) == 1 && pi[0] == 0 && !t.zeroPI {
		return b, nil
	}
	b = append(b, pi...)
	b = append(b, opt...)
	return b, nil
}

func (t *TPDU) marshalSubmit() ([]byte, error) {
	da, err := t.DA.MarshalBinary()
	if err != nil {
		return nil, NewEncodeError("da", err)
	}
	ud, err := t.encodeUserData()
	if err != nil {
		return nil, NewEncodeError("ud", err)
	}
	// VP.MarshalBinary rejects any Format beyond VpfAbsolute, so the Format
	// fits the TP-VPF, which 3GPP TS 23.040 Section 9.2.3.3 defines as
	// saying whether, and in which format, the TP-VP is present.
	vp, err := t.VP.MarshalBinary()
	if err != nil {
		return nil, NewEncodeError("vp", err)
	}
	fo := t.FirstOctet.WithVPF(t.VP.Format)
	l := 4 + len(da) + len(ud) + len(vp)
	b := make([]byte, 0, l)
	b = append(b, byte(fo), t.MR)
	b = append(b, da...)
	b = append(b, t.PID, byte(t.DCS))
	b = append(b, vp...)
	b = append(b, ud...)
	return b, nil
}

func (t *TPDU) marshalSubmitReport() ([]byte, error) {
	scts, err := t.SCTS.MarshalBinary()
	if err != nil {
		return nil, NewEncodeError("scts", err)
	}
	fcs, err := t.rpFCS()
	if err != nil {
		return nil, err
	}
	if t.keepsUnexamined() {
		return t.withUnexamined(fcs), nil
	}
	pi := t.piOctets()
	opt, err := t.marshalOptionals(PI(pi[0]))
	if err != nil {
		return nil, err
	}
	b := make([]byte, 0, 1+len(fcs)+len(pi)+len(scts)+len(opt))
	b = append(b, byte(t.FirstOctet))
	b = append(b, fcs...)
	b = append(b, pi...)
	b = append(b, scts...)
	b = append(b, opt...)
	return b, nil
}

// rpFCS returns the TP-FCS of a report, which is only present in a report
// carried by an RP-ERROR, as defined in 3GPP TS 23.040 Sections 9.2.2.1a and
// 9.2.2.2a.
//
// An FCS in a report carried by an RP-ACK cannot be encoded, so is an error
// rather than being silently dropped.
func (t *TPDU) rpFCS() ([]byte, error) {
	switch t.RPMessage {
	case RPError:
		return []byte{t.FCS}, nil
	case RPAck:
		if t.FCS != 0 {
			return nil, NewEncodeError("fcs", ErrInvalid)
		}
		return nil, nil
	default:
		return nil, NewEncodeError("rp", ErrInvalid)
	}
}

// keepsUnexamined reports whether the TPDU marshals the octets that followed
// the TP-FCS of the report it was unmarshalled from, rather than its fields,
// which it does while it is still a report whose fields are not examined,
// and those fields are left empty.
//
// It is called on the TPDU with its flags derived, as described for
// MarshalBinary, whose PI is not 0 if the PID, DCS, UDH or UD is set.
func (t *TPDU) keepsUnexamined() bool {
	return t.unexamined != nil && t.unusedReportBits() &&
		t.PI == 0 && len(t.PIExt) == 0 && t.SCTS == (Timestamp{})
}

// withUnexamined returns the octets of a report whose fields are not
// examined: its first octet, its TP-FCS and the octets that followed it.
func (t *TPDU) withUnexamined(fcs []byte) []byte {
	b := make([]byte, 0, 1+len(fcs)+len(t.unexamined))
	b = append(b, byte(t.FirstOctet))
	b = append(b, fcs...)
	return append(b, t.unexamined...)
}

// marshalUDH returns the octets of the UDH, including its UDHL, which are
// those of a UDH that was ignored when unmarshalling if it is kept.
func (t *TPDU) marshalUDH() ([]byte, error) {
	if t.keepsIgnoredUDH() {
		return append([]byte(nil), t.ignoredUDH...), nil
	}
	return t.UDH.MarshalBinary()
}

// encodeUserData marshals the TP-UDL and the TP-UD, with the UDH, if not nil,
// and the UD.
//
// If the UD is coded as GSM 7 bit then it is assumed to be unpacked septets,
// which are packed after the UDH and its fill bits. Otherwise, including for
// compressed data, the UD is encoded as is.
func (t *TPDU) encodeUserData() (b []byte, err error) {
	udh, err := t.marshalUDH()
	if err != nil {
		return nil, NewEncodeError("udh", err)
	}
	ud := t.UD
	alphabet := t.udCoding()
	udl := len(t.UD) // assume octets
	switch alphabet {
	case Alpha7Bit:
		fillBits := 0
		if dangling := len(udh) % 7; dangling != 0 {
			fillBits = 7 - dangling
		}
		ud, err = gsm7.Pack7Bit(t.UD, fillBits)
		if err != nil {
			return nil, NewEncodeError("sm", err)
		}
		// 3GPP TS 23.040 Section 9.2.3.16: "If a TP-User-Data-Header field
		// is present, then the TP-User-Data-Length value is the sum of the
		// number of septets in the TP-User-Data-Header field (including any
		// padding) and the number of septets in the TP-User-Data field which
		// follows."
		udl += (len(udh)*8 + fillBits) / 7
		// With no septets to pack, the fill bits of the header still
		// occupy an octet, which Pack7Bit does not provide.
		if pad := (udl*7+7)/8 - len(udh) - len(ud); pad > 0 {
			ud = append(ud, make([]byte, pad)...)
		}
	case AlphaUCS2:
		if udl&0x01 == 0x01 {
			return nil, NewEncodeError("sm", ErrOddUCS2Length)
		}
		fallthrough
	case Alpha8Bit:
		// udl is in octets
		udl = udl + len(udh)
	}
	if len(udh)+len(ud) > t.maxUDOctets() {
		return nil, ErrOverlength
	}
	b = make([]byte, 0, 1+len(udh)+len(ud))
	b = append(b, byte(udl))
	b = append(b, udh...)
	b = append(b, ud...)
	return b, nil
}
