package fields

import (
	"fmt"
	"iter"
	"strconv"
	"strings"
)

// Kind describes the structural category of a field in a [Schema].
type Kind uint8

const (
	// KindScalar represents a primitive or opaque leaf value.
	KindScalar Kind = iota + 1
	// KindMessage represents a nested structured object with optional child fields.
	KindMessage
	// KindRepeated represents an ordered or unordered list of elements.
	KindRepeated
	// KindMap represents a key-value map of entries.
	KindMap
)

const linearScanThreshold = 8

// Valid reports whether k is a defined [Kind] constant.
func (k Kind) Valid() bool {
	return k >= KindScalar && k <= KindMap
}

// String returns the canonical uppercase name of k, or "KIND(n)" for undefined values.
func (k Kind) String() string {
	switch k {
	case KindScalar:
		return "SCALAR"
	case KindMessage:
		return "MESSAGE"
	case KindRepeated:
		return "REPEATED"
	case KindMap:
		return "MAP"
	default:
		return "KIND(" + strconv.FormatUint(uint64(k), 10) + ")"
	}
}

// FieldSpec defines a single field when constructing a [Schema] via [NewSchema].
type FieldSpec struct {
	Name       string
	Kind       Kind
	Behaviors  Behavior
	Fields     []FieldSpec
	OneofGroup string
}

// SchemaOptions configures [NewSchema] and [MustNewSchema].
//
// The zero value disables lowerCamelCase field aliases. When multiple structs
// are supplied, boolean flags combine with logical OR.
type SchemaOptions struct {
	// CamelCaseAliases enables automatic lowerCamelCase alias lookup for
	// snake_case field names across [Schema.Lookup], [Schema.ResolvePath],
	// [Field.Child], [Schema.ResolveRead], [Schema.ResolveUpdate], and plan
	// Covers checks. Resolved plan entries always use canonical schema paths.
	// Collisions fail [NewSchema] with [ErrInvalidSchema].
	CamelCaseAliases bool
}

// Schema is an immutable, validated tree of resource field definitions used to
// resolve update, read, and create plans.
//
// Schema values are safe for concurrent read access, and all read methods are
// safe to call on a nil receiver.
type Schema struct {
	roots            []*Field
	rootIndex        map[string]*Field
	rootAliases      map[string]*Field
	camelCaseAliases bool
	fieldCount       int
	etagField        *Field
	identifierField  *Field
}

// Field is an immutable node in a [Schema] describing a single resource field.
// All read methods are safe to call on a nil receiver.
type Field struct {
	name                   string
	path                   string
	parsedPath             Path
	kind                   Kind
	behaviors              Behavior
	oneofGroup             string
	isETag                 bool
	children               []*Field
	childIndex             map[string]*Field
	childAliases           map[string]*Field
	hasNonWritableOnUpdate bool
	hasNonWritableOnCreate bool
	hasNonWritableOnUpsert bool
	hasInputOnlyDescendant bool
}

type schemaBuildState struct {
	fieldCount       int
	etagField        *Field
	identifierField  *Field
	camelCaseAliases bool
}

// NewSchema validates fields and constructs an immutable [Schema].
// It returns an error wrapping [ErrInvalidSchema] (and [ErrInvalidBehavior] when
// behavior validation fails) if fields is empty, contains invalid or duplicate names,
// invalid kinds or behaviors, invalid oneof declarations, invalid child placements,
// or colliding lowerCamelCase aliases when [SchemaOptions.CamelCaseAliases] is enabled.
func NewSchema(fields []FieldSpec, opts ...SchemaOptions) (*Schema, error) {
	if len(fields) == 0 {
		return nil, fmt.Errorf("%w: schema must define at least one field", ErrInvalidSchema)
	}
	var camelAliases bool
	for _, opt := range opts {
		if opt.CamelCaseAliases {
			camelAliases = true
		}
	}
	state := schemaBuildState{camelCaseAliases: camelAliases}
	roots, rootIndex, rootAliases, err := buildFields(fields, "", 1, &state)
	if err != nil {
		return nil, err
	}
	return &Schema{
		roots:            roots,
		rootIndex:        rootIndex,
		rootAliases:      rootAliases,
		camelCaseAliases: camelAliases,
		fieldCount:       state.fieldCount,
		etagField:        state.etagField,
		identifierField:  state.identifierField,
	}, nil
}

// MustNewSchema calls [NewSchema] and panics if schema construction fails.
func MustNewSchema(fields []FieldSpec, opts ...SchemaOptions) *Schema {
	s, err := NewSchema(fields, opts...)
	if err != nil {
		panic(err)
	}
	return s
}

func buildFields(specs []FieldSpec, parentPath string, depth int, state *schemaBuildState) ([]*Field, map[string]*Field, map[string]*Field, error) {
	if len(specs) == 0 {
		return nil, nil, nil, nil
	}
	fields := make([]*Field, 0, len(specs))
	seenNames := make(map[string]struct{}, len(specs))
	seenOneofs := make(map[string]struct{})

	for _, spec := range specs {
		f, err := buildSingleField(spec, parentPath, depth, state, seenNames, seenOneofs)
		if err != nil {
			return nil, nil, nil, err
		}
		fields = append(fields, f)
	}

	for oneof := range seenOneofs {
		if _, collides := seenNames[oneof]; collides {
			return nil, nil, nil, fmt.Errorf("%w: oneof group %q collides with field name", ErrInvalidSchema, oneof)
		}
	}

	var aliases map[string]*Field
	if state.camelCaseAliases {
		var err error
		aliases, err = buildCamelAliases(fields, seenNames, parentPath)
		if err != nil {
			return nil, nil, nil, err
		}
	}

	var index map[string]*Field
	if len(fields) > linearScanThreshold {
		index = make(map[string]*Field, len(fields))
		for _, f := range fields {
			index[f.name] = f
		}
	}
	return fields, index, aliases, nil
}

func buildCamelAliases(fields []*Field, canonical map[string]struct{}, parentPath string) (map[string]*Field, error) {
	var aliases map[string]*Field
	for _, f := range fields {
		alias := snakeToCamel(f.name)
		if alias == "" || alias == f.name {
			continue
		}
		if _, collides := canonical[alias]; collides {
			return nil, fmt.Errorf("%w: camelCase alias %q for field %q collides with sibling field", ErrInvalidSchema, alias, f.path)
		}
		if aliases == nil {
			aliases = make(map[string]*Field)
		}
		if existing, dup := aliases[alias]; dup {
			scope := parentPath
			if scope == "" {
				scope = "<root>"
			}
			return nil, fmt.Errorf("%w: camelCase alias %q in %s collides between %q and %q", ErrInvalidSchema, alias, scope, existing.name, f.name)
		}
		aliases[alias] = f
	}
	return aliases, nil
}

func snakeToCamel(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	upperNext := false
	for i := range len(s) {
		c := s[i]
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

func buildSingleField(
	spec FieldSpec,
	parentPath string,
	depth int,
	state *schemaBuildState,
	seenNames map[string]struct{},
	seenOneofs map[string]struct{},
) (*Field, error) {
	if !isFieldIdentifier(spec.Name) {
		return nil, fmt.Errorf("%w: invalid field name %q", ErrInvalidSchema, spec.Name)
	}
	fullPath := spec.Name
	if parentPath != "" {
		fullPath = parentPath + "." + spec.Name
	}
	if _, dup := seenNames[spec.Name]; dup {
		return nil, fmt.Errorf("%w: duplicate field %q", ErrInvalidSchema, fullPath)
	}
	seenNames[spec.Name] = struct{}{}

	if err := validateFieldSpec(spec, fullPath, depth, state); err != nil {
		return nil, err
	}

	if spec.OneofGroup != "" {
		seenOneofs[spec.OneofGroup] = struct{}{}
	}

	children, childIndex, childAliases, err := buildFields(spec.Fields, fullPath, depth+1, state)
	if err != nil {
		return nil, err
	}

	isETag := depth == 1 && spec.Name == "etag" && spec.Kind == KindScalar
	f := &Field{
		name:         spec.Name,
		path:         fullPath,
		parsedPath:   makeFieldPath(fullPath),
		kind:         spec.Kind,
		behaviors:    spec.Behaviors,
		oneofGroup:   spec.OneofGroup,
		isETag:       isETag,
		children:     children,
		childIndex:   childIndex,
		childAliases: childAliases,
	}
	computeDescendantFlags(f)

	state.fieldCount++
	if isETag {
		state.etagField = f
	}
	if spec.Behaviors.Has(BehaviorIdentifier) {
		state.identifierField = f
	}
	return f, nil
}

func validateFieldSpec(spec FieldSpec, fullPath string, depth int, state *schemaBuildState) error {
	if !spec.Kind.Valid() {
		return fmt.Errorf("%w: field %q has invalid kind %s", ErrInvalidSchema, fullPath, spec.Kind)
	}
	if err := spec.Behaviors.Validate(); err != nil {
		return fmt.Errorf("%w: field %q: %w", ErrInvalidSchema, fullPath, err)
	}
	if spec.Behaviors.Has(BehaviorUnorderedList) && spec.Kind != KindRepeated {
		return fmt.Errorf("%w: field %q: UNORDERED_LIST requires REPEATED kind", ErrInvalidSchema, fullPath)
	}
	if spec.Behaviors.Has(BehaviorIdentifier) {
		if depth != 1 || spec.Kind != KindScalar {
			return fmt.Errorf("%w: field %q: IDENTIFIER must be a top-level scalar field", ErrInvalidSchema, fullPath)
		}
		if state.identifierField != nil {
			return fmt.Errorf("%w: field %q: duplicate IDENTIFIER field (already set on %q)", ErrInvalidSchema, fullPath, state.identifierField.path)
		}
	}
	if spec.Kind == KindScalar && len(spec.Fields) > 0 {
		return fmt.Errorf("%w: field %q: scalar field must not have child fields", ErrInvalidSchema, fullPath)
	}
	if spec.OneofGroup != "" {
		if !isFieldIdentifier(spec.OneofGroup) {
			return fmt.Errorf("%w: field %q: invalid oneof group %q", ErrInvalidSchema, fullPath, spec.OneofGroup)
		}
		if spec.Kind == KindRepeated || spec.Kind == KindMap {
			return fmt.Errorf("%w: field %q: %s field cannot belong to oneof %q", ErrInvalidSchema, fullPath, spec.Kind, spec.OneofGroup)
		}
		if spec.Behaviors.Has(BehaviorIdentifier) {
			return fmt.Errorf("%w: field %q: IDENTIFIER field cannot belong to a oneof", ErrInvalidSchema, fullPath)
		}
	}
	return nil
}

func computeDescendantFlags(f *Field) {
	for _, c := range f.children {
		if c.isETag || !c.behaviors.IsWritableOnUpdate() || c.hasNonWritableOnUpdate {
			f.hasNonWritableOnUpdate = true
		}
		if c.isETag || !c.behaviors.IsWritableOnCreate() || c.hasNonWritableOnCreate {
			f.hasNonWritableOnCreate = true
		}
		if c.isETag || c.IsOutputOnly() || c.hasNonWritableOnUpsert {
			f.hasNonWritableOnUpsert = true
		}
		if c.IsInputOnly() || c.hasInputOnlyDescendant {
			f.hasInputOnlyDescendant = true
		}
	}
}

func (s *Schema) lookupRoot(name string) (*Field, bool) {
	if s == nil {
		return nil, false
	}
	if s.rootIndex != nil {
		if f, ok := s.rootIndex[name]; ok {
			return f, true
		}
	} else {
		for _, f := range s.roots {
			if f.name == name {
				return f, true
			}
		}
	}
	if s.rootAliases != nil {
		if f, ok := s.rootAliases[name]; ok {
			return f, true
		}
	}
	return nil, false
}

// CamelCaseAliases reports whether lowerCamelCase field aliases are enabled on s.
func (s *Schema) CamelCaseAliases() bool {
	return s != nil && s.camelCaseAliases
}

// Lookup finds a field by its dot-separated schema field path (for example,
// "author.given_name", or lowerCamelCase aliases such as "author.givenName"
// when [SchemaOptions.CamelCaseAliases] is enabled). It returns (nil, false)
// if s is nil or path does not exist.
func (s *Schema) Lookup(path string) (*Field, bool) {
	if s == nil || path == "" {
		return nil, false
	}
	var cur *Field
	rem := path
	for {
		dot := strings.IndexByte(rem, '.')
		var name string
		if dot < 0 {
			name = rem
		} else {
			name = rem[:dot]
		}
		if name == "" {
			return nil, false
		}
		var ok bool
		if cur == nil {
			cur, ok = s.lookupRoot(name)
		} else {
			cur, ok = cur.Child(name)
		}
		if !ok {
			return nil, false
		}
		if dot < 0 {
			return cur, true
		}
		rem = rem[dot+1:]
	}
}

// ResolvePath resolves a parsed field mask [Path] against s, accounting for
// message traversal, collection wildcards, map keys, and enabled
// lowerCamelCase aliases.
// It returns (nil, false) if s is nil or p does not resolve to a field in s.
func (s *Schema) ResolvePath(p Path) (*Field, bool) {
	if s == nil || p.Len() == 0 {
		return nil, false
	}
	first, _ := p.Segment(0)
	if first.kind != SegmentField {
		return nil, false
	}
	cur, ok := s.lookupRoot(first.value)
	if !ok {
		return nil, false
	}
	return resolvePathFrom(cur, p, 1)
}

func resolvePathFrom(cur *Field, p Path, start int) (*Field, bool) {
	n := p.Len()
	for i := start; i < n; i++ {
		seg, _ := p.Segment(i)
		next, nextIdx, done, ok := stepResolveField(cur, p, i, seg)
		if !ok {
			return nil, false
		}
		if done {
			return next, true
		}
		cur = next
		i = nextIdx
	}
	return cur, true
}

func stepResolveField(cur *Field, p Path, i int, seg Segment) (*Field, int, bool, bool) {
	switch cur.kind {
	case KindMessage:
		if seg.kind != SegmentField {
			return nil, i, false, false
		}
		next, ok := cur.Child(seg.value)
		return next, i, false, ok
	case KindRepeated:
		if seg.kind != SegmentWildcard {
			return nil, i, false, false
		}
		return stepResolveCollectionChild(cur, p, i)
	case KindMap:
		if seg.kind != SegmentWildcard && seg.kind != SegmentMapKey && seg.kind != SegmentField {
			return nil, i, false, false
		}
		return stepResolveCollectionChild(cur, p, i)
	default:
		return nil, i, false, false
	}
}

func stepResolveCollectionChild(cur *Field, p Path, i int) (*Field, int, bool, bool) {
	if i == p.Len()-1 {
		return cur, i, true, true
	}
	nextSeg, _ := p.Segment(i + 1)
	if nextSeg.kind != SegmentField {
		return nil, i, false, false
	}
	next, ok := cur.Child(nextSeg.value)
	return next, i + 1, false, ok
}

// Fields returns an iterator over the top-level fields of s in declaration order.
func (s *Schema) Fields() iter.Seq[*Field] {
	return func(yield func(*Field) bool) {
		if s == nil {
			return
		}
		for _, f := range s.roots {
			if !yield(f) {
				return
			}
		}
	}
}

// Walk returns an iterator yielding every field in s in depth-first pre-order.
func (s *Schema) Walk() iter.Seq[*Field] {
	return func(yield func(*Field) bool) {
		if s == nil {
			return
		}
		walkFields(s.roots, yield)
	}
}

func walkFields(fields []*Field, yield func(*Field) bool) bool {
	for _, f := range fields {
		if !yield(f) {
			return false
		}
		if len(f.children) > 0 {
			if !walkFields(f.children, yield) {
				return false
			}
		}
	}
	return true
}

// FieldCount returns the total number of fields defined in s, or 0 if s is nil.
func (s *Schema) FieldCount() int {
	if s == nil {
		return 0
	}
	return s.fieldCount
}

// ETagField returns the top-level scalar "etag" field of s if defined.
func (s *Schema) ETagField() (*Field, bool) {
	if s == nil || s.etagField == nil {
		return nil, false
	}
	return s.etagField, true
}

// IdentifierField returns the top-level [BehaviorIdentifier] field of s if defined.
func (s *Schema) IdentifierField() (*Field, bool) {
	if s == nil || s.identifierField == nil {
		return nil, false
	}
	return s.identifierField, true
}

// Name returns the local field name of f, or "" if f is nil.
func (f *Field) Name() string {
	if f == nil {
		return ""
	}
	return f.name
}

// Path returns the dot-separated schema path of f, or "" if f is nil.
func (f *Field) Path() string {
	if f == nil {
		return ""
	}
	return f.path
}

// Kind returns the structural [Kind] of f, or 0 if f is nil.
func (f *Field) Kind() Kind {
	if f == nil {
		return 0
	}
	return f.kind
}

// Behaviors returns the [Behavior] flags declared on f, or [BehaviorUnspecified] if f is nil.
func (f *Field) Behaviors() Behavior {
	if f == nil {
		return BehaviorUnspecified
	}
	return f.behaviors
}

// OneofGroup returns the enclosing oneof group name of f, or "" if f is nil or not in a oneof.
func (f *Field) OneofGroup() string {
	if f == nil {
		return ""
	}
	return f.oneofGroup
}

// IsETag reports whether f is the top-level scalar "etag" concurrency-control field.
func (f *Field) IsETag() bool {
	return f != nil && f.isETag
}

// IsOutputOnly reports whether f carries [BehaviorOutputOnly].
func (f *Field) IsOutputOnly() bool {
	return f != nil && f.behaviors.Has(BehaviorOutputOnly)
}

// IsInputOnly reports whether f carries [BehaviorInputOnly].
func (f *Field) IsInputOnly() bool {
	return f != nil && f.behaviors.Has(BehaviorInputOnly)
}

// IsRequired reports whether f carries [BehaviorRequired].
func (f *Field) IsRequired() bool {
	return f != nil && f.behaviors.Has(BehaviorRequired)
}

// IsImmutable reports whether f carries [BehaviorImmutable].
func (f *Field) IsImmutable() bool {
	return f != nil && f.behaviors.Has(BehaviorImmutable)
}

// IsIdentifier reports whether f carries [BehaviorIdentifier].
func (f *Field) IsIdentifier() bool {
	return f != nil && f.behaviors.Has(BehaviorIdentifier)
}

// IsUnorderedList reports whether f carries [BehaviorUnorderedList].
func (f *Field) IsUnorderedList() bool {
	return f != nil && f.behaviors.Has(BehaviorUnorderedList)
}

// HasChildren reports whether f declares any nested child fields.
func (f *Field) HasChildren() bool {
	return f != nil && len(f.children) > 0
}

// Child returns the direct child field with the given name (or enabled
// lowerCamelCase alias), if present.
func (f *Field) Child(name string) (*Field, bool) {
	if f == nil || len(f.children) == 0 {
		return nil, false
	}
	if f.childIndex != nil {
		if c, ok := f.childIndex[name]; ok {
			return c, true
		}
	} else {
		for _, c := range f.children {
			if c.name == name {
				return c, true
			}
		}
	}
	if f.childAliases != nil {
		if c, ok := f.childAliases[name]; ok {
			return c, true
		}
	}
	return nil, false
}

// Children returns an iterator over the direct child fields of f in declaration order.
func (f *Field) Children() iter.Seq[*Field] {
	return func(yield func(*Field) bool) {
		if f == nil {
			return
		}
		for _, c := range f.children {
			if !yield(c) {
				return
			}
		}
	}
}

func isFieldIdentifier(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		b := s[i]
		isLetter := (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
		isDigit := b >= '0' && b <= '9'
		if i == 0 {
			if !isLetter {
				return false
			}
		} else if !isLetter && !isDigit {
			return false
		}
	}
	return true
}
