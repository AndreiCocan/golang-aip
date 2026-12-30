package codes_test

import (
	"errors"
	"testing"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/codes"
)

func assertStatusError(t *testing.T, err error, wantReason string, wantCause error, wantField, wantDomain string) {
	t.Helper()
	if err == nil {
		t.Fatalf("got nil error, want %v (%s)", wantCause, wantReason)
	}
	if !errors.Is(err, wantCause) {
		t.Errorf("errors.Is(%v, %v) = false, want true", err, wantCause)
	}
	if got := aipstatus.CodeOf(err); got != aipstatus.CodeInvalidArgument {
		t.Errorf("CodeOf(err) = %v, want %v", got, aipstatus.CodeInvalidArgument)
	}
	info, ok := aipstatus.DetailAs[aipstatus.ErrorInfo](err)
	if !ok {
		t.Fatalf("DetailAs[ErrorInfo](%v) = false, want true", err)
	}
	if info.Reason != wantReason {
		t.Errorf("ErrorInfo.Reason = %q, want %q", info.Reason, wantReason)
	}
	if wantDomain == "" {
		wantDomain = codes.DefaultErrorDomain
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
	if !errors.Is(err, codes.ErrInvalidOption) {
		t.Errorf("errors.Is(%v, ErrInvalidOption) = false, want true", err)
	}
	if _, ok := aipstatus.FromError(err); ok {
		t.Errorf("FromError(%v) = true, want plain error for ErrInvalidOption", err)
	}
}

func TestSharedErrorOptions(t *testing.T) {
	t.Run("custom field and domain", func(t *testing.T) {
		_, err := codes.ParseRegion("INVALID",
			codes.RegionOptions{Field: "address.region_code"},
			codes.RegionOptions{ErrorDomain: "api.example.com"},
		)
		assertStatusError(
			t,
			err,
			codes.ReasonInvalidRegion,
			codes.ErrInvalidRegion,
			"address.region_code",
			"api.example.com",
		)
	})

	t.Run("invalid field option", func(t *testing.T) {
		for _, bad := range []string{"   ", "\xff"} {
			_, err := codes.ParseRegion("US", codes.RegionOptions{Field: bad})
			assertInvalidOption(t, err)
		}
	})

	t.Run("invalid error domain option", func(t *testing.T) {
		for _, bad := range []string{"bad domain", "bad\tdomain", "bad\x7fdomain", "café.com"} {
			_, err := codes.ParseRegion("US", codes.RegionOptions{ErrorDomain: bad})
			assertInvalidOption(t, err)
		}
	})

	t.Run("invalid empty allowlist entry fails with ErrInvalidOption", func(t *testing.T) {
		_, err := codes.ParseRegion("US", codes.RegionOptions{Allowed: []string{""}})
		assertInvalidOption(t, err)
		_, err = codes.ParseCurrency("USD", codes.CurrencyOptions{Allowed: []string{""}})
		assertInvalidOption(t, err)
		_, err = codes.ParseLanguage("en-US", codes.LanguageOptions{Allowed: []string{""}})
		assertInvalidOption(t, err)
		_, err = codes.ParseMediaType("application/json", codes.MediaTypeOptions{Allowed: []string{""}})
		assertInvalidOption(t, err)
		_, err = codes.ParseTimeZone("UTC", codes.TimeZoneOptions{Allowed: []string{""}})
		assertInvalidOption(t, err)
		_, err = codes.ParseUTCOffset("Z", codes.UTCOffsetOptions{Allowed: []string{""}})
		assertInvalidOption(t, err)
	})
}
