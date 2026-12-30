package postgres

import (
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/fields"
	"github.com/AndreiCocan/golang-aip/filtering"
	"github.com/AndreiCocan/golang-aip/ordering"
	"github.com/AndreiCocan/golang-aip/resourcename"
)

func newBooksResourceNameTable() (*Table, *filtering.Schema) {
	pat := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	parentPat := resourcename.MustCompile("publishers/{publisher}")
	uuidPat := resourcename.MustCompile("tenants/{tenant}/items/{item}")

	tbl := MustNewTable(TableConfig{
		Table: "books",
		Columns: []ColumnSpec{
			{FieldPath: "publisher_id", Column: "publisher_id", Type: TypeText},
			{FieldPath: "book_id", Column: "book_id", Type: TypeText},
			{FieldPath: "tenant_id", Column: "tenant_id", Type: TypeUUID, Nullable: true},
			{FieldPath: "item_num", Column: "item_num", Type: TypeBigInt, Nullable: true},
			{FieldPath: "title", Column: "title", Type: TypeText},
		},
		PrimaryKey: []string{"publisher_id", "book_id"},
		ResourceNames: []ResourceName{
			{
				FieldPath: "name",
				Pattern:   pat,
				Columns:   map[string]string{"publisher": "publisher_id", "book": "book_id"},
			},
			{
				FieldPath: "parent",
				Pattern:   parentPat,
				Columns:   map[string]string{"publisher": "publisher_id"},
			},
			{
				FieldPath: "ref",
				Pattern:   uuidPat,
				Columns:   map[string]string{"tenant": "tenant_id", "item": "item_num"},
			},
		},
	})
	fs := filtering.MustNewSchema([]filtering.FieldSpec{
		{Name: "name", Type: filtering.StringType()},
		{Name: "parent", Type: filtering.StringType()},
		{Name: "ref", Type: filtering.StringType()},
		{Name: "title", Type: filtering.StringType()},
	})
	return tbl, fs
}

func TestResourceNameFilterCompilation(t *testing.T) {
	tbl, fs := newBooksResourceNameTable()

	cases := []struct {
		name     string
		expr     string
		opt      FilterOptions
		wantSQL  string
		wantArgs []any
		wantErr  error
	}{
		{
			name:     "composite_equals",
			expr:     `name = "publishers/acme/books/dune"`,
			wantSQL:  `("publisher_id" = $1 AND "book_id" = $2)`,
			wantArgs: []any{"acme", "dune"},
		},
		{
			name:     "single_var_equals",
			expr:     `parent = "publishers/acme"`,
			wantSQL:  `"publisher_id" = $1`,
			wantArgs: []any{"acme"},
		},
		{
			name:    "impossible_pattern_equals_compiles_false",
			expr:    `name = "not-a-valid-resource-name"`,
			wantSQL: `FALSE`,
		},
		{
			name:    "impossible_uuid_cast_compiles_false",
			expr:    `ref = "tenants/not-a-uuid/items/123"`,
			wantSQL: `FALSE`,
		},
		{
			name:    "impossible_bigint_cast_compiles_false",
			expr:    `ref = "tenants/550e8400-e29b-41d4-a716-446655440000/items/abc"`,
			wantSQL: `FALSE`,
		},
		{
			name:     "valid_typed_uuid_and_bigint",
			expr:     `ref = "tenants/550e8400-e29b-41d4-a716-446655440000/items/42"`,
			wantSQL:  `("tenant_id" = $1::uuid AND "item_num" = $2)`,
			wantArgs: []any{"550e8400-e29b-41d4-a716-446655440000", int64(42)},
		},
		{
			name:     "composite_not_equals_non_null",
			expr:     `name != "publishers/acme/books/dune"`,
			wantSQL:  `("publisher_id" <> $1 OR "book_id" <> $2)`,
			wantArgs: []any{"acme", "dune"},
		},
		{
			name:     "composite_not_equals_nullable_null_safe",
			expr:     `ref != "tenants/550e8400-e29b-41d4-a716-446655440000/items/42"`,
			wantSQL:  `("tenant_id" IS DISTINCT FROM $1::uuid OR "item_num" IS DISTINCT FROM $2)`,
			wantArgs: []any{"550e8400-e29b-41d4-a716-446655440000", int64(42)},
		},
		{
			name:    "impossible_not_equals_null_safe_true",
			expr:    `ref != "tenants/bad-uuid/items/1"`,
			wantSQL: `TRUE`,
		},
		{
			name:    "impossible_not_equals_opt_out_nullable",
			expr:    `ref != "tenants/bad-uuid/items/1"`,
			opt:     FilterOptions{DisableNullSafeNotEquals: true},
			wantSQL: `("tenant_id" IS NOT NULL AND "item_num" IS NOT NULL)`,
		},
		{
			name:     "range_tuple_comparison",
			expr:     `name > "publishers/acme/books/dune"`,
			wantSQL:  `("publisher_id", "book_id") > ($1, $2)`,
			wantArgs: []any{"acme", "dune"},
		},
		{
			name:    "range_invalid_literal_errors",
			expr:    `name > "bad-name"`,
			wantErr: ErrInvalidValue,
		},
		{
			name:    "null_equals",
			expr:    `ref = null`,
			wantSQL: `("tenant_id" IS NULL OR "item_num" IS NULL)`,
		},
		{
			name:    "null_not_equals",
			expr:    `ref != null`,
			wantSQL: `("tenant_id" IS NOT NULL AND "item_num" IS NOT NULL)`,
		},
		{
			name:    "presence_has_star",
			expr:    `ref:*`,
			wantSQL: `("tenant_id" IS NOT NULL AND "item_num" IS NOT NULL)`,
		},
		{
			name:     "prefix_wildcard_parent_exact",
			expr:     `name = "publishers/acme/books/*"`,
			wantSQL:  `"publisher_id" = $1`,
			wantArgs: []any{"acme"},
		},
		{
			name:     "prefix_wildcard_book_like",
			expr:     `name = "publishers/acme/books/du*"`,
			wantSQL:  `("publisher_id" = $1 AND "book_id" LIKE $2 ESCAPE '\')`,
			wantArgs: []any{"acme", "du%"},
		},
		{
			name:     "prefix_wildcard_publisher_like",
			expr:     `name = "publishers/ac*"`,
			wantSQL:  `"publisher_id" LIKE $1 ESCAPE '\'`,
			wantArgs: []any{"ac%"},
		},
		{
			name:    "prefix_wildcard_static_prefix_all",
			expr:    `name = "publishers/*"`,
			wantSQL: `TRUE`,
		},
		{
			name:    "prefix_wildcard_impossible_static",
			expr:    `name = "authors/acme/*"`,
			wantSQL: `FALSE`,
		},
		{
			name:    "suffix_wildcard_unsupported",
			expr:    `name = "*books/dune"`,
			wantErr: ErrUnsupportedOperator,
		},
		{
			name:     "or_collapse_composite_tuple_in",
			expr:     `name = "publishers/p1/books/b1" OR name = "publishers/p2/books/b2"`,
			wantSQL:  `("publisher_id", "book_id") IN (($1, $2), ($3, $4))`,
			wantArgs: []any{"p1", "b1", "p2", "b2"},
		},
		{
			name:     "or_collapse_single_var_in",
			expr:     `parent = "publishers/p1" OR parent = "publishers/p2"`,
			wantSQL:  `"publisher_id" IN ($1, $2)`,
			wantArgs: []any{"p1", "p2"},
		},
		{
			name:     "or_collapse_drops_impossible_literals",
			expr:     `name = "bad" OR name = "publishers/p1/books/b1"`,
			wantSQL:  `("publisher_id" = $1 AND "book_id" = $2)`,
			wantArgs: []any{"p1", "b1"},
		},
		{
			name:    "or_collapse_all_impossible_false",
			expr:    `name = "bad1" OR name = "bad2"`,
			wantSQL: `FALSE`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tbl.FilterString(fs, tc.expr, tc.opt)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Errorf("FilterString(%q) err = %v, want %v", tc.expr, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("FilterString(%q) err = %v", tc.expr, err)
			}
			if got.SQL != tc.wantSQL {
				t.Errorf("SQL = %q, want %q", got.SQL, tc.wantSQL)
			}
			if diff := cmp.Diff(tc.wantArgs, got.Args); diff != "" {
				t.Errorf("Args diff (-want +got):\n%s", diff)
			}
		})
	}
}

func TestResourceNameOrderAndSelectExpansion(t *testing.T) {
	tbl, _ := newBooksResourceNameTable()

	ord, err := tbl.OrderRaw(ordering.MustParse("name desc"))
	if err != nil {
		t.Fatalf("OrderRaw(name desc) err = %v", err)
	}
	if ord.Clause().SQL != `ORDER BY "publisher_id" DESC, "book_id" DESC` {
		t.Errorf("OrderRaw SQL = %q", ord.Clause().SQL)
	}
	if !ord.CanUseTupleSeek() || ord.Len() != 2 {
		t.Errorf("CanUseTupleSeek=%v Len=%d", ord.CanUseTupleSeek(), ord.Len())
	}

	fSchema := fields.MustNewSchema([]fields.FieldSpec{
		{Name: "name", Kind: fields.KindScalar},
		{Name: "title", Kind: fields.KindScalar},
	})
	rp, err := fSchema.ResolveRead(fields.MustParse("name,title"))
	if err != nil {
		t.Fatalf("ResolveRead: %v", err)
	}
	sel, err := tbl.SelectColumns(rp)
	if err != nil {
		t.Fatalf("SelectColumns: %v", err)
	}
	if sel.Clause.SQL != `"publisher_id", "book_id", "title"` {
		t.Errorf("SelectColumns SQL = %q", sel.Clause.SQL)
	}
}

func TestResourceNameValidationErrors(t *testing.T) {
	pat := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	baseCols := []ColumnSpec{
		{FieldPath: "publisher_id", Column: "publisher_id", Type: TypeText},
		{FieldPath: "book_id", Column: "book_id", Type: TypeText},
		{FieldPath: "tags", Column: "tags", Kind: KindArray, ElementType: TypeText},
		{FieldPath: "expr_col", Type: TypeText, Expression: "'x'"},
	}

	bad := []ResourceName{
		{FieldPath: "name", Pattern: nil, Columns: map[string]string{}},
		{FieldPath: "name", Pattern: pat, Columns: map[string]string{"publisher": "publisher_id"}},
		{FieldPath: "name", Pattern: pat, Columns: map[string]string{"publisher": "publisher_id", "book": "missing"}},
		{FieldPath: "name", Pattern: pat, Columns: map[string]string{"publisher": "publisher_id", "book": "tags"}},
		{FieldPath: "name", Pattern: pat, Columns: map[string]string{"publisher": "publisher_id", "book": "expr_col"}},
		{FieldPath: "name", Pattern: pat, Columns: map[string]string{"publisher": "publisher_id", "book": "publisher_id"}},
		{FieldPath: "publisher_id", Pattern: pat, Columns: map[string]string{"publisher": "publisher_id", "book": "book_id"}},
		{FieldPath: "name", Pattern: pat, Columns: map[string]string{"publisher": "publisher_id", "book": "book_id"}, ParseOptions: resourcename.ParseOptions{AllowWildcards: true}},
	}
	for i, rn := range bad {
		if _, err := NewTable(TableConfig{Table: "books", Columns: baseCols, ResourceNames: []ResourceName{rn}}); err == nil {
			t.Errorf("case %d: expected NewTable error for invalid ResourceName %+v", i, rn)
		}
	}
}

func BenchmarkResourceNameFilter(b *testing.B) {
	tbl, fs := newBooksResourceNameTable()
	prog := fs.MustParse(`name = "publishers/acme/books/dune" OR name = "publishers/acme/books/foundation"`)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := tbl.Filter(prog); err != nil {
			b.Fatal(err)
		}
	}
}
