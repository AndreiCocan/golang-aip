// Package values provides validated value types, validators, and safety helpers
// for standard resource fields: timestamps, durations, UUIDv4 identifiers, IP
// addresses, display names, annotations, numeric quantities, repeated fields,
// ordered ranges, time intervals, and sensitive data redaction and obfuscation.
//
// All parsed value types enforce invariants at construction time, have useful
// zero values where applicable, and are safe for concurrent read access.
// Runtime validation failures return structured [*aipstatus.Error] values whose
// cause can be matched with [errors.Is] against the exported Err* sentinels;
// invalid option configurations return plain errors wrapping [ErrInvalidOption].
package values

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

const (
	// DefaultErrorDomain is the default [aipstatus.ErrorInfo] domain attached to validation errors.
	DefaultErrorDomain = "github.com/AndreiCocan/golang-aip/values"
	// DefaultMaxDisplayNameLength is the default maximum display name length in Unicode code points.
	DefaultMaxDisplayNameLength = 63
	// DefaultMaxRepeatedItems is the default maximum number of elements permitted in a repeated field.
	DefaultMaxRepeatedItems = 100
	// MaxAnnotationNameLength is the maximum byte length of the name segment in an annotation key.
	MaxAnnotationNameLength = 63
	// MaxAnnotationPrefixLength is the maximum byte length of the DNS-1123 prefix segment in an annotation key.
	MaxAnnotationPrefixLength = 253
	// MaxAnnotationBytes is the default maximum combined UTF-8 byte length of all keys and values in an annotations map.
	MaxAnnotationBytes = 256 * 1024
	// Redacted is the placeholder string emitted when formatting, logging, or text-marshaling a [Secret].
	Redacted = "[REDACTED]"

	// ReasonInvalidUTF8 is the [aipstatus.ErrorInfo] reason used when input contains invalid UTF-8 bytes.
	ReasonInvalidUTF8 = "INVALID_UTF8"
	// ReasonInvalidTimestamp is the [aipstatus.ErrorInfo] reason used when a timestamp fails validation.
	ReasonInvalidTimestamp = "INVALID_TIMESTAMP"
	// ReasonInvalidDuration is the [aipstatus.ErrorInfo] reason used when a duration fails validation.
	ReasonInvalidDuration = "INVALID_DURATION"
	// ReasonInvalidUUID is the [aipstatus.ErrorInfo] reason used when a UUID version 4 string fails validation.
	ReasonInvalidUUID = "INVALID_UUID"
	// ReasonInvalidIPAddress is the [aipstatus.ErrorInfo] reason used when an IP address fails validation.
	ReasonInvalidIPAddress = "INVALID_IP_ADDRESS"
	// ReasonInvalidDisplayName is the [aipstatus.ErrorInfo] reason used when a display name is empty when required or otherwise invalid.
	ReasonInvalidDisplayName = "INVALID_DISPLAY_NAME"
	// ReasonDisplayNameNotNFC is the [aipstatus.ErrorInfo] reason used when a display name is not in NFC under strict NFC mode.
	ReasonDisplayNameNotNFC = "DISPLAY_NAME_NOT_NFC"
	// ReasonDisplayNameTooLong is the [aipstatus.ErrorInfo] reason used when a display name exceeds the configured code-point limit.
	ReasonDisplayNameTooLong = "DISPLAY_NAME_TOO_LONG"
	// ReasonInvalidAnnotationKey is the [aipstatus.ErrorInfo] reason used when an annotation key violates syntax or namespace rules.
	ReasonInvalidAnnotationKey = "INVALID_ANNOTATION_KEY"
	// ReasonAnnotationsTooLarge is the [aipstatus.ErrorInfo] reason used when an annotations map exceeds the configured byte budget.
	ReasonAnnotationsTooLarge = "ANNOTATIONS_TOO_LARGE"
	// ReasonInvalidQuantity is the [aipstatus.ErrorInfo] reason used when a quantity is non-finite or outside configured bounds.
	ReasonInvalidQuantity = "INVALID_QUANTITY"
	// ReasonInvalidRepeatedField is the [aipstatus.ErrorInfo] reason used when a repeated field violates item count bounds.
	ReasonInvalidRepeatedField = "INVALID_REPEATED_FIELD"
	// ReasonElementAlreadyExists is the [aipstatus.ErrorInfo] reason used when [AddElement] encounters an already-present element.
	ReasonElementAlreadyExists = "ELEMENT_ALREADY_EXISTS"
	// ReasonElementNotFound is the [aipstatus.ErrorInfo] reason used when [RemoveElement] cannot find the target element.
	ReasonElementNotFound = "ELEMENT_NOT_FOUND"
	// ReasonInvalidRange is the [aipstatus.ErrorInfo] reason used when [NewRange] or [NewInclusiveRange] receives invalid bounds.
	ReasonInvalidRange = "INVALID_RANGE"
	// ReasonInvalidInterval is the [aipstatus.ErrorInfo] reason used when [NewInterval] receives invalid time bounds.
	ReasonInvalidInterval = "INVALID_INTERVAL"
)

var (
	// ErrInvalidOption reports that an option field is invalid, nil where required, or conflicts with another option.
	ErrInvalidOption = errors.New("values: invalid option")

	// ErrInvalidUTF8 reports that input text contains invalid UTF-8 byte sequences.
	ErrInvalidUTF8 = errors.New("values: invalid UTF-8")
	// ErrInvalidTimestamp reports that a [time.Time] violates timestamp validation rules.
	ErrInvalidTimestamp = errors.New("values: invalid timestamp")
	// ErrInvalidDuration reports that a [time.Duration] violates duration validation rules.
	ErrInvalidDuration = errors.New("values: invalid duration")
	// ErrInvalidUUID reports that a string is not a valid RFC 4122 version 4 UUID.
	ErrInvalidUUID = errors.New("values: invalid UUID")
	// ErrInvalidIPAddress reports that a string is not a valid IP address under the active options.
	ErrInvalidIPAddress = errors.New("values: invalid IP address")
	// ErrInvalidDisplayName reports that a display name is empty when required or cannot be unmarshaled.
	ErrInvalidDisplayName = errors.New("values: invalid display name")
	// ErrDisplayNameNotNFC reports that a display name is not in Unicode Normalization Form C under [DisplayNameOptions.StrictNFC].
	ErrDisplayNameNotNFC = errors.New("values: display name must be in Unicode Normalization Form C")
	// ErrDisplayNameTooLong reports that a display name exceeds the configured maximum Unicode code-point length.
	ErrDisplayNameTooLong = errors.New("values: display name exceeds maximum length")
	// ErrInvalidAnnotationKey reports that an annotation key violates syntax, length, or dot-namespace rules.
	ErrInvalidAnnotationKey = errors.New("values: invalid annotation key")
	// ErrAnnotationsTooLarge reports that the combined UTF-8 byte length of an annotations map exceeds the configured limit.
	ErrAnnotationsTooLarge = errors.New("values: annotations exceed maximum byte size")
	// ErrInvalidQuantity reports that a quantity is NaN, infinite, negative when disallowed, or outside configured bounds.
	ErrInvalidQuantity = errors.New("values: invalid quantity")
	// ErrInvalidRepeatedField reports that a repeated field violates minimum or maximum item count constraints.
	ErrInvalidRepeatedField = errors.New("values: invalid repeated field")
	// ErrElementAlreadyExists reports that [AddElement] was given an element already present in the slice.
	ErrElementAlreadyExists = errors.New("values: element already exists")
	// ErrElementNotFound reports that [RemoveElement] was given an element not present in the slice.
	ErrElementNotFound = errors.New("values: element not found")
	// ErrInvalidRange reports that [NewRange] or [NewInclusiveRange] received NaN, inverted, or disallowed empty bounds.
	ErrInvalidRange = errors.New("values: invalid range")
	// ErrInvalidInterval reports that [NewInterval] received inverted, disallowed unbounded, or disallowed empty bounds.
	ErrInvalidInterval = errors.New("values: invalid interval")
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
	return c.newCodeError(aipstatus.CodeInvalidArgument, reason, cause, message, metadata)
}

func (c errorConfig) newCodeError(code aipstatus.Code, reason string, cause error, message string, metadata map[string]string) error {
	info := aipstatus.ErrorInfo{
		Reason:   reason,
		Domain:   c.effectiveDomain(),
		Metadata: metadata,
	}
	if c.field == "" {
		return aipstatus.MustNew(
			code,
			message,
			info,
			aipstatus.Options{Cause: cause},
		)
	}
	return aipstatus.MustNew(
		code,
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

func isASCIILetter(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

func isASCIILower(b byte) bool {
	return b >= 'a' && b <= 'z'
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}
