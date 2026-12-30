// Package lro provides transport- and storage-agnostic primitives for
// long-running operations and reusable job executions, including operation
// validation, pluggable payload encoding via [Codec], parallel execution
// policies, validate-only previews, cooperative cancellation and context
// binding, wait polling with in-process wakeups, TTL expiration,
// keyset-paginated listing, and an in-memory [Store].
//
// [Manager] and [MemoryStore] are safe for concurrent use by multiple
// goroutines. [Operation], [Payload], and [Execution] values should be cloned
// before mutating across goroutines.
//
// Configuration, programming, and codec errors return plain errors wrapping
// [ErrInvalidOption] or [ErrCodec]. Runtime validation, lookup, conflict, and
// state transition failures return structured [*aipstatus.Error] values whose
// cause matches the exported Err* sentinels via [errors.Is].
package lro

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/resourcename"
)

const (
	// DefaultErrorDomain is the default [aipstatus.ErrorInfo] domain attached to structured errors.
	DefaultErrorDomain = "github.com/AndreiCocan/golang-aip/lro"
	// DefaultOperationTTL is the default retention lifetime applied when an operation completes (30 days).
	DefaultOperationTTL = 30 * 24 * time.Hour
	// DefaultPollInterval is the default store polling interval used by [Manager.Wait].
	DefaultPollInterval = 250 * time.Millisecond
	// EmptyTypeURL is the canonical type URL for an empty operation response or metadata payload.
	EmptyTypeURL = "type.googleapis.com/google.protobuf.Empty"

	// ReasonOperationNotFound is the [aipstatus.ErrorInfo] reason used when an operation does not exist.
	ReasonOperationNotFound = "LRO_OPERATION_NOT_FOUND"
	// ReasonOperationAlreadyExists is the [aipstatus.ErrorInfo] reason used when creating a duplicate operation name.
	ReasonOperationAlreadyExists = "LRO_OPERATION_ALREADY_EXISTS"
	// ReasonParallelOperation is the [aipstatus.ErrorInfo] reason used when a parallel operation is rejected on the same target.
	ReasonParallelOperation = "LRO_PARALLEL_OPERATION"
	// ReasonOperationPreempted is the [aipstatus.ErrorInfo] reason used when an active operation is aborted by a newer operation.
	ReasonOperationPreempted = "LRO_OPERATION_PREEMPTED"
	// ReasonOperationDone is the [aipstatus.ErrorInfo] reason used when mutating or rejecting cancellation on a completed operation.
	ReasonOperationDone = "LRO_OPERATION_DONE"
	// ReasonOperationNotDone is the [aipstatus.ErrorInfo] reason used when deleting or decoding an active operation.
	ReasonOperationNotDone = "LRO_OPERATION_NOT_DONE"
	// ReasonOperationFailed is the [aipstatus.ErrorInfo] reason used when wrapping a non-structured failure into an [*aipstatus.Error].
	ReasonOperationFailed = "LRO_OPERATION_FAILED"
	// ReasonOperationCancelled is the [aipstatus.ErrorInfo] reason callers may attach to cancellation failures.
	ReasonOperationCancelled = "LRO_OPERATION_CANCELLED"
	// ReasonInvalidOperation is the [aipstatus.ErrorInfo] reason used when an [Operation] or completion request violates invariants.
	ReasonInvalidOperation = "LRO_INVALID_OPERATION"
	// ReasonInvalidOperationName is the [aipstatus.ErrorInfo] reason used when an operation name or parent is malformed.
	ReasonInvalidOperationName = "LRO_INVALID_OPERATION_NAME"
	// ReasonInvalidTarget is the [aipstatus.ErrorInfo] reason used when a target resource name is malformed.
	ReasonInvalidTarget = "LRO_INVALID_TARGET"
	// ReasonInvalidPayload is the [aipstatus.ErrorInfo] reason used when a [Payload] is nil or has an invalid type URL.
	ReasonInvalidPayload = "LRO_INVALID_PAYLOAD"
	// ReasonInvalidJobName is the [aipstatus.ErrorInfo] reason used when a job resource type, job name, or run method name is invalid.
	ReasonInvalidJobName = "LRO_INVALID_JOB_NAME"
	// ReasonInvalidExecutionName is the [aipstatus.ErrorInfo] reason used when a job execution name or execution ID is invalid.
	ReasonInvalidExecutionName = "LRO_INVALID_EXECUTION_NAME"
	// ReasonInvalidExecution is the [aipstatus.ErrorInfo] reason used when an [Execution] violates field or timestamp invariants.
	ReasonInvalidExecution = "LRO_INVALID_EXECUTION"
	// ReasonInvalidStateTransition is the [aipstatus.ErrorInfo] reason used when an [Execution] transition is disallowed.
	ReasonInvalidStateTransition = "LRO_INVALID_STATE_TRANSITION"
)

var (
	// ErrInvalidOption reports that a configuration option, store, context, cursor, or receiver is invalid.
	ErrInvalidOption = errors.New("lro: invalid option")
	// ErrCodec reports that a [Codec] failed to marshal or unmarshal an operation metadata or response value.
	ErrCodec = errors.New("lro: codec error")

	// ErrNotFound is the internal cause attached to [aipstatus.CodeNotFound] errors for missing operations.
	ErrNotFound = errors.New("lro: operation not found")
	// ErrAlreadyExists is the internal cause attached to [aipstatus.CodeAlreadyExists] errors for duplicate operation names.
	ErrAlreadyExists = errors.New("lro: operation already exists")
	// ErrParallelOperation is the internal cause attached to [aipstatus.CodeAborted] errors when parallel execution on a target is rejected.
	ErrParallelOperation = errors.New("lro: parallel operation already in progress")
	// ErrOperationPreempted is the internal cause attached to [aipstatus.CodeAborted] errors when a newer operation preempts an active one.
	ErrOperationPreempted = errors.New("lro: operation preempted by newer operation")
	// ErrOperationDone is the internal cause attached to [aipstatus.CodeFailedPrecondition] errors when modifying an already-completed operation.
	ErrOperationDone = errors.New("lro: operation is already done")
	// ErrOperationNotDone is the internal cause attached to [aipstatus.CodeFailedPrecondition] errors when deleting or decoding an incomplete operation.
	ErrOperationNotDone = errors.New("lro: operation is not done")
	// ErrInvalidOperation is the internal cause attached to [aipstatus.CodeInvalidArgument] errors for invalid operation state or timestamps.
	ErrInvalidOperation = errors.New("lro: invalid operation")
	// ErrInvalidOperationName is the internal cause attached to [aipstatus.CodeInvalidArgument] errors for malformed operation names or parents.
	ErrInvalidOperationName = errors.New("lro: invalid operation name")
	// ErrInvalidTarget is the internal cause attached to [aipstatus.CodeInvalidArgument] errors for malformed target resource names.
	ErrInvalidTarget = errors.New("lro: invalid target resource name")
	// ErrInvalidPayload is the internal cause attached to [aipstatus.CodeInvalidArgument] errors for nil or malformed payloads.
	ErrInvalidPayload = errors.New("lro: invalid payload")
	// ErrInvalidJobName is the internal cause attached to [aipstatus.CodeInvalidArgument] errors for invalid job names, types, or run method names.
	ErrInvalidJobName = errors.New("lro: invalid job name")
	// ErrInvalidExecutionName is the internal cause attached to [aipstatus.CodeInvalidArgument] errors for malformed job execution names.
	ErrInvalidExecutionName = errors.New("lro: invalid execution name")
	// ErrInvalidExecution is the internal cause attached to [aipstatus.CodeInvalidArgument] errors for invalid job execution fields.
	ErrInvalidExecution = errors.New("lro: invalid execution")
	// ErrInvalidStateTransition is the internal cause attached to [aipstatus.CodeFailedPrecondition] errors for disallowed execution state transitions.
	ErrInvalidStateTransition = errors.New("lro: invalid execution state transition")
)

// Codec encodes arbitrary Go values into [*Payload] envelopes and decodes
// [*Payload] envelopes back into caller-provided destinations.
// Implementations must be safe for concurrent use when shared across a [Manager].
type Codec interface {
	Marshal(v any) (*Payload, error)
	Unmarshal(p *Payload, dst any) error
}

type jsonCodec struct{}

func (jsonCodec) Marshal(v any) (*Payload, error) {
	if v == nil {
		return EmptyPayload(), nil
	}
	if p, ok := v.(*Payload); ok {
		if p == nil {
			return nil, fmt.Errorf("typed-nil *Payload is not allowed")
		}
		return p.Clone(), nil
	}
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return &Payload{
		TypeURL: jsonTypeURL(v),
		Data:    data,
	}, nil
}

func (jsonCodec) Unmarshal(p *Payload, dst any) error {
	if p == nil {
		return fmt.Errorf("payload must not be nil")
	}
	if dst == nil {
		return fmt.Errorf("destination must not be nil")
	}
	if p.TypeURL == EmptyTypeURL && len(p.Data) == 0 {
		return nil
	}
	return json.Unmarshal(p.Data, dst)
}

func jsonTypeURL(v any) string {
	t := reflect.TypeOf(v)
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == nil {
		return "json/value"
	}
	if name := t.Name(); name != "" {
		pkg := sanitizeTypeURLSegment(t.PkgPath())
		cleanName := sanitizeTypeURLSegment(name)
		if pkg != "" {
			return "json/" + pkg + "/" + cleanName
		}
		return "json/" + cleanName
	}
	kind := sanitizeTypeURLSegment(t.Kind().String())
	if kind == "" {
		kind = "value"
	}
	return "json/" + kind
}

func sanitizeTypeURLSegment(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := range len(s) {
		ch := s[i]
		if ch > 0x20 && ch < 0x7f {
			b.WriteByte(ch)
		} else {
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), "/")
}

type errorConfig struct {
	domain string
}

func buildErrorConfig(domain string) (errorConfig, error) {
	if domain == "" {
		return errorConfig{}, nil
	}
	if !isValidErrorDomain(domain) {
		return errorConfig{}, fmt.Errorf("%w: error domain must be non-empty printable non-whitespace ASCII", ErrInvalidOption)
	}
	return errorConfig{domain: domain}, nil
}

func isValidErrorDomain(domain string) bool {
	if domain == "" {
		return false
	}
	for i := range len(domain) {
		b := domain[i]
		if b <= 0x20 || b >= 0x7f {
			return false
		}
	}
	return true
}

func (c errorConfig) effectiveDomain() string {
	if c.domain != "" {
		return c.domain
	}
	return DefaultErrorDomain
}

func (c errorConfig) merge(override errorConfig) errorConfig {
	out := c
	if override.domain != "" {
		out.domain = override.domain
	}
	return out
}

func (c errorConfig) newError(
	code aipstatus.Code,
	reason string,
	cause error,
	message string,
	metadata map[string]string,
) *aipstatus.Error {
	return aipstatus.MustNew(
		code,
		message,
		aipstatus.ErrorInfo{
			Reason:   reason,
			Domain:   c.effectiveDomain(),
			Metadata: metadata,
		},
		aipstatus.Options{Cause: cause},
	)
}

// Payload carries an opaque serialized message identified by TypeURL, mirroring
// a typed envelope without depending on any specific wire format or protobuf runtime.
type Payload struct {
	TypeURL string
	Data    []byte
}

// EmptyPayload returns a valid [*Payload] whose TypeURL is [EmptyTypeURL] and Data is nil.
func EmptyPayload() *Payload {
	return &Payload{
		TypeURL: EmptyTypeURL,
	}
}

// Validate checks that p is non-nil and carries a valid TypeURL containing no
// ASCII whitespace or control characters and at least one '/' separating a
// non-empty prefix from a non-empty type name. Validation failures return an
// [*aipstatus.Error] with code [aipstatus.CodeInvalidArgument] wrapping [ErrInvalidPayload].
func (p *Payload) Validate() error {
	return validatePayload(p, errorConfig{})
}

func validatePayload(p *Payload, errCfg errorConfig) error {
	if p == nil {
		return errCfg.newError(aipstatus.CodeInvalidArgument, ReasonInvalidPayload, ErrInvalidPayload, "Payload must not be nil.", nil)
	}
	if !isValidTypeURL(p.TypeURL) {
		return errCfg.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidPayload,
			ErrInvalidPayload,
			"Payload type URL must be a valid non-empty type URL containing '/'.",
			nil,
		)
	}
	return nil
}

func isValidTypeURL(raw string) bool {
	if raw == "" || !utf8.ValidString(raw) {
		return false
	}
	for i := range len(raw) {
		b := raw[i]
		if b <= 0x20 || b == 0x7f {
			return false
		}
	}
	slash := strings.LastIndexByte(raw, '/')
	return slash > 0 && slash < len(raw)-1
}

// Clone returns a deep copy of p with a cloned Data slice, or nil if p is nil.
func (p *Payload) Clone() *Payload {
	if p == nil {
		return nil
	}
	return &Payload{
		TypeURL: p.TypeURL,
		Data:    slices.Clone(p.Data),
	}
}

// Equal reports whether p and other are both nil or have identical TypeURL and Data bytes.
func (p *Payload) Equal(other *Payload) bool {
	if p == nil || other == nil {
		return p == other
	}
	return p.TypeURL == other.TypeURL && bytes.Equal(p.Data, other.Data)
}

// Operation represents the state, optional progress metadata, and eventual
// terminal outcome (either Response or Error) of a long-running operation.
type Operation struct {
	Name       string
	Target     string
	Metadata   *Payload
	Done       bool
	Response   *Payload
	Error      *aipstatus.Error
	Cancelled  bool
	CreateTime time.Time
	UpdateTime time.Time
	ExpireTime time.Time
}

// Validate enforces all [Operation] invariants:
//   - Pending operations (!Done) must have nil Response and Error.
//   - Completed operations (Done) must specify exactly one of Response or Error,
//     and any Error must have a non-OK canonical status code.
//   - Name must be a valid operation name whenever !Done, Error != nil, or Name != "";
//     completed successful preview operations may leave Name empty.
//   - Non-empty Target must be a valid relative resource name without wildcards.
//   - Non-nil Metadata and Response payloads must pass [Payload.Validate].
//   - Non-zero UpdateTime and ExpireTime must not precede a non-zero CreateTime.
//
// Violations return an [*aipstatus.Error] with code [aipstatus.CodeInvalidArgument].
func (o Operation) Validate() error {
	if err := validateOperationOutcome(&o); err != nil {
		return err
	}
	if o.Name != "" || !o.Done || o.Error != nil {
		if err := validateOperationName(o.Name, errorConfig{}); err != nil {
			return err
		}
	}
	if o.Target != "" {
		if err := validateTargetName(o.Target, errorConfig{}); err != nil {
			return err
		}
	}
	if o.Metadata != nil {
		if err := validatePayload(o.Metadata, errorConfig{}); err != nil {
			return err
		}
	}
	return validateOperationTimes(&o)
}

func validateOperationOutcome(o *Operation) error {
	if !o.Done {
		if o.Response != nil || o.Error != nil {
			return errorConfig{}.newError(
				aipstatus.CodeInvalidArgument,
				ReasonInvalidOperation,
				ErrInvalidOperation,
				"Pending operation must not carry a response or error.",
				nil,
			)
		}
		return nil
	}
	if (o.Response != nil) == (o.Error != nil) {
		return errorConfig{}.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidOperation,
			ErrInvalidOperation,
			"Completed operation must specify exactly one of response or error.",
			nil,
		)
	}
	if o.Response != nil {
		return validatePayload(o.Response, errorConfig{})
	}
	if !o.Error.Code().IsError() {
		return errorConfig{}.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidOperation,
			ErrInvalidOperation,
			"Operation error must have a non-OK canonical status code.",
			nil,
		)
	}
	return nil
}

func validateOperationTimes(o *Operation) error {
	if o.CreateTime.IsZero() {
		return nil
	}
	if !o.UpdateTime.IsZero() && o.UpdateTime.Before(o.CreateTime) {
		return errorConfig{}.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidOperation,
			ErrInvalidOperation,
			"Operation update time must not precede create time.",
			nil,
		)
	}
	if !o.ExpireTime.IsZero() && o.ExpireTime.Before(o.CreateTime) {
		return errorConfig{}.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidOperation,
			ErrInvalidOperation,
			"Operation expire time must not precede create time.",
			nil,
		)
	}
	return nil
}

// Clone returns a copy of o with defensively cloned Metadata and Response payloads.
func (o Operation) Clone() Operation {
	out := o
	out.Metadata = o.Metadata.Clone()
	out.Response = o.Response.Clone()
	return out
}

// Parent returns the parent resource name prefix preceding "/operations/{id}",
// or "" for top-level "operations/{id}" names and empty or unrecognized names.
func (o Operation) Parent() string {
	parent, ok := splitOperationName(o.Name)
	if !ok {
		return ""
	}
	return parent
}

// Succeeded reports whether o is done with a non-nil Response and nil Error.
func (o Operation) Succeeded() bool {
	return o.Done && o.Response != nil && o.Error == nil
}

// Failed reports whether o is done with a non-nil Error.
func (o Operation) Failed() bool {
	return o.Done && o.Error != nil
}

// IsExpired reports whether o has a non-zero ExpireTime at or before now.
func (o Operation) IsExpired(now time.Time) bool {
	return !o.ExpireTime.IsZero() && !now.Before(o.ExpireTime)
}

// ValidateOperationName validates that name is a wildcard-free relative resource
// name of the form "operations/{id}" or "{parent}/operations/{id}", where any
// non-empty parent is itself a valid relative resource name.
// Validation failures return an [*aipstatus.Error] wrapping [ErrInvalidOperationName].
func ValidateOperationName(name string) error {
	return validateOperationName(name, errorConfig{})
}

func validateOperationName(name string, errCfg errorConfig) error {
	if err := resourcename.Validate(name); err != nil {
		return errCfg.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidOperationName,
			ErrInvalidOperationName,
			"Operation name must be a valid relative resource name without wildcards.",
			nil,
		)
	}
	parent, ok := splitOperationName(name)
	if !ok {
		return errCfg.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidOperationName,
			ErrInvalidOperationName,
			"Operation name must have format 'operations/{id}' or '{parent}/operations/{id}'.",
			nil,
		)
	}
	if parent != "" {
		if err := resourcename.Validate(parent); err != nil {
			return errCfg.newError(
				aipstatus.CodeInvalidArgument,
				ReasonInvalidOperationName,
				ErrInvalidOperationName,
				"Operation parent must be a valid relative resource name without wildcards.",
				nil,
			)
		}
	}
	return nil
}

// FormatOperationName formats and validates "operations/{operationID}" (when parent
// is empty) or "{parent}/operations/{operationID}".
// Invalid parents or operation IDs return an [*aipstatus.Error] wrapping [ErrInvalidOperationName].
func FormatOperationName(parent, operationID string) (string, error) {
	return formatOperationName(parent, operationID, errorConfig{})
}

func formatOperationName(parent, operationID string, errCfg errorConfig) (string, error) {
	if operationID == "" || strings.ContainsRune(operationID, '/') {
		return "", errCfg.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidOperationName,
			ErrInvalidOperationName,
			"Operation ID must be a non-empty single path segment.",
			nil,
		)
	}
	candidate := "operations/" + operationID
	if parent != "" {
		candidate = parent + "/operations/" + operationID
	}
	if err := validateOperationName(candidate, errCfg); err != nil {
		return "", err
	}
	return candidate, nil
}

func splitOperationName(name string) (string, bool) {
	lastSlash := strings.LastIndexByte(name, '/')
	if lastSlash <= 0 || lastSlash == len(name)-1 {
		return "", false
	}
	prefix := name[:lastSlash]
	if prefix == "operations" {
		return "", true
	}
	parent, ok := strings.CutSuffix(prefix, "/operations")
	if !ok || parent == "" {
		return "", false
	}
	return parent, true
}

func validateTargetName(target string, errCfg errorConfig) error {
	if err := resourcename.Validate(target); err != nil {
		return errCfg.newError(
			aipstatus.CodeInvalidArgument,
			ReasonInvalidTarget,
			ErrInvalidTarget,
			"Target must be a valid relative resource name without wildcards.",
			nil,
		)
	}
	return nil
}

func normalizeTime(t time.Time) time.Time {
	if t.IsZero() {
		return time.Time{}
	}
	return t.UTC().Round(0)
}
