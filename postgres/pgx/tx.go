package aippgx

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/AndreiCocan/golang-aip/idempotency"
)

// TxBeginner starts a PostgreSQL transaction using default transaction options.
// It is satisfied by [*pgxpool.Pool], [*pgx.Conn], and [pgx.Tx].
type TxBeginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// TxOptionsBeginner starts a PostgreSQL transaction with explicit
// [pgx.TxOptions]. It is satisfied by [*pgxpool.Pool] and [*pgx.Conn].
type TxOptionsBeginner interface {
	BeginTx(ctx context.Context, txOptions pgx.TxOptions) (pgx.Tx, error)
}

// TxConfig configures a [RunTx] call.
//
// The zero value begins a transaction with [TxBeginner.Begin] and reads
// validate-only mode from [idempotency.IsValidateOnly].
type TxConfig struct {
	// TxOptions specifies explicit PostgreSQL transaction options. When
	// non-zero, db must implement [TxOptionsBeginner] or [RunTx] fails with
	// [ErrInvalidOption].
	TxOptions pgx.TxOptions
	// ValidateOnly overrides [idempotency.IsValidateOnly] when non-nil.
	ValidateOnly *bool
}

// RunTx executes fn inside a PostgreSQL transaction and either commits or rolls
// back based on validate-only mode (from [idempotency.IsValidateOnly] or
// [TxConfig.ValidateOnly]).
//
// In validate-only mode, RunTx always rolls back using [context.WithoutCancel].
// If fn succeeds or returns an error matching [idempotency.ErrDryRunRollback],
// any rollback error is returned rather than ignored, and a clean rollback
// returns (res, nil). If fn returns any other error, RunTx rolls back and
// returns that error. If fn panics in either mode, RunTx rolls back via
// [context.WithoutCancel] and re-panics.
//
// Passing a nil ctx, db, or fn, supplying more than one [TxConfig], or
// requesting non-zero [TxConfig.TxOptions] against a db that does not implement
// [TxOptionsBeginner] returns an error wrapping [ErrInvalidOption].
func RunTx[T any](
	ctx context.Context,
	db TxBeginner,
	fn func(ctx context.Context, tx pgx.Tx) (T, error),
	cfg ...TxConfig,
) (T, error) {
	var zero T
	if ctx == nil {
		return zero, fmt.Errorf("%w: context must not be nil", ErrInvalidOption)
	}
	if db == nil {
		return zero, fmt.Errorf("%w: transaction beginner must not be nil", ErrInvalidOption)
	}
	if fn == nil {
		return zero, fmt.Errorf("%w: transaction function must not be nil", ErrInvalidOption)
	}
	if len(cfg) > 1 {
		return zero, fmt.Errorf("%w: at most one TxConfig may be provided", ErrInvalidOption)
	}

	var txCfg TxConfig
	if len(cfg) == 1 {
		txCfg = cfg[0]
	}

	var (
		tx  pgx.Tx
		err error
	)
	if txCfg.TxOptions != (pgx.TxOptions{}) {
		optBeginner, ok := db.(TxOptionsBeginner)
		if !ok {
			return zero, fmt.Errorf("%w: database does not support custom transaction options", ErrInvalidOption)
		}
		tx, err = optBeginner.BeginTx(ctx, txCfg.TxOptions)
	} else {
		tx, err = db.Begin(ctx)
	}
	if err != nil {
		return zero, err
	}

	validateOnly := idempotency.IsValidateOnly(ctx)
	if txCfg.ValidateOnly != nil {
		validateOnly = *txCfg.ValidateOnly
	}

	finalized := false
	defer func() {
		if !finalized {
			_ = tx.Rollback(context.WithoutCancel(ctx))
		}
	}()

	res, fnErr := fn(ctx, tx)
	if validateOnly {
		finalized = true
		rbErr := tx.Rollback(context.WithoutCancel(ctx))
		if fnErr != nil && !errors.Is(fnErr, idempotency.ErrDryRunRollback) {
			return zero, fnErr
		}
		if rbErr != nil {
			return zero, rbErr
		}
		return res, nil
	}

	if fnErr != nil {
		finalized = true
		_ = tx.Rollback(context.WithoutCancel(ctx))
		return zero, fnErr
	}

	finalized = true
	if commitErr := tx.Commit(ctx); commitErr != nil {
		return zero, commitErr
	}
	return res, nil
}
