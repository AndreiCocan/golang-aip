package batch

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/lro"
)

func TestIsTransientError(t *testing.T) {
	makeErr := func(code aipstatus.Code, details ...aipstatus.Detail) *aipstatus.Error {
		return aipstatus.MustNew(
			code,
			"test error",
			aipstatus.ErrorInfo{Reason: "TEST_ERROR", Domain: DefaultErrorDomain},
			aipstatus.Options{Details: details},
		)
	}

	tests := []struct {
		name string
		err  *aipstatus.Error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "zero_value", err: &aipstatus.Error{}, want: false},
		{name: "unavailable", err: makeErr(aipstatus.CodeUnavailable), want: true},
		{name: "deadline_exceeded", err: makeErr(aipstatus.CodeDeadlineExceeded), want: true},
		{name: "aborted_without_retry_info", err: makeErr(aipstatus.CodeAborted), want: false},
		{name: "aborted_with_retry_info", err: makeErr(aipstatus.CodeAborted, aipstatus.RetryInfo{RetryDelay: time.Second}), want: true},
		{name: "resource_exhausted_with_retry_info", err: makeErr(aipstatus.CodeResourceExhausted, aipstatus.RetryInfo{}), want: true},
		{name: "invalid_argument", err: makeErr(aipstatus.CodeInvalidArgument), want: false},
		{name: "already_exists", err: makeErr(aipstatus.CodeAlreadyExists), want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsTransientError(tc.err); got != tc.want {
				t.Errorf("IsTransientError() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAllFailedError(t *testing.T) {
	errVal, err := AllFailedError(3, AllFailedOptions{
		MetadataType: "BatchCreateBooksOperationMetadata",
		ErrorDomain:  "library.example.com",
	})
	if err != nil {
		t.Fatalf("AllFailedError() unexpected error: %v", err)
	}
	wantMsg := "None of the requests succeeded, refer to the BatchCreateBooksOperationMetadata.failed_requests for individual error details"
	if errVal.Code() != aipstatus.CodeAborted {
		t.Errorf("Code() = %s, want ABORTED", errVal.Code())
	}
	if errVal.Message() != wantMsg {
		t.Errorf("Message() = %q, want %q", errVal.Message(), wantMsg)
	}
	if !errors.Is(errVal, ErrAllRequestsFailed) {
		t.Errorf("errors.Is(errVal, ErrAllRequestsFailed) = false")
	}
	info := errVal.ErrorInfo()
	if info.Reason != ReasonAllRequestsFailed || info.Domain != "library.example.com" {
		t.Errorf("ErrorInfo = %+v", info)
	}

	defaultErr, err := AllFailedError(1)
	if err != nil {
		t.Fatalf("AllFailedError(1) unexpected error: %v", err)
	}
	wantDefault := "None of the requests succeeded, refer to the BatchOperationMetadata.failed_requests for individual error details"
	if defaultErr.Message() != wantDefault {
		t.Errorf("default Message() = %q, want %q", defaultErr.Message(), wantDefault)
	}

	invalidCases := []struct {
		name  string
		total int
		opts  []AllFailedOptions
	}{
		{name: "total_zero", total: 0},
		{name: "total_negative", total: -1},
		{name: "multiple_opts", total: 1, opts: []AllFailedOptions{{}, {}}},
		{name: "missing_prefix", total: 1, opts: []AllFailedOptions{{MetadataType: "CreateBooksOperationMetadata"}}},
		{name: "missing_suffix", total: 1, opts: []AllFailedOptions{{MetadataType: "BatchCreateBooksMetadata"}}},
		{name: "lowercase_middle", total: 1, opts: []AllFailedOptions{{MetadataType: "BatchcreateBooksOperationMetadata"}}},
		{name: "underscore_in_name", total: 1, opts: []AllFailedOptions{{MetadataType: "Batch_CreateOperationMetadata"}}},
		{name: "invalid_domain", total: 1, opts: []AllFailedOptions{{ErrorDomain: "bad domain"}}},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := AllFailedError(tc.total, tc.opts...); !errors.Is(err, ErrInvalidOption) {
				t.Fatalf("AllFailedError() err = %v, want ErrInvalidOption", err)
			}
		})
	}
}

func TestPartialTrackerLifecycleAndValidation(t *testing.T) {
	permErr := aipstatus.MustNew(
		aipstatus.CodeAlreadyExists,
		"Book already exists.",
		aipstatus.ErrorInfo{Reason: "BOOK_ALREADY_EXISTS", Domain: DefaultErrorDomain},
	)
	abortedETagErr := aipstatus.MustNew(
		aipstatus.CodeAborted,
		"ETag mismatch.",
		aipstatus.ErrorInfo{Reason: "ETAG_MISMATCH", Domain: DefaultErrorDomain},
	)
	unavailErr := aipstatus.MustNew(
		aipstatus.CodeUnavailable,
		"Backend unavailable.",
		aipstatus.ErrorInfo{Reason: "BACKEND_UNAVAILABLE", Domain: DefaultErrorDomain},
	)
	customTransErr := aipstatus.MustNew(
		aipstatus.CodeResourceExhausted,
		"Rate limited.",
		aipstatus.ErrorInfo{Reason: "RATE_LIMITED", Domain: DefaultErrorDomain},
	)

	t.Run("partial_success_and_snapshot", func(t *testing.T) {
		tr, err := NewPartialTracker[string](3, PartialOptions{MetadataType: "BatchCreateBooksOperationMetadata"})
		if err != nil {
			t.Fatalf("NewPartialTracker() unexpected error: %v", err)
		}

		if err := tr.RecordSuccess(2, "book-2"); err != nil {
			t.Fatalf("RecordSuccess(2) unexpected error: %v", err)
		}
		if err := tr.RecordFailure(1, abortedETagErr); err != nil {
			t.Fatalf("RecordFailure(1, aborted) unexpected error: %v", err)
		}

		snap := tr.Snapshot()
		if snap.TotalRequests != 3 || snap.SucceededCount != 1 || snap.FailedCount != 1 || snap.FailedRequests[1] != abortedETagErr {
			t.Fatalf("unexpected Snapshot(): %+v", snap)
		}
		snap.FailedRequests[99] = permErr
		if _, leaked := tr.Snapshot().FailedRequests[99]; leaked {
			t.Fatalf("mutating Snapshot().FailedRequests mutated tracker state")
		}

		if _, err := tr.Finish(); !errors.Is(err, ErrIncompleteBatch) {
			t.Fatalf("Finish() before all recorded err = %v, want ErrIncompleteBatch", err)
		}

		if err := tr.RecordSuccess(0, "book-0"); err != nil {
			t.Fatalf("RecordSuccess(0) unexpected error: %v", err)
		}

		res, err := tr.Finish()
		if err != nil {
			t.Fatalf("Finish() unexpected error: %v", err)
		}
		if res.AllSucceeded() || res.AllFailed() || !res.HasPartialFailures() {
			t.Fatalf("unexpected result flags: allSucceeded=%v allFailed=%v hasPartial=%v", res.AllSucceeded(), res.AllFailed(), res.HasPartialFailures())
		}
		if res.OperationError != nil {
			t.Errorf("OperationError = %v, want nil on partial success", res.OperationError)
		}
		if diff := cmp.Diff([]string{"book-0", "book-2"}, res.Responses); diff != "" {
			t.Errorf("Responses order mismatch (-want +got):\n%s", diff)
		}
		meta := res.Metadata()
		if meta.TotalRequests != 3 || meta.SucceededCount != 2 || meta.FailedCount != 1 {
			t.Errorf("Metadata() = %+v", meta)
		}
	})

	t.Run("all_failed_sets_operation_error", func(t *testing.T) {
		tr, err := NewPartialTracker[string](2, PartialOptions{MetadataType: "BatchUpdateBooksOperationMetadata"})
		if err != nil {
			t.Fatalf("NewPartialTracker() unexpected error: %v", err)
		}
		if err := tr.RecordFailure(0, permErr); err != nil {
			t.Fatal(err)
		}
		if err := tr.RecordFailure(1, abortedETagErr); err != nil {
			t.Fatal(err)
		}
		res, err := tr.Finish()
		if err != nil {
			t.Fatalf("Finish() unexpected error: %v", err)
		}
		if !res.AllFailed() || res.AllSucceeded() || res.HasPartialFailures() {
			t.Fatalf("unexpected flags on all-failed result")
		}
		if res.OperationError == nil || res.OperationError.Code() != aipstatus.CodeAborted {
			t.Fatalf("OperationError = %v, want CodeAborted", res.OperationError)
		}
		wantMsg := "None of the requests succeeded, refer to the BatchUpdateBooksOperationMetadata.failed_requests for individual error details"
		if res.OperationError.Message() != wantMsg {
			t.Errorf("Message() = %q, want %q", res.OperationError.Message(), wantMsg)
		}
	})

	t.Run("rejects_transient_errors_and_invalid_inputs", func(t *testing.T) {
		tr, err := NewPartialTracker[string](2, PartialOptions{
			TransientClassifier: func(e *aipstatus.Error) bool {
				return e.Code() == aipstatus.CodeResourceExhausted
			},
		})
		if err != nil {
			t.Fatal(err)
		}

		if err := tr.RecordFailure(0, unavailErr); !errors.Is(err, ErrTransientPartialError) {
			t.Fatalf("unavailable err = %v, want ErrTransientPartialError", err)
		}
		if err := tr.RecordFailure(0, customTransErr); !errors.Is(err, ErrTransientPartialError) {
			t.Fatalf("custom transient err = %v, want ErrTransientPartialError", err)
		}
		if err := tr.RecordFailure(0, nil); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("nil err = %v, want ErrInvalidOption", err)
		}
		if err := tr.RecordFailure(0, &aipstatus.Error{}); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("uninitialized status err = %v, want ErrInvalidOption", err)
		}
		if err := tr.RecordSuccess(-1, "x"); !errors.Is(err, ErrInvalidIndex) {
			t.Fatalf("negative index err = %v, want ErrInvalidIndex", err)
		}
		if err := tr.RecordSuccess(2, "x"); !errors.Is(err, ErrInvalidIndex) {
			t.Fatalf("out of bounds index err = %v, want ErrInvalidIndex", err)
		}
		if err := tr.RecordSuccess(0, "x"); err != nil {
			t.Fatal(err)
		}
		if err := tr.RecordSuccess(0, "dup"); !errors.Is(err, ErrInvalidIndex) {
			t.Fatalf("duplicate index err = %v, want ErrInvalidIndex", err)
		}
		if err := tr.RecordFailure(0, permErr); !errors.Is(err, ErrInvalidIndex) {
			t.Fatalf("duplicate failure index err = %v, want ErrInvalidIndex", err)
		}
	})

	t.Run("constructor_and_nil_receiver_guards", func(t *testing.T) {
		if _, err := NewPartialTracker[string](-1); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("negative total err = %v, want ErrInvalidOption", err)
		}
		if _, err := NewPartialTracker[string](1, PartialOptions{}, PartialOptions{}); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("multiple opts err = %v, want ErrInvalidOption", err)
		}
		overflow := int64(math.MaxInt32) + 1
		if int64(int(overflow)) == overflow {
			if _, err := NewPartialTracker[string](int(overflow)); !errors.Is(err, ErrInvalidOption) {
				t.Fatalf("overflow total err = %v, want ErrInvalidOption", err)
			}
		}
		_, err := NewPartialTracker[string](2, PartialOptions{DisablePartial: true})
		assertStatusError(t, err, aipstatus.CodeInvalidArgument, ReasonPartialSuccessNotSupported, ErrPartialSuccessNotSupported, "return_partial_success")

		var nilTracker *PartialTracker[string]
		if err := nilTracker.RecordSuccess(0, "x"); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("nil RecordSuccess err = %v, want ErrInvalidOption", err)
		}
		if err := nilTracker.RecordFailure(0, permErr); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("nil RecordFailure err = %v, want ErrInvalidOption", err)
		}
		if snap := nilTracker.Snapshot(); snap.TotalRequests != 0 {
			t.Fatalf("nil Snapshot = %+v", snap)
		}
		if _, err := nilTracker.Finish(); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("nil Finish err = %v, want ErrInvalidOption", err)
		}
	})
}

func TestPartialTrackerConcurrentRace(t *testing.T) {
	const total = 64
	tr, err := NewPartialTracker[int](total)
	if err != nil {
		t.Fatal(err)
	}
	permErr := aipstatus.MustNew(
		aipstatus.CodeFailedPrecondition,
		"Precondition failed.",
		aipstatus.ErrorInfo{Reason: "PRECONDITION_FAILED", Domain: DefaultErrorDomain},
	)

	var wg sync.WaitGroup
	for idx := range total {
		wg.Go(func() {
			if idx%4 == 0 {
				if err := tr.RecordFailure(idx, permErr); err != nil {
					t.Errorf("RecordFailure(%d): %v", idx, err)
				}
			} else {
				if err := tr.RecordSuccess(idx, idx); err != nil {
					t.Errorf("RecordSuccess(%d): %v", idx, err)
				}
			}
			_ = tr.Snapshot()
		})
	}
	wg.Wait()

	res, err := tr.Finish()
	if err != nil {
		t.Fatalf("Finish() unexpected error: %v", err)
	}
	if len(res.FailedRequests) != 16 || len(res.Responses) != 48 {
		t.Fatalf("got failed=%d responses=%d, want failed=16 responses=48", len(res.FailedRequests), len(res.Responses))
	}
	for i := 1; i < len(res.Responses); i++ {
		if res.Responses[i-1] >= res.Responses[i] {
			t.Fatalf("responses not in request order at %d: %v", i, res.Responses)
		}
	}
}

func TestRunPartialAndCompleteOperation(t *testing.T) {
	ctx := context.Background()
	store := lro.NewMemoryStore()
	mgr := lro.MustNewManager(store)

	encodeResp := func(items []string) (*lro.Payload, error) {
		data, err := json.Marshal(items)
		if err != nil {
			return nil, err
		}
		return &lro.Payload{TypeURL: "example.com/BatchCreateBooksResponse", Data: data}, nil
	}
	encodeMeta := func(meta PartialMetadata) (*lro.Payload, error) {
		data, err := json.Marshal(struct {
			Total     int `json:"total"`
			Succeeded int `json:"succeeded"`
			Failed    int `json:"failed"`
		}{meta.TotalRequests, meta.SucceededCount, meta.FailedCount})
		if err != nil {
			return nil, err
		}
		return &lro.Payload{TypeURL: "example.com/BatchCreateBooksOperationMetadata", Data: data}, nil
	}

	t.Run("partial_success_completes_operation", func(t *testing.T) {
		op, err := mgr.Start(ctx, lro.StartRequest{
			Parent:      "publishers/acme",
			OperationID: "batch-partial-1",
		})
		if err != nil {
			t.Fatal(err)
		}

		res, err := RunPartial(ctx, []string{"ok-1", "bad", "ok-2"}, func(_ context.Context, _ int, item string) (string, error) {
			if item == "bad" {
				return "", aipstatus.MustNew(
					aipstatus.CodeInvalidArgument,
					"Invalid item.",
					aipstatus.ErrorInfo{Reason: "INVALID_ITEM", Domain: DefaultErrorDomain},
				)
			}
			return "created:" + item, nil
		}, PartialOptions{MetadataType: "BatchCreateBooksOperationMetadata"})
		if err != nil {
			t.Fatalf("RunPartial() unexpected error: %v", err)
		}

		doneOp, err := CompleteOperation(ctx, mgr, op.Name, res, encodeResp, encodeMeta)
		if err != nil {
			t.Fatalf("CompleteOperation() unexpected error: %v", err)
		}
		if !doneOp.Succeeded() || doneOp.Metadata == nil {
			t.Fatalf("expected succeeded operation with final metadata: %+v", doneOp)
		}
	})

	t.Run("all_failed_fails_operation", func(t *testing.T) {
		op, err := mgr.Start(ctx, lro.StartRequest{
			Parent:      "publishers/acme",
			OperationID: "batch-all-failed-1",
		})
		if err != nil {
			t.Fatal(err)
		}

		res, err := RunPartial(ctx, []string{"bad-1", "bad-2"}, func(_ context.Context, _ int, _ string) (string, error) {
			return "", aipstatus.MustNew(
				aipstatus.CodeAlreadyExists,
				"Already exists.",
				aipstatus.ErrorInfo{Reason: "ALREADY_EXISTS", Domain: DefaultErrorDomain},
			)
		}, PartialOptions{MetadataType: "BatchCreateBooksOperationMetadata"})
		if err != nil {
			t.Fatalf("RunPartial() unexpected error: %v", err)
		}

		doneOp, err := CompleteOperation(ctx, mgr, op.Name, res, encodeResp, encodeMeta)
		if err != nil {
			t.Fatalf("CompleteOperation() unexpected error: %v", err)
		}
		if !doneOp.Failed() || doneOp.Error.Code() != aipstatus.CodeAborted || !errors.Is(doneOp.Error, ErrAllRequestsFailed) {
			t.Fatalf("expected failed operation with CodeAborted/ErrAllRequestsFailed: %+v", doneOp)
		}
		if doneOp.Metadata == nil {
			t.Fatalf("expected final metadata on failed operation")
		}
	})

	t.Run("transient_and_non_status_errors_abort_run_partial", func(t *testing.T) {
		_, err := RunPartial(ctx, []string{"a"}, func(_ context.Context, _ int, _ string) (string, error) {
			return "", aipstatus.MustNew(
				aipstatus.CodeUnavailable,
				"Unavailable.",
				aipstatus.ErrorInfo{Reason: "UNAVAILABLE", Domain: DefaultErrorDomain},
			)
		})
		if !errors.Is(err, ErrTransientPartialError) {
			t.Fatalf("transient err = %v, want ErrTransientPartialError", err)
		}

		plainErr := errors.New("connection reset")
		_, err = RunPartial(ctx, []string{"a"}, func(_ context.Context, _ int, _ string) (string, error) {
			return "", plainErr
		})
		if !errors.Is(err, plainErr) {
			t.Fatalf("plain err = %v, want %v", err, plainErr)
		}
	})

	t.Run("context_cancellation_aborts_run_partial", func(t *testing.T) {
		preCtx, preCancel := context.WithCancel(ctx)
		preCancel()
		called := 0
		_, err := RunPartial(preCtx, []string{"a", "b"}, func(_ context.Context, _ int, item string) (string, error) {
			called++
			return item, nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("pre-cancelled err = %v, want context.Canceled", err)
		}
		if called != 0 {
			t.Fatalf("pre-cancelled fn called %d times, want 0", called)
		}

		midCtx, midCancel := context.WithCancel(ctx)
		defer midCancel()
		called = 0
		_, err = RunPartial(midCtx, []string{"a", "b"}, func(_ context.Context, _ int, item string) (string, error) {
			called++
			midCancel()
			return item, nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("mid-run canceled err = %v, want context.Canceled", err)
		}
		if called != 1 {
			t.Fatalf("mid-run canceled fn called %d times, want 1", called)
		}

		lastCtx, lastCancel := context.WithCancel(ctx)
		defer lastCancel()
		_, err = RunPartial(lastCtx, []string{"a", "b"}, func(_ context.Context, i int, item string) (string, error) {
			if i == 1 {
				lastCancel()
				return "", aipstatus.MustNew(
					aipstatus.CodeCancelled,
					"Request canceled.",
					aipstatus.ErrorInfo{Reason: "CANCELED", Domain: DefaultErrorDomain},
				)
			}
			return item, nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("last-item CodeCanceled err = %v, want context.Canceled", err)
		}
	})

	t.Run("complete_operation_cancelled_context", func(t *testing.T) {
		cancelCtx, cancel := context.WithCancel(ctx)
		cancel()

		metaCalled := false
		respCalled := false
		_, err := CompleteOperation(
			cancelCtx,
			mgr,
			"operations/op-cancelled",
			PartialResult[string]{TotalRequests: 1, Responses: []string{"ok"}},
			func(items []string) (*lro.Payload, error) {
				respCalled = true
				return encodeResp(items)
			},
			func(meta PartialMetadata) (*lro.Payload, error) {
				metaCalled = true
				return encodeMeta(meta)
			},
		)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled CompleteOperation err = %v, want context.Canceled", err)
		}
		if metaCalled || respCalled {
			t.Fatalf("encoders called on cancelled ctx: metaCalled=%v respCalled=%v", metaCalled, respCalled)
		}
	})

	t.Run("complete_operation_explicit_operation_error_on_partial_result", func(t *testing.T) {
		op, err := mgr.Start(ctx, lro.StartRequest{
			Parent:      "publishers/acme",
			OperationID: "batch-explicit-op-err",
		})
		if err != nil {
			t.Fatal(err)
		}

		itemErr := aipstatus.MustNew(
			aipstatus.CodeInvalidArgument,
			"Invalid item.",
			aipstatus.ErrorInfo{Reason: "INVALID_ITEM", Domain: DefaultErrorDomain},
		)
		opErr := aipstatus.MustNew(
			aipstatus.CodeAborted,
			"Batch aborted by policy.",
			aipstatus.ErrorInfo{Reason: "BATCH_POLICY_ABORTED", Domain: DefaultErrorDomain},
		)
		result := PartialResult[string]{
			TotalRequests:  2,
			Responses:      []string{"ok-1"},
			FailedRequests: map[int32]*aipstatus.Error{1: itemErr},
			OperationError: opErr,
		}
		if result.AllFailed() {
			t.Fatalf("expected !result.AllFailed()")
		}

		respCalled := false
		doneOp, err := CompleteOperation(
			ctx,
			mgr,
			op.Name,
			result,
			func(items []string) (*lro.Payload, error) {
				respCalled = true
				return encodeResp(items)
			},
			encodeMeta,
		)
		if err != nil {
			t.Fatalf("CompleteOperation() unexpected error: %v", err)
		}
		if respCalled {
			t.Fatalf("encodeResponse unexpectedly called when OperationError is set")
		}
		if !doneOp.Failed() || doneOp.Error.Code() != aipstatus.CodeAborted || doneOp.Error.ErrorInfo().Reason != "BATCH_POLICY_ABORTED" {
			t.Fatalf("expected failed operation with explicit OperationError: %+v", doneOp)
		}
		if doneOp.Metadata == nil {
			t.Fatalf("expected final metadata on failed operation")
		}
	})

	t.Run("complete_operation_synthesizes_all_failed_error_when_nil", func(t *testing.T) {
		op, err := mgr.Start(ctx, lro.StartRequest{
			Parent:      "publishers/acme",
			OperationID: "batch-synth-all-failed",
		})
		if err != nil {
			t.Fatal(err)
		}

		itemErr := aipstatus.MustNew(
			aipstatus.CodeAlreadyExists,
			"Already exists.",
			aipstatus.ErrorInfo{Reason: "ALREADY_EXISTS", Domain: DefaultErrorDomain},
		)
		result := PartialResult[string]{
			TotalRequests: 2,
			FailedRequests: map[int32]*aipstatus.Error{
				0: itemErr,
				1: itemErr,
			},
		}

		doneOp, err := CompleteOperation(ctx, mgr, op.Name, result, encodeResp, encodeMeta)
		if err != nil {
			t.Fatalf("CompleteOperation() unexpected error: %v", err)
		}
		if !doneOp.Failed() || doneOp.Error.Code() != aipstatus.CodeAborted || !errors.Is(doneOp.Error, ErrAllRequestsFailed) {
			t.Fatalf("expected synthesized AllFailedError: %+v", doneOp)
		}
	})

	t.Run("complete_operation_rejects_uninitialized_operation_error", func(t *testing.T) {
		itemErr := aipstatus.MustNew(
			aipstatus.CodeAlreadyExists,
			"Already exists.",
			aipstatus.ErrorInfo{Reason: "ALREADY_EXISTS", Domain: DefaultErrorDomain},
		)
		cases := []struct {
			name   string
			result PartialResult[string]
		}{
			{
				name: "not_all_failed",
				result: PartialResult[string]{
					TotalRequests:  2,
					Responses:      []string{"ok-1"},
					FailedRequests: map[int32]*aipstatus.Error{1: itemErr},
					OperationError: &aipstatus.Error{},
				},
			},
			{
				name: "all_failed",
				result: PartialResult[string]{
					TotalRequests:  1,
					FailedRequests: map[int32]*aipstatus.Error{0: itemErr},
					OperationError: &aipstatus.Error{},
				},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := CompleteOperation(ctx, mgr, "operations/op-invalid-err", tc.result, encodeResp, encodeMeta)
				if !errors.Is(err, ErrInvalidOption) {
					t.Fatalf("CompleteOperation() err = %v, want ErrInvalidOption", err)
				}
			})
		}
	})

	t.Run("invalid_args", func(t *testing.T) {
		if _, err := RunPartial[string, string](ctx, nil, nil); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("nil fn err = %v, want ErrInvalidOption", err)
		}
		if _, err := CompleteOperation(ctx, nil, "operations/op1", PartialResult[string]{}, encodeResp, encodeMeta); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("nil mgr err = %v, want ErrInvalidOption", err)
		}
		if _, err := CompleteOperation(ctx, mgr, "operations/op1", PartialResult[string]{}, nil, encodeMeta); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("nil encodeResp err = %v, want ErrInvalidOption", err)
		}
		if _, err := CompleteOperation(ctx, mgr, "operations/op1", PartialResult[string]{}, encodeResp, nil); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("nil encodeMeta err = %v, want ErrInvalidOption", err)
		}
		if _, err := CompleteOperation(ctx, mgr, "operations/op1", PartialResult[string]{}, encodeResp, encodeMeta, lro.CompleteOptions{}, lro.CompleteOptions{}); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("multiple opts err = %v, want ErrInvalidOption", err)
		}
	})
}

func BenchmarkPartialTracker(b *testing.B) {
	permErr := aipstatus.MustNew(
		aipstatus.CodeAlreadyExists,
		"Already exists.",
		aipstatus.ErrorInfo{Reason: "ALREADY_EXISTS", Domain: DefaultErrorDomain},
	)

	b.ReportAllocs()
	for b.Loop() {
		tr, err := NewPartialTracker[int](100)
		if err != nil {
			b.Fatal(err)
		}
		for i := range 100 {
			if i%10 == 0 {
				if err := tr.RecordFailure(i, permErr); err != nil {
					b.Fatal(err)
				}
			} else {
				if err := tr.RecordSuccess(i, i); err != nil {
					b.Fatal(err)
				}
			}
		}
		if _, err := tr.Finish(); err != nil {
			b.Fatal(err)
		}
	}
}
