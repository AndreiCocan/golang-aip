package resourcename

import (
	"errors"
	"fmt"
	"strings"
)

const (
	// AnyResourceType is the wildcard resource type reference matching any resource type.
	AnyResourceType = "*"

	maxServiceNameLength = 253
	maxDNSLabelLength    = 63
)

var (
	// ErrInvalidResourceType reports that a resource type string or component is invalid.
	ErrInvalidResourceType = errors.New("resourcename: invalid resource type")

	// ErrInvalidReference reports that a resource reference is invalid or cannot be resolved.
	ErrInvalidReference = errors.New("resourcename: invalid resource reference")

	// ErrDescriptorNotFound reports that no [Descriptor] was found for a referenced [ResourceType].
	ErrDescriptorNotFound = errors.New("resourcename: resource descriptor not found")
)

// ResourceType identifies a resource type in "{service}/{type}" format.
// The zero value represents an unset resource type; [ResourceType.IsZero] reports true for it.
// ResourceType values are immutable and safe for concurrent use.
type ResourceType struct {
	service  string
	typeName string
}

// ParseResourceType parses raw in "{service}/{type}" format into a validated [ResourceType].
// The service must be a lowercase DNS name with at least two labels and a TLD containing a letter;
// the type must be an ASCII UpperCamelCase identifier. Invalid inputs wrap [ErrInvalidResourceType].
func ParseResourceType(raw string) (ResourceType, error) {
	service, typeName, ok := strings.Cut(raw, "/")
	if !ok || strings.ContainsRune(typeName, '/') {
		return ResourceType{}, fmt.Errorf("%w: must have format {service}/{type}", ErrInvalidResourceType)
	}
	return NewResourceType(service, typeName)
}

// MustParseResourceType calls [ParseResourceType] and panics with the returned error on failure.
func MustParseResourceType(raw string) ResourceType {
	rt, err := ParseResourceType(raw)
	if err != nil {
		panic(err)
	}
	return rt
}

// NewResourceType constructs a validated [ResourceType] from service and typeName.
// Invalid inputs return a plain error wrapping [ErrInvalidResourceType].
func NewResourceType(service, typeName string) (ResourceType, error) {
	if !isValidServiceName(service) {
		return ResourceType{}, fmt.Errorf("%w: invalid service name %q", ErrInvalidResourceType, service)
	}
	if !isValidTypeName(typeName) {
		return ResourceType{}, fmt.Errorf("%w: invalid type name %q", ErrInvalidResourceType, typeName)
	}
	return ResourceType{
		service:  service,
		typeName: typeName,
	}, nil
}

// MustNewResourceType calls [NewResourceType] and panics with the returned error on failure.
func MustNewResourceType(service, typeName string) ResourceType {
	rt, err := NewResourceType(service, typeName)
	if err != nil {
		panic(err)
	}
	return rt
}

// Service returns the lowercase DNS service name, or "" for the zero value.
func (t ResourceType) Service() string {
	return t.service
}

// Type returns the UpperCamelCase type name, or "" for the zero value.
func (t ResourceType) Type() string {
	return t.typeName
}

// String returns the canonical "{service}/{type}" representation, or "" for the zero value.
func (t ResourceType) String() string {
	if t.IsZero() {
		return ""
	}
	return t.service + "/" + t.typeName
}

// IsZero reports whether t is the zero [ResourceType].
func (t ResourceType) IsZero() bool {
	return t.service == "" && t.typeName == ""
}

// MarshalText implements [encoding.TextMarshaler], encoding t as "{service}/{type}" or empty bytes for the zero value.
func (t ResourceType) MarshalText() ([]byte, error) {
	if t.IsZero() {
		return []byte(""), nil
	}
	return []byte(t.String()), nil
}

// UnmarshalText implements [encoding.TextUnmarshaler], decoding "{service}/{type}" or empty text into the zero value.
// Nil receivers and invalid inputs return a plain error wrapping [ErrInvalidResourceType].
func (t *ResourceType) UnmarshalText(text []byte) error {
	if t == nil {
		return fmt.Errorf("%w: nil receiver", ErrInvalidResourceType)
	}
	if len(text) == 0 {
		*t = ResourceType{}
		return nil
	}
	parsed, err := ParseResourceType(string(text))
	if err != nil {
		return err
	}
	*t = parsed
	return nil
}

type referenceKind uint8

const (
	referenceKindZero referenceKind = iota
	referenceKindAny
	referenceKindType
	referenceKindChildType
)

// Reference represents a resource reference pointing to a concrete [ResourceType],
// the parent of a child [ResourceType], or any resource type ([AnyResourceType]).
// Reference values are immutable and safe for concurrent use.
type Reference struct {
	kind         referenceKind
	resourceType ResourceType
}

// NewReference constructs a [Reference] from mutually exclusive typeRef and childTypeRef strings.
// Exactly one of typeRef or childTypeRef must be non-empty. Setting typeRef to [AnyResourceType] ("*")
// produces a wildcard reference; setting childTypeRef to "*" is rejected.
// Invalid inputs return a plain error wrapping [ErrInvalidReference].
func NewReference(typeRef, childTypeRef string) (Reference, error) {
	if typeRef != "" && childTypeRef != "" {
		return Reference{}, fmt.Errorf("%w: type and child_type are mutually exclusive", ErrInvalidReference)
	}
	if typeRef == "" && childTypeRef == "" {
		return Reference{}, fmt.Errorf("%w: either type or child_type must be specified", ErrInvalidReference)
	}
	if typeRef != "" {
		if typeRef == AnyResourceType {
			return AnyReference(), nil
		}
		rt, err := ParseResourceType(typeRef)
		if err != nil {
			return Reference{}, fmt.Errorf("%w: %w", ErrInvalidReference, err)
		}
		return Reference{
			kind:         referenceKindType,
			resourceType: rt,
		}, nil
	}
	rt, err := ParseResourceType(childTypeRef)
	if err != nil {
		return Reference{}, fmt.Errorf("%w: %w", ErrInvalidReference, err)
	}
	return Reference{
		kind:         referenceKindChildType,
		resourceType: rt,
	}, nil
}

// MustNewReference calls [NewReference] and panics with the returned error on failure.
func MustNewReference(typeRef, childTypeRef string) Reference {
	ref, err := NewReference(typeRef, childTypeRef)
	if err != nil {
		panic(err)
	}
	return ref
}

// TypeReference returns a [Reference] targeting rt, or the zero [Reference] if rt is zero.
func TypeReference(rt ResourceType) Reference {
	if rt.IsZero() {
		return Reference{}
	}
	return Reference{
		kind:         referenceKindType,
		resourceType: rt,
	}
}

// ChildTypeReference returns a [Reference] targeting the parent of child type rt,
// or the zero [Reference] if rt is zero.
func ChildTypeReference(rt ResourceType) Reference {
	if rt.IsZero() {
		return Reference{}
	}
	return Reference{
		kind:         referenceKindChildType,
		resourceType: rt,
	}
}

// AnyReference returns a wildcard [Reference] matching any resource type.
func AnyReference() Reference {
	return Reference{kind: referenceKindAny}
}

// IsZero reports whether r is the zero [Reference].
func (r Reference) IsZero() bool {
	return r.kind == referenceKindZero
}

// IsAny reports whether r matches any resource type.
func (r Reference) IsAny() bool {
	return r.kind == referenceKindAny
}

// IsType reports whether r targets a concrete [ResourceType].
func (r Reference) IsType() bool {
	return r.kind == referenceKindType
}

// IsChildType reports whether r targets the parent of a child [ResourceType].
func (r Reference) IsChildType() bool {
	return r.kind == referenceKindChildType
}

// Type returns the referenced [ResourceType] when [Reference.IsType] is true, or the zero value otherwise.
func (r Reference) Type() ResourceType {
	if r.kind != referenceKindType {
		return ResourceType{}
	}
	return r.resourceType
}

// ChildType returns the referenced child [ResourceType] when [Reference.IsChildType] is true, or the zero value otherwise.
func (r Reference) ChildType() ResourceType {
	if r.kind != referenceKindChildType {
		return ResourceType{}
	}
	return r.resourceType
}

// String returns a human-readable representation of r ("*", "{service}/{type}", "child_type:{service}/{type}", or "").
func (r Reference) String() string {
	switch r.kind {
	case referenceKindAny:
		return AnyResourceType
	case referenceKindType:
		return r.resourceType.String()
	case referenceKindChildType:
		return "child_type:" + r.resourceType.String()
	case referenceKindZero:
		return ""
	default:
		return ""
	}
}

// Resolve resolves r into a defensive copy of its candidate [Pattern] slice using lookup.
// Wildcard references return (nil, nil). Child-type references return the descriptor's parent
// patterns (or (nil, nil) if the child is top-level). Zero references fail with [ErrInvalidReference];
// missing or nil descriptors fail with [ErrDescriptorNotFound].
func (r Reference) Resolve(lookup func(ResourceType) (*Descriptor, bool)) ([]*Pattern, error) {
	switch r.kind {
	case referenceKindZero:
		return nil, fmt.Errorf("%w: cannot resolve zero reference", ErrInvalidReference)
	case referenceKindAny:
		return nil, nil
	case referenceKindType:
		if lookup == nil {
			return nil, fmt.Errorf("%w: %s", ErrDescriptorNotFound, r.resourceType)
		}
		desc, ok := lookup(r.resourceType)
		if !ok || desc == nil {
			return nil, fmt.Errorf("%w: %s", ErrDescriptorNotFound, r.resourceType)
		}
		out := make([]*Pattern, len(desc.patterns))
		copy(out, desc.patterns)
		return out, nil
	case referenceKindChildType:
		if lookup == nil {
			return nil, fmt.Errorf("%w: %s", ErrDescriptorNotFound, r.resourceType)
		}
		desc, ok := lookup(r.resourceType)
		if !ok || desc == nil {
			return nil, fmt.Errorf("%w: %s", ErrDescriptorNotFound, r.resourceType)
		}
		if len(desc.parentPatterns) == 0 {
			return nil, nil
		}
		out := make([]*Pattern, len(desc.parentPatterns))
		copy(out, desc.parentPatterns)
		return out, nil
	default:
		return nil, fmt.Errorf("%w: unknown reference kind", ErrInvalidReference)
	}
}

func isValidServiceName(s string) bool {
	if len(s) < 3 || len(s) > maxServiceNameLength {
		return false
	}

	labelCount := 0
	lastLabelHasLetter := false
	start := 0

	for i := 0; i <= len(s); i++ {
		if i < len(s) && s[i] != '.' {
			continue
		}
		label := s[start:i]
		hasLetter, ok := isValidDNSLabel(label)
		if !ok {
			return false
		}
		lastLabelHasLetter = hasLetter
		labelCount++
		start = i + 1
	}

	return labelCount >= 2 && lastLabelHasLetter
}

func isValidDNSLabel(label string) (bool, bool) {
	if len(label) == 0 || len(label) > maxDNSLabelLength {
		return false, false
	}
	if !isLowerAlnumASCII(label[0]) || !isLowerAlnumASCII(label[len(label)-1]) {
		return false, false
	}
	hasLetter := false
	for i := range len(label) {
		b := label[i]
		if isLowerASCII(b) {
			hasLetter = true
			continue
		}
		if !isDigitASCII(b) && b != '-' {
			return false, false
		}
	}
	return hasLetter, true
}

func isLowerAlnumASCII(b byte) bool {
	return isLowerASCII(b) || isDigitASCII(b)
}

func isValidTypeName(s string) bool {
	if s == "" || !isUpperASCII(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		b := s[i]
		if !isLowerASCII(b) && !isUpperASCII(b) && !isDigitASCII(b) {
			return false
		}
	}
	return true
}

func isValidLowerCamelASCII(s string) bool {
	if s == "" || !isLowerASCII(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		b := s[i]
		if !isLowerASCII(b) && !isUpperASCII(b) && !isDigitASCII(b) {
			return false
		}
	}
	return true
}

func isValidSnakeCaseASCII(s string) bool {
	if s == "" || !isLowerASCII(s[0]) || !isLowerAlnumASCII(s[len(s)-1]) {
		return false
	}
	prevUnderscore := false
	for i := 1; i < len(s); i++ {
		b := s[i]
		if b == '_' {
			if prevUnderscore {
				return false
			}
			prevUnderscore = true
			continue
		}
		prevUnderscore = false
		if !isLowerAlnumASCII(b) {
			return false
		}
	}
	return true
}
