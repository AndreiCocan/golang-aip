// Package fields provides validated field mask parsing, resource schema definitions
// with field behavior annotations, partial-response view registries, explicit field
// presence tracking, request context propagation, and deterministic update, read,
// and create resolution plans.
package fields

import (
	"cmp"
	"errors"
	"fmt"
	"iter"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

const (
	// DefaultErrorDomain is the default [aipstatus.ErrorInfo] domain attached to validation errors.
	DefaultErrorDomain = "github.com/AndreiCocan/golang-aip/fields"
	// DefaultMaxPaths is the default maximum number of paths accepted by [Parse] and [ParsePaths].
	DefaultMaxPaths = 256
	// DefaultMaxDepth is the default maximum number of dot-separated segments allowed in a single path.
	DefaultMaxDepth = 32

	// ReasonInvalidUTF8 is the [aipstatus.ErrorInfo] reason used when input contains invalid UTF-8.
	ReasonInvalidUTF8 = "FIELD_MASK_INVALID_UTF8"
	// ReasonInvalidSyntax is the [aipstatus.ErrorInfo] reason used when a field mask violates syntax rules.
	ReasonInvalidSyntax = "FIELD_MASK_INVALID_SYNTAX"
	// ReasonTooManyPaths is the [aipstatus.ErrorInfo] reason used when path count exceeds the configured limit.
	ReasonTooManyPaths = "FIELD_MASK_TOO_MANY_PATHS"
	// ReasonTooDeep is the [aipstatus.ErrorInfo] reason used when a path exceeds the configured segment depth limit.
	ReasonTooDeep = "FIELD_MASK_TOO_DEEP"
	// ReasonUnknownField is the [aipstatus.ErrorInfo] reason used when a path references a field absent from the schema.
	ReasonUnknownField = "FIELD_MASK_UNKNOWN_FIELD"
	// ReasonWildcardNotAllowed is the [aipstatus.ErrorInfo] reason used when a wildcard appears where disallowed.
	ReasonWildcardNotAllowed = "FIELD_MASK_WILDCARD_NOT_ALLOWED"
	// ReasonRepeatedIndexNotAllowed is the [aipstatus.ErrorInfo] reason used when a numeric index targets a repeated field.
	ReasonRepeatedIndexNotAllowed = "FIELD_MASK_REPEATED_INDEX_NOT_ALLOWED"
	// ReasonNonTerminalRepeated is the [aipstatus.ErrorInfo] reason used when a path traverses past a repeated field.
	ReasonNonTerminalRepeated = "FIELD_MASK_NON_TERMINAL_REPEATED"
	// ReasonMapKeyNotAllowed is the [aipstatus.ErrorInfo] reason used when map key traversal is used without enabling it.
	ReasonMapKeyNotAllowed = "FIELD_MASK_MAP_KEY_NOT_ALLOWED"
	// ReasonImmutableField is the [aipstatus.ErrorInfo] reason used when an update attempts to modify an immutable field.
	ReasonImmutableField = "FIELD_MASK_IMMUTABLE_FIELD"
	// ReasonRequiredFieldMissing is the [aipstatus.ErrorInfo] reason used when a required field is absent or empty.
	ReasonRequiredFieldMissing = "FIELD_MASK_REQUIRED_FIELD_MISSING"
	// ReasonInvalidView is the [aipstatus.ErrorInfo] reason used when a requested view is unknown.
	ReasonInvalidView = "FIELD_MASK_INVALID_VIEW"
)

var (
	// ErrInvalidOption reports that an option field is invalid or a required callback is nil.
	ErrInvalidOption = errors.New("fields: invalid option")
	// ErrInvalidBehavior reports that a [Behavior] name or bit combination is invalid.
	ErrInvalidBehavior = errors.New("fields: invalid field behavior")
	// ErrInvalidSchema reports that a [Schema] definition is invalid or a nil schema or plan was provided.
	ErrInvalidSchema = errors.New("fields: invalid schema")
	// ErrInvalidViewSpec reports that a [ViewSpec] or [ViewRegistry] configuration is invalid or nil.
	ErrInvalidViewSpec = errors.New("fields: invalid view specification")

	// ErrInvalidUTF8 reports that input text contains invalid UTF-8 byte sequences.
	ErrInvalidUTF8 = errors.New("fields: invalid UTF-8")
	// ErrInvalidSyntax reports that a field mask string or path slice violates field mask syntax rules.
	ErrInvalidSyntax = errors.New("fields: invalid field mask syntax")
	// ErrTooManyPaths reports that a field mask exceeds the configured maximum path count.
	ErrTooManyPaths = errors.New("fields: too many paths")
	// ErrTooDeep reports that a field mask path exceeds the configured maximum segment depth.
	ErrTooDeep = errors.New("fields: path exceeds maximum depth")
	// ErrUnknownField reports that a field mask path references a field not present in the [Schema].
	ErrUnknownField = errors.New("fields: unknown field")
	// ErrWildcardNotAllowed reports that a top-level or collection wildcard is not permitted for the operation.
	ErrWildcardNotAllowed = errors.New("fields: wildcard is not allowed")
	// ErrRepeatedIndexNotAllowed reports that a numeric segment attempted to index a repeated field.
	ErrRepeatedIndexNotAllowed = errors.New("fields: repeated field index is not allowed")
	// ErrNonTerminalRepeated reports that a path attempted to traverse past a repeated field without collection wildcards.
	ErrNonTerminalRepeated = errors.New("fields: cannot traverse past repeated field")
	// ErrMapKeyNotAllowed reports that map key traversal was attempted without enabling [ParseOptions.AllowMapKeys].
	ErrMapKeyNotAllowed = errors.New("fields: map key traversal is not allowed")
	// ErrImmutableField reports that one or more immutable fields were modified during an update.
	ErrImmutableField = errors.New("fields: immutable field cannot be modified")
	// ErrRequiredFieldMissing reports that one or more required fields lacked a non-empty value.
	ErrRequiredFieldMissing = errors.New("fields: required field is missing")
	// ErrInvalidView reports that a requested view name or enum value is not registered in the [ViewRegistry].
	ErrInvalidView = errors.New("fields: unknown view")
)

// ParseOptions configures [Parse], [MustParse], [ParsePaths], and [MustParsePaths].
//
// The zero value enforces [DefaultMaxPaths], [DefaultMaxDepth], no map key or
// collection wildcard extensions, [DefaultErrorDomain], and no field violation.
// When multiple structs are supplied, values merge left to right: boolean flags
// combine with logical OR, positive bounds overwrite earlier values, and non-empty
// ErrorDomain and Field strings validate and overwrite earlier values.
// Negative bounds, blank or invalid UTF-8 Field values, or invalid ASCII ErrorDomain
// values fail with [ErrInvalidOption].
type ParseOptions struct {
	// MaxPaths limits the maximum accepted path count (0 uses [DefaultMaxPaths]).
	MaxPaths int
	// MaxDepth limits the maximum segment count per path (0 uses [DefaultMaxDepth]).
	MaxDepth int
	// AllowMapKeys enables unquoted, numeric, and backtick-escaped map key segments.
	AllowMapKeys bool
	// AllowCollectionWildcards enables mid-path wildcard ("*") segments on repeated and map fields.
	AllowCollectionWildcards bool
	// ErrorDomain overrides [DefaultErrorDomain] on validation errors when non-empty.
	ErrorDomain string
	// Field attaches an [aipstatus.BadRequest] violation targeting Field when non-empty.
	Field string
}

type errorConfig struct {
	domain string
	field  string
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

func (c errorConfig) newViolationsError(reason string, cause error, message string, violations []aipstatus.FieldViolation) error {
	info := aipstatus.ErrorInfo{
		Reason: reason,
		Domain: c.effectiveDomain(),
	}
	return aipstatus.MustNew(
		aipstatus.CodeInvalidArgument,
		message,
		info,
		aipstatus.Options{
			Cause: cause,
			Details: []aipstatus.Detail{
				aipstatus.BadRequest{
					FieldViolations: violations,
				},
			},
		},
	)
}

// SegmentKind classifies a single parsed segment within a [Path].
type SegmentKind uint8

const (
	// SegmentField represents a standard field identifier segment.
	SegmentField SegmentKind = iota + 1
	// SegmentWildcard represents a wildcard ("*") segment.
	SegmentWildcard
	// SegmentMapKey represents a map entry key segment (backtick-escaped or numeric).
	SegmentMapKey
)

// Valid reports whether k is a defined [SegmentKind].
func (k SegmentKind) Valid() bool {
	return k >= SegmentField && k <= SegmentMapKey
}

// String returns the canonical uppercase name of k, or "SEGMENT_KIND(n)" for undefined values.
func (k SegmentKind) String() string {
	switch k {
	case SegmentField:
		return "FIELD"
	case SegmentWildcard:
		return "WILDCARD"
	case SegmentMapKey:
		return "MAP_KEY"
	default:
		return "SEGMENT_KIND(" + strconv.FormatUint(uint64(k), 10) + ")"
	}
}

// Segment is an immutable parsed component of a field mask [Path].
type Segment struct {
	kind  SegmentKind
	value string
}

// Kind returns the [SegmentKind] of s.
func (s Segment) Kind() SegmentKind {
	return s.kind
}

// Value returns the unescaped text value of s ("*" for wildcards, field name for fields,
// and unescaped key text for map keys).
func (s Segment) Value() string {
	return s.value
}

// String returns the canonical wire representation of s, applying backtick escaping when required.
func (s Segment) String() string {
	switch s.kind {
	case SegmentWildcard:
		return "*"
	case SegmentField:
		return s.value
	case SegmentMapKey:
		if isAllASCIIDigits(s.value) {
			return s.value
		}
		return quoteBacktick(s.value)
	default:
		return ""
	}
}

func quoteBacktick(s string) string {
	var sb strings.Builder
	sb.Grow(len(s) + 2)
	sb.WriteByte('`')
	for i := range len(s) {
		if s[i] == '`' {
			sb.WriteString("``")
		} else {
			sb.WriteByte(s[i])
		}
	}
	sb.WriteByte('`')
	return sb.String()
}

const inlineSegmentCap = 4

// Path is an immutable, syntactically validated sequence of field mask [Segment] values.
// Path values are safe for concurrent read access.
type Path struct {
	raw          string
	segCount     int
	inlineSegs   [inlineSegmentCap]Segment
	overflowSegs []Segment
}

func makePath(segs []Segment, raw string) Path {
	p := Path{
		raw:      raw,
		segCount: len(segs),
	}
	n := min(len(segs), inlineSegmentCap)
	for i := range n {
		p.inlineSegs[i] = segs[i]
	}
	if len(segs) > inlineSegmentCap {
		p.overflowSegs = make([]Segment, len(segs)-inlineSegmentCap)
		copy(p.overflowSegs, segs[inlineSegmentCap:])
	}
	return p
}

func makeFieldPath(pathStr string) Path {
	var p Path
	p.raw = pathStr
	rem := pathStr
	for {
		dot := strings.IndexByte(rem, '.')
		var part string
		if dot < 0 {
			part = rem
		} else {
			part = rem[:dot]
		}
		appendPathSegment(&p, Segment{kind: SegmentField, value: part})
		if dot < 0 {
			break
		}
		rem = rem[dot+1:]
	}
	return p
}

func appendPathSegment(p *Path, seg Segment) {
	if p.segCount < inlineSegmentCap {
		p.inlineSegs[p.segCount] = seg
	} else {
		p.overflowSegs = append(p.overflowSegs, seg)
	}
	p.segCount++
}

func (p Path) appendChildSegment(seg Segment) Path {
	out := Path{
		segCount:   p.segCount,
		inlineSegs: p.inlineSegs,
	}
	if len(p.overflowSegs) > 0 {
		out.overflowSegs = make([]Segment, len(p.overflowSegs), len(p.overflowSegs)+1)
		copy(out.overflowSegs, p.overflowSegs)
	}
	appendPathSegment(&out, seg)
	out.raw = p.raw + "." + seg.String()
	return out
}

func (p Path) segmentAt(i int) Segment {
	if i < inlineSegmentCap {
		return p.inlineSegs[i]
	}
	return p.overflowSegs[i-inlineSegmentCap]
}

// Len returns the number of segments in p.
func (p Path) Len() int {
	return p.segCount
}

// Segment returns the segment at index and true, or the zero [Segment] and false if out of range.
func (p Path) Segment(index int) (Segment, bool) {
	if index < 0 || index >= p.segCount {
		return Segment{}, false
	}
	return p.segmentAt(index), true
}

// Segments returns an iterator yielding each [Segment] of p in order.
func (p Path) Segments() iter.Seq[Segment] {
	return func(yield func(Segment) bool) {
		for i := range p.segCount {
			if !yield(p.segmentAt(i)) {
				return
			}
		}
	}
}

// IsWildcard reports whether p is the top-level wildcard path "*".
func (p Path) IsWildcard() bool {
	return p.segCount == 1 && p.inlineSegs[0].kind == SegmentWildcard
}

// HasWildcard reports whether any segment in p is [SegmentWildcard].
func (p Path) HasWildcard() bool {
	for i := range p.segCount {
		if p.segmentAt(i).kind == SegmentWildcard {
			return true
		}
	}
	return false
}

// HasMapKey reports whether any segment in p is [SegmentMapKey].
func (p Path) HasMapKey() bool {
	for i := range p.segCount {
		if p.segmentAt(i).kind == SegmentMapKey {
			return true
		}
	}
	return false
}

// Covers reports whether p equals or is a segment-boundary ancestor of other (or is the root wildcard).
func (p Path) Covers(other Path) bool {
	if p.segCount == 0 || other.segCount == 0 {
		return false
	}
	if p.IsWildcard() {
		return true
	}
	if p.segCount > other.segCount {
		return false
	}
	for i := range p.segCount {
		if p.segmentAt(i) != other.segmentAt(i) {
			return false
		}
	}
	return true
}

// Equal reports whether p and other have identical segments.
func (p Path) Equal(other Path) bool {
	if p.segCount != other.segCount {
		return false
	}
	for i := range p.segCount {
		if p.segmentAt(i) != other.segmentAt(i) {
			return false
		}
	}
	return true
}

// String returns the canonical string form of p.
func (p Path) String() string {
	return p.raw
}

func comparePaths(a, b Path) int {
	n := min(a.segCount, b.segCount)
	for i := range n {
		sa := a.segmentAt(i)
		sb := b.segmentAt(i)
		if c := cmp.Compare(sa.value, sb.value); c != 0 {
			return c
		}
		if c := cmp.Compare(sa.kind, sb.kind); c != 0 {
			return c
		}
	}
	return cmp.Compare(a.segCount, b.segCount)
}

type maskState uint8

const (
	maskStateOmitted maskState = iota
	maskStateEmpty
	maskStateWildcard
	maskStatePaths
)

var wildcardPath = makePath([]Segment{{kind: SegmentWildcard, value: "*"}}, "*")

// Mask is an immutable, syntactically validated field mask distinguishing four
// disjoint states: omitted (the zero value, [Omitted]), explicitly empty ([Empty]),
// wildcard ([Wildcard]), and one or more explicit field paths.
//
// Mask values are safe for concurrent read access.
type Mask struct {
	state      maskState
	paths      []Path
	normalized bool
}

// Omitted returns a [Mask] representing an omitted field mask parameter (equal to the zero [Mask]).
func Omitted() Mask {
	return Mask{state: maskStateOmitted}
}

// Empty returns a [Mask] representing an explicitly provided empty field mask (zero paths).
func Empty() Mask {
	return Mask{state: maskStateEmpty, normalized: true}
}

// Wildcard returns a [Mask] representing the full-replacement wildcard "*".
func Wildcard() Mask {
	return Mask{state: maskStateWildcard, normalized: true}
}

type parseConfig struct {
	errCfg                   errorConfig
	maxPaths                 int
	maxDepth                 int
	allowMapKeys             bool
	allowCollectionWildcards bool
}

func applyParseOptions(cfg *parseConfig, o ParseOptions) error {
	if o.MaxPaths < 0 {
		return fmt.Errorf("%w: max paths must not be negative", ErrInvalidOption)
	}
	if o.MaxPaths > 0 {
		cfg.maxPaths = o.MaxPaths
	}
	if o.MaxDepth < 0 {
		return fmt.Errorf("%w: max depth must not be negative", ErrInvalidOption)
	}
	if o.MaxDepth > 0 {
		cfg.maxDepth = o.MaxDepth
	}
	if o.AllowMapKeys {
		cfg.allowMapKeys = true
	}
	if o.AllowCollectionWildcards {
		cfg.allowCollectionWildcards = true
	}
	if o.ErrorDomain != "" {
		if err := applyDomainOption(&cfg.errCfg, o.ErrorDomain); err != nil {
			return err
		}
	}
	if o.Field != "" {
		if err := applyFieldOption(&cfg.errCfg, o.Field); err != nil {
			return err
		}
	}
	return nil
}

func buildParseConfig(opts []ParseOptions) (parseConfig, error) {
	cfg := parseConfig{
		maxPaths: DefaultMaxPaths,
		maxDepth: DefaultMaxDepth,
	}
	if len(opts) == 0 {
		return cfg, nil
	}
	if len(opts) == 1 {
		if err := applyParseOptions(&cfg, opts[0]); err != nil {
			return parseConfig{}, err
		}
		return cfg, nil
	}
	for _, o := range opts {
		if err := applyParseOptions(&cfg, o); err != nil {
			return parseConfig{}, err
		}
	}
	return cfg, nil
}

// Parse parses a comma-separated field mask string into a validated [Mask].
// An empty string returns [Empty] and "*" returns [Wildcard].
//
// Validation failures return an [*aipstatus.Error] with [aipstatus.CodeInvalidArgument]
// wrapping [ErrInvalidUTF8], [ErrInvalidSyntax], [ErrTooManyPaths], [ErrTooDeep],
// [ErrRepeatedIndexNotAllowed], [ErrWildcardNotAllowed], or [ErrMapKeyNotAllowed].
// Invalid options return a plain error wrapping [ErrInvalidOption].
func Parse(s string, opts ...ParseOptions) (Mask, error) {
	cfg, err := buildParseConfig(opts)
	if err != nil {
		return Mask{}, err
	}
	if !utf8.ValidString(s) {
		return Mask{}, cfg.errCfg.newError(ReasonInvalidUTF8, ErrInvalidUTF8, "Field mask must be valid UTF-8.", nil)
	}
	if s == "" {
		return Empty(), nil
	}
	if s == "*" {
		return Wildcard(), nil
	}

	rawCount := countTopLevelPaths(s)
	if rawCount > cfg.maxPaths {
		return Mask{}, cfg.errCfg.newError(
			ReasonTooManyPaths,
			ErrTooManyPaths,
			fmt.Sprintf("Field mask contains %d paths, exceeding maximum of %d.", rawCount, cfg.maxPaths),
			map[string]string{"count": strconv.Itoa(rawCount), "max": strconv.Itoa(cfg.maxPaths)},
		)
	}

	paths := make([]Path, 0, rawCount)
	hasWildcard := false
	pos := 0
	for {
		p, nextPos, hasMore, err := parseNextPathFromCSV(s, pos, cfg)
		if err != nil {
			return Mask{}, err
		}
		if p.IsWildcard() {
			hasWildcard = true
		}
		paths = append(paths, p)
		if !hasMore {
			break
		}
		pos = nextPos
	}

	if hasWildcard {
		if len(paths) == 1 {
			return Wildcard(), nil
		}
		return Mask{}, cfg.errCfg.newError(
			ReasonInvalidSyntax,
			ErrInvalidSyntax,
			"Wildcard '*' cannot be combined with other field mask paths.",
			nil,
		)
	}

	return Mask{
		state:      maskStatePaths,
		paths:      paths,
		normalized: isAlreadyNormalized(paths),
	}, nil
}

// MustParse calls [Parse] and panics if parsing fails.
func MustParse(s string, opts ...ParseOptions) Mask {
	m, err := Parse(s, opts...)
	if err != nil {
		panic(err)
	}
	return m
}

// ParsePaths parses a slice of individual field mask path strings into a validated [Mask].
// A nil or empty slice returns [Empty], and []string{"*"} returns [Wildcard].
//
// Validation failures return an [*aipstatus.Error] with [aipstatus.CodeInvalidArgument]
// wrapping the corresponding sentinel error. Invalid options return a plain error
// wrapping [ErrInvalidOption].
func ParsePaths(rawPaths []string, opts ...ParseOptions) (Mask, error) {
	cfg, err := buildParseConfig(opts)
	if err != nil {
		return Mask{}, err
	}
	if len(rawPaths) == 0 {
		return Empty(), nil
	}
	if len(rawPaths) > cfg.maxPaths {
		return Mask{}, cfg.errCfg.newError(
			ReasonTooManyPaths,
			ErrTooManyPaths,
			fmt.Sprintf("Field mask contains %d paths, exceeding maximum of %d.", len(rawPaths), cfg.maxPaths),
			map[string]string{"count": strconv.Itoa(len(rawPaths)), "max": strconv.Itoa(cfg.maxPaths)},
		)
	}

	paths := make([]Path, 0, len(rawPaths))
	hasWildcard := false
	for _, raw := range rawPaths {
		if !utf8.ValidString(raw) {
			return Mask{}, cfg.errCfg.newError(ReasonInvalidUTF8, ErrInvalidUTF8, "Field mask path must be valid UTF-8.", nil)
		}
		p, err := parseSinglePath(raw, cfg)
		if err != nil {
			return Mask{}, err
		}
		if p.IsWildcard() {
			hasWildcard = true
		}
		paths = append(paths, p)
	}

	if hasWildcard {
		if len(paths) == 1 {
			return Wildcard(), nil
		}
		return Mask{}, cfg.errCfg.newError(
			ReasonInvalidSyntax,
			ErrInvalidSyntax,
			"Wildcard '*' cannot be combined with other field mask paths.",
			nil,
		)
	}

	return Mask{
		state:      maskStatePaths,
		paths:      paths,
		normalized: isAlreadyNormalized(paths),
	}, nil
}

// MustParsePaths calls [ParsePaths] and panics if parsing fails.
func MustParsePaths(rawPaths []string, opts ...ParseOptions) Mask {
	m, err := ParsePaths(rawPaths, opts...)
	if err != nil {
		panic(err)
	}
	return m
}

func countTopLevelPaths(s string) int {
	count := 1
	inBacktick := false
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '`':
			if inBacktick {
				if i+1 < len(s) && s[i+1] == '`' {
					i++
				} else {
					inBacktick = false
				}
			} else {
				inBacktick = true
			}
		case ',':
			if !inBacktick {
				count++
			}
		}
	}
	return count
}

func formatPathSegments(p *Path) string {
	var sb strings.Builder
	for i := range p.segCount {
		if i > 0 {
			sb.WriteByte('.')
		}
		sb.WriteString(p.segmentAt(i).String())
	}
	return sb.String()
}

func parseNextPathFromCSV(s string, start int, cfg parseConfig) (Path, int, bool, error) {
	if start >= len(s) {
		return Path{}, 0, false, cfg.errCfg.newError(ReasonInvalidSyntax, ErrInvalidSyntax, "Field mask must not contain empty paths.", nil)
	}
	var p Path
	pos := start
	segIdx := 0
	hasBacktick := false

	for {
		if pos < len(s) && s[pos] == '`' {
			hasBacktick = true
		}
		seg, nextPos, delim, err := parseOneSegment(s, pos, segIdx, true, cfg)
		if err != nil {
			return Path{}, 0, false, err
		}
		if segIdx+1 > cfg.maxDepth {
			return Path{}, 0, false, cfg.errCfg.newError(
				ReasonTooDeep,
				ErrTooDeep,
				fmt.Sprintf("Field mask path exceeds maximum depth of %d.", cfg.maxDepth),
				map[string]string{"max": strconv.Itoa(cfg.maxDepth)},
			)
		}
		if segIdx == 0 && seg.kind == SegmentWildcard && delim == '.' {
			return Path{}, 0, false, cfg.errCfg.newError(
				ReasonInvalidSyntax,
				ErrInvalidSyntax,
				"Top-level wildcard '*' cannot have sub-segments.",
				nil,
			)
		}
		appendPathSegment(&p, seg)
		segIdx++
		pos = nextPos
		if delim == '.' {
			pos++
			continue
		}
		if hasBacktick {
			p.raw = formatPathSegments(&p)
		} else {
			p.raw = s[start:pos]
		}
		if delim == ',' {
			return p, pos + 1, true, nil
		}
		return p, pos, false, nil
	}
}

func parseSinglePath(s string, cfg parseConfig) (Path, error) {
	if s == "" {
		return Path{}, cfg.errCfg.newError(ReasonInvalidSyntax, ErrInvalidSyntax, "Field mask path must not be empty.", nil)
	}
	var p Path
	pos := 0
	segIdx := 0
	hasBacktick := false
	for {
		if pos < len(s) && s[pos] == '`' {
			hasBacktick = true
		}
		seg, nextPos, delim, err := parseOneSegment(s, pos, segIdx, false, cfg)
		if err != nil {
			return Path{}, err
		}
		if segIdx+1 > cfg.maxDepth {
			return Path{}, cfg.errCfg.newError(
				ReasonTooDeep,
				ErrTooDeep,
				fmt.Sprintf("Field mask path exceeds maximum depth of %d.", cfg.maxDepth),
				map[string]string{"max": strconv.Itoa(cfg.maxDepth)},
			)
		}
		if segIdx == 0 && seg.kind == SegmentWildcard && delim == '.' {
			return Path{}, cfg.errCfg.newError(
				ReasonInvalidSyntax,
				ErrInvalidSyntax,
				"Top-level wildcard '*' cannot have sub-segments.",
				nil,
			)
		}
		appendPathSegment(&p, seg)
		segIdx++
		pos = nextPos
		if delim == '.' {
			pos++
			continue
		}
		if hasBacktick {
			p.raw = formatPathSegments(&p)
		} else {
			p.raw = s
		}
		return p, nil
	}
}

func parseOneSegment(s string, start, segIdx int, allowComma bool, cfg parseConfig) (Segment, int, byte, error) {
	if start >= len(s) {
		return Segment{}, 0, 0, cfg.errCfg.newError(ReasonInvalidSyntax, ErrInvalidSyntax, "Field mask path contains an empty segment.", nil)
	}
	if s[start] == '`' {
		return parseBacktickSegment(s, start, segIdx, allowComma, cfg)
	}

	end := start
	for end < len(s) {
		b := s[end]
		if b == '.' || (allowComma && b == ',') {
			break
		}
		if b == '`' {
			return Segment{}, 0, 0, cfg.errCfg.newError(ReasonInvalidSyntax, ErrInvalidSyntax, "Unexpected backtick inside unquoted segment.", nil)
		}
		end++
	}

	raw := s[start:end]
	if raw == "" {
		return Segment{}, 0, 0, cfg.errCfg.newError(ReasonInvalidSyntax, ErrInvalidSyntax, "Field mask path contains an empty segment.", nil)
	}

	var delim byte
	if end < len(s) {
		delim = s[end]
	}

	seg, err := classifyUnquotedSegment(raw, segIdx, cfg)
	if err != nil {
		return Segment{}, 0, 0, err
	}
	return seg, end, delim, nil
}

func parseBacktickSegment(s string, start, segIdx int, allowComma bool, cfg parseConfig) (Segment, int, byte, error) {
	if !cfg.allowMapKeys {
		return Segment{}, 0, 0, cfg.errCfg.newError(
			ReasonMapKeyNotAllowed,
			ErrMapKeyNotAllowed,
			"Backtick-quoted map keys require map key traversal to be enabled.",
			nil,
		)
	}
	if segIdx == 0 {
		return Segment{}, 0, 0, cfg.errCfg.newError(
			ReasonInvalidSyntax,
			ErrInvalidSyntax,
			"Map key cannot appear as the top-level segment of a field mask path.",
			nil,
		)
	}

	var sb strings.Builder
	i := start + 1
	closed := false
	for i < len(s) {
		if s[i] == '`' {
			if i+1 < len(s) && s[i+1] == '`' {
				sb.WriteByte('`')
				i += 2
				continue
			}
			i++
			closed = true
			break
		}
		sb.WriteByte(s[i])
		i++
	}
	if !closed {
		return Segment{}, 0, 0, cfg.errCfg.newError(ReasonInvalidSyntax, ErrInvalidSyntax, "Unclosed backtick in field mask segment.", nil)
	}

	var delim byte
	if i < len(s) {
		b := s[i]
		if b != '.' && (!allowComma || b != ',') {
			return Segment{}, 0, 0, cfg.errCfg.newError(ReasonInvalidSyntax, ErrInvalidSyntax, "Unexpected character after closing backtick in field mask segment.", nil)
		}
		delim = b
	}

	return Segment{kind: SegmentMapKey, value: sb.String()}, i, delim, nil
}

func classifyUnquotedSegment(raw string, segIdx int, cfg parseConfig) (Segment, error) {
	if raw == "*" {
		if segIdx > 0 && !cfg.allowCollectionWildcards {
			return Segment{}, cfg.errCfg.newError(
				ReasonWildcardNotAllowed,
				ErrWildcardNotAllowed,
				"Collection wildcards require collection wildcard support to be enabled.",
				nil,
			)
		}
		return Segment{kind: SegmentWildcard, value: "*"}, nil
	}
	if isAllASCIIDigits(raw) {
		if !cfg.allowMapKeys || segIdx == 0 {
			return Segment{}, cfg.errCfg.newError(
				ReasonRepeatedIndexNotAllowed,
				ErrRepeatedIndexNotAllowed,
				fmt.Sprintf("Numeric segment %q is not allowed in field mask paths.", raw),
				map[string]string{"segment": raw},
			)
		}
		return Segment{kind: SegmentMapKey, value: raw}, nil
	}
	if isFieldIdentifier(raw) {
		return Segment{kind: SegmentField, value: raw}, nil
	}
	return Segment{}, cfg.errCfg.newError(
		ReasonInvalidSyntax,
		ErrInvalidSyntax,
		fmt.Sprintf("Invalid field mask segment %q.", raw),
		map[string]string{"segment": raw},
	)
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

func isAlreadyNormalized(paths []Path) bool {
	for i := 1; i < len(paths); i++ {
		if comparePaths(paths[i-1], paths[i]) >= 0 {
			return false
		}
		if paths[i-1].Covers(paths[i]) {
			return false
		}
	}
	return true
}

// IsOmitted reports whether m represents an omitted field mask parameter.
func (m Mask) IsOmitted() bool {
	return m.state == maskStateOmitted
}

// IsEmpty reports whether m represents an explicitly provided empty field mask.
func (m Mask) IsEmpty() bool {
	return m.state == maskStateEmpty
}

// IsWildcard reports whether m is the top-level wildcard "*".
func (m Mask) IsWildcard() bool {
	return m.state == maskStateWildcard
}

// Len returns the number of paths in m (0 for omitted or empty, 1 for wildcard).
func (m Mask) Len() int {
	switch m.state {
	case maskStateWildcard:
		return 1
	case maskStatePaths:
		return len(m.paths)
	default:
		return 0
	}
}

// Paths returns an iterator yielding each parsed [Path] in m.
func (m Mask) Paths() iter.Seq[Path] {
	return func(yield func(Path) bool) {
		switch m.state {
		case maskStateOmitted, maskStateEmpty:
			return
		case maskStateWildcard:
			yield(wildcardPath)
		case maskStatePaths:
			for _, p := range m.paths {
				if !yield(p) {
					return
				}
			}
		}
	}
}

// PathStrings returns a fresh slice of canonical path strings in m, or nil for omitted or empty masks.
func (m Mask) PathStrings() []string {
	switch m.state {
	case maskStateWildcard:
		return []string{"*"}
	case maskStatePaths:
		out := make([]string, len(m.paths))
		for i, p := range m.paths {
			out[i] = p.raw
		}
		return out
	default:
		return nil
	}
}

// Covers reports whether m covers path at segment boundaries (including wildcard coverage).
// Returns false for omitted, empty, empty-string, or syntactically invalid paths.
func (m Mask) Covers(path string) bool {
	if m.state == maskStateOmitted || m.state == maskStateEmpty || path == "" {
		return false
	}
	if !utf8.ValidString(path) {
		return false
	}
	target, err := parseSinglePath(path, parseConfig{
		maxPaths:                 DefaultMaxPaths,
		maxDepth:                 math.MaxInt,
		allowMapKeys:             true,
		allowCollectionWildcards: true,
	})
	if err != nil {
		return false
	}
	if m.state == maskStateWildcard {
		return true
	}
	for _, p := range m.paths {
		if p.Covers(target) {
			return true
		}
	}
	return false
}

// Normalize returns a canonical [Mask] with paths sorted lexicographically and
// duplicate or ancestor-subsumed descendant paths removed. Already-normalized masks
// are returned without allocation.
func (m Mask) Normalize() Mask {
	if m.state != maskStatePaths || m.normalized {
		return m
	}
	sorted := make([]Path, len(m.paths))
	copy(sorted, m.paths)
	slices.SortFunc(sorted, comparePaths)

	kept := sorted[:0]
	for _, p := range sorted {
		if len(kept) > 0 && kept[len(kept)-1].Covers(p) {
			continue
		}
		kept = append(kept, p)
	}
	return Mask{
		state:      maskStatePaths,
		paths:      kept,
		normalized: true,
	}
}

// Equal reports whether m and other have the same state and equivalent normalized path sets.
func (m Mask) Equal(other Mask) bool {
	if m.state != other.state {
		return false
	}
	if m.state != maskStatePaths {
		return true
	}
	a := m.Normalize()
	b := other.Normalize()
	if len(a.paths) != len(b.paths) {
		return false
	}
	for i := range a.paths {
		if !a.paths[i].Equal(b.paths[i]) {
			return false
		}
	}
	return true
}

// String returns the comma-separated canonical string form of m, "*" for wildcard,
// or "" for omitted and empty masks.
func (m Mask) String() string {
	switch m.state {
	case maskStateWildcard:
		return "*"
	case maskStatePaths:
		if len(m.paths) == 1 {
			return m.paths[0].raw
		}
		var sb strings.Builder
		for i, p := range m.paths {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString(p.raw)
		}
		return sb.String()
	default:
		return ""
	}
}
