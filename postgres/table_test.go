package postgres

import (
	"errors"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/fields"
	"github.com/AndreiCocan/golang-aip/filtering"
	"github.com/AndreiCocan/golang-aip/ordering"
	"github.com/AndreiCocan/golang-aip/resourcename"
)

func TestNewTableDefaultsAndLookup(t *testing.T) {
	tbl := MustNewTable(TableConfig{
		PGSchema: "library",
		Table:    "books",
		Alias:    "b",
		Columns: []ColumnSpec{
			{FieldPath: "publisher_id", Column: "publisher_id", Type: TypeText, Behavior: fields.BehaviorImmutable},
			{FieldPath: "book_id", Column: "book_id", Type: TypeText, Behavior: fields.BehaviorIdentifier},
			{FieldPath: "title", Column: "title", Kind: KindTrigram, Index: IndexGIN},
			{FieldPath: "tags", Column: "tags", Kind: KindArray, ElementType: TypeText},
			{FieldPath: "labels", Column: "labels", Kind: KindJSONB, Nullable: true},
			{FieldPath: "search", Column: "search_vec", Kind: KindTSVector, TSConfig: "english", TSQueryMode: TSQueryPhrase},
			{FieldPath: "embedding", Column: "embedding", Kind: KindCustom, Type: MustParsePGType("vector(4)")},
			{FieldPath: "display", Type: TypeText, Expression: `lower("b"."title")`},
			{FieldPath: "secret", Column: "secret", Type: TypeText, Behavior: fields.BehaviorInputOnly},
			{FieldPath: "etag", Column: "etag", Type: TypeText},
		},
		PrimaryKey: []string{"publisher_id", "book_id"},
		ResourceNames: []ResourceName{
			{
				FieldPath: "name",
				Pattern:   resourcename.MustCompile("publishers/{publisher}/books/{book}"),
				Columns:   map[string]string{"publisher": "publisher_id", "book": "book_id"},
			},
		},
	})

	if tbl.Ref().FromSQL() != `"library"."books" AS "b"` {
		t.Errorf("Ref().FromSQL() = %q", tbl.Ref().FromSQL())
	}
	if tbl.Len() != 10 {
		t.Errorf("Len() = %d, want 10", tbl.Len())
	}
	if !tbl.HasPrimaryKey() || tbl.PrimaryKeyLen() != 2 {
		t.Errorf("PrimaryKey = (%v, %d), want (true, 2)", tbl.HasPrimaryKey(), tbl.PrimaryKeyLen())
	}
	if !tbl.HasTieBreaker() || tbl.TieBreakerLen() != 2 {
		t.Errorf("TieBreaker fallback = (%v, %d), want (true, 2)", tbl.HasTieBreaker(), tbl.TieBreakerLen())
	}
	if tbl.ETagColumn() == nil || tbl.ETagColumn().FieldPath() != "etag" || tbl.ETagColumn().Updatable() {
		t.Errorf("ETagColumn = %+v, want non-updatable etag", tbl.ETagColumn())
	}

	titleCol, ok := tbl.Lookup("title")
	if !ok || !tbl.Owns(titleCol) || titleCol.SQL() != `"b"."title"` || titleCol.BareSQL() != `"title"` {
		t.Errorf("titleCol = (%+v, %v)", titleCol, ok)
	}
	if col, ok := tbl.LookupColumn("search_vec"); !ok || col.TSConfig() != "english" || col.TSQueryMode() != TSQueryPhrase {
		t.Errorf("LookupColumn(search_vec) = (%+v, %v)", col, ok)
	}
	if col, rem, ok := tbl.ResolveField("labels.env.tier"); !ok || col.FieldPath() != "labels" || rem != "env.tier" {
		t.Errorf("ResolveField(labels.env.tier) = (%v, %q, %v)", col, rem, ok)
	}
	if _, _, ok := tbl.ResolveField("title.sub"); ok {
		t.Errorf("ResolveField on non-JSONB should fail")
	}

	secretCol, _ := tbl.Lookup("secret")
	if secretCol.Selectable() || secretCol.Filterable() || secretCol.Sortable() || !secretCol.Updatable() {
		t.Errorf("InputOnly defaults wrong: sel=%v filt=%v sort=%v upd=%v", secretCol.Selectable(), secretCol.Filterable(), secretCol.Sortable(), secretCol.Updatable())
	}

	globalCols := make([]string, 0)
	for c := range tbl.GlobalSearchColumns() {
		globalCols = append(globalCols, c.FieldPath())
	}
	if diff := cmp.Diff([]string{"title", "search"}, globalCols); diff != "" {
		t.Errorf("GlobalSearchColumns diff (-want +got):\n%s", diff)
	}

	var nilTbl *Table
	if nilTbl.Len() != 0 || nilTbl.HasPrimaryKey() || nilTbl.HasTieBreaker() || nilTbl.ETagColumn() != nil || nilTbl.Owns(titleCol) {
		t.Errorf("nil Table safety failed")
	}
	if got := slices.Collect(nilTbl.Columns()); len(got) != 0 {
		t.Errorf("nil Table Columns() = %v", got)
	}
}

func TestNewTableValidationErrors(t *testing.T) {
	cases := []struct {
		name    string
		cfg     TableConfig
		wantErr error
	}{
		{
			name:    "empty_table_name",
			cfg:     TableConfig{Columns: []ColumnSpec{{FieldPath: "id", Column: "id", Type: TypeText}}},
			wantErr: ErrInvalidTable,
		},
		{
			name:    "no_columns",
			cfg:     TableConfig{Table: "books"},
			wantErr: ErrInvalidTable,
		},
		{
			name: "duplicate_field",
			cfg: TableConfig{
				Table: "books",
				Columns: []ColumnSpec{
					{FieldPath: "id", Column: "id1", Type: TypeText},
					{FieldPath: "id", Column: "id2", Type: TypeText},
				},
			},
			wantErr: ErrDuplicateField,
		},
		{
			name: "duplicate_column",
			cfg: TableConfig{
				Table: "books",
				Columns: []ColumnSpec{
					{FieldPath: "a", Column: "same", Type: TypeText},
					{FieldPath: "b", Column: "same", Type: TypeText},
				},
			},
			wantErr: ErrDuplicateColumn,
		},
		{
			name: "scalar_array_type",
			cfg: TableConfig{
				Table:   "books",
				Columns: []ColumnSpec{{FieldPath: "tags", Column: "tags", Type: TypeText.ArrayType()}},
			},
			wantErr: ErrInvalidColumn,
		},
		{
			name: "expr_updatable",
			cfg: TableConfig{
				Table: "books",
				Columns: []ColumnSpec{
					{FieldPath: "x", Type: TypeText, Expression: "'a'", Updatable: fields.Set(true)},
				},
			},
			wantErr: ErrInvalidColumn,
		},
		{
			name: "expr_with_placeholder",
			cfg: TableConfig{
				Table: "books",
				Columns: []ColumnSpec{
					{FieldPath: "x", Type: TypeText, Expression: "coalesce(a, $1)"},
				},
			},
			wantErr: ErrInvalidColumn,
		},
		{
			name: "expr_with_semicolon",
			cfg: TableConfig{
				Table: "books",
				Columns: []ColumnSpec{
					{FieldPath: "x", Type: TypeText, Expression: "1; DROP TABLE books"},
				},
			},
			wantErr: ErrInvalidColumn,
		},
		{
			name: "expr_unbalanced_parens",
			cfg: TableConfig{
				Table: "books",
				Columns: []ColumnSpec{
					{FieldPath: "x", Type: TypeText, Expression: "lower(title"},
				},
			},
			wantErr: ErrInvalidColumn,
		},
		{
			name: "expr_unbalanced_brackets",
			cfg: TableConfig{
				Table: "books",
				Columns: []ColumnSpec{
					{FieldPath: "x", Type: TypeText, Expression: "tags[1"},
				},
			},
			wantErr: ErrInvalidColumn,
		},
		{
			name: "expr_top_level_comma",
			cfg: TableConfig{
				Table: "books",
				Columns: []ColumnSpec{
					{FieldPath: "x", Type: TypeText, Expression: "a, b"},
				},
			},
			wantErr: ErrInvalidColumn,
		},
		{
			name: "disable_etag_and_etag_field",
			cfg: TableConfig{
				Table:       "books",
				Columns:     []ColumnSpec{{FieldPath: "etag", Column: "etag", Type: TypeText}},
				DisableETag: true,
				ETagField:   "etag",
			},
			wantErr: ErrInvalidOption,
		},
		{
			name: "pk_expression",
			cfg: TableConfig{
				Table:      "books",
				Columns:    []ColumnSpec{{FieldPath: "id", Type: TypeText, Expression: "'1'"}},
				PrimaryKey: []string{"id"},
			},
			wantErr: ErrInvalidTable,
		},
		{
			name: "tiebreaker_unsortable",
			cfg: TableConfig{
				Table:      "books",
				Columns:    []ColumnSpec{{FieldPath: "tags", Column: "tags", Kind: KindArray, ElementType: TypeText}},
				TieBreaker: []string{"tags"},
			},
			wantErr: ErrInvalidTable,
		},
		{
			name: "tsconfig_on_scalar",
			cfg: TableConfig{
				Table:   "books",
				Columns: []ColumnSpec{{FieldPath: "a", Column: "a", Type: TypeText, TSConfig: "english"}},
			},
			wantErr: ErrInvalidColumn,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewTable(tc.cfg); !errors.Is(err, tc.wantErr) {
				t.Errorf("NewTable err = %v, want %v", err, tc.wantErr)
			}
		})
	}
	assertPanics(t, func() { MustNewTable(TableConfig{}) })
}

func TestValidateFilterAndValidateOrder(t *testing.T) {
	tbl := MustNewTable(TableConfig{
		Table: "books",
		Columns: []ColumnSpec{
			{FieldPath: "publisher_id", Column: "publisher_id", Type: TypeText},
			{FieldPath: "book_id", Column: "book_id", Type: TypeText},
			{FieldPath: "title", Column: "title", Kind: KindTrigram},
			{FieldPath: "labels", Column: "labels", Kind: KindJSONB},
			{FieldPath: "secret", Column: "secret", Type: TypeText, Behavior: fields.BehaviorInputOnly},
			{FieldPath: "tags", Column: "tags", Kind: KindArray, ElementType: TypeText},
		},
		PrimaryKey: []string{"publisher_id", "book_id"},
		ResourceNames: []ResourceName{
			{
				FieldPath: "name",
				Pattern:   resourcename.MustCompile("publishers/{publisher}/books/{book}"),
				Columns:   map[string]string{"publisher": "publisher_id", "book": "book_id"},
			},
		},
	})

	goodFS := filtering.MustNewSchema([]filtering.FieldSpec{
		{Name: "name", Type: filtering.StringType()},
		{Name: "title", Type: filtering.StringType()},
		{Name: "labels", Type: filtering.MapType(filtering.TypeString, filtering.StringType())},
		{Name: "tags", Type: filtering.RepeatedType(filtering.StringType())},
	}, filtering.SchemaOptions{GlobalFields: []string{"title"}})
	if err := tbl.ValidateFilter(goodFS); err != nil {
		t.Errorf("ValidateFilter(good) err = %v", err)
	}

	driftFS := filtering.MustNewSchema([]filtering.FieldSpec{
		{Name: "name", Type: filtering.Int64Type()},
		{Name: "missing_field", Type: filtering.StringType()},
		{Name: "secret", Type: filtering.StringType()},
		{Name: "tags", Type: filtering.RepeatedType(filtering.StringType())},
	}, filtering.SchemaOptions{GlobalFields: []string{"tags"}})
	if err := tbl.ValidateFilter(driftFS); !errors.Is(err, ErrSchemaDrift) {
		t.Errorf("ValidateFilter(drift) err = %v, want ErrSchemaDrift", err)
	}

	goodOS := ordering.MustNewSchema(ordering.SchemaConfig{
		Fields: ordering.Paths("name", "title", "publisher_id", "book_id"),
	})
	if err := tbl.ValidateOrder(goodOS); err != nil {
		t.Errorf("ValidateOrder(good) err = %v", err)
	}

	driftOS := ordering.MustNewSchema(ordering.SchemaConfig{
		Fields: ordering.Paths("tags", "missing_order"),
	})
	if err := tbl.ValidateOrder(driftOS); !errors.Is(err, ErrSchemaDrift) {
		t.Errorf("ValidateOrder(drift) err = %v, want ErrSchemaDrift", err)
	}

	if err := (*Table)(nil).ValidateFilter(goodFS); !errors.Is(err, ErrInvalidTable) {
		t.Errorf("nil ValidateFilter err = %v, want ErrInvalidTable", err)
	}
	if err := tbl.ValidateFilter(nil); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("ValidateFilter(nil) err = %v, want ErrInvalidOption", err)
	}
	if err := (*Table)(nil).ValidateOrder(goodOS); !errors.Is(err, ErrInvalidTable) {
		t.Errorf("nil ValidateOrder err = %v, want ErrInvalidTable", err)
	}
	if err := tbl.ValidateOrder(nil); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("ValidateOrder(nil) err = %v, want ErrInvalidOption", err)
	}
}

func TestEnumStringAndValid(t *testing.T) {
	for _, k := range []ColumnKind{KindScalar, KindArray, KindJSONB, KindTSVector, KindTrigram, KindCustom} {
		if !k.Valid() || k.String() == "" {
			t.Errorf("ColumnKind(%d) invalid", k)
		}
	}
	if ColumnKind(99).Valid() || ColumnKind(99).String() != "COLUMN_KIND(99)" {
		t.Errorf("ColumnKind(99) = %q", ColumnKind(99).String())
	}
	for _, m := range []TSQueryMode{TSQueryWebsearch, TSQueryPlain, TSQueryPhrase} {
		if !m.Valid() || m.String() == "" {
			t.Errorf("TSQueryMode(%d) invalid", m)
		}
	}
	if TSQueryMode(9).Valid() || TSQueryMode(9).String() != "TSQUERY_MODE(9)" {
		t.Errorf("TSQueryMode(9) = %q", TSQueryMode(9).String())
	}
	for _, idx := range []IndexKind{IndexNone, IndexBTree, IndexHash, IndexGIN, IndexGINJSONBPathOps, IndexGiST, IndexBRIN, IndexHNSW, IndexIVFFlat} {
		if !idx.Valid() || idx.String() == "" {
			t.Errorf("IndexKind(%d) invalid", idx)
		}
	}
	if IndexKind(99).Valid() || IndexKind(99).String() != "INDEX_KIND(99)" {
		t.Errorf("IndexKind(99) = %q", IndexKind(99).String())
	}
}

func BenchmarkTableLookupAndResolve(b *testing.B) {
	tbl := MustNewTable(TableConfig{
		Table: "books",
		Columns: []ColumnSpec{
			{FieldPath: "publisher_id", Column: "publisher_id", Type: TypeText},
			{FieldPath: "book_id", Column: "book_id", Type: TypeText},
			{FieldPath: "title", Column: "title", Kind: KindTrigram},
			{FieldPath: "labels", Column: "labels", Kind: KindJSONB},
			{FieldPath: "price", Column: "price", Type: TypeNumeric},
			{FieldPath: "created_at", Column: "created_at", Type: TypeTimestamptz},
		},
		PrimaryKey: []string{"publisher_id", "book_id"},
	})
	b.ReportAllocs()
	for b.Loop() {
		if _, _, ok := tbl.ResolveField("labels.env.tier"); !ok {
			b.Fatal("expected match")
		}
	}
}
