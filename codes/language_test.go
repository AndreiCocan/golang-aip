package codes_test

import (
	"errors"
	"testing"

	"github.com/AndreiCocan/golang-aip/codes"
)

func TestParseLanguage(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		opts       []codes.LanguageOptions
		wantTag    string
		wantBase   string
		wantScript string
		wantRegion string
		wantErr    error
		wantReason string
		wantOptErr bool
	}{
		{name: "simple en", input: "en", wantTag: "en", wantBase: "en"},
		{name: "en-US", input: "en-US", wantTag: "en-US", wantBase: "en", wantRegion: "US"},
		{name: "en-gb canonicalized", input: "en-gb", wantTag: "en-GB", wantBase: "en", wantRegion: "GB"},
		{name: "zh-Hans-CN", input: "zh-Hans-CN", wantTag: "zh-Hans-CN", wantBase: "zh", wantScript: "Hans", wantRegion: "CN"},
		{name: "suppress default script en-Latn-US", input: "en-Latn-US", wantTag: "en-US", wantBase: "en", wantRegion: "US"},
		{name: "preserve script with DisableSuppressScript", input: "en-Latn-US", opts: []codes.LanguageOptions{{DisableSuppressScript: true}}, wantTag: "en-Latn-US", wantBase: "en", wantScript: "Latn", wantRegion: "US"},
		{name: "canonicalize deprecated iw to he", input: "iw", wantTag: "he", wantBase: "he"},
		{name: "canonicalize deprecated in to id", input: "in", wantTag: "id", wantBase: "id"},
		{name: "canonicalize deprecated en-BU to en-MM", input: "en-BU", wantTag: "en-MM", wantBase: "en", wantRegion: "MM"},
		{name: "preserve deprecated iw", input: "iw", opts: []codes.LanguageOptions{{DisableCanonicalizeDeprecated: true}}, wantTag: "iw", wantBase: "iw"},
		{name: "preserve deprecated and script", input: "iw-Hebr-IL", opts: []codes.LanguageOptions{{DisableCanonicalizeDeprecated: true}, {DisableSuppressScript: true}}, wantTag: "iw-Hebr-IL", wantBase: "iw", wantScript: "Hebr", wantRegion: "IL"},
		{name: "und has empty base", input: "und", wantTag: "und"},
		{name: "private use extension", input: "en-x-custom", wantTag: "en-x-custom", wantBase: "en"},
		{name: "case-sensitive accepts canonical", input: "zh-Hans-CN", opts: []codes.LanguageOptions{{CaseSensitive: true}}, wantTag: "zh-Hans-CN", wantBase: "zh", wantScript: "Hans", wantRegion: "CN"},
		{name: "case-sensitive rejects en-gb", input: "en-gb", opts: []codes.LanguageOptions{{CaseSensitive: true}}, wantErr: codes.ErrInvalidLanguage, wantReason: codes.ReasonInvalidLanguage},
		{name: "case-sensitive rejects EN-US", input: "EN-US", opts: []codes.LanguageOptions{{CaseSensitive: true}}, wantErr: codes.ErrInvalidLanguage, wantReason: codes.ReasonInvalidLanguage},
		{name: "case-sensitive rejects zh-hans-CN", input: "zh-hans-CN", opts: []codes.LanguageOptions{{CaseSensitive: true}}, wantErr: codes.ErrInvalidLanguage, wantReason: codes.ReasonInvalidLanguage},
		{name: "case-sensitive rejects en-x-Custom", input: "en-x-Custom", opts: []codes.LanguageOptions{{CaseSensitive: true}}, wantErr: codes.ErrInvalidLanguage, wantReason: codes.ReasonInvalidLanguage},
		{name: "reject underscore en_US", input: "en_US", wantErr: codes.ErrInvalidLanguage, wantReason: codes.ReasonInvalidLanguage},
		{name: "reject leading whitespace", input: " en", wantErr: codes.ErrInvalidLanguage, wantReason: codes.ReasonInvalidLanguage},
		{name: "reject trailing whitespace", input: "en ", wantErr: codes.ErrInvalidLanguage, wantReason: codes.ReasonInvalidLanguage},
		{name: "reject leading hyphen", input: "-en", wantErr: codes.ErrInvalidLanguage, wantReason: codes.ReasonInvalidLanguage},
		{name: "reject trailing hyphen", input: "en-", wantErr: codes.ErrInvalidLanguage, wantReason: codes.ReasonInvalidLanguage},
		{name: "reject double hyphen", input: "en--US", wantErr: codes.ErrInvalidLanguage, wantReason: codes.ReasonInvalidLanguage},
		{name: "reject empty", input: "", wantErr: codes.ErrInvalidLanguage, wantReason: codes.ReasonInvalidLanguage},
		{name: "reject unknown subtag zzz", input: "zzz", wantErr: codes.ErrInvalidLanguage, wantReason: codes.ReasonInvalidLanguage},
		{name: "reject unknown region en-000", input: "en-000", wantErr: codes.ErrInvalidLanguage, wantReason: codes.ReasonInvalidLanguage},
		{name: "reject unknown script en-Xxxx", input: "en-Xxxx", wantErr: codes.ErrInvalidLanguage, wantReason: codes.ReasonInvalidLanguage},
		{name: "reject invalid UTF-8", input: "en-\xff", wantErr: codes.ErrInvalidUTF8, wantReason: codes.ReasonInvalidUTF8},
		{name: "zero option struct", input: "en-US", opts: []codes.LanguageOptions{{}}, wantTag: "en-US", wantBase: "en", wantRegion: "US"},
		{name: "allowlist match after canonicalization", input: "iw", opts: []codes.LanguageOptions{{Allowed: []string{"en-US", "he"}}}, wantTag: "he", wantBase: "he"},
		{name: "allowlist miss", input: "fr-FR", opts: []codes.LanguageOptions{{Allowed: []string{"en-US", "de-CH"}}}, wantErr: codes.ErrNotAllowed, wantReason: codes.ReasonNotAllowed},
		{name: "allowlist respects DisableCanonicalizeDeprecated", input: "iw", opts: []codes.LanguageOptions{{DisableCanonicalizeDeprecated: true, Allowed: []string{"iw"}}}, wantTag: "iw", wantBase: "iw"},
		{name: "allowlist respects DisableSuppressScript", input: "en-Latn-US", opts: []codes.LanguageOptions{{DisableSuppressScript: true, Allowed: []string{"en-Latn-US"}}}, wantTag: "en-Latn-US", wantBase: "en", wantScript: "Latn", wantRegion: "US"},
		{name: "allowlist invalid entry fails", input: "en", opts: []codes.LanguageOptions{{Allowed: []string{"en", "en_US"}}}, wantOptErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := codes.ParseLanguage(tc.input, tc.opts...)
			if tc.wantOptErr {
				assertInvalidOption(t, err)
				return
			}
			if tc.wantErr != nil {
				assertStatusError(t, err, tc.wantReason, tc.wantErr, "", "")
				return
			}
			if err != nil {
				t.Fatalf("ParseLanguage(%q) unexpected error: %v", tc.input, err)
			}
			if got.String() != tc.wantTag {
				t.Errorf("String() = %q, want %q", got.String(), tc.wantTag)
			}
			if got.Base() != tc.wantBase {
				t.Errorf("Base() = %q, want %q", got.Base(), tc.wantBase)
			}
			if got.Script() != tc.wantScript {
				t.Errorf("Script() = %q, want %q", got.Script(), tc.wantScript)
			}
			if got.Region() != tc.wantRegion {
				t.Errorf("Region() = %q, want %q", got.Region(), tc.wantRegion)
			}
			if got.IsZero() {
				t.Error("IsZero() = true, want false")
			}
		})
	}
}

func TestLanguageZeroAndTextMarshaling(t *testing.T) {
	var zero codes.Language
	if !zero.IsZero() || zero.String() != "" || zero.Base() != "" || zero.Script() != "" || zero.Region() != "" {
		t.Fatalf("unexpected zero Language: %+v", zero)
	}
	b, err := zero.MarshalText()
	if err != nil || len(b) != 0 {
		t.Fatalf("zero.MarshalText() = (%q, %v), want empty nil", b, err)
	}

	lang := codes.MustParseLanguage("zh-Hans-CN")
	b, err = lang.MarshalText()
	if err != nil || string(b) != "zh-Hans-CN" {
		t.Fatalf("MarshalText() = (%q, %v), want zh-Hans-CN", b, err)
	}
	var decoded codes.Language
	if err := decoded.UnmarshalText(b); err != nil || decoded != lang {
		t.Fatalf("UnmarshalText(%q) = (%v, %v), want %v", b, decoded, err, lang)
	}
	if err := decoded.UnmarshalText(nil); err != nil || !decoded.IsZero() {
		t.Fatalf("UnmarshalText(nil) = (%v, %v), want zero", decoded, err)
	}
	if err := decoded.UnmarshalText([]byte("en_US")); !errors.Is(err, codes.ErrInvalidLanguage) {
		t.Errorf("UnmarshalText(en_US) = %v, want ErrInvalidLanguage", err)
	}

	var nilLang *codes.Language
	if err := nilLang.UnmarshalText([]byte("en-US")); !errors.Is(err, codes.ErrInvalidLanguage) {
		t.Errorf("nil.UnmarshalText() = %v, want ErrInvalidLanguage", err)
	}

	defer func() {
		if recover() == nil {
			t.Fatal("MustParseLanguage(invalid) did not panic")
		}
	}()
	codes.MustParseLanguage("en_US")
}

func BenchmarkParseLanguage(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		l, err := codes.ParseLanguage("en-US")
		if err != nil || l.String() != "en-US" {
			b.Fatal(err)
		}
	}
}
