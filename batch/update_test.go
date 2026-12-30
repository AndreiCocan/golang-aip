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

func TestValidateUpdate(t *testing.T) {
	bookPat := resourcename.MustCompile("publishers/{publisher}/books/{book}")

	t.Run("valid_with_hoisted_fields_and_etags", func(t *testing.T) {
		p := MustNewPolicy[string](PolicyConfig{Pattern: bookPat})
		mask := fields.MustParse("title,author")
		plan, err := p.ValidateUpdate(UpdateRequest[string]{
			Parent:       "publishers/acme",
			UpdateMask:   mask,
			AllowMissing: fields.Set(true),
			ValidateOnly: fields.Set(true),
			Requests: []UpdateItem[string]{
				{Name: "publishers/acme/books/b1", Resource: "One", ETag: `W/"1"`},
				{
					Name:         "publishers/acme/books/b2",
					Resource:     "Two",
					UpdateMask:   fields.MustParse("author,title"),
					AllowMissing: fields.Set(true),
					ETag:         `W/"2"`,
				},
			},
		})
		if err != nil {
			t.Fatalf("ValidateUpdate() unexpected error: %v", err)
		}
		if plan.Len() != 2 || !plan.AllValidateOnly() {
			t.Fatalf("unexpected plan: len=%d allValidateOnly=%v", plan.Len(), plan.AllValidateOnly())
		}
		wantNames := []string{"publishers/acme/books/b1", "publishers/acme/books/b2"}
		if diff := cmp.Diff(wantNames, plan.Names()); diff != "" {
			t.Errorf("Names() mismatch (-want +got):\n%s", diff)
		}
		if !plan.Items[0].AllowMissing || !plan.Items[0].UpdateMask.Equal(mask) || plan.Items[0].ETag != `W/"1"` {
			t.Errorf("unexpected item[0]: %+v", plan.Items[0])
		}
	})

	t.Run("allow_duplicate_targets_opt_out", func(t *testing.T) {
		p := MustNewPolicy[string](PolicyConfig{Pattern: bookPat, AllowDuplicateTargets: true})
		plan, err := p.ValidateUpdate(UpdateRequest[string]{
			Parent: "publishers/acme",
			Requests: []UpdateItem[string]{
				{Name: "publishers/acme/books/b1", Resource: "One"},
				{Name: "publishers/acme/books/b1", Resource: "Two"},
			},
		})
		if err != nil || plan.Len() != 2 {
			t.Fatalf("AllowDuplicateTargets failed: plan=%+v err=%v", plan, err)
		}
	})

	t.Run("error_cases", func(t *testing.T) {
		p := MustNewPolicy[string](PolicyConfig{Pattern: bookPat})
		tests := []struct {
			name       string
			req        UpdateRequest[string]
			wantReason string
			wantCause  error
			wantField  string
		}{
			{
				name: "duplicate_target_rejected_by_default",
				req: UpdateRequest[string]{
					Parent: "publishers/acme",
					Requests: []UpdateItem[string]{
						{Name: "publishers/acme/books/b1"},
						{Name: "publishers/acme/books/b1"},
					},
				},
				wantReason: ReasonDuplicateTarget,
				wantCause:  ErrDuplicateTarget,
				wantField:  "requests[1].name",
			},
			{
				name: "invalid_utf8_etag",
				req: UpdateRequest[string]{
					Parent: "publishers/acme",
					Requests: []UpdateItem[string]{
						{Name: "publishers/acme/books/b1", ETag: "\xff"},
					},
				},
				wantReason: ReasonInvalidETag,
				wantCause:  ErrInvalidETag,
				wantField:  "requests[0].etag",
			},
			{
				name: "hoisted_update_mask_mismatch",
				req: UpdateRequest[string]{
					Parent:     "publishers/acme",
					UpdateMask: fields.MustParse("title"),
					Requests: []UpdateItem[string]{
						{Name: "publishers/acme/books/b1", UpdateMask: fields.MustParse("author")},
					},
				},
				wantReason: ReasonHoistedFieldMismatch,
				wantCause:  ErrHoistedFieldMismatch,
				wantField:  "requests[0].update_mask",
			},
			{
				name: "hoisted_allow_missing_mismatch",
				req: UpdateRequest[string]{
					Parent:       "publishers/acme",
					AllowMissing: fields.Set(true),
					Requests: []UpdateItem[string]{
						{Name: "publishers/acme/books/b1", AllowMissing: fields.Set(false)},
					},
				},
				wantReason: ReasonHoistedFieldMismatch,
				wantCause:  ErrHoistedFieldMismatch,
				wantField:  "requests[0].allow_missing",
			},
			{
				name: "hoisted_validate_only_mismatch",
				req: UpdateRequest[string]{
					Parent:       "publishers/acme",
					ValidateOnly: fields.Set(false),
					Requests: []UpdateItem[string]{
						{Name: "publishers/acme/books/b1", ValidateOnly: fields.Set(true)},
					},
				},
				wantReason: ReasonHoistedFieldMismatch,
				wantCause:  ErrHoistedFieldMismatch,
				wantField:  "requests[0].validate_only",
			},
			{
				name: "parent_mismatch",
				req: UpdateRequest[string]{
					Parent: "publishers/acme",
					Requests: []UpdateItem[string]{
						{Name: "publishers/other/books/b1"},
					},
				},
				wantReason: ReasonParentMismatch,
				wantCause:  ErrParentMismatch,
				wantField:  "requests[0].name",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				_, err := p.ValidateUpdate(tc.req)
				assertStatusError(t, err, aipstatus.CodeInvalidArgument, tc.wantReason, tc.wantCause, tc.wantField)
			})
		}
	})
}

func TestPolicyUpdate(t *testing.T) {
	bookPat := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	p := MustNewPolicy[testBook](PolicyConfig{Pattern: bookPat})
	nameOf := func(b testBook) string { return b.Name }
	ctx := context.Background()

	t.Run("in_order_fast_path", func(t *testing.T) {
		got, err := p.Update(ctx, UpdateRequest[testBook]{
			Parent: "publishers/acme",
			Requests: []UpdateItem[testBook]{
				{Name: "publishers/acme/books/b1", Resource: testBook{Title: "One"}},
				{Name: "publishers/acme/books/b2", Resource: testBook{Title: "Two"}},
			},
		}, func(_ context.Context, _ UpdatePlan[testBook]) ([]testBook, error) {
			return []testBook{
				{Name: "publishers/acme/books/b1", Title: "One"},
				{Name: "publishers/acme/books/b2", Title: "Two"},
			}, nil
		}, nameOf)
		if err != nil {
			t.Fatalf("Update() unexpected error: %v", err)
		}
		want := []testBook{
			{Name: "publishers/acme/books/b1", Title: "One"},
			{Name: "publishers/acme/books/b2", Title: "Two"},
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Fatalf("Update() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("reorders_out_of_order_results", func(t *testing.T) {
		got, err := p.Update(ctx, UpdateRequest[testBook]{
			Parent: "publishers/acme",
			Requests: []UpdateItem[testBook]{
				{Name: "publishers/acme/books/b1", Resource: testBook{Title: "One"}},
				{Name: "publishers/acme/books/b2", Resource: testBook{Title: "Two"}},
			},
		}, func(_ context.Context, _ UpdatePlan[testBook]) ([]testBook, error) {
			return []testBook{
				{Name: "publishers/acme/books/b2", Title: "Two"},
				{Name: "publishers/acme/books/b1", Title: "One"},
			}, nil
		}, nameOf)
		if err != nil {
			t.Fatalf("Update() unexpected error: %v", err)
		}
		want := []testBook{
			{Name: "publishers/acme/books/b1", Title: "One"},
			{Name: "publishers/acme/books/b2", Title: "Two"},
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Fatalf("Update() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("validate_only_empty_response", func(t *testing.T) {
		got, err := p.Update(ctx, UpdateRequest[testBook]{
			Parent:       "publishers/acme",
			ValidateOnly: fields.Set(true),
			Requests: []UpdateItem[testBook]{
				{Name: "publishers/acme/books/b1", Resource: testBook{Title: "One"}},
			},
		}, func(_ context.Context, _ UpdatePlan[testBook]) ([]testBook, error) {
			return nil, nil
		}, nameOf)
		if err != nil || len(got) != 0 {
			t.Fatalf("Update validate_only = (%v, %v)", got, err)
		}
	})

	t.Run("missing_updated_resource_not_found", func(t *testing.T) {
		_, err := p.Update(ctx, UpdateRequest[testBook]{
			Parent: "publishers/acme",
			Requests: []UpdateItem[testBook]{
				{Name: "publishers/acme/books/b1"},
				{Name: "publishers/acme/books/b2"},
			},
		}, func(_ context.Context, _ UpdatePlan[testBook]) ([]testBook, error) {
			return []testBook{{Name: "publishers/acme/books/b1"}}, nil
		}, nameOf)
		assertStatusError(t, err, aipstatus.CodeNotFound, ReasonResourceNotFound, ErrResourceNotFound, "")
	})

	t.Run("invalid_args", func(t *testing.T) {
		_, err := p.Update(ctx, UpdateRequest[testBook]{}, nil, nameOf)
		if !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("err = %v, want ErrInvalidOption", err)
		}
	})
}

func BenchmarkValidateUpdate(b *testing.B) {
	bookPat := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	p := MustNewPolicy[string](PolicyConfig{Pattern: bookPat})
	mask := fields.MustParse("title,author")
	items := make([]UpdateItem[string], 100)
	for i := range items {
		items[i] = UpdateItem[string]{
			Name:     fmt.Sprintf("publishers/acme/books/book-%d", i),
			Resource: "Updated",
			ETag:     `W/"1"`,
		}
	}
	req := UpdateRequest[string]{
		Parent:     "publishers/acme",
		UpdateMask: mask,
		Requests:   items,
	}

	b.ReportAllocs()
	for b.Loop() {
		if _, err := p.ValidateUpdate(req); err != nil {
			b.Fatal(err)
		}
	}
}
