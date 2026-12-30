package batch

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/fields"
	"github.com/AndreiCocan/golang-aip/resourcename"
)

func TestValidateCreate(t *testing.T) {
	bookPat := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	topPat := resourcename.MustCompile("publishers/{publisher}")

	t.Run("inherits_parent_and_reconciles_validate_only", func(t *testing.T) {
		p := MustNewPolicy[string](PolicyConfig{Pattern: bookPat, ResourceIDField: "book_id"})
		plan, err := p.ValidateCreate(CreateRequest[string]{
			Parent:       "publishers/acme",
			ValidateOnly: fields.Set(true),
			Requests: []CreateItem[string]{
				{ResourceID: "book-1", Resource: "One"},
				{Parent: "publishers/acme", ResourceID: "book-2", Resource: "Two", ValidateOnly: fields.Set(true)},
				{Resource: "Three"},
			},
		})
		if err != nil {
			t.Fatalf("ValidateCreate() unexpected error: %v", err)
		}
		if plan.Len() != 3 {
			t.Fatalf("plan.Len() = %d, want 3", plan.Len())
		}
		if !plan.AllValidateOnly() {
			t.Errorf("AllValidateOnly() = false, want true")
		}
		for i, item := range plan.Items {
			if item.Parent != "publishers/acme" {
				t.Errorf("item[%d].Parent = %q, want publishers/acme", i, item.Parent)
			}
			if !item.ValidateOnly {
				t.Errorf("item[%d].ValidateOnly = false, want true", i)
			}
		}
	})

	t.Run("wildcard_parent_allows_same_id_under_different_parents", func(t *testing.T) {
		p := MustNewPolicy[string](PolicyConfig{Pattern: bookPat, AllowWildcardParent: true})
		plan, err := p.ValidateCreate(CreateRequest[string]{
			Parent: "publishers/-",
			Requests: []CreateItem[string]{
				{Parent: "publishers/p1", ResourceID: "book-1", Resource: "A"},
				{Parent: "publishers/p2", ResourceID: "book-1", Resource: "B"},
			},
		})
		if err != nil {
			t.Fatalf("ValidateCreate() unexpected error: %v", err)
		}
		if plan.Len() != 2 || plan.Items[0].Parent != "publishers/p1" || plan.Items[1].Parent != "publishers/p2" {
			t.Fatalf("unexpected plan: %+v", plan)
		}
	})

	t.Run("top_level_create", func(t *testing.T) {
		p := MustNewPolicy[string](PolicyConfig{Pattern: topPat})
		plan, err := p.ValidateCreate(CreateRequest[string]{
			Requests: []CreateItem[string]{
				{ResourceID: "pub-1", Resource: "Acme"},
				{ResourceID: "pub-2", Resource: "Beta"},
			},
		})
		if err != nil {
			t.Fatalf("ValidateCreate() unexpected error: %v", err)
		}
		if plan.Len() != 2 || plan.Items[0].Parent != "" {
			t.Fatalf("unexpected top-level plan: %+v", plan)
		}
	})

	t.Run("custom_id_validator", func(t *testing.T) {
		v := resourcename.MustNewIDValidator(resourcename.IDOptions{MinLength: 5})
		p := MustNewPolicy[string](PolicyConfig{Pattern: bookPat, IDValidator: v, ResourceIDField: "book_id"})
		_, err := p.ValidateCreate(CreateRequest[string]{
			Parent: "publishers/acme",
			Requests: []CreateItem[string]{
				{ResourceID: "abc", Resource: "Short"},
			},
		})
		assertStatusError(t, err, aipstatus.CodeInvalidArgument, resourcename.ReasonIDTooShort, resourcename.ErrIDTooShort, "requests[0].book_id")
	})

	t.Run("error_cases", func(t *testing.T) {
		tests := []struct {
			name       string
			policy     *Policy[string]
			req        CreateRequest[string]
			wantReason string
			wantCause  error
			wantField  string
		}{
			{
				name:       "empty_batch",
				policy:     MustNewPolicy[string](PolicyConfig{Pattern: bookPat}),
				req:        CreateRequest[string]{Parent: "publishers/acme"},
				wantReason: ReasonEmptyBatch,
				wantCause:  ErrEmptyBatch,
				wantField:  "requests",
			},
			{
				name:   "missing_child_parent_under_wildcard_batch_parent",
				policy: MustNewPolicy[string](PolicyConfig{Pattern: bookPat, AllowWildcardParent: true}),
				req: CreateRequest[string]{
					Parent:   "publishers/-",
					Requests: []CreateItem[string]{{Resource: "One"}},
				},
				wantReason: ReasonMissingParent,
				wantCause:  ErrMissingParent,
				wantField:  "requests[0].parent",
			},
			{
				name:   "child_wildcard_parent_rejected",
				policy: MustNewPolicy[string](PolicyConfig{Pattern: bookPat, AllowWildcardParent: true}),
				req: CreateRequest[string]{
					Parent:   "-",
					Requests: []CreateItem[string]{{Parent: "publishers/-", Resource: "One"}},
				},
				wantReason: ReasonWildcardParentNotAllowed,
				wantCause:  ErrWildcardParentNotAllowed,
				wantField:  "requests[0].parent",
			},
			{
				name:   "child_literal_dash_parent_rejected",
				policy: MustNewPolicy[string](PolicyConfig{Pattern: bookPat, AllowWildcardParent: true}),
				req: CreateRequest[string]{
					Parent:   "-",
					Requests: []CreateItem[string]{{Parent: "-", Resource: "One"}},
				},
				wantReason: ReasonWildcardParentNotAllowed,
				wantCause:  ErrWildcardParentNotAllowed,
				wantField:  "requests[0].parent",
			},
			{
				name:   "missing_child_parent_when_parent_optional_on_nested_resource",
				policy: MustNewPolicy[string](PolicyConfig{Pattern: bookPat, ParentOptional: true}),
				req: CreateRequest[string]{
					Requests: []CreateItem[string]{{Resource: "One"}},
				},
				wantReason: ReasonMissingParent,
				wantCause:  ErrMissingParent,
				wantField:  "requests[0].parent",
			},
			{
				name:   "unexpected_child_parent_on_top_level",
				policy: MustNewPolicy[string](PolicyConfig{Pattern: topPat}),
				req: CreateRequest[string]{
					Requests: []CreateItem[string]{{Parent: "orgs/o1", Resource: "One"}},
				},
				wantReason: ReasonUnexpectedParent,
				wantCause:  ErrUnexpectedParent,
				wantField:  "requests[0].parent",
			},
			{
				name:   "duplicate_resource_id_same_parent",
				policy: MustNewPolicy[string](PolicyConfig{Pattern: bookPat, ResourceIDField: "book_id"}),
				req: CreateRequest[string]{
					Parent: "publishers/acme",
					Requests: []CreateItem[string]{
						{ResourceID: "book-1", Resource: "One"},
						{ResourceID: "book-1", Resource: "Two"},
					},
				},
				wantReason: ReasonDuplicateResourceID,
				wantCause:  ErrDuplicateResourceID,
				wantField:  "requests[1].book_id",
			},
			{
				name:   "invalid_resource_id_default_validator",
				policy: MustNewPolicy[string](PolicyConfig{Pattern: bookPat}),
				req: CreateRequest[string]{
					Parent:   "publishers/acme",
					Requests: []CreateItem[string]{{ResourceID: "BAD_ID", Resource: "One"}},
				},
				wantReason: resourcename.ReasonIDInvalidFormat,
				wantCause:  resourcename.ErrIDInvalidFormat,
				wantField:  "requests[0].resource_id",
			},
			{
				name:   "hoisted_validate_only_mismatch",
				policy: MustNewPolicy[string](PolicyConfig{Pattern: bookPat}),
				req: CreateRequest[string]{
					Parent:       "publishers/acme",
					ValidateOnly: fields.Set(true),
					Requests: []CreateItem[string]{
						{Resource: "One", ValidateOnly: fields.Set(false)},
					},
				},
				wantReason: ReasonHoistedFieldMismatch,
				wantCause:  ErrHoistedFieldMismatch,
				wantField:  "requests[0].validate_only",
			},
			{
				name:   "child_parent_mismatch",
				policy: MustNewPolicy[string](PolicyConfig{Pattern: bookPat}),
				req: CreateRequest[string]{
					Parent:   "publishers/acme",
					Requests: []CreateItem[string]{{Parent: "publishers/other", Resource: "One"}},
				},
				wantReason: ReasonParentMismatch,
				wantCause:  ErrParentMismatch,
				wantField:  "requests[0].parent",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				_, err := tc.policy.ValidateCreate(tc.req)
				assertStatusError(t, err, aipstatus.CodeInvalidArgument, tc.wantReason, tc.wantCause, tc.wantField)
			})
		}
	})
}

func TestPolicyCreate(t *testing.T) {
	bookPat := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	p := MustNewPolicy[testBook](PolicyConfig{Pattern: bookPat})
	ctx := context.Background()

	t.Run("success", func(t *testing.T) {
		got, err := p.Create(ctx, CreateRequest[testBook]{
			Parent: "publishers/acme",
			Requests: []CreateItem[testBook]{
				{ResourceID: "b1", Resource: testBook{Title: "One"}},
				{ResourceID: "b2", Resource: testBook{Title: "Two"}},
			},
		}, func(_ context.Context, plan CreatePlan[testBook]) ([]testBook, error) {
			out := make([]testBook, plan.Len())
			for i, item := range plan.Items {
				out[i] = testBook{Name: item.Parent + "/books/" + item.ResourceID, Title: item.Resource.Title}
			}
			return out, nil
		})
		if err != nil {
			t.Fatalf("Create() unexpected error: %v", err)
		}
		want := []testBook{
			{Name: "publishers/acme/books/b1", Title: "One"},
			{Name: "publishers/acme/books/b2", Title: "Two"},
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Fatalf("Create() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("result_count_mismatch", func(t *testing.T) {
		_, err := p.Create(ctx, CreateRequest[testBook]{
			Parent:   "publishers/acme",
			Requests: []CreateItem[testBook]{{Resource: testBook{Title: "One"}}, {Resource: testBook{Title: "Two"}}},
		}, func(_ context.Context, _ CreatePlan[testBook]) ([]testBook, error) {
			return []testBook{{Name: "publishers/acme/books/b1"}}, nil
		})
		if !errors.Is(err, ErrResultCountMismatch) {
			t.Fatalf("err = %v, want ErrResultCountMismatch", err)
		}
	})

	t.Run("validate_only_allows_empty_response", func(t *testing.T) {
		got, err := p.Create(ctx, CreateRequest[testBook]{
			Parent:       "publishers/acme",
			ValidateOnly: fields.Set(true),
			Requests:     []CreateItem[testBook]{{Resource: testBook{Title: "One"}}, {Resource: testBook{Title: "Two"}}},
		}, func(_ context.Context, _ CreatePlan[testBook]) ([]testBook, error) {
			return nil, nil
		})
		if err != nil || len(got) != 0 {
			t.Fatalf("Create validate_only = (%v, %v), want empty nil error", got, err)
		}
	})

	t.Run("nil_callback_fails", func(t *testing.T) {
		_, err := p.Create(ctx, CreateRequest[testBook]{}, nil)
		if !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("err = %v, want ErrInvalidOption", err)
		}
	})
}

func BenchmarkValidateCreate(b *testing.B) {
	bookPat := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	p := MustNewPolicy[string](PolicyConfig{Pattern: bookPat})
	items := make([]CreateItem[string], 100)
	for i := range items {
		items[i] = CreateItem[string]{
			ResourceID: fmt.Sprintf("book-%d", i),
			Resource:   "Title",
		}
	}
	req := CreateRequest[string]{
		Parent:   "publishers/acme",
		Requests: items,
	}

	b.ReportAllocs()
	for b.Loop() {
		if _, err := p.ValidateCreate(req); err != nil {
			b.Fatal(err)
		}
	}
}
