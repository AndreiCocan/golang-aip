package filtering

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

func assertExprEqual(t *testing.T, want, got Expr) {
	t.Helper()
	if (want == nil) != (got == nil) {
		t.Fatalf("nil mismatch: want %T, got %T", want, got)
	}
	if want == nil {
		return
	}
	switch w := want.(type) {
	case *AndExpr:
		g, ok := got.(*AndExpr)
		if !ok {
			t.Fatalf("type mismatch: want *AndExpr, got %T", got)
		}
		if w.Len() != g.Len() {
			t.Fatalf("AndExpr.Len() = %d, want %d", g.Len(), w.Len())
		}
		for i := range w.Len() {
			assertExprEqual(t, w.Term(i), g.Term(i))
		}
	case *SequenceExpr:
		g, ok := got.(*SequenceExpr)
		if !ok {
			t.Fatalf("type mismatch: want *SequenceExpr, got %T", got)
		}
		if w.Len() != g.Len() {
			t.Fatalf("SequenceExpr.Len() = %d, want %d", g.Len(), w.Len())
		}
		for i := range w.Len() {
			assertExprEqual(t, w.Term(i), g.Term(i))
		}
	case *OrExpr:
		g, ok := got.(*OrExpr)
		if !ok {
			t.Fatalf("type mismatch: want *OrExpr, got %T", got)
		}
		if w.Len() != g.Len() {
			t.Fatalf("OrExpr.Len() = %d, want %d", g.Len(), w.Len())
		}
		for i := range w.Len() {
			assertExprEqual(t, w.Term(i), g.Term(i))
		}
	case *NotExpr:
		g, ok := got.(*NotExpr)
		if !ok {
			t.Fatalf("type mismatch: want *NotExpr, got %T", got)
		}
		if w.Op() != g.Op() {
			t.Fatalf("NotExpr.Op() = %v, want %v", g.Op(), w.Op())
		}
		assertExprEqual(t, w.Expr(), g.Expr())
	case *CompositeExpr:
		g, ok := got.(*CompositeExpr)
		if !ok {
			t.Fatalf("type mismatch: want *CompositeExpr, got %T", got)
		}
		assertExprEqual(t, w.Expr(), g.Expr())
	case *RestrictionExpr:
		g, ok := got.(*RestrictionExpr)
		if !ok {
			t.Fatalf("type mismatch: want *RestrictionExpr, got %T", got)
		}
		if w.Comparator() != g.Comparator() || w.IsGlobal() != g.IsGlobal() {
			t.Fatalf("RestrictionExpr comparator/global mismatch: got (%v,%v), want (%v,%v)", g.Comparator(), g.IsGlobal(), w.Comparator(), w.IsGlobal())
		}
		assertExprEqual(t, w.Comparable(), g.Comparable())
		assertExprEqual(t, w.Arg(), g.Arg())
	case *MemberExpr:
		g, ok := got.(*MemberExpr)
		if !ok {
			t.Fatalf("type mismatch: want *MemberExpr, got %T", got)
		}
		if w.Len() != g.Len() {
			t.Fatalf("MemberExpr.Len() = %d, want %d", g.Len(), w.Len())
		}
		for i := range w.Len() {
			ws, gs := w.Segment(i), g.Segment(i)
			if ws.Kind() != gs.Kind() || ws.Value() != gs.Value() {
				t.Fatalf("MemberExpr.Segment(%d) = (%v,%q), want (%v,%q)", i, gs.Kind(), gs.Value(), ws.Kind(), ws.Value())
			}
		}
	case *CallExpr:
		g, ok := got.(*CallExpr)
		if !ok {
			t.Fatalf("type mismatch: want *CallExpr, got %T", got)
		}
		if w.NameLen() != g.NameLen() || w.ArgLen() != g.ArgLen() {
			t.Fatalf("CallExpr shape = (%d,%d), want (%d,%d)", g.NameLen(), g.ArgLen(), w.NameLen(), w.ArgLen())
		}
		for i := range w.NameLen() {
			ws, gs := w.NameSegment(i), g.NameSegment(i)
			if ws.Kind() != gs.Kind() || ws.Value() != gs.Value() {
				t.Fatalf("CallExpr.NameSegment(%d) = (%v,%q), want (%v,%q)", i, gs.Kind(), gs.Value(), ws.Kind(), ws.Value())
			}
		}
		for i := range w.ArgLen() {
			assertExprEqual(t, w.Arg(i), g.Arg(i))
		}
	default:
		t.Fatalf("unexpected Expr type %T", want)
	}
}

func exprSExpr(expr Expr) string {
	if expr == nil {
		return "NIL"
	}
	switch e := expr.(type) {
	case *AndExpr:
		parts := make([]string, e.Len())
		for i := range e.Len() {
			parts[i] = exprSExpr(e.Term(i))
		}
		return "(AND " + strings.Join(parts, " ") + ")"
	case *SequenceExpr:
		parts := make([]string, e.Len())
		for i := range e.Len() {
			parts[i] = exprSExpr(e.Term(i))
		}
		return "(SEQ " + strings.Join(parts, " ") + ")"
	case *OrExpr:
		parts := make([]string, e.Len())
		for i := range e.Len() {
			parts[i] = exprSExpr(e.Term(i))
		}
		return "(OR " + strings.Join(parts, " ") + ")"
	case *NotExpr:
		return "(NOT[" + e.Op().String() + "] " + exprSExpr(e.Expr()) + ")"
	case *CompositeExpr:
		return "(GROUP " + exprSExpr(e.Expr()) + ")"
	case *RestrictionExpr:
		if e.IsGlobal() {
			return "(GLOBAL " + exprSExpr(e.Comparable()) + ")"
		}
		return "(" + e.Comparator().String() + " " + exprSExpr(e.Comparable()) + " " + exprSExpr(e.Arg()) + ")"
	case *MemberExpr:
		parts := make([]string, e.Len())
		for i := range e.Len() {
			seg := e.Segment(i)
			parts[i] = seg.Kind().String() + ":" + seg.Value()
		}
		return "(MEM " + strings.Join(parts, " ") + ")"
	case *CallExpr:
		args := make([]string, e.ArgLen())
		for i := range e.ArgLen() {
			args[i] = exprSExpr(e.Arg(i))
		}
		if len(args) == 0 {
			return "(CALL " + e.Name() + ")"
		}
		return "(CALL " + e.Name() + " " + strings.Join(args, " ") + ")"
	default:
		return "UNKNOWN"
	}
}

func TestParseEmptyAndWhitespace(t *testing.T) {
	for _, input := range []string{"", " ", "\t\r\n  "} {
		expr, err := Parse(input)
		if err != nil {
			t.Errorf("Parse(%q) error = %v, want nil", input, err)
		}
		if expr != nil {
			t.Errorf("Parse(%q) = %v, want nil", input, expr)
		}
	}
}

func TestParsePrecedenceAndGrammar(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		wantSExpr string
	}{
		{
			name:      "and binds looser than sequence",
			input:     "a b AND c AND d",
			wantSExpr: "(AND (SEQ (GLOBAL (MEM TEXT:a)) (GLOBAL (MEM TEXT:b))) (GLOBAL (MEM TEXT:c)) (GLOBAL (MEM TEXT:d)))",
		},
		{
			name:      "sequence binds looser than or",
			input:     "New York Giants OR Yankees",
			wantSExpr: "(SEQ (GLOBAL (MEM TEXT:New)) (GLOBAL (MEM TEXT:York)) (OR (GLOBAL (MEM TEXT:Giants)) (GLOBAL (MEM TEXT:Yankees))))",
		},
		{
			name:      "and binds looser than or",
			input:     "a AND b OR c",
			wantSExpr: "(AND (GLOBAL (MEM TEXT:a)) (OR (GLOBAL (MEM TEXT:b)) (GLOBAL (MEM TEXT:c))))",
		},
		{
			name:      "or before and",
			input:     "a OR b AND c",
			wantSExpr: "(AND (OR (GLOBAL (MEM TEXT:a)) (GLOBAL (MEM TEXT:b))) (GLOBAL (MEM TEXT:c)))",
		},
		{
			name:      "composite overrides precedence",
			input:     "(a AND b) OR c",
			wantSExpr: "(OR (GROUP (AND (GLOBAL (MEM TEXT:a)) (GLOBAL (MEM TEXT:b)))) (GLOBAL (MEM TEXT:c)))",
		},
		{
			name:      "not ws negation",
			input:     "NOT (a OR b)",
			wantSExpr: "(NOT[NOT] (GROUP (OR (GLOBAL (MEM TEXT:a)) (GLOBAL (MEM TEXT:b)))))",
		},
		{
			name:      "minus negation",
			input:     `-file:".java"`,
			wantSExpr: `(NOT[-] (: (MEM TEXT:file) (MEM STRING:.java)))`,
		},
		{
			name:      "minus global number",
			input:     "-30",
			wantSExpr: "(NOT[-] (GLOBAL (MEM TEXT:30)))",
		},
		{
			name:      "all comparators",
			input:     "a=1 AND b!=2 AND c<3 AND d<=4 AND e>5 AND f>=6 AND g:*",
			wantSExpr: "(AND (= (MEM TEXT:a) (MEM TEXT:1)) (!= (MEM TEXT:b) (MEM TEXT:2)) (< (MEM TEXT:c) (MEM TEXT:3)) (<= (MEM TEXT:d) (MEM TEXT:4)) (> (MEM TEXT:e) (MEM TEXT:5)) (>= (MEM TEXT:f) (MEM TEXT:6)) (: (MEM TEXT:g) (MEM TEXT:*)))",
		},
		{
			name:      "negative literals in arg",
			input:     "a = -30 AND b < -2.5 AND c = -1.2s AND fn(-5)",
			wantSExpr: "(AND (= (MEM TEXT:a) (MEM TEXT:-30)) (< (MEM TEXT:b) (MEM TEXT:-2 TEXT:5)) (= (MEM TEXT:c) (MEM TEXT:-1 TEXT:2s)) (GLOBAL (CALL fn (MEM TEXT:-5))))",
		},
		{
			name:      "keyword function calls",
			input:     "NOT(a) AND(b) OR(c) AND.x(d)",
			wantSExpr: "(SEQ (GLOBAL (CALL NOT (MEM TEXT:a))) (GLOBAL (CALL AND (MEM TEXT:b))) (GLOBAL (CALL OR (MEM TEXT:c))) (GLOBAL (CALL AND.x (MEM TEXT:d))))",
		},
		{
			name:      "negated keyword function calls",
			input:     "NOT NOT(a) AND -OR(b)",
			wantSExpr: "(AND (NOT[NOT] (GLOBAL (CALL NOT (MEM TEXT:a)))) (NOT[-] (GLOBAL (CALL OR (MEM TEXT:b)))))",
		},
		{
			name:      "keyword as field segment",
			input:     `a.AND = 1 AND b.OR = 2 AND c.NOT = 3 AND d."e".AND = 4`,
			wantSExpr: "(AND (= (MEM TEXT:a KEYWORD:AND) (MEM TEXT:1)) (= (MEM TEXT:b KEYWORD:OR) (MEM TEXT:2)) (= (MEM TEXT:c KEYWORD:NOT) (MEM TEXT:3)) (= (MEM TEXT:d STRING:e KEYWORD:AND) (MEM TEXT:4)))",
		},
		{
			name:      "space before paren is sequence not call",
			input:     "York (Giants OR Yankees)",
			wantSExpr: "(SEQ (GLOBAL (MEM TEXT:York)) (GROUP (OR (GLOBAL (MEM TEXT:Giants)) (GLOBAL (MEM TEXT:Yankees)))))",
		},
		{
			name:      "function with zero args and nested composite arg",
			input:     "now() AND m:(k = v AND x > 1)",
			wantSExpr: "(AND (GLOBAL (CALL now)) (: (MEM TEXT:m) (GROUP (AND (= (MEM TEXT:k) (MEM TEXT:v)) (> (MEM TEXT:x) (MEM TEXT:1))))))",
		},
		{
			name:      "function comparator",
			input:     "experiment.rollout <= cohort(request.user)",
			wantSExpr: "(<= (MEM TEXT:experiment TEXT:rollout) (CALL cohort (MEM TEXT:request TEXT:user)))",
		},
		{
			name:      "function as restriction lhs",
			input:     `math.mem('30mb') >= 10`,
			wantSExpr: `(>= (CALL math.mem (MEM STRING:30mb)) (MEM TEXT:10))`,
		},
		{
			name:      "quoted member value with fields",
			input:     `"a".b = 1`,
			wantSExpr: "(= (MEM STRING:a TEXT:b) (MEM TEXT:1))",
		},
		{
			name:      "double negation with parens",
			input:     "NOT (NOT a) AND -(-b)",
			wantSExpr: "(AND (NOT[NOT] (GROUP (NOT[NOT] (GLOBAL (MEM TEXT:a))))) (NOT[-] (GROUP (NOT[-] (GLOBAL (MEM TEXT:b))))))",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			expr, err := Parse(tc.input)
			if err != nil {
				t.Fatalf("Parse(%q) unexpected error: %v", tc.input, err)
			}
			got := exprSExpr(expr)
			if diff := cmp.Diff(tc.wantSExpr, got); diff != "" {
				t.Errorf("Parse(%q) AST mismatch (-want +got):\n%s", tc.input, diff)
			}
			formatted := Format(expr)
			reparsed, err := Parse(formatted)
			if err != nil {
				t.Fatalf("Parse(Format(%q)) failed: %v (formatted=%q)", tc.input, err, formatted)
			}
			assertExprEqual(t, expr, reparsed)
		})
	}
}

func TestParseSpans(t *testing.T) {
	input := "  NOT (a.b = 1)  "
	expr := MustParse(input)
	notExpr := expr.(*NotExpr)
	if notExpr.Span() != (Span{Start: 2, End: 15}) {
		t.Errorf("NotExpr.Span() = %v, want 2..15", notExpr.Span())
	}
	comp := notExpr.Expr().(*CompositeExpr)
	if comp.Span() != (Span{Start: 6, End: 15}) {
		t.Errorf("CompositeExpr.Span() = %v, want 6..15", comp.Span())
	}
	rest := comp.Expr().(*RestrictionExpr)
	if rest.Span() != (Span{Start: 7, End: 14}) {
		t.Errorf("RestrictionExpr.Span() = %v, want 7..14", rest.Span())
	}
	mem := rest.Comparable().(*MemberExpr)
	if mem.Span() != (Span{Start: 7, End: 10}) {
		t.Errorf("MemberExpr.Span() = %v, want 7..10", mem.Span())
	}
}

func TestParseSyntaxErrors(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		wantOffset string
		wantLine   string
		wantCol    string
	}{
		{name: "negative space in arg", input: "a = - 30", wantOffset: "4", wantLine: "1", wantCol: "5"},
		{name: "dangling minus in arg", input: "a = -", wantOffset: "4", wantLine: "1", wantCol: "5"},
		{name: "double minus in arg", input: "a = --30", wantOffset: "4", wantLine: "1", wantCol: "5"},
		{name: "minus quoted string in arg", input: `a = -"x"`, wantOffset: "4", wantLine: "1", wantCol: "5"},
		{name: "minus composite in arg", input: "a = -(b)", wantOffset: "4", wantLine: "1", wantCol: "5"},
		{name: "minus call in arg", input: "a = -fn(1)", wantOffset: "4", wantLine: "1", wantCol: "5"},
		{name: "minus qualified call in arg", input: "a = -a.b(1)", wantOffset: "4", wantLine: "1", wantCol: "5"},
		{name: "minus keyword in arg", input: "a = -AND", wantOffset: "4", wantLine: "1", wantCol: "5"},
		{name: "minus space in term", input: "- a", wantOffset: "2", wantLine: "1", wantCol: "3"},
		{name: "bare minus", input: "-", wantOffset: "1", wantLine: "1", wantCol: "2"},
		{name: "double minus in term", input: "--a", wantOffset: "1", wantLine: "1", wantCol: "2"},
		{name: "double not in term", input: "NOT " + "NOT a", wantOffset: "4", wantLine: "1", wantCol: "5"},
		{name: "not minus in term", input: "NOT -a", wantOffset: "4", wantLine: "1", wantCol: "5"},
		{name: "minus not in term", input: "-NOT a", wantOffset: "1", wantLine: "1", wantCol: "2"},
		{name: "bare NOT", input: "NOT", wantOffset: "3", wantLine: "1", wantCol: "4"},
		{name: "bare AND", input: "AND", wantOffset: "0", wantLine: "1", wantCol: "1"},
		{name: "bare OR", input: "OR", wantOffset: "0", wantLine: "1", wantCol: "1"},
		{name: "keyword dotted without call", input: "AND.b", wantOffset: "0", wantLine: "1", wantCol: "1"},
		{name: "keyword in arg", input: "a = AND", wantOffset: "4", wantLine: "1", wantCol: "5"},
		{name: "trailing AND", input: "a AND", wantOffset: "5", wantLine: "1", wantCol: "6"},
		{name: "trailing OR", input: "a OR", wantOffset: "4", wantLine: "1", wantCol: "5"},
		{name: "no ws before AND", input: "(a)AND b", wantOffset: "3", wantLine: "1", wantCol: "4"},
		{name: "no ws after AND", input: "a AND=1", wantOffset: "5", wantLine: "1", wantCol: "6"},
		{name: "no ws after OR", input: "a OR=1", wantOffset: "4", wantLine: "1", wantCol: "5"},
		{name: "empty parens", input: "()", wantOffset: "1", wantLine: "1", wantCol: "2"},
		{name: "unclosed paren", input: "(a AND b", wantOffset: "8", wantLine: "1", wantCol: "9"},
		{name: "extra closing paren", input: "a)", wantOffset: "1", wantLine: "1", wantCol: "2"},
		{name: "adjacent composites without ws", input: "(a)(b)", wantOffset: "3", wantLine: "1", wantCol: "4"},
		{name: "adjacent text and string", input: `a"b"`, wantOffset: "1", wantLine: "1", wantCol: "2"},
		{name: "quoted function name", input: `"fn"(1)`, wantOffset: "0", wantLine: "1", wantCol: "1"},
		{name: "quoted segment in function name", input: `a."b"(1)`, wantOffset: "2", wantLine: "1", wantCol: "3"},
		{name: "trailing dot", input: "a.", wantOffset: "2", wantLine: "1", wantCol: "3"},
		{name: "leading dot", input: ".a", wantOffset: "0", wantLine: "1", wantCol: "1"},
		{name: "double dot", input: "a..b", wantOffset: "2", wantLine: "1", wantCol: "3"},
		{name: "space before dot", input: "a .b", wantOffset: "2", wantLine: "1", wantCol: "3"},
		{name: "space after dot", input: "a. b", wantOffset: "3", wantLine: "1", wantCol: "4"},
		{name: "chained comparator", input: "a = b = c", wantOffset: "6", wantLine: "1", wantCol: "7"},
		{name: "composite lhs of comparator", input: "(a) = b", wantOffset: "4", wantLine: "1", wantCol: "5"},
		{name: "missing arg after comparator", input: "a =", wantOffset: "3", wantLine: "1", wantCol: "4"},
		{name: "trailing comma in call", input: "fn(a,)", wantOffset: "5", wantLine: "1", wantCol: "6"},
		{name: "leading comma in call", input: "fn(,a)", wantOffset: "3", wantLine: "1", wantCol: "4"},
		{name: "missing comma in call", input: "fn(a b)", wantOffset: "5", wantLine: "1", wantCol: "6"},
		{name: "restriction in call arg", input: "fn(a = b)", wantOffset: "5", wantLine: "1", wantCol: "6"},
		{name: "standalone bang", input: "!a", wantOffset: "0", wantLine: "1", wantCol: "1"},
		{name: "multiline syntax error position", input: "a = 1 AND\n  b =", wantOffset: "15", wantLine: "2", wantCol: "6"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			expr, err := Parse(tc.input)
			if err == nil {
				t.Fatalf("Parse(%q) succeeded with %v, want error", tc.input, expr)
			}
			if !errors.Is(err, ErrInvalidSyntax) {
				t.Fatalf("errors.Is(err, ErrInvalidSyntax) = false, got %v", err)
			}
			var st *aipstatus.Error
			if !errors.As(err, &st) {
				t.Fatalf("expected *aipstatus.Error, got %T", err)
			}
			if st.Code() != aipstatus.CodeInvalidArgument {
				t.Errorf("Code() = %v, want INVALID_ARGUMENT", st.Code())
			}
			info := st.ErrorInfo()
			if info.Reason != ReasonInvalidSyntax {
				t.Errorf("Reason = %q, want %q", info.Reason, ReasonInvalidSyntax)
			}
			if info.Domain != DefaultErrorDomain {
				t.Errorf("Domain = %q, want %q", info.Domain, DefaultErrorDomain)
			}
			if info.Metadata["offset"] != tc.wantOffset || info.Metadata["line"] != tc.wantLine || info.Metadata["column"] != tc.wantCol {
				t.Errorf("position metadata = %v, want offset=%s line=%s column=%s", info.Metadata, tc.wantOffset, tc.wantLine, tc.wantCol)
			}
		})
	}
}

func TestParseOptionsAndLimits(t *testing.T) {
	t.Run("invalid options return plain ErrInvalidOption", func(t *testing.T) {
		badOpts := []ParseOptions{
			{MaxLength: -1},
			{MaxDepth: -1},
			{MaxNodes: -1},
			{MaxClauses: -1},
			{Field: "   "},
			{Field: "\xff"},
			{ErrorDomain: "bad domain"},
			{ErrorDomain: "bad\x7f"},
		}
		for _, opt := range badOpts {
			_, err := Parse("", opt)
			if !errors.Is(err, ErrInvalidOption) {
				t.Errorf("Parse with %+v: got %v, want ErrInvalidOption", opt, err)
			}
			if _, ok := errors.AsType[*aipstatus.Error](err); ok {
				t.Errorf("invalid option error should not be *aipstatus.Error")
			}
		}
		if _, err := Parse("a = 1", ParseOptions{}, ParseOptions{}); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("Parse with >1 options = %v, want ErrInvalidOption", err)
		}
	})

	t.Run("zero options struct uses defaults", func(t *testing.T) {
		expr, err := Parse("a = 1", ParseOptions{})
		if err != nil || expr == nil {
			t.Fatalf("Parse with zero ParseOptions = (%v, %v), want valid expr", expr, err)
		}
	})

	t.Run("max length checked before UTF-8", func(t *testing.T) {
		badUTF8 := "\xff\xff\xff\xff\xff"
		_, err := Parse(badUTF8, ParseOptions{MaxLength: 3})
		if !errors.Is(err, ErrTooLong) {
			t.Fatalf("got %v, want ErrTooLong before ErrInvalidUTF8", err)
		}
		var st *aipstatus.Error
		if !errors.As(err, &st) || st.ErrorInfo().Reason != ReasonTooLong {
			t.Fatalf("unexpected status error: %v", err)
		}
	})

	t.Run("invalid UTF-8", func(t *testing.T) {
		_, err := Parse("a = \xff", ParseOptions{Field: "filter", ErrorDomain: "example.com/api"})
		if !errors.Is(err, ErrInvalidUTF8) {
			t.Fatalf("got %v, want ErrInvalidUTF8", err)
		}
		var st *aipstatus.Error
		if !errors.As(err, &st) {
			t.Fatalf("expected *aipstatus.Error, got %T", err)
		}
		if st.ErrorInfo().Reason != ReasonInvalidUTF8 || st.ErrorInfo().Domain != "example.com/api" {
			t.Errorf("unexpected ErrorInfo: %+v", st.ErrorInfo())
		}
		br, ok := aipstatus.DetailAs[aipstatus.BadRequest](st)
		if !ok || len(br.FieldViolations) != 1 || br.FieldViolations[0].Field != "filter" || br.FieldViolations[0].Reason != ReasonInvalidUTF8 {
			t.Errorf("unexpected BadRequest detail: %+v (ok=%v)", br, ok)
		}
	})

	t.Run("max depth covers composite, negation, call nesting, and dotted segments", func(t *testing.T) {
		okCases := []string{"a", "(a)", "NOT a", "-a", "fn(a)"}
		for _, in := range okCases {
			if _, err := Parse(in, ParseOptions{MaxDepth: 1}); err != nil {
				t.Errorf("Parse(%q, MaxDepth:1) failed: %v", in, err)
			}
		}
		tooDeepCases := []string{"((a))", "NOT (a)", "-(a)", "f(g(a))", "a.b", "a.b(c)", "a = -1.2"}
		for _, in := range tooDeepCases {
			_, err := Parse(in, ParseOptions{MaxDepth: 1})
			if !errors.Is(err, ErrTooDeep) {
				t.Errorf("Parse(%q, MaxDepth:1) = %v, want ErrTooDeep", in, err)
			}
			var st *aipstatus.Error
			if !errors.As(err, &st) || st.ErrorInfo().Reason != ReasonTooDeep {
				t.Errorf("expected ReasonTooDeep for %q, got %v", in, err)
			}
		}
	})

	t.Run("max nodes covers every allocated node", func(t *testing.T) {
		if _, err := Parse("a", ParseOptions{MaxNodes: 2}); err != nil {
			t.Fatalf("Parse(\"a\", MaxNodes:2) failed: %v", err)
		}
		if _, err := Parse("a", ParseOptions{MaxNodes: 1}); !errors.Is(err, ErrTooManyNodes) {
			t.Errorf("Parse(\"a\", MaxNodes:1) = %v, want ErrTooManyNodes", err)
		}
		if _, err := Parse("a = 1", ParseOptions{MaxNodes: 3}); err != nil {
			t.Fatalf("Parse(\"a = 1\", MaxNodes:3) failed: %v", err)
		}
		if _, err := Parse("a = 1", ParseOptions{MaxNodes: 2}); !errors.Is(err, ErrTooManyNodes) {
			t.Errorf("Parse(\"a = 1\", MaxNodes:2) = %v, want ErrTooManyNodes", err)
		}
		if _, err := Parse("a AND b", ParseOptions{MaxNodes: 5}); err != nil {
			t.Fatalf("Parse(\"a AND b\", MaxNodes:5) failed: %v", err)
		}
		if _, err := Parse("a AND b", ParseOptions{MaxNodes: 4}); !errors.Is(err, ErrTooManyNodes) {
			t.Errorf("Parse(\"a AND b\", MaxNodes:4) = %v, want ErrTooManyNodes", err)
		}
		if _, err := Parse("fn()", ParseOptions{MaxNodes: 1}); !errors.Is(err, ErrTooManyNodes) {
			t.Errorf("Parse(\"fn()\", MaxNodes:1) = %v, want ErrTooManyNodes", err)
		}
	})

	t.Run("MustParse panics on error", func(t *testing.T) {
		defer func() {
			if r := recover(); r == nil {
				t.Errorf("MustParse did not panic on invalid input")
			}
		}()
		_ = MustParse("a =")
	})
}

func FuzzParse(f *testing.F) {
	seeds := []string{
		"",
		"   ",
		"a = 1",
		"a b AND c OR d",
		`NOT (a.b.c != "hello\nworld" OR fn(-3.5, 'x'))`,
		`-file:".java" AND m:(k = v)`,
		"a AND(b) OR(c) NOT(d)",
		"a.AND = -1.2s AND math.mem('30mb') >= 10",
		"((a))",
		"a = - 30",
		"!a",
		`"\uD800"`,
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, input string) {
		expr, err := Parse(input)
		if err != nil {
			return
		}
		if expr == nil {
			if strings.TrimSpace(input) != "" {
				t.Fatalf("Parse(%q) returned nil expr for non-whitespace input", input)
			}
			return
		}
		formatted := Format(expr)
		reparsed, err := Parse(formatted)
		if err != nil {
			t.Fatalf("Parse(Format(%q)) failed: %v (formatted=%q)", input, err, formatted)
		}
		assertExprEqual(t, expr, reparsed)
		if got := Format(reparsed); got != formatted {
			t.Fatalf("Format not idempotent: first=%q second=%q", formatted, got)
		}
	})
}

func BenchmarkParseSimple(b *testing.B) {
	const input = `status = "ACTIVE"`
	b.ReportAllocs()
	for b.Loop() {
		expr, err := Parse(input)
		if err != nil || expr == nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkParseComplex(b *testing.B) {
	const input = `(status = "ACTIVE" OR priority >= 3) AND NOT archived AND region = us-central1 AND score > -2.5`
	b.ReportAllocs()
	for b.Loop() {
		expr, err := Parse(input)
		if err != nil || expr == nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkParseFunctionAndTraversal(b *testing.B) {
	const input = `experiment.rollout <= cohort(request.user, "v2") AND labels.env:prod AND regex(msg.body, '^.*ok.*$')`
	b.ReportAllocs()
	for b.Loop() {
		expr, err := Parse(input)
		if err != nil || expr == nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFormat(b *testing.B) {
	expr := MustParse(`(status = "ACTIVE" OR priority >= 3) AND NOT archived AND labels.env:prod AND regex(msg.body, '^.*ok.*$')`)
	b.ReportAllocs()
	for b.Loop() {
		if Format(expr) == "" {
			b.Fatal("empty format")
		}
	}
}
