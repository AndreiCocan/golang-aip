package postgres

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/etag"
	"github.com/AndreiCocan/golang-aip/fields"
	corelifecycle "github.com/AndreiCocan/golang-aip/lifecycle"
)

func newBatchSinglePKTable() *Table {
	return MustNewTable(TableConfig{
		Table: "books",
		Columns: []ColumnSpec{
			{FieldPath: "id", Column: "id", Type: TypeText},
			{FieldPath: "title", Column: "title", Type: TypeText},
			{FieldPath: "pages", Column: "pages", Type: TypeInt},
			{FieldPath: "tags", Column: "tags", Kind: KindArray, ElementType: TypeText},
			{FieldPath: "etag", Column: "etag", Type: TypeText},
			{FieldPath: "delete_time", Column: "delete_time", Type: TypeTimestamptz, Nullable: true},
			{FieldPath: "purge_time", Column: "purge_time", Type: TypeTimestamptz, Nullable: true},
			{FieldPath: "updated_at", Column: "updated_at", Type: TypeTimestamptz, Updatable: fields.Set(false)},
		},
		PrimaryKey: []string{"id"},
	})
}

func newBatchCompositePKTable() *Table {
	return MustNewTable(TableConfig{
		Table: "books",
		Columns: []ColumnSpec{
			{FieldPath: "publisher_id", Column: "publisher_id", Type: TypeText},
			{FieldPath: "id", Column: "id", Type: TypeText},
			{FieldPath: "title", Column: "title", Type: TypeText},
			{FieldPath: "etag", Column: "etag", Type: TypeText},
			{FieldPath: "delete_time", Column: "delete_time", Type: TypeTimestamptz, Nullable: true},
		},
		PrimaryKey: []string{"publisher_id", "id"},
	})
}

func TestBindMode(t *testing.T) {
	if !BindArray.Valid() || !BindScalars.Valid() || BindMode(9).Valid() {
		t.Errorf("BindMode.Valid mismatch")
	}
	if BindArray.String() != "ARRAY" || BindScalars.String() != "SCALARS" || BindMode(9).String() != "BIND_MODE(9)" {
		t.Errorf("BindMode.String mismatch")
	}
}

func TestBatchGetAndComposite(t *testing.T) {
	tbl := newBatchSinglePKTable()
	comp := newBatchCompositePKTable()

	t.Run("array_bind_default", func(t *testing.T) {
		c, err := BatchGet(tbl, []string{"b2", "b1"}, BatchGetOptions{
			Columns: []string{"id", "title"},
		})
		if err != nil {
			t.Fatalf("BatchGet: %v", err)
		}
		wantSQL := `SELECT "books"."id", "books"."title" FROM "books" INNER JOIN UNNEST($1::text[]) WITH ORDINALITY AS "_u"("_k0", "_ord") ON "books"."id" = "_u"."_k0" ORDER BY "_u"."_ord" ASC`
		if c.SQL != wantSQL {
			t.Errorf("SQL = %q\nwant  %q", c.SQL, wantSQL)
		}
		if diff := cmp.Diff([]any{[]string{"b2", "b1"}}, c.Args); diff != "" {
			t.Errorf("Args diff (-want +got):\n%s", diff)
		}
		if _, err := c.QuestionSQL(); err != nil {
			t.Errorf("QuestionSQL: %v", err)
		}
	})

	t.Run("scalar_bind", func(t *testing.T) {
		c, err := BatchGet(tbl, []string{"b2", "b1"}, BatchGetOptions{
			BindMode: BindScalars,
			Columns:  []string{"id"},
		})
		if err != nil {
			t.Fatalf("BatchGet(BindScalars): %v", err)
		}
		wantSQL := `SELECT "books"."id" FROM "books" INNER JOIN (VALUES ($1::text, 1), ($2::text, 2)) AS "_u"("_k0", "_ord") ON "books"."id" = "_u"."_k0" ORDER BY "_u"."_ord" ASC`
		if c.SQL != wantSQL {
			t.Errorf("SQL = %q\nwant  %q", c.SQL, wantSQL)
		}
		if diff := cmp.Diff([]any{"b2", "b1"}, c.Args); diff != "" {
			t.Errorf("Args diff (-want +got):\n%s", diff)
		}
	})

	t.Run("composite_array", func(t *testing.T) {
		c, err := comp.BatchGetComposite([][]any{{"p1", "b1"}, {"p1", "b2"}}, BatchGetOptions{
			Columns: []string{"publisher_id", "id", "title"},
		})
		if err != nil {
			t.Fatalf("BatchGetComposite: %v", err)
		}
		wantSQL := `SELECT "books"."publisher_id", "books"."id", "books"."title" FROM "books" INNER JOIN UNNEST($1::text[], $2::text[]) WITH ORDINALITY AS "_u"("_k0", "_k1", "_ord") ON "books"."publisher_id" = "_u"."_k0" AND "books"."id" = "_u"."_k1" ORDER BY "_u"."_ord" ASC`
		if c.SQL != wantSQL {
			t.Errorf("SQL = %q\nwant  %q", c.SQL, wantSQL)
		}
	})
}

func TestBatchCreateAndUpdate(t *testing.T) {
	tbl := newBatchSinglePKTable()
	tag1 := etag.MustParse(`"v1"`)
	tag2 := etag.MustParse(`"v2"`)

	t.Run("create_array_and_conflict", func(t *testing.T) {
		c, err := tbl.BatchCreate([]string{"id", "title", "pages"}, [][]any{
			{"b1", "Dune", 412},
			{"b2", "Foundation", 255},
		}, BatchCreateOptions{
			OnConflictDoNothing: true,
			Returning:           []string{"id"},
		})
		if err != nil {
			t.Fatalf("BatchCreate: %v", err)
		}
		wantSQL := `INSERT INTO "books" ("id", "title", "pages") SELECT "_u"."id", "_u"."title", "_u"."pages" FROM UNNEST($1::text[], $2::text[], $3::integer[]) AS "_u"("id", "title", "pages") ON CONFLICT DO NOTHING RETURNING "id"`
		if c.SQL != wantSQL {
			t.Errorf("SQL = %q\nwant  %q", c.SQL, wantSQL)
		}
	})

	t.Run("create_array_column_requires_scalars", func(t *testing.T) {
		if _, err := tbl.BatchCreate([]string{"id", "tags"}, [][]any{{"b1", []string{"sf"}}}); !errors.Is(err, ErrUnsupportedArrayType) {
			t.Errorf("array column with BindArray err = %v, want ErrUnsupportedArrayType", err)
		}
		c, err := tbl.BatchCreate([]string{"id", "tags"}, [][]any{{"b1", []string{"sf"}}}, BatchCreateOptions{
			BindMode: BindScalars,
		})
		if err != nil {
			t.Fatalf("BatchCreate(BindScalars, array col): %v", err)
		}
		wantSQL := `INSERT INTO "books" ("id", "tags") VALUES ($1, $2)`
		if c.SQL != wantSQL {
			t.Errorf("SQL = %q\nwant  %q", c.SQL, wantSQL)
		}
	})

	t.Run("update_with_etags_and_non_updatable_strip", func(t *testing.T) {
		c, err := tbl.BatchUpdate([]string{"title", "updated_at"}, []BatchUpdateRow{
			{Key: []any{"b1"}, Values: []any{"Dune Messiah", time.Now()}, ETag: tag1, NewETag: tag2},
		}, BatchUpdateOptions{
			RequireETag: true,
			Set:         map[string]any{"pages": 300},
			Returning:   []string{"id", "title"},
		})
		if err != nil {
			t.Fatalf("BatchUpdate: %v", err)
		}
		wantSQL := `WITH "_updated" AS (UPDATE "books" SET "title" = "_u"."_v0", "etag" = "_u"."_new_etag", "pages" = $1 FROM UNNEST($2::text[], $3::text[], $4::text[], $5::text[]) WITH ORDINALITY AS "_u"("_k0", "_v0", "_etag", "_new_etag", "_ord") WHERE "books"."id" = "_u"."_k0" AND "books"."etag" = "_u"."_etag" AND left("_u"."_etag", 2) <> 'W/' RETURNING "books"."id", "books"."title", "_u"."_ord") SELECT "id", "title" FROM "_updated" ORDER BY "_ord" ASC`
		if c.SQL != wantSQL {
			t.Errorf("SQL = %q\nwant  %q", c.SQL, wantSQL)
		}
		if _, err := c.QuestionSQL(); err != nil {
			t.Errorf("QuestionSQL: %v", err)
		}
	})

	t.Run("update_partial_etag_strong_comparison_guard", func(t *testing.T) {
		weakTag := etag.MustNewWeak("v1")
		c, err := tbl.BatchUpdate([]string{"title"}, []BatchUpdateRow{
			{Key: []any{"b1"}, Values: []any{"T1"}, ETag: weakTag},
			{Key: []any{"b2"}, Values: []any{"T2"}},
		})
		if err != nil {
			t.Fatalf("BatchUpdate(partial weak): %v", err)
		}
		wantGuard := `AND ("_u"."_etag" IS NULL OR ("books"."etag" = "_u"."_etag" AND left("_u"."_etag", 2) <> 'W/'))`
		if !strings.Contains(c.SQL, wantGuard) {
			t.Errorf("SQL missing strong-comparison ETag guard:\ngot:  %s\nwant: %s", c.SQL, wantGuard)
		}
	})
}

func TestBatchDeleteSoftDeleteAndLimits(t *testing.T) {
	tbl := newBatchSinglePKTable()
	comp := newBatchCompositePKTable()
	delAt := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	state := corelifecycle.SoftDeleteState{DeleteTime: delAt}
	tag1 := etag.MustParse(`"v1"`)
	tag2 := etag.MustParse(`"v2"`)

	t.Run("delete_array_no_returning", func(t *testing.T) {
		c, err := BatchDelete(tbl, []string{"b1", "b2"})
		if err != nil {
			t.Fatalf("BatchDelete: %v", err)
		}
		wantSQL := `DELETE FROM "books" WHERE "id" = ANY($1::text[])`
		if c.SQL != wantSQL {
			t.Errorf("SQL = %q\nwant  %q", c.SQL, wantSQL)
		}
	})

	t.Run("delete_with_etags_returning", func(t *testing.T) {
		c, err := comp.BatchDeleteWithETags([]BatchDeleteRow{
			{Key: []any{"p1", "b1"}, ETag: tag1},
		}, BatchDeleteOptions{
			RequireETag: true,
			Returning:   []string{"id"},
		})
		if err != nil {
			t.Fatalf("BatchDeleteWithETags: %v", err)
		}
		wantSQL := `WITH "_deleted" AS (DELETE FROM "books" USING UNNEST($1::text[], $2::text[], $3::text[]) WITH ORDINALITY AS "_u"("_k0", "_k1", "_etag", "_ord") WHERE "books"."publisher_id" = "_u"."_k0" AND "books"."id" = "_u"."_k1" AND "books"."etag" = "_u"."_etag" AND left("_u"."_etag", 2) <> 'W/' RETURNING "books"."id", "_u"."_ord") SELECT "id" FROM "_deleted" ORDER BY "_ord" ASC`
		if c.SQL != wantSQL {
			t.Errorf("SQL = %q\nwant  %q", c.SQL, wantSQL)
		}
	})

	t.Run("soft_delete_single_and_with_etags", func(t *testing.T) {
		c, err := BatchSoftDelete(tbl, []string{"b1", "b2"}, state)
		if err != nil {
			t.Fatalf("BatchSoftDelete: %v", err)
		}
		wantSQL := `UPDATE "books" SET "delete_time" = $1, "purge_time" = NULL WHERE "id" = ANY($2::text[]) AND "delete_time" IS NULL`
		if c.SQL != wantSQL {
			t.Errorf("SQL = %q\nwant  %q", c.SQL, wantSQL)
		}

		withETags, err := tbl.BatchSoftDeleteWithETags([]BatchSoftDeleteRow{
			{Key: []any{"b1"}, ETag: tag1, NewETag: tag2},
		}, state, BatchSoftDeleteOptions{
			RequireETag: true,
			Returning:   []string{"id"},
		})
		if err != nil {
			t.Fatalf("BatchSoftDeleteWithETags: %v", err)
		}
		if _, err := withETags.QuestionSQL(); err != nil {
			t.Errorf("QuestionSQL: %v", err)
		}
		if !strings.Contains(withETags.SQL, `AND "books"."etag" = "_u"."_etag" AND left("_u"."_etag", 2) <> 'W/'`) {
			t.Errorf("BatchSoftDeleteWithETags SQL missing strong-comparison ETag guard: %s", withETags.SQL)
		}
	})

	t.Run("composite_delete_and_soft_delete", func(t *testing.T) {
		if _, err := comp.BatchDeleteComposite([][]any{{"p1", "b1"}}); err != nil {
			t.Errorf("BatchDeleteComposite: %v", err)
		}
		if _, err := comp.BatchSoftDeleteComposite([][]any{{"p1", "b1"}}, state); err != nil {
			t.Errorf("BatchSoftDeleteComposite: %v", err)
		}
	})

	t.Run("batch_limits_and_param_budget_unconditional", func(t *testing.T) {
		if _, err := BatchGet(tbl, []string{}); !errors.Is(err, ErrEmptyBatch) {
			t.Errorf("empty BatchGet err = %v, want ErrEmptyBatch", err)
		}
		if _, err := BatchGet(tbl, []string{"b1", "b2"}, BatchGetOptions{MaxBatchSize: 1}); !errors.Is(err, ErrBatchTooLarge) {
			t.Errorf("oversize BatchGet err = %v, want ErrBatchTooLarge", err)
		}
		if _, err := BatchGet(tbl, []string{"b1"}, BatchGetOptions{
			MaxBatchSize:        10,
			DisableMaxBatchSize: true,
		}); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("conflicting max batch options err = %v, want ErrInvalidOption", err)
		}
		if _, err := BatchGet(tbl, []string{"b1", "b2"}, BatchGetOptions{
			BindMode:            BindScalars,
			DisableMaxBatchSize: true,
			Offset:              MaxBatchParams,
		}); !errors.Is(err, ErrTooManyParams) {
			t.Errorf("over 65535 params with DisableMaxBatchSize err = %v, want ErrTooManyParams", err)
		}
		if _, err := BatchDelete(tbl, []string{"b1"}, BatchDeleteOptions{RequireETag: true}); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("RequireETag on BatchDelete err = %v, want ErrInvalidOption", err)
		}
		if _, err := BatchSoftDelete(tbl, []string{"b1"}, state, BatchSoftDeleteOptions{RequireETag: true}); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("RequireETag on BatchSoftDelete err = %v, want ErrInvalidOption", err)
		}
	})
}

func BenchmarkBatchGet(b *testing.B) {
	tbl := newBatchSinglePKTable()
	keys := make([]string, 50)
	for i := range keys {
		keys[i] = "b"
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := BatchGet(tbl, keys); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkBatchUpdate(b *testing.B) {
	tbl := newBatchSinglePKTable()
	rows := []BatchUpdateRow{
		{Key: []any{"b1"}, Values: []any{"T1", 100}},
		{Key: []any{"b2"}, Values: []any{"T2", 200}},
		{Key: []any{"b3"}, Values: []any{"T3", 300}},
	}
	fieldsToUpdate := []string{"title", "pages"}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := tbl.BatchUpdate(fieldsToUpdate, rows); err != nil {
			b.Fatal(err)
		}
	}
}
