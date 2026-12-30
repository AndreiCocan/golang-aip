package postgres

import (
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

func newRevisionTestTables() (*Table, *Table) {
	revTable := MustNewTable(TableConfig{
		Table: "book_revisions",
		Columns: []ColumnSpec{
			{FieldPath: "publisher_id", Column: "publisher_id", Type: TypeText},
			{FieldPath: "book_id", Column: "book_id", Type: TypeText},
			{FieldPath: "revision_id", Column: "revision_id", Type: TypeText},
			{FieldPath: "snapshot", Column: "snapshot", Kind: KindJSONB},
			{FieldPath: "create_time", Column: "create_time", Type: TypeTimestamptz},
			{FieldPath: "actor", Column: "actor", Type: TypeText, Nullable: true},
		},
		PrimaryKey: []string{"publisher_id", "book_id", "revision_id"},
	})
	aliasTable := MustNewTable(TableConfig{
		Table: "book_revision_aliases",
		Columns: []ColumnSpec{
			{FieldPath: "publisher_id", Column: "publisher_id", Type: TypeText},
			{FieldPath: "book_id", Column: "book_id", Type: TypeText},
			{FieldPath: "alias_id", Column: "alias_id", Type: TypeText},
			{FieldPath: "revision_id", Column: "revision_id", Type: TypeText},
		},
		PrimaryKey: []string{"publisher_id", "book_id", "alias_id"},
	})
	return revTable, aliasTable
}

func TestRevisionsCRUDAndAliases(t *testing.T) {
	revTable, aliasTable := newRevisionTestTables()
	revs := revTable.MustRevisions(RevisionsConfig{
		ParentFields: []string{"publisher_id", "book_id"},
		AliasTable:   aliasTable,
	})
	ts := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	t.Run("commit", func(t *testing.T) {
		c, err := revs.Commit([]any{"p1", "b1"}, "rev-0001", []byte(`{"title":"Dune"}`), ts, RevisionCommitOptions{
			Set:       map[string]any{"actor": "alice"},
			Returning: []string{"revision_id", "create_time"},
		})
		if err != nil {
			t.Fatalf("Commit: %v", err)
		}
		wantSQL := `INSERT INTO "book_revisions" ("publisher_id", "book_id", "revision_id", "snapshot", "create_time", "actor") VALUES ($1, $2, $3, $4, $5, $6) RETURNING "revision_id", "create_time"`
		if c.SQL != wantSQL {
			t.Errorf("SQL = %q\nwant  %q", c.SQL, wantSQL)
		}
		if diff := cmp.Diff([]any{"p1", "b1", "rev-0001", []byte(`{"title":"Dune"}`), ts, "alice"}, c.Args); diff != "" {
			t.Errorf("Args diff (-want +got):\n%s", diff)
		}
	})

	t.Run("get_latest", func(t *testing.T) {
		c, err := revs.Get([]any{"p1", "b1"}, "latest", RevisionGetOptions{
			Columns: []string{"revision_id", "snapshot"},
		})
		if err != nil {
			t.Fatalf("Get(latest): %v", err)
		}
		wantSQL := `SELECT "revision_id", "snapshot" FROM "book_revisions" WHERE "publisher_id" = $1 AND "book_id" = $2 ORDER BY "create_time" DESC, "revision_id" ASC LIMIT 1`
		if c.SQL != wantSQL {
			t.Errorf("SQL = %q\nwant  %q", c.SQL, wantSQL)
		}
	})

	t.Run("get_via_alias_coalesce_1to1_question_safe", func(t *testing.T) {
		c, err := revs.Get([]any{"p1", "b1"}, "prod", RevisionGetOptions{
			Columns: []string{"revision_id", "snapshot"},
		})
		if err != nil {
			t.Fatalf("Get(prod): %v", err)
		}
		wantSQL := `SELECT "book_revisions"."revision_id", "book_revisions"."snapshot" FROM "book_revisions" WHERE "book_revisions"."publisher_id" = $1 AND "book_revisions"."book_id" = $2 AND "book_revisions"."revision_id" = COALESCE((SELECT "book_revision_aliases"."revision_id" FROM "book_revision_aliases" WHERE "book_revision_aliases"."publisher_id" = $3 AND "book_revision_aliases"."book_id" = $4 AND "book_revision_aliases"."alias_id" = $5 LIMIT 1), $6) LIMIT 1`
		if c.SQL != wantSQL {
			t.Errorf("SQL = %q\nwant  %q", c.SQL, wantSQL)
		}
		if diff := cmp.Diff([]any{"p1", "b1", "p1", "b1", "prod", "prod"}, c.Args); diff != "" {
			t.Errorf("Args diff (-want +got):\n%s", diff)
		}
		if _, err := c.QuestionSQL(); err != nil {
			t.Errorf("QuestionSQL: %v", err)
		}
	})

	t.Run("list_scoped_and_cross_parent", func(t *testing.T) {
		c, err := revs.List([]any{"p1", "b1"}, RevisionListOptions{
			Columns: []string{"revision_id", "create_time"},
			Limit:   10,
		})
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		wantSQL := `SELECT "revision_id", "create_time" FROM "book_revisions" WHERE "publisher_id" = $1 AND "book_id" = $2 ORDER BY "create_time" DESC, "revision_id" ASC LIMIT $3`
		if c.SQL != wantSQL {
			t.Errorf("SQL = %q\nwant  %q", c.SQL, wantSQL)
		}

		cross, err := revs.List(nil, RevisionListOptions{
			CrossParent: true,
			Where:       []Clause{{SQL: `"actor" = $1`, Args: []any{"alice"}}},
		})
		if err != nil {
			t.Fatalf("List(CrossParent): %v", err)
		}
		if cross.SQL != `SELECT "publisher_id", "book_id", "revision_id", "snapshot", "create_time", "actor" FROM "book_revisions" WHERE ("actor" = $1) ORDER BY "create_time" DESC, "revision_id" ASC` {
			t.Errorf("CrossParent SQL = %q", cross.SQL)
		}
	})

	t.Run("alias_concrete_and_latest_and_delete", func(t *testing.T) {
		c, err := revs.Alias([]any{"p1", "b1"}, "rev-0001", "prod")
		if err != nil {
			t.Fatalf("Alias(concrete): %v", err)
		}
		wantSQL := `INSERT INTO "book_revision_aliases" ("publisher_id", "book_id", "alias_id", "revision_id") VALUES ($1, $2, $3, $4) ON CONFLICT ("publisher_id", "book_id", "alias_id") DO UPDATE SET "revision_id" = EXCLUDED."revision_id"`
		if c.SQL != wantSQL {
			t.Errorf("Alias SQL = %q\nwant  %q", c.SQL, wantSQL)
		}

		latest, err := revs.Alias([]any{"p1", "b1"}, "latest", "stable")
		if err != nil {
			t.Fatalf("Alias(latest): %v", err)
		}
		wantLatest := `INSERT INTO "book_revision_aliases" ("publisher_id", "book_id", "alias_id", "revision_id") SELECT "_src"."publisher_id", "_src"."book_id", $1, "_src"."revision_id" FROM "book_revisions" AS "_src" WHERE "_src"."publisher_id" = $2 AND "_src"."book_id" = $3 ORDER BY "_src"."create_time" DESC, "_src"."revision_id" ASC LIMIT 1 ON CONFLICT ("publisher_id", "book_id", "alias_id") DO UPDATE SET "revision_id" = EXCLUDED."revision_id"`
		if latest.SQL != wantLatest {
			t.Errorf("Alias(latest) SQL = %q\nwant  %q", latest.SQL, wantLatest)
		}

		delAlias, err := revs.DeleteAlias([]any{"p1", "b1"}, "stable")
		if err != nil {
			t.Fatalf("DeleteAlias: %v", err)
		}
		if delAlias.SQL != `DELETE FROM "book_revision_aliases" WHERE "publisher_id" = $1 AND "book_id" = $2 AND "alias_id" = $3` {
			t.Errorf("DeleteAlias SQL = %q", delAlias.SQL)
		}

		delRev, err := revs.Delete([]any{"p1", "b1"}, "rev-0001")
		if err != nil {
			t.Fatalf("Delete: %v", err)
		}
		if delRev.SQL != `DELETE FROM "book_revisions" WHERE "publisher_id" = $1 AND "book_id" = $2 AND "revision_id" = $3` {
			t.Errorf("Delete SQL = %q", delRev.SQL)
		}
	})

	t.Run("rollback_latest_and_alias", func(t *testing.T) {
		c, err := revs.Rollback([]any{"p1", "b1"}, "prod", "rev-0002", ts, RevisionCommitOptions{
			Returning: []string{"revision_id"},
		})
		if err != nil {
			t.Fatalf("Rollback: %v", err)
		}
		wantSQL := `INSERT INTO "book_revisions" ("publisher_id", "book_id", "revision_id", "snapshot", "create_time") SELECT "_src"."publisher_id", "_src"."book_id", $1, "_src"."snapshot", $2 FROM "book_revisions" AS "_src" WHERE "_src"."publisher_id" = $3 AND "_src"."book_id" = $4 AND "_src"."revision_id" = COALESCE((SELECT "book_revision_aliases"."revision_id" FROM "book_revision_aliases" WHERE "book_revision_aliases"."publisher_id" = $5 AND "book_revision_aliases"."book_id" = $6 AND "book_revision_aliases"."alias_id" = $7 LIMIT 1), $8) LIMIT 1 RETURNING "revision_id"`
		if c.SQL != wantSQL {
			t.Errorf("Rollback SQL = %q\nwant  %q", c.SQL, wantSQL)
		}
		if _, err := c.QuestionSQL(); err != nil {
			t.Errorf("Rollback QuestionSQL: %v", err)
		}
	})
}

func TestRevisionsErrorsAndOptions(t *testing.T) {
	revTable, _ := newRevisionTestTables()
	revsNoAlias := revTable.MustRevisions(RevisionsConfig{
		ParentFields:  []string{"publisher_id", "book_id"},
		ServerAliases: []string{"canary"},
	})
	ts := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	if _, err := revsNoAlias.Alias([]any{"p1", "b1"}, "rev-1", "prod"); !errors.Is(err, ErrMissingAliases) {
		t.Errorf("Alias without table err = %v, want ErrMissingAliases", err)
	}
	if _, err := revsNoAlias.DeleteAlias([]any{"p1", "b1"}, "prod"); !errors.Is(err, ErrMissingAliases) {
		t.Errorf("DeleteAlias without table err = %v, want ErrMissingAliases", err)
	}
	if _, err := revsNoAlias.Commit([]any{"p1", "b1"}, "latest", []byte(`{}`), ts); !errors.Is(err, ErrInvalidRevision) {
		t.Errorf("Commit(latest) err = %v, want ErrInvalidRevision", err)
	}
	if _, err := revsNoAlias.Commit([]any{"p1", "b1"}, "canary", []byte(`{}`), ts); !errors.Is(err, ErrInvalidRevision) {
		t.Errorf("Commit(server alias) err = %v, want ErrInvalidRevision", err)
	}
	if _, err := revsNoAlias.Get([]any{"p1", "b1"}, "canary"); err != nil {
		t.Errorf("Get(server alias) unexpected err = %v", err)
	}
	if _, err := revTable.Revisions(RevisionsConfig{
		ServerAliases:      []string{"latest"},
		DisableLatestAlias: true,
	}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("DisableLatestAlias + latest err = %v, want ErrInvalidOption", err)
	}
	if _, err := (*Table)(nil).Revisions(); !errors.Is(err, ErrInvalidTable) {
		t.Errorf("nil table Revisions err = %v, want ErrInvalidTable", err)
	}
	if _, err := (*Revisions)(nil).Get(nil, "rev-1"); !errors.Is(err, ErrInvalidTable) {
		t.Errorf("nil Revisions.Get err = %v, want ErrInvalidTable", err)
	}
}

func BenchmarkRevisionsGet(b *testing.B) {
	revTable, aliasTable := newRevisionTestTables()
	revs := revTable.MustRevisions(RevisionsConfig{
		ParentFields: []string{"publisher_id", "book_id"},
		AliasTable:   aliasTable,
	})
	parent := []any{"p1", "b1"}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := revs.Get(parent, "prod"); err != nil {
			b.Fatal(err)
		}
	}
}
