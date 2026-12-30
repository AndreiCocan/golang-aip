package lro

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/idempotency"
	"github.com/AndreiCocan/golang-aip/resourcename"
)

func TestExecutionStateHelpers(t *testing.T) {
	tests := []struct {
		state    ExecutionState
		valid    bool
		terminal bool
		str      string
	}{
		{state: ExecutionStateUnspecified, valid: false, terminal: false, str: "EXECUTION_STATE_UNSPECIFIED"},
		{state: ExecutionStatePending, valid: true, terminal: false, str: "PENDING"},
		{state: ExecutionStateRunning, valid: true, terminal: false, str: "RUNNING"},
		{state: ExecutionStateSucceeded, valid: true, terminal: true, str: "SUCCEEDED"},
		{state: ExecutionStateFailed, valid: true, terminal: true, str: "FAILED"},
		{state: ExecutionStateCancelled, valid: true, terminal: true, str: "CANCELLED"},
		{state: ExecutionState(42), valid: false, terminal: false, str: "EXECUTION_STATE(42)"},
	}

	for _, tc := range tests {
		if tc.state.Valid() != tc.valid {
			t.Errorf("%v.Valid() = %v, want %v", tc.state, tc.state.Valid(), tc.valid)
		}
		if tc.state.IsTerminal() != tc.terminal {
			t.Errorf("%v.IsTerminal() = %v, want %v", tc.state, tc.state.IsTerminal(), tc.terminal)
		}
		if tc.state.String() != tc.str {
			t.Errorf("%v.String() = %q, want %q", tc.state, tc.state.String(), tc.str)
		}
		if tc.state <= ExecutionStateCancelled {
			parsed, ok := ParseExecutionState(tc.str)
			if !ok || parsed != tc.state {
				t.Errorf("ParseExecutionState(%q) = (%v, %v), want (%v, true)", tc.str, parsed, ok, tc.state)
			}
		}
	}

	if got, ok := ParseExecutionState("UNKNOWN"); ok || got != ExecutionStateUnspecified {
		t.Errorf("ParseExecutionState(UNKNOWN) = (%v, %v), want (UNSPECIFIED, false)", got, ok)
	}

	transitionTests := []struct {
		from ExecutionState
		to   ExecutionState
		want bool
	}{
		{ExecutionStatePending, ExecutionStateRunning, true},
		{ExecutionStatePending, ExecutionStateFailed, true},
		{ExecutionStatePending, ExecutionStateCancelled, true},
		{ExecutionStatePending, ExecutionStateSucceeded, false},
		{ExecutionStatePending, ExecutionStatePending, false},
		{ExecutionStateRunning, ExecutionStateSucceeded, true},
		{ExecutionStateRunning, ExecutionStateFailed, true},
		{ExecutionStateRunning, ExecutionStateCancelled, true},
		{ExecutionStateRunning, ExecutionStatePending, false},
		{ExecutionStateRunning, ExecutionStateRunning, false},
		{ExecutionStateSucceeded, ExecutionStateFailed, false},
		{ExecutionStateFailed, ExecutionStateRunning, false},
		{ExecutionStateCancelled, ExecutionStateRunning, false},
		{ExecutionStateUnspecified, ExecutionStatePending, false},
	}

	for _, tc := range transitionTests {
		if got := tc.from.CanTransition(tc.to); got != tc.want {
			t.Errorf("%s.CanTransition(%s) = %v, want %v", tc.from, tc.to, got, tc.want)
		}
	}
}

func TestJobResourceTypeAndNameValidation(t *testing.T) {
	writeBookJob := resourcename.MustParseResourceType("library.googleapis.com/WriteBookJob")
	bareJob := resourcename.MustParseResourceType("library.googleapis.com/Job")
	book := resourcename.MustParseResourceType("library.googleapis.com/Book")

	if err := ValidateJobResourceType(writeBookJob); err != nil {
		t.Errorf("ValidateJobResourceType(WriteBookJob) err = %v", err)
	}
	assertStatusError(t, ValidateJobResourceType(resourcename.ResourceType{}), aipstatus.CodeInvalidArgument, ReasonInvalidJobName, ErrInvalidJobName, DefaultErrorDomain)
	assertStatusError(t, ValidateJobResourceType(book), aipstatus.CodeInvalidArgument, ReasonInvalidJobName, ErrInvalidJobName, DefaultErrorDomain)
	assertStatusError(t, ValidateJobResourceType(bareJob), aipstatus.CodeInvalidArgument, ReasonInvalidJobName, ErrInvalidJobName, DefaultErrorDomain)
	if err := ValidateJobResourceType(bareJob, JobOptions{AllowUnprefixedJob: true}); err != nil {
		t.Errorf("ValidateJobResourceType(Job, AllowUnprefixedJob) err = %v", err)
	}
	assertStatusError(t, ValidateJobResourceType(book, JobOptions{ErrorDomain: "example.com/jobs"}), aipstatus.CodeInvalidArgument, ReasonInvalidJobName, ErrInvalidJobName, "example.com/jobs")
	if err := ValidateJobResourceType(writeBookJob, JobOptions{ErrorDomain: "bad domain"}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("ValidateJobResourceType(bad domain) err = %v, want ErrInvalidOption", err)
	}
	if err := ValidateJobResourceType(writeBookJob, JobOptions{}, JobOptions{}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("ValidateJobResourceType(multiple opts) err = %v, want ErrInvalidOption", err)
	}

	jobNameTests := []struct {
		name    string
		input   string
		opts    []JobOptions
		wantErr bool
	}{
		{name: "prefixed_with_parent", input: "publishers/acme/writeBookJobs/j1"},
		{name: "prefixed_top_level", input: "writeBookJobs/j1"},
		{name: "bare_rejected_default", input: "publishers/acme/jobs/j1", wantErr: true},
		{name: "bare_allowed_opt_out", input: "publishers/acme/jobs/j1", opts: []JobOptions{{AllowUnprefixedJob: true}}},
		{name: "bare_top_level_opt_out", input: "jobs/j1", opts: []JobOptions{{AllowUnprefixedJob: true}}},
		{name: "wrong_collection", input: "publishers/acme/books/b1", wantErr: true},
		{name: "wrong_collection_opt_out", input: "publishers/acme/books/b1", opts: []JobOptions{{AllowUnprefixedJob: true}}, wantErr: true},
		{name: "single_segment_parent", input: "publishers/writeBookJobs/j1", wantErr: true},
		{name: "wildcard", input: "publishers/-/writeBookJobs/j1", wantErr: true},
		{name: "empty", input: "", wantErr: true},
	}

	for _, tc := range jobNameTests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateJobName(tc.input, tc.opts...)
			if tc.wantErr {
				assertStatusError(t, err, aipstatus.CodeInvalidArgument, ReasonInvalidJobName, ErrInvalidJobName, DefaultErrorDomain)
				return
			}
			if err != nil {
				t.Errorf("ValidateJobName(%q) err = %v, want nil", tc.input, err)
			}
		})
	}
}

func TestValidateRunMethodName(t *testing.T) {
	writeBookJob := resourcename.MustParseResourceType("library.googleapis.com/WriteBookJob")
	bareJob := resourcename.MustParseResourceType("library.googleapis.com/Job")

	tests := []struct {
		name    string
		method  string
		jobType resourcename.ResourceType
		opts    []RunMethodOptions
		wantErr bool
	}{
		{name: "matching", method: "RunWriteBookJob", jobType: writeBookJob},
		{name: "matching_bare_job", method: "RunJob", jobType: bareJob},
		{name: "mismatching", method: "RunExportJob", jobType: writeBookJob, wantErr: true},
		{name: "missing_run_prefix", method: "ExecuteWriteBookJob", jobType: writeBookJob, wantErr: true},
		{name: "bare_run", method: "Run", jobType: writeBookJob, wantErr: true},
		{name: "lowercase_after_run", method: "Running", jobType: writeBookJob, opts: []RunMethodOptions{{AllowMismatchedJobType: true}}, wantErr: true},
		{name: "without_matching_allows_custom", method: "RunCustomBatch", jobType: resourcename.ResourceType{}, opts: []RunMethodOptions{{AllowMismatchedJobType: true}}},
		{name: "zero_job_type_default", method: "RunWriteBookJob", jobType: resourcename.ResourceType{}, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateRunMethodName(tc.method, tc.jobType, tc.opts...)
			if tc.wantErr {
				assertStatusError(t, err, aipstatus.CodeInvalidArgument, ReasonInvalidJobName, ErrInvalidJobName, DefaultErrorDomain)
				return
			}
			if err != nil {
				t.Errorf("ValidateRunMethodName(%q) err = %v, want nil", tc.method, err)
			}
		})
	}

	if err := ValidateRunMethodName("RunWriteBookJob", writeBookJob, RunMethodOptions{ErrorDomain: "bad domain"}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("ValidateRunMethodName(bad domain) err = %v, want ErrInvalidOption", err)
	}
	if err := ValidateRunMethodName("RunWriteBookJob", writeBookJob, RunMethodOptions{}, RunMethodOptions{}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("ValidateRunMethodName(multiple opts) err = %v, want ErrInvalidOption", err)
	}
}

func TestFormatParseValidateExecutionName(t *testing.T) {
	formatted, err := FormatExecutionName("publishers/acme/writeBookJobs/j1", "e1")
	if err != nil {
		t.Fatalf("FormatExecutionName() err = %v", err)
	}
	want := "publishers/acme/writeBookJobs/j1/executions/e1"
	if formatted != want {
		t.Fatalf("FormatExecutionName() = %q, want %q", formatted, want)
	}

	jobName, execID, err := ParseExecutionName(formatted)
	if err != nil || jobName != "publishers/acme/writeBookJobs/j1" || execID != "e1" {
		t.Fatalf("ParseExecutionName() = (%q, %q, %v)", jobName, execID, err)
	}
	if err := ValidateExecutionName(formatted); err != nil {
		t.Errorf("ValidateExecutionName() err = %v", err)
	}

	bareExec := "publishers/acme/jobs/j1/executions/e1"
	assertStatusError(t, ValidateExecutionName(bareExec), aipstatus.CodeInvalidArgument, ReasonInvalidExecutionName, ErrInvalidExecutionName, DefaultErrorDomain)
	if err := ValidateExecutionName(bareExec, JobOptions{AllowUnprefixedJob: true}); err != nil {
		t.Errorf("ValidateExecutionName(bare, AllowUnprefixedJob) err = %v", err)
	}

	if _, err := FormatExecutionName("publishers/acme/books/b1", "e1"); !errors.Is(err, ErrInvalidJobName) {
		t.Errorf("FormatExecutionName(bad job) err = %v, want ErrInvalidJobName", err)
	}
	if _, err := FormatExecutionName("publishers/acme/writeBookJobs/j1", "a/b"); !errors.Is(err, ErrInvalidExecutionName) {
		t.Errorf("FormatExecutionName(slash in id) err = %v, want ErrInvalidExecutionName", err)
	}
	if _, err := FormatExecutionName("publishers/acme/writeBookJobs/j1", "-"); !errors.Is(err, ErrInvalidExecutionName) {
		t.Errorf("FormatExecutionName(wildcard id) err = %v, want ErrInvalidExecutionName", err)
	}
	if _, _, err := ParseExecutionName("publishers/acme/writeBookJobs/j1/runs/e1"); !errors.Is(err, ErrInvalidExecutionName) {
		t.Errorf("ParseExecutionName(wrong subcollection) err = %v, want ErrInvalidExecutionName", err)
	}
	if _, _, err := ParseExecutionName("executions/e1"); !errors.Is(err, ErrInvalidExecutionName) {
		t.Errorf("ParseExecutionName(no parent job) err = %v, want ErrInvalidExecutionName", err)
	}
}

func TestExecutionValidateCloneAndTransition(t *testing.T) {
	base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	job := "publishers/acme/writeBookJobs/j1"
	execName := job + "/executions/e1"
	opName := job + "/operations/op-1"
	failErr := aipstatus.MustNew(aipstatus.CodeInternal, "Job crashed.", aipstatus.ErrorInfo{Reason: "JOB_CRASHED", Domain: DefaultErrorDomain})

	var nilExec *Execution
	assertStatusError(t, nilExec.Validate(), aipstatus.CodeInvalidArgument, ReasonInvalidExecution, ErrInvalidExecution, DefaultErrorDomain)
	assertStatusError(t, nilExec.Transition(ExecutionStateRunning, base), aipstatus.CodeInvalidArgument, ReasonInvalidExecution, ErrInvalidExecution, DefaultErrorDomain)

	exec := Execution{
		Name:       execName,
		Job:        job,
		Operation:  opName,
		State:      ExecutionStatePending,
		Metadata:   &Payload{TypeURL: "example.com/Meta", Data: []byte("init")},
		CreateTime: base,
	}
	if err := exec.Validate(); err != nil {
		t.Fatalf("pending Validate() err = %v", err)
	}

	cloned := exec.Clone()
	if diff := cmp.Diff(exec, cloned); diff != "" {
		t.Errorf("Clone() mismatch (-want +got):\n%s", diff)
	}
	cloned.Metadata.Data[0] = 'X'
	if string(exec.Metadata.Data) != "init" {
		t.Errorf("Clone() mutation leaked into original")
	}

	err := exec.Transition(ExecutionStateSucceeded, base.Add(time.Second))
	assertStatusError(t, err, aipstatus.CodeFailedPrecondition, ReasonInvalidStateTransition, ErrInvalidStateTransition, DefaultErrorDomain)
	if exec.State != ExecutionStatePending {
		t.Errorf("failed transition mutated State to %s", exec.State)
	}

	if err := exec.Transition(ExecutionStateRunning, base.Add(time.Second), TransitionOptions{}, TransitionOptions{}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("Transition(multiple opts) err = %v, want ErrInvalidOption", err)
	}
	if err := exec.Transition(ExecutionStateRunning, base.Add(-time.Second)); !errors.Is(err, ErrInvalidExecution) {
		t.Errorf("Transition(start before create) err = %v, want ErrInvalidExecution", err)
	}
	if exec.State != ExecutionStatePending {
		t.Errorf("failed timestamp transition mutated State to %s", exec.State)
	}

	runMeta := &Payload{TypeURL: "example.com/Meta", Data: []byte("running")}
	if err := exec.Transition(ExecutionStateRunning, base.Add(time.Second), TransitionOptions{Metadata: runMeta}); err != nil {
		t.Fatalf("Transition(Running) err = %v", err)
	}
	if exec.State != ExecutionStateRunning || !exec.StartTime.Equal(base.Add(time.Second)) || !exec.Metadata.Equal(runMeta) {
		t.Fatalf("after Running = %+v", exec)
	}

	resPayload := &Payload{TypeURL: "example.com/Result", Data: []byte("done")}
	if err := exec.Transition(ExecutionStateSucceeded, base.Add(5*time.Second), TransitionOptions{Result: resPayload}); err != nil {
		t.Fatalf("Transition(Succeeded) err = %v", err)
	}
	if exec.State != ExecutionStateSucceeded || !exec.Result.Equal(resPayload) || !exec.EndTime.Equal(base.Add(5*time.Second)) {
		t.Fatalf("after Succeeded = %+v", exec)
	}

	err = exec.Transition(ExecutionStateFailed, base.Add(6*time.Second), TransitionOptions{Error: failErr})
	assertStatusError(t, err, aipstatus.CodeFailedPrecondition, ReasonInvalidStateTransition, ErrInvalidStateTransition, DefaultErrorDomain)

	failExec := Execution{Name: execName, Job: job, State: ExecutionStateRunning, CreateTime: base, StartTime: base}
	if err := failExec.Transition(ExecutionStateFailed, base.Add(time.Second)); !errors.Is(err, ErrInvalidExecution) {
		t.Errorf("Transition(Failed without error) err = %v, want ErrInvalidExecution", err)
	}
	if err := failExec.Transition(ExecutionStateFailed, base.Add(time.Second), TransitionOptions{Error: errors.New("boom")}); err != nil {
		t.Fatalf("Transition(Failed plain error) err = %v", err)
	}
	if failExec.State != ExecutionStateFailed || aipstatus.CodeOf(failExec.Error) != aipstatus.CodeUnknown {
		t.Fatalf("failExec = %+v", failExec)
	}

	cancelExec := Execution{Name: execName, Job: job, State: ExecutionStatePending, CreateTime: base}
	if err := cancelExec.Transition(ExecutionStateCancelled, base.Add(time.Second)); err != nil {
		t.Fatalf("Transition(Cancelled) err = %v", err)
	}
	if cancelExec.State != ExecutionStateCancelled || cancelExec.Error != nil || !cancelExec.EndTime.Equal(base.Add(time.Second)) {
		t.Fatalf("cancelExec = %+v", cancelExec)
	}

	invalidExecs := []Execution{
		{Name: execName, Job: "publishers/other/writeBookJobs/j1", State: ExecutionStatePending},
		{Name: execName, Job: job, Operation: "books/1", State: ExecutionStatePending},
		{Name: execName, Job: job, State: ExecutionStateUnspecified},
		{Name: execName, Job: job, State: ExecutionStatePending, StartTime: base},
		{Name: execName, Job: job, State: ExecutionStateRunning, EndTime: base},
		{Name: execName, Job: job, State: ExecutionStateSucceeded},
		{Name: execName, Job: job, State: ExecutionStateFailed},
		{Name: execName, Job: job, State: ExecutionStateCancelled, Result: EmptyPayload()},
		{Name: execName, Job: job, State: ExecutionStateCancelled, Error: &aipstatus.Error{}},
		{Name: execName, Job: job, State: ExecutionStateSucceeded, Result: EmptyPayload(), CreateTime: base, StartTime: base.Add(2 * time.Second), EndTime: base.Add(time.Second)},
	}
	for i, bad := range invalidExecs {
		if err := bad.Validate(); err == nil {
			t.Errorf("invalidExecs[%d].Validate() = nil, want error (%+v)", i, bad)
		}
	}
}

func TestManagerRunJob(t *testing.T) {
	store := NewMemoryStore()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	mgr := MustNewManager(store, ManagerConfig{Clock: func() time.Time { return now }})
	ctx := context.Background()

	if _, err := mgr.RunJob(ctx, RunJobRequest{Job: "publishers/acme/books/1"}); !errors.Is(err, ErrInvalidJobName) {
		t.Errorf("RunJob(non-job) err = %v, want ErrInvalidJobName", err)
	}
	if _, err := mgr.RunJob(ctx, RunJobRequest{Job: "publishers/acme/jobs/sync"}); !errors.Is(err, ErrInvalidJobName) {
		t.Errorf("RunJob(unprefixed jobs default) err = %v, want ErrInvalidJobName", err)
	}
	if _, err := mgr.RunJob(ctx, RunJobRequest{Job: "publishers/acme/writeBookJobs/daily"}, RunJobOptions{ParallelPolicy: ParallelPolicy(9)}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("RunJob(invalid start option) err = %v, want ErrInvalidOption", err)
	}
	if _, err := mgr.RunJob(ctx, RunJobRequest{Job: "publishers/acme/writeBookJobs/daily"}, RunJobOptions{}, RunJobOptions{}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("RunJob(multiple opts) err = %v, want ErrInvalidOption", err)
	}

	jobName := "publishers/acme/writeBookJobs/daily"
	res, err := mgr.RunJob(ctx, RunJobRequest{
		Job:         jobName,
		ExecutionID: "exec-1",
		OperationID: "op-1",
		Metadata:    &Payload{TypeURL: "example.com/JobMeta", Data: []byte("queued")},
	})
	if err != nil {
		t.Fatalf("RunJob() err = %v", err)
	}
	if err := res.Operation.Validate(); err != nil {
		t.Errorf("Operation.Validate() err = %v", err)
	}
	if err := res.Execution.Validate(); err != nil {
		t.Errorf("Execution.Validate() err = %v", err)
	}
	wantExecName := jobName + "/executions/exec-1"
	wantOpName := jobName + "/operations/op-1"
	if res.Operation.Name != wantOpName || res.Operation.Target != jobName || res.Operation.Done {
		t.Errorf("RunJob Operation = %+v, want Name=%q Target=%q Done=false", res.Operation, wantOpName, jobName)
	}
	if res.Execution.Name != wantExecName || res.Execution.Operation != wantOpName || res.Execution.State != ExecutionStatePending {
		t.Errorf("RunJob Execution = %+v", res.Execution)
	}

	_, err = mgr.RunJob(ctx, RunJobRequest{
		Job:         jobName,
		ExecutionID: "exec-2",
		OperationID: "op-2",
	})
	assertStatusError(t, err, aipstatus.CodeAborted, ReasonParallelOperation, ErrParallelOperation, DefaultErrorDomain)

	preemptRes, err := mgr.RunJob(ctx, RunJobRequest{
		Job:         jobName,
		ExecutionID: "exec-3",
		OperationID: "op-3",
	}, RunJobOptions{ParallelPolicy: ParallelPolicyPreempt})
	if err != nil {
		t.Fatalf("RunJob(preempt) err = %v", err)
	}
	if preemptRes.Operation.Target != jobName || preemptRes.Operation.Done {
		t.Errorf("RunJob(preempt) Operation = %+v", preemptRes.Operation)
	}
	preemptedOp, err := mgr.Get(ctx, wantOpName)
	if err != nil {
		t.Fatalf("Get(preempted op-1) err = %v", err)
	}
	if !preemptedOp.Failed() || aipstatus.CodeOf(preemptedOp.Error) != aipstatus.CodeAborted || !errors.Is(preemptedOp.Error, ErrOperationPreempted) {
		t.Errorf("preempted op-1 = %+v, want ABORTED ErrOperationPreempted", preemptedOp)
	}

	beforeValLen := store.Len()
	valCtx := idempotency.WithValidateOnly(ctx, true)
	valRes, err := mgr.RunJob(valCtx, RunJobRequest{
		Job:         "publishers/acme/importJobs/sync",
		ExecutionID: "preview-1",
	})
	if err != nil {
		t.Fatalf("validate-only RunJob() err = %v", err)
	}
	if !valRes.Operation.Succeeded() || valRes.Operation.Name != "" {
		t.Errorf("validate-only Operation = %+v", valRes.Operation)
	}
	if valRes.Execution.State != ExecutionStateSucceeded || !valRes.Execution.Result.Equal(EmptyPayload()) {
		t.Errorf("validate-only Execution = %+v", valRes.Execution)
	}
	if err := valRes.Execution.Validate(); err != nil {
		t.Errorf("validate-only Execution.Validate() err = %v", err)
	}
	if store.Len() != beforeValLen {
		t.Errorf("validate-only RunJob mutated store: len=%d, want %d", store.Len(), beforeValLen)
	}

	bareJob := "publishers/acme/jobs/sync"
	bareRes, err := mgr.RunJob(ctx, RunJobRequest{
		Job:         bareJob,
		ExecutionID: "bare-1",
		OperationID: "bare-op-1",
	}, RunJobOptions{AllowUnprefixedJob: true})
	if err != nil {
		t.Fatalf("RunJob(AllowUnprefixedJob) err = %v", err)
	}
	if bareRes.Operation.Target != bareJob || bareRes.Execution.Name != bareJob+"/executions/bare-1" {
		t.Errorf("RunJob(AllowUnprefixedJob) = %+v", bareRes)
	}
	if err := bareRes.Execution.Validate(); err != nil {
		t.Errorf("bare Execution.Validate() err = %v", err)
	}
}

func BenchmarkParseExecutionName(b *testing.B) {
	name := "publishers/acme/writeBookJobs/daily-export/executions/550e8400-e29b-41d4-a716-446655440000"
	b.ReportAllocs()
	for b.Loop() {
		if _, _, err := ParseExecutionName(name); err != nil {
			b.Fatal(err)
		}
	}
}
