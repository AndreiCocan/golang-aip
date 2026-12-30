package aipgrpc

import (
	"context"
	"fmt"
	"slices"

	"google.golang.org/grpc"

	"github.com/AndreiCocan/golang-aip/codes"
	"github.com/AndreiCocan/golang-aip/fields"
)

// InterceptorConfig configures [NewUnaryServerInterceptor],
// [MustNewUnaryServerInterceptor], [NewStreamServerInterceptor], and
// [MustNewStreamServerInterceptor].
//
// The zero value enables side-channel field mask extraction, enables
// accept-language extraction with a fallback locale of "en-US", and converts
// errors using default [ErrorOptions]. All sub-configs are validated eagerly
// at construction time even when DisableFieldMask or DisableLocale is true.
// When FieldMask.ErrorDomain or Locale.ErrorDomain is empty, it inherits
// Errors.ErrorDomain.
type InterceptorConfig struct {
	// DisableFieldMask disables side-channel field mask extraction.
	DisableFieldMask bool
	// DisableLocale disables accept-language parsing and locale negotiation.
	DisableLocale bool
	// SupportedLanguages configures the supported language set used with
	// [codes.NegotiateLanguage]. The slice is cloned during construction; any
	// zero [codes.Language] element fails with [ErrInvalidOption].
	SupportedLanguages []codes.Language
	// DefaultLocale overrides the fallback [codes.Language] stored in request
	// context when no accept-language preference matches. Zero defaults to "en-US".
	DefaultLocale codes.Language
	// Errors configures gRPC status error conversion and domain defaults.
	Errors ErrorOptions
	// FieldMask configures incoming field mask metadata extraction.
	FieldMask FieldMaskOptions
	// Locale configures incoming accept-language metadata parsing.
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

// NewUnaryServerInterceptor constructs a [grpc.UnaryServerInterceptor] that
// extracts side-channel field masks into [fields.WithMask] (when present) and
// resolves request locales into [codes.WithLanguage] from incoming gRPC
// metadata, then converts any extraction or handler error into a gRPC status
// error using [ToError].
//
// Unless [InterceptorConfig.DisableLocale] is true, requests with no matching
// accept-language preference receive [InterceptorConfig.DefaultLocale] ("en-US"
// when zero). All fields and sub-configs are validated eagerly at construction
// time; invalid configuration or passing more than one [InterceptorConfig]
// value returns an error wrapping [ErrInvalidOption]. The returned interceptor
// is immutable and safe for concurrent use.
func NewUnaryServerInterceptor(cfg ...InterceptorConfig) (grpc.UnaryServerInterceptor, error) {
	resolved, err := buildInterceptorConfig(cfg)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		if handler == nil {
			return nil, fmt.Errorf("%w: unary handler must not be nil", ErrInvalidOption)
		}
		enriched, _, extractErr := enrichIncomingContext(ctx, resolved)
		if extractErr != nil {
			return nil, toErrorWithConfig(extractErr, resolved.toErrCfg)
		}
		resp, err := handler(enriched, req)
		if err != nil {
			return nil, toErrorWithConfig(err, resolved.toErrCfg)
		}
		return resp, nil
	}, nil
}

// MustNewUnaryServerInterceptor calls [NewUnaryServerInterceptor] and panics on configuration errors.
func MustNewUnaryServerInterceptor(cfg ...InterceptorConfig) grpc.UnaryServerInterceptor {
	interceptor, err := NewUnaryServerInterceptor(cfg...)
	if err != nil {
		panic(err)
	}
	return interceptor
}

type wrappedServerStream struct {
	grpc.ServerStream
	ctx context.Context //nolint:containedctx // grpc.ServerStream requires storing the derived context to override Context().
}

func (w *wrappedServerStream) Context() context.Context {
	return w.ctx
}

// NewStreamServerInterceptor constructs a [grpc.StreamServerInterceptor] that
// extracts side-channel field masks into [fields.WithMask] (when present) and
// resolves request locales into [codes.WithLanguage] from incoming gRPC
// metadata, then converts any extraction or handler error into a gRPC status
// error using [ToError].
//
// Unless [InterceptorConfig.DisableLocale] is true, streams with no matching
// accept-language preference receive [InterceptorConfig.DefaultLocale] ("en-US"
// when zero). All fields and sub-configs are validated eagerly at construction
// time; invalid configuration or passing more than one [InterceptorConfig]
// value returns an error wrapping [ErrInvalidOption]. The returned interceptor
// is immutable and safe for concurrent use.
func NewStreamServerInterceptor(cfg ...InterceptorConfig) (grpc.StreamServerInterceptor, error) {
	resolved, err := buildInterceptorConfig(cfg)
	if err != nil {
		return nil, err
	}
	return func(srv any, ss grpc.ServerStream, _ *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		if handler == nil {
			return fmt.Errorf("%w: stream handler must not be nil", ErrInvalidOption)
		}
		if ss == nil {
			if err := handler(srv, nil); err != nil {
				return toErrorWithConfig(err, resolved.toErrCfg)
			}
			return nil
		}
		enriched, changed, extractErr := enrichIncomingContext(ss.Context(), resolved)
		if extractErr != nil {
			return toErrorWithConfig(extractErr, resolved.toErrCfg)
		}
		stream := ss
		if changed {
			stream = &wrappedServerStream{ServerStream: ss, ctx: enriched}
		}
		if err := handler(srv, stream); err != nil {
			return toErrorWithConfig(err, resolved.toErrCfg)
		}
		return nil
	}, nil
}

// MustNewStreamServerInterceptor calls [NewStreamServerInterceptor] and panics on configuration errors.
func MustNewStreamServerInterceptor(cfg ...InterceptorConfig) grpc.StreamServerInterceptor {
	interceptor, err := NewStreamServerInterceptor(cfg...)
	if err != nil {
		panic(err)
	}
	return interceptor
}

func enrichIncomingContext(ctx context.Context, cfg interceptorConfig) (context.Context, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	changed := false

	if !cfg.disableFieldMask {
		mask, err := extractFieldMaskWithConfig(ctx, cfg.maskCfg)
		if err != nil {
			return nil, false, err
		}
		if !mask.IsOmitted() {
			ctx = fields.WithMask(ctx, mask)
			changed = true
		}
	}

	if !cfg.disableLocale {
		prefs, err := acceptLanguagesWithConfig(ctx, cfg.localeCfg)
		if err != nil {
			return nil, false, err
		}
		lang := selectInterceptorLocale(prefs, cfg.supportedLanguages, cfg.defaultLocale)
		if !lang.IsZero() {
			ctx = codes.WithLanguage(ctx, lang)
			changed = true
		}
	}

	return ctx, changed, nil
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
