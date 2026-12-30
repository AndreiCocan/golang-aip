package codes

import (
	"fmt"
	"unicode/utf8"

	"golang.org/x/text/currency"
)

// CurrencyOptions configures [ParseCurrency] and [MustParseCurrency].
//
// The zero value parses ISO-4217 currency codes case-insensitively, applies no
// allowlist, attaches no field violation, and uses [DefaultErrorDomain].
// Multiple structs merge left to right: boolean flags combine with logical OR,
// Allowed slices append, and non-empty Field and ErrorDomain strings validate and
// overwrite earlier values.
// Invalid Allowed entries, blank/invalid Field values, or invalid ASCII ErrorDomain
// values fail with [ErrInvalidOption].
type CurrencyOptions struct {
	// CaseSensitive requires currency codes to already be uppercase.
	CaseSensitive bool
	// Allowed restricts parsed canonical uppercase currency codes to the listed values when non-empty.
	Allowed []string
	// Field attaches an [aipstatus.BadRequest] violation targeting Field on validation errors when non-empty.
	Field string
	// ErrorDomain overrides [DefaultErrorDomain] on validation errors when non-empty.
	ErrorDomain string
}

type currencyConfig struct {
	errCfg        errorConfig
	caseSensitive bool
	rawAllowed    []string
}

// Currency is an immutable, validated 3-letter ISO-4217 currency code.
//
// Currency values are comparable and safe for concurrent read access.
// The zero value represents an unset currency ([Currency.IsZero] returns true);
// the ISO-4217 no-currency code "XXX" parses as a non-zero [Currency].
type Currency struct {
	code string
}

func applyCurrencyOptions(cfg *currencyConfig, o CurrencyOptions) error {
	if o.CaseSensitive {
		cfg.caseSensitive = true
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

func buildCurrencyConfig(opts []CurrencyOptions) (currencyConfig, error) {
	var cfg currencyConfig
	if len(opts) == 1 {
		if err := applyCurrencyOptions(&cfg, opts[0]); err != nil {
			return currencyConfig{}, err
		}
		return cfg, nil
	}
	for _, o := range opts {
		if err := applyCurrencyOptions(&cfg, o); err != nil {
			return currencyConfig{}, err
		}
	}
	return cfg, nil
}

// ParseCurrency validates and canonicalizes a 3-letter ISO-4217 currency code to uppercase.
//
// By default, parsing is case-insensitive and recognizes all active ISO-4217 currency codes,
// including "XXX" and recent additions ("MRU", "SLE", "UYW", "VED", "VES", "XAD", "XCG", "ZWG").
//
// It returns a plain error wrapping [ErrInvalidOption] for invalid options, or an
// [*aipstatus.Error] wrapping [ErrInvalidUTF8], [ErrInvalidCurrency], or [ErrNotAllowed]
// on validation failure.
func ParseCurrency(s string, opts ...CurrencyOptions) (Currency, error) {
	cfg, err := buildCurrencyConfig(opts)
	if err != nil {
		return Currency{}, err
	}

	var allowed []string
	if len(cfg.rawAllowed) > 0 {
		innerCfg := cfg
		innerCfg.rawAllowed = nil
		allowed = make([]string, len(cfg.rawAllowed))
		for i, raw := range cfg.rawAllowed {
			parsed, err := parseCurrencyWithConfig(raw, &innerCfg)
			if err != nil {
				return Currency{}, fmt.Errorf("%w: invalid allowed currency code %q", ErrInvalidOption, raw)
			}
			allowed[i] = parsed.code
		}
	}

	cur, err := parseCurrencyWithConfig(s, &cfg)
	if err != nil {
		return Currency{}, err
	}
	if len(allowed) > 0 && !containsString(allowed, cur.code) {
		return Currency{}, cfg.errCfg.notAllowedError(cur.code)
	}
	return cur, nil
}

// MustParseCurrency calls [ParseCurrency] and panics if validation fails.
func MustParseCurrency(s string, opts ...CurrencyOptions) Currency {
	c, err := ParseCurrency(s, opts...)
	if err != nil {
		panic(err)
	}
	return c
}

func parseCurrencyWithConfig(s string, cfg *currencyConfig) (Currency, error) {
	if !utf8.ValidString(s) {
		return Currency{}, cfg.errCfg.invalidUTF8Error()
	}
	if len(s) != 3 || !isASCIILetter(s[0]) || !isASCIILetter(s[1]) || !isASCIILetter(s[2]) {
		return Currency{}, cfg.errCfg.newError(ReasonInvalidCurrency, ErrInvalidCurrency, "Currency code must be a 3-letter ISO-4217 code.", nil)
	}

	hasLower := isASCIILower(s[0]) || isASCIILower(s[1]) || isASCIILower(s[2])
	if cfg.caseSensitive && hasLower {
		return Currency{}, cfg.errCfg.newError(ReasonInvalidCurrency, ErrInvalidCurrency, "Currency code must be uppercase.", nil)
	}

	upper := s
	if hasLower {
		var buf [3]byte
		for i := range 3 {
			b := s[i]
			if isASCIILower(b) {
				b -= 'a' - 'A'
			}
			buf[i] = b
		}
		upper = string(buf[:])
	}

	if _, err := currency.ParseISO(upper); err != nil && !isSupplementalISO4217(upper) {
		return Currency{}, cfg.errCfg.newError(ReasonInvalidCurrency, ErrInvalidCurrency, fmt.Sprintf("Unknown ISO-4217 currency code %q.", upper), nil)
	}

	return Currency{code: upper}, nil
}

func isSupplementalISO4217(code string) bool {
	switch code {
	case "MRU", "SLE", "UYW", "VED", "VES", "XAD", "XCG", "ZWG":
		return true
	default:
		return false
	}
}

// IsZero reports whether c is the zero [Currency].
func (c Currency) IsZero() bool {
	return c.code == ""
}

// String returns the canonical uppercase 3-letter currency code, or "" for the zero [Currency].
func (c Currency) String() string {
	return c.code
}

// MarshalText implements [encoding.TextMarshaler], encoding c as its canonical uppercase code
// or empty bytes for the zero value.
func (c Currency) MarshalText() ([]byte, error) {
	if c.IsZero() {
		return []byte(""), nil
	}
	return []byte(c.code), nil
}

// UnmarshalText implements [encoding.TextUnmarshaler], decoding a currency code with default
// [ParseCurrency] rules or empty text into the zero value.
func (c *Currency) UnmarshalText(text []byte) error {
	if c == nil {
		return errorConfig{}.newError(ReasonInvalidCurrency, ErrInvalidCurrency, "Cannot unmarshal into nil Currency.", nil)
	}
	if len(text) == 0 {
		*c = Currency{}
		return nil
	}
	parsed, err := ParseCurrency(string(text))
	if err != nil {
		return err
	}
	*c = parsed
	return nil
}
