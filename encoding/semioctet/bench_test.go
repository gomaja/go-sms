// SPDX-License-Identifier: MIT

package semioctet_test

import (
	"strconv"
	"testing"

	"github.com/gomaja/go-sms/encoding/semioctet"
)

func BenchmarkSemiOctet(b *testing.B) {
	for _, n := range []int{5, 15, 20} {
		src := []byte("12345678901234567890"[:n])
		encoded, err := semioctet.Encode(src)
		if err != nil {
			b.Fatal(err)
		}
		size := strconv.Itoa(n)
		b.Run("Encode/"+size, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if _, err := semioctet.Encode(src); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("AppendEncode/"+size, func(b *testing.B) {
			dst := make([]byte, 0, len(encoded))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := semioctet.AppendEncode(dst, src); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("Decode/"+size, func(b *testing.B) {
			dst := make([]byte, n)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, _, err := semioctet.Decode(dst, encoded); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
