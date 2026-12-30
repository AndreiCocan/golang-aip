package lifecycle

import (
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/resourcename"
)

func TestValidateRevisionID(t *testing.T) {
	strictValidator := resourcename.MustNewIDValidator(resourcename.IDOptions{MinLength: 4})

	tests := []struct {
		name       string
		id         string
		opts       []RevisionIDOptions
		wantStatus *statusExpectation
		wantOptErr bool
	}{
		{name: "hex_id", id: "c7cfa2a8"},
		{name: "digit_leading_hex", id: "0123abcd"},
		{name: "semver_alias", id: "1.0.2"},
		{name: "uppercase_alias", id: "CURRENT"},
		{name: "underscore_alias", id: "v1_release"},
		{
			name: "empty_rejected",
			id:   "",
			opts: []RevisionIDOptions{{Field: "revision_id", ErrorDomain: "library.example.com"}},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidRevisionID,
				cause:  ErrInvalidRevisionID,
				domain: "library.example.com",
				field:  "revision_id",
			},
		},
		{
			name: "invalid_utf8_rejected",
			id:   "\xff",
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidRevisionID,
				cause:  ErrInvalidRevisionID,
			},
		},
		{
			name: "slash_rejected",
			id:   "a/b",
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidRevisionID,
				cause:  ErrInvalidRevisionID,
			},
		},
		{
			name: "at_sign_rejected",
			id:   "book@1",
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidRevisionID,
				cause:  ErrInvalidRevisionID,
			},
		},
		{
			name: "dot_segment_rejected",
			id:   "..",
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidRevisionID,
				cause:  ErrInvalidRevisionID,
			},
		},
		{
			name: "custom_validator_rejects_short",
			id:   "abc",
			opts: []RevisionIDOptions{{Validator: strictValidator}},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidRevisionID,
				cause:  ErrInvalidRevisionID,
			},
		},
		{
			name: "custom_validator_accepts_valid",
			id:   "abcd",
			opts: []RevisionIDOptions{{Validator: strictValidator}},
		},
		{
			name:       "multiple_options_rejected",
			id:         "c7cfa2a8",
			opts:       []RevisionIDOptions{{}, {}},
			wantOptErr: true,
		},
		{
			name:       "invalid_field_option",
			id:         "c7cfa2a8",
			opts:       []RevisionIDOptions{{Field: "  "}},
			wantOptErr: true,
		},
		{
			name:       "invalid_domain_option",
			id:         "c7cfa2a8",
			opts:       []RevisionIDOptions{{ErrorDomain: "bad domain"}},
			wantOptErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateRevisionID(tc.id, tc.opts...)
			if tc.wantOptErr {
				if !errors.Is(err, ErrInvalidOption) {
					t.Fatalf("ValidateRevisionID() err = %v, want %v", err, ErrInvalidOption)
				}
				return
			}
			if tc.wantStatus != nil {
				assertStatusError(t, err, *tc.wantStatus)
				return
			}
			if err != nil {
				t.Fatalf("ValidateRevisionID() unexpected error: %v", err)
			}
		})
	}
}

func TestParseRevisionName(t *testing.T) {
	bookPattern := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	strictValidator := resourcename.MustNewIDValidator(resourcename.IDOptions{MinLength: 8})

	var zeroRef RevisionRef
	if !zeroRef.IsZero() || zeroRef.String() != "" || zeroRef.Parent() != "" || zeroRef.RevisionID() != "" {
		t.Errorf("zero RevisionRef had unexpected values: %+v", zeroRef)
	}

	tests := []struct {
		name            string
		raw             string
		opts            []RevisionOptions
		wantParent      string
		wantID          string
		wantLatest      bool
		wantServerAlias bool
		wantStatus      *statusExpectation
		wantOptErr      bool
	}{
		{
			name:       "standard_subcollection",
			raw:        "publishers/123/books/les-miserables/revisions/c7cfa2a8",
			wantParent: "publishers/123/books/les-miserables",
			wantID:     "c7cfa2a8",
		},
		{
			name:       "full_resource_name",
			raw:        "//library.example.com/publishers/123/books/456/revisions/c7cfa2a8",
			wantParent: "//library.example.com/publishers/123/books/456",
			wantID:     "c7cfa2a8",
		},
		{
			name:            "latest_server_alias_bypasses_strict_id_validator",
			raw:             "publishers/123/books/456/revisions/latest",
			opts:            []RevisionOptions{{Validator: strictValidator}},
			wantParent:      "publishers/123/books/456",
			wantID:          "latest",
			wantLatest:      true,
			wantServerAlias: true,
		},
		{
			name:            "custom_server_alias",
			raw:             "publishers/123/books/456/revisions/HEAD",
			opts:            []RevisionOptions{{ServerAliases: []string{"HEAD", "stable"}}},
			wantParent:      "publishers/123/books/456",
			wantID:          "HEAD",
			wantLatest:      false,
			wantServerAlias: true,
		},
		{
			name:            "disable_latest_alias_treats_latest_as_regular_id",
			raw:             "publishers/123/books/456/revisions/latest",
			opts:            []RevisionOptions{{DisableLatestAlias: true}},
			wantParent:      "publishers/123/books/456",
			wantID:          "latest",
			wantLatest:      false,
			wantServerAlias: false,
		},
		{
			name:       "top_level_revision",
			raw:        "revisions/c7cfa2a8",
			opts:       []RevisionOptions{{TopLevel: true}},
			wantParent: "",
			wantID:     "c7cfa2a8",
		},
		{
			name:       "top_level_full_name_revision",
			raw:        "//library.example.com/revisions/c7cfa2a8",
			opts:       []RevisionOptions{{TopLevel: true}},
			wantParent: "",
			wantID:     "c7cfa2a8",
		},
		{
			name:       "matching_parent_pattern",
			raw:        "publishers/123/books/456/revisions/c7cfa2a8",
			opts:       []RevisionOptions{{ParentPattern: bookPattern}},
			wantParent: "publishers/123/books/456",
			wantID:     "c7cfa2a8",
		},
		{
			name:       "resource_id_named_revisions_not_treated_as_nested",
			raw:        "publishers/revisions/books/456/revisions/c7cfa2a8",
			wantParent: "publishers/revisions/books/456",
			wantID:     "c7cfa2a8",
		},
		{
			name:       "nested_revisions_allowed_when_opted_out",
			raw:        "publishers/1/books/2/revisions/r1/chapters/3/revisions/r2",
			opts:       []RevisionOptions{{AllowNestedRevisions: true}},
			wantParent: "publishers/1/books/2/revisions/r1/chapters/3",
			wantID:     "r2",
		},
		{
			name: "at_syntax_rejected",
			raw:  "publishers/123/books/456@c7cfa2a8",
			opts: []RevisionOptions{{Field: "name"}},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidRevisionName,
				cause:  ErrInvalidRevisionName,
				field:  "name",
			},
		},
		{
			name: "nested_revisions_rejected_by_default",
			raw:  "publishers/1/books/2/revisions/r1/revisions/r2",
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonNestedRevisions,
				cause:  ErrNestedRevisions,
			},
		},
		{
			name: "missing_parent_without_top_level_option",
			raw:  "revisions/c7cfa2a8",
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidRevisionName,
				cause:  ErrInvalidRevisionName,
			},
		},
		{
			name: "parent_present_with_top_level_option",
			raw:  "publishers/1/books/2/revisions/c7cfa2a8",
			opts: []RevisionOptions{{TopLevel: true}},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidRevisionName,
				cause:  ErrInvalidRevisionName,
			},
		},
		{
			name: "parent_pattern_mismatch",
			raw:  "authors/1/revisions/c7cfa2a8",
			opts: []RevisionOptions{{ParentPattern: bookPattern}},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidRevisionName,
				cause:  ErrInvalidRevisionName,
			},
		},
		{
			name: "empty_raw_rejected",
			raw:  "",
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidRevisionName,
				cause:  ErrInvalidRevisionName,
			},
		},
		{
			name: "invalid_utf8_rejected",
			raw:  "books/1/revisions/\xff",
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidRevisionName,
				cause:  ErrInvalidRevisionName,
			},
		},
		{
			name: "bad_full_name_prefix_rejected",
			raw:  "//BAD SERVICE/books/1/revisions/abc",
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidRevisionName,
				cause:  ErrInvalidRevisionName,
			},
		},
		{
			name: "leading_slash_rejected",
			raw:  "/books/1/revisions/abc",
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidRevisionName,
				cause:  ErrInvalidRevisionName,
			},
		},
		{
			name: "trailing_slash_rejected",
			raw:  "books/1/revisions/abc/",
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidRevisionName,
				cause:  ErrInvalidRevisionName,
			},
		},
		{
			name: "full_name_trailing_slash_rejected",
			raw:  "//library.example.com/books/1/revisions/abc/",
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidRevisionName,
				cause:  ErrInvalidRevisionName,
			},
		},
		{
			name: "empty_segment_rejected",
			raw:  "books/1//revisions/abc",
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidRevisionName,
				cause:  ErrInvalidRevisionName,
			},
		},
		{
			name: "wrong_subcollection_name_rejected",
			raw:  "books/1/versions/abc",
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidRevisionName,
				cause:  ErrInvalidRevisionName,
			},
		},
		{
			name: "single_segment_parent_rejected",
			raw:  "books/revisions/abc",
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidRevisionName,
				cause:  ErrInvalidRevisionName,
			},
		},
		{
			name: "invalid_revision_id_segment_rejected",
			raw:  "publishers/1/books/2/revisions/..",
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidRevisionID,
				cause:  ErrInvalidRevisionID,
			},
		},
		{
			name:       "multiple_options_rejected",
			raw:        "books/1/revisions/abc",
			opts:       []RevisionOptions{{}, {}},
			wantOptErr: true,
		},
		{
			name:       "mutually_exclusive_top_level_and_parent_pattern",
			raw:        "revisions/abc",
			opts:       []RevisionOptions{{TopLevel: true, ParentPattern: bookPattern}},
			wantOptErr: true,
		},
		{
			name:       "conflicting_disable_latest_and_explicit_latest_alias",
			raw:        "books/1/revisions/abc",
			opts:       []RevisionOptions{{DisableLatestAlias: true, ServerAliases: []string{LatestAlias}}},
			wantOptErr: true,
		},
		{
			name:       "invalid_server_alias_option",
			raw:        "books/1/revisions/abc",
			opts:       []RevisionOptions{{ServerAliases: []string{"bad/alias"}}},
			wantOptErr: true,
		},
		{
			name:       "invalid_field_option",
			raw:        "books/1/revisions/abc",
			opts:       []RevisionOptions{{Field: "  "}},
			wantOptErr: true,
		},
		{
			name:       "invalid_domain_option",
			raw:        "books/1/revisions/abc",
			opts:       []RevisionOptions{{ErrorDomain: "bad domain"}},
			wantOptErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ref, err := ParseRevisionName(tc.raw, tc.opts...)
			if tc.wantOptErr {
				if !errors.Is(err, ErrInvalidOption) {
					t.Fatalf("ParseRevisionName() err = %v, want %v", err, ErrInvalidOption)
				}
				return
			}
			if tc.wantStatus != nil {
				assertStatusError(t, err, *tc.wantStatus)
				return
			}
			if err != nil {
				t.Fatalf("ParseRevisionName() unexpected error: %v", err)
			}
			if ref.IsZero() {
				t.Errorf("ref.IsZero() = true, want false")
			}
			if ref.String() != tc.raw {
				t.Errorf("String() = %q, want %q", ref.String(), tc.raw)
			}
			if ref.Parent() != tc.wantParent {
				t.Errorf("Parent() = %q, want %q", ref.Parent(), tc.wantParent)
			}
			if ref.RevisionID() != tc.wantID {
				t.Errorf("RevisionID() = %q, want %q", ref.RevisionID(), tc.wantID)
			}
			if ref.IsLatest() != tc.wantLatest {
				t.Errorf("IsLatest() = %v, want %v", ref.IsLatest(), tc.wantLatest)
			}
			if ref.IsServerAlias() != tc.wantServerAlias {
				t.Errorf("IsServerAlias() = %v, want %v", ref.IsServerAlias(), tc.wantServerAlias)
			}
		})
	}
}

func TestFormatRevisionName(t *testing.T) {
	bookPattern := resourcename.MustCompile("publishers/{publisher}/books/{book}")

	tests := []struct {
		name       string
		parent     string
		revID      string
		opts       []RevisionOptions
		want       string
		wantStatus *statusExpectation
		wantOptErr bool
	}{
		{
			name:   "standard_subcollection",
			parent: "publishers/1/books/2",
			revID:  "c7cfa2a8",
			want:   "publishers/1/books/2/revisions/c7cfa2a8",
		},
		{
			name:   "full_name_parent",
			parent: "//library.example.com/publishers/1/books/2",
			revID:  "latest",
			opts:   []RevisionOptions{{ParentPattern: bookPattern}},
			want:   "//library.example.com/publishers/1/books/2/revisions/latest",
		},
		{
			name:   "top_level",
			parent: "",
			revID:  "c7cfa2a8",
			opts:   []RevisionOptions{{TopLevel: true}},
			want:   "revisions/c7cfa2a8",
		},
		{
			name:   "top_level_rejects_parent",
			parent: "publishers/1/books/2",
			revID:  "c7cfa2a8",
			opts:   []RevisionOptions{{TopLevel: true}},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidRevisionName,
				cause:  ErrInvalidRevisionName,
			},
		},
		{
			name:   "empty_parent_rejected",
			parent: "",
			revID:  "c7cfa2a8",
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidRevisionName,
				cause:  ErrInvalidRevisionName,
			},
		},
		{
			name:   "parent_with_at_sign_rejected",
			parent: "books/1@old",
			revID:  "c7cfa2a8",
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidRevisionName,
				cause:  ErrInvalidRevisionName,
			},
		},
		{
			name:   "parent_nested_revisions_rejected",
			parent: "books/1/revisions/r1",
			revID:  "r2",
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonNestedRevisions,
				cause:  ErrNestedRevisions,
			},
		},
		{
			name:   "parent_bad_full_name_prefix_rejected",
			parent: "//BAD SERVICE/books/1",
			revID:  "r2",
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidRevisionName,
				cause:  ErrInvalidRevisionName,
			},
		},
		{
			name:   "parent_empty_segment_rejected",
			parent: "books//1",
			revID:  "r2",
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidRevisionName,
				cause:  ErrInvalidRevisionName,
			},
		},
		{
			name:   "parent_trailing_slash_rejected",
			parent: "books/1/",
			revID:  "r2",
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidRevisionName,
				cause:  ErrInvalidRevisionName,
			},
		},
		{
			name:   "invalid_revision_id_rejected",
			parent: "books/1",
			revID:  "bad/id",
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidRevisionID,
				cause:  ErrInvalidRevisionID,
			},
		},
		{
			name:       "invalid_option",
			parent:     "books/1",
			revID:      "r1",
			opts:       []RevisionOptions{{TopLevel: true, ParentPattern: bookPattern}},
			wantOptErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := FormatRevisionName(tc.parent, tc.revID, tc.opts...)
			if tc.wantOptErr {
				if !errors.Is(err, ErrInvalidOption) {
					t.Fatalf("FormatRevisionName() err = %v, want %v", err, ErrInvalidOption)
				}
				return
			}
			if tc.wantStatus != nil {
				assertStatusError(t, err, *tc.wantStatus)
				return
			}
			if err != nil {
				t.Fatalf("FormatRevisionName() unexpected error: %v", err)
			}
			if got != tc.want {
				t.Errorf("FormatRevisionName() = %q, want %q", got, tc.want)
			}
			parsed, err := ParseRevisionName(got, tc.opts...)
			if err != nil {
				t.Fatalf("round-trip ParseRevisionName(%q) failed: %v", got, err)
			}
			if parsed.Parent() != tc.parent || parsed.RevisionID() != tc.revID {
				t.Errorf("round-trip mismatch: parent=%q id=%q", parsed.Parent(), parsed.RevisionID())
			}
		})
	}
}

func TestGenerateAndSortRevisions(t *testing.T) {
	seen := make(map[string]struct{}, 16)
	for range 16 {
		id := GenerateRevisionID()
		if len(id) != DefaultRevisionIDLength {
			t.Fatalf("len(GenerateRevisionID()) = %d, want %d", len(id), DefaultRevisionIDLength)
		}
		if err := ValidateRevisionID(id); err != nil {
			t.Fatalf("GenerateRevisionID() %q failed validation: %v", id, err)
		}
		seen[id] = struct{}{}
	}
	if len(seen) < 2 {
		t.Errorf("GenerateRevisionID() produced insufficient uniqueness: %d unique values", len(seen))
	}

	if got := DefaultRevisionOrderBy(); got != "create_time desc" {
		t.Errorf("DefaultRevisionOrderBy() = %q, want %q", got, "create_time desc")
	}

	t1 := time.Date(2025, 1, 1, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2025, 1, 2, 10, 0, 0, 0, time.UTC)
	revs := []Revision[string]{
		{Name: "books/1/revisions/b", Snapshot: "v1b", CreateTime: t1},
		{Name: "books/1/revisions/c", Snapshot: "v2", CreateTime: t2},
		{Name: "books/1/revisions/a", Snapshot: "v1a", CreateTime: t1},
	}
	SortRevisions(revs)

	want := []Revision[string]{
		{Name: "books/1/revisions/c", Snapshot: "v2", CreateTime: t2},
		{Name: "books/1/revisions/a", Snapshot: "v1a", CreateTime: t1},
		{Name: "books/1/revisions/b", Snapshot: "v1b", CreateTime: t1},
	}
	if diff := cmp.Diff(want, revs); diff != "" {
		t.Errorf("SortRevisions() mismatch (-want +got):\n%s", diff)
	}
}

func TestValidateAlias(t *testing.T) {
	tests := []struct {
		name       string
		req        AliasRequest
		opts       []RevisionOptions
		wantID     string
		wantStatus *statusExpectation
		wantOptErr bool
	}{
		{
			name:   "valid_user_alias",
			req:    AliasRequest{Name: "publishers/1/books/2/revisions/c7cfa2a8", AliasID: "1.0.2"},
			wantID: "c7cfa2a8",
		},
		{
			name: "latest_server_alias_rejected",
			req:  AliasRequest{Name: "publishers/1/books/2/revisions/c7cfa2a8", AliasID: LatestAlias},
			opts: []RevisionOptions{{Field: "alias_id"}},
			wantStatus: &statusExpectation{
				code:     aipstatus.CodeInvalidArgument,
				reason:   ReasonReservedRevisionAlias,
				cause:    ErrReservedRevisionAlias,
				field:    "alias_id",
				metadata: map[string]string{"alias_id": "latest"},
			},
		},
		{
			name: "custom_server_alias_rejected",
			req:  AliasRequest{Name: "publishers/1/books/2/revisions/c7cfa2a8", AliasID: "HEAD"},
			opts: []RevisionOptions{{ServerAliases: []string{"HEAD"}}},
			wantStatus: &statusExpectation{
				code:     aipstatus.CodeInvalidArgument,
				reason:   ReasonReservedRevisionAlias,
				cause:    ErrReservedRevisionAlias,
				metadata: map[string]string{"alias_id": "HEAD"},
			},
		},
		{
			name:   "latest_allowed_when_disable_latest_alias",
			req:    AliasRequest{Name: "publishers/1/books/2/revisions/c7cfa2a8", AliasID: LatestAlias},
			opts:   []RevisionOptions{{DisableLatestAlias: true}},
			wantID: "c7cfa2a8",
		},
		{
			name: "invalid_alias_id_rejected",
			req:  AliasRequest{Name: "publishers/1/books/2/revisions/c7cfa2a8", AliasID: "bad/alias"},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidRevisionID,
				cause:  ErrInvalidRevisionID,
			},
		},
		{
			name: "invalid_revision_name_rejected",
			req:  AliasRequest{Name: "publishers/1/books/2@c7cfa2a8", AliasID: "CURRENT"},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidRevisionName,
				cause:  ErrInvalidRevisionName,
			},
		},
		{
			name:       "invalid_option",
			req:        AliasRequest{Name: "books/1/revisions/a", AliasID: "v1"},
			opts:       []RevisionOptions{{ServerAliases: []string{""}}},
			wantOptErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ref, err := ValidateAlias(tc.req, tc.opts...)
			if tc.wantOptErr {
				if !errors.Is(err, ErrInvalidOption) {
					t.Fatalf("ValidateAlias() err = %v, want %v", err, ErrInvalidOption)
				}
				return
			}
			if tc.wantStatus != nil {
				assertStatusError(t, err, *tc.wantStatus)
				return
			}
			if err != nil {
				t.Fatalf("ValidateAlias() unexpected error: %v", err)
			}
			if ref.RevisionID() != tc.wantID {
				t.Errorf("RevisionID() = %q, want %q", ref.RevisionID(), tc.wantID)
			}
		})
	}
}

func TestRevisionDeleteAndRollback(t *testing.T) {
	actionTests := []struct {
		action    RevisionDeleteAction
		wantValid bool
		wantStr   string
	}{
		{action: RevisionDeleteUnspecified, wantValid: false, wantStr: "UNSPECIFIED"},
		{action: RevisionDeleteSnapshot, wantValid: true, wantStr: "SNAPSHOT"},
		{action: RevisionDeleteAlias, wantValid: true, wantStr: "ALIAS"},
		{action: RevisionDeleteNoOp, wantValid: true, wantStr: "NO_OP"},
		{action: RevisionDeleteAction(42), wantValid: false, wantStr: "REVISION_DELETE_ACTION(42)"},
	}

	for _, tc := range actionTests {
		t.Run("action_"+tc.wantStr, func(t *testing.T) {
			if got := tc.action.Valid(); got != tc.wantValid {
				t.Errorf("Valid() = %v, want %v", got, tc.wantValid)
			}
			if got := tc.action.String(); got != tc.wantStr {
				t.Errorf("String() = %q, want %q", got, tc.wantStr)
			}
		})
	}

	deleteTests := []struct {
		name       string
		req        RevisionDeleteRequest
		target     RevisionDeleteTarget
		opts       []RevisionOptions
		wantAction RevisionDeleteAction
		wantStatus *statusExpectation
		wantOptErr bool
	}{
		{
			name:       "delete_snapshot",
			req:        RevisionDeleteRequest{Name: "books/1/revisions/c7cfa2a8"},
			target:     RevisionDeleteTarget{Exists: true, IsAlias: false},
			wantAction: RevisionDeleteSnapshot,
		},
		{
			name:       "delete_user_alias_routes_to_alias_action",
			req:        RevisionDeleteRequest{Name: "books/1/revisions/1.0.2"},
			target:     RevisionDeleteTarget{Exists: true, IsAlias: true},
			wantAction: RevisionDeleteAlias,
		},
		{
			name:   "delete_latest_server_alias_rejected_even_with_allow_missing",
			req:    RevisionDeleteRequest{Name: "books/1/revisions/latest", AllowMissing: true},
			target: RevisionDeleteTarget{Exists: false, IsAlias: true},
			wantStatus: &statusExpectation{
				code:     aipstatus.CodeFailedPrecondition,
				reason:   ReasonReservedRevisionAlias,
				cause:    ErrReservedRevisionAlias,
				metadata: map[string]string{"alias_id": "latest"},
			},
		},
		{
			name:   "delete_missing_without_allow_missing_not_found",
			req:    RevisionDeleteRequest{Name: "books/1/revisions/c7cfa2a8"},
			target: RevisionDeleteTarget{Exists: false},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeNotFound,
				reason: ReasonResourceNotFound,
				cause:  ErrResourceNotFound,
			},
		},
		{
			name:       "delete_missing_with_allow_missing_noop",
			req:        RevisionDeleteRequest{Name: "books/1/revisions/c7cfa2a8", AllowMissing: true},
			target:     RevisionDeleteTarget{Exists: false},
			wantAction: RevisionDeleteNoOp,
		},
		{
			name:   "delete_invalid_name",
			req:    RevisionDeleteRequest{Name: "books/1@c7cfa2a8"},
			target: RevisionDeleteTarget{Exists: true},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidRevisionName,
				cause:  ErrInvalidRevisionName,
			},
		},
		{
			name:       "delete_invalid_option",
			req:        RevisionDeleteRequest{Name: "books/1/revisions/c7cfa2a8"},
			target:     RevisionDeleteTarget{Exists: true},
			opts:       []RevisionOptions{{ErrorDomain: "bad domain"}},
			wantOptErr: true,
		},
	}

	for _, tc := range deleteTests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := CheckRevisionDelete(tc.req, tc.target, tc.opts...)
			if tc.wantOptErr {
				if !errors.Is(err, ErrInvalidOption) {
					t.Fatalf("CheckRevisionDelete() err = %v, want %v", err, ErrInvalidOption)
				}
				return
			}
			if tc.wantStatus != nil {
				assertStatusError(t, err, *tc.wantStatus)
				if got != RevisionDeleteUnspecified {
					t.Errorf("action = %s, want UNSPECIFIED", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("CheckRevisionDelete() unexpected error: %v", err)
			}
			if got != tc.wantAction {
				t.Errorf("action = %s, want %s", got, tc.wantAction)
			}
		})
	}

	t.Run("rollback_valid_latest", func(t *testing.T) {
		ref, err := ValidateRollback(RollbackRequest{Name: "books/1/revisions/latest"}, RollbackTarget{Exists: true})
		if err != nil {
			t.Fatalf("ValidateRollback() unexpected error: %v", err)
		}
		if !ref.IsLatest() {
			t.Errorf("ref.IsLatest() = false, want true")
		}
	})

	t.Run("rollback_missing_not_found", func(t *testing.T) {
		_, err := ValidateRollback(RollbackRequest{Name: "books/1/revisions/c7cfa2a8"}, RollbackTarget{Exists: false})
		assertStatusError(t, err, statusExpectation{
			code:   aipstatus.CodeNotFound,
			reason: ReasonResourceNotFound,
			cause:  ErrResourceNotFound,
		})
	})

	t.Run("rollback_invalid_name_and_option", func(t *testing.T) {
		_, err := ValidateRollback(RollbackRequest{Name: "books/1@abc"}, RollbackTarget{Exists: true})
		assertStatusError(t, err, statusExpectation{
			code:   aipstatus.CodeInvalidArgument,
			reason: ReasonInvalidRevisionName,
			cause:  ErrInvalidRevisionName,
		})

		if _, err := ValidateRollback(RollbackRequest{Name: "books/1/revisions/abc"}, RollbackTarget{Exists: true}, RevisionOptions{}, RevisionOptions{}); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("ValidateRollback() multiple opts err = %v, want %v", err, ErrInvalidOption)
		}
	})
}

func BenchmarkParseRevisionName(b *testing.B) {
	pat := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	raw := "publishers/123/books/les-miserables/revisions/c7cfa2a8"

	b.ReportAllocs()
	for b.Loop() {
		ref, err := ParseRevisionName(raw, RevisionOptions{ParentPattern: pat})
		if err != nil || ref.RevisionID() != "c7cfa2a8" {
			b.Fatalf("unexpected result: ref=%+v err=%v", ref, err)
		}
	}
}
