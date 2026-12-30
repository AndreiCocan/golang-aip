// Package codes provides validated value types, parsers, context helpers, and
// negotiation helpers for standardized external registry codes: CLDR region codes,
// ISO-4217 currency codes, BCP-47 language tags, RFC 9110 Accept-Language
// preferences, IANA media types, IANA time zones, and ISO-8601 UTC offsets.
//
// All parsed value types enforce invariants at construction time, have useful
// zero values where applicable, and are safe for concurrent read access.
// Runtime validation failures return structured [*aipstatus.Error] values whose
// cause can be matched with [errors.Is] against the exported Err* sentinels;
// invalid option configurations return plain errors wrapping [ErrInvalidOption].
package codes

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

const (
	// DefaultErrorDomain is the default [aipstatus.ErrorInfo] domain attached to validation errors.
	DefaultErrorDomain = "github.com/AndreiCocan/golang-aip/codes"

	// DefaultMaxAcceptLanguageLength is the default maximum byte length accepted by [ParseAcceptLanguage].
	DefaultMaxAcceptLanguageLength = 1024
	// DefaultMaxAcceptLanguageItems is the default maximum number of entries accepted by [ParseAcceptLanguage].
	DefaultMaxAcceptLanguageItems = 32

	// ReasonInvalidUTF8 is the [aipstatus.ErrorInfo] reason used when input contains invalid UTF-8 bytes.
	ReasonInvalidUTF8 = "INVALID_UTF8"
	// ReasonNotAllowed is the [aipstatus.ErrorInfo] reason used when a valid parsed value is absent from a configured allowlist.
	ReasonNotAllowed = "VALUE_NOT_ALLOWED"
	// ReasonInvalidRegion is the [aipstatus.ErrorInfo] reason used when a CLDR region code fails validation.
	ReasonInvalidRegion = "INVALID_REGION_CODE"
	// ReasonInvalidCurrency is the [aipstatus.ErrorInfo] reason used when an ISO-4217 currency code fails validation.
	ReasonInvalidCurrency = "INVALID_CURRENCY_CODE"
	// ReasonInvalidLanguage is the [aipstatus.ErrorInfo] reason used when a BCP-47 language tag fails validation.
	ReasonInvalidLanguage = "INVALID_LANGUAGE_CODE"
	// ReasonInvalidAcceptLanguage is the [aipstatus.ErrorInfo] reason used when an Accept-Language entry is malformed.
	ReasonInvalidAcceptLanguage = "INVALID_ACCEPT_LANGUAGE"
	// ReasonAcceptLanguageTooLong is the [aipstatus.ErrorInfo] reason used when an Accept-Language header exceeds the maximum byte length.
	ReasonAcceptLanguageTooLong = "ACCEPT_LANGUAGE_TOO_LONG"
	// ReasonTooManyLanguages is the [aipstatus.ErrorInfo] reason used when an Accept-Language header exceeds the maximum entry count.
	ReasonTooManyLanguages = "TOO_MANY_LANGUAGES"
	// ReasonInvalidMediaType is the [aipstatus.ErrorInfo] reason used when an IANA media type fails validation.
	ReasonInvalidMediaType = "INVALID_MEDIA_TYPE"
	// ReasonInvalidTimeZone is the [aipstatus.ErrorInfo] reason used when an IANA time zone fails validation.
	ReasonInvalidTimeZone = "INVALID_TIME_ZONE"
	// ReasonInvalidUTCOffset is the [aipstatus.ErrorInfo] reason used when an ISO-8601 UTC offset fails validation.
	ReasonInvalidUTCOffset = "INVALID_UTC_OFFSET"
)

var (
	// ErrInvalidOption reports that an option field is invalid or conflicts with another option.
	ErrInvalidOption = errors.New("codes: invalid option")

	// ErrInvalidUTF8 reports that input text contains invalid UTF-8 byte sequences.
	ErrInvalidUTF8 = errors.New("codes: invalid UTF-8")
	// ErrNotAllowed reports that a valid parsed value is not in the configured allowlist.
	ErrNotAllowed = errors.New("codes: value not in allowlist")
	// ErrInvalidRegion reports that a string is not a valid CLDR region code under the active options.
	ErrInvalidRegion = errors.New("codes: invalid region code")
	// ErrInvalidCurrency reports that a string is not a valid ISO-4217 currency code under the active options.
	ErrInvalidCurrency = errors.New("codes: invalid currency code")
	// ErrInvalidLanguage reports that a string is not a valid BCP-47 language tag under the active options.
	ErrInvalidLanguage = errors.New("codes: invalid language code")
	// ErrInvalidAcceptLanguage reports that an Accept-Language entry has an invalid language tag, weight, or parameter syntax.
	ErrInvalidAcceptLanguage = errors.New("codes: invalid Accept-Language header")
	// ErrAcceptLanguageTooLong reports that an Accept-Language header exceeds the configured maximum byte length.
	ErrAcceptLanguageTooLong = errors.New("codes: Accept-Language header exceeds maximum length")
	// ErrTooManyLanguages reports that an Accept-Language header contains more entries than the configured item limit.
	ErrTooManyLanguages = errors.New("codes: too many Accept-Language entries")
	// ErrInvalidMediaType reports that a string is not a valid IANA media type under the active options.
	ErrInvalidMediaType = errors.New("codes: invalid media type")
	// ErrInvalidTimeZone reports that a string is not a valid IANA time zone name.
	ErrInvalidTimeZone = errors.New("codes: invalid time zone")
	// ErrInvalidUTCOffset reports that a string is not a valid ISO-8601 UTC offset under the active options.
	ErrInvalidUTCOffset = errors.New("codes: invalid UTC offset")
)

type errorConfig struct {
	domain string
	field  string
}

func applyFieldOption(c *errorConfig, field string) error {
	if !utf8.ValidString(field) || strings.TrimSpace(field) == "" {
		return fmt.Errorf("%w: field must be non-empty valid UTF-8", ErrInvalidOption)
	}
	c.field = field
	return nil
}

func applyDomainOption(c *errorConfig, domain string) error {
	if !isValidErrorDomain(domain) {
		return fmt.Errorf("%w: error domain must be non-empty printable non-whitespace ASCII", ErrInvalidOption)
	}
	c.domain = domain
	return nil
}

func isValidErrorDomain(domain string) bool {
	if domain == "" {
		return false
	}
	for i := range len(domain) {
		b := domain[i]
		if b <= 0x20 || b >= 0x7f {
			return false
		}
	}
	return true
}

func (c errorConfig) effectiveDomain() string {
	if c.domain != "" {
		return c.domain
	}
	return DefaultErrorDomain
}

func (c errorConfig) newError(reason string, cause error, message string, metadata map[string]string) error {
	info := aipstatus.ErrorInfo{
		Reason:   reason,
		Domain:   c.effectiveDomain(),
		Metadata: metadata,
	}
	if c.field == "" {
		return aipstatus.MustNew(
			aipstatus.CodeInvalidArgument,
			message,
			info,
			aipstatus.Options{Cause: cause},
		)
	}
	return aipstatus.MustNew(
		aipstatus.CodeInvalidArgument,
		message,
		info,
		aipstatus.Options{
			Cause: cause,
			Details: []aipstatus.Detail{
				aipstatus.BadRequest{
					FieldViolations: []aipstatus.FieldViolation{
						{
							Field:       c.field,
							Description: message,
							Reason:      reason,
						},
					},
				},
			},
		},
	)
}

func (c errorConfig) invalidUTF8Error() error {
	return c.newError(ReasonInvalidUTF8, ErrInvalidUTF8, "Input string must be valid UTF-8.", nil)
}

func (c errorConfig) notAllowedError(value string) error {
	return c.newError(
		ReasonNotAllowed,
		ErrNotAllowed,
		fmt.Sprintf("Value %q is not in the configured allowlist.", value),
		map[string]string{"value": value},
	)
}

func containsString(items []string, target string) bool {
	return slices.Contains(items, target)
}
