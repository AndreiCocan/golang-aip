package aipconnect

import (
	"errors"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/codes"
	"github.com/AndreiCocan/golang-aip/fields"
)

func TestExtractAndSetFieldMask(t *testing.T) {
	t.Run("nil and absent header return omitted", func(t *testing.T) {
		mask, err := ExtractFieldMask(nil)
		if err != nil || !mask.IsOmitted() {
			t.Fatalf("ExtractFieldMask(nil) = (%v, %v), want (omitted, nil)", mask, err)
		}
		var hdr connect.Header
		mask, err = ExtractFieldMask(&hdr)
		if err != nil || !mask.IsOmitted() {
			t.Fatalf("ExtractFieldMask(empty) = (%v, %v), want (omitted, nil)", mask, err)
		}
	})

	t.Run("empty, single, multi-value, custom header, and parse options", func(t *testing.T) {
		var hdr connect.Header
		hdr.Set(HeaderFieldMask, " \t ")
		mask, err := ExtractFieldMask(&hdr)
		if err != nil || !mask.IsEmpty() {
			t.Fatalf("ExtractFieldMask(whitespace) = (%v, %v), want (empty, nil)", mask, err)
		}

		hdr = connect.Header{}
		hdr.Add(HeaderFieldMask, " title ")
		hdr.Add(HeaderFieldMask, "author.name")
		mask, err = ExtractFieldMask(&hdr, FieldMaskOptions{})
		if err != nil {
			t.Fatalf("ExtractFieldMask(multi) error = %v", err)
		}
		if want := fields.MustParse("title,author.name"); !mask.Equal(want) {
			t.Fatalf("ExtractFieldMask(multi) = %v, want %v", mask, want)
		}

		hdr = connect.Header{}
		hdr.Set("X-Custom-Mask", "labels.`env`")
		mask, err = ExtractFieldMask(&hdr, FieldMaskOptions{
			Header:       "X-Custom-Mask",
			ParseOptions: fields.ParseOptions{AllowMapKeys: true},
		})
		if err != nil {
			t.Fatalf("ExtractFieldMask(custom) error = %v", err)
		}
		if got := mask.String(); got != "labels.`env`" {
			t.Fatalf("mask.String() = %q, want labels.`env`", got)
		}
	})

	t.Run("SetFieldMask round-trip and validation", func(t *testing.T) {
		if err := SetFieldMask(nil, fields.MustParse("title")); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("SetFieldMask(nil) error = %v, want %v", err, ErrInvalidOption)
		}
		var hdr connect.Header
		if err := SetFieldMask(&hdr, fields.MustParse("title"), SetFieldMaskOptions{Header: "bad header"}); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("SetFieldMask(bad header) error = %v, want %v", err, ErrInvalidOption)
		}
		if err := SetFieldMask(&hdr, fields.MustParse("title"), SetFieldMaskOptions{}, SetFieldMaskOptions{}); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("SetFieldMask(multiple opts) error = %v, want %v", err, ErrInvalidOption)
		}

		masks := []fields.Mask{
			fields.MustParse("title,author.name"),
			fields.Wildcard(),
			fields.Empty(),
			fields.Omitted(),
		}
		for _, want := range masks {
			if err := SetFieldMask(&hdr, want, SetFieldMaskOptions{Header: "X-Mask"}); err != nil {
				t.Fatalf("SetFieldMask(%v) error = %v", want, err)
			}
			got, err := ExtractFieldMask(&hdr, FieldMaskOptions{Header: "X-Mask"})
			if err != nil {
				t.Fatalf("ExtractFieldMask(%v) error = %v", want, err)
			}
			if !got.Equal(want) {
				t.Errorf("round-trip mask = %v, want %v", got, want)
			}
		}
		if hdr.Has("X-Mask") {
			t.Errorf("expected Omitted mask to delete header")
		}
	})

	t.Run("option and input validation errors", func(t *testing.T) {
		var hdr connect.Header
		hdr.Set(HeaderFieldMask, "title")

		optTests := []struct {
			name string
			opts []FieldMaskOptions
		}{
			{"invalid header name", []FieldMaskOptions{{Header: "bad header"}}},
			{"negative max length", []FieldMaskOptions{{MaxLength: -1}}},
			{"invalid domain", []FieldMaskOptions{{ErrorDomain: "bad domain"}}},
			{"invalid nested ParseOptions", []FieldMaskOptions{{ParseOptions: fields.ParseOptions{MaxPaths: -1}}}},
			{"multiple option structs", []FieldMaskOptions{{}, {}}},
		}
		for _, tt := range optTests {
			t.Run(tt.name, func(t *testing.T) {
				if _, err := ExtractFieldMask(&hdr, tt.opts...); !errors.Is(err, ErrInvalidOption) {
					t.Fatalf("ExtractFieldMask() error = %v, want %v", err, ErrInvalidOption)
				}
			})
		}

		hdr = connect.Header{}
		hdr.Set(HeaderFieldMask, "abcdef")
		_, err := ExtractFieldMask(&hdr, FieldMaskOptions{MaxLength: 5, ErrorDomain: "api.example.com"})
		if !errors.Is(err, ErrFieldMaskTooLong) {
			t.Fatalf("single too long error = %v, want %v", err, ErrFieldMaskTooLong)
		}
		if statusErr, ok := aipstatus.FromError(err); !ok || statusErr.ErrorInfo().Domain != "api.example.com" || statusErr.ErrorInfo().Reason != ReasonFieldMaskTooLong {
			t.Errorf("unexpected status error: %v", err)
		}

		hdr = connect.Header{}
		hdr.Add(HeaderFieldMask, "abc")
		hdr.Add(HeaderFieldMask, "def")
		if _, err := ExtractFieldMask(&hdr, FieldMaskOptions{MaxLength: 6}); !errors.Is(err, ErrFieldMaskTooLong) {
			t.Fatalf("multi too long error = %v, want %v", err, ErrFieldMaskTooLong)
		}
		if mask, err := ExtractFieldMask(&hdr, FieldMaskOptions{MaxLength: 7}); err != nil || !mask.Equal(fields.MustParse("abc,def")) {
			t.Fatalf("multi exact max length = (%v, %v), want (abc,def, nil)", mask, err)
		}

		hdr = connect.Header{}
		hdr.Set(HeaderFieldMask, "   abc   ")
		if _, err := ExtractFieldMask(&hdr, FieldMaskOptions{MaxLength: 5}); !errors.Is(err, ErrFieldMaskTooLong) {
			t.Fatalf("single OWS-padded too long error = %v, want %v", err, ErrFieldMaskTooLong)
		}
		if mask, err := ExtractFieldMask(&hdr, FieldMaskOptions{MaxLength: 9}); err != nil || !mask.Equal(fields.MustParse("abc")) {
			t.Fatalf("single OWS-padded exact max length = (%v, %v), want (abc, nil)", mask, err)
		}

		hdr = connect.Header{}
		hdr.Add(HeaderFieldMask, "  a  ")
		hdr.Add(HeaderFieldMask, "  b  ")
		if _, err := ExtractFieldMask(&hdr, FieldMaskOptions{MaxLength: 10}); !errors.Is(err, ErrFieldMaskTooLong) {
			t.Fatalf("multi OWS-padded too long error = %v, want %v", err, ErrFieldMaskTooLong)
		}
		if mask, err := ExtractFieldMask(&hdr, FieldMaskOptions{MaxLength: 11}); err != nil || !mask.Equal(fields.MustParse("a,b")) {
			t.Fatalf("multi OWS-padded exact max length = (%v, %v), want (a,b, nil)", mask, err)
		}

		hdr = connect.Header{}
		hdr.Set(HeaderFieldMask, "title,\xff")
		if _, err := ExtractFieldMask(&hdr); !errors.Is(err, ErrInvalidUTF8) {
			t.Fatalf("invalid UTF-8 error = %v, want %v", err, ErrInvalidUTF8)
		}

		hdr = connect.Header{}
		hdr.Set(HeaderFieldMask, "title..bad")
		if _, err := ExtractFieldMask(&hdr); !errors.Is(err, fields.ErrInvalidSyntax) {
			t.Fatalf("invalid syntax error = %v, want %v", err, fields.ErrInvalidSyntax)
		}
	})
}

func TestAcceptLanguages(t *testing.T) {
	enUS := codes.MustParseLanguage("en-US")
	frFR := codes.MustParseLanguage("fr-FR")
	langCmp := cmp.Comparer(func(a, b codes.Language) bool { return a == b })

	t.Run("nil and absent header return nil", func(t *testing.T) {
		if prefs, err := AcceptLanguages(nil, LocaleOptions{}); err != nil || prefs != nil {
			t.Errorf("AcceptLanguages(nil) = (%v, %v), want (nil, nil)", prefs, err)
		}
		var hdr connect.Header
		if prefs, err := AcceptLanguages(&hdr); err != nil || prefs != nil {
			t.Errorf("AcceptLanguages(empty) = (%v, %v), want (nil, nil)", prefs, err)
		}
	})

	t.Run("multi-header join respects overflow-safe length bounds", func(t *testing.T) {
		var hdr connect.Header
		hdr.Add(HeaderAcceptLanguage, "fr-FR;q=0.8")
		hdr.Add(HeaderAcceptLanguage, "en-US;q=0.9")

		prefs, err := AcceptLanguages(&hdr)
		if err != nil {
			t.Fatalf("AcceptLanguages() error = %v", err)
		}
		want := []codes.LanguagePreference{
			{Language: enUS, Quality: 0.9},
			{Language: frFR, Quality: 0.8},
		}
		if diff := cmp.Diff(want, prefs, langCmp); diff != "" {
			t.Fatalf("prefs mismatch (-want +got):\n%s", diff)
		}

		_, err = AcceptLanguages(&hdr, LocaleOptions{MaxLength: 20, ErrorDomain: "api.example.com"})
		if !errors.Is(err, codes.ErrAcceptLanguageTooLong) {
			t.Fatalf("multi too long error = %v, want %v", err, codes.ErrAcceptLanguageTooLong)
		}
		info, _ := aipstatus.DetailAs[aipstatus.ErrorInfo](err)
		if info.Reason != codes.ReasonAcceptLanguageTooLong || info.Domain != "api.example.com" || info.Metadata["max_length"] != "20" {
			t.Errorf("ErrorInfo = %+v", info)
		}
		br, ok := aipstatus.DetailAs[aipstatus.BadRequest](err)
		if !ok || len(br.FieldViolations) != 1 || br.FieldViolations[0].Field != HeaderAcceptLanguage {
			t.Errorf("BadRequest = %+v", br)
		}
	})

	t.Run("forwards options and codes sentinels", func(t *testing.T) {
		var hdr connect.Header
		hdr.Set(HeaderAcceptLanguage, "bad_tag, fr-FR;q=0.7")
		prefs, err := AcceptLanguages(&hdr, LocaleOptions{IgnoreInvalid: true})
		if err != nil {
			t.Fatalf("AcceptLanguages(ignore) error = %v", err)
		}
		if diff := cmp.Diff([]codes.LanguagePreference{{Language: frFR, Quality: 0.7}}, prefs, langCmp); diff != "" {
			t.Fatalf("prefs mismatch (-want +got):\n%s", diff)
		}

		hdr.Set(HeaderAcceptLanguage, "en-US, fr-FR")
		if _, err := AcceptLanguages(&hdr, LocaleOptions{MaxItems: 1}); !errors.Is(err, codes.ErrTooManyLanguages) {
			t.Fatalf("item limit error = %v, want %v", err, codes.ErrTooManyLanguages)
		}
		hdr.Set(HeaderAcceptLanguage, "en-US\xff")
		if _, err := AcceptLanguages(&hdr); !errors.Is(err, codes.ErrInvalidUTF8) {
			t.Fatalf("UTF-8 error = %v, want %v", err, codes.ErrInvalidUTF8)
		}
		hdr.Set(HeaderAcceptLanguage, strings.Repeat("a", 10))
		if _, err := AcceptLanguages(&hdr, LocaleOptions{MaxLength: 5}); !errors.Is(err, codes.ErrAcceptLanguageTooLong) {
			t.Fatalf("length limit error = %v, want %v", err, codes.ErrAcceptLanguageTooLong)
		}
	})

	t.Run("invalid locale options", func(t *testing.T) {
		var hdr connect.Header
		hdr.Set(HeaderAcceptLanguage, "en-US")
		for _, opts := range [][]LocaleOptions{
			{{MaxLength: -1}},
			{{MaxItems: -1}},
			{{ErrorDomain: "bad domain"}},
			{{}, {}},
		} {
			if _, err := AcceptLanguages(&hdr, opts...); !errors.Is(err, ErrInvalidOption) {
				t.Errorf("AcceptLanguages(%+v) error = %v, want %v", opts, err, ErrInvalidOption)
			}
		}
	})
}

func TestRequestLocaleAndSetAcceptLanguage(t *testing.T) {
	enUS := codes.MustParseLanguage("en-US")
	frFR := codes.MustParseLanguage("fr-FR")

	tests := []struct {
		name      string
		header    string
		supported []codes.Language
		want      codes.Language
		wantOK    bool
	}{
		{"exact match", "fr-FR, en-US;q=0.5", []codes.Language{enUS, frFR}, frFR, true},
		{"subtag prefix", "fr;q=0.9, en-US;q=0.5", []codes.Language{enUS, frFR}, frFR, true},
		{"q=0 exclusion beats wildcard", "fr-FR;q=0, *;q=0.5", []codes.Language{frFR, enUS}, enUS, true},
		{"empty header returns fallback", "", []codes.Language{enUS, frFR}, enUS, false},
		{"empty supported returns fallback", "fr-FR", nil, enUS, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var hdr connect.Header
			if tt.header != "" {
				hdr.Set(HeaderAcceptLanguage, tt.header)
			}
			got, ok, err := RequestLocale(&hdr, tt.supported, enUS)
			if err != nil {
				t.Fatalf("RequestLocale() error = %v", err)
			}
			if got != tt.want || ok != tt.wantOK {
				t.Fatalf("RequestLocale(%q) = (%v, %v), want (%v, %v)", tt.header, got, ok, tt.want, tt.wantOK)
			}
		})
	}

	var badHdr connect.Header
	badHdr.Set(HeaderAcceptLanguage, "bad_tag")
	if _, _, err := RequestLocale(&badHdr, []codes.Language{enUS}, enUS); !errors.Is(err, codes.ErrInvalidAcceptLanguage) {
		t.Fatalf("RequestLocale(invalid) = %v, want %v", err, codes.ErrInvalidAcceptLanguage)
	}
	if _, _, err := RequestLocale(&badHdr, []codes.Language{enUS}, enUS, LocaleOptions{}, LocaleOptions{}); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("RequestLocale(multiple opts) = %v, want %v", err, ErrInvalidOption)
	}

	t.Run("SetAcceptLanguage validation and round-trip", func(t *testing.T) {
		if err := SetAcceptLanguage(nil, frFR); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("SetAcceptLanguage(nil) error = %v, want %v", err, ErrInvalidOption)
		}
		var hdr connect.Header
		if err := SetAcceptLanguage(&hdr, frFR, codes.Language{}); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("SetAcceptLanguage(zero) error = %v, want %v", err, ErrInvalidOption)
		}
		if err := SetAcceptLanguage(&hdr, frFR); err != nil {
			t.Fatalf("SetAcceptLanguage(single) error = %v", err)
		}
		if got := hdr.Get(HeaderAcceptLanguage); got != "fr-FR" {
			t.Fatalf("header = %q, want fr-FR", got)
		}
		if err := SetAcceptLanguage(&hdr, frFR, enUS); err != nil {
			t.Fatalf("SetAcceptLanguage(multi) error = %v", err)
		}
		if got := hdr.Get(HeaderAcceptLanguage); got != "fr-FR, en-US" {
			t.Fatalf("header = %q, want \"fr-FR, en-US\"", got)
		}
		locale, matched, err := RequestLocale(&hdr, []codes.Language{enUS, frFR}, enUS)
		if err != nil || !matched || locale != frFR {
			t.Fatalf("RequestLocale() = (%v, %v, %v), want (%v, true, nil)", locale, matched, err, frFR)
		}
		if err := SetAcceptLanguage(&hdr); err != nil {
			t.Fatalf("SetAcceptLanguage(clear) error = %v", err)
		}
		if hdr.Has(HeaderAcceptLanguage) {
			t.Errorf("expected empty SetAcceptLanguage to delete header")
		}
	})
}

func BenchmarkExtractFieldMask(b *testing.B) {
	var hdr connect.Header
	hdr.Set(HeaderFieldMask, "name,title,author.display_name,create_time")

	b.ReportAllocs()
	for b.Loop() {
		mask, err := ExtractFieldMask(&hdr)
		if err != nil || mask.IsOmitted() {
			b.Fatal(err)
		}
	}
}

func BenchmarkRequestLocale(b *testing.B) {
	enUS := codes.MustParseLanguage("en-US")
	frFR := codes.MustParseLanguage("fr-FR")
	supported := []codes.Language{enUS, frFR}

	var hdr connect.Header
	hdr.Set(HeaderAcceptLanguage, "fr-CA, fr;q=0.9, en-US;q=0.8")

	b.ReportAllocs()
	for b.Loop() {
		locale, matched, err := RequestLocale(&hdr, supported, enUS)
		if err != nil || !matched || locale != frFR {
			b.Fatalf("RequestLocale() = (%v, %v, %v)", locale, matched, err)
		}
	}
}
