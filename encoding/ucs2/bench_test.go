// SPDX-License-Identifier: MIT

package ucs2_test

import (
	"strings"
	"testing"

	"github.com/gomaja/go-sms/encoding/ucs2"
)

func BenchmarkUCS2(b *testing.B) {
	for _, tc := range []struct{ name, text string }{
		{"BMP", strings.Repeat("世好", 35)},
		{"Emoji", strings.Repeat("😀", 35)},
	} {
		src := []rune(tc.text)
		encoded, err := ucs2.EncodeUTF16(src)
		if err != nil {
			b.Fatal(err)
		}
		// Strict UCS2 rejects supplementary characters at the first emoji.
		if tc.name == "BMP" {
			b.Run("Encode/BMP", func(b *testing.B) {
				for i := 0; i < b.N; i++ {
					if _, err := ucs2.Encode(src); err != nil {
						b.Fatal(err)
					}
				}
			})
		} else {
			b.Run("Encode/RejectEmoji", func(b *testing.B) {
				for i := 0; i < b.N; i++ {
					if _, err := ucs2.Encode(src); err == nil {
						b.Fatal("accepted emoji")
					}
				}
			})
		}
		b.Run("EncodeUTF16/"+tc.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if _, err := ucs2.EncodeUTF16(src); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("Decode/"+tc.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if _, err := ucs2.Decode(encoded); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
