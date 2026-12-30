package aipstatus

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

func TestNewValidation(t *testing.T) {
	validInfo := ErrorInfo{Reason: "BOOK_NOT_FOUND", Domain: "library.example.com"}

	tests := []struct {
		name    string
		code    Code
		message string
		info    ErrorInfo
		opts    []Options
		wantErr error
	}{
		{
			name:    "valid minimal",
			code:    CodeNotFound,
			message: "Book not found.",
			info:    validInfo,
		},
		{
			name:    "valid with zero options ignored",
			code:    CodeNotFound,
			message: "Book not found.",
			info:    validInfo,
			opts:    []Options{{}},
		},
		{
			name:    "valid empty message with opt-out",
			code:    CodeInternal,
			message: "",
			info:    validInfo,
			opts:    []Options{{AllowEmptyMessage: true}},
		},
		{
			name:    "valid non-canonical field violation reason with opt-out",
			code:    CodeInvalidArgument,
			message: "Invalid field.",
			info:    validInfo,
			opts: []Options{
				{SkipFieldViolationReasonValidation: true},
				{
					Details: []Detail{
						BadRequest{
							FieldViolations: []FieldViolation{
								{Field: "email", Description: "invalid", Reason: "legacy-reason"},
							},
						},
					},
				},
			},
		},
		{
			name:    "CodeOK rejected",
			code:    CodeOK,
			message: "ok",
			info:    validInfo,
			wantErr: ErrInvalidCode,
		},
		{
			name:    "negative code rejected",
			code:    Code(-1),
			message: "bad",
			info:    validInfo,
			wantErr: ErrInvalidCode,
		},
		{
			name:    "out-of-range code rejected",
			code:    Code(17),
			message: "bad",
			info:    validInfo,
			wantErr: ErrInvalidCode,
		},
		{
			name:    "empty message rejected by default",
			code:    CodeNotFound,
			message: "",
			info:    validInfo,
			wantErr: ErrInvalidMessage,
		},
		{
			name:    "whitespace message rejected by default",
			code:    CodeNotFound,
			message: "   \t\n ",
			info:    validInfo,
			wantErr: ErrInvalidMessage,
		},
		{
			name:    "invalid utf8 message rejected even with opt-out",
			code:    CodeNotFound,
			message: "\xff",
			info:    validInfo,
			opts:    []Options{{AllowEmptyMessage: true}},
			wantErr: ErrInvalidMessage,
		},
		{
			name:    "invalid error info rejected",
			code:    CodeNotFound,
			message: "Book not found.",
			info:    ErrorInfo{Reason: "bad", Domain: "library.example.com"},
			wantErr: ErrInvalidErrorInfo,
		},
		{
			name:    "invalid options metadata key rejected",
			code:    CodeNotFound,
			message: "Book not found.",
			info:    validInfo,
			opts:    []Options{{Metadata: map[string]string{"BadKey": "v"}}},
			wantErr: ErrInvalidErrorInfo,
		},
		{
			name:    "invalid options metadata value rejected",
			code:    CodeNotFound,
			message: "Book not found.",
			info:    validInfo,
			opts:    []Options{{Metadata: map[string]string{"book": "\xff"}}},
			wantErr: ErrInvalidErrorInfo,
		},
		{
			name:    "nil detail rejected",
			code:    CodeInvalidArgument,
			message: "Invalid request.",
			info:    validInfo,
			opts:    []Options{{Details: []Detail{nil}}},
			wantErr: ErrInvalidDetail,
		},
		{
			name:    "pointer detail rejected",
			code:    CodeInvalidArgument,
			message: "Invalid request.",
			info:    validInfo,
			opts:    []Options{{Details: []Detail{&RetryInfo{RetryDelay: time.Second}}}},
			wantErr: ErrInvalidDetail,
		},
		{
			name:    "typed nil pointer detail rejected",
			code:    CodeInvalidArgument,
			message: "Invalid request.",
			info:    validInfo,
			opts:    []Options{{Details: []Detail{(*BadRequest)(nil)}}},
			wantErr: ErrInvalidDetail,
		},
		{
			name:    "duplicate ErrorInfo via Options.Details rejected",
			code:    CodeNotFound,
			message: "Book not found.",
			info:    validInfo,
			opts:    []Options{{Details: []Detail{validInfo}}},
			wantErr: ErrDuplicateDetail,
		},
		{
			name:    "duplicate detail in single Options rejected",
			code:    CodeUnavailable,
			message: "Try again.",
			info:    validInfo,
			opts: []Options{
				{Details: []Detail{RetryInfo{RetryDelay: time.Second}, RetryInfo{RetryDelay: 2 * time.Second}}},
			},
			wantErr: ErrDuplicateDetail,
		},
		{
			name:    "duplicate detail across multiple Options rejected",
			code:    CodeUnavailable,
			message: "Try again.",
			info:    validInfo,
			opts: []Options{
				{Details: []Detail{RetryInfo{RetryDelay: time.Second}}},
				{Details: []Detail{RequestInfo{RequestID: "req-1"}}},
				{Details: []Detail{RetryInfo{RetryDelay: 2 * time.Second}}},
			},
			wantErr: ErrDuplicateDetail,
		},
		{
			name:    "invalid detail rejected",
			code:    CodeInvalidArgument,
			message: "Bad request.",
			info:    validInfo,
			opts:    []Options{{Details: []Detail{BadRequest{}}}},
			wantErr: ErrInvalidDetail,
		},
		{
			name:    "all nine optional detail types accepted together",
			code:    CodeResourceExhausted,
			message: "Quota exceeded.",
			info:    validInfo,
			opts: []Options{
				{
					Details: []Detail{
						BadRequest{FieldViolations: []FieldViolation{{Field: "zone", Description: "invalid"}}},
						PreconditionFailure{Violations: []PreconditionViolation{{Type: "BILLING", Description: "disabled"}}},
						QuotaFailure{Violations: []QuotaViolation{{Subject: "project:1", Description: "exceeded"}}},
						ResourceInfo{ResourceType: "vm", ResourceName: "instances/1"},
						RetryInfo{RetryDelay: 5 * time.Second},
						LocalizedMessage{Locale: DefaultLocale, Message: "Try again later."},
						Help{Links: []HelpLink{{Description: "Quota docs", URL: "https://example.com/quota"}}},
						DebugInfo{Detail: "internal trace"},
						RequestInfo{RequestID: "req-42"},
					},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := New(tt.code, tt.message, tt.info, tt.opts...)
			if tt.wantErr != nil {
				if err == nil {
					t.Fatalf("New() = %v, nil; want error wrapping %v", got, tt.wantErr)
				}
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("New() error = %v, want errors.Is(_, %v)", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("New() unexpected error: %v", err)
			}
			if got.Code() != tt.code {
				t.Errorf("Code() = %v, want %v", got.Code(), tt.code)
			}
			if got.Message() != tt.message {
				t.Errorf("Message() = %q, want %q", got.Message(), tt.message)
			}
		})
	}
}

func TestOptionsMerging(t *testing.T) {
	cause1 := errors.New("cause-1")
	cause2 := errors.New("cause-2")
	infoMeta := map[string]string{"base": "v0", "shared": "from-info"}
	opt1Meta := map[string]string{"shared": "from-opt1", "only1": "a"}
	opt2Meta := map[string]string{"shared": "from-opt2", "only2": "b"}

	got, err := New(
		CodeInvalidArgument,
		"",
		ErrorInfo{Reason: "INVALID_FIELD", Domain: "library.example.com", Metadata: infoMeta},
		Options{
			Cause:             cause1,
			Metadata:          opt1Meta,
			AllowEmptyMessage: true,
			Details:           []Detail{RequestInfo{RequestID: "req-1"}},
		},
		Options{
			Cause:                              cause2,
			Metadata:                           opt2Meta,
			SkipFieldViolationReasonValidation: true,
			Details: []Detail{
				BadRequest{FieldViolations: []FieldViolation{{Field: "title", Description: "bad", Reason: "legacy-reason"}}},
			},
		},
		Options{
			Details: []Detail{RetryInfo{RetryDelay: time.Second}},
		},
	)
	if err != nil {
		t.Fatalf("New() unexpected error: %v", err)
	}

	infoMeta["base"] = "mutated"
	opt1Meta["only1"] = "mutated"
	opt2Meta["shared"] = "mutated"

	if !errors.Is(got, cause2) || errors.Is(got, cause1) {
		t.Errorf("Cause merge failed: Unwrap() = %v, want %v", got.Unwrap(), cause2)
	}

	wantMeta := map[string]string{
		"base":   "v0",
		"shared": "from-opt2",
		"only1":  "a",
		"only2":  "b",
	}
	if diff := cmp.Diff(wantMeta, got.ErrorInfo().Metadata); diff != "" {
		t.Errorf("Metadata mismatch (-want +got):\n%s", diff)
	}

	var detailTypes []string
	for d := range got.Details() {
		detailTypes = append(detailTypes, fmt.Sprintf("%T", d))
	}
	wantTypes := []string{
		"aipstatus.ErrorInfo",
		"aipstatus.RequestInfo",
		"aipstatus.BadRequest",
		"aipstatus.RetryInfo",
	}
	if diff := cmp.Diff(wantTypes, detailTypes); diff != "" {
		t.Errorf("Details order mismatch (-want +got):\n%s", diff)
	}
}

func TestMustNew(t *testing.T) {
	info := ErrorInfo{Reason: "BOOK_NOT_FOUND", Domain: "library.example.com"}

	got := MustNew(CodeNotFound, "Book not found.", info)
	if got.Code() != CodeNotFound {
		t.Fatalf("MustNew().Code() = %v, want CodeNotFound", got.Code())
	}

	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("MustNew() did not panic on invalid input")
		}
		err, ok := r.(error)
		if !ok || !errors.Is(err, ErrInvalidCode) {
			t.Fatalf("MustNew() panic = %v, want error wrapping ErrInvalidCode", r)
		}
	}()
	_ = MustNew(CodeOK, "ok", info)
}

func TestPermissionDenied(t *testing.T) {
	cause := errors.New("acl check failed")
	extraMeta := map[string]string{
		"permission": "attacker.override",
		"resource":   "attacker/resource",
		"tenant":     "acme",
	}
	statusErr, err := PermissionDenied(
		"library.example.com",
		"library.books.get",
		"shelves/1/books/2",
		Options{
			Cause:    cause,
			Metadata: extraMeta,
			Details:  []Detail{RequestInfo{RequestID: "req-9"}},
		},
	)
	if err != nil {
		t.Fatalf("PermissionDenied() unexpected error: %v", err)
	}
	extraMeta["tenant"] = "mutated"

	if statusErr.Code() != CodePermissionDenied {
		t.Errorf("Code() = %v, want CodePermissionDenied", statusErr.Code())
	}
	wantMsg := "Permission 'library.books.get' denied on resource 'shelves/1/books/2' (or it might not exist)."
	if statusErr.Message() != wantMsg {
		t.Errorf("Message() = %q, want %q", statusErr.Message(), wantMsg)
	}
	wantInfo := ErrorInfo{
		Reason: "PERMISSION_DENIED",
		Domain: "library.example.com",
		Metadata: map[string]string{
			"permission": "library.books.get",
			"resource":   "shelves/1/books/2",
			"tenant":     "acme",
		},
	}
	if diff := cmp.Diff(wantInfo, statusErr.ErrorInfo()); diff != "" {
		t.Errorf("ErrorInfo() mismatch (-want +got):\n%s", diff)
	}
	if !errors.Is(statusErr, cause) {
		t.Errorf("PermissionDenied() did not preserve Cause")
	}
	reqInfo, ok := DetailAs[RequestInfo](statusErr)
	if !ok || reqInfo.RequestID != "req-9" {
		t.Errorf("DetailAs[RequestInfo] = (%v, %v), want (req-9, true)", reqInfo, ok)
	}

	plainErr, err := PermissionDenied("library.example.com", "library.books.get", "shelves/1/books/2")
	if err != nil {
		t.Fatalf("PermissionDenied() without metadata unexpected error: %v", err)
	}
	if diff := cmp.Diff(map[string]string{"permission": "library.books.get", "resource": "shelves/1/books/2"}, plainErr.ErrorInfo().Metadata); diff != "" {
		t.Errorf("plain PermissionDenied metadata mismatch (-want +got):\n%s", diff)
	}

	invalidCases := []struct {
		name       string
		domain     string
		permission string
		resource   string
		opts       []Options
	}{
		{"empty domain", "", "library.books.get", "books/1", nil},
		{"empty permission", "library.example.com", " ", "books/1", nil},
		{"invalid utf8 permission", "library.example.com", "\xff", "books/1", nil},
		{"empty resource", "library.example.com", "library.books.get", "\t", nil},
		{"invalid utf8 resource", "library.example.com", "library.books.get", "\xff", nil},
		{"invalid opt metadata key", "library.example.com", "library.books.get", "books/1", []Options{{Metadata: map[string]string{"Bad": "v"}}}},
		{"invalid utf8 on canonical key override", "library.example.com", "library.books.get", "books/1", []Options{{Metadata: map[string]string{"permission": "\xff"}}}},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := PermissionDenied(tc.domain, tc.permission, tc.resource, tc.opts...)
			if !errors.Is(err, ErrInvalidErrorInfo) {
				t.Errorf("PermissionDenied() error = %v, want ErrInvalidErrorInfo", err)
			}
		})
	}
}

func TestErrorFormattingAndCauseIsolation(t *testing.T) {
	cause := errors.New("pq: connection refused at 10.0.0.5:5432")
	info := ErrorInfo{Reason: "BOOK_NOT_FOUND", Domain: "library.example.com"}

	withMsg := MustNew(CodeNotFound, "Book not found.", info, Options{Cause: cause})
	wantWithMsg := "NOT_FOUND [library.example.com/BOOK_NOT_FOUND]: Book not found."
	if got := withMsg.Error(); got != wantWithMsg {
		t.Errorf("Error() = %q, want %q", got, wantWithMsg)
	}
	if strings.Contains(withMsg.Error(), cause.Error()) {
		t.Errorf("Error() leaked cause message: %q", withMsg.Error())
	}
	if !errors.Is(withMsg, cause) {
		t.Errorf("errors.Is(withMsg, cause) = false, want true")
	}
	if got := withMsg.Unwrap(); !errors.Is(got, cause) {
		t.Errorf("Unwrap() = %v, want %v", got, cause)
	}

	withoutMsg := MustNew(CodeInternal, "", info, Options{AllowEmptyMessage: true})
	wantWithoutMsg := "INTERNAL [library.example.com/BOOK_NOT_FOUND]"
	if got := withoutMsg.Error(); got != wantWithoutMsg {
		t.Errorf("Error() = %q, want %q", got, wantWithoutMsg)
	}
}

func TestNilAndZeroErrorSafety(t *testing.T) {
	var nilErr *Error
	zeroErr := &Error{}

	if got := nilErr.Error(); got != "" {
		t.Errorf("(*Error)(nil).Error() = %q, want empty", got)
	}
	if got := nilErr.Unwrap(); got != nil {
		t.Errorf("(*Error)(nil).Unwrap() = %v, want nil", got)
	}
	if got := nilErr.Code(); got != CodeOK {
		t.Errorf("(*Error)(nil).Code() = %v, want CodeOK", got)
	}
	if got := nilErr.Message(); got != "" {
		t.Errorf("(*Error)(nil).Message() = %q, want empty", got)
	}
	if diff := cmp.Diff(ErrorInfo{}, nilErr.ErrorInfo()); diff != "" {
		t.Errorf("(*Error)(nil).ErrorInfo() mismatch (-want +got):\n%s", diff)
	}
	if got := slices.Collect(nilErr.Details()); len(got) != 0 {
		t.Errorf("(*Error)(nil).Details() = %v, want empty", got)
	}
	if nilErr.Is(MatchCode(CodeOK)) {
		t.Errorf("(*Error)(nil).Is(MatchCode(CodeOK)) = true, want false")
	}

	if got := zeroErr.Error(); got != "OK" {
		t.Errorf("(&Error{}).Error() = %q, want %q", got, "OK")
	}
	if got := zeroErr.Unwrap(); got != nil {
		t.Errorf("(&Error{}).Unwrap() = %v, want nil", got)
	}
	if got := zeroErr.Code(); got != CodeOK {
		t.Errorf("(&Error{}).Code() = %v, want CodeOK", got)
	}
	if got := zeroErr.Message(); got != "" {
		t.Errorf("(&Error{}).Message() = %q, want empty", got)
	}
	if diff := cmp.Diff(ErrorInfo{}, zeroErr.ErrorInfo()); diff != "" {
		t.Errorf("(&Error{}).ErrorInfo() mismatch (-want +got):\n%s", diff)
	}
	if got := slices.Collect(zeroErr.Details()); len(got) != 0 {
		t.Errorf("(&Error{}).Details() = %v, want empty", got)
	}
	if zeroErr.Is(MatchCode(CodeOK)) {
		t.Errorf("(&Error{}).Is(MatchCode(CodeOK)) = true, want false")
	}
	if zeroErr.Is(MatchReason("", "")) {
		t.Errorf("(&Error{}).Is(MatchReason(\"\", \"\")) = true, want false")
	}
	if errors.Is(&Error{}, &Error{}) {
		t.Errorf("errors.Is(&Error{}, &Error{}) = true, want false")
	}
	if got, ok := FromError(zeroErr); ok || got != nil {
		t.Errorf("FromError(&Error{}) = (%v, %v), want (nil, false)", got, ok)
	}
	if got, ok := FromError(nilErr); ok || got != nil {
		t.Errorf("FromError((*Error)(nil)) = (%v, %v), want (nil, false)", got, ok)
	}
	if got := CodeOf(zeroErr); got != CodeUnknown {
		t.Errorf("CodeOf(&Error{}) = %v, want CodeUnknown", got)
	}
	if got := CodeOf(nilErr); got != CodeUnknown {
		t.Errorf("CodeOf((*Error)(nil)) = %v, want CodeUnknown", got)
	}
	if got, ok := DetailAs[ErrorInfo](zeroErr); ok || got.Reason != "" || got.Domain != "" {
		t.Errorf("DetailAs[ErrorInfo](&Error{}) = (%v, %v), want (zero, false)", got, ok)
	}
	if got, ok := DetailAs[ErrorInfo](nilErr); ok || got.Reason != "" || got.Domain != "" {
		t.Errorf("DetailAs[ErrorInfo]((*Error)(nil)) = (%v, %v), want (zero, false)", got, ok)
	}
}

func TestMatchingAndExtraction(t *testing.T) {
	cause := errors.New("disk full")
	info := ErrorInfo{
		Reason:   "QUOTA_EXCEEDED",
		Domain:   "storage.example.com",
		Metadata: map[string]string{"bucket": "logs"},
	}
	retry := RetryInfo{RetryDelay: 3 * time.Second}
	statusErr := MustNew(
		CodeResourceExhausted,
		"Storage quota exceeded.",
		info,
		Options{
			Cause:   cause,
			Details: []Detail{retry},
		},
	)

	wrapped := fmt.Errorf("writing object: %w", statusErr)
	joined := errors.Join(errors.New("unrelated"), wrapped)

	sameKey := MustNew(CodeResourceExhausted, "Different message.", ErrorInfo{
		Reason: "QUOTA_EXCEEDED",
		Domain: "storage.example.com",
	})
	diffCode := MustNew(CodeFailedPrecondition, "Different code.", info)
	diffReason := MustNew(CodeResourceExhausted, "Different reason.", ErrorInfo{
		Reason: "RATE_LIMITED",
		Domain: "storage.example.com",
	})
	diffDomain := MustNew(CodeResourceExhausted, "Different domain.", ErrorInfo{
		Reason: "QUOTA_EXCEEDED",
		Domain: "other.example.com",
	})

	for _, err := range []error{statusErr, wrapped, joined} {
		if !errors.Is(err, MatchCode(CodeResourceExhausted)) {
			t.Errorf("errors.Is(%v, MatchCode(CodeResourceExhausted)) = false", err)
		}
		if errors.Is(err, MatchCode(CodeNotFound)) {
			t.Errorf("errors.Is(%v, MatchCode(CodeNotFound)) = true", err)
		}
		if errors.Is(err, MatchCode(CodeOK)) {
			t.Errorf("errors.Is(%v, MatchCode(CodeOK)) = true", err)
		}
		if !errors.Is(err, MatchReason("storage.example.com", "QUOTA_EXCEEDED")) {
			t.Errorf("errors.Is(%v, MatchReason) = false", err)
		}
		if errors.Is(err, MatchReason("storage.example.com", "OTHER")) {
			t.Errorf("errors.Is(%v, wrong MatchReason) = true", err)
		}
		if !errors.Is(err, sameKey) {
			t.Errorf("errors.Is(%v, sameKey) = false", err)
		}
		if errors.Is(err, diffCode) || errors.Is(err, diffReason) || errors.Is(err, diffDomain) {
			t.Errorf("errors.Is(%v, mismatched *Error) = true", err)
		}
		if errors.Is(err, &Error{}) {
			t.Errorf("errors.Is(%v, &Error{}) = true", err)
		}
		if !errors.Is(err, cause) {
			t.Errorf("errors.Is(%v, cause) = false", err)
		}

		extracted, ok := FromError(err)
		if !ok || extracted != statusErr {
			t.Errorf("FromError(%v) = (%v, %v), want (%v, true)", err, extracted, ok, statusErr)
		}
		if got := CodeOf(err); got != CodeResourceExhausted {
			t.Errorf("CodeOf(%v) = %v, want CodeResourceExhausted", err, got)
		}

		gotInfo, ok := DetailAs[ErrorInfo](err)
		if !ok {
			t.Fatalf("DetailAs[ErrorInfo](%v) ok = false", err)
		}
		if diff := cmp.Diff(info, gotInfo); diff != "" {
			t.Errorf("DetailAs[ErrorInfo] mismatch (-want +got):\n%s", diff)
		}

		gotRetry, ok := DetailAs[RetryInfo](err)
		if !ok || gotRetry != retry {
			t.Errorf("DetailAs[RetryInfo] = (%v, %v), want (%v, true)", gotRetry, ok, retry)
		}

		if _, ok := DetailAs[BadRequest](err); ok {
			t.Errorf("DetailAs[BadRequest] ok = true, want false")
		}
		if gotPtr, ok := DetailAs[*RetryInfo](err); ok || gotPtr != nil {
			t.Errorf("DetailAs[*RetryInfo] = (%v, %v), want (nil, false)", gotPtr, ok)
		}
	}

	if got := CodeOf(nil); got != CodeOK {
		t.Errorf("CodeOf(nil) = %v, want CodeOK", got)
	}
	if got := CodeOf(errors.New("plain")); got != CodeUnknown {
		t.Errorf("CodeOf(plain) = %v, want CodeUnknown", got)
	}
	if _, ok := FromError(nil); ok {
		t.Errorf("FromError(nil) ok = true, want false")
	}
	if _, ok := FromError(errors.New("plain")); ok {
		t.Errorf("FromError(plain) ok = true, want false")
	}
	if _, ok := DetailAs[ErrorInfo](nil); ok {
		t.Errorf("DetailAs[ErrorInfo](nil) ok = true, want false")
	}
	if got := MatchCode(CodeNotFound).Error(); got != "aipstatus: code NOT_FOUND" {
		t.Errorf("MatchCode.Error() = %q", got)
	}
	if got := MatchCode(Code(99)).Error(); got != "aipstatus: code CODE(99)" {
		t.Errorf("MatchCode(99).Error() = %q", got)
	}
	if got := MatchReason("a.com", "BAD_INPUT").Error(); got != "aipstatus: reason a.com/BAD_INPUT" {
		t.Errorf("MatchReason.Error() = %q", got)
	}
}

func TestIsCodeAndIsReason(t *testing.T) {
	var nilErr *Error
	inner := MustNew(CodeNotFound, "Book not found.", ErrorInfo{Reason: "BOOK_NOT_FOUND", Domain: "library.example.com"})
	outer := MustNew(CodeUnavailable, "Upstream failed.", ErrorInfo{Reason: "UPSTREAM_DOWN", Domain: "edge.example.com"}, Options{Cause: inner})
	wrapped := fmt.Errorf("rpc: %w", inner)
	joined := errors.Join(errors.New("plain"), wrapped)

	codeTests := []struct {
		name string
		err  error
		code Code
		want bool
	}{
		{"nil err", nil, CodeNotFound, false},
		{"typed nil err", nilErr, CodeNotFound, false},
		{"zero err", &Error{}, CodeNotFound, false},
		{"CodeOK", inner, CodeOK, false},
		{"out of range code", inner, Code(99), false},
		{"plain err", errors.New("plain"), CodeNotFound, false},
		{"direct match", inner, CodeNotFound, true},
		{"direct mismatch without cause", inner, CodeInternal, false},
		{"outer direct match", outer, CodeUnavailable, true},
		{"outer cause match", outer, CodeNotFound, true},
		{"outer mismatch", outer, CodePermissionDenied, false},
		{"wrapped match", wrapped, CodeNotFound, true},
		{"wrapped mismatch", wrapped, CodeInternal, false},
		{"joined match", joined, CodeNotFound, true},
	}

	for _, tt := range codeTests {
		t.Run("IsCode/"+tt.name, func(t *testing.T) {
			if got := IsCode(tt.err, tt.code); got != tt.want {
				t.Errorf("IsCode(%v, %v) = %v, want %v", tt.err, tt.code, got, tt.want)
			}
		})
	}

	reasonTests := []struct {
		name   string
		err    error
		domain string
		reason string
		want   bool
	}{
		{"nil err", nil, "library.example.com", "BOOK_NOT_FOUND", false},
		{"typed nil err", nilErr, "library.example.com", "BOOK_NOT_FOUND", false},
		{"zero err", &Error{}, "library.example.com", "BOOK_NOT_FOUND", false},
		{"empty domain", inner, "", "BOOK_NOT_FOUND", false},
		{"empty reason", inner, "library.example.com", "", false},
		{"plain err", errors.New("plain"), "library.example.com", "BOOK_NOT_FOUND", false},
		{"direct match", inner, "library.example.com", "BOOK_NOT_FOUND", true},
		{"direct mismatch without cause", inner, "library.example.com", "OTHER", false},
		{"outer direct match", outer, "edge.example.com", "UPSTREAM_DOWN", true},
		{"outer cause match", outer, "library.example.com", "BOOK_NOT_FOUND", true},
		{"outer mismatch", outer, "edge.example.com", "OTHER", false},
		{"wrapped match", wrapped, "library.example.com", "BOOK_NOT_FOUND", true},
		{"wrapped mismatch", wrapped, "other.example.com", "BOOK_NOT_FOUND", false},
		{"joined match", joined, "library.example.com", "BOOK_NOT_FOUND", true},
	}

	for _, tt := range reasonTests {
		t.Run("IsReason/"+tt.name, func(t *testing.T) {
			if got := IsReason(tt.err, tt.domain, tt.reason); got != tt.want {
				t.Errorf("IsReason(%v, %q, %q) = %v, want %v", tt.err, tt.domain, tt.reason, got, tt.want)
			}
		})
	}
}

func TestWithDomainAndRewriteDefaultDomain(t *testing.T) {
	var nilErr *Error
	cause := errors.New("parse failed")
	origMeta := map[string]string{"field": "name"}
	origDetail := RetryInfo{RetryDelay: 2 * time.Second}

	defaultRootErr := MustNew(
		CodeInvalidArgument,
		"Invalid name.",
		ErrorInfo{Reason: "INVALID_NAME", Domain: defaultDomainPrefix, Metadata: origMeta},
		Options{Cause: cause, Details: []Detail{origDetail}},
	)
	defaultSubErr := MustNew(
		CodeInvalidArgument,
		"Invalid name.",
		ErrorInfo{Reason: "INVALID_NAME", Domain: defaultDomainPrefix + "/resourcename", Metadata: origMeta},
		Options{Cause: cause, Details: []Detail{origDetail}},
	)
	lookalikeErr := MustNew(
		CodeInvalidArgument,
		"Invalid name.",
		ErrorInfo{Reason: "INVALID_NAME", Domain: defaultDomainPrefix + "-extra"},
	)
	customErr := MustNew(
		CodeNotFound,
		"Book not found.",
		ErrorInfo{Reason: "BOOK_NOT_FOUND", Domain: "library.example.com", Metadata: origMeta},
		Options{Cause: cause, Details: []Detail{origDetail}},
	)
	plainErr := errors.New("plain")
	zeroErr := &Error{}

	t.Run("WithDomain unchanged cases", func(t *testing.T) {
		unchanged := []struct {
			name   string
			err    error
			domain string
		}{
			{"nil error", nil, "api.example.com"},
			{"typed nil error", nilErr, "api.example.com"},
			{"zero error", zeroErr, "api.example.com"},
			{"plain error", plainErr, "api.example.com"},
			{"empty domain", customErr, ""},
			{"whitespace domain", customErr, "api example.com"},
			{"same domain", customErr, "library.example.com"},
		}
		for _, tc := range unchanged {
			t.Run(tc.name, func(t *testing.T) {
				if got := WithDomain(tc.err, tc.domain); any(got) != any(tc.err) {
					t.Errorf("WithDomain() = %v, want unchanged %v", got, tc.err)
				}
			})
		}
	})

	t.Run("WithDomain rewrites and preserves fields without mutating original", func(t *testing.T) {
		for _, in := range []error{customErr, fmt.Errorf("wrap: %w", customErr)} {
			got := WithDomain(in, "books.example.com")
			rewritten, ok := FromError(got)
			if !ok {
				t.Fatalf("FromError(WithDomain()) ok = false")
			}
			if rewritten == customErr {
				t.Fatal("WithDomain() returned original pointer")
			}
			if customErr.ErrorInfo().Domain != "library.example.com" {
				t.Fatalf("original mutated: domain = %q", customErr.ErrorInfo().Domain)
			}
			if rewritten.Code() != CodeNotFound || rewritten.Message() != "Book not found." {
				t.Errorf("code/message changed: (%v, %q)", rewritten.Code(), rewritten.Message())
			}
			wantInfo := ErrorInfo{Reason: "BOOK_NOT_FOUND", Domain: "books.example.com", Metadata: origMeta}
			if diff := cmp.Diff(wantInfo, rewritten.ErrorInfo()); diff != "" {
				t.Errorf("ErrorInfo mismatch (-want +got):\n%s", diff)
			}
			if !errors.Is(rewritten, cause) {
				t.Errorf("cause not preserved")
			}
			if gotDetail, ok := DetailAs[RetryInfo](rewritten); !ok || gotDetail != origDetail {
				t.Errorf("DetailAs[RetryInfo] = (%v, %v), want (%v, true)", gotDetail, ok, origDetail)
			}
		}
	})

	t.Run("RewriteDefaultDomain", func(t *testing.T) {
		tests := []struct {
			name        string
			err         error
			domain      string
			wantDomain  string
			wantChanged bool
		}{
			{"nil error", nil, "api.example.com", "", false},
			{"plain error", plainErr, "api.example.com", "", false},
			{"invalid domain", defaultSubErr, "bad domain", defaultDomainPrefix + "/resourcename", false},
			{"custom domain untouched", customErr, "api.example.com", "library.example.com", false},
			{"lookalike domain untouched", lookalikeErr, "api.example.com", defaultDomainPrefix + "-extra", false},
			{"same default domain unchanged", defaultRootErr, defaultDomainPrefix, defaultDomainPrefix, false},
			{"exact default root rewritten", defaultRootErr, "api.example.com", "api.example.com", true},
			{"subpackage default rewritten", defaultSubErr, "api.example.com", "api.example.com", true},
			{"wrapped subpackage default rewritten", fmt.Errorf("validate: %w", defaultSubErr), "api.example.com", "api.example.com", true},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				got := RewriteDefaultDomain(tc.err, tc.domain)
				if !tc.wantChanged {
					if any(got) != any(tc.err) {
						t.Errorf("RewriteDefaultDomain() = %v, want unchanged %v", got, tc.err)
					}
					return
				}
				rewritten, ok := FromError(got)
				if !ok {
					t.Fatalf("FromError(RewriteDefaultDomain()) ok = false")
				}
				if rewritten.ErrorInfo().Domain != tc.wantDomain {
					t.Errorf("Domain = %q, want %q", rewritten.ErrorInfo().Domain, tc.wantDomain)
				}
				if !errors.Is(rewritten, cause) {
					t.Errorf("cause not preserved")
				}
				if d, ok := DetailAs[RetryInfo](rewritten); !ok || d != origDetail {
					t.Errorf("DetailAs[RetryInfo] = (%v, %v), want (%v, true)", d, ok, origDetail)
				}
			})
		}

		if defaultRootErr.ErrorInfo().Domain != defaultDomainPrefix {
			t.Errorf("defaultRootErr mutated: %q", defaultRootErr.ErrorInfo().Domain)
		}
		if defaultSubErr.ErrorInfo().Domain != defaultDomainPrefix+"/resourcename" {
			t.Errorf("defaultSubErr mutated: %q", defaultSubErr.ErrorInfo().Domain)
		}
	})
}

type customAsError struct {
	target *Error
	inner  error
}

func (c customAsError) Error() string {
	return "custom as wrapper"
}

func (c customAsError) Unwrap() error {
	return c.inner
}

func (c customAsError) As(target any) bool {
	if dst, ok := target.(**Error); ok {
		*dst = c.target
		return true
	}
	return false
}

func TestFromErrorSkipsNilAndZeroErrors(t *testing.T) {
	var nilErr *Error
	retry := RetryInfo{RetryDelay: 2 * time.Second}
	validErr := MustNew(
		CodeUnavailable,
		"Backend unavailable.",
		ErrorInfo{Reason: "BACKEND_DOWN", Domain: "api.example.com"},
		Options{Details: []Detail{retry}},
	)

	matchingTrees := []struct {
		name string
		err  error
	}{
		{
			name: "join leading zero error",
			err:  errors.Join(&Error{}, validErr),
		},
		{
			name: "join leading nil typed error",
			err:  errors.Join(nilErr, validErr),
		},
		{
			name: "join wrapped zero error then wrapped valid error",
			err:  errors.Join(fmt.Errorf("outer zero: %w", &Error{}), fmt.Errorf("outer valid: %w", validErr)),
		},
		{
			name: "nested joins with nil and zero before valid",
			err: errors.Join(
				errors.Join(nilErr, &Error{}),
				errors.Join(errors.New("plain"), fmt.Errorf("nested: %w", validErr)),
			),
		},
		{
			name: "custom As returning zero error before valid in join",
			err:  errors.Join(customAsError{target: &Error{}}, validErr),
		},
		{
			name: "custom As returning zero error wrapping valid error",
			err:  customAsError{target: &Error{}, inner: validErr},
		},
		{
			name: "custom As returning valid error after leading zero error",
			err:  errors.Join(&Error{}, customAsError{target: validErr}),
		},
	}

	for _, tt := range matchingTrees {
		t.Run(tt.name, func(t *testing.T) {
			if !strings.Contains(tt.name, "custom As returning valid") {
				if !errors.Is(tt.err, MatchCode(CodeUnavailable)) {
					t.Errorf("errors.Is(_, MatchCode(CodeUnavailable)) = false, want true")
				}
				if !errors.Is(tt.err, MatchReason("api.example.com", "BACKEND_DOWN")) {
					t.Errorf("errors.Is(_, MatchReason) = false, want true")
				}
				if !errors.Is(tt.err, validErr) {
					t.Errorf("errors.Is(_, validErr) = false, want true")
				}
			}

			got, ok := FromError(tt.err)
			if !ok || got != validErr {
				t.Errorf("FromError() = (%v, %v), want (%v, true)", got, ok, validErr)
			}
			if code := CodeOf(tt.err); code != CodeUnavailable {
				t.Errorf("CodeOf() = %v, want CodeUnavailable", code)
			}
			gotRetry, ok := DetailAs[RetryInfo](tt.err)
			if !ok || gotRetry != retry {
				t.Errorf("DetailAs[RetryInfo]() = (%v, %v), want (%v, true)", gotRetry, ok, retry)
			}
		})
	}

	nonMatchingTrees := []struct {
		name string
		err  error
	}{
		{
			name: "wrapped zero error only",
			err:  fmt.Errorf("wrapped zero: %w", &Error{}),
		},
		{
			name: "wrapped nil typed error only",
			err:  fmt.Errorf("wrapped nil: %w", nilErr),
		},
		{
			name: "join zero and nil errors only",
			err:  errors.Join(&Error{}, nilErr, errors.New("plain")),
		},
		{
			name: "custom As returning zero error without valid inner",
			err:  customAsError{target: &Error{}, inner: errors.New("plain")},
		},
	}

	for _, tt := range nonMatchingTrees {
		t.Run(tt.name, func(t *testing.T) {
			if got, ok := FromError(tt.err); ok || got != nil {
				t.Errorf("FromError() = (%v, %v), want (nil, false)", got, ok)
			}
			if code := CodeOf(tt.err); code != CodeUnknown {
				t.Errorf("CodeOf() = %v, want CodeUnknown", code)
			}
			if _, ok := DetailAs[ErrorInfo](tt.err); ok {
				t.Errorf("DetailAs[ErrorInfo]() ok = true, want false")
			}
		})
	}
}

func TestImmutabilityAndDetailsIterator(t *testing.T) {
	meta := map[string]string{"resource": "books/1"}
	future := int64(25)
	quotaDims := map[string]string{"region": "us-central1"}
	locMsg := &LocalizedMessage{Locale: DefaultLocale, Message: "Invalid field."}

	badReq := BadRequest{
		FieldViolations: []FieldViolation{
			{Field: "title", Description: "required", LocalizedMessage: locMsg},
		},
	}
	quota := QuotaFailure{
		Violations: []QuotaViolation{
			{
				Subject:          "project:1",
				QuotaDimensions:  quotaDims,
				QuotaValue:       10,
				FutureQuotaValue: &future,
			},
		},
	}

	statusErr := MustNew(
		CodeInvalidArgument,
		"Invalid book.",
		ErrorInfo{Reason: "INVALID_BOOK", Domain: "library.example.com", Metadata: meta},
		Options{Details: []Detail{badReq}},
		Options{Details: []Detail{quota}},
	)

	meta["resource"] = "mutated"
	badReq.FieldViolations[0].Field = "mutated"
	locMsg.Message = "mutated"
	quotaDims["region"] = "mutated"
	future = 999

	gotInfo := statusErr.ErrorInfo()
	if gotInfo.Metadata["resource"] != "books/1" {
		t.Fatalf("input Metadata mutation leaked: %v", gotInfo.Metadata)
	}
	gotInfo.Metadata["resource"] = "caller-mutated"
	if statusErr.ErrorInfo().Metadata["resource"] != "books/1" {
		t.Fatalf("ErrorInfo() output mutation leaked")
	}

	gotBadReq, ok := DetailAs[BadRequest](statusErr)
	if !ok {
		t.Fatal("DetailAs[BadRequest] failed")
	}
	if gotBadReq.FieldViolations[0].Field != "title" || gotBadReq.FieldViolations[0].LocalizedMessage.Message != "Invalid field." {
		t.Fatalf("input BadRequest mutation leaked: %+v", gotBadReq)
	}
	gotBadReq.FieldViolations[0].Field = "caller-mutated"
	gotBadReq.FieldViolations[0].LocalizedMessage.Message = "caller-mutated"
	gotBadReq2, _ := DetailAs[BadRequest](statusErr)
	if gotBadReq2.FieldViolations[0].Field != "title" || gotBadReq2.FieldViolations[0].LocalizedMessage.Message != "Invalid field." {
		t.Fatalf("DetailAs[BadRequest] output mutation leaked: %+v", gotBadReq2)
	}

	gotQuota, ok := DetailAs[QuotaFailure](statusErr)
	if !ok {
		t.Fatal("DetailAs[QuotaFailure] failed")
	}
	if gotQuota.Violations[0].QuotaDimensions["region"] != "us-central1" || *gotQuota.Violations[0].FutureQuotaValue != 25 {
		t.Fatalf("input QuotaFailure mutation leaked: %+v", gotQuota)
	}
	gotQuota.Violations[0].QuotaDimensions["region"] = "caller-mutated"
	*gotQuota.Violations[0].FutureQuotaValue = 1234
	gotQuota2, _ := DetailAs[QuotaFailure](statusErr)
	if gotQuota2.Violations[0].QuotaDimensions["region"] != "us-central1" || *gotQuota2.Violations[0].FutureQuotaValue != 25 {
		t.Fatalf("DetailAs[QuotaFailure] output mutation leaked: %+v", gotQuota2)
	}

	var order []string
	for d := range statusErr.Details() {
		switch v := d.(type) {
		case ErrorInfo:
			order = append(order, "ErrorInfo")
			v.Metadata["resource"] = "iter-mutated"
		case BadRequest:
			order = append(order, "BadRequest")
			v.FieldViolations[0].Field = "iter-mutated"
		case QuotaFailure:
			order = append(order, "QuotaFailure")
		}
	}
	wantOrder := []string{"ErrorInfo", "BadRequest", "QuotaFailure"}
	if diff := cmp.Diff(wantOrder, order); diff != "" {
		t.Errorf("Details() order mismatch (-want +got):\n%s", diff)
	}
	if statusErr.ErrorInfo().Metadata["resource"] != "books/1" {
		t.Errorf("Details() ErrorInfo mutation leaked")
	}

	count := 0
	for range statusErr.Details() {
		count++
		if count == 1 {
			break
		}
	}
	if count != 1 {
		t.Errorf("early break count = %d, want 1", count)
	}

	count = 0
	for range statusErr.Details() {
		count++
		if count == 2 {
			break
		}
	}
	if count != 2 {
		t.Errorf("early break at 2 count = %d, want 2", count)
	}
}

func BenchmarkNew(b *testing.B) {
	info := ErrorInfo{
		Reason:   "RESOURCE_AVAILABILITY",
		Domain:   "compute.googleapis.com",
		Metadata: map[string]string{"zone": "us-east1-a"},
	}
	opts := Options{Details: []Detail{RetryInfo{RetryDelay: 5 * time.Second}}}

	b.ReportAllocs()
	for b.Loop() {
		_, err := New(CodeResourceExhausted, "Zone has no capacity.", info, opts)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDetailAs(b *testing.B) {
	statusErr := MustNew(
		CodeResourceExhausted,
		"Zone has no capacity.",
		ErrorInfo{
			Reason:   "RESOURCE_AVAILABILITY",
			Domain:   "compute.googleapis.com",
			Metadata: map[string]string{"zone": "us-east1-a"},
		},
		Options{
			Details: []Detail{
				RetryInfo{RetryDelay: 5 * time.Second},
				RequestInfo{RequestID: "req-123"},
			},
		},
	)
	wrapped := fmt.Errorf("create instance: %w", statusErr)

	b.ReportAllocs()
	for b.Loop() {
		ri, ok := DetailAs[RetryInfo](wrapped)
		if !ok || ri.RetryDelay != 5*time.Second {
			b.Fatal("unexpected result")
		}
	}
}

func BenchmarkIsCode(b *testing.B) {
	statusErr := MustNew(
		CodeNotFound,
		"Book not found.",
		ErrorInfo{Reason: "BOOK_NOT_FOUND", Domain: "library.example.com"},
	)
	wrapped := fmt.Errorf("load book: %w", statusErr)

	b.Run("direct", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if !IsCode(statusErr, CodeNotFound) {
				b.Fatal("expected match")
			}
		}
	})

	b.Run("wrapped", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if !IsCode(wrapped, CodeNotFound) {
				b.Fatal("expected match")
			}
		}
	})
}

func BenchmarkIsReason(b *testing.B) {
	statusErr := MustNew(
		CodeNotFound,
		"Book not found.",
		ErrorInfo{Reason: "BOOK_NOT_FOUND", Domain: "library.example.com"},
	)
	wrapped := fmt.Errorf("load book: %w", statusErr)

	b.Run("direct", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if !IsReason(statusErr, "library.example.com", "BOOK_NOT_FOUND") {
				b.Fatal("expected match")
			}
		}
	})

	b.Run("wrapped", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if !IsReason(wrapped, "library.example.com", "BOOK_NOT_FOUND") {
				b.Fatal("expected match")
			}
		}
	})
}

func BenchmarkRewriteDefaultDomain(b *testing.B) {
	defaultErr := MustNew(
		CodeInvalidArgument,
		"Invalid name.",
		ErrorInfo{Reason: "INVALID_NAME", Domain: defaultDomainPrefix + "/resourcename"},
	)
	customErr := MustNew(
		CodeNotFound,
		"Book not found.",
		ErrorInfo{Reason: "BOOK_NOT_FOUND", Domain: "library.example.com"},
	)

	b.Run("rewrite", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if got := RewriteDefaultDomain(defaultErr, "library.example.com"); got == nil {
				b.Fatal("unexpected nil")
			}
		}
	})

	b.Run("passthrough", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if got := RewriteDefaultDomain(customErr, "other.example.com"); any(got) != any(customErr) {
				b.Fatal("expected unchanged error")
			}
		}
	})
}
