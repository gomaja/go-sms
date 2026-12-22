// SPDX-License-Identifier: MIT

package tpdu

import (
	"fmt"
	"log/slog"
	"strings"
)

// Summary contains only TPDU metadata, excluding addresses, references,
// message contents and information element values. UDLength is the length
// of UD (unpacked septets for GSM7, octets otherwise). HeaderBytes includes
// the length octet when a header is present.
type Summary struct {
	Type        SmsType
	DCS         DCS
	UDLength    int
	HeaderBytes int
	IECount     int
	Segmented   bool
	Sequence    int
	Total       int
}

// Summary describes the TPDU without retaining any of its data buffers.
// Sequence and Total are zero in the absence of a valid concatenation IE.
func (t TPDU) Summary() Summary {
	s := Summary{Type: t.SmsType(), DCS: t.DCS, UDLength: len(t.UD), IECount: len(t.UDH)}
	if t.UDH != nil {
		s.HeaderBytes = 1 + t.UDHL()
	}
	if ci, ok := t.ConcatInfo(); ok {
		s.Segmented = ci.Total > 1
		s.Sequence, s.Total = ci.Seqno, ci.Total
	}
	return s
}

// String formats the redacted metadata on one line.
func (s Summary) String() string {
	return fmt.Sprintf("%s dcs=0x%02x ud_length=%d header_bytes=%d ie_count=%d segmented=%t sequence=%d total=%d",
		s.Type, byte(s.DCS), s.UDLength, s.HeaderBytes, s.IECount, s.Segmented, s.Sequence, s.Total)
}

// LogValue groups the redacted metadata for structured logging.
func (s Summary) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("type", s.Type.String()),
		slog.Int("dcs", int(s.DCS)),
		slog.Int("ud_length", s.UDLength),
		slog.Int("header_bytes", s.HeaderBytes),
		slog.Int("ie_count", s.IECount),
		slog.Bool("segmented", s.Segmented),
		slog.Int("sequence", s.Sequence),
		slog.Int("total", s.Total),
	)
}

// String formats the concatenation reference, its width and segment position.
func (ci ConcatInfo) String() string {
	bits := 8
	if ci.Ref16Bit {
		bits = 16
	}
	return fmt.Sprintf("ref=%d (%d-bit) %d/%d", ci.Ref, bits, ci.Seqno, ci.Total)
}

// String shows the raw first octet and direction-independent flag values.
func (fo FirstOctet) String() string {
	return fmt.Sprintf("0x%02x MTI=%d UDHI=%t", byte(fo), fo.MTI(), fo.UDHI())
}

// String describes the location, disposition and cause reported by Inspect.
func (d Departure) String() string {
	if e, ok := d.Err.(DecodeError); ok {
		return fmt.Sprintf("field=%s offset=%d rejected=%t err=%v", e.Field, e.Offset, d.Rejected, e.Err)
	}
	return fmt.Sprintf("rejected=%t err=%T", d.Rejected, d.Err)
}

// Summary lists only the IDs and data lengths of the information elements.
func (udh UserDataHeader) Summary() string {
	var b strings.Builder
	b.WriteByte('[')
	for i, ie := range udh {
		if i != 0 {
			b.WriteByte(' ')
		}
		fmt.Fprintf(&b, "0x%02x(%d)", ie.ID, len(ie.Data))
	}
	b.WriteByte(']')
	return b.String()
}
