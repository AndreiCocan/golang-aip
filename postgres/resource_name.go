package postgres

import (
	"fmt"
	"maps"
	"strconv"
	"strings"

	"github.com/AndreiCocan/golang-aip/fields"
	"github.com/AndreiCocan/golang-aip/filtering"
	"github.com/AndreiCocan/golang-aip/resourcename"
)

// ResourceName maps a resource name API field (such as "name") onto one or
// more underlying PostgreSQL columns using a compiled [resourcename.Pattern].
// Filters, ordering, and field-mask selection expand automatically into
// index-friendly predicates, column lists, and ORDER BY terms across the
// mapped columns.
type ResourceName struct {
	FieldPath    string
	Pattern      *resourcename.Pattern
	Columns      map[string]string
	ParseOptions resourcename.ParseOptions
	Filterable   fields.Optional[bool]
	Sortable     fields.Optional[bool]
	Selectable   fields.Optional[bool]
}

type compiledRNVar struct {
	name string
	col  *Column
}

type compiledResourceName struct {
	fieldPath  string
	pattern    *resourcename.Pattern
	parseOpts  resourcename.ParseOptions
	vars       []compiledRNVar
	literals   []string
	nullable   bool
	filterable bool
	sortable   bool
	selectable bool
	rawColumns map[string]string
	optFilter  fields.Optional[bool]
	optSort    fields.Optional[bool]
	optSelect  fields.Optional[bool]
}

func (rn *compiledResourceName) spec() ResourceName {
	return ResourceName{
		FieldPath:    rn.fieldPath,
		Pattern:      rn.pattern,
		Columns:      maps.Clone(rn.rawColumns),
		ParseOptions: rn.parseOpts,
		Filterable:   rn.optFilter,
		Sortable:     rn.optSort,
		Selectable:   rn.optSelect,
	}
}

func compileTableResourceNames(t *Table, byField map[string]*Column, specs []ResourceName) error {
	if len(specs) == 0 {
		return nil
	}
	compiled := make([]*compiledResourceName, 0, len(specs))
	byRN := make(map[string]*compiledResourceName, len(specs))
	for _, spec := range specs {
		rn, err := compileSingleResourceName(byField, spec)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidTable, err)
		}
		if _, dup := byField[rn.fieldPath]; dup {
			return fmt.Errorf("%w: %w: resource name field %q collides with column", ErrInvalidTable, ErrDuplicateField, rn.fieldPath)
		}
		if _, dup := byRN[rn.fieldPath]; dup {
			return fmt.Errorf("%w: %w: duplicate resource name field %q", ErrInvalidTable, ErrDuplicateField, rn.fieldPath)
		}
		byRN[rn.fieldPath] = rn
		compiled = append(compiled, rn)
	}
	t.resourceNames = compiled
	if len(compiled) > linearScanThreshold {
		t.byRNField = byRN
	}
	return nil
}

type rnVarSummary struct {
	vars      []compiledRNVar
	allFilter bool
	allSort   bool
	allSelect bool
	anyNull   bool
}

func compileSingleResourceName(byField map[string]*Column, spec ResourceName) (*compiledResourceName, error) {
	fieldPath, err := validateResourceNameSpec(spec)
	if err != nil {
		return nil, err
	}
	varCount := spec.Pattern.VarCount()
	summary, err := resolveRNVariables(byField, fieldPath, spec)
	if err != nil {
		return nil, err
	}

	filterable := resolveOptionalBool(spec.Filterable, summary.allFilter)
	sortable := resolveOptionalBool(spec.Sortable, summary.allSort && varCount > 0)
	if sortable && varCount == 0 {
		return nil, fmt.Errorf("%w: resource name %q with zero variables cannot be sortable", ErrInvalidResourceName, fieldPath)
	}
	selectable := resolveOptionalBool(spec.Selectable, summary.allSelect)

	return &compiledResourceName{
		fieldPath:  fieldPath,
		pattern:    spec.Pattern,
		parseOpts:  spec.ParseOptions,
		vars:       summary.vars,
		literals:   decomposePatternLiterals(spec.Pattern.String(), varCount),
		nullable:   summary.anyNull,
		filterable: filterable,
		sortable:   sortable,
		selectable: selectable,
		rawColumns: maps.Clone(spec.Columns),
		optFilter:  spec.Filterable,
		optSort:    spec.Sortable,
		optSelect:  spec.Selectable,
	}, nil
}

func validateResourceNameSpec(spec ResourceName) (string, error) {
	fieldPath := spec.FieldPath
	if fieldPath == "" {
		fieldPath = "name"
	}
	if !isValidFieldPath(fieldPath) {
		return "", fmt.Errorf("%w: invalid field path %q", ErrInvalidResourceName, fieldPath)
	}
	if spec.Pattern == nil {
		return "", fmt.Errorf("%w: resource name %q requires a non-nil pattern", ErrInvalidResourceName, fieldPath)
	}
	if spec.ParseOptions.AllowWildcards || spec.ParseOptions.AllowParentWildcards || len(spec.ParseOptions.WildcardVariables) > 0 {
		return "", fmt.Errorf("%w: resource name %q ParseOptions must not enable wildcard IDs", ErrInvalidResourceName, fieldPath)
	}
	varCount := spec.Pattern.VarCount()
	if len(spec.Columns) != varCount {
		return "", fmt.Errorf("%w: resource name %q has %d column mappings, pattern requires %d", ErrInvalidResourceName, fieldPath, len(spec.Columns), varCount)
	}
	return fieldPath, nil
}

func resolveRNVariables(byField map[string]*Column, fieldPath string, spec ResourceName) (rnVarSummary, error) {
	varCount := spec.Pattern.VarCount()
	summary := rnVarSummary{
		vars:      make([]compiledRNVar, 0, varCount),
		allFilter: true,
		allSort:   true,
		allSelect: true,
	}
	usedCols := make(map[*Column]struct{}, varCount)
	for varName := range spec.Pattern.Variables() {
		col, err := lookupValidRNColumn(byField, fieldPath, varName, spec.Columns[varName], usedCols)
		if err != nil {
			return rnVarSummary{}, err
		}
		usedCols[col] = struct{}{}
		summary.vars = append(summary.vars, compiledRNVar{name: varName, col: col})
		summary.allFilter = summary.allFilter && col.Filterable()
		summary.allSort = summary.allSort && col.Sortable()
		summary.allSelect = summary.allSelect && col.Selectable()
		summary.anyNull = summary.anyNull || col.Nullable()
	}
	return summary, nil
}

func lookupValidRNColumn(byField map[string]*Column, fieldPath, varName, colField string, used map[*Column]struct{}) (*Column, error) {
	if colField == "" {
		return nil, fmt.Errorf("%w: resource name %q missing column mapping for variable %q", ErrInvalidResourceName, fieldPath, varName)
	}
	col, ok := byField[colField]
	if !ok {
		return nil, fmt.Errorf("%w: resource name %q variable %q references unknown column field %q", ErrInvalidResourceName, fieldPath, varName, colField)
	}
	if col.IsExpression() {
		return nil, fmt.Errorf("%w: resource name %q variable %q must not map to expression column %q", ErrInvalidResourceName, fieldPath, varName, colField)
	}
	if col.Kind() != KindScalar && col.Kind() != KindTrigram && col.Kind() != KindCustom {
		return nil, fmt.Errorf("%w: resource name %q variable %q must map to a scalar column (got %s)", ErrInvalidResourceName, fieldPath, varName, col.Kind())
	}
	if col.PGType().IsArray() {
		return nil, fmt.Errorf("%w: resource name %q variable %q must not map to array column %q", ErrInvalidResourceName, fieldPath, varName, colField)
	}
	if _, dup := used[col]; dup {
		return nil, fmt.Errorf("%w: resource name %q maps multiple variables to column %q", ErrInvalidResourceName, fieldPath, colField)
	}
	return col, nil
}

func resolveOptionalBool(opt fields.Optional[bool], fallback bool) bool {
	if v, ok := opt.Get(); ok {
		return v
	}
	return fallback
}

func decomposePatternLiterals(raw string, varCount int) []string {
	lits := make([]string, 0, varCount+1)
	cur := raw
	for range varCount {
		openIdx := strings.IndexByte(cur, '{')
		if openIdx < 0 {
			break
		}
		closeIdx := strings.IndexByte(cur[openIdx+1:], '}')
		if closeIdx < 0 {
			break
		}
		lits = append(lits, cur[:openIdx])
		cur = cur[openIdx+1+closeIdx+1:]
	}
	lits = append(lits, cur)
	return lits
}

type rnBoundValue struct {
	val  any
	cast PGType
}

func (rn *compiledResourceName) parseLiteral(raw string) ([]rnBoundValue, bool) {
	parsed, err := rn.pattern.Parse(raw, rn.parseOpts)
	if err != nil {
		return nil, false
	}
	out := make([]rnBoundValue, len(rn.vars))
	for i, v := range rn.vars {
		strVal, ok := parsed.At(i)
		if !ok {
			return nil, false
		}
		bound, ok := parseRNVarValue(v.col, strVal)
		if !ok {
			return nil, false
		}
		out[i] = bound
	}
	return out, true
}

func parseRNVarValue(col *Column, raw string) (rnBoundValue, bool) {
	pgType := col.PGType()
	if isTextPGType(pgType) {
		return rnBoundValue{val: raw}, true
	}
	lower := strings.ToLower(pgType.String())
	switch lower {
	case "uuid":
		if !isValidUUID(raw) {
			return rnBoundValue{}, false
		}
		return rnBoundValue{val: raw, cast: TypeUUID}, true
	case "smallint":
		n, err := strconv.ParseInt(raw, 10, 16)
		if err != nil {
			return rnBoundValue{}, false
		}
		return rnBoundValue{val: n}, true
	case "integer":
		n, err := strconv.ParseInt(raw, 10, 32)
		if err != nil {
			return rnBoundValue{}, false
		}
		return rnBoundValue{val: n}, true
	case "bigint":
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return rnBoundValue{}, false
		}
		return rnBoundValue{val: n}, true
	default:
		if isNumericPGType(pgType) {
			if !isValidPGDecimal(raw) {
				return rnBoundValue{}, false
			}
			return rnBoundValue{val: raw, cast: TypeNumeric}, true
		}
		return rnBoundValue{val: raw, cast: pgType}, true
	}
}

func isValidUUID(s string) bool {
	if len(s) == 32 {
		for i := range 32 {
			if !isHexByte(s[i]) {
				return false
			}
		}
		return true
	}
	if len(s) != 36 {
		return false
	}
	for i := range 36 {
		switch i {
		case 8, 13, 18, 23:
			if s[i] != '-' {
				return false
			}
		default:
			if !isHexByte(s[i]) {
				return false
			}
		}
	}
	return true
}

func isHexByte(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

func writeRNBoundValue(b *sqlBuilder, bv rnBoundValue) {
	if !bv.cast.IsZero() {
		b.writeArgCast(bv.val, bv.cast)
		return
	}
	b.writeArg(bv.val)
}

func writeRNAllNotNull(b *sqlBuilder, rn *compiledResourceName) {
	if len(rn.vars) == 0 {
		b.writeSQL("TRUE")
		return
	}
	if len(rn.vars) == 1 {
		b.writeColumn(rn.vars[0].col)
		b.writeSQL(" IS NOT NULL")
		return
	}
	b.writeByte('(')
	for i, v := range rn.vars {
		if i > 0 {
			b.writeSQL(" AND ")
		}
		b.writeColumn(v.col)
		b.writeSQL(" IS NOT NULL")
	}
	b.writeByte(')')
}

func writeRNAnyNull(b *sqlBuilder, rn *compiledResourceName) {
	if len(rn.vars) == 0 {
		b.writeSQL("FALSE")
		return
	}
	if len(rn.vars) == 1 {
		b.writeColumn(rn.vars[0].col)
		b.writeSQL(" IS NULL")
		return
	}
	b.writeByte('(')
	for i, v := range rn.vars {
		if i > 0 {
			b.writeSQL(" OR ")
		}
		b.writeColumn(v.col)
		b.writeSQL(" IS NULL")
	}
	b.writeByte(')')
}

func (s *compileState) compileResourceNameCompare(b *sqlBuilder, e *filtering.CheckedCompare, rn *compiledResourceName) error {
	if e.RightCall() != nil {
		return s.unsupportedOpErr(e.Span(), e.Field().String(), e.Comparator().String())
	}
	if e.Value().IsNull() {
		if e.Comparator() == filtering.ComparatorNotEquals {
			writeRNAllNotNull(b, rn)
			return nil
		}
		writeRNAnyNull(b, rn)
		return nil
	}
	if e.HasWildcard() {
		return s.compileResourceNameWildcard(b, e.Span(), e.Field().String(), rn, e.Comparator(), e.Pattern(), e.Field().HasNonPrimitiveAncestor())
	}
	raw, ok := e.Value().AsString()
	if !ok {
		return s.unsupportedOpErr(e.Span(), e.Field().String(), e.Comparator().String())
	}
	vals, matched := rn.parseLiteral(raw)
	switch e.Comparator() {
	case filtering.ComparatorEquals:
		if !matched {
			b.writeSQL("FALSE")
			return nil
		}
		writeRNEquals(b, rn, vals)
		return nil
	case filtering.ComparatorNotEquals:
		nullSafe := !s.cfg.disableNullSafeNotEquals && !e.Field().HasNonPrimitiveAncestor()
		if !matched {
			if !rn.nullable || nullSafe {
				b.writeSQL("TRUE")
				return nil
			}
			writeRNAllNotNull(b, rn)
			return nil
		}
		writeRNNotEquals(b, rn, vals, nullSafe)
		return nil
	case filtering.ComparatorLessThan, filtering.ComparatorLessEquals, filtering.ComparatorGreaterThan, filtering.ComparatorGreaterEquals:
		if !matched || len(rn.vars) == 0 {
			return s.statusErr(
				e.Span(),
				ReasonInvalidValue,
				ErrInvalidValue,
				fmt.Sprintf("invalid resource name literal %q for ordering comparison", raw),
				map[string]string{"field": e.Field().String()},
			)
		}
		opSQL, _ := s.compareOpSQL(e.Comparator(), false, false)
		writeRNOrderCompare(b, rn, vals, opSQL)
		return nil
	default:
		return s.unsupportedOpErr(e.Span(), e.Field().String(), e.Comparator().String())
	}
}

func writeRNEquals(b *sqlBuilder, rn *compiledResourceName, vals []rnBoundValue) {
	if len(rn.vars) == 0 {
		b.writeSQL("TRUE")
		return
	}
	if len(rn.vars) == 1 {
		b.writeColumn(rn.vars[0].col)
		b.writeSQL(" = ")
		writeRNBoundValue(b, vals[0])
		return
	}
	b.writeByte('(')
	for i, v := range rn.vars {
		if i > 0 {
			b.writeSQL(" AND ")
		}
		b.writeColumn(v.col)
		b.writeSQL(" = ")
		writeRNBoundValue(b, vals[i])
	}
	b.writeByte(')')
}

func writeRNNotEquals(b *sqlBuilder, rn *compiledResourceName, vals []rnBoundValue, nullSafe bool) {
	if len(rn.vars) == 0 {
		b.writeSQL("FALSE")
		return
	}
	if len(rn.vars) == 1 {
		writeRNSingleNotEquals(b, rn.vars[0].col, vals[0], nullSafe)
		return
	}
	if rn.nullable && nullSafe {
		writeRNCompositeNotEquals(b, rn.vars, vals, true)
		return
	}
	if rn.nullable {
		writeRNNullableNonNullSafeNotEquals(b, rn.vars, vals)
		return
	}
	writeRNCompositeNotEquals(b, rn.vars, vals, false)
}

func writeRNSingleNotEquals(b *sqlBuilder, col *Column, val rnBoundValue, nullSafe bool) {
	b.writeColumn(col)
	if col.Nullable() && nullSafe {
		b.writeSQL(" IS DISTINCT FROM ")
	} else {
		b.writeSQL(" <> ")
	}
	writeRNBoundValue(b, val)
}

func writeRNCompositeNotEquals(b *sqlBuilder, vars []compiledRNVar, vals []rnBoundValue, distinctForNullable bool) {
	b.writeByte('(')
	for i, v := range vars {
		if i > 0 {
			b.writeSQL(" OR ")
		}
		writeRNSingleNotEquals(b, v.col, vals[i], distinctForNullable)
	}
	b.writeByte(')')
}

func writeRNNullableNonNullSafeNotEquals(b *sqlBuilder, vars []compiledRNVar, vals []rnBoundValue) {
	b.writeByte('(')
	for _, v := range vars {
		if v.col.Nullable() {
			b.writeColumn(v.col)
			b.writeSQL(" IS NOT NULL AND ")
		}
	}
	writeRNCompositeNotEquals(b, vars, vals, false)
	b.writeByte(')')
}

func writeRNOrderCompare(b *sqlBuilder, rn *compiledResourceName, vals []rnBoundValue, opSQL string) {
	if len(rn.vars) == 1 {
		b.writeColumn(rn.vars[0].col)
		b.writeSQL(opSQL)
		writeRNBoundValue(b, vals[0])
		return
	}
	b.writeByte('(')
	for i, v := range rn.vars {
		if i > 0 {
			b.writeSQL(", ")
		}
		b.writeColumn(v.col)
	}
	b.writeByte(')')
	b.writeSQL(opSQL)
	b.writeByte('(')
	for i, val := range vals {
		if i > 0 {
			b.writeSQL(", ")
		}
		writeRNBoundValue(b, val)
	}
	b.writeByte(')')
}

type rnPrefixKind uint8

const (
	rnPrefixImpossible rnPrefixKind = iota
	rnPrefixAll
	rnPrefixPredicates
	rnPrefixUnsupported
)

type rnPrefixMatch struct {
	kind       rnPrefixKind
	exactVals  []rnBoundValue
	likeVarIdx int
	likePrefix string
}

func (rn *compiledResourceName) matchPrefix(prefix string) rnPrefixMatch {
	if rn.pattern.HasComplexSegments() {
		return rnPrefixMatch{kind: rnPrefixUnsupported}
	}
	rel, status := rn.stripOptionalFullNamePrefix(prefix)
	switch status {
	case rnPrefixImpossible:
		return rnPrefixMatch{kind: rnPrefixImpossible}
	case rnPrefixAll:
		return rnPrefixMatch{kind: rnPrefixAll}
	case rnPrefixUnsupported:
		return rnPrefixMatch{kind: rnPrefixUnsupported}
	case rnPrefixPredicates:
	}

	rest, done, match := consumePrefixLiteral(rel, rn.literals[0], nil, rnPrefixAll)
	if done {
		return match
	}
	return rn.matchPrefixVars(rest)
}

func consumePrefixLiteral(input, lit string, exact []rnBoundValue, partialKind rnPrefixKind) (string, bool, rnPrefixMatch) {
	if len(input) <= len(lit) {
		if strings.HasPrefix(lit, input) {
			return "", true, rnPrefixMatch{kind: partialKind, exactVals: exact, likeVarIdx: -1}
		}
		return "", true, rnPrefixMatch{kind: rnPrefixImpossible}
	}
	if !strings.HasPrefix(input, lit) {
		return "", true, rnPrefixMatch{kind: rnPrefixImpossible}
	}
	return input[len(lit):], false, rnPrefixMatch{}
}

func (rn *compiledResourceName) matchPrefixVars(rest string) rnPrefixMatch {
	var exact []rnBoundValue
	for i, v := range rn.vars {
		litNext := rn.literals[i+1]
		slashIdx := strings.IndexByte(rest, '/')
		if litNext == "" || slashIdx < 0 {
			return matchTrailingPrefixSegment(v.col, i, rest, exact, litNext == "" && slashIdx >= 0)
		}
		segVal := rest[:slashIdx]
		if segVal == "" {
			return rnPrefixMatch{kind: rnPrefixImpossible}
		}
		bound, ok := parseRNVarValue(v.col, segVal)
		if !ok {
			return rnPrefixMatch{kind: rnPrefixImpossible}
		}
		exact = append(exact, bound)

		var done bool
		var match rnPrefixMatch
		rest, done, match = consumePrefixLiteral(rest[slashIdx:], litNext, exact, rnPrefixPredicates)
		if done {
			return match
		}
	}
	if rest != "" {
		return rnPrefixMatch{kind: rnPrefixImpossible}
	}
	return rnPrefixMatch{kind: rnPrefixPredicates, exactVals: exact, likeVarIdx: -1}
}

func matchTrailingPrefixSegment(col *Column, varIdx int, rest string, exact []rnBoundValue, hasExtraSlash bool) rnPrefixMatch {
	if rest == "" {
		return rnPrefixMatch{kind: rnPrefixPredicates, exactVals: exact, likeVarIdx: -1}
	}
	if hasExtraSlash {
		return rnPrefixMatch{kind: rnPrefixImpossible}
	}
	if !isTextPGType(col.PGType()) {
		return rnPrefixMatch{kind: rnPrefixUnsupported}
	}
	return rnPrefixMatch{kind: rnPrefixPredicates, exactVals: exact, likeVarIdx: varIdx, likePrefix: rest}
}

func (rn *compiledResourceName) stripOptionalFullNamePrefix(prefix string) (string, rnPrefixKind) {
	if !rn.parseOpts.AllowFullName && !rn.parseOpts.RequireFullName {
		return prefix, rnPrefixPredicates
	}
	if !strings.HasPrefix(prefix, "//") {
		if rn.parseOpts.RequireFullName {
			if strings.HasPrefix("//"+rn.parseOpts.Service+"/", prefix) {
				return "", rnPrefixAll
			}
			return "", rnPrefixImpossible
		}
		return prefix, rnPrefixPredicates
	}
	rest := prefix[2:]
	svc, rel, hasSlash := strings.Cut(rest, "/")
	if !hasSlash {
		if rn.parseOpts.Service != "" && !strings.HasPrefix(rn.parseOpts.Service, svc) {
			return "", rnPrefixImpossible
		}
		return "", rnPrefixAll
	}
	if svc == "" || (rn.parseOpts.Service != "" && svc != rn.parseOpts.Service) {
		return "", rnPrefixImpossible
	}
	return rel, rnPrefixPredicates
}

func (s *compileState) compileResourceNameWildcard(
	b *sqlBuilder,
	span filtering.Span,
	fieldPath string,
	rn *compiledResourceName,
	op filtering.Comparator,
	pat filtering.WildcardPattern,
	hasNonPrimAncestor bool,
) error {
	nullSafe := !s.cfg.disableNullSafeNotEquals && !hasNonPrimAncestor
	switch pat.Kind() {
	case filtering.WildcardAny:
		if op == filtering.ComparatorNotEquals {
			if rn.nullable && nullSafe {
				writeRNAnyNull(b, rn)
				return nil
			}
			b.writeSQL("FALSE")
			return nil
		}
		if rn.nullable {
			writeRNAllNotNull(b, rn)
			return nil
		}
		b.writeSQL("TRUE")
		return nil
	case filtering.WildcardPrefix:
		m := rn.matchPrefix(pat.Value())
		return s.writeRNPrefixMatch(b, span, fieldPath, rn, op, m, nullSafe)
	default:
		return s.unsupportedOpErr(span, fieldPath, op.String())
	}
}

func (s *compileState) writeRNPrefixMatch(
	b *sqlBuilder,
	span filtering.Span,
	fieldPath string,
	rn *compiledResourceName,
	op filtering.Comparator,
	m rnPrefixMatch,
	nullSafe bool,
) error {
	switch m.kind {
	case rnPrefixUnsupported:
		return s.unsupportedOpErr(span, fieldPath, op.String())
	case rnPrefixImpossible:
		if op == filtering.ComparatorNotEquals {
			if !rn.nullable || nullSafe {
				b.writeSQL("TRUE")
				return nil
			}
			writeRNAllNotNull(b, rn)
			return nil
		}
		b.writeSQL("FALSE")
		return nil
	case rnPrefixAll:
		if op == filtering.ComparatorNotEquals {
			if rn.nullable && nullSafe {
				writeRNAnyNull(b, rn)
				return nil
			}
			b.writeSQL("FALSE")
			return nil
		}
		if rn.nullable {
			writeRNAllNotNull(b, rn)
			return nil
		}
		b.writeSQL("TRUE")
		return nil
	case rnPrefixPredicates:
		if op == filtering.ComparatorNotEquals {
			if rn.nullable && nullSafe {
				b.writeByte('(')
				writeRNPrefixPositive(b, rn, m)
				b.writeSQL(") IS NOT TRUE")
				return nil
			}
			if rn.nullable {
				b.writeByte('(')
				writeRNAllNotNull(b, rn)
				b.writeSQL(" AND NOT (")
				writeRNPrefixPositive(b, rn, m)
				b.writeSQL("))")
				return nil
			}
			b.writeSQL("NOT (")
			writeRNPrefixPositive(b, rn, m)
			b.writeByte(')')
			return nil
		}
		writeRNPrefixPositive(b, rn, m)
		return nil
	default:
		return s.unsupportedOpErr(span, fieldPath, op.String())
	}
}

func writeRNPrefixPositive(b *sqlBuilder, rn *compiledResourceName, m rnPrefixMatch) {
	parts := len(m.exactVals)
	if m.likeVarIdx >= 0 {
		parts++
	}
	var nullCols []*Column
	startTail := len(m.exactVals)
	if m.likeVarIdx >= 0 {
		startTail = m.likeVarIdx + 1
	}
	for i := startTail; i < len(rn.vars); i++ {
		if rn.vars[i].col.Nullable() {
			nullCols = append(nullCols, rn.vars[i].col)
		}
	}
	parts += len(nullCols)
	if parts == 0 {
		b.writeSQL("TRUE")
		return
	}
	if parts > 1 {
		b.writeByte('(')
	}
	written := 0
	for i, val := range m.exactVals {
		if written > 0 {
			b.writeSQL(" AND ")
		}
		b.writeColumn(rn.vars[i].col)
		b.writeSQL(" = ")
		writeRNBoundValue(b, val)
		written++
	}
	if m.likeVarIdx >= 0 {
		if written > 0 {
			b.writeSQL(" AND ")
		}
		b.writeColumn(rn.vars[m.likeVarIdx].col)
		b.writeSQL(" LIKE ")
		b.writeArg(escapeLike(m.likePrefix) + "%")
		b.writeSQL(` ESCAPE '\'`)
		written++
	}
	for _, col := range nullCols {
		if written > 0 {
			b.writeSQL(" AND ")
		}
		b.writeColumn(col)
		b.writeSQL(" IS NOT NULL")
		written++
	}
	if parts > 1 {
		b.writeByte(')')
	}
}

func (s *compileState) compileResourceNameHas(b *sqlBuilder, e *filtering.CheckedHas, rn *compiledResourceName) error {
	if e.Kind() == filtering.HasPresence {
		writeRNAllNotNull(b, rn)
		return nil
	}
	if e.HasWildcard() {
		return s.compileResourceNameWildcard(b, e.Span(), e.Field().String(), rn, filtering.ComparatorEquals, e.Pattern(), e.Field().HasNonPrimitiveAncestor())
	}
	return s.unsupportedOpErr(e.Span(), e.Field().String(), ":")
}

func (s *compileState) tryCollapseResourceNameOr(b *sqlBuilder, terms []filtering.CheckedExpr) (bool, error) {
	targetRN, rawVals, ok := s.collectCollapsibleRNEquals(terms)
	if !ok {
		return false, nil
	}
	parsedRows, err := s.parseCollapsibleRNValues(targetRN, terms, rawVals)
	if err != nil {
		return false, err
	}
	writeRNInClause(b, targetRN, parsedRows)
	return true, nil
}

func (s *compileState) collectCollapsibleRNEquals(terms []filtering.CheckedExpr) (*compiledResourceName, []string, bool) {
	var targetRN *compiledResourceName
	rawVals := make([]string, 0, len(terms))
	for _, term := range terms {
		rn, raw, ok := s.extractCollapsibleRNEquals(term)
		if !ok {
			return nil, nil, false
		}
		if targetRN == nil {
			targetRN = rn
		} else if targetRN != rn {
			return nil, nil, false
		}
		rawVals = append(rawVals, raw)
	}
	return targetRN, rawVals, true
}

func (s *compileState) parseCollapsibleRNValues(
	rn *compiledResourceName,
	terms []filtering.CheckedExpr,
	rawVals []string,
) ([][]rnBoundValue, error) {
	var parsedRows [][]rnBoundValue
	for i, raw := range rawVals {
		if err := s.countPredicate(terms[i].Span()); err != nil {
			return nil, err
		}
		if err := s.validateStringValue(terms[i].Span(), rn.fieldPath, raw); err != nil {
			return nil, err
		}
		if bound, ok := rn.parseLiteral(raw); ok {
			parsedRows = append(parsedRows, bound)
		}
	}
	return parsedRows, nil
}

func writeRNInClause(b *sqlBuilder, rn *compiledResourceName, parsedRows [][]rnBoundValue) {
	if len(parsedRows) == 0 {
		b.writeSQL("FALSE")
		return
	}
	if len(rn.vars) == 0 {
		b.writeSQL("TRUE")
		return
	}
	if len(parsedRows) == 1 {
		writeRNEquals(b, rn, parsedRows[0])
		return
	}
	if len(rn.vars) == 1 {
		b.writeColumn(rn.vars[0].col)
		b.writeSQL(" IN (")
		for i, row := range parsedRows {
			if i > 0 {
				b.writeSQL(", ")
			}
			writeRNBoundValue(b, row[0])
		}
		b.writeByte(')')
		return
	}
	writeRNTupleInClause(b, rn, parsedRows)
}

func writeRNTupleInClause(b *sqlBuilder, rn *compiledResourceName, parsedRows [][]rnBoundValue) {
	b.writeByte('(')
	for i, v := range rn.vars {
		if i > 0 {
			b.writeSQL(", ")
		}
		b.writeColumn(v.col)
	}
	b.writeSQL(") IN (")
	for i, row := range parsedRows {
		if i > 0 {
			b.writeSQL(", ")
		}
		b.writeByte('(')
		for j, val := range row {
			if j > 0 {
				b.writeSQL(", ")
			}
			writeRNBoundValue(b, val)
		}
		b.writeByte(')')
	}
	b.writeByte(')')
}

func (s *compileState) extractCollapsibleRNEquals(term filtering.CheckedExpr) (*compiledResourceName, string, bool) {
	cmp, ok := term.(*filtering.CheckedCompare)
	if !ok || cmp.LeftCall() != nil || cmp.RightCall() != nil {
		return nil, "", false
	}
	if cmp.Comparator() != filtering.ComparatorEquals || cmp.Value().IsNull() || cmp.HasWildcard() {
		return nil, "", false
	}
	rn, ok := s.probeResourceName(cmp.Field())
	if !ok {
		return nil, "", false
	}
	raw, ok := cmp.Value().AsString()
	if !ok {
		return nil, "", false
	}
	return rn, raw, true
}

func (s *compileState) probeResourceName(fp filtering.FieldPath) (*compiledResourceName, bool) {
	n := fp.Len()
	if n == 0 {
		return nil, false
	}
	for i := range n {
		if fp.Step(i).Kind() != filtering.StepField {
			return nil, false
		}
	}
	path := joinFieldPrefix(fp, n)
	rn, ok := s.table.lookupResourceName(path)
	if !ok || !rn.filterable {
		return nil, false
	}
	if _, hasCustom := s.cfg.colCompilers[path]; hasCustom {
		return nil, false
	}
	return rn, true
}

func (rn *compiledResourceName) isNullableCompare(e *filtering.CheckedCompare, disableNullSafeNotEquals bool) bool {
	if e.Value().IsNull() {
		return false
	}
	if e.HasWildcard() && e.Pattern().Kind() == filtering.WildcardAny {
		return false
	}
	if e.Comparator() == filtering.ComparatorNotEquals {
		if e.Field().HasNonPrimitiveAncestor() {
			return rn.nullable
		}
		if !disableNullSafeNotEquals {
			return false
		}
	}
	return rn.nullable
}
