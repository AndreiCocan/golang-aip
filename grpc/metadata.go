package aipgrpc

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"google.golang.org/grpc/metadata"

	"github.com/AndreiCocan/golang-aip/codes"
	"github.com/AndreiCocan/golang-aip/fields"
)

// FieldMaskOptions configures [ExtractFieldMask] and [InterceptorConfig.FieldMask].
// The zero value reads [MetadataKeyFieldMask], enforces [DefaultMaxFieldMaskLength],
// and uses [DefaultErrorDomain] (or inherits [InterceptorConfig.Errors].ErrorDomain
// inside server interceptors).
type FieldMaskOptions struct {
	// ErrorDomain overrides [DefaultErrorDomain] on structured errors when non-empty.
	// Must consist of printable non-whitespace ASCII characters (0x21..0x7E).
	ErrorDomain string
	// MetadataKey overrides [MetadataKeyFieldMask] when non-empty.
	// Valid keys consist of ASCII letters, digits, '_', '-', or '.', do not end in
	// "-bin", and are normalized to lowercase.
	MetadataKey string
	// MaxLength overrides [DefaultMaxFieldMaskLength] when positive.
	// Negative values fail with [ErrInvalidOption].
	MaxLength int
	// ParseOptions forwards [fields.ParseOptions] to [fields.Parse].
	// Empty ErrorDomain and Field values default to the configured domain and metadata key.
	ParseOptions fields.ParseOptions
}

// SetFieldMaskOptions configures [SetFieldMask].
// The zero value writes under [MetadataKeyFieldMask].
type SetFieldMaskOptions struct {
	// MetadataKey overrides [MetadataKeyFieldMask] when non-empty.
	// Valid keys consist of ASCII letters, digits, '_', '-', or '.', do not end in
	// "-bin", and are normalized to lowercase.
	MetadataKey string
}

// LocaleOptions configures [AcceptLanguages], [RequestLocale], and
// [InterceptorConfig.Locale].
// The zero value enforces [codes.DefaultMaxAcceptLanguageLength],
// [codes.DefaultMaxAcceptLanguageItems], strict entry validation, and
// [DefaultErrorDomain] (or inherits [InterceptorConfig.Errors].ErrorDomain
// inside server interceptors).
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

type fieldMaskConfig struct {
	errCfg            errorConfig
	metadataKey       string
	maxLen            int
	effectiveParseOpt fields.ParseOptions
}

func validateFieldMaskParseOptions(opts fields.ParseOptions) error {
	if opts == (fields.ParseOptions{}) {
		return nil
	}
	if _, err := fields.Parse("", opts); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidOption, err)
	}
	return nil
}

func buildFieldMaskConfig(opts []FieldMaskOptions) (fieldMaskConfig, error) {
	opt, err := singleOption(opts)
	if err != nil {
		return fieldMaskConfig{}, err
	}
	return buildFieldMaskConfigFromOption(opt)
}

func buildFieldMaskConfigFromOption(opt FieldMaskOptions) (fieldMaskConfig, error) {
	cfg := fieldMaskConfig{
		metadataKey: MetadataKeyFieldMask,
		maxLen:      DefaultMaxFieldMaskLength,
	}
	if err := applyDomainOption(&cfg.errCfg, opt.ErrorDomain); err != nil {
		return fieldMaskConfig{}, err
	}
	if opt.MetadataKey != "" {
		normalized, ok := normalizeFieldMaskMetadataKey(opt.MetadataKey)
		if !ok {
			return fieldMaskConfig{}, fmt.Errorf("%w: invalid field mask metadata key %q", ErrInvalidOption, opt.MetadataKey)
		}
		cfg.metadataKey = normalized
	}
	if opt.MaxLength < 0 {
		return fieldMaskConfig{}, fmt.Errorf("%w: max field mask length must not be negative", ErrInvalidOption)
	}
	if opt.MaxLength > 0 {
		cfg.maxLen = opt.MaxLength
	}
	if err := validateFieldMaskParseOptions(opt.ParseOptions); err != nil {
		return fieldMaskConfig{}, err
	}
	effective := opt.ParseOptions
	if effective.ErrorDomain == "" {
		effective.ErrorDomain = cfg.errCfg.effectiveDomain()
	}
	if effective.Field == "" {
		effective.Field = cfg.metadataKey
	}
	cfg.effectiveParseOpt = effective
	return cfg, nil
}

func normalizeFieldMaskMetadataKey(key string) (string, bool) {
	if key == "" {
		return "", false
	}
	for i := range len(key) {
		b := key[i]
		isValid := (b >= '0' && b <= '9') ||
			(b >= 'a' && b <= 'z') ||
			(b >= 'A' && b <= 'Z') ||
			b == '_' || b == '-' || b == '.'
		if !isValid {
			return "", false
		}
	}
	lower := strings.ToLower(key)
	if strings.HasSuffix(lower, "-bin") {
		return "", false
	}
	return lower, true
}

// ExtractFieldMask extracts and parses a side-channel partial-response [fields.Mask]
// from incoming gRPC metadata on ctx (default key [MetadataKeyFieldMask]).
//
// Multiple metadata values for the key are trimmed of optional ASCII whitespace and
// joined with commas after verifying the combined byte length. When the metadata key
// is absent, ExtractFieldMask returns ([fields.Omitted], nil); an explicitly present
// empty value returns ([fields.Empty], nil). Passing a nil ctx, invalid options, or
// more than one [FieldMaskOptions] value returns [ErrInvalidOption]; validation
// failures return [*aipstatus.Error] wrapping [ErrFieldMaskTooLong], [ErrInvalidUTF8],
// or a [fields.Parse] validation error.
func ExtractFieldMask(ctx context.Context, opts ...FieldMaskOptions) (fields.Mask, error) {
	if ctx == nil {
		return fields.Omitted(), fmt.Errorf("%w: context must not be nil", ErrInvalidOption)
	}
	cfg, err := buildFieldMaskConfig(opts)
	if err != nil {
		return fields.Omitted(), err
	}
	return extractFieldMaskWithConfig(ctx, cfg)
}

func extractFieldMaskWithConfig(ctx context.Context, cfg fieldMaskConfig) (fields.Mask, error) {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return fields.Omitted(), nil
	}
	vals := md.Get(cfg.metadataKey)
	if len(vals) == 0 {
		return fields.Omitted(), nil
	}

	raw, err := joinFieldMaskValues(vals, cfg)
	if err != nil {
		return fields.Omitted(), err
	}
	if !utf8.ValidString(raw) {
		return fields.Omitted(), cfg.errCfg.newFieldError(
			cfg.metadataKey,
			ReasonInvalidUTF8,
			ErrInvalidUTF8,
			"Field mask must be valid UTF-8.",
			nil,
		)
	}

	return fields.Parse(raw, cfg.effectiveParseOpt)
}

func joinFieldMaskValues(vals []string, cfg fieldMaskConfig) (string, error) {
	if len(vals) == 1 {
		trimmed := trimOWS(vals[0])
		if len(trimmed) > cfg.maxLen {
			return "", fieldMaskTooLongError(cfg)
		}
		return trimmed, nil
	}
	totalLen := 0
	for i, v := range vals {
		trimmedLen := len(trimOWS(v))
		sepLen := 0
		if i > 0 {
			sepLen = 1
		}
		if sepLen > cfg.maxLen-totalLen || trimmedLen > cfg.maxLen-totalLen-sepLen {
			return "", fieldMaskTooLongError(cfg)
		}
		totalLen += sepLen + trimmedLen
	}
	var sb strings.Builder
	sb.Grow(totalLen)
	for i, v := range vals {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(trimOWS(v))
	}
	return sb.String(), nil
}

func fieldMaskTooLongError(cfg fieldMaskConfig) error {
	return cfg.errCfg.newFieldError(
		cfg.metadataKey,
		ReasonFieldMaskTooLong,
		ErrFieldMaskTooLong,
		fmt.Sprintf("Field mask exceeds maximum length of %d bytes.", cfg.maxLen),
		map[string]string{"max_length": strconv.Itoa(cfg.maxLen)},
	)
}

// SetFieldMask writes mask into outgoing gRPC metadata on ctx under the
// configured metadata key (default [MetadataKeyFieldMask]) without mutating any
// existing metadata map attached to ctx.
//
// When mask is omitted ([fields.Mask.IsOmitted]), SetFieldMask deletes the key
// from a copy of outgoing metadata, or returns ctx unchanged without allocating
// when the key is absent. An explicitly empty mask sets the key to "". It
// returns an error wrapping [ErrInvalidOption] if ctx is nil, any option is
// invalid, or more than one [SetFieldMaskOptions] value is supplied.
func SetFieldMask(ctx context.Context, mask fields.Mask, opts ...SetFieldMaskOptions) (context.Context, error) {
	if ctx == nil {
		return nil, fmt.Errorf("%w: context must not be nil", ErrInvalidOption)
	}
	opt, err := singleOption(opts)
	if err != nil {
		return nil, err
	}
	key := MetadataKeyFieldMask
	if opt.MetadataKey != "" {
		normalized, valid := normalizeFieldMaskMetadataKey(opt.MetadataKey)
		if !valid {
			return nil, fmt.Errorf("%w: invalid field mask metadata key %q", ErrInvalidOption, opt.MetadataKey)
		}
		key = normalized
	}

	if mask.IsOmitted() {
		if len(metadata.ValueFromOutgoingContext(ctx, key)) == 0 {
			return ctx, nil
		}
		md, ok := metadata.FromOutgoingContext(ctx)
		if !ok {
			return ctx, nil
		}
		copied := md.Copy()
		delete(copied, key)
		return metadata.NewOutgoingContext(ctx, copied), nil
	}

	md, ok := metadata.FromOutgoingContext(ctx)
	var copied metadata.MD
	if ok {
		copied = md.Copy()
	} else {
		copied = make(metadata.MD, 1)
	}
	copied[key] = []string{mask.String()}
	return metadata.NewOutgoingContext(ctx, copied), nil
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
		return localeConfig{}, fmt.Errorf("%w: max accept-language length must not be negative", ErrInvalidOption)
	}
	if opt.MaxLength > 0 {
		cfg.maxLen = opt.MaxLength
	}
	if opt.MaxItems < 0 {
		return localeConfig{}, fmt.Errorf("%w: max accept-language items must not be negative", ErrInvalidOption)
	}
	if opt.MaxItems > 0 {
		cfg.maxItems = opt.MaxItems
	}
	return cfg, nil
}

// AcceptLanguages extracts and parses the incoming accept-language metadata
// value(s) on ctx via [codes.ParseAcceptLanguage].
//
// Multiple metadata values are joined with ", " after verifying the combined
// byte length without overflowing. It returns (nil, nil) when no accept-language
// metadata is present, or [ErrInvalidOption] if ctx is nil, any option is invalid,
// or more than one [LocaleOptions] value is supplied. Validation failures return
// structured [*aipstatus.Error] values whose causes wrap
// [codes.ErrAcceptLanguageTooLong], [codes.ErrInvalidUTF8],
// [codes.ErrTooManyLanguages], or [codes.ErrInvalidAcceptLanguage].
func AcceptLanguages(ctx context.Context, opts ...LocaleOptions) ([]codes.LanguagePreference, error) {
	if ctx == nil {
		return nil, fmt.Errorf("%w: context must not be nil", ErrInvalidOption)
	}
	cfg, err := buildLocaleConfig(opts)
	if err != nil {
		return nil, err
	}
	return acceptLanguagesWithConfig(ctx, cfg)
}

func acceptLanguagesWithConfig(ctx context.Context, cfg localeConfig) ([]codes.LanguagePreference, error) {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return nil, nil
	}
	vals := md.Get(MetadataKeyAcceptLanguage)
	if len(vals) == 0 {
		return nil, nil
	}
	parseOpts := codes.AcceptLanguageOptions{
		MaxLength:     cfg.maxLen,
		MaxItems:      cfg.maxItems,
		IgnoreInvalid: cfg.ignoreInvalid,
		Field:         MetadataKeyAcceptLanguage,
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
		MetadataKeyAcceptLanguage,
		codes.ReasonAcceptLanguageTooLong,
		codes.ErrAcceptLanguageTooLong,
		fmt.Sprintf("Accept-Language metadata exceeds maximum length of %d bytes.", cfg.maxLen),
		map[string]string{"max_length": strconv.Itoa(cfg.maxLen)},
	)
}

// RequestLocale parses the incoming accept-language metadata on ctx and
// negotiates the best supported language via [codes.NegotiateLanguage],
// returning (fallback, false, nil) when no supported language matches.
//
// Passing a nil ctx, invalid options, or more than one [LocaleOptions] value
// returns [ErrInvalidOption].
func RequestLocale(ctx context.Context, supported []codes.Language, fallback codes.Language, opts ...LocaleOptions) (codes.Language, bool, error) {
	prefs, err := AcceptLanguages(ctx, opts...)
	if err != nil {
		return codes.Language{}, false, err
	}
	lang, matched := codes.NegotiateLanguage(prefs, supported, fallback)
	return lang, matched, nil
}

// SetAcceptLanguage writes langs as a comma-separated [MetadataKeyAcceptLanguage]
// value into outgoing gRPC metadata on ctx without mutating any existing
// metadata map attached to ctx.
//
// When no languages are provided, SetAcceptLanguage deletes the key from a copy
// of outgoing metadata, or returns ctx unchanged without allocating when the key
// is absent. It returns an error wrapping [ErrInvalidOption] if ctx is nil or
// any language is the zero [codes.Language].
func SetAcceptLanguage(ctx context.Context, langs ...codes.Language) (context.Context, error) {
	if ctx == nil {
		return nil, fmt.Errorf("%w: context must not be nil", ErrInvalidOption)
	}
	if len(langs) == 0 {
		if len(metadata.ValueFromOutgoingContext(ctx, MetadataKeyAcceptLanguage)) == 0 {
			return ctx, nil
		}
		md, ok := metadata.FromOutgoingContext(ctx)
		if !ok {
			return ctx, nil
		}
		copied := md.Copy()
		delete(copied, MetadataKeyAcceptLanguage)
		return metadata.NewOutgoingContext(ctx, copied), nil
	}

	totalLen := 0
	for i, lang := range langs {
		if lang.IsZero() {
			return nil, fmt.Errorf("%w: language at index %d must not be zero", ErrInvalidOption, i)
		}
		if i > 0 {
			totalLen += 2
		}
		totalLen += len(lang.String())
	}

	var val string
	if len(langs) == 1 {
		val = langs[0].String()
	} else {
		var sb strings.Builder
		sb.Grow(totalLen)
		for i, lang := range langs {
			if i > 0 {
				sb.WriteString(", ")
			}
			sb.WriteString(lang.String())
		}
		val = sb.String()
	}

	md, ok := metadata.FromOutgoingContext(ctx)
	var copied metadata.MD
	if ok {
		copied = md.Copy()
	} else {
		copied = make(metadata.MD, 1)
	}
	copied[MetadataKeyAcceptLanguage] = []string{val}
	return metadata.NewOutgoingContext(ctx, copied), nil
}

func trimOWS(s string) string {
	start := 0
	for start < len(s) && (s[start] == ' ' || s[start] == '\t') {
		start++
	}
	end := len(s)
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t') {
		end--
	}
	return s[start:end]
}
