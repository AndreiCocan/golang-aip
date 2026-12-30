package aippgx

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

const (
	// DefaultErrorDomain is the default [aipstatus.ErrorInfo] domain attached to
	// structured errors produced by [ErrorMapper], [IdempotencyStore], and [LROStore].
	DefaultErrorDomain = "github.com/AndreiCocan/golang-aip/postgres/pgx"

	// ReasonNotFound is the [aipstatus.ErrorInfo] reason for [pgx.ErrNoRows].
	ReasonNotFound = "NOT_FOUND"
	// ReasonAlreadyExists is the [aipstatus.ErrorInfo] reason for unique violations (SQLSTATE 23505).
	ReasonAlreadyExists = "ALREADY_EXISTS"
	// ReasonForeignKeyViolation is the [aipstatus.ErrorInfo] reason for foreign key violations (SQLSTATE 23503).
	ReasonForeignKeyViolation = "FOREIGN_KEY_VIOLATION"
	// ReasonInvalidArgument is the [aipstatus.ErrorInfo] reason for data exception and integrity constraint errors (SQLSTATE classes 22 and 23).
	ReasonInvalidArgument = "INVALID_ARGUMENT"
	// ReasonExclusionConflict is the [aipstatus.ErrorInfo] reason for exclusion constraint violations (SQLSTATE 23P01).
	ReasonExclusionConflict = "EXCLUSION_CONFLICT"
	// ReasonSerializationFailure is the [aipstatus.ErrorInfo] reason for serialization failures (SQLSTATE 40001).
	ReasonSerializationFailure = "SERIALIZATION_FAILURE"
	// ReasonDeadlockDetected is the [aipstatus.ErrorInfo] reason for detected deadlocks (SQLSTATE 40P01).
	ReasonDeadlockDetected = "DEADLOCK_DETECTED"
	// ReasonLockNotAvailable is the [aipstatus.ErrorInfo] reason for lock contention failures (SQLSTATE 55P03).
	ReasonLockNotAvailable = "LOCK_NOT_AVAILABLE"
	// ReasonTxAborted is the [aipstatus.ErrorInfo] reason for aborted transaction errors.
	ReasonTxAborted = "TRANSACTION_ABORTED"
	// ReasonReadOnlyTx is the [aipstatus.ErrorInfo] reason for write attempts in a read-only transaction (SQLSTATE 25006).
	ReasonReadOnlyTx = "READ_ONLY_TRANSACTION"
	// ReasonTxClosed is the [aipstatus.ErrorInfo] reason for [pgx.ErrTxClosed].
	ReasonTxClosed = "TRANSACTION_CLOSED"
	// ReasonQueryCancelled is the [aipstatus.ErrorInfo] reason for cancelled contexts or query cancellation (SQLSTATE 57014).
	ReasonQueryCancelled = "QUERY_CANCELLED"
	// ReasonDeadlineExceeded is the [aipstatus.ErrorInfo] reason for context deadlines and driver timeouts.
	ReasonDeadlineExceeded = "DEADLINE_EXCEEDED"
	// ReasonUnavailable is the [aipstatus.ErrorInfo] reason for transient connection, resource, or operator intervention errors.
	ReasonUnavailable = "UNAVAILABLE"
	// ReasonPermissionDenied is the [aipstatus.ErrorInfo] reason for insufficient privilege errors (SQLSTATE 42501).
	ReasonPermissionDenied = "PERMISSION_DENIED"
	// ReasonInternal is the [aipstatus.ErrorInfo] reason for unmapped database errors.
	ReasonInternal = "INTERNAL_ERROR"
)

var (
	// ErrInvalidOption reports that a configuration value, database handle,
	// context, callback, or batch argument is nil or invalid.
	ErrInvalidOption = errors.New("aippgx: invalid option")
	// ErrInvalidColumn reports that a schema field path, expression column, or
	// COPY row width is invalid.
	ErrInvalidColumn = errors.New("aippgx: invalid column")

	defaultErrorMapper = &ErrorMapper{}
)

// ErrorMapperConfig configures an [ErrorMapper].
//
// The zero value uses [DefaultErrorDomain], maps foreign key violations
// (SQLSTATE 23503) to [aipstatus.CodeFailedPrecondition], omits
// [aipstatus.RetryInfo], and applies default SQLSTATE classification.
type ErrorMapperConfig struct {
	// Domain overrides the [aipstatus.ErrorInfo] domain attached to mapped
	// errors. A non-nil zero-value [*aipstatus.Domain] fails validation with
	// [ErrInvalidOption].
	Domain *aipstatus.Domain
	// Constraints maps exact PostgreSQL constraint names to structured errors.
	// The map is cloned during construction. Empty keys, nil values, and
	// uninitialized errors fail validation with [ErrInvalidOption].
	Constraints map[string]*aipstatus.Error
	// ConstraintMappers holds callbacks inspected in order for [*pgconn.PgError]
	// values not matched by Constraints. Returning an initialized [*aipstatus.Error]
	// overrides default SQLSTATE classification; if the returned error has no
	// cause, the original driver error is attached automatically. The slice is
	// cloned during construction, and nil elements fail validation with
	// [ErrInvalidOption].
	ConstraintMappers []func(*pgconn.PgError) *aipstatus.Error
	// ForeignKeyCode overrides the canonical status code for foreign key
	// violations (SQLSTATE 23503). Zero defaults to
	// [aipstatus.CodeFailedPrecondition]; any other non-error code fails
	// validation with [ErrInvalidOption].
	ForeignKeyCode aipstatus.Code
	// RetryDelay attaches an [aipstatus.RetryInfo] detail with this delay to
	// retryable errors. Zero omits [aipstatus.RetryInfo]; negative values fail
	// validation with [ErrInvalidOption].
	RetryDelay time.Duration
}

// ErrorMapper translates PostgreSQL and pgx driver errors into schema-safe
// structured [*aipstatus.Error] values without exposing table, column,
// constraint, or SQL details in client-facing messages or metadata.
//
// ErrorMapper is immutable after construction and safe for concurrent use. A
// nil or zero-value [*ErrorMapper] uses [DefaultErrorDomain] and default
// SQLSTATE mappings.
type ErrorMapper struct {
	domain            string
	fkCode            aipstatus.Code
	retryDelay        time.Duration
	constraints       map[string]*aipstatus.Error
	constraintMappers []func(*pgconn.PgError) *aipstatus.Error
}

// NewErrorMapper validates cfg and constructs an immutable [*ErrorMapper].
// Invalid configuration returns an error wrapping [ErrInvalidOption].
func NewErrorMapper(cfg ErrorMapperConfig) (*ErrorMapper, error) {
	m := &ErrorMapper{}
	if cfg.Domain != nil {
		if cfg.Domain.String() == "" {
			return nil, fmt.Errorf("%w: error domain must not be empty", ErrInvalidOption)
		}
		m.domain = cfg.Domain.String()
	}
	if len(cfg.Constraints) > 0 {
		for constraint, statusErr := range cfg.Constraints {
			if constraint == "" {
				return nil, fmt.Errorf("%w: constraint name must not be empty", ErrInvalidOption)
			}
			if statusErr == nil || !statusErr.Code().IsError() {
				return nil, fmt.Errorf("%w: constraint status error must be an initialized error", ErrInvalidOption)
			}
		}
		m.constraints = maps.Clone(cfg.Constraints)
	}
	if len(cfg.ConstraintMappers) > 0 {
		for _, fn := range cfg.ConstraintMappers {
			if fn == nil {
				return nil, fmt.Errorf("%w: constraint mapper function must not be nil", ErrInvalidOption)
			}
		}
		m.constraintMappers = slices.Clone(cfg.ConstraintMappers)
	}
	if cfg.ForeignKeyCode != 0 {
		if !cfg.ForeignKeyCode.IsError() {
			return nil, fmt.Errorf("%w: foreign key status code %s must be an error code", ErrInvalidOption, cfg.ForeignKeyCode)
		}
		m.fkCode = cfg.ForeignKeyCode
	}
	if cfg.RetryDelay < 0 {
		return nil, fmt.Errorf("%w: retry delay must not be negative", ErrInvalidOption)
	}
	m.retryDelay = cfg.RetryDelay
	return m, nil
}

// MustNewErrorMapper calls [NewErrorMapper] and panics if cfg is invalid.
func MustNewErrorMapper(cfg ErrorMapperConfig) *ErrorMapper {
	m, err := NewErrorMapper(cfg)
	if err != nil {
		panic(err)
	}
	return m
}

// MapError translates err using the default [ErrorMapper] configuration.
func MapError(err error) error {
	return defaultErrorMapper.Map(err)
}

// Map translates err into a schema-safe [*aipstatus.Error] while preserving
// the original error as its unwrap cause. Nil errors return nil, and errors
// already containing an initialized [*aipstatus.Error] are returned unchanged.
func (m *ErrorMapper) Map(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := aipstatus.FromError(err); ok {
		return err
	}
	if m == nil {
		m = defaultErrorMapper
	}

	if errors.Is(err, pgx.ErrNoRows) {
		return m.buildStatus(aipstatus.CodeNotFound, ReasonNotFound, "Requested resource was not found.", err, false)
	}
	if errors.Is(err, pgx.ErrTxClosed) {
		return m.buildStatus(aipstatus.CodeFailedPrecondition, ReasonTxClosed, "Database transaction is closed.", err, false)
	}
	if errors.Is(err, pgx.ErrTxCommitRollback) {
		return m.buildStatus(aipstatus.CodeAborted, ReasonTxAborted, "Database transaction was rolled back.", err, false)
	}

	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		return m.mapPgError(pgErr, err)
	}

	if errors.Is(err, context.DeadlineExceeded) {
		return m.buildStatus(aipstatus.CodeDeadlineExceeded, ReasonDeadlineExceeded, "Database operation timed out.", err, true)
	}
	if errors.Is(err, context.Canceled) {
		return m.buildStatus(aipstatus.CodeCancelled, ReasonQueryCancelled, "Database operation was cancelled.", err, false)
	}
	if isTimeoutError(err) {
		return m.buildStatus(aipstatus.CodeDeadlineExceeded, ReasonDeadlineExceeded, "Database operation timed out.", err, true)
	}
	if errors.Is(err, pgconn.ErrConnClosed) || pgconn.SafeToRetry(err) {
		return m.buildStatus(aipstatus.CodeUnavailable, ReasonUnavailable, "Database service is temporarily unavailable.", err, true)
	}
	if _, ok := errors.AsType[*pgconn.ConnectError](err); ok {
		return m.buildStatus(aipstatus.CodeUnavailable, ReasonUnavailable, "Database service is temporarily unavailable.", err, true)
	}

	return m.buildStatus(aipstatus.CodeInternal, ReasonInternal, "Database operation failed.", err, false)
}

func (m *ErrorMapper) mapPgError(pgErr *pgconn.PgError, original error) error {
	if pgErr.ConstraintName != "" && len(m.constraints) > 0 {
		if statusErr, ok := m.constraints[pgErr.ConstraintName]; ok {
			return attachCause(statusErr, original)
		}
	}
	for _, fn := range m.constraintMappers {
		if statusErr := fn(pgErr); statusErr != nil && statusErr.Code().IsError() {
			if statusErr.Unwrap() == nil {
				return attachCause(statusErr, original)
			}
			return statusErr
		}
	}

	code, reason, msg, retryable := m.classifySQLState(pgErr.Code)
	return m.buildStatus(code, reason, msg, original, retryable)
}

func (m *ErrorMapper) classifySQLState(sqlState string) (aipstatus.Code, string, string, bool) {
	switch sqlState {
	case "23505":
		return aipstatus.CodeAlreadyExists, ReasonAlreadyExists, "Resource already exists.", false
	case "23503":
		return m.effectiveFKCode(), ReasonForeignKeyViolation, "Referenced resource constraint was violated.", false
	case "23P01":
		return aipstatus.CodeAborted, ReasonExclusionConflict, "Request conflicts with an existing resource.", false
	case "40001":
		return aipstatus.CodeAborted, ReasonSerializationFailure, "Transaction conflicted with a concurrent update; please retry.", true
	case "40P01":
		return aipstatus.CodeAborted, ReasonDeadlockDetected, "Transaction encountered a deadlock; please retry.", true
	case "55P03":
		return aipstatus.CodeUnavailable, ReasonLockNotAvailable, "Resource is temporarily locked; please retry.", true
	case "25P02":
		return aipstatus.CodeAborted, ReasonTxAborted, "Database transaction is in an aborted state.", false
	case "25006":
		return aipstatus.CodeFailedPrecondition, ReasonReadOnlyTx, "Database transaction is read-only.", false
	case "57014":
		return aipstatus.CodeCancelled, ReasonQueryCancelled, "Database query was cancelled.", false
	case "42501":
		return aipstatus.CodePermissionDenied, ReasonPermissionDenied, "Permission denied for database operation.", false
	}

	if len(sqlState) >= 2 {
		switch sqlState[:2] {
		case "23":
			return aipstatus.CodeInvalidArgument, ReasonInvalidArgument, "Request violates a data integrity constraint.", false
		case "22":
			return aipstatus.CodeInvalidArgument, ReasonInvalidArgument, "Request contains an invalid value.", false
		case "40":
			return aipstatus.CodeAborted, ReasonTxAborted, "Transaction was aborted.", true
		case "08", "53", "57":
			return aipstatus.CodeUnavailable, ReasonUnavailable, "Database service is temporarily unavailable.", true
		}
	}

	return aipstatus.CodeInternal, ReasonInternal, "Database operation failed.", false
}

func (m *ErrorMapper) effectiveDomain() string {
	if m != nil && m.domain != "" {
		return m.domain
	}
	return DefaultErrorDomain
}

func (m *ErrorMapper) effectiveFKCode() aipstatus.Code {
	if m != nil && m.fkCode.IsError() {
		return m.fkCode
	}
	return aipstatus.CodeFailedPrecondition
}

func (m *ErrorMapper) buildStatus(code aipstatus.Code, reason, msg string, cause error, retryable bool) *aipstatus.Error {
	info := aipstatus.ErrorInfo{
		Reason: reason,
		Domain: m.effectiveDomain(),
	}
	if retryable && m.retryDelay > 0 {
		return aipstatus.MustNew(
			code,
			msg,
			info,
			aipstatus.Options{
				Cause:   cause,
				Details: []aipstatus.Detail{aipstatus.RetryInfo{RetryDelay: m.retryDelay}},
			},
		)
	}
	return aipstatus.MustNew(
		code,
		msg,
		info,
		aipstatus.Options{Cause: cause},
	)
}

func attachCause(statusErr *aipstatus.Error, cause error) *aipstatus.Error {
	var extras []aipstatus.Detail
	for d := range statusErr.Details() {
		if _, isInfo := d.(aipstatus.ErrorInfo); isInfo {
			continue
		}
		extras = append(extras, d)
	}

	combined := cause
	if existing := statusErr.Unwrap(); existing != nil {
		combined = errors.Join(existing, cause)
	}

	return aipstatus.MustNew(
		statusErr.Code(),
		statusErr.Message(),
		statusErr.ErrorInfo(),
		aipstatus.Options{
			Details:                            extras,
			Cause:                              combined,
			AllowEmptyMessage:                  true,
			SkipFieldViolationReasonValidation: true,
		},
	)
}

func isTimeoutError(err error) bool {
	if pgconn.Timeout(err) {
		return true
	}
	te, ok := errors.AsType[interface {
		error
		Timeout() bool
	}](err)
	return ok && te.Timeout()
}
