package aipgrpc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	statuspb "google.golang.org/genproto/googleapis/rpc/status"
	grpccodes "google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/fields"
	aipproto "github.com/AndreiCocan/golang-aip/proto"
)

func TestCodeRoundTrip(t *testing.T) {
	for raw := aipstatus.CodeOK; raw <= aipstatus.CodeUnauthenticated; raw++ {
		gc := ToCode(raw)
		if uint32(gc) != uint32(raw) {
			t.Errorf("ToCode(%v) = %v, want numeric %d", raw, gc, raw)
		}
		if got := FromCode(gc); got != raw {
			t.Errorf("FromCode(%v) = %v, want %v", gc, got, raw)
		}
	}

	if got := ToCode(aipstatus.Code(-1)); got != grpccodes.Unknown {
		t.Errorf("ToCode(-1) = %v, want Unknown", got)
	}
	if got := ToCode(aipstatus.Code(99)); got != grpccodes.Unknown {
		t.Errorf("ToCode(99) = %v, want Unknown", got)
	}
	if got := FromCode(grpccodes.Code(17)); got != aipstatus.CodeUnknown {
		t.Errorf("FromCode(17) = %v, want CodeUnknown", got)
	}
	if got := FromCode(grpccodes.Code(999)); got != aipstatus.CodeUnknown {
		t.Errorf("FromCode(999) = %v, want CodeUnknown", got)
	}
}

func TestStatusRoundTripAllDetails(t *testing.T) {
	futureQuota := int64(250)
	original := aipstatus.MustNew(
		aipstatus.CodeInvalidArgument,
		"Request validation failed.",
		aipstatus.ErrorInfo{
			Reason: "VALIDATION_FAILED",
			Domain: "library.googleapis.com",
			Metadata: map[string]string{
				"resource": "publishers/1/books/2",
			},
		},
		aipstatus.Options{
			Details: []aipstatus.Detail{
				aipstatus.BadRequest{
					FieldViolations: []aipstatus.FieldViolation{
						{
							Field:       "book.title",
							Description: "Title must not be empty.",
							Reason:      "TITLE_EMPTY",
							LocalizedMessage: &aipstatus.LocalizedMessage{
								Locale:  "en-US",
								Message: "Please enter a book title.",
							},
						},
					},
				},
				aipstatus.PreconditionFailure{
					Violations: []aipstatus.PreconditionViolation{
						{Type: "TOS", Subject: "users/1", Description: "Terms must be accepted."},
					},
				},
				aipstatus.QuotaFailure{
					Violations: []aipstatus.QuotaViolation{
						{
							Subject:          "project:123",
							Description:      "Daily limit exceeded.",
							APIService:       "library.googleapis.com",
							QuotaMetric:      "library.googleapis.com/writes",
							QuotaID:          "WritesPerDay",
							QuotaDimensions:  map[string]string{"region": "us-central1"},
							QuotaValue:       100,
							FutureQuotaValue: &futureQuota,
						},
					},
				},
				aipstatus.ResourceInfo{
					ResourceType: "library.googleapis.com/Book",
					ResourceName: "publishers/1/books/2",
					Owner:        "user:alice",
					Description:  "Book resource.",
				},
				aipstatus.RetryInfo{RetryDelay: 3*time.Second + 250*time.Millisecond},
				aipstatus.LocalizedMessage{Locale: "fr-FR", Message: "Requete invalide."},
				aipstatus.Help{
					Links: []aipstatus.HelpLink{
						{Description: "API docs", URL: "https://example.com/docs"},
					},
				},
				aipstatus.DebugInfo{
					StackEntries: []string{"frame1", "frame2"},
					Detail:       "trace context",
				},
				aipstatus.RequestInfo{
					RequestID:   "req-123",
					ServingData: "opaque-data",
				},
			},
		},
	)

	st, err := ToStatus(original)
	if err != nil {
		t.Fatalf("ToStatus() error = %v", err)
	}
	if st.Code() != grpccodes.InvalidArgument {
		t.Fatalf("Code = %v, want InvalidArgument", st.Code())
	}
	if len(st.Proto().GetDetails()) != 10 {
		t.Fatalf("len(Details) = %d, want 10", len(st.Proto().GetDetails()))
	}

	gotFromStatus, err := FromStatus(st)
	if err != nil {
		t.Fatalf("FromStatus() error = %v", err)
	}
	assertStatusEqual(t, original, gotFromStatus)

	wireErr := ToError(original)
	gotFromErr, err := FromError(wireErr)
	if err != nil {
		t.Fatalf("FromError() error = %v", err)
	}
	assertStatusEqual(t, original, gotFromErr)
}

func TestToStatusOptionsAndErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  *aipstatus.Error
	}{
		{"nil_error", nil},
		{"zero_value_error", &aipstatus.Error{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ToStatus(tc.err); !errors.Is(err, ErrInvalidStatus) {
				t.Fatalf("ToStatus() error = %v, want %v", err, ErrInvalidStatus)
			}
		})
	}

	withDebug := aipstatus.MustNew(
		aipstatus.CodeInternal,
		"Something failed.",
		aipstatus.ErrorInfo{Reason: "BACKEND_FAILED", Domain: "library.googleapis.com"},
		aipstatus.Options{
			Details: []aipstatus.Detail{
				aipstatus.DebugInfo{StackEntries: []string{"main.go:42"}, Detail: "secret stack"},
				aipstatus.RequestInfo{RequestID: "req-1"},
			},
		},
	)

	if _, err := ToStatus(withDebug, ToStatusOptions{}, ToStatusOptions{}); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("ToStatus(multiple opts) error = %v, want %v", err, ErrInvalidOption)
	}

	st, err := ToStatus(withDebug, ToStatusOptions{StripDebugInfo: true})
	if err != nil {
		t.Fatalf("ToStatus(StripDebugInfo) error = %v", err)
	}
	decoded, err := FromStatus(st)
	if err != nil {
		t.Fatalf("FromStatus() error = %v", err)
	}
	if _, hasDebug := aipstatus.DetailAs[aipstatus.DebugInfo](decoded); hasDebug {
		t.Fatalf("expected DebugInfo to be stripped")
	}
	reqInfo, hasReqInfo := aipstatus.DetailAs[aipstatus.RequestInfo](decoded)
	if !hasReqInfo || reqInfo.RequestID != "req-1" {
		t.Fatalf("RequestInfo = (%+v, %v), want req-1", reqInfo, hasReqInfo)
	}
}

type customGRPCStatusError struct {
	st  *grpcstatus.Status
	msg string
}

func (e customGRPCStatusError) Error() string {
	return e.msg
}

func (e customGRPCStatusError) GRPCStatus() *grpcstatus.Status {
	return e.st
}

func TestToError(t *testing.T) {
	if err := ToError(nil); err != nil {
		t.Fatalf("ToError(nil) = %v, want nil", err)
	}
	if err := ToError(nil, ErrorOptions{StripDebugInfo: true}); err != nil {
		t.Fatalf("ToError(nil, valid opt) = %v, want nil", err)
	}
	var typedNil *aipstatus.Error
	if decoded, err := FromError(ToError(typedNil)); err != nil || decoded.Code() != aipstatus.CodeInternal || decoded.ErrorInfo().Reason != ReasonInternal {
		t.Fatalf("ToError(typedNil) decoded = (%v, %v), want CodeInternal/%s", decoded, err, ReasonInternal)
	}

	invalidOptCases := []struct {
		name string
		err  error
		opts []ErrorOptions
	}{
		{"whitespace_domain_on_nil", nil, []ErrorOptions{{ErrorDomain: "bad domain"}}},
		{"whitespace_domain", errors.New("boom"), []ErrorOptions{{ErrorDomain: "bad domain"}}},
		{"multiple_opts", errors.New("boom"), []ErrorOptions{{}, {}}},
	}
	for _, tc := range invalidOptCases {
		t.Run("invalid_opt_"+tc.name, func(t *testing.T) {
			if err := ToError(tc.err, tc.opts...); !errors.Is(err, ErrInvalidOption) {
				t.Fatalf("ToError() error = %v, want %v", err, ErrInvalidOption)
			}
		})
	}

	t.Run("wrapped_aipstatus_with_strip_debug", func(t *testing.T) {
		orig := aipstatus.MustNew(
			aipstatus.CodeNotFound,
			"Book not found.",
			aipstatus.ErrorInfo{Reason: "BOOK_NOT_FOUND", Domain: "library.googleapis.com"},
			aipstatus.Options{Details: []aipstatus.Detail{aipstatus.DebugInfo{Detail: "internal trace"}}},
		)
		wireErr := ToError(fmt.Errorf("repo: %w", orig), ErrorOptions{StripDebugInfo: true})
		decoded, err := FromError(wireErr)
		if err != nil {
			t.Fatalf("FromError() error = %v", err)
		}
		if decoded.Code() != aipstatus.CodeNotFound || decoded.ErrorInfo().Reason != "BOOK_NOT_FOUND" {
			t.Fatalf("decoded = %v", decoded)
		}
		if _, hasDebug := aipstatus.DetailAs[aipstatus.DebugInfo](decoded); hasDebug {
			t.Fatalf("expected DebugInfo stripped")
		}
	})

	t.Run("preserves_grpc_status_and_clones_when_stripping_debug", func(t *testing.T) {
		pb := &statuspb.Status{
			Code:    int32(grpccodes.PermissionDenied),
			Message: "Access denied.",
			Details: []*anypb.Any{
				mustAny(t, &errdetails.ErrorInfo{Reason: "ACCESS_DENIED", Domain: "auth.googleapis.com"}),
				mustAny(t, &errdetails.DebugInfo{Detail: "sensitive stack", StackEntries: []string{"a.go:1"}}),
				mustAny(t, &errdetails.RequestInfo{RequestId: "req-9"}),
			},
		}
		origStatus := grpcstatus.FromProto(pb)
		origErr := origStatus.Err()

		preserved := ToError(origErr)
		gotPreserved, err := FromError(preserved)
		if err != nil {
			t.Fatalf("FromError(preserved) error = %v", err)
		}
		if _, ok := aipstatus.DetailAs[aipstatus.DebugInfo](gotPreserved); !ok {
			t.Fatalf("expected DebugInfo preserved by default")
		}

		stripped := ToError(origErr, ErrorOptions{StripDebugInfo: true})
		gotStripped, err := FromError(stripped)
		if err != nil {
			t.Fatalf("FromError(stripped) error = %v", err)
		}
		if _, ok := aipstatus.DetailAs[aipstatus.DebugInfo](gotStripped); ok {
			t.Fatalf("expected DebugInfo stripped from preserved status")
		}
		if reqInfo, ok := aipstatus.DetailAs[aipstatus.RequestInfo](gotStripped); !ok || reqInfo.RequestID != "req-9" {
			t.Fatalf("RequestInfo = (%+v, %v), want req-9", reqInfo, ok)
		}
		if len(origStatus.Proto().GetDetails()) != 3 {
			t.Fatalf("original status was mutated: len(Details) = %d, want 3", len(origStatus.Proto().GetDetails()))
		}
	})

	t.Run("disable_preserve_grpc_status", func(t *testing.T) {
		downstream := grpcstatus.Error(grpccodes.Unavailable, "secret downstream host 10.0.0.5")
		wireErr := ToError(downstream, ErrorOptions{DisablePreserveGRPCStatus: true, ErrorDomain: "edge.googleapis.com"})
		decoded, err := FromError(wireErr)
		if err != nil {
			t.Fatalf("FromError() error = %v", err)
		}
		if decoded.Code() != aipstatus.CodeInternal || decoded.ErrorInfo().Reason != ReasonInternal || decoded.ErrorInfo().Domain != "edge.googleapis.com" {
			t.Fatalf("decoded = %v", decoded)
		}
		if strings.Contains(decoded.Message(), "10.0.0.5") {
			t.Fatalf("message leaked downstream error: %q", decoded.Message())
		}
	})

	t.Run("rejects_ok_out_of_range_and_nil_custom_grpc_status", func(t *testing.T) {
		badCases := []struct {
			name string
			err  error
		}{
			{"ok_status", customGRPCStatusError{st: grpcstatus.New(grpccodes.OK, "fake ok"), msg: "secret-ok-msg"}},
			{"out_of_range_code", customGRPCStatusError{st: grpcstatus.New(grpccodes.Code(99), "bogus"), msg: "secret-oor-msg"}},
			{"nil_grpc_status", customGRPCStatusError{st: nil, msg: "secret-nil-msg"}},
		}
		for _, tc := range badCases {
			t.Run(tc.name, func(t *testing.T) {
				wireErr := ToError(tc.err)
				if wireErr == nil {
					t.Fatalf("ToError() returned nil for non-nil error")
				}
				decoded, err := FromError(wireErr)
				if err != nil {
					t.Fatalf("FromError() error = %v", err)
				}
				if decoded.Code() != aipstatus.CodeInternal || decoded.ErrorInfo().Reason != ReasonInternal {
					t.Fatalf("decoded = %v, want INTERNAL/%s", decoded, ReasonInternal)
				}
				if strings.Contains(decoded.Message(), "secret") {
					t.Fatalf("message leaked internal text: %q", decoded.Message())
				}
			})
		}
	})

	t.Run("fallback_defaults_and_custom_mapper", func(t *testing.T) {
		defaultCases := []struct {
			name       string
			err        error
			wantCode   aipstatus.Code
			wantReason string
		}{
			{"canceled", fmt.Errorf("op: %w", context.Canceled), aipstatus.CodeCancelled, ReasonCancelled},
			{"deadline_exceeded", fmt.Errorf("op: %w", context.DeadlineExceeded), aipstatus.CodeDeadlineExceeded, ReasonDeadlineExceeded},
			{"opaque_error", errors.New("db password leaked"), aipstatus.CodeInternal, ReasonInternal},
		}
		for _, tc := range defaultCases {
			t.Run(tc.name, func(t *testing.T) {
				wireErr := ToError(tc.err, ErrorOptions{ErrorDomain: "svc.googleapis.com"})
				decoded, err := FromError(wireErr)
				if err != nil {
					t.Fatalf("FromError() error = %v", err)
				}
				if decoded.Code() != tc.wantCode {
					t.Errorf("Code = %v, want %v", decoded.Code(), tc.wantCode)
				}
				info := decoded.ErrorInfo()
				if info.Reason != tc.wantReason || info.Domain != "svc.googleapis.com" {
					t.Errorf("ErrorInfo = %+v, want reason=%s domain=svc.googleapis.com", info, tc.wantReason)
				}
				if strings.Contains(decoded.Message(), "password") {
					t.Errorf("message leaked opaque error: %q", decoded.Message())
				}
			})
		}

		mappedErr := ToError(errors.New("custom"), ErrorOptions{
			StripDebugInfo: true,
			FallbackMapper: func(error) *aipstatus.Error {
				return aipstatus.MustNew(
					aipstatus.CodeUnavailable,
					"Try again later.",
					aipstatus.ErrorInfo{Reason: "OVERLOADED", Domain: "svc.googleapis.com"},
					aipstatus.Options{Details: []aipstatus.Detail{aipstatus.DebugInfo{Detail: "drop me"}}},
				)
			},
		})
		decoded, err := FromError(mappedErr)
		if err != nil {
			t.Fatalf("FromError(mapped) error = %v", err)
		}
		if decoded.Code() != aipstatus.CodeUnavailable || decoded.ErrorInfo().Reason != "OVERLOADED" {
			t.Fatalf("decoded = %v", decoded)
		}
		if _, hasDebug := aipstatus.DetailAs[aipstatus.DebugInfo](decoded); hasDebug {
			t.Fatalf("expected DebugInfo stripped from mapped error")
		}

		nilMapped := ToError(errors.New("secret"), ErrorOptions{
			FallbackMapper: func(error) *aipstatus.Error { return nil },
		})
		decodedNil, err := FromError(nilMapped)
		if err != nil {
			t.Fatalf("FromError(nilMapped) error = %v", err)
		}
		if decodedNil.Code() != aipstatus.CodeInternal || strings.Contains(decodedNil.Message(), "secret") {
			t.Fatalf("decodedNil = %v", decodedNil)
		}

		zeroMapped := ToError(errors.New("secret"), ErrorOptions{
			FallbackMapper: func(error) *aipstatus.Error { return &aipstatus.Error{} },
		})
		decodedZero, err := FromError(zeroMapped)
		if err != nil {
			t.Fatalf("FromError(zeroMapped) error = %v", err)
		}
		if decodedZero.Code() != aipstatus.CodeInternal {
			t.Fatalf("decodedZero = %v", decodedZero)
		}
	})
}

func TestFromStatusAndFromErrorErrors(t *testing.T) {
	if _, err := FromStatus(nil); !errors.Is(err, ErrInvalidStatus) {
		t.Fatalf("FromStatus(nil) error = %v, want %v", err, ErrInvalidStatus)
	}
	if _, err := FromStatus(nil, DecodeErrorOptions{}, DecodeErrorOptions{}); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("FromStatus(multiple opts) error = %v, want %v", err, ErrInvalidOption)
	}
	if _, err := FromError(nil); !errors.Is(err, ErrInvalidStatus) {
		t.Fatalf("FromError(nil) error = %v, want %v", err, ErrInvalidStatus)
	}
	if _, err := FromError(nil, DecodeErrorOptions{}, DecodeErrorOptions{}); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("FromError(multiple opts) error = %v, want %v", err, ErrInvalidOption)
	}
	if _, err := FromError(errors.New("not grpc")); !errors.Is(err, ErrInvalidStatus) {
		t.Fatalf("FromError(plain) error = %v, want %v", err, ErrInvalidStatus)
	}
	var typedNil *aipstatus.Error
	if _, err := FromError(typedNil); !errors.Is(err, ErrInvalidStatus) {
		t.Fatalf("FromError(typedNil) error = %v, want %v", err, ErrInvalidStatus)
	}

	errInfoAny := mustAny(t, &errdetails.ErrorInfo{Reason: "INVALID_BOOK", Domain: "library.googleapis.com"})
	unknownAny := mustAny(t, &emptypb.Empty{})

	cases := []struct {
		name          string
		pb            *statuspb.Status
		opts          []DecodeErrorOptions
		wantErr       error
		wantProtoErr  error
		wantSucceeded bool
	}{
		{
			name:         "ok_code",
			pb:           &statuspb.Status{Code: int32(grpccodes.OK), Message: "ok", Details: []*anypb.Any{errInfoAny}},
			wantErr:      ErrInvalidStatus,
			wantProtoErr: aipproto.ErrInvalidStatus,
		},
		{
			name:         "out_of_range_code",
			pb:           &statuspb.Status{Code: 99, Message: "bad", Details: []*anypb.Any{errInfoAny}},
			wantErr:      ErrInvalidStatus,
			wantProtoErr: aipproto.ErrInvalidStatus,
		},
		{
			name:         "missing_error_info",
			pb:           &statuspb.Status{Code: int32(grpccodes.NotFound), Message: "not found"},
			wantErr:      ErrMissingErrorInfo,
			wantProtoErr: aipproto.ErrMissingErrorInfo,
		},
		{
			name:         "unsupported_detail",
			pb:           &statuspb.Status{Code: int32(grpccodes.InvalidArgument), Message: "bad", Details: []*anypb.Any{errInfoAny, unknownAny}},
			wantErr:      ErrUnsupportedDetail,
			wantProtoErr: aipproto.ErrUnsupportedDetail,
		},
		{
			name:          "ignore_unknown_detail",
			pb:            &statuspb.Status{Code: int32(grpccodes.InvalidArgument), Message: "bad", Details: []*anypb.Any{errInfoAny, unknownAny}},
			opts:          []DecodeErrorOptions{{IgnoreUnknownDetails: true}},
			wantSucceeded: true,
		},
		{
			name:         "duplicate_unknown_detail_still_rejected",
			pb:           &statuspb.Status{Code: int32(grpccodes.InvalidArgument), Message: "bad", Details: []*anypb.Any{errInfoAny, unknownAny, unknownAny}},
			opts:         []DecodeErrorOptions{{IgnoreUnknownDetails: true}},
			wantErr:      ErrDuplicateDetail,
			wantProtoErr: aipproto.ErrDuplicateDetail,
		},
		{
			name:         "duplicate_error_info",
			pb:           &statuspb.Status{Code: int32(grpccodes.InvalidArgument), Message: "bad", Details: []*anypb.Any{errInfoAny, errInfoAny}},
			wantErr:      ErrDuplicateDetail,
			wantProtoErr: aipproto.ErrDuplicateDetail,
		},
		{
			name:    "empty_message_rejected_by_default",
			pb:      &statuspb.Status{Code: int32(grpccodes.InvalidArgument), Message: "", Details: []*anypb.Any{errInfoAny}},
			wantErr: aipstatus.ErrInvalidMessage,
		},
		{
			name:          "empty_message_allowed_with_status_option",
			pb:            &statuspb.Status{Code: int32(grpccodes.InvalidArgument), Message: "", Details: []*anypb.Any{errInfoAny}},
			opts:          []DecodeErrorOptions{{StatusOptions: aipstatus.Options{AllowEmptyMessage: true}}},
			wantSucceeded: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := grpcstatus.FromProto(tc.pb)
			got, err := FromStatus(st, tc.opts...)
			if tc.wantSucceeded {
				if err != nil {
					t.Fatalf("FromStatus() error = %v", err)
				}
				if got == nil {
					t.Fatalf("FromStatus() returned nil")
				}
				if wrappedGot, wrapErr := FromError(fmt.Errorf("rpc: %w", st.Err()), tc.opts...); wrapErr != nil || wrappedGot.Code() != got.Code() {
					t.Fatalf("FromError(wrapped) = (%v, %v), want code %v", wrappedGot, wrapErr, got.Code())
				}
				return
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("FromStatus() error = %v, want %v", err, tc.wantErr)
			}
			if tc.wantProtoErr != nil && !errors.Is(err, tc.wantProtoErr) {
				t.Fatalf("FromStatus() error = %v, want wrapped %v", err, tc.wantProtoErr)
			}
		})
	}
}

func assertStatusEqual(t *testing.T, want, got *aipstatus.Error) {
	t.Helper()
	if got.Code() != want.Code() {
		t.Errorf("Code = %v, want %v", got.Code(), want.Code())
	}
	if got.Message() != want.Message() {
		t.Errorf("Message = %q, want %q", got.Message(), want.Message())
	}
	var wantDetails, gotDetails []aipstatus.Detail
	for d := range want.Details() {
		wantDetails = append(wantDetails, d)
	}
	for d := range got.Details() {
		gotDetails = append(gotDetails, d)
	}
	if diff := cmp.Diff(wantDetails, gotDetails); diff != "" {
		t.Errorf("details mismatch (-want +got):\n%s", diff)
	}
}

func mustAny(t *testing.T, msg proto.Message) *anypb.Any {
	t.Helper()
	a, err := anypb.New(msg)
	if err != nil {
		t.Fatalf("anypb.New(%T) error = %v", msg, err)
	}
	return a
}

func TestToErrorDefaultErrorDomain(t *testing.T) {
	t.Run("invalid default error domain returns ErrInvalidOption", func(t *testing.T) {
		for _, bad := range []string{"bad domain", "bad\tdomain", "café.example.com"} {
			if err := ToError(errors.New("boom"), ErrorOptions{DefaultErrorDomain: bad}); !errors.Is(err, ErrInvalidOption) {
				t.Fatalf("ToError(bad=%q) = %v, want %v", bad, err, ErrInvalidOption)
			}
		}
	})

	_, defaultFieldErr := fields.Parse("title..bad")
	explicitStatusErr := aipstatus.MustNew(
		aipstatus.CodeNotFound,
		"Book not found.",
		aipstatus.ErrorInfo{Reason: "BOOK_NOT_FOUND", Domain: "billing.example.com"},
	)

	tests := []struct {
		name       string
		err        error
		opts       []ErrorOptions
		wantDomain string
		wantCode   aipstatus.Code
	}{
		{
			name:       "rewrites core library default domain",
			err:        defaultFieldErr,
			opts:       []ErrorOptions{{DefaultErrorDomain: "library.example.com"}},
			wantDomain: "library.example.com",
			wantCode:   aipstatus.CodeInvalidArgument,
		},
		{
			name:       "preserves explicit caller domain",
			err:        explicitStatusErr,
			opts:       []ErrorOptions{{DefaultErrorDomain: "library.example.com"}},
			wantDomain: "billing.example.com",
			wantCode:   aipstatus.CodeNotFound,
		},
		{
			name:       "applies to fallback internal error",
			err:        errors.New("secret failure"),
			opts:       []ErrorOptions{{DefaultErrorDomain: "library.example.com"}},
			wantDomain: "library.example.com",
			wantCode:   aipstatus.CodeInternal,
		},
		{
			name:       "applies to fallback cancelled error",
			err:        context.Canceled,
			opts:       []ErrorOptions{{DefaultErrorDomain: "library.example.com"}},
			wantDomain: "library.example.com",
			wantCode:   aipstatus.CodeCancelled,
		},
		{
			name:       "applies to fallback deadline error",
			err:        context.DeadlineExceeded,
			opts:       []ErrorOptions{{DefaultErrorDomain: "library.example.com"}},
			wantDomain: "library.example.com",
			wantCode:   aipstatus.CodeDeadlineExceeded,
		},
		{
			name:       "ErrorDomain takes precedence over DefaultErrorDomain for fallback",
			err:        errors.New("secret failure"),
			opts:       []ErrorOptions{{DefaultErrorDomain: "default.example.com", ErrorDomain: "explicit.example.com"}},
			wantDomain: "explicit.example.com",
			wantCode:   aipstatus.CodeInternal,
		},
		{
			name: "rewrites default domain produced by fallback mapper",
			err:  errors.New("opaque"),
			opts: []ErrorOptions{
				{
					DefaultErrorDomain: "library.example.com",
					FallbackMapper: func(error) *aipstatus.Error {
						return aipstatus.MustNew(
							aipstatus.CodeUnavailable,
							"Try again.",
							aipstatus.ErrorInfo{Reason: "UNAVAILABLE", Domain: DefaultErrorDomain},
						)
					},
				},
			},
			wantDomain: "library.example.com",
			wantCode:   aipstatus.CodeUnavailable,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wireErr := ToError(tt.err, tt.opts...)
			decoded, err := FromError(wireErr)
			if err != nil {
				t.Fatalf("FromError() error = %v", err)
			}
			if decoded.Code() != tt.wantCode || decoded.ErrorInfo().Domain != tt.wantDomain {
				t.Errorf("decoded = (%v, %q), want (%v, %q)", decoded.Code(), decoded.ErrorInfo().Domain, tt.wantCode, tt.wantDomain)
			}
		})
	}

	t.Run("leaves raw gRPC status errors untouched", func(t *testing.T) {
		raw := grpcstatus.Error(grpccodes.FailedPrecondition, "raw grpc error")
		wireErr := ToError(raw, ErrorOptions{DefaultErrorDomain: "library.example.com"})
		st, ok := grpcstatus.FromError(wireErr)
		if !ok || st.Code() != grpccodes.FailedPrecondition || st.Message() != "raw grpc error" || len(st.Proto().GetDetails()) != 0 {
			t.Fatalf("raw gRPC status was altered: %v", wireErr)
		}
	})
}

func BenchmarkToStatus(b *testing.B) {
	statusErr := aipstatus.MustNew(
		aipstatus.CodeInvalidArgument,
		"Invalid book title.",
		aipstatus.ErrorInfo{
			Reason:   "INVALID_TITLE",
			Domain:   "library.googleapis.com",
			Metadata: map[string]string{"field": "title"},
		},
		aipstatus.Options{
			Details: []aipstatus.Detail{
				aipstatus.BadRequest{
					FieldViolations: []aipstatus.FieldViolation{
						{Field: "title", Description: "Title must not be empty.", Reason: "TITLE_EMPTY"},
					},
				},
			},
		},
	)
	b.ReportAllocs()
	for b.Loop() {
		st, err := ToStatus(statusErr)
		if err != nil || st == nil {
			b.Fatalf("ToStatus() = (%v, %v)", st, err)
		}
	}
}

func BenchmarkFromStatus(b *testing.B) {
	statusErr := aipstatus.MustNew(
		aipstatus.CodeInvalidArgument,
		"Invalid book title.",
		aipstatus.ErrorInfo{
			Reason:   "INVALID_TITLE",
			Domain:   "library.googleapis.com",
			Metadata: map[string]string{"field": "title"},
		},
		aipstatus.Options{
			Details: []aipstatus.Detail{
				aipstatus.BadRequest{
					FieldViolations: []aipstatus.FieldViolation{
						{Field: "title", Description: "Title must not be empty.", Reason: "TITLE_EMPTY"},
					},
				},
			},
		},
	)
	st, err := ToStatus(statusErr)
	if err != nil {
		b.Fatalf("ToStatus() error = %v", err)
	}
	b.ReportAllocs()
	for b.Loop() {
		got, err := FromStatus(st)
		if err != nil || got == nil {
			b.Fatalf("FromStatus() = (%v, %v)", got, err)
		}
	}
}

func BenchmarkToError(b *testing.B) {
	statusErr := aipstatus.MustNew(
		aipstatus.CodeNotFound,
		"Book not found.",
		aipstatus.ErrorInfo{Reason: "BOOK_NOT_FOUND", Domain: "library.googleapis.com"},
	)
	b.ReportAllocs()
	for b.Loop() {
		if err := ToError(statusErr); err == nil {
			b.Fatal("ToError() returned nil")
		}
	}
}
