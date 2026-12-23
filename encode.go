// SPDX-License-Identifier: MIT

package sms

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"sync/atomic"

	"github.com/gomaja/go-sms/encoding/gsm7"
	"github.com/gomaja/go-sms/encoding/tpdu"
)

// Encode builds a set of TPDUs containing the message.
//
// It is the same as NewEncoder(options...).Encode(msg), except that the
// TPDUs are SMS-SUBMIT unless the options say otherwise.
//
// The TP-MR and concatenation references are drawn from the counters shared
// by all Encoders created without WithMR or WithConcatRef, as described for
// NewEncoder, so consecutive calls do not reuse a reference.
func Encode(msg []byte, options ...EncoderOption) ([]tpdu.TPDU, error) {
	pdus, _, err := EncodeReport(msg, options...)
	return pdus, err
}

// EncodeDiagnostics describes the selected alphabet and national language
// tables (zero for the defaults). Substitution offsets index the UTF-8 input.
// Substitutions is nil when the message was encoded losslessly.
type EncodeDiagnostics struct {
	Alphabet       tpdu.Alphabet
	LockingNLI     int
	SingleShiftNLI int
	Substitutions  []gsm7.Substitution
}

// EncodeReport encodes as Encode does and reports alphabet selection and
// any substitutions. The default TPDU is an SMS-SUBMIT.
func EncodeReport(msg []byte, options ...EncoderOption) ([]tpdu.TPDU, EncodeDiagnostics, error) {
	var e Encoder
	AsSubmit.ApplyEncoderOption(&e)
	for _, option := range options {
		option.ApplyEncoderOption(&e)
	}
	return e.encode(msg)
}

// The counters shared by the Encoders created without WithMR or
// WithConcatRef.
//
// The reference counter starts at a random value, so that the references of
// different runs of a program are unlikely to repeat. It covers the range of
// the 16-bit references, and so of the 8-bit ones. The value is not a secret,
// so a cryptographic source is not needed.
var (
	sharedMR        = &Counter{}
	sharedConcatRef = NewCounter(rand.IntN(1 << 16))
)

// Encoder builds SMS TPDUs from simple inputs such as the destination number
// and the message in a UTF8 form.
//
// An Encoder is safe for concurrent use by multiple goroutines, provided its
// fields are not changed once it is in use and its counters are themselves
// safe for concurrent use, as Counter is. A substitution function must
// also be safe for concurrent use.
//
// The zero value is an Encoder of SMS-DELIVER TPDUs, with the default
// options, that draws from the counters shared by Encoders, as NewEncoder
// describes.
type Encoder struct {
	// options for encoding UD
	eopts []tpdu.UDEncodeOption
	sub   func(rune) rune

	// options for segmentation
	sopts []tpdu.SegmentationOption

	// The template TPDU for encoding.
	pdu            tpdu.TPDU
	sharedTemplate bool // clone before an option can edit shared buffers

	err error

	// MsgCount provides the TP-MR of each SMS-SUBMIT and SMS-COMMAND TPDU
	// encoded. If nil, the TP-MR is drawn from the counter shared by
	// Encoders, as NewEncoder describes.
	MsgCount tpdu.Counter

	// ConcatRef provides the reference of each concatenated message encoded.
	// If nil, the reference is drawn from the counter shared by Encoders, as
	// NewEncoder describes.
	ConcatRef tpdu.Counter
}

// NewEncoder creates an Encoder.
//
// The Encoder draws the TP-MR of each SMS-SUBMIT and SMS-COMMAND TPDU from
// the counter given by WithMR, and the reference of each concatenated message
// from the counter given by WithConcatRef. Without them it draws from
// counters shared by all such Encoders, and by Encode, so that consecutive
// concatenated messages get different references, which 3GPP TS 23.040
// Section 9.2.3.24.1 requires to tell them apart, even when an Encoder is
// created for each message. The shared reference counter starts at a random
// value, so that different runs of a program, which each start their
// counters afresh, are unlikely to reuse a reference. The shared TP-MR
// counter starts at 0, so the first TP-MR is 1.
//
// An MS continues the TP-MR from the LastUsedTPMR held by its (U)SIM, as
// Section 9.2.3.6 requires, which WithMR(NewCounter(lastUsedTPMR)) provides.
// An application sending on behalf of several originators needs a TP-MR
// counter for each of them.
//
// Only the originator of an SMS-SUBMIT or SMS-COMMAND allocates a TP-MR
// (Section 9.2.3.6), so a TPDU of another type keeps the TP-MR of the
// template, and draws none, as tpdu.TPDU.Segment describes. That is the
// TP-MR of the SMS-SUBMIT or SMS-COMMAND an SMS-STATUS-REPORT reports on,
// which the template must hold, and the other types have no TP-MR.
func NewEncoder(options ...EncoderOption) *Encoder {
	e := Encoder{}
	for _, option := range options {
		option.ApplyEncoderOption(&e)
	}
	e.ownTemplate()
	e.defaultCounters()
	return &e
}

// An option can retain or supply mutable slices. Detach those at construction
// and before exposing them to a subsequent in-place template edit.
func (e *Encoder) ownTemplate() {
	if e.sharedTemplate {
		e.pdu = e.pdu.Clone()
		e.sharedTemplate = false
	}
}

func (e *Encoder) defaultCounters() {
	if e.MsgCount == nil {
		e.MsgCount = sharedMR
	}
	if e.ConcatRef == nil {
		e.ConcatRef = sharedConcatRef
	}
}

// Encode builds a set of TPDUs containing the message.
//
// The TPDUs are copies of the template, an SMS-DELIVER unless the options say
// otherwise, each carrying a segment of the message in its UD. A message that
// fits in one TPDU, including an empty message, results in one TPDU, and a
// longer one is split into concatenated segments, as for
// tpdu.TPDU.Segment, if the template is an SMS-SUBMIT or SMS-DELIVER, the
// types that carry a short message, which 3GPP TS 23.040 Section 9.2.3.24.1
// concatenates. A TPDU of another type, such as an SMS-COMMAND, is never
// split. The options apply to this call only.
//
// How the message is taken depends on the alphabet of the template:
//
//   - 8 bit, which the TP-CD of an SMS-COMMAND always is, whatever the DCS:
//     the message is octets, and is used as it is.
//   - UCS2: the message is octets already coded, which are used as they
//     are: those ucs2.Encode returns for strict UCS2, two octets for each
//     character, as 3GPP TS 23.038 Section 6.2.3 defines it, which cannot
//     code a character above U+FFFF, or those ucs2.EncodeUTF16 returns for
//     big-endian UTF-16, which codes each character above U+FFFF as a
//     surrogate pair of four octets, as handsets do.
//   - GSM 7 bit, which includes the reserved codings: the message is UTF-8,
//     which the Encoder codes in the GSM 7 bit default alphabet, or in the
//     national language tables that the charset options make available, or,
//     failing those, in UCS2, as ucs2.EncodeUTF16 codes it, so a character
//     above U+FFFF, such as an emoji, is a surrogate pair, and sets the
//     alphabet of the DCS to match. tpdu.ErrInvalidUTF8 is returned if the
//     message is not valid UTF-8, and ErrDcsConflict if the DCS cannot
//     indicate the alphabet.
//
// WithSubstitute and WithSubstituteFunc replace UTF-16 fallback with
// substitution in the default GSM7 tables. They return ErrSubstituteUnsupported
// for a template that takes already encoded octets.
//
// The Encoder does not compress, so ErrCompressedUserData is returned if the
// DCS of the template, or the DCS the Encoder would send, indicates compressed
// data, as defined in 3GPP TS 23.038 Section 4.
//
// When the Encoder chooses the alphabet, it also chooses the national language
// tables, so it replaces any National Language Single Shift or Locking Shift
// IE in the template UDH by those of the tables it chose, as defined in 3GPP
// TS 23.040 Sections 9.2.3.24.15 and 9.2.3.24.16. Toolkit security headers
// and the Reply Address appear only in the first segment. EMS and E-Mail
// Header IEs require segment-specific construction, so Encode accepts them
// only for single messages. Other IEs, such as port addressing, are repeated.
// A template must have no concatenation IE and any Command or Response
// Packet IE requires empty IE data and 8-bit coding. Replace ignored headers
// before splitting.
//
// The errors of tpdu.TPDU.Segment are returned too, and can be matched with
// errors.Is or errors.As: tpdu.ErrOddUCS2Length for a UCS2 message of odd length,
// tpdu.ErrOverlength if the template UDH leaves no room for the message, or
// if the message does not fit in the one TPDU of a template that is not
// split, tpdu.ErrTooManySegments if the message needs more than 255
// segments, and a tpdu.ErrUnsupportedSmsType if the template is of no TPDU
// type. No TPDU is returned with an error, and no counter is drawn from.
//
// The TPDUs returned share no mutable memory with the Encoder, its template
// or the message, so the caller may change them, and reuse the message.
func (e Encoder) Encode(msg []byte, options ...EncoderOption) ([]tpdu.TPDU, error) {
	pdus, _, err := e.EncodeReport(msg, options...)
	return pdus, err
}

// EncodeReport encodes as Encoder.Encode does and reports alphabet selection
// and any substitutions. On error it returns no TPDUs and zero diagnostics.
func (e Encoder) EncodeReport(msg []byte, options ...EncoderOption) ([]tpdu.TPDU, EncodeDiagnostics, error) {
	if len(options) != 0 {
		// The value receiver shares its slices with the reusable encoder.
		// Only an option editing the TPDU needs a private template.
		e.sharedTemplate = true
		e.eopts = slices.Clip(e.eopts)
		e.sopts = slices.Clip(e.sopts)
		for _, option := range options {
			option.ApplyEncoderOption(&e)
		}
	}
	return e.encode(msg)
}

func (e *Encoder) encode(msg []byte) ([]tpdu.TPDU, EncodeDiagnostics, error) {
	if e.err != nil {
		return nil, EncodeDiagnostics{}, e.err
	}
	e.defaultCounters()
	alpha := e.pdu.Alphabet()
	// Reject text before UTF-8 conversion or a substitution callback can
	// change a secured packet (3GPP TS 31.115 Section 4.1).
	if alpha != tpdu.Alpha8Bit {
		for _, ie := range e.pdu.UDH {
			if ie.ID == tpdu.IEICommandPacket || ie.ID == tpdu.IEIResponsePacket {
				return nil, EncodeDiagnostics{}, tpdu.NewEncodeError("udh", tpdu.ErrInvalid)
			}
		}
	}
	raw := alpha == tpdu.Alpha8Bit || alpha == tpdu.AlphaUCS2
	if raw && e.sub != nil {
		return nil, EncodeDiagnostics{}, ErrSubstituteUnsupported
	}
	if e.pdu.SmsType() != tpdu.SmsCommand && e.pdu.DCS.Compressed() {
		return nil, EncodeDiagnostics{}, ErrCompressedUserData
	}
	report := EncodeDiagnostics{Alphabet: alpha}
	if !raw {
		var err error
		msg, err = e.encodeText(msg, &report)
		if err != nil {
			return nil, EncodeDiagnostics{}, err
		}
	}
	// Segment validates the whole message before drawing either counter.
	opts := append(slices.Clip(e.sopts), tpdu.WithMR(e.MsgCount), tpdu.WithConcatRef(e.ConcatRef))
	pdus, err := e.pdu.Segment(msg, opts...)
	if err != nil {
		return nil, EncodeDiagnostics{}, err
	}
	// Segment owns the template fields and caps each disjoint UD at its
	// length. Only raw message data still belongs to the caller.
	if raw {
		for i := range pdus {
			pdus[i].UD = slices.Clone(pdus[i].UD)
		}
	}
	return pdus, report, nil
}

func (e *Encoder) encodeText(msg []byte, report *EncodeDiagnostics) ([]byte, error) {
	data, udh, alpha, subs, err := tpdu.EncodeUserDataReport(msg, e.sub, e.eopts...)
	if err != nil {
		return nil, err
	}
	dcs, err := e.pdu.DCS.WithAlphabet(alpha)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDcsConflict, err)
	}
	// A reserved coding is read as 0x00, but setting its alphabet
	// can make its compression bit count (3GPP TS 23.038 §4).
	if dcs.Compressed() {
		return nil, ErrCompressedUserData
	}
	if dcs != e.pdu.DCS {
		e.pdu.SetDCS(byte(dcs))
	}
	if h, changed := withNationalLanguage(e.pdu.UDH, udh); changed {
		e.pdu.SetUDH(h)
	}
	report.Alphabet, report.Substitutions = alpha, subs
	for _, ie := range udh {
		switch ie.ID {
		case tpdu.IEINationalLanguageLockingShift:
			report.LockingNLI = int(ie.Data[0])
		case tpdu.IEINationalLanguageSingleShift:
			report.SingleShiftNLI = int(ie.Data[0])
		}
	}
	return data, nil
}

// withNationalLanguage returns the template UDH with its national language
// IEs replaced by those in nl, and whether that changed it.
//
// The other IEs of the template, such as application port addressing, are
// kept in order, and the national language IEs follow them. The result is a
// new slice, so the template is not changed. If no IE remains then the
// result is nil, unless the template UDH was empty but not nil and had no IE
// to remove, as that is then unchanged.
func withNationalLanguage(udh, nl tpdu.UserDataHeader) (tpdu.UserDataHeader, bool) {
	if len(nl) == 0 {
		_, locking := udh.IE(tpdu.IEINationalLanguageLockingShift)
		_, shift := udh.IE(tpdu.IEINationalLanguageSingleShift)
		if !locking && !shift {
			return udh, false
		}
	}
	h := make(tpdu.UserDataHeader, 0, len(udh)+len(nl))
	for _, ie := range udh {
		if ie.ID != tpdu.IEINationalLanguageLockingShift &&
			ie.ID != tpdu.IEINationalLanguageSingleShift {
			h = append(h, ie)
		}
	}
	h = append(h, nl...)
	if len(h) == 0 {
		return nil, true
	}
	return h, true
}

// Counter is an implementation of the tpdu.Counter interface, which is safe
// for concurrent use.
//
// Its zero value has counted to 0, so its first Count returns 1.
// A Counter must not be copied after first use.
//
// It also provides a Read method on the current value for diagnostic purposes.
type Counter struct {
	c atomic.Int64
}

// NewCounter returns a Counter that has counted to last, so its first Count
// returns last+1.
//
// To continue the TP-MR of a (U)SIM, as 3GPP TS 23.040 Section 9.2.3.6
// requires, last is its LastUsedTPMR.
func NewCounter(last int) *Counter {
	c := &Counter{}
	c.c.Store(int64(last))
	return c
}

// Count increments and returns the counter.
func (c *Counter) Count() int {
	return int(c.c.Add(1))
}

// Read returns the value the counter has counted to, which is the value last
// returned by Count.
func (c *Counter) Read() int {
	return int(c.c.Load())
}
