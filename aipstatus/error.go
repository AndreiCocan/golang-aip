// Package aipstatus provides immutable, validated structured API status errors
// with canonical RPC status codes, mandatory [ErrorInfo], typed standard error
// details, domain-scoped constructors, and error matching helpers.
package aipstatus

import (
	"errors"
	"fmt"
	"iter"
	"maps"
	"strings"
	"unicode/utf8"
)

const defaultDomainPrefix = "github.com/AndreiCocan/golang-aip"

var (
	// ErrInvalidCode reports that a status code is [CodeOK] or outside the defined canonical range.
	ErrInvalidCode = errors.New("aipstatus: invalid status code")
	// ErrInvalidMessage reports that a status message is empty (when required) or contains invalid UTF-8.
	ErrInvalidMessage = errors.New("aipstatus: invalid message")
	// ErrInvalidErrorInfo reports that an [ErrorInfo] payload, domain, metadata entry, or permission-denied parameter failed validation.
	ErrInvalidErrorInfo = errors.New("aipstatus: invalid error info")
	// ErrInvalidDetail reports that an optional [Detail] payload is nil, not a supported value type, or failed validation.
	ErrInvalidDetail = errors.New("aipstatus: invalid detail")
	// ErrDuplicateDetail reports that more than one [Detail] of the same concrete type was attached to an [Error].
	ErrDuplicateDetail = errors.New("aipstatus: duplicate detail type")
)

// Options configures optional fields when constructing an [Error] via [New],
// [MustNew], [PermissionDenied], or [Domain] builder methods.
//
// The zero value is valid and enforces all default validation rules.
// When multiple Options values are supplied, Details are concatenated in order
// (duplicate concrete detail types fail with [ErrDuplicateDetail]), the last
// non-nil Cause wins, Metadata entries are validated and merged on top of
// [ErrorInfo.Metadata] with later keys overriding earlier keys without mutating
// caller maps, and boolean flags are combined with logical OR.
type Options struct {
	// Details attaches optional structured detail payloads in insertion order after [ErrorInfo].
	Details []Detail
	// Cause attaches an internal underlying error returned by [Error.Unwrap] without appearing in [Error.Error].
	Cause error
	// Metadata supplies additional validated key-value pairs merged into [ErrorInfo.Metadata].
	Metadata map[string]string
	// AllowEmptyMessage permits constructing an [Error] with an empty or whitespace-only message.
	AllowEmptyMessage bool
	// SkipFieldViolationReasonValidation disables canonical format checks on [FieldViolation.Reason].
	SkipFieldViolationReasonValidation bool
}

// Error is an immutable structured API error consisting of a canonical error [Code],
// a developer-facing message, a mandatory [ErrorInfo], optional typed [Detail] payloads,
// and an optional internal cause error.
//
// Error values constructed via [New], [MustNew], [PermissionDenied], or [Domain]
// are safe for concurrent read access.
type Error struct {
	code    Code
	message string
	info    ErrorInfo
	details []Detail
	cause   error
}

// New validates code, message, info, and opts, returning an immutable [*Error].
//
// New clones all mutable inputs so subsequent caller mutations cannot affect the
// returned error. It returns an error wrapping [ErrInvalidCode], [ErrInvalidMessage],
// [ErrInvalidErrorInfo], [ErrInvalidDetail], or [ErrDuplicateDetail] on validation failure.
func New(code Code, message string, info ErrorInfo, opts ...Options) (*Error, error) {
	if !code.IsError() {
		return nil, fmt.Errorf("%w: %s", ErrInvalidCode, code)
	}

	var (
		cause                              error
		allowEmptyMessage                  bool
		skipFieldViolationReasonValidation bool
		totalDetails                       int
		optMetadataLen                     int
	)
	for _, opt := range opts {
		if opt.Cause != nil {
			cause = opt.Cause
		}
		if opt.AllowEmptyMessage {
			allowEmptyMessage = true
		}
		if opt.SkipFieldViolationReasonValidation {
			skipFieldViolationReasonValidation = true
		}
		totalDetails += len(opt.Details)
		optMetadataLen += len(opt.Metadata)
	}

	if !utf8.ValidString(message) {
		return nil, fmt.Errorf("%w: message must be valid UTF-8", ErrInvalidMessage)
	}
	if !allowEmptyMessage && strings.TrimSpace(message) == "" {
		return nil, fmt.Errorf("%w: message must not be empty", ErrInvalidMessage)
	}

	if err := validateErrorInfo(info); err != nil {
		return nil, err
	}

	clonedInfo, err := mergeInfoMetadata(info, opts, optMetadataLen)
	if err != nil {
		return nil, err
	}

	clonedDetails, err := collectValidatedDetails(opts, totalDetails, skipFieldViolationReasonValidation)
	if err != nil {
		return nil, err
	}

	return &Error{
		code:    code,
		message: message,
		info:    clonedInfo,
		details: clonedDetails,
		cause:   cause,
	}, nil
}

func mergeInfoMetadata(info ErrorInfo, opts []Options, optMetadataLen int) (ErrorInfo, error) {
	if optMetadataLen == 0 {
		return cloneErrorInfo(info), nil
	}
	merged := make(map[string]string, len(info.Metadata)+optMetadataLen)
	maps.Copy(merged, info.Metadata)
	for _, opt := range opts {
		for k, v := range opt.Metadata {
			if err := validateMetadataEntry(k, v); err != nil {
				return ErrorInfo{}, err
			}
			merged[k] = v
		}
	}
	return ErrorInfo{
		Reason:   info.Reason,
		Domain:   info.Domain,
		Metadata: merged,
	}, nil
}

func collectValidatedDetails(opts []Options, totalDetails int, skipFieldViolationReasonValidation bool) ([]Detail, error) {
	if totalDetails == 0 {
		return nil, nil
	}
	seen := detailBitErrorInfo
	clonedDetails := make([]Detail, 0, totalDetails)
	for _, opt := range opts {
		for _, d := range opt.Details {
			if d == nil {
				return nil, fmt.Errorf("%w: nil detail", ErrInvalidDetail)
			}
			bit, ok := detailBit(d)
			if !ok {
				return nil, fmt.Errorf("%w: unsupported detail type %T", ErrInvalidDetail, d)
			}
			if seen&bit != 0 {
				return nil, fmt.Errorf("%w: %T", ErrDuplicateDetail, d)
			}
			if err := validateDetail(d, skipFieldViolationReasonValidation); err != nil {
				return nil, err
			}
			seen |= bit
			clonedDetails = append(clonedDetails, cloneDetail(d))
		}
	}
	return clonedDetails, nil
}

// MustNew calls [New] and panics with the returned validation error if construction fails.
func MustNew(code Code, message string, info ErrorInfo, opts ...Options) *Error {
	errVal, err := New(code, message, info, opts...)
	if err != nil {
		panic(err)
	}
	return errVal
}

// PermissionDenied constructs a [CodePermissionDenied] error using the canonical
// existence-hiding message format and [ErrorInfo] reason "PERMISSION_DENIED".
//
// Metadata entries from opts are validated and merged, with the canonical
// "permission" and "resource" keys always taking precedence. Permission and
// resource must be non-empty valid UTF-8, or PermissionDenied returns an error
// wrapping [ErrInvalidErrorInfo].
func PermissionDenied(domain, permission, resource string, opts ...Options) (*Error, error) {
	if !isNonEmptyValidUTF8(permission) {
		return nil, fmt.Errorf("%w: permission must be non-empty valid UTF-8", ErrInvalidErrorInfo)
	}
	if !isNonEmptyValidUTF8(resource) {
		return nil, fmt.Errorf("%w: resource must be non-empty valid UTF-8", ErrInvalidErrorInfo)
	}
	message := fmt.Sprintf("Permission '%s' denied on resource '%s' (or it might not exist).", permission, resource)
	canonical := map[string]string{
		"permission": permission,
		"resource":   resource,
	}

	hasOptMetadata := false
	for _, opt := range opts {
		if len(opt.Metadata) > 0 {
			hasOptMetadata = true
			break
		}
	}
	if !hasOptMetadata {
		info := ErrorInfo{
			Reason:   "PERMISSION_DENIED",
			Domain:   domain,
			Metadata: canonical,
		}
		return New(CodePermissionDenied, message, info, opts...)
	}

	allOpts := make([]Options, len(opts)+1)
	copy(allOpts, opts)
	allOpts[len(opts)] = Options{Metadata: canonical}
	info := ErrorInfo{
		Reason: "PERMISSION_DENIED",
		Domain: domain,
	}
	return New(CodePermissionDenied, message, info, allOpts...)
}

// Error returns a concise string representation of e without exposing any
// internal cause error attached via [Options.Cause].
func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if !e.code.IsError() {
		return e.code.String()
	}
	header := e.code.String() + " [" + e.info.Domain + "/" + e.info.Reason + "]"
	if e.message == "" {
		return header
	}
	return header + ": " + e.message
}

// Unwrap returns the internal cause error attached via [Options.Cause], or nil.
func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.cause
}

// Is reports whether e matches target for [errors.Is].
//
// It matches targets produced by [MatchCode] and [MatchReason], and matches
// another initialized [*Error] when code, domain, and reason are equal.
// Nil and uninitialized errors never match any target.
func (e *Error) Is(target error) bool {
	if e == nil || !e.code.IsError() {
		return false
	}
	switch t := target.(type) {
	case codeMatchError:
		return e.code == t.code
	case reasonMatchError:
		return e.info.Domain == t.domain && e.info.Reason == t.reason
	case *Error:
		return t != nil && t.code.IsError() &&
			e.code == t.code &&
			e.info.Domain == t.info.Domain &&
			e.info.Reason == t.info.Reason
	default:
		return false
	}
}

// Code returns the canonical status code of e, or [CodeOK] if e is nil.
func (e *Error) Code() Code {
	if e == nil {
		return CodeOK
	}
	return e.code
}

// Message returns the developer-facing message of e, or an empty string if e is nil.
func (e *Error) Message() string {
	if e == nil {
		return ""
	}
	return e.message
}

// ErrorInfo returns a defensive copy of the mandatory [ErrorInfo] attached to e.
// It returns the zero value if e is nil or uninitialized.
func (e *Error) ErrorInfo() ErrorInfo {
	if e == nil || !e.code.IsError() {
		return ErrorInfo{}
	}
	return cloneErrorInfo(e.info)
}

// Details returns an iterator yielding defensive copies of every [Detail] attached to e,
// starting with [ErrorInfo] followed by optional details in insertion order.
// It yields no elements if e is nil or uninitialized.
func (e *Error) Details() iter.Seq[Detail] {
	return func(yield func(Detail) bool) {
		if e == nil || !e.code.IsError() {
			return
		}
		if !yield(cloneErrorInfo(e.info)) {
			return
		}
		for _, d := range e.details {
			if !yield(cloneDetail(d)) {
				return
			}
		}
	}
}

type codeMatchError struct {
	code Code
}

func (m codeMatchError) Error() string {
	return "aipstatus: code " + m.code.String()
}

var codeMatchers = [17]error{
	CodeOK:                 codeMatchError{code: CodeOK},
	CodeCancelled:          codeMatchError{code: CodeCancelled},
	CodeUnknown:            codeMatchError{code: CodeUnknown},
	CodeInvalidArgument:    codeMatchError{code: CodeInvalidArgument},
	CodeDeadlineExceeded:   codeMatchError{code: CodeDeadlineExceeded},
	CodeNotFound:           codeMatchError{code: CodeNotFound},
	CodeAlreadyExists:      codeMatchError{code: CodeAlreadyExists},
	CodePermissionDenied:   codeMatchError{code: CodePermissionDenied},
	CodeResourceExhausted:  codeMatchError{code: CodeResourceExhausted},
	CodeFailedPrecondition: codeMatchError{code: CodeFailedPrecondition},
	CodeAborted:            codeMatchError{code: CodeAborted},
	CodeOutOfRange:         codeMatchError{code: CodeOutOfRange},
	CodeUnimplemented:      codeMatchError{code: CodeUnimplemented},
	CodeInternal:           codeMatchError{code: CodeInternal},
	CodeUnavailable:        codeMatchError{code: CodeUnavailable},
	CodeDataLoss:           codeMatchError{code: CodeDataLoss},
	CodeUnauthenticated:    codeMatchError{code: CodeUnauthenticated},
}

type reasonMatchError struct {
	domain string
	reason string
}

func (m reasonMatchError) Error() string {
	return "aipstatus: reason " + m.domain + "/" + m.reason
}

// MatchCode returns a target error for use with [errors.Is] that matches any
// initialized [*Error] carrying code.
func MatchCode(code Code) error {
	if code.Valid() {
		return codeMatchers[code]
	}
	return codeMatchError{code: code}
}

// MatchReason returns a target error for use with [errors.Is] that matches any
// initialized [*Error] carrying the exact domain and reason pair.
func MatchReason(domain, reason string) error {
	return reasonMatchError{domain: domain, reason: reason}
}

// IsCode reports whether err or any error in its unwrap chain is an initialized
// [*Error] carrying code. It returns false when err is nil or code is not an error code.
func IsCode(err error, code Code) bool {
	if err == nil || !code.IsError() {
		return false
	}
	if statusErr, ok := any(err).(*Error); ok {
		if statusErr == nil {
			return false
		}
		if statusErr.code == code {
			return true
		}
		if statusErr.cause == nil {
			return false
		}
		return errors.Is(statusErr.cause, MatchCode(code))
	}
	return errors.Is(err, MatchCode(code))
}

// IsReason reports whether err or any error in its unwrap chain is an initialized
// [*Error] carrying the exact domain and reason pair. It returns false when err
// is nil or either domain or reason is empty.
func IsReason(err error, domain, reason string) bool {
	if err == nil || domain == "" || reason == "" {
		return false
	}
	if statusErr, ok := any(err).(*Error); ok {
		if statusErr == nil {
			return false
		}
		if statusErr.code.IsError() && statusErr.info.Domain == domain && statusErr.info.Reason == reason {
			return true
		}
		if statusErr.cause == nil {
			return false
		}
		return errors.Is(statusErr.cause, MatchReason(domain, reason))
	}
	return errors.Is(err, MatchReason(domain, reason))
}

// WithDomain returns a shallow-cloned immutable [*Error] whose [ErrorInfo.Domain]
// is set to domain, preserving code, message, reason, metadata, details, and cause.
//
// If err is nil, domain is not valid printable non-whitespace ASCII, err does not
// contain an initialized [*Error], or the domain already equals domain, WithDomain
// returns err unchanged.
func WithDomain(err error, domain string) error {
	if err == nil || !isValidDomain(domain) {
		return err
	}
	statusErr, ok := FromError(err)
	if !ok || statusErr.info.Domain == domain {
		return err
	}
	cloned := *statusErr
	cloned.info.Domain = domain
	return &cloned
}

// RewriteDefaultDomain rewrites [ErrorInfo.Domain] to domain only when err
// contains an initialized [*Error] carrying a default library domain
// ("github.com/AndreiCocan/golang-aip" or a subpackage under that prefix).
//
// Errors with explicit non-default domains, invalid replacement domains, nil
// errors, and non-status errors are returned unchanged.
func RewriteDefaultDomain(err error, domain string) error {
	if err == nil || !isValidDomain(domain) {
		return err
	}
	statusErr, ok := FromError(err)
	if !ok || !isDefaultDomain(statusErr.info.Domain) || statusErr.info.Domain == domain {
		return err
	}
	cloned := *statusErr
	cloned.info.Domain = domain
	return &cloned
}

func isDefaultDomain(domain string) bool {
	return domain == defaultDomainPrefix || strings.HasPrefix(domain, defaultDomainPrefix+"/")
}

// FromError extracts the first initialized [*Error] from err using [errors.As].
// It skips nil and uninitialized zero-value [*Error] nodes and returns (nil, false)
// when err contains no initialized [*Error].
func FromError(err error) (*Error, bool) {
	if err == nil {
		return nil, false
	}
	if statusErr, ok := any(err).(*Error); ok {
		if statusErr != nil && statusErr.code.IsError() {
			return statusErr, true
		}
		return nil, false
	}
	var statusErr *Error
	if !errors.As(err, &statusErr) {
		return nil, false
	}
	if statusErr != nil && statusErr.code.IsError() {
		return statusErr, true
	}
	return findInitializedError(err)
}

func findInitializedError(err error) (*Error, bool) {
	for err != nil {
		if statusErr, ok := matchInitializedNode(err); ok {
			return statusErr, true
		}
		if multi, ok := any(err).(interface{ Unwrap() []error }); ok {
			for _, child := range multi.Unwrap() {
				if statusErr, ok := findInitializedError(child); ok {
					return statusErr, true
				}
			}
			return nil, false
		}
		err = errors.Unwrap(err)
	}
	return nil, false
}

func matchInitializedNode(err error) (*Error, bool) {
	if statusErr, ok := any(err).(*Error); ok {
		if statusErr != nil && statusErr.code.IsError() {
			return statusErr, true
		}
		return nil, false
	}
	if x, ok := err.(interface{ As(any) bool }); ok {
		var statusErr *Error
		if x.As(&statusErr) && statusErr != nil && statusErr.code.IsError() {
			return statusErr, true
		}
	}
	return nil, false
}

// CodeOf returns the canonical status code for err.
// It returns [CodeOK] for nil, the error code when err contains an initialized [*Error],
// and [CodeUnknown] for all other errors.
func CodeOf(err error) Code {
	if err == nil {
		return CodeOK
	}
	if statusErr, ok := FromError(err); ok {
		return statusErr.code
	}
	return CodeUnknown
}

// DetailAs extracts a defensive copy of the first attached detail of concrete type T
// from err. T must be a concrete detail value struct type (not a pointer).
// It returns the zero value of T and false if err contains no initialized [*Error]
// or no detail of type T.
func DetailAs[T Detail](err error) (T, bool) {
	var zero T
	statusErr, ok := FromError(err)
	if !ok {
		return zero, false
	}
	if _, ok := any(statusErr.info).(T); ok {
		cloned, ok := any(cloneErrorInfo(statusErr.info)).(T)
		return cloned, ok
	}
	for _, d := range statusErr.details {
		if _, ok := d.(T); ok {
			cloned, ok := cloneDetail(d).(T)
			return cloned, ok
		}
	}
	return zero, false
}
