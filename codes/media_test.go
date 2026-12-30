package codes_test

import (
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/codes"
)

func TestParseMediaType(t *testing.T) {
	tests := []struct {
		name        string
		input       string
		opts        []codes.MediaTypeOptions
		wantType    string
		wantSubtype string
		wantEssence string
		wantString  string
		wantParams  map[string]string
		wantErr     error
		wantReason  string
		wantOptErr  bool
	}{
		{
			name:        "application/json",
			input:       "application/json",
			wantType:    "application",
			wantSubtype: "json",
			wantEssence: "application/json",
			wantString:  "application/json",
		},
		{
			name:        "case-insensitive normalization with params",
			input:       "TEXT/PLAIN; CHARSET=UTF-8",
			wantType:    "text",
			wantSubtype: "plain",
			wantEssence: "text/plain",
			wantString:  "text/plain; charset=UTF-8",
			wantParams:  map[string]string{"charset": "UTF-8"},
		},
		{
			name:        "structured syntax suffix",
			input:       "application/vnd.api+json",
			wantType:    "application",
			wantSubtype: "vnd.api+json",
			wantEssence: "application/vnd.api+json",
			wantString:  "application/vnd.api+json",
		},
		{
			name:        "haptics registered top-level type",
			input:       "haptics/ivs",
			wantType:    "haptics",
			wantSubtype: "ivs",
			wantEssence: "haptics/ivs",
			wantString:  "haptics/ivs",
		},
		{
			name:        "font registered top-level type",
			input:       "font/woff2",
			wantType:    "font",
			wantSubtype: "woff2",
			wantEssence: "font/woff2",
			wantString:  "font/woff2",
		},
		{
			name:        "unregistered top-level allowed with option",
			input:       "x-custom/foo",
			opts:        []codes.MediaTypeOptions{{DisableRegisteredTopLevel: true}},
			wantType:    "x-custom",
			wantSubtype: "foo",
			wantEssence: "x-custom/foo",
			wantString:  "x-custom/foo",
		},
		{
			name:       "unregistered top-level rejected by default",
			input:      "x-custom/foo",
			wantErr:    codes.ErrInvalidMediaType,
			wantReason: codes.ReasonInvalidMediaType,
		},
		{
			name:       "DisableParameters rejects params",
			input:      "text/plain; charset=utf-8",
			opts:       []codes.MediaTypeOptions{{DisableParameters: true}},
			wantErr:    codes.ErrInvalidMediaType,
			wantReason: codes.ReasonInvalidMediaType,
		},
		{
			name:       "DisableParameters rejects trailing semicolon",
			input:      "text/plain;",
			opts:       []codes.MediaTypeOptions{{DisableParameters: true}},
			wantErr:    codes.ErrInvalidMediaType,
			wantReason: codes.ReasonInvalidMediaType,
		},
		{
			name:       "case-sensitive rejects uppercase type",
			input:      "Text/plain",
			opts:       []codes.MediaTypeOptions{{CaseSensitive: true}},
			wantErr:    codes.ErrInvalidMediaType,
			wantReason: codes.ReasonInvalidMediaType,
		},
		{
			name:       "case-sensitive rejects uppercase param name",
			input:      "text/plain; Charset=UTF-8",
			opts:       []codes.MediaTypeOptions{{CaseSensitive: true}},
			wantErr:    codes.ErrInvalidMediaType,
			wantReason: codes.ReasonInvalidMediaType,
		},
		{
			name:        "case-sensitive permits uppercase param value",
			input:       `text/plain; charset="UTF-8"`,
			opts:        []codes.MediaTypeOptions{{CaseSensitive: true}},
			wantType:    "text",
			wantSubtype: "plain",
			wantEssence: "text/plain",
			wantString:  "text/plain; charset=UTF-8",
			wantParams:  map[string]string{"charset": "UTF-8"},
		},
		{
			name:        "case-sensitive quoted value with semicolon and uppercase",
			input:       `text/plain; boundary="ABC;DEF=1"`,
			opts:        []codes.MediaTypeOptions{{CaseSensitive: true}},
			wantType:    "text",
			wantSubtype: "plain",
			wantEssence: "text/plain",
			wantString:  `text/plain; boundary="ABC;DEF=1"`,
			wantParams:  map[string]string{"boundary": "ABC;DEF=1"},
		},
		{name: "reject bare token without slash", input: "text", wantErr: codes.ErrInvalidMediaType, wantReason: codes.ReasonInvalidMediaType},
		{name: "reject wildcard */*", input: "*/*", wantErr: codes.ErrInvalidMediaType, wantReason: codes.ReasonInvalidMediaType},
		{name: "reject subtype wildcard text/*", input: "text/*", wantErr: codes.ErrInvalidMediaType, wantReason: codes.ReasonInvalidMediaType},
		{name: "reject leading whitespace", input: " text/plain", wantErr: codes.ErrInvalidMediaType, wantReason: codes.ReasonInvalidMediaType},
		{name: "reject trailing whitespace", input: "text/plain ", wantErr: codes.ErrInvalidMediaType, wantReason: codes.ReasonInvalidMediaType},
		{name: "reject whitespace around slash", input: "text / plain", wantErr: codes.ErrInvalidMediaType, wantReason: codes.ReasonInvalidMediaType},
		{name: "reject empty", input: "", wantErr: codes.ErrInvalidMediaType, wantReason: codes.ReasonInvalidMediaType},
		{name: "reject invalid RFC 6838 leading punctuation", input: "text/.plain", wantErr: codes.ErrInvalidMediaType, wantReason: codes.ReasonInvalidMediaType},
		{name: "reject duplicate parameter", input: "text/plain; charset=utf-8; charset=latin1", wantErr: codes.ErrInvalidMediaType, wantReason: codes.ReasonInvalidMediaType},
		{name: "reject invalid UTF-8", input: "text/\xff", wantErr: codes.ErrInvalidUTF8, wantReason: codes.ReasonInvalidUTF8},
		{name: "zero option struct", input: "application/json", opts: []codes.MediaTypeOptions{{}}, wantType: "application", wantSubtype: "json", wantEssence: "application/json", wantString: "application/json"},
		{
			name:        "allowlist matches on essence ignoring params",
			input:       "text/plain; charset=utf-8",
			opts:        []codes.MediaTypeOptions{{Allowed: []string{"text/plain", "application/json"}}},
			wantType:    "text",
			wantSubtype: "plain",
			wantEssence: "text/plain",
			wantString:  "text/plain; charset=utf-8",
			wantParams:  map[string]string{"charset": "utf-8"},
		},
		{
			name:       "allowlist miss",
			input:      "image/png",
			opts:       []codes.MediaTypeOptions{{Allowed: []string{"text/plain", "application/json"}}},
			wantErr:    codes.ErrNotAllowed,
			wantReason: codes.ReasonNotAllowed,
		},
		{
			name:        "allowlist respects DisableRegisteredTopLevel across merged structs",
			input:       "x-custom/foo",
			opts:        []codes.MediaTypeOptions{{DisableRegisteredTopLevel: true}, {Allowed: []string{"x-custom/foo"}}},
			wantType:    "x-custom",
			wantSubtype: "foo",
			wantEssence: "x-custom/foo",
			wantString:  "x-custom/foo",
		},
		{
			name:       "allowlist invalid entry fails",
			input:      "text/plain",
			opts:       []codes.MediaTypeOptions{{Allowed: []string{"text/*"}}},
			wantOptErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := codes.ParseMediaType(tc.input, tc.opts...)
			if tc.wantOptErr {
				assertInvalidOption(t, err)
				return
			}
			if tc.wantErr != nil {
				assertStatusError(t, err, tc.wantReason, tc.wantErr, "", "")
				return
			}
			if err != nil {
				t.Fatalf("ParseMediaType(%q) unexpected error: %v", tc.input, err)
			}
			if got.IsZero() {
				t.Error("IsZero() = true, want false")
			}
			if got.Type() != tc.wantType {
				t.Errorf("Type() = %q, want %q", got.Type(), tc.wantType)
			}
			if got.Subtype() != tc.wantSubtype {
				t.Errorf("Subtype() = %q, want %q", got.Subtype(), tc.wantSubtype)
			}
			if got.Essence() != tc.wantEssence {
				t.Errorf("Essence() = %q, want %q", got.Essence(), tc.wantEssence)
			}
			if got.String() != tc.wantString {
				t.Errorf("String() = %q, want %q", got.String(), tc.wantString)
			}
			if diff := cmp.Diff(tc.wantParams, got.Params()); diff != "" {
				t.Errorf("Params() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestMediaTypeZeroParamsEqualAndMarshaling(t *testing.T) {
	var zero codes.MediaType
	if !zero.IsZero() || zero.Type() != "" || zero.Subtype() != "" || zero.Essence() != "" || zero.String() != "" || zero.Params() != nil {
		t.Fatalf("unexpected zero MediaType: %+v", zero)
	}
	if _, ok := zero.Param("charset"); ok {
		t.Error("zero.Param() = true, want false")
	}
	if !zero.Equal(codes.MediaType{}) {
		t.Error("zero.Equal(zero) = false, want true")
	}
	b, err := zero.MarshalText()
	if err != nil || len(b) != 0 {
		t.Fatalf("zero.MarshalText() = (%q, %v), want empty nil", b, err)
	}

	m1 := codes.MustParseMediaType("TEXT/PLAIN; CHARSET=utf-8")
	m2 := codes.MustParseMediaType("text/plain; charset=utf-8")
	if !m1.Equal(m2) {
		t.Error("m1.Equal(m2) = false, want true")
	}
	if v, ok := m1.Param("CHARSET"); !ok || v != "utf-8" {
		t.Errorf("Param(CHARSET) = (%q, %v), want (utf-8, true)", v, ok)
	}
	if v, ok := m1.Param("charset"); !ok || v != "utf-8" {
		t.Errorf("Param(charset) = (%q, %v), want (utf-8, true)", v, ok)
	}
	params := m1.Params()
	params["charset"] = "mutated"
	if v, _ := m1.Param("charset"); v != "utf-8" {
		t.Errorf("Params() mutation leaked: got %q, want utf-8", v)
	}

	b, err = m1.MarshalText()
	if err != nil || string(b) != "text/plain; charset=utf-8" {
		t.Fatalf("MarshalText() = (%q, %v)", b, err)
	}
	var decoded codes.MediaType
	if err := decoded.UnmarshalText(b); err != nil || !decoded.Equal(m1) {
		t.Fatalf("UnmarshalText(%q) = (%v, %v), want %v", b, decoded, err, m1)
	}
	if err := decoded.UnmarshalText(nil); err != nil || !decoded.IsZero() {
		t.Fatalf("UnmarshalText(nil) = (%v, %v), want zero", decoded, err)
	}
	if err := decoded.UnmarshalText([]byte("invalid")); !errors.Is(err, codes.ErrInvalidMediaType) {
		t.Errorf("UnmarshalText(invalid) = %v, want ErrInvalidMediaType", err)
	}

	var nilMT *codes.MediaType
	if err := nilMT.UnmarshalText([]byte("application/json")); !errors.Is(err, codes.ErrInvalidMediaType) {
		t.Errorf("nil.UnmarshalText() = %v, want ErrInvalidMediaType", err)
	}

	defer func() {
		if recover() == nil {
			t.Fatal("MustParseMediaType(invalid) did not panic")
		}
	}()
	codes.MustParseMediaType("text/*")
}

func BenchmarkParseMediaType(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		mt, err := codes.ParseMediaType("application/json")
		if err != nil || mt.Essence() != "application/json" {
			b.Fatal(err)
		}
	}
}
