package postgres

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// Clause holds a PostgreSQL SQL fragment and its positional bind arguments.
type Clause struct {
	SQL  string
	Args []any
}

// IsEmpty reports whether c has empty SQL and no arguments.
func (c Clause) IsEmpty() bool {
	return c.SQL == "" && len(c.Args) == 0
}

// Clone returns a copy of c with a freshly allocated Args slice.
func (c Clause) Clone() Clause {
	return Clause{
		SQL:  c.SQL,
		Args: slices.Clone(c.Args),
	}
}

// Rebind shifts placeholders starting at $1 to start at targetOffset.
// Returns [ErrInvalidClause] or [ErrParamOverflow] when c is malformed or
// targetOffset is less than 1.
func (c Clause) Rebind(targetOffset int) (Clause, error) {
	return c.RebindFrom(1, targetOffset)
}

// RebindFrom shifts placeholders starting at sourceOffset to start at targetOffset.
// It lexes PostgreSQL single-quoted strings, escape strings, double-quoted
// identifiers, dollar-quoted strings, line comments, and nested block comments
// so literal $N tokens are never rewritten.
// Returns [ErrInvalidClause] when offsets are below 1, SQL is malformed, or a
// placeholder is out of range, and [ErrParamOverflow] on integer overflow.
func (c Clause) RebindFrom(sourceOffset, targetOffset int) (Clause, error) {
	if sourceOffset < 1 {
		return Clause{}, fmt.Errorf("%w: source parameter offset must be at least 1", ErrInvalidClause)
	}
	if targetOffset < 1 {
		return Clause{}, fmt.Errorf("%w: target parameter offset must be at least 1", ErrInvalidClause)
	}
	if c.IsEmpty() {
		return Clause{}, nil
	}
	if c.SQL == "" {
		return Clause{}, fmt.Errorf("%w: empty SQL with %d arguments", ErrInvalidClause, len(c.Args))
	}
	if err := checkRebindBounds(sourceOffset, targetOffset, len(c.Args)); err != nil {
		return Clause{}, err
	}
	if sourceOffset == targetOffset || len(c.Args) == 0 {
		if err := rebindSQL(nil, c.SQL, sourceOffset, targetOffset, len(c.Args)); err != nil {
			return Clause{}, err
		}
		return Clause{
			SQL:  c.SQL,
			Args: slices.Clone(c.Args),
		}, nil
	}
	var out strings.Builder
	out.Grow(len(c.SQL))
	if err := rebindSQL(&out, c.SQL, sourceOffset, targetOffset, len(c.Args)); err != nil {
		return Clause{}, err
	}
	return Clause{
		SQL:  out.String(),
		Args: slices.Clone(c.Args),
	}, nil
}

// QuestionSQL rewrites sequential 1-based placeholders ($1, $2, ..., $N) to
// question marks ("?") without reordering or duplicating c.Args.
// Returns [ErrInvalidClause] if placeholders are repeated, skipped, out of
// order, or do not match len(c.Args).
func (c Clause) QuestionSQL() (string, error) {
	if c.IsEmpty() {
		return "", nil
	}
	if c.SQL == "" {
		return "", fmt.Errorf("%w: empty SQL with %d arguments", ErrInvalidClause, len(c.Args))
	}
	if len(c.Args) == 0 {
		if err := rebindSQL(nil, c.SQL, 1, 1, 0); err != nil {
			return "", err
		}
		return c.SQL, nil
	}
	var out strings.Builder
	out.Grow(len(c.SQL))
	st := questionState{
		dst:          &out,
		sql:          c.SQL,
		sourceOffset: 1,
		maxSource:    len(c.Args),
		argCount:     len(c.Args),
		strictSeq:    true,
		nextExpected: 1,
	}
	if err := st.run(); err != nil {
		return "", err
	}
	if st.nextExpected-1 != len(c.Args) {
		return "", fmt.Errorf("%w: SQL references %d placeholders for %d arguments", ErrInvalidClause, st.nextExpected-1, len(c.Args))
	}
	return out.String(), nil
}

// Question rewrites 1-based PostgreSQL placeholders ($N) to question marks
// ("?") and returns the expanded argument slice matching placeholder order.
// Returns [ErrInvalidClause] when c is malformed.
func (c Clause) Question() (string, []any, error) {
	return c.QuestionFrom(1)
}

// QuestionFrom rewrites placeholders numbered from sourceOffset to question
// marks ("?") and returns the expanded argument slice matching placeholder
// order. Unlike [Clause.QuestionSQL], repeated or reordered placeholders are
// supported by duplicating or reordering values from c.Args.
// Returns [ErrInvalidClause] when sourceOffset is below 1 or SQL is malformed.
func (c Clause) QuestionFrom(sourceOffset int) (string, []any, error) {
	if sourceOffset < 1 {
		return "", nil, fmt.Errorf("%w: source parameter offset must be at least 1", ErrInvalidClause)
	}
	if c.IsEmpty() {
		return "", nil, nil
	}
	if c.SQL == "" {
		return "", nil, fmt.Errorf("%w: empty SQL with %d arguments", ErrInvalidClause, len(c.Args))
	}
	if err := checkRebindBounds(sourceOffset, 1, len(c.Args)); err != nil {
		return "", nil, err
	}
	if len(c.Args) == 0 {
		if err := rebindSQL(nil, c.SQL, sourceOffset, 1, 0); err != nil {
			return "", nil, err
		}
		return c.SQL, nil, nil
	}
	var out strings.Builder
	out.Grow(len(c.SQL))
	st := questionState{
		dst:          &out,
		sql:          c.SQL,
		sourceOffset: sourceOffset,
		maxSource:    sourceOffset + len(c.Args) - 1,
		argCount:     len(c.Args),
		srcArgs:      c.Args,
		outArgs:      make([]any, 0, len(c.Args)),
	}
	if err := st.run(); err != nil {
		return "", nil, err
	}
	if len(st.outArgs) == 0 {
		return out.String(), nil, nil
	}
	return out.String(), st.outArgs, nil
}

type sqlBuilder struct {
	sql         strings.Builder
	args        []any
	paramOffset int
	err         error
}

func newSQLBuilder(offset int) (*sqlBuilder, error) {
	if offset < 0 {
		return nil, fmt.Errorf("%w: parameter offset must not be negative", ErrInvalidOption)
	}
	if offset == 0 {
		offset = 1
	}
	return &sqlBuilder{paramOffset: offset}, nil
}

func (b *sqlBuilder) effectiveOffset() int {
	if b.paramOffset <= 0 {
		return 1
	}
	return b.paramOffset
}

func (b *sqlBuilder) nextParam() int {
	off := b.effectiveOffset()
	if len(b.args) > math.MaxInt-off {
		return 0
	}
	return off + len(b.args)
}

func (b *sqlBuilder) writeSQL(s string) {
	if b.err != nil {
		return
	}
	b.sql.WriteString(s)
}

func (b *sqlBuilder) writeByte(c byte) {
	if b.err != nil {
		return
	}
	_ = b.sql.WriteByte(c)
}

func (b *sqlBuilder) writeIdent(id Ident) {
	if b.err != nil {
		return
	}
	if id.IsZero() {
		b.err = fmt.Errorf("%w: empty identifier", ErrInvalidIdent)
		return
	}
	b.sql.WriteString(id.quoted)
}

func (b *sqlBuilder) writeTable(ref TableRef) {
	if b.err != nil {
		return
	}
	if ref.IsZero() {
		b.err = fmt.Errorf("%w: empty table reference", ErrInvalidIdent)
		return
	}
	b.sql.WriteString(ref.FromSQL())
}

func (b *sqlBuilder) writeQualified(qualifier, ident Ident) {
	if b.err != nil {
		return
	}
	if qualifier.IsZero() || ident.IsZero() {
		b.err = fmt.Errorf("%w: qualifier and identifier must be non-empty", ErrInvalidIdent)
		return
	}
	b.sql.WriteString(qualifier.quoted)
	_ = b.sql.WriteByte('.')
	b.sql.WriteString(ident.quoted)
}

func (b *sqlBuilder) writeColumn(col *Column) {
	if b.err != nil {
		return
	}
	if col == nil {
		b.err = fmt.Errorf("%w: nil column", ErrInvalidColumn)
		return
	}
	b.sql.WriteString(col.SQL())
}

func (b *sqlBuilder) writeQualifiedColumn(col *Column) {
	if b.err != nil {
		return
	}
	if col == nil {
		b.err = fmt.Errorf("%w: nil column", ErrInvalidColumn)
		return
	}
	b.sql.WriteString(col.QualifiedSQL())
}

func (b *sqlBuilder) writeBareColumn(col *Column) {
	if b.err != nil {
		return
	}
	if col == nil {
		b.err = fmt.Errorf("%w: nil column", ErrInvalidColumn)
		return
	}
	bare := col.BareSQL()
	if bare == "" {
		b.err = fmt.Errorf("%w: column %q has no bare column name", ErrInvalidColumn, col.FieldPath())
		return
	}
	b.sql.WriteString(bare)
}

func (b *sqlBuilder) writeArg(v any) {
	if b.err != nil {
		return
	}
	off := b.effectiveOffset()
	if len(b.args) > math.MaxInt-off {
		b.err = fmt.Errorf("%w: parameter index exceeds maximum", ErrParamOverflow)
		return
	}
	idx := off + len(b.args)
	b.args = append(b.args, v)
	writeParamIndex(&b.sql, idx)
}

func (b *sqlBuilder) writeArgCast(v any, pgType PGType) {
	if b.err != nil {
		return
	}
	if pgType.IsZero() {
		b.err = fmt.Errorf("%w: empty PostgreSQL type", ErrInvalidType)
		return
	}
	b.writeArg(v)
	if b.err != nil {
		return
	}
	b.sql.WriteString("::")
	b.sql.WriteString(pgType.raw)
}

func (b *sqlBuilder) appendClause(c Clause) {
	b.appendClauseFromOffset(c, 1)
}

func (b *sqlBuilder) appendClauseFromOffset(c Clause, sourceOffset int) {
	if b.err != nil {
		return
	}
	if sourceOffset < 1 {
		b.err = fmt.Errorf("%w: source parameter offset must be at least 1", ErrInvalidClause)
		return
	}
	if c.IsEmpty() {
		return
	}
	if c.SQL == "" {
		b.err = fmt.Errorf("%w: empty SQL with %d arguments", ErrInvalidClause, len(c.Args))
		return
	}
	off := b.effectiveOffset()
	targetOffset := off
	if len(c.Args) > 0 {
		if len(b.args) > math.MaxInt-off {
			b.err = fmt.Errorf("%w: parameter index exceeds maximum", ErrParamOverflow)
			return
		}
		targetOffset = off + len(b.args)
		if err := checkRebindBounds(sourceOffset, targetOffset, len(c.Args)); err != nil {
			b.err = err
			return
		}
	}
	if err := rebindSQL(&b.sql, c.SQL, sourceOffset, targetOffset, len(c.Args)); err != nil {
		b.err = err
		return
	}
	b.args = append(b.args, c.Args...)
}

func (b *sqlBuilder) build() (Clause, error) {
	if b.err != nil {
		return Clause{}, b.err
	}
	if b.sql.Len() == 0 && len(b.args) == 0 {
		return Clause{}, nil
	}
	if b.sql.Len() == 0 {
		return Clause{}, fmt.Errorf("%w: empty SQL with %d arguments", ErrInvalidClause, len(b.args))
	}
	var args []any
	if len(b.args) > 0 {
		args = slices.Clone(b.args)
	}
	return Clause{
		SQL:  b.sql.String(),
		Args: args,
	}, nil
}

func checkRebindBounds(sourceOffset, targetOffset, argCount int) error {
	if argCount == 0 {
		return nil
	}
	if argCount-1 > math.MaxInt-sourceOffset {
		return fmt.Errorf("%w: source parameter range overflows", ErrParamOverflow)
	}
	if argCount-1 > math.MaxInt-targetOffset {
		return fmt.Errorf("%w: target parameter range overflows", ErrParamOverflow)
	}
	return nil
}

func writeParamIndex(dst *strings.Builder, idx int) {
	var buf [24]byte
	buf[0] = '$'
	b := strconv.AppendInt(buf[:1], int64(idx), 10)
	_, _ = dst.Write(b)
}

type rebindState struct {
	dst          *strings.Builder
	sql          string
	sourceOffset int
	targetOffset int
	maxSource    int
	argCount     int
	lastFlush    int
}

func rebindSQL(dst *strings.Builder, sql string, sourceOffset, targetOffset, argCount int) error {
	maxSource := 0
	if argCount > 0 {
		maxSource = sourceOffset + argCount - 1
	}
	st := rebindState{
		dst:          dst,
		sql:          sql,
		sourceOffset: sourceOffset,
		targetOffset: targetOffset,
		maxSource:    maxSource,
		argCount:     argCount,
	}
	for i := 0; i < len(sql); {
		next, err := st.step(i)
		if err != nil {
			return err
		}
		i = next
	}
	if dst != nil && st.lastFlush < len(sql) {
		dst.WriteString(sql[st.lastFlush:])
	}
	return nil
}

func (st *rebindState) step(i int) (int, error) {
	sql := st.sql
	c := sql[i]
	if next, handled, err := skipSQLNonDollar(sql, i); handled {
		return next, err
	}
	if c == '$' {
		return st.handleDollar(i)
	}
	return i + 1, nil
}

func (st *rebindState) handleDollar(i int) (int, error) {
	sql := st.sql
	if i+1 >= len(sql) {
		return i + 1, nil
	}
	next := sql[i+1]
	if next >= '0' && next <= '9' {
		return st.rebindPlaceholder(i)
	}
	if tagEnd, ok := matchDollarQuoteTag(sql, i); ok {
		return skipDollarQuoted(sql, i, tagEnd)
	}
	return i + 1, nil
}

func (st *rebindState) rebindPlaceholder(i int) (int, error) {
	sql := st.sql
	end, paramNum, digits, err := parsePlaceholder(sql, i, st.sourceOffset, st.maxSource, st.argCount)
	if err != nil {
		return 0, err
	}
	_ = digits
	if st.dst != nil {
		if st.lastFlush < i {
			st.dst.WriteString(sql[st.lastFlush:i])
		}
		writeParamIndex(st.dst, st.targetOffset+(paramNum-st.sourceOffset))
		st.lastFlush = end
	}
	return end, nil
}

type questionState struct {
	dst          *strings.Builder
	sql          string
	sourceOffset int
	maxSource    int
	argCount     int
	strictSeq    bool
	nextExpected int
	srcArgs      []any
	outArgs      []any
	lastFlush    int
}

func (st *questionState) run() error {
	for i := 0; i < len(st.sql); {
		next, err := st.step(i)
		if err != nil {
			return err
		}
		i = next
	}
	if st.lastFlush < len(st.sql) {
		st.dst.WriteString(st.sql[st.lastFlush:])
	}
	return nil
}

func (st *questionState) step(i int) (int, error) {
	sql := st.sql
	if next, handled, err := skipSQLNonDollar(sql, i); handled {
		return next, err
	}
	if sql[i] == '$' {
		return st.handleDollar(i)
	}
	return i + 1, nil
}

func (st *questionState) handleDollar(i int) (int, error) {
	sql := st.sql
	if i+1 >= len(sql) {
		return i + 1, nil
	}
	next := sql[i+1]
	if next >= '0' && next <= '9' {
		return st.rewritePlaceholder(i)
	}
	if tagEnd, ok := matchDollarQuoteTag(sql, i); ok {
		return skipDollarQuoted(sql, i, tagEnd)
	}
	return i + 1, nil
}

func (st *questionState) rewritePlaceholder(i int) (int, error) {
	sql := st.sql
	end, paramNum, digits, err := parsePlaceholder(sql, i, st.sourceOffset, st.maxSource, st.argCount)
	if err != nil {
		return 0, err
	}
	if st.strictSeq {
		if paramNum != st.nextExpected {
			return 0, fmt.Errorf("%w: placeholder $%s is not in 1-to-1 sequential order (expected $%d)", ErrInvalidClause, digits, st.nextExpected)
		}
		st.nextExpected++
	} else {
		st.outArgs = append(st.outArgs, st.srcArgs[paramNum-st.sourceOffset])
	}
	if st.lastFlush < i {
		st.dst.WriteString(sql[st.lastFlush:i])
	}
	_ = st.dst.WriteByte('?')
	st.lastFlush = end
	return end, nil
}

func parsePlaceholder(sql string, i, sourceOffset, maxSource, argCount int) (int, int, string, error) {
	end := i + 1
	for end < len(sql) && sql[end] >= '0' && sql[end] <= '9' {
		end++
	}
	digits := sql[i+1 : end]
	if digits[0] == '0' {
		return 0, 0, "", fmt.Errorf("%w: invalid placeholder $%s", ErrInvalidClause, digits)
	}
	paramNum, err := strconv.Atoi(digits)
	if err != nil || argCount == 0 || paramNum < sourceOffset || paramNum > maxSource {
		return 0, 0, "", fmt.Errorf("%w: placeholder $%s out of range", ErrInvalidClause, digits)
	}
	return end, paramNum, digits, nil
}

func skipSQLNonDollar(sql string, i int) (int, bool, error) {
	n := len(sql)
	c := sql[i]
	switch {
	case c == '\'':
		next, err := skipSingleQuoted(sql, i)
		return next, true, err
	case c == '"':
		next, err := skipDoubleQuoted(sql, i)
		return next, true, err
	case c == '-' && i+1 < n && sql[i+1] == '-':
		return skipLineComment(sql, i), true, nil
	case c == '/' && i+1 < n && sql[i+1] == '*':
		next, err := skipBlockComment(sql, i)
		return next, true, err
	case (c == 'e' || c == 'E') && i+1 < n && sql[i+1] == '\'':
		next, err := skipEscapeQuoted(sql, i+1)
		return next, true, err
	case isSQLIdentStart(c):
		return skipSQLIdent(sql, i), true, nil
	default:
		return 0, false, nil
	}
}

func skipSingleQuoted(sql string, start int) (int, error) {
	n := len(sql)
	for i := start + 1; i < n; i++ {
		if sql[i] == '\'' {
			if i+1 < n && sql[i+1] == '\'' {
				i++
				continue
			}
			return i + 1, nil
		}
	}
	return 0, fmt.Errorf("%w: unterminated single-quoted string", ErrInvalidClause)
}

func skipEscapeQuoted(sql string, quoteIdx int) (int, error) {
	n := len(sql)
	for i := quoteIdx + 1; i < n; i++ {
		switch sql[i] {
		case '\\':
			if i+1 >= n {
				return 0, fmt.Errorf("%w: unterminated escape string", ErrInvalidClause)
			}
			i++
		case '\'':
			if i+1 < n && sql[i+1] == '\'' {
				i++
				continue
			}
			return i + 1, nil
		}
	}
	return 0, fmt.Errorf("%w: unterminated escape string", ErrInvalidClause)
}

func skipDoubleQuoted(sql string, start int) (int, error) {
	n := len(sql)
	for i := start + 1; i < n; i++ {
		if sql[i] == '"' {
			if i+1 < n && sql[i+1] == '"' {
				i++
				continue
			}
			return i + 1, nil
		}
	}
	return 0, fmt.Errorf("%w: unterminated quoted identifier", ErrInvalidClause)
}

func skipLineComment(sql string, start int) int {
	idx := strings.IndexAny(sql[start+2:], "\n\r")
	if idx < 0 {
		return len(sql)
	}
	return start + 2 + idx + 1
}

func skipBlockComment(sql string, start int) (int, error) {
	n := len(sql)
	depth := 1
	for i := start + 2; i < n; {
		if i+1 < n && sql[i] == '/' && sql[i+1] == '*' {
			depth++
			i += 2
			continue
		}
		if i+1 < n && sql[i] == '*' && sql[i+1] == '/' {
			depth--
			i += 2
			if depth == 0 {
				return i, nil
			}
			continue
		}
		i++
	}
	return 0, fmt.Errorf("%w: unterminated block comment", ErrInvalidClause)
}

func matchDollarQuoteTag(sql string, start int) (int, bool) {
	n := len(sql)
	if start+1 >= n {
		return 0, false
	}
	if sql[start+1] == '$' {
		return start + 2, true
	}
	if !isDollarTagStart(sql[start+1]) {
		return 0, false
	}
	for i := start + 2; i < n; i++ {
		if sql[i] == '$' {
			return i + 1, true
		}
		if !isDollarTagCont(sql[i]) {
			return 0, false
		}
	}
	return 0, false
}

func skipDollarQuoted(sql string, tagStart, tagEnd int) (int, error) {
	tag := sql[tagStart:tagEnd]
	idx := strings.Index(sql[tagEnd:], tag)
	if idx < 0 {
		return 0, fmt.Errorf("%w: unterminated dollar-quoted string", ErrInvalidClause)
	}
	return tagEnd + idx + len(tag), nil
}

func isSQLIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_' || b >= 0x80
}

func isSQLIdentCont(b byte) bool {
	return isSQLIdentStart(b) || (b >= '0' && b <= '9') || b == '$'
}

func skipSQLIdent(sql string, start int) int {
	i := start + 1
	for i < len(sql) && isSQLIdentCont(sql[i]) {
		i++
	}
	return i
}

func isDollarTagStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_' || b >= 0x80
}

func isDollarTagCont(b byte) bool {
	return isDollarTagStart(b) || (b >= '0' && b <= '9')
}
