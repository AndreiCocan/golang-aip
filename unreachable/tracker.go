// Package unreachable tracks temporarily unavailable service-relative resource
// names during partial-success list operations with deduplication, segment-boundary
// ancestor subsumption, bounded up-scoping, per-response entry limits, sole-parent
// fail-all detection, and brownfield return_partial_success policy enforcement.
//
// [Tracker] is zero-value useful and safe for concurrent use across goroutines.
// Invalid [Config] values return plain errors wrapping [ErrInvalidOption],
// server-side invalid resource names wrap [ErrInvalidResourceName], client
// granularity rejections return [*aipstatus.Error] with
// [aipstatus.CodeInvalidArgument] wrapping [ErrPartialSuccessNotSupported],
// and fail-all or partial-success-disabled recordings return the supplied cause
// or an [*aipstatus.Error] with [aipstatus.CodeUnavailable].
package unreachable

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/resourcename"
)

const (
	// DefaultErrorDomain is the default [aipstatus.ErrorInfo] domain attached to status errors.
	DefaultErrorDomain = "github.com/AndreiCocan/golang-aip/unreachable"
	// DefaultMaxUnreachable is the default maximum number of unreachable resource names retained per response.
	DefaultMaxUnreachable = 100

	// ReasonPartialSuccessNotSupported is the [aipstatus.ErrorInfo] reason used when return_partial_success is rejected for a concrete parent request.
	ReasonPartialSuccessNotSupported = "PARTIAL_SUCCESS_NOT_SUPPORTED"
	// ReasonResourceUnreachable is the [aipstatus.ErrorInfo] reason used for [aipstatus.CodeUnavailable] fail-all errors.
	ReasonResourceUnreachable = "RESOURCE_UNREACHABLE"
)

var (
	// ErrInvalidOption reports that a [Config] field or [Tracker] receiver is invalid or conflicting.
	ErrInvalidOption = errors.New("unreachable: invalid option")
	// ErrInvalidResourceName reports that a recorded name is not a valid service-relative resource name or does not match configured patterns or descriptors.
	ErrInvalidResourceName = errors.New("unreachable: invalid resource name")
	// ErrSoleParentUnreachable is the internal cause attached when the request's sole parent or a covering ancestor is unreachable and no cause error was supplied.
	ErrSoleParentUnreachable = errors.New("unreachable: sole parent is unreachable")
	// ErrPartialSuccessDisabled is the internal cause attached when an unreachable resource is recorded with partial success disabled and no cause error was supplied.
	ErrPartialSuccessDisabled = errors.New("unreachable: partial success is disabled")
	// ErrPartialSuccessNotSupported is the internal cause attached when ReturnPartialSuccess is true for a concrete parent without AllowNonWildcardParent.
	ErrPartialSuccessNotSupported = errors.New("unreachable: partial success is not supported for this request")
)

// UpScopeFunc maps a service-relative resource name to a coarser enclosing
// service-relative resource name (for example, a child resource to its location,
// or a zonal location to its parent region). Returning ok=false stops up-scoping.
type UpScopeFunc func(name string) (ancestor string, ok bool)

// Config configures [NewTracker] and [MustNewTracker].
// The zero value constructs a tracker with [DefaultMaxUnreachable] and partial success enabled.
type Config struct {
	// Patterns restricts accepted unreachable names to those matching at least one pattern.
	// Patterns is defensively copied; nil or uninitialized elements fail with [ErrInvalidOption].
	Patterns []*resourcename.Pattern
	// Descriptors restricts accepted unreachable names to those matching at least one descriptor
	// or its parent patterns. Descriptors is defensively copied; nil or uninitialized elements fail
	// with [ErrInvalidOption].
	Descriptors []*resourcename.Descriptor
	// RequestParent sets the request's parent resource name (concrete or containing wildcard '-'
	// segments). Recording a resource that covers RequestParent fails the operation, and up-scoping
	// is bounded strictly below it. Invalid service-relative parent names fail with [ErrInvalidOption].
	RequestParent string
	// MaxUnreachable overrides [DefaultMaxUnreachable] when positive. Negative values or combining
	// a positive value with DisableMaxUnreachable fail with [ErrInvalidOption].
	MaxUnreachable int
	// DisableMaxUnreachable removes the per-response cap on retained unreachable resource names.
	// Cannot be combined with a positive MaxUnreachable.
	DisableMaxUnreachable bool
	// AllowNonWildcardParent permits ReturnPartialSuccess=true on requests targeting a concrete
	// (non-wildcard) RequestParent.
	AllowNonWildcardParent bool
	// ReturnPartialSuccess configures brownfield partial-success opt-in behavior when non-nil.
	// The pointed-to boolean is copied during [NewTracker]. When false, recording any unreachable
	// resource fails fast. When true with a concrete RequestParent and AllowNonWildcardParent false,
	// [NewTracker] returns an [*aipstatus.Error] wrapping [ErrPartialSuccessNotSupported].
	ReturnPartialSuccess *bool
	// UpScope configures an [UpScopeFunc] used to collapse multiple unreachable resources into a
	// coarser enclosing resource name when reaching UpScopeThreshold or exceeding MaxUnreachable.
	UpScope UpScopeFunc
	// UpScopeThreshold sets the group size at which UpScope eagerly collapses entries.
	// Must be 0 (disabled) or at least 2; values >= 2 require a non-nil UpScope.
	UpScopeThreshold int
	// ErrorDomain overrides [DefaultErrorDomain] when non-empty. Must be printable non-whitespace ASCII.
	ErrorDomain string
	// Field overrides the [aipstatus.BadRequest] field name used for [ErrPartialSuccessNotSupported]
	// errors (default "return_partial_success"). Must be valid UTF-8 and non-empty after trimming whitespace.
	Field string
}

type errorConfig struct {
	domain string
	field  string
}

func (c errorConfig) effectiveDomain() string {
	if c.domain != "" {
		return c.domain
	}
	return DefaultErrorDomain
}

func (c errorConfig) effectiveField(defaultField string) string {
	if c.field != "" {
		return c.field
	}
	return defaultField
}

func isValidErrorDomain(domain string) bool {
	if domain == "" {
		return false
	}
	for i := range len(domain) {
		b := domain[i]
		if b <= 0x20 || b >= 0x7f {
			return false
		}
	}
	return true
}

// Tracker collects deduplicated, service-relative unreachable resource names for a
// single list response with segment-boundary ancestor subsumption, optional bounded
// up-scoping, and per-response entry limits.
//
// The zero value is ready to use with [DefaultMaxUnreachable] and partial success
// enabled. Tracker methods are safe for concurrent use by multiple goroutines.
type Tracker struct {
	mu                     sync.Mutex
	requestParent          string
	requestParentSegs      []string
	partialSuccessDisabled bool
	patterns               []*resourcename.Pattern
	descriptors            []*resourcename.Descriptor
	maxUnreachable         int
	withoutMaxUnreachable  bool
	upScope                UpScopeFunc
	upScopeThreshold       int
	errCfg                 errorConfig
	entries                map[string]struct{}
	truncated              bool
}

func copyPatterns(patterns []*resourcename.Pattern) ([]*resourcename.Pattern, error) {
	if len(patterns) == 0 {
		return nil, nil
	}
	out := make([]*resourcename.Pattern, len(patterns))
	for i, p := range patterns {
		if p == nil || p.String() == "" {
			return nil, fmt.Errorf("%w: pattern at index %d must not be nil or uninitialized", ErrInvalidOption, i)
		}
		out[i] = p
	}
	return out, nil
}

func copyDescriptors(descriptors []*resourcename.Descriptor) ([]*resourcename.Descriptor, error) {
	if len(descriptors) == 0 {
		return nil, nil
	}
	out := make([]*resourcename.Descriptor, len(descriptors))
	for i, d := range descriptors {
		if d == nil || d.PatternCount() == 0 {
			return nil, fmt.Errorf("%w: descriptor at index %d must not be nil or uninitialized", ErrInvalidOption, i)
		}
		out[i] = d
	}
	return out, nil
}

func validateTrackerConfig(cfg Config) (errorConfig, []*resourcename.Pattern, []*resourcename.Descriptor, error) {
	var errCfg errorConfig
	if cfg.ErrorDomain != "" {
		if !isValidErrorDomain(cfg.ErrorDomain) {
			return errorConfig{}, nil, nil, fmt.Errorf("%w: error domain must be non-empty printable non-whitespace ASCII", ErrInvalidOption)
		}
		errCfg.domain = cfg.ErrorDomain
	}
	if cfg.Field != "" {
		if !utf8.ValidString(cfg.Field) || strings.TrimSpace(cfg.Field) == "" {
			return errorConfig{}, nil, nil, fmt.Errorf("%w: field must be non-empty valid UTF-8", ErrInvalidOption)
		}
		errCfg.field = cfg.Field
	}

	if cfg.RequestParent != "" {
		if err := resourcename.Validate(cfg.RequestParent, resourcename.ParseOptions{AllowWildcards: true}); err != nil {
			return errorConfig{}, nil, nil, fmt.Errorf("%w: invalid request parent %q: %v", ErrInvalidOption, cfg.RequestParent, err)
		}
	}

	patterns, err := copyPatterns(cfg.Patterns)
	if err != nil {
		return errorConfig{}, nil, nil, err
	}
	descriptors, err := copyDescriptors(cfg.Descriptors)
	if err != nil {
		return errorConfig{}, nil, nil, err
	}

	if cfg.MaxUnreachable < 0 {
		return errorConfig{}, nil, nil, fmt.Errorf("%w: max unreachable must not be negative", ErrInvalidOption)
	}
	if cfg.MaxUnreachable > 0 && cfg.DisableMaxUnreachable {
		return errorConfig{}, nil, nil, fmt.Errorf("%w: MaxUnreachable cannot be combined with DisableMaxUnreachable", ErrInvalidOption)
	}
	if cfg.UpScopeThreshold < 0 || cfg.UpScopeThreshold == 1 {
		return errorConfig{}, nil, nil, fmt.Errorf("%w: up-scope threshold must be 0 or at least 2", ErrInvalidOption)
	}
	if cfg.UpScopeThreshold >= 2 && cfg.UpScope == nil {
		return errorConfig{}, nil, nil, fmt.Errorf("%w: UpScopeThreshold requires UpScope", ErrInvalidOption)
	}

	return errCfg, patterns, descriptors, nil
}

// NewTracker validates cfg and constructs a [*Tracker].
// Patterns, Descriptors, and *ReturnPartialSuccess in cfg are defensively copied.
//
// Invalid configuration fields return a plain error wrapping [ErrInvalidOption].
// Setting ReturnPartialSuccess to true with a concrete RequestParent and
// AllowNonWildcardParent false returns an [*aipstatus.Error] with code
// [aipstatus.CodeInvalidArgument] wrapping [ErrPartialSuccessNotSupported].
func NewTracker(cfg Config) (*Tracker, error) {
	errCfg, patterns, descriptors, err := validateTrackerConfig(cfg)
	if err != nil {
		return nil, err
	}

	var parentSegs []string
	if cfg.RequestParent != "" {
		parentSegs = strings.Split(cfg.RequestParent, "/")
	}

	returnPartialSet := cfg.ReturnPartialSuccess != nil
	returnPartial := returnPartialSet && *cfg.ReturnPartialSuccess

	if returnPartial && cfg.RequestParent != "" && !cfg.AllowNonWildcardParent && !hasWildcardSegment(parentSegs) {
		field := errCfg.effectiveField("return_partial_success")
		msg := "Partial success is only supported for cross-collection wildcard parent requests."
		return nil, aipstatus.MustNew(
			aipstatus.CodeInvalidArgument,
			msg,
			aipstatus.ErrorInfo{
				Reason: ReasonPartialSuccessNotSupported,
				Domain: errCfg.effectiveDomain(),
			},
			aipstatus.Options{
				Cause: ErrPartialSuccessNotSupported,
				Details: []aipstatus.Detail{
					aipstatus.BadRequest{
						FieldViolations: []aipstatus.FieldViolation{
							{
								Field:       field,
								Description: msg,
								Reason:      ReasonPartialSuccessNotSupported,
							},
						},
					},
				},
			},
		)
	}

	return &Tracker{
		requestParent:          cfg.RequestParent,
		requestParentSegs:      parentSegs,
		partialSuccessDisabled: returnPartialSet && !returnPartial,
		patterns:               patterns,
		descriptors:            descriptors,
		maxUnreachable:         cfg.MaxUnreachable,
		withoutMaxUnreachable:  cfg.DisableMaxUnreachable,
		upScope:                cfg.UpScope,
		upScopeThreshold:       cfg.UpScopeThreshold,
		errCfg:                 errCfg,
	}, nil
}

// MustNewTracker calls [NewTracker] and panics with the returned error on failure.
func MustNewTracker(cfg Config) *Tracker {
	t, err := NewTracker(cfg)
	if err != nil {
		panic(err)
	}
	return t
}

// Record validates and records an unreachable service-relative resource name along
// with the optional backend error cause.
//
// Invalid or unmatched names fail with a plain error wrapping [ErrInvalidResourceName].
// When partial success is disabled or when name covers the configured RequestParent,
// Record returns cause if non-nil, or an [*aipstatus.Error] with [aipstatus.CodeUnavailable]
// wrapping [ErrPartialSuccessDisabled] or [ErrSoleParentUnreachable].
// Calling Record on a nil receiver wraps [ErrInvalidOption].
func (t *Tracker) Record(name string, cause error) error {
	if t == nil {
		return fmt.Errorf("%w: nil tracker", ErrInvalidOption)
	}
	if err := t.validateName(name); err != nil {
		return err
	}
	if t.partialSuccessDisabled {
		if cause != nil {
			return cause
		}
		return t.newUnavailableError(name, ErrPartialSuccessDisabled, fmt.Sprintf("Resource %q is unreachable.", name))
	}
	if len(t.requestParentSegs) > 0 && coversRequestParent(name, t.requestParentSegs) {
		if cause != nil {
			return cause
		}
		return t.newUnavailableError(name, ErrSoleParentUnreachable, fmt.Sprintf("Parent resource %q is unreachable.", name))
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	if t.entries == nil {
		t.entries = make(map[string]struct{})
	}
	if _, exists := t.entries[name]; exists {
		return nil
	}
	var subsumed []string
	for existing := range t.entries {
		if isSegmentPrefix(existing, name) {
			return nil
		}
		if isSegmentPrefix(name, existing) {
			subsumed = append(subsumed, existing)
		}
	}
	if len(subsumed) > 0 {
		for _, child := range subsumed {
			delete(t.entries, child)
		}
		t.entries[name] = struct{}{}
		t.applyThresholdUpScopeLocked()
		return nil
	}

	limit := t.effectiveMaxUnreachable()
	if limit == 0 || len(t.entries) < limit {
		t.entries[name] = struct{}{}
		t.applyThresholdUpScopeLocked()
		return nil
	}

	if t.upScope == nil {
		t.truncated = true
		return nil
	}

	t.entries[name] = struct{}{}
	t.applyThresholdUpScopeLocked()
	if len(t.entries) > limit {
		t.applyOverflowUpScopeLocked(limit)
	}
	if len(t.entries) > limit {
		delete(t.entries, name)
		t.truncated = true
	}
	return nil
}

// Add records an unreachable service-relative resource name without an underlying cause.
// It is equivalent to calling [Tracker.Record](name, nil).
func (t *Tracker) Add(name string) error {
	return t.Record(name, nil)
}

// List returns a newly allocated slice containing the recorded unreachable resource
// names, or nil if no resources have been recorded or t is nil.
// Returned names represent an unordered set; callers must not rely on semantic ordering.
func (t *Tracker) List() []string {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	if len(t.entries) == 0 {
		return nil
	}
	out := make([]string, 0, len(t.entries))
	for name := range t.entries {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// Len returns the number of currently tracked unreachable resource names, or 0 if t is nil.
func (t *Tracker) Len() int {
	if t == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.entries)
}

// Empty reports whether no unreachable resource names are tracked, or true if t is nil.
func (t *Tracker) Empty() bool {
	return t.Len() == 0
}

// Truncated reports whether one or more unreachable resource names were dropped because
// the tracker reached its maximum entry limit even after up-scoping.
func (t *Tracker) Truncated() bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.truncated
}

// Reset clears all recorded unreachable resource names and resets the truncated flag
// while preserving configuration. Calling Reset on a nil receiver is a no-op.
func (t *Tracker) Reset() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	clear(t.entries)
	t.truncated = false
}

func (t *Tracker) effectiveMaxUnreachable() int {
	if t.withoutMaxUnreachable {
		return 0
	}
	if t.maxUnreachable > 0 {
		return t.maxUnreachable
	}
	return DefaultMaxUnreachable
}

func (t *Tracker) validateName(name string) error {
	if len(t.patterns) == 0 && len(t.descriptors) == 0 {
		if err := resourcename.Validate(name); err != nil {
			return fmt.Errorf("%w: %q: %v", ErrInvalidResourceName, name, err)
		}
		return nil
	}
	for _, p := range t.patterns {
		if p.Match(name) {
			return nil
		}
	}
	for _, d := range t.descriptors {
		if d.Match(name) || d.MatchParent(name) {
			return nil
		}
	}
	return fmt.Errorf("%w: %q does not match any configured pattern or descriptor", ErrInvalidResourceName, name)
}

func (t *Tracker) newUnavailableError(name string, cause error, message string) error {
	return aipstatus.MustNew(
		aipstatus.CodeUnavailable,
		message,
		aipstatus.ErrorInfo{
			Reason: ReasonResourceUnreachable,
			Domain: t.errCfg.effectiveDomain(),
			Metadata: map[string]string{
				"resource": name,
			},
		},
		aipstatus.Options{
			Cause: cause,
			Details: []aipstatus.Detail{
				aipstatus.ResourceInfo{
					ResourceName: name,
				},
			},
		},
	)
}

func (t *Tracker) eligibleAncestor(name string) (string, bool) {
	if t.upScope == nil {
		return "", false
	}
	anc, ok := t.upScope(name)
	if !ok || anc == "" || anc == name {
		return "", false
	}
	if t.validateName(anc) != nil {
		return "", false
	}
	if len(t.requestParentSegs) > 0 && coversRequestParent(anc, t.requestParentSegs) {
		return "", false
	}
	return anc, true
}

func (t *Tracker) applyThresholdUpScopeLocked() {
	if t.upScope == nil || t.upScopeThreshold <= 1 {
		return
	}
	const maxIterations = 64
	for range maxIterations {
		groups, candidates := t.collectThresholdCandidatesLocked()
		if len(candidates) == 0 {
			return
		}
		if !t.collapseThresholdCandidatesLocked(groups, candidates) {
			return
		}
	}
}

func (t *Tracker) collectThresholdCandidatesLocked() (map[string][]string, []string) {
	groups := make(map[string][]string)
	for entry := range t.entries {
		anc, ok := t.eligibleAncestor(entry)
		if !ok {
			continue
		}
		groups[anc] = append(groups[anc], entry)
	}
	var candidates []string
	for anc, members := range groups {
		if t.effectiveGroupCountLocked(anc, members) >= t.upScopeThreshold {
			candidates = append(candidates, anc)
		}
	}
	slices.Sort(candidates)
	return groups, candidates
}

func (t *Tracker) effectiveGroupCountLocked(anc string, members []string) int {
	count := 0
	for _, m := range members {
		if _, ok := t.entries[m]; ok {
			count++
		}
	}
	if count == 0 {
		return 0
	}
	if _, exists := t.entries[anc]; exists {
		count++
	}
	return count
}

func (t *Tracker) collapseThresholdCandidatesLocked(groups map[string][]string, candidates []string) bool {
	changed := false
	for _, anc := range candidates {
		members := groups[anc]
		if t.effectiveGroupCountLocked(anc, members) < t.upScopeThreshold {
			continue
		}
		t.collapseIntoAncestorLocked(anc, members)
		changed = true
	}
	return changed
}

type overflowCandidate struct {
	members  []string
	maxDepth int
	reduces  int
}

func (t *Tracker) applyOverflowUpScopeLocked(limit int) {
	if t.upScope == nil {
		return
	}
	for len(t.entries) > limit {
		bestAnc, members := t.findBestOverflowAncestorLocked()
		if bestAnc == "" {
			return
		}
		t.collapseIntoAncestorLocked(bestAnc, members)
	}
}

func (t *Tracker) findBestOverflowAncestorLocked() (string, []string) {
	candidates := t.collectOverflowCandidatesLocked()
	var bestAnc string
	var best *overflowCandidate
	for anc, c := range candidates {
		c.reduces = len(c.members) - 1
		if _, exists := t.entries[anc]; exists {
			c.reduces = len(c.members)
		}
		if c.reduces < 1 {
			continue
		}
		if isBetterOverflowCandidate(anc, c, bestAnc, best) {
			bestAnc = anc
			best = c
		}
	}
	if best == nil {
		return "", nil
	}
	return bestAnc, best.members
}

func (t *Tracker) collectOverflowCandidatesLocked() map[string]*overflowCandidate {
	const maxHops = 16
	candidates := make(map[string]*overflowCandidate)
	for entry := range t.entries {
		visited := map[string]struct{}{entry: {}}
		cur := entry
		for depth := 1; depth <= maxHops; depth++ {
			anc, ok := t.eligibleAncestor(cur)
			if !ok {
				break
			}
			if _, seen := visited[anc]; seen {
				break
			}
			visited[anc] = struct{}{}
			c, exists := candidates[anc]
			if !exists {
				c = &overflowCandidate{}
				candidates[anc] = c
			}
			c.members = append(c.members, entry)
			if depth > c.maxDepth {
				c.maxDepth = depth
			}
			cur = anc
		}
	}
	return candidates
}

func isBetterOverflowCandidate(anc string, c *overflowCandidate, bestAnc string, best *overflowCandidate) bool {
	if best == nil {
		return true
	}
	if c.maxDepth != best.maxDepth {
		return c.maxDepth < best.maxDepth
	}
	if c.reduces != best.reduces {
		return c.reduces > best.reduces
	}
	return anc < bestAnc
}

func (t *Tracker) collapseIntoAncestorLocked(anc string, members []string) {
	for _, m := range members {
		delete(t.entries, m)
	}
	for existing := range t.entries {
		if isSegmentPrefix(existing, anc) {
			return
		}
	}
	for existing := range t.entries {
		if isSegmentPrefix(anc, existing) {
			delete(t.entries, existing)
		}
	}
	t.entries[anc] = struct{}{}
}

func hasWildcardSegment(segs []string) bool {
	return slices.Contains(segs, resourcename.WildcardID)
}

func isSegmentPrefix(prefix, target string) bool {
	return len(target) > len(prefix) && target[len(prefix)] == '/' && strings.HasPrefix(target, prefix)
}

func coversRequestParent(candidate string, reqSegs []string) bool {
	if len(reqSegs) == 0 {
		return false
	}
	i := 0
	for {
		if i >= len(reqSegs) {
			return false
		}
		slash := strings.IndexByte(candidate, '/')
		if slash < 0 {
			return candidate == reqSegs[i]
		}
		if candidate[:slash] != reqSegs[i] {
			return false
		}
		candidate = candidate[slash+1:]
		i++
	}
}
