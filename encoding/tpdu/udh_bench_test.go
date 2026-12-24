// SPDX-License-Identifier: MIT

package tpdu_test

import (
	"testing"

	"github.com/gomaja/go-sms/encoding/tpdu"
)

func BenchmarkUDH(b *testing.B) {
	for _, tc := range []struct {
		name   string
		header tpdu.UserDataHeader
	}{
		{"Concat", tpdu.UserDataHeader{{ID: 0, Data: []byte{42, 3, 1}}}},
		{"OTA", tpdu.UserDataHeader{{ID: 8, Data: []byte{1, 2, 3, 1}}, {ID: 5, Data: []byte{1, 2, 3, 4}}, {ID: 0x70}}},
	} {
		wire, err := tc.header.MarshalBinary()
		if err != nil {
			b.Fatal(err)
		}
		b.Run("Marshal/"+tc.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if _, err := tc.header.MarshalBinary(); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("Unmarshal/"+tc.name, func(b *testing.B) {
			var h tpdu.UserDataHeader
			for i := 0; i < b.N; i++ {
				if _, err := h.UnmarshalBinary(wire); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
