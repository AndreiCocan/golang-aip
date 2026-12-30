package postgres

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/AndreiCocan/golang-aip/etag"
	corelifecycle "github.com/AndreiCocan/golang-aip/lifecycle"
)

// SoftDeleteFieldOptions configures the delete-time field name for soft-delete
// visibility helpers.
type SoftDeleteFieldOptions struct {
	DeleteTimeField string
}

// PurgeDueOptions configures [Table.PurgeDueWhere].
type PurgeDueOptions struct {
	Offset         int
	PurgeTimeField string
}

// ExpireWhereOptions configures [Table.NotExpiredWhere] and [Table.ExpiredWhere].
type ExpireWhereOptions struct {
	Offset          int
	ExpireTimeField string
}

// DeleteOptions configures [Table.Delete].
type DeleteOptions struct {
	Offset       int
	ETag         etag.ETag
	Where        []Clause
	Returning    []string
	ReturningAll bool
}

// SoftDeleteOptions configures [Table.SoftDelete].
type SoftDeleteOptions struct {
	Offset          int
	DeleteTimeField string
	PurgeTimeField  string
	ETag            etag.ETag
	NewETag         etag.ETag
	Set             map[string]any
	Where           []Clause
	Returning       []string
	ReturningAll    bool
}

// UndeleteOptions configures [Table.Undelete].
type UndeleteOptions struct {
	Offset           int
	DeleteTimeField  string
	PurgeTimeField   string
	NotPastPurgeTime time.Time
	ETag             etag.ETag
	NewETag          etag.ETag
	Set              map[string]any
	Where            []Clause
	Returning        []string
	ReturningAll     bool
}

// ExpungeOptions configures [Table.Expunge].
type ExpungeOptions struct {
	Offset             int
	DeleteTimeField    string
	RequireSoftDeleted bool
	ETag               etag.ETag
	Where              []Clause
	Returning          []string
	ReturningAll       bool
}

// ExpungeDueOptions configures [Table.ExpungeDue].
type ExpungeDueOptions struct {
	Offset         int
	PurgeTimeField string
	BatchSize      int
	SkipLocked     bool
	Where          []Clause
	Returning      []string
	ReturningAll   bool
}

// DeleteExpiredOptions configures [Table.DeleteExpired].
type DeleteExpiredOptions struct {
	Offset          int
	ExpireTimeField string
	BatchSize       int
	SkipLocked      bool
	Where           []Clause
	Returning       []string
	ReturningAll    bool
}

// PurgePreviewOptions configures [Table.PurgePreview].
type PurgePreviewOptions struct {
	Offset             int
	AllowPurgeAll      bool
	MaxSampleSize      int
	SampleColumns      []string
	SampleOrder        Clause
	DisableSampleOrder bool
	Where              []Clause
}

// PurgeDeleteOptions configures [Table.PurgeDelete].
type PurgeDeleteOptions struct {
	Offset        int
	AllowPurgeAll bool
	BatchSize     int
	SkipLocked    bool
	Where         []Clause
	Returning     []string
	ReturningAll  bool
}

// PurgePreviewQueries holds the count and sample preview statements returned
// by [Table.PurgePreview].
type PurgePreviewQueries struct {
	Count  Clause
	Sample Clause
}

// NotDeletedSQL returns a SQL predicate selecting active rows whose delete-time
// column is NULL.
func (t *Table) NotDeletedSQL(opts ...SoftDeleteFieldOptions) (string, error) {
	if t == nil {
		return "", fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	opt, err := singleOption(opts, "SoftDeleteFieldOptions")
	if err != nil {
		return "", err
	}
	delCol, err := requireTableColumn(t, defaultField(opt.DeleteTimeField, DefaultDeleteTimeField))
	if err != nil {
		return "", err
	}
	return delCol.SQL() + " IS NULL", nil
}

// DeletedSQL returns a SQL predicate selecting soft-deleted rows whose
// delete-time column is NOT NULL.
func (t *Table) DeletedSQL(opts ...SoftDeleteFieldOptions) (string, error) {
	if t == nil {
		return "", fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	opt, err := singleOption(opts, "SoftDeleteFieldOptions")
	if err != nil {
		return "", err
	}
	delCol, err := requireTableColumn(t, defaultField(opt.DeleteTimeField, DefaultDeleteTimeField))
	if err != nil {
		return "", err
	}
	return delCol.SQL() + " IS NOT NULL", nil
}

// VisibilitySQL returns the soft-delete visibility predicate for vis, or an
// empty string when vis includes soft-deleted resources.
func (t *Table) VisibilitySQL(vis corelifecycle.Visibility, opts ...SoftDeleteFieldOptions) (string, error) {
	if t == nil {
		return "", fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	if !vis.Valid() {
		return "", fmt.Errorf("%w: invalid visibility %v", ErrInvalidState, vis)
	}
	opt, err := singleOption(opts, "SoftDeleteFieldOptions")
	if err != nil {
		return "", err
	}
	delCol, err := requireTableColumn(t, defaultField(opt.DeleteTimeField, DefaultDeleteTimeField))
	if err != nil {
		return "", err
	}
	if vis == corelifecycle.VisibilityIncludeDeleted {
		return "", nil
	}
	return delCol.SQL() + " IS NULL", nil
}

// PurgeDueWhere compiles a WHERE predicate matching rows whose purge time is
// set and at or before now (normalized to UTC).
func (t *Table) PurgeDueWhere(now time.Time, opts ...PurgeDueOptions) (Clause, error) {
	if t == nil {
		return Clause{}, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	if now.IsZero() {
		return Clause{}, fmt.Errorf("%w: reference time must not be zero", ErrInvalidTimestamp)
	}
	opt, err := singleOption(opts, "PurgeDueOptions")
	if err != nil {
		return Clause{}, err
	}
	offset, err := normalizeOffset(opt.Offset)
	if err != nil {
		return Clause{}, err
	}
	purgeCol, err := requireTableColumn(t, defaultField(opt.PurgeTimeField, DefaultPurgeTimeField))
	if err != nil {
		return Clause{}, err
	}
	b, err := newSQLBuilder(offset)
	if err != nil {
		return Clause{}, err
	}
	b.writeColumn(purgeCol)
	b.writeSQL(" IS NOT NULL AND ")
	b.writeColumn(purgeCol)
	b.writeSQL(" <= ")
	b.writeArg(now.UTC())
	return b.build()
}

// NotExpiredWhere compiles a WHERE predicate matching rows whose expiration
// time is NULL or strictly after now (normalized to UTC).
func (t *Table) NotExpiredWhere(now time.Time, opts ...ExpireWhereOptions) (Clause, error) {
	if t == nil {
		return Clause{}, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	if now.IsZero() {
		return Clause{}, fmt.Errorf("%w: reference time must not be zero", ErrInvalidTimestamp)
	}
	opt, err := singleOption(opts, "ExpireWhereOptions")
	if err != nil {
		return Clause{}, err
	}
	offset, err := normalizeOffset(opt.Offset)
	if err != nil {
		return Clause{}, err
	}
	expCol, err := requireTableColumn(t, defaultField(opt.ExpireTimeField, DefaultExpireTimeField))
	if err != nil {
		return Clause{}, err
	}
	b, err := newSQLBuilder(offset)
	if err != nil {
		return Clause{}, err
	}
	b.writeByte('(')
	b.writeColumn(expCol)
	b.writeSQL(" IS NULL OR ")
	b.writeColumn(expCol)
	b.writeSQL(" > ")
	b.writeArg(now.UTC())
	b.writeByte(')')
	return b.build()
}

// ExpiredWhere compiles a WHERE predicate matching rows whose expiration time
// is set and at or before now (normalized to UTC).
func (t *Table) ExpiredWhere(now time.Time, opts ...ExpireWhereOptions) (Clause, error) {
	if t == nil {
		return Clause{}, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	if now.IsZero() {
		return Clause{}, fmt.Errorf("%w: reference time must not be zero", ErrInvalidTimestamp)
	}
	opt, err := singleOption(opts, "ExpireWhereOptions")
	if err != nil {
		return Clause{}, err
	}
	offset, err := normalizeOffset(opt.Offset)
	if err != nil {
		return Clause{}, err
	}
	expCol, err := requireTableColumn(t, defaultField(opt.ExpireTimeField, DefaultExpireTimeField))
	if err != nil {
		return Clause{}, err
	}
	b, err := newSQLBuilder(offset)
	if err != nil {
		return Clause{}, err
	}
	b.writeColumn(expCol)
	b.writeSQL(" IS NOT NULL AND ")
	b.writeColumn(expCol)
	b.writeSQL(" <= ")
	b.writeArg(now.UTC())
	return b.build()
}

// Delete compiles a primary-key DELETE statement with optional ETag guard,
// extra WHERE predicates, and RETURNING clause.
func (t *Table) Delete(key []any, opts ...DeleteOptions) (Clause, error) {
	if t == nil {
		return Clause{}, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	opt, err := singleOption(opts, "DeleteOptions")
	if err != nil {
		return Clause{}, err
	}
	offset, err := normalizeOffset(opt.Offset)
	if err != nil {
		return Clause{}, err
	}
	if err := validateWhereClauses(opt.Where); err != nil {
		return Clause{}, err
	}
	pk, err := requirePrimaryKeyValues(t, key)
	if err != nil {
		return Clause{}, err
	}
	var etagCol *Column
	if !opt.ETag.IsZero() {
		etagCol, err = requireLifecycleETagColumn(t, false)
		if err != nil {
			return Clause{}, err
		}
	}
	retCols, err := resolveLifecycleReturning(t, opt.Returning, opt.ReturningAll)
	if err != nil {
		return Clause{}, err
	}

	b, err := newSQLBuilder(offset)
	if err != nil {
		return Clause{}, err
	}
	b.writeSQL("DELETE FROM ")
	b.writeTable(t.Ref())
	b.writeSQL(" WHERE ")
	writeKeyPredicate(b, pk, key)
	if !opt.ETag.IsZero() {
		b.writeSQL(" AND ")
		writeETagGuard(b, etagCol, opt.ETag, false, false)
	}
	hasWhere := true
	appendWhereClauses(b, &hasWhere, opt.Where)
	writeReturningClause(b, retCols, false)
	return b.build()
}

// SoftDelete compiles an UPDATE statement that marks an active row as
// soft-deleted by setting delete_time (and optional purge_time, new ETag, and
// extra column assignments) while guarding that delete_time IS NULL.
func (t *Table) SoftDelete(key []any, state corelifecycle.SoftDeleteState, opts ...SoftDeleteOptions) (Clause, error) {
	if t == nil {
		return Clause{}, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	opt, err := singleOption(opts, "SoftDeleteOptions")
	if err != nil {
		return Clause{}, err
	}
	offset, err := normalizeOffset(opt.Offset)
	if err != nil {
		return Clause{}, err
	}
	if err := validateWhereClauses(opt.Where); err != nil {
		return Clause{}, err
	}
	if !state.IsDeleted() {
		return Clause{}, fmt.Errorf("%w: soft-delete state must have non-zero delete time", ErrInvalidState)
	}
	if err := state.Validate(); err != nil {
		return Clause{}, fmt.Errorf("%w: %w", ErrInvalidState, err)
	}
	pk, err := requirePrimaryKeyValues(t, key)
	if err != nil {
		return Clause{}, err
	}
	delCol, err := requireWritableTableColumn(t, defaultField(opt.DeleteTimeField, DefaultDeleteTimeField))
	if err != nil {
		return Clause{}, err
	}
	purgeCol, hasPurgeCol, err := resolveOptionalPurgeColumn(t, opt.PurgeTimeField, !state.PurgeTime.IsZero())
	if err != nil {
		return Clause{}, err
	}
	if hasPurgeCol && purgeCol == delCol {
		return Clause{}, fmt.Errorf("%w: delete time and purge time must map to distinct columns", ErrInvalidOption)
	}

	hasETag := !opt.ETag.IsZero()
	hasNewETag := !opt.NewETag.IsZero()
	var etagCol *Column
	if hasETag || hasNewETag {
		etagCol, err = requireLifecycleETagColumn(t, hasNewETag)
		if err != nil {
			return Clause{}, err
		}
	}
	sets, err := resolveSoftDeleteSets(t, opt.Set, delCol, purgeCol, etagCol, hasPurgeCol, hasNewETag)
	if err != nil {
		return Clause{}, err
	}
	retCols, err := resolveLifecycleReturning(t, opt.Returning, opt.ReturningAll)
	if err != nil {
		return Clause{}, err
	}

	b, err := newSQLBuilder(offset)
	if err != nil {
		return Clause{}, err
	}
	b.writeSQL("UPDATE ")
	b.writeTable(t.Ref())
	b.writeSQL(" SET ")
	b.writeBareColumn(delCol)
	b.writeSQL(" = ")
	b.writeArg(state.DeleteTime.UTC())
	if hasPurgeCol {
		b.writeSQL(", ")
		b.writeBareColumn(purgeCol)
		if state.PurgeTime.IsZero() {
			b.writeSQL(" = NULL")
		} else {
			b.writeSQL(" = ")
			b.writeArg(state.PurgeTime.UTC())
		}
	}
	writeExtraLifecycleUpdates(b, hasNewETag, etagCol, opt.NewETag, sets)

	b.writeSQL(" WHERE ")
	writeKeyPredicate(b, pk, key)
	b.writeSQL(" AND ")
	b.writeColumn(delCol)
	b.writeSQL(" IS NULL")
	if hasETag {
		b.writeSQL(" AND ")
		writeETagGuard(b, etagCol, opt.ETag, false, false)
	}
	hasWhere := true
	appendWhereClauses(b, &hasWhere, opt.Where)
	writeReturningClause(b, retCols, false)
	return b.build()
}

// Undelete compiles an UPDATE statement that restores a soft-deleted row by
// clearing delete_time (and optional purge_time) while guarding that
// delete_time IS NOT NULL and optionally that purge_time has not passed.
func (t *Table) Undelete(key []any, opts ...UndeleteOptions) (Clause, error) {
	if t == nil {
		return Clause{}, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	opt, err := singleOption(opts, "UndeleteOptions")
	if err != nil {
		return Clause{}, err
	}
	offset, err := normalizeOffset(opt.Offset)
	if err != nil {
		return Clause{}, err
	}
	if err := validateWhereClauses(opt.Where); err != nil {
		return Clause{}, err
	}
	pk, err := requirePrimaryKeyValues(t, key)
	if err != nil {
		return Clause{}, err
	}
	delCol, err := requireWritableTableColumn(t, defaultField(opt.DeleteTimeField, DefaultDeleteTimeField))
	if err != nil {
		return Clause{}, err
	}
	hasNotPastPurge := !opt.NotPastPurgeTime.IsZero()
	purgeCol, hasPurgeCol, err := resolveOptionalPurgeColumn(t, opt.PurgeTimeField, hasNotPastPurge)
	if err != nil {
		return Clause{}, err
	}
	if hasPurgeCol && purgeCol == delCol {
		return Clause{}, fmt.Errorf("%w: delete time and purge time must map to distinct columns", ErrInvalidOption)
	}

	hasETag := !opt.ETag.IsZero()
	hasNewETag := !opt.NewETag.IsZero()
	var etagCol *Column
	if hasETag || hasNewETag {
		etagCol, err = requireLifecycleETagColumn(t, hasNewETag)
		if err != nil {
			return Clause{}, err
		}
	}
	sets, err := resolveSoftDeleteSets(t, opt.Set, delCol, purgeCol, etagCol, hasPurgeCol, hasNewETag)
	if err != nil {
		return Clause{}, err
	}
	retCols, err := resolveLifecycleReturning(t, opt.Returning, opt.ReturningAll)
	if err != nil {
		return Clause{}, err
	}

	b, err := newSQLBuilder(offset)
	if err != nil {
		return Clause{}, err
	}
	b.writeSQL("UPDATE ")
	b.writeTable(t.Ref())
	b.writeSQL(" SET ")
	b.writeBareColumn(delCol)
	b.writeSQL(" = NULL")
	if hasPurgeCol {
		b.writeSQL(", ")
		b.writeBareColumn(purgeCol)
		b.writeSQL(" = NULL")
	}
	writeExtraLifecycleUpdates(b, hasNewETag, etagCol, opt.NewETag, sets)

	b.writeSQL(" WHERE ")
	writeKeyPredicate(b, pk, key)
	b.writeSQL(" AND ")
	b.writeColumn(delCol)
	b.writeSQL(" IS NOT NULL")
	if hasNotPastPurge {
		b.writeSQL(" AND (")
		b.writeColumn(purgeCol)
		b.writeSQL(" IS NULL OR ")
		b.writeColumn(purgeCol)
		b.writeSQL(" > ")
		b.writeArg(opt.NotPastPurgeTime.UTC())
		b.writeByte(')')
	}
	if hasETag {
		b.writeSQL(" AND ")
		writeETagGuard(b, etagCol, opt.ETag, false, false)
	}
	hasWhere := true
	appendWhereClauses(b, &hasWhere, opt.Where)
	writeReturningClause(b, retCols, false)
	return b.build()
}

// Expunge compiles a hard DELETE statement by primary key with optional
// soft-deleted guard, ETag guard, extra WHERE predicates, and RETURNING clause.
func (t *Table) Expunge(key []any, opts ...ExpungeOptions) (Clause, error) {
	if t == nil {
		return Clause{}, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	opt, err := singleOption(opts, "ExpungeOptions")
	if err != nil {
		return Clause{}, err
	}
	offset, err := normalizeOffset(opt.Offset)
	if err != nil {
		return Clause{}, err
	}
	if err := validateWhereClauses(opt.Where); err != nil {
		return Clause{}, err
	}
	pk, err := requirePrimaryKeyValues(t, key)
	if err != nil {
		return Clause{}, err
	}
	var delCol *Column
	if opt.RequireSoftDeleted {
		delCol, err = requireTableColumn(t, defaultField(opt.DeleteTimeField, DefaultDeleteTimeField))
		if err != nil {
			return Clause{}, err
		}
	}
	var etagCol *Column
	if !opt.ETag.IsZero() {
		etagCol, err = requireLifecycleETagColumn(t, false)
		if err != nil {
			return Clause{}, err
		}
	}
	retCols, err := resolveLifecycleReturning(t, opt.Returning, opt.ReturningAll)
	if err != nil {
		return Clause{}, err
	}

	b, err := newSQLBuilder(offset)
	if err != nil {
		return Clause{}, err
	}
	b.writeSQL("DELETE FROM ")
	b.writeTable(t.Ref())
	b.writeSQL(" WHERE ")
	writeKeyPredicate(b, pk, key)
	if opt.RequireSoftDeleted {
		b.writeSQL(" AND ")
		b.writeColumn(delCol)
		b.writeSQL(" IS NOT NULL")
	}
	if !opt.ETag.IsZero() {
		b.writeSQL(" AND ")
		writeETagGuard(b, etagCol, opt.ETag, false, false)
	}
	hasWhere := true
	appendWhereClauses(b, &hasWhere, opt.Where)
	writeReturningClause(b, retCols, false)
	return b.build()
}

// ExpungeDue compiles a DELETE statement removing rows whose purge_time is at
// or before now. When [ExpungeDueOptions.BatchSize] is positive, it uses a
// partition-safe (ctid, tableoid) CTE with optional FOR UPDATE SKIP LOCKED.
func (t *Table) ExpungeDue(now time.Time, opts ...ExpungeDueOptions) (Clause, error) {
	if t == nil {
		return Clause{}, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	if now.IsZero() {
		return Clause{}, fmt.Errorf("%w: reference time must not be zero", ErrInvalidTimestamp)
	}
	opt, err := singleOption(opts, "ExpungeDueOptions")
	if err != nil {
		return Clause{}, err
	}
	offset, err := normalizeOffset(opt.Offset)
	if err != nil {
		return Clause{}, err
	}
	if err := validateBatchDeleteFlags(opt.BatchSize, opt.SkipLocked); err != nil {
		return Clause{}, err
	}
	if err := validateWhereClauses(opt.Where); err != nil {
		return Clause{}, err
	}
	purgeCol, err := requireTableColumn(t, defaultField(opt.PurgeTimeField, DefaultPurgeTimeField))
	if err != nil {
		return Clause{}, err
	}
	retCols, err := resolveLifecycleReturning(t, opt.Returning, opt.ReturningAll)
	if err != nil {
		return Clause{}, err
	}
	nowUTC := now.UTC()
	return writeBatchedDelete(t, offset, opt.BatchSize, opt.SkipLocked, opt.Where, retCols, func(b *sqlBuilder, hasWhere *bool) {
		b.writeSQL(" WHERE ")
		b.writeColumn(purgeCol)
		b.writeSQL(" IS NOT NULL AND ")
		b.writeColumn(purgeCol)
		b.writeSQL(" <= ")
		b.writeArg(nowUTC)
		*hasWhere = true
	})
}

// DeleteExpired compiles a DELETE statement removing rows whose expire_time is
// at or before now. When [DeleteExpiredOptions.BatchSize] is positive, it uses
// a partition-safe (ctid, tableoid) CTE with optional FOR UPDATE SKIP LOCKED.
func (t *Table) DeleteExpired(now time.Time, opts ...DeleteExpiredOptions) (Clause, error) {
	if t == nil {
		return Clause{}, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	if now.IsZero() {
		return Clause{}, fmt.Errorf("%w: reference time must not be zero", ErrInvalidTimestamp)
	}
	opt, err := singleOption(opts, "DeleteExpiredOptions")
	if err != nil {
		return Clause{}, err
	}
	offset, err := normalizeOffset(opt.Offset)
	if err != nil {
		return Clause{}, err
	}
	if err := validateBatchDeleteFlags(opt.BatchSize, opt.SkipLocked); err != nil {
		return Clause{}, err
	}
	if err := validateWhereClauses(opt.Where); err != nil {
		return Clause{}, err
	}
	expCol, err := requireTableColumn(t, defaultField(opt.ExpireTimeField, DefaultExpireTimeField))
	if err != nil {
		return Clause{}, err
	}
	retCols, err := resolveLifecycleReturning(t, opt.Returning, opt.ReturningAll)
	if err != nil {
		return Clause{}, err
	}
	nowUTC := now.UTC()
	return writeBatchedDelete(t, offset, opt.BatchSize, opt.SkipLocked, opt.Where, retCols, func(b *sqlBuilder, hasWhere *bool) {
		b.writeSQL(" WHERE ")
		b.writeColumn(expCol)
		b.writeSQL(" IS NOT NULL AND ")
		b.writeColumn(expCol)
		b.writeSQL(" <= ")
		b.writeArg(nowUTC)
		*hasWhere = true
	})
}

// PurgePreview compiles dry-run COUNT(*) and bounded sample SELECT queries for
// a bulk purge matching filterWhere.
// Returns [ErrEmptyFilter] when filterWhere is empty unless
// [PurgePreviewOptions.AllowPurgeAll] is true.
func (t *Table) PurgePreview(filterWhere Clause, opts ...PurgePreviewOptions) (PurgePreviewQueries, error) {
	if t == nil {
		return PurgePreviewQueries{}, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	opt, err := singleOption(opts, "PurgePreviewOptions")
	if err != nil {
		return PurgePreviewQueries{}, err
	}
	offset, err := normalizeOffset(opt.Offset)
	if err != nil {
		return PurgePreviewQueries{}, err
	}
	if opt.MaxSampleSize < 0 {
		return PurgePreviewQueries{}, fmt.Errorf("%w: max sample size must not be negative", ErrInvalidOption)
	}
	maxSample := opt.MaxSampleSize
	if maxSample == 0 {
		maxSample = corelifecycle.DefaultMaxPurgeSample
	}
	hasSampleOrder := !opt.SampleOrder.IsEmpty()
	if hasSampleOrder && opt.DisableSampleOrder {
		return PurgePreviewQueries{}, fmt.Errorf("%w: SampleOrder and DisableSampleOrder are mutually exclusive", ErrInvalidOption)
	}
	if err := validateWhereClauses(opt.Where); err != nil {
		return PurgePreviewQueries{}, err
	}
	hasFilter, err := validatePurgeFilter(filterWhere, opt.AllowPurgeAll)
	if err != nil {
		return PurgePreviewQueries{}, err
	}
	sampleCols, err := resolveSampleColumns(t, opt.SampleColumns)
	if err != nil {
		return PurgePreviewQueries{}, err
	}
	var orderClause Clause
	if hasSampleOrder {
		orderClause, err = stripOrderByPrefix(opt.SampleOrder)
		if err != nil {
			return PurgePreviewQueries{}, err
		}
	}

	countClause, err := buildPurgeCount(t, offset, opt.Where, filterWhere, hasFilter)
	if err != nil {
		return PurgePreviewQueries{}, err
	}
	sampleClause, err := buildPurgeSample(t, offset, maxSample, opt.Where, sampleCols, filterWhere, hasFilter, hasSampleOrder, orderClause, opt.DisableSampleOrder)
	if err != nil {
		return PurgePreviewQueries{}, err
	}
	return PurgePreviewQueries{
		Count:  countClause,
		Sample: sampleClause,
	}, nil
}

// PurgeDelete compiles a bulk DELETE statement matching filterWhere.
// Returns [ErrEmptyFilter] when filterWhere is empty unless
// [PurgeDeleteOptions.AllowPurgeAll] is true.
func (t *Table) PurgeDelete(filterWhere Clause, opts ...PurgeDeleteOptions) (Clause, error) {
	if t == nil {
		return Clause{}, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	opt, err := singleOption(opts, "PurgeDeleteOptions")
	if err != nil {
		return Clause{}, err
	}
	offset, err := normalizeOffset(opt.Offset)
	if err != nil {
		return Clause{}, err
	}
	if err := validateBatchDeleteFlags(opt.BatchSize, opt.SkipLocked); err != nil {
		return Clause{}, err
	}
	if err := validateWhereClauses(opt.Where); err != nil {
		return Clause{}, err
	}
	hasFilter, err := validatePurgeFilter(filterWhere, opt.AllowPurgeAll)
	if err != nil {
		return Clause{}, err
	}
	retCols, err := resolveLifecycleReturning(t, opt.Returning, opt.ReturningAll)
	if err != nil {
		return Clause{}, err
	}
	return writeBatchedDelete(t, offset, opt.BatchSize, opt.SkipLocked, opt.Where, retCols, func(b *sqlBuilder, hasWhere *bool) {
		if !hasFilter {
			return
		}
		b.writeSQL(" WHERE (")
		b.appendClause(filterWhere)
		b.writeByte(')')
		*hasWhere = true
	})
}

func defaultField(field, fallback string) string {
	if field != "" {
		return field
	}
	return fallback
}

func validateBatchDeleteFlags(batchSize int, skipLocked bool) error {
	if batchSize < 0 {
		return fmt.Errorf("%w: batch size must not be negative", ErrInvalidOption)
	}
	if skipLocked && batchSize == 0 {
		return fmt.Errorf("%w: SkipLocked requires positive BatchSize", ErrInvalidOption)
	}
	return nil
}

func validateWhereClauses(wheres []Clause) error {
	for _, w := range wheres {
		if w.IsEmpty() {
			continue
		}
		if strings.TrimSpace(w.SQL) == "" {
			return fmt.Errorf("%w: where predicate SQL must not be whitespace-only", ErrInvalidOption)
		}
	}
	return nil
}

func requireTableColumn(t *Table, fieldPath string) (*Column, error) {
	col, ok := t.Lookup(fieldPath)
	if !ok {
		return nil, fmt.Errorf("%w: field %q not found in table", ErrMissingColumn, fieldPath)
	}
	return col, nil
}

func requireWritableTableColumn(t *Table, fieldPath string) (*Column, error) {
	col, err := requireTableColumn(t, fieldPath)
	if err != nil {
		return nil, err
	}
	if col.IsExpression() {
		return nil, fmt.Errorf("%w: field %q is an expression column and cannot be assigned", ErrInvalidOption, fieldPath)
	}
	if col.IsPrimaryKey() {
		return nil, fmt.Errorf("%w: primary key field %q cannot be assigned", ErrInvalidOption, fieldPath)
	}
	return col, nil
}

func requirePrimaryKeyValues(t *Table, key []any) ([]*Column, error) {
	if !t.HasPrimaryKey() {
		return nil, ErrNoPrimaryKey
	}
	pk := make([]*Column, 0, t.PrimaryKeyLen())
	for col := range t.PrimaryKey() {
		pk = append(pk, col)
	}
	if len(key) != len(pk) {
		return nil, fmt.Errorf("%w: got %d key values, want %d", ErrInvalidKey, len(key), len(pk))
	}
	for i, v := range key {
		if v == nil {
			return nil, fmt.Errorf("%w: key value at index %d must not be nil", ErrInvalidKey, i)
		}
	}
	return pk, nil
}

func requireLifecycleETagColumn(t *Table, writable bool) (*Column, error) {
	col := t.ETagColumn()
	if col == nil {
		return nil, fmt.Errorf("%w: table has no ETag column", ErrNoETagColumn)
	}
	if writable && col.IsExpression() {
		return nil, fmt.Errorf("%w: ETag column %q is an expression column", ErrInvalidOption, col.FieldPath())
	}
	return col, nil
}

func resolveLifecycleReturning(t *Table, fieldPaths []string, returningAll bool) ([]*Column, error) {
	if len(fieldPaths) > 0 && returningAll {
		return nil, fmt.Errorf("%w: Returning and ReturningAll are mutually exclusive", ErrInvalidOption)
	}
	if len(fieldPaths) == 0 && !returningAll {
		return nil, nil
	}
	if returningAll {
		cols := make([]*Column, 0, t.Len())
		for col := range t.SelectableColumns() {
			cols = append(cols, col)
		}
		if len(cols) == 0 {
			return nil, fmt.Errorf("%w: table has no selectable columns for RETURNING", ErrMissingColumn)
		}
		return cols, nil
	}
	return resolveSelectableTableFields(t, fieldPaths, "returning")
}

func resolveSelectableTableFields(t *Table, fieldPaths []string, label string) ([]*Column, error) {
	cols := make([]*Column, 0, len(fieldPaths))
	seen := make(map[*Column]struct{}, len(fieldPaths))
	for _, fp := range fieldPaths {
		if fp == "" {
			return nil, fmt.Errorf("%w: %s field path must not be empty", ErrInvalidOption, label)
		}
		if rn, ok := t.lookupResourceName(fp); ok {
			if !rn.selectable {
				return nil, fmt.Errorf("%w: %s field %q is not selectable", ErrInvalidColumn, label, fp)
			}
			for _, v := range rn.vars {
				if !v.col.Selectable() {
					return nil, fmt.Errorf("%w: %s field %q column %q is not selectable", ErrInvalidColumn, label, fp, v.col.FieldPath())
				}
				if _, dup := seen[v.col]; !dup {
					seen[v.col] = struct{}{}
					cols = append(cols, v.col)
				}
			}
			continue
		}
		col, err := requireTableColumn(t, fp)
		if err != nil {
			return nil, err
		}
		if _, dup := seen[col]; dup {
			return nil, fmt.Errorf("%w: duplicate %s field path %q", ErrInvalidOption, label, fp)
		}
		if !col.Selectable() {
			return nil, fmt.Errorf("%w: %s field %q is not selectable", ErrInvalidColumn, label, fp)
		}
		seen[col] = struct{}{}
		cols = append(cols, col)
	}
	return cols, nil
}

type resolvedSet struct {
	col   *Column
	value any
}

func resolveSetMap(t *Table, sets map[string]any, reserved map[*Column]struct{}) ([]resolvedSet, error) {
	if len(sets) == 0 {
		return nil, nil
	}
	byCol := make(map[*Column]any, len(sets))
	for _, fp := range slices.Sorted(maps.Keys(sets)) {
		if fp == "" {
			return nil, fmt.Errorf("%w: set field path must not be empty", ErrInvalidOption)
		}
		col, err := requireTableColumn(t, fp)
		if err != nil {
			return nil, err
		}
		if col.IsExpression() {
			return nil, fmt.Errorf("%w: field %q is an expression column and cannot be assigned", ErrInvalidColumn, fp)
		}
		if col.IsPrimaryKey() {
			return nil, fmt.Errorf("%w: primary key field %q cannot be assigned", ErrInvalidColumn, fp)
		}
		if _, res := reserved[col]; res {
			return nil, fmt.Errorf("%w: field %q is already assigned by the operation", ErrInvalidOption, fp)
		}
		byCol[col] = normalizeArg(sets[fp])
	}
	out := make([]resolvedSet, 0, len(byCol))
	for col := range t.Columns() {
		if val, ok := byCol[col]; ok {
			out = append(out, resolvedSet{col: col, value: val})
		}
	}
	return out, nil
}

func resolveSoftDeleteSets(
	t *Table,
	sets map[string]any,
	delCol, purgeCol, etagCol *Column,
	hasPurgeCol, hasNewETag bool,
) ([]resolvedSet, error) {
	if len(sets) == 0 {
		return nil, nil
	}
	reserved := make(map[*Column]struct{}, 3)
	reserved[delCol] = struct{}{}
	if hasPurgeCol {
		reserved[purgeCol] = struct{}{}
	}
	if hasNewETag {
		reserved[etagCol] = struct{}{}
	}
	return resolveSetMap(t, sets, reserved)
}

func resolveOptionalPurgeColumn(t *Table, explicitField string, required bool) (*Column, bool, error) {
	field := defaultField(explicitField, DefaultPurgeTimeField)
	if required || explicitField != "" {
		col, err := requireWritableTableColumn(t, field)
		if err != nil {
			return nil, false, err
		}
		return col, true, nil
	}
	col, ok := t.Lookup(field)
	if !ok {
		return nil, false, nil
	}
	if col.IsExpression() || col.IsPrimaryKey() {
		return nil, false, fmt.Errorf("%w: purge time field %q cannot be assigned", ErrInvalidOption, field)
	}
	return col, true, nil
}

func writeExtraLifecycleUpdates(b *sqlBuilder, hasNewETag bool, etagCol *Column, newETag etag.ETag, sets []resolvedSet) {
	if hasNewETag {
		b.writeSQL(", ")
		b.writeBareColumn(etagCol)
		b.writeSQL(" = ")
		b.writeArg(newETag.String())
	}
	for _, s := range sets {
		b.writeSQL(", ")
		b.writeBareColumn(s.col)
		b.writeSQL(" = ")
		b.writeArg(s.value)
	}
}

func normalizeArg(v any) any {
	switch t := v.(type) {
	case time.Time:
		return t.UTC()
	case *time.Time:
		if t == nil {
			return nil
		}
		utc := t.UTC()
		return &utc
	default:
		return v
	}
}

func writeKeyPredicate(b *sqlBuilder, pk []*Column, key []any) {
	for i, col := range pk {
		if i > 0 {
			b.writeSQL(" AND ")
		}
		b.writeColumn(col)
		b.writeSQL(" = ")
		b.writeArg(normalizeArg(key[i]))
	}
}

func appendWhereClauses(b *sqlBuilder, hasWhere *bool, preds []Clause) {
	for _, pred := range preds {
		if pred.IsEmpty() {
			continue
		}
		if *hasWhere {
			b.writeSQL(" AND (")
		} else {
			b.writeSQL(" WHERE (")
			*hasWhere = true
		}
		b.appendClause(pred)
		b.writeByte(')')
	}
}

func writeReturningClause(b *sqlBuilder, cols []*Column, qualified bool) {
	if len(cols) == 0 {
		return
	}
	b.writeSQL(" RETURNING ")
	for i, col := range cols {
		if i > 0 {
			b.writeSQL(", ")
		}
		if qualified {
			b.writeQualifiedColumn(col)
		} else {
			b.writeColumn(col)
		}
	}
}

func writeBatchedDelete(
	t *Table,
	offset int,
	batchSize int,
	skipLocked bool,
	wheres []Clause,
	retCols []*Column,
	writeBasePred func(b *sqlBuilder, hasWhere *bool),
) (Clause, error) {
	b, err := newSQLBuilder(offset)
	if err != nil {
		return Clause{}, err
	}
	if batchSize == 0 {
		b.writeSQL("DELETE FROM ")
		b.writeTable(t.Ref())
		hasWhere := false
		if writeBasePred != nil {
			writeBasePred(b, &hasWhere)
		}
		appendWhereClauses(b, &hasWhere, wheres)
		writeReturningClause(b, retCols, false)
		return b.build()
	}

	qual := t.Ref().Qualifier()
	batchAlias := pickAlias("_batch", t)
	ctidAlias := pickAlias("_ctid", t, batchAlias.Raw())
	tableOIDAlias := pickAlias("_tableoid", t, batchAlias.Raw(), ctidAlias.Raw())

	b.writeSQL("WITH ")
	b.writeIdent(batchAlias)
	b.writeSQL(" AS (SELECT ")
	b.writeIdent(qual)
	b.writeSQL(".ctid AS ")
	b.writeIdent(ctidAlias)
	b.writeSQL(", ")
	b.writeIdent(qual)
	b.writeSQL(".tableoid AS ")
	b.writeIdent(tableOIDAlias)
	b.writeSQL(" FROM ")
	b.writeTable(t.Ref())

	hasWhere := false
	if writeBasePred != nil {
		writeBasePred(b, &hasWhere)
	}
	appendWhereClauses(b, &hasWhere, wheres)

	b.writeSQL(" LIMIT ")
	b.writeArg(batchSize)
	if skipLocked {
		b.writeSQL(" FOR UPDATE SKIP LOCKED")
	}
	b.writeSQL(") DELETE FROM ")
	b.writeTable(t.Ref())
	b.writeSQL(" USING ")
	b.writeIdent(batchAlias)
	b.writeSQL(" WHERE ")
	b.writeIdent(qual)
	b.writeSQL(".ctid = ")
	b.writeQualified(batchAlias, ctidAlias)
	b.writeSQL(" AND ")
	b.writeIdent(qual)
	b.writeSQL(".tableoid = ")
	b.writeQualified(batchAlias, tableOIDAlias)
	writeReturningClause(b, retCols, true)
	return b.build()
}

func validatePurgeFilter(filterWhere Clause, allowPurgeAll bool) (bool, error) {
	if strings.TrimSpace(filterWhere.SQL) == "" {
		if len(filterWhere.Args) > 0 {
			return false, fmt.Errorf("%w: empty purge filter SQL with %d arguments", ErrInvalidClause, len(filterWhere.Args))
		}
		if !allowPurgeAll {
			return false, ErrEmptyFilter
		}
		return false, nil
	}
	return true, nil
}

func resolveSampleColumns(t *Table, sampleFields []string) ([]*Column, error) {
	if len(sampleFields) > 0 {
		return resolveSelectableTableFields(t, sampleFields, "sample")
	}
	if !t.HasPrimaryKey() {
		return nil, ErrNoPrimaryKey
	}
	cols := make([]*Column, 0, t.PrimaryKeyLen())
	for col := range t.PrimaryKey() {
		cols = append(cols, col)
	}
	return cols, nil
}

func buildPurgeCount(t *Table, offset int, wheres []Clause, filterWhere Clause, hasFilter bool) (Clause, error) {
	b, err := newSQLBuilder(offset)
	if err != nil {
		return Clause{}, err
	}
	b.writeSQL("SELECT COUNT(*) FROM ")
	b.writeTable(t.Ref())
	hasWhere := false
	if hasFilter {
		b.writeSQL(" WHERE (")
		b.appendClause(filterWhere)
		b.writeByte(')')
		hasWhere = true
	}
	appendWhereClauses(b, &hasWhere, wheres)
	return b.build()
}

func buildPurgeSample(
	t *Table,
	offset int,
	maxSampleSize int,
	wheres []Clause,
	sampleCols []*Column,
	filterWhere Clause,
	hasFilter bool,
	hasSampleOrder bool,
	orderClause Clause,
	noSampleOrder bool,
) (Clause, error) {
	b, err := newSQLBuilder(offset)
	if err != nil {
		return Clause{}, err
	}
	b.writeSQL("SELECT ")
	for i, col := range sampleCols {
		if i > 0 {
			b.writeSQL(", ")
		}
		b.writeColumn(col)
	}
	b.writeSQL(" FROM ")
	b.writeTable(t.Ref())
	hasWhere := false
	if hasFilter {
		b.writeSQL(" WHERE (")
		b.appendClause(filterWhere)
		b.writeByte(')')
		hasWhere = true
	}
	appendWhereClauses(b, &hasWhere, wheres)

	switch {
	case hasSampleOrder:
		b.writeSQL(" ORDER BY ")
		b.appendClause(orderClause)
	case !noSampleOrder && t.HasTieBreaker():
		b.writeSQL(" ORDER BY ")
		i := 0
		for col := range t.TieBreaker() {
			if i > 0 {
				b.writeSQL(", ")
			}
			b.writeColumn(col)
			b.writeSQL(" ASC")
			i++
		}
	}

	b.writeSQL(" LIMIT ")
	b.writeArg(maxSampleSize)
	return b.build()
}

func stripOrderByPrefix(c Clause) (Clause, error) {
	trimmed := strings.TrimSpace(c.SQL)
	if trimmed == "" {
		return Clause{}, fmt.Errorf("%w: order by clause must not be empty", ErrInvalidOption)
	}
	if len(trimmed) >= 8 && strings.EqualFold(trimmed[:8], "ORDER BY") {
		if len(trimmed) == 8 {
			return Clause{}, fmt.Errorf("%w: order by clause must not be empty", ErrInvalidOption)
		}
		if trimmed[8] == ' ' || trimmed[8] == '\t' || trimmed[8] == '\n' || trimmed[8] == '\r' {
			rest := strings.TrimSpace(trimmed[8:])
			if rest == "" {
				return Clause{}, fmt.Errorf("%w: order by clause must not be empty", ErrInvalidOption)
			}
			return Clause{SQL: rest, Args: c.Args}, nil
		}
	}
	return Clause{SQL: trimmed, Args: c.Args}, nil
}
