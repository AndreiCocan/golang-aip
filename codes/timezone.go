package codes

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// TimeZoneOptions configures [ParseTimeZone] and [MustParseTimeZone].
//
// The zero value resolves IANA names with [time.LoadLocation], applies no
// allowlist, attaches no field violation, and uses [DefaultErrorDomain].
// Multiple structs merge left to right: non-nil LocationLoader overwrites earlier
// loaders, Allowed slices append, and non-empty Field and ErrorDomain strings
// validate and overwrite earlier values.
// Invalid Allowed entries, blank/invalid Field values, or invalid ASCII ErrorDomain
// values fail with [ErrInvalidOption].
type TimeZoneOptions struct {
	// LocationLoader resolves IANA time zone names into [*time.Location] values (nil uses [time.LoadLocation]).
	LocationLoader func(name string) (*time.Location, error)
	// Allowed restricts parsed IANA time zone names to the listed values when non-empty.
	Allowed []string
	// Field attaches an [aipstatus.BadRequest] violation targeting Field on validation errors when non-empty.
	Field string
	// ErrorDomain overrides [DefaultErrorDomain] on validation errors when non-empty.
	ErrorDomain string
}

// UTCOffsetOptions configures [ParseUTCOffset] and [MustParseUTCOffset].
//
// The zero value accepts "Z", "z", "±HH:MM", "±HHMM", and "±HH" within [-18:00, +18:00],
// rejects negative zero offsets, applies no allowlist, attaches no field violation,
// and uses [DefaultErrorDomain].
// Multiple structs merge left to right: boolean flags combine with logical OR,
// Allowed slices append, and non-empty Field and ErrorDomain strings validate and
// overwrite earlier values.
// Invalid Allowed entries, blank/invalid Field values, or invalid ASCII ErrorDomain
// values fail with [ErrInvalidOption].
type UTCOffsetOptions struct {
	// CaseSensitive requires the UTC designator to be uppercase "Z".
	CaseSensitive bool
	// AllowNegativeZero permits negative-zero offsets ("-00:00", "-0000", "-00") and canonicalizes them to "Z".
	AllowNegativeZero bool
	// ExtendedFormatOnly restricts parsing to "Z" and extended "±HH:MM" forms.
	ExtendedFormatOnly bool
	// Allowed restricts parsed canonical offsets to the listed values when non-empty.
	Allowed []string
	// Field attaches an [aipstatus.BadRequest] violation targeting Field on validation errors when non-empty.
	Field string
	// ErrorDomain overrides [DefaultErrorDomain] on validation errors when non-empty.
	ErrorDomain string
}

type timeZoneConfig struct {
	errCfg     errorConfig
	loader     func(name string) (*time.Location, error)
	rawAllowed []string
}

// TimeZone is an immutable, validated IANA time zone paired with its loaded [*time.Location].
//
// TimeZone values are safe for concurrent read access. Because [*time.Location] pointer
// identity may differ across loaders, callers should compare values with [TimeZone.Equal].
// The zero value represents an unset time zone ([TimeZone.IsZero] returns true).
type TimeZone struct {
	name string
	loc  *time.Location
}

func applyTimeZoneOptions(cfg *timeZoneConfig, o TimeZoneOptions) error {
	if o.LocationLoader != nil {
		cfg.loader = o.LocationLoader
	}
	if len(o.Allowed) > 0 {
		cfg.rawAllowed = append(cfg.rawAllowed, o.Allowed...)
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

func buildTimeZoneConfig(opts []TimeZoneOptions) (timeZoneConfig, error) {
	cfg := timeZoneConfig{
		loader: time.LoadLocation,
	}
	if len(opts) == 1 {
		if err := applyTimeZoneOptions(&cfg, opts[0]); err != nil {
			return timeZoneConfig{}, err
		}
		return cfg, nil
	}
	for _, o := range opts {
		if err := applyTimeZoneOptions(&cfg, o); err != nil {
			return timeZoneConfig{}, err
		}
	}
	return cfg, nil
}

// ParseTimeZone validates an IANA time zone name and resolves its [*time.Location].
//
// Before invoking the configured loader (default [time.LoadLocation]), ParseTimeZone rejects
// empty names, "Local", leading or trailing "/", empty path segments, "posix/" and "right/"
// prefixes, and characters outside the IANA time zone name set.
//
// It returns a plain error wrapping [ErrInvalidOption] for invalid options, or an
// [*aipstatus.Error] wrapping [ErrInvalidUTF8], [ErrInvalidTimeZone], or [ErrNotAllowed]
// on validation failure.
func ParseTimeZone(s string, opts ...TimeZoneOptions) (TimeZone, error) {
	cfg, err := buildTimeZoneConfig(opts)
	if err != nil {
		return TimeZone{}, err
	}

	var allowed []string
	if len(cfg.rawAllowed) > 0 {
		innerCfg := cfg
		innerCfg.rawAllowed = nil
		allowed = make([]string, len(cfg.rawAllowed))
		for i, raw := range cfg.rawAllowed {
			parsed, err := parseTimeZoneWithConfig(raw, &innerCfg)
			if err != nil {
				return TimeZone{}, fmt.Errorf("%w: invalid allowed time zone %q", ErrInvalidOption, raw)
			}
			allowed[i] = parsed.name
		}
	}

	tz, err := parseTimeZoneWithConfig(s, &cfg)
	if err != nil {
		return TimeZone{}, err
	}
	if len(allowed) > 0 && !containsString(allowed, tz.name) {
		return TimeZone{}, cfg.errCfg.notAllowedError(tz.name)
	}
	return tz, nil
}

// MustParseTimeZone calls [ParseTimeZone] and panics if validation fails.
func MustParseTimeZone(s string, opts ...TimeZoneOptions) TimeZone {
	tz, err := ParseTimeZone(s, opts...)
	if err != nil {
		panic(err)
	}
	return tz
}

func parseTimeZoneWithConfig(s string, cfg *timeZoneConfig) (TimeZone, error) {
	if !utf8.ValidString(s) {
		return TimeZone{}, cfg.errCfg.invalidUTF8Error()
	}
	if !isValidIANATimeZoneSyntax(s) {
		return TimeZone{}, cfg.errCfg.newError(ReasonInvalidTimeZone, ErrInvalidTimeZone, fmt.Sprintf("Invalid IANA time zone %q.", s), nil)
	}

	loc, err := cfg.loader(s)
	if err != nil || loc == nil {
		return TimeZone{}, cfg.errCfg.newError(ReasonInvalidTimeZone, ErrInvalidTimeZone, fmt.Sprintf("Unknown IANA time zone %q.", s), nil)
	}

	return TimeZone{
		name: s,
		loc:  loc,
	}, nil
}

func isValidIANATimeZoneSyntax(s string) bool {
	if s == "" || s == "Local" || s == "posix" || s == "right" {
		return false
	}
	if strings.HasPrefix(s, "posix/") || strings.HasPrefix(s, "right/") {
		return false
	}
	if s[0] == '/' || s[len(s)-1] == '/' {
		return false
	}
	rem := s
	for {
		seg, after, hasMore := strings.Cut(rem, "/")
		if seg == "" {
			return false
		}
		for i := range len(seg) {
			b := seg[i]
			if isASCIILetter(b) || isASCIIDigit(b) || b == '_' || b == '+' || b == '-' {
				continue
			}
			return false
		}
		if !hasMore {
			return true
		}
		rem = after
	}
}

// IsZero reports whether tz is the zero [TimeZone].
func (tz TimeZone) IsZero() bool {
	return tz.name == ""
}

// String returns the IANA time zone name, or "" for the zero [TimeZone].
func (tz TimeZone) String() string {
	return tz.name
}

// Location returns the loaded [*time.Location], or nil for the zero [TimeZone].
func (tz TimeZone) Location() *time.Location {
	return tz.loc
}

// Equal reports whether tz and other represent the same IANA time zone name.
func (tz TimeZone) Equal(other TimeZone) bool {
	return tz.name == other.name
}

// MarshalText implements [encoding.TextMarshaler], encoding tz as its IANA time zone name
// or empty bytes for the zero value.
func (tz TimeZone) MarshalText() ([]byte, error) {
	if tz.IsZero() {
		return []byte(""), nil
	}
	return []byte(tz.name), nil
}

// UnmarshalText implements [encoding.TextUnmarshaler], decoding an IANA time zone name with
// default [ParseTimeZone] rules or empty text into the zero value.
func (tz *TimeZone) UnmarshalText(text []byte) error {
	if tz == nil {
		return errorConfig{}.newError(ReasonInvalidTimeZone, ErrInvalidTimeZone, "Cannot unmarshal into nil TimeZone.", nil)
	}
	if len(text) == 0 {
		*tz = TimeZone{}
		return nil
	}
	parsed, err := ParseTimeZone(string(text))
	if err != nil {
		return err
	}
	*tz = parsed
	return nil
}

const maxUTCOffsetSeconds = 18 * 3600

type utcOffsetConfig struct {
	errCfg            errorConfig
	caseSensitive     bool
	allowNegativeZero bool
	extendedOnly      bool
	rawAllowed        []string
}

// UTCOffset is an immutable, validated ISO-8601 UTC offset within [-18:00, +18:00].
//
// UTCOffset values are comparable and safe for concurrent read access.
// The zero value represents an unset offset ([UTCOffset.IsZero] returns true),
// distinct from a parsed zero offset ("Z" / "+00:00").
type UTCOffset struct {
	seconds int32
	valid   bool
}

func applyUTCOffsetOptions(cfg *utcOffsetConfig, o UTCOffsetOptions) error {
	if o.CaseSensitive {
		cfg.caseSensitive = true
	}
	if o.AllowNegativeZero {
		cfg.allowNegativeZero = true
	}
	if o.ExtendedFormatOnly {
		cfg.extendedOnly = true
	}
	if len(o.Allowed) > 0 {
		cfg.rawAllowed = append(cfg.rawAllowed, o.Allowed...)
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

func buildUTCOffsetConfig(opts []UTCOffsetOptions) (utcOffsetConfig, error) {
	var cfg utcOffsetConfig
	if len(opts) == 1 {
		if err := applyUTCOffsetOptions(&cfg, opts[0]); err != nil {
			return utcOffsetConfig{}, err
		}
		return cfg, nil
	}
	for _, o := range opts {
		if err := applyUTCOffsetOptions(&cfg, o); err != nil {
			return utcOffsetConfig{}, err
		}
	}
	return cfg, nil
}

// ParseUTCOffset validates and canonicalizes an ISO-8601 UTC offset.
//
// By default, ParseUTCOffset accepts "Z", "z", "±HH:MM", "±HHMM", and "±HH" within [-18:00, +18:00]
// with minutes in 00..59, rejects negative zero ("-00:00", "-0000", "-00") unless
// [UTCOffsetOptions.AllowNegativeZero] is true, and formats zero offsets canonically as "Z"
// and non-zero offsets as "±HH:MM".
//
// It returns a plain error wrapping [ErrInvalidOption] for invalid options, or an
// [*aipstatus.Error] wrapping [ErrInvalidUTF8], [ErrInvalidUTCOffset], or [ErrNotAllowed]
// on validation failure.
func ParseUTCOffset(s string, opts ...UTCOffsetOptions) (UTCOffset, error) {
	cfg, err := buildUTCOffsetConfig(opts)
	if err != nil {
		return UTCOffset{}, err
	}

	var allowed []string
	if len(cfg.rawAllowed) > 0 {
		innerCfg := cfg
		innerCfg.rawAllowed = nil
		allowed = make([]string, len(cfg.rawAllowed))
		for i, raw := range cfg.rawAllowed {
			parsed, err := parseUTCOffsetWithConfig(raw, &innerCfg)
			if err != nil {
				return UTCOffset{}, fmt.Errorf("%w: invalid allowed UTC offset %q", ErrInvalidOption, raw)
			}
			allowed[i] = parsed.String()
		}
	}

	off, err := parseUTCOffsetWithConfig(s, &cfg)
	if err != nil {
		return UTCOffset{}, err
	}
	if len(allowed) > 0 && !containsString(allowed, off.String()) {
		return UTCOffset{}, cfg.errCfg.notAllowedError(off.String())
	}
	return off, nil
}

// MustParseUTCOffset calls [ParseUTCOffset] and panics if validation fails.
func MustParseUTCOffset(s string, opts ...UTCOffsetOptions) UTCOffset {
	off, err := ParseUTCOffset(s, opts...)
	if err != nil {
		panic(err)
	}
	return off
}

func parseUTCOffsetWithConfig(s string, cfg *utcOffsetConfig) (UTCOffset, error) {
	if !utf8.ValidString(s) {
		return UTCOffset{}, cfg.errCfg.invalidUTF8Error()
	}
	if s == "Z" {
		return UTCOffset{seconds: 0, valid: true}, nil
	}
	if s == "z" {
		if cfg.caseSensitive {
			return UTCOffset{}, cfg.errCfg.newError(ReasonInvalidUTCOffset, ErrInvalidUTCOffset, "UTC designator must be uppercase \"Z\".", nil)
		}
		return UTCOffset{seconds: 0, valid: true}, nil
	}

	sign, hours, mins, msg, ok := parseUTCOffsetParts(s, cfg.extendedOnly)
	if !ok {
		return UTCOffset{}, cfg.errCfg.newError(ReasonInvalidUTCOffset, ErrInvalidUTCOffset, msg, nil)
	}
	if mins > 59 {
		return UTCOffset{}, cfg.errCfg.newError(ReasonInvalidUTCOffset, ErrInvalidUTCOffset, fmt.Sprintf("UTC offset minutes out of range in %q.", s), nil)
	}
	total := hours*3600 + mins*60
	if total > maxUTCOffsetSeconds {
		return UTCOffset{}, cfg.errCfg.newError(ReasonInvalidUTCOffset, ErrInvalidUTCOffset, fmt.Sprintf("UTC offset %q exceeds ±18:00 range.", s), nil)
	}
	if total == 0 && sign < 0 && !cfg.allowNegativeZero {
		return UTCOffset{}, cfg.errCfg.newError(ReasonInvalidUTCOffset, ErrInvalidUTCOffset, "Negative zero UTC offset is not allowed.", nil)
	}

	return UTCOffset{
		seconds: sign * total,
		valid:   true,
	}, nil
}

func parseUTCOffsetParts(s string, extendedOnly bool) (sign, hours, mins int32, errMsg string, ok bool) {
	if len(s) != 3 && len(s) != 5 && len(s) != 6 {
		return 0, 0, 0, fmt.Sprintf("Invalid UTC offset %q.", s), false
	}
	switch s[0] {
	case '+':
		sign = 1
	case '-':
		sign = -1
	default:
		return 0, 0, 0, fmt.Sprintf("Invalid UTC offset %q.", s), false
	}

	switch len(s) {
	case 3:
		if extendedOnly {
			return 0, 0, 0, "UTC offset must use extended format (±HH:MM or Z).", false
		}
		h, okH := parseTwoDigits(s[1], s[2])
		if !okH {
			return 0, 0, 0, fmt.Sprintf("Invalid UTC offset %q.", s), false
		}
		return sign, h, 0, "", true
	case 5:
		if extendedOnly {
			return 0, 0, 0, "UTC offset must use extended format (±HH:MM or Z).", false
		}
		h, okH := parseTwoDigits(s[1], s[2])
		m, okM := parseTwoDigits(s[3], s[4])
		if !okH || !okM {
			return 0, 0, 0, fmt.Sprintf("Invalid UTC offset %q.", s), false
		}
		return sign, h, m, "", true
	default:
		if s[3] != ':' {
			return 0, 0, 0, fmt.Sprintf("Invalid UTC offset %q.", s), false
		}
		h, okH := parseTwoDigits(s[1], s[2])
		m, okM := parseTwoDigits(s[4], s[5])
		if !okH || !okM {
			return 0, 0, 0, fmt.Sprintf("Invalid UTC offset %q.", s), false
		}
		return sign, h, m, "", true
	}
}

func parseTwoDigits(a, b byte) (int32, bool) {
	if !isASCIIDigit(a) || !isASCIIDigit(b) {
		return 0, false
	}
	return int32(a-'0')*10 + int32(b-'0'), true
}

// IsZero reports whether o is the zero (unset) [UTCOffset].
func (o UTCOffset) IsZero() bool {
	return !o.valid
}

// String returns "Z" for a zero offset, "±HH:MM" for non-zero offsets,
// or "" for the zero (unset) [UTCOffset].
func (o UTCOffset) String() string {
	if !o.valid {
		return ""
	}
	if o.seconds == 0 {
		return "Z"
	}
	var buf [6]byte
	sec := o.seconds
	if sec < 0 {
		buf[0] = '-'
		sec = -sec
	} else {
		buf[0] = '+'
	}
	const digits = "0123456789"
	h := sec / 3600
	m := (sec % 3600) / 60
	buf[1] = digits[h/10]
	buf[2] = digits[h%10]
	buf[3] = ':'
	buf[4] = digits[m/10]
	buf[5] = digits[m%10]
	return string(buf[:])
}

// Seconds returns the signed offset east of UTC in seconds, or 0 for the zero [UTCOffset].
func (o UTCOffset) Seconds() int {
	if !o.valid {
		return 0
	}
	return int(o.seconds)
}

// Duration returns the signed offset east of UTC as a [time.Duration], or 0 for the zero [UTCOffset].
func (o UTCOffset) Duration() time.Duration {
	if !o.valid {
		return 0
	}
	return time.Duration(o.seconds) * time.Second
}

// FixedZone returns a [*time.Location] fixed at o ([time.UTC] when offset is zero),
// or nil for the zero [UTCOffset].
func (o UTCOffset) FixedZone() *time.Location {
	if !o.valid {
		return nil
	}
	if o.seconds == 0 {
		return time.UTC
	}
	return time.FixedZone(o.String(), int(o.seconds))
}

// MarshalText implements [encoding.TextMarshaler], encoding o in canonical form
// or empty bytes for the zero value.
func (o UTCOffset) MarshalText() ([]byte, error) {
	if o.IsZero() {
		return []byte(""), nil
	}
	return []byte(o.String()), nil
}

// UnmarshalText implements [encoding.TextUnmarshaler], decoding a UTC offset with default
// [ParseUTCOffset] rules or empty text into the zero value.
func (o *UTCOffset) UnmarshalText(text []byte) error {
	if o == nil {
		return errorConfig{}.newError(ReasonInvalidUTCOffset, ErrInvalidUTCOffset, "Cannot unmarshal into nil UTCOffset.", nil)
	}
	if len(text) == 0 {
		*o = UTCOffset{}
		return nil
	}
	parsed, err := ParseUTCOffset(string(text))
	if err != nil {
		return err
	}
	*o = parsed
	return nil
}
