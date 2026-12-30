package filtering

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// Position identifies a location within a filter input string.
// Offset is a zero-based byte offset, while Line and Column are one-based
// counters where Column counts Unicode code points on the line.
type Position struct {
	Offset int
	Line   int
	Column int
}

// Span represents a half-open byte range [Start, End) in the original filter input.
type Span struct {
	Start int
	End   int
}

// IsZero reports whether both Start and End are zero.
func (s Span) IsZero() bool {
	return s.Start == 0 && s.End == 0
}

// Len returns the byte length of s, or 0 if End <= Start.
func (s Span) Len() int {
	if s.End <= s.Start {
		return 0
	}
	return s.End - s.Start
}

// String formats s as "Start..End".
func (s Span) String() string {
	return strconv.Itoa(s.Start) + ".." + strconv.Itoa(s.End)
}

// PositionAt computes the one-based line and column [Position] for byte offset
// within input. Out-of-range offsets are clamped to [0, len(input)].
// Both LF ("\n"), CRLF ("\r\n"), and standalone CR ("\r") advance the line counter.
func PositionAt(input string, offset int) Position {
	if offset < 0 {
		offset = 0
	}
	if offset > len(input) {
		offset = len(input)
	}
	line := 1
	col := 1
	for i := 0; i < offset; {
		b := input[i]
		if b >= utf8.RuneSelf {
			_, size := utf8.DecodeRuneInString(input[i:])
			i += size
			col++
			continue
		}
		if b == '\n' {
			i++
			line++
			col = 1
			continue
		}
		if b == '\r' {
			if i+1 < len(input) && input[i+1] == '\n' {
				if i+1 < offset {
					i += 2
					line++
					col = 1
					continue
				}
				i++
				col++
				continue
			}
			i++
			line++
			col = 1
			continue
		}
		i++
		col++
	}
	return Position{
		Offset: offset,
		Line:   line,
		Column: col,
	}
}

// Comparator identifies the binary comparison operator in a [RestrictionExpr].
type Comparator uint8

const (
	// ComparatorUnspecified indicates the absence of a comparator (a global restriction).
	ComparatorUnspecified Comparator = iota
	// ComparatorEquals is the "=" equality operator.
	ComparatorEquals
	// ComparatorNotEquals is the "!=" inequality operator.
	ComparatorNotEquals
	// ComparatorLessThan is the "<" less-than operator.
	ComparatorLessThan
	// ComparatorLessEquals is the "<=" less-than-or-equal operator.
	ComparatorLessEquals
	// ComparatorGreaterThan is the ">" greater-than operator.
	ComparatorGreaterThan
	// ComparatorGreaterEquals is the ">=" greater-than-or-equal operator.
	ComparatorGreaterEquals
	// ComparatorHas is the ":" containment or presence operator.
	ComparatorHas
)

// Valid reports whether c is a defined concrete comparison operator
// (excluding [ComparatorUnspecified]).
func (c Comparator) Valid() bool {
	return c >= ComparatorEquals && c <= ComparatorHas
}

// String returns the operator symbol for defined comparators, "" for
// [ComparatorUnspecified], or "COMPARATOR(n)" for unknown values.
func (c Comparator) String() string {
	switch c {
	case ComparatorUnspecified:
		return ""
	case ComparatorEquals:
		return "="
	case ComparatorNotEquals:
		return "!="
	case ComparatorLessThan:
		return "<"
	case ComparatorLessEquals:
		return "<="
	case ComparatorGreaterThan:
		return ">"
	case ComparatorGreaterEquals:
		return ">="
	case ComparatorHas:
		return ":"
	default:
		return "COMPARATOR(" + strconv.FormatUint(uint64(c), 10) + ")"
	}
}

// NegationOp identifies the unary negation syntax used in a [NotExpr].
type NegationOp uint8

const (
	// NegationNot is the keyword negation operator ("NOT ").
	NegationNot NegationOp = iota + 1
	// NegationMinus is the prefix hyphen negation operator ("-").
	NegationMinus
)

// Valid reports whether op is [NegationNot] or [NegationMinus].
func (op NegationOp) Valid() bool {
	return op == NegationNot || op == NegationMinus
}

// String returns "NOT", "-", or "NEGATION_OP(n)" for undefined values.
func (op NegationOp) String() string {
	switch op {
	case NegationNot:
		return "NOT"
	case NegationMinus:
		return "-"
	default:
		return "NEGATION_OP(" + strconv.FormatUint(uint64(op), 10) + ")"
	}
}

// SegmentKind classifies the lexical origin of a [Segment] within a [MemberExpr] or [CallExpr].
type SegmentKind uint8

const (
	// SegmentText represents an unquoted text token.
	SegmentText SegmentKind = iota + 1
	// SegmentString represents a quoted string literal token (unescaped).
	SegmentString
	// SegmentKeyword represents a logical keyword ("AND", "OR", or "NOT") used as a field or function name segment.
	SegmentKeyword
)

// Valid reports whether k is a defined [SegmentKind].
func (k SegmentKind) Valid() bool {
	return k >= SegmentText && k <= SegmentKeyword
}

// String returns "TEXT", "STRING", "KEYWORD", or "SEGMENT_KIND(n)" for undefined values.
func (k SegmentKind) String() string {
	switch k {
	case SegmentText:
		return "TEXT"
	case SegmentString:
		return "STRING"
	case SegmentKeyword:
		return "KEYWORD"
	default:
		return "SEGMENT_KIND(" + strconv.FormatUint(uint64(k), 10) + ")"
	}
}

// Segment is an immutable path or function-name component produced by [Parse].
// The zero value is safe to inspect and reports an invalid [SegmentKind] and empty value.
type Segment struct {
	kind  SegmentKind
	value string
	span  Span
}

// Kind returns the lexical classification of s.
func (s Segment) Kind() SegmentKind {
	return s.kind
}

// Value returns the unescaped text value of s.
func (s Segment) Value() string {
	return s.value
}

// Quoted reports whether s originated from a quoted string literal ([SegmentString]).
func (s Segment) Quoted() bool {
	return s.kind == SegmentString
}

// Span returns the byte range of s in the original filter input.
func (s Segment) Span() Span {
	return s.span
}

// String returns the canonical filter representation of s, wrapping [SegmentString]
// values in double quotes with standard escape sequences.
func (s Segment) String() string {
	if s.kind == SegmentString {
		var b strings.Builder
		writeQuotedString(&b, s.value)
		return b.String()
	}
	return s.value
}

type tokenKind uint8

const (
	tokEOF tokenKind = iota
	tokText
	tokString
	tokAnd
	tokOr
	tokNot
	tokDot
	tokLParen
	tokRParen
	tokComma
	tokMinus
	tokEquals
	tokNotEquals
	tokLessThan
	tokLessEquals
	tokGreaterThan
	tokGreaterEquals
	tokHas
)

func (k tokenKind) comparator() (Comparator, bool) {
	switch k {
	case tokEquals:
		return ComparatorEquals, true
	case tokNotEquals:
		return ComparatorNotEquals, true
	case tokLessThan:
		return ComparatorLessThan, true
	case tokLessEquals:
		return ComparatorLessEquals, true
	case tokGreaterThan:
		return ComparatorGreaterThan, true
	case tokGreaterEquals:
		return ComparatorGreaterEquals, true
	case tokHas:
		return ComparatorHas, true
	default:
		return ComparatorUnspecified, false
	}
}

type token struct {
	kind        tokenKind
	value       string
	span        Span
	spaceBefore bool
}
