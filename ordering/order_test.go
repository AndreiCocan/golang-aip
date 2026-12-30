package ordering

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

func assertStatusError(t *testing.T, err error, wantCause error, wantReason, wantDomain, wantField string) {
	t.Helper()
	if err == nil {
		t.Fatalf("got nil error, want cause %v", wantCause)
	}
	if !errors.Is(err, wantCause) {
		t.Errorf("errors.Is(%v, %v) = false, want true", err, wantCause)
	}
	var st *aipstatus.Error
	if !errors.As(err, &st) {
		t.Fatalf("error %T is not *aipstatus.Error", err)
	}
	if st.Code() != aipstatus.CodeInvalidArgument {
		t.Errorf("Code() = %s, want %s", st.Code(), aipstatus.CodeInvalidArgument)
	}
	info := st.ErrorInfo()
	if info.Reason != wantReason {
		t.Errorf("ErrorInfo().Reason = %q, want %q", info.Reason, wantReason)
	}
	if wantDomain == "" {
		wantDomain = DefaultErrorDomain
	}
	if info.Domain != wantDomain {
		t.Errorf("ErrorInfo().Domain = %q, want %q", info.Domain, wantDomain)
	}
	if wantField == "" {
		if _, ok := aipstatus.DetailAs[aipstatus.BadRequest](st); ok {
			t.Errorf("unexpected BadRequest detail when no field option was set")
		}
		return
	}
	br, ok := aipstatus.DetailAs[aipstatus.BadRequest](st)
	if !ok {
		t.Fatalf("missing BadRequest detail for field %q", wantField)
	}
	if len(br.FieldViolations) != 1 {
		t.Fatalf("len(FieldViolations) = %d, want 1", len(br.FieldViolations))
	}
	fv := br.FieldViolations[0]
	if fv.Field != wantField {
		t.Errorf("FieldViolation.Field = %q, want %q", fv.Field, wantField)
	}
	if fv.Reason != wantReason {
		t.Errorf("FieldViolation.Reason = %q, want %q", fv.Reason, wantReason)
	}
}

func TestDirection(t *testing.T) {
	tests := []struct {
		dir         Direction
		wantValid   bool
		wantStr     string
		wantReverse Direction
	}{
		{dir: Asc, wantValid: true, wantStr: "ASC", wantReverse: Desc},
		{dir: Desc, wantValid: true, wantStr: "DESC", wantReverse: Asc},
		{dir: Direction(99), wantValid: false, wantStr: "DIRECTION(99)", wantReverse: Direction(99)},
	}
	for _, tc := range tests {
		if got := tc.dir.Valid(); got != tc.wantValid {
			t.Errorf("Direction(%d).Valid() = %v, want %v", tc.dir, got, tc.wantValid)
		}
		if got := tc.dir.String(); got != tc.wantStr {
			t.Errorf("Direction(%d).String() = %q, want %q", tc.dir, got, tc.wantStr)
		}
		if got := tc.dir.Reverse(); got != tc.wantReverse {
			t.Errorf("Direction(%d).Reverse() = %v, want %v", tc.dir, got, tc.wantReverse)
		}
	}
}

func TestNullsOrder(t *testing.T) {
	tests := []struct {
		nulls       NullsOrder
		wantValid   bool
		wantStr     string
		wantEffAsc  NullsOrder
		wantEffDesc NullsOrder
	}{
		{nulls: NullsDefault, wantValid: true, wantStr: "DEFAULT", wantEffAsc: NullsLast, wantEffDesc: NullsFirst},
		{nulls: NullsFirst, wantValid: true, wantStr: "FIRST", wantEffAsc: NullsFirst, wantEffDesc: NullsFirst},
		{nulls: NullsLast, wantValid: true, wantStr: "LAST", wantEffAsc: NullsLast, wantEffDesc: NullsLast},
		{nulls: NullsOrder(7), wantValid: false, wantStr: "NULLS_ORDER(7)", wantEffAsc: NullsLast, wantEffDesc: NullsFirst},
	}
	for _, tc := range tests {
		if got := tc.nulls.Valid(); got != tc.wantValid {
			t.Errorf("NullsOrder(%d).Valid() = %v, want %v", tc.nulls, got, tc.wantValid)
		}
		if got := tc.nulls.String(); got != tc.wantStr {
			t.Errorf("NullsOrder(%d).String() = %q, want %q", tc.nulls, got, tc.wantStr)
		}
		if got := tc.nulls.Effective(Asc); got != tc.wantEffAsc {
			t.Errorf("NullsOrder(%d).Effective(Asc) = %v, want %v", tc.nulls, got, tc.wantEffAsc)
		}
		if got := tc.nulls.Effective(Desc); got != tc.wantEffDesc {
			t.Errorf("NullsOrder(%d).Effective(Desc) = %v, want %v", tc.nulls, got, tc.wantEffDesc)
		}
	}
}

func TestParseValid(t *testing.T) {
	type wantTerm struct {
		path string
		segs []string
		dir  Direction
		str  string
	}
	tests := []struct {
		name      string
		raw       string
		opts      []ParseOptions
		wantStr   string
		wantTerms []wantTerm
	}{
		{
			name:    "empty",
			raw:     "",
			wantStr: "",
		},
		{
			name:    "spaces only",
			raw:     "     ",
			wantStr: "",
		},
		{
			name:    "single asc implicit",
			raw:     "create_time",
			wantStr: "create_time",
			wantTerms: []wantTerm{
				{path: "create_time", segs: []string{"create_time"}, dir: Asc, str: "create_time"},
			},
		},
		{
			name:    "single desc",
			raw:     "create_time desc",
			wantStr: "create_time desc",
			wantTerms: []wantTerm{
				{path: "create_time", segs: []string{"create_time"}, dir: Desc, str: "create_time desc"},
			},
		},
		{
			name:    "spaces around commas and ends",
			raw:     "  foo ,  bar   desc  ,baz  ",
			wantStr: "foo, bar desc, baz",
			wantTerms: []wantTerm{
				{path: "foo", segs: []string{"foo"}, dir: Asc, str: "foo"},
				{path: "bar", segs: []string{"bar"}, dir: Desc, str: "bar desc"},
				{path: "baz", segs: []string{"baz"}, dir: Asc, str: "baz"},
			},
		},
		{
			name:    "dotted segments",
			raw:     "author.address.city, _meta._v1 desc",
			wantStr: "author.address.city, _meta._v1 desc",
			wantTerms: []wantTerm{
				{path: "author.address.city", segs: []string{"author", "address", "city"}, dir: Asc, str: "author.address.city"},
				{path: "_meta._v1", segs: []string{"_meta", "_v1"}, dir: Desc, str: "_meta._v1 desc"},
			},
		},
		{
			name:    "overflow segments beyond inline cap",
			raw:     "a.b.c.d.e.f desc",
			wantStr: "a.b.c.d.e.f desc",
			wantTerms: []wantTerm{
				{path: "a.b.c.d.e.f", segs: []string{"a", "b", "c", "d", "e", "f"}, dir: Desc, str: "a.b.c.d.e.f desc"},
			},
		},
		{
			name:    "overflow terms beyond inline and linear scan cap",
			raw:     "f1, f2 desc, f3, f4, f5 desc, f6, f7, f8, f9, f10 desc",
			wantStr: "f1, f2 desc, f3, f4, f5 desc, f6, f7, f8, f9, f10 desc",
			wantTerms: []wantTerm{
				{path: "f1", segs: []string{"f1"}, dir: Asc, str: "f1"},
				{path: "f2", segs: []string{"f2"}, dir: Desc, str: "f2 desc"},
				{path: "f3", segs: []string{"f3"}, dir: Asc, str: "f3"},
				{path: "f4", segs: []string{"f4"}, dir: Asc, str: "f4"},
				{path: "f5", segs: []string{"f5"}, dir: Desc, str: "f5 desc"},
				{path: "f6", segs: []string{"f6"}, dir: Asc, str: "f6"},
				{path: "f7", segs: []string{"f7"}, dir: Asc, str: "f7"},
				{path: "f8", segs: []string{"f8"}, dir: Asc, str: "f8"},
				{path: "f9", segs: []string{"f9"}, dir: Asc, str: "f9"},
				{path: "f10", segs: []string{"f10"}, dir: Desc, str: "f10 desc"},
			},
		},
		{
			name:    "field named desc implicit asc",
			raw:     "desc",
			wantStr: "desc",
			wantTerms: []wantTerm{
				{path: "desc", segs: []string{"desc"}, dir: Asc, str: "desc"},
			},
		},
		{
			name:    "field named desc explicit desc",
			raw:     "desc" + " desc",
			wantStr: "desc" + " desc",
			wantTerms: []wantTerm{
				{path: "desc", segs: []string{"desc"}, dir: Desc, str: "desc" + " desc"},
			},
		},
		{
			name:    "field named asc implicit asc",
			raw:     "asc, asc_2 desc",
			wantStr: "asc, asc_2 desc",
			wantTerms: []wantTerm{
				{path: "asc", segs: []string{"asc"}, dir: Asc, str: "asc"},
				{path: "asc_2", segs: []string{"asc_2"}, dir: Desc, str: "asc_2 desc"},
			},
		},
		{
			name:    "explicit asc allowed",
			raw:     "foo asc, asc asc, bar desc",
			opts:    []ParseOptions{{AllowExplicitAsc: true}},
			wantStr: "foo, asc, bar desc",
			wantTerms: []wantTerm{
				{path: "foo", segs: []string{"foo"}, dir: Asc, str: "foo"},
				{path: "asc", segs: []string{"asc"}, dir: Asc, str: "asc"},
				{path: "bar", segs: []string{"bar"}, dir: Desc, str: "bar desc"},
			},
		},
		{
			name:    "case insensitive desc",
			raw:     "foo DESC, bar DeSc",
			opts:    []ParseOptions{{CaseInsensitiveDirection: true}},
			wantStr: "foo desc, bar desc",
			wantTerms: []wantTerm{
				{path: "foo", segs: []string{"foo"}, dir: Desc, str: "foo desc"},
				{path: "bar", segs: []string{"bar"}, dir: Desc, str: "bar desc"},
			},
		},
		{
			name:    "case insensitive and explicit asc",
			raw:     "foo ASC, bar DESC",
			opts:    []ParseOptions{{AllowExplicitAsc: true, CaseInsensitiveDirection: true}},
			wantStr: "foo, bar desc",
			wantTerms: []wantTerm{
				{path: "foo", segs: []string{"foo"}, dir: Asc, str: "foo"},
				{path: "bar", segs: []string{"bar"}, dir: Desc, str: "bar desc"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ord, err := Parse(tc.raw, tc.opts...)
			if err != nil {
				t.Fatalf("Parse(%q) unexpected error: %v", tc.raw, err)
			}
			if got := ord.IsEmpty(); got != (len(tc.wantTerms) == 0) {
				t.Errorf("IsEmpty() = %v, want %v", got, len(tc.wantTerms) == 0)
			}
			if got := ord.Len(); got != len(tc.wantTerms) {
				t.Fatalf("Len() = %d, want %d", got, len(tc.wantTerms))
			}
			if got := ord.String(); got != tc.wantStr {
				t.Errorf("String() = %q, want %q", got, tc.wantStr)
			}

			terms := slices.Collect(ord.Terms())
			if len(terms) != len(tc.wantTerms) {
				t.Fatalf("len(Terms()) = %d, want %d", len(terms), len(tc.wantTerms))
			}
			for i, wt := range tc.wantTerms {
				got, ok := ord.Term(i)
				if !ok {
					t.Fatalf("Term(%d) = false, want true", i)
				}
				if !got.Equal(terms[i]) {
					t.Errorf("Term(%d) != Terms()[%d]", i, i)
				}
				if got.Path() != wt.path {
					t.Errorf("term[%d].Path() = %q, want %q", i, got.Path(), wt.path)
				}
				if got.Len() != len(wt.segs) {
					t.Errorf("term[%d].Len() = %d, want %d", i, got.Len(), len(wt.segs))
				}
				if diff := cmp.Diff(wt.segs, slices.Collect(got.Segments())); diff != "" {
					t.Errorf("term[%d].Segments() mismatch (-want +got):\n%s", i, diff)
				}
				for si, ws := range wt.segs {
					seg, ok := got.Segment(si)
					if !ok || seg != ws {
						t.Errorf("term[%d].Segment(%d) = (%q, %v), want (%q, true)", i, si, seg, ok, ws)
					}
				}
				if _, ok := got.Segment(-1); ok {
					t.Errorf("term[%d].Segment(-1) = true, want false", i)
				}
				if _, ok := got.Segment(len(wt.segs)); ok {
					t.Errorf("term[%d].Segment(%d) = true, want false", i, len(wt.segs))
				}
				if got.Direction() != wt.dir {
					t.Errorf("term[%d].Direction() = %v, want %v", i, got.Direction(), wt.dir)
				}
				if got.IsDesc() != (wt.dir == Desc) {
					t.Errorf("term[%d].IsDesc() = %v, want %v", i, got.IsDesc(), wt.dir == Desc)
				}
				if got.String() != wt.str {
					t.Errorf("term[%d].String() = %q, want %q", i, got.String(), wt.str)
				}
				if !ord.Contains(wt.path) {
					t.Errorf("Order.Contains(%q) = false, want true", wt.path)
				}
			}
			if _, ok := ord.Term(-1); ok {
				t.Errorf("Order.Term(-1) = true, want false")
			}
			if _, ok := ord.Term(len(tc.wantTerms)); ok {
				t.Errorf("Order.Term(%d) = true, want false", len(tc.wantTerms))
			}
			if ord.Contains("nonexistent_field") {
				t.Errorf("Order.Contains(nonexistent_field) = true, want false")
			}
		})
	}
}

func TestParseErrors(t *testing.T) {
	tests := []struct {
		name       string
		raw        string
		opts       []ParseOptions
		wantCause  error
		wantReason string
		wantDomain string
		wantField  string
	}{
		{
			name:       "length checked before invalid utf8",
			raw:        string([]byte{0xff, 0xfe, 0xfd, 0xfc}),
			opts:       []ParseOptions{{MaxLength: 2}},
			wantCause:  ErrTooLong,
			wantReason: ReasonTooLong,
		},
		{
			name:       "invalid utf8",
			raw:        "foo\xffbar",
			wantCause:  ErrInvalidUTF8,
			wantReason: ReasonInvalidUTF8,
		},
		{
			name:       "control char tab",
			raw:        "foo\tdesc",
			wantCause:  ErrInvalidSyntax,
			wantReason: ReasonInvalidSyntax,
		},
		{
			name:       "control char newline",
			raw:        "foo\n",
			wantCause:  ErrInvalidSyntax,
			wantReason: ReasonInvalidSyntax,
		},
		{
			name:       "control char del",
			raw:        "foo\x7f",
			wantCause:  ErrInvalidSyntax,
			wantReason: ReasonInvalidSyntax,
		},
		{
			name:       "control char nul",
			raw:        "foo\x00",
			wantCause:  ErrInvalidSyntax,
			wantReason: ReasonInvalidSyntax,
		},
		{
			name:       "leading comma",
			raw:        ",foo",
			wantCause:  ErrInvalidSyntax,
			wantReason: ReasonInvalidSyntax,
		},
		{
			name:       "trailing comma",
			raw:        "foo,",
			wantCause:  ErrInvalidSyntax,
			wantReason: ReasonInvalidSyntax,
		},
		{
			name:       "trailing comma with spaces",
			raw:        "foo , ",
			wantCause:  ErrInvalidSyntax,
			wantReason: ReasonInvalidSyntax,
		},
		{
			name:       "double comma",
			raw:        "foo,,bar",
			wantCause:  ErrInvalidSyntax,
			wantReason: ReasonInvalidSyntax,
		},
		{
			name:       "empty item between commas",
			raw:        "foo, ,bar",
			wantCause:  ErrInvalidSyntax,
			wantReason: ReasonInvalidSyntax,
		},
		{
			name:       "leading dot",
			raw:        ".foo",
			wantCause:  ErrInvalidSyntax,
			wantReason: ReasonInvalidSyntax,
		},
		{
			name:       "trailing dot",
			raw:        "foo.",
			wantCause:  ErrInvalidSyntax,
			wantReason: ReasonInvalidSyntax,
		},
		{
			name:       "double dot",
			raw:        "foo..bar",
			wantCause:  ErrInvalidSyntax,
			wantReason: ReasonInvalidSyntax,
		},
		{
			name:       "space before dot",
			raw:        "foo .bar",
			wantCause:  ErrInvalidSyntax,
			wantReason: ReasonInvalidSyntax,
		},
		{
			name:       "space after dot",
			raw:        "foo. bar",
			wantCause:  ErrInvalidSyntax,
			wantReason: ReasonInvalidSyntax,
		},
		{
			name:       "digit start segment",
			raw:        "1foo",
			wantCause:  ErrInvalidSyntax,
			wantReason: ReasonInvalidSyntax,
		},
		{
			name:       "hyphen in field name",
			raw:        "foo-bar",
			wantCause:  ErrInvalidSyntax,
			wantReason: ReasonInvalidSyntax,
		},
		{
			name:       "explicit asc rejected by default",
			raw:        "foo asc",
			wantCause:  ErrInvalidSyntax,
			wantReason: ReasonInvalidSyntax,
		},
		{
			name:       "uppercase DESC rejected by default",
			raw:        "foo DESC",
			wantCause:  ErrInvalidSyntax,
			wantReason: ReasonInvalidSyntax,
		},
		{
			name:       "uppercase ASC rejected with only case-insensitive",
			raw:        "foo ASC",
			opts:       []ParseOptions{{CaseInsensitiveDirection: true}},
			wantCause:  ErrInvalidSyntax,
			wantReason: ReasonInvalidSyntax,
		},
		{
			name:       "invalid direction token",
			raw:        "foo descending",
			wantCause:  ErrInvalidSyntax,
			wantReason: ReasonInvalidSyntax,
		},
		{
			name:       "extra token after direction",
			raw:        "foo desc bar",
			wantCause:  ErrInvalidSyntax,
			wantReason: ReasonInvalidSyntax,
		},
		{
			name:       "duplicate field same direction",
			raw:        "foo, foo",
			wantCause:  ErrDuplicateField,
			wantReason: ReasonDuplicateField,
		},
		{
			name:       "duplicate field opposite direction",
			raw:        "foo desc, foo",
			wantCause:  ErrDuplicateField,
			wantReason: ReasonDuplicateField,
		},
		{
			name:       "duplicate field beyond linear scan threshold",
			raw:        "f1, f2, f3, f4, f5, f6, f7, f8, f9, f2 desc",
			wantCause:  ErrDuplicateField,
			wantReason: ReasonDuplicateField,
		},
		{
			name:       "too many fields",
			raw:        "a, b, c",
			opts:       []ParseOptions{{MaxFields: 2}},
			wantCause:  ErrTooManyFields,
			wantReason: ReasonTooManyFields,
		},
		{
			name:       "too deep",
			raw:        "a.b.c",
			opts:       []ParseOptions{{MaxDepth: 2}},
			wantCause:  ErrTooDeep,
			wantReason: ReasonTooDeep,
		},
		{
			name:       "custom field and domain",
			raw:        "foo asc",
			opts:       []ParseOptions{{Field: "order_by", ErrorDomain: "example.com/books"}},
			wantCause:  ErrInvalidSyntax,
			wantReason: ReasonInvalidSyntax,
			wantDomain: "example.com/books",
			wantField:  "order_by",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(tc.raw, tc.opts...)
			assertStatusError(t, err, tc.wantCause, tc.wantReason, tc.wantDomain, tc.wantField)
		})
	}
}

func TestParseOptionErrors(t *testing.T) {
	tests := []struct {
		name string
		opts []ParseOptions
	}{
		{name: "multiple option structs", opts: []ParseOptions{{}, {}}},
		{name: "max length negative", opts: []ParseOptions{{MaxLength: -5}}},
		{name: "max fields negative", opts: []ParseOptions{{MaxFields: -1}}},
		{name: "max depth negative", opts: []ParseOptions{{MaxDepth: -1}}},
		{name: "whitespace field", opts: []ParseOptions{{Field: "   "}}},
		{name: "invalid utf8 field", opts: []ParseOptions{{Field: "\xff"}}},
		{name: "domain with space", opts: []ParseOptions{{ErrorDomain: "example.com/a b"}}},
		{name: "domain with non-ascii", opts: []ParseOptions{{ErrorDomain: "example.com/\x80"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse("id", tc.opts...)
			if !errors.Is(err, ErrInvalidOption) {
				t.Fatalf("Parse() err = %v, want ErrInvalidOption", err)
			}
			if _, ok := errors.AsType[*aipstatus.Error](err); ok {
				t.Errorf("ErrInvalidOption should be plain error, not *aipstatus.Error")
			}
		})
	}
}

func TestOrderAndTermEqualityAndZeroValues(t *testing.T) {
	var zeroTerm Term
	if zeroTerm.Path() != "" || zeroTerm.Len() != 0 || zeroTerm.String() != "" || zeroTerm.IsDesc() {
		t.Errorf("unexpected zero Term state: %+v", zeroTerm)
	}
	if got := slices.Collect(zeroTerm.Segments()); len(got) != 0 {
		t.Errorf("zeroTerm.Segments() = %v, want empty", got)
	}

	var zeroOrder Order
	if !zeroOrder.IsEmpty() || zeroOrder.Len() != 0 || zeroOrder.String() != "" {
		t.Errorf("unexpected zero Order state: %+v", zeroOrder)
	}
	if !zeroOrder.Equal(MustParse("   ")) {
		t.Errorf("zero Order should equal whitespace-only parsed Order")
	}

	a := MustParse("a.b.c.d.e desc, x")
	b := MustParse("  a.b.c.d.e   desc , x ")
	c := MustParse("a.b.c.d.e, x")
	d := MustParse("a.b.c.d.e desc")
	if !a.Equal(b) {
		t.Errorf("a.Equal(b) = false, want true")
	}
	if a.Equal(c) {
		t.Errorf("a.Equal(c) = true, want false")
	}
	if a.Equal(d) {
		t.Errorf("a.Equal(d) = true, want false")
	}

	var early []string
	for seg := range MustParse("a.b.c.d.e").termAt(0).Segments() {
		early = append(early, seg)
		if len(early) == 2 {
			break
		}
	}
	if diff := cmp.Diff([]string{"a", "b"}, early); diff != "" {
		t.Errorf("early stop Segments() mismatch (-want +got):\n%s", diff)
	}

	var earlyTerms []string
	for term := range MustParse("a, b, c, d, e").Terms() {
		earlyTerms = append(earlyTerms, term.Path())
		if len(earlyTerms) == 2 {
			break
		}
	}
	if diff := cmp.Diff([]string{"a", "b"}, earlyTerms); diff != "" {
		t.Errorf("early stop Terms() mismatch (-want +got):\n%s", diff)
	}
}

func TestMustParsePanics(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatalf("MustParse did not panic on invalid input")
		}
	}()
	_ = MustParse("foo asc")
}

func TestParseDefaultMaxLength(t *testing.T) {
	exact := strings.Repeat("a", DefaultMaxLength)
	if _, err := Parse(exact); err != nil {
		t.Fatalf("Parse(DefaultMaxLength) unexpected error: %v", err)
	}
	tooLong := strings.Repeat("a", DefaultMaxLength+1)
	_, err := Parse(tooLong)
	assertStatusError(t, err, ErrTooLong, ReasonTooLong, "", "")
}

func BenchmarkParseSimple(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		ord, err := Parse("create_time desc, id")
		if err != nil || ord.Len() != 2 {
			b.Fatal(err)
		}
	}
}

func BenchmarkParseMultiDotted(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		ord, err := Parse("author.address.city, metadata.create_time desc, id")
		if err != nil || ord.Len() != 3 {
			b.Fatal(err)
		}
	}
}
