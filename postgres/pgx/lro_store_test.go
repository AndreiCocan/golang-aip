package aippgx

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	gocmp "github.com/google/go-cmp/cmp"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/lro"
	"github.com/AndreiCocan/golang-aip/lro/lrotest"
	"github.com/AndreiCocan/golang-aip/pagination"
	"github.com/AndreiCocan/golang-aip/postgres"
)

type fakeLRORow struct {
	name            string
	parent          string
	target          string
	metadataTypeURL *string
	metadataData    []byte
	done            bool
	responseTypeURL *string
	responseData    []byte
	errorJSON       []byte
	cancelled       bool
	createTime      time.Time
	updateTime      time.Time
	expireTime      *time.Time
}

func (r fakeLRORow) clone() fakeLRORow {
	return fakeLRORow{
		name:            r.name,
		parent:          r.parent,
		target:          r.target,
		metadataTypeURL: cloneStringPtr(r.metadataTypeURL),
		metadataData:    slices.Clone(r.metadataData),
		done:            r.done,
		responseTypeURL: cloneStringPtr(r.responseTypeURL),
		responseData:    slices.Clone(r.responseData),
		errorJSON:       slices.Clone(r.errorJSON),
		cancelled:       r.cancelled,
		createTime:      r.createTime,
		updateTime:      r.updateTime,
		expireTime:      cloneTimePtr(r.expireTime),
	}
}

func (r fakeLRORow) scanValues() []any {
	return []any{
		r.name,
		r.target,
		cloneStringPtr(r.metadataTypeURL),
		slices.Clone(r.metadataData),
		r.done,
		cloneStringPtr(r.responseTypeURL),
		slices.Clone(r.responseData),
		slices.Clone(r.errorJSON),
		r.cancelled,
		r.createTime,
		r.updateTime,
		cloneTimePtr(r.expireTime),
	}
}

func cloneStringPtr(s *string) *string {
	if s == nil {
		return nil
	}
	return new(*s)
}

func checkLROConstraints(r fakeLRORow) error {
	hasResp := r.responseTypeURL != nil
	hasErr := len(r.errorJSON) > 0
	if r.done && hasResp == hasErr {
		return &pgconn.PgError{Code: "23514", ConstraintName: "lro_done_outcome_check"}
	}
	if !r.done && (hasResp || len(r.responseData) > 0 || hasErr) {
		return &pgconn.PgError{Code: "23514", ConstraintName: "lro_pending_outcome_check"}
	}
	if !hasResp && len(r.responseData) > 0 {
		return &pgconn.PgError{Code: "23514", ConstraintName: "lro_response_payload_check"}
	}
	if r.metadataTypeURL == nil && len(r.metadataData) > 0 {
		return &pgconn.PgError{Code: "23514", ConstraintName: "lro_metadata_payload_check"}
	}
	return nil
}

type fakeRows struct {
	pgx.Rows
	data   [][]any
	idx    int
	err    error
	closed bool
}

func (r *fakeRows) Close() {
	r.closed = true
}

func (r *fakeRows) Err() error {
	return r.err
}

func (r *fakeRows) Next() bool {
	if r.closed || r.err != nil {
		return false
	}
	if r.idx >= len(r.data) {
		return false
	}
	r.idx++
	return true
}

func (r *fakeRows) Scan(dest ...any) error {
	if r.idx == 0 || r.idx > len(r.data) {
		return errors.New("fakeRows: scan called outside active row")
	}
	return fakeScanRow{vals: r.data[r.idx-1]}.Scan(dest...)
}

type advisoryLockEvent struct {
	key    int64
	shared bool
}

type heldAdvisoryLock struct {
	mu     *sync.RWMutex
	shared bool
}

type fakeLRODB struct {
	tableSQL string
	mu       sync.Mutex
	rows     map[string]fakeLRORow
	inFlight map[string]struct{}
	failErr  error

	advMu     sync.Mutex
	advLocks  map[int64]*sync.RWMutex
	lockCalls []advisoryLockEvent
}

func newFakeLRODB(tableSQL string) *fakeLRODB {
	return &fakeLRODB{
		tableSQL: tableSQL,
		rows:     make(map[string]fakeLRORow),
		inFlight: make(map[string]struct{}),
		advLocks: make(map[int64]*sync.RWMutex),
	}
}

func (db *fakeLRODB) advisoryLock(key int64, shared bool) *sync.RWMutex {
	db.advMu.Lock()
	defer db.advMu.Unlock()
	db.lockCalls = append(db.lockCalls, advisoryLockEvent{key: key, shared: shared})
	m, ok := db.advLocks[key]
	if !ok {
		m = &sync.RWMutex{}
		db.advLocks[key] = m
	}
	return m
}

func (db *fakeLRODB) recordedLockCalls() []advisoryLockEvent {
	db.advMu.Lock()
	defer db.advMu.Unlock()
	return slices.Clone(db.lockCalls)
}

func (db *fakeLRODB) Begin(_ context.Context) (pgx.Tx, error) {
	db.mu.Lock()
	failErr := db.failErr
	db.mu.Unlock()
	if failErr != nil {
		return nil, failErr
	}
	return &fakeLROTx{
		db:       db,
		pending:  make(map[string]*fakeLRORow),
		inserted: make(map[string]struct{}),
	}, nil
}

func (db *fakeLRODB) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	db.mu.Lock()
	defer db.mu.Unlock()
	if db.failErr != nil {
		return pgconn.CommandTag{}, db.failErr
	}
	if !strings.Contains(sql, db.tableSQL) {
		return pgconn.CommandTag{}, fmt.Errorf("unexpected table in SQL: %s", sql)
	}

	switch {
	case strings.HasPrefix(sql, "INSERT INTO "):
		row := rowFromInsertArgs(args)
		if err := checkLROConstraints(row); err != nil {
			return pgconn.CommandTag{}, err
		}
		if _, exists := db.rows[row.name]; exists {
			return pgconn.CommandTag{}, &pgconn.PgError{Code: "23505", ConstraintName: "aip_long_running_operations_pkey"}
		}
		db.rows[row.name] = row
		return pgconn.NewCommandTag("INSERT 0 1"), nil

	case strings.HasPrefix(sql, "DELETE FROM ") && strings.Contains(sql, `WHERE "name" = $1`):
		name := args[0].(string)
		if _, ok := db.rows[name]; !ok {
			return pgconn.NewCommandTag("DELETE 0"), nil
		}
		delete(db.rows, name)
		return pgconn.NewCommandTag("DELETE 1"), nil

	case strings.HasPrefix(sql, "DELETE FROM ") && strings.Contains(sql, `"expire_time" <= $1`):
		cutoff := args[0].(time.Time)
		var removed int64
		for name, row := range db.rows {
			if row.expireTime != nil && !cutoff.Before(*row.expireTime) {
				delete(db.rows, name)
				removed++
			}
		}
		return pgconn.NewCommandTag(fmt.Sprintf("DELETE %d", removed)), nil

	default:
		return pgconn.CommandTag{}, fmt.Errorf("unsupported DB Exec SQL: %s", sql)
	}
}

func (db *fakeLRODB) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	db.mu.Lock()
	defer db.mu.Unlock()
	if db.failErr != nil {
		return fakeScanRow{err: db.failErr}
	}
	if !strings.Contains(sql, db.tableSQL) {
		return fakeScanRow{err: fmt.Errorf("unexpected table in SQL: %s", sql)}
	}
	if strings.Contains(sql, `WHERE "name" = $1`) {
		row, ok := db.rows[args[0].(string)]
		if !ok {
			return fakeScanRow{err: pgx.ErrNoRows}
		}
		return fakeScanRow{vals: row.scanValues()}
	}
	return fakeScanRow{err: fmt.Errorf("unsupported DB QueryRow SQL: %s", sql)}
}

func (db *fakeLRODB) Query(_ context.Context, sql string, args ...any) (pgx.Rows, error) {
	db.mu.Lock()
	defer db.mu.Unlock()
	if db.failErr != nil {
		return nil, db.failErr
	}
	if !strings.Contains(sql, db.tableSQL) {
		return nil, fmt.Errorf("unexpected table in SQL: %s", sql)
	}

	var (
		hasParent  bool
		parent     string
		hasTarget  bool
		target     string
		activeOnly bool
		hasAfter   bool
		afterTime  time.Time
		afterName  string
		limit      int
		argIdx     int
	)
	if strings.Contains(sql, `"parent" = `) {
		hasParent = true
		parent = args[argIdx].(string)
		argIdx++
	}
	if strings.Contains(sql, `"target" = `) {
		if !strings.Contains(sql, `"target" <> ''`) {
			return nil, fmt.Errorf("target list query missing partial-index predicate: %s", sql)
		}
		hasTarget = true
		target = args[argIdx].(string)
		argIdx++
	}
	if strings.Contains(sql, `NOT "done"`) {
		activeOnly = true
	}
	if strings.Contains(sql, `("create_time", "name") < (`) {
		hasAfter = true
		afterTime = args[argIdx].(time.Time)
		afterName = args[argIdx+1].(string)
		argIdx += 2
	}
	if strings.Contains(sql, " LIMIT ") {
		limit = args[argIdx].(int)
	}

	var matched []fakeLRORow
	for _, row := range db.rows {
		if hasParent && row.parent != parent {
			continue
		}
		if hasTarget && row.target != target {
			continue
		}
		if activeOnly && row.done {
			continue
		}
		if hasAfter {
			if row.createTime.After(afterTime) {
				continue
			}
			if row.createTime.Equal(afterTime) && row.name >= afterName {
				continue
			}
		}
		matched = append(matched, row.clone())
	}

	slices.SortFunc(matched, func(a, b fakeLRORow) int {
		if a.createTime.After(b.createTime) {
			return -1
		}
		if a.createTime.Before(b.createTime) {
			return 1
		}
		return cmp.Compare(b.name, a.name)
	})
	if limit > 0 && len(matched) > limit {
		matched = matched[:limit]
	}

	out := make([][]any, len(matched))
	for i, row := range matched {
		out[i] = row.scanValues()
	}
	return &fakeRows{data: out}, nil
}

type fakeLROTx struct {
	pgx.Tx
	db        *fakeLRODB
	pending   map[string]*fakeLRORow
	inserted  map[string]struct{}
	heldLocks []heldAdvisoryLock
	closed    bool
}

func (tx *fakeLROTx) releaseLocks() {
	for _, lock := range slices.Backward(tx.heldLocks) {
		if lock.shared {
			lock.mu.RUnlock()
		} else {
			lock.mu.Unlock()
		}
	}
	tx.heldLocks = nil
}

func (tx *fakeLROTx) Commit(_ context.Context) error {
	if tx.closed {
		return pgx.ErrTxClosed
	}
	tx.closed = true
	tx.db.mu.Lock()
	for name, row := range tx.pending {
		if row == nil {
			delete(tx.db.rows, name)
		} else {
			tx.db.rows[name] = row.clone()
		}
	}
	for name := range tx.inserted {
		delete(tx.db.inFlight, name)
	}
	tx.db.mu.Unlock()
	tx.releaseLocks()
	return nil
}

func (tx *fakeLROTx) Rollback(_ context.Context) error {
	if tx.closed {
		return pgx.ErrTxClosed
	}
	tx.closed = true
	tx.db.mu.Lock()
	for name := range tx.inserted {
		delete(tx.db.inFlight, name)
	}
	tx.db.mu.Unlock()
	tx.pending = nil
	tx.inserted = nil
	tx.releaseLocks()
	return nil
}

func (tx *fakeLROTx) lookupLocked(name string) (fakeLRORow, bool) {
	if p, ok := tx.pending[name]; ok {
		if p == nil {
			return fakeLRORow{}, false
		}
		return p.clone(), true
	}
	row, ok := tx.db.rows[name]
	if !ok {
		return fakeLRORow{}, false
	}
	return row.clone(), true
}

func (tx *fakeLROTx) allVisibleLocked() []fakeLRORow {
	seen := make(map[string]fakeLRORow, len(tx.db.rows)+len(tx.pending))
	for k, v := range tx.db.rows {
		seen[k] = v.clone()
	}
	for k, v := range tx.pending {
		if v == nil {
			delete(seen, k)
		} else {
			seen[k] = v.clone()
		}
	}
	out := make([]fakeLRORow, 0, len(seen))
	for _, v := range seen {
		out = append(out, v)
	}
	return out
}

func (tx *fakeLROTx) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if sql == lroAdvisoryLockSQL || sql == lroAdvisoryLockSharedSQL {
		key := args[0].(int64)
		shared := sql == lroAdvisoryLockSharedSQL
		m := tx.db.advisoryLock(key, shared)
		if shared {
			m.RLock()
		} else {
			m.Lock()
		}
		tx.heldLocks = append(tx.heldLocks, heldAdvisoryLock{mu: m, shared: shared})
		return pgconn.NewCommandTag("SELECT 1"), nil
	}

	tx.db.mu.Lock()
	defer tx.db.mu.Unlock()
	if !strings.Contains(sql, tx.db.tableSQL) {
		return pgconn.CommandTag{}, fmt.Errorf("unexpected table in tx Exec SQL: %s", sql)
	}

	switch {
	case strings.HasPrefix(sql, "INSERT INTO "):
		row := rowFromInsertArgs(args)
		if err := checkLROConstraints(row); err != nil {
			return pgconn.CommandTag{}, err
		}
		if _, exists := tx.lookupLocked(row.name); exists {
			return pgconn.CommandTag{}, &pgconn.PgError{Code: "23505", ConstraintName: "aip_long_running_operations_pkey"}
		}
		if _, inflight := tx.db.inFlight[row.name]; inflight {
			return pgconn.CommandTag{}, &pgconn.PgError{Code: "23505", ConstraintName: "aip_long_running_operations_pkey"}
		}
		tx.pending[row.name] = new(row.clone())
		tx.inserted[row.name] = struct{}{}
		tx.db.inFlight[row.name] = struct{}{}
		return pgconn.NewCommandTag("INSERT 0 1"), nil

	case strings.HasPrefix(sql, "UPDATE ") && strings.Contains(sql, `WHERE "name" = ANY($4::text[]) AND NOT "done"`):
		errJSON := slices.Clone(args[0].([]byte))
		opCreate, _ := args[1].(*time.Time)
		preemptExp, _ := args[2].(*time.Time)
		names := args[3].([]string)
		nameSet := make(map[string]struct{}, len(names))
		for _, n := range names {
			nameSet[n] = struct{}{}
		}

		var updated int64
		for _, row := range tx.allVisibleLocked() {
			if _, ok := nameSet[row.name]; !ok || row.done {
				continue
			}
			row.done = true
			row.responseTypeURL = nil
			row.responseData = nil
			row.errorJSON = slices.Clone(errJSON)
			if opCreate != nil && row.updateTime.Before(*opCreate) {
				row.updateTime = *opCreate
			}
			if preemptExp != nil {
				row.expireTime = cloneTimePtr(preemptExp)
			}
			if err := checkLROConstraints(row); err != nil {
				return pgconn.CommandTag{}, err
			}
			tx.pending[row.name] = new(row.clone())
			updated++
		}
		return pgconn.NewCommandTag(fmt.Sprintf("UPDATE %d", updated)), nil

	default:
		return pgconn.CommandTag{}, fmt.Errorf("unsupported tx Exec SQL: %s", sql)
	}
}

func (tx *fakeLROTx) Query(_ context.Context, sql string, args ...any) (pgx.Rows, error) {
	tx.db.mu.Lock()
	defer tx.db.mu.Unlock()
	if !strings.Contains(sql, tx.db.tableSQL) {
		return nil, fmt.Errorf("unexpected table in tx Query SQL: %s", sql)
	}
	if strings.Contains(sql, `SELECT "name", "create_time"`) {
		if !strings.Contains(sql, `"target" <> ''`) {
			return nil, fmt.Errorf("active target query missing partial-index predicate: %s", sql)
		}
		target := args[0].(string)
		excludeName := args[1].(string)
		var matched []fakeLRORow
		for _, row := range tx.allVisibleLocked() {
			if row.target == target && !row.done && row.name != excludeName {
				matched = append(matched, row)
			}
		}
		slices.SortFunc(matched, func(a, b fakeLRORow) int {
			return cmp.Compare(a.name, b.name)
		})
		data := make([][]any, len(matched))
		for i, row := range matched {
			data[i] = []any{row.name, row.createTime}
		}
		return &fakeRows{data: data}, nil
	}
	return nil, fmt.Errorf("unsupported tx Query SQL: %s", sql)
}

func (tx *fakeLROTx) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	tx.db.mu.Lock()
	defer tx.db.mu.Unlock()
	if !strings.Contains(sql, tx.db.tableSQL) {
		return fakeScanRow{err: fmt.Errorf("unexpected table in tx QueryRow SQL: %s", sql)}
	}

	switch {
	case strings.HasPrefix(sql, `SELECT "name" FROM `):
		if !strings.Contains(sql, `"target" <> ''`) {
			return fakeScanRow{err: fmt.Errorf("find active target query missing partial-index predicate: %s", sql)}
		}
		target := args[0].(string)
		excludeName := args[1].(string)
		var matched []fakeLRORow
		for _, row := range tx.allVisibleLocked() {
			if row.target == target && !row.done && row.name != excludeName {
				matched = append(matched, row)
			}
		}
		if len(matched) == 0 {
			return fakeScanRow{err: pgx.ErrNoRows}
		}
		slices.SortFunc(matched, func(a, b fakeLRORow) int {
			if a.createTime.After(b.createTime) {
				return -1
			}
			if a.createTime.Before(b.createTime) {
				return 1
			}
			return cmp.Compare(b.name, a.name)
		})
		return fakeScanRow{vals: []any{matched[0].name}}

	case strings.HasPrefix(sql, "SELECT ") && strings.Contains(sql, `WHERE "name" = $1`):
		row, ok := tx.lookupLocked(args[0].(string))
		if !ok {
			return fakeScanRow{err: pgx.ErrNoRows}
		}
		return fakeScanRow{vals: row.scanValues()}

	case strings.HasPrefix(sql, "UPDATE ") && strings.Contains(sql, `SET "metadata_type_url" = $1`):
		name := args[3].(string)
		row, ok := tx.lookupLocked(name)
		if !ok || row.done {
			return fakeScanRow{err: pgx.ErrNoRows}
		}
		metaType, _ := args[0].(*string)
		metaData, _ := args[1].([]byte)
		row.metadataTypeURL = cloneStringPtr(metaType)
		row.metadataData = slices.Clone(metaData)
		row.updateTime = args[2].(time.Time)
		tx.pending[name] = new(row.clone())
		return fakeScanRow{vals: row.scanValues()}

	case strings.HasPrefix(sql, "UPDATE ") && strings.Contains(sql, `SET "done" = TRUE, "metadata_type_url" = $1`):
		name := args[7].(string)
		row, ok := tx.lookupLocked(name)
		if !ok || row.done {
			return fakeScanRow{err: pgx.ErrNoRows}
		}
		metaType, _ := args[0].(*string)
		metaData, _ := args[1].([]byte)
		respType, _ := args[2].(*string)
		respData, _ := args[3].([]byte)
		errJSON, _ := args[4].([]byte)
		exp, _ := args[6].(*time.Time)

		row.done = true
		row.metadataTypeURL = cloneStringPtr(metaType)
		row.metadataData = slices.Clone(metaData)
		row.responseTypeURL = cloneStringPtr(respType)
		row.responseData = slices.Clone(respData)
		row.errorJSON = slices.Clone(errJSON)
		row.updateTime = args[5].(time.Time)
		row.expireTime = cloneTimePtr(exp)
		if err := checkLROConstraints(row); err != nil {
			return fakeScanRow{err: err}
		}
		tx.pending[name] = new(row.clone())
		return fakeScanRow{vals: row.scanValues()}

	case strings.HasPrefix(sql, "UPDATE ") && strings.Contains(sql, `SET "cancelled" = TRUE`):
		name := args[1].(string)
		row, ok := tx.lookupLocked(name)
		if !ok || row.done {
			return fakeScanRow{err: pgx.ErrNoRows}
		}
		row.cancelled = true
		row.updateTime = args[0].(time.Time)
		tx.pending[name] = new(row.clone())
		return fakeScanRow{vals: row.scanValues()}

	default:
		return fakeScanRow{err: fmt.Errorf("unsupported tx QueryRow SQL: %s", sql)}
	}
}

func rowFromInsertArgs(args []any) fakeLRORow {
	metaType, _ := args[3].(*string)
	metaData, _ := args[4].([]byte)
	respType, _ := args[6].(*string)
	respData, _ := args[7].([]byte)
	errJSON, _ := args[8].([]byte)
	exp, _ := args[12].(*time.Time)
	return fakeLRORow{
		name:            args[0].(string),
		parent:          args[1].(string),
		target:          args[2].(string),
		metadataTypeURL: cloneStringPtr(metaType),
		metadataData:    slices.Clone(metaData),
		done:            args[5].(bool),
		responseTypeURL: cloneStringPtr(respType),
		responseData:    slices.Clone(respData),
		errorJSON:       slices.Clone(errJSON),
		cancelled:       args[9].(bool),
		createTime:      args[10].(time.Time),
		updateTime:      args[11].(time.Time),
		expireTime:      cloneTimePtr(exp),
	}
}

func TestLROStoreConformance(t *testing.T) {
	lrotest.RunStoreConformance(t, func(t *testing.T) lro.Store {
		t.Helper()
		db := newFakeLRODB(postgres.MustNewTableRef("", DefaultLROTable, "").SQL())
		return MustNewLROStore(db)
	})
}

func TestLROStoreOptionsGuardsAndValidation(t *testing.T) {
	if _, err := NewLROStore(nil); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("NewLROStore(nil) err = %v, want ErrInvalidOption", err)
	}
	assertPanics(t, func() {
		MustNewLROStore(nil)
	})

	customTable := postgres.MustNewTableRef("app", "custom_lro", "")
	db := newFakeLRODB(customTable.SQL())

	if _, err := NewLROStore(db, StoreConfig{Table: postgres.MustNewTableRef("app", "t", "a")}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("aliased table err = %v, want ErrInvalidOption", err)
	}
	if _, err := NewLROStore(db, StoreConfig{Domain: &aipstatus.Domain{}}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("empty domain err = %v, want ErrInvalidOption", err)
	}
	if _, err := NewLROStore(db, StoreConfig{}, StoreConfig{}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("multiple configs err = %v, want ErrInvalidOption", err)
	}

	store := MustNewLROStore(db, StoreConfig{
		Table:  customTable,
		Domain: aipstatus.MustNewDomain("example.com/lro"),
	})
	if store.Table() != customTable {
		t.Errorf("Table() = %+v, want %+v", store.Table(), customTable)
	}

	var nilStore *LROStore
	if !nilStore.Table().IsZero() {
		t.Errorf("nilStore.Table() = %+v, want zero", nilStore.Table())
	}

	ctx := context.Background()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	if _, err := nilStore.Get(ctx, "operations/1"); !errors.Is(err, ErrInvalidOption) || !errors.Is(err, lro.ErrInvalidOption) {
		t.Errorf("nilStore.Get err = %v, want ErrInvalidOption and lro.ErrInvalidOption", err)
	}
	var nilCtx context.Context
	if _, err := store.Get(nilCtx, "operations/1"); !errors.Is(err, ErrInvalidOption) || !errors.Is(err, lro.ErrInvalidOption) {
		t.Errorf("Get(nil ctx) err = %v, want ErrInvalidOption and lro.ErrInvalidOption", err)
	}

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := store.Create(canceledCtx, lro.CreateRequest{}); !errors.Is(err, context.Canceled) {
		t.Errorf("Create(canceled) err = %v", err)
	}
	if _, err := store.Get(canceledCtx, "operations/1"); !errors.Is(err, context.Canceled) {
		t.Errorf("Get(canceled) err = %v", err)
	}
	if _, err := store.UpdateMetadata(canceledCtx, "operations/1", nil, now); !errors.Is(err, context.Canceled) {
		t.Errorf("UpdateMetadata(canceled) err = %v", err)
	}
	if _, err := store.Complete(canceledCtx, lro.CompleteRequest{}); !errors.Is(err, context.Canceled) {
		t.Errorf("Complete(canceled) err = %v", err)
	}
	if _, err := store.Cancel(canceledCtx, "operations/1", now); !errors.Is(err, context.Canceled) {
		t.Errorf("Cancel(canceled) err = %v", err)
	}
	if err := store.Delete(canceledCtx, "operations/1"); !errors.Is(err, context.Canceled) {
		t.Errorf("Delete(canceled) err = %v", err)
	}
	if _, err := store.List(canceledCtx, lro.StoreListRequest{}); !errors.Is(err, context.Canceled) {
		t.Errorf("List(canceled) err = %v", err)
	}
	if _, err := store.DeleteExpired(canceledCtx, now); !errors.Is(err, context.Canceled) {
		t.Errorf("DeleteExpired(canceled) err = %v", err)
	}

	if _, err := store.Create(ctx, lro.CreateRequest{
		Operation:      lro.Operation{Name: "operations/1"},
		ParallelPolicy: lro.ParallelPolicy(99),
	}); !errors.Is(err, lro.ErrInvalidOption) {
		t.Errorf("invalid policy err = %v, want lro.ErrInvalidOption", err)
	}
	if _, err := store.Create(ctx, lro.CreateRequest{
		Operation: lro.Operation{Name: "bad-name"},
	}); !errors.Is(err, lro.ErrInvalidOperationName) {
		t.Errorf("invalid name err = %v, want lro.ErrInvalidOperationName", err)
	}
	if _, err := store.Create(ctx, lro.CreateRequest{
		Operation: lro.Operation{Name: "operations/1", Done: false, Response: lro.EmptyPayload()},
	}); !errors.Is(err, lro.ErrInvalidOperation) {
		t.Errorf("pending with response err = %v, want lro.ErrInvalidOperation", err)
	}

	if _, err := store.Create(ctx, lro.CreateRequest{
		Operation: lro.Operation{
			Name:       "operations/op-ts",
			Target:     "books/1",
			CreateTime: now,
			UpdateTime: now,
		},
	}); err != nil {
		t.Fatalf("seed Create err = %v", err)
	}

	if _, err := store.UpdateMetadata(ctx, "operations/op-ts", &lro.Payload{TypeURL: "bad"}, now); !errors.Is(err, lro.ErrInvalidPayload) {
		t.Errorf("UpdateMetadata(invalid payload) err = %v, want lro.ErrInvalidPayload", err)
	}
	if _, err := store.UpdateMetadata(ctx, "operations/op-ts", nil, now.Add(-time.Second)); !errors.Is(err, lro.ErrInvalidOperation) {
		t.Errorf("UpdateMetadata(past updateTime) err = %v, want lro.ErrInvalidOperation", err)
	}
	if _, err := store.Cancel(ctx, "operations/op-ts", now.Add(-time.Second)); !errors.Is(err, lro.ErrInvalidOperation) {
		t.Errorf("Cancel(past updateTime) err = %v, want lro.ErrInvalidOperation", err)
	}
	if _, err := store.Complete(ctx, lro.CompleteRequest{Name: "operations/op-ts"}); !errors.Is(err, lro.ErrInvalidOperation) {
		t.Errorf("Complete(no outcome) err = %v, want lro.ErrInvalidOperation", err)
	}
	if _, err := store.Complete(ctx, lro.CompleteRequest{Name: "operations/op-ts", Error: &aipstatus.Error{}}); !errors.Is(err, lro.ErrInvalidOperation) {
		t.Errorf("Complete(uninit error) err = %v, want lro.ErrInvalidOperation", err)
	}
	if _, err := store.Complete(ctx, lro.CompleteRequest{
		Name:       "operations/op-ts",
		Response:   lro.EmptyPayload(),
		UpdateTime: now.Add(-time.Second),
	}); !errors.Is(err, lro.ErrInvalidOperation) {
		t.Errorf("Complete(past updateTime) err = %v, want lro.ErrInvalidOperation", err)
	}
	if _, err := store.Complete(ctx, lro.CompleteRequest{
		Name:       "operations/op-ts",
		Response:   lro.EmptyPayload(),
		ExpireTime: now.Add(-time.Second),
	}); !errors.Is(err, lro.ErrInvalidOperation) {
		t.Errorf("Complete(past expireTime) err = %v, want lro.ErrInvalidOperation", err)
	}
	if _, err := store.Create(ctx, lro.CreateRequest{
		Operation:         lro.Operation{Name: "operations/op-preempt-bad", Target: "books/1", CreateTime: now.Add(time.Second), UpdateTime: now.Add(time.Second)},
		ParallelPolicy:    lro.ParallelPolicyPreempt,
		PreemptExpireTime: now.Add(-time.Second),
	}); !errors.Is(err, lro.ErrInvalidOperation) {
		t.Errorf("Preempt(past expireTime) err = %v, want lro.ErrInvalidOperation", err)
	}

	if _, err := store.List(ctx, lro.StoreListRequest{Limit: -1}); !errors.Is(err, lro.ErrInvalidOption) {
		t.Errorf("List(negative limit) err = %v, want lro.ErrInvalidOption", err)
	}
	if _, err := store.List(ctx, lro.StoreListRequest{
		After: &pagination.Cursor{Offset: 1},
	}); !errors.Is(err, lro.ErrInvalidOption) {
		t.Errorf("List(offset cursor) err = %v, want lro.ErrInvalidOption", err)
	}
	if _, err := store.List(ctx, lro.StoreListRequest{
		After: &pagination.Cursor{Keys: []pagination.KeyValue{pagination.StringKey("wrong"), pagination.StringKey("x")}},
	}); !errors.Is(err, lro.ErrInvalidOption) {
		t.Errorf("List(wrong key types) err = %v, want lro.ErrInvalidOption", err)
	}
}

func TestLROStoreStatusErrorDetailRoundTripAndManager(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	db := newFakeLRODB(postgres.MustNewTableRef("", DefaultLROTable, "").SQL())
	store := MustNewLROStore(db)

	richErr := aipstatus.MustNew(
		aipstatus.CodeResourceExhausted,
		"Quota exceeded.",
		aipstatus.ErrorInfo{
			Reason:   "QUOTA_LIMIT_REACHED",
			Domain:   "example.com/books",
			Metadata: map[string]string{"tenant": "acme"},
		},
		aipstatus.Options{
			Details: []aipstatus.Detail{
				aipstatus.BadRequest{FieldViolations: []aipstatus.FieldViolation{{Field: "items", Description: "Too many items."}}},
				aipstatus.PreconditionFailure{Violations: []aipstatus.PreconditionViolation{{Type: "BILLING", Subject: "acct/1", Description: "Billing disabled."}}},
				aipstatus.QuotaFailure{Violations: []aipstatus.QuotaViolation{{Subject: "acct/1", Description: "Daily quota exceeded.", QuotaValue: 100, FutureQuotaValue: new(int64(200)), QuotaDimensions: map[string]string{"region": "us"}}}},
				aipstatus.ResourceInfo{ResourceType: "library.example.com/Book", ResourceName: "books/1", Description: "Target book."},
				aipstatus.RetryInfo{RetryDelay: 5 * time.Second},
				aipstatus.LocalizedMessage{Locale: "en-US", Message: "Try again later."},
				aipstatus.Help{Links: []aipstatus.HelpLink{{Description: "Quotas", URL: "https://example.com/docs/quotas"}}},
				aipstatus.DebugInfo{Detail: "quota bucket empty", StackEntries: []string{"frame1"}},
				aipstatus.RequestInfo{RequestID: "req-42", ServingData: "cell-a"},
			},
		},
	)

	if _, err := store.Create(ctx, lro.CreateRequest{
		Operation: lro.Operation{
			Name:       "operations/op-rich",
			CreateTime: now,
			UpdateTime: now,
		},
	}); err != nil {
		t.Fatalf("Create err = %v", err)
	}
	if _, err := store.Complete(ctx, lro.CompleteRequest{
		Name:       "operations/op-rich",
		Error:      richErr,
		UpdateTime: now.Add(time.Second),
	}); err != nil {
		t.Fatalf("Complete(richErr) err = %v", err)
	}

	got, err := store.Get(ctx, "operations/op-rich")
	if err != nil {
		t.Fatalf("Get err = %v", err)
	}
	if !got.Failed() || got.Error.Code() != richErr.Code() || got.Error.Message() != richErr.Message() {
		t.Fatalf("got.Error = %v, want %v", got.Error, richErr)
	}
	if diff := gocmp.Diff(richErr.ErrorInfo(), got.Error.ErrorInfo()); diff != "" {
		t.Errorf("ErrorInfo diff (-want +got):\n%s", diff)
	}
	if ri, ok := aipstatus.DetailAs[aipstatus.RetryInfo](got.Error); !ok || ri.RetryDelay != 5*time.Second {
		t.Errorf("RetryInfo = (%+v, %v), want 5s", ri, ok)
	}
	if br, ok := aipstatus.DetailAs[aipstatus.BadRequest](got.Error); !ok || len(br.FieldViolations) != 1 {
		t.Errorf("BadRequest = (%+v, %v)", br, ok)
	}
	if pf, ok := aipstatus.DetailAs[aipstatus.PreconditionFailure](got.Error); !ok || len(pf.Violations) != 1 {
		t.Errorf("PreconditionFailure = (%+v, %v)", pf, ok)
	}
	if qf, ok := aipstatus.DetailAs[aipstatus.QuotaFailure](got.Error); !ok || len(qf.Violations) != 1 || *qf.Violations[0].FutureQuotaValue != 200 {
		t.Errorf("QuotaFailure = (%+v, %v)", qf, ok)
	}
	if resInfo, ok := aipstatus.DetailAs[aipstatus.ResourceInfo](got.Error); !ok || resInfo.ResourceName != "books/1" {
		t.Errorf("ResourceInfo = (%+v, %v)", resInfo, ok)
	}
	if lm, ok := aipstatus.DetailAs[aipstatus.LocalizedMessage](got.Error); !ok || lm.Locale != "en-US" {
		t.Errorf("LocalizedMessage = (%+v, %v)", lm, ok)
	}
	if h, ok := aipstatus.DetailAs[aipstatus.Help](got.Error); !ok || len(h.Links) != 1 {
		t.Errorf("Help = (%+v, %v)", h, ok)
	}
	if di, ok := aipstatus.DetailAs[aipstatus.DebugInfo](got.Error); !ok || di.Detail != "quota bucket empty" {
		t.Errorf("DebugInfo = (%+v, %v)", di, ok)
	}
	if reqInfo, ok := aipstatus.DetailAs[aipstatus.RequestInfo](got.Error); !ok || reqInfo.RequestID != "req-42" {
		t.Errorf("RequestInfo = (%+v, %v)", reqInfo, ok)
	}

	mgr := lro.MustNewManager(store, lro.ManagerConfig{Clock: func() time.Time { return now }})
	started, err := mgr.Start(ctx, lro.StartRequest{
		Parent:      "publishers/acme",
		OperationID: "import-1",
		Target:      "publishers/acme/books/1",
	})
	if err != nil {
		t.Fatalf("Manager.Start err = %v", err)
	}
	completed, err := mgr.Complete(ctx, started.Name, &lro.Payload{TypeURL: "example.com/Book", Data: []byte("ok")})
	if err != nil || !completed.Succeeded() {
		t.Fatalf("Manager.Complete = (%+v, %v)", completed, err)
	}
	page, err := mgr.List(ctx, lro.ListRequest{Parent: "publishers/acme", PageSize: 10})
	if err != nil || len(page.Operations) != 1 || page.Operations[0].Name != started.Name {
		t.Fatalf("Manager.List = (%+v, %v)", page, err)
	}

	db.failErr = &pgconn.PgError{Code: "53300", TableName: "secret_lro_table"}
	if _, err := store.Get(ctx, started.Name); aipstatus.CodeOf(err) != aipstatus.CodeUnavailable {
		t.Errorf("Get driver err = %v, want UNAVAILABLE", err)
	}
	if err := store.Delete(ctx, started.Name); aipstatus.CodeOf(err) != aipstatus.CodeUnavailable {
		t.Errorf("Delete driver err = %v, want UNAVAILABLE", err)
	}
	if _, err := store.List(ctx, lro.StoreListRequest{}); aipstatus.CodeOf(err) != aipstatus.CodeUnavailable {
		t.Errorf("List driver err = %v, want UNAVAILABLE", err)
	}
	if _, err := store.DeleteExpired(ctx, now); aipstatus.CodeOf(err) != aipstatus.CodeUnavailable {
		t.Errorf("DeleteExpired driver err = %v, want UNAVAILABLE", err)
	}
}

func TestLROStoreAdvisoryLocksAndQueryPredicates(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	tableSQL := postgres.MustNewTableRef("", DefaultLROTable, "").SQL()
	db := newFakeLRODB(tableSQL)
	store := MustNewLROStore(db)

	wantKey := targetAdvisoryLockKey(tableSQL, "books/1")

	if _, err := store.Create(ctx, lro.CreateRequest{
		Operation:      lro.Operation{Name: "operations/no-target", CreateTime: now, UpdateTime: now},
		ParallelPolicy: lro.ParallelPolicyAllow,
	}); err != nil {
		t.Fatalf("Create(no target) err = %v", err)
	}
	if _, err := store.Create(ctx, lro.CreateRequest{
		Operation: lro.Operation{
			Name:       "operations/already-done",
			Target:     "books/1",
			Done:       true,
			Response:   lro.EmptyPayload(),
			CreateTime: now,
			UpdateTime: now,
		},
		ParallelPolicy: lro.ParallelPolicyReject,
	}); err != nil {
		t.Fatalf("Create(done) err = %v", err)
	}
	if got := db.recordedLockCalls(); len(got) != 0 {
		t.Fatalf("lockCalls for empty-target and done creates = %+v, want none", got)
	}

	if _, err := store.Create(ctx, lro.CreateRequest{
		Operation:      lro.Operation{Name: "operations/allow-1", Target: "books/1", CreateTime: now, UpdateTime: now},
		ParallelPolicy: lro.ParallelPolicyAllow,
	}); err != nil {
		t.Fatalf("Create(Allow) err = %v", err)
	}
	if _, err := store.Create(ctx, lro.CreateRequest{
		Operation:      lro.Operation{Name: "operations/queue-1", Target: "books/1", CreateTime: now.Add(time.Second), UpdateTime: now.Add(time.Second)},
		ParallelPolicy: lro.ParallelPolicyQueue,
	}); err != nil {
		t.Fatalf("Create(Queue) err = %v", err)
	}
	if _, err := store.Create(ctx, lro.CreateRequest{
		Operation:      lro.Operation{Name: "operations/unspecified-1", Target: "books/1", CreateTime: now.Add(1500 * time.Millisecond), UpdateTime: now.Add(1500 * time.Millisecond)},
		ParallelPolicy: lro.ParallelPolicyUnspecified,
	}); !errors.Is(err, lro.ErrParallelOperation) {
		t.Fatalf("Create(Unspecified) err = %v, want lro.ErrParallelOperation", err)
	}
	if _, err := store.Create(ctx, lro.CreateRequest{
		Operation:      lro.Operation{Name: "operations/reject-1", Target: "books/1", CreateTime: now.Add(2 * time.Second), UpdateTime: now.Add(2 * time.Second)},
		ParallelPolicy: lro.ParallelPolicyReject,
	}); !errors.Is(err, lro.ErrParallelOperation) {
		t.Fatalf("Create(Reject) err = %v, want lro.ErrParallelOperation", err)
	}
	res, err := store.Create(ctx, lro.CreateRequest{
		Operation:      lro.Operation{Name: "operations/preempt-1", Target: "books/1", CreateTime: now.Add(3 * time.Second), UpdateTime: now.Add(3 * time.Second)},
		ParallelPolicy: lro.ParallelPolicyPreempt,
	})
	if err != nil {
		t.Fatalf("Create(Preempt) err = %v", err)
	}
	if diff := gocmp.Diff([]string{"operations/allow-1", "operations/queue-1"}, res.Preempted); diff != "" {
		t.Errorf("Preempted diff (-want +got):\n%s", diff)
	}

	wantLocks := []advisoryLockEvent{
		{key: wantKey, shared: true},
		{key: wantKey, shared: true},
		{key: wantKey, shared: false},
		{key: wantKey, shared: false},
		{key: wantKey, shared: false},
	}
	if diff := gocmp.Diff(wantLocks, db.recordedLockCalls(), gocmp.AllowUnexported(advisoryLockEvent{})); diff != "" {
		t.Errorf("advisory lock calls diff (-want +got):\n%s", diff)
	}

	if !strings.Contains(store.findActiveTargetSQL, `"target" = $1 AND "target" <> '' AND NOT "done"`) {
		t.Errorf("findActiveTargetSQL missing partial-index predicate: %s", store.findActiveTargetSQL)
	}
	if !strings.Contains(store.listActiveTargetForUpd, `"target" = $1 AND "target" <> '' AND NOT "done"`) {
		t.Errorf("listActiveTargetForUpd missing partial-index predicate: %s", store.listActiveTargetForUpd)
	}
	if !strings.Contains(store.preemptActiveSQL, `WHERE "name" = ANY($4::text[]) AND NOT "done"`) {
		t.Errorf("preemptActiveSQL = %s, want exact locked-name ANY filter", store.preemptActiveSQL)
	}
	frag := store.buildListQuery(lro.StoreListRequest{AllParents: true, Target: "books/1", ActiveOnly: true}, false, time.Time{}, "")
	if !strings.Contains(frag.SQL, `"target" = $1 AND "target" <> '' AND NOT "done"`) {
		t.Errorf("list SQL missing partial-index predicate: %s", frag.SQL)
	}
}
