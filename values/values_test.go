package values_test

import (
	"errors"
	"testing"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/values"
)

func assertStatusError(t *testing.T, err error, wantCode aipstatus.Code, wantReason string, wantCause error, wantField, wantDomain string) {
	t.Helper()
	if err == nil {
		t.Fatalf("got nil error, want %v (%s)", wantCause, wantReason)
	}
	if !errors.Is(err, wantCause) {
		t.Errorf("errors.Is(%v, %v) = false, want true", err, wantCause)
	}
	if got := aipstatus.CodeOf(err); got != wantCode {
		t.Errorf("CodeOf(err) = %v, want %v", got, wantCode)
	}
	info, ok := aipstatus.DetailAs[aipstatus.ErrorInfo](err)
	if !ok {
		t.Fatalf("DetailAs[ErrorInfo](%v) = false, want true", err)
	}
	if info.Reason != wantReason {
		t.Errorf("ErrorInfo.Reason = %q, want %q", info.Reason, wantReason)
	}
	if wantDomain == "" {
		wantDomain = values.DefaultErrorDomain
	}
	if info.Domain != wantDomain {
		t.Errorf("ErrorInfo.Domain = %q, want %q", info.Domain, wantDomain)
	}
	br, hasBR := aipstatus.DetailAs[aipstatus.BadRequest](err)
	if wantField == "" {
		if hasBR {
			t.Errorf("unexpected BadRequest detail: %+v", br)
		}
		return
	}
	if !hasBR {
		t.Fatalf("DetailAs[BadRequest](%v) = false, want field %q", err, wantField)
	}
	if len(br.FieldViolations) != 1 {
		t.Fatalf("len(FieldViolations) = %d, want 1", len(br.FieldViolations))
	}
	if br.FieldViolations[0].Field != wantField {
		t.Errorf("FieldViolation.Field = %q, want %q", br.FieldViolations[0].Field, wantField)
	}
	if br.FieldViolations[0].Reason != wantReason {
		t.Errorf("FieldViolation.Reason = %q, want %q", br.FieldViolations[0].Reason, wantReason)
	}
}

func assertInvalidOption(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("got nil error, want ErrInvalidOption")
	}
	if !errors.Is(err, values.ErrInvalidOption) {
		t.Errorf("errors.Is(%v, ErrInvalidOption) = false, want true", err)
	}
	if _, ok := aipstatus.FromError(err); ok {
		t.Errorf("FromError(%v) = true, want plain error for ErrInvalidOption", err)
	}
}

func TestSharedErrorOptions(t *testing.T) {
	t.Run("custom field and domain merged across structs", func(t *testing.T) {
		_, err := values.ParseUUIDv4("not-a-uuid",
			values.UUIDOptions{Field: "request_id"},
			values.UUIDOptions{ErrorDomain: "api.example.com"},
		)
		assertStatusError(
			t,
			err,
			aipstatus.CodeInvalidArgument,
			values.ReasonInvalidUUID,
			values.ErrInvalidUUID,
			"request_id",
			"api.example.com",
		)
	})

	t.Run("invalid field option", func(t *testing.T) {
		for _, bad := range []string{"   ", "\xff"} {
			_, err := values.ParseUUIDv4("550e8400-e29b-41d4-a716-446655440000", values.UUIDOptions{Field: bad})
			assertInvalidOption(t, err)
		}
	})

	t.Run("invalid error domain option", func(t *testing.T) {
		for _, bad := range []string{"bad domain", "bad\tdomain", "bad\x7fdomain", "café.com"} {
			_, err := values.ParseUUIDv4("550e8400-e29b-41d4-a716-446655440000", values.UUIDOptions{ErrorDomain: bad})
			assertInvalidOption(t, err)
		}
	})
}
