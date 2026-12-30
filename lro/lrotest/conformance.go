// Package lrotest provides a reusable conformance test suite for
// implementations of [lro.Store].
package lrotest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/lro"
	"github.com/AndreiCocan/golang-aip/pagination"
)

// RunStoreConformance runs the standard [lro.Store] conformance suite against
// fresh store instances produced by newStore. It verifies operation creation
// and lookup, metadata updates, terminal success and failure fencing, all four
// parallel policies (including concurrent reject races and preemption fencing),
// cooperative cancellation and delete decoupling, expiration sweeps, keyset
// list pagination ordered by (CreateTime DESC, Name DESC), and defensive
// cloning of payload byte slices.
func RunStoreConformance(t *testing.T, newStore func(t *testing.T) lro.Store) {
	t.Helper()
	if newStore == nil {
		t.Fatal("lrotest: newStore factory must not be nil")
	}

	baseTime := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	t.Run("CreateAndGet", func(t *testing.T) {
		testCreateAndGet(t, newStore(t), baseTime)
	})
	t.Run("UpdateMetadata", func(t *testing.T) {
		testUpdateMetadata(t, newStore(t), baseTime)
	})
	t.Run("CompleteSuccessAndFailure", func(t *testing.T) {
		testCompleteSuccessAndFailure(t, newStore(t), baseTime)
	})
	t.Run("ParallelPolicyReject", func(t *testing.T) {
		testParallelPolicyReject(t, newStore(t), baseTime)
	})
	t.Run("ParallelPolicyAllow", func(t *testing.T) {
		testParallelPolicyAllow(t, newStore(t), baseTime)
	})
	t.Run("ParallelPolicyQueue", func(t *testing.T) {
		testParallelPolicyQueue(t, newStore(t), baseTime)
	})
	t.Run("ParallelPolicyPreempt", func(t *testing.T) {
		testParallelPolicyPreempt(t, newStore(t), baseTime)
	})
	t.Run("CancelAndDeleteDecoupling", func(t *testing.T) {
		testCancelAndDeleteDecoupling(t, newStore(t), baseTime)
	})
	t.Run("DeleteExpired", func(t *testing.T) {
		testDeleteExpired(t, newStore(t), baseTime)
	})
	t.Run("ListKeysetPagination", func(t *testing.T) {
		testListKeysetPagination(t, newStore(t), baseTime)
	})
	t.Run("DefensiveCloning", func(t *testing.T) {
		testDefensiveCloning(t, newStore(t), baseTime)
	})
}

func testCreateAndGet(t *testing.T, store lro.Store, baseTime time.Time) {
	t.Helper()
	ctx := context.Background()

	op := lro.Operation{
		Name:       "publishers/acme/operations/op-1",
		Target:     "publishers/acme/books/book-1",
		Metadata:   &lro.Payload{TypeURL: "example.com/Meta", Data: []byte("m1")},
		CreateTime: baseTime,
		UpdateTime: baseTime,
	}

	res, err := store.Create(ctx, lro.CreateRequest{Operation: op})
	if err != nil {
		t.Fatalf("Create() err = %v", err)
	}
	if res.Operation.Name != op.Name || res.Operation.Target != op.Target || res.Operation.Done {
		t.Fatalf("Create() op = %+v", res.Operation)
	}
	if len(res.Preempted) != 0 {
		t.Errorf("Create().Preempted = %v, want empty", res.Preempted)
	}

	got, err := store.Get(ctx, op.Name)
	if err != nil {
		t.Fatalf("Get() err = %v", err)
	}
	if got.Name != op.Name || !got.Metadata.Equal(op.Metadata) || !got.CreateTime.Equal(baseTime) {
		t.Errorf("Get() = %+v, want %+v", got, op)
	}

	if _, err := store.Create(ctx, lro.CreateRequest{Operation: op}); !errors.Is(err, lro.ErrAlreadyExists) {
		t.Errorf("duplicate Create() err = %v, want ErrAlreadyExists", err)
	}

	if _, err := store.Get(ctx, "operations/missing"); !errors.Is(err, lro.ErrNotFound) {
		t.Errorf("Get(missing) err = %v, want ErrNotFound", err)
	}
}

func testUpdateMetadata(t *testing.T, store lro.Store, baseTime time.Time) {
	t.Helper()
	ctx := context.Background()

	name := "operations/op-meta"
	if _, err := store.Create(ctx, lro.CreateRequest{
		Operation: lro.Operation{
			Name:       name,
			CreateTime: baseTime,
			UpdateTime: baseTime,
		},
	}); err != nil {
		t.Fatalf("Create() err = %v", err)
	}

	meta := &lro.Payload{TypeURL: "example.com/Progress", Data: []byte("50%")}
	updated, err := store.UpdateMetadata(ctx, name, meta, baseTime.Add(time.Second))
	if err != nil {
		t.Fatalf("UpdateMetadata() err = %v", err)
	}
	if !updated.Metadata.Equal(meta) || !updated.UpdateTime.Equal(baseTime.Add(time.Second)) {
		t.Errorf("UpdateMetadata() = %+v", updated)
	}

	if _, err := store.Complete(ctx, lro.CompleteRequest{
		Name:       name,
		Response:   lro.EmptyPayload(),
		UpdateTime: baseTime.Add(2 * time.Second),
	}); err != nil {
		t.Fatalf("Complete() err = %v", err)
	}

	if _, err := store.UpdateMetadata(ctx, name, meta, baseTime.Add(3*time.Second)); !errors.Is(err, lro.ErrOperationDone) {
		t.Errorf("UpdateMetadata(done) err = %v, want ErrOperationDone", err)
	}

	if _, err := store.UpdateMetadata(ctx, "operations/missing", meta, baseTime); !errors.Is(err, lro.ErrNotFound) {
		t.Errorf("UpdateMetadata(missing) err = %v, want ErrNotFound", err)
	}
}

func testCompleteSuccessAndFailure(t *testing.T, store lro.Store, baseTime time.Time) {
	t.Helper()
	ctx := context.Background()

	okName := "operations/op-ok"
	if _, err := store.Create(ctx, lro.CreateRequest{
		Operation: lro.Operation{Name: okName, CreateTime: baseTime, UpdateTime: baseTime},
	}); err != nil {
		t.Fatalf("Create(ok) err = %v", err)
	}

	resp := &lro.Payload{TypeURL: "example.com/Book", Data: []byte(`{"id":"1"}`)}
	finalMeta := &lro.Payload{TypeURL: "example.com/Meta", Data: []byte("100%")}
	exp := baseTime.Add(24 * time.Hour)

	done, err := store.Complete(ctx, lro.CompleteRequest{
		Name:       okName,
		Response:   resp,
		Metadata:   finalMeta,
		UpdateTime: baseTime.Add(time.Minute),
		ExpireTime: exp,
	})
	if err != nil {
		t.Fatalf("Complete(ok) err = %v", err)
	}
	if !done.Succeeded() || !done.Response.Equal(resp) || !done.Metadata.Equal(finalMeta) || !done.ExpireTime.Equal(exp) {
		t.Fatalf("Complete(ok) = %+v", done)
	}

	if _, err := store.Complete(ctx, lro.CompleteRequest{
		Name:       okName,
		Response:   lro.EmptyPayload(),
		UpdateTime: baseTime.Add(2 * time.Minute),
	}); !errors.Is(err, lro.ErrOperationDone) {
		t.Errorf("second Complete() err = %v, want ErrOperationDone", err)
	}

	failName := "operations/op-fail"
	if _, err := store.Create(ctx, lro.CreateRequest{
		Operation: lro.Operation{Name: failName, CreateTime: baseTime, UpdateTime: baseTime},
	}); err != nil {
		t.Fatalf("Create(fail) err = %v", err)
	}

	opErr := aipstatus.MustNew(
		aipstatus.CodeUnavailable,
		"Backend unavailable.",
		aipstatus.ErrorInfo{Reason: "BACKEND_UNAVAILABLE", Domain: "example.com/books"},
	)
	failed, err := store.Complete(ctx, lro.CompleteRequest{
		Name:       failName,
		Error:      opErr,
		UpdateTime: baseTime.Add(time.Minute),
	})
	if err != nil {
		t.Fatalf("Complete(fail) err = %v", err)
	}
	if !failed.Failed() || aipstatus.CodeOf(failed.Error) != aipstatus.CodeUnavailable {
		t.Fatalf("Complete(fail) = %+v", failed)
	}

	if _, err := store.Complete(ctx, lro.CompleteRequest{
		Name:     "operations/missing",
		Response: lro.EmptyPayload(),
	}); !errors.Is(err, lro.ErrNotFound) {
		t.Errorf("Complete(missing) err = %v, want ErrNotFound", err)
	}
}

func testParallelPolicyReject(t *testing.T, store lro.Store, baseTime time.Time) {
	t.Helper()
	ctx := context.Background()
	target := "publishers/acme/books/reject-race"

	const workers = 16
	start := make(chan struct{})
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := range workers {
		wg.Go(func() {
			<-start
			_, err := store.Create(ctx, lro.CreateRequest{
				Operation: lro.Operation{
					Name:       fmt.Sprintf("operations/race-%d", i),
					Target:     target,
					CreateTime: baseTime,
					UpdateTime: baseTime,
				},
				ParallelPolicy: lro.ParallelPolicyReject,
			})
			errs <- err
		})
	}
	close(start)
	wg.Wait()
	close(errs)

	succeeded := 0
	rejected := 0
	for err := range errs {
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, lro.ErrParallelOperation) && aipstatus.CodeOf(err) == aipstatus.CodeAborted:
			rejected++
		default:
			t.Errorf("unexpected race error: %v", err)
		}
	}
	if succeeded != 1 || rejected != workers-1 {
		t.Fatalf("race results: succeeded=%d rejected=%d, want 1 and %d", succeeded, rejected, workers-1)
	}

	active, err := store.List(ctx, lro.StoreListRequest{AllParents: true, Target: target, ActiveOnly: true})
	if err != nil || len(active) != 1 {
		t.Fatalf("active list = (%d, %v), want 1", len(active), err)
	}
	if _, err := store.Complete(ctx, lro.CompleteRequest{
		Name:       active[0].Name,
		Response:   lro.EmptyPayload(),
		UpdateTime: baseTime.Add(time.Second),
	}); err != nil {
		t.Fatalf("Complete(winner) err = %v", err)
	}

	if _, err := store.Create(ctx, lro.CreateRequest{
		Operation: lro.Operation{
			Name:       "operations/after-complete",
			Target:     target,
			CreateTime: baseTime.Add(2 * time.Second),
			UpdateTime: baseTime.Add(2 * time.Second),
		},
		ParallelPolicy: lro.ParallelPolicyReject,
	}); err != nil {
		t.Fatalf("Create after completion err = %v", err)
	}
}

func testParallelPolicyAllow(t *testing.T, store lro.Store, baseTime time.Time) {
	t.Helper()
	ctx := context.Background()
	target := "publishers/acme/books/allow-1"

	for i := range 3 {
		if _, err := store.Create(ctx, lro.CreateRequest{
			Operation: lro.Operation{
				Name:       fmt.Sprintf("operations/allow-%d", i),
				Target:     target,
				CreateTime: baseTime.Add(time.Duration(i) * time.Second),
				UpdateTime: baseTime.Add(time.Duration(i) * time.Second),
			},
			ParallelPolicy: lro.ParallelPolicyAllow,
		}); err != nil {
			t.Fatalf("Create(%d) err = %v", i, err)
		}
	}

	active, err := store.List(ctx, lro.StoreListRequest{AllParents: true, Target: target, ActiveOnly: true})
	if err != nil || len(active) != 3 {
		t.Fatalf("active allow ops = (%d, %v), want 3", len(active), err)
	}
}

func testParallelPolicyQueue(t *testing.T, store lro.Store, baseTime time.Time) {
	t.Helper()
	ctx := context.Background()
	target := "publishers/acme/books/queue-1"

	for i := range 2 {
		if _, err := store.Create(ctx, lro.CreateRequest{
			Operation: lro.Operation{
				Name:       fmt.Sprintf("operations/queue-%d", i),
				Target:     target,
				CreateTime: baseTime.Add(time.Duration(i) * time.Second),
				UpdateTime: baseTime.Add(time.Duration(i) * time.Second),
			},
			ParallelPolicy: lro.ParallelPolicyQueue,
		}); err != nil {
			t.Fatalf("Create(%d) err = %v", i, err)
		}
	}

	active, err := store.List(ctx, lro.StoreListRequest{AllParents: true, Target: target, ActiveOnly: true})
	if err != nil || len(active) != 2 {
		t.Fatalf("active queue ops = (%d, %v), want 2", len(active), err)
	}
}

func testParallelPolicyPreempt(t *testing.T, store lro.Store, baseTime time.Time) {
	t.Helper()
	ctx := context.Background()
	target := "publishers/acme/books/preempt-1"

	for _, name := range []string{"operations/p1", "operations/p2"} {
		if _, err := store.Create(ctx, lro.CreateRequest{
			Operation: lro.Operation{
				Name:       name,
				Target:     target,
				CreateTime: baseTime,
				UpdateTime: baseTime,
			},
			ParallelPolicy: lro.ParallelPolicyAllow,
		}); err != nil {
			t.Fatalf("seed Create(%s) err = %v", name, err)
		}
	}

	preemptExp := baseTime.Add(time.Hour)
	res, err := store.Create(ctx, lro.CreateRequest{
		Operation: lro.Operation{
			Name:       "operations/p3",
			Target:     target,
			CreateTime: baseTime.Add(time.Second),
			UpdateTime: baseTime.Add(time.Second),
		},
		ParallelPolicy:    lro.ParallelPolicyPreempt,
		PreemptExpireTime: preemptExp,
	})
	if err != nil {
		t.Fatalf("preempt Create() err = %v", err)
	}
	wantPreempted := []string{"operations/p1", "operations/p2"}
	if !slices.Equal(res.Preempted, wantPreempted) {
		t.Errorf("Preempted = %v, want %v", res.Preempted, wantPreempted)
	}

	for _, name := range wantPreempted {
		got, err := store.Get(ctx, name)
		if err != nil {
			t.Fatalf("Get(%s) err = %v", name, err)
		}
		if !got.Failed() || aipstatus.CodeOf(got.Error) != aipstatus.CodeAborted {
			t.Errorf("preempted op %s = %+v, want ABORTED failure", name, got)
		}
		if !got.ExpireTime.Equal(preemptExp) {
			t.Errorf("preempted op %s ExpireTime = %v, want %v", name, got.ExpireTime, preemptExp)
		}
		if _, err := store.Complete(ctx, lro.CompleteRequest{
			Name:       name,
			Response:   lro.EmptyPayload(),
			UpdateTime: baseTime.Add(2 * time.Second),
		}); !errors.Is(err, lro.ErrOperationDone) {
			t.Errorf("Complete(preempted %s) err = %v, want ErrOperationDone", name, err)
		}
	}

	assertPreemptedExpired(t, store, wantPreempted, preemptExp)
	if _, err := store.Get(ctx, "operations/p3"); err != nil {
		t.Errorf("Get(active operations/p3) err = %v, want nil", err)
	}
}

func assertPreemptedExpired(
	t *testing.T,
	store lro.Store,
	preempted []string,
	expireTime time.Time,
) {
	t.Helper()
	ctx := context.Background()
	removed, err := store.DeleteExpired(ctx, expireTime)
	if err != nil {
		t.Fatalf("DeleteExpired(preempted) err = %v", err)
	}
	if removed != len(preempted) {
		t.Fatalf("DeleteExpired(preempted) removed = %d, want %d", removed, len(preempted))
	}
	for _, name := range preempted {
		if _, err := store.Get(ctx, name); !errors.Is(err, lro.ErrNotFound) {
			t.Errorf("Get(expired preempted %s) err = %v, want ErrNotFound", name, err)
		}
	}
}

func testCancelAndDeleteDecoupling(t *testing.T, store lro.Store, baseTime time.Time) {
	t.Helper()
	ctx := context.Background()
	name := "operations/op-cancel-del"

	if _, err := store.Create(ctx, lro.CreateRequest{
		Operation: lro.Operation{Name: name, CreateTime: baseTime, UpdateTime: baseTime},
	}); err != nil {
		t.Fatalf("Create() err = %v", err)
	}

	cancelled, err := store.Cancel(ctx, name, baseTime.Add(time.Second))
	if err != nil {
		t.Fatalf("Cancel() err = %v", err)
	}
	if !cancelled.Cancelled || cancelled.Done {
		t.Fatalf("Cancel() = %+v, want Cancelled=true, Done=false", cancelled)
	}

	cancelledAgain, err := store.Cancel(ctx, name, baseTime.Add(2*time.Second))
	if err != nil || !cancelledAgain.Cancelled || cancelledAgain.Done {
		t.Fatalf("idempotent Cancel() = (%+v, %v)", cancelledAgain, err)
	}

	if err := store.Delete(ctx, name); err != nil {
		t.Fatalf("Delete() err = %v", err)
	}
	if _, err := store.Get(ctx, name); !errors.Is(err, lro.ErrNotFound) {
		t.Errorf("Get after Delete err = %v, want ErrNotFound", err)
	}
	if err := store.Delete(ctx, name); !errors.Is(err, lro.ErrNotFound) {
		t.Errorf("second Delete err = %v, want ErrNotFound", err)
	}
}

func testDeleteExpired(t *testing.T, store lro.Store, baseTime time.Time) {
	t.Helper()
	ctx := context.Background()

	specs := []struct {
		name string
		exp  time.Time
	}{
		{name: "operations/exp-past", exp: baseTime.Add(time.Minute)},
		{name: "operations/exp-exact", exp: baseTime.Add(5 * time.Minute)},
		{name: "operations/exp-future", exp: baseTime.Add(10 * time.Minute)},
		{name: "operations/exp-none", exp: time.Time{}},
	}
	for _, sp := range specs {
		if _, err := store.Create(ctx, lro.CreateRequest{
			Operation: lro.Operation{
				Name:       sp.name,
				Done:       true,
				Response:   lro.EmptyPayload(),
				CreateTime: baseTime,
				UpdateTime: baseTime,
				ExpireTime: sp.exp,
			},
		}); err != nil {
			t.Fatalf("Create(%s) err = %v", sp.name, err)
		}
	}

	removed, err := store.DeleteExpired(ctx, baseTime.Add(5*time.Minute))
	if err != nil {
		t.Fatalf("DeleteExpired() err = %v", err)
	}
	if removed != 2 {
		t.Fatalf("DeleteExpired() removed = %d, want 2", removed)
	}

	for _, gone := range []string{"operations/exp-past", "operations/exp-exact"} {
		if _, err := store.Get(ctx, gone); !errors.Is(err, lro.ErrNotFound) {
			t.Errorf("Get(%s) err = %v, want ErrNotFound", gone, err)
		}
	}
	for _, kept := range []string{"operations/exp-future", "operations/exp-none"} {
		if _, err := store.Get(ctx, kept); err != nil {
			t.Errorf("Get(%s) err = %v, want nil", kept, err)
		}
	}
}

func testListKeysetPagination(t *testing.T, store lro.Store, baseTime time.Time) {
	t.Helper()
	ctx := context.Background()

	seed := []lro.Operation{
		{Name: "publishers/a/operations/op-1", Target: "publishers/a/books/1", CreateTime: baseTime, UpdateTime: baseTime},
		{Name: "publishers/a/operations/op-2", Target: "publishers/a/books/2", CreateTime: baseTime.Add(time.Second), UpdateTime: baseTime.Add(time.Second)},
		{Name: "publishers/a/operations/op-3", Target: "publishers/a/books/1", CreateTime: baseTime.Add(time.Second), UpdateTime: baseTime.Add(time.Second), Done: true, Response: lro.EmptyPayload()},
		{Name: "publishers/a/operations/op-4", Target: "publishers/a/books/3", CreateTime: baseTime.Add(2 * time.Second), UpdateTime: baseTime.Add(2 * time.Second)},
		{Name: "publishers/b/operations/op-5", Target: "publishers/b/books/1", CreateTime: baseTime.Add(3 * time.Second), UpdateTime: baseTime.Add(3 * time.Second)},
		{Name: "operations/op-top", CreateTime: baseTime.Add(4 * time.Second), UpdateTime: baseTime.Add(4 * time.Second)},
	}
	for _, op := range seed {
		if _, err := store.Create(ctx, lro.CreateRequest{
			Operation:      op,
			ParallelPolicy: lro.ParallelPolicyAllow,
		}); err != nil {
			t.Fatalf("Create(%s) err = %v", op.Name, err)
		}
	}

	var gotNames []string
	var after *pagination.Cursor
	for {
		page, err := store.List(ctx, lro.StoreListRequest{
			Parent: "publishers/a",
			After:  after,
			Limit:  2,
		})
		if err != nil {
			t.Fatalf("List(page) err = %v", err)
		}
		for _, op := range page {
			gotNames = append(gotNames, op.Name)
		}
		if len(page) < 2 {
			break
		}
		last := page[len(page)-1]
		c := pagination.Cursor{
			Keys: []pagination.KeyValue{
				pagination.TimeKey(last.CreateTime),
				pagination.StringKey(last.Name),
			},
		}
		after = &c
	}

	wantOrder := []string{
		"publishers/a/operations/op-4",
		"publishers/a/operations/op-3",
		"publishers/a/operations/op-2",
		"publishers/a/operations/op-1",
	}
	if !slices.Equal(gotNames, wantOrder) {
		t.Errorf("paginated parent list = %v, want %v", gotNames, wantOrder)
	}

	topOnly, err := store.List(ctx, lro.StoreListRequest{})
	if err != nil || len(topOnly) != 1 || topOnly[0].Name != "operations/op-top" {
		t.Fatalf("top-level List() = (%+v, %v)", topOnly, err)
	}

	allOps, err := store.List(ctx, lro.StoreListRequest{AllParents: true})
	if err != nil || len(allOps) != len(seed) {
		t.Fatalf("AllParents List() = (%d, %v), want %d", len(allOps), err, len(seed))
	}

	activeTarget, err := store.List(ctx, lro.StoreListRequest{
		Parent:     "publishers/a",
		Target:     "publishers/a/books/1",
		ActiveOnly: true,
	})
	if err != nil || len(activeTarget) != 1 || activeTarget[0].Name != "publishers/a/operations/op-1" {
		t.Fatalf("ActiveOnly+Target List() = (%+v, %v)", activeTarget, err)
	}
}

func testDefensiveCloning(t *testing.T, store lro.Store, baseTime time.Time) {
	t.Helper()
	ctx := context.Background()
	name := "operations/op-clone"

	metaBytes := []byte("meta-v1")
	res, err := store.Create(ctx, lro.CreateRequest{
		Operation: lro.Operation{
			Name:       name,
			Metadata:   &lro.Payload{TypeURL: "example.com/Meta", Data: metaBytes},
			CreateTime: baseTime,
			UpdateTime: baseTime,
		},
	})
	if err != nil {
		t.Fatalf("Create() err = %v", err)
	}
	metaBytes[0] = 'X'
	res.Operation.Metadata.Data[1] = 'Y'

	got1, err := store.Get(ctx, name)
	if err != nil {
		t.Fatalf("Get() err = %v", err)
	}
	if !bytes.Equal(got1.Metadata.Data, []byte("meta-v1")) {
		t.Errorf("Create metadata mutated: got %q, want %q", got1.Metadata.Data, "meta-v1")
	}
	got1.Metadata.Data[0] = 'Z'

	respBytes := []byte("resp-v1")
	done, err := store.Complete(ctx, lro.CompleteRequest{
		Name:       name,
		Response:   &lro.Payload{TypeURL: "example.com/Resp", Data: respBytes},
		UpdateTime: baseTime.Add(time.Second),
	})
	if err != nil {
		t.Fatalf("Complete() err = %v", err)
	}
	respBytes[0] = 'Q'
	done.Response.Data[1] = 'W'

	got2, err := store.Get(ctx, name)
	if err != nil {
		t.Fatalf("Get(after complete) err = %v", err)
	}
	if !bytes.Equal(got2.Metadata.Data, []byte("meta-v1")) {
		t.Errorf("Get metadata leaked mutation: got %q", got2.Metadata.Data)
	}
	if !bytes.Equal(got2.Response.Data, []byte("resp-v1")) {
		t.Errorf("Complete response mutated: got %q", got2.Response.Data)
	}

	listed, err := store.List(ctx, lro.StoreListRequest{AllParents: true})
	if err != nil || len(listed) != 1 {
		t.Fatalf("List() = (%d, %v)", len(listed), err)
	}
	listed[0].Response.Data[0] = 'M'

	got3, err := store.Get(ctx, name)
	if err != nil {
		t.Fatalf("Get(after list) err = %v", err)
	}
	if !bytes.Equal(got3.Response.Data, []byte("resp-v1")) {
		t.Errorf("List mutation leaked into store: got %q", got3.Response.Data)
	}
}
