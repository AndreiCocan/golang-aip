package fields

import (
	"cmp"
	"fmt"
	"iter"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

// UpdateMode classifies how an [UpdatePlan] should apply changes to a resource.
type UpdateMode uint8

const (
	// UpdateModeNoOp indicates an explicit empty mask requiring no resource mutation.
	UpdateModeNoOp UpdateMode = iota
	// UpdateModePartial indicates a selective update of explicit field paths.
	UpdateModePartial
	// UpdateModeFullReplace indicates a full resource replacement requested via "*".
	UpdateModeFullReplace
	// UpdateModeOmitted indicates an omitted mask applying populated fields.
	UpdateModeOmitted
	// UpdateModeCreate indicates an allow-missing upsert creating a new resource.
	UpdateModeCreate
)

// String returns the canonical uppercase name of m, or "UPDATE_MODE(n)" for undefined values.
func (m UpdateMode) String() string {
	switch m {
	case UpdateModeNoOp:
		return "NO_OP"
	case UpdateModePartial:
		return "PARTIAL"
	case UpdateModeFullReplace:
		return "FULL_REPLACE"
	case UpdateModeOmitted:
		return "OMITTED"
	case UpdateModeCreate:
		return "CREATE"
	default:
		return "UPDATE_MODE(" + strconv.FormatUint(uint64(m), 10) + ")"
	}
}

// Entry pairs a resolved field mask [Path] with its corresponding [Field] in a [Schema].
type Entry struct {
	path  Path
	field *Field
}

// Path returns the resolved [Path] for e.
func (e Entry) Path() Path {
	return e.path
}

// Field returns the target [Field] in the [Schema] for e.
func (e Entry) Field() *Field {
	return e.field
}

// String returns the canonical string form of e's path.
func (e Entry) String() string {
	return e.path.String()
}

// UpdateOptions configures [Schema.ResolveUpdate], [Schema.VerifyImmutable],
// and [UpdatePlan.VerifyImmutable].
//
// The zero value permits top-level wildcard masks, enforces immutable field checks
// when Changed is provided, disables map key and collection wildcard extensions,
// uses [DefaultErrorDomain], and attaches no single-field violation override.
// When multiple structs are supplied, values merge left to right: boolean flags
// combine with logical OR, non-nil callbacks overwrite earlier callbacks, and
// non-empty ErrorDomain and Field strings validate and overwrite earlier values.
// Blank or invalid UTF-8 Field values or invalid ASCII ErrorDomain values fail
// with [ErrInvalidOption].
type UpdateOptions struct {
	// AllowMissingCreate ignores the update mask and builds an upsert creation plan
	// including writable, immutable, and identifier fields while stripping output-only and etag fields.
	AllowMissingCreate bool
	// DisableWildcard rejects top-level wildcard ("*") update masks with [ErrWildcardNotAllowed].
	DisableWildcard bool
	// SkipImmutableCheck skips immutable-field modification checks while continuing to exclude
	// immutable fields from writable update entries.
	SkipImmutableCheck bool
	// AllowMapKeys enables traversing into map entries by key.
	AllowMapKeys bool
	// AllowCollectionWildcards enables mid-path wildcard ("*") segments on repeated and map fields.
	AllowCollectionWildcards bool
	// Populated reports whether each field path is populated on the incoming resource when resolving [Omitted].
	Populated func(path string) bool
	// Changed reports whether an immutable field path differs from the existing resource.
	Changed func(path string) bool
	// Truthy reports whether a field path holds a non-empty value for required-field verification.
	Truthy func(path string) bool
	// ErrorDomain overrides [DefaultErrorDomain] on validation errors when non-empty.
	ErrorDomain string
	// Field attaches an [aipstatus.BadRequest] violation targeting Field on path validation errors when non-empty.
	Field string
}

// ReadOptions configures [Schema.ResolveRead].
//
// The zero value treats omitted and empty masks as all readable fields, rejects
// unknown paths and top-level wildcards, disables map key and collection wildcard
// extensions, uses [DefaultErrorDomain], and attaches no single-field violation.
// Multiple structs merge left to right: boolean flags combine with logical OR,
// and non-empty ErrorDomain and Field strings validate and overwrite earlier values.
type ReadOptions struct {
	// IgnoreUnknownPaths ignores paths targeting unknown fields instead of returning [ErrUnknownField].
	IgnoreUnknownPaths bool
	// AllowWildcard permits top-level wildcard ("*") read masks.
	AllowWildcard bool
	// DisableEmptyMaskAsAll resolves an explicitly empty mask ([Empty]) to an empty [ReadPlan]
	// instead of returning all readable fields.
	DisableEmptyMaskAsAll bool
	// AllowMapKeys enables traversing into map entries by key.
	AllowMapKeys bool
	// AllowCollectionWildcards enables mid-path wildcard ("*") segments on repeated and map fields.
	AllowCollectionWildcards bool
	// ErrorDomain overrides [DefaultErrorDomain] on validation errors when non-empty.
	ErrorDomain string
	// Field attaches an [aipstatus.BadRequest] violation targeting Field on validation errors when non-empty.
	Field string
}

// CreateOptions configures [Schema.ResolveCreate], [Schema.VerifyRequired],
// [UpdatePlan.VerifyRequired], and [CreatePlan.VerifyRequired].
//
// The zero value skips immediate required-field verification during [Schema.ResolveCreate]
// and uses [DefaultErrorDomain]. Multiple structs merge left to right: non-nil
// Truthy overwrites earlier callbacks and non-empty ErrorDomain validates and
// overwrites earlier values.
type CreateOptions struct {
	// Truthy reports whether a field path holds a non-empty value for required-field verification.
	Truthy func(path string) bool
	// ErrorDomain overrides [DefaultErrorDomain] on validation errors when non-empty.
	ErrorDomain string
}

// UpdatePlan is an immutable execution plan produced by [Schema.ResolveUpdate].
// All read methods are safe to call on a nil receiver, and plans are safe for concurrent reads.
type UpdatePlan struct {
	schema                *Schema
	mode                  UpdateMode
	populatedFiltered     bool
	entries               []Entry
	maskPaths             []Path
	ignoredPaths          []Path
	ignoredFields         []*Field
	immutableFields       []*Field
	requiredFields        []*Field
	withoutImmutableCheck bool
	errCfg                errorConfig
}

// ReadPlan is an immutable projection plan produced by [Schema.ResolveRead],
// [ViewRegistry.ResolveView], or [ViewRegistry.Resolve].
// All read methods are safe to call on a nil receiver, and plans are safe for concurrent reads.
type ReadPlan struct {
	schema        *Schema
	view          View
	isAll         bool
	entries       []Entry
	ignoredPaths  []Path
	ignoredFields []*Field
}

// CreatePlan is an immutable resource creation plan produced by [Schema.ResolveCreate].
// All read methods are safe to call on a nil receiver, and plans are safe for concurrent reads.
type CreatePlan struct {
	schema         *Schema
	entries        []Entry
	ignoredFields  []*Field
	requiredFields []*Field
	errCfg         errorConfig
}

type updateConfig struct {
	errCfg                   errorConfig
	allowMissingCreate       bool
	disableWildcard          bool
	skipImmutableCheck       bool
	allowMapKeys             bool
	allowCollectionWildcards bool
	populatedFn              func(path string) bool
	changedFn                func(path string) bool
	truthyFn                 func(path string) bool
}

type readConfig struct {
	errCfg                   errorConfig
	ignoreUnknownPaths       bool
	allowWildcard            bool
	disableEmptyMaskAsAll    bool
	allowMapKeys             bool
	allowCollectionWildcards bool
}

type createConfig struct {
	errCfg   errorConfig
	truthyFn func(path string) bool
}

func applyUpdateOptions(cfg *updateConfig, o UpdateOptions) error {
	if o.AllowMissingCreate {
		cfg.allowMissingCreate = true
	}
	if o.DisableWildcard {
		cfg.disableWildcard = true
	}
	if o.SkipImmutableCheck {
		cfg.skipImmutableCheck = true
	}
	if o.AllowMapKeys {
		cfg.allowMapKeys = true
	}
	if o.AllowCollectionWildcards {
		cfg.allowCollectionWildcards = true
	}
	if o.Populated != nil {
		cfg.populatedFn = o.Populated
	}
	if o.Changed != nil {
		cfg.changedFn = o.Changed
	}
	if o.Truthy != nil {
		cfg.truthyFn = o.Truthy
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

func buildUpdateConfig(opts []UpdateOptions, baseErr errorConfig, baseSkip bool) (updateConfig, error) {
	cfg := updateConfig{
		errCfg:             baseErr,
		skipImmutableCheck: baseSkip,
	}
	if len(opts) == 0 {
		return cfg, nil
	}
	if len(opts) == 1 {
		if err := applyUpdateOptions(&cfg, opts[0]); err != nil {
			return updateConfig{}, err
		}
		return cfg, nil
	}
	for _, o := range opts {
		if err := applyUpdateOptions(&cfg, o); err != nil {
			return updateConfig{}, err
		}
	}
	return cfg, nil
}

func applyReadOptions(cfg *readConfig, o ReadOptions) error {
	if o.IgnoreUnknownPaths {
		cfg.ignoreUnknownPaths = true
	}
	if o.AllowWildcard {
		cfg.allowWildcard = true
	}
	if o.DisableEmptyMaskAsAll {
		cfg.disableEmptyMaskAsAll = true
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

func buildReadConfig(opts []ReadOptions, baseErr errorConfig) (readConfig, error) {
	cfg := readConfig{errCfg: baseErr}
	if len(opts) == 0 {
		return cfg, nil
	}
	if len(opts) == 1 {
		if err := applyReadOptions(&cfg, opts[0]); err != nil {
			return readConfig{}, err
		}
		return cfg, nil
	}
	for _, o := range opts {
		if err := applyReadOptions(&cfg, o); err != nil {
			return readConfig{}, err
		}
	}
	return cfg, nil
}

func applyCreateOptions(cfg *createConfig, o CreateOptions) error {
	if o.Truthy != nil {
		cfg.truthyFn = o.Truthy
	}
	if o.ErrorDomain != "" {
		if err := applyDomainOption(&cfg.errCfg, o.ErrorDomain); err != nil {
			return err
		}
	}
	return nil
}

func buildCreateConfig(opts []CreateOptions, baseErr errorConfig) (createConfig, error) {
	cfg := createConfig{errCfg: baseErr}
	if len(opts) == 0 {
		return cfg, nil
	}
	if len(opts) == 1 {
		if err := applyCreateOptions(&cfg, opts[0]); err != nil {
			return createConfig{}, err
		}
		return cfg, nil
	}
	for _, o := range opts {
		if err := applyCreateOptions(&cfg, o); err != nil {
			return createConfig{}, err
		}
	}
	return cfg, nil
}

// ResolveUpdate validates mask against s and builds an immutable [UpdatePlan].
//
// Every mask path is validated before redundant descendants are subsumed, and parent
// composite fields containing non-writable children are expanded into their writable
// sub-paths. Output-only and etag fields are ignored; immutable and identifier fields
// are excluded from writable entries and checked when [UpdateOptions.Changed] is
// provided without [UpdateOptions.SkipImmutableCheck]. When [UpdateOptions.AllowMissingCreate]
// is set, mask is ignored and writable, immutable, and identifier fields are included
// while stripping output-only and etag fields.
//
// Returns an error wrapping [ErrInvalidSchema] if s is nil, [ErrInvalidOption] for
// invalid options, or an [*aipstatus.Error] with [aipstatus.CodeInvalidArgument] on
// path, immutability, or required-field violations.
func (s *Schema) ResolveUpdate(mask Mask, opts ...UpdateOptions) (*UpdatePlan, error) {
	if s == nil {
		return nil, fmt.Errorf("%w: schema must not be nil", ErrInvalidSchema)
	}
	cfg, err := buildUpdateConfig(opts, errorConfig{}, false)
	if err != nil {
		return nil, err
	}

	if cfg.allowMissingCreate {
		return resolveUpdateCreate(s, cfg)
	}
	if mask.IsEmpty() {
		return &UpdatePlan{
			schema:                s,
			mode:                  UpdateModeNoOp,
			withoutImmutableCheck: cfg.skipImmutableCheck,
			errCfg:                cfg.errCfg,
		}, nil
	}
	if mask.IsWildcard() {
		return resolveUpdateFullReplace(s, cfg)
	}
	if mask.IsOmitted() {
		return resolveUpdateOmitted(s, cfg)
	}
	return resolveUpdatePartial(s, mask, cfg)
}

func resolveUpdateCreate(schema *Schema, cfg updateConfig) (*UpdatePlan, error) {
	var entries []Entry
	var ignoredFields []*Field
	collectUpsertEntries(schema.roots, &entries, &ignoredFields)

	required := collectSchemaRequired(schema, false)
	plan := &UpdatePlan{
		schema:                schema,
		mode:                  UpdateModeCreate,
		entries:               entries,
		ignoredFields:         ignoredFields,
		requiredFields:        required,
		withoutImmutableCheck: cfg.skipImmutableCheck,
		errCfg:                cfg.errCfg,
	}

	if cfg.truthyFn != nil {
		if err := verifySchemaRequired(schema.roots, cfg.truthyFn, false, cfg.errCfg); err != nil {
			return nil, err
		}
	}
	return plan, nil
}

func resolveUpdateFullReplace(schema *Schema, cfg updateConfig) (*UpdatePlan, error) {
	if cfg.disableWildcard {
		return nil, cfg.errCfg.newError(
			ReasonWildcardNotAllowed,
			ErrWildcardNotAllowed,
			"Wildcard '*' update mask is not allowed.",
			nil,
		)
	}
	var entries []Entry
	var ignoredFields []*Field
	collectUpdateWritableEntries(schema.roots, &entries, &ignoredFields)

	immutables := collectSchemaImmutables(schema)
	required := collectSchemaRequired(schema, true)

	if cfg.changedFn != nil && !cfg.skipImmutableCheck {
		if err := checkImmutables(immutables, cfg.changedFn, cfg.errCfg); err != nil {
			return nil, err
		}
	}
	if cfg.truthyFn != nil {
		if err := verifySchemaRequired(schema.roots, cfg.truthyFn, true, cfg.errCfg); err != nil {
			return nil, err
		}
	}

	return &UpdatePlan{
		schema:                schema,
		mode:                  UpdateModeFullReplace,
		entries:               entries,
		ignoredFields:         ignoredFields,
		immutableFields:       immutables,
		requiredFields:        required,
		withoutImmutableCheck: cfg.skipImmutableCheck,
		errCfg:                cfg.errCfg,
	}, nil
}

func resolveUpdateOmitted(schema *Schema, cfg updateConfig) (*UpdatePlan, error) {
	var entries []Entry
	var ignoredFields []*Field
	var immutables []*Field
	var required []*Field

	if cfg.populatedFn == nil {
		collectUpdateWritableEntries(schema.roots, &entries, &ignoredFields)
		immutables = collectSchemaImmutables(schema)
		required = collectSchemaRequired(schema, true)
	} else {
		collectPopulatedUpdateEntries(schema.roots, cfg.populatedFn, &entries, &ignoredFields, &immutables)
		required = collectRequiredCoveredByEntries(schema, entries, true)
	}

	if cfg.changedFn != nil && !cfg.skipImmutableCheck {
		if err := checkImmutables(immutables, cfg.changedFn, cfg.errCfg); err != nil {
			return nil, err
		}
	}
	if err := verifyOmittedRequired(schema, entries, cfg); err != nil {
		return nil, err
	}

	return &UpdatePlan{
		schema:                schema,
		mode:                  UpdateModeOmitted,
		populatedFiltered:     cfg.populatedFn != nil,
		entries:               entries,
		ignoredFields:         ignoredFields,
		immutableFields:       immutables,
		requiredFields:        required,
		withoutImmutableCheck: cfg.skipImmutableCheck,
		errCfg:                cfg.errCfg,
	}, nil
}

type validatedMaskPath struct {
	path            Path
	field           *Field
	outputOnlyAnc   bool
	immutableAnc    *Field
	isOutputOrETag  bool
	isImmutableOrID bool
	targetsElement  bool
}

func resolveUpdatePartial(schema *Schema, mask Mask, cfg updateConfig) (*UpdatePlan, error) {
	validated := make([]validatedMaskPath, 0, len(mask.paths))
	for _, p := range mask.paths {
		vp, err := validatePathAgainstSchema(schema, p, cfg.allowMapKeys, cfg.allowCollectionWildcards, cfg.errCfg)
		if err != nil {
			return nil, err
		}
		validated = append(validated, vp)
	}

	var entries []Entry
	var ignoredPaths []Path
	var ignoredFields []*Field
	ignoredFieldSet := make(map[*Field]struct{})
	immutableSet := make(map[*Field]struct{})

	addIgnoredField := func(f *Field) {
		if _, exists := ignoredFieldSet[f]; !exists {
			ignoredFieldSet[f] = struct{}{}
			ignoredFields = append(ignoredFields, f)
		}
	}

	for _, vp := range validated {
		if vp.isOutputOrETag || vp.outputOnlyAnc {
			ignoredPaths = append(ignoredPaths, vp.path)
			addIgnoredField(vp.field)
			continue
		}
		if vp.isImmutableOrID || vp.immutableAnc != nil {
			ignoredPaths = append(ignoredPaths, vp.path)
			addIgnoredField(vp.field)
			if vp.isImmutableOrID {
				immutableSet[vp.field] = struct{}{}
			} else {
				immutableSet[vp.immutableAnc] = struct{}{}
			}
			continue
		}
		expandWriteEntry(vp.path, vp.field, vp.targetsElement, &entries, addIgnoredField, immutableSet)
	}

	entries = deduplicateAndSubsumeEntries(entries)
	immutables := orderFieldsBySchema(schema, immutableSet)
	required := collectRequiredCoveredByEntries(schema, entries, true)
	maskPaths := make([]Path, len(validated))
	for i, vp := range validated {
		maskPaths[i] = vp.path
	}

	if cfg.changedFn != nil && !cfg.skipImmutableCheck {
		if err := checkImmutables(immutables, cfg.changedFn, cfg.errCfg); err != nil {
			return nil, err
		}
	}
	if cfg.truthyFn != nil {
		if err := verifyEntriesRequired(schema.roots, entries, maskPaths, cfg.truthyFn, cfg.errCfg); err != nil {
			return nil, err
		}
	}

	return &UpdatePlan{
		schema:                schema,
		mode:                  UpdateModePartial,
		entries:               entries,
		maskPaths:             maskPaths,
		ignoredPaths:          ignoredPaths,
		ignoredFields:         ignoredFields,
		immutableFields:       immutables,
		requiredFields:        required,
		withoutImmutableCheck: cfg.skipImmutableCheck,
		errCfg:                cfg.errCfg,
	}, nil
}

// ResolveRead validates mask against s and builds an immutable [ReadPlan].
//
// Omitted masks and (by default) empty masks return all readable fields in s.
// Input-only fields are always stripped, and parent messages containing input-only
// children are expanded into their readable subfields. Top-level wildcards are
// rejected unless [ReadOptions.AllowWildcard] is true, and unknown fields are
// rejected unless [ReadOptions.IgnoreUnknownPaths] is true.
//
// Returns an error wrapping [ErrInvalidSchema] if s is nil, [ErrInvalidOption] for
// invalid options, or an [*aipstatus.Error] with [aipstatus.CodeInvalidArgument] on
// validation failures.
func (s *Schema) ResolveRead(mask Mask, opts ...ReadOptions) (*ReadPlan, error) {
	if s == nil {
		return nil, fmt.Errorf("%w: schema must not be nil", ErrInvalidSchema)
	}
	cfg, err := buildReadConfig(opts, errorConfig{})
	if err != nil {
		return nil, err
	}
	return resolveReadWithConfig(s, mask, cfg)
}

func resolveReadWithConfig(schema *Schema, mask Mask, cfg readConfig) (*ReadPlan, error) {
	if mask.IsOmitted() {
		return buildAllReadablePlan(schema, ViewUnspecified), nil
	}
	if mask.IsEmpty() {
		if cfg.disableEmptyMaskAsAll {
			return &ReadPlan{schema: schema}, nil
		}
		return buildAllReadablePlan(schema, ViewUnspecified), nil
	}
	if mask.IsWildcard() {
		if !cfg.allowWildcard {
			return nil, cfg.errCfg.newError(
				ReasonWildcardNotAllowed,
				ErrWildcardNotAllowed,
				"Wildcard '*' is not allowed in read masks.",
				nil,
			)
		}
		return buildAllReadablePlan(schema, ViewUnspecified), nil
	}

	var entries []Entry
	var ignoredPaths []Path
	var ignoredFields []*Field
	ignoredFieldSet := make(map[*Field]struct{})
	addIgnoredField := func(f *Field) {
		if _, exists := ignoredFieldSet[f]; !exists {
			ignoredFieldSet[f] = struct{}{}
			ignoredFields = append(ignoredFields, f)
		}
	}

	validated := make([]validatedMaskPath, 0, len(mask.paths))
	for _, p := range mask.paths {
		vp, unknown, err := validateReadPathAgainstSchema(schema, p, cfg)
		if err != nil {
			return nil, err
		}
		if unknown {
			ignoredPaths = append(ignoredPaths, p)
			continue
		}
		validated = append(validated, vp)
	}

	for _, vp := range validated {
		if hasInputOnlyOnPath(schema, vp.path) {
			ignoredPaths = append(ignoredPaths, vp.path)
			addIgnoredField(vp.field)
			continue
		}
		expandReadEntry(vp.path, vp.field, vp.targetsElement, &entries, addIgnoredField)
	}

	entries = deduplicateAndSubsumeEntries(entries)
	return &ReadPlan{
		schema:        schema,
		isAll:         coversAllReadable(schema.roots, entries),
		entries:       entries,
		ignoredPaths:  ignoredPaths,
		ignoredFields: ignoredFields,
	}, nil
}

// ResolveCreate builds an immutable [CreatePlan] for s, excluding output-only,
// identifier, and etag fields while including writable and immutable fields.
// When [CreateOptions.Truthy] is provided, all required fields are verified using
// independent nested-message semantics.
//
// Returns an error wrapping [ErrInvalidSchema] if s is nil, [ErrInvalidOption] for
// invalid options, or an [*aipstatus.Error] with [aipstatus.CodeInvalidArgument] and
// [aipstatus.BadRequest] details when required fields are missing.
func (s *Schema) ResolveCreate(opts ...CreateOptions) (*CreatePlan, error) {
	if s == nil {
		return nil, fmt.Errorf("%w: schema must not be nil", ErrInvalidSchema)
	}
	cfg, err := buildCreateConfig(opts, errorConfig{})
	if err != nil {
		return nil, err
	}

	var entries []Entry
	var ignoredFields []*Field
	collectCreateWritableEntries(s.roots, &entries, &ignoredFields)
	required := collectSchemaRequired(s, false)

	if cfg.truthyFn != nil {
		if err := verifySchemaRequired(s.roots, cfg.truthyFn, false, cfg.errCfg); err != nil {
			return nil, err
		}
	}

	return &CreatePlan{
		schema:         s,
		entries:        entries,
		ignoredFields:  ignoredFields,
		requiredFields: required,
		errCfg:         cfg.errCfg,
	}, nil
}

// VerifyImmutable checks every non-output-only immutable and identifier field in s
// in deterministic schema order using changed, collecting all modified fields into a
// single [*aipstatus.Error] with [aipstatus.BadRequest] details wrapping [ErrImmutableField].
//
// When [UpdateOptions.SkipImmutableCheck] is true, VerifyImmutable returns nil without
// invoking changed. Returns [ErrInvalidSchema] if s is nil or [ErrInvalidOption] for
// invalid options or if changed is nil without [UpdateOptions.SkipImmutableCheck].
func (s *Schema) VerifyImmutable(changed func(path string) bool, opts ...UpdateOptions) error {
	if s == nil {
		return fmt.Errorf("%w: schema must not be nil", ErrInvalidSchema)
	}
	cfg, err := buildUpdateConfig(opts, errorConfig{}, false)
	if err != nil {
		return err
	}
	if cfg.skipImmutableCheck {
		return nil
	}
	if changed == nil {
		return fmt.Errorf("%w: changed function must not be nil", ErrInvalidOption)
	}
	immutables := collectSchemaImmutables(s)
	return checkImmutables(immutables, changed, cfg.errCfg)
}

// VerifyRequired checks every writable required field in s in deterministic schema
// order using truthy with independent nested-message semantics (required children of an
// optional parent message are enforced only when the parent message is truthy).
// All missing fields are collected into a single [*aipstatus.Error] with [aipstatus.BadRequest]
// details wrapping [ErrRequiredFieldMissing].
//
// Returns [ErrInvalidSchema] if s is nil or [ErrInvalidOption] for invalid options or
// if truthy is nil.
func (s *Schema) VerifyRequired(truthy func(path string) bool, opts ...CreateOptions) error {
	if s == nil {
		return fmt.Errorf("%w: schema must not be nil", ErrInvalidSchema)
	}
	cfg, err := buildCreateConfig(opts, errorConfig{})
	if err != nil {
		return err
	}
	if truthy == nil {
		return fmt.Errorf("%w: truthy function must not be nil", ErrInvalidOption)
	}
	return verifySchemaRequired(s.roots, truthy, false, cfg.errCfg)
}

func validatePathAgainstSchema(
	schema *Schema,
	p Path,
	allowMapKeys bool,
	allowCollectionWildcards bool,
	errCfg errorConfig,
) (validatedMaskPath, error) {
	vp, _, err := validatePathCore(schema, p, allowMapKeys, allowCollectionWildcards, false, errCfg)
	return vp, err
}

func validateReadPathAgainstSchema(
	schema *Schema,
	p Path,
	cfg readConfig,
) (validatedMaskPath, bool, error) {
	return validatePathCore(schema, p, cfg.allowMapKeys, cfg.allowCollectionWildcards, cfg.ignoreUnknownPaths, cfg.errCfg)
}

func validatePathCore(
	schema *Schema,
	p Path,
	allowMapKeys bool,
	allowCollectionWildcards bool,
	ignoreUnknown bool,
	errCfg errorConfig,
) (validatedMaskPath, bool, error) {
	first, _ := p.Segment(0)
	if first.kind != SegmentField {
		return validatedMaskPath{}, false, errCfg.newError(
			ReasonInvalidSyntax,
			ErrInvalidSyntax,
			fmt.Sprintf("Invalid top-level segment %q in path %q.", first.String(), p.String()),
			map[string]string{"path": p.String()},
		)
	}
	cur, ok := schema.lookupRoot(first.value)
	if !ok {
		if ignoreUnknown {
			return validatedMaskPath{}, true, nil
		}
		return validatedMaskPath{}, false, unknownFieldError(errCfg, p.String(), first.value)
	}

	var outputOnlyAnc bool
	var immutableAnc *Field
	var targetsElement bool
	canonicalized := first.value != cur.name
	hasDynamicSeg := false

	n := p.Len()
	for i := 1; i < n; i++ {
		if cur.IsOutputOnly() || cur.IsETag() {
			outputOnlyAnc = true
		} else if immutableAnc == nil && isCheckableImmutable(cur) {
			immutableAnc = cur
		}
		if cur.kind == KindRepeated || cur.kind == KindMap {
			hasDynamicSeg = true
		}

		seg, _ := p.Segment(i)
		res, err := stepPathSegment(cur, p, i, seg, allowMapKeys, allowCollectionWildcards, ignoreUnknown, errCfg)
		if err != nil {
			return validatedMaskPath{}, false, err
		}
		if res.unknown {
			return validatedMaskPath{}, true, nil
		}
		if res.canonicalized {
			canonicalized = true
		}
		cur = res.field
		i = res.nextIdx
		targetsElement = res.targetsElement
	}

	resolvedPath := p
	if canonicalized {
		if !hasDynamicSeg {
			resolvedPath = cur.parsedPath
		} else if rebuilt, ok := canonicalizePathAgainstSchema(schema, p); ok {
			resolvedPath = rebuilt
		}
	}

	return validatedMaskPath{
		path:            resolvedPath,
		field:           cur,
		outputOnlyAnc:   outputOnlyAnc,
		immutableAnc:    immutableAnc,
		isOutputOrETag:  cur.IsOutputOnly() || cur.IsETag(),
		isImmutableOrID: isCheckableImmutable(cur),
		targetsElement:  targetsElement,
	}, false, nil
}

type pathStepResult struct {
	field          *Field
	nextIdx        int
	targetsElement bool
	unknown        bool
	canonicalized  bool
}

func stepPathSegment(
	cur *Field,
	p Path,
	i int,
	seg Segment,
	allowMapKeys bool,
	allowCollectionWildcards bool,
	ignoreUnknown bool,
	errCfg errorConfig,
) (pathStepResult, error) {
	switch cur.kind {
	case KindScalar:
		return stepScalarSegment(p, seg, allowMapKeys, allowCollectionWildcards, ignoreUnknown, errCfg)
	case KindMessage:
		return stepMessageSegment(cur, p, i, seg, allowMapKeys, allowCollectionWildcards, ignoreUnknown, errCfg)
	case KindRepeated:
		return stepRepeatedSegment(cur, p, i, seg, allowCollectionWildcards, ignoreUnknown, errCfg)
	case KindMap:
		return stepMapSegment(cur, p, i, seg, allowMapKeys, allowCollectionWildcards, ignoreUnknown, errCfg)
	default:
		return pathStepResult{}, unknownFieldError(errCfg, p.String(), seg.String())
	}
}

func stepScalarSegment(
	p Path,
	seg Segment,
	allowMapKeys bool,
	allowCollectionWildcards bool,
	ignoreUnknown bool,
	errCfg errorConfig,
) (pathStepResult, error) {
	if seg.kind == SegmentWildcard {
		if !allowCollectionWildcards {
			return pathStepResult{}, errCfg.newError(ReasonWildcardNotAllowed, ErrWildcardNotAllowed, fmt.Sprintf("Wildcard is not allowed in path %q.", p.String()), map[string]string{"path": p.String()})
		}
		return pathStepResult{}, errCfg.newError(ReasonWildcardNotAllowed, ErrWildcardNotAllowed, fmt.Sprintf("Cannot apply wildcard to scalar field in path %q.", p.String()), map[string]string{"path": p.String()})
	}
	if seg.kind == SegmentMapKey && !allowMapKeys {
		return pathStepResult{}, errCfg.newError(ReasonMapKeyNotAllowed, ErrMapKeyNotAllowed, fmt.Sprintf("Map key traversal is not allowed in path %q.", p.String()), map[string]string{"path": p.String()})
	}
	if ignoreUnknown {
		return pathStepResult{unknown: true}, nil
	}
	return pathStepResult{}, unknownFieldError(errCfg, p.String(), seg.String())
}

func stepMessageSegment(
	cur *Field,
	p Path,
	i int,
	seg Segment,
	allowMapKeys bool,
	allowCollectionWildcards bool,
	ignoreUnknown bool,
	errCfg errorConfig,
) (pathStepResult, error) {
	if seg.kind == SegmentWildcard {
		if !allowCollectionWildcards {
			return pathStepResult{}, errCfg.newError(ReasonWildcardNotAllowed, ErrWildcardNotAllowed, fmt.Sprintf("Wildcard is not allowed in path %q.", p.String()), map[string]string{"path": p.String()})
		}
		return pathStepResult{}, errCfg.newError(ReasonWildcardNotAllowed, ErrWildcardNotAllowed, fmt.Sprintf("Cannot apply wildcard to message field %q in path %q.", cur.path, p.String()), map[string]string{"path": p.String()})
	}
	if seg.kind == SegmentMapKey {
		if !allowMapKeys {
			return pathStepResult{}, errCfg.newError(ReasonMapKeyNotAllowed, ErrMapKeyNotAllowed, fmt.Sprintf("Map key traversal is not allowed in path %q.", p.String()), map[string]string{"path": p.String()})
		}
		if ignoreUnknown {
			return pathStepResult{unknown: true}, nil
		}
		return pathStepResult{}, unknownFieldError(errCfg, p.String(), seg.String())
	}
	next, ok := cur.Child(seg.value)
	if !ok {
		if ignoreUnknown {
			return pathStepResult{unknown: true}, nil
		}
		return pathStepResult{}, unknownFieldError(errCfg, p.String(), seg.value)
	}
	return pathStepResult{field: next, nextIdx: i, canonicalized: seg.value != next.name}, nil
}

func stepRepeatedSegment(
	cur *Field,
	p Path,
	i int,
	seg Segment,
	allowCollectionWildcards bool,
	ignoreUnknown bool,
	errCfg errorConfig,
) (pathStepResult, error) {
	if seg.kind == SegmentMapKey && isAllASCIIDigits(seg.value) {
		return pathStepResult{}, errCfg.newError(
			ReasonRepeatedIndexNotAllowed,
			ErrRepeatedIndexNotAllowed,
			fmt.Sprintf("Repeated field %q cannot be indexed by %q in path %q.", cur.path, seg.value, p.String()),
			map[string]string{"path": p.String(), "field": cur.path},
		)
	}
	if seg.kind != SegmentWildcard {
		return pathStepResult{}, errCfg.newError(
			ReasonNonTerminalRepeated,
			ErrNonTerminalRepeated,
			fmt.Sprintf("Cannot traverse past repeated field %q in path %q.", cur.path, p.String()),
			map[string]string{"path": p.String(), "field": cur.path},
		)
	}
	if !allowCollectionWildcards {
		return pathStepResult{}, errCfg.newError(
			ReasonWildcardNotAllowed,
			ErrWildcardNotAllowed,
			fmt.Sprintf("Collection wildcard is not allowed on repeated field %q in path %q.", cur.path, p.String()),
			map[string]string{"path": p.String(), "field": cur.path},
		)
	}
	return stepCollectionElementChild(cur, p, i, ignoreUnknown, errCfg)
}

func stepCollectionElementChild(
	cur *Field,
	p Path,
	i int,
	ignoreUnknown bool,
	errCfg errorConfig,
) (pathStepResult, error) {
	if i == p.Len()-1 {
		return pathStepResult{field: cur, nextIdx: i, targetsElement: true}, nil
	}
	nextSeg, _ := p.Segment(i + 1)
	if nextSeg.kind == SegmentWildcard {
		return pathStepResult{}, errCfg.newError(ReasonWildcardNotAllowed, ErrWildcardNotAllowed, fmt.Sprintf("Nested wildcard is not allowed in path %q.", p.String()), map[string]string{"path": p.String()})
	}
	if nextSeg.kind != SegmentField {
		if ignoreUnknown {
			return pathStepResult{unknown: true}, nil
		}
		return pathStepResult{}, unknownFieldError(errCfg, p.String(), nextSeg.String())
	}
	next, ok := cur.Child(nextSeg.value)
	if !ok {
		if ignoreUnknown {
			return pathStepResult{unknown: true}, nil
		}
		return pathStepResult{}, unknownFieldError(errCfg, p.String(), nextSeg.value)
	}
	return pathStepResult{field: next, nextIdx: i + 1, canonicalized: nextSeg.value != next.name}, nil
}

func stepMapSegment(
	cur *Field,
	p Path,
	i int,
	seg Segment,
	allowMapKeys bool,
	allowCollectionWildcards bool,
	ignoreUnknown bool,
	errCfg errorConfig,
) (pathStepResult, error) {
	if seg.kind == SegmentWildcard {
		if !allowCollectionWildcards {
			return pathStepResult{}, errCfg.newError(
				ReasonWildcardNotAllowed,
				ErrWildcardNotAllowed,
				fmt.Sprintf("Collection wildcard is not allowed on map field %q in path %q.", cur.path, p.String()),
				map[string]string{"path": p.String(), "field": cur.path},
			)
		}
	} else if !allowMapKeys {
		return pathStepResult{}, errCfg.newError(
			ReasonMapKeyNotAllowed,
			ErrMapKeyNotAllowed,
			fmt.Sprintf("Map key traversal is not allowed on map field %q in path %q.", cur.path, p.String()),
			map[string]string{"path": p.String(), "field": cur.path},
		)
	}

	return stepCollectionElementChild(cur, p, i, ignoreUnknown, errCfg)
}

func unknownFieldError(errCfg errorConfig, path, segment string) error {
	return errCfg.newError(
		ReasonUnknownField,
		ErrUnknownField,
		fmt.Sprintf("Unknown field %q in path %q.", segment, path),
		map[string]string{"path": path, "field": segment},
	)
}

func isCheckableImmutable(f *Field) bool {
	return (f.IsImmutable() || f.IsIdentifier()) && !f.IsOutputOnly()
}

func isExpandableComposite(f *Field, targetsElement bool) bool {
	if len(f.children) == 0 {
		return false
	}
	return f.kind == KindMessage || targetsElement
}

func expandWriteEntry(
	p Path,
	f *Field,
	targetsElement bool,
	entries *[]Entry,
	addIgnored func(*Field),
	immutableSet map[*Field]struct{},
) {
	if isExpandableComposite(f, targetsElement) && f.hasNonWritableOnUpdate {
		for _, c := range f.children {
			cp := p.appendChildSegment(Segment{kind: SegmentField, value: c.name})
			if c.IsOutputOnly() || c.IsETag() {
				addIgnored(c)
				continue
			}
			if isCheckableImmutable(c) {
				immutableSet[c] = struct{}{}
				addIgnored(c)
				continue
			}
			expandWriteEntry(cp, c, false, entries, addIgnored, immutableSet)
		}
		return
	}
	*entries = append(*entries, Entry{path: p, field: f})
}

func expandReadEntry(p Path, f *Field, targetsElement bool, entries *[]Entry, addIgnored func(*Field)) {
	if isExpandableComposite(f, targetsElement) && f.hasInputOnlyDescendant {
		for _, c := range f.children {
			if c.IsInputOnly() {
				addIgnored(c)
				continue
			}
			cp := p.appendChildSegment(Segment{kind: SegmentField, value: c.name})
			expandReadEntry(cp, c, false, entries, addIgnored)
		}
		return
	}
	*entries = append(*entries, Entry{path: p, field: f})
}

func hasInputOnlyOnPath(schema *Schema, p Path) bool {
	first, _ := p.Segment(0)
	cur, ok := schema.lookupRoot(first.value)
	if !ok {
		return false
	}
	if cur.IsInputOnly() {
		return true
	}
	n := p.Len()
	for i := 1; i < n; i++ {
		seg, _ := p.Segment(i)
		switch cur.kind {
		case KindMessage:
			next, ok := cur.Child(seg.value)
			if !ok {
				return false
			}
			cur = next
		case KindRepeated, KindMap:
			if i == n-1 {
				return cur.IsInputOnly()
			}
			i++
			nextSeg, _ := p.Segment(i)
			next, ok := cur.Child(nextSeg.value)
			if !ok {
				return false
			}
			cur = next
		default:
			return false
		}
		if cur.IsInputOnly() {
			return true
		}
	}
	return false
}

type indexedEntry struct {
	entry Entry
	idx   int
}

func deduplicateAndSubsumeEntries(entries []Entry) []Entry {
	if len(entries) <= 1 {
		return entries
	}
	indexed := make([]indexedEntry, len(entries))
	for i, e := range entries {
		indexed[i] = indexedEntry{entry: e, idx: i}
	}
	slices.SortFunc(indexed, func(a, b indexedEntry) int {
		if c := comparePaths(a.entry.path, b.entry.path); c != 0 {
			return c
		}
		return cmp.Compare(a.idx, b.idx)
	})

	kept := indexed[:0]
	for _, item := range indexed {
		if len(kept) > 0 && kept[len(kept)-1].entry.path.Covers(item.entry.path) {
			continue
		}
		kept = append(kept, item)
	}

	slices.SortFunc(kept, func(a, b indexedEntry) int {
		return cmp.Compare(a.idx, b.idx)
	})

	out := make([]Entry, len(kept))
	for i, item := range kept {
		out[i] = item.entry
	}
	return out
}

func collectUpdateWritableEntries(fields []*Field, entries *[]Entry, ignored *[]*Field) {
	for _, f := range fields {
		if f.IsOutputOnly() || f.IsETag() {
			*ignored = append(*ignored, f)
			continue
		}
		if isCheckableImmutable(f) {
			*ignored = append(*ignored, f)
			continue
		}
		if f.kind == KindMessage && len(f.children) > 0 && f.hasNonWritableOnUpdate {
			collectUpdateWritableEntries(f.children, entries, ignored)
			continue
		}
		*entries = append(*entries, Entry{path: f.parsedPath, field: f})
	}
}

func collectCreateWritableEntries(fields []*Field, entries *[]Entry, ignored *[]*Field) {
	for _, f := range fields {
		if f.IsOutputOnly() || f.IsIdentifier() || f.IsETag() {
			*ignored = append(*ignored, f)
			continue
		}
		if f.kind == KindMessage && len(f.children) > 0 && f.hasNonWritableOnCreate {
			collectCreateWritableEntries(f.children, entries, ignored)
			continue
		}
		*entries = append(*entries, Entry{path: f.parsedPath, field: f})
	}
}

func collectUpsertEntries(fields []*Field, entries *[]Entry, ignored *[]*Field) {
	for _, f := range fields {
		if f.IsOutputOnly() || f.IsETag() {
			*ignored = append(*ignored, f)
			continue
		}
		if f.kind == KindMessage && len(f.children) > 0 && f.hasNonWritableOnUpsert {
			collectUpsertEntries(f.children, entries, ignored)
			continue
		}
		*entries = append(*entries, Entry{path: f.parsedPath, field: f})
	}
}

func collectPopulatedUpdateEntries(
	fields []*Field,
	populated func(string) bool,
	entries *[]Entry,
	ignored *[]*Field,
	immutables *[]*Field,
) {
	for _, f := range fields {
		if f.IsOutputOnly() || f.IsETag() {
			if populated(f.path) {
				*ignored = append(*ignored, f)
			}
			continue
		}
		if isCheckableImmutable(f) {
			if populated(f.path) {
				*immutables = append(*immutables, f)
				*ignored = append(*ignored, f)
			}
			continue
		}
		if f.kind == KindMessage && len(f.children) > 0 {
			collectPopulatedUpdateEntries(f.children, populated, entries, ignored, immutables)
			continue
		}
		if populated(f.path) {
			*entries = append(*entries, Entry{path: f.parsedPath, field: f})
		}
	}
}

func buildAllReadablePlan(schema *Schema, view View) *ReadPlan {
	var entries []Entry
	var ignored []*Field
	collectReadableEntries(schema.roots, &entries, &ignored)
	return &ReadPlan{
		schema:        schema,
		view:          view,
		isAll:         true,
		entries:       entries,
		ignoredFields: ignored,
	}
}

func collectReadableEntries(fields []*Field, entries *[]Entry, ignored *[]*Field) {
	for _, f := range fields {
		if f.IsInputOnly() {
			*ignored = append(*ignored, f)
			continue
		}
		if f.kind == KindMessage && len(f.children) > 0 && f.hasInputOnlyDescendant {
			collectReadableEntries(f.children, entries, ignored)
			continue
		}
		*entries = append(*entries, Entry{path: f.parsedPath, field: f})
	}
}

func coversAllReadable(fields []*Field, entries []Entry) bool {
	for _, f := range fields {
		if f.IsInputOnly() {
			continue
		}
		if entriesCoverPath(entries, f.parsedPath) {
			continue
		}
		if f.kind == KindMessage && len(f.children) > 0 {
			if !coversAllReadable(f.children, entries) {
				return false
			}
			continue
		}
		return false
	}
	return true
}

func collectSchemaImmutables(schema *Schema) []*Field {
	var out []*Field
	for f := range schema.Walk() {
		if isCheckableImmutable(f) {
			out = append(out, f)
		}
	}
	return out
}

func orderFieldsBySchema(schema *Schema, set map[*Field]struct{}) []*Field {
	if len(set) == 0 {
		return nil
	}
	out := make([]*Field, 0, len(set))
	for f := range schema.Walk() {
		if _, ok := set[f]; ok {
			out = append(out, f)
		}
	}
	return out
}

func collectSchemaRequired(schema *Schema, updateOnly bool) []*Field {
	var out []*Field
	collectRequiredFields(schema.roots, updateOnly, &out)
	return out
}

func collectRequiredFields(fields []*Field, updateOnly bool, out *[]*Field) {
	for _, f := range fields {
		if f.IsOutputOnly() || f.IsETag() {
			continue
		}
		if updateOnly && isCheckableImmutable(f) {
			continue
		}
		if f.IsRequired() {
			*out = append(*out, f)
		}
		if f.kind == KindMessage && len(f.children) > 0 {
			collectRequiredFields(f.children, updateOnly, out)
		}
	}
}

func collectRequiredCoveredByEntries(schema *Schema, entries []Entry, updateOnly bool) []*Field {
	if len(entries) == 0 {
		return nil
	}
	var out []*Field
	collectRequiredIfCovered(schema.roots, entries, updateOnly, &out)
	return out
}

func collectRequiredIfCovered(fields []*Field, entries []Entry, updateOnly bool, out *[]*Field) {
	for _, f := range fields {
		if f.IsOutputOnly() || f.IsETag() {
			continue
		}
		if updateOnly && isCheckableImmutable(f) {
			continue
		}
		if f.IsRequired() && entriesCoverPath(entries, f.parsedPath) {
			*out = append(*out, f)
		}
		if f.kind == KindMessage && len(f.children) > 0 {
			collectRequiredIfCovered(f.children, entries, updateOnly, out)
		}
	}
}

func checkImmutables(immutables []*Field, changed func(path string) bool, errCfg errorConfig) error {
	var violations []aipstatus.FieldViolation
	for _, f := range immutables {
		if changed(f.path) {
			violations = append(violations, aipstatus.FieldViolation{
				Field:       f.path,
				Description: fmt.Sprintf("Field %q is immutable and cannot be modified.", f.path),
				Reason:      ReasonImmutableField,
			})
		}
	}
	if len(violations) == 0 {
		return nil
	}
	msg := fmt.Sprintf("Immutable field %q cannot be modified.", violations[0].Field)
	if len(violations) > 1 {
		msg = fmt.Sprintf("%d immutable fields cannot be modified.", len(violations))
	}
	return errCfg.newViolationsError(ReasonImmutableField, ErrImmutableField, msg, violations)
}

func verifySchemaRequired(fields []*Field, truthy func(path string) bool, updateOnly bool, errCfg errorConfig) error {
	var violations []aipstatus.FieldViolation
	checkRequiredTree(fields, truthy, updateOnly, &violations)
	if len(violations) == 0 {
		return nil
	}
	return requiredViolationsError(errCfg, violations)
}

func checkRequiredTree(fields []*Field, truthy func(path string) bool, updateOnly bool, violations *[]aipstatus.FieldViolation) {
	for _, f := range fields {
		if f.IsOutputOnly() || f.IsETag() {
			continue
		}
		if updateOnly && isCheckableImmutable(f) {
			continue
		}
		if f.IsRequired() {
			if !truthy(f.path) {
				*violations = append(*violations, aipstatus.FieldViolation{
					Field:       f.path,
					Description: fmt.Sprintf("Required field %q must be set to a non-empty value.", f.path),
					Reason:      ReasonRequiredFieldMissing,
				})
				continue
			}
			if f.kind == KindMessage && len(f.children) > 0 {
				checkRequiredTree(f.children, truthy, updateOnly, violations)
			}
			continue
		}
		if f.kind == KindMessage && len(f.children) > 0 && truthy(f.path) {
			checkRequiredTree(f.children, truthy, updateOnly, violations)
		}
	}
}

func verifyOmittedRequired(schema *Schema, entries []Entry, cfg updateConfig) error {
	if cfg.truthyFn == nil {
		return nil
	}
	if cfg.populatedFn == nil {
		return verifySchemaRequired(schema.roots, cfg.truthyFn, true, cfg.errCfg)
	}
	return verifyEntriesRequired(schema.roots, entries, nil, cfg.truthyFn, cfg.errCfg)
}

func verifyEntriesRequired(
	fields []*Field,
	entries []Entry,
	maskPaths []Path,
	truthy func(path string) bool,
	errCfg errorConfig,
) error {
	if len(entries) == 0 {
		return nil
	}
	var violations []aipstatus.FieldViolation
	checkEntriesRequiredTree(fields, entries, maskPaths, truthy, false, &violations)
	if len(violations) == 0 {
		return nil
	}
	return requiredViolationsError(errCfg, violations)
}

func pathsCover(paths []Path, target Path) bool {
	for _, p := range paths {
		if p.Covers(target) {
			return true
		}
	}
	return false
}

func checkEntriesRequiredTree(
	fields []*Field,
	entries []Entry,
	maskPaths []Path,
	truthy func(path string) bool,
	ancestorCovered bool,
	violations *[]aipstatus.FieldViolation,
) {
	for _, f := range fields {
		if f.IsOutputOnly() || f.IsETag() || isCheckableImmutable(f) {
			continue
		}
		if ancestorCovered || entriesCoverPath(entries, f.parsedPath) || pathsCover(maskPaths, f.parsedPath) {
			checkCoveredFieldRequired(f, entries, maskPaths, truthy, violations)
			continue
		}
		if f.kind == KindMessage && len(f.children) > 0 && entriesTouchDescendant(entries, f.parsedPath) {
			checkEntriesRequiredTree(f.children, entries, maskPaths, truthy, false, violations)
		}
	}
}

func checkCoveredFieldRequired(
	f *Field,
	entries []Entry,
	maskPaths []Path,
	truthy func(path string) bool,
	violations *[]aipstatus.FieldViolation,
) {
	if f.IsRequired() {
		if !truthy(f.path) {
			*violations = append(*violations, aipstatus.FieldViolation{
				Field:       f.path,
				Description: fmt.Sprintf("Required field %q must be set to a non-empty value.", f.path),
				Reason:      ReasonRequiredFieldMissing,
			})
			return
		}
		if f.kind == KindMessage && len(f.children) > 0 {
			checkEntriesRequiredTree(f.children, entries, maskPaths, truthy, true, violations)
		}
		return
	}
	if f.kind == KindMessage && len(f.children) > 0 && truthy(f.path) {
		checkEntriesRequiredTree(f.children, entries, maskPaths, truthy, true, violations)
	}
}

func requiredViolationsError(errCfg errorConfig, violations []aipstatus.FieldViolation) error {
	msg := fmt.Sprintf("Required field %q must be set to a non-empty value.", violations[0].Field)
	if len(violations) > 1 {
		msg = fmt.Sprintf("%d required fields must be set to non-empty values.", len(violations))
	}
	return errCfg.newViolationsError(ReasonRequiredFieldMissing, ErrRequiredFieldMissing, msg, violations)
}

func entriesCoverPath(entries []Entry, target Path) bool {
	for _, e := range entries {
		if e.path.Covers(target) {
			return true
		}
	}
	return false
}

func entriesTouchDescendant(entries []Entry, ancestor Path) bool {
	for _, e := range entries {
		if ancestor.Covers(e.path) && !ancestor.Equal(e.path) {
			return true
		}
	}
	return false
}

func canonicalizePathAgainstSchema(schema *Schema, p Path) (Path, bool) {
	if schema == nil || p.Len() == 0 {
		return Path{}, false
	}
	first, _ := p.Segment(0)
	if first.kind != SegmentField {
		return Path{}, false
	}
	cur, ok := schema.lookupRoot(first.value)
	if !ok {
		return Path{}, false
	}

	n := p.Len()
	var segBuf [inlineSegmentCap]Segment
	segs := segBuf[:0]
	if n > inlineSegmentCap {
		segs = make([]Segment, 0, n)
	}
	segs = append(segs, Segment{kind: SegmentField, value: cur.name})

	for i := 1; i < n; i++ {
		next, nextIdx, ok := appendCanonicalSegment(cur, p, i, &segs)
		if !ok {
			return Path{}, false
		}
		cur = next
		i = nextIdx
	}

	return makePath(segs, joinPathSegments(segs, len(p.raw)+8)), true
}

func appendCanonicalSegment(cur *Field, p Path, i int, segs *[]Segment) (*Field, int, bool) {
	seg, _ := p.Segment(i)
	switch cur.kind {
	case KindMessage:
		if seg.kind != SegmentField {
			return nil, i, false
		}
		next, ok := cur.Child(seg.value)
		if !ok {
			return nil, i, false
		}
		*segs = append(*segs, Segment{kind: SegmentField, value: next.name})
		return next, i, true
	case KindRepeated, KindMap:
		*segs = append(*segs, seg)
		if i+1 >= p.Len() {
			return cur, i, true
		}
		nextSeg, _ := p.Segment(i + 1)
		if nextSeg.kind != SegmentField {
			return nil, i, false
		}
		next, ok := cur.Child(nextSeg.value)
		if !ok {
			return nil, i, false
		}
		*segs = append(*segs, Segment{kind: SegmentField, value: next.name})
		return next, i + 1, true
	default:
		return nil, i, false
	}
}

func joinPathSegments(segs []Segment, capHint int) string {
	var b strings.Builder
	b.Grow(capHint)
	for i, s := range segs {
		if i > 0 {
			b.WriteByte('.')
		}
		b.WriteString(s.String())
	}
	return b.String()
}

func entriesCoverString(schema *Schema, entries []Entry, path string) bool {
	if len(entries) == 0 || path == "" || !utf8.ValidString(path) {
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
	if entriesCoverPath(entries, target) {
		return true
	}
	if schema != nil && schema.camelCaseAliases {
		if canonical, ok := canonicalizePathAgainstSchema(schema, target); ok {
			return entriesCoverPath(entries, canonical)
		}
	}
	return false
}

// Schema returns the [Schema] against which p was resolved, or nil if p is nil.
func (p *UpdatePlan) Schema() *Schema {
	if p == nil {
		return nil
	}
	return p.schema
}

// Mode returns the resolved [UpdateMode] of p, or [UpdateModeNoOp] if p is nil.
func (p *UpdatePlan) Mode() UpdateMode {
	if p == nil {
		return UpdateModeNoOp
	}
	return p.mode
}

// IsNoOp reports whether p has no writable fields to apply or is nil.
func (p *UpdatePlan) IsNoOp() bool {
	if p == nil {
		return true
	}
	return p.mode == UpdateModeNoOp || len(p.entries) == 0
}

// IsFullReplace reports whether p represents a full replacement ([UpdateModeFullReplace]).
func (p *UpdatePlan) IsFullReplace() bool {
	return p != nil && p.mode == UpdateModeFullReplace
}

// Entries returns an iterator over the writable [Entry] items in p.
func (p *UpdatePlan) Entries() iter.Seq[Entry] {
	return func(yield func(Entry) bool) {
		if p == nil {
			return
		}
		for _, e := range p.entries {
			if !yield(e) {
				return
			}
		}
	}
}

// Paths returns an iterator over the writable [Path] items in p.
func (p *UpdatePlan) Paths() iter.Seq[Path] {
	return func(yield func(Path) bool) {
		if p == nil {
			return
		}
		for _, e := range p.entries {
			if !yield(e.path) {
				return
			}
		}
	}
}

// Fields returns an iterator over the writable [Field] targets in p.
func (p *UpdatePlan) Fields() iter.Seq[*Field] {
	return func(yield func(*Field) bool) {
		if p == nil {
			return
		}
		for _, e := range p.entries {
			if !yield(e.field) {
				return
			}
		}
	}
}

// IgnoredPaths returns an iterator over mask paths ignored because they targeted
// output-only, immutable, identifier, or etag fields.
func (p *UpdatePlan) IgnoredPaths() iter.Seq[Path] {
	return func(yield func(Path) bool) {
		if p == nil {
			return
		}
		for _, ip := range p.ignoredPaths {
			if !yield(ip) {
				return
			}
		}
	}
}

// IgnoredFields returns an iterator over non-writable schema fields excluded from p.
func (p *UpdatePlan) IgnoredFields() iter.Seq[*Field] {
	return func(yield func(*Field) bool) {
		if p == nil {
			return
		}
		for _, f := range p.ignoredFields {
			if !yield(f) {
				return
			}
		}
	}
}

// ImmutableFields returns an iterator over checkable immutable and identifier fields
// relevant to p in deterministic schema order.
func (p *UpdatePlan) ImmutableFields() iter.Seq[*Field] {
	return func(yield func(*Field) bool) {
		if p == nil {
			return
		}
		for _, f := range p.immutableFields {
			if !yield(f) {
				return
			}
		}
	}
}

// RequiredFields returns an iterator over required fields covered by p in schema order.
func (p *UpdatePlan) RequiredFields() iter.Seq[*Field] {
	return func(yield func(*Field) bool) {
		if p == nil {
			return
		}
		for _, f := range p.requiredFields {
			if !yield(f) {
				return
			}
		}
	}
}

// Covers reports whether p's writable entries cover path at segment boundaries,
// resolving lowerCamelCase aliases when enabled on the schema.
func (p *UpdatePlan) Covers(path string) bool {
	if p == nil {
		return false
	}
	return entriesCoverString(p.schema, p.entries, path)
}

// VerifyImmutable checks p's immutable fields using changed, honoring
// [UpdateOptions.SkipImmutableCheck] from either [Schema.ResolveUpdate] or opts.
// All modified fields are collected in deterministic schema order into a single
// [*aipstatus.Error] with [aipstatus.BadRequest] details wrapping [ErrImmutableField].
// Returns [ErrInvalidSchema] if p is nil or [ErrInvalidOption] for invalid options
// or a nil changed callback when immutable checks are enabled.
func (p *UpdatePlan) VerifyImmutable(changed func(path string) bool, opts ...UpdateOptions) error {
	if p == nil || p.schema == nil {
		return fmt.Errorf("%w: update plan must not be nil", ErrInvalidSchema)
	}
	cfg, err := buildUpdateConfig(opts, p.errCfg, p.withoutImmutableCheck)
	if err != nil {
		return err
	}
	if cfg.skipImmutableCheck {
		return nil
	}
	if changed == nil {
		return fmt.Errorf("%w: changed function must not be nil", ErrInvalidOption)
	}
	return checkImmutables(p.immutableFields, changed, cfg.errCfg)
}

// VerifyRequired verifies required fields governed by p's mode using truthy with
// independent nested-message semantics. All missing fields are collected in deterministic
// schema order into a single [*aipstatus.Error] with [aipstatus.BadRequest] details
// wrapping [ErrRequiredFieldMissing].
// Returns [ErrInvalidSchema] if p is nil or [ErrInvalidOption] for invalid options
// or a nil truthy callback.
func (p *UpdatePlan) VerifyRequired(truthy func(path string) bool, opts ...CreateOptions) error {
	if p == nil || p.schema == nil {
		return fmt.Errorf("%w: update plan must not be nil", ErrInvalidSchema)
	}
	cfg, err := buildCreateConfig(opts, p.errCfg)
	if err != nil {
		return err
	}
	if truthy == nil {
		return fmt.Errorf("%w: truthy function must not be nil", ErrInvalidOption)
	}
	switch p.mode {
	case UpdateModeNoOp:
		return nil
	case UpdateModeCreate:
		return verifySchemaRequired(p.schema.roots, truthy, false, cfg.errCfg)
	case UpdateModeFullReplace:
		return verifySchemaRequired(p.schema.roots, truthy, true, cfg.errCfg)
	case UpdateModeOmitted:
		if !p.populatedFiltered {
			return verifySchemaRequired(p.schema.roots, truthy, true, cfg.errCfg)
		}
		return verifyEntriesRequired(p.schema.roots, p.entries, p.maskPaths, truthy, cfg.errCfg)
	default:
		return verifyEntriesRequired(p.schema.roots, p.entries, p.maskPaths, truthy, cfg.errCfg)
	}
}

// Schema returns the [Schema] against which p was resolved, or nil if p is nil.
func (p *ReadPlan) Schema() *Schema {
	if p == nil {
		return nil
	}
	return p.schema
}

// View returns the resolved concrete [View] of p, or [ViewUnspecified] when resolved without a view.
func (p *ReadPlan) View() View {
	if p == nil {
		return ViewUnspecified
	}
	return p.view
}

// IsAll reports whether p covers every readable field defined in its [Schema].
func (p *ReadPlan) IsAll() bool {
	return p != nil && p.isAll
}

// IsEmpty reports whether p contains zero readable entries or is nil.
func (p *ReadPlan) IsEmpty() bool {
	return p == nil || len(p.entries) == 0
}

// Entries returns an iterator over the readable [Entry] items in p.
func (p *ReadPlan) Entries() iter.Seq[Entry] {
	return func(yield func(Entry) bool) {
		if p == nil {
			return
		}
		for _, e := range p.entries {
			if !yield(e) {
				return
			}
		}
	}
}

// Paths returns an iterator over the readable [Path] items in p.
func (p *ReadPlan) Paths() iter.Seq[Path] {
	return func(yield func(Path) bool) {
		if p == nil {
			return
		}
		for _, e := range p.entries {
			if !yield(e.path) {
				return
			}
		}
	}
}

// Fields returns an iterator over the readable [Field] targets in p.
func (p *ReadPlan) Fields() iter.Seq[*Field] {
	return func(yield func(*Field) bool) {
		if p == nil {
			return
		}
		for _, e := range p.entries {
			if !yield(e.field) {
				return
			}
		}
	}
}

// IgnoredPaths returns an iterator over mask paths ignored because they were input-only,
// unknown (with [ReadOptions.IgnoreUnknownPaths]), or outside the selected view.
func (p *ReadPlan) IgnoredPaths() iter.Seq[Path] {
	return func(yield func(Path) bool) {
		if p == nil {
			return
		}
		for _, ip := range p.ignoredPaths {
			if !yield(ip) {
				return
			}
		}
	}
}

// IgnoredFields returns an iterator over schema fields excluded from p.
func (p *ReadPlan) IgnoredFields() iter.Seq[*Field] {
	return func(yield func(*Field) bool) {
		if p == nil {
			return
		}
		for _, f := range p.ignoredFields {
			if !yield(f) {
				return
			}
		}
	}
}

// Covers reports whether p's readable entries cover path at segment boundaries,
// resolving lowerCamelCase aliases when enabled on the schema.
func (p *ReadPlan) Covers(path string) bool {
	if p == nil {
		return false
	}
	return entriesCoverString(p.schema, p.entries, path)
}

// Schema returns the [Schema] against which p was resolved, or nil if p is nil.
func (p *CreatePlan) Schema() *Schema {
	if p == nil {
		return nil
	}
	return p.schema
}

// Entries returns an iterator over the writable [Entry] items in p.
func (p *CreatePlan) Entries() iter.Seq[Entry] {
	return func(yield func(Entry) bool) {
		if p == nil {
			return
		}
		for _, e := range p.entries {
			if !yield(e) {
				return
			}
		}
	}
}

// Paths returns an iterator over the writable [Path] items in p.
func (p *CreatePlan) Paths() iter.Seq[Path] {
	return func(yield func(Path) bool) {
		if p == nil {
			return
		}
		for _, e := range p.entries {
			if !yield(e.path) {
				return
			}
		}
	}
}

// Fields returns an iterator over the writable [Field] targets in p.
func (p *CreatePlan) Fields() iter.Seq[*Field] {
	return func(yield func(*Field) bool) {
		if p == nil {
			return
		}
		for _, e := range p.entries {
			if !yield(e.field) {
				return
			}
		}
	}
}

// IgnoredFields returns an iterator over schema fields stripped on creation
// (output-only, identifier, and etag fields).
func (p *CreatePlan) IgnoredFields() iter.Seq[*Field] {
	return func(yield func(*Field) bool) {
		if p == nil {
			return
		}
		for _, f := range p.ignoredFields {
			if !yield(f) {
				return
			}
		}
	}
}

// RequiredFields returns an iterator over writable required fields in schema order.
func (p *CreatePlan) RequiredFields() iter.Seq[*Field] {
	return func(yield func(*Field) bool) {
		if p == nil {
			return
		}
		for _, f := range p.requiredFields {
			if !yield(f) {
				return
			}
		}
	}
}

// Covers reports whether p's writable entries cover path at segment boundaries,
// resolving lowerCamelCase aliases when enabled on the schema.
func (p *CreatePlan) Covers(path string) bool {
	if p == nil {
		return false
	}
	return entriesCoverString(p.schema, p.entries, path)
}

// VerifyRequired checks all writable required fields of p's schema using truthy with
// independent nested-message semantics, collecting all missing fields into a single
// [*aipstatus.Error] with [aipstatus.BadRequest] details wrapping [ErrRequiredFieldMissing].
// Returns [ErrInvalidSchema] if p is nil or [ErrInvalidOption] for invalid options
// or a nil truthy callback.
func (p *CreatePlan) VerifyRequired(truthy func(path string) bool, opts ...CreateOptions) error {
	if p == nil || p.schema == nil {
		return fmt.Errorf("%w: create plan must not be nil", ErrInvalidSchema)
	}
	cfg, err := buildCreateConfig(opts, p.errCfg)
	if err != nil {
		return err
	}
	if truthy == nil {
		return fmt.Errorf("%w: truthy function must not be nil", ErrInvalidOption)
	}
	return verifySchemaRequired(p.schema.roots, truthy, false, cfg.errCfg)
}
