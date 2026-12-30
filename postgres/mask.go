package postgres

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"iter"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/AndreiCocan/golang-aip/etag"
	"github.com/AndreiCocan/golang-aip/fields"
)

// ValueSource supplies column values by API field path for [Table.UpdateSet]
// and [Table.Upsert].
type ValueSource interface {
	Value(fieldPath string) (any, bool, error)
}

// Values is a map-backed [ValueSource] keyed by API field path.
type Values map[string]any

// Value looks up fieldPath in v.
func (v Values) Value(fieldPath string) (any, bool, error) {
	if v == nil {
		return nil, false, nil
	}
	val, ok := v[fieldPath]
	return val, ok, nil
}

// ValueFunc adapts a function to the [ValueSource] interface.
type ValueFunc func(fieldPath string) (any, bool, error)

// Value calls fn(fieldPath), or returns (nil, false, nil) when fn is nil.
func (fn ValueFunc) Value(fieldPath string) (any, bool, error) {
	if fn == nil {
		return nil, false, nil
	}
	return fn(fieldPath)
}

// SelectOptions configures [Table.SelectColumns], [Table.SelectAll], and
// [UpsertOptions.ReturningOptions].
type SelectOptions struct {
	QualifiedColumns     bool
	IgnoreUnmappedFields bool
	AlwaysSelect         []string
	AlwaysSelectPK       bool
	AlwaysSelectETag     bool
}

// SelectClause holds a compiled comma-separated SELECT column list and the
// matching table columns in projection order.
type SelectClause struct {
	Clause  Clause
	Columns []*Column
}

// IsEmpty reports whether r selected no columns.
func (r SelectClause) IsEmpty() bool {
	return len(r.Columns) == 0
}

// HasColumn reports whether fieldPath is present in r.Columns.
func (r SelectClause) HasColumn(fieldPath string) bool {
	return r.ColumnIndex(fieldPath) >= 0
}

// ColumnIndex returns the 0-based index of fieldPath in r.Columns, or -1 if absent.
func (r SelectClause) ColumnIndex(fieldPath string) int {
	if fieldPath == "" {
		return -1
	}
	for i, col := range r.Columns {
		if col.FieldPath() == fieldPath {
			return i
		}
	}
	return -1
}

// ETagGuardOptions configures [Table.ETagGuard].
type ETagGuardOptions struct {
	Offset           int
	QualifiedColumns bool
	RequireETag      bool
	WeakComparison   bool
}

// UpdateOptions configures [Table.UpdateSet].
type UpdateOptions struct {
	Offset               int
	QualifiedColumns     bool
	IgnoreUnmappedFields bool
	ExpectedETag         etag.ETag
	RequireETag          bool
	WeakETagComparison   bool
	NewETag              etag.ETag
	ExtraSet             map[string]any
	ExtraSetExpr         map[string]string
	FullJSONBUpdate      bool
}

// UpdateClause holds the compiled SET clause, optional ETag guard predicate,
// updated columns, and contiguous placeholder offsets produced by [Table.UpdateSet].
type UpdateClause struct {
	Set             Clause
	ETagGuard       Clause
	Columns         []*Column
	Offset          int
	ETagGuardOffset int
	NextOffset      int
}

// IsNoOp reports whether no columns require updating.
func (r UpdateClause) IsNoOp() bool {
	return r.Set.IsEmpty()
}

// HasETagGuard reports whether an ETag predicate was emitted.
func (r UpdateClause) HasETagGuard() bool {
	return !r.ETagGuard.IsEmpty()
}

// Args returns the combined bind arguments for Set followed by ETagGuard.
func (r UpdateClause) Args() []any {
	total := len(r.Set.Args) + len(r.ETagGuard.Args)
	if total == 0 {
		return nil
	}
	out := make([]any, 0, total)
	out = append(out, r.Set.Args...)
	out = append(out, r.ETagGuard.Args...)
	return out
}

// UpsertOptions configures [Table.Upsert].
type UpsertOptions struct {
	Offset               int
	QualifiedColumns     bool
	IgnoreUnmappedFields bool
	ExpectedETag         etag.ETag
	RequireETag          bool
	WeakETagComparison   bool
	NewETag              etag.ETag
	ExtraSet             map[string]any
	ExtraSetExpr         map[string]string
	InsertSet            map[string]any
	InsertSetExpr        map[string]string
	FullJSONBUpdate      bool
	ConflictColumns      []string
	Returning            *fields.ReadPlan
	ReturningOptions     SelectOptions
}

// UpsertClause holds the compiled INSERT ... ON CONFLICT statement and column
// metadata produced by [Table.Upsert].
type UpsertClause struct {
	Clause           Clause
	InsertColumns    []*Column
	ConflictColumns  []*Column
	UpdateColumns    []*Column
	ReturningColumns []*Column
	Offset           int
	NextOffset       int
	ConflictNoOp     bool
}

// SelectColumns compiles a SELECT projection list for the readable fields in
// plan, expanding mapped resource names and omitting non-selectable columns.
// Returns [ErrInvalidTable], [ErrInvalidPlan], [ErrUnmappedField], or
// [ErrInvalidOption] on invalid input.
func (t *Table) SelectColumns(plan *fields.ReadPlan, opts ...SelectOptions) (SelectClause, error) {
	if t == nil {
		return SelectClause{}, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	if plan == nil {
		return SelectClause{}, fmt.Errorf("%w: read plan must not be nil", ErrInvalidPlan)
	}
	opt, err := singleOption(opts, "SelectOptions")
	if err != nil {
		return SelectClause{}, err
	}
	selected := make(map[*Column]struct{}, t.Len())
	if err := applyAlwaysSelect(t, opt, selected); err != nil {
		return SelectClause{}, err
	}

	for entry := range plan.Entries() {
		if err := addPlanEntrySelectedColumns(t, entry.Path(), opt.IgnoreUnmappedFields, selected); err != nil {
			return SelectClause{}, err
		}
	}

	return buildSelectClause(t, selected, opt.QualifiedColumns), nil
}

func addPlanEntrySelectedColumns(t *Table, p fields.Path, ignoreUnmapped bool, selected map[*Column]struct{}) error {
	res, err := resolvePathInTable(t, p, false)
	if err != nil {
		return err
	}
	matched := addResolvedSelectedColumns(res, selected)
	if !matched && !ignoreUnmapped {
		return fmt.Errorf("%w: %q", ErrUnmappedField, p.String())
	}
	return nil
}

func addResolvedSelectedColumns(res pathResolution, selected map[*Column]struct{}) bool {
	matched := false
	if res.rn != nil {
		matched = true
		addRNSelectedColumns(res.rn, selected)
	}
	if res.exact != nil {
		matched = true
		addIfSelectable(res.exact, selected)
	}
	if len(res.descendants) > 0 {
		matched = true
		for _, desc := range res.descendants {
			addIfSelectable(desc, selected)
		}
	}
	return matched
}

func addRNSelectedColumns(rn *compiledResourceName, selected map[*Column]struct{}) {
	if !rn.selectable {
		return
	}
	for _, v := range rn.vars {
		addIfSelectable(v.col, selected)
	}
}

func addIfSelectable(col *Column, selected map[*Column]struct{}) {
	if isSelectableColumn(col) {
		selected[col] = struct{}{}
	}
}

// SelectAll compiles a SELECT projection list containing every selectable
// column in t in table declaration order.
func (t *Table) SelectAll(opts ...SelectOptions) (SelectClause, error) {
	if t == nil {
		return SelectClause{}, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	opt, err := singleOption(opts, "SelectOptions")
	if err != nil {
		return SelectClause{}, err
	}
	selected := make(map[*Column]struct{}, t.Len())
	if err := applyAlwaysSelect(t, opt, selected); err != nil {
		return SelectClause{}, err
	}
	for col := range t.Columns() {
		if isSelectableColumn(col) {
			selected[col] = struct{}{}
		}
	}
	return buildSelectClause(t, selected, opt.QualifiedColumns), nil
}

func applyAlwaysSelect(t *Table, opt SelectOptions, selected map[*Column]struct{}) error {
	for _, fp := range opt.AlwaysSelect {
		if err := addAlwaysSelectField(t, fp, selected); err != nil {
			return err
		}
	}
	if opt.AlwaysSelectPK {
		if err := addAlwaysSelectPK(t, selected); err != nil {
			return err
		}
	}
	if opt.AlwaysSelectETag {
		if err := addAlwaysSelectETag(t, selected); err != nil {
			return err
		}
	}
	return nil
}

func addAlwaysSelectField(t *Table, fp string, selected map[*Column]struct{}) error {
	if fp == "" {
		return fmt.Errorf("%w: always-select field path must not be empty", ErrInvalidOption)
	}
	if rn, ok := t.lookupResourceName(fp); ok {
		return addAlwaysSelectRN(fp, rn, selected)
	}
	col, ok := t.Lookup(fp)
	if !ok {
		return fmt.Errorf("%w: %w: always-select field %q not found in table", ErrInvalidOption, ErrUnmappedField, fp)
	}
	if !isSelectableColumn(col) {
		return fmt.Errorf("%w: always-select field %q is not selectable", ErrInvalidOption, fp)
	}
	selected[col] = struct{}{}
	return nil
}

func addAlwaysSelectRN(fp string, rn *compiledResourceName, selected map[*Column]struct{}) error {
	if !rn.selectable {
		return fmt.Errorf("%w: always-select field %q is not selectable", ErrInvalidOption, fp)
	}
	for _, v := range rn.vars {
		if !isSelectableColumn(v.col) {
			return fmt.Errorf("%w: always-select field %q backing column %q is not selectable", ErrInvalidOption, fp, v.col.FieldPath())
		}
		selected[v.col] = struct{}{}
	}
	return nil
}

func addAlwaysSelectPK(t *Table, selected map[*Column]struct{}) error {
	if !t.HasPrimaryKey() {
		return fmt.Errorf("%w: cannot always-select primary key", ErrNoPrimaryKey)
	}
	for pk := range t.PrimaryKey() {
		if !isSelectableColumn(pk) {
			return fmt.Errorf("%w: primary key field %q is not selectable", ErrInvalidOption, pk.FieldPath())
		}
		selected[pk] = struct{}{}
	}
	return nil
}

func addAlwaysSelectETag(t *Table, selected map[*Column]struct{}) error {
	etagCol := t.ETagColumn()
	if etagCol == nil {
		return fmt.Errorf("%w: cannot always-select ETag column", ErrNoETagColumn)
	}
	if !isSelectableColumn(etagCol) {
		return fmt.Errorf("%w: ETag field %q is not selectable", ErrInvalidOption, etagCol.FieldPath())
	}
	selected[etagCol] = struct{}{}
	return nil
}

func buildSelectClause(t *Table, selected map[*Column]struct{}, qualify bool) SelectClause {
	if len(selected) == 0 {
		return SelectClause{}
	}
	cols := make([]*Column, 0, len(selected))
	totalLen := 0
	for col := range t.Columns() {
		if _, ok := selected[col]; !ok {
			continue
		}
		if len(cols) > 0 {
			totalLen += 2
		}
		if qualify {
			totalLen += len(col.QualifiedSQL())
		} else {
			totalLen += len(col.SQL())
		}
		cols = append(cols, col)
	}
	if len(cols) == 0 {
		return SelectClause{}
	}
	var sb strings.Builder
	sb.Grow(totalLen)
	for i, col := range cols {
		if i > 0 {
			sb.WriteString(", ")
		}
		if qualify {
			sb.WriteString(col.QualifiedSQL())
		} else {
			sb.WriteString(col.SQL())
		}
	}
	return SelectClause{
		Clause:  Clause{SQL: sb.String()},
		Columns: cols,
	}
}

// ETagGuard compiles an optimistic concurrency WHERE predicate comparing the
// table's ETag column against expected.
// Returns an empty [Clause] when expected is zero and
// [ETagGuardOptions.RequireETag] is false.
// Returns [ErrInvalidTable], [ErrInvalidOption], [ErrNoETagColumn],
// [ErrMissingValue], [ErrMissingETag], or [etag.ErrMissingETag] on error.
func (t *Table) ETagGuard(expected etag.ETag, opts ...ETagGuardOptions) (Clause, error) {
	if t == nil {
		return Clause{}, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	opt, err := singleOption(opts, "ETagGuardOptions")
	if err != nil {
		return Clause{}, err
	}
	offset, err := normalizeOffset(opt.Offset)
	if err != nil {
		return Clause{}, err
	}
	c, _, err := buildETagGuard(t, expected, offset, opt.QualifiedColumns, opt.RequireETag, opt.WeakComparison)
	return c, err
}

// UpdateSet compiles an UPDATE SET assignment list (without the leading "SET ")
// and optional ETag guard predicate from plan and values.
// Subpath writes into [KindJSONB] columns emit jsonb_set expressions guarded
// against NULL or non-object roots unless [UpdateOptions.FullJSONBUpdate] is set.
// Placeholders in Set and ETagGuard are numbered contiguously from Offset.
func (t *Table) UpdateSet(plan *fields.UpdatePlan, values ValueSource, opts ...UpdateOptions) (UpdateClause, error) {
	if t == nil {
		return UpdateClause{}, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	if plan == nil {
		return UpdateClause{}, fmt.Errorf("%w: update plan must not be nil", ErrInvalidPlan)
	}
	if plan.Mode() == fields.UpdateModeCreate {
		return UpdateClause{}, fmt.Errorf("%w: update plan in create mode requires Upsert", ErrInvalidPlan)
	}
	if values == nil {
		return UpdateClause{}, fmt.Errorf("%w: value source must not be nil", ErrMissingValue)
	}
	opt, err := singleOption(opts, "UpdateOptions")
	if err != nil {
		return UpdateClause{}, err
	}
	offset, err := normalizeOffset(opt.Offset)
	if err != nil {
		return UpdateClause{}, err
	}

	hasETagGuard := !opt.ExpectedETag.IsZero()
	hasNewETag := !opt.NewETag.IsZero()

	var etagCol *Column
	if hasETagGuard || opt.RequireETag || hasNewETag {
		etagCol, err = resolveETagColumnForWrite(t, hasNewETag)
		if err != nil {
			return UpdateClause{}, err
		}
	}

	extraMap, err := resolveExtraSetMaps(t, opt.ExtraSet, opt.ExtraSetExpr)
	if err != nil {
		return UpdateClause{}, err
	}
	if hasNewETag {
		if _, dup := extraMap[etagCol]; dup {
			return UpdateClause{}, fmt.Errorf("%w: %q", ErrDuplicateAssignment, etagCol.FieldPath())
		}
	}

	planMap, err := resolvePlanAssignments(t, plan.Entries(), values, isUpdatableColumn, opt.IgnoreUnmappedFields, opt.FullJSONBUpdate)
	if err != nil {
		return UpdateClause{}, err
	}

	if len(planMap) == 0 {
		return finishNoOpUpdate(t, opt, offset)
	}

	assignments, err := mergeAssignments(t, planMap, extraMap, etagCol, opt.NewETag)
	if err != nil {
		return UpdateClause{}, err
	}

	setClause, cols, nextAfterSet, err := buildUpdateSetClause(assignments, offset)
	if err != nil {
		return UpdateClause{}, err
	}

	res := UpdateClause{
		Set:        setClause,
		Columns:    cols,
		Offset:     offset,
		NextOffset: nextAfterSet,
	}

	if hasETagGuard || opt.RequireETag {
		if err := attachUpdateETagGuard(&res, t, opt, nextAfterSet); err != nil {
			return UpdateClause{}, err
		}
	}
	return res, nil
}

// Upsert compiles an INSERT ... ON CONFLICT DO UPDATE (or DO NOTHING when no
// update columns apply) statement from createPlan, updatePlan, and values.
// Conflict targets default to the table's primary key unless
// [UpsertOptions.ConflictColumns] overrides them.
func (t *Table) Upsert(
	createPlan *fields.CreatePlan,
	updatePlan *fields.UpdatePlan,
	values ValueSource,
	opts ...UpsertOptions,
) (UpsertClause, error) {
	if t == nil {
		return UpsertClause{}, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	if createPlan == nil {
		return UpsertClause{}, fmt.Errorf("%w: create plan must not be nil", ErrInvalidPlan)
	}
	if updatePlan == nil {
		return UpsertClause{}, fmt.Errorf("%w: update plan must not be nil", ErrInvalidPlan)
	}
	if updatePlan.Mode() == fields.UpdateModeCreate {
		return UpsertClause{}, fmt.Errorf("%w: upsert update plan must not be in create mode", ErrInvalidPlan)
	}
	if values == nil {
		return UpsertClause{}, fmt.Errorf("%w: value source must not be nil", ErrMissingValue)
	}
	opt, err := singleOption(opts, "UpsertOptions")
	if err != nil {
		return UpsertClause{}, err
	}
	offset, err := normalizeOffset(opt.Offset)
	if err != nil {
		return UpsertClause{}, err
	}

	conflictCols, err := resolveUpsertConflictColumns(t, opt.ConflictColumns)
	if err != nil {
		return UpsertClause{}, err
	}

	hasETagGuard := !opt.ExpectedETag.IsZero()
	hasNewETag := !opt.NewETag.IsZero()

	var etagCol *Column
	if hasETagGuard || opt.RequireETag || hasNewETag {
		etagCol, err = resolveETagColumnForWrite(t, hasNewETag)
		if err != nil {
			return UpsertClause{}, err
		}
	}
	if opt.RequireETag && opt.ExpectedETag.IsZero() {
		return UpsertClause{}, fmt.Errorf("%w: %w: %w: expected ETag is required", ErrMissingETag, ErrMissingValue, etag.ErrMissingETag)
	}

	insertAssignments, err := resolveUpsertInsert(t, createPlan, values, opt, etagCol)
	if err != nil {
		return UpsertClause{}, err
	}

	updateAssignments, conflictNoOp, err := resolveUpsertUpdate(t, updatePlan, values, opt, etagCol)
	if err != nil {
		return UpsertClause{}, err
	}

	var returningRes SelectClause
	if opt.Returning != nil {
		retOpt := opt.ReturningOptions
		if opt.QualifiedColumns {
			retOpt.QualifiedColumns = true
		}
		if opt.IgnoreUnmappedFields {
			retOpt.IgnoreUnmappedFields = true
		}
		returningRes, err = t.SelectColumns(opt.Returning, retOpt)
		if err != nil {
			return UpsertClause{}, err
		}
	}

	return buildUpsertClause(t, opt, offset, insertAssignments, conflictCols, updateAssignments, conflictNoOp, returningRes)
}

func resolveUpsertConflictColumns(t *Table, conflictFields []string) ([]*Column, error) {
	if len(conflictFields) == 0 {
		if !t.HasPrimaryKey() {
			return nil, fmt.Errorf("%w: upsert requires primary key or explicit conflict columns", ErrNoPrimaryKey)
		}
		cols := make([]*Column, 0, t.PrimaryKeyLen())
		for pk := range t.PrimaryKey() {
			cols = append(cols, pk)
		}
		return cols, nil
	}
	cols := make([]*Column, 0, len(conflictFields))
	seen := make(map[*Column]struct{}, len(conflictFields))
	for _, fp := range conflictFields {
		if fp == "" {
			return nil, fmt.Errorf("%w: conflict column field path must not be empty", ErrInvalidOption)
		}
		col, ok := t.Lookup(fp)
		if !ok {
			return nil, fmt.Errorf("%w: %w: conflict column %q not found in table", ErrInvalidOption, ErrUnmappedField, fp)
		}
		if col.IsExpression() || col.BareSQL() == "" {
			return nil, fmt.Errorf("%w: conflict column %q must not be an expression column", ErrInvalidOption, fp)
		}
		if _, dup := seen[col]; dup {
			return nil, fmt.Errorf("%w: duplicate conflict column %q", ErrInvalidOption, fp)
		}
		seen[col] = struct{}{}
		cols = append(cols, col)
	}
	return cols, nil
}

func resolveUpsertInsert(
	t *Table,
	createPlan *fields.CreatePlan,
	values ValueSource,
	opt UpsertOptions,
	etagCol *Column,
) ([]columnAssignment, error) {
	insertExtraMap, err := resolveExtraSetMaps(t, opt.InsertSet, opt.InsertSetExpr)
	if err != nil {
		return nil, err
	}
	createMap, err := resolvePlanAssignments(t, createPlan.Entries(), values, isInsertableColumn, opt.IgnoreUnmappedFields, opt.FullJSONBUpdate)
	if err != nil {
		return nil, err
	}
	insertAssignments, err := mergeAssignments(t, createMap, insertExtraMap, etagCol, opt.NewETag)
	if err != nil {
		return nil, err
	}
	if len(insertAssignments) == 0 {
		return nil, fmt.Errorf("%w: upsert requires at least one insert column", ErrInvalidPlan)
	}
	return insertAssignments, nil
}

func resolveUpsertUpdate(
	t *Table,
	updatePlan *fields.UpdatePlan,
	values ValueSource,
	opt UpsertOptions,
	etagCol *Column,
) ([]columnAssignment, bool, error) {
	updateExtraMap, err := resolveExtraSetMaps(t, opt.ExtraSet, opt.ExtraSetExpr)
	if err != nil {
		return nil, false, err
	}
	if !opt.NewETag.IsZero() {
		if _, dup := updateExtraMap[etagCol]; dup {
			return nil, false, fmt.Errorf("%w: %q", ErrDuplicateAssignment, etagCol.FieldPath())
		}
	}
	updateMap, err := resolvePlanAssignments(t, updatePlan.Entries(), values, isUpdatableColumn, opt.IgnoreUnmappedFields, opt.FullJSONBUpdate)
	if err != nil {
		return nil, false, err
	}
	if len(updateMap) == 0 {
		if !opt.ExpectedETag.IsZero() {
			return nil, false, fmt.Errorf("%w: active ETag guard cannot be used when conflict update is a no-op", ErrInvalidOption)
		}
		return nil, true, nil
	}
	updateAssignments, err := mergeAssignments(t, updateMap, updateExtraMap, etagCol, opt.NewETag)
	if err != nil {
		return nil, false, err
	}
	return updateAssignments, false, nil
}

func buildUpsertClause(
	t *Table,
	opt UpsertOptions,
	offset int,
	insertAssignments []columnAssignment,
	conflictCols []*Column,
	updateAssignments []columnAssignment,
	conflictNoOp bool,
	returningRes SelectClause,
) (UpsertClause, error) {
	b, err := newSQLBuilder(offset)
	if err != nil {
		return UpsertClause{}, err
	}

	insertCols := writeUpsertInsertClause(b, t, insertAssignments)
	updateCols := writeUpsertConflictClause(b, t, opt, conflictCols, updateAssignments, conflictNoOp)

	if !returningRes.IsEmpty() {
		b.writeSQL(" RETURNING ")
		b.writeSQL(returningRes.Clause.SQL)
	}

	c, err := b.build()
	if err != nil {
		return UpsertClause{}, err
	}
	return UpsertClause{
		Clause:           c,
		InsertColumns:    insertCols,
		ConflictColumns:  conflictCols,
		UpdateColumns:    updateCols,
		ReturningColumns: returningRes.Columns,
		Offset:           offset,
		NextOffset:       b.nextParam(),
		ConflictNoOp:     conflictNoOp,
	}, nil
}

func writeUpsertInsertClause(b *sqlBuilder, t *Table, insertAssignments []columnAssignment) []*Column {
	b.writeSQL("INSERT INTO ")
	b.writeTable(t.Ref())
	b.writeSQL(" (")
	insertCols := make([]*Column, 0, len(insertAssignments))
	for i, a := range insertAssignments {
		if i > 0 {
			b.writeSQL(", ")
		}
		b.writeBareColumn(a.col)
		insertCols = append(insertCols, a.col)
	}
	b.writeSQL(") VALUES (")
	for i, a := range insertAssignments {
		if i > 0 {
			b.writeSQL(", ")
		}
		writeAssignmentRHS(b, a, false)
	}
	b.writeByte(')')
	return insertCols
}

func writeUpsertConflictClause(
	b *sqlBuilder,
	t *Table,
	opt UpsertOptions,
	conflictCols []*Column,
	updateAssignments []columnAssignment,
	conflictNoOp bool,
) []*Column {
	b.writeSQL(" ON CONFLICT (")
	for i, col := range conflictCols {
		if i > 0 {
			b.writeSQL(", ")
		}
		b.writeBareColumn(col)
	}
	b.writeSQL(") ")

	if conflictNoOp {
		b.writeSQL("DO NOTHING")
		return nil
	}
	b.writeSQL("DO UPDATE SET ")
	updateCols := make([]*Column, 0, len(updateAssignments))
	for i, a := range updateAssignments {
		if i > 0 {
			b.writeSQL(", ")
		}
		b.writeBareColumn(a.col)
		b.writeSQL(" = ")
		writeAssignmentRHS(b, a, true)
		updateCols = append(updateCols, a.col)
	}
	if !opt.ExpectedETag.IsZero() {
		b.writeSQL(" WHERE ")
		writeETagGuard(b, t.ETagColumn(), opt.ExpectedETag, true, opt.WeakETagComparison)
	}
	return updateCols
}

func resolveETagColumnForWrite(t *Table, needWritable bool) (*Column, error) {
	etagCol := t.ETagColumn()
	if etagCol == nil {
		return nil, fmt.Errorf("%w: ETag option requires an ETag column", ErrNoETagColumn)
	}
	if needWritable && (etagCol.IsExpression() || etagCol.BareSQL() == "") {
		return nil, fmt.Errorf("%w: ETag column %q cannot be an expression column", ErrInvalidTable, etagCol.FieldPath())
	}
	return etagCol, nil
}

func finishNoOpUpdate(t *Table, opt UpdateOptions, offset int) (UpdateClause, error) {
	res := UpdateClause{
		Offset:     offset,
		NextOffset: offset,
	}
	if !opt.ExpectedETag.IsZero() || opt.RequireETag {
		if err := attachUpdateETagGuard(&res, t, opt, offset); err != nil {
			return UpdateClause{}, err
		}
	}
	return res, nil
}

func attachUpdateETagGuard(res *UpdateClause, t *Table, opt UpdateOptions, offset int) error {
	if offset == 0 && !opt.ExpectedETag.IsZero() && (opt.WeakETagComparison || !opt.ExpectedETag.IsWeak()) {
		return fmt.Errorf("%w: parameter index exceeds maximum", ErrParamOverflow)
	}
	effectiveOffset := offset
	if effectiveOffset == 0 {
		effectiveOffset = 1
	}
	guard, nextOffset, err := buildETagGuard(t, opt.ExpectedETag, effectiveOffset, opt.QualifiedColumns, opt.RequireETag, opt.WeakETagComparison)
	if err != nil {
		return err
	}
	if guard.IsEmpty() {
		return nil
	}
	res.ETagGuard = guard
	res.ETagGuardOffset = offset
	if len(guard.Args) > 0 {
		res.NextOffset = nextOffset
	}
	return nil
}

func buildUpdateSetClause(assignments []columnAssignment, paramOffset int) (Clause, []*Column, int, error) {
	b, err := newSQLBuilder(paramOffset)
	if err != nil {
		return Clause{}, nil, 0, err
	}
	cols := make([]*Column, 0, len(assignments))
	for i, a := range assignments {
		if i > 0 {
			b.writeSQL(", ")
		}
		b.writeBareColumn(a.col)
		b.writeSQL(" = ")
		writeAssignmentRHS(b, a, true)
		cols = append(cols, a.col)
	}
	c, err := b.build()
	if err != nil {
		return Clause{}, nil, 0, err
	}
	return c, cols, b.nextParam(), nil
}

func isSelectableColumn(col *Column) bool {
	return col != nil && col.Selectable() && col.Behavior().IsReadable()
}

func isUpdatableColumn(col *Column) bool {
	return col != nil &&
		col.Updatable() &&
		!col.IsExpression() &&
		!col.IsETag() &&
		col.Behavior().IsWritableOnUpdate()
}

func isInsertableColumn(col *Column) bool {
	return col != nil &&
		!col.IsExpression() &&
		!col.IsETag() &&
		col.Behavior().IsWritableOnCreate()
}

type pathResolution struct {
	exact       *Column
	rn          *compiledResourceName
	subpath     []string
	descendants []*Column
}

func resolvePathInTable(t *Table, p fields.Path, needSubpath bool) (pathResolution, error) {
	n := p.Len()
	if n == 0 {
		return pathResolution{}, fmt.Errorf("%w: empty field path", ErrUnsupportedPath)
	}
	seg0, _ := p.Segment(0)
	if seg0.Kind() != fields.SegmentField {
		return pathResolution{}, nil
	}
	first := seg0.Value()
	if n == 1 {
		if rn, ok := t.lookupResourceName(first); ok {
			return pathResolution{rn: rn}, nil
		}
		bestCol, ok := t.Lookup(first)
		if ok {
			return pathResolution{
				exact:       bestCol,
				descendants: findDescendantColumns(t, first),
			}, nil
		}
		if descs := findDescendantColumns(t, first); len(descs) > 0 {
			return pathResolution{descendants: descs}, nil
		}
		return pathResolution{}, nil
	}
	bestCol, ok := t.Lookup(first)
	bestLen := 0
	if ok {
		bestLen = 1
	}
	return resolveMultiSegmentPath(t, p, first, bestCol, bestLen, needSubpath)
}

func resolveMultiSegmentPath(
	t *Table,
	p fields.Path,
	first string,
	bestCol *Column,
	bestLen int,
	needSubpath bool,
) (pathResolution, error) {
	n := p.Len()
	var prefix strings.Builder
	allFieldSegs := true

	for i := 1; i < n; i++ {
		seg, _ := p.Segment(i)
		if seg.Kind() != fields.SegmentField {
			allFieldSegs = false
			break
		}
		if i == 1 {
			prefix.WriteString(first)
		}
		prefix.WriteByte('.')
		prefix.WriteString(seg.Value())
		if col, ok := t.Lookup(prefix.String()); ok {
			bestCol = col
			bestLen = i + 1
		}
	}

	if allFieldSegs {
		if rn, ok := t.lookupResourceName(prefix.String()); ok {
			return pathResolution{rn: rn}, nil
		}
	}

	if bestCol != nil {
		return finishBestColResolution(t, p, prefix.String(), bestCol, bestLen, needSubpath)
	}
	if allFieldSegs {
		if descs := findDescendantColumns(t, prefix.String()); len(descs) > 0 {
			return pathResolution{descendants: descs}, nil
		}
	}
	return pathResolution{}, nil
}

func finishBestColResolution(
	t *Table,
	p fields.Path,
	fullPrefix string,
	bestCol *Column,
	bestLen int,
	needSubpath bool,
) (pathResolution, error) {
	n := p.Len()
	if bestLen == n {
		return pathResolution{
			exact:       bestCol,
			descendants: findDescendantColumns(t, fullPrefix),
		}, nil
	}
	if bestCol.Kind() != KindJSONB {
		return pathResolution{}, fmt.Errorf("%w: cannot traverse sub-path on non-JSONB column %q in path %q", ErrUnsupportedPath, bestCol.FieldPath(), p.String())
	}
	if !needSubpath {
		return pathResolution{exact: bestCol}, nil
	}
	sub := make([]string, 0, n-bestLen)
	for i := bestLen; i < n; i++ {
		seg, _ := p.Segment(i)
		sub = append(sub, seg.Value())
	}
	return pathResolution{
		exact:   bestCol,
		subpath: sub,
	}, nil
}

func hasDotPrefix(s, prefix string) bool {
	return len(s) > len(prefix) && s[len(prefix)] == '.' && strings.HasPrefix(s, prefix)
}

func findDescendantColumns(t *Table, prefix string) []*Column {
	var out []*Column
	for col := range t.Columns() {
		if hasDotPrefix(col.FieldPath(), prefix) {
			out = append(out, col)
		}
	}
	return out
}

type assignmentKind uint8

const (
	assignValue assignmentKind = iota + 1
	assignExpr
	assignJSONB
)

type jsonbSubpathUpdate struct {
	segments   []string
	lookupPath string
	encoded    string
	isNull     bool
}

type columnAssignment struct {
	col      *Column
	kind     assignmentKind
	value    any
	expr     string
	subpaths []jsonbSubpathUpdate
}

func resolvePlanAssignments(
	t *Table,
	entries iter.Seq[fields.Entry],
	values ValueSource,
	colAllowed func(*Column) bool,
	ignoreUnmapped bool,
	fullJSONB bool,
) (map[*Column]columnAssignment, error) {
	wholeCols := make(map[*Column]string, t.Len())
	var subpathCols map[*Column][]jsonbSubpathUpdate

	for entry := range entries {
		p := entry.Path()
		if p.HasWildcard() {
			return nil, fmt.Errorf("%w: wildcard path %q is not supported for SQL writes", ErrUnsupportedPath, p.String())
		}
		res, err := resolvePathInTable(t, p, !fullJSONB)
		if err != nil {
			return nil, err
		}
		if err := recordEntryAssignment(p, res, colAllowed, ignoreUnmapped, fullJSONB, wholeCols, &subpathCols); err != nil {
			return nil, err
		}
	}

	if len(wholeCols) == 0 && len(subpathCols) == 0 {
		return map[*Column]columnAssignment{}, nil
	}

	out := make(map[*Column]columnAssignment, len(wholeCols)+len(subpathCols))
	for col := range t.Columns() {
		if lookupPath, ok := wholeCols[col]; ok {
			val, err := fetchValue(values, lookupPath)
			if err != nil {
				return nil, err
			}
			out[col] = columnAssignment{col: col, kind: assignValue, value: val}
			continue
		}
		if subs, ok := subpathCols[col]; ok {
			resolved, err := resolveSubpathValues(values, subs)
			if err != nil {
				return nil, err
			}
			out[col] = columnAssignment{col: col, kind: assignJSONB, subpaths: resolved}
		}
	}
	return out, nil
}

func resolveSubpathValues(values ValueSource, subs []jsonbSubpathUpdate) ([]jsonbSubpathUpdate, error) {
	subs = normalizeSubpathUpdates(subs)
	for i := range subs {
		val, err := fetchValue(values, subs[i].lookupPath)
		if err != nil {
			return nil, err
		}
		encoded, isNull, err := encodeJSONBValue(val)
		if err != nil {
			return nil, fmt.Errorf("field %q: %w", subs[i].lookupPath, err)
		}
		subs[i].encoded = encoded
		subs[i].isNull = isNull
	}
	return subs, nil
}

func recordEntryAssignment(
	p fields.Path,
	res pathResolution,
	colAllowed func(*Column) bool,
	ignoreUnmapped bool,
	fullJSONB bool,
	wholeCols map[*Column]string,
	subpathCols *map[*Column][]jsonbSubpathUpdate,
) error {
	matched := res.rn != nil
	if res.exact != nil {
		matched = true
		if colAllowed(res.exact) {
			if err := recordExactAssignment(p, res.exact, res.subpath, fullJSONB, wholeCols, subpathCols); err != nil {
				return err
			}
		}
	}
	if len(res.descendants) > 0 {
		matched = true
		for _, desc := range res.descendants {
			if !colAllowed(desc) {
				continue
			}
			wholeCols[desc] = desc.FieldPath()
			if *subpathCols != nil {
				delete(*subpathCols, desc)
			}
		}
	}
	if !matched && !ignoreUnmapped {
		return fmt.Errorf("%w: %q", ErrUnmappedField, p.String())
	}
	return nil
}

func recordExactAssignment(
	p fields.Path,
	col *Column,
	subpath []string,
	fullJSONB bool,
	wholeCols map[*Column]string,
	subpathCols *map[*Column][]jsonbSubpathUpdate,
) error {
	if len(subpath) == 0 || fullJSONB {
		wholeCols[col] = col.FieldPath()
		if *subpathCols != nil {
			delete(*subpathCols, col)
		}
		return nil
	}
	if _, isWhole := wholeCols[col]; isWhole {
		return nil
	}
	if err := validateJSONBSegments(subpath); err != nil {
		return fmt.Errorf("path %q: %w", p.String(), err)
	}
	if *subpathCols == nil {
		*subpathCols = make(map[*Column][]jsonbSubpathUpdate)
	}
	(*subpathCols)[col] = append((*subpathCols)[col], jsonbSubpathUpdate{
		segments:   subpath,
		lookupPath: p.String(),
	})
	return nil
}

func fetchValue(values ValueSource, fieldPath string) (any, error) {
	val, ok, err := values.Value(fieldPath)
	if err != nil {
		return nil, fmt.Errorf("value for field %q: %w", fieldPath, err)
	}
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrMissingValue, fieldPath)
	}
	return val, nil
}

func validateJSONBSegments(segs []string) error {
	for _, seg := range segs {
		if !utf8.ValidString(seg) {
			return fmt.Errorf("%w: JSONB path segment must be valid UTF-8", ErrInvalidValue)
		}
		if strings.IndexByte(seg, 0) >= 0 {
			return fmt.Errorf("%w: JSONB path segment must not contain NUL bytes", ErrInvalidValue)
		}
	}
	return nil
}

func normalizeSubpathUpdates(subs []jsonbSubpathUpdate) []jsonbSubpathUpdate {
	if len(subs) <= 1 {
		return subs
	}
	slices.SortFunc(subs, func(a, b jsonbSubpathUpdate) int {
		return compareStringSlices(a.segments, b.segments)
	})
	kept := subs[:0]
	for _, cur := range subs {
		if len(kept) > 0 && stringSlicePrefix(kept[len(kept)-1].segments, cur.segments) {
			continue
		}
		kept = append(kept, cur)
	}
	return kept
}

func compareStringSlices(a, b []string) int {
	n := min(len(a), len(b))
	for i := range n {
		if c := cmp.Compare(a[i], b[i]); c != 0 {
			return c
		}
	}
	return cmp.Compare(len(a), len(b))
}

func stringSlicePrefix(prefix, target []string) bool {
	if len(prefix) > len(target) {
		return false
	}
	for i := range prefix {
		if prefix[i] != target[i] {
			return false
		}
	}
	return true
}

func encodeJSONBValue(v any) (string, bool, error) {
	if v == nil {
		return "null", true, nil
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", false, fmt.Errorf("%w: marshal JSONB value: %w", ErrInvalidValue, err)
	}
	out := strings.TrimSuffix(buf.String(), "\n")
	if containsJSONNUL(out) {
		return "", false, fmt.Errorf("%w: JSONB value must not contain NUL bytes", ErrInvalidValue)
	}
	return out, out == "null", nil
}

func containsJSONNUL(s string) bool {
	if strings.IndexByte(s, 0) >= 0 {
		return true
	}
	inString := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !inString {
			if c == '"' {
				inString = true
			}
			continue
		}
		if c == '"' {
			inString = false
			continue
		}
		if c == '\\' {
			if i+5 < len(s) && s[i+1] == 'u' && s[i+2] == '0' && s[i+3] == '0' && s[i+4] == '0' && s[i+5] == '0' {
				return true
			}
			i++
		}
	}
	return false
}

func resolveExtraSetMaps(t *Table, vals map[string]any, exprs map[string]string) (map[*Column]columnAssignment, error) {
	out := make(map[*Column]columnAssignment, len(vals)+len(exprs))
	if len(vals) == 0 && len(exprs) == 0 {
		return out, nil
	}
	for _, fp := range slices.Sorted(maps.Keys(vals)) {
		if fp == "" {
			return nil, fmt.Errorf("%w: extra set field path must not be empty", ErrInvalidOption)
		}
		col, ok := t.Lookup(fp)
		if !ok {
			return nil, fmt.Errorf("%w: %w: field %q not found in table", ErrInvalidOption, ErrUnmappedField, fp)
		}
		if col.IsExpression() || col.BareSQL() == "" {
			return nil, fmt.Errorf("%w: column %q is an expression column and cannot be assigned", ErrInvalidOption, fp)
		}
		if _, dup := out[col]; dup {
			return nil, fmt.Errorf("%w: %q", ErrDuplicateAssignment, fp)
		}
		out[col] = columnAssignment{col: col, kind: assignValue, value: vals[fp]}
	}
	for _, fp := range slices.Sorted(maps.Keys(exprs)) {
		if fp == "" {
			return nil, fmt.Errorf("%w: extra set field path must not be empty", ErrInvalidOption)
		}
		col, ok := t.Lookup(fp)
		if !ok {
			return nil, fmt.Errorf("%w: %w: field %q not found in table", ErrInvalidOption, ErrUnmappedField, fp)
		}
		if col.IsExpression() || col.BareSQL() == "" {
			return nil, fmt.Errorf("%w: column %q is an expression column and cannot be assigned", ErrInvalidOption, fp)
		}
		expr := exprs[fp]
		if err := validateExpression(expr); err != nil {
			return nil, fmt.Errorf("%w: column %q: %w", ErrInvalidOption, fp, err)
		}
		if _, dup := out[col]; dup {
			return nil, fmt.Errorf("%w: %q", ErrDuplicateAssignment, fp)
		}
		out[col] = columnAssignment{col: col, kind: assignExpr, expr: expr}
	}
	return out, nil
}

func mergeAssignments(
	t *Table,
	planMap map[*Column]columnAssignment,
	extraMap map[*Column]columnAssignment,
	etagCol *Column,
	newETag etag.ETag,
) ([]columnAssignment, error) {
	for col := range t.Columns() {
		if _, inExtra := extraMap[col]; inExtra {
			if _, inPlan := planMap[col]; inPlan {
				return nil, fmt.Errorf("%w: %q", ErrDuplicateAssignment, col.FieldPath())
			}
		}
	}
	if !newETag.IsZero() {
		if _, dup := extraMap[etagCol]; dup {
			return nil, fmt.Errorf("%w: %q", ErrDuplicateAssignment, etagCol.FieldPath())
		}
		if _, dup := planMap[etagCol]; dup {
			return nil, fmt.Errorf("%w: %q", ErrDuplicateAssignment, etagCol.FieldPath())
		}
	}

	total := len(planMap) + len(extraMap)
	if !newETag.IsZero() {
		total++
	}
	out := make([]columnAssignment, 0, total)
	for col := range t.Columns() {
		if a, ok := planMap[col]; ok {
			out = append(out, a)
			continue
		}
		if a, ok := extraMap[col]; ok {
			out = append(out, a)
			continue
		}
		if !newETag.IsZero() && col == etagCol {
			out = append(out, columnAssignment{col: etagCol, kind: assignValue, value: newETag.String()})
		}
	}
	return out, nil
}

func writeAssignmentRHS(b *sqlBuilder, a columnAssignment, coalesceJSONB bool) {
	switch a.kind {
	case assignValue:
		b.writeArg(a.value)
	case assignExpr:
		b.writeSQL(a.expr)
	case assignJSONB:
		writeJSONBSetChain(b, a.col, coalesceJSONB, a.subpaths)
	default:
		b.writeArg(a.value)
	}
}

func writeJSONBSetChain(b *sqlBuilder, col *Column, coalesceJSONB bool, subs []jsonbSubpathUpdate) {
	prefixes := collectJSONBIntermediatePrefixes(subs)
	for range len(prefixes) + len(subs) {
		b.writeSQL("jsonb_set(")
	}
	writeJSONBBaseExpr(b, col, coalesceJSONB)
	for _, prefix := range prefixes {
		writeJSONBIntermediatePrefix(b, col, coalesceJSONB, prefix)
	}
	for _, sub := range subs {
		b.writeSQL(", ARRAY[")
		for i, seg := range sub.segments {
			if i > 0 {
				b.writeSQL(", ")
			}
			b.writeArgCast(seg, TypeText)
		}
		b.writeSQL("], ")
		if sub.isNull {
			b.writeSQL("'null'::jsonb")
		} else {
			b.writeArgCast(sub.encoded, TypeJSONB)
		}
		b.writeSQL(", true)")
	}
}

func writeJSONBBaseExpr(b *sqlBuilder, col *Column, coalesceJSONB bool) {
	if coalesceJSONB {
		b.writeSQL("CASE WHEN jsonb_typeof(")
		b.writeQualifiedColumn(col)
		b.writeSQL(") = 'object' THEN ")
		b.writeQualifiedColumn(col)
		b.writeSQL(" ELSE '{}'::jsonb END")
		return
	}
	b.writeSQL("'{}'::jsonb")
}

func collectJSONBIntermediatePrefixes(subs []jsonbSubpathUpdate) [][]string {
	var prefixes [][]string
	for _, sub := range subs {
		for k := 1; k < len(sub.segments); k++ {
			prefixes = append(prefixes, sub.segments[:k])
		}
	}
	if len(prefixes) <= 1 {
		return prefixes
	}
	slices.SortFunc(prefixes, comparePrefixOrder)
	kept := prefixes[:1]
	for _, p := range prefixes[1:] {
		if !slices.Equal(kept[len(kept)-1], p) {
			kept = append(kept, p)
		}
	}
	return kept
}

func comparePrefixOrder(a, b []string) int {
	if c := cmp.Compare(len(a), len(b)); c != 0 {
		return c
	}
	return compareStringSlices(a, b)
}

func writeJSONBIntermediatePrefix(b *sqlBuilder, col *Column, coalesceJSONB bool, prefix []string) {
	b.writeSQL(", ARRAY[")
	for i, seg := range prefix {
		if i > 0 {
			b.writeSQL(", ")
		}
		b.writeArgCast(seg, TypeText)
	}
	b.writeSQL("], ")
	if !coalesceJSONB {
		b.writeSQL("'{}'::jsonb, true)")
		return
	}
	b.writeSQL("CASE WHEN jsonb_typeof(")
	writeJSONBBaseExpr(b, col, true)
	b.writeSQL(" #> ")
	writeTextArgArray(b, prefix)
	b.writeSQL(") = 'object' THEN ")
	writeJSONBBaseExpr(b, col, true)
	b.writeSQL(" #> ")
	writeTextArgArray(b, prefix)
	b.writeSQL(" ELSE '{}'::jsonb END, true)")
}

func writeTextArgArray(b *sqlBuilder, segs []string) {
	b.writeSQL("ARRAY[")
	for i, seg := range segs {
		if i > 0 {
			b.writeSQL(", ")
		}
		b.writeArgCast(seg, TypeText)
	}
	b.writeByte(']')
}

func buildETagGuard(
	t *Table,
	expected etag.ETag,
	offset int,
	qualify bool,
	requireETag bool,
	weakComparison bool,
) (Clause, int, error) {
	etagCol := t.ETagColumn()
	if etagCol == nil {
		return Clause{}, 0, fmt.Errorf("%w: cannot compile ETag guard", ErrNoETagColumn)
	}
	if expected.IsZero() {
		if requireETag {
			return Clause{}, 0, fmt.Errorf("%w: %w: %w: expected ETag is required", ErrMissingETag, ErrMissingValue, etag.ErrMissingETag)
		}
		return Clause{}, offset, nil
	}
	if !weakComparison && expected.IsWeak() {
		return Clause{SQL: "FALSE"}, offset, nil
	}

	b, err := newSQLBuilder(offset)
	if err != nil {
		return Clause{}, 0, err
	}
	writeETagGuard(b, etagCol, expected, qualify, weakComparison)
	c, err := b.build()
	if err != nil {
		return Clause{}, 0, err
	}
	return c, b.nextParam(), nil
}

func writeETagGuard(
	b *sqlBuilder,
	etagCol *Column,
	expected etag.ETag,
	qualify bool,
	weakComparison bool,
) {
	if !weakComparison && expected.IsWeak() {
		b.writeSQL("FALSE")
		return
	}
	if qualify {
		b.writeQualifiedColumn(etagCol)
	} else {
		b.writeColumn(etagCol)
	}
	if weakComparison {
		opaque := expected.Value()
		b.writeSQL(" IN (")
		b.writeArg(`"` + opaque + `"`)
		b.writeSQL(", ")
		b.writeArg(`W/"` + opaque + `"`)
		b.writeByte(')')
		return
	}
	b.writeSQL(" = ")
	b.writeArg(expected.String())
}
