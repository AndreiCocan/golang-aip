package aipstatus

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

func TestValidateErrorInfo(t *testing.T) {
	validReason63 := "A" + strings.Repeat("B", 62)
	invalidReason64 := "A" + strings.Repeat("B", 63)
	validKey64 := "a" + strings.Repeat("b", 63)
	invalidKey65 := "a" + strings.Repeat("b", 64)

	tests := []struct {
		name    string
		info    ErrorInfo
		wantErr bool
	}{
		{
			name: "minimal valid",
			info: ErrorInfo{Reason: "A_B", Domain: "example.com"},
		},
		{
			name: "valid digits and underscores",
			info: ErrorInfo{
				Reason: "QUOTA_V2_LIMIT1",
				Domain: "compute.googleapis.com",
				Metadata: map[string]string{
					"a1":       "",
					"vmType":   "e2-medium",
					"key-name": "val",
					"key_name": "val",
					validKey64: "max-len-key",
				},
			},
		},
		{
			name: "reason length 3 alphanumeric",
			info: ErrorInfo{Reason: "A12", Domain: "example.com"},
		},
		{
			name: "reason max length 63",
			info: ErrorInfo{Reason: validReason63, Domain: "example.com"},
		},
		{
			name:    "reason empty",
			info:    ErrorInfo{Reason: "", Domain: "example.com"},
			wantErr: true,
		},
		{
			name:    "reason too short length 2",
			info:    ErrorInfo{Reason: "AB", Domain: "example.com"},
			wantErr: true,
		},
		{
			name:    "reason too long length 64",
			info:    ErrorInfo{Reason: invalidReason64, Domain: "example.com"},
			wantErr: true,
		},
		{
			name:    "reason starts with digit",
			info:    ErrorInfo{Reason: "1ABC", Domain: "example.com"},
			wantErr: true,
		},
		{
			name:    "reason starts with underscore",
			info:    ErrorInfo{Reason: "_ABC", Domain: "example.com"},
			wantErr: true,
		},
		{
			name:    "reason ends with underscore",
			info:    ErrorInfo{Reason: "ABC_", Domain: "example.com"},
			wantErr: true,
		},
		{
			name:    "reason lowercase",
			info:    ErrorInfo{Reason: "not_found", Domain: "example.com"},
			wantErr: true,
		},
		{
			name:    "reason hyphen",
			info:    ErrorInfo{Reason: "NOT-FOUND", Domain: "example.com"},
			wantErr: true,
		},
		{
			name:    "domain empty",
			info:    ErrorInfo{Reason: "NOT_FOUND", Domain: ""},
			wantErr: true,
		},
		{
			name:    "domain with space",
			info:    ErrorInfo{Reason: "NOT_FOUND", Domain: "example.com foo"},
			wantErr: true,
		},
		{
			name:    "domain with tab",
			info:    ErrorInfo{Reason: "NOT_FOUND", Domain: "example.com\t"},
			wantErr: true,
		},
		{
			name:    "domain with control char",
			info:    ErrorInfo{Reason: "NOT_FOUND", Domain: "example.com\x00"},
			wantErr: true,
		},
		{
			name:    "domain with DEL",
			info:    ErrorInfo{Reason: "NOT_FOUND", Domain: "example.com\x7f"},
			wantErr: true,
		},
		{
			name:    "domain with non-ASCII",
			info:    ErrorInfo{Reason: "NOT_FOUND", Domain: "exämple.com"},
			wantErr: true,
		},
		{
			name:    "metadata key length 1",
			info:    ErrorInfo{Reason: "NOT_FOUND", Domain: "example.com", Metadata: map[string]string{"a": "v"}},
			wantErr: true,
		},
		{
			name:    "metadata key length 65",
			info:    ErrorInfo{Reason: "NOT_FOUND", Domain: "example.com", Metadata: map[string]string{invalidKey65: "v"}},
			wantErr: true,
		},
		{
			name:    "metadata key uppercase start",
			info:    ErrorInfo{Reason: "NOT_FOUND", Domain: "example.com", Metadata: map[string]string{"Key": "v"}},
			wantErr: true,
		},
		{
			name:    "metadata key digit start",
			info:    ErrorInfo{Reason: "NOT_FOUND", Domain: "example.com", Metadata: map[string]string{"1key": "v"}},
			wantErr: true,
		},
		{
			name:    "metadata key invalid char",
			info:    ErrorInfo{Reason: "NOT_FOUND", Domain: "example.com", Metadata: map[string]string{"key.sub": "v"}},
			wantErr: true,
		},
		{
			name:    "metadata value invalid utf8",
			info:    ErrorInfo{Reason: "NOT_FOUND", Domain: "example.com", Metadata: map[string]string{"key": "\xff"}},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateErrorInfo(tt.info)
			if (err != nil) != tt.wantErr {
				t.Fatalf("validateErrorInfo() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr && !errors.Is(err, ErrInvalidErrorInfo) {
				t.Errorf("error %v does not wrap ErrInvalidErrorInfo", err)
			}
		})
	}
}

func TestIsValidLocale(t *testing.T) {
	tests := []struct {
		locale string
		want   bool
	}{
		{DefaultLocale, true},
		{"en", true},
		{"en-US", true},
		{"fr-CH", true},
		{"es-419", true},
		{"zh-Hans-CN", true},
		{"zh-cmn-Hans-CN", true},
		{"zh-cmn-yue-hak-Hans-CN", true},
		{"sr-Latn-RS", true},
		{"sl-rozaj-biske-1994", true},
		{"de-CH-1996", true},
		{"en-u-ca-gregory-nu-latn", true},
		{"en-a-bb-b-cc-x-1-priv", true},
		{"en-x-a", true},
		{"en-x-a-x-b", true},
		{"x-private-1", true},
		{"X-PRIVATE-12345678", true},
		{"qaa", true},
		{"abcd", true},
		{"abcdefgh", true},
		{"en-GB-oed", true},
		{"i-klingon", true},
		{"I-KLINGON", true},
		{"i-default", true},
		{"sgn-BE-FR", true},
		{"sgn-BE-NL", true},
		{"sgn-CH-DE", true},
		{"art-lojban", true},
		{"cel-gaulish", true},
		{"no-bok", true},
		{"no-nyn", true},
		{"zh-guoyu", true},
		{"zh-hakka", true},
		{"zh-min", true},
		{"zh-min-nan", true},
		{"zh-xiang", true},
		{"en-v1111-v2222-v3333-v4444-v5555-v6666-v7777-v8888-v9999", true},
		{"", false},
		{" ", false},
		{"en_US", false},
		{"en-US-", false},
		{"-en-US", false},
		{"en--US", false},
		{"e", false},
		{"abcdefghi", false},
		{"12-US", false},
		{"en-aaa-bbb-ccc-ddd", false},
		{"abcd-efg", false},
		{"en-US-Latn", false},
		{"en-1996-1996", false},
		{"sl-rozaj-ROZAJ", false},
		{"en-v1111-v2222-v3333-v4444-v5555-v6666-v7777-v8888-v9999-v1111", false},
		{"en-u", false},
		{"en-u-a", false},
		{"en-u-123456789", false},
		{"en-a-bb-a-cc", false},
		{"en-a-bb-A-cc", false},
		{"en-0-bb-0-cc", false},
		{"en-x", false},
		{"x", false},
		{"x-", false},
		{"x-123456789", false},
		{"en-US-123", false},
		{"en-US-toolongsubtag", false},
		{"en-üS", false},
	}

	for _, tt := range tests {
		t.Run(tt.locale, func(t *testing.T) {
			if got := isValidLocale(tt.locale); got != tt.want {
				t.Errorf("isValidLocale(%q) = %v, want %v", tt.locale, got, tt.want)
			}
		})
	}
}

func TestValidateDetails(t *testing.T) {
	negInt64 := int64(-1)
	zeroInt64 := int64(0)
	posInt64 := int64(100)

	tests := []struct {
		name                               string
		detail                             Detail
		skipFieldViolationReasonValidation bool
		wantErr                            bool
	}{
		{
			name: "valid bad request",
			detail: BadRequest{
				FieldViolations: []FieldViolation{
					{
						Field:            "email",
						Description:      "must be a valid email address",
						Reason:           "INVALID_FORMAT",
						LocalizedMessage: &LocalizedMessage{Locale: DefaultLocale, Message: "Enter a valid email address."},
					},
				},
			},
		},
		{
			name: "valid bad request without reason",
			detail: BadRequest{
				FieldViolations: []FieldViolation{
					{Field: "email", Description: "required"},
				},
			},
		},
		{
			name: "bad request opted out of reason validation",
			detail: BadRequest{
				FieldViolations: []FieldViolation{
					{Field: "email", Description: "required", Reason: "legacy-reason"},
				},
			},
			skipFieldViolationReasonValidation: true,
		},
		{
			name: "bad request invalid utf8 reason even when opted out",
			detail: BadRequest{
				FieldViolations: []FieldViolation{
					{Field: "email", Description: "required", Reason: "\xff"},
				},
			},
			skipFieldViolationReasonValidation: true,
			wantErr:                            true,
		},
		{
			name:    "bad request empty violations",
			detail:  BadRequest{},
			wantErr: true,
		},
		{
			name: "bad request whitespace field",
			detail: BadRequest{
				FieldViolations: []FieldViolation{{Field: "  ", Description: "required"}},
			},
			wantErr: true,
		},
		{
			name: "bad request whitespace description",
			detail: BadRequest{
				FieldViolations: []FieldViolation{{Field: "email", Description: " \t"}},
			},
			wantErr: true,
		},
		{
			name: "bad request invalid reason",
			detail: BadRequest{
				FieldViolations: []FieldViolation{{Field: "email", Description: "required", Reason: "bad_reason"}},
			},
			wantErr: true,
		},
		{
			name: "bad request invalid nested localized message",
			detail: BadRequest{
				FieldViolations: []FieldViolation{
					{
						Field:            "email",
						Description:      "required",
						LocalizedMessage: &LocalizedMessage{Locale: "en_US", Message: "Required"},
					},
				},
			},
			wantErr: true,
		},
		{
			name: "valid precondition failure with type",
			detail: PreconditionFailure{
				Violations: []PreconditionViolation{{Type: "TOS", Description: "Terms of service not accepted."}},
			},
		},
		{
			name: "valid precondition failure with subject",
			detail: PreconditionFailure{
				Violations: []PreconditionViolation{{Subject: "projects/123", Description: "Billing disabled."}},
			},
		},
		{
			name:    "precondition failure empty violations",
			detail:  PreconditionFailure{},
			wantErr: true,
		},
		{
			name: "precondition failure missing type and subject",
			detail: PreconditionFailure{
				Violations: []PreconditionViolation{{Description: "Missing subject and type."}},
			},
			wantErr: true,
		},
		{
			name: "precondition failure missing description",
			detail: PreconditionFailure{
				Violations: []PreconditionViolation{{Type: "TOS"}},
			},
			wantErr: true,
		},
		{
			name: "precondition failure invalid utf8",
			detail: PreconditionFailure{
				Violations: []PreconditionViolation{{Type: "\xff", Description: "desc"}},
			},
			wantErr: true,
		},
		{
			name: "valid quota failure",
			detail: QuotaFailure{
				Violations: []QuotaViolation{
					{
						Subject:          "project:123",
						Description:      "Read requests per minute exceeded.",
						APIService:       "library.example.com",
						QuotaMetric:      "library.example.com/read_requests",
						QuotaID:          "ReadRequestsPerMinutePerProject",
						QuotaDimensions:  map[string]string{"region": "us-east1"},
						QuotaValue:       1000,
						FutureQuotaValue: &posInt64,
					},
				},
			},
		},
		{
			name: "valid quota failure zero future value",
			detail: QuotaFailure{
				Violations: []QuotaViolation{
					{QuotaID: "Limit", QuotaValue: 0, FutureQuotaValue: &zeroInt64},
				},
			},
		},
		{
			name:    "quota failure empty violations",
			detail:  QuotaFailure{},
			wantErr: true,
		},
		{
			name: "quota failure empty violation",
			detail: QuotaFailure{
				Violations: []QuotaViolation{{QuotaValue: 10}},
			},
			wantErr: true,
		},
		{
			name: "quota failure negative quota value",
			detail: QuotaFailure{
				Violations: []QuotaViolation{{Subject: "project:1", QuotaValue: -1}},
			},
			wantErr: true,
		},
		{
			name: "quota failure negative future quota value",
			detail: QuotaFailure{
				Violations: []QuotaViolation{{Subject: "project:1", FutureQuotaValue: &negInt64}},
			},
			wantErr: true,
		},
		{
			name: "quota failure empty dimension key",
			detail: QuotaFailure{
				Violations: []QuotaViolation{{Subject: "project:1", QuotaDimensions: map[string]string{" ": "us"}}},
			},
			wantErr: true,
		},
		{
			name: "quota failure invalid utf8 dimension value",
			detail: QuotaFailure{
				Violations: []QuotaViolation{{Subject: "project:1", QuotaDimensions: map[string]string{"region": "\xff"}}},
			},
			wantErr: true,
		},
		{
			name: "quota failure invalid utf8 field",
			detail: QuotaFailure{
				Violations: []QuotaViolation{{Subject: "\xff"}},
			},
			wantErr: true,
		},
		{
			name:   "valid resource info",
			detail: ResourceInfo{ResourceType: "book", ResourceName: "shelves/1/books/2"},
		},
		{
			name:    "empty resource info",
			detail:  ResourceInfo{ResourceType: "  "},
			wantErr: true,
		},
		{
			name:    "invalid utf8 resource info",
			detail:  ResourceInfo{ResourceName: "\xff"},
			wantErr: true,
		},
		{
			name:   "valid retry info zero",
			detail: RetryInfo{RetryDelay: 0},
		},
		{
			name:   "valid retry info positive",
			detail: RetryInfo{RetryDelay: 5 * time.Second},
		},
		{
			name:    "invalid retry info negative",
			detail:  RetryInfo{RetryDelay: -time.Millisecond},
			wantErr: true,
		},
		{
			name:   "valid localized message",
			detail: LocalizedMessage{Locale: "fr-CH", Message: "Ressource introuvable."},
		},
		{
			name:    "localized message invalid locale",
			detail:  LocalizedMessage{Locale: "en_US", Message: "Not found."},
			wantErr: true,
		},
		{
			name:    "localized message empty message",
			detail:  LocalizedMessage{Locale: DefaultLocale, Message: "   "},
			wantErr: true,
		},
		{
			name:    "localized message invalid utf8 message",
			detail:  LocalizedMessage{Locale: DefaultLocale, Message: "\xff"},
			wantErr: true,
		},
		{
			name: "valid help https, ipv6, and mailto",
			detail: Help{
				Links: []HelpLink{
					{Description: "Troubleshooting guide", URL: "https://example.com/docs/errors#NOT_FOUND"},
					{Description: "IPv6 docs", URL: "https://[::1]:443/docs"},
					{Description: "Support email", URL: "mailto:support@example.com"},
				},
			},
		},
		{
			name: "help opaque http URL",
			detail: Help{
				Links: []HelpLink{{Description: "Docs", URL: "http:example.com/docs"}},
			},
			wantErr: true,
		},
		{
			name: "help opaque https URL",
			detail: Help{
				Links: []HelpLink{{Description: "Docs", URL: "https:foo"}},
			},
			wantErr: true,
		},
		{
			name: "help opaque uppercase HTTPS URL",
			detail: Help{
				Links: []HelpLink{{Description: "Docs", URL: "HTTPS:bar"}},
			},
			wantErr: true,
		},
		{
			name: "help https port only with path",
			detail: Help{
				Links: []HelpLink{{Description: "Docs", URL: "https://:80/docs"}},
			},
			wantErr: true,
		},
		{
			name: "help https port only",
			detail: Help{
				Links: []HelpLink{{Description: "Docs", URL: "https://:443"}},
			},
			wantErr: true,
		},
		{
			name: "help https empty brackets host",
			detail: Help{
				Links: []HelpLink{{Description: "Docs", URL: "https://[]/docs"}},
			},
			wantErr: true,
		},
		{
			name: "help https userinfo with port only",
			detail: Help{
				Links: []HelpLink{{Description: "Docs", URL: "https://user@:80/docs"}},
			},
			wantErr: true,
		},
		{
			name: "help ftp port only",
			detail: Help{
				Links: []HelpLink{{Description: "File", URL: "ftp://:21/file"}},
			},
			wantErr: true,
		},
		{
			name:    "help empty links",
			detail:  Help{},
			wantErr: true,
		},
		{
			name: "help empty description",
			detail: Help{
				Links: []HelpLink{{Description: " ", URL: "https://example.com/docs"}},
			},
			wantErr: true,
		},
		{
			name: "help relative URL",
			detail: Help{
				Links: []HelpLink{{Description: "Docs", URL: "/docs/errors"}},
			},
			wantErr: true,
		},
		{
			name: "help schemeless URL",
			detail: Help{
				Links: []HelpLink{{Description: "Docs", URL: "example.com/docs"}},
			},
			wantErr: true,
		},
		{
			name: "help scheme only URL",
			detail: Help{
				Links: []HelpLink{{Description: "Docs", URL: "https://"}},
			},
			wantErr: true,
		},
		{
			name: "help URL with space",
			detail: Help{
				Links: []HelpLink{{Description: "Docs", URL: "https://example.com/has space"}},
			},
			wantErr: true,
		},
		{
			name: "help URL with newline",
			detail: Help{
				Links: []HelpLink{{Description: "Docs", URL: "https://example.com/docs\n"}},
			},
			wantErr: true,
		},
		{
			name: "help URL with control char",
			detail: Help{
				Links: []HelpLink{{Description: "Docs", URL: "https://example.com/\x00"}},
			},
			wantErr: true,
		},
		{
			name: "help URL with DEL",
			detail: Help{
				Links: []HelpLink{{Description: "Docs", URL: "https://example.com/\x7f"}},
			},
			wantErr: true,
		},
		{
			name: "help malformed URL",
			detail: Help{
				Links: []HelpLink{{Description: "Docs", URL: "://bad"}},
			},
			wantErr: true,
		},
		{
			name:   "valid debug info detail only",
			detail: DebugInfo{Detail: "upstream timeout"},
		},
		{
			name:   "valid debug info stack only",
			detail: DebugInfo{StackEntries: []string{"main.go:42"}},
		},
		{
			name:    "empty debug info",
			detail:  DebugInfo{},
			wantErr: true,
		},
		{
			name:    "whitespace only debug info",
			detail:  DebugInfo{StackEntries: []string{"  "}, Detail: "\t"},
			wantErr: true,
		},
		{
			name:    "invalid utf8 debug info detail",
			detail:  DebugInfo{Detail: "\xff"},
			wantErr: true,
		},
		{
			name:    "invalid utf8 debug info stack entry",
			detail:  DebugInfo{StackEntries: []string{"ok", "\xff"}},
			wantErr: true,
		},
		{
			name:   "valid request info",
			detail: RequestInfo{RequestID: "req-123"},
		},
		{
			name:    "empty request info",
			detail:  RequestInfo{RequestID: " ", ServingData: ""},
			wantErr: true,
		},
		{
			name:    "invalid utf8 request info",
			detail:  RequestInfo{ServingData: "\xff"},
			wantErr: true,
		},
		{
			name:    "pointer to detail rejected",
			detail:  &RetryInfo{RetryDelay: time.Second},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateDetail(tt.detail, tt.skipFieldViolationReasonValidation)
			if (err != nil) != tt.wantErr {
				t.Fatalf("validateDetail() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr && !errors.Is(err, ErrInvalidDetail) {
				t.Errorf("error %v does not wrap ErrInvalidDetail", err)
			}
		})
	}
}

func TestCloneDetailDeepCopy(t *testing.T) {
	future := int64(50)
	origBadReq := BadRequest{
		FieldViolations: []FieldViolation{
			{
				Field:            "name",
				Description:      "invalid",
				LocalizedMessage: &LocalizedMessage{Locale: DefaultLocale, Message: "Invalid name."},
			},
		},
	}
	origPrecond := PreconditionFailure{
		Violations: []PreconditionViolation{{Type: "TOS", Description: "Not accepted."}},
	}
	origQuota := QuotaFailure{
		Violations: []QuotaViolation{
			{
				Subject:          "project:1",
				QuotaDimensions:  map[string]string{"region": "us-east1"},
				QuotaValue:       100,
				FutureQuotaValue: &future,
			},
		},
	}
	origHelp := Help{Links: []HelpLink{{Description: "Docs", URL: "https://example.com"}}}
	origDebug := DebugInfo{StackEntries: []string{"frame1"}, Detail: "trace"}
	origInfo := ErrorInfo{Reason: "NOT_FOUND", Domain: "example.com", Metadata: map[string]string{"k1": "v1"}}

	clonedBadReq := cloneDetail(origBadReq).(BadRequest)
	origBadReq.FieldViolations[0].Field = "mutated"
	origBadReq.FieldViolations[0].LocalizedMessage.Message = "mutated"
	if diff := cmp.Diff("name", clonedBadReq.FieldViolations[0].Field); diff != "" {
		t.Errorf("BadRequest Field mutated (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff("Invalid name.", clonedBadReq.FieldViolations[0].LocalizedMessage.Message); diff != "" {
		t.Errorf("BadRequest LocalizedMessage mutated (-want +got):\n%s", diff)
	}

	clonedPrecond := cloneDetail(origPrecond).(PreconditionFailure)
	origPrecond.Violations[0].Type = "mutated"
	if clonedPrecond.Violations[0].Type != "TOS" {
		t.Errorf("PreconditionFailure mutated: got %q, want %q", clonedPrecond.Violations[0].Type, "TOS")
	}

	clonedQuota := cloneDetail(origQuota).(QuotaFailure)
	origQuota.Violations[0].QuotaDimensions["region"] = "mutated"
	*origQuota.Violations[0].FutureQuotaValue = 999
	if clonedQuota.Violations[0].QuotaDimensions["region"] != "us-east1" {
		t.Errorf("QuotaDimensions mutated: got %q", clonedQuota.Violations[0].QuotaDimensions["region"])
	}
	if *clonedQuota.Violations[0].FutureQuotaValue != 50 {
		t.Errorf("FutureQuotaValue mutated: got %d, want 50", *clonedQuota.Violations[0].FutureQuotaValue)
	}

	clonedHelp := cloneDetail(origHelp).(Help)
	origHelp.Links[0].Description = "mutated"
	if clonedHelp.Links[0].Description != "Docs" {
		t.Errorf("Help mutated: got %q", clonedHelp.Links[0].Description)
	}

	clonedDebug := cloneDetail(origDebug).(DebugInfo)
	origDebug.StackEntries[0] = "mutated"
	if clonedDebug.StackEntries[0] != "frame1" {
		t.Errorf("DebugInfo mutated: got %q", clonedDebug.StackEntries[0])
	}

	clonedInfo := cloneDetail(origInfo).(ErrorInfo)
	origInfo.Metadata["k1"] = "mutated"
	if clonedInfo.Metadata["k1"] != "v1" {
		t.Errorf("ErrorInfo Metadata mutated: got %q", clonedInfo.Metadata["k1"])
	}
}
