package filtering

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

type lexError struct {
	offset int
	msg    string
}

type lexer struct {
	input string
	pos   int
}

var textDelimiters = [256]bool{
	0x00: true, 0x01: true, 0x02: true, 0x03: true,
	0x04: true, 0x05: true, 0x06: true, 0x07: true,
	0x08: true, 0x09: true, 0x0a: true, 0x0b: true,
	0x0c: true, 0x0d: true, 0x0e: true, 0x0f: true,
	0x10: true, 0x11: true, 0x12: true, 0x13: true,
	0x14: true, 0x15: true, 0x16: true, 0x17: true,
	0x18: true, 0x19: true, 0x1a: true, 0x1b: true,
	0x1c: true, 0x1d: true, 0x1e: true, 0x1f: true,
	' ':  true,
	'!':  true,
	'"':  true,
	'\'': true,
	'(':  true,
	')':  true,
	',':  true,
	'.':  true,
	':':  true,
	'<':  true,
	'=':  true,
	'>':  true,
	0x7f: true,
}

func newLexer(input string) lexer {
	return lexer{input: input}
}

func (l *lexer) nextToken() (token, lexError) {
	spaceBefore := false
	for l.pos < len(l.input) {
		b := l.input[l.pos]
		if b == ' ' || b == '\t' || b == '\n' || b == '\r' {
			spaceBefore = true
			l.pos++
			continue
		}
		break
	}
	if l.pos >= len(l.input) {
		return token{
			kind:        tokEOF,
			span:        Span{Start: l.pos, End: l.pos},
			spaceBefore: spaceBefore,
		}, lexError{}
	}

	start := l.pos
	b := l.input[l.pos]
	if b < 0x20 || b == 0x7f {
		return token{}, lexError{
			offset: start,
			msg:    fmt.Sprintf("unexpected control character 0x%02x", b),
		}
	}

	switch b {
	case '.':
		l.pos++
		return token{kind: tokDot, value: ".", span: Span{Start: start, End: l.pos}, spaceBefore: spaceBefore}, lexError{}
	case '(':
		l.pos++
		return token{kind: tokLParen, value: "(", span: Span{Start: start, End: l.pos}, spaceBefore: spaceBefore}, lexError{}
	case ')':
		l.pos++
		return token{kind: tokRParen, value: ")", span: Span{Start: start, End: l.pos}, spaceBefore: spaceBefore}, lexError{}
	case ',':
		l.pos++
		return token{kind: tokComma, value: ",", span: Span{Start: start, End: l.pos}, spaceBefore: spaceBefore}, lexError{}
	case '-':
		l.pos++
		return token{kind: tokMinus, value: "-", span: Span{Start: start, End: l.pos}, spaceBefore: spaceBefore}, lexError{}
	case '=':
		l.pos++
		return token{kind: tokEquals, value: "=", span: Span{Start: start, End: l.pos}, spaceBefore: spaceBefore}, lexError{}
	case ':':
		l.pos++
		return token{kind: tokHas, value: ":", span: Span{Start: start, End: l.pos}, spaceBefore: spaceBefore}, lexError{}
	case '<':
		if l.pos+1 < len(l.input) && l.input[l.pos+1] == '=' {
			l.pos += 2
			return token{kind: tokLessEquals, value: "<=", span: Span{Start: start, End: l.pos}, spaceBefore: spaceBefore}, lexError{}
		}
		l.pos++
		return token{kind: tokLessThan, value: "<", span: Span{Start: start, End: l.pos}, spaceBefore: spaceBefore}, lexError{}
	case '>':
		if l.pos+1 < len(l.input) && l.input[l.pos+1] == '=' {
			l.pos += 2
			return token{kind: tokGreaterEquals, value: ">=", span: Span{Start: start, End: l.pos}, spaceBefore: spaceBefore}, lexError{}
		}
		l.pos++
		return token{kind: tokGreaterThan, value: ">", span: Span{Start: start, End: l.pos}, spaceBefore: spaceBefore}, lexError{}
	case '!':
		if l.pos+1 < len(l.input) && l.input[l.pos+1] == '=' {
			l.pos += 2
			return token{kind: tokNotEquals, value: "!=", span: Span{Start: start, End: l.pos}, spaceBefore: spaceBefore}, lexError{}
		}
		return token{}, lexError{
			offset: start,
			msg:    "unexpected '!'; expected '!=' or 'NOT'",
		}
	case '"', '\'':
		return l.scanString(b, spaceBefore)
	default:
		return l.scanText(spaceBefore)
	}
}

func (l *lexer) scanText(spaceBefore bool) (token, lexError) {
	start := l.pos
	for l.pos < len(l.input) && !textDelimiters[l.input[l.pos]] {
		l.pos++
	}
	val := l.input[start:l.pos]
	kind := tokText
	switch val {
	case "AND":
		kind = tokAnd
	case "OR":
		kind = tokOr
	case "NOT":
		kind = tokNot
	}
	return token{
		kind:        kind,
		value:       val,
		span:        Span{Start: start, End: l.pos},
		spaceBefore: spaceBefore,
	}, lexError{}
}

func (l *lexer) scanString(quote byte, spaceBefore bool) (token, lexError) {
	start := l.pos
	l.pos++
	contentStart := l.pos
	var sb strings.Builder
	escaped := false

	for l.pos < len(l.input) {
		b := l.input[l.pos]
		if b == quote {
			val := l.input[contentStart:l.pos]
			if escaped {
				val = sb.String()
			}
			l.pos++
			return token{
				kind:        tokString,
				value:       val,
				span:        Span{Start: start, End: l.pos},
				spaceBefore: spaceBefore,
			}, lexError{}
		}
		if b == '\n' || b == '\r' {
			return token{}, lexError{
				offset: l.pos,
				msg:    "unescaped newline in string literal",
			}
		}
		if (b < 0x20 && b != '\t') || b == 0x7f {
			return token{}, lexError{
				offset: l.pos,
				msg:    fmt.Sprintf("unexpected control character 0x%02x in string literal", b),
			}
		}
		if b == '\\' {
			if !escaped {
				escaped = true
				sb.WriteString(l.input[contentStart:l.pos])
			}
			r, err := l.scanEscape()
			if err.msg != "" {
				return token{}, err
			}
			sb.WriteRune(r)
			continue
		}
		if escaped {
			sb.WriteByte(b)
		}
		l.pos++
	}
	return token{}, lexError{
		offset: start,
		msg:    "unterminated string literal",
	}
}

func (l *lexer) scanEscape() (rune, lexError) {
	escPos := l.pos
	l.pos++
	if l.pos >= len(l.input) {
		return 0, lexError{
			offset: escPos,
			msg:    "unterminated escape sequence in string literal",
		}
	}
	c := l.input[l.pos]
	l.pos++
	switch c {
	case '\\':
		return '\\', lexError{}
	case '"':
		return '"', lexError{}
	case '\'':
		return '\'', lexError{}
	case 'a':
		return '\a', lexError{}
	case 'b':
		return '\b', lexError{}
	case 'f':
		return '\f', lexError{}
	case 'n':
		return '\n', lexError{}
	case 'r':
		return '\r', lexError{}
	case 't':
		return '\t', lexError{}
	case 'v':
		return '\v', lexError{}
	case '0':
		return 0, lexError{}
	case 'x':
		r, _, err := l.scanHex(escPos, 2)
		if err.msg != "" {
			return 0, err
		}
		return r, lexError{}
	case 'u':
		r, _, err := l.scanHex(escPos, 4)
		if err.msg != "" {
			return 0, err
		}
		if r >= 0xd800 && r <= 0xdfff {
			return 0, lexError{
				offset: escPos,
				msg:    "surrogate code point in unicode escape sequence",
			}
		}
		return r, lexError{}
	case 'U':
		r, overflow, err := l.scanHex(escPos, 8)
		if err.msg != "" {
			return 0, err
		}
		if overflow || r > utf8.MaxRune || (r >= 0xd800 && r <= 0xdfff) {
			return 0, lexError{
				offset: escPos,
				msg:    "invalid unicode code point in escape sequence",
			}
		}
		return r, lexError{}
	default:
		return 0, lexError{
			offset: escPos,
			msg:    fmt.Sprintf("invalid escape sequence '\\%c' in string literal", c),
		}
	}
}

func (l *lexer) scanHex(escPos, n int) (rune, bool, lexError) {
	if l.pos+n > len(l.input) {
		return 0, false, lexError{
			offset: escPos,
			msg:    "incomplete hex escape sequence in string literal",
		}
	}
	var r rune
	overflow := false
	for range n {
		d, ok := hexDigit(l.input[l.pos])
		if !ok {
			return 0, false, lexError{
				offset: l.pos,
				msg:    "invalid hex digit in escape sequence",
			}
		}
		if r > utf8.MaxRune>>4 {
			overflow = true
		} else {
			r = (r << 4) | rune(d)
		}
		l.pos++
	}
	return r, overflow, lexError{}
}

func hexDigit(b byte) (byte, bool) {
	switch {
	case b >= '0' && b <= '9':
		return b - '0', true
	case b >= 'a' && b <= 'f':
		return b - 'a' + 10, true
	case b >= 'A' && b <= 'F':
		return b - 'A' + 10, true
	default:
		return 0, false
	}
}
