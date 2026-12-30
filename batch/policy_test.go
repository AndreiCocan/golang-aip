package batch

import (
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/fields"
	"github.com/AndreiCocan/golang-aip/resourcename"
)

func assertStatusError(
	t *testing.T,
	err error,
	wantCode aipstatus.Code,
	wantReason string,
	wantCause error,
	wantField string,
) {
	t.Helper()
	if err == nil {
		t.Fatalf("got nil error, want code=%s reason=%s", wantCode, wantReason)
	}
	statusErr, ok := aipstatus.FromError(err)
	if !ok {
		t.Fatalf("got non-status error %T (%v), want *aipstatus.Error", err, err)
	}
	if statusErr.Code() != wantCode {
		t.Errorf("status code = %s, want %s (err=%v)", statusErr.Code(), wantCode, err)
	}
	info := statusErr.ErrorInfo()
	if info.Reason != wantReason {
		t.Errorf("error reason = %q, want %q", info.Reason, wantReason)
	}
	if wantCause != nil && !errors.Is(err, wantCause) {
		t.Errorf("errors.Is(%v, %v) = false, want true", err, wantCause)
	}
	if wantField != "" {
		br, ok := aipstatus.DetailAs[aipstatus.BadRequest](err)
		if !ok {
			t.Fatalf("missing BadRequest detail for field %q in error %v", wantField, err)
		}
		if len(br.FieldViolations) == 0 || br.FieldViolations[0].Field != wantField {
			t.Errorf("BadRequest field violations = %+v, want first field %q", br.FieldViolations, wantField)
		}
	}
}

func TestPolicyDefaultsAndZeroNilSafety(t *testing.T) {
	var nilPolicy *Policy[testBook]
	var zeroPolicy Policy[testBook]
	defaultPolicy := MustNewPolicy[testBook]()

	for name, p := range map[string]*Policy[testBook]{
		"nil":     nilPolicy,
		"zero":    &zeroPolicy,
		"default": defaultPolicy,
	} {
		t.Run(name, func(t *testing.T) {
			if got := p.MaxBatchSize(); got != DefaultMaxBatchSize {
				t.Errorf("MaxBatchSize() = %d, want %d", got, DefaultMaxBatchSize)
			}
			if p.AllowsEmpty() {
				t.Errorf("AllowsEmpty() = true, want false")
			}
			if p.AllowsWildcardParent() {
				t.Errorf("AllowsWildcardParent() = true, want false")
			}
			if !p.RejectsDuplicateTargets() {
				t.Errorf("RejectsDuplicateTargets() = false, want true")
			}
			if p.Pattern() != nil {
				t.Errorf("Pattern() = %v, want nil", p.Pattern())
			}
			if p.Descriptor() != nil {
				t.Errorf("Descriptor() = %v, want nil", p.Descriptor())
			}
			if got := p.ErrorDomain(); got != DefaultErrorDomain {
				t.Errorf("ErrorDomain() = %q, want %q", got, DefaultErrorDomain)
			}
		})
	}
}

func TestNewPolicyValidation(t *testing.T) {
	bookPat := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	topPat := resourcename.MustCompile("publishers/{publisher}")
	bookDesc := resourcename.MustNewDescriptor(resourcename.DescriptorConfig{
		Type:     resourcename.MustParseResourceType("library.googleapis.com/Book"),
		Patterns: []*resourcename.Pattern{bookPat},
	})
	topDesc := resourcename.MustNewDescriptor(resourcename.DescriptorConfig{
		Type:     resourcename.MustParseResourceType("library.googleapis.com/Publisher"),
		Patterns: []*resourcename.Pattern{topPat},
	})
	idVal := resourcename.MustNewIDValidator()

	tests := []struct {
		name    string
		cfg     []PolicyConfig
		wantErr bool
	}{
		{
			name: "valid_with_pattern_and_options",
			cfg: []PolicyConfig{{
				Pattern:               bookPat,
				IDValidator:           idVal,
				MaxBatchSize:          50,
				AllowEmpty:            true,
				AllowWildcardParent:   true,
				RequireParent:         true,
				AllowDuplicateTargets: true,
				AllowFullName:         true,
				Service:               "library.googleapis.com",
				NamesField:            "book_names",
				RequestsField:         "items",
				ResourceIDField:       "book_id",
				ErrorDomain:           "library.example.com",
			}},
		},
		{
			name: "valid_with_descriptor_and_unlimited_size",
			cfg: []PolicyConfig{{
				Descriptor:          bookDesc,
				DisableMaxBatchSize: true,
				ParentOptional:      true,
			}},
		},
		{
			name: "valid_top_level_pattern",
			cfg:  []PolicyConfig{{Pattern: topPat}},
		},
		{
			name: "valid_top_level_descriptor",
			cfg:  []PolicyConfig{{Descriptor: topDesc}},
		},
		{
			name:    "multiple_configs",
			cfg:     []PolicyConfig{{}, {}},
			wantErr: true,
		},
		{
			name:    "conflict_pattern_and_descriptor",
			cfg:     []PolicyConfig{{Pattern: bookPat, Descriptor: bookDesc}},
			wantErr: true,
		},
		{
			name:    "conflict_max_size_and_disable_max_size",
			cfg:     []PolicyConfig{{MaxBatchSize: 10, DisableMaxBatchSize: true}},
			wantErr: true,
		},
		{
			name:    "conflict_require_and_parent_optional",
			cfg:     []PolicyConfig{{RequireParent: true, ParentOptional: true}},
			wantErr: true,
		},
		{
			name:    "service_without_full_name",
			cfg:     []PolicyConfig{{Service: "library.googleapis.com"}},
			wantErr: true,
		},
		{
			name:    "invalid_service_name",
			cfg:     []PolicyConfig{{AllowFullName: true, Service: "INVALID SERVICE"}},
			wantErr: true,
		},
		{
			name:    "require_parent_on_top_level_pattern",
			cfg:     []PolicyConfig{{Pattern: topPat, RequireParent: true}},
			wantErr: true,
		},
		{
			name:    "wildcard_parent_on_top_level_pattern",
			cfg:     []PolicyConfig{{Pattern: topPat, AllowWildcardParent: true}},
			wantErr: true,
		},
		{
			name:    "require_parent_on_top_level_descriptor",
			cfg:     []PolicyConfig{{Descriptor: topDesc, RequireParent: true}},
			wantErr: true,
		},
		{
			name:    "wildcard_parent_on_top_level_descriptor",
			cfg:     []PolicyConfig{{Descriptor: topDesc, AllowWildcardParent: true}},
			wantErr: true,
		},
		{
			name:    "uninitialized_pattern",
			cfg:     []PolicyConfig{{Pattern: &resourcename.Pattern{}}},
			wantErr: true,
		},
		{
			name:    "uninitialized_descriptor",
			cfg:     []PolicyConfig{{Descriptor: &resourcename.Descriptor{}}},
			wantErr: true,
		},
		{
			name:    "max_batch_size_negative",
			cfg:     []PolicyConfig{{MaxBatchSize: -5}},
			wantErr: true,
		},
		{
			name:    "whitespace_names_field",
			cfg:     []PolicyConfig{{NamesField: "   "}},
			wantErr: true,
		},
		{
			name:    "invalid_utf8_names_field",
			cfg:     []PolicyConfig{{NamesField: "\xff"}},
			wantErr: true,
		},
		{
			name:    "whitespace_requests_field",
			cfg:     []PolicyConfig{{RequestsField: " "}},
			wantErr: true,
		},
		{
			name:    "whitespace_resource_id_field",
			cfg:     []PolicyConfig{{ResourceIDField: " "}},
			wantErr: true,
		},
		{
			name:    "invalid_error_domain_whitespace",
			cfg:     []PolicyConfig{{ErrorDomain: "bad domain"}},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p, err := NewPolicy[testBook](tc.cfg...)
			if tc.wantErr {
				if !errors.Is(err, ErrInvalidOption) {
					t.Fatalf("NewPolicy() err = %v, want ErrInvalidOption", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("NewPolicy() unexpected error: %v", err)
			}
			if p == nil {
				t.Fatalf("NewPolicy() returned nil policy")
			}
		})
	}
}

func TestMustNewPolicyPanics(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatalf("MustNewPolicy() did not panic on invalid option")
		}
	}()
	MustNewPolicy[testBook](PolicyConfig{MaxBatchSize: -1})
}

func TestValidateHoistableField(t *testing.T) {
	tests := []struct {
		field   string
		wantErr error
	}{
		{field: "read_mask"},
		{field: "update_mask"},
		{field: "view"},
		{field: "validate_only"},
		{field: "allow_missing"},
		{field: "force"},
		{field: "id", wantErr: ErrForbiddenHoistField},
		{field: "ID", wantErr: ErrForbiddenHoistField},
		{field: "uid", wantErr: ErrForbiddenHoistField},
		{field: "etag", wantErr: ErrForbiddenHoistField},
		{field: "ETag", wantErr: ErrForbiddenHoistField},
		{field: "name", wantErr: ErrForbiddenHoistField},
		{field: "request_id", wantErr: ErrForbiddenHoistField},
		{field: "resource", wantErr: ErrForbiddenHoistField},
		{field: "book_id", wantErr: ErrForbiddenHoistField},
		{field: "BOOK_ID", wantErr: ErrForbiddenHoistField},
		{field: "resource.etag", wantErr: ErrForbiddenHoistField},
		{field: "item.book_id", wantErr: ErrForbiddenHoistField},
		{field: "", wantErr: ErrInvalidOption},
		{field: "   ", wantErr: ErrInvalidOption},
		{field: "\xff", wantErr: ErrInvalidOption},
	}

	for _, tc := range tests {
		t.Run(tc.field, func(t *testing.T) {
			err := ValidateHoistableField(tc.field)
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("ValidateHoistableField(%q) unexpected error: %v", tc.field, err)
				}
				return
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("ValidateHoistableField(%q) err = %v, want %v", tc.field, err, tc.wantErr)
			}
		})
	}
}

func TestReconcileHoisted(t *testing.T) {
	p := MustNewPolicy[testBook](PolicyConfig{ErrorDomain: "example.com/batch"})

	t.Run("comparable_cases", func(t *testing.T) {
		tests := []struct {
			name      string
			field     string
			index     int
			batchVal  fields.Optional[bool]
			childVal  fields.Optional[bool]
			wantVal   fields.Optional[bool]
			wantErr   error
			wantField string
		}{
			{
				name:    "neither_set",
				field:   "validate_only",
				index:   0,
				wantVal: fields.Unset[bool](),
			},
			{
				name:     "batch_only",
				field:    "validate_only",
				index:    0,
				batchVal: fields.Set(true),
				wantVal:  fields.Set(true),
			},
			{
				name:     "child_only",
				field:    "validate_only",
				index:    0,
				childVal: fields.Set(true),
				wantVal:  fields.Set(true),
			},
			{
				name:     "both_match",
				field:    "validate_only",
				index:    1,
				batchVal: fields.Set(true),
				childVal: fields.Set(true),
				wantVal:  fields.Set(true),
			},
			{
				name:      "both_mismatch",
				field:     "validate_only",
				index:     2,
				batchVal:  fields.Set(true),
				childVal:  fields.Set(false),
				wantErr:   ErrHoistedFieldMismatch,
				wantField: "requests[2].validate_only",
			},
			{
				name:    "forbidden_field",
				field:   "book_id",
				index:   0,
				wantErr: ErrForbiddenHoistField,
			},
			{
				name:    "negative_index",
				field:   "validate_only",
				index:   -1,
				wantErr: ErrInvalidIndex,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				got, err := ReconcileHoisted(p, tc.field, tc.index, tc.batchVal, tc.childVal)
				if tc.wantErr != nil {
					if tc.wantField != "" {
						assertStatusError(t, err, aipstatus.CodeInvalidArgument, ReasonHoistedFieldMismatch, tc.wantErr, tc.wantField)
					} else if !errors.Is(err, tc.wantErr) {
						t.Fatalf("err = %v, want %v", err, tc.wantErr)
					}
					return
				}
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if got != tc.wantVal {
					t.Errorf("got %+v, want %+v", got, tc.wantVal)
				}
			})
		}
	})

	t.Run("func_nil_equal", func(t *testing.T) {
		_, err := ReconcileHoistedFunc(p, "custom_field", 0, fields.Set("a"), fields.Set("a"), nil)
		if !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("err = %v, want ErrInvalidOption", err)
		}
	})

	t.Run("mask_reconciliation", func(t *testing.T) {
		m1 := fields.MustParse("title,author")
		m2 := fields.MustParse("author,title")
		m3 := fields.MustParse("title")

		got, err := p.ReconcileHoistedMask("update_mask", 0, m1, m2)
		if err != nil || !got.Equal(m1) {
			t.Fatalf("ReconcileHoistedMask matching normalized = (%v, %v), want %v", got, err, m1)
		}

		got, err = p.ReconcileHoistedMask("update_mask", 0, fields.Omitted(), m3)
		if err != nil || !got.Equal(m3) {
			t.Fatalf("ReconcileHoistedMask child only = (%v, %v), want %v", got, err, m3)
		}

		got, err = p.ReconcileHoistedMask("update_mask", 0, m1, fields.Omitted())
		if err != nil || !got.Equal(m1) {
			t.Fatalf("ReconcileHoistedMask batch only = (%v, %v), want %v", got, err, m1)
		}

		_, err = p.ReconcileHoistedMask("update_mask", 3, m1, m3)
		assertStatusError(t, err, aipstatus.CodeInvalidArgument, ReasonHoistedFieldMismatch, ErrHoistedFieldMismatch, "requests[3].update_mask")

		_, err = p.ReconcileHoistedMask("etag", 0, m1, m1)
		if !errors.Is(err, ErrForbiddenHoistField) {
			t.Fatalf("forbidden field err = %v, want ErrForbiddenHoistField", err)
		}

		_, err = p.ReconcileHoistedMask("update_mask", -1, m1, m1)
		if !errors.Is(err, ErrInvalidIndex) {
			t.Fatalf("negative index err = %v, want ErrInvalidIndex", err)
		}
	})

	t.Run("view_reconciliation", func(t *testing.T) {
		got, err := p.ReconcileHoistedView("view", 0, fields.ViewBasic, fields.ViewUnspecified)
		if err != nil || got != fields.ViewBasic {
			t.Fatalf("batch only = (%v, %v), want BASIC", got, err)
		}
		got, err = p.ReconcileHoistedView("view", 0, fields.ViewUnspecified, fields.ViewFull)
		if err != nil || got != fields.ViewFull {
			t.Fatalf("child only = (%v, %v), want FULL", got, err)
		}
		got, err = p.ReconcileHoistedView("view", 0, fields.ViewFull, fields.ViewFull)
		if err != nil || got != fields.ViewFull {
			t.Fatalf("matching = (%v, %v), want FULL", got, err)
		}
		_, err = p.ReconcileHoistedView("view", 1, fields.ViewBasic, fields.ViewFull)
		assertStatusError(t, err, aipstatus.CodeInvalidArgument, ReasonHoistedFieldMismatch, ErrHoistedFieldMismatch, "requests[1].view")

		_, err = p.ReconcileHoistedView("request_id", 0, fields.ViewBasic, fields.ViewBasic)
		if !errors.Is(err, ErrForbiddenHoistField) {
			t.Fatalf("forbidden field err = %v, want ErrForbiddenHoistField", err)
		}
		_, err = p.ReconcileHoistedView("view", -1, fields.ViewBasic, fields.ViewBasic)
		if !errors.Is(err, ErrInvalidIndex) {
			t.Fatalf("negative index err = %v, want ErrInvalidIndex", err)
		}
	})
}

func TestOrderResults(t *testing.T) {
	type item struct {
		Name string
		Val  int
	}
	nameOf := func(v item) string { return v.Name }

	bookDesc := resourcename.MustNewDescriptor(resourcename.DescriptorConfig{
		Type:     resourcename.MustParseResourceType("library.googleapis.com/Book"),
		Patterns: []*resourcename.Pattern{resourcename.MustCompile("publishers/{publisher}/books/{book}")},
	})
	p := MustNewPolicy[item](PolicyConfig{Descriptor: bookDesc})

	t.Run("nil_nameOf", func(t *testing.T) {
		_, err := p.OrderResults([]string{"a"}, []item{{Name: "a"}}, nil)
		if !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("err = %v, want ErrInvalidOption", err)
		}
	})

	t.Run("empty_expected", func(t *testing.T) {
		got, err := p.OrderResults(nil, nil, nameOf)
		if err != nil || len(got) != 0 {
			t.Fatalf("got (%v, %v), want empty nil error", got, err)
		}
	})

	t.Run("in_order_fast_path", func(t *testing.T) {
		expected := []string{"a", "b", "c"}
		fetched := []item{{Name: "a", Val: 1}, {Name: "b", Val: 2}, {Name: "c", Val: 3}}
		got, err := p.OrderResults(expected, fetched, nameOf)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if diff := cmp.Diff(fetched, got); diff != "" {
			t.Fatalf("OrderResults mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("out_of_order_and_duplicates", func(t *testing.T) {
		expected := []string{"a", "b", "a"}
		fetched := []item{{Name: "b", Val: 2}, {Name: "a", Val: 1}}
		want := []item{{Name: "a", Val: 1}, {Name: "b", Val: 2}, {Name: "a", Val: 1}}
		got, err := p.OrderResults(expected, fetched, nameOf)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Fatalf("OrderResults mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("missing_first_in_request_order", func(t *testing.T) {
		expected := []string{"publishers/p1/books/a", "publishers/p1/books/b", "publishers/p1/books/c"}
		fetched := []item{{Name: "publishers/p1/books/a", Val: 1}}
		_, err := p.OrderResults(expected, fetched, nameOf)
		assertStatusError(t, err, aipstatus.CodeNotFound, ReasonResourceNotFound, ErrResourceNotFound, "")
		ri, ok := aipstatus.DetailAs[aipstatus.ResourceInfo](err)
		if !ok {
			t.Fatalf("missing ResourceInfo detail in %v", err)
		}
		if ri.ResourceName != "publishers/p1/books/b" {
			t.Errorf("ResourceInfo.ResourceName = %q, want %q", ri.ResourceName, "publishers/p1/books/b")
		}
		if ri.ResourceType != "library.googleapis.com/Book" {
			t.Errorf("ResourceInfo.ResourceType = %q, want %q", ri.ResourceType, "library.googleapis.com/Book")
		}
	})
}
