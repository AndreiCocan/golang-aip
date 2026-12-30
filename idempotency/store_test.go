package idempotency

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestStateValidAndString(t *testing.T) {
	tests := []struct {
		state State
		valid bool
		str   string
	}{
		{State(0), false, "STATE(0)"},
		{StateInFlight, true, "IN_FLIGHT"},
		{StateCompleted, true, "COMPLETED"},
		{StateFailed, true, "FAILED"},
		{State(99), false, "STATE(99)"},
	}

	for _, tc := range tests {
		if got := tc.state.Valid(); got != tc.valid {
			t.Errorf("%v.Valid() = %v, want %v", tc.state, got, tc.valid)
		}
		if got := tc.state.String(); got != tc.str {
			t.Errorf("%v.String() = %q, want %q", tc.state, got, tc.str)
		}
	}
}

func TestMemoryStoreZeroValueAndPrune(t *testing.T) {
	var store MemoryStore
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	k1 := RecordKey{Scope: "s", RequestID: NewRequestID()}
	k2 := RecordKey{Scope: "s", RequestID: NewRequestID()}
	k3 := RecordKey{Scope: "s", RequestID: NewRequestID()}

	c1, err := store.Claim(context.Background(), ClaimRequest{
		Key:            k1,
		Now:            now,
		LeaseExpiresAt: now.Add(10 * time.Second),
	})
	if err != nil || !c1.Acquired {
		t.Fatalf("zero-value MemoryStore Claim k1 = (%+v, %v)", c1, err)
	}

	c2, err := store.Claim(context.Background(), ClaimRequest{
		Key:            k2,
		Now:            now,
		LeaseExpiresAt: now.Add(10 * time.Second),
	})
	if err != nil || !c2.Acquired {
		t.Fatalf("Claim k2 = (%+v, %v)", c2, err)
	}
	if err := store.Complete(context.Background(), k2, c2.Token, Outcome{Response: []byte("ok")}, now.Add(time.Minute)); err != nil {
		t.Fatalf("Complete k2 err = %v", err)
	}

	c3, err := store.Claim(context.Background(), ClaimRequest{
		Key:            k3,
		Now:            now,
		LeaseExpiresAt: now.Add(2 * time.Minute),
	})
	if err != nil || !c3.Acquired {
		t.Fatalf("Claim k3 = (%+v, %v)", c3, err)
	}

	if got := store.Len(); got != 3 {
		t.Fatalf("Len() = %d, want 3", got)
	}

	if pruned := store.Prune(now.Add(15 * time.Second)); pruned != 1 {
		t.Errorf("Prune(+15s) = %d, want 1 (expired in-flight lease k1)", pruned)
	}
	if got := store.Len(); got != 2 {
		t.Errorf("Len() after first prune = %d, want 2", got)
	}

	if pruned := store.Prune(now.Add(time.Minute)); pruned != 1 {
		t.Errorf("Prune(+1m) = %d, want 1 (expired completed k2)", pruned)
	}
	if got := store.Len(); got != 1 {
		t.Errorf("Len() after second prune = %d, want 1", got)
	}
}

func TestMemoryStoreNilAndCanceledContext(t *testing.T) {
	var nilStore *MemoryStore
	key := RecordKey{Scope: "s", RequestID: NewRequestID()}

	if _, err := nilStore.Claim(context.Background(), ClaimRequest{Key: key}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("nil Claim err = %v, want ErrInvalidOption", err)
	}
	if err := nilStore.Complete(context.Background(), key, "1", Outcome{}, time.Now()); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("nil Complete err = %v, want ErrInvalidOption", err)
	}
	if err := nilStore.Release(context.Background(), key, "1"); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("nil Release err = %v, want ErrInvalidOption", err)
	}
	if nilStore.Len() != 0 || nilStore.Prune(time.Now()) != 0 {
		t.Errorf("nil Len/Prune should return 0")
	}

	store := NewMemoryStore()
	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := store.Claim(canceled, ClaimRequest{Key: key}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled Claim err = %v, want context.Canceled", err)
	}
	if err := store.Complete(canceled, key, "1", Outcome{}, time.Now()); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled Complete err = %v, want context.Canceled", err)
	}
	if err := store.Release(canceled, key, "1"); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled Release err = %v, want context.Canceled", err)
	}

	var nilCtx context.Context
	if _, err := store.Claim(nilCtx, ClaimRequest{Key: key}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("nil ctx Claim err = %v, want ErrInvalidOption", err)
	}
	if err := store.Complete(nilCtx, key, "1", Outcome{}, time.Now()); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("nil ctx Complete err = %v, want ErrInvalidOption", err)
	}
	if err := store.Release(nilCtx, key, "1"); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("nil ctx Release err = %v, want ErrInvalidOption", err)
	}
}

func BenchmarkMemoryStoreClaimComplete(b *testing.B) {
	store := NewMemoryStore()
	ctx := context.Background()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	reqID := NewRequestID()
	key := RecordKey{Scope: "books.create", RequestID: reqID}
	fp := HashFingerprint([]byte("payload"))
	resp := []byte(`{"name":"books/1"}`)

	b.ReportAllocs()
	for b.Loop() {
		claim, err := store.Claim(ctx, ClaimRequest{
			Key:            key,
			Fingerprint:    fp,
			Now:            now,
			LeaseExpiresAt: now.Add(30 * time.Second),
		})
		if err != nil {
			b.Fatal(err)
		}
		if claim.Acquired {
			if err := store.Complete(ctx, key, claim.Token, Outcome{Response: resp}, now.Add(time.Hour)); err != nil {
				b.Fatal(err)
			}
		}
	}
}
