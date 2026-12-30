package lro

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/resourcename"
)

// ExecutionState describes the lifecycle state of a job [Execution].
type ExecutionState uint8

const (
	// ExecutionStateUnspecified is the zero, unset execution state.
	ExecutionStateUnspecified ExecutionState = iota
	// ExecutionStatePending indicates the execution has been accepted and is awaiting start.
	ExecutionStatePending
	// ExecutionStateRunning indicates the execution is currently in progress.
	ExecutionStateRunning
	// ExecutionStateSucceeded indicates the execution finished successfully with a result.
	ExecutionStateSucceeded
	// ExecutionStateFailed indicates the execution terminated with an error.
	ExecutionStateFailed
	// ExecutionStateCancelled indicates the execution was cancelled before completion.
	ExecutionStateCancelled
)

// Valid reports whether s is a defined non-unspecified [ExecutionState].
func (s ExecutionState) Valid() bool {
	return s >= ExecutionStatePending && s <= ExecutionStateCancelled
}

// IsTerminal reports whether s is [ExecutionStateSucceeded], [ExecutionStateFailed],
// or [ExecutionStateCancelled].
func (s ExecutionState) IsTerminal() bool {
	return s == ExecutionStateSucceeded || s == ExecutionStateFailed || s == ExecutionStateCancelled
}

// String returns the canonical uppercase name of s, or "EXECUTION_STATE(n)" for undefined values.
func (s ExecutionState) String() string {
	switch s {
	case ExecutionStateUnspecified:
		return "EXECUTION_STATE_UNSPECIFIED"
	case ExecutionStatePending:
		return "PENDING"
	case ExecutionStateRunning:
		return "RUNNING"
	case ExecutionStateSucceeded:
		return "SUCCEEDED"
	case ExecutionStateFailed:
		return "FAILED"
	case ExecutionStateCancelled:
		return "CANCELLED"
	default:
		return "EXECUTION_STATE(" + strconv.FormatUint(uint64(s), 10) + ")"
	}
}

// CanTransition reports whether transitioning an execution directly from s to next is permitted.
// Pending executions may transition to Running, Failed, or Cancelled; Running executions may
// transition to Succeeded, Failed, or Cancelled; terminal and unspecified states allow no transitions.
func (s ExecutionState) CanTransition(next ExecutionState) bool {
	switch s {
	case ExecutionStatePending:
		return next == ExecutionStateRunning || next == ExecutionStateFailed || next == ExecutionStateCancelled
	case ExecutionStateRunning:
		return next == ExecutionStateSucceeded || next == ExecutionStateFailed || next == ExecutionStateCancelled
	case ExecutionStateUnspecified, ExecutionStateSucceeded, ExecutionStateFailed, ExecutionStateCancelled:
		return false
	default:
		return false
	}
}

// ParseExecutionState parses an exact canonical uppercase [ExecutionState] name.
// Unrecognized strings return ([ExecutionStateUnspecified], false).
func ParseExecutionState(s string) (ExecutionState, bool) {
	switch s {
	case "EXECUTION_STATE_UNSPECIFIED":
		return ExecutionStateUnspecified, true
	case "PENDING":
		return ExecutionStatePending, true
	case "RUNNING":
		return ExecutionStateRunning, true
	case "SUCCEEDED":
		return ExecutionStateSucceeded, true
	case "FAILED":
		return ExecutionStateFailed, true
	case "CANCELLED":
		return ExecutionStateCancelled, true
	default:
		return ExecutionStateUnspecified, false
	}
}

// JobOptions configures [ValidateJobResourceType], [ValidateJobName],
// [FormatExecutionName], [ParseExecutionName], and [ValidateExecutionName].
// The zero value requires a descriptive prefix before "Job"/"Jobs" and uses [DefaultErrorDomain].
type JobOptions struct {
	// AllowUnprefixedJob relaxes validation to accept an unprefixed "Job" resource type and "jobs" collection.
	AllowUnprefixedJob bool
	// ErrorDomain overrides [DefaultErrorDomain] when non-empty. Must be printable non-whitespace ASCII.
	ErrorDomain string
}

// RunMethodOptions configures [ValidateRunMethodName].
// The zero value requires the method name to equal "Run" + jobType.Type() and uses [DefaultErrorDomain].
type RunMethodOptions struct {
	// AllowMismatchedJobType disables matching against jobType.Type(), validating only the "Run" UpperCamelCase prefix.
	AllowMismatchedJobType bool
	// ErrorDomain overrides [DefaultErrorDomain] when non-empty. Must be printable non-whitespace ASCII.
	ErrorDomain string
}

// TransitionOptions carries optional payloads and errors for [Execution.Transition].
type TransitionOptions struct {
	// Result supplies the terminal result payload for [ExecutionStateSucceeded] (defaults to [EmptyPayload] when nil).
	Result *Payload
	// Error supplies the failure or cancellation error for [ExecutionStateFailed] or [ExecutionStateCancelled].
	Error error
	// Metadata updates the execution metadata payload when non-nil.
	Metadata *Payload
}

// RunJobRequest carries the inputs for [Manager.RunJob].
// Metadata and Validate return values may be [*Payload] or any value encoded via the manager's [Codec].
type RunJobRequest struct {
	Job         string
	ExecutionID string
	OperationID string
	Metadata    any
	Validate    func(ctx context.Context) (any, error)
}

// RunJobOptions configures a single [Manager.RunJob] call.
// Zero fields require a prefixed job collection and inherit the manager's defaults.
type RunJobOptions struct {
	// AllowUnprefixedJob relaxes validation to accept an unprefixed "jobs" collection.
	AllowUnprefixedJob bool
	// ParallelPolicy overrides the manager's [ParallelPolicy] when non-zero.
	ParallelPolicy ParallelPolicy
	// ValidateOnlyMode overrides the manager's [ValidateOnlyMode] when non-zero.
	ValidateOnlyMode ValidateOnlyMode
	// ErrorDomain overrides the manager's error domain when non-empty.
	ErrorDomain string
}

// RunJobResult pairs the [Operation] started by [Manager.RunJob] with its linked
// child [Execution] record.
type RunJobResult struct {
	Operation Operation
	Execution Execution
}

type jobConfig struct {
	withoutPrefix bool
	errCfg        errorConfig
}

func resolveJobConfig(opts []JobOptions) (jobConfig, error) {
	if len(opts) > 1 {
		return jobConfig{}, fmt.Errorf("%w: at most one JobOptions may be provided", ErrInvalidOption)
	}
	if len(opts) == 0 {
		return jobConfig{}, nil
	}
	o := opts[0]
	errCfg, err := buildErrorConfig(o.ErrorDomain)
	if err != nil {
		return jobConfig{}, err
	}
	return jobConfig{
		withoutPrefix: o.AllowUnprefixedJob,
		errCfg:        errCfg,
	}, nil
}

type runMethodConfig struct {
	withoutMatchingJobType bool
	errCfg                 errorConfig
}

func resolveRunMethodConfig(opts []RunMethodOptions) (runMethodConfig, error) {
	if len(opts) > 1 {
		return runMethodConfig{}, fmt.Errorf("%w: at most one RunMethodOptions may be provided", ErrInvalidOption)
	}
	if len(opts) == 0 {
		return runMethodConfig{}, nil
	}
	o := opts[0]
	errCfg, err := buildErrorConfig(o.ErrorDomain)
	if err != nil {
		return runMethodConfig{}, err
	}
	return runMethodConfig{
		withoutMatchingJobType: o.AllowMismatchedJobType,
		errCfg:                 errCfg,
	}, nil
}

// ValidateJobResourceType checks that rt is a non-zero [resourcename.ResourceType]
// whose type name ends with "Job" and includes a descriptive prefix unless
// [JobOptions.AllowUnprefixedJob] is true. Validation failures return an
// [*aipstatus.Error] wrapping [ErrInvalidJobName]; invalid options return [ErrInvalidOption].
func ValidateJobResourceType(rt resourcename.ResourceType, opts ...JobOptions) error {
	cfg, err := resolveJobConfig(opts)
	if err != nil {
		return err
	}
	return validateJobResourceType(rt, cfg)
}

func validateJobResourceType(rt resourcename.ResourceType, cfg jobConfig) error {
	if rt.IsZero() {
		return cfg.errCfg.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidJobName,
			ErrInvalidJobName,
			"Job resource type must not be zero.",
			nil,
		)
	}
	typeName := rt.Type()
	if !strings.HasSuffix(typeName, "Job") {
		return cfg.errCfg.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidJobName,
			ErrInvalidJobName,
			"Job resource type name must end with 'Job'.",
			nil,
		)
	}
	if !cfg.withoutPrefix && typeName == "Job" {
		return cfg.errCfg.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidJobName,
			ErrInvalidJobName,
			"Job resource type name must include a descriptive prefix before 'Job'.",
			nil,
		)
	}
	return nil
}

// ValidateJobName checks that name is a wildcard-free relative resource name whose
// terminal collection segment is a lowerCamelCase identifier ending with "Jobs"
// (or "jobs" when [JobOptions.AllowUnprefixedJob] is true) and whose optional parent is valid.
// Validation failures return an [*aipstatus.Error] wrapping [ErrInvalidJobName];
// invalid options return [ErrInvalidOption].
func ValidateJobName(name string, opts ...JobOptions) error {
	cfg, err := resolveJobConfig(opts)
	if err != nil {
		return err
	}
	return validateJobName(name, cfg)
}

func validateJobName(name string, cfg jobConfig) error {
	if err := resourcename.Validate(name); err != nil {
		return cfg.errCfg.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidJobName,
			ErrInvalidJobName,
			"Job name must be a valid relative resource name without wildcards.",
			nil,
		)
	}

	lastSlash := strings.LastIndexByte(name, '/')
	if lastSlash <= 0 || lastSlash == len(name)-1 {
		return cfg.errCfg.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidJobName,
			ErrInvalidJobName,
			"Job name must include a job collection and resource ID.",
			nil,
		)
	}

	prefix := name[:lastSlash]
	colSlash := strings.LastIndexByte(prefix, '/')
	var parent, collection string
	if colSlash < 0 {
		collection = prefix
	} else {
		parent = prefix[:colSlash]
		collection = prefix[colSlash+1:]
	}

	if parent != "" {
		if err := resourcename.Validate(parent); err != nil {
			return cfg.errCfg.newError(
				aipstatus.CodeInvalidArgument,
				ReasonInvalidJobName,
				ErrInvalidJobName,
				"Job parent must be a valid relative resource name without wildcards.",
				nil,
			)
		}
	}

	if !isValidJobCollection(collection, cfg.withoutPrefix) {
		return cfg.errCfg.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidJobName,
			ErrInvalidJobName,
			"Job collection identifier must end with 'Jobs'.",
			nil,
		)
	}
	return nil
}

func isValidJobCollection(collection string, withoutPrefix bool) bool {
	if !isValidLowerCamelASCII(collection) {
		return false
	}
	if collection == "jobs" {
		return withoutPrefix
	}
	return strings.HasSuffix(collection, "Jobs") && len(collection) > len("Jobs")
}

// ValidateRunMethodName verifies that methodName is an UpperCamelCase RPC name starting
// with "Run" followed by an uppercase suffix matching jobType.Type() (unless
// [RunMethodOptions.AllowMismatchedJobType] is true). Validation failures return an
// [*aipstatus.Error] wrapping [ErrInvalidJobName]; invalid options return [ErrInvalidOption].
func ValidateRunMethodName(methodName string, jobType resourcename.ResourceType, opts ...RunMethodOptions) error {
	cfg, err := resolveRunMethodConfig(opts)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(methodName, "Run") || len(methodName) <= len("Run") || !isValidUpperCamelASCII(methodName) || !isUpperASCII(methodName[len("Run")]) {
		return cfg.errCfg.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidJobName,
			ErrInvalidJobName,
			"Run method name must begin with 'Run' followed by an UpperCamelCase suffix.",
			nil,
		)
	}
	if cfg.withoutMatchingJobType {
		return nil
	}
	if err := validateJobResourceType(jobType, jobConfig{withoutPrefix: true, errCfg: cfg.errCfg}); err != nil {
		return err
	}
	if methodName != "Run"+jobType.Type() {
		return cfg.errCfg.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidJobName,
			ErrInvalidJobName,
			fmt.Sprintf("Run method name %q must match 'Run%s'.", methodName, jobType.Type()),
			nil,
		)
	}
	return nil
}

// FormatExecutionName validates jobName and executionID and returns
// "{jobName}/executions/{executionID}". Invalid job names wrap [ErrInvalidJobName];
// invalid execution IDs wrap [ErrInvalidExecutionName]; invalid options return [ErrInvalidOption].
func FormatExecutionName(jobName, executionID string, opts ...JobOptions) (string, error) {
	cfg, err := resolveJobConfig(opts)
	if err != nil {
		return "", err
	}
	return formatExecutionName(jobName, executionID, cfg)
}

func formatExecutionName(jobName, executionID string, cfg jobConfig) (string, error) {
	if err := validateJobName(jobName, cfg); err != nil {
		return "", err
	}
	if executionID == "" || strings.ContainsRune(executionID, '/') {
		return "", cfg.errCfg.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidExecutionName,
			ErrInvalidExecutionName,
			"Execution ID must be a non-empty single path segment.",
			nil,
		)
	}
	candidate := jobName + "/executions/" + executionID
	if err := resourcename.Validate(candidate); err != nil {
		return "", cfg.errCfg.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidExecutionName,
			ErrInvalidExecutionName,
			"Execution name must be a valid relative resource name without wildcards.",
			nil,
		)
	}
	return candidate, nil
}

// ParseExecutionName validates name as "{job}/executions/{execution}" and returns
// the parent job resource name and execution ID. Validation failures return an
// [*aipstatus.Error] wrapping [ErrInvalidExecutionName]; invalid options return [ErrInvalidOption].
func ParseExecutionName(name string, opts ...JobOptions) (string, string, error) {
	cfg, err := resolveJobConfig(opts)
	if err != nil {
		return "", "", err
	}
	return parseExecutionName(name, cfg)
}

func parseExecutionName(name string, cfg jobConfig) (string, string, error) {
	if err := resourcename.Validate(name); err != nil {
		return "", "", cfg.errCfg.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidExecutionName,
			ErrInvalidExecutionName,
			"Execution name must be a valid relative resource name without wildcards.",
			nil,
		)
	}
	lastSlash := strings.LastIndexByte(name, '/')
	if lastSlash <= 0 || lastSlash == len(name)-1 {
		return "", "", cfg.errCfg.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidExecutionName,
			ErrInvalidExecutionName,
			"Execution name must have format '{job}/executions/{execution}'.",
			nil,
		)
	}
	execID := name[lastSlash+1:]
	jobName, ok := strings.CutSuffix(name[:lastSlash], "/executions")
	if !ok || jobName == "" {
		return "", "", cfg.errCfg.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidExecutionName,
			ErrInvalidExecutionName,
			"Execution name must have format '{job}/executions/{execution}'.",
			nil,
		)
	}
	if err := validateJobName(jobName, cfg); err != nil {
		return "", "", cfg.errCfg.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidExecutionName,
			ErrInvalidExecutionName,
			"Execution parent must be a valid job resource name.",
			nil,
		)
	}
	return jobName, execID, nil
}

// ValidateExecutionName validates that name has the form "{job}/executions/{execution}"
// under opts, returning an [*aipstatus.Error] wrapping [ErrInvalidExecutionName] on failure.
func ValidateExecutionName(name string, opts ...JobOptions) error {
	_, _, err := ParseExecutionName(name, opts...)
	return err
}

// Execution represents an individual run of a job resource stored under its
// "/executions/{execution}" sub-collection, along with its linked [Operation] name,
// lifecycle [ExecutionState], metadata, outcome, and timestamps.
type Execution struct {
	Name       string
	Job        string
	Operation  string
	State      ExecutionState
	Metadata   *Payload
	Result     *Payload
	Error      *aipstatus.Error
	CreateTime time.Time
	StartTime  time.Time
	EndTime    time.Time
}

// Validate verifies all [Execution] invariants: valid Name matching Job, optional
// valid Operation name, valid non-unspecified State, state-consistent Result/Error
// and StartTime/EndTime fields, valid payloads, and monotonic timestamps
// (CreateTime <= StartTime <= EndTime).
func (e *Execution) Validate() error {
	if e == nil {
		return errorConfig{}.newError(aipstatus.CodeInvalidArgument, ReasonInvalidExecution, ErrInvalidExecution, "Execution must not be nil.", nil)
	}
	jobFromName, _, err := parseExecutionName(e.Name, jobConfig{withoutPrefix: true})
	if err != nil {
		return err
	}
	if e.Job != jobFromName {
		return errorConfig{}.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidExecution,
			ErrInvalidExecution,
			"Execution job name must match the parent job in execution name.",
			nil,
		)
	}
	if e.Operation != "" {
		if err := validateOperationName(e.Operation, errorConfig{}); err != nil {
			return err
		}
	}
	if !e.State.Valid() {
		return errorConfig{}.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidExecution,
			ErrInvalidExecution,
			"Execution state must be a valid non-unspecified state.",
			nil,
		)
	}
	if e.Metadata != nil {
		if err := validatePayload(e.Metadata, errorConfig{}); err != nil {
			return err
		}
	}
	if err := validateExecutionOutcome(e); err != nil {
		return err
	}
	return validateExecutionTimes(e)
}

func validateExecutionOutcome(e *Execution) error {
	switch e.State {
	case ExecutionStatePending:
		if e.Result != nil || e.Error != nil || !e.StartTime.IsZero() || !e.EndTime.IsZero() {
			return errorConfig{}.newError(
				aipstatus.CodeInvalidArgument,
				ReasonInvalidExecution,
				ErrInvalidExecution,
				"Pending execution must not carry result, error, start time, or end time.",
				nil,
			)
		}
		return nil
	case ExecutionStateRunning:
		if e.Result != nil || e.Error != nil || !e.EndTime.IsZero() {
			return errorConfig{}.newError(
				aipstatus.CodeInvalidArgument,
				ReasonInvalidExecution,
				ErrInvalidExecution,
				"Running execution must not carry result, error, or end time.",
				nil,
			)
		}
		return nil
	case ExecutionStateSucceeded:
		if e.Result == nil || e.Error != nil {
			return errorConfig{}.newError(
				aipstatus.CodeInvalidArgument,
				ReasonInvalidExecution,
				ErrInvalidExecution,
				"Succeeded execution must carry a result and no error.",
				nil,
			)
		}
		return validatePayload(e.Result, errorConfig{})
	case ExecutionStateFailed:
		if e.Error == nil || e.Result != nil || !e.Error.Code().IsError() {
			return errorConfig{}.newError(
				aipstatus.CodeInvalidArgument,
				ReasonInvalidExecution,
				ErrInvalidExecution,
				"Failed execution must carry a non-OK error and no result.",
				nil,
			)
		}
		return nil
	case ExecutionStateCancelled:
		if e.Result != nil {
			return errorConfig{}.newError(
				aipstatus.CodeInvalidArgument,
				ReasonInvalidExecution,
				ErrInvalidExecution,
				"Cancelled execution must not carry a result.",
				nil,
			)
		}
		if e.Error != nil && !e.Error.Code().IsError() {
			return errorConfig{}.newError(
				aipstatus.CodeInvalidArgument,
				ReasonInvalidExecution,
				ErrInvalidExecution,
				"Cancelled execution error must have a non-OK canonical status code.",
				nil,
			)
		}
		return nil
	default:
		return errorConfig{}.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidExecution,
			ErrInvalidExecution,
			"Execution state is invalid.",
			nil,
		)
	}
}

func validateExecutionTimes(e *Execution) error {
	if !e.CreateTime.IsZero() && !e.StartTime.IsZero() && e.StartTime.Before(e.CreateTime) {
		return errorConfig{}.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidExecution,
			ErrInvalidExecution,
			"Execution start time must not precede create time.",
			nil,
		)
	}
	if !e.CreateTime.IsZero() && !e.EndTime.IsZero() && e.EndTime.Before(e.CreateTime) {
		return errorConfig{}.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidExecution,
			ErrInvalidExecution,
			"Execution end time must not precede create time.",
			nil,
		)
	}
	if !e.StartTime.IsZero() && !e.EndTime.IsZero() && e.EndTime.Before(e.StartTime) {
		return errorConfig{}.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidExecution,
			ErrInvalidExecution,
			"Execution end time must not precede start time.",
			nil,
		)
	}
	return nil
}

// Clone returns a copy of e with defensively cloned Metadata and Result payloads,
// or the zero [Execution] if e is nil.
func (e *Execution) Clone() Execution {
	if e == nil {
		return Execution{}
	}
	out := *e
	out.Metadata = e.Metadata.Clone()
	out.Result = e.Result.Clone()
	return out
}

type transitionConfig struct {
	result   *Payload
	err      error
	metadata *Payload
}

func resolveTransitionConfig(opts []TransitionOptions) (transitionConfig, error) {
	if len(opts) > 1 {
		return transitionConfig{}, fmt.Errorf("%w: at most one TransitionOptions may be provided", ErrInvalidOption)
	}
	if len(opts) == 0 {
		return transitionConfig{}, nil
	}
	o := opts[0]
	return transitionConfig{
		result:   o.Result.Clone(),
		err:      o.Error,
		metadata: o.Metadata.Clone(),
	}, nil
}

// Transition atomically advances e to next at timestamp now, applying any metadata,
// result, or error supplied in opts.
//
// Disallowed state transitions fail with [aipstatus.CodeFailedPrecondition] wrapping
// [ErrInvalidStateTransition]. Transitioning to [ExecutionStateSucceeded] with a nil
// Result defaults Result to [EmptyPayload]. Passing more than one [TransitionOptions]
// returns [ErrInvalidOption]. On any error, e is left unmodified.
func (e *Execution) Transition(next ExecutionState, now time.Time, opts ...TransitionOptions) error {
	if e == nil {
		return errorConfig{}.newError(aipstatus.CodeInvalidArgument, ReasonInvalidExecution, ErrInvalidExecution, "Execution must not be nil.", nil)
	}
	cfg, err := resolveTransitionConfig(opts)
	if err != nil {
		return err
	}
	if !e.State.CanTransition(next) {
		return errorConfig{}.newError(
			aipstatus.CodeFailedPrecondition,
			ReasonInvalidStateTransition,
			ErrInvalidStateTransition,
			fmt.Sprintf("Cannot transition execution from %s to %s.", e.State, next),
			map[string]string{
				"from": e.State.String(),
				"to":   next.String(),
			},
		)
	}

	candidate := e.Clone()
	ts := normalizeTime(now)
	candidate.State = next
	if cfg.metadata != nil {
		candidate.Metadata = cfg.metadata.Clone()
	}

	if err := applyTransitionOutcome(&candidate, next, ts, cfg); err != nil {
		return err
	}
	if err := candidate.Validate(); err != nil {
		return err
	}
	*e = candidate
	return nil
}

func applyTransitionOutcome(
	candidate *Execution,
	next ExecutionState,
	ts time.Time,
	cfg transitionConfig,
) error {
	switch next {
	case ExecutionStateRunning:
		return applyRunningTransition(candidate, ts, cfg)
	case ExecutionStateSucceeded:
		return applySucceededTransition(candidate, ts, cfg)
	case ExecutionStateFailed:
		return applyFailedTransition(candidate, ts, cfg)
	case ExecutionStateCancelled:
		return applyCancelledTransition(candidate, ts, cfg)
	default:
		return errorConfig{}.newError(
			aipstatus.CodeFailedPrecondition,
			ReasonInvalidStateTransition,
			ErrInvalidStateTransition,
			fmt.Sprintf("Cannot transition execution to %s.", next),
			nil,
		)
	}
}

func applyRunningTransition(candidate *Execution, ts time.Time, cfg transitionConfig) error {
	if cfg.result != nil || cfg.err != nil {
		return errorConfig{}.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidExecution,
			ErrInvalidExecution,
			"Running transition must not include a result or error.",
			nil,
		)
	}
	if !ts.IsZero() {
		candidate.StartTime = ts
	}
	return nil
}

func applySucceededTransition(candidate *Execution, ts time.Time, cfg transitionConfig) error {
	if cfg.err != nil {
		return errorConfig{}.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidExecution,
			ErrInvalidExecution,
			"Succeeded transition must not include an error.",
			nil,
		)
	}
	if cfg.result != nil {
		candidate.Result = cfg.result.Clone()
	} else {
		candidate.Result = EmptyPayload()
	}
	candidate.Error = nil
	if !ts.IsZero() {
		candidate.EndTime = ts
	}
	return nil
}

func applyFailedTransition(candidate *Execution, ts time.Time, cfg transitionConfig) error {
	if cfg.result != nil {
		return errorConfig{}.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidExecution,
			ErrInvalidExecution,
			"Failed transition must not include a result.",
			nil,
		)
	}
	statusErr, err := normalizeExecutionFailureError(cfg.err)
	if err != nil {
		return err
	}
	candidate.Result = nil
	candidate.Error = statusErr
	if !ts.IsZero() {
		candidate.EndTime = ts
	}
	return nil
}

func applyCancelledTransition(candidate *Execution, ts time.Time, cfg transitionConfig) error {
	if cfg.result != nil {
		return errorConfig{}.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidExecution,
			ErrInvalidExecution,
			"Cancelled transition must not include a result.",
			nil,
		)
	}
	candidate.Result = nil
	if cfg.err != nil {
		statusErr, err := normalizeExecutionFailureError(cfg.err)
		if err != nil {
			return err
		}
		candidate.Error = statusErr
	}
	if !ts.IsZero() {
		candidate.EndTime = ts
	}
	return nil
}

func normalizeExecutionFailureError(opErr error) (*aipstatus.Error, error) {
	if opErr == nil {
		return nil, errorConfig{}.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidExecution,
			ErrInvalidExecution,
			"Execution failure error must not be nil.",
			nil,
		)
	}
	statusErr, err := normalizeFailureError(opErr, errorConfig{})
	if err != nil {
		return nil, errorConfig{}.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidExecution,
			ErrInvalidExecution,
			"Execution failure error must have a non-OK canonical status code.",
			nil,
		)
	}
	return statusErr, nil
}

// RunJob validates req.Job (requiring a descriptive prefix on the job collection
// unless [RunJobOptions.AllowUnprefixedJob] is true), formats a child execution
// resource name under req.Job, starts a long-running [Operation] scoped to and
// targeting req.Job so parallel policies apply per job, and returns both the
// [Operation] and an initialized [Execution].
//
// Under validate-only mode with [ValidateOnlyDoneOperation], no store writes occur and
// the returned [Execution] reflects the synchronous preview result in [ExecutionStateSucceeded].
func (m *Manager) RunJob(ctx context.Context, req RunJobRequest, opts ...RunJobOptions) (RunJobResult, error) {
	if err := m.checkInitialized(ctx); err != nil {
		return RunJobResult{}, err
	}
	if len(opts) > 1 {
		return RunJobResult{}, fmt.Errorf("%w: at most one RunJobOptions may be provided", ErrInvalidOption)
	}

	var allowUnprefixed bool
	var startOpts StartOptions
	if len(opts) == 1 {
		o := opts[0]
		allowUnprefixed = o.AllowUnprefixedJob
		startOpts = StartOptions{
			ParallelPolicy:   o.ParallelPolicy,
			ValidateOnlyMode: o.ValidateOnlyMode,
			ErrorDomain:      o.ErrorDomain,
		}
	}

	startCfg, err := resolveStartConfig([]StartOptions{startOpts})
	if err != nil {
		return RunJobResult{}, err
	}
	errCfg := m.errCfg.merge(startCfg.errCfg)

	jCfg := jobConfig{
		withoutPrefix: allowUnprefixed,
		errCfg:        errCfg,
	}
	if err := validateJobName(req.Job, jCfg); err != nil {
		return RunJobResult{}, err
	}

	execID := req.ExecutionID
	if execID == "" {
		execID = m.idGen()
	}
	execName, err := formatExecutionName(req.Job, execID, jCfg)
	if err != nil {
		return RunJobResult{}, err
	}

	op, err := m.Start(ctx, StartRequest{
		Parent:      req.Job,
		OperationID: req.OperationID,
		Target:      req.Job,
		Metadata:    req.Metadata,
		Validate:    req.Validate,
	}, startOpts)
	if err != nil {
		return RunJobResult{}, err
	}

	exec := Execution{
		Name:       execName,
		Job:        req.Job,
		Operation:  op.Name,
		State:      ExecutionStatePending,
		Metadata:   op.Metadata.Clone(),
		CreateTime: op.CreateTime,
	}
	if op.Done && op.Succeeded() {
		exec.State = ExecutionStateSucceeded
		exec.Result = op.Response.Clone()
		exec.StartTime = op.CreateTime
		exec.EndTime = op.CreateTime
	}

	return RunJobResult{
		Operation: op,
		Execution: exec,
	}, nil
}

func isLowerASCII(b byte) bool {
	return b >= 'a' && b <= 'z'
}

func isUpperASCII(b byte) bool {
	return b >= 'A' && b <= 'Z'
}

func isDigitASCII(b byte) bool {
	return b >= '0' && b <= '9'
}

func isValidLowerCamelASCII(s string) bool {
	if s == "" || !isLowerASCII(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		b := s[i]
		if !isLowerASCII(b) && !isUpperASCII(b) && !isDigitASCII(b) {
			return false
		}
	}
	return true
}

func isValidUpperCamelASCII(s string) bool {
	if s == "" || !isUpperASCII(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		b := s[i]
		if !isLowerASCII(b) && !isUpperASCII(b) && !isDigitASCII(b) {
			return false
		}
	}
	return true
}
