// SPDX-License-Identifier: MIT

// Package tpdu provides the TPDU type and conversions to and from its binary
// form.
package tpdu

import "slices"

// TP-PID values for download and depersonalization messages
// (3GPP TS 23.040 Section 9.2.3.9, bits 7..6 set to 01).
const (
	PIDMEDownload          byte = 0x7d
	PIDMEDePersonalization byte = 0x7e
	PIDUSIMDataDownload    byte = 0x7f
)

// TP-FCS values for MS and (U)SIM failures in an SMS-DELIVER-REPORT
// (3GPP TS 23.040 Section 9.2.3.22).
const (
	FCSUSIMSMSStorageFull           byte = 0xd0
	FCSNoSMSStorageCapabilityInUSIM byte = 0xd1
	FCSErrorInMS                    byte = 0xd2
	FCSMemoryCapacityExceeded       byte = 0xd3
	FCSUSIMToolkitBusy              byte = 0xd4
	FCSUSIMDataDownloadError        byte = 0xd5
)

// TPDU represents all SMS TPDUs.
type TPDU struct {
	// Direction indicates whether the TPDU is mobile originated (MO) or
	// terminated (MT).
	//
	// It is not carried in the TPDU, so it must be set before calling
	// UnmarshalBinary, which keeps it.
	//
	// Any other value is of no TPDU type, so SmsType returns a type that is
	// not supported, and UnmarshalBinary, MarshalBinary and Segment return an
	// ErrUnsupportedSmsType.
	Direction Direction

	// RPMessage indicates whether an SMS-DELIVER-REPORT or SMS-SUBMIT-REPORT
	// is carried by an RP-ACK or an RP-ERROR, as only the latter has a TP-FCS.
	//
	// It is not carried in the TPDU, so, like the Direction, it must be set
	// before calling UnmarshalBinary, which keeps it. It is used by
	// UnmarshalBinary, MarshalBinary and UDBlockSize.
	//
	// Only applies to SMS-DELIVER-REPORT and SMS-SUBMIT-REPORT
	RPMessage RPMessage

	// FirstOctet is the first octet of all TPDUs.
	FirstOctet FirstOctet

	// OA contains the TP-OA Originating Address field.
	//
	// Only applies to SMS-DELIVER
	OA Address

	// FCS contains the TP-FCS Failure Cause field, as received.
	//
	// A receiver takes it as FailureCause returns it, which is 0xFF,
	// "Unspecified error cause", for a report with an unused bit set in its
	// first octet.
	//
	// Only applies to an SMS-DELIVER-REPORT or SMS-SUBMIT-REPORT with an
	// RPMessage of RPError. MarshalBinary returns an error if it is set for
	// one with an RPMessage of RPAck, which has no TP-FCS.
	FCS byte

	// MR contains the TP-MR Message Reference field.
	//
	// Only applies to SMS-COMMAND, SMS-SUBMIT and SMS-STATUS-REPORT
	MR byte

	// CT contains the TP-CT Command Type field.
	//
	// Only applies to SMS-COMMAND
	CT byte

	// MN contains the TP-MN Message Number field.
	//
	// Only applies to SMS-COMMAND
	MN byte

	// DA contains the TP-DA Destination Address field.
	//
	// Only applies to SMS-COMMAND and SMS-SUBMIT
	DA Address

	// RA contains the TP-RA Recipient Address field.
	//
	// Only applies to SMS-STATUS-REPORT
	RA Address

	// PI contains the first octet of the TP-PI Parameter Indicator field.
	//
	// Its extension bit, PiExt, is set on marshal exactly when PIExt is not
	// empty. Its reserved bits are marshalled as held, although the
	// additional information they announce is not: it is discarded on
	// unmarshal, as required by 3GPP TS 23.040 Section 9.2.3.27.
	//
	// The TP-PI of an SMS-STATUS-REPORT is optional unless a field it
	// announces is present (Section 9.2.2.3), so one whose PI and PIExt
	// are empty is marshalled without a TP-PI, unless it was unmarshalled
	// with a TP-PI of 0.
	//
	// Only applies to SMS-DELIVER-REPORT, SMS-SUBMIT-REPORT and
	// SMS-STATUS-REPORT
	PI PI

	// PIExt contains the TP-PI octets that follow the first, as announced by
	// the extension bit of the octet before each.
	//
	// None of their bits is defined by 3GPP TS 23.040 Section 9.2.3.27, other
	// than the extension bit, which is set on marshal on all but the last.
	//
	// Only applies to SMS-DELIVER-REPORT, SMS-SUBMIT-REPORT and
	// SMS-STATUS-REPORT
	PIExt []byte

	// SCTS contains the TP-SCTS Service Center Time Stamp field.
	//
	// In SMS-DELIVER it is the arrival time at the SC's SM-TL entity
	// (3GPP TS 23.040 Section 3.2.2); Section 9.2.2.1 calls it "Parameter
	// identifying time when the SC received the message."
	// In SMS-SUBMIT-REPORT, Section 9.2.2.2a calls it "Parameter identifying
	// the time when the SC received the SMS-SUBMIT"; in SMS-STATUS-REPORT,
	// Section 9.2.2.3 calls it "Parameter identifying time when the SC
	// received the previously sent SMS-SUBMIT".
	//
	// It is the SC's local time, kept as received. Section 9.2.3.11 says
	// these timestamps "represent the time local to the sending entity"
	// and "Messages shall be stored as received without change to any time
	// contained therein."
	//
	// Only applies to SMS-DELIVER, SMS-SUBMIT-REPORT and SMS-STATUS-REPORT
	SCTS Timestamp

	// DT contains the TP-DT Discharge Time field.
	//
	// It gives the time of delivery, the last delivery attempt or disposal
	// by the SC, according to TP-ST (3GPP TS 23.040 Section 9.2.3.13):
	// "In the case of "transaction completed" the time shall be the time
	// of the completion of the transaction." Like SCTS it is the SC's local
	// time, kept as received (Section 9.2.3.11).
	//
	// Only applies to SMS-STATUS-REPORT
	DT Timestamp

	// ST contains the TP-ST Status field.
	//
	// Only applies to SMS-STATUS-REPORT
	ST byte

	// PID contains the TP-PID field.
	PID byte

	// DCS contains the TP-DCS Data Coding Scheme field.
	DCS DCS

	// VP contains the TP-VP Validity Period field.
	//
	//  Only applies to SMS-SUBMIT
	VP ValidityPeriod

	// UDH contains the TP-UDH User Data Header field.
	UDH UserDataHeader

	// UD contains the short message from the User Data, or the TP-CD of an
	// SMS-COMMAND.
	//
	// It does not include the User Data Header, which is provided separately
	// in the UDH.
	// The interpretation of UD depends on the Alphabet:
	// For Alpha7Bit, UD is an array of GSM7 septets, each septet stored in the
	// lower 7 bits of a byte.
	//  These have NOT been converted to the corresponding UTF8.
	//  Use the gsm7 package to convert to UTF8.
	// For AlphaUCS2, UD is an array of UCS2 characters packed into a byte
	// array in Big Endian.
	//  These have NOT been converted to the corresponding UTF8.
	//  Use the ucs2 package to convert to runes.
	// For Alpha8Bit, UD contains the raw octets.
	// For compressed data, as indicated by the DCS, UD contains the compressed
	// octets, as defined in 3GPP TS 23.042, whatever the Alphabet.
	UD UserData

	// ignoredUDH holds the octets of a UDH, including its UDHL, that was
	// ignored when unmarshalling, leaving UDH empty. "Irrespective of whether
	// any part of the User Data Header is ignored or discarded, the MS shall
	// always store the entire TPDU exactly as received" (3GPP TS 23.040
	// Section 9.2.3.24), so these octets are marshalled while UDH is left
	// empty, and dropped by SetUDH.
	ignoredUDH []byte

	// receivedReport is kept only for reports with unused first-octet bits
	// (3GPP TS 23.040 Sections 9.2.2.1a and 9.2.2.2a). For RP-ERROR it is
	// the entire opaque report, including TP-FCS. For RP-ACK it is the
	// encoding of the decoded fields, used to detect edits.
	receivedReport []byte
	opaqueReport   bool

	// zeroPI is set for an SMS-STATUS-REPORT that was unmarshalled with a
	// TP-PI of 0, which is then marshalled although it is optional, so the
	// TPDU marshals back to the octets it came from.
	zeroPI bool
}

// New creates a new TPDU
func New(options ...Option) (*TPDU, error) {
	t := TPDU{OA: NewAddress(), DA: NewAddress(), RA: NewAddress()}
	for _, option := range options {
		err := option.ApplyTPDUOption(&t)
		if err != nil {
			return nil, err
		}
	}
	return &t, nil
}

// NewDeliver creates a new TPDU of type SmsDeliver.
func NewDeliver(options ...Option) (*TPDU, error) {
	options = append([]Option{SmsDeliver}, options...)
	return New(options...)
}

// NewDeliverReport creates an SMS-DELIVER-REPORT for RP-ACK. Pass RPError
// and set FCS for a negative acknowledgement (3GPP TS 23.040 Section 9.2.2.1a).
func NewDeliverReport(options ...Option) (*TPDU, error) {
	options = append([]Option{SmsDeliverReport}, options...)
	return New(options...)
}

// NewSubmit creates a new TPDU of type SmsSubmit.
func NewSubmit(options ...Option) (*TPDU, error) {
	options = append([]Option{SmsSubmit}, options...)
	return New(options...)
}

// NewSubmitReport creates an SMS-SUBMIT-REPORT for RP-ACK. Pass RPError
// and set FCS for a negative acknowledgement (3GPP TS 23.040 Section 9.2.2.2a).
func NewSubmitReport(options ...Option) (*TPDU, error) {
	return New(append([]Option{SmsSubmitReport}, options...)...)
}

// NewStatusReport creates an SMS-STATUS-REPORT. WithRA sets its recipient.
func NewStatusReport(options ...Option) (*TPDU, error) {
	return New(append([]Option{SmsStatusReport}, options...)...)
}

// NewCommand creates an SMS-COMMAND. Its TP-DA defaults to two zero octets
// for commands that do not refer to a specific message (3GPP TS 23.040
// Section 9.2.2.4 note 4). Use WithDA for a specific destination.
func NewCommand(options ...Option) (*TPDU, error) {
	return New(append([]Option{SmsCommand, WithDA(Address{})}, options...)...)
}

// Clone returns an independent copy of t, preserving the distinction between
// absent and empty fields and any wire data retained by UnmarshalBinary.
func (t TPDU) Clone() TPDU {
	t.PIExt = slices.Clone(t.PIExt)
	t.UD = slices.Clone(t.UD)
	t.UDH = t.UDH.Clone()
	t.ignoredUDH = slices.Clone(t.ignoredUDH)
	t.receivedReport = slices.Clone(t.receivedReport)
	return t
}

// Alphabet returns the alphabet of the UD, as given by the DCS of the SMS
// TPDU.
//
// An SMS-COMMAND has no TP-DCS, and its TP-CD is octets, as 3GPP TS 23.040
// Section 9.2.3.20 says: "The TP-Command-Data-Length field is used to
// indicate the number of octets contained within the TP-Command-Data field".
// So for an SMS-COMMAND Alphabet returns Alpha8Bit, whatever the DCS.
func (t *TPDU) Alphabet() Alphabet {
	if t.SmsType() == SmsCommand {
		return Alpha8Bit
	}
	return t.DCS.Alphabet()
}

// udCoding returns the coding of the TP-UD, or the TP-CD of an SMS-COMMAND,
// which determines how its length is counted and whether it is packed:
// Alpha7Bit for septets, and Alpha8Bit or AlphaUCS2 for octets.
//
// Compressed data is octets, whatever the alphabet: 3GPP TS 23.040 Section
// 9.2.3.16 says "If the TP-User-Data is coded using compressed GSM 7 bit
// default alphabet or compressed 8 bit data or compressed UCS2 [24] data, the
// TP-User-Data-Length field gives an integer representation of the number of
// octets after compression within the TP-User-Data field to follow."
func (t *TPDU) udCoding() Alphabet {
	if t.DCS.Compressed() {
		return Alpha8Bit
	}
	return t.Alphabet()
}

// ConcatInfo extracts the segmentation info contained in the provided User
// Data Header.
func (t *TPDU) ConcatInfo() (ConcatInfo, bool) {
	return t.UDH.ConcatInfo()
}

// IsSingleSegment returns true unless the TPDU is part of a multi-part
// message.
//
// A TPDU without a valid concatenation IE, or with one whose total is 1, is
// the only segment of its message.
func (t *TPDU) IsSingleSegment() bool {
	ci, ok := t.ConcatInfo()
	return !ok || ci.Total == 1
}

// MTI returns the MessageType from the first octet of the SMS TPDU.
func (t *TPDU) MTI() MessageType {
	return t.FirstOctet.MTI()
}

// SetDCS sets the dcs field and the corresponding bit of the PI.
func (t *TPDU) SetDCS(dcs byte) {
	t.PI |= PiDCS
	t.DCS = DCS(dcs)
}

// SetPID sets the TPDU pid field and the corresponding bit of the PI.
func (t *TPDU) SetPID(pid byte) {
	t.PI |= PiPID
	t.PID = pid
}

// SetVP sets the validity period and the corresponding VPF bits
// in the firstOctet.
func (t *TPDU) SetVP(vp ValidityPeriod) {
	t.FirstOctet &^= FoVPFMask
	t.FirstOctet |= (FirstOctet(vp.Format<<FoVPFShift) & FoVPFMask)
	t.VP = vp
}

// SetUD copies the user data and sets the corresponding PI bit.
func (t *TPDU) SetUD(ud UserData) {
	t.UD = slices.Clone(ud)
	if ud == nil {
		t.PI &^= PiUDL
	} else {
		t.PI |= PiUDL
	}
}

// SetUDH copies the User Data Header and sets the TP-UDHI flag.
//
// It replaces any UDH that was ignored when unmarshalling.
func (t *TPDU) SetUDH(udh UserDataHeader) {
	t.setOwnedUDH(udh.Clone())
}

func (t *TPDU) setOwnedUDH(udh UserDataHeader) {
	t.UDH = udh
	t.ignoredUDH = nil
	if udh == nil {
		t.FirstOctet &^= FoUDHI
	} else {
		t.PI |= PiUDL
		t.FirstOctet |= FoUDHI
	}
}

// SmsType returns the type of SMS-TPDU this TPDU represents.
func (t *TPDU) SmsType() SmsType {
	return smsType(t.FirstOctet.MTI(), t.Direction)
}

// SetSmsType sets the type of SMS-TPDU this TPDU represents, which is its
// Direction and TP-MTI.
func (t *TPDU) SetSmsType(st SmsType) error {
	if st < 0 || st > SmsCommand {
		return ErrInvalid
	}
	t.Direction = st.Direction()
	t.FirstOctet = t.FirstOctet.WithMTI(st.MTI())
	return nil
}

// UDBlockSize returns the maximum size of a block of UserData that can fit in
// this TPDU, given its UDH, which is the most UD that MarshalBinary accepts.
//
// The interpretation of the size depends on the encoding - for 7bit encoding
// it is the number of septets. For all other encodings, including compressed
// data and the TP-CD of an SMS-COMMAND, it is the number of octets, and for
// UCS2 it is even.
//
// The size is negative if the TPDU cannot be marshalled even without UD, as
// when the UDH does not fit, or the other fields of a report take more than
// the TPDU can hold. It is 0 for a report they fill exactly.
func (t *TPDU) UDBlockSize() int {
	if t.keepsIgnoredUDH() {
		return t.blockSize(len(t.ignoredUDH))
	}
	return t.blockSize(udhOctets(t.UDH))
}

// UserDataCapacity returns how much user data fits in the TP-UD of an
// SMS-SUBMIT or SMS-DELIVER, of MaxUDL octets (3GPP TS 23.040 Section 3.1),
// beside a user data header that takes headerOctets octets, including its
// UDHL, or none if headerOctets is 0. UDBlockSize returns the same for such a
// TPDU.
//
// The capacity is in septets for Alpha7Bit, after the septets the header
// takes with its fill bits (Sections 9.2.3.16 and 9.2.3.24), and in octets
// for Alpha8Bit and AlphaUCS2, rounded down to whole 16-bit units for
// AlphaUCS2 (Section 9.2.3.24.1). Compressed data is counted in octets
// (Section 9.2.3.16), so its capacity is that of Alpha8Bit.
//
// An alphabet other than Alpha7Bit, Alpha8Bit and AlphaUCS2 returns
// ErrInvalid. A negative headerOctets returns an EncodeError for the udh
// wrapping ErrInvalid, and one above MaxUDL an EncodeError wrapping
// ErrOverlength, with a capacity of 0. A header of MaxUDL octets fits, and
// leaves a capacity of 0.
func UserDataCapacity(alpha Alphabet, headerOctets int) (int, error) {
	if alpha < Alpha7Bit || alpha >= AlphaReserved {
		return 0, ErrInvalid
	}
	if headerOctets < 0 {
		return 0, NewEncodeError("udh", ErrInvalid)
	}
	if headerOctets > MaxUDL {
		return 0, NewEncodeError("udh", ErrOverlength)
	}
	return userDataCapacity(alpha, MaxUDL, headerOctets), nil
}

// keepsIgnoredUDH reports whether the TPDU marshals the octets of a UDH that
// was ignored when unmarshalling, which it does while UDH is left empty.
func (t *TPDU) keepsIgnoredUDH() bool {
	return t.ignoredUDH != nil && t.UDH != nil && len(t.UDH) == 0
}

// udhOctets returns the number of octets taken in the TP-UD by the UDH,
// including its UDHL, which is none for a nil UDH.
func udhOctets(udh UserDataHeader) int {
	if udh == nil {
		return 0
	}
	return udh.UDHL() + 1
}

// blockSize returns the room left for the short message in the TP-UD, in
// septets for 7bit encoding and in octets otherwise, by a header that takes
// udho octets.
func (t *TPDU) blockSize(udho int) int {
	room := t.maxUDOctets()
	// With no header or short message, a report can omit its TP-UDL:
	// 3GPP TS 23.040 Section 9.2.3.27: "If the TP-UDL bit is set to zero
	// then by definition neither the TP-UDL field or the TP-UD field can be
	// present." Empty UD still fits when only that octet would exceed
	// the defined-field budget.
	if room == -1 && udho == 0 && !t.PI.UDL() {
		return 0
	}
	return userDataCapacity(t.udCoding(), room, udho)
}

// userDataCapacity returns the capacity left by udho header octets in room
// octets, in septets for Alpha7Bit and in octets otherwise.
func userDataCapacity(alpha Alphabet, room, udho int) int {
	switch alpha {
	case Alpha7Bit:
		// 3GPP TS 23.040 Section 9.2.3.16: the TP-UDL counts the septets
		// of the header, including its fill bits, and the short message,
		// and the octets they take must fit the room.
		return room*8/7 - (udho*8+6)/7
	case AlphaUCS2:
		// 3GPP TS 23.040 Section 9.2.3.24.1: "A UCS2 character shall not
		// be split in the middle".
		return (room - udho) &^ 0x1
	default:
		return room - udho
	}
}

// maxUDOctets returns the most octets the TP-UD, or the TP-CD of an
// SMS-COMMAND, including any header, can take in the TPDU.
//
// For SMS-SUBMIT and SMS-DELIVER, 3GPP TS 23.040 Section 3.1 says "The text
// messages to be transferred by means of the SM MT or SM MO contain up to 140
// octets", as does 3GPP TS 23.038 Section 4.
//
// For reports it is the lesser of the layout's TP-UD maximum and the room
// left in maxDefinedTPDULen by the fields present, including the TP-UDL.
// 3GPP TS 23.040 Section 9.2.2.1a gives "0 to 159" for an SMS-DELIVER-REPORT
// for RP-ACK and "0 to 158" for RP-ERROR; Section 9.2.2.2a gives "0 to 152"
// and "0 to 151" for an SMS-SUBMIT-REPORT. A TP-PI extension uses room left
// by an absent TP-PID or TP-DCS before reducing the TP-UD maximum.
//
// For an SMS-STATUS-REPORT, Section 9.2.2.3 gives "0 to 143" and says "In
// order to achieve the maximum stated above (143 octets), the TP-RA field
// must have a length of 2 octets and TP-PID and TP-DCS must not be present".
// For an SMS-COMMAND, Section 9.2.2.4 gives "0 to 156" and says "In order to
// achieve the maximum stated above (156 octets), the TP-DA field must have a
// length of 2 octets". Section 9.2.3.21 gives a TP-CD maximum of 157 octets,
// which no TP-DA, of at least 2 octets, leaves room for.
//
// A negative result means the fields before the TP-UD exceed the budget.
// A report without a TP-UDL needs one fewer octet, so it still fits at -1.
func (t *TPDU) maxUDOctets() int {
	var n int
	switch t.SmsType() {
	case SmsStatusReport:
		n = addressOctets(&t.RA)
	case SmsCommand:
		n = addressOctets(&t.DA)
	}
	return t.maxUDOctetsForAddress(n)
}

// MarshalBinary already has the encoded TP-RA or TP-DA, including its length
// and type octets. Other message types have a fixed TP-UD budget for addresses.
func (t *TPDU) maxUDOctetsForAddress(n int) int {
	var limit, prefix int
	switch t.SmsType() {
	case SmsSubmit, SmsDeliver:
		return MaxUDL
	case SmsDeliverReport, SmsSubmitReport:
		limit = maxDeliverReportUD
		prefix = 3 + len(t.PIExt) // first octet, TP-PI and TP-UDL
		if t.SmsType() == SmsSubmitReport {
			limit = 152
			prefix += 7 // TP-SCTS
		}
		if t.RPMessage == RPError {
			limit--
			prefix++ // TP-FCS
		}
	case SmsStatusReport:
		limit = 143
		// First octet, TP-MR, TP-RA, TP-SCTS, TP-DT, TP-ST, TP-PI, TP-UDL.
		prefix = 19 + n + len(t.PIExt)
	case SmsCommand:
		return maxDefinedTPDULen - 6 - n
	default:
		return 0
	}
	if t.PI.PID() || t.PID != 0 {
		prefix++
	}
	if t.PI.DCS() || t.DCS != 0 {
		prefix++
	}
	return min(limit, maxDefinedTPDULen-prefix)
}

// addressOctets returns the number of octets the address takes in a TPDU,
// which is the maximum of 12 if it cannot be marshalled.
func addressOctets(a *Address) int {
	b, err := a.MarshalBinary()
	if err != nil {
		return 12
	}
	return len(b)
}

// FailureCause returns the TP-FCS of an SMS-DELIVER-REPORT or
// SMS-SUBMIT-REPORT as a receiver is to take it.
//
// For a report for RP-ERROR whose first octet has any of bits 7 and 5 to 2
// set, it is 0xFF, "Unspecified error cause" (3GPP TS 23.040 Section
// 9.2.3.22), whatever the FCS holds, as Sections 9.2.2.1a and 9.2.2.2a say:
// "Bits 7 and 5 - 2 in octet 1 are presently unused and the sender shall set
// them to zero. If any of these bits is non-zero, the receiver shall not
// examine the other field and shall treat the TP-Failure-Cause as
// "Unspecified error cause"". Otherwise it is the FCS, reserved values
// included.
func (t *TPDU) FailureCause() byte {
	if t.unusedReportBits() {
		return 0xff
	}
	return t.FCS
}

// foReportUnused masks the unused bits, 7 and 5 to 2, of the first octet of
// an SMS-DELIVER-REPORT or SMS-SUBMIT-REPORT (3GPP TS 23.040 Sections
// 9.2.2.1a and 9.2.2.2a).
const foReportUnused FirstOctet = 0xbc

// unusedReportBits reports whether the TPDU is an SMS-DELIVER-REPORT or
// SMS-SUBMIT-REPORT for RP-ERROR with an unused bit of its first octet set,
// whose fields other than the TP-FCS a receiver does not examine. In a report
// for RP-ACK the receiver ignores those bits instead.
func (t *TPDU) unusedReportBits() bool {
	switch t.SmsType() {
	case SmsDeliverReport, SmsSubmitReport:
		return t.RPMessage == RPError && t.FirstOctet&foReportUnused != 0
	default:
		return false
	}
}

// UDHI returns the User Data Header Indicator bit from the SMS TPDU first
// octet, as held.
//
// After SetUDH it is set exactly when the UDH is not nil. After
// UnmarshalBinary it is the bit as received, which, for a TPDU that has a
// TP-UD, is set exactly when the UDH is not nil. A TPDU that has no TP-UD,
// such as one with a TP-UDL of 0, a report whose TP-PI announces no TP-UDL,
// or one whose fields are not examined, as described for UnmarshalBinary,
// has no header to decode, so its UDH is nil whatever the bit. To
// find whether a TPDU has a header, test the UDH rather than this bit.
//
// MarshalBinary derives the bit from the UDH and UD where they are written,
// and otherwise marshals it as held.
func (t *TPDU) UDHI() bool {
	return t.FirstOctet.UDHI()
}

// UDHL returns the encoded length of the UDH, not including the UDHL itself.
//
// For a UDH that was ignored when unmarshalling it is the UDHL as received.
func (t *TPDU) UDHL() int {
	if t.keepsIgnoredUDH() {
		return len(t.ignoredUDH) - 1
	}
	return t.UDH.UDHL()
}

// maxDefinedTPDULen is the budget for the fields defined by the layouts in
// 3GPP TS 23.040 Section 9.2.2: SMS-SUBMIT takes 1+1+12+1+1+7+1+140 octets;
// the reports take 5+159, 6+158, 12+152 or 13+151. Section 9.2.2.3 says
// "The maximum guaranteed length of TP-UD is 131 octets" (33+131), and
// Section 9.2.2.4 says "The maximum guaranteed length of TP-CD is 146
// octets" (18+146). Each totals 164 octets.
const maxDefinedTPDULen = 164

// maxRPTPDULen is the RP transport bound, including unexamined or discarded
// octets: 3GPP TS 24.011 Section 8.2.5.3, Figure 8.7, "TPDU Maximum length
// 232 octets".
const maxRPTPDULen = 232

// MaxUDL is the maximum number of octets of the TP-UD of an SMS-SUBMIT or
// SMS-DELIVER, including any header, as defined in 3GPP TS 23.040 Section 3.1.
// Note that for 7bit encoding this can result in up to 160 septets.
const MaxUDL = 140

// An SMS-DELIVER-REPORT for RP-ACK has the largest TP-UD of any TPDU
// (3GPP TS 23.040 Section 9.2.2.1a).
const maxDeliverReportUD = 159

// MessageType identifies the type of TPDU encoded in a binary stream, as
// defined in 3GPP TS 23.040 Section 9.2.3.1.
// Note that the direction of the TPDU must also be known to determine how to
// interpret the TPDU.
type MessageType int

const (
	// MtDeliver identifies the message as a SMS-Deliver or SMS-Deliver-Report
	// TPDU.
	MtDeliver MessageType = iota

	// MtSubmit identifies the message as a SMS-Submit or SMS-Submit-Report
	// TPDU.
	MtSubmit

	// MtCommand identifies the message as a SMS-Command or SMS-Status-Report
	// TPDU.
	MtCommand

	// MtReserved identifies the message as an unknown type of SMS TPDU.
	MtReserved
)

// ApplyTPDUOption sets the TPDU MTI.
//
// An error is returned if the MessageType does not fit the 2 bit TP-MTI.
func (mti MessageType) ApplyTPDUOption(t *TPDU) error {
	if mti < MtDeliver || mti > MtReserved {
		return ErrInvalid
	}
	t.FirstOctet = t.FirstOctet.WithMTI(mti)
	return nil
}

func (mti MessageType) String() string {
	switch mti {
	case MtDeliver:
		return "Deliver"
	case MtSubmit:
		return "Submit"
	case MtCommand:
		return "Command"
	default:
		return "Unknown"
	}
}

// Direction indicates the direction that the SMS TPDU is carried.
type Direction int

const (
	// MT indicates that the SMS TPDU is intended to be received by the MS.
	MT Direction = iota

	// MO indicates that the SMS TPDU is intended to be sent by the MS.
	MO
)

// ApplyTPDUOption sets the direction of the TPDU.
//
// An error is returned if the Direction is neither MT nor MO.
func (d Direction) ApplyTPDUOption(t *TPDU) error {
	if d != MT && d != MO {
		return ErrInvalid
	}
	t.Direction = d
	return nil
}

// RPMessage identifies the RP message that carries an SMS-DELIVER-REPORT or
// an SMS-SUBMIT-REPORT.
//
// 3GPP TS 23.040 Sections 9.2.2.1a and 9.2.2.2a define a report for RP-ERROR,
// the negative acknowledgement, which has a TP-FCS, and a report for RP-ACK,
// the positive acknowledgement, which does not. Nothing in the TPDU says which
// it is: the RP layer knows.
type RPMessage int

const (
	// RPAck indicates the report is carried by an RP-ACK, so has no TP-FCS.
	RPAck RPMessage = iota

	// RPError indicates the report is carried by an RP-ERROR, so has a
	// TP-FCS.
	RPError
)

// ApplyTPDUOption sets the RPMessage of the TPDU.
func (m RPMessage) ApplyTPDUOption(t *TPDU) error {
	if m != RPAck && m != RPError {
		return ErrInvalid
	}
	t.RPMessage = m
	return nil
}

func (m RPMessage) String() string {
	switch m {
	case RPAck:
		return "RP-ACK"
	case RPError:
		return "RP-ERROR"
	default:
		return "Unknown"
	}
}

// SmsType indicates the type of SMS TPDU type represented by the TPDU.
type SmsType int

const (
	// SmsDeliver indiates the TPDU represents a SMS-DELIVER
	SmsDeliver SmsType = iota

	// SmsDeliverReport indiates the TPDU represents a SMS-DELIVER-REPORT
	SmsDeliverReport

	// SmsSubmitReport indiates the TPDU represents a SMS-SUBMIT-REPORT
	SmsSubmitReport

	// SmsSubmit indiates the TPDU represents a SMS-SUBMIT
	SmsSubmit

	// SmsStatusReport indiates the TPDU represents a SMS-STATUS-REPORT
	SmsStatusReport

	// SmsCommand indiates the TPDU represents a SMS-COMMAND
	SmsCommand
)

// MTI returns the MessageType corresponding to the SmsType.
func (st SmsType) MTI() MessageType {
	return MessageType(st >> 1)
}

// Direction returns the direction corresponding to the SmsType.
func (st SmsType) Direction() Direction {
	return Direction(st & 0x01)
}

func (st SmsType) String() string {
	switch st {
	case SmsDeliver:
		return "SmsDeliver"
	case SmsDeliverReport:
		return "SmsDeliverReport"
	case SmsSubmitReport:
		return "SmsSubmitReport"
	case SmsSubmit:
		return "SmsSubmit"
	case SmsStatusReport:
		return "SmsStatusReport"
	case SmsCommand:
		return "SmsCommand"
	default:
		return "Unknown"
	}
}

// ApplyTPDUOption sets the TPDU direction and MTI to match the SmsType.
func (st SmsType) ApplyTPDUOption(t *TPDU) error {
	return t.SetSmsType(st)
}

// smsType returns the type of TPDU identified by the TP-MTI in the direction.
//
// 3GPP TS 23.040 Section 9.2.3.1: "If an MS receives a TPDU with a "Reserved"
// value in the TP-MTI it shall process the message as if it were an
// "SMS-DELIVER" but store the message exactly as received." So the Reserved
// value in the MT direction is an SMS-DELIVER, while the first octet keeps
// the received TP-MTI, and is marshalled as received.
//
// A direction other than MT and MO is of no type, rather than being combined
// with the TP-MTI, which would make it that of another type.
func smsType(mt MessageType, dir Direction) SmsType {
	switch dir {
	case MT:
		if mt == MtReserved {
			return SmsDeliver
		}
	case MO:
	default:
		return noSmsType
	}
	return SmsType(byte(mt<<1) | byte(dir))
}

// noSmsType is the SmsType of a TPDU that has a Direction of neither MT nor
// MO, which is of no type.
const noSmsType SmsType = -1
