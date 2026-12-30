package filtering

import (
	"testing"
	"unsafe"

	"github.com/google/go-cmp/cmp"
)

func collectTokens(t *testing.T, input string) []token {
	t.Helper()
	l := newLexer(input)
	var out []token
	for {
		tok, lerr := l.nextToken()
		if lerr.msg != "" {
			t.Fatalf("unexpected lex error at offset %d: %s", lerr.offset, lerr.msg)
		}
		out = append(out, tok)
		if tok.kind == tokEOF {
			return out
		}
	}
}

func TestLexerTokens(t *testing.T) {
	input := `a.b <= -30 AND (c != "hi" OR d:'yo', e >= 1e-5)`
	got := collectTokens(t, input)
	want := []token{
		{kind: tokText, value: "a", span: Span{0, 1}, spaceBefore: false},
		{kind: tokDot, value: ".", span: Span{1, 2}, spaceBefore: false},
		{kind: tokText, value: "b", span: Span{2, 3}, spaceBefore: false},
		{kind: tokLessEquals, value: "<=", span: Span{4, 6}, spaceBefore: true},
		{kind: tokMinus, value: "-", span: Span{7, 8}, spaceBefore: true},
		{kind: tokText, value: "30", span: Span{8, 10}, spaceBefore: false},
		{kind: tokAnd, value: "AND", span: Span{11, 14}, spaceBefore: true},
		{kind: tokLParen, value: "(", span: Span{15, 16}, spaceBefore: true},
		{kind: tokText, value: "c", span: Span{16, 17}, spaceBefore: false},
		{kind: tokNotEquals, value: "!=", span: Span{18, 20}, spaceBefore: true},
		{kind: tokString, value: "hi", span: Span{21, 25}, spaceBefore: true},
		{kind: tokOr, value: "OR", span: Span{26, 28}, spaceBefore: true},
		{kind: tokText, value: "d", span: Span{29, 30}, spaceBefore: true},
		{kind: tokHas, value: ":", span: Span{30, 31}, spaceBefore: false},
		{kind: tokString, value: "yo", span: Span{31, 35}, spaceBefore: false},
		{kind: tokComma, value: ",", span: Span{35, 36}, spaceBefore: false},
		{kind: tokText, value: "e", span: Span{37, 38}, spaceBefore: true},
		{kind: tokGreaterEquals, value: ">=", span: Span{39, 41}, spaceBefore: true},
		{kind: tokText, value: "1e-5", span: Span{42, 46}, spaceBefore: true},
		{kind: tokRParen, value: ")", span: Span{46, 47}, spaceBefore: false},
		{kind: tokEOF, span: Span{47, 47}, spaceBefore: false},
	}
	if diff := cmp.Diff(want, got, cmp.AllowUnexported(token{})); diff != "" {
		t.Fatalf("tokens mismatch (-want +got):\n%s", diff)
	}
}

func TestLexerKeywordsAndHyphens(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		wantKinds []tokenKind
		wantVals  []string
	}{
		{
			name:      "case sensitive keywords",
			input:     "AND and And OR or NOT not",
			wantKinds: []tokenKind{tokAnd, tokText, tokText, tokOr, tokText, tokNot, tokText, tokEOF},
			wantVals:  []string{"AND", "and", "And", "OR", "or", "NOT", "not", ""},
		},
		{
			name:      "hyphens inside text",
			input:     "us-central1 2020-01-01 -neg-val",
			wantKinds: []tokenKind{tokText, tokText, tokMinus, tokText, tokEOF},
			wantVals:  []string{"us-central1", "2020-01-01", "-", "neg-val", ""},
		},
		{
			name:      "all single comparators",
			input:     "a=b<c>d:e",
			wantKinds: []tokenKind{tokText, tokEquals, tokText, tokLessThan, tokText, tokGreaterThan, tokText, tokHas, tokText, tokEOF},
			wantVals:  []string{"a", "=", "b", "<", "c", ">", "d", ":", "e", ""},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			toks := collectTokens(t, tc.input)
			gotKinds := make([]tokenKind, len(toks))
			gotVals := make([]string, len(toks))
			for i, tok := range toks {
				gotKinds[i] = tok.kind
				gotVals[i] = tok.value
			}
			if diff := cmp.Diff(tc.wantKinds, gotKinds); diff != "" {
				t.Errorf("kinds mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tc.wantVals, gotVals); diff != "" {
				t.Errorf("values mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestLexerZeroCopySlicing(t *testing.T) {
	input := `status = "active"`
	base := uintptr(unsafe.Pointer(unsafe.StringData(input)))
	end := base + uintptr(len(input))

	toks := collectTokens(t, input)
	for _, idx := range []int{0, 2} {
		val := toks[idx].value
		ptr := uintptr(unsafe.Pointer(unsafe.StringData(val)))
		if ptr < base || ptr >= end {
			t.Errorf("token %d (%q) was copied instead of sliced from input", idx, val)
		}
	}
}

func TestLexerStringEscapes(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "double quoted empty", input: `""`, want: ""},
		{name: "single quoted empty", input: `''`, want: ""},
		{name: "double quoted with single", input: `"it's"`, want: "it's"},
		{name: "single quoted with double", input: `'say "hi"'`, want: `say "hi"`},
		{name: "raw tab allowed", input: "\"a\tb\"", want: "a\tb"},
		{
			name:  "all single-char escapes",
			input: `"\\ \" \' \a \b \f \n \r \t \v \0"`,
			want:  "\\ \" ' \a \b \f \n \r \t \v \x00",
		},
		{name: "hex escapes", input: `"\x41\x7a\xe9"`, want: "Azé"},
		{name: "unicode 4-digit", input: `"\u0041\u2603"`, want: "A☃"},
		{name: "unicode 8-digit", input: `"\U0001F600\U0010FFFF"`, want: "\U0001F600\U0010FFFF"},
		{name: "single quote with escapes", input: `'a\'b\nc'`, want: "a'b\nc"},
		{name: "utf8 after escape", input: `"\n日本語"`, want: "\n日本語"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			toks := collectTokens(t, tc.input)
			if len(toks) != 2 || toks[0].kind != tokString {
				t.Fatalf("got tokens %+v, want single string token", toks)
			}
			if toks[0].value != tc.want {
				t.Errorf("value = %q, want %q", toks[0].value, tc.want)
			}
		})
	}
}

func TestLexerErrors(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		wantOffset int
	}{
		{name: "standalone bang", input: "!a", wantOffset: 0},
		{name: "trailing bang", input: "a!", wantOffset: 1},
		{name: "control char nul", input: "a\x00b", wantOffset: 1},
		{name: "control char vt", input: "\x0ba", wantOffset: 0},
		{name: "control char ff", input: "\x0ca", wantOffset: 0},
		{name: "control char del", input: "a \x7f", wantOffset: 2},
		{name: "unterminated double quote", input: `"abc`, wantOffset: 0},
		{name: "unterminated single quote", input: `'abc`, wantOffset: 0},
		{name: "unescaped lf in string", input: "\"a\nb\"", wantOffset: 2},
		{name: "unescaped cr in string", input: "\"a\rb\"", wantOffset: 2},
		{name: "control char in string", input: "\"a\x01b\"", wantOffset: 2},
		{name: "del in string", input: "\"a\x7fb\"", wantOffset: 2},
		{name: "unterminated escape", input: `"abc\`, wantOffset: 4},
		{name: "unknown escape", input: `"\q"`, wantOffset: 1},
		{name: "short hex escape before quote", input: `"\x4"`, wantOffset: 4},
		{name: "short hex escape at eof", input: `"\x4`, wantOffset: 1},
		{name: "invalid hex digit", input: `"\x4G"`, wantOffset: 4},
		{name: "short unicode escape before quote", input: `"\u123"`, wantOffset: 6},
		{name: "short unicode escape at eof", input: `"\u123`, wantOffset: 1},
		{name: "surrogate low u", input: `"\uD800"`, wantOffset: 1},
		{name: "surrogate high u", input: `"\uDFFF"`, wantOffset: 1},
		{name: "surrogate U", input: `"\U0000D800"`, wantOffset: 1},
		{name: "above max rune U", input: `"\U00110000"`, wantOffset: 1},
		{name: "overflow uint32 U", input: `"\UFFFFFFFF"`, wantOffset: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			l := newLexer(tc.input)
			var gotErr lexError
			for {
				tok, lerr := l.nextToken()
				if lerr.msg != "" {
					gotErr = lerr
					break
				}
				if tok.kind == tokEOF {
					break
				}
			}
			if gotErr.msg == "" {
				t.Fatalf("expected lex error for %q, got none", tc.input)
			}
			if gotErr.offset != tc.wantOffset {
				t.Errorf("error offset = %d, want %d (msg=%q)", gotErr.offset, tc.wantOffset, gotErr.msg)
			}
		})
	}
}
