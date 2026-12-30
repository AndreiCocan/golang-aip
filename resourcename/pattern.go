package resourcename

import (
	"errors"
	"fmt"
	"iter"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// WildcardID is the wildcard resource ID ("-") used to match across collections.
	WildcardID = "-"

	// ReasonNameEmpty is the [aipstatus.ErrorInfo] reason used when a resource name is empty.
	ReasonNameEmpty = "RESOURCE_NAME_EMPTY"

	// ReasonNameNotNFC is the [aipstatus.ErrorInfo] reason used when a resource name is not in Unicode NFC.
	ReasonNameNotNFC = "RESOURCE_NAME_NOT_NFC"

	// ReasonNameInvalidFormat is the [aipstatus.ErrorInfo] reason used when a resource name violates structural or syntax constraints.
	ReasonNameInvalidFormat = "RESOURCE_NAME_INVALID_FORMAT"

	// ReasonNameServiceMismatch is the [aipstatus.ErrorInfo] reason used when a full resource name's service does not match the expected service.
	ReasonNameServiceMismatch = "RESOURCE_NAME_SERVICE_MISMATCH"

	// ReasonWildcardNotAllowed is the [aipstatus.ErrorInfo] reason used when wildcard '-' appears where wildcards are disallowed.
	ReasonWildcardNotAllowed = "RESOURCE_NAME_WILDCARD_NOT_ALLOWED"

	// ReasonNameNonCanonical is the [aipstatus.ErrorInfo] reason used when a non-canonical wildcard or alias is passed to a canonical output operation.
	ReasonNameNonCanonical = "RESOURCE_NAME_NON_CANONICAL"

	constraintLeadingSlash     = "leading_slash"
	constraintTrailingSlash    = "trailing_slash"
	constraintEmptySegment     = "empty_segment"
	constraintSchemeNotAllowed = "scheme_not_allowed"
	constraintFullNameNotAllow = "full_name_not_allowed"
	constraintFullNameRequired = "full_name_required"
	constraintInvalidFullName  = "invalid_full_name"
	constraintInvalidService   = "invalid_service"
	constraintInvalidCollect   = "invalid_collection"
	constraintPatternMismatch  = "pattern_mismatch"
	constraintComplexMismatch  = "complex_segment_mismatch"
	constraintComplexSeparator = "complex_segment_separator"
	constraintEmptyVariable    = "empty_variable"
)

var (
	// ErrInvalidPattern reports that a pattern template is syntactically invalid or a nil [Pattern] was used.
	ErrInvalidPattern = errors.New("resourcename: invalid resource name pattern")

	// ErrVariableMismatch reports that the supplied or scanned variables do not match a pattern's variables.
	ErrVariableMismatch = errors.New("resourcename: variable mismatch")

	// ErrNameEmpty reports that a resource name is empty or zero.
	ErrNameEmpty = errors.New("resourcename: resource name must not be empty")

	// ErrNameNotNFC reports that a resource name is not in Unicode Normalization Form C.
	ErrNameNotNFC = errors.New("resourcename: resource name must be in Unicode Normalization Form C")

	// ErrNameInvalidFormat reports that a resource name violates structural, syntax, or pattern rules.
	ErrNameInvalidFormat = errors.New("resourcename: resource name has invalid format")

	// ErrServiceMismatch reports that a full resource name's service does not match the expected service.
	ErrServiceMismatch = errors.New("resourcename: resource name service mismatch")

	// ErrWildcardNotAllowed reports that a wildcard resource ID '-' is not allowed in the given position.
	ErrWildcardNotAllowed = errors.New("resourcename: wildcard resource ID is not allowed")

	// ErrNonCanonical reports that a wildcard or alias cannot be used where a canonical resource name is required.
	ErrNonCanonical = errors.New("resourcename: resource name is not canonical")

	errMatchFailed = errors.New("match failed")

	defaultPatternIDValidator = MustNewIDValidator(IDOptions{AllowLeadingDigit: true})
)

// PatternOptions configures [Compile] and [MustCompile].
//
// The zero value enforces strict snake_case variable names without "_id" suffixes,
// disallows complex multi-variable segments and terminal slashes, validates variables
// with lowercase RFC 1123 rules, and attaches [DefaultErrorDomain].
type PatternOptions struct {
	// AllowComplexSegments permits multi-variable segments joined by '_', '-', '.', or '~' (for example, "{a}~{b}").
	AllowComplexSegments bool
	// DisableStrictVariableNames relaxes variable naming to allow single-character names,
	// mixed-case ASCII letters, and "_id" suffixes.
	DisableStrictVariableNames bool
	// DisableIDValidation disables [IDValidator] checks on pattern variables, enforcing only
	// UTF-8, Unicode NFC, dot-segment, whitespace, control-character, '?', '#', and slash rules.
	// Cannot be combined with IDValidator or VariableValidators.
	DisableIDValidation bool
	// AllowTerminalSlash permits interior '/' separators in the pattern's terminal resource ID segment.
	// Cannot be used on singleton patterns or complex terminal segments.
	AllowTerminalSlash bool
	// IDValidator sets the default [IDValidator] applied to all variables in the pattern.
	// Cannot be combined with DisableIDValidation.
	IDValidator *IDValidator
	// VariableValidators overrides the [IDValidator] for named variables.
	// Empty or unknown variable names, nil validators, or combining with DisableIDValidation
	// fail with [ErrInvalidOption]. Keys are validated in deterministic sorted order.
	VariableValidators map[string]*IDValidator
	// Aliases registers non-canonical input aliases (such as "me" or "latest") per variable.
	// Aliases are accepted by Parse and Match, bypassing ID validation, and rejected as non-canonical
	// by canonical output operations. Empty variable names, empty alias slices, unknown or complex
	// variables, and [WildcardID] fail with [ErrInvalidOption]. Keys are validated in deterministic sorted order.
	Aliases map[string][]string
	// ErrorDomain overrides [DefaultErrorDomain] when non-empty. Must be printable non-whitespace ASCII.
	ErrorDomain string
	// Field attaches a single [aipstatus.FieldViolation] to structured errors when non-empty.
	// Must be valid UTF-8 and non-empty after trimming whitespace.
	Field string
}

// ParseOptions configures [Pattern.Parse], [Pattern.Match], [Descriptor.Parse],
// [Descriptor.Match], [Descriptor.ParseParent], [Descriptor.MatchParent], and [Validate].
//
// The zero value accepts only relative resource names with no wildcards and uses
// the pattern, descriptor, or package default error configuration.
type ParseOptions struct {
	// AllowWildcards permits [WildcardID] ("-") in any non-complex variable position.
	AllowWildcards bool
	// AllowParentWildcards permits [WildcardID] ("-") only in non-complex variables belonging
	// to the resource's parent hierarchy.
	AllowParentWildcards bool
	// WildcardVariables permits [WildcardID] ("-") only in the named non-complex variables.
	// Empty names, unknown variables, complex segment variables, or use with [Validate] fail with [ErrInvalidOption].
	WildcardVariables []string
	// AllowFullName permits full resource names ("//{service}/{relative}") in addition to relative names.
	AllowFullName bool
	// RequireFullName requires input resource names to include a valid "//{service}/" prefix.
	RequireFullName bool
	// Service constrains the expected service name when parsing full resource names.
	// Requires AllowFullName or RequireFullName; invalid service names fail with [ErrInvalidOption].
	Service string
	// ErrorDomain overrides the [aipstatus.ErrorInfo] domain when non-empty. Must be printable non-whitespace ASCII.
	ErrorDomain string
	// Field attaches a single [aipstatus.FieldViolation] to structured errors when non-empty.
	// Must be valid UTF-8 and non-empty after trimming whitespace.
	Field string
}

// FormatOptions configures [Pattern.FormatMap].
//
// The zero value formats canonical relative resource names and rejects wildcards and aliases.
type FormatOptions struct {
	// AllowWildcards permits [WildcardID] ("-") in any non-complex variable position.
	AllowWildcards bool
	// AllowParentWildcards permits [WildcardID] ("-") only in non-complex variables belonging
	// to the resource's parent hierarchy.
	AllowParentWildcards bool
	// WildcardVariables permits [WildcardID] ("-") only in the named non-complex variables.
	// Empty names, unknown variables, or complex segment variables fail with [ErrInvalidOption].
	WildcardVariables []string
	// FullName formats a full resource name ("//{service}/{relative}"). Requires Service.
	FullName bool
	// Service provides the service prefix when FullName is true. Requires FullName and a valid DNS service name.
	Service string
	// ErrorDomain overrides the [aipstatus.ErrorInfo] domain when non-empty. Must be printable non-whitespace ASCII.
	ErrorDomain string
	// Field attaches a single [aipstatus.FieldViolation] to structured errors when non-empty.
	// Must be valid UTF-8 and non-empty after trimming whitespace.
	Field string
}

type parseConfig struct {
	errCfg               errorConfig
	service              string
	wildcardVars         []string
	allowFullName        bool
	requireFullName      bool
	allowWildcards       bool
	allowParentWildcards bool
}

func (c *parseConfig) hasWildcardVar(name string) bool {
	return slices.Contains(c.wildcardVars, name)
}

func buildParseConfig(opts []ParseOptions) (parseConfig, error) {
	if len(opts) > 1 {
		return parseConfig{}, fmt.Errorf("%w: at most one ParseOptions value may be provided", ErrInvalidOption)
	}
	if len(opts) == 0 {
		return parseConfig{}, nil
	}

	o := opts[0]
	errCfg, err := buildErrorConfig(o.ErrorDomain, o.Field)
	if err != nil {
		return parseConfig{}, err
	}
	if slices.Contains(o.WildcardVariables, "") {
		return parseConfig{}, fmt.Errorf("%w: wildcard variable name must not be empty", ErrInvalidOption)
	}
	if o.Service != "" {
		if !isValidServiceName(o.Service) {
			return parseConfig{}, fmt.Errorf("%w: invalid service name %q", ErrInvalidOption, o.Service)
		}
		if !o.AllowFullName && !o.RequireFullName {
			return parseConfig{}, fmt.Errorf("%w: Service requires AllowFullName or RequireFullName", ErrInvalidOption)
		}
	}

	return parseConfig{
		errCfg:               errCfg,
		service:              o.Service,
		wildcardVars:         o.WildcardVariables,
		allowFullName:        o.AllowFullName,
		requireFullName:      o.RequireFullName,
		allowWildcards:       o.AllowWildcards,
		allowParentWildcards: o.AllowParentWildcards,
	}, nil
}

func buildFormatConfig(opts []FormatOptions) (parseConfig, error) {
	if len(opts) > 1 {
		return parseConfig{}, fmt.Errorf("%w: at most one FormatOptions value may be provided", ErrInvalidOption)
	}
	if len(opts) == 0 {
		return parseConfig{}, nil
	}

	o := opts[0]
	errCfg, err := buildErrorConfig(o.ErrorDomain, o.Field)
	if err != nil {
		return parseConfig{}, err
	}
	if slices.Contains(o.WildcardVariables, "") {
		return parseConfig{}, fmt.Errorf("%w: wildcard variable name must not be empty", ErrInvalidOption)
	}
	if o.Service != "" {
		if !isValidServiceName(o.Service) {
			return parseConfig{}, fmt.Errorf("%w: invalid service name %q", ErrInvalidOption, o.Service)
		}
		if !o.FullName {
			return parseConfig{}, fmt.Errorf("%w: Service requires FullName", ErrInvalidOption)
		}
	}
	if o.FullName && o.Service == "" {
		return parseConfig{}, fmt.Errorf("%w: FullName requires Service", ErrInvalidOption)
	}

	return parseConfig{
		errCfg:               errCfg,
		service:              o.Service,
		wildcardVars:         o.WildcardVariables,
		allowFullName:        o.FullName,
		allowWildcards:       o.AllowWildcards,
		allowParentWildcards: o.AllowParentWildcards,
	}, nil
}

type patternSegment struct {
	literal  string
	varStart int
	varCount int
	seps     []byte
	isVar    bool
}

// Pattern is a compiled, immutable resource name template supporting parsing, matching,
// parent traversal, and formatting. Pattern values are safe for concurrent use.
type Pattern struct {
	raw                 string
	skeleton            string
	collection          string
	segments            []patternSegment
	varNames            []string
	varValidators       []IDValidator
	varAliases          [][]string
	varComplex          []bool
	varForbiddenSep     []byte
	varIndexMap         map[string]int
	parent              *Pattern
	errCfg              errorConfig
	parentVarCount      int
	isSingleton         bool
	allowTerminalSlash  bool
	hasComplexSegments  bool
	withoutIDValidation bool
	hasAnyAlias         bool
}

type patternVarValidatorEntry struct {
	variable  string
	validator *IDValidator
}

type patternAliasEntry struct {
	variable string
	alias    string
}

type patternBuildConfig struct {
	errCfg              errorConfig
	defaultValidator    *IDValidator
	varValidators       []patternVarValidatorEntry
	aliases             []patternAliasEntry
	allowComplex        bool
	nonStrictVarNames   bool
	withoutIDValidation bool
	allowTerminalSlash  bool
}

func buildPatternConfig(opts []PatternOptions) (patternBuildConfig, error) {
	if len(opts) > 1 {
		return patternBuildConfig{}, fmt.Errorf("%w: at most one PatternOptions value may be provided", ErrInvalidOption)
	}
	if len(opts) == 0 {
		return patternBuildConfig{}, nil
	}

	o := opts[0]
	errCfg, err := buildErrorConfig(o.ErrorDomain, o.Field)
	if err != nil {
		return patternBuildConfig{}, err
	}
	if o.DisableIDValidation && (o.IDValidator != nil || len(o.VariableValidators) > 0) {
		return patternBuildConfig{}, fmt.Errorf("%w: DisableIDValidation cannot be combined with ID validators", ErrInvalidOption)
	}

	varValidators, err := collectVariableValidators(o.VariableValidators)
	if err != nil {
		return patternBuildConfig{}, err
	}
	aliases, err := collectPatternAliases(o.Aliases)
	if err != nil {
		return patternBuildConfig{}, err
	}

	return patternBuildConfig{
		errCfg:              errCfg,
		defaultValidator:    o.IDValidator,
		varValidators:       varValidators,
		aliases:             aliases,
		allowComplex:        o.AllowComplexSegments,
		nonStrictVarNames:   o.DisableStrictVariableNames,
		withoutIDValidation: o.DisableIDValidation,
		allowTerminalSlash:  o.AllowTerminalSlash,
	}, nil
}

func collectVariableValidators(m map[string]*IDValidator) ([]patternVarValidatorEntry, error) {
	if len(m) == 0 {
		return nil, nil
	}
	keys := slices.Sorted(maps.Keys(m))
	out := make([]patternVarValidatorEntry, 0, len(keys))
	for _, variable := range keys {
		if variable == "" {
			return nil, fmt.Errorf("%w: variable name must not be empty", ErrInvalidOption)
		}
		v := m[variable]
		if v == nil {
			return nil, fmt.Errorf("%w: IDValidator for variable %q must not be nil", ErrInvalidOption, variable)
		}
		out = append(out, patternVarValidatorEntry{
			variable:  variable,
			validator: v,
		})
	}
	return out, nil
}

func collectPatternAliases(m map[string][]string) ([]patternAliasEntry, error) {
	if len(m) == 0 {
		return nil, nil
	}
	keys := slices.Sorted(maps.Keys(m))
	var out []patternAliasEntry
	for _, variable := range keys {
		if variable == "" {
			return nil, fmt.Errorf("%w: alias variable name must not be empty", ErrInvalidOption)
		}
		aliases := m[variable]
		if len(aliases) == 0 {
			return nil, fmt.Errorf("%w: alias list for variable %q must not be empty", ErrInvalidOption, variable)
		}
		for _, alias := range aliases {
			if err := validateAliasOption(variable, alias); err != nil {
				return nil, err
			}
			out = append(out, patternAliasEntry{
				variable: variable,
				alias:    alias,
			})
		}
	}
	return out, nil
}

func validateAliasOption(variable, alias string) error {
	if variable == "" {
		return fmt.Errorf("%w: alias variable name must not be empty", ErrInvalidOption)
	}
	if alias == "" {
		return fmt.Errorf("%w: alias value must not be empty", ErrInvalidOption)
	}
	if alias == WildcardID {
		return fmt.Errorf("%w: alias value must not be wildcard '-'", ErrInvalidOption)
	}
	if !utf8.ValidString(alias) {
		return fmt.Errorf("%w: alias value must be valid UTF-8", ErrInvalidOption)
	}
	if !IsNFC(alias) {
		return fmt.Errorf("%w: alias value must be in Unicode NFC", ErrInvalidOption)
	}
	if err := validateUnrestrictedID(alias, false, errorConfig{}, false); err != nil {
		return fmt.Errorf("%w: alias value contains disallowed characters or structure", ErrInvalidOption)
	}
	return nil
}

// Compile compiles raw (for example, "publishers/{publisher}/books/{book}") into an
// immutable [Pattern].
//
// By default, variables are validated using RFC 1123 lowercase IDs (leading digits allowed),
// variable names must be snake_case without an "_id" suffix, complex segments are disallowed,
// and singleton patterns require a parent resource.
// Syntax errors return a plain error wrapping [ErrInvalidPattern]; invalid options or
// passing more than one [PatternOptions] wrap [ErrInvalidOption].
func Compile(raw string, opts ...PatternOptions) (*Pattern, error) {
	cfg, err := buildPatternConfig(opts)
	if err != nil {
		return nil, err
	}

	p, err := parsePatternSegments(raw, cfg)
	if err != nil {
		return nil, err
	}

	if err := configurePatternOptions(p, cfg); err != nil {
		return nil, err
	}

	p.parent = buildParentPattern(p)
	if p.parent != nil {
		p.parentVarCount = len(p.parent.varNames)
	}

	return p, nil
}

// MustCompile calls [Compile] and panics with the returned error on failure.
func MustCompile(raw string, opts ...PatternOptions) *Pattern {
	p, err := Compile(raw, opts...)
	if err != nil {
		panic(err)
	}
	return p
}

func parsePatternSegments(raw string, cfg patternBuildConfig) (*Pattern, error) {
	if raw == "" {
		return nil, fmt.Errorf("%w: pattern must not be empty", ErrInvalidPattern)
	}
	if raw[0] == '/' || raw[len(raw)-1] == '/' {
		return nil, fmt.Errorf("%w: pattern must not have leading or trailing '/'", ErrInvalidPattern)
	}

	rawParts := strings.Split(raw, "/")
	if len(rawParts) < 2 {
		return nil, fmt.Errorf("%w: pattern must contain at least a collection and resource ID", ErrInvalidPattern)
	}

	p := &Pattern{
		raw:                 raw,
		segments:            make([]patternSegment, 0, len(rawParts)),
		errCfg:              cfg.errCfg,
		withoutIDValidation: cfg.withoutIDValidation,
	}

	seenLiterals := make(map[string]struct{}, len(rawParts))
	seenVars := make(map[string]struct{}, len(rawParts))

	for i, part := range rawParts {
		if part == "" {
			return nil, fmt.Errorf("%w: pattern contains empty segment", ErrInvalidPattern)
		}
		seg, err := parseOnePatternSegment(part, cfg, p, seenLiterals, seenVars)
		if err != nil {
			return nil, err
		}
		if i == 0 && seg.isVar {
			return nil, fmt.Errorf("%w: pattern must start with a collection identifier", ErrInvalidPattern)
		}
		if i == 1 && !seg.isVar {
			return nil, fmt.Errorf("%w: second segment must be a resource ID variable", ErrInvalidPattern)
		}
		if i > 0 && p.segments[i-1].isVar && seg.isVar {
			return nil, fmt.Errorf("%w: adjacent variable segments are not allowed", ErrInvalidPattern)
		}
		p.segments = append(p.segments, seg)
	}

	p.skeleton = buildSkeleton(p.segments)
	lastSeg := p.segments[len(p.segments)-1]
	p.isSingleton = !lastSeg.isVar
	if !p.isSingleton {
		p.collection = p.segments[len(p.segments)-2].literal
	}
	if len(p.varNames) > inlineVarCapacity {
		p.varIndexMap = make(map[string]int, len(p.varNames))
		for i, name := range p.varNames {
			p.varIndexMap[name] = i
		}
	}

	return p, nil
}

func parseOnePatternSegment(
	part string,
	cfg patternBuildConfig,
	p *Pattern,
	seenLiterals map[string]struct{},
	seenVars map[string]struct{},
) (patternSegment, error) {
	if strings.IndexByte(part, '{') < 0 && strings.IndexByte(part, '}') < 0 {
		return parseLiteralPatternSegment(part, seenLiterals)
	}
	return parseVariablePatternSegment(part, cfg, p, seenVars)
}

func parseLiteralPatternSegment(part string, seenLiterals map[string]struct{}) (patternSegment, error) {
	if !isValidLowerCamelASCII(part) {
		return patternSegment{}, fmt.Errorf("%w: invalid collection identifier %q", ErrInvalidPattern, part)
	}
	if _, dup := seenLiterals[part]; dup {
		return patternSegment{}, fmt.Errorf("%w: duplicate collection identifier %q", ErrInvalidPattern, part)
	}
	seenLiterals[part] = struct{}{}
	return patternSegment{literal: part}, nil
}

func parseVariablePatternSegment(
	part string,
	cfg patternBuildConfig,
	p *Pattern,
	seenVars map[string]struct{},
) (patternSegment, error) {
	if part[0] != '{' || part[len(part)-1] != '}' {
		return patternSegment{}, fmt.Errorf("%w: invalid variable segment %q", ErrInvalidPattern, part)
	}

	varStart := len(p.varNames)
	seps, err := scanSegmentVariables(part, cfg, p, seenVars)
	if err != nil {
		return patternSegment{}, err
	}

	varCount := len(p.varNames) - varStart
	isComplex := varCount > 1
	if isComplex && !cfg.allowComplex {
		return patternSegment{}, fmt.Errorf("%w: complex segment %q requires AllowComplexSegments", ErrInvalidPattern, part)
	}
	if isComplex {
		p.hasComplexSegments = true
	}

	recordSegmentVarMeta(p, varCount, isComplex, seps)
	return patternSegment{
		varStart: varStart,
		varCount: varCount,
		seps:     seps,
		isVar:    true,
	}, nil
}

func scanSegmentVariables(
	part string,
	cfg patternBuildConfig,
	p *Pattern,
	seenVars map[string]struct{},
) ([]byte, error) {
	var seps []byte
	pos := 0
	for pos < len(part) {
		if part[pos] != '{' {
			return nil, fmt.Errorf("%w: invalid variable segment %q", ErrInvalidPattern, part)
		}
		closeIdx := strings.IndexByte(part[pos+1:], '}')
		if closeIdx < 0 {
			return nil, fmt.Errorf("%w: unmatched '{' in %q", ErrInvalidPattern, part)
		}
		varName := part[pos+1 : pos+1+closeIdx]
		if err := validatePatternVarName(varName, !cfg.nonStrictVarNames); err != nil {
			return nil, err
		}
		if _, dup := seenVars[varName]; dup {
			return nil, fmt.Errorf("%w: duplicate variable %q", ErrInvalidPattern, varName)
		}
		seenVars[varName] = struct{}{}
		p.varNames = append(p.varNames, varName)

		pos += closeIdx + 2
		if pos == len(part) {
			break
		}
		sep := part[pos]
		if !isComplexSeparator(sep) {
			return nil, fmt.Errorf("%w: invalid complex segment separator %q in %q", ErrInvalidPattern, sep, part)
		}
		pos++
		if pos >= len(part) || part[pos] != '{' {
			return nil, fmt.Errorf("%w: invalid variable segment %q", ErrInvalidPattern, part)
		}
		seps = append(seps, sep)
	}
	return seps, nil
}

func recordSegmentVarMeta(p *Pattern, varCount int, isComplex bool, seps []byte) {
	for j := range varCount {
		p.varComplex = append(p.varComplex, isComplex)
		var forbidden byte
		if isComplex {
			if j < varCount-1 {
				forbidden = seps[j]
			} else {
				forbidden = seps[varCount-2]
			}
		}
		p.varForbiddenSep = append(p.varForbiddenSep, forbidden)
	}
}

func validatePatternVarName(name string, strict bool) error {
	if name == "" {
		return fmt.Errorf("%w: variable name must not be empty", ErrInvalidPattern)
	}
	if strict {
		if len(name) < 2 || !isValidSnakeCaseASCII(name) || strings.HasSuffix(name, "_id") {
			return fmt.Errorf("%w: variable name %q must be snake_case without _id suffix", ErrInvalidPattern, name)
		}
		return nil
	}
	if !isLowerASCII(name[0]) && !isUpperASCII(name[0]) {
		return fmt.Errorf("%w: variable name %q must start with an ASCII letter", ErrInvalidPattern, name)
	}
	last := name[len(name)-1]
	if !isLowerASCII(last) && !isUpperASCII(last) && !isDigitASCII(last) {
		return fmt.Errorf("%w: variable name %q must end with an ASCII letter or digit", ErrInvalidPattern, name)
	}
	for i := 1; i < len(name); i++ {
		b := name[i]
		if !isLowerASCII(b) && !isUpperASCII(b) && !isDigitASCII(b) && b != '_' {
			return fmt.Errorf("%w: variable name %q contains disallowed character", ErrInvalidPattern, name)
		}
	}
	return nil
}

func isComplexSeparator(b byte) bool {
	return b == '_' || b == '-' || b == '.' || b == '~'
}

func buildSkeleton(segs []patternSegment) string {
	var b strings.Builder
	for i, seg := range segs {
		if i > 0 {
			b.WriteByte('/')
		}
		if seg.isVar {
			b.WriteByte('*')
		} else {
			b.WriteString(seg.literal)
		}
	}
	return b.String()
}

func configurePatternOptions(p *Pattern, cfg patternBuildConfig) error {
	if cfg.allowTerminalSlash {
		lastSeg := p.segments[len(p.segments)-1]
		if !lastSeg.isVar {
			return fmt.Errorf("%w: AllowTerminalSlash cannot be used on singleton pattern", ErrInvalidOption)
		}
		if lastSeg.varCount > 1 {
			return fmt.Errorf("%w: AllowTerminalSlash cannot be used on complex terminal segment", ErrInvalidOption)
		}
		p.allowTerminalSlash = true
	}

	if err := configurePatternValidators(p, cfg); err != nil {
		return err
	}
	return configurePatternAliases(p, cfg)
}

func configurePatternValidators(p *Pattern, cfg patternBuildConfig) error {
	if cfg.withoutIDValidation {
		return nil
	}
	base := defaultPatternIDValidator.withoutTerminalSlash()
	if cfg.defaultValidator != nil {
		base = cfg.defaultValidator.withoutTerminalSlash()
	}
	p.varValidators = make([]IDValidator, len(p.varNames))
	for i := range p.varValidators {
		p.varValidators[i] = base
	}
	for _, ov := range cfg.varValidators {
		idx, ok := p.varIndex(ov.variable)
		if !ok {
			return fmt.Errorf("%w: unknown variable %q in VariableValidators", ErrInvalidOption, ov.variable)
		}
		p.varValidators[idx] = ov.validator.withoutTerminalSlash()
	}
	if p.allowTerminalSlash {
		lastVar := len(p.varNames) - 1
		p.varValidators[lastVar] = p.varValidators[lastVar].withTerminalSlash()
	}
	return nil
}

func configurePatternAliases(p *Pattern, cfg patternBuildConfig) error {
	if len(cfg.aliases) == 0 {
		return nil
	}
	p.varAliases = make([][]string, len(p.varNames))
	for _, ao := range cfg.aliases {
		idx, ok := p.varIndex(ao.variable)
		if !ok {
			return fmt.Errorf("%w: unknown variable %q in Aliases", ErrInvalidOption, ao.variable)
		}
		if p.varComplex[idx] {
			return fmt.Errorf("%w: Aliases cannot be used on complex segment variable %q", ErrInvalidOption, ao.variable)
		}
		if !slices.Contains(p.varAliases[idx], ao.alias) {
			p.varAliases[idx] = append(p.varAliases[idx], ao.alias)
			p.hasAnyAlias = true
		}
	}
	return nil
}

func buildParentPattern(p *Pattern) *Pattern {
	var parentSegCount int
	if p.isSingleton {
		parentSegCount = len(p.segments) - 1
	} else {
		parentSegCount = len(p.segments) - 2
	}
	if parentSegCount < 2 {
		return nil
	}

	parentSegs := make([]patternSegment, parentSegCount)
	copy(parentSegs, p.segments[:parentSegCount])

	parentVarCount := 0
	hasComplex := false
	for _, seg := range parentSegs {
		if seg.isVar {
			parentVarCount += seg.varCount
			if seg.varCount > 1 {
				hasComplex = true
			}
		}
	}

	parent := &Pattern{
		raw:                 joinPatternRaw(parentSegs, p.varNames),
		skeleton:            buildSkeleton(parentSegs),
		segments:            parentSegs,
		varNames:            p.varNames[:parentVarCount],
		varComplex:          p.varComplex[:parentVarCount],
		varForbiddenSep:     p.varForbiddenSep[:parentVarCount],
		errCfg:              p.errCfg,
		isSingleton:         !parentSegs[parentSegCount-1].isVar,
		hasComplexSegments:  hasComplex,
		withoutIDValidation: p.withoutIDValidation,
	}
	if !parent.isSingleton {
		parent.collection = parentSegs[parentSegCount-2].literal
	}
	if !p.withoutIDValidation {
		parent.varValidators = make([]IDValidator, parentVarCount)
		copy(parent.varValidators, p.varValidators[:parentVarCount])
	}
	if p.hasAnyAlias {
		parent.varAliases = make([][]string, parentVarCount)
		for i := range parentVarCount {
			if len(p.varAliases[i]) > 0 {
				parent.varAliases[i] = p.varAliases[i]
				parent.hasAnyAlias = true
			}
		}
		if !parent.hasAnyAlias {
			parent.varAliases = nil
		}
	}
	if parentVarCount > inlineVarCapacity {
		parent.varIndexMap = make(map[string]int, parentVarCount)
		for i, name := range parent.varNames {
			parent.varIndexMap[name] = i
		}
	}

	parent.parent = buildParentPattern(parent)
	if parent.parent != nil {
		parent.parentVarCount = len(parent.parent.varNames)
	}
	return parent
}

func joinPatternRaw(segs []patternSegment, varNames []string) string {
	var b strings.Builder
	for i, seg := range segs {
		if i > 0 {
			b.WriteByte('/')
		}
		if !seg.isVar {
			b.WriteString(seg.literal)
			continue
		}
		for j := range seg.varCount {
			if j > 0 {
				b.WriteByte(seg.seps[j-1])
			}
			b.WriteByte('{')
			b.WriteString(varNames[seg.varStart+j])
			b.WriteByte('}')
		}
	}
	return b.String()
}

func (p *Pattern) varIndex(variable string) (int, bool) {
	if p == nil {
		return -1, false
	}
	if p.varIndexMap != nil {
		idx, ok := p.varIndexMap[variable]
		return idx, ok
	}
	for i, name := range p.varNames {
		if name == variable {
			return i, true
		}
	}
	return -1, false
}

func (p *Pattern) isVarAlias(varIdx int, val string) bool {
	if !p.hasAnyAlias || varIdx < 0 || varIdx >= len(p.varAliases) {
		return false
	}
	return slices.Contains(p.varAliases[varIdx], val)
}

// String returns the raw template string, or "" if p is nil.
func (p *Pattern) String() string {
	if p == nil {
		return ""
	}
	return p.raw
}

// Skeleton returns the structural skeleton with each variable segment replaced by "*", or "" if p is nil.
func (p *Pattern) Skeleton() string {
	if p == nil {
		return ""
	}
	return p.skeleton
}

// IsSingleton reports whether p ends with a literal singleton segment rather than a resource ID variable.
func (p *Pattern) IsSingleton() bool {
	return p != nil && p.isSingleton
}

// AllowsTerminalSlash reports whether p was compiled with [PatternOptions.AllowTerminalSlash].
func (p *Pattern) AllowsTerminalSlash() bool {
	return p != nil && p.allowTerminalSlash
}

// HasComplexSegments reports whether p contains any multi-variable complex segments.
func (p *Pattern) HasComplexSegments() bool {
	return p != nil && p.hasComplexSegments
}

// HasParent reports whether p has a parent resource pattern.
func (p *Pattern) HasParent() bool {
	return p != nil && p.parent != nil
}

// Parent returns p's parent [Pattern], or nil if p is nil or top-level.
func (p *Pattern) Parent() *Pattern {
	if p == nil {
		return nil
	}
	return p.parent
}

// Collection returns the terminal collection identifier, or "" for nil or singleton patterns.
func (p *Pattern) Collection() string {
	if p == nil {
		return ""
	}
	return p.collection
}

// VarCount returns the number of template variables in p, or 0 if p is nil.
func (p *Pattern) VarCount() int {
	if p == nil {
		return 0
	}
	return len(p.varNames)
}

// Variables returns an iterator over p's variable names in template order.
func (p *Pattern) Variables() iter.Seq[string] {
	return func(yield func(string) bool) {
		if p == nil {
			return
		}
		for _, v := range p.varNames {
			if !yield(v) {
				return
			}
		}
	}
}

// HasVariable reports whether p defines a variable with the given name.
func (p *Pattern) HasVariable(variable string) bool {
	_, ok := p.varIndex(variable)
	return ok
}

func (p *Pattern) validateWildcardVarsOption(cfg *parseConfig) error {
	for _, v := range cfg.wildcardVars {
		idx, ok := p.varIndex(v)
		if !ok {
			return fmt.Errorf("%w: unknown variable %q in WildcardVariables", ErrInvalidOption, v)
		}
		if p.varComplex[idx] {
			return fmt.Errorf("%w: WildcardVariables cannot target complex segment variable %q", ErrInvalidOption, v)
		}
	}
	return nil
}

// Parse parses and validates raw against p, returning a [Name] referencing raw without
// copying variable substrings.
//
// Calling Parse on a nil or zero-value receiver wraps [ErrInvalidPattern]; invalid options
// or passing more than one [ParseOptions] wrap [ErrInvalidOption]; input validation failures
// return an [*aipstatus.Error] with code [aipstatus.CodeInvalidArgument].
func (p *Pattern) Parse(raw string, opts ...ParseOptions) (Name, error) {
	if p == nil || len(p.segments) == 0 {
		return Name{}, fmt.Errorf("%w: nil or uninitialized pattern", ErrInvalidPattern)
	}
	cfg, err := buildParseConfig(opts)
	if err != nil {
		return Name{}, err
	}
	if err := p.validateWildcardVarsOption(&cfg); err != nil {
		return Name{}, err
	}

	effErrCfg := p.errCfg.merge(cfg.errCfg)
	relStart, err := prepareRawForParse(raw, &cfg, effErrCfg, true)
	if err != nil {
		return Name{}, err
	}

	name, matched, err := p.parseRelative(raw, relStart, &cfg, effErrCfg, nil, -1, true)
	if err != nil {
		return Name{}, err
	}
	if !matched {
		return Name{}, newNameFormatError(effErrCfg, constraintPatternMismatch, "Resource name does not match expected pattern.")
	}
	return name, nil
}

// Match reports whether raw is a valid resource name matching p under opts.
// It returns false if p is nil, zero-valued, or if opts are invalid.
func (p *Pattern) Match(raw string, opts ...ParseOptions) bool {
	if p == nil || len(p.segments) == 0 {
		return false
	}
	cfg, err := buildParseConfig(opts)
	if err != nil {
		return false
	}
	if err := p.validateWildcardVarsOption(&cfg); err != nil {
		return false
	}
	relStart, err := prepareRawForParse(raw, &cfg, errorConfig{}, false)
	if err != nil {
		return false
	}
	_, matched, err := p.parseRelative(raw, relStart, &cfg, errorConfig{}, nil, -1, false)
	return matched && err == nil
}

func prepareRawForParse(raw string, cfg *parseConfig, errCfg errorConfig, wantErr bool) (int, error) {
	if raw == "" {
		return 0, maybeParseErr(wantErr, func() error {
			return errCfg.newError(ReasonNameEmpty, ErrNameEmpty, "Resource name must not be empty.", nil)
		})
	}
	if !isValidUTF8Fast(raw) {
		return 0, maybeParseErr(wantErr, func() error {
			return errCfg.newError(ReasonInvalidUTF8, ErrInvalidUTF8, "Resource name must be valid UTF-8.", nil)
		})
	}

	relStart, err := resolveRelativeStart(raw, cfg, errCfg, wantErr)
	if err != nil {
		return 0, err
	}
	if err := validateRelativeSlashes(raw[relStart:], errCfg, wantErr); err != nil {
		return 0, err
	}
	return relStart, nil
}

func resolveRelativeStart(raw string, cfg *parseConfig, errCfg errorConfig, wantErr bool) (int, error) {
	if strings.HasPrefix(raw, "//") {
		return parseFullNamePrefix(raw, cfg, errCfg, wantErr)
	}
	if hasURIScheme(raw) {
		return 0, maybeParseErr(wantErr, func() error {
			return newNameFormatError(errCfg, constraintSchemeNotAllowed, "Resource name must not include a URI scheme.")
		})
	}
	if cfg.requireFullName {
		return 0, maybeParseErr(wantErr, func() error {
			return newNameFormatError(errCfg, constraintFullNameRequired, "Full resource name with service prefix is required.")
		})
	}
	return 0, nil
}

func parseFullNamePrefix(raw string, cfg *parseConfig, errCfg errorConfig, wantErr bool) (int, error) {
	if !cfg.allowFullName && !cfg.requireFullName {
		return 0, maybeParseErr(wantErr, func() error {
			return newNameFormatError(errCfg, constraintFullNameNotAllow, "Full resource names are not allowed.")
		})
	}
	svc, rel, ok := SplitFullName(raw)
	if !ok {
		return 0, maybeParseErr(wantErr, func() error {
			return diagnoseInvalidFullName(raw, errCfg)
		})
	}
	if cfg.service != "" && svc != cfg.service {
		return 0, maybeParseErr(wantErr, func() error {
			return errCfg.newError(
				ReasonNameServiceMismatch,
				ErrServiceMismatch,
				fmt.Sprintf("Resource name service %q does not match expected service %q.", svc, cfg.service),
				map[string]string{
					"service":         svc,
					"expectedService": cfg.service,
				},
			)
		})
	}
	return len(raw) - len(rel), nil
}

func validateRelativeSlashes(rel string, errCfg errorConfig, wantErr bool) error {
	if rel[0] == '/' {
		return maybeParseErr(wantErr, func() error {
			return newNameFormatError(errCfg, constraintLeadingSlash, "Resource name must not start with '/'.")
		})
	}
	if rel[len(rel)-1] == '/' {
		return maybeParseErr(wantErr, func() error {
			return newNameFormatError(errCfg, constraintTrailingSlash, "Resource name must not end with '/'.")
		})
	}
	if strings.Contains(rel, "//") {
		return maybeParseErr(wantErr, func() error {
			return newNameFormatError(errCfg, constraintEmptySegment, "Resource name must not contain empty segments.")
		})
	}
	return nil
}

func maybeParseErr(wantErr bool, build func() error) error {
	if !wantErr {
		return errMatchFailed
	}
	return build()
}

func diagnoseInvalidFullName(raw string, errCfg errorConfig) error {
	rest := raw[2:]
	slash := strings.IndexByte(rest, '/')
	if slash <= 0 {
		return newNameFormatError(errCfg, constraintInvalidFullName, "Full resource name must have format //{service}/{relative_name}.")
	}
	service := rest[:slash]
	if !isValidServiceName(service) {
		return newNameFormatError(errCfg, constraintInvalidService, "Full resource name contains an invalid service name.")
	}
	rel := rest[slash+1:]
	if rel == "" {
		return newNameFormatError(errCfg, constraintInvalidFullName, "Full resource name must include a relative resource name.")
	}
	if rel[0] == '/' {
		return newNameFormatError(errCfg, constraintLeadingSlash, "Relative resource name must not start with '/'.")
	}
	return newNameFormatError(errCfg, constraintInvalidFullName, "Full resource name has invalid format.")
}

func hasURIScheme(raw string) bool {
	slash := strings.IndexByte(raw, '/')
	return slash > 0 && raw[slash-1] == ':' && slash+1 < len(raw) && raw[slash+1] == '/'
}

func isValidUTF8Fast(s string) bool {
	i := firstNonASCII(s)
	if i == len(s) {
		return true
	}
	return utf8.ValidString(s[i:])
}

func (p *Pattern) parseRelative(
	raw string,
	relStart int,
	cfg *parseConfig,
	errCfg errorConfig,
	desc *Descriptor,
	patIdx int,
	wantErr bool,
) (Name, bool, error) {
	name := Name{
		pattern:      p,
		descriptor:   desc,
		raw:          raw,
		relStart:     relStart,
		patternIndex: patIdx,
		varCount:     len(p.varNames),
	}

	if len(p.varNames) > inlineVarCapacity {
		name.overflowVars = make([]varSpan, len(p.varNames)-inlineVarCapacity)
	}

	if !p.matchSkeleton(raw, relStart, &name) {
		return Name{}, false, nil
	}

	if p.hasComplexSegments {
		if err := p.splitComplexSpans(raw, &name, errCfg, wantErr); err != nil {
			return Name{}, true, err
		}
	}

	for i := range len(p.varNames) {
		val := name.valueAt(i)
		if err := p.validateVarForParse(i, val, cfg, errCfg, wantErr); err != nil {
			return Name{}, true, err
		}
	}

	return name, true, nil
}

func (p *Pattern) matchSkeleton(raw string, relStart int, name *Name) bool {
	pos := relStart
	lastIdx := len(p.segments) - 1

	for i, seg := range p.segments {
		segStart, segEnd, nextPos, ok := nextSegmentBounds(raw, pos, i == lastIdx, p.allowTerminalSlash)
		if !ok {
			return false
		}
		pos = nextPos

		if !seg.isVar {
			if raw[segStart:segEnd] != seg.literal {
				return false
			}
			continue
		}

		setNameSpan(name, seg.varStart, varSpan{
			start: segStart,
			end:   segEnd,
		})
	}

	return pos == len(raw)
}

func nextSegmentBounds(raw string, pos int, isLast, allowTerminalSlash bool) (int, int, int, bool) {
	if isLast && allowTerminalSlash {
		return pos, len(raw), len(raw), true
	}
	slash := strings.IndexByte(raw[pos:], '/')
	if isLast {
		if slash >= 0 {
			return 0, 0, 0, false
		}
		return pos, len(raw), len(raw), true
	}
	if slash < 0 {
		return 0, 0, 0, false
	}
	segEnd := pos + slash
	return pos, segEnd, segEnd + 1, true
}

func (p *Pattern) splitComplexSpans(raw string, name *Name, errCfg errorConfig, wantErr bool) error {
	for _, seg := range p.segments {
		if !seg.isVar || seg.varCount <= 1 {
			continue
		}
		whole := name.spanAt(seg.varStart)
		pos := whole.start
		end := whole.end

		for j := range seg.varCount - 1 {
			sep := seg.seps[j]
			relIdx := strings.IndexByte(raw[pos:end], sep)
			if relIdx <= 0 {
				if !wantErr {
					return errMatchFailed
				}
				return newNameFormatError(errCfg, constraintComplexMismatch, "Resource name segment does not match complex variable structure.")
			}
			setNameSpan(name, seg.varStart+j, varSpan{
				start: pos,
				end:   pos + relIdx,
			})
			pos += relIdx + 1
		}

		if pos >= end {
			if !wantErr {
				return errMatchFailed
			}
			return newNameFormatError(errCfg, constraintComplexMismatch, "Resource name segment does not match complex variable structure.")
		}
		lastSep := seg.seps[seg.varCount-2]
		if strings.IndexByte(raw[pos:end], lastSep) >= 0 {
			if !wantErr {
				return errMatchFailed
			}
			return newNameFormatError(errCfg, constraintComplexSeparator, "Resource name complex segment contains extra separator.")
		}
		setNameSpan(name, seg.varStart+seg.varCount-1, varSpan{
			start: pos,
			end:   end,
		})
	}
	return nil
}

func (p *Pattern) validateVarForParse(varIdx int, val string, cfg *parseConfig, errCfg errorConfig, wantErr bool) error {
	if val == WildcardID {
		if !p.varComplex[varIdx] && p.isWildcardAllowed(varIdx, cfg) {
			return nil
		}
		if !wantErr {
			return errMatchFailed
		}
		return newWildcardNotAllowedError(errCfg, p.varNames[varIdx])
	}

	if nonASCII := firstNonASCII(val); nonASCII < len(val) {
		if !isNormalizedNFC(val[max(0, nonASCII-1):]) {
			if !wantErr {
				return errMatchFailed
			}
			return errCfg.newError(ReasonNameNotNFC, ErrNameNotNFC, "Resource name must be in Unicode Normalization Form C.", nil)
		}
	}

	if p.isVarAlias(varIdx, val) {
		return nil
	}

	if p.withoutIDValidation {
		allowSlash := p.allowTerminalSlash && varIdx == len(p.varNames)-1
		return validateUnrestrictedID(val, allowSlash, errCfg, wantErr)
	}

	v := &p.varValidators[varIdx]
	if !wantErr {
		if !v.isValid(val) {
			return errMatchFailed
		}
		return nil
	}
	return v.validateWith(val, v.errCfg.merge(errCfg))
}

func (p *Pattern) isWildcardAllowed(varIdx int, cfg *parseConfig) bool {
	if cfg.allowWildcards {
		return true
	}
	if cfg.allowParentWildcards && varIdx < p.parentVarCount {
		return true
	}
	return cfg.hasWildcardVar(p.varNames[varIdx])
}

// Format formats a canonical relative resource name from positional variable values in template order.
// Wildcards and aliases are rejected with [ErrNonCanonical]. Calling Format on a nil or zero-value
// receiver wraps [ErrInvalidPattern]; wrong value counts wrap [ErrVariableMismatch]; invalid values
// return [*aipstatus.Error].
func (p *Pattern) Format(values ...string) (string, error) {
	if p == nil || len(p.segments) == 0 {
		return "", fmt.Errorf("%w: nil or uninitialized pattern", ErrInvalidPattern)
	}
	if len(values) != len(p.varNames) {
		return "", fmt.Errorf("%w: got %d values, want %d", ErrVariableMismatch, len(values), len(p.varNames))
	}
	for i, val := range values {
		if err := p.validateVarForFormat(i, val, false, false, p.errCfg); err != nil {
			return "", err
		}
	}
	return p.buildFormatted("", values), nil
}

// FormatFull formats a canonical full resource name ("//{service}/{relative}") from service and
// positional variable values in template order.
// Wildcards and aliases are rejected with [ErrNonCanonical]. Calling FormatFull on a nil or zero-value
// receiver wraps [ErrInvalidPattern]; wrong value counts wrap [ErrVariableMismatch]; invalid service
// or values return [*aipstatus.Error].
func (p *Pattern) FormatFull(service string, values ...string) (string, error) {
	if p == nil || len(p.segments) == 0 {
		return "", fmt.Errorf("%w: nil or uninitialized pattern", ErrInvalidPattern)
	}
	if len(values) != len(p.varNames) {
		return "", fmt.Errorf("%w: got %d values, want %d", ErrVariableMismatch, len(values), len(p.varNames))
	}
	if err := validateServiceForFormat(service, p.errCfg); err != nil {
		return "", err
	}
	for i, val := range values {
		if err := p.validateVarForFormat(i, val, false, false, p.errCfg); err != nil {
			return "", err
		}
	}
	return p.buildFormatted(service, values), nil
}

// FormatMap formats a resource name from a map of variable names to values under opts.
// Aliases are always rejected with [ErrNonCanonical]; wildcards are rejected with [ErrWildcardNotAllowed]
// unless enabled via [FormatOptions]. To produce a full resource name, set both
// [FormatOptions.FullName] and [FormatOptions.Service].
//
// Calling FormatMap on a nil or zero-value receiver wraps [ErrInvalidPattern]; missing or unknown
// variables wrap [ErrVariableMismatch]; invalid options or passing more than one [FormatOptions]
// wrap [ErrInvalidOption]; invalid values return [*aipstatus.Error].
func (p *Pattern) FormatMap(values map[string]string, opts ...FormatOptions) (string, error) {
	if p == nil || len(p.segments) == 0 {
		return "", fmt.Errorf("%w: nil or uninitialized pattern", ErrInvalidPattern)
	}
	cfg, err := buildFormatConfig(opts)
	if err != nil {
		return "", err
	}
	if err := p.validateWildcardVarsOption(&cfg); err != nil {
		return "", err
	}

	effErrCfg := p.errCfg.merge(cfg.errCfg)
	if len(values) != len(p.varNames) {
		return "", p.diagnoseFormatMapMismatch(values)
	}

	var inlineVals [inlineVarCapacity]string
	var ordered []string
	if len(p.varNames) <= inlineVarCapacity {
		ordered = inlineVals[:len(p.varNames)]
	} else {
		ordered = make([]string, len(p.varNames))
	}

	for i, name := range p.varNames {
		val, ok := values[name]
		if !ok {
			return "", fmt.Errorf("%w: missing variable %q", ErrVariableMismatch, name)
		}
		allowWildcard := !p.varComplex[i] && p.isWildcardAllowed(i, &cfg)
		if err := p.validateVarForFormat(i, val, allowWildcard, true, effErrCfg); err != nil {
			return "", err
		}
		ordered[i] = val
	}

	service := ""
	if cfg.allowFullName {
		service = cfg.service
	}
	return p.buildFormatted(service, ordered), nil
}

func (p *Pattern) diagnoseFormatMapMismatch(values map[string]string) error {
	for _, name := range p.varNames {
		if _, ok := values[name]; !ok {
			return fmt.Errorf("%w: missing variable %q", ErrVariableMismatch, name)
		}
	}
	for name := range values {
		if !p.HasVariable(name) {
			return fmt.Errorf("%w: unknown variable %q", ErrVariableMismatch, name)
		}
	}
	return fmt.Errorf("%w: got %d variables, want %d", ErrVariableMismatch, len(values), len(p.varNames))
}

func (p *Pattern) validateVarForFormat(varIdx int, val string, allowWildcard, formatMapMode bool, errCfg errorConfig) error {
	if !isValidUTF8Fast(val) {
		return errCfg.newError(ReasonInvalidUTF8, ErrInvalidUTF8, "Resource name must be valid UTF-8.", nil)
	}
	if val == "" {
		if p.withoutIDValidation {
			return newNameFormatError(errCfg, constraintEmptyVariable, "Resource name variable must not be empty.")
		}
		return errCfg.newError(ReasonIDEmpty, ErrIDEmpty, "Resource ID must not be empty.", nil)
	}
	if nonASCII := firstNonASCII(val); nonASCII < len(val) {
		if !isNormalizedNFC(val[max(0, nonASCII-1):]) {
			return errCfg.newError(ReasonNameNotNFC, ErrNameNotNFC, "Resource name must be in Unicode Normalization Form C.", nil)
		}
	}
	if val == WildcardID {
		if allowWildcard {
			return nil
		}
		if formatMapMode {
			return newWildcardNotAllowedError(errCfg, p.varNames[varIdx])
		}
		return newNonCanonicalError(errCfg, p.varNames[varIdx], "wildcard")
	}
	if p.isVarAlias(varIdx, val) {
		return newNonCanonicalError(errCfg, p.varNames[varIdx], "alias")
	}
	if sep := p.varForbiddenSep[varIdx]; sep != 0 && strings.IndexByte(val, sep) >= 0 {
		return newNameFormatError(errCfg, constraintComplexSeparator, "Resource name variable contains its complex segment separator.")
	}
	if p.withoutIDValidation {
		allowSlash := p.allowTerminalSlash && varIdx == len(p.varNames)-1
		return validateUnrestrictedID(val, allowSlash, errCfg, true)
	}
	v := &p.varValidators[varIdx]
	return v.validateWith(val, v.errCfg.merge(errCfg))
}

func (p *Pattern) buildFormatted(service string, values []string) string {
	total := 0
	if service != "" {
		total += 2 + len(service) + 1
	}
	for i, seg := range p.segments {
		if i > 0 {
			total++
		}
		if !seg.isVar {
			total += len(seg.literal)
			continue
		}
		for j := range seg.varCount {
			if j > 0 {
				total++
			}
			total += len(values[seg.varStart+j])
		}
	}

	var b strings.Builder
	b.Grow(total)
	if service != "" {
		b.WriteString("//")
		b.WriteString(service)
		b.WriteByte('/')
	}
	for i, seg := range p.segments {
		if i > 0 {
			b.WriteByte('/')
		}
		if !seg.isVar {
			b.WriteString(seg.literal)
			continue
		}
		for j := range seg.varCount {
			if j > 0 {
				b.WriteByte(seg.seps[j-1])
			}
			b.WriteString(values[seg.varStart+j])
		}
	}
	return b.String()
}

func validateServiceForFormat(service string, errCfg errorConfig) error {
	if !isValidUTF8Fast(service) {
		return errCfg.newError(ReasonInvalidUTF8, ErrInvalidUTF8, "Service name must be valid UTF-8.", nil)
	}
	if !isValidServiceName(service) {
		return newNameFormatError(errCfg, constraintInvalidService, "Service name must be a valid lowercase DNS name.")
	}
	return nil
}

func validateUnrestrictedID(val string, allowSlash bool, errCfg errorConfig, wantErr bool) error {
	if val == "" {
		return maybeParseErr(wantErr, func() error {
			return newNameFormatError(errCfg, constraintEmptyVariable, "Resource name variable must not be empty.")
		})
	}
	if hasDotSegment(val, allowSlash) {
		return maybeParseErr(wantErr, func() error {
			return newNameFormatError(errCfg, constraintDotSegment, "Resource name must not contain '.' or '..' segments.")
		})
	}

	prevSlash := false
	for i := 0; i < len(val); {
		b := val[i]
		if b >= utf8.RuneSelf {
			r, size := utf8.DecodeRuneInString(val[i:])
			prevSlash = false
			if err := checkUnrestrictedUnicodeRune(r, errCfg, wantErr); err != nil {
				return err
			}
			i += size
			continue
		}
		if err := checkUnrestrictedByte(b, i, len(val), allowSlash, prevSlash, errCfg, wantErr); err != nil {
			return err
		}
		prevSlash = b == '/'
		i++
	}

	return nil
}

func checkUnrestrictedByte(b byte, index, length int, allowSlash, prevSlash bool, errCfg errorConfig, wantErr bool) error {
	if b == '/' {
		return checkUnrestrictedSlash(index, length, allowSlash, prevSlash, errCfg, wantErr)
	}
	if constraint, msg := checkUnrestrictedASCIIByte(b); constraint != "" {
		return maybeParseErr(wantErr, func() error {
			return newNameFormatError(errCfg, constraint, msg)
		})
	}
	return nil
}

func checkUnrestrictedUnicodeRune(r rune, errCfg errorConfig, wantErr bool) error {
	if unicode.IsSpace(r) {
		return maybeParseErr(wantErr, func() error {
			return newNameFormatError(errCfg, constraintWhitespaceNotAllowed, "Resource name must not contain whitespace characters.")
		})
	}
	if unicode.IsControl(r) {
		return maybeParseErr(wantErr, func() error {
			return newNameFormatError(errCfg, constraintControlCharacter, "Resource name must not contain control characters.")
		})
	}
	return nil
}

func checkUnrestrictedSlash(index, length int, allowSlash, prevSlash bool, errCfg errorConfig, wantErr bool) error {
	if !allowSlash {
		if !wantErr {
			return errMatchFailed
		}
		return newNameFormatError(errCfg, constraintSlashNotAllowed, "Resource name variable must not contain '/' characters.")
	}
	if index == 0 {
		if !wantErr {
			return errMatchFailed
		}
		return newNameFormatError(errCfg, constraintLeadingSlash, "Resource name variable must not start with '/'.")
	}
	if index == length-1 {
		if !wantErr {
			return errMatchFailed
		}
		return newNameFormatError(errCfg, constraintTrailingSlash, "Resource name variable must not end with '/'.")
	}
	if prevSlash {
		if !wantErr {
			return errMatchFailed
		}
		return newNameFormatError(errCfg, constraintEmptySegment, "Resource name variable must not contain consecutive '/' characters.")
	}
	return nil
}

func checkUnrestrictedASCIIByte(b byte) (string, string) {
	if isASCIIWhitespace(b) {
		return constraintWhitespaceNotAllowed, "Resource name must not contain whitespace characters."
	}
	if isASCIIControl(b) {
		return constraintControlCharacter, "Resource name must not contain control characters."
	}
	if b == '?' || b == '#' {
		return constraintDisallowedCharacter, "Resource name must not contain '?' or '#' characters."
	}
	return "", ""
}

func newNameFormatError(errCfg errorConfig, constraint, message string) error {
	return errCfg.newError(
		ReasonNameInvalidFormat,
		ErrNameInvalidFormat,
		message,
		map[string]string{"constraint": constraint},
	)
}

func newWildcardNotAllowedError(errCfg errorConfig, variable string) error {
	msg := "Wildcard resource ID '-' is not allowed."
	if variable != "" {
		msg = fmt.Sprintf("Wildcard resource ID '-' is not allowed for variable %q.", variable)
	}
	return errCfg.newError(
		ReasonWildcardNotAllowed,
		ErrWildcardNotAllowed,
		msg,
		map[string]string{"variable": variable},
	)
}

func newNonCanonicalError(errCfg errorConfig, variable, kind string) error {
	var msg string
	if kind == "wildcard" {
		msg = fmt.Sprintf("Resource name variable %q uses non-canonical wildcard '-'.", variable)
	} else {
		msg = fmt.Sprintf("Resource name variable %q uses a non-canonical alias.", variable)
	}
	return errCfg.newError(
		ReasonNameNonCanonical,
		ErrNonCanonical,
		msg,
		map[string]string{
			"variable": variable,
			"kind":     kind,
		},
	)
}
