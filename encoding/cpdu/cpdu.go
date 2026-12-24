// SPDX-License-Identifier: MIT

// Package cpdu encodes and decodes the connection protocol messages of
// 3GPP TS 24.011 §§7.2 and 8.1. Transaction state belongs to the caller.
package cpdu

import (
	"bytes"
	"errors"

	"github.com/gomaja/go-sms/internal/l3"
)

// Type identifies a CP message (TS 24.011 §8.1.3, table 8.1).
type Type byte

const (
	Data  Type = 0x01
	Ack   Type = 0x04
	Error Type = 0x10
)

// ErrInvalid indicates invalid CP framing or inconsistent fields.
var ErrInvalid = errors.New("cpdu: invalid message")

// CPDU is one CP message. TI is the three-bit transaction value. Reply
// indicates that the peer allocated the transaction. UserData contains an
// opaque RPDU for CP-DATA. Only CP-ERROR carries a seven-bit cause.
type CPDU struct {
	TI       byte
	Reply    bool
	Type     Type
	UserData []byte
	Cause    byte
}

// TS 24.007 §§11.2.3.1.1 and 11.2.3.1.3, TS 24.011 §§8.1.2 and 9.2.2.
// The extended TI escape (111) is unavailable for SMS.
const smsPD = 9

// TS 24.011 §8.1.4.1. Even RP-SMMA contains an MTI and reference (§7.3.2).
const maxRPDU = 248

// MarshalBinary encodes a CP message with its protocol discriminator.
func (p CPDU) MarshalBinary() ([]byte, error) {
	if p.TI >= 7 || p.Type != Error && p.Cause != 0 || p.Type != Data && len(p.UserData) != 0 {
		return nil, ErrInvalid
	}
	first := p.TI<<4 | smsPD
	if p.Reply {
		first |= 0x80
	}
	switch p.Type {
	case Data:
		if len(p.UserData) < 2 || len(p.UserData) > maxRPDU {
			return nil, ErrInvalid
		}
		b := make([]byte, 0, 3+len(p.UserData))
		b = append(b, first, byte(Data), byte(len(p.UserData)))
		return append(b, p.UserData...), nil
	case Ack:
		return []byte{first, byte(Ack)}, nil
	case Error:
		if p.Cause > 127 {
			return nil, ErrInvalid
		}
		return []byte{first, byte(Error), p.Cause}, nil
	default:
		return nil, ErrInvalid
	}
}

// UnmarshalBinary decodes one complete message. It copies user data, skips
// unknown optional IEs and leaves the receiver unchanged on error.
func (p *CPDU) UnmarshalBinary(src []byte) error {
	if len(src) < 2 || src[0]&15 != smsPD || src[0]&0x70 == 0x70 {
		return ErrInvalid
	}
	q := CPDU{TI: src[0] >> 4 & 7, Reply: src[0]&0x80 != 0, Type: Type(src[1])}
	src = src[2:]
	switch q.Type {
	case Data:
		v, rest, ok := l3.LV(src, maxRPDU)
		if !ok || len(v) < 2 {
			return ErrInvalid
		}
		q.UserData, src = v, rest
	case Ack:
	case Error:
		if len(src) == 0 || src[0] > 127 {
			return ErrInvalid
		}
		q.Cause, src = src[0], src[1:]
	default:
		return ErrInvalid
	}
	if _, ok := l3.Optional(src, 0, 0); !ok {
		return ErrInvalid
	}
	q.UserData = bytes.Clone(q.UserData)
	*p = q
	return nil
}

// EffectiveCause maps unknown CP-ERROR causes to protocol error, unspecified
// (TS 24.011 §8.1.4.2, table 8.2). The raw Cause remains available.
func (p CPDU) EffectiveCause() byte {
	if p.Type != Error {
		return 0
	}
	switch p.Cause {
	case 17, 22, 81, 95, 96, 97, 98, 99, 111:
		return p.Cause
	default:
		return 111
	}
}
