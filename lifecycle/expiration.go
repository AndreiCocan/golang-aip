package lifecycle

import (
	"fmt"
	"math"
	"time"

	"github.com/AndreiCocan/golang-aip/values"
)

const maxTTLSeconds = math.MaxInt64 / int64(time.Second)

// ExpirationInput carries the mutually exclusive expiration input fields of a request:
// either an absolute ExpireTime or a relative TTL duration.
// Set HasTTL to true when distinguishing an explicit zero TTL from an omitted TTL.
type ExpirationInput struct {
	// ExpireTime is an optional absolute expiration timestamp.
	ExpireTime time.Time
	// TTL is an optional relative time-to-live duration (input-only).
	TTL time.Duration
	// HasTTL indicates that TTL was explicitly provided even if its value is zero.
	HasTTL bool
}

// Expiration is the resolved output representation of a resource's expiration.
// Only ExpireTime is exposed on output; relative TTL values are always resolved to
// an absolute UTC ExpireTime. The zero value represents no expiration.
type Expiration struct {
	// ExpireTime is the resolved UTC expiration timestamp, or zero when the resource does not expire.
	ExpireTime time.Time
}

// IsSet reports whether e carries a non-zero expiration timestamp.
func (e Expiration) IsSet() bool {
	return !e.ExpireTime.IsZero()
}

// IsExpired reports whether e is set and now is at or after e.ExpireTime.
// Resources never expire before ExpireTime.
func (e Expiration) IsExpired(now time.Time) bool {
	return IsExpired(now, e.ExpireTime)
}

// RemainingTTL returns the positive duration remaining from now until e.ExpireTime,
// or 0 if e is unset or already expired at now.
func (e Expiration) RemainingTTL(now time.Time) time.Duration {
	return RemainingTTL(now, e.ExpireTime)
}

// IsExpired reports whether expireTime is non-zero and now is at or after expireTime.
// It always returns false when expireTime is zero or when now is strictly before expireTime.
func IsExpired(now, expireTime time.Time) bool {
	return !expireTime.IsZero() && !now.Before(expireTime)
}

// RemainingTTL returns the duration remaining from now until expireTime, or 0 if
// expireTime is zero or now is at or after expireTime.
func RemainingTTL(now, expireTime time.Time) time.Duration {
	if expireTime.IsZero() || !expireTime.After(now) {
		return 0
	}
	return expireTime.Sub(now)
}

// TTLOptions configures [FromTTLSeconds].
// The zero value requires strictly positive TTL seconds with no min or max bounds.
type TTLOptions struct {
	// MinTTL sets an inclusive minimum duration when positive. Negative values fail with [ErrInvalidOption].
	MinTTL time.Duration
	// MaxTTL sets an inclusive maximum duration when positive. Negative values or MinTTL > MaxTTL fail with [ErrInvalidOption].
	MaxTTL time.Duration
	// AllowZero permits a zero TTL.
	AllowZero bool
	// ErrorDomain overrides [DefaultErrorDomain] when non-empty.
	ErrorDomain string
	// Field attaches a single [aipstatus.FieldViolation] to structured errors when non-empty.
	Field string
}

// ExpirationOptions configures [ResolveExpiration].
// The zero value accepts optional future ExpireTime or positive TTL values with no bounds.
type ExpirationOptions struct {
	// DefaultTTL sets a fallback TTL when neither ExpireTime nor TTL is provided.
	// Mutually exclusive with RequireExpiration; negative values or values outside MinTTL..MaxTTL fail with [ErrInvalidOption].
	DefaultTTL time.Duration
	// RequireExpiration rejects requests that provide neither ExpireTime nor TTL with [ErrExpirationRequired].
	RequireExpiration bool
	// MinTTL sets an inclusive minimum duration for TTL and ExpireTime offsets when positive.
	// Mutually exclusive with AllowPastExpireTime.
	MinTTL time.Duration
	// MaxTTL sets an inclusive maximum duration for TTL and ExpireTime offsets when positive.
	MaxTTL time.Duration
	// AllowZeroTTL permits an explicit zero TTL and an ExpireTime equal to now.
	AllowZeroTTL bool
	// AllowPastExpireTime permits an explicit ExpireTime before now.
	AllowPastExpireTime bool
	// ErrorDomain overrides [DefaultErrorDomain] when non-empty.
	ErrorDomain string
	// Field attaches a single [aipstatus.FieldViolation] to structured errors when non-empty.
	Field string
}

type ttlConfig struct {
	errCfg       errorConfig
	hasMinTTL    bool
	minTTL       time.Duration
	hasMaxTTL    bool
	maxTTL       time.Duration
	allowZeroTTL bool
}

type expirationConfig struct {
	ttlConfig
	hasDefaultTTL       bool
	defaultTTL          time.Duration
	requireExpiration   bool
	allowPastExpireTime bool
}

func resolveTTLConfig(opts []TTLOptions) (ttlConfig, error) {
	if len(opts) > 1 {
		return ttlConfig{}, fmt.Errorf("%w: at most one TTLOptions may be provided", ErrInvalidOption)
	}
	if len(opts) == 0 {
		return ttlConfig{}, nil
	}
	o := opts[0]
	if o.MinTTL < 0 {
		return ttlConfig{}, fmt.Errorf("%w: minimum TTL must not be negative", ErrInvalidOption)
	}
	if o.MaxTTL < 0 {
		return ttlConfig{}, fmt.Errorf("%w: maximum TTL must not be negative", ErrInvalidOption)
	}
	errCfg, err := buildErrorConfig(o.ErrorDomain, o.Field)
	if err != nil {
		return ttlConfig{}, err
	}
	cfg := ttlConfig{
		errCfg:       errCfg,
		hasMinTTL:    o.MinTTL > 0,
		minTTL:       o.MinTTL,
		hasMaxTTL:    o.MaxTTL > 0,
		maxTTL:       o.MaxTTL,
		allowZeroTTL: o.AllowZero,
	}
	if cfg.hasMinTTL && cfg.hasMaxTTL && cfg.minTTL > cfg.maxTTL {
		return ttlConfig{}, fmt.Errorf("%w: minimum TTL must not exceed maximum TTL", ErrInvalidOption)
	}
	return cfg, nil
}

func resolveExpirationConfig(opts []ExpirationOptions) (expirationConfig, error) {
	if len(opts) > 1 {
		return expirationConfig{}, fmt.Errorf("%w: at most one ExpirationOptions may be provided", ErrInvalidOption)
	}
	if len(opts) == 0 {
		return expirationConfig{}, nil
	}
	o := opts[0]
	if o.DefaultTTL < 0 {
		return expirationConfig{}, fmt.Errorf("%w: default TTL must not be negative", ErrInvalidOption)
	}
	if o.MinTTL < 0 {
		return expirationConfig{}, fmt.Errorf("%w: minimum TTL must not be negative", ErrInvalidOption)
	}
	if o.MaxTTL < 0 {
		return expirationConfig{}, fmt.Errorf("%w: maximum TTL must not be negative", ErrInvalidOption)
	}
	errCfg, err := buildErrorConfig(o.ErrorDomain, o.Field)
	if err != nil {
		return expirationConfig{}, err
	}
	cfg := expirationConfig{
		ttlConfig: ttlConfig{
			errCfg:       errCfg,
			hasMinTTL:    o.MinTTL > 0,
			minTTL:       o.MinTTL,
			hasMaxTTL:    o.MaxTTL > 0,
			maxTTL:       o.MaxTTL,
			allowZeroTTL: o.AllowZeroTTL,
		},
		hasDefaultTTL:       o.DefaultTTL > 0,
		defaultTTL:          o.DefaultTTL,
		requireExpiration:   o.RequireExpiration,
		allowPastExpireTime: o.AllowPastExpireTime,
	}
	if cfg.hasMinTTL && cfg.hasMaxTTL && cfg.minTTL > cfg.maxTTL {
		return expirationConfig{}, fmt.Errorf("%w: minimum TTL must not exceed maximum TTL", ErrInvalidOption)
	}
	if cfg.hasDefaultTTL && cfg.requireExpiration {
		return expirationConfig{}, fmt.Errorf("%w: DefaultTTL and RequireExpiration are mutually exclusive", ErrInvalidOption)
	}
	if cfg.allowPastExpireTime && cfg.hasMinTTL {
		return expirationConfig{}, fmt.Errorf("%w: AllowPastExpireTime and MinTTL are mutually exclusive", ErrInvalidOption)
	}
	if cfg.hasDefaultTTL {
		if cfg.hasMinTTL && cfg.defaultTTL < cfg.minTTL {
			return expirationConfig{}, fmt.Errorf("%w: default TTL must not be less than minimum TTL", ErrInvalidOption)
		}
		if cfg.hasMaxTTL && cfg.defaultTTL > cfg.maxTTL {
			return expirationConfig{}, fmt.Errorf("%w: default TTL must not exceed maximum TTL", ErrInvalidOption)
		}
	}
	return cfg, nil
}

// ResolveExpiration validates in against now and resolves it into an output [Expiration]
// containing only a UTC-normalized ExpireTime.
//
// Providing both ExpireTime and TTL fails with [aipstatus.CodeInvalidArgument] wrapping
// [ErrExpirationConflict]. Relative TTL inputs are validated against bounds and added to now;
// absolute ExpireTime inputs are validated against now and any configured MinTTL or MaxTTL
// bounds. When neither input is set, DefaultTTL is applied if positive, RequireExpiration
// fails with [ErrExpirationRequired], and otherwise the zero [Expiration] is returned.
// Invalid or conflicting options or passing more than one [ExpirationOptions] return
// [ErrInvalidOption].
func ResolveExpiration(now time.Time, in ExpirationInput, opts ...ExpirationOptions) (Expiration, error) {
	cfg, err := resolveExpirationConfig(opts)
	if err != nil {
		return Expiration{}, err
	}

	if err := validateTimestampWithErrCfg(now, cfg.errCfg); err != nil {
		return Expiration{}, err
	}
	nowUTC := values.NormalizeTimestamp(now)

	hasExpireTime := !in.ExpireTime.IsZero()
	hasTTL := in.HasTTL || in.TTL != 0

	if hasExpireTime && hasTTL {
		return Expiration{}, cfg.errCfg.invalidArgError(
			ReasonExpirationConflict,
			ErrExpirationConflict,
			"Cannot specify both expire_time and ttl.",
			nil,
		)
	}

	if hasTTL {
		if err := validateTTLDuration(in.TTL, cfg.ttlConfig); err != nil {
			return Expiration{}, err
		}
		return resolveOffsetExpiration(nowUTC, in.TTL, "Computed expire_time exceeds valid timestamp range.", cfg)
	}

	if hasExpireTime {
		return resolveExpireTime(nowUTC, in.ExpireTime, cfg)
	}

	if cfg.hasDefaultTTL {
		return resolveOffsetExpiration(nowUTC, cfg.defaultTTL, "Computed default expire_time exceeds valid timestamp range.", cfg)
	}

	if cfg.requireExpiration {
		return Expiration{}, cfg.errCfg.invalidArgError(
			ReasonExpirationRequired,
			ErrExpirationRequired,
			"Expiration time or TTL is required.",
			nil,
		)
	}

	return Expiration{}, nil
}

func resolveOffsetExpiration(nowUTC time.Time, d time.Duration, overflowMsg string, cfg expirationConfig) (Expiration, error) {
	expireTime := values.NormalizeTimestamp(nowUTC.Add(d))
	if expireTime.Before(nowUTC) || !isValidRFC3339Year(expireTime) {
		return Expiration{}, cfg.errCfg.invalidArgError(
			ReasonInvalidExpireTime,
			ErrInvalidExpireTime,
			overflowMsg,
			nil,
		)
	}
	return Expiration{ExpireTime: expireTime}, nil
}

func resolveExpireTime(nowUTC, rawExpireTime time.Time, cfg expirationConfig) (Expiration, error) {
	if !isValidRFC3339Year(rawExpireTime) {
		return Expiration{}, cfg.errCfg.invalidArgError(
			ReasonInvalidExpireTime,
			ErrInvalidExpireTime,
			"Expiration time year must be between 0001 and 9999.",
			nil,
		)
	}
	expireTime := values.NormalizeTimestamp(rawExpireTime)
	if !cfg.allowPastExpireTime {
		if expireTime.Before(nowUTC) {
			return Expiration{}, cfg.errCfg.invalidArgError(
				ReasonInvalidExpireTime,
				ErrInvalidExpireTime,
				"Expiration time must not be in the past.",
				nil,
			)
		}
		if expireTime.Equal(nowUTC) && !cfg.allowZeroTTL {
			return Expiration{}, cfg.errCfg.invalidArgError(
				ReasonInvalidExpireTime,
				ErrInvalidExpireTime,
				"Expiration time must be in the future.",
				nil,
			)
		}
	}
	if cfg.hasMinTTL {
		minTime := nowUTC.Add(cfg.minTTL)
		if minTime.Before(nowUTC) || expireTime.Before(minTime) {
			return Expiration{}, cfg.errCfg.invalidArgError(
				ReasonInvalidExpireTime,
				ErrInvalidExpireTime,
				"Expiration time is sooner than the configured minimum TTL.",
				nil,
			)
		}
	}
	if cfg.hasMaxTTL {
		maxTime := nowUTC.Add(cfg.maxTTL)
		if !maxTime.Before(nowUTC) && expireTime.After(maxTime) {
			return Expiration{}, cfg.errCfg.invalidArgError(
				ReasonInvalidExpireTime,
				ErrInvalidExpireTime,
				"Expiration time exceeds the configured maximum TTL.",
				nil,
			)
		}
	}
	return Expiration{ExpireTime: expireTime}, nil
}

func validateTTLDuration(d time.Duration, cfg ttlConfig) error {
	if d < 0 {
		return cfg.errCfg.invalidArgError(ReasonInvalidTTL, ErrInvalidTTL, "TTL must not be negative.", nil)
	}
	if d == 0 && !cfg.allowZeroTTL {
		return cfg.errCfg.invalidArgError(ReasonInvalidTTL, ErrInvalidTTL, "TTL must be positive.", nil)
	}
	if cfg.hasMinTTL && d < cfg.minTTL {
		return cfg.errCfg.invalidArgError(ReasonInvalidTTL, ErrInvalidTTL, "TTL is shorter than the configured minimum.", nil)
	}
	if cfg.hasMaxTTL && d > cfg.maxTTL {
		return cfg.errCfg.invalidArgError(ReasonInvalidTTL, ErrInvalidTTL, "TTL exceeds the configured maximum.", nil)
	}
	return nil
}

// FromTTLSeconds safely converts an integer second count into an [ExpirationInput] with
// HasTTL set to true, rejecting negative values, values that would overflow [time.Duration],
// zero without [TTLOptions.AllowZero], and values outside configured MinTTL/MaxTTL bounds
// with [aipstatus.CodeInvalidArgument] wrapping [ErrInvalidTTL].
// Invalid options or passing more than one [TTLOptions] return [ErrInvalidOption].
func FromTTLSeconds(seconds int64, opts ...TTLOptions) (ExpirationInput, error) {
	cfg, err := resolveTTLConfig(opts)
	if err != nil {
		return ExpirationInput{}, err
	}
	if seconds < 0 {
		return ExpirationInput{}, cfg.errCfg.invalidArgError(ReasonInvalidTTL, ErrInvalidTTL, "TTL seconds must not be negative.", nil)
	}
	if seconds > maxTTLSeconds {
		return ExpirationInput{}, cfg.errCfg.invalidArgError(ReasonInvalidTTL, ErrInvalidTTL, "TTL seconds exceeds maximum representable duration.", nil)
	}
	d := time.Duration(seconds) * time.Second
	if err := validateTTLDuration(d, cfg); err != nil {
		return ExpirationInput{}, err
	}
	return ExpirationInput{TTL: d, HasTTL: true}, nil
}
