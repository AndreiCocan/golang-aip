package aipgrpc

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	statuspb "google.golang.org/genproto/googleapis/rpc/status"
	grpccodes "google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	aipproto "github.com/AndreiCocan/golang-aip/proto"
)

const (
	// DefaultErrorDomain is the default [aipstatus.ErrorInfo] domain attached to structured errors produced by this package.
	DefaultErrorDomain = "github.com/AndreiCocan/golang-aip/grpc"

	// MetadataKeyFieldMask is the default incoming gRPC metadata key used for side-channel partial-response field masks.
	MetadataKeyFieldMask = "x-goog-fieldmask"
	// MetadataKeyAcceptLanguage is the incoming gRPC metadata key used for client language preferences.
	MetadataKeyAcceptLanguage = "accept-language"

	// DefaultMaxFieldMaskLength is the default maximum byte length accepted for an extracted side-channel field mask.
	DefaultMaxFieldMaskLength = 8192

	// ReasonInvalidUTF8 is the [aipstatus.ErrorInfo] reason used when metadata input contains invalid UTF-8 bytes.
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
	ErrInvalidOption = errors.New("aipgrpc: invalid option")
	// ErrInvalidStatus reports that a status error, gRPC status, or detail payload is nil, malformed, or out of range.
	ErrInvalidStatus = errors.New("aipgrpc: invalid status")
	// ErrMissingErrorInfo reports that a gRPC status does not contain a google.rpc.ErrorInfo detail.
	ErrMissingErrorInfo = errors.New("aipgrpc: missing error info")
	// ErrUnsupportedDetail reports that a detail payload is nil or not one of the ten standard google.rpc error detail types.
	ErrUnsupportedDetail = errors.New("aipgrpc: unsupported detail")
	// ErrDuplicateDetail reports that a gRPC status contains more than one detail of the same message type.
	ErrDuplicateDetail = errors.New("aipgrpc: duplicate detail")
	// ErrInvalidUTF8 reports that incoming gRPC metadata contains invalid UTF-8 bytes.
	ErrInvalidUTF8 = errors.New("aipgrpc: invalid UTF-8")
	// ErrFieldMaskTooLong reports that an extracted field mask exceeds the configured maximum byte length.
	ErrFieldMaskTooLong = errors.New("aipgrpc: field mask exceeds maximum length")
)

// ToStatusOptions configures [ToStatus].
// The zero value preserves all attached details including [aipstatus.DebugInfo].
type ToStatusOptions struct {
	// StripDebugInfo omits any google.rpc.DebugInfo detail when converting to a gRPC status.
	StripDebugInfo bool
}

// ErrorOptions configures [ToError] and [InterceptorConfig.Errors].
// The zero value uses [DefaultErrorDomain] for fallback errors, preserves
// existing valid non-OK gRPC status errors, preserves [aipstatus.DebugInfo],
// and maps unknown errors safely without exposing raw error text.
type ErrorOptions struct {
	// ErrorDomain overrides [DefaultErrorDomain] for fallback cancelled,
	// deadline-exceeded, and internal errors. When non-empty, it must consist of
	// printable non-whitespace ASCII characters (0x21..0x7E).
	ErrorDomain string
	// DefaultErrorDomain rewrites default golang-aip library error domains to
	// this value via [aipstatus.RewriteDefaultDomain], leaving explicit caller
	// domains and preserved gRPC status errors unchanged. It also sets the
	// fallback error domain when ErrorDomain is empty. When non-empty, it must
	// consist of printable non-whitespace ASCII characters (0x21..0x7E).
	DefaultErrorDomain string
	// StripDebugInfo omits any google.rpc.DebugInfo detail from converted or
	// preserved gRPC status errors without mutating the input status.
	StripDebugInfo bool
	// FallbackMapper maps errors that do not wrap an initialized [*aipstatus.Error]
	// and are not preserved as existing gRPC status errors. If nil or if it returns
	// nil or an uninitialized error, safe default mapping applies.
	FallbackMapper func(error) *aipstatus.Error
	// DisablePreserveGRPCStatus disables pass-through preservation of existing gRPC
	// status errors, routing them through FallbackMapper or safe default mapping.
	DisablePreserveGRPCStatus bool
}

// DecodeErrorOptions configures [FromStatus] and [FromError].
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

type statusEncodeConfig struct {
	stripDebugInfo bool
}

type toErrorConfig struct {
	errCfg                    errorConfig
	defaultErrorDomain        string
	encodeCfg                 statusEncodeConfig
	fallbackMapper            func(error) *aipstatus.Error
	disablePreserveGRPCStatus bool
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
	cfg.encodeCfg.stripDebugInfo = opt.StripDebugInfo
	cfg.fallbackMapper = opt.FallbackMapper
	cfg.disablePreserveGRPCStatus = opt.DisablePreserveGRPCStatus
	return cfg, nil
}

var grpcCodeTable = [17]grpccodes.Code{
	aipstatus.CodeOK:                 grpccodes.OK,
	aipstatus.CodeCancelled:          grpccodes.Canceled,
	aipstatus.CodeUnknown:            grpccodes.Unknown,
	aipstatus.CodeInvalidArgument:    grpccodes.InvalidArgument,
	aipstatus.CodeDeadlineExceeded:   grpccodes.DeadlineExceeded,
	aipstatus.CodeNotFound:           grpccodes.NotFound,
	aipstatus.CodeAlreadyExists:      grpccodes.AlreadyExists,
	aipstatus.CodePermissionDenied:   grpccodes.PermissionDenied,
	aipstatus.CodeResourceExhausted:  grpccodes.ResourceExhausted,
	aipstatus.CodeFailedPrecondition: grpccodes.FailedPrecondition,
	aipstatus.CodeAborted:            grpccodes.Aborted,
	aipstatus.CodeOutOfRange:         grpccodes.OutOfRange,
	aipstatus.CodeUnimplemented:      grpccodes.Unimplemented,
	aipstatus.CodeInternal:           grpccodes.Internal,
	aipstatus.CodeUnavailable:        grpccodes.Unavailable,
	aipstatus.CodeDataLoss:           grpccodes.DataLoss,
	aipstatus.CodeUnauthenticated:    grpccodes.Unauthenticated,
}

// ToCode converts a canonical [aipstatus.Code] to its corresponding gRPC status code.
// Out-of-range values map to [grpccodes.Unknown].
func ToCode(c aipstatus.Code) grpccodes.Code {
	if !c.Valid() {
		return grpccodes.Unknown
	}
	return grpcCodeTable[c]
}

// FromCode converts a gRPC status code to its canonical [aipstatus.Code].
// Out-of-range values map to [aipstatus.CodeUnknown].
func FromCode(c grpccodes.Code) aipstatus.Code {
	if c > grpccodes.Unauthenticated {
		return aipstatus.CodeUnknown
	}
	return aipstatus.Code(c)
}

// ToStatus converts an initialized [*aipstatus.Error] into a gRPC status, packing
// [aipstatus.ErrorInfo] first followed by all attached standard details in insertion order.
//
// Set [ToStatusOptions.StripDebugInfo] to omit [aipstatus.DebugInfo] details.
// It returns [ErrInvalidOption] if more than one [ToStatusOptions] value is supplied,
// or an error wrapping [ErrInvalidStatus] if err is nil or uninitialized.
func ToStatus(err *aipstatus.Error, opts ...ToStatusOptions) (*grpcstatus.Status, error) {
	opt, optErr := singleOption(opts)
	if optErr != nil {
		return nil, optErr
	}
	return toStatusWithConfig(err, statusEncodeConfig{stripDebugInfo: opt.StripDebugInfo})
}

func toStatusWithConfig(err *aipstatus.Error, cfg statusEncodeConfig) (*grpcstatus.Status, error) {
	if err == nil || !err.Code().IsError() {
		return nil, fmt.Errorf("%w: error must be a non-nil initialized status error", ErrInvalidStatus)
	}
	if !cfg.stripDebugInfo {
		pbStatus, convErr := aipproto.ToStatus(err)
		if convErr != nil {
			return nil, wrapProtoStatusError(convErr)
		}
		return grpcstatus.FromProto(pbStatus), nil
	}

	var details []*anypb.Any
	for d := range err.Details() {
		if _, isDebug := d.(aipstatus.DebugInfo); isDebug {
			continue
		}
		msg, convErr := aipproto.ToDetailProto(d)
		if convErr != nil {
			return nil, wrapProtoStatusError(convErr)
		}
		packed, packErr := anypb.New(msg)
		if packErr != nil {
			return nil, fmt.Errorf("%w: pack detail %T: %w", ErrInvalidStatus, d, packErr)
		}
		details = append(details, packed)
	}
	return grpcstatus.FromProto(&statuspb.Status{
		Code:    int32(err.Code()),
		Message: err.Message(),
		Details: details,
	}), nil
}

// ToError converts err into a gRPC status error suitable for returning from a gRPC handler.
//
// Options are validated eagerly; invalid options or passing more than one [ErrorOptions]
// value return an error wrapping [ErrInvalidOption]. A nil err returns nil when all options
// are valid. If err wraps an initialized [*aipstatus.Error], it is encoded via [ToStatus]
// (rewriting library-default domains when [ErrorOptions.DefaultErrorDomain] is set).
// Otherwise, unless [ErrorOptions.DisablePreserveGRPCStatus] is true, an existing gRPC
// status error with a valid non-OK canonical error code is preserved (cloning before
// stripping google.rpc.DebugInfo when [ErrorOptions.StripDebugInfo] is true). All other
// errors are routed through [ErrorOptions.FallbackMapper] or mapped safely from
// [context.Canceled], [context.DeadlineExceeded], or generic errors without exposing
// raw error text.
func ToError(err error, opts ...ErrorOptions) error {
	cfg, cfgErr := buildToErrorConfig(opts)
	if cfgErr != nil {
		return cfgErr
	}
	if err == nil {
		return nil
	}
	return toErrorWithConfig(err, cfg)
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

func toErrorWithConfig(err error, cfg toErrorConfig) error {
	if statusErr, ok := aipstatus.FromError(err); ok {
		return encodeStatusErrOrFallback(applyDefaultErrorDomain(statusErr, cfg.defaultErrorDomain), cfg)
	}
	if !cfg.disablePreserveGRPCStatus {
		if gs, ok := grpcstatus.FromError(err); ok && isValidErrorGRPCStatus(gs) {
			if cfg.encodeCfg.stripDebugInfo {
				return stripGRPCStatusDebugInfo(gs).Err()
			}
			return gs.Err()
		}
	}
	if cfg.fallbackMapper != nil {
		if mapped := cfg.fallbackMapper(err); mapped != nil && mapped.Code().IsError() {
			return encodeStatusErrOrFallback(applyDefaultErrorDomain(mapped, cfg.defaultErrorDomain), cfg)
		}
	}
	return encodeStatusErrOrFallback(defaultFallbackStatusError(err, cfg.effectiveFallbackDomain()), cfg)
}

func encodeStatusErrOrFallback(statusErr *aipstatus.Error, cfg toErrorConfig) error {
	st, err := toStatusWithConfig(statusErr, cfg.encodeCfg)
	if err == nil {
		return st.Err()
	}
	fallback := defaultFallbackStatusError(err, cfg.effectiveFallbackDomain())
	st, _ = toStatusWithConfig(fallback, statusEncodeConfig{})
	return st.Err()
}

func defaultFallbackStatusError(err error, domain string) *aipstatus.Error {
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

func isValidErrorGRPCStatus(gs *grpcstatus.Status) bool {
	if gs == nil {
		return false
	}
	code := gs.Code()
	return code >= grpccodes.Canceled && code <= grpccodes.Unauthenticated
}

func stripGRPCStatusDebugInfo(st *grpcstatus.Status) *grpcstatus.Status {
	pb := st.Proto()
	if pb == nil || !slices.ContainsFunc(pb.GetDetails(), isDebugInfoAny) {
		return st
	}
	cloned := proto.CloneOf(pb)
	filtered := cloned.GetDetails()[:0]
	for _, d := range cloned.GetDetails() {
		if isDebugInfoAny(d) {
			continue
		}
		filtered = append(filtered, d)
	}
	cloned.Details = filtered
	return grpcstatus.FromProto(cloned)
}

func isDebugInfoAny(a *anypb.Any) bool {
	if a == nil {
		return false
	}
	typeURL := a.GetTypeUrl()
	if slash := strings.LastIndexByte(typeURL, '/'); slash >= 0 {
		return typeURL[slash+1:] == typeNameDebugInfo
	}
	return typeURL == typeNameDebugInfo
}

// FromStatus validates and converts a gRPC status into an immutable [*aipstatus.Error].
//
// It returns [ErrInvalidOption] if more than one [DecodeErrorOptions] value is supplied.
// It rejects nil statuses, OK or out-of-range status codes, and malformed details
// ([ErrInvalidStatus]), duplicate detail types including unknown types ([ErrDuplicateDetail]),
// unrecognized detail types unless [DecodeErrorOptions.IgnoreUnknownDetails] is true
// ([ErrUnsupportedDetail]), and statuses lacking google.rpc.ErrorInfo
// ([ErrMissingErrorInfo]). Validation errors from [aipstatus.New] are returned directly.
func FromStatus(st *grpcstatus.Status, opts ...DecodeErrorOptions) (*aipstatus.Error, error) {
	opt, optErr := singleOption(opts)
	if optErr != nil {
		return nil, optErr
	}
	if st == nil {
		return nil, fmt.Errorf("%w: status must not be nil", ErrInvalidStatus)
	}
	var (
		statusErr *aipstatus.Error
		err       error
	)
	if !opt.IgnoreUnknownDetails && !hasStatusErrorOptions(opt.StatusOptions) {
		statusErr, err = aipproto.FromStatus(st.Proto())
	} else {
		statusErr, err = aipproto.FromStatus(st.Proto(), aipproto.StatusOptions{
			IgnoreUnknownDetails: opt.IgnoreUnknownDetails,
			ErrorOptions:         opt.StatusOptions,
		})
	}
	if err != nil {
		return nil, wrapProtoStatusError(err)
	}
	return statusErr, nil
}

// FromError extracts the gRPC status from err and decodes it into an immutable
// [*aipstatus.Error] using [FromStatus].
//
// It returns [ErrInvalidOption] if more than one [DecodeErrorOptions] value is supplied,
// or an error wrapping [ErrInvalidStatus] if err is nil or is not a gRPC status error.
func FromError(err error, opts ...DecodeErrorOptions) (*aipstatus.Error, error) {
	if _, optErr := singleOption(opts); optErr != nil {
		return nil, optErr
	}
	if err == nil {
		return nil, fmt.Errorf("%w: error must not be nil", ErrInvalidStatus)
	}
	st, ok := grpcstatus.FromError(err)
	if !ok {
		return nil, fmt.Errorf("%w: error is not a gRPC status error", ErrInvalidStatus)
	}
	return FromStatus(st, opts...)
}

func wrapProtoStatusError(err error) error {
	if err == nil {
		return nil
	}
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
