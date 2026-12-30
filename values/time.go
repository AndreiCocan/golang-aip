package values

import (
	"fmt"
	"time"
)

// TimestampOptions configures [ValidateTimestamp].
//
// The zero value rejects zero [time.Time] values, enforces RFC 3339 years
// 0001..9999, applies no minimum or maximum time bounds, attaches no field
// violation, and uses [DefaultErrorDomain].
// Multiple structs merge left to right: boolean flags combine with logical OR,
// non-zero Min and Max bounds overwrite earlier values, and non-empty Field and
// ErrorDomain strings validate and overwrite earlier values.
// Setting Min after Max, a blank/invalid Field, or an invalid ASCII ErrorDomain
// fails with [ErrInvalidOption].
type TimestampOptions struct {
	// AllowZero permits the zero [time.Time], bypassing Min and Max checks when the timestamp is zero.
	AllowZero bool
	// Min sets an inclusive lower bound on non-zero timestamps when non-zero.
	Min time.Time
	// Max sets an inclusive upper bound on non-zero timestamps when non-zero.
	Max time.Time
	// Field attaches an [aipstatus.BadRequest] violation targeting Field on validation errors when non-empty.
	Field string
	// ErrorDomain overrides [DefaultErrorDomain] on validation errors when non-empty.
	ErrorDomain string
}

// DurationOptions configures [ValidateDuration].
//
// The zero value rejects negative durations, applies no explicit Min or Max bounds,
// attaches no field violation, and uses [DefaultErrorDomain].
// Multiple structs merge left to right: boolean flags combine with logical OR,
// non-zero Min and Max bounds overwrite earlier values, and non-empty Field and
// ErrorDomain strings validate and overwrite earlier values.
// Setting a negative Min or Max without AllowNegative, setting Min > Max, or
// supplying a blank/invalid Field or invalid ASCII ErrorDomain fails with
// [ErrInvalidOption].
type DurationOptions struct {
	// AllowNegative permits negative durations and negative Min or Max bounds.
	AllowNegative bool
	// Min sets an inclusive lower bound when non-zero.
	Min time.Duration
	// Max sets an inclusive upper bound when non-zero.
	Max time.Duration
	// Field attaches an [aipstatus.BadRequest] violation targeting Field on validation errors when non-empty.
	Field string
	// ErrorDomain overrides [DefaultErrorDomain] on validation errors when non-empty.
	ErrorDomain string
}

// NormalizeTimestamp converts a non-zero timestamp to UTC and strips any monotonic clock reading.
// A zero [time.Time] is returned as the pure zero [time.Time].
func NormalizeTimestamp(t time.Time) time.Time {
	if t.IsZero() {
		return time.Time{}
	}
	return t.UTC().Round(0)
}

type timestampConfig struct {
	errCfg    errorConfig
	allowZero bool
	hasMin    bool
	hasMax    bool
	minTime   time.Time
	maxTime   time.Time
}

func applyTimestampOptions(cfg *timestampConfig, o TimestampOptions) error {
	if o.AllowZero {
		cfg.allowZero = true
	}
	if !o.Min.IsZero() {
		cfg.hasMin = true
		cfg.minTime = o.Min
	}
	if !o.Max.IsZero() {
		cfg.hasMax = true
		cfg.maxTime = o.Max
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

func buildTimestampConfig(opts []TimestampOptions) (timestampConfig, error) {
	var cfg timestampConfig
	if len(opts) == 1 {
		if err := applyTimestampOptions(&cfg, opts[0]); err != nil {
			return timestampConfig{}, err
		}
	} else if len(opts) > 1 {
		for _, o := range opts {
			if err := applyTimestampOptions(&cfg, o); err != nil {
				return timestampConfig{}, err
			}
		}
	}
	if cfg.hasMin && cfg.hasMax && cfg.minTime.After(cfg.maxTime) {
		return timestampConfig{}, fmt.Errorf("%w: minimum time must not be after maximum time", ErrInvalidOption)
	}
	return cfg, nil
}

// ValidateTimestamp checks that t is non-zero (unless [TimestampOptions.AllowZero] is true),
// falls within RFC 3339 years 0001..9999, and satisfies any configured [TimestampOptions.Min]
// and [TimestampOptions.Max] bounds.
//
// It returns a plain error wrapping [ErrInvalidOption] for invalid options, or an
// [*aipstatus.Error] wrapping [ErrInvalidTimestamp] on validation failure.
func ValidateTimestamp(t time.Time, opts ...TimestampOptions) error {
	cfg, err := buildTimestampConfig(opts)
	if err != nil {
		return err
	}

	if t.IsZero() {
		if cfg.allowZero {
			return nil
		}
		return cfg.errCfg.newError(ReasonInvalidTimestamp, ErrInvalidTimestamp, "Timestamp must not be zero.", nil)
	}

	year := t.UTC().Year()
	if year < 1 || year > 9999 {
		return cfg.errCfg.newError(ReasonInvalidTimestamp, ErrInvalidTimestamp, "Timestamp year must be between 0001 and 9999.", nil)
	}
	if cfg.hasMin && t.Before(cfg.minTime) {
		return cfg.errCfg.newError(ReasonInvalidTimestamp, ErrInvalidTimestamp, "Timestamp is before the configured minimum time.", nil)
	}
	if cfg.hasMax && t.After(cfg.maxTime) {
		return cfg.errCfg.newError(ReasonInvalidTimestamp, ErrInvalidTimestamp, "Timestamp is after the configured maximum time.", nil)
	}
	return nil
}

type durationConfig struct {
	errCfg        errorConfig
	allowNegative bool
	hasMin        bool
	hasMax        bool
	minDur        time.Duration
	maxDur        time.Duration
}

func applyDurationOptions(cfg *durationConfig, o DurationOptions) error {
	if o.AllowNegative {
		cfg.allowNegative = true
	}
	if o.Min != 0 {
		cfg.hasMin = true
		cfg.minDur = o.Min
	}
	if o.Max != 0 {
		cfg.hasMax = true
		cfg.maxDur = o.Max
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

func buildDurationConfig(opts []DurationOptions) (durationConfig, error) {
	var cfg durationConfig
	if len(opts) == 1 {
		if err := applyDurationOptions(&cfg, opts[0]); err != nil {
			return durationConfig{}, err
		}
	} else if len(opts) > 1 {
		for _, o := range opts {
			if err := applyDurationOptions(&cfg, o); err != nil {
				return durationConfig{}, err
			}
		}
	}
	if !cfg.allowNegative && ((cfg.hasMin && cfg.minDur < 0) || (cfg.hasMax && cfg.maxDur < 0)) {
		return durationConfig{}, fmt.Errorf("%w: negative duration bound requires AllowNegative", ErrInvalidOption)
	}
	if cfg.hasMin && cfg.hasMax && cfg.minDur > cfg.maxDur {
		return durationConfig{}, fmt.Errorf("%w: minimum duration must not exceed maximum duration", ErrInvalidOption)
	}
	return cfg, nil
}

// ValidateDuration checks that d is non-negative (unless [DurationOptions.AllowNegative] is true)
// and satisfies any configured [DurationOptions.Min] and [DurationOptions.Max] bounds.
//
// It returns a plain error wrapping [ErrInvalidOption] for invalid or conflicting options,
// or an [*aipstatus.Error] wrapping [ErrInvalidDuration] on validation failure.
func ValidateDuration(d time.Duration, opts ...DurationOptions) error {
	cfg, err := buildDurationConfig(opts)
	if err != nil {
		return err
	}

	if !cfg.allowNegative && d < 0 {
		return cfg.errCfg.newError(ReasonInvalidDuration, ErrInvalidDuration, "Duration must not be negative.", nil)
	}
	if cfg.hasMin && d < cfg.minDur {
		return cfg.errCfg.newError(ReasonInvalidDuration, ErrInvalidDuration, "Duration is shorter than the configured minimum.", nil)
	}
	if cfg.hasMax && d > cfg.maxDur {
		return cfg.errCfg.newError(ReasonInvalidDuration, ErrInvalidDuration, "Duration exceeds the configured maximum.", nil)
	}
	return nil
}
