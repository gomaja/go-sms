// SPDX-License-Identifier: MIT

package sms_test

import (
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gomaja/go-sms"
	"github.com/gomaja/go-sms/encoding/gsm7/charset"
	"github.com/gomaja/go-sms/encoding/tpdu"
)

func BenchmarkEncode(b *testing.B) {
	for _, tc := range []struct {
		name, text string
		opts       []sms.EncoderOption
	}{
		{"ShortGSM7", "hello", nil},
		{"MultipartGSM7", strings.Repeat("a", 300), nil},
		{"Turkish", "İstanbul", []sms.EncoderOption{sms.WithCharset(charset.Turkish)}},
		{"UTF16", "hello 😁", nil},
		{"AllCharsetsEarly", "😁" + strings.Repeat("a", 120), []sms.EncoderOption{sms.WithAllCharsets}},
		{"AllCharsetsLate", strings.Repeat("a", 120) + "😁", []sms.EncoderOption{sms.WithAllCharsets}},
		{"Substitute", "hello 😁", []sms.EncoderOption{sms.WithSubstitute('?')}},
	} {
		msg := []byte(tc.text)
		b.Run(tc.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if _, err := sms.Encode(msg, tc.opts...); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkDecode(b *testing.B)       { benchmarkDecode(b, false) }
func BenchmarkDecodeReport(b *testing.B) { benchmarkDecode(b, true) }

func benchmarkDecode(b *testing.B, report bool) {
	for _, tc := range []struct {
		name     string
		segments []*tpdu.TPDU
	}{
		{"ShortGSM7", []*tpdu.TPDU{{UD: []byte("hello")}}},
		{"MultipartGSM7", []*tpdu.TPDU{
			deliverSegment("123", 1, 2, 1, strings.Repeat("a", 153)),
			deliverSegment("123", 1, 2, 2, strings.Repeat("a", 147)),
		}},
		{"SplitUTF16", []*tpdu.TPDU{
			{DCS: tpdu.DcsUCS2Data, UD: []byte{0, 'a', 0xd8, 0x3d}},
			{DCS: tpdu.DcsUCS2Data, UD: []byte{0xde, 1, 0, 'b'}},
		}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				var err error
				if report {
					_, _, err = sms.DecodeReport(tc.segments)
				} else {
					_, err = sms.Decode(tc.segments)
				}
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkCollector(b *testing.B) {
	for _, n := range []int{1, 2, 3, 255} {
		parts := make([]*tpdu.TPDU, n)
		for i := range parts {
			parts[i] = deliverSegment("123", 1, byte(n), byte(i+1), "hello")
		}
		if n == 1 {
			parts[0].SetUDH(nil)
		}
		b.Run(fmt.Sprintf("%dPart", n), func(b *testing.B) {
			c := sms.NewCollector()
			defer c.Close()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				for _, p := range parts {
					if _, err := c.Collect(p); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
	b.Run("LimitEviction", func(b *testing.B) {
		c := sms.NewCollector(sms.WithReassemblyLimit(1))
		defer c.Close()
		parts := []*tpdu.TPDU{deliverSegment("123", 1, 2, 1, "a"), deliverSegment("123", 2, 2, 1, "b")}
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, err := c.Collect(parts[i%2]); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Parallel", func(b *testing.B) {
		c := sms.NewCollector(sms.WithReassemblyLimit(0))
		defer c.Close()
		var worker atomic.Uint64
		b.RunParallel(func(pb *testing.PB) {
			address := strconv.FormatUint(worker.Add(1), 10)
			first, second := deliverSegment(address, 1, 2, 1, "a"), deliverSegment(address, 1, 2, 2, "b")
			for pb.Next() {
				if _, err := c.Collect(first); err != nil {
					b.Error(err)
					return
				}
				if _, err := c.Collect(second); err != nil {
					b.Error(err)
					return
				}
			}
		})
	})

	c := sms.NewCollector()
	defer c.Close()
	for i := 0; i < 64; i++ {
		if _, err := c.Collect(deliverSegment("123", byte(i), 3, 1, "hello")); err != nil {
			b.Fatal(err)
		}
	}
	b.Run("Stats64", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			c.Stats()
		}
	})
	b.Run("Pipes64", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			c.Pipes()
		}
	})
}
