package lro

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/idempotency"
	"github.com/AndreiCocan/golang-aip/pagination"
)

func TestValidateOnlyModeStringAndValid(t *testing.T) {
	tests := []struct {
		mode  ValidateOnlyMode
		valid bool
		str   string
	}{
		{mode: ValidateOnlyUnspecified, valid: false, str: "UNSPECIFIED"},
		{mode: ValidateOnlyDoneOperation, valid: true, str: "DONE_OPERATION"},
		{mode: ValidateOnlyAsync, valid: true, str: "ASYNC"},
		{mode: ValidateOnlyMode(7), valid: false, str: "VALIDATE_ONLY_MODE(7)"},
	}
	for _, tc := range tests {
		if tc.mode.Valid() != tc.valid {
			t.Errorf("%v.Valid() = %v, want %v", tc.mode, tc.mode.Valid(), tc.valid)
		}
		if tc.mode.String() != tc.str {
			t.Errorf("%v.String() = %q, want %q", tc.mode, tc.mode.String(), tc.str)
		}
	}
}

func TestNewManagerOptionValidation(t *testing.T) {
	store := NewMemoryStore()
	tests := []struct {
		name  string
		store Store
		cfg   []ManagerConfig
	}{
		{name: "nil_store", store: nil},
		{name: "multiple_configs", store: store, cfg: []ManagerConfig{{}, {}}},
		{name: "negative_ttl", store: store, cfg: []ManagerConfig{{OperationTTL: -time.Second}}},
		{name: "ttl_and_disable_ttl_conflict", store: store, cfg: []ManagerConfig{{OperationTTL: time.Hour, DisableOperationTTL: true}}},
		{name: "invalid_policy", store: store, cfg: []ManagerConfig{{ParallelPolicy: ParallelPolicy(9)}}},
		{name: "invalid_validate_mode", store: store, cfg: []ManagerConfig{{ValidateOnlyMode: ValidateOnlyMode(9)}}},
		{name: "negative_poll_interval", store: store, cfg: []ManagerConfig{{DefaultPollInterval: -time.Millisecond}}},
		{name: "invalid_error_domain", store: store, cfg: []ManagerConfig{{ErrorDomain: "bad domain"}}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewManager(tc.store, tc.cfg...)
			if !errors.Is(err, ErrInvalidOption) {
				t.Errorf("NewManager err = %v, want ErrInvalidOption", err)
			}
		})
	}

	mgr, err := NewManager(store, ManagerConfig{DisableOperationTTL: true})
	if err != nil || mgr.operationTTL != 0 {
		t.Fatalf("NewManager(DisableOperationTTL) = (%v, %v), want operationTTL=0", mgr, err)
	}

	defer func() {
		if recover() == nil {
			t.Errorf("MustNewManager(nil) should panic")
		}
	}()
	MustNewManager(nil)
}

func TestManagerStartAndValidateOnly(t *testing.T) {
	store := NewMemoryStore()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	mgr := MustNewManager(
		store,
		ManagerConfig{
			Clock:       func() time.Time { return now },
			ErrorDomain: "example.com/books",
		},
	)
	ctx := context.Background()

	var nilMgr *Manager
	if _, err := nilMgr.Start(ctx, StartRequest{}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("nil manager Start err = %v, want ErrInvalidOption", err)
	}
	var nilCtx context.Context
	if _, err := mgr.Start(nilCtx, StartRequest{}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("nil ctx Start err = %v, want ErrInvalidOption", err)
	}
	if _, err := mgr.Start(ctx, StartRequest{}, StartOptions{}, StartOptions{}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("multiple start opts err = %v, want ErrInvalidOption", err)
	}
	if _, err := mgr.Start(ctx, StartRequest{}, StartOptions{ParallelPolicy: ParallelPolicy(9)}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("invalid start policy err = %v, want ErrInvalidOption", err)
	}
	if _, err := mgr.Start(ctx, StartRequest{}, StartOptions{ValidateOnlyMode: ValidateOnlyMode(9)}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("invalid start validate mode err = %v, want ErrInvalidOption", err)
	}
	if _, err := mgr.Start(ctx, StartRequest{}, StartOptions{ErrorDomain: "bad domain"}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("invalid start error domain err = %v, want ErrInvalidOption", err)
	}
	if _, err := mgr.Start(ctx, StartRequest{Parent: "publishers"}); !errors.Is(err, ErrInvalidOperationName) {
		t.Errorf("invalid parent err = %v, want ErrInvalidOperationName", err)
	}
	if _, err := mgr.Start(ctx, StartRequest{Target: "publishers/-/books/1"}); !errors.Is(err, ErrInvalidTarget) {
		t.Errorf("invalid target err = %v, want ErrInvalidTarget", err)
	}
	if _, err := mgr.Start(ctx, StartRequest{Metadata: &Payload{TypeURL: "bad"}}); !errors.Is(err, ErrInvalidPayload) {
		t.Errorf("invalid metadata err = %v, want ErrInvalidPayload", err)
	}
	var typedNilPayload *Payload
	if _, err := mgr.Start(ctx, StartRequest{Metadata: typedNilPayload}); !errors.Is(err, ErrInvalidPayload) {
		t.Errorf("typed-nil *Payload metadata err = %v, want ErrInvalidPayload", err)
	}

	t.Run("validate_only_done_operation_default_empty_response", func(t *testing.T) {
		valCtx := idempotency.WithValidateOnly(ctx, true)
		op, err := mgr.Start(valCtx, StartRequest{
			Parent: "publishers/acme",
			Target: "publishers/acme/books/b1",
		})
		if err != nil {
			t.Fatalf("validate-only Start() err = %v", err)
		}
		if !op.Done || op.Name != "" || !op.Response.Equal(EmptyPayload()) {
			t.Fatalf("validate-only op = %+v, want Done=true Name=\"\" EmptyPayload", op)
		}
		if err := op.Validate(); err != nil {
			t.Errorf("validate-only op.Validate() err = %v", err)
		}
		if store.Len() != 0 {
			t.Errorf("store.Len() = %d, want 0", store.Len())
		}
	})

	t.Run("validate_only_done_operation_preview_and_dryrun_rollback", func(t *testing.T) {
		valCtx := idempotency.WithValidateOnly(ctx, true)
		preview := &Payload{TypeURL: "example.com/Book", Data: []byte(`{"title":"Preview"}`)}
		op, err := mgr.Start(valCtx, StartRequest{
			Target: "publishers/acme/books/b1",
			Validate: func(context.Context) (any, error) {
				return preview, idempotency.ErrDryRunRollback
			},
		})
		if err != nil {
			t.Fatalf("Start() err = %v", err)
		}
		if !op.Succeeded() || !op.Response.Equal(preview) || store.Len() != 0 {
			t.Fatalf("preview op = %+v, store.Len() = %d", op, store.Len())
		}

		type bookPreview struct {
			Title string `json:"title"`
		}
		opTyped, err := mgr.Start(valCtx, StartRequest{
			Target: "publishers/acme/books/b1",
			Validate: func(context.Context) (any, error) {
				return bookPreview{Title: "Dune"}, nil
			},
		})
		if err != nil {
			t.Fatalf("typed Start() err = %v", err)
		}
		var gotPreview bookPreview
		if err := mgr.DecodeResponse(opTyped, &gotPreview); err != nil || gotPreview.Title != "Dune" {
			t.Fatalf("DecodeResponse(preview) = (%+v, %v)", gotPreview, err)
		}

		valErr := aipstatus.MustNew(aipstatus.CodeInvalidArgument, "Bad title.", aipstatus.ErrorInfo{Reason: "BAD_TITLE", Domain: "example.com/books"})
		if _, err := mgr.Start(valCtx, StartRequest{
			Validate: func(context.Context) (any, error) {
				return nil, valErr
			},
		}); !errors.Is(err, valErr) {
			t.Errorf("Start(validate err) = %v, want %v", err, valErr)
		}

		if _, err := mgr.Start(valCtx, StartRequest{
			Validate: func(context.Context) (any, error) {
				return &Payload{TypeURL: "bad"}, nil
			},
		}); !errors.Is(err, ErrInvalidPayload) {
			t.Errorf("Start(bad preview) = %v, want ErrInvalidPayload", err)
		}
	})

	t.Run("validate_only_parallel_reject_check_without_writes", func(t *testing.T) {
		active, err := mgr.Start(ctx, StartRequest{
			Parent:      "publishers/acme",
			OperationID: "active-1",
			Target:      "publishers/acme/books/conflict",
		})
		if err != nil {
			t.Fatalf("Start(active) err = %v", err)
		}
		beforeLen := store.Len()

		valCtx := idempotency.WithValidateOnly(ctx, true)
		_, err = mgr.Start(valCtx, StartRequest{
			Parent: "publishers/acme",
			Target: "publishers/acme/books/conflict",
		})
		assertStatusError(t, err, aipstatus.CodeAborted, ReasonParallelOperation, ErrParallelOperation, "example.com/books")
		if store.Len() != beforeLen {
			t.Errorf("validate-only mutated store: got %d, want %d", store.Len(), beforeLen)
		}

		if _, err := mgr.CompletePayload(ctx, active.Name, EmptyPayload()); err != nil {
			t.Fatalf("CompletePayload(active) err = %v", err)
		}
	})

	t.Run("validate_only_duplicate_operation_id", func(t *testing.T) {
		existing, err := mgr.Start(ctx, StartRequest{
			Parent:      "publishers/acme",
			OperationID: "dup-1",
		})
		if err != nil {
			t.Fatalf("Start(existing) err = %v", err)
		}
		beforeLen := store.Len()

		valCtx := idempotency.WithValidateOnly(ctx, true)
		_, err = mgr.Start(valCtx, StartRequest{
			Parent:      "publishers/acme",
			OperationID: "dup-1",
		})
		assertStatusError(t, err, aipstatus.CodeAlreadyExists, ReasonOperationAlreadyExists, ErrAlreadyExists, "example.com/books")
		if store.Len() != beforeLen {
			t.Errorf("validate-only duplicate mutated store: got %d, want %d", store.Len(), beforeLen)
		}

		preview, err := mgr.Start(valCtx, StartRequest{
			Parent:      "publishers/acme",
			OperationID: "fresh-1",
		})
		if err != nil {
			t.Fatalf("validate-only fresh OperationID err = %v", err)
		}
		if !preview.Succeeded() || preview.Name != "" || store.Len() != beforeLen {
			t.Fatalf("validate-only fresh op = %+v, store.Len() = %d", preview, store.Len())
		}

		wantErr := errors.New("store read failure")
		errMgr := MustNewManager(&failingGetStore{MemoryStore: NewMemoryStore(), getErr: wantErr})
		if _, err := errMgr.Start(valCtx, StartRequest{
			Parent:      "publishers/acme",
			OperationID: "any-id",
		}); !errors.Is(err, wantErr) {
			t.Errorf("validate-only store.Get error = %v, want %v", err, wantErr)
		}

		if err := mgr.Delete(ctx, existing.Name); err != nil {
			t.Fatalf("Delete(existing) err = %v", err)
		}
	})

	t.Run("validate_only_async_creates_pending_operation", func(t *testing.T) {
		valCtx := idempotency.WithValidateOnly(ctx, true)
		op, err := mgr.Start(valCtx, StartRequest{
			Parent:      "publishers/acme",
			OperationID: "async-val-1",
		}, StartOptions{ValidateOnlyMode: ValidateOnlyAsync})
		if err != nil {
			t.Fatalf("Start(ValidateOnlyAsync) err = %v", err)
		}
		if op.Done || op.Name != "publishers/acme/operations/async-val-1" {
			t.Fatalf("async validate-only op = %+v", op)
		}
		got, err := mgr.Get(ctx, op.Name)
		if err != nil || got.Name != op.Name {
			t.Fatalf("Get(async validate-only) = (%+v, %v)", got, err)
		}
	})
}

func TestManagerCodecAndDecode(t *testing.T) {
	type progressMeta struct {
		Percent int `json:"percent"`
	}
	type bookResp struct {
		Name  string `json:"name"`
		Title string `json:"title"`
	}

	store := NewMemoryStore()
	mgr := MustNewManager(store)
	ctx := context.Background()

	op, err := mgr.Start(ctx, StartRequest{
		Parent:      "publishers/acme",
		OperationID: "codec-1",
		Metadata:    progressMeta{Percent: 10},
	})
	if err != nil {
		t.Fatalf("Start() err = %v", err)
	}
	if op.Metadata == nil || op.Metadata.Validate() != nil {
		t.Fatalf("Start() produced invalid metadata payload: %+v", op.Metadata)
	}

	var gotMeta progressMeta
	if err := mgr.DecodeMetadata(op, &gotMeta); err != nil || gotMeta.Percent != 10 {
		t.Fatalf("DecodeMetadata() = (%+v, %v), want 10", gotMeta, err)
	}

	var gotResp bookResp
	if err := mgr.DecodeResponse(op, &gotResp); !errors.Is(err, ErrOperationNotDone) {
		t.Errorf("DecodeResponse(pending) err = %v, want ErrOperationNotDone", err)
	}

	op, err = mgr.UpdateMetadata(ctx, op.Name, progressMeta{Percent: 60})
	if err != nil {
		t.Fatalf("UpdateMetadata() err = %v", err)
	}
	if err := mgr.DecodeMetadata(op, &gotMeta); err != nil || gotMeta.Percent != 60 {
		t.Fatalf("DecodeMetadata(updated) = (%+v, %v), want 60", gotMeta, err)
	}

	wantBook := bookResp{Name: "publishers/acme/books/1", Title: "Dune"}
	done, err := mgr.Complete(ctx, op.Name, wantBook, CompleteOptions{
		FinalMetadata: progressMeta{Percent: 100},
	})
	if err != nil {
		t.Fatalf("Complete() err = %v", err)
	}
	if err := mgr.DecodeResponse(done, &gotResp); err != nil {
		t.Fatalf("DecodeResponse() err = %v", err)
	}
	if diff := cmp.Diff(wantBook, gotResp); diff != "" {
		t.Errorf("DecodeResponse mismatch (-want +got):\n%s", diff)
	}
	if err := mgr.DecodeMetadata(done, &gotMeta); err != nil || gotMeta.Percent != 100 {
		t.Fatalf("DecodeMetadata(final) = (%+v, %v), want 100", gotMeta, err)
	}

	opEmpty, err := mgr.Start(ctx, StartRequest{Parent: "publishers/acme", OperationID: "codec-empty"})
	if err != nil {
		t.Fatalf("Start(empty) err = %v", err)
	}
	if err := mgr.DecodeMetadata(opEmpty, &gotMeta); !errors.Is(err, ErrInvalidPayload) {
		t.Errorf("DecodeMetadata(nil) err = %v, want ErrInvalidPayload", err)
	}
	doneEmpty, err := mgr.CompletePayload(ctx, opEmpty.Name, EmptyPayload())
	if err != nil {
		t.Fatalf("CompletePayload(empty) err = %v", err)
	}
	var untouched bookResp
	if err := mgr.DecodeResponse(doneEmpty, &untouched); err != nil {
		t.Errorf("DecodeResponse(EmptyPayload) err = %v, want nil", err)
	}

	opFail, err := mgr.Start(ctx, StartRequest{Parent: "publishers/acme", OperationID: "codec-fail"})
	if err != nil {
		t.Fatalf("Start(fail) err = %v", err)
	}
	wantStatus := aipstatus.MustNew(aipstatus.CodePermissionDenied, "Denied.", aipstatus.ErrorInfo{
		Reason: "DENIED",
		Domain: "example.com/books",
	})
	failedOp, err := mgr.Fail(ctx, opFail.Name, wantStatus)
	if err != nil {
		t.Fatalf("Fail() err = %v", err)
	}
	if err := mgr.DecodeResponse(failedOp, &gotResp); !errors.Is(err, wantStatus) {
		t.Errorf("DecodeResponse(failed) err = %v, want %v", err, wantStatus)
	}

	if err := mgr.DecodeResponse(Operation{Done: true}, &gotResp); !errors.Is(err, ErrInvalidPayload) {
		t.Errorf("DecodeResponse(nil response) err = %v, want ErrInvalidPayload", err)
	}
	if err := mgr.DecodeResponse(Operation{Done: true, Response: &Payload{TypeURL: "json/book", Data: []byte("not-json")}}, &gotResp); !errors.Is(err, ErrCodec) {
		t.Errorf("DecodeResponse(bad json) err = %v, want ErrCodec", err)
	}
	if _, err := mgr.Complete(ctx, opFail.Name, make(chan int)); !errors.Is(err, ErrCodec) {
		t.Errorf("Complete(unmarshalable) err = %v, want ErrCodec", err)
	}
	var nilMgr *Manager
	if err := nilMgr.DecodeResponse(done, &gotResp); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("nilMgr.DecodeResponse err = %v, want ErrInvalidOption", err)
	}
	if err := nilMgr.DecodeMetadata(done, &gotMeta); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("nilMgr.DecodeMetadata err = %v, want ErrInvalidOption", err)
	}
}

func TestManagerLifecycleCompleteFailCancelDeleteList(t *testing.T) {
	store := NewMemoryStore()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	var seq int
	mgr := MustNewManager(
		store,
		ManagerConfig{
			Clock:        func() time.Time { return now },
			OperationTTL: time.Hour,
			IDGenerator: func() string {
				seq++
				return fmt.Sprintf("op-%d", seq)
			},
			RequireDoneOnDelete:  true,
			RejectCancelWhenDone: true,
			ErrorDomain:          "example.com/books",
		},
	)
	ctx := context.Background()

	op1, err := mgr.Start(ctx, StartRequest{
		Parent: "publishers/acme",
		Target: "publishers/acme/books/1",
	})
	if err != nil {
		t.Fatalf("Start(op1) err = %v", err)
	}
	if op1.Name != "publishers/acme/operations/op-1" {
		t.Fatalf("op1.Name = %q", op1.Name)
	}

	meta := &Payload{TypeURL: "example.com/Progress", Data: []byte("25%")}
	updated, err := mgr.UpdateMetadataPayload(ctx, op1.Name, meta)
	if err != nil || !updated.Metadata.Equal(meta) {
		t.Fatalf("UpdateMetadataPayload() = (%+v, %v)", updated, err)
	}

	assertStatusError(t, mgr.Delete(ctx, op1.Name), aipstatus.CodeFailedPrecondition, ReasonOperationNotDone, ErrOperationNotDone, "example.com/books")

	if _, err := mgr.Complete(ctx, op1.Name, EmptyPayload(), CompleteOptions{TTL: -time.Second}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("Complete(negative ttl) err = %v, want ErrInvalidOption", err)
	}
	if _, err := mgr.Complete(ctx, op1.Name, EmptyPayload(), CompleteOptions{TTL: time.Hour, DisableTTL: true}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("Complete(TTL+DisableTTL) err = %v, want ErrInvalidOption", err)
	}
	if _, err := mgr.Complete(ctx, op1.Name, EmptyPayload(), CompleteOptions{}, CompleteOptions{}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("Complete(multiple opts) err = %v, want ErrInvalidOption", err)
	}
	var typedNil *Payload
	if _, err := mgr.Complete(ctx, op1.Name, EmptyPayload(), CompleteOptions{FinalMetadata: typedNil}); !errors.Is(err, ErrInvalidPayload) {
		t.Errorf("Complete(typed-nil final meta) err = %v, want ErrInvalidPayload", err)
	}

	finalMeta := &Payload{TypeURL: "example.com/Progress", Data: []byte("100%")}
	done1, err := mgr.CompletePayload(ctx, op1.Name, &Payload{TypeURL: "example.com/Book", Data: []byte("ok")}, CompleteOptions{
		FinalMetadata: finalMeta,
		TTL:           2 * time.Hour,
	})
	if err != nil {
		t.Fatalf("CompletePayload(op1) err = %v", err)
	}
	if !done1.Succeeded() || !done1.Metadata.Equal(finalMeta) || !done1.ExpireTime.Equal(now.Add(2*time.Hour)) {
		t.Fatalf("done1 = %+v", done1)
	}

	err = mgr.Cancel(ctx, op1.Name)
	assertStatusError(t, err, aipstatus.CodeFailedPrecondition, ReasonOperationDone, ErrOperationDone, "example.com/books")

	if err := mgr.Delete(ctx, op1.Name); err != nil {
		t.Fatalf("Delete(done op1) err = %v", err)
	}

	op2, err := mgr.Start(ctx, StartRequest{Parent: "publishers/acme"})
	if err != nil {
		t.Fatalf("Start(op2) err = %v", err)
	}
	if _, err := mgr.Fail(ctx, op2.Name, nil); !errors.Is(err, ErrInvalidOperation) {
		t.Errorf("Fail(nil) err = %v, want ErrInvalidOperation", err)
	}
	if _, err := mgr.Fail(ctx, op2.Name, &aipstatus.Error{}); !errors.Is(err, ErrInvalidOperation) {
		t.Errorf("Fail(CodeOK) err = %v, want ErrInvalidOperation", err)
	}

	plainErr := errors.New("disk full")
	failed2, err := mgr.Fail(ctx, op2.Name, plainErr)
	if err != nil {
		t.Fatalf("Fail(plainErr) err = %v", err)
	}
	if !failed2.Failed() || aipstatus.CodeOf(failed2.Error) != aipstatus.CodeUnknown || !errors.Is(failed2.Error, plainErr) {
		t.Fatalf("failed2 = %+v", failed2)
	}
	if failed2.Error.ErrorInfo().Reason != ReasonOperationFailed || failed2.Error.ErrorInfo().Domain != "example.com/books" {
		t.Errorf("failed2 ErrorInfo = %+v", failed2.Error.ErrorInfo())
	}

	op3, err := mgr.Start(ctx, StartRequest{Parent: "publishers/acme"})
	if err != nil {
		t.Fatalf("Start(op3) err = %v", err)
	}
	structuredErr := aipstatus.MustNew(aipstatus.CodePermissionDenied, "Denied.", aipstatus.ErrorInfo{Reason: "CUSTOM_DENIED", Domain: "custom.example.com"})
	failed3, err := mgr.Fail(ctx, op3.Name, structuredErr, CompleteOptions{DisableTTL: true})
	if err != nil {
		t.Fatalf("Fail(structured) err = %v", err)
	}
	if !errors.Is(failed3.Error, structuredErr) || !failed3.ExpireTime.IsZero() {
		t.Errorf("failed3 did not preserve structured error or disabled TTL: %+v", failed3)
	}
}

func TestManagerDeleteDoesNotCancelBoundContext(t *testing.T) {
	store := NewMemoryStore()
	mgr := MustNewManager(store)
	ctx := context.Background()

	op, err := mgr.Start(ctx, StartRequest{OperationID: "del-no-cancel"})
	if err != nil {
		t.Fatalf("Start() err = %v", err)
	}
	workCtx, stop := mgr.BindContext(ctx, op.Name)
	defer stop()

	if err := mgr.Delete(ctx, op.Name); err != nil {
		t.Fatalf("Delete() err = %v", err)
	}
	if workCtx.Err() != nil {
		t.Errorf("Delete() cancelled bound context: %v", workCtx.Err())
	}
}

func TestManagerListPaginationAndFingerprint(t *testing.T) {
	store := NewMemoryStore()
	base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	cur := base
	mgr := MustNewManager(store, ManagerConfig{Clock: func() time.Time { return cur }})
	ctx := context.Background()

	for i := range 5 {
		cur = base.Add(time.Duration(i) * time.Second)
		if _, err := mgr.Start(ctx, StartRequest{
			Parent:      "publishers/acme",
			OperationID: fmt.Sprintf("op-%d", i+1),
		}, StartOptions{ParallelPolicy: ParallelPolicyAllow}); err != nil {
			t.Fatalf("Start(%d) err = %v", i, err)
		}
	}

	if _, err := mgr.List(ctx, ListRequest{Parent: "publishers/acme", AllParents: true}); !errors.Is(err, ErrInvalidOperationName) {
		t.Errorf("List(Parent+AllParents) err = %v, want ErrInvalidOperationName", err)
	}
	if _, err := mgr.List(ctx, ListRequest{Parent: "publishers"}); !errors.Is(err, ErrInvalidOperationName) {
		t.Errorf("List(bad Parent) err = %v, want ErrInvalidOperationName", err)
	}
	if _, err := mgr.List(ctx, ListRequest{Target: "publishers/-/books/1"}); !errors.Is(err, ErrInvalidTarget) {
		t.Errorf("List(bad Target) err = %v, want ErrInvalidTarget", err)
	}

	var got []string
	var token string
	for {
		resp, err := mgr.List(ctx, ListRequest{
			Parent:    "publishers/acme",
			PageSize:  2,
			PageToken: token,
		})
		if err != nil {
			t.Fatalf("List() err = %v", err)
		}
		for _, op := range resp.Operations {
			got = append(got, op.Name)
		}
		if token == "" && resp.NextPageToken != "" {
			if _, err := mgr.List(ctx, ListRequest{
				Parent:     "publishers/acme",
				ActiveOnly: true,
				PageSize:   2,
				PageToken:  resp.NextPageToken,
			}); !errors.Is(err, pagination.ErrFingerprintMismatch) {
				t.Errorf("List(mismatched ActiveOnly) err = %v, want pagination.ErrFingerprintMismatch", err)
			}
		}
		if resp.NextPageToken == "" {
			break
		}
		token = resp.NextPageToken
	}

	want := []string{
		"publishers/acme/operations/op-5",
		"publishers/acme/operations/op-4",
		"publishers/acme/operations/op-3",
		"publishers/acme/operations/op-2",
		"publishers/acme/operations/op-1",
	}
	if !slices.Equal(got, want) {
		t.Errorf("List() names = %v, want %v", got, want)
	}

	var key [32]byte
	for i := range key {
		key[i] = byte(i + 1)
	}
	customPager := pagination.MustNewPager(pagination.MustNewAESGCM(key[:]))
	mgrWithCustomPager := MustNewManager(store, ManagerConfig{Pager: customPager})
	var fb pagination.FingerprintBuilder
	fb.String("publishers/acme").Bool(false).String("").Bool(false)
	badShapeToken, err := customPager.Encode(pagination.Cursor{Offset: 3}, pagination.TokenOptions{Fingerprint: fb.Sum()})
	if err != nil {
		t.Fatalf("Encode bad shape token err = %v", err)
	}
	if _, err := mgrWithCustomPager.List(ctx, ListRequest{
		Parent:    "publishers/acme",
		PageToken: badShapeToken,
	}); !errors.Is(err, pagination.ErrInvalidToken) {
		t.Errorf("List(bad cursor shape) err = %v, want pagination.ErrInvalidToken", err)
	}
}

func TestManagerSynctestParallelRejectRace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := NewMemoryStore()
		mgr := MustNewManager(store, ManagerConfig{ParallelPolicy: ParallelPolicyReject})
		target := "publishers/acme/books/race-1"

		const workers = 12
		start := make(chan struct{})
		var winners atomic.Int32
		var rejected atomic.Int32
		var wg sync.WaitGroup

		for i := range workers {
			wg.Go(func() {
				<-start
				_, err := mgr.Start(context.Background(), StartRequest{
					Parent:      "publishers/acme",
					OperationID: fmt.Sprintf("race-%d", i),
					Target:      target,
				})
				switch {
				case err == nil:
					winners.Add(1)
				case errors.Is(err, ErrParallelOperation) && aipstatus.CodeOf(err) == aipstatus.CodeAborted:
					rejected.Add(1)
				default:
					t.Errorf("unexpected error: %v", err)
				}
			})
		}

		synctest.Wait()
		close(start)
		wg.Wait()

		if winners.Load() != 1 || rejected.Load() != workers-1 {
			t.Fatalf("winners=%d rejected=%d, want 1 and %d", winners.Load(), rejected.Load(), workers-1)
		}
	})
}

func TestManagerSynctestPreemptCancelsPriorContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := NewMemoryStore()
		mgr := MustNewManager(store, ManagerConfig{ParallelPolicy: ParallelPolicyPreempt})
		ctx := context.Background()
		target := "publishers/acme/books/doc-1"

		op1, err := mgr.Start(ctx, StartRequest{
			Parent:      "publishers/acme",
			OperationID: "op-1",
			Target:      target,
		})
		if err != nil {
			t.Fatalf("Start(op1) err = %v", err)
		}

		workCtx, stop := mgr.BindContext(ctx, op1.Name)
		defer stop()

		workerDone := make(chan error, 1)
		go func() {
			<-workCtx.Done()
			_, compErr := mgr.CompletePayload(ctx, op1.Name, EmptyPayload())
			workerDone <- compErr
		}()

		synctest.Wait()

		op2, err := mgr.Start(ctx, StartRequest{
			Parent:      "publishers/acme",
			OperationID: "op-2",
			Target:      target,
		})
		if err != nil {
			t.Fatalf("Start(op2) err = %v", err)
		}
		if op2.Done {
			t.Fatalf("op2.Done = true, want false")
		}

		if err := <-workerDone; !errors.Is(err, ErrOperationDone) {
			t.Fatalf("preempted worker Complete() err = %v, want ErrOperationDone", err)
		}
		got1, err := mgr.Get(ctx, op1.Name)
		if err != nil {
			t.Fatalf("Get(op1) err = %v", err)
		}
		if !got1.Failed() || aipstatus.CodeOf(got1.Error) != aipstatus.CodeAborted || !errors.Is(got1.Error, ErrOperationPreempted) {
			t.Fatalf("op1 = %+v, want ABORTED ErrOperationPreempted", got1)
		}
	})
}

func TestManagerSynctestWaitImmediateAndPolling(t *testing.T) {
	t.Run("in_process_immediate_wake", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			store := NewMemoryStore()
			mgr := MustNewManager(store, ManagerConfig{DefaultPollInterval: 100 * time.Millisecond})
			ctx := context.Background()

			op, err := mgr.Start(ctx, StartRequest{OperationID: "wait-wake"})
			if err != nil {
				t.Fatalf("Start() err = %v", err)
			}

			type waitRes struct {
				op  Operation
				err error
			}
			ch := make(chan waitRes, 1)
			go func() {
				res, err := mgr.Wait(ctx, op.Name, WaitOptions{PollInterval: 10 * time.Second})
				ch <- waitRes{op: res, err: err}
			}()

			synctest.Wait()
			start := time.Now()
			if _, err := mgr.CompletePayload(ctx, op.Name, &Payload{TypeURL: "example.com/Done", Data: []byte("yes")}); err != nil {
				t.Fatalf("CompletePayload() err = %v", err)
			}

			res := <-ch
			if res.err != nil || !res.op.Succeeded() {
				t.Fatalf("Wait() = (%+v, %v), want succeeded", res.op, res.err)
			}
			if elapsed := time.Since(start); elapsed != 0 {
				t.Errorf("in-process wake took %v, want 0 (immediate broadcast)", elapsed)
			}

			if _, err := mgr.Wait(ctx, op.Name, WaitOptions{PollInterval: -time.Millisecond}); !errors.Is(err, ErrInvalidOption) {
				t.Errorf("Wait(negative poll interval) err = %v, want ErrInvalidOption", err)
			}
			if _, err := mgr.Wait(ctx, op.Name, WaitOptions{}, WaitOptions{}); !errors.Is(err, ErrInvalidOption) {
				t.Errorf("Wait(multiple opts) err = %v, want ErrInvalidOption", err)
			}
		})
	})

	t.Run("out_of_band_store_complete_on_poll_tick", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			store := NewMemoryStore()
			mgr := MustNewManager(store, ManagerConfig{DefaultPollInterval: 100 * time.Millisecond})
			ctx := context.Background()

			op, err := mgr.Start(ctx, StartRequest{OperationID: "wait-poll"})
			if err != nil {
				t.Fatalf("Start() err = %v", err)
			}

			type waitRes struct {
				op  Operation
				err error
			}
			ch := make(chan waitRes, 1)
			go func() {
				res, err := mgr.Wait(ctx, op.Name, WaitOptions{PollInterval: 200 * time.Millisecond})
				ch <- waitRes{op: res, err: err}
			}()

			synctest.Wait()
			time.Sleep(150 * time.Millisecond)
			if _, err := store.Complete(ctx, CompleteRequest{
				Name:       op.Name,
				Response:   EmptyPayload(),
				UpdateTime: time.Now().UTC(),
			}); err != nil {
				t.Fatalf("direct store.Complete() err = %v", err)
			}

			res := <-ch
			if res.err != nil || !res.op.Succeeded() {
				t.Fatalf("Wait(poll) = (%+v, %v), want succeeded", res.op, res.err)
			}
		})
	})

	t.Run("context_timeout_returns_last_snapshot", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			store := NewMemoryStore()
			mgr := MustNewManager(store, ManagerConfig{DefaultPollInterval: 100 * time.Millisecond})
			ctx := context.Background()

			op, err := mgr.Start(ctx, StartRequest{OperationID: "wait-timeout"})
			if err != nil {
				t.Fatalf("Start() err = %v", err)
			}

			waitCtx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
			defer cancel()

			last, err := mgr.Wait(waitCtx, op.Name, WaitOptions{PollInterval: 100 * time.Millisecond})
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("Wait(timeout) err = %v, want context.DeadlineExceeded", err)
			}
			if last.Name != op.Name || last.Done {
				t.Errorf("Wait(timeout) last = %+v, want pending snapshot of %q", last, op.Name)
			}
		})
	})
}

func TestManagerSynctestCancelWakesWorker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := NewMemoryStore()
		mgr := MustNewManager(store)
		ctx := context.Background()

		op, err := mgr.Start(ctx, StartRequest{OperationID: "cancel-worker"})
		if err != nil {
			t.Fatalf("Start() err = %v", err)
		}

		workCtx, stop := mgr.BindContext(ctx, op.Name)
		defer stop()

		workerDone := make(chan error, 1)
		go func() {
			<-workCtx.Done()
			_, failErr := mgr.Fail(ctx, op.Name, aipstatus.MustNew(
				aipstatus.CodeCancelled,
				"Operation cancelled.",
				aipstatus.ErrorInfo{Reason: ReasonOperationCancelled, Domain: DefaultErrorDomain},
			))
			workerDone <- failErr
		}()

		synctest.Wait()

		if err := mgr.Cancel(ctx, op.Name); err != nil {
			t.Fatalf("Cancel() err = %v", err)
		}
		if err := <-workerDone; err != nil {
			t.Fatalf("worker Fail() err = %v", err)
		}

		finalOp, err := mgr.Wait(ctx, op.Name)
		if err != nil {
			t.Fatalf("Wait() err = %v", err)
		}
		if !finalOp.Failed() || !finalOp.Cancelled || aipstatus.CodeOf(finalOp.Error) != aipstatus.CodeCancelled {
			t.Fatalf("finalOp = %+v, want Failed+Cancelled CodeCancelled", finalOp)
		}

		if err := mgr.Cancel(ctx, op.Name); err != nil {
			t.Errorf("default idempotent Cancel(done) err = %v, want nil", err)
		}
	})
}

func TestManagerSynctestTTLExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := NewMemoryStore()
		mgr := MustNewManager(store, ManagerConfig{OperationTTL: time.Hour})
		ctx := context.Background()

		op, err := mgr.Start(ctx, StartRequest{OperationID: "ttl-1"})
		if err != nil {
			t.Fatalf("Start() err = %v", err)
		}
		done, err := mgr.CompletePayload(ctx, op.Name, EmptyPayload())
		if err != nil {
			t.Fatalf("CompletePayload() err = %v", err)
		}
		if done.ExpireTime.IsZero() {
			t.Fatalf("ExpireTime is zero, want non-zero")
		}

		time.Sleep(30 * time.Minute)
		n, err := mgr.Expire(ctx)
		if err != nil || n != 0 || store.Len() != 1 {
			t.Fatalf("Expire(before TTL) = (%d, %v, len=%d), want (0, nil, 1)", n, err, store.Len())
		}

		time.Sleep(30 * time.Minute)
		n, err = mgr.Expire(ctx)
		if err != nil || n != 1 || store.Len() != 0 {
			t.Fatalf("Expire(at TTL) = (%d, %v, len=%d), want (1, nil, 0)", n, err, store.Len())
		}
	})
}

func TestManagerSynctestPreemptExpiration(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := NewMemoryStore()
		mgr := MustNewManager(
			store,
			ManagerConfig{
				ParallelPolicy: ParallelPolicyPreempt,
				OperationTTL:   time.Hour,
			},
		)
		ctx := context.Background()
		target := "publishers/acme/books/preempt-ttl"

		op1, err := mgr.Start(ctx, StartRequest{
			Parent:      "publishers/acme",
			OperationID: "preempt-ttl-1",
			Target:      target,
		})
		if err != nil {
			t.Fatalf("Start(op1) err = %v", err)
		}

		op2, err := mgr.Start(ctx, StartRequest{
			Parent:      "publishers/acme",
			OperationID: "preempt-ttl-2",
			Target:      target,
		})
		if err != nil {
			t.Fatalf("Start(op2) err = %v", err)
		}

		got1, err := mgr.Get(ctx, op1.Name)
		if err != nil {
			t.Fatalf("Get(op1) err = %v", err)
		}
		if !got1.Failed() || got1.ExpireTime.IsZero() {
			t.Fatalf("preempted op1 = %+v, want Failed with non-zero ExpireTime", got1)
		}

		time.Sleep(30 * time.Minute)
		n, err := mgr.Expire(ctx)
		if err != nil || n != 0 || store.Len() != 2 {
			t.Fatalf("Expire(before TTL) = (%d, %v, len=%d), want (0, nil, 2)", n, err, store.Len())
		}

		time.Sleep(30 * time.Minute)
		n, err = mgr.Expire(ctx)
		if err != nil || n != 1 || store.Len() != 1 {
			t.Fatalf("Expire(at TTL) = (%d, %v, len=%d), want (1, nil, 1)", n, err, store.Len())
		}
		if _, err := mgr.Get(ctx, op1.Name); !errors.Is(err, ErrNotFound) {
			t.Errorf("Get(expired op1) err = %v, want ErrNotFound", err)
		}
		if _, err := mgr.Get(ctx, op2.Name); err != nil {
			t.Errorf("Get(active op2) err = %v, want nil", err)
		}
	})
}

func TestManagerWaitersCleanup(t *testing.T) {
	assertNoWaiters := func(t *testing.T, mgr *Manager) {
		t.Helper()
		mgr.mu.Lock()
		n := len(mgr.waiters)
		mgr.mu.Unlock()
		if n != 0 {
			t.Errorf("len(mgr.waiters) = %d, want 0", n)
		}
	}

	t.Run("already_done", func(t *testing.T) {
		store := NewMemoryStore()
		mgr := MustNewManager(store)
		ctx := context.Background()

		op, err := mgr.Start(ctx, StartRequest{OperationID: "done-1"})
		if err != nil {
			t.Fatalf("Start() err = %v", err)
		}
		if _, err := mgr.CompletePayload(ctx, op.Name, EmptyPayload()); err != nil {
			t.Fatalf("CompletePayload() err = %v", err)
		}
		if _, err := mgr.Wait(ctx, op.Name); err != nil {
			t.Fatalf("Wait(already done) err = %v", err)
		}
		assertNoWaiters(t, mgr)
	})

	t.Run("out_of_band_store_complete", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			store := NewMemoryStore()
			mgr := MustNewManager(store, ManagerConfig{DefaultPollInterval: 50 * time.Millisecond})
			ctx := context.Background()

			op, err := mgr.Start(ctx, StartRequest{OperationID: "oob-1"})
			if err != nil {
				t.Fatalf("Start() err = %v", err)
			}

			doneCh := make(chan error, 1)
			go func() {
				_, waitErr := mgr.Wait(ctx, op.Name, WaitOptions{PollInterval: 100 * time.Millisecond})
				doneCh <- waitErr
			}()

			synctest.Wait()
			time.Sleep(50 * time.Millisecond)
			if _, err := store.Complete(ctx, CompleteRequest{
				Name:       op.Name,
				Response:   EmptyPayload(),
				UpdateTime: time.Now().UTC(),
			}); err != nil {
				t.Fatalf("store.Complete() err = %v", err)
			}

			if err := <-doneCh; err != nil {
				t.Fatalf("Wait(oob) err = %v", err)
			}
			assertNoWaiters(t, mgr)
		})
	})

	t.Run("not_found", func(t *testing.T) {
		store := NewMemoryStore()
		mgr := MustNewManager(store)

		if _, err := mgr.Wait(context.Background(), "operations/does-not-exist"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Wait(missing) err = %v, want ErrNotFound", err)
		}
		assertNoWaiters(t, mgr)
	})

	t.Run("context_timeout", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			store := NewMemoryStore()
			mgr := MustNewManager(store, ManagerConfig{DefaultPollInterval: 100 * time.Millisecond})
			ctx := context.Background()

			op, err := mgr.Start(ctx, StartRequest{OperationID: "timeout-1"})
			if err != nil {
				t.Fatalf("Start() err = %v", err)
			}

			waitCtx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
			defer cancel()
			if _, err := mgr.Wait(waitCtx, op.Name, WaitOptions{PollInterval: 100 * time.Millisecond}); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("Wait(timeout) err = %v, want context.DeadlineExceeded", err)
			}
			assertNoWaiters(t, mgr)
		})
	})

	t.Run("concurrent_waiters_refcount", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			store := NewMemoryStore()
			mgr := MustNewManager(store)
			ctx := context.Background()

			op, err := mgr.Start(ctx, StartRequest{OperationID: "shared-wait"})
			if err != nil {
				t.Fatalf("Start() err = %v", err)
			}

			shortCtx, cancelShort := context.WithTimeout(ctx, 50*time.Millisecond)
			defer cancelShort()

			err1 := make(chan error, 1)
			go func() {
				_, e := mgr.Wait(shortCtx, op.Name, WaitOptions{PollInterval: time.Hour})
				err1 <- e
			}()
			err2 := make(chan error, 1)
			go func() {
				_, e := mgr.Wait(ctx, op.Name, WaitOptions{PollInterval: time.Hour})
				err2 <- e
			}()

			synctest.Wait()
			if err := <-err1; !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("waiter 1 err = %v, want context.DeadlineExceeded", err)
			}

			start := time.Now()
			if _, err := mgr.CompletePayload(ctx, op.Name, EmptyPayload()); err != nil {
				t.Fatalf("CompletePayload() err = %v", err)
			}
			if err := <-err2; err != nil {
				t.Fatalf("waiter 2 err = %v, want nil", err)
			}
			if elapsed := time.Since(start); elapsed != 0 {
				t.Errorf("remaining waiter wake took %v, want 0", elapsed)
			}
			assertNoWaiters(t, mgr)
		})
	})
}

func TestManagerBoundClearedOnTerminalState(t *testing.T) {
	assertNoBound := func(t *testing.T, mgr *Manager) {
		t.Helper()
		mgr.mu.Lock()
		n := len(mgr.bound)
		mgr.mu.Unlock()
		if n != 0 {
			t.Errorf("len(mgr.bound) = %d, want 0", n)
		}
	}

	store := NewMemoryStore()
	mgr := MustNewManager(store)
	ctx := context.Background()

	op1, err := mgr.Start(ctx, StartRequest{OperationID: "bound-complete"})
	if err != nil {
		t.Fatalf("Start(op1) err = %v", err)
	}
	workCtx1, stop1 := mgr.BindContext(ctx, op1.Name)

	if _, err := mgr.CompletePayload(ctx, op1.Name, EmptyPayload()); err != nil {
		t.Fatalf("CompletePayload(op1) err = %v", err)
	}
	if workCtx1.Err() != nil {
		t.Errorf("CompletePayload() cancelled bound context: %v", workCtx1.Err())
	}
	assertNoBound(t, mgr)
	stop1()

	op2, err := mgr.Start(ctx, StartRequest{OperationID: "bound-fail"})
	if err != nil {
		t.Fatalf("Start(op2) err = %v", err)
	}
	workCtx2, stop2 := mgr.BindContext(ctx, op2.Name)

	if _, err := mgr.Fail(ctx, op2.Name, errors.New("worker failed")); err != nil {
		t.Fatalf("Fail(op2) err = %v", err)
	}
	if workCtx2.Err() != nil {
		t.Errorf("Fail() cancelled bound context: %v", workCtx2.Err())
	}
	assertNoBound(t, mgr)
	stop2()
}

type failingGetStore struct {
	*MemoryStore
	getErr error
}

func (s *failingGetStore) Get(context.Context, string) (Operation, error) {
	return Operation{}, s.getErr
}

func BenchmarkManagerStartComplete(b *testing.B) {
	store := NewMemoryStore()
	var seq int
	mgr := MustNewManager(store, ManagerConfig{
		IDGenerator: func() string {
			seq++
			return fmt.Sprintf("bench-%d", seq)
		},
	})
	ctx := context.Background()
	resp := EmptyPayload()

	b.ReportAllocs()
	for b.Loop() {
		op, err := mgr.Start(ctx, StartRequest{Parent: "publishers/acme"})
		if err != nil {
			b.Fatal(err)
		}
		if _, err := mgr.CompletePayload(ctx, op.Name, resp); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkManagerStartCompleteDecode(b *testing.B) {
	type book struct {
		Name  string `json:"name"`
		Title string `json:"title"`
	}
	store := NewMemoryStore()
	var seq int
	mgr := MustNewManager(store, ManagerConfig{
		IDGenerator: func() string {
			seq++
			return fmt.Sprintf("bench-%d", seq)
		},
	})
	ctx := context.Background()
	resp := book{Name: "publishers/acme/books/1", Title: "Dune"}

	b.ReportAllocs()
	for b.Loop() {
		op, err := mgr.Start(ctx, StartRequest{Parent: "publishers/acme"})
		if err != nil {
			b.Fatal(err)
		}
		done, err := mgr.Complete(ctx, op.Name, resp)
		if err != nil {
			b.Fatal(err)
		}
		var out book
		if err := mgr.DecodeResponse(done, &out); err != nil {
			b.Fatal(err)
		}
	}
}
