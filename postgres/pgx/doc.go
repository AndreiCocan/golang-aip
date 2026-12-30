// Package aippgx provides PostgreSQL integration on top of
// [github.com/jackc/pgx/v5], including schema-safe error mapping to
// [*aipstatus.Error], transaction execution with validate-only rollback
// support, SQL clause batching and COPY helpers, embedded and customizable DDL
// migrations, and PostgreSQL implementations of [idempotency.Store] and
// [lro.Store].
//
// [ErrorMapper], [IdempotencyStore], and [LROStore] are immutable after
// construction and safe for concurrent use by multiple goroutines when backed
// by a concurrency-safe pgx pool. Structured errors produced by [ErrorMapper]
// omit database schema, table, column, and constraint names from client-facing
// messages and metadata while preserving the underlying driver error via
// [errors.As] and [errors.Is].
package aippgx
