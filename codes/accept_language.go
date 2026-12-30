package codes

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// LanguagePreference represents a single parsed entry from an RFC 9110
// Accept-Language header.
// When Wildcard is true, the entry represents "*" and Language is the zero [Language].
// Quality is a weight in [0.0, 1.0], where 0.0 explicitly excludes matching languages.
type LanguagePreference struct {
	Language Language
	Wildcard bool
	Quality  float64
}

// AcceptLanguageOptions configures [ParseAcceptLanguage].
//
// The zero value uses [DefaultMaxAcceptLanguageLength], [DefaultMaxAcceptLanguageItems],
// strict entry validation, no [aipstatus.BadRequest] field violation, and [DefaultErrorDomain].
// Negative MaxLength or MaxItems, a non-empty Field that is blank or invalid UTF-8, or a
// non-empty ErrorDomain that is not printable non-whitespace ASCII fail with [ErrInvalidOption].
type AcceptLanguageOptions struct {
	// MaxLength limits the maximum accepted header byte length (0 uses [DefaultMaxAcceptLanguageLength]).
	MaxLength int
	// MaxItems limits the maximum accepted non-empty comma-separated entries (0 uses [DefaultMaxAcceptLanguageItems]).
	MaxItems int
	// IgnoreInvalid skips malformed language tags, weights, and extra parameters instead of returning [ErrInvalidAcceptLanguage].
	IgnoreInvalid bool
	// Field, when non-empty, attaches an [aipstatus.BadRequest] violation targeting Field on validation errors.
	Field string
	// ErrorDomain, when non-empty, overrides [DefaultErrorDomain] on validation errors.
	ErrorDomain string
}

type acceptLanguageConfig struct {
	errCfg        errorConfig
	maxLen        int
	maxItems      int
	ignoreInvalid bool
}

func buildAcceptLanguageConfig(opts []AcceptLanguageOptions) (acceptLanguageConfig, error) {
	if len(opts) > 1 {
		return acceptLanguageConfig{}, fmt.Errorf("%w: at most one AcceptLanguageOptions may be provided", ErrInvalidOption)
	}
	cfg := acceptLanguageConfig{
		maxLen:   DefaultMaxAcceptLanguageLength,
		maxItems: DefaultMaxAcceptLanguageItems,
	}
	if len(opts) == 0 {
		return cfg, nil
	}
	o := opts[0]
	if o.MaxLength < 0 {
		return acceptLanguageConfig{}, fmt.Errorf("%w: max Accept-Language length must not be negative", ErrInvalidOption)
	}
	if o.MaxLength > 0 {
		cfg.maxLen = o.MaxLength
	}
	if o.MaxItems < 0 {
		return acceptLanguageConfig{}, fmt.Errorf("%w: max Accept-Language items must not be negative", ErrInvalidOption)
	}
	if o.MaxItems > 0 {
		cfg.maxItems = o.MaxItems
	}
	cfg.ignoreInvalid = o.IgnoreInvalid
	if o.Field != "" {
		if err := applyFieldOption(&cfg.errCfg, o.Field); err != nil {
			return acceptLanguageConfig{}, err
		}
	}
	if o.ErrorDomain != "" {
		if err := applyDomainOption(&cfg.errCfg, o.ErrorDomain); err != nil {
			return acceptLanguageConfig{}, err
		}
	}
	return cfg, nil
}

// ParseAcceptLanguage parses an RFC 9110 Accept-Language header value into
// canonicalized [LanguagePreference] entries sorted by descending Quality while
// preserving input order on ties.
//
// Empty, whitespace-only, or comma-only headers return (nil, nil). Entries with
// quality 0 are retained so [NegotiateLanguage] can enforce explicit exclusions.
// Header byte length, UTF-8 validity, and total entry count are validated before
// parsing individual entries even when [AcceptLanguageOptions.IgnoreInvalid] is true.
//
// Supplying more than one [AcceptLanguageOptions] struct or invalid option fields
// returns a plain error wrapping [ErrInvalidOption]. Validation failures return an
// [*aipstatus.Error] with [aipstatus.CodeInvalidArgument] wrapping
// [ErrAcceptLanguageTooLong], [ErrInvalidUTF8], [ErrTooManyLanguages], or
// [ErrInvalidAcceptLanguage].
func ParseAcceptLanguage(header string, opts ...AcceptLanguageOptions) ([]LanguagePreference, error) {
	cfg, err := buildAcceptLanguageConfig(opts)
	if err != nil {
		return nil, err
	}
	if len(header) > cfg.maxLen {
		return nil, cfg.errCfg.newError(
			ReasonAcceptLanguageTooLong,
			ErrAcceptLanguageTooLong,
			fmt.Sprintf("Accept-Language header exceeds maximum length of %d bytes.", cfg.maxLen),
			map[string]string{"max_length": strconv.Itoa(cfg.maxLen)},
		)
	}
	if !utf8.ValidString(header) {
		return nil, cfg.errCfg.invalidUTF8Error()
	}
	if trimOWS(header) == "" {
		return nil, nil
	}

	itemCount, err := countAcceptLanguageItems(header, cfg)
	if err != nil {
		return nil, err
	}
	if itemCount == 0 {
		return nil, nil
	}

	prefs := make([]LanguagePreference, 0, itemCount)
	rem := header
	for {
		var part string
		var hasMore bool
		part, rem, hasMore = strings.Cut(rem, ",")
		item := trimOWS(part)
		if item != "" {
			pref, ok, err := parseLanguagePreferenceItem(item, cfg)
			if err != nil {
				return nil, err
			}
			if ok {
				prefs = append(prefs, pref)
			}
		}
		if !hasMore {
			break
		}
	}

	if len(prefs) == 0 {
		return nil, nil
	}
	if len(prefs) > 1 {
		slices.SortStableFunc(prefs, func(a, b LanguagePreference) int {
			return cmp.Compare(b.Quality, a.Quality)
		})
	}
	return prefs, nil
}

func countAcceptLanguageItems(header string, cfg acceptLanguageConfig) (int, error) {
	itemCount := 0
	rem := header
	for {
		var part string
		var hasMore bool
		part, rem, hasMore = strings.Cut(rem, ",")
		if trimOWS(part) != "" {
			itemCount++
			if itemCount > cfg.maxItems {
				return 0, cfg.errCfg.newError(
					ReasonTooManyLanguages,
					ErrTooManyLanguages,
					fmt.Sprintf("Accept-Language header exceeds maximum of %d items.", cfg.maxItems),
					map[string]string{"max_items": strconv.Itoa(cfg.maxItems)},
				)
			}
		}
		if !hasMore {
			return itemCount, nil
		}
	}
}

func parseLanguagePreferenceItem(item string, cfg acceptLanguageConfig) (LanguagePreference, bool, error) {
	langPart, paramPart, hasParam := strings.Cut(item, ";")
	langPart = trimOWS(langPart)
	if langPart == "" {
		if cfg.ignoreInvalid {
			return LanguagePreference{}, false, nil
		}
		return LanguagePreference{}, false, cfg.errCfg.newError(
			ReasonInvalidAcceptLanguage,
			ErrInvalidAcceptLanguage,
			fmt.Sprintf("Invalid Accept-Language entry %q.", item),
			map[string]string{"entry": item, "language": ""},
		)
	}

	quality := 1.0
	if hasParam {
		q, ok, err := parseItemQuality(item, langPart, paramPart, cfg)
		if err != nil || !ok {
			return LanguagePreference{}, false, err
		}
		quality = q
	}

	if langPart == "*" {
		return LanguagePreference{Wildcard: true, Quality: quality}, true, nil
	}

	var defaultLangCfg languageConfig
	lang, err := parseLanguageWithConfig(langPart, &defaultLangCfg)
	if err != nil {
		if cfg.ignoreInvalid {
			return LanguagePreference{}, false, nil
		}
		return LanguagePreference{}, false, cfg.errCfg.newError(
			ReasonInvalidAcceptLanguage,
			ErrInvalidAcceptLanguage,
			fmt.Sprintf("Invalid language tag %q in Accept-Language header.", langPart),
			map[string]string{"entry": item, "language": langPart},
		)
	}
	return LanguagePreference{Language: lang, Quality: quality}, true, nil
}

func parseItemQuality(item, langPart, paramPart string, cfg acceptLanguageConfig) (float64, bool, error) {
	if strings.ContainsRune(paramPart, ';') {
		if cfg.ignoreInvalid {
			return 0, false, nil
		}
		return 0, false, cfg.errCfg.newError(
			ReasonInvalidAcceptLanguage,
			ErrInvalidAcceptLanguage,
			fmt.Sprintf("Unexpected parameters in Accept-Language entry %q.", item),
			map[string]string{"entry": item, "language": langPart},
		)
	}
	q, ok := parseQualityParam(trimOWS(paramPart))
	if !ok {
		if cfg.ignoreInvalid {
			return 0, false, nil
		}
		return 0, false, cfg.errCfg.newError(
			ReasonInvalidAcceptLanguage,
			ErrInvalidAcceptLanguage,
			fmt.Sprintf("Invalid quality value in Accept-Language entry %q.", item),
			map[string]string{"entry": item, "language": langPart},
		)
	}
	return q, true, nil
}

func parseQualityParam(param string) (float64, bool) {
	if len(param) < 3 || (param[0] != 'q' && param[0] != 'Q') || param[1] != '=' {
		return 0, false
	}
	val := param[2:]
	switch val[0] {
	case '1':
		if len(val) == 1 {
			return 1.0, true
		}
		if val[1] != '.' || len(val) > 5 {
			return 0, false
		}
		for i := 2; i < len(val); i++ {
			if val[i] != '0' {
				return 0, false
			}
		}
		return 1.0, true
	case '0':
		if len(val) == 1 {
			return 0.0, true
		}
		if val[1] != '.' || len(val) > 5 {
			return 0, false
		}
		millis := 0
		scale := 100
		for i := 2; i < len(val); i++ {
			b := val[i]
			if !isASCIIDigit(b) {
				return 0, false
			}
			millis += int(b-'0') * scale
			scale /= 10
		}
		return float64(millis) / 1000.0, true
	default:
		return 0, false
	}
}

// NegotiateLanguage selects the best matching language from supported given
// client preferences prefs, returning (fallback, false) when supported or prefs
// is empty or no supported language is acceptable.
//
// Each supported language is scored against its most specific matching preference:
// exact tag match, subtag prefix match, subtag truncation, same base and script
// sibling, or wildcard. Equal-specificity q=0 exclusions take precedence over
// positive weights, and excluded ranges cannot fall back to less specific ranges
// or wildcards. Ties break by higher quality, higher specificity, earlier prefs
// order, and earlier supported order. Zero [Language] values and NaN or negative
// quality values are ignored, and qualities above 1.0 are clamped to 1.0.
func NegotiateLanguage(prefs []LanguagePreference, supported []Language, fallback Language) (Language, bool) {
	if len(supported) == 0 || len(prefs) == 0 {
		return fallback, false
	}

	var bestLang Language
	bestQuality := 0.0
	bestSpec := 0
	bestPrefIdx := math.MaxInt
	found := false

	for _, cand := range supported {
		if cand.IsZero() {
			continue
		}
		q, spec, prefIdx := scoreLanguageCandidate(cand, prefs)
		if q <= 0 {
			continue
		}
		if !found ||
			q > bestQuality ||
			(q == bestQuality && spec > bestSpec) ||
			(q == bestQuality && spec == bestSpec && prefIdx < bestPrefIdx) {
			bestLang = cand
			bestQuality = q
			bestSpec = spec
			bestPrefIdx = prefIdx
			found = true
		}
	}

	if !found {
		return fallback, false
	}
	return bestLang, true
}

func scoreLanguageCandidate(cand Language, prefs []LanguagePreference) (quality float64, spec int, prefIdx int) {
	candTag := cand.String()
	candBase := cand.Base()
	candScript := cand.Script()

	bestSpec := 0
	bestQuality := 0.0
	bestPrefIdx := math.MaxInt

	for i, pref := range prefs {
		q := pref.Quality
		if math.IsNaN(q) || q < 0 {
			continue
		}
		if q > 1 {
			q = 1
		}
		s, exclApplicable := languageMatchSpecificity(pref, candTag, candBase, candScript)
		if s == 0 {
			continue
		}
		if q == 0 && !exclApplicable {
			continue
		}

		switch {
		case s > bestSpec:
			bestSpec = s
			bestQuality = q
			bestPrefIdx = i
		case s == bestSpec:
			if q == 0 {
				bestQuality = 0
				bestPrefIdx = i
			} else if bestQuality > 0 && q > bestQuality {
				bestQuality = q
				bestPrefIdx = i
			}
		}
	}
	return bestQuality, bestSpec, bestPrefIdx
}

func languageMatchSpecificity(pref LanguagePreference, candTag, candBase, candScript string) (spec int, exclApplicable bool) {
	if pref.Wildcard {
		return 1, true
	}
	if pref.Language.IsZero() {
		return 0, false
	}
	prefTag := pref.Language.String()
	if strings.EqualFold(prefTag, candTag) {
		return 1000, true
	}
	if n, ok := subtagPrefixDepth(prefTag, candTag); ok {
		return 500 + n, true
	}
	if n, ok := subtagPrefixDepth(candTag, prefTag); ok {
		return 300 + n, false
	}
	if pref.Language.Base() != "" && pref.Language.Base() == candBase && pref.Language.Script() == candScript {
		return 100, false
	}
	return 0, false
}

func subtagPrefixDepth(prefix, full string) (int, bool) {
	if len(full) <= len(prefix) || full[len(prefix)] != '-' {
		return 0, false
	}
	if !strings.EqualFold(full[:len(prefix)], prefix) {
		return 0, false
	}
	return strings.Count(prefix, "-") + 1, true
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
