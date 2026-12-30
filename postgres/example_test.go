package postgres_test

import (
	"fmt"
	"strings"
	"time"

	"github.com/AndreiCocan/golang-aip/etag"
	"github.com/AndreiCocan/golang-aip/fields"
	"github.com/AndreiCocan/golang-aip/filtering"
	"github.com/AndreiCocan/golang-aip/lifecycle"
	"github.com/AndreiCocan/golang-aip/ordering"
	"github.com/AndreiCocan/golang-aip/pagination"
	"github.com/AndreiCocan/golang-aip/postgres"
	"github.com/AndreiCocan/golang-aip/resourcename"
)

func exampleBooksTable() *postgres.Table {
	bookPattern := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	authorPattern := resourcename.MustCompile("authors/{author}")
	return postgres.MustNewTable(postgres.TableConfig{
		Table: "books",
		Columns: []postgres.ColumnSpec{
			{FieldPath: "publisher_id", Column: "publisher_id", Type: postgres.TypeText},
			{FieldPath: "book_id", Column: "book_id", Type: postgres.TypeText},
			{FieldPath: "author_id", Column: "author_id", Type: postgres.TypeText},
			{FieldPath: "title", Column: "title", Type: postgres.TypeText},
			{FieldPath: "rating", Column: "rating", Type: postgres.TypeInt},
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
}

func exampleBooksFilterSchema() *filtering.Schema {
	return filtering.MustNewSchema([]filtering.FieldSpec{
		{Name: "name", Type: filtering.StringType()},
		{Name: "author", Type: filtering.StringType()},
		{Name: "title", Type: filtering.StringType()},
		{Name: "rating", Type: filtering.Int64Type()},
	})
}

func exampleBooksFieldSchema() *fields.Schema {
	return fields.MustNewSchema([]fields.FieldSpec{
		{Name: "name", Kind: fields.KindScalar, Behaviors: fields.BehaviorIdentifier},
		{Name: "title", Kind: fields.KindScalar, Behaviors: fields.BehaviorRequired},
		{Name: "rating", Kind: fields.KindScalar},
	})
}

func Example() {
	// Compile an AIP-160 filter string directly into a parameterized PostgreSQL WHERE clause.
	tbl := postgres.MustNewTable(postgres.TableConfig{
		Table: "books",
		Columns: []postgres.ColumnSpec{
			{FieldPath: "book_id", Column: "book_id", Type: postgres.TypeText},
			{FieldPath: "title", Column: "title", Type: postgres.TypeText},
			{FieldPath: "rating", Column: "rating", Type: postgres.TypeInt},
		},
		PrimaryKey: []string{"book_id"},
	})
	fs := filtering.MustNewSchema([]filtering.FieldSpec{
		{Name: "title", Type: filtering.StringType()},
		{Name: "rating", Type: filtering.Int64Type()},
	})

	where, err := tbl.FilterString(fs, `rating >= 4 AND title = "Les Miserables"`)
	if err != nil {
		panic(err)
	}
	fmt.Println(where.SQL)
	fmt.Println(where.Args)
	// Output:
	// "rating" >= $1 AND "title" = $2
	// [4 Les Miserables]
}

func ExampleTable_FilterString_resourceName() {
	// ResourceName mappings compile primary names and FK references into B-tree sargable predicates.
	tbl := exampleBooksTable()
	where, err := tbl.FilterString(
		exampleBooksFilterSchema(),
		`name = "publishers/acme/books/les-miserables" AND author = "authors/victor-hugo"`,
	)
	if err != nil {
		panic(err)
	}
	fmt.Println(where.SQL)
	fmt.Println(where.Args)
	// Output:
	// ("publisher_id" = $1 AND "book_id" = $2) AND "author_id" = $3
	// [acme les-miserables victor-hugo]
}

func ExampleTable_Filter_extensions() {
	// Combine JSONB, Array, TSVector, Trigram, and custom FilterColumnFunc hooks in one Table.
	tbl := postgres.MustNewTable(postgres.TableConfig{
		Table: "books",
		Columns: []postgres.ColumnSpec{
			{FieldPath: "book_id", Column: "book_id", Type: postgres.TypeText},
			{FieldPath: "labels", Column: "labels", Kind: postgres.KindJSONB},
			{FieldPath: "tags", Column: "tags", ElementType: postgres.TypeText, Kind: postgres.KindArray},
			{FieldPath: "search_doc", Column: "search_doc", Kind: postgres.KindTSVector},
			{FieldPath: "title", Column: "title", Type: postgres.TypeText, Kind: postgres.KindTrigram},
			{FieldPath: "embedding", Column: "embedding", Type: postgres.TypeText, Kind: postgres.KindCustom, Filterable: fields.Set(true)},
		},
		PrimaryKey: []string{"book_id"},
	})
	fs := filtering.MustNewSchema(
		[]filtering.FieldSpec{
			{Name: "labels", Type: filtering.MapTypeWithKeys(filtering.TypeString, filtering.StringType(), "lang")},
			{Name: "tags", Type: filtering.RepeatedType(filtering.StringType())},
			{Name: "search_doc", Type: filtering.StringType()},
			{Name: "title", Type: filtering.StringType()},
			{Name: "embedding", Type: filtering.StringType()},
		},
	)

	f := fs.MustParse(`labels.lang = "fr" AND tags:"classic" AND search_doc:"hugo" AND title = "*Miserables*" AND embedding = "[0.1,0.2]"`)
	where, err := tbl.Filter(f, postgres.FilterOptions{
		Columns: map[string]postgres.FilterColumnFunc{
			"embedding": func(_ *postgres.FilterContext, target postgres.FilterTarget) (postgres.Clause, error) {
				cmp := target.Expr.(*filtering.CheckedCompare)
				vec, _ := cmp.Value().AsString()
				return postgres.Clause{
					SQL:  target.Column.SQL() + " <-> $1::vector < 0.25",
					Args: []any{vec},
				}, nil
			},
		},
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(where.SQL)
	fmt.Println(len(where.Args))
	// Output:
	// "labels" @> $1::jsonb AND "tags" @> ARRAY[$2]::text[] AND "search_doc" @@ websearch_to_tsquery('simple', $3) AND "title" LIKE $4 ESCAPE '\' AND "embedding" <-> $5::vector < 0.25
	// 5
}

func ExampleTable_ValidateFilter() {
	// Catch API-to-database schema drift at startup with ValidateFilter and ValidateOrder.
	tbl := exampleBooksTable()
	orderSchema := ordering.MustNewSchema(ordering.SchemaConfig{
		Fields: ordering.Paths("rating", "title", "publisher_id", "book_id"),
	})

	fmt.Println("filter valid:", tbl.ValidateFilter(exampleBooksFilterSchema()))
	fmt.Println("order valid:", tbl.ValidateOrder(orderSchema))
	// Output:
	// filter valid: <nil>
	// order valid: <nil>
}

func ExampleTable_SelectColumns() {
	// Compile a fields.ReadPlan into a SELECT list, keeping primary key and ETag columns selected.
	tbl := exampleBooksTable()
	plan, err := exampleBooksFieldSchema().ResolveRead(fields.MustParse("title"))
	if err != nil {
		panic(err)
	}
	sel, err := tbl.SelectColumns(plan, postgres.SelectOptions{
		AlwaysSelectPK:   true,
		AlwaysSelectETag: true,
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(sel.Clause.SQL)
	// Output:
	// "publisher_id", "book_id", "title", "etag"
}

func ExampleTable_Order() {
	// Order aligns primary-key tie-breaker directions with single-direction sorts for tuple seeks.
	tbl := exampleBooksTable()
	orderSchema := ordering.MustNewSchema(ordering.SchemaConfig{
		Fields: ordering.Paths("rating", "publisher_id", "book_id"),
	})
	plan := orderSchema.MustParse("rating desc")
	ord, err := tbl.Order(plan)
	if err != nil {
		panic(err)
	}
	fmt.Println(ord.Clause().SQL)
	// Output:
	// ORDER BY "rating" DESC, "publisher_id" DESC, "book_id" DESC
}

func ExampleTable_Paginate() {
	// Compile a PostgreSQL tuple seek predicate and build the next page token with BuildPage.
	tbl := exampleBooksTable()
	pager := pagination.MustNewPager(
		pagination.MustNewAESGCM(make([]byte, 32)),
		pagination.PagerConfig{DefaultPageSize: 2, MaxPageSize: 10, DisableExpiry: true},
	)
	ord, err := tbl.OrderRaw(ordering.MustParse("rating desc"))
	if err != nil {
		panic(err)
	}
	pq, err := tbl.Paginate(ord, pagination.Resolved{
		PageSize: 2,
		Cursor: pagination.Cursor{
			Keys: []pagination.KeyValue{
				pagination.Int64Key(5),
				pagination.StringKey("acme"),
				pagination.StringKey("les-miserables"),
			},
		},
	})
	if err != nil {
		panic(err)
	}

	type bookRow struct {
		PublisherID string
		BookID      string
		Rating      int64
	}
	rows := []bookRow{
		{PublisherID: "acme", BookID: "germinal", Rating: 4},
		{PublisherID: "acme", BookID: "candide", Rating: 4},
		{PublisherID: "acme", BookID: "bel-ami", Rating: 3},
	}
	page, err := postgres.BuildPage(pager, pq, rows, func(r bookRow, field string) (pagination.KeyValue, error) {
		switch field {
		case "rating":
			return pagination.KeyFrom(r.Rating)
		case "publisher_id":
			return pagination.KeyFrom(r.PublisherID)
		case "book_id":
			return pagination.KeyFrom(r.BookID)
		default:
			return pagination.NullKey(), nil
		}
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(pq.Seek().SQL)
	fmt.Println(pq.Tail().SQL)
	fmt.Println("items:", len(page.Items), "has next:", page.NextPageToken != "")
	// Output:
	// ("rating", "publisher_id", "book_id") < ($1, $2, $3)
	// ORDER BY "rating" DESC, "publisher_id" DESC, "book_id" DESC LIMIT $4
	// items: 2 has next: true
}

func ExampleTable_UpdateSet() {
	// Bind partial UPDATE SET and ETagGuard placeholders contiguously starting at Offset.
	tbl := exampleBooksTable()
	plan, err := exampleBooksFieldSchema().ResolveUpdate(fields.MustParse("title,rating"))
	if err != nil {
		panic(err)
	}
	upd, err := tbl.UpdateSet(
		plan,
		postgres.Values{"title": "Les Miserables (Annotated)", "rating": 5},
		postgres.UpdateOptions{
			Offset:       3,
			ExtraSetExpr: map[string]string{"create_time": "now()"},
			NewETag:      etag.MustNewStrong("v2"),
			ExpectedETag: etag.MustNewStrong("v1"),
		},
	)
	if err != nil {
		panic(err)
	}
	fmt.Println("SET:", upd.Set.SQL)
	fmt.Println("GUARD:", upd.ETagGuard.SQL)
	fmt.Println("ARGS:", upd.Args())
	// Output:
	// SET: "title" = $3, "rating" = $4, "etag" = $5, "create_time" = now()
	// GUARD: "etag" = $6
	// ARGS: [Les Miserables (Annotated) 5 "v2" "v1"]
}

func ExampleTable_Upsert() {
	// Compile INSERT ... ON CONFLICT DO UPDATE for allow_missing updates from create and update plans.
	tbl := exampleBooksTable()
	fs := exampleBooksFieldSchema()
	createPlan, err := fs.ResolveCreate(fields.CreateOptions{
		Truthy: func(path string) bool { return path == "title" },
	})
	if err != nil {
		panic(err)
	}
	updatePlan, err := fs.ResolveUpdate(fields.MustParse("title,rating"))
	if err != nil {
		panic(err)
	}

	up, err := tbl.Upsert(
		createPlan,
		updatePlan,
		postgres.Values{"title": "Les Miserables", "rating": 5},
		postgres.UpsertOptions{
			InsertSet: map[string]any{"publisher_id": "acme", "book_id": "les-miserables"},
		},
	)
	if err != nil {
		panic(err)
	}
	fmt.Println(up.Clause.SQL)
	// Output:
	// INSERT INTO "books" ("publisher_id", "book_id", "title", "rating") VALUES ($1, $2, $3, $4) ON CONFLICT ("publisher_id", "book_id") DO UPDATE SET "title" = $5, "rating" = $6
}

func ExampleTable_SoftDelete() {
	// Compile a soft-delete UPDATE with ETag check and a dry-run PurgePreview query pair.
	tbl := exampleBooksTable()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	state := lifecycle.SoftDeleteState{
		DeleteTime: now,
		PurgeTime:  now.Add(30 * 24 * time.Hour),
	}
	sd, err := tbl.SoftDelete([]any{"acme", "les-miserables"}, state, postgres.SoftDeleteOptions{
		ETag: etag.MustParse(`"v1"`),
	})
	if err != nil {
		panic(err)
	}

	where, err := tbl.FilterString(exampleBooksFilterSchema(), `rating <= 2`)
	if err != nil {
		panic(err)
	}
	preview, err := tbl.PurgePreview(where, postgres.PurgePreviewOptions{MaxSampleSize: 5})
	if err != nil {
		panic(err)
	}

	fmt.Println(sd.SQL)
	fmt.Println(preview.Count.SQL)
	fmt.Println(preview.Sample.SQL)
	// Output:
	// UPDATE "books" SET "delete_time" = $1, "purge_time" = $2 WHERE "publisher_id" = $3 AND "book_id" = $4 AND "delete_time" IS NULL AND "etag" = $5
	// SELECT COUNT(*) FROM "books" WHERE ("rating" <= $1)
	// SELECT "publisher_id", "book_id" FROM "books" WHERE ("rating" <= $1) ORDER BY "publisher_id" ASC, "book_id" ASC LIMIT $2
}

func ExampleRevisions_Get() {
	// Resolve the "latest" revision alias into a deterministic ORDER BY ... LIMIT 1 lookup.
	revTable := postgres.MustNewTable(postgres.TableConfig{
		Table: "book_revisions",
		Columns: []postgres.ColumnSpec{
			{FieldPath: "publisher_id", Column: "publisher_id", Type: postgres.TypeText},
			{FieldPath: "book_id", Column: "book_id", Type: postgres.TypeText},
			{FieldPath: "revision_id", Column: "revision_id", Type: postgres.TypeText},
			{FieldPath: "snapshot", Column: "snapshot", Kind: postgres.KindJSONB},
			{FieldPath: "create_time", Column: "create_time", Type: postgres.TypeTimestamptz},
		},
		PrimaryKey: []string{"publisher_id", "book_id", "revision_id"},
	})
	revs := revTable.MustRevisions(postgres.RevisionsConfig{
		ParentFields: []string{"publisher_id", "book_id"},
	})
	c, err := revs.Get([]any{"acme", "les-miserables"}, "latest", postgres.RevisionGetOptions{
		Columns: []string{"revision_id", "snapshot"},
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(c.SQL)
	// Output:
	// SELECT "revision_id", "snapshot" FROM "book_revisions" WHERE "publisher_id" = $1 AND "book_id" = $2 ORDER BY "create_time" DESC, "revision_id" ASC LIMIT 1
}

func ExampleBatchGet() {
	// Compare array UNNEST binding (default) vs scalar VALUES binding for order-preserving BatchGet.
	tbl := postgres.MustNewTable(postgres.TableConfig{
		Table: "books",
		Columns: []postgres.ColumnSpec{
			{FieldPath: "book_id", Column: "book_id", Type: postgres.TypeText},
			{FieldPath: "title", Column: "title", Type: postgres.TypeText},
		},
		PrimaryKey: []string{"book_id"},
	})
	unnest, err := postgres.BatchGet(tbl, []string{"les-miserables", "candide"}, postgres.BatchGetOptions{
		Columns: []string{"book_id", "title"},
	})
	if err != nil {
		panic(err)
	}
	scalars, err := postgres.BatchGet(tbl, []string{"les-miserables", "candide"}, postgres.BatchGetOptions{
		Columns:  []string{"book_id", "title"},
		BindMode: postgres.BindScalars,
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(unnest.SQL)
	fmt.Println(scalars.SQL)
	// Output:
	// SELECT "books"."book_id", "books"."title" FROM "books" INNER JOIN UNNEST($1::text[]) WITH ORDINALITY AS "_u"("_k0", "_ord") ON "books"."book_id" = "_u"."_k0" ORDER BY "_u"."_ord" ASC
	// SELECT "books"."book_id", "books"."title" FROM "books" INNER JOIN (VALUES ($1::text, 1), ($2::text, 2)) AS "_u"("_k0", "_ord") ON "books"."book_id" = "_u"."_k0" ORDER BY "_u"."_ord" ASC
}

func ExampleClause_QuestionSQL() {
	// Convert PostgreSQL $N placeholders to '?' for query builders such as squirrel, bun, or gorm.
	c := postgres.Clause{
		SQL:  `"publisher_id" = $1 AND "book_id" = $2`,
		Args: []any{"acme", "les-miserables"},
	}
	q, err := c.QuestionSQL()
	if err != nil {
		panic(err)
	}
	fmt.Println(q)
	// Output:
	// "publisher_id" = ? AND "book_id" = ?
}

func ExampleTable_listWorkflow() {
	// Compose a complete raw SQL ListBooks query with projection, soft-delete filter, order, and pagination.
	tbl := exampleBooksTable()
	plan, err := exampleBooksFieldSchema().ResolveRead(fields.MustParse("name,title,rating"))
	if err != nil {
		panic(err)
	}
	sel, err := tbl.SelectColumns(plan)
	if err != nil {
		panic(err)
	}
	notDel, err := tbl.NotDeletedSQL()
	if err != nil {
		panic(err)
	}
	where, err := tbl.FilterString(exampleBooksFilterSchema(), `author = "authors/victor-hugo"`)
	if err != nil {
		panic(err)
	}
	ord, err := tbl.OrderRaw(ordering.MustParse("rating desc"))
	if err != nil {
		panic(err)
	}
	pq, err := tbl.Paginate(ord, pagination.Resolved{PageSize: 10}, postgres.PaginateOptions{
		Offset: 1 + len(where.Args),
	})
	if err != nil {
		panic(err)
	}

	var q strings.Builder
	q.WriteString("SELECT ")
	q.WriteString(sel.Clause.SQL)
	q.WriteString(" FROM ")
	q.WriteString(tbl.Ref().SQL())
	q.WriteString(" WHERE ")
	q.WriteString(notDel)
	q.WriteString(" AND ")
	q.WriteString(where.SQL)
	q.WriteByte(' ')
	q.WriteString(pq.Tail().SQL)

	args := append(append([]any(nil), where.Args...), pq.Tail().Args...)
	fmt.Println(q.String())
	fmt.Println(args)
	// Output:
	// SELECT "publisher_id", "book_id", "title", "rating" FROM "books" WHERE "delete_time" IS NULL AND "author_id" = $1 ORDER BY "rating" DESC, "publisher_id" DESC, "book_id" DESC LIMIT $2
	// [victor-hugo 11]
}
