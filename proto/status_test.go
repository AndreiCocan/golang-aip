package aipproto

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	statuspb "google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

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

	pbStatus, err := ToStatus(original)
	if err != nil {
		t.Fatalf("ToStatus() error = %v", err)
	}
	if pbStatus.GetCode() != int32(aipstatus.CodeInvalidArgument) {
		t.Fatalf("Code = %d, want %d", pbStatus.GetCode(), aipstatus.CodeInvalidArgument)
	}
	if len(pbStatus.GetDetails()) != 10 {
		t.Fatalf("len(Details) = %d, want 10", len(pbStatus.GetDetails()))
	}

	got, err := FromStatus(pbStatus)
	if err != nil {
		t.Fatalf("FromStatus() error = %v", err)
	}
	if got.Code() != original.Code() {
		t.Errorf("Code = %v, want %v", got.Code(), original.Code())
	}
	if got.Message() != original.Message() {
		t.Errorf("Message = %q, want %q", got.Message(), original.Message())
	}

	var wantDetails, gotDetails []aipstatus.Detail
	for d := range original.Details() {
		wantDetails = append(wantDetails, d)
	}
	for d := range got.Details() {
		gotDetails = append(gotDetails, d)
	}
	if diff := cmp.Diff(wantDetails, gotDetails); diff != "" {
		t.Errorf("details mismatch (-want +got):\n%s", diff)
	}
}

func TestToStatusErrors(t *testing.T) {
	tests := []struct {
		name string
		err  *aipstatus.Error
	}{
		{name: "nil_error", err: nil},
		{name: "zero_value_error", err: &aipstatus.Error{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ToStatus(tc.err)
			if !errors.Is(err, ErrInvalidStatus) {
				t.Fatalf("ToStatus() error = %v, want ErrInvalidStatus", err)
			}
		})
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

func TestFromStatusErrorsAndOptions(t *testing.T) {
	validInfo := mustAny(t, &errdetails.ErrorInfo{
		Reason: "NOT_FOUND_ITEM",
		Domain: "example.com",
	})
	unknownOne := mustAny(t, wrapperspb.String("custom"))
	unknownTwo := mustAny(t, wrapperspb.String("custom-dup"))
	badReq := mustAny(t, &errdetails.BadRequest{
		FieldViolations: []*errdetails.BadRequest_FieldViolation{
			{Field: "name", Description: "bad", Reason: "lowercase_reason"},
		},
	})
	badReqAltPrefix := &anypb.Any{
		TypeUrl: "example.com/google.rpc.BadRequest",
		Value:   badReq.GetValue(),
	}
	corruptInfo := &anypb.Any{
		TypeUrl: "type.googleapis.com/google.rpc.ErrorInfo",
		Value:   []byte{0xff, 0xff, 0xff},
	}

	tests := []struct {
		name    string
		st      *statuspb.Status
		opts    []StatusOptions
		wantErr error
	}{
		{
			name:    "nil_status",
			st:      nil,
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "code_ok",
			st:      &statuspb.Status{Code: int32(aipstatus.CodeOK), Message: "ok", Details: []*anypb.Any{validInfo}},
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "code_negative",
			st:      &statuspb.Status{Code: -1, Message: "bad", Details: []*anypb.Any{validInfo}},
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "code_out_of_range",
			st:      &statuspb.Status{Code: 99, Message: "bad", Details: []*anypb.Any{validInfo}},
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "missing_error_info",
			st:      &statuspb.Status{Code: int32(aipstatus.CodeNotFound), Message: "missing"},
			wantErr: ErrMissingErrorInfo,
		},
		{
			name:    "nil_detail_entry",
			st:      &statuspb.Status{Code: int32(aipstatus.CodeNotFound), Message: "x", Details: []*anypb.Any{nil}},
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "empty_type_url",
			st:      &statuspb.Status{Code: int32(aipstatus.CodeNotFound), Message: "x", Details: []*anypb.Any{{}}},
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "trailing_slash_type_url",
			st:      &statuspb.Status{Code: int32(aipstatus.CodeNotFound), Message: "x", Details: []*anypb.Any{{TypeUrl: "type.googleapis.com/"}}},
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "no_slash_type_url",
			st:      &statuspb.Status{Code: int32(aipstatus.CodeNotFound), Message: "x", Details: []*anypb.Any{{TypeUrl: "google.rpc.ErrorInfo", Value: validInfo.GetValue()}}},
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "leading_slash_type_url",
			st:      &statuspb.Status{Code: int32(aipstatus.CodeNotFound), Message: "x", Details: []*anypb.Any{{TypeUrl: "/google.rpc.ErrorInfo", Value: validInfo.GetValue()}}},
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "whitespace_type_url",
			st:      &statuspb.Status{Code: int32(aipstatus.CodeNotFound), Message: "x", Details: []*anypb.Any{{TypeUrl: "type.googleapis.com/google.rpc.ErrorInfo ", Value: validInfo.GetValue()}}},
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "control_char_type_url",
			st:      &statuspb.Status{Code: int32(aipstatus.CodeNotFound), Message: "x", Details: []*anypb.Any{{TypeUrl: "type.googleapis.com/google.rpc.ErrorInfo\x00", Value: validInfo.GetValue()}}},
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "del_char_type_url",
			st:      &statuspb.Status{Code: int32(aipstatus.CodeNotFound), Message: "x", Details: []*anypb.Any{{TypeUrl: "type.googleapis.com/google.rpc.ErrorInfo\x7f", Value: validInfo.GetValue()}}},
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "invalid_msg_name_type_url",
			st:      &statuspb.Status{Code: int32(aipstatus.CodeNotFound), Message: "x", Details: []*anypb.Any{{TypeUrl: "type.googleapis.com/123.Invalid"}}},
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "corrupt_detail_bytes",
			st:      &statuspb.Status{Code: int32(aipstatus.CodeInvalidArgument), Message: "x", Details: []*anypb.Any{corruptInfo}},
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "duplicate_error_info",
			st:      &statuspb.Status{Code: int32(aipstatus.CodeNotFound), Message: "x", Details: []*anypb.Any{validInfo, validInfo}},
			wantErr: ErrDuplicateDetail,
		},
		{
			name:    "duplicate_known_different_prefix",
			st:      &statuspb.Status{Code: int32(aipstatus.CodeInvalidArgument), Message: "x", Details: []*anypb.Any{validInfo, badReq, badReqAltPrefix}},
			wantErr: ErrDuplicateDetail,
		},
		{
			name:    "unknown_detail_rejected_by_default",
			st:      &statuspb.Status{Code: int32(aipstatus.CodeNotFound), Message: "x", Details: []*anypb.Any{validInfo, unknownOne}},
			wantErr: ErrUnsupportedDetail,
		},
		{
			name:    "unknown_detail_ignored_with_option",
			st:      &statuspb.Status{Code: int32(aipstatus.CodeNotFound), Message: "x", Details: []*anypb.Any{validInfo, unknownOne}},
			opts:    []StatusOptions{{IgnoreUnknownDetails: true}},
			wantErr: nil,
		},
		{
			name:    "duplicate_unknown_detail_rejected_even_when_ignored",
			st:      &statuspb.Status{Code: int32(aipstatus.CodeNotFound), Message: "x", Details: []*anypb.Any{validInfo, unknownOne, unknownTwo}},
			opts:    []StatusOptions{{IgnoreUnknownDetails: true}},
			wantErr: ErrDuplicateDetail,
		},
		{
			name:    "empty_message_rejected_by_default",
			st:      &statuspb.Status{Code: int32(aipstatus.CodeNotFound), Message: "", Details: []*anypb.Any{validInfo}},
			wantErr: aipstatus.ErrInvalidMessage,
		},
		{
			name:    "empty_message_allowed_with_status_option",
			st:      &statuspb.Status{Code: int32(aipstatus.CodeNotFound), Message: "", Details: []*anypb.Any{validInfo}},
			opts:    []StatusOptions{{}, {ErrorOptions: aipstatus.Options{AllowEmptyMessage: true}}},
			wantErr: nil,
		},
		{
			name:    "field_violation_reason_relaxed_with_status_option",
			st:      &statuspb.Status{Code: int32(aipstatus.CodeInvalidArgument), Message: "bad", Details: []*anypb.Any{validInfo, badReq}},
			opts:    []StatusOptions{{ErrorOptions: aipstatus.Options{SkipFieldViolationReasonValidation: true}}},
			wantErr: nil,
		},
		{
			name: "multiple_status_options_merge",
			st:   &statuspb.Status{Code: int32(aipstatus.CodeNotFound), Message: "", Details: []*anypb.Any{validInfo, unknownOne}},
			opts: []StatusOptions{
				{IgnoreUnknownDetails: true},
				{ErrorOptions: aipstatus.Options{AllowEmptyMessage: true}},
			},
			wantErr: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := FromStatus(tc.st, tc.opts...)
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("FromStatus() unexpected error = %v", err)
				}
				if got == nil {
					t.Fatalf("FromStatus() returned nil error value")
				}
				return
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("FromStatus() error = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestDetailProtoEdgeCases(t *testing.T) {
	t.Run("to_detail_proto_errors", func(t *testing.T) {
		if _, err := ToDetailProto(nil); !errors.Is(err, ErrUnsupportedDetail) {
			t.Errorf("ToDetailProto(nil) = %v, want ErrUnsupportedDetail", err)
		}
		if _, err := ToDetailProto(aipstatus.RetryInfo{RetryDelay: -time.Second}); !errors.Is(err, ErrInvalidStatus) {
			t.Errorf("ToDetailProto(negative retry) = %v, want ErrInvalidStatus", err)
		}
	})

	t.Run("from_detail_proto_errors", func(t *testing.T) {
		cases := []struct {
			name    string
			msg     proto.Message
			wantErr error
		}{
			{name: "nil_interface", msg: nil, wantErr: ErrUnsupportedDetail},
			{name: "unsupported_message", msg: &emptypb.Empty{}, wantErr: ErrUnsupportedDetail},
			{name: "typed_nil_error_info", msg: (*errdetails.ErrorInfo)(nil), wantErr: ErrInvalidStatus},
			{name: "typed_nil_bad_request", msg: (*errdetails.BadRequest)(nil), wantErr: ErrInvalidStatus},
			{name: "typed_nil_precondition", msg: (*errdetails.PreconditionFailure)(nil), wantErr: ErrInvalidStatus},
			{name: "typed_nil_quota", msg: (*errdetails.QuotaFailure)(nil), wantErr: ErrInvalidStatus},
			{name: "typed_nil_resource_info", msg: (*errdetails.ResourceInfo)(nil), wantErr: ErrInvalidStatus},
			{name: "typed_nil_retry_info", msg: (*errdetails.RetryInfo)(nil), wantErr: ErrInvalidStatus},
			{name: "typed_nil_localized_msg", msg: (*errdetails.LocalizedMessage)(nil), wantErr: ErrInvalidStatus},
			{name: "typed_nil_help", msg: (*errdetails.Help)(nil), wantErr: ErrInvalidStatus},
			{name: "typed_nil_debug_info", msg: (*errdetails.DebugInfo)(nil), wantErr: ErrInvalidStatus},
			{name: "typed_nil_request_info", msg: (*errdetails.RequestInfo)(nil), wantErr: ErrInvalidStatus},
			{
				name:    "nil_field_violation_element",
				msg:     &errdetails.BadRequest{FieldViolations: []*errdetails.BadRequest_FieldViolation{nil}},
				wantErr: ErrInvalidStatus,
			},
			{
				name:    "nil_precondition_element",
				msg:     &errdetails.PreconditionFailure{Violations: []*errdetails.PreconditionFailure_Violation{nil}},
				wantErr: ErrInvalidStatus,
			},
			{
				name:    "nil_quota_element",
				msg:     &errdetails.QuotaFailure{Violations: []*errdetails.QuotaFailure_Violation{nil}},
				wantErr: ErrInvalidStatus,
			},
			{
				name:    "nil_help_link_element",
				msg:     &errdetails.Help{Links: []*errdetails.Help_Link{nil}},
				wantErr: ErrInvalidStatus,
			},
			{
				name:    "retry_negative_seconds",
				msg:     &errdetails.RetryInfo{RetryDelay: &durationpb.Duration{Seconds: -1}},
				wantErr: ErrInvalidStatus,
			},
			{
				name:    "retry_negative_nanos",
				msg:     &errdetails.RetryInfo{RetryDelay: &durationpb.Duration{Nanos: -1}},
				wantErr: ErrInvalidStatus,
			},
			{
				name:    "retry_invalid_nanos_range",
				msg:     &errdetails.RetryInfo{RetryDelay: &durationpb.Duration{Seconds: 1, Nanos: 1_000_000_000}},
				wantErr: ErrInvalidStatus,
			},
			{
				name:    "retry_overflow_seconds",
				msg:     &errdetails.RetryInfo{RetryDelay: &durationpb.Duration{Seconds: maxDurationSecs + 1}},
				wantErr: ErrInvalidStatus,
			},
			{
				name:    "retry_overflow_nanos_at_boundary",
				msg:     &errdetails.RetryInfo{RetryDelay: &durationpb.Duration{Seconds: maxDurationSecs, Nanos: int32(maxDurationNanos + 1)}},
				wantErr: ErrInvalidStatus,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := FromDetailProto(tc.msg)
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("FromDetailProto() error = %v, want %v", err, tc.wantErr)
				}
			})
		}
	})

	t.Run("retry_max_int64_boundary_succeeds", func(t *testing.T) {
		d, err := FromDetailProto(&errdetails.RetryInfo{
			RetryDelay: &durationpb.Duration{
				Seconds: maxDurationSecs,
				Nanos:   int32(maxDurationNanos),
			},
		})
		if err != nil {
			t.Fatalf("FromDetailProto(max boundary) error = %v", err)
		}
		ri, ok := d.(aipstatus.RetryInfo)
		if !ok || ri.RetryDelay != time.Duration(math.MaxInt64) {
			t.Fatalf("got %#v, want RetryDelay=%d", d, math.MaxInt64)
		}
	})

	t.Run("retry_nil_duration_is_zero", func(t *testing.T) {
		d, err := FromDetailProto(&errdetails.RetryInfo{})
		if err != nil {
			t.Fatalf("FromDetailProto(nil delay) error = %v", err)
		}
		if ri, ok := d.(aipstatus.RetryInfo); !ok || ri.RetryDelay != 0 {
			t.Fatalf("got %#v, want zero RetryInfo", d)
		}
	})
}

func BenchmarkToStatus(b *testing.B) {
	statusErr := aipstatus.MustNew(
		aipstatus.CodeInvalidArgument,
		"Invalid request fields.",
		aipstatus.ErrorInfo{
			Reason:   "INVALID_REQUEST",
			Domain:   "library.googleapis.com",
			Metadata: map[string]string{"resource": "publishers/1/books/2"},
		},
		aipstatus.Options{
			Details: []aipstatus.Detail{
				aipstatus.BadRequest{
					FieldViolations: []aipstatus.FieldViolation{
						{Field: "title", Description: "Title must not be empty.", Reason: "TITLE_EMPTY"},
					},
				},
				aipstatus.RetryInfo{RetryDelay: 5 * time.Second},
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
		"Invalid request fields.",
		aipstatus.ErrorInfo{
			Reason:   "INVALID_REQUEST",
			Domain:   "library.googleapis.com",
			Metadata: map[string]string{"resource": "publishers/1/books/2"},
		},
		aipstatus.Options{
			Details: []aipstatus.Detail{
				aipstatus.BadRequest{
					FieldViolations: []aipstatus.FieldViolation{
						{Field: "title", Description: "Title must not be empty.", Reason: "TITLE_EMPTY"},
					},
				},
				aipstatus.RetryInfo{RetryDelay: 5 * time.Second},
			},
		},
	)
	pbStatus, err := ToStatus(statusErr)
	if err != nil {
		b.Fatalf("ToStatus() error = %v", err)
	}
	b.ReportAllocs()
	for b.Loop() {
		got, err := FromStatus(pbStatus)
		if err != nil || got == nil {
			b.Fatalf("FromStatus() = (%v, %v)", got, err)
		}
	}
}
