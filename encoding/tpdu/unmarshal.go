// SPDX-License-Identifier: MIT

package tpdu

import "github.com/gomaja/go-sms/encoding/gsm7"

// UnmarshalBinary unmarshals a SMS TPDU from the corresponding byte array.
//
// The Direction, and for the reports the RPMessage, must be set before
// calling UnmarshalBinary, as the octets alone do not identify the type of
// the TPDU, nor whether a report has a TP-FCS. Every other field is reset
// before decoding, so no field of a TPDU previously held by t survives.
//
// Of an SMS-DELIVER-REPORT or SMS-SUBMIT-REPORT for RP-ERROR with any of
// bits 7 and 5 to 2 of its first octet set, only the first octet and the
// TP-FCS are decoded, as "the receiver shall not examine the other field"
// (3GPP TS 23.040 Sections 9.2.2.1a and 9.2.2.2a), so whatever follows the
// TP-FCS is accepted, and FailureCause returns 0xFF. Those octets are kept,
// and MarshalBinary writes them back while the report is unchanged,
// including its TP-FCS. The whole report is limited to 232 octets by
// 3GPP TS 24.011 Section 8.2.5.3, Figure 8.7: "TPDU Maximum length 232
// octets". This also bounds a report with octets discarded after its TP-UD
// under TS 23.040 Section 9.2.3.27; its defined fields must still fit the
// 164-octet budget of the layouts in Section 9.2.2.
//
// Header-only GSM 7 bit user data is refused with ErrOverlength if the
// header and its fill bits, counted by 3GPP TS 23.040 Section 9.2.3.16,
// would exceed the TP-UD room when MarshalBinary writes them back.
//
// In the case of error the TPDU will be partially unmarshalled, up to the
// point that the decoding error was detected.
func (t *TPDU) UnmarshalBinary(src []byte) error {
	return t.unmarshalBinary(src, nil)
}

// Inspect decodes src into t as UnmarshalBinary does, keeping Direction and
// RPMessage and resetting all other fields. It reports departures from the
// TPDU layouts and receiver rules of 3GPP TS 23.040, not semantic validation
// of PID, DCS, ST, CT, FCS, TOA or information element contents.
//
// The error is exactly the error UnmarshalBinary returns, and is the Err of
// the first Rejected departure. Departures are in decode order, or nil when
// there are none. On success t is identical to UnmarshalBinary's result.
// On failure fields already decoded retain their values; decoding continues
// only where received lengths and fixed widths locate the following fields.
// An unsupported type, missing address length or unterminated TP-PI stops it.
// An address or enhanced TP-VP whose value cannot be read is left as
// UnmarshalBinary leaves it, and decoding goes on after its received length.
//
// Arrived user data within the declared extent is retained, including an odd
// final UCS2 octet, but only complete GSM 7 bit septets. A truncated header
// retains its complete IEs and no message. A complete malformed header is
// ignored as in UnmarshalBinary. Its departure identifies the IE by its
// zero-based index in the field path and the first missing octet's offset.
// Length octets are never repaired. A result with a Rejected departure does
// not in general marshal back to src.
//
// Non-decimal timestamp digits include the time zone with its sign bit
// excluded, as specified in 3GPP TS 23.040 Section 9.2.3.11. Each digit has a
// separate departure at its octet; an invalid date and time is reported at
// the field start. Reports for RP-ERROR with unused first-octet bits set
// still leave the other fields unexamined, as required by Sections 9.2.2.1a
// and 9.2.2.2a. Inspect takes linear time and reports one departure per
// finding, including one for each excessive run rather than each octet.
func (t *TPDU) Inspect(src []byte) ([]Departure, error) {
	var departures []Departure
	reservedPI := false
	r := &decodeRecorder{departures: &departures, reservedPI: &reservedPI}
	if err := t.unmarshalBinary(src, r); err != nil {
		r.add(err, true)
	}
	for _, d := range departures {
		if d.Rejected {
			return departures, d.Err
		}
	}
	return departures, nil
}

func (t *TPDU) unmarshalBinary(src []byte, r *decodeRecorder) (err error) {
	*t = TPDU{Direction: t.Direction, RPMessage: t.RPMessage}
	if len(src) < 1 {
		return NewDecodeError("tpdu.firstOctet", 0, ErrUnderflow)
	}
	t.FirstOctet = FirstOctet(src[0])
	st := smsType(t.FirstOctet.MTI(), t.Direction)
	if t.Direction == MT && t.FirstOctet.MTI() == 3 {
		// 3GPP TS 23.040 Section 9.2.3.1: "shall process the message as if
		// it were an 'SMS-DELIVER' but store the message exactly as received".
		r.note("tpdu.firstOctet", 0, ErrReserved)
	}
	unused := (st == SmsDeliverReport || st == SmsSubmitReport) && t.FirstOctet&foReportUnused != 0
	if unused {
		// 3GPP TS 23.040 Sections 9.2.2.1a and 9.2.2.2a: RP-ACK receivers
		// "shall ignore them"; RP-ERROR receivers "shall not examine the
		// other field".
		r.note("tpdu.firstOctet", 0, ErrNonZero)
	}
	switch st {
	case SmsDeliver:
		err = t.unmarshalDeliver(src[1:], r.child(st.String(), 1))
	case SmsDeliverReport:
		err = t.unmarshalDeliverReport(src[1:], r.child(st.String(), 1))
	case SmsSubmitReport:
		err = t.unmarshalSubmitReport(src[1:], r.child(st.String(), 1))
	case SmsSubmit:
		err = t.unmarshalSubmit(src[1:], r.child(st.String(), 1))
	case SmsStatusReport:
		err = t.unmarshalStatusReport(src[1:], r.child(st.String(), 1))
	case SmsCommand:
		err = t.unmarshalCommand(src[1:], r.child(st.String(), 1))
	default:
		return NewDecodeError("tpdu.firstOctet", 0, ErrUnsupportedSmsType(st))
	}
	if err != nil {
		return NewDecodeError(st.String(), 1, err)
	}
	if unused && t.RPMessage == RPAck {
		// Compare like encodings so discarded trailing octets and zeroed
		// septet padding do not count as edits. Inspect can retain rejected
		// fields that cannot be encoded and need no forwarding copy.
		if report, err := t.marshalReport(st); err == nil {
			t.receivedReport = report
		}
	}
	return nil
}

func (t *TPDU) unmarshalCommand(src []byte, r *decodeRecorder) error {
	ri := 0
	for _, f := range []struct {
		name string
		p    *byte
	}{{"mr", &t.MR}, {"pid", &t.PID}, {"ct", &t.CT}, {"mn", &t.MN}} {
		if len(src) <= ri {
			return NewDecodeError(f.name, ri, ErrUnderflow)
		}
		*f.p = src[ri]
		ri++
	}
	n, err := t.DA.unmarshalBinary(src[ri:], r.child("da", ri))
	if err != nil {
		return NewDecodeError("da", ri, err)
	}
	ri += n
	n, err = t.unmarshalUserData(src[ri:], r.child("ud", ri))
	if err != nil {
		return NewDecodeError("ud", ri, err)
	}
	return checkTrailing(src, ri+n, false, r)
}

func (t *TPDU) unmarshalDeliver(src []byte, r *decodeRecorder) error {
	n, err := t.OA.unmarshalBinary(src, r.child("oa", 0))
	if err != nil {
		return NewDecodeError("oa", 0, err)
	}
	ri := n
	if len(src) <= ri {
		return NewDecodeError("pid", ri, ErrUnderflow)
	}
	t.PID = src[ri]
	ri++
	if len(src) <= ri {
		return NewDecodeError("dcs", ri, ErrUnderflow)
	}
	t.DCS = DCS(src[ri])
	ri++
	if len(src) < ri+7 {
		return NewDecodeError("scts", ri, ErrUnderflow)
	}
	err = t.SCTS.unmarshalBinary(src[ri:ri+7], r.child("scts", ri))
	if err != nil {
		return NewDecodeError("scts", ri, err)
	}
	ri += 7
	n, err = t.unmarshalUserData(src[ri:], r.child("ud", ri))
	if err != nil {
		return NewDecodeError("ud", ri, err)
	}
	return checkTrailing(src, ri+n, false, r)
}

// checkTrailing returns an error if src holds octets beyond the end of the
// TPDU at ri, unless they are to be discarded. src excludes the first
// octet. Defined fields must fit maxDefinedTPDULen even when discarded
// octets follow, and the whole TPDU must fit maxRPTPDULen.
func checkTrailing(src []byte, ri int, discard bool, r *decodeRecorder) error {
	if 1+ri > maxDefinedTPDULen {
		// Received addresses may be longer than their marshalled form,
		// which the earlier user data capacity calculation uses.
		err := NewDecodeError("ud", maxDefinedTPDULen-1, ErrOverlength)
		if r.reject(err) {
			return err
		}
	}
	if 1+len(src) > maxRPTPDULen || ri < len(src) && !discard {
		err := NewDecodeError("ud", ri, ErrOverlength)
		if r.reject(err) {
			return err
		}
	}
	if discard && ri < len(src) {
		// 3GPP TS 23.040 Section 9.2.3.27: "a receiving entity shall
		// discard any octets following the TP-User-Data".
		r.note("ud", ri, ErrOverlength)
	}
	return nil
}

// unmarshalPI reads the TP-PI, including any extension octets, from src[ri:],
// and returns the index of the octet that follows it.
//
// 3GPP TS 23.040 Section 9.2.3.27: "The most significant bit in octet 1 and
// any other TP-PI octets which may be added later is reserved as an extension
// bit which when set to a 1 shall indicate that another TP-PI octet follows
// immediately afterwards."
func (t *TPDU) unmarshalPI(src []byte, ri int, r *decodeRecorder) (int, error) {
	if len(src) <= ri {
		return ri, NewDecodeError("pi", ri, ErrUnderflow)
	}
	t.PI = PI(src[ri])
	if t.PI&PiReserved != 0 {
		r.piReserved(ri)
	}
	ri++
	overBudget := false
	for ext := t.PI&PiExt != 0; ext; ri++ {
		if len(src) <= ri {
			return ri, NewDecodeError("pi", ri, ErrUnderflow)
		}
		// The TP-PI is one of the fields that must fit the budget, so a
		// chain of extension octets that runs past it is refused there.
		if 1+ri >= maxDefinedTPDULen && !overBudget {
			err := NewDecodeError("pi", ri, ErrOverlength)
			if r.reject(err) {
				return ri, err
			}
			overBudget = true
		}
		if src[ri]&^PiExt != 0 {
			if overBudget {
				// The rejection covers the entire excess run. Keep the discard
				// rule for trailing data without recording a note per octet.
				if r != nil {
					*r.reservedPI = true
				}
			} else {
				r.piReserved(ri)
			}
		}
		// Keep the extension prefix that ordinary decoding committed before
		// the budget error, even while locating the end of the received chain.
		if !overBudget {
			t.PIExt = append(t.PIExt, src[ri])
		}
		ext = src[ri]&PiExt != 0
	}
	room := t.maxUDOctets()
	if !t.PI.UDL() {
		room++ // the TP-UDL is absent
	}
	if room < 0 && !overBudget {
		err := NewDecodeError("pi", ri, ErrOverlength)
		if r.reject(err) {
			return ri, err
		}
	}
	return ri, nil
}

// piReserved reports whether any reserved bit of the TP-PI is set.
//
// Bits 3 to 6 of the first octet are reserved, and, as none of their bits are
// defined, so are all the bits of the extension octets, other than the
// extension bit itself, as defined in 3GPP TS 23.040 Section 9.2.3.27.
func (t *TPDU) piReserved() bool {
	if t.PI&PiReserved != 0 {
		return true
	}
	for _, o := range t.PIExt {
		if o&^PiExt != 0 {
			return true
		}
	}
	return false
}

// unmarshalOptionals reads the TP-PID, TP-DCS, TP-UDL and TP-UD fields of a
// report, those that follow the TP-PI and its TP-SCTS, that are announced by
// the TP-PI, starting at src[ri].
func (t *TPDU) unmarshalOptionals(src []byte, ri int, r *decodeRecorder) error {
	if t.PI.PID() {
		if len(src) <= ri {
			return NewDecodeError("pid", ri, ErrUnderflow)
		}
		t.PID = src[ri]
		ri++
	}
	// Otherwise the DCS is left 0x00, as 3GPP TS 23.040 Section 9.2.3.27
	// says: "If the TP-UDL bit is set to "1" but the TP-DCS bit is set to "0"
	// then the receiving entity shall for TP-DCS assume a value of 0x00".
	if t.PI.DCS() {
		if len(src) <= ri {
			return NewDecodeError("dcs", ri, ErrUnderflow)
		}
		t.DCS = DCS(src[ri])
		ri++
	}
	if t.PI.UDL() {
		n, err := t.unmarshalUserData(src[ri:], r.child("ud", ri))
		if err != nil {
			return NewDecodeError("ud", ri, err)
		}
		ri += n
	}
	// 3GPP TS 23.040 Section 9.2.3.27: "If a Reserved bit is set to "1" then
	// the receiving entity shall ignore the setting. The setting of this bit
	// shall mean that additional information will follow the TP-User-Data,
	// so a receiving entity shall discard any octets following the
	// TP-User-Data."
	discard := t.piReserved()
	if r != nil {
		discard = discard || *r.reservedPI
	}
	return checkTrailing(src, ri, discard, r)
}

// unmarshalFCS reads the TP-FCS of a report carried by an RP-ERROR from the
// start of src, and returns the number of octets read.
func (t *TPDU) unmarshalFCS(src []byte) (int, error) {
	switch t.RPMessage {
	case RPError:
		if len(src) < 1 {
			return 0, NewDecodeError("fcs", 0, ErrUnderflow)
		}
		t.FCS = src[0]
		return 1, nil
	case RPAck:
		return 0, nil
	default:
		return 0, NewDecodeError("rp", 0, ErrInvalid)
	}
}

// unmarshalUnexamined keeps the entire report if the fields after TP-FCS
// are not examined, and reports whether it did so.
//
// src follows the first octet, so the report, which is not examined, must
// still be no longer than a TPDU can be.
func (t *TPDU) unmarshalUnexamined(src []byte, ri int) (bool, error) {
	if !t.unusedReportBits() {
		return false, nil
	}
	if 1+len(src) > maxRPTPDULen {
		// the octets past the limit are in the fields that start with the
		// TP-PI, which are not examined.
		return true, NewDecodeError("pi", ri, ErrOverlength)
	}
	t.receivedReport = append([]byte{byte(t.FirstOctet)}, src...)
	t.opaqueReport = true
	return true, nil
}

func (t *TPDU) unmarshalDeliverReport(src []byte, r *decodeRecorder) error {
	ri, err := t.unmarshalFCS(src)
	if err != nil {
		return err
	}
	if unexamined, err := t.unmarshalUnexamined(src, ri); unexamined {
		return err
	}
	ri, err = t.unmarshalPI(src, ri, r)
	if err != nil {
		return err
	}
	return t.unmarshalOptionals(src, ri, r)
}

func (t *TPDU) unmarshalStatusReport(src []byte, r *decodeRecorder) error {
	ri := 0
	if len(src) <= ri {
		return NewDecodeError("mr", ri, ErrUnderflow)
	}
	t.MR = src[ri]
	ri++
	n, err := t.RA.unmarshalBinary(src[ri:], r.child("ra", ri))
	if err != nil {
		return NewDecodeError("ra", ri, err)
	}
	ri += n
	if len(src) < ri+7 {
		return NewDecodeError("scts", ri, ErrUnderflow)
	}
	err = t.SCTS.unmarshalBinary(src[ri:ri+7], r.child("scts", ri))
	if err != nil {
		return NewDecodeError("scts", ri, err)
	}
	ri += 7
	if len(src) < ri+7 {
		return NewDecodeError("dt", ri, ErrUnderflow)
	}
	err = t.DT.unmarshalBinary(src[ri:ri+7], r.child("dt", ri))
	if err != nil {
		return NewDecodeError("dt", ri, err)
	}
	ri += 7
	if len(src) <= ri {
		return NewDecodeError("st", ri, ErrUnderflow)
	}
	t.ST = src[ri]
	ri++
	// 3GPP TS 23.040 Section 9.2.2.3: the TP-PI is "Mandatory if any of the
	// optional parameters following TP-PI is present, otherwise optional."
	if len(src) == ri {
		return nil
	}
	ri, err = t.unmarshalPI(src, ri, r)
	if err != nil {
		return err
	}
	// A TP-PI of 0 has no extension bit, so it has no extension octets.
	t.zeroPI = t.PI == 0
	return t.unmarshalOptionals(src, ri, r)
}

func (t *TPDU) unmarshalSubmit(src []byte, r *decodeRecorder) error {
	if len(src) < 1 {
		return NewDecodeError("mr", 0, ErrUnderflow)
	}
	t.MR = src[0]
	ri := 1
	n, err := t.DA.unmarshalBinary(src[ri:], r.child("da", ri))
	if err != nil {
		return NewDecodeError("da", ri, err)
	}
	ri += n
	if len(src) <= ri {
		return NewDecodeError("pid", ri, ErrUnderflow)
	}
	t.PID = src[ri]
	ri++
	if len(src) <= ri {
		return NewDecodeError("dcs", ri, ErrUnderflow)
	}
	t.DCS = DCS(src[ri])
	ri++
	n, err = t.VP.unmarshalBinary(src[ri:], t.FirstOctet.VPF(), r.child("vp", ri))
	if err != nil {
		return NewDecodeError("vp", ri, err)
	}
	ri += n
	n, err = t.unmarshalUserData(src[ri:], r.child("ud", ri))
	if err != nil {
		return NewDecodeError("ud", ri, err)
	}
	return checkTrailing(src, ri+n, false, r)
}

func (t *TPDU) unmarshalSubmitReport(src []byte, r *decodeRecorder) error {
	ri, err := t.unmarshalFCS(src)
	if err != nil {
		return err
	}
	if unexamined, err := t.unmarshalUnexamined(src, ri); unexamined {
		return err
	}
	ri, err = t.unmarshalPI(src, ri, r)
	if err != nil {
		return err
	}
	if len(src) < ri+7 {
		return NewDecodeError("scts", ri, ErrUnderflow)
	}
	err = t.SCTS.unmarshalBinary(src[ri:ri+7], r.child("scts", ri))
	if err != nil {
		return NewDecodeError("scts", ri, err)
	}
	ri += 7
	return t.unmarshalOptionals(src, ri, r)
}

// decodeUserData decodes the TP-UDL at the start of src, and the TP-UD it
// announces, into the UDH and UD, and returns the number of octets they
// occupy. Any octets that follow are left to the caller.
func (t *TPDU) decodeUserData(src []byte) (int, error) {
	return t.unmarshalUserData(src, nil)
}

func (t *TPDU) unmarshalUserData(src []byte, r *decodeRecorder) (int, error) {
	if len(src) < 1 {
		return 0, NewDecodeError("udl", 0, ErrUnderflow)
	}
	udl := int(src[0])
	if udl == 0 {
		// 3GPP TS 23.040 Section 9.2.3.16: "If this field is zero, the
		// TP-User-Data field shall not be present."
		return 1, nil
	}
	var udh UserDataHeader
	sml7 := 0
	ri := 1
	alphabet := t.udCoding()
	if alphabet == Alpha7Bit {
		sml7 = udl
		// length is septets - convert to octets
		udl = (sml7*7 + 7) / 8
	}
	if udl > t.maxUDOctets() {
		err := NewDecodeError("udl", 0, ErrOverlength)
		if r.reject(err) {
			return 0, err
		}
	}
	short := len(src) < ri+udl
	if short {
		err := NewDecodeError("sm", ri, ErrUnderflow)
		if r.reject(err) {
			return 0, err
		}
	}
	src = src[:min(len(src), ri+udl)]
	var udhl int // Note that in this context udhl includes itself.
	udhi := t.UDHI()
	if udhi {
		udh = make(UserDataHeader, 0)
		l, err := udh.unmarshalBinary(src[ri:], r.child("udh", ri))
		if err != nil {
			if r == nil {
				return 0, NewDecodeError("udh", ri, err)
			}
			r.add(NewDecodeError("udh", ri, err), true)
			if len(src) == ri {
				udh = nil
			}
			t.UDH = udh
			return len(src), nil
		}
		if len(udh) == 0 && l > 1 {
			// the UDH was ignored, but its octets are kept
			t.ignoredUDH = append([]byte(nil), src[ri:ri+l]...)
		}
		udhl = l
		ri += udhl
	}
	if ri == len(src) {
		// 3GPP TS 23.040 Section 9.2.3.16 counts "the number of septets
		// in the TP-User-Data-Header field (including any padding)". A
		// header off the septet boundary needs another octet for its
		// fill bits when marshalled, even with no short message.
		if alphabet == Alpha7Bit && udhl > 0 {
			headerSeptets := (udhl*8 + (7-udhl%7)%7) / 7
			if sml7 < headerSeptets {
				r.note("udl", 0, ErrInvalid)
			}
			if udhl%7 != 0 && udhl+1 > t.maxUDOctets() {
				err := NewDecodeError("udhl", 1, ErrOverlength)
				if r.reject(err) {
					return 0, err
				}
			}
		}
		t.UDH = udh
		return len(src), nil
	}
	switch alphabet {
	case Alpha7Bit:
		r.fill(src, sml7, udhl)
		count := sml7
		if short {
			fill := (7 - udhl%7) % 7
			header := (udhl*8 + fill) / 7
			count = min(sml7, header+max(0, (len(src[ri:])*8-fill)/7))
		}
		sm, err := decode7Bit(count, udhl, src[ri:])
		if err != nil {
			return 0, NewDecodeError("sm", ri, err)
		}
		if len(sm) > 0 {
			t.UD = sm
		}
	case AlphaUCS2:
		if len(src[ri:])&0x01 == 0x01 {
			err := NewDecodeError("sm", ri, ErrOddUCS2Length)
			if r.reject(err) {
				return 0, err
			}
		}
		fallthrough
	case Alpha8Bit:
		t.UD = append([]byte(nil), src[ri:]...)
	}
	t.UDH = udh
	return len(src), nil
}

// decode7Bit decodes the GSM7 encoded binary src into a byte array.
//
// sml is the number of septets expected, and udhl is the number of octets in
// the UDH, including the UDHL field.
func decode7Bit(sml, udhl int, src []byte) ([]byte, error) {
	var fillBits int
	if udhl > 0 {
		if dangling := udhl % 7; dangling != 0 {
			fillBits = 7 - dangling
		}
		sml = sml - (udhl*8+fillBits)/7
	}
	if sml < 0 {
		return nil, ErrUnderflow
	}
	sm := gsm7.Unpack7Bit(src, fillBits)
	// this is a double check on the math and should never trip...
	surplus := len(sm) - sml
	if surplus < 0 {
		return nil, ErrUnderflow
	}
	if surplus > 0 {
		if surplus > 1 {
			return nil, ErrOverlength
		}
		// The last octet has 7 spare bits, which unpack as a septet. 3GPP
		// TS 23.040 Section 9.2.2.1: "Any unused bits shall be set to zero
		// by the sending entity and shall be ignored by the receiving
		// entity", so it is dropped, whatever its value.
		sm = sm[:sml]
	}
	return sm, nil
}
