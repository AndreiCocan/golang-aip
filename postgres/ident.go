package postgres

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Limits for PostgreSQL identifiers and type names.
const (
	// MaxIdentBytes is the maximum length of a PostgreSQL identifier in bytes.
	MaxIdentBytes = 63
	// MaxPGTypeBytes is the maximum length of a validated PostgreSQL type name in bytes.
	MaxPGTypeBytes = 128
)

// Ident is a validated, pre-quoted PostgreSQL identifier.
// The zero value represents an absent identifier.
type Ident struct {
	raw    string
	quoted string
}

// ParseIdent validates name as a PostgreSQL identifier and returns its quoted form.
// Returns [ErrInvalidIdent] when name is empty, exceeds [MaxIdentBytes], contains
// control characters, or is not valid UTF-8.
func ParseIdent(name string) (Ident, error) {
	if err := validateIdent(name); err != nil {
		return Ident{}, err
	}
	return Ident{
		raw:    name,
		quoted: quoteIdentUnchecked(name),
	}, nil
}

// MustParseIdent calls [ParseIdent] and panics on error.
func MustParseIdent(name string) Ident {
	id, err := ParseIdent(name)
	if err != nil {
		panic(err)
	}
	return id
}

// QuoteIdent validates name and returns its double-quoted PostgreSQL identifier string.
// Returns [ErrInvalidIdent] when name is invalid.
func QuoteIdent(name string) (string, error) {
	if err := validateIdent(name); err != nil {
		return "", err
	}
	return quoteIdentUnchecked(name), nil
}

// QuoteTable validates and quotes table with an optional pgSchema qualifier.
// Returns [ErrInvalidIdent] when either identifier is invalid.
func QuoteTable(pgSchema, table string) (string, error) {
	t, err := QuoteIdent(table)
	if err != nil {
		return "", fmt.Errorf("table name: %w", err)
	}
	if pgSchema == "" {
		return t, nil
	}
	s, err := QuoteIdent(pgSchema)
	if err != nil {
		return "", fmt.Errorf("schema name: %w", err)
	}
	return s + "." + t, nil
}

// IsZero reports whether id is the zero value.
func (id Ident) IsZero() bool {
	return id.raw == ""
}

// Raw returns the unquoted identifier text.
func (id Ident) Raw() string {
	return id.raw
}

// Quoted returns the double-quoted PostgreSQL identifier text.
func (id Ident) Quoted() string {
	return id.quoted
}

// String returns the quoted identifier text.
func (id Ident) String() string {
	return id.quoted
}

func validateIdent(name string) error {
	if name == "" {
		return fmt.Errorf("%w: identifier must not be empty", ErrInvalidIdent)
	}
	if len(name) > MaxIdentBytes {
		return fmt.Errorf("%w: identifier length %d exceeds maximum of %d bytes", ErrInvalidIdent, len(name), MaxIdentBytes)
	}
	hasNonASCII := false
	for i := range len(name) {
		b := name[i]
		if b < 0x20 || b == 0x7f {
			return fmt.Errorf("%w: identifier must not contain control characters", ErrInvalidIdent)
		}
		if b >= utf8.RuneSelf {
			hasNonASCII = true
		}
	}
	if !hasNonASCII {
		return nil
	}
	if !utf8.ValidString(name) {
		return fmt.Errorf("%w: identifier must be valid UTF-8", ErrInvalidIdent)
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return fmt.Errorf("%w: identifier must not contain control characters", ErrInvalidIdent)
		}
	}
	return nil
}

func quoteIdentUnchecked(name string) string {
	idx := strings.IndexByte(name, '"')
	if idx < 0 {
		return `"` + name + `"`
	}
	var b strings.Builder
	b.Grow(len(name) + 3)
	b.WriteByte('"')
	start := 0
	for {
		b.WriteString(name[start : idx+1])
		b.WriteByte('"')
		start = idx + 1
		next := strings.IndexByte(name[start:], '"')
		if next < 0 {
			b.WriteString(name[start:])
			break
		}
		idx = start + next
	}
	b.WriteByte('"')
	return b.String()
}

// TableRef is a validated PostgreSQL table reference with an optional schema
// and table alias.
type TableRef struct {
	pgSchema Ident
	name     Ident
	alias    Ident
	sql      string
	fromSQL  string
}

// NewTableRef validates pgSchema, table, and alias and returns a [TableRef].
// pgSchema and alias may be empty; table must be non-empty.
// Returns [ErrInvalidIdent] when any provided identifier is invalid.
func NewTableRef(pgSchema, table, alias string) (TableRef, error) {
	t, err := ParseIdent(table)
	if err != nil {
		return TableRef{}, fmt.Errorf("table name: %w", err)
	}
	var s Ident
	if pgSchema != "" {
		s, err = ParseIdent(pgSchema)
		if err != nil {
			return TableRef{}, fmt.Errorf("schema name: %w", err)
		}
	}
	var a Ident
	if alias != "" {
		a, err = ParseIdent(alias)
		if err != nil {
			return TableRef{}, fmt.Errorf("table alias: %w", err)
		}
	}
	sqlStr := t.quoted
	if !s.IsZero() {
		sqlStr = s.quoted + "." + t.quoted
	}
	fromSQL := sqlStr
	if !a.IsZero() {
		fromSQL = sqlStr + " AS " + a.quoted
	}
	return TableRef{
		pgSchema: s,
		name:     t,
		alias:    a,
		sql:      sqlStr,
		fromSQL:  fromSQL,
	}, nil
}

// MustNewTableRef calls [NewTableRef] and panics on error.
func MustNewTableRef(pgSchema, table, alias string) TableRef {
	ref, err := NewTableRef(pgSchema, table, alias)
	if err != nil {
		panic(err)
	}
	return ref
}

// IsZero reports whether t has no table name.
func (t TableRef) IsZero() bool {
	return t.name.IsZero()
}

// PGSchema returns the optional PostgreSQL schema identifier.
func (t TableRef) PGSchema() Ident {
	return t.pgSchema
}

// Name returns the table name identifier.
func (t TableRef) Name() Ident {
	return t.name
}

// Alias returns the optional table alias identifier.
func (t TableRef) Alias() Ident {
	return t.alias
}

// Qualifier returns the alias identifier when set, or the table name identifier.
func (t TableRef) Qualifier() Ident {
	if !t.alias.IsZero() {
		return t.alias
	}
	return t.name
}

// SQL returns the quoted table name with its optional schema prefix.
func (t TableRef) SQL() string {
	return t.sql
}

// FromSQL returns the table reference formatted for a FROM clause, including
// the AS alias clause when an alias is set.
func (t TableRef) FromSQL() string {
	return t.fromSQL
}

// String returns [TableRef.FromSQL].
func (t TableRef) String() string {
	return t.fromSQL
}

// PGType is a validated PostgreSQL type name used in casts and UNNEST expressions.
type PGType struct {
	raw string
}

// Built-in PostgreSQL type constants.
var (
	TypeText        = PGType{raw: "text"}
	TypeVarchar     = PGType{raw: "varchar"}
	TypeBool        = PGType{raw: "boolean"}
	TypeSmallInt    = PGType{raw: "smallint"}
	TypeInt         = PGType{raw: "integer"}
	TypeBigInt      = PGType{raw: "bigint"}
	TypeReal        = PGType{raw: "real"}
	TypeDouble      = PGType{raw: "double precision"}
	TypeNumeric     = PGType{raw: "numeric"}
	TypeBytea       = PGType{raw: "bytea"}
	TypeUUID        = PGType{raw: "uuid"}
	TypeDate        = PGType{raw: "date"}
	TypeTime        = PGType{raw: "time"}
	TypeTimestamp   = PGType{raw: "timestamp"}
	TypeTimestamptz = PGType{raw: "timestamptz"}
	TypeInterval    = PGType{raw: "interval"}
	TypeJSON        = PGType{raw: "json"}
	TypeJSONB       = PGType{raw: "jsonb"}
	TypeTSVector    = PGType{raw: "tsvector"}
	TypeInet        = PGType{raw: "inet"}
	TypeCIDR        = PGType{raw: "cidr"}
)

// ParsePGType validates raw as a PostgreSQL type expression (including optional
// schema prefix, precision/scale modifier, and single-dimension array suffix).
// Returns [ErrInvalidType] when raw is empty, exceeds [MaxPGTypeBytes], contains
// non-ASCII characters, or does not match a valid PostgreSQL type grammar.
func ParsePGType(raw string) (PGType, error) {
	if raw == "" {
		return PGType{}, fmt.Errorf("%w: type name must not be empty", ErrInvalidType)
	}
	if len(raw) > MaxPGTypeBytes {
		return PGType{}, fmt.Errorf("%w: type name length %d exceeds maximum of %d bytes", ErrInvalidType, len(raw), MaxPGTypeBytes)
	}
	for i := range len(raw) {
		b := raw[i]
		if b < 0x20 || b >= 0x7f {
			return PGType{}, fmt.Errorf("%w: type name must be printable ASCII", ErrInvalidType)
		}
	}
	base := strings.TrimSuffix(raw, "[]")
	if base == "" {
		return PGType{}, fmt.Errorf("%w: missing base type before array suffix", ErrInvalidType)
	}
	if !isValidPGTypeBase(base) {
		return PGType{}, fmt.Errorf("%w: %q", ErrInvalidType, raw)
	}
	return PGType{raw: raw}, nil
}

// MustParsePGType calls [ParsePGType] and panics on error.
func MustParsePGType(raw string) PGType {
	t, err := ParsePGType(raw)
	if err != nil {
		panic(err)
	}
	return t
}

// IsZero reports whether t is the zero value.
func (t PGType) IsZero() bool {
	return t.raw == ""
}

// IsArray reports whether t ends with the single-dimension array suffix "[]".
func (t PGType) IsArray() bool {
	return strings.HasSuffix(t.raw, "[]")
}

// ArrayType returns the array form of t. If t is zero or already an array type,
// it returns t unchanged.
func (t PGType) ArrayType() PGType {
	if t.raw == "" || t.IsArray() {
		return t
	}
	return PGType{raw: t.raw + "[]"}
}

// ElementType returns the base element type of an array type and true, or the
// zero value and false if t is not an array type.
func (t PGType) ElementType() (PGType, bool) {
	if !t.IsArray() {
		return PGType{}, false
	}
	return PGType{raw: strings.TrimSuffix(t.raw, "[]")}, true
}

// String returns the validated PostgreSQL type string.
func (t PGType) String() string {
	return t.raw
}

func isValidPGTypeBase(base string) bool {
	if isValidMultiWordPGType(base) {
		return true
	}
	name := base
	if openIdx := strings.IndexByte(base, '('); openIdx >= 0 {
		if base[len(base)-1] != ')' {
			return false
		}
		if !isValidTypeModifier(base[openIdx+1:len(base)-1], true) {
			return false
		}
		name = base[:openIdx]
	}
	if schemaName, typeName, hasDot := strings.Cut(name, "."); hasDot {
		return isPGUnquotedIdent(schemaName) && isPGUnquotedIdent(typeName)
	}
	return isPGUnquotedIdent(name)
}

func isValidMultiWordPGType(base string) bool {
	lower := strings.ToLower(base)
	switch lower {
	case "double precision",
		"character varying",
		"bit varying",
		"timestamp without time zone",
		"timestamp with time zone",
		"time without time zone",
		"time with time zone":
		return true
	}
	if rest, ok := strings.CutPrefix(lower, "character varying("); ok {
		return strings.HasSuffix(rest, ")") && isValidTypeModifier(rest[:len(rest)-1], false)
	}
	if rest, ok := strings.CutPrefix(lower, "bit varying("); ok {
		return strings.HasSuffix(rest, ")") && isValidTypeModifier(rest[:len(rest)-1], false)
	}
	for _, prefix := range [2]string{"timestamp(", "time("} {
		rest, ok := strings.CutPrefix(lower, prefix)
		if !ok {
			continue
		}
		mod, suffix, ok := strings.Cut(rest, ")")
		if !ok {
			return false
		}
		if !isValidTypeModifier(mod, false) {
			return false
		}
		return suffix == " without time zone" || suffix == " with time zone"
	}
	return false
}

func isValidTypeModifier(mod string, allowScale bool) bool {
	if mod == "" {
		return false
	}
	first, second, hasComma := strings.Cut(mod, ",")
	if !isAllASCIIDigits(first) {
		return false
	}
	if !hasComma {
		return true
	}
	if !allowScale {
		return false
	}
	second = strings.TrimPrefix(second, " ")
	return isAllASCIIDigits(second)
}

func isAllASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isPGUnquotedIdent(s string) bool {
	if s == "" || len(s) > MaxIdentBytes {
		return false
	}
	if !isPGIdentStart(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		if !isPGIdentCont(s[i]) {
			return false
		}
	}
	return true
}

func isPGIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}

func isPGIdentCont(b byte) bool {
	return isPGIdentStart(b) || (b >= '0' && b <= '9') || b == '$'
}
