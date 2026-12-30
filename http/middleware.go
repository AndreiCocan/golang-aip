package aiphttp

import (
	"fmt"
	"net/http"
	"slices"

	"github.com/AndreiCocan/golang-aip/codes"
	"github.com/AndreiCocan/golang-aip/fields"
)

// MiddlewareConfig configures [NewMiddleware] and [MustNewMiddleware].
//
// The zero value enables side-channel field mask extraction, enables
// Accept-Language extraction with a fallback locale of "en-US", and writes
// extraction errors using default [ErrorOptions]. All sub-configs are validated
// eagerly at construction time even when DisableFieldMask or DisableLocale is
// true. When FieldMask.ErrorDomain or Locale.ErrorDomain is empty, it inherits
// Errors.ErrorDomain.
type MiddlewareConfig struct {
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
	// Errors configures error response writing and domain defaults.
	Errors ErrorOptions
	// FieldMask configures side-channel field mask extraction.
	FieldMask FieldMaskOptions
	// Locale configures Accept-Language header parsing.
	Locale LocaleOptions
}

var defaultMiddlewareLocale = codes.MustParseLanguage("en-US")

type middlewareConfig struct {
	disableFieldMask   bool
	disableLocale      bool
	maskCfg            fieldMaskConfig
	localeCfg          localeConfig
	writeCfg           writeErrorConfig
	supportedLanguages []codes.Language
	defaultLocale      codes.Language
}

func buildMiddlewareConfig(cfgs []MiddlewareConfig) (middlewareConfig, error) {
	opt, err := singleOption(cfgs)
	if err != nil {
		return middlewareConfig{}, err
	}
	writeCfg, err := buildWriteErrorConfigFromOption(opt.Errors)
	if err != nil {
		return middlewareConfig{}, err
	}
	maskOpt := opt.FieldMask
	if maskOpt.ErrorDomain == "" {
		maskOpt.ErrorDomain = opt.Errors.ErrorDomain
	}
	maskCfg, err := buildFieldMaskConfigFromOption(maskOpt)
	if err != nil {
		return middlewareConfig{}, err
	}
	localeOpt := opt.Locale
	if localeOpt.ErrorDomain == "" {
		localeOpt.ErrorDomain = opt.Errors.ErrorDomain
	}
	localeCfg, err := buildLocaleConfigFromOption(localeOpt)
	if err != nil {
		return middlewareConfig{}, err
	}
	for i, lang := range opt.SupportedLanguages {
		if lang.IsZero() {
			return middlewareConfig{}, fmt.Errorf("%w: supported language at index %d must not be zero", ErrInvalidOption, i)
		}
	}
	defaultLocale := opt.DefaultLocale
	if defaultLocale.IsZero() {
		defaultLocale = defaultMiddlewareLocale
	}
	return middlewareConfig{
		disableFieldMask:   opt.DisableFieldMask,
		disableLocale:      opt.DisableLocale,
		maskCfg:            maskCfg,
		localeCfg:          localeCfg,
		writeCfg:           writeCfg,
		supportedLanguages: slices.Clone(opt.SupportedLanguages),
		defaultLocale:      defaultLocale,
	}, nil
}

// NewMiddleware constructs a composable [net/http] middleware that extracts
// side-channel field masks into [fields.WithMask] (when present) and resolves
// request locales into [codes.WithLanguage] before invoking the wrapped handler.
//
// Unless [MiddlewareConfig.DisableLocale] is true, requests with no matching
// Accept-Language preference receive [MiddlewareConfig.DefaultLocale] ("en-US"
// when zero). Extraction failures short-circuit the request and write a
// structured HTTP/1.1+JSON error response using [WriteError]. All fields and
// sub-configs are validated eagerly at construction time; invalid configuration
// or passing more than one [MiddlewareConfig] value returns an error wrapping
// [ErrInvalidOption]. The returned middleware is immutable and safe for
// concurrent use.
func NewMiddleware(cfg ...MiddlewareConfig) (func(http.Handler) http.Handler, error) {
	resolved, err := buildMiddlewareConfig(cfg)
	if err != nil {
		return nil, err
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			enriched, extractErr := enrichRequestContext(r, resolved)
			if extractErr != nil {
				_ = writeErrorWithConfig(w, extractErr, resolved.writeCfg)
				return
			}
			if next != nil {
				next.ServeHTTP(w, enriched)
			}
		})
	}, nil
}

func enrichRequestContext(r *http.Request, cfg middlewareConfig) (*http.Request, error) {
	ctx := r.Context()
	changed := false

	if !cfg.disableFieldMask {
		mask, err := extractFieldMaskWithConfig(r, cfg.maskCfg)
		if err != nil {
			return nil, err
		}
		if !mask.IsOmitted() {
			ctx = fields.WithMask(ctx, mask)
			changed = true
		}
	}

	if !cfg.disableLocale {
		prefs, err := acceptLanguagesWithConfig(r, cfg.localeCfg)
		if err != nil {
			return nil, err
		}
		lang := selectMiddlewareLocale(prefs, cfg.supportedLanguages, cfg.defaultLocale)
		if !lang.IsZero() {
			ctx = codes.WithLanguage(ctx, lang)
			changed = true
		}
	}

	if changed {
		return r.WithContext(ctx), nil
	}
	return r, nil
}

func selectMiddlewareLocale(prefs []codes.LanguagePreference, supported []codes.Language, fallback codes.Language) codes.Language {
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

// MustNewMiddleware calls [NewMiddleware] and panics on configuration errors.
func MustNewMiddleware(cfg ...MiddlewareConfig) func(http.Handler) http.Handler {
	mw, err := NewMiddleware(cfg...)
	if err != nil {
		panic(err)
	}
	return mw
}

// HandlerFunc is an HTTP handler function that returns an error to be written as
// a structured HTTP/1.1+JSON error response by [NewHandler].
type HandlerFunc func(w http.ResponseWriter, r *http.Request) error

// NewHandler adapts fn into a standard [http.Handler] that writes any non-nil
// returned error using [WriteError] with opts.
//
// It validates fn and opts eagerly, returning [ErrInvalidOption] if fn is nil,
// any option is invalid, or more than one [ErrorOptions] value is supplied.
// The returned handler is safe for concurrent use.
func NewHandler(fn HandlerFunc, opts ...ErrorOptions) (http.Handler, error) {
	if fn == nil {
		return nil, fmt.Errorf("%w: handler function must not be nil", ErrInvalidOption)
	}
	cfg, err := buildWriteErrorConfig(opts)
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := fn(w, r); err != nil {
			_ = writeErrorWithConfig(w, err, cfg)
		}
	}), nil
}

// MustNewHandler calls [NewHandler] and panics on configuration errors.
func MustNewHandler(fn HandlerFunc, opts ...ErrorOptions) http.Handler {
	h, err := NewHandler(fn, opts...)
	if err != nil {
		panic(err)
	}
	return h
}
