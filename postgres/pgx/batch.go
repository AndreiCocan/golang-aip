package aippgx

import (
	"context"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/AndreiCocan/golang-aip/postgres"
)

// Queryer is the minimal query execution interface shared by [*pgxpool.Pool],
// [*pgx.Conn], and [pgx.Tx].
type Queryer interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// DB combines [Queryer] and [TxBeginner]. It is satisfied by [*pgxpool.Pool],
// [*pgx.Conn], and [pgx.Tx].
type DB interface {
	Queryer
	TxBeginner
}

// BatchSender dispatches a [*pgx.Batch] and returns its [pgx.BatchResults].
// It is satisfied by [*pgxpool.Pool], [*pgx.Conn], and [pgx.Tx].
type BatchSender interface {
	SendBatch(ctx context.Context, b *pgx.Batch) pgx.BatchResults
}

// CopyFromer executes PostgreSQL COPY FROM bulk inserts.
// It is satisfied by [*pgxpool.Pool], [*pgx.Conn], and [pgx.Tx].
type CopyFromer interface {
	CopyFrom(ctx context.Context, tableName pgx.Identifier, columnNames []string, rowSrc pgx.CopyFromSource) (int64, error)
}

// QueueClause validates clause and appends it to b with a cloned argument slice.
// A nil batch returns [ErrInvalidOption]; an empty SQL string returns
// [postgres.ErrInvalidClause].
func QueueClause(b *pgx.Batch, clause postgres.Clause) (*pgx.QueuedQuery, error) {
	if b == nil {
		return nil, fmt.Errorf("%w: batch must not be nil", ErrInvalidOption)
	}
	if clause.SQL == "" {
		return nil, fmt.Errorf("%w: clause SQL must not be empty", postgres.ErrInvalidClause)
	}
	var args []any
	if len(clause.Args) > 0 {
		args = slices.Clone(clause.Args)
	}
	return b.Queue(clause.SQL, args...), nil
}

// QueueClauses validates all clauses before appending any of them to b.
// A nil batch returns [ErrInvalidOption]; any empty SQL clause returns
// [postgres.ErrInvalidClause] without modifying b.
func QueueClauses(b *pgx.Batch, clauses ...postgres.Clause) ([]*pgx.QueuedQuery, error) {
	if b == nil {
		return nil, fmt.Errorf("%w: batch must not be nil", ErrInvalidOption)
	}
	for i, clause := range clauses {
		if clause.SQL == "" {
			return nil, fmt.Errorf("%w: clause %d SQL must not be empty", postgres.ErrInvalidClause, i)
		}
	}
	if len(clauses) == 0 {
		return nil, nil
	}
	queued := make([]*pgx.QueuedQuery, len(clauses))
	for i, clause := range clauses {
		var args []any
		if len(clause.Args) > 0 {
			args = slices.Clone(clause.Args)
		}
		queued[i] = b.Queue(clause.SQL, args...)
	}
	return queued, nil
}

// SendClauses queues clauses into a single [*pgx.Batch], sends it through
// sender, executes each statement in order, and returns the resulting
// [pgconn.CommandTag] slice. An empty clause list returns (nil, nil) without
// invoking sender. A nil ctx or sender returns [ErrInvalidOption]; an empty
// clause SQL string returns [postgres.ErrInvalidClause]. Any execution or
// batch close error is returned immediately.
func SendClauses(ctx context.Context, sender BatchSender, clauses ...postgres.Clause) ([]pgconn.CommandTag, error) {
	if ctx == nil {
		return nil, fmt.Errorf("%w: context must not be nil", ErrInvalidOption)
	}
	if sender == nil {
		return nil, fmt.Errorf("%w: batch sender must not be nil", ErrInvalidOption)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for i, clause := range clauses {
		if clause.SQL == "" {
			return nil, fmt.Errorf("%w: clause %d SQL must not be empty", postgres.ErrInvalidClause, i)
		}
	}
	if len(clauses) == 0 {
		return nil, nil
	}

	batch := &pgx.Batch{
		QueuedQueries: make([]*pgx.QueuedQuery, 0, len(clauses)),
	}
	for _, clause := range clauses {
		var args []any
		if len(clause.Args) > 0 {
			args = slices.Clone(clause.Args)
		}
		batch.Queue(clause.SQL, args...)
	}

	br := sender.SendBatch(ctx, batch)
	tags := make([]pgconn.CommandTag, len(clauses))
	for i := range clauses {
		tag, err := br.Exec()
		if err != nil {
			_ = br.Close()
			return nil, err
		}
		tags[i] = tag
	}
	if err := br.Close(); err != nil {
		return nil, err
	}
	return tags, nil
}

// CopyConfig configures column selection for [CopyColumns], [CopyFromRows],
// and [CopyFromSource].
//
// The zero value selects all non-expression physical columns in table
// declaration order.
type CopyConfig struct {
	// Fields selects the ordered schema field paths to copy. A nil slice
	// selects all physical columns; a non-nil empty slice fails validation with
	// [ErrInvalidOption]. Unknown, duplicate, or expression fields fail with
	// [ErrInvalidColumn].
	Fields []string
}

func resolveCopyConfig(cfg []CopyConfig) (CopyConfig, error) {
	if len(cfg) > 1 {
		return CopyConfig{}, fmt.Errorf("%w: at most one CopyConfig may be provided", ErrInvalidOption)
	}
	if len(cfg) == 0 {
		return CopyConfig{}, nil
	}
	if cfg[0].Fields != nil && len(cfg[0].Fields) == 0 {
		return CopyConfig{}, fmt.Errorf("%w: copy fields must not be empty", ErrInvalidOption)
	}
	return cfg[0], nil
}

// CopyColumns resolves the [pgx.Identifier] table reference and physical column
// names from s for use with PostgreSQL COPY FROM. When cfg is omitted or
// [CopyConfig.Fields] is nil, all non-expression columns in declaration order
// are included. Passing a nil table, more than one [CopyConfig], or a non-nil
// empty [CopyConfig.Fields] returns [ErrInvalidOption].
func CopyColumns(s *postgres.Table, cfg ...CopyConfig) (pgx.Identifier, []string, error) {
	if s == nil {
		return nil, nil, fmt.Errorf("%w: table must not be nil", ErrInvalidOption)
	}
	copyCfg, err := resolveCopyConfig(cfg)
	if err != nil {
		return nil, nil, err
	}

	tableRef := s.Ref()
	var tableIdent pgx.Identifier
	if !tableRef.PGSchema().IsZero() {
		tableIdent = pgx.Identifier{tableRef.PGSchema().Raw(), tableRef.Name().Raw()}
	} else {
		tableIdent = pgx.Identifier{tableRef.Name().Raw()}
	}

	if copyCfg.Fields != nil {
		cols, err := resolveCopyFieldColumns(s, copyCfg.Fields)
		if err != nil {
			return nil, nil, err
		}
		return tableIdent, cols, nil
	}

	cols, err := resolveAllCopyColumns(s)
	if err != nil {
		return nil, nil, err
	}
	return tableIdent, cols, nil
}

func resolveCopyFieldColumns(s *postgres.Table, fields []string) ([]string, error) {
	cols := make([]string, 0, len(fields))
	seen := make(map[string]struct{}, len(fields))
	seenCols := make(map[string]struct{}, len(fields))
	for _, fieldPath := range fields {
		col, ok := s.Lookup(fieldPath)
		if !ok {
			return nil, fmt.Errorf("%w: field %q not found in schema", ErrInvalidColumn, fieldPath)
		}
		if col.IsExpression() || col.Name().IsZero() {
			return nil, fmt.Errorf("%w: expression column %q cannot be used with COPY", ErrInvalidColumn, fieldPath)
		}
		if _, dup := seen[fieldPath]; dup {
			return nil, fmt.Errorf("%w: duplicate copy field %q", ErrInvalidColumn, fieldPath)
		}
		colName := col.Name().Raw()
		if _, dup := seenCols[colName]; dup {
			return nil, fmt.Errorf("%w: duplicate copy column %q", ErrInvalidColumn, colName)
		}
		seen[fieldPath] = struct{}{}
		seenCols[colName] = struct{}{}
		cols = append(cols, colName)
	}
	return cols, nil
}

func resolveAllCopyColumns(s *postgres.Table) ([]string, error) {
	cols := make([]string, 0, s.Len())
	seenCols := make(map[string]struct{}, s.Len())
	for col := range s.Columns() {
		if col.IsExpression() || col.Name().IsZero() {
			continue
		}
		colName := col.Name().Raw()
		if _, dup := seenCols[colName]; dup {
			return nil, fmt.Errorf("%w: duplicate copy column %q", ErrInvalidColumn, colName)
		}
		seenCols[colName] = struct{}{}
		cols = append(cols, colName)
	}
	if len(cols) == 0 {
		return nil, fmt.Errorf("%w: schema has no physical columns eligible for COPY", ErrInvalidColumn)
	}
	return cols, nil
}

// CopyFromRows validates rows against [CopyColumns] and bulk-inserts them via
// copier. Any row whose length does not match the resolved column count returns
// [ErrInvalidColumn]. An empty rows slice returns (0, nil) without calling
// copier.
func CopyFromRows(
	ctx context.Context,
	copier CopyFromer,
	s *postgres.Table,
	rows [][]any,
	cfg ...CopyConfig,
) (int64, error) {
	if ctx == nil {
		return 0, fmt.Errorf("%w: context must not be nil", ErrInvalidOption)
	}
	if copier == nil {
		return 0, fmt.Errorf("%w: copier must not be nil", ErrInvalidOption)
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	table, cols, err := CopyColumns(s, cfg...)
	if err != nil {
		return 0, err
	}
	for i, row := range rows {
		if len(row) != len(cols) {
			return 0, fmt.Errorf("%w: row %d has %d values, expected %d", ErrInvalidColumn, i, len(row), len(cols))
		}
	}
	if len(rows) == 0 {
		return 0, nil
	}
	return copier.CopyFrom(ctx, table, cols, pgx.CopyFromRows(rows))
}

// CopyFromSource resolves the COPY target table and column list via
// [CopyColumns] and streams rows from src through copier.
func CopyFromSource(
	ctx context.Context,
	copier CopyFromer,
	s *postgres.Table,
	src pgx.CopyFromSource,
	cfg ...CopyConfig,
) (int64, error) {
	if ctx == nil {
		return 0, fmt.Errorf("%w: context must not be nil", ErrInvalidOption)
	}
	if copier == nil {
		return 0, fmt.Errorf("%w: copier must not be nil", ErrInvalidOption)
	}
	if src == nil {
		return 0, fmt.Errorf("%w: copy source must not be nil", ErrInvalidOption)
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	table, cols, err := CopyColumns(s, cfg...)
	if err != nil {
		return 0, err
	}
	return copier.CopyFrom(ctx, table, cols, src)
}
