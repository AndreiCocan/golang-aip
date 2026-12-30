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

type testBook struct {
	Name  string
	Title string
}

func TestValidateGet(t *testing.T) {
	bookPat := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	locBookPat := resourcename.MustCompile("projects/{project}/locations/{location}/books/{book}")
	topPat := resourcename.MustCompile("publishers/{publisher}")
	bookDesc := resourcename.MustNewDescriptor(resourcename.DescriptorConfig{
		Type:     resourcename.MustParseResourceType("library.googleapis.com/Book"),
		Patterns: []*resourcename.Pattern{bookPat},
	})

	t.Run("pattern_valid_with_duplicates", func(t *testing.T) {
		p := MustNewPolicy[testBook](PolicyConfig{Pattern: bookPat})
		mask := fields.MustParse("title")
		plan, err := p.ValidateGet(GetRequest{
			Parent:   "publishers/acme",
			Names:    []string{"publishers/acme/books/b1", "publishers/acme/books/b2", "publishers/acme/books/b1"},
			ReadMask: mask,
			View:     fields.ViewBasic,
		})
		if err != nil {
			t.Fatalf("ValidateGet() unexpected error: %v", err)
		}
		if plan.Len() != 3 {
			t.Fatalf("plan.Len() = %d, want 3", plan.Len())
		}
		wantNames := []string{"publishers/acme/books/b1", "publishers/acme/books/b2", "publishers/acme/books/b1"}
		if diff := cmp.Diff(wantNames, plan.Names()); diff != "" {
			t.Errorf("Names() mismatch (-want +got):\n%s", diff)
		}
		wantUnique := []string{"publishers/acme/books/b1", "publishers/acme/books/b2"}
		if diff := cmp.Diff(wantUnique, plan.UniqueNames()); diff != "" {
			t.Errorf("UniqueNames() mismatch (-want +got):\n%s", diff)
		}
		if plan.Items[0].Parent != "publishers/acme" || plan.Items[0].View != fields.ViewBasic || !plan.Items[0].ReadMask.Equal(mask) {
			t.Errorf("unexpected resolved item: %+v", plan.Items[0])
		}
	})

	t.Run("both_names_and_requests_rejected", func(t *testing.T) {
		p := MustNewPolicy[testBook](PolicyConfig{Pattern: bookPat})
		_, err := p.ValidateGet(GetRequest{
			Parent:   "publishers/acme",
			Names:    []string{"publishers/acme/books/b1"},
			Requests: []GetItem{{Name: "publishers/acme/books/b1"}},
		})
		if !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("err = %v, want ErrInvalidOption", err)
		}
	})

	t.Run("wildcard_parent_literal_and_partial", func(t *testing.T) {
		p := MustNewPolicy[testBook](PolicyConfig{Pattern: locBookPat, AllowWildcardParent: true})

		plan, err := p.ValidateGet(GetRequest{
			Parent: "-",
			Names:  []string{"projects/p1/locations/us/books/b1", "projects/p2/locations/eu/books/b2"},
		})
		if err != nil || plan.Len() != 2 {
			t.Fatalf("literal wildcard parent failed: plan=%+v err=%v", plan, err)
		}

		plan, err = p.ValidateGet(GetRequest{
			Parent: "projects/p1/locations/-",
			Names:  []string{"projects/p1/locations/us/books/b1", "projects/p1/locations/eu/books/b2"},
		})
		if err != nil || plan.Len() != 2 {
			t.Fatalf("partial wildcard parent failed: plan=%+v err=%v", plan, err)
		}

		_, err = p.ValidateGet(GetRequest{
			Parent: "projects/p1/locations/-",
			Names:  []string{"projects/p2/locations/us/books/b1"},
		})
		assertStatusError(t, err, aipstatus.CodeInvalidArgument, ReasonParentMismatch, ErrParentMismatch, "names[0]")
	})

	t.Run("error_cases", func(t *testing.T) {
		tests := []struct {
			name       string
			policy     *Policy[testBook]
			req        GetRequest
			wantReason string
			wantCause  error
			wantField  string
		}{
			{
				name:       "empty_batch",
				policy:     MustNewPolicy[testBook](PolicyConfig{Pattern: bookPat}),
				req:        GetRequest{Parent: "publishers/acme"},
				wantReason: ReasonEmptyBatch,
				wantCause:  ErrEmptyBatch,
				wantField:  "names",
			},
			{
				name:       "batch_too_large",
				policy:     MustNewPolicy[testBook](PolicyConfig{Pattern: bookPat, MaxBatchSize: 1}),
				req:        GetRequest{Parent: "publishers/acme", Names: []string{"publishers/acme/books/b1", "publishers/acme/books/b2"}},
				wantReason: ReasonBatchTooLarge,
				wantCause:  ErrBatchTooLarge,
				wantField:  "names",
			},
			{
				name:       "missing_required_parent",
				policy:     MustNewPolicy[testBook](PolicyConfig{Pattern: bookPat}),
				req:        GetRequest{Names: []string{"publishers/acme/books/b1"}},
				wantReason: ReasonMissingParent,
				wantCause:  ErrMissingParent,
				wantField:  "parent",
			},
			{
				name:       "unexpected_parent_on_top_level",
				policy:     MustNewPolicy[testBook](PolicyConfig{Pattern: topPat}),
				req:        GetRequest{Parent: "org/1", Names: []string{"publishers/acme"}},
				wantReason: ReasonUnexpectedParent,
				wantCause:  ErrUnexpectedParent,
				wantField:  "parent",
			},
			{
				name:       "wildcard_parent_disallowed_dash",
				policy:     MustNewPolicy[testBook](PolicyConfig{Pattern: bookPat}),
				req:        GetRequest{Parent: "-", Names: []string{"publishers/acme/books/b1"}},
				wantReason: ReasonWildcardParentNotAllowed,
				wantCause:  ErrWildcardParentNotAllowed,
				wantField:  "parent",
			},
			{
				name:       "wildcard_parent_disallowed_pattern",
				policy:     MustNewPolicy[testBook](PolicyConfig{Pattern: bookPat}),
				req:        GetRequest{Parent: "publishers/-", Names: []string{"publishers/acme/books/b1"}},
				wantReason: ReasonWildcardParentNotAllowed,
				wantCause:  ErrWildcardParentNotAllowed,
				wantField:  "parent",
			},
			{
				name:       "parent_mismatch",
				policy:     MustNewPolicy[testBook](PolicyConfig{Pattern: bookPat}),
				req:        GetRequest{Parent: "publishers/acme", Names: []string{"publishers/other/books/b1"}},
				wantReason: ReasonParentMismatch,
				wantCause:  ErrParentMismatch,
				wantField:  "names[0]",
			},
			{
				name:       "missing_resource_name",
				policy:     MustNewPolicy[testBook](PolicyConfig{Pattern: bookPat}),
				req:        GetRequest{Parent: "publishers/acme", Names: []string{""}},
				wantReason: ReasonMissingResourceName,
				wantCause:  ErrMissingResourceName,
				wantField:  "names[0]",
			},
			{
				name:       "child_wildcard_rejected",
				policy:     MustNewPolicy[testBook](PolicyConfig{Pattern: bookPat, AllowWildcardParent: true}),
				req:        GetRequest{Parent: "publishers/-", Names: []string{"publishers/acme/books/-"}},
				wantReason: resourcename.ReasonWildcardNotAllowed,
				wantCause:  resourcename.ErrWildcardNotAllowed,
				wantField:  "names[0]",
			},
			{
				name:       "descriptor_parent_mismatch",
				policy:     MustNewPolicy[testBook](PolicyConfig{Descriptor: bookDesc}),
				req:        GetRequest{Parent: "publishers/acme", Names: []string{"publishers/other/books/b1"}},
				wantReason: ReasonParentMismatch,
				wantCause:  ErrParentMismatch,
				wantField:  "names[0]",
			},
			{
				name:       "patternless_parent_mismatch",
				policy:     nil,
				req:        GetRequest{Parent: "publishers/acme", Names: []string{"publishers/other/books/b1"}},
				wantReason: ReasonParentMismatch,
				wantCause:  ErrParentMismatch,
				wantField:  "names[0]",
			},
			{
				name:       "patternless_wildcard_disallowed",
				policy:     nil,
				req:        GetRequest{Parent: "publishers/-", Names: []string{"publishers/acme/books/b1"}},
				wantReason: ReasonWildcardParentNotAllowed,
				wantCause:  ErrWildcardParentNotAllowed,
				wantField:  "parent",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				_, err := tc.policy.ValidateGet(tc.req)
				assertStatusError(t, err, aipstatus.CodeInvalidArgument, tc.wantReason, tc.wantCause, tc.wantField)
			})
		}
	})

	t.Run("allow_empty_and_patternless_wildcard", func(t *testing.T) {
		p := MustNewPolicy[testBook](PolicyConfig{AllowEmpty: true, AllowWildcardParent: true})
		emptyPlan, err := p.ValidateGet(GetRequest{})
		if err != nil || emptyPlan.Len() != 0 || emptyPlan.Names() != nil || emptyPlan.UniqueNames() != nil {
			t.Fatalf("empty plan = (%+v, %v), want empty", emptyPlan, err)
		}

		plan, err := p.ValidateGet(GetRequest{
			Parent: "projects/p1/locations/-",
			Names:  []string{"projects/p1/locations/us/books/b1"},
		})
		if err != nil || plan.Len() != 1 || plan.Items[0].Parent != "projects/p1/locations/us" {
			t.Fatalf("patternless wildcard plan = (%+v, %v)", plan, err)
		}
	})

	t.Run("full_name_support", func(t *testing.T) {
		p := MustNewPolicy[testBook](PolicyConfig{Pattern: bookPat, AllowFullName: true, Service: "library.googleapis.com"})
		plan, err := p.ValidateGet(GetRequest{
			Parent: "//library.googleapis.com/publishers/acme",
			Names:  []string{"//library.googleapis.com/publishers/acme/books/b1"},
		})
		if err != nil || plan.Len() != 1 {
			t.Fatalf("full name plan = (%+v, %v)", plan, err)
		}
	})
}

func TestValidateGetRequests(t *testing.T) {
	bookPat := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	p := MustNewPolicy[testBook](PolicyConfig{Pattern: bookPat})

	mask := fields.MustParse("title,author")
	plan, err := p.ValidateGet(GetRequest{
		Parent:   "publishers/acme",
		ReadMask: mask,
		View:     fields.ViewBasic,
		Requests: []GetItem{
			{Name: "publishers/acme/books/b1"},
			{Name: "publishers/acme/books/b2", ReadMask: fields.MustParse("author,title"), View: fields.ViewBasic},
		},
	})
	if err != nil {
		t.Fatalf("ValidateGet(Requests) unexpected error: %v", err)
	}
	if plan.Len() != 2 {
		t.Fatalf("plan.Len() = %d, want 2", plan.Len())
	}
	for i, item := range plan.Items {
		if !item.ReadMask.Equal(mask) || item.View != fields.ViewBasic {
			t.Errorf("item[%d] = %+v, want mask=%v view=BASIC", i, item, mask)
		}
	}

	_, err = p.ValidateGet(GetRequest{
		Parent:   "publishers/acme",
		ReadMask: mask,
		Requests: []GetItem{
			{Name: "publishers/acme/books/b1", ReadMask: fields.MustParse("title")},
		},
	})
	assertStatusError(t, err, aipstatus.CodeInvalidArgument, ReasonHoistedFieldMismatch, ErrHoistedFieldMismatch, "requests[0].read_mask")

	_, err = p.ValidateGet(GetRequest{
		Parent: "publishers/acme",
		View:   fields.ViewFull,
		Requests: []GetItem{
			{Name: "publishers/acme/books/b1", View: fields.ViewBasic},
		},
	})
	assertStatusError(t, err, aipstatus.CodeInvalidArgument, ReasonHoistedFieldMismatch, ErrHoistedFieldMismatch, "requests[0].view")
}

func TestPolicyGet(t *testing.T) {
	bookPat := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	p := MustNewPolicy[testBook](PolicyConfig{Pattern: bookPat})
	nameOf := func(b testBook) string { return b.Name }
	ctx := context.Background()

	t.Run("preserves_order_and_duplicates", func(t *testing.T) {
		got, err := p.Get(ctx, GetRequest{
			Parent: "publishers/acme",
			Names:  []string{"publishers/acme/books/b2", "publishers/acme/books/b1", "publishers/acme/books/b2"},
		}, func(_ context.Context, plan GetPlan) ([]testBook, error) {
			if diff := cmp.Diff([]string{"publishers/acme/books/b2", "publishers/acme/books/b1"}, plan.UniqueNames()); diff != "" {
				t.Errorf("UniqueNames mismatch (-want +got):\n%s", diff)
			}
			return []testBook{
				{Name: "publishers/acme/books/b1", Title: "One"},
				{Name: "publishers/acme/books/b2", Title: "Two"},
			}, nil
		}, nameOf)
		if err != nil {
			t.Fatalf("Get() unexpected error: %v", err)
		}
		want := []testBook{
			{Name: "publishers/acme/books/b2", Title: "Two"},
			{Name: "publishers/acme/books/b1", Title: "One"},
			{Name: "publishers/acme/books/b2", Title: "Two"},
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Fatalf("Get() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("in_order_fast_path", func(t *testing.T) {
		got, err := p.Get(ctx, GetRequest{
			Parent: "publishers/acme",
			Names:  []string{"publishers/acme/books/b1", "publishers/acme/books/b2"},
		}, func(_ context.Context, _ GetPlan) ([]testBook, error) {
			return []testBook{
				{Name: "publishers/acme/books/b1", Title: "One"},
				{Name: "publishers/acme/books/b2", Title: "Two"},
			}, nil
		}, nameOf)
		if err != nil {
			t.Fatalf("Get() unexpected error: %v", err)
		}
		if len(got) != 2 || got[0].Title != "One" || got[1].Title != "Two" {
			t.Fatalf("unexpected got: %+v", got)
		}
	})

	t.Run("atomic_not_found", func(t *testing.T) {
		_, err := p.Get(ctx, GetRequest{
			Parent: "publishers/acme",
			Names:  []string{"publishers/acme/books/b1", "publishers/acme/books/missing"},
		}, func(_ context.Context, _ GetPlan) ([]testBook, error) {
			return []testBook{{Name: "publishers/acme/books/b1", Title: "One"}}, nil
		}, nameOf)
		assertStatusError(t, err, aipstatus.CodeNotFound, ReasonResourceNotFound, ErrResourceNotFound, "")
	})

	t.Run("nil_context", func(t *testing.T) {
		var nilCtx context.Context
		if _, err := p.Get(nilCtx, GetRequest{}, func(context.Context, GetPlan) ([]testBook, error) { return nil, nil }, nameOf); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("nil ctx err = %v, want ErrInvalidOption", err)
		}
	})

	t.Run("nested_requests_and_arg_checks", func(t *testing.T) {
		got, err := p.Get(ctx, GetRequest{
			Parent: "publishers/acme",
			Requests: []GetItem{
				{Name: "publishers/acme/books/b1"},
			},
		}, func(_ context.Context, _ GetPlan) ([]testBook, error) {
			return []testBook{{Name: "publishers/acme/books/b1", Title: "One"}}, nil
		}, nameOf)
		if err != nil || len(got) != 1 || got[0].Title != "One" {
			t.Fatalf("Get(Requests) = (%+v, %v)", got, err)
		}

		if _, err := p.Get(ctx, GetRequest{}, nil, nameOf); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("nil fetch err = %v, want ErrInvalidOption", err)
		}
		if _, err := p.Get(ctx, GetRequest{}, func(context.Context, GetPlan) ([]testBook, error) { return nil, nil }, nil); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("nil nameOf err = %v, want ErrInvalidOption", err)
		}

		cancelledCtx, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := p.Get(cancelledCtx, GetRequest{}, func(context.Context, GetPlan) ([]testBook, error) { return nil, nil }, nameOf); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled ctx err = %v, want context.Canceled", err)
		}

		emptyPolicy := MustNewPolicy[testBook](PolicyConfig{Pattern: bookPat, AllowEmpty: true, ParentOptional: true})
		called := false
		res, err := emptyPolicy.Get(ctx, GetRequest{}, func(context.Context, GetPlan) ([]testBook, error) {
			called = true
			return nil, nil
		}, nameOf)
		if err != nil || len(res) != 0 || called {
			t.Fatalf("allow empty got (%v, %v, called=%v)", res, err, called)
		}
	})
}

func BenchmarkValidateGet(b *testing.B) {
	bookPat := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	p := MustNewPolicy[testBook](PolicyConfig{Pattern: bookPat})
	names := make([]string, 100)
	for i := range names {
		names[i] = fmt.Sprintf("publishers/acme/books/book-%d", i)
	}
	req := GetRequest{
		Parent: "publishers/acme",
		Names:  names,
	}

	b.ReportAllocs()
	for b.Loop() {
		if _, err := p.ValidateGet(req); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPolicyGet_InOrder(b *testing.B) {
	bookPat := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	p := MustNewPolicy[testBook](PolicyConfig{Pattern: bookPat})
	names := make([]string, 100)
	rows := make([]testBook, 100)
	for i := range names {
		n := fmt.Sprintf("publishers/acme/books/book-%d", i)
		names[i] = n
		rows[i] = testBook{Name: n}
	}
	req := GetRequest{Parent: "publishers/acme", Names: names}
	fetch := func(_ context.Context, _ GetPlan) ([]testBook, error) { return rows, nil }
	nameOf := func(v testBook) string { return v.Name }
	ctx := context.Background()

	b.ReportAllocs()
	for b.Loop() {
		if _, err := p.Get(ctx, req, fetch, nameOf); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPolicyGet_OutOfOrder(b *testing.B) {
	bookPat := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	p := MustNewPolicy[testBook](PolicyConfig{Pattern: bookPat})
	names := make([]string, 100)
	rows := make([]testBook, 100)
	for i := range names {
		n := fmt.Sprintf("publishers/acme/books/book-%d", i)
		names[i] = n
		rows[len(rows)-1-i] = testBook{Name: n}
	}
	req := GetRequest{Parent: "publishers/acme", Names: names}
	fetch := func(_ context.Context, _ GetPlan) ([]testBook, error) { return rows, nil }
	nameOf := func(v testBook) string { return v.Name }
	ctx := context.Background()

	b.ReportAllocs()
	for b.Loop() {
		if _, err := p.Get(ctx, req, fetch, nameOf); err != nil {
			b.Fatal(err)
		}
	}
}
