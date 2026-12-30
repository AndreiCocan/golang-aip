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

func TestRejectFilter(t *testing.T) {
	p := MustNewPolicy[testBook](PolicyConfig{ErrorDomain: "example.com/batch"})
	if err := p.RejectFilter(""); err != nil {
		t.Fatalf("RejectFilter(\"\") unexpected error: %v", err)
	}
	err := p.RejectFilter("state = ARCHIVED")
	assertStatusError(t, err, aipstatus.CodeInvalidArgument, ReasonFilterNotAllowed, ErrFilterNotAllowed, "filter")
}

func TestValidateDelete(t *testing.T) {
	bookPat := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	p := MustNewPolicy[testBook](PolicyConfig{Pattern: bookPat})

	t.Run("flat_delete_valid", func(t *testing.T) {
		plan, err := p.ValidateDelete(DeleteRequest{
			Parent:       "publishers/acme",
			Names:        []string{"publishers/acme/books/b1", "publishers/acme/books/b2"},
			Force:        fields.Set(true),
			AllowMissing: fields.Set(true),
			ValidateOnly: fields.Set(true),
		})
		if err != nil {
			t.Fatalf("ValidateDelete() unexpected error: %v", err)
		}
		if plan.Len() != 2 || !plan.AllValidateOnly() {
			t.Fatalf("unexpected plan: len=%d allValidateOnly=%v", plan.Len(), plan.AllValidateOnly())
		}
		wantNames := []string{"publishers/acme/books/b1", "publishers/acme/books/b2"}
		if diff := cmp.Diff(wantNames, plan.Names()); diff != "" {
			t.Errorf("Names() mismatch (-want +got):\n%s", diff)
		}
		if !plan.Items[0].Force || !plan.Items[0].AllowMissing || !plan.Items[0].ValidateOnly {
			t.Errorf("unexpected flags on item[0]: %+v", plan.Items[0])
		}
	})

	t.Run("both_names_and_requests_rejected", func(t *testing.T) {
		_, err := p.ValidateDelete(DeleteRequest{
			Parent:   "publishers/acme",
			Names:    []string{"publishers/acme/books/b1"},
			Requests: []DeleteItem{{Name: "publishers/acme/books/b1"}},
		})
		if !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("err = %v, want ErrInvalidOption", err)
		}
	})

	t.Run("flat_delete_duplicate_target_rejected", func(t *testing.T) {
		_, err := p.ValidateDelete(DeleteRequest{
			Parent: "publishers/acme",
			Names:  []string{"publishers/acme/books/b1", "publishers/acme/books/b1"},
		})
		assertStatusError(t, err, aipstatus.CodeInvalidArgument, ReasonDuplicateTarget, ErrDuplicateTarget, "names[1]")
	})

	t.Run("nested_delete_requests_valid_and_hoisting", func(t *testing.T) {
		plan, err := p.ValidateDelete(DeleteRequest{
			Parent:       "publishers/acme",
			Force:        fields.Set(true),
			AllowMissing: fields.Set(false),
			Requests: []DeleteItem{
				{Name: "publishers/acme/books/b1", ETag: `W/"1"`},
				{Name: "publishers/acme/books/b2", ETag: `W/"2"`, Force: fields.Set(true)},
			},
		})
		if err != nil {
			t.Fatalf("ValidateDelete(Requests) unexpected error: %v", err)
		}
		if plan.Len() != 2 || !plan.Items[0].Force || plan.Items[0].ETag != `W/"1"` {
			t.Fatalf("unexpected plan: %+v", plan)
		}
	})

	t.Run("nested_delete_requests_errors", func(t *testing.T) {
		_, err := p.ValidateDelete(DeleteRequest{
			Parent: "publishers/acme",
			Force:  fields.Set(true),
			Requests: []DeleteItem{
				{Name: "publishers/acme/books/b1", Force: fields.Set(false)},
			},
		})
		assertStatusError(t, err, aipstatus.CodeInvalidArgument, ReasonHoistedFieldMismatch, ErrHoistedFieldMismatch, "requests[0].force")

		_, err = p.ValidateDelete(DeleteRequest{
			Parent: "publishers/acme",
			Requests: []DeleteItem{
				{Name: "publishers/acme/books/b1", ETag: "\xff"},
			},
		})
		assertStatusError(t, err, aipstatus.CodeInvalidArgument, ReasonInvalidETag, ErrInvalidETag, "requests[0].etag")

		_, err = p.ValidateDelete(DeleteRequest{
			Parent: "publishers/acme",
			Requests: []DeleteItem{
				{Name: "publishers/acme/books/b1"},
				{Name: "publishers/acme/books/b1"},
			},
		})
		assertStatusError(t, err, aipstatus.CodeInvalidArgument, ReasonDuplicateTarget, ErrDuplicateTarget, "requests[1].name")
	})
}

func TestPolicyDeleteAndSoftDelete(t *testing.T) {
	bookPat := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	p := MustNewPolicy[testBook](PolicyConfig{Pattern: bookPat})
	nameOf := func(b testBook) string { return b.Name }
	ctx := context.Background()

	t.Run("hard_delete", func(t *testing.T) {
		var gotNames []string
		err := p.Delete(ctx, DeleteRequest{
			Parent: "publishers/acme",
			Names:  []string{"publishers/acme/books/b1", "publishers/acme/books/b2"},
		}, func(_ context.Context, plan DeletePlan) error {
			gotNames = plan.Names()
			return nil
		})
		if err != nil {
			t.Fatalf("Delete() unexpected error: %v", err)
		}
		if diff := cmp.Diff([]string{"publishers/acme/books/b1", "publishers/acme/books/b2"}, gotNames); diff != "" {
			t.Fatalf("gotNames mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("hard_delete_requests", func(t *testing.T) {
		called := false
		err := p.Delete(ctx, DeleteRequest{
			Parent:   "publishers/acme",
			Requests: []DeleteItem{{Name: "publishers/acme/books/b1"}},
		}, func(_ context.Context, _ DeletePlan) error {
			called = true
			return nil
		})
		if err != nil || !called {
			t.Fatalf("Delete(Requests) = (%v, called=%v)", err, called)
		}
	})

	t.Run("soft_delete_reorders_and_permits_allow_missing", func(t *testing.T) {
		got, err := p.SoftDelete(ctx, DeleteRequest{
			Parent: "publishers/acme",
			Requests: []DeleteItem{
				{Name: "publishers/acme/books/b1"},
				{Name: "publishers/acme/books/b2", AllowMissing: fields.Set(true)},
				{Name: "publishers/acme/books/b3"},
			},
		}, func(_ context.Context, _ DeletePlan) ([]testBook, error) {
			return []testBook{
				{Name: "publishers/acme/books/b3", Title: "Three"},
				{Name: "publishers/acme/books/b1", Title: "One"},
			}, nil
		}, nameOf)
		if err != nil {
			t.Fatalf("SoftDelete() unexpected error: %v", err)
		}
		want := []testBook{
			{Name: "publishers/acme/books/b1", Title: "One"},
			{Name: "publishers/acme/books/b3", Title: "Three"},
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Fatalf("SoftDelete() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("soft_delete_missing_without_allow_missing_fails_not_found", func(t *testing.T) {
		_, err := p.SoftDelete(ctx, DeleteRequest{
			Parent:       "publishers/acme",
			Names:        []string{"publishers/acme/books/b1", "publishers/acme/books/missing"},
			AllowMissing: fields.Set(false),
		}, func(_ context.Context, _ DeletePlan) ([]testBook, error) {
			return []testBook{{Name: "publishers/acme/books/b1", Title: "One"}}, nil
		}, nameOf)
		assertStatusError(t, err, aipstatus.CodeNotFound, ReasonResourceNotFound, ErrResourceNotFound, "")
	})

	t.Run("soft_delete_in_order_fast_path_and_validate_only", func(t *testing.T) {
		got, err := p.SoftDelete(ctx, DeleteRequest{
			Parent: "publishers/acme",
			Names:  []string{"publishers/acme/books/b1", "publishers/acme/books/b2"},
		}, func(_ context.Context, _ DeletePlan) ([]testBook, error) {
			return []testBook{
				{Name: "publishers/acme/books/b1"},
				{Name: "publishers/acme/books/b2"},
			}, nil
		}, nameOf)
		if err != nil || len(got) != 2 {
			t.Fatalf("SoftDelete in-order = (%v, %v)", got, err)
		}

		got, err = p.SoftDelete(ctx, DeleteRequest{
			Parent:       "publishers/acme",
			Names:        []string{"publishers/acme/books/b1"},
			ValidateOnly: fields.Set(true),
		}, func(_ context.Context, _ DeletePlan) ([]testBook, error) {
			return nil, nil
		}, nameOf)
		if err != nil || len(got) != 0 {
			t.Fatalf("SoftDelete validate_only = (%v, %v)", got, err)
		}
	})

	t.Run("nil_callback_rejected", func(t *testing.T) {
		if err := p.Delete(ctx, DeleteRequest{}, nil); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("err = %v, want ErrInvalidOption", err)
		}
	})
}

func BenchmarkValidateDelete(b *testing.B) {
	bookPat := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	p := MustNewPolicy[testBook](PolicyConfig{Pattern: bookPat})
	names := make([]string, 100)
	for i := range names {
		names[i] = fmt.Sprintf("publishers/acme/books/book-%d", i)
	}
	req := DeleteRequest{
		Parent: "publishers/acme",
		Names:  names,
	}

	b.ReportAllocs()
	for b.Loop() {
		if _, err := p.ValidateDelete(req); err != nil {
			b.Fatal(err)
		}
	}
}
