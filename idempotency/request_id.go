// Package idempotency provides request-ID parsing, payload fingerprinting,
// lease-fenced idempotent execution via [Runner], [Run], and [Store], an
// in-memory [MemoryStore], and validate-only dry-run helpers.
//
// [RequestID] and [RecordKey] are comparable, immutable value types safe for
// concurrent read access. [Runner] and [MemoryStore] are safe for concurrent
// use by multiple goroutines.
//
// Invalid option structs, passing more than one option struct, lease-fencing
// failures, and codec errors return plain errors wrapping [ErrInvalidOption],
// [ErrLeaseLost], or [ErrCodec]. Client validation errors return structured
// [*aipstatus.Error] values with [aipstatus.CodeInvalidArgument], and duplicate
// in-flight rejections return [*aipstatus.Error] values with
// [aipstatus.CodeAborted] matching [ErrRequestInFlight].
package idempotency

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/values"
)

const (
	// DefaultErrorDomain is the default [aipstatus.ErrorInfo] domain attached to structured errors.
	DefaultErrorDomain = "github.com/AndreiCocan/golang-aip/idempotency"
	// DefaultTTL is the default retention lifetime of completed or persisted-failure idempotency records.
	DefaultTTL = 24 * time.Hour
	// DefaultLeaseTTL is the default lease duration granted to an in-flight execution before takeover is allowed.
	DefaultLeaseTTL = 30 * time.Second
	// DefaultMaxRequestIDLength is the default maximum byte length accepted by [ParseRequestID].
	DefaultMaxRequestIDLength = 128

	// ReasonInvalidUTF8 is the [aipstatus.ErrorInfo] reason used when a request ID contains invalid UTF-8 bytes.
	ReasonInvalidUTF8 = "INVALID_UTF8"
	// ReasonInvalidRequestID is the [aipstatus.ErrorInfo] reason used when a request ID violates format or length rules.
	ReasonInvalidRequestID = "INVALID_REQUEST_ID"
	// ReasonMissingRequestID is the [aipstatus.ErrorInfo] reason used when a required request ID is absent.
	ReasonMissingRequestID = "MISSING_REQUEST_ID"
	// ReasonFingerprintMismatch is the [aipstatus.ErrorInfo] reason used when a retried request ID carries a different payload fingerprint.
	ReasonFingerprintMismatch = "IDEMPOTENCY_FINGERPRINT_MISMATCH"
	// ReasonRequestInFlight is the [aipstatus.ErrorInfo] reason used when an identical request ID is currently executing.
	ReasonRequestInFlight = "REQUEST_IN_FLIGHT"
)

var (
	// ErrInvalidOption reports that a configuration option, store, context, or callback argument is invalid.
	ErrInvalidOption = errors.New("idempotency: invalid option")
	// ErrLeaseLost reports that an in-flight lease token is no longer active when attempting to complete a record.
	ErrLeaseLost = errors.New("idempotency: lease lost")
	// ErrDryRunRollback is a sentinel callers may return from transactional validate callbacks so [DryRun] treats the rolled-back preview as a success.
	ErrDryRunRollback = errors.New("idempotency: dry-run rollback")
	// ErrCodec reports that a [Codec] failed to marshal or unmarshal a typed response value in [Run].
	ErrCodec = errors.New("idempotency: codec error")

	// ErrInvalidUTF8 is the internal cause attached to [aipstatus.CodeInvalidArgument] errors for invalid UTF-8 input.
	ErrInvalidUTF8 = errors.New("idempotency: invalid UTF-8")
	// ErrInvalidRequestID is the internal cause attached to [aipstatus.CodeInvalidArgument] errors for malformed request IDs.
	ErrInvalidRequestID = errors.New("idempotency: invalid request ID")
	// ErrMissingRequestID is the internal cause attached to [aipstatus.CodeInvalidArgument] errors when a required request ID is missing.
	ErrMissingRequestID = errors.New("idempotency: request ID is required")
	// ErrFingerprintMismatch is the internal cause attached to [aipstatus.CodeInvalidArgument] errors when request payload fingerprints differ.
	ErrFingerprintMismatch = errors.New("idempotency: request payload does not match original request")
	// ErrRequestInFlight is the internal cause attached to [aipstatus.CodeAborted] errors when a matching request is already in flight.
	ErrRequestInFlight = errors.New("idempotency: request with the same request ID is already in flight")

	fingerprintHashDomain = []byte("golang-aip/idempotency/fingerprint/v1\x00")
)

// RequestIDOptions configures [ParseRequestID] and [MustParseRequestID].
// The zero value enforces optional case-insensitive UUIDv4 parsing with
// [DefaultMaxRequestIDLength] and [DefaultErrorDomain].
type RequestIDOptions struct {
	// MaxLength overrides [DefaultMaxRequestIDLength] when positive. Negative values fail with [ErrInvalidOption].
	MaxLength int
	// Required rejects empty strings with [ErrMissingRequestID].
	Required bool
	// CaseSensitive disables case-insensitive UUIDv4 parsing, rejecting uppercase hex digits.
	// Combining CaseSensitive with a non-nil CustomFormat fails with [ErrInvalidOption].
	CaseSensitive bool
	// CustomFormat replaces default UUIDv4 parsing with a custom predicate when non-nil.
	CustomFormat func(string) bool
	// ErrorDomain overrides [DefaultErrorDomain] when non-empty. Must be printable non-whitespace ASCII.
	ErrorDomain string
	// Field attaches a single [aipstatus.FieldViolation] to structured errors when non-empty.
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
	return c.newError(ReasonInvalidUTF8, ErrInvalidUTF8, "Request ID must be valid UTF-8.", nil)
}

// RequestID is a validated, comparable client request identifier used to deduplicate retries.
//
// By default, RequestID wraps a non-nil RFC 4122 version 4 [values.UUID] normalized to
// canonical lowercase hyphenated form. Custom formats may be constructed via
// [ParseRequestID] with [RequestIDOptions.CustomFormat]. The zero value represents an absent request ID.
type RequestID struct {
	raw    string
	uuid   values.UUID
	isUUID bool
}

type requestIDConfig struct {
	maxLen        int
	required      bool
	caseSensitive bool
	customFormat  func(string) bool
	errCfg        errorConfig
}

func resolveRequestIDConfig(opts []RequestIDOptions) (requestIDConfig, error) {
	if len(opts) > 1 {
		return requestIDConfig{}, fmt.Errorf("%w: at most one RequestIDOptions may be provided", ErrInvalidOption)
	}
	cfg := requestIDConfig{
		maxLen: DefaultMaxRequestIDLength,
	}
	if len(opts) == 0 {
		return cfg, nil
	}
	o := opts[0]
	if o.MaxLength < 0 {
		return requestIDConfig{}, fmt.Errorf("%w: max request ID length must not be negative", ErrInvalidOption)
	}
	if o.MaxLength > 0 {
		cfg.maxLen = o.MaxLength
	}
	if o.CustomFormat != nil && o.CaseSensitive {
		return requestIDConfig{}, fmt.Errorf("%w: CustomFormat cannot be combined with CaseSensitive", ErrInvalidOption)
	}
	errCfg, err := buildErrorConfig(o.ErrorDomain, o.Field)
	if err != nil {
		return requestIDConfig{}, err
	}
	cfg.required = o.Required
	cfg.caseSensitive = o.CaseSensitive
	cfg.customFormat = o.CustomFormat
	cfg.errCfg = errCfg
	return cfg, nil
}

// ParseRequestID validates and parses raw as a [RequestID].
//
// An empty raw string returns the zero [RequestID] and a nil error unless
// [RequestIDOptions.Required] is true, in which case it fails with [ErrMissingRequestID].
// Non-empty inputs default to non-nil RFC 4122 version 4 UUIDs parsed case-insensitively
// and normalized to lowercase. Passing invalid options or more than one [RequestIDOptions]
// returns [ErrInvalidOption]; validation failures return an [*aipstatus.Error] wrapping
// [ErrInvalidUTF8], [ErrMissingRequestID], or [ErrInvalidRequestID].
func ParseRequestID(raw string, opts ...RequestIDOptions) (RequestID, error) {
	cfg, err := resolveRequestIDConfig(opts)
	if err != nil {
		return RequestID{}, err
	}

	if raw == "" {
		if cfg.required {
			return RequestID{}, cfg.errCfg.newError(ReasonMissingRequestID, ErrMissingRequestID, "Request ID is required.", nil)
		}
		return RequestID{}, nil
	}

	if len(raw) > cfg.maxLen {
		return RequestID{}, cfg.errCfg.newError(
			ReasonInvalidRequestID,
			ErrInvalidRequestID,
			fmt.Sprintf("Request ID exceeds maximum length of %d bytes.", cfg.maxLen),
			nil,
		)
	}

	if !utf8.ValidString(raw) {
		return RequestID{}, cfg.errCfg.invalidUTF8Error()
	}

	if cfg.customFormat != nil {
		if !cfg.customFormat(raw) {
			return RequestID{}, cfg.errCfg.newError(ReasonInvalidRequestID, ErrInvalidRequestID, "Request ID does not match required format.", nil)
		}
		return RequestID{raw: raw}, nil
	}

	u, err := values.ParseUUIDv4(raw, values.UUIDOptions{CaseSensitive: cfg.caseSensitive})
	if err != nil || u.IsZero() {
		return RequestID{}, cfg.errCfg.newError(ReasonInvalidRequestID, ErrInvalidRequestID, "Request ID must be a valid non-nil RFC 4122 version 4 UUID.", nil)
	}
	return RequestID{
		raw:    u.String(),
		uuid:   u,
		isUUID: true,
	}, nil
}

// MustParseRequestID calls [ParseRequestID] and panics if validation fails.
func MustParseRequestID(raw string, opts ...RequestIDOptions) RequestID {
	id, err := ParseRequestID(raw, opts...)
	if err != nil {
		panic(err)
	}
	return id
}

// NewRequestID generates a new random RFC 4122 version 4 UUID [RequestID].
func NewRequestID() RequestID {
	u := values.NewUUIDv4()
	return RequestID{
		raw:    u.String(),
		uuid:   u,
		isUUID: true,
	}
}

// RequestIDFromUUID wraps a validated non-nil RFC 4122 version 4 [values.UUID] as a [RequestID].
// Zero or non-v4 UUID values fail with an [*aipstatus.Error] wrapping [ErrInvalidRequestID].
func RequestIDFromUUID(u values.UUID) (RequestID, error) {
	if u.IsZero() || (u[6]>>4) != 4 || (u[8]&0xc0) != 0x80 {
		return RequestID{}, errorConfig{}.newError(ReasonInvalidRequestID, ErrInvalidRequestID, "UUID must be a valid non-nil RFC 4122 version 4 UUID.", nil)
	}
	return RequestID{
		raw:    u.String(),
		uuid:   u,
		isUUID: true,
	}, nil
}

// HashFingerprint computes a domain-separated, length-prefixed SHA-256 digest over parts
// suitable for [Key.Fingerprint] and [RunOptions.Fingerprint].
func HashFingerprint(parts ...[]byte) []byte {
	h := sha256.New()
	_, _ = h.Write(fingerprintHashDomain)
	var lenBuf [8]byte
	binary.BigEndian.PutUint64(lenBuf[:], uint64(len(parts)))
	_, _ = h.Write(lenBuf[:])
	for _, part := range parts {
		binary.BigEndian.PutUint64(lenBuf[:], uint64(len(part)))
		_, _ = h.Write(lenBuf[:])
		_, _ = h.Write(part)
	}
	out := make([]byte, 0, sha256.Size)
	return h.Sum(out)
}

// IsZero reports whether id is the zero (absent) [RequestID].
func (id RequestID) IsZero() bool {
	return id.raw == ""
}

// String returns the canonical string representation of id, or "" for the zero value.
func (id RequestID) String() string {
	return id.raw
}

// UUID returns the underlying [values.UUID] and true if id was constructed as a UUIDv4
// request ID, or the zero UUID and false for zero or custom-format request IDs.
func (id RequestID) UUID() (values.UUID, bool) {
	if !id.isUUID {
		return values.UUID{}, false
	}
	return id.uuid, true
}

// Equal reports whether id and other represent the same [RequestID].
func (id RequestID) Equal(other RequestID) bool {
	return id == other
}

// MarshalText implements [encoding.TextMarshaler], encoding id in canonical form or
// empty bytes for the zero [RequestID].
func (id RequestID) MarshalText() ([]byte, error) {
	if id.IsZero() {
		return []byte(""), nil
	}
	return []byte(id.raw), nil
}

// UnmarshalText implements [encoding.TextUnmarshaler], decoding a UUIDv4 request ID
// using default [ParseRequestID] rules or empty bytes into the zero [RequestID].
func (id *RequestID) UnmarshalText(text []byte) error {
	if id == nil {
		return errorConfig{}.newError(ReasonInvalidRequestID, ErrInvalidRequestID, "Cannot unmarshal into nil RequestID.", nil)
	}
	if len(text) == 0 {
		*id = RequestID{}
		return nil
	}
	parsed, err := ParseRequestID(string(text))
	if err != nil {
		return err
	}
	*id = parsed
	return nil
}
