package aippgx

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/AndreiCocan/golang-aip/idempotency"
)

type fakeTx struct {
	pgx.Tx
	commitCalls        int
	rollbackCalls      int
	commitErr          error
	rollbackErr        error
	lastCommitCtxErr   error
	lastRollbackCtxErr error
}

func (f *fakeTx) Commit(ctx context.Context) error {
	f.commitCalls++
	f.lastCommitCtxErr = ctx.Err()
	return f.commitErr
}

func (f *fakeTx) Rollback(ctx context.Context) error {
	f.rollbackCalls++
	f.lastRollbackCtxErr = ctx.Err()
	return f.rollbackErr
}

type fakeSimpleBeginner struct {
	tx       *fakeTx
	beginErr error
	calls    int
}

func (f *fakeSimpleBeginner) Begin(_ context.Context) (pgx.Tx, error) {
	f.calls++
	if f.beginErr != nil {
		return nil, f.beginErr
	}
	return f.tx, nil
}

type fakeOptionsBeginner struct {
	fakeSimpleBeginner
	beginTxCalls int
	gotTxOpts    pgx.TxOptions
}

func (f *fakeOptionsBeginner) BeginTx(_ context.Context, txOptions pgx.TxOptions) (pgx.Tx, error) {
	f.beginTxCalls++
	f.gotTxOpts = txOptions
	if f.beginErr != nil {
		return nil, f.beginErr
	}
	return f.tx, nil
}

func TestRunTxValidation(t *testing.T) {
	ctx := t.Context()
	db := &fakeSimpleBeginner{tx: &fakeTx{}}

	var nilCtx context.Context
	if _, err := RunTx(nilCtx, db, func(context.Context, pgx.Tx) (int, error) { return 1, nil }); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("nil ctx err = %v, want ErrInvalidOption", err)
	}
	if _, err := RunTx(ctx, nil, func(context.Context, pgx.Tx) (int, error) { return 1, nil }); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("nil db err = %v, want ErrInvalidOption", err)
	}
	if _, err := RunTx[int](ctx, db, nil); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("nil fn err = %v, want ErrInvalidOption", err)
	}
	if _, err := RunTx(ctx, db, func(context.Context, pgx.Tx) (int, error) { return 1, nil }, TxConfig{}, TxConfig{}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("multiple configs err = %v, want ErrInvalidOption", err)
	}
	if _, err := RunTx(
		ctx,
		db,
		func(context.Context, pgx.Tx) (int, error) { return 1, nil },
		TxConfig{TxOptions: pgx.TxOptions{IsoLevel: pgx.Serializable}},
	); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("TxOptions on non-TxOptionsBeginner err = %v, want ErrInvalidOption", err)
	}

	beginErr := errors.New("pool exhausted")
	db.beginErr = beginErr
	if _, err := RunTx(ctx, db, func(context.Context, pgx.Tx) (int, error) { return 1, nil }); !errors.Is(err, beginErr) {
		t.Errorf("Begin error = %v, want %v", err, beginErr)
	}
}

func TestRunTxNormalMode(t *testing.T) {
	t.Run("zero_config_calls_begin", func(t *testing.T) {
		tx := &fakeTx{}
		db := &fakeOptionsBeginner{fakeSimpleBeginner: fakeSimpleBeginner{tx: tx}}

		got, err := RunTx(t.Context(), db, func(_ context.Context, _ pgx.Tx) (string, error) {
			return "ok", nil
		}, TxConfig{})
		if err != nil || got != "ok" {
			t.Fatalf("RunTx(zero cfg) = (%q, %v), want (ok, nil)", got, err)
		}
		if db.calls != 1 || db.beginTxCalls != 0 {
			t.Errorf("Begin calls=%d BeginTx calls=%d, want 1 and 0", db.calls, db.beginTxCalls)
		}
	})

	t.Run("commit_success_with_tx_options", func(t *testing.T) {
		tx := &fakeTx{}
		db := &fakeOptionsBeginner{fakeSimpleBeginner: fakeSimpleBeginner{tx: tx}}
		txOpts := pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadWrite}

		got, err := RunTx(
			t.Context(),
			db,
			func(_ context.Context, gotTx pgx.Tx) (string, error) {
				if gotTx != tx {
					t.Errorf("received unexpected tx instance")
				}
				return "created", nil
			},
			TxConfig{TxOptions: txOpts},
		)
		if err != nil || got != "created" {
			t.Fatalf("RunTx() = (%q, %v), want (created, nil)", got, err)
		}
		if db.beginTxCalls != 1 || db.gotTxOpts != txOpts {
			t.Errorf("BeginTx calls=%d opts=%+v, want 1 and %+v", db.beginTxCalls, db.gotTxOpts, txOpts)
		}
		if tx.commitCalls != 1 || tx.rollbackCalls != 0 {
			t.Errorf("commit=%d rollback=%d, want 1 and 0", tx.commitCalls, tx.rollbackCalls)
		}
	})

	t.Run("commit_error", func(t *testing.T) {
		commitErr := errors.New("serialization failure")
		tx := &fakeTx{commitErr: commitErr}
		db := &fakeSimpleBeginner{tx: tx}

		got, err := RunTx(t.Context(), db, func(context.Context, pgx.Tx) (string, error) {
			return "created", nil
		})
		if !errors.Is(err, commitErr) || got != "" {
			t.Fatalf("RunTx() = (%q, %v), want (empty, %v)", got, err, commitErr)
		}
		if tx.commitCalls != 1 || tx.rollbackCalls != 0 {
			t.Errorf("commit=%d rollback=%d, want 1 and 0", tx.commitCalls, tx.rollbackCalls)
		}
	})

	t.Run("fn_error_rolls_back_without_cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		tx := &fakeTx{}
		db := &fakeSimpleBeginner{tx: tx}
		fnErr := errors.New("constraint failed")

		got, err := RunTx(ctx, db, func(context.Context, pgx.Tx) (string, error) {
			cancel()
			return "ignored", fnErr
		})
		if !errors.Is(err, fnErr) || got != "" {
			t.Fatalf("RunTx() = (%q, %v), want (empty, %v)", got, err, fnErr)
		}
		if tx.commitCalls != 0 || tx.rollbackCalls != 1 {
			t.Errorf("commit=%d rollback=%d, want 0 and 1", tx.commitCalls, tx.rollbackCalls)
		}
		if tx.lastRollbackCtxErr != nil {
			t.Errorf("rollback context was cancelled: %v", tx.lastRollbackCtxErr)
		}
	})

	t.Run("dry_run_sentinel_in_normal_mode_is_error", func(t *testing.T) {
		tx := &fakeTx{}
		db := &fakeSimpleBeginner{tx: tx}

		_, err := RunTx(t.Context(), db, func(context.Context, pgx.Tx) (string, error) {
			return "preview", idempotency.ErrDryRunRollback
		})
		if !errors.Is(err, idempotency.ErrDryRunRollback) {
			t.Fatalf("normal mode ErrDryRunRollback err = %v, want ErrDryRunRollback", err)
		}
		if tx.commitCalls != 0 || tx.rollbackCalls != 1 {
			t.Errorf("commit=%d rollback=%d, want 0 and 1", tx.commitCalls, tx.rollbackCalls)
		}
	})

	t.Run("panic_rolls_back_and_repanics", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		tx := &fakeTx{}
		db := &fakeSimpleBeginner{tx: tx}

		assertPanics(t, func() {
			_, _ = RunTx(ctx, db, func(context.Context, pgx.Tx) (string, error) {
				cancel()
				panic("boom")
			})
		})
		if tx.commitCalls != 0 || tx.rollbackCalls != 1 {
			t.Errorf("commit=%d rollback=%d, want 0 and 1", tx.commitCalls, tx.rollbackCalls)
		}
		if tx.lastRollbackCtxErr != nil {
			t.Errorf("panic rollback context was cancelled: %v", tx.lastRollbackCtxErr)
		}
	})
}

func TestRunTxValidateOnlyMode(t *testing.T) {
	t.Run("ctx_validate_only_success", func(t *testing.T) {
		ctx, cancel := context.WithCancel(idempotency.WithValidateOnly(t.Context(), true))
		tx := &fakeTx{}
		db := &fakeSimpleBeginner{tx: tx}

		got, err := RunTx(ctx, db, func(context.Context, pgx.Tx) (string, error) {
			cancel()
			return "preview", nil
		})
		if err != nil || got != "preview" {
			t.Fatalf("RunTx() = (%q, %v), want (preview, nil)", got, err)
		}
		if tx.commitCalls != 0 || tx.rollbackCalls != 1 {
			t.Errorf("commit=%d rollback=%d, want 0 and 1", tx.commitCalls, tx.rollbackCalls)
		}
		if tx.lastRollbackCtxErr != nil {
			t.Errorf("validate-only rollback context was cancelled: %v", tx.lastRollbackCtxErr)
		}
	})

	t.Run("dry_run_rollback_sentinel_treated_as_success", func(t *testing.T) {
		tx := &fakeTx{}
		db := &fakeSimpleBeginner{tx: tx}

		got, err := RunTx(
			t.Context(),
			db,
			func(context.Context, pgx.Tx) (string, error) {
				return "preview", fmt.Errorf("rollback: %w", idempotency.ErrDryRunRollback)
			},
			TxConfig{ValidateOnly: new(true)},
		)
		if err != nil || got != "preview" {
			t.Fatalf("RunTx(ErrDryRunRollback) = (%q, %v), want (preview, nil)", got, err)
		}
		if tx.commitCalls != 0 || tx.rollbackCalls != 1 {
			t.Errorf("commit=%d rollback=%d, want 0 and 1", tx.commitCalls, tx.rollbackCalls)
		}
	})

	t.Run("rollback_error_never_swallowed_on_success", func(t *testing.T) {
		rbErr := errors.New("rollback broken")
		tx := &fakeTx{rollbackErr: rbErr}
		db := &fakeSimpleBeginner{tx: tx}

		got, err := RunTx(
			idempotency.WithValidateOnly(t.Context(), true),
			db,
			func(context.Context, pgx.Tx) (string, error) {
				return "preview", nil
			},
		)
		if !errors.Is(err, rbErr) || got != "" {
			t.Fatalf("RunTx() = (%q, %v), want (empty, %v)", got, err, rbErr)
		}
	})

	t.Run("fn_error_takes_precedence_over_rollback_error", func(t *testing.T) {
		fnErr := errors.New("validation failed")
		rbErr := errors.New("rollback failed")
		tx := &fakeTx{rollbackErr: rbErr}
		db := &fakeSimpleBeginner{tx: tx}

		got, err := RunTx(
			idempotency.WithValidateOnly(t.Context(), true),
			db,
			func(context.Context, pgx.Tx) (string, error) {
				return "preview", fnErr
			},
		)
		if !errors.Is(err, fnErr) || got != "" {
			t.Fatalf("RunTx() = (%q, %v), want (empty, %v)", got, err, fnErr)
		}
		if tx.rollbackCalls != 1 {
			t.Errorf("rollbackCalls = %d, want 1", tx.rollbackCalls)
		}
	})

	t.Run("config_false_overrides_context_true", func(t *testing.T) {
		tx := &fakeTx{}
		db := &fakeSimpleBeginner{tx: tx}

		got, err := RunTx(
			idempotency.WithValidateOnly(t.Context(), true),
			db,
			func(context.Context, pgx.Tx) (string, error) {
				return "committed", nil
			},
			TxConfig{ValidateOnly: new(false)},
		)
		if err != nil || got != "committed" {
			t.Fatalf("RunTx(override false) = (%q, %v), want (committed, nil)", got, err)
		}
		if tx.commitCalls != 1 || tx.rollbackCalls != 0 {
			t.Errorf("commit=%d rollback=%d, want 1 and 0", tx.commitCalls, tx.rollbackCalls)
		}
	})

	t.Run("validate_only_panic_rolls_back_and_repanics", func(t *testing.T) {
		tx := &fakeTx{}
		db := &fakeSimpleBeginner{tx: tx}

		assertPanics(t, func() {
			_, _ = RunTx(
				idempotency.WithValidateOnly(t.Context(), true),
				db,
				func(context.Context, pgx.Tx) (string, error) {
					panic("validate panic")
				},
			)
		})
		if tx.commitCalls != 0 || tx.rollbackCalls != 1 {
			t.Errorf("commit=%d rollback=%d, want 0 and 1", tx.commitCalls, tx.rollbackCalls)
		}
	})
}

func BenchmarkRunTx(b *testing.B) {
	ctx := b.Context()
	tx := &fakeTx{}
	db := &fakeSimpleBeginner{tx: tx}
	fn := func(context.Context, pgx.Tx) (int, error) { return 42, nil }
	b.ReportAllocs()
	var sink int
	for b.Loop() {
		v, err := RunTx(ctx, db, fn)
		if err != nil {
			b.Fatal(err)
		}
		sink = v
	}
	_ = sink
}
