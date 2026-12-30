package filtering

import (
	"fmt"
	"iter"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// ValueType identifies the data type of a schema field, function parameter,
// function return value, or typed [Value].
type ValueType uint8

const (
	// TypeUnspecified indicates an uninitialized or untyped value.
	TypeUnspecified ValueType = iota
	// TypeString represents a UTF-8 string value.
	TypeString
	// TypeInt64 represents a signed 64-bit integer value.
	TypeInt64
	// TypeUint64 represents an unsigned 64-bit integer value.
	TypeUint64
	// TypeFloat64 represents a 64-bit IEEE-754 floating-point value.
	TypeFloat64
	// TypeBool represents a boolean value.
	TypeBool
	// TypeTimestamp represents an RFC-3339 point in time normalized to UTC.
	TypeTimestamp
	// TypeDuration represents a signed nanosecond-precision duration.
	TypeDuration
	// TypeEnum represents a bounded set of case-sensitive string enum names.
	TypeEnum
	// TypeMessage represents a nested structured object with named child fields.
	TypeMessage
	// TypeRepeated represents an ordered sequence of homogeneous elements.
	TypeRepeated
	// TypeMap represents a key-value mapping with typed keys and values.
	TypeMap
	// TypeStruct represents a dynamically keyed JSON-like object.
	TypeStruct
	// TypeAny represents an unconstrained dynamic value.
	TypeAny
)

// Valid reports whether t is a defined concrete [ValueType] (excluding [TypeUnspecified]).
func (t ValueType) Valid() bool {
	return t >= TypeString && t <= TypeAny
}

// IsScalar reports whether t is a primitive scalar type (string, numeric, bool,
// timestamp, duration, or enum).
func (t ValueType) IsScalar() bool {
	return t >= TypeString && t <= TypeEnum
}

// IsNumeric reports whether t is [TypeInt64], [TypeUint64], or [TypeFloat64].
func (t ValueType) IsNumeric() bool {
	return t == TypeInt64 || t == TypeUint64 || t == TypeFloat64
}

// IsOrdered reports whether t supports ordering comparisons (<, <=, >, >=) by default.
// [TypeBool] and [TypeEnum] return false unless opted in on the [Schema].
func (t ValueType) IsOrdered() bool {
	switch t {
	case TypeString, TypeInt64, TypeUint64, TypeFloat64, TypeTimestamp, TypeDuration:
		return true
	default:
		return false
	}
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
	case TypeMessage:
		return "MESSAGE"
	case TypeRepeated:
		return "REPEATED"
	case TypeMap:
		return "MAP"
	case TypeStruct:
		return "STRUCT"
	case TypeAny:
		return "ANY"
	default:
		return "VALUE_TYPE(" + strconv.FormatUint(uint64(t), 10) + ")"
	}
}

// FieldType describes the type definition of a [FieldSpec] when constructing a [Schema].
// Use the typed constructors ([StringType], [MessageType], [RepeatedType], [MapType], etc.)
// to build valid values.
type FieldType struct {
	kind       ValueType
	enumValues []string
	fields     []FieldSpec
	elem       *FieldType
	keyType    ValueType
	valType    *FieldType
	mapKeys    []string
	hasMapKeys bool
}

// StringType returns a [FieldType] for a UTF-8 string field.
func StringType() FieldType {
	return FieldType{kind: TypeString}
}

// Int64Type returns a [FieldType] for a signed 64-bit integer field.
func Int64Type() FieldType {
	return FieldType{kind: TypeInt64}
}

// Uint64Type returns a [FieldType] for an unsigned 64-bit integer field.
func Uint64Type() FieldType {
	return FieldType{kind: TypeUint64}
}

// Float64Type returns a [FieldType] for a 64-bit floating-point field.
func Float64Type() FieldType {
	return FieldType{kind: TypeFloat64}
}

// BoolType returns a [FieldType] for a boolean field.
func BoolType() FieldType {
	return FieldType{kind: TypeBool}
}

// TimestampType returns a [FieldType] for an RFC-3339 timestamp field.
func TimestampType() FieldType {
	return FieldType{kind: TypeTimestamp}
}

// DurationType returns a [FieldType] for a nanosecond-precision duration field.
func DurationType() FieldType {
	return FieldType{kind: TypeDuration}
}

// EnumType returns a [FieldType] for an enum field accepting the given case-sensitive
// values in declaration order. [NewSchema] requires at least one non-empty unique value.
func EnumType(values ...string) FieldType {
	return FieldType{
		kind:       TypeEnum,
		enumValues: slices.Clone(values),
	}
}

// MessageType returns a [FieldType] for a nested message with the given child fields.
// Zero child fields are permitted to represent an opaque or empty message.
func MessageType(fields ...FieldSpec) FieldType {
	return FieldType{
		kind:   TypeMessage,
		fields: slices.Clone(fields),
	}
}

// RepeatedType returns a [FieldType] for a repeated collection of elem.
// [NewSchema] requires elem to be a scalar, message, struct, or any type (nested
// repeated and map elements are rejected).
func RepeatedType(elem FieldType) FieldType {
	e := elem
	return FieldType{
		kind: TypeRepeated,
		elem: &e,
	}
}

// MapType returns a [FieldType] for a map with keys of type key and values of type val.
// [NewSchema] requires key to be [TypeString], [TypeInt64], [TypeUint64], or [TypeBool],
// and val to be a scalar, message, struct, or any type.
func MapType(key ValueType, val FieldType) FieldType {
	v := val
	return FieldType{
		kind:    TypeMap,
		keyType: key,
		valType: &v,
	}
}

// MapTypeWithKeys returns a [FieldType] for a map whose traversable keys are restricted
// to keys unless [SchemaOptions.UndefinedMapKeys] is enabled on the [Schema].
// [NewSchema] requires at least one unique key valid for key.
func MapTypeWithKeys(key ValueType, val FieldType, keys ...string) FieldType {
	v := val
	return FieldType{
		kind:       TypeMap,
		keyType:    key,
		valType:    &v,
		mapKeys:    slices.Clone(keys),
		hasMapKeys: true,
	}
}

// StructType returns a [FieldType] for a dynamically keyed struct object.
func StructType() FieldType {
	return FieldType{kind: TypeStruct}
}

// AnyType returns a [FieldType] for an unconstrained dynamic value.
func AnyType() FieldType {
	return FieldType{kind: TypeAny}
}

// Kind returns the top-level [ValueType] of ft.
func (ft FieldType) Kind() ValueType {
	return ft.kind
}

// Valid reports whether ft has a valid top-level [ValueType].
func (ft FieldType) Valid() bool {
	return ft.kind.Valid()
}

// FieldSpec declares a named field and its [FieldType] when constructing a [Schema].
type FieldSpec struct {
	Name string
	Type FieldType
}

// ParamKind constrains whether a function parameter accepts a field reference,
// a literal value, or either.
type ParamKind uint8

const (
	// ParamAny permits either a field reference, literal value, or nested function call.
	ParamAny ParamKind = iota
	// ParamField requires a schema field reference argument.
	ParamField
	// ParamLiteral requires a literal value argument.
	ParamLiteral
)

// Valid reports whether k is a defined [ParamKind].
func (k ParamKind) Valid() bool {
	return k <= ParamLiteral
}

// String returns "ANY", "FIELD", "LITERAL", or "PARAM_KIND(n)" for undefined values.
func (k ParamKind) String() string {
	switch k {
	case ParamAny:
		return "ANY"
	case ParamField:
		return "FIELD"
	case ParamLiteral:
		return "LITERAL"
	default:
		return "PARAM_KIND(" + strconv.FormatUint(uint64(k), 10) + ")"
	}
}

// ParamSpec describes a single parameter in a [FunctionSpec].
type ParamSpec struct {
	Kind ParamKind
	Type ValueType
}

// FunctionSpec declares an extension function callable from filter expressions.
// When Variadic is true, Params must be non-empty and the final parameter may
// repeat zero or more times.
type FunctionSpec struct {
	Name       string
	Params     []ParamSpec
	ReturnType ValueType
	Variadic   bool
}

// SchemaOptions configures extension functions, global search scope, aliases,
// and feature toggles for [NewSchema] and [MustNewSchema].
//
// The zero value enables global restrictions, wildcards, negation, and
// traversal, while disabling camelCase aliases, undefined map key traversal,
// boolean ordering, and enum ordering. Setting both GlobalFields and
// DisableGlobalRestrictions, supplying a blank global field path, or passing
// more than one SchemaOptions struct fails with [ErrInvalidOption].
type SchemaOptions struct {
	// Functions registers callable extension functions on the schema.
	Functions []FunctionSpec
	// GlobalFields restricts bare global restrictions to search only the listed
	// dot-separated field paths. Cannot be combined with DisableGlobalRestrictions.
	GlobalFields []string
	// CamelCaseAliases enables automatic lowerCamelCase alias lookup for
	// snake_case field names. Colliding aliases fail with [ErrInvalidSchema].
	CamelCaseAliases bool
	// UndefinedMapKeys permits dot traversal into undeclared keys on maps,
	// structs, and dynamic fields.
	UndefinedMapKeys bool
	// DisableGlobalRestrictions rejects bare literal global restrictions with
	// [ErrGlobalNotAllowed]. Standalone boolean function calls remain permitted.
	DisableGlobalRestrictions bool
	// DisableWildcards rejects leading and trailing '*' wildcard string patterns
	// with [ErrWildcardNotAllowed]. Presence checks such as "field:*" remain permitted.
	DisableWildcards bool
	// DisableNegation rejects "NOT" and "-" negation operators with [ErrNegationNotAllowed].
	DisableNegation bool
	// DisableTraversal rejects dot-separated field traversal with
	// [ErrTraversalNotAllowed] while continuing to allow decimal and duration literals.
	DisableTraversal bool
	// AllowBoolOrdering permits ordering comparisons (<, <=, >, >=) on [TypeBool]
	// fields with false ordered before true.
	AllowBoolOrdering bool
	// AllowEnumOrdering permits ordering comparisons (<, <=, >, >=) on [TypeEnum]
	// fields using the declaration order in [EnumType].
	AllowEnumOrdering bool
}

const linearScanThreshold = 8

// Schema is an immutable, validated definition of filterable resource fields,
// extension functions, and feature toggles.
//
// Schema is safe for concurrent read access, and all read methods handle a nil receiver safely.
type Schema struct {
	roots              []*Field
	rootIndex          map[string]*Field
	rootAliases        map[string]*Field
	functions          []*Function
	functionIndex      map[string]*Function
	globalFields       []*Field
	globalPaths        []FieldPath
	defaultGlobalPaths []FieldPath
	camelCaseAliases   bool
	undefinedMapKeys   bool
	disableGlobal      bool
	disableWildcards   bool
	disableNegation    bool
	disableTraversal   bool
	allowBoolOrdering  bool
	allowEnumOrdering  bool
}

// Field is an immutable node in a [Schema] describing a single filterable field.
// All read methods are safe for concurrent use and handle a nil receiver safely.
type Field struct {
	name         string
	path         string
	valueType    ValueType
	enumValues   []string
	enumIndex    map[string]int
	children     []*Field
	childIndex   map[string]*Field
	childAliases map[string]*Field
	elem         *Field
	keyType      ValueType
	valField     *Field
	mapKeys      []string
	mapKeyIndex  map[string]struct{}
	hasMapKeys   bool
}

// Function is an immutable descriptor of a registered extension function in a [Schema].
// All read methods are safe for concurrent use and handle a nil receiver safely.
type Function struct {
	name       string
	params     []ParamSpec
	returnType ValueType
	variadic   bool
}

func parseSchemaOptions(opts []SchemaOptions) (SchemaOptions, error) {
	if len(opts) > 1 {
		return SchemaOptions{}, fmt.Errorf("%w: at most one SchemaOptions may be provided", ErrInvalidOption)
	}
	if len(opts) == 0 {
		return SchemaOptions{}, nil
	}
	st := opts[0]
	if len(st.GlobalFields) > 0 && st.DisableGlobalRestrictions {
		return SchemaOptions{}, fmt.Errorf("%w: GlobalFields cannot be combined with DisableGlobalRestrictions", ErrInvalidOption)
	}
	for _, p := range st.GlobalFields {
		if strings.TrimSpace(p) == "" {
			return SchemaOptions{}, fmt.Errorf("%w: global field path must be non-empty", ErrInvalidOption)
		}
	}
	return st, nil
}

// NewSchema validates fields and opts and returns an immutable [*Schema].
//
// Passing invalid or conflicting options or more than one [SchemaOptions]
// returns an error wrapping [ErrInvalidOption]. Invalid field, enum,
// collection, alias, function, or global-field definitions return an error
// wrapping [ErrInvalidSchema].
func NewSchema(fields []FieldSpec, opts ...SchemaOptions) (*Schema, error) {
	st, err := parseSchemaOptions(opts)
	if err != nil {
		return nil, err
	}
	if len(fields) == 0 {
		return nil, fmt.Errorf("%w: schema must define at least one field", ErrInvalidSchema)
	}

	roots, rootIndex, rootAliases, err := buildSchemaFields(fields, "", st.CamelCaseAliases)
	if err != nil {
		return nil, err
	}

	fns, fnIndex, err := buildSchemaFunctions(st.Functions)
	if err != nil {
		return nil, err
	}

	s := &Schema{
		roots:             roots,
		rootIndex:         rootIndex,
		rootAliases:       rootAliases,
		functions:         fns,
		functionIndex:     fnIndex,
		camelCaseAliases:  st.CamelCaseAliases,
		undefinedMapKeys:  st.UndefinedMapKeys,
		disableGlobal:     st.DisableGlobalRestrictions,
		disableWildcards:  st.DisableWildcards,
		disableNegation:   st.DisableNegation,
		disableTraversal:  st.DisableTraversal,
		allowBoolOrdering: st.AllowBoolOrdering,
		allowEnumOrdering: st.AllowEnumOrdering,
	}

	if len(st.GlobalFields) > 0 {
		if err := s.resolveConfiguredGlobalFields(st.GlobalFields); err != nil {
			return nil, err
		}
	} else if !st.DisableGlobalRestrictions {
		s.defaultGlobalPaths = collectDefaultGlobalPaths(roots)
	}

	return s, nil
}

// MustNewSchema calls [NewSchema] and panics if schema construction fails.
func MustNewSchema(fields []FieldSpec, opts ...SchemaOptions) *Schema {
	s, err := NewSchema(fields, opts...)
	if err != nil {
		panic(err)
	}
	return s
}

func buildSchemaFields(specs []FieldSpec, parentPath string, camelAliases bool) ([]*Field, map[string]*Field, map[string]*Field, error) {
	if len(specs) == 0 {
		return nil, nil, nil, nil
	}
	fields := make([]*Field, 0, len(specs))
	seen := make(map[string]struct{}, len(specs))
	for _, spec := range specs {
		if !isSchemaIdentifier(spec.Name) {
			return nil, nil, nil, fmt.Errorf("%w: invalid field name %q", ErrInvalidSchema, spec.Name)
		}
		fullPath := spec.Name
		if parentPath != "" {
			fullPath = parentPath + "." + spec.Name
		}
		if _, dup := seen[spec.Name]; dup {
			return nil, nil, nil, fmt.Errorf("%w: duplicate field %q", ErrInvalidSchema, fullPath)
		}
		seen[spec.Name] = struct{}{}

		f, err := buildSchemaField(spec.Name, fullPath, spec.Type, camelAliases)
		if err != nil {
			return nil, nil, nil, err
		}
		fields = append(fields, f)
	}

	var aliases map[string]*Field
	if camelAliases {
		var err error
		aliases, err = buildCamelAliases(fields, seen, parentPath)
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

func buildSchemaField(name, fullPath string, ft FieldType, camelAliases bool) (*Field, error) {
	if !ft.kind.Valid() {
		return nil, fmt.Errorf("%w: field %q has invalid type %s", ErrInvalidSchema, fullPath, ft.kind)
	}
	f := &Field{
		name:      name,
		path:      fullPath,
		valueType: ft.kind,
	}
	switch ft.kind {
	case TypeEnum:
		if err := populateEnumField(f, ft.enumValues); err != nil {
			return nil, err
		}
	case TypeMessage:
		children, childIndex, childAliases, err := buildSchemaFields(ft.fields, fullPath, camelAliases)
		if err != nil {
			return nil, err
		}
		f.children = children
		f.childIndex = childIndex
		f.childAliases = childAliases
	case TypeRepeated:
		if err := populateRepeatedField(f, ft.elem, camelAliases); err != nil {
			return nil, err
		}
	case TypeMap:
		if err := populateMapField(f, ft, camelAliases); err != nil {
			return nil, err
		}
	default:
	}
	return f, nil
}

func populateEnumField(f *Field, values []string) error {
	if len(values) == 0 {
		return fmt.Errorf("%w: enum field %q must define at least one value", ErrInvalidSchema, f.path)
	}
	idx := make(map[string]int, len(values))
	cleaned := make([]string, 0, len(values))
	for i, v := range values {
		if v == "" || !utf8.ValidString(v) {
			return fmt.Errorf("%w: enum field %q has invalid value %q", ErrInvalidSchema, f.path, v)
		}
		if _, dup := idx[v]; dup {
			return fmt.Errorf("%w: enum field %q has duplicate value %q", ErrInvalidSchema, f.path, v)
		}
		idx[v] = i
		cleaned = append(cleaned, v)
	}
	f.enumValues = cleaned
	f.enumIndex = idx
	return nil
}

func populateRepeatedField(f *Field, elem *FieldType, camelAliases bool) error {
	if elem == nil || !isAllowedCollectionValueKind(elem.kind) {
		kind := TypeUnspecified
		if elem != nil {
			kind = elem.kind
		}
		return fmt.Errorf("%w: repeated field %q has unsupported element type %s", ErrInvalidSchema, f.path, kind)
	}
	elemField, err := buildSchemaField(f.name, f.path, *elem, camelAliases)
	if err != nil {
		return err
	}
	f.elem = elemField
	return nil
}

func populateMapField(f *Field, ft FieldType, camelAliases bool) error {
	if !isAllowedMapKeyType(ft.keyType) {
		return fmt.Errorf("%w: map field %q has unsupported key type %s", ErrInvalidSchema, f.path, ft.keyType)
	}
	if ft.valType == nil || !isAllowedCollectionValueKind(ft.valType.kind) {
		kind := TypeUnspecified
		if ft.valType != nil {
			kind = ft.valType.kind
		}
		return fmt.Errorf("%w: map field %q has unsupported value type %s", ErrInvalidSchema, f.path, kind)
	}
	valField, err := buildSchemaField(f.name, f.path, *ft.valType, camelAliases)
	if err != nil {
		return err
	}
	f.keyType = ft.keyType
	f.valField = valField
	if ft.hasMapKeys {
		if len(ft.mapKeys) == 0 {
			return fmt.Errorf("%w: map field %q must declare at least one key when using MapTypeWithKeys", ErrInvalidSchema, f.path)
		}
		keyIdx := make(map[string]struct{}, len(ft.mapKeys))
		keys := make([]string, 0, len(ft.mapKeys))
		for _, k := range ft.mapKeys {
			if err := validateMapKeyLiteral(k, ft.keyType); err != nil {
				return fmt.Errorf("%w: map field %q has invalid key %q: %v", ErrInvalidSchema, f.path, k, err)
			}
			if _, dup := keyIdx[k]; dup {
				return fmt.Errorf("%w: map field %q has duplicate key %q", ErrInvalidSchema, f.path, k)
			}
			keyIdx[k] = struct{}{}
			keys = append(keys, k)
		}
		f.mapKeys = keys
		f.mapKeyIndex = keyIdx
		f.hasMapKeys = true
	}
	return nil
}

func isAllowedMapKeyType(t ValueType) bool {
	switch t {
	case TypeString, TypeInt64, TypeUint64, TypeBool:
		return true
	default:
		return false
	}
}

func isAllowedCollectionValueKind(t ValueType) bool {
	return t.IsScalar() || t == TypeMessage || t == TypeStruct || t == TypeAny
}

func validateMapKeyLiteral(k string, keyType ValueType) error {
	if k == "" || !utf8.ValidString(k) {
		return fmt.Errorf("key must be non-empty valid UTF-8")
	}
	switch keyType {
	case TypeString:
		return nil
	case TypeInt64:
		if _, ok := parseStrictInt64(k); !ok {
			return fmt.Errorf("invalid int64 key")
		}
		return nil
	case TypeUint64:
		if _, ok := parseStrictUint64(k); !ok {
			return fmt.Errorf("invalid uint64 key")
		}
		return nil
	case TypeBool:
		if k != "true" && k != "false" {
			return fmt.Errorf("invalid bool key")
		}
		return nil
	default:
		return fmt.Errorf("unsupported key type %s", keyType)
	}
}

func buildSchemaFunctions(specs []FunctionSpec) ([]*Function, map[string]*Function, error) {
	if len(specs) == 0 {
		return nil, nil, nil
	}
	fns := make([]*Function, 0, len(specs))
	index := make(map[string]*Function, len(specs))
	for _, spec := range specs {
		if !isValidFunctionName(spec.Name) {
			return nil, nil, fmt.Errorf("%w: invalid function name %q", ErrInvalidSchema, spec.Name)
		}
		if _, dup := index[spec.Name]; dup {
			return nil, nil, fmt.Errorf("%w: duplicate function %q", ErrInvalidSchema, spec.Name)
		}
		if !spec.ReturnType.Valid() {
			return nil, nil, fmt.Errorf("%w: function %q has invalid return type %s", ErrInvalidSchema, spec.Name, spec.ReturnType)
		}
		if spec.Variadic && len(spec.Params) == 0 {
			return nil, nil, fmt.Errorf("%w: variadic function %q must define at least one parameter", ErrInvalidSchema, spec.Name)
		}
		for i, p := range spec.Params {
			if !p.Kind.Valid() {
				return nil, nil, fmt.Errorf("%w: function %q param %d has invalid kind %s", ErrInvalidSchema, spec.Name, i, p.Kind)
			}
			if !p.Type.Valid() {
				return nil, nil, fmt.Errorf("%w: function %q param %d has invalid type %s", ErrInvalidSchema, spec.Name, i, p.Type)
			}
		}
		fn := &Function{
			name:       spec.Name,
			params:     slices.Clone(spec.Params),
			returnType: spec.ReturnType,
			variadic:   spec.Variadic,
		}
		fns = append(fns, fn)
		index[spec.Name] = fn
	}
	return fns, index, nil
}

func (s *Schema) resolveConfiguredGlobalFields(paths []string) error {
	seen := make(map[string]struct{}, len(paths))
	for _, p := range paths {
		fp, leaf, ok := s.resolveFieldPathString(p)
		if !ok {
			return fmt.Errorf("%w: global field %q does not exist in schema", ErrInvalidSchema, p)
		}
		if !isGlobalSearchableField(leaf) {
			return fmt.Errorf("%w: global field %q of type %s cannot be matched by global restrictions", ErrInvalidSchema, p, leaf.valueType)
		}
		if _, dup := seen[leaf.path]; dup {
			continue
		}
		seen[leaf.path] = struct{}{}
		s.globalFields = append(s.globalFields, leaf)
		s.globalPaths = append(s.globalPaths, fp)
	}
	return nil
}

func isGlobalSearchableField(f *Field) bool {
	if f.valueType.IsScalar() || f.valueType == TypeAny {
		return true
	}
	if f.valueType == TypeRepeated && f.elem != nil && (f.elem.valueType.IsScalar() || f.elem.valueType == TypeAny) {
		return true
	}
	return false
}

func (s *Schema) resolveFieldPathString(path string) (FieldPath, *Field, bool) {
	if s == nil || path == "" {
		return FieldPath{}, nil, false
	}
	var fp FieldPath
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
			return FieldPath{}, nil, false
		}
		var ok bool
		if cur == nil {
			cur, ok = s.lookupRoot(name)
		} else {
			if cur.valueType != TypeMessage {
				return FieldPath{}, nil, false
			}
			cur, ok = cur.Child(name)
		}
		if !ok {
			return FieldPath{}, nil, false
		}
		fp = appendFieldStep(fp, PathStep{kind: StepField, name: cur.name, field: cur})
		if dot < 0 {
			return fp, cur, true
		}
		rem = rem[dot+1:]
	}
}

func collectDefaultGlobalPaths(roots []*Field) []FieldPath {
	var out []FieldPath
	var walk func(prefix FieldPath, fields []*Field)
	walk = func(prefix FieldPath, fields []*Field) {
		for _, f := range fields {
			next := prefix.cloneWith(PathStep{kind: StepField, name: f.name, field: f})
			if f.valueType == TypeMessage {
				walk(next, f.children)
				continue
			}
			if isGlobalSearchableField(f) {
				out = append(out, next)
			}
		}
	}
	walk(FieldPath{}, roots)
	return out
}

func (s *Schema) effectiveGlobalPaths() []FieldPath {
	if s == nil {
		return nil
	}
	if len(s.globalPaths) > 0 {
		return s.globalPaths
	}
	return s.defaultGlobalPaths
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

// Lookup finds a field by its dot-separated path (honoring camelCase aliases
// when enabled). It returns (nil, false) if s is nil or path does not exist.
func (s *Schema) Lookup(path string) (*Field, bool) {
	_, f, ok := s.resolveFieldPathString(path)
	return f, ok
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

// Function looks up a registered extension function by name.
func (s *Schema) Function(name string) (*Function, bool) {
	if s == nil || s.functionIndex == nil {
		return nil, false
	}
	fn, ok := s.functionIndex[name]
	return fn, ok
}

// Functions returns an iterator over all registered functions in declaration order.
func (s *Schema) Functions() iter.Seq[*Function] {
	return func(yield func(*Function) bool) {
		if s == nil {
			return
		}
		for _, fn := range s.functions {
			if !yield(fn) {
				return
			}
		}
	}
}

// GlobalFields returns an iterator over the fields explicitly configured via
// [SchemaOptions.GlobalFields] in declaration order. It yields nothing when no
// explicit global field list was configured or s is nil.
func (s *Schema) GlobalFields() iter.Seq[*Field] {
	return func(yield func(*Field) bool) {
		if s == nil {
			return
		}
		for _, f := range s.globalFields {
			if !yield(f) {
				return
			}
		}
	}
}

// CamelCaseAliases reports whether lowerCamelCase field aliases are enabled on s.
func (s *Schema) CamelCaseAliases() bool {
	return s != nil && s.camelCaseAliases
}

// UndefinedMapKeys reports whether traversal to undeclared map and struct keys is enabled on s.
func (s *Schema) UndefinedMapKeys() bool {
	return s != nil && s.undefinedMapKeys
}

// GlobalRestrictionsEnabled reports whether bare global restrictions are permitted by s.
func (s *Schema) GlobalRestrictionsEnabled() bool {
	return s != nil && !s.disableGlobal
}

// WildcardsEnabled reports whether '*' wildcard string patterns are permitted by s.
func (s *Schema) WildcardsEnabled() bool {
	return s != nil && !s.disableWildcards
}

// NegationEnabled reports whether unary negation ("NOT" and "-") is permitted by s.
func (s *Schema) NegationEnabled() bool {
	return s != nil && !s.disableNegation
}

// TraversalEnabled reports whether dot-separated field traversal is permitted by s.
func (s *Schema) TraversalEnabled() bool {
	return s != nil && !s.disableTraversal
}

// BoolOrderingEnabled reports whether ordering comparisons on [TypeBool] fields are permitted by s.
func (s *Schema) BoolOrderingEnabled() bool {
	return s != nil && s.allowBoolOrdering
}

// EnumOrderingEnabled reports whether ordering comparisons on [TypeEnum] fields are permitted by s.
func (s *Schema) EnumOrderingEnabled() bool {
	return s != nil && s.allowEnumOrdering
}

// Name returns the canonical local name of f, or "" if f is nil.
func (f *Field) Name() string {
	if f == nil {
		return ""
	}
	return f.name
}

// Path returns the canonical dot-separated schema path of f, or "" if f is nil.
func (f *Field) Path() string {
	if f == nil {
		return ""
	}
	return f.path
}

// Type returns the [ValueType] of f, or [TypeUnspecified] if f is nil.
func (f *Field) Type() ValueType {
	if f == nil {
		return TypeUnspecified
	}
	return f.valueType
}

// Elem returns the element descriptor for a [TypeRepeated] field, or nil otherwise.
func (f *Field) Elem() *Field {
	if f == nil {
		return nil
	}
	return f.elem
}

// KeyType returns the key [ValueType] for a [TypeMap] field, or [TypeUnspecified] otherwise.
func (f *Field) KeyType() ValueType {
	if f == nil {
		return TypeUnspecified
	}
	return f.keyType
}

// ValueField returns the value descriptor for a [TypeMap] field, or nil otherwise.
func (f *Field) ValueField() *Field {
	if f == nil {
		return nil
	}
	return f.valField
}

// HasDeclaredMapKeys reports whether f is a map created via [MapTypeWithKeys].
func (f *Field) HasDeclaredMapKeys() bool {
	return f != nil && f.hasMapKeys
}

// HasMapKey reports whether key is in the declared key allowlist of f.
func (f *Field) HasMapKey(key string) bool {
	if f == nil || !f.hasMapKeys {
		return false
	}
	_, ok := f.mapKeyIndex[key]
	return ok
}

// MapKeys returns an iterator over the declared map keys of f in declaration order.
func (f *Field) MapKeys() iter.Seq[string] {
	return func(yield func(string) bool) {
		if f == nil {
			return
		}
		for _, k := range f.mapKeys {
			if !yield(k) {
				return
			}
		}
	}
}

// EnumValues returns an iterator over the valid enum names of f in declaration order.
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

// HasEnumValue reports whether v is a valid case-sensitive enum value for f.
func (f *Field) HasEnumValue(v string) bool {
	if f == nil || f.enumIndex == nil {
		return false
	}
	_, ok := f.enumIndex[v]
	return ok
}

// EnumOrdinal returns the zero-based declaration index of enum value v in f.
func (f *Field) EnumOrdinal(v string) (int, bool) {
	if f == nil || f.enumIndex == nil {
		return 0, false
	}
	ord, ok := f.enumIndex[v]
	return ord, ok
}

// HasChildren reports whether f declares any nested child fields.
func (f *Field) HasChildren() bool {
	return f != nil && len(f.children) > 0
}

// Child looks up a direct child field of f by canonical name or enabled camelCase alias.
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

// Name returns the registered function name, or "" if fn is nil.
func (fn *Function) Name() string {
	if fn == nil {
		return ""
	}
	return fn.name
}

// ParamLen returns the number of declared parameters in fn, or 0 if fn is nil.
func (fn *Function) ParamLen() int {
	if fn == nil {
		return 0
	}
	return len(fn.params)
}

// Param returns the i-th [ParamSpec] of fn, or a zero [ParamSpec] if out of range.
func (fn *Function) Param(i int) ParamSpec {
	if fn == nil || i < 0 || i >= len(fn.params) {
		return ParamSpec{}
	}
	return fn.params[i]
}

// Params returns an iterator over the declared parameters of fn in order.
func (fn *Function) Params() iter.Seq[ParamSpec] {
	return func(yield func(ParamSpec) bool) {
		if fn == nil {
			return
		}
		for _, p := range fn.params {
			if !yield(p) {
				return
			}
		}
	}
}

// ReturnType returns the return [ValueType] of fn, or [TypeUnspecified] if fn is nil.
func (fn *Function) ReturnType() ValueType {
	if fn == nil {
		return TypeUnspecified
	}
	return fn.returnType
}

// Variadic reports whether fn accepts zero or more repetitions of its final parameter.
func (fn *Function) Variadic() bool {
	return fn != nil && fn.variadic
}

// Value is an immutable, allocation-free typed scalar or null value produced by
// type checking and passed to and returned from [FunctionHandler] callbacks.
type Value struct {
	kind   ValueType
	isNull bool
	str    string
	i64    int64
	u64    uint64
	f64    float64
	b      bool
	ts     time.Time
	dur    time.Duration
}

// StringValue returns a [Value] holding string s.
func StringValue(s string) Value {
	return Value{kind: TypeString, str: s}
}

// Int64Value returns a [Value] holding int64 n.
func Int64Value(n int64) Value {
	return Value{kind: TypeInt64, i64: n}
}

// Uint64Value returns a [Value] holding uint64 n.
func Uint64Value(n uint64) Value {
	return Value{kind: TypeUint64, u64: n}
}

// Float64Value returns a [Value] holding float64 f.
func Float64Value(f float64) Value {
	return Value{kind: TypeFloat64, f64: f}
}

// BoolValue returns a [Value] holding bool b.
func BoolValue(b bool) Value {
	return Value{kind: TypeBool, b: b}
}

// EnumValue returns a [Value] holding enum value name.
func EnumValue(name string) Value {
	return Value{kind: TypeEnum, str: name}
}

// TimestampValue returns a [Value] holding t. Non-zero timestamps are normalized
// to UTC with monotonic clock readings stripped via t.UTC().Round(0).
func TimestampValue(t time.Time) Value {
	if !t.IsZero() {
		t = t.UTC().Round(0)
	}
	return Value{kind: TypeTimestamp, ts: t}
}

// DurationValue returns a [Value] holding duration d.
func DurationValue(d time.Duration) Value {
	return Value{kind: TypeDuration, dur: d}
}

// NullValue returns a [Value] representing the filter null literal.
func NullValue() Value {
	return Value{isNull: true}
}

// Type returns the [ValueType] of v, or [TypeUnspecified] for null or zero values.
func (v Value) Type() ValueType {
	return v.kind
}

// IsNull reports whether v represents a null literal.
func (v Value) IsNull() bool {
	return v.isNull
}

// AsString returns the underlying string if v has type [TypeString].
func (v Value) AsString() (string, bool) {
	if v.kind != TypeString {
		return "", false
	}
	return v.str, true
}

// AsInt64 returns the underlying int64 if v has type [TypeInt64].
func (v Value) AsInt64() (int64, bool) {
	if v.kind != TypeInt64 {
		return 0, false
	}
	return v.i64, true
}

// AsUint64 returns the underlying uint64 if v has type [TypeUint64].
func (v Value) AsUint64() (uint64, bool) {
	if v.kind != TypeUint64 {
		return 0, false
	}
	return v.u64, true
}

// AsFloat64 returns the underlying float64 if v has type [TypeFloat64].
func (v Value) AsFloat64() (float64, bool) {
	if v.kind != TypeFloat64 {
		return 0, false
	}
	return v.f64, true
}

// AsBool returns the underlying bool if v has type [TypeBool].
func (v Value) AsBool() (bool, bool) {
	if v.kind != TypeBool {
		return false, false
	}
	return v.b, true
}

// AsEnum returns the underlying enum name if v has type [TypeEnum].
func (v Value) AsEnum() (string, bool) {
	if v.kind != TypeEnum {
		return "", false
	}
	return v.str, true
}

// AsTimestamp returns the underlying UTC timestamp if v has type [TypeTimestamp].
func (v Value) AsTimestamp() (time.Time, bool) {
	if v.kind != TypeTimestamp {
		return time.Time{}, false
	}
	return v.ts, true
}

// AsDuration returns the underlying duration if v has type [TypeDuration].
func (v Value) AsDuration() (time.Duration, bool) {
	if v.kind != TypeDuration {
		return 0, false
	}
	return v.dur, true
}

// Any returns the Go representation of v, or nil for null and zero values.
func (v Value) Any() any {
	if v.isNull {
		return nil
	}
	switch v.kind {
	case TypeString, TypeEnum:
		return v.str
	case TypeInt64:
		return v.i64
	case TypeUint64:
		return v.u64
	case TypeFloat64:
		return v.f64
	case TypeBool:
		return v.b
	case TypeTimestamp:
		return v.ts
	case TypeDuration:
		return v.dur
	default:
		return nil
	}
}

// Equal reports whether v and other have the same type and equal values.
func (v Value) Equal(other Value) bool {
	if v.isNull || other.isNull {
		return v.isNull && other.isNull
	}
	if v.kind != other.kind {
		return false
	}
	switch v.kind {
	case TypeString, TypeEnum:
		return v.str == other.str
	case TypeInt64:
		return v.i64 == other.i64
	case TypeUint64:
		return v.u64 == other.u64
	case TypeFloat64:
		if math.IsNaN(v.f64) && math.IsNaN(other.f64) {
			return true
		}
		return v.f64 == other.f64
	case TypeBool:
		return v.b == other.b
	case TypeTimestamp:
		return v.ts.Equal(other.ts)
	case TypeDuration:
		return v.dur == other.dur
	default:
		return true
	}
}

// String returns the canonical filter literal representation of v.
func (v Value) String() string {
	if v.isNull {
		return "null"
	}
	switch v.kind {
	case TypeString:
		var b strings.Builder
		writeQuotedString(&b, v.str)
		return b.String()
	case TypeInt64:
		return strconv.FormatInt(v.i64, 10)
	case TypeUint64:
		return strconv.FormatUint(v.u64, 10)
	case TypeFloat64:
		return strconv.FormatFloat(v.f64, 'g', -1, 64)
	case TypeBool:
		return strconv.FormatBool(v.b)
	case TypeEnum:
		return v.str
	case TypeTimestamp:
		return v.ts.Format(time.RFC3339Nano)
	case TypeDuration:
		return formatDuration(v.dur)
	default:
		return ""
	}
}

func formatDuration(d time.Duration) string {
	neg := d < 0
	var mag uint64
	switch {
	case d == math.MinInt64:
		mag = math.MaxInt64 + 1
	case neg:
		mag = uint64(-d)
	default:
		mag = uint64(d)
	}
	const nanosPerSecond = 1_000_000_000
	sec := mag / nanosPerSecond
	nsec := mag % nanosPerSecond
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	b.WriteString(strconv.FormatUint(sec, 10))
	if nsec > 0 {
		frac := strconv.FormatUint(nsec, 10)
		b.WriteByte('.')
		for range 9 - len(frac) {
			b.WriteByte('0')
		}
		b.WriteString(strings.TrimRight(frac, "0"))
	}
	b.WriteByte('s')
	return b.String()
}

// WildcardKind classifies leading and trailing '*' wildcard syntax on a string literal.
type WildcardKind uint8

const (
	// WildcardNone indicates an exact literal with no leading or trailing '*'.
	WildcardNone WildcardKind = iota
	// WildcardAny indicates a pattern consisting solely of '*' characters, matching any string.
	WildcardAny
	// WildcardPrefix indicates a trailing '*' ("foo*"), matching strings with the prefix.
	WildcardPrefix
	// WildcardSuffix indicates a leading '*' ("*foo"), matching strings with the suffix.
	WildcardSuffix
	// WildcardContains indicates both leading and trailing '*' ("*foo*"), matching substrings.
	WildcardContains
)

// Valid reports whether k is a defined [WildcardKind].
func (k WildcardKind) Valid() bool {
	return k <= WildcardContains
}

// String returns the canonical uppercase name of k, or "WILDCARD_KIND(n)" for undefined values.
func (k WildcardKind) String() string {
	switch k {
	case WildcardNone:
		return "NONE"
	case WildcardAny:
		return "ANY"
	case WildcardPrefix:
		return "PREFIX"
	case WildcardSuffix:
		return "SUFFIX"
	case WildcardContains:
		return "CONTAINS"
	default:
		return "WILDCARD_KIND(" + strconv.FormatUint(uint64(k), 10) + ")"
	}
}

// WildcardPattern represents a parsed leading/trailing '*' wildcard string match pattern.
// The zero value matches only the empty string.
type WildcardPattern struct {
	kind  WildcardKind
	value string
	raw   string
}

// ParseWildcard parses leading and trailing '*' characters in raw into a [WildcardPattern].
// Interior '*' characters are treated as literal characters.
func ParseWildcard(raw string) WildcardPattern {
	if raw == "" {
		return WildcardPattern{}
	}
	if strings.Trim(raw, "*") == "" {
		return WildcardPattern{
			kind: WildcardAny,
			raw:  raw,
		}
	}
	prefixStar := raw[0] == '*'
	suffixStar := raw[len(raw)-1] == '*'
	switch {
	case prefixStar && suffixStar:
		return WildcardPattern{
			kind:  WildcardContains,
			value: raw[1 : len(raw)-1],
			raw:   raw,
		}
	case suffixStar:
		return WildcardPattern{
			kind:  WildcardPrefix,
			value: raw[:len(raw)-1],
			raw:   raw,
		}
	case prefixStar:
		return WildcardPattern{
			kind:  WildcardSuffix,
			value: raw[1:],
			raw:   raw,
		}
	default:
		return WildcardPattern{
			kind:  WildcardNone,
			value: raw,
			raw:   raw,
		}
	}
}

// Kind returns the [WildcardKind] of p.
func (p WildcardPattern) Kind() WildcardKind {
	return p.kind
}

// Value returns the literal substring stripped of its leading/trailing wildcard markers.
func (p WildcardPattern) Value() string {
	return p.value
}

// Raw returns the original unparsed pattern string.
func (p WildcardPattern) Raw() string {
	return p.raw
}

// IsWildcard reports whether p contains a leading or trailing wildcard.
func (p WildcardPattern) IsWildcard() bool {
	return p.kind != WildcardNone
}

// Match reports whether s matches p.
func (p WildcardPattern) Match(s string) bool {
	switch p.kind {
	case WildcardNone:
		return s == p.value
	case WildcardAny:
		return true
	case WildcardPrefix:
		return strings.HasPrefix(s, p.value)
	case WildcardSuffix:
		return strings.HasSuffix(s, p.value)
	case WildcardContains:
		return strings.Contains(s, p.value)
	default:
		return false
	}
}

// String returns the raw pattern string.
func (p WildcardPattern) String() string {
	return p.raw
}

func isSchemaIdentifier(s string) bool {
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

func isValidFunctionName(name string) bool {
	if name == "" {
		return false
	}
	rem := name
	for {
		dot := strings.IndexByte(rem, '.')
		var seg string
		if dot < 0 {
			seg = rem
		} else {
			seg = rem[:dot]
		}
		if !isSchemaIdentifier(seg) {
			return false
		}
		if dot < 0 {
			return true
		}
		rem = rem[dot+1:]
	}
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
