// SPDX-License-Identifier: MIT

package tpdu

import (
	"strings"
	"unicode/utf8"

	"github.com/gomaja/go-sms/encoding/gsm7"
	"github.com/gomaja/go-sms/encoding/semioctet"
)

// Address represents a phone number.
type Address struct {
	TOA         byte
	ExtendedTOA byte // second Type-of-Address octet when TON is TonExtension
	Addr        string
}

// AddressOption returns a new Address with an option applied.
type AddressOption func(Address) Address

// NewAddress creates an Address and initialises the TOA.
func NewAddress(options ...AddressOption) Address {
	a := Address{}
	for _, option := range options {
		a = option(a)
	}
	// TOA must have bit 7 set.
	a.TOA |= 0x80
	return a
}

// FromNumber creates an AddressOption that sets the address to the number,
// as SetNumber does, so the number is international only if it starts with
// '+'.
func FromNumber(number string) AddressOption {
	return func(a Address) Address {
		a.SetNumber(number)
		return a
	}
}

// maxAddressLength is the maximum Address-Length, in semi-octets.
//
// 3GPP TS 23.040 Section 9.1.2.5: "The maximum length of the full address
// field (Address-Length, Type-of-Address and Address-Value) is 12 octets", so
// the Address-Value is at most 10 octets, which holds 20 digits or 11
// septets of alphanumeric characters.
const maxAddressLength = 20

// The second Type-of-Address octet consumes two of the available
// semi-octets (3GPP TS 23.040 V20.1.0 §9.1.2.5).
const maxExtendedAddressLength = 18

func addressLayout(ton TypeOfNumber) (prefix, maxDigits int) {
	if ton == TonExtension {
		return 3, maxExtendedAddressLength
	}
	return 2, maxAddressLength
}

// NewEmergencyAddress builds a TP-DA for SMS to an Emergency Response
// Centre (3GPP TS 23.040 V20.1.0 §§9.1.2.5 and 9.2.3.8). Either decimal
// component may be omitted, but the delimiter is always present.
func NewEmergencyAddress(number, category string) (Address, error) {
	if number == "" && category == "" {
		return Address{}, ErrInvalid
	}
	if len(number) >= maxExtendedAddressLength || len(category) > maxExtendedAddressLength-1-len(number) {
		return Address{}, ErrOverlength
	}
	for _, part := range []string{number, category} {
		for i := 0; i < len(part); i++ {
			if part[i] < '0' || part[i] > '9' {
				return Address{}, ErrInvalid
			}
		}
	}
	return Address{TOA: 0xf0, ExtendedTOA: 0x90, Addr: number + "*" + category}, nil
}

// MarshalBinary marshals an Address into binary.
//
// It returns the marshalled address and any error detected
// while marshalling.
//
// An alphanumeric address, one with a TypeOfNumber of TonAlphanumeric, is
// coded in the GSM 7 bit default alphabet (3GPP TS 23.040 Sections 9.1.2.4
// and 9.1.2.5), including its extension table, whose characters, such as
// '€' and '|', are coded as an escape sequence of two septets (3GPP TS
// 23.038 Section 6.2.1.1). The Address-Length is the number of semi-octets
// its septets use.
//
// An alphanumeric address that is not valid UTF-8 results in an
// ErrInvalidUTF8 error, as EncodeUserData gives for such a message, and one
// with a character the default alphabet does not have in a
// gsm7.ErrUnencodable error.
//
// An address longer than 20 digits (18 for extended TON) or 11 septets
// results in an ErrOverlength error. ExtendedTOA is written as held for
// TonExtension and must be zero for any other TON.
// The TOA is encoded as held, except for an alphanumeric address:
// 3GPP TS 23.040 Section 9.1.2.5 says "For Type-of-number = 101 bits 3,2,1,0
// are reserved and shall be transmitted as 0000." Its numbering plan is
// cleared on marshal; decoding keeps the TOA as received. An empty Address
// encodes to a zero length address with a zero TOA.
func (a *Address) MarshalBinary() (dst []byte, err error) {
	ton := a.TypeOfNumber()
	if ton != TonExtension && a.ExtendedTOA != 0 {
		return nil, NewEncodeError("addr", ErrInvalid)
	}
	headerLen, limit := addressLayout(ton)
	l := len(a.Addr)
	toa := a.TOA
	var addr []byte
	if ton == TonAlphanumeric {
		toa &^= 0x0f
		if !utf8.ValidString(a.Addr) {
			return nil, NewEncodeError("addr", ErrInvalidUTF8)
		}
		e := gsm7.NewEncoder() // the default alphabet and its extension table
		addr, err = e.Encode([]byte(a.Addr))
		if err != nil {
			return nil, NewEncodeError("addr", err)
		}
		l = (len(addr)*7 + 3) / 4
		if l > maxAddressLength {
			return nil, NewEncodeError("addr", ErrOverlength)
		}
		addr, err = gsm7.Pack7Bit(addr, 0)
		if err != nil {
			return nil, NewEncodeError("addr", err)
		}
	} else if l > limit {
		return nil, NewEncodeError("addr", ErrOverlength)
	}
	dst = make([]byte, 0, headerLen+(l+1)/2)
	dst = append(dst, byte(l), toa)
	if ton == TonAlphanumeric {
		return append(dst, addr...), nil
	}
	if ton == TonExtension {
		dst = append(dst, a.ExtendedTOA)
	}
	dst, err = semioctet.AppendEncode(dst, []byte(a.Addr))
	if err != nil {
		return nil, NewEncodeError("addr", err)
	}
	return dst, nil
}

// UnmarshalBinary unmarshals an Address from a binary TPDU.
//
// It returns the number of bytes read from the source, and any error detected
// while unmarshalling.
// An Address-Length greater than 20 (18 for extended TON) results in an
// ErrOverlength error.
//
// The Address-Length of a semi-octet address counts its digits, so the fill
// semi-octet of an address with an odd number of digits, which a sender sets
// to 1111 (3GPP TS 23.040 Section 9.1.2.3), is ignored whatever it holds, as
// it carries nothing (Section 9.1.2.5), and a 1111 before the last
// semi-octet is skipped (Section 9.1.2.3).
//
// An alphanumeric address is decoded from the GSM 7 bit default alphabet and
// its extension table, as for MarshalBinary, and never results in an error,
// so the TPDU it is in is not lost over its address. Where the tables have
// no character, the address is decoded as 3GPP TS 23.038 has a receiver
// display it, as gsm7.Decoder.Decode describes: an escaped septet that has
// no character in the extension table as the character of the main table,
// and an escape followed by another escape, or by nothing, as a space.
func (a *Address) UnmarshalBinary(src []byte) (int, error) {
	return a.unmarshalBinary(src, nil)
}

func (a *Address) unmarshalBinary(src []byte, r *decodeRecorder) (int, error) {
	*a = Address{}
	if len(src) < 2 {
		return 0, NewDecodeError("addr", 0, ErrUnderflow)
	}
	l := int(src[0]) // len is semi-octets and ignores toa
	toa := src[1]
	ton := TypeOfNumber((toa >> 4) & 0x07)
	ri, limit := addressLayout(ton)
	if l > limit {
		err := NewDecodeError("addr", 0, ErrOverlength)
		if r.reject(err) {
			return 0, err
		}
	}
	var extTOA byte
	if ton == TonExtension {
		if len(src) < 3 {
			return 2, NewDecodeError("addr", 2, ErrUnderflow)
		}
		extTOA = src[2]
	}
	ol := (l + 1) / 2
	if len(src) < ri+ol {
		return len(src), NewDecodeError("addr", ri, ErrUnderflow)
	}
	if ton != TonAlphanumeric && l%2 != 0 && src[ri+ol-1]>>4 != 15 {
		// 3GPP TS 23.040 Section 9.1.2.3: odd-address fill bits
		// "shall always be set to '1111'".
		r.note("fill", ri+ol-1, ErrInvalid)
	}
	switch ton {
	case TonAlphanumeric:
		u := gsm7.Unpack7Bit(src[ri:ri+ol], 0)
		if (len(u)*7+3)/4 > l {
			// drop septet of fill
			u = u[:len(u)-1]
		}
		d := gsm7.NewDecoder() // the default alphabet and its extension table
		baddr, err := d.Decode(u)
		if err != nil {
			return ri, NewDecodeError("addr", ri, err)
		}
		ri += ol
		a.Addr = string(baddr)
	default:
		// Room for a digit more than the Address-Length, so that the last
		// semi-octet of an odd length address, its fill, is decoded
		// whatever it holds, and then dropped, as it is not counted by the
		// Address-Length. A 1111 before it is skipped, and the last
		// semi-octet is then a digit.
		var scratch [maxAddressLength + 1]byte
		digits := scratch[:]
		if l > maxAddressLength { // Inspect can continue past a rejected length.
			digits = make([]byte, l+1)
		}
		baddr, n, err := semioctet.Decode(digits[:l+1], src[ri:ri+ol])
		ri += n
		if err != nil {
			return ri, NewDecodeError("addr", ri-n, err)
		}
		if n != ol || len(baddr) < l {
			err := NewDecodeError("addr", ri-n, ErrUnderflow)
			if r.reject(err) {
				return ri, err
			}
			return ri, nil
		}
		a.Addr = string(baddr[:l])
	}
	a.TOA = toa
	a.ExtendedTOA = extTOA
	return ri, nil
}

// Number returns the stringified number corresponding to the Address.
func (a Address) Number() string {
	if a.TypeOfNumber() == TonInternational {
		return "+" + a.Addr
	}
	return a.Addr
}

// SetNumber sets the address to the number, and its TOA to the type of
// address 3GPP TS 27.005 Section 3.1 gives a number by default: "when first
// character of <da> is + (IRA 43) default is 145, otherwise default is 129".
//
// A number that starts with '+' is an international number, and is set
// without the '+', with a TOA of 145, 0x91: TonInternational and NpISDN.
//
// Any other number, such as a national number, one with a trunk prefix, or
// a short code, is set as it is, with a TOA of 129, 0x81: TonUnknown and
// NpISDN. 3GPP TS 23.040 Section 9.1.2.5 has the unknown type of number used
// "when the user or network has no a priori information about the numbering
// plan. In this case, the Address-Value field is organized according to the
// network dialling plan, e.g. prefix or escape digits might be present." The
// same digits sent as an international number would be another number.
//
// For another type of address, set the TOA, or use SetTypeOfNumber and
// SetNumberingPlan, after SetNumber.
func (a *Address) SetNumber(number string) {
	ton := TonUnknown
	if strings.HasPrefix(number, "+") {
		number = number[1:]
		ton = TonInternational
	}
	a.TOA = 0x80 // bit 7 of the TOA is always 1 (Section 9.1.2.5)
	a.SetTypeOfNumber(ton)
	a.SetNumberingPlan(NpISDN)
	a.Addr = number
}

// NumberingPlan extracts the NPI field from the TOA.
func (a Address) NumberingPlan() NumberingPlan {
	return NumberingPlan(a.TOA & 0x0f)
}

// SetNumberingPlan sets the NPI field in the TOA.
func (a *Address) SetNumberingPlan(np NumberingPlan) {
	a.TOA = (a.TOA &^ 0x0f) | byte(np&0x0f)
}

// SetTypeOfNumber sets the TON field in the TOA.
func (a *Address) SetTypeOfNumber(ton TypeOfNumber) {
	a.TOA = (a.TOA &^ 0x70) | (byte(ton&0x7) << 4)
	if a.TypeOfNumber() != TonExtension {
		a.ExtendedTOA = 0
	}
}

// TypeOfNumber extracts the TON field from the TOA.
func (a Address) TypeOfNumber() TypeOfNumber {
	return TypeOfNumber((a.TOA >> 4) & 0x07)
}

// TypeOfNumber corresponds to bits 6,5,4 of the Address TOA field.
//
// i.e. 1xxxyyyy,
// as defined in 3GPP TS 23.040 Section 9.1.2.5.
type TypeOfNumber int

const (
	// TonUnknown indicates the type of the number is unknown.
	TonUnknown TypeOfNumber = iota

	// TonInternational indicates the number is international.
	TonInternational

	// TonNational indicates the number is national.
	TonNational

	// TonNetworkSpecific indicates the number is specific to the carrier network.
	TonNetworkSpecific

	// TonSubscriberNumber indicates the number is a subscriber number.
	TonSubscriberNumber

	// TonAlphanumeric indicates the number is in alphanumeric format.
	TonAlphanumeric

	// TonAbbreviated indicates the number is in abbreviated format.
	TonAbbreviated

	// TonExtension indicates a second Type-of-Address octet.
	TonExtension
)

// ExtendedTypeOfNumber is bits 6..4 of the second Type-of-Address octet
// (3GPP TS 23.040 V20.1.0 §9.1.2.5).
type ExtendedTypeOfNumber uint8

const (
	ExtendedTonUnknown   ExtendedTypeOfNumber = 0
	ExtendedTonEmergency ExtendedTypeOfNumber = 1
	ExtendedTonExtension ExtendedTypeOfNumber = 7
)

// ExtendedTypeOfNumber reports the extended TON and whether it is present.
// Spare values are interpreted as Unknown without changing ExtendedTOA.
func (a Address) ExtendedTypeOfNumber() (ExtendedTypeOfNumber, bool) {
	if a.TypeOfNumber() != TonExtension {
		return ExtendedTonUnknown, false
	}
	ton := ExtendedTypeOfNumber(a.ExtendedTOA >> 4 & 7)
	switch ton {
	case ExtendedTonEmergency, ExtendedTonExtension:
		return ton, true
	default:
		return ExtendedTonUnknown, true
	}
}

// SetExtendedTypeOfNumber selects the two-octet format and preserves the NPI.
func (a *Address) SetExtendedTypeOfNumber(ton ExtendedTypeOfNumber) error {
	if ton > ExtendedTonExtension {
		return ErrInvalid
	}
	a.TOA = 0xf0 | (a.TOA & 0x0f)
	a.ExtendedTOA = 0x80 | byte(ton)<<4
	return nil
}

// EffectiveNumberingPlan interprets reserved values as Unknown per
// 3GPP TS 23.040 V20.1.0 §9.1.2.5. NumberingPlan returns the raw value.
func (a Address) EffectiveNumberingPlan() NumberingPlan {
	switch np := a.NumberingPlan(); np {
	case NpISDN, NpData, NpTelex, NpScSpecificA, NpScSpecificB, NpNational, NpPrivate, NpErmes:
		return np
	default:
		return NpUnknown
	}
}

// NumberingPlan corresponds to bits 3,2,1,0 of the Address TOA field.
// i.e. 1yyyxxxx
// as defined in 3GPP TS 23.040 Section 9.1.2.5
type NumberingPlan int

const (
	// NpUnknown indicates the numbering plan is unknown.
	NpUnknown NumberingPlan = iota

	// NpISDN indicates the number is in ISDN/E.164 format.
	NpISDN

	_

	// NpData indicates a data numbering plan (X.121).
	NpData

	// NpTelex indicates a telex numbering plan.
	NpTelex

	// NpScSpecificA indicates a service center specific numbering plan.
	NpScSpecificA

	// NpScSpecificB indicates a service center specific numbering plan.
	NpScSpecificB

	_

	// NpNational indicates a national numbering plan.
	NpNational

	// NpPrivate indicates a private numbering plan.
	NpPrivate

	// NpErmes indicates the ERMES (ETSI DE/PS 3 01-3) numbering plan.
	NpErmes

	// NpExtension is reserved for future extensions.
	NpExtension = 0x0f

	// all other values reserved.
)
