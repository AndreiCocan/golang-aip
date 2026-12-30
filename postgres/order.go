package postgres

import (
	"fmt"
	"iter"
	"maps"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/ordering"
)

// OrderFunc builds a custom PostgreSQL ORDER BY item for a column and direction.
type OrderFunc func(col *Column, dir ordering.Direction) (Clause, error)

// OrderOptions configures [Table.Order] and [Table.OrderRaw].
// By default, tie-breaker terms match the direction of the last primary term
// so uniform-direction sorts can use tuple keyset seek; set
// PreserveTieBreakerDirection to keep each tie-breaker's configured direction.
type OrderOptions struct {
	Offset                      int
	DefaultOrder                ordering.Order
	TieBreaker                  ordering.Order
	DisableTieBreaker           bool
	PreserveTieBreakerDirection bool
	ExplicitNulls               bool
	QualifiedColumns            bool
	Custom                      map[string]OrderFunc
	Field                       string
	ErrorDomain                 string
}

// OrderTerm describes one compiled item in an [OrderClause].
type OrderTerm struct {
	fieldPath    string
	column       *Column
	expr         Clause
	collation    Ident
	dir          ordering.Direction
	nullsOrder   ordering.NullsOrder
	nullable     bool
	isTieBreaker bool
	isCustom     bool
}

// FieldPath returns the API field path for this term.
func (t OrderTerm) FieldPath() string {
	return t.fieldPath
}

// Column returns the underlying table column, or nil for custom expressions.
func (t OrderTerm) Column() *Column {
	return t.column
}

// Expr returns a copy of the SQL expression clause for this term.
func (t OrderTerm) Expr() Clause {
	return t.expr.Clone()
}

// Collation returns the optional PostgreSQL collation identifier applied to this term.
func (t OrderTerm) Collation() Ident {
	return t.collation
}

// Direction returns the sort direction (ascending or descending).
func (t OrderTerm) Direction() ordering.Direction {
	return t.dir
}

// IsDesc reports whether the term sorts in descending order.
func (t OrderTerm) IsDesc() bool {
	return t.dir == ordering.Desc
}

// NullsOrder returns the explicit NULLS ordering setting for this term.
func (t OrderTerm) NullsOrder() ordering.NullsOrder {
	return t.nullsOrder
}

// EffectiveNulls returns the resolved PostgreSQL NULLS placement for this term's
// direction (NULLS LAST for ASC, NULLS FIRST for DESC by default).
func (t OrderTerm) EffectiveNulls() ordering.NullsOrder {
	return t.nullsOrder.Effective(t.dir)
}

// Nullable reports whether the underlying expression can evaluate to NULL.
func (t OrderTerm) Nullable() bool {
	return t.nullable
}

// IsTieBreaker reports whether this term was appended as a deterministic tie-breaker.
func (t OrderTerm) IsTieBreaker() bool {
	return t.isTieBreaker
}

// IsCustom reports whether this term was compiled by an [OrderFunc].
func (t OrderTerm) IsCustom() bool {
	return t.isCustom
}

// HasArgs reports whether this term binds any SQL parameters.
func (t OrderTerm) HasArgs() bool {
	return len(t.expr.Args) > 0
}

// OrderClause is an immutable compiled PostgreSQL ORDER BY clause with
// structured term metadata consumed by [Table.Paginate] and [CursorWhere].
type OrderClause struct {
	terms         []OrderTerm
	items         Clause
	clauseSQL     string
	paramOffset   int
	hasTieBreaker bool
	hasCustom     bool
}

// IsEmpty reports whether c is nil or contains no ordering terms.
func (c *OrderClause) IsEmpty() bool {
	return c == nil || len(c.terms) == 0
}

// Len returns the number of ordering terms in c.
func (c *OrderClause) Len() int {
	if c == nil {
		return 0
	}
	return len(c.terms)
}

// Term returns the ordering term at index, or false if index is out of range.
func (c *OrderClause) Term(index int) (OrderTerm, bool) {
	if c == nil || index < 0 || index >= len(c.terms) {
		return OrderTerm{}, false
	}
	return c.terms[index], true
}

// Terms returns an iterator over all ordering terms in order.
func (c *OrderClause) Terms() iter.Seq[OrderTerm] {
	return func(yield func(OrderTerm) bool) {
		if c == nil {
			return
		}
		for _, t := range c.terms {
			if !yield(t) {
				return
			}
		}
	}
}

// Items returns the comma-separated ORDER BY item list without the "ORDER BY " prefix.
func (c *OrderClause) Items() Clause {
	if c == nil || len(c.terms) == 0 {
		return Clause{}
	}
	return c.items.Clone()
}

// Clause returns the complete "ORDER BY ..." SQL clause and its arguments.
func (c *OrderClause) Clause() Clause {
	if c == nil || len(c.terms) == 0 {
		return Clause{}
	}
	return Clause{
		SQL:  c.clauseSQL,
		Args: slices.Clone(c.items.Args),
	}
}

// Offset returns the starting placeholder index used when compiling c.
func (c *OrderClause) Offset() int {
	if c == nil {
		return 0
	}
	return c.paramOffset
}

// NextOffset returns the next available placeholder index after c's arguments.
func (c *OrderClause) NextOffset() int {
	if c == nil || c.paramOffset <= 0 {
		return 0
	}
	if len(c.items.Args) > math.MaxInt-c.paramOffset {
		return 0
	}
	return c.paramOffset + len(c.items.Args)
}

// HasTieBreaker reports whether c includes at least one tie-breaker term.
func (c *OrderClause) HasTieBreaker() bool {
	return c != nil && c.hasTieBreaker
}

// HasCustom reports whether c includes any term produced by an [OrderFunc].
func (c *OrderClause) HasCustom() bool {
	return c != nil && c.hasCustom
}

// UniformDirection returns the shared direction and true when every term in c
// is non-custom and sorts in the same direction.
func (c *OrderClause) UniformDirection() (ordering.Direction, bool) {
	if c == nil || len(c.terms) == 0 || c.hasCustom {
		return ordering.Asc, false
	}
	dir := c.terms[0].dir
	for i := 1; i < len(c.terms); i++ {
		if c.terms[i].dir != dir {
			return ordering.Asc, false
		}
	}
	return dir, true
}

// AllNonNull reports whether c is non-empty, has no custom terms, and every
// term references a non-nullable column.
func (c *OrderClause) AllNonNull() bool {
	if c == nil || len(c.terms) == 0 || c.hasCustom {
		return false
	}
	for _, t := range c.terms {
		if t.nullable {
			return false
		}
	}
	return true
}

// CanUseTupleSeek reports whether keyset pagination over c can emit a single
// PostgreSQL row-value comparison such as (a, b) > ($1, $2).
func (c *OrderClause) CanUseTupleSeek() bool {
	if !c.AllNonNull() {
		return false
	}
	_, uniform := c.UniformDirection()
	return uniform
}

type orderErrorConfig struct {
	domain string
	field  string
}

func (c orderErrorConfig) effectiveDomain() string {
	if c.domain != "" {
		return c.domain
	}
	return DefaultErrorDomain
}

func (c orderErrorConfig) effectiveField() string {
	if c.field != "" {
		return c.field
	}
	return "order_by"
}

func (c orderErrorConfig) newError(reason string, cause error, message string, metadata map[string]string) error {
	info := aipstatus.ErrorInfo{
		Reason:   reason,
		Domain:   c.effectiveDomain(),
		Metadata: metadata,
	}
	return aipstatus.MustNew(
		aipstatus.CodeInvalidArgument,
		message,
		info,
		aipstatus.Options{
			Cause: cause,
			Details: []aipstatus.Detail{
				aipstatus.BadRequest{
					FieldViolations: []aipstatus.FieldViolation{
						{
							Field:       c.effectiveField(),
							Description: message,
							Reason:      reason,
						},
					},
				},
			},
		},
	)
}

type orderConfig struct {
	offset             int
	defaultOrder       ordering.Order
	tieBreaker         ordering.Order
	disableTieBreaker  bool
	matchTieBreakerDir bool
	explicitNulls      bool
	qualifiedColumns   bool
	custom             map[string]OrderFunc
	errCfg             orderErrorConfig
}

func parseOrderOptions(t *Table, opts []OrderOptions) (orderConfig, error) {
	opt, err := singleOption(opts, "OrderOptions")
	if err != nil {
		return orderConfig{}, err
	}
	offset, err := normalizeOffset(opt.Offset)
	if err != nil {
		return orderConfig{}, err
	}
	if opt.Field != "" && (!utf8.ValidString(opt.Field) || strings.TrimSpace(opt.Field) == "") {
		return orderConfig{}, fmt.Errorf("%w: field must be non-empty valid UTF-8", ErrInvalidOption)
	}
	if opt.ErrorDomain != "" && !isValidErrorDomain(opt.ErrorDomain) {
		return orderConfig{}, fmt.Errorf("%w: error domain must be non-empty printable non-whitespace ASCII", ErrInvalidOption)
	}
	for _, fp := range slices.Sorted(maps.Keys(opt.Custom)) {
		fn := opt.Custom[fp]
		if strings.TrimSpace(fp) == "" {
			return orderConfig{}, fmt.Errorf("%w: custom order field path must not be empty", ErrInvalidOption)
		}
		if fn == nil {
			return orderConfig{}, fmt.Errorf("%w: custom order function for %q must not be nil", ErrInvalidOption, fp)
		}
		if _, ok := t.Lookup(fp); !ok {
			if _, okRN := t.lookupResourceName(fp); !okRN {
				return orderConfig{}, fmt.Errorf("%w: custom order references unknown field %q", ErrInvalidTable, fp)
			}
		}
	}
	if !opt.DefaultOrder.IsEmpty() {
		if err := validateTableOrder(t, opt.Custom, "default order", opt.DefaultOrder); err != nil {
			return orderConfig{}, err
		}
	}
	if !opt.TieBreaker.IsEmpty() {
		if err := validateTableOrder(t, opt.Custom, "tie-breaker", opt.TieBreaker); err != nil {
			return orderConfig{}, err
		}
	}
	return orderConfig{
		offset:             offset,
		defaultOrder:       opt.DefaultOrder,
		tieBreaker:         opt.TieBreaker,
		disableTieBreaker:  opt.DisableTieBreaker,
		matchTieBreakerDir: !opt.PreserveTieBreakerDirection,
		explicitNulls:      opt.ExplicitNulls,
		qualifiedColumns:   opt.QualifiedColumns,
		custom:             opt.Custom,
		errCfg: orderErrorConfig{
			domain: opt.ErrorDomain,
			field:  opt.Field,
		},
	}, nil
}

func validateTableOrder(t *Table, custom map[string]OrderFunc, label string, ord ordering.Order) error {
	for term := range ord.Terms() {
		path := term.Path()
		if _, ok := custom[path]; ok {
			continue
		}
		if rn, ok := t.lookupResourceName(path); ok {
			if !rn.sortable {
				return fmt.Errorf("%w: %s references unsortable resource name %q", ErrInvalidTable, label, path)
			}
			continue
		}
		col, _, ok := t.ResolveField(path)
		if !ok {
			return fmt.Errorf("%w: %s references unknown field %q", ErrInvalidTable, label, path)
		}
		if !col.Sortable() {
			return fmt.Errorf("%w: %s references unsortable field %q", ErrInvalidTable, label, path)
		}
	}
	return nil
}

// Order compiles a validated [ordering.Plan] into a PostgreSQL [OrderClause].
// When plan is nil or empty, it falls back to [OrderOptions.DefaultOrder] and
// the table's configured tie-breaker.
// Returns [ErrInvalidTable], [ErrInvalidOption], [ErrUnknownOrderField],
// [ErrUnsortableField], or [ErrInvalidCustomOrder] on invalid input.
func (t *Table) Order(plan *ordering.Plan, opts ...OrderOptions) (*OrderClause, error) {
	if t == nil {
		return nil, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	cfg, err := parseOrderOptions(t, opts)
	if err != nil {
		return nil, err
	}
	if plan == nil || plan.IsEmpty() {
		return t.compileOrderRaw(ordering.Order{}, cfg)
	}
	terms := make([]OrderTerm, 0, plan.Len()+t.tieBreakerCount(cfg))
	for cl := range plan.Clauses() {
		compiled, err := t.compileOrderTerms(cfg, cl.Path(), cl.Direction(), cl.Nulls(), cl.IsTieBreaker())
		if err != nil {
			return nil, err
		}
		terms = append(terms, compiled...)
	}
	terms, err = t.appendOrderTieBreakers(cfg, terms)
	if err != nil {
		return nil, err
	}
	return finalizeOrder(terms, cfg)
}

// OrderRaw compiles a parsed [ordering.Order] directly into a PostgreSQL
// [OrderClause] without requiring an [ordering.Plan].
// Returns [ErrInvalidTable], [ErrInvalidOption], [ErrUnknownOrderField],
// [ErrUnsortableField], or [ErrInvalidCustomOrder] on invalid input.
func (t *Table) OrderRaw(ord ordering.Order, opts ...OrderOptions) (*OrderClause, error) {
	if t == nil {
		return nil, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	cfg, err := parseOrderOptions(t, opts)
	if err != nil {
		return nil, err
	}
	return t.compileOrderRaw(ord, cfg)
}

func (t *Table) compileOrderRaw(ord ordering.Order, cfg orderConfig) (*OrderClause, error) {
	active := ord
	if active.IsEmpty() && !cfg.defaultOrder.IsEmpty() {
		active = cfg.defaultOrder
	}
	terms := make([]OrderTerm, 0, active.Len()+t.tieBreakerCount(cfg))
	for term := range active.Terms() {
		compiled, err := t.compileOrderTerms(cfg, term.Path(), term.Direction(), ordering.NullsDefault, false)
		if err != nil {
			return nil, err
		}
		terms = append(terms, compiled...)
	}
	var err error
	terms, err = t.appendOrderTieBreakers(cfg, terms)
	if err != nil {
		return nil, err
	}
	return finalizeOrder(terms, cfg)
}

func (t *Table) tieBreakerCount(cfg orderConfig) int {
	if cfg.disableTieBreaker {
		return 0
	}
	if !cfg.tieBreaker.IsEmpty() {
		return cfg.tieBreaker.Len()
	}
	return t.TieBreakerLen()
}

func (t *Table) compileOrderTerms(
	cfg orderConfig,
	fieldPath string,
	dir ordering.Direction,
	overrideNulls ordering.NullsOrder,
	isTieBreaker bool,
) ([]OrderTerm, error) {
	if !dir.Valid() {
		return nil, fmt.Errorf("%w: invalid direction %v", ErrInvalidOption, dir)
	}
	if !overrideNulls.Valid() {
		return nil, fmt.Errorf("%w: invalid nulls order %v", ErrInvalidOption, overrideNulls)
	}
	if fn, ok := cfg.custom[fieldPath]; ok {
		col, _ := t.Lookup(fieldPath)
		ct, err := buildCustomOrderTerm(fieldPath, col, dir, isTieBreaker, fn)
		if err != nil {
			return nil, err
		}
		return []OrderTerm{ct}, nil
	}
	if rn, ok := t.lookupResourceName(fieldPath); ok {
		if !rn.sortable {
			return nil, cfg.errCfg.newError(
				ReasonUnsortableField,
				ErrUnsortableField,
				fmt.Sprintf("Field %q is not sortable.", fieldPath),
				map[string]string{"field": fieldPath},
			)
		}
		out := make([]OrderTerm, len(rn.vars))
		for i, v := range rn.vars {
			out[i] = buildColumnOrderTerm(v.col.FieldPath(), v.col, "", dir, overrideNulls, isTieBreaker, cfg.qualifiedColumns)
		}
		return out, nil
	}

	col, rem, ok := t.ResolveField(fieldPath)
	if !ok {
		return nil, cfg.errCfg.newError(
			ReasonUnknownOrderField,
			ErrUnknownOrderField,
			fmt.Sprintf("Unknown ordering field %q.", fieldPath),
			map[string]string{"field": fieldPath},
		)
	}
	if !col.Sortable() {
		return nil, cfg.errCfg.newError(
			ReasonUnsortableField,
			ErrUnsortableField,
			fmt.Sprintf("Field %q is not sortable.", fieldPath),
			map[string]string{"field": fieldPath},
		)
	}
	return []OrderTerm{buildColumnOrderTerm(fieldPath, col, rem, dir, overrideNulls, isTieBreaker, cfg.qualifiedColumns)}, nil
}

func buildColumnOrderTerm(
	fieldPath string,
	col *Column,
	rem string,
	dir ordering.Direction,
	overrideNulls ordering.NullsOrder,
	isTieBreaker bool,
	qualifiedColumns bool,
) OrderTerm {
	nulls := col.NullsOrder()
	if overrideNulls != ordering.NullsDefault {
		nulls = overrideNulls
	}
	baseSQL := col.SQL()
	if qualifiedColumns {
		baseSQL = col.QualifiedSQL()
	}
	var expr Clause
	nullable := col.Nullable()
	if rem != "" {
		expr = buildJSONBSubpathExpr(baseSQL, rem)
		nullable = true
	} else {
		expr = Clause{SQL: baseSQL}
	}
	return OrderTerm{
		fieldPath:    fieldPath,
		column:       col,
		expr:         expr,
		collation:    col.Collation(),
		dir:          dir,
		nullsOrder:   nulls,
		nullable:     nullable,
		isTieBreaker: isTieBreaker,
	}
}

func buildCustomOrderTerm(
	fieldPath string,
	col *Column,
	dir ordering.Direction,
	isTieBreaker bool,
	fn OrderFunc,
) (OrderTerm, error) {
	c, err := fn(col, dir)
	if err != nil {
		return OrderTerm{}, fmt.Errorf("%w: field %q: %w", ErrInvalidCustomOrder, fieldPath, err)
	}
	if strings.TrimSpace(c.SQL) == "" {
		return OrderTerm{}, fmt.Errorf("%w: field %q: custom order SQL must not be empty", ErrInvalidCustomOrder, fieldPath)
	}
	validated, err := c.Rebind(1)
	if err != nil {
		return OrderTerm{}, fmt.Errorf("%w: field %q: %w", ErrInvalidCustomOrder, fieldPath, err)
	}
	return OrderTerm{
		fieldPath:    fieldPath,
		column:       col,
		expr:         validated,
		dir:          dir,
		nullsOrder:   col.NullsOrder(),
		nullable:     col.Nullable(),
		isTieBreaker: isTieBreaker,
		isCustom:     true,
	}, nil
}

func buildJSONBSubpathExpr(baseSQL, rem string) Clause {
	var b sqlBuilder
	b.writeSQL(baseSQL)
	var prev string
	hasPrev := false
	for seg := range strings.SplitSeq(rem, ".") {
		if hasPrev {
			b.writeSQL("->")
			b.writeArg(prev)
		}
		prev = seg
		hasPrev = true
	}
	b.writeSQL("->>")
	b.writeArg(prev)
	c, _ := b.build()
	return c
}

func (t *Table) appendOrderTieBreakers(cfg orderConfig, terms []OrderTerm) ([]OrderTerm, error) {
	if cfg.disableTieBreaker {
		return terms, nil
	}
	matchDir := ordering.Asc
	hasMatchDir := cfg.matchTieBreakerDir && len(terms) > 0
	if hasMatchDir {
		matchDir = terms[len(terms)-1].dir
	}
	if !cfg.tieBreaker.IsEmpty() {
		return t.appendExplicitTieBreakers(cfg, terms, hasMatchDir, matchDir)
	}
	return t.appendDefaultTieBreakers(cfg, terms, hasMatchDir, matchDir)
}

func (t *Table) appendExplicitTieBreakers(
	cfg orderConfig,
	terms []OrderTerm,
	hasMatchDir bool,
	matchDir ordering.Direction,
) ([]OrderTerm, error) {
	for tb := range cfg.tieBreaker.Terms() {
		dir := tb.Direction()
		if hasMatchDir {
			dir = matchDir
		}
		compiled, err := t.compileOrderTerms(cfg, tb.Path(), dir, ordering.NullsDefault, true)
		if err != nil {
			return nil, err
		}
		terms = appendUniqueOrderTerms(terms, compiled)
	}
	return terms, nil
}

func (t *Table) appendDefaultTieBreakers(
	cfg orderConfig,
	terms []OrderTerm,
	hasMatchDir bool,
	matchDir ordering.Direction,
) ([]OrderTerm, error) {
	for col := range t.TieBreaker() {
		path := col.FieldPath()
		if containsOrderTermPath(terms, path) {
			continue
		}
		dir := ordering.Asc
		if hasMatchDir {
			dir = matchDir
		}
		compiled, err := t.compileOrderTerms(cfg, path, dir, ordering.NullsDefault, true)
		if err != nil {
			return nil, err
		}
		terms = append(terms, compiled...)
	}
	return terms, nil
}

func appendUniqueOrderTerms(terms, extra []OrderTerm) []OrderTerm {
	for _, ct := range extra {
		if !containsOrderTermPath(terms, ct.fieldPath) {
			terms = append(terms, ct)
		}
	}
	return terms
}

func containsOrderTermPath(terms []OrderTerm, path string) bool {
	for _, t := range terms {
		if t.fieldPath == path {
			return true
		}
	}
	return false
}

func finalizeOrder(terms []OrderTerm, cfg orderConfig) (*OrderClause, error) {
	if len(terms) == 0 {
		return &OrderClause{
			paramOffset: cfg.offset,
		}, nil
	}
	b, err := newSQLBuilder(cfg.offset)
	if err != nil {
		return nil, err
	}
	hasTieBreaker := false
	hasCustom := false
	for i, term := range terms {
		if i > 0 {
			b.writeSQL(", ")
		}
		if term.isTieBreaker {
			hasTieBreaker = true
		}
		if term.isCustom {
			hasCustom = true
			b.appendClause(term.expr)
			continue
		}
		writeOrderTermSQL(b, term, cfg.explicitNulls)
	}
	items, err := b.build()
	if err != nil {
		return nil, err
	}
	return &OrderClause{
		terms:         terms,
		items:         items,
		clauseSQL:     "ORDER BY " + items.SQL,
		paramOffset:   cfg.offset,
		hasTieBreaker: hasTieBreaker,
		hasCustom:     hasCustom,
	}, nil
}

func writeOrderTermSQL(b *sqlBuilder, t OrderTerm, explicitNulls bool) {
	hasCollation := !t.collation.IsZero()
	wrapForCollation := hasCollation && (t.HasArgs() || (t.column != nil && t.column.IsExpression()))
	if wrapForCollation {
		b.writeByte('(')
	}
	b.appendClause(t.expr)
	if wrapForCollation {
		b.writeByte(')')
	}
	if hasCollation {
		b.writeSQL(" COLLATE ")
		b.writeIdent(t.collation)
	}
	if t.dir == ordering.Desc {
		b.writeSQL(" DESC")
	} else {
		b.writeSQL(" ASC")
	}
	if explicitNulls || t.nullsOrder != ordering.NullsDefault {
		if t.EffectiveNulls() == ordering.NullsFirst {
			b.writeSQL(" NULLS FIRST")
		} else {
			b.writeSQL(" NULLS LAST")
		}
	}
}
