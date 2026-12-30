package filtering

import (
	"errors"
	"fmt"
	"iter"
	"maps"
	"math"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultMaxClauses is the default maximum number of checked leaf clauses produced by [Schema.Check] and [Schema.Parse].
	DefaultMaxClauses = 256

	// ReasonUnknownField is the [aipstatus.ErrorInfo] reason when a filter references an undeclared field or map key.
	ReasonUnknownField = "FILTER_UNKNOWN_FIELD"
	// ReasonUnknownFunction is the [aipstatus.ErrorInfo] reason when a filter calls an unregistered function.
	ReasonUnknownFunction = "FILTER_UNKNOWN_FUNCTION"
	// ReasonTypeMismatch is the [aipstatus.ErrorInfo] reason when operand or argument types are incompatible.
	ReasonTypeMismatch = "FILTER_TYPE_MISMATCH"
	// ReasonInvalidValue is the [aipstatus.ErrorInfo] reason when a literal fails parsing or enum validation.
	ReasonInvalidValue = "FILTER_INVALID_VALUE"
	// ReasonUnsupportedOperator is the [aipstatus.ErrorInfo] reason when a comparator is disallowed for the operand type.
	ReasonUnsupportedOperator = "FILTER_UNSUPPORTED_OPERATOR"
	// ReasonInvalidFunctionArgs is the [aipstatus.ErrorInfo] reason when a function call violates arity or parameter kind rules.
	ReasonInvalidFunctionArgs = "FILTER_INVALID_FUNCTION_ARGS"
	// ReasonRepeatedIndexNotAllowed is the [aipstatus.ErrorInfo] reason when a filter attempts to index a repeated field.
	ReasonRepeatedIndexNotAllowed = "FILTER_REPEATED_INDEX_NOT_ALLOWED"
	// ReasonRepeatedTraversal is the [aipstatus.ErrorInfo] reason when traversing through a repeated field without ':'.
	ReasonRepeatedTraversal = "FILTER_REPEATED_TRAVERSAL"
	// ReasonNegationNotAllowed is the [aipstatus.ErrorInfo] reason when negation is disabled by the schema.
	ReasonNegationNotAllowed = "FILTER_NEGATION_NOT_ALLOWED"
	// ReasonTraversalNotAllowed is the [aipstatus.ErrorInfo] reason when field traversal is disabled by the schema.
	ReasonTraversalNotAllowed = "FILTER_TRAVERSAL_NOT_ALLOWED"
	// ReasonGlobalNotAllowed is the [aipstatus.ErrorInfo] reason when bare global restrictions are disabled by the schema.
	ReasonGlobalNotAllowed = "FILTER_GLOBAL_NOT_ALLOWED"
	// ReasonWildcardNotAllowed is the [aipstatus.ErrorInfo] reason when wildcard patterns are disabled by the schema.
	ReasonWildcardNotAllowed = "FILTER_WILDCARD_NOT_ALLOWED"
	// ReasonTooManyClauses is the [aipstatus.ErrorInfo] reason when checked leaf clauses exceed the configured limit.
	ReasonTooManyClauses = "FILTER_TOO_MANY_CLAUSES"
)

var (
	// ErrInvalidSchema reports that a [Schema] definition is invalid or nil.
	ErrInvalidSchema = errors.New("filtering: invalid schema")

	// ErrUnknownField reports that a filter references a field or map key not defined by the schema.
	ErrUnknownField = errors.New("filtering: unknown field")
	// ErrUnknownFunction reports that a filter invokes a function not registered on the schema.
	ErrUnknownFunction = errors.New("filtering: unknown function")
	// ErrTypeMismatch reports that an operand, literal, or function argument type does not match what is expected.
	ErrTypeMismatch = errors.New("filtering: type mismatch")
	// ErrInvalidValue reports that a literal cannot be parsed or is not a valid value for its target type.
	ErrInvalidValue = errors.New("filtering: invalid value")
	// ErrUnsupportedOperator reports that a comparator cannot be applied to the operand type.
	ErrUnsupportedOperator = errors.New("filtering: unsupported operator")
	// ErrInvalidFunctionArgs reports that a function call has an invalid argument count or argument kind.
	ErrInvalidFunctionArgs = errors.New("filtering: invalid function arguments")
	// ErrRepeatedIndexNotAllowed reports that a filter attempts to index a specific element of a repeated field.
	ErrRepeatedIndexNotAllowed = errors.New("filtering: indexing into repeated field is not allowed")
	// ErrRepeatedTraversal reports that a filter traverses through a repeated field with a comparator other than ':'.
	ErrRepeatedTraversal = errors.New("filtering: traversal through repeated field requires has operator")
	// ErrNegationNotAllowed reports that a filter uses negation when disabled by the schema.
	ErrNegationNotAllowed = errors.New("filtering: negation is not allowed")
	// ErrTraversalNotAllowed reports that a filter uses field traversal when disabled by the schema.
	ErrTraversalNotAllowed = errors.New("filtering: field traversal is not allowed")
	// ErrGlobalNotAllowed reports that a filter uses a bare global restriction when disabled by the schema.
	ErrGlobalNotAllowed = errors.New("filtering: global restrictions are not allowed")
	// ErrWildcardNotAllowed reports that a filter uses a wildcard string pattern when disabled by the schema.
	ErrWildcardNotAllowed = errors.New("filtering: wildcards are not allowed")
	// ErrTooManyClauses reports that type checking and composite distribution exceed the configured clause limit.
	ErrTooManyClauses = errors.New("filtering: filter exceeds maximum clause count")
)

// PathStepKind classifies a single step in a resolved [FieldPath].
type PathStepKind uint8

const (
	// StepField represents a named schema field traversal step.
	StepField PathStepKind = iota + 1
	// StepMapKey represents a map, struct, or dynamic key traversal step.
	StepMapKey
)

// Valid reports whether k is [StepField] or [StepMapKey].
func (k PathStepKind) Valid() bool {
	return k == StepField || k == StepMapKey
}

// String returns "FIELD", "MAP_KEY", or "PATH_STEP_KIND(n)" for undefined values.
func (k PathStepKind) String() string {
	switch k {
	case StepField:
		return "FIELD"
	case StepMapKey:
		return "MAP_KEY"
	default:
		return "PATH_STEP_KIND(" + strconv.FormatUint(uint64(k), 10) + ")"
	}
}

// PathStep is a single resolved step in a [FieldPath].
type PathStep struct {
	kind   PathStepKind
	name   string
	field  *Field
	mapKey Value
}

// Kind returns the [PathStepKind] of s.
func (s PathStep) Kind() PathStepKind {
	return s.kind
}

// Name returns the canonical field name or raw map key name of s.
func (s PathStep) Name() string {
	return s.name
}

// Field returns the schema [*Field] for s (or the map value descriptor for a typed map key step).
func (s PathStep) Field() *Field {
	return s.field
}

// MapKey returns the typed key [Value] for a [StepMapKey] step, or a zero [Value] for [StepField].
func (s PathStep) MapKey() Value {
	return s.mapKey
}

// ValueType returns the [ValueType] resolved at s, or [TypeAny] for untyped dynamic keys.
func (s PathStep) ValueType() ValueType {
	if s.field != nil {
		return s.field.valueType
	}
	if s.kind == StepMapKey {
		return TypeAny
	}
	return TypeUnspecified
}

// String formats s for display, quoting map keys that contain filter delimiters.
func (s PathStep) String() string {
	if s.kind == StepMapKey && needsKeyQuoting(s.name) {
		var b strings.Builder
		writeQuotedString(&b, s.name)
		return b.String()
	}
	return s.name
}

func needsKeyQuoting(s string) bool {
	if s == "" {
		return true
	}
	for i := range len(s) {
		if textDelimiters[s[i]] {
			return true
		}
	}
	return false
}

// FieldPath is an immutable, resolved sequence of field and map-key steps
// anchored at a [Schema] root. Paths up to two steps are stored inline without
// heap allocation.
type FieldPath struct {
	inline [2]PathStep
	extra  []PathStep
	count  int
}

func appendFieldStep(p FieldPath, step PathStep) FieldPath {
	if p.count < len(p.inline) {
		p.inline[p.count] = step
	} else {
		p.extra = append(p.extra, step)
	}
	p.count++
	return p
}

func (p FieldPath) cloneWith(step PathStep) FieldPath {
	out := FieldPath{
		inline: p.inline,
		count:  p.count,
	}
	if len(p.extra) > 0 {
		out.extra = make([]PathStep, len(p.extra), len(p.extra)+1)
		copy(out.extra, p.extra)
	}
	return appendFieldStep(out, step)
}

func (p FieldPath) prefix(n int) FieldPath {
	if n <= 0 {
		return FieldPath{}
	}
	if n >= p.count {
		return p
	}
	out := FieldPath{count: n}
	inlineN := min(n, len(p.inline))
	for i := range inlineN {
		out.inline[i] = p.inline[i]
	}
	if n > len(p.inline) {
		out.extra = p.extra[:n-len(p.inline)]
	}
	return out
}

// Len returns the number of steps in p.
func (p FieldPath) Len() int {
	return p.count
}

// Step returns the i-th [PathStep] in p, or a zero [PathStep] if i is out of range.
func (p FieldPath) Step(i int) PathStep {
	if i < 0 || i >= p.count {
		return PathStep{}
	}
	if i < len(p.inline) {
		return p.inline[i]
	}
	return p.extra[i-len(p.inline)]
}

// Steps returns an iterator over all steps in p from root to leaf.
func (p FieldPath) Steps() iter.Seq[PathStep] {
	return func(yield func(PathStep) bool) {
		n := min(p.count, len(p.inline))
		for i := range n {
			if !yield(p.inline[i]) {
				return
			}
		}
		for _, s := range p.extra {
			if !yield(s) {
				return
			}
		}
	}
}

// Root returns the leading [PathStep] of p, or a zero [PathStep] if p is empty.
func (p FieldPath) Root() PathStep {
	return p.Step(0)
}

// Leaf returns the terminal [PathStep] of p, or a zero [PathStep] if p is empty.
func (p FieldPath) Leaf() PathStep {
	return p.Step(p.count - 1)
}

// ValueType returns the [ValueType] of the terminal step in p, or [TypeUnspecified] if empty.
func (p FieldPath) ValueType() ValueType {
	if p.count == 0 {
		return TypeUnspecified
	}
	return p.Leaf().ValueType()
}

// HasRepeated reports whether any step in p resolves to a [TypeRepeated] field.
func (p FieldPath) HasRepeated() bool {
	for i := range p.count {
		if p.Step(i).ValueType() == TypeRepeated {
			return true
		}
	}
	return false
}

func (p FieldPath) hasRepeatedAncestor() bool {
	for i := range p.count - 1 {
		if p.Step(i).ValueType() == TypeRepeated {
			return true
		}
	}
	return false
}

// HasMapKey reports whether any step in p is a [StepMapKey].
func (p FieldPath) HasMapKey() bool {
	for i := range p.count {
		if p.Step(i).kind == StepMapKey {
			return true
		}
	}
	return false
}

// HasNonPrimitiveAncestor reports whether any strict prefix of p resolves to a
// non-scalar container (message, map, repeated, struct, or any).
func (p FieldPath) HasNonPrimitiveAncestor() bool {
	for i := range p.count - 1 {
		if !p.Step(i).ValueType().IsScalar() {
			return true
		}
	}
	return false
}

// Ancestors returns an iterator over each non-primitive strict prefix [FieldPath]
// from shallowest to deepest.
func (p FieldPath) Ancestors() iter.Seq[FieldPath] {
	return func(yield func(FieldPath) bool) {
		for i := range p.count - 1 {
			if !p.Step(i).ValueType().IsScalar() {
				if !yield(p.prefix(i + 1)) {
					return
				}
			}
		}
	}
}

// String returns the canonical dot-separated representation of p.
func (p FieldPath) String() string {
	if p.count == 0 {
		return ""
	}
	if p.count == 1 {
		return p.inline[0].String()
	}
	var b strings.Builder
	for i := range p.count {
		if i > 0 {
			b.WriteByte('.')
		}
		b.WriteString(p.Step(i).String())
	}
	return b.String()
}

// CheckedExpr is the sealed interface implemented by all type-checked IR nodes
// produced by [Schema.Check] and [Schema.Parse]. Concrete nodes are immutable,
// safe for concurrent read access, and safe to call methods on when nil.
type CheckedExpr interface {
	Span() Span
	isCheckedExpr()
}

// CheckedAnd represents a type-checked conjunction (explicit "AND" or implicit sequence).
// All methods handle a nil receiver safely.
type CheckedAnd struct {
	span       Span
	isSequence bool
	inline     [2]CheckedExpr
	extra      []CheckedExpr
	count      int
}

func (*CheckedAnd) isCheckedExpr() {}

// Span returns the byte range of e in the original filter input, or a zero [Span] if e is nil.
func (e *CheckedAnd) Span() Span {
	if e == nil {
		return Span{}
	}
	return e.span
}

// IsSequence reports whether e originated from an implicit whitespace sequence rather than explicit "AND".
func (e *CheckedAnd) IsSequence() bool {
	return e != nil && e.isSequence
}

// Len returns the number of conjoined terms in e, or 0 if e is nil.
func (e *CheckedAnd) Len() int {
	if e == nil {
		return 0
	}
	return e.count
}

// Term returns the i-th conjoined term, or nil if e is nil or i is out of range.
func (e *CheckedAnd) Term(i int) CheckedExpr {
	if e == nil || i < 0 || i >= e.count {
		return nil
	}
	if i < len(e.inline) {
		return e.inline[i]
	}
	return e.extra[i-len(e.inline)]
}

// Terms returns an iterator over all conjoined terms in left-to-right order.
func (e *CheckedAnd) Terms() iter.Seq[CheckedExpr] {
	return func(yield func(CheckedExpr) bool) {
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

func (e *CheckedAnd) appendTerm(term CheckedExpr) {
	if e.count < len(e.inline) {
		e.inline[e.count] = term
	} else {
		e.extra = append(e.extra, term)
	}
	e.count++
}

// CheckedOr represents a type-checked disjunction of two or more expressions.
// All methods handle a nil receiver safely.
type CheckedOr struct {
	span   Span
	inline [2]CheckedExpr
	extra  []CheckedExpr
	count  int
}

func (*CheckedOr) isCheckedExpr() {}

// Span returns the byte range of e in the original filter input, or a zero [Span] if e is nil.
func (e *CheckedOr) Span() Span {
	if e == nil {
		return Span{}
	}
	return e.span
}

// Len returns the number of disjoined terms in e, or 0 if e is nil.
func (e *CheckedOr) Len() int {
	if e == nil {
		return 0
	}
	return e.count
}

// Term returns the i-th disjoined term, or nil if e is nil or i is out of range.
func (e *CheckedOr) Term(i int) CheckedExpr {
	if e == nil || i < 0 || i >= e.count {
		return nil
	}
	if i < len(e.inline) {
		return e.inline[i]
	}
	return e.extra[i-len(e.inline)]
}

// Terms returns an iterator over all disjoined terms in left-to-right order.
func (e *CheckedOr) Terms() iter.Seq[CheckedExpr] {
	return func(yield func(CheckedExpr) bool) {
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

func (e *CheckedOr) appendTerm(term CheckedExpr) {
	if e.count < len(e.inline) {
		e.inline[e.count] = term
	} else {
		e.extra = append(e.extra, term)
	}
	e.count++
}

// CheckedNot represents a type-checked unary negation ("NOT" or "-").
// All methods handle a nil receiver safely.
type CheckedNot struct {
	span Span
	op   NegationOp
	expr CheckedExpr
}

func (*CheckedNot) isCheckedExpr() {}

// Span returns the byte range of e in the original filter input, or a zero [Span] if e is nil.
func (e *CheckedNot) Span() Span {
	if e == nil {
		return Span{}
	}
	return e.span
}

// Op returns the [NegationOp] used to negate [CheckedNot.Expr], or 0 if e is nil.
func (e *CheckedNot) Op() NegationOp {
	if e == nil {
		return 0
	}
	return e.op
}

// Expr returns the negated inner [CheckedExpr], or nil if e is nil.
func (e *CheckedNot) Expr() CheckedExpr {
	if e == nil {
		return nil
	}
	return e.expr
}

// CheckedCompare represents a type-checked binary comparison (=, !=, <, <=, >, >=)
// between a field path or function call on the left-hand side and a typed literal,
// wildcard pattern, or function call on the right-hand side.
// All methods handle a nil receiver safely.
type CheckedCompare struct {
	span      Span
	field     FieldPath
	leftCall  *CheckedCall
	op        Comparator
	value     Value
	pattern   WildcardPattern
	rightCall *CheckedCall
}

func (*CheckedCompare) isCheckedExpr() {}

// Span returns the byte range of e in the original filter input, or a zero [Span] if e is nil.
func (e *CheckedCompare) Span() Span {
	if e == nil {
		return Span{}
	}
	return e.span
}

// Field returns the resolved left-hand side [FieldPath], or an empty [FieldPath]
// when the left-hand side is a function call or e is nil.
func (e *CheckedCompare) Field() FieldPath {
	if e == nil {
		return FieldPath{}
	}
	return e.field
}

// LeftCall returns the left-hand side [*CheckedCall] if the left-hand side is a function call.
func (e *CheckedCompare) LeftCall() *CheckedCall {
	if e == nil {
		return nil
	}
	return e.leftCall
}

// Comparator returns the binary [Comparator] of e, or [ComparatorUnspecified] if e is nil.
func (e *CheckedCompare) Comparator() Comparator {
	if e == nil {
		return ComparatorUnspecified
	}
	return e.op
}

// Value returns the typed right-hand side literal [Value], or a zero [Value] when
// the right-hand side is a function call or e is nil.
func (e *CheckedCompare) Value() Value {
	if e == nil {
		return Value{}
	}
	return e.value
}

// Pattern returns the parsed [WildcardPattern] for string equality/inequality comparisons.
func (e *CheckedCompare) Pattern() WildcardPattern {
	if e == nil {
		return WildcardPattern{}
	}
	return e.pattern
}

// RightCall returns the right-hand side [*CheckedCall] if the right-hand side is a function call.
func (e *CheckedCompare) RightCall() *CheckedCall {
	if e == nil {
		return nil
	}
	return e.rightCall
}

// HasWildcard reports whether e compares a string against a leading or trailing '*' wildcard pattern.
func (e *CheckedCompare) HasWildcard() bool {
	return e != nil && e.rightCall == nil && e.pattern.IsWildcard()
}

// HasKind classifies the resolved semantics of a ':' (has) restriction in [CheckedHas].
type HasKind uint8

const (
	// HasPresence checks whether a field, collection, message, or map key is present (for example, "r:*").
	HasPresence HasKind = iota + 1
	// HasRepeatedElement checks whether a repeated scalar field contains a matching element (for example, "r:42").
	HasRepeatedElement
	// HasRepeatedField checks whether any element of a repeated container satisfies a nested has restriction (for example, "r.foo:42").
	HasRepeatedField
	// HasMapKey checks whether a map or struct contains a specific key (for example, "m:foo").
	HasMapKey
	// HasMapValue checks whether a map entry or nested field under a map entry matches a value (for example, "m.foo:42").
	HasMapValue
	// HasStringMatch checks whether a string field contains a substring or matches a wildcard pattern.
	HasStringMatch
	// HasScalarValue checks whether a non-string scalar or dynamic field equals a typed value.
	HasScalarValue
)

// Valid reports whether k is a defined [HasKind].
func (k HasKind) Valid() bool {
	return k >= HasPresence && k <= HasScalarValue
}

// String returns the canonical uppercase name of k, or "HAS_KIND(n)" for undefined values.
func (k HasKind) String() string {
	switch k {
	case HasPresence:
		return "PRESENCE"
	case HasRepeatedElement:
		return "REPEATED_ELEMENT"
	case HasRepeatedField:
		return "REPEATED_FIELD"
	case HasMapKey:
		return "MAP_KEY"
	case HasMapValue:
		return "MAP_VALUE"
	case HasStringMatch:
		return "STRING_MATCH"
	case HasScalarValue:
		return "SCALAR_VALUE"
	default:
		return "HAS_KIND(" + strconv.FormatUint(uint64(k), 10) + ")"
	}
}

// CheckedHas represents a type-checked ':' (has) presence or containment restriction.
// All methods handle a nil receiver safely.
type CheckedHas struct {
	span    Span
	kind    HasKind
	field   FieldPath
	value   Value
	pattern WildcardPattern
}

func (*CheckedHas) isCheckedExpr() {}

// Span returns the byte range of e in the original filter input, or a zero [Span] if e is nil.
func (e *CheckedHas) Span() Span {
	if e == nil {
		return Span{}
	}
	return e.span
}

// Kind returns the resolved [HasKind] of e, or 0 if e is nil.
func (e *CheckedHas) Kind() HasKind {
	if e == nil {
		return 0
	}
	return e.kind
}

// IsPresence reports whether e is a [HasPresence] check.
func (e *CheckedHas) IsPresence() bool {
	return e != nil && e.kind == HasPresence
}

// Field returns the resolved target [FieldPath] of e, or an empty [FieldPath] if e is nil.
func (e *CheckedHas) Field() FieldPath {
	if e == nil {
		return FieldPath{}
	}
	return e.field
}

// Value returns the typed right-hand side [Value] of e, or a zero [Value] for [HasPresence] or nil e.
func (e *CheckedHas) Value() Value {
	if e == nil {
		return Value{}
	}
	return e.value
}

// Pattern returns the parsed [WildcardPattern] for string-matching has restrictions.
func (e *CheckedHas) Pattern() WildcardPattern {
	if e == nil {
		return WildcardPattern{}
	}
	return e.pattern
}

// HasWildcard reports whether e matches against a leading or trailing '*' wildcard pattern.
func (e *CheckedHas) HasWildcard() bool {
	return e != nil && e.pattern.IsWildcard()
}

// CheckedArgKind classifies a resolved argument in a [CheckedCall].
type CheckedArgKind uint8

const (
	// CheckedArgField indicates the argument resolves to a [FieldPath].
	CheckedArgField CheckedArgKind = iota + 1
	// CheckedArgValue indicates the argument resolves to a typed literal [Value].
	CheckedArgValue
	// CheckedArgCall indicates the argument is a nested [*CheckedCall].
	CheckedArgCall
)

// Valid reports whether k is a defined [CheckedArgKind].
func (k CheckedArgKind) Valid() bool {
	return k >= CheckedArgField && k <= CheckedArgCall
}

// String returns "FIELD", "VALUE", "CALL", or "CHECKED_ARG_KIND(n)" for undefined values.
func (k CheckedArgKind) String() string {
	switch k {
	case CheckedArgField:
		return "FIELD"
	case CheckedArgValue:
		return "VALUE"
	case CheckedArgCall:
		return "CALL"
	default:
		return "CHECKED_ARG_KIND(" + strconv.FormatUint(uint64(k), 10) + ")"
	}
}

// CheckedArg represents a single type-checked argument passed to a [CheckedCall].
type CheckedArg struct {
	kind  CheckedArgKind
	field FieldPath
	value Value
	call  *CheckedCall
	span  Span
}

// Kind returns the [CheckedArgKind] of a.
func (a CheckedArg) Kind() CheckedArgKind {
	return a.kind
}

// Field returns the resolved [FieldPath] when Kind is [CheckedArgField].
func (a CheckedArg) Field() FieldPath {
	return a.field
}

// Value returns the typed literal [Value] when Kind is [CheckedArgValue].
func (a CheckedArg) Value() Value {
	return a.value
}

// Call returns the nested [*CheckedCall] when Kind is [CheckedArgCall].
func (a CheckedArg) Call() *CheckedCall {
	return a.call
}

// Span returns the byte range of a in the original filter input.
func (a CheckedArg) Span() Span {
	return a.span
}

// ValueType returns the resolved [ValueType] of a.
func (a CheckedArg) ValueType() ValueType {
	switch a.kind {
	case CheckedArgField:
		return a.field.ValueType()
	case CheckedArgValue:
		return a.value.Type()
	case CheckedArgCall:
		return a.call.ReturnType()
	default:
		return TypeUnspecified
	}
}

// CheckedCall represents a type-checked function invocation, either as a standalone
// boolean predicate or as an operand in a [CheckedCompare] or parent [CheckedCall].
// All methods handle a nil receiver safely.
type CheckedCall struct {
	span   Span
	fn     *Function
	inline [2]CheckedArg
	extra  []CheckedArg
	count  int
}

func (*CheckedCall) isCheckedExpr() {}

// Span returns the byte range of e in the original filter input, or a zero [Span] if e is nil.
func (e *CheckedCall) Span() Span {
	if e == nil {
		return Span{}
	}
	return e.span
}

// Function returns the schema [*Function] descriptor bound to e, or nil if e is nil.
func (e *CheckedCall) Function() *Function {
	if e == nil {
		return nil
	}
	return e.fn
}

// Name returns the registered function name of e, or "" if e is nil.
func (e *CheckedCall) Name() string {
	if e == nil || e.fn == nil {
		return ""
	}
	return e.fn.name
}

// ReturnType returns the return [ValueType] of e, or [TypeUnspecified] if e is nil.
func (e *CheckedCall) ReturnType() ValueType {
	if e == nil || e.fn == nil {
		return TypeUnspecified
	}
	return e.fn.returnType
}

// ArgLen returns the number of arguments in e, or 0 if e is nil.
func (e *CheckedCall) ArgLen() int {
	if e == nil {
		return 0
	}
	return e.count
}

// Arg returns the i-th [CheckedArg] of e, or a zero [CheckedArg] if out of range.
func (e *CheckedCall) Arg(i int) CheckedArg {
	if e == nil || i < 0 || i >= e.count {
		return CheckedArg{}
	}
	if i < len(e.inline) {
		return e.inline[i]
	}
	return e.extra[i-len(e.inline)]
}

// Args returns an iterator over all arguments of e in left-to-right order.
func (e *CheckedCall) Args() iter.Seq[CheckedArg] {
	return func(yield func(CheckedArg) bool) {
		if e == nil {
			return
		}
		n := min(e.count, len(e.inline))
		for i := range n {
			if !yield(e.inline[i]) {
				return
			}
		}
		for _, a := range e.extra {
			if !yield(a) {
				return
			}
		}
	}
}

func (e *CheckedCall) appendArg(arg CheckedArg) {
	if e.count < len(e.inline) {
		e.inline[e.count] = arg
	} else {
		e.extra = append(e.extra, arg)
	}
	e.count++
}

// CheckedGlobal represents a type-checked bare literal global restriction searched
// across configured or default searchable fields of the [Schema].
// All methods handle a nil receiver safely.
type CheckedGlobal struct {
	span    Span
	raw     string
	quoted  bool
	pattern WildcardPattern
}

func (*CheckedGlobal) isCheckedExpr() {}

// Span returns the byte range of e in the original filter input, or a zero [Span] if e is nil.
func (e *CheckedGlobal) Span() Span {
	if e == nil {
		return Span{}
	}
	return e.span
}

// Value returns the unescaped search term of e, or "" if e is nil.
func (e *CheckedGlobal) Value() string {
	if e == nil {
		return ""
	}
	return e.raw
}

// Quoted reports whether e originated from a quoted string literal.
func (e *CheckedGlobal) Quoted() bool {
	return e != nil && e.quoted
}

// Pattern returns the parsed [WildcardPattern] of e.
func (e *CheckedGlobal) Pattern() WildcardPattern {
	if e == nil {
		return WildcardPattern{}
	}
	return e.pattern
}

// HasWildcard reports whether e contains a leading or trailing '*' wildcard pattern.
func (e *CheckedGlobal) HasWildcard() bool {
	return e != nil && e.pattern.IsWildcard()
}

// Filter is an immutable, schema-validated filter produced by [Schema.Check] or
// [Schema.Parse]. Filter values are safe for concurrent read and
// [Filter.Evaluate] access, and all methods handle a nil receiver safely.
type Filter struct {
	schema *Schema
	ast    Expr
	root   CheckedExpr
	source string
}

// IsEmpty reports whether f is nil or represents an empty filter matching all items.
func (f *Filter) IsEmpty() bool {
	return f == nil || f.root == nil
}

// Root returns the root [CheckedExpr] of f, or nil if f is nil or empty.
func (f *Filter) Root() CheckedExpr {
	if f == nil {
		return nil
	}
	return f.root
}

// Schema returns the [*Schema] against which f was checked, or nil if f is nil.
func (f *Filter) Schema() *Schema {
	if f == nil {
		return nil
	}
	return f.schema
}

// AST returns the original parsed [Expr] of f, or nil if f is nil or empty.
func (f *Filter) AST() Expr {
	if f == nil {
		return nil
	}
	return f.ast
}

// Source returns the filter source string supplied to [Schema.Parse] or
// [ParseOptions.Source], or "" if none.
func (f *Filter) Source() string {
	if f == nil {
		return ""
	}
	return f.source
}

// String returns the canonical formatted filter string of f, or "" if f is nil or empty.
func (f *Filter) String() string {
	if f == nil || f.ast == nil {
		return ""
	}
	return Format(f.ast)
}

type checkConfig struct {
	errCfg     errorConfig
	source     string
	hasSource  bool
	maxClauses int
}

func defaultCheckConfig() checkConfig {
	return checkConfig{
		maxClauses: DefaultMaxClauses,
	}
}

// Check validates a parsed AST expr against s and produces an immutable [*Filter].
//
// A nil expr is valid and produces an empty [*Filter]. Passing invalid options
// or more than one [ParseOptions] returns an error wrapping [ErrInvalidOption].
// Calling Check on a nil [*Schema] returns an error wrapping [ErrInvalidSchema].
// Semantic validation failures return an [*aipstatus.Error] with
// [aipstatus.CodeInvalidArgument].
func (s *Schema) Check(expr Expr, opts ...ParseOptions) (*Filter, error) {
	_, cfg, err := buildParseOptions(opts)
	if err != nil {
		return nil, err
	}
	return checkWithConfig(expr, s, cfg)
}

// MustCheck calls [Schema.Check] and panics if checking fails.
func (s *Schema) MustCheck(expr Expr, opts ...ParseOptions) *Filter {
	f, err := s.Check(expr, opts...)
	if err != nil {
		panic(err)
	}
	return f
}

// Parse parses input and validates it against s in a single call, returning an
// immutable [*Filter]. Empty or whitespace-only inputs produce an empty [*Filter].
//
// Passing invalid options or more than one [ParseOptions] returns an error
// wrapping [ErrInvalidOption]. Calling Parse on a nil [*Schema] returns an error
// wrapping [ErrInvalidSchema]. Syntax, limit, or semantic failures return an
// [*aipstatus.Error] with [aipstatus.CodeInvalidArgument] and source position
// metadata.
func (s *Schema) Parse(input string, opts ...ParseOptions) (*Filter, error) {
	pCfg, cCfg, err := buildParseOptions(opts)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return nil, fmt.Errorf("%w: schema must not be nil", ErrInvalidSchema)
	}
	expr, err := parseWithConfig(input, pCfg)
	if err != nil {
		return nil, err
	}
	cCfg.source = input
	cCfg.hasSource = true
	return checkWithConfig(expr, s, cCfg)
}

// MustParse calls [Schema.Parse] and panics if parsing or checking fails.
func (s *Schema) MustParse(input string, opts ...ParseOptions) *Filter {
	f, err := s.Parse(input, opts...)
	if err != nil {
		panic(err)
	}
	return f
}

func checkWithConfig(expr Expr, schema *Schema, cfg checkConfig) (*Filter, error) {
	if schema == nil {
		return nil, fmt.Errorf("%w: schema must not be nil", ErrInvalidSchema)
	}
	if expr == nil {
		return &Filter{
			schema: schema,
			source: cfg.source,
		}, nil
	}
	c := checker{
		schema: schema,
		cfg:    cfg,
	}
	root, err := c.checkExpr(expr)
	if err != nil {
		return nil, err
	}
	return &Filter{
		schema: schema,
		ast:    expr,
		root:   root,
		source: cfg.source,
	}, nil
}

type checker struct {
	schema  *Schema
	cfg     checkConfig
	clauses int
}

func (c *checker) checkErr(span Span, reason string, cause error, message string, extra map[string]string) error {
	var meta map[string]string
	if len(extra) > 0 || c.cfg.hasSource {
		meta = make(map[string]string, len(extra)+3)
		maps.Copy(meta, extra)
		if c.cfg.hasSource {
			pos := PositionAt(c.cfg.source, span.Start)
			meta["offset"] = strconv.Itoa(pos.Offset)
			meta["line"] = strconv.Itoa(pos.Line)
			meta["column"] = strconv.Itoa(pos.Column)
		}
	}
	return c.cfg.errCfg.newError(reason, cause, message, meta)
}

func (c *checker) countClause(span Span) error {
	if c.clauses >= c.cfg.maxClauses {
		return c.checkErr(
			span,
			ReasonTooManyClauses,
			ErrTooManyClauses,
			fmt.Sprintf("filter exceeds maximum clause count of %d", c.cfg.maxClauses),
			map[string]string{"max_clauses": strconv.Itoa(c.cfg.maxClauses)},
		)
	}
	c.clauses++
	return nil
}

func (c *checker) checkExpr(expr Expr) (CheckedExpr, error) {
	switch e := expr.(type) {
	case *AndExpr:
		return c.checkConjunction(e.Span(), false, e.Len(), e.Term)
	case *SequenceExpr:
		return c.checkConjunction(e.Span(), true, e.Len(), e.Term)
	case *OrExpr:
		return c.checkDisjunction(e.Span(), e.Len(), e.Term)
	case *NotExpr:
		return c.checkNot(e)
	case *CompositeExpr:
		return c.checkExpr(e.Expr())
	case *RestrictionExpr:
		return c.checkRestriction(e)
	default:
		return nil, c.checkErr(Span{}, ReasonInvalidSyntax, ErrInvalidSyntax, fmt.Sprintf("unexpected AST node %T", expr), nil)
	}
}

func (c *checker) checkConjunction(span Span, isSeq bool, n int, at func(int) Expr) (CheckedExpr, error) {
	node := &CheckedAnd{span: span, isSequence: isSeq}
	for i := range n {
		term, err := c.checkExpr(at(i))
		if err != nil {
			return nil, err
		}
		node.appendTerm(term)
	}
	return node, nil
}

func (c *checker) checkDisjunction(span Span, n int, at func(int) Expr) (CheckedExpr, error) {
	node := &CheckedOr{span: span}
	for i := range n {
		term, err := c.checkExpr(at(i))
		if err != nil {
			return nil, err
		}
		node.appendTerm(term)
	}
	return node, nil
}

func (c *checker) checkNot(e *NotExpr) (CheckedExpr, error) {
	if !c.schema.NegationEnabled() {
		return nil, c.checkErr(
			e.Span(),
			ReasonNegationNotAllowed,
			ErrNegationNotAllowed,
			"negation is not allowed by schema",
			nil,
		)
	}
	inner, err := c.checkExpr(e.Expr())
	if err != nil {
		return nil, err
	}
	return &CheckedNot{
		span: e.Span(),
		op:   e.Op(),
		expr: inner,
	}, nil
}

func (c *checker) checkRestriction(e *RestrictionExpr) (CheckedExpr, error) {
	if e.IsGlobal() {
		return c.checkGlobalRestriction(e)
	}
	return c.checkBinaryRestriction(e.Span(), e.Comparable(), e.Comparator(), e.Arg())
}

func (c *checker) checkGlobalRestriction(e *RestrictionExpr) (CheckedExpr, error) {
	switch lhs := e.Comparable().(type) {
	case *CallExpr:
		call, err := c.checkCall(lhs)
		if err != nil {
			return nil, err
		}
		if call.ReturnType() != TypeBool && call.ReturnType() != TypeAny {
			return nil, c.checkErr(
				lhs.Span(),
				ReasonTypeMismatch,
				ErrTypeMismatch,
				fmt.Sprintf("function %q returns %s, expected BOOL", call.Name(), call.ReturnType()),
				map[string]string{"function": call.Name()},
			)
		}
		if err := c.countClause(e.Span()); err != nil {
			return nil, err
		}
		return call, nil
	case *MemberExpr:
		if !c.schema.GlobalRestrictionsEnabled() {
			return nil, c.checkErr(
				e.Span(),
				ReasonGlobalNotAllowed,
				ErrGlobalNotAllowed,
				"global restrictions are not allowed by schema",
				nil,
			)
		}
		raw, quoted, ok := extractMemberLiteral(lhs)
		if !ok {
			return nil, c.checkErr(
				lhs.Span(),
				ReasonInvalidValue,
				ErrInvalidValue,
				"invalid global restriction literal",
				nil,
			)
		}
		pat := ParseWildcard(raw)
		if pat.IsWildcard() && !c.schema.WildcardsEnabled() {
			return nil, c.checkErr(
				lhs.Span(),
				ReasonWildcardNotAllowed,
				ErrWildcardNotAllowed,
				"wildcards are not allowed by schema",
				nil,
			)
		}
		if err := c.countClause(e.Span()); err != nil {
			return nil, err
		}
		return &CheckedGlobal{
			span:    e.Span(),
			raw:     raw,
			quoted:  quoted,
			pattern: pat,
		}, nil
	default:
		return nil, c.checkErr(e.Span(), ReasonInvalidSyntax, ErrInvalidSyntax, "unsupported global restriction", nil)
	}
}

func (c *checker) checkBinaryRestriction(span Span, lhs Comparable, op Comparator, arg Arg) (CheckedExpr, error) {
	if comp, ok := arg.(*CompositeExpr); ok {
		return c.distributeComposite(span, lhs, op, comp.Expr())
	}
	switch left := lhs.(type) {
	case *MemberExpr:
		return c.checkFieldRestriction(span, left, op, arg)
	case *CallExpr:
		return c.checkCallRestriction(span, left, op, arg)
	default:
		return nil, c.checkErr(span, ReasonInvalidSyntax, ErrInvalidSyntax, "unsupported restriction left-hand side", nil)
	}
}

func (c *checker) distributeComposite(span Span, lhs Comparable, op Comparator, inner Expr) (CheckedExpr, error) {
	switch e := inner.(type) {
	case *AndExpr:
		node := &CheckedAnd{span: span, isSequence: false}
		for i := range e.Len() {
			term, err := c.distributeComposite(span, lhs, op, e.Term(i))
			if err != nil {
				return nil, err
			}
			node.appendTerm(term)
		}
		return node, nil
	case *SequenceExpr:
		node := &CheckedAnd{span: span, isSequence: true}
		for i := range e.Len() {
			term, err := c.distributeComposite(span, lhs, op, e.Term(i))
			if err != nil {
				return nil, err
			}
			node.appendTerm(term)
		}
		return node, nil
	case *OrExpr:
		node := &CheckedOr{span: span}
		for i := range e.Len() {
			term, err := c.distributeComposite(span, lhs, op, e.Term(i))
			if err != nil {
				return nil, err
			}
			node.appendTerm(term)
		}
		return node, nil
	case *NotExpr:
		if !c.schema.NegationEnabled() {
			return nil, c.checkErr(
				e.Span(),
				ReasonNegationNotAllowed,
				ErrNegationNotAllowed,
				"negation is not allowed by schema",
				nil,
			)
		}
		sub, err := c.distributeComposite(span, lhs, op, e.Expr())
		if err != nil {
			return nil, err
		}
		return &CheckedNot{span: e.Span(), op: e.Op(), expr: sub}, nil
	case *CompositeExpr:
		return c.distributeComposite(span, lhs, op, e.Expr())
	case *RestrictionExpr:
		if e.IsGlobal() {
			return c.checkBinaryRestriction(e.Span(), lhs, op, e.Comparable())
		}
		return c.distributeNestedRestriction(span, lhs, op, e)
	default:
		return nil, c.checkErr(span, ReasonInvalidSyntax, ErrInvalidSyntax, "unsupported composite restriction term", nil)
	}
}

func (c *checker) distributeNestedRestriction(span Span, lhs Comparable, op Comparator, inner *RestrictionExpr) (CheckedExpr, error) {
	if op != ComparatorHas {
		return nil, c.checkErr(
			inner.Span(),
			ReasonUnsupportedOperator,
			ErrUnsupportedOperator,
			fmt.Sprintf("nested restriction inside composite requires ':' operator, got %s", op),
			map[string]string{"operator": op.String()},
		)
	}
	lhsMem, ok := lhs.(*MemberExpr)
	if !ok {
		return nil, c.checkErr(
			inner.Span(),
			ReasonInvalidSyntax,
			ErrInvalidSyntax,
			"nested restriction requires a field path on the left-hand side",
			nil,
		)
	}
	innerMem, ok := inner.Comparable().(*MemberExpr)
	if !ok {
		return nil, c.checkErr(
			inner.Span(),
			ReasonInvalidSyntax,
			ErrInvalidSyntax,
			"nested restriction requires a field path",
			nil,
		)
	}
	combined := concatMemberExpr(lhsMem, innerMem)
	return c.checkBinaryRestriction(span, combined, inner.Comparator(), inner.Arg())
}

func concatMemberExpr(prefix, suffix *MemberExpr) *MemberExpr {
	var segs segmentList
	for i := range prefix.Len() {
		segs.append(prefix.Segment(i))
	}
	for i := range suffix.Len() {
		segs.append(suffix.Segment(i))
	}
	return &MemberExpr{
		span:   Span{Start: prefix.Span().Start, End: suffix.Span().End},
		inline: segs.inline,
		extra:  segs.extra,
		count:  segs.count,
	}
}

func (c *checker) checkFieldRestriction(span Span, lhs *MemberExpr, op Comparator, arg Arg) (CheckedExpr, error) {
	fp, err := c.resolveFieldPath(lhs, op == ComparatorHas)
	if err != nil {
		return nil, err
	}
	if op == ComparatorHas {
		return c.checkHas(span, fp, arg)
	}
	if fp.hasRepeatedAncestor() {
		return nil, c.checkErr(
			lhs.Span(),
			ReasonRepeatedTraversal,
			ErrRepeatedTraversal,
			fmt.Sprintf("traversal through repeated field %q requires ':' operator", fp.String()),
			map[string]string{"field": fp.String(), "operator": op.String()},
		)
	}
	return c.checkFieldCompare(span, fp, op, arg)
}

func (c *checker) checkHas(span Span, fp FieldPath, arg Arg) (CheckedExpr, error) {
	rhsMem, ok := arg.(*MemberExpr)
	if !ok {
		return nil, c.checkErr(
			arg.Span(),
			ReasonUnsupportedOperator,
			ErrUnsupportedOperator,
			"right-hand side of ':' must be a literal value or '*'",
			map[string]string{"operator": ":"},
		)
	}

	if isUnquotedStar(rhsMem) {
		if err := c.countClause(span); err != nil {
			return nil, err
		}
		return &CheckedHas{
			span:  span,
			kind:  HasPresence,
			field: fp,
		}, nil
	}

	leaf := fp.Leaf()
	leafType := leaf.ValueType()

	if leafType == TypeMessage && !fp.hasRepeatedAncestor() {
		return c.checkMessageFieldPresence(span, fp, rhsMem)
	}

	if fp.HasRepeated() {
		return c.checkRepeatedHas(span, fp, rhsMem)
	}

	switch leafType {
	case TypeMap, TypeStruct:
		return c.checkMapKeyHas(span, fp, leaf.Field(), rhsMem)
	case TypeString:
		val, pat, err := c.parseStringWithWildcard(rhsMem)
		if err != nil {
			return nil, err
		}
		kind := HasStringMatch
		if fp.HasMapKey() {
			kind = HasMapValue
		}
		if err := c.countClause(span); err != nil {
			return nil, err
		}
		return &CheckedHas{
			span:    span,
			kind:    kind,
			field:   fp,
			value:   val,
			pattern: pat,
		}, nil
	default:
		val, pat, err := c.parseLiteralForField(leaf.Field(), leafType, rhsMem, true)
		if err != nil {
			return nil, err
		}
		kind := HasScalarValue
		if fp.HasMapKey() {
			kind = HasMapValue
		}
		if err := c.countClause(span); err != nil {
			return nil, err
		}
		return &CheckedHas{
			span:    span,
			kind:    kind,
			field:   fp,
			value:   val,
			pattern: pat,
		}, nil
	}
}

func (c *checker) checkMessageFieldPresence(span Span, fp FieldPath, rhs *MemberExpr) (CheckedExpr, error) {
	if rhs.Len() != 1 || rhs.Value().Quoted() {
		return nil, c.checkErr(
			rhs.Span(),
			ReasonInvalidValue,
			ErrInvalidValue,
			fmt.Sprintf("message field %q expects a child field name or '*'", fp.String()),
			map[string]string{"field": fp.String()},
		)
	}
	msgField := fp.Leaf().Field()
	childName := rhs.Value().Value()
	child, ok := msgField.Child(childName)
	if !ok {
		return nil, c.checkErr(
			rhs.Span(),
			ReasonUnknownField,
			ErrUnknownField,
			fmt.Sprintf("unknown field %q on %q", childName, fp.String()),
			map[string]string{"field": fp.String() + "." + childName},
		)
	}
	fullPath := fp.cloneWith(PathStep{kind: StepField, name: child.name, field: child})
	if err := c.countClause(span); err != nil {
		return nil, err
	}
	return &CheckedHas{
		span:  span,
		kind:  HasPresence,
		field: fullPath,
	}, nil
}

func (c *checker) checkRepeatedHas(span Span, fp FieldPath, rhs *MemberExpr) (CheckedExpr, error) {
	leaf := fp.Leaf()
	leafType := leaf.ValueType()
	isElement := leafType == TypeRepeated && !fp.hasRepeatedAncestor()
	kind := HasRepeatedField
	if isElement {
		kind = HasRepeatedElement
	}

	var targetField *Field
	var targetType ValueType
	switch leafType {
	case TypeRepeated:
		targetField = leaf.Field().Elem()
		targetType = targetField.Type()
	case TypeMap:
		return c.checkMapKeyHasWithKind(span, fp, leaf.Field(), rhs, HasRepeatedField)
	case TypeStruct:
		return c.checkMapKeyHasWithKind(span, fp, leaf.Field(), rhs, HasRepeatedField)
	case TypeMessage:
		return c.checkRepeatedMessageFieldPresence(span, fp, rhs)
	default:
		targetField = leaf.Field()
		targetType = leafType
	}

	if targetType == TypeMessage || targetType == TypeStruct {
		return nil, c.checkErr(
			rhs.Span(),
			ReasonTypeMismatch,
			ErrTypeMismatch,
			fmt.Sprintf("cannot match repeated %s field %q against scalar value; traverse a child field or use '*'", targetType, fp.String()),
			map[string]string{"field": fp.String()},
		)
	}

	val, pat, err := c.parseLiteralForField(targetField, targetType, rhs, true)
	if err != nil {
		return nil, err
	}
	if err := c.countClause(span); err != nil {
		return nil, err
	}
	return &CheckedHas{
		span:    span,
		kind:    kind,
		field:   fp,
		value:   val,
		pattern: pat,
	}, nil
}

func (c *checker) checkRepeatedMessageFieldPresence(span Span, fp FieldPath, rhs *MemberExpr) (CheckedExpr, error) {
	if rhs.Len() != 1 || rhs.Value().Quoted() {
		return nil, c.checkErr(
			rhs.Span(),
			ReasonInvalidValue,
			ErrInvalidValue,
			fmt.Sprintf("message field %q expects a child field name or '*'", fp.String()),
			map[string]string{"field": fp.String()},
		)
	}
	childName := rhs.Value().Value()
	child, ok := fp.Leaf().Field().Child(childName)
	if !ok {
		return nil, c.checkErr(
			rhs.Span(),
			ReasonUnknownField,
			ErrUnknownField,
			fmt.Sprintf("unknown field %q on %q", childName, fp.String()),
			map[string]string{"field": fp.String() + "." + childName},
		)
	}
	fullPath := fp.cloneWith(PathStep{kind: StepField, name: child.name, field: child})
	if err := c.countClause(span); err != nil {
		return nil, err
	}
	return &CheckedHas{
		span:  span,
		kind:  HasPresence,
		field: fullPath,
	}, nil
}

func (c *checker) checkMapKeyHas(span Span, fp FieldPath, mapField *Field, rhs *MemberExpr) (CheckedExpr, error) {
	return c.checkMapKeyHasWithKind(span, fp, mapField, rhs, HasMapKey)
}

func (c *checker) checkMapKeyHasWithKind(span Span, fp FieldPath, mapField *Field, rhs *MemberExpr, kind HasKind) (CheckedExpr, error) {
	keyType := TypeString
	if mapField != nil && mapField.valueType == TypeMap {
		keyType = mapField.keyType
	}
	val, raw, err := c.parseMapKeyMember(rhs, keyType)
	if err != nil {
		return nil, err
	}
	if mapField != nil && mapField.hasMapKeys && !mapField.HasMapKey(raw) && !c.schema.UndefinedMapKeys() {
		return nil, c.checkErr(
			rhs.Span(),
			ReasonUnknownField,
			ErrUnknownField,
			fmt.Sprintf("unknown map key %q on field %q", raw, fp.String()),
			map[string]string{"field": fp.String()},
		)
	}
	if err := c.countClause(span); err != nil {
		return nil, err
	}
	return &CheckedHas{
		span:  span,
		kind:  kind,
		field: fp,
		value: val,
	}, nil
}

func (c *checker) checkFieldCompare(span Span, fp FieldPath, op Comparator, arg Arg) (CheckedExpr, error) {
	leaf := fp.Leaf()
	leafType := leaf.ValueType()

	if call, ok := arg.(*CallExpr); ok {
		return c.checkFieldCompareCall(span, fp, leafType, op, call)
	}

	rhsMem, ok := arg.(*MemberExpr)
	if !ok {
		return nil, c.checkErr(arg.Span(), ReasonInvalidSyntax, ErrInvalidSyntax, "unsupported comparison right-hand side", nil)
	}

	if isUnquotedNull(rhsMem) {
		return c.checkNullCompare(span, fp, nil, leafType, op, rhsMem.Span())
	}

	if err := c.validateComparatorForType(span, leafType, op); err != nil {
		return nil, err
	}

	allowWildcard := op == ComparatorEquals || op == ComparatorNotEquals
	val, pat, err := c.parseLiteralForField(leaf.Field(), leafType, rhsMem, allowWildcard)
	if err != nil {
		return nil, err
	}
	if leafType == TypeAny {
		if err := c.validateComparatorForType(span, val.Type(), op); err != nil {
			return nil, err
		}
	}
	if err := c.countClause(span); err != nil {
		return nil, err
	}
	return &CheckedCompare{
		span:    span,
		field:   fp,
		op:      op,
		value:   val,
		pattern: pat,
	}, nil
}

func (c *checker) checkFieldCompareCall(span Span, fp FieldPath, leafType ValueType, op Comparator, callExpr *CallExpr) (CheckedExpr, error) {
	if err := c.validateComparatorForType(span, leafType, op); err != nil {
		return nil, err
	}
	call, err := c.checkCall(callExpr)
	if err != nil {
		return nil, err
	}
	if !typesCompatible(leafType, call.ReturnType()) {
		return nil, c.checkErr(
			callExpr.Span(),
			ReasonTypeMismatch,
			ErrTypeMismatch,
			fmt.Sprintf("cannot compare %s field %q with function %q returning %s", leafType, fp.String(), call.Name(), call.ReturnType()),
			map[string]string{"field": fp.String(), "function": call.Name()},
		)
	}
	if leafType == TypeAny {
		if err := c.validateComparatorForType(span, call.ReturnType(), op); err != nil {
			return nil, err
		}
	}
	if err := c.countClause(span); err != nil {
		return nil, err
	}
	return &CheckedCompare{
		span:      span,
		field:     fp,
		op:        op,
		rightCall: call,
	}, nil
}

func (c *checker) checkCallRestriction(span Span, lhsCall *CallExpr, op Comparator, arg Arg) (CheckedExpr, error) {
	if op == ComparatorHas {
		return nil, c.checkErr(
			span,
			ReasonUnsupportedOperator,
			ErrUnsupportedOperator,
			"':' operator is not supported on function calls",
			map[string]string{"operator": ":"},
		)
	}
	left, err := c.checkCall(lhsCall)
	if err != nil {
		return nil, err
	}
	retType := left.ReturnType()

	if rightCallExpr, ok := arg.(*CallExpr); ok {
		return c.checkCallCompareCall(span, left, op, rightCallExpr)
	}

	rhsMem, ok := arg.(*MemberExpr)
	if !ok {
		return nil, c.checkErr(arg.Span(), ReasonInvalidSyntax, ErrInvalidSyntax, "unsupported comparison right-hand side", nil)
	}

	if isUnquotedNull(rhsMem) {
		return c.checkNullCompare(span, FieldPath{}, left, retType, op, rhsMem.Span())
	}

	if err := c.validateComparatorForType(span, retType, op); err != nil {
		return nil, err
	}
	allowWildcard := op == ComparatorEquals || op == ComparatorNotEquals
	val, pat, err := c.parseLiteralForField(nil, retType, rhsMem, allowWildcard)
	if err != nil {
		return nil, err
	}
	if retType == TypeAny {
		if err := c.validateComparatorForType(span, val.Type(), op); err != nil {
			return nil, err
		}
	}
	if err := c.countClause(span); err != nil {
		return nil, err
	}
	return &CheckedCompare{
		span:     span,
		leftCall: left,
		op:       op,
		value:    val,
		pattern:  pat,
	}, nil
}

func (c *checker) checkCallCompareCall(span Span, left *CheckedCall, op Comparator, rightCallExpr *CallExpr) (CheckedExpr, error) {
	retType := left.ReturnType()
	if err := c.validateComparatorForType(span, retType, op); err != nil {
		return nil, err
	}
	right, err := c.checkCall(rightCallExpr)
	if err != nil {
		return nil, err
	}
	if !typesCompatible(retType, right.ReturnType()) {
		return nil, c.checkErr(
			rightCallExpr.Span(),
			ReasonTypeMismatch,
			ErrTypeMismatch,
			fmt.Sprintf("cannot compare function %q (%s) with function %q (%s)", left.Name(), retType, right.Name(), right.ReturnType()),
			map[string]string{"function": left.Name()},
		)
	}
	if retType == TypeAny {
		if err := c.validateComparatorForType(span, right.ReturnType(), op); err != nil {
			return nil, err
		}
	}
	if err := c.countClause(span); err != nil {
		return nil, err
	}
	return &CheckedCompare{
		span:      span,
		leftCall:  left,
		op:        op,
		rightCall: right,
	}, nil
}

func (c *checker) checkNullCompare(span Span, fp FieldPath, leftCall *CheckedCall, lhsType ValueType, op Comparator, rhsSpan Span) (CheckedExpr, error) {
	if op != ComparatorEquals && op != ComparatorNotEquals {
		return nil, c.checkErr(
			rhsSpan,
			ReasonUnsupportedOperator,
			ErrUnsupportedOperator,
			fmt.Sprintf("operator %s is not supported with null", op),
			map[string]string{"operator": op.String()},
		)
	}
	if lhsType == TypeRepeated || lhsType == TypeMap {
		return nil, c.checkErr(
			span,
			ReasonUnsupportedOperator,
			ErrUnsupportedOperator,
			fmt.Sprintf("operator %s is not supported on %s field; use ':'", op, lhsType),
			map[string]string{"operator": op.String()},
		)
	}
	if err := c.countClause(span); err != nil {
		return nil, err
	}
	return &CheckedCompare{
		span:     span,
		field:    fp,
		leftCall: leftCall,
		op:       op,
		value:    NullValue(),
	}, nil
}

func (c *checker) validateComparatorForType(span Span, t ValueType, op Comparator) error {
	switch t {
	case TypeRepeated, TypeMap, TypeMessage, TypeStruct:
		return c.checkErr(
			span,
			ReasonUnsupportedOperator,
			ErrUnsupportedOperator,
			fmt.Sprintf("operator %s is not supported on %s field", op, t),
			map[string]string{"operator": op.String()},
		)
	case TypeBool:
		if isOrderingOp(op) && !c.schema.BoolOrderingEnabled() {
			return c.checkErr(
				span,
				ReasonUnsupportedOperator,
				ErrUnsupportedOperator,
				fmt.Sprintf("ordering operator %s is not allowed on BOOL field", op),
				map[string]string{"operator": op.String()},
			)
		}
		return nil
	case TypeEnum:
		if isOrderingOp(op) && !c.schema.EnumOrderingEnabled() {
			return c.checkErr(
				span,
				ReasonUnsupportedOperator,
				ErrUnsupportedOperator,
				fmt.Sprintf("ordering operator %s is not allowed on ENUM field", op),
				map[string]string{"operator": op.String()},
			)
		}
		return nil
	default:
		return nil
	}
}

func isOrderingOp(op Comparator) bool {
	switch op {
	case ComparatorLessThan, ComparatorLessEquals, ComparatorGreaterThan, ComparatorGreaterEquals:
		return true
	default:
		return false
	}
}

func typesCompatible(a, b ValueType) bool {
	if a == TypeAny || b == TypeAny {
		return true
	}
	return a == b
}

func (c *checker) resolveFieldPath(mem *MemberExpr, allowRepeatedTraversal bool) (FieldPath, error) {
	if mem.Len() == 0 {
		return FieldPath{}, c.checkErr(mem.Span(), ReasonUnknownField, ErrUnknownField, "empty field path", nil)
	}
	first := mem.Segment(0)
	if first.Quoted() {
		return FieldPath{}, c.checkErr(first.Span(), ReasonUnknownField, ErrUnknownField, fmt.Sprintf("quoted literal %q is not a valid field name", first.Value()), nil)
	}
	if mem.HasFields() && !c.schema.TraversalEnabled() {
		return FieldPath{}, c.checkErr(
			mem.Span(),
			ReasonTraversalNotAllowed,
			ErrTraversalNotAllowed,
			"field traversal is not allowed by schema",
			map[string]string{"field": mem.String()},
		)
	}

	rootField, err := c.resolveRootSegment(first)
	if err != nil {
		return FieldPath{}, err
	}

	var fp FieldPath
	fp = appendFieldStep(fp, PathStep{kind: StepField, name: rootField.name, field: rootField})

	cur := rootField
	for i := 1; i < mem.Len(); i++ {
		seg := mem.Segment(i)
		next, step, err := c.stepFieldPath(cur, seg, fp, allowRepeatedTraversal)
		if err != nil {
			return FieldPath{}, err
		}
		fp = appendFieldStep(fp, step)
		cur = next
	}
	return fp, nil
}

func (c *checker) resolveRootSegment(seg Segment) (*Field, error) {
	if base, ok := splitBracketIndex(seg.Value()); ok {
		if f, found := c.schema.lookupRoot(base); found && f.valueType == TypeRepeated {
			return nil, c.checkErr(
				seg.Span(),
				ReasonRepeatedIndexNotAllowed,
				ErrRepeatedIndexNotAllowed,
				fmt.Sprintf("indexing into repeated field %q is not allowed", f.path),
				map[string]string{"field": f.path},
			)
		}
	}
	f, ok := c.schema.lookupRoot(seg.Value())
	if !ok {
		return nil, c.checkErr(
			seg.Span(),
			ReasonUnknownField,
			ErrUnknownField,
			fmt.Sprintf("unknown field %q", seg.Value()),
			map[string]string{"field": seg.Value()},
		)
	}
	return f, nil
}

func (c *checker) stepFieldPath(cur *Field, seg Segment, prefix FieldPath, allowRepeatedTraversal bool) (*Field, PathStep, error) {
	if cur == nil {
		return c.stepDynamicField(seg, prefix)
	}
	switch cur.valueType {
	case TypeMessage:
		return c.stepMessageField(cur, seg, prefix)
	case TypeRepeated:
		return c.stepRepeatedField(cur, seg, prefix, allowRepeatedTraversal)
	case TypeMap:
		return c.stepMapField(cur, seg, prefix)
	case TypeStruct, TypeAny:
		return c.stepDynamicField(seg, prefix)
	default:
		return nil, PathStep{}, c.checkErr(
			seg.Span(),
			ReasonUnknownField,
			ErrUnknownField,
			fmt.Sprintf("cannot traverse field %q of scalar type %s", prefix.String(), cur.valueType),
			map[string]string{"field": prefix.String() + "." + seg.Value()},
		)
	}
}

func (c *checker) stepMessageField(cur *Field, seg Segment, prefix FieldPath) (*Field, PathStep, error) {
	if seg.Quoted() {
		return nil, PathStep{}, c.checkErr(
			seg.Span(),
			ReasonUnknownField,
			ErrUnknownField,
			fmt.Sprintf("quoted field %q is not valid on message %q", seg.Value(), prefix.String()),
			map[string]string{"field": prefix.String()},
		)
	}
	if base, ok := splitBracketIndex(seg.Value()); ok {
		if child, found := cur.Child(base); found && child.valueType == TypeRepeated {
			return nil, PathStep{}, c.checkErr(
				seg.Span(),
				ReasonRepeatedIndexNotAllowed,
				ErrRepeatedIndexNotAllowed,
				fmt.Sprintf("indexing into repeated field %q is not allowed", child.path),
				map[string]string{"field": child.path},
			)
		}
	}
	child, ok := cur.Child(seg.Value())
	if !ok {
		return nil, PathStep{}, c.checkErr(
			seg.Span(),
			ReasonUnknownField,
			ErrUnknownField,
			fmt.Sprintf("unknown field %q on %q", seg.Value(), prefix.String()),
			map[string]string{"field": prefix.String() + "." + seg.Value()},
		)
	}
	return child, PathStep{kind: StepField, name: child.name, field: child}, nil
}

func (c *checker) stepRepeatedField(cur *Field, seg Segment, prefix FieldPath, allowRepeatedTraversal bool) (*Field, PathStep, error) {
	if !seg.Quoted() && isAllASCIIDigits(seg.Value()) {
		return nil, PathStep{}, c.checkErr(
			seg.Span(),
			ReasonRepeatedIndexNotAllowed,
			ErrRepeatedIndexNotAllowed,
			fmt.Sprintf("indexing into repeated field %q is not allowed", prefix.String()),
			map[string]string{"field": prefix.String()},
		)
	}
	if !allowRepeatedTraversal {
		return nil, PathStep{}, c.checkErr(
			seg.Span(),
			ReasonRepeatedTraversal,
			ErrRepeatedTraversal,
			fmt.Sprintf("traversal through repeated field %q requires ':' operator", prefix.String()),
			map[string]string{"field": prefix.String()},
		)
	}
	elem := cur.elem
	if elem == nil {
		return nil, PathStep{}, c.checkErr(
			seg.Span(),
			ReasonUnknownField,
			ErrUnknownField,
			fmt.Sprintf("cannot traverse repeated field %q", prefix.String()),
			map[string]string{"field": prefix.String()},
		)
	}
	switch elem.valueType {
	case TypeMessage:
		return c.stepMessageField(elem, seg, prefix)
	case TypeStruct, TypeAny:
		return c.stepDynamicField(seg, prefix)
	default:
		return nil, PathStep{}, c.checkErr(
			seg.Span(),
			ReasonUnknownField,
			ErrUnknownField,
			fmt.Sprintf("cannot traverse scalar repeated field %q", prefix.String()),
			map[string]string{"field": prefix.String() + "." + seg.Value()},
		)
	}
}

func (c *checker) stepMapField(cur *Field, seg Segment, prefix FieldPath) (*Field, PathStep, error) {
	raw := seg.Value()
	keyVal, err := c.parseMapKeyString(seg.Span(), raw, cur.keyType)
	if err != nil {
		return nil, PathStep{}, err
	}
	allowed := (cur.hasMapKeys && cur.HasMapKey(raw)) || c.schema.UndefinedMapKeys()
	if !allowed {
		return nil, PathStep{}, c.checkErr(
			seg.Span(),
			ReasonUnknownField,
			ErrUnknownField,
			fmt.Sprintf("unknown map key %q on field %q", raw, prefix.String()),
			map[string]string{"field": prefix.String() + "." + raw},
		)
	}
	valField := cur.valField
	return valField, PathStep{kind: StepMapKey, name: raw, field: valField, mapKey: keyVal}, nil
}

func (c *checker) stepDynamicField(seg Segment, prefix FieldPath) (*Field, PathStep, error) {
	if !c.schema.UndefinedMapKeys() {
		return nil, PathStep{}, c.checkErr(
			seg.Span(),
			ReasonUnknownField,
			ErrUnknownField,
			fmt.Sprintf("traversal to undefined key %q on %q is not allowed", seg.Value(), prefix.String()),
			map[string]string{"field": prefix.String() + "." + seg.Value()},
		)
	}
	raw := seg.Value()
	return nil, PathStep{kind: StepMapKey, name: raw, mapKey: StringValue(raw)}, nil
}

func (c *checker) checkCall(call *CallExpr) (*CheckedCall, error) {
	fnName := call.Name()
	fn, ok := c.schema.Function(fnName)
	if !ok {
		return nil, c.checkErr(
			call.Span(),
			ReasonUnknownFunction,
			ErrUnknownFunction,
			fmt.Sprintf("unknown function %q", fnName),
			map[string]string{"function": fnName},
		)
	}
	argCount := call.ArgLen()
	paramCount := fn.ParamLen()
	if !fn.variadic && argCount != paramCount {
		return nil, c.checkErr(
			call.Span(),
			ReasonInvalidFunctionArgs,
			ErrInvalidFunctionArgs,
			fmt.Sprintf("function %q expects %d arguments, got %d", fnName, paramCount, argCount),
			map[string]string{"function": fnName},
		)
	}
	if fn.variadic && argCount < paramCount-1 {
		return nil, c.checkErr(
			call.Span(),
			ReasonInvalidFunctionArgs,
			ErrInvalidFunctionArgs,
			fmt.Sprintf("function %q expects at least %d arguments, got %d", fnName, paramCount-1, argCount),
			map[string]string{"function": fnName},
		)
	}

	out := &CheckedCall{span: call.Span(), fn: fn}
	for i := range argCount {
		paramIdx := min(i, paramCount-1)
		checkedArg, err := c.checkCallArg(fnName, i, fn.Param(paramIdx), call.Arg(i))
		if err != nil {
			return nil, err
		}
		out.appendArg(checkedArg)
	}
	return out, nil
}

func (c *checker) checkCallArg(fnName string, idx int, param ParamSpec, arg Arg) (CheckedArg, error) {
	switch a := arg.(type) {
	case *CompositeExpr:
		return CheckedArg{}, c.checkErr(
			a.Span(),
			ReasonInvalidFunctionArgs,
			ErrInvalidFunctionArgs,
			fmt.Sprintf("argument %d to function %q cannot be a composite expression", idx, fnName),
			map[string]string{"function": fnName},
		)
	case *CallExpr:
		if param.Kind == ParamField || param.Kind == ParamLiteral {
			return CheckedArg{}, c.checkErr(
				a.Span(),
				ReasonInvalidFunctionArgs,
				ErrInvalidFunctionArgs,
				fmt.Sprintf("argument %d to function %q expects %s, got function call", idx, fnName, param.Kind),
				map[string]string{"function": fnName},
			)
		}
		nested, err := c.checkCall(a)
		if err != nil {
			return CheckedArg{}, err
		}
		if !typesCompatible(param.Type, nested.ReturnType()) {
			return CheckedArg{}, c.checkErr(
				a.Span(),
				ReasonTypeMismatch,
				ErrTypeMismatch,
				fmt.Sprintf("argument %d to function %q expects %s, got %s", idx, fnName, param.Type, nested.ReturnType()),
				map[string]string{"function": fnName},
			)
		}
		return CheckedArg{kind: CheckedArgCall, call: nested, span: a.Span()}, nil
	case *MemberExpr:
		return c.checkCallMemberArg(fnName, idx, param, a)
	default:
		return CheckedArg{}, c.checkErr(arg.Span(), ReasonInvalidFunctionArgs, ErrInvalidFunctionArgs, "unsupported function argument", nil)
	}
}

func (c *checker) checkCallMemberArg(fnName string, idx int, param ParamSpec, mem *MemberExpr) (CheckedArg, error) {
	switch param.Kind {
	case ParamField:
		if mem.Value().Quoted() {
			return CheckedArg{}, c.checkErr(
				mem.Span(),
				ReasonInvalidFunctionArgs,
				ErrInvalidFunctionArgs,
				fmt.Sprintf("argument %d to function %q expects a field reference, got string literal", idx, fnName),
				map[string]string{"function": fnName},
			)
		}
		fp, err := c.resolveFieldPath(mem, false)
		if err != nil {
			return CheckedArg{}, err
		}
		if !typesCompatible(param.Type, fp.ValueType()) {
			return CheckedArg{}, c.checkErr(
				mem.Span(),
				ReasonTypeMismatch,
				ErrTypeMismatch,
				fmt.Sprintf("argument %d to function %q expects %s, got %s", idx, fnName, param.Type, fp.ValueType()),
				map[string]string{"function": fnName},
			)
		}
		return CheckedArg{kind: CheckedArgField, field: fp, span: mem.Span()}, nil
	case ParamLiteral:
		val, err := c.parseCallLiteral(param.Type, mem)
		if err != nil {
			return CheckedArg{}, err
		}
		return CheckedArg{kind: CheckedArgValue, value: val, span: mem.Span()}, nil
	case ParamAny:
		return c.checkCallAnyArg(fnName, idx, param, mem)
	default:
		return CheckedArg{}, c.checkErr(mem.Span(), ReasonInvalidFunctionArgs, ErrInvalidFunctionArgs, "invalid parameter kind", nil)
	}
}

func (c *checker) checkCallAnyArg(fnName string, idx int, param ParamSpec, mem *MemberExpr) (CheckedArg, error) {
	if !mem.Value().Quoted() {
		if _, ok := c.schema.lookupRoot(mem.Value().Value()); ok {
			return c.checkCallFieldArg(fnName, idx, param, mem)
		}
	}
	val, err := c.parseCallLiteral(param.Type, mem)
	if err != nil {
		return CheckedArg{}, err
	}
	return CheckedArg{kind: CheckedArgValue, value: val, span: mem.Span()}, nil
}

func (c *checker) checkCallFieldArg(fnName string, idx int, param ParamSpec, mem *MemberExpr) (CheckedArg, error) {
	fp, err := c.resolveFieldPath(mem, false)
	if err != nil {
		return CheckedArg{}, err
	}
	if !typesCompatible(param.Type, fp.ValueType()) {
		return CheckedArg{}, c.checkErr(
			mem.Span(),
			ReasonTypeMismatch,
			ErrTypeMismatch,
			fmt.Sprintf("argument %d to function %q expects %s, got %s", idx, fnName, param.Type, fp.ValueType()),
			map[string]string{"function": fnName},
		)
	}
	return CheckedArg{kind: CheckedArgField, field: fp, span: mem.Span()}, nil
}

func (c *checker) parseCallLiteral(targetType ValueType, mem *MemberExpr) (Value, error) {
	if isUnquotedNull(mem) {
		return NullValue(), nil
	}
	val, _, err := c.parseLiteralForField(nil, targetType, mem, false)
	return val, err
}

func (c *checker) parseStringWithWildcard(mem *MemberExpr) (Value, WildcardPattern, error) {
	raw, _, ok := extractMemberLiteral(mem)
	if !ok {
		return Value{}, WildcardPattern{}, c.checkErr(
			mem.Span(),
			ReasonInvalidValue,
			ErrInvalidValue,
			"invalid string literal",
			nil,
		)
	}
	pat := ParseWildcard(raw)
	if pat.IsWildcard() && !c.schema.WildcardsEnabled() {
		return Value{}, WildcardPattern{}, c.checkErr(
			mem.Span(),
			ReasonWildcardNotAllowed,
			ErrWildcardNotAllowed,
			"wildcards are not allowed by schema",
			nil,
		)
	}
	return StringValue(raw), pat, nil
}

func (c *checker) parseLiteralForField(field *Field, targetType ValueType, mem *MemberExpr, allowWildcard bool) (Value, WildcardPattern, error) {
	raw, quoted, ok := extractMemberLiteral(mem)
	if !ok {
		return Value{}, WildcardPattern{}, c.checkErr(
			mem.Span(),
			ReasonInvalidValue,
			ErrInvalidValue,
			fmt.Sprintf("invalid %s literal", targetType),
			nil,
		)
	}
	switch targetType {
	case TypeString:
		return c.parseStringLiteral(mem.Span(), raw, allowWildcard)
	case TypeInt64, TypeUint64, TypeFloat64:
		val, err := c.parseNumericLiteral(mem.Span(), targetType, raw, quoted)
		return val, WildcardPattern{}, err
	case TypeBool:
		val, err := c.parseBoolLiteral(mem.Span(), raw, quoted)
		return val, WildcardPattern{}, err
	case TypeTimestamp:
		ts, ok := parseStrictRFC3339(raw)
		if !ok {
			return Value{}, WildcardPattern{}, c.checkErr(mem.Span(), ReasonInvalidValue, ErrInvalidValue, fmt.Sprintf("invalid RFC-3339 timestamp %q", raw), nil)
		}
		return TimestampValue(ts), WildcardPattern{}, nil
	case TypeDuration:
		d, ok := parseStrictDuration(raw)
		if !ok {
			return Value{}, WildcardPattern{}, c.checkErr(mem.Span(), ReasonInvalidValue, ErrInvalidValue, fmt.Sprintf("invalid duration %q", raw), nil)
		}
		return DurationValue(d), WildcardPattern{}, nil
	case TypeEnum:
		if field != nil && !field.HasEnumValue(raw) {
			return Value{}, WildcardPattern{}, c.checkErr(mem.Span(), ReasonInvalidValue, ErrInvalidValue, fmt.Sprintf("invalid enum value %q for field %q", raw, field.path), map[string]string{"field": field.path})
		}
		return EnumValue(raw), WildcardPattern{}, nil
	case TypeAny:
		return c.parseAnyLiteral(mem.Span(), raw, quoted, allowWildcard)
	default:
		return Value{}, WildcardPattern{}, c.checkErr(mem.Span(), ReasonTypeMismatch, ErrTypeMismatch, fmt.Sprintf("cannot parse literal for %s", targetType), nil)
	}
}

func (c *checker) parseStringLiteral(span Span, raw string, allowWildcard bool) (Value, WildcardPattern, error) {
	if !allowWildcard {
		return StringValue(raw), WildcardPattern{}, nil
	}
	pat := ParseWildcard(raw)
	if pat.IsWildcard() && !c.schema.WildcardsEnabled() {
		return Value{}, WildcardPattern{}, c.checkErr(span, ReasonWildcardNotAllowed, ErrWildcardNotAllowed, "wildcards are not allowed by schema", nil)
	}
	return StringValue(raw), pat, nil
}

func (c *checker) parseNumericLiteral(span Span, targetType ValueType, raw string, quoted bool) (Value, error) {
	if quoted {
		return Value{}, c.checkErr(span, ReasonTypeMismatch, ErrTypeMismatch, fmt.Sprintf("expected %s literal, got quoted string", targetType), nil)
	}
	switch targetType {
	case TypeInt64:
		n, ok := parseStrictInt64(raw)
		if !ok {
			return Value{}, c.checkErr(span, ReasonInvalidValue, ErrInvalidValue, fmt.Sprintf("invalid INT64 value %q", raw), nil)
		}
		return Int64Value(n), nil
	case TypeUint64:
		n, ok := parseStrictUint64(raw)
		if !ok {
			return Value{}, c.checkErr(span, ReasonInvalidValue, ErrInvalidValue, fmt.Sprintf("invalid UINT64 value %q", raw), nil)
		}
		return Uint64Value(n), nil
	default:
		f, ok := parseStrictFloat64(raw)
		if !ok {
			return Value{}, c.checkErr(span, ReasonInvalidValue, ErrInvalidValue, fmt.Sprintf("invalid FLOAT64 value %q", raw), nil)
		}
		return Float64Value(f), nil
	}
}

func (c *checker) parseBoolLiteral(span Span, raw string, quoted bool) (Value, error) {
	if quoted {
		return Value{}, c.checkErr(span, ReasonTypeMismatch, ErrTypeMismatch, "expected BOOL literal, got quoted string", nil)
	}
	switch raw {
	case "true":
		return BoolValue(true), nil
	case "false":
		return BoolValue(false), nil
	default:
		return Value{}, c.checkErr(span, ReasonInvalidValue, ErrInvalidValue, fmt.Sprintf("invalid BOOL value %q; expected true or false", raw), nil)
	}
}

func (c *checker) parseAnyLiteral(span Span, raw string, quoted bool, allowWildcard bool) (Value, WildcardPattern, error) {
	if quoted {
		if allowWildcard {
			pat := ParseWildcard(raw)
			if pat.IsWildcard() && !c.schema.WildcardsEnabled() {
				return Value{}, WildcardPattern{}, c.checkErr(span, ReasonWildcardNotAllowed, ErrWildcardNotAllowed, "wildcards are not allowed by schema", nil)
			}
			return StringValue(raw), pat, nil
		}
		return StringValue(raw), WildcardPattern{}, nil
	}
	switch raw {
	case "true":
		return BoolValue(true), WildcardPattern{}, nil
	case "false":
		return BoolValue(false), WildcardPattern{}, nil
	case "null":
		return NullValue(), WildcardPattern{}, nil
	}
	if n, ok := parseStrictInt64(raw); ok {
		return Int64Value(n), WildcardPattern{}, nil
	}
	if f, ok := parseStrictFloat64(raw); ok {
		return Float64Value(f), WildcardPattern{}, nil
	}
	if allowWildcard {
		pat := ParseWildcard(raw)
		if pat.IsWildcard() && !c.schema.WildcardsEnabled() {
			return Value{}, WildcardPattern{}, c.checkErr(span, ReasonWildcardNotAllowed, ErrWildcardNotAllowed, "wildcards are not allowed by schema", nil)
		}
		return StringValue(raw), pat, nil
	}
	return StringValue(raw), WildcardPattern{}, nil
}

func (c *checker) parseMapKeyMember(mem *MemberExpr, keyType ValueType) (Value, string, error) {
	raw, _, ok := extractMemberLiteral(mem)
	if !ok {
		return Value{}, "", c.checkErr(mem.Span(), ReasonInvalidValue, ErrInvalidValue, "invalid map key literal", nil)
	}
	val, err := c.parseMapKeyString(mem.Span(), raw, keyType)
	if err != nil {
		return Value{}, "", err
	}
	return val, raw, nil
}

func (c *checker) parseMapKeyString(span Span, raw string, keyType ValueType) (Value, error) {
	switch keyType {
	case TypeString:
		return StringValue(raw), nil
	case TypeInt64:
		n, ok := parseStrictInt64(raw)
		if !ok {
			return Value{}, c.checkErr(span, ReasonInvalidValue, ErrInvalidValue, fmt.Sprintf("invalid INT64 map key %q", raw), nil)
		}
		return Int64Value(n), nil
	case TypeUint64:
		n, ok := parseStrictUint64(raw)
		if !ok {
			return Value{}, c.checkErr(span, ReasonInvalidValue, ErrInvalidValue, fmt.Sprintf("invalid UINT64 map key %q", raw), nil)
		}
		return Uint64Value(n), nil
	case TypeBool:
		switch raw {
		case "true":
			return BoolValue(true), nil
		case "false":
			return BoolValue(false), nil
		default:
			return Value{}, c.checkErr(span, ReasonInvalidValue, ErrInvalidValue, fmt.Sprintf("invalid BOOL map key %q", raw), nil)
		}
	default:
		return Value{}, c.checkErr(span, ReasonInvalidValue, ErrInvalidValue, fmt.Sprintf("unsupported map key type %s", keyType), nil)
	}
}

func extractMemberLiteral(mem *MemberExpr) (string, bool, bool) {
	if mem == nil || mem.Len() == 0 {
		return "", false, false
	}
	if mem.Len() == 1 {
		seg := mem.Segment(0)
		return seg.Value(), seg.Quoted(), true
	}
	var b strings.Builder
	for i := range mem.Len() {
		seg := mem.Segment(i)
		if seg.Quoted() {
			return "", false, false
		}
		if i > 0 {
			b.WriteByte('.')
		}
		b.WriteString(seg.Value())
	}
	return b.String(), false, true
}

func isUnquotedStar(mem *MemberExpr) bool {
	return mem != nil && mem.Len() == 1 && !mem.Value().Quoted() && mem.Value().Value() == "*"
}

func isUnquotedNull(mem *MemberExpr) bool {
	return mem != nil && mem.Len() == 1 && !mem.Value().Quoted() && mem.Value().Value() == "null"
}

func splitBracketIndex(s string) (string, bool) {
	openIdx := strings.IndexByte(s, '[')
	if openIdx <= 0 || !strings.HasSuffix(s, "]") {
		return "", false
	}
	return s[:openIdx], true
}

func isAllASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func parseStrictInt64(s string) (int64, bool) {
	if s == "" {
		return 0, false
	}
	start := 0
	if s[0] == '-' {
		start = 1
	}
	if start >= len(s) || !isAllASCIIDigits(s[start:]) {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

func parseStrictUint64(s string) (uint64, bool) {
	if !isAllASCIIDigits(s) {
		return 0, false
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

func parseStrictFloat64(s string) (float64, bool) {
	if !isStrictDecimalFloat(s) {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

func isStrictDecimalFloat(s string) bool {
	if s == "" {
		return false
	}
	i := 0
	if s[i] == '-' {
		i++
	}
	intStart := i
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	intDigits := i - intStart
	fracDigits := 0
	if i < len(s) && s[i] == '.' {
		i++
		fracStart := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		fracDigits = i - fracStart
		if fracDigits == 0 {
			return false
		}
	}
	if intDigits == 0 && fracDigits == 0 {
		return false
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		expStart := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == expStart {
			return false
		}
	}
	return i == len(s)
}

func parseStrictRFC3339(s string) (time.Time, bool) {
	if len(s) < 20 {
		return time.Time{}, false
	}
	if s[4] != '-' || s[7] != '-' || s[10] != 'T' || s[13] != ':' || s[16] != ':' {
		return time.Time{}, false
	}
	i := 19
	if i < len(s) && s[i] == '.' {
		i++
		fracStart := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		fracLen := i - fracStart
		if fracLen < 1 || fracLen > 9 {
			return time.Time{}, false
		}
	}
	rem := s[i:]
	if rem != "Z" {
		if len(rem) != 6 || (rem[0] != '+' && rem[0] != '-') || rem[3] != ':' {
			return time.Time{}, false
		}
		if !isAllASCIIDigits(rem[1:3]) || !isAllASCIIDigits(rem[4:6]) {
			return time.Time{}, false
		}
	}
	ts, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, false
	}
	return ts, true
}

func parseStrictDuration(s string) (time.Duration, bool) {
	if len(s) < 2 || s[len(s)-1] != 's' {
		return 0, false
	}
	body := s[:len(s)-1]
	neg := false
	if body[0] == '-' {
		neg = true
		body = body[1:]
		if body == "" {
			return 0, false
		}
	}
	intPart := body
	fracPart := ""
	if dot := strings.IndexByte(body, '.'); dot >= 0 {
		intPart = body[:dot]
		fracPart = body[dot+1:]
		if len(fracPart) < 1 || len(fracPart) > 9 || !isAllASCIIDigits(fracPart) {
			return 0, false
		}
	}
	if !isAllASCIIDigits(intPart) {
		return 0, false
	}
	const nanosPerSecond = 1_000_000_000
	const maxSec = uint64(math.MaxInt64/nanosPerSecond) + 1
	var sec uint64
	for i := range len(intPart) {
		d := uint64(intPart[i] - '0')
		if sec > maxSec {
			return 0, false
		}
		sec = sec*10 + d
		if sec > maxSec {
			return 0, false
		}
	}
	var frac uint64
	for i := range len(fracPart) {
		frac = frac*10 + uint64(fracPart[i]-'0')
	}
	for range 9 - len(fracPart) {
		frac *= 10
	}
	total := sec*nanosPerSecond + frac
	if neg {
		const minMag = uint64(math.MaxInt64) + 1
		if total > minMag {
			return 0, false
		}
		if total == minMag {
			return time.Duration(math.MinInt64), true
		}
		return -time.Duration(int64(total)), true
	}
	if total > uint64(math.MaxInt64) {
		return 0, false
	}
	return time.Duration(int64(total)), true
}
