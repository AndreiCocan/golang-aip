package postgres

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/ordering"
	"github.com/AndreiCocan/golang-aip/pagination"
)

// PaginateOptions configures [Table.Paginate], [CursorWhere], [LimitClause],
// [Table.CountQuery], and [Table.EstimateCountQuery].
type PaginateOptions struct {
	Offset           int
	AllowSkip        bool
	DisableLookahead bool
	Field            string
	ErrorDomain      string
}

type paginateErrorConfig struct {
	domain string
	field  string
}

func (c paginateErrorConfig) effectiveDomain() string {
	if c.domain != "" {
		return c.domain
	}
	return DefaultErrorDomain
}

func (c paginateErrorConfig) withDefaultField(field string) paginateErrorConfig {
	if c.field != "" {
		return c
	}
	c.field = field
	return c
}

func (c paginateErrorConfig) newError(reason string, cause error, message string, metadata map[string]string) error {
	info := aipstatus.ErrorInfo{
		Reason:   reason,
		Domain:   c.effectiveDomain(),
		Metadata: metadata,
	}
	if c.field == "" {
		return aipstatus.MustNew(
			aipstatus.CodeInvalidArgument,
			message,
			info,
			aipstatus.Options{Cause: cause},
		)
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
							Field:       c.field,
							Description: message,
							Reason:      reason,
						},
					},
				},
			},
		},
	)
}

type paginateConfig struct {
	paramOffset int
	allowSkip   bool
	lookahead   bool
	errCfg      paginateErrorConfig
}

func parsePaginateOptions(opts []PaginateOptions) (paginateConfig, error) {
	opt, err := singleOption(opts, "PaginateOptions")
	if err != nil {
		return paginateConfig{}, err
	}
	offset, err := normalizeOffset(opt.Offset)
	if err != nil {
		return paginateConfig{}, err
	}
	if opt.Field != "" && (!utf8.ValidString(opt.Field) || strings.TrimSpace(opt.Field) == "") {
		return paginateConfig{}, fmt.Errorf("%w: field must be non-empty valid UTF-8", ErrInvalidOption)
	}
	if opt.ErrorDomain != "" && !isValidErrorDomain(opt.ErrorDomain) {
		return paginateConfig{}, fmt.Errorf("%w: error domain must be non-empty printable non-whitespace ASCII", ErrInvalidOption)
	}
	return paginateConfig{
		paramOffset: offset,
		allowSkip:   opt.AllowSkip,
		lookahead:   !opt.DisableLookahead,
		errCfg: paginateErrorConfig{
			domain: opt.ErrorDomain,
			field:  opt.Field,
		},
	}, nil
}

// PageQuery holds the compiled SQL clauses and placeholder offsets for a
// paginated list query. All methods are nil-safe.
type PageQuery struct {
	ord           *OrderClause
	resolved      pagination.Resolved
	usesTupleSeek bool
	lookahead     bool
	pageSize      int32
	fetchLimit    int64
	sqlOffset     int64
	paramOffset   int
	seekOffset    int
	orderByOffset int
	limitOffset   int
	nextOffset    int
	seek          Clause
	orderBy       Clause
	limit         Clause
	tail          Clause
}

// HasSeek reports whether p contains a keyset seek WHERE predicate.
func (p *PageQuery) HasSeek() bool {
	return p != nil && !p.seek.IsEmpty()
}

// UsesTupleSeek reports whether p uses a PostgreSQL row-value comparison for seeking.
func (p *PageQuery) UsesTupleSeek() bool {
	return p != nil && p.usesTupleSeek
}

// UsesOffset reports whether p emits a SQL OFFSET clause.
func (p *PageQuery) UsesOffset() bool {
	return p != nil && p.sqlOffset > 0
}

// Lookahead reports whether p fetches one extra row (PageSize + 1) to detect
// whether a next page exists.
func (p *PageQuery) Lookahead() bool {
	return p != nil && p.lookahead
}

// PageSize returns the requested page size.
func (p *PageQuery) PageSize() int32 {
	if p == nil {
		return 0
	}
	return p.pageSize
}

// FetchLimit returns the SQL LIMIT value (PageSize + 1 when lookahead is enabled).
func (p *PageQuery) FetchLimit() int64 {
	if p == nil {
		return 0
	}
	return p.fetchLimit
}

// Offset returns the SQL OFFSET value, or 0 when no OFFSET is emitted.
func (p *PageQuery) Offset() int64 {
	if p == nil {
		return 0
	}
	return p.sqlOffset
}

// ParamOffset returns the starting placeholder index for p.
func (p *PageQuery) ParamOffset() int {
	if p == nil {
		return 0
	}
	return p.paramOffset
}

// SeekOffset returns the starting placeholder index for [PageQuery.Seek].
func (p *PageQuery) SeekOffset() int {
	if p == nil {
		return 0
	}
	return p.seekOffset
}

// OrderByOffset returns the starting placeholder index for [PageQuery.OrderBy].
func (p *PageQuery) OrderByOffset() int {
	if p == nil {
		return 0
	}
	return p.orderByOffset
}

// LimitOffset returns the starting placeholder index for [PageQuery.Limit].
func (p *PageQuery) LimitOffset() int {
	if p == nil {
		return 0
	}
	return p.limitOffset
}

// NextOffset returns the next available placeholder index after all clauses in p.
func (p *PageQuery) NextOffset() int {
	if p == nil {
		return 0
	}
	return p.nextOffset
}

// Seek returns the keyset seek WHERE predicate clause (empty when no cursor keys are set).
func (p *PageQuery) Seek() Clause {
	if p == nil {
		return Clause{}
	}
	return p.seek.Clone()
}

// OrderBy returns the rebound ORDER BY clause aligned with p's placeholder numbering.
func (p *PageQuery) OrderBy() Clause {
	if p == nil {
		return Clause{}
	}
	return p.orderBy.Clone()
}

// Limit returns the SQL LIMIT (and optional OFFSET) clause.
func (p *PageQuery) Limit() Clause {
	if p == nil {
		return Clause{}
	}
	return p.limit.Clone()
}

// Tail returns the combined ORDER BY and LIMIT/OFFSET clause.
func (p *PageQuery) Tail() Clause {
	if p == nil {
		return Clause{}
	}
	return p.tail.Clone()
}

// Paginate compiles a keyset or offset [PageQuery] for ord and res.
// Placeholders are numbered contiguously across Seek, OrderBy, and Limit.
// Returns [ErrInvalidTable], [ErrEmptyOrder], [ErrInvalidPageSize],
// [ErrInvalidSkip], [ErrSkipNotAllowed], [ErrInvalidCursor],
// [ErrKeyCountMismatch], [ErrInvalidKeyValue], or [ErrOffsetOverflow] on error.
func (t *Table) Paginate(ord *OrderClause, res pagination.Resolved, opts ...PaginateOptions) (*PageQuery, error) {
	if t == nil {
		return nil, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	cfg, err := parsePaginateOptions(opts)
	if err != nil {
		return nil, err
	}
	if err := validatePaginateInput(ord, res, cfg); err != nil {
		return nil, err
	}

	var seekClause Clause
	usesTupleSeek := false
	if len(res.Cursor.Keys) > 0 {
		seekClause, err = compileSeek(ord, res.Cursor.Keys, cfg.paramOffset, cfg.errCfg.withDefaultField("page_token"))
		if err != nil {
			return nil, err
		}
		usesTupleSeek = ord.CanUseTupleSeek()
	}

	effectiveOffset, ok := addOffsets(res.Cursor.Offset, res.Cursor.RemainingSkip, res.Skip)
	if !ok {
		return nil, cfg.errCfg.withDefaultField("skip").newError(
			ReasonOffsetOverflow,
			ErrOffsetOverflow,
			"Pagination offset exceeds maximum supported value.",
			nil,
		)
	}

	orderByOffset, err := advanceParamOffset(cfg.paramOffset, len(seekClause.Args))
	if err != nil {
		return nil, err
	}

	orderByClause := ord.Clause()
	srcOrderOffset := max(ord.Offset(), 1)
	if len(orderByClause.Args) > 0 && srcOrderOffset != orderByOffset {
		orderByClause, err = orderByClause.RebindFrom(srcOrderOffset, orderByOffset)
		if err != nil {
			return nil, err
		}
	}

	limitOffset, err := advanceParamOffset(orderByOffset, len(orderByClause.Args))
	if err != nil {
		return nil, err
	}

	fetchLimit := computeFetchLimit(res.PageSize, cfg.lookahead)
	limitClause, err := buildLimitClause(fetchLimit, effectiveOffset, limitOffset)
	if err != nil {
		return nil, err
	}

	nextOffset, err := advanceParamOffset(limitOffset, len(limitClause.Args))
	if err != nil {
		return nil, err
	}

	tailArgs := make([]any, 0, len(orderByClause.Args)+len(limitClause.Args))
	tailArgs = append(tailArgs, orderByClause.Args...)
	tailArgs = append(tailArgs, limitClause.Args...)
	tailClause := Clause{
		SQL:  orderByClause.SQL + " " + limitClause.SQL,
		Args: tailArgs,
	}

	return &PageQuery{
		ord:           ord,
		resolved:      res,
		usesTupleSeek: usesTupleSeek,
		lookahead:     cfg.lookahead,
		pageSize:      res.PageSize,
		fetchLimit:    fetchLimit,
		sqlOffset:     effectiveOffset,
		paramOffset:   cfg.paramOffset,
		seekOffset:    cfg.paramOffset,
		orderByOffset: orderByOffset,
		limitOffset:   limitOffset,
		nextOffset:    nextOffset,
		seek:          seekClause,
		orderBy:       orderByClause,
		limit:         limitClause,
		tail:          tailClause,
	}, nil
}

func validatePaginateInput(ord *OrderClause, res pagination.Resolved, cfg paginateConfig) error {
	if ord == nil || ord.IsEmpty() {
		return fmt.Errorf("%w: compiled order must not be empty", ErrEmptyOrder)
	}
	if res.PageSize <= 0 {
		return cfg.errCfg.withDefaultField("page_size").newError(
			ReasonInvalidPageSize,
			ErrInvalidPageSize,
			"Page size must be positive.",
			nil,
		)
	}
	if res.Skip < 0 {
		return cfg.errCfg.withDefaultField("skip").newError(
			ReasonInvalidSkip,
			ErrInvalidSkip,
			"Skip must not be negative.",
			nil,
		)
	}
	tokenErr := cfg.errCfg.withDefaultField("page_token")
	if res.Cursor.Offset < 0 || res.Cursor.RemainingSkip < 0 {
		return tokenErr.newError(ReasonInvalidCursor, ErrInvalidCursor, "Pagination cursor is invalid.", nil)
	}
	if len(res.Cursor.Keys) > 0 && res.Cursor.Offset > 0 {
		return tokenErr.newError(
			ReasonInvalidCursor,
			ErrInvalidCursor,
			"Pagination cursor must not combine keyset keys and offset.",
			nil,
		)
	}
	if (res.Skip > 0 || res.Cursor.RemainingSkip > 0) && !cfg.allowSkip {
		return cfg.errCfg.withDefaultField("skip").newError(
			ReasonSkipNotAllowed,
			ErrSkipNotAllowed,
			"Skip is not supported.",
			nil,
		)
	}
	return nil
}

// CursorWhere compiles a keyset seek WHERE predicate for ord and cursor.
// It emits a tuple comparison when [OrderClause.CanUseTupleSeek] is true and a
// factored disjunction with unique placeholders otherwise.
// Returns an empty [Clause] when cursor has no keys.
func CursorWhere(ord *OrderClause, cursor pagination.Cursor, opts ...PaginateOptions) (Clause, error) {
	cfg, err := parsePaginateOptions(opts)
	if err != nil {
		return Clause{}, err
	}
	if ord == nil || ord.IsEmpty() {
		return Clause{}, fmt.Errorf("%w: compiled order must not be empty", ErrEmptyOrder)
	}
	errCfg := cfg.errCfg.withDefaultField("page_token")
	if cursor.Offset < 0 || cursor.RemainingSkip < 0 {
		return Clause{}, errCfg.newError(ReasonInvalidCursor, ErrInvalidCursor, "Pagination cursor is invalid.", nil)
	}
	if len(cursor.Keys) == 0 {
		return Clause{}, nil
	}
	if cursor.Offset > 0 {
		return Clause{}, errCfg.newError(ReasonInvalidCursor, ErrInvalidCursor, "Pagination cursor must not combine keyset keys and offset.", nil)
	}
	return compileSeek(ord, cursor.Keys, cfg.paramOffset, errCfg)
}

// LimitClause compiles a parameterized LIMIT (and optional OFFSET) clause.
// Lookahead adds 1 to pageSize unless [PaginateOptions.DisableLookahead] is set.
func LimitClause(pageSize int32, offset int64, opts ...PaginateOptions) (Clause, error) {
	cfg, err := parsePaginateOptions(opts)
	if err != nil {
		return Clause{}, err
	}
	if pageSize <= 0 {
		return Clause{}, cfg.errCfg.withDefaultField("page_size").newError(
			ReasonInvalidPageSize,
			ErrInvalidPageSize,
			"Page size must be positive.",
			nil,
		)
	}
	if offset < 0 {
		return Clause{}, cfg.errCfg.withDefaultField("skip").newError(
			ReasonInvalidSkip,
			ErrInvalidSkip,
			"Offset must not be negative.",
			nil,
		)
	}
	if offset > 0 && !cfg.allowSkip {
		return Clause{}, cfg.errCfg.withDefaultField("skip").newError(
			ReasonSkipNotAllowed,
			ErrSkipNotAllowed,
			"Skip is not supported.",
			nil,
		)
	}
	fetchLimit := computeFetchLimit(pageSize, cfg.lookahead)
	return buildLimitClause(fetchLimit, offset, cfg.paramOffset)
}

// CountQuery compiles a SELECT COUNT(*) query against t with an optional WHERE
// predicate clause.
func (t *Table) CountQuery(where Clause, opts ...PaginateOptions) (Clause, error) {
	if t == nil {
		return Clause{}, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	cfg, err := parsePaginateOptions(opts)
	if err != nil {
		return Clause{}, err
	}
	b, err := newSQLBuilder(cfg.paramOffset)
	if err != nil {
		return Clause{}, err
	}
	b.writeSQL("SELECT COUNT(*) FROM ")
	b.writeTable(t.Ref())
	if !where.IsEmpty() {
		if strings.TrimSpace(where.SQL) == "" && len(where.Args) == 0 {
			return b.build()
		}
		b.writeSQL(" WHERE ")
		b.appendClause(where)
	}
	return b.build()
}

// EstimateCountQuery compiles a fast pg_class.reltuples row-count estimate
// query for t.
func (t *Table) EstimateCountQuery(opts ...PaginateOptions) (Clause, error) {
	if t == nil {
		return Clause{}, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	cfg, err := parsePaginateOptions(opts)
	if err != nil {
		return Clause{}, err
	}
	b, err := newSQLBuilder(cfg.paramOffset)
	if err != nil {
		return Clause{}, err
	}
	ref := t.Ref()
	if !ref.PGSchema().IsZero() {
		b.writeSQL("SELECT GREATEST(c.reltuples, 0)::bigint FROM pg_catalog.pg_class AS c JOIN pg_catalog.pg_namespace AS n ON n.oid = c.relnamespace WHERE n.nspname = ")
		b.writeArg(ref.PGSchema().Raw())
		b.writeSQL(" AND c.relname = ")
		b.writeArg(ref.Name().Raw())
		return b.build()
	}
	b.writeSQL("SELECT GREATEST(c.reltuples, 0)::bigint FROM pg_catalog.pg_class AS c WHERE c.relname = ")
	b.writeArg(ref.Name().Raw())
	b.writeSQL(" AND pg_catalog.pg_table_is_visible(c.oid)")
	return b.build()
}

// CursorFromItem builds a keyset [pagination.Cursor] for item by extracting
// the value for every term in ord using extract.
func CursorFromItem[T any](
	ord *OrderClause,
	item T,
	extract func(T, string) (pagination.KeyValue, error),
) (pagination.Cursor, error) {
	if ord == nil || ord.IsEmpty() {
		return pagination.Cursor{}, fmt.Errorf("%w: compiled order must not be empty", ErrEmptyOrder)
	}
	if ord.HasCustom() {
		return pagination.Cursor{}, fmt.Errorf("%w: keyset cursor is not supported for custom order terms", ErrInvalidOption)
	}
	if extract == nil {
		return pagination.Cursor{}, fmt.Errorf("%w: key extractor must not be nil", ErrInvalidOption)
	}

	n := ord.Len()
	keys := make([]pagination.KeyValue, n)
	for i := range n {
		term, _ := ord.Term(i)
		kv, err := extract(item, term.FieldPath())
		if err != nil {
			return pagination.Cursor{}, err
		}
		if kv.IsNull() {
			if !term.Nullable() {
				return pagination.Cursor{}, fmt.Errorf("%w: key at index %d (%q) is null for non-nullable term", ErrInvalidKeyValue, i, term.FieldPath())
			}
		} else if _, ok := extractNonNullKeyValue(kv); !ok {
			return pagination.Cursor{}, fmt.Errorf("%w: key at index %d (%q) has invalid value", ErrInvalidKeyValue, i, term.FieldPath())
		}
		if kv.Kind() == pagination.KindBytes {
			raw, _ := kv.AsBytes()
			kv = pagination.BytesKey(raw)
		}
		keys[i] = kv
	}
	return pagination.Cursor{Keys: keys}, nil
}

// BuildPage trims lookahead rows, derives the next cursor, and encodes the
// next page token through pager while preserving the request fingerprint from pq.
func BuildPage[T any](
	pager *pagination.Pager,
	pq *PageQuery,
	rows []T,
	extract func(T, string) (pagination.KeyValue, error),
	opts ...pagination.TokenOptions,
) (pagination.Page[T], error) {
	if pager == nil {
		return pagination.Page[T]{}, fmt.Errorf("%w: nil pager", ErrInvalidOption)
	}
	if pq == nil || pq.ord == nil || pq.pageSize <= 0 {
		return pagination.Page[T]{}, fmt.Errorf("%w: nil or uninitialized page query", ErrInvalidOption)
	}
	if pq.HasSeek() && extract == nil {
		return pagination.Page[T]{}, fmt.Errorf("%w: key extractor is required for keyset pagination", ErrInvalidOption)
	}
	if extract != nil && pq.ord.HasCustom() {
		return pagination.Page[T]{}, fmt.Errorf("%w: keyset cursor is not supported for custom order terms", ErrInvalidOption)
	}

	var items []T
	var hasMore bool
	if pq.lookahead {
		items, hasMore = pagination.TrimLookahead(rows, pq.pageSize)
	} else {
		limit := int(pq.pageSize)
		if len(rows) > limit {
			items = rows[:limit:limit]
			hasMore = true
		} else {
			items = rows
			hasMore = len(rows) == limit
		}
	}

	if !hasMore || len(items) == 0 {
		return pagination.Page[T]{Items: items}, nil
	}

	var nextCursor pagination.Cursor
	if extract != nil {
		var err error
		nextCursor, err = CursorFromItem(pq.ord, items[len(items)-1], extract)
		if err != nil {
			return pagination.Page[T]{}, err
		}
	} else {
		count := int64(len(items))
		if pq.sqlOffset > math.MaxInt64-count {
			return pagination.Page[T]{}, fmt.Errorf("%w: next page offset exceeds int64", ErrOffsetOverflow)
		}
		nextCursor = pagination.Cursor{Offset: pq.sqlOffset + count}
	}

	token, err := pager.EncodeNext(pq.resolved, nextCursor, opts...)
	if err != nil {
		return pagination.Page[T]{}, err
	}
	return pagination.Page[T]{
		Items:         items,
		NextPageToken: token,
	}, nil
}

type outerBoolOp uint8

const (
	outerNone outerBoolOp = iota
	outerAnd
	outerOr
)

func compileSeek(ord *OrderClause, keys []pagination.KeyValue, paramOffset int, errCfg paginateErrorConfig) (Clause, error) {
	if ord.HasCustom() {
		return Clause{}, fmt.Errorf("%w: keyset seek is not supported for custom order terms", ErrInvalidOption)
	}
	n := ord.Len()
	if len(keys) != n {
		return Clause{}, errCfg.newError(
			ReasonKeyCountMismatch,
			ErrKeyCountMismatch,
			fmt.Sprintf("Pagination cursor has %d keys, expected %d.", len(keys), n),
			map[string]string{
				"key_count":          strconv.Itoa(len(keys)),
				"expected_key_count": strconv.Itoa(n),
			},
		)
	}

	const stackLimit = 4
	var termsBuf [stackLimit]OrderTerm
	var valsBuf [stackLimit]any
	var terms []OrderTerm
	var vals []any
	if n <= stackLimit {
		terms = termsBuf[:n]
		vals = valsBuf[:n]
	} else {
		terms = make([]OrderTerm, n)
		vals = make([]any, n)
	}
	if err := extractSeekKeys(ord, keys, terms, vals, errCfg); err != nil {
		return Clause{}, err
	}

	if ord.CanUseTupleSeek() {
		return compileTupleSeek(terms, vals, paramOffset)
	}

	var satBuf [stackLimit + 1]bool
	var tailSat []bool
	if n <= stackLimit {
		tailSat = satBuf[:n+1]
	} else {
		tailSat = make([]bool, n+1)
	}
	fillTailSatisfiability(tailSat, terms, keys)
	if !tailSat[0] {
		return Clause{SQL: "FALSE"}, nil
	}

	tupleStart := computeTupleStart(terms)

	b, err := newSQLBuilder(paramOffset)
	if err != nil {
		return Clause{}, err
	}

	writeSeekAt(b, terms, keys, vals, 0, tupleStart, tailSat, outerNone)
	return b.build()
}

func extractSeekKeys(
	ord *OrderClause,
	keys []pagination.KeyValue,
	terms []OrderTerm,
	vals []any,
	errCfg paginateErrorConfig,
) error {
	for i := range terms {
		term, _ := ord.Term(i)
		terms[i] = term
		if keys[i].IsNull() {
			if !term.Nullable() {
				return invalidKeyValueError(i, term.FieldPath(), errCfg)
			}
			continue
		}
		val, ok := extractNonNullKeyValue(keys[i])
		if !ok {
			return invalidKeyValueError(i, term.FieldPath(), errCfg)
		}
		vals[i] = val
	}
	return nil
}

func compileTupleSeek(terms []OrderTerm, vals []any, paramOffset int) (Clause, error) {
	b, err := newSQLBuilder(paramOffset)
	if err != nil {
		return Clause{}, err
	}
	if len(terms) >= 2 {
		writeTupleSeek(b, terms, vals)
	} else {
		op, _ := seekOps(terms[0].IsDesc())
		writeTermExpr(b, terms[0])
		b.writeSQL(op)
		b.writeArg(vals[0])
	}
	return b.build()
}

func extractNonNullKeyValue(kv pagination.KeyValue) (any, bool) {
	if !kv.Kind().Valid() {
		return nil, false
	}
	switch kv.Kind() {
	case pagination.KindBool:
		v, _ := kv.AsBool()
		return v, true
	case pagination.KindInt64:
		v, _ := kv.AsInt64()
		return v, true
	case pagination.KindUint64:
		v, _ := kv.AsUint64()
		return v, true
	case pagination.KindFloat64:
		v, _ := kv.AsFloat64()
		if math.IsNaN(v) {
			return nil, false
		}
		return v, true
	case pagination.KindString:
		v, _ := kv.AsString()
		if !utf8.ValidString(v) {
			return nil, false
		}
		return v, true
	case pagination.KindBytes:
		v, _ := kv.AsBytes()
		return v, true
	case pagination.KindTime:
		v, _ := kv.AsTime()
		return v, true
	default:
		return nil, false
	}
}

func invalidKeyValueError(index int, fieldPath string, errCfg paginateErrorConfig) error {
	return errCfg.newError(
		ReasonInvalidKeyValue,
		ErrInvalidKeyValue,
		fmt.Sprintf("Pagination cursor key at index %d is invalid.", index),
		map[string]string{
			"index": strconv.Itoa(index),
			"field": fieldPath,
		},
	)
}

func fillTailSatisfiability(sat []bool, terms []OrderTerm, keys []pagination.KeyValue) {
	n := len(terms)
	sat[n] = false
	for i := n - 1; i >= 0; i-- {
		if keys[i].IsNull() && terms[i].EffectiveNulls() == ordering.NullsLast {
			sat[i] = sat[i+1]
		} else {
			sat[i] = true
		}
	}
}

func computeTupleStart(terms []OrderTerm) int {
	n := len(terms)
	if n < 2 || terms[n-1].Nullable() {
		return n
	}
	dir := terms[n-1].Direction()
	k := n - 1
	for k > 0 && !terms[k-1].Nullable() && terms[k-1].Direction() == dir {
		k--
	}
	if n-k >= 2 {
		return k
	}
	return n
}

func writeSeekAt(
	b *sqlBuilder,
	terms []OrderTerm,
	keys []pagination.KeyValue,
	vals []any,
	i int,
	tupleStart int,
	tailSat []bool,
	outer outerBoolOp,
) {
	if i == tupleStart {
		writeTupleSeek(b, terms[i:], vals[i:])
		return
	}

	term := terms[i]
	hasTail := tailSat[i+1]
	isNull := keys[i].IsNull()
	effNulls := term.EffectiveNulls()

	if isNull {
		writeNullCursorSeek(b, terms, keys, vals, i, tupleStart, tailSat, effNulls, hasTail, outer)
		return
	}

	if term.Nullable() && effNulls == ordering.NullsLast {
		writeNullableLastSeek(b, terms, keys, vals, i, tupleStart, tailSat, hasTail)
		return
	}

	writeDirectOrFactoredSeek(b, terms, keys, vals, i, tupleStart, tailSat, hasTail, outer)
}

func writeTupleSeek(b *sqlBuilder, terms []OrderTerm, vals []any) {
	b.writeByte('(')
	for j, t := range terms {
		if j > 0 {
			b.writeSQL(", ")
		}
		writeTupleElemExpr(b, t)
	}
	if terms[0].IsDesc() {
		b.writeSQL(") < (")
	} else {
		b.writeSQL(") > (")
	}
	for j, v := range vals {
		if j > 0 {
			b.writeSQL(", ")
		}
		b.writeArg(v)
	}
	b.writeByte(')')
}

func writeDirectOrFactoredSeek(
	b *sqlBuilder,
	terms []OrderTerm,
	keys []pagination.KeyValue,
	vals []any,
	i int,
	tupleStart int,
	tailSat []bool,
	hasTail bool,
	outer outerBoolOp,
) {
	term := terms[i]
	op, opEq := seekOps(term.IsDesc())

	if !hasTail {
		writeTermExpr(b, term)
		b.writeSQL(op)
		b.writeArg(vals[i])
		return
	}

	needParens := outer == outerOr
	if needParens {
		b.writeByte('(')
	}
	writeTermExpr(b, term)
	b.writeSQL(opEq)
	b.writeArg(vals[i])
	b.writeSQL(" AND (")
	writeTermExpr(b, term)
	b.writeSQL(op)
	b.writeArg(vals[i])
	b.writeSQL(" OR ")
	writeSeekAt(b, terms, keys, vals, i+1, tupleStart, tailSat, outerOr)
	b.writeByte(')')
	if needParens {
		b.writeByte(')')
	}
}

func writeNullableLastSeek(
	b *sqlBuilder,
	terms []OrderTerm,
	keys []pagination.KeyValue,
	vals []any,
	i int,
	tupleStart int,
	tailSat []bool,
	hasTail bool,
) {
	term := terms[i]
	op, opEq := seekOps(term.IsDesc())

	b.writeByte('(')
	if !hasTail {
		writeTermExpr(b, term)
		b.writeSQL(op)
		b.writeArg(vals[i])
		b.writeSQL(" OR ")
		writeTermExpr(b, term)
		b.writeSQL(" IS NULL)")
		return
	}

	b.writeByte('(')
	writeTermExpr(b, term)
	b.writeSQL(opEq)
	b.writeArg(vals[i])
	b.writeSQL(" AND (")
	writeTermExpr(b, term)
	b.writeSQL(op)
	b.writeArg(vals[i])
	b.writeSQL(" OR ")
	writeSeekAt(b, terms, keys, vals, i+1, tupleStart, tailSat, outerOr)
	b.writeSQL(")) OR ")
	writeTermExpr(b, term)
	b.writeSQL(" IS NULL)")
}

func writeNullCursorSeek(
	b *sqlBuilder,
	terms []OrderTerm,
	keys []pagination.KeyValue,
	vals []any,
	i int,
	tupleStart int,
	tailSat []bool,
	effNulls ordering.NullsOrder,
	hasTail bool,
	outer outerBoolOp,
) {
	term := terms[i]

	if effNulls == ordering.NullsFirst {
		if !hasTail {
			writeTermExpr(b, term)
			b.writeSQL(" IS NOT NULL")
			return
		}
		b.writeByte('(')
		writeTermExpr(b, term)
		b.writeSQL(" IS NOT NULL OR (")
		writeTermExpr(b, term)
		b.writeSQL(" IS NULL AND ")
		writeSeekAt(b, terms, keys, vals, i+1, tupleStart, tailSat, outerAnd)
		b.writeSQL("))")
		return
	}

	needParens := outer == outerOr
	if needParens {
		b.writeByte('(')
	}
	writeTermExpr(b, term)
	b.writeSQL(" IS NULL AND ")
	writeSeekAt(b, terms, keys, vals, i+1, tupleStart, tailSat, outerAnd)
	if needParens {
		b.writeByte(')')
	}
}

func seekOps(isDesc bool) (string, string) {
	if isDesc {
		return " < ", " <= "
	}
	return " > ", " >= "
}

func writeTermExprParts(b *sqlBuilder, expr Clause, collation Ident, wrap bool) {
	if wrap {
		b.writeByte('(')
	}
	b.appendClause(expr)
	if wrap {
		b.writeByte(')')
	}
	if !collation.IsZero() {
		b.writeSQL(" COLLATE ")
		b.writeIdent(collation)
	}
}

func writeTupleElemExpr(b *sqlBuilder, t OrderTerm) {
	collation := t.Collation()
	hasCollation := !collation.IsZero()
	wrap := hasCollation && (t.HasArgs() || (t.Column() != nil && t.Column().IsExpression()))
	writeTermExprParts(b, t.Expr(), collation, wrap)
}

func writeTermExpr(b *sqlBuilder, t OrderTerm) {
	expr := t.Expr()
	isExprCol := t.Column() != nil && t.Column().IsExpression()
	collation := t.Collation()
	wrap := isExprCol || (!collation.IsZero() && len(expr.Args) > 0)
	writeTermExprParts(b, expr, collation, wrap)
}

func computeFetchLimit(pageSize int32, lookahead bool) int64 {
	n := int64(pageSize)
	if lookahead {
		return n + 1
	}
	return n
}

func buildLimitClause(fetchLimit, offset int64, paramOffset int) (Clause, error) {
	b, err := newSQLBuilder(paramOffset)
	if err != nil {
		return Clause{}, err
	}
	b.writeSQL("LIMIT ")
	b.writeArg(fetchLimit)
	if offset > 0 {
		b.writeSQL(" OFFSET ")
		b.writeArg(offset)
	}
	return b.build()
}

func advanceParamOffset(offset, delta int) (int, error) {
	if delta > math.MaxInt-offset {
		return 0, fmt.Errorf("%w: parameter index exceeds maximum", ErrParamOverflow)
	}
	return offset + delta, nil
}

func addOffsets(a, b, c int64) (int64, bool) {
	if a > math.MaxInt64-b {
		return 0, false
	}
	ab := a + b
	if ab > math.MaxInt64-c {
		return 0, false
	}
	return ab + c, true
}
