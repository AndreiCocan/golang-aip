package ordering

import (
	"fmt"
	"iter"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ValueType identifies the data type of a sortable schema field or typed [Value].
type ValueType uint8

const (
	// TypeUnspecified indicates an uninitialized or null value type.
	TypeUnspecified ValueType = iota
	// TypeString represents a UTF-8 string ordered lexicographically by byte sequence.
	TypeString
	// TypeInt64 represents a signed 64-bit integer.
	TypeInt64
	// TypeUint64 represents an unsigned 64-bit integer.
	TypeUint64
	// TypeFloat64 represents a 64-bit IEEE-754 floating-point number with total NaN ordering.
	TypeFloat64
	// TypeBool represents a boolean ordered with false before true.
	TypeBool
	// TypeTimestamp represents a point in time normalized to UTC.
	TypeTimestamp
	// TypeDuration represents a signed nanosecond-precision duration.
	TypeDuration
	// TypeEnum represents a bounded set of case-sensitive string names ordered by declaration index.
	TypeEnum
	// TypeBytes represents an opaque byte slice ordered lexicographically.
	TypeBytes
	// TypeCustom represents an application-defined value ordered by a [ValueComparator].
	TypeCustom
)

// Valid reports whether t is a defined concrete [ValueType] (excluding [TypeUnspecified]).
func (t ValueType) Valid() bool {
	return t >= TypeString && t <= TypeCustom
}

// String returns the canonical uppercase name of t, or "VALUE_TYPE(n)" for undefined values.
func (t ValueType) String() string {
	switch t {
	case TypeUnspecified:
		return "UNSPECIFIED"
	case TypeString:
		return "STRING"
	case TypeInt64:
		return "INT64"
	case TypeUint64:
		return "UINT64"
	case TypeFloat64:
		return "FLOAT64"
	case TypeBool:
		return "BOOL"
	case TypeTimestamp:
		return "TIMESTAMP"
	case TypeDuration:
		return "DURATION"
	case TypeEnum:
		return "ENUM"
	case TypeBytes:
		return "BYTES"
	case TypeCustom:
		return "CUSTOM"
	default:
		return "VALUE_TYPE(" + strconv.FormatUint(uint64(t), 10) + ")"
	}
}

// FieldSpec declares a single sortable field in [SchemaConfig.Fields].
// Type may be left as [TypeUnspecified] when the schema is used only for query
// validation or SQL compilation, provided EnumValues is empty and Compare is nil.
type FieldSpec struct {
	Path       string
	Type       ValueType
	Nulls      NullsOrder
	EnumValues []string
	Compare    ValueComparator
}

// Paths converts field path strings into [FieldSpec] entries with [TypeUnspecified]
// and [NullsDefault]. Passing zero paths returns nil.
func Paths(paths ...string) []FieldSpec {
	if len(paths) == 0 {
		return nil
	}
	specs := make([]FieldSpec, len(paths))
	for i, p := range paths {
		specs[i] = FieldSpec{Path: p}
	}
	return specs
}

// SchemaConfig configures field allowlists, default ordering, tie-breakers,
// aliases, and cross-parent policies for [NewSchema] and [MustNewSchema].
type SchemaConfig struct {
	// Fields lists the allowed sortable fields. Must be non-empty.
	Fields []FieldSpec
	// DefaultOrder sets the fallback ordering expression applied when a client
	// submits an empty order_by. Parsed with strict default syntax when non-empty.
	DefaultOrder string
	// TieBreaker sets deterministic tie-breaker terms appended to every resolved
	// [Plan] for fields not already present. Parsed with strict default syntax when non-empty.
	TieBreaker string
	// CamelCaseAliases enables automatic lowerCamelCase alias lookup for
	// snake_case field segments. Collisions fail [NewSchema] with [ErrInvalidSchema].
	CamelCaseAliases bool
	// DisableTraversal rejects multi-segment dotted paths in [NewSchema]
	// ([ErrInvalidSchema]) and during resolution ([ErrTraversalNotAllowed]).
	DisableTraversal bool
	// AllowCrossParent permits explicit non-empty order_by expressions on
	// wildcard-parent requests by default.
	AllowCrossParent bool
}

// ResolveOptions configures resolution policies, structured error metadata, and
// parse options for [Schema.Resolve], [Schema.MustResolve], [Schema.Parse], and
// [Schema.MustParse].
//
// The zero value enforces single-parent semantics, default parse limits, and
// [DefaultErrorDomain] without a field violation. Passing invalid options or
// more than one ResolveOptions struct fails with [ErrInvalidOption].
type ResolveOptions struct {
	// WildcardParent indicates a cross-parent list request. Non-empty order_by
	// expressions fail with [ErrCrossParentNotAllowed] unless cross-parent
	// ordering is enabled on the [Schema] or via AllowCrossParent. Resolved
	// plans report [Plan.BestEffort] as true.
	WildcardParent bool
	// AllowCrossParent permits explicit non-empty order_by expressions on a
	// wildcard-parent request for this call.
	AllowCrossParent bool
	// Field attaches an [aipstatus.BadRequest] field violation to validation
	// errors when non-empty. Also inherited by [Schema.Parse] when Parse.Field is empty.
	Field string
	// ErrorDomain overrides [DefaultErrorDomain] on validation errors when
	// non-empty. Also inherited by [Schema.Parse] when Parse.ErrorDomain is empty.
	ErrorDomain string
	// Parse configures syntax parsing and limits for [Schema.Parse] and [Schema.MustParse].
	Parse ParseOptions
}

// Field is an immutable, validated sortable field definition belonging to a [Schema].
// All read methods are safe to call on a nil receiver.
type Field struct {
	path         string
	segCount     int
	inlineSegs   [inlineSegmentCap]string
	overflowSegs []string
	valueType    ValueType
	nulls        NullsOrder
	enumValues   []string
	enumIndex    map[string]int
	compare      ValueComparator
}

func (f *Field) segmentAt(i int) string {
	if i < inlineSegmentCap {
		return f.inlineSegs[i]
	}
	return f.overflowSegs[i-inlineSegmentCap]
}

// Path returns the canonical dot-separated path of f, or "" if f is nil.
func (f *Field) Path() string {
	if f == nil {
		return ""
	}
	return f.path
}

// Len returns the number of dot-separated segments in f, or 0 if f is nil.
func (f *Field) Len() int {
	if f == nil {
		return 0
	}
	return f.segCount
}

// Segment returns the segment at index and true, or ("", false) if f is nil or index is out of range.
func (f *Field) Segment(index int) (string, bool) {
	if f == nil || index < 0 || index >= f.segCount {
		return "", false
	}
	return f.segmentAt(index), true
}

// Segments returns an iterator yielding each segment of f in order.
// It yields nothing if f is nil.
func (f *Field) Segments() iter.Seq[string] {
	return func(yield func(string) bool) {
		if f == nil {
			return
		}
		for i := range f.segCount {
			if !yield(f.segmentAt(i)) {
				return
			}
		}
	}
}

// Type returns the [ValueType] of f, or [TypeUnspecified] if f is nil.
func (f *Field) Type() ValueType {
	if f == nil {
		return TypeUnspecified
	}
	return f.valueType
}

// Nulls returns the configured [NullsOrder] of f, or [NullsDefault] if f is nil.
func (f *Field) Nulls() NullsOrder {
	if f == nil {
		return NullsDefault
	}
	return f.nulls
}

// EnumValues returns an iterator over the declared enum values of f in declaration order.
// It yields nothing if f is nil or not of type [TypeEnum].
func (f *Field) EnumValues() iter.Seq[string] {
	return func(yield func(string) bool) {
		if f == nil {
			return
		}
		for _, v := range f.enumValues {
			if !yield(v) {
				return
			}
		}
	}
}

// EnumIndex returns the zero-based declaration index of value in f, or (0, false)
// if f is nil, not an enum field, or value is not declared.
func (f *Field) EnumIndex(value string) (int, bool) {
	if f == nil || f.enumIndex == nil {
		return 0, false
	}
	idx, ok := f.enumIndex[value]
	return idx, ok
}

// HasCustomComparator reports whether f was configured with a [ValueComparator].
func (f *Field) HasCustomComparator() bool {
	return f != nil && f.compare != nil
}

// Schema is an immutable, validated allowlist of sortable resource fields along with
// optional default ordering, deterministic tie-breakers, alias rules, and cross-parent policy.
//
// Schema values are safe for concurrent read access, and all read methods are safe to
// call on a nil receiver.
type Schema struct {
	fields           []*Field
	fieldIndex       map[string]*Field
	aliasIndex       map[string]*Field
	defaultOrder     Order
	defaultClauses   []Clause
	tieBreaker       Order
	tieBreakerClause []Clause
	camelCaseAliases bool
	disableTraversal bool
	allowCrossParent bool
}

// NewSchema validates cfg and constructs an immutable [*Schema].
//
// Empty Fields, invalid or duplicate paths, multi-segment paths with
// DisableTraversal, invalid types or nulls orders, unspecified types paired with
// EnumValues or Compare, invalid enum definitions, camelCase alias collisions,
// or invalid default or tie-breaker expressions return an error wrapping
// [ErrInvalidSchema].
func NewSchema(cfg SchemaConfig) (*Schema, error) {
	if len(cfg.Fields) == 0 {
		return nil, fmt.Errorf("%w: schema must define at least one field", ErrInvalidSchema)
	}

	fields, fieldIndex, err := buildFields(cfg.Fields, cfg.DisableTraversal)
	if err != nil {
		return nil, err
	}

	var aliasIndex map[string]*Field
	if cfg.CamelCaseAliases {
		aliasIndex, err = buildCamelAliases(fields)
		if err != nil {
			return nil, err
		}
	}

	s := &Schema{
		fields:           fields,
		fieldIndex:       fieldIndex,
		aliasIndex:       aliasIndex,
		camelCaseAliases: cfg.CamelCaseAliases,
		disableTraversal: cfg.DisableTraversal,
		allowCrossParent: cfg.AllowCrossParent,
	}

	if cfg.DefaultOrder != "" {
		ord, clauses, err := s.compileSchemaOrder("default order", cfg.DefaultOrder, false)
		if err != nil {
			return nil, err
		}
		s.defaultOrder = ord
		s.defaultClauses = clauses
	}

	if cfg.TieBreaker != "" {
		ord, clauses, err := s.compileSchemaOrder("tie-breaker", cfg.TieBreaker, true)
		if err != nil {
			return nil, err
		}
		s.tieBreaker = ord
		s.tieBreakerClause = clauses
	}

	return s, nil
}

// MustNewSchema calls [NewSchema] and panics if schema construction fails.
func MustNewSchema(cfg SchemaConfig) *Schema {
	s, err := NewSchema(cfg)
	if err != nil {
		panic(err)
	}
	return s
}

func buildFields(specs []FieldSpec, disableTraversal bool) ([]*Field, map[string]*Field, error) {
	fields := make([]*Field, 0, len(specs))
	seen := make(map[string]struct{}, len(specs))

	for _, spec := range specs {
		f, err := buildSingleField(spec, disableTraversal, seen)
		if err != nil {
			return nil, nil, err
		}
		fields = append(fields, f)
	}

	var index map[string]*Field
	if len(fields) > linearScanThreshold {
		index = make(map[string]*Field, len(fields))
		for _, f := range fields {
			index[f.path] = f
		}
	}
	return fields, index, nil
}

func buildSingleField(spec FieldSpec, disableTraversal bool, seen map[string]struct{}) (*Field, error) {
	f, err := parseSchemaFieldPath(spec.Path)
	if err != nil {
		return nil, err
	}
	if disableTraversal && f.segCount > 1 {
		return nil, fmt.Errorf("%w: field %q uses traversal while DisableTraversal is enabled", ErrInvalidSchema, spec.Path)
	}
	if _, dup := seen[spec.Path]; dup {
		return nil, fmt.Errorf("%w: duplicate field %q", ErrInvalidSchema, spec.Path)
	}
	seen[spec.Path] = struct{}{}

	if spec.Type != TypeUnspecified && !spec.Type.Valid() {
		return nil, fmt.Errorf("%w: field %q has invalid type %s", ErrInvalidSchema, spec.Path, spec.Type)
	}
	if spec.Type == TypeUnspecified && spec.Compare != nil {
		return nil, fmt.Errorf("%w: field %q with custom comparator must declare a concrete type", ErrInvalidSchema, spec.Path)
	}
	if !spec.Nulls.Valid() {
		return nil, fmt.Errorf("%w: field %q has invalid nulls order %s", ErrInvalidSchema, spec.Path, spec.Nulls)
	}

	if err := populateEnumField(f, spec); err != nil {
		return nil, err
	}

	f.valueType = spec.Type
	f.nulls = spec.Nulls
	f.compare = spec.Compare
	return f, nil
}

func parseSchemaFieldPath(path string) (*Field, error) {
	if path == "" || !utf8.ValidString(path) {
		return nil, fmt.Errorf("%w: invalid field path %q", ErrInvalidSchema, path)
	}
	f := &Field{path: path}
	rem := path
	for {
		dot := strings.IndexByte(rem, '.')
		var seg string
		if dot < 0 {
			seg = rem
		} else {
			seg = rem[:dot]
		}
		if !isSchemaIdentifier(seg) {
			return nil, fmt.Errorf("%w: invalid field path %q", ErrInvalidSchema, path)
		}
		if f.segCount < inlineSegmentCap {
			f.inlineSegs[f.segCount] = seg
		} else {
			f.overflowSegs = append(f.overflowSegs, seg)
		}
		f.segCount++
		if dot < 0 {
			return f, nil
		}
		rem = rem[dot+1:]
	}
}

func isSchemaIdentifier(s string) bool {
	if s == "" || !isIdentStart(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		if !isIdentPart(s[i]) {
			return false
		}
	}
	return true
}

func populateEnumField(f *Field, spec FieldSpec) error {
	if spec.Type != TypeEnum {
		if len(spec.EnumValues) > 0 {
			return fmt.Errorf("%w: field %q of type %s must not declare enum values", ErrInvalidSchema, spec.Path, spec.Type)
		}
		return nil
	}
	if len(spec.EnumValues) == 0 {
		return fmt.Errorf("%w: enum field %q must declare at least one value", ErrInvalidSchema, spec.Path)
	}
	vals := slices.Clone(spec.EnumValues)
	idx := make(map[string]int, len(vals))
	for i, v := range vals {
		if v == "" || !utf8.ValidString(v) {
			return fmt.Errorf("%w: enum field %q has invalid enum value %q", ErrInvalidSchema, spec.Path, v)
		}
		if _, dup := idx[v]; dup {
			return fmt.Errorf("%w: enum field %q has duplicate enum value %q", ErrInvalidSchema, spec.Path, v)
		}
		idx[v] = i
	}
	f.enumValues = vals
	f.enumIndex = idx
	return nil
}

func buildCamelAliases(fields []*Field) (map[string]*Field, error) {
	seenCamel := make(map[string]*Field, len(fields))
	var aliases map[string]*Field
	for _, f := range fields {
		camel := snakeToCamelPath(f.path)
		if existing, dup := seenCamel[camel]; dup {
			return nil, fmt.Errorf(
				"%w: camelCase alias %q collides between %q and %q",
				ErrInvalidSchema,
				camel,
				existing.path,
				f.path,
			)
		}
		seenCamel[camel] = f
		if camel != f.path {
			if aliases == nil {
				aliases = make(map[string]*Field)
			}
			aliases[camel] = f
		}
	}
	return aliases, nil
}

func snakeToCamelPath(path string) string {
	if strings.IndexByte(path, '_') < 0 {
		return path
	}
	var b strings.Builder
	b.Grow(len(path))
	upperNext := false
	for i := range len(path) {
		c := path[i]
		if c == '.' {
			upperNext = false
			b.WriteByte('.')
			continue
		}
		if c == '_' {
			upperNext = true
			continue
		}
		if upperNext && c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		upperNext = false
		b.WriteByte(c)
	}
	return b.String()
}

func matchesFieldCamelSegments(inputPath string, f *Field) bool {
	rem := inputPath
	segIdx := 0
	for {
		if segIdx >= f.segCount {
			return false
		}
		dot := strings.IndexByte(rem, '.')
		var seg string
		if dot < 0 {
			seg = rem
		} else {
			seg = rem[:dot]
		}
		canonSeg := f.segmentAt(segIdx)
		if seg != canonSeg && !equalsSnakeToCamel(seg, canonSeg) {
			return false
		}
		segIdx++
		if dot < 0 {
			return segIdx == f.segCount
		}
		rem = rem[dot+1:]
	}
}

func equalsSnakeToCamel(candidate, canonical string) bool {
	ci := 0
	upperNext := false
	for i := range len(canonical) {
		c := canonical[i]
		if c == '_' {
			upperNext = true
			continue
		}
		if upperNext && c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		upperNext = false
		if ci >= len(candidate) || candidate[ci] != c {
			return false
		}
		ci++
	}
	return ci == len(candidate)
}

func (s *Schema) compileSchemaOrder(label, raw string, isTieBreaker bool) (Order, []Clause, error) {
	parsed, err := parseOrder(raw, defaultParseConfig())
	if err != nil {
		return Order{}, nil, fmt.Errorf("%w: invalid %s %q: %v", ErrInvalidSchema, label, raw, err)
	}
	if parsed.IsEmpty() {
		return Order{}, nil, fmt.Errorf("%w: %s must not be empty", ErrInvalidSchema, label)
	}

	var canonOrder Order
	clauses := make([]Clause, 0, parsed.Len())
	seen := make(map[string]struct{}, parsed.Len())
	for i := range parsed.Len() {
		term := parsed.termAt(i)
		f, ok := s.Lookup(term.path)
		if !ok {
			return Order{}, nil, fmt.Errorf("%w: %s references unknown field %q", ErrInvalidSchema, label, term.path)
		}
		if _, dup := seen[f.path]; dup {
			return Order{}, nil, fmt.Errorf("%w: %s contains duplicate field %q", ErrInvalidSchema, label, f.path)
		}
		seen[f.path] = struct{}{}
		appendOrderTerm(&canonOrder, termFromField(f, term.dir))
		clauses = append(clauses, Clause{
			field:        f,
			dir:          term.dir,
			isTieBreaker: isTieBreaker,
		})
	}
	return canonOrder, clauses, nil
}

func termFromField(f *Field, dir Direction) Term {
	t := Term{
		path:       f.path,
		segCount:   f.segCount,
		inlineSegs: f.inlineSegs,
		dir:        dir,
	}
	if len(f.overflowSegs) > 0 {
		t.overflowSegs = slices.Clone(f.overflowSegs)
	}
	return t
}

// Lookup finds a sortable field by its canonical path (or a lowerCamelCase alias when
// [SchemaConfig.CamelCaseAliases] is enabled). It returns (nil, false) if s is nil or path is not found.
func (s *Schema) Lookup(path string) (*Field, bool) {
	if s == nil || path == "" {
		return nil, false
	}
	if s.fieldIndex != nil {
		if f, ok := s.fieldIndex[path]; ok {
			return f, true
		}
	} else {
		for _, f := range s.fields {
			if f.path == path {
				return f, true
			}
		}
	}
	if !s.camelCaseAliases {
		return nil, false
	}
	if s.aliasIndex != nil {
		if f, ok := s.aliasIndex[path]; ok {
			return f, true
		}
	}
	if strings.IndexByte(path, '.') >= 0 {
		for _, f := range s.fields {
			if f.segCount > 1 && matchesFieldCamelSegments(path, f) {
				return f, true
			}
		}
	}
	return nil, false
}

// Fields returns an iterator yielding all declared fields of s in declaration order.
// It yields nothing if s is nil.
func (s *Schema) Fields() iter.Seq[*Field] {
	return func(yield func(*Field) bool) {
		if s == nil {
			return
		}
		for _, f := range s.fields {
			if !yield(f) {
				return
			}
		}
	}
}

// DefaultOrder returns the canonical default [Order] configured via [SchemaConfig.DefaultOrder],
// or an empty [Order] if none was configured or s is nil.
func (s *Schema) DefaultOrder() Order {
	if s == nil {
		return Order{}
	}
	return s.defaultOrder
}

// TieBreaker returns the canonical tie-breaker [Order] configured via [SchemaConfig.TieBreaker],
// or an empty [Order] if none was configured or s is nil.
func (s *Schema) TieBreaker() Order {
	if s == nil {
		return Order{}
	}
	return s.tieBreaker
}

// CamelCaseAliases reports whether lowerCamelCase field aliases are enabled on s.
func (s *Schema) CamelCaseAliases() bool {
	return s != nil && s.camelCaseAliases
}

// TraversalEnabled reports whether dotted field paths are permitted by s.
func (s *Schema) TraversalEnabled() bool {
	return s != nil && !s.disableTraversal
}

// CrossParentAllowed reports whether explicit ordering on wildcard-parent requests
// is permitted by default on s.
func (s *Schema) CrossParentAllowed() bool {
	return s != nil && s.allowCrossParent
}

// Clause is a single resolved ordering directive binding a schema [*Field] to a
// [Direction] and tie-breaker marker.
type Clause struct {
	field        *Field
	dir          Direction
	isTieBreaker bool
}

// Path returns the canonical dot-separated path of c's field, or "" for a zero value.
func (c Clause) Path() string {
	return c.field.Path()
}

// Len returns the number of segments in c's field path, or 0 for a zero value.
func (c Clause) Len() int {
	return c.field.Len()
}

// Segment returns the segment at index of c's field path and true, or ("", false) if out of range.
func (c Clause) Segment(index int) (string, bool) {
	return c.field.Segment(index)
}

// Segments returns an iterator yielding each segment of c's field path in order.
func (c Clause) Segments() iter.Seq[string] {
	return c.field.Segments()
}

// Direction returns the sort [Direction] of c.
func (c Clause) Direction() Direction {
	return c.dir
}

// IsDesc reports whether c sorts in descending order.
func (c Clause) IsDesc() bool {
	return c.dir == Desc
}

// Nulls returns the configured [NullsOrder] of c's field, or [NullsDefault] for a zero value.
func (c Clause) Nulls() NullsOrder {
	return c.field.Nulls()
}

// EffectiveNulls returns the concrete [NullsFirst] or [NullsLast] ordering for c
// after resolving [NullsDefault] against c's [Direction].
func (c Clause) EffectiveNulls() NullsOrder {
	return c.Nulls().Effective(c.dir)
}

// Field returns the schema [*Field] referenced by c, or nil for a zero value.
func (c Clause) Field() *Field {
	return c.field
}

// IsTieBreaker reports whether c was appended from the schema's tie-breaker configuration.
func (c Clause) IsTieBreaker() bool {
	return c.isTieBreaker
}

// String returns the canonical wire form of c ("path" or "path desc"), or "" for a zero value.
func (c Clause) String() string {
	if c.field == nil {
		return ""
	}
	if c.dir == Desc {
		return c.field.path + " desc"
	}
	return c.field.path
}

const inlineClauseCap = 4

// Plan is an immutable, schema-validated sequence of [Clause] directives ready for
// query generation or in-memory sorting via [Sort] and [Compare].
//
// Plan values are safe for concurrent read access, and all read methods are safe to
// call on a nil receiver.
type Plan struct {
	schema          *Schema
	requested       Order
	clauseCount     int
	inlineClauses   [inlineClauseCap]Clause
	overflowClauses []Clause
	usedDefault     bool
	hasTieBreaker   bool
	bestEffort      bool
}

func appendPlanClause(p *Plan, c Clause) {
	if p.clauseCount < inlineClauseCap {
		p.inlineClauses[p.clauseCount] = c
	} else {
		p.overflowClauses = append(p.overflowClauses, c)
	}
	p.clauseCount++
}

func (p *Plan) clauseAt(i int) Clause {
	if i < inlineClauseCap {
		return p.inlineClauses[i]
	}
	return p.overflowClauses[i-inlineClauseCap]
}

func (p *Plan) containsPath(path string) bool {
	for i := range p.clauseCount {
		if p.clauseAt(i).field.path == path {
			return true
		}
	}
	return false
}

// IsEmpty reports whether p is nil or contains zero clauses.
func (p *Plan) IsEmpty() bool {
	return p == nil || p.clauseCount == 0
}

// Len returns the number of clauses in p, or 0 if p is nil.
func (p *Plan) Len() int {
	if p == nil {
		return 0
	}
	return p.clauseCount
}

// Clause returns the clause at index and true, or the zero [Clause] and false if p is nil or index is out of range.
func (p *Plan) Clause(index int) (Clause, bool) {
	if p == nil || index < 0 || index >= p.clauseCount {
		return Clause{}, false
	}
	return p.clauseAt(index), true
}

// Clauses returns an iterator yielding each [Clause] of p in priority order.
// It yields nothing if p is nil.
func (p *Plan) Clauses() iter.Seq[Clause] {
	return func(yield func(Clause) bool) {
		if p == nil {
			return
		}
		for i := range p.clauseCount {
			if !yield(p.clauseAt(i)) {
				return
			}
		}
	}
}

// Schema returns the [*Schema] that produced p, or nil if p is nil.
func (p *Plan) Schema() *Schema {
	if p == nil {
		return nil
	}
	return p.schema
}

// Requested returns the client [Order] originally passed to [Schema.Resolve] or parsed
// by [Schema.Parse], or an empty [Order] if p is nil.
func (p *Plan) Requested() Order {
	if p == nil {
		return Order{}
	}
	return p.requested
}

// UsedDefault reports whether p was populated from the schema's configured default order.
func (p *Plan) UsedDefault() bool {
	return p != nil && p.usedDefault
}

// HasTieBreaker reports whether at least one tie-breaker clause was appended to p.
func (p *Plan) HasTieBreaker() bool {
	return p != nil && p.hasTieBreaker
}

// BestEffort reports whether p was resolved for a wildcard-parent request where ordering
// across parent collections is best-effort.
func (p *Plan) BestEffort() bool {
	return p != nil && p.bestEffort
}

// String returns the canonical comma-separated representation of p's clauses,
// or "" if p is nil or empty.
func (p *Plan) String() string {
	if p == nil || p.clauseCount == 0 {
		return ""
	}
	if p.clauseCount == 1 {
		return p.clauseAt(0).String()
	}
	var b strings.Builder
	for i := range p.clauseCount {
		if i > 0 {
			b.WriteString(", ")
		}
		c := p.clauseAt(i)
		b.WriteString(c.field.path)
		if c.dir == Desc {
			b.WriteString(" desc")
		}
	}
	return b.String()
}

type resolveConfig struct {
	errCfg           errorConfig
	wildcardParent   bool
	allowCrossParent bool
}

func buildResolveConfigs(opts []ResolveOptions) (parseConfig, resolveConfig, error) {
	if len(opts) > 1 {
		return parseConfig{}, resolveConfig{}, fmt.Errorf("%w: at most one ResolveOptions may be provided", ErrInvalidOption)
	}
	if len(opts) == 0 {
		return defaultParseConfig(), resolveConfig{}, nil
	}
	o := opts[0]
	pCfg, err := buildParseConfigFromOption(o.Parse)
	if err != nil {
		return parseConfig{}, resolveConfig{}, err
	}
	rCfg := resolveConfig{
		wildcardParent:   o.WildcardParent,
		allowCrossParent: o.AllowCrossParent,
	}
	if o.Field != "" {
		if err := applyFieldOption(&rCfg.errCfg, o.Field); err != nil {
			return parseConfig{}, resolveConfig{}, err
		}
		if pCfg.errCfg.field == "" {
			pCfg.errCfg.field = rCfg.errCfg.field
		}
	} else if pCfg.errCfg.field != "" {
		rCfg.errCfg.field = pCfg.errCfg.field
	}
	if o.ErrorDomain != "" {
		if err := applyDomainOption(&rCfg.errCfg, o.ErrorDomain); err != nil {
			return parseConfig{}, resolveConfig{}, err
		}
		if pCfg.errCfg.domain == "" {
			pCfg.errCfg.domain = rCfg.errCfg.domain
		}
	} else if pCfg.errCfg.domain != "" {
		rCfg.errCfg.domain = pCfg.errCfg.domain
	}
	return pCfg, rCfg, nil
}

// Resolve validates order against s, applies configured defaults and deduplicated
// tie-breakers, enforces traversal and wildcard-parent policies, and returns an immutable [*Plan].
//
// Passing invalid options or more than one [ResolveOptions] returns [ErrInvalidOption],
// and a nil receiver returns [ErrInvalidSchema]. Validation failures return an
// [*aipstatus.Error] with [aipstatus.CodeInvalidArgument] wrapping
// [ErrCrossParentNotAllowed], [ErrTraversalNotAllowed], [ErrUnknownField], or
// [ErrDuplicateField].
func (s *Schema) Resolve(order Order, opts ...ResolveOptions) (*Plan, error) {
	_, cfg, err := buildResolveConfigs(opts)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return nil, fmt.Errorf("%w: nil schema", ErrInvalidSchema)
	}
	return s.resolve(order, cfg)
}

// MustResolve calls [Schema.Resolve] and panics if resolution fails.
func (s *Schema) MustResolve(order Order, opts ...ResolveOptions) *Plan {
	p, err := s.Resolve(order, opts...)
	if err != nil {
		panic(err)
	}
	return p
}

// Parse parses raw and resolves the resulting [Order] against s in a single step.
//
// Passing invalid options or more than one [ResolveOptions] returns [ErrInvalidOption],
// and a nil receiver returns [ErrInvalidSchema]. Syntax, limit, and schema validation
// failures return an [*aipstatus.Error] with [aipstatus.CodeInvalidArgument] wrapping
// the corresponding Err* sentinel.
func (s *Schema) Parse(raw string, opts ...ResolveOptions) (*Plan, error) {
	pCfg, rCfg, err := buildResolveConfigs(opts)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return nil, fmt.Errorf("%w: nil schema", ErrInvalidSchema)
	}
	order, err := parseOrder(raw, pCfg)
	if err != nil {
		return nil, err
	}
	return s.resolve(order, rCfg)
}

// MustParse calls [Schema.Parse] and panics if parsing or resolution fails.
func (s *Schema) MustParse(raw string, opts ...ResolveOptions) *Plan {
	p, err := s.Parse(raw, opts...)
	if err != nil {
		panic(err)
	}
	return p
}

func (s *Schema) resolve(order Order, cfg resolveConfig) (*Plan, error) {
	if cfg.wildcardParent && !order.IsEmpty() && !s.allowCrossParent && !cfg.allowCrossParent {
		return nil, cfg.errCfg.newError(
			ReasonCrossParentNotAllowed,
			ErrCrossParentNotAllowed,
			"Ordering is not supported on cross-parent requests.",
			nil,
		)
	}

	plan := &Plan{
		schema:     s,
		requested:  order,
		bestEffort: cfg.wildcardParent,
	}

	if order.IsEmpty() {
		if len(s.defaultClauses) > 0 {
			plan.usedDefault = true
			for _, c := range s.defaultClauses {
				appendPlanClause(plan, c)
			}
		}
	} else {
		if err := s.resolveRequestedTerms(plan, order, cfg); err != nil {
			return nil, err
		}
	}

	s.appendTieBreakers(plan)
	return plan, nil
}

func (s *Schema) resolveRequestedTerms(plan *Plan, order Order, cfg resolveConfig) error {
	var seen map[string]struct{}
	for i := range order.termCount {
		term := order.termAt(i)
		if s.disableTraversal && term.segCount > 1 {
			return cfg.errCfg.newError(
				ReasonTraversalNotAllowed,
				ErrTraversalNotAllowed,
				fmt.Sprintf("Field traversal is not allowed in %q.", term.path),
				map[string]string{
					"field": term.path,
				},
			)
		}
		f, ok := s.Lookup(term.path)
		if !ok {
			return cfg.errCfg.newError(
				ReasonUnknownField,
				ErrUnknownField,
				fmt.Sprintf("Unknown ordering field %q.", term.path),
				map[string]string{
					"field": term.path,
				},
			)
		}
		if isDuplicatePlanPath(plan, &seen, f.path) {
			return cfg.errCfg.newError(
				ReasonDuplicateField,
				ErrDuplicateField,
				fmt.Sprintf("Order by expression contains duplicate field %q.", f.path),
				map[string]string{
					"field": f.path,
				},
			)
		}
		appendPlanClause(plan, Clause{
			field:        f,
			dir:          term.dir,
			isTieBreaker: false,
		})
		if seen != nil {
			seen[f.path] = struct{}{}
		}
	}
	return nil
}

func isDuplicatePlanPath(plan *Plan, seen *map[string]struct{}, path string) bool {
	if *seen == nil && plan.clauseCount >= linearScanThreshold {
		m := make(map[string]struct{}, plan.clauseCount+1)
		for i := range plan.clauseCount {
			m[plan.clauseAt(i).field.path] = struct{}{}
		}
		*seen = m
	}
	if *seen != nil {
		_, dup := (*seen)[path]
		return dup
	}
	return plan.containsPath(path)
}

func (s *Schema) appendTieBreakers(plan *Plan) {
	if len(s.tieBreakerClause) == 0 {
		return
	}
	var seen map[string]struct{}
	if plan.clauseCount > linearScanThreshold {
		seen = make(map[string]struct{}, plan.clauseCount+len(s.tieBreakerClause))
		for i := range plan.clauseCount {
			seen[plan.clauseAt(i).field.path] = struct{}{}
		}
	}
	for _, tb := range s.tieBreakerClause {
		if seen != nil {
			if _, dup := seen[tb.field.path]; dup {
				continue
			}
			seen[tb.field.path] = struct{}{}
		} else if plan.containsPath(tb.field.path) {
			continue
		}
		appendPlanClause(plan, tb)
		plan.hasTieBreaker = true
	}
}
