package aippgx

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/idempotency"
	"github.com/AndreiCocan/golang-aip/idempotency/idempotencytest"
	"github.com/AndreiCocan/golang-aip/postgres"
)

type fakeScanRow struct {
	vals []any
	err  error
}

func (r fakeScanRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	if len(dest) != len(r.vals) {
		return fmt.Errorf("scan column count mismatch: got %d destinations for %d values", len(dest), len(r.vals))
	}
	for i := range dest {
		if err := assignScanValue(dest[i], r.vals[i]); err != nil {
			return fmt.Errorf("column %d: %w", i, err)
		}
	}
	return nil
}

func assignScanValue(dst, src any) error {
	switch d := dst.(type) {
	case *int16:
		v, ok := src.(int16)
		if !ok {
			return fmt.Errorf("expected int16, got %T", src)
		}
		*d = v
	case *string:
		v, ok := src.(string)
		if !ok {
			return fmt.Errorf("expected string, got %T", src)
		}
		*d = v
	case **string:
		if src == nil {
			*d = nil
			return nil
		}
		v, ok := src.(*string)
		if !ok {
			return fmt.Errorf("expected *string, got %T", src)
		}
		if v == nil {
			*d = nil
			return nil
		}
		*d = new(*v)
	case *[]byte:
		if src == nil {
			*d = nil
			return nil
		}
		v, ok := src.([]byte)
		if !ok {
			return fmt.Errorf("expected []byte, got %T", src)
		}
		*d = slices.Clone(v)
	case *bool:
		v, ok := src.(bool)
		if !ok {
			return fmt.Errorf("expected bool, got %T", src)
		}
		*d = v
	case *time.Time:
		v, ok := src.(time.Time)
		if !ok {
			return fmt.Errorf("expected time.Time, got %T", src)
		}
		*d = v
	case **time.Time:
		if src == nil {
			*d = nil
			return nil
		}
		v, ok := src.(*time.Time)
		if !ok {
			return fmt.Errorf("expected *time.Time, got %T", src)
		}
		if v == nil {
			*d = nil
			return nil
		}
		*d = new(*v)
	default:
		return fmt.Errorf("unsupported scan destination %T", dst)
	}
	return nil
}

type fakeIdemKey struct {
	scope     string
	requestID string
}

type fakeIdemRow struct {
	state          int16
	leaseToken     string
	fingerprint    []byte
	response       []byte
	errorJSON      []byte
	createdAt      time.Time
	expiresAt      *time.Time
	leaseExpiresAt *time.Time
}

func (r fakeIdemRow) scanValues() []any {
	return []any{
		r.state,
		slices.Clone(r.fingerprint),
		slices.Clone(r.response),
		slices.Clone(r.errorJSON),
		r.createdAt,
		cloneTimePtr(r.expiresAt),
		cloneTimePtr(r.leaseExpiresAt),
	}
}

func cloneTimePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	return new(*t)
}

type fakeIdempotencyDB struct {
	mu                sync.Mutex
	tableSQL          string
	rows              map[fakeIdemKey]fakeIdemRow
	failErr           error
	dropOnNextSelect  int
	blockUpsertAlways bool
	corruptNextRow    *fakeIdemRow
}

func newFakeIdempotencyDB(tableSQL string) *fakeIdempotencyDB {
	return &fakeIdempotencyDB{
		tableSQL: tableSQL,
		rows:     make(map[fakeIdemKey]fakeIdemRow),
	}
}

func (db *fakeIdempotencyDB) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	db.mu.Lock()
	defer db.mu.Unlock()

	if db.failErr != nil {
		return pgconn.CommandTag{}, db.failErr
	}
	if !strings.Contains(sql, db.tableSQL) {
		return pgconn.CommandTag{}, fmt.Errorf("unexpected table in SQL: %s", sql)
	}

	switch {
	case strings.HasPrefix(sql, "UPDATE "):
		state := args[0].(int16)
		resp, _ := args[1].([]byte)
		errJSON, _ := args[2].([]byte)
		exp, _ := args[3].(*time.Time)
		key := fakeIdemKey{scope: args[4].(string), requestID: args[5].(string)}
		token := args[6].(string)

		existing, ok := db.rows[key]
		if !ok || existing.state != 1 || existing.leaseToken != token {
			return pgconn.NewCommandTag("UPDATE 0"), nil
		}
		existing.state = state
		existing.leaseToken = ""
		existing.response = slices.Clone(resp)
		existing.errorJSON = slices.Clone(errJSON)
		existing.expiresAt = cloneTimePtr(exp)
		existing.leaseExpiresAt = nil
		db.rows[key] = existing
		return pgconn.NewCommandTag("UPDATE 1"), nil

	case strings.HasPrefix(sql, "DELETE FROM ") && strings.Contains(sql, `"lease_token" = $3`):
		key := fakeIdemKey{scope: args[0].(string), requestID: args[1].(string)}
		token := args[2].(string)
		if existing, ok := db.rows[key]; ok && existing.state == 1 && existing.leaseToken == token {
			delete(db.rows, key)
			return pgconn.NewCommandTag("DELETE 1"), nil
		}
		return pgconn.NewCommandTag("DELETE 0"), nil

	case strings.HasPrefix(sql, "DELETE FROM ") && strings.Contains(sql, `"expires_at" <= $1`):
		cutoff := args[0].(time.Time)
		var removed int64
		for k, row := range db.rows {
			if isFakeIdemExpired(row, cutoff) {
				delete(db.rows, k)
				removed++
			}
		}
		return pgconn.NewCommandTag(fmt.Sprintf("DELETE %d", removed)), nil

	default:
		return pgconn.CommandTag{}, fmt.Errorf("unsupported Exec SQL: %s", sql)
	}
}

func (db *fakeIdempotencyDB) Query(_ context.Context, sql string, _ ...any) (pgx.Rows, error) {
	return nil, fmt.Errorf("unexpected Query call: %s", sql)
}

func (db *fakeIdempotencyDB) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	db.mu.Lock()
	defer db.mu.Unlock()

	if db.failErr != nil {
		return fakeScanRow{err: db.failErr}
	}
	if !strings.Contains(sql, db.tableSQL) {
		return fakeScanRow{err: fmt.Errorf("unexpected table in SQL: %s", sql)}
	}
	if db.corruptNextRow != nil {
		row := *db.corruptNextRow
		db.corruptNextRow = nil
		return fakeScanRow{vals: row.scanValues()}
	}

	switch {
	case strings.HasPrefix(sql, "INSERT INTO "):
		if db.blockUpsertAlways {
			return fakeScanRow{err: pgx.ErrNoRows}
		}
		key := fakeIdemKey{scope: args[0].(string), requestID: args[1].(string)}
		token := args[2].(string)
		fp, _ := args[3].([]byte)
		now := args[4].(time.Time)
		leaseExp, _ := args[5].(*time.Time)

		if existing, ok := db.rows[key]; ok && !isFakeIdemExpired(existing, now) {
			return fakeScanRow{err: pgx.ErrNoRows}
		}
		row := fakeIdemRow{
			state:          1,
			leaseToken:     token,
			fingerprint:    slices.Clone(fp),
			createdAt:      now,
			leaseExpiresAt: cloneTimePtr(leaseExp),
		}
		db.rows[key] = row
		return fakeScanRow{vals: row.scanValues()}

	case strings.HasPrefix(sql, "SELECT "):
		if db.dropOnNextSelect > 0 {
			db.dropOnNextSelect--
			key := fakeIdemKey{scope: args[0].(string), requestID: args[1].(string)}
			delete(db.rows, key)
			return fakeScanRow{err: pgx.ErrNoRows}
		}
		key := fakeIdemKey{scope: args[0].(string), requestID: args[1].(string)}
		row, ok := db.rows[key]
		if !ok {
			return fakeScanRow{err: pgx.ErrNoRows}
		}
		return fakeScanRow{vals: row.scanValues()}

	default:
		return fakeScanRow{err: fmt.Errorf("unsupported QueryRow SQL: %s", sql)}
	}
}

func isFakeIdemExpired(row fakeIdemRow, cutoff time.Time) bool {
	if row.state == 1 {
		return row.leaseExpiresAt != nil && !cutoff.Before(*row.leaseExpiresAt)
	}
	return (row.state == 2 || row.state == 3) && row.expiresAt != nil && !cutoff.Before(*row.expiresAt)
}

func TestIdempotencyStoreConformance(t *testing.T) {
	idempotencytest.RunStoreConformance(t, func(t *testing.T) idempotency.Store {
		t.Helper()
		db := newFakeIdempotencyDB(postgres.MustNewTableRef("", DefaultIdempotencyTable, "").SQL())
		return MustNewIdempotencyStore(db)
	})
}

func TestIdempotencyStoreOptionsAndGuards(t *testing.T) {
	if _, err := NewIdempotencyStore(nil); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("NewIdempotencyStore(nil) err = %v, want ErrInvalidOption", err)
	}
	assertPanics(t, func() {
		MustNewIdempotencyStore(nil)
	})

	customTable := postgres.MustNewTableRef("app", "custom_idem", "")
	db := newFakeIdempotencyDB(customTable.SQL())

	if _, err := NewIdempotencyStore(db, StoreConfig{Table: postgres.MustNewTableRef("app", "t", "a")}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("aliased table err = %v, want ErrInvalidOption", err)
	}
	if _, err := NewIdempotencyStore(db, StoreConfig{Domain: &aipstatus.Domain{}}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("empty domain err = %v, want ErrInvalidOption", err)
	}
	if _, err := NewIdempotencyStore(db, StoreConfig{}, StoreConfig{}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("multiple configs err = %v, want ErrInvalidOption", err)
	}

	store := MustNewIdempotencyStore(db, StoreConfig{
		Table:  customTable,
		Domain: aipstatus.MustNewDomain("example.com/idem"),
	})
	if store.Table() != customTable {
		t.Errorf("Table() = %+v, want %+v", store.Table(), customTable)
	}

	var nilStore *IdempotencyStore
	if !nilStore.Table().IsZero() {
		t.Errorf("nilStore.Table() = %+v, want zero", nilStore.Table())
	}

	ctx := context.Background()
	key := idempotency.RecordKey{Scope: "books.create", RequestID: idempotency.NewRequestID()}

	if _, err := nilStore.Claim(ctx, idempotency.ClaimRequest{Key: key}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("nilStore.Claim err = %v, want ErrInvalidOption", err)
	}
	if err := nilStore.Complete(ctx, key, "tok", idempotency.Outcome{}, time.Time{}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("nilStore.Complete err = %v, want ErrInvalidOption", err)
	}
	if err := nilStore.Release(ctx, key, "tok"); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("nilStore.Release err = %v, want ErrInvalidOption", err)
	}
	if _, err := nilStore.DeleteExpired(ctx, time.Time{}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("nilStore.DeleteExpired err = %v, want ErrInvalidOption", err)
	}

	var nilCtx context.Context
	if _, err := store.Claim(nilCtx, idempotency.ClaimRequest{Key: key}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("Claim(nil ctx) err = %v, want ErrInvalidOption", err)
	}
	if err := store.Complete(nilCtx, key, "tok", idempotency.Outcome{}, time.Time{}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("Complete(nil ctx) err = %v, want ErrInvalidOption", err)
	}
	if err := store.Release(nilCtx, key, "tok"); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("Release(nil ctx) err = %v, want ErrInvalidOption", err)
	}
	if _, err := store.DeleteExpired(nilCtx, time.Time{}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("DeleteExpired(nil ctx) err = %v, want ErrInvalidOption", err)
	}

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := store.Claim(canceledCtx, idempotency.ClaimRequest{Key: key}); !errors.Is(err, context.Canceled) {
		t.Errorf("Claim(canceled) err = %v, want context.Canceled", err)
	}
	if err := store.Complete(canceledCtx, key, "tok", idempotency.Outcome{}, time.Time{}); !errors.Is(err, context.Canceled) {
		t.Errorf("Complete(canceled) err = %v, want context.Canceled", err)
	}
	if err := store.Release(canceledCtx, key, "tok"); !errors.Is(err, context.Canceled) {
		t.Errorf("Release(canceled) err = %v, want context.Canceled", err)
	}
	if _, err := store.DeleteExpired(canceledCtx, time.Time{}); !errors.Is(err, context.Canceled) {
		t.Errorf("DeleteExpired(canceled) err = %v, want context.Canceled", err)
	}
}

func TestIdempotencyStoreDeleteExpiredRetryAndErrors(t *testing.T) {
	ctx := context.Background()
	base := time.Now().UTC().Truncate(time.Second)
	db := newFakeIdempotencyDB(postgres.MustNewTableRef("", DefaultIdempotencyTable, "").SQL())
	store := MustNewIdempotencyStore(db, StoreConfig{Domain: aipstatus.MustNewDomain("example.com/idem")})

	kExpiredDone := idempotency.RecordKey{Scope: "s", RequestID: idempotency.NewRequestID()}
	c1, err := store.Claim(ctx, idempotency.ClaimRequest{Key: kExpiredDone, Now: base, LeaseExpiresAt: base.Add(time.Minute)})
	if err != nil {
		t.Fatalf("Claim(1) err = %v", err)
	}
	if err := store.Complete(ctx, kExpiredDone, c1.Token, idempotency.Outcome{Response: []byte("ok")}, base.Add(5*time.Minute)); err != nil {
		t.Fatalf("Complete(1) err = %v", err)
	}

	kExpiredLease := idempotency.RecordKey{Scope: "s", RequestID: idempotency.NewRequestID()}
	if _, err := store.Claim(ctx, idempotency.ClaimRequest{Key: kExpiredLease, Now: base, LeaseExpiresAt: base.Add(5 * time.Minute)}); err != nil {
		t.Fatalf("Claim(2) err = %v", err)
	}

	kActive := idempotency.RecordKey{Scope: "s", RequestID: idempotency.NewRequestID()}
	c3, err := store.Claim(ctx, idempotency.ClaimRequest{Key: kActive, Now: base, LeaseExpiresAt: base.Add(time.Minute)})
	if err != nil {
		t.Fatalf("Claim(3) err = %v", err)
	}
	if err := store.Complete(ctx, kActive, c3.Token, idempotency.Outcome{Response: []byte("keep")}, base.Add(time.Hour)); err != nil {
		t.Fatalf("Complete(3) err = %v", err)
	}

	deleted, err := store.DeleteExpired(ctx, base.Add(5*time.Minute))
	if err != nil || deleted != 2 {
		t.Fatalf("DeleteExpired() = (%d, %v), want (2, nil)", deleted, err)
	}
	if deletedZero, err := store.DeleteExpired(ctx, time.Time{}); err != nil || deletedZero != 0 {
		t.Fatalf("DeleteExpired(zero) = (%d, %v), want (0, nil)", deletedZero, err)
	}

	kRace := idempotency.RecordKey{Scope: "s", RequestID: idempotency.NewRequestID()}
	if _, err := store.Claim(ctx, idempotency.ClaimRequest{Key: kRace, Now: base, LeaseExpiresAt: base.Add(time.Hour)}); err != nil {
		t.Fatalf("Claim(race seed) err = %v", err)
	}
	db.dropOnNextSelect = 1
	retried, err := store.Claim(ctx, idempotency.ClaimRequest{Key: kRace, Now: base.Add(time.Second), LeaseExpiresAt: base.Add(time.Hour)})
	if err != nil || !retried.Acquired {
		t.Fatalf("Claim(concurrent release retry) = (%+v, %v), want acquired", retried, err)
	}

	db.blockUpsertAlways = true
	db.dropOnNextSelect = maxIdempotencyClaimAttempts + 1
	_, err = store.Claim(ctx, idempotency.ClaimRequest{Key: kRace, Now: base})
	statusErr, ok := aipstatus.FromError(err)
	if !ok || statusErr.Code() != aipstatus.CodeAborted || statusErr.ErrorInfo().Domain != "example.com/idem" {
		t.Fatalf("exhausted retry err = %v, want ABORTED in example.com/idem", err)
	}
	db.blockUpsertAlways = false
	db.dropOnNextSelect = 0

	db.corruptNextRow = &fakeIdemRow{state: 99, createdAt: base}
	if _, err := store.Claim(ctx, idempotency.ClaimRequest{Key: kRace, Now: base}); aipstatus.CodeOf(err) != aipstatus.CodeInternal {
		t.Errorf("corrupt state err = %v, want INTERNAL", err)
	}
	db.corruptNextRow = &fakeIdemRow{state: 3, errorJSON: []byte("{invalid-json"), createdAt: base}
	if _, err := store.Claim(ctx, idempotency.ClaimRequest{Key: kRace, Now: base}); aipstatus.CodeOf(err) != aipstatus.CodeInternal {
		t.Errorf("corrupt error_json err = %v, want INTERNAL", err)
	}

	db.failErr = &pgconn.PgError{Code: "40001", TableName: "secret_table"}
	if _, err := store.Claim(ctx, idempotency.ClaimRequest{Key: kRace, Now: base}); aipstatus.CodeOf(err) != aipstatus.CodeAborted {
		t.Errorf("driver err on Claim = %v, want ABORTED", err)
	}
	if err := store.Complete(ctx, kRace, "tok", idempotency.Outcome{}, base); aipstatus.CodeOf(err) != aipstatus.CodeAborted {
		t.Errorf("driver err on Complete = %v, want ABORTED", err)
	}
	if err := store.Release(ctx, kRace, "tok"); aipstatus.CodeOf(err) != aipstatus.CodeAborted {
		t.Errorf("driver err on Release = %v, want ABORTED", err)
	}
	if _, err := store.DeleteExpired(ctx, base); aipstatus.CodeOf(err) != aipstatus.CodeAborted {
		t.Errorf("driver err on DeleteExpired = %v, want ABORTED", err)
	}
}

func TestIdempotencyStoreWithRunner(t *testing.T) {
	db := newFakeIdempotencyDB(postgres.MustNewTableRef("", DefaultIdempotencyTable, "").SQL())
	store := MustNewIdempotencyStore(db)
	runner := idempotency.MustNewRunner(store)
	reqID := idempotency.NewRequestID()
	fp := idempotency.HashFingerprint([]byte("create-book-1"))

	calls := 0
	resp1, replayed1, err := runner.Execute(
		context.Background(),
		reqID,
		func(context.Context) ([]byte, error) {
			calls++
			return []byte(`{"name":"books/1"}`), nil
		},
		idempotency.RunOptions{Scope: "books.create", Fingerprint: fp},
	)
	if err != nil || replayed1 || calls != 1 || string(resp1) != `{"name":"books/1"}` {
		t.Fatalf("first Execute = (%q, %v, %v, calls=%d)", resp1, replayed1, err, calls)
	}

	resp2, replayed2, err := runner.Execute(
		context.Background(),
		reqID,
		func(context.Context) ([]byte, error) {
			calls++
			return []byte(`{"name":"books/2"}`), nil
		},
		idempotency.RunOptions{Scope: "books.create", Fingerprint: fp},
	)
	if err != nil || !replayed2 || calls != 1 || string(resp2) != `{"name":"books/1"}` {
		t.Fatalf("replayed Execute = (%q, %v, %v, calls=%d)", resp2, replayed2, err, calls)
	}
}
