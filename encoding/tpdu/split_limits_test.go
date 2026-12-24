// SPDX-License-Identifier: MIT

package tpdu_test

import (
	"bytes"
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/gomaja/go-sms/encoding/gsm7"
	"github.com/gomaja/go-sms/encoding/tpdu"
	"github.com/stretchr/testify/require"
)

func TestSplitUserDataWithLimits(t *testing.T) {
	const (
		gsm  = tpdu.Alpha7Bit
		raw  = tpdu.Alpha8Bit
		ucs  = tpdu.AlphaUCS2
		a    = "\x00A"
		high = "\xdb\xff"
		low  = "\xdc\x00"
		pair = high + low
	)
	tooSmall := tpdu.NewEncodeError("sm", tpdu.ErrOverlength)
	for _, tc := range []struct {
		name        string
		alpha       tpdu.Alphabet
		msg         string
		first, next int
		want        []string
		err         error
	}{
		{"small first", gsm, "A\x1be", 1, 2, []string{"A", "\x1be"}, nil},
		{"small next", gsm, "\x1beA", 2, 1, []string{"\x1be", "A"}, nil},
		{"unused next", gsm, "\x1be", 2, 1, []string{"\x1be"}, nil},
		{"first escape", gsm, "\x1beA", 1, 3, nil, tooSmall},
		{"later escape", gsm, "AB\x1be", 1, 1, nil, tooSmall},
		{"final escape", gsm, "AB\x1b", 2, 1, []string{"AB", "\x1b"}, nil},
		{"absolute offset", gsm, "ABCD\x80", 1, 2, nil, tpdu.NewEncodeError("sm", gsm7.ErrInvalidSeptet{Offset: 4, Septet: 0x80})},
		{"validation first", gsm, "\x1beAB\xff", 1, 2, nil, tpdu.NewEncodeError("sm", gsm7.ErrInvalidSeptet{Offset: 4, Septet: 0xff})},
		{"raw", raw, "\xff\x1beA", 2, 2, []string{"\xff\x1b", "eA"}, nil},
		{"huge first", raw, "ABC", math.MaxInt, 1, []string{"ABC"}, nil},
		{"huge next", raw, "ABC", 1, math.MaxInt, []string{"A", "BC"}, nil},
		{"odd length", ucs, a + a + "B", 2, 1, nil, tpdu.NewEncodeError("sm", tpdu.ErrOddUCS2Length)},
		{"unit too big", ucs, a, 1, 5, nil, tooSmall},
		{"later unit too big", ucs, a + a, 3, 1, nil, tooSmall},
		{"unused odd next", ucs, pair, 5, 1, []string{pair}, nil},
		{"first pair", ucs, pair + a, 2, 5, nil, tooSmall},
		{"first odd pair", ucs, pair + a, 3, 5, nil, tooSmall},
		{"later pair", ucs, a + pair, 3, 3, nil, tooSmall},
		{"first boundary", ucs, a + pair + a, 5, 5, []string{a, pair, a}, nil},
		{"later boundary", ucs, a + a + pair + a, 3, 5, []string{a, a, pair, a}, nil},
		{"whole pair first", ucs, pair + a + a, 5, 3, []string{pair, a, a}, nil},
		{"huge odd next", ucs, a + pair, 3, math.MaxInt, []string{a, pair}, nil},
		{"unpaired low", ucs, low + a, 2, 2, []string{low, a}, nil},
		{"unpaired high", ucs, high + a, 2, 4, nil, tooSmall},
		{"final high", ucs, a + high, 2, 2, []string{a, high}, nil},
		{"adjacent highs", ucs, high + pair, 4, 4, []string{high, pair}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ud := []byte(tc.msg)
			chunks, err := tpdu.SplitUserDataWithLimits(ud, tc.alpha, tc.first, tc.next)
			require.Equal(t, tc.err, err)
			require.Equal(t, tc.msg, string(ud))
			if tc.err != nil {
				require.Nil(t, chunks)
				return
			}
			require.Len(t, chunks, len(tc.want))
			for i, c := range chunks {
				require.Equal(t, tc.want[i], string(c))
				require.Equal(t, len(c), cap(c))
				require.NotSame(t, &ud[0], &c[0])
				ud = ud[len(c):]
			}
			require.Empty(t, ud)
		})
	}
	for n := 1; n <= 8; n++ {
		t.Run(fmt.Sprintf("ESC run %d", n), func(t *testing.T) {
			msg := append([]byte{'A'}, bytes.Repeat([]byte{0x1b}, n)...)
			msg = append(msg, 'e')
			pieces, err := tpdu.SplitUserDataWithLimits(msg, gsm, 1+n, 2)
			require.NoError(t, err)
			boundary := 1 + 2*(n/2)
			require.Equal(t, [][]byte{msg[:boundary], msg[boundary:]}, pieces)
		})
	}
}

func TestSplitLimitsArguments(t *testing.T) {
	for _, ud := range [][]byte{nil, {}, {0xff}} {
		for _, alpha := range []tpdu.Alphabet{-1, tpdu.Alpha7Bit, tpdu.Alpha8Bit, tpdu.AlphaUCS2, tpdu.AlphaReserved, 255} {
			for _, limits := range [][2]int{{0, 1}, {1, 0}, {-1, 2}, {2, -1}, {1, 1}} {
				parts, err := tpdu.SplitUserDataWithLimits(ud, alpha, limits[0], limits[1])
				if alpha < 0 || alpha > tpdu.AlphaUCS2 || limits[0] <= 0 || limits[1] <= 0 {
					require.Equal(t, tpdu.ErrInvalid, err)
					require.Nil(t, parts)
				} else if len(ud) == 0 {
					require.NoError(t, err)
					require.Nil(t, parts)
				}
			}
		}
	}
}

// tokenSplit reads characters from left to right, packing them while they
// fit. It never searches backwards from a proposed cut. The input is valid
// for the coding, though it may include unpaired UTF-16 code units.
func tokenSplit(ud []byte, alpha tpdu.Alphabet, first, next int) ([][]byte, error) {
	var parts [][]byte
	room := first
	start := 0
	for pos := 0; pos < len(ud); {
		width, need := 1, 1
		switch alpha {
		case tpdu.Alpha7Bit:
			if ud[pos] == 0x1b && pos+1 < len(ud) {
				width, need = 2, 2
			}
		case tpdu.AlphaUCS2:
			width, need = 2, 2
			if ud[pos]&0xfc == 0xd8 && pos+2 < len(ud) {
				// A high surrogate needs space for a following unit.
				// For consecutive highs reconsider the second as a
				// possible start of a pair.
				need = 4
				if ud[pos+2]&0xfc != 0xd8 {
					width = 4
				}
			}
		}
		if need > room {
			if pos == start {
				return nil, tpdu.NewEncodeError("sm", tpdu.ErrOverlength)
			}
			parts = append(parts, ud[start:pos])
			start, room = pos, next
			continue
		}
		pos += width
		room -= width
	}
	if start < len(ud) {
		parts = append(parts, ud[start:])
	}
	return parts, nil
}

func checkTokenSplit(t *testing.T, ud []byte, alpha tpdu.Alphabet, first, next int) {
	want, wantErr := tokenSplit(ud, alpha, first, next)
	got, err := tpdu.SplitUserDataWithLimits(ud, alpha, first, next)
	if err != wantErr || (got == nil) != (want == nil) || !slices.EqualFunc(got, want, bytes.Equal) {
		t.Fatalf("alphabet %v data %x limits %d/%d: got %x, %v; want %x, %v", alpha, ud, first, next, got, err, want, wantErr)
	}
}

func TestSplitUserDataDifferential(t *testing.T) {
	for _, tc := range []struct {
		alpha tpdu.Alphabet
		units []string
		depth int
	}{
		{tpdu.Alpha7Bit, []string{"A", "\x1b"}, 8},
		{tpdu.Alpha8Bit, []string{"\x1b", "\xff"}, 6},
		{tpdu.AlphaUCS2, []string{"\x00A", "\xd8\x00", "\xdc\x00"}, 5},
	} {
		var visit func([]byte, int)
		visit = func(ud []byte, depth int) {
			for first := 1; first <= 9; first++ {
				for next := 1; next <= 9; next++ {
					checkTokenSplit(t, ud, tc.alpha, first, next)
				}
			}
			if depth > 0 {
				for _, unit := range tc.units {
					visit(append(ud, unit...), depth-1)
				}
			}
		}
		visit(nil, tc.depth)
	}
}

func FuzzSplitUserDataDifferential(f *testing.F) {
	f.Add([]byte("A\x1b\x1b\x1be"), byte(0), byte(1), byte(2))
	f.Add([]byte("\xffA"), byte(1), byte(0), byte(3))
	f.Add([]byte("\xd8\x00\xd8\x00\xdc\x00"), byte(2), byte(3), byte(3))
	f.Fuzz(func(t *testing.T, data []byte, a, b, c byte) {
		alpha := tpdu.Alphabet(a % 3)
		ud := bytes.Clone(data[:min(len(data), 4096)])
		switch alpha {
		case tpdu.Alpha7Bit:
			for i := range ud {
				ud[i] &= 0x7f
			}
		case tpdu.AlphaUCS2:
			ud = ud[:len(ud)/2*2]
		}
		checkTokenSplit(t, ud, alpha, 1+int(b%32), 1+int(c%32))
	})
}

func FuzzSplitUserDataWithLimits(f *testing.F) {
	f.Add([]byte("A\x1be"), byte(0), 1, 2)
	f.Add([]byte("AB\xff"), byte(0), 1, 1)
	f.Add([]byte("\xffABC"), byte(1), 1, math.MaxInt)
	f.Add([]byte("\x00A\xd8\x00\xdc\x00"), byte(2), 3, 5)
	f.Add([]byte{}, byte(3), 0, -1)
	f.Fuzz(func(t *testing.T, ud []byte, a byte, first, next int) {
		ud = ud[:min(len(ud), 4096)]
		original := bytes.Clone(ud)
		alpha := tpdu.Alphabet(a % 4)
		parts, err := tpdu.SplitUserDataWithLimits(ud, alpha, first, next)
		require.Equal(t, original, ud)
		if err != nil {
			require.Nil(t, parts)
		}
		if alpha == tpdu.AlphaReserved || first <= 0 || next <= 0 {
			require.Equal(t, tpdu.ErrInvalid, err)
			return
		}
		if alpha == tpdu.Alpha7Bit {
			for i, b := range ud {
				if b >= 128 {
					require.Equal(t, tpdu.NewEncodeError("sm", gsm7.ErrInvalidSeptet{Offset: i, Septet: b}), err)
					return
				}
			}
		}
		if alpha == tpdu.AlphaUCS2 && len(ud)%2 != 0 {
			require.Equal(t, tpdu.NewEncodeError("sm", tpdu.ErrOddUCS2Length), err)
			return
		}
		if err != nil {
			require.Equal(t, tpdu.NewEncodeError("sm", tpdu.ErrOverlength), err)
			checkTokenSplit(t, ud, alpha, first, next)
			return
		}
		limit := first
		for _, part := range parts {
			if len(part) == 0 || len(part) > limit || len(part) != cap(part) || &part[0] == &ud[0] || !bytes.Equal(part, ud[:len(part)]) {
				t.Fatal("wrong chunk size or storage")
			}
			ud = ud[len(part):]
			limit = next
		}
		require.Empty(t, ud)
	})
}
