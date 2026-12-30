package aippgx_test

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/idempotency"
	"github.com/AndreiCocan/golang-aip/postgres"
	aippgx "github.com/AndreiCocan/golang-aip/postgres/pgx"
)

type exampleTx struct {
	pgx.Tx
	outcome *string
}

func (t *exampleTx) Commit(context.Context) error {
	*t.outcome = "committed"
	return nil
}

func (t *exampleTx) Rollback(context.Context) error {
	*t.outcome = "rolled back"
	return nil
}

type exampleBeginner struct {
	outcome string
}

func (b *exampleBeginner) Begin(context.Context) (pgx.Tx, error) {
	return &exampleTx{outcome: &b.outcome}, nil
}

type exampleDB struct {
	aippgx.DB
}

func Example() {
	// MapError converts pgconn.PgError values into canonical aipstatus errors without leaking schema names.
	mapped := aippgx.MapError(&pgconn.PgError{
		Code:           "23505",
		TableName:      "internal_books",
		ConstraintName: "internal_books_isbn_key",
		Detail:         "Key (isbn)=(978-0-14-044430-8) already exists.",
	})
	statusErr, _ := aipstatus.FromError(mapped)
	fmt.Println(statusErr.Code(), statusErr.ErrorInfo().Reason, statusErr.Message())
	// Output:
	// ALREADY_EXISTS ALREADY_EXISTS Resource already exists.
}

func ExampleNewErrorMapper() {
	// Map named database constraints to domain errors and attach RetryInfo on retryable SQLSTATE codes.
	domain := aipstatus.MustNewDomain("library.example.com")
	mapper := aippgx.MustNewErrorMapper(aippgx.ErrorMapperConfig{
		Domain:     domain,
		RetryDelay: 500 * time.Millisecond,
		Constraints: map[string]*aipstatus.Error{
			"books_isbn_key": domain.AlreadyExists(
				"DUPLICATE_ISBN",
				"A book with this ISBN already exists.",
			),
		},
	})

	mapped := mapper.Map(&pgconn.PgError{Code: "23505", ConstraintName: "books_isbn_key"})
	statusErr, _ := aipstatus.FromError(mapped)
	fmt.Println(statusErr.Code(), statusErr.ErrorInfo().Reason)

	retryErr := mapper.Map(&pgconn.PgError{Code: "40001"})
	retryInfo, _ := aipstatus.DetailAs[aipstatus.RetryInfo](retryErr)
	fmt.Println(aipstatus.CodeOf(retryErr), retryInfo.RetryDelay)
	// Output:
	// ALREADY_EXISTS DUPLICATE_ISBN
	// ABORTED 500ms
}

func ExampleRunTx() {
	// RunTx commits normally and rolls back automatically when validate_only is active in context (AIP-163).
	db := &exampleBeginner{}

	live, err := aippgx.RunTx(context.Background(), db, func(_ context.Context, _ pgx.Tx) (string, error) {
		return "publishers/acme/books/les-miserables", nil
	})
	if err != nil {
		panic(err)
	}
	fmt.Println("normal:", live, db.outcome)

	dryCtx := idempotency.WithValidateOnly(context.Background(), true)
	preview, err := aippgx.RunTx(dryCtx, db, func(_ context.Context, _ pgx.Tx) (string, error) {
		return "publishers/acme/books/les-miserables", nil
	})
	if err != nil {
		panic(err)
	}
	fmt.Println("validate_only:", preview, db.outcome)
	// Output:
	// normal: publishers/acme/books/les-miserables committed
	// validate_only: publishers/acme/books/les-miserables rolled back
}

func ExampleQueueClauses() {
	// Queue multiple compiled postgres.Clause statements onto a single pgx.Batch round-trip.
	batch := &pgx.Batch{}
	queued, err := aippgx.QueueClauses(
		batch,
		postgres.Clause{SQL: `INSERT INTO "books" ("book_id", "title") VALUES ($1, $2)`, Args: []any{"les-miserables", "Les Miserables"}},
		postgres.Clause{SQL: `UPDATE "books" SET "title" = $1 WHERE "book_id" = $2`, Args: []any{"Les Miserables (Revised)", "les-miserables"}},
	)
	if err != nil {
		panic(err)
	}
	fmt.Println(batch.Len(), len(queued))
	// Output:
	// 2 2
}

func ExampleCopyColumns() {
	// Derive the quoted pgx.Identifier and writable column names for bulk pgx CopyFrom ingestion.
	books := postgres.MustNewTable(postgres.TableConfig{
		PGSchema: "library",
		Table:    "books",
		Columns: []postgres.ColumnSpec{
			{FieldPath: "book_id", Column: "book_id", Type: postgres.TypeText},
			{FieldPath: "title", Column: "book_title", Type: postgres.TypeText},
			{FieldPath: "display", Type: postgres.TypeText, Expression: `"book_title"`},
		},
	})

	table, cols, err := aippgx.CopyColumns(books, aippgx.CopyConfig{
		Fields: []string{"book_id", "title"},
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(table.Sanitize(), cols)
	// Output:
	// "library"."books" [book_id book_title]
}

func ExampleIdempotencyMigrationSQL() {
	// Generate table DDL and initialize an IdempotencyStore targeting the same qualified table.
	cfg := aippgx.StoreConfig{
		Table: postgres.MustNewTableRef("library", "idempotency_records", ""),
	}
	ddl, err := aippgx.IdempotencyMigrationSQL(cfg)
	if err != nil {
		panic(err)
	}
	store := aippgx.MustNewIdempotencyStore(&exampleDB{}, cfg)

	firstLine, _, _ := strings.Cut(ddl, "\n")
	fmt.Println(firstLine)
	fmt.Println(store.Table().SQL())
	// Output:
	// CREATE TABLE IF NOT EXISTS "library"."idempotency_records" (
	// "library"."idempotency_records"
}

func ExampleLROMigrationSQL() {
	// Generate table DDL and initialize an LROStore targeting the same qualified table.
	cfg := aippgx.StoreConfig{
		Table: postgres.MustNewTableRef("library", "operations", ""),
	}
	ddl, err := aippgx.LROMigrationSQL(cfg)
	if err != nil {
		panic(err)
	}
	store := aippgx.MustNewLROStore(&exampleDB{}, cfg)

	firstLine, _, _ := strings.Cut(ddl, "\n")
	fmt.Println(firstLine)
	fmt.Println(store.Table().SQL())
	// Output:
	// CREATE TABLE IF NOT EXISTS "library"."operations" (
	// "library"."operations"
}
