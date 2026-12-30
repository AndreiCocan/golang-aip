package resourcename

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

const (
	// DefaultMinIDLength is the default minimum resource ID length in Unicode code points.
	DefaultMinIDLength = 1

	// DefaultMaxIDLength is the default maximum resource ID length in Unicode code points.
	DefaultMaxIDLength = 63

	// DefaultGeneratedIDLength is the default length of IDs produced by [GenerateID].
	DefaultGeneratedIDLength = 26

	// ReasonIDEmpty is the [aipstatus.ErrorInfo] reason used when a resource ID is empty.
	ReasonIDEmpty = "RESOURCE_ID_EMPTY"

	// ReasonIDNotNFC is the [aipstatus.ErrorInfo] reason used when a Unicode resource ID is not in NFC.
	ReasonIDNotNFC = "RESOURCE_ID_NOT_NFC"

	// ReasonIDTooShort is the [aipstatus.ErrorInfo] reason used when a resource ID is shorter than the configured minimum code point length.
	ReasonIDTooShort = "RESOURCE_ID_TOO_SHORT"

	// ReasonIDTooLong is the [aipstatus.ErrorInfo] reason used when a resource ID exceeds the configured maximum code point length.
	ReasonIDTooLong = "RESOURCE_ID_TOO_LONG"

	// ReasonIDInvalidFormat is the [aipstatus.ErrorInfo] reason used when a resource ID violates structural or character rules.
	ReasonIDInvalidFormat = "RESOURCE_ID_INVALID_FORMAT"
)

var (
	// ErrIDEmpty reports that a resource ID is empty.
	ErrIDEmpty = errors.New("resourcename: resource ID must not be empty")

	// ErrIDNotNFC reports that a Unicode resource ID is not in Unicode Normalization Form C.
	ErrIDNotNFC = errors.New("resourcename: resource ID must be in Unicode Normalization Form C")

	// ErrIDTooShort reports that a resource ID is shorter than the configured minimum code point length.
	ErrIDTooShort = errors.New("resourcename: resource ID shorter than minimum code point length")

	// ErrIDTooLong reports that a resource ID exceeds the configured maximum code point length.
	ErrIDTooLong = errors.New("resourcename: resource ID exceeds maximum code point length")

	// ErrIDInvalidFormat reports that a resource ID violates structural or character format constraints.
	ErrIDInvalidFormat = errors.New("resourcename: resource ID has invalid format")

	// ErrInvalidOption reports that a configuration option struct or value passed to a
	// constructor or operation in this package is invalid, conflicting, or supplied more than once.
	ErrInvalidOption = errors.New("resourcename: invalid option")
)

const (
	constraintASCIIOnly            = "ascii_only"
	constraintControlCharacter     = "control_character"
	constraintWhitespaceNotAllowed = "whitespace_not_allowed"
	constraintSlashNotAllowed      = "slash_not_allowed"
	constraintDotSegment           = "dot_segment"
	constraintLeadingCharacter     = "leading_character"
	constraintTrailingCharacter    = "trailing_character"
	constraintLowercaseOnly        = "lowercase_only"
	constraintDisallowedCharacter  = "disallowed_character"
)

// IDOptions configures [NewIDValidator], [MustNewIDValidator], [ValidateID], and
// [ValidateOrGenerateID].
//
// The zero value enforces strict lowercase RFC 1034 rules (1 to 63 ASCII characters
// matching ^[a-z]([a-z0-9-]{0,61}[a-z0-9])?$) with [DefaultErrorDomain] and no field violation.
type IDOptions struct {
	// MinLength overrides [DefaultMinIDLength] in Unicode code points when positive.
	// Negative values or values exceeding the effective maximum length fail with [ErrInvalidOption].
	MinLength int
	// MaxLength overrides [DefaultMaxIDLength] in Unicode code points when positive.
	// Negative values or values below the effective minimum length fail with [ErrInvalidOption].
	MaxLength int
	// ExtraChars permits additional printable non-whitespace ASCII characters (0x21..0x7E,
	// excluding '/') in non-leading positions. It does not override lowercase-only,
	// trailing-hyphen, or "."/".." segment restrictions.
	ExtraChars string
	// AllowLeadingDigit permits digits in the leading character position (RFC 1123 label semantics).
	AllowLeadingDigit bool
	// AllowUppercase permits uppercase and titlecase letters in resource IDs.
	AllowUppercase bool
	// AllowUnicode permits Unicode letters, decimal digits, and non-leading combining marks.
	// Unicode Normalization Form C is still enforced unconditionally.
	AllowUnicode bool
	// AllowTerminalSlash permits interior '/' separators for terminal resource ID segments.
	// Leading '/', trailing '/', consecutive "//", and "." or ".." sub-segments remain rejected.
	AllowTerminalSlash bool
	// ErrorDomain overrides [DefaultErrorDomain] when non-empty. Must be printable non-whitespace ASCII.
	ErrorDomain string
	// Field attaches a single [aipstatus.FieldViolation] to structured errors when non-empty.
	// Must be valid UTF-8 and non-empty after trimming whitespace.
	Field string
}

// GenerateOptions configures [GenerateID].
// The zero value generates a 26-character lowercase RFC 1034 ID using [crypto/rand.Reader].
type GenerateOptions struct {
	// Length sets the total generated ID length (1 to [DefaultMaxIDLength]). Zero uses [DefaultGeneratedIDLength].
	// Must be strictly greater than len(Prefix) when Prefix is non-empty.
	Length int
	// Prefix prepends a fixed lowercase ASCII prefix matching [a-z0-9][a-z0-9-]* to the generated ID.
	// Cannot be combined with NumericPrefix.
	Prefix string
	// NumericPrefix forces the leading character to be an ASCII digit [0-9], keeping generated IDs
	// disjoint from strict RFC 1034 user-specified IDs. Cannot be combined with Prefix.
	NumericPrefix bool
	// Rand overrides the entropy source. A nil reader defaults to [crypto/rand.Reader].
	Rand io.Reader
}

type asciiMask [2]uint64

func makeASCIIMask(chars string) asciiMask {
	var m asciiMask
	for i := range len(chars) {
		m.set(chars[i])
	}
	return m
}

func (m *asciiMask) set(b byte) {
	if b < utf8.RuneSelf {
		m[b>>6] |= 1 << (b & 63)
	}
}

func (m *asciiMask) has(b byte) bool {
	if b >= utf8.RuneSelf {
		return false
	}
	return m[b>>6]&(1<<(b&63)) != 0
}

func (m *asciiMask) or(other asciiMask) {
	m[0] |= other[0]
	m[1] |= other[1]
}

func (m *asciiMask) andNot(other asciiMask) {
	m[0] &^= other[0]
	m[1] &^= other[1]
}

var (
	defaultASCIIAllowedMask = makeASCIIMask("abcdefghijklmnopqrstuvwxyz0123456789-")
	upperASCIIAllowedMask   = makeASCIIMask("ABCDEFGHIJKLMNOPQRSTUVWXYZ")
)

type errorConfig struct {
	domain string
	field  string
}

func buildErrorConfig(domain, field string) (errorConfig, error) {
	var cfg errorConfig
	if domain != "" {
		if !isValidErrorDomain(domain) {
			return errorConfig{}, fmt.Errorf("%w: error domain must be non-empty printable non-whitespace ASCII", ErrInvalidOption)
		}
		cfg.domain = domain
	}
	if field != "" {
		if !utf8.ValidString(field) || strings.TrimSpace(field) == "" {
			return errorConfig{}, fmt.Errorf("%w: field must be non-empty valid UTF-8", ErrInvalidOption)
		}
		cfg.field = field
	}
	return cfg, nil
}

func (c errorConfig) merge(override errorConfig) errorConfig {
	out := c
	if override.domain != "" {
		out.domain = override.domain
	}
	if override.field != "" {
		out.field = override.field
	}
	return out
}

func (c errorConfig) newError(reason string, cause error, message string, metadata map[string]string) error {
	domain := c.domain
	if domain == "" {
		domain = DefaultErrorDomain
	}

	info := aipstatus.ErrorInfo{
		Reason:   reason,
		Domain:   domain,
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

// IDValidator validates resource ID segments against a fixed rule set.
//
// An IDValidator is immutable after construction and safe for concurrent use.
// Both the zero value and a nil *IDValidator enforce strict lowercase RFC 1034 rules
// (1 to 63 ASCII characters matching ^[a-z]([a-z0-9-]{0,61}[a-z0-9])?$) with [DefaultErrorDomain].
type IDValidator struct {
	errCfg             errorConfig
	minLength          int
	maxLength          int
	asciiAllowedMask   asciiMask
	allowLeadingDigit  bool
	allowUppercase     bool
	allowUnicode       bool
	allowTerminalSlash bool
}

func buildIDValidator(opts []IDOptions) (IDValidator, error) {
	if len(opts) > 1 {
		return IDValidator{}, fmt.Errorf("%w: at most one IDOptions value may be provided", ErrInvalidOption)
	}

	v := IDValidator{
		minLength:        DefaultMinIDLength,
		maxLength:        DefaultMaxIDLength,
		asciiAllowedMask: defaultASCIIAllowedMask,
	}
	if len(opts) == 0 {
		return v, nil
	}

	o := opts[0]
	errCfg, err := buildErrorConfig(o.ErrorDomain, o.Field)
	if err != nil {
		return IDValidator{}, err
	}
	v.errCfg = errCfg

	if o.MinLength < 0 {
		return IDValidator{}, fmt.Errorf("%w: min length %d must not be negative", ErrInvalidOption, o.MinLength)
	}
	if o.MinLength > 0 {
		v.minLength = o.MinLength
	}
	if o.MaxLength < 0 {
		return IDValidator{}, fmt.Errorf("%w: max length %d must not be negative", ErrInvalidOption, o.MaxLength)
	}
	if o.MaxLength > 0 {
		v.maxLength = o.MaxLength
	}

	var extraMask asciiMask
	if o.ExtraChars != "" {
		if err := applyExtraChars(&extraMask, o.ExtraChars); err != nil {
			return IDValidator{}, err
		}
	}
	v.allowLeadingDigit = o.AllowLeadingDigit
	v.allowUppercase = o.AllowUppercase
	v.allowUnicode = o.AllowUnicode
	v.allowTerminalSlash = o.AllowTerminalSlash

	if v.minLength > v.maxLength {
		return IDValidator{}, fmt.Errorf("%w: min length %d exceeds max length %d", ErrInvalidOption, v.minLength, v.maxLength)
	}

	v.asciiAllowedMask.or(extraMask)
	if v.allowUppercase {
		v.asciiAllowedMask.or(upperASCIIAllowedMask)
	} else {
		v.asciiAllowedMask.andNot(upperASCIIAllowedMask)
	}

	return v, nil
}

func applyExtraChars(mask *asciiMask, chars string) error {
	for i := range len(chars) {
		b := chars[i]
		if b < 0x21 || b > 0x7E || b == '/' {
			return fmt.Errorf("%w: extra characters must be printable non-whitespace ASCII excluding '/'", ErrInvalidOption)
		}
		mask.set(b)
	}
	return nil
}

// NewIDValidator constructs an immutable [IDValidator] configured with opts.
// Passing invalid options or more than one [IDOptions] returns a plain error wrapping [ErrInvalidOption].
func NewIDValidator(opts ...IDOptions) (*IDValidator, error) {
	v, err := buildIDValidator(opts)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// MustNewIDValidator calls [NewIDValidator] and panics with the returned error if option validation fails.
func MustNewIDValidator(opts ...IDOptions) *IDValidator {
	v, err := NewIDValidator(opts...)
	if err != nil {
		panic(err)
	}
	return v
}

// ValidateID validates id using a temporary validator configured with opts.
// Invalid options or passing more than one [IDOptions] return a plain error wrapping [ErrInvalidOption].
// Input validation failures return an [*aipstatus.Error] with code [aipstatus.CodeInvalidArgument].
func ValidateID(id string, opts ...IDOptions) error {
	v, err := buildIDValidator(opts)
	if err != nil {
		return err
	}
	return v.Validate(id)
}

// ValidateOrGenerateID validates opts and then validates rawID if non-empty, or generates
// a lowercase RFC 1034 ID clamped to the configured length bounds if rawID is empty.
//
// Invalid options, passing more than one [IDOptions], or configuring MinLength above
// [DefaultMaxIDLength] when rawID is empty return a plain error wrapping [ErrInvalidOption].
// Non-empty validation failures return an [*aipstatus.Error] with [aipstatus.CodeInvalidArgument].
func ValidateOrGenerateID(rawID string, opts ...IDOptions) (string, error) {
	v, err := buildIDValidator(opts)
	if err != nil {
		return "", err
	}
	return v.ValidateOrGenerate(rawID)
}

// Validate checks id against v's rules in precedence order: non-empty, valid UTF-8,
// Unicode NFC (when Unicode is enabled), code-point length bounds, and structural/character constraints.
//
// On failure, Validate returns an [*aipstatus.Error] with code [aipstatus.CodeInvalidArgument],
// an [aipstatus.ErrorInfo] carrying the configured domain and matching reason constant,
// an underlying cause matching one of [ErrIDEmpty], [ErrInvalidUTF8], [ErrIDNotNFC],
// [ErrIDTooShort], [ErrIDTooLong], or [ErrIDInvalidFormat], and an [aipstatus.BadRequest]
// detail when [IDOptions.Field] was configured.
// Validate is safe to call on a nil or zero-value receiver.
func (v *IDValidator) Validate(id string) error {
	if v == nil {
		var zero IDValidator
		return zero.validateWith(id, errorConfig{})
	}
	return v.validateWith(id, v.errCfg)
}

// ValidateOrGenerate validates rawID against v when rawID is non-empty, or generates a
// lowercase RFC 1034 ID clamped to v's length bounds when rawID is empty.
//
// When rawID is empty and v's configured minimum length exceeds [DefaultMaxIDLength],
// ValidateOrGenerate returns a plain error wrapping [ErrInvalidOption].
// ValidateOrGenerate is safe to call on a nil or zero-value receiver.
func (v *IDValidator) ValidateOrGenerate(rawID string) (string, error) {
	if rawID != "" {
		if err := v.Validate(rawID); err != nil {
			return "", err
		}
		return rawID, nil
	}

	minLen := DefaultMinIDLength
	maxLen := DefaultMaxIDLength
	if v != nil {
		if v.minLength > 0 {
			minLen = v.minLength
		}
		if v.maxLength > 0 {
			maxLen = v.maxLength
		}
	}
	if minLen > DefaultMaxIDLength {
		return "", fmt.Errorf("%w: min length %d exceeds maximum generated ID length %d", ErrInvalidOption, minLen, DefaultMaxIDLength)
	}

	genLen := min(max(DefaultGeneratedIDLength, minLen), maxLen)
	return generateID(generateConfig{length: genLen})
}

func (v *IDValidator) validateWith(id string, errCfg errorConfig) error {
	if v == nil {
		var zero IDValidator
		return zero.validateWith(id, errCfg)
	}

	minLen := v.minLength
	if minLen == 0 {
		minLen = DefaultMinIDLength
	}
	maxLen := v.maxLength
	if maxLen == 0 {
		maxLen = DefaultMaxIDLength
	}

	if v.validateASCIIFast(id, minLen, maxLen) {
		return nil
	}

	if id == "" {
		return errCfg.newError(ReasonIDEmpty, ErrIDEmpty, "Resource ID must not be empty.", nil)
	}

	nonASCII := firstNonASCII(id)
	if nonASCII == len(id) {
		if err := checkIDLength(len(id), minLen, maxLen, errCfg); err != nil {
			return err
		}
		return v.validateASCIIFormat(id, errCfg)
	}

	suffixCount, ok := validUTF8AndCount(id[nonASCII:])
	if !ok {
		return errCfg.newError(ReasonInvalidUTF8, ErrInvalidUTF8, "Resource ID must be valid UTF-8.", nil)
	}

	if v.allowUnicode && !isNormalizedNFC(id[max(0, nonASCII-1):]) {
		return errCfg.newError(ReasonIDNotNFC, ErrIDNotNFC, "Resource ID must be in Unicode Normalization Form C.", nil)
	}

	if err := checkIDLength(nonASCII+suffixCount, minLen, maxLen, errCfg); err != nil {
		return err
	}

	if !v.allowUnicode {
		return newIDFormatError(errCfg, constraintASCIIOnly, "Resource ID must contain only ASCII characters.")
	}

	return v.validateUnicodeFormat(id, errCfg)
}

func (v *IDValidator) isValid(id string) bool {
	if v == nil {
		var zero IDValidator
		return zero.isValid(id)
	}

	minLen := v.minLength
	if minLen == 0 {
		minLen = DefaultMinIDLength
	}
	maxLen := v.maxLength
	if maxLen == 0 {
		maxLen = DefaultMaxIDLength
	}

	if v.validateASCIIFast(id, minLen, maxLen) {
		return true
	}

	if id == "" {
		return false
	}

	nonASCII := firstNonASCII(id)
	if nonASCII == len(id) {
		return false
	}

	suffixCount, ok := validUTF8AndCount(id[nonASCII:])
	if !ok {
		return false
	}
	if !v.allowUnicode {
		return false
	}
	if !isNormalizedNFC(id[max(0, nonASCII-1):]) {
		return false
	}
	length := nonASCII + suffixCount
	if length < minLen || length > maxLen {
		return false
	}
	return v.isValidUnicodeFormat(id)
}

func (v *IDValidator) isValidUnicodeFormat(id string) bool {
	if hasDotSegment(id, v.allowTerminalSlash) {
		return false
	}
	mask := v.effectiveASCIIAllowedMask()
	prevSlash := false
	for i := 0; i < len(id); {
		b := id[i]
		if b < utf8.RuneSelf {
			if b == '/' {
				if !v.allowTerminalSlash || i == 0 || i == len(id)-1 || prevSlash {
					return false
				}
				prevSlash = true
				i++
				continue
			}
			prevSlash = false
			if !mask.has(b) {
				return false
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(id[i:])
		prevSlash = false
		if constraint, _ := v.checkUnicodeRune(r); constraint != "" {
			return false
		}
		i += size
	}
	firstRune, _ := utf8.DecodeRuneInString(id)
	if !v.isAllowedLeadingUnicode(firstRune) {
		return false
	}
	return id[len(id)-1] != '-'
}

func (v *IDValidator) withTerminalSlash() IDValidator {
	var out IDValidator
	if v != nil {
		out = *v
	}
	out.allowTerminalSlash = true
	return out
}

func (v *IDValidator) withoutTerminalSlash() IDValidator {
	var out IDValidator
	if v != nil {
		out = *v
	}
	out.allowTerminalSlash = false
	return out
}

func (v *IDValidator) effectiveASCIIAllowedMask() asciiMask {
	if v.asciiAllowedMask != (asciiMask{}) {
		return v.asciiAllowedMask
	}
	return defaultASCIIAllowedMask
}

func (v *IDValidator) validateASCIIFast(id string, minLen, maxLen int) bool {
	n := len(id)
	if n < minLen || n > maxLen {
		return false
	}
	if !v.isAllowedLeadingASCII(id[0]) {
		return false
	}
	last := id[n-1]
	if last == '-' || last == '/' {
		return false
	}

	mask := v.effectiveASCIIAllowedMask()
	if !v.allowTerminalSlash {
		for i := 1; i < n; i++ {
			if !mask.has(id[i]) {
				return false
			}
		}
		return true
	}

	return validateASCIIFastWithSlash(id, &mask)
}

func validateASCIIFastWithSlash(id string, mask *asciiMask) bool {
	segStart := 0
	for i := 1; i < len(id); i++ {
		b := id[i]
		if b == '/' {
			if i == segStart || isDotSegment(id[segStart:i]) {
				return false
			}
			segStart = i + 1
			continue
		}
		if !mask.has(b) {
			return false
		}
	}
	return !isDotSegment(id[segStart:])
}

func checkIDLength(length, minLen, maxLen int, errCfg errorConfig) error {
	if length < minLen {
		return errCfg.newError(
			ReasonIDTooShort,
			ErrIDTooShort,
			fmt.Sprintf("Resource ID length %d is shorter than the minimum of %d characters.", length, minLen),
			map[string]string{
				"length":    strconv.Itoa(length),
				"minLength": strconv.Itoa(minLen),
			},
		)
	}
	if length > maxLen {
		return errCfg.newError(
			ReasonIDTooLong,
			ErrIDTooLong,
			fmt.Sprintf("Resource ID length %d exceeds the maximum of %d characters.", length, maxLen),
			map[string]string{
				"length":    strconv.Itoa(length),
				"maxLength": strconv.Itoa(maxLen),
			},
		)
	}
	return nil
}

func (v *IDValidator) validateASCIIFormat(id string, errCfg errorConfig) error {
	if hasDotSegment(id, v.allowTerminalSlash) {
		return newIDFormatError(errCfg, constraintDotSegment, "Resource ID must not be or contain '.' or '..' segments.")
	}

	for i := range len(id) {
		b := id[i]
		if b == '/' {
			if err := v.checkSlash(i, len(id), i > 0 && id[i-1] == '/', errCfg); err != nil {
				return err
			}
			continue
		}
		if constraint, msg := v.checkASCIIByte(b); constraint != "" {
			return newIDFormatError(errCfg, constraint, msg)
		}
	}

	if !v.isAllowedLeadingASCII(id[0]) {
		return newIDFormatError(errCfg, constraintLeadingCharacter, "Resource ID starts with a disallowed character.")
	}

	if id[len(id)-1] == '-' {
		return newIDFormatError(errCfg, constraintTrailingCharacter, "Resource ID ends with a disallowed character.")
	}

	return nil
}

func (v *IDValidator) checkASCIIByte(b byte) (string, string) {
	if isASCIIWhitespace(b) {
		return constraintWhitespaceNotAllowed, "Resource ID must not contain whitespace characters."
	}
	if isASCIIControl(b) {
		return constraintControlCharacter, "Resource ID must not contain control characters."
	}
	if isUpperASCII(b) {
		if !v.allowUppercase {
			return constraintLowercaseOnly, "Resource ID must contain only lowercase letters."
		}
		return "", ""
	}
	mask := v.effectiveASCIIAllowedMask()
	if mask.has(b) {
		return "", ""
	}
	return constraintDisallowedCharacter, "Resource ID contains a disallowed character."
}

func (v *IDValidator) validateUnicodeFormat(id string, errCfg errorConfig) error {
	if hasDotSegment(id, v.allowTerminalSlash) {
		return newIDFormatError(errCfg, constraintDotSegment, "Resource ID must not be or contain '.' or '..' segments.")
	}

	mask := v.effectiveASCIIAllowedMask()
	prevSlash := false

	for i := 0; i < len(id); {
		b := id[i]
		if b < utf8.RuneSelf {
			if b == '/' {
				if err := v.checkSlash(i, len(id), prevSlash, errCfg); err != nil {
					return err
				}
				prevSlash = true
				i++
				continue
			}
			prevSlash = false
			if !mask.has(b) {
				constraint, msg := v.checkASCIIByte(b)
				return newIDFormatError(errCfg, constraint, msg)
			}
			i++
			continue
		}

		r, size := utf8.DecodeRuneInString(id[i:])
		prevSlash = false
		if constraint, msg := v.checkUnicodeRune(r); constraint != "" {
			return newIDFormatError(errCfg, constraint, msg)
		}
		i += size
	}

	firstRune, _ := utf8.DecodeRuneInString(id)
	if !v.isAllowedLeadingUnicode(firstRune) {
		return newIDFormatError(errCfg, constraintLeadingCharacter, "Resource ID starts with a disallowed character.")
	}

	if id[len(id)-1] == '-' {
		return newIDFormatError(errCfg, constraintTrailingCharacter, "Resource ID ends with a disallowed character.")
	}

	return nil
}

func (v *IDValidator) checkUnicodeRune(r rune) (string, string) {
	if unicode.IsSpace(r) {
		return constraintWhitespaceNotAllowed, "Resource ID must not contain whitespace characters."
	}
	if unicode.IsControl(r) {
		return constraintControlCharacter, "Resource ID must not contain control characters."
	}
	if unicode.IsUpper(r) || unicode.IsTitle(r) {
		if !v.allowUppercase {
			return constraintLowercaseOnly, "Resource ID must contain only lowercase letters."
		}
		return "", ""
	}
	if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) {
		return "", ""
	}
	return constraintDisallowedCharacter, "Resource ID contains a disallowed character."
}

func (v *IDValidator) checkSlash(index, length int, prevSlash bool, errCfg errorConfig) error {
	if !v.allowTerminalSlash {
		return newIDFormatError(errCfg, constraintSlashNotAllowed, "Resource ID must not contain '/' characters.")
	}
	if index == 0 {
		return newIDFormatError(errCfg, constraintLeadingCharacter, "Resource ID starts with a disallowed character.")
	}
	if index == length-1 {
		return newIDFormatError(errCfg, constraintTrailingCharacter, "Resource ID ends with a disallowed character.")
	}
	if prevSlash {
		return newIDFormatError(errCfg, constraintSlashNotAllowed, "Resource ID must not contain consecutive '/' characters.")
	}
	return nil
}

func (v *IDValidator) isAllowedLeadingASCII(b byte) bool {
	if isLowerASCII(b) {
		return true
	}
	if v.allowUppercase && isUpperASCII(b) {
		return true
	}
	return v.allowLeadingDigit && isDigitASCII(b)
}

func (v *IDValidator) isAllowedLeadingUnicode(r rune) bool {
	if unicode.IsLetter(r) {
		return true
	}
	return v.allowLeadingDigit && unicode.IsDigit(r)
}

func newIDFormatError(errCfg errorConfig, constraint, message string) error {
	return errCfg.newError(
		ReasonIDInvalidFormat,
		ErrIDInvalidFormat,
		message,
		map[string]string{"constraint": constraint},
	)
}

func hasDotSegment(s string, allowSlash bool) bool {
	if isDotSegment(s) {
		return true
	}
	if !allowSlash {
		return false
	}
	start := 0
	for i := range len(s) {
		if s[i] == '/' {
			if isDotSegment(s[start:i]) {
				return true
			}
			start = i + 1
		}
	}
	return isDotSegment(s[start:])
}

func isDotSegment(seg string) bool {
	return seg == "." || seg == ".."
}

func isValidErrorDomain(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := range len(s) {
		if s[i] < 0x21 || s[i] > 0x7E {
			return false
		}
	}
	return true
}

func isLowerASCII(b byte) bool {
	return b >= 'a' && b <= 'z'
}

func isUpperASCII(b byte) bool {
	return b >= 'A' && b <= 'Z'
}

func isDigitASCII(b byte) bool {
	return b >= '0' && b <= '9'
}

func isASCIIWhitespace(b byte) bool {
	return b == ' ' || (b >= '\t' && b <= '\r')
}

func isASCIIControl(b byte) bool {
	return b < 0x20 || b == 0x7F
}

type generateConfig struct {
	length        int
	prefix        string
	numericPrefix bool
	randReader    io.Reader
}

func buildGenerateConfig(opts []GenerateOptions) (generateConfig, error) {
	if len(opts) > 1 {
		return generateConfig{}, fmt.Errorf("%w: at most one GenerateOptions value may be provided", ErrInvalidOption)
	}

	cfg := generateConfig{
		length: DefaultGeneratedIDLength,
	}
	if len(opts) == 0 {
		return cfg, nil
	}

	o := opts[0]
	if o.Length < 0 || o.Length > DefaultMaxIDLength {
		return generateConfig{}, fmt.Errorf("%w: generated length %d must be between 1 and %d", ErrInvalidOption, o.Length, DefaultMaxIDLength)
	}
	if o.Length > 0 {
		cfg.length = o.Length
	}
	if o.Prefix != "" {
		if !isValidGeneratePrefix(o.Prefix) {
			return generateConfig{}, fmt.Errorf("%w: prefix must be non-empty lowercase ASCII starting with a letter or digit and containing only letters, digits, or hyphens", ErrInvalidOption)
		}
		cfg.prefix = o.Prefix
	}
	cfg.numericPrefix = o.NumericPrefix
	cfg.randReader = o.Rand

	if cfg.prefix != "" && cfg.numericPrefix {
		return generateConfig{}, fmt.Errorf("%w: Prefix and NumericPrefix cannot be combined", ErrInvalidOption)
	}
	if cfg.prefix != "" && len(cfg.prefix) >= cfg.length {
		return generateConfig{}, fmt.Errorf("%w: prefix length %d must be less than generated length %d", ErrInvalidOption, len(cfg.prefix), cfg.length)
	}

	return cfg, nil
}

func isValidGeneratePrefix(s string) bool {
	if s == "" {
		return false
	}
	if !isLowerASCII(s[0]) && !isDigitASCII(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		b := s[i]
		if !isLowerASCII(b) && !isDigitASCII(b) && b != '-' {
			return false
		}
	}
	return true
}

const (
	lowerLettersAlphabet = "abcdefghijklmnopqrstuvwxyz"
	digitsAlphabet       = "0123456789"
	alphanumAlphabet     = "abcdefghijklmnopqrstuvwxyz0123456789"

	lowerLettersLimit = 256 - (256 % len(lowerLettersAlphabet))
	digitsLimit       = 256 - (256 % len(digitsAlphabet))
	alphanumLimit     = 256 - (256 % len(alphanumAlphabet))

	maxNoProgressReads = 100
)

// GenerateID generates a server-side resource ID using rejection sampling over [crypto/rand.Reader]
// (or [GenerateOptions.Rand] when non-nil) to eliminate modulo bias.
//
// By default, GenerateID returns a 26-character lowercase RFC 1034 ID matching [a-z][a-z0-9]{25}.
// Invalid options or passing more than one [GenerateOptions] return a plain error wrapping
// [ErrInvalidOption]; entropy read failures return the wrapped reader error.
func GenerateID(opts ...GenerateOptions) (string, error) {
	cfg, err := buildGenerateConfig(opts)
	if err != nil {
		return "", err
	}
	return generateID(cfg)
}

func generateID(cfg generateConfig) (string, error) {
	var out [DefaultMaxIDLength]byte
	pos := 0
	if cfg.prefix != "" {
		pos = copy(out[:], cfg.prefix)
	}

	if cfg.randReader == nil {
		if err := fillRandomDefault(out[:cfg.length], pos, cfg); err != nil {
			return "", err
		}
	} else {
		if err := fillRandomReader(out[:cfg.length], pos, cfg); err != nil {
			return "", err
		}
	}

	return string(out[:cfg.length]), nil
}

func fillRandomDefault(dst []byte, pos int, cfg generateConfig) error {
	var raw [64]byte
	noProgressReads := 0

	for pos < len(dst) {
		remaining := len(dst) - pos
		readLen := min(len(raw), remaining+max(8, remaining/4))
		n, readErr := rand.Read(raw[:readLen])
		newPos := pos
		if n > 0 {
			newPos = consumeRandomBytes(dst, pos, raw[:n], cfg)
		}
		if newPos < len(dst) && readErr != nil {
			return fmt.Errorf("resourcename: read random bytes: %w", readErr)
		}
		if newPos == pos {
			noProgressReads++
			if noProgressReads >= maxNoProgressReads {
				return fmt.Errorf("resourcename: read random bytes: %w", io.ErrNoProgress)
			}
			continue
		}
		noProgressReads = 0
		pos = newPos
	}

	return nil
}

func fillRandomReader(dst []byte, pos int, cfg generateConfig) error {
	var raw [64]byte
	noProgressReads := 0

	for pos < len(dst) {
		n, readErr := cfg.randReader.Read(raw[:])
		newPos := pos
		if n > 0 {
			newPos = consumeRandomBytes(dst, pos, raw[:n], cfg)
		}
		if newPos < len(dst) && readErr != nil {
			return fmt.Errorf("resourcename: read random bytes: %w", readErr)
		}
		if newPos == pos {
			noProgressReads++
			if noProgressReads >= maxNoProgressReads {
				return fmt.Errorf("resourcename: read random bytes: %w", io.ErrNoProgress)
			}
			continue
		}
		noProgressReads = 0
		pos = newPos
	}

	return nil
}

func consumeRandomBytes(dst []byte, pos int, raw []byte, cfg generateConfig) int {
	for _, b := range raw {
		if pos >= len(dst) {
			break
		}
		ch, ok := sampleIDChar(b, pos == 0 && cfg.prefix == "", cfg.numericPrefix)
		if !ok {
			continue
		}
		dst[pos] = ch
		pos++
	}
	return pos
}

func sampleIDChar(b byte, firstUnprefixed, numericPrefix bool) (byte, bool) {
	if !firstUnprefixed {
		if int(b) >= alphanumLimit {
			return 0, false
		}
		return alphanumAlphabet[int(b)%len(alphanumAlphabet)], true
	}
	if numericPrefix {
		if int(b) >= digitsLimit {
			return 0, false
		}
		return digitsAlphabet[int(b)%len(digitsAlphabet)], true
	}
	if int(b) >= lowerLettersLimit {
		return 0, false
	}
	return lowerLettersAlphabet[int(b)%len(lowerLettersAlphabet)], true
}
