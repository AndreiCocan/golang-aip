package idempotency

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

// Key carries the caller-facing request identity passed to [Run]: raw request ID,
// optional operation scope, and optional payload fingerprint digest.
type Key struct {
	ID          string
	Scope       string
	Fingerprint []byte
}

// Codec encodes and decodes typed response values stored by [Run].
// Implementations must be safe for concurrent use when shared across a [Runner].
type Codec interface {
	Marshal(v any) ([]byte, error)
	Unmarshal(data []byte, dst any) error
}

type jsonCodec struct{}

func (jsonCodec) Marshal(v any) ([]byte, error) {
	return json.Marshal(v)
}

func (jsonCodec) Unmarshal(data []byte, dst any) error {
	return json.Unmarshal(data, dst)
}

// RunnerConfig configures [NewRunner] and [MustNewRunner].
// The zero value uses [DefaultTTL], [DefaultLeaseTTL], [time.Now], standard JSON
// encoding, optional request IDs, immediate rejection of concurrent in-flight
// duplicates, no failure persistence, and [DefaultErrorDomain].
type RunnerConfig struct {
	// TTL overrides [DefaultTTL] when positive. Negative values fail with [ErrInvalidOption].
	TTL time.Duration
	// LeaseTTL overrides [DefaultLeaseTTL] when positive. Negative values fail with [ErrInvalidOption].
	LeaseTTL time.Duration
	// Clock overrides [time.Now] when non-nil.
	Clock func() time.Time
	// WaitForInFlight sets the polling interval while a matching request is in flight.
	// Zero disables polling and rejects duplicates immediately with [ErrRequestInFlight];
	// negative values fail with [ErrInvalidOption].
	WaitForInFlight time.Duration
	// PersistFailure selects which execution errors are persisted and replayed.
	// When nil, errors release the lease without persisting.
	PersistFailure func(error) bool
	// Codec overrides the default JSON [Codec] used by [Run] when non-nil.
	Codec Codec
	// Required rejects empty or zero request IDs with [ErrMissingRequestID].
	Required bool
	// ErrorDomain overrides [DefaultErrorDomain] when non-empty. Must be printable non-whitespace ASCII.
	ErrorDomain string
	// Field attaches a single [aipstatus.FieldViolation] to structured errors when non-empty.
	Field string
}

// RunOptions configures a single [Runner.Execute] or [Run] invocation.
// The zero value uses no scope, no fingerprint, no replay resolver, and inherits
// [Runner] settings for Required, ErrorDomain, and Field.
type RunOptions struct {
	// Scope partitions storage by operation scope (for example, an RPC method name).
	// Must be valid UTF-8.
	Scope string
	// Fingerprint binds the execution to a request payload digest (such as from [HashFingerprint]).
	Fingerprint []byte
	// ReplayResolver transforms or refreshes cached response bytes on [StateCompleted] replays when non-nil.
	ReplayResolver func(ctx context.Context, cached []byte) ([]byte, error)
	// Required rejects empty or zero request IDs with [ErrMissingRequestID] for this call.
	Required bool
	// ErrorDomain overrides the runner's error domain when non-empty.
	ErrorDomain string
	// Field overrides the runner's field violation path when non-empty.
	Field string
}

// Runner coordinates lease-fenced idempotent execution and replay on top of a [Store].
// Runner values are immutable after construction and safe for concurrent use.
type Runner struct {
	store          Store
	ttl            time.Duration
	leaseTTL       time.Duration
	clock          func() time.Time
	waitInterval   time.Duration
	persistFailure func(error) bool
	codec          Codec
	required       bool
	errCfg         errorConfig
}

// NewRunner constructs a [*Runner] backed by store and configured by cfg.
// A nil store, invalid [RunnerConfig], or passing more than one [RunnerConfig] fails
// with a plain error wrapping [ErrInvalidOption].
func NewRunner(store Store, cfg ...RunnerConfig) (*Runner, error) {
	if store == nil {
		return nil, fmt.Errorf("%w: store must not be nil", ErrInvalidOption)
	}
	if len(cfg) > 1 {
		return nil, fmt.Errorf("%w: at most one RunnerConfig may be provided", ErrInvalidOption)
	}

	r := &Runner{
		store:    store,
		ttl:      DefaultTTL,
		leaseTTL: DefaultLeaseTTL,
		clock:    time.Now,
		codec:    jsonCodec{},
	}

	if len(cfg) == 0 {
		return r, nil
	}

	c := cfg[0]
	if c.TTL < 0 {
		return nil, fmt.Errorf("%w: TTL must not be negative", ErrInvalidOption)
	}
	if c.TTL > 0 {
		r.ttl = c.TTL
	}
	if c.LeaseTTL < 0 {
		return nil, fmt.Errorf("%w: lease TTL must not be negative", ErrInvalidOption)
	}
	if c.LeaseTTL > 0 {
		r.leaseTTL = c.LeaseTTL
	}
	if c.Clock != nil {
		r.clock = c.Clock
	}
	if c.WaitForInFlight < 0 {
		return nil, fmt.Errorf("%w: wait poll interval must not be negative", ErrInvalidOption)
	}
	if c.WaitForInFlight > 0 {
		r.waitInterval = c.WaitForInFlight
	}
	if c.PersistFailure != nil {
		r.persistFailure = c.PersistFailure
	}
	if c.Codec != nil {
		r.codec = c.Codec
	}
	r.required = c.Required

	errCfg, err := buildErrorConfig(c.ErrorDomain, c.Field)
	if err != nil {
		return nil, err
	}
	r.errCfg = errCfg

	return r, nil
}

// MustNewRunner calls [NewRunner] and panics if configuration fails.
func MustNewRunner(store Store, cfg ...RunnerConfig) *Runner {
	r, err := NewRunner(store, cfg...)
	if err != nil {
		panic(err)
	}
	return r
}

type runConfig struct {
	scope          string
	fingerprint    []byte
	replayResolver func(ctx context.Context, cached []byte) ([]byte, error)
	required       bool
	errCfg         errorConfig
}

func resolveRunConfig(opts []RunOptions) (runConfig, error) {
	if len(opts) > 1 {
		return runConfig{}, fmt.Errorf("%w: at most one RunOptions may be provided", ErrInvalidOption)
	}
	if len(opts) == 0 {
		return runConfig{}, nil
	}
	o := opts[0]
	if !utf8.ValidString(o.Scope) {
		return runConfig{}, fmt.Errorf("%w: scope must be valid UTF-8", ErrInvalidOption)
	}
	errCfg, err := buildErrorConfig(o.ErrorDomain, o.Field)
	if err != nil {
		return runConfig{}, err
	}
	return runConfig{
		scope:          o.Scope,
		fingerprint:    slices.Clone(o.Fingerprint),
		replayResolver: o.ReplayResolver,
		required:       o.Required,
		errCfg:         errCfg,
	}, nil
}

// Execute runs fn idempotently for reqID, returning the response bytes, whether the
// outcome was replayed from a previous execution, and any error.
//
// When Required is enabled on the runner or call and reqID is zero, Execute fails
// with [ErrMissingRequestID] (including on validate-only contexts). When
// [IsValidateOnly] is true or reqID is zero and not required, Execute bypasses the
// [Store] and runs fn directly with replayed=false.
//
// For fresh claims, Execute persists successful responses and errors accepted by
// [RunnerConfig.PersistFailure] via [Store.Complete] using [context.WithoutCancel],
// returning (nil, false, completeErr) if completion fails (for example, with [ErrLeaseLost]).
// Non-persisted errors and panics release the lease via [context.WithoutCancel]
// (and panics are re-raised). Duplicate requests verify any configured fingerprint
// across in-flight, completed, and failed records before replaying or rejecting/polling
// in-flight executions.
func (r *Runner) Execute(
	ctx context.Context,
	reqID RequestID,
	fn func(context.Context) ([]byte, error),
	opts ...RunOptions,
) ([]byte, bool, error) {
	if r == nil || r.store == nil {
		return nil, false, fmt.Errorf("%w: nil or uninitialized runner", ErrInvalidOption)
	}
	if ctx == nil {
		return nil, false, fmt.Errorf("%w: context must not be nil", ErrInvalidOption)
	}
	if fn == nil {
		return nil, false, fmt.Errorf("%w: execution function must not be nil", ErrInvalidOption)
	}

	callCfg, err := resolveRunConfig(opts)
	if err != nil {
		return nil, false, err
	}
	errCfg := r.errCfg.merge(callCfg.errCfg)

	if reqID.IsZero() && (r.required || callCfg.required) {
		return nil, false, errCfg.newError(ReasonMissingRequestID, ErrMissingRequestID, "Request ID is required.", nil)
	}

	if IsValidateOnly(ctx) || reqID.IsZero() {
		resp, execErr := fn(ctx)
		return resp, false, execErr
	}

	recKey := RecordKey{
		Scope:     callCfg.scope,
		RequestID: reqID,
	}

	for {
		now := r.clock().UTC()
		claim, err := r.store.Claim(ctx, ClaimRequest{
			Key:            recKey,
			Fingerprint:    callCfg.fingerprint,
			Now:            now,
			LeaseExpiresAt: now.Add(r.leaseTTL),
		})
		if err != nil {
			return nil, false, err
		}
		if claim.Acquired {
			return r.executeClaimed(ctx, recKey, claim.Token, fn, errCfg)
		}

		resp, replayed, retry, err := r.handleExistingRecord(ctx, claim.Record, callCfg, errCfg)
		if !retry {
			return resp, replayed, err
		}
	}
}

// Run executes fn idempotently for key using r's [Store] and [Codec], returning the
// typed result, whether it was replayed from a previous execution, and any error.
//
// Run validates r, ctx, fn, opts, and key.Scope (rejecting conflicting Scope or
// Fingerprint values between key and opts with [ErrInvalidOption]), then parses
// key.ID via [ParseRequestID] even when [IsValidateOnly] is true. When the parsed
// request ID is zero (and not required) or [IsValidateOnly] is true, Run invokes fn
// directly without touching the [Store] or [Codec].
//
// On fresh claims, fn's result is marshaled with r's [Codec] before [Store.Complete].
// Marshal failures release the lease without persisting and return an error wrapping
// [ErrCodec]. On replays, optional [RunOptions.ReplayResolver] runs before unmarshaling
// into T (unmarshal errors wrap [ErrCodec]); persisted failures replay the reconstructed
// [*aipstatus.Error].
func Run[T any](
	ctx context.Context,
	r *Runner,
	key Key,
	fn func(context.Context) (T, error),
	opts ...RunOptions,
) (T, bool, error) {
	var zero T
	if ctx == nil {
		return zero, false, fmt.Errorf("%w: context must not be nil", ErrInvalidOption)
	}
	if fn == nil {
		return zero, false, fmt.Errorf("%w: execution function must not be nil", ErrInvalidOption)
	}
	callCfg, errCfg, reqID, err := prepareRunCall(r, key, opts)
	if err != nil {
		return zero, false, err
	}

	if IsValidateOnly(ctx) || reqID.IsZero() {
		val, execErr := fn(ctx)
		return val, false, execErr
	}

	recKey := RecordKey{
		Scope:     callCfg.scope,
		RequestID: reqID,
	}

	for {
		now := r.clock().UTC()
		claim, err := r.store.Claim(ctx, ClaimRequest{
			Key:            recKey,
			Fingerprint:    callCfg.fingerprint,
			Now:            now,
			LeaseExpiresAt: now.Add(r.leaseTTL),
		})
		if err != nil {
			return zero, false, err
		}
		if claim.Acquired {
			return runClaimed(ctx, r, recKey, claim.Token, fn, errCfg)
		}

		resp, replayed, retry, err := r.handleExistingRecord(ctx, claim.Record, callCfg, errCfg)
		if retry {
			continue
		}
		if err != nil {
			return zero, replayed, err
		}
		var val T
		if unmarshalErr := r.effectiveCodec().Unmarshal(resp, &val); unmarshalErr != nil {
			return zero, false, fmt.Errorf("%w: unmarshal response: %w", ErrCodec, unmarshalErr)
		}
		return val, true, nil
	}
}

func prepareRunCall(r *Runner, key Key, opts []RunOptions) (runConfig, errorConfig, RequestID, error) {
	if r == nil || r.store == nil {
		return runConfig{}, errorConfig{}, RequestID{}, fmt.Errorf("%w: nil or uninitialized runner", ErrInvalidOption)
	}
	if !utf8.ValidString(key.Scope) {
		return runConfig{}, errorConfig{}, RequestID{}, fmt.Errorf("%w: scope must be valid UTF-8", ErrInvalidOption)
	}

	callCfg, err := resolveRunConfig(opts)
	if err != nil {
		return runConfig{}, errorConfig{}, RequestID{}, err
	}
	if key.Scope != "" && callCfg.scope != "" && key.Scope != callCfg.scope {
		return runConfig{}, errorConfig{}, RequestID{}, fmt.Errorf("%w: conflicting scope in Key and RunOptions", ErrInvalidOption)
	}
	if len(key.Fingerprint) > 0 && len(callCfg.fingerprint) > 0 && !bytes.Equal(key.Fingerprint, callCfg.fingerprint) {
		return runConfig{}, errorConfig{}, RequestID{}, fmt.Errorf("%w: conflicting fingerprint in Key and RunOptions", ErrInvalidOption)
	}

	if key.Scope != "" {
		callCfg.scope = key.Scope
	}
	if len(key.Fingerprint) > 0 {
		callCfg.fingerprint = slices.Clone(key.Fingerprint)
	}

	errCfg := r.errCfg.merge(callCfg.errCfg)
	reqID, err := ParseRequestID(key.ID, RequestIDOptions{
		Required:    r.required || callCfg.required,
		ErrorDomain: errCfg.domain,
		Field:       errCfg.field,
	})
	if err != nil {
		return runConfig{}, errorConfig{}, RequestID{}, err
	}
	return callCfg, errCfg, reqID, nil
}

func runClaimed[T any](
	ctx context.Context,
	r *Runner,
	key RecordKey,
	token string,
	fn func(context.Context) (T, error),
	errCfg errorConfig,
) (T, bool, error) {
	var zero T
	completed := false
	defer func() {
		if !completed {
			_ = r.store.Release(context.WithoutCancel(ctx), key, token)
		}
	}()

	val, fnErr := fn(ctx)
	if fnErr != nil {
		if r.persistFailure != nil && r.persistFailure(fnErr) {
			stored := toStoredError(fnErr, errCfg)
			expiresAt := r.clock().UTC().Add(r.ttl)
			completed = true
			if completeErr := r.store.Complete(
				context.WithoutCancel(ctx),
				key,
				token,
				Outcome{Failure: stored},
				expiresAt,
			); completeErr != nil {
				return zero, false, completeErr
			}
			return zero, false, fnErr
		}
		completed = true
		_ = r.store.Release(context.WithoutCancel(ctx), key, token)
		return zero, false, fnErr
	}

	data, marshalErr := r.effectiveCodec().Marshal(val)
	if marshalErr != nil {
		completed = true
		_ = r.store.Release(context.WithoutCancel(ctx), key, token)
		return zero, false, fmt.Errorf("%w: marshal response: %w", ErrCodec, marshalErr)
	}

	expiresAt := r.clock().UTC().Add(r.ttl)
	completed = true
	if completeErr := r.store.Complete(
		context.WithoutCancel(ctx),
		key,
		token,
		Outcome{Response: slices.Clone(data)},
		expiresAt,
	); completeErr != nil {
		return zero, false, completeErr
	}
	return val, false, nil
}

func (r *Runner) effectiveCodec() Codec {
	if r.codec != nil {
		return r.codec
	}
	return jsonCodec{}
}

func (r *Runner) handleExistingRecord(
	ctx context.Context,
	rec Record,
	callCfg runConfig,
	errCfg errorConfig,
) ([]byte, bool, bool, error) {
	if !fingerprintsMatch(callCfg.fingerprint, rec.Fingerprint) {
		return nil, false, false, errCfg.newError(
			ReasonFingerprintMismatch,
			ErrFingerprintMismatch,
			"Request payload does not match the original request for this request ID.",
			nil,
		)
	}

	switch rec.State {
	case StateCompleted:
		resp := slices.Clone(rec.Outcome.Response)
		if callCfg.replayResolver != nil {
			resolved, resolveErr := callCfg.replayResolver(ctx, resp)
			if resolveErr != nil {
				return nil, false, false, resolveErr
			}
			return resolved, true, false, nil
		}
		return resp, true, false, nil

	case StateFailed:
		return nil, true, false, reconstructStoredError(rec.Outcome.Failure, errCfg)

	case StateInFlight:
		if r.waitInterval <= 0 {
			return nil, false, false, errCfg.newCodeError(
				aipstatus.CodeAborted,
				ReasonRequestInFlight,
				ErrRequestInFlight,
				"A request with this request ID is already in flight.",
				nil,
			)
		}
		if err := waitPoll(ctx, r.waitInterval); err != nil {
			return nil, false, false, err
		}
		return nil, false, true, nil

	default:
		return nil, false, false, fmt.Errorf("idempotency: store returned invalid state %s", rec.State)
	}
}

func (r *Runner) executeClaimed(
	ctx context.Context,
	key RecordKey,
	token string,
	fn func(context.Context) ([]byte, error),
	errCfg errorConfig,
) ([]byte, bool, error) {
	completed := false
	defer func() {
		if !completed {
			_ = r.store.Release(context.WithoutCancel(ctx), key, token)
		}
	}()

	resp, fnErr := fn(ctx)
	if fnErr != nil {
		if r.persistFailure != nil && r.persistFailure(fnErr) {
			stored := toStoredError(fnErr, errCfg)
			expiresAt := r.clock().UTC().Add(r.ttl)
			completed = true
			if completeErr := r.store.Complete(
				context.WithoutCancel(ctx),
				key,
				token,
				Outcome{Failure: stored},
				expiresAt,
			); completeErr != nil {
				return nil, false, completeErr
			}
			return nil, false, fnErr
		}
		completed = true
		_ = r.store.Release(context.WithoutCancel(ctx), key, token)
		return nil, false, fnErr
	}

	expiresAt := r.clock().UTC().Add(r.ttl)
	completed = true
	if completeErr := r.store.Complete(
		context.WithoutCancel(ctx),
		key,
		token,
		Outcome{Response: slices.Clone(resp)},
		expiresAt,
	); completeErr != nil {
		return nil, false, completeErr
	}
	return resp, false, nil
}

func waitPoll(ctx context.Context, interval time.Duration) error {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func fingerprintsMatch(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) == 0 {
		return true
	}
	return subtle.ConstantTimeCompare(a, b) == 1
}

func toStoredError(err error, errCfg errorConfig) *StoredError {
	if statusErr, ok := aipstatus.FromError(err); ok {
		return &StoredError{
			Code:    statusErr.Code(),
			Message: statusErr.Message(),
			Info:    statusErr.ErrorInfo(),
		}
	}
	msg := err.Error()
	if !utf8.ValidString(msg) {
		msg = "Request failed."
	}
	return &StoredError{
		Code:    aipstatus.CodeUnknown,
		Message: msg,
		Info: aipstatus.ErrorInfo{
			Reason: "UNKNOWN_ERROR",
			Domain: errCfg.effectiveDomain(),
		},
	}
}

func reconstructStoredError(se *StoredError, errCfg errorConfig) error {
	if se == nil {
		return aipstatus.MustNew(
			aipstatus.CodeInternal,
			"Stored failure payload is missing.",
			aipstatus.ErrorInfo{
				Reason: "STORED_FAILURE_MISSING",
				Domain: errCfg.effectiveDomain(),
			},
		)
	}
	reconstructed, err := aipstatus.New(se.Code, se.Message, se.Info, aipstatus.Options{AllowEmptyMessage: true})
	if err != nil {
		return fmt.Errorf("idempotency: reconstruct stored failure: %w", err)
	}
	return reconstructed
}
