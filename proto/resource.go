package aipproto

import (
	"errors"
	"fmt"
	"iter"
	"maps"
	"slices"

	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/AndreiCocan/golang-aip/resourcename"
)

const defaultResourceNameField = "name"

var (
	// ErrInvalidResource reports that a message or file resource annotation is malformed or violates resource constraints.
	ErrInvalidResource = errors.New("aipproto: invalid resource annotation")
	// ErrDuplicateResourceType reports that the same resource type is defined more than once in a file or [ResourceRegistry].
	ErrDuplicateResourceType = errors.New("aipproto: duplicate resource type")
	// ErrInvalidResourceReference reports that a field's resource_reference annotation is malformed or attached to a non-string field.
	ErrInvalidResourceReference = errors.New("aipproto: invalid resource reference")
)

// ResourceOptions configures [ExtractResource], [ExtractResourceDefinitions],
// [NewResourceRegistry], and [MustNewResourceRegistry].
//
// The zero value compiles patterns with default [resourcename.PatternOptions],
// verifies that annotated messages declare their resource name field as a
// singular string, and requires both singular and plural names. When multiple
// values are supplied, options merge left to right: boolean flags combine with
// logical OR, Pattern fields merge, and non-empty ErrorDomain and Field strings
// validate and overwrite earlier values. Invalid ErrorDomain or Field values
// fail with [ErrInvalidOption].
type ResourceOptions struct {
	// Pattern forwards [resourcename.PatternOptions] to [resourcename.Compile]
	// for every extracted pattern.
	Pattern resourcename.PatternOptions
	// ErrorDomain overrides the error domain on extracted [resourcename.Descriptor]
	// values when non-empty. Must be printable non-whitespace ASCII.
	ErrorDomain string
	// Field attaches a field violation target to extracted [resourcename.Descriptor]
	// values when non-empty. Must be non-blank valid UTF-8.
	Field string
	// SkipNameFieldCheck disables verifying that an annotated resource message
	// declares its configured resource name field (default "name") as a singular string.
	SkipNameFieldCheck bool
	// SkipSingularPluralCheck permits resource annotations that omit singular or
	// plural names. Singleton patterns still require both per [resourcename.NewDescriptor].
	SkipSingularPluralCheck bool
}

type resourceConfig struct {
	patOpts                 resourcename.PatternOptions
	errorDomain             string
	field                   string
	skipNameFieldCheck      bool
	skipSingularPluralCheck bool
}

func mergePatternOptions(dst *resourcename.PatternOptions, src resourcename.PatternOptions) {
	if src.AllowComplexSegments {
		dst.AllowComplexSegments = true
	}
	if src.DisableStrictVariableNames {
		dst.DisableStrictVariableNames = true
	}
	if src.DisableIDValidation {
		dst.DisableIDValidation = true
	}
	if src.AllowTerminalSlash {
		dst.AllowTerminalSlash = true
	}
	if src.IDValidator != nil {
		dst.IDValidator = src.IDValidator
	}
	if len(src.VariableValidators) > 0 {
		if dst.VariableValidators == nil {
			dst.VariableValidators = maps.Clone(src.VariableValidators)
		} else {
			maps.Copy(dst.VariableValidators, src.VariableValidators)
		}
	}
	if len(src.Aliases) > 0 {
		if dst.Aliases == nil {
			dst.Aliases = make(map[string][]string, len(src.Aliases))
		}
		for k, v := range src.Aliases {
			dst.Aliases[k] = slices.Clone(v)
		}
	}
	if src.ErrorDomain != "" {
		dst.ErrorDomain = src.ErrorDomain
	}
	if src.Field != "" {
		dst.Field = src.Field
	}
}

func buildResourceConfig(opts []ResourceOptions) (resourceConfig, error) {
	var cfg resourceConfig
	for _, o := range opts {
		if o.ErrorDomain != "" {
			if !isValidErrorDomain(o.ErrorDomain) {
				return resourceConfig{}, fmt.Errorf("%w: error domain must be non-empty printable non-whitespace ASCII", ErrInvalidOption)
			}
			cfg.errorDomain = o.ErrorDomain
		}
		if o.Field != "" {
			if !isValidFieldOption(o.Field) {
				return resourceConfig{}, fmt.Errorf("%w: field must be non-empty valid UTF-8", ErrInvalidOption)
			}
			cfg.field = o.Field
		}
		if o.SkipNameFieldCheck {
			cfg.skipNameFieldCheck = true
		}
		if o.SkipSingularPluralCheck {
			cfg.skipSingularPluralCheck = true
		}
		if len(opts) == 1 {
			cfg.patOpts = o.Pattern
		} else {
			mergePatternOptions(&cfg.patOpts, o.Pattern)
		}
	}
	return cfg, nil
}

// ExtractResource extracts and validates the google.api.resource annotation on md.
// It returns (nil, false, nil) when md has no resource annotation.
//
// By default, md must declare its resource name field (default "name") as a
// singular string and specify both singular and plural names. Nil descriptors or
// invalid annotations return an error wrapping [ErrInvalidResource]; invalid
// options return an error wrapping [ErrInvalidOption].
func ExtractResource(md protoreflect.MessageDescriptor, opts ...ResourceOptions) (*resourcename.Descriptor, bool, error) {
	if md == nil {
		return nil, false, fmt.Errorf("%w: message descriptor must not be nil", ErrInvalidResource)
	}
	cfg, err := buildResourceConfig(opts)
	if err != nil {
		return nil, false, err
	}
	return extractResourceWithConfig(md, cfg)
}

func extractResourceWithConfig(md protoreflect.MessageDescriptor, cfg resourceConfig) (*resourcename.Descriptor, bool, error) {
	mdOpts := md.Options()
	if mdOpts == nil || !proto.HasExtension(mdOpts, annotations.E_Resource) {
		return nil, false, nil
	}
	rd, ok := proto.GetExtension(mdOpts, annotations.E_Resource).(*annotations.ResourceDescriptor)
	if !ok || rd == nil {
		return nil, false, fmt.Errorf("%w: nil resource annotation on %s", ErrInvalidResource, md.FullName())
	}

	if !cfg.skipNameFieldCheck {
		if err := validateResourceNameField(md, rd.GetNameField()); err != nil {
			return nil, false, err
		}
	}

	desc, err := buildResourceDescriptor(rd, cfg)
	if err != nil {
		return nil, false, fmt.Errorf("message %s: %w", md.FullName(), err)
	}
	return desc, true, nil
}

func validateResourceNameField(md protoreflect.MessageDescriptor, customNameField string) error {
	nameField := customNameField
	if nameField == "" {
		nameField = defaultResourceNameField
	}
	fd := md.Fields().ByName(protoreflect.Name(nameField))
	if fd == nil {
		return fmt.Errorf("%w: message %s missing resource name field %q", ErrInvalidResource, md.FullName(), nameField)
	}
	if fd.Kind() != protoreflect.StringKind || fd.IsList() || fd.IsMap() {
		return fmt.Errorf("%w: message %s name field %q must be a singular string", ErrInvalidResource, md.FullName(), nameField)
	}
	return nil
}

func buildResourceDescriptor(rd *annotations.ResourceDescriptor, cfg resourceConfig) (*resourcename.Descriptor, error) {
	rt, err := resourcename.ParseResourceType(rd.GetType())
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidResource, err)
	}
	if !cfg.skipSingularPluralCheck {
		if rd.GetSingular() == "" || rd.GetPlural() == "" {
			return nil, fmt.Errorf("%w: resource %s must specify both singular and plural", ErrInvalidResource, rt)
		}
	}

	rawPatterns := rd.GetPattern()
	if len(rawPatterns) == 0 {
		return nil, fmt.Errorf("%w: resource %s must specify at least one pattern", ErrInvalidResource, rt)
	}
	patterns := make([]*resourcename.Pattern, len(rawPatterns))
	for i, raw := range rawPatterns {
		p, patErr := resourcename.Compile(raw, cfg.patOpts)
		if patErr != nil {
			return nil, fmt.Errorf("%w: resource %s pattern %q: %w", ErrInvalidResource, rt, raw, patErr)
		}
		patterns[i] = p
	}

	descCfg := resourcename.DescriptorConfig{
		Type:        rt,
		Patterns:    patterns,
		Singular:    rd.GetSingular(),
		Plural:      rd.GetPlural(),
		NameField:   rd.GetNameField(),
		ErrorDomain: cfg.errorDomain,
		Field:       cfg.field,
	}

	desc, err := resourcename.NewDescriptor(descCfg)
	if err != nil {
		return nil, fmt.Errorf("%w: resource %s: %w", ErrInvalidResource, rt, err)
	}
	return desc, nil
}

// ExtractResourceDefinitions extracts and validates all file-level
// google.api.resource_definition annotations on fd in declaration order.
// It returns (nil, nil) when fd defines no resource definitions.
//
// Nil descriptors or invalid annotations wrap [ErrInvalidResource], invalid
// options wrap [ErrInvalidOption], and duplicate resource types within fd wrap
// [ErrDuplicateResourceType].
func ExtractResourceDefinitions(fd protoreflect.FileDescriptor, opts ...ResourceOptions) ([]*resourcename.Descriptor, error) {
	if fd == nil {
		return nil, fmt.Errorf("%w: file descriptor must not be nil", ErrInvalidResource)
	}
	cfg, err := buildResourceConfig(opts)
	if err != nil {
		return nil, err
	}
	return extractResourceDefinitionsWithConfig(fd, cfg)
}

func extractResourceDefinitionsWithConfig(fd protoreflect.FileDescriptor, cfg resourceConfig) ([]*resourcename.Descriptor, error) {
	fdOpts := fd.Options()
	if fdOpts == nil || !proto.HasExtension(fdOpts, annotations.E_ResourceDefinition) {
		return nil, nil
	}
	rds, ok := proto.GetExtension(fdOpts, annotations.E_ResourceDefinition).([]*annotations.ResourceDescriptor)
	if !ok {
		return nil, fmt.Errorf("%w: invalid resource_definition annotation on %s", ErrInvalidResource, fd.Path())
	}
	if len(rds) == 0 {
		return nil, nil
	}

	out := make([]*resourcename.Descriptor, 0, len(rds))
	seen := make(map[resourcename.ResourceType]struct{}, len(rds))

	for i, rd := range rds {
		if rd == nil {
			return nil, fmt.Errorf("%w: file %s resource_definition at index %d is nil", ErrInvalidResource, fd.Path(), i)
		}
		desc, err := buildResourceDescriptor(rd, cfg)
		if err != nil {
			return nil, fmt.Errorf("file %s: %w", fd.Path(), err)
		}
		if _, dup := seen[desc.Type()]; dup {
			return nil, fmt.Errorf("%w: %s", ErrDuplicateResourceType, desc.Type())
		}
		seen[desc.Type()] = struct{}{}
		out = append(out, desc)
	}
	return out, nil
}

// ExtractResourceReference extracts and validates the google.api.resource_reference
// annotation on fd. It returns (zero, false, nil) when fd has no resource_reference
// annotation.
//
// Nil descriptors, non-string fields, and invalid references return an error
// wrapping [ErrInvalidResourceReference].
func ExtractResourceReference(fd protoreflect.FieldDescriptor) (resourcename.Reference, bool, error) {
	if fd == nil {
		return resourcename.Reference{}, false, fmt.Errorf("%w: field descriptor must not be nil", ErrInvalidResourceReference)
	}
	fdOpts := fd.Options()
	if fdOpts == nil || !proto.HasExtension(fdOpts, annotations.E_ResourceReference) {
		return resourcename.Reference{}, false, nil
	}
	if fd.Kind() != protoreflect.StringKind || fd.IsMap() {
		return resourcename.Reference{}, false, fmt.Errorf("%w: field %s must be string or repeated string", ErrInvalidResourceReference, fd.FullName())
	}
	rr, ok := proto.GetExtension(fdOpts, annotations.E_ResourceReference).(*annotations.ResourceReference)
	if !ok || rr == nil {
		return resourcename.Reference{}, false, fmt.Errorf("%w: nil resource_reference annotation on %s", ErrInvalidResourceReference, fd.FullName())
	}
	ref, err := resourcename.NewReference(rr.GetType(), rr.GetChildType())
	if err != nil {
		return resourcename.Reference{}, false, fmt.Errorf("%w: field %s: %w", ErrInvalidResourceReference, fd.FullName(), err)
	}
	return ref, true, nil
}

// IsDeclarativeFriendly reports whether md carries a google.api.resource
// annotation whose style list includes DECLARATIVE_FRIENDLY.
func IsDeclarativeFriendly(md protoreflect.MessageDescriptor) bool {
	if md == nil {
		return false
	}
	mdOpts := md.Options()
	if mdOpts == nil || !proto.HasExtension(mdOpts, annotations.E_Resource) {
		return false
	}
	rd, ok := proto.GetExtension(mdOpts, annotations.E_Resource).(*annotations.ResourceDescriptor)
	if !ok || rd == nil {
		return false
	}
	return slices.Contains(rd.GetStyle(), annotations.ResourceDescriptor_DECLARATIVE_FRIENDLY)
}

// ResourceRegistry is an immutable index of extracted [resourcename.Descriptor]
// values keyed by [resourcename.ResourceType] in deterministic discovery order.
//
// ResourceRegistry is safe for concurrent read access, and all read methods
// handle a nil receiver safely.
type ResourceRegistry struct {
	ordered []*resourcename.Descriptor
	byType  map[resourcename.ResourceType]*resourcename.Descriptor
}

// NewResourceRegistry scans files, their transitive imports, file-level
// resource_definition annotations, and all top-level and nested message resource
// annotations to build an immutable [ResourceRegistry].
//
// Invalid options wrap [ErrInvalidOption], nil file entries or invalid
// annotations wrap [ErrInvalidResource], and colliding resource types wrap
// [ErrDuplicateResourceType].
func NewResourceRegistry(files []protoreflect.FileDescriptor, opts ...ResourceOptions) (*ResourceRegistry, error) {
	cfg, err := buildResourceConfig(opts)
	if err != nil {
		return nil, err
	}
	reg := &ResourceRegistry{
		byType: make(map[resourcename.ResourceType]*resourcename.Descriptor),
	}
	visited := make(map[protoreflect.FileDescriptor]struct{}, len(files))

	for i, fd := range files {
		if fd == nil {
			return nil, fmt.Errorf("%w: file descriptor at index %d must not be nil", ErrInvalidResource, i)
		}
		if err := reg.addFile(fd, visited, cfg); err != nil {
			return nil, err
		}
	}
	return reg, nil
}

// MustNewResourceRegistry calls [NewResourceRegistry] and panics on error.
func MustNewResourceRegistry(files []protoreflect.FileDescriptor, opts ...ResourceOptions) *ResourceRegistry {
	reg, err := NewResourceRegistry(files, opts...)
	if err != nil {
		panic(err)
	}
	return reg
}

func (r *ResourceRegistry) addFile(
	fd protoreflect.FileDescriptor,
	visited map[protoreflect.FileDescriptor]struct{},
	cfg resourceConfig,
) error {
	if _, ok := visited[fd]; ok {
		return nil
	}
	visited[fd] = struct{}{}

	imports := fd.Imports()
	for i := range imports.Len() {
		imp := imports.Get(i).FileDescriptor
		if imp == nil {
			continue
		}
		if err := r.addFile(imp, visited, cfg); err != nil {
			return err
		}
	}

	defs, err := extractResourceDefinitionsWithConfig(fd, cfg)
	if err != nil {
		return err
	}
	for _, desc := range defs {
		if err := r.register(desc); err != nil {
			return err
		}
	}

	return r.addMessages(fd.Messages(), cfg)
}

func (r *ResourceRegistry) addMessages(msgs protoreflect.MessageDescriptors, cfg resourceConfig) error {
	for i := range msgs.Len() {
		md := msgs.Get(i)
		if md.IsMapEntry() {
			continue
		}
		desc, ok, err := extractResourceWithConfig(md, cfg)
		if err != nil {
			return err
		}
		if ok {
			if err := r.register(desc); err != nil {
				return err
			}
		}
		if err := r.addMessages(md.Messages(), cfg); err != nil {
			return err
		}
	}
	return nil
}

func (r *ResourceRegistry) register(desc *resourcename.Descriptor) error {
	rt := desc.Type()
	if _, dup := r.byType[rt]; dup {
		return fmt.Errorf("%w: %s", ErrDuplicateResourceType, rt)
	}
	r.byType[rt] = desc
	r.ordered = append(r.ordered, desc)
	return nil
}

// Lookup returns the registered [resourcename.Descriptor] for rt and true,
// or (nil, false) if r is nil or rt is not registered.
func (r *ResourceRegistry) Lookup(rt resourcename.ResourceType) (*resourcename.Descriptor, bool) {
	if r == nil {
		return nil, false
	}
	desc, ok := r.byType[rt]
	return desc, ok
}

// ResolveReference resolves ref into its candidate patterns using r's descriptors.
func (r *ResourceRegistry) ResolveReference(ref resourcename.Reference) ([]*resourcename.Pattern, error) {
	return ref.Resolve(r.Lookup)
}

// Descriptors returns an iterator over all registered descriptors in deterministic order.
func (r *ResourceRegistry) Descriptors() iter.Seq[*resourcename.Descriptor] {
	return func(yield func(*resourcename.Descriptor) bool) {
		if r == nil {
			return
		}
		for _, desc := range r.ordered {
			if !yield(desc) {
				return
			}
		}
	}
}

// Len returns the number of descriptors registered in r, or 0 if r is nil.
func (r *ResourceRegistry) Len() int {
	if r == nil {
		return 0
	}
	return len(r.ordered)
}
