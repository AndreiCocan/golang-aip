# github.com/AndreiCocan/golang-aip/postgres/pgx

`package aippgx` integrates `github.com/jackc/pgx/v5` with `github.com/AndreiCocan/golang-aip/postgres` and the core `golang-aip` packages.

## Installation

Requires Go 1.26.0 or later.

```bash
go get github.com/AndreiCocan/golang-aip/postgres/pgx
```

## Overview

`aippgx` provides production PostgreSQL execution primitives over `pgx/v5`:

- **Schema-safe error mapping**: `ErrorMapper` (`NewErrorMapper`, `MustNewErrorMapper`, `ErrorMapperConfig`) and `MapError` translate `pgx.ErrNoRows`, `*pgconn.PgError`, and context errors into `*aipstatus.Error` without leaking table, column, constraint, or SQL names while preserving the underlying driver error via `errors.As` / `errors.Is`.
- **Transactions with validate-only rollback**: `RunTx` commits normally and automatically rolls back via `context.WithoutCancel` when `idempotency.IsValidateOnly(ctx)` (or `TxConfig.ValidateOnly`) is enabled.
- **Batch execution**: Queue compiled `postgres.Clause` statements onto `*pgx.Batch` (`QueueClause`, `QueueClauses`) or dispatch them in one round-trip (`SendClauses`).
- **Bulk `COPY FROM` ingestion**: Resolve quoted `pgx.Identifier` tables and physical columns from `*postgres.Table` (`CopyColumns`, `CopyFromRows`, `CopyFromSource`, `CopyConfig`).
- **Durable `idempotency.Store` and `lro.Store`**: PostgreSQL-backed `IdempotencyStore` and `LROStore` with embedded default DDL (`Migrations`) and schema-qualified DDL generators (`IdempotencyMigrationSQL`, `LROMigrationSQL`, `StoreConfig`).

`ErrorMapper`, `IdempotencyStore`, and `LROStore` are immutable after construction and safe for concurrent use when backed by a concurrency-safe `*pgxpool.Pool`.

## Recipes

### Schema-Safe Error Mapping (`ErrorMapperConfig` / `MapError`)

Use `aippgx.MapError` for zero-config defaults, or build a domain-scoped `*aippgx.ErrorMapper` at startup to map named database constraints to custom reasons and attach `RetryInfo` on retryable SQLSTATE errors (`40001`, `40P01`, `55P03`, transient `08xxx` / `53xxx` / `57P01`):

```go
package librarypgx

import (
	"time"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	aippgx "github.com/AndreiCocan/golang-aip/postgres/pgx"
)

func NewBookErrorMapper() *aippgx.ErrorMapper {
	domain := aipstatus.MustNewDomain("library.example.com")

	return aippgx.MustNewErrorMapper(aippgx.ErrorMapperConfig{
		Domain:     domain,
		RetryDelay: 500 * time.Millisecond,
		Constraints: map[string]*aipstatus.Error{
			"books_isbn_key": domain.AlreadyExists(
				"DUPLICATE_ISBN",
				"A book with this ISBN already exists.",
			),
			"books_publisher_id_fkey": domain.NotFound(
				"PUBLISHER_NOT_FOUND",
				"Referenced publisher was not found.",
			),
		},
	})
}

func mapDefault(err error) error {
	// Zero-config mapping uses aippgx.DefaultErrorDomain and default SQLSTATE rules.
	return aippgx.MapError(err)
}
```

### Transactions and Validate-Only Dry Runs (`RunTx`)

`RunTx` commits when validate-only mode is inactive and automatically rolls back (while still returning the validated result) when `idempotency.WithValidateOnly(ctx, true)` is set on `ctx`:

```go
package librarypgx

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/AndreiCocan/golang-aip/idempotency"
	aippgx "github.com/AndreiCocan/golang-aip/postgres/pgx"
)

func CreateBookTx(
	ctx context.Context,
	pool *pgxpool.Pool,
	mapper *aippgx.ErrorMapper,
	publisherID, bookID, title string,
	validateOnly bool,
) (string, error) {
	if validateOnly {
		ctx = idempotency.WithValidateOnly(ctx, true)
	}

	name, err := aippgx.RunTx(ctx, pool, func(ctx context.Context, tx pgx.Tx) (string, error) {
		_, err := tx.Exec(
			ctx,
			`INSERT INTO "books" ("publisher_id", "book_id", "title") VALUES ($1, $2, $3)`,
			publisherID, bookID, title,
		)
		if err != nil {
			return "", mapper.Map(err)
		}
		return "publishers/" + publisherID + "/books/" + bookID, nil
	}, aippgx.TxConfig{
		TxOptions: pgx.TxOptions{IsoLevel: pgx.ReadCommitted},
	})
	if err != nil {
		return "", mapper.Map(err)
	}
	return name, nil
}
```

### Batch Execution (`QueueClause` / `QueueClauses` / `SendClauses`)

Execute multiple `postgres.Clause` statements in a single network round-trip with `SendClauses`, or build a `*pgx.Batch` with `QueueClause` / `QueueClauses` when you need to scan rows back:

```go
package librarypgx

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/AndreiCocan/golang-aip/postgres"
	aippgx "github.com/AndreiCocan/golang-aip/postgres/pgx"
)

func ExecBookClauses(ctx context.Context, pool *pgxpool.Pool, clauses ...postgres.Clause) ([]pgconn.CommandTag, error) {
	return aippgx.SendClauses(ctx, pool, clauses...)
}

func QueryTwoClauses(ctx context.Context, pool *pgxpool.Pool, countClause, sampleClause postgres.Clause) (int64, error) {
	batch := &pgx.Batch{}
	if _, err := aippgx.QueueClause(batch, countClause); err != nil {
		return 0, err
	}
	if _, err := aippgx.QueueClauses(batch, sampleClause); err != nil {
		return 0, err
	}

	br := pool.SendBatch(ctx, batch)
	defer func() { _ = br.Close() }()

	var total int64
	if err := br.QueryRow().Scan(&total); err != nil {
		return 0, err
	}
	rows, err := br.Query()
	if err != nil {
		return 0, err
	}
	rows.Close()
	return total, br.Close()
}
```

### Bulk Ingestion with `COPY FROM` (`CopyFromRows` / `CopyFromSource`)

Use `CopyFromRows` for in-memory batches or `CopyFromSource` to stream rows via `pgx.CopyFromSource` without copying the dataset twice:

```go
package librarypgx

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/AndreiCocan/golang-aip/postgres"
	aippgx "github.com/AndreiCocan/golang-aip/postgres/pgx"
)

type BookInput struct {
	PublisherID string
	BookID      string
	Title       string
	Rating      int32
}

func CopyBookRows(ctx context.Context, pool *pgxpool.Pool, booksTable *postgres.Table, rows [][]any) (int64, error) {
	return aippgx.CopyFromRows(ctx, pool, booksTable, rows, aippgx.CopyConfig{
		Fields: []string{"publisher_id", "book_id", "title", "rating"},
	})
}

func StreamBookCopy(ctx context.Context, pool *pgxpool.Pool, booksTable *postgres.Table, books []BookInput) (int64, error) {
	src := pgx.CopyFromSlice(len(books), func(i int) ([]any, error) {
		b := books[i]
		return []any{b.PublisherID, b.BookID, b.Title, b.Rating}, nil
	})
	return aippgx.CopyFromSource(ctx, pool, booksTable, src, aippgx.CopyConfig{
		Fields: []string{"publisher_id", "book_id", "title", "rating"},
	})
}
```

### Idempotency Store and Migrations (`IdempotencyStore` / `IdempotencyMigrationSQL`)

Generate idempotent DDL with `IdempotencyMigrationSQL` (or load the default SQL files from `aippgx.Migrations`), then back an `idempotency.Runner` with `IdempotencyStore`:

```go
package librarypgx

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/idempotency"
	"github.com/AndreiCocan/golang-aip/postgres"
	aippgx "github.com/AndreiCocan/golang-aip/postgres/pgx"
)

func SetupIdempotency(ctx context.Context, pool *pgxpool.Pool) (*idempotency.Runner, *aippgx.IdempotencyStore, error) {
	domain := aipstatus.MustNewDomain("library.example.com")
	cfg := aippgx.StoreConfig{
		Table:  postgres.MustNewTableRef("library", "idempotency_records", ""),
		Domain: domain,
	}

	ddl, err := aippgx.IdempotencyMigrationSQL(cfg)
	if err != nil {
		return nil, nil, err
	}
	if _, err := pool.Exec(ctx, ddl); err != nil {
		return nil, nil, err
	}

	store, err := aippgx.NewIdempotencyStore(pool, cfg)
	if err != nil {
		return nil, nil, err
	}
	runner, err := idempotency.NewRunner(store, idempotency.RunnerConfig{
		TTL:         24 * time.Hour,
		ErrorDomain: domain.String(),
	})
	if err != nil {
		return nil, nil, err
	}
	return runner, store, nil
}

func CreateBookIdempotent(
	ctx context.Context,
	runner *idempotency.Runner,
	requestID string,
	createFn func(context.Context) (string, error),
) (string, bool, error) {
	return idempotency.Run(ctx, runner, idempotency.Key{
		ID:    requestID,
		Scope: "library.v1.LibraryService.CreateBook",
	}, createFn)
}
```

Schedule periodic cleanup with `store.DeleteExpired(ctx, time.Now())` to prune expired records and leases using the partial expiration indexes created by `IdempotencyMigrationSQL`.

### Long-Running Operations Store and Migrations (`LROStore` / `LROMigrationSQL`)

Generate the operations table DDL with `LROMigrationSQL` (with state integrity `CHECK` constraints and listing/expiration indexes) and wire `LROStore` into `lro.Manager`:

```go
package librarypgx

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/lro"
	"github.com/AndreiCocan/golang-aip/postgres"
	aippgx "github.com/AndreiCocan/golang-aip/postgres/pgx"
)

func SetupLRO(ctx context.Context, pool *pgxpool.Pool) (*lro.Manager, *aippgx.LROStore, error) {
	domain := aipstatus.MustNewDomain("library.example.com")
	cfg := aippgx.StoreConfig{
		Table:  postgres.MustNewTableRef("library", "operations", ""),
		Domain: domain,
	}

	ddl, err := aippgx.LROMigrationSQL(cfg)
	if err != nil {
		return nil, nil, err
	}
	if _, err := pool.Exec(ctx, ddl); err != nil {
		return nil, nil, err
	}

	store, err := aippgx.NewLROStore(pool, cfg)
	if err != nil {
		return nil, nil, err
	}
	mgr, err := lro.NewManager(store, lro.ManagerConfig{
		OperationTTL: 7 * 24 * time.Hour,
		ErrorDomain:  domain.String(),
	})
	if err != nil {
		return nil, nil, err
	}
	return mgr, store, nil
}

func StartReindexOperation(ctx context.Context, mgr *lro.Manager, publisherID, bookID string) (lro.Operation, error) {
	return mgr.Start(ctx, lro.StartRequest{
		Parent: "publishers/" + publisherID,
		Target: "publishers/" + publisherID + "/books/" + bookID,
		Metadata: map[string]any{
			"stage": "QUEUED",
		},
	})
}
```

Schedule periodic cleanup with `store.DeleteExpired(ctx, time.Now())` to remove expired completed operations.
