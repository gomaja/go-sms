// SPDX-License-Identifier: MIT

package gsm7_test

import (
	"strings"
	"testing"

	"github.com/gomaja/go-sms/encoding/gsm7"
	"github.com/gomaja/go-sms/encoding/gsm7/charset"
)

func BenchmarkGSM7(b *testing.B) {
	for _, tc := range []struct {
		name, text string
		nli        int
	}{
		{"ASCII160", strings.Repeat("A", 160), charset.Default},
		{"Extensions", strings.Repeat("^{}[]~|€", 10), charset.Default},
		{"Turkish", strings.Repeat("ĞğİışŞçü", 20), charset.Turkish},
	} {
		src := []byte(tc.text)
		var enc []gsm7.EncoderOption
		var dec []gsm7.DecoderOption
		if tc.nli != charset.Default {
			enc = []gsm7.EncoderOption{gsm7.WithCharset(tc.nli), gsm7.WithExtCharset(tc.nli)}
			dec = []gsm7.DecoderOption{gsm7.WithCharset(tc.nli), gsm7.WithExtCharset(tc.nli)}
		}
		septets, err := gsm7.Encode(src, enc...)
		if err != nil || len(septets) != 160 {
			b.Fatalf("encoding %s: %d septets, %v", tc.name, len(septets), err)
		}
		packed, err := gsm7.Pack7Bit(septets, 0)
		if err != nil {
			b.Fatal(err)
		}
		b.Run("Encode/"+tc.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if _, err := gsm7.Encode(src, enc...); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("Decode/"+tc.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if _, err := gsm7.Decode(septets, dec...); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("Pack7Bit/"+tc.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if _, err := gsm7.Pack7Bit(septets, 0); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("Unpack7Bit/"+tc.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				gsm7.Unpack7Bit(packed, 0)
			}
		})
	}
}
