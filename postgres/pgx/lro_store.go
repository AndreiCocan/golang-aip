package aippgx

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/lro"
	"github.com/AndreiCocan/golang-aip/pagination"
	"github.com/AndreiCocan/golang-aip/postgres"
)

const (
	lroAdvisoryLockSQL       = "SELECT pg_advisory_xact_lock($1)"
	lroAdvisoryLockSharedSQL = "SELECT pg_advisory_xact_lock_shared($1)"
)

var _ lro.Store = (*LROStore)(nil)

// LROStore persists long-running [lro.Operation] records in PostgreSQL using
// the schema defined by [LROMigrationSQL].
//
// Active operations with a non-empty target coordinate per target using
// PostgreSQL transaction-scoped advisory locks keyed on the table and target
// name: [lro.ParallelPolicyReject] (including [lro.ParallelPolicyUnspecified])
// and [lro.ParallelPolicyPreempt] acquire an exclusive lock, while
// [lro.ParallelPolicyAllow] and [lro.ParallelPolicyQueue] acquire a shared
// lock. LROStore is immutable after construction and safe for concurrent use
// when backed by a concurrency-safe [DB] such as [*pgxpool.Pool].
type LROStore struct {
	db     DB
	table  postgres.TableRef
	mapper *ErrorMapper

	insertSQL              string
	getSQL                 string
	getForUpdateSQL        string
	findActiveTargetSQL    string
	listActiveTargetForUpd string
	preemptActiveSQL       string
	updateMetadataSQL      string
	completeSQL            string
	cancelSQL              string
	deleteSQL              string
	deleteExpiredSQL       string
}

// NewLROStore constructs a PostgreSQL-backed [*LROStore] using db and optional
// cfg. Passing a nil db, more than one [StoreConfig], or an invalid
// configuration returns an error wrapping [ErrInvalidOption].
func NewLROStore(db DB, cfg ...StoreConfig) (*LROStore, error) {
	if db == nil {
		return nil, fmt.Errorf("%w: database handle must not be nil", ErrInvalidOption)
	}
	resolved, err := resolveStoreConfig(DefaultLROTable, cfg)
	if err != nil {
		return nil, err
	}
	mapper, err := NewErrorMapper(ErrorMapperConfig{Domain: resolved.domain})
	if err != nil {
		return nil, err
	}
	tableSQL := resolved.table.SQL()
	return &LROStore{
		db:                     db,
		table:                  resolved.table,
		mapper:                 mapper,
		insertSQL:              buildLROInsertSQL(tableSQL),
		getSQL:                 buildLROGetSQL(tableSQL, false),
		getForUpdateSQL:        buildLROGetSQL(tableSQL, true),
		findActiveTargetSQL:    buildLROFindActiveTargetSQL(tableSQL),
		listActiveTargetForUpd: buildLROListActiveTargetForUpdateSQL(tableSQL),
		preemptActiveSQL:       buildLROPreemptActiveSQL(tableSQL),
		updateMetadataSQL:      buildLROUpdateMetadataSQL(tableSQL),
		completeSQL:            buildLROCompleteSQL(tableSQL),
		cancelSQL:              buildLROCancelSQL(tableSQL),
		deleteSQL:              buildLRODeleteSQL(tableSQL),
		deleteExpiredSQL:       buildLRODeleteExpiredSQL(tableSQL),
	}, nil
}

// MustNewLROStore calls [NewLROStore] and panics on failure.
func MustNewLROStore(db DB, cfg ...StoreConfig) *LROStore {
	s, err := NewLROStore(db, cfg...)
	if err != nil {
		panic(err)
	}
	return s
}

// Table returns the configured PostgreSQL [postgres.TableRef], or the zero
// value for a nil receiver.
func (s *LROStore) Table() postgres.TableRef {
	if s == nil {
		return postgres.TableRef{}
	}
	return s.table
}

// Create validates and persists req.Operation while atomically enforcing
// req.ParallelPolicy against active operations targeting the same resource.
// [lro.ParallelPolicyUnspecified] defaults to [lro.ParallelPolicyReject].
func (s *LROStore) Create(ctx context.Context, req lro.CreateRequest) (lro.CreateResult, error) {
	if err := s.checkContext(ctx); err != nil {
		return lro.CreateResult{}, err
	}
	policy := req.ParallelPolicy
	if policy == lro.ParallelPolicyUnspecified {
		policy = lro.ParallelPolicyReject
	}
	if !policy.Valid() {
		return lro.CreateResult{}, fmt.Errorf("%w: invalid parallel policy %s", lro.ErrInvalidOption, req.ParallelPolicy)
	}

	op := req.Operation.Clone()
	op.CreateTime = normalizeUTC(op.CreateTime)
	op.UpdateTime = normalizeUTC(op.UpdateTime)
	op.ExpireTime = normalizeUTC(op.ExpireTime)
	preemptExpireTime := normalizeUTC(req.PreemptExpireTime)

	if err := lro.ValidateOperationName(op.Name); err != nil {
		return lro.CreateResult{}, err
	}
	if err := op.Validate(); err != nil {
		return lro.CreateResult{}, err
	}

	errJSON, err := marshalOptionalStatusError(op.Error)
	if err != nil {
		return lro.CreateResult{}, s.mapper.Map(err)
	}

	if op.Target == "" || op.Done {
		if err := s.execInsert(ctx, s.db, op, errJSON); err != nil {
			return lro.CreateResult{}, err
		}
		return lro.CreateResult{Operation: op.Clone()}, nil
	}

	return s.createCoordinated(ctx, op, errJSON, policy, req.PreemptError, preemptExpireTime)
}

func (s *LROStore) createCoordinated(
	ctx context.Context,
	op lro.Operation,
	errJSON []byte,
	policy lro.ParallelPolicy,
	preemptErr *aipstatus.Error,
	preemptExpireTime time.Time,
) (lro.CreateResult, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return lro.CreateResult{}, s.mapper.Map(err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(context.WithoutCancel(ctx))
		}
	}()

	lockSQL := lroAdvisoryLockSharedSQL
	if policy == lro.ParallelPolicyReject || policy == lro.ParallelPolicyPreempt {
		lockSQL = lroAdvisoryLockSQL
	}
	if _, err := tx.Exec(ctx, lockSQL, targetAdvisoryLockKey(s.table.SQL(), op.Target)); err != nil {
		return lro.CreateResult{}, s.mapper.Map(err)
	}
	if err := s.execInsert(ctx, tx, op, errJSON); err != nil {
		return lro.CreateResult{}, err
	}

	var preempted []string
	switch policy {
	case lro.ParallelPolicyUnspecified, lro.ParallelPolicyReject:
		if err := s.enforceRejectPolicy(ctx, tx, op); err != nil {
			return lro.CreateResult{}, err
		}
	case lro.ParallelPolicyPreempt:
		preempted, err = s.enforcePreemptPolicy(ctx, tx, op, preemptErr, preemptExpireTime)
		if err != nil {
			return lro.CreateResult{}, err
		}
	case lro.ParallelPolicyAllow, lro.ParallelPolicyQueue:
	}

	if err := tx.Commit(ctx); err != nil {
		return lro.CreateResult{}, s.mapper.Map(err)
	}
	committed = true
	return lro.CreateResult{
		Operation: op.Clone(),
		Preempted: preempted,
	}, nil
}

func (s *LROStore) enforceRejectPolicy(ctx context.Context, tx pgx.Tx, op lro.Operation) error {
	var existingName string
	err := tx.QueryRow(ctx, s.findActiveTargetSQL, op.Target, op.Name).Scan(&existingName)
	if err == nil {
		return s.parallelOperationError(op.Target, existingName)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	return s.mapper.Map(err)
}

func (s *LROStore) enforcePreemptPolicy(
	ctx context.Context,
	tx pgx.Tx,
	op lro.Operation,
	preemptErr *aipstatus.Error,
	preemptExpireTime time.Time,
) ([]string, error) {
	rows, err := tx.Query(ctx, s.listActiveTargetForUpd, op.Target, op.Name)
	if err != nil {
		return nil, s.mapper.Map(err)
	}
	defer rows.Close()

	var preempted []string
	for rows.Next() {
		var name string
		var createTime time.Time
		if err := rows.Scan(&name, &createTime); err != nil {
			return nil, s.mapper.Map(err)
		}
		ct := normalizeUTC(createTime)
		if !preemptExpireTime.IsZero() && !ct.IsZero() && preemptExpireTime.Before(ct) {
			return nil, s.invalidOperationError("Preempt expire time must not precede operation create time.")
		}
		preempted = append(preempted, name)
	}
	if err := rows.Err(); err != nil {
		return nil, s.mapper.Map(err)
	}
	rows.Close()
	if len(preempted) == 0 {
		return nil, nil
	}

	errToStore := preemptErr
	if errToStore == nil || !errToStore.Code().IsError() {
		errToStore = aipstatus.MustNew(
			aipstatus.CodeAborted,
			fmt.Sprintf("Operation was preempted by %s.", op.Name),
			aipstatus.ErrorInfo{
				Reason:   lro.ReasonOperationPreempted,
				Domain:   s.mapper.effectiveDomain(),
				Metadata: map[string]string{"preempted_by": op.Name},
			},
			aipstatus.Options{Cause: lro.ErrOperationPreempted},
		)
	}
	preemptErrJSON, err := marshalStatusError(errToStore)
	if err != nil {
		return nil, s.mapper.Map(err)
	}

	var opCreateArg *time.Time
	if !op.CreateTime.IsZero() {
		opCreateArg = new(op.CreateTime)
	}
	var preemptExpArg *time.Time
	if !preemptExpireTime.IsZero() {
		preemptExpArg = new(preemptExpireTime)
	}

	if _, err := tx.Exec(ctx, s.preemptActiveSQL, preemptErrJSON, opCreateArg, preemptExpArg, preempted); err != nil {
		return nil, s.mapper.Map(err)
	}
	slices.Sort(preempted)
	return preempted, nil
}

func (s *LROStore) execInsert(ctx context.Context, q Queryer, op lro.Operation, errJSON []byte) error {
	metaTypeURL, metaData := splitPayload(op.Metadata)
	respTypeURL, respData := splitPayload(op.Response)
	var expArg *time.Time
	if !op.ExpireTime.IsZero() {
		expArg = new(op.ExpireTime)
	}

	_, err := q.Exec(
		ctx,
		s.insertSQL,
		op.Name,
		op.Parent(),
		op.Target,
		metaTypeURL,
		metaData,
		op.Done,
		respTypeURL,
		respData,
		errJSON,
		op.Cancelled,
		op.CreateTime,
		op.UpdateTime,
		expArg,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return s.alreadyExistsError(op.Name, err)
		}
		return s.mapper.Map(err)
	}
	return nil
}

// Get fetches a defensive copy of the operation identified by name, or returns
// an [*aipstatus.Error] wrapping [lro.ErrNotFound].
func (s *LROStore) Get(ctx context.Context, name string) (lro.Operation, error) {
	if err := s.checkContext(ctx); err != nil {
		return lro.Operation{}, err
	}
	op, err := scanOperationRow(s.db.QueryRow(ctx, s.getSQL, name))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return lro.Operation{}, s.notFoundError(name)
		}
		return lro.Operation{}, s.mapper.Map(err)
	}
	return op, nil
}

// UpdateMetadata replaces progress metadata and update timestamp on an active
// operation. Missing operations fail with [lro.ErrNotFound]; completed
// operations fail with [lro.ErrOperationDone].
func (s *LROStore) UpdateMetadata(
	ctx context.Context,
	name string,
	metadata *lro.Payload,
	updateTime time.Time,
) (lro.Operation, error) {
	if err := s.checkContext(ctx); err != nil {
		return lro.Operation{}, err
	}
	if metadata != nil {
		if err := metadata.Validate(); err != nil {
			return lro.Operation{}, err
		}
	}
	ut := normalizeUTC(updateTime)

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return lro.Operation{}, s.mapper.Map(err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(context.WithoutCancel(ctx))
		}
	}()

	existing, err := scanOperationRow(tx.QueryRow(ctx, s.getForUpdateSQL, name))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return lro.Operation{}, s.notFoundError(name)
		}
		return lro.Operation{}, s.mapper.Map(err)
	}
	if existing.Done {
		return lro.Operation{}, s.operationDoneError(name)
	}

	nextUpdate := existing.UpdateTime
	if !ut.IsZero() {
		if !existing.CreateTime.IsZero() && ut.Before(existing.CreateTime) {
			return lro.Operation{}, s.invalidOperationError("Operation update time must not precede create time.")
		}
		nextUpdate = ut
	}

	metaTypeURL, metaData := splitPayload(metadata)
	updated, err := scanOperationRow(tx.QueryRow(ctx, s.updateMetadataSQL, metaTypeURL, metaData, nextUpdate, name))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return lro.Operation{}, s.operationDoneError(name)
		}
		return lro.Operation{}, s.mapper.Map(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return lro.Operation{}, s.mapper.Map(err)
	}
	committed = true
	return updated, nil
}

// Complete atomically marks an active operation as done with either
// req.Response or req.Error, optionally updating metadata and timestamps.
func (s *LROStore) Complete(ctx context.Context, req lro.CompleteRequest) (lro.Operation, error) {
	if err := s.checkContext(ctx); err != nil {
		return lro.Operation{}, err
	}
	if err := s.validateCompleteRequest(req); err != nil {
		return lro.Operation{}, err
	}

	ut := normalizeUTC(req.UpdateTime)
	et := normalizeUTC(req.ExpireTime)
	errJSON, err := marshalOptionalStatusError(req.Error)
	if err != nil {
		return lro.Operation{}, s.mapper.Map(err)
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return lro.Operation{}, s.mapper.Map(err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(context.WithoutCancel(ctx))
		}
	}()

	existing, err := scanOperationRow(tx.QueryRow(ctx, s.getForUpdateSQL, req.Name))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return lro.Operation{}, s.notFoundError(req.Name)
		}
		return lro.Operation{}, s.mapper.Map(err)
	}
	if existing.Done {
		return lro.Operation{}, s.operationDoneError(req.Name)
	}
	if err := s.validateTransitionTimes(existing.CreateTime, ut, et); err != nil {
		return lro.Operation{}, err
	}

	nextMeta := existing.Metadata
	if req.Metadata != nil {
		nextMeta = req.Metadata
	}
	nextUpdate := existing.UpdateTime
	if !ut.IsZero() {
		nextUpdate = ut
	}
	nextExpire := existing.ExpireTime
	if !et.IsZero() {
		nextExpire = et
	}

	metaTypeURL, metaData := splitPayload(nextMeta)
	respTypeURL, respData := splitPayload(req.Response)
	var expArg *time.Time
	if !nextExpire.IsZero() {
		expArg = new(nextExpire)
	}

	completed, err := scanOperationRow(tx.QueryRow(
		ctx,
		s.completeSQL,
		metaTypeURL,
		metaData,
		respTypeURL,
		respData,
		errJSON,
		nextUpdate,
		expArg,
		req.Name,
	))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return lro.Operation{}, s.operationDoneError(req.Name)
		}
		return lro.Operation{}, s.mapper.Map(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return lro.Operation{}, s.mapper.Map(err)
	}
	committed = true
	return completed, nil
}

// Cancel marks an active operation as cooperatively cancelled without marking
// it done. Already-done operations are returned unchanged; missing operations
// fail with [lro.ErrNotFound].
func (s *LROStore) Cancel(ctx context.Context, name string, updateTime time.Time) (lro.Operation, error) {
	if err := s.checkContext(ctx); err != nil {
		return lro.Operation{}, err
	}
	ut := normalizeUTC(updateTime)

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return lro.Operation{}, s.mapper.Map(err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(context.WithoutCancel(ctx))
		}
	}()

	existing, err := scanOperationRow(tx.QueryRow(ctx, s.getForUpdateSQL, name))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return lro.Operation{}, s.notFoundError(name)
		}
		return lro.Operation{}, s.mapper.Map(err)
	}
	if existing.Done {
		return existing, nil
	}

	nextUpdate := existing.UpdateTime
	if !ut.IsZero() {
		if !existing.CreateTime.IsZero() && ut.Before(existing.CreateTime) {
			return lro.Operation{}, s.invalidOperationError("Operation update time must not precede create time.")
		}
		nextUpdate = ut
	}

	cancelled, err := scanOperationRow(tx.QueryRow(ctx, s.cancelSQL, nextUpdate, name))
	if errors.Is(err, pgx.ErrNoRows) {
		return existing, nil
	}
	if err != nil {
		return lro.Operation{}, s.mapper.Map(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return lro.Operation{}, s.mapper.Map(err)
	}
	committed = true
	return cancelled, nil
}

// Delete removes the operation record identified by name, or fails with
// [lro.ErrNotFound].
func (s *LROStore) Delete(ctx context.Context, name string) error {
	if err := s.checkContext(ctx); err != nil {
		return err
	}
	tag, err := s.db.Exec(ctx, s.deleteSQL, name)
	if err != nil {
		return s.mapper.Map(err)
	}
	if tag.RowsAffected() == 0 {
		return s.notFoundError(name)
	}
	return nil
}

// List returns defensive copies of operations matching req ordered by
// (create_time DESC, name DESC), resuming strictly after req.After when
// provided and truncated to req.Limit when positive.
func (s *LROStore) List(ctx context.Context, req lro.StoreListRequest) ([]lro.Operation, error) {
	if err := s.checkContext(ctx); err != nil {
		return nil, err
	}
	if req.Limit < 0 {
		return nil, fmt.Errorf("%w: list limit must not be negative", lro.ErrInvalidOption)
	}

	afterTime, afterName, hasAfter, err := extractLROListCursor(req.After)
	if err != nil {
		return nil, err
	}

	frag := s.buildListQuery(req, hasAfter, afterTime, afterName)

	rows, err := s.db.Query(ctx, frag.SQL, frag.Args...)
	if err != nil {
		return nil, s.mapper.Map(err)
	}
	defer rows.Close()

	var ops []lro.Operation
	for rows.Next() {
		op, err := scanOperationRow(rows)
		if err != nil {
			return nil, s.mapper.Map(err)
		}
		ops = append(ops, op)
	}
	if err := rows.Err(); err != nil {
		return nil, s.mapper.Map(err)
	}
	return ops, nil
}

// DeleteExpired removes all stored operations whose expire_time is non-null and
// at or before cutoff (defaulting to current UTC time when before is zero),
// returning the number of removed operations.
func (s *LROStore) DeleteExpired(ctx context.Context, before time.Time) (int, error) {
	if err := s.checkContext(ctx); err != nil {
		return 0, err
	}
	cutoff := normalizeUTC(before)
	if cutoff.IsZero() {
		cutoff = time.Now().UTC().Round(0)
	}
	tag, err := s.db.Exec(ctx, s.deleteExpiredSQL, cutoff)
	if err != nil {
		return 0, s.mapper.Map(err)
	}
	return clampRowsAffected(tag.RowsAffected()), nil
}

func (s *LROStore) checkContext(ctx context.Context) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("%w: %w: nil or uninitialized LRO store", ErrInvalidOption, lro.ErrInvalidOption)
	}
	if ctx == nil {
		return fmt.Errorf("%w: %w: context must not be nil", ErrInvalidOption, lro.ErrInvalidOption)
	}
	return ctx.Err()
}

func (s *LROStore) validateCompleteRequest(req lro.CompleteRequest) error {
	if (req.Response != nil) == (req.Error != nil) {
		return s.invalidOperationError("Complete request must specify exactly one of response or error.")
	}
	if req.Response != nil {
		if err := req.Response.Validate(); err != nil {
			return err
		}
	}
	if req.Error != nil && !req.Error.Code().IsError() {
		return s.invalidOperationError("Operation error must have a non-OK canonical status code.")
	}
	if req.Metadata != nil {
		return req.Metadata.Validate()
	}
	return nil
}

func (s *LROStore) validateTransitionTimes(createTime, updateTime, expireTime time.Time) error {
	if createTime.IsZero() {
		return nil
	}
	if !updateTime.IsZero() && updateTime.Before(createTime) {
		return s.invalidOperationError("Operation update time must not precede create time.")
	}
	if !expireTime.IsZero() && expireTime.Before(createTime) {
		return s.invalidOperationError("Operation expire time must not precede create time.")
	}
	return nil
}

func (s *LROStore) buildListQuery(
	req lro.StoreListRequest,
	hasAfter bool,
	afterTime time.Time,
	afterName string,
) postgres.Clause {
	var sql strings.Builder
	sql.Grow(288)
	var args []any
	addArg := func(v any) {
		args = append(args, v)
		sql.WriteByte('$')
		sql.WriteString(strconv.Itoa(len(args)))
	}

	sql.WriteString(`SELECT "name", "target", "metadata_type_url", "metadata_data", "done", "response_type_url", "response_data", "error_json", "cancelled", "create_time", "update_time", "expire_time" FROM `)
	sql.WriteString(s.table.SQL())

	condCount := 0
	writeCond := func() {
		if condCount == 0 {
			sql.WriteString(" WHERE ")
		} else {
			sql.WriteString(" AND ")
		}
		condCount++
	}

	if !req.AllParents {
		writeCond()
		sql.WriteString(`"parent" = `)
		addArg(req.Parent)
	}
	if req.Target != "" {
		writeCond()
		sql.WriteString(`"target" = `)
		addArg(req.Target)
		sql.WriteString(` AND "target" <> ''`)
	}
	if req.ActiveOnly {
		writeCond()
		sql.WriteString(`NOT "done"`)
	}
	if hasAfter {
		writeCond()
		sql.WriteString(`("create_time", "name") < (`)
		addArg(afterTime)
		sql.WriteString(", ")
		addArg(afterName)
		sql.WriteByte(')')
	}

	sql.WriteString(` ORDER BY "create_time" DESC, "name" DESC`)
	if req.Limit > 0 {
		sql.WriteString(" LIMIT ")
		addArg(req.Limit)
	}
	return postgres.Clause{SQL: sql.String(), Args: args}
}

func (s *LROStore) notFoundError(name string) *aipstatus.Error {
	return aipstatus.MustNew(
		aipstatus.CodeNotFound,
		fmt.Sprintf("Operation %q was not found.", name),
		aipstatus.ErrorInfo{
			Reason:   lro.ReasonOperationNotFound,
			Domain:   s.mapper.effectiveDomain(),
			Metadata: map[string]string{"operation": name},
		},
		aipstatus.Options{Cause: lro.ErrNotFound},
	)
}

func (s *LROStore) alreadyExistsError(name string, cause error) *aipstatus.Error {
	return aipstatus.MustNew(
		aipstatus.CodeAlreadyExists,
		fmt.Sprintf("Operation %q already exists.", name),
		aipstatus.ErrorInfo{
			Reason:   lro.ReasonOperationAlreadyExists,
			Domain:   s.mapper.effectiveDomain(),
			Metadata: map[string]string{"operation": name},
		},
		aipstatus.Options{Cause: errors.Join(lro.ErrAlreadyExists, cause)},
	)
}

func (s *LROStore) parallelOperationError(target, existingName string) *aipstatus.Error {
	return aipstatus.MustNew(
		aipstatus.CodeAborted,
		fmt.Sprintf("An operation is already in progress for target %q.", target),
		aipstatus.ErrorInfo{
			Reason: lro.ReasonParallelOperation,
			Domain: s.mapper.effectiveDomain(),
			Metadata: map[string]string{
				"target":    target,
				"operation": existingName,
			},
		},
		aipstatus.Options{Cause: lro.ErrParallelOperation},
	)
}

func (s *LROStore) operationDoneError(name string) *aipstatus.Error {
	return aipstatus.MustNew(
		aipstatus.CodeFailedPrecondition,
		fmt.Sprintf("Operation %q is already done.", name),
		aipstatus.ErrorInfo{
			Reason:   lro.ReasonOperationDone,
			Domain:   s.mapper.effectiveDomain(),
			Metadata: map[string]string{"operation": name},
		},
		aipstatus.Options{Cause: lro.ErrOperationDone},
	)
}

func (s *LROStore) invalidOperationError(msg string) *aipstatus.Error {
	return aipstatus.MustNew(
		aipstatus.CodeInvalidArgument,
		msg,
		aipstatus.ErrorInfo{
			Reason: lro.ReasonInvalidOperation,
			Domain: s.mapper.effectiveDomain(),
		},
		aipstatus.Options{Cause: lro.ErrInvalidOperation},
	)
}

func extractLROListCursor(cursor *pagination.Cursor) (time.Time, string, bool, error) {
	if cursor == nil || cursor.IsZero() {
		return time.Time{}, "", false, nil
	}
	if cursor.Offset != 0 || cursor.RemainingSkip != 0 || len(cursor.Keys) != 2 {
		return time.Time{}, "", false, fmt.Errorf("%w: list cursor must contain 2 key values", lro.ErrInvalidOption)
	}
	afterTime, okTime := cursor.Keys[0].AsTime()
	afterName, okName := cursor.Keys[1].AsString()
	if !okTime || !okName {
		return time.Time{}, "", false, fmt.Errorf("%w: list cursor keys must be [time, string]", lro.ErrInvalidOption)
	}
	return normalizeUTC(afterTime), afterName, true, nil
}

func scanOperationRow(row pgx.Row) (lro.Operation, error) {
	var (
		name        string
		target      string
		metaTypeURL *string
		metaData    []byte
		done        bool
		respTypeURL *string
		respData    []byte
		errorJSON   []byte
		cancelled   bool
		createTime  time.Time
		updateTime  time.Time
		expireTime  *time.Time
	)
	if err := row.Scan(
		&name,
		&target,
		&metaTypeURL,
		&metaData,
		&done,
		&respTypeURL,
		&respData,
		&errorJSON,
		&cancelled,
		&createTime,
		&updateTime,
		&expireTime,
	); err != nil {
		return lro.Operation{}, err
	}

	op := lro.Operation{
		Name:       name,
		Target:     target,
		Done:       done,
		Cancelled:  cancelled,
		CreateTime: normalizeUTC(createTime),
		UpdateTime: normalizeUTC(updateTime),
	}
	if metaTypeURL != nil {
		op.Metadata = &lro.Payload{
			TypeURL: *metaTypeURL,
			Data:    slices.Clone(metaData),
		}
	}
	if respTypeURL != nil {
		op.Response = &lro.Payload{
			TypeURL: *respTypeURL,
			Data:    slices.Clone(respData),
		}
	}
	if len(errorJSON) > 0 {
		statusErr, err := unmarshalStatusError(errorJSON)
		if err != nil {
			return lro.Operation{}, err
		}
		op.Error = statusErr
	}
	if expireTime != nil {
		op.ExpireTime = normalizeUTC(*expireTime)
	}
	return op, nil
}

func splitPayload(p *lro.Payload) (*string, []byte) {
	if p == nil {
		return nil, nil
	}
	return new(p.TypeURL), slices.Clone(p.Data)
}

func isUniqueViolation(err error) bool {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	return ok && pgErr.Code == "23505"
}

func targetAdvisoryLockKey(tableSQL, target string) int64 {
	sum := sha256.Sum256([]byte(tableSQL + "\x00" + target))
	return int64(sum[0]&0x7f)<<56 |
		int64(sum[1])<<48 |
		int64(sum[2])<<40 |
		int64(sum[3])<<32 |
		int64(sum[4])<<24 |
		int64(sum[5])<<16 |
		int64(sum[6])<<8 |
		int64(sum[7])
}

func clampRowsAffected(n int64) int {
	if n <= 0 {
		return 0
	}
	if n > math.MaxInt {
		return math.MaxInt
	}
	return int(n)
}

type statusErrorJSON struct {
	Code                int32                          `json:"code"`
	Message             string                         `json:"message"`
	Reason              string                         `json:"reason"`
	Domain              string                         `json:"domain"`
	Metadata            map[string]string              `json:"metadata,omitempty"`
	BadRequest          *aipstatus.BadRequest          `json:"bad_request,omitempty"`
	PreconditionFailure *aipstatus.PreconditionFailure `json:"precondition_failure,omitempty"`
	QuotaFailure        *aipstatus.QuotaFailure        `json:"quota_failure,omitempty"`
	ResourceInfo        *aipstatus.ResourceInfo        `json:"resource_info,omitempty"`
	RetryDelayNanos     *int64                         `json:"retry_delay_nanos,omitempty"`
	LocalizedMessage    *aipstatus.LocalizedMessage    `json:"localized_message,omitempty"`
	Help                *aipstatus.Help                `json:"help,omitempty"`
	DebugInfo           *aipstatus.DebugInfo           `json:"debug_info,omitempty"`
	RequestInfo         *aipstatus.RequestInfo         `json:"request_info,omitempty"`
}

func marshalOptionalStatusError(statusErr *aipstatus.Error) ([]byte, error) {
	if statusErr == nil {
		return nil, nil
	}
	return marshalStatusError(statusErr)
}

func marshalStatusError(statusErr *aipstatus.Error) ([]byte, error) {
	info := statusErr.ErrorInfo()
	dto := statusErrorJSON{
		Code:     int32(statusErr.Code()),
		Message:  statusErr.Message(),
		Reason:   info.Reason,
		Domain:   info.Domain,
		Metadata: info.Metadata,
	}
	for d := range statusErr.Details() {
		populateStatusErrorJSONDetail(&dto, d)
	}
	return json.Marshal(dto)
}

func populateStatusErrorJSONDetail(dto *statusErrorJSON, d aipstatus.Detail) {
	switch v := d.(type) {
	case aipstatus.ErrorInfo:
	case aipstatus.BadRequest:
		dto.BadRequest = &v
	case aipstatus.PreconditionFailure:
		dto.PreconditionFailure = &v
	case aipstatus.QuotaFailure:
		dto.QuotaFailure = &v
	case aipstatus.ResourceInfo:
		dto.ResourceInfo = &v
	case aipstatus.RetryInfo:
		dto.RetryDelayNanos = new(int64(v.RetryDelay))
	case aipstatus.LocalizedMessage:
		dto.LocalizedMessage = &v
	case aipstatus.Help:
		dto.Help = &v
	case aipstatus.DebugInfo:
		dto.DebugInfo = &v
	case aipstatus.RequestInfo:
		dto.RequestInfo = &v
	}
}

func unmarshalStatusError(raw []byte) (*aipstatus.Error, error) {
	var dto statusErrorJSON
	if err := json.Unmarshal(raw, &dto); err != nil {
		return nil, fmt.Errorf("aippgx: decode stored operation error: %w", err)
	}

	details := collectStatusErrorDetails(&dto)
	info := aipstatus.ErrorInfo{
		Reason:   dto.Reason,
		Domain:   dto.Domain,
		Metadata: dto.Metadata,
	}
	statusErr, err := aipstatus.New(aipstatus.Code(dto.Code), dto.Message, info, aipstatus.Options{
		Details:                            details,
		AllowEmptyMessage:                  true,
		SkipFieldViolationReasonValidation: true,
	})
	if err != nil {
		return nil, fmt.Errorf("aippgx: reconstruct stored operation error: %w", err)
	}
	return statusErr, nil
}

func collectStatusErrorDetails(dto *statusErrorJSON) []aipstatus.Detail {
	var details []aipstatus.Detail
	if dto.BadRequest != nil {
		details = append(details, *dto.BadRequest)
	}
	if dto.PreconditionFailure != nil {
		details = append(details, *dto.PreconditionFailure)
	}
	if dto.QuotaFailure != nil {
		details = append(details, *dto.QuotaFailure)
	}
	if dto.ResourceInfo != nil {
		details = append(details, *dto.ResourceInfo)
	}
	if dto.RetryDelayNanos != nil {
		details = append(details, aipstatus.RetryInfo{RetryDelay: time.Duration(*dto.RetryDelayNanos)})
	}
	if dto.LocalizedMessage != nil {
		details = append(details, *dto.LocalizedMessage)
	}
	if dto.Help != nil {
		details = append(details, *dto.Help)
	}
	if dto.DebugInfo != nil {
		details = append(details, *dto.DebugInfo)
	}
	if dto.RequestInfo != nil {
		details = append(details, *dto.RequestInfo)
	}
	return details
}

func buildLROInsertSQL(tableSQL string) string {
	var b strings.Builder
	b.Grow(288)
	b.WriteString("INSERT INTO ")
	b.WriteString(tableSQL)
	b.WriteString(` ("name", "parent", "target", "metadata_type_url", "metadata_data", "done", "response_type_url", "response_data", "error_json", "cancelled", "create_time", "update_time", "expire_time") `)
	b.WriteString("VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)")
	return b.String()
}

func buildLROGetSQL(tableSQL string, forUpdate bool) string {
	var b strings.Builder
	b.Grow(256)
	b.WriteString(`SELECT "name", "target", "metadata_type_url", "metadata_data", "done", "response_type_url", "response_data", "error_json", "cancelled", "create_time", "update_time", "expire_time" FROM `)
	b.WriteString(tableSQL)
	b.WriteString(` WHERE "name" = $1`)
	if forUpdate {
		b.WriteString(" FOR UPDATE")
	}
	return b.String()
}

func buildLROFindActiveTargetSQL(tableSQL string) string {
	var b strings.Builder
	b.Grow(192)
	b.WriteString(`SELECT "name" FROM `)
	b.WriteString(tableSQL)
	b.WriteString(` WHERE "target" = $1 AND "target" <> '' AND NOT "done" AND "name" <> $2 ORDER BY "create_time" DESC, "name" DESC LIMIT 1`)
	return b.String()
}

func buildLROListActiveTargetForUpdateSQL(tableSQL string) string {
	var b strings.Builder
	b.Grow(192)
	b.WriteString(`SELECT "name", "create_time" FROM `)
	b.WriteString(tableSQL)
	b.WriteString(` WHERE "target" = $1 AND "target" <> '' AND NOT "done" AND "name" <> $2 ORDER BY "name" ASC FOR UPDATE`)
	return b.String()
}

func buildLROPreemptActiveSQL(tableSQL string) string {
	var b strings.Builder
	b.Grow(320)
	b.WriteString("UPDATE ")
	b.WriteString(tableSQL)
	b.WriteString(` SET "done" = TRUE, "response_type_url" = NULL, "response_data" = NULL, "error_json" = $1, `)
	b.WriteString(`"update_time" = CASE WHEN $2::timestamptz IS NOT NULL AND "update_time" < $2::timestamptz THEN $2::timestamptz ELSE "update_time" END, `)
	b.WriteString(`"expire_time" = COALESCE($3::timestamptz, "expire_time") `)
	b.WriteString(`WHERE "name" = ANY($4::text[]) AND NOT "done"`)
	return b.String()
}

func buildLROUpdateMetadataSQL(tableSQL string) string {
	var b strings.Builder
	b.Grow(320)
	b.WriteString("UPDATE ")
	b.WriteString(tableSQL)
	b.WriteString(` SET "metadata_type_url" = $1, "metadata_data" = $2, "update_time" = $3 WHERE "name" = $4 AND NOT "done" `)
	b.WriteString(`RETURNING "name", "target", "metadata_type_url", "metadata_data", "done", "response_type_url", "response_data", "error_json", "cancelled", "create_time", "update_time", "expire_time"`)
	return b.String()
}

func buildLROCompleteSQL(tableSQL string) string {
	var b strings.Builder
	b.Grow(384)
	b.WriteString("UPDATE ")
	b.WriteString(tableSQL)
	b.WriteString(` SET "done" = TRUE, "metadata_type_url" = $1, "metadata_data" = $2, "response_type_url" = $3, "response_data" = $4, "error_json" = $5, "update_time" = $6, "expire_time" = $7 `)
	b.WriteString(`WHERE "name" = $8 AND NOT "done" `)
	b.WriteString(`RETURNING "name", "target", "metadata_type_url", "metadata_data", "done", "response_type_url", "response_data", "error_json", "cancelled", "create_time", "update_time", "expire_time"`)
	return b.String()
}

func buildLROCancelSQL(tableSQL string) string {
	var b strings.Builder
	b.Grow(320)
	b.WriteString("UPDATE ")
	b.WriteString(tableSQL)
	b.WriteString(` SET "cancelled" = TRUE, "update_time" = $1 WHERE "name" = $2 AND NOT "done" `)
	b.WriteString(`RETURNING "name", "target", "metadata_type_url", "metadata_data", "done", "response_type_url", "response_data", "error_json", "cancelled", "create_time", "update_time", "expire_time"`)
	return b.String()
}

func buildLRODeleteSQL(tableSQL string) string {
	var b strings.Builder
	b.Grow(96)
	b.WriteString("DELETE FROM ")
	b.WriteString(tableSQL)
	b.WriteString(` WHERE "name" = $1`)
	return b.String()
}

func buildLRODeleteExpiredSQL(tableSQL string) string {
	var b strings.Builder
	b.Grow(128)
	b.WriteString("DELETE FROM ")
	b.WriteString(tableSQL)
	b.WriteString(` WHERE "expire_time" IS NOT NULL AND "expire_time" <= $1`)
	return b.String()
}
