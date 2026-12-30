package codes_test

import (
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/codes"
)

func TestParseAcceptLanguageOptions(t *testing.T) {
	tests := []struct {
		name string
		opts []codes.AcceptLanguageOptions
	}{
		{"multiple option structs", []codes.AcceptLanguageOptions{{}, {}}},
		{"negative max length", []codes.AcceptLanguageOptions{{MaxLength: -1}}},
		{"negative max items", []codes.AcceptLanguageOptions{{MaxItems: -1}}},
		{"whitespace field", []codes.AcceptLanguageOptions{{Field: "   "}}},
		{"invalid UTF-8 field", []codes.AcceptLanguageOptions{{Field: "\xff"}}},
		{"invalid error domain with space", []codes.AcceptLanguageOptions{{ErrorDomain: "bad domain"}}},
		{"invalid error domain non-ASCII", []codes.AcceptLanguageOptions{{ErrorDomain: "café.example.com"}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := codes.ParseAcceptLanguage("en-US", tt.opts...)
			assertInvalidOption(t, err)
		})
	}
}

func TestParseAcceptLanguage(t *testing.T) {
	enUS := codes.MustParseLanguage("en-US")
	en := codes.MustParseLanguage("en")
	frCH := codes.MustParseLanguage("fr-CH")
	fr := codes.MustParseLanguage("fr")
	de := codes.MustParseLanguage("de")
	langCmp := cmp.Comparer(func(a, b codes.Language) bool { return a == b })

	validTests := []struct {
		name   string
		header string
		opts   []codes.AcceptLanguageOptions
		want   []codes.LanguagePreference
	}{
		{"empty", "", nil, nil},
		{"whitespace only", " \t  ", nil, nil},
		{"commas only", " , , ", nil, nil},
		{
			name:   "sorted by descending quality preserving tie order",
			header: "fr-CH, fr;q=0.9, en;q=0.8, de;q=0.8, *;q=0.5",
			want: []codes.LanguagePreference{
				{Language: frCH, Quality: 1.0},
				{Language: fr, Quality: 0.9},
				{Language: en, Quality: 0.8},
				{Language: de, Quality: 0.8},
				{Wildcard: true, Quality: 0.5},
			},
		},
		{
			name:   "uppercase Q and RFC 9110 qvalue edge forms",
			header: "en-US;Q=1.000, fr;q=1., de;q=0.25, en;q=0., *;q=0",
			want: []codes.LanguagePreference{
				{Language: enUS, Quality: 1.0},
				{Language: fr, Quality: 1.0},
				{Language: de, Quality: 0.25},
				{Language: en, Quality: 0.0},
				{Wildcard: true, Quality: 0.0},
			},
		},
		{
			name:   "ignores empty comma elements and trims OWS",
			header: " , en-us , , fr ; q=0.5 , ",
			want: []codes.LanguagePreference{
				{Language: enUS, Quality: 1.0},
				{Language: fr, Quality: 0.5},
			},
		},
		{
			name:   "zero value options struct uses defaults",
			header: "en-US",
			opts:   []codes.AcceptLanguageOptions{{}},
			want:   []codes.LanguagePreference{{Language: enUS, Quality: 1.0}},
		},
		{
			name:   "ignore invalid entries skips malformed items",
			header: ";q=0.5, bad_tag, en-US;q=0.7, fr;q=9.9, de;q=0.5;extra=1",
			opts:   []codes.AcceptLanguageOptions{{IgnoreInvalid: true}},
			want:   []codes.LanguagePreference{{Language: enUS, Quality: 0.7}},
		},
		{
			name:   "ignore invalid entries returns nil when all invalid",
			header: "bad_tag, ;q=0.5",
			opts:   []codes.AcceptLanguageOptions{{IgnoreInvalid: true}},
			want:   nil,
		},
	}

	for _, tt := range validTests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := codes.ParseAcceptLanguage(tt.header, tt.opts...)
			if err != nil {
				t.Fatalf("ParseAcceptLanguage(%q) unexpected error = %v", tt.header, err)
			}
			if diff := cmp.Diff(tt.want, got, langCmp); diff != "" {
				t.Errorf("ParseAcceptLanguage(%q) mismatch (-want +got):\n%s", tt.header, diff)
			}
		})
	}

	invalidEntryTests := []struct {
		name     string
		header   string
		wantMeta map[string]string
	}{
		{"empty language part", ";q=0.5", map[string]string{"entry": ";q=0.5", "language": ""}},
		{"invalid language tag", "en_US;q=0.8", map[string]string{"entry": "en_US;q=0.8", "language": "en_US"}},
		{"extra semicolon parameter", "en-US;q=0.8;level=1", map[string]string{"entry": "en-US;q=0.8;level=1", "language": "en-US"}},
		{"quality above 1", "en-US;q=1.001", map[string]string{"entry": "en-US;q=1.001", "language": "en-US"}},
		{"quality 1 with nonzero decimal", "en-US;q=1.1", map[string]string{"entry": "en-US;q=1.1", "language": "en-US"}},
		{"too many decimal digits", "en-US;q=0.1234", map[string]string{"entry": "en-US;q=0.1234", "language": "en-US"}},
		{"non-digit decimal", "en-US;q=0.1a", map[string]string{"entry": "en-US;q=0.1a", "language": "en-US"}},
		{"spaces around equals", "en-US;q = 0.5", map[string]string{"entry": "en-US;q = 0.5", "language": "en-US"}},
		{"wrong parameter name", "en-US;v=0.5", map[string]string{"entry": "en-US;v=0.5", "language": "en-US"}},
		{"negative quality", "en-US;q=-0.5", map[string]string{"entry": "en-US;q=-0.5", "language": "en-US"}},
		{"bare q=", "en-US;q=", map[string]string{"entry": "en-US;q=", "language": "en-US"}},
	}

	for _, tt := range invalidEntryTests {
		t.Run("invalid_"+tt.name, func(t *testing.T) {
			_, err := codes.ParseAcceptLanguage(tt.header, codes.AcceptLanguageOptions{
				Field:       "Accept-Language",
				ErrorDomain: "api.example.com",
			})
			assertStatusError(t, err, codes.ReasonInvalidAcceptLanguage, codes.ErrInvalidAcceptLanguage, "Accept-Language", "api.example.com")
			info, _ := aipstatus.DetailAs[aipstatus.ErrorInfo](err)
			if diff := cmp.Diff(tt.wantMeta, info.Metadata); diff != "" {
				t.Errorf("ErrorInfo.Metadata mismatch (-want +got):\n%s", diff)
			}
		})
	}

	t.Run("bounds and UTF-8 enforced before parsing even with IgnoreInvalid", func(t *testing.T) {
		_, err := codes.ParseAcceptLanguage(strings.Repeat("a", 11), codes.AcceptLanguageOptions{
			MaxLength:     10,
			IgnoreInvalid: true,
			Field:         "Accept-Language",
		})
		assertStatusError(t, err, codes.ReasonAcceptLanguageTooLong, codes.ErrAcceptLanguageTooLong, "Accept-Language", "")
		info, _ := aipstatus.DetailAs[aipstatus.ErrorInfo](err)
		if info.Metadata["max_length"] != "10" {
			t.Errorf("max_length = %q, want 10", info.Metadata["max_length"])
		}

		_, err = codes.ParseAcceptLanguage(string([]byte{0xff}), codes.AcceptLanguageOptions{
			IgnoreInvalid: true,
		})
		assertStatusError(t, err, codes.ReasonInvalidUTF8, codes.ErrInvalidUTF8, "", "")

		_, err = codes.ParseAcceptLanguage("bad_tag, en, fr", codes.AcceptLanguageOptions{
			MaxItems: 2,
		})
		assertStatusError(t, err, codes.ReasonTooManyLanguages, codes.ErrTooManyLanguages, "", "")
		info, _ = aipstatus.DetailAs[aipstatus.ErrorInfo](err)
		if info.Metadata["max_items"] != "2" {
			t.Errorf("max_items = %q, want 2", info.Metadata["max_items"])
		}

		_, err = codes.ParseAcceptLanguage("bad_1, bad_2, en", codes.AcceptLanguageOptions{
			MaxItems:      2,
			IgnoreInvalid: true,
		})
		if !errors.Is(err, codes.ErrTooManyLanguages) {
			t.Fatalf("got %v, want %v", err, codes.ErrTooManyLanguages)
		}
	})
}

func TestNegotiateLanguage(t *testing.T) {
	en := codes.MustParseLanguage("en")
	enUS := codes.MustParseLanguage("en-US")
	enGB := codes.MustParseLanguage("en-GB")
	fr := codes.MustParseLanguage("fr")
	frFR := codes.MustParseLanguage("fr-FR")
	frCA := codes.MustParseLanguage("fr-CA")
	zhHans := codes.MustParseLanguage("zh-Hans")
	zhHansCN := codes.MustParseLanguage("zh-Hans-CN")
	zhHant := codes.MustParseLanguage("zh-Hant")

	tests := []struct {
		name      string
		prefs     []codes.LanguagePreference
		supported []codes.Language
		fallback  codes.Language
		want      codes.Language
		wantMatch bool
	}{
		{
			name:      "empty prefs falls back",
			prefs:     nil,
			supported: []codes.Language{enUS, frFR},
			fallback:  enUS,
			want:      enUS,
			wantMatch: false,
		},
		{
			name:      "empty supported falls back",
			prefs:     []codes.LanguagePreference{{Language: frFR, Quality: 1.0}},
			supported: nil,
			fallback:  enUS,
			want:      enUS,
			wantMatch: false,
		},
		{
			name:      "exact match highest q",
			prefs:     []codes.LanguagePreference{{Language: enUS, Quality: 0.8}, {Language: frFR, Quality: 0.9}},
			supported: []codes.Language{enUS, frFR},
			fallback:  enUS,
			want:      frFR,
			wantMatch: true,
		},
		{
			name:      "q=0 prefix excludes language from wildcard",
			prefs:     []codes.LanguagePreference{{Language: fr, Quality: 0}, {Wildcard: true, Quality: 0.5}},
			supported: []codes.Language{frFR, enUS},
			fallback:  frFR,
			want:      enUS,
			wantMatch: true,
		},
		{
			name:      "specific q=0 overrides prefix",
			prefs:     []codes.LanguagePreference{{Language: frCA, Quality: 0}, {Language: fr, Quality: 0.8}},
			supported: []codes.Language{frCA, frFR},
			fallback:  enUS,
			want:      frFR,
			wantMatch: true,
		},
		{
			name:      "specific q=0 does not exclude sibling via wildcard",
			prefs:     []codes.LanguagePreference{{Language: enUS, Quality: 0}, {Wildcard: true, Quality: 0.5}},
			supported: []codes.Language{enUS, enGB},
			fallback:  enUS,
			want:      enGB,
			wantMatch: true,
		},
		{
			name:      "specific positive overrides wildcard exclusion",
			prefs:     []codes.LanguagePreference{{Language: frFR, Quality: 0.9}, {Wildcard: true, Quality: 0}},
			supported: []codes.Language{enUS, frFR},
			fallback:  enUS,
			want:      frFR,
			wantMatch: true,
		},
		{
			name:      "equal specificity q=0 beats positive before and after",
			prefs:     []codes.LanguagePreference{{Language: frFR, Quality: 0.8}, {Language: frFR, Quality: 0}, {Language: frFR, Quality: 0.9}},
			supported: []codes.Language{frFR},
			fallback:  enUS,
			want:      enUS,
			wantMatch: false,
		},
		{
			name:      "wildcard q=0 rejects all unmatched",
			prefs:     []codes.LanguagePreference{{Wildcard: true, Quality: 0}},
			supported: []codes.Language{enUS, frFR},
			fallback:  enUS,
			want:      enUS,
			wantMatch: false,
		},
		{
			name:      "truncation beats sibling",
			prefs:     []codes.LanguagePreference{{Language: enGB, Quality: 1.0}},
			supported: []codes.Language{enUS, en},
			fallback:  frFR,
			want:      en,
			wantMatch: true,
		},
		{
			name:      "sibling region fallback when no exact or base",
			prefs:     []codes.LanguagePreference{{Language: enGB, Quality: 1.0}},
			supported: []codes.Language{frFR, enUS},
			fallback:  frFR,
			want:      enUS,
			wantMatch: true,
		},
		{
			name:      "different scripts do not match",
			prefs:     []codes.LanguagePreference{{Language: zhHans, Quality: 1.0}},
			supported: []codes.Language{zhHant},
			fallback:  enUS,
			want:      enUS,
			wantMatch: false,
		},
		{
			name:      "prefix zh-Hans matches zh-Hans-CN",
			prefs:     []codes.LanguagePreference{{Language: zhHans, Quality: 1.0}},
			supported: []codes.Language{zhHant, zhHansCN},
			fallback:  enUS,
			want:      zhHansCN,
			wantMatch: true,
		},
		{
			name:      "truncation zh-Hans-CN matches zh-Hans",
			prefs:     []codes.LanguagePreference{{Language: zhHansCN, Quality: 1.0}},
			supported: []codes.Language{zhHant, zhHans},
			fallback:  enUS,
			want:      zhHans,
			wantMatch: true,
		},
		{
			name:      "exact beats prefix at equal q",
			prefs:     []codes.LanguagePreference{{Language: fr, Quality: 0.8}, {Language: frFR, Quality: 0.8}},
			supported: []codes.Language{frCA, frFR},
			fallback:  enUS,
			want:      frFR,
			wantMatch: true,
		},
		{
			name:      "tie breaks by earlier prefs then earlier supported",
			prefs:     []codes.LanguagePreference{{Language: frFR, Quality: 0.8}, {Language: enUS, Quality: 0.8}},
			supported: []codes.Language{enUS, frFR},
			fallback:  en,
			want:      frFR,
			wantMatch: true,
		},
		{
			name: "defensive handling of NaN, negative, clamped >1, and zero languages",
			prefs: []codes.LanguagePreference{
				{Language: codes.Language{}, Quality: 1.0},
				{Language: frFR, Quality: math.NaN()},
				{Language: enGB, Quality: -0.5},
				{Language: enUS, Quality: 2.0},
			},
			supported: []codes.Language{{}, frFR, enGB, enUS},
			fallback:  frFR,
			want:      enUS,
			wantMatch: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, matched := codes.NegotiateLanguage(tt.prefs, tt.supported, tt.fallback)
			if got != tt.want || matched != tt.wantMatch {
				t.Errorf("NegotiateLanguage() = (%v, %v), want (%v, %v)", got, matched, tt.want, tt.wantMatch)
			}
		})
	}
}

func BenchmarkParseAcceptLanguage(b *testing.B) {
	const header = "fr-CH, fr;q=0.9, en-US;q=0.8, en;q=0.7, *;q=0.5"
	b.ReportAllocs()
	for b.Loop() {
		prefs, err := codes.ParseAcceptLanguage(header)
		if err != nil || len(prefs) != 5 {
			b.Fatalf("ParseAcceptLanguage() = (%v, %v)", prefs, err)
		}
	}
}

func BenchmarkNegotiateLanguage(b *testing.B) {
	prefs, err := codes.ParseAcceptLanguage("fr-CH, fr;q=0.9, en-US;q=0.8, en;q=0.7, *;q=0.5")
	if err != nil {
		b.Fatal(err)
	}
	enUS := codes.MustParseLanguage("en-US")
	supported := []codes.Language{
		enUS,
		codes.MustParseLanguage("de-DE"),
		codes.MustParseLanguage("fr-FR"),
		codes.MustParseLanguage("es-ES"),
	}

	b.ReportAllocs()
	for b.Loop() {
		lang, ok := codes.NegotiateLanguage(prefs, supported, enUS)
		if !ok || lang.String() != "fr-FR" {
			b.Fatalf("NegotiateLanguage() = (%v, %v)", lang, ok)
		}
	}
}
