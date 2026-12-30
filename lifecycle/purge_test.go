package lifecycle

import (
	"context"
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/filtering"
	"github.com/AndreiCocan/golang-aip/resourcename"
)

func testPurgeSchema() *filtering.Schema {
	return filtering.MustNewSchema([]filtering.FieldSpec{
		{Name: "state", Type: filtering.EnumType("ACTIVE", "ARCHIVED")},
		{Name: "age_days", Type: filtering.Int64Type()},
	})
}

func TestPlanPurge(t *testing.T) {
	schema := testPurgeSchema()
	parentPat := resourcename.MustCompile("publishers/{publisher}")

	tests := []struct {
		name         string
		req          PurgeRequest
		schema       *filtering.Schema
		opts         []PurgeOptions
		wantWildcard bool
		wantForce    bool
		wantMaxSamp  int
		wantParentID string
		wantStatus   *statusExpectation
		wantPlainErr error
	}{
		{
			name:        "valid_filter_dry_run",
			req:         PurgeRequest{Parent: "publishers/1", Filter: `state = ARCHIVED AND age_days >= 30`},
			schema:      schema,
			wantMaxSamp: DefaultMaxPurgeSample,
		},
		{
			name:         "valid_filter_with_parent_pattern_and_force",
			req:          PurgeRequest{Parent: "publishers/42", Filter: `state = ARCHIVED`, Force: true},
			schema:       schema,
			opts:         []PurgeOptions{{ParentPattern: parentPat, MaxSampleSize: 25}},
			wantForce:    true,
			wantMaxSamp:  25,
			wantParentID: "42",
		},
		{
			name:         "full_name_parent_with_pattern",
			req:          PurgeRequest{Parent: "//library.example.com/publishers/42", Filter: `state = ARCHIVED`},
			schema:       schema,
			opts:         []PurgeOptions{{ParentPattern: parentPat}},
			wantMaxSamp:  DefaultMaxPurgeSample,
			wantParentID: "42",
		},
		{
			name:         "wildcard_parent_allowed_with_option",
			req:          PurgeRequest{Parent: "publishers/-", Filter: `state = ARCHIVED`},
			schema:       schema,
			opts:         []PurgeOptions{{ParentPattern: parentPat, AllowWildcardParent: true}},
			wantMaxSamp:  DefaultMaxPurgeSample,
			wantParentID: "-",
		},
		{
			name:   "wildcard_parent_rejected_without_option",
			req:    PurgeRequest{Parent: "publishers/-", Filter: `state = ARCHIVED`},
			schema: schema,
			opts:   []PurgeOptions{{ParentPattern: parentPat}},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: resourcename.ReasonWildcardNotAllowed,
				cause:  resourcename.ErrWildcardNotAllowed,
			},
		},
		{
			name:   "wildcard_parent_without_pattern_rejected_by_default",
			req:    PurgeRequest{Parent: "publishers/-", Filter: `state = ARCHIVED`},
			schema: schema,
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: resourcename.ReasonWildcardNotAllowed,
				cause:  resourcename.ErrWildcardNotAllowed,
			},
		},
		{
			name:        "wildcard_parent_without_pattern_allowed_with_option",
			req:         PurgeRequest{Parent: "publishers/-", Filter: `state = ARCHIVED`},
			schema:      schema,
			opts:        []PurgeOptions{{AllowWildcardParent: true}},
			wantMaxSamp: DefaultMaxPurgeSample,
		},
		{
			name:        "top_level_empty_parent_allowed_without_pattern",
			req:         PurgeRequest{Filter: `state = ARCHIVED`},
			schema:      schema,
			wantMaxSamp: DefaultMaxPurgeSample,
		},
		{
			name:   "empty_parent_rejected_with_pattern",
			req:    PurgeRequest{Filter: `state = ARCHIVED`},
			schema: schema,
			opts:   []PurgeOptions{{ParentPattern: parentPat}},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: resourcename.ReasonNameEmpty,
				cause:  resourcename.ErrNameEmpty,
			},
		},
		{
			name:   "empty_filter_unconditionally_rejected_even_with_allow_purge_all",
			req:    PurgeRequest{Parent: "publishers/1", Filter: "   \t "},
			schema: schema,
			opts:   []PurgeOptions{{AllowPurgeAll: true, Field: "filter", ErrorDomain: "library.example.com"}},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonPurgeFilterEmpty,
				cause:  ErrPurgeFilterEmpty,
				domain: "library.example.com",
				field:  "filter",
			},
		},
		{
			name:   "wildcard_filter_rejected_by_default",
			req:    PurgeRequest{Parent: "publishers/1", Filter: "*"},
			schema: schema,
			opts:   []PurgeOptions{{Field: "filter"}},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonPurgeAllNotAllowed,
				cause:  ErrPurgeAllNotAllowed,
				field:  "filter",
			},
		},
		{
			name:         "wildcard_filter_allowed_with_option",
			req:          PurgeRequest{Parent: "publishers/1", Filter: " * ", Force: true},
			schema:       schema,
			opts:         []PurgeOptions{{AllowPurgeAll: true}},
			wantWildcard: true,
			wantForce:    true,
			wantMaxSamp:  DefaultMaxPurgeSample,
		},
		{
			name:   "unknown_filter_field_fails_compile",
			req:    PurgeRequest{Parent: "publishers/1", Filter: `unknown_field = 1`},
			schema: schema,
			opts:   []PurgeOptions{{Field: "filter"}},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: filtering.ReasonUnknownField,
				cause:  filtering.ErrUnknownField,
				field:  "filter",
			},
		},
		{
			name:   "filter_options_forwarded",
			req:    PurgeRequest{Parent: "publishers/1", Filter: `state = ARCHIVED AND age_days > 1`},
			schema: schema,
			opts:   []PurgeOptions{{FilterOptions: filtering.ParseOptions{MaxClauses: 1}}},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: filtering.ReasonTooManyClauses,
				cause:  filtering.ErrTooManyClauses,
			},
		},
		{
			name:         "nil_schema_rejected",
			req:          PurgeRequest{Filter: `state = ARCHIVED`},
			schema:       nil,
			wantPlainErr: filtering.ErrInvalidSchema,
		},
		{
			name:         "multiple_options_rejected",
			req:          PurgeRequest{Filter: `state = ARCHIVED`},
			schema:       schema,
			opts:         []PurgeOptions{{}, {}},
			wantPlainErr: ErrInvalidOption,
		},
		{
			name:         "negative_max_sample_size_rejected",
			req:          PurgeRequest{Filter: `state = ARCHIVED`},
			schema:       schema,
			opts:         []PurgeOptions{{MaxSampleSize: -1}},
			wantPlainErr: ErrInvalidOption,
		},
		{
			name:         "invalid_field_option",
			req:          PurgeRequest{Filter: `state = ARCHIVED`},
			schema:       schema,
			opts:         []PurgeOptions{{Field: "  "}},
			wantPlainErr: ErrInvalidOption,
		},
		{
			name:         "invalid_domain_option",
			req:          PurgeRequest{Filter: `state = ARCHIVED`},
			schema:       schema,
			opts:         []PurgeOptions{{ErrorDomain: "bad domain"}},
			wantPlainErr: ErrInvalidOption,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := PlanPurge(tc.req, tc.schema, tc.opts...)
			if tc.wantPlainErr != nil {
				if !errors.Is(err, tc.wantPlainErr) {
					t.Fatalf("PlanPurge() err = %v, want %v", err, tc.wantPlainErr)
				}
				return
			}
			if tc.wantStatus != nil {
				assertStatusError(t, err, *tc.wantStatus)
				return
			}
			if err != nil {
				t.Fatalf("PlanPurge() unexpected error: %v", err)
			}
			if plan.Parent() != tc.req.Parent {
				t.Errorf("Parent() = %q, want %q", plan.Parent(), tc.req.Parent)
			}
			if plan.IsWildcardAll() != tc.wantWildcard {
				t.Errorf("IsWildcardAll() = %v, want %v", plan.IsWildcardAll(), tc.wantWildcard)
			}
			if tc.wantWildcard {
				if plan.Filter() != nil {
					t.Errorf("Filter() = %v, want nil for wildcard plan", plan.Filter())
				}
			} else if plan.Filter() == nil {
				t.Errorf("Filter() = nil, want compiled program")
			}
			if plan.Force() != tc.wantForce {
				t.Errorf("Force() = %v, want %v", plan.Force(), tc.wantForce)
			}
			if plan.IsDryRun() != !tc.wantForce {
				t.Errorf("IsDryRun() = %v, want %v", plan.IsDryRun(), !tc.wantForce)
			}
			if plan.MaxSampleSize() != tc.wantMaxSamp {
				t.Errorf("MaxSampleSize() = %d, want %d", plan.MaxSampleSize(), tc.wantMaxSamp)
			}
			if tc.wantParentID != "" {
				gotID, ok := plan.ParentName().Get("publisher")
				if !ok || gotID != tc.wantParentID {
					t.Errorf("ParentName().Get(publisher) = (%q, %v), want (%q, true)", gotID, ok, tc.wantParentID)
				}
			}
		})
	}
}

func TestPurgePlanBuildResult(t *testing.T) {
	schema := testPurgeSchema()
	dryPlan, err := PlanPurge(PurgeRequest{Filter: `state = ARCHIVED`, Force: false}, schema, PurgeOptions{MaxSampleSize: 2})
	if err != nil {
		t.Fatalf("PlanPurge() unexpected error: %v", err)
	}
	forcePlan, err := PlanPurge(PurgeRequest{Filter: `state = ARCHIVED`, Force: true}, schema, PurgeOptions{MaxSampleSize: 2})
	if err != nil {
		t.Fatalf("PlanPurge() unexpected error: %v", err)
	}

	t.Run("negative_count_rejected", func(t *testing.T) {
		if _, err := dryPlan.BuildResult(-1, nil); !errors.Is(err, ErrInvalidPurgeResult) {
			t.Fatalf("BuildResult(-1) err = %v, want %v", err, ErrInvalidPurgeResult)
		}
	})

	t.Run("dry_run_caps_and_clones_sample", func(t *testing.T) {
		input := []string{"books/1", "books/2", "books/3"}
		res, err := dryPlan.BuildResult(3, input)
		if err != nil {
			t.Fatalf("BuildResult() unexpected error: %v", err)
		}
		input[0] = "mutated"
		want := PurgeResult{PurgeCount: 3, PurgeSample: []string{"books/1", "books/2"}}
		if diff := cmp.Diff(want, res); diff != "" {
			t.Errorf("BuildResult() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("dry_run_empty_sample_leaves_nil", func(t *testing.T) {
		res, err := dryPlan.BuildResult(0, nil)
		if err != nil {
			t.Fatalf("BuildResult() unexpected error: %v", err)
		}
		if res.PurgeCount != 0 || res.PurgeSample != nil {
			t.Errorf("BuildResult(0, nil) = %+v, want {0 nil}", res)
		}
	})

	t.Run("force_plan_always_clears_sample", func(t *testing.T) {
		res, err := forcePlan.BuildResult(5, []string{"books/1", "books/2"})
		if err != nil {
			t.Fatalf("BuildResult() unexpected error: %v", err)
		}
		want := PurgeResult{PurgeCount: 5, PurgeSample: nil}
		if diff := cmp.Diff(want, res); diff != "" {
			t.Errorf("BuildResult() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("zero_plan_defaults_max_sample_size", func(t *testing.T) {
		var zeroPlan PurgePlan
		sample := make([]string, DefaultMaxPurgeSample+5)
		res, err := zeroPlan.BuildResult(int32(len(sample)), sample)
		if err != nil {
			t.Fatalf("BuildResult() unexpected error: %v", err)
		}
		if len(res.PurgeSample) != DefaultMaxPurgeSample {
			t.Errorf("len(PurgeSample) = %d, want %d", len(res.PurgeSample), DefaultMaxPurgeSample)
		}
	})
}

func TestExecutePurge(t *testing.T) {
	schema := testPurgeSchema()
	dryPlan, err := PlanPurge(PurgeRequest{Filter: `state = ARCHIVED`, Force: false}, schema, PurgeOptions{MaxSampleSize: 2})
	if err != nil {
		t.Fatalf("PlanPurge() unexpected error: %v", err)
	}
	forcePlan, err := PlanPurge(PurgeRequest{Filter: `state = ARCHIVED`, Force: true}, schema, PurgeOptions{MaxSampleSize: 2})
	if err != nil {
		t.Fatalf("PlanPurge() unexpected error: %v", err)
	}

	t.Run("dry_run_calls_preview_never_execute", func(t *testing.T) {
		var previewCalled, executeCalled bool
		res, err := ExecutePurge(
			t.Context(),
			dryPlan,
			func(_ context.Context, _ PurgePlan) (int32, []string, error) {
				previewCalled = true
				return 3, []string{"books/1", "books/2", "books/3"}, nil
			},
			func(_ context.Context, _ PurgePlan) (int32, error) {
				executeCalled = true
				return 0, nil
			},
		)
		if err != nil {
			t.Fatalf("ExecutePurge() unexpected error: %v", err)
		}
		if !previewCalled {
			t.Errorf("preview was not called")
		}
		if executeCalled {
			t.Errorf("execute was called on dry-run plan")
		}
		want := PurgeResult{PurgeCount: 3, PurgeSample: []string{"books/1", "books/2"}}
		if diff := cmp.Diff(want, res); diff != "" {
			t.Errorf("ExecutePurge() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("force_calls_execute_never_preview_and_clears_sample", func(t *testing.T) {
		var previewCalled, executeCalled bool
		res, err := ExecutePurge(
			t.Context(),
			forcePlan,
			func(_ context.Context, _ PurgePlan) (int32, []string, error) {
				previewCalled = true
				return 3, []string{"books/1"}, nil
			},
			func(_ context.Context, _ PurgePlan) (int32, error) {
				executeCalled = true
				return 42, nil
			},
		)
		if err != nil {
			t.Fatalf("ExecutePurge() unexpected error: %v", err)
		}
		if previewCalled {
			t.Errorf("preview was called on force plan")
		}
		if !executeCalled {
			t.Errorf("execute was not called")
		}
		want := PurgeResult{PurgeCount: 42, PurgeSample: nil}
		if diff := cmp.Diff(want, res); diff != "" {
			t.Errorf("ExecutePurge() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("callback_errors_propagated", func(t *testing.T) {
		wantErr := errors.New("backend failure")
		_, err := ExecutePurge(
			t.Context(),
			dryPlan,
			func(_ context.Context, _ PurgePlan) (int32, []string, error) {
				return 0, nil, wantErr
			},
			func(_ context.Context, _ PurgePlan) (int32, error) {
				return 0, nil
			},
		)
		if !errors.Is(err, wantErr) {
			t.Fatalf("dry-run err = %v, want %v", err, wantErr)
		}

		_, err = ExecutePurge(
			t.Context(),
			forcePlan,
			func(_ context.Context, _ PurgePlan) (int32, []string, error) {
				return 0, nil, nil
			},
			func(_ context.Context, _ PurgePlan) (int32, error) {
				return 0, wantErr
			},
		)
		if !errors.Is(err, wantErr) {
			t.Fatalf("force err = %v, want %v", err, wantErr)
		}
	})

	t.Run("cancelled_context_aborts_before_callbacks", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		var called bool
		_, err := ExecutePurge(
			ctx,
			forcePlan,
			func(_ context.Context, _ PurgePlan) (int32, []string, error) {
				called = true
				return 0, nil, nil
			},
			func(_ context.Context, _ PurgePlan) (int32, error) {
				called = true
				return 0, nil
			},
		)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("ExecutePurge(canceled) err = %v, want %v", err, context.Canceled)
		}
		if called {
			t.Errorf("callback was invoked despite canceled context")
		}
	})

	t.Run("invalid_arguments_return_invalid_option", func(t *testing.T) {
		noopPreview := func(_ context.Context, _ PurgePlan) (int32, []string, error) { return 0, nil, nil }
		noopExec := func(_ context.Context, _ PurgePlan) (int32, error) { return 0, nil }

		var nilCtx context.Context
		if _, err := ExecutePurge(nilCtx, dryPlan, noopPreview, noopExec); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("nil ctx err = %v, want %v", err, ErrInvalidOption)
		}
		if _, err := ExecutePurge(t.Context(), PurgePlan{}, noopPreview, noopExec); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("zero plan err = %v, want %v", err, ErrInvalidOption)
		}
		if _, err := ExecutePurge(t.Context(), dryPlan, nil, noopExec); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("nil preview err = %v, want %v", err, ErrInvalidOption)
		}
		if _, err := ExecutePurge(t.Context(), dryPlan, noopPreview, nil); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("nil execute err = %v, want %v", err, ErrInvalidOption)
		}
	})
}

func BenchmarkPlanPurge(b *testing.B) {
	schema := testPurgeSchema()
	parentPat := resourcename.MustCompile("publishers/{publisher}")
	req := PurgeRequest{
		Parent: "publishers/123",
		Filter: `state = ARCHIVED AND age_days >= 30`,
		Force:  false,
	}

	b.ReportAllocs()
	for b.Loop() {
		plan, err := PlanPurge(req, schema, PurgeOptions{ParentPattern: parentPat})
		if err != nil || !plan.IsDryRun() {
			b.Fatalf("unexpected result: plan=%+v err=%v", plan, err)
		}
	}
}
