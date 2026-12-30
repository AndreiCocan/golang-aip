package postgres

import (
	"errors"
	"fmt"
	"iter"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	corebatch "github.com/AndreiCocan/golang-aip/batch"
	"github.com/AndreiCocan/golang-aip/fields"
	"github.com/AndreiCocan/golang-aip/filtering"
	"github.com/AndreiCocan/golang-aip/ordering"
)

// Package defaults, protocol limits, and structured error reason constants.
const (
	// DefaultErrorDomain is the default domain attached to structured error details.
	DefaultErrorDomain = "github.com/AndreiCocan/golang-aip/postgres"
	// DefaultMaxFilterPredicates is the default upper bound on filter predicates per call.
	DefaultMaxFilterPredicates = 512
	// DefaultDeleteTimeField is the default field path for soft-delete timestamps.
	DefaultDeleteTimeField = "delete_time"
	// DefaultPurgeTimeField is the default field path for scheduled purge timestamps.
	DefaultPurgeTimeField = "purge_time"
	// DefaultExpireTimeField is the default field path for resource expiration timestamps.
	DefaultExpireTimeField = "expire_time"
	// DefaultRevisionIDField is the default field path for revision identifiers.
	DefaultRevisionIDField = "revision_id"
	// DefaultSnapshotField is the default field path for revision snapshot payloads.
	DefaultSnapshotField = "snapshot"
	// DefaultCreateTimeField is the default field path for revision creation timestamps.
	DefaultCreateTimeField = "create_time"
	// DefaultAliasIDField is the default field path for revision alias identifiers.
	DefaultAliasIDField = "alias_id"
	// MaxBatchParams is the PostgreSQL wire-protocol limit on positional parameters per statement.
	MaxBatchParams = 65535
	// DefaultMaxBatchSize is the default maximum number of rows per batch query.
	DefaultMaxBatchSize = corebatch.DefaultMaxBatchSize

	// ReasonFieldNotFilterable indicates a filter references a non-filterable field.
	ReasonFieldNotFilterable = "FILTER_FIELD_NOT_FILTERABLE"
	// ReasonUnsupportedOperator indicates a filter uses an operator unsupported by the column kind.
	ReasonUnsupportedOperator = "FILTER_UNSUPPORTED_OPERATOR"
	// ReasonUnsupportedFunction indicates a filter invokes an unregistered function.
	ReasonUnsupportedFunction = "FILTER_UNSUPPORTED_FUNCTION"
	// ReasonGlobalSearchUnsupported indicates a global search term has no global-searchable columns.
	ReasonGlobalSearchUnsupported = "FILTER_GLOBAL_SEARCH_UNSUPPORTED"
	// ReasonInvalidValue indicates a filter literal cannot be converted for the target column.
	ReasonInvalidValue = "FILTER_INVALID_VALUE"
	// ReasonTooManyPredicates indicates a filter exceeds the configured predicate budget.
	ReasonTooManyPredicates = "FILTER_TOO_MANY_PREDICATES"
	// ReasonUnknownOrderField indicates an ordering clause references an unmapped field.
	ReasonUnknownOrderField = "ORDER_UNKNOWN_FIELD"
	// ReasonUnsortableField indicates an ordering clause references a non-sortable field.
	ReasonUnsortableField = "ORDER_UNSORTABLE_FIELD"
	// ReasonInvalidPageSize indicates a non-positive page size.
	ReasonInvalidPageSize = "PAGINATE_INVALID_PAGE_SIZE"
	// ReasonInvalidSkip indicates a negative skip or offset value.
	ReasonInvalidSkip = "PAGINATE_INVALID_SKIP"
	// ReasonSkipNotAllowed indicates a non-zero skip when AllowSkip is false.
	ReasonSkipNotAllowed = "PAGINATE_SKIP_NOT_ALLOWED"
	// ReasonInvalidCursor indicates a malformed pagination cursor.
	ReasonInvalidCursor = "PAGINATE_INVALID_CURSOR"
	// ReasonKeyCountMismatch indicates cursor key count differs from ordering term count.
	ReasonKeyCountMismatch = "PAGINATE_KEY_COUNT_MISMATCH"
	// ReasonInvalidKeyValue indicates a cursor key value is null or incompatible with its term.
	ReasonInvalidKeyValue = "PAGINATE_INVALID_KEY_VALUE"
	// ReasonOffsetOverflow indicates the combined pagination offset overflows int64.
	ReasonOffsetOverflow = "PAGINATE_OFFSET_OVERFLOW"

	linearScanThreshold = 8
)

// Sentinel errors returned by package postgres.
var (
	ErrInvalidIdent            = errors.New("postgres: invalid identifier")
	ErrInvalidType             = errors.New("postgres: invalid PostgreSQL type")
	ErrInvalidClause           = errors.New("postgres: invalid SQL clause")
	ErrParamOverflow           = errors.New("postgres: parameter index overflow")
	ErrInvalidOption           = errors.New("postgres: invalid option")
	ErrInvalidTable            = errors.New("postgres: invalid table")
	ErrInvalidColumn           = errors.New("postgres: invalid column")
	ErrDuplicateField          = errors.New("postgres: duplicate field path")
	ErrDuplicateColumn         = errors.New("postgres: duplicate column name")
	ErrInvalidResourceName     = errors.New("postgres: invalid resource name mapping")
	ErrSchemaDrift             = errors.New("postgres: schema drift detected")
	ErrFieldNotFilterable      = errors.New("postgres: field is not filterable")
	ErrUnsupportedOperator     = errors.New("postgres: unsupported operator")
	ErrUnsupportedFunction     = errors.New("postgres: unsupported function")
	ErrGlobalSearchUnsupported = errors.New("postgres: global search is not supported")
	ErrInvalidValue            = errors.New("postgres: invalid value")
	ErrTooManyPredicates       = errors.New("postgres: filter exceeds maximum predicate count")
	ErrInvalidCustomOrder      = errors.New("postgres: invalid custom order clause")
	ErrUnknownOrderField       = errors.New("postgres: unknown ordering field")
	ErrUnsortableField         = errors.New("postgres: field is not sortable")
	ErrEmptyOrder              = errors.New("postgres: empty order")
	ErrInvalidPageSize         = errors.New("postgres: invalid page size")
	ErrInvalidSkip             = errors.New("postgres: skip or offset must not be negative")
	ErrSkipNotAllowed          = errors.New("postgres: skip is not allowed")
	ErrInvalidCursor           = errors.New("postgres: invalid cursor")
	ErrKeyCountMismatch        = errors.New("postgres: cursor key count mismatch")
	ErrInvalidKeyValue         = errors.New("postgres: invalid cursor key value")
	ErrOffsetOverflow          = errors.New("postgres: offset overflow")
	ErrInvalidPlan             = errors.New("postgres: invalid plan")
	ErrUnmappedField           = errors.New("postgres: unmapped field")
	ErrMissingValue            = errors.New("postgres: missing value")
	ErrNoPrimaryKey            = errors.New("postgres: table has no primary key")
	ErrNoETagColumn            = errors.New("postgres: table has no ETag column")
	ErrDuplicateAssignment     = errors.New("postgres: duplicate column assignment")
	ErrUnsupportedPath         = errors.New("postgres: unsupported field path")
	ErrMissingColumn           = errors.New("postgres: missing required column")
	ErrInvalidKey              = errors.New("postgres: invalid key values")
	ErrInvalidState            = errors.New("postgres: invalid lifecycle state")
	ErrInvalidTimestamp        = errors.New("postgres: invalid timestamp")
	ErrEmptyFilter             = errors.New("postgres: purge filter must not be empty")
	ErrInvalidRevision         = errors.New("postgres: invalid revision identifier")
	ErrMissingAliases          = errors.New("postgres: alias table not configured")
	ErrEmptyBatch              = errors.New("postgres: batch must not be empty")
	ErrBatchTooLarge           = errors.New("postgres: batch exceeds maximum size")
	ErrInvalidRow              = errors.New("postgres: invalid row values")
	ErrMissingETag             = errors.New("postgres: missing required ETag")
	ErrNoUpdatableColumns      = errors.New("postgres: no updatable columns")
	ErrTooManyParams           = errors.New("postgres: parameter count exceeds PostgreSQL limit")
	ErrUnsupportedArrayType    = errors.New("postgres: array column not supported in array bind mode")
)

// ColumnKind classifies how a PostgreSQL column participates in filtering,
// ordering, and updates.
type ColumnKind uint8

// Supported [ColumnKind] values.
const (
	// KindScalar represents a standard scalar PostgreSQL column.
	KindScalar ColumnKind = iota + 1
	// KindArray represents a single-dimension PostgreSQL array column.
	KindArray
	// KindJSONB represents a PostgreSQL JSONB column supporting path queries and updates.
	KindJSONB
	// KindTSVector represents a PostgreSQL tsvector full-text search column.
	KindTSVector
	// KindTrigram represents a text column indexed for pg_trgm substring matching.
	KindTrigram
	// KindCustom represents a column handled by custom filter or order hooks.
	KindCustom
)

// Valid reports whether k is a defined [ColumnKind].
func (k ColumnKind) Valid() bool {
	return k >= KindScalar && k <= KindCustom
}

// String returns the uppercase name of k.
func (k ColumnKind) String() string {
	switch k {
	case KindScalar:
		return "SCALAR"
	case KindArray:
		return "ARRAY"
	case KindJSONB:
		return "JSONB"
	case KindTSVector:
		return "TSVECTOR"
	case KindTrigram:
		return "TRIGRAM"
	case KindCustom:
		return "CUSTOM"
	default:
		return "COLUMN_KIND(" + strconv.FormatUint(uint64(k), 10) + ")"
	}
}

// TSQueryMode selects the PostgreSQL text search parser function used for
// [KindTSVector] columns.
type TSQueryMode uint8

// Supported [TSQueryMode] values.
const (
	// TSQueryWebsearch uses websearch_to_tsquery.
	TSQueryWebsearch TSQueryMode = iota
	// TSQueryPlain uses plainto_tsquery.
	TSQueryPlain
	// TSQueryPhrase uses phraseto_tsquery.
	TSQueryPhrase
)

// Valid reports whether m is a defined [TSQueryMode].
func (m TSQueryMode) Valid() bool {
	return m <= TSQueryPhrase
}

// String returns the uppercase name of m.
func (m TSQueryMode) String() string {
	switch m {
	case TSQueryWebsearch:
		return "WEBSEARCH"
	case TSQueryPlain:
		return "PLAIN"
	case TSQueryPhrase:
		return "PHRASE"
	default:
		return "TSQUERY_MODE(" + strconv.FormatUint(uint64(m), 10) + ")"
	}
}

// IndexKind describes the PostgreSQL index backing a column.
type IndexKind uint8

// Supported [IndexKind] values.
const (
	IndexNone IndexKind = iota
	IndexBTree
	IndexHash
	IndexGIN
	IndexGINJSONBPathOps
	IndexGiST
	IndexBRIN
	IndexHNSW
	IndexIVFFlat
)

// Valid reports whether k is a defined [IndexKind].
func (k IndexKind) Valid() bool {
	return k <= IndexIVFFlat
}

// String returns the uppercase name of k.
func (k IndexKind) String() string {
	switch k {
	case IndexNone:
		return "NONE"
	case IndexBTree:
		return "BTREE"
	case IndexHash:
		return "HASH"
	case IndexGIN:
		return "GIN"
	case IndexGINJSONBPathOps:
		return "GIN_JSONB_PATH_OPS"
	case IndexGiST:
		return "GIST"
	case IndexBRIN:
		return "BRIN"
	case IndexHNSW:
		return "HNSW"
	case IndexIVFFlat:
		return "IVFFLAT"
	default:
		return "INDEX_KIND(" + strconv.FormatUint(uint64(k), 10) + ")"
	}
}

// ColumnSpec configures one API field to PostgreSQL column mapping in [TableConfig].
type ColumnSpec struct {
	FieldPath        string
	Column           string
	Kind             ColumnKind
	Type             PGType
	ElementType      PGType
	Behavior         fields.Behavior
	Nullable         bool
	NullsOrder       ordering.NullsOrder
	Collation        string
	Index            IndexKind
	TSConfig         string
	TSQueryMode      TSQueryMode
	Expression       string
	Filterable       fields.Optional[bool]
	Sortable         fields.Optional[bool]
	Selectable       fields.Optional[bool]
	Updatable        fields.Optional[bool]
	GlobalSearchable fields.Optional[bool]
}

// TableConfig configures a [Table] constructed by [NewTable] or [MustNewTable].
type TableConfig struct {
	PGSchema      string
	Table         string
	Alias         string
	Columns       []ColumnSpec
	PrimaryKey    []string
	TieBreaker    []string
	ETagField     string
	DisableETag   bool
	ResourceNames []ResourceName
}

// Column is an immutable compiled column descriptor belonging to a [Table].
// All getter methods are nil-safe and return zero values on a nil receiver.
type Column struct {
	owner             *Table
	fieldPath         string
	name              Ident
	kind              ColumnKind
	pgType            PGType
	elementType       PGType
	expression        string
	sql               string
	qualifiedSQL      string
	bareSQL           string
	behavior          fields.Behavior
	nullable          bool
	nullsOrder        ordering.NullsOrder
	collation         Ident
	index             IndexKind
	tsConfig          string
	tsQueryMode       TSQueryMode
	filterable        bool
	sortable          bool
	selectable        bool
	updatable         bool
	globalSearchable  bool
	isPrimaryKey      bool
	isETag            bool
	explicitUpdatable bool
}

// FieldPath returns the API field path mapped to c.
func (c *Column) FieldPath() string {
	if c == nil {
		return ""
	}
	return c.fieldPath
}

// Name returns the quoted column identifier, or the zero [Ident] for expression columns.
func (c *Column) Name() Ident {
	if c == nil {
		return Ident{}
	}
	return c.name
}

// Kind returns the column's [ColumnKind].
func (c *Column) Kind() ColumnKind {
	if c == nil {
		return 0
	}
	return c.kind
}

// PGType returns the validated PostgreSQL type of c.
func (c *Column) PGType() PGType {
	if c == nil {
		return PGType{}
	}
	return c.pgType
}

// ElementType returns the element type for [KindArray] columns, or the zero [PGType].
func (c *Column) ElementType() PGType {
	if c == nil {
		return PGType{}
	}
	return c.elementType
}

// Expression returns the raw SQL expression for computed columns, or "".
func (c *Column) Expression() string {
	if c == nil {
		return ""
	}
	return c.expression
}

// IsExpression reports whether c is backed by a SQL expression rather than a table column.
func (c *Column) IsExpression() bool {
	return c != nil && c.expression != ""
}

// SQL returns the default SQL column reference (alias-qualified when the table
// has an alias, or bare quoted column name otherwise; raw SQL expression for
// expression columns).
func (c *Column) SQL() string {
	if c == nil {
		return ""
	}
	return c.sql
}

// QualifiedSQL returns the table-qualified or alias-qualified SQL reference.
func (c *Column) QualifiedSQL() string {
	if c == nil {
		return ""
	}
	return c.qualifiedSQL
}

// BareSQL returns the unqualified quoted column name (suitable for INSERT and SET targets).
func (c *Column) BareSQL() string {
	if c == nil {
		return ""
	}
	return c.bareSQL
}

// Behavior returns the API field behavior flags configured for c.
func (c *Column) Behavior() fields.Behavior {
	if c == nil {
		return fields.BehaviorUnspecified
	}
	return c.behavior
}

// Nullable reports whether c can hold SQL NULL values.
func (c *Column) Nullable() bool {
	return c != nil && c.nullable
}

// NullsOrder returns the explicit NULLS ordering configured for c.
func (c *Column) NullsOrder() ordering.NullsOrder {
	if c == nil {
		return ordering.NullsDefault
	}
	return c.nullsOrder
}

// Collation returns the optional PostgreSQL collation identifier for c.
func (c *Column) Collation() Ident {
	if c == nil {
		return Ident{}
	}
	return c.collation
}

// Index returns the configured [IndexKind] hint for c.
func (c *Column) Index() IndexKind {
	if c == nil {
		return IndexNone
	}
	return c.index
}

// TSConfig returns the PostgreSQL text search configuration name for [KindTSVector] columns.
func (c *Column) TSConfig() string {
	if c == nil {
		return ""
	}
	return c.tsConfig
}

// TSQueryMode returns the text search query parser mode for [KindTSVector] columns.
func (c *Column) TSQueryMode() TSQueryMode {
	if c == nil {
		return TSQueryWebsearch
	}
	return c.tsQueryMode
}

// Filterable reports whether c may appear in filter expressions.
func (c *Column) Filterable() bool {
	return c != nil && c.filterable
}

// Sortable reports whether c may appear in ORDER BY clauses.
func (c *Column) Sortable() bool {
	return c != nil && c.sortable
}

// Selectable reports whether c may appear in SELECT projections.
func (c *Column) Selectable() bool {
	return c != nil && c.selectable
}

// Updatable reports whether c may be written by UPDATE statements.
func (c *Column) Updatable() bool {
	return c != nil && c.updatable
}

// GlobalSearchable reports whether c participates in bare global filter terms.
func (c *Column) GlobalSearchable() bool {
	return c != nil && c.globalSearchable
}

// IsPrimaryKey reports whether c is part of the table's primary key.
func (c *Column) IsPrimaryKey() bool {
	return c != nil && c.isPrimaryKey
}

// IsETag reports whether c stores the table's optimistic concurrency ETag.
func (c *Column) IsETag() bool {
	return c != nil && c.isETag
}

// Table is an immutable descriptor of a PostgreSQL table and its API field
// mappings. It is the central entry point for compiling filters, ordering,
// pagination, projections, updates, upserts, lifecycle operations, revisions,
// and batch statements. A [Table] is safe for concurrent use after construction.
type Table struct {
	ref           TableRef
	columns       []*Column
	byField       map[string]*Column
	byColumn      map[string]*Column
	primaryKey    []*Column
	tieBreaker    []*Column
	etagCol       *Column
	resourceNames []*compiledResourceName
	byRNField     map[string]*compiledResourceName
}

// NewTable validates cfg and constructs an immutable [Table].
// Returns [ErrInvalidTable], [ErrInvalidColumn], [ErrDuplicateField],
// [ErrDuplicateColumn], [ErrInvalidResourceName], or [ErrInvalidOption] when
// configuration is invalid.
func NewTable(cfg TableConfig) (*Table, error) {
	if cfg.DisableETag && cfg.ETagField != "" {
		return nil, fmt.Errorf("%w: DisableETag and ETagField are mutually exclusive", ErrInvalidOption)
	}
	ref, err := NewTableRef(cfg.PGSchema, cfg.Table, cfg.Alias)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidTable, err)
	}
	if len(cfg.Columns) == 0 {
		return nil, fmt.Errorf("%w: table must define at least one column", ErrInvalidTable)
	}

	t := &Table{
		ref:     ref,
		columns: make([]*Column, 0, len(cfg.Columns)),
	}
	seenFields := make(map[string]*Column, len(cfg.Columns))
	seenCols := make(map[string]*Column, len(cfg.Columns))

	for _, spec := range cfg.Columns {
		col, err := buildColumn(t, ref, spec)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidTable, err)
		}
		if _, dup := seenFields[col.fieldPath]; dup {
			return nil, fmt.Errorf("%w: %w: %q", ErrInvalidTable, ErrDuplicateField, col.fieldPath)
		}
		seenFields[col.fieldPath] = col
		if !col.name.IsZero() {
			if _, dup := seenCols[col.name.raw]; dup {
				return nil, fmt.Errorf("%w: %w: %q", ErrInvalidTable, ErrDuplicateColumn, col.name.raw)
			}
			seenCols[col.name.raw] = col
		}
		t.columns = append(t.columns, col)
	}

	if len(t.columns) > linearScanThreshold {
		t.byField = seenFields
		t.byColumn = seenCols
	}

	if err := resolvePrimaryKey(t, seenFields, cfg.PrimaryKey); err != nil {
		return nil, err
	}
	if err := resolveTieBreaker(t, seenFields, cfg.TieBreaker); err != nil {
		return nil, err
	}
	if err := resolveETagColumn(t, seenFields, cfg); err != nil {
		return nil, err
	}
	if err := compileTableResourceNames(t, seenFields, cfg.ResourceNames); err != nil {
		return nil, err
	}
	return t, nil
}

// MustNewTable calls [NewTable] and panics on error.
func MustNewTable(cfg TableConfig) *Table {
	t, err := NewTable(cfg)
	if err != nil {
		panic(err)
	}
	return t
}

// Ref returns the table's validated [TableRef].
func (t *Table) Ref() TableRef {
	if t == nil {
		return TableRef{}
	}
	return t.ref
}

// Len returns the number of columns registered in t.
func (t *Table) Len() int {
	if t == nil {
		return 0
	}
	return len(t.columns)
}

// Lookup finds a column by its exact API field path.
func (t *Table) Lookup(fieldPath string) (*Column, bool) {
	if t == nil || fieldPath == "" {
		return nil, false
	}
	if t.byField != nil {
		col, ok := t.byField[fieldPath]
		return col, ok
	}
	for _, col := range t.columns {
		if col.fieldPath == fieldPath {
			return col, true
		}
	}
	return nil, false
}

// LookupColumn finds a column by its unquoted PostgreSQL column name.
func (t *Table) LookupColumn(columnName string) (*Column, bool) {
	if t == nil || columnName == "" {
		return nil, false
	}
	if t.byColumn != nil {
		col, ok := t.byColumn[columnName]
		return col, ok
	}
	for _, col := range t.columns {
		if col.name.raw == columnName {
			return col, true
		}
	}
	return nil, false
}

// ResolveField resolves fieldPath to an exact column or to a parent [KindJSONB]
// column plus its remaining dotted subpath.
func (t *Table) ResolveField(fieldPath string) (*Column, string, bool) {
	if t == nil || fieldPath == "" {
		return nil, "", false
	}
	if col, ok := t.Lookup(fieldPath); ok {
		return col, "", true
	}
	for idx := strings.LastIndexByte(fieldPath, '.'); idx > 0; idx = strings.LastIndexByte(fieldPath[:idx], '.') {
		col, ok := t.Lookup(fieldPath[:idx])
		if !ok {
			continue
		}
		if col.kind != KindJSONB {
			return nil, "", false
		}
		rem := fieldPath[idx+1:]
		if !isValidRemainderPath(rem) {
			return nil, "", false
		}
		return col, rem, true
	}
	return nil, "", false
}

// LookupResourceName returns a copy of the [ResourceName] mapping registered
// at fieldPath, if any.
func (t *Table) LookupResourceName(fieldPath string) (ResourceName, bool) {
	rn, ok := t.lookupResourceName(fieldPath)
	if !ok {
		return ResourceName{}, false
	}
	return rn.spec(), true
}

func (t *Table) lookupResourceName(fieldPath string) (*compiledResourceName, bool) {
	if t == nil || fieldPath == "" || len(t.resourceNames) == 0 {
		return nil, false
	}
	if t.byRNField != nil {
		rn, ok := t.byRNField[fieldPath]
		return rn, ok
	}
	for _, rn := range t.resourceNames {
		if rn.fieldPath == fieldPath {
			return rn, true
		}
	}
	return nil, false
}

// Owns reports whether col belongs to t.
func (t *Table) Owns(col *Column) bool {
	return t != nil && col != nil && col.owner == t
}

// ETagColumn returns the table's ETag column, or nil if none is configured.
func (t *Table) ETagColumn() *Column {
	if t == nil {
		return nil
	}
	return t.etagCol
}

// HasPrimaryKey reports whether t has at least one primary key column.
func (t *Table) HasPrimaryKey() bool {
	return t != nil && len(t.primaryKey) > 0
}

// PrimaryKeyLen returns the number of primary key columns in t.
func (t *Table) PrimaryKeyLen() int {
	if t == nil {
		return 0
	}
	return len(t.primaryKey)
}

// PrimaryKey returns an iterator over the table's primary key columns in declaration order.
func (t *Table) PrimaryKey() iter.Seq[*Column] {
	return func(yield func(*Column) bool) {
		if t == nil {
			return
		}
		for _, col := range t.primaryKey {
			if !yield(col) {
				return
			}
		}
	}
}

// HasTieBreaker reports whether t has at least one tie-breaker ordering column.
func (t *Table) HasTieBreaker() bool {
	return t != nil && len(t.tieBreaker) > 0
}

// TieBreakerLen returns the number of tie-breaker columns in t.
func (t *Table) TieBreakerLen() int {
	if t == nil {
		return 0
	}
	return len(t.tieBreaker)
}

// TieBreaker returns an iterator over the table's tie-breaker columns in order.
func (t *Table) TieBreaker() iter.Seq[*Column] {
	return func(yield func(*Column) bool) {
		if t == nil {
			return
		}
		for _, col := range t.tieBreaker {
			if !yield(col) {
				return
			}
		}
	}
}

// Columns returns an iterator over all columns in t in declaration order.
func (t *Table) Columns() iter.Seq[*Column] {
	return func(yield func(*Column) bool) {
		if t == nil {
			return
		}
		for _, col := range t.columns {
			if !yield(col) {
				return
			}
		}
	}
}

// GlobalSearchColumns returns an iterator over columns marked global-searchable.
func (t *Table) GlobalSearchColumns() iter.Seq[*Column] {
	return func(yield func(*Column) bool) {
		if t == nil {
			return
		}
		for _, col := range t.columns {
			if col.globalSearchable && !yield(col) {
				return
			}
		}
	}
}

// SelectableColumns returns an iterator over columns allowed in SELECT projections.
func (t *Table) SelectableColumns() iter.Seq[*Column] {
	return func(yield func(*Column) bool) {
		if t == nil {
			return
		}
		for _, col := range t.columns {
			if col.selectable && !yield(col) {
				return
			}
		}
	}
}

// UpdatableColumns returns an iterator over columns allowed in UPDATE SET assignments.
func (t *Table) UpdatableColumns() iter.Seq[*Column] {
	return func(yield func(*Column) bool) {
		if t == nil {
			return
		}
		for _, col := range t.columns {
			if col.updatable && !yield(col) {
				return
			}
		}
	}
}

// ValidateFilter verifies that every field and global search field declared in
// fs maps to a compatible, filterable column or resource name in t.
// Returns [ErrInvalidTable], [ErrInvalidOption], or joined [ErrSchemaDrift]
// errors describing every mismatch.
func (t *Table) ValidateFilter(fs *filtering.Schema) error {
	if t == nil {
		return fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	if fs == nil {
		return fmt.Errorf("%w: filter schema must not be nil", ErrInvalidOption)
	}
	var errs []error
	for f := range fs.Fields() {
		t.validateFilterField(f, &errs)
	}
	for f := range fs.GlobalFields() {
		t.validateGlobalFilterField(f, &errs)
	}
	return errors.Join(errs...)
}

func (t *Table) validateFilterField(f *filtering.Field, errs *[]error) {
	path := f.Path()
	if rn, ok := t.lookupResourceName(path); ok {
		if !rn.filterable {
			*errs = append(*errs, fmt.Errorf("%w: filter field %q maps to non-filterable resource name", ErrSchemaDrift, path))
		}
		if f.Type() != filtering.TypeString {
			*errs = append(*errs, fmt.Errorf("%w: filter field %q maps to resource name but has type %v (want string)", ErrSchemaDrift, path, f.Type()))
		}
		return
	}
	if col, ok := t.Lookup(path); ok {
		if !col.Filterable() {
			*errs = append(*errs, fmt.Errorf("%w: filter field %q maps to non-filterable column %q", ErrSchemaDrift, path, col.FieldPath()))
		}
		if f.HasChildren() && col.Kind() != KindJSONB {
			*errs = append(*errs, fmt.Errorf("%w: filter message field %q maps to non-JSONB column %q", ErrSchemaDrift, path, col.FieldPath()))
		}
		return
	}
	if f.HasChildren() {
		for child := range f.Children() {
			t.validateFilterField(child, errs)
		}
		return
	}
	if col, _, ok := t.ResolveField(path); ok {
		if !col.Filterable() {
			*errs = append(*errs, fmt.Errorf("%w: filter field %q resolves to non-filterable column %q", ErrSchemaDrift, path, col.FieldPath()))
		}
		return
	}
	*errs = append(*errs, fmt.Errorf("%w: filter field %q has no mapping in table %s", ErrSchemaDrift, path, t.ref.SQL()))
}

func (t *Table) validateGlobalFilterField(f *filtering.Field, errs *[]error) {
	path := f.Path()
	col, ok := t.Lookup(path)
	if !ok {
		*errs = append(*errs, fmt.Errorf("%w: global filter field %q has no mapping in table %s", ErrSchemaDrift, path, t.ref.SQL()))
		return
	}
	if !col.Filterable() || !col.GlobalSearchable() {
		*errs = append(*errs, fmt.Errorf("%w: global filter field %q is not filterable and global-searchable", ErrSchemaDrift, path))
	}
}

// ValidateOrder verifies that every field declared in os maps to a sortable
// column or resource name in t.
// Returns [ErrInvalidTable], [ErrInvalidOption], or joined [ErrSchemaDrift]
// errors describing every mismatch.
func (t *Table) ValidateOrder(os *ordering.Schema) error {
	if t == nil {
		return fmt.Errorf("%w: table must not be nil", ErrInvalidTable)
	}
	if os == nil {
		return fmt.Errorf("%w: ordering schema must not be nil", ErrInvalidOption)
	}
	var errs []error
	for f := range os.Fields() {
		path := f.Path()
		if rn, ok := t.lookupResourceName(path); ok {
			if !rn.sortable {
				errs = append(errs, fmt.Errorf("%w: ordering field %q maps to non-sortable resource name", ErrSchemaDrift, path))
			}
			continue
		}
		col, _, ok := t.ResolveField(path)
		if !ok {
			errs = append(errs, fmt.Errorf("%w: ordering field %q has no mapping in table %s", ErrSchemaDrift, path, t.ref.SQL()))
			continue
		}
		if !col.Sortable() {
			errs = append(errs, fmt.Errorf("%w: ordering field %q maps to non-sortable column %q", ErrSchemaDrift, path, col.FieldPath()))
		}
	}
	return errors.Join(errs...)
}

func buildColumn(owner *Table, table TableRef, spec ColumnSpec) (*Column, error) {
	if !isValidFieldPath(spec.FieldPath) {
		return nil, fmt.Errorf("%w: invalid field path %q", ErrInvalidColumn, spec.FieldPath)
	}
	kind := spec.Kind
	if kind == 0 {
		kind = KindScalar
	}
	if !kind.Valid() {
		return nil, fmt.Errorf("%w: column %q has invalid kind %v", ErrInvalidColumn, spec.FieldPath, spec.Kind)
	}
	pgType, elemType, err := resolveColumnTypes(spec, kind)
	if err != nil {
		return nil, err
	}
	collation, err := validateColumnExtras(spec, kind)
	if err != nil {
		return nil, err
	}
	name, err := resolveColumnName(spec, spec.Expression != "")
	if err != nil {
		return nil, err
	}
	if upd, set := spec.Updatable.Get(); spec.Expression != "" && set && upd {
		return nil, fmt.Errorf("%w: expression column %q cannot be updatable", ErrInvalidColumn, spec.FieldPath)
	}

	explicitUpd := false
	if upd, set := spec.Updatable.Get(); set && upd {
		explicitUpd = true
	}

	col := &Column{
		owner:             owner,
		fieldPath:         spec.FieldPath,
		name:              name,
		kind:              kind,
		pgType:            pgType,
		elementType:       elemType,
		expression:        spec.Expression,
		behavior:          spec.Behavior,
		nullable:          spec.Nullable,
		nullsOrder:        spec.NullsOrder,
		collation:         collation,
		index:             spec.Index,
		tsQueryMode:       spec.TSQueryMode,
		explicitUpdatable: explicitUpd,
	}
	if kind == KindTSVector {
		if spec.TSConfig != "" {
			col.tsConfig = spec.TSConfig
		} else {
			col.tsConfig = "simple"
		}
	}
	applyColumnDefaults(col, spec)
	populateColumnSQL(col, table)
	return col, nil
}

func resolveColumnTypes(spec ColumnSpec, kind ColumnKind) (PGType, PGType, error) {
	switch kind {
	case KindScalar:
		return resolveScalarColumnType(spec)
	case KindArray:
		return resolveArrayColumnType(spec)
	case KindJSONB:
		return resolveFixedColumnType(spec, TypeJSONB, "JSONB")
	case KindTSVector:
		return resolveFixedColumnType(spec, TypeTSVector, "tsvector")
	case KindTrigram:
		return resolveFixedColumnType(spec, TypeText, "trigram")
	case KindCustom:
		if spec.Type.IsZero() {
			return PGType{}, PGType{}, fmt.Errorf("%w: custom column %q requires a PostgreSQL type", ErrInvalidColumn, spec.FieldPath)
		}
		elem, _ := spec.Type.ElementType()
		return spec.Type, elem, nil
	default:
		return PGType{}, PGType{}, fmt.Errorf("%w: unsupported column kind %v", ErrInvalidColumn, kind)
	}
}

func resolveScalarColumnType(spec ColumnSpec) (PGType, PGType, error) {
	if spec.Type.IsZero() {
		return PGType{}, PGType{}, fmt.Errorf("%w: scalar column %q requires a PostgreSQL type", ErrInvalidColumn, spec.FieldPath)
	}
	if spec.Type.IsArray() {
		return PGType{}, PGType{}, fmt.Errorf("%w: scalar column %q must not use array type %q", ErrInvalidColumn, spec.FieldPath, spec.Type)
	}
	return spec.Type, PGType{}, nil
}

func resolveArrayColumnType(spec ColumnSpec) (PGType, PGType, error) {
	elem := spec.ElementType
	if elem.IsZero() && spec.Type.IsArray() {
		elem, _ = spec.Type.ElementType()
	}
	if elem.IsZero() {
		return PGType{}, PGType{}, fmt.Errorf("%w: array column %q requires an element type", ErrInvalidColumn, spec.FieldPath)
	}
	if elem.IsArray() {
		return PGType{}, PGType{}, fmt.Errorf("%w: array column %q element type %q must not be an array", ErrInvalidColumn, spec.FieldPath, elem)
	}
	arrType := elem.ArrayType()
	if !spec.Type.IsZero() && spec.Type != arrType {
		return PGType{}, PGType{}, fmt.Errorf("%w: array column %q type %q does not match element type %q", ErrInvalidColumn, spec.FieldPath, spec.Type, elem)
	}
	return arrType, elem, nil
}

func resolveFixedColumnType(spec ColumnSpec, want PGType, label string) (PGType, PGType, error) {
	if !spec.Type.IsZero() && spec.Type != want {
		return PGType{}, PGType{}, fmt.Errorf("%w: %s column %q must use %s type", ErrInvalidColumn, label, spec.FieldPath, want)
	}
	return want, PGType{}, nil
}

func validateColumnExtras(spec ColumnSpec, kind ColumnKind) (Ident, error) {
	if spec.Behavior != fields.BehaviorUnspecified {
		if err := spec.Behavior.Validate(); err != nil {
			return Ident{}, fmt.Errorf("%w: %w: column %q: %w", ErrInvalidColumn, ErrInvalidOption, spec.FieldPath, err)
		}
	}
	if !spec.NullsOrder.Valid() {
		return Ident{}, fmt.Errorf("%w: %w: column %q: invalid nulls order %v", ErrInvalidColumn, ErrInvalidOption, spec.FieldPath, spec.NullsOrder)
	}
	var collation Ident
	if spec.Collation != "" {
		var err error
		collation, err = ParseIdent(spec.Collation)
		if err != nil {
			return Ident{}, fmt.Errorf("%w: %w: column %q collation: %w", ErrInvalidColumn, ErrInvalidOption, spec.FieldPath, err)
		}
	}
	if !spec.Index.Valid() {
		return Ident{}, fmt.Errorf("%w: %w: column %q: invalid index kind %v", ErrInvalidColumn, ErrInvalidOption, spec.FieldPath, spec.Index)
	}
	if !spec.TSQueryMode.Valid() {
		return Ident{}, fmt.Errorf("%w: %w: column %q: invalid tsquery mode %v", ErrInvalidColumn, ErrInvalidOption, spec.FieldPath, spec.TSQueryMode)
	}
	if kind != KindTSVector {
		if spec.TSConfig != "" {
			return Ident{}, fmt.Errorf("%w: column %q: TSConfig is only valid for KindTSVector", ErrInvalidColumn, spec.FieldPath)
		}
		if spec.TSQueryMode != TSQueryWebsearch {
			return Ident{}, fmt.Errorf("%w: column %q: TSQueryMode is only valid for KindTSVector", ErrInvalidColumn, spec.FieldPath)
		}
	} else if spec.TSConfig != "" && !isValidTSConfig(spec.TSConfig) {
		return Ident{}, fmt.Errorf("%w: %w: column %q: invalid text search config %q", ErrInvalidColumn, ErrInvalidOption, spec.FieldPath, spec.TSConfig)
	}
	if spec.Expression != "" {
		if err := validateExpression(spec.Expression); err != nil {
			return Ident{}, fmt.Errorf("%w: %w: column %q: %w", ErrInvalidColumn, ErrInvalidOption, spec.FieldPath, err)
		}
	}
	return collation, nil
}

func resolveColumnName(spec ColumnSpec, isExpr bool) (Ident, error) {
	if spec.Column == "" {
		if isExpr {
			return Ident{}, nil
		}
		return Ident{}, fmt.Errorf("%w: column %q requires a column name", ErrInvalidColumn, spec.FieldPath)
	}
	id, err := ParseIdent(spec.Column)
	if err != nil {
		return Ident{}, fmt.Errorf("%w: column %q: %w", ErrInvalidColumn, spec.FieldPath, err)
	}
	return id, nil
}

func applyColumnDefaults(col *Column, spec ColumnSpec) {
	switch col.kind {
	case KindScalar:
		col.filterable = true
		col.sortable = true
		col.selectable = true
		col.updatable = true
	case KindArray, KindJSONB:
		col.filterable = true
		col.selectable = true
		col.updatable = true
	case KindTSVector:
		col.filterable = true
		col.globalSearchable = true
	case KindTrigram:
		col.filterable = true
		col.sortable = true
		col.selectable = true
		col.updatable = true
		col.globalSearchable = true
	case KindCustom:
		col.selectable = true
		col.updatable = true
	}

	if spec.Behavior != fields.BehaviorUnspecified {
		if !spec.Behavior.IsReadable() {
			col.filterable = false
			col.sortable = false
			col.selectable = false
			col.globalSearchable = false
		}
		if !spec.Behavior.IsWritableOnUpdate() {
			col.updatable = false
		}
	}

	if col.expression != "" {
		col.updatable = false
	}

	if v, ok := spec.Filterable.Get(); ok {
		col.filterable = v
	}
	if v, ok := spec.Sortable.Get(); ok {
		col.sortable = v
	}
	if v, ok := spec.Selectable.Get(); ok {
		col.selectable = v
	}
	if v, ok := spec.Updatable.Get(); ok {
		col.updatable = v
	}
	if v, ok := spec.GlobalSearchable.Get(); ok {
		col.globalSearchable = v
	}
}

func populateColumnSQL(col *Column, table TableRef) {
	col.bareSQL = col.name.Quoted()
	if col.expression != "" {
		col.sql = col.expression
		col.qualifiedSQL = col.expression
		return
	}
	col.qualifiedSQL = table.Qualifier().Quoted() + "." + col.name.Quoted()
	if !table.Alias().IsZero() {
		col.sql = col.qualifiedSQL
	} else {
		col.sql = col.bareSQL
	}
}

func resolvePrimaryKey(t *Table, byField map[string]*Column, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	pk := make([]*Column, 0, len(paths))
	seen := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		col, ok := byField[path]
		if !ok {
			return fmt.Errorf("%w: primary key field %q not found in table", ErrInvalidTable, path)
		}
		if col.IsExpression() {
			return fmt.Errorf("%w: primary key field %q must not be an expression column", ErrInvalidTable, path)
		}
		if _, dup := seen[path]; dup {
			return fmt.Errorf("%w: duplicate primary key field %q", ErrInvalidTable, path)
		}
		seen[path] = struct{}{}
		col.isPrimaryKey = true
		pk = append(pk, col)
	}
	t.primaryKey = pk
	return nil
}

func resolveTieBreaker(t *Table, byField map[string]*Column, paths []string) error {
	if len(paths) == 0 {
		if len(t.primaryKey) > 0 && allSortable(t.primaryKey) {
			t.tieBreaker = t.primaryKey
		}
		return nil
	}
	tb := make([]*Column, 0, len(paths))
	seen := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		col, ok := byField[path]
		if !ok {
			return fmt.Errorf("%w: tie-breaker field %q not found in table", ErrInvalidTable, path)
		}
		if !col.Sortable() {
			return fmt.Errorf("%w: tie-breaker field %q must be sortable", ErrInvalidTable, path)
		}
		if _, dup := seen[path]; dup {
			return fmt.Errorf("%w: duplicate tie-breaker field %q", ErrInvalidTable, path)
		}
		seen[path] = struct{}{}
		tb = append(tb, col)
	}
	t.tieBreaker = tb
	return nil
}

func resolveETagColumn(t *Table, byField map[string]*Column, cfg TableConfig) error {
	if cfg.DisableETag {
		return nil
	}
	if cfg.ETagField != "" {
		col, ok := byField[cfg.ETagField]
		if !ok {
			return fmt.Errorf("%w: ETag field %q not found in table", ErrInvalidTable, cfg.ETagField)
		}
		markETagColumn(t, col)
		return nil
	}
	if col, ok := byField["etag"]; ok {
		markETagColumn(t, col)
	}
	return nil
}

func markETagColumn(t *Table, col *Column) {
	col.isETag = true
	if !col.explicitUpdatable {
		col.updatable = false
	}
	t.etagCol = col
}

func allSortable(cols []*Column) bool {
	for _, col := range cols {
		if !col.Sortable() {
			return false
		}
	}
	return true
}

func isValidFieldPath(path string) bool {
	if path == "" {
		return false
	}
	for seg := range strings.SplitSeq(path, ".") {
		if !isFieldPathSegment(seg) {
			return false
		}
	}
	return true
}

func isFieldPathSegment(seg string) bool {
	if seg == "" {
		return false
	}
	b0 := seg[0]
	if (b0 < 'a' || b0 > 'z') && (b0 < 'A' || b0 > 'Z') && b0 != '_' {
		return false
	}
	for i := 1; i < len(seg); i++ {
		b := seg[i]
		if (b < 'a' || b > 'z') && (b < 'A' || b > 'Z') && (b < '0' || b > '9') && b != '_' {
			return false
		}
	}
	return true
}

func isValidTSConfig(cfg string) bool {
	if cfg == "" {
		return false
	}
	if schemaName, name, hasDot := strings.Cut(cfg, "."); hasDot {
		return isPGUnquotedIdent(schemaName) && isPGUnquotedIdent(name)
	}
	return isPGUnquotedIdent(cfg)
}

func validateExpression(expr string) error {
	if !utf8.ValidString(expr) {
		return errors.New("expression must be valid UTF-8")
	}
	if strings.TrimSpace(expr) == "" {
		return errors.New("expression must not be empty")
	}
	for _, r := range expr {
		if r == 0 {
			return errors.New("expression must not contain NUL bytes")
		}
		if unicode.IsControl(r) && r != '\t' && r != '\n' && r != '\r' {
			return errors.New("expression must not contain control characters")
		}
	}
	if strings.Contains(expr, ";") {
		return errors.New("expression must not contain semicolons")
	}
	if strings.Contains(expr, "--") || strings.Contains(expr, "/*") || strings.Contains(expr, "*/") {
		return errors.New("expression must not contain SQL comment delimiters")
	}
	return scanSQLExpression(expr)
}

func scanSQLExpression(expr string) error {
	parenDepth := 0
	bracketDepth := 0
	for i := 0; i < len(expr); {
		next, err := stepSQLExpression(expr, i, &parenDepth, &bracketDepth)
		if err != nil {
			return err
		}
		i = next
	}
	if parenDepth != 0 {
		return errors.New("expression has unbalanced parentheses")
	}
	if bracketDepth != 0 {
		return errors.New("expression has unbalanced brackets")
	}
	return nil
}

func stepSQLExpression(expr string, i int, parenDepth, bracketDepth *int) (int, error) {
	if next, handled, err := skipSQLNonDollar(expr, i); handled {
		return next, err
	}
	c := expr[i]
	if c == '$' {
		return stepSQLExprDollar(expr, i)
	}
	return stepSQLExprPunct(c, i, parenDepth, bracketDepth)
}

func stepSQLExprDollar(expr string, i int) (int, error) {
	if i+1 >= len(expr) {
		return i + 1, nil
	}
	next := expr[i+1]
	if next >= '0' && next <= '9' {
		return 0, errors.New("expression must not contain positional placeholders")
	}
	if tagEnd, ok := matchDollarQuoteTag(expr, i); ok {
		return skipDollarQuoted(expr, i, tagEnd)
	}
	return i + 1, nil
}

func stepSQLExprPunct(c byte, i int, parenDepth, bracketDepth *int) (int, error) {
	switch c {
	case '(':
		*parenDepth++
	case ')':
		*parenDepth--
		if *parenDepth < 0 {
			return 0, errors.New("expression has unbalanced parentheses")
		}
	case '[':
		*bracketDepth++
	case ']':
		*bracketDepth--
		if *bracketDepth < 0 {
			return 0, errors.New("expression has unbalanced brackets")
		}
	case ',':
		if *parenDepth == 0 && *bracketDepth == 0 {
			return 0, errors.New("expression must not contain top-level commas")
		}
	}
	return i + 1, nil
}

func isValidRemainderPath(rem string) bool {
	if rem == "" || !utf8.ValidString(rem) {
		return false
	}
	for seg := range strings.SplitSeq(rem, ".") {
		if seg == "" {
			return false
		}
		for _, r := range seg {
			if r == 0 || unicode.IsControl(r) {
				return false
			}
		}
	}
	return true
}

func isValidErrorDomain(domain string) bool {
	if domain == "" {
		return false
	}
	for i := range len(domain) {
		b := domain[i]
		if b <= 0x20 || b >= 0x7f {
			return false
		}
	}
	return true
}

func singleOption[T any](opts []T, label string) (T, error) {
	var zero T
	if len(opts) > 1 {
		return zero, fmt.Errorf("%w: at most one %s struct may be provided", ErrInvalidOption, label)
	}
	if len(opts) == 1 {
		return opts[0], nil
	}
	return zero, nil
}

func normalizeOffset(offset int) (int, error) {
	if offset < 0 {
		return 0, fmt.Errorf("%w: parameter offset must not be negative", ErrInvalidOption)
	}
	if offset == 0 {
		return 1, nil
	}
	return offset, nil
}

func isTextPGType(t PGType) bool {
	raw := strings.ToLower(t.String())
	if raw == "text" || raw == "varchar" || raw == "character varying" || raw == "citext" {
		return true
	}
	return strings.HasPrefix(raw, "varchar(") || strings.HasPrefix(raw, "character varying(")
}

func isNumericPGType(t PGType) bool {
	raw := strings.ToLower(t.String())
	if raw == "numeric" || raw == "decimal" {
		return true
	}
	return strings.HasPrefix(raw, "numeric(") || strings.HasPrefix(raw, "decimal(")
}

func isValidPGDecimal(s string) bool {
	if s == "" {
		return false
	}
	i := 0
	if s[i] == '+' || s[i] == '-' {
		i++
	}
	intEnd := skipASCIIDigits(s, i)
	digits := intEnd - i
	i = intEnd
	if i < len(s) && s[i] == '.' {
		i++
		fracEnd := skipASCIIDigits(s, i)
		digits += fracEnd - i
		i = fracEnd
	}
	if digits == 0 {
		return false
	}
	if i == len(s) {
		return true
	}
	if s[i] != 'e' && s[i] != 'E' {
		return false
	}
	i++
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	expEnd := skipASCIIDigits(s, i)
	return expEnd > i && expEnd == len(s)
}

func skipASCIIDigits(s string, i int) int {
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return i
}

func pickAlias(base string, t *Table, extra ...string) Ident {
	if !aliasCollides(base, t, extra) {
		return MustParseIdent(base)
	}
	for i := 1; ; i++ {
		cand := base + "_" + strconv.Itoa(i)
		if !aliasCollides(cand, t, extra) {
			return MustParseIdent(cand)
		}
	}
}

func aliasCollides(name string, t *Table, extra []string) bool {
	if slices.Contains(extra, name) {
		return true
	}
	if t == nil {
		return false
	}
	ref := t.Ref()
	if ref.Qualifier().Raw() == name || ref.Name().Raw() == name {
		return true
	}
	_, ok := t.LookupColumn(name)
	return ok
}
