package aipproto

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/anypb"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/fields"
	"github.com/AndreiCocan/golang-aip/values"
)

const (
	// ReasonInvalidFieldFormat is the [aipstatus.ErrorInfo] and field-violation reason used when a string fails its annotated format.
	ReasonInvalidFieldFormat = "INVALID_FIELD_FORMAT"
	// ReasonInvalidReferencedType is the [aipstatus.ErrorInfo] and field-violation reason used when an Any payload violates referenced_types.
	ReasonInvalidReferencedType = "INVALID_REFERENCED_TYPE"
)

var (
	// ErrInvalidFieldBehavior reports that a google.api.field_behavior annotation is malformed or invalid for its field.
	ErrInvalidFieldBehavior = errors.New("aipproto: invalid field behavior")
	// ErrInvalidFieldInfo reports that a google.api.field_info annotation is malformed or attached to an incompatible field type.
	ErrInvalidFieldInfo = errors.New("aipproto: invalid field info")
	// ErrInvalidFieldFormat is the internal cause attached to [*aipstatus.Error] when field format validation fails.
	ErrInvalidFieldFormat = errors.New("aipproto: invalid field format")
	// ErrInvalidReferencedType is the internal cause attached to [*aipstatus.Error] when referenced_types validation fails.
	ErrInvalidReferencedType = errors.New("aipproto: invalid referenced type")
)

// FieldFormat identifies the standard string value format declared via google.api.field_info.
type FieldFormat uint8

const (
	// FormatUnspecified indicates no explicit format constraint is declared.
	FormatUnspecified FieldFormat = iota
	// FormatUUID4 indicates an RFC 4122 version 4 UUID string.
	FormatUUID4
	// FormatIPv4 indicates a dotted-quad IPv4 address string.
	FormatIPv4
	// FormatIPv6 indicates an IPv6 address string.
	FormatIPv6
	// FormatIPv4OrIPv6 indicates either an IPv4 or IPv6 address string.
	FormatIPv4OrIPv6
)

// Valid reports whether f is a defined non-unspecified [FieldFormat].
func (f FieldFormat) Valid() bool {
	return f >= FormatUUID4 && f <= FormatIPv4OrIPv6
}

// String returns the canonical uppercase name of f, or "FIELD_FORMAT(n)" for undefined values.
func (f FieldFormat) String() string {
	switch f {
	case FormatUnspecified:
		return "FORMAT_UNSPECIFIED"
	case FormatUUID4:
		return "UUID4"
	case FormatIPv4:
		return "IPV4"
	case FormatIPv6:
		return "IPV6"
	case FormatIPv4OrIPv6:
		return "IPV4_OR_IPV6"
	default:
		return "FIELD_FORMAT(" + strconv.FormatUint(uint64(f), 10) + ")"
	}
}

// FieldInfo holds the validated format and referenced_types metadata extracted
// from a google.api.field_info annotation.
type FieldInfo struct {
	Format          FieldFormat
	ReferencedTypes []string
}

// FieldInfoOptions configures [ValidateFieldFormats] and [NormalizeFieldFormats].
//
// The zero value uses [DefaultErrorDomain], allows decimal leading zeros in IPv4
// octets, parses UUID4 and IPv6 hexadecimal digits case-insensitively, and
// enforces google.api.field_info referenced_types constraints on google.protobuf.Any
// fields. When multiple values are supplied, options merge left to right: boolean
// flags combine with logical OR and non-empty ErrorDomain values validate and
// overwrite earlier values. Invalid ErrorDomain values fail with [ErrInvalidOption].
type FieldInfoOptions struct {
	// ErrorDomain overrides [DefaultErrorDomain] on returned validation errors
	// when non-empty. Must be printable non-whitespace ASCII.
	ErrorDomain string
	// DisallowIPv4LeadingZeros rejects decimal leading zeros in IPv4 octets.
	DisallowIPv4LeadingZeros bool
	// CaseSensitive rejects uppercase hexadecimal digits in UUID4 and IPv6 values.
	CaseSensitive bool
	// SkipReferencedTypesCheck disables checking google.protobuf.Any payloads
	// against google.api.field_info referenced_types constraints.
	SkipReferencedTypesCheck bool
}

type fieldInfoConfig struct {
	domain                   string
	skipReferencedTypesCheck bool
	uuidOpts                 values.UUIDOptions
	ipOpts                   values.IPOptions
}

func buildFieldInfoConfig(opts []FieldInfoOptions) (fieldInfoConfig, error) {
	cfg := fieldInfoConfig{
		domain: DefaultErrorDomain,
	}
	disallowIPv4LeadingZeros := false
	caseSensitive := false
	for _, opt := range opts {
		if opt.ErrorDomain != "" {
			if !isValidErrorDomain(opt.ErrorDomain) {
				return fieldInfoConfig{}, fmt.Errorf("%w: error domain must be non-empty printable non-whitespace ASCII", ErrInvalidOption)
			}
			cfg.domain = opt.ErrorDomain
		}
		if opt.DisallowIPv4LeadingZeros {
			disallowIPv4LeadingZeros = true
		}
		if opt.CaseSensitive {
			caseSensitive = true
		}
		if opt.SkipReferencedTypesCheck {
			cfg.skipReferencedTypesCheck = true
		}
	}
	cfg.uuidOpts = values.UUIDOptions{CaseSensitive: caseSensitive}
	cfg.ipOpts = values.IPOptions{
		CaseSensitive:         caseSensitive,
		AllowIPv4LeadingZeros: !disallowIPv4LeadingZeros,
	}
	return cfg, nil
}

// ExtractFieldBehavior extracts and validates the google.api.field_behavior
// annotation on fd as a [fields.Behavior] bitmask.
//
// Fields without the annotation return ([fields.BehaviorUnspecified], nil).
// Nil descriptors, unspecified or unknown enum values, conflicting flags,
// incompatible field kinds, or IDENTIFIER annotations placed on a non-name
// field or combined with resource_reference wrap [ErrInvalidFieldBehavior].
func ExtractFieldBehavior(fd protoreflect.FieldDescriptor) (fields.Behavior, error) {
	if fd == nil {
		return fields.BehaviorUnspecified, fmt.Errorf("%w: field descriptor must not be nil", ErrInvalidFieldBehavior)
	}
	fdOpts := fd.Options()
	if fdOpts == nil || !proto.HasExtension(fdOpts, annotations.E_FieldBehavior) {
		return fields.BehaviorUnspecified, nil
	}
	raw, ok := proto.GetExtension(fdOpts, annotations.E_FieldBehavior).([]annotations.FieldBehavior)
	if !ok {
		return fields.BehaviorUnspecified, fmt.Errorf("%w: invalid field_behavior extension on %s", ErrInvalidFieldBehavior, fd.FullName())
	}

	var behavior fields.Behavior
	for _, fb := range raw {
		flag, ignore, err := mapProtoFieldBehavior(fb)
		if err != nil {
			return fields.BehaviorUnspecified, fmt.Errorf("%w: field %s: %w", ErrInvalidFieldBehavior, fd.FullName(), err)
		}
		if ignore {
			continue
		}
		behavior |= flag
	}
	if err := behavior.Validate(); err != nil {
		return fields.BehaviorUnspecified, fmt.Errorf("%w: field %s: %w", ErrInvalidFieldBehavior, fd.FullName(), err)
	}
	if behavior.Has(fields.BehaviorUnorderedList) && !fd.IsList() {
		return fields.BehaviorUnspecified, fmt.Errorf("%w: field %s: UNORDERED_LIST requires a repeated field", ErrInvalidFieldBehavior, fd.FullName())
	}
	if behavior.Has(fields.BehaviorIdentifier) {
		if err := validateIdentifierField(fd, fdOpts); err != nil {
			return fields.BehaviorUnspecified, err
		}
	}
	return behavior, nil
}

func validateIdentifierField(fd protoreflect.FieldDescriptor, fdOpts protoreflect.ProtoMessage) error {
	if fd.IsList() || fd.IsMap() || fd.Kind() != protoreflect.StringKind {
		return fmt.Errorf("%w: field %s: IDENTIFIER requires a singular string field", ErrInvalidFieldBehavior, fd.FullName())
	}
	if proto.HasExtension(fdOpts, annotations.E_ResourceReference) {
		return fmt.Errorf("%w: field %s: IDENTIFIER must not be combined with resource_reference", ErrInvalidFieldBehavior, fd.FullName())
	}
	expectedNameField := expectedIdentifierFieldName(fd)
	if string(fd.Name()) != expectedNameField {
		return fmt.Errorf("%w: field %s: IDENTIFIER must be on resource name field %q", ErrInvalidFieldBehavior, fd.FullName(), expectedNameField)
	}
	return nil
}

func expectedIdentifierFieldName(fd protoreflect.FieldDescriptor) string {
	parentMD, ok := fd.Parent().(protoreflect.MessageDescriptor)
	if !ok {
		return defaultResourceNameField
	}
	parentOpts := parentMD.Options()
	if parentOpts == nil || !proto.HasExtension(parentOpts, annotations.E_Resource) {
		return defaultResourceNameField
	}
	rd, ok := proto.GetExtension(parentOpts, annotations.E_Resource).(*annotations.ResourceDescriptor)
	if !ok || rd == nil || rd.GetNameField() == "" {
		return defaultResourceNameField
	}
	return rd.GetNameField()
}

func mapProtoFieldBehavior(fb annotations.FieldBehavior) (fields.Behavior, bool, error) {
	switch fb {
	case annotations.FieldBehavior_OPTIONAL:
		return fields.BehaviorOptional, false, nil
	case annotations.FieldBehavior_REQUIRED:
		return fields.BehaviorRequired, false, nil
	case annotations.FieldBehavior_OUTPUT_ONLY:
		return fields.BehaviorOutputOnly, false, nil
	case annotations.FieldBehavior_INPUT_ONLY:
		return fields.BehaviorInputOnly, false, nil
	case annotations.FieldBehavior_IMMUTABLE:
		return fields.BehaviorImmutable, false, nil
	case annotations.FieldBehavior_UNORDERED_LIST:
		return fields.BehaviorUnorderedList, false, nil
	case annotations.FieldBehavior_IDENTIFIER:
		return fields.BehaviorIdentifier, false, nil
	case annotations.FieldBehavior_NON_EMPTY_DEFAULT:
		return fields.BehaviorUnspecified, true, nil
	case annotations.FieldBehavior_FIELD_BEHAVIOR_UNSPECIFIED:
		return fields.BehaviorUnspecified, false, errors.New("FIELD_BEHAVIOR_UNSPECIFIED must not be used")
	default:
		return fields.BehaviorUnspecified, false, fmt.Errorf("unknown field behavior %d", int32(fb))
	}
}

// ExtractFieldInfo extracts and validates the google.api.field_info annotation
// on fd. It returns (zero, false, nil) when fd has no field_info annotation.
//
// Nil descriptors, unknown formats, formats on non-string fields, or
// referenced_types on non-google.protobuf.Any fields wrap [ErrInvalidFieldInfo].
func ExtractFieldInfo(fd protoreflect.FieldDescriptor) (FieldInfo, bool, error) {
	if fd == nil {
		return FieldInfo{}, false, fmt.Errorf("%w: field descriptor must not be nil", ErrInvalidFieldInfo)
	}
	fdOpts := fd.Options()
	if fdOpts == nil || !proto.HasExtension(fdOpts, annotations.E_FieldInfo) {
		return FieldInfo{}, false, nil
	}
	fi, ok := proto.GetExtension(fdOpts, annotations.E_FieldInfo).(*annotations.FieldInfo)
	if !ok || fi == nil {
		return FieldInfo{}, false, fmt.Errorf("%w: nil field_info extension on %s", ErrInvalidFieldInfo, fd.FullName())
	}

	format, err := mapProtoFieldFormat(fi.GetFormat())
	if err != nil {
		return FieldInfo{}, false, fmt.Errorf("%w: field %s: %w", ErrInvalidFieldInfo, fd.FullName(), err)
	}
	if format != FormatUnspecified && (fd.IsMap() || fd.Kind() != protoreflect.StringKind) {
		return FieldInfo{}, false, fmt.Errorf("%w: field %s: format %s requires string or repeated string", ErrInvalidFieldInfo, fd.FullName(), format)
	}

	rawRefs := fi.GetReferencedTypes()
	var refs []string
	if len(rawRefs) > 0 {
		if fd.IsMap() || fd.Kind() != protoreflect.MessageKind || fd.Message().FullName() != "google.protobuf.Any" {
			return FieldInfo{}, false, fmt.Errorf("%w: field %s: referenced_types requires google.protobuf.Any", ErrInvalidFieldInfo, fd.FullName())
		}
		refs = make([]string, len(rawRefs))
		for i, tr := range rawRefs {
			if tr == nil {
				return FieldInfo{}, false, fmt.Errorf("%w: field %s: referenced_types[%d] is nil", ErrInvalidFieldInfo, fd.FullName(), i)
			}
			name := tr.GetTypeName()
			if !isValidTypeRefName(name) {
				return FieldInfo{}, false, fmt.Errorf("%w: field %s: invalid referenced type %q", ErrInvalidFieldInfo, fd.FullName(), name)
			}
			refs[i] = name
		}
	}

	return FieldInfo{
		Format:          format,
		ReferencedTypes: refs,
	}, true, nil
}

func mapProtoFieldFormat(f annotations.FieldInfo_Format) (FieldFormat, error) {
	switch f {
	case annotations.FieldInfo_FORMAT_UNSPECIFIED:
		return FormatUnspecified, nil
	case annotations.FieldInfo_UUID4:
		return FormatUUID4, nil
	case annotations.FieldInfo_IPV4:
		return FormatIPv4, nil
	case annotations.FieldInfo_IPV6:
		return FormatIPv6, nil
	case annotations.FieldInfo_IPV4_OR_IPV6:
		return FormatIPv4OrIPv6, nil
	default:
		return FormatUnspecified, fmt.Errorf("unknown field format %d", int32(f))
	}
}

func isValidTypeRefName(name string) bool {
	if name == "*" {
		return true
	}
	if name == "" || name[0] == '.' || name[len(name)-1] == '.' {
		return false
	}
	for seg := range strings.SplitSeq(name, ".") {
		if !isProtoIdentifier(seg) {
			return false
		}
	}
	return true
}

func isProtoIdentifier(s string) bool {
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

// ClearOutputOnly recursively clears all fields annotated with OUTPUT_ONLY on
// msg, including inside nested messages, repeated messages, and map message values.
// Returns [ErrInvalidOption] if msg is nil or invalid, or [ErrInvalidFieldBehavior]
// if any traversed field has an invalid behavior annotation.
func ClearOutputOnly(msg proto.Message) error {
	return clearByBehavior(msg, fields.BehaviorOutputOnly)
}

// ClearInputOnly recursively clears all fields annotated with INPUT_ONLY on msg,
// including inside nested messages, repeated messages, and map message values.
// Returns [ErrInvalidOption] if msg is nil or invalid, or [ErrInvalidFieldBehavior]
// if any traversed field has an invalid behavior annotation.
func ClearInputOnly(msg proto.Message) error {
	return clearByBehavior(msg, fields.BehaviorInputOnly)
}

func clearByBehavior(msg proto.Message, target fields.Behavior) error {
	if !isValidProtoMessage(msg) {
		return fmt.Errorf("%w: message must not be nil", ErrInvalidOption)
	}
	visited := make(map[uintptr]struct{}, 4)
	return clearMessageByBehavior(msg.ProtoReflect(), target, visited)
}

func clearMessageByBehavior(m protoreflect.Message, target fields.Behavior, visited map[uintptr]struct{}) error {
	if !m.IsValid() || isWellKnownPackage(m.Descriptor().FullName()) {
		return nil
	}
	ptr, hasPtr := messageIdentity(m)
	if hasPtr {
		if _, seen := visited[ptr]; seen {
			return nil
		}
		visited[ptr] = struct{}{}
		defer delete(visited, ptr)
	}

	fds := m.Descriptor().Fields()
	for i := range fds.Len() {
		fd := fds.Get(i)
		behavior, err := ExtractFieldBehavior(fd)
		if err != nil {
			return err
		}
		if !m.Has(fd) {
			continue
		}
		if behavior.Has(target) {
			m.Clear(fd)
			continue
		}
		if err := clearFieldChildrenByBehavior(m, fd, target, visited); err != nil {
			return err
		}
	}
	return nil
}

func clearFieldChildrenByBehavior(
	m protoreflect.Message,
	fd protoreflect.FieldDescriptor,
	target fields.Behavior,
	visited map[uintptr]struct{},
) error {
	switch {
	case fd.IsList():
		if fd.Kind() != protoreflect.MessageKind && fd.Kind() != protoreflect.GroupKind {
			return nil
		}
		list := m.Mutable(fd).List()
		for i := range list.Len() {
			if err := clearMessageByBehavior(list.Get(i).Message(), target, visited); err != nil {
				return err
			}
		}
	case fd.IsMap():
		valKind := fd.MapValue().Kind()
		if valKind != protoreflect.MessageKind && valKind != protoreflect.GroupKind {
			return nil
		}
		mp := m.Mutable(fd).Map()
		keys := make([]protoreflect.MapKey, 0, mp.Len())
		mp.Range(func(k protoreflect.MapKey, _ protoreflect.Value) bool {
			keys = append(keys, k)
			return true
		})
		for _, k := range keys {
			if err := clearMessageByBehavior(mp.Get(k).Message(), target, visited); err != nil {
				return err
			}
		}
	case fd.Kind() == protoreflect.MessageKind || fd.Kind() == protoreflect.GroupKind:
		return clearMessageByBehavior(m.Mutable(fd).Message(), target, visited)
	}
	return nil
}

func isWellKnownPackage(fullName protoreflect.FullName) bool {
	return strings.HasPrefix(string(fullName), "google.protobuf.")
}

type formatMutation struct {
	msg        protoreflect.Message
	fd         protoreflect.FieldDescriptor
	list       protoreflect.List
	index      int
	normalized string
}

type fieldFormatCollector struct {
	cfg           fieldInfoConfig
	recordMutates bool
	violations    []aipstatus.FieldViolation
	mutations     []formatMutation
	hasFormatErr  bool
	hasRefTypeErr bool
	visited       map[uintptr]struct{}
}

// ValidateFieldFormats recursively validates all google.api.field_info format
// and referenced_types constraints on msg without mutating it.
//
// Unset fields are skipped (including proto3 implicit-presence string fields
// set to the empty string), while explicitly present empty strings (such as
// proto3 optional or oneof strings set to "") and empty elements in repeated
// string fields are rejected. All violations are collected in deterministic
// ascending field-number order into a single [*aipstatus.Error] with code
// [aipstatus.CodeInvalidArgument] and [aipstatus.BadRequest] details wrapping
// [ErrInvalidFieldFormat] and/or [ErrInvalidReferencedType]. Nil or invalid
// messages and invalid options return an error wrapping [ErrInvalidOption].
func ValidateFieldFormats(msg proto.Message, opts ...FieldInfoOptions) error {
	return processFieldFormats(msg, false, opts)
}

// NormalizeFieldFormats recursively validates and normalizes all
// google.api.field_info formatted strings on msg in place (lowercase RFC 4122
// UUID4, condensed IPv4 without leading zeros, and RFC 5952 compressed lowercase
// IPv6) while checking referenced_types constraints.
//
// Field presence handling matches [ValidateFieldFormats]: unset fields are
// skipped, while explicitly present empty strings and empty repeated elements
// are rejected. Validation runs to completion before any write occurs; if any
// violation or descriptor error is detected, msg is left unmodified. Nil or
// invalid messages and invalid options return an error wrapping [ErrInvalidOption].
func NormalizeFieldFormats(msg proto.Message, opts ...FieldInfoOptions) error {
	return processFieldFormats(msg, true, opts)
}

func processFieldFormats(msg proto.Message, normalize bool, opts []FieldInfoOptions) error {
	if !isValidProtoMessage(msg) {
		return fmt.Errorf("%w: message must not be nil", ErrInvalidOption)
	}
	cfg, err := buildFieldInfoConfig(opts)
	if err != nil {
		return err
	}

	col := &fieldFormatCollector{
		cfg:           cfg,
		recordMutates: normalize,
		visited:       make(map[uintptr]struct{}, 4),
	}
	if err := col.visitMessage(msg.ProtoReflect(), ""); err != nil {
		return err
	}
	if len(col.violations) > 0 {
		return col.buildError()
	}
	if normalize {
		for _, mut := range col.mutations {
			if mut.list != nil {
				mut.list.Set(mut.index, protoreflect.ValueOfString(mut.normalized))
			} else {
				mut.msg.Set(mut.fd, protoreflect.ValueOfString(mut.normalized))
			}
		}
	}
	return nil
}

func (c *fieldFormatCollector) visitMessage(m protoreflect.Message, prefix string) error {
	if !m.IsValid() || isWellKnownPackage(m.Descriptor().FullName()) {
		return nil
	}
	ptr, hasPtr := messageIdentity(m)
	if hasPtr {
		if _, seen := c.visited[ptr]; seen {
			return nil
		}
		c.visited[ptr] = struct{}{}
		defer delete(c.visited, ptr)
	}

	fds := m.Descriptor().Fields()
	if isFieldsSortedByNumber(fds) {
		for i := range fds.Len() {
			if err := c.visitField(m, fds.Get(i), prefix); err != nil {
				return err
			}
		}
		return nil
	}
	for _, fd := range sortedFieldsByNumber(fds) {
		if err := c.visitField(m, fd, prefix); err != nil {
			return err
		}
	}
	return nil
}

func (c *fieldFormatCollector) visitField(m protoreflect.Message, fd protoreflect.FieldDescriptor, prefix string) error {
	info, hasInfo, err := ExtractFieldInfo(fd)
	if err != nil {
		return err
	}
	if !m.Has(fd) {
		return nil
	}
	fieldPath := joinFieldPath(prefix, string(fd.Name()))
	if hasInfo {
		c.checkFieldInfo(m, fd, info, fieldPath)
	}
	return c.visitFieldChildren(m, fd, fieldPath)
}

func (c *fieldFormatCollector) checkFieldInfo(
	m protoreflect.Message,
	fd protoreflect.FieldDescriptor,
	info FieldInfo,
	fieldPath string,
) {
	if info.Format != FormatUnspecified {
		c.checkFormatField(m, fd, info.Format, fieldPath)
	}
	if len(info.ReferencedTypes) > 0 && !c.cfg.skipReferencedTypesCheck {
		c.checkReferencedTypesField(m, fd, info.ReferencedTypes, fieldPath)
	}
}

func (c *fieldFormatCollector) checkFormatField(
	m protoreflect.Message,
	fd protoreflect.FieldDescriptor,
	format FieldFormat,
	fieldPath string,
) {
	if fd.IsList() {
		list := m.Get(fd).List()
		var mutList protoreflect.List
		if c.recordMutates {
			mutList = m.Mutable(fd).List()
		}
		for i := range list.Len() {
			raw := list.Get(i).String()
			elemPath := fieldPath + "[" + strconv.Itoa(i) + "]"
			normalized, ok, desc := validateAndNormalizeValue(raw, format, c.cfg)
			if !ok {
				c.addFormatViolation(elemPath, desc)
				continue
			}
			if c.recordMutates && normalized != raw {
				c.mutations = append(c.mutations, formatMutation{
					list:       mutList,
					index:      i,
					normalized: normalized,
				})
			}
		}
		return
	}

	raw := m.Get(fd).String()
	normalized, ok, desc := validateAndNormalizeValue(raw, format, c.cfg)
	if !ok {
		c.addFormatViolation(fieldPath, desc)
		return
	}
	if c.recordMutates && normalized != raw {
		c.mutations = append(c.mutations, formatMutation{
			msg:        m,
			fd:         fd,
			normalized: normalized,
		})
	}
}

func (c *fieldFormatCollector) checkReferencedTypesField(
	m protoreflect.Message,
	fd protoreflect.FieldDescriptor,
	allowed []string,
	fieldPath string,
) {
	pkg := string(fd.ParentFile().Package())
	if fd.IsList() {
		list := m.Get(fd).List()
		for i := range list.Len() {
			elemPath := fieldPath + "[" + strconv.Itoa(i) + "]"
			c.checkAnyMessage(list.Get(i).Message(), pkg, allowed, elemPath)
		}
		return
	}
	c.checkAnyMessage(m.Get(fd).Message(), pkg, allowed, fieldPath)
}

func (c *fieldFormatCollector) checkAnyMessage(
	anyMsg protoreflect.Message,
	pkg string,
	allowed []string,
	fieldPath string,
) {
	typeURL := readAnyTypeURL(anyMsg)
	msgName, ok := extractTypeURLMessageName(typeURL)
	if !ok {
		c.addReferencedTypeViolation(fieldPath, fmt.Sprintf("Field %q contains an invalid or empty Any type URL %q.", fieldPath, typeURL))
		return
	}
	for _, ref := range allowed {
		if ref == "*" {
			return
		}
		if strings.ContainsRune(ref, '.') {
			if msgName == ref || (pkg != "" && msgName == pkg+"."+ref) {
				return
			}
			continue
		}
		qualified := ref
		if pkg != "" {
			qualified = pkg + "." + ref
		}
		if msgName == qualified {
			return
		}
	}
	c.addReferencedTypeViolation(
		fieldPath,
		fmt.Sprintf("Field %q type %q is not among allowed referenced types [%s].", fieldPath, msgName, strings.Join(allowed, ", ")),
	)
}

func readAnyTypeURL(m protoreflect.Message) string {
	if !m.IsValid() {
		return ""
	}
	if a, ok := m.Interface().(*anypb.Any); ok {
		return a.GetTypeUrl()
	}
	fd := m.Descriptor().Fields().ByName("type_url")
	if fd == nil {
		return ""
	}
	return m.Get(fd).String()
}

func (c *fieldFormatCollector) visitFieldChildren(
	m protoreflect.Message,
	fd protoreflect.FieldDescriptor,
	fieldPath string,
) error {
	switch {
	case fd.IsList():
		if fd.Kind() != protoreflect.MessageKind && fd.Kind() != protoreflect.GroupKind {
			return nil
		}
		list := m.Get(fd).List()
		if c.recordMutates {
			list = m.Mutable(fd).List()
		}
		for i := range list.Len() {
			elemPath := fieldPath + "[" + strconv.Itoa(i) + "]"
			if err := c.visitMessage(list.Get(i).Message(), elemPath); err != nil {
				return err
			}
		}
	case fd.IsMap():
		valKind := fd.MapValue().Kind()
		if valKind != protoreflect.MessageKind && valKind != protoreflect.GroupKind {
			return nil
		}
		mp := m.Get(fd).Map()
		if c.recordMutates {
			mp = m.Mutable(fd).Map()
		}
		keys := sortedMapKeys(fd.MapKey().Kind(), mp)
		for _, k := range keys {
			entryPath := fieldPath + "[" + formatMapKey(fd.MapKey().Kind(), k) + "]"
			if err := c.visitMessage(mp.Get(k).Message(), entryPath); err != nil {
				return err
			}
		}
	case fd.Kind() == protoreflect.MessageKind || fd.Kind() == protoreflect.GroupKind:
		sub := m.Get(fd).Message()
		if c.recordMutates {
			sub = m.Mutable(fd).Message()
		}
		return c.visitMessage(sub, fieldPath)
	}
	return nil
}

func (c *fieldFormatCollector) addFormatViolation(fieldPath, desc string) {
	c.hasFormatErr = true
	c.violations = append(c.violations, aipstatus.FieldViolation{
		Field:       fieldPath,
		Description: desc,
		Reason:      ReasonInvalidFieldFormat,
	})
}

func (c *fieldFormatCollector) addReferencedTypeViolation(fieldPath, desc string) {
	c.hasRefTypeErr = true
	c.violations = append(c.violations, aipstatus.FieldViolation{
		Field:       fieldPath,
		Description: desc,
		Reason:      ReasonInvalidReferencedType,
	})
}

func (c *fieldFormatCollector) buildError() error {
	reason := c.violations[0].Reason
	var cause error
	switch {
	case c.hasFormatErr && c.hasRefTypeErr:
		cause = errors.Join(ErrInvalidFieldFormat, ErrInvalidReferencedType)
	case c.hasRefTypeErr:
		cause = ErrInvalidReferencedType
	default:
		cause = ErrInvalidFieldFormat
	}

	msg := c.violations[0].Description
	if len(c.violations) > 1 {
		msg = fmt.Sprintf("%d fields failed format or referenced type validation.", len(c.violations))
	}
	return aipstatus.MustNew(
		aipstatus.CodeInvalidArgument,
		msg,
		aipstatus.ErrorInfo{
			Reason: reason,
			Domain: c.cfg.domain,
		},
		aipstatus.Options{
			Cause: cause,
			Details: []aipstatus.Detail{
				aipstatus.BadRequest{
					FieldViolations: c.violations,
				},
			},
		},
	)
}

func validateAndNormalizeValue(raw string, format FieldFormat, cfg fieldInfoConfig) (string, bool, string) {
	switch format {
	case FormatUUID4:
		u, err := values.ParseUUIDv4(raw, cfg.uuidOpts)
		if err != nil {
			return "", false, fmt.Sprintf("Value %q is not a valid UUID4.", raw)
		}
		return u.String(), true, ""
	case FormatIPv4:
		ip, err := values.ParseIPv4(raw, cfg.ipOpts)
		if err != nil {
			return "", false, fmt.Sprintf("Value %q is not a valid IPv4 address.", raw)
		}
		return ip.String(), true, ""
	case FormatIPv6:
		ip, err := values.ParseIPv6(raw, cfg.ipOpts)
		if err != nil {
			return "", false, fmt.Sprintf("Value %q is not a valid IPv6 address.", raw)
		}
		return ip.String(), true, ""
	case FormatIPv4OrIPv6:
		ip, err := values.ParseIPAddress(raw, cfg.ipOpts)
		if err != nil {
			return "", false, fmt.Sprintf("Value %q is not a valid IPv4 or IPv6 address.", raw)
		}
		return ip.String(), true, ""
	default:
		return raw, true, ""
	}
}

func isFieldsSortedByNumber(fds protoreflect.FieldDescriptors) bool {
	n := fds.Len()
	for i := 1; i < n; i++ {
		if fds.Get(i-1).Number() > fds.Get(i).Number() {
			return false
		}
	}
	return true
}

func sortedFieldsByNumber(fds protoreflect.FieldDescriptors) []protoreflect.FieldDescriptor {
	n := fds.Len()
	out := make([]protoreflect.FieldDescriptor, n)
	for i := range n {
		out[i] = fds.Get(i)
	}
	slices.SortFunc(out, func(a, b protoreflect.FieldDescriptor) int {
		return cmp.Compare(a.Number(), b.Number())
	})
	return out
}

func sortedMapKeys(kind protoreflect.Kind, mp protoreflect.Map) []protoreflect.MapKey {
	keys := make([]protoreflect.MapKey, 0, mp.Len())
	mp.Range(func(k protoreflect.MapKey, _ protoreflect.Value) bool {
		keys = append(keys, k)
		return true
	})
	slices.SortFunc(keys, func(a, b protoreflect.MapKey) int {
		return compareMapKeys(kind, a, b)
	})
	return keys
}

func compareMapKeys(kind protoreflect.Kind, a, b protoreflect.MapKey) int {
	switch kind {
	case protoreflect.StringKind:
		return cmp.Compare(a.String(), b.String())
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind,
		protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		return cmp.Compare(a.Int(), b.Int())
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind,
		protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		return cmp.Compare(a.Uint(), b.Uint())
	case protoreflect.BoolKind:
		ab, bb := a.Bool(), b.Bool()
		switch {
		case ab == bb:
			return 0
		case !ab:
			return -1
		default:
			return 1
		}
	default:
		return cmp.Compare(a.String(), b.String())
	}
}

func formatMapKey(kind protoreflect.Kind, k protoreflect.MapKey) string {
	switch kind {
	case protoreflect.StringKind:
		return k.String()
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind,
		protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		return strconv.FormatInt(k.Int(), 10)
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind,
		protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		return strconv.FormatUint(k.Uint(), 10)
	case protoreflect.BoolKind:
		return strconv.FormatBool(k.Bool())
	default:
		return k.String()
	}
}

func joinFieldPath(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + "." + name
}
