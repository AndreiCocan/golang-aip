package lro_test

import (
	"context"
	"errors"
	"fmt"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/idempotency"
	"github.com/AndreiCocan/golang-aip/lro"
)

func Example() {
	// Start an AIP-151 long-running operation, report progress, complete it, and decode the result.
	type progress struct {
		Percent int `json:"percent"`
	}
	type book struct {
		Name string `json:"name"`
	}

	mgr := lro.MustNewManager(lro.NewMemoryStore())
	ctx := context.Background()

	op, err := mgr.Start(ctx, lro.StartRequest{
		Parent:      "publishers/acme",
		OperationID: "create-les-miserables",
		Target:      "publishers/acme/books/les-miserables",
		Metadata:    progress{Percent: 0},
	})
	if err != nil {
		panic(err)
	}

	if _, err := mgr.UpdateMetadata(ctx, op.Name, progress{Percent: 50}); err != nil {
		panic(err)
	}
	if _, err := mgr.Complete(ctx, op.Name, book{Name: "publishers/acme/books/les-miserables"}); err != nil {
		panic(err)
	}

	done, err := mgr.Wait(ctx, op.Name)
	if err != nil {
		panic(err)
	}
	var got book
	if err := mgr.DecodeResponse(done, &got); err != nil {
		panic(err)
	}

	fmt.Println("name:", done.Name)
	fmt.Println("book:", got.Name)
	// Output:
	// name: publishers/acme/operations/create-les-miserables
	// book: publishers/acme/books/les-miserables
}

func ExampleManager_Start_rejectParallel() {
	// By default (ParallelPolicyReject), a second active operation on the same target fails with ABORTED.
	mgr := lro.MustNewManager(lro.NewMemoryStore())
	ctx := context.Background()

	if _, err := mgr.Start(ctx, lro.StartRequest{
		Parent:      "publishers/acme",
		OperationID: "publish-1",
		Target:      "publishers/acme/books/les-miserables",
	}); err != nil {
		panic(err)
	}

	_, err := mgr.Start(ctx, lro.StartRequest{
		Parent:      "publishers/acme",
		OperationID: "publish-2",
		Target:      "publishers/acme/books/les-miserables",
	})
	fmt.Println("conflict:", errors.Is(err, lro.ErrParallelOperation), aipstatus.CodeOf(err))
	// Output:
	// conflict: true ABORTED
}

func ExampleManager_Start_preempt() {
	// With ParallelPolicyPreempt, a newer operation aborts the prior one and cancels its bound context.
	mgr := lro.MustNewManager(lro.NewMemoryStore(), lro.ManagerConfig{
		ParallelPolicy: lro.ParallelPolicyPreempt,
	})
	ctx := context.Background()

	first, err := mgr.Start(ctx, lro.StartRequest{
		Parent:      "publishers/acme",
		OperationID: "publish-1",
		Target:      "publishers/acme/books/les-miserables",
	})
	if err != nil {
		panic(err)
	}

	firstCtx, stop := mgr.BindContext(ctx, first.Name)
	defer stop()

	second, err := mgr.Start(ctx, lro.StartRequest{
		Parent:      "publishers/acme",
		OperationID: "publish-2",
		Target:      "publishers/acme/books/les-miserables",
	})
	if err != nil {
		panic(err)
	}

	preempted, err := mgr.Get(ctx, first.Name)
	if err != nil {
		panic(err)
	}

	fmt.Println("first cancelled:", firstCtx.Err() != nil)
	fmt.Println("first code:", aipstatus.CodeOf(preempted.Error))
	fmt.Println("second done:", second.Done)
	// Output:
	// first cancelled: true
	// first code: ABORTED
	// second done: false
}

func ExampleManager_Start_validateOnly() {
	// Under validate_only, Start runs Validate and returns an ephemeral done operation without writing to Store.
	type bookPreview struct {
		Preview bool `json:"preview"`
	}

	store := lro.NewMemoryStore()
	mgr := lro.MustNewManager(store, lro.ManagerConfig{
		ValidateOnlyMode: lro.ValidateOnlyDoneOperation,
	})

	valCtx := idempotency.WithValidateOnly(context.Background(), true)
	op, err := mgr.Start(valCtx, lro.StartRequest{
		Parent: "publishers/acme",
		Target: "publishers/acme/books/les-miserables",
		Validate: func(context.Context) (any, error) {
			return bookPreview{Preview: true}, nil
		},
	})
	if err != nil {
		panic(err)
	}

	var preview bookPreview
	if err := mgr.DecodeResponse(op, &preview); err != nil {
		panic(err)
	}

	fmt.Printf("name: %q\n", op.Name)
	fmt.Println("done:", op.Done, "preview:", preview.Preview, "stored:", store.Len())
	// Output:
	// name: ""
	// done: true preview: true stored: 0
}

func ExampleManager_RunJob() {
	// RunJob creates a paired operation and Execution resource and tracks state transitions (AIP-151).
	mgr := lro.MustNewManager(lro.NewMemoryStore())
	ctx := context.Background()

	res, err := mgr.RunJob(ctx, lro.RunJobRequest{
		Job:         "publishers/acme/indexBooksJobs/nightly",
		ExecutionID: "run-1",
		OperationID: "op-1",
	})
	if err != nil {
		panic(err)
	}

	exec := res.Execution
	if err := exec.Transition(lro.ExecutionStateRunning, res.Operation.CreateTime); err != nil {
		panic(err)
	}
	if err := exec.Transition(
		lro.ExecutionStateSucceeded,
		res.Operation.CreateTime,
		lro.TransitionOptions{
			Result: &lro.Payload{TypeURL: "library.example.com/IndexBooksResult", Data: []byte("ok")},
		},
	); err != nil {
		panic(err)
	}

	fmt.Println("operation:", res.Operation.Name)
	fmt.Println("execution:", exec.Name)
	fmt.Println("state:", exec.State)
	// Output:
	// operation: publishers/acme/indexBooksJobs/nightly/operations/op-1
	// execution: publishers/acme/indexBooksJobs/nightly/executions/run-1
	// state: SUCCEEDED
}
