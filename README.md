# golang-aip

Multi-module Go libraries implementing [Google API Improvement Proposals (AIPs)](https://google.aip.dev/) with deep-module interfaces, zero-third-party-dependency core packages, transport adapters, and index-aware PostgreSQL SQL compilers.

- **Go 1.26+** across all modules (`go 1.26.0`).
- **Zero third-party runtime dependencies** in the core module (`golang-aip`), `http/`, and `postgres/` (Go standard library plus `golang.org/x/text` for Unicode NFC, BCP-47, CLDR, and ISO-4217; `github.com/google/go-cmp/cmp` is test-only).
- **Strict module seams**: core domain packages have zero transport, protobuf, or database driver imports, and sibling adapter modules never import one another sideways.
- **Safe by construction**: validated value types, immutable compiled schemas, `MUST` invariants enforced unconditionally, `SHOULD` rules enabled by default with explicit opt-out fields, and `MAY` capabilities enabled via explicit opt-in fields.
- **PostgreSQL query-plan verified**: every SQL shape emitted by `postgres/` and `postgres/pgx/` is integration-tested with `EXPLAIN (FORMAT JSON)` against PostgreSQL 16 and PostgreSQL 18 (with `pg_trgm` and `pgvector`).

## Modules

| Module | Import Path | Contents | Runtime Dependencies | Guide |
| :--- | :--- | :--- | :--- | :--- |
| **Root (Core)** | `github.com/AndreiCocan/golang-aip` | 14 core packages (`aipstatus`, `batch`, `codes`, `etag`, `fields`, `filtering`, `idempotency`, `lifecycle`, `lro`, `ordering`, `pagination`, `resourcename`, `unreachable`, `values`) plus store testkits (`idempotency/idempotencytest`, `lro/lrotest`) | Go stdlib, `golang.org/x/text` | See [Core Packages](#core-packages) |
| **Protobuf** | `github.com/AndreiCocan/golang-aip/proto` | `google.rpc.Status`, `google.api.resource` / `field_behavior` / `field_info`, `FieldMask`, `google.longrunning.Operation`, and descriptor-driven schema derivation | Core, `protobuf`, `genproto/googleapis/{api,rpc}`, `cloud.google.com/go/longrunning` | [proto/README.md](proto/README.md) |
| **HTTP** | `github.com/AndreiCocan/golang-aip/http` | `net/http` JSON error envelopes, RFC 7232/9110 conditional ETag headers, side-channel `$fields` / `X-Goog-FieldMask`, `Accept-Language`, standard query parsers, middleware | Core, Go stdlib (`net/http`) | [http/README.md](http/README.md) |
| **gRPC** | `github.com/AndreiCocan/golang-aip/grpc` | `google.golang.org/grpc` status/detail codecs, incoming/outgoing field-mask and `Accept-Language` metadata helpers, unary and streaming interceptors | Core, `proto`, `google.golang.org/grpc`, `protobuf`, `genproto/googleapis/rpc` | [grpc/README.md](grpc/README.md) |
| **Connect** | `github.com/AndreiCocan/golang-aip/connect` | `connectrpc.com/connect/v2` error codecs (blocking remote error pass-through by default), header helpers, unified unary/streaming server interceptor | Core, `proto`, `connectrpc.com/connect/v2`, `protobuf`, `genproto/googleapis/rpc` | [connect/README.md](connect/README.md) |
| **PostgreSQL** | `github.com/AndreiCocan/golang-aip/postgres` | Driver-free SQL compiler for filters, ordering, keyset pagination, field-mask projections/updates/upserts, lifecycle, revisions, and set-based batch operations | Core, Go stdlib | [postgres/README.md](postgres/README.md) |
| **PostgreSQL (`pgx`)** | `github.com/AndreiCocan/golang-aip/postgres/pgx` | `jackc/pgx/v5` schema-safe `SQLSTATE` error mapper, validate-only transactions (`RunTx`), batch/COPY helpers, migrations, and `IdempotencyStore` / `LROStore` | Core, `postgres`, `github.com/jackc/pgx/v5` | [postgres/pgx/README.md](postgres/pgx/README.md) |

### Core Packages

| Package | Responsibility |
| :--- | :--- |
| `aipstatus` | Canonical RPC status codes, mandatory `ErrorInfo`, typed standard details, domain-scoped constructors, and error matching |
| `batch` | Atomic and long-running batch get/create/update/delete planning, hoisted-field reconciliation, and partial-failure tracking |
| `codes` | Validated CLDR regions, ISO-4217 currencies, BCP-47 languages, `Accept-Language` negotiation, IANA media types, IANA time zones, and ISO-8601 UTC offsets |
| `etag` | RFC 7232 strong/weak entity tags, SHA-256 content hashes, conditional matching, and entity-tag lists |
| `fields` | Field mask parsing, resource schemas with field behaviors, partial-response view registries, explicit `Optional[T]` presence, and create/read/update plans |
| `filtering` | Streaming lexer, EBNF parser, AST, canonical formatter, schema type checker, compiled `*Filter` IR, and in-memory evaluator |
| `idempotency` | Request-ID parsing, payload fingerprinting, lease-fenced `Runner` and `Store`, `MemoryStore`, and validate-only dry-run helpers |
| `lifecycle` | Hard delete, soft delete, undelete, expunge, expiration/TTL, criteria-based purge planning, resource revisions, state machines, reconciliation, and effective fields |
| `lro` | Long-running operation `Manager`, pluggable `Codec` and `Store`, parallel policies, validate-only modes, cooperative cancellation, wait polling, and job executions |
| `ordering` | `order_by` parser, schema allowlist, cross-parent policy enforcement, tie-breaker injection, and deterministic in-memory sorting |
| `pagination` | Authenticated URL-safe AES-GCM / HMAC-SHA256 page tokens, page-size resolution, overflow-safe skip handling, request fingerprinting, and page builders |
| `resourcename` | Unicode NFC normalization, resource ID validation/generation, resource types, references, compiled patterns, descriptors, and zero-allocation parsed names |
| `unreachable` | Partial-success unreachable resource tracking with deduplication, ancestor subsumption, bounded up-scoping, and sole-parent fail-all detection |
| `values` | Validated timestamps, durations, UUIDv4, IP addresses, NFC display names, annotations, quantities, repeated fields, ranges, intervals, and sensitive data redaction |

## Installation

Install the core module and only the adapters your service uses:

```bash
go get github.com/AndreiCocan/golang-aip
go get github.com/AndreiCocan/golang-aip/postgres
go get github.com/AndreiCocan/golang-aip/postgres/pgx
```

Add transport adapters as needed (`.../proto`, `.../http`, `.../grpc`, `.../connect`).

## Quickstart

The example below defines a `publishers/{publisher}/books/{book}` catalog once at startup, validates API-to-database schema alignment, and compiles a `ListBooks` request into a parameterized, index-friendly PostgreSQL query with keyset pagination:

```go
package main

import (
	"crypto/rand"
	"fmt"
	"strings"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/fields"
	"github.com/AndreiCocan/golang-aip/filtering"
	"github.com/AndreiCocan/golang-aip/ordering"
	"github.com/AndreiCocan/golang-aip/pagination"
	"github.com/AndreiCocan/golang-aip/postgres"
	"github.com/AndreiCocan/golang-aip/resourcename"
)

func main() {
	// 1. Define domain, resource name pattern, and API schemas once at startup.
	domain := aipstatus.MustNewDomain("library.example.com")
	bookPattern := resourcename.MustCompile("publishers/{publisher}/books/{book}")

	fieldSchema := fields.MustNewSchema([]fields.FieldSpec{
		{Name: "name", Kind: fields.KindScalar, Behaviors: fields.BehaviorIdentifier},
		{Name: "title", Kind: fields.KindScalar, Behaviors: fields.BehaviorRequired},
		{Name: "rating", Kind: fields.KindScalar},
		{Name: "create_time", Kind: fields.KindScalar, Behaviors: fields.BehaviorOutputOnly},
	})

	filterSchema, err := filtering.NewSchema([]filtering.FieldSpec{
		{Name: "name", Type: filtering.StringType()},
		{Name: "title", Type: filtering.StringType()},
		{Name: "rating", Type: filtering.Int64Type()},
	})
	if err != nil {
		panic(err)
	}

	orderSchema := ordering.MustNewSchema(ordering.SchemaConfig{
		Fields:       ordering.Paths("rating", "create_time", "publisher_id", "book_id"),
		DefaultOrder: "create_time desc",
	})

	tokenKey := make([]byte, 32)
	if _, err := rand.Read(tokenKey); err != nil {
		panic(err)
	}
	pager, err := pagination.NewPager(
		pagination.MustNewAESGCM(tokenKey),
		pagination.PagerConfig{DefaultPageSize: 20, MaxPageSize: 100},
	)
	if err != nil {
		panic(err)
	}

	// 2. Map API fields and the composite resource name to a PostgreSQL table.
	tbl, err := postgres.NewTable(postgres.TableConfig{
		Table: "books",
		Columns: []postgres.ColumnSpec{
			{FieldPath: "publisher_id", Column: "publisher_id", Type: postgres.TypeText},
			{FieldPath: "book_id", Column: "book_id", Type: postgres.TypeText},
			{FieldPath: "title", Column: "title", Type: postgres.TypeText},
			{FieldPath: "rating", Column: "rating", Type: postgres.TypeInt},
			{FieldPath: "create_time", Column: "create_time", Type: postgres.TypeTimestamptz},
			{FieldPath: "delete_time", Column: "delete_time", Type: postgres.TypeTimestamptz, Nullable: true},
		},
		PrimaryKey: []string{"publisher_id", "book_id"},
		ResourceNames: []postgres.ResourceName{
			{
				FieldPath: "name",
				Pattern:   bookPattern,
				Columns:   map[string]string{"publisher": "publisher_id", "book": "book_id"},
			},
		},
	})
	if err != nil {
		panic(err)
	}

	// Catch API-to-database schema drift eagerly during startup.
	if err := tbl.ValidateFilter(filterSchema); err != nil {
		panic(err)
	}
	if err := tbl.ValidateOrder(orderSchema); err != nil {
		panic(err)
	}

	// 3. Handle a ListBooks request.
	parentName, err := bookPattern.Parent().Parse("publishers/acme")
	if err != nil {
		panic(aipstatus.RewriteDefaultDomain(err, domain.String()))
	}
	publisherID, _ := parentName.Get("publisher")

	readPlan, err := fieldSchema.ResolveRead(fields.MustParse("name,title,rating"))
	if err != nil {
		panic(err)
	}
	sel, err := tbl.SelectColumns(readPlan)
	if err != nil {
		panic(err)
	}

	rawFilter := `rating >= 4 AND name = "publishers/acme/books/les-*"`
	rawOrder := "rating desc"
	fp := pagination.NewFingerprint(parentName.Relative(), rawFilter, rawOrder)

	resolvedPage, err := pager.Parse(
		pagination.Request{PageSize: 20},
		pagination.TokenOptions{Fingerprint: fp},
	)
	if err != nil {
		panic(err)
	}

	checkedFilter, err := filterSchema.Parse(rawFilter)
	if err != nil {
		panic(err)
	}
	// Offset 2 reserves $1 for the parent publisher_id predicate.
	where, err := tbl.Filter(checkedFilter, postgres.FilterOptions{Offset: 2})
	if err != nil {
		panic(err)
	}

	orderPlan, err := orderSchema.Parse(rawOrder)
	if err != nil {
		panic(err)
	}
	ord, err := tbl.Order(orderPlan)
	if err != nil {
		panic(err)
	}

	pq, err := tbl.Paginate(ord, resolvedPage, postgres.PaginateOptions{
		Offset: 2 + len(where.Args),
	})
	if err != nil {
		panic(err)
	}

	notDeleted, err := tbl.NotDeletedSQL()
	if err != nil {
		panic(err)
	}

	var query strings.Builder
	fmt.Fprintf(&query, "SELECT %s FROM %s WHERE %s AND \"publisher_id\" = $1", sel.Clause.SQL, tbl.Ref().SQL(), notDeleted)
	if !where.IsEmpty() {
		fmt.Fprintf(&query, " AND (%s)", where.SQL)
	}
	if pq.HasSeek() {
		fmt.Fprintf(&query, " AND %s", pq.Seek().SQL)
	}
	fmt.Fprintf(&query, " %s", pq.Tail().SQL)

	args := append([]any{publisherID}, where.Args...)
	args = append(args, pq.Seek().Args...)
	args = append(args, pq.Tail().Args...)

	fmt.Println(query.String())
	fmt.Println(args)
	fmt.Println(domain.NotFound("BOOK_NOT_FOUND", "Book was not found."))
}
```

Compiled SQL output:

```sql
SELECT "publisher_id", "book_id", "title", "rating"
FROM "books"
WHERE "delete_time" IS NULL
  AND "publisher_id" = $1
  AND ("rating" >= $2 AND ("publisher_id" = $3 AND "book_id" LIKE $4 ESCAPE '\'))
ORDER BY "rating" DESC, "publisher_id" DESC, "book_id" DESC
LIMIT $5
```

## Guides & Reference

- **[AIP Conformance Matrix](docs/aip-conformance.md)**: Complete mapping of all 44 implemented Google AIPs to packages, enforced `MUST` invariants, default-on `SHOULD` behaviors with opt-out fields, and default-off `MAY` opt-in capabilities.
- **[PostgreSQL Indexing & Query-Plan Guide](docs/postgres-indexing.md)**: Recommended DDL indexes, compiled SQL shapes, and `EXPLAIN (FORMAT JSON)` verification across PostgreSQL 16 and PostgreSQL 18 (B-tree, `text_pattern_ops`, GIN, keyset seeks, partial indexes, revisions, batch operations, stores, and `pgvector` HNSW).

## Development & Testing

All formatting, linting, testing, benchmarking, and vulnerability scanning tasks run through [`mise`](https://mise.jdx.dev/) (`mise.toml`):

```bash
# Format, lint (Go, Shell, Markdown), and run unit tests with -race across all 7 modules
mise run fmt && mise run lint && mise run test

# Run PostgreSQL 16 & PostgreSQL 18 Testcontainers integration and EXPLAIN tests (requires Docker)
mise run test:integration

# Run benchmarks and vulnerability scans across all modules
mise run bench
mise run vuln
```

## License

Licensed under the [Apache License, Version 2.0](LICENSE).
