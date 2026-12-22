// SPDX-License-Identifier: MIT

// Package semioctet provides conversions to and from semioctet format.
package semioctet

import (
	"errors"
	"fmt"
	"slices"
)

// Mapping from half-octet value to UTF-8 digit.
// The trailing 'F' is never returned but is provided to detect fill.
const decodeDigits = "0123456789*#abcF"

// Decode converts a semi-octet encoded field into the corresponding array of
// UTF-8 digits, as per 3GPP TS 23.040 Section 9.1.2.3
//
// Conversion is terminated by the length of the src or dst.
// The length of the dst indicates the maximum number of digits to return.
// The return values are the decoded field (a slice of dst), the number of
// bytes read from src, and any error detected during the conversion.
func Decode(dst, src []byte) ([]byte, int, error) {
	wi := 0
	ri := 0
	for wi < len(dst) && ri < len(src) {
		d := decodeDigits[src[ri]&0x0f]
		if d != 'F' {
			dst[wi] = d
			wi++
		}
		d = decodeDigits[src[ri]>>4]
		ri++
		if wi == len(dst) && d != 'F' {
			return nil, ri, ErrMissingFill
		}
		if d == 'F' {
			continue
		}
		dst[wi] = d
		wi++
	}
	return dst[:wi], ri, nil
}

const invalidDigit = 0xff

// Build the read-only inverse once, excluding the fill nibble.
var encodeDigits = func() [256]byte {
	var digits [256]byte
	for i := range digits {
		digits[i] = invalidDigit
	}
	for i := 0; i < 15; i++ {
		digits[decodeDigits[i]] = byte(i)
	}
	return digits
}()

// Encode converts digits into semi-octets (3GPP TS 23.040 §9.1.2.3).
func Encode(src []byte) ([]byte, error) {
	if len(src) == 0 {
		return src[:0:0], nil
	}
	return AppendEncode(nil, src)
}

// AppendEncode appends the semi-octet representation of src to dst.
// An invalid digit leaves dst and its spare capacity unchanged.
// The appended region must not overlap src.
func AppendEncode(dst, src []byte) ([]byte, error) {
	for _, d := range src {
		if encodeDigits[d] == invalidDigit {
			return dst, ErrInvalidDigit(d)
		}
	}
	dst = slices.Grow(dst, len(src)/2+len(src)%2)
	for len(src) >= 2 {
		dst = append(dst, encodeDigits[src[0]]|encodeDigits[src[1]]<<4)
		src = src[2:]
	}
	if len(src) != 0 {
		dst = append(dst, encodeDigits[src[0]]|0xf0)
	}
	return dst, nil
}

// ErrInvalidDigit indicates that the digit can not be encoded into semioctet
// format.
type ErrInvalidDigit byte

func (e ErrInvalidDigit) Error() string {
	return fmt.Sprintf("semioctet: invalid digit: '%c' - 0x%x", byte(e), int(e))
}

var (
	// ErrMissingFill indicates the final src octet does not contain the
	// expected fill character 'F'.
	ErrMissingFill = errors.New("semioctet: last src octet missing expected fill")
)
