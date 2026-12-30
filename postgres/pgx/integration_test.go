//go:build integration

package aippgx_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/etag"
	"github.com/AndreiCocan/golang-aip/fields"
	"github.com/AndreiCocan/golang-aip/filtering"
	"github.com/AndreiCocan/golang-aip/idempotency"
	"github.com/AndreiCocan/golang-aip/idempotency/idempotencytest"
	corelifecycle "github.com/AndreiCocan/golang-aip/lifecycle"
	"github.com/AndreiCocan/golang-aip/lro"
	"github.com/AndreiCocan/golang-aip/lro/lrotest"
	"github.com/AndreiCocan/golang-aip/ordering"
	"github.com/AndreiCocan/golang-aip/pagination"
	"github.com/AndreiCocan/golang-aip/postgres"
	aippgx "github.com/AndreiCocan/golang-aip/postgres/pgx"
	"github.com/AndreiCocan/golang-aip/resourcename"

	_ "embed"
)

const (
	defaultPGImages = "postgres:16-alpine,pgvector/pgvector:pg18"

	vectorColumnDDL = `ALTER TABLE items ADD COLUMN embedding vector(4);
CREATE INDEX idx_items_vec_hnsw ON items USING hnsw (embedding vector_cosine_ops);`
)

//go:embed testdata/schema.sql
var testSchemaSQL string

var (
	pgEnvs    []*pgTestEnv
	schemaSeq atomic.Uint64
)

type pgTestEnv struct {
	name       string
	connString string
	hasVector  bool
	adminPool  *pgxpool.Pool
	ctr        *tcpostgres.PostgresContainer
}

func TestMain(m *testing.M) {
	rawImages := strings.TrimSpace(os.Getenv("AIP_TEST_PG_IMAGES"))
	if rawImages == "" {
		rawImages = defaultPGImages
	}

	var images []string
	for part := range strings.SplitSeq(rawImages, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			images = append(images, trimmed)
		}
	}
	if len(images) == 0 {
		fmt.Fprintln(os.Stderr, "AIP_TEST_PG_IMAGES resolved to zero container images")
		os.Exit(1)
	}

	envs, err := startPGContainers(images)
	if err != nil {
		stopPGContainers(envs)
		fmt.Fprintf(os.Stderr, "failed to start PostgreSQL containers: %v\n", err)
		os.Exit(1)
	}
	pgEnvs = envs

	code := m.Run()
	stopPGContainers(pgEnvs)
	os.Exit(code)
}

func startPGContainers(images []string) ([]*pgTestEnv, error) {
	startCtx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	results := make([]*pgTestEnv, len(images))
	errs := make([]error, len(images))

	var wg sync.WaitGroup
	for i, img := range images {
		wg.Go(func() {
			env, err := startSinglePGContainer(startCtx, img)
			results[i] = env
			errs[i] = err
		})
	}
	wg.Wait()

	var started []*pgTestEnv
	var firstErr error
	for i := range images {
		if results[i] != nil {
			started = append(started, results[i])
		}
		if errs[i] != nil && firstErr == nil {
			firstErr = errs[i]
		}
	}
	if firstErr != nil {
		return started, firstErr
	}
	return results, nil
}

func startSinglePGContainer(ctx context.Context, image string) (*pgTestEnv, error) {
	ctr, err := tcpostgres.Run(
		ctx,
		image,
		tcpostgres.WithDatabase("aip_test"),
		tcpostgres.WithUsername("postgres"),
		tcpostgres.WithPassword("postgres"),
		tcpostgres.BasicWaitStrategies(),
	)
	if err != nil {
		return nil, fmt.Errorf("run %s: %w", image, err)
	}

	env := &pgTestEnv{
		name:      sanitizeImageName(image),
		hasVector: strings.Contains(strings.ToLower(image), "pgvector"),
		ctr:       ctr,
	}

	connStr, err := ctr.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		return env, fmt.Errorf("connection string %s: %w", image, err)
	}
	env.connString = connStr

	cfg, err := pgxpool.ParseConfig(connStr)
	if err != nil {
		return env, fmt.Errorf("parse pool config %s: %w", image, err)
	}
	cfg.MaxConns = 4

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return env, fmt.Errorf("create pool %s: %w", image, err)
	}
	env.adminPool = pool

	if err := pool.Ping(ctx); err != nil {
		return env, fmt.Errorf("ping %s: %w", image, err)
	}
	if _, err := pool.Exec(ctx, "CREATE EXTENSION IF NOT EXISTS pg_trgm"); err != nil {
		return env, fmt.Errorf("enable pg_trgm on %s: %w", image, err)
	}
	if env.hasVector {
		if _, err := pool.Exec(ctx, "CREATE EXTENSION IF NOT EXISTS vector"); err != nil {
			return env, fmt.Errorf("enable vector on %s: %w", image, err)
		}
	}
	return env, nil
}

func stopPGContainers(envs []*pgTestEnv) {
	stopCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	for _, env := range envs {
		if env == nil {
			continue
		}
		wg.Go(func() {
			if env.adminPool != nil {
				env.adminPool.Close()
			}
			if env.ctr != nil {
				_ = env.ctr.Terminate(stopCtx)
			}
		})
	}
	wg.Wait()
}

func sanitizeImageName(image string) string {
	r := strings.NewReplacer("/", "_", ":", "_", ".", "_", "-", "_")
	return r.Replace(image)
}

type pgHelper struct {
	t *testing.T
}

func (h pgHelper) newIsolatedSchemaPool(ctx context.Context, env *pgTestEnv, maxConns int32) *pgxpool.Pool {
	h.t.Helper()
	schemaName := fmt.Sprintf("t_%d", schemaSeq.Add(1))
	quotedSchema, err := postgres.QuoteIdent(schemaName)
	if err != nil {
		h.t.Fatalf("QuoteIdent(%q): %v", schemaName, err)
	}

	if _, err := env.adminPool.Exec(ctx, "CREATE SCHEMA "+quotedSchema); err != nil {
		h.t.Fatalf("CREATE SCHEMA %s: %v", schemaName, err)
	}

	cfg, err := pgxpool.ParseConfig(env.connString)
	if err != nil {
		h.t.Fatalf("ParseConfig: %v", err)
	}
	cfg.MaxConns = maxConns
	cfg.ConnConfig.RuntimeParams["search_path"] = quotedSchema + ", public"

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		h.t.Fatalf("NewWithConfig(%s): %v", schemaName, err)
	}

	h.t.Cleanup(func() {
		pool.Close()
		dropCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		_, _ = env.adminPool.Exec(dropCtx, "DROP SCHEMA IF EXISTS "+quotedSchema+" CASCADE")
	})

	return pool
}

func (h pgHelper) newIsolatedTestDB(ctx context.Context, env *pgTestEnv) *pgxpool.Pool {
	h.t.Helper()
	pool := h.newIsolatedSchemaPool(ctx, env, 8)
	h.applyTestSchema(ctx, pool, env.hasVector)
	return pool
}

func (h pgHelper) applyTestSchema(ctx context.Context, pool *pgxpool.Pool, hasVector bool) {
	h.t.Helper()
	if _, err := pool.Exec(ctx, testSchemaSQL); err != nil {
		h.t.Fatalf("apply testdata/schema.sql: %v", err)
	}
	if hasVector {
		if _, err := pool.Exec(ctx, vectorColumnDDL); err != nil {
			h.t.Fatalf("apply vector DDL: %v", err)
		}
	}
}

type capturedQuery struct {
	sql  string
	args []any
}

type capturingDB struct {
	base    aippgx.DB
	mu      sync.Mutex
	queries []capturedQuery
}

func newCapturingDB(base aippgx.DB) *capturingDB {
	return &capturingDB{base: base}
}

func (c *capturingDB) record(sql string, args []any) {
	c.mu.Lock()
	c.queries = append(c.queries, capturedQuery{
		sql:  sql,
		args: slices.Clone(args),
	})
	c.mu.Unlock()
}

func (c *capturingDB) reset() {
	c.mu.Lock()
	c.queries = c.queries[:0]
	c.mu.Unlock()
}

func (c *capturingDB) snapshot() []capturedQuery {
	c.mu.Lock()
	out := slices.Clone(c.queries)
	c.mu.Unlock()
	return out
}

func (c *capturingDB) Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error) {
	c.record(sql, arguments)
	return c.base.Exec(ctx, sql, arguments...)
}

func (c *capturingDB) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	c.record(sql, args)
	return c.base.Query(ctx, sql, args...)
}

func (c *capturingDB) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	c.record(sql, args)
	return c.base.QueryRow(ctx, sql, args...)
}

func (c *capturingDB) Begin(ctx context.Context) (pgx.Tx, error) {
	tx, err := c.base.Begin(ctx)
	if err != nil {
		return nil, err
	}
	return &capturingTx{Tx: tx, parent: c}, nil
}

type capturingTx struct {
	pgx.Tx
	parent *capturingDB
}

func (t *capturingTx) Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error) {
	t.parent.record(sql, arguments)
	return t.Tx.Exec(ctx, sql, arguments...)
}

func (t *capturingTx) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	t.parent.record(sql, args)
	return t.Tx.Query(ctx, sql, args...)
}

func (t *capturingTx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	t.parent.record(sql, args)
	return t.Tx.QueryRow(ctx, sql, args...)
}

func buildItemsPGSchema(hasVector bool) *postgres.Table {
	cols := []postgres.ColumnSpec{
		{FieldPath: "id", Column: "id", Type: postgres.TypeText, Behavior: fields.BehaviorIdentifier},
		{FieldPath: "org_id", Column: "org_id", Type: postgres.TypeText, Behavior: fields.BehaviorImmutable},
		{FieldPath: "sku", Column: "sku", Type: postgres.TypeText, Index: postgres.IndexBTree},
		{FieldPath: "code", Column: "code", Type: postgres.TypeText, Index: postgres.IndexBTree, Collation: "C"},
		{FieldPath: "title", Column: "title", Kind: postgres.KindTrigram, Index: postgres.IndexGIN},
		{FieldPath: "description", Column: "description", Type: postgres.TypeText, Nullable: true},
		{FieldPath: "category", Column: "category", Type: postgres.TypeText, Index: postgres.IndexBTree},
		{FieldPath: "price", Column: "price", Type: postgres.TypeNumeric, Index: postgres.IndexBTree},
		{FieldPath: "priority", Column: "priority", Type: postgres.TypeInt, Index: postgres.IndexBTree},
		{FieldPath: "rank", Column: "rank", Type: postgres.TypeInt, Nullable: true},
		{FieldPath: "active", Column: "active", Type: postgres.TypeBool},
		{FieldPath: "big_counter", Column: "big_counter", Type: postgres.TypeNumeric},
		{FieldPath: "duration", Column: "duration", Type: postgres.TypeInterval},
		{FieldPath: "author.name", Column: "author_name", Type: postgres.TypeText, Nullable: true},
		{FieldPath: "tags", Column: "tags", Kind: postgres.KindArray, ElementType: postgres.TypeText, Index: postgres.IndexGIN},
		{FieldPath: "labels", Column: "labels", Kind: postgres.KindJSONB, Nullable: true, Index: postgres.IndexGIN},
		{FieldPath: "attrs", Column: "attrs", Kind: postgres.KindJSONB, Index: postgres.IndexGINJSONBPathOps},
		{FieldPath: "line_items", Column: "line_items", Kind: postgres.KindJSONB, Nullable: true},
		{FieldPath: "search", Column: "search_vec", Kind: postgres.KindTSVector, TSConfig: "english", Index: postgres.IndexGIN},
		{FieldPath: "secret_token", Column: "secret_token", Type: postgres.TypeText, Behavior: fields.BehaviorInputOnly},
		{FieldPath: "immutable_tag", Column: "immutable_tag", Type: postgres.TypeText, Behavior: fields.BehaviorImmutable},
		{FieldPath: "etag", Column: "etag", Type: postgres.TypeText},
		{FieldPath: "created_at", Column: "created_at", Type: postgres.TypeTimestamptz, Behavior: fields.BehaviorOutputOnly},
		{FieldPath: "updated_at", Column: "updated_at", Type: postgres.TypeTimestamptz, Behavior: fields.BehaviorOutputOnly},
		{FieldPath: "delete_time", Column: "delete_time", Type: postgres.TypeTimestamptz, Nullable: true},
		{FieldPath: "purge_time", Column: "purge_time", Type: postgres.TypeTimestamptz, Nullable: true},
		{FieldPath: "expire_time", Column: "expire_time", Type: postgres.TypeTimestamptz, Nullable: true},
	}
	if hasVector {
		cols = append(cols, postgres.ColumnSpec{
			FieldPath:  "embedding",
			Column:     "embedding",
			Kind:       postgres.KindCustom,
			Type:       postgres.MustParsePGType("vector"),
			Filterable: fields.Set(true),
			Sortable:   fields.Set(true),
			Index:      postgres.IndexHNSW,
		})
	}
	return postgres.MustNewTable(postgres.TableConfig{
		Table:      "items",
		Columns:    cols,
		PrimaryKey: []string{"id"},
	})
}

func buildItemsFilterSchema(hasVector bool) *filtering.Schema {
	specs := []filtering.FieldSpec{
		{Name: "id", Type: filtering.StringType()},
		{Name: "org_id", Type: filtering.StringType()},
		{Name: "sku", Type: filtering.StringType()},
		{Name: "code", Type: filtering.StringType()},
		{Name: "title", Type: filtering.StringType()},
		{Name: "description", Type: filtering.StringType()},
		{Name: "category", Type: filtering.StringType()},
		{Name: "price", Type: filtering.Float64Type()},
		{Name: "priority", Type: filtering.Int64Type()},
		{Name: "rank", Type: filtering.Int64Type()},
		{Name: "active", Type: filtering.BoolType()},
		{Name: "big_counter", Type: filtering.Uint64Type()},
		{Name: "duration", Type: filtering.DurationType()},
		{Name: "author", Type: filtering.MessageType(
			filtering.FieldSpec{Name: "name", Type: filtering.StringType()},
		)},
		{Name: "tags", Type: filtering.RepeatedType(filtering.StringType())},
		{Name: "labels", Type: filtering.StructType()},
		{Name: "attrs", Type: filtering.MapType(filtering.TypeString, filtering.StringType())},
		{Name: "line_items", Type: filtering.RepeatedType(filtering.MessageType(
			filtering.FieldSpec{Name: "sku", Type: filtering.StringType()},
			filtering.FieldSpec{Name: "qty", Type: filtering.Int64Type()},
		))},
		{Name: "search", Type: filtering.StringType()},
		{Name: "created_at", Type: filtering.TimestampType()},
	}
	opts := filtering.SchemaOptions{UndefinedMapKeys: true}
	if hasVector {
		specs = append(specs, filtering.FieldSpec{Name: "embedding", Type: filtering.StringType()})
		opts.Functions = []filtering.FunctionSpec{
			{
				Name: "cosine_distance",
				Params: []filtering.ParamSpec{
					{Kind: filtering.ParamField, Type: filtering.TypeString},
					{Kind: filtering.ParamLiteral, Type: filtering.TypeString},
				},
				ReturnType: filtering.TypeFloat64,
			},
		}
	}
	return filtering.MustNewSchema(specs, opts)
}

func buildRevisionsPGSchemas() (*postgres.Table, *postgres.Table) {
	revSchema := postgres.MustNewTable(postgres.TableConfig{
		Table: "revisions",
		Columns: []postgres.ColumnSpec{
			{FieldPath: "parent_id", Column: "parent_id", Type: postgres.TypeText},
			{FieldPath: "revision_id", Column: "revision_id", Type: postgres.TypeText},
			{FieldPath: "snapshot", Column: "snapshot", Kind: postgres.KindJSONB},
			{FieldPath: "create_time", Column: "create_time", Type: postgres.TypeTimestamptz},
			{FieldPath: "author", Column: "author", Type: postgres.TypeText},
		},
		PrimaryKey: []string{"parent_id", "revision_id"},
	})
	aliasSchema := postgres.MustNewTable(postgres.TableConfig{
		Table: "revision_aliases",
		Columns: []postgres.ColumnSpec{
			{FieldPath: "parent_id", Column: "parent_id", Type: postgres.TypeText},
			{FieldPath: "alias_id", Column: "alias_id", Type: postgres.TypeText},
			{FieldPath: "revision_id", Column: "revision_id", Type: postgres.TypeText},
		},
		PrimaryKey: []string{"parent_id", "alias_id"},
	})
	return revSchema, aliasSchema
}

func (h pgHelper) seedDefaultParentOrg(ctx context.Context, pool *pgxpool.Pool) {
	h.t.Helper()
	if _, err := pool.Exec(ctx, `INSERT INTO parent_orgs (id, name) VALUES ('org-1', 'Org org-1')`); err != nil {
		h.t.Fatalf("seed parent_orgs(org-1): %v", err)
	}
}

func (h pgHelper) queryStringColumn(ctx context.Context, pool *pgxpool.Pool, sql string, args ...any) []string {
	h.t.Helper()
	rows, err := pool.Query(ctx, sql, args...)
	if err != nil {
		h.t.Fatalf("Query(%s) err = %v", sql, err)
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			h.t.Fatalf("Scan: %v", err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		h.t.Fatalf("rows.Err: %v", err)
	}
	return out
}

// -----------------------------------------------------------------------------
// Suite 1: IdempotencyStore integration
// -----------------------------------------------------------------------------

func TestIdempotencyStoreIntegration(t *testing.T) {
	for _, env := range pgEnvs {
		t.Run(env.name, func(t *testing.T) {
			t.Run("DefaultTableConformance", func(t *testing.T) {
				idempotencytest.RunStoreConformance(t, func(t *testing.T) idempotency.Store {
					t.Helper()
					ctx := t.Context()
					pool := pgHelper{t: t}.newIsolatedSchemaPool(ctx, env, 16)
					ddl, err := aippgx.IdempotencyMigrationSQL()
					if err != nil {
						t.Fatalf("IdempotencyMigrationSQL: %v", err)
					}
					if _, err := pool.Exec(ctx, ddl); err != nil {
						t.Fatalf("exec idempotency DDL: %v", err)
					}
					return aippgx.MustNewIdempotencyStore(pool)
				})
			})

			t.Run("CustomTableConformance", func(t *testing.T) {
				customTable := postgres.MustNewTableRef("", "custom_idemp_records", "")
				idempotencytest.RunStoreConformance(t, func(t *testing.T) idempotency.Store {
					t.Helper()
					ctx := t.Context()
					pool := pgHelper{t: t}.newIsolatedSchemaPool(ctx, env, 16)
					ddl, err := aippgx.IdempotencyMigrationSQL(aippgx.StoreConfig{Table: customTable})
					if err != nil {
						t.Fatalf("IdempotencyMigrationSQL(custom): %v", err)
					}
					if _, err := pool.Exec(ctx, ddl); err != nil {
						t.Fatalf("exec custom idempotency DDL: %v", err)
					}
					return aippgx.MustNewIdempotencyStore(pool, aippgx.StoreConfig{Table: customTable})
				})
			})

			t.Run("DeleteExpired", func(t *testing.T) {
				ctx := t.Context()
				pool := pgHelper{t: t}.newIsolatedSchemaPool(ctx, env, 4)
				ddl, err := aippgx.IdempotencyMigrationSQL()
				if err != nil {
					t.Fatalf("IdempotencyMigrationSQL: %v", err)
				}
				if _, err := pool.Exec(ctx, ddl); err != nil {
					t.Fatalf("exec idempotency DDL: %v", err)
				}
				store := aippgx.MustNewIdempotencyStore(pool)
				base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
				cutoff := base.Add(10 * time.Minute)

				kExpCompleted := idempotency.RecordKey{Scope: "items.create", RequestID: idempotency.NewRequestID()}
				c1, err := store.Claim(ctx, idempotency.ClaimRequest{Key: kExpCompleted, Now: base, LeaseExpiresAt: base.Add(time.Minute)})
				if err != nil || !c1.Acquired {
					t.Fatalf("claim kExpCompleted = (%+v, %v)", c1, err)
				}
				if err := store.Complete(ctx, kExpCompleted, c1.Token, idempotency.Outcome{Response: []byte("ok")}, base.Add(5*time.Minute)); err != nil {
					t.Fatalf("complete kExpCompleted: %v", err)
				}

				kExpFailed := idempotency.RecordKey{Scope: "items.create", RequestID: idempotency.NewRequestID()}
				c2, err := store.Claim(ctx, idempotency.ClaimRequest{Key: kExpFailed, Now: base, LeaseExpiresAt: base.Add(time.Minute)})
				if err != nil || !c2.Acquired {
					t.Fatalf("claim kExpFailed = (%+v, %v)", c2, err)
				}
				if err := store.Complete(ctx, kExpFailed, c2.Token, idempotency.Outcome{
					Failure: &idempotency.StoredError{
						Code:    aipstatus.CodeInvalidArgument,
						Message: "Invalid.",
						Info:    aipstatus.ErrorInfo{Reason: "INVALID_INPUT", Domain: "example.com/items"},
					},
				}, cutoff); err != nil {
					t.Fatalf("complete kExpFailed: %v", err)
				}

				kExpLease := idempotency.RecordKey{Scope: "items.create", RequestID: idempotency.NewRequestID()}
				if c3, err := store.Claim(ctx, idempotency.ClaimRequest{Key: kExpLease, Now: base, LeaseExpiresAt: base.Add(3 * time.Minute)}); err != nil || !c3.Acquired {
					t.Fatalf("claim kExpLease = (%+v, %v)", c3, err)
				}

				kActiveDone := idempotency.RecordKey{Scope: "items.create", RequestID: idempotency.NewRequestID()}
				c4, err := store.Claim(ctx, idempotency.ClaimRequest{Key: kActiveDone, Now: base, LeaseExpiresAt: base.Add(time.Minute)})
				if err != nil || !c4.Acquired {
					t.Fatalf("claim kActiveDone = (%+v, %v)", c4, err)
				}
				if err := store.Complete(ctx, kActiveDone, c4.Token, idempotency.Outcome{Response: []byte("alive")}, cutoff.Add(time.Hour)); err != nil {
					t.Fatalf("complete kActiveDone: %v", err)
				}

				kActiveLease := idempotency.RecordKey{Scope: "items.create", RequestID: idempotency.NewRequestID()}
				if c5, err := store.Claim(ctx, idempotency.ClaimRequest{Key: kActiveLease, Now: base, LeaseExpiresAt: cutoff.Add(time.Minute)}); err != nil || !c5.Acquired {
					t.Fatalf("claim kActiveLease = (%+v, %v)", c5, err)
				}

				deleted, err := store.DeleteExpired(ctx, cutoff)
				if err != nil {
					t.Fatalf("DeleteExpired() err = %v", err)
				}
				if deleted != 3 {
					t.Fatalf("DeleteExpired() = %d, want 3", deleted)
				}

				for _, k := range []idempotency.RecordKey{kExpCompleted, kExpFailed, kExpLease} {
					reclaim, err := store.Claim(ctx, idempotency.ClaimRequest{Key: k, Now: base, LeaseExpiresAt: base.Add(time.Minute)})
					if err != nil || !reclaim.Acquired {
						t.Errorf("expired key %+v reclaim = (%+v, %v), want acquired", k, reclaim, err)
					}
				}
				for _, k := range []idempotency.RecordKey{kActiveDone, kActiveLease} {
					replay, err := store.Claim(ctx, idempotency.ClaimRequest{Key: k, Now: base, LeaseExpiresAt: base.Add(time.Minute)})
					if err != nil || replay.Acquired {
						t.Errorf("active key %+v replay = (%+v, %v), want non-acquired", k, replay, err)
					}
				}
			})

			t.Run("TypedRunEndToEnd", func(t *testing.T) {
				ctx := t.Context()
				pool := pgHelper{t: t}.newIsolatedSchemaPool(ctx, env, 4)
				ddl, err := aippgx.IdempotencyMigrationSQL()
				if err != nil {
					t.Fatalf("IdempotencyMigrationSQL: %v", err)
				}
				if _, err := pool.Exec(ctx, ddl); err != nil {
					t.Fatalf("exec idempotency DDL: %v", err)
				}
				store := aippgx.MustNewIdempotencyStore(pool)
				runner := idempotency.MustNewRunner(store)

				type createdBook struct {
					Name  string `json:"name"`
					Title string `json:"title"`
				}
				reqID := idempotency.NewRequestID().String()
				key := idempotency.Key{
					ID:          reqID,
					Scope:       "books.create",
					Fingerprint: idempotency.HashFingerprint([]byte("dune")),
				}

				calls := 0
				res1, replayed1, err := idempotency.Run(ctx, runner, key, func(context.Context) (createdBook, error) {
					calls++
					return createdBook{Name: "books/1", Title: "Dune"}, nil
				})
				if err != nil || replayed1 || calls != 1 || res1 != (createdBook{Name: "books/1", Title: "Dune"}) {
					t.Fatalf("first Run = (%+v, %v, %v, calls=%d)", res1, replayed1, err, calls)
				}

				res2, replayed2, err := idempotency.Run(ctx, runner, key, func(context.Context) (createdBook, error) {
					calls++
					return createdBook{Name: "books/2", Title: "Other"}, nil
				})
				if err != nil || !replayed2 || calls != 1 || res2 != res1 {
					t.Fatalf("replayed Run = (%+v, %v, %v, calls=%d)", res2, replayed2, err, calls)
				}

				mismatchKey := idempotency.Key{
					ID:          reqID,
					Scope:       "books.create",
					Fingerprint: idempotency.HashFingerprint([]byte("different-payload")),
				}
				if _, _, err := idempotency.Run(ctx, runner, mismatchKey, func(context.Context) (createdBook, error) {
					calls++
					return createdBook{}, nil
				}); aipstatus.CodeOf(err) != aipstatus.CodeInvalidArgument {
					t.Errorf("fingerprint mismatch err = %v, want INVALID_ARGUMENT", err)
				}

				valCtx := idempotency.WithValidateOnly(ctx, true)
				valRes, valReplayed, err := idempotency.Run(valCtx, runner, key, func(context.Context) (createdBook, error) {
					calls++
					return createdBook{Name: "books/preview", Title: "Preview"}, nil
				})
				if err != nil || valReplayed || calls != 2 || valRes.Name != "books/preview" {
					t.Fatalf("validate-only Run = (%+v, %v, %v, calls=%d)", valRes, valReplayed, err, calls)
				}
			})
		})
	}
}

// -----------------------------------------------------------------------------
// Suite 2: LROStore integration
// -----------------------------------------------------------------------------

func TestLROStoreIntegration(t *testing.T) {
	for _, env := range pgEnvs {
		t.Run(env.name, func(t *testing.T) {
			t.Run("DefaultTableConformance", func(t *testing.T) {
				lrotest.RunStoreConformance(t, func(t *testing.T) lro.Store {
					t.Helper()
					ctx := t.Context()
					pool := pgHelper{t: t}.newIsolatedSchemaPool(ctx, env, 16)
					ddl, err := aippgx.LROMigrationSQL()
					if err != nil {
						t.Fatalf("LROMigrationSQL: %v", err)
					}
					if _, err := pool.Exec(ctx, ddl); err != nil {
						t.Fatalf("exec LRO DDL: %v", err)
					}
					return aippgx.MustNewLROStore(pool)
				})
			})

			t.Run("CustomTableConformance", func(t *testing.T) {
				customTable := postgres.MustNewTableRef("", "custom_lro_ops", "")
				lrotest.RunStoreConformance(t, func(t *testing.T) lro.Store {
					t.Helper()
					ctx := t.Context()
					pool := pgHelper{t: t}.newIsolatedSchemaPool(ctx, env, 16)
					ddl, err := aippgx.LROMigrationSQL(aippgx.StoreConfig{Table: customTable})
					if err != nil {
						t.Fatalf("LROMigrationSQL(custom): %v", err)
					}
					if _, err := pool.Exec(ctx, ddl); err != nil {
						t.Fatalf("exec custom LRO DDL: %v", err)
					}
					return aippgx.MustNewLROStore(pool, aippgx.StoreConfig{Table: customTable})
				})
			})

			t.Run("ConcurrentReadCommittedRaces", func(t *testing.T) {
				testLROConcurrentRaces(t, env)
			})

			t.Run("AllNineErrorDetailsRoundTrip", func(t *testing.T) {
				testLRONineDetailsRoundTrip(t, env)
			})
		})
	}
}

func testLROConcurrentRaces(t *testing.T, env *pgTestEnv) {
	t.Helper()
	ctx := t.Context()
	pool := pgHelper{t: t}.newIsolatedSchemaPool(ctx, env, 20)
	ddl, err := aippgx.LROMigrationSQL()
	if err != nil {
		t.Fatalf("LROMigrationSQL: %v", err)
	}
	if _, err := pool.Exec(ctx, ddl); err != nil {
		t.Fatalf("exec LRO DDL: %v", err)
	}
	store := aippgx.MustNewLROStore(pool)
	base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	t.Run("RejectVsAllowQueue", func(t *testing.T) {
		target := "projects/p1/items/race-reject-allow"
		policies := []lro.ParallelPolicy{
			lro.ParallelPolicyUnspecified, lro.ParallelPolicyUnspecified, lro.ParallelPolicyUnspecified,
			lro.ParallelPolicyReject, lro.ParallelPolicyReject, lro.ParallelPolicyReject,
			lro.ParallelPolicyAllow, lro.ParallelPolicyAllow, lro.ParallelPolicyAllow,
			lro.ParallelPolicyQueue, lro.ParallelPolicyQueue, lro.ParallelPolicyQueue,
		}
		start := make(chan struct{})
		type outcome struct {
			policy lro.ParallelPolicy
			err    error
		}
		outCh := make(chan outcome, len(policies))

		var wg sync.WaitGroup
		for i, pol := range policies {
			wg.Go(func() {
				<-start
				_, err := store.Create(ctx, lro.CreateRequest{
					Operation: lro.Operation{
						Name:       fmt.Sprintf("projects/p1/operations/ra-%02d", i),
						Target:     target,
						CreateTime: base.Add(time.Duration(i) * time.Millisecond),
						UpdateTime: base.Add(time.Duration(i) * time.Millisecond),
					},
					ParallelPolicy: pol,
				})
				outCh <- outcome{policy: pol, err: err}
			})
		}
		close(start)
		wg.Wait()
		close(outCh)

		rejectOK := 0
		allowQueueOK := 0
		for o := range outCh {
			switch o.policy {
			case lro.ParallelPolicyUnspecified, lro.ParallelPolicyReject:
				if o.err == nil {
					rejectOK++
				} else if !errors.Is(o.err, lro.ErrParallelOperation) {
					t.Errorf("%s returned unexpected err = %v", o.policy, o.err)
				}
			case lro.ParallelPolicyAllow, lro.ParallelPolicyQueue:
				if o.err != nil {
					t.Errorf("%s returned unexpected err = %v", o.policy, o.err)
				} else {
					allowQueueOK++
				}
			default:
			}
		}
		if rejectOK > 1 {
			t.Errorf("at most 1 Reject may succeed concurrently, got %d", rejectOK)
		}
		if allowQueueOK != 6 {
			t.Errorf("Allow+Queue succeeded = %d, want 6", allowQueueOK)
		}

		active, err := store.List(ctx, lro.StoreListRequest{AllParents: true, Target: target, ActiveOnly: true})
		if err != nil {
			t.Fatalf("List active: %v", err)
		}
		if len(active) != rejectOK+allowQueueOK {
			t.Errorf("active count = %d, want %d", len(active), rejectOK+allowQueueOK)
		}
	})

	t.Run("PreemptVsAllowQueue", func(t *testing.T) {
		target := "projects/p1/items/race-preempt-allow"
		policies := []lro.ParallelPolicy{
			lro.ParallelPolicyPreempt, lro.ParallelPolicyPreempt, lro.ParallelPolicyPreempt, lro.ParallelPolicyPreempt,
			lro.ParallelPolicyAllow, lro.ParallelPolicyAllow, lro.ParallelPolicyAllow, lro.ParallelPolicyAllow,
			lro.ParallelPolicyQueue, lro.ParallelPolicyQueue, lro.ParallelPolicyQueue, lro.ParallelPolicyQueue,
		}
		start := make(chan struct{})
		type outcome struct {
			name      string
			preempted []string
			err       error
		}
		outCh := make(chan outcome, len(policies))

		var wg sync.WaitGroup
		for i, pol := range policies {
			wg.Go(func() {
				<-start
				name := fmt.Sprintf("projects/p1/operations/pa-%02d", i)
				res, err := store.Create(ctx, lro.CreateRequest{
					Operation: lro.Operation{
						Name:       name,
						Target:     target,
						CreateTime: base.Add(time.Duration(i) * time.Millisecond),
						UpdateTime: base.Add(time.Duration(i) * time.Millisecond),
					},
					ParallelPolicy: pol,
				})
				outCh <- outcome{name: name, preempted: res.Preempted, err: err}
			})
		}
		close(start)
		wg.Wait()
		close(outCh)

		preemptedSet := make(map[string]struct{})
		for o := range outCh {
			if o.err != nil {
				t.Fatalf("Create(%s) err = %v", o.name, o.err)
			}
			for _, p := range o.preempted {
				if _, dup := preemptedSet[p]; dup {
					t.Errorf("operation %s preempted more than once", p)
				}
				preemptedSet[p] = struct{}{}
			}
		}

		active, err := store.List(ctx, lro.StoreListRequest{AllParents: true, Target: target, ActiveOnly: true})
		if err != nil {
			t.Fatalf("List active: %v", err)
		}
		if len(active) == 0 {
			t.Fatalf("expected at least 1 active operation after Preempt race")
		}
		if len(active)+len(preemptedSet) != len(policies) {
			t.Errorf("active(%d) + preempted(%d) = %d, want %d", len(active), len(preemptedSet), len(active)+len(preemptedSet), len(policies))
		}
		for name := range preemptedSet {
			op, err := store.Get(ctx, name)
			if err != nil {
				t.Fatalf("Get(preempted %s): %v", name, err)
			}
			if !op.Failed() || aipstatus.CodeOf(op.Error) != aipstatus.CodeAborted {
				t.Errorf("preempted op %s = %+v, want ABORTED failure", name, op)
			}
		}
	})
}

func testLRONineDetailsRoundTrip(t *testing.T, env *pgTestEnv) {
	t.Helper()
	ctx := t.Context()
	pool := pgHelper{t: t}.newIsolatedSchemaPool(ctx, env, 4)
	ddl, err := aippgx.LROMigrationSQL()
	if err != nil {
		t.Fatalf("LROMigrationSQL: %v", err)
	}
	if _, err := pool.Exec(ctx, ddl); err != nil {
		t.Fatalf("exec LRO DDL: %v", err)
	}
	store := aippgx.MustNewLROStore(pool)
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	wantBadRequest := aipstatus.BadRequest{
		FieldViolations: []aipstatus.FieldViolation{
			{
				Field:       "items[0].price",
				Description: "Price must be non-negative.",
				Reason:      "NEGATIVE_PRICE",
				LocalizedMessage: &aipstatus.LocalizedMessage{
					Locale:  "en-US",
					Message: "Price must not be negative.",
				},
			},
		},
	}
	wantPrecondition := aipstatus.PreconditionFailure{
		Violations: []aipstatus.PreconditionViolation{
			{Type: "TOS", Subject: "orgs/acme", Description: "Terms must be accepted."},
		},
	}
	wantQuota := aipstatus.QuotaFailure{
		Violations: []aipstatus.QuotaViolation{
			{
				Subject:          "orgs/acme",
				Description:      "Daily write limit reached.",
				APIService:       "items.example.com",
				QuotaMetric:      "items.example.com/writes",
				QuotaID:          "WritesPerDay",
				QuotaDimensions:  map[string]string{"region": "us-central1"},
				QuotaValue:       100,
				FutureQuotaValue: new(int64(250)),
			},
		},
	}
	wantResource := aipstatus.ResourceInfo{
		ResourceType: "items.example.com/Item",
		ResourceName: "orgs/acme/items/item-1",
		Owner:        "user:alice@example.com",
		Description:  "Target catalog item.",
	}
	wantRetry := aipstatus.RetryInfo{RetryDelay: 7500 * time.Millisecond}
	wantLocalized := aipstatus.LocalizedMessage{Locale: "fr-FR", Message: "Opération échouée."}
	wantHelp := aipstatus.Help{
		Links: []aipstatus.HelpLink{
			{Description: "Quota guide", URL: "https://example.com/docs/quotas"},
		},
	}
	wantDebug := aipstatus.DebugInfo{
		StackEntries: []string{"worker.go:42", "runner.go:101"},
		Detail:       "upstream returned 429",
	}
	wantRequest := aipstatus.RequestInfo{
		RequestID:   "req-998877",
		ServingData: "shard-04",
	}
	wantInfo := aipstatus.ErrorInfo{
		Reason:   "QUOTA_EXCEEDED",
		Domain:   "items.example.com",
		Metadata: map[string]string{"region": "us-central1", "tier": "standard"},
	}

	richErr := aipstatus.MustNew(
		aipstatus.CodeResourceExhausted,
		"Operation failed due to quota and validation issues.",
		wantInfo,
		aipstatus.Options{
			Details: []aipstatus.Detail{
				wantBadRequest,
				wantPrecondition,
				wantQuota,
				wantResource,
				wantRetry,
				wantLocalized,
				wantHelp,
				wantDebug,
				wantRequest,
			},
		},
	)

	opName := "projects/p1/operations/op-rich-err"
	if _, err := store.Create(ctx, lro.CreateRequest{
		Operation: lro.Operation{
			Name:       opName,
			CreateTime: now,
			UpdateTime: now,
		},
	}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := store.Complete(ctx, lro.CompleteRequest{
		Name:       opName,
		Error:      richErr,
		UpdateTime: now.Add(time.Second),
	}); err != nil {
		t.Fatalf("Complete: %v", err)
	}

	got, err := store.Get(ctx, opName)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !got.Failed() || got.Error == nil {
		t.Fatalf("Get() = %+v, want failed operation", got)
	}
	if got.Error.Code() != aipstatus.CodeResourceExhausted || got.Error.Message() != richErr.Message() {
		t.Fatalf("status = (%v, %q), want (%v, %q)", got.Error.Code(), got.Error.Message(), aipstatus.CodeResourceExhausted, richErr.Message())
	}
	if diff := cmp.Diff(wantInfo, got.Error.ErrorInfo()); diff != "" {
		t.Errorf("ErrorInfo diff (-want +got):\n%s", diff)
	}

	assertDetailEqual(t, got.Error, wantBadRequest)
	assertDetailEqual(t, got.Error, wantPrecondition)
	assertDetailEqual(t, got.Error, wantQuota)
	assertDetailEqual(t, got.Error, wantResource)
	assertDetailEqual(t, got.Error, wantRetry)
	assertDetailEqual(t, got.Error, wantLocalized)
	assertDetailEqual(t, got.Error, wantHelp)
	assertDetailEqual(t, got.Error, wantDebug)
	assertDetailEqual(t, got.Error, wantRequest)
}

func assertDetailEqual[T aipstatus.Detail](t *testing.T, err error, want T) {
	t.Helper()
	got, ok := aipstatus.DetailAs[T](err)
	if !ok {
		t.Fatalf("DetailAs[%T] = missing", want)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("DetailAs[%T] diff (-want +got):\n%s", want, diff)
	}
}

// -----------------------------------------------------------------------------
// Suite 3: Filter integration
// -----------------------------------------------------------------------------

func TestFilterIntegration(t *testing.T) {
	for _, env := range pgEnvs {
		t.Run(env.name, func(t *testing.T) {
			ctx := t.Context()
			h := pgHelper{t: t}
			pool := h.newIsolatedTestDB(ctx, env)
			h.seedDefaultParentOrg(ctx, pool)
			h.seedFilterItems(ctx, pool, env.hasVector)

			pgSchema := buildItemsPGSchema(env.hasVector)
			filterSchema := buildItemsFilterSchema(env.hasVector)

			var baseFilterOpts postgres.FilterOptions
			if env.hasVector {
				baseFilterOpts.Functions = map[string]postgres.FilterFunc{
					"cosine_distance": compileCosineDistance,
				}
			}

			cases := []struct {
				name        string
				expr        string
				opt         postgres.FilterOptions
				wantSQLPart string
				wantIDs     []string
			}{
				{
					name:    "scalar_range_and_numeric",
					expr:    `category = "books" AND price >= 19.99 AND price < 200.00 AND active = true`,
					wantIDs: []string{"i1", "i2"},
				},
				{
					name:    "numeric_exact_decimal",
					expr:    `price = 19.99`,
					wantIDs: []string{"i1"},
				},
				{
					name:    "null_safe_not_equals_includes_null",
					expr:    `description != "spam"`,
					wantIDs: []string{"i1", "i2", "i4", "i5", "i6", "i7"},
				},
				{
					name:    "opt_out_not_equals_excludes_null",
					expr:    `description != "spam"`,
					opt:     postgres.FilterOptions{DisableNullSafeNotEquals: true},
					wantIDs: []string{"i1", "i2", "i5", "i6", "i7"},
				},
				{
					name:    "traversed_not_equals_skips_unset_ancestor",
					expr:    `author.name != "Alice"`,
					wantIDs: []string{"i2", "i5"},
				},
				{
					name:        "not_is_not_true_includes_null",
					expr:        `NOT description = "spam"`,
					wantSQLPart: "IS NOT TRUE",
					wantIDs:     []string{"i1", "i2", "i4", "i5", "i6", "i7"},
				},
				{
					name:    "not_opt_out_excludes_null",
					expr:    `NOT description = "spam"`,
					opt:     postgres.FilterOptions{DisableNullSafeNot: true},
					wantIDs: []string{"i1", "i2", "i5", "i6", "i7"},
				},
				{
					name:        "or_collapse_scalar_in",
					expr:        `category = "games" OR category = "music"`,
					wantSQLPart: " IN (",
					wantIDs:     []string{"i4", "i5"},
				},
				{
					name:        "or_collapse_array_overlap",
					expr:        `tags:"rust" OR tags:"python"`,
					wantSQLPart: "&&",
					wantIDs:     []string{"i2", "i4"},
				},
				{
					name:        "or_collapse_jsonb_key_exists_any",
					expr:        `labels:env OR labels:tier`,
					wantSQLPart: "?|",
					wantIDs:     []string{"i1", "i2"},
				},
				{
					name:    "like_escaping_percent_and_underscore",
					expr:    `code = "PRE_100%*"`,
					wantIDs: []string{"i1"},
				},
				{
					name:    "like_escaping_backslash",
					expr:    `code = "PRE\\slash*"`,
					wantIDs: []string{"i2"},
				},
				{
					name:    "array_contains_and_wildcard",
					expr:    `tags:"go" AND tags:"post*"`,
					wantIDs: []string{"i1"},
				},
				{
					name:    "jsonb_containment_and_dotted_key",
					expr:    `labels.env = "prod" AND labels."app.k8s.io/name" = "api"`,
					wantIDs: []string{"i1"},
				},
				{
					name:    "jsonb_key_exists_and_nested_path",
					expr:    `labels:nested AND labels.nested.region = "us-east"`,
					wantIDs: []string{"i1"},
				},
				{
					name:    "jsonb_path_ops_containment",
					expr:    `attrs.color = "red"`,
					wantIDs: []string{"i1", "i3"},
				},
				{
					name:        "jsonb_array_elements_safe_on_json_null",
					expr:        `line_items.sku:"S*"`,
					wantSQLPart: "jsonb_array_elements",
					wantIDs:     []string{"i1", "i2"},
				},
				{
					name:    "tsvector_full_text_search",
					expr:    `search:"arrakis sandworm"`,
					wantIDs: []string{"i1"},
				},
				{
					name:    "trigram_case_insensitive",
					expr:    `title:"dune"`,
					wantIDs: []string{"i1", "i2"},
				},
				{
					name:    "trigram_case_sensitive",
					expr:    `title:"Dune"`,
					opt:     postgres.FilterOptions{CaseSensitiveTrigram: true},
					wantIDs: []string{"i1"},
				},
				{
					name:    "global_search_fanout",
					expr:    `"arrakis"`,
					wantIDs: []string{"i1"},
				},
				{
					name:    "uint64_above_max_int64_range",
					expr:    `big_counter > 9223372036854775807`,
					wantIDs: []string{"i5", "i6"},
				},
				{
					name:    "uint64_max_uint64_exact",
					expr:    `big_counter = 18446744073709551615`,
					wantIDs: []string{"i6"},
				},
				{
					name:    "interval_range",
					expr:    `duration >= 90s AND duration < 3600s`,
					wantIDs: []string{"i2", "i3"},
				},
			}

			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					opt := tc.opt
					opt.Functions = baseFilterOpts.Functions
					frag, err := pgSchema.FilterString(filterSchema, tc.expr, opt)
					if err != nil {
						t.Fatalf("FilterString(%q) err = %v", tc.expr, err)
					}
					if tc.wantSQLPart != "" && !strings.Contains(frag.SQL, tc.wantSQLPart) {
						t.Errorf("SQL %q missing expected substring %q", frag.SQL, tc.wantSQLPart)
					}
					got := pgHelper{t: t}.queryStringColumn(t.Context(), pool, `SELECT "id" FROM "items" WHERE `+frag.SQL+` ORDER BY "id" ASC`, frag.Args...)
					if diff := cmp.Diff(tc.wantIDs, got); diff != "" {
						t.Errorf("query %q (SQL=%s, args=%v) mismatch (-want +got):\n%s", tc.expr, frag.SQL, frag.Args, diff)
					}
				})
			}

			if env.hasVector {
				t.Run("pgvector_cosine_distance_hook", func(t *testing.T) {
					frag, err := pgSchema.FilterString(filterSchema, `cosine_distance(embedding, "[1,0,0,0]") < 0.25`, baseFilterOpts)
					if err != nil {
						t.Fatalf("FilterString(cosine_distance) err = %v", err)
					}
					got := pgHelper{t: t}.queryStringColumn(t.Context(), pool, `SELECT "id" FROM "items" WHERE `+frag.SQL+` ORDER BY "id" ASC`, frag.Args...)
					want := []string{"i1", "i2"}
					if diff := cmp.Diff(want, got); diff != "" {
						t.Errorf("pgvector filter mismatch (-want +got):\n%s", diff)
					}
				})
			}
		})
	}
}

func compileCosineDistance(ctx *postgres.FilterContext, call *filtering.CheckedCall) (postgres.Clause, error) {
	lhs, err := ctx.CompileArg(call.Arg(0))
	if err != nil {
		return postgres.Clause{}, err
	}
	rhs, err := ctx.CompileArg(call.Arg(1))
	if err != nil {
		return postgres.Clause{}, err
	}
	rhs, err = rhs.Rebind(1 + len(lhs.Args))
	if err != nil {
		return postgres.Clause{}, err
	}
	return postgres.Clause{
		SQL:  "(" + lhs.SQL + " <=> " + rhs.SQL + "::vector)",
		Args: append(lhs.Args, rhs.Args...),
	}, nil
}

func (h pgHelper) seedFilterItems(ctx context.Context, pool *pgxpool.Pool, hasVector bool) {
	h.t.Helper()
	base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	type seedRow struct {
		id         string
		sku        string
		code       string
		title      string
		desc       *string
		category   string
		price      string
		active     bool
		bigCounter string
		duration   time.Duration
		authorName *string
		tags       []string
		labels     []byte
		attrs      []byte
		lineItems  []byte
		vec        string
	}

	rows := []seedRow{
		{
			id: "i1", sku: "SKU-1", code: "PRE_100%x", title: "Dune Chronicles",
			desc: new("arrakis sandworm spice"), category: "books", price: "19.99", active: true,
			bigCounter: "100", duration: 30 * time.Second, authorName: new("Alice"),
			tags: []string{"go", "postgres"}, labels: []byte(`{"env":"prod","app.k8s.io/name":"api","nested":{"region":"us-east"}}`),
			attrs: []byte(`{"color":"red"}`), lineItems: []byte(`[{"sku":"S1","qty":5},{"sku":"S2","qty":1}]`),
			vec: "[1,0,0,0]",
		},
		{
			id: "i2", sku: "SKU-2", code: `PRE\slash-1`, title: "dune messiah",
			desc: new("sequel novel"), category: "books", price: "100.50", active: true,
			bigCounter: "9223372036854775807", duration: 90 * time.Second, authorName: new("Bob"),
			tags: []string{"go", "rust"}, labels: []byte(`{"tier":"gold"}`),
			attrs: []byte(`{"color":"blue"}`), lineItems: []byte(`[{"sku":"S1","qty":2}]`),
			vec: "[0.95,0.1,0,0]",
		},
		{
			id: "i3", sku: "SKU-3", code: "PREX1000y", title: "Spam Guide",
			desc: new("spam"), category: "books", price: "250.00", active: false,
			bigCounter: "0", duration: 5 * time.Minute, authorName: nil,
			tags: []string{}, labels: []byte(`null`),
			attrs: []byte(`{"color":"red"}`), lineItems: []byte(`null`),
			vec: "[0,1,0,0]",
		},
		{
			id: "i4", sku: "SKU-4", code: "OTHER-4", title: "Board Game",
			desc: nil, category: "games", price: "45.00", active: true,
			bigCounter: "42", duration: time.Hour, authorName: nil,
			tags: []string{"python"}, labels: nil,
			attrs: []byte(`{"color":"green"}`), lineItems: nil,
			vec: "[0,0,1,0]",
		},
		{
			id: "i5", sku: "SKU-5", code: "OTHER-5", title: "Vinyl Record",
			desc: new("jazz album"), category: "music", price: "35.00", active: true,
			bigCounter: "10000000000000000000", duration: 2 * time.Hour, authorName: new("Carol"),
			tags: []string{"jazz"}, labels: []byte(`{"other":"x"}`),
			attrs: []byte(`{"color":"black"}`), lineItems: []byte(`[]`),
			vec: "[0,0,0,1]",
		},
		{
			id: "i6", sku: "SKU-6", code: "OTHER-6", title: "Max Counter",
			desc: new("uint64 max"), category: "tools", price: "10.00", active: true,
			bigCounter: strconv.FormatUint(math.MaxUint64, 10), duration: 10 * time.Second, authorName: new("Alice"),
			tags: []string{"math"}, labels: []byte(`{}`),
			attrs: []byte(`{"color":"white"}`), lineItems: []byte(`"scalar-not-array"`),
			vec: "[0,0,0,1]",
		},
		{
			id: "i7", sku: "SKU-7", code: "OTHER-7", title: "Inactive Book",
			desc: new("draft"), category: "books", price: "50.00", active: false,
			bigCounter: "7", duration: 15 * time.Second, authorName: nil,
			tags: []string{"draft"}, labels: []byte(`{}`),
			attrs: []byte(`{"color":"gray"}`), lineItems: []byte(`[]`),
			vec: "[0,0,1,0]",
		},
	}

	const insertSQL = `INSERT INTO items (
		id, org_id, sku, code, title, description, category, price, active,
		big_counter, duration, author_name, tags, labels, attrs, line_items, created_at
	) VALUES ($1, 'org-1', $2, $3, $4, $5, $6, $7::numeric, $8, $9::numeric, $10, $11, $12, $13, $14, $15, $16)`

	for i, r := range rows {
		if _, err := pool.Exec(
			ctx, insertSQL,
			r.id, r.sku, r.code, r.title, r.desc, r.category, r.price, r.active,
			r.bigCounter, r.duration, r.authorName, r.tags, r.labels, r.attrs, r.lineItems,
			base.Add(time.Duration(i)*time.Minute),
		); err != nil {
			h.t.Fatalf("seed filter item %s: %v", r.id, err)
		}
		if hasVector {
			if _, err := pool.Exec(ctx, `UPDATE items SET embedding = $1::vector WHERE id = $2`, r.vec, r.id); err != nil {
				h.t.Fatalf("set embedding for %s: %v", r.id, err)
			}
		}
	}
}

// -----------------------------------------------------------------------------
// Suite 4: Order & Paginate integration
// -----------------------------------------------------------------------------

type pageItem struct {
	id        string
	code      string
	priority  int64
	rank      *int64
	createdAt time.Time
}

func TestOrderAndPaginateIntegration(t *testing.T) {
	for _, env := range pgEnvs {
		t.Run(env.name, func(t *testing.T) {
			ctx := t.Context()
			h := pgHelper{t: t}
			pool := h.newIsolatedTestDB(ctx, env)
			h.seedDefaultParentOrg(ctx, pool)
			h.seedOrderPaginateItems(ctx, pool, env.hasVector)

			pgSchema := buildItemsPGSchema(env.hasVector)
			pager := pagination.MustNewPager(
				pagination.MustNewHMACSHA256([]byte("0123456789abcdef0123456789abcdef")),
				pagination.PagerConfig{
					DefaultPageSize: 3,
					MaxPageSize:     10,
					AllowSkip:       true,
				},
			)

			extract := func(it pageItem, field string) (pagination.KeyValue, error) {
				switch field {
				case "id":
					return pagination.StringKey(it.id), nil
				case "code":
					return pagination.StringKey(it.code), nil
				case "priority":
					return pagination.Int64Key(it.priority), nil
				case "rank":
					if it.rank == nil {
						return pagination.NullKey(), nil
					}
					return pagination.Int64Key(*it.rank), nil
				case "created_at":
					return pagination.TimeKey(it.createdAt), nil
				default:
					return pagination.KeyValue{}, fmt.Errorf("unexpected key field %q", field)
				}
			}

			t.Run("UniformTupleSeek", func(t *testing.T) {
				subCtx := t.Context()
				sub := pgHelper{t: t}
				compiledOrd, err := pgSchema.OrderRaw(ordering.MustParse("created_at desc"))
				if err != nil {
					t.Fatalf("OrderRaw: %v", err)
				}
				if !compiledOrd.CanUseTupleSeek() {
					t.Fatalf("expected CanUseTupleSeek() == true")
				}
				want := sub.fetchDirectOrderIDs(subCtx, pool, compiledOrd)
				got := sub.traverseKeysetPages(subCtx, pool, pgSchema, pager, compiledOrd, 3, extract)
				if diff := cmp.Diff(want, got); diff != "" {
					t.Errorf("uniform tuple traversal diff (-want +got):\n%s", diff)
				}
			})

			t.Run("MixedDirectionFactoredSeek", func(t *testing.T) {
				subCtx := t.Context()
				sub := pgHelper{t: t}
				compiledOrd, err := pgSchema.OrderRaw(
					ordering.MustParse("priority desc"),
					postgres.OrderOptions{PreserveTieBreakerDirection: true},
				)
				if err != nil {
					t.Fatalf("OrderRaw: %v", err)
				}
				if compiledOrd.CanUseTupleSeek() {
					t.Fatalf("expected CanUseTupleSeek() == false for mixed directions")
				}
				want := sub.fetchDirectOrderIDs(subCtx, pool, compiledOrd)
				got := sub.traverseKeysetPages(subCtx, pool, pgSchema, pager, compiledOrd, 3, extract)
				if diff := cmp.Diff(want, got); diff != "" {
					t.Errorf("mixed factored traversal diff (-want +got):\n%s", diff)
				}
			})

			t.Run("NullableNullsFirstWithNullCursor", func(t *testing.T) {
				subCtx := t.Context()
				sub := pgHelper{t: t}
				ordSchema := ordering.MustNewSchema(ordering.SchemaConfig{
					Fields: []ordering.FieldSpec{
						{Path: "rank", Type: ordering.TypeInt64, Nulls: ordering.NullsFirst},
						{Path: "id", Type: ordering.TypeString},
					},
					TieBreaker: "id",
				})
				plan := ordSchema.MustParse("rank")
				compiledOrd, err := pgSchema.Order(plan)
				if err != nil {
					t.Fatalf("Order(NULLS FIRST): %v", err)
				}
				want := sub.fetchDirectOrderIDs(subCtx, pool, compiledOrd)
				// Page size 2 forces a page boundary right in the middle of the 3 NULL rank rows.
				got := sub.traverseKeysetPages(subCtx, pool, pgSchema, pager, compiledOrd, 2, extract)
				if diff := cmp.Diff(want, got); diff != "" {
					t.Errorf("NULLS FIRST traversal diff (-want +got):\n%s", diff)
				}
			})

			t.Run("NullableNullsLastWithNullCursor", func(t *testing.T) {
				subCtx := t.Context()
				sub := pgHelper{t: t}
				ordSchema := ordering.MustNewSchema(ordering.SchemaConfig{
					Fields: []ordering.FieldSpec{
						{Path: "rank", Type: ordering.TypeInt64, Nulls: ordering.NullsLast},
						{Path: "id", Type: ordering.TypeString},
					},
					TieBreaker: "id",
				})
				plan := ordSchema.MustParse("rank desc")
				compiledOrd, err := pgSchema.Order(plan)
				if err != nil {
					t.Fatalf("Order(NULLS LAST): %v", err)
				}
				want := sub.fetchDirectOrderIDs(subCtx, pool, compiledOrd)
				// Page size 2 forces transitions from non-NULL into NULL and between NULL rows.
				got := sub.traverseKeysetPages(subCtx, pool, pgSchema, pager, compiledOrd, 2, extract)
				if diff := cmp.Diff(want, got); diff != "" {
					t.Errorf("NULLS LAST traversal diff (-want +got):\n%s", diff)
				}
			})

			t.Run("CollateCOrdering", func(t *testing.T) {
				subCtx := t.Context()
				sub := pgHelper{t: t}
				compiledOrd, err := pgSchema.OrderRaw(ordering.MustParse("code"))
				if err != nil {
					t.Fatalf("OrderRaw(code): %v", err)
				}
				want := sub.fetchDirectOrderIDs(subCtx, pool, compiledOrd)
				got := sub.traverseKeysetPages(subCtx, pool, pgSchema, pager, compiledOrd, 4, extract)
				if diff := cmp.Diff(want, got); diff != "" {
					t.Errorf("COLLATE C traversal diff (-want +got):\n%s", diff)
				}
				if got[0] != "p01" || got[len(got)-1] != "p11" {
					t.Errorf("COLLATE C byte order endpoints = (%s, %s), want (p01, p11)", got[0], got[len(got)-1])
				}
			})

			t.Run("WithSkipAndLookaheadBoundary", func(t *testing.T) {
				subCtx := t.Context()
				sub := pgHelper{t: t}
				compiledOrd, err := pgSchema.OrderRaw(ordering.MustParse("id"))
				if err != nil {
					t.Fatalf("OrderRaw(id): %v", err)
				}
				all := sub.fetchDirectOrderIDs(subCtx, pool, compiledOrd)

				res, err := pager.Parse(pagination.Request{PageSize: 3, Skip: 4})
				if err != nil {
					t.Fatalf("pager.Parse: %v", err)
				}
				cp, err := pgSchema.Paginate(compiledOrd, res, postgres.PaginateOptions{AllowSkip: true})
				if err != nil {
					t.Fatalf("Paginate(AllowSkip): %v", err)
				}
				page1 := sub.execPageQuery(subCtx, pool, pager, cp, extract)
				got1 := itemIDs(page1.Items)
				if diff := cmp.Diff(all[4:7], got1); diff != "" {
					t.Errorf("skip page 1 diff (-want +got):\n%s", diff)
				}
				if page1.NextPageToken == "" {
					t.Fatalf("expected non-empty NextPageToken after skipped page 1")
				}

				res2, err := pager.Parse(pagination.Request{PageSize: 4, PageToken: page1.NextPageToken})
				if err != nil {
					t.Fatalf("pager.Parse(page 2): %v", err)
				}
				cp2, err := pgSchema.Paginate(compiledOrd, res2)
				if err != nil {
					t.Fatalf("Paginate(page 2): %v", err)
				}
				page2 := sub.execPageQuery(subCtx, pool, pager, cp2, extract)
				if diff := cmp.Diff(all[7:], itemIDs(page2.Items)); diff != "" {
					t.Errorf("page 2 diff (-want +got):\n%s", diff)
				}
				if page2.NextPageToken != "" {
					t.Errorf("exact-boundary final page NextPageToken = %q, want empty", page2.NextPageToken)
				}
			})

			t.Run("CountAndEstimateCount", func(t *testing.T) {
				subCtx := t.Context()
				countFrag, err := pgSchema.CountQuery(postgres.Clause{SQL: `"priority" >= $1`, Args: []any{2}})
				if err != nil {
					t.Fatalf("CountQuery: %v", err)
				}
				var exact int64
				if err := pool.QueryRow(subCtx, countFrag.SQL, countFrag.Args...).Scan(&exact); err != nil {
					t.Fatalf("exec CountQuery: %v", err)
				}
				if exact != 7 {
					t.Errorf("CountQuery = %d, want 7", exact)
				}

				if _, err := pool.Exec(subCtx, "ANALYZE items"); err != nil {
					t.Fatalf("ANALYZE items: %v", err)
				}
				estFrag, err := pgSchema.EstimateCountQuery()
				if err != nil {
					t.Fatalf("EstimateCountQuery: %v", err)
				}
				var est int64
				if err := pool.QueryRow(subCtx, estFrag.SQL, estFrag.Args...).Scan(&est); err != nil {
					t.Fatalf("exec EstimateCountQuery: %v", err)
				}
				if est != 11 {
					t.Errorf("EstimateCountQuery = %d, want 11", est)
				}
			})

			if env.hasVector {
				t.Run("PGVectorCustomOrderPagination", func(t *testing.T) {
					subCtx := t.Context()
					sub := pgHelper{t: t}
					compiledOrd, err := pgSchema.OrderRaw(
						ordering.MustParse("embedding"),
						postgres.OrderOptions{
							Custom: map[string]postgres.OrderFunc{
								"embedding": func(col *postgres.Column, dir ordering.Direction) (postgres.Clause, error) {
									sqlStr := col.SQL() + " <=> $1::vector"
									if dir == ordering.Desc {
										sqlStr += " DESC"
									}
									return postgres.Clause{SQL: sqlStr, Args: []any{"[1,0,0,0]"}}, nil
								},
							},
						},
					)
					if err != nil {
						t.Fatalf("OrderRaw(embedding): %v", err)
					}
					want := sub.fetchDirectOrderIDs(subCtx, pool, compiledOrd)
					// Custom order uses offset pagination via BuildPage(..., nil).
					got := sub.traverseOffsetPages(subCtx, pool, pgSchema, pager, compiledOrd, 4)
					if diff := cmp.Diff(want, got); diff != "" {
						t.Errorf("pgvector offset pagination diff (-want +got):\n%s", diff)
					}
					if got[0] != "p01" {
						t.Errorf("nearest vector item = %s, want p01", got[0])
					}
				})
			}
		})
	}
}

func (h pgHelper) seedOrderPaginateItems(ctx context.Context, pool *pgxpool.Pool, hasVector bool) {
	h.t.Helper()
	base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	type seed struct {
		id       string
		code     string
		priority int64
		rank     *int64
		created  time.Time
		vec      string
	}
	rows := []seed{
		{id: "p01", code: "A-01", priority: 3, rank: nil, created: base, vec: "[1,0,0,0]"},
		{id: "p02", code: "B-02", priority: 3, rank: nil, created: base, vec: "[0.98,0.1,0,0]"},
		{id: "p03", code: "C-03", priority: 3, rank: nil, created: base.Add(time.Minute), vec: "[0.95,0.2,0,0]"},
		{id: "p04", code: "D-04", priority: 2, rank: new(int64(10)), created: base.Add(time.Minute), vec: "[0.9,0.3,0,0]"},
		{id: "p05", code: "M-05", priority: 2, rank: new(int64(10)), created: base.Add(2 * time.Minute), vec: "[0.8,0.5,0,0]"},
		{id: "p06", code: "Z-06", priority: 2, rank: new(int64(20)), created: base.Add(2 * time.Minute), vec: "[0.7,0.7,0,0]"},
		{id: "p07", code: "a-07", priority: 2, rank: new(int64(20)), created: base.Add(3 * time.Minute), vec: "[0.5,0.8,0,0]"},
		{id: "p08", code: "b-08", priority: 1, rank: new(int64(30)), created: base.Add(3 * time.Minute), vec: "[0.3,0.9,0,0]"},
		{id: "p09", code: "c-09", priority: 1, rank: new(int64(40)), created: base.Add(4 * time.Minute), vec: "[0.2,0.95,0,0]"},
		{id: "p10", code: "m-10", priority: 1, rank: new(int64(50)), created: base.Add(4 * time.Minute), vec: "[0.1,0.98,0,0]"},
		{id: "p11", code: "z-11", priority: 0, rank: new(int64(60)), created: base.Add(5 * time.Minute), vec: "[0,1,0,0]"},
	}

	for _, r := range rows {
		if _, err := pool.Exec(
			ctx,
			`INSERT INTO items (id, org_id, sku, code, title, category, price, priority, rank, created_at)
			 VALUES ($1, 'org-1', $2, $3, $4, 'cat', 10.00, $5, $6, $7)`,
			r.id, "SKU-"+r.id, r.code, "Title "+r.id, r.priority, r.rank, r.created,
		); err != nil {
			h.t.Fatalf("seed order item %s: %v", r.id, err)
		}
		if hasVector {
			if _, err := pool.Exec(ctx, `UPDATE items SET embedding = $1::vector WHERE id = $2`, r.vec, r.id); err != nil {
				h.t.Fatalf("set embedding %s: %v", r.id, err)
			}
		}
	}
}

func (h pgHelper) fetchDirectOrderIDs(ctx context.Context, pool *pgxpool.Pool, ord *postgres.OrderClause) []string {
	h.t.Helper()
	clause := ord.Clause()
	return h.queryStringColumn(ctx, pool, `SELECT "id" FROM "items" `+clause.SQL, clause.Args...)
}

func (h pgHelper) traverseKeysetPages(
	ctx context.Context,
	pool *pgxpool.Pool,
	table *postgres.Table,
	pager *pagination.Pager,
	ord *postgres.OrderClause,
	pageSize int32,
	extract func(pageItem, string) (pagination.KeyValue, error),
) []string {
	h.t.Helper()
	var got []string
	token := ""
	for step := range 20 {
		res, err := pager.Parse(pagination.Request{PageSize: pageSize, PageToken: token})
		if err != nil {
			h.t.Fatalf("step %d pager.Parse: %v", step, err)
		}
		cp, err := table.Paginate(ord, res)
		if err != nil {
			h.t.Fatalf("step %d Paginate: %v", step, err)
		}
		page := h.execPageQuery(ctx, pool, pager, cp, extract)
		for _, it := range page.Items {
			got = append(got, it.id)
		}
		if page.NextPageToken == "" {
			return got
		}
		token = page.NextPageToken
	}
	h.t.Fatalf("keyset pagination exceeded safety iteration limit")
	return nil
}

func (h pgHelper) traverseOffsetPages(
	ctx context.Context,
	pool *pgxpool.Pool,
	table *postgres.Table,
	pager *pagination.Pager,
	ord *postgres.OrderClause,
	pageSize int32,
) []string {
	h.t.Helper()
	var got []string
	token := ""
	for step := range 20 {
		res, err := pager.Parse(pagination.Request{PageSize: pageSize, PageToken: token})
		if err != nil {
			h.t.Fatalf("step %d pager.Parse: %v", step, err)
		}
		cp, err := table.Paginate(ord, res, postgres.PaginateOptions{AllowSkip: true})
		if err != nil {
			h.t.Fatalf("step %d Paginate: %v", step, err)
		}
		page := h.execPageQuery(ctx, pool, pager, cp, nil)
		for _, it := range page.Items {
			got = append(got, it.id)
		}
		if page.NextPageToken == "" {
			return got
		}
		token = page.NextPageToken
	}
	h.t.Fatalf("offset pagination exceeded safety iteration limit")
	return nil
}

func (h pgHelper) execPageQuery(
	ctx context.Context,
	pool *pgxpool.Pool,
	pager *pagination.Pager,
	cp *postgres.PageQuery,
	extract func(pageItem, string) (pagination.KeyValue, error),
) pagination.Page[pageItem] {
	h.t.Helper()
	var sqlStr string
	var args []any
	tail := cp.Tail()
	if cp.HasSeek() {
		seek := cp.Seek()
		sqlStr = `SELECT "id", "code", "priority", "rank", "created_at" FROM "items" WHERE ` + seek.SQL + " " + tail.SQL
		args = append(append([]any(nil), seek.Args...), tail.Args...)
	} else {
		sqlStr = `SELECT "id", "code", "priority", "rank", "created_at" FROM "items" ` + tail.SQL
		args = tail.Args
	}

	rows, err := pool.Query(ctx, sqlStr, args...)
	if err != nil {
		h.t.Fatalf("Query(%s) err = %v", sqlStr, err)
	}
	defer rows.Close()

	var items []pageItem
	for rows.Next() {
		var it pageItem
		if err := rows.Scan(&it.id, &it.code, &it.priority, &it.rank, &it.createdAt); err != nil {
			h.t.Fatalf("Scan pageItem: %v", err)
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		h.t.Fatalf("rows.Err: %v", err)
	}

	page, err := postgres.BuildPage(pager, cp, items, extract)
	if err != nil {
		h.t.Fatalf("BuildPage: %v", err)
	}
	return page
}

func itemIDs(items []pageItem) []string {
	ids := make([]string, len(items))
	for i, it := range items {
		ids[i] = it.id
	}
	return ids
}

// -----------------------------------------------------------------------------
// Suite 5: Mask integration
// -----------------------------------------------------------------------------

func TestMaskIntegration(t *testing.T) {
	for _, env := range pgEnvs {
		t.Run(env.name, func(t *testing.T) {
			ctx := t.Context()
			h := pgHelper{t: t}
			pool := h.newIsolatedTestDB(ctx, env)
			h.seedDefaultParentOrg(ctx, pool)

			pgSchema := buildItemsPGSchema(false)
			fs := buildMaskFieldsSchema()

			t.Run("CompileSelectAndSelectAll", func(t *testing.T) {
				if _, err := pool.Exec(
					ctx,
					`INSERT INTO items (id, org_id, sku, code, title, category, price, secret_token, immutable_tag, etag)
				 VALUES ('m1', 'org-1', 'SKU-M1', 'C-M1', 'Mask Book', 'books', 12.50, 'top-secret', 'imm-1', '"v1"')`,
				); err != nil {
					t.Fatalf("seed m1: %v", err)
				}

				selAll, err := pgSchema.SelectAll()
				if err != nil {
					t.Fatalf("SelectAll: %v", err)
				}
				if selAll.HasColumn("secret_token") {
					t.Fatalf("SelectAll included INPUT_ONLY secret_token")
				}

				readPlan, err := fs.ResolveRead(fields.MustParse("title,author.name"))
				if err != nil {
					t.Fatalf("ResolveRead: %v", err)
				}
				sel, err := pgSchema.SelectColumns(readPlan, postgres.SelectOptions{
					AlwaysSelectPK:   true,
					AlwaysSelectETag: true,
				})
				if err != nil {
					t.Fatalf("SelectColumns: %v", err)
				}
				var gotID, gotTitle, gotETag string
				var gotAuthor *string
				if err := pool.QueryRow(ctx, `SELECT `+sel.Clause.SQL+` FROM "items" WHERE "id" = $1`, "m1").
					Scan(&gotID, &gotTitle, &gotAuthor, &gotETag); err != nil {
					t.Fatalf("exec SelectColumns: %v", err)
				}
				if gotID != "m1" || gotTitle != "Mask Book" || gotETag != `"v1"` {
					t.Errorf("selected = (%q, %q, %q), want (m1, Mask Book, \"v1\")", gotID, gotTitle, gotETag)
				}
			})

			t.Run("CompileUpdateJSONBAndETagAndNoOp", func(t *testing.T) {
				jsonCases := []struct {
					name       string
					id         string
					initLabels any
					wantLabels map[string]any
				}{
					{
						name:       "from_null",
						id:         "j-null",
						initLabels: nil,
						wantLabels: map[string]any{
							"env": "prod",
							"nested": map[string]any{
								"region": "eu-west",
								"deep":   map[string]any{"leaf": "ok"},
							},
						},
					},
					{
						name:       "from_empty_object",
						id:         "j-empty",
						initLabels: []byte(`{}`),
						wantLabels: map[string]any{
							"env": "prod",
							"nested": map[string]any{
								"region": "eu-west",
								"deep":   map[string]any{"leaf": "ok"},
							},
						},
					},
					{
						name:       "from_non_object_scalar",
						id:         "j-scalar",
						initLabels: []byte(`"not-an-object"`),
						wantLabels: map[string]any{
							"env": "prod",
							"nested": map[string]any{
								"region": "eu-west",
								"deep":   map[string]any{"leaf": "ok"},
							},
						},
					},
					{
						name:       "preserves_existing_siblings",
						id:         "j-sibling",
						initLabels: []byte(`{"keep":"yes","nested":{"stay":"here","deep":{"prev":1}}}`),
						wantLabels: map[string]any{
							"keep": "yes",
							"env":  "prod",
							"nested": map[string]any{
								"stay":   "here",
								"region": "eu-west",
								"deep":   map[string]any{"prev": float64(1), "leaf": "ok"},
							},
						},
					},
				}

				updPlan, err := fs.ResolveUpdate(fields.MustParse("labels.env,labels.nested.region,labels.nested.deep.leaf,author"))
				if err != nil {
					t.Fatalf("ResolveUpdate(jsonb+author): %v", err)
				}
				vals := postgres.Values{
					"labels.env":              "prod",
					"labels.nested.region":    "eu-west",
					"labels.nested.deep.leaf": "ok",
					"author.name":             "Ursula",
				}

				v1 := etag.MustNewStrong("v1")
				v2 := etag.MustNewStrong("v2")
				v3 := etag.MustNewStrong("v3")
				weakV2 := etag.MustNewWeak("v2")

				for _, tc := range jsonCases {
					t.Run(tc.name, func(t *testing.T) {
						if _, err := pool.Exec(
							ctx,
							`INSERT INTO items (id, org_id, sku, code, title, category, price, labels, etag)
						 VALUES ($1, 'org-1', $2, $3, 'T', 'cat', 5.00, $4, $5)`,
							tc.id, "SKU-"+tc.id, "C-"+tc.id, tc.initLabels, v1.String(),
						); err != nil {
							t.Fatalf("seed %s: %v", tc.id, err)
						}

						res, err := pgSchema.UpdateSet(updPlan, vals, postgres.UpdateOptions{
							Offset:       2,
							ExpectedETag: v1,
							NewETag:      v2,
						})
						if err != nil {
							t.Fatalf("UpdateSet: %v", err)
						}
						sqlStr := `UPDATE "items" SET ` + res.Set.SQL + ` WHERE "id" = $1 AND ` + res.ETagGuard.SQL
						args := append([]any{tc.id}, res.Args()...)
						tag, err := pool.Exec(ctx, sqlStr, args...)
						if err != nil {
							t.Fatalf("exec update(%s): %v", tc.id, err)
						}
						if tag.RowsAffected() != 1 {
							t.Fatalf("RowsAffected = %d, want 1", tag.RowsAffected())
						}

						var rawLabels []byte
						var gotAuthor, gotETag string
						if err := pool.QueryRow(ctx, `SELECT labels, author_name, etag FROM items WHERE id = $1`, tc.id).
							Scan(&rawLabels, &gotAuthor, &gotETag); err != nil {
							t.Fatalf("scan updated %s: %v", tc.id, err)
						}
						var gotLabels map[string]any
						if err := json.Unmarshal(rawLabels, &gotLabels); err != nil {
							t.Fatalf("unmarshal labels %q: %v", string(rawLabels), err)
						}
						if diff := cmp.Diff(tc.wantLabels, gotLabels); diff != "" {
							t.Errorf("labels diff (-want +got):\n%s", diff)
						}
						if gotAuthor != "Ursula" || gotETag != v2.String() {
							t.Errorf("got (author=%q, etag=%q), want (Ursula, %q)", gotAuthor, gotETag, v2.String())
						}
					})
				}

				// Verify stale strong ETag rejects, weak ETag under strong comparison rejects, and weak comparison succeeds.
				simplePlan, err := fs.ResolveUpdate(fields.MustParse("title"))
				if err != nil {
					t.Fatalf("ResolveUpdate(title): %v", err)
				}
				execETagUpdate := func(expected etag.ETag, weak bool) int64 {
					t.Helper()
					res, err := pgSchema.UpdateSet(simplePlan, postgres.Values{"title": "Rotated"}, postgres.UpdateOptions{
						Offset:             2,
						ExpectedETag:       expected,
						NewETag:            v3,
						WeakETagComparison: weak,
					})
					if err != nil {
						t.Fatalf("UpdateSet(etag): %v", err)
					}
					sqlStr := `UPDATE "items" SET ` + res.Set.SQL + ` WHERE "id" = $1 AND ` + res.ETagGuard.SQL
					args := append([]any{"j-null"}, res.Args()...)
					tag, err := pool.Exec(ctx, sqlStr, args...)
					if err != nil {
						t.Fatalf("exec etag update: %v", err)
					}
					return tag.RowsAffected()
				}
				if n := execETagUpdate(v1, false); n != 0 {
					t.Errorf("stale strong ETag updated %d rows, want 0", n)
				}
				if n := execETagUpdate(weakV2, false); n != 0 {
					t.Errorf("weak ETag under strong comparison updated %d rows, want 0", n)
				}
				if n := execETagUpdate(weakV2, true); n != 1 {
					t.Errorf("weak ETag under weak comparison updated %d rows, want 1", n)
				}

				// Verify no-op update when only immutable/output-only fields are masked.
				noOpPlan, err := fs.ResolveUpdate(fields.MustParse("immutable_tag,created_at"))
				if err != nil {
					t.Fatalf("ResolveUpdate(noop): %v", err)
				}
				noOpRes, err := pgSchema.UpdateSet(noOpPlan, postgres.Values{}, postgres.UpdateOptions{
					ExpectedETag: v3,
					NewETag:      v1,
				})
				if err != nil {
					t.Fatalf("UpdateSet(noop): %v", err)
				}
				if !noOpRes.IsNoOp() || !noOpRes.HasETagGuard() {
					t.Errorf("noOpRes = (IsNoOp=%v, HasETagGuard=%v), want (true, true)", noOpRes.IsNoOp(), noOpRes.HasETagGuard())
				}
			})

			t.Run("CompileUpsertPreservesImmutable", func(t *testing.T) {
				createPlan, err := fs.ResolveCreate()
				if err != nil {
					t.Fatalf("ResolveCreate: %v", err)
				}
				updatePlan, err := fs.ResolveUpdate(fields.Wildcard())
				if err != nil {
					t.Fatalf("ResolveUpdate(*): %v", err)
				}
				retPlan, err := fs.ResolveRead(fields.MustParse("id,title,immutable_tag,etag"))
				if err != nil {
					t.Fatalf("ResolveRead(returning): %v", err)
				}

				v1 := etag.MustNewStrong("u1")
				v2 := etag.MustNewStrong("u2")
				baseVals := postgres.Values{
					"org_id":        "org-1",
					"sku":           "SKU-UPSERT-1",
					"code":          "C-UPSERT-1",
					"title":         "Initial Title",
					"description":   "desc",
					"category":      "books",
					"price":         "25.00",
					"priority":      1,
					"rank":          nil,
					"active":        true,
					"big_counter":   "10",
					"duration":      time.Minute,
					"author.name":   "Frank",
					"tags":          []string{"v1"},
					"labels":        []byte(`{"k":"v"}`),
					"attrs":         []byte(`{}`),
					"secret_token":  "s1",
					"immutable_tag": "original-immutable",
				}

				insRes, err := pgSchema.Upsert(createPlan, updatePlan, baseVals, postgres.UpsertOptions{
					InsertSet: map[string]any{"id": "upsert-1"},
					NewETag:   v1,
					Returning: retPlan,
				})
				if err != nil {
					t.Fatalf("Upsert(insert): %v", err)
				}
				var gotID, gotTitle, gotImm, gotETag string
				if err := pool.QueryRow(ctx, insRes.Clause.SQL, insRes.Clause.Args...).Scan(&gotID, &gotTitle, &gotImm, &gotETag); err != nil {
					t.Fatalf("exec upsert insert: %v", err)
				}
				if gotID != "upsert-1" || gotTitle != "Initial Title" || gotImm != "original-immutable" || gotETag != v1.String() {
					t.Fatalf("insert returned (%q, %q, %q, %q)", gotID, gotTitle, gotImm, gotETag)
				}

				updVals := maps.Clone(baseVals)
				updVals["title"] = "Updated Title"
				updVals["immutable_tag"] = "mutated-immutable"
				updRes, err := pgSchema.Upsert(createPlan, updatePlan, updVals, postgres.UpsertOptions{
					InsertSet:    map[string]any{"id": "upsert-1"},
					ExpectedETag: v1,
					NewETag:      v2,
					Returning:    retPlan,
				})
				if err != nil {
					t.Fatalf("Upsert(conflict update): %v", err)
				}
				if err := pool.QueryRow(ctx, updRes.Clause.SQL, updRes.Clause.Args...).Scan(&gotID, &gotTitle, &gotImm, &gotETag); err != nil {
					t.Fatalf("exec upsert conflict update: %v", err)
				}
				if gotTitle != "Updated Title" || gotImm != "original-immutable" || gotETag != v2.String() {
					t.Errorf("conflict update returned (title=%q, immutable_tag=%q, etag=%q), want (Updated Title, original-immutable, %q)", gotTitle, gotImm, gotETag, v2.String())
				}

				// Stale ETag on conflict update should affect zero rows.
				staleRes, err := pgSchema.Upsert(createPlan, updatePlan, updVals, postgres.UpsertOptions{
					InsertSet:    map[string]any{"id": "upsert-1"},
					ExpectedETag: v1,
					NewETag:      v2,
					Returning:    retPlan,
				})
				if err != nil {
					t.Fatalf("Upsert(stale): %v", err)
				}
				if err := pool.QueryRow(ctx, staleRes.Clause.SQL, staleRes.Clause.Args...).Scan(&gotID, &gotTitle, &gotImm, &gotETag); !errors.Is(err, pgx.ErrNoRows) {
					t.Errorf("stale upsert err = %v, want pgx.ErrNoRows", err)
				}
			})
		})
	}
}

func buildMaskFieldsSchema() *fields.Schema {
	return fields.MustNewSchema([]fields.FieldSpec{
		{Name: "id", Kind: fields.KindScalar, Behaviors: fields.BehaviorIdentifier},
		{Name: "org_id", Kind: fields.KindScalar, Behaviors: fields.BehaviorImmutable},
		{Name: "sku", Kind: fields.KindScalar},
		{Name: "code", Kind: fields.KindScalar},
		{Name: "title", Kind: fields.KindScalar},
		{Name: "description", Kind: fields.KindScalar},
		{Name: "category", Kind: fields.KindScalar},
		{Name: "price", Kind: fields.KindScalar},
		{Name: "priority", Kind: fields.KindScalar},
		{Name: "rank", Kind: fields.KindScalar},
		{Name: "active", Kind: fields.KindScalar},
		{Name: "big_counter", Kind: fields.KindScalar},
		{Name: "duration", Kind: fields.KindScalar},
		{
			Name: "author",
			Kind: fields.KindMessage,
			Fields: []fields.FieldSpec{
				{Name: "name", Kind: fields.KindScalar},
			},
		},
		{Name: "tags", Kind: fields.KindRepeated},
		{
			Name: "labels",
			Kind: fields.KindMessage,
			Fields: []fields.FieldSpec{
				{Name: "env", Kind: fields.KindScalar},
				{
					Name: "nested",
					Kind: fields.KindMessage,
					Fields: []fields.FieldSpec{
						{Name: "region", Kind: fields.KindScalar},
						{
							Name: "deep",
							Kind: fields.KindMessage,
							Fields: []fields.FieldSpec{
								{Name: "leaf", Kind: fields.KindScalar},
							},
						},
					},
				},
			},
		},
		{Name: "attrs", Kind: fields.KindMap},
		{Name: "secret_token", Kind: fields.KindScalar, Behaviors: fields.BehaviorInputOnly},
		{Name: "immutable_tag", Kind: fields.KindScalar, Behaviors: fields.BehaviorImmutable},
		{Name: "etag", Kind: fields.KindScalar},
		{Name: "created_at", Kind: fields.KindScalar, Behaviors: fields.BehaviorOutputOnly},
		{Name: "updated_at", Kind: fields.KindScalar, Behaviors: fields.BehaviorOutputOnly},
	})
}

// -----------------------------------------------------------------------------
// Suite 6: Lifecycle integration
// -----------------------------------------------------------------------------

func TestLifecycleIntegration(t *testing.T) {
	for _, env := range pgEnvs {
		t.Run(env.name, func(t *testing.T) {
			ctx := t.Context()
			h := pgHelper{t: t}
			pool := h.newIsolatedTestDB(ctx, env)
			h.seedDefaultParentOrg(ctx, pool)

			pgSchema := buildItemsPGSchema(false)
			base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

			t.Run("SoftDeleteVisibilityUndeleteExpunge", func(t *testing.T) {
				sub := pgHelper{t: t}
				v1 := etag.MustNewStrong("s1")
				v2 := etag.MustNewStrong("s2")
				v3 := etag.MustNewStrong("s3")
				for _, id := range []string{"lc-1", "lc-2"} {
					if _, err := pool.Exec(
						ctx,
						`INSERT INTO items (id, org_id, sku, code, title, category, price, etag)
					 VALUES ($1, 'org-1', $2, $3, 'T', 'lc', 10.00, $4)`,
						id, "SKU-"+id, "C-"+id, v1.String(),
					); err != nil {
						t.Fatalf("seed %s: %v", id, err)
					}
				}

				sdState := corelifecycle.SoftDeleteState{
					DeleteTime: base,
					PurgeTime:  base.Add(24 * time.Hour),
				}
				sdFrag, err := pgSchema.SoftDelete(
					[]any{"lc-1"}, sdState,
					postgres.SoftDeleteOptions{
						ETag:      v1,
						NewETag:   v2,
						Returning: []string{"id", "etag"},
					},
				)
				if err != nil {
					t.Fatalf("SoftDelete: %v", err)
				}
				var retID, retETag string
				if err := pool.QueryRow(ctx, sdFrag.SQL, sdFrag.Args...).Scan(&retID, &retETag); err != nil {
					t.Fatalf("exec SoftDelete: %v", err)
				}
				if retID != "lc-1" || retETag != v2.String() {
					t.Fatalf("SoftDelete returned (%q, %q)", retID, retETag)
				}

				// Second SoftDelete on already soft-deleted row is a no-op.
				sdAgain, err := pgSchema.SoftDelete([]any{"lc-1"}, sdState)
				if err != nil {
					t.Fatalf("SoftDelete(again): %v", err)
				}
				if tag, err := pool.Exec(ctx, sdAgain.SQL, sdAgain.Args...); err != nil || tag.RowsAffected() != 0 {
					t.Errorf("second SoftDelete = (%d, %v), want (0, nil)", tag.RowsAffected(), err)
				}

				activeSQL, err := pgSchema.NotDeletedSQL()
				if err != nil {
					t.Fatalf("NotDeletedSQL: %v", err)
				}
				if got := sub.queryStringColumn(ctx, pool, `SELECT id FROM items WHERE category = 'lc' AND `+activeSQL+` ORDER BY id`); !slices.Equal(got, []string{"lc-2"}) {
					t.Errorf("NotDeletedSQL = %v, want [lc-2]", got)
				}

				visActive, err := pgSchema.VisibilitySQL(corelifecycle.VisibilityActiveOnly)
				if err != nil {
					t.Fatalf("VisibilitySQL(active): %v", err)
				}
				if got := sub.queryStringColumn(ctx, pool, `SELECT id FROM items WHERE category = 'lc' AND `+visActive+` ORDER BY id`); !slices.Equal(got, []string{"lc-2"}) {
					t.Errorf("VisibilityActiveOnly = %v, want [lc-2]", got)
				}

				visAll, err := pgSchema.VisibilitySQL(corelifecycle.VisibilityIncludeDeleted)
				if err != nil || visAll != "" {
					t.Fatalf("VisibilityIncludeDeleted = (%q, %v), want empty nil", visAll, err)
				}

				// Undelete past purge time fails to match.
				pastUndelete, err := pgSchema.Undelete([]any{"lc-1"}, postgres.UndeleteOptions{
					NotPastPurgeTime: base.Add(24 * time.Hour),
				})
				if err != nil {
					t.Fatalf("Undelete(past): %v", err)
				}
				if tag, err := pool.Exec(ctx, pastUndelete.SQL, pastUndelete.Args...); err != nil || tag.RowsAffected() != 0 {
					t.Errorf("Undelete past purge time = (%d, %v), want (0, nil)", tag.RowsAffected(), err)
				}

				// Undelete before purge time restores the row.
				okUndelete, err := pgSchema.Undelete(
					[]any{"lc-1"},
					postgres.UndeleteOptions{
						NotPastPurgeTime: base.Add(12 * time.Hour),
						ETag:             v2,
						NewETag:          v3,
					},
				)
				if err != nil {
					t.Fatalf("Undelete(ok): %v", err)
				}
				if tag, err := pool.Exec(ctx, okUndelete.SQL, okUndelete.Args...); err != nil || tag.RowsAffected() != 1 {
					t.Fatalf("Undelete(ok) = (%d, %v), want (1, nil)", tag.RowsAffected(), err)
				}

				// Expunge requiring soft-deleted must reject live lc-1, then succeed after soft-delete.
				expLive, err := pgSchema.Expunge([]any{"lc-1"}, postgres.ExpungeOptions{RequireSoftDeleted: true})
				if err != nil {
					t.Fatalf("Expunge(live): %v", err)
				}
				if tag, err := pool.Exec(ctx, expLive.SQL, expLive.Args...); err != nil || tag.RowsAffected() != 0 {
					t.Errorf("Expunge(live, require soft-deleted) = (%d, %v), want (0, nil)", tag.RowsAffected(), err)
				}

				sdRe, err := pgSchema.SoftDelete([]any{"lc-1"}, sdState)
				if err != nil {
					t.Fatalf("re-SoftDelete: %v", err)
				}
				if _, err := pool.Exec(ctx, sdRe.SQL, sdRe.Args...); err != nil {
					t.Fatalf("exec re-SoftDelete: %v", err)
				}
				expDel, err := pgSchema.Expunge([]any{"lc-1"}, postgres.ExpungeOptions{
					RequireSoftDeleted: true,
					Returning:          []string{"id"},
				})
				if err != nil {
					t.Fatalf("Expunge(deleted): %v", err)
				}
				if got := sub.queryStringColumn(ctx, pool, expDel.SQL, expDel.Args...); !slices.Equal(got, []string{"lc-1"}) {
					t.Errorf("Expunge(deleted) = %v, want [lc-1]", got)
				}
			})

			t.Run("BatchedExpungeDueWithSkipLocked", func(t *testing.T) {
				sub := pgHelper{t: t}
				cutoff := base.Add(2 * time.Hour)
				dueIDs := []string{"ed-1", "ed-2", "ed-3", "ed-4", "ed-5"}
				for _, id := range dueIDs {
					if _, err := pool.Exec(
						ctx,
						`INSERT INTO items (id, org_id, sku, code, title, category, price, delete_time, purge_time)
					 VALUES ($1, 'org-1', $2, $3, 'Due', 'expunge_due', 1.00, $4, $5)`,
						id, "SKU-"+id, "C-"+id, base, base.Add(time.Hour),
					); err != nil {
						t.Fatalf("seed %s: %v", id, err)
					}
				}
				if _, err := pool.Exec(
					ctx,
					`INSERT INTO items (id, org_id, sku, code, title, category, price, delete_time, purge_time)
				 VALUES ('ed-future', 'org-1', 'SKU-ed-future', 'C-ed-future', 'Future', 'expunge_due', 1.00, $1, $2)`,
					base, cutoff.Add(time.Hour),
				); err != nil {
					t.Fatalf("seed ed-future: %v", err)
				}

				// Hold FOR UPDATE row lock on ed-1 in a separate transaction.
				lockTx, err := pool.Begin(ctx)
				if err != nil {
					t.Fatalf("Begin lockTx: %v", err)
				}
				defer func() { _ = lockTx.Rollback(context.WithoutCancel(ctx)) }()

				var lockedID string
				if err := lockTx.QueryRow(ctx, `SELECT id FROM items WHERE id = 'ed-1' FOR UPDATE`).Scan(&lockedID); err != nil {
					t.Fatalf("lock ed-1: %v", err)
				}

				batchFrag, err := pgSchema.ExpungeDue(
					cutoff,
					postgres.ExpungeDueOptions{
						BatchSize:  2,
						SkipLocked: true,
						Where:      []postgres.Clause{{SQL: `"category" = $1`, Args: []any{"expunge_due"}}},
						Returning:  []string{"id"},
					},
				)
				if err != nil {
					t.Fatalf("ExpungeDue: %v", err)
				}

				b1 := sub.queryStringColumn(ctx, pool, batchFrag.SQL, batchFrag.Args...)
				b2 := sub.queryStringColumn(ctx, pool, batchFrag.SQL, batchFrag.Args...)
				b3 := sub.queryStringColumn(ctx, pool, batchFrag.SQL, batchFrag.Args...)
				if len(b1) != 2 || len(b2) != 2 || len(b3) != 0 {
					t.Fatalf("SKIP LOCKED batch counts = (%d, %d, %d), want (2, 2, 0)", len(b1), len(b2), len(b3))
				}
				removed := slices.Concat(b1, b2)
				if slices.Contains(removed, "ed-1") {
					t.Errorf("SKIP LOCKED deleted locked row ed-1: %v", removed)
				}

				if err := lockTx.Rollback(ctx); err != nil {
					t.Fatalf("rollback lockTx: %v", err)
				}
				b4 := sub.queryStringColumn(ctx, pool, batchFrag.SQL, batchFrag.Args...)
				if !slices.Equal(b4, []string{"ed-1"}) {
					t.Errorf("post-unlock ExpungeDue = %v, want [ed-1]", b4)
				}
				remaining := sub.queryStringColumn(ctx, pool, `SELECT id FROM items WHERE category = 'expunge_due' ORDER BY id`)
				if !slices.Equal(remaining, []string{"ed-future"}) {
					t.Errorf("remaining = %v, want [ed-future]", remaining)
				}
			})

			t.Run("ExpirationAndDeleteExpired", func(t *testing.T) {
				sub := pgHelper{t: t}
				cutoff := base.Add(30 * time.Minute)
				seedExp := func(id string, exp *time.Time) {
					t.Helper()
					if _, err := pool.Exec(
						ctx,
						`INSERT INTO items (id, org_id, sku, code, title, category, price, expire_time)
					 VALUES ($1, 'org-1', $2, $3, 'Exp', 'ttl', 1.00, $4)`,
						id, "SKU-"+id, "C-"+id, exp,
					); err != nil {
						t.Fatalf("seed %s: %v", id, err)
					}
				}
				seedExp("ttl-past", new(base.Add(10*time.Minute)))
				seedExp("ttl-exact", new(cutoff))
				seedExp("ttl-future", new(cutoff.Add(time.Hour)))
				seedExp("ttl-none", nil)

				notExpFrag, err := pgSchema.NotExpiredWhere(cutoff)
				if err != nil {
					t.Fatalf("NotExpiredWhere: %v", err)
				}
				gotAlive := sub.queryStringColumn(ctx, pool, `SELECT id FROM items WHERE category = 'ttl' AND `+notExpFrag.SQL+` ORDER BY id`, notExpFrag.Args...)
				if !slices.Equal(gotAlive, []string{"ttl-future", "ttl-none"}) {
					t.Errorf("NotExpiredWhere = %v, want [ttl-future ttl-none]", gotAlive)
				}

				delExpFrag, err := pgSchema.DeleteExpired(
					cutoff,
					postgres.DeleteExpiredOptions{
						BatchSize: 10,
						Where:     []postgres.Clause{{SQL: `"category" = $1`, Args: []any{"ttl"}}},
						Returning: []string{"id"},
					},
				)
				if err != nil {
					t.Fatalf("DeleteExpired: %v", err)
				}
				gotDel := sub.queryStringColumn(ctx, pool, delExpFrag.SQL, delExpFrag.Args...)
				slices.Sort(gotDel)
				if !slices.Equal(gotDel, []string{"ttl-exact", "ttl-past"}) {
					t.Errorf("DeleteExpired = %v, want [ttl-exact ttl-past]", gotDel)
				}
			})

			t.Run("PurgePreviewAndPurgeDelete", func(t *testing.T) {
				sub := pgHelper{t: t}
				for i := range 5 {
					id := fmt.Sprintf("prg-%d", i)
					if _, err := pool.Exec(
						ctx,
						`INSERT INTO items (id, org_id, sku, code, title, category, price)
					 VALUES ($1, 'org-1', $2, $3, 'Purge', 'purge_cat', 1.00)`,
						id, "SKU-"+id, "C-"+id,
					); err != nil {
						t.Fatalf("seed %s: %v", id, err)
					}
				}

				filterFrag := postgres.Clause{SQL: `"category" = $1`, Args: []any{"purge_cat"}}
				preview, err := pgSchema.PurgePreview(filterFrag, postgres.PurgePreviewOptions{MaxSampleSize: 2})
				if err != nil {
					t.Fatalf("PurgePreview: %v", err)
				}
				var count int64
				if err := pool.QueryRow(ctx, preview.Count.SQL, preview.Count.Args...).Scan(&count); err != nil {
					t.Fatalf("exec PurgePreview.Count: %v", err)
				}
				if count != 5 {
					t.Fatalf("PurgePreview.Count = %d, want 5", count)
				}
				sample := sub.queryStringColumn(ctx, pool, preview.Sample.SQL, preview.Sample.Args...)
				if !slices.Equal(sample, []string{"prg-0", "prg-1"}) {
					t.Errorf("PurgePreview.Sample = %v, want [prg-0 prg-1]", sample)
				}

				delFrag, err := pgSchema.PurgeDelete(filterFrag, postgres.PurgeDeleteOptions{
					BatchSize: 2,
					Returning: []string{"id"},
				})
				if err != nil {
					t.Fatalf("PurgeDelete: %v", err)
				}
				totalDeleted := 0
				for range 5 {
					batchIDs := sub.queryStringColumn(ctx, pool, delFrag.SQL, delFrag.Args...)
					totalDeleted += len(batchIDs)
					if len(batchIDs) == 0 {
						break
					}
				}
				if totalDeleted != 5 {
					t.Errorf("PurgeDelete total deleted = %d, want 5", totalDeleted)
				}
			})

			t.Run("RevisionCompilerFullLifecycle", func(t *testing.T) {
				pgHelper{t: t}.testRevisionCompilerLifecycle(t.Context(), pool, base)
			})
		})
	}
}

func (h pgHelper) testRevisionCompilerLifecycle(ctx context.Context, pool *pgxpool.Pool, base time.Time) {
	h.t.Helper()
	revSchema, aliasSchema := buildRevisionsPGSchemas()
	rc := revSchema.MustRevisions(postgres.RevisionsConfig{
		ParentFields: []string{"parent_id"},
		AliasTable:   aliasSchema,
	})

	commit := func(parent, revID, snap, author string, ts time.Time) {
		h.t.Helper()
		frag, err := rc.Commit([]any{parent}, revID, []byte(snap), ts, postgres.RevisionCommitOptions{
			Set: map[string]any{"author": author},
		})
		if err != nil {
			h.t.Fatalf("Commit(%s): %v", revID, err)
		}
		if _, err := pool.Exec(ctx, frag.SQL, frag.Args...); err != nil {
			h.t.Fatalf("exec Commit(%s): %v", revID, err)
		}
	}
	commit("doc-1", "rev-1", `{"v":1}`, "alice", base)
	commit("doc-1", "rev-2", `{"v":2}`, "bob", base.Add(time.Minute))
	commit("doc-1", "rev-3", `{"v":3}`, "carol", base.Add(2*time.Minute))
	commit("doc-2", "rev-a", `{"v":99}`, "dave", base.Add(3*time.Minute))

	getRev := func(parent, lookup string) (string, string) {
		h.t.Helper()
		frag, err := rc.Get([]any{parent}, lookup, postgres.RevisionGetOptions{
			Columns: []string{"revision_id", "snapshot"},
		})
		if err != nil {
			h.t.Fatalf("Get(%s): %v", lookup, err)
		}
		var revID string
		var snap []byte
		if err := pool.QueryRow(ctx, frag.SQL, frag.Args...).Scan(&revID, &snap); err != nil {
			h.t.Fatalf("exec Get(%s): %v", lookup, err)
		}
		return revID, string(snap)
	}

	if id, snap := getRev("doc-1", "rev-1"); id != "rev-1" || !strings.Contains(snap, "1") {
		h.t.Errorf("Get(rev-1) = (%q, %q)", id, snap)
	}
	if id, snap := getRev("doc-2", "rev-a"); id != "rev-a" || !strings.Contains(snap, "99") {
		h.t.Errorf("Get(doc-2/rev-a) = (%q, %q)", id, snap)
	}
	if id, _ := getRev("doc-1", "latest"); id != "rev-3" {
		h.t.Errorf("Get(latest) = %q, want rev-3", id)
	}

	// Set aliases: prod -> rev-2, canary -> latest (rev-3).
	for _, pair := range [][2]string{{"rev-2", "prod"}, {"latest", "canary"}} {
		frag, err := rc.Alias([]any{"doc-1"}, pair[0], pair[1])
		if err != nil {
			h.t.Fatalf("Alias(%s->%s): %v", pair[1], pair[0], err)
		}
		if _, err := pool.Exec(ctx, frag.SQL, frag.Args...); err != nil {
			h.t.Fatalf("exec Alias(%s): %v", pair[1], err)
		}
	}
	if id, _ := getRev("doc-1", "prod"); id != "rev-2" {
		h.t.Errorf("Get(prod) = %q, want rev-2", id)
	}
	if id, _ := getRev("doc-1", "canary"); id != "rev-3" {
		h.t.Errorf("Get(canary) = %q, want rev-3", id)
	}

	// Re-point alias prod -> rev-3 via ON CONFLICT DO UPDATE.
	repointFrag, err := rc.Alias([]any{"doc-1"}, "rev-3", "prod")
	if err != nil {
		h.t.Fatalf("Alias(repoint): %v", err)
	}
	if _, err := pool.Exec(ctx, repointFrag.SQL, repointFrag.Args...); err != nil {
		h.t.Fatalf("exec Alias(repoint): %v", err)
	}
	if id, _ := getRev("doc-1", "prod"); id != "rev-3" {
		h.t.Errorf("Get(prod after repoint) = %q, want rev-3", id)
	}

	// Rollback from rev-1 into rev-4 and from alias canary into rev-5.
	rb1, err := rc.Rollback([]any{"doc-1"}, "rev-1", "rev-4", base.Add(4*time.Minute), postgres.RevisionCommitOptions{
		Set: map[string]any{"author": "ops"},
	})
	if err != nil {
		h.t.Fatalf("Rollback(rev-1): %v", err)
	}
	if _, err := pool.Exec(ctx, rb1.SQL, rb1.Args...); err != nil {
		h.t.Fatalf("exec Rollback(rev-1): %v", err)
	}
	if id, snap := getRev("doc-1", "rev-4"); id != "rev-4" || !strings.Contains(snap, "1") {
		h.t.Errorf("Rollback rev-4 = (%q, %q), want v=1", id, snap)
	}

	rb2, err := rc.Rollback([]any{"doc-1"}, "canary", "rev-5", base.Add(5*time.Minute), postgres.RevisionCommitOptions{
		Set: map[string]any{"author": "ops"},
	})
	if err != nil {
		h.t.Fatalf("Rollback(canary): %v", err)
	}
	if _, err := pool.Exec(ctx, rb2.SQL, rb2.Args...); err != nil {
		h.t.Fatalf("exec Rollback(canary): %v", err)
	}
	if id, snap := getRev("doc-1", "latest"); id != "rev-5" || !strings.Contains(snap, "3") {
		h.t.Errorf("Rollback rev-5 = (%q, %q), want v=3", id, snap)
	}

	// List scoped and cross-parent.
	listFrag, err := rc.List([]any{"doc-1"}, postgres.RevisionListOptions{
		Columns: []string{"revision_id"},
		Limit:   3,
	})
	if err != nil {
		h.t.Fatalf("List: %v", err)
	}
	if got := h.queryStringColumn(ctx, pool, listFrag.SQL, listFrag.Args...); !slices.Equal(got, []string{"rev-5", "rev-4", "rev-3"}) {
		h.t.Errorf("List(doc-1, limit=3) = %v, want [rev-5 rev-4 rev-3]", got)
	}

	crossFrag, err := rc.List(nil, postgres.RevisionListOptions{
		CrossParent: true,
		Columns:     []string{"revision_id"},
	})
	if err != nil {
		h.t.Fatalf("List(crossParent): %v", err)
	}
	if got := h.queryStringColumn(ctx, pool, crossFrag.SQL, crossFrag.Args...); len(got) != 6 {
		h.t.Errorf("List(crossParent) len = %d, want 6", len(got))
	}

	// DeleteAlias removes alias while preserving revision snapshot.
	delAliasFrag, err := rc.DeleteAlias([]any{"doc-1"}, "canary")
	if err != nil {
		h.t.Fatalf("DeleteAlias: %v", err)
	}
	if tag, err := pool.Exec(ctx, delAliasFrag.SQL, delAliasFrag.Args...); err != nil || tag.RowsAffected() != 1 {
		h.t.Fatalf("exec DeleteAlias = (%d, %v), want (1, nil)", tag.RowsAffected(), err)
	}
	if id, _ := getRev("doc-1", "rev-3"); id != "rev-3" {
		h.t.Errorf("rev-3 missing after DeleteAlias")
	}
	missAliasFrag, err := rc.Get([]any{"doc-1"}, "canary", postgres.RevisionGetOptions{
		Columns: []string{"revision_id"},
	})
	if err != nil {
		h.t.Fatalf("Get(deleted canary): %v", err)
	}
	var unused string
	if err := pool.QueryRow(ctx, missAliasFrag.SQL, missAliasFrag.Args...).Scan(&unused); !errors.Is(err, pgx.ErrNoRows) {
		h.t.Errorf("Get(deleted canary) err = %v, want pgx.ErrNoRows", err)
	}

	// Delete removes concrete revision.
	delRevFrag, err := rc.Delete([]any{"doc-1"}, "rev-2", postgres.RevisionDeleteOptions{
		Returning: []string{"revision_id"},
	})
	if err != nil {
		h.t.Fatalf("Delete(rev-2): %v", err)
	}
	if got := h.queryStringColumn(ctx, pool, delRevFrag.SQL, delRevFrag.Args...); !slices.Equal(got, []string{"rev-2"}) {
		h.t.Errorf("Delete(rev-2) = %v, want [rev-2]", got)
	}
}

// -----------------------------------------------------------------------------
// Suite 7: Batch integration
// -----------------------------------------------------------------------------

func TestBatchIntegration(t *testing.T) {
	for _, env := range pgEnvs {
		t.Run(env.name, func(t *testing.T) {
			ctx := t.Context()
			h := pgHelper{t: t}
			pool := h.newIsolatedTestDB(ctx, env)
			h.seedDefaultParentOrg(ctx, pool)

			itemsSchema := buildItemsPGSchema(false)
			revSchema, _ := buildRevisionsPGSchemas()
			base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

			t.Run("CreateValuesAndBindArrayOnConflict", func(t *testing.T) {
				sub := pgHelper{t: t}
				scalarFrag, err := itemsSchema.BatchCreate(
					[]string{"id", "org_id", "sku", "code", "title", "category", "price", "tags", "etag"},
					[][]any{
						{"b1", "org-1", "SKU-B1", "C-B1", "First", "batch", "10.00", []string{"a", "b"}, `"e1"`},
						{"b2", "org-1", "SKU-B2", "C-B2", "Second", "batch", "20.00", []string{"c"}, `"e2"`},
					},
					postgres.BatchCreateOptions{
						BindMode:  postgres.BindScalars,
						Returning: []string{"id"},
					},
				)
				if err != nil {
					t.Fatalf("BatchCreate(BindScalars): %v", err)
				}
				if got := sub.queryStringColumn(ctx, pool, scalarFrag.SQL, scalarFrag.Args...); !slices.Equal(got, []string{"b1", "b2"}) {
					t.Errorf("Create(BindScalars) = %v, want [b1 b2]", got)
				}

				// BindArray + ON CONFLICT (id) DO NOTHING skips existing b2 and inserts b3, b4.
				arrFrag, err := itemsSchema.BatchCreate(
					[]string{"id", "org_id", "sku", "code", "title", "category", "price", "etag"},
					[][]any{
						{"b2", "org-1", "SKU-B2-DUP", "C-B2", "Dup", "batch", "20.00", `"e2"`},
						{"b3", "org-1", "SKU-B3", "C-B3", "Third", "batch", "30.00", `"e3"`},
						{"b4", "org-1", "SKU-B4", "C-B4", "Fourth", "batch", "40.00", `"e4"`},
					},
					postgres.BatchCreateOptions{
						BindMode:            postgres.BindArray,
						OnConflictDoNothing: true,
						ConflictColumns:     []string{"id"},
						Returning:           []string{"id"},
					},
				)
				if err != nil {
					t.Fatalf("BatchCreate(BindArray): %v", err)
				}
				if got := sub.queryStringColumn(ctx, pool, arrFrag.SQL, arrFrag.Args...); !slices.Equal(got, []string{"b3", "b4"}) {
					t.Errorf("Create(BindArray+OnConflict) = %v, want [b3 b4]", got)
				}
			})

			t.Run("GetAndGetCompositeExactOrderWithDuplicates", func(t *testing.T) {
				sub := pgHelper{t: t}
				for _, mode := range []postgres.BindMode{postgres.BindArray, postgres.BindScalars} {
					frag, err := postgres.BatchGet(
						itemsSchema,
						[]string{"b3", "b1", "b3", "missing", "b2"},
						postgres.BatchGetOptions{
							BindMode: mode,
							Columns:  []string{"id"},
						},
					)
					if err != nil {
						t.Fatalf("BatchGet(%s): %v", mode, err)
					}
					if got := sub.queryStringColumn(ctx, pool, frag.SQL, frag.Args...); !slices.Equal(got, []string{"b3", "b1", "b3", "b2"}) {
						t.Errorf("BatchGet(%s) = %v, want [b3 b1 b3 b2]", mode, got)
					}
				}

				// Seed composite-PK rows in revisions for GetComposite / DeleteComposite.
				for _, r := range [][2]string{{"p1", "r1"}, {"p1", "r2"}, {"p2", "r1"}} {
					if _, err := pool.Exec(
						ctx,
						`INSERT INTO revisions (parent_id, revision_id, snapshot, create_time) VALUES ($1, $2, '{}'::jsonb, $3)`,
						r[0], r[1], base,
					); err != nil {
						t.Fatalf("seed revision %v: %v", r, err)
					}
				}
				compKeys := [][]any{{"p2", "r1"}, {"p1", "r2"}, {"p2", "r1"}, {"p9", "r9"}, {"p1", "r1"}}
				compFrag, err := revSchema.BatchGetComposite(compKeys, postgres.BatchGetOptions{
					Columns: []string{"parent_id", "revision_id"},
				})
				if err != nil {
					t.Fatalf("BatchGetComposite: %v", err)
				}
				gotPairs := sub.queryPairStrings(ctx, pool, compFrag.SQL, compFrag.Args...)
				wantPairs := []string{"p2/r1", "p1/r2", "p2/r1", "p1/r1"}
				if !slices.Equal(gotPairs, wantPairs) {
					t.Errorf("GetComposite = %v, want %v", gotPairs, wantPairs)
				}
			})

			t.Run("UpdateStripsNonUpdatableWithETagAndCTEOrder", func(t *testing.T) {
				e1 := etag.MustNewStrong("e1")
				e1New := etag.MustNewStrong("e1-next")
				e3 := etag.MustNewStrong("e3")
				e3New := etag.MustNewStrong("e3-next")
				stale := etag.MustNewStrong("stale")

				updFrag, err := itemsSchema.BatchUpdate(
					[]string{"id", "created_at", "title", "price"},
					[]postgres.BatchUpdateRow{
						{Key: []any{"b3"}, Values: []any{"ignored", base, "Third-Upd", "33.00"}, ETag: e3, NewETag: e3New},
						{Key: []any{"b2"}, Values: []any{"ignored", base, "Stale-Skip", "22.00"}, ETag: stale, NewETag: e1New},
						{Key: []any{"b1"}, Values: []any{"ignored", base, "First-Upd", "11.00"}, ETag: e1, NewETag: e1New},
					},
					postgres.BatchUpdateOptions{Returning: []string{"id", "title", "etag"}},
				)
				if err != nil {
					t.Fatalf("BatchUpdate: %v", err)
				}
				rows, err := pool.Query(ctx, updFrag.SQL, updFrag.Args...)
				if err != nil {
					t.Fatalf("exec BatchUpdate: %v", err)
				}
				defer rows.Close()

				var got []string
				for rows.Next() {
					var id, title, etag string
					if err := rows.Scan(&id, &title, &etag); err != nil {
						t.Fatalf("scan Update RETURNING: %v", err)
					}
					got = append(got, id+":"+title+":"+etag)
				}
				if err := rows.Err(); err != nil {
					t.Fatalf("rows.Err: %v", err)
				}
				want := []string{
					`b3:Third-Upd:"e3-next"`,
					`b1:First-Upd:"e1-next"`,
				}
				if !slices.Equal(got, want) {
					t.Errorf("BatchUpdate RETURNING = %v, want %v", got, want)
				}
			})

			t.Run("SoftDeleteAndDeleteVariants", func(t *testing.T) {
				sub := pgHelper{t: t}
				sdState := corelifecycle.SoftDeleteState{DeleteTime: base, PurgeTime: base.Add(time.Hour)}

				sdETagFrag, err := itemsSchema.BatchSoftDeleteWithETags(
					[]postgres.BatchSoftDeleteRow{
						{Key: []any{"b4"}, ETag: etag.MustNewStrong("e4"), NewETag: etag.MustNewStrong("e4-del")},
						{Key: []any{"b1"}, ETag: etag.MustNewStrong("wrong"), NewETag: etag.MustNewStrong("nope")},
					},
					sdState,
					postgres.BatchSoftDeleteOptions{Returning: []string{"id"}},
				)
				if err != nil {
					t.Fatalf("BatchSoftDeleteWithETags: %v", err)
				}
				if got := sub.queryStringColumn(ctx, pool, sdETagFrag.SQL, sdETagFrag.Args...); !slices.Equal(got, []string{"b4"}) {
					t.Errorf("SoftDeleteWithETags = %v, want [b4]", got)
				}

				sdFrag, err := postgres.BatchSoftDelete(itemsSchema, []string{"b4", "b3"}, sdState, postgres.BatchSoftDeleteOptions{Returning: []string{"id"}})
				if err != nil {
					t.Fatalf("BatchSoftDelete: %v", err)
				}
				// b4 is already soft-deleted so only b3 should be updated.
				if got := sub.queryStringColumn(ctx, pool, sdFrag.SQL, sdFrag.Args...); !slices.Equal(got, []string{"b3"}) {
					t.Errorf("BatchSoftDelete = %v, want [b3]", got)
				}

				sdCompFrag, err := itemsSchema.BatchSoftDeleteComposite([][]any{{"b2"}}, sdState, postgres.BatchSoftDeleteOptions{Returning: []string{"id"}})
				if err != nil {
					t.Fatalf("BatchSoftDeleteComposite: %v", err)
				}
				if got := sub.queryStringColumn(ctx, pool, sdCompFrag.SQL, sdCompFrag.Args...); !slices.Equal(got, []string{"b2"}) {
					t.Errorf("BatchSoftDeleteComposite = %v, want [b2]", got)
				}

				delETagFrag, err := itemsSchema.BatchDeleteWithETags(
					[]postgres.BatchDeleteRow{
						{Key: []any{"b4"}, ETag: etag.MustNewStrong("e4-del")},
						{Key: []any{"b3"}, ETag: etag.MustNewStrong("stale")},
					},
					postgres.BatchDeleteOptions{Returning: []string{"id"}},
				)
				if err != nil {
					t.Fatalf("BatchDeleteWithETags: %v", err)
				}
				if got := sub.queryStringColumn(ctx, pool, delETagFrag.SQL, delETagFrag.Args...); !slices.Equal(got, []string{"b4"}) {
					t.Errorf("BatchDeleteWithETags = %v, want [b4]", got)
				}

				delFrag, err := postgres.BatchDelete(itemsSchema, []string{"b3", "b1"}, postgres.BatchDeleteOptions{Returning: []string{"id"}})
				if err != nil {
					t.Fatalf("BatchDelete: %v", err)
				}
				if got := sub.queryStringColumn(ctx, pool, delFrag.SQL, delFrag.Args...); !slices.Equal(got, []string{"b3", "b1"}) {
					t.Errorf("BatchDelete = %v, want [b3 b1]", got)
				}

				delCompFrag, err := revSchema.BatchDeleteComposite([][]any{{"p1", "r2"}, {"p2", "r1"}}, postgres.BatchDeleteOptions{Returning: []string{"parent_id", "revision_id"}})
				if err != nil {
					t.Fatalf("BatchDeleteComposite: %v", err)
				}
				if got := sub.queryPairStrings(ctx, pool, delCompFrag.SQL, delCompFrag.Args...); !slices.Equal(got, []string{"p1/r2", "p2/r1"}) {
					t.Errorf("BatchDeleteComposite = %v, want [p1/r2 p2/r1]", got)
				}
			})
		})
	}
}

func (h pgHelper) queryPairStrings(ctx context.Context, pool *pgxpool.Pool, sql string, args ...any) []string {
	h.t.Helper()
	rows, err := pool.Query(ctx, sql, args...)
	if err != nil {
		h.t.Fatalf("Query(%s) err = %v", sql, err)
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var a, b string
		if err := rows.Scan(&a, &b); err != nil {
			h.t.Fatalf("Scan pair: %v", err)
		}
		out = append(out, a+"/"+b)
	}
	if err := rows.Err(); err != nil {
		h.t.Fatalf("rows.Err: %v", err)
	}
	return out
}

// -----------------------------------------------------------------------------
// Suite 8: PGX adapter integration
// -----------------------------------------------------------------------------

func TestPGXAdapterIntegration(t *testing.T) {
	for _, env := range pgEnvs {
		t.Run(env.name, func(t *testing.T) {
			ctx := t.Context()
			h := pgHelper{t: t}
			pool := h.newIsolatedTestDB(ctx, env)
			h.seedDefaultParentOrg(ctx, pool)
			itemsSchema := buildItemsPGSchema(false)

			t.Run("MapErrorRealPGErrorsZeroLeaks", func(t *testing.T) {
				if _, err := pool.Exec(
					ctx,
					`INSERT INTO items (id, org_id, sku, code, title, category, price)
				 VALUES ('err-1', 'org-1', 'SKU-UNIQUE', 'C1', 'Title', 'cat', 10.00)`,
				); err != nil {
					t.Fatalf("seed err-1: %v", err)
				}

				leaks := []string{
					"items",
					"parent_orgs",
					"idx_items_sku",
					"items_org_id_fkey",
					"items_price_check",
					"org_id",
					"sku",
					"price",
					"title",
				}

				checkMapped := func(t *testing.T, rawErr error, wantCode aipstatus.Code, wantReason, wantSQLState string) {
					t.Helper()
					if rawErr == nil {
						t.Fatalf("expected database error, got nil")
					}
					mapped := aippgx.MapError(rawErr)
					statusErr, ok := aipstatus.FromError(mapped)
					if !ok {
						t.Fatalf("MapError(%v) did not return *aipstatus.Error", rawErr)
					}
					if statusErr.Code() != wantCode {
						t.Errorf("Code = %v, want %v (raw=%v)", statusErr.Code(), wantCode, rawErr)
					}
					info := statusErr.ErrorInfo()
					if info.Reason != wantReason {
						t.Errorf("Reason = %q, want %q", info.Reason, wantReason)
					}
					if wantSQLState != "" {
						if pgErr, ok := errors.AsType[*pgconn.PgError](mapped); !ok || pgErr.Code != wantSQLState {
							t.Errorf("errors.AsType[*pgconn.PgError] = (%v, %v), want SQLSTATE %s", pgErr, ok, wantSQLState)
						}
					}
					surface := statusErr.Error() + " " + statusErr.Message()
					for k, v := range info.Metadata {
						surface += " " + k + "=" + v
					}
					for _, leak := range leaks {
						if strings.Contains(surface, leak) {
							t.Errorf("mapped error leaked %q in %q", leak, surface)
						}
					}
				}

				t.Run("23505_unique", func(t *testing.T) {
					_, err := pool.Exec(ctx, `INSERT INTO items (id, org_id, sku, code, title, category, price) VALUES ('err-dup', 'org-1', 'SKU-UNIQUE', 'C2', 'T', 'cat', 10.00)`)
					checkMapped(t, err, aipstatus.CodeAlreadyExists, aippgx.ReasonAlreadyExists, "23505")

					customStatus := aipstatus.MustNew(
						aipstatus.CodeAlreadyExists,
						"SKU is already in use.",
						aipstatus.ErrorInfo{Reason: "SKU_TAKEN", Domain: "example.com/catalog"},
					)
					mapper := aippgx.MustNewErrorMapper(aippgx.ErrorMapperConfig{
						Constraints: map[string]*aipstatus.Error{
							"idx_items_sku": customStatus,
						},
					})
					customMapped := mapper.Map(err)
					if !errors.Is(customMapped, customStatus) {
						t.Errorf("custom constraint map = %v, want %v", customMapped, customStatus)
					}
				})

				t.Run("23503_foreign_key", func(t *testing.T) {
					_, err := pool.Exec(ctx, `INSERT INTO items (id, org_id, sku, code, title, category, price) VALUES ('err-fk', 'missing-org', 'SKU-FK', 'C3', 'T', 'cat', 10.00)`)
					checkMapped(t, err, aipstatus.CodeFailedPrecondition, aippgx.ReasonForeignKeyViolation, "23503")
				})

				t.Run("23502_not_null", func(t *testing.T) {
					_, err := pool.Exec(ctx, `INSERT INTO items (id, org_id, sku, code, title, category, price) VALUES ('err-nn', 'org-1', 'SKU-NN', 'C4', NULL, 'cat', 10.00)`)
					checkMapped(t, err, aipstatus.CodeInvalidArgument, aippgx.ReasonInvalidArgument, "23502")
				})

				t.Run("23514_check", func(t *testing.T) {
					_, err := pool.Exec(ctx, `INSERT INTO items (id, org_id, sku, code, title, category, price) VALUES ('err-chk', 'org-1', 'SKU-CHK', 'C5', 'T', 'cat', -5.00)`)
					checkMapped(t, err, aipstatus.CodeInvalidArgument, aippgx.ReasonInvalidArgument, "23514")
				})

				t.Run("22P02_invalid_text_representation", func(t *testing.T) {
					var n int
					err := pool.QueryRow(ctx, `SELECT 'not-a-number'::integer`).Scan(&n)
					checkMapped(t, err, aipstatus.CodeInvalidArgument, aippgx.ReasonInvalidArgument, "22P02")
				})

				t.Run("25006_read_only_tx", func(t *testing.T) {
					roTx, err := pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
					if err != nil {
						t.Fatalf("BeginTx(ReadOnly): %v", err)
					}
					defer func() { _ = roTx.Rollback(context.WithoutCancel(ctx)) }()
					_, err = roTx.Exec(ctx, `INSERT INTO items (id, org_id, sku, code, title, category, price) VALUES ('err-ro', 'org-1', 'SKU-RO', 'C6', 'T', 'cat', 1.00)`)
					checkMapped(t, err, aipstatus.CodeFailedPrecondition, aippgx.ReasonReadOnlyTx, "25006")
				})

				t.Run("57014_query_cancelled", func(t *testing.T) {
					tx, err := pool.Begin(ctx)
					if err != nil {
						t.Fatalf("Begin: %v", err)
					}
					defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
					if _, err := tx.Exec(ctx, `SET LOCAL statement_timeout = '50ms'`); err != nil {
						t.Fatalf("SET LOCAL statement_timeout: %v", err)
					}
					_, err = tx.Exec(ctx, `SELECT pg_sleep(2)`)
					checkMapped(t, err, aipstatus.CodeCancelled, aippgx.ReasonQueryCancelled, "57014")
				})

				t.Run("pgx_ErrNoRows", func(t *testing.T) {
					var id string
					err := pool.QueryRow(ctx, `SELECT id FROM items WHERE id = 'does-not-exist'`).Scan(&id)
					checkMapped(t, err, aipstatus.CodeNotFound, aippgx.ReasonNotFound, "")
					if !errors.Is(aippgx.MapError(err), pgx.ErrNoRows) {
						t.Errorf("MapError(ErrNoRows) did not preserve pgx.ErrNoRows")
					}
				})
			})

			t.Run("RunTxRollbackCommitPanic", func(t *testing.T) {
				sub := pgHelper{t: t}
				insertItem := func(ctx context.Context, tx pgx.Tx, id string) (string, error) {
					_, err := tx.Exec(
						ctx,
						`INSERT INTO items (id, org_id, sku, code, title, category, price) VALUES ($1, 'org-1', $2, $3, 'VTx', 'vtx', 1.00)`,
						id, "SKU-"+id, "C-"+id,
					)
					return id, err
				}

				valCtx := idempotency.WithValidateOnly(ctx, true)
				got, err := aippgx.RunTx(valCtx, pool, func(ctx context.Context, tx pgx.Tx) (string, error) {
					id, err := insertItem(ctx, tx, "vtx-dry")
					if err != nil {
						return "", err
					}
					return id, idempotency.ErrDryRunRollback
				})
				if err != nil || got != "vtx-dry" {
					t.Fatalf("RunTx(dry-run) = (%q, %v), want (vtx-dry, nil)", got, err)
				}
				if ids := sub.queryStringColumn(ctx, pool, `SELECT id FROM items WHERE id = 'vtx-dry'`); len(ids) != 0 {
					t.Errorf("dry-run row persisted: %v", ids)
				}

				got, err = aippgx.RunTx(ctx, pool, func(ctx context.Context, tx pgx.Tx) (string, error) {
					return insertItem(ctx, tx, "vtx-commit")
				}, aippgx.TxConfig{ValidateOnly: new(false)})
				if err != nil || got != "vtx-commit" {
					t.Fatalf("RunTx(commit) = (%q, %v), want (vtx-commit, nil)", got, err)
				}
				if ids := sub.queryStringColumn(ctx, pool, `SELECT id FROM items WHERE id = 'vtx-commit'`); !slices.Equal(ids, []string{"vtx-commit"}) {
					t.Errorf("committed row missing: %v", ids)
				}

				panicked := false
				func() {
					defer func() {
						if r := recover(); r != nil {
							panicked = true
						}
					}()
					_, _ = aippgx.RunTx(ctx, pool, func(ctx context.Context, tx pgx.Tx) (string, error) {
						if _, err := insertItem(ctx, tx, "vtx-panic"); err != nil {
							t.Fatalf("insert before panic: %v", err)
						}
						panic("intentional tx panic")
					})
				}()
				if !panicked {
					t.Fatalf("expected panic to propagate from RunTx")
				}
				if ids := sub.queryStringColumn(ctx, pool, `SELECT id FROM items WHERE id = 'vtx-panic'`); len(ids) != 0 {
					t.Errorf("panicked tx row persisted: %v", ids)
				}
			})

			t.Run("SendClauses", func(t *testing.T) {
				tags, err := aippgx.SendClauses(
					ctx,
					pool,
					postgres.Clause{
						SQL:  `INSERT INTO items (id, org_id, sku, code, title, category, price) VALUES ($1, 'org-1', $2, $3, $4, 'sf', 10.00)`,
						Args: []any{"sf-1", "SKU-SF1", "C-SF1", "Initial"},
					},
					postgres.Clause{
						SQL:  `INSERT INTO items (id, org_id, sku, code, title, category, price) VALUES ($1, 'org-1', $2, $3, $4, 'sf', 20.00)`,
						Args: []any{"sf-2", "SKU-SF2", "C-SF2", "Second"},
					},
					postgres.Clause{
						SQL:  `UPDATE items SET title = $1 WHERE id = $2`,
						Args: []any{"Updated-SF1", "sf-1"},
					},
				)
				if err != nil {
					t.Fatalf("SendClauses: %v", err)
				}
				if len(tags) != 3 || tags[0].RowsAffected() != 1 || tags[1].RowsAffected() != 1 || tags[2].RowsAffected() != 1 {
					t.Fatalf("unexpected tags: %+v", tags)
				}
				var gotTitle string
				if err := pool.QueryRow(ctx, `SELECT title FROM items WHERE id = 'sf-1'`).Scan(&gotTitle); err != nil {
					t.Fatalf("select sf-1: %v", err)
				}
				if gotTitle != "Updated-SF1" {
					t.Errorf("sf-1 title = %q, want Updated-SF1", gotTitle)
				}
			})

			t.Run("CopyFromRowsAndCopyFromSource", func(t *testing.T) {
				sub := pgHelper{t: t}
				copyCfg := aippgx.CopyConfig{
					Fields: []string{"id", "org_id", "sku", "code", "title", "category", "price"},
				}
				n, err := aippgx.CopyFromRows(
					ctx,
					pool,
					itemsSchema,
					[][]any{
						{"cp-1", "org-1", "SKU-CP1", "C-CP1", "Copy 1", "copy", "11.00"},
						{"cp-2", "org-1", "SKU-CP2", "C-CP2", "Copy 2", "copy", "22.00"},
					},
					copyCfg,
				)
				if err != nil || n != 2 {
					t.Fatalf("CopyFromRows = (%d, %v), want (2, nil)", n, err)
				}

				src := pgx.CopyFromSlice(2, func(i int) ([]any, error) {
					idx := i + 3
					return []any{
						fmt.Sprintf("cp-%d", idx),
						"org-1",
						fmt.Sprintf("SKU-CP%d", idx),
						fmt.Sprintf("C-CP%d", idx),
						fmt.Sprintf("Copy %d", idx),
						"copy",
						"33.00",
					}, nil
				})
				n2, err := aippgx.CopyFromSource(ctx, pool, itemsSchema, src, copyCfg)
				if err != nil || n2 != 2 {
					t.Fatalf("CopyFromSource = (%d, %v), want (2, nil)", n2, err)
				}

				got := sub.queryStringColumn(ctx, pool, `SELECT id FROM items WHERE category = 'copy' ORDER BY id`)
				if !slices.Equal(got, []string{"cp-1", "cp-2", "cp-3", "cp-4"}) {
					t.Errorf("copied IDs = %v, want [cp-1 cp-2 cp-3 cp-4]", got)
				}
			})
		})
	}
}

func buildScopedResourcesTable() *postgres.Table {
	pat := resourcename.MustCompile("orgs/{org}/resources/{resource}")
	return postgres.MustNewTable(postgres.TableConfig{
		Table: "scoped_resources",
		Columns: []postgres.ColumnSpec{
			{FieldPath: "org_id", Column: "org_id", Type: postgres.TypeText, Index: postgres.IndexBTree},
			{FieldPath: "resource_id", Column: "resource_id", Type: postgres.TypeText, Index: postgres.IndexBTree},
			{FieldPath: "title", Column: "title", Type: postgres.TypeText},
			{FieldPath: "created_at", Column: "created_at", Type: postgres.TypeTimestamptz},
		},
		PrimaryKey: []string{"org_id", "resource_id"},
		ResourceNames: []postgres.ResourceName{
			{
				FieldPath: "name",
				Pattern:   pat,
				Columns:   map[string]string{"org": "org_id", "resource": "resource_id"},
			},
		},
	})
}

func buildScopedResourcesFilterSchema() *filtering.Schema {
	return filtering.MustNewSchema([]filtering.FieldSpec{
		{Name: "name", Type: filtering.StringType()},
		{Name: "org_id", Type: filtering.StringType()},
		{Name: "resource_id", Type: filtering.StringType()},
		{Name: "title", Type: filtering.StringType()},
	})
}

func TestResourceNameIntegration(t *testing.T) {
	pat := resourcename.MustCompile("orgs/{org}/resources/{resource}")
	tbl := buildScopedResourcesTable()
	fs := buildScopedResourcesFilterSchema()
	fieldSch := fields.MustNewSchema([]fields.FieldSpec{
		{Name: "name", Kind: fields.KindScalar, Behaviors: fields.BehaviorIdentifier},
		{Name: "title", Kind: fields.KindScalar},
	})

	for _, env := range pgEnvs {
		t.Run(env.name, func(t *testing.T) {
			ctx := t.Context()
			h := pgHelper{t: t}
			pool := h.newIsolatedTestDB(ctx, env)
			base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

			seedRows := [][]any{
				{"org-a", "alpha-1", "Alpha One", base},
				{"org-a", "alpha-2", "Alpha Two", base.Add(time.Second)},
				{"org-a", "beta-1", "Beta One", base.Add(2 * time.Second)},
				{"org-b", "alpha-1", "OrgB Alpha", base.Add(3 * time.Second)},
				{"org-b", "gamma-1", "OrgB Gamma", base.Add(4 * time.Second)},
				{"org-c", "delta-1", "OrgC Delta", base.Add(5 * time.Second)},
			}
			if n, err := aippgx.CopyFromRows(ctx, pool, tbl, seedRows); err != nil || n != int64(len(seedRows)) {
				t.Fatalf("CopyFromRows(scoped_resources) = (%d, %v)", n, err)
			}

			queryNames := func(t *testing.T, sqlStr string, args ...any) []string {
				t.Helper()
				rows, err := pool.Query(ctx, sqlStr, args...)
				if err != nil {
					t.Fatalf("Query(%s): %v", sqlStr, err)
				}
				defer rows.Close()
				var out []string
				for rows.Next() {
					var orgID, resID string
					if err := rows.Scan(&orgID, &resID); err != nil {
						t.Fatalf("Scan: %v", err)
					}
					name, err := pat.Format(orgID, resID)
					if err != nil {
						t.Fatalf("Format(%q, %q): %v", orgID, resID, err)
					}
					out = append(out, name)
				}
				if err := rows.Err(); err != nil {
					t.Fatalf("rows.Err: %v", err)
				}
				return out
			}

			t.Run("FilteringAndSelectExpansion", func(t *testing.T) {
				readPlan, err := fieldSch.ResolveRead(fields.MustParse("name,title"))
				if err != nil {
					t.Fatalf("ResolveRead: %v", err)
				}
				sel, err := tbl.SelectColumns(readPlan)
				if err != nil {
					t.Fatalf("SelectColumns: %v", err)
				}
				if sel.Clause.SQL != `"org_id", "resource_id", "title"` {
					t.Fatalf("SelectColumns SQL = %q", sel.Clause.SQL)
				}

				filterCases := []struct {
					name string
					expr string
					want []string
				}{
					{
						name: "exact_equals",
						expr: `name = "orgs/org-a/resources/alpha-2"`,
						want: []string{"orgs/org-a/resources/alpha-2"},
					},
					{
						name: "not_equals",
						expr: `org_id = "org-b" AND name != "orgs/org-b/resources/alpha-1"`,
						want: []string{"orgs/org-b/resources/gamma-1"},
					},
					{
						name: "or_tuple_in",
						expr: `name = "orgs/org-a/resources/beta-1" OR name = "orgs/org-c/resources/delta-1"`,
						want: []string{"orgs/org-a/resources/beta-1", "orgs/org-c/resources/delta-1"},
					},
					{
						name: "prefix_wildcard_like",
						expr: `name = "orgs/org-a/resources/alpha-*"`,
						want: []string{"orgs/org-a/resources/alpha-1", "orgs/org-a/resources/alpha-2"},
					},
					{
						name: "parent_wildcard",
						expr: `name = "orgs/org-b/resources/*"`,
						want: []string{"orgs/org-b/resources/alpha-1", "orgs/org-b/resources/gamma-1"},
					},
					{
						name: "range_greater_than",
						expr: `name > "orgs/org-b/resources/alpha-1"`,
						want: []string{"orgs/org-b/resources/gamma-1", "orgs/org-c/resources/delta-1"},
					},
					{
						name: "impossible_pattern_false",
						expr: `name = "invalid/pattern"`,
						want: nil,
					},
				}

				for _, tc := range filterCases {
					t.Run(tc.name, func(t *testing.T) {
						where, err := tbl.FilterString(fs, tc.expr)
						if err != nil {
							t.Fatalf("FilterString(%q): %v", tc.expr, err)
						}
						got := queryNames(
							t,
							`SELECT "org_id", "resource_id" FROM "scoped_resources" WHERE `+where.SQL+` ORDER BY "org_id" ASC, "resource_id" ASC`,
							where.Args...,
						)
						if diff := cmp.Diff(tc.want, got); diff != "" {
							t.Errorf("FilterString(%q) diff (-want +got):\n%s", tc.expr, diff)
						}
					})
				}
			})

			t.Run("OrderingAndKeysetPagination", func(t *testing.T) {
				allAsc := []string{
					"orgs/org-a/resources/alpha-1",
					"orgs/org-a/resources/alpha-2",
					"orgs/org-a/resources/beta-1",
					"orgs/org-b/resources/alpha-1",
					"orgs/org-b/resources/gamma-1",
					"orgs/org-c/resources/delta-1",
				}
				allDesc := slices.Clone(allAsc)
				slices.Reverse(allDesc)

				for _, tc := range []struct {
					label   string
					orderBy string
					want    []string
				}{
					{label: "asc", orderBy: "name", want: allAsc},
					{label: "desc", orderBy: "name desc", want: allDesc},
				} {
					t.Run(tc.label, func(t *testing.T) {
						ord, err := tbl.OrderRaw(ordering.MustParse(tc.orderBy))
						if err != nil {
							t.Fatalf("OrderRaw(%q): %v", tc.orderBy, err)
						}
						var collected []string
						var cursor pagination.Cursor
						for pageNum := range 10 {
							pq, err := tbl.Paginate(ord, pagination.Resolved{
								PageSize: 2,
								Cursor:   cursor,
							})
							if err != nil {
								t.Fatalf("Paginate(page %d): %v", pageNum, err)
							}
							var sqlStr string
							var args []any
							if pq.HasSeek() {
								seek := pq.Seek()
								tail := pq.Tail()
								sqlStr = `SELECT "org_id", "resource_id" FROM "scoped_resources" WHERE ` + seek.SQL + " " + tail.SQL
								args = append(append([]any(nil), seek.Args...), tail.Args...)
							} else {
								tail := pq.Tail()
								sqlStr = `SELECT "org_id", "resource_id" FROM "scoped_resources" ` + tail.SQL
								args = tail.Args
							}

							pageNames := queryNames(t, sqlStr, args...)
							hasMore := len(pageNames) > 2
							if hasMore {
								pageNames = pageNames[:2]
							}
							collected = append(collected, pageNames...)
							if !hasMore {
								break
							}
							lastParsed, err := pat.Parse(pageNames[len(pageNames)-1])
							if err != nil {
								t.Fatalf("Parse last name: %v", err)
							}
							orgVal, _ := lastParsed.At(0)
							resVal, _ := lastParsed.At(1)
							cursor = pagination.Cursor{
								Keys: []pagination.KeyValue{
									pagination.StringKey(orgVal),
									pagination.StringKey(resVal),
								},
							}
						}
						if diff := cmp.Diff(tc.want, collected); diff != "" {
							t.Errorf("paginated %s diff (-want +got):\n%s", tc.label, diff)
						}
					})
				}
			})
		})
	}
}
