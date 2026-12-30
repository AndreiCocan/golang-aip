// Package etag provides RFC 7232 entity tag ([ETag]) construction, parsing,
// SHA-256 content-hash computation, optimistic-concurrency matching, and
// comma-separated [EntityTagList] parsing and evaluation.
//
// [ETag] values are comparable, immutable value types safe for concurrent read
// access. The zero [ETag] represents an absent tag and never matches any ETag,
// including itself or a wildcard. Empty opaque tags ("" and W/"") are valid
// non-zero values distinct from the zero [ETag].
//
// Invalid option structs or passing more than one option struct return plain
// errors wrapping [ErrInvalidOption]. Input syntax, length, UTF-8, and
// missing-required-tag failures return structured [*aipstatus.Error] values
// with [aipstatus.CodeInvalidArgument], while mismatches return
// [*aipstatus.Error] values with [aipstatus.CodeAborted] whose cause matches
// [ErrETagMismatch].
package etag

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

const (
	// DefaultErrorDomain is the default [aipstatus.ErrorInfo] domain attached to structured errors.
	DefaultErrorDomain = "github.com/AndreiCocan/golang-aip/etag"
	// DefaultMaxLength is the default maximum canonical byte length accepted for a single [ETag].
	DefaultMaxLength = 1024
	// DefaultMaxListLength is the default maximum byte length accepted for an [EntityTagList] header.
	DefaultMaxListLength = 4096
	// DefaultMaxListTags is the default maximum number of tags accepted in an [EntityTagList].
	DefaultMaxListTags = 64

	// ReasonInvalidUTF8 is the [aipstatus.ErrorInfo] reason used when input contains invalid UTF-8 bytes.
	ReasonInvalidUTF8 = "INVALID_UTF8"
	// ReasonInvalidETag is the [aipstatus.ErrorInfo] reason used when an ETag or list violates syntax rules.
	ReasonInvalidETag = "INVALID_ETAG"
	// ReasonTooLong is the [aipstatus.ErrorInfo] reason used when an ETag or list exceeds the maximum byte length.
	ReasonTooLong = "ETAG_TOO_LONG"
	// ReasonTooManyTags is the [aipstatus.ErrorInfo] reason used when an ETag list exceeds the maximum tag count.
	ReasonTooManyTags = "ETAG_TOO_MANY_TAGS"
	// ReasonMissingETag is the [aipstatus.ErrorInfo] reason used when a required ETag is absent.
	ReasonMissingETag = "MISSING_ETAG"
	// ReasonETagMismatch is the [aipstatus.ErrorInfo] reason used when a provided ETag does not match the current ETag.
	ReasonETagMismatch = "ETAG_MISMATCH"
)

var (
	// ErrInvalidOption reports that an option struct is invalid, out of bounds, or supplied more than once.
	ErrInvalidOption = errors.New("etag: invalid option")

	// ErrInvalidUTF8 is the internal cause attached to [aipstatus.CodeInvalidArgument] errors for invalid UTF-8 input.
	ErrInvalidUTF8 = errors.New("etag: invalid UTF-8")
	// ErrInvalidETag is the internal cause attached to [aipstatus.CodeInvalidArgument] errors for malformed ETag or list input.
	ErrInvalidETag = errors.New("etag: invalid ETag")
	// ErrTooLong is the internal cause attached to [aipstatus.CodeInvalidArgument] errors when input exceeds the configured length limit.
	ErrTooLong = errors.New("etag: ETag exceeds maximum length")
	// ErrTooManyTags is the internal cause attached to [aipstatus.CodeInvalidArgument] errors when an ETag list exceeds the tag limit.
	ErrTooManyTags = errors.New("etag: ETag list exceeds maximum tag count")
	// ErrMissingETag is the internal cause attached to [aipstatus.CodeInvalidArgument] errors when a required ETag is missing.
	ErrMissingETag = errors.New("etag: ETag is required")
	// ErrETagMismatch is the internal cause attached to [aipstatus.CodeAborted] errors when ETag comparison fails.
	ErrETagMismatch = errors.New("etag: ETag mismatch")

	etagHashDomain = []byte("golang-aip/etag/v1\x00")
)

// TagOptions configures [NewStrong], [MustNewStrong], [NewWeak], and [MustNewWeak].
// The zero value enforces [DefaultMaxLength] and uses [DefaultErrorDomain] with no field violation.
type TagOptions struct {
	// MaxLength overrides [DefaultMaxLength] when positive. Negative values fail with [ErrInvalidOption].
	MaxLength int
	// ErrorDomain overrides [DefaultErrorDomain] when non-empty. Must be printable non-whitespace ASCII.
	ErrorDomain string
	// Field attaches a single [aipstatus.FieldViolation] to structured errors when non-empty.
	// Must be valid UTF-8 and non-empty after trimming whitespace.
	Field string
}

// ParseOptions configures [Parse], [MustParse], and [ParseOptional].
// The zero value enforces quoted RFC 7232 syntax, [DefaultMaxLength], and [DefaultErrorDomain].
type ParseOptions struct {
	// MaxLength overrides [DefaultMaxLength] when positive. Negative values fail with [ErrInvalidOption].
	MaxLength int
	// AllowUnquoted permits unquoted opaque tag values and canonicalizes them as strong quoted tags.
	AllowUnquoted bool
	// ErrorDomain overrides [DefaultErrorDomain] when non-empty. Must be printable non-whitespace ASCII.
	ErrorDomain string
	// Field attaches a single [aipstatus.FieldViolation] to structured errors when non-empty.
	// Must be valid UTF-8 and non-empty after trimming whitespace.
	Field string
}

// ListOptions configures [ParseEntityTagList] and [MustParseEntityTagList].
// The zero value enforces [DefaultMaxListLength], [DefaultMaxLength] per tag, [DefaultMaxListTags],
// quoted RFC 7232 syntax, and [DefaultErrorDomain].
type ListOptions struct {
	// MaxLength overrides both the list and per-tag byte limits when positive. Negative values fail with [ErrInvalidOption].
	MaxLength int
	// MaxTags overrides [DefaultMaxListTags] when positive. Negative values fail with [ErrInvalidOption].
	MaxTags int
	// AllowUnquoted permits unquoted opaque tag values in addition to quoted RFC 7232 tags.
	AllowUnquoted bool
	// ErrorDomain overrides [DefaultErrorDomain] when non-empty. Must be printable non-whitespace ASCII.
	ErrorDomain string
	// Field attaches a single [aipstatus.FieldViolation] to structured errors when non-empty.
	// Must be valid UTF-8 and non-empty after trimming whitespace.
	Field string
}

// MatchOptions configures [Match] and [MatchString].
// The zero value performs optional RFC 7232 strong comparison with [DefaultMaxLength] and [DefaultErrorDomain].
type MatchOptions struct {
	// Required causes absent client ETags (zero [ETag] or empty string) to fail with [ErrMissingETag].
	Required bool
	// Weak switches comparison from RFC 7232 strong comparison to weak comparison.
	Weak bool
	// AllowWildcard permits the literal string "*" in [MatchString] to match any non-zero current [ETag].
	// Wildcard handling runs before AllowUnquoted.
	AllowWildcard bool
	// MaxLength overrides [DefaultMaxLength] in [MatchString] when positive. Negative values fail with [ErrInvalidOption].
	MaxLength int
	// AllowUnquoted permits unquoted opaque tag values in [MatchString].
	AllowUnquoted bool
	// ErrorDomain overrides [DefaultErrorDomain] when non-empty. Must be printable non-whitespace ASCII.
	ErrorDomain string
	// Field attaches a single [aipstatus.FieldViolation] to structured errors when non-empty.
	// Must be valid UTF-8 and non-empty after trimming whitespace.
	Field string
}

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
	return c.newError(ReasonInvalidUTF8, ErrInvalidUTF8, "ETag input must be valid UTF-8.", nil)
}

func (c errorConfig) tooLongError(maxLen int) error {
	return c.newError(
		ReasonTooLong,
		ErrTooLong,
		fmt.Sprintf("ETag exceeds maximum length of %d bytes.", maxLen),
		map[string]string{"max_length": strconv.Itoa(maxLen)},
	)
}

// ETag is an immutable, validated RFC 7232 entity tag representing either a strong
// ("opaque") or weak (W/"opaque") resource validator.
//
// ETag values are comparable and safe for concurrent read access. The zero value
// represents an absent tag ([ETag.IsZero] returns true) and is distinct from empty
// opaque tags ("" and W/"").
type ETag struct {
	raw string
}

func resolveParseOptions(opts []ParseOptions) (int, bool, errorConfig, error) {
	if len(opts) > 1 {
		return 0, false, errorConfig{}, fmt.Errorf("%w: at most one ParseOptions value may be provided", ErrInvalidOption)
	}
	maxLen := DefaultMaxLength
	var allowUnquoted bool
	var errCfg errorConfig
	if len(opts) == 1 {
		o := opts[0]
		if o.MaxLength < 0 {
			return 0, false, errorConfig{}, fmt.Errorf("%w: max length must not be negative", ErrInvalidOption)
		}
		if o.MaxLength > 0 {
			maxLen = o.MaxLength
		}
		allowUnquoted = o.AllowUnquoted
		var err error
		errCfg, err = buildErrorConfig(o.ErrorDomain, o.Field)
		if err != nil {
			return 0, false, errorConfig{}, err
		}
	}
	return maxLen, allowUnquoted, errCfg, nil
}

// Parse validates and parses raw as an RFC 7232 entity tag ("opaque" or W/"opaque").
//
// The opaque tag must contain only RFC 7232 etagc characters (%x21, %x23-7E, or valid
// UTF-8 bytes in %x80-FF), and the weak prefix "W/" is case-sensitive. Setting
// [ParseOptions.AllowUnquoted] also accepts unquoted opaque values and canonicalizes
// them as strong tags.
//
// Passing invalid options or more than one [ParseOptions] returns [ErrInvalidOption].
// Validation failures return an [*aipstatus.Error] with [aipstatus.CodeInvalidArgument]
// wrapping [ErrTooLong], [ErrInvalidUTF8], or [ErrInvalidETag].
func Parse(raw string, opts ...ParseOptions) (ETag, error) {
	maxLen, allowUnquoted, errCfg, err := resolveParseOptions(opts)
	if err != nil {
		return ETag{}, err
	}
	return parseETag(raw, maxLen, allowUnquoted, errCfg)
}

// MustParse calls [Parse] and panics with the returned error on failure.
func MustParse(raw string, opts ...ParseOptions) ETag {
	tag, err := Parse(raw, opts...)
	if err != nil {
		panic(err)
	}
	return tag
}

// ParseOptional validates opts and parses raw as an optional RFC 7232 entity tag.
//
// Options are validated first. When raw is empty, ParseOptional returns the zero [ETag]
// and a nil error. Non-empty strings (including whitespace) are parsed with [Parse] rules.
func ParseOptional(raw string, opts ...ParseOptions) (ETag, error) {
	maxLen, allowUnquoted, errCfg, err := resolveParseOptions(opts)
	if err != nil {
		return ETag{}, err
	}
	if raw == "" {
		return ETag{}, nil
	}
	return parseETag(raw, maxLen, allowUnquoted, errCfg)
}

// NewStrong validates value as an RFC 7232 opaque tag and wraps it as a strong [ETag] ("value").
// An empty value produces the valid non-zero strong tag "".
// Passing invalid options or more than one [TagOptions] returns [ErrInvalidOption].
func NewStrong(value string, opts ...TagOptions) (ETag, error) {
	return newETag(value, false, opts)
}

// MustNewStrong calls [NewStrong] and panics with the returned error on failure.
func MustNewStrong(value string, opts ...TagOptions) ETag {
	tag, err := NewStrong(value, opts...)
	if err != nil {
		panic(err)
	}
	return tag
}

// NewWeak validates value as an RFC 7232 opaque tag and wraps it as a weak [ETag] (W/"value").
// An empty value produces the valid non-zero weak tag W/"".
// Passing invalid options or more than one [TagOptions] returns [ErrInvalidOption].
func NewWeak(value string, opts ...TagOptions) (ETag, error) {
	return newETag(value, true, opts)
}

// MustNewWeak calls [NewWeak] and panics with the returned error on failure.
func MustNewWeak(value string, opts ...TagOptions) ETag {
	tag, err := NewWeak(value, opts...)
	if err != nil {
		panic(err)
	}
	return tag
}

func newETag(value string, weak bool, opts []TagOptions) (ETag, error) {
	if len(opts) > 1 {
		return ETag{}, fmt.Errorf("%w: at most one TagOptions value may be provided", ErrInvalidOption)
	}
	maxLen := DefaultMaxLength
	var errCfg errorConfig
	if len(opts) == 1 {
		o := opts[0]
		if o.MaxLength < 0 {
			return ETag{}, fmt.Errorf("%w: max length must not be negative", ErrInvalidOption)
		}
		if o.MaxLength > 0 {
			maxLen = o.MaxLength
		}
		var err error
		errCfg, err = buildErrorConfig(o.ErrorDomain, o.Field)
		if err != nil {
			return ETag{}, err
		}
	}

	overhead := 2
	if weak {
		overhead = 4
	}
	if len(value) > maxLen || len(value)+overhead > maxLen {
		return ETag{}, errCfg.tooLongError(maxLen)
	}
	if !utf8.ValidString(value) {
		return ETag{}, errCfg.invalidUTF8Error()
	}
	if !isValidOpaqueTag(value) {
		return ETag{}, errCfg.newError(ReasonInvalidETag, ErrInvalidETag, "ETag value contains invalid characters.", nil)
	}
	if weak {
		return ETag{raw: `W/"` + value + `"`}, nil
	}
	return ETag{raw: `"` + value + `"`}, nil
}

func parseETag(raw string, maxLen int, allowUnquoted bool, errCfg errorConfig) (ETag, error) {
	if len(raw) > maxLen {
		return ETag{}, errCfg.tooLongError(maxLen)
	}
	if !utf8.ValidString(raw) {
		return ETag{}, errCfg.invalidUTF8Error()
	}
	if raw == "" {
		return ETag{}, errCfg.newError(ReasonInvalidETag, ErrInvalidETag, "ETag must not be empty.", nil)
	}

	if len(raw) >= 4 && raw[0] == 'W' && raw[1] == '/' && raw[2] == '"' && raw[len(raw)-1] == '"' {
		opaque := raw[3 : len(raw)-1]
		if !isValidOpaqueTag(opaque) {
			return ETag{}, errCfg.newError(ReasonInvalidETag, ErrInvalidETag, "ETag contains invalid characters.", nil)
		}
		return ETag{raw: raw}, nil
	}

	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
		opaque := raw[1 : len(raw)-1]
		if !isValidOpaqueTag(opaque) {
			return ETag{}, errCfg.newError(ReasonInvalidETag, ErrInvalidETag, "ETag contains invalid characters.", nil)
		}
		return ETag{raw: raw}, nil
	}

	if !allowUnquoted {
		return ETag{}, errCfg.newError(ReasonInvalidETag, ErrInvalidETag, "ETag must be enclosed in double quotes.", nil)
	}
	if !isValidOpaqueTag(raw) {
		return ETag{}, errCfg.newError(ReasonInvalidETag, ErrInvalidETag, "ETag contains invalid characters.", nil)
	}
	if len(raw)+2 > maxLen {
		return ETag{}, errCfg.tooLongError(maxLen)
	}
	return ETag{raw: `"` + raw + `"`}, nil
}

func isValidOpaqueTag(s string) bool {
	for i := range len(s) {
		b := s[i]
		if b < 0x21 || b == '"' || b == 0x7f {
			return false
		}
	}
	return true
}

// ComputeStrong deterministically computes a strong [ETag] by hashing the count and
// length-prefixed byte slices of parts with SHA-256 and encoding the digest with
// unpadded URL-safe base64.
func ComputeStrong(parts ...[]byte) ETag {
	var buf [45]byte
	buf[0] = '"'
	encodeDigest(buf[1:44], parts)
	buf[44] = '"'
	return ETag{raw: string(buf[:])}
}

// ComputeWeak deterministically computes a weak [ETag] with the same SHA-256 opaque
// tag digest as [ComputeStrong] prefixed with W/.
func ComputeWeak(parts ...[]byte) ETag {
	var buf [47]byte
	buf[0] = 'W'
	buf[1] = '/'
	buf[2] = '"'
	encodeDigest(buf[3:46], parts)
	buf[46] = '"'
	return ETag{raw: string(buf[:])}
}

func encodeDigest(dst []byte, parts [][]byte) {
	h := sha256.New()
	_, _ = h.Write(etagHashDomain)
	var lenBuf [8]byte
	binary.BigEndian.PutUint64(lenBuf[:], uint64(len(parts)))
	_, _ = h.Write(lenBuf[:])
	for _, part := range parts {
		binary.BigEndian.PutUint64(lenBuf[:], uint64(len(part)))
		_, _ = h.Write(lenBuf[:])
		_, _ = h.Write(part)
	}
	var sum [sha256.Size]byte
	h.Sum(sum[:0])
	base64.RawURLEncoding.Encode(dst, sum[:])
}

// IsZero reports whether e is the zero (absent) [ETag].
func (e ETag) IsZero() bool {
	return e.raw == ""
}

// IsWeak reports whether e is a valid weak [ETag] bearing the W/ prefix.
func (e ETag) IsWeak() bool {
	return len(e.raw) >= 4 && e.raw[0] == 'W' && e.raw[1] == '/'
}

// IsStrong reports whether e is a valid strong [ETag].
func (e ETag) IsStrong() bool {
	return e.raw != "" && !e.IsWeak()
}

// Value returns the unquoted opaque-tag value of e, or "" for a zero or empty-opaque [ETag].
func (e ETag) Value() string {
	if e.IsZero() {
		return ""
	}
	if e.IsWeak() {
		return e.raw[3 : len(e.raw)-1]
	}
	return e.raw[1 : len(e.raw)-1]
}

// String returns the canonical RFC 7232 wire representation of e, or "" for the zero [ETag].
func (e ETag) String() string {
	return e.raw
}

// StrongEqual reports whether e and other match under RFC 7232 strong comparison:
// both must be non-zero, both must be strong, and their opaque tags must match exactly.
func (e ETag) StrongEqual(other ETag) bool {
	if e.IsZero() || other.IsZero() || e.IsWeak() || other.IsWeak() {
		return false
	}
	return e.raw == other.raw
}

// WeakEqual reports whether e and other match under RFC 7232 weak comparison:
// both must be non-zero and have identical opaque tags, regardless of weakness.
func (e ETag) WeakEqual(other ETag) bool {
	if e.IsZero() || other.IsZero() {
		return false
	}
	return e.Value() == other.Value()
}

// MarshalText implements [encoding.TextMarshaler], encoding e in canonical RFC 7232
// form or empty bytes for the zero [ETag].
func (e ETag) MarshalText() ([]byte, error) {
	if e.IsZero() {
		return []byte(""), nil
	}
	return []byte(e.raw), nil
}

// UnmarshalText implements [encoding.TextUnmarshaler], decoding a quoted RFC 7232 entity
// tag with default [Parse] rules or empty bytes into the zero [ETag].
func (e *ETag) UnmarshalText(text []byte) error {
	if e == nil {
		return errorConfig{}.newError(ReasonInvalidETag, ErrInvalidETag, "Cannot unmarshal into nil ETag.", nil)
	}
	if len(text) == 0 {
		*e = ETag{}
		return nil
	}
	parsed, err := Parse(string(text))
	if err != nil {
		return err
	}
	*e = parsed
	return nil
}
