// SPDX-License-Identifier: MIT

package gsm7_test

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/gomaja/go-sms/encoding/gsm7"
	"github.com/gomaja/go-sms/encoding/gsm7/charset"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type decoderPattern struct {
	name string
	in   []byte
	out  []byte
	err  error
}

type encoderPattern struct {
	name string
	in   []byte
	out  []byte
	err  error
}

func testDecoder(t *testing.T, d gsm7.Decoder, patterns []decoderPattern) {
	for _, p := range patterns {
		f := func(t *testing.T) {
			out, err := d.Decode(p.in)
			assert.Equal(t, p.err, err)
			assert.Equal(t, p.out, out)
		}
		t.Run(p.name, f)
	}
}

func testEncoder(t *testing.T, e gsm7.Encoder, patterns []encoderPattern) {
	for _, p := range patterns {
		f := func(t *testing.T) {
			out, err := e.Encode(p.in)
			assert.Equal(t, p.err, err)
			assert.Equal(t, p.out, out)
		}
		t.Run(p.name, f)
	}
}

// TestConcurrentUse encodes and decodes with every character set from
// several goroutines at once. Run it with -race. It is the first test in the
// package to use the character sets, so it is also their first use.
func TestConcurrentUse(t *testing.T) {
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for nli := charset.Default; nli < charset.End; nli++ {
				_, _ = gsm7.Encode([]byte("A1 €"), gsm7.WithCharset(nli), gsm7.WithExtCharset(nli))
				_, _ = gsm7.Decode([]byte{0x41, 0x1b, 0x65}, gsm7.WithCharset(nli), gsm7.WithExtCharset(nli))
			}
			_, _ = gsm7.Encode([]byte("A1 €"))
			_, _ = gsm7.Decode([]byte{0x41, 0x1b, 0x65})
		}()
	}
	close(start)
	wg.Wait()
}

// TestCharsetTablesAreNotShared checks that a caller changing a table it got
// from the charset package does not change what this package encodes or
// decodes.
func TestCharsetTablesAreNotShared(t *testing.T) {
	ext := charset.DefaultExtDecoder()
	ext[0x65] = '$'
	t.Cleanup(func() { ext[0x65] = '€' })
	set := charset.DefaultEncoder()
	set['X'] = 0x00
	t.Cleanup(func() { set['X'] = 0x58 })
	tr := charset.NewDecoder(charset.Turkish)
	tr[0x00] = 'Z'
	t.Cleanup(func() { tr[0x00] = '@' })

	out, err := gsm7.Decode([]byte{0x1b, 0x65})
	require.NoError(t, err)
	assert.Equal(t, "€", string(out))
	out, err = gsm7.Encode([]byte("X"))
	require.NoError(t, err)
	assert.Equal(t, []byte{0x58}, out)
	out, err = gsm7.Decode([]byte{0x00}, gsm7.WithCharset(charset.Turkish))
	require.NoError(t, err)
	assert.Equal(t, "@", string(out))
}

func TestDecode(t *testing.T) {
	d := gsm7.NewDecoder()
	p := []decoderPattern{
		{"empty", nil, nil, nil},
		{"base", []byte("message"), []byte("message"), nil},
		{"ext", []byte("\x1b\x28\x1b\x29"), []byte("{}"), nil},
		{"escaped", []byte("mes\x1b\x40sage"), []byte("mes|sage"), nil},
		{"double escaped", []byte("mes\x1b\x1b\x40sage"), []byte("mes ¡sage"), nil},
		{"dangling escape", []byte("message\x1b"), []byte("message "), nil},
		// 3GPP TS 23.038 V20.0.0 Section 6.2.1.1: a code with no symbol in
		// the extension table is displayed as the main table character.
		{"undefined ext", []byte("\x1b\x41\x1b\x61"), []byte("Aa"), nil},
		{"not a septet", []byte("A\x80B\xff"), []byte("A B "), nil},
		{"escaped not a septet", []byte("A\x1b\x80B"), []byte("A B"), nil},
	}
	testDecoder(t, d, p)
}

func TestDecoderWithCharset(t *testing.T) {
	set := map[byte]rune{'m': 'M', 'e': 'E', 's': 'S', 'a': 'A', 'g': 'G'}
	d := gsm7.NewDecoder().WithCharset(set)
	p := []decoderPattern{
		{"base", []byte("message"), []byte("MESSAGE"), nil},
		{"ext", []byte("\x1b\x28\x1b\x29"), []byte("{}"), nil},
		{"escaped", []byte("mes\x1b\x40sage"), []byte("MES|SAGE"), nil},
		{"double escaped", []byte("mes\x1b\x1b\x40sage"), []byte("MES  SAGE"), nil},
		{"dangling escape", []byte("message\x1b"), []byte("MESSAGE "), nil},
		{"unknown", []byte("mesMsage"), []byte("MES SAGE"), nil},
	}
	testDecoder(t, d, p)
}

func TestDecoderWithExtCharset(t *testing.T) {
	ext := map[byte]rune{0x40: 'Q'}
	d := gsm7.NewDecoder().WithExtCharset(ext)
	p := []decoderPattern{
		{"base", []byte("\x40"), []byte("¡"), nil},
		{"ext", []byte("\x1b\x40"), []byte("Q"), nil},
	}
	testDecoder(t, d, p)
}

func TestDecoderStrict(t *testing.T) {
	// the entries at 0x1b and 0x80 are not characters, and are ignored
	set := map[byte]rune{'m': 'M', 'e': 'E', 's': 'S', 'a': 'A', 'g': 'G', 0x1b: 'Z', 0x80: 'Z'}
	ext := map[byte]rune{'e': 'E', 'x': 'X', 't': 'T', 0x1b: 'Z', 0x80: 'Z'}
	d := gsm7.NewDecoder().Strict().WithCharset(set).WithExtCharset(ext)
	p := []decoderPattern{
		{"known", []byte("message"), []byte("MESSAGE"), nil},
		{"ext", []byte("\x1be\x1bx\x1bt"), []byte("EXT"), nil},
		{"unknown", []byte("mesMsage"), nil,
			gsm7.ErrInvalidSeptet{Offset: 3, Septet: 'M'}},
		// 'm' is in the character set, but not in the extension set
		{"unknown ext", []byte("mes\x1bmsage"), nil,
			gsm7.ErrInvalidSeptet{Offset: 4, Septet: 'm', Escaped: true}},
		// reserved for another extension table (6.2.1.1 Note 1)
		{"double escape", []byte("mes\x1b\x1bsage"), nil,
			gsm7.ErrInvalidSeptet{Offset: 4, Septet: 0x1b, Escaped: true}},
		{"dangling escape", []byte("message\x1b"), nil,
			gsm7.ErrInvalidSeptet{Offset: 7, Septet: 0x1b}},
		{"only escape", []byte("\x1b"), nil,
			gsm7.ErrInvalidSeptet{Offset: 0, Septet: 0x1b}},
		{"not a septet", []byte("mes\x80"), nil,
			gsm7.ErrInvalidSeptet{Offset: 3, Septet: 0x80}},
		{"escaped not a septet", []byte("mes\x1b\x80"), nil,
			gsm7.ErrInvalidSeptet{Offset: 4, Septet: 0x80, Escaped: true}},
	}
	testDecoder(t, d, p)
}

// TestDecoderNotStrict decodes, with the tables of TestDecoderStrict, each
// input a Strict Decoder rejects, applying the receiver rules of 3GPP TS
// 23.038 V20.0.0 Sections 6.2.1 and 6.2.1.1, and a space where those give
// none.
func TestDecoderNotStrict(t *testing.T) {
	set := map[byte]rune{'m': 'M', 'e': 'E', 's': 'S', 'a': 'A', 'g': 'G', 0x1b: 'Z', 0x80: 'Z'}
	ext := map[byte]rune{'e': 'E', 'x': 'X', 't': 'T', 0x1b: 'Z', 0x80: 'Z'}
	d := gsm7.NewDecoder().WithCharset(set).WithExtCharset(ext)
	p := []decoderPattern{
		{"unknown", []byte("mesMsage"), []byte("MES SAGE"), nil},
		{"unknown ext", []byte("mes\x1bmsage"), []byte("MESMSAGE"), nil},
		{"unknown ext and set", []byte("mes\x1bMsage"), []byte("MES SAGE"), nil},
		{"double escape", []byte("mes\x1b\x1bsage"), []byte("MES SAGE"), nil},
		{"dangling escape", []byte("message\x1b"), []byte("MESSAGE "), nil},
		{"only escape", []byte("\x1b"), []byte(" "), nil},
		{"not a septet", []byte("mes\x80"), []byte("MES "), nil},
		{"escaped not a septet", []byte("mes\x1b\x80"), []byte("MES "), nil},
	}
	testDecoder(t, d, p)
}

func TestEncodablePrefix(t *testing.T) {
	for locking := -1; locking <= charset.End; locking++ {
		for shift := -1; shift <= charset.End; shift++ {
			for _, text := range []string{"", "hello^", "ĞÁ", "ಂA", "ت؎", "😁", "éΔ😁", "\xff", "a\xc3"} {
				src := []byte(text)
				_, err := gsm7.Encode(src, gsm7.WithCharset(locking), gsm7.WithExtCharset(shift))
				want := len(src)
				switch failure := err.(type) {
				case gsm7.ErrInvalidUTF8:
					want = failure.Offset
				case gsm7.ErrUnencodable:
					want = failure.Offset
				default:
					require.NoError(t, err)
				}
				require.Equal(t, want, gsm7.EncodablePrefix(src, locking, shift), "%d/%d %q", locking, shift, src)
			}
		}
	}
}

func TestEncode(t *testing.T) {
	e := gsm7.NewEncoder()
	p := []encoderPattern{
		{"empty", nil, nil, nil},
		{"base", []byte("message"), []byte("message"), nil},
		{"ext", []byte("{}"), []byte("\x1b\x28\x1b\x29"), nil},
		{"escaped", []byte("mes|sage"), []byte("mes\x1b\x40sage"), nil},
		{"unencodable", []byte("mesŞsage"), nil, gsm7.ErrUnencodable{Offset: 3, Rune: 'Ş'}},
		// valid UTF-8 that the default tables do not have
		{"cyrillic", []byte("Привет"), nil, gsm7.ErrUnencodable{Offset: 0, Rune: 'П'}},
		// the offset counts bytes, not characters or septets: Ä is 2 bytes
		// and 1 septet, € is 3 bytes and 2 septets
		{"offset in bytes", []byte("Ä€Ş"), nil, gsm7.ErrUnencodable{Offset: 5, Rune: 'Ş'}},
		// U+FFFD is a character, which the default tables do not have
		{"replacement character", []byte("ab\uFFFD"), nil, gsm7.ErrUnencodable{Offset: 2, Rune: 0xfffd}},
		{"not utf8", []byte("ab\xff"), nil, gsm7.ErrInvalidUTF8{Offset: 2, Byte: 0xff}},
		{"continuation byte", []byte("a\x80"), nil, gsm7.ErrInvalidUTF8{Offset: 1, Byte: 0x80}},
		{"truncated", []byte("a€"[:3]), nil, gsm7.ErrInvalidUTF8{Offset: 1, Byte: 0xe2}},
		{"overlong", []byte("{\xc0\xaf"), nil, gsm7.ErrInvalidUTF8{Offset: 1, Byte: 0xc0}},
		{"surrogate", []byte("Ä\xed\xa0\x80"), nil, gsm7.ErrInvalidUTF8{Offset: 2, Byte: 0xed}},
		{"above U+10FFFF", []byte("a\xf4\x90\x80\x80"), nil, gsm7.ErrInvalidUTF8{Offset: 1, Byte: 0xf4}},
		// the first error in src is the one returned
		{"unencodable first", []byte("aŞ\xff"), nil, gsm7.ErrUnencodable{Offset: 1, Rune: 'Ş'}},
		{"invalid first", []byte("a\xffŞ"), nil, gsm7.ErrInvalidUTF8{Offset: 1, Byte: 0xff}},
	}
	testEncoder(t, e, p)
}

func TestEncodeReport(t *testing.T) {
	baseLetter := func(r rune) rune {
		switch r {
		case 'á':
			return 'a'
		case 'ë':
			return 'e'
		default:
			return '?'
		}
	}
	const source = "Olá Zoë: 2½ km [ok]"
	patterns := []struct {
		name    string
		src     string
		options []gsm7.EncoderOption
		text    string
		report  []gsm7.Substitution
		err     error
	}{
		{"strict encodable", "Ä€[ok]", nil, "Ä€[ok]", nil, nil},
		{"strict unencodable", "Ä😀", nil, "", nil, gsm7.ErrUnencodable{Offset: 2, Rune: '😀'}},
		{"strict invalid", "a\xff", nil, "", nil, gsm7.ErrInvalidUTF8{Offset: 1, Byte: 0xff}},
		{"question", source, []gsm7.EncoderOption{gsm7.WithSubstitute('?')}, "Ol? Zo?: 2? km [ok]", []gsm7.Substitution{{Offset: 2, Rune: 'á', Substitute: '?'}, {Offset: 7, Rune: 'ë', Substitute: '?'}, {Offset: 12, Rune: '½', Substitute: '?'}}, nil},
		{"base letter", source, []gsm7.EncoderOption{gsm7.WithSubstituteFunc(baseLetter)}, "Ola Zoe: 2? km [ok]", []gsm7.Substitution{{Offset: 2, Rune: 'á', Substitute: 'a'}, {Offset: 7, Rune: 'ë', Substitute: 'e'}, {Offset: 12, Rune: '½', Substitute: '?'}}, nil},
		{"extension", "😀", []gsm7.EncoderOption{gsm7.WithSubstitute('€')}, "€", []gsm7.Substitution{{Offset: 0, Rune: '😀', Substitute: '€'}}, nil},
		{"bad substitute", "Ä😀", []gsm7.EncoderOption{gsm7.WithSubstitute('á')}, "", nil, gsm7.ErrUnencodable{Offset: 2, Rune: '😀'}},
		{"later bad substitute", "áë", []gsm7.EncoderOption{gsm7.WithSubstituteFunc(func(r rune) rune {
			if r == 'á' {
				return '?'
			}
			return '½'
		})}, "", nil, gsm7.ErrUnencodable{Offset: 2, Rune: 'ë'}},
		{"later invalid", "á\xff", []gsm7.EncoderOption{gsm7.WithSubstitute('?')}, "", nil, gsm7.ErrInvalidUTF8{Offset: 2, Byte: 0xff}},
		{"replacement rune", "\uFFFD", []gsm7.EncoderOption{gsm7.WithSubstitute('?')}, "?", []gsm7.Substitution{{Offset: 0, Rune: '\uFFFD', Substitute: '?'}}, nil},
		{"empty", "", []gsm7.EncoderOption{gsm7.WithSubstitute('?')}, "", nil, nil},
		{"no substitution", "hello €", []gsm7.EncoderOption{gsm7.WithSubstitute('?')}, "hello €", nil, nil},
		{"nil function", "😀", []gsm7.EncoderOption{gsm7.WithSubstitute('?'), gsm7.WithSubstituteFunc(nil)}, "", nil, gsm7.ErrUnencodable{Offset: 0, Rune: '😀'}},
		{"last option", "😀", []gsm7.EncoderOption{gsm7.WithSubstitute('á'), gsm7.WithSubstitute('?')}, "?", []gsm7.Substitution{{Offset: 0, Rune: '😀', Substitute: '?'}}, nil},
	}
	for _, p := range patterns {
		t.Run(p.name, func(t *testing.T) {
			want, err := gsm7.Encode([]byte(p.text))
			require.NoError(t, err)
			e := gsm7.NewEncoder(p.options...)
			got, report, err := e.EncodeReport([]byte(p.src))
			assert.Equal(t, p.err, err)
			assert.Equal(t, want, got)
			assert.Equal(t, p.report, report)
			plain, plainErr := e.Encode([]byte(p.src))
			assert.Equal(t, got, plain)
			assert.Equal(t, err, plainErr)
			pkg, pkgReport, pkgErr := gsm7.EncodeReport([]byte(p.src), p.options...)
			assert.Equal(t, got, pkg)
			assert.Equal(t, report, pkgReport)
			assert.Equal(t, err, pkgErr)
		})
	}
}

func TestEncodeSubstituteCalls(t *testing.T) {
	for _, report := range []bool{false, true} {
		var calls []rune
		e := gsm7.NewEncoder(gsm7.WithSubstituteFunc(func(r rune) rune {
			calls = append(calls, r)
			return '?'
		}))
		src := []byte("aá€ë😀\xff½")
		if report {
			_, _, err := e.EncodeReport(src)
			assert.Equal(t, gsm7.ErrInvalidUTF8{Offset: 12, Byte: 0xff}, err)
		} else {
			_, err := e.Encode(src)
			assert.Equal(t, gsm7.ErrInvalidUTF8{Offset: 12, Byte: 0xff}, err)
		}
		assert.Equal(t, []rune{'á', 'ë', '😀'}, calls)
	}
	// A substitute that neither set has is not substituted in turn, and
	// the function is called neither again nor for a later character.
	for _, report := range []bool{false, true} {
		var calls []rune
		e := gsm7.NewEncoder(gsm7.WithSubstituteFunc(func(r rune) rune {
			calls = append(calls, r)
			return 'á'
		}))
		src := []byte("aáë")
		var out []byte
		var err error
		if report {
			var substitutions []gsm7.Substitution
			out, substitutions, err = e.EncodeReport(src)
			assert.Nil(t, substitutions)
		} else {
			out, err = e.Encode(src)
		}
		assert.Nil(t, out)
		assert.Equal(t, gsm7.ErrUnencodable{Offset: 1, Rune: 'á'}, err)
		assert.Equal(t, []rune{'á'}, calls)
	}
}

func TestEncodeSubstituteTables(t *testing.T) {
	for _, g := range []byte{0x1b, 0x80, 0xff} {
		for _, extension := range []bool{false, true} {
			set, ext := charset.Encoder{}, charset.Encoder{}
			if extension {
				ext['?'] = g
			} else {
				set['?'] = g
			}
			e := gsm7.NewEncoder(gsm7.WithSubstitute('?')).WithCharset(set).WithExtCharset(ext)
			out, report, err := e.EncodeReport([]byte("😀"))
			assert.Nil(t, out)
			assert.Nil(t, report)
			assert.Equal(t, gsm7.ErrUnencodable{Offset: 0, Rune: '😀'}, err)
			plain, plainErr := e.Encode([]byte("😀"))
			assert.Nil(t, plain)
			assert.Equal(t, err, plainErr)
		}
		// An invalid locking entry still permits a valid extension entry.
		e := gsm7.NewEncoder(gsm7.WithSubstitute('?')).WithCharset(charset.Encoder{'?': g}).WithExtCharset(charset.Encoder{'?': 0x40})
		out, report, err := e.EncodeReport([]byte("😀"))
		require.NoError(t, err)
		assert.Equal(t, []byte{0x1b, 0x40}, out)
		assert.Equal(t, []gsm7.Substitution{{Offset: 0, Rune: '😀', Substitute: '?'}}, report)
	}
	e := gsm7.NewEncoder(gsm7.WithSubstitute('?')).WithCharset(charset.Encoder{'?': 0x41}).WithExtCharset(charset.Encoder{'?': 0x42})
	out, err := e.Encode([]byte("😀"))
	require.NoError(t, err)
	assert.Equal(t, []byte{0x41}, out)
}

func TestEncodeSubstituteQuestionMark(t *testing.T) {
	for nli := -1; nli <= charset.End; nli++ {
		for ext := -1; ext <= charset.End; ext++ {
			e := gsm7.NewEncoder(gsm7.WithCharset(nli), gsm7.WithExtCharset(ext), gsm7.WithSubstitute('?'))
			out, err := e.Encode([]byte("😀"))
			require.NoError(t, err, "set %d ext %d", nli, ext)
			assert.Equal(t, []byte{0x3f}, out, "set %d ext %d", nli, ext)
		}
	}
}

func TestEncodeReportAllocations(t *testing.T) {
	src := []byte("hello Ä€ [world]")
	strict := gsm7.NewEncoder()
	sub := gsm7.NewEncoder(gsm7.WithSubstitute('?'))
	plain := testing.AllocsPerRun(100, func() { _, _ = strict.Encode(src) })
	assert.Equal(t, plain, testing.AllocsPerRun(100, func() { _, _ = sub.Encode(src) }))
	assert.Equal(t, plain, testing.AllocsPerRun(100, func() { _, _, _ = sub.EncodeReport(src) }))
	assert.Equal(t, plain, testing.AllocsPerRun(100, func() { _, _, _ = strict.EncodeReport(src) }))
}

// TestEncodeReplacementCharacter checks that an invalid byte is not encoded
// as the replacement character U+FFFD, even with tables that have a septet
// for U+FFFD, while a U+FFFD in the source is.
func TestEncodeReplacementCharacter(t *testing.T) {
	set := map[rune]byte{'a': 0x61, 0xfffd: 0x3f}
	ext := map[rune]byte{'b': 0x62, 0xfffd: 0x3f}
	patterns := []struct {
		name string
		e    gsm7.Encoder
		out  []byte // of "a\uFFFD"
	}{
		{"set", gsm7.NewEncoder().WithCharset(set), []byte{0x61, 0x3f}},
		{"set and ext", gsm7.NewEncoder().WithCharset(set).WithExtCharset(ext), []byte{0x61, 0x3f}},
		{"ext", gsm7.NewEncoder().WithCharset(map[rune]byte{'a': 0x61}).WithExtCharset(ext),
			[]byte{0x61, 0x1b, 0x3f}},
	}
	for _, p := range patterns {
		t.Run(p.name, func(t *testing.T) {
			out, err := p.e.Encode([]byte("a\uFFFD"))
			assert.NoError(t, err)
			assert.Equal(t, p.out, out)
			// an invalid byte, a truncated U+FFFD and a surrogate half
			for _, in := range []string{"a\xff", "a\xef\xbf", "a\xed\xbf\xbf"} {
				out, err = p.e.Encode([]byte(in))
				assert.Equal(t, gsm7.ErrInvalidUTF8{Offset: 1, Byte: in[1]}, err, "%q", in)
				assert.Nil(t, out, "%q", in)
			}
		})
	}
}

func TestEncoderWithCharset(t *testing.T) {
	set := map[rune]byte{'Ş': 0x40}
	e := gsm7.NewEncoder().WithCharset(set)
	p := []encoderPattern{
		{"base", []byte("Ş"), []byte("\x40"), nil},
		{"ext", []byte("|"), []byte("\x1b\x40"), nil},
	}
	testEncoder(t, e, p)
}

func TestEncoderWithExtCharset(t *testing.T) {
	ext := map[rune]byte{'Ş': 0x40}
	e := gsm7.NewEncoder().WithExtCharset(ext)
	p := []encoderPattern{
		{"base", []byte("¡"), []byte("\x40"), nil},
		{"ext", []byte("Ş"), []byte("\x1b\x40"), nil},
	}
	testEncoder(t, e, p)
}

// TestErrInvalidSeptet tests that the errors can be stringified.
// It is fragile, as it compares the strings exactly, but its main purpose is
// to confirm the Error function doesn't recurse, as that is bad.
func TestErrInvalidSeptet(t *testing.T) {
	patterns := []struct {
		name string
		err  gsm7.ErrInvalidSeptet
		out  string
	}{
		{"septet", gsm7.ErrInvalidSeptet{Offset: 3, Septet: 0x4d},
			"gsm7: invalid septet 0x4d at offset 3"},
		{"octet", gsm7.ErrInvalidSeptet{Septet: 0xff},
			"gsm7: invalid septet 0xff at offset 0"},
		{"escaped", gsm7.ErrInvalidSeptet{Offset: 4, Septet: 0x6d, Escaped: true},
			"gsm7: invalid septet 0x6d after escape at offset 4"},
		{"double escape", gsm7.ErrInvalidSeptet{Offset: 4, Septet: 0x1b, Escaped: true},
			"gsm7: invalid septet 0x1b after escape at offset 4"},
		{"dangling escape", gsm7.ErrInvalidSeptet{Offset: 7, Septet: 0x1b},
			"gsm7: escape at offset 7 has no septet after it"},
	}
	for _, p := range patterns {
		f := func(t *testing.T) {
			assert.Equal(t, p.out, p.err.Error())
		}
		t.Run(p.name, f)
	}
}

// TestErrInvalidUTF8 tests that the errors can be stringified.
// It is fragile, as it compares the strings exactly, but its main purpose is
// to confirm the Error function doesn't recurse, as that is bad.
func TestErrInvalidUTF8(t *testing.T) {
	patterns := []struct {
		err gsm7.ErrInvalidUTF8
		out string
	}{
		{gsm7.ErrInvalidUTF8{}, "gsm7: invalid UTF-8 byte 0x00 at offset 0"},
		{gsm7.ErrInvalidUTF8{Offset: 2, Byte: 0xff}, "gsm7: invalid UTF-8 byte 0xff at offset 2"},
		{gsm7.ErrInvalidUTF8{Offset: 17, Byte: 0x80}, "gsm7: invalid UTF-8 byte 0x80 at offset 17"},
	}
	for _, p := range patterns {
		f := func(t *testing.T) {
			assert.Equal(t, p.out, p.err.Error())
		}
		t.Run(p.out, f)
	}
}

// TestErrUnencodable tests that the errors can be stringified.
// It is fragile, as it compares the strings exactly, but its main purpose is
// to confirm the Error function doesn't recurse, as that is bad.
func TestErrUnencodable(t *testing.T) {
	patterns := []struct {
		err gsm7.ErrUnencodable
		out string
	}{
		{gsm7.ErrUnencodable{Rune: 0x00}, `gsm7: '\x00' (U+0000) at offset 0 has no GSM7 encoding`},
		{gsm7.ErrUnencodable{Offset: 1, Rune: 0x0a}, `gsm7: '\n' (U+000A) at offset 1 has no GSM7 encoding`},
		// control characters are escaped, so none reaches a log or terminal
		{gsm7.ErrUnencodable{Offset: 2, Rune: 0x1b}, `gsm7: '\x1b' (U+001B) at offset 2 has no GSM7 encoding`},
		{gsm7.ErrUnencodable{Offset: 3, Rune: 0x9a}, `gsm7: '\u009a' (U+009A) at offset 3 has no GSM7 encoding`},
		{gsm7.ErrUnencodable{Offset: 4, Rune: 0xa9}, `gsm7: '©' (U+00A9) at offset 4 has no GSM7 encoding`},
		{gsm7.ErrUnencodable{Offset: 5, Rune: 0xff}, `gsm7: 'ÿ' (U+00FF) at offset 5 has no GSM7 encoding`},
		{gsm7.ErrUnencodable{Offset: 6, Rune: 'П'}, `gsm7: 'П' (U+041F) at offset 6 has no GSM7 encoding`},
		{gsm7.ErrUnencodable{Offset: 7, Rune: 0xfffd}, "gsm7: '\uFFFD' (U+FFFD) at offset 7 has no GSM7 encoding"},
	}
	for _, p := range patterns {
		f := func(t *testing.T) {
			assert.Equal(t, p.out, p.err.Error())
		}
		t.Run(fmt.Sprintf("%x", p.err.Rune), f)
	}
}

func TestWithCharset(t *testing.T) {
	out, err := gsm7.Encode([]byte("ıĞ"), gsm7.WithCharset(charset.Turkish))
	assert.Nil(t, err)
	assert.Equal(t, []byte{0x07, 0x0b}, out)
	out, err = gsm7.Decode(out, gsm7.WithCharset(charset.Turkish))
	assert.Nil(t, err)
	assert.Equal(t, []byte("ıĞ"), out)
}

func TestWithExtCharset(t *testing.T) {
	out, err := gsm7.Encode([]byte("ıĞ"), gsm7.WithExtCharset(charset.Turkish))
	assert.Nil(t, err)
	assert.Equal(t, []byte{0x1b, 0x69, 0x1b, 0x47}, out)
	out, err = gsm7.Decode(out, gsm7.WithExtCharset(charset.Turkish))
	assert.Nil(t, err)
	assert.Equal(t, []byte("ıĞ"), out)
}

// TestEncodeEscape checks that U+001B cannot be encoded with any combination
// of locking and single shift tables. Septet 0x1B is the escape to the
// extension table (3GPP TS 23.038 V20.0.0 Section 6.2.1, Note 1), not a
// character, so sending it would change the character that follows.
func TestEncodeEscape(t *testing.T) {
	for set := charset.Default; set < charset.End; set++ {
		for ext := charset.Default; ext < charset.End; ext++ {
			for _, in := range []string{"\x1b", "\x1be", "a\x1b", "\x1b<"} {
				out, err := gsm7.Encode([]byte(in), gsm7.WithCharset(set), gsm7.WithExtCharset(ext))
				want := gsm7.ErrUnencodable{Offset: strings.IndexByte(in, 0x1b), Rune: 0x1b}
				assert.Equal(t, want, err, "set=%d ext=%d %q", set, ext, in)
				assert.Nil(t, out, "set=%d ext=%d %q", set, ext, in)
			}
		}
	}
}

// TestEncodeInvalidTableEntry checks that the Encoder ignores entries of a
// caller's table that map to the escape or to a value that is not a septet.
func TestEncodeInvalidTableEntry(t *testing.T) {
	for _, g := range []byte{0x1b, 0x80, 0xff} {
		bad := map[rune]byte{'x': g}
		e := gsm7.NewEncoder().WithCharset(bad).WithExtCharset(bad)
		out, err := e.Encode([]byte("x"))
		assert.Equal(t, gsm7.ErrUnencodable{Rune: 'x'}, err, "%#x", g)
		assert.Nil(t, out, "%#x", g)
		// a bad locking entry falls back to a good extension entry
		e = gsm7.NewEncoder().WithCharset(bad).WithExtCharset(map[rune]byte{'x': 0x40})
		out, err = e.Encode([]byte("x"))
		assert.NoError(t, err, "%#x", g)
		assert.Equal(t, []byte{0x1b, 0x40}, out, "%#x", g)
	}
}

// TestDecodeEscapedCR checks ESC 0x0D with every combination of locking and
// single shift tables. No extension table has a symbol at 0x0D: 3GPP TS
// 23.038 V20.0.0 Section 6.2.1.1 leaves it empty ("NOTE 2: Void") and Annex
// A.2 marks it only as a control character (Note 4). So a receiver displays
// the character the locking shift table has at 0x0D, which is CR in all of
// them, and a Strict Decoder rejects the sequence.
func TestDecodeEscapedCR(t *testing.T) {
	for set := charset.Default; set < charset.End; set++ {
		for ext := charset.Default; ext < charset.End; ext++ {
			out, err := gsm7.Decode([]byte("1\x1b\x0d2"), gsm7.WithCharset(set), gsm7.WithExtCharset(ext))
			assert.NoError(t, err, "set=%d ext=%d", set, ext)
			assert.Equal(t, "1\r2", string(out), "set=%d ext=%d", set, ext)
			out, err = gsm7.Decode([]byte("1\x1b\x0d2"),
				gsm7.WithCharset(set), gsm7.WithExtCharset(ext), gsm7.Strict)
			assert.Equal(t, gsm7.ErrInvalidSeptet{Offset: 2, Septet: 0x0d, Escaped: true}, err,
				"set=%d ext=%d", set, ext)
			assert.Nil(t, out, "set=%d ext=%d", set, ext)
		}
	}
}

// TestTeluguEuro checks that € is not sent through the Telugu single shift
// table, which has no symbol at 0x65 (3GPP TS 23.038 V20.0.0 Annex A.2.12),
// so a receiver decodes ESC 0x65 as the locking shift character at 0x65.
func TestTeluguEuro(t *testing.T) {
	telugu := []gsm7.EncoderOption{gsm7.WithCharset(charset.Telugu), gsm7.WithExtCharset(charset.Telugu)}
	_, err := gsm7.Encode([]byte("€"), telugu...)
	assert.Equal(t, gsm7.ErrUnencodable{Rune: '€'}, err)
	_, err = gsm7.Encode([]byte("€"), gsm7.WithExtCharset(charset.Telugu))
	assert.Equal(t, gsm7.ErrUnencodable{Rune: '€'}, err)
	// the default extension table still has € at 0x65
	out, err := gsm7.Encode([]byte("€"), gsm7.WithCharset(charset.Telugu))
	assert.NoError(t, err)
	assert.Equal(t, []byte{0x1b, 0x65}, out)

	out, err = gsm7.Decode([]byte{0x1b, 0x65},
		gsm7.WithCharset(charset.Telugu), gsm7.WithExtCharset(charset.Telugu))
	assert.NoError(t, err)
	assert.Equal(t, "e", string(out))
	out, err = gsm7.Decode([]byte{0x1b, 0x65},
		gsm7.WithCharset(charset.Telugu), gsm7.WithExtCharset(charset.Telugu), gsm7.Strict)
	assert.Equal(t, gsm7.ErrInvalidSeptet{Offset: 1, Septet: 0x65, Escaped: true}, err)
	assert.Nil(t, out)
}

// TestUnknownLanguage checks that a reserved or unknown national language
// identifier selects the default tables, as a receiver ignores it (3GPP TS
// 23.038 Section 6.2.1.2.5).
func TestUnknownLanguage(t *testing.T) {
	for _, nli := range []int{-1, charset.End, 0xff} {
		out, err := gsm7.Encode([]byte("Ø€"), gsm7.WithCharset(nli), gsm7.WithExtCharset(nli))
		assert.NoError(t, err, "%d", nli)
		assert.Equal(t, []byte{0x0b, 0x1b, 0x65}, out, "%d", nli)
		dec, err := gsm7.Decode(out, gsm7.WithCharset(nli), gsm7.WithExtCharset(nli), gsm7.Strict)
		assert.NoError(t, err, "%d", nli)
		assert.Equal(t, "Ø€", string(dec), "%d", nli)
	}
}

// TestHindi round trips Hindi text through the Hindi locking and single shift
// tables. The septets are taken from 3GPP TS 23.038 V20.0.0 Annex A.3.6,
// where 0x00-0x02 hold the Devanagari signs candrabindu, anusvara and visarga
// (U+0901-U+0903), and A.2.6, where 0x19 holds the danda.
func TestHindi(t *testing.T) {
	patterns := []struct {
		name    string
		text    string
		septets []byte
	}{
		{"anusvara", "हिंदी", []byte{0x4d, 0x51, 0x01, 0x2b, 0x52}},
		{"candrabindu", "चाँद", []byte{0x1a, 0x50, 0x00, 0x2b}},
		{"visarga", "दुःख", []byte{0x2b, 0x53, 0x02, 0x16}},
		{"sentence", "मैं हिंदी बोलता हूँ।", []byte{
			0x42, 0x5a, 0x01, 0x20, 0x4d, 0x51, 0x01, 0x2b, 0x52, 0x20, 0x40,
			0x5d, 0x46, 0x27, 0x50, 0x20, 0x4d, 0x54, 0x00, 0x1b, 0x19,
		}},
	}
	for _, p := range patterns {
		t.Run(p.name, func(t *testing.T) {
			out, err := gsm7.Encode([]byte(p.text),
				gsm7.WithCharset(charset.Hindi), gsm7.WithExtCharset(charset.Hindi))
			require.NoError(t, err)
			assert.Equal(t, p.septets, out)
			out, err = gsm7.Decode(p.septets,
				gsm7.WithCharset(charset.Hindi), gsm7.WithExtCharset(charset.Hindi))
			require.NoError(t, err)
			assert.Equal(t, p.text, string(out))
		})
	}
	// the Bengali signs at the same code points are not in the Hindi table
	_, err := gsm7.Encode([]byte("\u0981"), gsm7.WithCharset(charset.Hindi))
	assert.Equal(t, gsm7.ErrUnencodable{Rune: '\u0981'}, err)
}

func TestWithoutExtCharset(t *testing.T) {
	out, err := gsm7.Decode([]byte{0x1b, 0x69, 0x1b, 0x47}, gsm7.WithoutExtCharset)
	assert.Nil(t, err)
	assert.Equal(t, []byte("iG"), out)
	out, err = gsm7.Decode([]byte{0x1b, 0x69, 0x1b, 0x47}, gsm7.WithoutExtCharset, gsm7.Strict)
	assert.Equal(t, gsm7.ErrInvalidSeptet{Offset: 1, Septet: 0x69, Escaped: true}, err)
	assert.Nil(t, out)
}

// The tables of every national language identifier, for the fuzz oracles.
var (
	lockingDecoders [charset.End]charset.Decoder
	shiftDecoders   [charset.End]charset.Decoder
	lockingEncoders [charset.End]charset.Encoder
	shiftEncoders   [charset.End]charset.Encoder
)

func init() {
	for nli := charset.Default; nli < charset.End; nli++ {
		lockingDecoders[nli] = charset.NewDecoder(nli)
		shiftDecoders[nli] = charset.NewExtDecoder(nli)
		lockingEncoders[nli] = charset.NewEncoder(nli)
		shiftEncoders[nli] = charset.NewExtEncoder(nli)
	}
}

// tableText returns every character of the locking and single shift tables
// of nli, in septet order.
func tableText(nli int) string {
	var b strings.Builder
	for _, d := range []charset.Decoder{lockingDecoders[nli], shiftDecoders[nli]} {
		for g := 0; g < 0x80; g++ {
			if r, ok := d[byte(g)]; ok {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

// FuzzEncode encodes text with every combination of locking and single
// shift tables. Encoding must fail on the first byte that is not valid UTF-8
// or the first character neither table has, whichever comes first, and
// otherwise produce septets that a Strict Decoder turns back into the text.
func FuzzEncode(f *testing.F) {
	for nli := charset.Default; nli < charset.End; nli++ {
		f.Add(tableText(nli), uint8(nli), uint8(nli))
		f.Add(tableText(nli), uint8(charset.Default), uint8(nli))
	}
	f.Add("hello {€} \x1be \r\n", uint8(0), uint8(0))
	f.Add("\xff\xfe", uint8(0), uint8(0))
	f.Add("a\uFFFDb\xef\xbf", uint8(0), uint8(0))
	f.Add("Ä€\xed\xa0\x80Привет", uint8(0), uint8(0))
	f.Fuzz(func(t *testing.T, s string, set, ext uint8) {
		ls, ss := int(set)%charset.End, int(ext)%charset.End
		out, err := gsm7.Encode([]byte(s), gsm7.WithCharset(ls), gsm7.WithExtCharset(ss))
		for i, r := range s {
			var want error
			_, inSet := lockingEncoders[ls][r]
			_, inExt := shiftEncoders[ss][r]
			switch {
			// ranging over a string yields U+FFFD, with a width of one
			// byte, for a byte that is not valid UTF-8
			case r == utf8.RuneError && !strings.HasPrefix(s[i:], "\uFFFD"):
				want = gsm7.ErrInvalidUTF8{Offset: i, Byte: s[i]}
			case !inSet && !inExt:
				want = gsm7.ErrUnencodable{Offset: i, Rune: r}
			default:
				continue
			}
			if err != want || out != nil {
				t.Fatalf("set %d ext %d encode %q: got % x, %v, want %v", ls, ss, s, out, err, want)
			}
			return
		}
		if err != nil {
			t.Fatalf("set %d ext %d encode %q: %v", ls, ss, s, err)
		}
		for i, g := range out {
			if g > 0x7f || (g == 0x1b && (i+1 == len(out) || out[i+1] == 0x1b)) {
				t.Fatalf("set %d ext %d encode %q: invalid septets % x", ls, ss, s, out)
			}
		}
		got, err := gsm7.Decode(out, gsm7.WithCharset(ls), gsm7.WithExtCharset(ss), gsm7.Strict)
		if err != nil || string(got) != s {
			t.Fatalf("set %d ext %d encode %q -> % x -> decode %q, %v", ls, ss, s, out, got, err)
		}
	})
}

// FuzzEncodeReport checks substitution against an independent walk of the
// locking and single shift tables, including a substitute absent from some tables.
func FuzzEncodeReport(f *testing.F) {
	for ls := 0; ls < charset.End; ls++ {
		for ss := 0; ss < charset.End; ss++ {
			f.Add(tableText(ls)+"áë½😀\uFFFD", uint8(ls), uint8(ss))
		}
	}
	f.Add("á\xff", uint8(0), uint8(0))
	f.Add("", uint8(0), uint8(0))
	sub := func(r rune) rune {
		if r%2 == 0 {
			return '?'
		}
		return '€'
	}
	f.Fuzz(func(t *testing.T, src string, set, ext uint8) {
		ls, ss := int(set)%charset.End, int(ext)%charset.End
		var want []byte
		var substitutions []gsm7.Substitution
		var wantErr error
		var text strings.Builder
		septets := func(r rune) []byte {
			for j, table := range []charset.Encoder{lockingEncoders[ls], shiftEncoders[ss]} {
				if g, ok := table[r]; ok && g < 0x80 && g != 0x1b {
					if j == 0 {
						return []byte{g}
					}
					return []byte{0x1b, g}
				}
			}
			return nil
		}
		for i, r := range src {
			if r == utf8.RuneError && !strings.HasPrefix(src[i:], "\uFFFD") {
				wantErr = gsm7.ErrInvalidUTF8{Offset: i, Byte: src[i]}
				break
			}
			encoded := septets(r)
			decoded := r
			if encoded == nil {
				decoded = sub(r)
				encoded = septets(decoded)
				if encoded == nil {
					wantErr = gsm7.ErrUnencodable{Offset: i, Rune: r}
					break
				}
				substitutions = append(substitutions, gsm7.Substitution{Offset: i, Rune: r, Substitute: decoded})
			}
			want = append(want, encoded...)
			text.WriteRune(decoded)
		}
		if wantErr != nil {
			want, substitutions = nil, nil
		}
		e := gsm7.NewEncoder(gsm7.WithCharset(ls), gsm7.WithExtCharset(ss), gsm7.WithSubstituteFunc(sub))
		got, report, err := e.EncodeReport([]byte(src))
		require.Equal(t, wantErr, err)
		require.Equal(t, want, got)
		require.Equal(t, substitutions, report)
		plain, plainErr := e.Encode([]byte(src))
		require.Equal(t, err, plainErr)
		require.Equal(t, got, plain)
		if err == nil {
			decoded, decodeErr := gsm7.Decode(got, gsm7.WithCharset(ls), gsm7.WithExtCharset(ss), gsm7.Strict)
			require.NoError(t, decodeErr)
			require.Equal(t, text.String(), string(decoded))
		}
	})
}

// FuzzDecode decodes arbitrary bytes with every combination of locking and
// single shift tables. It checks the result against a walk of the receiver
// rules of 3GPP TS 23.038 Sections 6.2.1 and 6.2.1.1, with a space where
// those give none, and that a Strict
// Decoder fails exactly where that walk finds no character, and otherwise
// agrees with the lenient one.
func FuzzDecode(f *testing.F) {
	all := make([]byte, 0x100)
	escaped := make([]byte, 0, 0x200)
	for g := range all {
		all[g] = byte(g)
		escaped = append(escaped, 0x1b, byte(g))
	}
	for nli := charset.Default; nli < charset.End; nli++ {
		f.Add(all[:0x80], uint8(nli), uint8(nli))
		f.Add(escaped[:0x100], uint8(nli), uint8(nli))
	}
	f.Add(all, uint8(0), uint8(0))
	f.Add(escaped, uint8(0), uint8(0))
	f.Add([]byte("mes\x1b\x1b\x40sage\x1b"), uint8(0), uint8(0))
	f.Add([]byte("message\x1b"), uint8(0), uint8(0))
	f.Add([]byte{0x1b}, uint8(0), uint8(0))
	f.Fuzz(func(t *testing.T, src []byte, set, ext uint8) {
		ls, ss := int(set)%charset.End, int(ext)%charset.End
		lock, shift := lockingDecoders[ls], shiftDecoders[ss]
		checkDecodeReport(t, gsm7.NewDecoder(gsm7.WithCharset(ls), gsm7.WithExtCharset(ss)), lock, shift, src)
		checkDecodeReport(t, gsm7.NewDecoder(gsm7.WithCharset(ls), gsm7.WithoutExtCharset), lock, nil, src)
		char := func(d charset.Decoder, g byte) (rune, bool) {
			r, ok := d[g]
			return r, ok && g < 0x80 && g != 0x1b
		}
		var want []rune
		var wantErr error
		for i := 0; i < len(src); i++ {
			if src[i] != 0x1b {
				r, ok := char(lock, src[i])
				if !ok {
					r = ' '
					if wantErr == nil {
						wantErr = gsm7.ErrInvalidSeptet{Offset: i, Septet: src[i]}
					}
				}
				want = append(want, r)
				continue
			}
			if i+1 == len(src) {
				want = append(want, ' ')
				if wantErr == nil {
					wantErr = gsm7.ErrInvalidSeptet{Offset: i, Septet: 0x1b}
				}
				break
			}
			i++
			if r, ok := char(shift, src[i]); ok {
				want = append(want, r)
				continue
			}
			if wantErr == nil {
				wantErr = gsm7.ErrInvalidSeptet{Offset: i, Septet: src[i], Escaped: true}
			}
			r, ok := char(lock, src[i])
			if !ok {
				r = ' '
			}
			want = append(want, r)
		}

		opts := []gsm7.DecoderOption{gsm7.WithCharset(ls), gsm7.WithExtCharset(ss)}
		got, err := gsm7.Decode(src, opts...)
		if err != nil || string(got) != string(want) || !utf8.Valid(got) {
			t.Fatalf("set %d ext %d decode % x: got %q, %v, want %q", ls, ss, src, got, err, string(want))
		}
		strict, err := gsm7.Decode(src, append(opts, gsm7.Strict)...)
		if err != wantErr {
			t.Fatalf("set %d ext %d strict decode % x: got %v, want %v", ls, ss, src, err, wantErr)
		}
		if err != nil {
			if strict != nil {
				t.Fatalf("set %d ext %d strict decode % x: got %q with %v", ls, ss, src, strict, err)
			}
			return
		}
		if !bytes.Equal(strict, got) {
			t.Fatalf("set %d ext %d decode % x: strict %q, lenient %q", ls, ss, src, strict, got)
		}
		// what a Strict Decoder accepts encodes again, to septets that
		// decode to the same text
		enc, err := gsm7.Encode(strict, gsm7.WithCharset(ls), gsm7.WithExtCharset(ss))
		if err != nil {
			t.Fatalf("set %d ext %d decode % x -> %q -> encode: %v", ls, ss, src, strict, err)
		}
		again, err := gsm7.Decode(enc, append(opts, gsm7.Strict)...)
		if err != nil || !bytes.Equal(again, strict) {
			t.Fatalf("set %d ext %d decode % x -> %q -> % x -> %q, %v", ls, ss, src, strict, enc, again, err)
		}
	})
}

func TestDecodeReportAllocations(t *testing.T) {
	d := gsm7.NewDecoder()
	src := []byte{0x41, 0x1b, 0, 0x1b, 0x1b, 0x80, 0x1b}
	n := testing.AllocsPerRun(1000, func() { _, _ = d.Decode(src) })
	t.Logf("Decode allocations: %g", n)
	require.Equal(t, float64(1), n)
}

func TestDecodeReport(t *testing.T) {
	for _, p := range []struct {
		name         string
		src          []byte
		text         string
		replacements []gsm7.Replacement
	}{
		{"empty", nil, "", nil},
		{"characters", []byte{0x41, 0x1b, 0x65}, "A€", nil},
		{"fallback and reserved", []byte{0x41, 0x1b, 0, 0x1b, 0x1b, 0x42}, "A@ B", []gsm7.Replacement{{Offset: 2, Septet: 0, Escaped: true, Rule: gsm7.ExtensionFallback, Rune: '@'}, {Offset: 4, Septet: 0x1b, Escaped: true, Rule: gsm7.ReservedEscape, Rune: ' '}}},
		{"dangling", []byte{0x41, 0x1b}, "A ", []gsm7.Replacement{{Offset: 1, Septet: 0x1b, Rule: gsm7.DanglingEscape, Rune: ' '}}},
		{"escaped octet", []byte{0x1b, 0x80}, " ", []gsm7.Replacement{{Offset: 1, Septet: 0x80, Escaped: true, Rule: gsm7.NotSeptet, Rune: ' '}}},
		{"octet", []byte{0x80}, " ", []gsm7.Replacement{{Septet: 0x80, Rule: gsm7.NotSeptet, Rune: ' '}}},
	} {
		t.Run(p.name, func(t *testing.T) {
			text, replacements, err := gsm7.DecodeReport(p.src)
			require.NoError(t, err)
			assert.Equal(t, p.text, string(text))
			assert.Equal(t, p.replacements, replacements)
			checkDecodeReport(t, gsm7.NewDecoder(), charset.DefaultDecoder(), charset.DefaultExtDecoder(), p.src)
		})
	}
	// Find a missing national locking code; if all are assigned, remove one
	// from a caller-owned table instead.
	set := charset.DefaultDecoder()
	code := byte(0x41)
	found := false
	for nli := charset.Start; nli < charset.End && !found; nli++ {
		candidate := charset.NewDecoder(nli)
		for g := 0; g < 128; g++ {
			if _, ok := candidate[byte(g)]; !ok && g != 0x1b {
				set, code, found = candidate, byte(g), true
				break
			}
		}
	}
	if !found {
		delete(set, code)
	}
	ext := charset.Decoder{0x1b: 'Z', 0x80: 'Z'}
	d := gsm7.NewDecoder().WithCharset(set).WithExtCharset(ext)
	for _, escaped := range []bool{false, true} {
		src := []byte{code}
		offset := 0
		if escaped {
			src = []byte{0x1b, code}
			offset = 1
		}
		text, replacements, err := d.DecodeReport(src)
		require.NoError(t, err)
		assert.Equal(t, " ", string(text))
		assert.Equal(t, []gsm7.Replacement{{Offset: offset, Septet: code, Escaped: escaped, Rule: gsm7.Unassigned, Rune: ' '}}, replacements)
		checkDecodeReport(t, d, set, ext, src)
	}
	checkDecodeReport(t, d, set, ext, []byte{0x1b, 0x1b, 0x1b, 0x80, 0x80})
}

func TestReplacementRuleString(t *testing.T) {
	for _, p := range []struct {
		rule gsm7.ReplacementRule
		text string
	}{
		{gsm7.ExtensionFallback, "ExtensionFallback"}, {gsm7.ReservedEscape, "ReservedEscape"},
		{gsm7.DanglingEscape, "DanglingEscape"}, {gsm7.Unassigned, "Unassigned"}, {gsm7.NotSeptet, "NotSeptet"},
		{0, "ReplacementRule(0)"}, {-1, "ReplacementRule(-1)"}, {6, "ReplacementRule(6)"},
	} {
		assert.Equal(t, p.text, p.rule.String())
	}
}

// reportOracle applies the receiver rules of 3GPP TS 23.038 Sections
// 6.2.1 and 6.2.1.1, and a space where those give none, directly to the
// charset tables.
func reportOracle(src []byte, set, ext charset.Decoder) []gsm7.Replacement {
	var out []gsm7.Replacement
	for i := 0; i < len(src); i++ {
		escaped := src[i] == 0x1b && i+1 < len(src)
		if escaped {
			i++
		}
		g := src[i]
		r, assigned := set[g]
		rule := gsm7.ReplacementRule(0)
		switch {
		case g == 0x1b && escaped:
			rule = gsm7.ReservedEscape
		case g == 0x1b:
			rule = gsm7.DanglingEscape
		case g > 0x7f:
			rule = gsm7.NotSeptet
		default:
			if escaped {
				if _, ok := ext[g]; ok {
					continue
				}
				if assigned {
					rule = gsm7.ExtensionFallback
				} else {
					rule = gsm7.Unassigned
				}
			} else if !assigned {
				rule = gsm7.Unassigned
			}
		}
		if rule != 0 {
			if rule != gsm7.ExtensionFallback {
				r = ' '
			}
			out = append(out, gsm7.Replacement{Offset: i, Septet: g, Escaped: escaped, Rule: rule, Rune: r})
		}
	}
	return out
}

func checkDecodeReport(t *testing.T, d gsm7.Decoder, set, ext charset.Decoder, src []byte) {
	got, replacements, err := d.DecodeReport(src)
	want, wantErr := d.Decode(src)
	if !bytes.Equal(got, want) || (got == nil) != (want == nil) || err != wantErr {
		t.Fatalf("report % x: text/error %q %v, Decode %q %v", src, got, err, want, wantErr)
	}
	expected := reportOracle(src, set, ext)
	if !slices.Equal(replacements, expected) || (replacements == nil) != (expected == nil) {
		t.Fatalf("report % x: got %+v, want %+v", src, replacements, expected)
	}
	strict := d.Strict()
	strictText, strictErr := strict.Decode(src)
	reportText, report, reportErr := strict.DecodeReport(src)
	if !bytes.Equal(reportText, strictText) || (reportText == nil) != (strictText == nil) || report != nil || reportErr != strictErr {
		t.Fatalf("strict report % x: %q %+v %v, Decode %q %v", src, reportText, report, reportErr, strictText, strictErr)
	}
	if len(replacements) == 0 {
		if strictErr != nil {
			t.Fatalf("strict % x: unexpected %v", src, strictErr)
		}
	} else {
		first := replacements[0]
		if strictErr != (gsm7.ErrInvalidSeptet{Offset: first.Offset, Septet: first.Septet, Escaped: first.Escaped}) || strictText != nil {
			t.Fatalf("strict % x: %v disagrees with %+v", src, strictErr, first)
		}
	}
}

func TestDecodeReportExhaustive(t *testing.T) {
	values := []byte{0, 0x0a, 0x14, 0x1b, 0x20, 0x28, 0x40, 0x41, 0x65, 0x7f, 0x80, 0xff}
	for nli := charset.Default - 1; nli < charset.End; nli++ {
		t.Run(fmt.Sprintf("tables %d", nli), func(t *testing.T) {
			set, ext := charset.NewDecoder(nli), charset.NewExtDecoder(nli)
			d := gsm7.NewDecoder(gsm7.WithCharset(nli), gsm7.WithExtCharset(nli))
			if nli < charset.Default {
				d = gsm7.NewDecoder(gsm7.WithoutExtCharset)
				ext = nil
			}
			check := func(src []byte) { checkDecodeReport(t, d, set, ext, src) }
			check(nil)
			for a := 0; a < 256; a++ {
				check([]byte{byte(a)})
				for b := 0; b < 256; b++ {
					check([]byte{byte(a), byte(b)})
				}
			}
			for _, a := range values {
				for _, b := range values {
					for _, c := range values {
						check([]byte{a, b, c})
						for _, e := range values {
							check([]byte{a, b, c, e})
						}
					}
				}
			}
		})
	}
}

// TestDecodeReportTablePairs checks all locking and single shift table
// combinations over every two-byte input.
func TestDecodeReportTablePairs(t *testing.T) {
	for ls := charset.Default; ls < charset.End; ls++ {
		for ss := charset.Default; ss < charset.End; ss++ {
			if ls == ss {
				continue
			} // Covered by TestDecodeReportExhaustive.
			d := gsm7.NewDecoder(gsm7.WithCharset(ls), gsm7.WithExtCharset(ss))
			set, ext := charset.NewDecoder(ls), charset.NewExtDecoder(ss)
			t.Run(fmt.Sprintf("%d/%d", ls, ss), func(t *testing.T) {
				for a := 0; a < 256; a++ {
					for b := 0; b < 256; b++ {
						checkDecodeReport(t, d, set, ext, []byte{byte(a), byte(b)})
					}
				}
			})
		}
	}
}
