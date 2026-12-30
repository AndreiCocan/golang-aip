package filtering

import (
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestNilASTSafety(t *testing.T) {
	var andExpr *AndExpr
	if !andExpr.Span().IsZero() || andExpr.Len() != 0 || andExpr.Term(0) != nil || andExpr.Term(-1) != nil || andExpr.String() != "" || len(slices.Collect(andExpr.Terms())) != 0 {
		t.Errorf("nil *AndExpr methods violated nil-safety")
	}

	var seqExpr *SequenceExpr
	if !seqExpr.Span().IsZero() || seqExpr.Len() != 0 || seqExpr.Term(0) != nil || seqExpr.String() != "" || len(slices.Collect(seqExpr.Terms())) != 0 {
		t.Errorf("nil *SequenceExpr methods violated nil-safety")
	}

	var orExpr *OrExpr
	if !orExpr.Span().IsZero() || orExpr.Len() != 0 || orExpr.Term(0) != nil || orExpr.String() != "" || len(slices.Collect(orExpr.Terms())) != 0 {
		t.Errorf("nil *OrExpr methods violated nil-safety")
	}

	var notExpr *NotExpr
	if !notExpr.Span().IsZero() || notExpr.Op().Valid() || notExpr.Expr() != nil || notExpr.String() != "" {
		t.Errorf("nil *NotExpr methods violated nil-safety")
	}

	var compExpr *CompositeExpr
	if !compExpr.Span().IsZero() || compExpr.Expr() != nil || compExpr.String() != "" {
		t.Errorf("nil *CompositeExpr methods violated nil-safety")
	}

	var restExpr *RestrictionExpr
	if !restExpr.Span().IsZero() || restExpr.Comparable() != nil || restExpr.Comparator() != ComparatorUnspecified || restExpr.Arg() != nil || restExpr.IsGlobal() || restExpr.String() != "" {
		t.Errorf("nil *RestrictionExpr methods violated nil-safety")
	}

	var memExpr *MemberExpr
	if !memExpr.Span().IsZero() || memExpr.Value().Value() != "" || memExpr.HasFields() || memExpr.Len() != 0 || memExpr.Segment(0).Value() != "" || memExpr.String() != "" || len(slices.Collect(memExpr.Segments())) != 0 || len(slices.Collect(memExpr.Fields())) != 0 {
		t.Errorf("nil *MemberExpr methods violated nil-safety")
	}

	var callExpr *CallExpr
	if !callExpr.Span().IsZero() || callExpr.Name() != "" || callExpr.NameLen() != 0 || callExpr.NameSegment(0).Value() != "" || callExpr.ArgLen() != 0 || callExpr.Arg(0) != nil || callExpr.String() != "" || len(slices.Collect(callExpr.NameSegments())) != 0 || len(slices.Collect(callExpr.Args())) != 0 {
		t.Errorf("nil *CallExpr methods violated nil-safety")
	}

	if Format(nil) != "" {
		t.Errorf("Format(nil) = %q, want empty", Format(nil))
	}
	for _, typedNil := range []Expr{andExpr, seqExpr, orExpr, notExpr, compExpr, restExpr, memExpr, callExpr} {
		if got := Format(typedNil); got != "" {
			t.Errorf("Format(%T(nil)) = %q, want empty", typedNil, got)
		}
	}
}

func TestASTInlineAndOverflowIterators(t *testing.T) {
	t.Run("n-ary exprs overflow and early break", func(t *testing.T) {
		andNode := MustParse("a AND b AND c AND d").(*AndExpr)
		if andNode.Len() != 4 {
			t.Fatalf("AndExpr.Len() = %d, want 4", andNode.Len())
		}
		if andNode.Term(-1) != nil || andNode.Term(4) != nil {
			t.Errorf("AndExpr out-of-bounds Term should return nil")
		}
		got := make([]string, 0, 4)
		for term := range andNode.Terms() {
			got = append(got, term.String())
		}
		if diff := cmp.Diff([]string{"a", "b", "c", "d"}, got); diff != "" {
			t.Errorf("AndExpr.Terms() mismatch (-want +got):\n%s", diff)
		}
		var stopped int
		for range andNode.Terms() {
			stopped++
			if stopped == 1 {
				break
			}
		}
		if stopped != 1 {
			t.Errorf("AndExpr.Terms() did not honor early break")
		}
		stopped = 0
		for range andNode.Terms() {
			stopped++
			if stopped == 3 {
				break
			}
		}
		if stopped != 3 {
			t.Errorf("AndExpr.Terms() did not honor early break in overflow slice")
		}

		seqNode := MustParse("a b c d").(*SequenceExpr)
		if seqNode.Len() != 4 || seqNode.Term(-1) != nil || seqNode.Term(4) != nil {
			t.Fatalf("SequenceExpr bounds check failed")
		}
		got = got[:0]
		for term := range seqNode.Terms() {
			got = append(got, term.String())
		}
		if diff := cmp.Diff([]string{"a", "b", "c", "d"}, got); diff != "" {
			t.Errorf("SequenceExpr.Terms() mismatch (-want +got):\n%s", diff)
		}
		stopped = 0
		for range seqNode.Terms() {
			stopped++
			if stopped == 1 {
				break
			}
		}
		if stopped != 1 {
			t.Errorf("SequenceExpr.Terms() did not honor early break")
		}
		stopped = 0
		for range seqNode.Terms() {
			stopped++
			if stopped == 3 {
				break
			}
		}
		if stopped != 3 {
			t.Errorf("SequenceExpr.Terms() did not honor early break in overflow")
		}

		orNode := MustParse("a OR b OR c OR d").(*OrExpr)
		if orNode.Len() != 4 || orNode.Term(-1) != nil || orNode.Term(4) != nil {
			t.Fatalf("OrExpr bounds check failed")
		}
		got = got[:0]
		for term := range orNode.Terms() {
			got = append(got, term.String())
		}
		if diff := cmp.Diff([]string{"a", "b", "c", "d"}, got); diff != "" {
			t.Errorf("OrExpr.Terms() mismatch (-want +got):\n%s", diff)
		}
		stopped = 0
		for range orNode.Terms() {
			stopped++
			if stopped == 1 {
				break
			}
		}
		if stopped != 1 {
			t.Errorf("OrExpr.Terms() did not honor early break")
		}
		stopped = 0
		for range orNode.Terms() {
			stopped++
			if stopped == 3 {
				break
			}
		}
		if stopped != 3 {
			t.Errorf("OrExpr.Terms() did not honor early break in overflow")
		}
	})

	t.Run("member segments and fields", func(t *testing.T) {
		r := MustParse(`expr.type_map.1.type`).(*RestrictionExpr)
		m := r.Comparable().(*MemberExpr)
		if m.Len() != 4 || !m.HasFields() || m.Value().Value() != "expr" {
			t.Fatalf("unexpected member metadata: len=%d hasFields=%v val=%q", m.Len(), m.HasFields(), m.Value().Value())
		}
		if m.Segment(-1).Value() != "" || m.Segment(4).Value() != "" {
			t.Errorf("MemberExpr out-of-bounds Segment should return zero")
		}
		var segs []string
		for s := range m.Segments() {
			segs = append(segs, s.Value())
		}
		if diff := cmp.Diff([]string{"expr", "type_map", "1", "type"}, segs); diff != "" {
			t.Errorf("Segments() mismatch (-want +got):\n%s", diff)
		}
		var fields []string
		for f := range m.Fields() {
			fields = append(fields, f.Value())
		}
		if diff := cmp.Diff([]string{"type_map", "1", "type"}, fields); diff != "" {
			t.Errorf("Fields() mismatch (-want +got):\n%s", diff)
		}
		stopped := 0
		for range m.Segments() {
			stopped++
			if stopped == 1 {
				break
			}
		}
		if stopped != 1 {
			t.Errorf("Segments() inline break failed")
		}
		stopped = 0
		for range m.Segments() {
			stopped++
			if stopped == 3 {
				break
			}
		}
		if stopped != 3 {
			t.Errorf("Segments() overflow break failed")
		}
		stopped = 0
		for range m.Fields() {
			stopped++
			if stopped == 1 {
				break
			}
		}
		if stopped != 1 {
			t.Errorf("Fields() first-element break failed")
		}
		stopped = 0
		for range m.Fields() {
			stopped++
			if stopped == 2 {
				break
			}
		}
		if stopped != 2 {
			t.Errorf("Fields() overflow break failed")
		}

		single := MustParse("solo").(*RestrictionExpr).Comparable().(*MemberExpr)
		if single.HasFields() || len(slices.Collect(single.Fields())) != 0 || single.String() != "solo" {
			t.Errorf("single-segment MemberExpr mismatch")
		}
	})

	t.Run("call name segments and args overflow", func(t *testing.T) {
		r := MustParse("a.b.c.d(1, 2, 3, 4)").(*RestrictionExpr)
		c := r.Comparable().(*CallExpr)
		if c.Name() != "a.b.c.d" || c.NameLen() != 4 || c.ArgLen() != 4 {
			t.Fatalf("unexpected call: name=%q nameLen=%d argLen=%d", c.Name(), c.NameLen(), c.ArgLen())
		}
		if c.NameSegment(-1).Value() != "" || c.NameSegment(4).Value() != "" || c.Arg(-1) != nil || c.Arg(4) != nil {
			t.Errorf("CallExpr out-of-bounds checks failed")
		}
		var names []string
		for seg := range c.NameSegments() {
			names = append(names, seg.Value())
		}
		if diff := cmp.Diff([]string{"a", "b", "c", "d"}, names); diff != "" {
			t.Errorf("NameSegments() mismatch (-want +got):\n%s", diff)
		}
		var args []string
		for arg := range c.Args() {
			args = append(args, arg.String())
		}
		if diff := cmp.Diff([]string{"1", "2", "3", "4"}, args); diff != "" {
			t.Errorf("Args() mismatch (-want +got):\n%s", diff)
		}
		stopped := 0
		for range c.NameSegments() {
			stopped++
			if stopped == 1 {
				break
			}
		}
		if stopped != 1 {
			t.Errorf("NameSegments() inline break failed")
		}
		stopped = 0
		for range c.NameSegments() {
			stopped++
			if stopped == 3 {
				break
			}
		}
		if stopped != 3 {
			t.Errorf("NameSegments() overflow break failed")
		}
		stopped = 0
		for range c.Args() {
			stopped++
			if stopped == 1 {
				break
			}
		}
		if stopped != 1 {
			t.Errorf("Args() inline break failed")
		}
		stopped = 0
		for range c.Args() {
			stopped++
			if stopped == 3 {
				break
			}
		}
		if stopped != 3 {
			t.Errorf("Args() overflow break failed")
		}
	})
}

func TestFormatCanonicalAndRoundTrip(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "global", input: "prod", want: "prod"},
		{name: "equals spacing", input: "a=1", want: "a = 1"},
		{name: "single quotes normalized", input: `msg != 'hello "world"'`, want: `msg != "hello \"world\""`},
		{name: "has compact", input: `m.foo : 42`, want: `m.foo:42`},
		{name: "negation forms preserved", input: `NOT a AND -b`, want: `NOT a AND -b`},
		{name: "precedence preserved", input: `a b AND c OR d`, want: `a b AND c OR d`},
		{name: "composite preserved", input: `(a AND b) OR c`, want: `(a AND b) OR c`},
		{name: "call args spaced", input: `regex(m.key,'^.*prod.*$')`, want: `regex(m.key, "^.*prod.*$")`},
		{name: "negative literal in arg", input: `a = -2.5 AND fn(-5)`, want: `a = -2.5 AND fn(-5)`},
		{name: "keyword field and function", input: `a.AND = 1 AND OR(b)`, want: `a.AND = 1 AND OR(b)`},
		{name: "quoted escapes round trip", input: `"a\nb\tc\r\a\b\f\v\0\x01\x7f\\\""`, want: `"a\nb\tc\r\a\b\f\v\0\x01\x7f\\\""`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			expr := MustParse(tc.input)
			got := Format(expr)
			if got != tc.want {
				t.Errorf("Format(%q) = %q, want %q", tc.input, got, tc.want)
			}
			if expr.String() != got {
				t.Errorf("expr.String() = %q, want %q", expr.String(), got)
			}
			reparsed, err := Parse(got)
			if err != nil {
				t.Fatalf("Parse(Format(%q)) failed: %v", tc.input, err)
			}
			assertExprEqual(t, expr, reparsed)
		})
	}
}
