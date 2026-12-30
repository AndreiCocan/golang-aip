package aipproto

import (
	"bytes"
	"errors"
	"fmt"
	"iter"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/AndreiCocan/golang-aip/fields"
)

var (
	// ErrMessageTypeMismatch reports that two protobuf messages or a message and plan schema have incompatible descriptors.
	ErrMessageTypeMismatch = errors.New("aipproto: message type mismatch")
	// ErrUnsupportedMaskPath reports that a resolved field mask path cannot be applied to the target protobuf field.
	ErrUnsupportedMaskPath = errors.New("aipproto: unsupported field mask path")
)

// FromFieldMask converts a google.protobuf.FieldMask into a validated [fields.Mask],
// preserving all four mask states: nil maps to [fields.Omitted], a non-nil empty mask
// maps to [fields.Empty], ["*"] maps to [fields.Wildcard], and explicit paths are
// parsed via [fields.ParsePaths].
func FromFieldMask(fm *fieldmaskpb.FieldMask, opts ...fields.ParseOptions) (fields.Mask, error) {
	if fm == nil {
		if _, err := fields.ParsePaths(nil, opts...); err != nil {
			return fields.Mask{}, err
		}
		return fields.Omitted(), nil
	}
	return fields.ParsePaths(fm.GetPaths(), opts...)
}

// ToFieldMask converts a [fields.Mask] into a google.protobuf.FieldMask.
// [fields.Omitted] returns nil, [fields.Empty] returns a non-nil empty
// FieldMask, and wildcard or explicit masks return a FieldMask containing their
// canonical path strings.
func ToFieldMask(mask fields.Mask) *fieldmaskpb.FieldMask {
	if mask.IsOmitted() {
		return nil
	}
	if mask.IsEmpty() {
		return &fieldmaskpb.FieldMask{}
	}
	return &fieldmaskpb.FieldMask{Paths: mask.PathStrings()}
}

// PopulatedFunc returns a predicate suitable for [fields.UpdateOptions.Populated]
// that reports whether each dot-separated field path is present on msg according
// to protobuf field presence rules.
//
// It returns an error wrapping [ErrInvalidOption] if msg is nil or invalid.
func PopulatedFunc(msg proto.Message) (func(path string) bool, error) {
	if !isValidProtoMessage(msg) {
		return nil, fmt.Errorf("%w: message must not be nil", ErrInvalidOption)
	}
	return populatedFuncFor(msg.ProtoReflect()), nil
}

func populatedFuncFor(root protoreflect.Message) func(path string) bool {
	return func(path string) bool {
		parent, fd, ok := walkMessagePath(root, path)
		if !ok {
			return false
		}
		return parent.Has(fd)
	}
}

// TruthyFunc returns a predicate suitable for [fields.UpdateOptions.Truthy],
// [fields.CreateOptions.Truthy], and [fields.Schema.VerifyRequired] that reports
// whether each dot-separated field path on msg holds a non-empty (truthy) value:
// non-zero primitives, non-empty collections, or messages containing at least one
// truthy field.
//
// It returns an error wrapping [ErrInvalidOption] if msg is nil or invalid.
func TruthyFunc(msg proto.Message) (func(path string) bool, error) {
	if !isValidProtoMessage(msg) {
		return nil, fmt.Errorf("%w: message must not be nil", ErrInvalidOption)
	}
	return truthyFuncFor(msg.ProtoReflect()), nil
}

func truthyFuncFor(root protoreflect.Message) func(path string) bool {
	return func(path string) bool {
		parent, fd, ok := walkMessagePath(root, path)
		if !ok {
			return false
		}
		return isFieldTruthy(parent, fd, nil)
	}
}

// ChangedFunc returns a predicate suitable for [fields.UpdateOptions.Changed]
// and [fields.Schema.VerifyImmutable] that reports whether each dot-separated
// field path differs between existing and updated.
//
// It returns [ErrInvalidOption] if either message is nil or invalid, and
// [ErrMessageTypeMismatch] if existing and updated have different descriptors.
func ChangedFunc(existing, updated proto.Message) (func(path string) bool, error) {
	if !isValidProtoMessage(existing) {
		return nil, fmt.Errorf("%w: existing message must not be nil", ErrInvalidOption)
	}
	if !isValidProtoMessage(updated) {
		return nil, fmt.Errorf("%w: updated message must not be nil", ErrInvalidOption)
	}
	exRef := existing.ProtoReflect()
	upRef := updated.ProtoReflect()
	if exRef.Descriptor() != upRef.Descriptor() {
		return nil, fmt.Errorf("%w: existing %s does not match updated %s", ErrMessageTypeMismatch, exRef.Descriptor().FullName(), upRef.Descriptor().FullName())
	}
	return changedFuncFor(exRef, upRef), nil
}

func changedFuncFor(exRef, upRef protoreflect.Message) func(path string) bool {
	return func(path string) bool {
		return isPathChanged(exRef, upRef, path)
	}
}

// UpdateOptions configures [ResolveUpdate] and [ApplyUpdate].
//
// The zero value permits top-level wildcard ("*") update masks, enforces
// immutable field checks against the existing message, disables map key
// traversal, applies default [fields.ParseOptions] path and depth limits, and
// uses [fields.DefaultErrorDomain] without a single-field violation target.
// When multiple values are supplied, options merge left to right: boolean flags
// combine with logical OR, positive limits overwrite earlier values, and
// non-empty ErrorDomain and Field strings validate and overwrite earlier values.
// Negative limits or invalid ErrorDomain or Field values fail with [ErrInvalidOption].
type UpdateOptions struct {
	// AllowMissingCreate ignores the field mask and builds an upsert creation plan
	// including writable, immutable, and identifier fields while stripping
	// output-only and etag fields.
	AllowMissingCreate bool
	// DisableWildcard rejects top-level wildcard ("*") update masks with
	// [fields.ErrWildcardNotAllowed].
	DisableWildcard bool
	// SkipImmutableCheck skips immutable-field modification checks while
	// continuing to exclude immutable fields from writable update entries.
	SkipImmutableCheck bool
	// AllowMapKeys enables traversing into map entries by key in both mask
	// parsing and schema resolution.
	AllowMapKeys bool
	// MaxPaths limits the maximum accepted mask path count (0 uses [fields.DefaultMaxPaths]).
	MaxPaths int
	// MaxDepth limits the maximum segment count per mask path (0 uses [fields.DefaultMaxDepth]).
	MaxDepth int
	// ErrorDomain overrides [fields.DefaultErrorDomain] on mask and schema
	// validation errors when non-empty. Must be printable non-whitespace ASCII.
	ErrorDomain string
	// Field attaches an [aipstatus.BadRequest] violation targeting Field on mask
	// and schema validation errors when non-empty. Must be non-blank valid UTF-8.
	Field string
}

type updateConfig struct {
	allowMissingCreate bool
	disableWildcard    bool
	skipImmutableCheck bool
	allowMapKeys       bool
	maxPaths           int
	maxDepth           int
	errorDomain        string
	field              string
}

func buildUpdateConfig(opts []UpdateOptions) (updateConfig, error) {
	var cfg updateConfig
	for _, o := range opts {
		if err := applyUpdateOption(&cfg, o); err != nil {
			return updateConfig{}, err
		}
	}
	return cfg, nil
}

func applyUpdateOption(cfg *updateConfig, o UpdateOptions) error {
	cfg.allowMissingCreate = cfg.allowMissingCreate || o.AllowMissingCreate
	cfg.disableWildcard = cfg.disableWildcard || o.DisableWildcard
	cfg.skipImmutableCheck = cfg.skipImmutableCheck || o.SkipImmutableCheck
	cfg.allowMapKeys = cfg.allowMapKeys || o.AllowMapKeys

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
	if o.ErrorDomain != "" {
		if !isValidErrorDomain(o.ErrorDomain) {
			return fmt.Errorf("%w: error domain must be non-empty printable non-whitespace ASCII", ErrInvalidOption)
		}
		cfg.errorDomain = o.ErrorDomain
	}
	if o.Field != "" {
		if !isValidFieldOption(o.Field) {
			return fmt.Errorf("%w: field must be non-empty valid UTF-8", ErrInvalidOption)
		}
		cfg.field = o.Field
	}
	return nil
}

// ResolveUpdate converts pbMask and resolves an immutable [*fields.UpdatePlan]
// against schema with [PopulatedFunc], [TruthyFunc], and [ChangedFunc] wired
// automatically from existing and updated.
//
// When [UpdateOptions.AllowMissingCreate] is true, pbMask is ignored and an
// upsert creation plan is resolved. An interface-nil existing message is
// permitted only when [UpdateOptions.AllowMissingCreate] or
// [UpdateOptions.SkipImmutableCheck] is true; a typed-nil existing message is
// always rejected.
//
// Returns [fields.ErrInvalidSchema] if schema is nil, [ErrInvalidOption] for
// invalid options or nil/typed-nil messages, [ErrMessageTypeMismatch] when
// existing, updated, or schema descriptors do not match, or any structured
// [*aipstatus.Error] returned by [FromFieldMask] or [fields.Schema.ResolveUpdate].
func ResolveUpdate(
	schema *fields.Schema,
	existing, updated proto.Message,
	pbMask *fieldmaskpb.FieldMask,
	opts ...UpdateOptions,
) (*fields.UpdatePlan, error) {
	if schema == nil {
		return nil, fmt.Errorf("%w: schema must not be nil", fields.ErrInvalidSchema)
	}
	cfg, err := buildUpdateConfig(opts)
	if err != nil {
		return nil, err
	}
	if !isValidProtoMessage(updated) {
		return nil, fmt.Errorf("%w: updated message must not be nil", ErrInvalidOption)
	}
	if existing != nil && !isValidProtoMessage(existing) {
		return nil, fmt.Errorf("%w: existing message must not be a typed nil", ErrInvalidOption)
	}
	if existing == nil && !cfg.allowMissingCreate && !cfg.skipImmutableCheck {
		return nil, fmt.Errorf("%w: existing message must not be nil", ErrInvalidOption)
	}

	upRef := updated.ProtoReflect()
	var exRef protoreflect.Message
	if existing != nil {
		exRef = existing.ProtoReflect()
		if exRef.Descriptor() != upRef.Descriptor() {
			return nil, fmt.Errorf("%w: existing %s does not match updated %s", ErrMessageTypeMismatch, exRef.Descriptor().FullName(), upRef.Descriptor().FullName())
		}
	}
	if err := validateSchemaMatchesMessage(schema, upRef.Descriptor()); err != nil {
		return nil, err
	}

	var mask fields.Mask
	if cfg.allowMissingCreate {
		mask = fields.Omitted()
	} else {
		mask, err = FromFieldMask(pbMask, fields.ParseOptions{
			MaxPaths:     cfg.maxPaths,
			MaxDepth:     cfg.maxDepth,
			AllowMapKeys: cfg.allowMapKeys,
			ErrorDomain:  cfg.errorDomain,
			Field:        cfg.field,
		})
		if err != nil {
			return nil, err
		}
	}

	resolveOpts := fields.UpdateOptions{
		AllowMissingCreate: cfg.allowMissingCreate,
		DisableWildcard:    cfg.disableWildcard,
		SkipImmutableCheck: cfg.skipImmutableCheck,
		AllowMapKeys:       cfg.allowMapKeys,
		Truthy:             truthyFuncFor(upRef),
		ErrorDomain:        cfg.errorDomain,
		Field:              cfg.field,
	}
	if !cfg.allowMissingCreate && mask.IsOmitted() {
		resolveOpts.Populated = populatedFuncFor(upRef)
	}
	if exRef != nil && !cfg.allowMissingCreate && !cfg.skipImmutableCheck {
		resolveOpts.Changed = changedFuncFor(exRef, upRef)
	}

	return schema.ResolveUpdate(mask, resolveOpts)
}

// ApplyUpdate validates the update via [ResolveUpdate] and applies the resolved
// [*fields.UpdatePlan] from src into dst via [MergeUpdate].
//
// Both dst and src must be valid non-nil protobuf messages (including when
// [UpdateOptions.AllowMissingCreate] or [UpdateOptions.SkipImmutableCheck] is
// true). Validation runs to completion before any mutation occurs; on any
// error, dst is left unmodified. Self-aliasing (dst == src) validates without
// mutating dst.
//
// Returns the resolved [*fields.UpdatePlan] on success, or an error matching
// [ResolveUpdate] and [MergeUpdate] failure contracts.
func ApplyUpdate(
	schema *fields.Schema,
	dst, src proto.Message,
	pbMask *fieldmaskpb.FieldMask,
	opts ...UpdateOptions,
) (*fields.UpdatePlan, error) {
	if schema == nil {
		return nil, fmt.Errorf("%w: schema must not be nil", fields.ErrInvalidSchema)
	}
	if !isValidProtoMessage(dst) {
		return nil, fmt.Errorf("%w: destination message must not be nil", ErrInvalidOption)
	}
	if !isValidProtoMessage(src) {
		return nil, fmt.Errorf("%w: source message must not be nil", ErrInvalidOption)
	}
	plan, err := ResolveUpdate(schema, dst, src, pbMask, opts...)
	if err != nil {
		return nil, err
	}
	if err := MergeUpdate(dst, src, plan); err != nil {
		return nil, err
	}
	return plan, nil
}

func walkMessagePath(root protoreflect.Message, path string) (protoreflect.Message, protoreflect.FieldDescriptor, bool) {
	if path == "" {
		return nil, nil, false
	}
	cur := root
	rem := path
	for {
		seg, rest, hasDot := strings.Cut(rem, ".")
		if seg == "" {
			return nil, nil, false
		}
		fd := cur.Descriptor().Fields().ByName(protoreflect.Name(seg))
		if fd == nil {
			return nil, nil, false
		}
		if !hasDot {
			return cur, fd, true
		}
		if fd.IsList() || fd.IsMap() || (fd.Kind() != protoreflect.MessageKind && fd.Kind() != protoreflect.GroupKind) {
			return nil, nil, false
		}
		if !cur.Has(fd) {
			return nil, nil, false
		}
		cur = cur.Get(fd).Message()
		rem = rest
	}
}

func isFieldTruthy(m protoreflect.Message, fd protoreflect.FieldDescriptor, visited map[uintptr]struct{}) bool {
	if !m.Has(fd) {
		return false
	}
	if fd.IsList() {
		return m.Get(fd).List().Len() > 0
	}
	if fd.IsMap() {
		return m.Get(fd).Map().Len() > 0
	}
	val := m.Get(fd)
	switch fd.Kind() {
	case protoreflect.BoolKind:
		return val.Bool()
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind,
		protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		return val.Int() != 0
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind,
		protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		return val.Uint() != 0
	case protoreflect.FloatKind, protoreflect.DoubleKind:
		return val.Float() != 0
	case protoreflect.StringKind:
		return val.String() != ""
	case protoreflect.BytesKind:
		return len(val.Bytes()) > 0
	case protoreflect.EnumKind:
		return val.Enum() != 0
	case protoreflect.MessageKind, protoreflect.GroupKind:
		return isMessageTruthy(val.Message(), visited)
	default:
		return false
	}
}

func isMessageTruthy(m protoreflect.Message, visited map[uintptr]struct{}) bool {
	if !m.IsValid() {
		return false
	}
	ptr, hasPtr := messageIdentity(m)
	if hasPtr {
		if visited == nil {
			visited = make(map[uintptr]struct{}, 4)
		}
		if _, seen := visited[ptr]; seen {
			return false
		}
		visited[ptr] = struct{}{}
		defer delete(visited, ptr)
	}

	fds := m.Descriptor().Fields()
	for i := range fds.Len() {
		if isFieldTruthy(m, fds.Get(i), visited) {
			return true
		}
	}
	return false
}

func isPathChanged(exRoot, upRoot protoreflect.Message, path string) bool {
	if path == "" {
		return false
	}
	exCur, upCur := exRoot, upRoot
	exPresent, upPresent := true, true
	curDesc := exRoot.Descriptor()

	for rem := path; ; {
		seg, rest, hasDot := strings.Cut(rem, ".")
		if seg == "" {
			return false
		}
		fd := curDesc.Fields().ByName(protoreflect.Name(seg))
		if fd == nil {
			return false
		}
		if !hasDot {
			return !fieldEqual(exCur, exPresent, upCur, upPresent, fd)
		}
		if !isSingularMessageField(fd) {
			return false
		}
		exCur, exPresent = stepSubmessage(exCur, exPresent, fd)
		upCur, upPresent = stepSubmessage(upCur, upPresent, fd)
		if !exPresent && !upPresent {
			return false
		}
		curDesc = fd.Message()
		rem = rest
	}
}

func isSingularMessageField(fd protoreflect.FieldDescriptor) bool {
	return !fd.IsList() && !fd.IsMap() && (fd.Kind() == protoreflect.MessageKind || fd.Kind() == protoreflect.GroupKind)
}

func stepSubmessage(m protoreflect.Message, present bool, fd protoreflect.FieldDescriptor) (protoreflect.Message, bool) {
	if !present || !m.Has(fd) {
		return nil, false
	}
	return m.Get(fd).Message(), true
}

func fieldEqual(exMsg protoreflect.Message, exPresent bool, upMsg protoreflect.Message, upPresent bool, fd protoreflect.FieldDescriptor) bool {
	exHas := exPresent && exMsg.Has(fd)
	upHas := upPresent && upMsg.Has(fd)
	if !exHas && !upHas {
		return true
	}
	if exHas != upHas {
		return false
	}
	exVal := exMsg.Get(fd)
	upVal := upMsg.Get(fd)
	if fd.IsList() {
		return listEqual(fd, exVal.List(), upVal.List())
	}
	if fd.IsMap() {
		return mapEqual(fd.MapValue(), exVal.Map(), upVal.Map())
	}
	return singularValueEqual(fd.Kind(), exVal, upVal)
}

func listEqual(fd protoreflect.FieldDescriptor, a, b protoreflect.List) bool {
	if a.Len() != b.Len() {
		return false
	}
	for i := range a.Len() {
		if !singularValueEqual(fd.Kind(), a.Get(i), b.Get(i)) {
			return false
		}
	}
	return true
}

func mapEqual(valFD protoreflect.FieldDescriptor, a, b protoreflect.Map) bool {
	if a.Len() != b.Len() {
		return false
	}
	equal := true
	a.Range(func(k protoreflect.MapKey, av protoreflect.Value) bool {
		if !b.Has(k) || !singularValueEqual(valFD.Kind(), av, b.Get(k)) {
			equal = false
			return false
		}
		return true
	})
	return equal
}

func singularValueEqual(kind protoreflect.Kind, a, b protoreflect.Value) bool {
	switch kind {
	case protoreflect.BoolKind:
		return a.Bool() == b.Bool()
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind,
		protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		return a.Int() == b.Int()
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind,
		protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		return a.Uint() == b.Uint()
	case protoreflect.FloatKind, protoreflect.DoubleKind:
		fa, fb := a.Float(), b.Float()
		if math.IsNaN(fa) && math.IsNaN(fb) {
			return true
		}
		return fa == fb
	case protoreflect.StringKind:
		return a.String() == b.String()
	case protoreflect.BytesKind:
		return bytes.Equal(a.Bytes(), b.Bytes())
	case protoreflect.EnumKind:
		return a.Enum() == b.Enum()
	case protoreflect.MessageKind, protoreflect.GroupKind:
		return proto.Equal(a.Message().Interface(), b.Message().Interface())
	default:
		return false
	}
}

type mapKeyEntry struct {
	key  protoreflect.MapKey
	node *maskNode
}

type maskNode struct {
	keepAll  bool
	children map[string]*maskNode
	wildcard *maskNode
	mapKeys  map[any]*mapKeyEntry
}

func (n *maskNode) child(name string) *maskNode {
	if n.children == nil {
		n.children = make(map[string]*maskNode)
	}
	c, ok := n.children[name]
	if !ok {
		c = &maskNode{}
		n.children[name] = c
	}
	return c
}

func (n *maskNode) wild() *maskNode {
	if n.wildcard == nil {
		n.wildcard = &maskNode{}
	}
	return n.wildcard
}

func (n *maskNode) mapKey(k protoreflect.MapKey) *maskNode {
	if n.mapKeys == nil {
		n.mapKeys = make(map[any]*mapKeyEntry)
	}
	id := k.Interface()
	e, ok := n.mapKeys[id]
	if !ok {
		e = &mapKeyEntry{
			key:  k,
			node: &maskNode{},
		}
		n.mapKeys[id] = e
	}
	return e.node
}

func buildMaskTrie(
	md protoreflect.MessageDescriptor,
	paths iter.Seq[fields.Path],
	allowWildcards bool,
) (*maskNode, error) {
	root := &maskNode{}
	for p := range paths {
		if err := insertMaskPath(root, md, p, allowWildcards); err != nil {
			return nil, err
		}
	}
	return root, nil
}

func insertMaskPath(root *maskNode, md protoreflect.MessageDescriptor, p fields.Path, allowWildcards bool) error {
	if p.Len() == 0 {
		return fmt.Errorf("%w: empty field mask path", ErrUnsupportedMaskPath)
	}
	first, _ := p.Segment(0)
	if first.Kind() != fields.SegmentField {
		return fmt.Errorf("%w: top-level segment %q in %q", ErrUnsupportedMaskPath, first.String(), p.String())
	}
	fd := md.Fields().ByName(protoreflect.Name(first.Value()))
	if fd == nil {
		return fmt.Errorf("%w: message %s has no field %q", ErrMessageTypeMismatch, md.FullName(), first.Value())
	}
	node := root.child(first.Value())
	if p.Len() == 1 {
		node.keepAll = true
		return nil
	}
	return insertMaskPathRest(node, fd, p, 1, allowWildcards)
}

func insertMaskPathRest(node *maskNode, fd protoreflect.FieldDescriptor, p fields.Path, idx int, allowWildcards bool) error {
	for i := idx; i < p.Len(); i++ {
		seg, _ := p.Segment(i)
		var nextFD protoreflect.FieldDescriptor
		var nextNode *maskNode
		var done bool
		var err error

		switch {
		case fd.IsList():
			nextFD, nextNode, done, i, err = stepListMaskSegment(node, fd, p, i, seg, allowWildcards)
		case fd.IsMap():
			nextFD, nextNode, done, i, err = stepMapMaskSegment(node, fd, p, i, seg, allowWildcards)
		case fd.Kind() == protoreflect.MessageKind || fd.Kind() == protoreflect.GroupKind:
			nextFD, nextNode, err = stepMessageMaskChild(node, fd.Message(), seg, p)
		default:
			return fmt.Errorf("%w: cannot traverse scalar field %s in %q", ErrUnsupportedMaskPath, fd.FullName(), p.String())
		}
		if err != nil {
			return err
		}
		if done {
			return nil
		}
		fd = nextFD
		node = nextNode
	}
	node.keepAll = true
	return nil
}

func stepListMaskSegment(
	node *maskNode,
	fd protoreflect.FieldDescriptor,
	p fields.Path,
	i int,
	seg fields.Segment,
	allowWildcards bool,
) (protoreflect.FieldDescriptor, *maskNode, bool, int, error) {
	if seg.Kind() != fields.SegmentWildcard {
		return nil, nil, false, i, fmt.Errorf("%w: unsupported segment %q on repeated field %s in %q", ErrUnsupportedMaskPath, seg.String(), fd.FullName(), p.String())
	}
	if !allowWildcards {
		return nil, nil, false, i, fmt.Errorf("%w: collection wildcard in %q is not supported for update merge", ErrUnsupportedMaskPath, p.String())
	}
	node = node.wild()
	if i == p.Len()-1 {
		node.keepAll = true
		return nil, nil, true, i, nil
	}
	if fd.Kind() != protoreflect.MessageKind && fd.Kind() != protoreflect.GroupKind {
		return nil, nil, false, i, fmt.Errorf("%w: cannot traverse non-message repeated field %s in %q", ErrUnsupportedMaskPath, fd.FullName(), p.String())
	}
	nextSeg, _ := p.Segment(i + 1)
	nextFD, nextNode, err := stepMessageMaskChild(node, fd.Message(), nextSeg, p)
	if err != nil {
		return nil, nil, false, i, err
	}
	return nextFD, nextNode, false, i + 1, nil
}

func stepMessageMaskChild(
	node *maskNode,
	md protoreflect.MessageDescriptor,
	seg fields.Segment,
	p fields.Path,
) (protoreflect.FieldDescriptor, *maskNode, error) {
	if seg.Kind() != fields.SegmentField {
		return nil, nil, fmt.Errorf("%w: expected field segment, got %q in %q", ErrUnsupportedMaskPath, seg.String(), p.String())
	}
	childFD := md.Fields().ByName(protoreflect.Name(seg.Value()))
	if childFD == nil {
		return nil, nil, fmt.Errorf("%w: message %s has no field %q", ErrMessageTypeMismatch, md.FullName(), seg.Value())
	}
	return childFD, node.child(seg.Value()), nil
}

func stepMapMaskSegment(
	node *maskNode,
	fd protoreflect.FieldDescriptor,
	p fields.Path,
	i int,
	seg fields.Segment,
	allowWildcards bool,
) (protoreflect.FieldDescriptor, *maskNode, bool, int, error) {
	if seg.Kind() == fields.SegmentWildcard {
		if !allowWildcards {
			return nil, nil, false, i, fmt.Errorf("%w: collection wildcard in %q is not supported for update merge", ErrUnsupportedMaskPath, p.String())
		}
		node = node.wild()
	} else {
		mk, err := parseProtoMapKey(fd.MapKey().Kind(), seg.Value())
		if err != nil {
			return nil, nil, false, i, fmt.Errorf("%w: map field %s key %q in %q: %w", ErrUnsupportedMaskPath, fd.FullName(), seg.Value(), p.String(), err)
		}
		node = node.mapKey(mk)
	}
	if i == p.Len()-1 {
		node.keepAll = true
		return nil, nil, true, i, nil
	}
	valFD := fd.MapValue()
	if valFD.Kind() != protoreflect.MessageKind && valFD.Kind() != protoreflect.GroupKind {
		return nil, nil, false, i, fmt.Errorf("%w: cannot traverse non-message map value %s in %q", ErrUnsupportedMaskPath, fd.FullName(), p.String())
	}
	nextSeg, _ := p.Segment(i + 1)
	nextFD, nextNode, err := stepMessageMaskChild(node, valFD.Message(), nextSeg, p)
	if err != nil {
		return nil, nil, false, i, err
	}
	return nextFD, nextNode, false, i + 1, nil
}

func parseProtoMapKey(kind protoreflect.Kind, raw string) (protoreflect.MapKey, error) {
	switch kind {
	case protoreflect.StringKind:
		return protoreflect.ValueOfString(raw).MapKey(), nil
	case protoreflect.BoolKind:
		switch raw {
		case "true":
			return protoreflect.ValueOfBool(true).MapKey(), nil
		case "false":
			return protoreflect.ValueOfBool(false).MapKey(), nil
		default:
			return protoreflect.MapKey{}, fmt.Errorf("invalid bool map key %q", raw)
		}
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind:
		v, err := strconv.ParseInt(raw, 10, 32)
		if err != nil {
			return protoreflect.MapKey{}, err
		}
		return protoreflect.ValueOfInt32(int32(v)).MapKey(), nil
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return protoreflect.MapKey{}, err
		}
		return protoreflect.ValueOfInt64(v).MapKey(), nil
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		v, err := strconv.ParseUint(raw, 10, 32)
		if err != nil {
			return protoreflect.MapKey{}, err
		}
		return protoreflect.ValueOfUint32(uint32(v)).MapKey(), nil
	case protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		v, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			return protoreflect.MapKey{}, err
		}
		return protoreflect.ValueOfUint64(v).MapKey(), nil
	default:
		return protoreflect.MapKey{}, fmt.Errorf("unsupported map key kind %s", kind)
	}
}

func validateSchemaMatchesMessage(schema *fields.Schema, md protoreflect.MessageDescriptor) error {
	if schema == nil {
		return nil
	}
	for f := range schema.Fields() {
		if md.Fields().ByName(protoreflect.Name(f.Name())) == nil {
			return fmt.Errorf("%w: schema field %q does not exist on message %s", ErrMessageTypeMismatch, f.Name(), md.FullName())
		}
	}
	return nil
}

// PruneToReadPlan clears every field on msg not covered by plan's readable
// entries, supporting nested messages, repeated-message collection wildcards,
// and map key or wildcard projections.
//
// All plan paths are validated against msg's descriptor before mutating msg.
// Returns [ErrInvalidOption] for nil arguments, [ErrMessageTypeMismatch] when
// plan references fields absent from msg, and [ErrUnsupportedMaskPath] for
// unsupported path segments or invalid map key literals.
func PruneToReadPlan(msg proto.Message, plan *fields.ReadPlan) error {
	if !isValidProtoMessage(msg) {
		return fmt.Errorf("%w: message must not be nil", ErrInvalidOption)
	}
	if plan == nil {
		return fmt.Errorf("%w: read plan must not be nil", ErrInvalidOption)
	}
	m := msg.ProtoReflect()
	if err := validateSchemaMatchesMessage(plan.Schema(), m.Descriptor()); err != nil {
		return err
	}
	trie, err := buildMaskTrie(m.Descriptor(), plan.Paths(), true)
	if err != nil {
		return err
	}
	pruneMessage(m, trie)
	return nil
}

func pruneMessage(m protoreflect.Message, node *maskNode) {
	if node.keepAll {
		return
	}
	fds := m.Descriptor().Fields()
	for i := range fds.Len() {
		fd := fds.Get(i)
		if !m.Has(fd) {
			continue
		}
		child := node.children[string(fd.Name())]
		if child == nil {
			m.Clear(fd)
			continue
		}
		if child.keepAll {
			continue
		}
		switch {
		case fd.IsList():
			pruneListField(m, fd, child)
		case fd.IsMap():
			pruneMapField(m, fd, child)
		case fd.Kind() == protoreflect.MessageKind || fd.Kind() == protoreflect.GroupKind:
			pruneMessage(m.Mutable(fd).Message(), child)
		}
	}
}

func pruneListField(m protoreflect.Message, fd protoreflect.FieldDescriptor, node *maskNode) {
	if node.wildcard == nil {
		m.Clear(fd)
		return
	}
	if node.wildcard.keepAll {
		return
	}
	if fd.Kind() != protoreflect.MessageKind && fd.Kind() != protoreflect.GroupKind {
		return
	}
	list := m.Mutable(fd).List()
	for i := range list.Len() {
		pruneMessage(list.Get(i).Message(), node.wildcard)
	}
}

func pruneMapField(m protoreflect.Message, fd protoreflect.FieldDescriptor, node *maskNode) {
	mp := m.Mutable(fd).Map()
	isMsgVal := fd.MapValue().Kind() == protoreflect.MessageKind || fd.MapValue().Kind() == protoreflect.GroupKind

	keys := make([]protoreflect.MapKey, 0, mp.Len())
	mp.Range(func(k protoreflect.MapKey, _ protoreflect.Value) bool {
		keys = append(keys, k)
		return true
	})

	for _, k := range keys {
		var kn *maskNode
		if entry := node.mapKeys[k.Interface()]; entry != nil {
			kn = entry.node
		}
		switch {
		case node.wildcard == nil && kn == nil:
			mp.Clear(k)
		case node.wildcard != nil && node.wildcard.keepAll:
			continue
		case kn != nil && kn.keepAll:
			continue
		case isMsgVal:
			combined := mergePruneNodes(node.wildcard, kn)
			pruneMessage(mp.Get(k).Message(), combined)
		}
	}
}

func mergePruneNodes(a, b *maskNode) *maskNode {
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	out := &maskNode{
		keepAll: a.keepAll || b.keepAll,
	}
	if out.keepAll {
		return out
	}
	out.children = make(map[string]*maskNode, len(a.children)+len(b.children))
	maps.Copy(out.children, a.children)
	for k, v := range b.children {
		if existing, ok := out.children[k]; ok {
			out.children[k] = mergePruneNodes(existing, v)
		} else {
			out.children[k] = v
		}
	}
	out.wildcard = mergePruneNodes(a.wildcard, b.wildcard)
	if len(a.mapKeys) > 0 || len(b.mapKeys) > 0 {
		out.mapKeys = make(map[any]*mapKeyEntry, len(a.mapKeys)+len(b.mapKeys))
		maps.Copy(out.mapKeys, a.mapKeys)
		for id, e := range b.mapKeys {
			if existing, ok := out.mapKeys[id]; ok {
				out.mapKeys[id] = &mapKeyEntry{
					key:  e.key,
					node: mergePruneNodes(existing.node, e.node),
				}
			} else {
				out.mapKeys[id] = e
			}
		}
	}
	return out
}

// MergeUpdate applies the writable entries in plan from src into dst, clearing
// targeted fields that are unset in src and defensively cloning copied bytes and
// message values. Non-writable fields excluded from plan are left untouched.
//
// All plan paths are validated against dst's descriptor before mutating dst.
// Returns [ErrInvalidOption] for nil arguments, [ErrMessageTypeMismatch] when
// dst and src differ in descriptor or plan references absent fields, and
// [ErrUnsupportedMaskPath] for collection wildcards or invalid map key literals.
func MergeUpdate(dst, src proto.Message, plan *fields.UpdatePlan) error {
	if !isValidProtoMessage(dst) {
		return fmt.Errorf("%w: destination message must not be nil", ErrInvalidOption)
	}
	if !isValidProtoMessage(src) {
		return fmt.Errorf("%w: source message must not be nil", ErrInvalidOption)
	}
	if plan == nil {
		return fmt.Errorf("%w: update plan must not be nil", ErrInvalidOption)
	}
	dstRef := dst.ProtoReflect()
	srcRef := src.ProtoReflect()
	if dstRef.Descriptor() != srcRef.Descriptor() {
		return fmt.Errorf("%w: destination %s does not match source %s", ErrMessageTypeMismatch, dstRef.Descriptor().FullName(), srcRef.Descriptor().FullName())
	}
	if err := validateSchemaMatchesMessage(plan.Schema(), dstRef.Descriptor()); err != nil {
		return err
	}
	trie, err := buildMaskTrie(dstRef.Descriptor(), plan.Paths(), false)
	if err != nil {
		return err
	}
	if plan.IsNoOp() {
		return nil
	}
	if dstPtr, okA := messageIdentity(dstRef); okA {
		if srcPtr, okB := messageIdentity(srcRef); okB && dstPtr == srcPtr {
			return nil
		}
	}
	mergeMessage(dstRef, srcRef, trie)
	return nil
}

func mergeMessage(dst, src protoreflect.Message, node *maskNode) {
	fds := dst.Descriptor().Fields()
	for i := range fds.Len() {
		fd := fds.Get(i)
		child := node.children[string(fd.Name())]
		if child == nil {
			continue
		}
		if child.keepAll {
			copyWholeField(dst, src, fd)
			continue
		}
		switch {
		case fd.IsMap():
			mergeMapField(dst, src, fd, child)
		case fd.Kind() == protoreflect.MessageKind || fd.Kind() == protoreflect.GroupKind:
			if src.Has(fd) {
				mergeMessage(dst.Mutable(fd).Message(), src.Get(fd).Message(), child)
			} else if dst.Has(fd) {
				clearMessageNode(dst.Mutable(fd).Message(), child)
			}
		}
	}
}

func clearMessageNode(dst protoreflect.Message, node *maskNode) {
	fds := dst.Descriptor().Fields()
	for i := range fds.Len() {
		fd := fds.Get(i)
		child := node.children[string(fd.Name())]
		if child == nil || !dst.Has(fd) {
			continue
		}
		if child.keepAll {
			dst.Clear(fd)
			continue
		}
		switch {
		case fd.IsMap():
			clearMapNode(dst.Mutable(fd).Map(), fd.MapValue(), child)
		case fd.Kind() == protoreflect.MessageKind || fd.Kind() == protoreflect.GroupKind:
			clearMessageNode(dst.Mutable(fd).Message(), child)
		}
	}
}

func clearMapNode(dstMap protoreflect.Map, valFD protoreflect.FieldDescriptor, node *maskNode) {
	isMsgVal := valFD.Kind() == protoreflect.MessageKind || valFD.Kind() == protoreflect.GroupKind
	for _, entry := range node.mapKeys {
		mk := entry.key
		kn := entry.node
		if !dstMap.Has(mk) {
			continue
		}
		if kn.keepAll {
			dstMap.Clear(mk)
			continue
		}
		if isMsgVal {
			clearMessageNode(dstMap.Get(mk).Message(), kn)
		}
	}
}

func mergeMapField(dst, src protoreflect.Message, fd protoreflect.FieldDescriptor, node *maskNode) {
	valFD := fd.MapValue()
	isMsgVal := valFD.Kind() == protoreflect.MessageKind || valFD.Kind() == protoreflect.GroupKind
	srcHas := src.Has(fd)

	for _, entry := range node.mapKeys {
		mk := entry.key
		kn := entry.node
		if srcHas && src.Get(fd).Map().Has(mk) {
			srcVal := src.Get(fd).Map().Get(mk)
			dstMap := dst.Mutable(fd).Map()
			if kn.keepAll {
				dstMap.Set(mk, cloneSingularValue(valFD.Kind(), srcVal))
				continue
			}
			if isMsgVal {
				if !dstMap.Has(mk) {
					dstMap.Set(mk, dstMap.NewValue())
				}
				mergeMessage(dstMap.Get(mk).Message(), srcVal.Message(), kn)
			}
			continue
		}
		if !dst.Has(fd) {
			continue
		}
		dstMap := dst.Mutable(fd).Map()
		if !dstMap.Has(mk) {
			continue
		}
		if kn.keepAll {
			dstMap.Clear(mk)
		} else if isMsgVal {
			clearMessageNode(dstMap.Get(mk).Message(), kn)
		}
	}
}

func copyWholeField(dst, src protoreflect.Message, fd protoreflect.FieldDescriptor) {
	if !src.Has(fd) {
		dst.Clear(fd)
		return
	}
	if fd.IsList() {
		srcList := src.Get(fd).List()
		dst.Clear(fd)
		dstList := dst.Mutable(fd).List()
		for i := range srcList.Len() {
			dstList.Append(cloneSingularValue(fd.Kind(), srcList.Get(i)))
		}
		return
	}
	if fd.IsMap() {
		srcMap := src.Get(fd).Map()
		valKind := fd.MapValue().Kind()
		dst.Clear(fd)
		dstMap := dst.Mutable(fd).Map()
		srcMap.Range(func(k protoreflect.MapKey, v protoreflect.Value) bool {
			dstMap.Set(k, cloneSingularValue(valKind, v))
			return true
		})
		return
	}
	dst.Set(fd, cloneSingularValue(fd.Kind(), src.Get(fd)))
}

func cloneSingularValue(kind protoreflect.Kind, v protoreflect.Value) protoreflect.Value {
	switch kind {
	case protoreflect.BytesKind:
		return protoreflect.ValueOfBytes(slices.Clone(v.Bytes()))
	case protoreflect.MessageKind, protoreflect.GroupKind:
		cloned := proto.Clone(v.Message().Interface())
		return protoreflect.ValueOfMessage(cloned.ProtoReflect())
	default:
		return v
	}
}

func isValidProtoMessage(msg proto.Message) bool {
	if msg == nil {
		return false
	}
	rv := reflect.ValueOf(msg)
	if rv.Kind() == reflect.Pointer && rv.IsNil() {
		return false
	}
	ref := msg.ProtoReflect()
	return ref != nil && ref.IsValid()
}

func messageIdentity(m protoreflect.Message) (uintptr, bool) {
	if !m.IsValid() {
		return 0, false
	}
	rv := reflect.ValueOf(m.Interface())
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return 0, false
	}
	return rv.Pointer(), true
}
