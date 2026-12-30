package lifecycle

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/AndreiCocan/golang-aip/filtering"
	"github.com/AndreiCocan/golang-aip/resourcename"
)

// PurgeRequest captures the client parameters of a criteria-based bulk purge operation.
type PurgeRequest struct {
	// Parent is the optional parent resource name (or wildcard parent such as "publishers/-").
	Parent string
	// Filter is the required filter expression selecting resources to purge, or "*" when opted in.
	Filter string
	// Force controls whether the purge executes (true) or runs as a dry-run preview (false).
	Force bool
}

// PurgeResult carries the count and optional dry-run sample returned by a purge operation.
type PurgeResult struct {
	// PurgeCount is the number of resources deleted (when Force is true) or matched for deletion (when Force is false).
	PurgeCount int32
	// PurgeSample is a bounded sample of matched resource names populated only when Force is false.
	PurgeSample []string
}

// PurgePlan is an immutable, validated execution plan constructed by [PlanPurge].
// PurgePlan values are safe for concurrent read access.
type PurgePlan struct {
	valid         bool
	parent        string
	parentName    resourcename.Name
	filter        *filtering.Filter
	wildcardAll   bool
	force         bool
	maxSampleSize int
}

// Parent returns the raw parent string from the planned [PurgeRequest].
func (p PurgePlan) Parent() string {
	return p.parent
}

// ParentName returns the parsed parent [resourcename.Name] when [PurgeOptions.ParentPattern]
// was configured, or the zero [resourcename.Name] otherwise.
func (p PurgePlan) ParentName() resourcename.Name {
	return p.parentName
}

// Filter returns the compiled [filtering.Filter] for the purge criteria, or nil when
// [PurgePlan.IsWildcardAll] is true or p is the zero value.
func (p PurgePlan) Filter() *filtering.Filter {
	return p.filter
}

// IsWildcardAll reports whether the plan represents an explicit "*" purge-all filter.
func (p PurgePlan) IsWildcardAll() bool {
	return p.wildcardAll
}

// Force reports whether the plan will execute deletion rather than previewing a dry run.
func (p PurgePlan) Force() bool {
	return p.force
}

// IsDryRun reports whether the plan is a dry-run preview (the inverse of [PurgePlan.Force]).
func (p PurgePlan) IsDryRun() bool {
	return !p.force
}

// MaxSampleSize returns the maximum sample size configured for dry-run previews.
func (p PurgePlan) MaxSampleSize() int {
	return p.maxSampleSize
}

// BuildResult validates count and constructs a [PurgeResult] respecting p's force mode and sample cap.
//
// Negative counts fail with [ErrInvalidPurgeResult]. When p.Force() is true, PurgeSample is
// always cleared regardless of sample. When p.Force() is false, sample is cloned and truncated
// to p.MaxSampleSize() (defaulting to [DefaultMaxPurgeSample] on a zero-value plan).
func (p PurgePlan) BuildResult(count int32, sample []string) (PurgeResult, error) {
	if count < 0 {
		return PurgeResult{}, fmt.Errorf("%w: purge count must not be negative", ErrInvalidPurgeResult)
	}
	if p.force {
		return PurgeResult{PurgeCount: count}, nil
	}
	limit := p.maxSampleSize
	if limit <= 0 {
		limit = DefaultMaxPurgeSample
	}
	if len(sample) == 0 {
		return PurgeResult{PurgeCount: count}, nil
	}
	n := min(len(sample), limit)
	return PurgeResult{
		PurgeCount:  count,
		PurgeSample: slices.Clone(sample[:n]),
	}, nil
}

// PurgeOptions configures [PlanPurge].
// The zero value disallows wildcard "*" filters and wildcard parents, uses
// [DefaultMaxPurgeSample], and uses [DefaultErrorDomain].
type PurgeOptions struct {
	// AllowPurgeAll permits the explicit wildcard filter "*" to match all resources.
	AllowPurgeAll bool
	// MaxSampleSize overrides [DefaultMaxPurgeSample] when positive. Negative values fail with [ErrInvalidOption].
	MaxSampleSize int
	// ParentPattern requires PurgeRequest.Parent to match this pattern and populates [PurgePlan.ParentName] when non-nil.
	ParentPattern *resourcename.Pattern
	// AllowWildcardParent allows wildcard ("-") segments in PurgeRequest.Parent.
	AllowWildcardParent bool
	// FilterOptions forwards [filtering.ParseOptions] to [filtering.Schema.Parse].
	FilterOptions filtering.ParseOptions
	// ErrorDomain overrides [DefaultErrorDomain] when non-empty.
	ErrorDomain string
	// Field attaches a single [aipstatus.FieldViolation] to structured errors when non-empty.
	Field string
}

type purgeConfig struct {
	errCfg              errorConfig
	allowPurgeAll       bool
	allowWildcardParent bool
	parentPattern       *resourcename.Pattern
	filterOpts          filtering.ParseOptions
	maxSampleSize       int
}

func resolvePurgeConfig(opts []PurgeOptions) (purgeConfig, error) {
	if len(opts) > 1 {
		return purgeConfig{}, fmt.Errorf("%w: at most one PurgeOptions may be provided", ErrInvalidOption)
	}
	cfg := purgeConfig{maxSampleSize: DefaultMaxPurgeSample}
	if len(opts) == 0 {
		return cfg, nil
	}
	o := opts[0]
	if o.MaxSampleSize < 0 {
		return purgeConfig{}, fmt.Errorf("%w: max sample size must not be negative", ErrInvalidOption)
	}
	if o.MaxSampleSize > 0 {
		cfg.maxSampleSize = o.MaxSampleSize
	}
	errCfg, err := buildErrorConfig(o.ErrorDomain, o.Field)
	if err != nil {
		return purgeConfig{}, err
	}
	cfg.errCfg = errCfg
	cfg.allowPurgeAll = o.AllowPurgeAll
	cfg.allowWildcardParent = o.AllowWildcardParent
	cfg.parentPattern = o.ParentPattern
	cfg.filterOpts = o.FilterOptions
	return cfg, nil
}

func validatePurgeParent(parent string, cfg purgeConfig) (resourcename.Name, error) {
	if cfg.parentPattern == nil && parent == "" {
		return resourcename.Name{}, nil
	}
	parseOpts := resourcename.ParseOptions{
		ErrorDomain:    cfg.errCfg.effectiveDomain(),
		Field:          cfg.errCfg.field,
		AllowWildcards: cfg.allowWildcardParent,
		AllowFullName:  strings.HasPrefix(parent, "//"),
	}
	if cfg.parentPattern != nil {
		return cfg.parentPattern.Parse(parent, parseOpts)
	}
	if err := resourcename.Validate(parent, parseOpts); err != nil {
		return resourcename.Name{}, err
	}
	return resourcename.Name{}, nil
}

// PlanPurge validates req against schema and opts and returns an immutable [PurgePlan].
//
// A nil schema fails with [filtering.ErrInvalidSchema]; invalid options or passing more
// than one [PurgeOptions] fail with [ErrInvalidOption]. Empty or whitespace-only filters
// always fail with [aipstatus.CodeInvalidArgument] wrapping [ErrPurgeFilterEmpty].
// The wildcard filter "*" fails with [ErrPurgeAllNotAllowed] unless
// [PurgeOptions.AllowPurgeAll] is true. All other filters are compiled with
// [filtering.Schema.Parse].
func PlanPurge(req PurgeRequest, schema *filtering.Schema, opts ...PurgeOptions) (PurgePlan, error) {
	cfg, err := resolvePurgeConfig(opts)
	if err != nil {
		return PurgePlan{}, err
	}

	if schema == nil {
		return PurgePlan{}, fmt.Errorf("%w: schema must not be nil", filtering.ErrInvalidSchema)
	}

	parentName, err := validatePurgeParent(req.Parent, cfg)
	if err != nil {
		return PurgePlan{}, err
	}

	trimmed := strings.TrimSpace(req.Filter)
	if trimmed == "" {
		return PurgePlan{}, cfg.errCfg.invalidArgError(
			ReasonPurgeFilterEmpty,
			ErrPurgeFilterEmpty,
			"Purge filter must not be empty.",
			nil,
		)
	}

	if trimmed == "*" {
		if !cfg.allowPurgeAll {
			return PurgePlan{}, cfg.errCfg.invalidArgError(
				ReasonPurgeAllNotAllowed,
				ErrPurgeAllNotAllowed,
				"Wildcard filter '*' is not allowed for purge.",
				nil,
			)
		}
		return PurgePlan{
			valid:         true,
			parent:        req.Parent,
			parentName:    parentName,
			wildcardAll:   true,
			force:         req.Force,
			maxSampleSize: cfg.maxSampleSize,
		}, nil
	}

	filterOpts := cfg.filterOpts
	if filterOpts.ErrorDomain == "" {
		filterOpts.ErrorDomain = cfg.errCfg.effectiveDomain()
	}
	if filterOpts.Field == "" && cfg.errCfg.field != "" {
		filterOpts.Field = cfg.errCfg.field
	}

	compiled, err := schema.Parse(req.Filter, filterOpts)
	if err != nil {
		return PurgePlan{}, err
	}

	return PurgePlan{
		valid:         true,
		parent:        req.Parent,
		parentName:    parentName,
		filter:        compiled,
		force:         req.Force,
		maxSampleSize: cfg.maxSampleSize,
	}, nil
}

// ExecutePurge dispatches plan to either preview (when plan.Force() is false) or execute
// (when plan.Force() is true) and normalizes the result via [PurgePlan.BuildResult].
//
// When plan.Force() is false, execute is never called; when plan.Force() is true, preview
// is never called and [PurgeResult.PurgeSample] is guaranteed to be nil. Passing a nil ctx,
// zero/unplanned plan, or nil callback returns [ErrInvalidOption]; a cancelled ctx returns
// ctx.Err() before invoking either callback.
func ExecutePurge(
	ctx context.Context,
	plan PurgePlan,
	preview func(ctx context.Context, plan PurgePlan) (count int32, sample []string, err error),
	execute func(ctx context.Context, plan PurgePlan) (count int32, err error),
) (PurgeResult, error) {
	if ctx == nil {
		return PurgeResult{}, fmt.Errorf("%w: context must not be nil", ErrInvalidOption)
	}
	if !plan.valid {
		return PurgeResult{}, fmt.Errorf("%w: purge plan must be created by PlanPurge", ErrInvalidOption)
	}
	if preview == nil {
		return PurgeResult{}, fmt.Errorf("%w: preview callback must not be nil", ErrInvalidOption)
	}
	if execute == nil {
		return PurgeResult{}, fmt.Errorf("%w: execute callback must not be nil", ErrInvalidOption)
	}
	if err := ctx.Err(); err != nil {
		return PurgeResult{}, err
	}

	if !plan.force {
		count, sample, err := preview(ctx, plan)
		if err != nil {
			return PurgeResult{}, err
		}
		return plan.BuildResult(count, sample)
	}

	count, err := execute(ctx, plan)
	if err != nil {
		return PurgeResult{}, err
	}
	return plan.BuildResult(count, nil)
}
