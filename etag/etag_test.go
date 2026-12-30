package etag

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

func assertStatusError(t *testing.T, err error, wantCode aipstatus.Code, wantReason string, wantCause error, wantDomain, wantField string) {
	t.Helper()
	if err == nil {
		t.Fatalf("got nil error, want %v", wantCause)
	}
	if !errors.Is(err, wantCause) {
		t.Errorf("errors.Is(%v, %v) = false, want true", err, wantCause)
	}
	statusErr, ok := aipstatus.FromError(err)
	if !ok {
		t.Fatalf("error %T is not *aipstatus.Error", err)
	}
	if statusErr.Code() != wantCode {
		t.Errorf("Code() = %v, want %v", statusErr.Code(), wantCode)
	}
	info := statusErr.ErrorInfo()
	if info.Reason != wantReason {
		t.Errorf("ErrorInfo.Reason = %q, want %q", info.Reason, wantReason)
	}
	if wantDomain == "" {
		wantDomain = DefaultErrorDomain
	}
	if info.Domain != wantDomain {
		t.Errorf("ErrorInfo.Domain = %q, want %q", info.Domain, wantDomain)
	}
	br, hasBR := aipstatus.DetailAs[aipstatus.BadRequest](err)
	if wantField == "" {
		if hasBR {
			t.Errorf("unexpected BadRequest detail: %+v", br)
		}
		return
	}
	if !hasBR || len(br.FieldViolations) != 1 || br.FieldViolations[0].Field != wantField {
		t.Errorf("BadRequest = (%+v, %v), want single violation on %q", br, hasBR, wantField)
	}
}

func TestParse(t *testing.T) {
	tests := []struct {
		name       string
		raw        string
		opts       []ParseOptions
		wantRaw    string
		wantValue  string
		wantWeak   bool
		wantStrong bool
		wantCause  error
		wantReason string
	}{
		{
			name:       "strong_basic",
			raw:        `"abc123"`,
			wantRaw:    `"abc123"`,
			wantValue:  "abc123",
			wantStrong: true,
		},
		{
			name:       "weak_basic",
			raw:        `W/"abc123"`,
			wantRaw:    `W/"abc123"`,
			wantValue:  "abc123",
			wantWeak:   true,
			wantStrong: false,
		},
		{
			name:       "strong_empty_opaque",
			raw:        `""`,
			wantRaw:    `""`,
			wantValue:  "",
			wantStrong: true,
		},
		{
			name:     "weak_empty_opaque",
			raw:      `W/""`,
			wantRaw:  `W/""`,
			wantWeak: true,
		},
		{
			name:       "all_vchar_except_dquote",
			raw:        `"!#$%&'()*+,-./09AZ[]^_az{|}~"`,
			wantRaw:    `"!#$%&'()*+,-./09AZ[]^_az{|}~"`,
			wantValue:  "!#$%&'()*+,-./09AZ[]^_az{|}~",
			wantStrong: true,
		},
		{
			name:       "valid_utf8_obs_text",
			raw:        `"café-日本語"`,
			wantRaw:    `"café-日本語"`,
			wantValue:  "café-日本語",
			wantStrong: true,
		},
		{
			name:       "unquoted_allowed",
			raw:        "abc123",
			opts:       []ParseOptions{{AllowUnquoted: true}},
			wantRaw:    `"abc123"`,
			wantValue:  "abc123",
			wantStrong: true,
		},
		{
			name:       "quoted_still_accepted_with_allow_unquoted",
			raw:        `W/"abc"`,
			opts:       []ParseOptions{{AllowUnquoted: true}},
			wantRaw:    `W/"abc"`,
			wantValue:  "abc",
			wantWeak:   true,
			wantStrong: false,
		},
		{
			name:       "empty_string_rejected",
			raw:        "",
			wantCause:  ErrInvalidETag,
			wantReason: ReasonInvalidETag,
		},
		{
			name:       "empty_string_rejected_allow_unquoted",
			raw:        "",
			opts:       []ParseOptions{{AllowUnquoted: true}},
			wantCause:  ErrInvalidETag,
			wantReason: ReasonInvalidETag,
		},
		{
			name:       "unquoted_rejected_by_default",
			raw:        "abc123",
			wantCause:  ErrInvalidETag,
			wantReason: ReasonInvalidETag,
		},
		{
			name:       "lowercase_weak_prefix_rejected",
			raw:        `w/"abc"`,
			wantCause:  ErrInvalidETag,
			wantReason: ReasonInvalidETag,
		},
		{
			name:       "lowercase_weak_prefix_rejected_allow_unquoted",
			raw:        `w/"abc"`,
			opts:       []ParseOptions{{AllowUnquoted: true}},
			wantCause:  ErrInvalidETag,
			wantReason: ReasonInvalidETag,
		},
		{
			name:       "space_inside_opaque_rejected",
			raw:        `"a b"`,
			wantCause:  ErrInvalidETag,
			wantReason: ReasonInvalidETag,
		},
		{
			name:       "tab_inside_opaque_rejected",
			raw:        "\"a\tb\"",
			wantCause:  ErrInvalidETag,
			wantReason: ReasonInvalidETag,
		},
		{
			name:       "ctl_inside_opaque_rejected",
			raw:        "\"a\x00b\"",
			wantCause:  ErrInvalidETag,
			wantReason: ReasonInvalidETag,
		},
		{
			name:       "del_inside_opaque_rejected",
			raw:        "\"a\x7fb\"",
			wantCause:  ErrInvalidETag,
			wantReason: ReasonInvalidETag,
		},
		{
			name:       "embedded_dquote_rejected",
			raw:        `"a"b"`,
			wantCause:  ErrInvalidETag,
			wantReason: ReasonInvalidETag,
		},
		{
			name:       "single_quote_char_rejected",
			raw:        `"`,
			wantCause:  ErrInvalidETag,
			wantReason: ReasonInvalidETag,
		},
		{
			name:       "weak_prefix_missing_closing_quote",
			raw:        `W/"abc`,
			wantCause:  ErrInvalidETag,
			wantReason: ReasonInvalidETag,
		},
		{
			name:       "invalid_utf8_rejected",
			raw:        "\"\xff\"",
			wantCause:  ErrInvalidUTF8,
			wantReason: ReasonInvalidUTF8,
		},
		{
			name:       "exceeds_max_length",
			raw:        `"abcd"`,
			opts:       []ParseOptions{{MaxLength: 5}},
			wantCause:  ErrTooLong,
			wantReason: ReasonTooLong,
		},
		{
			name:       "unquoted_canonical_exceeds_max_length",
			raw:        "abcd",
			opts:       []ParseOptions{{AllowUnquoted: true, MaxLength: 5}},
			wantCause:  ErrTooLong,
			wantReason: ReasonTooLong,
		},
		{
			name:       "zero_options_struct",
			raw:        `"ok"`,
			opts:       []ParseOptions{{}},
			wantRaw:    `"ok"`,
			wantValue:  "ok",
			wantStrong: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Parse(tc.raw, tc.opts...)
			if tc.wantCause != nil {
				assertStatusError(t, err, aipstatus.CodeInvalidArgument, tc.wantReason, tc.wantCause, "", "")
				return
			}
			if err != nil {
				t.Fatalf("Parse(%q) unexpected error: %v", tc.raw, err)
			}
			if got.IsZero() {
				t.Errorf("IsZero() = true, want false")
			}
			if got.String() != tc.wantRaw {
				t.Errorf("String() = %q, want %q", got.String(), tc.wantRaw)
			}
			if got.Value() != tc.wantValue {
				t.Errorf("Value() = %q, want %q", got.Value(), tc.wantValue)
			}
			if got.IsWeak() != tc.wantWeak {
				t.Errorf("IsWeak() = %v, want %v", got.IsWeak(), tc.wantWeak)
			}
			if got.IsStrong() != tc.wantStrong {
				t.Errorf("IsStrong() = %v, want %v", got.IsStrong(), tc.wantStrong)
			}
		})
	}
}

func TestParseOptional(t *testing.T) {
	tag, err := ParseOptional("")
	if err != nil || !tag.IsZero() {
		t.Fatalf("ParseOptional(\"\") = (%q, %v), want zero nil", tag, err)
	}

	tag, err = ParseOptional(`"v1"`)
	if err != nil || tag != MustNewStrong("v1") {
		t.Fatalf("ParseOptional(`\"v1\"`) = (%q, %v), want \"v1\"", tag, err)
	}

	tag, err = ParseOptional("v1", ParseOptions{AllowUnquoted: true})
	if err != nil || tag != MustNewStrong("v1") {
		t.Fatalf("ParseOptional(unquoted) = (%q, %v), want \"v1\"", tag, err)
	}

	_, err = ParseOptional(" ", ParseOptions{Field: "etag", ErrorDomain: "example.com/books"})
	assertStatusError(t, err, aipstatus.CodeInvalidArgument, ReasonInvalidETag, ErrInvalidETag, "example.com/books", "etag")

	if _, err := ParseOptional("", ParseOptions{MaxLength: -1}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("ParseOptional invalid opt on empty = %v, want ErrInvalidOption", err)
	}
	if _, err := ParseOptional("", ParseOptions{}, ParseOptions{}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("ParseOptional multiple opts on empty = %v, want ErrInvalidOption", err)
	}
}

func TestNewStrongAndNewWeak(t *testing.T) {
	t.Run("strong_valid_and_empty", func(t *testing.T) {
		s, err := NewStrong("")
		if err != nil {
			t.Fatalf("NewStrong(\"\") err = %v", err)
		}
		if s.IsZero() || !s.IsStrong() || s.IsWeak() || s.String() != `""` || s.Value() != "" {
			t.Errorf("unexpected empty strong ETag: %+v", s)
		}

		s2 := MustNewStrong("v1")
		if s2.String() != `"v1"` || s2.Value() != "v1" || !s2.IsStrong() {
			t.Errorf("unexpected strong ETag: %+v", s2)
		}
	})

	t.Run("weak_valid_and_empty", func(t *testing.T) {
		w, err := NewWeak("")
		if err != nil {
			t.Fatalf("NewWeak(\"\") err = %v", err)
		}
		if w.IsZero() || !w.IsWeak() || w.IsStrong() || w.String() != `W/""` || w.Value() != "" {
			t.Errorf("unexpected empty weak ETag: %+v", w)
		}

		w2 := MustNewWeak("v1")
		if w2.String() != `W/"v1"` || w2.Value() != "v1" || !w2.IsWeak() {
			t.Errorf("unexpected weak ETag: %+v", w2)
		}
	})

	t.Run("validation_errors", func(t *testing.T) {
		_, err := NewStrong(`a"b`, TagOptions{Field: "etag", ErrorDomain: "example.com/books"})
		assertStatusError(t, err, aipstatus.CodeInvalidArgument, ReasonInvalidETag, ErrInvalidETag, "example.com/books", "etag")

		_, err = NewWeak("a b")
		assertStatusError(t, err, aipstatus.CodeInvalidArgument, ReasonInvalidETag, ErrInvalidETag, "", "")

		_, err = NewStrong("\xff")
		assertStatusError(t, err, aipstatus.CodeInvalidArgument, ReasonInvalidUTF8, ErrInvalidUTF8, "", "")

		_, err = NewStrong("abcd", TagOptions{MaxLength: 5})
		assertStatusError(t, err, aipstatus.CodeInvalidArgument, ReasonTooLong, ErrTooLong, "", "")

		_, err = NewWeak("ab", TagOptions{MaxLength: 5})
		assertStatusError(t, err, aipstatus.CodeInvalidArgument, ReasonTooLong, ErrTooLong, "", "")

		_, err = NewStrong("", TagOptions{MaxLength: 1})
		assertStatusError(t, err, aipstatus.CodeInvalidArgument, ReasonTooLong, ErrTooLong, "", "")
	})

	t.Run("must_panics", func(t *testing.T) {
		for _, fn := range []func(){
			func() { MustParse("bad") },
			func() { MustNewStrong("bad quote\"") },
			func() { MustNewWeak("bad space") },
		} {
			func() {
				defer func() {
					if recover() == nil {
						t.Errorf("expected panic")
					}
				}()
				fn()
			}()
		}
	})
}

func TestOptionValidation(t *testing.T) {
	tests := []struct {
		name string
		call func() error
	}{
		{
			name: "parse_negative_max_length",
			call: func() error { _, err := Parse(`"a"`, ParseOptions{MaxLength: -5}); return err },
		},
		{
			name: "parse_blank_field",
			call: func() error { _, err := Parse(`"a"`, ParseOptions{Field: "   "}); return err },
		},
		{
			name: "parse_invalid_utf8_field",
			call: func() error { _, err := Parse(`"a"`, ParseOptions{Field: "\xff"}); return err },
		},
		{
			name: "parse_whitespace_domain",
			call: func() error { _, err := Parse(`"a"`, ParseOptions{ErrorDomain: "example.com bad"}); return err },
		},
		{
			name: "parse_multiple_options",
			call: func() error { _, err := Parse(`"a"`, ParseOptions{}, ParseOptions{}); return err },
		},
		{
			name: "new_strong_negative_max_length",
			call: func() error { _, err := NewStrong("a", TagOptions{MaxLength: -1}); return err },
		},
		{
			name: "new_strong_multiple_options",
			call: func() error { _, err := NewStrong("a", TagOptions{}, TagOptions{}); return err },
		},
		{
			name: "new_weak_blank_field",
			call: func() error { _, err := NewWeak("a", TagOptions{Field: " \t "}); return err },
		},
		{
			name: "new_weak_invalid_domain",
			call: func() error { _, err := NewWeak("a", TagOptions{ErrorDomain: "\x7f"}); return err },
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.call()
			if !errors.Is(err, ErrInvalidOption) {
				t.Errorf("err = %v, want ErrInvalidOption", err)
			}
			if _, ok := aipstatus.FromError(err); ok {
				t.Errorf("ErrInvalidOption should be plain error, not *aipstatus.Error")
			}
		})
	}
}

func TestComputeStrongAndWeak(t *testing.T) {
	s1 := ComputeStrong([]byte("hello"), []byte("world"))
	w1 := ComputeWeak([]byte("hello"), []byte("world"))

	if !s1.IsStrong() || s1.IsWeak() || s1.IsZero() {
		t.Fatalf("ComputeStrong returned invalid ETag: %q", s1)
	}
	if !w1.IsWeak() || w1.IsStrong() || w1.IsZero() {
		t.Fatalf("ComputeWeak returned invalid ETag: %q", w1)
	}
	if len(s1.Value()) != 43 {
		t.Errorf("len(Value()) = %d, want 43", len(s1.Value()))
	}
	if s1.Value() != w1.Value() {
		t.Errorf("strong value %q != weak value %q", s1.Value(), w1.Value())
	}
	if !s1.WeakEqual(w1) || s1.StrongEqual(w1) {
		t.Errorf("expected WeakEqual=true and StrongEqual=false")
	}

	roundTripped, err := Parse(s1.String())
	if err != nil || roundTripped != s1 {
		t.Errorf("Parse(%q) = (%q, %v), want %q", s1.String(), roundTripped, err, s1)
	}
	roundTrippedWeak, err := Parse(w1.String())
	if err != nil || roundTrippedWeak != w1 {
		t.Errorf("Parse(%q) = (%q, %v), want %q", w1.String(), roundTrippedWeak, err, w1)
	}

	a := ComputeStrong([]byte("ab"), []byte("c"))
	b := ComputeStrong([]byte("a"), []byte("bc"))
	if a == b {
		t.Errorf("length prefixing failed: %q == %q", a, b)
	}

	emptyNone := ComputeStrong()
	emptyOne := ComputeStrong([]byte{})
	if emptyNone == emptyOne {
		t.Errorf("part count separation failed: %q == %q", emptyNone, emptyOne)
	}
}

func TestETagComparisonAndZero(t *testing.T) {
	var zero ETag
	strongA := MustNewStrong("a")
	strongA2 := MustNewStrong("a")
	strongB := MustNewStrong("b")
	weakA := MustNewWeak("a")
	weakA2 := MustNewWeak("a")
	emptyStrong := MustNewStrong("")
	emptyWeak := MustNewWeak("")

	if !zero.IsZero() || zero.IsStrong() || zero.IsWeak() || zero.String() != "" || zero.Value() != "" {
		t.Fatalf("unexpected zero ETag behavior: %+v", zero)
	}
	if emptyStrong == zero || emptyWeak == zero {
		t.Fatalf("empty opaque tags must be distinct from zero ETag")
	}

	tests := []struct {
		name       string
		a, b       ETag
		wantStrong bool
		wantWeak   bool
	}{
		{"zero_zero", zero, zero, false, false},
		{"zero_strong", zero, strongA, false, false},
		{"strong_zero", strongA, zero, false, false},
		{"zero_empty_strong", zero, emptyStrong, false, false},
		{"strong_equal", strongA, strongA2, true, true},
		{"strong_diff", strongA, strongB, false, false},
		{"strong_weak_same_value", strongA, weakA, false, true},
		{"weak_strong_same_value", weakA, strongA, false, true},
		{"weak_weak_same_value", weakA, weakA2, false, true},
		{"empty_strong_empty_strong", emptyStrong, MustNewStrong(""), true, true},
		{"empty_strong_empty_weak", emptyStrong, emptyWeak, false, true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.a.StrongEqual(tc.b); got != tc.wantStrong {
				t.Errorf("%q.StrongEqual(%q) = %v, want %v", tc.a, tc.b, got, tc.wantStrong)
			}
			if got := tc.a.WeakEqual(tc.b); got != tc.wantWeak {
				t.Errorf("%q.WeakEqual(%q) = %v, want %v", tc.a, tc.b, got, tc.wantWeak)
			}
		})
	}
}

func TestETagTextMarshaling(t *testing.T) {
	type payload struct {
		Tag ETag `json:"tag"`
	}

	cases := []ETag{
		{},
		MustNewStrong("abc"),
		MustNewWeak("abc"),
		MustNewStrong(""),
		MustNewWeak(""),
	}
	for _, want := range cases {
		data, err := json.Marshal(payload{Tag: want})
		if err != nil {
			t.Fatalf("json.Marshal(%q) err = %v", want, err)
		}
		var got payload
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatalf("json.Unmarshal(%s) err = %v", data, err)
		}
		if diff := cmp.Diff(want, got.Tag, cmp.AllowUnexported(ETag{})); diff != "" {
			t.Errorf("round-trip mismatch (-want +got):\n%s", diff)
		}
	}

	var nilTag *ETag
	if err := nilTag.UnmarshalText([]byte(`"abc"`)); !errors.Is(err, ErrInvalidETag) {
		t.Errorf("nil UnmarshalText err = %v, want ErrInvalidETag", err)
	}

	var target ETag
	if err := target.UnmarshalText([]byte("unquoted")); !errors.Is(err, ErrInvalidETag) {
		t.Errorf("UnmarshalText(unquoted) err = %v, want ErrInvalidETag", err)
	}
}

func BenchmarkParse(b *testing.B) {
	raw := `"` + strings.Repeat("a", 43) + `"`
	b.ReportAllocs()
	for b.Loop() {
		_, err := Parse(raw)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkParseOptionalEmpty(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		tag, err := ParseOptional("")
		if err != nil || !tag.IsZero() {
			b.Fatal(err)
		}
	}
}

func BenchmarkComputeStrong(b *testing.B) {
	p1 := []byte("books/12345")
	p2 := []byte("2026-01-01T00:00:00Z")
	p3 := []byte("title:The Go Programming Language")
	b.ReportAllocs()
	for b.Loop() {
		_ = ComputeStrong(p1, p2, p3)
	}
}
