# github.com/AndreiCocan/golang-aip/postgres

`package postgres` compiles API filters, ordering, keyset/offset pagination, field-mask projections, partial updates, upserts, lifecycle mutations, revision histories, and set-based batch operations into parameterized PostgreSQL SQL clauses. It depends only on the Go standard library and core `golang-aip`, with zero database driver runtime dependencies.

For index design, sargability, JSONB/GIN operator classes, and keyset tuple seek guidance, see the [PostgreSQL Indexing Guide](../docs/postgres-indexing.md).

## Installation

Requires Go 1.26.0 or later.

```bash
go get github.com/AndreiCocan/golang-aip/postgres
```

## Flat Style-A Overview

Everything lives in a single flat `package postgres` anchored on an immutable `*Table`:

- **Table definition and startup drift validation**: Declare column types, primary keys, tie-breakers, ETag column, and `ResourceName` mappings once with `NewTable` / `MustNewTable` (`TableConfig`, `ColumnSpec`, `ResourceName`). Validate API schemas against the table at startup via `Table.ValidateFilter` and `Table.ValidateOrder`.
- **Parameterized `Clause`**: Every builder returns a `Clause{SQL, Args}` with PostgreSQL positional placeholders (`$1, $2, ...`) and validated, quoted identifiers (`Ident`, `TableRef`, `PGType`). Shift numbering across composed statements with `Clause.Rebind` / `Clause.RebindFrom`, or convert to `?` placeholders for query builders with `Clause.QuestionSQL` / `Clause.Question` / `Clause.QuestionFrom`.
- **Filtering, ordering, and pagination**: `Table.Filter` / `Table.FilterString` compile scalar, array, JSONB, `tsvector`, `pg_trgm`, custom, and composite `ResourceName` predicates. `Table.Order` / `Table.OrderRaw` produce an `*OrderClause` consumed by `Table.Paginate`, and `BuildPage` trims lookahead rows and encodes the next opaque page token.
- **Projections and mutations**: `Table.SelectColumns` / `Table.SelectAll` compile `SELECT` lists (`SelectClause`); `Table.UpdateSet`, `Table.Upsert`, and `Table.ETagGuard` compile partial updates (including guarded JSONB `jsonb_set` writes), `INSERT ... ON CONFLICT`, and optimistic concurrency checks.
- **Lifecycle, revisions, and batching**: `Table.SoftDelete`, `Table.Undelete`, `Table.Expunge`, `Table.ExpungeDue`, `Table.DeleteExpired`, `Table.PurgePreview`, `Table.PurgeDelete`, `Table.NotDeletedSQL`, `Table.VisibilitySQL`, `Table.Revisions` (`Commit`, `Get`, `List`, `Rollback`, `Alias`, `Delete`, `DeleteAlias`), and set-based `BatchGet` / `BatchCreate` / `BatchUpdate` / `BatchDelete` / `BatchSoftDelete` (`BindArray` via `UNNEST` or `BindScalars` via `VALUES`).

All methods on `*Table` and `*Revisions` are immutable and safe for concurrent use.

## Recipes

### Define `*Table` and Check Schema Drift at Startup

Define the `books` table once at startup with `ResourceName` mappings so filters and sorts on `name` (`publishers/{publisher}/books/{book}`) and `author` (`authors/{author}`) compile to sargable B-tree predicates on `"publisher_id"`, `"book_id"`, and `"author_id"`:

```go
package librarydb

import (
	"github.com/AndreiCocan/golang-aip/fields"
	"github.com/AndreiCocan/golang-aip/filtering"
	"github.com/AndreiCocan/golang-aip/ordering"
	"github.com/AndreiCocan/golang-aip/postgres"
	"github.com/AndreiCocan/golang-aip/resourcename"
)

func NewBooksTable() (*postgres.Table, *filtering.Schema, *ordering.Schema, *fields.Schema, error) {
	bookPattern := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	authorPattern := resourcename.MustCompile("authors/{author}")

	tbl := postgres.MustNewTable(postgres.TableConfig{
		Table: "books",
		Columns: []postgres.ColumnSpec{
			{FieldPath: "publisher_id", Column: "publisher_id", Type: postgres.TypeText},
			{FieldPath: "book_id", Column: "book_id", Type: postgres.TypeText},
			{FieldPath: "author_id", Column: "author_id", Type: postgres.TypeText},
			{FieldPath: "title", Column: "title", Type: postgres.TypeText, Kind: postgres.KindTrigram},
			{FieldPath: "rating", Column: "rating", Type: postgres.TypeInt},
			{FieldPath: "labels", Column: "labels", Kind: postgres.KindJSONB},
			{FieldPath: "etag", Column: "etag", Type: postgres.TypeText},
			{FieldPath: "create_time", Column: "create_time", Type: postgres.TypeTimestamptz},
			{FieldPath: "delete_time", Column: "delete_time", Type: postgres.TypeTimestamptz, Nullable: true},
			{FieldPath: "purge_time", Column: "purge_time", Type: postgres.TypeTimestamptz, Nullable: true},
		},
		PrimaryKey: []string{"publisher_id", "book_id"},
		ResourceNames: []postgres.ResourceName{
			{
				FieldPath: "name",
				Pattern:   bookPattern,
				Columns:   map[string]string{"publisher": "publisher_id", "book": "book_id"},
			},
			{
				FieldPath: "author",
				Pattern:   authorPattern,
				Columns:   map[string]string{"author": "author_id"},
			},
		},
	})

	filterSchema := filtering.MustNewSchema([]filtering.FieldSpec{
		{Name: "name", Type: filtering.StringType()},
		{Name: "author", Type: filtering.StringType()},
		{Name: "title", Type: filtering.StringType()},
		{Name: "rating", Type: filtering.Int64Type()},
		{Name: "labels", Type: filtering.MapTypeWithKeys(filtering.TypeString, filtering.StringType(), "lang")},
	})
	orderSchema := ordering.MustNewSchema(ordering.SchemaConfig{
		Fields:       ordering.Paths("rating", "title", "create_time", "publisher_id", "book_id"),
		DefaultOrder: "rating desc",
	})
	fieldSchema := fields.MustNewSchema([]fields.FieldSpec{
		{Name: "name", Kind: fields.KindScalar, Behaviors: fields.BehaviorIdentifier},
		{Name: "title", Kind: fields.KindScalar, Behaviors: fields.BehaviorRequired},
		{Name: "rating", Kind: fields.KindScalar},
		{Name: "labels", Kind: fields.KindMap},
	})

	if err := tbl.ValidateFilter(filterSchema); err != nil {
		return nil, nil, nil, nil, err
	}
	if err := tbl.ValidateOrder(orderSchema); err != nil {
		return nil, nil, nil, nil, err
	}
	return tbl, filterSchema, orderSchema, fieldSchema, nil
}
```

### `pgx/v5` (Native `$1..$N` Placeholders)

Compose `FilterString`, `Order`, and `Paginate` with contiguous `$N` offsets and pass the SQL and arguments directly to `pgxpool.Pool.Query`, then finish the page with `postgres.BuildPage`:

```go
package librarydb

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/AndreiCocan/golang-aip/filtering"
	"github.com/AndreiCocan/golang-aip/ordering"
	"github.com/AndreiCocan/golang-aip/pagination"
	"github.com/AndreiCocan/golang-aip/postgres"
)

type BookRow struct {
	PublisherID string
	BookID      string
	Title       string
	Rating      int64
}

func ListBooksPGX(
	ctx context.Context,
	pool *pgxpool.Pool,
	tbl *postgres.Table,
	fs *filtering.Schema,
	os *ordering.Schema,
	pager *pagination.Pager,
	publisherID, filterStr, orderBy string,
	pageReq pagination.Request,
) (pagination.Page[BookRow], error) {
	resolved, err := pager.Parse(pageReq)
	if err != nil {
		return pagination.Page[BookRow]{}, err
	}

	notDel, err := tbl.NotDeletedSQL()
	if err != nil {
		return pagination.Page[BookRow]{}, err
	}

	// Reserve $1 for the parent publisher_id predicate.
	where, err := tbl.FilterString(fs, filterStr, postgres.FilterOptions{Offset: 2})
	if err != nil {
		return pagination.Page[BookRow]{}, err
	}

	orderPlan, err := os.Parse(orderBy)
	if err != nil {
		return pagination.Page[BookRow]{}, err
	}
	ord, err := tbl.Order(orderPlan)
	if err != nil {
		return pagination.Page[BookRow]{}, err
	}

	pq, err := tbl.Paginate(ord, resolved, postgres.PaginateOptions{
		Offset: 2 + len(where.Args),
	})
	if err != nil {
		return pagination.Page[BookRow]{}, err
	}

	var b strings.Builder
	b.WriteString(`SELECT "publisher_id", "book_id", "title", "rating" FROM `)
	b.WriteString(tbl.Ref().SQL())
	b.WriteString(` WHERE "publisher_id" = $1 AND `)
	b.WriteString(notDel)
	if !where.IsEmpty() {
		b.WriteString(" AND (")
		b.WriteString(where.SQL)
		b.WriteByte(')')
	}
	if pq.HasSeek() {
		b.WriteString(" AND (")
		b.WriteString(pq.Seek().SQL)
		b.WriteByte(')')
	}
	b.WriteByte(' ')
	b.WriteString(pq.Tail().SQL)

	args := make([]any, 0, 1+len(where.Args)+len(pq.Seek().Args)+len(pq.Tail().Args))
	args = append(args, publisherID)
	args = append(args, where.Args...)
	args = append(args, pq.Seek().Args...)
	args = append(args, pq.Tail().Args...)

	rows, err := pool.Query(ctx, b.String(), args...)
	if err != nil {
		return pagination.Page[BookRow]{}, err
	}
	defer rows.Close()

	var items []BookRow
	for rows.Next() {
		var r BookRow
		if err := rows.Scan(&r.PublisherID, &r.BookID, &r.Title, &r.Rating); err != nil {
			return pagination.Page[BookRow]{}, err
		}
		items = append(items, r)
	}
	if err := rows.Err(); err != nil {
		return pagination.Page[BookRow]{}, err
	}

	return postgres.BuildPage(pager, pq, items, func(r BookRow, field string) (pagination.KeyValue, error) {
		switch field {
		case "rating":
			return pagination.KeyFrom(r.Rating)
		case "title":
			return pagination.KeyFrom(r.Title)
		case "publisher_id":
			return pagination.KeyFrom(r.PublisherID)
		case "book_id":
			return pagination.KeyFrom(r.BookID)
		default:
			return pagination.NullKey(), nil
		}
	})
}
```

### `database/sql` (`pgx/v5/stdlib` or `lib/pq`)

Because `Clause` emits standard PostgreSQL `$1..$N` placeholders, it works unchanged with `database/sql` drivers (`github.com/jackc/pgx/v5/stdlib`, `github.com/lib/pq`):

```go
package librarydb

import (
	"context"
	"database/sql"
	"time"

	"github.com/AndreiCocan/golang-aip/etag"
	"github.com/AndreiCocan/golang-aip/lifecycle"
	"github.com/AndreiCocan/golang-aip/postgres"
)

func SoftDeleteBookSQL(
	ctx context.Context,
	db *sql.DB,
	tbl *postgres.Table,
	publisherID, bookID string,
	expected etag.ETag,
) (int64, error) {
	now := time.Now().UTC()
	state := lifecycle.SoftDeleteState{
		DeleteTime: now,
		PurgeTime:  now.Add(30 * 24 * time.Hour),
	}
	c, err := tbl.SoftDelete([]any{publisherID, bookID}, state, postgres.SoftDeleteOptions{
		ETag: expected,
	})
	if err != nil {
		return 0, err
	}
	res, err := db.ExecContext(ctx, c.SQL, c.Args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func BatchGetBooksSQL(ctx context.Context, db *sql.DB, tbl *postgres.Table, bookIDs []string) (*sql.Rows, error) {
	// Use BindScalars when your database/sql driver does not natively encode
	// Go slices into PostgreSQL typed array parameters without a wrapper.
	c, err := postgres.BatchGet(tbl, bookIDs, postgres.BatchGetOptions{
		Columns:  []string{"book_id", "title", "rating"},
		BindMode: postgres.BindScalars,
	})
	if err != nil {
		return nil, err
	}
	return db.QueryContext(ctx, c.SQL, c.Args...)
}
```

### `squirrel`

Compile `where`, `ord`, and `pq` with default 1-based offsets, convert each clause to `?` placeholders with `Clause.QuestionSQL()`, extract projected columns from `SelectClause.Columns`, and pass `OrderClause.Items()` to `squirrel` configured with `sq.Dollar`:

```go
package librarydb

import (
	sq "github.com/Masterminds/squirrel"

	"github.com/AndreiCocan/golang-aip/fields"
	"github.com/AndreiCocan/golang-aip/filtering"
	"github.com/AndreiCocan/golang-aip/ordering"
	"github.com/AndreiCocan/golang-aip/pagination"
	"github.com/AndreiCocan/golang-aip/postgres"
)

func BuildListBooksSquirrel(
	tbl *postgres.Table,
	fieldSchema *fields.Schema,
	filterSchema *filtering.Schema,
	orderSchema *ordering.Schema,
	readMask fields.Mask,
	filterStr, orderBy string,
	resolved pagination.Resolved,
) (string, []any, error) {
	readPlan, err := fieldSchema.ResolveRead(readMask)
	if err != nil {
		return "", nil, err
	}
	sel, err := tbl.SelectColumns(readPlan, postgres.SelectOptions{
		AlwaysSelectPK: true,
	})
	if err != nil {
		return "", nil, err
	}
	cols := make([]string, len(sel.Columns))
	for i, col := range sel.Columns {
		cols[i] = col.SQL()
	}

	where, err := tbl.FilterString(filterSchema, filterStr)
	if err != nil {
		return "", nil, err
	}
	orderPlan, err := orderSchema.Parse(orderBy)
	if err != nil {
		return "", nil, err
	}
	ord, err := tbl.Order(orderPlan)
	if err != nil {
		return "", nil, err
	}
	pq, err := tbl.Paginate(ord, resolved)
	if err != nil {
		return "", nil, err
	}

	notDel, err := tbl.NotDeletedSQL()
	if err != nil {
		return "", nil, err
	}

	psql := sq.StatementBuilder.PlaceholderFormat(sq.Dollar)
	q := psql.Select(cols...).
		From(tbl.Ref().FromSQL()).
		Where(notDel)

	if !where.IsEmpty() {
		qSQL, err := where.QuestionSQL()
		if err != nil {
			return "", nil, err
		}
		q = q.Where(qSQL, where.Args...)
	}
	if pq.HasSeek() {
		seek := pq.Seek()
		seekSQL, err := seek.QuestionSQL()
		if err != nil {
			return "", nil, err
		}
		q = q.Where(seekSQL, seek.Args...)
	}

	items := ord.Items()
	if len(items.Args) > 0 {
		itemsSQL, err := items.QuestionSQL()
		if err != nil {
			return "", nil, err
		}
		q = q.OrderByClause(itemsSQL, items.Args...)
	} else {
		q = q.OrderBy(items.SQL)
	}

	q = q.Limit(uint64(pq.FetchLimit()))
	if pq.UsesOffset() {
		q = q.Offset(uint64(pq.Offset()))
	}
	return q.ToSql()
}
```

### `bun`

Feed `Clause.QuestionSQL()` into `bun.SelectQuery.Where` and `OrderClause.Items()` into `OrderExpr`:

```go
package librarydb

import (
	"context"

	"github.com/uptrace/bun"

	"github.com/AndreiCocan/golang-aip/filtering"
	"github.com/AndreiCocan/golang-aip/ordering"
	"github.com/AndreiCocan/golang-aip/pagination"
	"github.com/AndreiCocan/golang-aip/postgres"
)

func ListBooksBun(
	ctx context.Context,
	db *bun.DB,
	tbl *postgres.Table,
	filterSchema *filtering.Schema,
	orderSchema *ordering.Schema,
	publisherID, filterStr, orderBy string,
	resolved pagination.Resolved,
) ([]BookRow, error) {
	where, err := tbl.FilterString(filterSchema, filterStr)
	if err != nil {
		return nil, err
	}
	orderPlan, err := orderSchema.Parse(orderBy)
	if err != nil {
		return nil, err
	}
	ord, err := tbl.Order(orderPlan)
	if err != nil {
		return nil, err
	}
	pq, err := tbl.Paginate(ord, resolved)
	if err != nil {
		return nil, err
	}
	notDel, err := tbl.NotDeletedSQL()
	if err != nil {
		return nil, err
	}

	var rows []BookRow
	q := db.NewSelect().
		Model(&rows).
		Where(`"publisher_id" = ?`, publisherID).
		Where(notDel)

	if !where.IsEmpty() {
		wSQL, err := where.QuestionSQL()
		if err != nil {
			return nil, err
		}
		q = q.Where(wSQL, where.Args...)
	}
	if pq.HasSeek() {
		seek := pq.Seek()
		sSQL, err := seek.QuestionSQL()
		if err != nil {
			return nil, err
		}
		q = q.Where(sSQL, seek.Args...)
	}

	items := ord.Items()
	if len(items.Args) > 0 {
		oSQL, err := items.QuestionSQL()
		if err != nil {
			return nil, err
		}
		q = q.OrderExpr(oSQL, items.Args...)
	} else {
		q = q.OrderExpr(items.SQL)
	}

	q = q.Limit(int(pq.FetchLimit()))
	if pq.UsesOffset() {
		q = q.Offset(int(pq.Offset()))
	}
	if err := q.Scan(ctx); err != nil {
		return nil, err
	}
	return rows, nil
}
```

### `sqlc` (Static CRUD + Dynamic Style-A Clauses via `Clause.Rebind`)

Keep static CRUD queries (`GetBook`, `CreateBook`, `DeleteBook`) generated by `sqlc`, and pair them on the same `*pgxpool.Pool` or `pgx.Tx` with dynamic `Table.UpdateSet` or `Table.Filter` / `Table.Paginate` clauses. Use `Clause.Rebind` whenever you splice an already-compiled 1-based clause behind static `$1..$K` parameters:

```go
package librarydb

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/AndreiCocan/golang-aip/etag"
	"github.com/AndreiCocan/golang-aip/fields"
	"github.com/AndreiCocan/golang-aip/postgres"
)

// Static CRUD methods live in sqlc-generated Queries (for example, queries.GetBook).
// Dynamic field-mask updates compile SET + ETagGuard safely via Table.UpdateSet.
func PatchBookWithSQLCPool(
	ctx context.Context,
	pool *pgxpool.Pool,
	tbl *postgres.Table,
	plan *fields.UpdatePlan,
	publisherID, bookID string,
	values postgres.Values,
	expectedETag, newETag etag.ETag,
) (int64, error) {
	// Static primary-key WHERE binds $1 (publisher_id) and $2 (book_id),
	// so start SET and ETagGuard placeholders at $3.
	upd, err := tbl.UpdateSet(plan, values, postgres.UpdateOptions{
		Offset:       3,
		ExpectedETag: expectedETag,
		NewETag:      newETag,
	})
	if err != nil {
		return 0, err
	}
	if upd.IsNoOp() {
		return 0, nil
	}

	var b strings.Builder
	b.WriteString("UPDATE ")
	b.WriteString(tbl.Ref().SQL())
	b.WriteString(" SET ")
	b.WriteString(upd.Set.SQL)
	b.WriteString(` WHERE "publisher_id" = $1 AND "book_id" = $2`)
	if upd.HasETagGuard() {
		b.WriteString(" AND ")
		b.WriteString(upd.ETagGuard.SQL)
	}

	args := make([]any, 0, 2+len(upd.Args()))
	args = append(args, publisherID, bookID)
	args = append(args, upd.Args()...)

	tag, err := pool.Exec(ctx, b.String(), args...)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// Rebind shifts a precompiled 1-based filter Clause behind static $1..$K parameters.
func appendDynamicFilter(staticSQL string, staticArgs []any, filterClause postgres.Clause) (string, []any, error) {
	if filterClause.IsEmpty() {
		return staticSQL, staticArgs, nil
	}
	rebound, err := filterClause.Rebind(len(staticArgs) + 1)
	if err != nil {
		return "", nil, err
	}
	args := make([]any, 0, len(staticArgs)+len(rebound.Args))
	args = append(args, staticArgs...)
	args = append(args, rebound.Args...)
	return staticSQL + " AND (" + rebound.SQL + ")", args, nil
}
```
