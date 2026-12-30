package resourcename

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

func TestIDValidatorDefaultRFC1034(t *testing.T) {
	valid := []string{
		"a",
		"z",
		"ab",
		"a0",
		"a-b",
		"les-miserables",
		"vhugo1802",
		"a" + strings.Repeat("b", 62),
		"a50e8400-e29b-41d4-a716-446655440000",
		"a--b",
	}

	v := MustNewIDValidator()
	var zero IDValidator
	var nilValidator *IDValidator

	for _, id := range valid {
		t.Run("valid/"+id, func(t *testing.T) {
			if err := v.Validate(id); err != nil {
				t.Errorf("MustNewIDValidator().Validate(%q) = %v, want nil", id, err)
			}
			if err := zero.Validate(id); err != nil {
				t.Errorf("zero.Validate(%q) = %v, want nil", id, err)
			}
			if err := nilValidator.Validate(id); err != nil {
				t.Errorf("nil.Validate(%q) = %v, want nil", id, err)
			}
			if err := ValidateID(id); err != nil {
				t.Errorf("ValidateID(%q) = %v, want nil", id, err)
			}
		})
	}

	invalid := []struct {
		name           string
		id             string
		wantSentinel   error
		wantReason     string
		wantMetadata   map[string]string
		wantZeroParity bool
	}{
		{
			name:           "empty",
			id:             "",
			wantSentinel:   ErrIDEmpty,
			wantReason:     ReasonIDEmpty,
			wantZeroParity: true,
		},
		{
			name:           "invalid UTF-8",
			id:             "\xff",
			wantSentinel:   ErrInvalidUTF8,
			wantReason:     ReasonInvalidUTF8,
			wantZeroParity: true,
		},
		{
			name:           "invalid UTF-8 after ASCII",
			id:             "abc\xfe",
			wantSentinel:   ErrInvalidUTF8,
			wantReason:     ReasonInvalidUTF8,
			wantZeroParity: true,
		},
		{
			name:           "too long 64 chars",
			id:             "a" + strings.Repeat("b", 63),
			wantSentinel:   ErrIDTooLong,
			wantReason:     ReasonIDTooLong,
			wantMetadata:   map[string]string{"length": "64", "maxLength": "63"},
			wantZeroParity: true,
		},
		{
			name:         "leading digit",
			id:           "123abc",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintLeadingCharacter},
		},
		{
			name:         "UUID starting with digit",
			id:           "550e8400-e29b-41d4-a716-446655440000",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintLeadingCharacter},
		},
		{
			name:         "leading hyphen",
			id:           "-abc",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintLeadingCharacter},
		},
		{
			name:         "single hyphen",
			id:           "-",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintLeadingCharacter},
		},
		{
			name:         "trailing hyphen",
			id:           "abc-",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintTrailingCharacter},
		},
		{
			name:         "uppercase leading",
			id:           "Abc",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintLowercaseOnly},
		},
		{
			name:         "uppercase middle",
			id:           "aBc",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintLowercaseOnly},
		},
		{
			name:         "non-ASCII NFC",
			id:           "caf\u00e9",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintASCIIOnly},
		},
		{
			name:         "non-ASCII NFD rejected as ascii_only when Unicode disabled",
			id:           "cafe\u0301",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintASCIIOnly},
		},
		{
			name:         "slash",
			id:           "a/b",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintSlashNotAllowed},
		},
		{
			name:         "leading slash",
			id:           "/a",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintSlashNotAllowed},
		},
		{
			name:         "dot",
			id:           ".",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintDotSegment},
		},
		{
			name:         "double dot",
			id:           "..",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintDotSegment},
		},
		{
			name:         "space",
			id:           "a b",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintWhitespaceNotAllowed},
		},
		{
			name:         "tab",
			id:           "a\tb",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintWhitespaceNotAllowed},
		},
		{
			name:         "newline",
			id:           "a\nb",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintWhitespaceNotAllowed},
		},
		{
			name:         "NUL control",
			id:           "a\x00b",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintControlCharacter},
		},
		{
			name:         "DEL control",
			id:           "a\x7fb",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintControlCharacter},
		},
		{
			name:         "underscore disallowed by default",
			id:           "a_b",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintDisallowedCharacter},
		},
		{
			name:         "dot in middle disallowed by default",
			id:           "a.b",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintDisallowedCharacter},
		},
	}

	for _, tc := range invalid {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			err := v.Validate(tc.id)
			assertIDError(t, err, tc.wantSentinel, DefaultErrorDomain, tc.wantReason, tc.wantMetadata, "")

			if tc.wantZeroParity {
				assertIDError(t, zero.Validate(tc.id), tc.wantSentinel, DefaultErrorDomain, tc.wantReason, tc.wantMetadata, "")
				assertIDError(t, nilValidator.Validate(tc.id), tc.wantSentinel, DefaultErrorDomain, tc.wantReason, tc.wantMetadata, "")
			}
		})
	}
}

func TestIDValidatorOptions(t *testing.T) {
	tests := []struct {
		name         string
		opts         []IDOptions
		id           string
		wantSentinel error
		wantReason   string
		wantMetadata map[string]string
		wantDomain   string
		wantField    string
	}{
		{
			name: "zero options struct",
			opts: []IDOptions{{}},
			id:   "book-1",
		},
		{
			name: "RFC-1123 allows leading digit",
			opts: []IDOptions{{AllowLeadingDigit: true}},
			id:   "550e8400-e29b-41d4-a716-446655440000",
		},
		{
			name: "RFC-1123 single digit",
			opts: []IDOptions{{AllowLeadingDigit: true}},
			id:   "7",
		},
		{
			name:         "RFC-1123 still rejects leading hyphen",
			opts:         []IDOptions{{AllowLeadingDigit: true}},
			id:           "-123",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintLeadingCharacter},
		},
		{
			name: "AllowUppercase allows uppercase",
			opts: []IDOptions{{AllowUppercase: true}},
			id:   "Book-ID-42",
		},
		{
			name: "ExtraChars allows underscore in middle and trailing",
			opts: []IDOptions{{ExtraChars: "_"}},
			id:   "book_1_",
		},
		{
			name:         "ExtraChars still forbids leading punctuation",
			opts:         []IDOptions{{ExtraChars: "_"}},
			id:           "_book",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintLeadingCharacter},
		},
		{
			name: "ExtraChars multiple characters",
			opts: []IDOptions{{ExtraChars: "_.~"}},
			id:   "file_v1.2~beta",
		},
		{
			name:         "ExtraChars dot still rejects dot segments",
			opts:         []IDOptions{{ExtraChars: "."}},
			id:           "..",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintDotSegment},
		},
		{
			name:         "ExtraChars hyphen still rejects trailing hyphen",
			opts:         []IDOptions{{ExtraChars: "-"}},
			id:           "abc-",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintTrailingCharacter},
		},
		{
			name:         "ExtraChars uppercase does not bypass lowercaseOnly",
			opts:         []IDOptions{{ExtraChars: "A"}},
			id:           "aA",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintLowercaseOnly},
		},
		{
			name: "AllowTerminalSlash allows interior slashes",
			opts: []IDOptions{{AllowTerminalSlash: true, ExtraChars: "."}},
			id:   "dir/sub/file.txt",
		},
		{
			name: "AllowTerminalSlash allows non-dot segments with leading or triple dots",
			opts: []IDOptions{{AllowTerminalSlash: true, ExtraChars: "."}},
			id:   "dir/.hidden/.../file",
		},
		{
			name:         "AllowTerminalSlash rejects trailing single-dot sub-segment",
			opts:         []IDOptions{{AllowTerminalSlash: true, ExtraChars: "."}},
			id:           "a/.",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintDotSegment},
		},
		{
			name:         "AllowTerminalSlash rejects leading slash",
			opts:         []IDOptions{{AllowTerminalSlash: true}},
			id:           "/a/b",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintLeadingCharacter},
		},
		{
			name:         "AllowTerminalSlash rejects trailing slash",
			opts:         []IDOptions{{AllowTerminalSlash: true}},
			id:           "a/b/",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintTrailingCharacter},
		},
		{
			name:         "AllowTerminalSlash rejects double slash",
			opts:         []IDOptions{{AllowTerminalSlash: true}},
			id:           "a//b",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintSlashNotAllowed},
		},
		{
			name:         "AllowTerminalSlash rejects dot sub-segment without extra dot",
			opts:         []IDOptions{{AllowTerminalSlash: true}},
			id:           "a/./b",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintDotSegment},
		},
		{
			name:         "AllowTerminalSlash rejects trailing double-dot sub-segment",
			opts:         []IDOptions{{AllowTerminalSlash: true, ExtraChars: "."}},
			id:           "a/..",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintDotSegment},
		},
		{
			name:         "AllowTerminalSlash rejects leading dot sub-segment",
			opts:         []IDOptions{{AllowTerminalSlash: true, ExtraChars: "."}},
			id:           "./a",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintDotSegment},
		},
		{
			name:         "MinLength rejects shorter ID",
			opts:         []IDOptions{{MinLength: 4}},
			id:           "abc",
			wantSentinel: ErrIDTooShort,
			wantReason:   ReasonIDTooShort,
			wantMetadata: map[string]string{"length": "3", "minLength": "4"},
		},
		{
			name: "MinLength accepts exact boundary",
			opts: []IDOptions{{MinLength: 4, MaxLength: 4}},
			id:   "abcd",
		},
		{
			name: "MaxLength expanded beyond 63",
			opts: []IDOptions{{MinLength: 70, MaxLength: 100}},
			id:   "a" + strings.Repeat("b", 69),
		},
		{
			name:         "Field and ErrorDomain attached to status error",
			opts:         []IDOptions{{Field: "book_id", ErrorDomain: "library.example.com", MinLength: 4}},
			id:           "ab",
			wantSentinel: ErrIDTooShort,
			wantReason:   ReasonIDTooShort,
			wantMetadata: map[string]string{"length": "2", "minLength": "4"},
			wantDomain:   "library.example.com",
			wantField:    "book_id",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v, err := NewIDValidator(tc.opts...)
			if err != nil {
				t.Fatalf("NewIDValidator() unexpected error: %v", err)
			}

			gotErr := v.Validate(tc.id)
			gotOneShot := ValidateID(tc.id, tc.opts...)

			if tc.wantSentinel == nil {
				if gotErr != nil {
					t.Errorf("Validate(%q) = %v, want nil", tc.id, gotErr)
				}
				if gotOneShot != nil {
					t.Errorf("ValidateID(%q) = %v, want nil", tc.id, gotOneShot)
				}
				return
			}

			domain := tc.wantDomain
			if domain == "" {
				domain = DefaultErrorDomain
			}
			assertIDError(t, gotErr, tc.wantSentinel, domain, tc.wantReason, tc.wantMetadata, tc.wantField)
			assertIDError(t, gotOneShot, tc.wantSentinel, domain, tc.wantReason, tc.wantMetadata, tc.wantField)
		})
	}
}

func TestIDValidatorUnicodeMode(t *testing.T) {
	tests := []struct {
		name         string
		opts         IDOptions
		id           string
		wantSentinel error
		wantReason   string
		wantMetadata map[string]string
	}{
		{
			name: "NFC Latin lowercase valid",
			opts: IDOptions{AllowUnicode: true},
			id:   "les-mis\u00e9rables",
		},
		{
			name: "NFC CJK valid",
			opts: IDOptions{AllowUnicode: true},
			id:   "\u65e5\u672c\u8a9e-1",
		},
		{
			name: "NFC 63 multi-byte code points valid despite 126 bytes",
			opts: IDOptions{AllowUnicode: true},
			id:   strings.Repeat("\u00e9", 63),
		},
		{
			name:         "NFC 64 multi-byte code points too long",
			opts:         IDOptions{AllowUnicode: true},
			id:           strings.Repeat("\u00e9", 64),
			wantSentinel: ErrIDTooLong,
			wantReason:   ReasonIDTooLong,
			wantMetadata: map[string]string{"length": "64", "maxLength": "63"},
		},
		{
			name: "NFC base plus non-precomposable mark valid",
			opts: IDOptions{AllowUnicode: true},
			id:   "x\u0301",
		},
		{
			name:         "NFD rejected unconditionally before length check",
			opts:         IDOptions{AllowUnicode: true},
			id:           strings.Repeat("e\u0301", 40),
			wantSentinel: ErrIDNotNFC,
			wantReason:   ReasonIDNotNFC,
		},
		{
			name:         "NFD short string rejected as not NFC",
			opts:         IDOptions{AllowUnicode: true, MinLength: 10},
			id:           "e\u0301",
			wantSentinel: ErrIDNotNFC,
			wantReason:   ReasonIDNotNFC,
		},
		{
			name:         "invalid UTF-8 checked before NFC",
			opts:         IDOptions{AllowUnicode: true},
			id:           "e\u0301\xff",
			wantSentinel: ErrInvalidUTF8,
			wantReason:   ReasonInvalidUTF8,
		},
		{
			name:         "Unicode uppercase rejected by default",
			opts:         IDOptions{AllowUnicode: true},
			id:           "\u00c9clair",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintLowercaseOnly},
		},
		{
			name:         "Unicode titlecase rejected by default",
			opts:         IDOptions{AllowUnicode: true},
			id:           "\u01c5abc",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintLowercaseOnly},
		},
		{
			name: "Unicode uppercase and titlecase allowed with AllowUppercase",
			opts: IDOptions{AllowUnicode: true, AllowUppercase: true},
			id:   "\u00c9\u01c5clair",
		},
		{
			name:         "leading combining mark rejected",
			opts:         IDOptions{AllowUnicode: true},
			id:           "\u0301abc",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintLeadingCharacter},
		},
		{
			name:         "leading Unicode digit rejected by default",
			opts:         IDOptions{AllowUnicode: true},
			id:           "\u0663abc",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintLeadingCharacter},
		},
		{
			name: "leading Unicode digit allowed with AllowLeadingDigit",
			opts: IDOptions{AllowUnicode: true, AllowLeadingDigit: true},
			id:   "\u0663abc",
		},
		{
			name:         "Unicode non-breaking space rejected",
			opts:         IDOptions{AllowUnicode: true},
			id:           "caf\u00e9\u00a0bar",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintWhitespaceNotAllowed},
		},
		{
			name:         "Unicode C1 control rejected",
			opts:         IDOptions{AllowUnicode: true},
			id:           "caf\u00e9\u0080bar",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintControlCharacter},
		},
		{
			name:         "emoji symbol rejected",
			opts:         IDOptions{AllowUnicode: true},
			id:           "caf\u00e9\U0001f600",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintDisallowedCharacter},
		},
		{
			name:         "zero-width space format character rejected",
			opts:         IDOptions{AllowUnicode: true},
			id:           "caf\u00e9\u200bbar",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintDisallowedCharacter},
		},
		{
			name:         "trailing hyphen rejected in Unicode mode",
			opts:         IDOptions{AllowUnicode: true},
			id:           "caf\u00e9-",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintTrailingCharacter},
		},
		{
			name: "Unicode with terminal slash and extra chars",
			opts: IDOptions{AllowUnicode: true, AllowTerminalSlash: true, ExtraChars: "_"},
			id:   "caf\u00e9/\u65e5\u672c_1",
		},
		{
			name:         "Unicode with terminal slash rejects dot segment",
			opts:         IDOptions{AllowUnicode: true, AllowTerminalSlash: true, ExtraChars: "."},
			id:           "caf\u00e9/..",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintDotSegment},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v := MustNewIDValidator(tc.opts)
			err := v.Validate(tc.id)
			if tc.wantSentinel == nil {
				if err != nil {
					t.Fatalf("Validate(%q) = %v, want nil", tc.id, err)
				}
				return
			}
			assertIDError(t, err, tc.wantSentinel, DefaultErrorDomain, tc.wantReason, tc.wantMetadata, "")
		})
	}
}

func TestIDValidatorInvalidOptions(t *testing.T) {
	tests := []struct {
		name string
		opts []IDOptions
	}{
		{
			name: "whitespace field",
			opts: []IDOptions{{Field: "  \t "}},
		},
		{
			name: "invalid UTF-8 field",
			opts: []IDOptions{{Field: "\xff"}},
		},
		{
			name: "whitespace in error domain",
			opts: []IDOptions{{ErrorDomain: "example.com bad"}},
		},
		{
			name: "non-ASCII error domain",
			opts: []IDOptions{{ErrorDomain: "caf\u00e9.example.com"}},
		},
		{
			name: "control char in error domain",
			opts: []IDOptions{{ErrorDomain: "example.com\x00"}},
		},
		{
			name: "slash in extra chars",
			opts: []IDOptions{{ExtraChars: "_/"}},
		},
		{
			name: "space in extra chars",
			opts: []IDOptions{{ExtraChars: " _"}},
		},
		{
			name: "control char in extra chars",
			opts: []IDOptions{{ExtraChars: "\x01"}},
		},
		{
			name: "DEL in extra chars",
			opts: []IDOptions{{ExtraChars: "\x7f"}},
		},
		{
			name: "non-ASCII in extra chars",
			opts: []IDOptions{{ExtraChars: "\u00e9"}},
		},
		{
			name: "negative min length",
			opts: []IDOptions{{MinLength: -1}},
		},
		{
			name: "negative max length",
			opts: []IDOptions{{MaxLength: -5}},
		},
		{
			name: "min exceeds default max",
			opts: []IDOptions{{MinLength: 64}},
		},
		{
			name: "min exceeds explicit max",
			opts: []IDOptions{{MinLength: 10, MaxLength: 5}},
		},
		{
			name: "multiple option structs",
			opts: []IDOptions{{}, {}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v, err := NewIDValidator(tc.opts...)
			if v != nil {
				t.Errorf("NewIDValidator() = %v, want nil", v)
			}
			if !errors.Is(err, ErrInvalidOption) {
				t.Errorf("NewIDValidator() error = %v, want ErrInvalidOption", err)
			}
			if _, ok := aipstatus.FromError(err); ok {
				t.Errorf("option error must not be *aipstatus.Error: %v", err)
			}

			oneShotErr := ValidateID("valid-id", tc.opts...)
			if !errors.Is(oneShotErr, ErrInvalidOption) {
				t.Errorf("ValidateID() error = %v, want ErrInvalidOption", oneShotErr)
			}

			_, vogErr := ValidateOrGenerateID("", tc.opts...)
			if !errors.Is(vogErr, ErrInvalidOption) {
				t.Errorf("ValidateOrGenerateID() error = %v, want ErrInvalidOption", vogErr)
			}
		})
	}
}

func TestValidateOrGenerateID(t *testing.T) {
	strict := MustNewIDValidator()

	t.Run("non-empty valid returned unchanged", func(t *testing.T) {
		got, err := ValidateOrGenerateID("les-miserables")
		if err != nil || got != "les-miserables" {
			t.Fatalf("ValidateOrGenerateID() = (%q, %v), want (les-miserables, nil)", got, err)
		}
		var zero IDValidator
		var nilV *IDValidator
		if got, err := zero.ValidateOrGenerate("les-miserables"); err != nil || got != "les-miserables" {
			t.Fatalf("zero.ValidateOrGenerate() = (%q, %v)", got, err)
		}
		if got, err := nilV.ValidateOrGenerate("les-miserables"); err != nil || got != "les-miserables" {
			t.Fatalf("nil.ValidateOrGenerate() = (%q, %v)", got, err)
		}
	})

	t.Run("non-empty invalid returns status error", func(t *testing.T) {
		got, err := ValidateOrGenerateID("Invalid_ID", IDOptions{Field: "book_id", ErrorDomain: "library.example.com"})
		if got != "" {
			t.Errorf("got = %q, want empty", got)
		}
		assertIDError(t, err, ErrIDInvalidFormat, "library.example.com", ReasonIDInvalidFormat, map[string]string{"constraint": constraintLowercaseOnly}, "book_id")
	})

	t.Run("empty generates RFC 1034 ID clamped to bounds", func(t *testing.T) {
		tests := []struct {
			name    string
			opts    []IDOptions
			wantLen int
		}{
			{"default", nil, DefaultGeneratedIDLength},
			{"max below default clamps down", []IDOptions{{MaxLength: 12}}, 12},
			{"min above default clamps up", []IDOptions{{MinLength: 32}}, 32},
			{"exact fixed length", []IDOptions{{MinLength: 8, MaxLength: 8}}, 8},
			{"max above 63 uses default", []IDOptions{{MaxLength: 100}}, DefaultGeneratedIDLength},
			{"min 40 max 100 clamps to 40", []IDOptions{{MinLength: 40, MaxLength: 100}}, 40},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				v := MustNewIDValidator(tc.opts...)
				got, err := v.ValidateOrGenerate("")
				if err != nil {
					t.Fatalf("ValidateOrGenerate(\"\") error: %v", err)
				}
				if len(got) != tc.wantLen {
					t.Errorf("len(%q) = %d, want %d", got, len(got), tc.wantLen)
				}
				if err := v.Validate(got); err != nil {
					t.Errorf("generated ID %q failed validator: %v", got, err)
				}
				if err := strict.Validate(got); err != nil {
					t.Errorf("generated ID %q failed strict RFC 1034: %v", got, err)
				}

				got2, err := ValidateOrGenerateID("", tc.opts...)
				if err != nil || len(got2) != tc.wantLen || v.Validate(got2) != nil {
					t.Errorf("ValidateOrGenerateID(\"\") = (%q, %v), want len %d", got2, err, tc.wantLen)
				}
			})
		}
	})

	t.Run("nil and zero receivers generate default ID", func(t *testing.T) {
		var zero IDValidator
		var nilV *IDValidator
		for _, got := range []string{
			func() string {
				s, err := zero.ValidateOrGenerate("")
				if err != nil {
					t.Fatal(err)
				}
				return s
			}(),
			func() string {
				s, err := nilV.ValidateOrGenerate("")
				if err != nil {
					t.Fatal(err)
				}
				return s
			}(),
		} {
			if len(got) != DefaultGeneratedIDLength || strict.Validate(got) != nil {
				t.Errorf("generated ID %q invalid", got)
			}
		}
	})

	t.Run("minLength above DefaultMaxIDLength fails with ErrInvalidOption", func(t *testing.T) {
		v := MustNewIDValidator(IDOptions{MinLength: 70, MaxLength: 100})
		if got, err := v.ValidateOrGenerate(""); got != "" || !errors.Is(err, ErrInvalidOption) {
			t.Errorf("ValidateOrGenerate(\"\") = (%q, %v), want ErrInvalidOption", got, err)
		}
		if got, err := ValidateOrGenerateID("", IDOptions{MinLength: 70, MaxLength: 100}); got != "" || !errors.Is(err, ErrInvalidOption) {
			t.Errorf("ValidateOrGenerateID(\"\") = (%q, %v), want ErrInvalidOption", got, err)
		}
	})
}

func TestMustNewIDValidatorPanicsOnInvalidOption(t *testing.T) {
	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("MustNewIDValidator did not panic on invalid option")
		}
		err, ok := r.(error)
		if !ok || !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("panic value = %v, want error wrapping ErrInvalidOption", r)
		}
	}()
	_ = MustNewIDValidator(IDOptions{MinLength: -1})
}

func TestIDValidatorConcurrentUse(t *testing.T) {
	v := MustNewIDValidator(IDOptions{
		AllowUnicode: true,
		ExtraChars:   "_",
		Field:        "book_id",
		ErrorDomain:  "library.example.com",
	})

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 100 {
				if err := v.Validate("caf\u00e9_123"); err != nil {
					t.Errorf("unexpected error: %v", err)
				}
				if err := v.Validate("cafe\u0301"); !errors.Is(err, ErrIDNotNFC) {
					t.Errorf("got %v, want ErrIDNotNFC", err)
				}
			}
		})
	}
	wg.Wait()
}

func TestGenerateIDDefaultsAndOptions(t *testing.T) {
	strict := MustNewIDValidator()
	rfc1123 := MustNewIDValidator(IDOptions{AllowLeadingDigit: true})

	seen := make(map[string]struct{}, 64)
	for range 64 {
		id, err := GenerateID()
		if err != nil {
			t.Fatalf("GenerateID() unexpected error: %v", err)
		}
		if len(id) != DefaultGeneratedIDLength {
			t.Fatalf("len(id) = %d, want %d", len(id), DefaultGeneratedIDLength)
		}
		if err := strict.Validate(id); err != nil {
			t.Fatalf("generated ID %q failed strict validation: %v", id, err)
		}
		if _, dup := seen[id]; dup {
			t.Fatalf("duplicate generated ID %q", id)
		}
		seen[id] = struct{}{}
	}

	t.Run("zero options struct defaults Rand to crypto/rand", func(t *testing.T) {
		id, err := GenerateID(GenerateOptions{})
		if err != nil {
			t.Fatalf("GenerateID(zero) unexpected error: %v", err)
		}
		if err := strict.Validate(id); err != nil {
			t.Fatalf("GenerateID(zero) = %q failed validation: %v", id, err)
		}
	})

	t.Run("NumericPrefix", func(t *testing.T) {
		for range 32 {
			id, err := GenerateID(GenerateOptions{NumericPrefix: true})
			if err != nil {
				t.Fatalf("GenerateID(NumericPrefix) error: %v", err)
			}
			if len(id) != DefaultGeneratedIDLength {
				t.Fatalf("len(id) = %d, want %d", len(id), DefaultGeneratedIDLength)
			}
			if !isDigitASCII(id[0]) {
				t.Fatalf("first byte %q is not ASCII digit", id[0])
			}
			if err := rfc1123.Validate(id); err != nil {
				t.Fatalf("generated numeric ID %q failed RFC-1123 validation: %v", id, err)
			}
			if err := strict.Validate(id); !errors.Is(err, ErrIDInvalidFormat) {
				t.Fatalf("numeric ID %q should be disjoint from RFC-1034, got err=%v", id, err)
			}
		}
	})

	t.Run("Prefix trailing hyphen", func(t *testing.T) {
		id, err := GenerateID(GenerateOptions{Prefix: "book-", Length: 12})
		if err != nil {
			t.Fatalf("GenerateID(Prefix) error: %v", err)
		}
		if len(id) != 12 {
			t.Fatalf("len(id) = %d, want 12", len(id))
		}
		if !strings.HasPrefix(id, "book-") {
			t.Fatalf("id %q missing prefix %q", id, "book-")
		}
		if err := strict.Validate(id); err != nil {
			t.Fatalf("id %q failed strict validation: %v", id, err)
		}
	})

	t.Run("Prefix numeric leading", func(t *testing.T) {
		id, err := GenerateID(GenerateOptions{Prefix: "0-", Length: 10})
		if err != nil {
			t.Fatalf("GenerateID(Prefix) error: %v", err)
		}
		if !strings.HasPrefix(id, "0-") || len(id) != 10 {
			t.Fatalf("unexpected id %q", id)
		}
		if err := rfc1123.Validate(id); err != nil {
			t.Fatalf("id %q failed RFC-1123 validation: %v", id, err)
		}
	})

	t.Run("length boundary 1 and 63", func(t *testing.T) {
		id1, err := GenerateID(GenerateOptions{Length: 1})
		if err != nil || len(id1) != 1 || strict.Validate(id1) != nil {
			t.Fatalf("length 1 failed: id=%q err=%v", id1, err)
		}
		id1Num, err := GenerateID(GenerateOptions{Length: 1, NumericPrefix: true})
		if err != nil || len(id1Num) != 1 || !isDigitASCII(id1Num[0]) {
			t.Fatalf("numeric length 1 failed: id=%q err=%v", id1Num, err)
		}
		id63, err := GenerateID(GenerateOptions{Length: 63})
		if err != nil || len(id63) != 63 || strict.Validate(id63) != nil {
			t.Fatalf("length 63 failed: id=%q err=%v", id63, err)
		}
	})
}

func TestGenerateIDRejectionSamplingDeterministic(t *testing.T) {
	t.Run("default skips biased bytes", func(t *testing.T) {
		r := bytes.NewReader([]byte{234, 255, 25, 252, 253, 254, 255, 0, 35})
		got, err := GenerateID(GenerateOptions{Length: 3, Rand: r})
		if err != nil {
			t.Fatalf("GenerateID() error: %v", err)
		}
		if got != "za9" {
			t.Errorf("GenerateID() = %q, want %q", got, "za9")
		}
	})

	t.Run("numeric prefix skips biased bytes", func(t *testing.T) {
		r := bytes.NewReader([]byte{250, 251, 255, 9, 252, 1})
		got, err := GenerateID(GenerateOptions{Length: 2, NumericPrefix: true, Rand: r})
		if err != nil {
			t.Fatalf("GenerateID() error: %v", err)
		}
		if got != "9b" {
			t.Errorf("GenerateID() = %q, want %q", got, "9b")
		}
	})

	t.Run("prefix skips biased bytes", func(t *testing.T) {
		r := bytes.NewReader([]byte{252, 255, 26, 35})
		got, err := GenerateID(GenerateOptions{Prefix: "p-", Length: 4, Rand: r})
		if err != nil {
			t.Fatalf("GenerateID() error: %v", err)
		}
		if got != "p-09" {
			t.Errorf("GenerateID() = %q, want %q", got, "p-09")
		}
	})

	t.Run("reader returning bytes with EOF succeeds if complete", func(t *testing.T) {
		r := &eofWithDataReader{data: []byte{0, 1, 2}}
		got, err := GenerateID(GenerateOptions{Length: 3, Rand: r})
		if err != nil {
			t.Fatalf("GenerateID() unexpected error: %v", err)
		}
		if got != "abc" {
			t.Errorf("GenerateID() = %q, want %q", got, "abc")
		}
	})

	t.Run("short reader returns EOF error", func(t *testing.T) {
		r := bytes.NewReader([]byte{0})
		_, err := GenerateID(GenerateOptions{Length: 5, Rand: r})
		if !errors.Is(err, io.EOF) {
			t.Errorf("GenerateID() error = %v, want io.EOF", err)
		}
	})

	t.Run("zero-progress reader returns ErrNoProgress", func(t *testing.T) {
		_, err := GenerateID(GenerateOptions{Length: 4, Rand: zeroProgressReader{}})
		if !errors.Is(err, io.ErrNoProgress) {
			t.Errorf("GenerateID() error = %v, want io.ErrNoProgress", err)
		}
	})

	t.Run("endless rejected-byte reader returns ErrNoProgress", func(t *testing.T) {
		_, err := GenerateID(GenerateOptions{Length: 4, Rand: repeatingByteReader{b: 0xFF}})
		if !errors.Is(err, io.ErrNoProgress) {
			t.Errorf("GenerateID() error = %v, want io.ErrNoProgress", err)
		}
	})

	t.Run("alternating zero and rejected-byte reader returns ErrNoProgress", func(t *testing.T) {
		_, err := GenerateID(GenerateOptions{Length: 4, Rand: &alternatingNoProgressReader{b: 0xFF}})
		if !errors.Is(err, io.ErrNoProgress) {
			t.Errorf("GenerateID() error = %v, want io.ErrNoProgress", err)
		}
	})
}

func TestGenerateIDInvalidOptions(t *testing.T) {
	tests := []struct {
		name string
		opts []GenerateOptions
	}{
		{
			name: "length negative",
			opts: []GenerateOptions{{Length: -1}},
		},
		{
			name: "length exceeds 63",
			opts: []GenerateOptions{{Length: 64}},
		},
		{
			name: "leading hyphen prefix",
			opts: []GenerateOptions{{Prefix: "-abc"}},
		},
		{
			name: "uppercase prefix",
			opts: []GenerateOptions{{Prefix: "Book-"}},
		},
		{
			name: "underscore in prefix",
			opts: []GenerateOptions{{Prefix: "book_"}},
		},
		{
			name: "non-ASCII prefix",
			opts: []GenerateOptions{{Prefix: "caf\u00e9-"}},
		},
		{
			name: "prefix combined with numeric prefix",
			opts: []GenerateOptions{{Prefix: "book-", NumericPrefix: true}},
		},
		{
			name: "prefix length equals generated length",
			opts: []GenerateOptions{{Prefix: "abcd", Length: 4}},
		},
		{
			name: "prefix length exceeds generated length",
			opts: []GenerateOptions{{Prefix: "abcde", Length: 4}},
		},
		{
			name: "multiple option structs",
			opts: []GenerateOptions{{}, {}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			id, err := GenerateID(tc.opts...)
			if id != "" {
				t.Errorf("GenerateID() = %q, want empty", id)
			}
			if !errors.Is(err, ErrInvalidOption) {
				t.Errorf("GenerateID() error = %v, want ErrInvalidOption", err)
			}
			if _, ok := aipstatus.FromError(err); ok {
				t.Errorf("option error must not be *aipstatus.Error: %v", err)
			}
		})
	}
}

type eofWithDataReader struct {
	data []byte
	done bool
}

func (r *eofWithDataReader) Read(p []byte) (int, error) {
	if r.done {
		return 0, io.EOF
	}
	r.done = true
	n := copy(p, r.data)
	return n, io.EOF
}

type zeroProgressReader struct{}

func (zeroProgressReader) Read([]byte) (int, error) {
	return 0, nil
}

type repeatingByteReader struct {
	b byte
}

func (r repeatingByteReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = r.b
	}
	return len(p), nil
}

type alternatingNoProgressReader struct {
	b    byte
	flip bool
}

func (r *alternatingNoProgressReader) Read(p []byte) (int, error) {
	r.flip = !r.flip
	if r.flip {
		return 0, nil
	}
	for i := range p {
		p[i] = r.b
	}
	return len(p), nil
}

func assertIDError(
	t *testing.T,
	err error,
	wantSentinel error,
	wantDomain string,
	wantReason string,
	wantMetadata map[string]string,
	wantField string,
) {
	t.Helper()
	if err == nil {
		t.Fatalf("got nil error, want %v", wantSentinel)
	}
	if !errors.Is(err, wantSentinel) {
		t.Errorf("errors.Is(err, %v) = false for %v", wantSentinel, err)
	}
	if !errors.Is(err, aipstatus.MatchCode(aipstatus.CodeInvalidArgument)) {
		t.Errorf("status code = %v, want %v", aipstatus.CodeOf(err), aipstatus.CodeInvalidArgument)
	}
	if !errors.Is(err, aipstatus.MatchReason(wantDomain, wantReason)) {
		t.Errorf("errors.Is(err, MatchReason(%q, %q)) = false for %v", wantDomain, wantReason, err)
	}

	info, ok := aipstatus.DetailAs[aipstatus.ErrorInfo](err)
	if !ok {
		t.Fatalf("ErrorInfo missing from %v", err)
	}
	wantInfo := aipstatus.ErrorInfo{
		Reason:   wantReason,
		Domain:   wantDomain,
		Metadata: wantMetadata,
	}
	if diff := cmp.Diff(wantInfo, info); diff != "" {
		t.Errorf("ErrorInfo mismatch (-want +got):\n%s", diff)
	}

	br, hasBR := aipstatus.DetailAs[aipstatus.BadRequest](err)
	if wantField == "" {
		if hasBR {
			t.Errorf("unexpected BadRequest detail: %+v", br)
		}
		return
	}
	if !hasBR {
		t.Fatalf("BadRequest detail missing when field %q configured", wantField)
	}
	statusErr, _ := aipstatus.FromError(err)
	wantBR := aipstatus.BadRequest{
		FieldViolations: []aipstatus.FieldViolation{
			{
				Field:       wantField,
				Description: statusErr.Message(),
				Reason:      wantReason,
			},
		},
	}
	if diff := cmp.Diff(wantBR, br); diff != "" {
		t.Errorf("BadRequest mismatch (-want +got):\n%s", diff)
	}
}

func BenchmarkIDValidatorValidateDefault(b *testing.B) {
	v := MustNewIDValidator()
	id := "les-miserables-vol-1-edition-2026"
	b.ReportAllocs()
	for b.Loop() {
		if err := v.Validate(id); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkIDValidatorValidateRFC1123(b *testing.B) {
	v := MustNewIDValidator(IDOptions{AllowLeadingDigit: true})
	id := "550e8400-e29b-41d4-a716-446655440000"
	b.ReportAllocs()
	for b.Loop() {
		if err := v.Validate(id); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkIDValidatorValidateUnicodeNFC(b *testing.B) {
	v := MustNewIDValidator(IDOptions{AllowUnicode: true})
	id := "les-mis\u00e9rables-\u65e5\u672c\u8a9e"
	b.ReportAllocs()
	for b.Loop() {
		if err := v.Validate(id); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkIDValidatorValidateTerminalSlash(b *testing.B) {
	v := MustNewIDValidator(IDOptions{AllowTerminalSlash: true, ExtraChars: "."})
	id := "dir/sub/file.txt"
	b.ReportAllocs()
	for b.Loop() {
		if err := v.Validate(id); err != nil {
			b.Fatal(err)
		}
	}
}

var (
	benchRuntimeField  = "book_id"
	benchRuntimeDomain = "library.example.com"
	benchRuntimeExtra  = "_"
	benchRuntimeMinLen = 4
	benchRuntimeMaxLen = 63
	benchRuntimePrefix = "book-"
	benchRuntimeGenLen = 20
)

func BenchmarkValidateIDRuntimeOptions(b *testing.B) {
	id := "book_123-les-miserables"
	b.ReportAllocs()
	for b.Loop() {
		if err := ValidateID(
			id,
			IDOptions{
				Field:       benchRuntimeField,
				ErrorDomain: benchRuntimeDomain,
				ExtraChars:  benchRuntimeExtra,
				MinLength:   benchRuntimeMinLen,
				MaxLength:   benchRuntimeMaxLen,
			},
		); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkValidateOrGenerateIDValidate(b *testing.B) {
	id := "les-miserables-vol-1-edition-2026"
	b.ReportAllocs()
	for b.Loop() {
		got, err := ValidateOrGenerateID(id)
		if err != nil || got != id {
			b.Fatal(err)
		}
	}
}

func BenchmarkValidateOrGenerateIDGenerate(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if _, err := ValidateOrGenerateID(""); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGenerateID(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if _, err := GenerateID(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGenerateIDRuntimeOptions(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if _, err := GenerateID(GenerateOptions{
			Prefix: benchRuntimePrefix,
			Length: benchRuntimeGenLen,
		}); err != nil {
			b.Fatal(err)
		}
	}
}
