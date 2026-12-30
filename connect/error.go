package aipconnect

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"
	statuspb "google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/protobuf/types/known/anypb"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	aipproto "github.com/AndreiCocan/golang-aip/proto"
)

const (
	// DefaultErrorDomain is the default [aipstatus.ErrorInfo] domain attached to structured errors produced by this package.
	DefaultErrorDomain = "github.com/AndreiCocan/golang-aip/connect"

	// HeaderFieldMask is the default header name used for side-channel partial-response field masks.
	HeaderFieldMask = "X-Goog-FieldMask"
	// HeaderAcceptLanguage is the canonical Accept-Language header name.
	HeaderAcceptLanguage = "Accept-Language"

	// DefaultMaxFieldMaskLength is the default maximum byte length accepted for an extracted side-channel field mask.
	DefaultMaxFieldMaskLength = 8192

	// ReasonInvalidUTF8 is the [aipstatus.ErrorInfo] reason used when header input contains invalid UTF-8 bytes.
	ReasonInvalidUTF8 = "INVALID_UTF8"
	// ReasonFieldMaskTooLong is the [aipstatus.ErrorInfo] reason used when a field mask exceeds the maximum byte length.
	ReasonFieldMaskTooLong = "FIELD_MASK_TOO_LONG"
	// ReasonInternal is the [aipstatus.ErrorInfo] reason used for fallback internal server errors.
	ReasonInternal = "INTERNAL_ERROR"
	// ReasonCancelled is the [aipstatus.ErrorInfo] reason used for fallback cancelled request errors.
	ReasonCancelled = "REQUEST_CANCELLED"
	// ReasonDeadlineExceeded is the [aipstatus.ErrorInfo] reason used for fallback deadline-exceeded errors.
	ReasonDeadlineExceeded = "DEADLINE_EXCEEDED"

	typeNameDebugInfo = "google.rpc.DebugInfo"
)

var (
	// ErrInvalidOption reports that a configuration option or required argument is invalid or nil.
	ErrInvalidOption = errors.New("aipconnect: invalid option")
	// ErrInvalidStatus reports that an error, Connect error code, or detail payload is nil, malformed, or out of range.
	ErrInvalidStatus = errors.New("aipconnect: invalid status")
	// ErrMissingErrorInfo reports that a [*connect.Error] does not contain a google.rpc.ErrorInfo detail.
	ErrMissingErrorInfo = errors.New("aipconnect: missing error info")
	// ErrUnsupportedDetail reports that a detail payload is not one of the ten standard google.rpc error detail types.
	ErrUnsupportedDetail = errors.New("aipconnect: unsupported detail")
	// ErrDuplicateDetail reports that a [*connect.Error] contains more than one detail of the same message type.
	ErrDuplicateDetail = errors.New("aipconnect: duplicate detail")
	// ErrInvalidUTF8 reports that header input contains invalid UTF-8 bytes.
	ErrInvalidUTF8 = errors.New("aipconnect: invalid UTF-8")
	// ErrFieldMaskTooLong reports that an extracted field mask exceeds the configured maximum byte length.
	ErrFieldMaskTooLong = errors.New("aipconnect: field mask exceeds maximum length")
)

// ErrorOptions configures [ToError] and [InterceptorConfig.Errors].
// The zero value uses [DefaultErrorDomain] for fallback errors, preserves
// locally authored [*connect.Error] values, blocks remote [*connect.Error]
// pass-through, preserves [aipstatus.DebugInfo], and maps unknown errors safely
// without exposing raw error text.
type ErrorOptions struct {
	// ErrorDomain overrides [DefaultErrorDomain] for fallback cancelled,
	// deadline-exceeded, and internal errors. When non-empty, it must consist of
	// printable non-whitespace ASCII characters (0x21..0x7E).
	ErrorDomain string
	// DefaultErrorDomain rewrites default golang-aip library error domains to
	// this value via [aipstatus.RewriteDefaultDomain], leaving explicit caller
	// domains and preserved local [*connect.Error] values unchanged. It also sets
	// the fallback error domain when ErrorDomain is empty. When non-empty, it must
	// consist of printable non-whitespace ASCII characters (0x21..0x7E).
	DefaultErrorDomain string
	// StripDebugInfo omits any [aipstatus.DebugInfo] or google.rpc.DebugInfo detail
	// from converted or preserved errors.
	StripDebugInfo bool
	// FallbackMapper maps errors that do not carry an outer initialized
	// [*aipstatus.Error] and are not preserved local [*connect.Error] values.
	// If nil or if it returns nil or an uninitialized error, safe default mapping applies.
	FallbackMapper func(error) *aipstatus.Error
	// DisablePreserveConnectError disables preserving locally authored [*connect.Error]
	// values, routing them through FallbackMapper or safe default mapping instead.
	DisablePreserveConnectError bool
}

// DecodeErrorOptions configures [FromError].
// The zero value rejects unrecognized detail types and applies default
// [aipstatus.New] validation rules.
type DecodeErrorOptions struct {
	// IgnoreUnknownDetails skips unrecognized detail message types instead of
	// returning [ErrUnsupportedDetail]. Duplicate unknown detail types still fail
	// with [ErrDuplicateDetail].
	IgnoreUnknownDetails bool
	// StatusOptions forwards additional [aipstatus.Options] to [aipstatus.New]
	// when constructing the decoded [*aipstatus.Error].
	StatusOptions aipstatus.Options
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

type toErrorConfig struct {
	errCfg                      errorConfig
	defaultErrorDomain          string
	stripDebugInfo              bool
	fallbackMapper              func(error) *aipstatus.Error
	disablePreserveConnectError bool
}

func (c toErrorConfig) effectiveFallbackDomain() string {
	return cmp.Or(c.errCfg.domain, c.defaultErrorDomain, DefaultErrorDomain)
}

func buildToErrorConfig(opts []ErrorOptions) (toErrorConfig, error) {
	opt, err := singleOption(opts)
	if err != nil {
		return toErrorConfig{}, err
	}
	return buildToErrorConfigFromOption(opt)
}

func buildToErrorConfigFromOption(opt ErrorOptions) (toErrorConfig, error) {
	var cfg toErrorConfig
	if err := applyDomainOption(&cfg.errCfg, opt.ErrorDomain); err != nil {
		return toErrorConfig{}, err
	}
	if err := applyDefaultDomainOption(&cfg.defaultErrorDomain, opt.DefaultErrorDomain); err != nil {
		return toErrorConfig{}, err
	}
	cfg.stripDebugInfo = opt.StripDebugInfo
	cfg.fallbackMapper = opt.FallbackMapper
	cfg.disablePreserveConnectError = opt.DisablePreserveConnectError
	return cfg, nil
}

// ToCode converts a canonical non-OK [aipstatus.Code] to its corresponding
// [connect.Code]. It returns (0, false) for [aipstatus.CodeOK] or values
// outside the defined canonical error range.
func ToCode(c aipstatus.Code) (connect.Code, bool) {
	switch c {
	case aipstatus.CodeCancelled:
		return connect.CodeCanceled, true
	case aipstatus.CodeUnknown:
		return connect.CodeUnknown, true
	case aipstatus.CodeInvalidArgument:
		return connect.CodeInvalidArgument, true
	case aipstatus.CodeDeadlineExceeded:
		return connect.CodeDeadlineExceeded, true
	case aipstatus.CodeNotFound:
		return connect.CodeNotFound, true
	case aipstatus.CodeAlreadyExists:
		return connect.CodeAlreadyExists, true
	case aipstatus.CodePermissionDenied:
		return connect.CodePermissionDenied, true
	case aipstatus.CodeResourceExhausted:
		return connect.CodeResourceExhausted, true
	case aipstatus.CodeFailedPrecondition:
		return connect.CodeFailedPrecondition, true
	case aipstatus.CodeAborted:
		return connect.CodeAborted, true
	case aipstatus.CodeOutOfRange:
		return connect.CodeOutOfRange, true
	case aipstatus.CodeUnimplemented:
		return connect.CodeUnimplemented, true
	case aipstatus.CodeInternal:
		return connect.CodeInternal, true
	case aipstatus.CodeUnavailable:
		return connect.CodeUnavailable, true
	case aipstatus.CodeDataLoss:
		return connect.CodeDataLoss, true
	case aipstatus.CodeUnauthenticated:
		return connect.CodeUnauthenticated, true
	default:
		return 0, false
	}
}

// FromCode converts a canonical [connect.Code] to its corresponding
// [aipstatus.Code]. It returns ([aipstatus.CodeOK], false) for zero or
// out-of-range codes.
func FromCode(c connect.Code) (aipstatus.Code, bool) {
	switch c {
	case connect.CodeCanceled:
		return aipstatus.CodeCancelled, true
	case connect.CodeUnknown:
		return aipstatus.CodeUnknown, true
	case connect.CodeInvalidArgument:
		return aipstatus.CodeInvalidArgument, true
	case connect.CodeDeadlineExceeded:
		return aipstatus.CodeDeadlineExceeded, true
	case connect.CodeNotFound:
		return aipstatus.CodeNotFound, true
	case connect.CodeAlreadyExists:
		return aipstatus.CodeAlreadyExists, true
	case connect.CodePermissionDenied:
		return aipstatus.CodePermissionDenied, true
	case connect.CodeResourceExhausted:
		return aipstatus.CodeResourceExhausted, true
	case connect.CodeFailedPrecondition:
		return aipstatus.CodeFailedPrecondition, true
	case connect.CodeAborted:
		return aipstatus.CodeAborted, true
	case connect.CodeOutOfRange:
		return aipstatus.CodeOutOfRange, true
	case connect.CodeUnimplemented:
		return aipstatus.CodeUnimplemented, true
	case connect.CodeInternal:
		return aipstatus.CodeInternal, true
	case connect.CodeUnavailable:
		return aipstatus.CodeUnavailable, true
	case connect.CodeDataLoss:
		return aipstatus.CodeDataLoss, true
	case connect.CodeUnauthenticated:
		return aipstatus.CodeUnauthenticated, true
	default:
		return aipstatus.CodeOK, false
	}
}

// ToError converts err into a locally authored [*connect.Error] carrying standard
// protobuf error details suitable for Connect, gRPC, gRPC-Web, and Vanguard.
//
// If err contains an outer initialized [*aipstatus.Error], its code, message, and
// standard details are packed into the returned [*connect.Error] with unprefixed
// protobuf full type names (rewriting library-default domains when
// [ErrorOptions.DefaultErrorDomain] is set). Locally authored [*connect.Error]
// values are preserved by default (stripping google.rpc.DebugInfo when
// [ErrorOptions.StripDebugInfo] is true) unless
// [ErrorOptions.DisablePreserveConnectError] is true. Remote [*connect.Error]
// values are never passed through as client-facing errors (even when their local
// cause wraps [context.Canceled] or [context.DeadlineExceeded]), and instead run
// through [ErrorOptions.FallbackMapper] before falling back to a generic internal
// error with err attached as the local cause.
//
// It returns an error wrapping [ErrInvalidOption] if err is nil, any option is
// invalid, or more than one [ErrorOptions] value is supplied.
func ToError(err error, opts ...ErrorOptions) (*connect.Error, error) {
	cfg, cfgErr := buildToErrorConfig(opts)
	if cfgErr != nil {
		return nil, cfgErr
	}
	if err == nil {
		return nil, fmt.Errorf("%w: error must not be nil", ErrInvalidOption)
	}
	return toErrorWithConfig(err, &cfg)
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

func toErrorWithConfig(err error, cfg *toErrorConfig) (*connect.Error, error) {
	if statusErr, ok := findOuterStatusError(err); ok {
		rewritten := applyDefaultErrorDomain(statusErr, cfg.defaultErrorDomain)
		cause := err
		if rewritten != statusErr {
			if any(err) == any(statusErr) {
				cause = rewritten
			} else {
				cause = errors.Join(rewritten, err)
			}
		}
		return statusToConnectError(rewritten, cause, cfg.stripDebugInfo)
	}

	cerr, hasRemote := findOuterConnectError(err)
	if hasRemote {
		return mapFallbackConnectError(err, true, cfg)
	}
	if cerr != nil && !cfg.disablePreserveConnectError {
		return preserveLocalConnectError(cerr, cfg.stripDebugInfo), nil
	}

	return mapFallbackConnectError(err, false, cfg)
}

func mapFallbackConnectError(err error, isRemote bool, cfg *toErrorConfig) (*connect.Error, error) {
	if cerr, ok, convErr := mapWithFallbackMapper(err, cfg); ok || convErr != nil {
		return cerr, convErr
	}

	domain := cfg.effectiveFallbackDomain()
	var statusErr *aipstatus.Error
	switch {
	case !isRemote && errors.Is(err, context.Canceled):
		statusErr = aipstatus.MustNew(
			aipstatus.CodeCancelled,
			"Request was cancelled.",
			aipstatus.ErrorInfo{Reason: ReasonCancelled, Domain: domain},
			aipstatus.Options{Cause: err},
		)
	case !isRemote && errors.Is(err, context.DeadlineExceeded):
		statusErr = aipstatus.MustNew(
			aipstatus.CodeDeadlineExceeded,
			"Request deadline exceeded.",
			aipstatus.ErrorInfo{Reason: ReasonDeadlineExceeded, Domain: domain},
			aipstatus.Options{Cause: err},
		)
	default:
		statusErr = aipstatus.MustNew(
			aipstatus.CodeInternal,
			"Internal server error.",
			aipstatus.ErrorInfo{Reason: ReasonInternal, Domain: domain},
			aipstatus.Options{Cause: err},
		)
	}
	return statusToConnectError(statusErr, statusErr, cfg.stripDebugInfo)
}

func mapWithFallbackMapper(err error, cfg *toErrorConfig) (*connect.Error, bool, error) {
	if cfg.fallbackMapper == nil {
		return nil, false, nil
	}
	mapped := cfg.fallbackMapper(err)
	if mapped == nil || !mapped.Code().IsError() {
		return nil, false, nil
	}
	mapped = applyDefaultErrorDomain(mapped, cfg.defaultErrorDomain)
	cause := error(mapped)
	if mapped.Unwrap() == nil {
		cause = err
	}
	cerr, convErr := statusToConnectError(mapped, cause, cfg.stripDebugInfo)
	if convErr != nil {
		return nil, false, convErr
	}
	return cerr, true, nil
}

func statusToConnectError(statusErr *aipstatus.Error, cause error, stripDebugInfo bool) (*connect.Error, error) {
	code, ok := ToCode(statusErr.Code())
	if !ok {
		return nil, fmt.Errorf("%w: error must be a non-nil initialized status error", ErrInvalidStatus)
	}
	cerr := connect.NewError(code, statusErr.Message())
	for d := range statusErr.Details() {
		if stripDebugInfo {
			if _, isDebug := d.(aipstatus.DebugInfo); isDebug {
				continue
			}
		}
		msg, err := aipproto.ToDetailProto(d)
		if err != nil {
			return nil, wrapProtoError(err)
		}
		detail, err := connectproto.NewErrorDetail(msg)
		if err != nil {
			return nil, fmt.Errorf("%w: pack detail %T: %w", ErrInvalidStatus, d, err)
		}
		cerr = cerr.WithDetail(detail)
	}
	if cause != nil {
		cerr = cerr.WithCause(cause)
	}
	return cerr, nil
}

func preserveLocalConnectError(cerr *connect.Error, stripDebugInfo bool) *connect.Error {
	if !stripDebugInfo {
		return cerr
	}
	details := cerr.Details()
	if !slices.ContainsFunc(details, isDebugInfoDetail) {
		return cerr
	}
	filtered := connect.NewError(cerr.Code(), cerr.Message())
	for _, d := range details {
		if d == nil || isDebugInfoDetail(d) {
			continue
		}
		filtered = filtered.WithDetail(d)
	}
	if cause := cerr.Unwrap(); cause != nil {
		filtered = filtered.WithCause(cause)
	}
	return filtered
}

func isDebugInfoDetail(d *connect.ErrorDetail) bool {
	if d == nil {
		return false
	}
	return d.Type == typeNameDebugInfo || strings.HasSuffix(d.Type, "/"+typeNameDebugInfo)
}

func findOuterStatusError(err error) (*aipstatus.Error, bool) {
	for err != nil {
		if hasNonNilConnectNode(err) {
			return nil, false
		}
		if se, ok := matchStatusNode(err); ok {
			return se, true
		}
		if multi, ok := any(err).(interface{ Unwrap() []error }); ok {
			for _, child := range multi.Unwrap() {
				if se, ok := findOuterStatusError(child); ok {
					return se, true
				}
			}
			return nil, false
		}
		err = errors.Unwrap(err)
	}
	return nil, false
}

func hasNonNilConnectNode(err error) bool {
	ce, ok := matchConnectNode(err)
	return ok && ce != nil
}

func findOuterConnectError(err error) (local *connect.Error, hasRemote bool) {
	for err != nil {
		if ce, ok := matchConnectNode(err); ok {
			if ce != nil {
				if ce.IsRemote() {
					return nil, true
				}
				return ce, false
			}
			return nil, false
		}
		if multi, ok := any(err).(interface{ Unwrap() []error }); ok {
			var firstLocal *connect.Error
			for _, child := range multi.Unwrap() {
				c, remote := findOuterConnectError(child)
				if remote {
					return nil, true
				}
				if c != nil && firstLocal == nil {
					firstLocal = c
				}
			}
			return firstLocal, false
		}
		err = errors.Unwrap(err)
	}
	return nil, false
}

func matchStatusNode(err error) (*aipstatus.Error, bool) {
	if se, ok := any(err).(*aipstatus.Error); ok {
		if se != nil && se.Code().IsError() {
			return se, true
		}
		return nil, false
	}
	if x, ok := any(err).(interface{ As(any) bool }); ok {
		var se *aipstatus.Error
		if x.As(&se) && se != nil && se.Code().IsError() {
			return se, true
		}
	}
	return nil, false
}

func matchConnectNode(err error) (*connect.Error, bool) {
	if ce, ok := any(err).(*connect.Error); ok {
		return ce, true
	}
	if x, ok := any(err).(interface{ As(any) bool }); ok {
		var ce *connect.Error
		if x.As(&ce) {
			return ce, true
		}
	}
	return nil, false
}

// FromError validates and decodes a [*connect.Error] into an immutable
// [*aipstatus.Error].
//
// It returns [ErrInvalidOption] if more than one [DecodeErrorOptions] value is
// supplied. It rejects nil, non-[*connect.Error], typed-nil, out-of-range codes,
// nil or empty detail types, and malformed protobuf payloads ([ErrInvalidStatus]),
// duplicate detail message types including unknown types ([ErrDuplicateDetail]),
// unrecognized detail types unless [DecodeErrorOptions.IgnoreUnknownDetails] is
// true ([ErrUnsupportedDetail]), and errors lacking google.rpc.ErrorInfo
// ([ErrMissingErrorInfo]). Errors originating from protobuf status decoding wrap
// both the matching aipconnect sentinel and the underlying aipproto sentinel.
func FromError(err error, opts ...DecodeErrorOptions) (*aipstatus.Error, error) {
	opt, optErr := singleOption(opts)
	if optErr != nil {
		return nil, optErr
	}
	if err == nil {
		return nil, fmt.Errorf("%w: error must not be nil", ErrInvalidStatus)
	}
	var cerr *connect.Error
	if !errors.As(err, &cerr) || cerr == nil {
		return nil, fmt.Errorf("%w: error must wrap a non-nil *connect.Error", ErrInvalidStatus)
	}

	code, ok := FromCode(cerr.Code())
	if !ok {
		return nil, fmt.Errorf("%w: invalid connect error code %s", ErrInvalidStatus, cerr.Code())
	}

	rawDetails := cerr.Details()
	details := make([]*anypb.Any, len(rawDetails))
	for i, d := range rawDetails {
		if d == nil {
			return nil, fmt.Errorf("%w: detail at index %d must not be nil", ErrInvalidStatus, i)
		}
		if d.Type == "" {
			return nil, fmt.Errorf("%w: detail at index %d must have a non-empty type", ErrInvalidStatus, i)
		}
		details[i] = connectproto.ErrorDetailToAny(d)
	}

	st := &statuspb.Status{
		Code:    int32(code),
		Message: cerr.Message(),
		Details: details,
	}

	var (
		statusErr *aipstatus.Error
		convErr   error
	)
	if !opt.IgnoreUnknownDetails && !hasStatusErrorOptions(opt.StatusOptions) {
		statusErr, convErr = aipproto.FromStatus(st)
	} else {
		statusErr, convErr = aipproto.FromStatus(st, aipproto.StatusOptions{
			IgnoreUnknownDetails: opt.IgnoreUnknownDetails,
			ErrorOptions:         opt.StatusOptions,
		})
	}
	if convErr != nil {
		return nil, wrapProtoError(convErr)
	}
	return statusErr, nil
}

func wrapProtoError(err error) error {
	switch {
	case errors.Is(err, aipproto.ErrInvalidStatus):
		return fmt.Errorf("%w: %w", ErrInvalidStatus, err)
	case errors.Is(err, aipproto.ErrMissingErrorInfo):
		return fmt.Errorf("%w: %w", ErrMissingErrorInfo, err)
	case errors.Is(err, aipproto.ErrUnsupportedDetail):
		return fmt.Errorf("%w: %w", ErrUnsupportedDetail, err)
	case errors.Is(err, aipproto.ErrDuplicateDetail):
		return fmt.Errorf("%w: %w", ErrDuplicateDetail, err)
	default:
		return err
	}
}
