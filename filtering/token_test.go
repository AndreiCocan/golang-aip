package filtering

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestSpan(t *testing.T) {
	tests := []struct {
		name     string
		span     Span
		wantZero bool
		wantLen  int
		wantStr  string
	}{
		{name: "zero", span: Span{}, wantZero: true, wantLen: 0, wantStr: "0..0"},
		{name: "normal", span: Span{Start: 2, End: 7}, wantZero: false, wantLen: 5, wantStr: "2..7"},
		{name: "empty non-zero", span: Span{Start: 4, End: 4}, wantZero: false, wantLen: 0, wantStr: "4..4"},
		{name: "inverted", span: Span{Start: 8, End: 3}, wantZero: false, wantLen: 0, wantStr: "8..3"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.span.IsZero(); got != tc.wantZero {
				t.Errorf("IsZero() = %v, want %v", got, tc.wantZero)
			}
			if got := tc.span.Len(); got != tc.wantLen {
				t.Errorf("Len() = %d, want %d", got, tc.wantLen)
			}
			if got := tc.span.String(); got != tc.wantStr {
				t.Errorf("String() = %q, want %q", got, tc.wantStr)
			}
		})
	}
}

func TestPositionAt(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		offset int
		want   Position
	}{
		{name: "empty", input: "", offset: 0, want: Position{Offset: 0, Line: 1, Column: 1}},
		{name: "negative clamped", input: "abc", offset: -5, want: Position{Offset: 0, Line: 1, Column: 1}},
		{name: "overflow clamped", input: "abc", offset: 99, want: Position{Offset: 3, Line: 1, Column: 4}},
		{name: "single line middle", input: "a = b", offset: 4, want: Position{Offset: 4, Line: 1, Column: 5}},
		{name: "lf newline", input: "a\nb\nc", offset: 2, want: Position{Offset: 2, Line: 2, Column: 1}},
		{name: "lf third line", input: "a\nb\nc", offset: 4, want: Position{Offset: 4, Line: 3, Column: 1}},
		{name: "crlf before cr", input: "a\r\nb", offset: 1, want: Position{Offset: 1, Line: 1, Column: 2}},
		{name: "crlf between cr and lf", input: "a\r\nb", offset: 2, want: Position{Offset: 2, Line: 1, Column: 3}},
		{name: "crlf after newline", input: "a\r\nb", offset: 3, want: Position{Offset: 3, Line: 2, Column: 1}},
		{name: "standalone cr", input: "a\rb", offset: 2, want: Position{Offset: 2, Line: 2, Column: 1}},
		{name: "multibyte utf8", input: "café = 1", offset: 6, want: Position{Offset: 6, Line: 1, Column: 6}},
		{name: "multibyte mid-rune", input: "éa", offset: 1, want: Position{Offset: 1, Line: 1, Column: 2}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := PositionAt(tc.input, tc.offset)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("PositionAt(%q, %d) mismatch (-want +got):\n%s", tc.input, tc.offset, diff)
			}
		})
	}
}

func TestComparator(t *testing.T) {
	tests := []struct {
		op        Comparator
		wantValid bool
		wantStr   string
	}{
		{op: ComparatorUnspecified, wantValid: false, wantStr: ""},
		{op: ComparatorEquals, wantValid: true, wantStr: "="},
		{op: ComparatorNotEquals, wantValid: true, wantStr: "!="},
		{op: ComparatorLessThan, wantValid: true, wantStr: "<"},
		{op: ComparatorLessEquals, wantValid: true, wantStr: "<="},
		{op: ComparatorGreaterThan, wantValid: true, wantStr: ">"},
		{op: ComparatorGreaterEquals, wantValid: true, wantStr: ">="},
		{op: ComparatorHas, wantValid: true, wantStr: ":"},
		{op: Comparator(99), wantValid: false, wantStr: "COMPARATOR(99)"},
	}
	for _, tc := range tests {
		if got := tc.op.Valid(); got != tc.wantValid {
			t.Errorf("Comparator(%d).Valid() = %v, want %v", tc.op, got, tc.wantValid)
		}
		if got := tc.op.String(); got != tc.wantStr {
			t.Errorf("Comparator(%d).String() = %q, want %q", tc.op, got, tc.wantStr)
		}
	}
}

func TestNegationOp(t *testing.T) {
	tests := []struct {
		op        NegationOp
		wantValid bool
		wantStr   string
	}{
		{op: NegationOp(0), wantValid: false, wantStr: "NEGATION_OP(0)"},
		{op: NegationNot, wantValid: true, wantStr: "NOT"},
		{op: NegationMinus, wantValid: true, wantStr: "-"},
		{op: NegationOp(9), wantValid: false, wantStr: "NEGATION_OP(9)"},
	}
	for _, tc := range tests {
		if got := tc.op.Valid(); got != tc.wantValid {
			t.Errorf("NegationOp(%d).Valid() = %v, want %v", tc.op, got, tc.wantValid)
		}
		if got := tc.op.String(); got != tc.wantStr {
			t.Errorf("NegationOp(%d).String() = %q, want %q", tc.op, got, tc.wantStr)
		}
	}
}

func TestSegmentKindAndSegment(t *testing.T) {
	kindTests := []struct {
		kind      SegmentKind
		wantValid bool
		wantStr   string
	}{
		{kind: SegmentKind(0), wantValid: false, wantStr: "SEGMENT_KIND(0)"},
		{kind: SegmentText, wantValid: true, wantStr: "TEXT"},
		{kind: SegmentString, wantValid: true, wantStr: "STRING"},
		{kind: SegmentKeyword, wantValid: true, wantStr: "KEYWORD"},
		{kind: SegmentKind(7), wantValid: false, wantStr: "SEGMENT_KIND(7)"},
	}
	for _, tc := range kindTests {
		if got := tc.kind.Valid(); got != tc.wantValid {
			t.Errorf("SegmentKind(%d).Valid() = %v, want %v", tc.kind, got, tc.wantValid)
		}
		if got := tc.kind.String(); got != tc.wantStr {
			t.Errorf("SegmentKind(%d).String() = %q, want %q", tc.kind, got, tc.wantStr)
		}
	}

	var zero Segment
	if zero.Kind().Valid() || zero.Value() != "" || zero.Quoted() || !zero.Span().IsZero() || zero.String() != "" {
		t.Errorf("unexpected zero Segment state: %+v", zero)
	}

	textSeg := Segment{kind: SegmentText, value: "title", span: Span{Start: 0, End: 5}}
	if textSeg.Kind() != SegmentText || textSeg.Value() != "title" || textSeg.Quoted() || textSeg.Span() != (Span{Start: 0, End: 5}) || textSeg.String() != "title" {
		t.Errorf("unexpected text segment: %+v", textSeg)
	}

	strSeg := Segment{kind: SegmentString, value: "a\"b\nc\x00\x1f", span: Span{Start: 0, End: 10}}
	if strSeg.Kind() != SegmentString || !strSeg.Quoted() || strSeg.Value() != "a\"b\nc\x00\x1f" {
		t.Errorf("unexpected string segment: %+v", strSeg)
	}
	wantQuoted := `"a\"b\nc\0\x1f"`
	if got := strSeg.String(); got != wantQuoted {
		t.Errorf("string segment String() = %q, want %q", got, wantQuoted)
	}

	kwSeg := Segment{kind: SegmentKeyword, value: "AND", span: Span{Start: 2, End: 5}}
	if kwSeg.Kind() != SegmentKeyword || kwSeg.Quoted() || kwSeg.String() != "AND" {
		t.Errorf("unexpected keyword segment: %+v", kwSeg)
	}
}
