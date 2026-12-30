package lifecycle

import (
	"errors"
	"testing"
	"time"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/etag"
	"github.com/AndreiCocan/golang-aip/values"
)

func TestSoftDeleteState(t *testing.T) {
	t0 := time.Date(2025, 3, 1, 12, 0, 0, 0, time.UTC)
	t1 := t0.Add(24 * time.Hour)

	t.Run("is_deleted_and_is_purge_due", func(t *testing.T) {
		var zero SoftDeleteState
		if zero.IsDeleted() {
			t.Errorf("zero.IsDeleted() = true, want false")
		}
		if zero.IsPurgeDue(t0) {
			t.Errorf("zero.IsPurgeDue(t0) = true, want false")
		}

		noPurge := SoftDeleteState{DeleteTime: t0}
		if !noPurge.IsDeleted() {
			t.Errorf("noPurge.IsDeleted() = false, want true")
		}
		if noPurge.IsPurgeDue(t1) {
			t.Errorf("noPurge.IsPurgeDue(t1) = true, want false")
		}

		withPurge := SoftDeleteState{DeleteTime: t0, PurgeTime: t1}
		if withPurge.IsPurgeDue(t1.Add(-time.Nanosecond)) {
			t.Errorf("IsPurgeDue(before) = true, want false")
		}
		if !withPurge.IsPurgeDue(t1) {
			t.Errorf("IsPurgeDue(equal) = false, want true")
		}
		if !withPurge.IsPurgeDue(t1.Add(time.Second)) {
			t.Errorf("IsPurgeDue(after) = false, want true")
		}
	})

	t.Run("clear_soft_delete", func(t *testing.T) {
		cleared := ClearSoftDelete()
		if cleared.IsDeleted() || !cleared.PurgeTime.IsZero() {
			t.Errorf("ClearSoftDelete() = %+v, want zero state", cleared)
		}
	})

	t.Run("validate", func(t *testing.T) {
		tests := []struct {
			name    string
			state   SoftDeleteState
			wantErr bool
		}{
			{name: "zero_live_state", state: SoftDeleteState{}},
			{name: "deleted_without_purge", state: SoftDeleteState{DeleteTime: t0}},
			{name: "deleted_with_purge_after", state: SoftDeleteState{DeleteTime: t0, PurgeTime: t1}},
			{name: "deleted_with_purge_equal", state: SoftDeleteState{DeleteTime: t0, PurgeTime: t0}},
			{name: "purge_without_delete", state: SoftDeleteState{PurgeTime: t1}, wantErr: true},
			{name: "purge_before_delete", state: SoftDeleteState{DeleteTime: t1, PurgeTime: t0}, wantErr: true},
			{name: "delete_year_out_of_range", state: SoftDeleteState{DeleteTime: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)}, wantErr: true},
			{name: "purge_year_out_of_range", state: SoftDeleteState{DeleteTime: t0, PurgeTime: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)}, wantErr: true},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				err := tc.state.Validate()
				if tc.wantErr {
					assertStatusError(t, err, statusExpectation{
						code:   aipstatus.CodeInvalidArgument,
						reason: ReasonInvalidSoftDeleteState,
						cause:  ErrInvalidSoftDeleteState,
					})
					return
				}
				if err != nil {
					t.Fatalf("Validate() unexpected error: %v", err)
				}
			})
		}
	})
}

func TestComputeSoftDelete(t *testing.T) {
	loc := time.FixedZone("UTC+2", 2*3600)
	nowLocal := time.Date(2025, 6, 15, 14, 0, 0, 0, loc)
	nowUTC := time.Date(2025, 6, 15, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name       string
		now        time.Time
		opts       []SoftDeleteComputeOptions
		wantState  SoftDeleteState
		wantStatus *statusExpectation
		wantOptErr bool
	}{
		{
			name: "default_30_day_grace_period_normalized_utc",
			now:  nowLocal,
			wantState: SoftDeleteState{
				DeleteTime: nowUTC,
				PurgeTime:  nowUTC.Add(DefaultPurgeGracePeriod),
			},
		},
		{
			name: "custom_grace_period",
			now:  nowUTC,
			opts: []SoftDeleteComputeOptions{{GracePeriod: 7 * 24 * time.Hour}},
			wantState: SoftDeleteState{
				DeleteTime: nowUTC,
				PurgeTime:  nowUTC.Add(7 * 24 * time.Hour),
			},
		},
		{
			name: "explicit_purge_time_normalized",
			now:  nowUTC,
			opts: []SoftDeleteComputeOptions{{PurgeTime: nowLocal.Add(48 * time.Hour)}},
			wantState: SoftDeleteState{
				DeleteTime: nowUTC,
				PurgeTime:  nowUTC.Add(48 * time.Hour),
			},
		},
		{
			name: "explicit_purge_time_equal_to_now",
			now:  nowUTC,
			opts: []SoftDeleteComputeOptions{{PurgeTime: nowUTC}},
			wantState: SoftDeleteState{
				DeleteTime: nowUTC,
				PurgeTime:  nowUTC,
			},
		},
		{
			name: "disable_auto_purge",
			now:  nowUTC,
			opts: []SoftDeleteComputeOptions{{DisableAutoPurge: true}},
			wantState: SoftDeleteState{
				DeleteTime: nowUTC,
			},
		},
		{
			name: "zero_now_fails",
			now:  time.Time{},
			opts: []SoftDeleteComputeOptions{{Field: "delete_time", ErrorDomain: "example.com/books"}},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: values.ReasonInvalidTimestamp,
				cause:  values.ErrInvalidTimestamp,
				domain: "example.com/books",
				field:  "delete_time",
			},
		},
		{
			name: "explicit_purge_before_now_fails",
			now:  nowUTC,
			opts: []SoftDeleteComputeOptions{{PurgeTime: nowUTC.Add(-time.Second), Field: "purge_time"}},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonPastPurgeTime,
				cause:  ErrPastPurgeTime,
				field:  "purge_time",
			},
		},
		{
			name: "explicit_purge_invalid_year_fails",
			now:  nowUTC,
			opts: []SoftDeleteComputeOptions{{PurgeTime: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)}},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: values.ReasonInvalidTimestamp,
				cause:  values.ErrInvalidTimestamp,
			},
		},
		{
			name: "computed_purge_exceeds_year_9999",
			now:  time.Date(9999, 12, 20, 0, 0, 0, 0, time.UTC),
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidSoftDeleteState,
				cause:  ErrInvalidSoftDeleteState,
			},
		},
		{
			name:       "multiple_options_rejected",
			now:        nowUTC,
			opts:       []SoftDeleteComputeOptions{{}, {}},
			wantOptErr: true,
		},
		{
			name:       "negative_grace_period",
			now:        nowUTC,
			opts:       []SoftDeleteComputeOptions{{GracePeriod: -time.Second}},
			wantOptErr: true,
		},
		{
			name:       "mutually_exclusive_grace_and_purge_time",
			now:        nowUTC,
			opts:       []SoftDeleteComputeOptions{{GracePeriod: time.Hour, PurgeTime: nowUTC.Add(time.Hour)}},
			wantOptErr: true,
		},
		{
			name:       "mutually_exclusive_grace_and_disable_auto_purge",
			now:        nowUTC,
			opts:       []SoftDeleteComputeOptions{{GracePeriod: time.Hour, DisableAutoPurge: true}},
			wantOptErr: true,
		},
		{
			name:       "mutually_exclusive_purge_time_and_disable_auto_purge",
			now:        nowUTC,
			opts:       []SoftDeleteComputeOptions{{PurgeTime: nowUTC.Add(time.Hour), DisableAutoPurge: true}},
			wantOptErr: true,
		},
		{
			name:       "invalid_field_option",
			now:        nowUTC,
			opts:       []SoftDeleteComputeOptions{{Field: "  "}},
			wantOptErr: true,
		},
		{
			name:       "invalid_domain_option",
			now:        nowUTC,
			opts:       []SoftDeleteComputeOptions{{ErrorDomain: "bad domain"}},
			wantOptErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ComputeSoftDelete(tc.now, tc.opts...)
			if tc.wantOptErr {
				if !errors.Is(err, ErrInvalidOption) {
					t.Fatalf("ComputeSoftDelete() err = %v, want %v", err, ErrInvalidOption)
				}
				return
			}
			if tc.wantStatus != nil {
				assertStatusError(t, err, *tc.wantStatus)
				return
			}
			if err != nil {
				t.Fatalf("ComputeSoftDelete() unexpected error: %v", err)
			}
			if !got.DeleteTime.Equal(tc.wantState.DeleteTime) || got.DeleteTime.Location() != time.UTC {
				t.Errorf("DeleteTime = %v (%v), want %v (UTC)", got.DeleteTime, got.DeleteTime.Location(), tc.wantState.DeleteTime)
			}
			if tc.wantState.PurgeTime.IsZero() {
				if !got.PurgeTime.IsZero() {
					t.Errorf("PurgeTime = %v, want zero", got.PurgeTime)
				}
			} else if !got.PurgeTime.Equal(tc.wantState.PurgeTime) || got.PurgeTime.Location() != time.UTC {
				t.Errorf("PurgeTime = %v (%v), want %v (UTC)", got.PurgeTime, got.PurgeTime.Location(), tc.wantState.PurgeTime)
			}
			if err := got.Validate(); err != nil {
				t.Errorf("computed state failed Validate(): %v", err)
			}
		})
	}
}

func TestSoftDeleteAction(t *testing.T) {
	tests := []struct {
		action    SoftDeleteAction
		wantValid bool
		wantStr   string
	}{
		{action: SoftDeleteActionUnspecified, wantValid: false, wantStr: "UNSPECIFIED"},
		{action: SoftDeleteActionSoftDelete, wantValid: true, wantStr: "SOFT_DELETE"},
		{action: SoftDeleteActionNoOp, wantValid: true, wantStr: "NO_OP"},
		{action: SoftDeleteActionCascade, wantValid: true, wantStr: "CASCADE"},
		{action: SoftDeleteAction(77), wantValid: false, wantStr: "SOFT_DELETE_ACTION(77)"},
	}

	for _, tc := range tests {
		t.Run(tc.wantStr, func(t *testing.T) {
			if got := tc.action.Valid(); got != tc.wantValid {
				t.Errorf("Valid() = %v, want %v", got, tc.wantValid)
			}
			if got := tc.action.String(); got != tc.wantStr {
				t.Errorf("String() = %q, want %q", got, tc.wantStr)
			}
		})
	}
}

func TestCheckSoftDelete(t *testing.T) {
	etagV1 := etag.MustNewStrong("v1")
	weakV1 := etag.MustNewWeak("v1")
	deletedState := SoftDeleteState{
		DeleteTime: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
		PurgeTime:  time.Date(2025, 1, 31, 0, 0, 0, 0, time.UTC),
	}

	tests := []struct {
		name       string
		req        DeleteRequest
		target     SoftDeleteTarget
		opts       []SoftDeleteOptions
		wantAction SoftDeleteAction
		wantETag   etag.ETag
		wantStatus *statusExpectation
		wantOptErr bool
	}{
		{
			name:       "live_resource_soft_delete",
			req:        DeleteRequest{ETag: etagV1.String()},
			target:     SoftDeleteTarget{ResourceName: "books/1", Exists: true, ETag: etagV1},
			opts:       []SoftDeleteOptions{{RequireETag: true}},
			wantAction: SoftDeleteActionSoftDelete,
			wantETag:   etagV1,
		},
		{
			name:   "missing_returns_not_found",
			req:    DeleteRequest{},
			target: SoftDeleteTarget{ResourceName: "books/1", Exists: false},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeNotFound,
				reason: ReasonResourceNotFound,
				cause:  ErrResourceNotFound,
			},
		},
		{
			name:       "missing_allow_missing_noop_ignores_etag",
			req:        DeleteRequest{AllowMissing: true, ETag: "bad"},
			target:     SoftDeleteTarget{ResourceName: "books/1", Exists: false},
			opts:       []SoftDeleteOptions{{RequireETag: true}},
			wantAction: SoftDeleteActionNoOp,
		},
		{
			name:   "already_deleted_default_returns_not_found",
			req:    DeleteRequest{},
			target: SoftDeleteTarget{ResourceName: "books/1", Exists: true, SoftDelete: deletedState},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeNotFound,
				reason: ReasonResourceNotFound,
				cause:  ErrResourceNotFound,
			},
		},
		{
			name:       "already_deleted_with_allow_missing_noop",
			req:        DeleteRequest{AllowMissing: true},
			target:     SoftDeleteTarget{ResourceName: "books/1", Exists: true, SoftDelete: deletedState},
			wantAction: SoftDeleteActionNoOp,
		},
		{
			name:       "already_deleted_with_allow_already_deleted_noop",
			req:        DeleteRequest{},
			target:     SoftDeleteTarget{ResourceName: "books/1", Exists: true, SoftDelete: deletedState},
			opts:       []SoftDeleteOptions{{AllowAlreadyDeletedNoOp: true}},
			wantAction: SoftDeleteActionNoOp,
		},
		{
			name:   "etag_mismatch_aborted",
			req:    DeleteRequest{ETag: `"stale"`},
			target: SoftDeleteTarget{ResourceName: "books/1", Exists: true, ETag: etagV1},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeAborted,
				reason: etag.ReasonETagMismatch,
				cause:  etag.ErrETagMismatch,
			},
		},
		{
			name:       "weak_etag_accepted_with_option",
			req:        DeleteRequest{ETag: weakV1.String()},
			target:     SoftDeleteTarget{ResourceName: "books/1", Exists: true, ETag: etagV1},
			opts:       []SoftDeleteOptions{{WeakETag: true}},
			wantAction: SoftDeleteActionSoftDelete,
			wantETag:   weakV1,
		},
		{
			name:   "has_children_without_force_fails",
			req:    DeleteRequest{},
			target: SoftDeleteTarget{ResourceName: "publishers/1", Exists: true, HasChildren: true},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeFailedPrecondition,
				reason: ReasonHasChildResources,
				cause:  ErrHasChildResources,
			},
		},
		{
			name:       "has_children_with_force_cascades",
			req:        DeleteRequest{Force: true, ETag: etagV1.String()},
			target:     SoftDeleteTarget{ResourceName: "publishers/1", Exists: true, HasChildren: true, ETag: etagV1},
			wantAction: SoftDeleteActionCascade,
			wantETag:   etagV1,
		},
		{
			name:       "singleton_children_only_allowed_without_force",
			req:        DeleteRequest{},
			target:     SoftDeleteTarget{ResourceName: "publishers/1", Exists: true, HasSingletonChildren: true},
			wantAction: SoftDeleteActionSoftDelete,
		},
		{
			name:       "multiple_options_rejected",
			req:        DeleteRequest{},
			target:     SoftDeleteTarget{ResourceName: "books/1", Exists: true},
			opts:       []SoftDeleteOptions{{}, {}},
			wantOptErr: true,
		},
		{
			name:       "invalid_field_option",
			req:        DeleteRequest{},
			target:     SoftDeleteTarget{ResourceName: "books/1", Exists: true},
			opts:       []SoftDeleteOptions{{Field: "  "}},
			wantOptErr: true,
		},
		{
			name:       "invalid_domain_option",
			req:        DeleteRequest{},
			target:     SoftDeleteTarget{ResourceName: "books/1", Exists: true},
			opts:       []SoftDeleteOptions{{ErrorDomain: "bad domain"}},
			wantOptErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			decision, err := CheckSoftDelete(tc.req, tc.target, tc.opts...)
			if tc.wantOptErr {
				if !errors.Is(err, ErrInvalidOption) {
					t.Fatalf("CheckSoftDelete() err = %v, want %v", err, ErrInvalidOption)
				}
				return
			}
			if tc.wantStatus != nil {
				assertStatusError(t, err, *tc.wantStatus)
				if decision != (SoftDeleteDecision{}) {
					t.Errorf("decision = %+v, want zero", decision)
				}
				return
			}
			if err != nil {
				t.Fatalf("CheckSoftDelete() unexpected error: %v", err)
			}
			if decision.Action != tc.wantAction {
				t.Errorf("Action = %s, want %s", decision.Action, tc.wantAction)
			}
			if decision.ETag != tc.wantETag {
				t.Errorf("ETag = %q, want %q", decision.ETag, tc.wantETag)
			}
			if decision.IsNoOp() != (tc.wantAction == SoftDeleteActionNoOp) {
				t.Errorf("IsNoOp() = %v, want %v", decision.IsNoOp(), tc.wantAction == SoftDeleteActionNoOp)
			}
			if decision.IsCascade() != (tc.wantAction == SoftDeleteActionCascade) {
				t.Errorf("IsCascade() = %v, want %v", decision.IsCascade(), tc.wantAction == SoftDeleteActionCascade)
			}
		})
	}
}

func TestCheckUndelete(t *testing.T) {
	etagV1 := etag.MustNewStrong("v1")
	delTime := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	purgeTime := delTime.Add(30 * 24 * time.Hour)
	deletedState := SoftDeleteState{DeleteTime: delTime, PurgeTime: purgeTime}

	tests := []struct {
		name       string
		req        UndeleteRequest
		target     UndeleteTarget
		opts       []UndeleteOptions
		wantStatus *statusExpectation
		wantOptErr bool
	}{
		{
			name:   "valid_undelete",
			req:    UndeleteRequest{ETag: etagV1.String()},
			target: UndeleteTarget{ResourceName: "books/1", Exists: true, SoftDelete: deletedState, ETag: etagV1},
			opts:   []UndeleteOptions{{RequireETag: true, RejectPastPurgeAt: purgeTime.Add(-time.Second)}},
		},
		{
			name:   "missing_returns_not_found",
			req:    UndeleteRequest{},
			target: UndeleteTarget{ResourceName: "books/1", Exists: false},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeNotFound,
				reason: ReasonResourceNotFound,
				cause:  ErrResourceNotFound,
			},
		},
		{
			name:   "live_resource_returns_already_exists",
			req:    UndeleteRequest{},
			target: UndeleteTarget{ResourceName: "books/1", Exists: true},
			opts:   []UndeleteOptions{{Field: "name", ErrorDomain: "library.example.com"}},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeAlreadyExists,
				reason: ReasonResourceNotDeleted,
				cause:  ErrResourceNotDeleted,
				domain: "library.example.com",
				field:  "name",
			},
		},
		{
			name:   "past_purge_time_at_exact_boundary_rejected",
			req:    UndeleteRequest{},
			target: UndeleteTarget{ResourceName: "books/1", Exists: true, SoftDelete: deletedState},
			opts:   []UndeleteOptions{{RejectPastPurgeAt: purgeTime}},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeFailedPrecondition,
				reason: ReasonPastPurgeTime,
				cause:  ErrPastPurgeTime,
			},
		},
		{
			name:   "past_purge_time_allowed_when_option_not_set",
			req:    UndeleteRequest{},
			target: UndeleteTarget{ResourceName: "books/1", Exists: true, SoftDelete: deletedState},
		},
		{
			name:   "etag_mismatch_aborted",
			req:    UndeleteRequest{ETag: `"other"`},
			target: UndeleteTarget{ResourceName: "books/1", Exists: true, SoftDelete: deletedState, ETag: etagV1},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeAborted,
				reason: etag.ReasonETagMismatch,
				cause:  etag.ErrETagMismatch,
			},
		},
		{
			name:   "weak_etag_accepted_with_option",
			req:    UndeleteRequest{ETag: `W/"v1"`},
			target: UndeleteTarget{ResourceName: "books/1", Exists: true, SoftDelete: deletedState, ETag: etagV1},
			opts:   []UndeleteOptions{{WeakETag: true}},
		},
		{
			name:       "multiple_options_rejected",
			req:        UndeleteRequest{},
			target:     UndeleteTarget{ResourceName: "books/1", Exists: true, SoftDelete: deletedState},
			opts:       []UndeleteOptions{{}, {}},
			wantOptErr: true,
		},
		{
			name:       "invalid_field_option",
			req:        UndeleteRequest{},
			target:     UndeleteTarget{ResourceName: "books/1", Exists: true, SoftDelete: deletedState},
			opts:       []UndeleteOptions{{Field: "  "}},
			wantOptErr: true,
		},
		{
			name:       "invalid_domain_option",
			req:        UndeleteRequest{},
			target:     UndeleteTarget{ResourceName: "books/1", Exists: true, SoftDelete: deletedState},
			opts:       []UndeleteOptions{{ErrorDomain: "bad domain"}},
			wantOptErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckUndelete(tc.req, tc.target, tc.opts...)
			if tc.wantOptErr {
				if !errors.Is(err, ErrInvalidOption) {
					t.Fatalf("CheckUndelete() err = %v, want %v", err, ErrInvalidOption)
				}
				return
			}
			if tc.wantStatus != nil {
				assertStatusError(t, err, *tc.wantStatus)
				return
			}
			if err != nil {
				t.Fatalf("CheckUndelete() unexpected error: %v", err)
			}
		})
	}
}

func TestExpungeState(t *testing.T) {
	tests := []struct {
		state     ExpungeState
		wantValid bool
		wantStr   string
	}{
		{state: ExpungeStateUnspecified, wantValid: false, wantStr: "UNSPECIFIED"},
		{state: ExpungeStateSoftDeleted, wantValid: true, wantStr: "SOFT_DELETED"},
		{state: ExpungeStateReady, wantValid: true, wantStr: "READY"},
		{state: ExpungeStateCreating, wantValid: true, wantStr: "CREATING"},
		{state: ExpungeStateOther, wantValid: true, wantStr: "OTHER"},
		{state: ExpungeState(55), wantValid: false, wantStr: "EXPUNGE_STATE(55)"},
	}

	for _, tc := range tests {
		t.Run(tc.wantStr, func(t *testing.T) {
			if got := tc.state.Valid(); got != tc.wantValid {
				t.Errorf("Valid() = %v, want %v", got, tc.wantValid)
			}
			if got := tc.state.String(); got != tc.wantStr {
				t.Errorf("String() = %q, want %q", got, tc.wantStr)
			}
		})
	}
}

func TestCheckExpunge(t *testing.T) {
	etagV1 := etag.MustNewStrong("v1")

	tests := []struct {
		name       string
		req        ExpungeRequest
		target     ExpungeTarget
		opts       []ExpungeOptions
		wantStatus *statusExpectation
		wantOptErr bool
	}{
		{
			name:   "permission_denied_checked_before_existence",
			req:    ExpungeRequest{ResourceName: "books/missing", HasExpungePermission: false, ExpungePermission: "library.books.expunge"},
			target: ExpungeTarget{Exists: false},
			opts:   []ExpungeOptions{{ErrorDomain: "library.example.com", Field: "name"}},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodePermissionDenied,
				reason: "PERMISSION_DENIED",
				domain: "library.example.com",
				field:  "name",
				metadata: map[string]string{
					"permission": "library.books.expunge",
					"resource":   "books/missing",
				},
			},
		},
		{
			name:   "permission_denied_defaults_permission_and_resource",
			req:    ExpungeRequest{HasExpungePermission: false},
			target: ExpungeTarget{Exists: true, State: ExpungeStateSoftDeleted},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodePermissionDenied,
				reason: "PERMISSION_DENIED",
				metadata: map[string]string{
					"permission": "expunge",
					"resource":   "resource",
				},
			},
		},
		{
			name:   "missing_with_permission_returns_not_found",
			req:    ExpungeRequest{ResourceName: "books/1", HasExpungePermission: true},
			target: ExpungeTarget{Exists: false},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeNotFound,
				reason: ReasonResourceNotFound,
				cause:  ErrResourceNotFound,
			},
		},
		{
			name:   "soft_deleted_allowed",
			req:    ExpungeRequest{ResourceName: "books/1", HasExpungePermission: true, ETag: etagV1.String()},
			target: ExpungeTarget{ResourceName: "books/1", Exists: true, State: ExpungeStateSoftDeleted, ETag: etagV1},
			opts:   []ExpungeOptions{{RequireETag: true}},
		},
		{
			name:   "ready_allowed_by_default",
			req:    ExpungeRequest{ResourceName: "books/1", HasExpungePermission: true},
			target: ExpungeTarget{Exists: true, State: ExpungeStateReady},
		},
		{
			name:   "ready_rejected_with_require_soft_deleted",
			req:    ExpungeRequest{ResourceName: "books/1", HasExpungePermission: true},
			target: ExpungeTarget{Exists: true, State: ExpungeStateReady},
			opts:   []ExpungeOptions{{RequireSoftDeleted: true}},
			wantStatus: &statusExpectation{
				code:     aipstatus.CodeFailedPrecondition,
				reason:   ReasonInvalidExpungeState,
				cause:    ErrInvalidExpungeState,
				metadata: map[string]string{"state": "READY"},
			},
		},
		{
			name:   "creating_rejected_by_default",
			req:    ExpungeRequest{ResourceName: "books/1", HasExpungePermission: true},
			target: ExpungeTarget{Exists: true, State: ExpungeStateCreating},
			wantStatus: &statusExpectation{
				code:     aipstatus.CodeFailedPrecondition,
				reason:   ReasonInvalidExpungeState,
				cause:    ErrInvalidExpungeState,
				metadata: map[string]string{"state": "CREATING"},
			},
		},
		{
			name:   "creating_allowed_with_option",
			req:    ExpungeRequest{ResourceName: "books/1", HasExpungePermission: true},
			target: ExpungeTarget{Exists: true, State: ExpungeStateCreating},
			opts:   []ExpungeOptions{{AllowCreating: true}},
		},
		{
			name:   "other_state_rejected",
			req:    ExpungeRequest{ResourceName: "books/1", HasExpungePermission: true},
			target: ExpungeTarget{Exists: true, State: ExpungeStateOther},
			wantStatus: &statusExpectation{
				code:     aipstatus.CodeFailedPrecondition,
				reason:   ReasonInvalidExpungeState,
				cause:    ErrInvalidExpungeState,
				metadata: map[string]string{"state": "OTHER"},
			},
		},
		{
			name:   "unspecified_state_rejected",
			req:    ExpungeRequest{ResourceName: "books/1", HasExpungePermission: true},
			target: ExpungeTarget{Exists: true, State: ExpungeStateUnspecified},
			wantStatus: &statusExpectation{
				code:     aipstatus.CodeFailedPrecondition,
				reason:   ReasonInvalidExpungeState,
				cause:    ErrInvalidExpungeState,
				metadata: map[string]string{"state": "UNSPECIFIED"},
			},
		},
		{
			name:   "etag_mismatch_aborted",
			req:    ExpungeRequest{ResourceName: "books/1", HasExpungePermission: true, ETag: `"stale"`},
			target: ExpungeTarget{Exists: true, State: ExpungeStateSoftDeleted, ETag: etagV1},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeAborted,
				reason: etag.ReasonETagMismatch,
				cause:  etag.ErrETagMismatch,
			},
		},
		{
			name:   "weak_etag_accepted_with_option",
			req:    ExpungeRequest{ResourceName: "books/1", HasExpungePermission: true, ETag: `W/"v1"`},
			target: ExpungeTarget{Exists: true, State: ExpungeStateSoftDeleted, ETag: etagV1},
			opts:   []ExpungeOptions{{WeakETag: true}},
		},
		{
			name:       "multiple_options_rejected",
			req:        ExpungeRequest{HasExpungePermission: true},
			target:     ExpungeTarget{Exists: true, State: ExpungeStateSoftDeleted},
			opts:       []ExpungeOptions{{}, {}},
			wantOptErr: true,
		},
		{
			name:       "mutually_exclusive_expunge_options",
			req:        ExpungeRequest{HasExpungePermission: true},
			target:     ExpungeTarget{Exists: true, State: ExpungeStateSoftDeleted},
			opts:       []ExpungeOptions{{AllowCreating: true, RequireSoftDeleted: true}},
			wantOptErr: true,
		},
		{
			name:       "invalid_field_option",
			req:        ExpungeRequest{HasExpungePermission: true},
			target:     ExpungeTarget{Exists: true, State: ExpungeStateSoftDeleted},
			opts:       []ExpungeOptions{{Field: "  "}},
			wantOptErr: true,
		},
		{
			name:       "invalid_domain_option",
			req:        ExpungeRequest{HasExpungePermission: true},
			target:     ExpungeTarget{Exists: true, State: ExpungeStateSoftDeleted},
			opts:       []ExpungeOptions{{ErrorDomain: "bad domain"}},
			wantOptErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckExpunge(tc.req, tc.target, tc.opts...)
			if tc.wantOptErr {
				if !errors.Is(err, ErrInvalidOption) {
					t.Fatalf("CheckExpunge() err = %v, want %v", err, ErrInvalidOption)
				}
				return
			}
			if tc.wantStatus != nil {
				assertStatusError(t, err, *tc.wantStatus)
				return
			}
			if err != nil {
				t.Fatalf("CheckExpunge() unexpected error: %v", err)
			}
		})
	}
}

func TestVisibility(t *testing.T) {
	live := SoftDeleteState{}
	deleted := SoftDeleteState{DeleteTime: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)}

	if got := ListVisibility(false); got != VisibilityActiveOnly {
		t.Errorf("ListVisibility(false) = %s, want ACTIVE_ONLY", got)
	}
	if got := ListVisibility(true); got != VisibilityIncludeDeleted {
		t.Errorf("ListVisibility(true) = %s, want INCLUDE_DELETED", got)
	}

	visTests := []struct {
		v         Visibility
		wantValid bool
		wantStr   string
		wantLive  bool
		wantDel   bool
	}{
		{v: VisibilityActiveOnly, wantValid: true, wantStr: "ACTIVE_ONLY", wantLive: true, wantDel: false},
		{v: VisibilityIncludeDeleted, wantValid: true, wantStr: "INCLUDE_DELETED", wantLive: true, wantDel: true},
		{v: Visibility(9), wantValid: false, wantStr: "VISIBILITY(9)", wantLive: false, wantDel: false},
	}

	for _, tc := range visTests {
		t.Run(tc.wantStr, func(t *testing.T) {
			if got := tc.v.Valid(); got != tc.wantValid {
				t.Errorf("Valid() = %v, want %v", got, tc.wantValid)
			}
			if got := tc.v.String(); got != tc.wantStr {
				t.Errorf("String() = %q, want %q", got, tc.wantStr)
			}
			if got := ShouldIncludeInList(live, tc.v); got != tc.wantLive {
				t.Errorf("ShouldIncludeInList(live) = %v, want %v", got, tc.wantLive)
			}
			if got := ShouldIncludeInList(deleted, tc.v); got != tc.wantDel {
				t.Errorf("ShouldIncludeInList(deleted) = %v, want %v", got, tc.wantDel)
			}
		})
	}
}

func BenchmarkCheckSoftDelete(b *testing.B) {
	tag := etag.MustNewStrong("v1")
	req := DeleteRequest{ETag: tag.String()}
	target := SoftDeleteTarget{ResourceName: "publishers/1/books/2", Exists: true, ETag: tag}

	b.ReportAllocs()
	for b.Loop() {
		decision, err := CheckSoftDelete(req, target, SoftDeleteOptions{RequireETag: true})
		if err != nil || decision.Action != SoftDeleteActionSoftDelete || decision.ETag != tag {
			b.Fatalf("unexpected result: decision=%+v err=%v", decision, err)
		}
	}
}
