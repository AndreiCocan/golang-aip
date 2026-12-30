package fields

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

func assertStatusErr(t *testing.T, err error, wantSentinel error, wantReason, wantDomain, wantField string) {
	t.Helper()
	if err == nil {
		t.Fatalf("got nil error, want %v", wantSentinel)
	}
	if !errors.Is(err, wantSentinel) {
		t.Errorf("errors.Is(%v, %v) = false", err, wantSentinel)
	}
	if got := aipstatus.CodeOf(err); got != aipstatus.CodeInvalidArgument {
		t.Errorf("CodeOf(err) = %v, want INVALID_ARGUMENT", got)
	}
	if wantDomain == "" {
		wantDomain = DefaultErrorDomain
	}
	if !errors.Is(err, aipstatus.MatchReason(wantDomain, wantReason)) {
		t.Errorf("error %v does not match reason %s/%s", err, wantDomain, wantReason)
	}
	if wantField != "" {
		br, ok := aipstatus.DetailAs[aipstatus.BadRequest](err)
		if !ok || len(br.FieldViolations) == 0 {
			t.Fatalf("expected BadRequest detail on %v", err)
		}
		if br.FieldViolations[0].Field != wantField {
			t.Errorf("BadRequest field = %q, want %q", br.FieldViolations[0].Field, wantField)
		}
	}
}

func TestMaskStatesAndConstructors(t *testing.T) {
	var zero Mask
	if !zero.IsOmitted() || zero.IsEmpty() || zero.IsWildcard() || zero.Len() != 0 || zero.String() != "" {
		t.Fatalf("zero Mask unexpected: %+v", zero)
	}
	if !zero.Equal(Omitted()) {
		t.Error("zero Mask != Omitted()")
	}
	if zero.Equal(Empty()) || zero.Equal(Wildcard()) {
		t.Error("Omitted() equal to Empty() or Wildcard()")
	}

	empty := Empty()
	if empty.IsOmitted() || !empty.IsEmpty() || empty.IsWildcard() || empty.Len() != 0 || empty.String() != "" {
		t.Fatalf("Empty() unexpected: %+v", empty)
	}
	if empty.PathStrings() != nil || len(slices.Collect(empty.Paths())) != 0 {
		t.Error("Empty() should yield no paths")
	}

	parsedEmpty := MustParse("")
	if !parsedEmpty.IsEmpty() || !parsedEmpty.Equal(empty) {
		t.Error("Parse(\"\") != Empty()")
	}
	if !MustParsePaths(nil).IsEmpty() || !MustParsePaths([]string{}).IsEmpty() {
		t.Error("ParsePaths(empty) != Empty()")
	}

	wc := Wildcard()
	if wc.IsOmitted() || wc.IsEmpty() || !wc.IsWildcard() || wc.Len() != 1 || wc.String() != "*" {
		t.Fatalf("Wildcard() unexpected: %+v", wc)
	}
	if diff := cmp.Diff([]string{"*"}, wc.PathStrings()); diff != "" {
		t.Errorf("Wildcard().PathStrings() mismatch:\n%s", diff)
	}
	wcPaths := slices.Collect(wc.Paths())
	if len(wcPaths) != 1 || !wcPaths[0].IsWildcard() || !wcPaths[0].HasWildcard() || wcPaths[0].String() != "*" {
		t.Errorf("Wildcard().Paths() = %v", wcPaths)
	}
	if !MustParse("*").Equal(wc) || !MustParsePaths([]string{"*"}).Equal(wc) {
		t.Error("Parse(*) / ParsePaths([*]) != Wildcard()")
	}
}

func TestParseValidCases(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		opts     []ParseOptions
		want     []string
		wantStr  string
		wantNorm []string
	}{
		{
			name:     "single_field",
			input:    "title",
			want:     []string{"title"},
			wantStr:  "title",
			wantNorm: []string{"title"},
		},
		{
			name:     "multiple_nested",
			input:    "author.given_name,title,author.family_name",
			want:     []string{"author.given_name", "title", "author.family_name"},
			wantStr:  "author.given_name,title,author.family_name",
			wantNorm: []string{"author.family_name", "author.given_name", "title"},
		},
		{
			name:     "subsumption_and_dedup",
			input:    "author.given_name,author,title,title,author.family_name",
			want:     []string{"author.given_name", "author", "title", "title", "author.family_name"},
			wantStr:  "author.given_name,author,title,title,author.family_name",
			wantNorm: []string{"author", "title"},
		},
		{
			name:     "deep_path_over_inline_cap",
			input:    "a.b.c.d.e.f",
			want:     []string{"a.b.c.d.e.f"},
			wantStr:  "a.b.c.d.e.f",
			wantNorm: []string{"a.b.c.d.e.f"},
		},
		{
			name:     "map_keys_backticks_comma_dot_escaped",
			input:    "reviews.`John Smith`.rating,labels.`a,b.c`,labels.`x``y`,labels.0",
			opts:     []ParseOptions{{AllowMapKeys: true}},
			want:     []string{"reviews.`John Smith`.rating", "labels.`a,b.c`", "labels.`x``y`", "labels.0"},
			wantStr:  "reviews.`John Smith`.rating,labels.`a,b.c`,labels.`x``y`,labels.0",
			wantNorm: []string{"labels.0", "labels.`a,b.c`", "labels.`x``y`", "reviews.`John Smith`.rating"},
		},
		{
			name:     "collection_wildcards",
			input:    "authors.*.given_name,reviews.*.rating",
			opts:     []ParseOptions{{AllowCollectionWildcards: true}},
			want:     []string{"authors.*.given_name", "reviews.*.rating"},
			wantStr:  "authors.*.given_name,reviews.*.rating",
			wantNorm: []string{"authors.*.given_name", "reviews.*.rating"},
		},
		{
			name:     "merged_multiple_option_structs",
			input:    "authors.*.given_name,labels.0",
			opts:     []ParseOptions{{AllowMapKeys: true, MaxPaths: 1}, {AllowCollectionWildcards: true, MaxPaths: 4}},
			want:     []string{"authors.*.given_name", "labels.0"},
			wantStr:  "authors.*.given_name,labels.0",
			wantNorm: []string{"authors.*.given_name", "labels.0"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, err := Parse(tc.input, tc.opts...)
			if err != nil {
				t.Fatalf("Parse(%q) unexpected err: %v", tc.input, err)
			}
			if diff := cmp.Diff(tc.want, m.PathStrings()); diff != "" {
				t.Errorf("PathStrings() mismatch (-want +got):\n%s", diff)
			}
			if m.String() != tc.wantStr {
				t.Errorf("String() = %q, want %q", m.String(), tc.wantStr)
			}
			norm := m.Normalize()
			if diff := cmp.Diff(tc.wantNorm, norm.PathStrings()); diff != "" {
				t.Errorf("Normalize().PathStrings() mismatch (-want +got):\n%s", diff)
			}
			if !m.Equal(norm) {
				t.Error("m.Equal(m.Normalize()) = false, want true")
			}

			m2, err := ParsePaths(tc.want, tc.opts...)
			if err != nil {
				t.Fatalf("ParsePaths(%v) unexpected err: %v", tc.want, err)
			}
			if !m.Equal(m2) {
				t.Errorf("Parse and ParsePaths produced unequal masks: %v vs %v", m, m2)
			}
		})
	}
}

func TestParseErrors(t *testing.T) {
	tests := []struct {
		name         string
		input        string
		opts         []ParseOptions
		wantSentinel error
		wantReason   string
	}{
		{name: "invalid_utf8", input: "title,\xff", wantSentinel: ErrInvalidUTF8, wantReason: ReasonInvalidUTF8},
		{name: "trailing_comma", input: "a,", wantSentinel: ErrInvalidSyntax, wantReason: ReasonInvalidSyntax},
		{name: "leading_comma", input: ",a", wantSentinel: ErrInvalidSyntax, wantReason: ReasonInvalidSyntax},
		{name: "empty_between_commas", input: "a,,b", wantSentinel: ErrInvalidSyntax, wantReason: ReasonInvalidSyntax},
		{name: "whitespace_only", input: " ", wantSentinel: ErrInvalidSyntax, wantReason: ReasonInvalidSyntax},
		{name: "leading_whitespace", input: " a", wantSentinel: ErrInvalidSyntax, wantReason: ReasonInvalidSyntax},
		{name: "whitespace_after_comma", input: "a, b", wantSentinel: ErrInvalidSyntax, wantReason: ReasonInvalidSyntax},
		{name: "leading_dot", input: ".a", wantSentinel: ErrInvalidSyntax, wantReason: ReasonInvalidSyntax},
		{name: "trailing_dot", input: "a.", wantSentinel: ErrInvalidSyntax, wantReason: ReasonInvalidSyntax},
		{name: "double_dot", input: "a..b", wantSentinel: ErrInvalidSyntax, wantReason: ReasonInvalidSyntax},
		{name: "mixed_wildcard_first", input: "*,title", wantSentinel: ErrInvalidSyntax, wantReason: ReasonInvalidSyntax},
		{name: "mixed_wildcard_second", input: "title,*", wantSentinel: ErrInvalidSyntax, wantReason: ReasonInvalidSyntax},
		{name: "double_wildcard", input: "*,*", wantSentinel: ErrInvalidSyntax, wantReason: ReasonInvalidSyntax},
		{name: "wildcard_prefix", input: "*.title", opts: []ParseOptions{{AllowCollectionWildcards: true}}, wantSentinel: ErrInvalidSyntax, wantReason: ReasonInvalidSyntax},
		{name: "collection_wildcard_disabled", input: "authors.*.name", wantSentinel: ErrWildcardNotAllowed, wantReason: ReasonWildcardNotAllowed},
		{name: "numeric_segment_disabled", input: "authors.0", wantSentinel: ErrRepeatedIndexNotAllowed, wantReason: ReasonRepeatedIndexNotAllowed},
		{name: "numeric_top_level_even_with_map_keys", input: "0", opts: []ParseOptions{{AllowMapKeys: true}}, wantSentinel: ErrRepeatedIndexNotAllowed, wantReason: ReasonRepeatedIndexNotAllowed},
		{name: "backtick_disabled", input: "reviews.`John Smith`", wantSentinel: ErrMapKeyNotAllowed, wantReason: ReasonMapKeyNotAllowed},
		{name: "backtick_top_level", input: "`foo`", opts: []ParseOptions{{AllowMapKeys: true}}, wantSentinel: ErrInvalidSyntax, wantReason: ReasonInvalidSyntax},
		{name: "unclosed_backtick", input: "reviews.`John Smith", opts: []ParseOptions{{AllowMapKeys: true}}, wantSentinel: ErrInvalidSyntax, wantReason: ReasonInvalidSyntax},
		{name: "partial_backtick_suffix", input: "reviews.`John`Smith", opts: []ParseOptions{{AllowMapKeys: true}}, wantSentinel: ErrInvalidSyntax, wantReason: ReasonInvalidSyntax},
		{name: "partial_backtick_mid", input: "reviews.John`Smith`", opts: []ParseOptions{{AllowMapKeys: true}}, wantSentinel: ErrInvalidSyntax, wantReason: ReasonInvalidSyntax},
		{name: "invalid_char_hyphen", input: "foo-bar", wantSentinel: ErrInvalidSyntax, wantReason: ReasonInvalidSyntax},
		{name: "max_paths_exceeded", input: "a,b,c", opts: []ParseOptions{{MaxPaths: 2}}, wantSentinel: ErrTooManyPaths, wantReason: ReasonTooManyPaths},
		{name: "max_depth_exceeded", input: "a.b.c", opts: []ParseOptions{{MaxDepth: 2}}, wantSentinel: ErrTooDeep, wantReason: ReasonTooDeep},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			opts := append(slices.Clone(tc.opts), ParseOptions{Field: "update_mask", ErrorDomain: "library.example.com"})
			_, err := Parse(tc.input, opts...)
			assertStatusErr(t, err, tc.wantSentinel, tc.wantReason, "library.example.com", "update_mask")
		})
	}
}

func TestParsePathsErrors(t *testing.T) {
	tests := []struct {
		name         string
		paths        []string
		opts         []ParseOptions
		wantSentinel error
		wantReason   string
	}{
		{name: "empty_element", paths: []string{""}, wantSentinel: ErrInvalidSyntax, wantReason: ReasonInvalidSyntax},
		{name: "mixed_wildcard", paths: []string{"*", "title"}, wantSentinel: ErrInvalidSyntax, wantReason: ReasonInvalidSyntax},
		{name: "invalid_utf8", paths: []string{"\xff"}, wantSentinel: ErrInvalidUTF8, wantReason: ReasonInvalidUTF8},
		{name: "comma_inside_path", paths: []string{"a,b"}, wantSentinel: ErrInvalidSyntax, wantReason: ReasonInvalidSyntax},
		{name: "too_many", paths: []string{"a", "b", "c"}, opts: []ParseOptions{{MaxPaths: 2}}, wantSentinel: ErrTooManyPaths, wantReason: ReasonTooManyPaths},
		{name: "too_deep", paths: []string{"a.b.c"}, opts: []ParseOptions{{MaxDepth: 2}}, wantSentinel: ErrTooDeep, wantReason: ReasonTooDeep},
		{name: "numeric_segment", paths: []string{"authors.0"}, wantSentinel: ErrRepeatedIndexNotAllowed, wantReason: ReasonRepeatedIndexNotAllowed},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParsePaths(tc.paths, tc.opts...)
			assertStatusErr(t, err, tc.wantSentinel, tc.wantReason, DefaultErrorDomain, "")
		})
	}
}

func TestParseOptionErrors(t *testing.T) {
	badOpts := [][]ParseOptions{
		{{MaxPaths: -1}},
		{{MaxDepth: -1}},
		{{ErrorDomain: "bad domain"}},
		{{Field: "   "}},
		{{Field: "\xff"}},
		{{MaxPaths: 10}, {MaxDepth: -2}},
	}
	for _, opts := range badOpts {
		if _, err := Parse("title", opts...); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("Parse with %v err = %v, want ErrInvalidOption", opts, err)
		}
		if _, err := ParsePaths([]string{"title"}, opts...); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("ParsePaths with %v err = %v, want ErrInvalidOption", opts, err)
		}
	}
}

func TestMustParsePanics(t *testing.T) {
	t.Run("MustParse", func(t *testing.T) {
		defer func() {
			if r := recover(); r == nil {
				t.Fatal("MustParse did not panic")
			}
		}()
		MustParse("a,,b")
	})
	t.Run("MustParsePaths", func(t *testing.T) {
		defer func() {
			if r := recover(); r == nil {
				t.Fatal("MustParsePaths did not panic")
			}
		}()
		MustParsePaths([]string{""})
	})
}

func TestMaskCoversAndSegments(t *testing.T) {
	m := MustParse("author,reviews.`John Smith`,labels.0", ParseOptions{AllowMapKeys: true})

	tests := []struct {
		path string
		want bool
	}{
		{path: "author", want: true},
		{path: "author.given_name", want: true},
		{path: "author_id", want: false},
		{path: "reviews.`John Smith`", want: true},
		{path: "reviews.`John Smith`.rating", want: true},
		{path: "reviews.other", want: false},
		{path: "labels.0", want: true},
		{path: "", want: false},
		{path: "invalid..path", want: false},
		{path: "\xff", want: false},
	}
	for _, tc := range tests {
		if got := m.Covers(tc.path); got != tc.want {
			t.Errorf("Covers(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}

	if !Wildcard().Covers("anything.nested") || Wildcard().Covers("") {
		t.Error("Wildcard().Covers unexpected")
	}
	if Empty().Covers("title") || Omitted().Covers("title") {
		t.Error("Empty/Omitted().Covers unexpected")
	}

	paths := slices.Collect(m.Paths())
	reviewPath := paths[1]
	if !reviewPath.HasMapKey() || reviewPath.HasWildcard() || reviewPath.Len() != 2 {
		t.Fatalf("reviewPath unexpected: %+v", reviewPath)
	}
	seg, ok := reviewPath.Segment(1)
	if !ok || seg.Kind() != SegmentMapKey || seg.Value() != "John Smith" || seg.String() != "`John Smith`" {
		t.Errorf("Segment(1) = (%v, %v)", seg, ok)
	}
	if _, ok := reviewPath.Segment(-1); ok {
		t.Error("Segment(-1) returned ok")
	}
	if _, ok := reviewPath.Segment(5); ok {
		t.Error("Segment(5) returned ok")
	}
	if len(slices.Collect(reviewPath.Segments())) != 2 {
		t.Error("Segments() count != 2")
	}
	if !SegmentField.Valid() || !SegmentWildcard.Valid() || !SegmentMapKey.Valid() || SegmentKind(0).Valid() {
		t.Error("SegmentKind.Valid() unexpected")
	}
	if SegmentField.String() != "FIELD" || SegmentWildcard.String() != "WILDCARD" || SegmentMapKey.String() != "MAP_KEY" || SegmentKind(9).String() != "SEGMENT_KIND(9)" {
		t.Error("SegmentKind.String() unexpected")
	}
}

func TestMaskCoversDeepPathBeyondDefaultMaxDepth(t *testing.T) {
	parts := make([]string, DefaultMaxDepth+5)
	for i := range parts {
		parts[i] = "nested"
	}
	deepPath := strings.Join(parts, ".")

	m := MustParse(deepPath, ParseOptions{MaxDepth: len(parts)})
	if !m.Covers(deepPath) {
		t.Errorf("m.Covers(deepPath) = false, want true")
	}
	if !m.Covers(deepPath + ".leaf") {
		t.Errorf("m.Covers(deepPath.leaf) = false, want true")
	}
	if !Wildcard().Covers(deepPath) {
		t.Errorf("Wildcard().Covers(deepPath) = false, want true")
	}
}

func TestParseCanonicalBacktickNumericMapKey(t *testing.T) {
	quoted := MustParse("labels.`0`", ParseOptions{AllowMapKeys: true})
	unquoted := MustParse("labels.0", ParseOptions{AllowMapKeys: true})

	if !quoted.Equal(unquoted) {
		t.Fatalf("quoted.Equal(unquoted) = false, want true")
	}
	if quoted.String() != "labels.0" {
		t.Errorf("quoted.String() = %q, want %q", quoted.String(), "labels.0")
	}
	if quoted.Normalize().String() != unquoted.Normalize().String() {
		t.Errorf("Normalize().String() mismatch: %q vs %q", quoted.Normalize().String(), unquoted.Normalize().String())
	}
	if diff := cmp.Diff(unquoted.PathStrings(), quoted.PathStrings()); diff != "" {
		t.Errorf("PathStrings() mismatch (-want +got):\n%s", diff)
	}

	quotedPaths := MustParsePaths([]string{"labels.`0`", "reviews.`John Smith`.rating"}, ParseOptions{AllowMapKeys: true})
	unquotedPaths := MustParsePaths([]string{"labels.0", "reviews.`John Smith`.rating"}, ParseOptions{AllowMapKeys: true})
	if !quotedPaths.Equal(unquotedPaths) {
		t.Fatalf("ParsePaths quoted.Equal(unquoted) = false, want true")
	}
	if quotedPaths.String() != unquotedPaths.String() {
		t.Errorf("ParsePaths String() mismatch: %q vs %q", quotedPaths.String(), unquotedPaths.String())
	}
}

func BenchmarkParse(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		m, err := Parse("author.family_name,author.given_name,rating,title")
		if err != nil {
			b.Fatal(err)
		}
		_ = m
	}
}

func BenchmarkParsePaths(b *testing.B) {
	paths := []string{"author.family_name", "author.given_name", "rating", "title"}
	b.ReportAllocs()
	for b.Loop() {
		m, err := ParsePaths(paths)
		if err != nil {
			b.Fatal(err)
		}
		_ = m
	}
}

func BenchmarkMaskEqual(b *testing.B) {
	m1 := MustParse("author.family_name,author.given_name,rating,title")
	m2 := MustParse("author.family_name,author.given_name,rating,title")
	b.ReportAllocs()
	for b.Loop() {
		if !m1.Equal(m2) {
			b.Fatal("expected equal")
		}
	}
}
