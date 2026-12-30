package codes

import (
	"fmt"
	"unicode/utf8"

	"golang.org/x/text/language"
)

// RegionOptions configures [ParseRegion] and [MustParseRegion].
//
// The zero value parses 2-letter region codes case-insensitively, accepts
// countries and macroregion groups, rejects unassigned private-use codes and "ZZ",
// canonicalizes deprecated codes, applies no allowlist, attaches no field violation,
// and uses [DefaultErrorDomain].
// Multiple structs merge left to right: boolean flags combine with logical OR,
// Allowed slices append, and non-empty Field and ErrorDomain strings validate and
// overwrite earlier values.
// Combining CountriesOnly and AllowPrivateUse, supplying an invalid Allowed entry,
// or setting a blank/invalid Field or invalid ASCII ErrorDomain fails with
// [ErrInvalidOption].
type RegionOptions struct {
	// CaseSensitive requires 2-letter region codes to already be uppercase.
	CaseSensitive bool
	// CountriesOnly restricts parsing to codes identifying individual countries or territories.
	CountriesOnly bool
	// AllowPrivateUse permits unassigned private-use codes ("AA", "QM"-"QZ", "XA"-"XZ") and "ZZ".
	AllowPrivateUse bool
	// DisableCanonicalizeDeprecated preserves deprecated region codes instead of canonicalizing them.
	DisableCanonicalizeDeprecated bool
	// Allowed restricts parsed canonical region codes to the listed values when non-empty.
	Allowed []string
	// Field attaches an [aipstatus.BadRequest] violation targeting Field on validation errors when non-empty.
	Field string
	// ErrorDomain overrides [DefaultErrorDomain] on validation errors when non-empty.
	ErrorDomain string
}

type regionConfig struct {
	errCfg                        errorConfig
	caseSensitive                 bool
	countriesOnly                 bool
	allowPrivateUse               bool
	disableCanonicalizeDeprecated bool
	rawAllowed                    []string
}

// Region is an immutable, validated Unicode CLDR region code (2-letter ISO 3166-1 alpha-2
// or 3-digit UN M.49 code).
//
// Region values are comparable and safe for concurrent read access.
// The zero value represents an unset region ([Region.IsZero] returns true).
type Region struct {
	code   string
	region language.Region
}

func applyRegionOptions(cfg *regionConfig, o RegionOptions) error {
	if o.CaseSensitive {
		cfg.caseSensitive = true
	}
	if o.CountriesOnly {
		cfg.countriesOnly = true
	}
	if o.AllowPrivateUse {
		cfg.allowPrivateUse = true
	}
	if o.DisableCanonicalizeDeprecated {
		cfg.disableCanonicalizeDeprecated = true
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

func buildRegionConfig(opts []RegionOptions) (regionConfig, error) {
	var cfg regionConfig
	if len(opts) == 1 {
		if err := applyRegionOptions(&cfg, opts[0]); err != nil {
			return regionConfig{}, err
		}
	} else if len(opts) > 1 {
		for _, o := range opts {
			if err := applyRegionOptions(&cfg, o); err != nil {
				return regionConfig{}, err
			}
		}
	}
	if cfg.countriesOnly && cfg.allowPrivateUse {
		return regionConfig{}, fmt.Errorf("%w: CountriesOnly and AllowPrivateUse cannot be combined", ErrInvalidOption)
	}
	return cfg, nil
}

// ParseRegion validates and canonicalizes a Unicode CLDR region code.
//
// By default, 2-letter codes are parsed case-insensitively, 3-letter alpha-3 codes are rejected,
// deprecated codes (such as "UK", "BU", and "840") are canonicalized to their preferred codes
// ("GB", "MM", "US"), assigned CLDR codes such as "CQ" and "XK" are accepted, and unassigned
// private-use codes and "ZZ" are rejected unless [RegionOptions.AllowPrivateUse] is true.
//
// It returns a plain error wrapping [ErrInvalidOption] for invalid or conflicting options,
// or an [*aipstatus.Error] wrapping [ErrInvalidUTF8], [ErrInvalidRegion], or [ErrNotAllowed]
// on validation failure.
func ParseRegion(s string, opts ...RegionOptions) (Region, error) {
	cfg, err := buildRegionConfig(opts)
	if err != nil {
		return Region{}, err
	}

	var allowed []string
	if len(cfg.rawAllowed) > 0 {
		innerCfg := cfg
		innerCfg.rawAllowed = nil
		allowed = make([]string, len(cfg.rawAllowed))
		for i, raw := range cfg.rawAllowed {
			parsed, err := parseRegionWithConfig(raw, &innerCfg)
			if err != nil {
				return Region{}, fmt.Errorf("%w: invalid allowed region code %q", ErrInvalidOption, raw)
			}
			allowed[i] = parsed.code
		}
	}

	reg, err := parseRegionWithConfig(s, &cfg)
	if err != nil {
		return Region{}, err
	}
	if len(allowed) > 0 && !containsString(allowed, reg.code) {
		return Region{}, cfg.errCfg.notAllowedError(reg.code)
	}
	return reg, nil
}

// MustParseRegion calls [ParseRegion] and panics if validation fails.
func MustParseRegion(s string, opts ...RegionOptions) Region {
	r, err := ParseRegion(s, opts...)
	if err != nil {
		panic(err)
	}
	return r
}

func parseRegionWithConfig(s string, cfg *regionConfig) (Region, error) {
	if !utf8.ValidString(s) {
		return Region{}, cfg.errCfg.invalidUTF8Error()
	}

	isAlpha2 := false
	isNumeric3 := false
	switch len(s) {
	case 2:
		if !isASCIILetter(s[0]) || !isASCIILetter(s[1]) {
			return Region{}, cfg.errCfg.newError(ReasonInvalidRegion, ErrInvalidRegion, "Region code must be a valid 2-letter or 3-digit region code.", nil)
		}
		if cfg.caseSensitive && (isASCIILower(s[0]) || isASCIILower(s[1])) {
			return Region{}, cfg.errCfg.newError(ReasonInvalidRegion, ErrInvalidRegion, "Region code must be uppercase.", nil)
		}
		isAlpha2 = true
	case 3:
		if !isASCIIDigit(s[0]) || !isASCIIDigit(s[1]) || !isASCIIDigit(s[2]) {
			return Region{}, cfg.errCfg.newError(ReasonInvalidRegion, ErrInvalidRegion, "Region code must be a valid 2-letter or 3-digit region code.", nil)
		}
		isNumeric3 = true
	default:
		return Region{}, cfg.errCfg.newError(ReasonInvalidRegion, ErrInvalidRegion, "Region code must be a valid 2-letter or 3-digit region code.", nil)
	}

	parsed, err := language.ParseRegion(s)
	if err != nil {
		return Region{}, cfg.errCfg.newError(ReasonInvalidRegion, ErrInvalidRegion, fmt.Sprintf("Unknown region code %q.", s), nil)
	}

	var code string
	if !cfg.disableCanonicalizeDeprecated {
		parsed = parsed.Canonicalize()
		code = parsed.String()
	} else {
		switch {
		case isNumeric3:
			code = s
		case isAlpha2:
			code = parsed.String()
		}
	}

	if parsed.IsPrivateUse() && !parsed.IsCountry() && !parsed.IsGroup() && !cfg.allowPrivateUse {
		return Region{}, cfg.errCfg.newError(ReasonInvalidRegion, ErrInvalidRegion, fmt.Sprintf("Private-use or unknown region code %q is not allowed.", code), nil)
	}
	if cfg.countriesOnly && !parsed.IsCountry() {
		return Region{}, cfg.errCfg.newError(ReasonInvalidRegion, ErrInvalidRegion, fmt.Sprintf("Region code %q does not identify a country or territory.", code), nil)
	}

	return Region{
		code:   code,
		region: parsed,
	}, nil
}

// IsZero reports whether r is the zero [Region].
func (r Region) IsZero() bool {
	return r.code == ""
}

// String returns the canonical region code string, or "" for the zero [Region].
func (r Region) String() string {
	return r.code
}

// IsCountry reports whether r identifies a country or territory.
// It returns false for the zero [Region].
func (r Region) IsCountry() bool {
	if r.IsZero() {
		return false
	}
	return r.region.IsCountry()
}

// IsGroup reports whether r identifies a macroregion or group of regions (such as "001" or "EU").
// It returns false for the zero [Region].
func (r Region) IsGroup() bool {
	if r.IsZero() {
		return false
	}
	return r.region.IsGroup()
}

// IsPrivateUse reports whether r falls within the ISO 3166-1 user-assigned or unknown region range.
// It returns false for the zero [Region].
func (r Region) IsPrivateUse() bool {
	if r.IsZero() {
		return false
	}
	return r.region.IsPrivateUse()
}

// MarshalText implements [encoding.TextMarshaler], encoding r as its canonical region code
// or empty bytes for the zero value.
func (r Region) MarshalText() ([]byte, error) {
	if r.IsZero() {
		return []byte(""), nil
	}
	return []byte(r.code), nil
}

// UnmarshalText implements [encoding.TextUnmarshaler], decoding a region code with default
// [ParseRegion] rules or empty text into the zero value.
func (r *Region) UnmarshalText(text []byte) error {
	if r == nil {
		return errorConfig{}.newError(ReasonInvalidRegion, ErrInvalidRegion, "Cannot unmarshal into nil Region.", nil)
	}
	if len(text) == 0 {
		*r = Region{}
		return nil
	}
	parsed, err := ParseRegion(string(text))
	if err != nil {
		return err
	}
	*r = parsed
	return nil
}

func isASCIILetter(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

func isASCIILower(b byte) bool {
	return b >= 'a' && b <= 'z'
}

func isASCIIUpper(b byte) bool {
	return b >= 'A' && b <= 'Z'
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}
