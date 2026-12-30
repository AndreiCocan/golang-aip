# PostgreSQL Indexing & Query-Plan Guide

This guide documents the recommended PostgreSQL indexes for SQL compiled by `github.com/AndreiCocan/golang-aip/postgres` and executed by `github.com/AndreiCocan/golang-aip/postgres/pgx`.

Every DDL index, generated SQL shape, and query-plan claim below is verified by `EXPLAIN (FORMAT JSON)` integration tests in [postgres/pgx/explain_test.go](../postgres/pgx/explain_test.go) against **PostgreSQL 16** (`postgres:16-alpine`) and **PostgreSQL 18** (`pgvector/pgvector:pg18`, with `pg_trgm` and `vector` extensions) after `VACUUM ANALYZE`.

## Verification Model

- **Custom plans** (`SET LOCAL plan_cache_mode = force_custom_plan`): verified across all 13 query categories in `TestExplainIndexPlans`, asserting the expected index scan (`Index Scan`, `Index Only Scan`, or `Bitmap Index Scan`), forbidding `Seq Scan`, and forbidding `Sort` / `Incremental Sort` on ordered and keyset-paginated queries.
- **Generic plans** (`SET LOCAL plan_cache_mode = force_generic_plan` via `PREPARE` / `EXPLAIN EXECUTE`): additionally verified for every statement executed by `aippgx.IdempotencyStore` (4 queries) and `aippgx.LROStore` (14 queries), ensuring prepared statement caches in `pgx` never regress to sequential scans after the fifth execution.

## 1. Composite B-Tree `ResourceName` Mapping

Mapping a hierarchical API resource name (such as `orgs/{org}/resources/{resource}` or `publishers/{publisher}/books/{book}`) through `postgres.ResourceName` splits filters, `ORDER BY`, and `SELECT` lists into native typed columns instead of storing and scanning a single concatenated path string.

### Recommended Indexes

```sql
CREATE TABLE scoped_resources (
    org_id TEXT NOT NULL,
    resource_id TEXT NOT NULL,
    title TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (org_id, resource_id)
);

-- Required for LIKE prefix wildcards on databases with non-C (UTF-8 / ICU) collations.
CREATE INDEX idx_scoped_resources_org_res_pat
    ON scoped_resources (org_id, resource_id text_pattern_ops);
```

### Compiled SQL Shapes & Verified Plans

| API Operation | Compiled SQL | Verified Plan (PG 16 & PG 18) |
| :--- | :--- | :--- |
| Exact equality (`name = "orgs/org-05/resources/res-000042"`) | `"org_id" = $1 AND "resource_id" = $2` | Strict `Index Scan` / `Index Only Scan` on `scoped_resources_pkey` or `idx_scoped_resources_org_res_pat`; zero `Seq Scan` |
| `OR` collapse (`name = "..." OR name = "..."`) | `("org_id", "resource_id") IN (($1, $2), ($3, $4), ...)` | Strict `Index Scan` / `Index Only Scan` (same-org) or index/bitmap scan (cross-org); zero `Seq Scan` |
| Prefix wildcard (`name = "orgs/org-05/resources/rare-pre-*"`) | `"org_id" = $1 AND "resource_id" LIKE $2 ESCAPE '\'` | Strict `Index Scan` / `Index Only Scan` on `idx_scoped_resources_org_res_pat`; zero `Seq Scan` |
| Parent wildcard (`name = "orgs/org-05/resources/*"`) | `"org_id" = $1` | Strict `Index Scan` / `Index Only Scan`; zero `Seq Scan` |
| Parent wildcard + `ORDER BY name` | `WHERE "org_id" = $1 ORDER BY "org_id" ASC, "resource_id" ASC` | Strict `Index Scan` / `Index Only Scan` on `scoped_resources_pkey`; zero `Seq Scan`, zero `Sort` |
| Keyset pagination ASC (`ORDER BY name`) | `WHERE ("org_id", "resource_id") > ($1, $2) ORDER BY "org_id" ASC, "resource_id" ASC LIMIT $3` | Strict `Index Scan` / `Index Only Scan` on `scoped_resources_pkey`; zero `Seq Scan`, zero `Sort` |
| Keyset pagination DESC (`ORDER BY name desc`) | `WHERE ("org_id", "resource_id") < ($1, $2) ORDER BY "org_id" DESC, "resource_id" DESC LIMIT $3` | Strict `Index Scan` / `Index Only Scan` on `scoped_resources_pkey`; zero `Seq Scan`, zero `Sort` |

Additional compiler guarantees:

- Malformed or type-incompatible equality literals (for example, an invalid UUID for a `TypeUUID` column) compile directly to `FALSE` (or `TRUE` for null-safe `!=`) without hitting the index.
- Non-nullable component columns emit `<>` for `!=`; nullable columns emit `IS DISTINCT FROM` by default (opt out via `FilterOptions.DisableNullSafeNotEquals`).
- Range filters (`name > "orgs/org-05/resources/res-000042"`) emit row-value comparisons `("org_id", "resource_id") > ($1, $2)`.

## 2. Scalar B-Tree, `OR` to `IN` Collapse, and Prefix Wildcards

### Recommended Indexes

```sql
-- Multi-column B-tree: equality column first, range column second.
CREATE INDEX idx_items_cat_price
    ON items (category, price);

CREATE UNIQUE INDEX idx_items_sku
    ON items (sku);

-- Required for prefix LIKE on non-C collations.
CREATE INDEX idx_items_code_pat
    ON items (code text_pattern_ops);
```

### Compiled SQL Shapes & Verified Plans

- **Equality + range**: `category = "cat-05" AND price >= 100 AND price <= 150` compiles to `"category" = $1 AND "price" >= $2 AND "price" <= $3`, hitting `idx_items_cat_price` with zero `Seq Scan`.
- **`OR` to `IN` collapse** (default; opt out with `FilterOptions.DisableOrCollapse`): `sku = "SKU-000010" OR sku = "SKU-000500" OR sku = "SKU-003999"` collapses to `"sku" IN ($1, $2, $3)`, hitting `idx_items_sku` with zero `Seq Scan`.
- **Prefix wildcards**: `code = "RARE-PRE-*"` escapes `%`, `_`, and `\` inside the bind argument and compiles to `"code" LIKE $1 ESCAPE '\'`, hitting `idx_items_code_pat` with zero `Seq Scan`.

Null-safety note: on `Nullable: true` columns, `!=` compiles to `IS DISTINCT FROM` and `NOT (...)` compiles to `(...) IS NOT TRUE` by default. Mark `NOT NULL` columns with `Nullable: false` (the default) so the compiler emits `<>` directly.

## 3. GIN Indexes: Arrays, JSONB, `tsvector`, and `pg_trgm`

### Recommended Indexes

```sql
CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- Repeated scalar columns (KindArray)
CREATE INDEX idx_items_tags_gin
    ON items USING gin (tags array_ops);

-- JSONB with key existence (?, ?|) AND containment (@>)
CREATE INDEX idx_items_labels_gin
    ON items USING gin (labels jsonb_ops);

-- Smaller/faster JSONB index when only @> containment predicates are needed
CREATE INDEX idx_items_attrs_path
    ON items USING gin (attrs jsonb_path_ops);

-- Generated STORED tsvector for full-text search (KindTSVector)
-- search_vec TSVECTOR GENERATED ALWAYS AS (
--     to_tsvector('english', coalesce(title, '') || ' ' || coalesce(description, ''))
-- ) STORED
CREATE INDEX idx_items_search_gin
    ON items USING gin (search_vec);

-- Substring matching (KindTrigram)
CREATE INDEX idx_items_title_trgm
    ON items USING gin (title gin_trgm_ops);
```

### Compiled SQL Shapes & Verified Plans

| Column Kind | Filter Expression | Compiled SQL | Index Operator Class |
| :--- | :--- | :--- | :--- |
| `KindArray` | `tags:"rare-go"` | `"tags" @> ARRAY[$1]::text[]` | `gin (tags array_ops)` |
| `KindArray` (`OR` collapse) | `tags:"rare-go" OR tags:"rare-pg"` | `"tags" && ARRAY[$1, $2]::text[]` | `gin (tags array_ops)` |
| `KindJSONB` (`jsonb_ops`) | `labels:needle_k1` | `"labels" ? $1` | `gin (labels jsonb_ops)` |
| `KindJSONB` (`OR` collapse) | `labels:needle_k1 OR labels:needle_k2` | `"labels" ?\| ARRAY[$1, $2]::text[]` | `gin (labels jsonb_ops)` |
| `KindJSONB` (`jsonb_ops`) | `labels.env = "canary"` | `"labels" @> $1::jsonb` | `gin (labels jsonb_ops)` |
| `KindJSONB` (`jsonb_path_ops`) | `attrs.tier = "platinum"` | `"attrs" @> $1::jsonb` | `gin (attrs jsonb_path_ops)` |
| `KindTSVector` | `search:"arrakis sandworm"` | `"search_vec" @@ websearch_to_tsquery('english', $1)` | `gin (search_vec)` |
| `KindTrigram` | `title:"Zephyrus"` | `"title" ILIKE $1 ESCAPE '\'` | `gin (title gin_trgm_ops)` |

Operator-class trade-offs:

- Choose **`jsonb_ops`** when clients query key presence (`labels:k` / `labels:k1 OR labels:k2`) in addition to equality containment (`labels.k = "v"`).
- Choose **`jsonb_path_ops`** (`ColumnSpec.Index: postgres.IndexGINJSONBPathOps`) for smaller index size and faster `@>` containment queries when key-presence (`?`, `?|`) queries are not used.
- Ordering or range comparisons on JSONB subpaths (for example, `labels.score > 5` compiling to `("labels" ->> $1)::bigint > $2`) cannot use GIN; add an expression B-tree index on `(("labels" ->> 'score')::bigint)` if those paths are hot.
- `KindTSVector` defaults to `websearch_to_tsquery` (`TSQueryWebsearch`) and can be switched per column to `plainto_tsquery` (`TSQueryPlain`) or `phraseto_tsquery` (`TSQueryPhrase`) via `ColumnSpec.TSQueryMode`.
- `KindTrigram` emits `ILIKE` by default and switches to `LIKE` when `FilterOptions.CaseSensitiveTrigram` is `true`.

## 4. Zero-Sort Keyset Pagination

`Table.Order` and `Table.OrderRaw` automatically append the table's deterministic tie-breaker (defaulting to `PrimaryKey`) so every page boundary is strictly ordered.

### Default Uniform-Direction Tuple Seek

By default, `Table.Order` aligns appended tie-breaker directions to the direction of the last primary ordering term. When all terms share one direction and are non-nullable, `OrderClause.CanUseTupleSeek()` returns `true` and `Table.Paginate` emits a single PostgreSQL row-value comparison:

```sql
CREATE INDEX idx_items_created_id_desc
    ON items (created_at DESC, id DESC);
```

```sql
-- OrderRaw(ordering.MustParse("created_at desc")) + Paginate(...)
SELECT "id", "created_at"
FROM "items"
WHERE ("created_at", "id") < ($1, $2)
ORDER BY "created_at" DESC, "id" DESC
LIMIT $3
```

Verified plan: `Index Scan` on `idx_items_created_id_desc`, zero `Seq Scan`, zero `Sort`. PostgreSQL can also traverse an `(created_at ASC, id ASC)` index backward for `DESC, DESC` tuple seeks.

### Mixed-Direction Factored Seek (`PreserveTieBreakerDirection`)

When an existing index has mixed column directions (for example, `priority DESC, id ASC`), set `postgres.OrderOptions{PreserveTieBreakerDirection: true}`. `OrderClause.CanUseTupleSeek()` becomes `false`, and `Table.Paginate` / `postgres.CursorWhere` emits a factored disjunction with unique positional placeholders (so `Clause.QuestionSQL()` also succeeds without parameter duplication):

```sql
CREATE INDEX idx_items_prio_desc_id_asc
    ON items (priority DESC, id ASC);
```

```sql
-- OrderRaw(ordering.MustParse("priority desc"), OrderOptions{PreserveTieBreakerDirection: true})
SELECT "id", "priority"
FROM "items"
WHERE "priority" <= $1 AND ("priority" < $2 OR "id" > $3)
ORDER BY "priority" DESC, "id" ASC
LIMIT $4
```

Verified plan: `Index Scan` on `idx_items_prio_desc_id_asc`, zero `Seq Scan`, zero `Sort`.

Lookahead note: `Table.Paginate` requests `LIMIT PageSize + 1` by default (opt out via `PaginateOptions.DisableLookahead`) so `postgres.BuildPage` detects whether another page exists without a separate `COUNT(*)` query.

## 5. Partial Indexes for Soft Delete, Expiration, and Purge Queues

### Recommended Partial Indexes

```sql
-- Active listing queries (NotDeletedSQL + keyset order)
CREATE INDEX idx_items_active_created
    ON items (created_at DESC, id DESC)
    WHERE delete_time IS NULL;

-- Background expunge worker (PurgeDueWhere / ExpungeDue)
CREATE INDEX idx_items_purge_due
    ON items (purge_time)
    WHERE purge_time IS NOT NULL;

-- Background TTL expiration worker (ExpiredWhere / DeleteExpired)
CREATE INDEX idx_items_expire_time
    ON items (expire_time)
    WHERE expire_time IS NOT NULL;
```

### Compiled SQL Shapes & Verified Plans

- **Active list**: `Table.NotDeletedSQL()` emits `"delete_time" IS NULL`. Combined with `ORDER BY "created_at" DESC, "id" DESC LIMIT $1`, PostgreSQL uses `idx_items_active_created` with zero `Seq Scan` and zero `Sort`.
- **Purge due sweep**: `Table.PurgeDueWhere(cutoff)` emits `"purge_time" IS NOT NULL AND "purge_time" <= $1`, matching `idx_items_purge_due` with zero `Seq Scan`. `Table.ExpungeDue` with `BatchSize > 0` wraps the same predicate in a partition-safe `(ctid, tableoid)` CTE with optional `FOR UPDATE SKIP LOCKED` (`ExpungeDueOptions.SkipLocked`).
- **Expiration sweep**: `Table.ExpiredWhere(cutoff)` emits `"expire_time" IS NOT NULL AND "expire_time" <= $1`, matching `idx_items_expire_time` with zero `Seq Scan`. `Table.DeleteExpired` applies the same batched CTE pattern.

## 6. Revisions (`COALESCE` Alias & `latest`)

### Recommended Indexes

```sql
CREATE TABLE revisions (
    parent_id TEXT NOT NULL,
    revision_id TEXT NOT NULL,
    snapshot JSONB NOT NULL,
    create_time TIMESTAMPTZ NOT NULL,
    author TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (parent_id, revision_id)
);

-- Serves Revisions.Get(..., "latest") and Revisions.List(...) with zero Sort.
CREATE INDEX revisions_latest_idx
    ON revisions (parent_id, create_time DESC, revision_id ASC);

CREATE TABLE revision_aliases (
    parent_id TEXT NOT NULL,
    alias_id TEXT NOT NULL,
    revision_id TEXT NOT NULL,
    PRIMARY KEY (parent_id, alias_id),
    FOREIGN KEY (parent_id, revision_id)
        REFERENCES revisions (parent_id, revision_id)
        ON DELETE CASCADE
);
```

### Compiled SQL Shapes & Verified Plans

- **Named alias or concrete revision (`Revisions.Get(parent, "alias-0")`)**:

```sql
SELECT "revisions"."revision_id", "revisions"."snapshot"
FROM "revisions"
WHERE "revisions"."parent_id" = $1
  AND "revisions"."revision_id" = COALESCE(
      (SELECT "revision_aliases"."revision_id"
       FROM "revision_aliases"
       WHERE "revision_aliases"."parent_id" = $2
         AND "revision_aliases"."alias_id" = $3
       LIMIT 1),
      $4
  )
LIMIT 1
```

Verified plan: `Index Scan` on both `revision_aliases_pkey` and `revisions_pkey`, zero `Seq Scan` on either table.

- **Server `"latest"` alias (`Revisions.Get(parent, "latest")`)**:

```sql
SELECT "revision_id", "snapshot"
FROM "revisions"
WHERE "parent_id" = $1
ORDER BY "create_time" DESC, "revision_id" ASC
LIMIT 1
```

Verified plan: `Index Scan` on `revisions_latest_idx`, zero `Seq Scan`, zero `Sort`.

## 7. `BatchGet` Primary-Key Scans (`UNNEST WITH ORDINALITY`)

By default (`postgres.BindArray`), `postgres.BatchGet` and `Table.BatchGetComposite` bind one typed array parameter per primary-key column and preserve caller input order with `WITH ORDINALITY`:

```sql
SELECT "items"."id", "items"."title"
FROM "items"
INNER JOIN UNNEST($1::text[]) WITH ORDINALITY AS "_u"("_k0", "_ord")
    ON "items"."id" = "_u"."_k0"
ORDER BY "_u"."_ord" ASC
```

Verified plan: `Index Scan` on `items_pkey` (zero `Seq Scan`).

Why `BindArray` is the default:

- Constant parameter count per key column (`$1::text[]` for single PK, `$1::text[], $2::text[]` for composite PK), independent of batch size and well below PostgreSQL's 65,535 wire-protocol parameter limit (`postgres.MaxBatchParams`).
- Reuses one prepared statement shape across varying batch sizes.
- Use `postgres.BindScalars` (`VALUES ($1::text, 1), ...`) when writing `KindArray` columns in `BatchCreate` / `BatchUpdate` (PostgreSQL `UNNEST` flattens 2D arrays) or when targeting drivers without typed array binding.

## 8. `IdempotencyStore` & `LROStore` Custom and Generic Plans

`pgx` caches prepared statements automatically; after five executions, PostgreSQL may switch from custom plans to a generic plan where `$1`, `$2`, ... have unknown values at planning time. If a query omits the exact `WHERE` predicate of a partial index (for example, omitting `"target" <> ''` or `"expire_time" IS NOT NULL`), PostgreSQL cannot prove partial-index applicability under a generic plan and degrades to a `Seq Scan`.

Both `aippgx.IdempotencyStore` and `aippgx.LROStore` include explicit partial-index predicates in every query and are verified under **both** `force_custom_plan` and `force_generic_plan` in `TestExplainIndexPlans`.

### `IdempotencyStore` Indexes ([001_idempotency.sql](../postgres/pgx/migrations/001_idempotency.sql))

```sql
PRIMARY KEY ("scope", "request_id")

CREATE INDEX IF NOT EXISTS "aip_idempotency_records_expires_at_idx"
    ON "aip_idempotency_records" ("expires_at")
    WHERE "state" IN (2, 3) AND "expires_at" IS NOT NULL;

CREATE INDEX IF NOT EXISTS "aip_idempotency_records_lease_expires_at_idx"
    ON "aip_idempotency_records" ("lease_expires_at")
    WHERE "state" = 1 AND "lease_expires_at" IS NOT NULL;
```

Verified custom & generic plans:

| Operation | Index(es) Used | Guarantees |
| :--- | :--- | :--- |
| `Claim` select, `Complete`, `Release` | `aip_idempotency_records_pkey` | Zero `Seq Scan` |
| `DeleteExpired` | `aip_idempotency_records_expires_at_idx` + `aip_idempotency_records_lease_expires_at_idx` | Zero `Seq Scan` (both branches match partial predicates) |

### `LROStore` Indexes ([002_lro.sql](../postgres/pgx/migrations/002_lro.sql))

```sql
PRIMARY KEY ("name")

CREATE INDEX IF NOT EXISTS "aip_long_running_operations_parent_create_idx"
    ON "aip_long_running_operations" ("parent", "create_time" DESC, "name" DESC);

CREATE INDEX IF NOT EXISTS "aip_long_running_operations_create_idx"
    ON "aip_long_running_operations" ("create_time" DESC, "name" DESC);

CREATE INDEX IF NOT EXISTS "aip_long_running_operations_active_target_idx"
    ON "aip_long_running_operations" ("target", "create_time" DESC, "name" DESC)
    WHERE "target" <> '' AND NOT "done";

CREATE INDEX IF NOT EXISTS "aip_long_running_operations_expire_time_idx"
    ON "aip_long_running_operations" ("expire_time")
    WHERE "expire_time" IS NOT NULL;
```

Verified custom & generic plans:

| Operation | Index Used | Guarantees |
| :--- | :--- | :--- |
| `Get`, `GetForUpdate`, `UpdateMetadata`, `Cancel`, `Complete`, `PreemptActive`, `Delete` | `aip_long_running_operations_pkey` | Zero `Seq Scan` |
| `FindActiveTarget`, `ListActiveTarget` | `aip_long_running_operations_active_target_idx` | Zero `Seq Scan`, zero `Sort` |
| `ListActiveTargetForUpdate` | `aip_long_running_operations_active_target_idx` | Zero `Seq Scan` (locks in deterministic `name ASC` order to prevent deadlocks) |
| `ListByParent`, `ListByParentKeyset` (`("create_time", "name") < ($2, $3)`) | `aip_long_running_operations_parent_create_idx` | Zero `Seq Scan`, zero `Sort` |
| `ListAllParents` | `aip_long_running_operations_create_idx` | Zero `Seq Scan`, zero `Sort` |
| `DeleteExpired` | `aip_long_running_operations_expire_time_idx` | Zero `Seq Scan` |

## 9. `pgvector` HNSW via Extension Hooks (PostgreSQL 18)

Declare vector columns with `Kind: postgres.KindCustom`, `Type: postgres.MustParsePGType("vector(4)")`, and `Index: postgres.IndexHNSW` (or `postgres.IndexIVFFlat`), backed by an HNSW index matching your distance operator:

```sql
CREATE EXTENSION IF NOT EXISTS vector;

ALTER TABLE items ADD COLUMN embedding vector(4);

CREATE INDEX idx_items_vec_hnsw
    ON items USING hnsw (embedding vector_cosine_ops);
```

### Nearest-Neighbor `ORDER BY` (`postgres.OrderFunc`)

For approximate nearest-neighbor ranking (`ORDER BY "embedding" <=> $1::vector LIMIT $2`), register an `OrderFunc` in `OrderOptions.Custom` and set `DisableTieBreaker: true` so PostgreSQL can satisfy `ORDER BY ... LIMIT` directly from the HNSW index without a post-sort:

```go
ord, err := tbl.OrderRaw(
	ordering.MustParse("embedding"),
	postgres.OrderOptions{
		DisableTieBreaker: true,
		Custom: map[string]postgres.OrderFunc{
			"embedding": func(col *postgres.Column, dir ordering.Direction) (postgres.Clause, error) {
				sqlStr := col.SQL() + " <=> $1::vector"
				if dir == ordering.Desc {
					sqlStr += " DESC"
				}
				return postgres.Clause{SQL: sqlStr, Args: []any{"[0.5,0.5,0.5,0.5]"}}, nil
			},
		},
	},
)
```

Verified plan on PostgreSQL 18 (`pgvector/pgvector:pg18`): `Index Scan` on `idx_items_vec_hnsw`, zero `Seq Scan`, zero `Sort`.

### Custom Distance Predicates (`postgres.FilterColumnFunc`)

To filter on a vector column (or any PostgreSQL extension type) inside an AIP-160 filter expression, mark the column `Filterable: fields.Set(true)` and register a `postgres.FilterColumnFunc` in `FilterOptions.Columns`. The compiler automatically rebinds your 1-based `$1` placeholders into the surrounding `WHERE` clause:

```go
where, err := tbl.Filter(checkedFilter, postgres.FilterOptions{
	Columns: map[string]postgres.FilterColumnFunc{
		"embedding": func(_ *postgres.FilterContext, target postgres.FilterTarget) (postgres.Clause, error) {
			cmp := target.Expr.(*filtering.CheckedCompare)
			vec, _ := cmp.Value().AsString()
			return postgres.Clause{
				SQL:  target.Column.SQL() + " <=> $1::vector < 0.25",
				Args: []any{vec},
			}, nil
		},
	},
})
```
