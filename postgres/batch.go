package postgres

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"time"

	"github.com/AndreiCocan/golang-aip/etag"
	corelifecycle "github.com/AndreiCocan/golang-aip/lifecycle"
)

// BindMode selects how batch operations pass row inputs to PostgreSQL.
type BindMode uint8

// Supported [BindMode] values.
const (
	// BindArray passes one typed array parameter per column via UNNEST or ANY.
	BindArray BindMode = iota
	// BindScalars passes one scalar parameter per cell via VALUES tuples.
	BindScalars
)

// Valid reports whether m is a defined [BindMode].
func (m BindMode) Valid() bool {
	return m == BindArray || m == BindScalars
}

// String returns the uppercase name of m.
func (m BindMode) String() string {
	switch m {
	case BindArray:
		return "ARRAY"
	case BindScalars:
		return "SCALARS"
	default:
		return "BIND_MODE(" + strconv.FormatUint(uint64(m), 10) + ")"
	}
}

// BatchUpdateRow holds the primary key values, updated field values, and
// optional ETag values for one row in [Table.BatchUpdate].
type BatchUpdateRow struct {
	Key     []any
	Values  []any
	ETag    etag.ETag
	NewETag etag.ETag
}

// BatchDeleteRow holds the primary key values and optional ETag guard for one
// row in [Table.BatchDeleteWithETags].
type BatchDeleteRow struct {
	Key  []any
	ETag etag.ETag
}

// BatchSoftDeleteRow holds the primary key values and optional ETag values for
// one row in [Table.BatchSoftDeleteWithETags].
type BatchSoftDeleteRow struct {
	Key     []any
	ETag    etag.ETag
	NewETag etag.ETag
}

// BatchGetOptions configures [BatchGet] and [Table.BatchGetComposite].
type BatchGetOptions struct {
	Offset              int
	BindMode            BindMode
	MaxBatchSize        int
	DisableMaxBatchSize bool
	Columns             []string
	Select              Clause
	Where               []Clause
}

// BatchCreateOptions configures [Table.BatchCreate].
type BatchCreateOptions struct {
	Offset              int
	BindMode            BindMode
	MaxBatchSize        int
	DisableMaxBatchSize bool
	OnConflictDoNothing bool
	ConflictColumns     []string
	Returning           []string
	ReturningAll        bool
}

// BatchUpdateOptions configures [Table.BatchUpdate].
type BatchUpdateOptions struct {
	Offset              int
	BindMode            BindMode
	MaxBatchSize        int
	DisableMaxBatchSize bool
	RequireETag         bool
	Set                 map[string]any
	Where               []Clause
	Returning           []string
	ReturningAll        bool
}

// BatchDeleteOptions configures [BatchDelete], [Table.BatchDeleteComposite],
// and [Table.BatchDeleteWithETags].
type BatchDeleteOptions struct {
	Offset              int
	BindMode            BindMode
	MaxBatchSize        int
	DisableMaxBatchSize bool
	RequireETag         bool
	Where               []Clause
	Returning           []string
	ReturningAll        bool
}

// BatchSoftDeleteOptions configures [BatchSoftDelete],
// [Table.BatchSoftDeleteComposite], and [Table.BatchSoftDeleteWithETags].
type BatchSoftDeleteOptions struct {
	Offset              int
	BindMode            BindMode
	MaxBatchSize        int
	DisableMaxBatchSize bool
	RequireETag         bool
	DeleteTimeField     string
	PurgeTimeField      string
	Set                 map[string]any
	Where               []Clause
	Returning           []string
	ReturningAll        bool
}

type batchCommon struct {
	offset              int
	bindMode            BindMode
	maxBatchSize        int
	disableMaxBatchSize bool
	wheres              []Clause
}

func validateBatchCommon(offset int, mode BindMode, maxBatchSize int, disableMax bool, wheres []Clause) (batchCommon, error) {
	off, err := normalizeOffset(offset)
	if err != nil {
		return batchCommon{}, err
	}
	if !mode.Valid() {
		return batchCommon{}, fmt.Errorf("%w: invalid bind mode %v", ErrInvalidOption, mode)
	}
	if maxBatchSize < 0 {
		return batchCommon{}, fmt.Errorf("%w: max batch size must not be negative", ErrInvalidOption)
	}
	if maxBatchSize > 0 && disableMax {
		return batchCommon{}, fmt.Errorf("%w: MaxBatchSize and DisableMaxBatchSize are mutually exclusive", ErrInvalidOption)
	}
	if maxBatchSize == 0 {
		maxBatchSize = DefaultMaxBatchSize
	}
	if err := validateWhereClauses(wheres); err != nil {
		return batchCommon{}, err
	}
	return batchCommon{
		offset:              off,
		bindMode:            mode,
		maxBatchSize:        maxBatchSize,
		disableMaxBatchSize: disableMax,
		wheres:              wheres,
	}, nil
}

func (c batchCommon) validateBatchLen(n int) error {
	if n == 0 {
		return ErrEmptyBatch
	}
	if !c.disableMaxBatchSize && n > c.maxBatchSize {
		return fmt.Errorf("%w: batch size %d exceeds maximum %d", ErrBatchTooLarge, n, c.maxBatchSize)
	}
	return nil
}

func (c batchCommon) whereArgCount() int {
	total := 0
	for _, w := range c.wheres {
		total += len(w.Args)
	}
	return total
}

// BatchGet compiles an input-order-preserving SELECT statement fetching rows
// matching a single-column primary key slice.
// Returns [ErrInvalidTable], [ErrNoPrimaryKey], [ErrInvalidKey],
// [ErrEmptyBatch], [ErrBatchTooLarge], [ErrUnsupportedArrayType], or
// [ErrTooManyParams] on invalid input.
func BatchGet[K any](t *Table, keys []K, opts ...BatchGetOptions) (Clause, error) {
	if t == nil {
		return Clause{}, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	opt, err := singleOption(opts, "BatchGetOptions")
	if err != nil {
		return Clause{}, err
	}
	cfg, err := validateBatchCommon(opt.Offset, opt.BindMode, opt.MaxBatchSize, opt.DisableMaxBatchSize, opt.Where)
	if err != nil {
		return Clause{}, err
	}
	pkCol, err := requireSinglePrimaryKey(t)
	if err != nil {
		return Clause{}, err
	}
	if err := cfg.validateBatchLen(len(keys)); err != nil {
		return Clause{}, err
	}
	if err := validateTypedKeys(keys); err != nil {
		return Clause{}, err
	}
	selCols, hasSelect, err := resolveRevisionProjection(t, opt.Columns, opt.Select)
	if err != nil {
		return Clause{}, err
	}
	if err := checkBatchGetBudget(cfg, opt.Select, []*Column{pkCol}, len(keys)); err != nil {
		return Clause{}, err
	}

	b, err := newSQLBuilder(cfg.offset)
	if err != nil {
		return Clause{}, err
	}
	uAlias := pickAlias("_u", t)
	pkAlias := pickAlias("_k0", t, uAlias.Raw())
	ordAlias := pickAlias("_ord", t, uAlias.Raw(), pkAlias.Raw())

	writeBatchGetSelect(b, hasSelect, opt.Select, selCols)
	b.writeSQL(" FROM ")
	b.writeTable(t.Ref())
	writeGetSingleSource(b, cfg.bindMode, pkCol, keys, uAlias, pkAlias, ordAlias)

	b.writeSQL(" ON ")
	b.writeQualifiedColumn(pkCol)
	b.writeSQL(" = ")
	b.writeQualified(uAlias, pkAlias)

	hasWhere := false
	appendWhereClauses(b, &hasWhere, cfg.wheres)
	b.writeSQL(" ORDER BY ")
	b.writeQualified(uAlias, ordAlias)
	b.writeSQL(" ASC")

	return buildAndVerifyParams(b, cfg.offset)
}

// BatchGetComposite compiles an input-order-preserving SELECT statement
// fetching rows matching composite primary keys.
func (t *Table) BatchGetComposite(keys [][]any, opts ...BatchGetOptions) (Clause, error) {
	if t == nil {
		return Clause{}, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	opt, err := singleOption(opts, "BatchGetOptions")
	if err != nil {
		return Clause{}, err
	}
	cfg, err := validateBatchCommon(opt.Offset, opt.BindMode, opt.MaxBatchSize, opt.DisableMaxBatchSize, opt.Where)
	if err != nil {
		return Clause{}, err
	}
	pkCols, err := requirePrimaryKeyCols(t)
	if err != nil {
		return Clause{}, err
	}
	if err := cfg.validateBatchLen(len(keys)); err != nil {
		return Clause{}, err
	}
	if err := validateCompositeKeys(keys, len(pkCols)); err != nil {
		return Clause{}, err
	}
	selCols, hasSelect, err := resolveRevisionProjection(t, opt.Columns, opt.Select)
	if err != nil {
		return Clause{}, err
	}
	if err := checkBatchGetBudget(cfg, opt.Select, pkCols, len(keys)); err != nil {
		return Clause{}, err
	}

	b, err := newSQLBuilder(cfg.offset)
	if err != nil {
		return Clause{}, err
	}
	uAlias := pickAlias("_u", t)
	used := []string{uAlias.Raw()}
	pkAliases := pickIndexedAliases("_k", len(pkCols), t, &used)
	ordAlias := pickAlias("_ord", t, used...)

	writeBatchGetSelect(b, hasSelect, opt.Select, selCols)
	b.writeSQL(" FROM ")
	b.writeTable(t.Ref())
	if cfg.bindMode == BindArray {
		writeGetCompositeArraySource(b, pkCols, keys, uAlias, pkAliases, ordAlias)
	} else {
		writeGetCompositeScalarSource(b, pkCols, keys, uAlias, pkAliases, ordAlias)
	}

	b.writeSQL(" ON ")
	for i, col := range pkCols {
		if i > 0 {
			b.writeSQL(" AND ")
		}
		b.writeQualifiedColumn(col)
		b.writeSQL(" = ")
		b.writeQualified(uAlias, pkAliases[i])
	}

	hasWhere := false
	appendWhereClauses(b, &hasWhere, cfg.wheres)
	b.writeSQL(" ORDER BY ")
	b.writeQualified(uAlias, ordAlias)
	b.writeSQL(" ASC")

	return buildAndVerifyParams(b, cfg.offset)
}

// BatchCreate compiles a multi-row INSERT statement for fieldPaths and rows
// using UNNEST arrays ([BindArray]) or VALUES tuples ([BindScalars]).
func (t *Table) BatchCreate(fieldPaths []string, rows [][]any, opts ...BatchCreateOptions) (Clause, error) {
	if t == nil {
		return Clause{}, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	opt, err := singleOption(opts, "BatchCreateOptions")
	if err != nil {
		return Clause{}, err
	}
	cfg, err := validateBatchCommon(opt.Offset, opt.BindMode, opt.MaxBatchSize, opt.DisableMaxBatchSize, nil)
	if err != nil {
		return Clause{}, err
	}
	if len(fieldPaths) == 0 {
		return Clause{}, fmt.Errorf("%w: create requires at least one field path", ErrInvalidColumn)
	}
	if err := cfg.validateBatchLen(len(rows)); err != nil {
		return Clause{}, err
	}

	cols, err := resolveBatchInsertColumns(t, fieldPaths)
	if err != nil {
		return Clause{}, err
	}
	for i, row := range rows {
		if len(row) != len(cols) {
			return Clause{}, fmt.Errorf("%w: row %d has %d values, want %d", ErrInvalidRow, i, len(row), len(cols))
		}
	}

	hasOnConflict := opt.OnConflictDoNothing || len(opt.ConflictColumns) > 0
	conflictCols, err := resolveBatchConflictColumns(t, hasOnConflict, opt.ConflictColumns)
	if err != nil {
		return Clause{}, err
	}
	retCols, err := resolveLifecycleReturning(t, opt.Returning, opt.ReturningAll)
	if err != nil {
		return Clause{}, err
	}
	if err := checkBatchCreateBudget(cfg, cols, len(rows)); err != nil {
		return Clause{}, err
	}

	b, err := newSQLBuilder(cfg.offset)
	if err != nil {
		return Clause{}, err
	}

	b.writeSQL("INSERT INTO ")
	b.writeTable(t.Ref())
	b.writeSQL(" (")
	for i, col := range cols {
		if i > 0 {
			b.writeSQL(", ")
		}
		b.writeBareColumn(col)
	}
	b.writeByte(')')

	if cfg.bindMode == BindArray {
		writeCreateArraySource(b, t, cols, rows)
	} else {
		writeCreateScalarSource(b, cols, rows)
	}
	if hasOnConflict {
		writeOnConflictDoNothingClause(b, conflictCols)
	}
	writeReturningClause(b, retCols, false)
	return buildAndVerifyParams(b, cfg.offset)
}

type keptUpdateCol struct {
	col     *Column
	origIdx int
}

type etagPresence struct {
	anySet bool
	allSet bool
}

// BatchUpdate compiles a multi-row UPDATE ... FROM statement updating
// fieldPaths across rows with optional per-row ETag checks, new ETag writes,
// shared column assignments, and input-order-preserving RETURNING output.
func (t *Table) BatchUpdate(fieldPaths []string, rows []BatchUpdateRow, opts ...BatchUpdateOptions) (Clause, error) {
	if t == nil {
		return Clause{}, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	opt, err := singleOption(opts, "BatchUpdateOptions")
	if err != nil {
		return Clause{}, err
	}
	cfg, err := validateBatchCommon(opt.Offset, opt.BindMode, opt.MaxBatchSize, opt.DisableMaxBatchSize, opt.Where)
	if err != nil {
		return Clause{}, err
	}
	pkCols, err := requirePrimaryKeyCols(t)
	if err != nil {
		return Clause{}, err
	}
	if err := cfg.validateBatchLen(len(rows)); err != nil {
		return Clause{}, err
	}

	kept, err := resolveBatchUpdateColumns(t, fieldPaths)
	if err != nil {
		return Clause{}, err
	}
	etagInfo, newETagInfo, err := validateBatchUpdateRows(rows, len(pkCols), len(fieldPaths), opt.RequireETag)
	if err != nil {
		return Clause{}, err
	}
	if len(fieldPaths) > 0 && len(kept) == 0 {
		return Clause{}, ErrNoUpdatableColumns
	}
	if len(kept) == 0 && len(opt.Set) == 0 && !newETagInfo.anySet {
		return Clause{}, ErrNoUpdatableColumns
	}

	var etagCol *Column
	if etagInfo.anySet || newETagInfo.anySet || opt.RequireETag {
		etagCol, err = resolveBatchETagColumn(t, newETagInfo.anySet)
		if err != nil {
			return Clause{}, err
		}
	}
	sets, retCols, err := resolveBatchUpdateExtras(t, opt, kept, etagCol, newETagInfo)
	if err != nil {
		return Clause{}, err
	}
	if err := checkBatchUpdateBudget(cfg, pkCols, kept, etagCol, etagInfo, newETagInfo, len(sets), len(rows)); err != nil {
		return Clause{}, err
	}

	return buildBatchUpdateQuery(t, cfg, pkCols, kept, etagCol, etagInfo, newETagInfo, sets, retCols, rows)
}

// BatchDelete compiles a multi-row DELETE statement matching a single-column
// primary key slice.
func BatchDelete[K any](t *Table, keys []K, opts ...BatchDeleteOptions) (Clause, error) {
	if t == nil {
		return Clause{}, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	opt, err := singleOption(opts, "BatchDeleteOptions")
	if err != nil {
		return Clause{}, err
	}
	if opt.RequireETag {
		return Clause{}, fmt.Errorf("%w: RequireETag is only supported by BatchDeleteWithETags", ErrInvalidOption)
	}
	cfg, err := validateBatchCommon(opt.Offset, opt.BindMode, opt.MaxBatchSize, opt.DisableMaxBatchSize, opt.Where)
	if err != nil {
		return Clause{}, err
	}
	pkCol, err := requireSinglePrimaryKey(t)
	if err != nil {
		return Clause{}, err
	}
	if err := cfg.validateBatchLen(len(keys)); err != nil {
		return Clause{}, err
	}
	if err := validateTypedKeys(keys); err != nil {
		return Clause{}, err
	}
	retCols, err := resolveLifecycleReturning(t, opt.Returning, opt.ReturningAll)
	if err != nil {
		return Clause{}, err
	}
	if err := checkSingleKeyMutationBudget(cfg, pkCol, len(keys), cfg.whereArgCount()); err != nil {
		return Clause{}, err
	}

	b, err := newSQLBuilder(cfg.offset)
	if err != nil {
		return Clause{}, err
	}
	if len(retCols) == 0 {
		return buildDeleteNoReturning(b, t, cfg, pkCol, keys)
	}
	return buildDeleteReturning(b, t, cfg, pkCol, retCols, keys)
}

// BatchDeleteComposite compiles a multi-row DELETE statement matching
// composite primary keys.
func (t *Table) BatchDeleteComposite(keys [][]any, opts ...BatchDeleteOptions) (Clause, error) {
	if t == nil {
		return Clause{}, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	opt, err := singleOption(opts, "BatchDeleteOptions")
	if err != nil {
		return Clause{}, err
	}
	if opt.RequireETag {
		return Clause{}, fmt.Errorf("%w: RequireETag is only supported by BatchDeleteWithETags", ErrInvalidOption)
	}
	cfg, err := validateBatchCommon(opt.Offset, opt.BindMode, opt.MaxBatchSize, opt.DisableMaxBatchSize, opt.Where)
	if err != nil {
		return Clause{}, err
	}
	pkCols, err := requirePrimaryKeyCols(t)
	if err != nil {
		return Clause{}, err
	}
	if err := cfg.validateBatchLen(len(keys)); err != nil {
		return Clause{}, err
	}
	if err := validateCompositeKeys(keys, len(pkCols)); err != nil {
		return Clause{}, err
	}
	retCols, err := resolveLifecycleReturning(t, opt.Returning, opt.ReturningAll)
	if err != nil {
		return Clause{}, err
	}

	rows := make([]BatchDeleteRow, len(keys))
	for i, k := range keys {
		rows[i] = BatchDeleteRow{Key: k}
	}
	return buildDeleteRowsQuery(t, cfg, pkCols, nil, etagPresence{}, retCols, rows)
}

// BatchDeleteWithETags compiles a multi-row DELETE statement with per-row ETag
// guards.
func (t *Table) BatchDeleteWithETags(rows []BatchDeleteRow, opts ...BatchDeleteOptions) (Clause, error) {
	if t == nil {
		return Clause{}, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	opt, err := singleOption(opts, "BatchDeleteOptions")
	if err != nil {
		return Clause{}, err
	}
	cfg, err := validateBatchCommon(opt.Offset, opt.BindMode, opt.MaxBatchSize, opt.DisableMaxBatchSize, opt.Where)
	if err != nil {
		return Clause{}, err
	}
	pkCols, err := requirePrimaryKeyCols(t)
	if err != nil {
		return Clause{}, err
	}
	if err := cfg.validateBatchLen(len(rows)); err != nil {
		return Clause{}, err
	}
	etagInfo, err := validateBatchDeleteRows(rows, len(pkCols), opt.RequireETag)
	if err != nil {
		return Clause{}, err
	}
	var etagCol *Column
	if etagInfo.anySet || opt.RequireETag {
		etagCol, err = resolveBatchETagColumn(t, false)
		if err != nil {
			return Clause{}, err
		}
	}
	retCols, err := resolveLifecycleReturning(t, opt.Returning, opt.ReturningAll)
	if err != nil {
		return Clause{}, err
	}
	return buildDeleteRowsQuery(t, cfg, pkCols, etagCol, etagInfo, retCols, rows)
}

// BatchSoftDelete compiles a multi-row soft-delete UPDATE statement matching a
// single-column primary key slice.
func BatchSoftDelete[K any](t *Table, keys []K, state corelifecycle.SoftDeleteState, opts ...BatchSoftDeleteOptions) (Clause, error) {
	if t == nil {
		return Clause{}, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	opt, err := singleOption(opts, "BatchSoftDeleteOptions")
	if err != nil {
		return Clause{}, err
	}
	if opt.RequireETag {
		return Clause{}, fmt.Errorf("%w: RequireETag is only supported by BatchSoftDeleteWithETags", ErrInvalidOption)
	}
	cfg, err := validateBatchCommon(opt.Offset, opt.BindMode, opt.MaxBatchSize, opt.DisableMaxBatchSize, opt.Where)
	if err != nil {
		return Clause{}, err
	}
	if err := validateBatchSoftDeleteState(state); err != nil {
		return Clause{}, err
	}
	pkCol, err := requireSinglePrimaryKey(t)
	if err != nil {
		return Clause{}, err
	}
	if err := cfg.validateBatchLen(len(keys)); err != nil {
		return Clause{}, err
	}
	if err := validateTypedKeys(keys); err != nil {
		return Clause{}, err
	}
	delCol, purgeCol, sets, retCols, err := resolveBatchSoftDeleteColumns(t, opt, state, nil)
	if err != nil {
		return Clause{}, err
	}
	fixedArgs := softDeleteFixedArgCount(state, sets, cfg)
	if err := checkSingleKeyMutationBudget(cfg, pkCol, len(keys), fixedArgs); err != nil {
		return Clause{}, err
	}

	b, err := newSQLBuilder(cfg.offset)
	if err != nil {
		return Clause{}, err
	}
	if len(retCols) == 0 {
		return buildSoftDeleteNoReturning(b, t, cfg, pkCol, delCol, purgeCol, state, sets, keys)
	}
	return buildSoftDeleteReturning(b, t, cfg, pkCol, delCol, purgeCol, state, sets, retCols, keys)
}

// BatchSoftDeleteComposite compiles a multi-row soft-delete UPDATE statement
// matching composite primary keys.
func (t *Table) BatchSoftDeleteComposite(keys [][]any, state corelifecycle.SoftDeleteState, opts ...BatchSoftDeleteOptions) (Clause, error) {
	if t == nil {
		return Clause{}, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	opt, err := singleOption(opts, "BatchSoftDeleteOptions")
	if err != nil {
		return Clause{}, err
	}
	if opt.RequireETag {
		return Clause{}, fmt.Errorf("%w: RequireETag is only supported by BatchSoftDeleteWithETags", ErrInvalidOption)
	}
	cfg, err := validateBatchCommon(opt.Offset, opt.BindMode, opt.MaxBatchSize, opt.DisableMaxBatchSize, opt.Where)
	if err != nil {
		return Clause{}, err
	}
	if err := validateBatchSoftDeleteState(state); err != nil {
		return Clause{}, err
	}
	pkCols, err := requirePrimaryKeyCols(t)
	if err != nil {
		return Clause{}, err
	}
	if err := cfg.validateBatchLen(len(keys)); err != nil {
		return Clause{}, err
	}
	if err := validateCompositeKeys(keys, len(pkCols)); err != nil {
		return Clause{}, err
	}
	delCol, purgeCol, sets, retCols, err := resolveBatchSoftDeleteColumns(t, opt, state, nil)
	if err != nil {
		return Clause{}, err
	}
	rows := make([]BatchSoftDeleteRow, len(keys))
	for i, k := range keys {
		rows[i] = BatchSoftDeleteRow{Key: k}
	}
	return buildSoftDeleteRowsQuery(t, cfg, pkCols, delCol, purgeCol, state, nil, etagPresence{}, etagPresence{}, sets, retCols, rows)
}

// BatchSoftDeleteWithETags compiles a multi-row soft-delete UPDATE statement
// with per-row ETag guards and optional new ETag writes.
func (t *Table) BatchSoftDeleteWithETags(rows []BatchSoftDeleteRow, state corelifecycle.SoftDeleteState, opts ...BatchSoftDeleteOptions) (Clause, error) {
	if t == nil {
		return Clause{}, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	opt, err := singleOption(opts, "BatchSoftDeleteOptions")
	if err != nil {
		return Clause{}, err
	}
	cfg, err := validateBatchCommon(opt.Offset, opt.BindMode, opt.MaxBatchSize, opt.DisableMaxBatchSize, opt.Where)
	if err != nil {
		return Clause{}, err
	}
	if err := validateBatchSoftDeleteState(state); err != nil {
		return Clause{}, err
	}
	pkCols, err := requirePrimaryKeyCols(t)
	if err != nil {
		return Clause{}, err
	}
	if err := cfg.validateBatchLen(len(rows)); err != nil {
		return Clause{}, err
	}
	etagInfo, newETagInfo, err := validateBatchSoftDeleteRows(rows, len(pkCols), opt.RequireETag)
	if err != nil {
		return Clause{}, err
	}
	var etagCol *Column
	if etagInfo.anySet || newETagInfo.anySet || opt.RequireETag {
		etagCol, err = resolveBatchETagColumn(t, newETagInfo.anySet)
		if err != nil {
			return Clause{}, err
		}
	}
	var reservedETag *Column
	if newETagInfo.anySet {
		reservedETag = etagCol
	}
	delCol, purgeCol, sets, retCols, err := resolveBatchSoftDeleteColumns(t, opt, state, reservedETag)
	if err != nil {
		return Clause{}, err
	}
	return buildSoftDeleteRowsQuery(t, cfg, pkCols, delCol, purgeCol, state, etagCol, etagInfo, newETagInfo, sets, retCols, rows)
}

func requirePrimaryKeyCols(t *Table) ([]*Column, error) {
	if !t.HasPrimaryKey() {
		return nil, ErrNoPrimaryKey
	}
	pk := make([]*Column, 0, t.PrimaryKeyLen())
	for col := range t.PrimaryKey() {
		pk = append(pk, col)
	}
	return pk, nil
}

func requireSinglePrimaryKey(t *Table) (*Column, error) {
	pk, err := requirePrimaryKeyCols(t)
	if err != nil {
		return nil, err
	}
	if len(pk) != 1 {
		return nil, fmt.Errorf("%w: table has %d primary key columns; use composite variant", ErrInvalidKey, len(pk))
	}
	return pk[0], nil
}

func validateCompositeKeys(keys [][]any, pkLen int) error {
	for i, k := range keys {
		if len(k) != pkLen {
			return fmt.Errorf("%w: key at row %d has %d values, want %d", ErrInvalidKey, i, len(k), pkLen)
		}
		for j, v := range k {
			if v == nil {
				return fmt.Errorf("%w: key at row %d column %d must not be nil", ErrInvalidKey, i, j)
			}
		}
	}
	return nil
}

func checkArrayBindSupported(cols ...*Column) error {
	for _, col := range cols {
		if col.Kind() == KindArray || col.PGType().IsArray() {
			return fmt.Errorf("%w: column %q has array type %s; use BindScalars", ErrUnsupportedArrayType, col.FieldPath(), col.PGType())
		}
	}
	return nil
}

func checkParamBudget(paramOffset, argCount int) error {
	if argCount < 0 {
		return ErrTooManyParams
	}
	if paramOffset > MaxBatchParams {
		return fmt.Errorf("%w: parameter offset %d exceeds maximum %d", ErrTooManyParams, paramOffset, MaxBatchParams)
	}
	if argCount > MaxBatchParams-(paramOffset-1) {
		return fmt.Errorf("%w: %d parameters starting at $%d exceed maximum %d", ErrTooManyParams, argCount, paramOffset, MaxBatchParams)
	}
	return nil
}

func checkScalarBudget(paramOffset, rowCount, colsPerRow, fixedArgs int) error {
	if err := checkParamBudget(paramOffset, fixedArgs); err != nil {
		return err
	}
	rem := MaxBatchParams - (paramOffset - 1) - fixedArgs
	if colsPerRow > 0 && rowCount > rem/colsPerRow {
		return fmt.Errorf("%w: %d rows x %d columns (+ %d fixed) starting at $%d exceeds maximum %d", ErrTooManyParams, rowCount, colsPerRow, fixedArgs, paramOffset, MaxBatchParams)
	}
	return nil
}

func buildAndVerifyParams(b *sqlBuilder, paramOffset int) (Clause, error) {
	c, err := b.build()
	if err != nil {
		return Clause{}, err
	}
	if err := checkParamBudget(paramOffset, len(c.Args)); err != nil {
		return Clause{}, err
	}
	return c, nil
}

func checkBatchGetBudget(cfg batchCommon, selectClause Clause, pkCols []*Column, rowCount int) error {
	fixedArgs := len(selectClause.Args) + cfg.whereArgCount()
	if cfg.bindMode == BindArray {
		if err := checkArrayBindSupported(pkCols...); err != nil {
			return err
		}
		return checkParamBudget(cfg.offset, len(pkCols)+fixedArgs)
	}
	return checkScalarBudget(cfg.offset, rowCount, len(pkCols), fixedArgs)
}

func checkBatchCreateBudget(cfg batchCommon, cols []*Column, rowCount int) error {
	if cfg.bindMode == BindArray {
		if err := checkArrayBindSupported(cols...); err != nil {
			return err
		}
		return checkParamBudget(cfg.offset, len(cols))
	}
	return checkScalarBudget(cfg.offset, rowCount, len(cols), 0)
}

func checkSingleKeyMutationBudget(cfg batchCommon, pkCol *Column, keyLen, fixedArgs int) error {
	if cfg.bindMode == BindArray {
		if err := checkArrayBindSupported(pkCol); err != nil {
			return err
		}
		return checkParamBudget(cfg.offset, 1+fixedArgs)
	}
	return checkScalarBudget(cfg.offset, keyLen, 1, fixedArgs)
}

func checkRowsMutationBudget(cfg batchCommon, pkCols []*Column, etagCol *Column, etagArgCount, fixedArgs, rowCount int) error {
	colsPerRow := len(pkCols) + etagArgCount
	if cfg.bindMode == BindArray {
		if err := checkArrayBindSupported(pkCols...); err != nil {
			return err
		}
		if etagCol != nil && etagArgCount > 0 {
			if err := checkArrayBindSupported(etagCol); err != nil {
				return err
			}
		}
		return checkParamBudget(cfg.offset, colsPerRow+fixedArgs)
	}
	return checkScalarBudget(cfg.offset, rowCount, colsPerRow, fixedArgs)
}

func writeBatchGetSelect(b *sqlBuilder, hasSelect bool, selectClause Clause, selCols []*Column) {
	b.writeSQL("SELECT ")
	if hasSelect {
		b.appendClause(selectClause)
		return
	}
	for i, col := range selCols {
		if i > 0 {
			b.writeSQL(", ")
		}
		b.writeQualifiedColumn(col)
	}
}

func writeGetSingleSource[K any](b *sqlBuilder, mode BindMode, pkCol *Column, keys []K, uAlias, pkAlias, ordAlias Ident) {
	if mode == BindArray {
		b.writeSQL(" INNER JOIN UNNEST(")
		b.writeArgCast(cloneTypedKeys(keys), pkCol.PGType().ArrayType())
		b.writeSQL(") WITH ORDINALITY AS ")
		writeAliasIdentList(b, uAlias, nil, pkAlias, ordAlias)
		return
	}
	b.writeSQL(" INNER JOIN (VALUES ")
	for i, k := range keys {
		if i > 0 {
			b.writeSQL(", ")
		}
		b.writeByte('(')
		b.writeArgCast(normalizeArg(k), pkCol.PGType())
		b.writeSQL(", ")
		b.writeSQL(strconv.Itoa(i + 1))
		b.writeByte(')')
	}
	b.writeSQL(") AS ")
	writeAliasIdentList(b, uAlias, nil, pkAlias, ordAlias)
}

func writeGetCompositeArraySource(b *sqlBuilder, pkCols []*Column, keys [][]any, uAlias Ident, pkAliases []Ident, ordAlias Ident) {
	b.writeSQL(" INNER JOIN UNNEST(")
	for colIdx, col := range pkCols {
		if colIdx > 0 {
			b.writeSQL(", ")
		}
		vals := make([]any, len(keys))
		for rowIdx, k := range keys {
			vals[rowIdx] = normalizeArg(k[colIdx])
		}
		b.writeArgCast(vals, col.PGType().ArrayType())
	}
	b.writeSQL(") WITH ORDINALITY AS ")
	writeAliasIdentList(b, uAlias, pkAliases, ordAlias)
}

func writeGetCompositeScalarSource(b *sqlBuilder, pkCols []*Column, keys [][]any, uAlias Ident, pkAliases []Ident, ordAlias Ident) {
	b.writeSQL(" INNER JOIN (VALUES ")
	for rowIdx, k := range keys {
		if rowIdx > 0 {
			b.writeSQL(", ")
		}
		b.writeByte('(')
		for colIdx, col := range pkCols {
			if colIdx > 0 {
				b.writeSQL(", ")
			}
			b.writeArgCast(normalizeArg(k[colIdx]), col.PGType())
		}
		b.writeSQL(", ")
		b.writeSQL(strconv.Itoa(rowIdx + 1))
		b.writeByte(')')
	}
	b.writeSQL(") AS ")
	writeAliasIdentList(b, uAlias, pkAliases, ordAlias)
}

func writeCreateArraySource(b *sqlBuilder, t *Table, cols []*Column, rows [][]any) {
	uAlias := pickAlias("_u", t)
	b.writeSQL(" SELECT ")
	for i, col := range cols {
		if i > 0 {
			b.writeSQL(", ")
		}
		b.writeQualified(uAlias, col.Name())
	}
	b.writeSQL(" FROM UNNEST(")
	for colIdx, col := range cols {
		if colIdx > 0 {
			b.writeSQL(", ")
		}
		vals := make([]any, len(rows))
		for rowIdx, row := range rows {
			vals[rowIdx] = normalizeArg(row[colIdx])
		}
		b.writeArgCast(vals, col.PGType().ArrayType())
	}
	b.writeSQL(") AS ")
	b.writeIdent(uAlias)
	b.writeByte('(')
	for i, col := range cols {
		if i > 0 {
			b.writeSQL(", ")
		}
		b.writeBareColumn(col)
	}
	b.writeByte(')')
}

func writeCreateScalarSource(b *sqlBuilder, cols []*Column, rows [][]any) {
	b.writeSQL(" VALUES ")
	for rowIdx, row := range rows {
		if rowIdx > 0 {
			b.writeSQL(", ")
		}
		b.writeByte('(')
		for colIdx := range cols {
			if colIdx > 0 {
				b.writeSQL(", ")
			}
			b.writeArg(normalizeArg(row[colIdx]))
		}
		b.writeByte(')')
	}
}

func writeOnConflictDoNothingClause(b *sqlBuilder, conflictCols []*Column) {
	b.writeSQL(" ON CONFLICT")
	if len(conflictCols) > 0 {
		b.writeSQL(" (")
		for i, col := range conflictCols {
			if i > 0 {
				b.writeSQL(", ")
			}
			b.writeBareColumn(col)
		}
		b.writeByte(')')
	}
	b.writeSQL(" DO NOTHING")
}

func resolveBatchInsertColumns(t *Table, fieldPaths []string) ([]*Column, error) {
	cols := make([]*Column, 0, len(fieldPaths))
	seen := make(map[*Column]struct{}, len(fieldPaths))
	for _, fp := range fieldPaths {
		if fp == "" {
			return nil, fmt.Errorf("%w: field path must not be empty", ErrInvalidColumn)
		}
		col, err := requireTableColumn(t, fp)
		if err != nil {
			return nil, err
		}
		if col.IsExpression() {
			return nil, fmt.Errorf("%w: expression column %q cannot be inserted", ErrInvalidColumn, fp)
		}
		if _, dup := seen[col]; dup {
			return nil, fmt.Errorf("%w: duplicate field path %q", ErrInvalidColumn, fp)
		}
		seen[col] = struct{}{}
		cols = append(cols, col)
	}
	return cols, nil
}

func resolveBatchConflictColumns(t *Table, hasOnConflict bool, conflictFields []string) ([]*Column, error) {
	if !hasOnConflict || len(conflictFields) == 0 {
		return nil, nil
	}
	cols := make([]*Column, 0, len(conflictFields))
	seen := make(map[*Column]struct{}, len(conflictFields))
	for _, fp := range conflictFields {
		if fp == "" {
			return nil, fmt.Errorf("%w: conflict field path must not be empty", ErrInvalidOption)
		}
		col, err := requireTableColumn(t, fp)
		if err != nil {
			return nil, err
		}
		if col.IsExpression() {
			return nil, fmt.Errorf("%w: expression column %q cannot be used in ON CONFLICT", ErrInvalidColumn, fp)
		}
		if _, dup := seen[col]; dup {
			return nil, fmt.Errorf("%w: duplicate conflict field path %q", ErrInvalidOption, fp)
		}
		seen[col] = struct{}{}
		cols = append(cols, col)
	}
	return cols, nil
}

func resolveBatchETagColumn(t *Table, writable bool) (*Column, error) {
	etagCol := t.ETagColumn()
	if etagCol == nil {
		return nil, fmt.Errorf("%w: table has no ETag column", ErrNoETagColumn)
	}
	if writable && etagCol.IsExpression() {
		return nil, fmt.Errorf("%w: ETag column %q is an expression column", ErrInvalidColumn, etagCol.FieldPath())
	}
	return etagCol, nil
}

func resolveBatchUpdateColumns(t *Table, fieldPaths []string) ([]keptUpdateCol, error) {
	kept := make([]keptUpdateCol, 0, len(fieldPaths))
	seen := make(map[*Column]struct{}, len(fieldPaths))
	for i, fp := range fieldPaths {
		if fp == "" {
			return nil, fmt.Errorf("%w: field path must not be empty", ErrInvalidColumn)
		}
		col, err := requireTableColumn(t, fp)
		if err != nil {
			return nil, err
		}
		if _, dup := seen[col]; dup {
			return nil, fmt.Errorf("%w: duplicate field path %q", ErrInvalidColumn, fp)
		}
		seen[col] = struct{}{}
		if !col.Updatable() || col.IsPrimaryKey() || col.IsExpression() {
			continue
		}
		kept = append(kept, keptUpdateCol{col: col, origIdx: i})
	}
	return kept, nil
}

func resolveBatchUpdateExtras(
	t *Table,
	opt BatchUpdateOptions,
	kept []keptUpdateCol,
	etagCol *Column,
	newETagInfo etagPresence,
) ([]resolvedSet, []*Column, error) {
	if newETagInfo.anySet {
		for _, k := range kept {
			if k.col == etagCol {
				return nil, nil, fmt.Errorf("%w: ETag column %q cannot be set in both fieldPaths and NewETag", ErrInvalidOption, etagCol.FieldPath())
			}
		}
	}
	var sets []resolvedSet
	if len(opt.Set) > 0 {
		reserved := make(map[*Column]struct{}, len(kept)+1)
		for _, k := range kept {
			reserved[k.col] = struct{}{}
		}
		if newETagInfo.anySet {
			reserved[etagCol] = struct{}{}
		}
		var err error
		sets, err = resolveSetMap(t, opt.Set, reserved)
		if err != nil {
			return nil, nil, err
		}
	}
	retCols, err := resolveLifecycleReturning(t, opt.Returning, opt.ReturningAll)
	if err != nil {
		return nil, nil, err
	}
	return sets, retCols, nil
}

func checkBatchUpdateBudget(
	cfg batchCommon,
	pkCols []*Column,
	kept []keptUpdateCol,
	etagCol *Column,
	etagInfo, newETagInfo etagPresence,
	setCount, rowCount int,
) error {
	totalPerRow := len(pkCols) + len(kept)
	if etagInfo.anySet {
		totalPerRow++
	}
	if newETagInfo.anySet {
		totalPerRow++
	}
	fixedArgs := setCount + cfg.whereArgCount()
	if cfg.bindMode != BindArray {
		return checkScalarBudget(cfg.offset, rowCount, totalPerRow, fixedArgs)
	}
	if err := checkArrayBindSupported(pkCols...); err != nil {
		return err
	}
	for _, k := range kept {
		if err := checkArrayBindSupported(k.col); err != nil {
			return err
		}
	}
	if etagCol != nil && (etagInfo.anySet || newETagInfo.anySet) {
		if err := checkArrayBindSupported(etagCol); err != nil {
			return err
		}
	}
	return checkParamBudget(cfg.offset, totalPerRow+fixedArgs)
}

func buildBatchUpdateQuery(
	t *Table,
	cfg batchCommon,
	pkCols []*Column,
	kept []keptUpdateCol,
	etagCol *Column,
	etagInfo, newETagInfo etagPresence,
	sets []resolvedSet,
	retCols []*Column,
	rows []BatchUpdateRow,
) (Clause, error) {
	b, err := newSQLBuilder(cfg.offset)
	if err != nil {
		return Clause{}, err
	}

	hasReturning := len(retCols) > 0
	uAlias := pickAlias("_u", t)
	used := []string{uAlias.Raw()}
	var updatedAlias, ordAlias, etagAlias, newETagAlias Ident
	var plannedRet []cteRetCol
	if hasReturning {
		updatedAlias = pickAlias("_updated", t, used...)
		used = append(used, updatedAlias.Raw())
		ordAlias = pickAlias("_ord", t, used...)
		used = append(used, ordAlias.Raw())
		plannedRet = planCTEReturning(t, retCols, used...)
	}
	pkAliases := pickIndexedAliases("_k", len(pkCols), t, &used)
	valAliases := pickIndexedAliases("_v", len(kept), t, &used)
	if etagInfo.anySet {
		etagAlias = pickAlias("_etag", t, used...)
		used = append(used, etagAlias.Raw())
	}
	if newETagInfo.anySet {
		newETagAlias = pickAlias("_new_etag", t, used...)
	}
	sourceAliases := collectUpdateSourceAliases(pkAliases, valAliases, etagInfo, newETagInfo, etagAlias, newETagAlias, ordAlias, hasReturning)

	if hasReturning {
		b.writeSQL("WITH ")
		b.writeIdent(updatedAlias)
		b.writeSQL(" AS (")
	}

	b.writeSQL("UPDATE ")
	b.writeTable(t.Ref())
	writeBatchUpdateSetClause(b, kept, valAliases, etagCol, newETagInfo, uAlias, newETagAlias, sets)

	b.writeSQL(" FROM ")
	if cfg.bindMode == BindArray {
		writeBatchUpdateArraySource(b, pkCols, kept, etagCol, etagInfo, newETagInfo, rows, uAlias, sourceAliases, hasReturning)
	} else {
		writeBatchUpdateScalarSource(b, pkCols, kept, etagCol, etagInfo, newETagInfo, rows, uAlias, sourceAliases, hasReturning)
	}

	b.writeSQL(" WHERE ")
	for i, col := range pkCols {
		if i > 0 {
			b.writeSQL(" AND ")
		}
		b.writeQualifiedColumn(col)
		b.writeSQL(" = ")
		b.writeQualified(uAlias, pkAliases[i])
	}
	if etagInfo.anySet {
		writeBatchETagPredicate(b, etagCol, uAlias, etagAlias, etagInfo.allSet)
	}
	hasWhere := true
	appendWhereClauses(b, &hasWhere, cfg.wheres)

	if hasReturning {
		writeCTEReturning(b, plannedRet, uAlias, ordAlias)
		writeCTEOuterSelect(b, plannedRet, updatedAlias, ordAlias)
	}
	return buildAndVerifyParams(b, cfg.offset)
}

func writeBatchUpdateSetClause(
	b *sqlBuilder,
	kept []keptUpdateCol,
	valAliases []Ident,
	etagCol *Column,
	newETagInfo etagPresence,
	uAlias, newETagAlias Ident,
	sets []resolvedSet,
) {
	b.writeSQL(" SET ")
	firstSet := true
	for i, k := range kept {
		if !firstSet {
			b.writeSQL(", ")
		}
		firstSet = false
		b.writeBareColumn(k.col)
		b.writeSQL(" = ")
		b.writeQualified(uAlias, valAliases[i])
	}
	if newETagInfo.anySet {
		if !firstSet {
			b.writeSQL(", ")
		}
		firstSet = false
		writeNewETagAssignment(b, etagCol, uAlias, newETagAlias, newETagInfo.allSet)
	}
	for _, assign := range sets {
		if !firstSet {
			b.writeSQL(", ")
		}
		firstSet = false
		b.writeBareColumn(assign.col)
		b.writeSQL(" = ")
		b.writeArg(assign.value)
	}
}

func writeNewETagAssignment(b *sqlBuilder, etagCol *Column, uAlias, newETagAlias Ident, allSet bool) {
	b.writeBareColumn(etagCol)
	if allSet {
		b.writeSQL(" = ")
		b.writeQualified(uAlias, newETagAlias)
		return
	}
	b.writeSQL(" = COALESCE(")
	b.writeQualified(uAlias, newETagAlias)
	b.writeSQL(", ")
	b.writeQualifiedColumn(etagCol)
	b.writeByte(')')
}

func collectUpdateSourceAliases(
	pkAliases, valAliases []Ident,
	etagInfo, newETagInfo etagPresence,
	etagAlias, newETagAlias, ordAlias Ident,
	withOrd bool,
) []Ident {
	aliases := make([]Ident, 0, len(pkAliases)+len(valAliases)+3)
	aliases = append(aliases, pkAliases...)
	aliases = append(aliases, valAliases...)
	if etagInfo.anySet {
		aliases = append(aliases, etagAlias)
	}
	if newETagInfo.anySet {
		aliases = append(aliases, newETagAlias)
	}
	if withOrd {
		aliases = append(aliases, ordAlias)
	}
	return aliases
}

func writeBatchUpdateArraySource(
	b *sqlBuilder,
	pkCols []*Column,
	kept []keptUpdateCol,
	etagCol *Column,
	etagInfo, newETagInfo etagPresence,
	rows []BatchUpdateRow,
	uAlias Ident,
	sourceAliases []Ident,
	withOrd bool,
) {
	b.writeSQL("UNNEST(")
	argIdx := 0
	for colIdx, col := range pkCols {
		writeBatchArrayArg(b, &argIdx, col.PGType().ArrayType(), len(rows), func(i int) any {
			return normalizeArg(rows[i].Key[colIdx])
		})
	}
	for _, k := range kept {
		writeBatchArrayArg(b, &argIdx, k.col.PGType().ArrayType(), len(rows), func(i int) any {
			return normalizeArg(rows[i].Values[k.origIdx])
		})
	}
	if etagInfo.anySet {
		writeBatchArrayArg(b, &argIdx, etagCol.PGType().ArrayType(), len(rows), func(i int) any {
			return etagArgValue(rows[i].ETag)
		})
	}
	if newETagInfo.anySet {
		writeBatchArrayArg(b, &argIdx, etagCol.PGType().ArrayType(), len(rows), func(i int) any {
			return etagArgValue(rows[i].NewETag)
		})
	}
	b.writeByte(')')
	if withOrd {
		b.writeSQL(" WITH ORDINALITY")
	}
	b.writeSQL(" AS ")
	writeAliasIdentList(b, uAlias, sourceAliases)
}

func writeBatchArrayArg(b *sqlBuilder, argIdx *int, arrType PGType, n int, at func(int) any) {
	if *argIdx > 0 {
		b.writeSQL(", ")
	}
	*argIdx++
	vals := make([]any, n)
	for i := range n {
		vals[i] = at(i)
	}
	b.writeArgCast(vals, arrType)
}

func etagArgValue(tag etag.ETag) any {
	if tag.IsZero() {
		return nil
	}
	return tag.String()
}

func writeBatchUpdateScalarSource(
	b *sqlBuilder,
	pkCols []*Column,
	kept []keptUpdateCol,
	etagCol *Column,
	etagInfo, newETagInfo etagPresence,
	rows []BatchUpdateRow,
	uAlias Ident,
	sourceAliases []Ident,
	withOrd bool,
) {
	b.writeSQL("(VALUES ")
	for rowIdx, r := range rows {
		if rowIdx > 0 {
			b.writeSQL(", ")
		}
		b.writeByte('(')
		valIdx := 0
		for colIdx, col := range pkCols {
			writeBatchScalarCell(b, &valIdx, normalizeArg(r.Key[colIdx]), col.PGType())
		}
		for _, k := range kept {
			writeBatchScalarCell(b, &valIdx, normalizeArg(r.Values[k.origIdx]), k.col.PGType())
		}
		if etagInfo.anySet {
			writeBatchScalarCell(b, &valIdx, etagArgValue(r.ETag), etagCol.PGType())
		}
		if newETagInfo.anySet {
			writeBatchScalarCell(b, &valIdx, etagArgValue(r.NewETag), etagCol.PGType())
		}
		if withOrd {
			if valIdx > 0 {
				b.writeSQL(", ")
			}
			b.writeSQL(strconv.Itoa(rowIdx + 1))
		}
		b.writeByte(')')
	}
	b.writeSQL(") AS ")
	writeAliasIdentList(b, uAlias, sourceAliases)
}

func writeBatchScalarCell(b *sqlBuilder, valIdx *int, val any, pgType PGType) {
	if *valIdx > 0 {
		b.writeSQL(", ")
	}
	*valIdx++
	b.writeArgCast(val, pgType)
}

func writeBatchETagPredicate(b *sqlBuilder, etagCol *Column, uAlias, etagAlias Ident, allSet bool) {
	if allSet {
		b.writeSQL(" AND ")
		b.writeQualifiedColumn(etagCol)
		b.writeSQL(" = ")
		b.writeQualified(uAlias, etagAlias)
		b.writeSQL(" AND left(")
		b.writeQualified(uAlias, etagAlias)
		b.writeSQL(", 2) <> 'W/'")
		return
	}
	b.writeSQL(" AND (")
	b.writeQualified(uAlias, etagAlias)
	b.writeSQL(" IS NULL OR (")
	b.writeQualifiedColumn(etagCol)
	b.writeSQL(" = ")
	b.writeQualified(uAlias, etagAlias)
	b.writeSQL(" AND left(")
	b.writeQualified(uAlias, etagAlias)
	b.writeSQL(", 2) <> 'W/'))")
}

func writeSingleKeyPredicate[K any](b *sqlBuilder, mode BindMode, pkCol *Column, keys []K) {
	b.writeColumn(pkCol)
	if mode == BindArray {
		b.writeSQL(" = ANY(")
		b.writeArgCast(cloneTypedKeys(keys), pkCol.PGType().ArrayType())
		b.writeByte(')')
		return
	}
	b.writeSQL(" IN (")
	for i, k := range keys {
		if i > 0 {
			b.writeSQL(", ")
		}
		b.writeArg(normalizeArg(k))
	}
	b.writeByte(')')
}

func writeSingleKeyOrdSource[K any](b *sqlBuilder, mode BindMode, pkCol *Column, keys []K, uAlias, pkAlias, ordAlias Ident) {
	if mode == BindArray {
		b.writeSQL("UNNEST(")
		b.writeArgCast(cloneTypedKeys(keys), pkCol.PGType().ArrayType())
		b.writeSQL(") WITH ORDINALITY AS ")
		writeAliasIdentList(b, uAlias, nil, pkAlias, ordAlias)
		return
	}
	b.writeSQL("(VALUES ")
	for i, k := range keys {
		if i > 0 {
			b.writeSQL(", ")
		}
		b.writeByte('(')
		b.writeArgCast(normalizeArg(k), pkCol.PGType())
		b.writeSQL(", ")
		b.writeSQL(strconv.Itoa(i + 1))
		b.writeByte(')')
	}
	b.writeSQL(") AS ")
	writeAliasIdentList(b, uAlias, nil, pkAlias, ordAlias)
}

func buildDeleteNoReturning[K any](b *sqlBuilder, t *Table, cfg batchCommon, pkCol *Column, keys []K) (Clause, error) {
	b.writeSQL("DELETE FROM ")
	b.writeTable(t.Ref())
	b.writeSQL(" WHERE ")
	writeSingleKeyPredicate(b, cfg.bindMode, pkCol, keys)
	hasWhere := true
	appendWhereClauses(b, &hasWhere, cfg.wheres)
	return buildAndVerifyParams(b, cfg.offset)
}

func buildDeleteReturning[K any](b *sqlBuilder, t *Table, cfg batchCommon, pkCol *Column, retCols []*Column, keys []K) (Clause, error) {
	uAlias := pickAlias("_u", t)
	deletedAlias := pickAlias("_deleted", t, uAlias.Raw())
	pkAlias := pickAlias("_k0", t, uAlias.Raw(), deletedAlias.Raw())
	ordAlias := pickAlias("_ord", t, uAlias.Raw(), deletedAlias.Raw(), pkAlias.Raw())
	plannedRet := planCTEReturning(t, retCols, uAlias.Raw(), deletedAlias.Raw(), pkAlias.Raw(), ordAlias.Raw())

	b.writeSQL("WITH ")
	b.writeIdent(deletedAlias)
	b.writeSQL(" AS (DELETE FROM ")
	b.writeTable(t.Ref())
	b.writeSQL(" USING ")
	writeSingleKeyOrdSource(b, cfg.bindMode, pkCol, keys, uAlias, pkAlias, ordAlias)
	b.writeSQL(" WHERE ")
	b.writeQualifiedColumn(pkCol)
	b.writeSQL(" = ")
	b.writeQualified(uAlias, pkAlias)
	hasWhere := true
	appendWhereClauses(b, &hasWhere, cfg.wheres)
	writeCTEReturning(b, plannedRet, uAlias, ordAlias)
	writeCTEOuterSelect(b, plannedRet, deletedAlias, ordAlias)
	return buildAndVerifyParams(b, cfg.offset)
}

func buildDeleteRowsQuery(
	t *Table,
	cfg batchCommon,
	pkCols []*Column,
	etagCol *Column,
	etagInfo etagPresence,
	retCols []*Column,
	rows []BatchDeleteRow,
) (Clause, error) {
	etagArgs := 0
	if etagInfo.anySet {
		etagArgs = 1
	}
	if err := checkRowsMutationBudget(cfg, pkCols, etagCol, etagArgs, cfg.whereArgCount(), len(rows)); err != nil {
		return Clause{}, err
	}

	b, err := newSQLBuilder(cfg.offset)
	if err != nil {
		return Clause{}, err
	}

	hasReturning := len(retCols) > 0
	uAlias := pickAlias("_u", t)
	used := []string{uAlias.Raw()}
	var deletedAlias, ordAlias, etagAlias Ident
	var plannedRet []cteRetCol
	if hasReturning {
		deletedAlias = pickAlias("_deleted", t, used...)
		used = append(used, deletedAlias.Raw())
		ordAlias = pickAlias("_ord", t, used...)
		used = append(used, ordAlias.Raw())
		plannedRet = planCTEReturning(t, retCols, used...)
	}
	pkAliases := pickIndexedAliases("_k", len(pkCols), t, &used)
	if etagInfo.anySet {
		etagAlias = pickAlias("_etag", t, used...)
	}
	sourceAliases := deleteRowsSourceAliases(pkAliases, etagInfo, etagAlias, ordAlias, hasReturning)

	if hasReturning {
		b.writeSQL("WITH ")
		b.writeIdent(deletedAlias)
		b.writeSQL(" AS (")
	}

	b.writeSQL("DELETE FROM ")
	b.writeTable(t.Ref())
	b.writeSQL(" USING ")
	if cfg.bindMode == BindArray {
		writeDeleteRowsArraySource(b, pkCols, etagCol, etagInfo, rows, uAlias, sourceAliases, hasReturning)
	} else {
		writeDeleteRowsScalarSource(b, pkCols, etagCol, etagInfo, rows, uAlias, sourceAliases, hasReturning)
	}

	b.writeSQL(" WHERE ")
	for i, col := range pkCols {
		if i > 0 {
			b.writeSQL(" AND ")
		}
		b.writeQualifiedColumn(col)
		b.writeSQL(" = ")
		b.writeQualified(uAlias, pkAliases[i])
	}
	if etagInfo.anySet {
		writeBatchETagPredicate(b, etagCol, uAlias, etagAlias, etagInfo.allSet)
	}
	hasWhere := true
	appendWhereClauses(b, &hasWhere, cfg.wheres)

	if hasReturning {
		writeCTEReturning(b, plannedRet, uAlias, ordAlias)
		writeCTEOuterSelect(b, plannedRet, deletedAlias, ordAlias)
	}
	return buildAndVerifyParams(b, cfg.offset)
}

func deleteRowsSourceAliases(pkAliases []Ident, etagInfo etagPresence, etagAlias, ordAlias Ident, withOrd bool) []Ident {
	aliases := make([]Ident, 0, len(pkAliases)+2)
	aliases = append(aliases, pkAliases...)
	if etagInfo.anySet {
		aliases = append(aliases, etagAlias)
	}
	if withOrd {
		aliases = append(aliases, ordAlias)
	}
	return aliases
}

func writeDeleteRowsArraySource(
	b *sqlBuilder,
	pkCols []*Column,
	etagCol *Column,
	etagInfo etagPresence,
	rows []BatchDeleteRow,
	uAlias Ident,
	sourceAliases []Ident,
	withOrd bool,
) {
	b.writeSQL("UNNEST(")
	argIdx := 0
	for colIdx, col := range pkCols {
		writeBatchArrayArg(b, &argIdx, col.PGType().ArrayType(), len(rows), func(i int) any {
			return normalizeArg(rows[i].Key[colIdx])
		})
	}
	if etagInfo.anySet {
		writeBatchArrayArg(b, &argIdx, etagCol.PGType().ArrayType(), len(rows), func(i int) any {
			return etagArgValue(rows[i].ETag)
		})
	}
	b.writeByte(')')
	if withOrd {
		b.writeSQL(" WITH ORDINALITY")
	}
	b.writeSQL(" AS ")
	writeAliasIdentList(b, uAlias, sourceAliases)
}

func writeDeleteRowsScalarSource(
	b *sqlBuilder,
	pkCols []*Column,
	etagCol *Column,
	etagInfo etagPresence,
	rows []BatchDeleteRow,
	uAlias Ident,
	sourceAliases []Ident,
	withOrd bool,
) {
	b.writeSQL("(VALUES ")
	for rowIdx, r := range rows {
		if rowIdx > 0 {
			b.writeSQL(", ")
		}
		b.writeByte('(')
		valIdx := 0
		for colIdx, col := range pkCols {
			writeBatchScalarCell(b, &valIdx, normalizeArg(r.Key[colIdx]), col.PGType())
		}
		if etagInfo.anySet {
			writeBatchScalarCell(b, &valIdx, etagArgValue(r.ETag), etagCol.PGType())
		}
		if withOrd {
			b.writeSQL(", ")
			b.writeSQL(strconv.Itoa(rowIdx + 1))
		}
		b.writeByte(')')
	}
	b.writeSQL(") AS ")
	writeAliasIdentList(b, uAlias, sourceAliases)
}

func buildSoftDeleteNoReturning[K any](
	b *sqlBuilder,
	t *Table,
	cfg batchCommon,
	pkCol, delCol, purgeCol *Column,
	state corelifecycle.SoftDeleteState,
	sets []resolvedSet,
	keys []K,
) (Clause, error) {
	b.writeSQL("UPDATE ")
	b.writeTable(t.Ref())
	writeBatchSoftDeleteSet(b, delCol, purgeCol, state, nil, etagPresence{}, Ident{}, Ident{}, sets)
	b.writeSQL(" WHERE ")
	writeSingleKeyPredicate(b, cfg.bindMode, pkCol, keys)
	b.writeSQL(" AND ")
	b.writeColumn(delCol)
	b.writeSQL(" IS NULL")
	hasWhere := true
	appendWhereClauses(b, &hasWhere, cfg.wheres)
	return buildAndVerifyParams(b, cfg.offset)
}

func buildSoftDeleteReturning[K any](
	b *sqlBuilder,
	t *Table,
	cfg batchCommon,
	pkCol, delCol, purgeCol *Column,
	state corelifecycle.SoftDeleteState,
	sets []resolvedSet,
	retCols []*Column,
	keys []K,
) (Clause, error) {
	uAlias := pickAlias("_u", t)
	updatedAlias := pickAlias("_updated", t, uAlias.Raw())
	pkAlias := pickAlias("_k0", t, uAlias.Raw(), updatedAlias.Raw())
	ordAlias := pickAlias("_ord", t, uAlias.Raw(), updatedAlias.Raw(), pkAlias.Raw())
	plannedRet := planCTEReturning(t, retCols, uAlias.Raw(), updatedAlias.Raw(), pkAlias.Raw(), ordAlias.Raw())

	b.writeSQL("WITH ")
	b.writeIdent(updatedAlias)
	b.writeSQL(" AS (UPDATE ")
	b.writeTable(t.Ref())
	writeBatchSoftDeleteSet(b, delCol, purgeCol, state, nil, etagPresence{}, Ident{}, Ident{}, sets)
	b.writeSQL(" FROM ")
	writeSingleKeyOrdSource(b, cfg.bindMode, pkCol, keys, uAlias, pkAlias, ordAlias)
	b.writeSQL(" WHERE ")
	b.writeQualifiedColumn(pkCol)
	b.writeSQL(" = ")
	b.writeQualified(uAlias, pkAlias)
	b.writeSQL(" AND ")
	b.writeQualifiedColumn(delCol)
	b.writeSQL(" IS NULL")
	hasWhere := true
	appendWhereClauses(b, &hasWhere, cfg.wheres)
	writeCTEReturning(b, plannedRet, uAlias, ordAlias)
	writeCTEOuterSelect(b, plannedRet, updatedAlias, ordAlias)
	return buildAndVerifyParams(b, cfg.offset)
}

func buildSoftDeleteRowsQuery(
	t *Table,
	cfg batchCommon,
	pkCols []*Column,
	delCol, purgeCol *Column,
	state corelifecycle.SoftDeleteState,
	etagCol *Column,
	etagInfo, newETagInfo etagPresence,
	sets []resolvedSet,
	retCols []*Column,
	rows []BatchSoftDeleteRow,
) (Clause, error) {
	etagArgs := 0
	if etagInfo.anySet {
		etagArgs++
	}
	if newETagInfo.anySet {
		etagArgs++
	}
	fixedArgs := softDeleteFixedArgCount(state, sets, cfg)
	if err := checkRowsMutationBudget(cfg, pkCols, etagCol, etagArgs, fixedArgs, len(rows)); err != nil {
		return Clause{}, err
	}

	b, err := newSQLBuilder(cfg.offset)
	if err != nil {
		return Clause{}, err
	}

	hasReturning := len(retCols) > 0
	uAlias := pickAlias("_u", t)
	used := []string{uAlias.Raw()}
	var updatedAlias, ordAlias, etagAlias, newETagAlias Ident
	var plannedRet []cteRetCol
	if hasReturning {
		updatedAlias = pickAlias("_updated", t, used...)
		used = append(used, updatedAlias.Raw())
		ordAlias = pickAlias("_ord", t, used...)
		used = append(used, ordAlias.Raw())
		plannedRet = planCTEReturning(t, retCols, used...)
	}
	pkAliases := pickIndexedAliases("_k", len(pkCols), t, &used)
	if etagInfo.anySet {
		etagAlias = pickAlias("_etag", t, used...)
		used = append(used, etagAlias.Raw())
	}
	if newETagInfo.anySet {
		newETagAlias = pickAlias("_new_etag", t, used...)
	}
	sourceAliases := softDeleteRowsSourceAliases(pkAliases, etagInfo, newETagInfo, etagAlias, newETagAlias, ordAlias, hasReturning)

	if hasReturning {
		b.writeSQL("WITH ")
		b.writeIdent(updatedAlias)
		b.writeSQL(" AS (")
	}

	b.writeSQL("UPDATE ")
	b.writeTable(t.Ref())
	writeBatchSoftDeleteSet(b, delCol, purgeCol, state, etagCol, newETagInfo, uAlias, newETagAlias, sets)
	b.writeSQL(" FROM ")
	if cfg.bindMode == BindArray {
		writeSoftDeleteRowsArraySource(b, pkCols, etagCol, etagInfo, newETagInfo, rows, uAlias, sourceAliases, hasReturning)
	} else {
		writeSoftDeleteRowsScalarSource(b, pkCols, etagCol, etagInfo, newETagInfo, rows, uAlias, sourceAliases, hasReturning)
	}

	b.writeSQL(" WHERE ")
	for i, col := range pkCols {
		if i > 0 {
			b.writeSQL(" AND ")
		}
		b.writeQualifiedColumn(col)
		b.writeSQL(" = ")
		b.writeQualified(uAlias, pkAliases[i])
	}
	b.writeSQL(" AND ")
	b.writeQualifiedColumn(delCol)
	b.writeSQL(" IS NULL")
	if etagInfo.anySet {
		writeBatchETagPredicate(b, etagCol, uAlias, etagAlias, etagInfo.allSet)
	}
	hasWhere := true
	appendWhereClauses(b, &hasWhere, cfg.wheres)

	if hasReturning {
		writeCTEReturning(b, plannedRet, uAlias, ordAlias)
		writeCTEOuterSelect(b, plannedRet, updatedAlias, ordAlias)
	}
	return buildAndVerifyParams(b, cfg.offset)
}

func writeBatchSoftDeleteSet(
	b *sqlBuilder,
	delCol, purgeCol *Column,
	state corelifecycle.SoftDeleteState,
	etagCol *Column,
	newETagInfo etagPresence,
	uAlias, newETagAlias Ident,
	sets []resolvedSet,
) {
	b.writeSQL(" SET ")
	b.writeBareColumn(delCol)
	b.writeSQL(" = ")
	b.writeArg(state.DeleteTime.UTC())
	if purgeCol != nil {
		b.writeSQL(", ")
		b.writeBareColumn(purgeCol)
		if state.PurgeTime.IsZero() {
			b.writeSQL(" = NULL")
		} else {
			b.writeSQL(" = ")
			b.writeArg(state.PurgeTime.UTC())
		}
	}
	if newETagInfo.anySet {
		b.writeSQL(", ")
		writeNewETagAssignment(b, etagCol, uAlias, newETagAlias, newETagInfo.allSet)
	}
	for _, assign := range sets {
		b.writeSQL(", ")
		b.writeBareColumn(assign.col)
		b.writeSQL(" = ")
		b.writeArg(assign.value)
	}
}

func softDeleteRowsSourceAliases(pkAliases []Ident, etagInfo, newETagInfo etagPresence, etagAlias, newETagAlias, ordAlias Ident, withOrd bool) []Ident {
	aliases := make([]Ident, 0, len(pkAliases)+3)
	aliases = append(aliases, pkAliases...)
	if etagInfo.anySet {
		aliases = append(aliases, etagAlias)
	}
	if newETagInfo.anySet {
		aliases = append(aliases, newETagAlias)
	}
	if withOrd {
		aliases = append(aliases, ordAlias)
	}
	return aliases
}

func writeSoftDeleteRowsArraySource(
	b *sqlBuilder,
	pkCols []*Column,
	etagCol *Column,
	etagInfo, newETagInfo etagPresence,
	rows []BatchSoftDeleteRow,
	uAlias Ident,
	sourceAliases []Ident,
	withOrd bool,
) {
	b.writeSQL("UNNEST(")
	argIdx := 0
	for colIdx, col := range pkCols {
		writeBatchArrayArg(b, &argIdx, col.PGType().ArrayType(), len(rows), func(i int) any {
			return normalizeArg(rows[i].Key[colIdx])
		})
	}
	if etagInfo.anySet {
		writeBatchArrayArg(b, &argIdx, etagCol.PGType().ArrayType(), len(rows), func(i int) any {
			return etagArgValue(rows[i].ETag)
		})
	}
	if newETagInfo.anySet {
		writeBatchArrayArg(b, &argIdx, etagCol.PGType().ArrayType(), len(rows), func(i int) any {
			return etagArgValue(rows[i].NewETag)
		})
	}
	b.writeByte(')')
	if withOrd {
		b.writeSQL(" WITH ORDINALITY")
	}
	b.writeSQL(" AS ")
	writeAliasIdentList(b, uAlias, sourceAliases)
}

func writeSoftDeleteRowsScalarSource(
	b *sqlBuilder,
	pkCols []*Column,
	etagCol *Column,
	etagInfo, newETagInfo etagPresence,
	rows []BatchSoftDeleteRow,
	uAlias Ident,
	sourceAliases []Ident,
	withOrd bool,
) {
	b.writeSQL("(VALUES ")
	for rowIdx, r := range rows {
		if rowIdx > 0 {
			b.writeSQL(", ")
		}
		b.writeByte('(')
		valIdx := 0
		for colIdx, col := range pkCols {
			writeBatchScalarCell(b, &valIdx, normalizeArg(r.Key[colIdx]), col.PGType())
		}
		if etagInfo.anySet {
			writeBatchScalarCell(b, &valIdx, etagArgValue(r.ETag), etagCol.PGType())
		}
		if newETagInfo.anySet {
			writeBatchScalarCell(b, &valIdx, etagArgValue(r.NewETag), etagCol.PGType())
		}
		if withOrd {
			b.writeSQL(", ")
			b.writeSQL(strconv.Itoa(rowIdx + 1))
		}
		b.writeByte(')')
	}
	b.writeSQL(") AS ")
	writeAliasIdentList(b, uAlias, sourceAliases)
}

func resolveBatchSoftDeleteColumns(
	t *Table,
	opt BatchSoftDeleteOptions,
	state corelifecycle.SoftDeleteState,
	reservedETag *Column,
) (*Column, *Column, []resolvedSet, []*Column, error) {
	delCol, err := requireWritableTableColumn(t, defaultField(opt.DeleteTimeField, DefaultDeleteTimeField))
	if err != nil {
		return nil, nil, nil, nil, err
	}
	purgeCol, hasPurgeCol, err := resolveOptionalPurgeColumn(t, opt.PurgeTimeField, !state.PurgeTime.IsZero())
	if err != nil {
		return nil, nil, nil, nil, err
	}
	if hasPurgeCol && purgeCol == delCol {
		return nil, nil, nil, nil, fmt.Errorf("%w: delete time and purge time must map to distinct columns", ErrInvalidOption)
	}
	var sets []resolvedSet
	if len(opt.Set) > 0 {
		reserved := make(map[*Column]struct{}, 3)
		reserved[delCol] = struct{}{}
		if hasPurgeCol {
			reserved[purgeCol] = struct{}{}
		}
		if reservedETag != nil {
			reserved[reservedETag] = struct{}{}
		}
		sets, err = resolveSetMap(t, opt.Set, reserved)
		if err != nil {
			return nil, nil, nil, nil, err
		}
	}
	retCols, err := resolveLifecycleReturning(t, opt.Returning, opt.ReturningAll)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	return delCol, purgeCol, sets, retCols, nil
}

func softDeleteFixedArgCount(state corelifecycle.SoftDeleteState, sets []resolvedSet, cfg batchCommon) int {
	n := 1 + len(sets) + cfg.whereArgCount()
	if !state.PurgeTime.IsZero() {
		n++
	}
	return n
}

func validateBatchSoftDeleteState(state corelifecycle.SoftDeleteState) error {
	if !state.IsDeleted() {
		return fmt.Errorf("%w: %w: delete time must not be zero", ErrInvalidState, corelifecycle.ErrInvalidSoftDeleteState)
	}
	if err := state.Validate(); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidState, err)
	}
	return nil
}

func validateRowKey(rowIdx int, key []any, pkLen int) error {
	if len(key) != pkLen {
		return fmt.Errorf("%w: row %d key has %d values, want %d", ErrInvalidKey, rowIdx, len(key), pkLen)
	}
	for j, kv := range key {
		if kv == nil {
			return fmt.Errorf("%w: row %d key value at index %d must not be nil", ErrInvalidKey, rowIdx, j)
		}
	}
	return nil
}

func validateBatchUpdateRows(rows []BatchUpdateRow, pkLen, valueLen int, requireETag bool) (etagPresence, etagPresence, error) {
	etagPres := etagPresence{allSet: true}
	newETagPres := etagPresence{allSet: true}
	for i, r := range rows {
		if err := validateRowKey(i, r.Key, pkLen); err != nil {
			return etagPresence{}, etagPresence{}, err
		}
		if len(r.Values) != valueLen {
			return etagPresence{}, etagPresence{}, fmt.Errorf("%w: row %d has %d values, want %d", ErrInvalidRow, i, len(r.Values), valueLen)
		}
		if r.ETag.IsZero() {
			if requireETag {
				return etagPresence{}, etagPresence{}, fmt.Errorf("%w: row %d ETag must not be zero", ErrMissingETag, i)
			}
			etagPres.allSet = false
		} else {
			etagPres.anySet = true
		}
		if r.NewETag.IsZero() {
			newETagPres.allSet = false
		} else {
			newETagPres.anySet = true
		}
	}
	if !etagPres.anySet {
		etagPres.allSet = false
	}
	if !newETagPres.anySet {
		newETagPres.allSet = false
	}
	return etagPres, newETagPres, nil
}

func validateBatchDeleteRows(rows []BatchDeleteRow, pkLen int, requireETag bool) (etagPresence, error) {
	etagPres := etagPresence{allSet: true}
	for i, r := range rows {
		if err := validateRowKey(i, r.Key, pkLen); err != nil {
			return etagPresence{}, err
		}
		if r.ETag.IsZero() {
			if requireETag {
				return etagPresence{}, fmt.Errorf("%w: row %d ETag must not be zero", ErrMissingETag, i)
			}
			etagPres.allSet = false
		} else {
			etagPres.anySet = true
		}
	}
	if !etagPres.anySet {
		etagPres.allSet = false
	}
	return etagPres, nil
}

func validateBatchSoftDeleteRows(rows []BatchSoftDeleteRow, pkLen int, requireETag bool) (etagPresence, etagPresence, error) {
	etagPres := etagPresence{allSet: true}
	newETagPres := etagPresence{allSet: true}
	for i, r := range rows {
		if err := validateRowKey(i, r.Key, pkLen); err != nil {
			return etagPresence{}, etagPresence{}, err
		}
		if r.ETag.IsZero() {
			if requireETag {
				return etagPresence{}, etagPresence{}, fmt.Errorf("%w: row %d ETag must not be zero", ErrMissingETag, i)
			}
			etagPres.allSet = false
		} else {
			etagPres.anySet = true
		}
		if r.NewETag.IsZero() {
			newETagPres.allSet = false
		} else {
			newETagPres.anySet = true
		}
	}
	if !etagPres.anySet {
		etagPres.allSet = false
	}
	if !newETagPres.anySet {
		newETagPres.allSet = false
	}
	return etagPres, newETagPres, nil
}

func cloneTypedKeys[K any](keys []K) []K {
	cloned := slices.Clone(keys)
	switch typed := any(cloned).(type) {
	case []time.Time:
		for i := range typed {
			typed[i] = typed[i].UTC()
		}
	case []*time.Time:
		for i, p := range typed {
			if p != nil {
				utc := p.UTC()
				typed[i] = &utc
			}
		}
	case []any:
		for i, v := range typed {
			typed[i] = normalizeArg(v)
		}
	}
	return cloned
}

func validateTypedKeys[K any](keys []K) error {
	kind := reflect.TypeFor[K]().Kind()
	if kind == reflect.Pointer {
		for i, k := range keys {
			if reflect.ValueOf(k).IsNil() {
				return fmt.Errorf("%w: key at row %d must not be nil", ErrInvalidKey, i)
			}
		}
		return nil
	}
	if kind == reflect.Interface {
		for i, k := range keys {
			if any(k) == nil {
				return fmt.Errorf("%w: key at row %d must not be nil", ErrInvalidKey, i)
			}
			if rv := reflect.ValueOf(k); rv.Kind() == reflect.Pointer && rv.IsNil() {
				return fmt.Errorf("%w: key at row %d must not be nil", ErrInvalidKey, i)
			}
		}
	}
	return nil
}

func pickIndexedAliases(prefix string, count int, t *Table, used *[]string) []Ident {
	if count == 0 {
		return nil
	}
	out := make([]Ident, count)
	for i := range count {
		id := pickAlias(prefix+strconv.Itoa(i), t, *used...)
		*used = append(*used, id.Raw())
		out[i] = id
	}
	return out
}

func writeAliasIdentList(b *sqlBuilder, uAlias Ident, cols []Ident, extra ...Ident) {
	b.writeIdent(uAlias)
	b.writeByte('(')
	for i, id := range cols {
		if i > 0 {
			b.writeSQL(", ")
		}
		b.writeIdent(id)
	}
	for i, id := range extra {
		if len(cols) > 0 || i > 0 {
			b.writeSQL(", ")
		}
		b.writeIdent(id)
	}
	b.writeByte(')')
}

type cteRetCol struct {
	col   *Column
	alias Ident
}

func planCTEReturning(t *Table, retCols []*Column, used ...string) []cteRetCol {
	out := make([]cteRetCol, len(retCols))
	taken := slices.Clone(used)
	for i, col := range retCols {
		if !col.IsExpression() {
			out[i] = cteRetCol{col: col, alias: col.Name()}
			taken = append(taken, col.Name().Raw())
			continue
		}
		var alias Ident
		if !col.Name().IsZero() && !slices.Contains(taken, col.Name().Raw()) {
			alias = col.Name()
		} else {
			alias = pickAlias("_expr_"+strconv.Itoa(i), t, taken...)
		}
		taken = append(taken, alias.Raw())
		out[i] = cteRetCol{col: col, alias: alias}
	}
	return out
}

func writeCTEReturning(b *sqlBuilder, planned []cteRetCol, uAlias, ordAlias Ident) {
	b.writeSQL(" RETURNING ")
	for i, item := range planned {
		if i > 0 {
			b.writeSQL(", ")
		}
		b.writeQualifiedColumn(item.col)
		if item.col.IsExpression() {
			b.writeSQL(" AS ")
			b.writeIdent(item.alias)
		}
	}
	b.writeSQL(", ")
	b.writeQualified(uAlias, ordAlias)
}

func writeCTEOuterSelect(b *sqlBuilder, planned []cteRetCol, cteAlias, ordAlias Ident) {
	b.writeSQL(") SELECT ")
	for i, item := range planned {
		if i > 0 {
			b.writeSQL(", ")
		}
		b.writeIdent(item.alias)
	}
	b.writeSQL(" FROM ")
	b.writeIdent(cteAlias)
	b.writeSQL(" ORDER BY ")
	b.writeIdent(ordAlias)
	b.writeSQL(" ASC")
}
