// Use of this source code is governed by an MIT-style
// license that can be found in the LICENSE file.

package tpdu

import (
	"errors"
	"fmt"
	"io"
)

// A Departure is a place where a received TPDU departs from 3GPP TS 23.040,
// as found by TPDU.Inspect.
type Departure struct {
	// Err is a DecodeError with the field path and octet offset, wrapping
	// the cause in the same form as errors returned by UnmarshalBinary.
	Err error
	// Rejected reports that UnmarshalBinary rejects this departure.
	// Otherwise decoding follows a rule for receiving entities, such as
	// ignoring a malformed header or taking a non-integer SCTS digit as 0.
	Rejected bool
}

// DecodeError contains the details of an error detected while decoding a TPDU.
//
// The Err it wraps can be matched with errors.Is and errors.As.
type DecodeError struct {
	Field  string
	Offset int
	Err    error
}

// NewDecodeError creates a DecodeError which identifies the field being
// decoded, and the offset into the byte array where the field starts.
//
// If the provided error is a nested DecodeError then the offset is updated to
// provide the offset from the beginning of the enclosing field, and the field
// names are combined in outer.inner format.
//
// An io.EOF or io.ErrUnexpectedEOF is replaced by ErrUnderflow.
func NewDecodeError(f string, o int, e error) DecodeError {
	if s, ok := e.(DecodeError); ok {
		s.Field = fmt.Sprintf("%s.%s", f, s.Field)
		s.Offset = s.Offset + o
		return s
	}
	if errors.Is(e, io.EOF) || errors.Is(e, io.ErrUnexpectedEOF) {
		e = ErrUnderflow
	}
	return DecodeError{f, o, e}
}

func (e DecodeError) Error() string {
	return fmt.Sprintf("tpdu: error decoding %s at octet %d: %v", e.Field, e.Offset, e.Err)
}

// Unwrap returns the error that caused the DecodeError.
func (e DecodeError) Unwrap() error {
	return e.Err
}

// EncodeError contains the details of an error detected while encoding a
// TPDU.
//
// The Err it wraps can be matched with errors.Is and errors.As.
type EncodeError struct {
	Field string
	Err   error
}

// NewEncodeError creates an EncodeError which identifies the field being
// encoded.
//
// If the provided error is a nested EncodeError then the field names are
// combined in outer.inner format rather than wrapping it.
func NewEncodeError(f string, e error) EncodeError {
	if s, ok := e.(EncodeError); ok {
		s.Field = fmt.Sprintf("%s.%s", f, s.Field)
		return s
	}
	return EncodeError{f, e}
}

func (e EncodeError) Error() string {
	return fmt.Sprintf("tpdu: error encoding %s: %v", e.Field, e.Err)
}

// Unwrap returns the error that caused the EncodeError.
func (e EncodeError) Unwrap() error {
	return e.Err
}

// ErrUnsupportedSmsType indicates the type of TPDU being decoded is not
// supported by the decoder.
type ErrUnsupportedSmsType byte

func (e ErrUnsupportedSmsType) Error() string {
	return fmt.Sprintf("unsupported SMS type: 0x%x", uint(e))
}

var (
	// ErrNonDecimal indicates a non-integer timestamp digit taken as zero
	// under 3GPP TS 23.040 Section 9.2.3.11.
	ErrNonDecimal = errors.New("non-decimal digit")

	// ErrReserved indicates reserved bits or a reserved TP-MTI accepted by
	// a receiver under 3GPP TS 23.040 Sections 9.2.3.1 and 9.2.3.27.
	ErrReserved = errors.New("reserved")

	// ErrInvalid indicates the value of a field provided to an encoder is not valid.
	ErrInvalid = errors.New("invalid")

	// ErrOddUCS2Length indicates the length of a binary array containing UCS2
	// characters has an uneven length, and so has split a UCS2 character.
	ErrOddUCS2Length = errors.New("odd UCS2 length")

	// ErrOverlength indicates the binary provided contains more bytes than
	// expected by the TPDU decoder, or a field provided to an encoder is
	// longer than it can encode.
	ErrOverlength = errors.New("overlength")

	// ErrMissing indicates a field required to marshal an object is missing.
	ErrMissing = errors.New("missing")

	// ErrNonZero indicates a field which is expected to be zeroed, but contains
	// non-zero data.
	ErrNonZero = errors.New("non-zero fill")

	// ErrUnderflow indicates the binary provided does not contain
	// sufficient bytes to correctly decode the TPDU.
	ErrUnderflow = errors.New("underflow")

	// ErrPresegmentedHeader indicates a template already has a concatenation IE.
	ErrPresegmentedHeader = errors.New("template contains a concatenation element")

	// ErrSegmentSpecificHeader indicates an IE that cannot be repeated unchanged.
	ErrSegmentSpecificHeader = errors.New("header requires segment-specific construction")

	// ErrIgnoredHeader indicates a raw header that must be replaced with SetUDH.
	ErrIgnoredHeader = errors.New("ignored header must be replaced before segmentation")

	// ErrTooManySegments indicates a message is too long to be carried in
	// the 255 segments of a concatenated message.
	ErrTooManySegments = errors.New("more than 255 segments")
)
