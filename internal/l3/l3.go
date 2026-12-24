// SPDX-License-Identifier: MIT

// Package l3 reads the standard information elements used by SMS transport.
package l3

// LV consumes a type 4 IE after any tag. Check the full advertised length
// before ignoring extensions (TS 24.007 §§11.2.1.1.4, 11.4.2, TS 24.011 §9.1).
// The value borrows src. The caller must copy it before returning it.
func LV(src []byte, limit int) (value, rest []byte, ok bool) {
	if len(src) == 0 || int(src[0]) >= len(src) {
		return nil, nil, false
	}
	n := int(src[0])
	return src[1 : 1+min(n, limit)], src[1+n:], true
}

// Optional scans the non-imperative part for the first TLV with the given
// tag. Use zero limit to skip all IEs. For SMS, unknown high-bit tags take
// one octet and the others have one length octet (TS 24.007 §§11.2.4–5).
func Optional(src []byte, tag byte, limit int) (value []byte, ok bool) {
	for len(src) != 0 {
		id := src[0]
		src = src[1:]
		if id&0x80 != 0 {
			continue
		}
		v, rest, complete := LV(src, limit)
		if !complete {
			return nil, false
		}
		if limit != 0 && id == tag && value == nil {
			value = v
		}
		src = rest
	}
	return value, true
}
