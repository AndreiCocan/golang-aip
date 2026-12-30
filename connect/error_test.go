package aipconnect

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"
	"github.com/google/go-cmp/cmp"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	statuspb "google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/fields"
	aipproto "github.com/AndreiCocan/golang-aip/proto"
)

func TestCodeConversion(t *testing.T) {
	pairs := []struct {
		aip aipstatus.Code
		con connect.Code
	}{
		{aipstatus.CodeCancelled, connect.CodeCanceled},
		{aipstatus.CodeUnknown, connect.CodeUnknown},
		{aipstatus.CodeInvalidArgument, connect.CodeInvalidArgument},
		{aipstatus.CodeDeadlineExceeded, connect.CodeDeadlineExceeded},
		{aipstatus.CodeNotFound, connect.CodeNotFound},
		{aipstatus.CodeAlreadyExists, connect.CodeAlreadyExists},
		{aipstatus.CodePermissionDenied, connect.CodePermissionDenied},
		{aipstatus.CodeResourceExhausted, connect.CodeResourceExhausted},
		{aipstatus.CodeFailedPrecondition, connect.CodeFailedPrecondition},
		{aipstatus.CodeAborted, connect.CodeAborted},
		{aipstatus.CodeOutOfRange, connect.CodeOutOfRange},
		{aipstatus.CodeUnimplemented, connect.CodeUnimplemented},
		{aipstatus.CodeInternal, connect.CodeInternal},
		{aipstatus.CodeUnavailable, connect.CodeUnavailable},
		{aipstatus.CodeDataLoss, connect.CodeDataLoss},
		{aipstatus.CodeUnauthenticated, connect.CodeUnauthenticated},
	}

	for _, p := range pairs {
		gotCon, ok := ToCode(p.aip)
		if !ok || gotCon != p.con {
			t.Errorf("ToCode(%v) = (%v, %v), want (%v, true)", p.aip, gotCon, ok, p.con)
		}
		gotAIP, ok := FromCode(p.con)
		if !ok || gotAIP != p.aip {
			t.Errorf("FromCode(%v) = (%v, %v), want (%v, true)", p.con, gotAIP, ok, p.aip)
		}
	}

	for _, invalidAIP := range []aipstatus.Code{aipstatus.CodeOK, -1, 17, 99} {
		if got, ok := ToCode(invalidAIP); ok || got != 0 {
			t.Errorf("ToCode(%v) = (%v, %v), want (0, false)", invalidAIP, got, ok)
		}
	}
	for _, invalidCon := range []connect.Code{0, 17, 99} {
		if got, ok := FromCode(invalidCon); ok || got != aipstatus.CodeOK {
			t.Errorf("FromCode(%v) = (%v, %v), want (OK, false)", invalidCon, got, ok)
		}
	}
}

func TestToErrorOptionValidation(t *testing.T) {
	validErr := errors.New("boom")
	tests := []struct {
		name string
		err  error
		opts []ErrorOptions
	}{
		{"nil error", nil, nil},
		{"space in domain", validErr, []ErrorOptions{{ErrorDomain: "bad domain"}}},
		{"control char in domain", validErr, []ErrorOptions{{ErrorDomain: "bad\ndomain"}}},
		{"non-ascii domain", validErr, []ErrorOptions{{ErrorDomain: "café.example.com"}}},
		{"multiple option structs", validErr, []ErrorOptions{{}, {}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ToError(tt.err, tt.opts...)
			if !errors.Is(err, ErrInvalidOption) || got != nil {
				t.Fatalf("ToError() = (%v, %v), want (nil, %v)", got, err, ErrInvalidOption)
			}
		})
	}
}

func fullTestStatusError(t *testing.T) *aipstatus.Error {
	t.Helper()
	future := int64(200)
	return aipstatus.MustNew(
		aipstatus.CodeResourceExhausted,
		"Quota exceeded for tenant.",
		aipstatus.ErrorInfo{
			Reason:   "QUOTA_EXCEEDED",
			Domain:   "library.googleapis.com",
			Metadata: map[string]string{"tenant": "acme", "region": "us-east1"},
		},
		aipstatus.Options{
			Details: []aipstatus.Detail{
				aipstatus.BadRequest{
					FieldViolations: []aipstatus.FieldViolation{
						{
							Field:       "book.title",
							Description: "Title must not be empty.",
							Reason:      "REQUIRED_FIELD",
							LocalizedMessage: &aipstatus.LocalizedMessage{
								Locale:  "en-US",
								Message: "Please enter a title.",
							},
						},
					},
				},
				aipstatus.PreconditionFailure{
					Violations: []aipstatus.PreconditionViolation{
						{Type: "TOS", Subject: "users/1", Description: "Terms not accepted."},
					},
				},
				aipstatus.QuotaFailure{
					Violations: []aipstatus.QuotaViolation{
						{
							Subject:          "project:123",
							Description:      "Daily limit reached.",
							APIService:       "library.googleapis.com",
							QuotaMetric:      "library.googleapis.com/writes",
							QuotaID:          "WritesPerDay",
							QuotaDimensions:  map[string]string{"region": "us-east1"},
							QuotaValue:       100,
							FutureQuotaValue: &future,
						},
					},
				},
				aipstatus.ResourceInfo{
					ResourceType: "library.googleapis.com/Book",
					ResourceName: "shelves/1/books/2",
					Owner:        "user:alice@example.com",
					Description:  "Book resource.",
				},
				aipstatus.RetryInfo{RetryDelay: 2500 * time.Millisecond},
				aipstatus.LocalizedMessage{Locale: "fr-FR", Message: "Quota dépassé."},
				aipstatus.Help{
					Links: []aipstatus.HelpLink{
						{Description: "Quota docs", URL: "https://example.com/docs/quota"},
					},
				},
				aipstatus.DebugInfo{
					StackEntries: []string{"main.go:42", "handler.go:19"},
					Detail:       "internal trace",
				},
				aipstatus.RequestInfo{
					RequestID:   "req-123",
					ServingData: "cell-a",
				},
			},
		},
	)
}

func collectDetails(err *aipstatus.Error) []aipstatus.Detail {
	return slices.Collect(err.Details())
}

func TestToErrorAndFromErrorAllDetailsRoundTrip(t *testing.T) {
	orig := fullTestStatusError(t)

	cerr, err := ToError(orig, ErrorOptions{})
	if err != nil {
		t.Fatalf("ToError() error = %v", err)
	}
	if cerr.IsRemote() {
		t.Fatalf("ToError() must produce local *connect.Error, got remote")
	}
	if cerr.Code() != connect.CodeResourceExhausted {
		t.Fatalf("Code() = %v, want resource_exhausted", cerr.Code())
	}
	if cerr.Message() != orig.Message() {
		t.Fatalf("Message() = %q, want %q", cerr.Message(), orig.Message())
	}

	rawDetails := cerr.Details()
	if len(rawDetails) != 10 {
		t.Fatalf("len(Details()) = %d, want 10", len(rawDetails))
	}
	for i, d := range rawDetails {
		if strings.Contains(d.Type, "/") {
			t.Errorf("detail[%d].Type = %q, want unprefixed protobuf full name", i, d.Type)
		}
		if len(d.Debug) != 0 {
			t.Errorf("detail[%d].Debug = %q, want empty", i, d.Debug)
		}
	}
	if rawDetails[0].Type != "google.rpc.ErrorInfo" {
		t.Errorf("detail[0].Type = %q, want google.rpc.ErrorInfo", rawDetails[0].Type)
	}

	decoded, err := FromError(cerr)
	if err != nil {
		t.Fatalf("FromError() error = %v", err)
	}
	if decoded.Code() != orig.Code() || decoded.Message() != orig.Message() {
		t.Fatalf("decoded = (%v, %q), want (%v, %q)", decoded.Code(), decoded.Message(), orig.Code(), orig.Message())
	}
	if diff := cmp.Diff(collectDetails(orig), collectDetails(decoded)); diff != "" {
		t.Fatalf("details mismatch (-want +got):\n%s", diff)
	}

	vanguardAny := make([]*anypb.Any, len(rawDetails))
	for i, d := range rawDetails {
		vanguardAny[i] = connectproto.ErrorDetailToAny(d)
	}
	wireStatus := &statuspb.Status{
		Code:    int32(orig.Code()),
		Message: cerr.Message(),
		Details: vanguardAny,
	}
	rawWire, err := proto.Marshal(wireStatus)
	if err != nil {
		t.Fatalf("proto.Marshal(Status) error = %v", err)
	}
	var roundTripped statuspb.Status
	if err := proto.Unmarshal(rawWire, &roundTripped); err != nil {
		t.Fatalf("proto.Unmarshal(Status) error = %v", err)
	}
	viaProto, err := aipproto.FromStatus(&roundTripped)
	if err != nil {
		t.Fatalf("aipproto.FromStatus() error = %v", err)
	}
	if diff := cmp.Diff(collectDetails(orig), collectDetails(viaProto)); diff != "" {
		t.Fatalf("Vanguard google.rpc.Status round-trip mismatch (-want +got):\n%s", diff)
	}
}

func TestToErrorStripDebugInfo(t *testing.T) {
	orig := fullTestStatusError(t)

	cerr, err := ToError(orig, ErrorOptions{StripDebugInfo: true})
	if err != nil {
		t.Fatalf("ToError() error = %v", err)
	}
	decoded, err := FromError(cerr)
	if err != nil {
		t.Fatalf("FromError() error = %v", err)
	}
	if _, ok := aipstatus.DetailAs[aipstatus.DebugInfo](decoded); ok {
		t.Fatalf("expected DebugInfo to be stripped")
	}
	if len(collectDetails(decoded)) != 9 {
		t.Fatalf("len(details) = %d, want 9", len(collectDetails(decoded)))
	}
}

func TestToErrorRemoteSecurityGuard(t *testing.T) {
	innerStatus := aipstatus.MustNew(
		aipstatus.CodePermissionDenied,
		"Downstream secret message.",
		aipstatus.ErrorInfo{Reason: "DOWNSTREAM_DENIED", Domain: "downstream.internal"},
	)

	tests := []struct {
		name string
		err  error
	}{
		{
			name: "plain remote error",
			err:  connect.NewError(connect.CodePermissionDenied, "secret downstream detail").WithRemote(),
		},
		{
			name: "remote error wrapping context.Canceled",
			err:  connect.NewError(connect.CodeCanceled, "downstream canceled").WithCause(context.Canceled).WithRemote(),
		},
		{
			name: "remote error wrapping context.DeadlineExceeded",
			err:  connect.NewError(connect.CodeDeadlineExceeded, "downstream timeout").WithCause(context.DeadlineExceeded).WithRemote(),
		},
		{
			name: "remote error wrapping aipstatus.Error",
			err:  connect.NewError(connect.CodePermissionDenied, "downstream").WithCause(innerStatus).WithRemote(),
		},
		{
			name: "wrapped remote error",
			err:  fmt.Errorf("calling billing service: %w", connect.NewError(connect.CodeNotFound, "internal id 42").WithRemote()),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cerr, err := ToError(tt.err, ErrorOptions{ErrorDomain: "edge.example.com"})
			if err != nil {
				t.Fatalf("ToError() error = %v", err)
			}
			if cerr.IsRemote() {
				t.Fatalf("returned error must not be marked remote")
			}
			if cerr.Code() != connect.CodeInternal {
				t.Errorf("Code() = %v, want internal", cerr.Code())
			}
			if cerr.Message() != "Internal server error." {
				t.Errorf("Message() = %q, want generic internal message", cerr.Message())
			}
			if !errors.Is(cerr, tt.err) {
				t.Errorf("expected raw error in local cause")
			}
			decoded, err := FromError(cerr)
			if err != nil {
				t.Fatalf("FromError() error = %v", err)
			}
			wantInfo := aipstatus.ErrorInfo{Reason: ReasonInternal, Domain: "edge.example.com"}
			if diff := cmp.Diff(wantInfo, decoded.ErrorInfo()); diff != "" {
				t.Errorf("ErrorInfo mismatch (-want +got):\n%s", diff)
			}
		})
	}

	t.Run("intentional outer aipstatus.Error wrapping remote error succeeds", func(t *testing.T) {
		remote := connect.NewError(connect.CodeUnavailable, "downstream down").WithRemote()
		outer := aipstatus.MustNew(
			aipstatus.CodeUnavailable,
			"Upstream dependency unavailable.",
			aipstatus.ErrorInfo{Reason: "UPSTREAM_UNAVAILABLE", Domain: "edge.example.com"},
			aipstatus.Options{Cause: remote},
		)
		wrapped := fmt.Errorf("rpc failed: %w", outer)

		cerr, err := ToError(wrapped)
		if err != nil {
			t.Fatalf("ToError() error = %v", err)
		}
		if cerr.Code() != connect.CodeUnavailable {
			t.Fatalf("Code() = %v, want unavailable", cerr.Code())
		}
		if !errors.Is(cerr, remote) {
			t.Errorf("expected remote cause preserved locally")
		}
		decoded, err := FromError(cerr)
		if err != nil {
			t.Fatalf("FromError() error = %v", err)
		}
		if decoded.ErrorInfo().Reason != "UPSTREAM_UNAVAILABLE" {
			t.Errorf("Reason = %q, want UPSTREAM_UNAVAILABLE", decoded.ErrorInfo().Reason)
		}
	})

	t.Run("remote error with fallback mapper", func(t *testing.T) {
		remote := connect.NewError(connect.CodeUnavailable, "downstream down").WithRemote()
		mapper := func(err error) *aipstatus.Error {
			if connect.CodeOf(err) == connect.CodeUnavailable {
				return aipstatus.MustNew(
					aipstatus.CodeUnavailable,
					"Try again shortly.",
					aipstatus.ErrorInfo{Reason: "DEPENDENCY_UNAVAILABLE", Domain: "edge.example.com"},
				)
			}
			return nil
		}
		cerr, err := ToError(remote, ErrorOptions{FallbackMapper: mapper})
		if err != nil {
			t.Fatalf("ToError() error = %v", err)
		}
		if cerr.Code() != connect.CodeUnavailable || cerr.Message() != "Try again shortly." {
			t.Fatalf("got (%v, %q), want (unavailable, Try again shortly.)", cerr.Code(), cerr.Message())
		}
		if !errors.Is(cerr, remote) {
			t.Errorf("expected raw remote error in cause when mapper omitted cause")
		}
	})
}

func TestToErrorLocalConnectError(t *testing.T) {
	infoDetail, err := connectproto.NewErrorDetail(&errdetails.ErrorInfo{
		Reason: "LOCAL_REASON",
		Domain: "local.example.com",
	})
	if err != nil {
		t.Fatalf("NewErrorDetail(ErrorInfo) error = %v", err)
	}
	debugDetail, err := connectproto.NewErrorDetail(&errdetails.DebugInfo{
		Detail: "stack trace",
	})
	if err != nil {
		t.Fatalf("NewErrorDetail(DebugInfo) error = %v", err)
	}
	prefixedDebug := &connect.ErrorDetail{
		Type:  "type.googleapis.com/google.rpc.DebugInfo",
		Value: debugDetail.Value,
	}
	cause := errors.New("local cause")

	t.Run("preserves local connect error by default", func(t *testing.T) {
		local := connect.NewError(connect.CodeNotFound, "Book not found.").
			WithDetail(infoDetail).
			WithDetail(debugDetail).
			WithCause(cause)

		got, err := ToError(local)
		if err != nil {
			t.Fatalf("ToError() error = %v", err)
		}
		if got != local {
			t.Fatalf("expected local *connect.Error to be preserved verbatim")
		}
	})

	t.Run("strips DebugInfo from preserved local connect error", func(t *testing.T) {
		local := connect.NewError(connect.CodeNotFound, "Book not found.").
			WithDetail(infoDetail).
			WithDetail(debugDetail).
			WithDetail(prefixedDebug).
			WithCause(cause)

		got, err := ToError(local, ErrorOptions{StripDebugInfo: true})
		if err != nil {
			t.Fatalf("ToError() error = %v", err)
		}
		if got.Code() != connect.CodeNotFound || got.Message() != "Book not found." {
			t.Fatalf("got (%v, %q)", got.Code(), got.Message())
		}
		if len(got.Details()) != 1 || got.Details()[0].Type != "google.rpc.ErrorInfo" {
			t.Fatalf("Details() = %v, want only ErrorInfo", got.Details())
		}
		if !errors.Is(got, cause) {
			t.Errorf("expected local cause preserved after stripping DebugInfo")
		}

		noDebug := connect.NewError(connect.CodeNotFound, "No debug.").WithDetail(infoDetail)
		gotSame, err := ToError(noDebug, ErrorOptions{StripDebugInfo: true})
		if err != nil {
			t.Fatalf("ToError(noDebug) error = %v", err)
		}
		if gotSame != noDebug {
			t.Errorf("expected unchanged pointer when no DebugInfo present")
		}
	})

	t.Run("DisablePreserveConnectError maps local connect error via fallback", func(t *testing.T) {
		local := connect.NewError(connect.CodeNotFound, "raw local message")
		got, err := ToError(local, ErrorOptions{DisablePreserveConnectError: true, ErrorDomain: "api.example.com"})
		if err != nil {
			t.Fatalf("ToError() error = %v", err)
		}
		if got.Code() != connect.CodeInternal || got.Message() != "Internal server error." {
			t.Fatalf("got (%v, %q), want safe internal error", got.Code(), got.Message())
		}
		if !errors.Is(got, local) {
			t.Errorf("expected local error in cause")
		}
		decoded, err := FromError(got)
		if err != nil {
			t.Fatalf("FromError() error = %v", err)
		}
		if decoded.ErrorInfo().Reason != ReasonInternal || decoded.ErrorInfo().Domain != "api.example.com" {
			t.Errorf("ErrorInfo = %+v", decoded.ErrorInfo())
		}
	})
}

func TestToErrorFallbacks(t *testing.T) {
	var typedNilConnect *connect.Error
	var typedNilStatus *aipstatus.Error
	uninitStatus := &aipstatus.Error{}

	tests := []struct {
		name       string
		err        error
		wantCode   connect.Code
		wantReason string
		wantMsg    string
	}{
		{"context.Canceled", fmt.Errorf("aborted: %w", context.Canceled), connect.CodeCanceled, ReasonCancelled, "Request was cancelled."},
		{"context.DeadlineExceeded", fmt.Errorf("slow: %w", context.DeadlineExceeded), connect.CodeDeadlineExceeded, ReasonDeadlineExceeded, "Request deadline exceeded."},
		{"generic error", errors.New("sql: secret connection string"), connect.CodeInternal, ReasonInternal, "Internal server error."},
		{"typed nil connect error", typedNilConnect, connect.CodeInternal, ReasonInternal, "Internal server error."},
		{"typed nil status error", typedNilStatus, connect.CodeInternal, ReasonInternal, "Internal server error."},
		{"uninitialized status error", uninitStatus, connect.CodeInternal, ReasonInternal, "Internal server error."},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cerr, err := ToError(tt.err)
			if err != nil {
				t.Fatalf("ToError() error = %v", err)
			}
			if cerr.Code() != tt.wantCode || cerr.Message() != tt.wantMsg {
				t.Fatalf("got (%v, %q), want (%v, %q)", cerr.Code(), cerr.Message(), tt.wantCode, tt.wantMsg)
			}
			decoded, err := FromError(cerr)
			if err != nil {
				t.Fatalf("FromError() error = %v", err)
			}
			wantInfo := aipstatus.ErrorInfo{Reason: tt.wantReason, Domain: DefaultErrorDomain}
			if diff := cmp.Diff(wantInfo, decoded.ErrorInfo()); diff != "" {
				t.Errorf("ErrorInfo mismatch (-want +got):\n%s", diff)
			}
		})
	}

	t.Run("fallback mapper returning nil or uninitialized falls through safely", func(t *testing.T) {
		raw := errors.New("secret")
		for _, mapped := range []*aipstatus.Error{nil, {}} {
			cerr, err := ToError(raw, ErrorOptions{FallbackMapper: func(error) *aipstatus.Error { return mapped }})
			if err != nil {
				t.Fatalf("ToError() error = %v", err)
			}
			if cerr.Code() != connect.CodeInternal || cerr.Message() != "Internal server error." {
				t.Fatalf("got (%v, %q), want generic internal", cerr.Code(), cerr.Message())
			}
		}
	})
}

func TestFromErrorValidationAndOptions(t *testing.T) {
	infoDetail, err := connectproto.NewErrorDetail(&errdetails.ErrorInfo{
		Reason: "BOOK_NOT_FOUND",
		Domain: "library.googleapis.com",
	})
	if err != nil {
		t.Fatalf("NewErrorDetail(ErrorInfo) error = %v", err)
	}
	unknownDetail, err := connectproto.NewErrorDetail(wrapperspb.String("extra"))
	if err != nil {
		t.Fatalf("NewErrorDetail(StringValue) error = %v", err)
	}

	var typedNil *connect.Error
	tests := []struct {
		name      string
		err       error
		opts      []DecodeErrorOptions
		wantErr   error
		wantProto error
	}{
		{"nil error", nil, nil, ErrInvalidStatus, nil},
		{"multiple option structs", nil, []DecodeErrorOptions{{}, {}}, ErrInvalidOption, nil},
		{"non-connect error", errors.New("plain"), nil, ErrInvalidStatus, nil},
		{"typed nil connect error", typedNil, nil, ErrInvalidStatus, nil},
		{"out-of-range connect code", connect.NewError(connect.Code(99), "bad").WithDetail(infoDetail), nil, ErrInvalidStatus, nil},
		{"empty detail type", connect.NewError(connect.CodeInternal, "bad").WithDetail(&connect.ErrorDetail{Type: ""}), nil, ErrInvalidStatus, nil},
		{"corrupt detail bytes", connect.NewError(connect.CodeInternal, "bad").WithDetail(&connect.ErrorDetail{Type: "google.rpc.ErrorInfo", Value: []byte{0xff, 0xff, 0xff}}), nil, ErrInvalidStatus, aipproto.ErrInvalidStatus},
		{"missing ErrorInfo", connect.NewError(connect.CodeNotFound, "missing"), nil, ErrMissingErrorInfo, aipproto.ErrMissingErrorInfo},
		{"duplicate known detail", connect.NewError(connect.CodeNotFound, "dup").WithDetail(infoDetail).WithDetail(infoDetail), nil, ErrDuplicateDetail, aipproto.ErrDuplicateDetail},
		{"unknown detail rejected by default", connect.NewError(connect.CodeNotFound, "unk").WithDetail(infoDetail).WithDetail(unknownDetail), nil, ErrUnsupportedDetail, aipproto.ErrUnsupportedDetail},
		{"duplicate unknown detail rejected even when ignored", connect.NewError(connect.CodeNotFound, "dup unk").WithDetail(infoDetail).WithDetail(unknownDetail).WithDetail(unknownDetail), []DecodeErrorOptions{{IgnoreUnknownDetails: true}}, ErrDuplicateDetail, aipproto.ErrDuplicateDetail},
		{"empty message rejected by default", connect.NewError(connect.CodeNotFound, "").WithDetail(infoDetail), nil, aipstatus.ErrInvalidMessage, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := FromError(tt.err, tt.opts...)
			if got != nil || !errors.Is(err, tt.wantErr) {
				t.Fatalf("FromError() = (%v, %v), want (nil, %v)", got, err, tt.wantErr)
			}
			if tt.wantProto != nil && !errors.Is(err, tt.wantProto) {
				t.Errorf("FromError() error %v does not wrap %v", err, tt.wantProto)
			}
		})
	}

	t.Run("wrapped connect error with ignore unknown and status options", func(t *testing.T) {
		cerr := connect.NewError(connect.CodeNotFound, "").
			WithDetail(infoDetail).
			WithDetail(unknownDetail)
		wrapped := fmt.Errorf("call failed: %w", cerr)

		got, err := FromError(wrapped, DecodeErrorOptions{
			IgnoreUnknownDetails: true,
			StatusOptions:        aipstatus.Options{AllowEmptyMessage: true},
		})
		if err != nil {
			t.Fatalf("FromError() error = %v", err)
		}
		if got.Code() != aipstatus.CodeNotFound || got.Message() != "" {
			t.Errorf("got (%v, %q), want (NOT_FOUND, \"\")", got.Code(), got.Message())
		}
		if got.ErrorInfo().Reason != "BOOK_NOT_FOUND" {
			t.Errorf("Reason = %q, want BOOK_NOT_FOUND", got.ErrorInfo().Reason)
		}
	})
}

func TestToErrorDefaultErrorDomain(t *testing.T) {
	t.Run("invalid default error domain returns ErrInvalidOption", func(t *testing.T) {
		for _, bad := range []string{"bad domain", "bad\tdomain", "café.example.com"} {
			if _, err := ToError(errors.New("boom"), ErrorOptions{DefaultErrorDomain: bad}); !errors.Is(err, ErrInvalidOption) {
				t.Fatalf("ToError(bad=%q) = %v, want %v", bad, err, ErrInvalidOption)
			}
		}
	})

	_, defaultFieldErr := fields.Parse("title..bad")
	sentinel := errors.New("outer marker")
	wrappedFieldErr := fmt.Errorf("request: %w: %w", sentinel, defaultFieldErr)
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
		wantCause  error
	}{
		{
			name:       "rewrites direct default-domain status error and updates cause",
			err:        defaultFieldErr,
			opts:       []ErrorOptions{{DefaultErrorDomain: "library.example.com"}},
			wantDomain: "library.example.com",
			wantCode:   aipstatus.CodeInvalidArgument,
			wantCause:  fields.ErrInvalidSyntax,
		},
		{
			name:       "rewrites wrapped default-domain status error preserving wrapper chain",
			err:        wrappedFieldErr,
			opts:       []ErrorOptions{{DefaultErrorDomain: "library.example.com"}},
			wantDomain: "library.example.com",
			wantCode:   aipstatus.CodeInvalidArgument,
			wantCause:  sentinel,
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
			cerr, err := ToError(tt.err, tt.opts...)
			if err != nil {
				t.Fatalf("ToError() error = %v", err)
			}
			decoded, err := FromError(cerr)
			if err != nil {
				t.Fatalf("FromError() error = %v", err)
			}
			if decoded.Code() != tt.wantCode || decoded.ErrorInfo().Domain != tt.wantDomain {
				t.Errorf("wire decoded = (%v, %q), want (%v, %q)", decoded.Code(), decoded.ErrorInfo().Domain, tt.wantCode, tt.wantDomain)
			}
			if causeStatus, ok := aipstatus.FromError(cerr); ok && causeStatus.ErrorInfo().Domain != tt.wantDomain {
				t.Errorf("cause status domain = %q, want %q", causeStatus.ErrorInfo().Domain, tt.wantDomain)
			}
			if tt.wantCause != nil && !errors.Is(cerr, tt.wantCause) {
				t.Errorf("errors.Is(cerr, %v) = false, want true", tt.wantCause)
			}
		})
	}

	t.Run("preserves local connect error untouched", func(t *testing.T) {
		local := connect.NewError(connect.CodeFailedPrecondition, "raw local connect error")
		got, err := ToError(local, ErrorOptions{DefaultErrorDomain: "library.example.com"})
		if err != nil {
			t.Fatalf("ToError() error = %v", err)
		}
		if got != local {
			t.Fatalf("expected preserved local *connect.Error untouched")
		}
	})
}

func BenchmarkToError(b *testing.B) {
	statusErr := aipstatus.MustNew(
		aipstatus.CodeInvalidArgument,
		"Invalid request field.",
		aipstatus.ErrorInfo{
			Reason:   "INVALID_FIELD",
			Domain:   "library.googleapis.com",
			Metadata: map[string]string{"field": "title"},
		},
		aipstatus.Options{
			Details: []aipstatus.Detail{
				aipstatus.BadRequest{
					FieldViolations: []aipstatus.FieldViolation{
						{Field: "title", Description: "Title is required.", Reason: "REQUIRED_FIELD"},
					},
				},
			},
		},
	)

	b.ReportAllocs()
	for b.Loop() {
		cerr, err := ToError(statusErr)
		if err != nil || cerr == nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFromError(b *testing.B) {
	statusErr := aipstatus.MustNew(
		aipstatus.CodeInvalidArgument,
		"Invalid request field.",
		aipstatus.ErrorInfo{
			Reason:   "INVALID_FIELD",
			Domain:   "library.googleapis.com",
			Metadata: map[string]string{"field": "title"},
		},
		aipstatus.Options{
			Details: []aipstatus.Detail{
				aipstatus.BadRequest{
					FieldViolations: []aipstatus.FieldViolation{
						{Field: "title", Description: "Title is required.", Reason: "REQUIRED_FIELD"},
					},
				},
			},
		},
	)
	cerr, err := ToError(statusErr)
	if err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	for b.Loop() {
		got, err := FromError(cerr)
		if err != nil || got == nil {
			b.Fatal(err)
		}
	}
}
