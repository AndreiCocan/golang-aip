package aipproto

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	statuspb "google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

const (
	// DefaultErrorDomain is the default [aipstatus.ErrorInfo] domain attached to structured validation errors.
	DefaultErrorDomain = "github.com/AndreiCocan/golang-aip/proto"

	maxDurationSecs  = math.MaxInt64 / int64(time.Second)
	maxDurationNanos = math.MaxInt64 % int64(time.Second)
)

var (
	// ErrInvalidOption reports that a configuration option or required argument is invalid or nil.
	ErrInvalidOption = errors.New("aipproto: invalid option")
	// ErrInvalidStatus reports that a status error, status message, or detail payload is nil, malformed, or out of range.
	ErrInvalidStatus = errors.New("aipproto: invalid status")
	// ErrMissingErrorInfo reports that a google.rpc.Status message does not contain a google.rpc.ErrorInfo detail.
	ErrMissingErrorInfo = errors.New("aipproto: missing error info")
	// ErrUnsupportedDetail reports that a detail payload is nil or not one of the ten standard error detail types.
	ErrUnsupportedDetail = errors.New("aipproto: unsupported detail")
	// ErrDuplicateDetail reports that a google.rpc.Status message contains more than one detail of the same message type.
	ErrDuplicateDetail = errors.New("aipproto: duplicate detail")
)

// StatusOptions configures [FromStatus] and [FromOperation].
//
// The zero value rejects unrecognized detail types and applies default
// [aipstatus.New] validation rules. When multiple values are supplied,
// IgnoreUnknownDetails combines with logical OR and each non-zero ErrorOptions
// value is forwarded to [aipstatus.New] in order.
type StatusOptions struct {
	// IgnoreUnknownDetails skips unrecognized detail message types instead of
	// returning [ErrUnsupportedDetail]. Duplicate unknown detail types still fail
	// with [ErrDuplicateDetail].
	IgnoreUnknownDetails bool
	// ErrorOptions forwards additional [aipstatus.Options] to [aipstatus.New]
	// when constructing the returned [*aipstatus.Error].
	ErrorOptions aipstatus.Options
}

type statusConfig struct {
	ignoreUnknownDetails bool
	statusOpts           []aipstatus.Options
}

func hasStatusErrorOptions(o aipstatus.Options) bool {
	return len(o.Details) > 0 ||
		o.Cause != nil ||
		len(o.Metadata) > 0 ||
		o.AllowEmptyMessage ||
		o.SkipFieldViolationReasonValidation
}

func buildStatusConfig(opts []StatusOptions) statusConfig {
	var cfg statusConfig
	for _, opt := range opts {
		if opt.IgnoreUnknownDetails {
			cfg.ignoreUnknownDetails = true
		}
		if hasStatusErrorOptions(opt.ErrorOptions) {
			cfg.statusOpts = append(cfg.statusOpts, opt.ErrorOptions)
		}
	}
	return cfg
}

// ToStatus converts an initialized [*aipstatus.Error] into a google.rpc.Status
// message, packing [aipstatus.ErrorInfo] first followed by all attached standard
// details in insertion order.
//
// It returns an error wrapping [ErrInvalidStatus] if err is nil or uninitialized.
func ToStatus(err *aipstatus.Error) (*statuspb.Status, error) {
	if err == nil || !err.Code().IsError() {
		return nil, fmt.Errorf("%w: error must be a non-nil initialized status error", ErrInvalidStatus)
	}
	var details []*anypb.Any
	for d := range err.Details() {
		msg, convErr := ToDetailProto(d)
		if convErr != nil {
			return nil, convErr
		}
		packed, packErr := anypb.New(msg)
		if packErr != nil {
			return nil, fmt.Errorf("%w: pack detail %T: %w", ErrInvalidStatus, d, packErr)
		}
		details = append(details, packed)
	}
	return &statuspb.Status{
		Code:    int32(err.Code()),
		Message: err.Message(),
		Details: details,
	}, nil
}

// FromStatus validates and converts a google.rpc.Status message into an
// immutable [*aipstatus.Error].
//
// It rejects nil statuses, OK or out-of-range status codes, and malformed or
// corrupt details ([ErrInvalidStatus]), duplicate detail message types including
// unknown types ([ErrDuplicateDetail]), unrecognized detail types unless
// [StatusOptions.IgnoreUnknownDetails] is true ([ErrUnsupportedDetail]), and
// statuses lacking google.rpc.ErrorInfo ([ErrMissingErrorInfo]). Validation
// errors from [aipstatus.New] are returned directly.
func FromStatus(st *statuspb.Status, opts ...StatusOptions) (*aipstatus.Error, error) {
	if st == nil {
		return nil, fmt.Errorf("%w: status must not be nil", ErrInvalidStatus)
	}
	code := aipstatus.Code(st.GetCode())
	if !code.IsError() {
		return nil, fmt.Errorf("%w: invalid error code %s", ErrInvalidStatus, code)
	}

	cfg := buildStatusConfig(opts)
	seen := make(map[string]struct{}, len(st.GetDetails()))

	var errInfo aipstatus.ErrorInfo
	var hasErrorInfo bool
	var details []aipstatus.Detail

	for i, anyDetail := range st.GetDetails() {
		msgName, err := detailMessageName(anyDetail, i)
		if err != nil {
			return nil, err
		}
		if _, dup := seen[msgName]; dup {
			return nil, fmt.Errorf("%w: %s", ErrDuplicateDetail, msgName)
		}
		seen[msgName] = struct{}{}

		d, known, err := decodeAnyDetail(anyDetail, msgName)
		if err != nil {
			return nil, err
		}
		if !known {
			if cfg.ignoreUnknownDetails {
				continue
			}
			return nil, fmt.Errorf("%w: %s", ErrUnsupportedDetail, anyDetail.GetTypeUrl())
		}
		if ei, ok := d.(aipstatus.ErrorInfo); ok {
			errInfo = ei
			hasErrorInfo = true
			continue
		}
		details = append(details, d)
	}

	if !hasErrorInfo {
		return nil, fmt.Errorf("%w: status must include google.rpc.ErrorInfo", ErrMissingErrorInfo)
	}

	if len(cfg.statusOpts) == 0 && len(details) == 0 {
		return aipstatus.New(code, st.GetMessage(), errInfo)
	}
	if len(cfg.statusOpts) == 0 {
		return aipstatus.New(code, st.GetMessage(), errInfo, aipstatus.Options{Details: details})
	}
	aipOpts := make([]aipstatus.Options, 0, len(cfg.statusOpts)+1)
	aipOpts = append(aipOpts, cfg.statusOpts...)
	if len(details) > 0 {
		aipOpts = append(aipOpts, aipstatus.Options{Details: details})
	}
	return aipstatus.New(code, st.GetMessage(), errInfo, aipOpts...)
}

func detailMessageName(a *anypb.Any, index int) (string, error) {
	if a == nil {
		return "", fmt.Errorf("%w: detail at index %d must not be nil", ErrInvalidStatus, index)
	}
	typeURL := a.GetTypeUrl()
	if typeURL == "" {
		return "", fmt.Errorf("%w: detail at index %d must have a non-empty type URL", ErrInvalidStatus, index)
	}
	msgName, ok := extractTypeURLMessageName(typeURL)
	if !ok {
		return "", fmt.Errorf("%w: detail at index %d has invalid type URL %q", ErrInvalidStatus, index, typeURL)
	}
	return msgName, nil
}

func decodeAnyDetail(a *anypb.Any, msgName string) (aipstatus.Detail, bool, error) {
	target := newErrDetailMessage(msgName)
	if target == nil {
		return nil, false, nil
	}
	if err := a.UnmarshalTo(target); err != nil {
		return nil, true, fmt.Errorf("%w: unmarshal %s: %w", ErrInvalidStatus, msgName, err)
	}
	d, err := FromDetailProto(target)
	if err != nil {
		return nil, true, err
	}
	return d, true, nil
}

func newErrDetailMessage(msgName string) proto.Message {
	switch msgName {
	case "google.rpc.ErrorInfo":
		return &errdetails.ErrorInfo{}
	case "google.rpc.BadRequest":
		return &errdetails.BadRequest{}
	case "google.rpc.PreconditionFailure":
		return &errdetails.PreconditionFailure{}
	case "google.rpc.QuotaFailure":
		return &errdetails.QuotaFailure{}
	case "google.rpc.ResourceInfo":
		return &errdetails.ResourceInfo{}
	case "google.rpc.RetryInfo":
		return &errdetails.RetryInfo{}
	case "google.rpc.LocalizedMessage":
		return &errdetails.LocalizedMessage{}
	case "google.rpc.Help":
		return &errdetails.Help{}
	case "google.rpc.DebugInfo":
		return &errdetails.DebugInfo{}
	case "google.rpc.RequestInfo":
		return &errdetails.RequestInfo{}
	default:
		return nil
	}
}

// ToDetailProto converts a standard [aipstatus.Detail] value struct into its
// corresponding google.rpc error detail protobuf message with defensively cloned
// slices, maps, and optional pointers.
//
// It returns [ErrUnsupportedDetail] for nil or unsupported detail types and
// [ErrInvalidStatus] if a [aipstatus.RetryInfo] has a negative delay.
func ToDetailProto(d aipstatus.Detail) (proto.Message, error) {
	if d == nil {
		return nil, fmt.Errorf("%w: nil detail", ErrUnsupportedDetail)
	}
	switch v := d.(type) {
	case aipstatus.ErrorInfo:
		return &errdetails.ErrorInfo{
			Reason:   v.Reason,
			Domain:   v.Domain,
			Metadata: maps.Clone(v.Metadata),
		}, nil
	case aipstatus.BadRequest:
		return toBadRequestProto(v), nil
	case aipstatus.PreconditionFailure:
		return toPreconditionFailureProto(v), nil
	case aipstatus.QuotaFailure:
		return toQuotaFailureProto(v), nil
	case aipstatus.ResourceInfo:
		return &errdetails.ResourceInfo{
			ResourceType: v.ResourceType,
			ResourceName: v.ResourceName,
			Owner:        v.Owner,
			Description:  v.Description,
		}, nil
	case aipstatus.RetryInfo:
		if v.RetryDelay < 0 {
			return nil, fmt.Errorf("%w: retry delay must not be negative", ErrInvalidStatus)
		}
		return &errdetails.RetryInfo{
			RetryDelay: durationpb.New(v.RetryDelay),
		}, nil
	case aipstatus.LocalizedMessage:
		return &errdetails.LocalizedMessage{
			Locale:  v.Locale,
			Message: v.Message,
		}, nil
	case aipstatus.Help:
		return toHelpProto(v), nil
	case aipstatus.DebugInfo:
		return &errdetails.DebugInfo{
			StackEntries: slices.Clone(v.StackEntries),
			Detail:       v.Detail,
		}, nil
	case aipstatus.RequestInfo:
		return &errdetails.RequestInfo{
			RequestId:   v.RequestID,
			ServingData: v.ServingData,
		}, nil
	default:
		return nil, fmt.Errorf("%w: unsupported detail type %T", ErrUnsupportedDetail, d)
	}
}

func toBadRequestProto(v aipstatus.BadRequest) *errdetails.BadRequest {
	violations := make([]*errdetails.BadRequest_FieldViolation, len(v.FieldViolations))
	for i, fv := range v.FieldViolations {
		pbFV := &errdetails.BadRequest_FieldViolation{
			Field:       fv.Field,
			Description: fv.Description,
			Reason:      fv.Reason,
		}
		if fv.LocalizedMessage != nil {
			pbFV.LocalizedMessage = &errdetails.LocalizedMessage{
				Locale:  fv.LocalizedMessage.Locale,
				Message: fv.LocalizedMessage.Message,
			}
		}
		violations[i] = pbFV
	}
	return &errdetails.BadRequest{FieldViolations: violations}
}

func toPreconditionFailureProto(v aipstatus.PreconditionFailure) *errdetails.PreconditionFailure {
	violations := make([]*errdetails.PreconditionFailure_Violation, len(v.Violations))
	for i, pv := range v.Violations {
		violations[i] = &errdetails.PreconditionFailure_Violation{
			Type:        pv.Type,
			Subject:     pv.Subject,
			Description: pv.Description,
		}
	}
	return &errdetails.PreconditionFailure{Violations: violations}
}

func toQuotaFailureProto(v aipstatus.QuotaFailure) *errdetails.QuotaFailure {
	violations := make([]*errdetails.QuotaFailure_Violation, len(v.Violations))
	for i, qv := range v.Violations {
		pbQV := &errdetails.QuotaFailure_Violation{
			Subject:         qv.Subject,
			Description:     qv.Description,
			ApiService:      qv.APIService,
			QuotaMetric:     qv.QuotaMetric,
			QuotaId:         qv.QuotaID,
			QuotaDimensions: maps.Clone(qv.QuotaDimensions),
			QuotaValue:      qv.QuotaValue,
		}
		if qv.FutureQuotaValue != nil {
			val := *qv.FutureQuotaValue
			pbQV.FutureQuotaValue = &val
		}
		violations[i] = pbQV
	}
	return &errdetails.QuotaFailure{Violations: violations}
}

func toHelpProto(v aipstatus.Help) *errdetails.Help {
	links := make([]*errdetails.Help_Link, len(v.Links))
	for i, l := range v.Links {
		links[i] = &errdetails.Help_Link{
			Description: l.Description,
			Url:         l.URL,
		}
	}
	return &errdetails.Help{Links: links}
}

// FromDetailProto converts one of the ten standard google.rpc error detail
// protobuf messages into its corresponding [aipstatus.Detail] value struct.
//
// It returns [ErrUnsupportedDetail] for nil or non-standard messages and
// [ErrInvalidStatus] for typed-nil messages, nil slice elements, negative retry
// delays, invalid durations, or retry delays that overflow [time.Duration].
func FromDetailProto(msg proto.Message) (aipstatus.Detail, error) {
	if msg == nil {
		return nil, fmt.Errorf("%w: nil detail message", ErrUnsupportedDetail)
	}
	switch v := msg.(type) {
	case *errdetails.ErrorInfo:
		if v == nil {
			return nil, fmt.Errorf("%w: nil ErrorInfo", ErrInvalidStatus)
		}
		return aipstatus.ErrorInfo{
			Reason:   v.GetReason(),
			Domain:   v.GetDomain(),
			Metadata: maps.Clone(v.GetMetadata()),
		}, nil
	case *errdetails.BadRequest:
		return fromBadRequestProto(v)
	case *errdetails.PreconditionFailure:
		return fromPreconditionFailureProto(v)
	case *errdetails.QuotaFailure:
		return fromQuotaFailureProto(v)
	case *errdetails.ResourceInfo:
		if v == nil {
			return nil, fmt.Errorf("%w: nil ResourceInfo", ErrInvalidStatus)
		}
		return aipstatus.ResourceInfo{
			ResourceType: v.GetResourceType(),
			ResourceName: v.GetResourceName(),
			Owner:        v.GetOwner(),
			Description:  v.GetDescription(),
		}, nil
	case *errdetails.RetryInfo:
		return fromRetryInfoProto(v)
	case *errdetails.LocalizedMessage:
		if v == nil {
			return nil, fmt.Errorf("%w: nil LocalizedMessage", ErrInvalidStatus)
		}
		return aipstatus.LocalizedMessage{
			Locale:  v.GetLocale(),
			Message: v.GetMessage(),
		}, nil
	case *errdetails.Help:
		return fromHelpProto(v)
	case *errdetails.DebugInfo:
		if v == nil {
			return nil, fmt.Errorf("%w: nil DebugInfo", ErrInvalidStatus)
		}
		return aipstatus.DebugInfo{
			StackEntries: slices.Clone(v.GetStackEntries()),
			Detail:       v.GetDetail(),
		}, nil
	case *errdetails.RequestInfo:
		if v == nil {
			return nil, fmt.Errorf("%w: nil RequestInfo", ErrInvalidStatus)
		}
		return aipstatus.RequestInfo{
			RequestID:   v.GetRequestId(),
			ServingData: v.GetServingData(),
		}, nil
	default:
		name := string(msg.ProtoReflect().Descriptor().FullName())
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedDetail, name)
	}
}

func fromBadRequestProto(v *errdetails.BadRequest) (aipstatus.BadRequest, error) {
	if v == nil {
		return aipstatus.BadRequest{}, fmt.Errorf("%w: nil BadRequest", ErrInvalidStatus)
	}
	pbViolations := v.GetFieldViolations()
	violations := make([]aipstatus.FieldViolation, len(pbViolations))
	for i, fv := range pbViolations {
		if fv == nil {
			return aipstatus.BadRequest{}, fmt.Errorf("%w: nil field violation at index %d", ErrInvalidStatus, i)
		}
		item := aipstatus.FieldViolation{
			Field:       fv.GetField(),
			Description: fv.GetDescription(),
			Reason:      fv.GetReason(),
		}
		if lm := fv.GetLocalizedMessage(); lm != nil {
			item.LocalizedMessage = &aipstatus.LocalizedMessage{
				Locale:  lm.GetLocale(),
				Message: lm.GetMessage(),
			}
		}
		violations[i] = item
	}
	return aipstatus.BadRequest{FieldViolations: violations}, nil
}

func fromPreconditionFailureProto(v *errdetails.PreconditionFailure) (aipstatus.PreconditionFailure, error) {
	if v == nil {
		return aipstatus.PreconditionFailure{}, fmt.Errorf("%w: nil PreconditionFailure", ErrInvalidStatus)
	}
	pbViolations := v.GetViolations()
	violations := make([]aipstatus.PreconditionViolation, len(pbViolations))
	for i, pv := range pbViolations {
		if pv == nil {
			return aipstatus.PreconditionFailure{}, fmt.Errorf("%w: nil precondition violation at index %d", ErrInvalidStatus, i)
		}
		violations[i] = aipstatus.PreconditionViolation{
			Type:        pv.GetType(),
			Subject:     pv.GetSubject(),
			Description: pv.GetDescription(),
		}
	}
	return aipstatus.PreconditionFailure{Violations: violations}, nil
}

func fromQuotaFailureProto(v *errdetails.QuotaFailure) (aipstatus.QuotaFailure, error) {
	if v == nil {
		return aipstatus.QuotaFailure{}, fmt.Errorf("%w: nil QuotaFailure", ErrInvalidStatus)
	}
	pbViolations := v.GetViolations()
	violations := make([]aipstatus.QuotaViolation, len(pbViolations))
	for i, qv := range pbViolations {
		if qv == nil {
			return aipstatus.QuotaFailure{}, fmt.Errorf("%w: nil quota violation at index %d", ErrInvalidStatus, i)
		}
		item := aipstatus.QuotaViolation{
			Subject:         qv.GetSubject(),
			Description:     qv.GetDescription(),
			APIService:      qv.GetApiService(),
			QuotaMetric:     qv.GetQuotaMetric(),
			QuotaID:         qv.GetQuotaId(),
			QuotaDimensions: maps.Clone(qv.GetQuotaDimensions()),
			QuotaValue:      qv.GetQuotaValue(),
		}
		if qv.FutureQuotaValue != nil {
			val := qv.GetFutureQuotaValue()
			item.FutureQuotaValue = &val
		}
		violations[i] = item
	}
	return aipstatus.QuotaFailure{Violations: violations}, nil
}

func fromRetryInfoProto(v *errdetails.RetryInfo) (aipstatus.RetryInfo, error) {
	if v == nil {
		return aipstatus.RetryInfo{}, fmt.Errorf("%w: nil RetryInfo", ErrInvalidStatus)
	}
	delay := v.GetRetryDelay()
	if delay == nil {
		return aipstatus.RetryInfo{}, nil
	}
	if err := delay.CheckValid(); err != nil {
		return aipstatus.RetryInfo{}, fmt.Errorf("%w: invalid retry delay: %w", ErrInvalidStatus, err)
	}
	secs := delay.GetSeconds()
	nanos := delay.GetNanos()
	if secs < 0 || nanos < 0 {
		return aipstatus.RetryInfo{}, fmt.Errorf("%w: retry delay must not be negative", ErrInvalidStatus)
	}
	if secs > maxDurationSecs || (secs == maxDurationSecs && int64(nanos) > maxDurationNanos) {
		return aipstatus.RetryInfo{}, fmt.Errorf("%w: retry delay %ds %dns overflows time.Duration", ErrInvalidStatus, secs, nanos)
	}
	return aipstatus.RetryInfo{
		RetryDelay: time.Duration(secs)*time.Second + time.Duration(nanos),
	}, nil
}

func fromHelpProto(v *errdetails.Help) (aipstatus.Help, error) {
	if v == nil {
		return aipstatus.Help{}, fmt.Errorf("%w: nil Help", ErrInvalidStatus)
	}
	pbLinks := v.GetLinks()
	links := make([]aipstatus.HelpLink, len(pbLinks))
	for i, l := range pbLinks {
		if l == nil {
			return aipstatus.Help{}, fmt.Errorf("%w: nil help link at index %d", ErrInvalidStatus, i)
		}
		links[i] = aipstatus.HelpLink{
			Description: l.GetDescription(),
			URL:         l.GetUrl(),
		}
	}
	return aipstatus.Help{Links: links}, nil
}

func isValidErrorDomain(domain string) bool {
	if domain == "" {
		return false
	}
	for i := range len(domain) {
		if domain[i] < 0x21 || domain[i] > 0x7E {
			return false
		}
	}
	return true
}

func isValidFieldOption(field string) bool {
	return utf8.ValidString(field) && strings.TrimSpace(field) != ""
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
