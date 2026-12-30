package lro

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/pagination"
)

func TestParallelPolicyStringAndValid(t *testing.T) {
	tests := []struct {
		policy ParallelPolicy
		valid  bool
		str    string
	}{
		{policy: ParallelPolicyUnspecified, valid: false, str: "UNSPECIFIED"},
		{policy: ParallelPolicyReject, valid: true, str: "REJECT"},
		{policy: ParallelPolicyAllow, valid: true, str: "ALLOW"},
		{policy: ParallelPolicyQueue, valid: true, str: "QUEUE"},
		{policy: ParallelPolicyPreempt, valid: true, str: "PREEMPT"},
		{policy: ParallelPolicy(99), valid: false, str: "PARALLEL_POLICY(99)"},
	}
	for _, tc := range tests {
		if tc.policy.Valid() != tc.valid {
			t.Errorf("%v.Valid() = %v, want %v", tc.policy, tc.policy.Valid(), tc.valid)
		}
		if tc.policy.String() != tc.str {
			t.Errorf("%v.String() = %q, want %q", tc.policy, tc.policy.String(), tc.str)
		}
	}
}

func TestMemoryStoreZeroValueAndGuards(t *testing.T) {
	var zero MemoryStore
	ctx := context.Background()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.FixedZone("EST", -5*3600))

	if zero.Len() != 0 {
		t.Fatalf("zero.Len() = %d, want 0", zero.Len())
	}
	res, err := zero.Create(ctx, CreateRequest{
		Operation: Operation{
			Name:       "operations/zero-1",
			CreateTime: now,
			UpdateTime: now,
		},
	})
	if err != nil {
		t.Fatalf("zero.Create() err = %v", err)
	}
	if res.Operation.CreateTime.Location() != time.UTC {
		t.Errorf("CreateTime location = %v, want UTC", res.Operation.CreateTime.Location())
	}
	if zero.Len() != 1 {
		t.Errorf("zero.Len() = %d, want 1", zero.Len())
	}

	var nilStore *MemoryStore
	if nilStore.Len() != 0 {
		t.Errorf("nilStore.Len() = %d, want 0", nilStore.Len())
	}
	if _, err := nilStore.Get(ctx, "operations/x"); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("nilStore.Get() err = %v, want ErrInvalidOption", err)
	}

	var nilCtx context.Context
	if _, err := zero.Get(nilCtx, "operations/zero-1"); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("Get(nil ctx) err = %v, want ErrInvalidOption", err)
	}

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := zero.Get(canceledCtx, "operations/zero-1"); !errors.Is(err, context.Canceled) {
		t.Errorf("Get(canceled) err = %v, want context.Canceled", err)
	}
	if _, err := zero.Create(canceledCtx, CreateRequest{}); !errors.Is(err, context.Canceled) {
		t.Errorf("Create(canceled) err = %v, want context.Canceled", err)
	}
	if _, err := zero.UpdateMetadata(canceledCtx, "operations/zero-1", nil, now); !errors.Is(err, context.Canceled) {
		t.Errorf("UpdateMetadata(canceled) err = %v, want context.Canceled", err)
	}
	if _, err := zero.Complete(canceledCtx, CompleteRequest{Name: "operations/zero-1", Response: EmptyPayload()}); !errors.Is(err, context.Canceled) {
		t.Errorf("Complete(canceled) err = %v, want context.Canceled", err)
	}
	if _, err := zero.Cancel(canceledCtx, "operations/zero-1", now); !errors.Is(err, context.Canceled) {
		t.Errorf("Cancel(canceled) err = %v, want context.Canceled", err)
	}
	if err := zero.Delete(canceledCtx, "operations/zero-1"); !errors.Is(err, context.Canceled) {
		t.Errorf("Delete(canceled) err = %v, want context.Canceled", err)
	}
	if _, err := zero.List(canceledCtx, StoreListRequest{}); !errors.Is(err, context.Canceled) {
		t.Errorf("List(canceled) err = %v, want context.Canceled", err)
	}
	if _, err := zero.DeleteExpired(canceledCtx, now); !errors.Is(err, context.Canceled) {
		t.Errorf("DeleteExpired(canceled) err = %v, want context.Canceled", err)
	}
}

func TestMemoryStoreValidationErrors(t *testing.T) {
	store := NewMemoryStore()
	ctx := context.Background()
	base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	if _, err := store.Create(ctx, CreateRequest{
		Operation:      Operation{Name: "operations/op-1"},
		ParallelPolicy: ParallelPolicy(99),
	}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("Create(invalid policy) err = %v, want ErrInvalidOption", err)
	}

	if _, err := store.Create(ctx, CreateRequest{
		Operation: Operation{Name: "", Done: true, Response: EmptyPayload()},
	}); !errors.Is(err, ErrInvalidOperationName) {
		t.Errorf("Create(empty name) err = %v, want ErrInvalidOperationName", err)
	}

	if _, err := store.Create(ctx, CreateRequest{
		Operation: Operation{Name: "operations/op-1", CreateTime: base, UpdateTime: base},
	}); err != nil {
		t.Fatalf("seed Create err = %v", err)
	}

	if _, err := store.Create(ctx, CreateRequest{
		Operation: Operation{
			Name:       "operations/op-preempt-seed",
			Target:     "publishers/acme/books/preempt-bad-exp",
			CreateTime: base,
			UpdateTime: base,
		},
	}); err != nil {
		t.Fatalf("seed preempt Create err = %v", err)
	}
	if _, err := store.Create(ctx, CreateRequest{
		Operation: Operation{
			Name:       "operations/op-preempt-bad",
			Target:     "publishers/acme/books/preempt-bad-exp",
			CreateTime: base.Add(time.Second),
			UpdateTime: base.Add(time.Second),
		},
		ParallelPolicy:    ParallelPolicyPreempt,
		PreemptExpireTime: base.Add(-time.Second),
	}); !errors.Is(err, ErrInvalidOperation) {
		t.Errorf("Create(preempt expire before create) err = %v, want ErrInvalidOperation", err)
	}
	if seed, err := store.Get(ctx, "operations/op-preempt-seed"); err != nil || seed.Done {
		t.Errorf("seed op after failed preempt = (%+v, %v), want still active", seed, err)
	}
	if _, err := store.Get(ctx, "operations/op-preempt-bad"); !errors.Is(err, ErrNotFound) {
		t.Errorf("failed preempt op Get() err = %v, want ErrNotFound", err)
	}

	if _, err := store.UpdateMetadata(ctx, "operations/op-1", &Payload{TypeURL: "bad"}, base); !errors.Is(err, ErrInvalidPayload) {
		t.Errorf("UpdateMetadata(bad payload) err = %v, want ErrInvalidPayload", err)
	}
	if _, err := store.UpdateMetadata(ctx, "operations/op-1", nil, base.Add(-time.Second)); !errors.Is(err, ErrInvalidOperation) {
		t.Errorf("UpdateMetadata(earlier time) err = %v, want ErrInvalidOperation", err)
	}

	if _, err := store.Complete(ctx, CompleteRequest{Name: "operations/op-1"}); !errors.Is(err, ErrInvalidOperation) {
		t.Errorf("Complete(neither) err = %v, want ErrInvalidOperation", err)
	}
	if _, err := store.Complete(ctx, CompleteRequest{
		Name:     "operations/op-1",
		Response: EmptyPayload(),
		Error:    aipstatus.MustNew(aipstatus.CodeInternal, "boom", aipstatus.ErrorInfo{Reason: "BOOM_ERR", Domain: DefaultErrorDomain}),
	}); !errors.Is(err, ErrInvalidOperation) {
		t.Errorf("Complete(both) err = %v, want ErrInvalidOperation", err)
	}
	if _, err := store.Complete(ctx, CompleteRequest{
		Name:  "operations/op-1",
		Error: &aipstatus.Error{},
	}); !errors.Is(err, ErrInvalidOperation) {
		t.Errorf("Complete(CodeOK error) err = %v, want ErrInvalidOperation", err)
	}
	if _, err := store.Complete(ctx, CompleteRequest{
		Name:     "operations/op-1",
		Response: &Payload{TypeURL: "bad"},
	}); !errors.Is(err, ErrInvalidPayload) {
		t.Errorf("Complete(bad response) err = %v, want ErrInvalidPayload", err)
	}
	if _, err := store.Complete(ctx, CompleteRequest{
		Name:     "operations/op-1",
		Response: EmptyPayload(),
		Metadata: &Payload{TypeURL: "bad"},
	}); !errors.Is(err, ErrInvalidPayload) {
		t.Errorf("Complete(bad metadata) err = %v, want ErrInvalidPayload", err)
	}
	if _, err := store.Complete(ctx, CompleteRequest{
		Name:       "operations/op-1",
		Response:   EmptyPayload(),
		UpdateTime: base.Add(-time.Second),
	}); !errors.Is(err, ErrInvalidOperation) {
		t.Errorf("Complete(update before create) err = %v, want ErrInvalidOperation", err)
	}
	if _, err := store.Complete(ctx, CompleteRequest{
		Name:       "operations/op-1",
		Response:   EmptyPayload(),
		ExpireTime: base.Add(-time.Second),
	}); !errors.Is(err, ErrInvalidOperation) {
		t.Errorf("Complete(expire before create) err = %v, want ErrInvalidOperation", err)
	}

	if _, err := store.Cancel(ctx, "operations/op-1", base.Add(-time.Second)); !errors.Is(err, ErrInvalidOperation) {
		t.Errorf("Cancel(update before create) err = %v, want ErrInvalidOperation", err)
	}
	if _, err := store.Cancel(ctx, "operations/missing", base); !errors.Is(err, ErrNotFound) {
		t.Errorf("Cancel(missing) err = %v, want ErrNotFound", err)
	}

	if _, err := store.List(ctx, StoreListRequest{Limit: -1}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("List(negative limit) err = %v, want ErrInvalidOption", err)
	}
	badLenCursor := &pagination.Cursor{Keys: []pagination.KeyValue{pagination.TimeKey(base)}}
	if _, err := store.List(ctx, StoreListRequest{After: badLenCursor}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("List(1-key cursor) err = %v, want ErrInvalidOption", err)
	}
	badKindCursor := &pagination.Cursor{Keys: []pagination.KeyValue{pagination.StringKey("a"), pagination.StringKey("b")}}
	if _, err := store.List(ctx, StoreListRequest{After: badKindCursor}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("List(wrong kind cursor) err = %v, want ErrInvalidOption", err)
	}

	if _, err := store.DeleteExpired(ctx, time.Time{}); err != nil {
		t.Errorf("DeleteExpired(zero cutoff) err = %v, want nil", err)
	}
}

func BenchmarkMemoryStoreCreateGetComplete(b *testing.B) {
	store := NewMemoryStore()
	ctx := context.Background()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	resp := EmptyPayload()

	b.ReportAllocs()
	var i int
	for b.Loop() {
		i++
		name := fmt.Sprintf("operations/bench-%d", i)
		if _, err := store.Create(ctx, CreateRequest{
			Operation: Operation{
				Name:       name,
				CreateTime: now,
				UpdateTime: now,
			},
		}); err != nil {
			b.Fatal(err)
		}
		if _, err := store.Get(ctx, name); err != nil {
			b.Fatal(err)
		}
		if _, err := store.Complete(ctx, CompleteRequest{
			Name:       name,
			Response:   resp,
			UpdateTime: now.Add(time.Second),
		}); err != nil {
			b.Fatal(err)
		}
	}
}
