// Package idempotencytest provides a reusable conformance test suite for
// implementations of [idempotency.Store].
package idempotencytest

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"sync"
	"testing"
	"time"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/idempotency"
)

// RunStoreConformance runs the standard [idempotency.Store] conformance suite against
// fresh store instances produced by newStore. It verifies fresh claims, concurrent
// in-flight deduplication, completion and replay, failure persistence, lease release
// and reclaim, expired completed-record and in-flight-lease takeover, stale-token
// completion fencing ([idempotency.ErrLeaseLost]), stale-token release no-op behavior,
// scope isolation, and defensive cloning of mutable slices and maps.
func RunStoreConformance(t *testing.T, newStore func(t *testing.T) idempotency.Store) {
	t.Helper()
	if newStore == nil {
		t.Fatal("idempotencytest: newStore factory must not be nil")
	}

	baseTime := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	t.Run("FreshClaim", func(t *testing.T) {
		testFreshClaim(t, newStore(t), baseTime)
	})
	t.Run("ConcurrentDuplicateInFlight", func(t *testing.T) {
		testConcurrentDuplicateInFlight(t, newStore(t), baseTime)
	})
	t.Run("CompleteAndReplay", func(t *testing.T) {
		testCompleteAndReplay(t, newStore(t), baseTime)
	})
	t.Run("FailurePersistence", func(t *testing.T) {
		testFailurePersistence(t, newStore(t), baseTime)
	})
	t.Run("ReleaseAndReclaim", func(t *testing.T) {
		testReleaseAndReclaim(t, newStore(t), baseTime)
	})
	t.Run("ExpiredCompletedTakeover", func(t *testing.T) {
		testExpiredCompletedTakeover(t, newStore(t), baseTime)
	})
	t.Run("ExpiredLeaseTakeover", func(t *testing.T) {
		testExpiredLeaseTakeover(t, newStore(t), baseTime)
	})
	t.Run("StaleTokenCompleteFencing", func(t *testing.T) {
		testStaleTokenCompleteFencing(t, newStore(t), baseTime)
	})
	t.Run("StaleTokenReleaseNoOp", func(t *testing.T) {
		testStaleTokenReleaseNoOp(t, newStore(t), baseTime)
	})
	t.Run("ScopeIsolation", func(t *testing.T) {
		testScopeIsolation(t, newStore(t), baseTime)
	})
	t.Run("DefensiveCloning", func(t *testing.T) {
		testDefensiveCloning(t, newStore(t), baseTime)
	})
}

func testFreshClaim(t *testing.T, store idempotency.Store, baseTime time.Time) {
	t.Helper()
	key := idempotency.RecordKey{Scope: "books.create", RequestID: idempotency.NewRequestID()}
	fp := idempotency.HashFingerprint([]byte("payload"))
	leaseExp := baseTime.Add(30 * time.Second)

	res, err := store.Claim(context.Background(), idempotency.ClaimRequest{
		Key:            key,
		Fingerprint:    fp,
		Now:            baseTime,
		LeaseExpiresAt: leaseExp,
	})
	if err != nil {
		t.Fatalf("Claim() err = %v", err)
	}
	if !res.Acquired {
		t.Fatalf("Claim().Acquired = false, want true")
	}
	if res.Token == "" {
		t.Errorf("Claim().Token is empty, want non-empty lease token")
	}
	if res.Record.Key != key {
		t.Errorf("Record.Key = %+v, want %+v", res.Record.Key, key)
	}
	if res.Record.State != idempotency.StateInFlight {
		t.Errorf("Record.State = %v, want IN_FLIGHT", res.Record.State)
	}
	if !bytes.Equal(res.Record.Fingerprint, fp) {
		t.Errorf("Record.Fingerprint = %x, want %x", res.Record.Fingerprint, fp)
	}
	if !res.Record.LeaseExpiresAt.Equal(leaseExp) {
		t.Errorf("Record.LeaseExpiresAt = %v, want %v", res.Record.LeaseExpiresAt, leaseExp)
	}
}

func testConcurrentDuplicateInFlight(t *testing.T, store idempotency.Store, baseTime time.Time) {
	t.Helper()
	key := idempotency.RecordKey{Scope: "books.create", RequestID: idempotency.NewRequestID()}
	fp := idempotency.HashFingerprint([]byte("concurrent"))

	const workers = 16
	start := make(chan struct{})
	results := make(chan idempotency.ClaimResult, workers)
	errs := make(chan error, workers)

	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			<-start
			res, err := store.Claim(context.Background(), idempotency.ClaimRequest{
				Key:            key,
				Fingerprint:    fp,
				Now:            baseTime,
				LeaseExpiresAt: baseTime.Add(30 * time.Second),
			})
			if err != nil {
				errs <- err
				return
			}
			results <- res
		})
	}
	close(start)
	wg.Wait()
	close(results)
	close(errs)

	for err := range errs {
		t.Fatalf("concurrent Claim() err = %v", err)
	}
	acquired := 0
	for res := range results {
		if res.Acquired {
			acquired++
		} else if res.Record.State != idempotency.StateInFlight {
			t.Errorf("non-acquiring claim saw state %v, want IN_FLIGHT", res.Record.State)
		}
	}
	if acquired != 1 {
		t.Fatalf("acquired count = %d, want 1", acquired)
	}
}

func testCompleteAndReplay(t *testing.T, store idempotency.Store, baseTime time.Time) {
	t.Helper()
	key := idempotency.RecordKey{Scope: "books.create", RequestID: idempotency.NewRequestID()}
	fp := idempotency.HashFingerprint([]byte("complete"))
	expiresAt := baseTime.Add(24 * time.Hour)

	claim, err := store.Claim(context.Background(), idempotency.ClaimRequest{
		Key:            key,
		Fingerprint:    fp,
		Now:            baseTime,
		LeaseExpiresAt: baseTime.Add(30 * time.Second),
	})
	if err != nil || !claim.Acquired {
		t.Fatalf("Claim() = (%+v, %v), want acquired", claim, err)
	}

	wantResp := []byte(`{"name":"books/1"}`)
	if err := store.Complete(context.Background(), key, claim.Token, idempotency.Outcome{Response: wantResp}, expiresAt); err != nil {
		t.Fatalf("Complete() err = %v", err)
	}

	replay, err := store.Claim(context.Background(), idempotency.ClaimRequest{
		Key:            key,
		Fingerprint:    fp,
		Now:            baseTime.Add(time.Minute),
		LeaseExpiresAt: baseTime.Add(time.Minute + 30*time.Second),
	})
	if err != nil {
		t.Fatalf("replay Claim() err = %v", err)
	}
	if replay.Acquired {
		t.Fatalf("replay Claim().Acquired = true, want false")
	}
	if replay.Record.State != idempotency.StateCompleted {
		t.Errorf("replay State = %v, want COMPLETED", replay.Record.State)
	}
	if !bytes.Equal(replay.Record.Outcome.Response, wantResp) {
		t.Errorf("replay Response = %q, want %q", replay.Record.Outcome.Response, wantResp)
	}
	if replay.Record.Outcome.Failure != nil {
		t.Errorf("replay Failure = %+v, want nil", replay.Record.Outcome.Failure)
	}
	if !replay.Record.ExpiresAt.Equal(expiresAt) {
		t.Errorf("replay ExpiresAt = %v, want %v", replay.Record.ExpiresAt, expiresAt)
	}
}

func testFailurePersistence(t *testing.T, store idempotency.Store, baseTime time.Time) {
	t.Helper()
	key := idempotency.RecordKey{Scope: "books.create", RequestID: idempotency.NewRequestID()}
	expiresAt := baseTime.Add(time.Hour)

	claim, err := store.Claim(context.Background(), idempotency.ClaimRequest{
		Key:            key,
		Now:            baseTime,
		LeaseExpiresAt: baseTime.Add(30 * time.Second),
	})
	if err != nil || !claim.Acquired {
		t.Fatalf("Claim() = (%+v, %v), want acquired", claim, err)
	}

	wantErr := &idempotency.StoredError{
		Code:    aipstatus.CodeAlreadyExists,
		Message: "Book already exists.",
		Info: aipstatus.ErrorInfo{
			Reason:   "BOOK_ALREADY_EXISTS",
			Domain:   "example.com/books",
			Metadata: map[string]string{"book": "books/1"},
		},
	}
	if err := store.Complete(context.Background(), key, claim.Token, idempotency.Outcome{Failure: wantErr}, expiresAt); err != nil {
		t.Fatalf("Complete(failure) err = %v", err)
	}

	replay, err := store.Claim(context.Background(), idempotency.ClaimRequest{
		Key:            key,
		Now:            baseTime.Add(time.Minute),
		LeaseExpiresAt: baseTime.Add(time.Minute + 30*time.Second),
	})
	if err != nil || replay.Acquired {
		t.Fatalf("replay Claim() = (%+v, %v), want non-acquired", replay, err)
	}
	if replay.Record.State != idempotency.StateFailed {
		t.Fatalf("replay State = %v, want FAILED", replay.Record.State)
	}
	got := replay.Record.Outcome.Failure
	if got == nil {
		t.Fatalf("replay Failure = nil, want %+v", wantErr)
	}
	if got.Code != wantErr.Code || got.Message != wantErr.Message || got.Info.Reason != wantErr.Info.Reason || got.Info.Domain != wantErr.Info.Domain || !maps.Equal(got.Info.Metadata, wantErr.Info.Metadata) {
		t.Errorf("replay Failure = %+v, want %+v", got, wantErr)
	}
}

func testReleaseAndReclaim(t *testing.T, store idempotency.Store, baseTime time.Time) {
	t.Helper()
	key := idempotency.RecordKey{Scope: "books.create", RequestID: idempotency.NewRequestID()}

	first, err := store.Claim(context.Background(), idempotency.ClaimRequest{
		Key:            key,
		Now:            baseTime,
		LeaseExpiresAt: baseTime.Add(30 * time.Second),
	})
	if err != nil || !first.Acquired {
		t.Fatalf("first Claim() = (%+v, %v), want acquired", first, err)
	}
	if err := store.Release(context.Background(), key, first.Token); err != nil {
		t.Fatalf("Release() err = %v", err)
	}

	second, err := store.Claim(context.Background(), idempotency.ClaimRequest{
		Key:            key,
		Now:            baseTime.Add(time.Second),
		LeaseExpiresAt: baseTime.Add(31 * time.Second),
	})
	if err != nil || !second.Acquired {
		t.Fatalf("second Claim() = (%+v, %v), want acquired", second, err)
	}
	if second.Token == "" || second.Token == first.Token {
		t.Errorf("second Token = %q, want distinct non-empty token from %q", second.Token, first.Token)
	}
}

func testExpiredCompletedTakeover(t *testing.T, store idempotency.Store, baseTime time.Time) {
	t.Helper()
	key := idempotency.RecordKey{Scope: "books.create", RequestID: idempotency.NewRequestID()}
	expiresAt := baseTime.Add(time.Hour)

	first, err := store.Claim(context.Background(), idempotency.ClaimRequest{
		Key:            key,
		Fingerprint:    []byte("v1"),
		Now:            baseTime,
		LeaseExpiresAt: baseTime.Add(30 * time.Second),
	})
	if err != nil || !first.Acquired {
		t.Fatalf("first Claim() = (%+v, %v), want acquired", first, err)
	}
	if err := store.Complete(context.Background(), key, first.Token, idempotency.Outcome{Response: []byte("r1")}, expiresAt); err != nil {
		t.Fatalf("Complete() err = %v", err)
	}

	takeover, err := store.Claim(context.Background(), idempotency.ClaimRequest{
		Key:            key,
		Fingerprint:    []byte("v2"),
		Now:            expiresAt,
		LeaseExpiresAt: expiresAt.Add(30 * time.Second),
	})
	if err != nil || !takeover.Acquired {
		t.Fatalf("takeover Claim() at expiry = (%+v, %v), want acquired", takeover, err)
	}
	if takeover.Record.State != idempotency.StateInFlight {
		t.Errorf("takeover State = %v, want IN_FLIGHT", takeover.Record.State)
	}
	if !bytes.Equal(takeover.Record.Fingerprint, []byte("v2")) {
		t.Errorf("takeover Fingerprint = %q, want %q", takeover.Record.Fingerprint, "v2")
	}
}

func testExpiredLeaseTakeover(t *testing.T, store idempotency.Store, baseTime time.Time) {
	t.Helper()
	key := idempotency.RecordKey{Scope: "books.create", RequestID: idempotency.NewRequestID()}
	leaseExp := baseTime.Add(30 * time.Second)

	first, err := store.Claim(context.Background(), idempotency.ClaimRequest{
		Key:            key,
		Now:            baseTime,
		LeaseExpiresAt: leaseExp,
	})
	if err != nil || !first.Acquired {
		t.Fatalf("first Claim() = (%+v, %v), want acquired", first, err)
	}

	takeover, err := store.Claim(context.Background(), idempotency.ClaimRequest{
		Key:            key,
		Now:            leaseExp,
		LeaseExpiresAt: leaseExp.Add(30 * time.Second),
	})
	if err != nil || !takeover.Acquired {
		t.Fatalf("takeover Claim() at lease expiry = (%+v, %v), want acquired", takeover, err)
	}
	if takeover.Token == first.Token {
		t.Errorf("takeover Token = %q, want distinct token from %q", takeover.Token, first.Token)
	}
}

func testStaleTokenCompleteFencing(t *testing.T, store idempotency.Store, baseTime time.Time) {
	t.Helper()
	key := idempotency.RecordKey{Scope: "books.create", RequestID: idempotency.NewRequestID()}
	leaseExp := baseTime.Add(30 * time.Second)

	if err := store.Complete(context.Background(), key, "nonexistent", idempotency.Outcome{Response: []byte("x")}, baseTime.Add(time.Hour)); !errors.Is(err, idempotency.ErrLeaseLost) {
		t.Errorf("Complete(missing key) err = %v, want ErrLeaseLost", err)
	}

	first, err := store.Claim(context.Background(), idempotency.ClaimRequest{
		Key:            key,
		Now:            baseTime,
		LeaseExpiresAt: leaseExp,
	})
	if err != nil || !first.Acquired {
		t.Fatalf("first Claim() = (%+v, %v), want acquired", first, err)
	}

	second, err := store.Claim(context.Background(), idempotency.ClaimRequest{
		Key:            key,
		Now:            leaseExp.Add(time.Second),
		LeaseExpiresAt: leaseExp.Add(31 * time.Second),
	})
	if err != nil || !second.Acquired {
		t.Fatalf("second Claim() = (%+v, %v), want acquired", second, err)
	}

	if err := store.Complete(context.Background(), key, first.Token, idempotency.Outcome{Response: []byte("stale")}, baseTime.Add(time.Hour)); !errors.Is(err, idempotency.ErrLeaseLost) {
		t.Errorf("Complete(stale token) err = %v, want ErrLeaseLost", err)
	}

	if err := store.Complete(context.Background(), key, second.Token, idempotency.Outcome{Response: []byte("winner")}, baseTime.Add(time.Hour)); err != nil {
		t.Fatalf("Complete(current token) err = %v", err)
	}

	if err := store.Complete(context.Background(), key, second.Token, idempotency.Outcome{Response: []byte("double")}, baseTime.Add(time.Hour)); !errors.Is(err, idempotency.ErrLeaseLost) {
		t.Errorf("Complete(already completed) err = %v, want ErrLeaseLost", err)
	}

	replay, err := store.Claim(context.Background(), idempotency.ClaimRequest{
		Key:            key,
		Now:            leaseExp.Add(2 * time.Second),
		LeaseExpiresAt: leaseExp.Add(32 * time.Second),
	})
	if err != nil || replay.Acquired {
		t.Fatalf("replay Claim() = (%+v, %v), want non-acquired", replay, err)
	}
	if !bytes.Equal(replay.Record.Outcome.Response, []byte("winner")) {
		t.Errorf("replay Response = %q, want %q", replay.Record.Outcome.Response, "winner")
	}
}

func testStaleTokenReleaseNoOp(t *testing.T, store idempotency.Store, baseTime time.Time) {
	t.Helper()
	key := idempotency.RecordKey{Scope: "books.create", RequestID: idempotency.NewRequestID()}

	if err := store.Release(context.Background(), key, "missing"); err != nil {
		t.Fatalf("Release(missing) err = %v, want nil", err)
	}

	claim, err := store.Claim(context.Background(), idempotency.ClaimRequest{
		Key:            key,
		Now:            baseTime,
		LeaseExpiresAt: baseTime.Add(30 * time.Second),
	})
	if err != nil || !claim.Acquired {
		t.Fatalf("Claim() = (%+v, %v), want acquired", claim, err)
	}

	if err := store.Release(context.Background(), key, "wrong-token"); err != nil {
		t.Fatalf("Release(wrong token) err = %v, want nil", err)
	}

	dup, err := store.Claim(context.Background(), idempotency.ClaimRequest{
		Key:            key,
		Now:            baseTime.Add(time.Second),
		LeaseExpiresAt: baseTime.Add(31 * time.Second),
	})
	if err != nil || dup.Acquired || dup.Record.State != idempotency.StateInFlight {
		t.Fatalf("stale Release deleted active lease: dup = (%+v, %v)", dup, err)
	}

	if err := store.Complete(context.Background(), key, claim.Token, idempotency.Outcome{Response: []byte("done")}, baseTime.Add(time.Hour)); err != nil {
		t.Fatalf("Complete() err = %v", err)
	}
	if err := store.Release(context.Background(), key, claim.Token); err != nil {
		t.Fatalf("Release(completed) err = %v, want nil", err)
	}

	replay, err := store.Claim(context.Background(), idempotency.ClaimRequest{
		Key:            key,
		Now:            baseTime.Add(2 * time.Second),
		LeaseExpiresAt: baseTime.Add(32 * time.Second),
	})
	if err != nil || replay.Acquired || replay.Record.State != idempotency.StateCompleted {
		t.Fatalf("Release on completed record altered state: replay = (%+v, %v)", replay, err)
	}
}

func testScopeIsolation(t *testing.T, store idempotency.Store, baseTime time.Time) {
	t.Helper()
	reqID := idempotency.NewRequestID()
	keyA := idempotency.RecordKey{Scope: "books.create", RequestID: reqID}
	keyB := idempotency.RecordKey{Scope: "authors.create", RequestID: reqID}

	claimA, err := store.Claim(context.Background(), idempotency.ClaimRequest{
		Key:            keyA,
		Now:            baseTime,
		LeaseExpiresAt: baseTime.Add(30 * time.Second),
	})
	if err != nil || !claimA.Acquired {
		t.Fatalf("Claim(scope A) = (%+v, %v), want acquired", claimA, err)
	}
	claimB, err := store.Claim(context.Background(), idempotency.ClaimRequest{
		Key:            keyB,
		Now:            baseTime,
		LeaseExpiresAt: baseTime.Add(30 * time.Second),
	})
	if err != nil || !claimB.Acquired {
		t.Fatalf("Claim(scope B) = (%+v, %v), want acquired", claimB, err)
	}

	if err := store.Complete(context.Background(), keyA, claimA.Token, idempotency.Outcome{Response: []byte("A")}, baseTime.Add(time.Hour)); err != nil {
		t.Fatalf("Complete(scope A) err = %v", err)
	}
	if err := store.Release(context.Background(), keyB, claimB.Token); err != nil {
		t.Fatalf("Release(scope B) err = %v", err)
	}

	replayA, err := store.Claim(context.Background(), idempotency.ClaimRequest{
		Key:            keyA,
		Now:            baseTime.Add(time.Second),
		LeaseExpiresAt: baseTime.Add(31 * time.Second),
	})
	if err != nil || replayA.Acquired || !bytes.Equal(replayA.Record.Outcome.Response, []byte("A")) {
		t.Fatalf("scope A affected by scope B release: (%+v, %v)", replayA, err)
	}
}

func testDefensiveCloning(t *testing.T, store idempotency.Store, baseTime time.Time) {
	t.Helper()
	testResponseDefensiveCloning(t, store, baseTime)
	testFailureDefensiveCloning(t, store, baseTime)
}

func testResponseDefensiveCloning(t *testing.T, store idempotency.Store, baseTime time.Time) {
	t.Helper()
	key := idempotency.RecordKey{Scope: "books.create", RequestID: idempotency.NewRequestID()}
	fp := []byte("fp-original")

	claim, err := store.Claim(context.Background(), idempotency.ClaimRequest{
		Key:            key,
		Fingerprint:    fp,
		Now:            baseTime,
		LeaseExpiresAt: baseTime.Add(30 * time.Second),
	})
	if err != nil || !claim.Acquired {
		t.Fatalf("Claim() = (%+v, %v), want acquired", claim, err)
	}
	fp[0] = 'X'
	claim.Record.Fingerprint[1] = 'Y'

	resp := []byte("resp-original")
	if err := store.Complete(context.Background(), key, claim.Token, idempotency.Outcome{Response: resp}, baseTime.Add(time.Hour)); err != nil {
		t.Fatalf("Complete() err = %v", err)
	}
	resp[0] = 'Z'

	replay1, err := store.Claim(context.Background(), idempotency.ClaimRequest{
		Key:            key,
		Now:            baseTime.Add(time.Second),
		LeaseExpiresAt: baseTime.Add(31 * time.Second),
	})
	if err != nil || replay1.Acquired {
		t.Fatalf("replay1 Claim() = (%+v, %v)", replay1, err)
	}
	if !bytes.Equal(replay1.Record.Fingerprint, []byte("fp-original")) {
		t.Errorf("stored Fingerprint mutated: got %q", replay1.Record.Fingerprint)
	}
	if !bytes.Equal(replay1.Record.Outcome.Response, []byte("resp-original")) {
		t.Errorf("stored Response mutated: got %q", replay1.Record.Outcome.Response)
	}
	replay1.Record.Outcome.Response[0] = 'Q'

	replay2, err := store.Claim(context.Background(), idempotency.ClaimRequest{
		Key:            key,
		Now:            baseTime.Add(2 * time.Second),
		LeaseExpiresAt: baseTime.Add(32 * time.Second),
	})
	if err != nil || replay2.Acquired {
		t.Fatalf("replay2 Claim() = (%+v, %v)", replay2, err)
	}
	if !bytes.Equal(replay2.Record.Outcome.Response, []byte("resp-original")) {
		t.Errorf("replay1 mutation leaked into store: got %q", replay2.Record.Outcome.Response)
	}
}

func testFailureDefensiveCloning(t *testing.T, store idempotency.Store, baseTime time.Time) {
	t.Helper()
	failKey := idempotency.RecordKey{Scope: "books.fail", RequestID: idempotency.NewRequestID()}
	fClaim, err := store.Claim(context.Background(), idempotency.ClaimRequest{
		Key:            failKey,
		Now:            baseTime,
		LeaseExpiresAt: baseTime.Add(30 * time.Second),
	})
	if err != nil || !fClaim.Acquired {
		t.Fatalf("fail Claim() = (%+v, %v)", fClaim, err)
	}
	meta := map[string]string{"book": "books/1"}
	se := &idempotency.StoredError{
		Code:    aipstatus.CodeAlreadyExists,
		Message: "Exists.",
		Info: aipstatus.ErrorInfo{
			Reason:   "ALREADY_EXISTS",
			Domain:   "example.com/books",
			Metadata: meta,
		},
	}
	if err := store.Complete(context.Background(), failKey, fClaim.Token, idempotency.Outcome{Failure: se}, baseTime.Add(time.Hour)); err != nil {
		t.Fatalf("Complete(failure) err = %v", err)
	}
	meta["book"] = "mutated"
	se.Message = "mutated"

	fReplay1, err := store.Claim(context.Background(), idempotency.ClaimRequest{
		Key:            failKey,
		Now:            baseTime.Add(time.Second),
		LeaseExpiresAt: baseTime.Add(31 * time.Second),
	})
	if err != nil || fReplay1.Acquired || fReplay1.Record.Outcome.Failure == nil {
		t.Fatalf("fReplay1 = (%+v, %v)", fReplay1, err)
	}
	if fReplay1.Record.Outcome.Failure.Message != "Exists." || fReplay1.Record.Outcome.Failure.Info.Metadata["book"] != "books/1" {
		t.Errorf("stored failure mutated: %+v", fReplay1.Record.Outcome.Failure)
	}
	fReplay1.Record.Outcome.Failure.Info.Metadata["book"] = "mutated2"

	fReplay2, err := store.Claim(context.Background(), idempotency.ClaimRequest{
		Key:            failKey,
		Now:            baseTime.Add(2 * time.Second),
		LeaseExpiresAt: baseTime.Add(32 * time.Second),
	})
	if err != nil || fReplay2.Acquired || fReplay2.Record.Outcome.Failure == nil {
		t.Fatalf("fReplay2 = (%+v, %v)", fReplay2, err)
	}
	if fReplay2.Record.Outcome.Failure.Info.Metadata["book"] != "books/1" {
		t.Errorf("fReplay1 metadata mutation leaked into store: %+v", fReplay2.Record.Outcome.Failure)
	}
}
