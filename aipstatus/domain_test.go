package aipstatus

import (
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

func TestNewDomainAndMustNewDomain(t *testing.T) {
	d, err := NewDomain("library.example.com")
	if err != nil {
		t.Fatalf("NewDomain() unexpected error: %v", err)
	}
	if d.String() != "library.example.com" {
		t.Errorf("String() = %q, want %q", d.String(), "library.example.com")
	}

	var nilDomain *Domain
	if nilDomain.String() != "" {
		t.Errorf("(*Domain)(nil).String() = %q, want empty", nilDomain.String())
	}
	if (&Domain{}).String() != "" {
		t.Errorf("(&Domain{}).String() = %q, want empty", (&Domain{}).String())
	}

	invalid := []string{"", " ", "library.example.com foo", "library.example.com\t", "library.example.com\x00", "library.example.com\x7f", "exämple.com"}
	for _, raw := range invalid {
		t.Run("invalid/"+raw, func(t *testing.T) {
			if got, err := NewDomain(raw); !errors.Is(err, ErrInvalidErrorInfo) || got != nil {
				t.Errorf("NewDomain(%q) = (%v, %v), want (nil, ErrInvalidErrorInfo)", raw, got, err)
			}
		})
	}

	must := MustNewDomain("books.example.com")
	if must.String() != "books.example.com" {
		t.Errorf("MustNewDomain().String() = %q, want %q", must.String(), "books.example.com")
	}

	defer func() {
		r := recover()
		err, ok := r.(error)
		if !ok || !errors.Is(err, ErrInvalidErrorInfo) {
			t.Fatalf("MustNewDomain(\"\") panic = %v, want ErrInvalidErrorInfo", r)
		}
	}()
	_ = MustNewDomain("")
}

func TestDomainBuilders(t *testing.T) {
	d := MustNewDomain("library.example.com")
	cause := errors.New("backend failure")

	tests := []struct {
		name        string
		build       func() *Error
		wantCode    Code
		wantReason  string
		wantMessage string
		wantMeta    map[string]string
		wantCause   error
	}{
		{
			name: "New",
			build: func() *Error {
				return d.New(CodeOutOfRange, "PAGE_OUT_OF_RANGE", "Page exceeds bounds.", Options{Cause: cause})
			},
			wantCode:    CodeOutOfRange,
			wantReason:  "PAGE_OUT_OF_RANGE",
			wantMessage: "Page exceeds bounds.",
			wantCause:   cause,
		},
		{
			name: "NotFound",
			build: func() *Error {
				return d.NotFound("BOOK_NOT_FOUND", "Book not found.", Options{Metadata: map[string]string{"book": "books/1"}})
			},
			wantCode:    CodeNotFound,
			wantReason:  "BOOK_NOT_FOUND",
			wantMessage: "Book not found.",
			wantMeta:    map[string]string{"book": "books/1"},
		},
		{
			name:        "InvalidArgument",
			build:       func() *Error { return d.InvalidArgument("INVALID_PAGE_SIZE", "Page size must be positive.") },
			wantCode:    CodeInvalidArgument,
			wantReason:  "INVALID_PAGE_SIZE",
			wantMessage: "Page size must be positive.",
		},
		{
			name:        "AlreadyExists",
			build:       func() *Error { return d.AlreadyExists("BOOK_EXISTS", "Book already exists.") },
			wantCode:    CodeAlreadyExists,
			wantReason:  "BOOK_EXISTS",
			wantMessage: "Book already exists.",
		},
		{
			name:        "FailedPrecondition",
			build:       func() *Error { return d.FailedPrecondition("SHELF_ARCHIVED", "Shelf is archived.") },
			wantCode:    CodeFailedPrecondition,
			wantReason:  "SHELF_ARCHIVED",
			wantMessage: "Shelf is archived.",
		},
		{
			name:        "Aborted",
			build:       func() *Error { return d.Aborted("ETAG_MISMATCH", "ETag mismatch.") },
			wantCode:    CodeAborted,
			wantReason:  "ETAG_MISMATCH",
			wantMessage: "ETag mismatch.",
		},
		{
			name:        "PermissionDenied",
			build:       func() *Error { return d.PermissionDenied("library.books.get", "books/1", Options{Cause: cause}) },
			wantCode:    CodePermissionDenied,
			wantReason:  "PERMISSION_DENIED",
			wantMessage: "Permission 'library.books.get' denied on resource 'books/1' (or it might not exist).",
			wantMeta:    map[string]string{"permission": "library.books.get", "resource": "books/1"},
			wantCause:   cause,
		},
		{
			name:        "ResourceExhausted",
			build:       func() *Error { return d.ResourceExhausted("QUOTA_EXCEEDED", "Quota exceeded.") },
			wantCode:    CodeResourceExhausted,
			wantReason:  "QUOTA_EXCEEDED",
			wantMessage: "Quota exceeded.",
		},
		{
			name:        "Unauthenticated",
			build:       func() *Error { return d.Unauthenticated("TOKEN_EXPIRED", "Token expired.") },
			wantCode:    CodeUnauthenticated,
			wantReason:  "TOKEN_EXPIRED",
			wantMessage: "Token expired.",
		},
		{
			name:        "Internal",
			build:       func() *Error { return d.Internal("STORAGE_CORRUPT", "Internal error.", Options{Cause: cause}) },
			wantCode:    CodeInternal,
			wantReason:  "STORAGE_CORRUPT",
			wantMessage: "Internal error.",
			wantCause:   cause,
		},
		{
			name: "Unavailable",
			build: func() *Error {
				return d.Unavailable("BACKEND_OVERLOADED", "Try again later.", Options{Details: []Detail{RetryInfo{RetryDelay: time.Second}}})
			},
			wantCode:    CodeUnavailable,
			wantReason:  "BACKEND_OVERLOADED",
			wantMessage: "Try again later.",
		},
		{
			name:        "FieldError",
			build:       func() *Error { return d.FieldError("TITLE_REQUIRED", "book.title", "Title must not be empty.") },
			wantCode:    CodeInvalidArgument,
			wantReason:  "TITLE_REQUIRED",
			wantMessage: "Title must not be empty.",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.build()
			if got.Code() != tt.wantCode {
				t.Errorf("Code() = %v, want %v", got.Code(), tt.wantCode)
			}
			if got.Message() != tt.wantMessage {
				t.Errorf("Message() = %q, want %q", got.Message(), tt.wantMessage)
			}
			wantInfo := ErrorInfo{
				Reason:   tt.wantReason,
				Domain:   "library.example.com",
				Metadata: tt.wantMeta,
			}
			if diff := cmp.Diff(wantInfo, got.ErrorInfo()); diff != "" {
				t.Errorf("ErrorInfo() mismatch (-want +got):\n%s", diff)
			}
			if tt.wantCause != nil && !errors.Is(got, tt.wantCause) {
				t.Errorf("cause mismatch: Unwrap() = %v, want %v", got.Unwrap(), tt.wantCause)
			}
		})
	}
}

func TestDomainFieldError(t *testing.T) {
	d := MustNewDomain("library.example.com")
	cause := errors.New("validation failed")
	help := Help{Links: []HelpLink{{Description: "Docs", URL: "https://example.com/docs"}}}

	got := d.FieldError(
		"TITLE_REQUIRED",
		"book.title",
		"Title must not be empty.",
		Options{
			Cause:    cause,
			Metadata: map[string]string{"book": "books/1"},
			Details:  []Detail{help},
		},
	)

	if !IsCode(got, CodeInvalidArgument) || !IsReason(got, "library.example.com", "TITLE_REQUIRED") {
		t.Fatalf("unexpected code/reason: %v", got)
	}
	if !errors.Is(got, cause) {
		t.Errorf("cause not preserved")
	}

	wantBadReq := BadRequest{
		FieldViolations: []FieldViolation{
			{Field: "book.title", Description: "Title must not be empty.", Reason: "TITLE_REQUIRED"},
		},
	}
	gotBadReq, ok := DetailAs[BadRequest](got)
	if !ok {
		t.Fatalf("DetailAs[BadRequest] ok = false")
	}
	if diff := cmp.Diff(wantBadReq, gotBadReq); diff != "" {
		t.Errorf("BadRequest mismatch (-want +got):\n%s", diff)
	}

	var details []Detail
	for det := range got.Details() {
		details = append(details, det)
	}
	wantDetails := []Detail{
		ErrorInfo{Reason: "TITLE_REQUIRED", Domain: "library.example.com", Metadata: map[string]string{"book": "books/1"}},
		wantBadReq,
		help,
	}
	if diff := cmp.Diff(wantDetails, details); diff != "" {
		t.Errorf("Details() mismatch (-want +got):\n%s", diff)
	}

	panicCases := []struct {
		name    string
		fn      func()
		wantErr error
	}{
		{
			name: "duplicate BadRequest",
			fn: func() {
				_ = d.FieldError("TITLE_REQUIRED", "book.title", "Title must not be empty.", Options{
					Details: []Detail{BadRequest{FieldViolations: []FieldViolation{{Field: "other", Description: "bad"}}}},
				})
			},
			wantErr: ErrDuplicateDetail,
		},
		{
			name: "empty field",
			fn: func() {
				_ = d.FieldError("TITLE_REQUIRED", " ", "Title must not be empty.")
			},
			wantErr: ErrInvalidDetail,
		},
		{
			name: "invalid reason",
			fn: func() {
				_ = d.FieldError("bad_reason", "book.title", "Title must not be empty.")
			},
			wantErr: ErrInvalidErrorInfo,
		},
	}

	for _, tc := range panicCases {
		t.Run(tc.name, func(t *testing.T) {
			assertPanicsWith(t, tc.fn, tc.wantErr)
		})
	}
}

func TestDomainNilAndZeroPanic(t *testing.T) {
	var nilDomain *Domain
	zeroDomain := &Domain{}

	for _, target := range []struct {
		name string
		d    *Domain
	}{
		{"nil", nilDomain},
		{"zero", zeroDomain},
	} {
		builders := []struct {
			name string
			fn   func()
		}{
			{"New", func() { _ = target.d.New(CodeNotFound, "BOOK_NOT_FOUND", "missing") }},
			{"NotFound", func() { _ = target.d.NotFound("BOOK_NOT_FOUND", "missing") }},
			{"InvalidArgument", func() { _ = target.d.InvalidArgument("BAD_INPUT", "bad") }},
			{"AlreadyExists", func() { _ = target.d.AlreadyExists("BOOK_EXISTS", "exists") }},
			{"FailedPrecondition", func() { _ = target.d.FailedPrecondition("BAD_STATE", "bad state") }},
			{"Aborted", func() { _ = target.d.Aborted("CONFLICT", "conflict") }},
			{"PermissionDenied", func() { _ = target.d.PermissionDenied("books.get", "books/1") }},
			{"ResourceExhausted", func() { _ = target.d.ResourceExhausted("QUOTA_EXCEEDED", "quota") }},
			{"Unauthenticated", func() { _ = target.d.Unauthenticated("NO_AUTH", "unauth") }},
			{"Internal", func() { _ = target.d.Internal("INTERNAL_ERR", "internal") }},
			{"Unavailable", func() { _ = target.d.Unavailable("DOWN", "down") }},
			{"FieldError", func() { _ = target.d.FieldError("BAD_FIELD", "title", "bad") }},
		}

		for _, b := range builders {
			t.Run(target.name+"/"+b.name, func(t *testing.T) {
				assertPanicsWith(t, b.fn, ErrInvalidErrorInfo)
			})
		}
	}

	d := MustNewDomain("library.example.com")
	t.Run("PermissionDenied invalid permission panics", func(t *testing.T) {
		assertPanicsWith(t, func() { _ = d.PermissionDenied("", "books/1") }, ErrInvalidErrorInfo)
	})
}

func assertPanicsWith(t *testing.T, fn func(), wantErr error) {
	t.Helper()
	defer func() {
		r := recover()
		if r == nil {
			t.Fatalf("expected panic wrapping %v, got none", wantErr)
		}
		err, ok := r.(error)
		if !ok || !errors.Is(err, wantErr) {
			t.Fatalf("panic = %v, want error wrapping %v", r, wantErr)
		}
	}()
	fn()
}

func BenchmarkDomainNotFound(b *testing.B) {
	d := MustNewDomain("library.example.com")

	b.ReportAllocs()
	for b.Loop() {
		if err := d.NotFound("BOOK_NOT_FOUND", "Book not found."); err == nil {
			b.Fatal("unexpected nil")
		}
	}
}

func BenchmarkDomainFieldError(b *testing.B) {
	d := MustNewDomain("library.example.com")

	b.ReportAllocs()
	for b.Loop() {
		if err := d.FieldError("TITLE_REQUIRED", "book.title", "Title must not be empty."); err == nil {
			b.Fatal("unexpected nil")
		}
	}
}
