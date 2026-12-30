package resourcename

import (
	"fmt"
	"iter"
	"strings"
)

const inlineVarCapacity = 8

type varSpan struct {
	start int
	end   int
}

// Name is an immutable parsed resource name bound to a compiled [Pattern] and optionally a [Descriptor].
// Variable values are stored as zero-allocation slices into the parsed raw string.
// The zero value represents an absent resource name; Name values are safe for concurrent use.
type Name struct {
	pattern      *Pattern
	descriptor   *Descriptor
	raw          string
	relStart     int
	patternIndex int
	varCount     int
	inlineVars   [inlineVarCapacity]varSpan
	overflowVars []varSpan
}

func setNameSpan(n *Name, index int, span varSpan) {
	if index < inlineVarCapacity {
		n.inlineVars[index] = span
		return
	}
	n.overflowVars[index-inlineVarCapacity] = span
}

func (n Name) spanAt(index int) varSpan {
	if index < inlineVarCapacity {
		return n.inlineVars[index]
	}
	return n.overflowVars[index-inlineVarCapacity]
}

func (n Name) valueAt(index int) string {
	s := n.spanAt(index)
	return n.raw[s.start:s.end]
}

func (n Name) effectiveErrCfg() errorConfig {
	var cfg errorConfig
	if n.pattern != nil {
		cfg = n.pattern.errCfg
	}
	if n.descriptor != nil {
		cfg = cfg.merge(n.descriptor.errCfg)
	}
	return cfg
}

// IsZero reports whether n is the zero [Name].
func (n Name) IsZero() bool {
	return n.pattern == nil
}

// String returns the full or relative resource name string as parsed, or "" for the zero value.
func (n Name) String() string {
	return n.raw
}

// Relative returns the relative resource name without any "//{service}/" prefix, or "" for the zero value.
func (n Name) Relative() string {
	if n.IsZero() {
		return ""
	}
	return n.raw[n.relStart:]
}

// Service returns the service name from a full resource name, or "" for relative or zero names.
func (n Name) Service() string {
	if n.relStart == 0 {
		return ""
	}
	return n.raw[2 : n.relStart-1]
}

// IsFull reports whether n includes a "//{service}/" prefix.
func (n Name) IsFull() bool {
	return n.relStart > 0
}

// FullName returns the canonical full resource name "//{service}/{relative}" for n.
// Zero names fail with [ErrNameEmpty], invalid service names fail with [ErrNameInvalidFormat] or
// [ErrInvalidUTF8], and names containing wildcards or aliases fail with [ErrNonCanonical].
func (n Name) FullName(service string) (string, error) {
	errCfg := n.effectiveErrCfg()
	if n.IsZero() {
		return "", errCfg.newError(ReasonNameEmpty, ErrNameEmpty, "Resource name must not be empty.", nil)
	}
	if err := validateServiceForFormat(service, errCfg); err != nil {
		return "", err
	}
	if err := n.checkCanonical(errCfg); err != nil {
		return "", err
	}
	return "//" + service + "/" + n.raw[n.relStart:], nil
}

// Pattern returns the [Pattern] that parsed n, or nil for the zero value.
func (n Name) Pattern() *Pattern {
	return n.pattern
}

// Descriptor returns the [Descriptor] that parsed n, or nil if n was parsed via [Pattern.Parse],
// [Descriptor.ParseParent], or [Name.Parent].
func (n Name) Descriptor() *Descriptor {
	return n.descriptor
}

// PatternIndex returns the index of [Name.Pattern] within [Name.Descriptor], or -1 if Descriptor is nil.
func (n Name) PatternIndex() int {
	if n.descriptor == nil {
		return -1
	}
	return n.patternIndex
}

// Len returns the number of parsed variable values in n.
func (n Name) Len() int {
	return n.varCount
}

// Get returns the value for variable and true, or ("", false) if n is zero or variable does not exist.
func (n Name) Get(variable string) (string, bool) {
	if n.IsZero() {
		return "", false
	}
	idx, ok := n.pattern.varIndex(variable)
	if !ok {
		return "", false
	}
	return n.valueAt(idx), true
}

// At returns the variable value at index and true, or ("", false) if index is out of range.
func (n Name) At(index int) (string, bool) {
	if index < 0 || index >= n.varCount {
		return "", false
	}
	return n.valueAt(index), true
}

// Values returns an iterator yielding each (variable, value) pair in template order.
func (n Name) Values() iter.Seq2[string, string] {
	return func(yield func(string, string) bool) {
		if n.IsZero() {
			return
		}
		for i := range n.varCount {
			if !yield(n.pattern.varNames[i], n.valueAt(i)) {
				return
			}
		}
	}
}

// Scan copies all variable values in template order into dst.
// Zero names, destination count mismatches, and nil pointers fail with [ErrVariableMismatch]
// without modifying any destination.
func (n Name) Scan(dst ...*string) error {
	if n.IsZero() {
		return fmt.Errorf("%w: cannot scan zero resource name", ErrVariableMismatch)
	}
	if len(dst) != n.varCount {
		return fmt.Errorf("%w: got %d scan destinations, want %d", ErrVariableMismatch, len(dst), n.varCount)
	}
	for i, ptr := range dst {
		if ptr == nil {
			return fmt.Errorf("%w: scan destination at index %d must not be nil", ErrVariableMismatch, i)
		}
	}
	for i, ptr := range dst {
		*ptr = n.valueAt(i)
	}
	return nil
}

// Parent returns the parent resource [Name] and true, preserving any full-name service prefix.
// The returned [Name] has a nil [Name.Descriptor] and [Name.PatternIndex] of -1.
// Returns the zero value and false if n is zero or represents a top-level resource.
func (n Name) Parent() (Name, bool) {
	if n.IsZero() || n.pattern.parent == nil {
		return Name{}, false
	}
	parentPat := n.pattern.parent
	parentVarCount := len(parentPat.varNames)

	var parentEnd int
	if n.pattern.isSingleton {
		lastLiteral := n.pattern.segments[len(n.pattern.segments)-1].literal
		parentEnd = len(n.raw) - 1 - len(lastLiteral)
	} else {
		firstTerminalVar := n.spanAt(parentVarCount)
		parentEnd = firstTerminalVar.start - 1 - len(n.pattern.collection) - 1
	}

	out := Name{
		pattern:      parentPat,
		raw:          n.raw[:parentEnd],
		relStart:     n.relStart,
		patternIndex: -1,
		varCount:     parentVarCount,
	}
	inlineCopy := min(parentVarCount, inlineVarCapacity)
	for i := range inlineCopy {
		out.inlineVars[i] = n.inlineVars[i]
	}
	if parentVarCount > inlineVarCapacity {
		out.overflowVars = n.overflowVars[:parentVarCount-inlineVarCapacity]
	}
	return out, true
}

// HasWildcard reports whether any variable in n has the wildcard value [WildcardID].
func (n Name) HasWildcard() bool {
	if n.IsZero() {
		return false
	}
	for i := range n.varCount {
		if n.valueAt(i) == WildcardID {
			return true
		}
	}
	return false
}

// IsWildcard reports whether variable exists in n and has the wildcard value [WildcardID].
func (n Name) IsWildcard(variable string) bool {
	v, ok := n.Get(variable)
	return ok && v == WildcardID
}

// HasAlias reports whether any variable in n holds a registered alias value.
func (n Name) HasAlias() bool {
	if n.IsZero() || !n.pattern.hasAnyAlias {
		return false
	}
	for i := range n.varCount {
		if n.pattern.isVarAlias(i, n.valueAt(i)) {
			return true
		}
	}
	return false
}

// IsAlias reports whether variable exists in n and holds a registered alias value.
func (n Name) IsAlias(variable string) bool {
	if n.IsZero() || !n.pattern.hasAnyAlias {
		return false
	}
	idx, ok := n.pattern.varIndex(variable)
	if !ok {
		return false
	}
	return n.pattern.isVarAlias(idx, n.valueAt(idx))
}

// IsCanonical reports whether n is non-zero and contains neither wildcards nor aliases.
func (n Name) IsCanonical() bool {
	if n.IsZero() {
		return false
	}
	return !n.HasWildcard() && !n.HasAlias()
}

// Canonical returns n's string representation if n is canonical.
// Zero names fail with [ErrNameEmpty]; names containing wildcards or aliases fail with [ErrNonCanonical].
func (n Name) Canonical() (string, error) {
	errCfg := n.effectiveErrCfg()
	if n.IsZero() {
		return "", errCfg.newError(ReasonNameEmpty, ErrNameEmpty, "Resource name must not be empty.", nil)
	}
	if err := n.checkCanonical(errCfg); err != nil {
		return "", err
	}
	return n.raw, nil
}

func (n Name) checkCanonical(errCfg errorConfig) error {
	for i := range n.varCount {
		val := n.valueAt(i)
		if val == WildcardID {
			return newNonCanonicalError(errCfg, n.pattern.varNames[i], "wildcard")
		}
		if n.pattern.isVarAlias(i, val) {
			return newNonCanonicalError(errCfg, n.pattern.varNames[i], "alias")
		}
	}
	return nil
}

// WithVariable returns a copy of n with variable replaced by canonical value, leaving n unmodified.
// Unknown variables or zero receivers fail with [ErrVariableMismatch]; wildcards and aliases fail
// with [ErrNonCanonical]; invalid ID values return [*aipstatus.Error].
func (n Name) WithVariable(variable, value string) (Name, error) {
	if n.IsZero() {
		return Name{}, fmt.Errorf("%w: variable %q not found", ErrVariableMismatch, variable)
	}
	idx, ok := n.pattern.varIndex(variable)
	if !ok {
		return Name{}, fmt.Errorf("%w: unknown variable %q", ErrVariableMismatch, variable)
	}

	errCfg := n.effectiveErrCfg()
	if err := n.pattern.validateVarForFormat(idx, value, false, false, errCfg); err != nil {
		return Name{}, err
	}

	oldSpan := n.spanAt(idx)
	newRaw := n.raw[:oldSpan.start] + value + n.raw[oldSpan.end:]
	delta := len(value) - (oldSpan.end - oldSpan.start)

	out := Name{
		pattern:      n.pattern,
		descriptor:   n.descriptor,
		raw:          newRaw,
		relStart:     n.relStart,
		patternIndex: n.patternIndex,
		varCount:     n.varCount,
		inlineVars:   n.inlineVars,
	}
	if len(n.overflowVars) > 0 {
		out.overflowVars = make([]varSpan, len(n.overflowVars))
		copy(out.overflowVars, n.overflowVars)
	}

	setNameSpan(&out, idx, varSpan{
		start: oldSpan.start,
		end:   oldSpan.start + len(value),
	})
	for j := idx + 1; j < n.varCount; j++ {
		s := n.spanAt(j)
		setNameSpan(&out, j, varSpan{
			start: s.start + delta,
			end:   s.end + delta,
		})
	}

	return out, nil
}

// SplitFullName splits a full resource name of the form "//{service}/{relative}" into its
// validated lowercase DNS service name and non-empty relative suffix without leading '/'.
// It returns ("", "", false) if raw does not have that structure.
func SplitFullName(raw string) (string, string, bool) {
	if !strings.HasPrefix(raw, "//") {
		return "", "", false
	}
	rest := raw[2:]
	slash := strings.IndexByte(rest, '/')
	if slash <= 0 {
		return "", "", false
	}
	service := rest[:slash]
	if !isValidServiceName(service) {
		return "", "", false
	}
	relative := rest[slash+1:]
	if relative == "" || relative[0] == '/' {
		return "", "", false
	}
	return service, relative, true
}

// JoinFullName validates service and relative (as a canonical relative resource name without
// wildcards) and joins them into "//{service}/{relative}".
// Validation failures return an [*aipstatus.Error] with code [aipstatus.CodeInvalidArgument].
func JoinFullName(service, relative string) (string, error) {
	var errCfg errorConfig
	if err := validateServiceForFormat(service, errCfg); err != nil {
		return "", err
	}
	if err := Validate(relative); err != nil {
		return "", err
	}
	return "//" + service + "/" + relative, nil
}

// Validate performs pattern-independent structural validation on raw under opts.
// It checks non-emptiness, UTF-8, Unicode NFC, slash structure, URI scheme rejection,
// leading collection identifier syntax, segment character rules, and full-name/wildcard options.
//
// Setting [ParseOptions.WildcardVariables] or passing invalid options or more than one
// [ParseOptions] returns a plain error wrapping [ErrInvalidOption]; input validation failures
// return an [*aipstatus.Error] with code [aipstatus.CodeInvalidArgument].
func Validate(raw string, opts ...ParseOptions) error {
	cfg, err := buildParseConfig(opts)
	if err != nil {
		return err
	}
	if len(cfg.wildcardVars) > 0 {
		return fmt.Errorf("%w: WildcardVariables is not supported by Validate", ErrInvalidOption)
	}

	relStart, err := prepareRawForParse(raw, &cfg, cfg.errCfg, true)
	if err != nil {
		return err
	}

	rel := raw[relStart:]
	if nonASCII := firstNonASCII(rel); nonASCII < len(rel) {
		if !isNormalizedNFC(rel[max(0, nonASCII-1):]) {
			return cfg.errCfg.newError(ReasonNameNotNFC, ErrNameNotNFC, "Resource name must be in Unicode Normalization Form C.", nil)
		}
	}

	return validatePlainRelative(rel, &cfg)
}

func validatePlainRelative(rel string, cfg *parseConfig) error {
	segIndex := 0
	pos := 0

	for pos < len(rel) {
		slash := strings.IndexByte(rel[pos:], '/')
		var seg string
		var isLast bool
		if slash < 0 {
			seg = rel[pos:]
			pos = len(rel)
			isLast = true
		} else {
			seg = rel[pos : pos+slash]
			pos += slash + 1
		}

		if segIndex == 0 {
			if !isValidLowerCamelASCII(seg) {
				return newNameFormatError(cfg.errCfg, constraintInvalidCollect, "Resource name must start with a valid collection identifier.")
			}
			segIndex++
			continue
		}

		if seg == WildcardID {
			allowed := cfg.allowWildcards || (cfg.allowParentWildcards && !isLast)
			if !allowed {
				return newWildcardNotAllowedError(cfg.errCfg, "")
			}
			segIndex++
			continue
		}

		if err := validateUnrestrictedID(seg, false, cfg.errCfg, true); err != nil {
			return err
		}
		segIndex++
	}

	if segIndex < 2 {
		return newNameFormatError(cfg.errCfg, constraintPatternMismatch, "Resource name must contain at least a collection and resource ID.")
	}
	return nil
}
