package values

import (
	"cmp"
	"time"
)

// RangeOptions configures [NewRange], [MustNewRange], [NewInclusiveRange],
// and [MustNewInclusiveRange].
//
// The zero value permits empty half-open ranges (start == end), attaches no field
// violation, and uses [DefaultErrorDomain]. For [NewInclusiveRange], valid closed
// ranges [first, last] are always non-empty, so NonEmpty has no additional effect.
// Multiple structs merge left to right: boolean flags combine with logical OR,
// and non-empty Field and ErrorDomain strings validate and overwrite earlier values.
// Blank/invalid Field values or invalid ASCII ErrorDomain values fail with
// [ErrInvalidOption].
type RangeOptions struct {
	// NonEmpty rejects empty half-open ranges (start == end) in [NewRange] with [ErrInvalidRange].
	NonEmpty bool
	// Field attaches an [aipstatus.BadRequest] violation targeting Field on validation errors when non-empty.
	Field string
	// ErrorDomain overrides [DefaultErrorDomain] on validation errors when non-empty.
	ErrorDomain string
}

// IntervalOptions configures [NewInterval] and [MustNewInterval].
//
// The zero value permits unbounded zero endpoints and empty bounded intervals
// (start == end), attaches no field violation, and uses [DefaultErrorDomain].
// Multiple structs merge left to right: boolean flags combine with logical OR,
// and non-empty Field and ErrorDomain strings validate and overwrite earlier values.
// Blank/invalid Field values or invalid ASCII ErrorDomain values fail with
// [ErrInvalidOption].
type IntervalOptions struct {
	// Bounded requires both start and end timestamps to be non-zero.
	Bounded bool
	// NonEmpty rejects empty bounded intervals (start == end) with [ErrInvalidInterval].
	NonEmpty bool
	// Field attaches an [aipstatus.BadRequest] violation targeting Field on validation errors when non-empty.
	Field string
	// ErrorDomain overrides [DefaultErrorDomain] on validation errors when non-empty.
	ErrorDomain string
}

type rangeConfig struct {
	errCfg   errorConfig
	nonEmpty bool
}

func applyRangeOptions(cfg *rangeConfig, o RangeOptions) error {
	if o.NonEmpty {
		cfg.nonEmpty = true
	}
	if o.Field != "" {
		if err := applyFieldOption(&cfg.errCfg, o.Field); err != nil {
			return err
		}
	}
	if o.ErrorDomain != "" {
		if err := applyDomainOption(&cfg.errCfg, o.ErrorDomain); err != nil {
			return err
		}
	}
	return nil
}

func buildRangeConfig(opts []RangeOptions) (rangeConfig, error) {
	var cfg rangeConfig
	if len(opts) == 1 {
		if err := applyRangeOptions(&cfg, opts[0]); err != nil {
			return rangeConfig{}, err
		}
		return cfg, nil
	}
	for _, o := range opts {
		if err := applyRangeOptions(&cfg, o); err != nil {
			return rangeConfig{}, err
		}
	}
	return cfg, nil
}

type intervalConfig struct {
	errCfg   errorConfig
	bounded  bool
	nonEmpty bool
}

func applyIntervalOptions(cfg *intervalConfig, o IntervalOptions) error {
	if o.Bounded {
		cfg.bounded = true
	}
	if o.NonEmpty {
		cfg.nonEmpty = true
	}
	if o.Field != "" {
		if err := applyFieldOption(&cfg.errCfg, o.Field); err != nil {
			return err
		}
	}
	if o.ErrorDomain != "" {
		if err := applyDomainOption(&cfg.errCfg, o.ErrorDomain); err != nil {
			return err
		}
	}
	return nil
}

func buildIntervalConfig(opts []IntervalOptions) (intervalConfig, error) {
	var cfg intervalConfig
	if len(opts) == 1 {
		if err := applyIntervalOptions(&cfg, opts[0]); err != nil {
			return intervalConfig{}, err
		}
		return cfg, nil
	}
	for _, o := range opts {
		if err := applyIntervalOptions(&cfg, o); err != nil {
			return intervalConfig{}, err
		}
	}
	return cfg, nil
}

func isNaN[T cmp.Ordered](v T) bool {
	other := v
	return v != other
}

// Range is an immutable half-open range [start, end) of ordered values.
//
// Range values are comparable and safe for concurrent read access.
// The zero value represents an empty range at the zero value of T.
type Range[T cmp.Ordered] struct {
	start T
	end   T
}

// NewRange validates and constructs a half-open [Range] [start, end).
//
// NaN floating-point bounds and inverted bounds (start > end) fail with [ErrInvalidRange].
// When [RangeOptions.NonEmpty] is true, empty ranges (start == end) are also rejected.
// Invalid options return a plain error wrapping [ErrInvalidOption].
func NewRange[T cmp.Ordered](start, end T, opts ...RangeOptions) (Range[T], error) {
	cfg, err := buildRangeConfig(opts)
	if err != nil {
		return Range[T]{}, err
	}

	if isNaN(start) || isNaN(end) {
		return Range[T]{}, cfg.errCfg.newError(ReasonInvalidRange, ErrInvalidRange, "Range bounds must not be NaN.", nil)
	}
	if start > end {
		return Range[T]{}, cfg.errCfg.newError(ReasonInvalidRange, ErrInvalidRange, "Range start must not exceed end.", nil)
	}
	if cfg.nonEmpty && start == end {
		return Range[T]{}, cfg.errCfg.newError(ReasonInvalidRange, ErrInvalidRange, "Range must not be empty.", nil)
	}

	return Range[T]{start: start, end: end}, nil
}

// MustNewRange calls [NewRange] and panics if validation fails.
func MustNewRange[T cmp.Ordered](start, end T, opts ...RangeOptions) Range[T] {
	r, err := NewRange(start, end, opts...)
	if err != nil {
		panic(err)
	}
	return r
}

// Start returns the inclusive lower bound of r.
func (r Range[T]) Start() T {
	return r.start
}

// End returns the exclusive upper bound of r.
func (r Range[T]) End() T {
	return r.end
}

// IsEmpty reports whether r contains no values (start >= end or either bound is NaN).
func (r Range[T]) IsEmpty() bool {
	return isNaN(r.start) || isNaN(r.end) || r.start >= r.end
}

// Contains reports whether v lies within the half-open interval [start, end).
func (r Range[T]) Contains(v T) bool {
	if isNaN(v) || r.IsEmpty() {
		return false
	}
	return v >= r.start && v < r.end
}

// Overlaps reports whether r and other share at least one value.
// Abutting half-open ranges such as [0, 5) and [5, 10) do not overlap.
func (r Range[T]) Overlaps(other Range[T]) bool {
	if r.IsEmpty() || other.IsEmpty() {
		return false
	}
	return r.start < other.end && other.start < r.end
}

// InclusiveRange is an immutable closed range [first, last] of ordered values.
//
// InclusiveRange values are comparable and safe for concurrent read access.
type InclusiveRange[T cmp.Ordered] struct {
	first T
	last  T
}

// NewInclusiveRange validates and constructs a closed [InclusiveRange] [first, last].
//
// NaN floating-point bounds and inverted bounds (first > last) fail with [ErrInvalidRange].
// Invalid options return a plain error wrapping [ErrInvalidOption].
func NewInclusiveRange[T cmp.Ordered](first, last T, opts ...RangeOptions) (InclusiveRange[T], error) {
	cfg, err := buildRangeConfig(opts)
	if err != nil {
		return InclusiveRange[T]{}, err
	}

	if isNaN(first) || isNaN(last) {
		return InclusiveRange[T]{}, cfg.errCfg.newError(ReasonInvalidRange, ErrInvalidRange, "Inclusive range bounds must not be NaN.", nil)
	}
	if first > last {
		return InclusiveRange[T]{}, cfg.errCfg.newError(ReasonInvalidRange, ErrInvalidRange, "Inclusive range first must not exceed last.", nil)
	}

	return InclusiveRange[T]{first: first, last: last}, nil
}

// MustNewInclusiveRange calls [NewInclusiveRange] and panics if validation fails.
func MustNewInclusiveRange[T cmp.Ordered](first, last T, opts ...RangeOptions) InclusiveRange[T] {
	r, err := NewInclusiveRange(first, last, opts...)
	if err != nil {
		panic(err)
	}
	return r
}

// First returns the inclusive lower bound of r.
func (r InclusiveRange[T]) First() T {
	return r.first
}

// Last returns the inclusive upper bound of r.
func (r InclusiveRange[T]) Last() T {
	return r.last
}

// Contains reports whether v lies within the closed interval [first, last].
func (r InclusiveRange[T]) Contains(v T) bool {
	if isNaN(v) || isNaN(r.first) || isNaN(r.last) || r.first > r.last {
		return false
	}
	return v >= r.first && v <= r.last
}

// Overlaps reports whether r and other share at least one value, including shared endpoints.
func (r InclusiveRange[T]) Overlaps(other InclusiveRange[T]) bool {
	if isNaN(r.first) || isNaN(r.last) || r.first > r.last {
		return false
	}
	if isNaN(other.first) || isNaN(other.last) || other.first > other.last {
		return false
	}
	return r.first <= other.last && other.first <= r.last
}

// Interval is an immutable half-open time interval [start, end) normalized to UTC
// with monotonic clock readings stripped for safe == comparison.
//
// A zero start represents an unbounded lower endpoint (-∞), and a zero end represents
// an unbounded upper endpoint (+∞). The zero value represents (-∞, +∞).
// Interval values are comparable and safe for concurrent read access.
type Interval struct {
	start time.Time
	end   time.Time
}

// NewInterval validates and constructs a half-open UTC [Interval] [start, end).
//
// Non-zero endpoints are normalized via [NormalizeTimestamp]. Zero endpoints represent
// unbounded ends unless [IntervalOptions.Bounded] is true. Inverted bounds (start > end)
// and, when [IntervalOptions.NonEmpty] is true, empty bounded intervals (start == end)
// fail with [ErrInvalidInterval]. Invalid options return a plain error wrapping
// [ErrInvalidOption].
func NewInterval(start, end time.Time, opts ...IntervalOptions) (Interval, error) {
	cfg, err := buildIntervalConfig(opts)
	if err != nil {
		return Interval{}, err
	}

	normStart := NormalizeTimestamp(start)
	normEnd := NormalizeTimestamp(end)

	if cfg.bounded && (normStart.IsZero() || normEnd.IsZero()) {
		return Interval{}, cfg.errCfg.newError(ReasonInvalidInterval, ErrInvalidInterval, "Interval must have non-zero start and end times.", nil)
	}
	if !normStart.IsZero() && !normEnd.IsZero() {
		if normStart.After(normEnd) {
			return Interval{}, cfg.errCfg.newError(ReasonInvalidInterval, ErrInvalidInterval, "Interval start time must not be after end time.", nil)
		}
		if cfg.nonEmpty && normStart.Equal(normEnd) {
			return Interval{}, cfg.errCfg.newError(ReasonInvalidInterval, ErrInvalidInterval, "Interval must not be empty.", nil)
		}
	}

	return Interval{
		start: normStart,
		end:   normEnd,
	}, nil
}

// MustNewInterval calls [NewInterval] and panics if validation fails.
func MustNewInterval(start, end time.Time, opts ...IntervalOptions) Interval {
	iv, err := NewInterval(start, end, opts...)
	if err != nil {
		panic(err)
	}
	return iv
}

// Start returns the inclusive UTC start time, or the zero [time.Time] if unbounded below.
func (iv Interval) Start() time.Time {
	return iv.start
}

// End returns the exclusive UTC end time, or the zero [time.Time] if unbounded above.
func (iv Interval) End() time.Time {
	return iv.end
}

// IsZero reports whether both start and end are zero (completely unbounded).
func (iv Interval) IsZero() bool {
	return iv.start.IsZero() && iv.end.IsZero()
}

// IsBounded reports whether both start and end are non-zero.
func (iv Interval) IsBounded() bool {
	return !iv.start.IsZero() && !iv.end.IsZero()
}

// IsEmpty reports whether iv is bounded and contains no instants (start >= end).
func (iv Interval) IsEmpty() bool {
	return iv.IsBounded() && !iv.start.Before(iv.end)
}

// Duration returns the elapsed duration between start and end and true if iv is bounded
// with start <= end, or (0, false) otherwise.
func (iv Interval) Duration() (time.Duration, bool) {
	if !iv.IsBounded() || iv.start.After(iv.end) {
		return 0, false
	}
	return iv.end.Sub(iv.start), true
}

// Contains reports whether non-zero timestamp t lies within [start, end).
// It returns false for the zero [time.Time] or an empty interval.
func (iv Interval) Contains(t time.Time) bool {
	if t.IsZero() || iv.IsEmpty() {
		return false
	}
	if !iv.start.IsZero() && t.Before(iv.start) {
		return false
	}
	if !iv.end.IsZero() && !t.Before(iv.end) {
		return false
	}
	return true
}

// Overlaps reports whether iv and other share at least one instant.
// Abutting half-open intervals such as [t1, t2) and [t2, t3) do not overlap.
func (iv Interval) Overlaps(other Interval) bool {
	if iv.IsEmpty() || other.IsEmpty() {
		return false
	}
	startBeforeOtherEnd := iv.start.IsZero() || other.end.IsZero() || iv.start.Before(other.end)
	otherStartBeforeEnd := other.start.IsZero() || iv.end.IsZero() || other.start.Before(iv.end)
	return startBeforeOtherEnd && otherStartBeforeEnd
}
