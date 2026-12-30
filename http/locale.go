package aiphttp

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/AndreiCocan/golang-aip/codes"
)

// LocaleOptions configures [AcceptLanguages], [RequestLocale], and
// [MiddlewareConfig.Locale].
// The zero value enforces [codes.DefaultMaxAcceptLanguageLength],
// [codes.DefaultMaxAcceptLanguageItems], strict entry validation, and
// [DefaultErrorDomain] (or inherits [MiddlewareConfig.Errors].ErrorDomain
// inside [NewMiddleware]).
type LocaleOptions struct {
	// ErrorDomain overrides [DefaultErrorDomain] on structured errors when non-empty.
	// Must consist of printable non-whitespace ASCII characters (0x21..0x7E).
	ErrorDomain string
	// MaxLength overrides [codes.DefaultMaxAcceptLanguageLength] when positive.
	// Negative values fail with [ErrInvalidOption].
	MaxLength int
	// MaxItems overrides [codes.DefaultMaxAcceptLanguageItems] when positive.
	// Negative values fail with [ErrInvalidOption].
	MaxItems int
	// IgnoreInvalid skips malformed language entries and quality values instead of
	// returning [codes.ErrInvalidAcceptLanguage]. UTF-8, length, and item-count limits
	// are still enforced.
	IgnoreInvalid bool
}

type localeConfig struct {
	errCfg        errorConfig
	maxLen        int
	maxItems      int
	ignoreInvalid bool
}

func buildLocaleConfig(opts []LocaleOptions) (localeConfig, error) {
	opt, err := singleOption(opts)
	if err != nil {
		return localeConfig{}, err
	}
	return buildLocaleConfigFromOption(opt)
}

func buildLocaleConfigFromOption(opt LocaleOptions) (localeConfig, error) {
	cfg := localeConfig{
		maxLen:        codes.DefaultMaxAcceptLanguageLength,
		maxItems:      codes.DefaultMaxAcceptLanguageItems,
		ignoreInvalid: opt.IgnoreInvalid,
	}
	if err := applyDomainOption(&cfg.errCfg, opt.ErrorDomain); err != nil {
		return localeConfig{}, err
	}
	if opt.MaxLength < 0 {
		return localeConfig{}, fmt.Errorf("%w: max Accept-Language length must not be negative", ErrInvalidOption)
	}
	if opt.MaxLength > 0 {
		cfg.maxLen = opt.MaxLength
	}
	if opt.MaxItems < 0 {
		return localeConfig{}, fmt.Errorf("%w: max Accept-Language items must not be negative", ErrInvalidOption)
	}
	if opt.MaxItems > 0 {
		cfg.maxItems = opt.MaxItems
	}
	return cfg, nil
}

// AcceptLanguages extracts and parses the HTTP Accept-Language header(s) on r
// via [codes.ParseAcceptLanguage].
//
// Multiple Accept-Language header fields are joined with ", " after enforcing
// overflow-safe length bounds. It returns (nil, nil) when no Accept-Language
// header is present, or [ErrInvalidOption] if r is nil, any option is invalid,
// or more than one [LocaleOptions] value is supplied. Header validation failures
// return structured [*aipstatus.Error] values whose causes wrap
// [codes.ErrAcceptLanguageTooLong], [codes.ErrInvalidUTF8],
// [codes.ErrTooManyLanguages], or [codes.ErrInvalidAcceptLanguage].
func AcceptLanguages(r *http.Request, opts ...LocaleOptions) ([]codes.LanguagePreference, error) {
	if r == nil {
		return nil, fmt.Errorf("%w: request must not be nil", ErrInvalidOption)
	}
	cfg, err := buildLocaleConfig(opts)
	if err != nil {
		return nil, err
	}
	return acceptLanguagesWithConfig(r, cfg)
}

func acceptLanguagesWithConfig(r *http.Request, cfg localeConfig) ([]codes.LanguagePreference, error) {
	if r.Header == nil {
		return nil, nil
	}
	vals := r.Header.Values(HeaderAcceptLanguage)
	if len(vals) == 0 {
		return nil, nil
	}
	parseOpts := codes.AcceptLanguageOptions{
		MaxLength:     cfg.maxLen,
		MaxItems:      cfg.maxItems,
		IgnoreInvalid: cfg.ignoreInvalid,
		Field:         HeaderAcceptLanguage,
		ErrorDomain:   cfg.errCfg.effectiveDomain(),
	}
	if len(vals) == 1 {
		return codes.ParseAcceptLanguage(vals[0], parseOpts)
	}
	totalLen := 0
	for i, v := range vals {
		sepLen := 0
		if i > 0 {
			sepLen = 2
		}
		if sepLen > cfg.maxLen-totalLen || len(v) > cfg.maxLen-totalLen-sepLen {
			return nil, acceptLanguageTooLongError(cfg)
		}
		totalLen += sepLen + len(v)
	}
	var sb strings.Builder
	sb.Grow(totalLen)
	for i, v := range vals {
		if i > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString(v)
	}
	return codes.ParseAcceptLanguage(sb.String(), parseOpts)
}

func acceptLanguageTooLongError(cfg localeConfig) error {
	return cfg.errCfg.newFieldError(
		HeaderAcceptLanguage,
		codes.ReasonAcceptLanguageTooLong,
		codes.ErrAcceptLanguageTooLong,
		fmt.Sprintf("Accept-Language header exceeds maximum length of %d bytes.", cfg.maxLen),
		map[string]string{"max_length": strconv.Itoa(cfg.maxLen)},
	)
}

// RequestLocale parses the Accept-Language header(s) on r and negotiates the
// best supported language via [codes.NegotiateLanguage], returning
// (fallback, false, nil) when no supported language matches.
//
// Passing a nil r, invalid options, or more than one [LocaleOptions] value
// returns [ErrInvalidOption].
func RequestLocale(r *http.Request, supported []codes.Language, fallback codes.Language, opts ...LocaleOptions) (codes.Language, bool, error) {
	prefs, err := AcceptLanguages(r, opts...)
	if err != nil {
		return codes.Language{}, false, err
	}
	lang, matched := codes.NegotiateLanguage(prefs, supported, fallback)
	return lang, matched, nil
}
