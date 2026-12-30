package aiphttp

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

const (
	// DefaultErrorDomain is the default [aipstatus.ErrorInfo] domain attached to structured errors produced by this package.
	DefaultErrorDomain = "github.com/AndreiCocan/golang-aip/http"

	// HeaderETag is the canonical HTTP ETag header name.
	HeaderETag = "ETag"
	// HeaderIfMatch is the canonical HTTP If-Match conditional request header name.
	HeaderIfMatch = "If-Match"
	// HeaderIfNoneMatch is the canonical HTTP If-None-Match conditional request header name.
	HeaderIfNoneMatch = "If-None-Match"
	// HeaderFieldMask is the default HTTP header name used for side-channel partial-response field masks.
	HeaderFieldMask = "X-Goog-FieldMask"
	// HeaderAcceptLanguage is the canonical HTTP Accept-Language header name.
	HeaderAcceptLanguage = "Accept-Language"
	// HeaderRetryAfter is the canonical HTTP Retry-After response header name.
	HeaderRetryAfter = "Retry-After"
	// QueryParamFieldMask is the default URL query parameter name used for side-channel partial-response field masks.
	QueryParamFieldMask = "$fields"

	// DefaultMaxErrorBodyBytes is the default maximum byte length accepted when decoding HTTP JSON error bodies.
	DefaultMaxErrorBodyBytes = 1 << 20
	// DefaultMaxFieldMaskLength is the default maximum byte length accepted for an extracted side-channel field mask.
	DefaultMaxFieldMaskLength = 8192
	// DefaultMaxQueryLength is the default maximum byte length accepted for a raw URL query string.
	DefaultMaxQueryLength = 16384

	// ReasonInvalidUTF8 is the [aipstatus.ErrorInfo] reason used when request input contains invalid UTF-8 bytes.
	ReasonInvalidUTF8 = "INVALID_UTF8"
	// ReasonInvalidQuery is the [aipstatus.ErrorInfo] reason used when a URL query string is malformed.
	ReasonInvalidQuery = "INVALID_QUERY"
	// ReasonQueryTooLong is the [aipstatus.ErrorInfo] reason used when a URL query string exceeds the maximum byte length.
	ReasonQueryTooLong = "QUERY_TOO_LONG"
	// ReasonDuplicateQueryParam is the [aipstatus.ErrorInfo] reason used when a query parameter is repeated or conflicts with its alias.
	ReasonDuplicateQueryParam = "DUPLICATE_QUERY_PARAM"
	// ReasonUnknownQueryParam is the [aipstatus.ErrorInfo] reason used when unrecognized query parameters are rejected.
	ReasonUnknownQueryParam = "UNKNOWN_QUERY_PARAM"
	// ReasonInvalidQueryParam is the [aipstatus.ErrorInfo] reason used when a query parameter value fails type parsing.
	ReasonInvalidQueryParam = "INVALID_QUERY_PARAM"
	// ReasonConflictingFieldMask is the [aipstatus.ErrorInfo] reason used when a field mask is sent in both query and header channels.
	ReasonConflictingFieldMask = "CONFLICTING_FIELD_MASK"
	// ReasonFieldMaskTooLong is the [aipstatus.ErrorInfo] reason used when a field mask exceeds the maximum byte length.
	ReasonFieldMaskTooLong = "FIELD_MASK_TOO_LONG"
	// ReasonMultipleETagHeaders is the [aipstatus.ErrorInfo] reason used when multiple ETag header fields are present.
	ReasonMultipleETagHeaders = "MULTIPLE_ETAG_HEADERS"
	// ReasonInternal is the [aipstatus.ErrorInfo] reason used for fallback internal server errors.
	ReasonInternal = "INTERNAL_ERROR"
	// ReasonCancelled is the [aipstatus.ErrorInfo] reason used for fallback cancelled request errors.
	ReasonCancelled = "REQUEST_CANCELLED"
	// ReasonDeadlineExceeded is the [aipstatus.ErrorInfo] reason used for fallback deadline-exceeded errors.
	ReasonDeadlineExceeded = "DEADLINE_EXCEEDED"

	typeURLPrefix = "type.googleapis.com/"

	typeNameErrorInfo           = "google.rpc.ErrorInfo"
	typeNameBadRequest          = "google.rpc.BadRequest"
	typeNamePreconditionFailure = "google.rpc.PreconditionFailure"
	typeNameQuotaFailure        = "google.rpc.QuotaFailure"
	typeNameResourceInfo        = "google.rpc.ResourceInfo"
	typeNameRetryInfo           = "google.rpc.RetryInfo"
	typeNameLocalizedMessage    = "google.rpc.LocalizedMessage"
	typeNameHelp                = "google.rpc.Help"
	typeNameDebugInfo           = "google.rpc.DebugInfo"
	typeNameRequestInfo         = "google.rpc.RequestInfo"

	maxDurationSecs  = math.MaxInt64 / int64(time.Second)
	maxDurationNanos = math.MaxInt64 % int64(time.Second)
)

var (
	// ErrInvalidOption reports that a configuration option or required argument is invalid, conflicting, or nil.
	ErrInvalidOption = errors.New("aiphttp: invalid option")
	// ErrInvalidStatus reports that a status error or HTTP/1.1+JSON error payload is nil, malformed, or inconsistent.
	ErrInvalidStatus = errors.New("aiphttp: invalid status")
	// ErrMissingErrorInfo reports that a decoded HTTP/1.1+JSON error body does not include a google.rpc.ErrorInfo detail.
	ErrMissingErrorInfo = errors.New("aiphttp: missing error info")
	// ErrUnsupportedDetail reports that a detail payload is not one of the ten standard google.rpc error detail types.
	ErrUnsupportedDetail = errors.New("aiphttp: unsupported detail")
	// ErrDuplicateDetail reports that an HTTP/1.1+JSON error body contains more than one detail of the same message type.
	ErrDuplicateDetail = errors.New("aiphttp: duplicate detail")
	// ErrBodyTooLarge reports that an HTTP/1.1+JSON error body exceeds the configured byte limit.
	ErrBodyTooLarge = errors.New("aiphttp: error body too large")
	// ErrInvalidUTF8 reports that HTTP request or error body input contains invalid UTF-8 bytes.
	ErrInvalidUTF8 = errors.New("aiphttp: invalid UTF-8")
	// ErrInvalidQuery reports that a URL query string is too long, malformed, contains semicolons, or has invalid percent-encoding.
	ErrInvalidQuery = errors.New("aiphttp: invalid query")
	// ErrDuplicateQueryParam reports that a query parameter appears more than once or conflicts with its camelCase/snake_case alias.
	ErrDuplicateQueryParam = errors.New("aiphttp: duplicate query parameter")
	// ErrUnknownQueryParam reports that a query contains unrecognized parameters when unknown-parameter rejection is enabled.
	ErrUnknownQueryParam = errors.New("aiphttp: unknown query parameter")
	// ErrInvalidQueryParam reports that a query parameter value cannot be parsed into the expected scalar type.
	ErrInvalidQueryParam = errors.New("aiphttp: invalid query parameter")
	// ErrConflictingFieldMask reports that a field mask was supplied in both query and header channels without a precedence rule.
	ErrConflictingFieldMask = errors.New("aiphttp: conflicting field mask")
	// ErrFieldMaskTooLong reports that an extracted field mask exceeds the configured maximum byte length.
	ErrFieldMaskTooLong = errors.New("aiphttp: field mask exceeds maximum length")
	// ErrMultipleETagHeaders reports that an HTTP header map contains more than one ETag header value.
	ErrMultipleETagHeaders = errors.New("aiphttp: multiple ETag headers")
)

// MarshalErrorOptions configures [MarshalError].
// The zero value preserves all attached details including [aipstatus.DebugInfo].
type MarshalErrorOptions struct {
	// StripDebugInfo omits any [aipstatus.DebugInfo] detail from the encoded JSON body.
	StripDebugInfo bool
}

// ErrorOptions configures [WriteError], [NewHandler], [MustNewHandler], and
// [MiddlewareConfig.Errors].
// The zero value uses [DefaultErrorDomain] for fallback errors, preserves
// [aipstatus.DebugInfo], omits the Retry-After header, and maps non-status
// errors safely without exposing raw error text.
type ErrorOptions struct {
	// ErrorDomain overrides [DefaultErrorDomain] for fallback cancelled,
	// deadline-exceeded, and internal errors. When non-empty, it must consist of
	// printable non-whitespace ASCII characters (0x21..0x7E).
	ErrorDomain string
	// DefaultErrorDomain rewrites default golang-aip library error domains to
	// this value via [aipstatus.RewriteDefaultDomain], leaving explicit caller
	// domains unchanged. It also sets the fallback error domain when ErrorDomain
	// is empty. When non-empty, it must consist of printable non-whitespace ASCII
	// characters (0x21..0x7E).
	DefaultErrorDomain string
	// StripDebugInfo omits any [aipstatus.DebugInfo] detail from the encoded JSON body.
	StripDebugInfo bool
	// FallbackMapper maps errors that do not wrap an initialized [*aipstatus.Error].
	// If nil or if it returns nil or an uninitialized error, safe default mapping applies.
	FallbackMapper func(error) *aipstatus.Error
	// RetryAfterHeader sets the Retry-After response header to the ceiling whole-second
	// count (at least 1) whenever the error carries a positive [aipstatus.RetryInfo.RetryDelay].
	RetryAfterHeader bool
}

// DecodeErrorOptions configures [ReadError] and [UnmarshalError].
// The zero value rejects unrecognized detail types, enforces [DefaultMaxErrorBodyBytes],
// and applies default [aipstatus.New] validation rules.
type DecodeErrorOptions struct {
	// IgnoreUnknownDetails skips unrecognized detail @type values instead of
	// returning [ErrUnsupportedDetail]. Duplicate unknown detail types still fail
	// with [ErrDuplicateDetail].
	IgnoreUnknownDetails bool
	// StatusOptions forwards additional [aipstatus.Options] to [aipstatus.New]
	// when constructing the decoded [*aipstatus.Error].
	StatusOptions aipstatus.Options
	// MaxBodyBytes overrides [DefaultMaxErrorBodyBytes] when positive.
	// Negative values and [math.MaxInt64] fail with [ErrInvalidOption].
	MaxBodyBytes int64
}

func singleOption[T any](opts []T) (T, error) {
	var zero T
	if len(opts) > 1 {
		return zero, fmt.Errorf("%w: at most one options struct may be provided", ErrInvalidOption)
	}
	if len(opts) == 1 {
		return opts[0], nil
	}
	return zero, nil
}

func hasStatusErrorOptions(o aipstatus.Options) bool {
	return len(o.Details) > 0 ||
		o.Cause != nil ||
		len(o.Metadata) > 0 ||
		o.AllowEmptyMessage ||
		o.SkipFieldViolationReasonValidation
}

type errorConfig struct {
	domain string
}

func applyDomainOption(c *errorConfig, domain string) error {
	if domain == "" {
		return nil
	}
	if !isValidErrorDomain(domain) {
		return fmt.Errorf("%w: error domain must be non-empty printable non-whitespace ASCII", ErrInvalidOption)
	}
	c.domain = domain
	return nil
}

func applyDefaultDomainOption(dst *string, domain string) error {
	if domain == "" {
		return nil
	}
	if !isValidErrorDomain(domain) {
		return fmt.Errorf("%w: error domain must be non-empty printable non-whitespace ASCII", ErrInvalidOption)
	}
	*dst = domain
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

func (c errorConfig) newFieldError(field, reason string, cause error, message string, metadata map[string]string) error {
	info := aipstatus.ErrorInfo{
		Reason:   reason,
		Domain:   c.effectiveDomain(),
		Metadata: metadata,
	}
	if field == "" {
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
							Field:       field,
							Description: message,
							Reason:      reason,
						},
					},
				},
			},
		},
	)
}

// CodeFromHTTPStatus maps an HTTP status code to its canonical [aipstatus.Code].
// All 2xx responses map to [aipstatus.CodeOK], unmapped 4xx responses map to
// [aipstatus.CodeFailedPrecondition], unmapped 5xx responses map to [aipstatus.CodeInternal],
// and all other values map to [aipstatus.CodeUnknown].
func CodeFromHTTPStatus(status int) aipstatus.Code {
	if status >= http.StatusOK && status < http.StatusMultipleChoices {
		return aipstatus.CodeOK
	}
	switch status {
	case http.StatusBadRequest:
		return aipstatus.CodeInvalidArgument
	case http.StatusUnauthorized:
		return aipstatus.CodeUnauthenticated
	case http.StatusForbidden:
		return aipstatus.CodePermissionDenied
	case http.StatusNotFound:
		return aipstatus.CodeNotFound
	case http.StatusConflict:
		return aipstatus.CodeAborted
	case http.StatusTooManyRequests:
		return aipstatus.CodeResourceExhausted
	case 499:
		return aipstatus.CodeCancelled
	case http.StatusInternalServerError:
		return aipstatus.CodeInternal
	case http.StatusNotImplemented:
		return aipstatus.CodeUnimplemented
	case http.StatusServiceUnavailable:
		return aipstatus.CodeUnavailable
	case http.StatusGatewayTimeout:
		return aipstatus.CodeDeadlineExceeded
	default:
		if status >= http.StatusBadRequest && status < http.StatusInternalServerError {
			return aipstatus.CodeFailedPrecondition
		}
		if status >= http.StatusInternalServerError && status < 600 {
			return aipstatus.CodeInternal
		}
		return aipstatus.CodeUnknown
	}
}

type marshalErrorConfig struct {
	stripDebugInfo bool
}

type writeErrorConfig struct {
	errCfg             errorConfig
	defaultErrorDomain string
	stripDebugInfo     bool
	fallbackMapper     func(error) *aipstatus.Error
	retryAfterHeader   bool
}

type errorDecodeConfig struct {
	ignoreUnknownDetails bool
	hasStatusOpts        bool
	statusOpts           aipstatus.Options
	maxBodyBytes         int64
}

func buildWriteErrorConfig(opts []ErrorOptions) (writeErrorConfig, error) {
	opt, err := singleOption(opts)
	if err != nil {
		return writeErrorConfig{}, err
	}
	return buildWriteErrorConfigFromOption(opt)
}

func buildWriteErrorConfigFromOption(opt ErrorOptions) (writeErrorConfig, error) {
	var cfg writeErrorConfig
	if err := applyDomainOption(&cfg.errCfg, opt.ErrorDomain); err != nil {
		return writeErrorConfig{}, err
	}
	if err := applyDefaultDomainOption(&cfg.defaultErrorDomain, opt.DefaultErrorDomain); err != nil {
		return writeErrorConfig{}, err
	}
	cfg.stripDebugInfo = opt.StripDebugInfo
	cfg.fallbackMapper = opt.FallbackMapper
	cfg.retryAfterHeader = opt.RetryAfterHeader
	return cfg, nil
}

func buildErrorDecodeConfig(opts []DecodeErrorOptions) (errorDecodeConfig, error) {
	opt, err := singleOption(opts)
	if err != nil {
		return errorDecodeConfig{}, err
	}
	maxBodyBytes := int64(DefaultMaxErrorBodyBytes)
	if opt.MaxBodyBytes < 0 || opt.MaxBodyBytes == math.MaxInt64 {
		return errorDecodeConfig{}, fmt.Errorf("%w: max body bytes must be between 1 and math.MaxInt64-1", ErrInvalidOption)
	}
	if opt.MaxBodyBytes > 0 {
		maxBodyBytes = opt.MaxBodyBytes
	}
	return errorDecodeConfig{
		ignoreUnknownDetails: opt.IgnoreUnknownDetails,
		hasStatusOpts:        hasStatusErrorOptions(opt.StatusOptions),
		statusOpts:           opt.StatusOptions,
		maxBodyBytes:         maxBodyBytes,
	}, nil
}

type jsonErrorEnvelope struct {
	Error jsonErrorStatus `json:"error"`
}

type jsonErrorStatus struct {
	Code    int    `json:"code"`
	Message string `json:"message,omitempty"`
	Status  string `json:"status"`
	Details []any  `json:"details,omitempty"`
}

type jsonErrorInfo struct {
	Type     string            `json:"@type"`
	Reason   string            `json:"reason,omitempty"`
	Domain   string            `json:"domain,omitempty"`
	Metadata map[string]string `json:"metadata,omitempty"`
}

type jsonBadRequest struct {
	Type            string               `json:"@type"`
	FieldViolations []jsonFieldViolation `json:"fieldViolations,omitempty"`
}

type jsonFieldViolation struct {
	Field            string                    `json:"field,omitempty"`
	Description      string                    `json:"description,omitempty"`
	Reason           string                    `json:"reason,omitempty"`
	LocalizedMessage *jsonLocalizedMessageBody `json:"localizedMessage,omitempty"`
}

type jsonLocalizedMessageBody struct {
	Locale  string `json:"locale,omitempty"`
	Message string `json:"message,omitempty"`
}

type jsonPreconditionFailure struct {
	Type       string                      `json:"@type"`
	Violations []jsonPreconditionViolation `json:"violations,omitempty"`
}

type jsonPreconditionViolation struct {
	Type        string `json:"type,omitempty"`
	Subject     string `json:"subject,omitempty"`
	Description string `json:"description,omitempty"`
}

type jsonQuotaFailure struct {
	Type       string               `json:"@type"`
	Violations []jsonQuotaViolation `json:"violations,omitempty"`
}

type jsonQuotaViolation struct {
	Subject          string            `json:"subject,omitempty"`
	Description      string            `json:"description,omitempty"`
	APIService       string            `json:"apiService,omitempty"`
	QuotaMetric      string            `json:"quotaMetric,omitempty"`
	QuotaID          string            `json:"quotaId,omitempty"`
	QuotaDimensions  map[string]string `json:"quotaDimensions,omitempty"`
	QuotaValue       string            `json:"quotaValue,omitempty"`
	FutureQuotaValue *string           `json:"futureQuotaValue,omitempty"`
}

type jsonResourceInfo struct {
	Type         string `json:"@type"`
	ResourceType string `json:"resourceType,omitempty"`
	ResourceName string `json:"resourceName,omitempty"`
	Owner        string `json:"owner,omitempty"`
	Description  string `json:"description,omitempty"`
}

type jsonRetryInfo struct {
	Type       string `json:"@type"`
	RetryDelay string `json:"retryDelay,omitempty"`
}

type jsonLocalizedMessage struct {
	Type    string `json:"@type"`
	Locale  string `json:"locale,omitempty"`
	Message string `json:"message,omitempty"`
}

type jsonHelp struct {
	Type  string         `json:"@type"`
	Links []jsonHelpLink `json:"links,omitempty"`
}

type jsonHelpLink struct {
	Description string `json:"description,omitempty"`
	URL         string `json:"url,omitempty"`
}

type jsonDebugInfo struct {
	Type         string   `json:"@type"`
	StackEntries []string `json:"stackEntries,omitempty"`
	Detail       string   `json:"detail,omitempty"`
}

type jsonRequestInfo struct {
	Type        string `json:"@type"`
	RequestID   string `json:"requestId,omitempty"`
	ServingData string `json:"servingData,omitempty"`
}

// MarshalError encodes an initialized [*aipstatus.Error] into the canonical
// HTTP/1.1+JSON error envelope with HTTP status code, canonical status name,
// message, and standard typed detail objects.
//
// It returns [ErrInvalidOption] if more than one [MarshalErrorOptions] value is
// supplied, or an error wrapping [ErrInvalidStatus] if err is nil or uninitialized.
func MarshalError(err *aipstatus.Error, opts ...MarshalErrorOptions) ([]byte, error) {
	opt, optErr := singleOption(opts)
	if optErr != nil {
		return nil, optErr
	}
	return marshalErrorWithConfig(err, marshalErrorConfig{stripDebugInfo: opt.StripDebugInfo})
}

func marshalErrorWithConfig(err *aipstatus.Error, cfg marshalErrorConfig) ([]byte, error) {
	if err == nil || !err.Code().IsError() {
		return nil, fmt.Errorf("%w: error must be a non-nil initialized status error", ErrInvalidStatus)
	}

	var details []any
	for d := range err.Details() {
		if cfg.stripDebugInfo {
			if _, isDebug := d.(aipstatus.DebugInfo); isDebug {
				continue
			}
		}
		encoded, encErr := encodeJSONDetail(d)
		if encErr != nil {
			return nil, encErr
		}
		details = append(details, encoded)
	}

	env := jsonErrorEnvelope{
		Error: jsonErrorStatus{
			Code:    err.Code().HTTPStatus(),
			Message: err.Message(),
			Status:  err.Code().String(),
			Details: details,
		},
	}
	return json.Marshal(env)
}

func encodeJSONDetail(d aipstatus.Detail) (any, error) {
	switch v := d.(type) {
	case aipstatus.ErrorInfo:
		return jsonErrorInfo{
			Type:     typeURLPrefix + typeNameErrorInfo,
			Reason:   v.Reason,
			Domain:   v.Domain,
			Metadata: v.Metadata,
		}, nil
	case aipstatus.BadRequest:
		return encodeBadRequestJSON(v), nil
	case aipstatus.PreconditionFailure:
		return encodePreconditionFailureJSON(v), nil
	case aipstatus.QuotaFailure:
		return encodeQuotaFailureJSON(v), nil
	case aipstatus.ResourceInfo:
		return jsonResourceInfo{
			Type:         typeURLPrefix + typeNameResourceInfo,
			ResourceType: v.ResourceType,
			ResourceName: v.ResourceName,
			Owner:        v.Owner,
			Description:  v.Description,
		}, nil
	case aipstatus.RetryInfo:
		if v.RetryDelay < 0 {
			return nil, fmt.Errorf("%w: retry delay must not be negative", ErrInvalidStatus)
		}
		return jsonRetryInfo{
			Type:       typeURLPrefix + typeNameRetryInfo,
			RetryDelay: formatProtoDuration(v.RetryDelay),
		}, nil
	case aipstatus.LocalizedMessage:
		return jsonLocalizedMessage{
			Type:    typeURLPrefix + typeNameLocalizedMessage,
			Locale:  v.Locale,
			Message: v.Message,
		}, nil
	case aipstatus.Help:
		return encodeHelpJSON(v), nil
	case aipstatus.DebugInfo:
		return jsonDebugInfo{
			Type:         typeURLPrefix + typeNameDebugInfo,
			StackEntries: v.StackEntries,
			Detail:       v.Detail,
		}, nil
	case aipstatus.RequestInfo:
		return jsonRequestInfo{
			Type:        typeURLPrefix + typeNameRequestInfo,
			RequestID:   v.RequestID,
			ServingData: v.ServingData,
		}, nil
	default:
		return nil, fmt.Errorf("%w: unsupported detail type %T", ErrUnsupportedDetail, d)
	}
}

func encodeBadRequestJSON(v aipstatus.BadRequest) jsonBadRequest {
	violations := make([]jsonFieldViolation, len(v.FieldViolations))
	for i, fv := range v.FieldViolations {
		item := jsonFieldViolation{
			Field:       fv.Field,
			Description: fv.Description,
			Reason:      fv.Reason,
		}
		if fv.LocalizedMessage != nil {
			item.LocalizedMessage = &jsonLocalizedMessageBody{
				Locale:  fv.LocalizedMessage.Locale,
				Message: fv.LocalizedMessage.Message,
			}
		}
		violations[i] = item
	}
	return jsonBadRequest{
		Type:            typeURLPrefix + typeNameBadRequest,
		FieldViolations: violations,
	}
}

func encodePreconditionFailureJSON(v aipstatus.PreconditionFailure) jsonPreconditionFailure {
	violations := make([]jsonPreconditionViolation, len(v.Violations))
	for i, pv := range v.Violations {
		violations[i] = jsonPreconditionViolation{
			Type:        pv.Type,
			Subject:     pv.Subject,
			Description: pv.Description,
		}
	}
	return jsonPreconditionFailure{
		Type:       typeURLPrefix + typeNamePreconditionFailure,
		Violations: violations,
	}
}

func encodeQuotaFailureJSON(v aipstatus.QuotaFailure) jsonQuotaFailure {
	violations := make([]jsonQuotaViolation, len(v.Violations))
	for i, qv := range v.Violations {
		item := jsonQuotaViolation{
			Subject:         qv.Subject,
			Description:     qv.Description,
			APIService:      qv.APIService,
			QuotaMetric:     qv.QuotaMetric,
			QuotaID:         qv.QuotaID,
			QuotaDimensions: qv.QuotaDimensions,
		}
		if qv.QuotaValue != 0 {
			item.QuotaValue = strconv.FormatInt(qv.QuotaValue, 10)
		}
		if qv.FutureQuotaValue != nil {
			s := strconv.FormatInt(*qv.FutureQuotaValue, 10)
			item.FutureQuotaValue = &s
		}
		violations[i] = item
	}
	return jsonQuotaFailure{
		Type:       typeURLPrefix + typeNameQuotaFailure,
		Violations: violations,
	}
}

func encodeHelpJSON(v aipstatus.Help) jsonHelp {
	links := make([]jsonHelpLink, len(v.Links))
	for i, l := range v.Links {
		links[i] = jsonHelpLink{
			Description: l.Description,
			URL:         l.URL,
		}
	}
	return jsonHelp{
		Type:  typeURLPrefix + typeNameHelp,
		Links: links,
	}
}

func formatProtoDuration(d time.Duration) string {
	secs := int64(d / time.Second)
	nanos := int64(d % time.Second)
	if nanos == 0 {
		return strconv.FormatInt(secs, 10) + "s"
	}
	switch {
	case nanos%1_000_000 == 0:
		return fmt.Sprintf("%d.%03ds", secs, nanos/1_000_000)
	case nanos%1_000 == 0:
		return fmt.Sprintf("%d.%06ds", secs, nanos/1_000)
	default:
		return fmt.Sprintf("%d.%09ds", secs, nanos)
	}
}

// WriteError writes err to w as an HTTP/1.1+JSON error response with
// Content-Type "application/json; charset=utf-8" and "X-Content-Type-Options: nosniff".
//
// If err wraps an initialized [*aipstatus.Error], it is written directly (with
// library-default domains rewritten when [ErrorOptions.DefaultErrorDomain] is set).
// Otherwise WriteError applies [ErrorOptions.FallbackMapper] or maps [context.Canceled],
// [context.DeadlineExceeded], and generic errors to canonical status errors without
// exposing raw error text. It returns an error wrapping [ErrInvalidOption] if w or err
// is nil, any option is invalid, or more than one [ErrorOptions] value is supplied,
// before writing headers or body.
func WriteError(w http.ResponseWriter, err error, opts ...ErrorOptions) error {
	if w == nil {
		return fmt.Errorf("%w: response writer must not be nil", ErrInvalidOption)
	}
	if err == nil {
		return fmt.Errorf("%w: error must not be nil", ErrInvalidOption)
	}
	cfg, cfgErr := buildWriteErrorConfig(opts)
	if cfgErr != nil {
		return cfgErr
	}
	return writeErrorWithConfig(w, err, cfg)
}

func writeErrorWithConfig(w http.ResponseWriter, err error, cfg writeErrorConfig) error {
	statusErr := resolveStatusError(err, cfg)
	body, marshalErr := marshalErrorWithConfig(statusErr, marshalErrorConfig{
		stripDebugInfo: cfg.stripDebugInfo,
	})
	if marshalErr != nil {
		return marshalErr
	}

	hdr := w.Header()
	hdr.Set("Content-Type", "application/json; charset=utf-8")
	hdr.Set("X-Content-Type-Options", "nosniff")
	if cfg.retryAfterHeader {
		setRetryAfterHeader(hdr, statusErr)
	}

	w.WriteHeader(statusErr.Code().HTTPStatus())
	_, writeErr := w.Write(body) //nolint:gosec // JSON-encoded payload with application/json and nosniff headers.
	return writeErr
}

func setRetryAfterHeader(hdr http.Header, statusErr *aipstatus.Error) {
	retryInfo, ok := aipstatus.DetailAs[aipstatus.RetryInfo](statusErr)
	if !ok || retryInfo.RetryDelay <= 0 {
		return
	}
	secs := retryInfo.RetryDelay / time.Second
	if retryInfo.RetryDelay%time.Second != 0 {
		secs++
	}
	if secs < 1 {
		secs = 1
	}
	hdr.Set(HeaderRetryAfter, strconv.FormatInt(int64(secs), 10))
}

func applyDefaultErrorDomain(statusErr *aipstatus.Error, domain string) *aipstatus.Error {
	if domain == "" {
		return statusErr
	}
	if rewritten, ok := aipstatus.FromError(aipstatus.RewriteDefaultDomain(statusErr, domain)); ok {
		return rewritten
	}
	return statusErr
}

func resolveStatusError(err error, cfg writeErrorConfig) *aipstatus.Error {
	if statusErr, ok := aipstatus.FromError(err); ok {
		return applyDefaultErrorDomain(statusErr, cfg.defaultErrorDomain)
	}
	if cfg.fallbackMapper != nil {
		if mapped := cfg.fallbackMapper(err); mapped != nil && mapped.Code().IsError() {
			return applyDefaultErrorDomain(mapped, cfg.defaultErrorDomain)
		}
	}
	domain := cmp.Or(cfg.errCfg.domain, cfg.defaultErrorDomain, DefaultErrorDomain)
	switch {
	case errors.Is(err, context.Canceled):
		return aipstatus.MustNew(
			aipstatus.CodeCancelled,
			"Request was cancelled.",
			aipstatus.ErrorInfo{Reason: ReasonCancelled, Domain: domain},
			aipstatus.Options{Cause: err},
		)
	case errors.Is(err, context.DeadlineExceeded):
		return aipstatus.MustNew(
			aipstatus.CodeDeadlineExceeded,
			"Request deadline exceeded.",
			aipstatus.ErrorInfo{Reason: ReasonDeadlineExceeded, Domain: domain},
			aipstatus.Options{Cause: err},
		)
	default:
		return aipstatus.MustNew(
			aipstatus.CodeInternal,
			"Internal server error.",
			aipstatus.ErrorInfo{Reason: ReasonInternal, Domain: domain},
			aipstatus.Options{Cause: err},
		)
	}
}

// ReadError reads up to the configured body byte limit from r and decodes an
// HTTP/1.1+JSON error envelope into an immutable [*aipstatus.Error].
//
// It returns [ErrInvalidOption] if r is nil, any option is invalid, or more than
// one [DecodeErrorOptions] value is supplied, and [ErrBodyTooLarge] if the body
// exceeds the configured byte limit.
func ReadError(r io.Reader, opts ...DecodeErrorOptions) (*aipstatus.Error, error) {
	if r == nil {
		return nil, fmt.Errorf("%w: reader must not be nil", ErrInvalidOption)
	}
	cfg, err := buildErrorDecodeConfig(opts)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(r, cfg.maxBodyBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > cfg.maxBodyBytes {
		return nil, fmt.Errorf("%w: error body exceeds maximum of %d bytes", ErrBodyTooLarge, cfg.maxBodyBytes)
	}
	return unmarshalErrorWithConfig(data, cfg)
}

// UnmarshalError validates and decodes an HTTP/1.1+JSON error envelope into an
// immutable [*aipstatus.Error].
//
// It returns [ErrInvalidOption] if any option is invalid or more than one
// [DecodeErrorOptions] value is supplied. It verifies valid UTF-8 ([ErrInvalidUTF8]),
// enforces body size limits ([ErrBodyTooLarge]), rejects trailing JSON tokens,
// duplicate JSON keys, and conflicting camelCase/snake_case detail fields
// ([ErrInvalidStatus]), checks that error.code matches the HTTP status of
// error.status ([ErrInvalidStatus]), rejects duplicate detail types including
// unknown types ([ErrDuplicateDetail]), rejects unknown detail types unless
// [DecodeErrorOptions.IgnoreUnknownDetails] is true ([ErrUnsupportedDetail]),
// and requires google.rpc.ErrorInfo ([ErrMissingErrorInfo]).
func UnmarshalError(data []byte, opts ...DecodeErrorOptions) (*aipstatus.Error, error) {
	cfg, err := buildErrorDecodeConfig(opts)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > cfg.maxBodyBytes {
		return nil, fmt.Errorf("%w: error body exceeds maximum of %d bytes", ErrBodyTooLarge, cfg.maxBodyBytes)
	}
	return unmarshalErrorWithConfig(data, cfg)
}

const (
	detailBitErrorInfo uint16 = 1 << iota
	detailBitBadRequest
	detailBitPreconditionFailure
	detailBitQuotaFailure
	detailBitResourceInfo
	detailBitRetryInfo
	detailBitLocalizedMessage
	detailBitHelp
	detailBitDebugInfo
	detailBitRequestInfo
)

func knownDetailBit(msgName string) (uint16, bool) {
	switch msgName {
	case typeNameErrorInfo:
		return detailBitErrorInfo, true
	case typeNameBadRequest:
		return detailBitBadRequest, true
	case typeNamePreconditionFailure:
		return detailBitPreconditionFailure, true
	case typeNameQuotaFailure:
		return detailBitQuotaFailure, true
	case typeNameResourceInfo:
		return detailBitResourceInfo, true
	case typeNameRetryInfo:
		return detailBitRetryInfo, true
	case typeNameLocalizedMessage:
		return detailBitLocalizedMessage, true
	case typeNameHelp:
		return detailBitHelp, true
	case typeNameDebugInfo:
		return detailBitDebugInfo, true
	case typeNameRequestInfo:
		return detailBitRequestInfo, true
	default:
		return 0, false
	}
}

type fieldTracker struct {
	seen    uint16
	unknown map[string]struct{}
}

func (t *fieldTracker) mark(bit uint16, name string) error {
	if t.seen&bit != 0 {
		return fmt.Errorf("%w: duplicate JSON key %q", ErrInvalidStatus, name)
	}
	t.seen |= bit
	return nil
}

func (t *fieldTracker) markUnknown(key string) error {
	if t.unknown == nil {
		t.unknown = make(map[string]struct{}, 2)
	}
	if _, dup := t.unknown[key]; dup {
		return fmt.Errorf("%w: duplicate JSON key %q", ErrInvalidStatus, key)
	}
	t.unknown[key] = struct{}{}
	return nil
}

type detailTypeTracker struct {
	known   uint16
	unknown map[string]struct{}
}

func (t *detailTypeTracker) mark(msgName string) error {
	if bit, ok := knownDetailBit(msgName); ok {
		if t.known&bit != 0 {
			return fmt.Errorf("%w: %s", ErrDuplicateDetail, msgName)
		}
		t.known |= bit
		return nil
	}
	if t.unknown == nil {
		t.unknown = make(map[string]struct{}, 2)
	}
	if _, dup := t.unknown[msgName]; dup {
		return fmt.Errorf("%w: %s", ErrDuplicateDetail, msgName)
	}
	t.unknown[msgName] = struct{}{}
	return nil
}

type decodedErrorStatus struct {
	code         int
	hasCode      bool
	message      string
	status       string
	hasStatus    bool
	errInfo      aipstatus.ErrorInfo
	hasErrorInfo bool
	details      []aipstatus.Detail
}

func unmarshalErrorWithConfig(data []byte, cfg errorDecodeConfig) (*aipstatus.Error, error) {
	if !utf8.Valid(data) {
		return nil, fmt.Errorf("%w: error body must be valid UTF-8", ErrInvalidUTF8)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	if err := expectOpenObject(dec); err != nil {
		return nil, err
	}

	var seen fieldTracker
	var parsed decodedErrorStatus
	var hasError bool

	for dec.More() {
		key, err := readObjectKey(dec)
		if err != nil {
			return nil, err
		}
		if key == "error" {
			if err := seen.mark(1<<0, key); err != nil {
				return nil, err
			}
			errVal, ok, err := decodeErrorStatus(dec, cfg)
			if err != nil {
				return nil, err
			}
			parsed = errVal
			hasError = ok
			continue
		}
		if err := seen.markUnknown(key); err != nil {
			return nil, err
		}
		if err := skipJSONValue(dec); err != nil {
			return nil, err
		}
	}

	if err := expectCloseDelim(dec, '}'); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: unexpected trailing JSON data", ErrInvalidStatus)
	}
	if !hasError {
		return nil, fmt.Errorf("%w: missing error object", ErrInvalidStatus)
	}
	return buildDecodedStatus(parsed, cfg)
}

func buildDecodedStatus(parsed decodedErrorStatus, cfg errorDecodeConfig) (*aipstatus.Error, error) {
	if !parsed.hasStatus {
		return nil, fmt.Errorf("%w: missing status field", ErrInvalidStatus)
	}
	code, ok := aipstatus.ParseCode(parsed.status)
	if !ok || !code.IsError() {
		return nil, fmt.Errorf("%w: invalid status %q", ErrInvalidStatus, parsed.status)
	}
	if !parsed.hasCode {
		return nil, fmt.Errorf("%w: missing code field", ErrInvalidStatus)
	}
	if parsed.code != code.HTTPStatus() {
		return nil, fmt.Errorf("%w: HTTP code %d does not match status %s (%d)", ErrInvalidStatus, parsed.code, code, code.HTTPStatus())
	}
	if !parsed.hasErrorInfo {
		return nil, fmt.Errorf("%w: status must include google.rpc.ErrorInfo", ErrMissingErrorInfo)
	}

	switch {
	case cfg.hasStatusOpts && len(parsed.details) > 0:
		return aipstatus.New(code, parsed.message, parsed.errInfo, cfg.statusOpts, aipstatus.Options{Details: parsed.details})
	case cfg.hasStatusOpts:
		return aipstatus.New(code, parsed.message, parsed.errInfo, cfg.statusOpts)
	case len(parsed.details) > 0:
		return aipstatus.New(code, parsed.message, parsed.errInfo, aipstatus.Options{Details: parsed.details})
	default:
		return aipstatus.New(code, parsed.message, parsed.errInfo)
	}
}

func decodeErrorStatus(dec *json.Decoder, cfg errorDecodeConfig) (decodedErrorStatus, bool, error) {
	tok, err := dec.Token()
	if err != nil {
		return decodedErrorStatus{}, false, fmt.Errorf("%w: invalid error object: %w", ErrInvalidStatus, err)
	}
	if tok == nil {
		return decodedErrorStatus{}, false, nil
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return decodedErrorStatus{}, false, fmt.Errorf("%w: invalid error object: expected JSON object", ErrInvalidStatus)
	}

	var out decodedErrorStatus
	var seen fieldTracker

	for dec.More() {
		key, err := readObjectKey(dec)
		if err != nil {
			return decodedErrorStatus{}, false, fmt.Errorf("%w: invalid error object: %w", ErrInvalidStatus, err)
		}
		if err := decodeErrorStatusField(dec, key, &seen, &out, cfg); err != nil {
			return decodedErrorStatus{}, false, err
		}
	}

	if err := expectCloseDelim(dec, '}'); err != nil {
		return decodedErrorStatus{}, false, fmt.Errorf("%w: invalid error object: %w", ErrInvalidStatus, err)
	}
	return out, true, nil
}

func decodeErrorStatusField(dec *json.Decoder, key string, seen *fieldTracker, out *decodedErrorStatus, cfg errorDecodeConfig) error {
	switch key {
	case "code":
		if err := seen.mark(1<<0, key); err != nil {
			return err
		}
		n, ok, err := readOptionalInt32(dec, key)
		if err != nil {
			return fmt.Errorf("%w: invalid code field: %w", ErrInvalidStatus, err)
		}
		out.code = n
		out.hasCode = ok
		return nil
	case "message":
		if err := seen.mark(1<<1, key); err != nil {
			return err
		}
		s, _, err := readOptionalString(dec, key)
		if err != nil {
			return err
		}
		out.message = s
		return nil
	case "status":
		if err := seen.mark(1<<2, key); err != nil {
			return err
		}
		s, ok, err := readOptionalString(dec, key)
		if err != nil {
			return err
		}
		out.status = s
		out.hasStatus = ok
		return nil
	case "details":
		if err := seen.mark(1<<3, key); err != nil {
			return err
		}
		errInfo, hasInfo, details, err := decodeDetailsArray(dec, cfg)
		if err != nil {
			return err
		}
		out.errInfo = errInfo
		out.hasErrorInfo = hasInfo
		out.details = details
		return nil
	default:
		if err := seen.markUnknown(key); err != nil {
			return err
		}
		return skipJSONValue(dec)
	}
}

func decodeDetailsArray(dec *json.Decoder, cfg errorDecodeConfig) (aipstatus.ErrorInfo, bool, []aipstatus.Detail, error) {
	tok, err := dec.Token()
	if err != nil {
		return aipstatus.ErrorInfo{}, false, nil, fmt.Errorf("%w: invalid details array: %w", ErrInvalidStatus, err)
	}
	if tok == nil {
		return aipstatus.ErrorInfo{}, false, nil, nil
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '[' {
		return aipstatus.ErrorInfo{}, false, nil, fmt.Errorf("%w: invalid details array: expected JSON array", ErrInvalidStatus)
	}

	var seen detailTypeTracker
	var errInfo aipstatus.ErrorInfo
	var hasErrorInfo bool
	var details []aipstatus.Detail

	for i := 0; dec.More(); i++ {
		d, known, err := decodeOneDetail(dec, i, &seen, cfg)
		if err != nil {
			return aipstatus.ErrorInfo{}, false, nil, err
		}
		if !known {
			continue
		}
		if ei, isInfo := d.(aipstatus.ErrorInfo); isInfo {
			errInfo = ei
			hasErrorInfo = true
			continue
		}
		details = append(details, d)
	}

	if err := expectCloseDelim(dec, ']'); err != nil {
		return aipstatus.ErrorInfo{}, false, nil, fmt.Errorf("%w: invalid details array: %w", ErrInvalidStatus, err)
	}
	return errInfo, hasErrorInfo, details, nil
}

func decodeOneDetail(dec *json.Decoder, index int, seen *detailTypeTracker, cfg errorDecodeConfig) (aipstatus.Detail, bool, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, false, fmt.Errorf("%w: detail at index %d: %w", ErrInvalidStatus, index, err)
	}
	if tok == nil {
		return nil, false, fmt.Errorf("%w: detail at index %d must not be null", ErrInvalidStatus, index)
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return nil, false, fmt.Errorf("%w: detail at index %d: expected JSON object", ErrInvalidStatus, index)
	}
	if !dec.More() {
		if err := expectCloseDelim(dec, '}'); err != nil {
			return nil, false, fmt.Errorf("%w: detail at index %d: %w", ErrInvalidStatus, index, err)
		}
		return nil, false, fmt.Errorf("%w: detail at index %d must have a non-empty @type", ErrInvalidStatus, index)
	}
	firstKey, err := readObjectKey(dec)
	if err != nil {
		return nil, false, fmt.Errorf("%w: detail at index %d: %w", ErrInvalidStatus, index, err)
	}
	if firstKey != "@type" {
		return decodeOutOfOrderDetail(dec, firstKey, index, seen, cfg)
	}

	typeURL, hasType, err := readOptionalString(dec, "@type")
	if err != nil {
		return nil, false, fmt.Errorf("%w: detail at index %d @type: %w", ErrInvalidStatus, index, err)
	}
	if !hasType || typeURL == "" {
		return nil, false, fmt.Errorf("%w: detail at index %d must have a non-empty @type", ErrInvalidStatus, index)
	}
	msgName, err := validateDetailTypeURL(typeURL, index, seen)
	if err != nil {
		return nil, false, err
	}
	if _, known := knownDetailBit(msgName); !known {
		if !cfg.ignoreUnknownDetails {
			return nil, false, fmt.Errorf("%w: %s", ErrUnsupportedDetail, typeURL)
		}
		if err := skipUnknownDetailObject(dec); err != nil {
			return nil, false, fmt.Errorf("%w: detail at index %d: %w", ErrInvalidStatus, index, err)
		}
		return nil, false, nil
	}

	d, err := decodeKnownDetailFields(dec, msgName)
	if err != nil {
		return nil, false, err
	}
	return d, true, nil
}

type rawDetailField struct {
	key string
	val json.RawMessage
}

func decodeOutOfOrderDetail(dec *json.Decoder, firstKey string, index int, seen *detailTypeTracker, cfg errorDecodeConfig) (aipstatus.Detail, bool, error) {
	var firstVal json.RawMessage
	if err := dec.Decode(&firstVal); err != nil {
		return nil, false, fmt.Errorf("%w: detail at index %d: %w", ErrInvalidStatus, index, err)
	}
	seenKeys := map[string]struct{}{firstKey: {}}
	fields := []rawDetailField{{key: firstKey, val: firstVal}}
	var rawType json.RawMessage
	var hasType bool

	for dec.More() {
		key, err := readObjectKey(dec)
		if err != nil {
			return nil, false, fmt.Errorf("%w: detail at index %d: %w", ErrInvalidStatus, index, err)
		}
		if _, dup := seenKeys[key]; dup {
			return nil, false, fmt.Errorf("%w: detail at index %d: duplicate JSON key %q", ErrInvalidStatus, index, key)
		}
		seenKeys[key] = struct{}{}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return nil, false, fmt.Errorf("%w: detail at index %d: %w", ErrInvalidStatus, index, err)
		}
		if key == "@type" {
			rawType = val
			hasType = true
			continue
		}
		fields = append(fields, rawDetailField{key: key, val: val})
	}
	if err := expectCloseDelim(dec, '}'); err != nil {
		return nil, false, fmt.Errorf("%w: detail at index %d: %w", ErrInvalidStatus, index, err)
	}

	if !hasType || bytes.Equal(bytes.TrimSpace(rawType), []byte("null")) {
		return nil, false, fmt.Errorf("%w: detail at index %d must have a non-empty @type", ErrInvalidStatus, index)
	}
	typeURL, err := parseStrictJSONString(rawType)
	if err != nil {
		return nil, false, fmt.Errorf("%w: detail at index %d @type: %w", ErrInvalidStatus, index, err)
	}
	msgName, err := validateDetailTypeURL(typeURL, index, seen)
	if err != nil {
		return nil, false, err
	}
	if _, known := knownDetailBit(msgName); !known {
		if cfg.ignoreUnknownDetails {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("%w: %s", ErrUnsupportedDetail, typeURL)
	}

	return replayKnownDetailFields(fields, msgName, index)
}

func replayKnownDetailFields(fields []rawDetailField, msgName string, index int) (aipstatus.Detail, bool, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, f := range fields {
		if i > 0 {
			buf.WriteByte(',')
		}
		keyBytes, err := json.Marshal(f.key)
		if err != nil {
			return nil, false, fmt.Errorf("%w: detail at index %d: %w", ErrInvalidStatus, index, err)
		}
		buf.Write(keyBytes)
		buf.WriteByte(':')
		buf.Write(f.val)
	}
	buf.WriteByte('}')

	subDec := json.NewDecoder(&buf)
	subDec.UseNumber()
	if err := expectOpenObject(subDec); err != nil {
		return nil, false, err
	}
	d, err := decodeKnownDetailFields(subDec, msgName)
	if err != nil {
		return nil, false, err
	}
	return d, true, nil
}

func validateDetailTypeURL(typeURL string, index int, seen *detailTypeTracker) (string, error) {
	if typeURL == "" {
		return "", fmt.Errorf("%w: detail at index %d must have a non-empty @type", ErrInvalidStatus, index)
	}
	msgName, ok := extractTypeURLMessageName(typeURL)
	if !ok {
		return "", fmt.Errorf("%w: detail at index %d has invalid @type %q", ErrInvalidStatus, index, typeURL)
	}
	if err := seen.mark(msgName); err != nil {
		return "", err
	}
	return msgName, nil
}

func skipUnknownDetailObject(dec *json.Decoder) error {
	var seen fieldTracker
	for dec.More() {
		key, err := readObjectKey(dec)
		if err != nil {
			return err
		}
		if key == "@type" {
			return fmt.Errorf("%w: duplicate JSON key %q", ErrInvalidStatus, key)
		}
		if err := seen.markUnknown(key); err != nil {
			return err
		}
		if err := skipJSONValue(dec); err != nil {
			return err
		}
	}
	return expectCloseDelim(dec, '}')
}

func decodeKnownDetailFields(dec *json.Decoder, msgName string) (aipstatus.Detail, error) {
	switch msgName {
	case typeNameErrorInfo:
		return decodeErrorInfoFields(dec)
	case typeNameBadRequest:
		return decodeBadRequestFields(dec)
	case typeNamePreconditionFailure:
		return decodePreconditionFailureFields(dec)
	case typeNameQuotaFailure:
		return decodeQuotaFailureFields(dec)
	case typeNameResourceInfo:
		return decodeResourceInfoFields(dec)
	case typeNameRetryInfo:
		return decodeRetryInfoFields(dec)
	case typeNameLocalizedMessage:
		return decodeLocalizedMessageFields(dec, 1<<0)
	case typeNameHelp:
		return decodeHelpFields(dec)
	case typeNameDebugInfo:
		return decodeDebugInfoFields(dec)
	case typeNameRequestInfo:
		return decodeRequestInfoFields(dec)
	default:
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedDetail, msgName)
	}
}

func decodeErrorInfoFields(dec *json.Decoder) (aipstatus.ErrorInfo, error) {
	var out aipstatus.ErrorInfo
	seen := fieldTracker{seen: 1 << 0}
	for dec.More() {
		key, err := readObjectKey(dec)
		if err != nil {
			return aipstatus.ErrorInfo{}, err
		}
		if err := decodeErrorInfoField(dec, key, &seen, &out); err != nil {
			return aipstatus.ErrorInfo{}, err
		}
	}
	if err := expectCloseDelim(dec, '}'); err != nil {
		return aipstatus.ErrorInfo{}, err
	}
	return out, nil
}

func decodeErrorInfoField(dec *json.Decoder, key string, seen *fieldTracker, out *aipstatus.ErrorInfo) error {
	var err error
	switch key {
	case "@type":
		return seen.mark(1<<0, key)
	case "reason":
		if err = seen.mark(1<<1, key); err != nil {
			return err
		}
		out.Reason, _, err = readOptionalString(dec, key)
		return err
	case "domain":
		if err = seen.mark(1<<2, key); err != nil {
			return err
		}
		out.Domain, _, err = readOptionalString(dec, key)
		return err
	case "metadata":
		if err = seen.mark(1<<3, key); err != nil {
			return err
		}
		return readOptionalStringMap(dec, key, &out.Metadata)
	default:
		if err = seen.markUnknown(key); err != nil {
			return err
		}
		return skipJSONValue(dec)
	}
}

func decodeBadRequestFields(dec *json.Decoder) (aipstatus.BadRequest, error) {
	var out aipstatus.BadRequest
	seen := fieldTracker{seen: 1 << 0}
	for dec.More() {
		key, err := readObjectKey(dec)
		if err != nil {
			return aipstatus.BadRequest{}, err
		}
		switch key {
		case "@type":
			return aipstatus.BadRequest{}, seen.mark(1<<0, key)
		case "fieldViolations", "field_violations":
			if err := seen.mark(1<<1, key); err != nil {
				return aipstatus.BadRequest{}, err
			}
			if out.FieldViolations, err = decodeFieldViolationsArray(dec); err != nil {
				return aipstatus.BadRequest{}, err
			}
		default:
			if err := seen.markUnknown(key); err != nil {
				return aipstatus.BadRequest{}, err
			}
			if err := skipJSONValue(dec); err != nil {
				return aipstatus.BadRequest{}, err
			}
		}
	}
	if err := expectCloseDelim(dec, '}'); err != nil {
		return aipstatus.BadRequest{}, err
	}
	return out, nil
}

func decodeFieldViolationsArray(dec *json.Decoder) ([]aipstatus.FieldViolation, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("%w: invalid fieldViolations: %w", ErrInvalidStatus, err)
	}
	if tok == nil {
		return nil, nil
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '[' {
		return nil, fmt.Errorf("%w: invalid fieldViolations: expected JSON array", ErrInvalidStatus)
	}
	violations := []aipstatus.FieldViolation{}
	for i := 0; dec.More(); i++ {
		fv, err := decodeFieldViolation(dec, i)
		if err != nil {
			return nil, err
		}
		violations = append(violations, fv)
	}
	if err := expectCloseDelim(dec, ']'); err != nil {
		return nil, fmt.Errorf("%w: invalid fieldViolations: %w", ErrInvalidStatus, err)
	}
	return violations, nil
}

func decodeFieldViolation(dec *json.Decoder, index int) (aipstatus.FieldViolation, error) {
	if err := expectOpenObject(dec); err != nil {
		return aipstatus.FieldViolation{}, fmt.Errorf("%w: field violation %d: %w", ErrInvalidStatus, index, err)
	}
	var out aipstatus.FieldViolation
	var seen fieldTracker
	for dec.More() {
		key, err := readObjectKey(dec)
		if err != nil {
			return aipstatus.FieldViolation{}, fmt.Errorf("%w: field violation %d: %w", ErrInvalidStatus, index, err)
		}
		if err := decodeFieldViolationField(dec, key, &seen, &out); err != nil {
			return aipstatus.FieldViolation{}, err
		}
	}
	if err := expectCloseDelim(dec, '}'); err != nil {
		return aipstatus.FieldViolation{}, fmt.Errorf("%w: field violation %d: %w", ErrInvalidStatus, index, err)
	}
	return out, nil
}

func decodeFieldViolationField(dec *json.Decoder, key string, seen *fieldTracker, out *aipstatus.FieldViolation) error {
	var err error
	switch key {
	case "field":
		if err = seen.mark(1<<0, key); err != nil {
			return err
		}
		out.Field, _, err = readOptionalString(dec, key)
		return err
	case "description":
		if err = seen.mark(1<<1, key); err != nil {
			return err
		}
		out.Description, _, err = readOptionalString(dec, key)
		return err
	case "reason":
		if err = seen.mark(1<<2, key); err != nil {
			return err
		}
		out.Reason, _, err = readOptionalString(dec, key)
		return err
	case "localizedMessage", "localized_message":
		if err = seen.mark(1<<3, key); err != nil {
			return err
		}
		lm, ok, lmErr := readOptionalLocalizedMessage(dec)
		if lmErr != nil {
			return lmErr
		}
		if ok {
			out.LocalizedMessage = &lm
		}
		return nil
	default:
		if err = seen.markUnknown(key); err != nil {
			return err
		}
		return skipJSONValue(dec)
	}
}

func readOptionalLocalizedMessage(dec *json.Decoder) (aipstatus.LocalizedMessage, bool, error) {
	tok, err := dec.Token()
	if err != nil {
		return aipstatus.LocalizedMessage{}, false, fmt.Errorf("%w: invalid localizedMessage: %w", ErrInvalidStatus, err)
	}
	if tok == nil {
		return aipstatus.LocalizedMessage{}, false, nil
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return aipstatus.LocalizedMessage{}, false, fmt.Errorf("%w: invalid localizedMessage: expected JSON object", ErrInvalidStatus)
	}
	lm, err := decodeLocalizedMessageFields(dec, 0)
	if err != nil {
		return aipstatus.LocalizedMessage{}, false, err
	}
	return lm, true, nil
}

func decodePreconditionFailureFields(dec *json.Decoder) (aipstatus.PreconditionFailure, error) {
	var out aipstatus.PreconditionFailure
	seen := fieldTracker{seen: 1 << 0}
	for dec.More() {
		key, err := readObjectKey(dec)
		if err != nil {
			return aipstatus.PreconditionFailure{}, err
		}
		switch key {
		case "@type":
			return aipstatus.PreconditionFailure{}, seen.mark(1<<0, key)
		case "violations":
			if err := seen.mark(1<<1, key); err != nil {
				return aipstatus.PreconditionFailure{}, err
			}
			if out.Violations, err = decodePreconditionViolationsArray(dec); err != nil {
				return aipstatus.PreconditionFailure{}, err
			}
		default:
			if err := seen.markUnknown(key); err != nil {
				return aipstatus.PreconditionFailure{}, err
			}
			if err := skipJSONValue(dec); err != nil {
				return aipstatus.PreconditionFailure{}, err
			}
		}
	}
	if err := expectCloseDelim(dec, '}'); err != nil {
		return aipstatus.PreconditionFailure{}, err
	}
	return out, nil
}

func decodePreconditionViolationsArray(dec *json.Decoder) ([]aipstatus.PreconditionViolation, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("%w: invalid violations: %w", ErrInvalidStatus, err)
	}
	if tok == nil {
		return nil, nil
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '[' {
		return nil, fmt.Errorf("%w: invalid violations: expected JSON array", ErrInvalidStatus)
	}
	violations := []aipstatus.PreconditionViolation{}
	for i := 0; dec.More(); i++ {
		pv, err := decodePreconditionViolation(dec, i)
		if err != nil {
			return nil, err
		}
		violations = append(violations, pv)
	}
	if err := expectCloseDelim(dec, ']'); err != nil {
		return nil, fmt.Errorf("%w: invalid violations: %w", ErrInvalidStatus, err)
	}
	return violations, nil
}

func decodePreconditionViolation(dec *json.Decoder, index int) (aipstatus.PreconditionViolation, error) {
	if err := expectOpenObject(dec); err != nil {
		return aipstatus.PreconditionViolation{}, fmt.Errorf("%w: precondition violation %d: %w", ErrInvalidStatus, index, err)
	}
	var out aipstatus.PreconditionViolation
	var seen fieldTracker
	for dec.More() {
		key, err := readObjectKey(dec)
		if err != nil {
			return aipstatus.PreconditionViolation{}, fmt.Errorf("%w: precondition violation %d: %w", ErrInvalidStatus, index, err)
		}
		if err := decodePreconditionViolationField(dec, key, &seen, &out); err != nil {
			return aipstatus.PreconditionViolation{}, err
		}
	}
	if err := expectCloseDelim(dec, '}'); err != nil {
		return aipstatus.PreconditionViolation{}, fmt.Errorf("%w: precondition violation %d: %w", ErrInvalidStatus, index, err)
	}
	return out, nil
}

func decodePreconditionViolationField(dec *json.Decoder, key string, seen *fieldTracker, out *aipstatus.PreconditionViolation) error {
	var err error
	switch key {
	case "type":
		if err = seen.mark(1<<0, key); err != nil {
			return err
		}
		out.Type, _, err = readOptionalString(dec, key)
		return err
	case "subject":
		if err = seen.mark(1<<1, key); err != nil {
			return err
		}
		out.Subject, _, err = readOptionalString(dec, key)
		return err
	case "description":
		if err = seen.mark(1<<2, key); err != nil {
			return err
		}
		out.Description, _, err = readOptionalString(dec, key)
		return err
	default:
		if err = seen.markUnknown(key); err != nil {
			return err
		}
		return skipJSONValue(dec)
	}
}

func decodeQuotaFailureFields(dec *json.Decoder) (aipstatus.QuotaFailure, error) {
	var out aipstatus.QuotaFailure
	seen := fieldTracker{seen: 1 << 0}
	for dec.More() {
		key, err := readObjectKey(dec)
		if err != nil {
			return aipstatus.QuotaFailure{}, err
		}
		switch key {
		case "@type":
			return aipstatus.QuotaFailure{}, seen.mark(1<<0, key)
		case "violations":
			if err := seen.mark(1<<1, key); err != nil {
				return aipstatus.QuotaFailure{}, err
			}
			if out.Violations, err = decodeQuotaViolationsArray(dec); err != nil {
				return aipstatus.QuotaFailure{}, err
			}
		default:
			if err := seen.markUnknown(key); err != nil {
				return aipstatus.QuotaFailure{}, err
			}
			if err := skipJSONValue(dec); err != nil {
				return aipstatus.QuotaFailure{}, err
			}
		}
	}
	if err := expectCloseDelim(dec, '}'); err != nil {
		return aipstatus.QuotaFailure{}, err
	}
	return out, nil
}

func decodeQuotaViolationsArray(dec *json.Decoder) ([]aipstatus.QuotaViolation, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("%w: invalid quota violations: %w", ErrInvalidStatus, err)
	}
	if tok == nil {
		return nil, nil
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '[' {
		return nil, fmt.Errorf("%w: invalid quota violations: expected JSON array", ErrInvalidStatus)
	}
	violations := []aipstatus.QuotaViolation{}
	for i := 0; dec.More(); i++ {
		qv, err := decodeQuotaViolation(dec, i)
		if err != nil {
			return nil, err
		}
		violations = append(violations, qv)
	}
	if err := expectCloseDelim(dec, ']'); err != nil {
		return nil, fmt.Errorf("%w: invalid quota violations: %w", ErrInvalidStatus, err)
	}
	return violations, nil
}

func decodeQuotaViolation(dec *json.Decoder, index int) (aipstatus.QuotaViolation, error) {
	if err := expectOpenObject(dec); err != nil {
		return aipstatus.QuotaViolation{}, fmt.Errorf("%w: quota violation %d: %w", ErrInvalidStatus, index, err)
	}
	var out aipstatus.QuotaViolation
	var seen fieldTracker
	for dec.More() {
		key, err := readObjectKey(dec)
		if err != nil {
			return aipstatus.QuotaViolation{}, fmt.Errorf("%w: quota violation %d: %w", ErrInvalidStatus, index, err)
		}
		if err := decodeQuotaViolationField(dec, key, &seen, &out); err != nil {
			return aipstatus.QuotaViolation{}, err
		}
	}
	if err := expectCloseDelim(dec, '}'); err != nil {
		return aipstatus.QuotaViolation{}, fmt.Errorf("%w: quota violation %d: %w", ErrInvalidStatus, index, err)
	}
	return out, nil
}

func decodeQuotaViolationField(dec *json.Decoder, key string, seen *fieldTracker, out *aipstatus.QuotaViolation) error {
	var err error
	switch key {
	case "subject":
		if err = seen.mark(1<<0, key); err != nil {
			return err
		}
		out.Subject, _, err = readOptionalString(dec, key)
		return err
	case "description":
		if err = seen.mark(1<<1, key); err != nil {
			return err
		}
		out.Description, _, err = readOptionalString(dec, key)
		return err
	case "apiService", "api_service":
		if err = seen.mark(1<<2, key); err != nil {
			return err
		}
		out.APIService, _, err = readOptionalString(dec, key)
		return err
	case "quotaMetric", "quota_metric":
		if err = seen.mark(1<<3, key); err != nil {
			return err
		}
		out.QuotaMetric, _, err = readOptionalString(dec, key)
		return err
	case "quotaId", "quota_id":
		if err = seen.mark(1<<4, key); err != nil {
			return err
		}
		out.QuotaID, _, err = readOptionalString(dec, key)
		return err
	case "quotaDimensions", "quota_dimensions":
		if err = seen.mark(1<<5, key); err != nil {
			return err
		}
		return readOptionalStringMap(dec, key, &out.QuotaDimensions)
	case "quotaValue", "quota_value":
		if err = seen.mark(1<<6, key); err != nil {
			return err
		}
		n, _, parseErr := readOptionalProtoInt64(dec)
		if parseErr != nil {
			return fmt.Errorf("%w: invalid quotaValue: %w", ErrInvalidStatus, parseErr)
		}
		out.QuotaValue = n
		return nil
	case "futureQuotaValue", "future_quota_value":
		if err = seen.mark(1<<7, key); err != nil {
			return err
		}
		n, ok, parseErr := readOptionalProtoInt64(dec)
		if parseErr != nil {
			return fmt.Errorf("%w: invalid futureQuotaValue: %w", ErrInvalidStatus, parseErr)
		}
		if ok {
			out.FutureQuotaValue = &n
		}
		return nil
	default:
		if err = seen.markUnknown(key); err != nil {
			return err
		}
		return skipJSONValue(dec)
	}
}

func decodeResourceInfoFields(dec *json.Decoder) (aipstatus.ResourceInfo, error) {
	var out aipstatus.ResourceInfo
	seen := fieldTracker{seen: 1 << 0}
	for dec.More() {
		key, err := readObjectKey(dec)
		if err != nil {
			return aipstatus.ResourceInfo{}, err
		}
		if err := decodeResourceInfoField(dec, key, &seen, &out); err != nil {
			return aipstatus.ResourceInfo{}, err
		}
	}
	if err := expectCloseDelim(dec, '}'); err != nil {
		return aipstatus.ResourceInfo{}, err
	}
	return out, nil
}

func decodeResourceInfoField(dec *json.Decoder, key string, seen *fieldTracker, out *aipstatus.ResourceInfo) error {
	var err error
	switch key {
	case "@type":
		return seen.mark(1<<0, key)
	case "resourceType", "resource_type":
		if err = seen.mark(1<<1, key); err != nil {
			return err
		}
		out.ResourceType, _, err = readOptionalString(dec, key)
		return err
	case "resourceName", "resource_name":
		if err = seen.mark(1<<2, key); err != nil {
			return err
		}
		out.ResourceName, _, err = readOptionalString(dec, key)
		return err
	case "owner":
		if err = seen.mark(1<<3, key); err != nil {
			return err
		}
		out.Owner, _, err = readOptionalString(dec, key)
		return err
	case "description":
		if err = seen.mark(1<<4, key); err != nil {
			return err
		}
		out.Description, _, err = readOptionalString(dec, key)
		return err
	default:
		if err = seen.markUnknown(key); err != nil {
			return err
		}
		return skipJSONValue(dec)
	}
}

func decodeRetryInfoFields(dec *json.Decoder) (aipstatus.RetryInfo, error) {
	var out aipstatus.RetryInfo
	seen := fieldTracker{seen: 1 << 0}
	for dec.More() {
		key, err := readObjectKey(dec)
		if err != nil {
			return aipstatus.RetryInfo{}, err
		}
		switch key {
		case "@type":
			return aipstatus.RetryInfo{}, seen.mark(1<<0, key)
		case "retryDelay", "retry_delay":
			if err := seen.mark(1<<1, key); err != nil {
				return aipstatus.RetryInfo{}, err
			}
			delayStr, hasDelay, err := readOptionalString(dec, key)
			if err != nil {
				return aipstatus.RetryInfo{}, err
			}
			if hasDelay {
				d, err := parseProtoDuration(delayStr)
				if err != nil {
					return aipstatus.RetryInfo{}, err
				}
				out.RetryDelay = d
			}
		default:
			if err := seen.markUnknown(key); err != nil {
				return aipstatus.RetryInfo{}, err
			}
			if err := skipJSONValue(dec); err != nil {
				return aipstatus.RetryInfo{}, err
			}
		}
	}
	if err := expectCloseDelim(dec, '}'); err != nil {
		return aipstatus.RetryInfo{}, err
	}
	return out, nil
}

func decodeLocalizedMessageFields(dec *json.Decoder, initialSeen uint16) (aipstatus.LocalizedMessage, error) {
	var out aipstatus.LocalizedMessage
	seen := fieldTracker{seen: initialSeen}
	for dec.More() {
		key, err := readObjectKey(dec)
		if err != nil {
			return aipstatus.LocalizedMessage{}, err
		}
		if err := decodeLocalizedMessageField(dec, key, initialSeen != 0, &seen, &out); err != nil {
			return aipstatus.LocalizedMessage{}, err
		}
	}
	if err := expectCloseDelim(dec, '}'); err != nil {
		return aipstatus.LocalizedMessage{}, err
	}
	return out, nil
}

func decodeLocalizedMessageField(dec *json.Decoder, key string, rejectType bool, seen *fieldTracker, out *aipstatus.LocalizedMessage) error {
	var err error
	switch key {
	case "@type":
		if rejectType {
			return seen.mark(1<<0, key)
		}
		if err = seen.markUnknown(key); err != nil {
			return err
		}
		return skipJSONValue(dec)
	case "locale":
		if err = seen.mark(1<<1, key); err != nil {
			return err
		}
		out.Locale, _, err = readOptionalString(dec, key)
		return err
	case "message":
		if err = seen.mark(1<<2, key); err != nil {
			return err
		}
		out.Message, _, err = readOptionalString(dec, key)
		return err
	default:
		if err = seen.markUnknown(key); err != nil {
			return err
		}
		return skipJSONValue(dec)
	}
}

func decodeHelpFields(dec *json.Decoder) (aipstatus.Help, error) {
	var out aipstatus.Help
	seen := fieldTracker{seen: 1 << 0}
	for dec.More() {
		key, err := readObjectKey(dec)
		if err != nil {
			return aipstatus.Help{}, err
		}
		switch key {
		case "@type":
			return aipstatus.Help{}, seen.mark(1<<0, key)
		case "links":
			if err := seen.mark(1<<1, key); err != nil {
				return aipstatus.Help{}, err
			}
			if out.Links, err = decodeHelpLinksArray(dec); err != nil {
				return aipstatus.Help{}, err
			}
		default:
			if err := seen.markUnknown(key); err != nil {
				return aipstatus.Help{}, err
			}
			if err := skipJSONValue(dec); err != nil {
				return aipstatus.Help{}, err
			}
		}
	}
	if err := expectCloseDelim(dec, '}'); err != nil {
		return aipstatus.Help{}, err
	}
	return out, nil
}

func decodeHelpLinksArray(dec *json.Decoder) ([]aipstatus.HelpLink, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("%w: invalid help links: %w", ErrInvalidStatus, err)
	}
	if tok == nil {
		return nil, nil
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '[' {
		return nil, fmt.Errorf("%w: invalid help links: expected JSON array", ErrInvalidStatus)
	}
	links := []aipstatus.HelpLink{}
	for i := 0; dec.More(); i++ {
		link, err := decodeHelpLink(dec, i)
		if err != nil {
			return nil, err
		}
		links = append(links, link)
	}
	if err := expectCloseDelim(dec, ']'); err != nil {
		return nil, fmt.Errorf("%w: invalid help links: %w", ErrInvalidStatus, err)
	}
	return links, nil
}

func decodeHelpLink(dec *json.Decoder, index int) (aipstatus.HelpLink, error) {
	if err := expectOpenObject(dec); err != nil {
		return aipstatus.HelpLink{}, fmt.Errorf("%w: help link %d: %w", ErrInvalidStatus, index, err)
	}
	var out aipstatus.HelpLink
	var seen fieldTracker
	for dec.More() {
		key, err := readObjectKey(dec)
		if err != nil {
			return aipstatus.HelpLink{}, fmt.Errorf("%w: help link %d: %w", ErrInvalidStatus, index, err)
		}
		switch key {
		case "description":
			if err := seen.mark(1<<0, key); err != nil {
				return aipstatus.HelpLink{}, err
			}
			if out.Description, _, err = readOptionalString(dec, key); err != nil {
				return aipstatus.HelpLink{}, err
			}
		case "url":
			if err := seen.mark(1<<1, key); err != nil {
				return aipstatus.HelpLink{}, err
			}
			if out.URL, _, err = readOptionalString(dec, key); err != nil {
				return aipstatus.HelpLink{}, err
			}
		default:
			if err := seen.markUnknown(key); err != nil {
				return aipstatus.HelpLink{}, err
			}
			if err := skipJSONValue(dec); err != nil {
				return aipstatus.HelpLink{}, err
			}
		}
	}
	if err := expectCloseDelim(dec, '}'); err != nil {
		return aipstatus.HelpLink{}, fmt.Errorf("%w: help link %d: %w", ErrInvalidStatus, index, err)
	}
	return out, nil
}

func decodeDebugInfoFields(dec *json.Decoder) (aipstatus.DebugInfo, error) {
	var out aipstatus.DebugInfo
	seen := fieldTracker{seen: 1 << 0}
	for dec.More() {
		key, err := readObjectKey(dec)
		if err != nil {
			return aipstatus.DebugInfo{}, err
		}
		switch key {
		case "@type":
			return aipstatus.DebugInfo{}, seen.mark(1<<0, key)
		case "stackEntries", "stack_entries":
			if err := seen.mark(1<<1, key); err != nil {
				return aipstatus.DebugInfo{}, err
			}
			if out.StackEntries, err = readOptionalStringArray(dec, "stackEntries"); err != nil {
				return aipstatus.DebugInfo{}, err
			}
		case "detail":
			if err := seen.mark(1<<2, key); err != nil {
				return aipstatus.DebugInfo{}, err
			}
			if out.Detail, _, err = readOptionalString(dec, key); err != nil {
				return aipstatus.DebugInfo{}, err
			}
		default:
			if err := seen.markUnknown(key); err != nil {
				return aipstatus.DebugInfo{}, err
			}
			if err := skipJSONValue(dec); err != nil {
				return aipstatus.DebugInfo{}, err
			}
		}
	}
	if err := expectCloseDelim(dec, '}'); err != nil {
		return aipstatus.DebugInfo{}, err
	}
	return out, nil
}

func decodeRequestInfoFields(dec *json.Decoder) (aipstatus.RequestInfo, error) {
	var out aipstatus.RequestInfo
	seen := fieldTracker{seen: 1 << 0}
	for dec.More() {
		key, err := readObjectKey(dec)
		if err != nil {
			return aipstatus.RequestInfo{}, err
		}
		switch key {
		case "@type":
			return aipstatus.RequestInfo{}, seen.mark(1<<0, key)
		case "requestId", "request_id":
			if err := seen.mark(1<<1, key); err != nil {
				return aipstatus.RequestInfo{}, err
			}
			if out.RequestID, _, err = readOptionalString(dec, key); err != nil {
				return aipstatus.RequestInfo{}, err
			}
		case "servingData", "serving_data":
			if err := seen.mark(1<<2, key); err != nil {
				return aipstatus.RequestInfo{}, err
			}
			if out.ServingData, _, err = readOptionalString(dec, key); err != nil {
				return aipstatus.RequestInfo{}, err
			}
		default:
			if err := seen.markUnknown(key); err != nil {
				return aipstatus.RequestInfo{}, err
			}
			if err := skipJSONValue(dec); err != nil {
				return aipstatus.RequestInfo{}, err
			}
		}
	}
	if err := expectCloseDelim(dec, '}'); err != nil {
		return aipstatus.RequestInfo{}, err
	}
	return out, nil
}

func expectOpenObject(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("%w: invalid JSON: %w", ErrInvalidStatus, err)
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return fmt.Errorf("%w: expected JSON object", ErrInvalidStatus)
	}
	return nil
}

func expectCloseDelim(dec *json.Decoder, want json.Delim) error {
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("%w: unterminated JSON container: %w", ErrInvalidStatus, err)
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != want {
		return fmt.Errorf("%w: expected closing delimiter %q", ErrInvalidStatus, want)
	}
	return nil
}

func readObjectKey(dec *json.Decoder) (string, error) {
	tok, err := dec.Token()
	if err != nil {
		return "", fmt.Errorf("%w: invalid JSON key: %w", ErrInvalidStatus, err)
	}
	key, ok := tok.(string)
	if !ok {
		return "", fmt.Errorf("%w: expected string JSON key", ErrInvalidStatus)
	}
	return key, nil
}

func readOptionalString(dec *json.Decoder, field string) (string, bool, error) {
	tok, err := dec.Token()
	if err != nil {
		return "", false, fmt.Errorf("%w: field %q: %w", ErrInvalidStatus, field, err)
	}
	if tok == nil {
		return "", false, nil
	}
	s, ok := tok.(string)
	if !ok {
		return "", false, fmt.Errorf("%w: field %q must be a string", ErrInvalidStatus, field)
	}
	return s, true, nil
}

func readRequiredString(dec *json.Decoder) (string, error) {
	tok, err := dec.Token()
	if err != nil {
		return "", fmt.Errorf("%w: invalid JSON string: %w", ErrInvalidStatus, err)
	}
	s, ok := tok.(string)
	if !ok {
		return "", fmt.Errorf("%w: expected JSON string", ErrInvalidStatus)
	}
	return s, nil
}

func readOptionalStringArray(dec *json.Decoder, field string) ([]string, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("%w: invalid %s: %w", ErrInvalidStatus, field, err)
	}
	if tok == nil {
		return nil, nil
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '[' {
		return nil, fmt.Errorf("%w: invalid %s: expected JSON array", ErrInvalidStatus, field)
	}
	out := []string{}
	for i := 0; dec.More(); i++ {
		s, err := readRequiredString(dec)
		if err != nil {
			return nil, fmt.Errorf("%w: %s element %d: %w", ErrInvalidStatus, field, i, err)
		}
		out = append(out, s)
	}
	if err := expectCloseDelim(dec, ']'); err != nil {
		return nil, fmt.Errorf("%w: invalid %s: %w", ErrInvalidStatus, field, err)
	}
	return out, nil
}

func readOptionalStringMap(dec *json.Decoder, field string, dst *map[string]string) error {
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("%w: field %q must be an object: %w", ErrInvalidStatus, field, err)
	}
	if tok == nil {
		return nil
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return fmt.Errorf("%w: field %q must be an object", ErrInvalidStatus, field)
	}
	var out map[string]string
	for dec.More() {
		k, err := readObjectKey(dec)
		if err != nil {
			return fmt.Errorf("%w: field %q: %w", ErrInvalidStatus, field, err)
		}
		if out == nil {
			out = make(map[string]string)
		}
		if _, dup := out[k]; dup {
			return fmt.Errorf("%w: duplicate JSON key %q in field %q", ErrInvalidStatus, k, field)
		}
		v, err := readRequiredString(dec)
		if err != nil {
			return fmt.Errorf("%w: field %q value for %q must be a string", ErrInvalidStatus, field, k)
		}
		out[k] = v
	}
	if err := expectCloseDelim(dec, '}'); err != nil {
		return fmt.Errorf("%w: field %q: %w", ErrInvalidStatus, field, err)
	}
	if out == nil {
		out = make(map[string]string)
	}
	*dst = out
	return nil
}

func readOptionalInt32(dec *json.Decoder, field string) (int, bool, error) {
	tok, err := dec.Token()
	if err != nil {
		return 0, false, fmt.Errorf("field %q: %w", field, err)
	}
	if tok == nil {
		return 0, false, nil
	}
	num, ok := tok.(json.Number)
	if !ok {
		return 0, false, fmt.Errorf("expected integer")
	}
	n, err := strconv.ParseInt(string(num), 10, 32)
	if err != nil {
		return 0, false, err
	}
	return int(n), true, nil
}

func readOptionalProtoInt64(dec *json.Decoder) (int64, bool, error) {
	tok, err := dec.Token()
	if err != nil {
		return 0, false, err
	}
	if tok == nil {
		return 0, false, nil
	}
	switch v := tok.(type) {
	case string:
		n, err := strconv.ParseInt(v, 10, 64)
		return n, err == nil, err
	case json.Number:
		n, err := strconv.ParseInt(string(v), 10, 64)
		return n, err == nil, err
	default:
		return 0, false, fmt.Errorf("expected integer or string")
	}
}

func skipJSONValue(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("%w: invalid JSON value: %w", ErrInvalidStatus, err)
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	if delim != '{' && delim != '[' {
		return fmt.Errorf("%w: unexpected JSON delimiter %q", ErrInvalidStatus, delim)
	}
	depth := 1
	for depth > 0 {
		next, err := dec.Token()
		if err != nil {
			return fmt.Errorf("%w: invalid JSON: %w", ErrInvalidStatus, err)
		}
		if d, ok := next.(json.Delim); ok {
			switch d {
			case '{', '[':
				depth++
			case '}', ']':
				depth--
			}
		}
	}
	return nil
}

func parseStrictJSONString(raw json.RawMessage) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) < 2 || trimmed[0] != '"' {
		return "", fmt.Errorf("%w: expected JSON string", ErrInvalidStatus)
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return "", fmt.Errorf("%w: invalid JSON string: %w", ErrInvalidStatus, err)
	}
	return s, nil
}

func parseProtoDuration(s string) (time.Duration, error) {
	if len(s) < 2 || s[len(s)-1] != 's' {
		return 0, fmt.Errorf("%w: invalid duration %q", ErrInvalidStatus, s)
	}
	body := s[:len(s)-1]
	neg := false
	if body[0] == '-' {
		neg = true
		body = body[1:]
	}
	if body == "" || body[0] == '+' {
		return 0, fmt.Errorf("%w: invalid duration %q", ErrInvalidStatus, s)
	}

	secPart, fracPart, hasFrac := strings.Cut(body, ".")
	if secPart == "" || !isAllASCIIDigits(secPart) {
		return 0, fmt.Errorf("%w: invalid duration %q", ErrInvalidStatus, s)
	}
	var nanos int64
	if hasFrac {
		if fracPart == "" || len(fracPart) > 9 || !isAllASCIIDigits(fracPart) {
			return 0, fmt.Errorf("%w: invalid duration %q", ErrInvalidStatus, s)
		}
		val, err := strconv.ParseInt(fracPart, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("%w: invalid duration %q", ErrInvalidStatus, s)
		}
		for range 9 - len(fracPart) {
			val *= 10
		}
		nanos = val
	}

	secs, err := strconv.ParseInt(secPart, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: duration %q overflows time.Duration", ErrInvalidStatus, s)
	}
	if neg {
		if secs > 0 || nanos > 0 {
			return 0, fmt.Errorf("%w: retry delay must not be negative", ErrInvalidStatus)
		}
		return 0, nil
	}
	if secs > maxDurationSecs || (secs == maxDurationSecs && nanos > maxDurationNanos) {
		return 0, fmt.Errorf("%w: duration %q overflows time.Duration", ErrInvalidStatus, s)
	}
	return time.Duration(secs)*time.Second + time.Duration(nanos), nil
}

func extractTypeURLMessageName(typeURL string) (string, bool) {
	if typeURL == "" {
		return "", false
	}
	for i := range len(typeURL) {
		if typeURL[i] <= 0x20 || typeURL[i] == 0x7f {
			return "", false
		}
	}
	slash := strings.LastIndexByte(typeURL, '/')
	if slash <= 0 || slash == len(typeURL)-1 {
		return "", false
	}
	msgName := typeURL[slash+1:]
	if !isValidProtoTypeName(msgName) {
		return "", false
	}
	return msgName, true
}

func isValidProtoTypeName(name string) bool {
	if name == "" {
		return false
	}
	rem := name
	for {
		seg, after, hasMore := strings.Cut(rem, ".")
		if !isValidProtoIdent(seg) {
			return false
		}
		if !hasMore {
			return true
		}
		rem = after
	}
}

func isValidProtoIdent(s string) bool {
	if s == "" {
		return false
	}
	if !isASCIIAlpha(s[0]) && s[0] != '_' {
		return false
	}
	for i := 1; i < len(s); i++ {
		if !isASCIIAlpha(s[i]) && !isASCIIDigit(s[i]) && s[i] != '_' {
			return false
		}
	}
	return true
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func isAllASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if !isASCIIDigit(s[i]) {
			return false
		}
	}
	return true
}
