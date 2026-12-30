package filtering

import (
	"iter"
	"strings"
)

// Expr is the sealed interface implemented by all filter AST nodes.
// All concrete implementations are immutable once returned by [Parse],
// safe for concurrent read access, and safe to call methods on when nil.
type Expr interface {
	Span() Span
	String() string
	isExpr()
}

// Arg is the sealed interface implemented by AST nodes permitted on the
// right-hand side of a [RestrictionExpr] comparator or as arguments to a [CallExpr]:
// [*MemberExpr], [*CallExpr], and [*CompositeExpr].
type Arg interface {
	Expr
	isArg()
}

// Comparable is the sealed interface implemented by AST nodes permitted on the
// left-hand side of a [RestrictionExpr]: [*MemberExpr] and [*CallExpr].
type Comparable interface {
	Arg
	isComparable()
}

// AndExpr represents a conjunction ("a AND b AND ...") of two or more terms.
//
// AndExpr is immutable after construction and safe for concurrent read access.
// All methods handle a nil receiver safely.
type AndExpr struct {
	span   Span
	inline [2]Expr
	extra  []Expr
	count  int
}

func (*AndExpr) isExpr() {}

// Span returns the byte range of e in the original filter input, or a zero [Span] if e is nil.
func (e *AndExpr) Span() Span {
	if e == nil {
		return Span{}
	}
	return e.span
}

// Len returns the number of conjoined terms in e, or 0 if e is nil.
func (e *AndExpr) Len() int {
	if e == nil {
		return 0
	}
	return e.count
}

// Term returns the i-th conjoined term, or nil if e is nil or i is out of range.
func (e *AndExpr) Term(i int) Expr {
	if e == nil || i < 0 || i >= e.count {
		return nil
	}
	if i < len(e.inline) {
		return e.inline[i]
	}
	return e.extra[i-len(e.inline)]
}

// Terms returns an iterator over all conjoined terms in left-to-right order.
func (e *AndExpr) Terms() iter.Seq[Expr] {
	return func(yield func(Expr) bool) {
		if e == nil {
			return
		}
		n := min(e.count, len(e.inline))
		for i := range n {
			if !yield(e.inline[i]) {
				return
			}
		}
		for _, term := range e.extra {
			if !yield(term) {
				return
			}
		}
	}
}

// String returns the canonical formatted representation of e, or "" if e is nil.
func (e *AndExpr) String() string {
	if e == nil {
		return ""
	}
	return Format(e)
}

func (e *AndExpr) appendTerm(term Expr) {
	if e.count < len(e.inline) {
		e.inline[e.count] = term
	} else {
		e.extra = append(e.extra, term)
	}
	e.count++
}

func (e *AndExpr) lastSpan() Span {
	return e.Term(e.count - 1).Span()
}

// SequenceExpr represents an implicit whitespace-separated sequence ("a b ...") of two or more factors.
//
// SequenceExpr is immutable after construction and safe for concurrent read access.
// All methods handle a nil receiver safely.
type SequenceExpr struct {
	span   Span
	inline [2]Expr
	extra  []Expr
	count  int
}

func (*SequenceExpr) isExpr() {}

// Span returns the byte range of e in the original filter input, or a zero [Span] if e is nil.
func (e *SequenceExpr) Span() Span {
	if e == nil {
		return Span{}
	}
	return e.span
}

// Len returns the number of factors in e, or 0 if e is nil.
func (e *SequenceExpr) Len() int {
	if e == nil {
		return 0
	}
	return e.count
}

// Term returns the i-th factor in e, or nil if e is nil or i is out of range.
func (e *SequenceExpr) Term(i int) Expr {
	if e == nil || i < 0 || i >= e.count {
		return nil
	}
	if i < len(e.inline) {
		return e.inline[i]
	}
	return e.extra[i-len(e.inline)]
}

// Terms returns an iterator over all factors in left-to-right order.
func (e *SequenceExpr) Terms() iter.Seq[Expr] {
	return func(yield func(Expr) bool) {
		if e == nil {
			return
		}
		n := min(e.count, len(e.inline))
		for i := range n {
			if !yield(e.inline[i]) {
				return
			}
		}
		for _, term := range e.extra {
			if !yield(term) {
				return
			}
		}
	}
}

// String returns the canonical formatted representation of e, or "" if e is nil.
func (e *SequenceExpr) String() string {
	if e == nil {
		return ""
	}
	return Format(e)
}

func (e *SequenceExpr) appendTerm(term Expr) {
	if e.count < len(e.inline) {
		e.inline[e.count] = term
	} else {
		e.extra = append(e.extra, term)
	}
	e.count++
}

func (e *SequenceExpr) lastSpan() Span {
	return e.Term(e.count - 1).Span()
}

// OrExpr represents a disjunction ("a OR b OR ...") of two or more terms.
//
// OrExpr is immutable after construction and safe for concurrent read access.
// All methods handle a nil receiver safely.
type OrExpr struct {
	span   Span
	inline [2]Expr
	extra  []Expr
	count  int
}

func (*OrExpr) isExpr() {}

// Span returns the byte range of e in the original filter input, or a zero [Span] if e is nil.
func (e *OrExpr) Span() Span {
	if e == nil {
		return Span{}
	}
	return e.span
}

// Len returns the number of disjoined terms in e, or 0 if e is nil.
func (e *OrExpr) Len() int {
	if e == nil {
		return 0
	}
	return e.count
}

// Term returns the i-th disjoined term, or nil if e is nil or i is out of range.
func (e *OrExpr) Term(i int) Expr {
	if e == nil || i < 0 || i >= e.count {
		return nil
	}
	if i < len(e.inline) {
		return e.inline[i]
	}
	return e.extra[i-len(e.inline)]
}

// Terms returns an iterator over all disjoined terms in left-to-right order.
func (e *OrExpr) Terms() iter.Seq[Expr] {
	return func(yield func(Expr) bool) {
		if e == nil {
			return
		}
		n := min(e.count, len(e.inline))
		for i := range n {
			if !yield(e.inline[i]) {
				return
			}
		}
		for _, term := range e.extra {
			if !yield(term) {
				return
			}
		}
	}
}

// String returns the canonical formatted representation of e, or "" if e is nil.
func (e *OrExpr) String() string {
	if e == nil {
		return ""
	}
	return Format(e)
}

func (e *OrExpr) appendTerm(term Expr) {
	if e.count < len(e.inline) {
		e.inline[e.count] = term
	} else {
		e.extra = append(e.extra, term)
	}
	e.count++
}

func (e *OrExpr) lastSpan() Span {
	return e.Term(e.count - 1).Span()
}

// NotExpr represents a unary negation ("NOT expr" or "-expr") of a simple expression.
//
// NotExpr is immutable after construction and safe for concurrent read access.
// All methods handle a nil receiver safely.
type NotExpr struct {
	span Span
	op   NegationOp
	expr Expr
}

func (*NotExpr) isExpr() {}

// Span returns the byte range of e in the original filter input, or a zero [Span] if e is nil.
func (e *NotExpr) Span() Span {
	if e == nil {
		return Span{}
	}
	return e.span
}

// Op returns the [NegationOp] used to negate [NotExpr.Expr], or 0 if e is nil.
func (e *NotExpr) Op() NegationOp {
	if e == nil {
		return 0
	}
	return e.op
}

// Expr returns the negated inner expression, or nil if e is nil.
func (e *NotExpr) Expr() Expr {
	if e == nil {
		return nil
	}
	return e.expr
}

// String returns the canonical formatted representation of e, or "" if e is nil.
func (e *NotExpr) String() string {
	if e == nil {
		return ""
	}
	return Format(e)
}

// CompositeExpr represents a parenthesized subexpression "(expr)".
//
// CompositeExpr is immutable after construction and safe for concurrent read access.
// All methods handle a nil receiver safely.
type CompositeExpr struct {
	span Span
	expr Expr
}

func (*CompositeExpr) isExpr() {}
func (*CompositeExpr) isArg()  {}

// Span returns the byte range of e including parentheses, or a zero [Span] if e is nil.
func (e *CompositeExpr) Span() Span {
	if e == nil {
		return Span{}
	}
	return e.span
}

// Expr returns the parenthesized inner expression, or nil if e is nil.
func (e *CompositeExpr) Expr() Expr {
	if e == nil {
		return nil
	}
	return e.expr
}

// String returns the canonical formatted representation of e, or "" if e is nil.
func (e *CompositeExpr) String() string {
	if e == nil {
		return ""
	}
	return Format(e)
}

// RestrictionExpr represents either a global restriction (a bare [Comparable] without a
// comparator) or a binary comparison ("comparable comparator arg").
//
// RestrictionExpr is immutable after construction and safe for concurrent read access.
// All methods handle a nil receiver safely.
type RestrictionExpr struct {
	span       Span
	comparable Comparable
	comparator Comparator
	arg        Arg
}

func (*RestrictionExpr) isExpr() {}

// Span returns the byte range of e in the original filter input, or a zero [Span] if e is nil.
func (e *RestrictionExpr) Span() Span {
	if e == nil {
		return Span{}
	}
	return e.span
}

// Comparable returns the left-hand side [Comparable] of e, or nil if e is nil.
func (e *RestrictionExpr) Comparable() Comparable {
	if e == nil {
		return nil
	}
	return e.comparable
}

// Comparator returns the binary [Comparator] of e, or [ComparatorUnspecified] for global restrictions or a nil receiver.
func (e *RestrictionExpr) Comparator() Comparator {
	if e == nil {
		return ComparatorUnspecified
	}
	return e.comparator
}

// Arg returns the right-hand side [Arg] of e, or nil for global restrictions or a nil receiver.
func (e *RestrictionExpr) Arg() Arg {
	if e == nil {
		return nil
	}
	return e.arg
}

// IsGlobal reports whether e is a non-nil global restriction with no comparator.
func (e *RestrictionExpr) IsGlobal() bool {
	return e != nil && e.comparable != nil && e.comparator == ComparatorUnspecified
}

// String returns the canonical formatted representation of e, or "" if e is nil.
func (e *RestrictionExpr) String() string {
	if e == nil {
		return ""
	}
	return Format(e)
}

// MemberExpr represents a literal value or dot-qualified field traversal ("value" or "value.field1.field2").
//
// MemberExpr is immutable after construction and safe for concurrent read access.
// All methods handle a nil receiver safely.
type MemberExpr struct {
	span   Span
	inline [2]Segment
	extra  []Segment
	count  int
}

func (*MemberExpr) isExpr()       {}
func (*MemberExpr) isArg()        {}
func (*MemberExpr) isComparable() {}

// Span returns the byte range of e in the original filter input, or a zero [Span] if e is nil.
func (e *MemberExpr) Span() Span {
	if e == nil {
		return Span{}
	}
	return e.span
}

// Value returns the leading [Segment] of e, or a zero [Segment] if e is nil or empty.
func (e *MemberExpr) Value() Segment {
	if e == nil || e.count == 0 {
		return Segment{}
	}
	return e.inline[0]
}

// HasFields reports whether e contains at least one dot-qualified field segment after [MemberExpr.Value].
func (e *MemberExpr) HasFields() bool {
	return e != nil && e.count > 1
}

// Len returns the total number of segments (leading value plus traversal fields) in e, or 0 if e is nil.
func (e *MemberExpr) Len() int {
	if e == nil {
		return 0
	}
	return e.count
}

// Segment returns the i-th segment of e, or a zero [Segment] if e is nil or i is out of range.
func (e *MemberExpr) Segment(i int) Segment {
	if e == nil || i < 0 || i >= e.count {
		return Segment{}
	}
	if i < len(e.inline) {
		return e.inline[i]
	}
	return e.extra[i-len(e.inline)]
}

// Segments returns an iterator over all segments of e, starting with [MemberExpr.Value].
func (e *MemberExpr) Segments() iter.Seq[Segment] {
	return func(yield func(Segment) bool) {
		if e == nil {
			return
		}
		n := min(e.count, len(e.inline))
		for i := range n {
			if !yield(e.inline[i]) {
				return
			}
		}
		for _, seg := range e.extra {
			if !yield(seg) {
				return
			}
		}
	}
}

// Fields returns an iterator over the dot-qualified field segments following [MemberExpr.Value].
func (e *MemberExpr) Fields() iter.Seq[Segment] {
	return func(yield func(Segment) bool) {
		if e == nil || e.count <= 1 {
			return
		}
		if !yield(e.inline[1]) {
			return
		}
		for _, seg := range e.extra {
			if !yield(seg) {
				return
			}
		}
	}
}

// String returns the canonical formatted representation of e, or "" if e is nil or empty.
func (e *MemberExpr) String() string {
	if e == nil || e.count == 0 {
		return ""
	}
	if e.count == 1 && e.inline[0].kind != SegmentString {
		return e.inline[0].value
	}
	return Format(e)
}

// CallExpr represents a simple or dot-qualified function call ("name(arg1, arg2)").
//
// CallExpr is immutable after construction and safe for concurrent read access.
// All methods handle a nil receiver safely.
type CallExpr struct {
	span       Span
	nameInline [2]Segment
	nameExtra  []Segment
	nameCount  int
	argInline  [2]Arg
	argExtra   []Arg
	argCount   int
}

func (*CallExpr) isExpr()       {}
func (*CallExpr) isArg()        {}
func (*CallExpr) isComparable() {}

// Span returns the byte range of e including the closing parenthesis, or a zero [Span] if e is nil.
func (e *CallExpr) Span() Span {
	if e == nil {
		return Span{}
	}
	return e.span
}

// Name returns the dot-joined function name of e, or "" if e is nil or empty.
func (e *CallExpr) Name() string {
	if e == nil || e.nameCount == 0 {
		return ""
	}
	if e.nameCount == 1 {
		return e.nameInline[0].value
	}
	var b strings.Builder
	for i := range e.nameCount {
		if i > 0 {
			b.WriteByte('.')
		}
		b.WriteString(e.NameSegment(i).value)
	}
	return b.String()
}

// NameLen returns the number of dot-separated name segments in e, or 0 if e is nil.
func (e *CallExpr) NameLen() int {
	if e == nil {
		return 0
	}
	return e.nameCount
}

// NameSegment returns the i-th function name segment, or a zero [Segment] if e is nil or i is out of range.
func (e *CallExpr) NameSegment(i int) Segment {
	if e == nil || i < 0 || i >= e.nameCount {
		return Segment{}
	}
	if i < len(e.nameInline) {
		return e.nameInline[i]
	}
	return e.nameExtra[i-len(e.nameInline)]
}

// NameSegments returns an iterator over all function name segments in left-to-right order.
func (e *CallExpr) NameSegments() iter.Seq[Segment] {
	return func(yield func(Segment) bool) {
		if e == nil {
			return
		}
		n := min(e.nameCount, len(e.nameInline))
		for i := range n {
			if !yield(e.nameInline[i]) {
				return
			}
		}
		for _, seg := range e.nameExtra {
			if !yield(seg) {
				return
			}
		}
	}
}

// ArgLen returns the number of arguments passed to e, or 0 if e is nil.
func (e *CallExpr) ArgLen() int {
	if e == nil {
		return 0
	}
	return e.argCount
}

// Arg returns the i-th argument passed to e, or nil if e is nil or i is out of range.
func (e *CallExpr) Arg(i int) Arg {
	if e == nil || i < 0 || i >= e.argCount {
		return nil
	}
	if i < len(e.argInline) {
		return e.argInline[i]
	}
	return e.argExtra[i-len(e.argInline)]
}

// Args returns an iterator over all arguments passed to e in left-to-right order.
func (e *CallExpr) Args() iter.Seq[Arg] {
	return func(yield func(Arg) bool) {
		if e == nil {
			return
		}
		n := min(e.argCount, len(e.argInline))
		for i := range n {
			if !yield(e.argInline[i]) {
				return
			}
		}
		for _, arg := range e.argExtra {
			if !yield(arg) {
				return
			}
		}
	}
}

// String returns the canonical formatted representation of e, or "" if e is nil.
func (e *CallExpr) String() string {
	if e == nil {
		return ""
	}
	return Format(e)
}

func (e *CallExpr) appendArg(arg Arg) {
	if e.argCount < len(e.argInline) {
		e.argInline[e.argCount] = arg
	} else {
		e.argExtra = append(e.argExtra, arg)
	}
	e.argCount++
}

// Format renders expr into its canonical filter string representation.
// It returns "" when expr is nil or a typed nil AST pointer.
// For any AST produced by [Parse], re-parsing Format(expr) yields a structurally equivalent AST.
func Format(expr Expr) string {
	if expr == nil {
		return ""
	}
	var b strings.Builder
	writeExpr(&b, expr)
	return b.String()
}

func writeExpr(b *strings.Builder, expr Expr) {
	switch e := expr.(type) {
	case *AndExpr:
		writeTerms(b, e.Len(), e.Term, " AND ")
	case *SequenceExpr:
		writeTerms(b, e.Len(), e.Term, " ")
	case *OrExpr:
		writeTerms(b, e.Len(), e.Term, " OR ")
	case *NotExpr:
		if e == nil || e.expr == nil {
			return
		}
		if e.op == NegationMinus {
			b.WriteByte('-')
		} else {
			b.WriteString("NOT ")
		}
		writeExpr(b, e.expr)
	case *CompositeExpr:
		if e == nil || e.expr == nil {
			return
		}
		b.WriteByte('(')
		writeExpr(b, e.expr)
		b.WriteByte(')')
	case *RestrictionExpr:
		writeRestriction(b, e)
	case *MemberExpr:
		writeMember(b, e)
	case *CallExpr:
		writeCall(b, e)
	}
}

func writeTerms(b *strings.Builder, n int, at func(int) Expr, sep string) {
	for i := range n {
		if i > 0 {
			b.WriteString(sep)
		}
		writeExpr(b, at(i))
	}
}

func writeRestriction(b *strings.Builder, e *RestrictionExpr) {
	if e == nil || e.comparable == nil {
		return
	}
	writeExpr(b, e.comparable)
	if e.comparator == ComparatorUnspecified {
		return
	}
	if e.comparator == ComparatorHas {
		b.WriteByte(':')
	} else {
		b.WriteByte(' ')
		b.WriteString(e.comparator.String())
		b.WriteByte(' ')
	}
	writeExpr(b, e.arg)
}

func writeMember(b *strings.Builder, e *MemberExpr) {
	if e == nil {
		return
	}
	for i := range e.count {
		if i > 0 {
			b.WriteByte('.')
		}
		writeSegment(b, e.Segment(i))
	}
}

func writeCall(b *strings.Builder, e *CallExpr) {
	if e == nil || e.nameCount == 0 {
		return
	}
	for i := range e.nameCount {
		if i > 0 {
			b.WriteByte('.')
		}
		b.WriteString(e.NameSegment(i).value)
	}
	b.WriteByte('(')
	for i := range e.argCount {
		if i > 0 {
			b.WriteString(", ")
		}
		writeExpr(b, e.Arg(i))
	}
	b.WriteByte(')')
}

func writeSegment(b *strings.Builder, seg Segment) {
	if seg.kind == SegmentString {
		writeQuotedString(b, seg.value)
		return
	}
	b.WriteString(seg.value)
}

const lowerHex = "0123456789abcdef"

func writeQuotedString(b *strings.Builder, s string) {
	b.WriteByte('"')
	for i := range len(s) {
		c := s[i]
		switch c {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\a':
			b.WriteString(`\a`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\v':
			b.WriteString(`\v`)
		case 0:
			b.WriteString(`\0`)
		default:
			if c < 0x20 || c == 0x7f {
				b.WriteString(`\x`)
				b.WriteByte(lowerHex[c>>4])
				b.WriteByte(lowerHex[c&0x0f])
			} else {
				b.WriteByte(c)
			}
		}
	}
	b.WriteByte('"')
}
