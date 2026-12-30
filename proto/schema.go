package aipproto

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/AndreiCocan/golang-aip/fields"
	"github.com/AndreiCocan/golang-aip/filtering"
	"github.com/AndreiCocan/golang-aip/ordering"
)

// DefaultMaxSchemaDepth is the default maximum message nesting depth expanded by
// [FieldSchema], [FilterSchema], and [OrderSchema].
const DefaultMaxSchemaDepth = 16

// ErrInvalidDescriptor reports that a protobuf message descriptor is nil, empty,
// or contains an unsupported field definition.
var ErrInvalidDescriptor = errors.New("aipproto: invalid descriptor")

// FieldSchemaOptions configures [FieldSchema] and [MustFieldSchema].
//
// The zero value uses [DefaultMaxSchemaDepth] and disables lowerCamelCase field
// aliases. When multiple values are supplied, positive MaxDepth values overwrite
// earlier values and boolean flags combine with logical OR. Negative MaxDepth
// values fail with [ErrInvalidOption].
type FieldSchemaOptions struct {
	// MaxDepth limits message nesting depth expanded when deriving a [fields.Schema]
	// (0 uses [DefaultMaxSchemaDepth]).
	MaxDepth int
	// CamelCaseAliases sets [fields.SchemaOptions.CamelCaseAliases].
	CamelCaseAliases bool
}

// FilterSchemaOptions configures [FilterSchema] and [MustFilterSchema].
//
// The zero value uses [DefaultMaxSchemaDepth] and zero [filtering.SchemaOptions].
// When multiple values are supplied, positive MaxDepth values overwrite earlier
// values and Schema fields merge left to right. Negative MaxDepth values fail
// with [ErrInvalidOption].
type FilterSchemaOptions struct {
	// MaxDepth limits message nesting depth expanded when deriving a [filtering.Schema]
	// (0 uses [DefaultMaxSchemaDepth]).
	MaxDepth int
	// Schema forwards [filtering.SchemaOptions] to [filtering.NewSchema].
	Schema filtering.SchemaOptions
}

// OrderSchemaOptions configures [OrderSchema] and [MustOrderSchema].
//
// The zero value discovers all naturally sortable fields recursively up to
// [DefaultMaxSchemaDepth] while skipping repeated, map, and unsortable
// well-known types. When multiple values are supplied, options merge left to
// right: Fields append, positive MaxDepth values overwrite earlier values,
// non-empty DefaultOrder and TieBreaker strings overwrite earlier values,
// boolean flags combine with logical OR, and Nulls entries merge with later
// keys overwriting earlier keys. Negative MaxDepth values, invalid
// [ordering.NullsOrder] values, or Nulls keys absent from the derived schema
// fail with [ErrInvalidOption].
type OrderSchemaOptions struct {
	// Fields restricts the schema to the listed dot-separated proto field paths.
	// When empty, all naturally sortable fields are discovered recursively up to
	// MaxDepth (or depth 1 when DisableTraversal is true).
	Fields []string
	// MaxDepth limits message nesting depth during discovery and explicit path
	// resolution (0 uses [DefaultMaxSchemaDepth]).
	MaxDepth int
	// DefaultOrder sets [ordering.SchemaConfig.DefaultOrder].
	DefaultOrder string
	// TieBreaker sets [ordering.SchemaConfig.TieBreaker].
	TieBreaker string
	// CamelCaseAliases sets [ordering.SchemaConfig.CamelCaseAliases].
	CamelCaseAliases bool
	// DisableTraversal sets [ordering.SchemaConfig.DisableTraversal] and limits
	// automatic discovery to top-level fields.
	DisableTraversal bool
	// AllowCrossParent sets [ordering.SchemaConfig.AllowCrossParent].
	AllowCrossParent bool
	// Nulls sets per-field [ordering.NullsOrder] overrides keyed by canonical
	// dot-separated field path. Every key must exist in the derived schema.
	Nulls map[string]ordering.NullsOrder
}

type fieldSchemaConfig struct {
	maxDepth         int
	camelCaseAliases bool
}

func buildFieldSchemaConfig(opts []FieldSchemaOptions) (fieldSchemaConfig, error) {
	cfg := fieldSchemaConfig{maxDepth: DefaultMaxSchemaDepth}
	for _, opt := range opts {
		if opt.MaxDepth < 0 {
			return fieldSchemaConfig{}, fmt.Errorf("%w: max schema depth must not be negative", ErrInvalidOption)
		}
		if opt.MaxDepth > 0 {
			cfg.maxDepth = opt.MaxDepth
		}
		if opt.CamelCaseAliases {
			cfg.camelCaseAliases = true
		}
	}
	return cfg, nil
}

type filterSchemaConfig struct {
	maxDepth   int
	filterOpts filtering.SchemaOptions
}

func mergeFilterSchemaOpts(dst *filtering.SchemaOptions, src filtering.SchemaOptions) {
	if len(src.Functions) > 0 {
		dst.Functions = append(dst.Functions, src.Functions...)
	}
	if len(src.GlobalFields) > 0 {
		dst.GlobalFields = append(dst.GlobalFields, src.GlobalFields...)
	}
	if src.CamelCaseAliases {
		dst.CamelCaseAliases = true
	}
	if src.UndefinedMapKeys {
		dst.UndefinedMapKeys = true
	}
	if src.DisableGlobalRestrictions {
		dst.DisableGlobalRestrictions = true
	}
	if src.DisableWildcards {
		dst.DisableWildcards = true
	}
	if src.DisableNegation {
		dst.DisableNegation = true
	}
	if src.DisableTraversal {
		dst.DisableTraversal = true
	}
	if src.AllowBoolOrdering {
		dst.AllowBoolOrdering = true
	}
	if src.AllowEnumOrdering {
		dst.AllowEnumOrdering = true
	}
}

func buildFilterSchemaConfig(opts []FilterSchemaOptions) (filterSchemaConfig, error) {
	cfg := filterSchemaConfig{maxDepth: DefaultMaxSchemaDepth}
	for _, opt := range opts {
		if opt.MaxDepth < 0 {
			return filterSchemaConfig{}, fmt.Errorf("%w: max schema depth must not be negative", ErrInvalidOption)
		}
		if opt.MaxDepth > 0 {
			cfg.maxDepth = opt.MaxDepth
		}
		if len(opts) == 1 {
			cfg.filterOpts = opt.Schema
		} else {
			mergeFilterSchemaOpts(&cfg.filterOpts, opt.Schema)
		}
	}
	return cfg, nil
}

type orderSchemaConfig struct {
	fields           []string
	maxDepth         int
	defaultOrder     string
	tieBreaker       string
	camelCaseAliases bool
	disableTraversal bool
	allowCrossParent bool
	nulls            map[string]ordering.NullsOrder
}

func buildOrderSchemaConfig(opts []OrderSchemaOptions) (orderSchemaConfig, error) {
	cfg := orderSchemaConfig{maxDepth: DefaultMaxSchemaDepth}
	for _, opt := range opts {
		if err := applyOrderSchemaOption(&cfg, opt); err != nil {
			return orderSchemaConfig{}, err
		}
	}
	return cfg, nil
}

func applyOrderSchemaOption(cfg *orderSchemaConfig, opt OrderSchemaOptions) error {
	if opt.MaxDepth < 0 {
		return fmt.Errorf("%w: max schema depth must not be negative", ErrInvalidOption)
	}
	if opt.MaxDepth > 0 {
		cfg.maxDepth = opt.MaxDepth
	}
	if len(opt.Fields) > 0 {
		cfg.fields = append(cfg.fields, opt.Fields...)
	}
	if opt.DefaultOrder != "" {
		cfg.defaultOrder = opt.DefaultOrder
	}
	if opt.TieBreaker != "" {
		cfg.tieBreaker = opt.TieBreaker
	}
	cfg.camelCaseAliases = cfg.camelCaseAliases || opt.CamelCaseAliases
	cfg.disableTraversal = cfg.disableTraversal || opt.DisableTraversal
	cfg.allowCrossParent = cfg.allowCrossParent || opt.AllowCrossParent
	return mergeOrderNulls(&cfg.nulls, opt.Nulls)
}

func mergeOrderNulls(dst *map[string]ordering.NullsOrder, src map[string]ordering.NullsOrder) error {
	if len(src) == 0 {
		return nil
	}
	if *dst == nil {
		*dst = make(map[string]ordering.NullsOrder, len(src))
	}
	for _, k := range slices.Sorted(maps.Keys(src)) {
		v := src[k]
		if !v.Valid() {
			return fmt.Errorf("%w: invalid nulls order %s for field %q", ErrInvalidOption, v, k)
		}
		(*dst)[k] = v
	}
	return nil
}

// FieldSchema derives an immutable [fields.Schema] from md, translating field
// kinds, real oneof groups, and google.api.field_behavior annotations while
// treating opaque well-known types as leaf scalars and halting recursion at cycles
// or the configured depth limit.
//
// Returns [ErrInvalidDescriptor] for nil or fieldless descriptors,
// [ErrInvalidOption] for invalid options, or any behavior or schema validation error.
func FieldSchema(md protoreflect.MessageDescriptor, opts ...FieldSchemaOptions) (*fields.Schema, error) {
	if md == nil {
		return nil, fmt.Errorf("%w: message descriptor must not be nil", ErrInvalidDescriptor)
	}
	cfg, err := buildFieldSchemaConfig(opts)
	if err != nil {
		return nil, err
	}
	if md.Fields().Len() == 0 {
		return nil, fmt.Errorf("%w: message %s defines no fields", ErrInvalidDescriptor, md.FullName())
	}

	visiting := map[protoreflect.FullName]struct{}{
		md.FullName(): {},
	}
	specs, err := buildFieldSpecs(md, 1, cfg.maxDepth, visiting)
	if err != nil {
		return nil, err
	}
	return fields.NewSchema(specs, fields.SchemaOptions{CamelCaseAliases: cfg.camelCaseAliases})
}

// MustFieldSchema calls [FieldSchema] and panics on error.
func MustFieldSchema(md protoreflect.MessageDescriptor, opts ...FieldSchemaOptions) *fields.Schema {
	s, err := FieldSchema(md, opts...)
	if err != nil {
		panic(err)
	}
	return s
}

func buildFieldSpecs(
	md protoreflect.MessageDescriptor,
	depth int,
	maxDepth int,
	visiting map[protoreflect.FullName]struct{},
) ([]fields.FieldSpec, error) {
	fds := md.Fields()
	specs := make([]fields.FieldSpec, 0, fds.Len())
	for i := range fds.Len() {
		fd := fds.Get(i)
		spec, err := buildSingleFieldSpec(fd, depth, maxDepth, visiting)
		if err != nil {
			return nil, err
		}
		specs = append(specs, spec)
	}
	return specs, nil
}

func buildSingleFieldSpec(
	fd protoreflect.FieldDescriptor,
	depth int,
	maxDepth int,
	visiting map[protoreflect.FullName]struct{},
) (fields.FieldSpec, error) {
	behavior, err := ExtractFieldBehavior(fd)
	if err != nil {
		return fields.FieldSpec{}, err
	}

	var oneofGroup string
	if od := fd.ContainingOneof(); od != nil && !od.IsSynthetic() {
		oneofGroup = string(od.Name())
	}

	spec := fields.FieldSpec{
		Name:       string(fd.Name()),
		Behaviors:  behavior,
		OneofGroup: oneofGroup,
	}

	switch {
	case fd.IsMap():
		spec.Kind = fields.KindMap
		valFD := fd.MapValue()
		if valFD.Kind() == protoreflect.MessageKind || valFD.Kind() == protoreflect.GroupKind {
			children, childErr := expandFieldMessageChildren(valFD.Message(), depth, maxDepth, visiting)
			if childErr != nil {
				return fields.FieldSpec{}, childErr
			}
			spec.Fields = children
		}
	case fd.IsList():
		spec.Kind = fields.KindRepeated
		if fd.Kind() == protoreflect.MessageKind || fd.Kind() == protoreflect.GroupKind {
			children, childErr := expandFieldMessageChildren(fd.Message(), depth, maxDepth, visiting)
			if childErr != nil {
				return fields.FieldSpec{}, childErr
			}
			spec.Fields = children
		}
	case fd.Kind() == protoreflect.MessageKind || fd.Kind() == protoreflect.GroupKind:
		childMD := fd.Message()
		if isOpaqueScalarWKT(childMD.FullName()) {
			spec.Kind = fields.KindScalar
		} else {
			spec.Kind = fields.KindMessage
			children, childErr := expandFieldMessageChildren(childMD, depth, maxDepth, visiting)
			if childErr != nil {
				return fields.FieldSpec{}, childErr
			}
			spec.Fields = children
		}
	default:
		spec.Kind = fields.KindScalar
	}
	return spec, nil
}

func expandFieldMessageChildren(
	childMD protoreflect.MessageDescriptor,
	depth int,
	maxDepth int,
	visiting map[protoreflect.FullName]struct{},
) ([]fields.FieldSpec, error) {
	name := childMD.FullName()
	if depth >= maxDepth || isOpaqueScalarWKT(name) || name == "google.protobuf.Empty" {
		return nil, nil
	}
	if _, cycle := visiting[name]; cycle {
		return nil, nil
	}
	if childMD.Fields().Len() == 0 {
		return nil, nil
	}
	visiting[name] = struct{}{}
	defer delete(visiting, name)
	return buildFieldSpecs(childMD, depth+1, maxDepth, visiting)
}

func isOpaqueScalarWKT(fullName protoreflect.FullName) bool {
	switch fullName {
	case "google.protobuf.Timestamp",
		"google.protobuf.Duration",
		"google.protobuf.FieldMask",
		"google.protobuf.Any",
		"google.protobuf.Struct",
		"google.protobuf.Value",
		"google.protobuf.ListValue",
		"google.protobuf.BoolValue",
		"google.protobuf.Int32Value",
		"google.protobuf.Int64Value",
		"google.protobuf.UInt32Value",
		"google.protobuf.UInt64Value",
		"google.protobuf.FloatValue",
		"google.protobuf.DoubleValue",
		"google.protobuf.StringValue",
		"google.protobuf.BytesValue":
		return true
	default:
		return false
	}
}

// FilterSchema derives an immutable [filtering.Schema] from md, mapping scalar,
// enum, well-known timestamp, duration, struct, any, and wrapper types, repeated
// fields, maps, and nested messages while halting recursion at cycles or the
// configured depth limit.
//
// Returns [ErrInvalidDescriptor] for nil or fieldless descriptors,
// [ErrInvalidOption] for invalid options, or any [filtering.NewSchema] error.
func FilterSchema(md protoreflect.MessageDescriptor, opts ...FilterSchemaOptions) (*filtering.Schema, error) {
	if md == nil {
		return nil, fmt.Errorf("%w: message descriptor must not be nil", ErrInvalidDescriptor)
	}
	cfg, err := buildFilterSchemaConfig(opts)
	if err != nil {
		return nil, err
	}
	if md.Fields().Len() == 0 {
		return nil, fmt.Errorf("%w: message %s defines no fields", ErrInvalidDescriptor, md.FullName())
	}

	visiting := map[protoreflect.FullName]struct{}{
		md.FullName(): {},
	}
	specs, err := buildFilterSpecs(md, 1, cfg.maxDepth, visiting)
	if err != nil {
		return nil, err
	}
	return filtering.NewSchema(specs, cfg.filterOpts)
}

// MustFilterSchema calls [FilterSchema] and panics on error.
func MustFilterSchema(md protoreflect.MessageDescriptor, opts ...FilterSchemaOptions) *filtering.Schema {
	s, err := FilterSchema(md, opts...)
	if err != nil {
		panic(err)
	}
	return s
}

func buildFilterSpecs(
	md protoreflect.MessageDescriptor,
	depth int,
	maxDepth int,
	visiting map[protoreflect.FullName]struct{},
) ([]filtering.FieldSpec, error) {
	fds := md.Fields()
	specs := make([]filtering.FieldSpec, 0, fds.Len())
	for i := range fds.Len() {
		fd := fds.Get(i)
		ft, err := buildFilterFieldType(fd, depth, maxDepth, visiting)
		if err != nil {
			return nil, err
		}
		specs = append(specs, filtering.FieldSpec{
			Name: string(fd.Name()),
			Type: ft,
		})
	}
	return specs, nil
}

func buildFilterFieldType(
	fd protoreflect.FieldDescriptor,
	depth int,
	maxDepth int,
	visiting map[protoreflect.FullName]struct{},
) (filtering.FieldType, error) {
	switch {
	case fd.IsMap():
		keyType, err := protoKindToFilterMapKey(fd.MapKey().Kind())
		if err != nil {
			return filtering.FieldType{}, fmt.Errorf("%w: field %s: %w", ErrInvalidDescriptor, fd.FullName(), err)
		}
		valType, err := buildSingularFilterType(fd.MapValue(), depth, maxDepth, visiting)
		if err != nil {
			return filtering.FieldType{}, err
		}
		if valType.Kind() == filtering.TypeRepeated || valType.Kind() == filtering.TypeMap {
			valType = filtering.AnyType()
		}
		return filtering.MapType(keyType, valType), nil
	case fd.IsList():
		elemType, err := buildSingularFilterType(fd, depth, maxDepth, visiting)
		if err != nil {
			return filtering.FieldType{}, err
		}
		if elemType.Kind() == filtering.TypeRepeated || elemType.Kind() == filtering.TypeMap {
			elemType = filtering.AnyType()
		}
		return filtering.RepeatedType(elemType), nil
	default:
		return buildSingularFilterType(fd, depth, maxDepth, visiting)
	}
}

func buildSingularFilterType(
	fd protoreflect.FieldDescriptor,
	depth int,
	maxDepth int,
	visiting map[protoreflect.FullName]struct{},
) (filtering.FieldType, error) {
	switch fd.Kind() {
	case protoreflect.StringKind, protoreflect.BytesKind:
		return filtering.StringType(), nil
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind,
		protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		return filtering.Int64Type(), nil
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind,
		protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		return filtering.Uint64Type(), nil
	case protoreflect.FloatKind, protoreflect.DoubleKind:
		return filtering.Float64Type(), nil
	case protoreflect.BoolKind:
		return filtering.BoolType(), nil
	case protoreflect.EnumKind:
		vals := fd.Enum().Values()
		names := make([]string, vals.Len())
		for i := range vals.Len() {
			names[i] = string(vals.Get(i).Name())
		}
		return filtering.EnumType(names...), nil
	case protoreflect.MessageKind, protoreflect.GroupKind:
		return buildFilterMessageType(fd.Message(), depth, maxDepth, visiting)
	default:
		return filtering.FieldType{}, fmt.Errorf("%w: field %s has unsupported kind %s", ErrInvalidDescriptor, fd.FullName(), fd.Kind())
	}
}

func buildFilterMessageType(
	childMD protoreflect.MessageDescriptor,
	depth int,
	maxDepth int,
	visiting map[protoreflect.FullName]struct{},
) (filtering.FieldType, error) {
	if ft, ok := wellKnownFilterType(childMD.FullName()); ok {
		return ft, nil
	}
	name := childMD.FullName()
	if depth >= maxDepth || childMD.Fields().Len() == 0 {
		return filtering.MessageType(), nil
	}
	if _, cycle := visiting[name]; cycle {
		return filtering.MessageType(), nil
	}
	visiting[name] = struct{}{}
	defer delete(visiting, name)
	children, err := buildFilterSpecs(childMD, depth+1, maxDepth, visiting)
	if err != nil {
		return filtering.FieldType{}, err
	}
	return filtering.MessageType(children...), nil
}

func wellKnownFilterType(fullName protoreflect.FullName) (filtering.FieldType, bool) {
	switch fullName {
	case "google.protobuf.Timestamp":
		return filtering.TimestampType(), true
	case "google.protobuf.Duration":
		return filtering.DurationType(), true
	case "google.protobuf.Struct":
		return filtering.StructType(), true
	case "google.protobuf.Value", "google.protobuf.Any":
		return filtering.AnyType(), true
	case "google.protobuf.ListValue":
		return filtering.RepeatedType(filtering.AnyType()), true
	case "google.protobuf.StringValue", "google.protobuf.BytesValue", "google.protobuf.FieldMask":
		return filtering.StringType(), true
	case "google.protobuf.Int32Value", "google.protobuf.Int64Value":
		return filtering.Int64Type(), true
	case "google.protobuf.UInt32Value", "google.protobuf.UInt64Value":
		return filtering.Uint64Type(), true
	case "google.protobuf.FloatValue", "google.protobuf.DoubleValue":
		return filtering.Float64Type(), true
	case "google.protobuf.BoolValue":
		return filtering.BoolType(), true
	default:
		return filtering.FieldType{}, false
	}
}

func protoKindToFilterMapKey(kind protoreflect.Kind) (filtering.ValueType, error) {
	switch kind {
	case protoreflect.StringKind:
		return filtering.TypeString, nil
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind,
		protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		return filtering.TypeInt64, nil
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind,
		protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		return filtering.TypeUint64, nil
	case protoreflect.BoolKind:
		return filtering.TypeBool, nil
	default:
		return filtering.TypeUnspecified, fmt.Errorf("unsupported map key kind %s", kind)
	}
}

// OrderSchema derives an immutable [ordering.Schema] from md, mapping naturally
// sortable protobuf scalar fields, wrapper types, enums (in declaration order),
// google.protobuf.Timestamp, and google.protobuf.Duration to their exact
// [ordering.ValueType].
//
// When [OrderSchemaOptions.Fields] is empty, OrderSchema discovers sortable
// fields recursively up to [OrderSchemaOptions.MaxDepth] (default
// [DefaultMaxSchemaDepth], or depth 1 when [OrderSchemaOptions.DisableTraversal]
// is true), guarding against cyclic message references and skipping repeated,
// map, and unsortable well-known types (Any, Struct, Value, ListValue,
// FieldMask, Empty). When [OrderSchemaOptions.Fields] is non-empty, each path
// is strictly validated against md and must resolve to a sortable leaf field.
//
// Returns [ErrInvalidDescriptor] for nil descriptors, messages with no sortable
// fields, or invalid explicit field paths; [ErrInvalidOption] for negative
// MaxDepth or invalid Nulls entries; or any [ordering.NewSchema] error.
func OrderSchema(md protoreflect.MessageDescriptor, opts ...OrderSchemaOptions) (*ordering.Schema, error) {
	if md == nil {
		return nil, fmt.Errorf("%w: message descriptor must not be nil", ErrInvalidDescriptor)
	}
	cfg, err := buildOrderSchemaConfig(opts)
	if err != nil {
		return nil, err
	}
	if md.Fields().Len() == 0 {
		return nil, fmt.Errorf("%w: message %s defines no fields", ErrInvalidDescriptor, md.FullName())
	}

	var specs []ordering.FieldSpec
	if len(cfg.fields) > 0 {
		specs, err = resolveExplicitOrderFields(md, cfg)
		if err != nil {
			return nil, err
		}
	} else {
		maxDepth := cfg.maxDepth
		if cfg.disableTraversal {
			maxDepth = 1
		}
		visiting := map[protoreflect.FullName]struct{}{
			md.FullName(): {},
		}
		specs = discoverOrderFields(md, "", 1, maxDepth, visiting, cfg.nulls, nil)
		if len(specs) == 0 {
			return nil, fmt.Errorf("%w: message %s defines no sortable fields", ErrInvalidDescriptor, md.FullName())
		}
	}

	if err := validateOrderNullsKeys(cfg.nulls, specs); err != nil {
		return nil, err
	}

	return ordering.NewSchema(ordering.SchemaConfig{
		Fields:           specs,
		DefaultOrder:     cfg.defaultOrder,
		TieBreaker:       cfg.tieBreaker,
		CamelCaseAliases: cfg.camelCaseAliases,
		DisableTraversal: cfg.disableTraversal,
		AllowCrossParent: cfg.allowCrossParent,
	})
}

// MustOrderSchema calls [OrderSchema] and panics on error.
func MustOrderSchema(md protoreflect.MessageDescriptor, opts ...OrderSchemaOptions) *ordering.Schema {
	s, err := OrderSchema(md, opts...)
	if err != nil {
		panic(err)
	}
	return s
}

func validateOrderNullsKeys(nulls map[string]ordering.NullsOrder, specs []ordering.FieldSpec) error {
	if len(nulls) == 0 {
		return nil
	}
	validPaths := make(map[string]struct{}, len(specs))
	for _, spec := range specs {
		validPaths[spec.Path] = struct{}{}
	}
	for _, k := range slices.Sorted(maps.Keys(nulls)) {
		if _, ok := validPaths[k]; !ok {
			return fmt.Errorf("%w: nulls override references unknown or unsortable field %q", ErrInvalidOption, k)
		}
	}
	return nil
}

func resolveExplicitOrderFields(md protoreflect.MessageDescriptor, cfg orderSchemaConfig) ([]ordering.FieldSpec, error) {
	specs := make([]ordering.FieldSpec, 0, len(cfg.fields))
	for _, rawPath := range cfg.fields {
		fd, err := resolveOrderFieldPath(md, rawPath, cfg.maxDepth)
		if err != nil {
			return nil, err
		}
		valType, enumVals, ok := protoFieldToOrderType(fd)
		if !ok {
			return nil, fmt.Errorf("%w: field %q on message %s is not sortable", ErrInvalidDescriptor, rawPath, md.FullName())
		}
		specs = append(specs, ordering.FieldSpec{
			Path:       rawPath,
			Type:       valType,
			Nulls:      cfg.nulls[rawPath],
			EnumValues: enumVals,
		})
	}
	return specs, nil
}

func resolveOrderFieldPath(md protoreflect.MessageDescriptor, rawPath string, maxDepth int) (protoreflect.FieldDescriptor, error) {
	if rawPath == "" {
		return nil, fmt.Errorf("%w: empty field path on message %s", ErrInvalidDescriptor, md.FullName())
	}
	curMD := md
	rem := rawPath
	depth := 0
	for {
		seg, rest, hasDot := strings.Cut(rem, ".")
		if seg == "" {
			return nil, fmt.Errorf("%w: invalid field path %q on message %s", ErrInvalidDescriptor, rawPath, md.FullName())
		}
		depth++
		if depth > maxDepth {
			return nil, fmt.Errorf("%w: field path %q exceeds max schema depth %d", ErrInvalidDescriptor, rawPath, maxDepth)
		}
		fd := curMD.Fields().ByName(protoreflect.Name(seg))
		if fd == nil {
			return nil, fmt.Errorf("%w: message %s has no field %q in path %q", ErrInvalidDescriptor, curMD.FullName(), seg, rawPath)
		}
		if !hasDot {
			return fd, nil
		}
		if !isTraversableOrderMessageField(fd) {
			return nil, fmt.Errorf("%w: field %s cannot be traversed in path %q", ErrInvalidDescriptor, fd.FullName(), rawPath)
		}
		curMD = fd.Message()
		rem = rest
	}
}

func discoverOrderFields(
	md protoreflect.MessageDescriptor,
	prefix string,
	depth int,
	maxDepth int,
	visiting map[protoreflect.FullName]struct{},
	nulls map[string]ordering.NullsOrder,
	out []ordering.FieldSpec,
) []ordering.FieldSpec {
	fds := md.Fields()
	for i := range fds.Len() {
		fd := fds.Get(i)
		if fd.IsList() || fd.IsMap() {
			continue
		}
		path := joinFieldPath(prefix, string(fd.Name()))
		if valType, enumVals, ok := protoFieldToOrderType(fd); ok {
			out = append(out, ordering.FieldSpec{
				Path:       path,
				Type:       valType,
				Nulls:      nulls[path],
				EnumValues: enumVals,
			})
			continue
		}
		if depth >= maxDepth || !isTraversableOrderMessageField(fd) {
			continue
		}
		childMD := fd.Message()
		childName := childMD.FullName()
		if childMD.Fields().Len() == 0 {
			continue
		}
		if _, cycle := visiting[childName]; cycle {
			continue
		}
		visiting[childName] = struct{}{}
		out = discoverOrderFields(childMD, path, depth+1, maxDepth, visiting, nulls, out)
		delete(visiting, childName)
	}
	return out
}

func isTraversableOrderMessageField(fd protoreflect.FieldDescriptor) bool {
	if fd.IsList() || fd.IsMap() {
		return false
	}
	if fd.Kind() != protoreflect.MessageKind && fd.Kind() != protoreflect.GroupKind {
		return false
	}
	name := fd.Message().FullName()
	return !isOpaqueScalarWKT(name) && name != "google.protobuf.Empty"
}

func protoFieldToOrderType(fd protoreflect.FieldDescriptor) (ordering.ValueType, []string, bool) {
	if fd.IsList() || fd.IsMap() {
		return ordering.TypeUnspecified, nil, false
	}
	switch fd.Kind() {
	case protoreflect.StringKind:
		return ordering.TypeString, nil, true
	case protoreflect.BytesKind:
		return ordering.TypeBytes, nil, true
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind,
		protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		return ordering.TypeInt64, nil, true
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind,
		protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		return ordering.TypeUint64, nil, true
	case protoreflect.FloatKind, protoreflect.DoubleKind:
		return ordering.TypeFloat64, nil, true
	case protoreflect.BoolKind:
		return ordering.TypeBool, nil, true
	case protoreflect.EnumKind:
		vals := fd.Enum().Values()
		names := make([]string, vals.Len())
		for i := range vals.Len() {
			names[i] = string(vals.Get(i).Name())
		}
		return ordering.TypeEnum, names, true
	case protoreflect.MessageKind, protoreflect.GroupKind:
		vt, ok := wellKnownOrderType(fd.Message().FullName())
		return vt, nil, ok
	default:
		return ordering.TypeUnspecified, nil, false
	}
}

func wellKnownOrderType(fullName protoreflect.FullName) (ordering.ValueType, bool) {
	switch fullName {
	case "google.protobuf.Timestamp":
		return ordering.TypeTimestamp, true
	case "google.protobuf.Duration":
		return ordering.TypeDuration, true
	case "google.protobuf.StringValue":
		return ordering.TypeString, true
	case "google.protobuf.BytesValue":
		return ordering.TypeBytes, true
	case "google.protobuf.Int32Value", "google.protobuf.Int64Value":
		return ordering.TypeInt64, true
	case "google.protobuf.UInt32Value", "google.protobuf.UInt64Value":
		return ordering.TypeUint64, true
	case "google.protobuf.FloatValue", "google.protobuf.DoubleValue":
		return ordering.TypeFloat64, true
	case "google.protobuf.BoolValue":
		return ordering.TypeBool, true
	default:
		return ordering.TypeUnspecified, false
	}
}
