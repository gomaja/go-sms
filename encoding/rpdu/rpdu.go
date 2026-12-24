// SPDX-License-Identifier: MIT

// Package rpdu encodes and decodes short message relay protocol frames
// (3GPP TS 24.011 §§7.3 and 8.2). It leaves the TPDU and transaction state
// to the caller. The MTI specifies the direction of the frame itself.
package rpdu

import (
	"errors"

	"github.com/gomaja/go-sms/internal/l3"
)

// Type is the three-bit RP message type (TS 24.011 §8.2.2, table 8.3).
// MO means MS to network, MT means network to MS.
type Type byte

const (
	DataMO Type = iota
	DataMT
	AckMO
	AckMT
	ErrorMO
	ErrorMT
	SMMA
)

// ErrInvalid indicates invalid RP framing or inconsistent fields.
var ErrInvalid = errors.New("rpdu: invalid message")

// RPDU is one RP message. Originator and Destination contain a TOA and
// packed BCD digits without the length octet. UserData is a TPDU, mandatory
// on DATA and optional on ACK and ERROR. Cause is the raw seven-bit cause,
// with at most one diagnostic octet. Its interpretation depends on the
// transaction acknowledged (TS 24.011 §8.2.5.4, table 8.4).
type RPDU struct {
	Type                    Type
	Reference               byte
	Originator, Destination []byte
	UserData                []byte
	Cause                   byte
	Diagnostic              []byte
}

const (
	maxAddress  = 11
	maxTPDU     = 232 // TS 24.011 §8.2.5.3, figure 8.7
	userDataTag = 0x41
)

// TS 24.011 §§8.2.5.1–2 and TS 24.008 §10.5.4.7. Only the high nibble
// of the last octet may be the odd-digit end mark.
func validAddress(a []byte) bool {
	if len(a) < 2 || len(a) > maxAddress || a[0]&0x80 == 0 {
		return false
	}
	for i, b := range a[1:] {
		if b&15 == 15 || b>>4 == 15 && i != len(a)-2 {
			return false
		}
	}
	return true
}

// TS 24.011 §7.3.1 requires phase 2 receivers to accept both addresses
// present. A sender uses only the SC address for its direction.
func (p RPDU) valid(receiving bool) bool {
	if len(p.UserData) > maxTPDU {
		return false
	}
	if p.Type != ErrorMO && p.Type != ErrorMT && (p.Cause != 0 || len(p.Diagnostic) != 0) {
		return false
	}
	if p.Type == DataMO || p.Type == DataMT {
		sc, other := p.Destination, p.Originator
		if p.Type == DataMT {
			sc, other = other, sc
		}
		return len(p.UserData) > 0 && validAddress(sc) && (len(other) == 0 || receiving)
	}
	if len(p.Originator)+len(p.Destination) != 0 {
		return false
	}
	switch p.Type {
	case AckMO, AckMT:
		return true
	case ErrorMO, ErrorMT:
		return p.Cause < 128 && len(p.Diagnostic) <= 1
	case SMMA:
		return len(p.UserData) == 0
	default:
		return false
	}
}

func appendLV(dst, v []byte) []byte {
	return append(append(dst, byte(len(v))), v...)
}

// MarshalBinary encodes a message for sending. For a received dual-address
// DATA frame, clear the non-SC address before sending in the given direction.
func (p RPDU) MarshalBinary() ([]byte, error) {
	if !p.valid(false) {
		return nil, ErrInvalid
	}
	// DATA uses three LVs. ERROR uses a cause LV. ACK and ERROR can
	// carry RP-User Data as a TLV (TS 24.011 §§7.3.1–4).
	n := 2 + len(p.UserData)
	data := p.Type == DataMO || p.Type == DataMT
	cause := p.Type == ErrorMO || p.Type == ErrorMT
	if data {
		n += 3 + len(p.Originator) + len(p.Destination)
	} else if len(p.UserData) > 0 {
		n += 2
	}
	if cause {
		n += 2 + len(p.Diagnostic)
	}
	b := make([]byte, 0, n)
	b = append(b, byte(p.Type), p.Reference)
	if data {
		b = appendLV(b, p.Originator)
		b = appendLV(b, p.Destination)
		return appendLV(b, p.UserData), nil
	}
	if cause {
		b = append(b, byte(1+len(p.Diagnostic)), p.Cause)
		b = append(b, p.Diagnostic...)
	}
	if len(p.UserData) > 0 {
		b = appendLV(append(b, userDataTag), p.UserData)
	}
	return b, nil
}

// UnmarshalBinary decodes a complete frame. It skips spare bits and unknown
// optional IEs, owns its slices and leaves the receiver unchanged on error.
func (p *RPDU) UnmarshalBinary(src []byte) error {
	if len(src) < 2 {
		return ErrInvalid
	}
	// Ignore spare bits on reception (TS 24.007 §11.1.4).
	q := RPDU{Type: Type(src[0] & 7), Reference: src[1]}
	src = src[2:]
	var ok bool
	limit := 0
	switch q.Type {
	case DataMO, DataMT:
		q.Originator, src, ok = l3.LV(src, maxAddress)
		if !ok {
			return ErrInvalid
		}
		q.Destination, src, ok = l3.LV(src, maxAddress)
		if !ok {
			return ErrInvalid
		}
		q.UserData, src, ok = l3.LV(src, maxTPDU)
		if !ok {
			return ErrInvalid
		}
	case ErrorMO, ErrorMT:
		v, rest, complete := l3.LV(src, 2)
		if !complete || len(v) == 0 {
			return ErrInvalid
		}
		q.Cause, q.Diagnostic, src = v[0], v[1:], rest
		limit = maxTPDU
	case AckMO, AckMT:
		limit = maxTPDU
	case SMMA:
	default:
		return ErrInvalid
	}
	v, ok := l3.Optional(src, userDataTag, limit)
	if !ok {
		return ErrInvalid
	}
	// TS 24.008 §8.7.1: an empty optional RP-User-Data element is treated as absent.
	if len(v) != 0 {
		q.UserData = v
	}
	if !q.valid(true) {
		return ErrInvalid
	}
	// Copy only the recognized fields and cap each slice to prevent
	// appends from overwriting the following field.
	buf := make([]byte, len(q.Originator)+len(q.Destination)+len(q.UserData)+len(q.Diagnostic))
	for _, field := range []*[]byte{&q.Originator, &q.Destination, &q.UserData, &q.Diagnostic} {
		n := copy(buf, *field)
		if n == 0 {
			*field = nil
		} else {
			*field = buf[:n:n]
			buf = buf[n:]
		}
	}
	*p = q
	return nil
}
