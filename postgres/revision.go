package postgres

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	corelifecycle "github.com/AndreiCocan/golang-aip/lifecycle"
)

// RevisionsConfig configures a [Revisions] compiler created via [Table.Revisions].
type RevisionsConfig struct {
	ParentFields         []string
	RevisionIDField      string
	SnapshotField        string
	CreateTimeField      string
	AliasTable           *Table
	AliasIDField         string
	AliasRevisionIDField string
	ServerAliases        []string
	DisableLatestAlias   bool
}

// RevisionCommitOptions configures [Revisions.Commit] and [Revisions.Rollback].
type RevisionCommitOptions struct {
	Offset       int
	Set          map[string]any
	Returning    []string
	ReturningAll bool
}

// RevisionGetOptions configures [Revisions.Get].
type RevisionGetOptions struct {
	Offset  int
	Columns []string
	Select  Clause
	Where   []Clause
}

// RevisionListOptions configures [Revisions.List].
type RevisionListOptions struct {
	Offset      int
	Columns     []string
	Select      Clause
	OrderBy     Clause
	Limit       int
	CrossParent bool
	Where       []Clause
}

// RevisionDeleteOptions configures [Revisions.Delete] and [Revisions.DeleteAlias].
type RevisionDeleteOptions struct {
	Offset       int
	Where        []Clause
	Returning    []string
	ReturningAll bool
}

// RevisionAliasOptions configures [Revisions.Alias].
type RevisionAliasOptions struct {
	Offset       int
	Returning    []string
	ReturningAll bool
}

// Revisions compiles SQL statements for immutable resource snapshots, revision
// history listing, rollback, and optional revision aliases.
// A [Revisions] instance is immutable and safe for concurrent use.
type Revisions struct {
	table           *Table
	parentCols      []*Column
	revIDCol        *Column
	snapshotCol     *Column
	createTimeCol   *Column
	aliasTable      *Table
	aliasParentCols []*Column
	aliasIDCol      *Column
	aliasRevIDCol   *Column
	disableLatest   bool
	serverAliases   map[string]struct{}
}

// Revisions creates a [Revisions] SQL compiler backed by t and optional cfg.
// Returns [ErrInvalidTable], [ErrInvalidOption], or [ErrMissingColumn] when
// required revision or alias columns are invalid or missing.
func (t *Table) Revisions(cfg ...RevisionsConfig) (*Revisions, error) {
	if t == nil {
		return nil, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	opt, err := singleOption(cfg, "RevisionsConfig")
	if err != nil {
		return nil, err
	}

	var serverAliases map[string]struct{}
	explicitLatest := false
	for _, alias := range opt.ServerAliases {
		if !isValidServerAlias(alias) {
			return nil, fmt.Errorf("%w: server alias %q is invalid", ErrInvalidOption, alias)
		}
		if alias == corelifecycle.LatestAlias {
			explicitLatest = true
		}
		if serverAliases == nil {
			serverAliases = make(map[string]struct{}, len(opt.ServerAliases))
		}
		serverAliases[alias] = struct{}{}
	}
	if opt.DisableLatestAlias && explicitLatest {
		return nil, fmt.Errorf("%w: DisableLatestAlias conflicts with explicit 'latest' server alias", ErrInvalidOption)
	}

	revIDField := defaultField(opt.RevisionIDField, DefaultRevisionIDField)
	snapshotField := defaultField(opt.SnapshotField, DefaultSnapshotField)
	createTimeField := defaultField(opt.CreateTimeField, DefaultCreateTimeField)
	aliasIDField := defaultField(opt.AliasIDField, DefaultAliasIDField)
	aliasRevField := defaultField(opt.AliasRevisionIDField, revIDField)

	parentCols, err := resolveNonExprDistinctColumns(t, opt.ParentFields, "parent")
	if err != nil {
		return nil, err
	}
	revIDCol, err := requireNonExprColumn(t, revIDField)
	if err != nil {
		return nil, err
	}
	snapshotCol, err := requireNonExprColumn(t, snapshotField)
	if err != nil {
		return nil, err
	}
	createTimeCol, err := requireNonExprColumn(t, createTimeField)
	if err != nil {
		return nil, err
	}
	if err := checkDistinctColumns(parentCols, revIDCol, snapshotCol, createTimeCol); err != nil {
		return nil, err
	}

	r := &Revisions{
		table:         t,
		parentCols:    parentCols,
		revIDCol:      revIDCol,
		snapshotCol:   snapshotCol,
		createTimeCol: createTimeCol,
		disableLatest: opt.DisableLatestAlias,
		serverAliases: serverAliases,
	}

	if opt.AliasTable != nil {
		if err := configureAliasTable(r, opt.AliasTable, opt.ParentFields, aliasIDField, aliasRevField); err != nil {
			return nil, err
		}
	}

	return r, nil
}

// MustRevisions calls [Table.Revisions] and panics on error.
func (t *Table) MustRevisions(cfg ...RevisionsConfig) *Revisions {
	r, err := t.Revisions(cfg...)
	if err != nil {
		panic(err)
	}
	return r
}

func (r *Revisions) isLatest(id string) bool {
	return !r.disableLatest && id == corelifecycle.LatestAlias
}

func (r *Revisions) isServerAlias(id string) bool {
	if r.isLatest(id) {
		return true
	}
	_, ok := r.serverAliases[id]
	return ok
}

func (r *Revisions) validateParentKey(parentKey []any) error {
	if len(parentKey) != len(r.parentCols) {
		return fmt.Errorf("%w: got %d parent key values, want %d", ErrInvalidKey, len(parentKey), len(r.parentCols))
	}
	for i, v := range parentKey {
		if v == nil {
			return fmt.Errorf("%w: parent key value at index %d must not be nil", ErrInvalidKey, i)
		}
	}
	return nil
}

func (r *Revisions) validateConcreteID(id, label string) error {
	if r.isServerAlias(id) {
		return fmt.Errorf("%w: %s %q is a server-reserved alias", ErrInvalidRevision, label, id)
	}
	if err := corelifecycle.ValidateRevisionID(id); err != nil {
		return fmt.Errorf("%w: %s %q: %w", ErrInvalidRevision, label, id, err)
	}
	return nil
}

func (r *Revisions) validateLookupID(id string) error {
	if id == "" {
		return fmt.Errorf("%w: revision ID must not be empty", ErrInvalidRevision)
	}
	if r.isServerAlias(id) {
		return nil
	}
	if err := corelifecycle.ValidateRevisionID(id); err != nil {
		return fmt.Errorf("%w: revision ID %q: %w", ErrInvalidRevision, id, err)
	}
	return nil
}

// Commit compiles an INSERT statement recording a new immutable revision
// snapshot at createdAt (normalized to UTC).
func (r *Revisions) Commit(
	parentKey []any,
	revisionID string,
	snapshot any,
	createdAt time.Time,
	opts ...RevisionCommitOptions,
) (Clause, error) {
	if r == nil {
		return Clause{}, fmt.Errorf("%w: nil revisions compiler", ErrInvalidTable)
	}
	opt, err := singleOption(opts, "RevisionCommitOptions")
	if err != nil {
		return Clause{}, err
	}
	offset, err := normalizeOffset(opt.Offset)
	if err != nil {
		return Clause{}, err
	}
	if err := r.validateParentKey(parentKey); err != nil {
		return Clause{}, err
	}
	if err := r.validateConcreteID(revisionID, "revision ID"); err != nil {
		return Clause{}, err
	}
	if snapshot == nil && !r.snapshotCol.Nullable() {
		return Clause{}, fmt.Errorf("%w: snapshot must not be nil", ErrInvalidState)
	}
	if createdAt.IsZero() {
		return Clause{}, fmt.Errorf("%w: create time must not be zero", ErrInvalidTimestamp)
	}
	sets, err := resolveSetMap(r.table, opt.Set, r.commitReservedColumns())
	if err != nil {
		return Clause{}, err
	}
	retCols, err := resolveLifecycleReturning(r.table, opt.Returning, opt.ReturningAll)
	if err != nil {
		return Clause{}, err
	}

	b, err := newSQLBuilder(offset)
	if err != nil {
		return Clause{}, err
	}
	b.writeSQL("INSERT INTO ")
	b.writeTable(r.table.Ref())
	b.writeSQL(" (")
	for _, col := range r.parentCols {
		b.writeBareColumn(col)
		b.writeSQL(", ")
	}
	b.writeBareColumn(r.revIDCol)
	b.writeSQL(", ")
	b.writeBareColumn(r.snapshotCol)
	b.writeSQL(", ")
	b.writeBareColumn(r.createTimeCol)
	for _, assign := range sets {
		b.writeSQL(", ")
		b.writeBareColumn(assign.col)
	}
	b.writeSQL(") VALUES (")
	for _, v := range parentKey {
		b.writeArg(normalizeArg(v))
		b.writeSQL(", ")
	}
	b.writeArg(revisionID)
	b.writeSQL(", ")
	b.writeArg(normalizeArg(snapshot))
	b.writeSQL(", ")
	b.writeArg(createdAt.UTC())
	for _, assign := range sets {
		b.writeSQL(", ")
		b.writeArg(assign.value)
	}
	b.writeByte(')')
	writeReturningClause(b, retCols, false)
	return b.build()
}

// Get compiles a SELECT statement fetching one revision by concrete ID, the
// "latest" alias (unless disabled), or a mapped alias table entry.
func (r *Revisions) Get(parentKey []any, revisionID string, opts ...RevisionGetOptions) (Clause, error) {
	if r == nil {
		return Clause{}, fmt.Errorf("%w: nil revisions compiler", ErrInvalidTable)
	}
	opt, err := singleOption(opts, "RevisionGetOptions")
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
	if err := r.validateParentKey(parentKey); err != nil {
		return Clause{}, err
	}
	if err := r.validateLookupID(revisionID); err != nil {
		return Clause{}, err
	}
	selCols, hasSelect, err := resolveRevisionProjection(r.table, opt.Columns, opt.Select)
	if err != nil {
		return Clause{}, err
	}

	b, err := newSQLBuilder(offset)
	if err != nil {
		return Clause{}, err
	}
	useSubquery := r.aliasTable != nil && !r.isLatest(revisionID)
	writeRevisionSelect(b, hasSelect, opt.Select, selCols, useSubquery)
	b.writeSQL(" FROM ")
	b.writeTable(r.table.Ref())

	hasWhere := false
	for i := 0; i < len(r.parentCols) && i < len(parentKey); i++ {
		col := r.parentCols[i]
		if hasWhere {
			b.writeSQL(" AND ")
		} else {
			b.writeSQL(" WHERE ")
			hasWhere = true
		}
		if useSubquery {
			b.writeQualifiedColumn(col)
		} else {
			b.writeColumn(col)
		}
		b.writeSQL(" = ")
		b.writeArg(normalizeArg(parentKey[i]))
	}

	if r.isLatest(revisionID) {
		appendWhereClauses(b, &hasWhere, opt.Where)
		b.writeSQL(" ORDER BY ")
		b.writeColumn(r.createTimeCol)
		b.writeSQL(" DESC, ")
		b.writeColumn(r.revIDCol)
		b.writeSQL(" ASC LIMIT 1")
		return b.build()
	}

	if hasWhere {
		b.writeSQL(" AND ")
	} else {
		b.writeSQL(" WHERE ")
		hasWhere = true
	}

	if r.aliasTable == nil {
		b.writeColumn(r.revIDCol)
		b.writeSQL(" = ")
		b.writeArg(revisionID)
		appendWhereClauses(b, &hasWhere, opt.Where)
		return b.build()
	}

	r.writeDirectOrAliasPredicate(b, r.revIDCol.QualifiedSQL(), parentKey, revisionID, r.table.Ref().Qualifier().Raw())
	appendWhereClauses(b, &hasWhere, opt.Where)
	b.writeSQL(" LIMIT 1")
	return b.build()
}

// List compiles a SELECT statement listing revisions for parentKey (or across
// all parents when [RevisionListOptions.CrossParent] is set), ordered newest
// first by default.
func (r *Revisions) List(parentKey []any, opts ...RevisionListOptions) (Clause, error) {
	if r == nil {
		return Clause{}, fmt.Errorf("%w: nil revisions compiler", ErrInvalidTable)
	}
	opt, err := singleOption(opts, "RevisionListOptions")
	if err != nil {
		return Clause{}, err
	}
	offset, err := normalizeOffset(opt.Offset)
	if err != nil {
		return Clause{}, err
	}
	if opt.Limit < 0 {
		return Clause{}, fmt.Errorf("%w: limit must not be negative", ErrInvalidOption)
	}
	if err := validateWhereClauses(opt.Where); err != nil {
		return Clause{}, err
	}
	if opt.CrossParent {
		if len(parentKey) != 0 {
			return Clause{}, fmt.Errorf("%w: parent key must be empty when CrossParent is set", ErrInvalidKey)
		}
	} else if err := r.validateParentKey(parentKey); err != nil {
		return Clause{}, err
	}

	selCols, hasSelect, err := resolveRevisionProjection(r.table, opt.Columns, opt.Select)
	if err != nil {
		return Clause{}, err
	}
	hasOrderBy := !opt.OrderBy.IsEmpty()
	var orderClause Clause
	if hasOrderBy {
		orderClause, err = stripOrderByPrefix(opt.OrderBy)
		if err != nil {
			return Clause{}, err
		}
	}

	b, err := newSQLBuilder(offset)
	if err != nil {
		return Clause{}, err
	}
	writeRevisionSelect(b, hasSelect, opt.Select, selCols, false)
	b.writeSQL(" FROM ")
	b.writeTable(r.table.Ref())

	hasWhere := false
	if !opt.CrossParent {
		for i := 0; i < len(r.parentCols) && i < len(parentKey); i++ {
			if hasWhere {
				b.writeSQL(" AND ")
			} else {
				b.writeSQL(" WHERE ")
				hasWhere = true
			}
			b.writeColumn(r.parentCols[i])
			b.writeSQL(" = ")
			b.writeArg(normalizeArg(parentKey[i]))
		}
	}
	appendWhereClauses(b, &hasWhere, opt.Where)

	b.writeSQL(" ORDER BY ")
	if hasOrderBy {
		b.appendClause(orderClause)
	} else {
		b.writeColumn(r.createTimeCol)
		b.writeSQL(" DESC, ")
		b.writeColumn(r.revIDCol)
		b.writeSQL(" ASC")
	}
	if opt.Limit > 0 {
		b.writeSQL(" LIMIT ")
		b.writeArg(opt.Limit)
	}
	return b.build()
}

// Delete compiles a DELETE statement removing one concrete revision row.
func (r *Revisions) Delete(parentKey []any, revisionID string, opts ...RevisionDeleteOptions) (Clause, error) {
	if r == nil {
		return Clause{}, fmt.Errorf("%w: nil revisions compiler", ErrInvalidTable)
	}
	opt, err := singleOption(opts, "RevisionDeleteOptions")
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
	if err := r.validateParentKey(parentKey); err != nil {
		return Clause{}, err
	}
	if err := r.validateConcreteID(revisionID, "revision ID"); err != nil {
		return Clause{}, err
	}
	retCols, err := resolveLifecycleReturning(r.table, opt.Returning, opt.ReturningAll)
	if err != nil {
		return Clause{}, err
	}

	b, err := newSQLBuilder(offset)
	if err != nil {
		return Clause{}, err
	}
	b.writeSQL("DELETE FROM ")
	b.writeTable(r.table.Ref())
	b.writeSQL(" WHERE ")
	for i := 0; i < len(r.parentCols) && i < len(parentKey); i++ {
		b.writeColumn(r.parentCols[i])
		b.writeSQL(" = ")
		b.writeArg(normalizeArg(parentKey[i]))
		b.writeSQL(" AND ")
	}
	b.writeColumn(r.revIDCol)
	b.writeSQL(" = ")
	b.writeArg(revisionID)
	hasWhere := true
	appendWhereClauses(b, &hasWhere, opt.Where)
	writeReturningClause(b, retCols, false)
	return b.build()
}

// Alias compiles an INSERT ... ON CONFLICT DO UPDATE statement binding aliasID
// to revisionID (or to the latest revision when revisionID is "latest").
// Returns [ErrMissingAliases] when no alias table is configured.
func (r *Revisions) Alias(parentKey []any, revisionID, aliasID string, opts ...RevisionAliasOptions) (Clause, error) {
	if r == nil {
		return Clause{}, fmt.Errorf("%w: nil revisions compiler", ErrInvalidTable)
	}
	if r.aliasTable == nil {
		return Clause{}, ErrMissingAliases
	}
	opt, err := singleOption(opts, "RevisionAliasOptions")
	if err != nil {
		return Clause{}, err
	}
	offset, err := normalizeOffset(opt.Offset)
	if err != nil {
		return Clause{}, err
	}
	if err := r.validateParentKey(parentKey); err != nil {
		return Clause{}, err
	}
	if err := r.validateConcreteID(aliasID, "alias ID"); err != nil {
		return Clause{}, err
	}
	if !r.isLatest(revisionID) {
		if err := r.validateConcreteID(revisionID, "revision ID"); err != nil {
			return Clause{}, err
		}
	}
	retCols, err := resolveLifecycleReturning(r.aliasTable, opt.Returning, opt.ReturningAll)
	if err != nil {
		return Clause{}, err
	}

	b, err := newSQLBuilder(offset)
	if err != nil {
		return Clause{}, err
	}
	b.writeSQL("INSERT INTO ")
	b.writeTable(r.aliasTable.Ref())
	b.writeSQL(" (")
	for _, col := range r.aliasParentCols {
		b.writeBareColumn(col)
		b.writeSQL(", ")
	}
	b.writeBareColumn(r.aliasIDCol)
	b.writeSQL(", ")
	b.writeBareColumn(r.aliasRevIDCol)
	b.writeByte(')')

	if r.isLatest(revisionID) {
		r.writeAliasLatestSelect(b, parentKey, aliasID)
	} else {
		b.writeSQL(" VALUES (")
		for _, v := range parentKey {
			b.writeArg(normalizeArg(v))
			b.writeSQL(", ")
		}
		b.writeArg(aliasID)
		b.writeSQL(", ")
		b.writeArg(revisionID)
		b.writeByte(')')
	}

	b.writeSQL(" ON CONFLICT (")
	for _, col := range r.aliasParentCols {
		b.writeBareColumn(col)
		b.writeSQL(", ")
	}
	b.writeBareColumn(r.aliasIDCol)
	b.writeSQL(") DO UPDATE SET ")
	b.writeBareColumn(r.aliasRevIDCol)
	b.writeSQL(" = EXCLUDED.")
	b.writeBareColumn(r.aliasRevIDCol)
	writeReturningClause(b, retCols, false)
	return b.build()
}

func (r *Revisions) writeAliasLatestSelect(b *sqlBuilder, parentKey []any, aliasID string) {
	srcAlias := pickAlias("_src", r.table, r.aliasTable.Ref().Qualifier().Raw(), r.aliasTable.Ref().Name().Raw())
	b.writeSQL(" SELECT ")
	for _, col := range r.parentCols {
		b.writeQualified(srcAlias, col.Name())
		b.writeSQL(", ")
	}
	b.writeArg(aliasID)
	b.writeSQL(", ")
	b.writeQualified(srcAlias, r.revIDCol.Name())
	b.writeSQL(" FROM ")
	b.writeSQL(r.table.Ref().SQL())
	b.writeSQL(" AS ")
	b.writeIdent(srcAlias)
	if len(r.parentCols) > 0 {
		b.writeSQL(" WHERE ")
		for i := 0; i < len(r.parentCols) && i < len(parentKey); i++ {
			if i > 0 {
				b.writeSQL(" AND ")
			}
			b.writeQualified(srcAlias, r.parentCols[i].Name())
			b.writeSQL(" = ")
			b.writeArg(normalizeArg(parentKey[i]))
		}
	}
	b.writeSQL(" ORDER BY ")
	b.writeQualified(srcAlias, r.createTimeCol.Name())
	b.writeSQL(" DESC, ")
	b.writeQualified(srcAlias, r.revIDCol.Name())
	b.writeSQL(" ASC LIMIT 1")
}

// DeleteAlias compiles a DELETE statement removing aliasID from the alias table.
// Returns [ErrMissingAliases] when no alias table is configured.
func (r *Revisions) DeleteAlias(parentKey []any, aliasID string, opts ...RevisionDeleteOptions) (Clause, error) {
	if r == nil {
		return Clause{}, fmt.Errorf("%w: nil revisions compiler", ErrInvalidTable)
	}
	if r.aliasTable == nil {
		return Clause{}, ErrMissingAliases
	}
	opt, err := singleOption(opts, "RevisionDeleteOptions")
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
	if err := r.validateParentKey(parentKey); err != nil {
		return Clause{}, err
	}
	if err := r.validateConcreteID(aliasID, "alias ID"); err != nil {
		return Clause{}, err
	}
	retCols, err := resolveLifecycleReturning(r.aliasTable, opt.Returning, opt.ReturningAll)
	if err != nil {
		return Clause{}, err
	}

	b, err := newSQLBuilder(offset)
	if err != nil {
		return Clause{}, err
	}
	b.writeSQL("DELETE FROM ")
	b.writeTable(r.aliasTable.Ref())
	b.writeSQL(" WHERE ")
	for i := 0; i < len(r.aliasParentCols) && i < len(parentKey); i++ {
		b.writeColumn(r.aliasParentCols[i])
		b.writeSQL(" = ")
		b.writeArg(normalizeArg(parentKey[i]))
		b.writeSQL(" AND ")
	}
	b.writeColumn(r.aliasIDCol)
	b.writeSQL(" = ")
	b.writeArg(aliasID)
	hasWhere := true
	appendWhereClauses(b, &hasWhere, opt.Where)
	writeReturningClause(b, retCols, false)
	return b.build()
}

// Rollback compiles an INSERT ... SELECT statement creating newRevisionID by
// copying the snapshot from revisionID (which may be a concrete ID, "latest",
// or a configured alias).
func (r *Revisions) Rollback(
	parentKey []any,
	revisionID string,
	newRevisionID string,
	createdAt time.Time,
	opts ...RevisionCommitOptions,
) (Clause, error) {
	if r == nil {
		return Clause{}, fmt.Errorf("%w: nil revisions compiler", ErrInvalidTable)
	}
	opt, err := singleOption(opts, "RevisionCommitOptions")
	if err != nil {
		return Clause{}, err
	}
	offset, err := normalizeOffset(opt.Offset)
	if err != nil {
		return Clause{}, err
	}
	if err := r.validateParentKey(parentKey); err != nil {
		return Clause{}, err
	}
	if err := r.validateLookupID(revisionID); err != nil {
		return Clause{}, err
	}
	if err := r.validateConcreteID(newRevisionID, "new revision ID"); err != nil {
		return Clause{}, err
	}
	if createdAt.IsZero() {
		return Clause{}, fmt.Errorf("%w: create time must not be zero", ErrInvalidTimestamp)
	}
	sets, err := resolveSetMap(r.table, opt.Set, r.commitReservedColumns())
	if err != nil {
		return Clause{}, err
	}
	retCols, err := resolveLifecycleReturning(r.table, opt.Returning, opt.ReturningAll)
	if err != nil {
		return Clause{}, err
	}

	b, err := newSQLBuilder(offset)
	if err != nil {
		return Clause{}, err
	}
	srcAlias := pickAlias("_src", r.table)

	r.writeRollbackInsertSelect(b, srcAlias, newRevisionID, createdAt, sets)
	r.writeRollbackSourceFilter(b, srcAlias, parentKey, revisionID)
	writeReturningClause(b, retCols, false)
	return b.build()
}

func (r *Revisions) writeRollbackInsertSelect(
	b *sqlBuilder,
	srcAlias Ident,
	newRevisionID string,
	createdAt time.Time,
	sets []resolvedSet,
) {
	b.writeSQL("INSERT INTO ")
	b.writeTable(r.table.Ref())
	b.writeSQL(" (")
	for _, col := range r.parentCols {
		b.writeBareColumn(col)
		b.writeSQL(", ")
	}
	b.writeBareColumn(r.revIDCol)
	b.writeSQL(", ")
	b.writeBareColumn(r.snapshotCol)
	b.writeSQL(", ")
	b.writeBareColumn(r.createTimeCol)
	for _, assign := range sets {
		b.writeSQL(", ")
		b.writeBareColumn(assign.col)
	}
	b.writeSQL(") SELECT ")
	for _, col := range r.parentCols {
		b.writeQualified(srcAlias, col.Name())
		b.writeSQL(", ")
	}
	b.writeArg(newRevisionID)
	b.writeSQL(", ")
	b.writeQualified(srcAlias, r.snapshotCol.Name())
	b.writeSQL(", ")
	b.writeArg(createdAt.UTC())
	for _, assign := range sets {
		b.writeSQL(", ")
		b.writeArg(assign.value)
	}
	b.writeSQL(" FROM ")
	b.writeSQL(r.table.Ref().SQL())
	b.writeSQL(" AS ")
	b.writeIdent(srcAlias)
}

func (r *Revisions) writeRollbackSourceFilter(
	b *sqlBuilder,
	srcAlias Ident,
	parentKey []any,
	revisionID string,
) {
	hasWhere := false
	for i := 0; i < len(r.parentCols) && i < len(parentKey); i++ {
		if hasWhere {
			b.writeSQL(" AND ")
		} else {
			b.writeSQL(" WHERE ")
			hasWhere = true
		}
		b.writeQualified(srcAlias, r.parentCols[i].Name())
		b.writeSQL(" = ")
		b.writeArg(normalizeArg(parentKey[i]))
	}

	if r.isLatest(revisionID) {
		b.writeSQL(" ORDER BY ")
		b.writeQualified(srcAlias, r.createTimeCol.Name())
		b.writeSQL(" DESC, ")
		b.writeQualified(srcAlias, r.revIDCol.Name())
		b.writeSQL(" ASC LIMIT 1")
		return
	}

	if hasWhere {
		b.writeSQL(" AND ")
	} else {
		b.writeSQL(" WHERE ")
	}
	srcRevColSQL := srcAlias.Quoted() + "." + r.revIDCol.BareSQL()
	if r.aliasTable == nil {
		b.writeSQL(srcRevColSQL)
		b.writeSQL(" = ")
		b.writeArg(revisionID)
		b.writeSQL(" LIMIT 1")
		return
	}
	r.writeDirectOrAliasPredicate(b, srcRevColSQL, parentKey, revisionID, srcAlias.Raw())
	b.writeSQL(" LIMIT 1")
}

func (r *Revisions) writeDirectOrAliasPredicate(
	b *sqlBuilder,
	revColSQL string,
	parentKey []any,
	revisionID string,
	outerQual string,
) {
	b.writeSQL(revColSQL)
	b.writeSQL(" = COALESCE((SELECT ")

	useSubAlias := r.aliasTable.Ref().Qualifier().Raw() == outerQual
	var subAlias Ident
	if useSubAlias {
		subAlias = pickAlias("_alias", r.aliasTable, outerQual)
		b.writeQualified(subAlias, r.aliasRevIDCol.Name())
		b.writeSQL(" FROM ")
		b.writeSQL(r.aliasTable.Ref().SQL())
		b.writeSQL(" AS ")
		b.writeIdent(subAlias)
	} else {
		b.writeQualifiedColumn(r.aliasRevIDCol)
		b.writeSQL(" FROM ")
		b.writeTable(r.aliasTable.Ref())
	}

	b.writeSQL(" WHERE ")
	for i, col := range r.aliasParentCols {
		if useSubAlias {
			b.writeQualified(subAlias, col.Name())
		} else {
			b.writeQualifiedColumn(col)
		}
		b.writeSQL(" = ")
		b.writeArg(normalizeArg(parentKey[i]))
		b.writeSQL(" AND ")
	}
	if useSubAlias {
		b.writeQualified(subAlias, r.aliasIDCol.Name())
	} else {
		b.writeQualifiedColumn(r.aliasIDCol)
	}
	b.writeSQL(" = ")
	b.writeArg(revisionID)
	b.writeSQL(" LIMIT 1), ")
	b.writeArg(revisionID)
	b.writeByte(')')
}

func (r *Revisions) commitReservedColumns() map[*Column]struct{} {
	res := make(map[*Column]struct{}, len(r.parentCols)+3)
	for _, col := range r.parentCols {
		res[col] = struct{}{}
	}
	res[r.revIDCol] = struct{}{}
	res[r.snapshotCol] = struct{}{}
	res[r.createTimeCol] = struct{}{}
	return res
}

func requireNonExprColumn(t *Table, fieldPath string) (*Column, error) {
	col, err := requireTableColumn(t, fieldPath)
	if err != nil {
		return nil, err
	}
	if col.IsExpression() {
		return nil, fmt.Errorf("%w: field %q must not be an expression column", ErrInvalidOption, fieldPath)
	}
	return col, nil
}

func resolveNonExprDistinctColumns(t *Table, fieldPaths []string, label string) ([]*Column, error) {
	if len(fieldPaths) == 0 {
		return nil, nil
	}
	cols := make([]*Column, 0, len(fieldPaths))
	seen := make(map[*Column]struct{}, len(fieldPaths))
	for _, fp := range fieldPaths {
		if fp == "" {
			return nil, fmt.Errorf("%w: %s field path must not be empty", ErrInvalidOption, label)
		}
		col, err := requireNonExprColumn(t, fp)
		if err != nil {
			return nil, err
		}
		if _, dup := seen[col]; dup {
			return nil, fmt.Errorf("%w: duplicate %s field %q", ErrInvalidOption, label, fp)
		}
		seen[col] = struct{}{}
		cols = append(cols, col)
	}
	return cols, nil
}

func checkDistinctColumns(parentCols []*Column, extra ...*Column) error {
	seen := make(map[*Column]struct{}, len(parentCols)+len(extra))
	for _, col := range parentCols {
		seen[col] = struct{}{}
	}
	for _, col := range extra {
		if _, dup := seen[col]; dup {
			return fmt.Errorf("%w: revision column %q is assigned to multiple roles", ErrInvalidTable, col.FieldPath())
		}
		seen[col] = struct{}{}
	}
	return nil
}

func configureAliasTable(
	r *Revisions,
	aliasTable *Table,
	parentFields []string,
	aliasIDField string,
	aliasRevField string,
) error {
	aliasParentCols, err := resolveNonExprDistinctColumns(aliasTable, parentFields, "alias parent")
	if err != nil {
		return err
	}
	aliasIDCol, err := requireNonExprColumn(aliasTable, aliasIDField)
	if err != nil {
		return err
	}
	aliasRevIDCol, err := requireNonExprColumn(aliasTable, aliasRevField)
	if err != nil {
		return err
	}
	if err := checkDistinctColumns(aliasParentCols, aliasIDCol, aliasRevIDCol); err != nil {
		return err
	}
	r.aliasTable = aliasTable
	r.aliasParentCols = aliasParentCols
	r.aliasIDCol = aliasIDCol
	r.aliasRevIDCol = aliasRevIDCol
	return nil
}

func isValidServerAlias(alias string) bool {
	if alias == "" || !utf8.ValidString(alias) || alias == "." || alias == ".." {
		return false
	}
	for i := range len(alias) {
		b := alias[i]
		if b <= 0x20 || b == 0x7f || b == '/' || b == '@' {
			return false
		}
	}
	return true
}

func resolveRevisionProjection(t *Table, fieldPaths []string, selectClause Clause) ([]*Column, bool, error) {
	hasColumns := len(fieldPaths) > 0
	hasSelect := !selectClause.IsEmpty()
	if hasColumns && hasSelect {
		return nil, false, fmt.Errorf("%w: Columns and Select are mutually exclusive", ErrInvalidOption)
	}
	if hasSelect {
		if strings.TrimSpace(selectClause.SQL) == "" {
			return nil, false, fmt.Errorf("%w: select clause must not be whitespace-only", ErrInvalidOption)
		}
		return nil, true, nil
	}
	if hasColumns {
		cols, err := resolveSelectableTableFields(t, fieldPaths, "select")
		return cols, false, err
	}
	cols := make([]*Column, 0, t.Len())
	for col := range t.SelectableColumns() {
		cols = append(cols, col)
	}
	if len(cols) == 0 {
		return nil, false, fmt.Errorf("%w: table has no selectable columns", ErrMissingColumn)
	}
	return cols, false, nil
}

func writeRevisionSelect(b *sqlBuilder, hasSelect bool, selectClause Clause, cols []*Column, qualified bool) {
	b.writeSQL("SELECT ")
	if hasSelect {
		b.appendClause(selectClause)
		return
	}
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
