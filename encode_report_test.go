// SPDX-License-Identifier: MIT

package sms_test

import (
	"strings"
	"sync"
	"testing"

	"github.com/gomaja/go-sms"
	"github.com/gomaja/go-sms/encoding/gsm7"
	"github.com/gomaja/go-sms/encoding/gsm7/charset"
	"github.com/gomaja/go-sms/encoding/tpdu"
	"github.com/stretchr/testify/require"
)

func TestEncodeReportSelection(t *testing.T) {
	for _, tc := range []struct {
		name, msg string
		opts      []sms.EncoderOption
		want      sms.EncodeDiagnostics
	}{
		{"default", "hello", nil, sms.EncodeDiagnostics{Alphabet: tpdu.Alpha7Bit}},
		{"locking", "ı", []sms.EncoderOption{sms.WithCharset(charset.Turkish)}, sms.EncodeDiagnostics{Alphabet: tpdu.Alpha7Bit, LockingNLI: charset.Turkish}},
		{"shift", "ş", []sms.EncoderOption{sms.WithShiftCharset(charset.Turkish)}, sms.EncodeDiagnostics{Alphabet: tpdu.Alpha7Bit, SingleShiftNLI: charset.Turkish}},
		{"both", "hello ت؎", []sms.EncoderOption{sms.WithCharset(charset.Urdu)}, sms.EncodeDiagnostics{Alphabet: tpdu.Alpha7Bit, LockingNLI: charset.Urdu, SingleShiftNLI: charset.Urdu}},
		{"mixed", "ĞÁ", []sms.EncoderOption{sms.WithLockingCharset(charset.Turkish), sms.WithShiftCharset(charset.Spanish)}, sms.EncodeDiagnostics{LockingNLI: charset.Turkish, SingleShiftNLI: charset.Spanish}},
		{"same before mixed", "ಂA", []sms.EncoderOption{sms.WithShiftCharset(charset.Urdu), sms.WithCharset(charset.Kannada)}, sms.EncodeDiagnostics{LockingNLI: charset.Kannada, SingleShiftNLI: charset.Kannada}},
		{"fallback", "😁", []sms.EncoderOption{sms.WithSubstituteFunc(nil)}, sms.EncodeDiagnostics{Alphabet: tpdu.AlphaUCS2}},
		{"binary", "\xff", []sms.EncoderOption{sms.WithSubstituteFunc(nil), sms.As8Bit}, sms.EncodeDiagnostics{Alphabet: tpdu.Alpha8Bit}},
		{"UCS2", "\x00a", []sms.EncoderOption{sms.WithSubstituteFunc(nil), sms.AsUCS2}, sms.EncodeDiagnostics{Alphabet: tpdu.AlphaUCS2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			options := []sms.EncoderOption{sms.WithSubstituteFunc(func(r rune) rune {
				t.Fatalf("lossless encoding called substitute for %U", r)
				return '?'
			})}
			options = append(options, tc.opts...)
			pdus, d, err := sms.EncodeReport([]byte(tc.msg), freshCounters(options...)...)
			require.NoError(t, err)
			require.Equal(t, tc.want, d)
			require.Len(t, pdus, 1)
			require.Equal(t, tpdu.SmsSubmit, pdus[0].SmsType())
			require.Equal(t, d.Alphabet, pdus[0].Alphabet())
			plain, err := sms.Encode([]byte(tc.msg), freshCounters(options...)...)
			require.NoError(t, err)
			require.Equal(t, plain, pdus)
		})
	}
}

func TestMixedLanguageRoundTrip(t *testing.T) {
	parts, d, err := sms.EncodeReport([]byte("ĞÁ"), sms.WithAllCharsets)
	require.NoError(t, err)
	require.Len(t, parts, 1)
	require.Equal(t, sms.EncodeDiagnostics{LockingNLI: charset.Turkish, SingleShiftNLI: charset.Spanish}, d)
	require.Equal(t, tpdu.UserData{0x0b, 0x1b, 0x41}, parts[0].UD)
	require.Equal(t, "ĞÁ", decoded(t, receive(t, parts)))
}

func TestEncoderSubstituteOnce(t *testing.T) {
	tmpl := portTemplate()
	tmpl.UDH = append(tmpl.UDH, lockingIE(charset.Turkish))
	var calls []rune
	sub := func(r rune) rune {
		calls = append(calls, r)
		if len(calls) == 1 {
			return '^'
		}
		return '?'
	}
	e := sms.NewEncoder(sms.WithTemplate(tmpl), sms.WithAllCharsets, sms.WithSubstituteFunc(sub))
	msg := []byte("şa😁")
	pdus, d, err := e.EncodeReport(msg)
	require.NoError(t, err)
	require.Equal(t, []rune{'ş', '😁'}, calls)
	require.Equal(t, sms.EncodeDiagnostics{Alphabet: tpdu.Alpha7Bit, Substitutions: []gsm7.Substitution{
		{Offset: 0, Rune: 'ş', Substitute: '^'}, {Offset: 3, Rune: '😁', Substitute: '?'},
	}}, d)
	require.Len(t, pdus, 1)
	require.Equal(t, tpdu.SmsDeliver, pdus[0].SmsType())
	require.Equal(t, portTemplate().UDH, pdus[0].UDH)
	require.Equal(t, "^a?", decoded(t, []*tpdu.TPDU{&pdus[0]}))
	calls = nil
	plain, err := e.Encode(msg)
	require.NoError(t, err)
	require.Equal(t, pdus, plain)
	require.Equal(t, []rune{'ş', '😁'}, calls)
	_, d, err = e.EncodeReport(msg, sms.WithSubstituteFunc(nil))
	require.NoError(t, err)
	require.Equal(t, sms.EncodeDiagnostics{Alphabet: tpdu.AlphaUCS2}, d)
	parts, d, err := e.EncodeReport(msg, sms.WithSubstitute('!'))
	require.NoError(t, err)
	require.Len(t, d.Substitutions, 2)
	require.Equal(t, "!a!", string(parts[0].UD))
	require.Len(t, calls, 2)
}

func TestEncodeReportErrorsBeforeCounters(t *testing.T) {
	for _, tc := range []struct {
		name, msg string
		option    sms.EncoderOption
		want      error
	}{
		{"8bit", "x", sms.As8Bit, sms.ErrSubstituteUnsupported},
		{"UCS2", "x", sms.AsUCS2, sms.ErrSubstituteUnsupported},
		{"command", "x", sms.WithTemplateOption(tpdu.SmsCommand), sms.ErrSubstituteUnsupported},
		{"invalid UTF8", "😁\xff", sms.WithAllCharsets, tpdu.ErrInvalidUTF8},
		{"unencodable substitute", "a😁", sms.WithSubstitute('😁'), gsm7.ErrUnencodable{Offset: 1, Rune: '😁'}},
		{"DCS conflict", "a😁", sms.WithTemplateOption(tpdu.DCS(0x80)), sms.ErrDcsConflict},
		{"compressed", "x", sms.WithTemplateOption(tpdu.DCS(0x20)), sms.ErrCompressedUserData},
		{"command packet text", "hello", sms.WithTemplate(tpdu.TPDU{UDH: tpdu.UserDataHeader{{ID: tpdu.IEICommandPacket}}}), tpdu.ErrInvalid},
		{"response packet UCS2", "ab", sms.WithTemplate(tpdu.TPDU{DCS: tpdu.DcsUCS2Data, UDH: tpdu.UserDataHeader{{ID: tpdu.IEIResponsePacket}}}), tpdu.ErrInvalid},
		{"invalid header", "😁", sms.WithTemplateOption(tpdu.WithUDH(tpdu.UserDataHeader{{ID: tpdu.IEIConcat8Bit}})), tpdu.ErrPresegmentedHeader},
		{"too long", strings.Repeat("a", 153*255) + "😁", sms.AsSubmit, tpdu.ErrTooManySegments},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mr, ref := sms.NewCounter(0), sms.NewCounter(0)
			opts := []sms.EncoderOption{sms.WithMR(mr), sms.WithConcatRef(ref), sms.WithSubstituteFunc(func(r rune) rune {
				if tc.want == tpdu.ErrInvalidUTF8 || tc.want == sms.ErrSubstituteUnsupported {
					t.Fatal("premature substitution")
				}
				return '?'
			}), tc.option}
			parts, d, err := sms.EncodeReport([]byte(tc.msg), opts...)
			require.Nil(t, parts)
			require.Zero(t, d)
			require.ErrorIs(t, err, tc.want)
			if tc.want == sms.ErrDcsConflict {
				require.ErrorIs(t, err, tpdu.ErrInvalid)
			}
			parts, err = sms.Encode([]byte(tc.msg), opts...)
			require.Nil(t, parts)
			require.ErrorIs(t, err, tc.want)
			require.Zero(t, mr.Read())
			require.Zero(t, ref.Read())
		})
	}
}

func TestEncodeReportConcurrentIsolation(t *testing.T) {
	tmpl := portTemplate()
	tmpl.PIExt = []byte{1}
	e := sms.NewEncoder(sms.WithTemplate(tmpl), sms.WithSubstitute('?'))
	tmpl.PIExt[0] = 0
	tmpl.UDH[0].Data[0] = 0
	msg := []byte(strings.Repeat("😁", 180))
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				parts, d, err := e.EncodeReport(msg, sms.WithTemplateOption(sourcePortOption(i)))
				if err != nil || len(parts) != 2 || len(d.Substitutions) != 180 {
					t.Errorf("encode: %d parts, %v", len(parts), err)
					return
				}
				parts[0].UD[0] = 0
				parts[0].UD = append(parts[0].UD, 0)
				parts[0].PIExt[0] = 0
				parts[0].UDH[0].Data[0] = 0
				d.Substitutions[0].Rune = 0
				p := parts[1]
				if p.PIExt[0] != 1 || p.UDH[0].Data[0] != 0x0b || p.UDH[0].Data[3] != byte(i) || p.UD[0] != '?' {
					t.Error("shared result storage")
					return
				}
			}
		}()
	}
	wg.Wait()
	require.Equal(t, strings.Repeat("😁", 180), string(msg))
	out, d, err := e.EncodeReport(msg)
	require.NoError(t, err)
	require.Equal(t, portTemplate().UDH[0], out[0].UDH[0])
	require.Equal(t, '😁', d.Substitutions[0].Rune)
}
