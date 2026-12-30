//go:build integration

package aippgx_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/AndreiCocan/golang-aip/filtering"
	"github.com/AndreiCocan/golang-aip/idempotency"
	"github.com/AndreiCocan/golang-aip/lro"
	"github.com/AndreiCocan/golang-aip/ordering"
	"github.com/AndreiCocan/golang-aip/pagination"
	"github.com/AndreiCocan/golang-aip/postgres"
	aippgx "github.com/AndreiCocan/golang-aip/postgres/pgx"
)

const (
	explainItemCount       = 4000
	explainRevisionParents = 200
	explainRevsPerParent   = 10
	explainAliasCount      = 500
	explainIdempCount      = 2000
	explainLROCount        = 4000
	explainScopedOrgs      = 40
	explainScopedPerOrg    = 100
	explainScopedRareCount = 10
)

type explainDoc struct {
	Plan explainNode `json:"Plan"`
}

type explainNode struct {
	NodeType     string        `json:"Node Type"`
	RelationName string        `json:"Relation Name"`
	IndexName    string        `json:"Index Name"`
	Plans        []explainNode `json:"Plans"`
}

func (n *explainNode) walk(fn func(*explainNode)) {
	fn(n)
	for i := range n.Plans {
		n.Plans[i].walk(fn)
	}
}

func (n *explainNode) hasIndexScan(indexName string) bool {
	found := false
	n.walk(func(cur *explainNode) {
		switch cur.NodeType {
		case "Index Scan", "Index Only Scan", "Bitmap Index Scan":
			if indexName == "" || cur.IndexName == indexName {
				found = true
			}
		}
	})
	return found
}

func (n *explainNode) hasStrictIndexScan(indexName string) bool {
	found := false
	n.walk(func(cur *explainNode) {
		switch cur.NodeType {
		case "Index Scan", "Index Only Scan":
			if indexName == "" || cur.IndexName == indexName {
				found = true
			}
		}
	})
	return found
}

func (n *explainNode) hasSeqScanOn(relation string) bool {
	found := false
	n.walk(func(cur *explainNode) {
		if cur.NodeType == "Seq Scan" && (relation == "" || cur.RelationName == relation) {
			found = true
		}
	})
	return found
}

func (n *explainNode) hasSort() bool {
	found := false
	n.walk(func(cur *explainNode) {
		if cur.NodeType == "Sort" || cur.NodeType == "Incremental Sort" {
			found = true
		}
	})
	return found
}

type explainSuiteEnv struct {
	pool         *pgxpool.Pool
	hasVector    bool
	baseTime     time.Time
	cutoffTime   time.Time
	itemsSchema  *postgres.Table
	filterSch    *filtering.Schema
	revSchema    *postgres.Table
	aliasSchema  *postgres.Table
	scopedSchema *postgres.Table
	scopedFilter *filtering.Schema
}

func TestExplainIndexPlans(t *testing.T) {
	for _, env := range pgEnvs {
		t.Run(env.name, func(t *testing.T) {
			suite := setupExplainSuite(t, env)

			t.Run("01_ScalarBTreeAndINCollapse", func(t *testing.T) {
				testExplainScalarBTreeAndIN(t, suite)
			})
			t.Run("02_PrefixWildcardTextPatternOps", func(t *testing.T) {
				testExplainPrefixWildcard(t, suite)
			})
			t.Run("03_ArrayGINContainsAndOverlap", func(t *testing.T) {
				testExplainArrayGIN(t, suite)
			})
			t.Run("04_JSONBGINOpsAndPathOps", func(t *testing.T) {
				testExplainJSONBGIN(t, suite)
			})
			t.Run("05_TSVectorGIN", func(t *testing.T) {
				testExplainTSVectorGIN(t, suite)
			})
			t.Run("06_TrigramGIN", func(t *testing.T) {
				testExplainTrigramGIN(t, suite)
			})
			t.Run("07_KeysetPaginationZeroSort", func(t *testing.T) {
				testExplainKeysetPagination(t, suite)
			})
			t.Run("08_PartialIndexLifecycleAndExpiration", func(t *testing.T) {
				testExplainPartialIndexLifecycle(t, suite)
			})
			t.Run("09_RevisionGetAliasAndLatest", func(t *testing.T) {
				testExplainRevisionGet(t, suite)
			})
			t.Run("10_BatchGetPKIndexScan", func(t *testing.T) {
				testExplainBatchGet(t, suite)
			})
			t.Run("11_StoreCapturedSQLCustomAndGenericPlans", func(t *testing.T) {
				testExplainStoresCustomAndGeneric(t, suite)
			})
			t.Run("12_PGVectorHNSW", func(t *testing.T) {
				testExplainPGVectorHNSW(t, suite)
			})
			t.Run("13_ResourceNameMultiColumnBTree", func(t *testing.T) {
				testExplainResourceNameMultiColumnBTree(t, suite)
			})
		})
	}
}

func setupExplainSuite(t *testing.T, env *pgTestEnv) *explainSuiteEnv {
	t.Helper()
	ctx := t.Context()
	h := pgHelper{t: t}
	pool := h.newIsolatedSchemaPool(ctx, env, 8)
	h.applyTestSchema(ctx, pool, env.hasVector)

	idempDDL, err := aippgx.IdempotencyMigrationSQL()
	if err != nil {
		t.Fatalf("IdempotencyMigrationSQL: %v", err)
	}
	if _, err := pool.Exec(ctx, idempDDL); err != nil {
		t.Fatalf("exec idempotency DDL: %v", err)
	}

	lroDDL, err := aippgx.LROMigrationSQL()
	if err != nil {
		t.Fatalf("LROMigrationSQL: %v", err)
	}
	if _, err := pool.Exec(ctx, lroDDL); err != nil {
		t.Fatalf("exec LRO DDL: %v", err)
	}

	h.seedDefaultParentOrg(ctx, pool)

	base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	cutoff := base.Add(24 * time.Hour)
	itemsSchema := buildItemsPGSchema(env.hasVector)
	revSchema, aliasSchema := buildRevisionsPGSchemas()
	scopedSchema := buildScopedResourcesTable()

	h.seedExplainItems(ctx, pool, itemsSchema, base, cutoff, env.hasVector)
	h.seedExplainRevisions(ctx, pool, revSchema, aliasSchema, base)
	h.seedExplainIdempotency(ctx, pool, base, cutoff)
	h.seedExplainLRO(ctx, pool, base, cutoff)
	h.seedExplainScopedResources(ctx, pool, scopedSchema, base)

	if _, err := pool.Exec(
		ctx,
		`VACUUM ANALYZE items, revisions, revision_aliases, scoped_resources, aip_idempotency_records, aip_long_running_operations`,
	); err != nil {
		t.Fatalf("VACUUM ANALYZE: %v", err)
	}

	return &explainSuiteEnv{
		pool:         pool,
		hasVector:    env.hasVector,
		baseTime:     base,
		cutoffTime:   cutoff,
		itemsSchema:  itemsSchema,
		filterSch:    buildItemsFilterSchema(env.hasVector),
		revSchema:    revSchema,
		aliasSchema:  aliasSchema,
		scopedSchema: scopedSchema,
		scopedFilter: buildScopedResourcesFilterSchema(),
	}
}

func (h pgHelper) seedExplainItems(
	ctx context.Context,
	pool *pgxpool.Pool,
	itemsSchema *postgres.Table,
	base, cutoff time.Time,
	hasVector bool,
) {
	h.t.Helper()

	rows := make([][]any, explainItemCount)
	past := cutoff.Add(-time.Hour)
	future := cutoff.Add(48 * time.Hour)

	for i := range explainItemCount {
		id := fmt.Sprintf("item-%06d", i)
		sku := fmt.Sprintf("SKU-%06d", i)
		code := fmt.Sprintf("GEN-%06d", i)
		if i < 10 {
			code = fmt.Sprintf("RARE-PRE-%06d", i)
		}

		title := fmt.Sprintf("Standard catalog entry %04d", i)
		desc := "ordinary inventory record"
		if i < 12 {
			title = fmt.Sprintf("Zephyrus Quantum Hyperdrive %04d", i)
			desc = "arrakis sandworm spice harvester"
		}

		category := fmt.Sprintf("cat-%02d", i%40)
		price := fmt.Sprintf("%d.50", i%1000)
		priority := i % 50
		createdAt := base.Add(time.Duration(i) * time.Second)

		tags := []string{"common-a", "common-b"}
		if i < 12 {
			tags = []string{"rare-go", "common-a"}
		} else if i < 24 {
			tags = []string{"rare-pg", "common-b"}
		}

		labels := []byte(`{"common":"yes"}`)
		if i < 10 {
			labels = []byte(`{"needle_k1":"v1","env":"canary"}`)
		} else if i < 20 {
			labels = []byte(`{"needle_k2":"v2","env":"staging"}`)
		}

		attrs := []byte(`{"tier":"standard"}`)
		if i < 10 {
			attrs = []byte(`{"tier":"platinum","region":"eu-north"}`)
		}

		var deleteTime any
		var purgeTime any
		var expireTime any
		if i >= explainItemCount-200 {
			deleteTime = base
		}
		if i >= explainItemCount-20 {
			if i < explainItemCount-10 {
				purgeTime = past
			} else {
				purgeTime = future
			}
		}
		if i >= explainItemCount-40 && i < explainItemCount-20 {
			if i < explainItemCount-30 {
				expireTime = past
			} else {
				expireTime = future
			}
		}

		rows[i] = []any{
			id, "org-1", sku, code, title, desc, category, price, priority,
			tags, labels, attrs, createdAt, deleteTime, purgeTime, expireTime,
		}
	}

	copied, err := aippgx.CopyFromRows(
		ctx,
		pool,
		itemsSchema,
		rows,
		aippgx.CopyConfig{
			Fields: []string{
				"id", "org_id", "sku", "code", "title", "description", "category", "price", "priority",
				"tags", "labels", "attrs", "created_at", "delete_time", "purge_time", "expire_time",
			},
		},
	)
	if err != nil || copied != explainItemCount {
		h.t.Fatalf("CopyFromRows(items) = (%d, %v), want (%d, nil)", copied, err, explainItemCount)
	}

	if hasVector {
		const fillVecSQL = `UPDATE items
			SET embedding = ARRAY[
				cos(substring(id from 6)::int * 0.017)::real,
				sin(substring(id from 6)::int * 0.017)::real,
				cos(substring(id from 6)::int * 0.031)::real,
				sin(substring(id from 6)::int * 0.031)::real
			]::vector`
		if _, err := pool.Exec(ctx, fillVecSQL); err != nil {
			h.t.Fatalf("populate vector embeddings: %v", err)
		}
	}
}

func (h pgHelper) seedExplainRevisions(
	ctx context.Context,
	pool *pgxpool.Pool,
	revSchema, aliasSchema *postgres.Table,
	base time.Time,
) {
	h.t.Helper()

	revRows := make([][]any, 0, explainRevisionParents*explainRevsPerParent)
	aliasRows := make([][]any, 0, explainAliasCount)

	for p := range explainRevisionParents {
		parentID := fmt.Sprintf("p-%03d", p)
		for r := range explainRevsPerParent {
			revID := fmt.Sprintf("rev-%02d", r)
			ts := base.Add(time.Duration(p*explainRevsPerParent+r) * time.Second)
			revRows = append(revRows, []any{parentID, revID, []byte(`{"v":1}`), ts, "bot"})
		}
		for a := range 3 {
			if len(aliasRows) >= explainAliasCount {
				break
			}
			aliasRows = append(aliasRows, []any{parentID, fmt.Sprintf("alias-%d", a), fmt.Sprintf("rev-%02d", a)})
		}
	}

	if n, err := aippgx.CopyFromRows(ctx, pool, revSchema, revRows); err != nil || n != int64(len(revRows)) {
		h.t.Fatalf("CopyFromRows(revisions) = (%d, %v)", n, err)
	}
	if n, err := aippgx.CopyFromRows(ctx, pool, aliasSchema, aliasRows); err != nil || n != int64(len(aliasRows)) {
		h.t.Fatalf("CopyFromRows(revision_aliases) = (%d, %v)", n, err)
	}
}

func (h pgHelper) seedExplainIdempotency(ctx context.Context, pool *pgxpool.Pool, base, cutoff time.Time) {
	h.t.Helper()

	idempSchema := postgres.MustNewTable(postgres.TableConfig{
		Table: aippgx.DefaultIdempotencyTable,
		Columns: []postgres.ColumnSpec{
			{FieldPath: "scope", Column: "scope", Type: postgres.TypeText},
			{FieldPath: "request_id", Column: "request_id", Type: postgres.TypeText},
			{FieldPath: "state", Column: "state", Type: postgres.TypeSmallInt},
			{FieldPath: "lease_token", Column: "lease_token", Type: postgres.TypeText},
			{FieldPath: "fingerprint", Column: "fingerprint", Type: postgres.TypeBytea, Nullable: true},
			{FieldPath: "response", Column: "response", Type: postgres.TypeBytea, Nullable: true},
			{FieldPath: "error_json", Column: "error_json", Kind: postgres.KindJSONB, Nullable: true},
			{FieldPath: "created_at", Column: "created_at", Type: postgres.TypeTimestamptz},
			{FieldPath: "expires_at", Column: "expires_at", Type: postgres.TypeTimestamptz, Nullable: true},
			{FieldPath: "lease_expires_at", Column: "lease_expires_at", Type: postgres.TypeTimestamptz, Nullable: true},
		},
	})

	past := cutoff.Add(-time.Hour)
	future := cutoff.Add(48 * time.Hour)
	rows := make([][]any, explainIdempCount)

	for i := range explainIdempCount {
		reqID := fmt.Sprintf("00000000-0000-4000-8000-%012d", i)
		createdAt := base.Add(time.Duration(i) * time.Second)

		var state int16 = 2
		token := ""
		var resp any = []byte("ok")
		var expAt any
		var leaseExp any

		switch {
		case i < 10:
			expAt = past
		case i < 50:
			expAt = future
		case i < 60:
			state = 1
			token = fmt.Sprintf("tok-%04d", i)
			resp = nil
			leaseExp = past
		case i < 100:
			state = 1
			token = fmt.Sprintf("tok-%04d", i)
			resp = nil
			leaseExp = future
		}

		rows[i] = []any{"items.create", reqID, state, token, []byte("fp"), resp, nil, createdAt, expAt, leaseExp}
	}

	if n, err := aippgx.CopyFromRows(ctx, pool, idempSchema, rows); err != nil || n != explainIdempCount {
		h.t.Fatalf("CopyFromRows(idempotency) = (%d, %v)", n, err)
	}
}

func (h pgHelper) seedExplainLRO(ctx context.Context, pool *pgxpool.Pool, base, cutoff time.Time) {
	h.t.Helper()

	lroSchema := postgres.MustNewTable(postgres.TableConfig{
		Table: aippgx.DefaultLROTable,
		Columns: []postgres.ColumnSpec{
			{FieldPath: "name", Column: "name", Type: postgres.TypeText},
			{FieldPath: "parent", Column: "parent", Type: postgres.TypeText},
			{FieldPath: "target", Column: "target", Type: postgres.TypeText},
			{FieldPath: "metadata_type_url", Column: "metadata_type_url", Type: postgres.TypeText, Nullable: true},
			{FieldPath: "metadata_data", Column: "metadata_data", Type: postgres.TypeBytea, Nullable: true},
			{FieldPath: "done", Column: "done", Type: postgres.TypeBool},
			{FieldPath: "response_type_url", Column: "response_type_url", Type: postgres.TypeText, Nullable: true},
			{FieldPath: "response_data", Column: "response_data", Type: postgres.TypeBytea, Nullable: true},
			{FieldPath: "error_json", Column: "error_json", Kind: postgres.KindJSONB, Nullable: true},
			{FieldPath: "cancelled", Column: "cancelled", Type: postgres.TypeBool},
			{FieldPath: "create_time", Column: "create_time", Type: postgres.TypeTimestamptz},
			{FieldPath: "update_time", Column: "update_time", Type: postgres.TypeTimestamptz},
			{FieldPath: "expire_time", Column: "expire_time", Type: postgres.TypeTimestamptz, Nullable: true},
		},
	})

	past := cutoff.Add(-time.Hour)
	future := cutoff.Add(48 * time.Hour)
	emptyType := "type.googleapis.com/google.protobuf.Empty"
	rows := make([][]any, explainLROCount)

	for i := range explainLROCount {
		parent := "publishers/p-42"
		if i%20 != 2 {
			parent = fmt.Sprintf("publishers/p-other-%02d", i%20)
		}
		name := fmt.Sprintf("%s/operations/op-%06d", parent, i)
		ts := base.Add(time.Duration(i) * time.Second)

		target := ""
		done := true
		var respType any = emptyType
		var respData any = []byte{}
		var expTime any

		switch {
		case i < 20:
			target = fmt.Sprintf("targets/t-%02d", i)
			done = false
			respType = nil
			respData = nil
		case i < 30:
			expTime = past
		case i < 40:
			expTime = future
		}

		rows[i] = []any{name, parent, target, nil, nil, done, respType, respData, nil, false, ts, ts, expTime}
	}

	if n, err := aippgx.CopyFromRows(ctx, pool, lroSchema, rows); err != nil || n != explainLROCount {
		h.t.Fatalf("CopyFromRows(lro) = (%d, %v)", n, err)
	}
}

func (h pgHelper) seedExplainScopedResources(
	ctx context.Context,
	pool *pgxpool.Pool,
	scopedSchema *postgres.Table,
	base time.Time,
) {
	h.t.Helper()

	total := explainScopedOrgs*explainScopedPerOrg + explainScopedRareCount
	rows := make([][]any, 0, total)
	seq := 0
	for o := range explainScopedOrgs {
		orgID := fmt.Sprintf("org-%02d", o)
		for r := range explainScopedPerOrg {
			resID := fmt.Sprintf("res-%06d", r)
			title := fmt.Sprintf("Resource %s/%s", orgID, resID)
			rows = append(rows, []any{orgID, resID, title, base.Add(time.Duration(seq) * time.Second)})
			seq++
		}
	}
	for r := range explainScopedRareCount {
		resID := fmt.Sprintf("rare-pre-%06d", r)
		title := fmt.Sprintf("Rare Prefix Resource %02d", r)
		rows = append(rows, []any{"org-05", resID, title, base.Add(time.Duration(seq) * time.Second)})
		seq++
	}

	if n, err := aippgx.CopyFromRows(ctx, pool, scopedSchema, rows); err != nil || n != int64(len(rows)) {
		h.t.Fatalf("CopyFromRows(scoped_resources) = (%d, %v), want (%d, nil)", n, err, len(rows))
	}
}

func (h pgHelper) explainCustomPlan(ctx context.Context, pool *pgxpool.Pool, sqlStr string, args ...any) (explainNode, string) {
	h.t.Helper()

	tx, err := pool.Begin(ctx)
	if err != nil {
		h.t.Fatalf("Begin for custom EXPLAIN: %v", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	if _, err := tx.Exec(ctx, "SET LOCAL plan_cache_mode = force_custom_plan"); err != nil {
		h.t.Fatalf("SET LOCAL plan_cache_mode: %v", err)
	}

	var raw []byte
	if err := tx.QueryRow(ctx, "EXPLAIN (FORMAT JSON) "+sqlStr, args...).Scan(&raw); err != nil {
		h.t.Fatalf("EXPLAIN (custom) failed:\nSQL:  %s\nArgs: %#v\nErr:  %v", sqlStr, args, err)
	}
	return decodeExplainJSON(h.t, raw)
}

func (h pgHelper) explainGenericPlan(ctx context.Context, pool *pgxpool.Pool, sqlStr string, argCount int) (explainNode, string) {
	h.t.Helper()

	conn, err := pool.Acquire(ctx)
	if err != nil {
		h.t.Fatalf("Acquire for generic EXPLAIN: %v", err)
	}
	defer conn.Release()

	tx, err := conn.Begin(ctx)
	if err != nil {
		h.t.Fatalf("Begin for generic EXPLAIN: %v", err)
	}
	prepared := false
	defer func() {
		cleanupCtx := context.WithoutCancel(ctx)
		_ = tx.Rollback(cleanupCtx)
		if prepared {
			_, _ = conn.Exec(cleanupCtx, "DEALLOCATE explain_generic_stmt", pgx.QueryExecModeSimpleProtocol)
		}
	}()

	if _, err := tx.Exec(ctx, "SET LOCAL plan_cache_mode = force_generic_plan", pgx.QueryExecModeSimpleProtocol); err != nil {
		h.t.Fatalf("SET LOCAL plan_cache_mode = force_generic_plan: %v", err)
	}
	if _, err := tx.Exec(ctx, "PREPARE explain_generic_stmt AS "+sqlStr, pgx.QueryExecModeSimpleProtocol); err != nil {
		h.t.Fatalf("PREPARE failed:\nSQL: %s\nErr: %v", sqlStr, err)
	}
	prepared = true

	execSQL := "EXPLAIN (FORMAT JSON) EXECUTE explain_generic_stmt"
	if argCount > 0 {
		nulls := make([]string, argCount)
		for i := range argCount {
			nulls[i] = "NULL"
		}
		execSQL += "(" + strings.Join(nulls, ", ") + ")"
	}

	var raw []byte
	if err := tx.QueryRow(ctx, execSQL, pgx.QueryExecModeSimpleProtocol).Scan(&raw); err != nil {
		h.t.Fatalf("EXPLAIN EXECUTE (generic) failed:\nSQL:  %s\nExec: %s\nErr:  %v", sqlStr, execSQL, err)
	}
	if _, err := tx.Exec(ctx, "DEALLOCATE explain_generic_stmt", pgx.QueryExecModeSimpleProtocol); err != nil {
		h.t.Fatalf("DEALLOCATE explain_generic_stmt: %v", err)
	}
	prepared = false
	return decodeExplainJSON(h.t, raw)
}

func decodeExplainJSON(t *testing.T, raw []byte) (explainNode, string) {
	t.Helper()
	var docs []explainDoc
	if err := json.Unmarshal(raw, &docs); err != nil || len(docs) == 0 {
		t.Fatalf("unmarshal EXPLAIN JSON: err=%v raw=%s", err, string(raw))
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, raw, "", "  "); err != nil {
		return docs[0].Plan, string(raw)
	}
	return docs[0].Plan, pretty.String()
}

type planExpectation struct {
	indexNames      []string
	anyIndexNames   []string
	strictIndexScan bool
	forbidSeqScan   string
	forbidSort      bool
}

func assertPlan(
	t *testing.T,
	mode string,
	sqlStr string,
	args []any,
	root explainNode,
	prettyJSON string,
	exp planExpectation,
) {
	t.Helper()
	checkIndex := func(idx string) bool {
		if exp.strictIndexScan {
			return root.hasStrictIndexScan(idx)
		}
		return root.hasIndexScan(idx)
	}
	for _, idx := range exp.indexNames {
		if !checkIndex(idx) {
			t.Fatalf(
				"EXPLAIN (%s) failed: expected index scan using %q (strict=%v)\nSQL:  %s\nArgs: %#v\nPlan:\n%s",
				mode, idx, exp.strictIndexScan, sqlStr, args, prettyJSON,
			)
		}
	}
	if len(exp.anyIndexNames) > 0 && !slices.ContainsFunc(exp.anyIndexNames, checkIndex) {
		t.Fatalf(
			"EXPLAIN (%s) failed: expected index scan using one of %v (strict=%v)\nSQL:  %s\nArgs: %#v\nPlan:\n%s",
			mode, exp.anyIndexNames, exp.strictIndexScan, sqlStr, args, prettyJSON,
		)
	}
	if exp.forbidSeqScan != "" && root.hasSeqScanOn(exp.forbidSeqScan) {
		t.Fatalf(
			"EXPLAIN (%s) failed: unexpected Seq Scan on %q\nSQL:  %s\nArgs: %#v\nPlan:\n%s",
			mode, exp.forbidSeqScan, sqlStr, args, prettyJSON,
		)
	}
	if exp.forbidSort && root.hasSort() {
		t.Fatalf(
			"EXPLAIN (%s) failed: unexpected Sort node\nSQL:  %s\nArgs: %#v\nPlan:\n%s",
			mode, sqlStr, args, prettyJSON,
		)
	}
}

func (h pgHelper) explainFilterQuery(ctx context.Context, s *explainSuiteEnv, expr string, wantSQLPart string, exp planExpectation) {
	h.t.Helper()
	frag, err := s.itemsSchema.FilterString(s.filterSch, expr)
	if err != nil {
		h.t.Fatalf("FilterString(%q): %v", expr, err)
	}
	if wantSQLPart != "" && !strings.Contains(frag.SQL, wantSQLPart) {
		h.t.Fatalf("compiled SQL %q missing %q", frag.SQL, wantSQLPart)
	}
	fullSQL := `SELECT "id" FROM "items" WHERE ` + frag.SQL
	root, pretty := h.explainCustomPlan(ctx, s.pool, fullSQL, frag.Args...)
	assertPlan(h.t, "custom", fullSQL, frag.Args, root, pretty, exp)
}

func testExplainScalarBTreeAndIN(t *testing.T, s *explainSuiteEnv) {
	t.Helper()
	ctx := t.Context()
	h := pgHelper{t: t}
	h.explainFilterQuery(
		ctx, s,
		`category = "cat-05" AND price >= 100 AND price <= 150`,
		"",
		planExpectation{indexNames: []string{"idx_items_cat_price"}, forbidSeqScan: "items"},
	)
	h.explainFilterQuery(
		ctx, s,
		`sku = "SKU-000010" OR sku = "SKU-000500" OR sku = "SKU-003999"`,
		" IN (",
		planExpectation{indexNames: []string{"idx_items_sku"}, forbidSeqScan: "items"},
	)
}

func testExplainPrefixWildcard(t *testing.T, s *explainSuiteEnv) {
	t.Helper()
	h := pgHelper{t: t}
	h.explainFilterQuery(
		t.Context(), s,
		`code = "RARE-PRE-*"`,
		"LIKE",
		planExpectation{indexNames: []string{"idx_items_code_pat"}, forbidSeqScan: "items"},
	)
}

func testExplainArrayGIN(t *testing.T, s *explainSuiteEnv) {
	t.Helper()
	ctx := t.Context()
	h := pgHelper{t: t}
	h.explainFilterQuery(
		ctx, s,
		`tags:"rare-go"`,
		"@>",
		planExpectation{indexNames: []string{"idx_items_tags_gin"}, forbidSeqScan: "items"},
	)
	h.explainFilterQuery(
		ctx, s,
		`tags:"rare-go" OR tags:"rare-pg"`,
		"&&",
		planExpectation{indexNames: []string{"idx_items_tags_gin"}, forbidSeqScan: "items"},
	)
}

func testExplainJSONBGIN(t *testing.T, s *explainSuiteEnv) {
	t.Helper()
	ctx := t.Context()
	h := pgHelper{t: t}
	h.explainFilterQuery(
		ctx, s,
		`labels:needle_k1`,
		"?",
		planExpectation{indexNames: []string{"idx_items_labels_gin"}, forbidSeqScan: "items"},
	)
	h.explainFilterQuery(
		ctx, s,
		`labels:needle_k1 OR labels:needle_k2`,
		"?|",
		planExpectation{indexNames: []string{"idx_items_labels_gin"}, forbidSeqScan: "items"},
	)
	h.explainFilterQuery(
		ctx, s,
		`labels.env = "canary"`,
		"@>",
		planExpectation{indexNames: []string{"idx_items_labels_gin"}, forbidSeqScan: "items"},
	)
	h.explainFilterQuery(
		ctx, s,
		`attrs.tier = "platinum"`,
		"@>",
		planExpectation{indexNames: []string{"idx_items_attrs_path"}, forbidSeqScan: "items"},
	)
}

func testExplainTSVectorGIN(t *testing.T, s *explainSuiteEnv) {
	t.Helper()
	h := pgHelper{t: t}
	h.explainFilterQuery(
		t.Context(), s,
		`search:"arrakis sandworm"`,
		"websearch_to_tsquery",
		planExpectation{indexNames: []string{"idx_items_search_gin"}, forbidSeqScan: "items"},
	)
}

func testExplainTrigramGIN(t *testing.T, s *explainSuiteEnv) {
	t.Helper()
	h := pgHelper{t: t}
	h.explainFilterQuery(
		t.Context(), s,
		`title:"Zephyrus"`,
		"ILIKE",
		planExpectation{indexNames: []string{"idx_items_title_trgm"}, forbidSeqScan: "items"},
	)
}

func testExplainKeysetPagination(t *testing.T, s *explainSuiteEnv) {
	t.Helper()

	t.Run("UniformTupleSeek", func(t *testing.T) {
		ord, err := s.itemsSchema.OrderRaw(ordering.MustParse("created_at desc"))
		if err != nil {
			t.Fatalf("OrderRaw: %v", err)
		}
		res := pagination.Resolved{
			PageSize: 20,
			Cursor: pagination.Cursor{
				Keys: []pagination.KeyValue{
					pagination.TimeKey(s.baseTime.Add(2000 * time.Second)),
					pagination.StringKey("item-002000"),
				},
			},
		}
		cp, err := s.itemsSchema.Paginate(ord, res)
		if err != nil {
			t.Fatalf("Paginate: %v", err)
		}
		seek := cp.Seek()
		tail := cp.Tail()
		sqlStr := `SELECT "id", "created_at" FROM "items" WHERE ` + seek.SQL + " " + tail.SQL
		args := append(append([]any(nil), seek.Args...), tail.Args...)
		root, pretty := pgHelper{t: t}.explainCustomPlan(t.Context(), s.pool, sqlStr, args...)
		assertPlan(t, "custom", sqlStr, args, root, pretty, planExpectation{
			indexNames:    []string{"idx_items_created_id_desc"},
			forbidSeqScan: "items",
			forbidSort:    true,
		})
	})

	t.Run("MixedDirectionFactoredSeek", func(t *testing.T) {
		ord, err := s.itemsSchema.OrderRaw(
			ordering.MustParse("priority desc"),
			postgres.OrderOptions{PreserveTieBreakerDirection: true},
		)
		if err != nil {
			t.Fatalf("OrderRaw: %v", err)
		}
		res := pagination.Resolved{
			PageSize: 20,
			Cursor: pagination.Cursor{
				Keys: []pagination.KeyValue{
					pagination.Int64Key(25),
					pagination.StringKey("item-001000"),
				},
			},
		}
		cp, err := s.itemsSchema.Paginate(ord, res)
		if err != nil {
			t.Fatalf("Paginate: %v", err)
		}
		seek := cp.Seek()
		tail := cp.Tail()
		sqlStr := `SELECT "id", "priority" FROM "items" WHERE ` + seek.SQL + " " + tail.SQL
		args := append(append([]any(nil), seek.Args...), tail.Args...)
		root, pretty := pgHelper{t: t}.explainCustomPlan(t.Context(), s.pool, sqlStr, args...)
		assertPlan(t, "custom", sqlStr, args, root, pretty, planExpectation{
			indexNames:    []string{"idx_items_prio_desc_id_asc"},
			forbidSeqScan: "items",
			forbidSort:    true,
		})
	})
}

func testExplainPartialIndexLifecycle(t *testing.T, s *explainSuiteEnv) {
	t.Helper()

	t.Run("ActiveFilterWithOrder", func(t *testing.T) {
		activeSQL, err := s.itemsSchema.NotDeletedSQL()
		if err != nil {
			t.Fatalf("NotDeletedSQL: %v", err)
		}
		ord, err := s.itemsSchema.OrderRaw(ordering.MustParse("created_at desc"))
		if err != nil {
			t.Fatalf("OrderRaw: %v", err)
		}
		cp, err := s.itemsSchema.Paginate(ord, pagination.Resolved{PageSize: 20})
		if err != nil {
			t.Fatalf("Paginate: %v", err)
		}
		tail := cp.Tail()
		sqlStr := `SELECT "id" FROM "items" WHERE ` + activeSQL + " " + tail.SQL
		root, pretty := pgHelper{t: t}.explainCustomPlan(t.Context(), s.pool, sqlStr, tail.Args...)
		assertPlan(t, "custom", sqlStr, tail.Args, root, pretty, planExpectation{
			indexNames:    []string{"idx_items_active_created"},
			forbidSeqScan: "items",
			forbidSort:    true,
		})
	})

	t.Run("PurgeDueFilter", func(t *testing.T) {
		frag, err := s.itemsSchema.PurgeDueWhere(s.cutoffTime)
		if err != nil {
			t.Fatalf("PurgeDueWhere: %v", err)
		}
		sqlStr := `SELECT "id" FROM "items" WHERE ` + frag.SQL
		root, pretty := pgHelper{t: t}.explainCustomPlan(t.Context(), s.pool, sqlStr, frag.Args...)
		assertPlan(t, "custom", sqlStr, frag.Args, root, pretty, planExpectation{
			indexNames:    []string{"idx_items_purge_due"},
			forbidSeqScan: "items",
		})
	})

	t.Run("ExpiredFilter", func(t *testing.T) {
		frag, err := s.itemsSchema.ExpiredWhere(s.cutoffTime)
		if err != nil {
			t.Fatalf("ExpiredWhere: %v", err)
		}
		sqlStr := `SELECT "id" FROM "items" WHERE ` + frag.SQL
		root, pretty := pgHelper{t: t}.explainCustomPlan(t.Context(), s.pool, sqlStr, frag.Args...)
		assertPlan(t, "custom", sqlStr, frag.Args, root, pretty, planExpectation{
			indexNames:    []string{"idx_items_expire_time"},
			forbidSeqScan: "items",
		})
	})
}

func testExplainRevisionGet(t *testing.T, s *explainSuiteEnv) {
	t.Helper()
	rc := s.revSchema.MustRevisions(postgres.RevisionsConfig{
		ParentFields: []string{"parent_id"},
		AliasTable:   s.aliasSchema,
	})

	t.Run("AliasCOALESCE", func(t *testing.T) {
		frag, err := rc.Get([]any{"p-042"}, "alias-0", postgres.RevisionGetOptions{
			Columns: []string{"revision_id", "snapshot"},
		})
		if err != nil {
			t.Fatalf("rc.Get(alias): %v", err)
		}
		root, pretty := pgHelper{t: t}.explainCustomPlan(t.Context(), s.pool, frag.SQL, frag.Args...)
		assertPlan(t, "custom", frag.SQL, frag.Args, root, pretty, planExpectation{
			indexNames:    []string{"revisions_pkey", "revision_aliases_pkey"},
			forbidSeqScan: "revisions",
		})
		if root.hasSeqScanOn("revision_aliases") {
			t.Fatalf("unexpected Seq Scan on revision_aliases:\nSQL: %s\nPlan:\n%s", frag.SQL, pretty)
		}
	})

	t.Run("LatestAlias", func(t *testing.T) {
		frag, err := rc.Get([]any{"p-042"}, "latest", postgres.RevisionGetOptions{
			Columns: []string{"revision_id", "snapshot"},
		})
		if err != nil {
			t.Fatalf("rc.Get(latest): %v", err)
		}
		root, pretty := pgHelper{t: t}.explainCustomPlan(t.Context(), s.pool, frag.SQL, frag.Args...)
		assertPlan(t, "custom", frag.SQL, frag.Args, root, pretty, planExpectation{
			indexNames:    []string{"revisions_latest_idx"},
			forbidSeqScan: "revisions",
			forbidSort:    true,
		})
	})
}

func testExplainBatchGet(t *testing.T, s *explainSuiteEnv) {
	t.Helper()
	frag, err := postgres.BatchGet(
		s.itemsSchema,
		[]string{"item-000010", "item-001500", "item-003999"},
		postgres.BatchGetOptions{Columns: []string{"id", "title"}},
	)
	if err != nil {
		t.Fatalf("BatchGet: %v", err)
	}
	root, pretty := pgHelper{t: t}.explainCustomPlan(t.Context(), s.pool, frag.SQL, frag.Args...)
	assertPlan(t, "custom", frag.SQL, frag.Args, root, pretty, planExpectation{
		indexNames:    []string{"items_pkey"},
		forbidSeqScan: "items",
	})
}

func testExplainStoresCustomAndGeneric(t *testing.T, s *explainSuiteEnv) {
	t.Helper()

	t.Run("IdempotencyStore", func(t *testing.T) {
		testExplainIdempotencyStore(t, s)
	})
	t.Run("LROStore", func(t *testing.T) {
		testExplainLROStore(t, s)
	})
}

func (h pgHelper) assertCustomAndGeneric(
	ctx context.Context,
	pool *pgxpool.Pool,
	label string,
	q capturedQuery,
	exp planExpectation,
) {
	h.t.Helper()
	h.t.Run(label, func(t *testing.T) {
		sub := pgHelper{t: t}
		customRoot, customPretty := sub.explainCustomPlan(ctx, pool, q.sql, q.args...)
		assertPlan(t, "custom", q.sql, q.args, customRoot, customPretty, exp)

		genericRoot, genericPretty := sub.explainGenericPlan(ctx, pool, q.sql, len(q.args))
		assertPlan(t, "generic", q.sql, q.args, genericRoot, genericPretty, exp)
	})
}

func findCapturedQuery(t *testing.T, queries []capturedQuery, substr string) capturedQuery {
	t.Helper()
	for _, q := range queries {
		if strings.Contains(q.sql, substr) {
			return q
		}
	}
	t.Fatalf("no captured query containing %q among %d queries", substr, len(queries))
	return capturedQuery{}
}

func testExplainIdempotencyStore(t *testing.T, s *explainSuiteEnv) {
	t.Helper()
	ctx := t.Context()
	capDB := newCapturingDB(s.pool)
	store := aippgx.MustNewIdempotencyStore(capDB)

	existingKey := idempotency.RecordKey{
		Scope:     "items.create",
		RequestID: idempotency.MustParseRequestID("00000000-0000-4000-8000-000000000025"),
	}
	if _, err := store.Claim(ctx, idempotency.ClaimRequest{
		Key:            existingKey,
		Now:            s.baseTime,
		LeaseExpiresAt: s.baseTime.Add(time.Minute),
	}); err != nil {
		t.Fatalf("capture Claim(existing): %v", err)
	}
	claimSelectQ := findCapturedQuery(t, capDB.snapshot(), `SELECT "state"`)

	capDB.reset()
	tmpKey := idempotency.RecordKey{Scope: "items.create", RequestID: idempotency.NewRequestID()}
	claimed, err := store.Claim(ctx, idempotency.ClaimRequest{
		Key:            tmpKey,
		Now:            s.baseTime,
		LeaseExpiresAt: s.cutoffTime.Add(time.Hour),
	})
	if err != nil || !claimed.Acquired {
		t.Fatalf("capture Claim(new) = (%+v, %v)", claimed, err)
	}
	if err := store.Release(ctx, tmpKey, claimed.Token); err != nil {
		t.Fatalf("capture Release: %v", err)
	}
	releaseQ := findCapturedQuery(t, capDB.snapshot(), `DELETE FROM`)

	capDB.reset()
	if err := store.Complete(ctx, tmpKey, "nonexistent-token", idempotency.Outcome{Response: []byte("x")}, s.cutoffTime.Add(time.Hour)); err != nil && !errors.Is(err, idempotency.ErrLeaseLost) {
		t.Fatalf("capture Complete: %v", err)
	}
	completeQ := findCapturedQuery(t, capDB.snapshot(), `UPDATE`)

	capDB.reset()
	// Use a far-past timestamp so DeleteExpired captures the exact SQL without mutating seeded rows.
	if _, err := store.DeleteExpired(ctx, time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("capture DeleteExpired: %v", err)
	}
	delExpQ := findCapturedQuery(t, capDB.snapshot(), `DELETE FROM`)
	delExpQ.args = []any{s.cutoffTime}

	h := pgHelper{t: t}
	h.assertCustomAndGeneric(ctx, s.pool, "ClaimSelect", claimSelectQ, planExpectation{
		indexNames:    []string{"aip_idempotency_records_pkey"},
		forbidSeqScan: aippgx.DefaultIdempotencyTable,
	})
	h.assertCustomAndGeneric(ctx, s.pool, "Complete", completeQ, planExpectation{
		indexNames:    []string{"aip_idempotency_records_pkey"},
		forbidSeqScan: aippgx.DefaultIdempotencyTable,
	})
	h.assertCustomAndGeneric(ctx, s.pool, "Release", releaseQ, planExpectation{
		indexNames:    []string{"aip_idempotency_records_pkey"},
		forbidSeqScan: aippgx.DefaultIdempotencyTable,
	})
	h.assertCustomAndGeneric(ctx, s.pool, "DeleteExpired", delExpQ, planExpectation{
		indexNames: []string{
			"aip_idempotency_records_expires_at_idx",
			"aip_idempotency_records_lease_expires_at_idx",
		},
		forbidSeqScan: aippgx.DefaultIdempotencyTable,
	})
}

func testExplainLROStore(t *testing.T, s *explainSuiteEnv) {
	t.Helper()
	ctx := t.Context()
	capDB := newCapturingDB(s.pool)
	store := aippgx.MustNewLROStore(capDB)

	existingOp := "publishers/p-42/operations/op-000042"
	if _, err := store.Get(ctx, existingOp); err != nil {
		t.Fatalf("capture Get: %v", err)
	}
	getQ := findCapturedQuery(t, capDB.snapshot(), `WHERE "name" = $1`)

	// Capture active-target conflict lookup via Reject (which rolls back cleanly on conflict).
	capDB.reset()
	_, _ = store.Create(ctx, lro.CreateRequest{
		Operation: lro.Operation{
			Name:       "publishers/p-00/operations/op-reject-probe",
			Target:     "targets/t-05",
			CreateTime: s.baseTime,
			UpdateTime: s.baseTime,
		},
		ParallelPolicy: lro.ParallelPolicyReject,
	})
	activeTargetQ := findCapturedQuery(t, capDB.snapshot(), `WHERE "target" = $1 AND "target" <> '' AND NOT "done"`)

	// Capture List queries: parent-scoped, parent-scoped keyset, all-parents, active-target.
	capDB.reset()
	if _, err := store.List(ctx, lro.StoreListRequest{Parent: "publishers/p-42", Limit: 20}); err != nil {
		t.Fatalf("capture List(parent): %v", err)
	}
	listParentQ := findCapturedQuery(t, capDB.snapshot(), `WHERE "parent" = $1`)

	capDB.reset()
	if _, err := store.List(ctx, lro.StoreListRequest{
		Parent: "publishers/p-42",
		After: &pagination.Cursor{
			Keys: []pagination.KeyValue{
				pagination.TimeKey(s.baseTime.Add(1000 * time.Second)),
				pagination.StringKey("publishers/p-42/operations/op-001042"),
			},
		},
		Limit: 20,
	}); err != nil {
		t.Fatalf("capture List(parent+cursor): %v", err)
	}
	listCursorQ := findCapturedQuery(t, capDB.snapshot(), `("create_time", "name") <`)

	capDB.reset()
	if _, err := store.List(ctx, lro.StoreListRequest{AllParents: true, Limit: 20}); err != nil {
		t.Fatalf("capture List(all): %v", err)
	}
	listAllQ := findCapturedQuery(t, capDB.snapshot(), `ORDER BY "create_time" DESC, "name" DESC LIMIT`)

	capDB.reset()
	if _, err := store.List(ctx, lro.StoreListRequest{AllParents: true, Target: "targets/t-05", ActiveOnly: true, Limit: 20}); err != nil {
		t.Fatalf("capture List(activeTarget): %v", err)
	}
	listActiveTargetQ := findCapturedQuery(t, capDB.snapshot(), `WHERE "target" = $1`)

	// Capture UpdateMetadata, Cancel, Preempt, and Complete on temporary probe operations, then clean them up.
	probe1 := "publishers/p-00/operations/op-probe-1"
	probe2 := "publishers/p-00/operations/op-probe-2"
	if _, err := store.Create(ctx, lro.CreateRequest{
		Operation: lro.Operation{
			Name:       probe1,
			Target:     "targets/t-probe",
			CreateTime: s.baseTime,
			UpdateTime: s.baseTime,
		},
		ParallelPolicy: lro.ParallelPolicyAllow,
	}); err != nil {
		t.Fatalf("seed probe1: %v", err)
	}
	defer func() {
		cleanupCtx := context.WithoutCancel(ctx)
		_ = store.Delete(cleanupCtx, probe1)
		_ = store.Delete(cleanupCtx, probe2)
	}()

	capDB.reset()
	if _, err := store.UpdateMetadata(ctx, probe1, &lro.Payload{TypeURL: "example.com/Meta", Data: []byte("m")}, s.baseTime.Add(time.Second)); err != nil {
		t.Fatalf("capture UpdateMetadata: %v", err)
	}
	getForUpdQ := findCapturedQuery(t, capDB.snapshot(), `FOR UPDATE`)
	updateMetaQ := findCapturedQuery(t, capDB.snapshot(), `SET "metadata_type_url"`)

	capDB.reset()
	if _, err := store.Cancel(ctx, probe1, s.baseTime.Add(2*time.Second)); err != nil {
		t.Fatalf("capture Cancel: %v", err)
	}
	cancelQ := findCapturedQuery(t, capDB.snapshot(), `SET "cancelled" = TRUE`)

	capDB.reset()
	if _, err := store.Create(ctx, lro.CreateRequest{
		Operation: lro.Operation{
			Name:       probe2,
			Target:     "targets/t-probe",
			CreateTime: s.baseTime.Add(3 * time.Second),
			UpdateTime: s.baseTime.Add(3 * time.Second),
		},
		ParallelPolicy: lro.ParallelPolicyPreempt,
	}); err != nil {
		t.Fatalf("capture Preempt: %v", err)
	}
	listActiveForUpdQ := findCapturedQuery(t, capDB.snapshot(), `ORDER BY "name" ASC FOR UPDATE`)
	preemptActiveQ := findCapturedQuery(t, capDB.snapshot(), `WHERE "name" = ANY($4::text[])`)

	capDB.reset()
	if _, err := store.Complete(ctx, lro.CompleteRequest{
		Name:       probe2,
		Response:   lro.EmptyPayload(),
		UpdateTime: s.baseTime.Add(4 * time.Second),
	}); err != nil {
		t.Fatalf("capture Complete: %v", err)
	}
	completeQ := findCapturedQuery(t, capDB.snapshot(), `SET "done" = TRUE, "metadata_type_url"`)

	// Capture Delete (using missing name so zero rows mutated) and DeleteExpired (far-past cutoff).
	capDB.reset()
	_ = store.Delete(ctx, "publishers/p-00/operations/op-does-not-exist")
	deleteQ := findCapturedQuery(t, capDB.snapshot(), `DELETE FROM`)

	capDB.reset()
	if _, err := store.DeleteExpired(ctx, time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("capture DeleteExpired: %v", err)
	}
	delExpQ := findCapturedQuery(t, capDB.snapshot(), `WHERE "expire_time" IS NOT NULL`)
	delExpQ.args = []any{s.cutoffTime}

	h := pgHelper{t: t}
	h.assertCustomAndGeneric(ctx, s.pool, "Get", getQ, planExpectation{
		indexNames:    []string{"aip_long_running_operations_pkey"},
		forbidSeqScan: aippgx.DefaultLROTable,
	})
	h.assertCustomAndGeneric(ctx, s.pool, "GetForUpdate", getForUpdQ, planExpectation{
		indexNames:    []string{"aip_long_running_operations_pkey"},
		forbidSeqScan: aippgx.DefaultLROTable,
	})
	h.assertCustomAndGeneric(ctx, s.pool, "UpdateMetadata", updateMetaQ, planExpectation{
		indexNames:    []string{"aip_long_running_operations_pkey"},
		forbidSeqScan: aippgx.DefaultLROTable,
	})
	h.assertCustomAndGeneric(ctx, s.pool, "Cancel", cancelQ, planExpectation{
		indexNames:    []string{"aip_long_running_operations_pkey"},
		forbidSeqScan: aippgx.DefaultLROTable,
	})
	h.assertCustomAndGeneric(ctx, s.pool, "Complete", completeQ, planExpectation{
		indexNames:    []string{"aip_long_running_operations_pkey"},
		forbidSeqScan: aippgx.DefaultLROTable,
	})
	h.assertCustomAndGeneric(ctx, s.pool, "FindActiveTarget", activeTargetQ, planExpectation{
		indexNames:    []string{"aip_long_running_operations_active_target_idx"},
		forbidSeqScan: aippgx.DefaultLROTable,
		forbidSort:    true,
	})
	h.assertCustomAndGeneric(ctx, s.pool, "ListActiveTargetForUpdate", listActiveForUpdQ, planExpectation{
		indexNames:    []string{"aip_long_running_operations_active_target_idx"},
		forbidSeqScan: aippgx.DefaultLROTable,
	})
	h.assertCustomAndGeneric(ctx, s.pool, "PreemptActive", preemptActiveQ, planExpectation{
		indexNames:    []string{"aip_long_running_operations_pkey"},
		forbidSeqScan: aippgx.DefaultLROTable,
	})
	h.assertCustomAndGeneric(ctx, s.pool, "ListByParent", listParentQ, planExpectation{
		indexNames:    []string{"aip_long_running_operations_parent_create_idx"},
		forbidSeqScan: aippgx.DefaultLROTable,
		forbidSort:    true,
	})
	h.assertCustomAndGeneric(ctx, s.pool, "ListByParentKeyset", listCursorQ, planExpectation{
		indexNames:    []string{"aip_long_running_operations_parent_create_idx"},
		forbidSeqScan: aippgx.DefaultLROTable,
		forbidSort:    true,
	})
	h.assertCustomAndGeneric(ctx, s.pool, "ListAllParents", listAllQ, planExpectation{
		indexNames:    []string{"aip_long_running_operations_create_idx"},
		forbidSeqScan: aippgx.DefaultLROTable,
		forbidSort:    true,
	})
	h.assertCustomAndGeneric(ctx, s.pool, "ListActiveTarget", listActiveTargetQ, planExpectation{
		indexNames:    []string{"aip_long_running_operations_active_target_idx"},
		forbidSeqScan: aippgx.DefaultLROTable,
		forbidSort:    true,
	})
	h.assertCustomAndGeneric(ctx, s.pool, "Delete", deleteQ, planExpectation{
		indexNames:    []string{"aip_long_running_operations_pkey"},
		forbidSeqScan: aippgx.DefaultLROTable,
	})
	h.assertCustomAndGeneric(ctx, s.pool, "DeleteExpired", delExpQ, planExpectation{
		indexNames:    []string{"aip_long_running_operations_expire_time_idx"},
		forbidSeqScan: aippgx.DefaultLROTable,
	})
}

func testExplainPGVectorHNSW(t *testing.T, s *explainSuiteEnv) {
	t.Helper()
	if !s.hasVector {
		t.Skip("pgvector extension not available on this PostgreSQL image")
	}

	ord, err := s.itemsSchema.OrderRaw(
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
	if err != nil {
		t.Fatalf("OrderRaw(embedding): %v", err)
	}
	cp, err := s.itemsSchema.Paginate(ord, pagination.Resolved{PageSize: 10})
	if err != nil {
		t.Fatalf("Paginate: %v", err)
	}
	tail := cp.Tail()
	sqlStr := `SELECT "id" FROM "items" ` + tail.SQL
	root, pretty := pgHelper{t: t}.explainCustomPlan(t.Context(), s.pool, sqlStr, tail.Args...)
	assertPlan(t, "custom", sqlStr, tail.Args, root, pretty, planExpectation{
		indexNames:    []string{"idx_items_vec_hnsw"},
		forbidSeqScan: "items",
		forbidSort:    true,
	})
}

func testExplainResourceNameMultiColumnBTree(t *testing.T, s *explainSuiteEnv) {
	t.Helper()
	ctx := t.Context()

	explainScopedFilter := func(t *testing.T, expr, wantSQLPart string, exp planExpectation) {
		t.Helper()
		where, err := s.scopedSchema.FilterString(s.scopedFilter, expr)
		if err != nil {
			t.Fatalf("FilterString(%q): %v", expr, err)
		}
		if wantSQLPart != "" && !strings.Contains(where.SQL, wantSQLPart) {
			t.Fatalf("compiled SQL %q missing %q", where.SQL, wantSQLPart)
		}
		fullSQL := `SELECT "org_id", "resource_id" FROM "scoped_resources" WHERE ` + where.SQL
		root, pretty := pgHelper{t: t}.explainCustomPlan(ctx, s.pool, fullSQL, where.Args...)
		assertPlan(t, "custom", fullSQL, where.Args, root, pretty, exp)
	}

	compositeBTreeIndexes := []string{"scoped_resources_pkey", "idx_scoped_resources_org_res_pat"}

	t.Run("Equals", func(t *testing.T) {
		explainScopedFilter(
			t,
			`name = "orgs/org-05/resources/res-000042"`,
			`"org_id" = $1 AND "resource_id" = $2`,
			planExpectation{
				anyIndexNames:   compositeBTreeIndexes,
				strictIndexScan: true,
				forbidSeqScan:   "scoped_resources",
			},
		)
	})

	t.Run("INSameOrg", func(t *testing.T) {
		explainScopedFilter(
			t,
			`name = "orgs/org-05/resources/res-000005" OR name = "orgs/org-05/resources/res-000050" OR name = "orgs/org-05/resources/res-000095"`,
			" IN (",
			planExpectation{
				anyIndexNames:   compositeBTreeIndexes,
				strictIndexScan: true,
				forbidSeqScan:   "scoped_resources",
			},
		)
	})

	t.Run("INCrossOrg", func(t *testing.T) {
		explainScopedFilter(
			t,
			`name = "orgs/org-02/resources/res-000010" OR name = "orgs/org-17/resources/res-000055" OR name = "orgs/org-38/resources/res-000099"`,
			" IN (",
			planExpectation{
				anyIndexNames: compositeBTreeIndexes,
				forbidSeqScan: "scoped_resources",
			},
		)
	})

	t.Run("PrefixWildcardLIKE", func(t *testing.T) {
		explainScopedFilter(
			t,
			`name = "orgs/org-05/resources/rare-pre-*"`,
			"LIKE",
			planExpectation{
				indexNames:      []string{"idx_scoped_resources_org_res_pat"},
				strictIndexScan: true,
				forbidSeqScan:   "scoped_resources",
			},
		)
	})

	t.Run("ParentWildcard", func(t *testing.T) {
		explainScopedFilter(
			t,
			`name = "orgs/org-05/resources/*"`,
			`"org_id" = $1`,
			planExpectation{
				anyIndexNames:   compositeBTreeIndexes,
				strictIndexScan: true,
				forbidSeqScan:   "scoped_resources",
			},
		)
	})

	t.Run("ParentWildcardOrdered", func(t *testing.T) {
		where, err := s.scopedSchema.FilterString(s.scopedFilter, `name = "orgs/org-05/resources/*"`)
		if err != nil {
			t.Fatalf("FilterString: %v", err)
		}
		ord, err := s.scopedSchema.OrderRaw(ordering.MustParse("name"))
		if err != nil {
			t.Fatalf("OrderRaw(name): %v", err)
		}
		sqlStr := `SELECT "org_id", "resource_id" FROM "scoped_resources" WHERE ` + where.SQL + " " + ord.Clause().SQL
		root, pretty := pgHelper{t: t}.explainCustomPlan(ctx, s.pool, sqlStr, where.Args...)
		assertPlan(t, "custom", sqlStr, where.Args, root, pretty, planExpectation{
			indexNames:      []string{"scoped_resources_pkey"},
			strictIndexScan: true,
			forbidSeqScan:   "scoped_resources",
			forbidSort:      true,
		})
	})

	t.Run("KeysetPaginationAsc", func(t *testing.T) {
		ord, err := s.scopedSchema.OrderRaw(ordering.MustParse("name"))
		if err != nil {
			t.Fatalf("OrderRaw(name): %v", err)
		}
		pq, err := s.scopedSchema.Paginate(ord, pagination.Resolved{
			PageSize: 20,
			Cursor: pagination.Cursor{
				Keys: []pagination.KeyValue{
					pagination.StringKey("org-20"),
					pagination.StringKey("res-000050"),
				},
			},
		})
		if err != nil {
			t.Fatalf("Paginate(name asc): %v", err)
		}
		seek := pq.Seek()
		tail := pq.Tail()
		sqlStr := `SELECT "org_id", "resource_id" FROM "scoped_resources" WHERE ` + seek.SQL + " " + tail.SQL
		args := append(append([]any(nil), seek.Args...), tail.Args...)
		root, pretty := pgHelper{t: t}.explainCustomPlan(ctx, s.pool, sqlStr, args...)
		assertPlan(t, "custom", sqlStr, args, root, pretty, planExpectation{
			indexNames:      []string{"scoped_resources_pkey"},
			strictIndexScan: true,
			forbidSeqScan:   "scoped_resources",
			forbidSort:      true,
		})
	})

	t.Run("KeysetPaginationDesc", func(t *testing.T) {
		ord, err := s.scopedSchema.OrderRaw(ordering.MustParse("name desc"))
		if err != nil {
			t.Fatalf("OrderRaw(name desc): %v", err)
		}
		pq, err := s.scopedSchema.Paginate(ord, pagination.Resolved{
			PageSize: 20,
			Cursor: pagination.Cursor{
				Keys: []pagination.KeyValue{
					pagination.StringKey("org-20"),
					pagination.StringKey("res-000050"),
				},
			},
		})
		if err != nil {
			t.Fatalf("Paginate(name desc): %v", err)
		}
		seek := pq.Seek()
		tail := pq.Tail()
		sqlStr := `SELECT "org_id", "resource_id" FROM "scoped_resources" WHERE ` + seek.SQL + " " + tail.SQL
		args := append(append([]any(nil), seek.Args...), tail.Args...)
		root, pretty := pgHelper{t: t}.explainCustomPlan(ctx, s.pool, sqlStr, args...)
		assertPlan(t, "custom", sqlStr, args, root, pretty, planExpectation{
			indexNames:      []string{"scoped_resources_pkey"},
			strictIndexScan: true,
			forbidSeqScan:   "scoped_resources",
			forbidSort:      true,
		})
	})
}
