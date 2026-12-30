package codes

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/language"
)

// LanguageOptions configures [ParseLanguage] and [MustParseLanguage].
//
// The zero value parses BCP-47 tags case-insensitively, suppresses default scripts,
// canonicalizes deprecated subtags, applies no allowlist, attaches no field violation,
// and uses [DefaultErrorDomain].
// Multiple structs merge left to right: boolean flags combine with logical OR,
// Allowed slices append, and non-empty Field and ErrorDomain strings validate and
// overwrite earlier values.
// Invalid Allowed entries, blank/invalid Field values, or invalid ASCII ErrorDomain
// values fail with [ErrInvalidOption].
type LanguageOptions struct {
	// CaseSensitive requires input tags to already use canonical BCP-47 letter case.
	CaseSensitive bool
	// DisableSuppressScript preserves explicit default scripts such as "Latn" in "en-Latn-US".
	DisableSuppressScript bool
	// DisableCanonicalizeDeprecated preserves deprecated subtags such as "iw" instead of replacing them.
	DisableCanonicalizeDeprecated bool
	// Allowed restricts parsed canonical tags to the listed values when non-empty.
	Allowed []string
	// Field attaches an [aipstatus.BadRequest] violation targeting Field on validation errors when non-empty.
	Field string
	// ErrorDomain overrides [DefaultErrorDomain] on validation errors when non-empty.
	ErrorDomain string
}

type languageConfig struct {
	errCfg                        errorConfig
	caseSensitive                 bool
	disableSuppressScript         bool
	disableCanonicalizeDeprecated bool
	rawAllowed                    []string
}

// Language is an immutable, validated IETF BCP-47 language tag.
//
// Language values are comparable and safe for concurrent read access.
// The zero value represents an unset language tag ([Language.IsZero] returns true).
type Language struct {
	tag    string
	base   string
	script string
	region string
}

func applyLanguageOptions(cfg *languageConfig, o LanguageOptions) error {
	if o.CaseSensitive {
		cfg.caseSensitive = true
	}
	if o.DisableSuppressScript {
		cfg.disableSuppressScript = true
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

func buildLanguageConfig(opts []LanguageOptions) (languageConfig, error) {
	var cfg languageConfig
	if len(opts) == 1 {
		if err := applyLanguageOptions(&cfg, opts[0]); err != nil {
			return languageConfig{}, err
		}
		return cfg, nil
	}
	for _, o := range opts {
		if err := applyLanguageOptions(&cfg, o); err != nil {
			return languageConfig{}, err
		}
	}
	return cfg, nil
}

// ParseLanguage validates and canonicalizes an IETF BCP-47 language tag.
//
// By default, parsing is case-insensitive, rejects underscores, whitespace, leading or trailing
// hyphens, consecutive hyphens, and unknown subtags, suppresses default scripts (for example,
// "en-Latn-US" becomes "en-US"), and canonicalizes deprecated subtags (for example, "iw"
// becomes "he").
//
// It returns a plain error wrapping [ErrInvalidOption] for invalid options, or an
// [*aipstatus.Error] wrapping [ErrInvalidUTF8], [ErrInvalidLanguage], or [ErrNotAllowed]
// on validation failure.
func ParseLanguage(s string, opts ...LanguageOptions) (Language, error) {
	cfg, err := buildLanguageConfig(opts)
	if err != nil {
		return Language{}, err
	}

	var allowed []string
	if len(cfg.rawAllowed) > 0 {
		innerCfg := cfg
		innerCfg.rawAllowed = nil
		allowed = make([]string, len(cfg.rawAllowed))
		for i, raw := range cfg.rawAllowed {
			parsed, err := parseLanguageWithConfig(raw, &innerCfg)
			if err != nil {
				return Language{}, fmt.Errorf("%w: invalid allowed language code %q", ErrInvalidOption, raw)
			}
			allowed[i] = parsed.tag
		}
	}

	lang, err := parseLanguageWithConfig(s, &cfg)
	if err != nil {
		return Language{}, err
	}
	if len(allowed) > 0 && !containsString(allowed, lang.tag) {
		return Language{}, cfg.errCfg.notAllowedError(lang.tag)
	}
	return lang, nil
}

// MustParseLanguage calls [ParseLanguage] and panics if validation fails.
func MustParseLanguage(s string, opts ...LanguageOptions) Language {
	l, err := ParseLanguage(s, opts...)
	if err != nil {
		panic(err)
	}
	return l
}

func parseLanguageWithConfig(s string, cfg *languageConfig) (Language, error) {
	if !utf8.ValidString(s) {
		return Language{}, cfg.errCfg.invalidUTF8Error()
	}
	if !isWellFormedLanguageSyntax(s) {
		return Language{}, cfg.errCfg.newError(ReasonInvalidLanguage, ErrInvalidLanguage, fmt.Sprintf("Invalid BCP-47 language tag %q.", s), nil)
	}
	if cfg.caseSensitive && !isCanonicalBCP47Case(s) {
		return Language{}, cfg.errCfg.newError(ReasonInvalidLanguage, ErrInvalidLanguage, fmt.Sprintf("BCP-47 language tag %q is not in canonical case.", s), nil)
	}

	canon := language.BCP47
	if cfg.disableSuppressScript {
		canon &^= language.SuppressScript
	}
	if cfg.disableCanonicalizeDeprecated {
		canon &^= language.Deprecated
	}

	parsed, err := canon.Parse(s)
	if err != nil {
		return Language{}, cfg.errCfg.newError(ReasonInvalidLanguage, ErrInvalidLanguage, fmt.Sprintf("Invalid BCP-47 language tag %q.", s), nil)
	}

	b, sc, rg := parsed.Raw()
	var baseStr, scriptStr, regionStr string
	if b != (language.Base{}) {
		baseStr = b.String()
	}
	if sc != (language.Script{}) {
		scriptStr = sc.String()
	}
	if rg != (language.Region{}) {
		regionStr = rg.String()
	}

	return Language{
		tag:    parsed.String(),
		base:   baseStr,
		script: scriptStr,
		region: regionStr,
	}, nil
}

func isWellFormedLanguageSyntax(s string) bool {
	if s == "" || s[0] == '-' || s[len(s)-1] == '-' {
		return false
	}
	prevHyphen := false
	for i := range len(s) {
		b := s[i]
		if b == '-' {
			if prevHyphen {
				return false
			}
			prevHyphen = true
			continue
		}
		prevHyphen = false
		if !isASCIILetter(b) && !isASCIIDigit(b) {
			return false
		}
	}
	return true
}

func isCanonicalBCP47Case(s string) bool {
	inExtension := false
	idx := 0
	rem := s
	for {
		subtag, after, hasMore := strings.Cut(rem, "-")
		switch {
		case idx == 0:
			if !isAllLowerOrDigit(subtag) {
				return false
			}
			inExtension = len(subtag) == 1
		case inExtension:
			if !isAllLowerOrDigit(subtag) {
				return false
			}
		default:
			ok, startsExt := checkCanonicalCoreSubtagCase(subtag)
			if !ok {
				return false
			}
			inExtension = startsExt
		}
		if !hasMore {
			return true
		}
		rem = after
		idx++
	}
}

func checkCanonicalCoreSubtagCase(subtag string) (ok, startsExtension bool) {
	switch {
	case len(subtag) == 1:
		return isAllLowerOrDigit(subtag), true
	case len(subtag) == 2 && isASCIILetter(subtag[0]) && isASCIILetter(subtag[1]):
		return isASCIIUpper(subtag[0]) && isASCIIUpper(subtag[1]), false
	case len(subtag) == 4 && isAllASCIILetters(subtag):
		return isASCIIUpper(subtag[0]) && isASCIILower(subtag[1]) && isASCIILower(subtag[2]) && isASCIILower(subtag[3]), false
	default:
		return isAllLowerOrDigit(subtag), false
	}
}

func isAllASCIILetters(s string) bool {
	for i := range len(s) {
		if !isASCIILetter(s[i]) {
			return false
		}
	}
	return true
}

func isAllLowerOrDigit(s string) bool {
	for i := range len(s) {
		if isASCIIUpper(s[i]) {
			return false
		}
	}
	return true
}

// IsZero reports whether l is the zero [Language].
func (l Language) IsZero() bool {
	return l.tag == ""
}

// String returns the canonical BCP-47 language tag string, or "" for the zero [Language].
func (l Language) String() string {
	return l.tag
}

// Base returns the primary language subtag (such as "en"), or "" when unspecified.
func (l Language) Base() string {
	return l.base
}

// Script returns the 4-letter script subtag (such as "Hans"), or "" when unspecified or suppressed.
func (l Language) Script() string {
	return l.script
}

// Region returns the region subtag (such as "US"), or "" when unspecified.
func (l Language) Region() string {
	return l.region
}

// MarshalText implements [encoding.TextMarshaler], encoding l as its canonical BCP-47 tag
// or empty bytes for the zero value.
func (l Language) MarshalText() ([]byte, error) {
	if l.IsZero() {
		return []byte(""), nil
	}
	return []byte(l.tag), nil
}

// UnmarshalText implements [encoding.TextUnmarshaler], decoding a BCP-47 language tag with
// default [ParseLanguage] rules or empty text into the zero value.
func (l *Language) UnmarshalText(text []byte) error {
	if l == nil {
		return errorConfig{}.newError(ReasonInvalidLanguage, ErrInvalidLanguage, "Cannot unmarshal into nil Language.", nil)
	}
	if len(text) == 0 {
		*l = Language{}
		return nil
	}
	parsed, err := ParseLanguage(string(text))
	if err != nil {
		return err
	}
	*l = parsed
	return nil
}
