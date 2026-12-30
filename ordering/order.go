// Package ordering provides syntax parsing, canonical formatting, schema
// validation, cross-parent policy enforcement, and deterministic in-memory
// sorting for comma-separated list order_by expressions.
//
// Parsed [Order], [Term], [*Schema], [*Field], [Clause], and [*Plan] values are
// immutable and safe for concurrent read access. All read methods on [*Schema],
// [*Field], and [*Plan] are safe to call on nil receivers. Runtime syntax,
// limit, unknown-field, traversal, duplicate, and cross-parent failures return
// structured [*aipstatus.Error] values with [aipstatus.CodeInvalidArgument]
// whose internal cause matches the exported Err* sentinels via [errors.Is];
// invalid option, schema, comparator, and runtime sort type errors return plain
// errors wrapping [ErrInvalidOption], [ErrInvalidSchema], [ErrMissingComparator],
// or [ErrSortTypeMismatch].
package ordering

import (
	"errors"
	"fmt"
	"iter"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

const (
	// DefaultErrorDomain is the default [aipstatus.ErrorInfo] domain attached to validation errors.
	DefaultErrorDomain = "github.com/AndreiCocan/golang-aip/ordering"
	// DefaultMaxLength is the default maximum byte length accepted by [Parse] and [Schema.Parse].
	DefaultMaxLength = 1024
	// DefaultMaxFields is the default maximum number of ordering terms accepted by [Parse] and [Schema.Parse].
	DefaultMaxFields = 32
	// DefaultMaxDepth is the default maximum number of dot-separated segments allowed in a field path.
	DefaultMaxDepth = 16

	// ReasonInvalidUTF8 is the [aipstatus.ErrorInfo] reason used when input contains invalid UTF-8.
	ReasonInvalidUTF8 = "ORDER_BY_INVALID_UTF8"
	// ReasonInvalidSyntax is the [aipstatus.ErrorInfo] reason used when input violates order_by syntax rules.
	ReasonInvalidSyntax = "ORDER_BY_INVALID_SYNTAX"
	// ReasonTooLong is the [aipstatus.ErrorInfo] reason used when input exceeds the configured byte length limit.
	ReasonTooLong = "ORDER_BY_TOO_LONG"
	// ReasonTooManyFields is the [aipstatus.ErrorInfo] reason used when term count exceeds the configured limit.
	ReasonTooManyFields = "ORDER_BY_TOO_MANY_FIELDS"
	// ReasonTooDeep is the [aipstatus.ErrorInfo] reason used when a field path exceeds the configured segment depth limit.
	ReasonTooDeep = "ORDER_BY_TOO_DEEP"
	// ReasonDuplicateField is the [aipstatus.ErrorInfo] reason used when a field appears more than once in an order_by expression.
	ReasonDuplicateField = "ORDER_BY_DUPLICATE_FIELD"
	// ReasonUnknownField is the [aipstatus.ErrorInfo] reason used when a term references a field absent from the [Schema].
	ReasonUnknownField = "ORDER_BY_UNKNOWN_FIELD"
	// ReasonTraversalNotAllowed is the [aipstatus.ErrorInfo] reason used when a multi-segment path is rejected by [SchemaConfig.DisableTraversal].
	ReasonTraversalNotAllowed = "ORDER_BY_TRAVERSAL_NOT_ALLOWED"
	// ReasonCrossParentNotAllowed is the [aipstatus.ErrorInfo] reason used when explicit ordering is rejected under [ResolveOptions.WildcardParent].
	ReasonCrossParentNotAllowed = "ORDER_BY_CROSS_PARENT_NOT_ALLOWED"
)

var (
	// ErrInvalidOption reports that a configuration option or required callback argument is invalid.
	ErrInvalidOption = errors.New("ordering: invalid option")
	// ErrInvalidSchema reports that a [Schema] definition is invalid or a nil schema was used.
	ErrInvalidSchema = errors.New("ordering: invalid schema")
	// ErrSortTypeMismatch reports that an extracted or compared [Value] does not match the expected type or enum domain.
	ErrSortTypeMismatch = errors.New("ordering: sort type mismatch")
	// ErrMissingComparator reports that a [TypeCustom] value or field lacks a [ValueComparator].
	ErrMissingComparator = errors.New("ordering: missing custom comparator")

	// ErrInvalidUTF8 reports that order_by input contains invalid UTF-8 byte sequences.
	ErrInvalidUTF8 = errors.New("ordering: invalid UTF-8")
	// ErrInvalidSyntax reports that order_by input violates lexical or grammatical syntax rules.
	ErrInvalidSyntax = errors.New("ordering: invalid order_by syntax")
	// ErrTooLong reports that order_by input exceeds the configured maximum byte length.
	ErrTooLong = errors.New("ordering: order_by exceeds maximum length")
	// ErrTooManyFields reports that order_by input exceeds the configured maximum number of fields.
	ErrTooManyFields = errors.New("ordering: order_by exceeds maximum field count")
	// ErrTooDeep reports that a field path exceeds the configured maximum segment depth.
	ErrTooDeep = errors.New("ordering: field path exceeds maximum depth")
	// ErrDuplicateField reports that an order_by expression lists the same field more than once.
	ErrDuplicateField = errors.New("ordering: duplicate field")
	// ErrUnknownField reports that an order_by term references a field not declared in the [Schema].
	ErrUnknownField = errors.New("ordering: unknown field")
	// ErrTraversalNotAllowed reports that a dotted field path was used when [SchemaConfig.DisableTraversal] is enabled.
	ErrTraversalNotAllowed = errors.New("ordering: field traversal is not allowed")
	// ErrCrossParentNotAllowed reports that a non-empty order_by was provided on a wildcard-parent request without cross-parent opt-in.
	ErrCrossParentNotAllowed = errors.New("ordering: ordering is not allowed on cross-parent requests")
)

// ParseOptions configures syntax rules, complexity limits, and structured
// validation error metadata for [Parse], [MustParse], and [ResolveOptions.Parse].
//
// The zero value enforces strict default syntax (implicit ascending order and
// lowercase "desc" suffix), default limits ([DefaultMaxLength],
// [DefaultMaxFields], and [DefaultMaxDepth]), and [DefaultErrorDomain] without
// a field violation. Negative limits, invalid Field or ErrorDomain values, or
// passing more than one ParseOptions struct fail with [ErrInvalidOption].
type ParseOptions struct {
	// MaxLength overrides the maximum input byte length when positive.
	MaxLength int
	// MaxFields overrides the maximum number of ordering terms when positive.
	MaxFields int
	// MaxDepth overrides the maximum dot-separated segment depth when positive.
	MaxDepth int
	// AllowExplicitAsc permits an explicit "asc" direction suffix.
	AllowExplicitAsc bool
	// CaseInsensitiveDirection permits case-insensitive direction suffixes
	// (such as "DESC", or "ASC" when AllowExplicitAsc is also true).
	CaseInsensitiveDirection bool
	// Field attaches an [aipstatus.BadRequest] field violation to validation
	// errors when non-empty. Must be valid UTF-8 and non-whitespace.
	Field string
	// ErrorDomain overrides [DefaultErrorDomain] on validation errors when
	// non-empty. Must consist of printable non-whitespace ASCII characters.
	ErrorDomain string
}

type errorConfig struct {
	domain string
	field  string
}

func (c errorConfig) effectiveDomain() string {
	if c.domain != "" {
		return c.domain
	}
	return DefaultErrorDomain
}

func (c errorConfig) newError(reason string, cause error, message string, metadata map[string]string) error {
	info := aipstatus.ErrorInfo{
		Reason:   reason,
		Domain:   c.effectiveDomain(),
		Metadata: metadata,
	}
	if c.field == "" {
		return aipstatus.MustNew(
			aipstatus.CodeInvalidArgument,
			message,
			info,
			aipstatus.Options{Cause: cause},
		)
	}
	return aipstatus.MustNew(
		aipstatus.CodeInvalidArgument,
		message,
		info,
		aipstatus.Options{
			Cause: cause,
			Details: []aipstatus.Detail{
				aipstatus.BadRequest{
					FieldViolations: []aipstatus.FieldViolation{
						{
							Field:       c.field,
							Description: message,
							Reason:      reason,
						},
					},
				},
			},
		},
	)
}

func applyFieldOption(c *errorConfig, field string) error {
	if !utf8.ValidString(field) || strings.TrimSpace(field) == "" {
		return fmt.Errorf("%w: field must be non-empty valid UTF-8", ErrInvalidOption)
	}
	c.field = field
	return nil
}

func applyDomainOption(c *errorConfig, domain string) error {
	if !isValidErrorDomain(domain) {
		return fmt.Errorf("%w: error domain must be non-empty printable non-whitespace ASCII", ErrInvalidOption)
	}
	c.domain = domain
	return nil
}

func isValidErrorDomain(domain string) bool {
	if domain == "" {
		return false
	}
	for i := range len(domain) {
		b := domain[i]
		if b <= 0x20 || b >= 0x7f {
			return false
		}
	}
	return true
}

// Direction specifies ascending or descending sort direction for an ordering term or clause.
type Direction uint8

const (
	// Asc sorts values from smallest to largest (the default direction).
	Asc Direction = iota
	// Desc sorts values from largest to smallest.
	Desc
)

// Valid reports whether d is [Asc] or [Desc].
func (d Direction) Valid() bool {
	return d == Asc || d == Desc
}

// String returns "ASC", "DESC", or "DIRECTION(n)" for undefined values.
func (d Direction) String() string {
	switch d {
	case Asc:
		return "ASC"
	case Desc:
		return "DESC"
	default:
		return "DIRECTION(" + strconv.FormatUint(uint64(d), 10) + ")"
	}
}

// Reverse returns [Desc] for [Asc], [Asc] for [Desc], or d unchanged if undefined.
func (d Direction) Reverse() Direction {
	switch d {
	case Asc:
		return Desc
	case Desc:
		return Asc
	default:
		return d
	}
}

// NullsOrder controls where null values sort relative to non-null values.
type NullsOrder uint8

const (
	// NullsDefault resolves to [NullsLast] for [Asc] and [NullsFirst] for [Desc],
	// matching PostgreSQL's default null ordering.
	NullsDefault NullsOrder = iota
	// NullsFirst sorts null values before all non-null values regardless of direction.
	NullsFirst
	// NullsLast sorts null values after all non-null values regardless of direction.
	NullsLast
)

// Valid reports whether n is a defined [NullsOrder] constant.
func (n NullsOrder) Valid() bool {
	return n <= NullsLast
}

// String returns "DEFAULT", "FIRST", "LAST", or "NULLS_ORDER(n)" for undefined values.
func (n NullsOrder) String() string {
	switch n {
	case NullsDefault:
		return "DEFAULT"
	case NullsFirst:
		return "FIRST"
	case NullsLast:
		return "LAST"
	default:
		return "NULLS_ORDER(" + strconv.FormatUint(uint64(n), 10) + ")"
	}
}

// Effective resolves [NullsDefault] into a concrete [NullsFirst] or [NullsLast]
// for dir: [NullsLast] for [Asc] and [NullsFirst] for [Desc]. Explicit [NullsFirst]
// and [NullsLast] values are returned unchanged.
func (n NullsOrder) Effective(dir Direction) NullsOrder {
	switch n {
	case NullsFirst:
		return NullsFirst
	case NullsLast:
		return NullsLast
	default:
		if dir == Desc {
			return NullsFirst
		}
		return NullsLast
	}
}

const (
	inlineSegmentCap    = 4
	inlineTermCap       = 4
	linearScanThreshold = 8
)

// Term is an immutable, syntactically validated ordering term pairing a
// dot-separated field path with a [Direction].
type Term struct {
	path         string
	segCount     int
	inlineSegs   [inlineSegmentCap]string
	overflowSegs []string
	dir          Direction
}

func appendTermSegment(t *Term, seg string) {
	if t.segCount < inlineSegmentCap {
		t.inlineSegs[t.segCount] = seg
	} else {
		t.overflowSegs = append(t.overflowSegs, seg)
	}
	t.segCount++
}

func (t Term) segmentAt(i int) string {
	if i < inlineSegmentCap {
		return t.inlineSegs[i]
	}
	return t.overflowSegs[i-inlineSegmentCap]
}

// Path returns the dot-separated field path of t.
func (t Term) Path() string {
	return t.path
}

// Len returns the number of dot-separated segments in t.
func (t Term) Len() int {
	return t.segCount
}

// Segment returns the segment at index and true, or ("", false) if index is out of range.
func (t Term) Segment(index int) (string, bool) {
	if index < 0 || index >= t.segCount {
		return "", false
	}
	return t.segmentAt(index), true
}

// Segments returns an iterator yielding each segment of t in order.
func (t Term) Segments() iter.Seq[string] {
	return func(yield func(string) bool) {
		for i := range t.segCount {
			if !yield(t.segmentAt(i)) {
				return
			}
		}
	}
}

// Direction returns the [Direction] of t.
func (t Term) Direction() Direction {
	return t.dir
}

// IsDesc reports whether t sorts in descending order.
func (t Term) IsDesc() bool {
	return t.dir == Desc
}

// String returns the canonical wire form of t ("path" for ascending, "path desc" for descending,
// or "" for a zero value).
func (t Term) String() string {
	if t.path == "" {
		return ""
	}
	if t.dir == Desc {
		return t.path + " desc"
	}
	return t.path
}

// Equal reports whether t and other have identical paths, segments, and directions.
func (t Term) Equal(other Term) bool {
	if t.path != other.path || t.dir != other.dir || t.segCount != other.segCount {
		return false
	}
	for i := range t.segCount {
		if t.segmentAt(i) != other.segmentAt(i) {
			return false
		}
	}
	return true
}

// Order is an immutable, syntactically validated sequence of unique [Term] values.
// The zero value represents an empty ordering expression.
type Order struct {
	termCount     int
	inlineTerms   [inlineTermCap]Term
	overflowTerms []Term
}

func appendOrderTerm(o *Order, term Term) {
	if o.termCount < inlineTermCap {
		o.inlineTerms[o.termCount] = term
	} else {
		o.overflowTerms = append(o.overflowTerms, term)
	}
	o.termCount++
}

func (o Order) termAt(i int) Term {
	if i < inlineTermCap {
		return o.inlineTerms[i]
	}
	return o.overflowTerms[i-inlineTermCap]
}

// IsEmpty reports whether o contains zero terms.
func (o Order) IsEmpty() bool {
	return o.termCount == 0
}

// Len returns the number of terms in o.
func (o Order) Len() int {
	return o.termCount
}

// Term returns the term at index and true, or the zero [Term] and false if index is out of range.
func (o Order) Term(index int) (Term, bool) {
	if index < 0 || index >= o.termCount {
		return Term{}, false
	}
	return o.termAt(index), true
}

// Terms returns an iterator yielding each [Term] of o in order.
func (o Order) Terms() iter.Seq[Term] {
	return func(yield func(Term) bool) {
		for i := range o.termCount {
			if !yield(o.termAt(i)) {
				return
			}
		}
	}
}

// Contains reports whether o contains a term with the exact field path.
func (o Order) Contains(path string) bool {
	for i := range o.termCount {
		if o.termAt(i).path == path {
			return true
		}
	}
	return false
}

// String returns the canonical comma-separated wire representation of o (for example,
// "create_time desc, id"), or "" if o is empty.
func (o Order) String() string {
	if o.termCount == 0 {
		return ""
	}
	if o.termCount == 1 {
		return o.termAt(0).String()
	}
	var b strings.Builder
	for i := range o.termCount {
		if i > 0 {
			b.WriteString(", ")
		}
		t := o.termAt(i)
		b.WriteString(t.path)
		if t.dir == Desc {
			b.WriteString(" desc")
		}
	}
	return b.String()
}

// Equal reports whether o and other have the same terms in the same order.
func (o Order) Equal(other Order) bool {
	if o.termCount != other.termCount {
		return false
	}
	for i := range o.termCount {
		if !o.termAt(i).Equal(other.termAt(i)) {
			return false
		}
	}
	return true
}

type parseConfig struct {
	errCfg             errorConfig
	maxLength          int
	maxFields          int
	maxDepth           int
	allowExplicitAsc   bool
	caseInsensitiveDir bool
}

func defaultParseConfig() parseConfig {
	return parseConfig{
		maxLength: DefaultMaxLength,
		maxFields: DefaultMaxFields,
		maxDepth:  DefaultMaxDepth,
	}
}

func buildParseConfigFromOption(o ParseOptions) (parseConfig, error) {
	cfg := defaultParseConfig()
	if o.MaxLength < 0 {
		return parseConfig{}, fmt.Errorf("%w: max length must not be negative", ErrInvalidOption)
	}
	if o.MaxLength > 0 {
		cfg.maxLength = o.MaxLength
	}
	if o.MaxFields < 0 {
		return parseConfig{}, fmt.Errorf("%w: max fields must not be negative", ErrInvalidOption)
	}
	if o.MaxFields > 0 {
		cfg.maxFields = o.MaxFields
	}
	if o.MaxDepth < 0 {
		return parseConfig{}, fmt.Errorf("%w: max depth must not be negative", ErrInvalidOption)
	}
	if o.MaxDepth > 0 {
		cfg.maxDepth = o.MaxDepth
	}
	cfg.allowExplicitAsc = o.AllowExplicitAsc
	cfg.caseInsensitiveDir = o.CaseInsensitiveDirection
	if o.Field != "" {
		if err := applyFieldOption(&cfg.errCfg, o.Field); err != nil {
			return parseConfig{}, err
		}
	}
	if o.ErrorDomain != "" {
		if err := applyDomainOption(&cfg.errCfg, o.ErrorDomain); err != nil {
			return parseConfig{}, err
		}
	}
	return cfg, nil
}

func buildParseConfig(opts []ParseOptions) (parseConfig, error) {
	if len(opts) > 1 {
		return parseConfig{}, fmt.Errorf("%w: at most one ParseOptions may be provided", ErrInvalidOption)
	}
	if len(opts) == 0 {
		return defaultParseConfig(), nil
	}
	return buildParseConfigFromOption(opts[0])
}

// Parse validates and parses a comma-separated order_by expression into an immutable [Order].
//
// An empty or space-only input returns an empty [Order] and a nil error. Leading,
// trailing, and comma-adjacent ASCII spaces are ignored, while spaces around '.' and
// control characters (<0x20 or 0x7f) are rejected. Byte length is validated before UTF-8
// validation. Passing invalid options or more than one [ParseOptions] returns a plain
// error wrapping [ErrInvalidOption]; input errors return an [*aipstatus.Error] with
// [aipstatus.CodeInvalidArgument] wrapping [ErrTooLong], [ErrInvalidUTF8],
// [ErrInvalidSyntax], [ErrTooDeep], [ErrTooManyFields], or [ErrDuplicateField].
func Parse(raw string, opts ...ParseOptions) (Order, error) {
	cfg, err := buildParseConfig(opts)
	if err != nil {
		return Order{}, err
	}
	return parseOrder(raw, cfg)
}

// MustParse calls [Parse] and panics if parsing fails.
func MustParse(raw string, opts ...ParseOptions) Order {
	ord, err := Parse(raw, opts...)
	if err != nil {
		panic(err)
	}
	return ord
}

func parseOrder(raw string, cfg parseConfig) (Order, error) {
	if len(raw) > cfg.maxLength {
		return Order{}, cfg.errCfg.newError(
			ReasonTooLong,
			ErrTooLong,
			fmt.Sprintf("Order by expression length %d exceeds maximum of %d bytes.", len(raw), cfg.maxLength),
			map[string]string{
				"length":     strconv.Itoa(len(raw)),
				"max_length": strconv.Itoa(cfg.maxLength),
			},
		)
	}
	if !utf8.ValidString(raw) {
		return Order{}, cfg.errCfg.newError(
			ReasonInvalidUTF8,
			ErrInvalidUTF8,
			"Order by expression must be valid UTF-8.",
			nil,
		)
	}
	for i := range len(raw) {
		b := raw[i]
		if b < 0x20 || b == 0x7f {
			return Order{}, cfg.errCfg.newError(
				ReasonInvalidSyntax,
				ErrInvalidSyntax,
				"Order by expression must not contain control characters.",
				nil,
			)
		}
	}

	pos := skipSpaces(raw, 0)
	if pos == len(raw) {
		return Order{}, nil
	}

	var order Order
	var seen map[string]struct{}

	for {
		term, nextPos, err := parseTerm(raw, pos, cfg)
		if err != nil {
			return Order{}, err
		}
		if order.termCount >= cfg.maxFields {
			return Order{}, cfg.errCfg.newError(
				ReasonTooManyFields,
				ErrTooManyFields,
				fmt.Sprintf("Order by expression exceeds maximum of %d fields.", cfg.maxFields),
				map[string]string{
					"max_fields": strconv.Itoa(cfg.maxFields),
				},
			)
		}
		if isDuplicateOrderPath(&order, &seen, term.path) {
			return Order{}, cfg.errCfg.newError(
				ReasonDuplicateField,
				ErrDuplicateField,
				fmt.Sprintf("Order by expression contains duplicate field %q.", term.path),
				map[string]string{
					"field": term.path,
				},
			)
		}
		appendOrderTerm(&order, term)
		if seen != nil {
			seen[term.path] = struct{}{}
		}

		pos = nextPos
		if pos == len(raw) {
			return order, nil
		}
		pos++
		pos = skipSpaces(raw, pos)
		if pos == len(raw) {
			return Order{}, cfg.errCfg.newError(
				ReasonInvalidSyntax,
				ErrInvalidSyntax,
				"Order by expression must not have a trailing comma.",
				nil,
			)
		}
		if raw[pos] == ',' {
			return Order{}, cfg.errCfg.newError(
				ReasonInvalidSyntax,
				ErrInvalidSyntax,
				"Order by expression must not contain an empty item.",
				nil,
			)
		}
	}
}

func isDuplicateOrderPath(order *Order, seen *map[string]struct{}, path string) bool {
	if *seen == nil && order.termCount >= linearScanThreshold {
		m := make(map[string]struct{}, order.termCount+1)
		for i := range order.termCount {
			m[order.termAt(i).path] = struct{}{}
		}
		*seen = m
	}
	if *seen != nil {
		_, dup := (*seen)[path]
		return dup
	}
	for i := range order.termCount {
		if order.termAt(i).path == path {
			return true
		}
	}
	return false
}

func parseTerm(raw string, pos int, cfg parseConfig) (Term, int, error) {
	term, pos, err := parseTermPath(raw, pos, cfg)
	if err != nil {
		return Term{}, 0, err
	}

	nextPos := skipSpaces(raw, pos)
	hadSpace := nextPos > pos
	pos = nextPos

	if pos == len(raw) || raw[pos] == ',' {
		return term, pos, nil
	}
	if !hadSpace {
		return Term{}, 0, cfg.errCfg.newError(
			ReasonInvalidSyntax,
			ErrInvalidSyntax,
			fmt.Sprintf("Unexpected character %q in order by expression.", raw[pos]),
			nil,
		)
	}

	dirStart := pos
	for pos < len(raw) && raw[pos] != ' ' && raw[pos] != ',' {
		pos++
	}
	dirToken := raw[dirStart:pos]

	dir, err := parseDirectionToken(dirToken, cfg)
	if err != nil {
		return Term{}, 0, err
	}
	term.dir = dir

	pos = skipSpaces(raw, pos)
	if pos < len(raw) && raw[pos] != ',' {
		return Term{}, 0, cfg.errCfg.newError(
			ReasonInvalidSyntax,
			ErrInvalidSyntax,
			"Unexpected trailing tokens after sort direction.",
			nil,
		)
	}
	return term, pos, nil
}

func parseTermPath(raw string, pos int, cfg parseConfig) (Term, int, error) {
	var term Term
	pathStart := pos
	for {
		segStart := pos
		if pos >= len(raw) || !isIdentStart(raw[pos]) {
			return Term{}, 0, cfg.errCfg.newError(
				ReasonInvalidSyntax,
				ErrInvalidSyntax,
				"Expected valid field identifier in order by expression.",
				nil,
			)
		}
		pos++
		for pos < len(raw) && isIdentPart(raw[pos]) {
			pos++
		}
		if term.segCount >= cfg.maxDepth {
			return Term{}, 0, cfg.errCfg.newError(
				ReasonTooDeep,
				ErrTooDeep,
				fmt.Sprintf("Field path exceeds maximum depth of %d segments.", cfg.maxDepth),
				map[string]string{
					"max_depth": strconv.Itoa(cfg.maxDepth),
				},
			)
		}
		appendTermSegment(&term, raw[segStart:pos])
		if pos < len(raw) && raw[pos] == '.' {
			pos++
			continue
		}
		break
	}
	term.path = raw[pathStart:pos]
	return term, pos, nil
}

func parseDirectionToken(tok string, cfg parseConfig) (Direction, error) {
	if isDescToken(tok, cfg.caseInsensitiveDir) {
		return Desc, nil
	}
	if isAscToken(tok, cfg.caseInsensitiveDir) {
		if cfg.allowExplicitAsc {
			return Asc, nil
		}
		return Asc, cfg.errCfg.newError(
			ReasonInvalidSyntax,
			ErrInvalidSyntax,
			"Explicit ascending direction is not allowed.",
			nil,
		)
	}
	return Asc, cfg.errCfg.newError(
		ReasonInvalidSyntax,
		ErrInvalidSyntax,
		fmt.Sprintf("Invalid sort direction %q.", tok),
		nil,
	)
}

func isDescToken(tok string, caseInsensitive bool) bool {
	if tok == "desc" {
		return true
	}
	return caseInsensitive && len(tok) == 4 && strings.EqualFold(tok, "desc")
}

func isAscToken(tok string, caseInsensitive bool) bool {
	if tok == "asc" {
		return true
	}
	return caseInsensitive && len(tok) == 3 && strings.EqualFold(tok, "asc")
}

func skipSpaces(s string, pos int) int {
	for pos < len(s) && s[pos] == ' ' {
		pos++
	}
	return pos
}

func isIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}

func isIdentPart(b byte) bool {
	return isIdentStart(b) || (b >= '0' && b <= '9')
}
