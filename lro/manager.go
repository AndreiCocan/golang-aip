package lro

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/idempotency"
	"github.com/AndreiCocan/golang-aip/pagination"
	"github.com/AndreiCocan/golang-aip/resourcename"
	"github.com/AndreiCocan/golang-aip/values"
)

// ValidateOnlyMode controls how [Manager.Start] responds when [idempotency.IsValidateOnly]
// is true on the request context. The zero value [ValidateOnlyUnspecified] normalizes to
// [ValidateOnlyDoneOperation] in [ManagerConfig], and inherits the manager default in
// [StartOptions] and [RunJobOptions].
type ValidateOnlyMode uint8

const (
	// ValidateOnlyUnspecified selects the default or inherited validate-only mode.
	ValidateOnlyUnspecified ValidateOnlyMode = iota
	// ValidateOnlyDoneOperation performs synchronous validation without writing to the [Store]
	// and returns an already-done [Operation] with an empty Name and preview Response.
	ValidateOnlyDoneOperation
	// ValidateOnlyAsync creates a pending [Operation] with a valid Name in the [Store]
	// so callers can poll long-running asynchronous validation to completion.
	ValidateOnlyAsync
)

// Valid reports whether m is a concrete [ValidateOnlyMode] constant
// ([ValidateOnlyDoneOperation] or [ValidateOnlyAsync]).
func (m ValidateOnlyMode) Valid() bool {
	return m >= ValidateOnlyDoneOperation && m <= ValidateOnlyAsync
}

// String returns the canonical uppercase name of m, or "VALIDATE_ONLY_MODE(n)" for undefined values.
func (m ValidateOnlyMode) String() string {
	switch m {
	case ValidateOnlyUnspecified:
		return "UNSPECIFIED"
	case ValidateOnlyDoneOperation:
		return "DONE_OPERATION"
	case ValidateOnlyAsync:
		return "ASYNC"
	default:
		return "VALIDATE_ONLY_MODE(" + strconv.FormatUint(uint64(m), 10) + ")"
	}
}

func normalizeValidateOnlyMode(m ValidateOnlyMode) ValidateOnlyMode {
	if m == ValidateOnlyUnspecified {
		return ValidateOnlyDoneOperation
	}
	return m
}

// ManagerConfig configures [NewManager] and [MustNewManager].
// The zero value uses [time.Now], [DefaultOperationTTL], [ParallelPolicyReject],
// [ValidateOnlyDoneOperation], [DefaultPollInterval], an ephemeral AES-256-GCM
// [*pagination.Pager], UUIDv4 operation IDs, JSON payload encoding, and [DefaultErrorDomain].
type ManagerConfig struct {
	// Clock overrides [time.Now] when non-nil.
	Clock func() time.Time
	// OperationTTL overrides [DefaultOperationTTL] when positive.
	// Negative values or combining with DisableOperationTTL fail with [ErrInvalidOption].
	OperationTTL time.Duration
	// DisableOperationTTL omits automatic operation expiration on completion.
	DisableOperationTTL bool
	// ParallelPolicy sets the default [ParallelPolicy]; [ParallelPolicyUnspecified] defaults to [ParallelPolicyReject].
	ParallelPolicy ParallelPolicy
	// ValidateOnlyMode sets the default [ValidateOnlyMode]; [ValidateOnlyUnspecified] defaults to [ValidateOnlyDoneOperation].
	ValidateOnlyMode ValidateOnlyMode
	// DefaultPollInterval overrides [DefaultPollInterval] when positive. Negative values fail with [ErrInvalidOption].
	DefaultPollInterval time.Duration
	// Pager overrides the default ephemeral [*pagination.Pager] used by [Manager.List] when non-nil.
	Pager *pagination.Pager
	// IDGenerator overrides UUIDv4 ID generation when non-nil.
	IDGenerator func() string
	// Codec overrides the default JSON [Codec] when non-nil.
	Codec Codec
	// RequireDoneOnDelete causes [Manager.Delete] to reject incomplete operations with [ErrOperationNotDone].
	RequireDoneOnDelete bool
	// RejectCancelWhenDone causes [Manager.Cancel] to reject done operations with [ErrOperationDone].
	RejectCancelWhenDone bool
	// ErrorDomain overrides [DefaultErrorDomain] when non-empty. Must be printable non-whitespace ASCII.
	ErrorDomain string
}

// StartRequest carries the parameters for starting a new long-running operation via [Manager.Start].
// Metadata and Validate return values may be [*Payload] (passed straight through) or any
// value encoded via the manager's [Codec]. A typed-nil [*Payload] is rejected with [ErrInvalidPayload].
type StartRequest struct {
	Parent      string
	OperationID string
	Target      string
	Metadata    any
	Validate    func(ctx context.Context) (any, error)
}

// StartOptions overrides [Manager] defaults for a single [Manager.Start] call.
// Zero fields inherit the manager's configured defaults.
type StartOptions struct {
	// ParallelPolicy overrides the manager's [ParallelPolicy] when non-zero.
	ParallelPolicy ParallelPolicy
	// ValidateOnlyMode overrides the manager's [ValidateOnlyMode] when non-zero.
	ValidateOnlyMode ValidateOnlyMode
	// ErrorDomain overrides the manager's error domain when non-empty.
	ErrorDomain string
}

// CompleteOptions configures a single [Manager.Complete], [Manager.CompletePayload],
// or [Manager.Fail] call.
type CompleteOptions struct {
	// FinalMetadata atomically updates the operation's metadata when non-nil.
	// Accepts a [*Payload] or any value encoded via the manager's [Codec].
	FinalMetadata any
	// TTL overrides the manager's operation TTL when positive.
	// Negative values or combining with DisableTTL fail with [ErrInvalidOption].
	TTL time.Duration
	// DisableTTL omits setting ExpireTime for this completion.
	DisableTTL bool
}

// WaitOptions configures a single [Manager.Wait] call.
type WaitOptions struct {
	// PollInterval overrides the manager's default poll interval when positive.
	// Negative values fail with [ErrInvalidOption].
	PollInterval time.Duration
}

// ListRequest carries the filtering and pagination inputs for [Manager.List].
type ListRequest struct {
	Parent     string
	AllParents bool
	Target     string
	ActiveOnly bool
	PageSize   int32
	PageToken  string
}

// ListResponse carries a page of operations and an optional opaque continuation token
// returned by [Manager.List].
type ListResponse struct {
	Operations    []Operation
	NextPageToken string
}

type waiterEntry struct {
	ch   chan struct{}
	refs int
}

// Manager coordinates long-running operation lifecycles, payload encoding and decoding,
// parallel execution policies, validate-only previews, cooperative cancellation via bound
// contexts, in-process wait notifications, keyset-paginated listing, and TTL expiration
// on top of a [Store].
//
// Manager is safe for concurrent use by multiple goroutines.
type Manager struct {
	store                Store
	clock                func() time.Time
	operationTTL         time.Duration
	parallelPolicy       ParallelPolicy
	validateOnlyMode     ValidateOnlyMode
	defaultPollInterval  time.Duration
	pager                *pagination.Pager
	idGen                func() string
	codec                Codec
	requireDoneOnDelete  bool
	rejectCancelWhenDone bool
	errCfg               errorConfig

	mu      sync.Mutex
	waiters map[string]*waiterEntry
	bound   map[string]map[uint64]context.CancelFunc
	bindSeq uint64
}

// NewManager constructs a [*Manager] backed by store and configured by cfg.
// When [ManagerConfig.Pager] is nil, an ephemeral AES-256-GCM [*pagination.Pager]
// wired to the manager's clock and error domain is created automatically.
// A nil store, invalid [ManagerConfig], or passing more than one [ManagerConfig] fails
// with an error wrapping [ErrInvalidOption].
func NewManager(store Store, cfg ...ManagerConfig) (*Manager, error) {
	if store == nil {
		return nil, fmt.Errorf("%w: store must not be nil", ErrInvalidOption)
	}
	if len(cfg) > 1 {
		return nil, fmt.Errorf("%w: at most one ManagerConfig may be provided", ErrInvalidOption)
	}

	m := &Manager{
		store:               store,
		clock:               time.Now,
		operationTTL:        DefaultOperationTTL,
		parallelPolicy:      ParallelPolicyReject,
		validateOnlyMode:    ValidateOnlyDoneOperation,
		defaultPollInterval: DefaultPollInterval,
		idGen:               defaultIDGenerator,
		codec:               jsonCodec{},
	}

	if len(cfg) == 1 {
		if err := applyManagerConfig(m, cfg[0]); err != nil {
			return nil, err
		}
	}

	if m.pager == nil {
		p, err := newDefaultPager(m.clock, m.errCfg)
		if err != nil {
			return nil, err
		}
		m.pager = p
	}

	return m, nil
}

func applyManagerConfig(m *Manager, c ManagerConfig) error {
	if err := applyManagerTimings(m, c); err != nil {
		return err
	}
	policy := normalizeParallelPolicy(c.ParallelPolicy)
	if !policy.Valid() {
		return fmt.Errorf("%w: invalid parallel policy %s", ErrInvalidOption, c.ParallelPolicy)
	}
	m.parallelPolicy = policy

	mode := normalizeValidateOnlyMode(c.ValidateOnlyMode)
	if !mode.Valid() {
		return fmt.Errorf("%w: invalid validate-only mode %s", ErrInvalidOption, c.ValidateOnlyMode)
	}
	m.validateOnlyMode = mode

	if c.Clock != nil {
		m.clock = c.Clock
	}
	if c.Pager != nil {
		m.pager = c.Pager
	}
	if c.IDGenerator != nil {
		m.idGen = c.IDGenerator
	}
	if c.Codec != nil {
		m.codec = c.Codec
	}
	m.requireDoneOnDelete = c.RequireDoneOnDelete
	m.rejectCancelWhenDone = c.RejectCancelWhenDone

	errCfg, err := buildErrorConfig(c.ErrorDomain)
	if err != nil {
		return err
	}
	m.errCfg = errCfg
	return nil
}

func applyManagerTimings(m *Manager, c ManagerConfig) error {
	if c.OperationTTL < 0 {
		return fmt.Errorf("%w: operation TTL must not be negative", ErrInvalidOption)
	}
	if c.DisableOperationTTL && c.OperationTTL > 0 {
		return fmt.Errorf("%w: OperationTTL and DisableOperationTTL are mutually exclusive", ErrInvalidOption)
	}
	if c.DisableOperationTTL {
		m.operationTTL = 0
	} else if c.OperationTTL > 0 {
		m.operationTTL = c.OperationTTL
	}
	if c.DefaultPollInterval < 0 {
		return fmt.Errorf("%w: default poll interval must not be negative", ErrInvalidOption)
	}
	if c.DefaultPollInterval > 0 {
		m.defaultPollInterval = c.DefaultPollInterval
	}
	return nil
}

// MustNewManager calls [NewManager] and panics if configuration fails.
func MustNewManager(store Store, cfg ...ManagerConfig) *Manager {
	m, err := NewManager(store, cfg...)
	if err != nil {
		panic(err)
	}
	return m
}

func defaultIDGenerator() string {
	return values.NewUUIDv4().String()
}

func newDefaultPager(clock func() time.Time, errCfg errorConfig) (*pagination.Pager, error) {
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		return nil, err
	}
	cipher, err := pagination.NewAESGCM(key[:])
	if err != nil {
		return nil, err
	}
	return pagination.NewPager(
		cipher,
		pagination.PagerConfig{
			Clock:       clock,
			ErrorDomain: errCfg.effectiveDomain(),
		},
	)
}

func (m *Manager) effectiveCodec() Codec {
	if m != nil && m.codec != nil {
		return m.codec
	}
	return jsonCodec{}
}

func (m *Manager) encodeRequiredValue(v any, errCfg errorConfig) (*Payload, error) {
	if v == nil {
		return nil, errCfg.newError(aipstatus.CodeInvalidArgument, ReasonInvalidPayload, ErrInvalidPayload, "Payload must not be nil.", nil)
	}
	if p, ok := v.(*Payload); ok {
		if p == nil {
			return nil, errCfg.newError(aipstatus.CodeInvalidArgument, ReasonInvalidPayload, ErrInvalidPayload, "Payload must not be nil.", nil)
		}
		if err := validatePayload(p, errCfg); err != nil {
			return nil, err
		}
		return p.Clone(), nil
	}
	p, err := m.effectiveCodec().Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("%w: marshal payload: %w", ErrCodec, err)
	}
	if err := validatePayload(p, errCfg); err != nil {
		return nil, fmt.Errorf("%w: codec produced invalid payload: %w", ErrCodec, err)
	}
	return p.Clone(), nil
}

type startConfig struct {
	policy           ParallelPolicy
	validateOnlyMode ValidateOnlyMode
	errCfg           errorConfig
}

func resolveStartConfig(opts []StartOptions) (startConfig, error) {
	if len(opts) > 1 {
		return startConfig{}, fmt.Errorf("%w: at most one StartOptions may be provided", ErrInvalidOption)
	}
	if len(opts) == 0 {
		return startConfig{}, nil
	}
	o := opts[0]
	if o.ParallelPolicy != ParallelPolicyUnspecified && !o.ParallelPolicy.Valid() {
		return startConfig{}, fmt.Errorf("%w: invalid parallel policy %s", ErrInvalidOption, o.ParallelPolicy)
	}
	if o.ValidateOnlyMode != ValidateOnlyUnspecified && !o.ValidateOnlyMode.Valid() {
		return startConfig{}, fmt.Errorf("%w: invalid validate-only mode %s", ErrInvalidOption, o.ValidateOnlyMode)
	}
	errCfg, err := buildErrorConfig(o.ErrorDomain)
	if err != nil {
		return startConfig{}, err
	}
	return startConfig{
		policy:           o.ParallelPolicy,
		validateOnlyMode: o.ValidateOnlyMode,
		errCfg:           errCfg,
	}, nil
}

type completeConfig struct {
	metadata *Payload
	hasTTL   bool
	ttl      time.Duration
}

func (m *Manager) resolveCompleteConfig(opts []CompleteOptions) (completeConfig, error) {
	if len(opts) > 1 {
		return completeConfig{}, fmt.Errorf("%w: at most one CompleteOptions may be provided", ErrInvalidOption)
	}
	if len(opts) == 0 {
		return completeConfig{}, nil
	}
	o := opts[0]
	if o.TTL < 0 {
		return completeConfig{}, fmt.Errorf("%w: complete TTL must not be negative", ErrInvalidOption)
	}
	if o.DisableTTL && o.TTL > 0 {
		return completeConfig{}, fmt.Errorf("%w: TTL and DisableTTL are mutually exclusive", ErrInvalidOption)
	}
	var cfg completeConfig
	if o.DisableTTL {
		cfg.hasTTL = true
		cfg.ttl = 0
	} else if o.TTL > 0 {
		cfg.hasTTL = true
		cfg.ttl = o.TTL
	}
	if o.FinalMetadata != nil {
		meta, err := m.encodeRequiredValue(o.FinalMetadata, m.errCfg)
		if err != nil {
			return completeConfig{}, err
		}
		cfg.metadata = meta
	}
	return cfg, nil
}

func (m *Manager) checkInitialized(ctx context.Context) error {
	if m == nil || m.store == nil {
		return fmt.Errorf("%w: nil or uninitialized manager", ErrInvalidOption)
	}
	if ctx == nil {
		return fmt.Errorf("%w: context must not be nil", ErrInvalidOption)
	}
	return nil
}

// Start validates req and creates a new pending [Operation] in the underlying [Store].
//
// When [idempotency.IsValidateOnly] is true and the effective [ValidateOnlyMode] is
// [ValidateOnlyDoneOperation], Start runs req.Validate (treating [idempotency.ErrDryRunRollback]
// as success), checks for duplicate operation IDs and parallel conflicts under
// [ParallelPolicyReject] without writing to the store, and returns a valid completed
// preview [Operation] with an empty Name (defaulting a nil preview response to [EmptyPayload]).
//
// Under [ParallelPolicyPreempt], any preempted prior operations receive the manager's
// default expiration TTL, have their bound contexts cancelled, and wake local
// [Manager.Wait] callers immediately.
func (m *Manager) Start(ctx context.Context, req StartRequest, opts ...StartOptions) (Operation, error) {
	if err := m.checkInitialized(ctx); err != nil {
		return Operation{}, err
	}
	if err := ctx.Err(); err != nil {
		return Operation{}, err
	}

	callCfg, err := resolveStartConfig(opts)
	if err != nil {
		return Operation{}, err
	}
	errCfg := m.errCfg.merge(callCfg.errCfg)
	policy := m.parallelPolicy
	if callCfg.policy != ParallelPolicyUnspecified {
		policy = callCfg.policy
	}
	mode := m.validateOnlyMode
	if callCfg.validateOnlyMode != ValidateOnlyUnspecified {
		mode = callCfg.validateOnlyMode
	}

	if err := validateStartRequestNames(req, errCfg); err != nil {
		return Operation{}, err
	}

	var meta *Payload
	if req.Metadata != nil {
		var encErr error
		meta, encErr = m.encodeRequiredValue(req.Metadata, errCfg)
		if encErr != nil {
			return Operation{}, encErr
		}
	}

	if idempotency.IsValidateOnly(ctx) && mode == ValidateOnlyDoneOperation {
		return m.startValidateOnly(ctx, req, meta, policy, errCfg)
	}

	opID := req.OperationID
	if opID == "" {
		opID = m.idGen()
	}
	name, err := formatOperationName(req.Parent, opID, errCfg)
	if err != nil {
		return Operation{}, err
	}

	now := normalizeTime(m.clock())
	op := Operation{
		Name:       name,
		Target:     req.Target,
		Metadata:   meta,
		Done:       false,
		CreateTime: now,
		UpdateTime: now,
	}

	var preemptErr *aipstatus.Error
	var preemptExpireTime time.Time
	if policy == ParallelPolicyPreempt {
		preemptErr = errCfg.newError(
			aipstatus.CodeAborted,
			ReasonOperationPreempted,
			ErrOperationPreempted,
			fmt.Sprintf("Operation was preempted by %s.", name),
			map[string]string{"preempted_by": name},
		)
		preemptExpireTime = m.computeExpireTime(now, completeConfig{})
	}

	res, err := m.store.Create(ctx, CreateRequest{
		Operation:         op,
		ParallelPolicy:    policy,
		PreemptError:      preemptErr,
		PreemptExpireTime: preemptExpireTime,
	})
	if err != nil {
		return Operation{}, err
	}

	for _, preemptedName := range res.Preempted {
		m.cancelBound(preemptedName)
		m.notifyWaiters(preemptedName)
	}

	return res.Operation, nil
}

func validateStartRequestNames(req StartRequest, errCfg errorConfig) error {
	if req.Parent != "" {
		if err := resourcename.Validate(req.Parent); err != nil {
			return errCfg.newError(
				aipstatus.CodeInvalidArgument,
				ReasonInvalidOperationName,
				ErrInvalidOperationName,
				"Operation parent must be a valid relative resource name without wildcards.",
				nil,
			)
		}
	}
	if req.OperationID != "" {
		if _, err := formatOperationName(req.Parent, req.OperationID, errCfg); err != nil {
			return err
		}
	}
	if req.Target != "" {
		if err := validateTargetName(req.Target, errCfg); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) startValidateOnly(
	ctx context.Context,
	req StartRequest,
	meta *Payload,
	policy ParallelPolicy,
	errCfg errorConfig,
) (Operation, error) {
	var previewVal any
	if req.Validate != nil {
		v, err := req.Validate(ctx)
		if err != nil && !errors.Is(err, idempotency.ErrDryRunRollback) {
			return Operation{}, err
		}
		previewVal = v
	}

	if err := m.checkValidateOnlyConflicts(ctx, req, policy, errCfg); err != nil {
		return Operation{}, err
	}

	var preview *Payload
	if previewVal == nil {
		preview = EmptyPayload()
	} else {
		var err error
		preview, err = m.encodeRequiredValue(previewVal, errCfg)
		if err != nil {
			return Operation{}, err
		}
	}

	now := normalizeTime(m.clock())
	return Operation{
		Target:     req.Target,
		Metadata:   meta.Clone(),
		Done:       true,
		Response:   preview.Clone(),
		CreateTime: now,
		UpdateTime: now,
	}, nil
}

func (m *Manager) checkValidateOnlyConflicts(
	ctx context.Context,
	req StartRequest,
	policy ParallelPolicy,
	errCfg errorConfig,
) error {
	if err := m.checkDuplicateOperationID(ctx, req, errCfg); err != nil {
		return err
	}
	if req.Target == "" || policy != ParallelPolicyReject {
		return nil
	}
	active, err := m.store.List(ctx, StoreListRequest{
		AllParents: true,
		Target:     req.Target,
		ActiveOnly: true,
		Limit:      1,
	})
	if err != nil {
		return err
	}
	if len(active) > 0 {
		return errCfg.newError(
			aipstatus.CodeAborted,
			ReasonParallelOperation,
			ErrParallelOperation,
			fmt.Sprintf("An operation is already in progress for target %q.", req.Target),
			map[string]string{
				"target":    req.Target,
				"operation": active[0].Name,
			},
		)
	}
	return nil
}

func (m *Manager) checkDuplicateOperationID(ctx context.Context, req StartRequest, errCfg errorConfig) error {
	if req.OperationID == "" {
		return nil
	}
	name, err := formatOperationName(req.Parent, req.OperationID, errCfg)
	if err != nil {
		return err
	}
	_, err = m.store.Get(ctx, name)
	if err == nil {
		return errCfg.newError(
			aipstatus.CodeAlreadyExists,
			ReasonOperationAlreadyExists,
			ErrAlreadyExists,
			fmt.Sprintf("Operation %q already exists.", name),
			map[string]string{"operation": name},
		)
	}
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

// UpdateMetadata encodes metadata via the manager's [Codec] (or passes a [*Payload]
// straight through, clearing metadata when metadata is nil) and replaces progress
// metadata on the active operation identified by name.
func (m *Manager) UpdateMetadata(ctx context.Context, name string, metadata any) (Operation, error) {
	if err := m.checkInitialized(ctx); err != nil {
		return Operation{}, err
	}
	if err := validateOperationName(name, m.errCfg); err != nil {
		return Operation{}, err
	}
	var payload *Payload
	if metadata != nil {
		var encErr error
		payload, encErr = m.encodeRequiredValue(metadata, m.errCfg)
		if encErr != nil {
			return Operation{}, encErr
		}
	}
	return m.store.UpdateMetadata(ctx, name, payload, normalizeTime(m.clock()))
}

// UpdateMetadataPayload replaces progress metadata on the active operation identified
// by name using a pre-encoded [*Payload] (or nil to clear metadata).
func (m *Manager) UpdateMetadataPayload(ctx context.Context, name string, metadata *Payload) (Operation, error) {
	if err := m.checkInitialized(ctx); err != nil {
		return Operation{}, err
	}
	if err := validateOperationName(name, m.errCfg); err != nil {
		return Operation{}, err
	}
	if metadata != nil {
		if err := validatePayload(metadata, m.errCfg); err != nil {
			return Operation{}, err
		}
	}
	return m.store.UpdateMetadata(ctx, name, metadata, normalizeTime(m.clock()))
}

// Complete encodes response via the manager's [Codec] (or passes a [*Payload] straight
// through), marks the active operation identified by name as succeeded, sets its
// expiration from the manager or call TTL, and wakes local [Manager.Wait] callers.
func (m *Manager) Complete(ctx context.Context, name string, response any, opts ...CompleteOptions) (Operation, error) {
	if err := m.checkInitialized(ctx); err != nil {
		return Operation{}, err
	}
	cfg, err := m.resolveCompleteConfig(opts)
	if err != nil {
		return Operation{}, err
	}
	if err := validateOperationName(name, m.errCfg); err != nil {
		return Operation{}, err
	}
	payload, err := m.encodeRequiredValue(response, m.errCfg)
	if err != nil {
		return Operation{}, err
	}
	return m.completeWithPayload(ctx, name, payload, cfg)
}

// CompletePayload marks the active operation identified by name as succeeded with a
// pre-encoded [*Payload], sets its expiration from the manager or call TTL, and wakes
// local [Manager.Wait] callers.
func (m *Manager) CompletePayload(ctx context.Context, name string, response *Payload, opts ...CompleteOptions) (Operation, error) {
	if err := m.checkInitialized(ctx); err != nil {
		return Operation{}, err
	}
	cfg, err := m.resolveCompleteConfig(opts)
	if err != nil {
		return Operation{}, err
	}
	if err := validateOperationName(name, m.errCfg); err != nil {
		return Operation{}, err
	}
	if err := validatePayload(response, m.errCfg); err != nil {
		return Operation{}, err
	}
	return m.completeWithPayload(ctx, name, response, cfg)
}

func (m *Manager) completeWithPayload(ctx context.Context, name string, response *Payload, cfg completeConfig) (Operation, error) {
	now := normalizeTime(m.clock())
	expireTime := m.computeExpireTime(now, cfg)

	op, err := m.store.Complete(ctx, CompleteRequest{
		Name:       name,
		Response:   response,
		Metadata:   cfg.metadata,
		UpdateTime: now,
		ExpireTime: expireTime,
	})
	if err != nil {
		return Operation{}, err
	}
	m.clearBound(name)
	m.notifyWaiters(name)
	return op, nil
}

// Fail marks the active operation identified by name as failed with opErr, sets its
// expiration from the manager or call TTL, and wakes local [Manager.Wait] callers.
//
// Initialized [*aipstatus.Error] values are preserved as-is; uninitialized [aipstatus.CodeOK]
// status errors and nil errors are rejected with [ErrInvalidOperation]; other non-nil errors
// are wrapped into an [*aipstatus.Error] with [aipstatus.CodeUnknown] and [ReasonOperationFailed].
func (m *Manager) Fail(ctx context.Context, name string, opErr error, opts ...CompleteOptions) (Operation, error) {
	if err := m.checkInitialized(ctx); err != nil {
		return Operation{}, err
	}
	cfg, err := m.resolveCompleteConfig(opts)
	if err != nil {
		return Operation{}, err
	}
	if err := validateOperationName(name, m.errCfg); err != nil {
		return Operation{}, err
	}
	statusErr, err := normalizeFailureError(opErr, m.errCfg)
	if err != nil {
		return Operation{}, err
	}

	now := normalizeTime(m.clock())
	expireTime := m.computeExpireTime(now, cfg)

	op, err := m.store.Complete(ctx, CompleteRequest{
		Name:       name,
		Error:      statusErr,
		Metadata:   cfg.metadata,
		UpdateTime: now,
		ExpireTime: expireTime,
	})
	if err != nil {
		return Operation{}, err
	}
	m.clearBound(name)
	m.notifyWaiters(name)
	return op, nil
}

// DecodeResponse decodes op.Response into dst using m's [Codec].
//
// Pending operations fail with [aipstatus.CodeFailedPrecondition] wrapping
// [ErrOperationNotDone]. Failed operations return op.Error directly. Completed operations
// with a nil Response fail with [ErrInvalidPayload]. Codec decode errors wrap [ErrCodec].
func (m *Manager) DecodeResponse(op Operation, dst any) error {
	if m == nil || m.store == nil {
		return fmt.Errorf("%w: nil or uninitialized manager", ErrInvalidOption)
	}
	if !op.Done {
		return m.errCfg.newError(
			aipstatus.CodeFailedPrecondition,
			ReasonOperationNotDone,
			ErrOperationNotDone,
			"Operation is not done.",
			nil,
		)
	}
	if op.Error != nil {
		return op.Error
	}
	if op.Response == nil {
		return m.errCfg.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidPayload,
			ErrInvalidPayload,
			"Operation response payload is nil.",
			nil,
		)
	}
	if err := m.effectiveCodec().Unmarshal(op.Response, dst); err != nil {
		return fmt.Errorf("%w: unmarshal response: %w", ErrCodec, err)
	}
	return nil
}

// DecodeMetadata decodes op.Metadata into dst using m's [Codec].
// A nil Metadata payload fails with [ErrInvalidPayload]; codec decode errors wrap [ErrCodec].
func (m *Manager) DecodeMetadata(op Operation, dst any) error {
	if m == nil || m.store == nil {
		return fmt.Errorf("%w: nil or uninitialized manager", ErrInvalidOption)
	}
	if op.Metadata == nil {
		return m.errCfg.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidPayload,
			ErrInvalidPayload,
			"Operation metadata payload is nil.",
			nil,
		)
	}
	if err := m.effectiveCodec().Unmarshal(op.Metadata, dst); err != nil {
		return fmt.Errorf("%w: unmarshal metadata: %w", ErrCodec, err)
	}
	return nil
}

func (m *Manager) computeExpireTime(now time.Time, cfg completeConfig) time.Time {
	ttl := m.operationTTL
	if cfg.hasTTL {
		ttl = cfg.ttl
	}
	if ttl <= 0 {
		return time.Time{}
	}
	return now.Add(ttl)
}

func normalizeFailureError(opErr error, errCfg errorConfig) (*aipstatus.Error, error) {
	if opErr == nil {
		return nil, errCfg.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidOperation,
			ErrInvalidOperation,
			"Operation failure error must not be nil.",
			nil,
		)
	}
	if statusErr, ok := aipstatus.FromError(opErr); ok {
		return statusErr, nil
	}
	if _, ok := errors.AsType[*aipstatus.Error](opErr); ok {
		return nil, errCfg.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidOperation,
			ErrInvalidOperation,
			"Operation failure error must have a non-OK canonical status code.",
			nil,
		)
	}
	msg := opErr.Error()
	if !utf8.ValidString(msg) || strings.TrimSpace(msg) == "" {
		msg = "Operation failed."
	}
	return errCfg.newError(aipstatus.CodeUnknown, ReasonOperationFailed, opErr, msg, nil), nil
}

// Get retrieves the current snapshot of the operation identified by name.
func (m *Manager) Get(ctx context.Context, name string) (Operation, error) {
	if err := m.checkInitialized(ctx); err != nil {
		return Operation{}, err
	}
	if err := validateOperationName(name, m.errCfg); err != nil {
		return Operation{}, err
	}
	return m.store.Get(ctx, name)
}

// List returns a paginated slice of operations ordered by (CreateTime DESC, Name DESC).
// Page tokens are bound via a [pagination.Fingerprint] over Parent, AllParents, Target,
// and ActiveOnly, and encode a keyset cursor [TimeKey(CreateTime), StringKey(Name)].
func (m *Manager) List(ctx context.Context, req ListRequest) (ListResponse, error) {
	if err := m.checkInitialized(ctx); err != nil {
		return ListResponse{}, err
	}
	if err := validateListRequest(req, m.errCfg); err != nil {
		return ListResponse{}, err
	}

	var fb pagination.FingerprintBuilder
	fb.String(req.Parent).Bool(req.AllParents).String(req.Target).Bool(req.ActiveOnly)
	fp := fb.Sum()

	resolved, err := m.pager.Parse(pagination.Request{
		PageSize:  req.PageSize,
		PageToken: req.PageToken,
	}, pagination.TokenOptions{Fingerprint: fp})
	if err != nil {
		return ListResponse{}, err
	}

	var after *pagination.Cursor
	if resolved.HasToken {
		if _, _, _, err := extractListCursor(&resolved.Cursor); err != nil {
			return ListResponse{}, m.errCfg.newError(
				aipstatus.CodeInvalidArgument,
				pagination.ReasonInvalidToken,
				pagination.ErrInvalidToken,
				"Page token is invalid.",
				nil,
			)
		}
		after = &resolved.Cursor
	}

	ops, err := m.store.List(ctx, StoreListRequest{
		Parent:     req.Parent,
		AllParents: req.AllParents,
		Target:     req.Target,
		ActiveOnly: req.ActiveOnly,
		After:      after,
		Limit:      int(resolved.PageSize) + 1,
	})
	if err != nil {
		return ListResponse{}, err
	}

	items, hasMore := pagination.TrimLookahead(ops, resolved.PageSize)
	var nextToken string
	if hasMore && len(items) > 0 {
		last := items[len(items)-1]
		nextCursor := pagination.Cursor{
			Keys: []pagination.KeyValue{
				pagination.TimeKey(last.CreateTime),
				pagination.StringKey(last.Name),
			},
		}
		nextToken, err = m.pager.EncodeNext(resolved, nextCursor)
		if err != nil {
			return ListResponse{}, err
		}
	}

	return ListResponse{
		Operations:    items,
		NextPageToken: nextToken,
	}, nil
}

func validateListRequest(req ListRequest, errCfg errorConfig) error {
	if req.AllParents && req.Parent != "" {
		return errCfg.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidOperationName,
			ErrInvalidOperationName,
			"Parent must be empty when listing operations across all parents.",
			nil,
		)
	}
	if req.Parent != "" {
		if err := resourcename.Validate(req.Parent); err != nil {
			return errCfg.newError(
				aipstatus.CodeInvalidArgument,
				ReasonInvalidOperationName,
				ErrInvalidOperationName,
				"Parent must be a valid relative resource name without wildcards.",
				nil,
			)
		}
	}
	if req.Target != "" {
		return validateTargetName(req.Target, errCfg)
	}
	return nil
}

// Delete removes the operation record identified by name from the [Store].
// Delete never cancels contexts bound via [Manager.BindContext]. When
// [ManagerConfig.RequireDoneOnDelete] is true, deleting an incomplete operation fails
// with [aipstatus.CodeFailedPrecondition] wrapping [ErrOperationNotDone].
func (m *Manager) Delete(ctx context.Context, name string) error {
	if err := m.checkInitialized(ctx); err != nil {
		return err
	}
	if err := validateOperationName(name, m.errCfg); err != nil {
		return err
	}
	if m.requireDoneOnDelete {
		op, err := m.store.Get(ctx, name)
		if err != nil {
			return err
		}
		if !op.Done {
			return m.errCfg.newError(
				aipstatus.CodeFailedPrecondition,
				ReasonOperationNotDone,
				ErrOperationNotDone,
				fmt.Sprintf("Operation %q must be done before it can be deleted.", name),
				map[string]string{"operation": name},
			)
		}
	}
	return m.store.Delete(ctx, name)
}

// Cancel initiates cooperative cancellation for the operation identified by name
// and cancels any local contexts bound via [Manager.BindContext].
// Already-done operations succeed as a no-op unless [ManagerConfig.RejectCancelWhenDone]
// is true, in which case Cancel fails with [ErrOperationDone].
func (m *Manager) Cancel(ctx context.Context, name string) error {
	if err := m.checkInitialized(ctx); err != nil {
		return err
	}
	if err := validateOperationName(name, m.errCfg); err != nil {
		return err
	}
	op, err := m.store.Cancel(ctx, name, normalizeTime(m.clock()))
	if err != nil {
		return err
	}
	if op.Done {
		if m.rejectCancelWhenDone {
			return m.errCfg.newError(
				aipstatus.CodeFailedPrecondition,
				ReasonOperationDone,
				ErrOperationDone,
				fmt.Sprintf("Operation %q is already done and cannot be cancelled.", name),
				map[string]string{"operation": name},
			)
		}
		return nil
	}
	m.cancelBound(name)
	return nil
}

// BindContext returns a derived context cancelled whenever [Manager.Cancel] or
// [ParallelPolicyPreempt] cancels the operation identified by name, along with a
// stop function that callers must invoke (typically via defer) to release resources.
func (m *Manager) BindContext(parent context.Context, name string) (context.Context, context.CancelFunc) {
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	if m == nil || name == "" {
		return ctx, cancel
	}

	m.mu.Lock()
	if m.bound == nil {
		m.bound = make(map[string]map[uint64]context.CancelFunc)
	}
	m.bindSeq++
	id := m.bindSeq
	byOp := m.bound[name]
	if byOp == nil {
		byOp = make(map[uint64]context.CancelFunc)
		m.bound[name] = byOp
	}
	byOp[id] = cancel
	m.mu.Unlock()

	return ctx, func() {
		m.unbind(name, id)
		cancel()
	}
}

func (m *Manager) unbind(name string, id uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()

	byOp := m.bound[name]
	if byOp == nil {
		return
	}
	delete(byOp, id)
	if len(byOp) == 0 {
		delete(m.bound, name)
	}
}

func (m *Manager) clearBound(name string) {
	m.mu.Lock()
	delete(m.bound, name)
	m.mu.Unlock()
}

func (m *Manager) cancelBound(name string) {
	m.mu.Lock()
	byOp := m.bound[name]
	delete(m.bound, name)
	m.mu.Unlock()

	for _, cancel := range byOp {
		cancel()
	}
}

func (m *Manager) registerWaiter(name string) (<-chan struct{}, func()) {
	m.mu.Lock()
	if m.waiters == nil {
		m.waiters = make(map[string]*waiterEntry)
	}
	entry := m.waiters[name]
	if entry == nil {
		entry = &waiterEntry{ch: make(chan struct{})}
		m.waiters[name] = entry
	}
	entry.refs++
	m.mu.Unlock()

	unregister := func() {
		m.mu.Lock()
		entry.refs--
		if entry.refs == 0 && m.waiters[name] == entry {
			delete(m.waiters, name)
		}
		m.mu.Unlock()
	}
	return entry.ch, unregister
}

func (m *Manager) notifyWaiters(name string) {
	m.mu.Lock()
	entry := m.waiters[name]
	if entry != nil {
		delete(m.waiters, name)
		close(entry.ch)
	}
	m.mu.Unlock()
}

// Wait blocks until the operation identified by name reaches Done or ctx expires.
// It combines immediate in-process wakeups (triggered by [Manager.Complete],
// [Manager.CompletePayload], [Manager.Fail], and [ParallelPolicyPreempt]) with periodic
// [Store.Get] polling for out-of-band updates. If ctx is cancelled or reaches its deadline
// after at least one snapshot was read, Wait returns the last observed [Operation] alongside ctx.Err().
func (m *Manager) Wait(ctx context.Context, name string, opts ...WaitOptions) (Operation, error) {
	if err := m.checkInitialized(ctx); err != nil {
		return Operation{}, err
	}
	if len(opts) > 1 {
		return Operation{}, fmt.Errorf("%w: at most one WaitOptions may be provided", ErrInvalidOption)
	}
	interval := m.defaultPollInterval
	if len(opts) == 1 {
		if opts[0].PollInterval < 0 {
			return Operation{}, fmt.Errorf("%w: poll interval must not be negative", ErrInvalidOption)
		}
		if opts[0].PollInterval > 0 {
			interval = opts[0].PollInterval
		}
	}
	if err := validateOperationName(name, m.errCfg); err != nil {
		return Operation{}, err
	}

	var lastOp Operation
	var hasLast bool
	for {
		op, done, err := m.waitIteration(ctx, name, interval, &lastOp, &hasLast)
		if done {
			return op, err
		}
	}
}

func (m *Manager) waitIteration(
	ctx context.Context,
	name string,
	interval time.Duration,
	lastOp *Operation,
	hasLast *bool,
) (Operation, bool, error) {
	notifyCh, unregister := m.registerWaiter(name)
	defer unregister()

	op, err := m.store.Get(ctx, name)
	if err != nil {
		if *hasLast && ctx.Err() != nil {
			return *lastOp, true, ctx.Err()
		}
		return *lastOp, true, err
	}
	*lastOp = op
	*hasLast = true
	if op.Done {
		return op, true, nil
	}
	if err := waitPollStep(ctx, notifyCh, interval); err != nil {
		return *lastOp, true, err
	}
	return Operation{}, false, nil
}

func waitPollStep(ctx context.Context, notify <-chan struct{}, interval time.Duration) error {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-notify:
		return nil
	case <-timer.C:
		return nil
	}
}

// Expire deletes all operations expired as of the manager's current clock time and
// returns the number of removed operations.
func (m *Manager) Expire(ctx context.Context) (int, error) {
	if err := m.checkInitialized(ctx); err != nil {
		return 0, err
	}
	return m.store.DeleteExpired(ctx, normalizeTime(m.clock()))
}
