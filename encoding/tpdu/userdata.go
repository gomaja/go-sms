// SPDX-License-Identifier: MIT

package tpdu

import (
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/gomaja/go-sms/encoding/gsm7"
	"github.com/gomaja/go-sms/encoding/gsm7/charset"
	"github.com/gomaja/go-sms/encoding/ucs2"
)

// UserData represents the User Data field as defined in 3GPP TS 23.040 Section
// 9.2.3.24.
//
// The UserData is comprised of an optional User Data Header and a short
// message field.
type UserData []byte

// UserDataHeader represents the header section of the User Data as defined in
// 3GPP TS 23.040 Section 9.2.3.24.
type UserDataHeader []InformationElement

// InformationElement represents one of the information elements contained in
// the User Data Header.
type InformationElement struct {
	ID   byte
	Data []byte
}

// UnmarshalBinary decodes one information element from the start of src: its
// IEI, its IEDL and IEDL octets of data, as laid out by 3GPP TS 23.040
// Section 9.2.3.24, in which "The "Length-of-Information-Element" fields
// shall be the integer representation of the number of octets within its
// associated "Information-Element-Data" field which follows and shall not
// include itself in its count value."
//
// It returns the number of octets decoded, 2+IEDL, and does not read the
// octets after them. The data is copied from src, and is nil if IEDL is 0.
//
// If src ends before the element does, a DecodeError for the iei, iedl or
// ied wrapping ErrUnderflow is returned with a count of 0, and the
// information element is not changed.
func (ie *InformationElement) UnmarshalBinary(src []byte) (int, error) {
	if len(src) < 1 {
		return 0, NewDecodeError("iei", 0, ErrUnderflow)
	}
	if len(src) < 2 {
		return 0, NewDecodeError("iedl", 1, ErrUnderflow)
	}
	n := 2 + int(src[1])
	if len(src) < n {
		return 0, NewDecodeError("ied", 2, ErrUnderflow)
	}
	*ie = InformationElement{ID: src[0], Data: append([]byte(nil), src[2:n]...)}
	return n, nil
}

func (ie InformationElement) marshalledLen() int {
	return 2 + len(ie.Data)
}

// Clone returns a copy of the UDH that shares no memory with it. A nil UDH,
// which is not marshalled, stays nil, and an empty one, which is marshalled
// as a TP-UDHL of 0, stays empty.
func (udh UserDataHeader) Clone() UserDataHeader {
	if udh == nil {
		return nil
	}
	return udh.appendTo(make(UserDataHeader, 0, len(udh)))
}

// appendTo appends independent copies of the information elements to dst.
func (udh UserDataHeader) appendTo(dst UserDataHeader) UserDataHeader {
	for _, ie := range udh {
		ie.Data = slices.Clone(ie.Data)
		dst = append(dst, ie)
	}
	return dst
}

// UDHL returns the encoded length of the UDH, not including the UDHL itself.
func (udh UserDataHeader) UDHL() int {
	udhl := 0
	for _, ie := range udh {
		udhl += ie.marshalledLen()
	}
	return udhl
}

// maxLengthOctet is the largest length a single length octet can encode.
const maxLengthOctet = 0xff

// MarshalBinary marshals the User Data Header, including the UDHL, into
// binary.
//
// A nil UDH indicates that no header is present and marshals to nil. An empty,
// but not nil, UDH is a header without IEs and marshals to the single UDHL
// octet 0.
//
// An error is returned if the data of an IE, or the whole header, is too long
// for its length octet, as defined in 3GPP TS 23.040 Section 9.2.3.24.
func (udh UserDataHeader) MarshalBinary() ([]byte, error) {
	if udh == nil {
		return nil, nil
	}
	n, err := udh.wireSize()
	if err != nil {
		return nil, err
	}
	return udh.appendBinary(make([]byte, 0, n), n), nil
}

// wireSize validates every length before reserving space for the header.
func (udh UserDataHeader) wireSize() (int, error) {
	if udh == nil {
		return 0, nil
	}
	size := 1
	for _, ie := range udh {
		if len(ie.Data) > maxLengthOctet {
			return 0, NewEncodeError("ied", ErrOverlength)
		}
		size += ie.marshalledLen()
	}
	if size-1 > maxLengthOctet {
		return 0, NewEncodeError("udhl", ErrOverlength)
	}
	return size, nil
}

func (udh UserDataHeader) appendBinary(b []byte, size int) []byte {
	if size == 0 {
		return b
	}
	b = append(b, byte(size-1))
	for _, ie := range udh {
		b = append(b, ie.ID, byte(len(ie.Data)))
		b = append(b, ie.Data...)
	}
	return b
}

// UnmarshalBinary reads the InformationElements from the binary User Data
// Header.
//
// The src contains the complete UDH, including the UDHL and all IEs, and may
// be followed by the short message.
// The function returns the number of bytes read from src, which is the UDHL
// plus one unless an error is returned, and any error detected while
// unmarshalling.
//
// A UDHL of 0 results in an empty, but not nil, UDH.
//
// If the IEs do not exactly fill the UDHL then the whole UDH is ignored, as
// required by 3GPP TS 23.040 Section 9.2.3.24: "If the length of the User Data
// Header is such that there are too few or too many octets in the final
// Information Element then the whole User Data Header shall be ignored."
// The UDH is then left empty, although the UDHL octets are still read, so an
// empty UDH with a returned length greater than one indicates an ignored
// header.
func (udh *UserDataHeader) UnmarshalBinary(src []byte) (int, error) {
	return udh.unmarshalBinary(src, nil)
}

// ParseUserDataAssumingHeader splits a binary TP-UD, starting at TP-UDHL,
// into its header and payload. Use it when a UICC Response Packet is
// expected even though TP-UDHI is clear (3GPP TS 31.115 Section 4.1).
// It does not identify a Response Packet or interpret its contents.
//
// The header must be complete and its IEs must exactly fill it. An empty
// header (UDHL zero) is valid. An SMS-DELIVER-REPORT can carry up to 159
// octets for RP-ACK and 158 for RP-ERROR (3GPP TS 23.040 Section 9.2.2.1a).
// Without the enclosing TPDU this function enforces only the 159-octet
// limit. The payload is copied with capacity limited to its length.
// Both results are nil on error.
func ParseUserDataAssumingHeader(ud []byte) (UserDataHeader, UserData, error) {
	if len(ud) > maxDeliverReportUD {
		return nil, nil, NewDecodeError("ud", 0, ErrOverlength)
	}
	var h UserDataHeader
	n, err := h.UnmarshalBinary(ud)
	if err != nil {
		return nil, nil, NewDecodeError("udh", 0, err)
	}
	if n > 1 && len(h) == 0 {
		// UnmarshalBinary ignored a malformed UDH (3GPP TS 23.040 Section 9.2.3.24).
		return nil, nil, NewDecodeError("udh", 0, ErrInvalid)
	}
	return h, slices.Clip(slices.Clone(ud[n:])), nil
}

func (udh *UserDataHeader) unmarshalBinary(src []byte, r *decodeRecorder) (int, error) {
	if len(src) < 1 {
		return 0, NewDecodeError("udhl", 0, ErrUnderflow)
	}
	udhl := int(src[0])
	udhl++ // so it includes itself
	ri := 1
	short := len(src) < udhl
	if short && r == nil {
		return ri, NewDecodeError("ie", ri, ErrUnderflow)
	}
	end := min(udhl, len(src))
	// Validate the lengths before allocating. A malformed final IE discards
	// the entire header (TS 23.040 §9.2.3.24). Inspect keeps a short prefix.
	count := 0
	for ri < end {
		if ri+2 > end || ri+2+int(src[ri+1]) > end {
			if short {
				break
			}
			if r != nil {
				field := "ied"
				if ri+2 > end {
					field = "iedl"
				}
				r.note(fmt.Sprintf("ie[%d].%s", count, field), end, ErrUnderflow)
			}
			*udh = UserDataHeader{}
			return udhl, nil
		}
		ri += 2 + int(src[ri+1])
		count++
	}
	ies := make(UserDataHeader, count)
	data := make([]byte, ri-1-2*count)
	ri = 1
	for i := range ies {
		ies[i].ID = src[ri]
		n := int(src[ri+1])
		ri += 2
		if n > 0 {
			copy(data[:n], src[ri:ri+n])
			ies[i].Data = data[:n:n]
			data = data[n:]
			ri += n
		}
	}
	*udh = ies
	if short {
		return 1, NewDecodeError("ie", 1, ErrUnderflow)
	}
	return udhl, nil
}

// IE returns a copy of the last instance of the IE with the given id in the UDH.
//
// If no such IE is found then the function returns false.
func (udh UserDataHeader) IE(id byte) (InformationElement, bool) {
	for i := len(udh) - 1; i >= 0; i-- {
		if udh[i].ID == id {
			ie := udh[i]
			ie.Data = slices.Clone(ie.Data)
			return ie, true
		}
	}
	return InformationElement{}, false
}

// IEs returns copies of all instances of the IEs with the given id in the UDH.
func (udh UserDataHeader) IEs(id byte) []InformationElement {
	ies := []InformationElement(nil)
	for _, ie := range udh {
		if ie.ID == id {
			ie.Data = slices.Clone(ie.Data)
			ies = append(ies, ie)
		}
	}
	return ies
}

// ConcatInfo is the segmentation information carried by a Concatenated short
// messages IE, as defined in 3GPP TS 23.040 Sections 9.2.3.24.1 (8-bit
// reference number) and 9.2.3.24.8 (16-bit reference number).
//
// The values may be out of range, as InformationElement.ConcatInfo does not
// check them; Valid reports whether they are in range.
type ConcatInfo struct {
	// Ref is the concatenated short message reference number.
	Ref int

	// Ref16Bit indicates that Ref is a 16-bit reference number, from an IE
	// with IEIConcat16Bit, rather than an 8-bit one, from an IE with
	// IEIConcat8Bit.
	//
	// An 8-bit and a 16-bit reference number with the same value identify
	// different concatenated short messages.
	Ref16Bit bool

	// Total is the number of short messages in the concatenated short
	// message.
	Total int

	// Seqno is the sequence number of the short message within the
	// concatenated short message, from 1 to Total when Valid returns true.
	Seqno int
}

// ConcatInfo extracts the segmentation info contained in the provided User
// Data Header.
//
// If the UDH contains no valid concatenation IE then ok is false and a zero
// ConcatInfo is returned.
//
// A concatenation IE with a total of zero, or a sequence number of zero or
// greater than the total, is ignored, as required by 3GPP TS 23.040 Sections
// 9.2.3.24.1 and 9.2.3.24.8, as is one with the wrong length. Ignoring an IE
// means skipping over it, so of the remaining 8-bit and 16-bit concatenation
// IEs, which are mutually exclusive, the last occurring one is used, as
// required by 3GPP TS 23.040 Section 9.2.3.24.
//
// InformationElement.ConcatInfo decodes a concatenation IE whatever its
// values, so a caller can tell a header whose concatenation IE is ignored
// from one without any.
func (udh UserDataHeader) ConcatInfo() (ci ConcatInfo, ok bool) {
	for i := len(udh) - 1; i >= 0; i-- {
		if udh[i].ID != IEIConcat8Bit && udh[i].ID != IEIConcat16Bit {
			continue
		}
		if ci, err := udh[i].ConcatInfo(); err == nil && ci.Valid() {
			return ci, true
		}
	}
	return ConcatInfo{}, false
}

// ConcatInfo decodes the values carried by a concatenation IE, as defined in
// 3GPP TS 23.040 Sections 9.2.3.24.1 (8-bit reference number) and 9.2.3.24.8
// (16-bit reference number), without checking their ranges, so unlike
// UserDataHeader.ConcatInfo it also returns those of an IE that a receiving
// entity ignores. Valid reports whether a receiving entity uses them.
//
// An IE with another IEI returns a DecodeError for the iei wrapping
// ErrInvalid. Data other than the 3 octets of the 8-bit reference IE, or the
// 4 of the 16-bit one, returns a DecodeError for the ied wrapping
// ErrUnderflow if it is shorter, or ErrOverlength if it is longer. The
// ConcatInfo is then zero.
func (ie InformationElement) ConcatInfo() (ConcatInfo, error) {
	var length int
	switch ie.ID {
	case IEIConcat8Bit:
		length = 3
	case IEIConcat16Bit:
		length = 4
	default:
		return ConcatInfo{}, NewDecodeError("iei", 0, ErrInvalid)
	}
	if err := ie.dataLength(length); err != nil {
		return ConcatInfo{}, err
	}
	var ci ConcatInfo
	if ie.ID == IEIConcat8Bit {
		ci.Ref = int(ie.Data[0])
		ci.Total = int(ie.Data[1])
		ci.Seqno = int(ie.Data[2])
	} else {
		ci.Ref = int(binary.BigEndian.Uint16(ie.Data[0:2]))
		ci.Ref16Bit = true
		ci.Total = int(ie.Data[2])
		ci.Seqno = int(ie.Data[3])
	}
	return ci, nil
}

// Valid reports whether every value fits in a concatenation IE and can be
// used by a receiving entity. Ref must fit in 8 bits, or 16 bits when Ref16Bit
// is true; Total must be from 1 to 255 and Seqno from 1 to Total.
//
// 3GPP TS 23.040 Section 9.2.3.24.1 states for the total: "If the value is
// zero then the receiving entity shall ignore the whole Information Element."
// For the sequence number it states: "If the value is zero or the value is
// greater than the value in octet 2 then the receiving entity shall ignore
// the whole Information Element." Section 9.2.3.24.8 applies the same rules
// to the 16-bit reference IE, whose total is in octet 3.
func (ci ConcatInfo) Valid() bool {
	maxRef := 255
	if ci.Ref16Bit {
		maxRef = 65535
	}
	return ci.Ref >= 0 && ci.Ref <= maxRef &&
		ci.Total >= 1 && ci.Total <= maxSegments &&
		ci.Seqno >= 1 && ci.Seqno <= ci.Total
}

type charsetSet [charset.End]bool

func (set *charsetSet) add(ids []int) {
	for _, n := range ids {
		if n >= charset.Start && n < charset.End {
			set[n] = true
		}
	}
}

type udDecodeConfig struct {
	locking charsetSet
	shift   charsetSet
}

// UDDecodeOption provides behavioural modifiers for DecodeUserData,
// specifically the character sets available to decode GSM7.
type UDDecodeOption interface {
	applyDecodeOption(udDecodeConfig) udDecodeConfig
}

// DecodeUserData returns the message in TPDU UD. UCS2 is decoded with
// ucs2.Decode and returned as UTF-8, with that function's surrogate handling
// and errors. 8-bit data is copied unchanged.
// 3GPP TS 23.038 Section 6.2.2 states "8 bit data is user defined".
// GSM7, and any other alphabet value, is decoded as described below.
//
// The UD is expected to be unpacked, as stored in TPDU UD. If the UD is GSM7
// encoded then it is translated to UTF8 with the default character set, or
// with the character set specified in the UDH, assuming the corresponding
// language has been enabled by the options. If the UDH specifies a
// character set that has not been enabled then that IE is ignored, as
// required by 3GPP TS 23.038 Section 6.2.1.2.5, and the translation uses the
// character set of an earlier IE of the same type, or failing that falls back
// to the default character set.
func DecodeUserData(ud UserData, udh UserDataHeader, alpha Alphabet, options ...UDDecodeOption) ([]byte, error) {
	switch alpha {
	case AlphaUCS2:
		m, err := ucs2.Decode(ud)
		return []byte(string(m)), err
	case Alpha8Bit:
		return slices.Clone(ud), nil
	default:
		d := udh.decoder(options)
		return d.Decode(ud)
	}
}

// DecodeUserDataReport decodes the same unpacked data as DecodeUserData.
// Replacement offsets index ud. Binary data is copied and has no replacements.
// For UCS2 the decoded prefix and any replacements accompany the error from
// ucs2.DecodeReport, including a final high surrogate awaiting another segment.
func DecodeUserDataReport(ud UserData, udh UserDataHeader, alpha Alphabet, options ...UDDecodeOption) ([]byte, []gsm7.Replacement, []ucs2.Replacement, error) {
	switch alpha {
	case AlphaUCS2:
		m, replacements, err := ucs2.DecodeReport(ud)
		return []byte(string(m)), nil, replacements, err
	case Alpha8Bit:
		return slices.Clone(ud), nil, nil, nil
	default:
		d := udh.decoder(options)
		m, replacements, err := d.DecodeReport(ud)
		return m, replacements, nil, err
	}
}

func (udh UserDataHeader) decoder(options []UDDecodeOption) gsm7.Decoder {
	var cfg udDecodeConfig
	for _, option := range options {
		cfg = option.applyDecodeOption(cfg)
	}
	locking := udh.nationalLanguage(IEINationalLanguageLockingShift, cfg.locking)
	shift := udh.nationalLanguage(IEINationalLanguageSingleShift, cfg.shift)
	return gsm7.NewDecoder(gsm7.WithCharset(locking), gsm7.WithExtCharset(shift))
}

// nationalLanguage returns the NLI of the last national language IE with the
// given id, exactly one data octet and a supported language. If there is
// none, the default table applies.
//
// An IE indicating "a reserved value or a value that is not supported by the
// receiving entity" is ignored, as per 3GPP TS 23.038 Section 6.2.1.2.5, i.e.
// skipped over, as per 3GPP TS 23.040 Sections 9.2.3.24.15 and 9.2.3.24.16,
// and of the remaining IEs "the last occurrence of the IE" is used. NLI 0 is
// reserved (3GPP TS 23.038 Table 6.2.1.2.4.1), so it is ignored even if
// charset.Default is in the supported set.
func (udh UserDataHeader) nationalLanguage(id byte, supported charsetSet) int {
	for i := len(udh) - 1; i >= 0; i-- {
		ie := udh[i]
		if ie.ID != id || len(ie.Data) != 1 {
			continue
		}
		nli := int(ie.Data[0])
		if nli >= charset.Start && nli < charset.End && supported[nli] {
			return nli
		}
	}
	return charset.Default
}

type udEncodeConfig struct {
	locking []int // locking charsets in order
	shift   []int // shift charsets in order
}

// UDEncodeOption provides behavioural modifiers for EncodeUserData,
// specifically the locking and shift character sets available, in addition to
// the default character set.
type UDEncodeOption interface {
	applyEncodeOption(udEncodeConfig) udEncodeConfig
}

// CharsetOption adds the locking and shift character sets available for
// encoding and decoding.
//
// These are in addition to the default character set.
type CharsetOption struct {
	nli []int
}

func (o CharsetOption) applyDecodeOption(d udDecodeConfig) udDecodeConfig {
	d.locking.add(o.nli)
	d.shift.add(o.nli)
	return d
}

func (o CharsetOption) applyEncodeOption(e udEncodeConfig) udEncodeConfig {
	e.locking = append(e.locking, o.nli...)
	e.shift = append(e.shift, o.nli...)
	return e
}

// LockingCharsetOption adds to the locking character sets available for
// encoding and decoding.
//
// These are in addition to the default character set.
type LockingCharsetOption struct {
	nli []int
}

func (o LockingCharsetOption) applyDecodeOption(d udDecodeConfig) udDecodeConfig {
	d.locking.add(o.nli)
	return d
}

func (o LockingCharsetOption) applyEncodeOption(e udEncodeConfig) udEncodeConfig {
	e.locking = append(e.locking, o.nli...)
	return e
}

// ShiftCharsetOption adds the shift character sets available for encoding
// and decoding.
//
// These are in addition to the default character set.
type ShiftCharsetOption struct {
	nli []int
}

func (o ShiftCharsetOption) applyDecodeOption(d udDecodeConfig) udDecodeConfig {
	d.shift.add(o.nli)
	return d
}

func (o ShiftCharsetOption) applyEncodeOption(e udEncodeConfig) udEncodeConfig {
	e.shift = append(e.shift, o.nli...)
	return e
}

// AllCharsetsOption specifies that all character sets are available for
// encoding and decoding.
type AllCharsetsOption struct{}

func (o AllCharsetsOption) applyDecodeOption(d udDecodeConfig) udDecodeConfig {
	for nli := charset.Start; nli < charset.End; nli++ {
		d.locking[nli] = true
		d.shift[nli] = true
	}
	return d
}

func (o AllCharsetsOption) applyEncodeOption(e udEncodeConfig) udEncodeConfig {
	e.locking = slices.Grow(e.locking, charset.Size)
	e.shift = slices.Grow(e.shift, charset.Size)
	for nli := charset.Start; nli < charset.End; nli++ {
		e.locking = append(e.locking, nli)
		e.shift = append(e.shift, nli)
	}
	return e
}

// WithAllCharsets makes all possible character sets available to encode or
// decode.
//
// This is equivalent to calling WithCharset with all possible
// NationalLanguageIdentifiers, in increasing order, so in each pass of
// EncodeUserData the tables of earlier options are tried first.
var WithAllCharsets = AllCharsetsOption{}

// WithDefaultCharset makes only the default character set available to
// encode or decode, removing national language tables enabled by earlier
// options. Later charset options add tables again.
//
// A national language IE is then unsupported and ignored, as required by
// 3GPP TS 23.038 Section 6.2.1.2.5: "the receiving entity shall ignore the IE".
var WithDefaultCharset = DefaultCharsetOption{}

// DefaultCharsetOption removes the national language tables available for
// encoding and decoding. Later charset options add tables again.
type DefaultCharsetOption struct{}

func (o DefaultCharsetOption) applyEncodeOption(e udEncodeConfig) udEncodeConfig {
	e.locking = nil
	e.shift = nil
	return e
}

func (DefaultCharsetOption) applyDecodeOption(udDecodeConfig) udDecodeConfig {
	return udDecodeConfig{}
}

// WithCharset adds character sets available to encode or decode.
//
// These are in addition to the default character set. The identifiers are
// copied, so the caller may go on to change its slice.
func WithCharset(nli ...int) CharsetOption {
	return CharsetOption{slices.Clone(nli)}
}

// WithLockingCharset adds locking character sets available to
// encode or decode.
//
// These are in addition to the default character set. The identifiers are
// copied, so the caller may go on to change its slice.
func WithLockingCharset(nli ...int) LockingCharsetOption {
	return LockingCharsetOption{slices.Clone(nli)}
}

// WithShiftCharset adds shift character sets available to
// encode or decode.
//
// These are in addition to the default character set. The identifiers are
// copied, so the caller may go on to change its slice.
func WithShiftCharset(nli ...int) ShiftCharsetOption {
	return ShiftCharsetOption{slices.Clone(nli)}
}

// Information Element Identifiers interpreted by this package.
//
// 3GPP TS 23.040 Section 9.2.3.24 lists the IEI values in hex.
const (
	// IEIConcat8Bit identifies the Concatenated short messages, 8-bit
	// reference number IE, as defined in 3GPP TS 23.040 Section 9.2.3.24.1.
	IEIConcat8Bit byte = 0x00

	// IEISpecialMessageIndication identifies the Special SMS Message Indication
	// IE, as defined in 3GPP TS 23.040 Section 9.2.3.24.2.
	IEISpecialMessageIndication byte = 0x01

	// IEIPort8Bit identifies the Application port addressing scheme, 8 bit
	// address IE, as defined in 3GPP TS 23.040 Section 9.2.3.24.3.
	IEIPort8Bit byte = 0x04

	// IEIPort16Bit identifies the Application port addressing scheme, 16 bit
	// address IE, as defined in 3GPP TS 23.040 Section 9.2.3.24.4.
	IEIPort16Bit byte = 0x05

	// IEISMSCControlParameters identifies the SMSC Control Parameters IE,
	// as defined in 3GPP TS 23.040 Section 9.2.3.24.5.
	IEISMSCControlParameters byte = 0x06

	// IEIUDHSource identifies the UDH Source Indicator IE, as defined in
	// 3GPP TS 23.040 Section 9.2.3.24.6.
	IEIUDHSource byte = 0x07

	// IEIConcat16Bit identifies the Concatenated short messages, 16-bit
	// reference number IE, as defined in 3GPP TS 23.040 Section 9.2.3.24.8.
	IEIConcat16Bit byte = 0x08

	// IEIWCMP identifies the Wireless Control Message Protocol IE
	// (3GPP TS 23.040 Section 9.2.3.24.9).
	IEIWCMP byte = 0x09

	// IEITextFormatting identifies the Text Formatting IE,
	// as defined in 3GPP TS 23.040 Section 9.2.3.24.10.1.1.
	IEITextFormatting byte = 0x0a

	// IEIPredefinedSound identifies the Predefined Sound IE,
	// as defined in 3GPP TS 23.040 Section 9.2.3.24.10.1.2.
	IEIPredefinedSound byte = 0x0b

	// IEIUserDefinedSound identifies the User Defined Sound IE,
	// as defined in 3GPP TS 23.040 Section 9.2.3.24.10.1.3.
	IEIUserDefinedSound byte = 0x0c

	// IEIPredefinedAnimation identifies the Predefined Animation IE,
	// as defined in 3GPP TS 23.040 Section 9.2.3.24.10.1.4.
	IEIPredefinedAnimation byte = 0x0d

	// IEILargeAnimation identifies the Large Animation IE,
	// as defined in 3GPP TS 23.040 Section 9.2.3.24.10.1.5.
	IEILargeAnimation byte = 0x0e

	// IEISmallAnimation identifies the Small Animation IE,
	// as defined in 3GPP TS 23.040 Section 9.2.3.24.10.1.6.
	IEISmallAnimation byte = 0x0f

	// IEILargePicture identifies the Large Picture IE,
	// as defined in 3GPP TS 23.040 Section 9.2.3.24.10.1.7.
	IEILargePicture byte = 0x10

	// IEISmallPicture identifies the Small Picture IE,
	// as defined in 3GPP TS 23.040 Section 9.2.3.24.10.1.8.
	IEISmallPicture byte = 0x11

	// IEIVariablePicture identifies the Variable Picture IE,
	// as defined in 3GPP TS 23.040 Section 9.2.3.24.10.1.9.
	IEIVariablePicture byte = 0x12

	// IEIUserPromptIndicator identifies the User Prompt Indicator IE,
	// as defined in 3GPP TS 23.040 Section 9.2.3.24.10.1.10.
	IEIUserPromptIndicator byte = 0x13

	// IEIExtendedObject identifies the Extended Object IE,
	// as defined in 3GPP TS 23.040 Section 9.2.3.24.10.1.13.
	IEIExtendedObject byte = 0x14

	// IEIReusedExtendedObject identifies the Reused Extended Object IE,
	// as defined in 3GPP TS 23.040 Section 9.2.3.24.10.1.14.
	IEIReusedExtendedObject byte = 0x15

	// IEICompressionControl identifies the Compression Control IE,
	// as defined in 3GPP TS 23.040 Section 9.2.3.24.10.1.15.
	IEICompressionControl byte = 0x16

	// IEIObjectDistributionIndicator identifies the Object Distribution Indicator IE,
	// as defined in 3GPP TS 23.040 Section 9.2.3.24.10.1.16.
	IEIObjectDistributionIndicator byte = 0x17

	// IEIStandardWVGObject identifies the Standard WVG Object IE,
	// as defined in 3GPP TS 23.040 Section 9.2.3.24.10.1.11.
	IEIStandardWVGObject byte = 0x18

	// IEICharacterSizeWVGObject identifies the Character Size WVG Object IE,
	// as defined in 3GPP TS 23.040 Section 9.2.3.24.10.1.12.
	IEICharacterSizeWVGObject byte = 0x19

	// IEIExtendedObjectDataRequestCommand identifies the Extended Object Data Request Command IE,
	// as defined in 3GPP TS 23.040 Section 9.2.3.24.10.1.18.
	// "There is no data element associated with this IE." Its IEDL is zero.
	IEIExtendedObjectDataRequestCommand byte = 0x1a

	// IEIEmailHeader identifies the IETF RFC 5322 E-Mail Header IE, as
	// defined in 3GPP TS 23.040 Section 9.2.3.24.11.
	IEIEmailHeader byte = 0x20

	// IEIHyperlink identifies the Hyperlink format element, as defined in
	// 3GPP TS 23.040 Section 9.2.3.24.12.
	IEIHyperlink byte = 0x21

	// IEIReplyAddress identifies the Reply Address Element, as defined in
	// 3GPP TS 23.040 Section 9.2.3.24.10.1.17.
	IEIReplyAddress byte = 0x22

	// IEIEnhancedVoiceMail identifies the Enhanced Voice Mail Information
	// IE, as defined in 3GPP TS 23.040 Section 9.2.3.24.13.
	IEIEnhancedVoiceMail byte = 0x23

	// IEINationalLanguageSingleShift identifies the National Language Single
	// Shift IE, as defined in 3GPP TS 23.040 Section 9.2.3.24.15.
	IEINationalLanguageSingleShift byte = 0x24

	// IEINationalLanguageLockingShift identifies the National Language
	// Locking Shift IE, as defined in 3GPP TS 23.040 Section 9.2.3.24.16.
	IEINationalLanguageLockingShift byte = 0x25

	// IEIFiller identifies the Filler IE (3GPP TS 23.040 Section 9.2.3.24.17).
	IEIFiller byte = 0x26

	// 3GPP TS 23.040 Section 9.2.3.24.7 and TS 31.115 Section 4.1
	// reserve this range for (U)SIM Toolkit Security Headers.
	IEISIMToolkitSecurityHeaderMin byte = 0x70
	IEISIMToolkitSecurityHeaderMax byte = 0x7f

	// IEICommandPacket identifies the Command Packet (3GPP TS 31.115 Section 4.2).
	IEICommandPacket byte = 0x70

	// IEIResponsePacket identifies the Response Packet (3GPP TS 31.115 Section 4.4).
	IEIResponsePacket byte = 0x71
)

// IsToolkitSecurityHeader reports whether id is in the (U)SIM Toolkit
// Security Header range, including reserved and proprietary identifiers
// (3GPP TS 31.115 Section 4.1).
func IsToolkitSecurityHeader(id byte) bool {
	return id >= IEISIMToolkitSecurityHeaderMin && id <= IEISIMToolkitSecurityHeaderMax
}

// HasToolkitSecurityHeader reports whether the header contains any (U)SIM
// Toolkit Security Header IE.
func (udh UserDataHeader) HasToolkitSecurityHeader() bool {
	return slices.ContainsFunc(udh, func(ie InformationElement) bool {
		return IsToolkitSecurityHeader(ie.ID)
	})
}

// ContinuationHeader returns an independent copy of udh without the Toolkit
// security headers and Reply Address carried only by the first segment.
// It preserves IE order and the distinction between nil and empty headers.
func (udh UserDataHeader) ContinuationHeader() UserDataHeader {
	return udh.continuationHeader().Clone()
}

// continuationHeader may share storage with the template. Only the first
// segment carries Toolkit security headers and the alternate Reply Address
// (3GPP TS 23.040 Sections 9.2.3.24.7 and 9.2.3.24.10.1.17,
// TS 31.115 Sections 4.3 and 4.5).
func (udh UserDataHeader) continuationHeader() UserDataHeader {
	firstOnly := func(ie InformationElement) bool {
		return IsToolkitSecurityHeader(ie.ID) || ie.ID == IEIReplyAddress
	}
	if !slices.ContainsFunc(udh, firstOnly) {
		return udh
	}
	return slices.DeleteFunc(slices.Clone(udh), firstOnly)
}

// EncodeUserData converts a UTF8 message into corresponding TPDU User Data.
//
// Note that the UD size is not limited to the size available in a single TPDU,
// and so may need to be segmented into several concatenated messages. Encode
// attempts to pick the most compact alphabet for the given message. It assumes
// GSM7 is the most compact, and, if the default character set is insufficient,
// tries enabled locking tables, then single shift tables, then pairs of
// the same language, then mixed pairs. Each pass follows option order,
// with locking tables first for pairs. The first lossless choice wins.
//
// This is not optimal as it performs language selection on the whole message,
// rather than determining the best for each segment in turn. (which is totally
// allowed as stated in 3GPP TS 23.040 9.2.3.24.15 + 16), but this may be a
// safer approach - to allow for the decoder being non-compliant, and the
// benefit of per-segment language encoding is minimal. In most cases there is
// no benefit at all.
//
// Failing GSM7 conversion it falls back to UCS2, coded as UTF-16 by
// ucs2.EncodeUTF16, so a character above U+FFFF, such as an emoji, is sent as
// a surrogate pair, as handsets send it. That is an extension beyond the UCS2
// alphabet of 3GPP TS 23.038 Section 6.2.3, which has 16 bits per character.
//
// ErrInvalidUTF8 is returned if the message is not valid UTF8, rather than
// replacing the invalid octets with U+FFFD.
func EncodeUserData(msg []byte, options ...UDEncodeOption) (UserData, UserDataHeader, Alphabet, error) {
	data, h, a, _, err := EncodeUserDataReport(msg, nil, options...)
	return data, h, a, err
}

// EncodeUserDataReport selects tables as EncodeUserData does. A non-nil
// sub replaces the UTF-16 fallback with one pass through the default GSM7
// tables, reporting substitutions by byte offset in msg.
func EncodeUserDataReport(msg []byte, sub func(rune) rune, options ...UDEncodeOption) (UserData, UserDataHeader, Alphabet, []gsm7.Substitution, error) {
	if !utf8.Valid(msg) {
		return nil, nil, Alpha7Bit, nil, ErrInvalidUTF8
	}
	if len(options) == 0 {
		// With no other tables to try, encode the common case in one pass.
		if enc, err := gsm7.Encode(msg); err == nil {
			return enc, nil, Alpha7Bit, nil, nil
		}
	} else if locking, shift, ok := selectTables(msg, options); ok {
		enc, err := gsm7.Encode(msg, gsm7.WithCharset(locking), gsm7.WithExtCharset(shift))
		if err != nil {
			return nil, nil, Alpha7Bit, nil, err
		}
		var h UserDataHeader
		if locking != charset.Default {
			h = append(h, InformationElement{ID: IEINationalLanguageLockingShift, Data: []byte{byte(locking)}})
		}
		if shift != charset.Default {
			h = append(h, InformationElement{ID: IEINationalLanguageSingleShift, Data: []byte{byte(shift)}})
		}
		return enc, h, Alpha7Bit, nil, nil
	}
	// A stateful substitute must run only once, after all lossless
	// attempts have failed, and only with the default tables.
	if sub != nil {
		encoder := gsm7.NewEncoder(gsm7.WithSubstituteFunc(sub))
		data, substitutions, err := encoder.EncodeReport(msg)
		return data, nil, Alpha7Bit, substitutions, err
	}

	// fallback to UCS2, as UTF-16, so a character above U+FFFF is coded as
	// a surrogate pair. As msg is valid UTF-8 its runes are all Unicode
	// scalar values, which EncodeUTF16 always codes, but should it fail its
	// error is returned rather than dropped.
	enc, err := ucs2.EncodeUTF16([]rune(string(msg)))
	if err != nil {
		return nil, nil, Alpha7Bit, nil, err
	}
	return enc, nil, AlphaUCS2, nil, nil
}

// selectTables tests representability without encoding discarded candidates.
func selectTables(msg []byte, options []UDEncodeOption) (int, int, bool) {
	offset := gsm7.EncodablePrefix(msg, charset.Default, charset.Default)
	if offset == len(msg) {
		return charset.Default, charset.Default, true
	}
	var cfg udEncodeConfig
	for _, option := range options {
		cfg = option.applyEncodeOption(cfg)
	}
	// If no enabled table has the first missing character, no combination
	// can encode the message. Avoid rescanning a potentially long prefix.
	_, size := utf8.DecodeRune(msg[offset:])
	missing := msg[offset : offset+size]
	if !slices.ContainsFunc(cfg.locking, func(n int) bool { return gsm7.EncodablePrefix(missing, n, charset.Default) == size }) &&
		!slices.ContainsFunc(cfg.shift, func(n int) bool { return gsm7.EncodablePrefix(missing, charset.Default, n) == size }) {
		return 0, 0, false
	}
	fits := func(locking, shift int) bool {
		return gsm7.EncodablePrefix(msg, locking, shift) == len(msg)
	}
	for _, n := range cfg.locking {
		if fits(n, charset.Default) {
			return n, charset.Default, true
		}
	}
	for _, n := range cfg.shift {
		if fits(charset.Default, n) {
			return charset.Default, n, true
		}
	}
	// TS 23.038 Sections 6.2.1.2.2 and 6.2.1.2.3 allow independent
	// languages. Preserve the preference for matching pairs first.
	for _, locking := range cfg.locking {
		if slices.Contains(cfg.shift, locking) && fits(locking, locking) {
			return locking, locking, true
		}
	}
	for _, locking := range cfg.locking {
		for _, shift := range cfg.shift {
			if locking != shift && fits(locking, shift) {
				return locking, shift, true
			}
		}
	}
	return 0, 0, false
}

// ErrInvalidUTF8 indicates that a message, or an alphanumeric address, to be
// encoded is not valid UTF-8.
var ErrInvalidUTF8 = errors.New("invalid UTF8")
