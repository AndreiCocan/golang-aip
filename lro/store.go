package lro

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/pagination"
)

// ParallelPolicy controls how [Store.Create] handles a new active operation targeting
// a resource that already has one or more active operations in progress.
// The zero value [ParallelPolicyUnspecified] normalizes to [ParallelPolicyReject] in
// [ManagerConfig] and [Store.Create], and inherits the manager default in [StartOptions]
// and [RunJobOptions].
type ParallelPolicy uint8

const (
	// ParallelPolicyUnspecified selects the default or inherited parallel policy.
	ParallelPolicyUnspecified ParallelPolicy = iota
	// ParallelPolicyReject rejects a concurrent operation on the same target with [aipstatus.CodeAborted] wrapping [ErrParallelOperation].
	ParallelPolicyReject
	// ParallelPolicyAllow permits multiple active operations on the same target simultaneously.
	ParallelPolicyAllow
	// ParallelPolicyQueue accepts multiple active operations on the same target so a worker may process them in order.
	ParallelPolicyQueue
	// ParallelPolicyPreempt aborts existing active operations on the same target before storing the new operation.
	ParallelPolicyPreempt
)

// Valid reports whether p is a concrete [ParallelPolicy] constant
// ([ParallelPolicyReject] through [ParallelPolicyPreempt]).
func (p ParallelPolicy) Valid() bool {
	return p >= ParallelPolicyReject && p <= ParallelPolicyPreempt
}

// String returns the canonical uppercase name of p, or "PARALLEL_POLICY(n)" for undefined values.
func (p ParallelPolicy) String() string {
	switch p {
	case ParallelPolicyUnspecified:
		return "UNSPECIFIED"
	case ParallelPolicyReject:
		return "REJECT"
	case ParallelPolicyAllow:
		return "ALLOW"
	case ParallelPolicyQueue:
		return "QUEUE"
	case ParallelPolicyPreempt:
		return "PREEMPT"
	default:
		return "PARALLEL_POLICY(" + strconv.FormatUint(uint64(p), 10) + ")"
	}
}

func normalizeParallelPolicy(p ParallelPolicy) ParallelPolicy {
	if p == ParallelPolicyUnspecified {
		return ParallelPolicyReject
	}
	return p
}

// CreateRequest carries the inputs to [Store.Create].
type CreateRequest struct {
	Operation         Operation
	ParallelPolicy    ParallelPolicy
	PreemptError      *aipstatus.Error
	PreemptExpireTime time.Time
}

// CreateResult reports the newly stored [Operation] and the sorted names of any
// prior active operations aborted under [ParallelPolicyPreempt].
type CreateResult struct {
	Operation Operation
	Preempted []string
}

// CompleteRequest carries the terminal outcome and timestamps for [Store.Complete].
// Exactly one of Response or Error must be non-nil.
type CompleteRequest struct {
	Name       string
	Response   *Payload
	Error      *aipstatus.Error
	Metadata   *Payload
	UpdateTime time.Time
	ExpireTime time.Time
}

// StoreListRequest specifies filtering, keyset cursor resume position, and page
// limit for [Store.List]. Results are ordered by (CreateTime DESC, Name DESC) and
// After, when non-nil and non-zero, must carry keys [TimeKey(CreateTime), StringKey(Name)].
type StoreListRequest struct {
	Parent     string
	AllParents bool
	Target     string
	ActiveOnly bool
	After      *pagination.Cursor
	Limit      int
}

// Store persists long-running [Operation] records for a [Manager].
//
// Implementations must be safe for concurrent use, normalize [ParallelPolicyUnspecified]
// to [ParallelPolicyReject] and atomically enforce [ParallelPolicy] semantics during
// [Store.Create], reject duplicate operation names with [ErrAlreadyExists], fence
// completed operations in [Store.UpdateMetadata] and [Store.Complete] with
// [ErrOperationDone], keep [Store.Cancel] and [Store.Delete] decoupled, return
// [Store.List] results ordered by (CreateTime DESC, Name DESC), and defensively clone
// mutable payload byte slices.
type Store interface {
	Create(ctx context.Context, req CreateRequest) (CreateResult, error)
	Get(ctx context.Context, name string) (Operation, error)
	UpdateMetadata(ctx context.Context, name string, metadata *Payload, updateTime time.Time) (Operation, error)
	Complete(ctx context.Context, req CompleteRequest) (Operation, error)
	Cancel(ctx context.Context, name string, updateTime time.Time) (Operation, error)
	Delete(ctx context.Context, name string) error
	List(ctx context.Context, req StoreListRequest) ([]Operation, error)
	DeleteExpired(ctx context.Context, before time.Time) (int, error)
}

// MemoryStore is an in-memory, concurrency-safe implementation of [Store].
// The zero value is ready for immediate use. All stored timestamps are normalized
// to UTC with monotonic clock readings stripped, and payload byte slices are
// defensively cloned on both writes and reads.
type MemoryStore struct {
	mu  sync.Mutex
	ops map[string]Operation
}

// NewMemoryStore constructs an initialized empty [*MemoryStore].
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		ops: make(map[string]Operation),
	}
}

// Len returns the current number of operations stored in s, or 0 if s is nil.
func (s *MemoryStore) Len() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.ops)
}

func (s *MemoryStore) checkContext(ctx context.Context) error {
	if s == nil {
		return fmt.Errorf("%w: nil memory store", ErrInvalidOption)
	}
	if ctx == nil {
		return fmt.Errorf("%w: context must not be nil", ErrInvalidOption)
	}
	return ctx.Err()
}

// Create validates and stores req.Operation while atomically enforcing req.ParallelPolicy
// (normalizing [ParallelPolicyUnspecified] to [ParallelPolicyReject]) against active
// operations sharing the same non-empty Target.
func (s *MemoryStore) Create(ctx context.Context, req CreateRequest) (CreateResult, error) {
	if err := s.checkContext(ctx); err != nil {
		return CreateResult{}, err
	}
	policy := normalizeParallelPolicy(req.ParallelPolicy)
	if !policy.Valid() {
		return CreateResult{}, fmt.Errorf("%w: invalid parallel policy %s", ErrInvalidOption, req.ParallelPolicy)
	}

	op := req.Operation.Clone()
	op.CreateTime = normalizeTime(op.CreateTime)
	op.UpdateTime = normalizeTime(op.UpdateTime)
	op.ExpireTime = normalizeTime(op.ExpireTime)
	preemptExpireTime := normalizeTime(req.PreemptExpireTime)

	if err := ValidateOperationName(op.Name); err != nil {
		return CreateResult{}, err
	}
	if err := op.Validate(); err != nil {
		return CreateResult{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.ops[op.Name]; exists {
		return CreateResult{}, errorConfig{}.newError(
			aipstatus.CodeAlreadyExists,
			ReasonOperationAlreadyExists,
			ErrAlreadyExists,
			fmt.Sprintf("Operation %q already exists.", op.Name),
			map[string]string{"operation": op.Name},
		)
	}

	preempted, err := s.applyParallelPolicyLocked(op, policy, req.PreemptError, preemptExpireTime)
	if err != nil {
		return CreateResult{}, err
	}

	if s.ops == nil {
		s.ops = make(map[string]Operation)
	}
	s.ops[op.Name] = op

	return CreateResult{
		Operation: op.Clone(),
		Preempted: preempted,
	}, nil
}

func (s *MemoryStore) applyParallelPolicyLocked(
	op Operation,
	policy ParallelPolicy,
	preemptErr *aipstatus.Error,
	preemptExpireTime time.Time,
) ([]string, error) {
	if op.Target == "" || op.Done {
		return nil, nil
	}

	switch policy {
	case ParallelPolicyReject:
		for _, existing := range s.ops {
			if !existing.Done && existing.Target == op.Target {
				return nil, errorConfig{}.newError(
					aipstatus.CodeAborted,
					ReasonParallelOperation,
					ErrParallelOperation,
					fmt.Sprintf("An operation is already in progress for target %q.", op.Target),
					map[string]string{
						"target":    op.Target,
						"operation": existing.Name,
					},
				)
			}
		}
		return nil, nil

	case ParallelPolicyPreempt:
		return s.preemptActiveLocked(op, preemptErr, preemptExpireTime)

	case ParallelPolicyAllow, ParallelPolicyQueue:
		return nil, nil

	default:
		return nil, fmt.Errorf("%w: invalid parallel policy %s", ErrInvalidOption, policy)
	}
}

func (s *MemoryStore) preemptActiveLocked(
	op Operation,
	preemptErr *aipstatus.Error,
	preemptExpireTime time.Time,
) ([]string, error) {
	var preempted []string
	for name, existing := range s.ops {
		if existing.Done || existing.Target != op.Target {
			continue
		}
		if !preemptExpireTime.IsZero() && !existing.CreateTime.IsZero() && preemptExpireTime.Before(existing.CreateTime) {
			return nil, errorConfig{}.newError(
				aipstatus.CodeInvalidArgument,
				ReasonInvalidOperation,
				ErrInvalidOperation,
				"Preempt expire time must not precede operation create time.",
				nil,
			)
		}
		preempted = append(preempted, name)
	}
	if len(preempted) == 0 {
		return nil, nil
	}

	errToStore := preemptErr
	if errToStore == nil || !errToStore.Code().IsError() {
		errToStore = errorConfig{}.newError(
			aipstatus.CodeAborted,
			ReasonOperationPreempted,
			ErrOperationPreempted,
			fmt.Sprintf("Operation was preempted by %s.", op.Name),
			map[string]string{"preempted_by": op.Name},
		)
	}

	for _, name := range preempted {
		existing := s.ops[name]
		existing.Done = true
		existing.Response = nil
		existing.Error = errToStore
		if !op.CreateTime.IsZero() && (existing.UpdateTime.IsZero() || existing.UpdateTime.Before(op.CreateTime)) {
			existing.UpdateTime = op.CreateTime
		}
		if !preemptExpireTime.IsZero() {
			existing.ExpireTime = preemptExpireTime
		}
		s.ops[name] = existing
	}
	slices.Sort(preempted)
	return preempted, nil
}

// Get returns a defensive copy of the operation identified by name, or an
// [*aipstatus.Error] wrapping [ErrNotFound] if no such operation exists.
func (s *MemoryStore) Get(ctx context.Context, name string) (Operation, error) {
	if err := s.checkContext(ctx); err != nil {
		return Operation{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	op, ok := s.ops[name]
	if !ok {
		return Operation{}, notFoundError(name)
	}
	return op.Clone(), nil
}

// UpdateMetadata replaces the progress metadata and update timestamp on an active
// operation. Missing operations fail with [ErrNotFound]; completed operations fail
// with [ErrOperationDone].
func (s *MemoryStore) UpdateMetadata(ctx context.Context, name string, metadata *Payload, updateTime time.Time) (Operation, error) {
	if err := s.checkContext(ctx); err != nil {
		return Operation{}, err
	}
	if metadata != nil {
		if err := metadata.Validate(); err != nil {
			return Operation{}, err
		}
	}

	ut := normalizeTime(updateTime)

	s.mu.Lock()
	defer s.mu.Unlock()

	op, ok := s.ops[name]
	if !ok {
		return Operation{}, notFoundError(name)
	}
	if op.Done {
		return Operation{}, operationDoneError(name)
	}
	if !ut.IsZero() {
		if !op.CreateTime.IsZero() && ut.Before(op.CreateTime) {
			return Operation{}, errorConfig{}.newError(
				aipstatus.CodeInvalidArgument,
				ReasonInvalidOperation,
				ErrInvalidOperation,
				"Operation update time must not precede create time.",
				nil,
			)
		}
		op.UpdateTime = ut
	}
	op.Metadata = metadata.Clone()
	s.ops[name] = op
	return op.Clone(), nil
}

// Complete atomically transitions an active operation to Done with either req.Response
// or req.Error, optionally updating Metadata, UpdateTime, and ExpireTime.
// Missing operations fail with [ErrNotFound]; already-done operations fail with [ErrOperationDone].
func (s *MemoryStore) Complete(ctx context.Context, req CompleteRequest) (Operation, error) {
	if err := s.checkContext(ctx); err != nil {
		return Operation{}, err
	}
	if err := validateCompleteRequest(req); err != nil {
		return Operation{}, err
	}

	ut := normalizeTime(req.UpdateTime)
	et := normalizeTime(req.ExpireTime)

	s.mu.Lock()
	defer s.mu.Unlock()

	op, ok := s.ops[req.Name]
	if !ok {
		return Operation{}, notFoundError(req.Name)
	}
	if op.Done {
		return Operation{}, operationDoneError(req.Name)
	}
	if !op.CreateTime.IsZero() {
		if !ut.IsZero() && ut.Before(op.CreateTime) {
			return Operation{}, errorConfig{}.newError(
				aipstatus.CodeInvalidArgument,
				ReasonInvalidOperation,
				ErrInvalidOperation,
				"Operation update time must not precede create time.",
				nil,
			)
		}
		if !et.IsZero() && et.Before(op.CreateTime) {
			return Operation{}, errorConfig{}.newError(
				aipstatus.CodeInvalidArgument,
				ReasonInvalidOperation,
				ErrInvalidOperation,
				"Operation expire time must not precede create time.",
				nil,
			)
		}
	}

	op.Done = true
	op.Response = req.Response.Clone()
	op.Error = req.Error
	if req.Metadata != nil {
		op.Metadata = req.Metadata.Clone()
	}
	if !ut.IsZero() {
		op.UpdateTime = ut
	}
	if !et.IsZero() {
		op.ExpireTime = et
	}
	s.ops[req.Name] = op
	return op.Clone(), nil
}

func validateCompleteRequest(req CompleteRequest) error {
	if (req.Response != nil) == (req.Error != nil) {
		return errorConfig{}.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidOperation,
			ErrInvalidOperation,
			"Complete request must specify exactly one of response or error.",
			nil,
		)
	}
	if req.Response != nil {
		if err := req.Response.Validate(); err != nil {
			return err
		}
	}
	if req.Error != nil && !req.Error.Code().IsError() {
		return errorConfig{}.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidOperation,
			ErrInvalidOperation,
			"Operation error must have a non-OK canonical status code.",
			nil,
		)
	}
	if req.Metadata != nil {
		return req.Metadata.Validate()
	}
	return nil
}

// Cancel marks an active operation as cooperatively cancelled without marking it Done.
// If the operation is already Done, Cancel returns a snapshot without modifying state.
// Missing operations fail with [ErrNotFound].
func (s *MemoryStore) Cancel(ctx context.Context, name string, updateTime time.Time) (Operation, error) {
	if err := s.checkContext(ctx); err != nil {
		return Operation{}, err
	}

	ut := normalizeTime(updateTime)

	s.mu.Lock()
	defer s.mu.Unlock()

	op, ok := s.ops[name]
	if !ok {
		return Operation{}, notFoundError(name)
	}
	if op.Done {
		return op.Clone(), nil
	}
	if !ut.IsZero() {
		if !op.CreateTime.IsZero() && ut.Before(op.CreateTime) {
			return Operation{}, errorConfig{}.newError(
				aipstatus.CodeInvalidArgument,
				ReasonInvalidOperation,
				ErrInvalidOperation,
				"Operation update time must not precede create time.",
				nil,
			)
		}
		op.UpdateTime = ut
	}
	op.Cancelled = true
	s.ops[name] = op
	return op.Clone(), nil
}

// Delete removes the operation record identified by name, or fails with [ErrNotFound].
func (s *MemoryStore) Delete(ctx context.Context, name string) error {
	if err := s.checkContext(ctx); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.ops[name]; !ok {
		return notFoundError(name)
	}
	delete(s.ops, name)
	return nil
}

// List returns defensive copies of operations matching req ordered by
// (CreateTime DESC, Name DESC), resuming strictly after req.After when provided
// and truncated to req.Limit when req.Limit is positive.
func (s *MemoryStore) List(ctx context.Context, req StoreListRequest) ([]Operation, error) {
	if err := s.checkContext(ctx); err != nil {
		return nil, err
	}
	if req.Limit < 0 {
		return nil, fmt.Errorf("%w: list limit must not be negative", ErrInvalidOption)
	}

	afterTime, afterName, hasAfter, err := extractListCursor(req.After)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	var matched []Operation
	for _, op := range s.ops {
		if !matchesListFilter(op, req, hasAfter, afterTime, afterName) {
			continue
		}
		matched = append(matched, op)
	}

	slices.SortFunc(matched, compareOperationsDesc)
	if req.Limit > 0 && len(matched) > req.Limit {
		matched = matched[:req.Limit]
	}

	out := make([]Operation, len(matched))
	for i, op := range matched {
		out[i] = op.Clone()
	}
	return out, nil
}

func extractListCursor(cursor *pagination.Cursor) (time.Time, string, bool, error) {
	if cursor == nil || cursor.IsZero() {
		return time.Time{}, "", false, nil
	}
	if cursor.Offset != 0 || cursor.RemainingSkip != 0 || len(cursor.Keys) != 2 {
		return time.Time{}, "", false, fmt.Errorf("%w: list cursor must contain 2 key values", ErrInvalidOption)
	}
	afterTime, okTime := cursor.Keys[0].AsTime()
	afterName, okName := cursor.Keys[1].AsString()
	if !okTime || !okName {
		return time.Time{}, "", false, fmt.Errorf("%w: list cursor keys must be [time, string]", ErrInvalidOption)
	}
	return normalizeTime(afterTime), afterName, true, nil
}

func matchesListFilter(
	op Operation,
	req StoreListRequest,
	hasAfter bool,
	afterTime time.Time,
	afterName string,
) bool {
	if !req.AllParents && op.Parent() != req.Parent {
		return false
	}
	if req.Target != "" && op.Target != req.Target {
		return false
	}
	if req.ActiveOnly && op.Done {
		return false
	}
	if hasAfter {
		if op.CreateTime.After(afterTime) {
			return false
		}
		if op.CreateTime.Equal(afterTime) && op.Name >= afterName {
			return false
		}
	}
	return true
}

func compareOperationsDesc(a, b Operation) int {
	if a.CreateTime.After(b.CreateTime) {
		return -1
	}
	if a.CreateTime.Before(b.CreateTime) {
		return 1
	}
	return cmp.Compare(b.Name, a.Name)
}

// DeleteExpired removes all stored operations whose ExpireTime is non-zero and
// at or before the cutoff time (defaulting to the current UTC time when before
// is zero), returning the count of removed operations.
func (s *MemoryStore) DeleteExpired(ctx context.Context, before time.Time) (int, error) {
	if err := s.checkContext(ctx); err != nil {
		return 0, err
	}

	cutoff := normalizeTime(before)
	if cutoff.IsZero() {
		cutoff = time.Now().UTC().Round(0)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	removed := 0
	for name, op := range s.ops {
		if op.IsExpired(cutoff) {
			delete(s.ops, name)
			removed++
		}
	}
	return removed, nil
}

func notFoundError(name string) *aipstatus.Error {
	return errorConfig{}.newError(
		aipstatus.CodeNotFound,
		ReasonOperationNotFound,
		ErrNotFound,
		fmt.Sprintf("Operation %q was not found.", name),
		map[string]string{"operation": name},
	)
}

func operationDoneError(name string) *aipstatus.Error {
	return errorConfig{}.newError(
		aipstatus.CodeFailedPrecondition,
		ReasonOperationDone,
		ErrOperationDone,
		fmt.Sprintf("Operation %q is already done.", name),
		map[string]string{"operation": name},
	)
}
