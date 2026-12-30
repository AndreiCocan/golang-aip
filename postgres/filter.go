package postgres

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/filtering"
)

// FilterFunc compiles a custom filter function call into a SQL [Clause].
type FilterFunc func(ctx *FilterContext, call *filtering.CheckedCall) (Clause, error)

// FilterTarget describes the column, JSONB subpath, and checked expression
// passed to a [FilterColumnFunc].
type FilterTarget struct {
	Column  *Column
	Subpath []string
	Expr    filtering.CheckedExpr
}

// FilterColumnFunc compiles a custom predicate for a specific column or field path.
type FilterColumnFunc func(ctx *FilterContext, target FilterTarget) (Clause, error)

// FilterOptions configures [Table.Filter] and [Table.FilterString].
type FilterOptions struct {
	Offset                   int
	MaxPredicates            int
	CaseSensitiveTrigram     bool
	DisableNullSafeNotEquals bool
	DisableNullSafeNot       bool
	DisableOrCollapse        bool
	Field                    string
	ErrorDomain              string
	ParseOptions             filtering.ParseOptions
	Functions                map[string]FilterFunc
	Columns                  map[string]FilterColumnFunc
}

// FilterContext exposes table lookups and sub-expression compilation helpers
// to [FilterFunc] and [FilterColumnFunc] hooks.
type FilterContext struct {
	state *compileState
}

// Table returns the [Table] being compiled against.
func (ctx *FilterContext) Table() *Table {
	if ctx == nil || ctx.state == nil {
		return nil
	}
	return ctx.state.table
}

// ResolveField resolves a checked filter field path to its table column and
// optional JSONB subpath segments.
func (ctx *FilterContext) ResolveField(path filtering.FieldPath) (*Column, []string, error) {
	if ctx == nil || ctx.state == nil {
		return nil, nil, fmt.Errorf("%w: filter context must not be nil", ErrInvalidTable)
	}
	col, subpath, _, err := ctx.state.resolveFieldPath(filtering.Span{}, path)
	if err != nil {
		return nil, nil, err
	}
	return col, slices.Clone(subpath), nil
}

// CompileArg compiles a single checked function argument into a 1-based [Clause].
func (ctx *FilterContext) CompileArg(arg filtering.CheckedArg) (Clause, error) {
	if ctx == nil || ctx.state == nil {
		return Clause{}, fmt.Errorf("%w: filter context must not be nil", ErrInvalidTable)
	}
	var b sqlBuilder
	switch arg.Kind() {
	case filtering.CheckedArgField:
		col, subpath, _, err := ctx.state.resolveFieldPath(arg.Span(), arg.Field())
		if err != nil {
			return Clause{}, err
		}
		if len(subpath) == 0 {
			b.writeColumn(col)
			return b.build()
		}
		writeJSONBExtractCast(&b, col, subpath, arg.ValueType())
		return b.build()
	case filtering.CheckedArgValue:
		if err := ctx.state.validateValue(arg.Span(), "", arg.Value()); err != nil {
			return Clause{}, err
		}
		writeValueArg(&b, arg.Value())
		return b.build()
	case filtering.CheckedArgCall:
		if err := ctx.state.compileCall(&b, arg.Call()); err != nil {
			return Clause{}, err
		}
		return b.build()
	default:
		return Clause{}, ctx.state.statusErr(
			arg.Span(),
			ReasonUnsupportedOperator,
			ErrUnsupportedOperator,
			"unsupported function argument",
			map[string]string{"field": "", "operator": ""},
		)
	}
}

// CompileExpr compiles a checked filter expression into a 1-based [Clause].
func (ctx *FilterContext) CompileExpr(expr filtering.CheckedExpr) (Clause, error) {
	if ctx == nil || ctx.state == nil {
		return Clause{}, fmt.Errorf("%w: filter context must not be nil", ErrInvalidTable)
	}
	var b sqlBuilder
	if err := ctx.state.compileExpr(&b, expr); err != nil {
		return Clause{}, err
	}
	return b.build()
}

type filterConfig struct {
	paramOffset              int
	maxPredicates            int
	caseSensitiveTrigram     bool
	disableNullSafeNotEquals bool
	disableNullSafeNot       bool
	disableOrCollapse        bool
	errorDomain              string
	errorField               string
	parseOpts                filtering.ParseOptions
	funcCompilers            map[string]FilterFunc
	colCompilers             map[string]FilterColumnFunc
}

func parseFilterOptions(opts []FilterOptions) (filterConfig, error) {
	opt, err := singleOption(opts, "FilterOptions")
	if err != nil {
		return filterConfig{}, err
	}
	offset, err := normalizeOffset(opt.Offset)
	if err != nil {
		return filterConfig{}, err
	}
	maxPreds := opt.MaxPredicates
	if maxPreds < 0 {
		return filterConfig{}, fmt.Errorf("%w: max predicates must not be negative, got %d", ErrInvalidOption, maxPreds)
	}
	if maxPreds == 0 {
		maxPreds = DefaultMaxFilterPredicates
	}
	if opt.Field != "" && (!utf8.ValidString(opt.Field) || strings.TrimSpace(opt.Field) == "") {
		return filterConfig{}, fmt.Errorf("%w: field must be non-empty valid UTF-8", ErrInvalidOption)
	}
	if opt.ErrorDomain != "" && !isValidErrorDomain(opt.ErrorDomain) {
		return filterConfig{}, fmt.Errorf("%w: error domain must be non-empty printable non-whitespace ASCII", ErrInvalidOption)
	}
	for _, name := range slices.Sorted(maps.Keys(opt.Functions)) {
		fn := opt.Functions[name]
		if strings.TrimSpace(name) == "" {
			return filterConfig{}, fmt.Errorf("%w: function name must not be empty", ErrInvalidOption)
		}
		if fn == nil {
			return filterConfig{}, fmt.Errorf("%w: function compiler for %q must not be nil", ErrInvalidOption, name)
		}
	}
	for _, fp := range slices.Sorted(maps.Keys(opt.Columns)) {
		fn := opt.Columns[fp]
		if strings.TrimSpace(fp) == "" {
			return filterConfig{}, fmt.Errorf("%w: column field path must not be empty", ErrInvalidOption)
		}
		if fn == nil {
			return filterConfig{}, fmt.Errorf("%w: column compiler for %q must not be nil", ErrInvalidOption, fp)
		}
	}
	return filterConfig{
		paramOffset:              offset,
		maxPredicates:            maxPreds,
		caseSensitiveTrigram:     opt.CaseSensitiveTrigram,
		disableNullSafeNotEquals: opt.DisableNullSafeNotEquals,
		disableNullSafeNot:       opt.DisableNullSafeNot,
		disableOrCollapse:        opt.DisableOrCollapse,
		errorDomain:              opt.ErrorDomain,
		errorField:               opt.Field,
		parseOpts:                opt.ParseOptions,
		funcCompilers:            opt.Functions,
		colCompilers:             opt.Columns,
	}, nil
}

func (cfg filterConfig) effectiveErrorDomain() string {
	if cfg.errorDomain != "" {
		return cfg.errorDomain
	}
	return DefaultErrorDomain
}

// Filter compiles a type-checked [filtering.Filter] into a PostgreSQL WHERE
// predicate [Clause] (without a leading "WHERE ").
// Returns an empty [Clause] when prog is nil or empty.
// Returns [ErrInvalidTable], [ErrInvalidOption], [ErrFieldNotFilterable],
// [ErrUnsupportedOperator], [ErrUnsupportedFunction],
// [ErrGlobalSearchUnsupported], [ErrInvalidValue], or [ErrTooManyPredicates]
// when compilation fails.
func (t *Table) Filter(prog *filtering.Filter, opts ...FilterOptions) (Clause, error) {
	if t == nil {
		return Clause{}, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	cfg, err := parseFilterOptions(opts)
	if err != nil {
		return Clause{}, err
	}
	return compileFilterToClause(t, cfg, prog)
}

// FilterString parses input against filterSchema and compiles the resulting
// filter into a PostgreSQL WHERE predicate [Clause] (without a leading "WHERE ").
// Returns an empty [Clause] when input is empty or whitespace-only.
func (t *Table) FilterString(filterSchema *filtering.Schema, input string, opts ...FilterOptions) (Clause, error) {
	if t == nil {
		return Clause{}, fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	cfg, err := parseFilterOptions(opts)
	if err != nil {
		return Clause{}, err
	}
	fOpts := cfg.parseOpts
	if fOpts.Field == "" && cfg.errorField != "" {
		fOpts.Field = cfg.errorField
	}
	if fOpts.ErrorDomain == "" && cfg.errorDomain != "" {
		fOpts.ErrorDomain = cfg.errorDomain
	}
	prog, err := filterSchema.Parse(input, fOpts)
	if err != nil {
		return Clause{}, err
	}
	return compileFilterToClause(t, cfg, prog)
}

func compileFilterToClause(t *Table, cfg filterConfig, prog *filtering.Filter) (Clause, error) {
	if prog == nil || prog.IsEmpty() {
		return Clause{}, nil
	}
	b, err := newSQLBuilder(cfg.paramOffset)
	if err != nil {
		return Clause{}, err
	}
	st := compileState{
		table:  t,
		cfg:    cfg,
		source: prog.Source(),
	}
	if err := st.compileExpr(b, prog.Root()); err != nil {
		return Clause{}, err
	}
	return b.build()
}

type compileState struct {
	table      *Table
	cfg        filterConfig
	source     string
	predicates int
}

func (s *compileState) countPredicate(span filtering.Span) error {
	if s.predicates >= s.cfg.maxPredicates {
		return s.statusErr(
			span,
			ReasonTooManyPredicates,
			ErrTooManyPredicates,
			fmt.Sprintf("filter exceeds maximum predicate count of %d", s.cfg.maxPredicates),
			map[string]string{"max_predicates": strconv.Itoa(s.cfg.maxPredicates)},
		)
	}
	s.predicates++
	return nil
}

func (s *compileState) statusErr(span filtering.Span, reason string, cause error, message string, extra map[string]string) error {
	var meta map[string]string
	if len(extra) > 0 || s.source != "" {
		meta = make(map[string]string, len(extra)+3)
		maps.Copy(meta, extra)
		if s.source != "" {
			pos := filtering.PositionAt(s.source, span.Start)
			meta["offset"] = strconv.Itoa(pos.Offset)
			meta["line"] = strconv.Itoa(pos.Line)
			meta["column"] = strconv.Itoa(pos.Column)
		}
	}
	info := aipstatus.ErrorInfo{
		Reason:   reason,
		Domain:   s.cfg.effectiveErrorDomain(),
		Metadata: meta,
	}
	if s.cfg.errorField == "" {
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
							Field:       s.cfg.errorField,
							Description: message,
							Reason:      reason,
						},
					},
				},
			},
		},
	)
}

func (s *compileState) compileExpr(b *sqlBuilder, expr filtering.CheckedExpr) error {
	switch e := expr.(type) {
	case *filtering.CheckedAnd:
		return s.compileAnd(b, e)
	case *filtering.CheckedOr:
		return s.compileOr(b, e, false)
	case *filtering.CheckedNot:
		return s.compileNot(b, e)
	case *filtering.CheckedCompare:
		return s.compileCompare(b, e)
	case *filtering.CheckedHas:
		return s.compileHas(b, e)
	case *filtering.CheckedCall:
		if err := s.countPredicate(e.Span()); err != nil {
			return err
		}
		return s.compileCall(b, e)
	case *filtering.CheckedGlobal:
		return s.compileGlobal(b, e)
	default:
		return s.statusErr(
			filtering.Span{},
			ReasonUnsupportedOperator,
			ErrUnsupportedOperator,
			"unsupported filter expression",
			map[string]string{"field": "", "operator": ""},
		)
	}
}

func (s *compileState) compileAnd(b *sqlBuilder, e *filtering.CheckedAnd) error {
	n := e.Len()
	for i := range n {
		if i > 0 {
			b.writeSQL(" AND ")
		}
		term := e.Term(i)
		if orNode, ok := term.(*filtering.CheckedOr); ok {
			if err := s.compileOr(b, orNode, true); err != nil {
				return err
			}
			continue
		}
		if err := s.compileExpr(b, term); err != nil {
			return err
		}
	}
	return nil
}

func (s *compileState) compileOr(b *sqlBuilder, e *filtering.CheckedOr, wrapIfUncollapsed bool) error {
	if !s.cfg.disableOrCollapse {
		collapsed, err := s.tryCollapseOr(b, e)
		if err != nil {
			return err
		}
		if collapsed {
			return nil
		}
	}
	if wrapIfUncollapsed {
		b.writeByte('(')
	}
	n := e.Len()
	for i := range n {
		if i > 0 {
			b.writeSQL(" OR ")
		}
		term := e.Term(i)
		_, isAnd := term.(*filtering.CheckedAnd)
		if isAnd {
			b.writeByte('(')
		}
		if err := s.compileExpr(b, term); err != nil {
			return err
		}
		if isAnd {
			b.writeByte(')')
		}
	}
	if wrapIfUncollapsed {
		b.writeByte(')')
	}
	return nil
}

func (s *compileState) compileNot(b *sqlBuilder, e *filtering.CheckedNot) error {
	nullSafe := !s.cfg.disableNullSafeNot && s.isExprNullable(e.Expr())
	if nullSafe {
		b.writeByte('(')
		if err := s.compileExpr(b, e.Expr()); err != nil {
			return err
		}
		b.writeSQL(") IS NOT TRUE")
		return nil
	}
	b.writeSQL("NOT (")
	if err := s.compileExpr(b, e.Expr()); err != nil {
		return err
	}
	b.writeByte(')')
	return nil
}

func (s *compileState) compileGlobal(b *sqlBuilder, e *filtering.CheckedGlobal) error {
	if err := s.validateStringValue(e.Span(), "", e.Value()); err != nil {
		return err
	}
	var stack [8]*Column
	matched := stack[:0]
	hasFilterable := false
	for col := range s.table.GlobalSearchColumns() {
		if !col.Filterable() {
			continue
		}
		hasFilterable = true
		if err := s.countPredicate(e.Span()); err != nil {
			return err
		}
		if s.canGlobalMatchColumn(col, e) {
			matched = append(matched, col)
		}
	}
	if !hasFilterable {
		return s.statusErr(
			e.Span(),
			ReasonGlobalSearchUnsupported,
			ErrGlobalSearchUnsupported,
			"global search is not supported",
			nil,
		)
	}
	if len(matched) == 0 {
		b.writeSQL("FALSE")
		return nil
	}
	if len(matched) > 1 {
		b.writeByte('(')
	}
	for i, col := range matched {
		if i > 0 {
			b.writeSQL(" OR ")
		}
		if err := s.compileGlobalColumn(b, col, e); err != nil {
			return err
		}
	}
	if len(matched) > 1 {
		b.writeByte(')')
	}
	return nil
}

func (s *compileState) notFilterableErr(span filtering.Span, fieldPath string) error {
	msg := "field path is empty"
	if fieldPath != "" {
		msg = fmt.Sprintf("field %q is not filterable", fieldPath)
	}
	return s.statusErr(
		span,
		ReasonFieldNotFilterable,
		ErrFieldNotFilterable,
		msg,
		map[string]string{"field": fieldPath},
	)
}

func (s *compileState) probeTopLevelColumn(fp filtering.FieldPath) (*Column, bool) {
	n := fp.Len()
	if n == 0 {
		return nil, false
	}
	for i := range n {
		if fp.Step(i).Kind() != filtering.StepField {
			return nil, false
		}
	}
	col, ok := s.table.Lookup(joinFieldPrefix(fp, n))
	if !ok || !col.Filterable() || s.lookupColumnCompiler(col, nil) != nil {
		return nil, false
	}
	return col, true
}

func (s *compileState) lookupResourceNamePath(fp filtering.FieldPath) (*compiledResourceName, bool) {
	n := fp.Len()
	if n == 0 {
		return nil, false
	}
	for i := range n {
		if fp.Step(i).Kind() != filtering.StepField {
			return nil, false
		}
	}
	return s.table.lookupResourceName(joinFieldPrefix(fp, n))
}

func (s *compileState) resolveFieldPath(span filtering.Span, fp filtering.FieldPath) (*Column, []string, int, error) {
	n := fp.Len()
	if n == 0 {
		return nil, nil, 0, s.notFilterableErr(span, "")
	}
	if n == 1 && fp.Step(0).Kind() == filtering.StepField {
		name := fp.Step(0).Name()
		col, ok := s.table.Lookup(name)
		if !ok || !col.Filterable() {
			return nil, nil, 0, s.notFilterableErr(span, name)
		}
		return col, nil, 1, nil
	}

	maxFieldSteps := 0
	for i := range n {
		if fp.Step(i).Kind() != filtering.StepField {
			break
		}
		maxFieldSteps++
	}
	if maxFieldSteps == 0 {
		return nil, nil, 0, s.notFilterableErr(span, fp.String())
	}

	for prefixLen := maxFieldSteps; prefixLen >= 1; prefixLen-- {
		col, ok := s.table.Lookup(joinFieldPrefix(fp, prefixLen))
		if !ok {
			continue
		}
		return s.finishFieldResolve(span, fp, col, prefixLen)
	}
	return nil, nil, 0, s.notFilterableErr(span, fp.String())
}

func (s *compileState) finishFieldResolve(span filtering.Span, fp filtering.FieldPath, col *Column, prefixLen int) (*Column, []string, int, error) {
	if !col.Filterable() {
		return nil, nil, 0, s.notFilterableErr(span, fp.String())
	}
	n := fp.Len()
	if prefixLen == n {
		return col, nil, prefixLen, nil
	}
	if col.Kind() != KindJSONB {
		return nil, nil, 0, s.notFilterableErr(span, fp.String())
	}
	subpath := make([]string, n-prefixLen)
	for i := prefixLen; i < n; i++ {
		seg := fp.Step(i).Name()
		if err := s.validateStringValue(span, fp.String(), seg); err != nil {
			return nil, nil, 0, err
		}
		subpath[i-prefixLen] = seg
	}
	return col, subpath, prefixLen, nil
}

func joinFieldPrefix(fp filtering.FieldPath, n int) string {
	if n == 1 {
		return fp.Step(0).Name()
	}
	var b strings.Builder
	for i := range n {
		if i > 0 {
			b.WriteByte('.')
		}
		b.WriteString(fp.Step(i).Name())
	}
	return b.String()
}

func (s *compileState) lookupColumnCompiler(col *Column, subpath []string) FilterColumnFunc {
	if len(s.cfg.colCompilers) == 0 || col == nil {
		return nil
	}
	if len(subpath) > 0 {
		full := col.FieldPath() + "." + strings.Join(subpath, ".")
		if fn, ok := s.cfg.colCompilers[full]; ok {
			return fn
		}
	}
	if fn, ok := s.cfg.colCompilers[col.FieldPath()]; ok {
		return fn
	}
	return nil
}

func (s *compileState) invokeColumnCompiler(b *sqlBuilder, fn FilterColumnFunc, target FilterTarget, fieldPath string) error {
	ctx := &FilterContext{state: s}
	target.Subpath = slices.Clone(target.Subpath)
	c, err := fn(ctx, target)
	if err != nil {
		return err
	}
	if strings.TrimSpace(c.SQL) == "" {
		return fmt.Errorf("%w: column compiler for field %q produced empty SQL", ErrUnsupportedOperator, fieldPath)
	}
	b.appendClause(c)
	return b.err
}

func (s *compileState) compileCall(b *sqlBuilder, call *filtering.CheckedCall) error {
	if call == nil {
		return s.statusErr(
			filtering.Span{},
			ReasonUnsupportedFunction,
			ErrUnsupportedFunction,
			"function call is nil",
			map[string]string{"function": ""},
		)
	}
	fn, ok := s.cfg.funcCompilers[call.Name()]
	if !ok {
		return s.statusErr(
			call.Span(),
			ReasonUnsupportedFunction,
			ErrUnsupportedFunction,
			fmt.Sprintf("function %q is not supported", call.Name()),
			map[string]string{"function": call.Name()},
		)
	}
	ctx := &FilterContext{state: s}
	c, err := fn(ctx, call)
	if err != nil {
		return err
	}
	if strings.TrimSpace(c.SQL) == "" {
		return fmt.Errorf("%w: function %q compiler produced empty SQL", ErrUnsupportedFunction, call.Name())
	}
	b.appendClause(c)
	return b.err
}

func (s *compileState) isExprNullable(expr filtering.CheckedExpr) bool {
	switch e := expr.(type) {
	case *filtering.CheckedAnd:
		for i := range e.Len() {
			if s.isExprNullable(e.Term(i)) {
				return true
			}
		}
		return false
	case *filtering.CheckedOr:
		for i := range e.Len() {
			if s.isExprNullable(e.Term(i)) {
				return true
			}
		}
		return false
	case *filtering.CheckedNot:
		if !s.cfg.disableNullSafeNot {
			return false
		}
		return s.isExprNullable(e.Expr())
	case *filtering.CheckedCall:
		return true
	case *filtering.CheckedGlobal:
		return s.isGlobalNullable()
	case *filtering.CheckedCompare:
		return s.isCompareNullable(e)
	case *filtering.CheckedHas:
		return s.isHasNullable(e)
	default:
		return true
	}
}

func (s *compileState) isGlobalNullable() bool {
	for col := range s.table.GlobalSearchColumns() {
		if !col.Filterable() {
			continue
		}
		if col.Nullable() || s.lookupColumnCompiler(col, nil) != nil {
			return true
		}
	}
	return false
}

func (s *compileState) isCompareNullable(e *filtering.CheckedCompare) bool {
	if e.LeftCall() != nil || e.RightCall() != nil {
		return true
	}
	if rn, ok := s.lookupResourceNamePath(e.Field()); ok {
		if _, hasCustom := s.cfg.colCompilers[rn.fieldPath]; hasCustom {
			return true
		}
		return rn.isNullableCompare(e, s.cfg.disableNullSafeNotEquals)
	}
	if e.Value().IsNull() {
		return false
	}
	col, subpath, _, err := s.resolveFieldPath(e.Span(), e.Field())
	if err != nil {
		return true
	}
	if s.lookupColumnCompiler(col, subpath) != nil {
		return true
	}
	if e.HasWildcard() && e.Pattern().Kind() == filtering.WildcardAny {
		return false
	}
	if e.Comparator() == filtering.ComparatorNotEquals {
		if e.Field().HasNonPrimitiveAncestor() {
			return true
		}
		if !s.cfg.disableNullSafeNotEquals && col.Nullable() && len(subpath) == 0 {
			return false
		}
	}
	if len(subpath) > 0 {
		if e.Comparator() == filtering.ComparatorEquals && !e.HasWildcard() && isJSONNativeValue(e.Value()) {
			return col.Nullable()
		}
		return true
	}
	return col.Nullable()
}

func (s *compileState) isHasNullable(e *filtering.CheckedHas) bool {
	if rn, ok := s.lookupResourceNamePath(e.Field()); ok {
		return s.isResourceNameHasNullable(e, rn)
	}
	col, subpath, _, err := s.resolveFieldPath(e.Span(), e.Field())
	if err != nil || s.lookupColumnCompiler(col, subpath) != nil {
		return true
	}
	if e.Kind() == filtering.HasPresence {
		return isHasPresenceNullable(e, col, subpath)
	}
	if col.Kind() == KindArray && e.HasWildcard() {
		return false
	}
	if col.Kind() == KindJSONB {
		return isJSONBHasNullable(e, col, subpath)
	}
	return col.Nullable()
}

func (s *compileState) isResourceNameHasNullable(e *filtering.CheckedHas, rn *compiledResourceName) bool {
	if _, hasCustom := s.cfg.colCompilers[rn.fieldPath]; hasCustom {
		return true
	}
	if e.Kind() == filtering.HasPresence {
		return false
	}
	return rn.nullable
}

func isHasPresenceNullable(e *filtering.CheckedHas, col *Column, subpath []string) bool {
	if len(subpath) == 0 || e.Field().HasRepeated() {
		return false
	}
	return len(subpath) > 1 || col.Nullable()
}

func isJSONBHasNullable(e *filtering.CheckedHas, col *Column, subpath []string) bool {
	if e.Field().HasRepeated() && (e.HasWildcard() || e.Kind() == filtering.HasMapKey || !isJSONNativeValue(e.Value())) {
		return false
	}
	if len(subpath) == 0 {
		return col.Nullable()
	}
	if !e.HasWildcard() && isJSONBDirectHasKind(e.Kind()) && isJSONNativeValue(e.Value()) {
		return col.Nullable()
	}
	return true
}

func isJSONBDirectHasKind(kind filtering.HasKind) bool {
	switch kind {
	case filtering.HasMapValue, filtering.HasScalarValue, filtering.HasRepeatedElement, filtering.HasRepeatedField:
		return true
	default:
		return false
	}
}

func (s *compileState) tryCollapseOr(b *sqlBuilder, e *filtering.CheckedOr) (bool, error) {
	var stack [8]filtering.CheckedExpr
	terms := collectOrTerms(e, stack[:0])
	if len(terms) < 2 {
		return false, nil
	}
	switch terms[0].(type) {
	case *filtering.CheckedCompare:
		if collapsed, err := s.tryCollapseResourceNameOr(b, terms); collapsed || err != nil {
			return collapsed, err
		}
		return s.tryCollapseScalarEqualsOr(b, terms)
	case *filtering.CheckedHas:
		return s.tryCollapseHasOr(b, terms)
	default:
		return false, nil
	}
}

func collectOrTerms(e *filtering.CheckedOr, out []filtering.CheckedExpr) []filtering.CheckedExpr {
	for i := range e.Len() {
		term := e.Term(i)
		if nested, ok := term.(*filtering.CheckedOr); ok {
			out = collectOrTerms(nested, out)
			continue
		}
		out = append(out, term)
	}
	return out
}

func (s *compileState) tryCollapseScalarEqualsOr(b *sqlBuilder, terms []filtering.CheckedExpr) (bool, error) {
	var targetCol *Column
	var stackVals [8]filtering.Value
	vals := stackVals[:0]

	for _, term := range terms {
		col, val, ok := s.extractCollapsibleScalarEquals(term)
		if !ok {
			return false, nil
		}
		if targetCol == nil {
			targetCol = col
		} else if targetCol != col {
			return false, nil
		}
		vals = append(vals, val)
	}

	for i, val := range vals {
		if err := s.countPredicate(terms[i].Span()); err != nil {
			return false, err
		}
		if err := s.validateValue(terms[i].Span(), targetCol.FieldPath(), val); err != nil {
			return false, err
		}
	}

	b.writeColumn(targetCol)
	b.writeSQL(" IN (")
	for i, val := range vals {
		if i > 0 {
			b.writeSQL(", ")
		}
		writeScalarArg(b, targetCol, val)
	}
	b.writeByte(')')
	return true, nil
}

func (s *compileState) extractCollapsibleScalarEquals(term filtering.CheckedExpr) (*Column, filtering.Value, bool) {
	cmp, ok := term.(*filtering.CheckedCompare)
	if !ok || cmp.LeftCall() != nil || cmp.RightCall() != nil {
		return nil, filtering.Value{}, false
	}
	if cmp.Comparator() != filtering.ComparatorEquals || cmp.Value().IsNull() || cmp.HasWildcard() {
		return nil, filtering.Value{}, false
	}
	col, ok := s.probeTopLevelColumn(cmp.Field())
	if !ok || (col.Kind() != KindScalar && col.Kind() != KindTrigram) {
		return nil, filtering.Value{}, false
	}
	return col, cmp.Value(), true
}

func (s *compileState) tryCollapseHasOr(b *sqlBuilder, terms []filtering.CheckedExpr) (bool, error) {
	first, ok := terms[0].(*filtering.CheckedHas)
	if !ok {
		return false, nil
	}
	switch first.Kind() {
	case filtering.HasRepeatedElement:
		return s.tryCollapseArrayHasOr(b, terms)
	case filtering.HasMapKey:
		return s.tryCollapseMapKeyHasOr(b, terms)
	default:
		return false, nil
	}
}

func (s *compileState) tryCollapseArrayHasOr(b *sqlBuilder, terms []filtering.CheckedExpr) (bool, error) {
	var targetCol *Column
	var stackVals [8]filtering.Value
	vals := stackVals[:0]

	for _, term := range terms {
		has, ok := term.(*filtering.CheckedHas)
		if !ok || has.Kind() != filtering.HasRepeatedElement || has.HasWildcard() || has.Value().IsNull() {
			return false, nil
		}
		col, ok := s.probeTopLevelColumn(has.Field())
		if !ok || col.Kind() != KindArray {
			return false, nil
		}
		if targetCol == nil {
			targetCol = col
		} else if targetCol != col {
			return false, nil
		}
		vals = append(vals, has.Value())
	}

	for i, val := range vals {
		if err := s.countPredicate(terms[i].Span()); err != nil {
			return false, err
		}
		if err := s.validateValue(terms[i].Span(), targetCol.FieldPath(), val); err != nil {
			return false, err
		}
	}

	b.writeColumn(targetCol)
	b.writeSQL(" && ARRAY[")
	for i, val := range vals {
		if i > 0 {
			b.writeSQL(", ")
		}
		writeArrayElemArg(b, targetCol, val)
	}
	b.writeSQL("]::")
	b.writeSQL(targetCol.PGType().String())
	return true, nil
}

func (s *compileState) tryCollapseMapKeyHasOr(b *sqlBuilder, terms []filtering.CheckedExpr) (bool, error) {
	var targetCol *Column
	var stackKeys [8]string
	keys := stackKeys[:0]

	for _, term := range terms {
		has, ok := term.(*filtering.CheckedHas)
		if !ok || has.Kind() != filtering.HasMapKey || has.Value().IsNull() {
			return false, nil
		}
		col, ok := s.probeTopLevelColumn(has.Field())
		if !ok || col.Kind() != KindJSONB {
			return false, nil
		}
		if targetCol == nil {
			targetCol = col
		} else if targetCol != col {
			return false, nil
		}
		key, ok := mapKeyString(has.Value())
		if !ok {
			return false, nil
		}
		keys = append(keys, key)
	}

	for i, key := range keys {
		if err := s.countPredicate(terms[i].Span()); err != nil {
			return false, err
		}
		if err := s.validateStringValue(terms[i].Span(), targetCol.FieldPath(), key); err != nil {
			return false, err
		}
	}

	b.writeColumn(targetCol)
	b.writeSQL(" ?| ARRAY[")
	for i, key := range keys {
		if i > 0 {
			b.writeSQL(", ")
		}
		b.writeArg(key)
	}
	b.writeSQL("]::text[]")
	return true, nil
}

func (s *compileState) compileCompare(b *sqlBuilder, e *filtering.CheckedCompare) error {
	if e.LeftCall() != nil {
		return s.compileCallCompare(b, e)
	}
	if rn, ok := s.lookupResourceNamePath(e.Field()); ok {
		return s.dispatchResourceNameCompare(b, e, rn)
	}

	col, subpath, _, err := s.resolveFieldPath(e.Span(), e.Field())
	if err != nil {
		return err
	}
	if e.RightCall() == nil {
		if err := s.validateCheckedValue(e.Span(), e.Field().String(), e.Value(), e.HasWildcard(), e.Pattern()); err != nil {
			return err
		}
	}
	if err := s.countPredicate(e.Span()); err != nil {
		return err
	}
	if fn := s.lookupColumnCompiler(col, subpath); fn != nil {
		return s.invokeColumnCompiler(b, fn, FilterTarget{
			Column:  col,
			Subpath: subpath,
			Expr:    e,
		}, e.Field().String())
	}
	if e.RightCall() != nil {
		return s.compileFieldCompareCall(b, e, col, subpath)
	}
	if e.Value().IsNull() {
		compileNullCompare(b, e, col, subpath)
		return nil
	}

	switch col.Kind() {
	case KindScalar, KindTrigram:
		return s.compileScalarCompare(b, e, col)
	case KindJSONB:
		return s.compileJSONBCompare(b, e, col, subpath)
	default:
		return s.unsupportedOpErr(e.Span(), e.Field().String(), e.Comparator().String())
	}
}

func (s *compileState) compileCallCompare(b *sqlBuilder, e *filtering.CheckedCompare) error {
	if err := s.countPredicate(e.Span()); err != nil {
		return err
	}
	if e.RightCall() == nil && e.Value().IsNull() {
		if err := s.compileCall(b, e.LeftCall()); err != nil {
			return err
		}
		if e.Comparator() == filtering.ComparatorNotEquals {
			b.writeSQL(" IS NOT NULL")
		} else {
			b.writeSQL(" IS NULL")
		}
		return nil
	}
	if e.RightCall() == nil && e.HasWildcard() {
		if err := s.validateStringValue(e.Span(), "", e.Pattern().Raw()); err != nil {
			return err
		}
		return s.compileCallWildcardCompare(b, e)
	}
	if err := s.compileCall(b, e.LeftCall()); err != nil {
		return err
	}
	opSQL, ok := s.compareOpSQL(e.Comparator(), true, false)
	if !ok {
		return s.unsupportedOpErr(e.Span(), "", e.Comparator().String())
	}
	b.writeSQL(opSQL)
	if e.RightCall() != nil {
		return s.compileCall(b, e.RightCall())
	}
	if err := s.validateValue(e.Span(), "", e.Value()); err != nil {
		return err
	}
	writeValueArg(b, e.Value())
	return nil
}

func (s *compileState) compileCallWildcardCompare(b *sqlBuilder, e *filtering.CheckedCompare) error {
	pat := e.Pattern()
	if pat.Kind() == filtering.WildcardAny {
		if e.Comparator() == filtering.ComparatorNotEquals && s.cfg.disableNullSafeNotEquals {
			b.writeSQL("FALSE")
			return nil
		}
		if err := s.compileCall(b, e.LeftCall()); err != nil {
			return err
		}
		if e.Comparator() == filtering.ComparatorNotEquals {
			b.writeSQL(" IS NULL")
		} else {
			b.writeSQL(" IS NOT NULL")
		}
		return nil
	}
	likePat := wildcardLikePattern(pat)
	if e.Comparator() == filtering.ComparatorNotEquals && !s.cfg.disableNullSafeNotEquals {
		b.writeByte('(')
		if err := s.compileCall(b, e.LeftCall()); err != nil {
			return err
		}
		b.writeSQL(" LIKE ")
		b.writeArg(likePat)
		b.writeSQL(` ESCAPE '\') IS NOT TRUE`)
		return nil
	}
	if err := s.compileCall(b, e.LeftCall()); err != nil {
		return err
	}
	if e.Comparator() == filtering.ComparatorNotEquals {
		b.writeSQL(" NOT LIKE ")
	} else {
		b.writeSQL(" LIKE ")
	}
	b.writeArg(likePat)
	b.writeSQL(` ESCAPE '\'`)
	return nil
}

func (s *compileState) compileFieldCompareCall(b *sqlBuilder, e *filtering.CheckedCompare, col *Column, subpath []string) error {
	switch col.Kind() {
	case KindScalar, KindTrigram:
		b.writeColumn(col)
	case KindJSONB:
		if len(subpath) == 0 {
			b.writeColumn(col)
		} else {
			writeJSONBExtractCast(b, col, subpath, e.RightCall().ReturnType())
		}
	default:
		return s.unsupportedOpErr(e.Span(), e.Field().String(), e.Comparator().String())
	}
	opSQL, ok := s.compareOpSQL(e.Comparator(), true, e.Field().HasNonPrimitiveAncestor())
	if !ok {
		return s.unsupportedOpErr(e.Span(), e.Field().String(), e.Comparator().String())
	}
	b.writeSQL(opSQL)
	return s.compileCall(b, e.RightCall())
}

func compileNullCompare(b *sqlBuilder, e *filtering.CheckedCompare, col *Column, subpath []string) {
	if len(subpath) == 0 {
		b.writeColumn(col)
		if e.Comparator() == filtering.ComparatorNotEquals {
			b.writeSQL(" IS NOT NULL")
		} else {
			b.writeSQL(" IS NULL")
		}
		return
	}
	if e.Comparator() == filtering.ComparatorNotEquals {
		writeJSONBExtractText(b, col, subpath)
		b.writeSQL(" IS NOT NULL")
		return
	}
	if len(subpath) > 1 {
		b.writeByte('(')
		writeJSONBPath(b, col, subpath[:len(subpath)-1])
		b.writeSQL(" IS NOT NULL AND ")
		writeJSONBExtractText(b, col, subpath)
		b.writeSQL(" IS NULL)")
		return
	}
	if col.Nullable() {
		b.writeByte('(')
		b.writeColumn(col)
		b.writeSQL(" IS NOT NULL AND ")
		writeJSONBExtractText(b, col, subpath)
		b.writeSQL(" IS NULL)")
		return
	}
	writeJSONBExtractText(b, col, subpath)
	b.writeSQL(" IS NULL")
}

func (s *compileState) compileScalarCompare(b *sqlBuilder, e *filtering.CheckedCompare, col *Column) error {
	if e.HasWildcard() {
		s.compileScalarWildcardCompare(b, e, col)
		return nil
	}
	opSQL, ok := s.compareOpSQL(e.Comparator(), col.Nullable(), e.Field().HasNonPrimitiveAncestor())
	if !ok {
		return s.unsupportedOpErr(e.Span(), e.Field().String(), e.Comparator().String())
	}
	b.writeColumn(col)
	b.writeSQL(opSQL)
	writeScalarArg(b, col, e.Value())
	return nil
}

func (s *compileState) compileScalarWildcardCompare(b *sqlBuilder, e *filtering.CheckedCompare, col *Column) {
	pat := e.Pattern()
	if pat.Kind() == filtering.WildcardAny {
		s.compileScalarWildcardAny(b, e, col)
		return
	}
	likePat := wildcardLikePattern(pat)
	if e.Comparator() == filtering.ComparatorNotEquals {
		if col.Nullable() && !e.Field().HasNonPrimitiveAncestor() && !s.cfg.disableNullSafeNotEquals {
			b.writeByte('(')
			b.writeColumn(col)
			b.writeSQL(" LIKE ")
			b.writeArg(likePat)
			b.writeSQL(` ESCAPE '\') IS NOT TRUE`)
			return
		}
		b.writeColumn(col)
		b.writeSQL(" NOT LIKE ")
		b.writeArg(likePat)
		b.writeSQL(` ESCAPE '\'`)
		return
	}
	b.writeColumn(col)
	b.writeSQL(" LIKE ")
	b.writeArg(likePat)
	b.writeSQL(` ESCAPE '\'`)
}

func (s *compileState) compileScalarWildcardAny(b *sqlBuilder, e *filtering.CheckedCompare, col *Column) {
	if e.Comparator() == filtering.ComparatorEquals {
		if col.Nullable() {
			b.writeColumn(col)
			b.writeSQL(" IS NOT NULL")
			return
		}
		b.writeSQL("TRUE")
		return
	}
	if col.Nullable() && !e.Field().HasNonPrimitiveAncestor() && !s.cfg.disableNullSafeNotEquals {
		b.writeColumn(col)
		b.writeSQL(" IS NULL")
		return
	}
	b.writeSQL("FALSE")
}

func (s *compileState) compileJSONBCompare(b *sqlBuilder, e *filtering.CheckedCompare, col *Column, subpath []string) error {
	val := e.Value()
	if len(subpath) == 0 {
		return s.compileJSONBRootCompare(b, e, col)
	}
	if e.HasWildcard() {
		compileJSONBWildcardCompare(b, e, col, subpath)
		return nil
	}
	if e.Comparator() == filtering.ComparatorEquals && isJSONNativeValue(val) {
		return s.writeJSONBContainment(b, e.Span(), e.Field().String(), col, subpath, jsonNativeGoValue(val))
	}
	opSQL, ok := s.compareOpSQL(e.Comparator(), true, true)
	if !ok {
		return s.unsupportedOpErr(e.Span(), e.Field().String(), e.Comparator().String())
	}
	writeJSONBExtractCast(b, col, subpath, val.Type())
	b.writeSQL(opSQL)
	writeValueArg(b, val)
	return nil
}

func (s *compileState) compileJSONBRootCompare(b *sqlBuilder, e *filtering.CheckedCompare, col *Column) error {
	if e.HasWildcard() || !isJSONNativeValue(e.Value()) {
		return s.unsupportedOpErr(e.Span(), e.Field().String(), e.Comparator().String())
	}
	encoded, err := encodeJSONB(jsonNativeGoValue(e.Value()))
	if err != nil {
		return s.statusErr(e.Span(), ReasonInvalidValue, ErrInvalidValue, "invalid JSON value", map[string]string{"field": e.Field().String()})
	}
	opSQL, ok := s.compareOpSQL(e.Comparator(), col.Nullable(), e.Field().HasNonPrimitiveAncestor())
	if !ok {
		return s.unsupportedOpErr(e.Span(), e.Field().String(), e.Comparator().String())
	}
	b.writeColumn(col)
	b.writeSQL(opSQL)
	b.writeArgCast(encoded, TypeJSONB)
	return nil
}

func compileJSONBWildcardCompare(b *sqlBuilder, e *filtering.CheckedCompare, col *Column, subpath []string) {
	pat := e.Pattern()
	if pat.Kind() == filtering.WildcardAny {
		if e.Comparator() == filtering.ComparatorNotEquals {
			b.writeSQL("FALSE")
			return
		}
		writeJSONBExtractText(b, col, subpath)
		b.writeSQL(" IS NOT NULL")
		return
	}
	writeJSONBExtractText(b, col, subpath)
	if e.Comparator() == filtering.ComparatorNotEquals {
		b.writeSQL(" NOT LIKE ")
	} else {
		b.writeSQL(" LIKE ")
	}
	b.writeArg(wildcardLikePattern(pat))
	b.writeSQL(` ESCAPE '\'`)
}

func (s *compileState) dispatchResourceNameCompare(b *sqlBuilder, e *filtering.CheckedCompare, rn *compiledResourceName) error {
	if !rn.filterable {
		return s.notFilterableErr(e.Span(), e.Field().String())
	}
	if e.RightCall() == nil {
		if err := s.validateCheckedValue(e.Span(), e.Field().String(), e.Value(), e.HasWildcard(), e.Pattern()); err != nil {
			return err
		}
	}
	if err := s.countPredicate(e.Span()); err != nil {
		return err
	}
	if fn, ok := s.cfg.colCompilers[rn.fieldPath]; ok {
		return s.invokeColumnCompiler(b, fn, FilterTarget{Expr: e}, e.Field().String())
	}
	return s.compileResourceNameCompare(b, e, rn)
}

func (s *compileState) dispatchResourceNameHas(b *sqlBuilder, e *filtering.CheckedHas, rn *compiledResourceName) error {
	if !rn.filterable {
		return s.notFilterableErr(e.Span(), e.Field().String())
	}
	if e.Kind() != filtering.HasPresence {
		if err := s.validateCheckedValue(e.Span(), e.Field().String(), e.Value(), e.HasWildcard(), e.Pattern()); err != nil {
			return err
		}
	}
	if err := s.countPredicate(e.Span()); err != nil {
		return err
	}
	if fn, ok := s.cfg.colCompilers[rn.fieldPath]; ok {
		return s.invokeColumnCompiler(b, fn, FilterTarget{Expr: e}, e.Field().String())
	}
	return s.compileResourceNameHas(b, e, rn)
}

func (s *compileState) compileHas(b *sqlBuilder, e *filtering.CheckedHas) error {
	if rn, ok := s.lookupResourceNamePath(e.Field()); ok {
		return s.dispatchResourceNameHas(b, e, rn)
	}

	col, subpath, prefixLen, err := s.resolveFieldPath(e.Span(), e.Field())
	if err != nil {
		return err
	}
	if e.Kind() != filtering.HasPresence {
		if err := s.validateCheckedValue(e.Span(), e.Field().String(), e.Value(), e.HasWildcard(), e.Pattern()); err != nil {
			return err
		}
	}
	if err := s.countPredicate(e.Span()); err != nil {
		return err
	}
	if fn := s.lookupColumnCompiler(col, subpath); fn != nil {
		return s.invokeColumnCompiler(b, fn, FilterTarget{
			Column:  col,
			Subpath: subpath,
			Expr:    e,
		}, e.Field().String())
	}
	switch e.Kind() {
	case filtering.HasPresence:
		return s.compileHasPresence(b, e, col, subpath, prefixLen)
	case filtering.HasRepeatedElement:
		return s.compileHasRepeatedElement(b, e, col, subpath)
	case filtering.HasRepeatedField:
		return s.compileHasRepeatedField(b, e, col, subpath, prefixLen)
	case filtering.HasMapKey:
		return s.compileHasMapKey(b, e, col, subpath)
	case filtering.HasMapValue:
		return s.compileHasMapValue(b, e, col, subpath)
	case filtering.HasStringMatch:
		return s.compileHasStringMatch(b, e, col, subpath)
	case filtering.HasScalarValue:
		return s.compileHasScalarValue(b, e, col, subpath)
	default:
		return s.unsupportedOpErr(e.Span(), e.Field().String(), ":")
	}
}

func (s *compileState) compileHasPresence(b *sqlBuilder, e *filtering.CheckedHas, col *Column, subpath []string, prefixLen int) error {
	if len(subpath) == 0 {
		return s.compileRootPresence(b, e, col)
	}
	if col.Kind() != KindJSONB {
		return s.unsupportedOpErr(e.Span(), e.Field().String(), ":")
	}
	if e.Field().HasRepeated() {
		return s.compileRepeatedJSONBPresence(b, e, col, subpath, prefixLen)
	}
	writeJSONBKeyExists(b, col, subpath[:len(subpath)-1], subpath[len(subpath)-1])
	return nil
}

func (s *compileState) compileRootPresence(b *sqlBuilder, e *filtering.CheckedHas, col *Column) error {
	switch col.Kind() {
	case KindScalar, KindTrigram:
		b.writeColumn(col)
		b.writeSQL(" IS NOT NULL")
		return nil
	case KindTSVector:
		if col.Nullable() {
			b.writeByte('(')
			b.writeColumn(col)
			b.writeSQL(" IS NOT NULL AND ")
			b.writeColumn(col)
			b.writeSQL(" <> ''::tsvector)")
			return nil
		}
		b.writeColumn(col)
		b.writeSQL(" <> ''::tsvector")
		return nil
	case KindArray:
		if col.Nullable() {
			b.writeByte('(')
			b.writeColumn(col)
			b.writeSQL(" IS NOT NULL AND cardinality(")
			b.writeColumn(col)
			b.writeSQL(") > 0)")
			return nil
		}
		b.writeSQL("cardinality(")
		b.writeColumn(col)
		b.writeSQL(") > 0")
		return nil
	case KindJSONB:
		compileJSONBRootPresence(b, e.Field().ValueType(), col)
		return nil
	default:
		return s.unsupportedOpErr(e.Span(), e.Field().String(), ":")
	}
}

func compileJSONBRootPresence(b *sqlBuilder, vt filtering.ValueType, col *Column) {
	emptyLit := "'{}'::jsonb"
	if vt == filtering.TypeRepeated {
		emptyLit = "'[]'::jsonb"
	}
	if vt == filtering.TypeMessage {
		b.writeColumn(col)
		b.writeSQL(" IS NOT NULL")
		return
	}
	if col.Nullable() {
		b.writeByte('(')
		b.writeColumn(col)
		b.writeSQL(" IS NOT NULL AND ")
		b.writeColumn(col)
		b.writeSQL(" <> ")
		b.writeSQL(emptyLit)
		b.writeByte(')')
		return
	}
	b.writeColumn(col)
	b.writeSQL(" <> ")
	b.writeSQL(emptyLit)
}

func (s *compileState) compileRepeatedJSONBPresence(b *sqlBuilder, e *filtering.CheckedHas, col *Column, subpath []string, prefixLen int) error {
	repRelIdx := findRepeatedRelIndex(e.Field(), prefixLen)
	if repRelIdx < -1 {
		return s.unsupportedOpErr(e.Span(), e.Field().String(), ":")
	}
	var arrPrefix []string
	var elemSubpath []string
	if repRelIdx == -1 {
		elemSubpath = subpath
	} else {
		arrPrefix = subpath[:repRelIdx+1]
		elemSubpath = subpath[repRelIdx+1:]
	}
	if len(elemSubpath) == 0 {
		return s.unsupportedOpErr(e.Span(), e.Field().String(), ":")
	}
	b.writeSQL("EXISTS (SELECT 1 FROM jsonb_array_elements(")
	writeGuardedJSONBArray(b, col, arrPrefix)
	b.writeSQL(") AS _elem WHERE ")
	writeJSONBElemKeyExists(b, elemSubpath[:len(elemSubpath)-1], elemSubpath[len(elemSubpath)-1])
	b.writeByte(')')
	return nil
}

func (s *compileState) compileHasRepeatedElement(b *sqlBuilder, e *filtering.CheckedHas, col *Column, subpath []string) error {
	switch col.Kind() {
	case KindArray:
		if e.HasWildcard() {
			compileArrayWildcardHas(b, e, col)
			return nil
		}
		b.writeColumn(col)
		b.writeSQL(" @> ARRAY[")
		writeArrayElemArg(b, col, e.Value())
		b.writeSQL("]::")
		b.writeSQL(col.PGType().String())
		return nil
	case KindJSONB:
		return s.compileJSONBRepeatedElementHas(b, e, col, subpath)
	default:
		return s.unsupportedOpErr(e.Span(), e.Field().String(), ":")
	}
}

func compileArrayWildcardHas(b *sqlBuilder, e *filtering.CheckedHas, col *Column) {
	pat := e.Pattern()
	b.writeSQL("EXISTS (SELECT 1 FROM unnest(")
	b.writeColumn(col)
	b.writeSQL(") AS _elem WHERE ")
	if pat.Kind() == filtering.WildcardAny {
		b.writeSQL("_elem IS NOT NULL)")
		return
	}
	b.writeSQL("_elem LIKE ")
	b.writeArg(wildcardLikePattern(pat))
	b.writeSQL(` ESCAPE '\')`)
}

func (s *compileState) compileJSONBRepeatedElementHas(b *sqlBuilder, e *filtering.CheckedHas, col *Column, subpath []string) error {
	if !e.HasWildcard() && isJSONNativeValue(e.Value()) {
		arrVal := []any{jsonNativeGoValue(e.Value())}
		return s.writeJSONBContainment(b, e.Span(), e.Field().String(), col, subpath, arrVal)
	}
	b.writeSQL("EXISTS (SELECT 1 FROM jsonb_array_elements_text(")
	writeGuardedJSONBArray(b, col, subpath)
	b.writeSQL(") AS _elem WHERE ")
	if e.HasWildcard() {
		pat := e.Pattern()
		if pat.Kind() == filtering.WildcardAny {
			b.writeSQL("_elem IS NOT NULL)")
			return nil
		}
		b.writeSQL("_elem LIKE ")
		b.writeArg(wildcardLikePattern(pat))
		b.writeSQL(` ESCAPE '\')`)
		return nil
	}
	castType := jsonbCastForType(e.Value().Type())
	b.writeSQL("_elem")
	if castType != "" {
		b.writeSQL("::")
		b.writeSQL(castType)
	}
	b.writeSQL(" = ")
	writeValueArg(b, e.Value())
	b.writeByte(')')
	return nil
}

func (s *compileState) compileHasRepeatedField(b *sqlBuilder, e *filtering.CheckedHas, col *Column, subpath []string, prefixLen int) error {
	if col.Kind() != KindJSONB {
		return s.unsupportedOpErr(e.Span(), e.Field().String(), ":")
	}

	leafType := e.Field().Leaf().ValueType()
	if leafType == filtering.TypeMap || leafType == filtering.TypeStruct {
		return s.compileRepeatedJSONBMapKey(b, e, col, subpath, prefixLen)
	}
	if !e.HasWildcard() && isJSONNativeValue(e.Value()) {
		leafVal := jsonNativeGoValue(e.Value())
		if leafType == filtering.TypeRepeated {
			leafVal = []any{leafVal}
		}
		payload := buildRepeatedJSONBPayload(e.Field(), prefixLen, subpath, leafVal)
		encoded, err := encodeJSONB(payload)
		if err != nil {
			return s.statusErr(e.Span(), ReasonInvalidValue, ErrInvalidValue, "invalid JSON value", map[string]string{"field": e.Field().String()})
		}
		b.writeColumn(col)
		b.writeSQL(" @> ")
		b.writeArgCast(encoded, TypeJSONB)
		return nil
	}

	repRelIdx := findRepeatedRelIndex(e.Field(), prefixLen)
	if repRelIdx < -1 {
		return s.unsupportedOpErr(e.Span(), e.Field().String(), ":")
	}
	var arrPrefix []string
	var elemSubpath []string
	if repRelIdx == -1 {
		elemSubpath = subpath
	} else {
		arrPrefix = subpath[:repRelIdx+1]
		elemSubpath = subpath[repRelIdx+1:]
	}
	b.writeSQL("EXISTS (SELECT 1 FROM jsonb_array_elements(")
	writeGuardedJSONBArray(b, col, arrPrefix)
	b.writeSQL(") AS _elem WHERE ")
	if leafType == filtering.TypeRepeated {
		compileRepeatedJSONBSubArray(b, e, elemSubpath)
		b.writeByte(')')
		return nil
	}
	if e.HasWildcard() {
		writeJSONBElemExtractText(b, elemSubpath)
		if e.Pattern().Kind() == filtering.WildcardAny {
			b.writeSQL(" IS NOT NULL)")
			return nil
		}
		b.writeSQL(" LIKE ")
		b.writeArg(wildcardLikePattern(e.Pattern()))
		b.writeSQL(` ESCAPE '\')`)
		return nil
	}
	writeJSONBElemExtractCast(b, elemSubpath, e.Value().Type())
	b.writeSQL(" = ")
	writeValueArg(b, e.Value())
	b.writeByte(')')
	return nil
}

func compileRepeatedJSONBSubArray(b *sqlBuilder, e *filtering.CheckedHas, elemSubpath []string) {
	b.writeSQL("EXISTS (SELECT 1 FROM jsonb_array_elements_text(")
	writeGuardedJSONBElemArray(b, elemSubpath)
	b.writeSQL(") AS _sub WHERE ")
	if e.HasWildcard() {
		if e.Pattern().Kind() == filtering.WildcardAny {
			b.writeSQL("_sub IS NOT NULL)")
			return
		}
		b.writeSQL("_sub LIKE ")
		b.writeArg(wildcardLikePattern(e.Pattern()))
		b.writeSQL(` ESCAPE '\')`)
		return
	}
	b.writeSQL("_sub")
	if cast := jsonbCastForType(e.Value().Type()); cast != "" {
		b.writeSQL("::")
		b.writeSQL(cast)
	}
	b.writeSQL(" = ")
	writeValueArg(b, e.Value())
	b.writeByte(')')
}

func (s *compileState) compileRepeatedJSONBMapKey(b *sqlBuilder, e *filtering.CheckedHas, col *Column, subpath []string, prefixLen int) error {
	key, ok := mapKeyString(e.Value())
	if !ok {
		return s.statusErr(e.Span(), ReasonInvalidValue, ErrInvalidValue, "invalid map key value", map[string]string{"field": e.Field().String()})
	}
	repRelIdx := findRepeatedRelIndex(e.Field(), prefixLen)
	if repRelIdx < -1 {
		return s.unsupportedOpErr(e.Span(), e.Field().String(), ":")
	}
	var arrPrefix []string
	var elemSubpath []string
	if repRelIdx == -1 {
		elemSubpath = subpath
	} else {
		arrPrefix = subpath[:repRelIdx+1]
		elemSubpath = subpath[repRelIdx+1:]
	}
	b.writeSQL("EXISTS (SELECT 1 FROM jsonb_array_elements(")
	writeGuardedJSONBArray(b, col, arrPrefix)
	b.writeSQL(") AS _elem WHERE ")
	writeJSONBElemKeyExists(b, elemSubpath, key)
	b.writeByte(')')
	return nil
}

func (s *compileState) compileHasMapKey(b *sqlBuilder, e *filtering.CheckedHas, col *Column, subpath []string) error {
	if col.Kind() != KindJSONB {
		return s.unsupportedOpErr(e.Span(), e.Field().String(), ":")
	}
	key, ok := mapKeyString(e.Value())
	if !ok {
		return s.statusErr(e.Span(), ReasonInvalidValue, ErrInvalidValue, "invalid map key value", map[string]string{"field": e.Field().String()})
	}
	writeJSONBKeyExists(b, col, subpath, key)
	return nil
}

func (s *compileState) compileHasMapValue(b *sqlBuilder, e *filtering.CheckedHas, col *Column, subpath []string) error {
	if col.Kind() != KindJSONB || len(subpath) == 0 {
		return s.unsupportedOpErr(e.Span(), e.Field().String(), ":")
	}
	if e.HasWildcard() {
		writeJSONBExtractText(b, col, subpath)
		if e.Pattern().Kind() == filtering.WildcardAny {
			b.writeSQL(" IS NOT NULL")
			return nil
		}
		b.writeSQL(" LIKE ")
		b.writeArg(wildcardLikePattern(e.Pattern()))
		b.writeSQL(` ESCAPE '\'`)
		return nil
	}
	if isJSONNativeValue(e.Value()) {
		return s.writeJSONBContainment(b, e.Span(), e.Field().String(), col, subpath, jsonNativeGoValue(e.Value()))
	}
	writeJSONBExtractCast(b, col, subpath, e.Value().Type())
	b.writeSQL(" = ")
	writeValueArg(b, e.Value())
	return nil
}

func (s *compileState) compileHasStringMatch(b *sqlBuilder, e *filtering.CheckedHas, col *Column, subpath []string) error {
	raw, _ := e.Value().AsString()
	switch col.Kind() {
	case KindTSVector:
		if e.HasWildcard() {
			if e.Pattern().Kind() == filtering.WildcardAny {
				b.writeColumn(col)
				b.writeSQL(" IS NOT NULL")
				return nil
			}
			return s.unsupportedOpErr(e.Span(), e.Field().String(), ":")
		}
		writeTSVectorMatch(b, col, raw)
		return nil
	case KindTrigram:
		s.compileTrigramMatch(b, col, raw, e.Pattern(), e.HasWildcard())
		return nil
	case KindScalar:
		compileScalarStringHas(b, col, raw, e.Pattern(), e.HasWildcard())
		return nil
	case KindJSONB:
		if len(subpath) == 0 {
			return s.unsupportedOpErr(e.Span(), e.Field().String(), ":")
		}
		compileJSONBStringHas(b, col, subpath, raw, e.Pattern(), e.HasWildcard())
		return nil
	default:
		return s.unsupportedOpErr(e.Span(), e.Field().String(), ":")
	}
}

func (s *compileState) compileHasScalarValue(b *sqlBuilder, e *filtering.CheckedHas, col *Column, subpath []string) error {
	switch col.Kind() {
	case KindScalar, KindTrigram:
		if e.HasWildcard() {
			compileScalarStringHas(b, col, e.Pattern().Raw(), e.Pattern(), true)
			return nil
		}
		b.writeColumn(col)
		b.writeSQL(" = ")
		writeScalarArg(b, col, e.Value())
		return nil
	case KindJSONB:
		if e.HasWildcard() {
			if len(subpath) == 0 {
				return s.unsupportedOpErr(e.Span(), e.Field().String(), ":")
			}
			compileJSONBStringHas(b, col, subpath, e.Pattern().Raw(), e.Pattern(), true)
			return nil
		}
		if isJSONNativeValue(e.Value()) {
			return s.writeJSONBContainment(b, e.Span(), e.Field().String(), col, subpath, jsonNativeGoValue(e.Value()))
		}
		if len(subpath) == 0 {
			return s.unsupportedOpErr(e.Span(), e.Field().String(), ":")
		}
		writeJSONBExtractCast(b, col, subpath, e.Value().Type())
		b.writeSQL(" = ")
		writeValueArg(b, e.Value())
		return nil
	default:
		return s.unsupportedOpErr(e.Span(), e.Field().String(), ":")
	}
}

func (s *compileState) compileTrigramMatch(b *sqlBuilder, col *Column, raw string, pat filtering.WildcardPattern, hasWildcard bool) {
	if hasWildcard && pat.Kind() == filtering.WildcardAny {
		if col.Nullable() {
			b.writeColumn(col)
			b.writeSQL(" IS NOT NULL")
		} else {
			b.writeSQL("TRUE")
		}
		return
	}
	likeArg := "%" + escapeLike(raw) + "%"
	if hasWildcard {
		likeArg = wildcardLikePattern(pat)
	}
	b.writeColumn(col)
	if s.cfg.caseSensitiveTrigram {
		b.writeSQL(" LIKE ")
	} else {
		b.writeSQL(" ILIKE ")
	}
	b.writeArg(likeArg)
	b.writeSQL(` ESCAPE '\'`)
}

func compileScalarStringHas(b *sqlBuilder, col *Column, raw string, pat filtering.WildcardPattern, hasWildcard bool) {
	if hasWildcard && pat.Kind() == filtering.WildcardAny {
		if col.Nullable() {
			b.writeColumn(col)
			b.writeSQL(" IS NOT NULL")
		} else {
			b.writeSQL("TRUE")
		}
		return
	}
	likeArg := "%" + escapeLike(raw) + "%"
	if hasWildcard {
		likeArg = wildcardLikePattern(pat)
	}
	b.writeColumn(col)
	b.writeSQL(" LIKE ")
	b.writeArg(likeArg)
	b.writeSQL(` ESCAPE '\'`)
}

func compileJSONBStringHas(b *sqlBuilder, col *Column, subpath []string, raw string, pat filtering.WildcardPattern, hasWildcard bool) {
	if hasWildcard && pat.Kind() == filtering.WildcardAny {
		writeJSONBExtractText(b, col, subpath)
		b.writeSQL(" IS NOT NULL")
		return
	}
	likeArg := "%" + escapeLike(raw) + "%"
	if hasWildcard {
		likeArg = wildcardLikePattern(pat)
	}
	writeJSONBExtractText(b, col, subpath)
	b.writeSQL(" LIKE ")
	b.writeArg(likeArg)
	b.writeSQL(` ESCAPE '\'`)
}

func (s *compileState) canGlobalMatchColumn(col *Column, e *filtering.CheckedGlobal) bool {
	if s.lookupColumnCompiler(col, nil) != nil {
		return true
	}
	switch col.Kind() {
	case KindTSVector:
		return !e.HasWildcard() || e.Pattern().Kind() == filtering.WildcardAny
	case KindTrigram:
		return true
	case KindScalar:
		if isTextPGType(col.PGType()) {
			return true
		}
		if e.HasWildcard() {
			return false
		}
		_, _, ok := parseGlobalTypedArg(col.PGType(), e.Value())
		return ok
	case KindArray:
		if isTextPGType(col.ElementType()) {
			return true
		}
		if e.HasWildcard() {
			return false
		}
		_, _, ok := parseGlobalTypedArg(col.ElementType(), e.Value())
		return ok
	default:
		return true
	}
}

func (s *compileState) compileGlobalColumn(b *sqlBuilder, col *Column, e *filtering.CheckedGlobal) error {
	if fn := s.lookupColumnCompiler(col, nil); fn != nil {
		return s.invokeColumnCompiler(b, fn, FilterTarget{
			Column: col,
			Expr:   e,
		}, col.FieldPath())
	}
	switch col.Kind() {
	case KindTSVector:
		if e.HasWildcard() {
			if e.Pattern().Kind() == filtering.WildcardAny {
				b.writeColumn(col)
				b.writeSQL(" IS NOT NULL")
				return nil
			}
			return s.unsupportedOpErr(e.Span(), col.FieldPath(), ":")
		}
		writeTSVectorMatch(b, col, e.Value())
		return nil
	case KindTrigram:
		s.compileTrigramMatch(b, col, e.Value(), e.Pattern(), e.HasWildcard())
		return nil
	case KindScalar:
		if isTextPGType(col.PGType()) {
			compileGlobalTextColumn(b, col, e)
			return nil
		}
		val, cast, ok := parseGlobalTypedArg(col.PGType(), e.Value())
		if !ok {
			b.writeSQL("FALSE")
			return nil
		}
		b.writeColumn(col)
		b.writeSQL(" = ")
		if !cast.IsZero() {
			b.writeArgCast(val, cast)
		} else {
			b.writeArg(val)
		}
		return nil
	case KindArray:
		if isTextPGType(col.ElementType()) {
			compileGlobalTextArray(b, col, e)
			return nil
		}
		val, _, ok := parseGlobalTypedArg(col.ElementType(), e.Value())
		if !ok {
			b.writeSQL("FALSE")
			return nil
		}
		b.writeColumn(col)
		b.writeSQL(" @> ARRAY[")
		b.writeArg(val)
		b.writeSQL("]::")
		b.writeSQL(col.PGType().String())
		return nil
	default:
		return s.unsupportedOpErr(e.Span(), col.FieldPath(), ":")
	}
}

func compileGlobalTextColumn(b *sqlBuilder, col *Column, e *filtering.CheckedGlobal) {
	if e.HasWildcard() && e.Pattern().Kind() == filtering.WildcardAny {
		if col.Nullable() {
			b.writeColumn(col)
			b.writeSQL(" IS NOT NULL")
		} else {
			b.writeSQL("TRUE")
		}
		return
	}
	likeArg := "%" + escapeLike(e.Value()) + "%"
	if e.HasWildcard() {
		likeArg = wildcardLikePattern(e.Pattern())
	}
	b.writeColumn(col)
	b.writeSQL(" ILIKE ")
	b.writeArg(likeArg)
	b.writeSQL(` ESCAPE '\'`)
}

func compileGlobalTextArray(b *sqlBuilder, col *Column, e *filtering.CheckedGlobal) {
	b.writeSQL("EXISTS (SELECT 1 FROM unnest(")
	b.writeColumn(col)
	b.writeSQL(") AS _elem WHERE ")
	if e.HasWildcard() && e.Pattern().Kind() == filtering.WildcardAny {
		b.writeSQL("_elem IS NOT NULL)")
		return
	}
	likeArg := "%" + escapeLike(e.Value()) + "%"
	if e.HasWildcard() {
		likeArg = wildcardLikePattern(e.Pattern())
	}
	b.writeSQL("_elem ILIKE ")
	b.writeArg(likeArg)
	b.writeSQL(` ESCAPE '\')`)
}

func (s *compileState) compareOpSQL(op filtering.Comparator, nullable bool, hasNonPrimAncestor bool) (string, bool) {
	switch op {
	case filtering.ComparatorEquals:
		return " = ", true
	case filtering.ComparatorNotEquals:
		if nullable && !hasNonPrimAncestor && !s.cfg.disableNullSafeNotEquals {
			return " IS DISTINCT FROM ", true
		}
		return " <> ", true
	case filtering.ComparatorLessThan:
		return " < ", true
	case filtering.ComparatorLessEquals:
		return " <= ", true
	case filtering.ComparatorGreaterThan:
		return " > ", true
	case filtering.ComparatorGreaterEquals:
		return " >= ", true
	default:
		return "", false
	}
}

func (s *compileState) unsupportedOpErr(span filtering.Span, fieldPath, op string) error {
	meta := map[string]string{
		"field":    fieldPath,
		"operator": op,
	}
	msg := fmt.Sprintf("operator %s is not supported", op)
	if fieldPath != "" {
		msg = fmt.Sprintf("operator %s is not supported on field %q", op, fieldPath)
	}
	return s.statusErr(span, ReasonUnsupportedOperator, ErrUnsupportedOperator, msg, meta)
}

func (s *compileState) validateCheckedValue(span filtering.Span, fieldPath string, v filtering.Value, hasWildcard bool, pat filtering.WildcardPattern) error {
	if err := s.validateValue(span, fieldPath, v); err != nil {
		return err
	}
	if hasWildcard {
		return s.validateStringValue(span, fieldPath, pat.Raw())
	}
	return nil
}

func (s *compileState) validateStringValue(span filtering.Span, fieldPath, v string) error {
	if strings.IndexByte(v, 0) >= 0 {
		return s.statusErr(span, ReasonInvalidValue, ErrInvalidValue, "value must not contain NUL bytes", map[string]string{"field": fieldPath})
	}
	if !utf8.ValidString(v) {
		return s.statusErr(span, ReasonInvalidValue, ErrInvalidValue, "value must be valid UTF-8", map[string]string{"field": fieldPath})
	}
	return nil
}

func (s *compileState) validateValue(span filtering.Span, fieldPath string, v filtering.Value) error {
	if v.IsNull() {
		return nil
	}
	switch v.Type() {
	case filtering.TypeString:
		str, _ := v.AsString()
		return s.validateStringValue(span, fieldPath, str)
	case filtering.TypeEnum:
		str, _ := v.AsEnum()
		return s.validateStringValue(span, fieldPath, str)
	case filtering.TypeFloat64:
		f, _ := v.AsFloat64()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return s.statusErr(span, ReasonInvalidValue, ErrInvalidValue, "numeric value must be finite", map[string]string{"field": fieldPath})
		}
		return nil
	default:
		return nil
	}
}

func writeScalarArg(b *sqlBuilder, col *Column, v filtering.Value) {
	switch v.Type() {
	case filtering.TypeString:
		str, _ := v.AsString()
		if needsStringCast(col.PGType()) {
			b.writeArgCast(str, col.PGType())
		} else {
			b.writeArg(str)
		}
	case filtering.TypeEnum:
		str, _ := v.AsEnum()
		if needsStringCast(col.PGType()) {
			b.writeArgCast(str, col.PGType())
		} else {
			b.writeArg(str)
		}
	case filtering.TypeDuration:
		d, _ := v.AsDuration()
		if col.PGType() == TypeInterval {
			b.writeArgCast(formatPGInterval(d), TypeInterval)
		} else {
			b.writeArg(d)
		}
	case filtering.TypeUint64:
		u, _ := v.AsUint64()
		if isNumericPGType(col.PGType()) || u > math.MaxInt64 {
			b.writeArgCast(strconv.FormatUint(u, 10), TypeNumeric)
		} else {
			b.writeArg(int64(u))
		}
	default:
		writeValueArg(b, v)
	}
}

func writeArrayElemArg(b *sqlBuilder, col *Column, v filtering.Value) {
	switch v.Type() {
	case filtering.TypeDuration:
		d, _ := v.AsDuration()
		if col.ElementType() == TypeInterval {
			b.writeArg(formatPGInterval(d))
		} else {
			b.writeArg(d)
		}
	case filtering.TypeUint64:
		u, _ := v.AsUint64()
		if isNumericPGType(col.ElementType()) || u > math.MaxInt64 {
			b.writeArg(strconv.FormatUint(u, 10))
		} else {
			b.writeArg(int64(u))
		}
	default:
		writeValueArg(b, v)
	}
}

func writeValueArg(b *sqlBuilder, v filtering.Value) {
	if v.IsNull() {
		b.writeSQL("NULL")
		return
	}
	switch v.Type() {
	case filtering.TypeDuration:
		d, _ := v.AsDuration()
		b.writeArgCast(formatPGInterval(d), TypeInterval)
	case filtering.TypeUint64:
		u, _ := v.AsUint64()
		b.writeArgCast(strconv.FormatUint(u, 10), TypeNumeric)
	default:
		b.writeArg(v.Any())
	}
}

func (s *compileState) writeJSONBContainment(b *sqlBuilder, span filtering.Span, fieldPath string, col *Column, subpath []string, leafVal any) error {
	payload := wrapJSONBPath(subpath, leafVal)
	encoded, err := encodeJSONB(payload)
	if err != nil {
		return s.statusErr(span, ReasonInvalidValue, ErrInvalidValue, "invalid JSON value", map[string]string{"field": fieldPath})
	}
	b.writeColumn(col)
	b.writeSQL(" @> ")
	b.writeArgCast(encoded, TypeJSONB)
	return nil
}

func wrapJSONBPath(subpath []string, leafVal any) any {
	cur := leafVal
	for _, seg := range slices.Backward(subpath) {
		cur = map[string]any{seg: cur}
	}
	return cur
}

func buildRepeatedJSONBPayload(fp filtering.FieldPath, prefixLen int, subpath []string, leafVal any) any {
	cur := leafVal
	for i, seg := range slices.Backward(subpath) {
		stepIdx := prefixLen + i
		if i < len(subpath)-1 && fp.Step(stepIdx).ValueType() == filtering.TypeRepeated {
			cur = []any{cur}
		}
		cur = map[string]any{seg: cur}
	}
	if fp.Step(prefixLen-1).ValueType() == filtering.TypeRepeated {
		cur = []any{cur}
	}
	return cur
}

func findRepeatedRelIndex(fp filtering.FieldPath, prefixLen int) int {
	for i := prefixLen - 1; i < fp.Len()-1; i++ {
		if fp.Step(i).ValueType() == filtering.TypeRepeated {
			return i - prefixLen
		}
	}
	return -2
}

func encodeJSONB(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	raw := buf.Bytes()
	if len(raw) > 0 && raw[len(raw)-1] == '\n' {
		raw = raw[:len(raw)-1]
	}
	return string(raw), nil
}

func writeJSONBPath(b *sqlBuilder, col *Column, subpath []string) {
	b.writeColumn(col)
	for _, seg := range subpath {
		b.writeSQL(" -> ")
		b.writeArg(seg)
	}
}

func writeJSONBExtractText(b *sqlBuilder, col *Column, subpath []string) {
	b.writeByte('(')
	b.writeColumn(col)
	for i := range len(subpath) - 1 {
		b.writeSQL(" -> ")
		b.writeArg(subpath[i])
	}
	b.writeSQL(" ->> ")
	b.writeArg(subpath[len(subpath)-1])
	b.writeByte(')')
}

func writeJSONBExtractCast(b *sqlBuilder, col *Column, subpath []string, vt filtering.ValueType) {
	writeJSONBExtractText(b, col, subpath)
	if cast := jsonbCastForType(vt); cast != "" {
		b.writeSQL("::")
		b.writeSQL(cast)
	}
}

func writeJSONBKeyExists(b *sqlBuilder, col *Column, prefix []string, key string) {
	if len(prefix) == 0 {
		b.writeColumn(col)
		b.writeSQL(" ? ")
		b.writeArg(key)
		return
	}
	b.writeByte('(')
	writeJSONBPath(b, col, prefix)
	b.writeSQL(") ? ")
	b.writeArg(key)
}

func writeGuardedJSONBArray(b *sqlBuilder, col *Column, subpath []string) {
	writeGuardedJSONBArrayExpr(b, col, "", subpath)
}

func writeGuardedJSONBElemArray(b *sqlBuilder, subpath []string) {
	writeGuardedJSONBArrayExpr(b, nil, "_elem", subpath)
}

func writeGuardedJSONBArrayExpr(b *sqlBuilder, col *Column, baseSQL string, subpath []string) {
	b.writeSQL("CASE WHEN jsonb_typeof(")
	writeJSONBBase(b, col, baseSQL)
	for _, seg := range subpath {
		b.writeSQL(" -> ")
		b.writeArg(seg)
	}
	b.writeSQL(") = 'array' THEN ")
	writeJSONBBase(b, col, baseSQL)
	for _, seg := range subpath {
		b.writeSQL(" -> ")
		b.writeArg(seg)
	}
	b.writeSQL(" ELSE '[]'::jsonb END")
}

func writeJSONBBase(b *sqlBuilder, col *Column, baseSQL string) {
	if col != nil {
		b.writeColumn(col)
		return
	}
	b.writeSQL(baseSQL)
}

func writeJSONBElemKeyExists(b *sqlBuilder, prefix []string, key string) {
	if len(prefix) == 0 {
		b.writeSQL("_elem ? ")
		b.writeArg(key)
		return
	}
	b.writeSQL("(_elem")
	for _, seg := range prefix {
		b.writeSQL(" -> ")
		b.writeArg(seg)
	}
	b.writeSQL(") ? ")
	b.writeArg(key)
}

func writeJSONBElemExtractText(b *sqlBuilder, subpath []string) {
	if len(subpath) == 0 {
		b.writeSQL("_elem")
		return
	}
	b.writeSQL("(_elem")
	for i := range len(subpath) - 1 {
		b.writeSQL(" -> ")
		b.writeArg(subpath[i])
	}
	b.writeSQL(" ->> ")
	b.writeArg(subpath[len(subpath)-1])
	b.writeByte(')')
}

func writeJSONBElemExtractCast(b *sqlBuilder, subpath []string, vt filtering.ValueType) {
	writeJSONBElemExtractText(b, subpath)
	if cast := jsonbCastForType(vt); cast != "" {
		b.writeSQL("::")
		b.writeSQL(cast)
	}
}

func writeTSVectorMatch(b *sqlBuilder, col *Column, term string) {
	b.writeColumn(col)
	b.writeSQL(" @@ ")
	b.writeSQL(tsQueryFunc(col.TSQueryMode()))
	b.writeSQL("('")
	b.writeSQL(col.TSConfig())
	b.writeSQL("', ")
	b.writeArg(term)
	b.writeByte(')')
}

func tsQueryFunc(mode TSQueryMode) string {
	switch mode {
	case TSQueryPlain:
		return "plainto_tsquery"
	case TSQueryPhrase:
		return "phraseto_tsquery"
	default:
		return "websearch_to_tsquery"
	}
}

func escapeLike(s string) string {
	if !strings.ContainsAny(s, `\%_`) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 4)
	for i := range len(s) {
		c := s[i]
		if c == '\\' || c == '%' || c == '_' {
			b.WriteByte('\\')
		}
		b.WriteByte(c)
	}
	return b.String()
}

func wildcardLikePattern(pat filtering.WildcardPattern) string {
	escaped := escapeLike(pat.Value())
	switch pat.Kind() {
	case filtering.WildcardPrefix:
		return escaped + "%"
	case filtering.WildcardSuffix:
		return "%" + escaped
	case filtering.WildcardContains:
		return "%" + escaped + "%"
	case filtering.WildcardAny:
		return "%"
	default:
		return escaped
	}
}

func isJSONNativeValue(v filtering.Value) bool {
	if v.IsNull() {
		return false
	}
	switch v.Type() {
	case filtering.TypeString, filtering.TypeEnum, filtering.TypeBool, filtering.TypeInt64, filtering.TypeUint64, filtering.TypeFloat64:
		return true
	default:
		return false
	}
}

func jsonNativeGoValue(v filtering.Value) any {
	switch v.Type() {
	case filtering.TypeString:
		s, _ := v.AsString()
		return s
	case filtering.TypeEnum:
		s, _ := v.AsEnum()
		return s
	case filtering.TypeBool:
		b, _ := v.AsBool()
		return b
	case filtering.TypeInt64:
		n, _ := v.AsInt64()
		return n
	case filtering.TypeUint64:
		n, _ := v.AsUint64()
		return n
	case filtering.TypeFloat64:
		f, _ := v.AsFloat64()
		return f
	default:
		return v.Any()
	}
}

func jsonbCastForType(vt filtering.ValueType) string {
	switch vt {
	case filtering.TypeInt64:
		return "bigint"
	case filtering.TypeUint64:
		return "numeric"
	case filtering.TypeFloat64:
		return "double precision"
	case filtering.TypeBool:
		return "boolean"
	case filtering.TypeTimestamp:
		return "timestamptz"
	case filtering.TypeDuration:
		return "interval"
	default:
		return ""
	}
}

func mapKeyString(v filtering.Value) (string, bool) {
	switch v.Type() {
	case filtering.TypeString:
		return v.AsString()
	case filtering.TypeInt64:
		n, _ := v.AsInt64()
		return strconv.FormatInt(n, 10), true
	case filtering.TypeUint64:
		n, _ := v.AsUint64()
		return strconv.FormatUint(n, 10), true
	case filtering.TypeBool:
		b, _ := v.AsBool()
		return strconv.FormatBool(b), true
	default:
		return "", false
	}
}

func needsStringCast(t PGType) bool {
	if t.IsZero() {
		return false
	}
	return !isTextPGType(t)
}

func parseGlobalTypedArg(t PGType, raw string) (any, PGType, bool) {
	if isNumericPGType(t) {
		if !isValidPGDecimal(raw) {
			return nil, PGType{}, false
		}
		return raw, TypeNumeric, true
	}
	switch strings.ToLower(t.String()) {
	case "smallint":
		n, err := strconv.ParseInt(raw, 10, 16)
		return n, PGType{}, err == nil
	case "integer":
		n, err := strconv.ParseInt(raw, 10, 32)
		return n, PGType{}, err == nil
	case "bigint":
		n, err := strconv.ParseInt(raw, 10, 64)
		return n, PGType{}, err == nil
	case "real", "double precision":
		f, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, PGType{}, false
		}
		return f, PGType{}, true
	case "boolean":
		switch raw {
		case "true":
			return true, PGType{}, true
		case "false":
			return false, PGType{}, true
		default:
			return nil, PGType{}, false
		}
	case "timestamp", "timestamptz", "timestamp with time zone", "timestamp without time zone":
		ts, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			return nil, PGType{}, false
		}
		return ts.UTC().Round(0), PGType{}, true
	default:
		return nil, PGType{}, false
	}
}

func formatPGInterval(d time.Duration) string {
	neg := d < 0
	var mag uint64
	switch {
	case d == math.MinInt64:
		mag = math.MaxInt64 + 1
	case neg:
		mag = uint64(-d)
	default:
		mag = uint64(d)
	}
	const nanosPerSecond = 1_000_000_000
	sec := mag / nanosPerSecond
	nsec := mag % nanosPerSecond
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	b.WriteString(strconv.FormatUint(sec, 10))
	if nsec > 0 {
		frac := strconv.FormatUint(nsec, 10)
		b.WriteByte('.')
		for range 9 - len(frac) {
			b.WriteByte('0')
		}
		b.WriteString(strings.TrimRight(frac, "0"))
	}
	b.WriteString(" seconds")
	return b.String()
}
