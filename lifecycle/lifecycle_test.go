package lifecycle

import (
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/etag"
)

type statusExpectation struct {
	code     aipstatus.Code
	reason   string
	cause    error
	domain   string
	field    string
	metadata map[string]string
}

func assertStatusError(t *testing.T, err error, want statusExpectation) {
	t.Helper()
	if err == nil {
		t.Fatalf("got nil error, want code %s reason %q", want.code, want.reason)
	}
	if want.cause != nil && !errors.Is(err, want.cause) {
		t.Errorf("errors.Is(%v, %v) = false, want true", err, want.cause)
	}
	st, ok := aipstatus.FromError(err)
	if !ok {
		t.Fatalf("aipstatus.FromError(%v) = (_, false), want true", err)
	}
	if got := st.Code(); got != want.code {
		t.Errorf("status code = %s, want %s", got, want.code)
	}
	info := st.ErrorInfo()
	if want.reason != "" && info.Reason != want.reason {
		t.Errorf("ErrorInfo.Reason = %q, want %q", info.Reason, want.reason)
	}
	wantDomain := want.domain
	if wantDomain == "" {
		wantDomain = DefaultErrorDomain
	}
	if info.Domain != wantDomain {
		t.Errorf("ErrorInfo.Domain = %q, want %q", info.Domain, wantDomain)
	}
	if want.metadata != nil {
		if diff := cmp.Diff(want.metadata, info.Metadata); diff != "" {
			t.Errorf("ErrorInfo.Metadata mismatch (-want +got):\n%s", diff)
		}
	}
	if want.field != "" {
		br, ok := aipstatus.DetailAs[aipstatus.BadRequest](st)
		if !ok {
			t.Fatalf("missing BadRequest detail for field %q", want.field)
		}
		if len(br.FieldViolations) == 0 {
			t.Fatalf("BadRequest has zero field violations, want field %q", want.field)
		}
		if got := br.FieldViolations[0].Field; got != want.field {
			t.Errorf("FieldViolation.Field = %q, want %q", got, want.field)
		}
	} else if _, ok := aipstatus.DetailAs[aipstatus.BadRequest](st); ok {
		t.Errorf("unexpected BadRequest detail when no field option was set")
	}
}

func TestResolveErrorOptions(t *testing.T) {
	tests := []struct {
		name       string
		opts       []ErrorOptions
		wantDomain string
		wantField  string
		wantErr    bool
	}{
		{
			name:       "defaults",
			wantDomain: DefaultErrorDomain,
		},
		{
			name:       "zero_options",
			opts:       []ErrorOptions{{}},
			wantDomain: DefaultErrorDomain,
		},
		{
			name:       "valid_field_and_domain",
			opts:       []ErrorOptions{{Field: "book.state", ErrorDomain: "library.example.com/books"}},
			wantDomain: "library.example.com/books",
			wantField:  "book.state",
		},
		{
			name:    "multiple_options",
			opts:    []ErrorOptions{{}, {}},
			wantErr: true,
		},
		{
			name:    "whitespace_field",
			opts:    []ErrorOptions{{Field: "   \t "}},
			wantErr: true,
		},
		{
			name:    "invalid_utf8_field",
			opts:    []ErrorOptions{{Field: "\xff"}},
			wantErr: true,
		},
		{
			name:    "whitespace_in_domain",
			opts:    []ErrorOptions{{ErrorDomain: "example.com/my domain"}},
			wantErr: true,
		},
		{
			name:    "non_ascii_domain",
			opts:    []ErrorOptions{{ErrorDomain: "example.com/\u00e9"}},
			wantErr: true,
		},
		{
			name:    "control_char_domain",
			opts:    []ErrorOptions{{ErrorDomain: "example.com/\x00"}},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := resolveErrorOptions(tc.opts)
			if tc.wantErr {
				if !errors.Is(err, ErrInvalidOption) {
					t.Fatalf("resolveErrorOptions() err = %v, want %v", err, ErrInvalidOption)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolveErrorOptions() unexpected error: %v", err)
			}
			if got := cfg.effectiveDomain(); got != tc.wantDomain {
				t.Errorf("effectiveDomain() = %q, want %q", got, tc.wantDomain)
			}
			if cfg.field != tc.wantField {
				t.Errorf("field = %q, want %q", cfg.field, tc.wantField)
			}
		})
	}
}

func TestErrorHelpersDetails(t *testing.T) {
	t.Run("not_found_with_resource_name", func(t *testing.T) {
		cfg := errorConfig{domain: "example.com/books", field: "name"}
		err := cfg.notFoundError("publishers/1/books/2")
		assertStatusError(t, err, statusExpectation{
			code:   aipstatus.CodeNotFound,
			reason: ReasonResourceNotFound,
			cause:  ErrResourceNotFound,
			domain: "example.com/books",
			field:  "name",
		})
		st, _ := aipstatus.FromError(err)
		ri, ok := aipstatus.DetailAs[aipstatus.ResourceInfo](st)
		if !ok {
			t.Fatalf("missing ResourceInfo detail")
		}
		if ri.ResourceName != "publishers/1/books/2" {
			t.Errorf("ResourceInfo.ResourceName = %q, want %q", ri.ResourceName, "publishers/1/books/2")
		}
	})

	t.Run("not_found_invalid_utf8_resource_name_sanitized", func(t *testing.T) {
		var cfg errorConfig
		err := cfg.notFoundError("\xff")
		assertStatusError(t, err, statusExpectation{
			code:   aipstatus.CodeNotFound,
			reason: ReasonResourceNotFound,
			cause:  ErrResourceNotFound,
		})
		st, _ := aipstatus.FromError(err)
		ri, ok := aipstatus.DetailAs[aipstatus.ResourceInfo](st)
		if !ok {
			t.Fatalf("missing ResourceInfo detail")
		}
		if ri.ResourceName != "" {
			t.Errorf("ResourceInfo.ResourceName = %q, want empty", ri.ResourceName)
		}
	})

	t.Run("precondition_invalid_utf8_subject_sanitized", func(t *testing.T) {
		var cfg errorConfig
		err := cfg.preconditionError(ReasonHasChildResources, ErrHasChildResources, "\xff", "Blocked.", nil)
		assertStatusError(t, err, statusExpectation{
			code:   aipstatus.CodeFailedPrecondition,
			reason: ReasonHasChildResources,
			cause:  ErrHasChildResources,
		})
		st, _ := aipstatus.FromError(err)
		pf, ok := aipstatus.DetailAs[aipstatus.PreconditionFailure](st)
		if !ok {
			t.Fatalf("missing PreconditionFailure detail")
		}
		if pf.Violations[0].Subject != "" {
			t.Errorf("PreconditionViolation.Subject = %q, want empty", pf.Violations[0].Subject)
		}
	})

	t.Run("parse_and_check_etag_delegates_to_etag", func(t *testing.T) {
		current := etag.MustNewStrong("v1")
		cfg := errorConfig{domain: "example.com/books", field: "etag"}

		parsed, err := cfg.parseAndCheckETag(`"v1"`, current, freshnessConfig{requireETag: true})
		if err != nil || parsed != current {
			t.Fatalf("parseAndCheckETag() exact match = (%v, %v), want (%v, nil)", parsed, err, current)
		}

		_, err = cfg.parseAndCheckETag(`"v2"`, current, freshnessConfig{})
		assertStatusError(t, err, statusExpectation{
			code:   aipstatus.CodeAborted,
			reason: etag.ReasonETagMismatch,
			cause:  etag.ErrETagMismatch,
			domain: "example.com/books",
			field:  "etag",
		})

		_, err = cfg.parseAndCheckETag("", current, freshnessConfig{requireETag: true})
		assertStatusError(t, err, statusExpectation{
			code:   aipstatus.CodeInvalidArgument,
			reason: etag.ReasonMissingETag,
			cause:  etag.ErrMissingETag,
			domain: "example.com/books",
			field:  "etag",
		})

		weakParsed, err := cfg.parseAndCheckETag(`W/"v1"`, current, freshnessConfig{weakETag: true})
		if err != nil || weakParsed != etag.MustNewWeak("v1") {
			t.Fatalf("parseAndCheckETag() weak match = (%v, %v)", weakParsed, err)
		}
	})
}
