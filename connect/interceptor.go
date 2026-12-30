package aipconnect

import (
	"context"
	"fmt"
	"slices"

	"connectrpc.com/connect/v2"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/codes"
	"github.com/AndreiCocan/golang-aip/fields"
)

// InterceptorConfig configures [NewServerInterceptor] and [MustNewServerInterceptor].
//
// The zero value enables side-channel field mask extraction, enables
// Accept-Language extraction with a fallback locale of "en-US", and converts
// errors using default [ErrorOptions]. All sub-configs are validated eagerly
// at construction time even when DisableFieldMask or DisableLocale is true.
// When FieldMask.ErrorDomain or Locale.ErrorDomain is empty, it inherits
// Errors.ErrorDomain.
type InterceptorConfig struct {
	// DisableFieldMask disables side-channel field mask extraction.
	DisableFieldMask bool
	// DisableLocale disables Accept-Language parsing and locale negotiation.
	DisableLocale bool
	// SupportedLanguages configures the supported language set used with
	// [codes.NegotiateLanguage]. The slice is cloned during construction; any
	// zero [codes.Language] element fails with [ErrInvalidOption].
	SupportedLanguages []codes.Language
	// DefaultLocale overrides the fallback [codes.Language] stored in request
	// context when no Accept-Language preference matches. Zero defaults to "en-US".
	DefaultLocale codes.Language
	// Errors configures Connect error conversion and domain defaults.
	Errors ErrorOptions
	// FieldMask configures incoming field mask header extraction.
	FieldMask FieldMaskOptions
	// Locale configures incoming Accept-Language header parsing.
	Locale LocaleOptions
}

var defaultInterceptorLocale = codes.MustParseLanguage("en-US")

type interceptorConfig struct {
	disableFieldMask   bool
	disableLocale      bool
	maskCfg            fieldMaskConfig
	localeCfg          localeConfig
	toErrCfg           toErrorConfig
	supportedLanguages []codes.Language
	defaultLocale      codes.Language
}

func buildInterceptorConfig(cfgs []InterceptorConfig) (interceptorConfig, error) {
	opt, err := singleOption(cfgs)
	if err != nil {
		return interceptorConfig{}, err
	}
	toErrCfg, err := buildToErrorConfigFromOption(opt.Errors)
	if err != nil {
		return interceptorConfig{}, err
	}
	maskOpt := opt.FieldMask
	if maskOpt.ErrorDomain == "" {
		maskOpt.ErrorDomain = opt.Errors.ErrorDomain
	}
	maskCfg, err := buildFieldMaskConfigFromOption(maskOpt)
	if err != nil {
		return interceptorConfig{}, err
	}
	localeOpt := opt.Locale
	if localeOpt.ErrorDomain == "" {
		localeOpt.ErrorDomain = opt.Errors.ErrorDomain
	}
	localeCfg, err := buildLocaleConfigFromOption(localeOpt)
	if err != nil {
		return interceptorConfig{}, err
	}
	for i, lang := range opt.SupportedLanguages {
		if lang.IsZero() {
			return interceptorConfig{}, fmt.Errorf("%w: supported language at index %d must not be zero", ErrInvalidOption, i)
		}
	}
	defaultLocale := opt.DefaultLocale
	if defaultLocale.IsZero() {
		defaultLocale = defaultInterceptorLocale
	}
	return interceptorConfig{
		disableFieldMask:   opt.DisableFieldMask,
		disableLocale:      opt.DisableLocale,
		maskCfg:            maskCfg,
		localeCfg:          localeCfg,
		toErrCfg:           toErrCfg,
		supportedLanguages: slices.Clone(opt.SupportedLanguages),
		defaultLocale:      defaultLocale,
	}, nil
}

// NewServerInterceptor constructs a composable [connect.ServerInterceptor] for
// unary and streaming RPCs that extracts side-channel field masks into
// [fields.WithMask] (when present) and resolves request locales into
// [codes.WithLanguage], then converts any returned error via [ToError].
//
// Unless [InterceptorConfig.DisableLocale] is true, requests with no matching
// Accept-Language preference receive [InterceptorConfig.DefaultLocale] ("en-US"
// when zero). Header extraction failures short-circuit the RPC before invoking
// next and return a structured [*connect.Error]. All fields and sub-configs are
// validated eagerly at construction time; invalid configuration or passing more
// than one [InterceptorConfig] value returns an error wrapping
// [ErrInvalidOption]. The returned interceptor is immutable and safe for
// concurrent use.
func NewServerInterceptor(cfg ...InterceptorConfig) (connect.ServerInterceptor, error) {
	resolved, err := buildInterceptorConfig(cfg)
	if err != nil {
		return nil, err
	}
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			var hdr *connect.Header
			if info, ok := connect.CallInfoForServerContext(ctx); ok {
				hdr = info.RequestHeader()
			}
			enriched, extractErr := enrichServerContext(ctx, hdr, &resolved)
			if extractErr != nil {
				return convertInterceptorError(extractErr, &resolved.toErrCfg)
			}
			if next == nil {
				return nil
			}
			err := next(enriched, spec, stream)
			if err == nil {
				return nil
			}
			return convertInterceptorError(err, &resolved.toErrCfg)
		}
	}, nil
}

// MustNewServerInterceptor calls [NewServerInterceptor] and panics on configuration errors.
func MustNewServerInterceptor(cfg ...InterceptorConfig) connect.ServerInterceptor {
	ic, err := NewServerInterceptor(cfg...)
	if err != nil {
		panic(err)
	}
	return ic
}

func convertInterceptorError(err error, cfg *toErrorConfig) *connect.Error {
	cerr, convErr := toErrorWithConfig(err, cfg)
	if convErr == nil {
		return cerr
	}
	statusErr := aipstatus.MustNew(
		aipstatus.CodeInternal,
		"Internal server error.",
		aipstatus.ErrorInfo{
			Reason: ReasonInternal,
			Domain: cfg.effectiveFallbackDomain(),
		},
		aipstatus.Options{Cause: err},
	)
	fallback, _ := statusToConnectError(statusErr, statusErr, cfg.stripDebugInfo)
	return fallback
}

func enrichServerContext(ctx context.Context, hdr *connect.Header, cfg *interceptorConfig) (context.Context, error) {
	if !cfg.disableFieldMask {
		mask, err := extractFieldMaskWithConfig(hdr, &cfg.maskCfg)
		if err != nil {
			return nil, err
		}
		if !mask.IsOmitted() {
			ctx = fields.WithMask(ctx, mask)
		}
	}

	if !cfg.disableLocale {
		prefs, err := acceptLanguagesWithConfig(hdr, cfg.localeCfg)
		if err != nil {
			return nil, err
		}
		lang := selectInterceptorLocale(prefs, cfg.supportedLanguages, cfg.defaultLocale)
		if !lang.IsZero() {
			ctx = codes.WithLanguage(ctx, lang)
		}
	}

	return ctx, nil
}

func selectInterceptorLocale(prefs []codes.LanguagePreference, supported []codes.Language, fallback codes.Language) codes.Language {
	if len(supported) > 0 {
		lang, _ := codes.NegotiateLanguage(prefs, supported, fallback)
		return lang
	}
	if len(prefs) == 0 {
		return fallback
	}
	var buf [8]codes.Language
	cands := buf[:0]
	for _, pref := range prefs {
		if pref.Wildcard || pref.Language.IsZero() || !(pref.Quality > 0) {
			continue
		}
		cands = append(cands, pref.Language)
	}
	if len(cands) == 0 {
		return fallback
	}
	lang, _ := codes.NegotiateLanguage(prefs, cands, fallback)
	return lang
}
