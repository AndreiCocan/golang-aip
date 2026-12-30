package aippgx

import (
	"context"
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/AndreiCocan/golang-aip/postgres"
)

type fakeBatchResults struct {
	pgx.BatchResults
	tags       []pgconn.CommandTag
	errs       []error
	idx        int
	closeErr   error
	closeCalls int
}

func (f *fakeBatchResults) Exec() (pgconn.CommandTag, error) {
	i := f.idx
	f.idx++
	var tag pgconn.CommandTag
	if i < len(f.tags) {
		tag = f.tags[i]
	}
	var err error
	if i < len(f.errs) {
		err = f.errs[i]
	}
	return tag, err
}

func (f *fakeBatchResults) Close() error {
	f.closeCalls++
	return f.closeErr
}

type fakeBatchSender struct {
	calls   int
	batches []*pgx.Batch
	results *fakeBatchResults
}

func (f *fakeBatchSender) SendBatch(_ context.Context, b *pgx.Batch) pgx.BatchResults {
	f.calls++
	f.batches = append(f.batches, b)
	return f.results
}

type fakeCopyFromer struct {
	calls     int
	gotTable  pgx.Identifier
	gotCols   []string
	gotRows   [][]any
	returnErr error
}

func (f *fakeCopyFromer) CopyFrom(_ context.Context, tableName pgx.Identifier, columnNames []string, rowSrc pgx.CopyFromSource) (int64, error) {
	f.calls++
	f.gotTable = tableName
	f.gotCols = columnNames
	f.gotRows = nil
	if f.returnErr != nil {
		return 0, f.returnErr
	}
	for rowSrc.Next() {
		vals, err := rowSrc.Values()
		if err != nil {
			return 0, err
		}
		f.gotRows = append(f.gotRows, vals)
	}
	if err := rowSrc.Err(); err != nil {
		return 0, err
	}
	return int64(len(f.gotRows)), nil
}

func TestQueueClauseAndQueueClauses(t *testing.T) {
	if _, err := QueueClause(nil, postgres.Clause{SQL: "SELECT 1"}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("QueueClause(nil) err = %v, want ErrInvalidOption", err)
	}
	if _, err := QueueClause(&pgx.Batch{}, postgres.Clause{}); !errors.Is(err, postgres.ErrInvalidClause) {
		t.Errorf("QueueClause(empty SQL) err = %v, want ErrInvalidClause", err)
	}

	b := &pgx.Batch{}
	args := []any{"dune", 1965}
	qq, err := QueueClause(b, postgres.Clause{SQL: "INSERT INTO books VALUES ($1, $2)", Args: args})
	if err != nil {
		t.Fatalf("QueueClause() err = %v", err)
	}
	args[0] = "mutated"
	if b.Len() != 1 || qq.Arguments[0] != "dune" || qq.Arguments[1] != 1965 {
		t.Fatalf("queued query = (%d, %+v), want len=1 args=[dune 1965]", b.Len(), qq.Arguments)
	}

	if _, err := QueueClauses(nil, postgres.Clause{SQL: "SELECT 1"}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("QueueClauses(nil) err = %v, want ErrInvalidOption", err)
	}
	emptyBatch := &pgx.Batch{}
	if queued, err := QueueClauses(emptyBatch); err != nil || queued != nil || emptyBatch.Len() != 0 {
		t.Fatalf("QueueClauses(empty) = (%v, %v, len=%d)", queued, err, emptyBatch.Len())
	}

	atomicBatch := &pgx.Batch{}
	if _, err := QueueClauses(atomicBatch, postgres.Clause{SQL: "SELECT 1"}, postgres.Clause{}); !errors.Is(err, postgres.ErrInvalidClause) {
		t.Fatalf("QueueClauses(invalid second) err = %v, want ErrInvalidClause", err)
	}
	if atomicBatch.Len() != 0 {
		t.Errorf("QueueClauses partially mutated batch on error: len = %d", atomicBatch.Len())
	}

	batch := &pgx.Batch{}
	queued, err := QueueClauses(
		batch,
		postgres.Clause{SQL: "UPDATE a SET x = $1", Args: []any{1}},
		postgres.Clause{SQL: "DELETE FROM b WHERE id = $1", Args: []any{"b1"}},
	)
	if err != nil || len(queued) != 2 || batch.Len() != 2 {
		t.Fatalf("QueueClauses(valid) = (%d, %v, batchLen=%d)", len(queued), err, batch.Len())
	}
}

func TestSendClauses(t *testing.T) {
	ctx := t.Context()
	sender := &fakeBatchSender{}

	var nilCtx context.Context
	if _, err := SendClauses(nilCtx, sender, postgres.Clause{SQL: "SELECT 1"}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("SendClauses(nil ctx) err = %v, want ErrInvalidOption", err)
	}
	if _, err := SendClauses(ctx, nil, postgres.Clause{SQL: "SELECT 1"}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("SendClauses(nil sender) err = %v, want ErrInvalidOption", err)
	}

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := SendClauses(canceledCtx, sender, postgres.Clause{SQL: "SELECT 1"}); !errors.Is(err, context.Canceled) {
		t.Errorf("SendClauses(canceled) err = %v, want context.Canceled", err)
	}

	if tags, err := SendClauses(ctx, sender); err != nil || tags != nil || sender.calls != 0 {
		t.Fatalf("SendClauses(empty) = (%v, %v, calls=%d)", tags, err, sender.calls)
	}
	if _, err := SendClauses(ctx, sender, postgres.Clause{}); !errors.Is(err, postgres.ErrInvalidClause) || sender.calls != 0 {
		t.Fatalf("SendClauses(invalid clause) err = %v, calls=%d", err, sender.calls)
	}

	results := &fakeBatchResults{
		tags: []pgconn.CommandTag{
			pgconn.NewCommandTag("INSERT 0 1"),
			pgconn.NewCommandTag("UPDATE 3"),
		},
	}
	sender.results = results
	tags, err := SendClauses(
		ctx,
		sender,
		postgres.Clause{SQL: "INSERT INTO t VALUES ($1)", Args: []any{1}},
		postgres.Clause{SQL: "UPDATE t SET v = $1", Args: []any{2}},
	)
	if err != nil {
		t.Fatalf("SendClauses(success) err = %v", err)
	}
	if len(tags) != 2 || tags[0].RowsAffected() != 1 || tags[1].RowsAffected() != 3 || results.closeCalls != 1 {
		t.Fatalf("SendClauses(success) tags=%v closeCalls=%d", tags, results.closeCalls)
	}

	execErr := errors.New("statement 2 failed")
	errResults := &fakeBatchResults{
		tags: []pgconn.CommandTag{pgconn.NewCommandTag("INSERT 0 1")},
		errs: []error{nil, execErr},
	}
	sender.results = errResults
	if _, err := SendClauses(
		ctx,
		sender,
		postgres.Clause{SQL: "INSERT INTO t VALUES (1)"},
		postgres.Clause{SQL: "INSERT INTO t VALUES (2)"},
	); !errors.Is(err, execErr) || errResults.closeCalls != 1 {
		t.Fatalf("SendClauses(exec err) = %v, closeCalls=%d", err, errResults.closeCalls)
	}

	closeErr := errors.New("close failed")
	closeResults := &fakeBatchResults{
		tags:     []pgconn.CommandTag{pgconn.NewCommandTag("INSERT 0 1")},
		closeErr: closeErr,
	}
	sender.results = closeResults
	if _, err := SendClauses(ctx, sender, postgres.Clause{SQL: "INSERT INTO t VALUES (1)"}); !errors.Is(err, closeErr) {
		t.Fatalf("SendClauses(close err) = %v, want %v", err, closeErr)
	}
}

func TestCopyColumnsAndCopyHelpers(t *testing.T) {
	books := postgres.MustNewTable(postgres.TableConfig{
		PGSchema: "library",
		Table:    "books",
		Columns: []postgres.ColumnSpec{
			{FieldPath: "id", Column: "id", Type: postgres.TypeUUID},
			{FieldPath: "title", Column: "book_title", Type: postgres.TypeText},
			{FieldPath: "full_label", Type: postgres.TypeText, Expression: `"book_title" || '!'`},
			{FieldPath: "pages", Column: "page_count", Type: postgres.TypeInt},
		},
	})

	if _, _, err := CopyColumns(nil); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("CopyColumns(nil) err = %v, want ErrInvalidOption", err)
	}
	if _, _, err := CopyColumns(books, CopyConfig{}, CopyConfig{}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("CopyColumns(multiple configs) err = %v, want ErrInvalidOption", err)
	}
	if _, _, err := CopyColumns(books, CopyConfig{Fields: []string{}}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("CopyColumns(non-nil empty fields) err = %v, want ErrInvalidOption", err)
	}
	if _, _, err := CopyColumns(books, CopyConfig{Fields: []string{"missing"}}); !errors.Is(err, ErrInvalidColumn) {
		t.Errorf("CopyColumns(unknown field) err = %v, want ErrInvalidColumn", err)
	}
	if _, _, err := CopyColumns(books, CopyConfig{Fields: []string{"full_label"}}); !errors.Is(err, ErrInvalidColumn) {
		t.Errorf("CopyColumns(expr field) err = %v, want ErrInvalidColumn", err)
	}
	if _, _, err := CopyColumns(books, CopyConfig{Fields: []string{"id", "id"}}); !errors.Is(err, ErrInvalidColumn) {
		t.Errorf("CopyColumns(duplicate field) err = %v, want ErrInvalidColumn", err)
	}

	exprOnly := postgres.MustNewTable(postgres.TableConfig{
		Table: "views",
		Columns: []postgres.ColumnSpec{
			{FieldPath: "label", Type: postgres.TypeText, Expression: "'x'"},
		},
	})
	if _, _, err := CopyColumns(exprOnly); !errors.Is(err, ErrInvalidColumn) {
		t.Errorf("CopyColumns(expr-only schema) err = %v, want ErrInvalidColumn", err)
	}

	table, cols, err := CopyColumns(books, CopyConfig{})
	if err != nil {
		t.Fatalf("CopyColumns(default) err = %v", err)
	}
	if diff := cmp.Diff(pgx.Identifier{"library", "books"}, table); diff != "" {
		t.Errorf("table diff (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"id", "book_title", "page_count"}, cols); diff != "" {
		t.Errorf("cols diff (-want +got):\n%s", diff)
	}

	unqualified := postgres.MustNewTable(postgres.TableConfig{
		Table: "authors",
		Columns: []postgres.ColumnSpec{
			{FieldPath: "id", Column: "id", Type: postgres.TypeText},
			{FieldPath: "name", Column: "full_name", Type: postgres.TypeText},
		},
	})
	uTable, uCols, err := CopyColumns(unqualified, CopyConfig{Fields: []string{"name", "id"}})
	if err != nil {
		t.Fatalf("CopyColumns(custom fields) err = %v", err)
	}
	if diff := cmp.Diff(pgx.Identifier{"authors"}, uTable); diff != "" {
		t.Errorf("unqualified table diff (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"full_name", "id"}, uCols); diff != "" {
		t.Errorf("custom cols diff (-want +got):\n%s", diff)
	}

	ctx := t.Context()
	copier := &fakeCopyFromer{}

	var nilCtx context.Context
	if _, err := CopyFromRows(nilCtx, copier, books, nil); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("CopyFromRows(nil ctx) err = %v, want ErrInvalidOption", err)
	}
	if _, err := CopyFromRows(ctx, nil, books, nil); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("CopyFromRows(nil copier) err = %v, want ErrInvalidOption", err)
	}
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := CopyFromRows(canceledCtx, copier, books, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("CopyFromRows(canceled) err = %v, want context.Canceled", err)
	}

	if n, err := CopyFromRows(ctx, copier, books, nil); err != nil || n != 0 || copier.calls != 0 {
		t.Fatalf("CopyFromRows(empty) = (%d, %v, calls=%d)", n, err, copier.calls)
	}
	if _, err := CopyFromRows(ctx, copier, books, [][]any{{"only-one"}}); !errors.Is(err, ErrInvalidColumn) || copier.calls != 0 {
		t.Fatalf("CopyFromRows(width mismatch) err = %v, calls=%d", err, copier.calls)
	}

	rows := [][]any{
		{"id-1", "Dune"},
		{"id-2", "Foundation"},
	}
	copyCfg := CopyConfig{Fields: []string{"id", "title"}}
	n, err := CopyFromRows(ctx, copier, books, rows, copyCfg)
	if err != nil || n != 2 || copier.calls != 1 {
		t.Fatalf("CopyFromRows(valid) = (%d, %v, calls=%d)", n, err, copier.calls)
	}
	if diff := cmp.Diff([]string{"id", "book_title"}, copier.gotCols); diff != "" {
		t.Errorf("CopyFromRows cols diff (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(rows, copier.gotRows); diff != "" {
		t.Errorf("CopyFromRows rows diff (-want +got):\n%s", diff)
	}

	if _, err := CopyFromSource(nilCtx, copier, books, pgx.CopyFromRows(rows)); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("CopyFromSource(nil ctx) err = %v, want ErrInvalidOption", err)
	}
	if _, err := CopyFromSource(ctx, nil, books, pgx.CopyFromRows(rows)); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("CopyFromSource(nil copier) err = %v, want ErrInvalidOption", err)
	}
	if _, err := CopyFromSource(ctx, copier, books, nil); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("CopyFromSource(nil src) err = %v, want ErrInvalidOption", err)
	}
	if _, err := CopyFromSource(canceledCtx, copier, books, pgx.CopyFromRows(rows)); !errors.Is(err, context.Canceled) {
		t.Errorf("CopyFromSource(canceled) err = %v, want context.Canceled", err)
	}

	n, err = CopyFromSource(ctx, copier, books, pgx.CopyFromRows(rows), copyCfg)
	if err != nil || n != 2 || copier.calls != 2 {
		t.Fatalf("CopyFromSource(valid) = (%d, %v, calls=%d)", n, err, copier.calls)
	}
}

func BenchmarkQueueClauses(b *testing.B) {
	clauses := []postgres.Clause{
		{SQL: "INSERT INTO books (id, title) VALUES ($1, $2)", Args: []any{"1", "Dune"}},
		{SQL: "INSERT INTO books (id, title) VALUES ($1, $2)", Args: []any{"2", "Foundation"}},
		{SQL: "INSERT INTO books (id, title) VALUES ($1, $2)", Args: []any{"3", "Hyperion"}},
	}
	b.ReportAllocs()
	for b.Loop() {
		batch := &pgx.Batch{}
		if _, err := QueueClauses(batch, clauses...); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCopyColumns(b *testing.B) {
	books := postgres.MustNewTable(postgres.TableConfig{
		PGSchema: "library",
		Table:    "books",
		Columns: []postgres.ColumnSpec{
			{FieldPath: "id", Column: "id", Type: postgres.TypeUUID},
			{FieldPath: "title", Column: "book_title", Type: postgres.TypeText},
			{FieldPath: "author", Column: "author_name", Type: postgres.TypeText},
			{FieldPath: "pages", Column: "page_count", Type: postgres.TypeInt},
		},
	})
	cfg := CopyConfig{Fields: []string{"id", "title", "author"}}
	b.ReportAllocs()
	var sink []string
	for b.Loop() {
		_, cols, err := CopyColumns(books, cfg)
		if err != nil {
			b.Fatal(err)
		}
		sink = cols
	}
	_ = sink
}
