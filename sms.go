// SPDX-License-Identifier: MIT

// Package sms provides encoders and decoders for SMS PDUs.
package sms

import (
	"encoding/binary"
	"slices"
	"unicode/utf8"

	"github.com/gomaja/go-sms/encoding/gsm7"
	"github.com/gomaja/go-sms/encoding/tpdu"
	"github.com/gomaja/go-sms/encoding/ucs2"
)

// DecodeConfig contains configuration option for Decode.
type DecodeConfig struct {
	dopts []tpdu.UDDecodeOption
}

// Decode returns the message contained in a set of TPDUs. Text is decoded
// as UTF-8. Binary (Alpha8Bit) and SMS-COMMAND data are returned as raw octets.
//
// For concatenated messages the segments are assumed to be the component
// TPDUs, in order. This is the case for segments returned by the Collector,
// and can be tested using IsCompleteMessage.
//
// A nil segment, as the Collector gives for a segment that was not received,
// cannot be decoded, so ErrMissingSegment is returned.
//
// Without a charset option every character set is available, as with
// WithAllCharsets. The charset options instead apply in order, starting from
// the default character set alone, so WithCharset(charset.Turkish) leaves the
// Turkish tables as the only national language tables available.
//
// A UTF-16 surrogate pair split between UCS2 segments is decoded as one
// character, skipping any intervening empty UCS2 segments. An unpaired
// surrogate decodes as U+FFFD, including a high surrogate at the end of the
// message or before a segment in another alphabet.
func Decode(segments []*tpdu.TPDU, options ...DecodeOption) ([]byte, error) {
	msg, _, err := decode(segments, options, false)
	return msg, err
}

// SegmentDecodeReport lists replacements in one segment. Segment is one-based.
// Offsets index the original UD, in unpacked septets for GSM7 or bytes for UCS2.
type SegmentDecodeReport struct {
	Segment int
	GSM7    []gsm7.Replacement
	UCS2    []ucs2.Replacement
}

// SplitSurrogate locates both units of a UTF-16 pair spanning segments.
// Segments are one-based and byte offsets in the original UDs are zero-based.
type SplitSurrogate struct {
	HighSegment int
	HighOffset  int
	LowSegment  int
	LowOffset   int
}

// DecodeDiagnostics lists segments with replacements and pairs split across
// segments, in message order. Each list is nil when there are no such events.
type DecodeDiagnostics struct {
	Segments        []SegmentDecodeReport
	SplitSurrogates []SplitSurrogate
}

// DecodeReport decodes a message as Decode does and reports replacements and
// split pairs. Empty UCS2 segments preserve a pending high surrogate. On a
// decoding error the message is nil and diagnostics cover the decoded prefix.
func DecodeReport(segments []*tpdu.TPDU, options ...DecodeOption) ([]byte, DecodeDiagnostics, error) {
	return decode(segments, options, true)
}

// A trailing high surrogate can be resolved only after the rest of its
// segment has already been reported.
func (d *DecodeDiagnostics) unpaired(segment, offset int, unit uint16) {
	n := len(d.Segments)
	if n == 0 || d.Segments[n-1].Segment != segment {
		d.Segments = append(d.Segments, SegmentDecodeReport{Segment: segment})
	}
	r := &d.Segments[len(d.Segments)-1]
	r.UCS2 = append(r.UCS2, ucs2.Replacement{Offset: offset, Unit: unit})
}

func decodeOptions(options []DecodeOption) []tpdu.UDDecodeOption {
	var cfg DecodeConfig
	for _, option := range options {
		option.ApplyDecodeOption(&cfg)
	}
	return cfg.dopts
}

func decode(segments []*tpdu.TPDU, options []DecodeOption, collectReport bool) ([]byte, DecodeDiagnostics, error) {
	var report DecodeDiagnostics
	var dopts []tpdu.UDDecodeOption
	if len(options) != 0 {
		dopts = decodeOptions(options)
	}
	if len(dopts) == 0 {
		dopts = []tpdu.UDDecodeOption{tpdu.WithAllCharsets}
	}
	n := 0
	for _, s := range segments {
		if s == nil {
			return nil, report, ErrMissingSegment
		}
		// An SMS-COMMAND has no TP-DCS, so its TP-CD is never compressed.
		if s.SmsType() != tpdu.SmsCommand && s.DCS.Compressed() {
			return nil, report, ErrCompressedUserData
		}
		n += len(s.UD)
	}
	var m []byte
	if len(segments) != 1 || n == 0 || segments[0].Alphabet() != tpdu.Alpha7Bit {
		m = make([]byte, 0, n)
	}
	// A high surrogate at the end of one UD can pair only with the first
	// unit of the next nonempty UCS2 UD (RFC 2781 §2.2).
	var dangling ucs2.ErrDanglingSurrogate
	var danglingSeg, danglingOff int
	var danglingUnit uint16
	for i, s := range segments {
		segIdx := i + 1
		a, ud := s.Alphabet(), s.UD
		if dangling != nil {
			if a == tpdu.AlphaUCS2 {
				if len(ud) == 0 {
					continue
				}
				ud = append(tpdu.UserData(dangling), ud...)
			} else {
				m = utf8.AppendRune(m, utf8.RuneError)
				if collectReport {
					report.unpaired(danglingSeg, danglingOff, danglingUnit)
				}
				dangling = nil
			}
		}
		if a == tpdu.Alpha8Bit {
			// Copy binary payloads directly into the final buffer.
			m = append(m, ud...)
			continue
		}
		var d []byte
		var err error
		if collectReport {
			r := SegmentDecodeReport{Segment: segIdx}
			d, r.GSM7, r.UCS2, err = tpdu.DecodeUserDataReport(ud, s.UDH, a, dopts...)
			if dangling != nil {
				// A replacement at offset zero belongs to the prepended
				// unit. Otherwise the decoder consumed it as part of a pair.
				if len(r.UCS2) > 0 && r.UCS2[0].Offset == 0 {
					report.unpaired(danglingSeg, danglingOff, danglingUnit)
					r.UCS2 = r.UCS2[1:]
				} else {
					report.SplitSurrogates = append(report.SplitSurrogates, SplitSurrogate{
						HighSegment: danglingSeg, HighOffset: danglingOff, LowSegment: segIdx, LowOffset: 0,
					})
				}
				for j := range r.UCS2 {
					r.UCS2[j].Offset -= 2
				}
			}
			if len(r.GSM7)+len(r.UCS2) > 0 {
				report.Segments = append(report.Segments, r)
			}
		} else {
			d, err = tpdu.DecodeUserData(ud, s.UDH, a, dopts...)
		}
		dangling, _ = err.(ucs2.ErrDanglingSurrogate)
		if err != nil && dangling == nil {
			return nil, report, err
		}
		if collectReport && dangling != nil {
			danglingSeg, danglingOff = segIdx, len(s.UD)-2
			danglingUnit = binary.BigEndian.Uint16(dangling)
		}
		if m == nil {
			m = d // single nonempty GSM7 segment, already independently decoded
		} else {
			m = append(m, d...)
		}
	}
	if dangling != nil {
		m = utf8.AppendRune(m, utf8.RuneError)
		if collectReport {
			report.unpaired(danglingSeg, danglingOff, danglingUnit)
		}
	}
	return m, report, nil
}

// IsCompleteMessage confirms that the TPDUs contain all the segments required
// to reassemble a complete message and are in the correct order.
//
// It returns false if any segment is nil, or if the segments differ in type
// or address, including application ports. The reference number identifies
// a message "together with the originating address and Service Centre
// address" (3GPP TS 23.040 Section 9.2.3.24.1).
// The address compared is the one the TPDU type has, namely the
// TP-OA of an SMS-DELIVER and the TP-DA of an SMS-SUBMIT. For an SMS-SUBMIT
// the originator is not in the TPDU, so the caller must ensure the segments
// come from one originator, as the Collector does with WithOriginator.
func IsCompleteMessage(segments []*tpdu.TPDU) bool {
	if len(segments) == 0 || slices.Contains(segments, nil) {
		return false
	}
	base, ok := segments[0].ConcatInfo()
	if !ok {
		return len(segments) == 1
	}
	if base.Total != len(segments) {
		return false
	}
	first := segments[0]
	// TS 23.040 §§9.2.3.24.3 and 9.2.3.24.4 require the same application
	// port addressing IE on every segment, including the first.
	ports, _ := first.UDH.PortAddress()
	for i, s := range segments {
		if got, _ := s.UDH.PortAddress(); got != ports {
			return false
		}
		if s.SmsType() != first.SmsType() || peer(s) != peer(first) {
			return false
		}
		ci, ok := s.ConcatInfo()
		if !ok {
			return false
		}
		if ci.Total != base.Total {
			return false
		}
		if ci.Ref != base.Ref || ci.Ref16Bit != base.Ref16Bit {
			return false
		}
		if ci.Seqno != i+1 {
			return false
		}
	}
	return true
}

// UnmarshalConfig contains configuration options for Unmarshal.
type UnmarshalConfig struct {
	dirn tpdu.Direction
	rp   tpdu.RPMessage
}

// Unmarshal converts a binary SMS TPDU into the corresponding TPDU object.
//
// The TPDU is assumed to be MT, and a report to be carried by an RP-ACK,
// unless the options say otherwise.
func Unmarshal(src []byte, options ...UnmarshalOption) (*tpdu.TPDU, error) {
	cfg := UnmarshalConfig{}
	for _, option := range options {
		option.ApplyUnmarshalOption(&cfg)
	}
	t := tpdu.TPDU{Direction: cfg.dirn, RPMessage: cfg.rp}
	err := t.UnmarshalBinary(src)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// peer returns the address that identifies the other party of a TPDU of the
// type it has: the TP-OA of an SMS-DELIVER, the TP-RA of an
// SMS-STATUS-REPORT, the TP-DA of an SMS-SUBMIT or SMS-COMMAND, and none for
// the reports, which have no address (3GPP TS 23.040 Section 9.2.2).
func peer(t *tpdu.TPDU) tpdu.Address {
	switch t.SmsType() {
	case tpdu.SmsDeliver:
		return t.OA
	case tpdu.SmsStatusReport:
		return t.RA
	case tpdu.SmsSubmit, tpdu.SmsCommand:
		return t.DA
	default:
		return tpdu.Address{}
	}
}
