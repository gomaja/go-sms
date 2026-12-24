// SPDX-License-Identifier: MIT

// Package septet provides the SMS packing primitive shared by GSM7 and TPDU.
package septet

// Append packs validated septets after zero to six fill bits, with zero
// padding in the final octet (TS 23.038 §6.1.2.1.1). For a header without
// a message the fill bits alone still occupy one octet (TS 23.040 §9.2.3.24).
func Append(p, u []byte, fillBits int) []byte {
	var r, s byte
	rbits := uint(fillBits)
	for _, s = range u {
		if rbits == 0 {
			// no residual bits so not enough for a full octet
			r = s
			rbits = 7
			continue
		}
		r = (r | s<<rbits) & 0xff
		p = append(p, r)
		r = s >> (8 - rbits)
		rbits--
	}
	if rbits != 0 {
		p = append(p, r)
	}
	return p
}
