package postgres

import (
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/ordering"
	"github.com/AndreiCocan/golang-aip/pagination"
)

func newPaginateTestTable() *Table {
	return MustNewTable(TableConfig{
		PGSchema: "library",
		Table:    "books",
		Columns: []ColumnSpec{
			{FieldPath: "id", Column: "id", Type: TypeText},
			{FieldPath: "priority", Column: "priority", Type: TypeInt},
			{FieldPath: "rank", Column: "rank", Type: TypeInt, Nullable: true},
			{FieldPath: "created_at", Column: "created_at", Type: TypeTimestamptz},
		},
		PrimaryKey: []string{"id"},
	})
}

func TestPaginateTupleFactoredAndQuestionSQL(t *testing.T) {
	tbl := newPaginateTestTable()
	base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	t.Run("tuple_seek_uniform_desc", func(t *testing.T) {
		ord, err := tbl.OrderRaw(ordering.MustParse("created_at desc"))
		if err != nil {
			t.Fatalf("OrderRaw: %v", err)
		}
		pq, err := tbl.Paginate(ord, pagination.Resolved{
			PageSize: 20,
			Cursor: pagination.Cursor{
				Keys: []pagination.KeyValue{
					pagination.TimeKey(base),
					pagination.StringKey("b-10"),
				},
			},
		}, PaginateOptions{Offset: 3})
		if err != nil {
			t.Fatalf("Paginate: %v", err)
		}
		if !pq.HasSeek() || !pq.UsesTupleSeek() || pq.UsesOffset() || !pq.Lookahead() {
			t.Errorf("flags = (seek=%v, tuple=%v, offset=%v, lookahead=%v)", pq.HasSeek(), pq.UsesTupleSeek(), pq.UsesOffset(), pq.Lookahead())
		}
		if pq.Seek().SQL != `("created_at", "id") < ($3, $4)` {
			t.Errorf("Seek SQL = %q", pq.Seek().SQL)
		}
		if pq.Limit().SQL != `LIMIT $5` || pq.FetchLimit() != 21 || pq.NextOffset() != 6 {
			t.Errorf("Limit = (%q, %d, next=%d)", pq.Limit().SQL, pq.FetchLimit(), pq.NextOffset())
		}
		if pq.Tail().SQL != `ORDER BY "created_at" DESC, "id" DESC LIMIT $5` {
			t.Errorf("Tail SQL = %q", pq.Tail().SQL)
		}
	})

	t.Run("factored_seek_1to1_question_sql_safe", func(t *testing.T) {
		ord, err := tbl.OrderRaw(ordering.MustParse("priority desc"), OrderOptions{
			PreserveTieBreakerDirection: true,
		})
		if err != nil {
			t.Fatalf("OrderRaw: %v", err)
		}
		seek, err := CursorWhere(ord, pagination.Cursor{
			Keys: []pagination.KeyValue{
				pagination.Int64Key(5),
				pagination.StringKey("b-1"),
			},
		})
		if err != nil {
			t.Fatalf("CursorWhere: %v", err)
		}
		wantSQL := `"priority" <= $1 AND ("priority" < $2 OR "id" > $3)`
		if seek.SQL != wantSQL {
			t.Errorf("Seek SQL = %q, want %q", seek.SQL, wantSQL)
		}
		if diff := cmp.Diff([]any{int64(5), int64(5), "b-1"}, seek.Args); diff != "" {
			t.Errorf("Seek Args diff (-want +got):\n%s", diff)
		}
		qSQL, err := seek.QuestionSQL()
		if err != nil {
			t.Fatalf("QuestionSQL() failed on factored seek: %v", err)
		}
		if qSQL != `"priority" <= ? AND ("priority" < ? OR "id" > ?)` {
			t.Errorf("QuestionSQL = %q", qSQL)
		}
	})

	t.Run("nullable_nulls_last_and_null_cursor_1to1", func(t *testing.T) {
		os := ordering.MustNewSchema(ordering.SchemaConfig{
			Fields: []ordering.FieldSpec{
				{Path: "rank", Type: ordering.TypeInt64, Nulls: ordering.NullsLast},
				{Path: "id", Type: ordering.TypeString},
			},
			TieBreaker: "id",
		})
		ord, err := tbl.Order(os.MustParse("rank desc"))
		if err != nil {
			t.Fatalf("Order: %v", err)
		}
		nonNullSeek, err := CursorWhere(ord, pagination.Cursor{
			Keys: []pagination.KeyValue{pagination.Int64Key(10), pagination.StringKey("b-1")},
		})
		if err != nil {
			t.Fatalf("CursorWhere(non-null): %v", err)
		}
		if _, err := nonNullSeek.QuestionSQL(); err != nil {
			t.Errorf("QuestionSQL(nullable non-null) err = %v", err)
		}
		nullSeek, err := CursorWhere(ord, pagination.Cursor{
			Keys: []pagination.KeyValue{pagination.NullKey(), pagination.StringKey("b-1")},
		})
		if err != nil {
			t.Fatalf("CursorWhere(null): %v", err)
		}
		if nullSeek.SQL != `"rank" IS NULL AND "id" > $1` {
			t.Errorf("nullSeek SQL = %q", nullSeek.SQL)
		}
	})
}

func TestBuildPageForwardsFingerprint(t *testing.T) {
	tbl := newPaginateTestTable()
	pager := pagination.MustNewPager(
		pagination.MustNewHMACSHA256([]byte("0123456789abcdef0123456789abcdef")),
		pagination.PagerConfig{DefaultPageSize: 2, MaxPageSize: 10},
	)
	ord, err := tbl.OrderRaw(ordering.MustParse("id"))
	if err != nil {
		t.Fatalf("OrderRaw: %v", err)
	}

	fp := pagination.NewFingerprint("books", "filter=active", "order=id")
	res, err := pager.Parse(pagination.Request{PageSize: 2}, pagination.TokenOptions{Fingerprint: fp})
	if err != nil {
		t.Fatalf("pager.Parse: %v", err)
	}
	pq, err := tbl.Paginate(ord, res)
	if err != nil {
		t.Fatalf("Paginate: %v", err)
	}

	rows := []string{"b1", "b2", "b3"}
	page, err := BuildPage(pager, pq, rows, func(id, _ string) (pagination.KeyValue, error) {
		return pagination.StringKey(id), nil
	})
	if err != nil {
		t.Fatalf("BuildPage: %v", err)
	}
	if diff := cmp.Diff([]string{"b1", "b2"}, page.Items); diff != "" {
		t.Errorf("Items diff (-want +got):\n%s", diff)
	}
	if page.NextPageToken == "" {
		t.Fatalf("expected non-empty NextPageToken")
	}

	if _, err := pager.Parse(pagination.Request{PageSize: 2, PageToken: page.NextPageToken}, pagination.TokenOptions{Fingerprint: fp}); err != nil {
		t.Errorf("Parse with matching fingerprint failed: %v", err)
	}
	wrongFP := pagination.NewFingerprint("books", "filter=different", "order=id")
	if _, err := pager.Parse(pagination.Request{PageSize: 2, PageToken: page.NextPageToken}, pagination.TokenOptions{Fingerprint: wrongFP}); !errors.Is(err, pagination.ErrFingerprintMismatch) {
		t.Errorf("Parse with mismatched fingerprint err = %v, want ErrFingerprintMismatch", err)
	}
}

func TestLimitCountAndEstimateCount(t *testing.T) {
	tbl := newPaginateTestTable()

	lim, err := LimitClause(10, 5, PaginateOptions{Offset: 2, AllowSkip: true, DisableLookahead: true})
	if err != nil {
		t.Fatalf("LimitClause: %v", err)
	}
	if lim.SQL != "LIMIT $2 OFFSET $3" || cmp.Diff([]any{int64(10), int64(5)}, lim.Args) != "" {
		t.Errorf("LimitClause = (%q, %v)", lim.SQL, lim.Args)
	}
	if _, err := LimitClause(10, 5); !errors.Is(err, ErrSkipNotAllowed) {
		t.Errorf("LimitClause without AllowSkip err = %v, want ErrSkipNotAllowed", err)
	}

	cnt, err := tbl.CountQuery(Clause{SQL: `"priority" > $1`, Args: []any{2}}, PaginateOptions{Offset: 3})
	if err != nil {
		t.Fatalf("CountQuery: %v", err)
	}
	if cnt.SQL != `SELECT COUNT(*) FROM "library"."books" WHERE "priority" > $3` {
		t.Errorf("CountQuery SQL = %q", cnt.SQL)
	}

	est, err := tbl.EstimateCountQuery()
	if err != nil {
		t.Fatalf("EstimateCountQuery: %v", err)
	}
	if diff := cmp.Diff([]any{"library", "books"}, est.Args); diff != "" {
		t.Errorf("EstimateCountQuery args diff (-want +got):\n%s", diff)
	}
}

func BenchmarkTablePaginateSeek(b *testing.B) {
	tbl := newPaginateTestTable()
	ord, err := tbl.OrderRaw(ordering.MustParse("created_at desc"))
	if err != nil {
		b.Fatal(err)
	}
	res := pagination.Resolved{
		PageSize: 50,
		Cursor: pagination.Cursor{
			Keys: []pagination.KeyValue{
				pagination.TimeKey(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)),
				pagination.StringKey("book-000100"),
			},
		},
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := tbl.Paginate(ord, res); err != nil {
			b.Fatal(err)
		}
	}
}
