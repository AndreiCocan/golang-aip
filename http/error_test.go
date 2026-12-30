package aiphttp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/fields"
)

func TestCodeFromHTTPStatus(t *testing.T) {
	tests := []struct {
		status int
		want   aipstatus.Code
	}{
		{http.StatusOK, aipstatus.CodeOK},
		{http.StatusCreated, aipstatus.CodeOK},
		{http.StatusNoContent, aipstatus.CodeOK},
		{http.StatusBadRequest, aipstatus.CodeInvalidArgument},
		{http.StatusUnauthorized, aipstatus.CodeUnauthenticated},
		{http.StatusForbidden, aipstatus.CodePermissionDenied},
		{http.StatusNotFound, aipstatus.CodeNotFound},
		{http.StatusConflict, aipstatus.CodeAborted},
		{http.StatusTooManyRequests, aipstatus.CodeResourceExhausted},
		{499, aipstatus.CodeCancelled},
		{http.StatusPreconditionFailed, aipstatus.CodeFailedPrecondition},
		{http.StatusUnprocessableEntity, aipstatus.CodeFailedPrecondition},
		{http.StatusInternalServerError, aipstatus.CodeInternal},
		{http.StatusNotImplemented, aipstatus.CodeUnimplemented},
		{http.StatusBadGateway, aipstatus.CodeInternal},
		{http.StatusServiceUnavailable, aipstatus.CodeUnavailable},
		{http.StatusGatewayTimeout, aipstatus.CodeDeadlineExceeded},
		{http.StatusMovedPermanently, aipstatus.CodeUnknown},
		{100, aipstatus.CodeUnknown},
		{600, aipstatus.CodeUnknown},
	}

	for _, tt := range tests {
		if got := CodeFromHTTPStatus(tt.status); got != tt.want {
			t.Errorf("CodeFromHTTPStatus(%d) = %v, want %v", tt.status, got, tt.want)
		}
	}
}

func TestMarshalUnmarshalErrorAllDetails(t *testing.T) {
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

	data, err := MarshalError(original)
	if err != nil {
		t.Fatalf("MarshalError() error = %v", err)
	}

	got, err := UnmarshalError(data)
	if err != nil {
		t.Fatalf("UnmarshalError() error = %v", err)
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

func TestMarshalErrorStripDebugInfoAndZeroCases(t *testing.T) {
	if _, err := MarshalError(nil); !errors.Is(err, ErrInvalidStatus) {
		t.Fatalf("MarshalError(nil) error = %v, want %v", err, ErrInvalidStatus)
	}
	if _, err := MarshalError(&aipstatus.Error{}); !errors.Is(err, ErrInvalidStatus) {
		t.Fatalf("MarshalError(zero) error = %v, want %v", err, ErrInvalidStatus)
	}

	zeroFuture := int64(0)
	st := aipstatus.MustNew(
		aipstatus.CodeResourceExhausted,
		"Quota exceeded.",
		aipstatus.ErrorInfo{Reason: "QUOTA_EXCEEDED", Domain: "library.googleapis.com"},
		aipstatus.Options{
			Details: []aipstatus.Detail{
				aipstatus.QuotaFailure{
					Violations: []aipstatus.QuotaViolation{
						{Subject: "project:1", QuotaValue: 0, FutureQuotaValue: &zeroFuture},
					},
				},
				aipstatus.RetryInfo{RetryDelay: 0},
				aipstatus.DebugInfo{Detail: "secret stack"},
			},
		},
	)

	if _, err := MarshalError(st, MarshalErrorOptions{}, MarshalErrorOptions{}); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("MarshalError(multiple opts) error = %v, want %v", err, ErrInvalidOption)
	}

	data, err := MarshalError(st, MarshalErrorOptions{StripDebugInfo: true})
	if err != nil {
		t.Fatalf("MarshalError() error = %v", err)
	}
	if bytes.Contains(data, []byte("secret stack")) {
		t.Fatalf("MarshalError(StripDebugInfo) leaked debug info: %s", data)
	}

	decoded, err := UnmarshalError(data)
	if err != nil {
		t.Fatalf("UnmarshalError() error = %v", err)
	}
	if _, ok := aipstatus.DetailAs[aipstatus.DebugInfo](decoded); ok {
		t.Fatalf("expected DebugInfo to be stripped")
	}
	qf, ok := aipstatus.DetailAs[aipstatus.QuotaFailure](decoded)
	if !ok || len(qf.Violations) != 1 || qf.Violations[0].FutureQuotaValue == nil || *qf.Violations[0].FutureQuotaValue != 0 {
		t.Fatalf("FutureQuotaValue zero did not round-trip: %+v", qf)
	}
	ri, ok := aipstatus.DetailAs[aipstatus.RetryInfo](decoded)
	if !ok || ri.RetryDelay != 0 {
		t.Fatalf("RetryInfo zero did not round-trip: %+v, ok=%v", ri, ok)
	}
}

func TestUnmarshalErrorFormatsAndValidation(t *testing.T) {
	snakeJSON := `{
		"error": {
			"code": 400,
			"message": "Bad request.",
			"status": "INVALID_ARGUMENT",
			"details": [
				{"@type": "type.googleapis.com/google.rpc.ErrorInfo", "reason": "BAD_INPUT", "domain": "api.example.com"},
				{"@type": "type.googleapis.com/google.rpc.BadRequest", "field_violations": [{"field": "name", "description": "required", "localized_message": {"locale": "en-US", "message": "Name required"}}]},
				{"@type": "type.googleapis.com/google.rpc.QuotaFailure", "violations": [{"subject": "s", "api_service": "svc", "quota_metric": "m", "quota_id": "id", "quota_dimensions": {"k": "v"}, "quota_value": 42, "future_quota_value": "0"}]},
				{"@type": "type.googleapis.com/google.rpc.ResourceInfo", "resource_type": "t", "resource_name": "n"},
				{"@type": "type.googleapis.com/google.rpc.RetryInfo", "retry_delay": "1.500000s"},
				{"@type": "type.googleapis.com/google.rpc.DebugInfo", "stack_entries": ["f1"], "detail": "d"},
				{"@type": "type.googleapis.com/google.rpc.RequestInfo", "request_id": "r1", "serving_data": "sd"}
			]
		}
	}`
	got, err := UnmarshalError([]byte(snakeJSON))
	if err != nil {
		t.Fatalf("UnmarshalError(snake_case) error = %v", err)
	}
	qf, _ := aipstatus.DetailAs[aipstatus.QuotaFailure](got)
	if qf.Violations[0].QuotaValue != 42 || *qf.Violations[0].FutureQuotaValue != 0 {
		t.Fatalf("unexpected quota violation: %+v", qf.Violations[0])
	}
	ri, _ := aipstatus.DetailAs[aipstatus.RetryInfo](got)
	if ri.RetryDelay != 1500*time.Millisecond {
		t.Fatalf("RetryDelay = %v, want 1.5s", ri.RetryDelay)
	}

	unknownDetailJSON := `{
		"error": {
			"code": 404,
			"message": "Not found.",
			"status": "NOT_FOUND",
			"details": [
				{"@type": "type.googleapis.com/google.rpc.ErrorInfo", "reason": "NOT_FOUND", "domain": "api.example.com"},
				{"@type": "type.googleapis.com/example.CustomDetail", "extra": true}
			]
		}
	}`
	if _, err := UnmarshalError([]byte(unknownDetailJSON)); !errors.Is(err, ErrUnsupportedDetail) {
		t.Fatalf("unknown detail error = %v, want %v", err, ErrUnsupportedDetail)
	}
	if _, err := UnmarshalError([]byte(unknownDetailJSON), DecodeErrorOptions{IgnoreUnknownDetails: true}); err != nil {
		t.Fatalf("IgnoreUnknownDetails error = %v", err)
	}

	emptyMsgJSON := `{
		"error": {
			"code": 404,
			"status": "NOT_FOUND",
			"details": [
				{"@type": "type.googleapis.com/google.rpc.ErrorInfo", "reason": "NOT_FOUND", "domain": "api.example.com"}
			]
		}
	}`
	if _, err := UnmarshalError([]byte(emptyMsgJSON)); !errors.Is(err, aipstatus.ErrInvalidMessage) {
		t.Fatalf("empty message error = %v, want %v", err, aipstatus.ErrInvalidMessage)
	}
	if _, err := UnmarshalError([]byte(emptyMsgJSON), DecodeErrorOptions{StatusOptions: aipstatus.Options{AllowEmptyMessage: true}}); err != nil {
		t.Fatalf("AllowEmptyMessage error = %v", err)
	}

	tests := []struct {
		name    string
		input   []byte
		opts    []DecodeErrorOptions
		wantErr error
	}{
		{
			name:    "invalid option max body bytes negative",
			input:   []byte(`{}`),
			opts:    []DecodeErrorOptions{{MaxBodyBytes: -1}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "invalid option max body bytes MaxInt64",
			input:   []byte(`{}`),
			opts:    []DecodeErrorOptions{{MaxBodyBytes: math.MaxInt64}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "multiple option structs rejected",
			input:   []byte(`{}`),
			opts:    []DecodeErrorOptions{{}, {}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "exceeds max body bytes",
			input:   []byte(`{"error":{}}`),
			opts:    []DecodeErrorOptions{{MaxBodyBytes: 5}},
			wantErr: ErrBodyTooLarge,
		},
		{
			name:    "invalid UTF-8",
			input:   []byte{0xff, 0xfe},
			wantErr: ErrInvalidUTF8,
		},
		{
			name:    "trailing JSON token",
			input:   []byte(`{"error":{"code":404,"message":"x","status":"NOT_FOUND","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"NOT_FOUND","domain":"d"}]}} {"extra":1}`),
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "mismatched HTTP code and status",
			input:   []byte(`{"error":{"code":500,"message":"x","status":"NOT_FOUND","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"NOT_FOUND","domain":"d"}]}}`),
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "OK status rejected",
			input:   []byte(`{"error":{"code":200,"message":"x","status":"OK","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"NOT_FOUND","domain":"d"}]}}`),
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "missing ErrorInfo",
			input:   []byte(`{"error":{"code":404,"message":"x","status":"NOT_FOUND","details":[]}}`),
			wantErr: ErrMissingErrorInfo,
		},
		{
			name:    "duplicate known detail",
			input:   []byte(`{"error":{"code":404,"message":"x","status":"NOT_FOUND","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"NOT_FOUND","domain":"d"},{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"NOT_FOUND","domain":"d"}]}}`),
			wantErr: ErrDuplicateDetail,
		},
		{
			name:    "duplicate unknown detail even with ignore",
			input:   []byte(`{"error":{"code":404,"message":"x","status":"NOT_FOUND","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"NOT_FOUND","domain":"d"},{"@type":"type.googleapis.com/foo.Bar"},{"@type":"type.googleapis.com/foo.Bar"}]}}`),
			opts:    []DecodeErrorOptions{{IgnoreUnknownDetails: true}},
			wantErr: ErrDuplicateDetail,
		},
		{
			name:    "conflicting camelCase and snake_case",
			input:   []byte(`{"error":{"code":400,"message":"x","status":"INVALID_ARGUMENT","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"BAD_INPUT","domain":"d"},{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"1s","retry_delay":"2s"}]}}`),
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "duplicate JSON key",
			input:   []byte(`{"error":{"code":404,"code":404,"message":"x","status":"NOT_FOUND","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"NOT_FOUND","domain":"d"}]}}`),
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "invalid duration syntax",
			input:   []byte(`{"error":{"code":503,"message":"x","status":"UNAVAILABLE","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"TRY_AGAIN","domain":"d"},{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"+5s"}]}}`),
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "negative duration",
			input:   []byte(`{"error":{"code":503,"message":"x","status":"UNAVAILABLE","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"TRY_AGAIN","domain":"d"},{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"-1s"}]}}`),
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "duration overflow",
			input:   []byte(`{"error":{"code":503,"message":"x","status":"UNAVAILABLE","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"TRY_AGAIN","domain":"d"},{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"999999999999s"}]}}`),
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "non-integer quota value",
			input:   []byte(`{"error":{"code":429,"message":"x","status":"RESOURCE_EXHAUSTED","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"QUOTA_EXCEEDED","domain":"d"},{"@type":"type.googleapis.com/google.rpc.QuotaFailure","violations":[{"subject":"s","quotaValue":1.5}]}]}}`),
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "invalid type URL",
			input:   []byte(`{"error":{"code":404,"message":"x","status":"NOT_FOUND","details":[{"@type":"not-a-type-url"}]}}`),
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "null detail rejected",
			input:   []byte(`{"error":{"code":404,"message":"x","status":"NOT_FOUND","details":[null]}}`),
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "duplicate @type in detail rejected",
			input:   []byte(`{"error":{"code":404,"message":"x","status":"NOT_FOUND","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"R","domain":"d","@type":"type.googleapis.com/google.rpc.ErrorInfo"}]}}`),
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "out-of-order duplicate @type rejected",
			input:   []byte(`{"error":{"code":404,"message":"x","status":"NOT_FOUND","details":[{"reason":"R","@type":"type.googleapis.com/google.rpc.ErrorInfo","@type":"type.googleapis.com/google.rpc.ErrorInfo"}]}}`),
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "duplicate unknown key in error object rejected",
			input:   []byte(`{"error":{"code":404,"message":"x","status":"NOT_FOUND","extra":1,"extra":2,"details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"R","domain":"d"}]}}`),
			wantErr: ErrInvalidStatus,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := UnmarshalError(tt.input, tt.opts...)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("UnmarshalError() error = %v, want %v", err, tt.wantErr)
			}
		})
	}

	outOfOrderJSON := `{
		"extra": {"nested": [1, 2, true]},
		"error": {
			"details": [
				{"reason": "NOT_FOUND", "domain": "api.example.com", "metadata": {"id": "1"}, "@type": "type.googleapis.com/google.rpc.ErrorInfo"},
				{"retry_delay": "2s", "@type": "type.googleapis.com/google.rpc.RetryInfo"}
			],
			"status": "NOT_FOUND",
			"message": "Book not found.",
			"code": 404
		}
	}`
	oooGot, err := UnmarshalError([]byte(outOfOrderJSON))
	if err != nil {
		t.Fatalf("UnmarshalError(out-of-order @type) error = %v", err)
	}
	if oooGot.Code() != aipstatus.CodeNotFound || oooGot.ErrorInfo().Reason != "NOT_FOUND" || oooGot.ErrorInfo().Metadata["id"] != "1" {
		t.Fatalf("unexpected out-of-order decoded error: %+v", oooGot)
	}
	if ri, ok := aipstatus.DetailAs[aipstatus.RetryInfo](oooGot); !ok || ri.RetryDelay != 2*time.Second {
		t.Fatalf("unexpected out-of-order RetryInfo: %+v (ok=%v)", ri, ok)
	}
}

func TestWriteErrorAndReadError(t *testing.T) {
	if err := WriteError(nil, errors.New("x")); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("WriteError(nil w) = %v, want %v", err, ErrInvalidOption)
	}
	if err := WriteError(httptest.NewRecorder(), nil); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("WriteError(nil err) = %v, want %v", err, ErrInvalidOption)
	}
	if err := WriteError(httptest.NewRecorder(), errors.New("x"), ErrorOptions{ErrorDomain: "bad domain"}); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("WriteError(bad domain) = %v, want %v", err, ErrInvalidOption)
	}
	if err := WriteError(httptest.NewRecorder(), errors.New("x"), ErrorOptions{}, ErrorOptions{}); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("WriteError(multiple opts) = %v, want %v", err, ErrInvalidOption)
	}
	if _, err := ReadError(nil); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("ReadError(nil) = %v, want %v", err, ErrInvalidOption)
	}
	if _, err := ReadError(strings.NewReader(`{}`), DecodeErrorOptions{}, DecodeErrorOptions{}); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("ReadError(multiple opts) = %v, want %v", err, ErrInvalidOption)
	}

	t.Run("structured error with retry-after ceiling", func(t *testing.T) {
		rec := httptest.NewRecorder()
		statusErr := aipstatus.MustNew(
			aipstatus.CodeUnavailable,
			"Service temporarily unavailable.",
			aipstatus.ErrorInfo{Reason: "BACKEND_UNAVAILABLE", Domain: "library.googleapis.com"},
			aipstatus.Options{
				Details: []aipstatus.Detail{
					aipstatus.RetryInfo{RetryDelay: 1200 * time.Millisecond},
					aipstatus.DebugInfo{Detail: "internal trace"},
				},
			},
		)

		if err := WriteError(rec, statusErr, ErrorOptions{RetryAfterHeader: true, StripDebugInfo: true}); err != nil {
			t.Fatalf("WriteError() error = %v", err)
		}
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
		}
		if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
			t.Errorf("Content-Type = %q", got)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("X-Content-Type-Options = %q", got)
		}
		if got := rec.Header().Get(HeaderRetryAfter); got != "2" {
			t.Errorf("Retry-After = %q, want %q", got, "2")
		}

		decoded, err := ReadError(rec.Body)
		if err != nil {
			t.Fatalf("ReadError() error = %v", err)
		}
		if decoded.Code() != aipstatus.CodeUnavailable || decoded.ErrorInfo().Reason != "BACKEND_UNAVAILABLE" {
			t.Errorf("decoded = %v", decoded)
		}
		if _, hasDebug := aipstatus.DetailAs[aipstatus.DebugInfo](decoded); hasDebug {
			t.Errorf("expected DebugInfo stripped")
		}
	})

	t.Run("sub-second retry delay rounds up to 1", func(t *testing.T) {
		rec := httptest.NewRecorder()
		statusErr := aipstatus.MustNew(
			aipstatus.CodeResourceExhausted,
			"Rate limited.",
			aipstatus.ErrorInfo{Reason: "RATE_LIMITED", Domain: "library.googleapis.com"},
			aipstatus.Options{Details: []aipstatus.Detail{aipstatus.RetryInfo{RetryDelay: 10 * time.Millisecond}}},
		)
		if err := WriteError(rec, statusErr, ErrorOptions{RetryAfterHeader: true}); err != nil {
			t.Fatalf("WriteError() error = %v", err)
		}
		if got := rec.Header().Get(HeaderRetryAfter); got != "1" {
			t.Errorf("Retry-After = %q, want %q", got, "1")
		}
	})

	t.Run("non-status errors do not leak message", func(t *testing.T) {
		cases := []struct {
			name       string
			err        error
			opts       []ErrorOptions
			wantStatus int
			wantCode   aipstatus.Code
			wantReason string
			wantDomain string
		}{
			{
				name:       "generic error",
				err:        errors.New("postgres password=secret"),
				opts:       []ErrorOptions{{ErrorDomain: "api.example.com"}},
				wantStatus: http.StatusInternalServerError,
				wantCode:   aipstatus.CodeInternal,
				wantReason: ReasonInternal,
				wantDomain: "api.example.com",
			},
			{
				name:       "context canceled",
				err:        context.Canceled,
				wantStatus: 499,
				wantCode:   aipstatus.CodeCancelled,
				wantReason: ReasonCancelled,
				wantDomain: DefaultErrorDomain,
			},
			{
				name:       "context deadline exceeded",
				err:        context.DeadlineExceeded,
				wantStatus: http.StatusGatewayTimeout,
				wantCode:   aipstatus.CodeDeadlineExceeded,
				wantReason: ReasonDeadlineExceeded,
				wantDomain: DefaultErrorDomain,
			},
			{
				name: "fallback mapper returning nil falls back safely",
				err:  errors.New("secret detail"),
				opts: []ErrorOptions{
					{FallbackMapper: func(error) *aipstatus.Error { return nil }},
				},
				wantStatus: http.StatusInternalServerError,
				wantCode:   aipstatus.CodeInternal,
				wantReason: ReasonInternal,
				wantDomain: DefaultErrorDomain,
			},
			{
				name: "fallback mapper custom error",
				err:  errors.New("custom"),
				opts: []ErrorOptions{
					{FallbackMapper: func(error) *aipstatus.Error {
						return aipstatus.MustNew(
							aipstatus.CodeNotFound,
							"Missing.",
							aipstatus.ErrorInfo{Reason: "CUSTOM_MISSING", Domain: "custom.example.com"},
						)
					}},
				},
				wantStatus: http.StatusNotFound,
				wantCode:   aipstatus.CodeNotFound,
				wantReason: "CUSTOM_MISSING",
				wantDomain: "custom.example.com",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				rec := httptest.NewRecorder()
				if err := WriteError(rec, tc.err, tc.opts...); err != nil {
					t.Fatalf("WriteError() error = %v", err)
				}
				if rec.Code != tc.wantStatus {
					t.Errorf("status = %d, want %d", rec.Code, tc.wantStatus)
				}
				if strings.Contains(rec.Body.String(), "secret") {
					t.Errorf("response body leaked internal error text: %s", rec.Body.String())
				}
				decoded, err := ReadError(rec.Body)
				if err != nil {
					t.Fatalf("ReadError() error = %v", err)
				}
				if decoded.Code() != tc.wantCode {
					t.Errorf("code = %v, want %v", decoded.Code(), tc.wantCode)
				}
				if decoded.ErrorInfo().Reason != tc.wantReason || decoded.ErrorInfo().Domain != tc.wantDomain {
					t.Errorf("ErrorInfo = %+v, want %s/%s", decoded.ErrorInfo(), tc.wantDomain, tc.wantReason)
				}
			})
		}
	})

	t.Run("ReadError rejects MaxInt64 max body bytes", func(t *testing.T) {
		if _, err := ReadError(strings.NewReader(`{}`), DecodeErrorOptions{MaxBodyBytes: math.MaxInt64}); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("ReadError(MaxInt64) = %v, want %v", err, ErrInvalidOption)
		}
	})

	t.Run("ReadError body limit enforced via LimitReader", func(t *testing.T) {
		r := io.LimitReader(strings.NewReader(strings.Repeat("a", 100)), 100)
		if _, err := ReadError(r, DecodeErrorOptions{MaxBodyBytes: 16}); !errors.Is(err, ErrBodyTooLarge) {
			t.Fatalf("ReadError(large) = %v, want %v", err, ErrBodyTooLarge)
		}
	})

	t.Run("exact JSON structure check", func(t *testing.T) {
		st := aipstatus.MustNew(
			aipstatus.CodeNotFound,
			"Book not found.",
			aipstatus.ErrorInfo{Reason: "BOOK_NOT_FOUND", Domain: "library.googleapis.com"},
		)
		data, err := MarshalError(st)
		if err != nil {
			t.Fatalf("MarshalError() error = %v", err)
		}
		var parsed map[string]any
		if err := json.Unmarshal(data, &parsed); err != nil {
			t.Fatalf("json.Unmarshal() error = %v", err)
		}
		errMap := parsed["error"].(map[string]any)
		if errMap["code"] != float64(404) || errMap["status"] != "NOT_FOUND" || errMap["message"] != "Book not found." {
			t.Fatalf("unexpected envelope: %+v", errMap)
		}
	})
}

func TestWriteErrorDefaultErrorDomain(t *testing.T) {
	t.Run("invalid default error domain returns ErrInvalidOption", func(t *testing.T) {
		for _, bad := range []string{"bad domain", "bad\tdomain", "café.example.com"} {
			rec := httptest.NewRecorder()
			if err := WriteError(rec, errors.New("boom"), ErrorOptions{DefaultErrorDomain: bad}); !errors.Is(err, ErrInvalidOption) {
				t.Fatalf("WriteError(bad=%q) = %v, want %v", bad, err, ErrInvalidOption)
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
			rec := httptest.NewRecorder()
			if err := WriteError(rec, tt.err, tt.opts...); err != nil {
				t.Fatalf("WriteError() error = %v", err)
			}
			decoded, err := ReadError(rec.Body)
			if err != nil {
				t.Fatalf("ReadError() error = %v", err)
			}
			if decoded.Code() != tt.wantCode || decoded.ErrorInfo().Domain != tt.wantDomain {
				t.Errorf("decoded = (%v, %q), want (%v, %q)", decoded.Code(), decoded.ErrorInfo().Domain, tt.wantCode, tt.wantDomain)
			}
		})
	}
}

func BenchmarkMarshalError(b *testing.B) {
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
						{Field: "title", Description: "Title is required.", Reason: "TITLE_REQUIRED"},
					},
				},
				aipstatus.RetryInfo{RetryDelay: 2 * time.Second},
			},
		},
	)

	b.ReportAllocs()
	for b.Loop() {
		if _, err := MarshalError(statusErr); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWriteError(b *testing.B) {
	statusErr := aipstatus.MustNew(
		aipstatus.CodeResourceExhausted,
		"Rate limit exceeded.",
		aipstatus.ErrorInfo{
			Reason: "RATE_LIMIT_EXCEEDED",
			Domain: "library.googleapis.com",
		},
		aipstatus.Options{
			Details: []aipstatus.Detail{
				aipstatus.RetryInfo{RetryDelay: 1500 * time.Millisecond},
			},
		},
	)

	b.ReportAllocs()
	for b.Loop() {
		rec := httptest.NewRecorder()
		if err := WriteError(rec, statusErr, ErrorOptions{RetryAfterHeader: true}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkUnmarshalError(b *testing.B) {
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
						{Field: "title", Description: "Title is required.", Reason: "TITLE_REQUIRED"},
					},
				},
				aipstatus.RetryInfo{RetryDelay: 2 * time.Second},
			},
		},
	)
	data, err := MarshalError(statusErr)
	if err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	for b.Loop() {
		if _, err := UnmarshalError(data); err != nil {
			b.Fatal(err)
		}
	}
}
