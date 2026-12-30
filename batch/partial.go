package batch

import (
	"context"
	"fmt"
	"maps"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/lro"
)

// DefaultMetadataType is the default operation metadata message type name
// referenced in [AllFailedError] messages.
const DefaultMetadataType = "BatchOperationMetadata"

// AllFailedOptions configures [AllFailedError].
type AllFailedOptions struct {
	// MetadataType overrides [DefaultMetadataType]. When non-empty, it must be
	// UpperCamelCase ASCII matching "Batch*OperationMetadata".
	MetadataType string
	// ErrorDomain overrides [DefaultErrorDomain] on the returned error.
	ErrorDomain string
}

// PartialOptions configures [NewPartialTracker] and [RunPartial].
type PartialOptions struct {
	// MetadataType overrides [DefaultMetadataType] in the all-failed operation
	// error message. When non-empty, it must match "Batch*OperationMetadata".
	MetadataType string
	// TransientClassifier optionally marks additional [*aipstatus.Error] values
	// as transient beyond [IsTransientError].
	TransientClassifier func(*aipstatus.Error) bool
	// DisablePartial rejects partial-success tracking with an [*aipstatus.Error]
	// wrapping [ErrPartialSuccessNotSupported] when true.
	DisablePartial bool
	// ErrorDomain overrides [DefaultErrorDomain] on structured errors.
	ErrorDomain string
}

type allFailedConfig struct {
	metadataType string
	errCfg       errorConfig
}

func (c allFailedConfig) effectiveMetadataType() string {
	if c.metadataType != "" {
		return c.metadataType
	}
	return DefaultMetadataType
}

type partialConfig struct {
	allFailedConfig
	classifier             func(*aipstatus.Error) bool
	partialSuccessDisabled bool
}

func resolveAllFailedConfig(opts []AllFailedOptions) (allFailedConfig, error) {
	if len(opts) > 1 {
		return allFailedConfig{}, fmt.Errorf("%w: at most one AllFailedOptions may be provided", ErrInvalidOption)
	}
	if len(opts) == 0 {
		return allFailedConfig{}, nil
	}
	o := opts[0]
	if o.MetadataType != "" && !isValidMetadataType(o.MetadataType) {
		return allFailedConfig{}, fmt.Errorf("%w: metadata type %q must be UpperCamelCase ASCII matching Batch*OperationMetadata", ErrInvalidOption, o.MetadataType)
	}
	errCfg, err := buildErrorConfig(o.ErrorDomain)
	if err != nil {
		return allFailedConfig{}, err
	}
	return allFailedConfig{
		metadataType: o.MetadataType,
		errCfg:       errCfg,
	}, nil
}

func resolvePartialConfig(opts []PartialOptions) (partialConfig, error) {
	if len(opts) > 1 {
		return partialConfig{}, fmt.Errorf("%w: at most one PartialOptions may be provided", ErrInvalidOption)
	}
	if len(opts) == 0 {
		return partialConfig{}, nil
	}
	o := opts[0]
	if o.MetadataType != "" && !isValidMetadataType(o.MetadataType) {
		return partialConfig{}, fmt.Errorf("%w: metadata type %q must be UpperCamelCase ASCII matching Batch*OperationMetadata", ErrInvalidOption, o.MetadataType)
	}
	errCfg, err := buildErrorConfig(o.ErrorDomain)
	if err != nil {
		return partialConfig{}, err
	}
	return partialConfig{
		allFailedConfig: allFailedConfig{
			metadataType: o.MetadataType,
			errCfg:       errCfg,
		},
		classifier:             o.TransientClassifier,
		partialSuccessDisabled: o.DisablePartial,
	}, nil
}

func (c partialConfig) isTransient(err *aipstatus.Error) bool {
	if IsTransientError(err) {
		return true
	}
	return c.classifier != nil && c.classifier(err)
}

func isValidMetadataType(name string) bool {
	rest, ok := strings.CutPrefix(name, "Batch")
	if !ok {
		return false
	}
	middle, ok := strings.CutSuffix(rest, "OperationMetadata")
	if !ok {
		return false
	}
	if middle == "" {
		return true
	}
	if middle[0] < 'A' || middle[0] > 'Z' {
		return false
	}
	for i := 1; i < len(middle); i++ {
		b := middle[i]
		isUpper := b >= 'A' && b <= 'Z'
		isLower := b >= 'a' && b <= 'z'
		isDigit := b >= '0' && b <= '9'
		if !isUpper && !isLower && !isDigit {
			return false
		}
	}
	return true
}

// IsTransientError reports whether err represents a transient failure that
// should abort or retry rather than be recorded as a permanent per-item partial
// failure. Returns true for [aipstatus.CodeUnavailable],
// [aipstatus.CodeDeadlineExceeded], or any error carrying an
// [aipstatus.RetryInfo] detail.
func IsTransientError(err *aipstatus.Error) bool {
	if err == nil || !err.Code().IsError() {
		return false
	}
	code := err.Code()
	if code == aipstatus.CodeUnavailable || code == aipstatus.CodeDeadlineExceeded {
		return true
	}
	_, hasRetry := aipstatus.DetailAs[aipstatus.RetryInfo](err)
	return hasRetry
}

// AllFailedError constructs the canonical [aipstatus.CodeAborted] operation
// error (wrapping [ErrAllRequestsFailed]) used when every item in a partial
// batch fails. Passing more than one [AllFailedOptions], an invalid metadata
// type or error domain, or a total outside [1, math.MaxInt32] returns an error
// wrapping [ErrInvalidOption].
func AllFailedError(total int, opts ...AllFailedOptions) (*aipstatus.Error, error) {
	cfg, err := resolveAllFailedConfig(opts)
	if err != nil {
		return nil, err
	}
	if total <= 0 || total > math.MaxInt32 {
		return nil, fmt.Errorf("%w: total must be between 1 and %d", ErrInvalidOption, math.MaxInt32)
	}
	return buildAllFailedError(total, cfg), nil
}

func buildAllFailedError(total int, cfg allFailedConfig) *aipstatus.Error {
	metaType := cfg.effectiveMetadataType()
	msg := "None of the requests succeeded, refer to the " + metaType + ".failed_requests for individual error details"
	return aipstatus.MustNew(
		aipstatus.CodeAborted,
		msg,
		aipstatus.ErrorInfo{
			Reason: ReasonAllRequestsFailed,
			Domain: cfg.errCfg.effectiveDomain(),
			Metadata: map[string]string{
				"total_requests": strconv.Itoa(total),
				"metadata_type":  metaType,
			},
		},
		aipstatus.Options{Cause: ErrAllRequestsFailed},
	)
}

// PartialMetadata summarizes in-progress or completed partial-failure batch
// counts and per-index failures suitable for encoding as long-running operation
// metadata.
type PartialMetadata struct {
	TotalRequests  int
	SucceededCount int
	FailedCount    int
	FailedRequests map[int32]*aipstatus.Error
}

// PartialResult holds the completed outcomes of a partial-failure batch run
// produced by [PartialTracker.Finish] or [RunPartial].
type PartialResult[Res any] struct {
	TotalRequests  int
	Responses      []Res
	FailedRequests map[int32]*aipstatus.Error
	OperationError *aipstatus.Error
}

// AllSucceeded reports whether no items failed and OperationError is nil.
func (r PartialResult[Res]) AllSucceeded() bool {
	return len(r.FailedRequests) == 0 && r.OperationError == nil
}

// AllFailed reports whether TotalRequests is positive and every request failed.
func (r PartialResult[Res]) AllFailed() bool {
	return r.TotalRequests > 0 && len(r.FailedRequests) == r.TotalRequests
}

// HasPartialFailures reports whether at least one request failed and at least
// one request succeeded.
func (r PartialResult[Res]) HasPartialFailures() bool {
	return len(r.FailedRequests) > 0 && len(r.FailedRequests) < r.TotalRequests
}

// Metadata returns a [PartialMetadata] snapshot derived from r with a cloned
// FailedRequests map.
func (r PartialResult[Res]) Metadata() PartialMetadata {
	failedCount := len(r.FailedRequests)
	succeededCount := max(0, r.TotalRequests-failedCount)
	return PartialMetadata{
		TotalRequests:  r.TotalRequests,
		SucceededCount: succeededCount,
		FailedCount:    failedCount,
		FailedRequests: maps.Clone(r.FailedRequests),
	}
}

type partialSlot[Res any] struct {
	recorded  bool
	succeeded bool
	response  Res
	err       *aipstatus.Error
}

// PartialTracker records per-index successes and non-transient failures for a
// fixed-size batch and produces a [PartialResult] once all items are recorded.
// PartialTracker is safe for concurrent use by multiple goroutines.
type PartialTracker[Res any] struct {
	mu        sync.Mutex
	total     int
	recorded  int
	succeeded int
	failed    int
	slots     []partialSlot[Res]
	cfg       partialConfig
}

// NewPartialTracker creates a [PartialTracker] expecting total outcomes.
// When [PartialOptions.DisablePartial] is true, it returns an [*aipstatus.Error]
// with code [aipstatus.CodeInvalidArgument] wrapping
// [ErrPartialSuccessNotSupported]. Passing more than one [PartialOptions], an
// invalid metadata type or error domain, or a total outside [0, math.MaxInt32]
// returns an error wrapping [ErrInvalidOption].
func NewPartialTracker[Res any](total int, opts ...PartialOptions) (*PartialTracker[Res], error) {
	cfg, err := resolvePartialConfig(opts)
	if err != nil {
		return nil, err
	}
	if cfg.partialSuccessDisabled {
		return nil, cfg.errCfg.newFieldError(
			ReasonPartialSuccessNotSupported,
			ErrPartialSuccessNotSupported,
			"return_partial_success",
			"Partial success is not supported for this batch operation.",
			nil,
		)
	}
	if total < 0 || total > math.MaxInt32 {
		return nil, fmt.Errorf("%w: total must be between 0 and %d", ErrInvalidOption, math.MaxInt32)
	}
	return &PartialTracker[Res]{
		total: total,
		slots: make([]partialSlot[Res], total),
		cfg:   cfg,
	}, nil
}

// RecordSuccess stores the successful response res for the child request at
// index. Returns an error wrapping [ErrInvalidOption] if t is nil, or
// [ErrInvalidIndex] if index is out of range or already recorded.
func (t *PartialTracker[Res]) RecordSuccess(index int, res Res) error {
	if t == nil {
		return fmt.Errorf("%w: nil partial tracker", ErrInvalidOption)
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	if index < 0 || index >= t.total {
		return fmt.Errorf("%w: index %d out of range [0, %d)", ErrInvalidIndex, index, t.total)
	}
	if t.slots[index].recorded {
		return fmt.Errorf("%w: index %d already recorded", ErrInvalidIndex, index)
	}
	t.slots[index] = partialSlot[Res]{
		recorded:  true,
		succeeded: true,
		response:  res,
	}
	t.recorded++
	t.succeeded++
	return nil
}

// RecordFailure stores a non-transient failure err for the child request at
// index. Returns an error wrapping [ErrInvalidOption] if t is nil or err is
// nil/non-error, [ErrTransientPartialError] if err is classified as transient,
// or [ErrInvalidIndex] if index is out of range or already recorded.
func (t *PartialTracker[Res]) RecordFailure(index int, err *aipstatus.Error) error {
	if t == nil {
		return fmt.Errorf("%w: nil partial tracker", ErrInvalidOption)
	}
	if err == nil || !err.Code().IsError() {
		return fmt.Errorf("%w: failure error must be an initialized status error", ErrInvalidOption)
	}
	if t.cfg.isTransient(err) {
		return fmt.Errorf("%w: %w", ErrTransientPartialError, err)
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	if index < 0 || index >= t.total {
		return fmt.Errorf("%w: index %d out of range [0, %d)", ErrInvalidIndex, index, t.total)
	}
	if t.slots[index].recorded {
		return fmt.Errorf("%w: index %d already recorded", ErrInvalidIndex, index)
	}
	t.slots[index] = partialSlot[Res]{
		recorded:  true,
		succeeded: false,
		err:       err,
	}
	t.recorded++
	t.failed++
	return nil
}

// Snapshot returns a point-in-time [PartialMetadata] view of all recorded
// outcomes with a fresh FailedRequests map. Returns a zero value when t is nil.
func (t *PartialTracker[Res]) Snapshot() PartialMetadata {
	if t == nil {
		return PartialMetadata{}
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	meta := PartialMetadata{
		TotalRequests:  t.total,
		SucceededCount: t.succeeded,
		FailedCount:    t.failed,
	}
	if t.failed > 0 {
		failedMap := make(map[int32]*aipstatus.Error, t.failed)
		for i := range t.slots {
			if t.slots[i].recorded && !t.slots[i].succeeded {
				failedMap[indexToInt32(i)] = t.slots[i].err
			}
		}
		meta.FailedRequests = failedMap
	}
	return meta
}

// Finish finalizes tracking and returns the ordered [PartialResult].
// When every item failed in a non-empty batch, OperationError is populated with
// the canonical all-failed error. Returns an error wrapping [ErrInvalidOption]
// if t is nil, or [ErrIncompleteBatch] if any index has not been recorded yet.
func (t *PartialTracker[Res]) Finish() (PartialResult[Res], error) {
	if t == nil {
		return PartialResult[Res]{}, fmt.Errorf("%w: nil partial tracker", ErrInvalidOption)
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.recorded < t.total {
		return PartialResult[Res]{}, fmt.Errorf("%w: recorded %d of %d requests", ErrIncompleteBatch, t.recorded, t.total)
	}

	var responses []Res
	if t.succeeded > 0 {
		responses = make([]Res, 0, t.succeeded)
	}
	var failedMap map[int32]*aipstatus.Error
	if t.failed > 0 {
		failedMap = make(map[int32]*aipstatus.Error, t.failed)
	}

	for i := range t.slots {
		if t.slots[i].succeeded {
			responses = append(responses, t.slots[i].response)
		} else {
			failedMap[indexToInt32(i)] = t.slots[i].err
		}
	}

	var opErr *aipstatus.Error
	if t.total > 0 && t.failed == t.total {
		opErr = buildAllFailedError(t.total, t.cfg.allFailedConfig)
	}

	return PartialResult[Res]{
		TotalRequests:  t.total,
		Responses:      responses,
		FailedRequests: failedMap,
		OperationError: opErr,
	}, nil
}

func indexToInt32(i int) int32 {
	if i < 0 || i > math.MaxInt32 {
		return 0
	}
	return int32(i)
}

// RunPartial executes fn sequentially for each item in items, recording
// successes and non-transient [*aipstatus.Error] failures in a [PartialTracker].
// Context cancellation, non-[*aipstatus.Error] errors, and transient failures
// abort immediately and return the triggering error. Nil ctx or fn returns an
// error wrapping [ErrInvalidOption].
func RunPartial[Item, Res any](
	ctx context.Context,
	items []Item,
	fn func(ctx context.Context, index int, item Item) (Res, error),
	opts ...PartialOptions,
) (PartialResult[Res], error) {
	if ctx == nil {
		return PartialResult[Res]{}, fmt.Errorf("%w: context must not be nil", ErrInvalidOption)
	}
	if fn == nil {
		return PartialResult[Res]{}, fmt.Errorf("%w: item handler must not be nil", ErrInvalidOption)
	}
	if err := ctx.Err(); err != nil {
		return PartialResult[Res]{}, err
	}

	tracker, err := NewPartialTracker[Res](len(items), opts...)
	if err != nil {
		return PartialResult[Res]{}, err
	}

	for i, item := range items {
		if err := ctx.Err(); err != nil {
			return PartialResult[Res]{}, err
		}
		res, err := fn(ctx, i, item)
		if err == nil {
			if recErr := tracker.RecordSuccess(i, res); recErr != nil {
				return PartialResult[Res]{}, recErr
			}
			continue
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return PartialResult[Res]{}, ctxErr
		}
		statusErr, ok := aipstatus.FromError(err)
		if !ok {
			return PartialResult[Res]{}, err
		}
		if recErr := tracker.RecordFailure(i, statusErr); recErr != nil {
			return PartialResult[Res]{}, recErr
		}
	}

	return tracker.Finish()
}

// CompleteOperation finishes the long-running operation opName on mgr using
// result, encoding final [PartialMetadata] with encodeMetadata and (unless all
// requests failed or result.OperationError is non-nil) encoding
// result.Responses with encodeResponse. Any FinalMetadata field on opts is
// overwritten with the encoded metadata payload. Nil ctx, mgr, encodeResponse,
// or encodeMetadata, or passing more than one [lro.CompleteOptions], returns an
// error wrapping [ErrInvalidOption].
func CompleteOperation[Res any](
	ctx context.Context,
	mgr *lro.Manager,
	opName string,
	result PartialResult[Res],
	encodeResponse func([]Res) (*lro.Payload, error),
	encodeMetadata func(PartialMetadata) (*lro.Payload, error),
	opts ...lro.CompleteOptions,
) (lro.Operation, error) {
	if ctx == nil {
		return lro.Operation{}, fmt.Errorf("%w: context must not be nil", ErrInvalidOption)
	}
	if mgr == nil {
		return lro.Operation{}, fmt.Errorf("%w: manager must not be nil", ErrInvalidOption)
	}
	if encodeResponse == nil {
		return lro.Operation{}, fmt.Errorf("%w: encodeResponse must not be nil", ErrInvalidOption)
	}
	if encodeMetadata == nil {
		return lro.Operation{}, fmt.Errorf("%w: encodeMetadata must not be nil", ErrInvalidOption)
	}
	if len(opts) > 1 {
		return lro.Operation{}, fmt.Errorf("%w: at most one CompleteOptions may be provided", ErrInvalidOption)
	}
	if err := ctx.Err(); err != nil {
		return lro.Operation{}, err
	}

	opErr, failOp, err := resolveOperationError(result)
	if err != nil {
		return lro.Operation{}, err
	}

	metaPayload, err := encodeMetadata(result.Metadata())
	if err != nil {
		return lro.Operation{}, err
	}

	var completeOpts lro.CompleteOptions
	if len(opts) == 1 {
		completeOpts = opts[0]
	}
	completeOpts.FinalMetadata = metaPayload

	if failOp {
		return mgr.Fail(ctx, opName, opErr, completeOpts)
	}

	respPayload, err := encodeResponse(result.Responses)
	if err != nil {
		return lro.Operation{}, err
	}
	return mgr.CompletePayload(ctx, opName, respPayload, completeOpts)
}

func resolveOperationError[Res any](result PartialResult[Res]) (*aipstatus.Error, bool, error) {
	if result.OperationError != nil {
		if !result.OperationError.Code().IsError() {
			return nil, false, fmt.Errorf("%w: operation error must be an initialized status error", ErrInvalidOption)
		}
		return result.OperationError, true, nil
	}
	if result.AllFailed() {
		opErr, err := AllFailedError(result.TotalRequests)
		if err != nil {
			return nil, false, err
		}
		return opErr, true, nil
	}
	return nil, false, nil
}
