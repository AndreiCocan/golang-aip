package postgres

import (
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/etag"
	corelifecycle "github.com/AndreiCocan/golang-aip/lifecycle"
)

func newLifecycleTestTable() *Table {
	return MustNewTable(TableConfig{
		Table: "books",
		Columns: []ColumnSpec{
			{FieldPath: "publisher_id", Column: "publisher_id", Type: TypeText},
			{FieldPath: "id", Column: "id", Type: TypeText},
			{FieldPath: "title", Column: "title", Type: TypeText},
			{FieldPath: "state", Column: "state", Type: TypeText},
			{FieldPath: "etag", Column: "etag", Type: TypeText},
			{FieldPath: "delete_time", Column: "delete_time", Type: TypeTimestamptz, Nullable: true},
			{FieldPath: "purge_time", Column: "purge_time", Type: TypeTimestamptz, Nullable: true},
			{FieldPath: "expire_time", Column: "expire_time", Type: TypeTimestamptz, Nullable: true},
			{FieldPath: "updated_by", Column: "updated_by", Type: TypeText, Nullable: true},
		},
		PrimaryKey: []string{"publisher_id", "id"},
	})
}

func TestLifecycleVisibilityAndPredicates(t *testing.T) {
	tbl := newLifecycleTestTable()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.FixedZone("EST", -5*3600))
	wantUTC := now.UTC()

	notDel, err := tbl.NotDeletedSQL()
	if err != nil || notDel != `"delete_time" IS NULL` {
		t.Fatalf("NotDeletedSQL = (%q, %v)", notDel, err)
	}
	del, err := tbl.DeletedSQL()
	if err != nil || del != `"delete_time" IS NOT NULL` {
		t.Fatalf("DeletedSQL = (%q, %v)", del, err)
	}
	visActive, err := tbl.VisibilitySQL(corelifecycle.VisibilityActiveOnly)
	if err != nil || visActive != `"delete_time" IS NULL` {
		t.Fatalf("VisibilitySQL(ActiveOnly) = (%q, %v)", visActive, err)
	}
	visAll, err := tbl.VisibilitySQL(corelifecycle.VisibilityIncludeDeleted)
	if err != nil || visAll != "" {
		t.Fatalf("VisibilitySQL(IncludeDeleted) = (%q, %v)", visAll, err)
	}
	if _, err := tbl.VisibilitySQL(corelifecycle.Visibility(99)); !errors.Is(err, ErrInvalidState) {
		t.Errorf("invalid visibility err = %v, want ErrInvalidState", err)
	}

	purgeDue, err := tbl.PurgeDueWhere(now, PurgeDueOptions{Offset: 2})
	if err != nil {
		t.Fatalf("PurgeDueWhere: %v", err)
	}
	if purgeDue.SQL != `"purge_time" IS NOT NULL AND "purge_time" <= $2` {
		t.Errorf("PurgeDueWhere SQL = %q", purgeDue.SQL)
	}
	if diff := cmp.Diff([]any{wantUTC}, purgeDue.Args); diff != "" {
		t.Errorf("PurgeDueWhere Args diff (-want +got):\n%s", diff)
	}

	notExp, err := tbl.NotExpiredWhere(now)
	if err != nil {
		t.Fatalf("NotExpiredWhere: %v", err)
	}
	if notExp.SQL != `("expire_time" IS NULL OR "expire_time" > $1)` {
		t.Errorf("NotExpiredWhere SQL = %q", notExp.SQL)
	}

	exp, err := tbl.ExpiredWhere(now)
	if err != nil {
		t.Fatalf("ExpiredWhere: %v", err)
	}
	if exp.SQL != `"expire_time" IS NOT NULL AND "expire_time" <= $1` {
		t.Errorf("ExpiredWhere SQL = %q", exp.SQL)
	}

	if _, err := tbl.PurgeDueWhere(time.Time{}); !errors.Is(err, ErrInvalidTimestamp) {
		t.Errorf("zero PurgeDueWhere time err = %v, want ErrInvalidTimestamp", err)
	}
	if _, err := tbl.NotExpiredWhere(time.Time{}); !errors.Is(err, ErrInvalidTimestamp) {
		t.Errorf("zero NotExpiredWhere time err = %v, want ErrInvalidTimestamp", err)
	}
	if _, err := tbl.ExpiredWhere(time.Time{}); !errors.Is(err, ErrInvalidTimestamp) {
		t.Errorf("zero ExpiredWhere time err = %v, want ErrInvalidTimestamp", err)
	}
}

func TestLifecycleDeleteSoftDeleteUndeleteExpunge(t *testing.T) {
	tbl := newLifecycleTestTable()
	delAt := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	purgeAt := delAt.Add(30 * 24 * time.Hour)
	oldTag := etag.MustParse(`"v1"`)
	newTag := etag.MustParse(`"v2"`)

	t.Run("delete_with_etag_where_returning", func(t *testing.T) {
		c, err := tbl.Delete([]any{"p1", "b1"}, DeleteOptions{
			ETag:      oldTag,
			Where:     []Clause{{SQL: `"state" = $1`, Args: []any{"DRAFT"}}},
			Returning: []string{"id"},
		})
		if err != nil {
			t.Fatalf("Delete: %v", err)
		}
		wantSQL := `DELETE FROM "books" WHERE "publisher_id" = $1 AND "id" = $2 AND "etag" = $3 AND ("state" = $4) RETURNING "id"`
		if c.SQL != wantSQL {
			t.Errorf("SQL = %q\nwant  %q", c.SQL, wantSQL)
		}
		if diff := cmp.Diff([]any{"p1", "b1", `"v1"`, "DRAFT"}, c.Args); diff != "" {
			t.Errorf("Args diff (-want +got):\n%s", diff)
		}
		if _, err := c.QuestionSQL(); err != nil {
			t.Errorf("QuestionSQL: %v", err)
		}
	})

	t.Run("soft_delete_with_purge_etag_and_set", func(t *testing.T) {
		state := corelifecycle.SoftDeleteState{DeleteTime: delAt, PurgeTime: purgeAt}
		c, err := tbl.SoftDelete([]any{"p1", "b1"}, state, SoftDeleteOptions{
			ETag:         oldTag,
			NewETag:      newTag,
			Set:          map[string]any{"updated_by": "alice", "state": "DELETED"},
			ReturningAll: true,
		})
		if err != nil {
			t.Fatalf("SoftDelete: %v", err)
		}
		wantSQL := `UPDATE "books" SET "delete_time" = $1, "purge_time" = $2, "etag" = $3, "state" = $4, "updated_by" = $5 WHERE "publisher_id" = $6 AND "id" = $7 AND "delete_time" IS NULL AND "etag" = $8 RETURNING "publisher_id", "id", "title", "state", "etag", "delete_time", "purge_time", "expire_time", "updated_by"`
		if c.SQL != wantSQL {
			t.Errorf("SQL = %q\nwant  %q", c.SQL, wantSQL)
		}
		if diff := cmp.Diff([]any{delAt, purgeAt, `"v2"`, "DELETED", "alice", "p1", "b1", `"v1"`}, c.Args); diff != "" {
			t.Errorf("Args diff (-want +got):\n%s", diff)
		}
	})

	t.Run("undelete_with_not_past_purge_and_etag", func(t *testing.T) {
		c, err := tbl.Undelete([]any{"p1", "b1"}, UndeleteOptions{
			NotPastPurgeTime: delAt.Add(time.Hour),
			ETag:             oldTag,
			NewETag:          newTag,
			Set:              map[string]any{"state": "ACTIVE"},
			Returning:        []string{"id", "etag"},
		})
		if err != nil {
			t.Fatalf("Undelete: %v", err)
		}
		wantSQL := `UPDATE "books" SET "delete_time" = NULL, "purge_time" = NULL, "etag" = $1, "state" = $2 WHERE "publisher_id" = $3 AND "id" = $4 AND "delete_time" IS NOT NULL AND ("purge_time" IS NULL OR "purge_time" > $5) AND "etag" = $6 RETURNING "id", "etag"`
		if c.SQL != wantSQL {
			t.Errorf("SQL = %q\nwant  %q", c.SQL, wantSQL)
		}
		if diff := cmp.Diff([]any{`"v2"`, "ACTIVE", "p1", "b1", delAt.Add(time.Hour), `"v1"`}, c.Args); diff != "" {
			t.Errorf("Args diff (-want +got):\n%s", diff)
		}
	})

	t.Run("expunge_require_soft_deleted", func(t *testing.T) {
		c, err := tbl.Expunge([]any{"p1", "b1"}, ExpungeOptions{
			RequireSoftDeleted: true,
			ETag:               oldTag,
		})
		if err != nil {
			t.Fatalf("Expunge: %v", err)
		}
		wantSQL := `DELETE FROM "books" WHERE "publisher_id" = $1 AND "id" = $2 AND "delete_time" IS NOT NULL AND "etag" = $3`
		if c.SQL != wantSQL {
			t.Errorf("SQL = %q\nwant  %q", c.SQL, wantSQL)
		}
	})

	t.Run("weak_etag_strong_comparison_emits_false", func(t *testing.T) {
		weakTag := etag.MustNewWeak("v1")
		state := corelifecycle.SoftDeleteState{DeleteTime: delAt}

		delC, err := tbl.Delete([]any{"p1", "b1"}, DeleteOptions{ETag: weakTag})
		if err != nil {
			t.Fatalf("Delete(weak): %v", err)
		}
		if delC.SQL != `DELETE FROM "books" WHERE "publisher_id" = $1 AND "id" = $2 AND FALSE` || len(delC.Args) != 2 {
			t.Errorf("Delete(weak) = (%q, %v)", delC.SQL, delC.Args)
		}

		sdC, err := tbl.SoftDelete([]any{"p1", "b1"}, state, SoftDeleteOptions{ETag: weakTag})
		if err != nil {
			t.Fatalf("SoftDelete(weak): %v", err)
		}
		if sdC.SQL != `UPDATE "books" SET "delete_time" = $1, "purge_time" = NULL WHERE "publisher_id" = $2 AND "id" = $3 AND "delete_time" IS NULL AND FALSE` || len(sdC.Args) != 3 {
			t.Errorf("SoftDelete(weak) = (%q, %v)", sdC.SQL, sdC.Args)
		}

		undelC, err := tbl.Undelete([]any{"p1", "b1"}, UndeleteOptions{ETag: weakTag})
		if err != nil {
			t.Fatalf("Undelete(weak): %v", err)
		}
		if undelC.SQL != `UPDATE "books" SET "delete_time" = NULL, "purge_time" = NULL WHERE "publisher_id" = $1 AND "id" = $2 AND "delete_time" IS NOT NULL AND FALSE` || len(undelC.Args) != 2 {
			t.Errorf("Undelete(weak) = (%q, %v)", undelC.SQL, undelC.Args)
		}

		expC, err := tbl.Expunge([]any{"p1", "b1"}, ExpungeOptions{ETag: weakTag})
		if err != nil {
			t.Fatalf("Expunge(weak): %v", err)
		}
		if expC.SQL != `DELETE FROM "books" WHERE "publisher_id" = $1 AND "id" = $2 AND FALSE` || len(expC.Args) != 2 {
			t.Errorf("Expunge(weak) = (%q, %v)", expC.SQL, expC.Args)
		}
	})

	t.Run("errors", func(t *testing.T) {
		if _, err := (*Table)(nil).Delete([]any{"p1", "b1"}); !errors.Is(err, ErrInvalidTable) {
			t.Errorf("nil table Delete err = %v", err)
		}
		if _, err := tbl.Delete([]any{"p1"}); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("short key Delete err = %v", err)
		}
		if _, err := tbl.Delete([]any{"p1", nil}); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("nil key element err = %v", err)
		}
		if _, err := tbl.SoftDelete([]any{"p1", "b1"}, corelifecycle.SoftDeleteState{}); !errors.Is(err, ErrInvalidState) {
			t.Errorf("zero state SoftDelete err = %v", err)
		}
		if _, err := tbl.SoftDelete([]any{"p1", "b1"}, corelifecycle.SoftDeleteState{DeleteTime: delAt}, SoftDeleteOptions{
			Set: map[string]any{"delete_time": delAt},
		}); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("reserved column in Set err = %v", err)
		}
	})
}

func TestLifecycleBatchedPurgeAndSweep(t *testing.T) {
	tbl := newLifecycleTestTable()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	t.Run("expunge_due_batched_skip_locked", func(t *testing.T) {
		c, err := tbl.ExpungeDue(now, ExpungeDueOptions{
			BatchSize:  500,
			SkipLocked: true,
			Returning:  []string{"id"},
		})
		if err != nil {
			t.Fatalf("ExpungeDue: %v", err)
		}
		wantSQL := `WITH "_batch" AS (SELECT "books".ctid AS "_ctid", "books".tableoid AS "_tableoid" FROM "books" WHERE "purge_time" IS NOT NULL AND "purge_time" <= $1 LIMIT $2 FOR UPDATE SKIP LOCKED) DELETE FROM "books" USING "_batch" WHERE "books".ctid = "_batch"."_ctid" AND "books".tableoid = "_batch"."_tableoid" RETURNING "books"."id"`
		if c.SQL != wantSQL {
			t.Errorf("SQL = %q\nwant  %q", c.SQL, wantSQL)
		}
		if diff := cmp.Diff([]any{now, 500}, c.Args); diff != "" {
			t.Errorf("Args diff (-want +got):\n%s", diff)
		}
	})

	t.Run("delete_expired_unbatched", func(t *testing.T) {
		c, err := tbl.DeleteExpired(now, DeleteExpiredOptions{
			Where: []Clause{{SQL: `"publisher_id" = $1`, Args: []any{"p1"}}},
		})
		if err != nil {
			t.Fatalf("DeleteExpired: %v", err)
		}
		wantSQL := `DELETE FROM "books" WHERE "expire_time" IS NOT NULL AND "expire_time" <= $1 AND ("publisher_id" = $2)`
		if c.SQL != wantSQL {
			t.Errorf("SQL = %q\nwant  %q", c.SQL, wantSQL)
		}
	})

	t.Run("purge_preview_and_delete", func(t *testing.T) {
		filterClause := Clause{SQL: `"state" = $1`, Args: []any{"ARCHIVED"}}
		preview, err := tbl.PurgePreview(filterClause, PurgePreviewOptions{
			MaxSampleSize: 25,
			SampleColumns: []string{"publisher_id", "id"},
		})
		if err != nil {
			t.Fatalf("PurgePreview: %v", err)
		}
		if preview.Count.SQL != `SELECT COUNT(*) FROM "books" WHERE ("state" = $1)` {
			t.Errorf("Count SQL = %q", preview.Count.SQL)
		}
		wantSample := `SELECT "publisher_id", "id" FROM "books" WHERE ("state" = $1) ORDER BY "publisher_id" ASC, "id" ASC LIMIT $2`
		if preview.Sample.SQL != wantSample {
			t.Errorf("Sample SQL = %q\nwant  %q", preview.Sample.SQL, wantSample)
		}
		if diff := cmp.Diff([]any{"ARCHIVED", 25}, preview.Sample.Args); diff != "" {
			t.Errorf("Sample Args diff (-want +got):\n%s", diff)
		}

		delClause, err := tbl.PurgeDelete(filterClause, PurgeDeleteOptions{
			BatchSize: 100,
		})
		if err != nil {
			t.Fatalf("PurgeDelete: %v", err)
		}
		wantDel := `WITH "_batch" AS (SELECT "books".ctid AS "_ctid", "books".tableoid AS "_tableoid" FROM "books" WHERE ("state" = $1) LIMIT $2) DELETE FROM "books" USING "_batch" WHERE "books".ctid = "_batch"."_ctid" AND "books".tableoid = "_batch"."_tableoid"`
		if delClause.SQL != wantDel {
			t.Errorf("PurgeDelete SQL = %q\nwant  %q", delClause.SQL, wantDel)
		}
	})

	t.Run("purge_guards_and_errors", func(t *testing.T) {
		if _, err := tbl.PurgePreview(Clause{}); !errors.Is(err, ErrEmptyFilter) {
			t.Errorf("empty filter PurgePreview err = %v, want ErrEmptyFilter", err)
		}
		if _, err := tbl.PurgeDelete(Clause{}); !errors.Is(err, ErrEmptyFilter) {
			t.Errorf("empty filter PurgeDelete err = %v, want ErrEmptyFilter", err)
		}
		if c, err := tbl.PurgeDelete(Clause{}, PurgeDeleteOptions{AllowPurgeAll: true}); err != nil || c.SQL != `DELETE FROM "books"` {
			t.Errorf("AllowPurgeAll = (%q, %v)", c.SQL, err)
		}
		if _, err := tbl.ExpungeDue(now, ExpungeDueOptions{SkipLocked: true}); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("SkipLocked without BatchSize err = %v, want ErrInvalidOption", err)
		}
		if _, err := tbl.PurgePreview(Clause{SQL: `"state" = 'X'`}, PurgePreviewOptions{
			SampleOrder:        Clause{SQL: `"id" DESC`},
			DisableSampleOrder: true,
		}); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("conflicting sample order flags err = %v, want ErrInvalidOption", err)
		}
	})
}

func BenchmarkTableSoftDelete(b *testing.B) {
	tbl := newLifecycleTestTable()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	state := corelifecycle.SoftDeleteState{DeleteTime: now, PurgeTime: now.Add(30 * 24 * time.Hour)}
	tag := etag.MustParse(`"v1"`)
	newTag := etag.MustParse(`"v2"`)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := tbl.SoftDelete([]any{"p1", "b1"}, state, SoftDeleteOptions{
			ETag:    tag,
			NewETag: newTag,
		}); err != nil {
			b.Fatal(err)
		}
	}
}
