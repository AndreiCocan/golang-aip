package postgres

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/etag"
	"github.com/AndreiCocan/golang-aip/fields"
	"github.com/AndreiCocan/golang-aip/resourcename"
)

func newMaskTestFixture() (*Table, *fields.Schema) {
	tbl := MustNewTable(TableConfig{
		Table: "books",
		Columns: []ColumnSpec{
			{FieldPath: "id", Column: "id", Type: TypeText, Behavior: fields.BehaviorIdentifier},
			{FieldPath: "title", Column: "title", Type: TypeText},
			{FieldPath: "author.name", Column: "author_name", Type: TypeText, Nullable: true},
			{FieldPath: "labels", Column: "labels", Kind: KindJSONB, Nullable: true},
			{FieldPath: "secret", Column: "secret", Type: TypeText, Behavior: fields.BehaviorInputOnly},
			{FieldPath: "immutable_code", Column: "immutable_code", Type: TypeText, Behavior: fields.BehaviorImmutable},
			{FieldPath: "updated_at", Column: "updated_at", Type: TypeTimestamptz, Behavior: fields.BehaviorOutputOnly},
			{FieldPath: "etag", Column: "etag", Type: TypeText},
		},
		PrimaryKey: []string{"id"},
	})
	fs := fields.MustNewSchema([]fields.FieldSpec{
		{Name: "id", Kind: fields.KindScalar, Behaviors: fields.BehaviorIdentifier},
		{Name: "title", Kind: fields.KindScalar},
		{Name: "author", Kind: fields.KindMessage, Fields: []fields.FieldSpec{
			{Name: "name", Kind: fields.KindScalar},
		}},
		{Name: "labels", Kind: fields.KindMessage, Fields: []fields.FieldSpec{
			{Name: "env", Kind: fields.KindScalar},
			{Name: "nested", Kind: fields.KindMessage, Fields: []fields.FieldSpec{
				{Name: "region", Kind: fields.KindScalar},
			}},
		}},
		{Name: "secret", Kind: fields.KindScalar, Behaviors: fields.BehaviorInputOnly},
		{Name: "immutable_code", Kind: fields.KindScalar, Behaviors: fields.BehaviorImmutable},
		{Name: "updated_at", Kind: fields.KindScalar, Behaviors: fields.BehaviorOutputOnly},
		{Name: "etag", Kind: fields.KindScalar},
	})
	return tbl, fs
}

func TestMaskSelectAndETagGuard(t *testing.T) {
	tbl, fs := newMaskTestFixture()

	selAll, err := tbl.SelectAll()
	if err != nil {
		t.Fatalf("SelectAll: %v", err)
	}
	if selAll.HasColumn("secret") || !selAll.HasColumn("id") || selAll.ColumnIndex("title") != 1 {
		t.Errorf("SelectAll columns = %q", selAll.Clause.SQL)
	}

	rp, err := fs.ResolveRead(fields.MustParse("title,author"))
	if err != nil {
		t.Fatalf("ResolveRead: %v", err)
	}
	sel, err := tbl.SelectColumns(rp, SelectOptions{
		QualifiedColumns: true,
		AlwaysSelectPK:   true,
		AlwaysSelectETag: true,
	})
	if err != nil {
		t.Fatalf("SelectColumns: %v", err)
	}
	want := `"books"."id", "books"."title", "books"."author_name", "books"."etag"`
	if sel.Clause.SQL != want {
		t.Errorf("SelectColumns SQL = %q, want %q", sel.Clause.SQL, want)
	}

	strongTag := etag.MustNewStrong("v1")
	weakTag := etag.MustNewWeak("v1")

	gStrong, err := tbl.ETagGuard(strongTag, ETagGuardOptions{Offset: 3})
	if err != nil || gStrong.SQL != `"etag" = $3` {
		t.Errorf("ETagGuard(strong) = (%+v, %v)", gStrong, err)
	}
	gWeakStrongMode, err := tbl.ETagGuard(weakTag)
	if err != nil || gWeakStrongMode.SQL != "FALSE" || len(gWeakStrongMode.Args) != 0 {
		t.Errorf("ETagGuard(weak under strong) = (%+v, %v)", gWeakStrongMode, err)
	}
	gWeakMode, err := tbl.ETagGuard(weakTag, ETagGuardOptions{WeakComparison: true})
	if err != nil || gWeakMode.SQL != `"etag" IN ($1, $2)` {
		t.Errorf("ETagGuard(weak under weak) = (%+v, %v)", gWeakMode, err)
	}
	if _, err := tbl.ETagGuard(etag.ETag{}, ETagGuardOptions{RequireETag: true}); !errors.Is(err, ErrMissingValue) || !errors.Is(err, etag.ErrMissingETag) {
		t.Errorf("ETagGuard(missing required) err = %v", err)
	}
}

func TestMaskUpdateSetJSONBAndContiguousArgs(t *testing.T) {
	tbl, fs := newMaskTestFixture()
	v1 := etag.MustNewStrong("v1")
	v2 := etag.MustNewStrong("v2")

	updPlan, err := fs.ResolveUpdate(fields.MustParse("title,labels.env,labels.nested.region"))
	if err != nil {
		t.Fatalf("ResolveUpdate: %v", err)
	}
	res, err := tbl.UpdateSet(updPlan, Values{
		"title":                "Dune",
		"labels.env":           "prod",
		"labels.nested.region": "eu",
	}, UpdateOptions{
		Offset:       2,
		ExpectedETag: v1,
		NewETag:      v2,
		ExtraSetExpr: map[string]string{"updated_at": "now()"},
	})
	if err != nil {
		t.Fatalf("UpdateSet: %v", err)
	}
	if res.IsNoOp() || !res.HasETagGuard() || res.Offset != 2 {
		t.Fatalf("UpdateClause flags = (noop=%v, guard=%v, offset=%d)", res.IsNoOp(), res.HasETagGuard(), res.Offset)
	}
	if !strings.Contains(res.Set.SQL, `CASE WHEN jsonb_typeof("books"."labels") = 'object'`) {
		t.Errorf("expected JSONB non-object root guard in SQL: %s", res.Set.SQL)
	}
	if !strings.Contains(res.Set.SQL, `"updated_at" = now()`) {
		t.Errorf("expected ExtraSetExpr in SQL: %s", res.Set.SQL)
	}

	fullSQL := `UPDATE "books" SET ` + res.Set.SQL + ` WHERE ` + res.ETagGuard.SQL + ` AND "id" = $1`
	fullClause := Clause{SQL: fullSQL, Args: append([]any{"b-1"}, res.Args()...)}
	if _, _, err := fullClause.Question(); err != nil {
		t.Errorf("assembled UPDATE failed Question() check: %v\nSQL: %s", err, fullSQL)
	}
	setAndGuard := Clause{SQL: `UPDATE "books" SET ` + res.Set.SQL + ` WHERE ` + res.ETagGuard.SQL, Args: res.Args()}
	rebound, err := setAndGuard.RebindFrom(res.Offset, 1)
	if err != nil {
		t.Fatalf("RebindFrom: %v", err)
	}
	if _, err := rebound.QuestionSQL(); err != nil {
		t.Errorf("rebound SET+ETagGuard failed QuestionSQL() 1-to-1 check: %v\nSQL: %s", err, rebound.SQL)
	}
	if res.NextOffset != 1+len(fullClause.Args) {
		t.Errorf("NextOffset = %d, want %d", res.NextOffset, 1+len(fullClause.Args))
	}

	noOpPlan, err := fs.ResolveUpdate(fields.MustParse("immutable_code,updated_at"))
	if err != nil {
		t.Fatalf("ResolveUpdate(noop): %v", err)
	}
	noOpRes, err := tbl.UpdateSet(noOpPlan, Values{}, UpdateOptions{ExpectedETag: v1, NewETag: v2})
	if err != nil {
		t.Fatalf("UpdateSet(noop): %v", err)
	}
	if !noOpRes.IsNoOp() || !noOpRes.HasETagGuard() || noOpRes.ETagGuard.SQL != `"etag" = $1` {
		t.Errorf("noOpRes = %+v", noOpRes)
	}

	if _, err := tbl.UpdateSet(updPlan, Values{"title": "x", "labels.env": "a\x00b", "labels.nested.region": "eu"}); !errors.Is(err, ErrInvalidValue) {
		t.Errorf("JSONB NUL value err = %v, want ErrInvalidValue", err)
	}
	if _, err := tbl.UpdateSet(updPlan, Values{"title": "x", "labels.env": "p", "labels.nested.region": "eu"}, UpdateOptions{
		ExtraSetExpr: map[string]string{"updated_at": "now(); DROP TABLE books"},
	}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("unsafe ExtraSetExpr err = %v, want ErrInvalidOption", err)
	}
}

func TestMaskUpsert(t *testing.T) {
	tbl, fs := newMaskTestFixture()
	createPlan, err := fs.ResolveCreate()
	if err != nil {
		t.Fatalf("ResolveCreate: %v", err)
	}
	updatePlan, err := fs.ResolveUpdate(fields.MustParse("title"))
	if err != nil {
		t.Fatalf("ResolveUpdate: %v", err)
	}
	retPlan, err := fs.ResolveRead(fields.MustParse("id,title,etag"))
	if err != nil {
		t.Fatalf("ResolveRead: %v", err)
	}

	v1 := etag.MustNewStrong("v1")
	v2 := etag.MustNewStrong("v2")
	vals := ValueFunc(func(fp string) (any, bool, error) {
		m := map[string]any{
			"title":          "Dune",
			"author.name":    "Frank",
			"labels":         []byte(`{}`),
			"secret":         "s",
			"immutable_code": "C1",
		}
		v, ok := m[fp]
		return v, ok, nil
	})

	res, err := tbl.Upsert(createPlan, updatePlan, vals, UpsertOptions{
		InsertSet:     map[string]any{"id": "b-1"},
		InsertSetExpr: map[string]string{"updated_at": "now()"},
		ExtraSetExpr:  map[string]string{"updated_at": "now()"},
		ExpectedETag:  v1,
		NewETag:       v2,
		Returning:     retPlan,
	})
	if err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	if res.ConflictNoOp || len(res.ConflictColumns) != 1 || len(res.ReturningColumns) != 3 {
		t.Errorf("Upsert metadata = %+v", res)
	}
	if _, err := res.Clause.QuestionSQL(); err != nil {
		t.Errorf("Upsert Clause QuestionSQL err = %v", err)
	}
	if !strings.Contains(res.Clause.SQL, `ON CONFLICT ("id") DO UPDATE SET`) || !strings.Contains(res.Clause.SQL, `RETURNING "id", "title", "etag"`) {
		t.Errorf("unexpected Upsert SQL: %s", res.Clause.SQL)
	}

	noOpUpd, _ := fs.ResolveUpdate(fields.MustParse("immutable_code"))
	noOpRes, err := tbl.Upsert(createPlan, noOpUpd, vals, UpsertOptions{
		InsertSet: map[string]any{"id": "b-1"},
	})
	if err != nil {
		t.Fatalf("Upsert(no-op conflict): %v", err)
	}
	if !noOpRes.ConflictNoOp || !strings.Contains(noOpRes.Clause.SQL, `ON CONFLICT ("id") DO NOTHING`) {
		t.Errorf("noOp Upsert = (%v, %s)", noOpRes.ConflictNoOp, noOpRes.Clause.SQL)
	}
	if diff := cmp.Diff([]string{"id"}, []string{noOpRes.ConflictColumns[0].FieldPath()}); diff != "" {
		t.Errorf("ConflictColumns diff: %s", diff)
	}

	if _, err := tbl.ETagGuard(etag.ETag{}, ETagGuardOptions{RequireETag: true}); !errors.Is(err, ErrMissingETag) || !errors.Is(err, ErrMissingValue) || !errors.Is(err, etag.ErrMissingETag) {
		t.Errorf("ETagGuard(RequireETag, zero) err = %v, want ErrMissingETag + ErrMissingValue + etag.ErrMissingETag", err)
	}
	if _, err := tbl.Upsert(createPlan, updatePlan, vals, UpsertOptions{
		InsertSet:   map[string]any{"id": "b-1"},
		RequireETag: true,
	}); !errors.Is(err, ErrMissingETag) || !errors.Is(err, ErrMissingValue) || !errors.Is(err, etag.ErrMissingETag) {
		t.Errorf("Upsert(RequireETag, zero) err = %v, want ErrMissingETag + ErrMissingValue + etag.ErrMissingETag", err)
	}
}

func TestMaskResourceNameWriteStripping(t *testing.T) {
	pat := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	tbl := MustNewTable(TableConfig{
		Table: "books",
		Columns: []ColumnSpec{
			{FieldPath: "publisher_id", Column: "publisher_id", Type: TypeText, Behavior: fields.BehaviorIdentifier},
			{FieldPath: "book_id", Column: "book_id", Type: TypeText, Behavior: fields.BehaviorIdentifier},
			{FieldPath: "title", Column: "title", Type: TypeText},
		},
		PrimaryKey: []string{"publisher_id", "book_id"},
		ResourceNames: []ResourceName{
			{
				FieldPath: "name",
				Pattern:   pat,
				Columns:   map[string]string{"publisher": "publisher_id", "book": "book_id"},
			},
		},
	})
	fs := fields.MustNewSchema([]fields.FieldSpec{
		{Name: "name", Kind: fields.KindScalar},
		{Name: "title", Kind: fields.KindScalar},
	})

	updPlan, err := fs.ResolveUpdate(fields.MustParse("name,title"))
	if err != nil {
		t.Fatalf("ResolveUpdate: %v", err)
	}
	updRes, err := tbl.UpdateSet(updPlan, Values{"title": "Dune"})
	if err != nil {
		t.Fatalf("UpdateSet with mapped ResourceName failed: %v", err)
	}
	if updRes.Set.SQL != `"title" = $1` {
		t.Errorf("UpdateSet SQL = %q, want %q", updRes.Set.SQL, `"title" = $1`)
	}

	createPlan, err := fs.ResolveCreate()
	if err != nil {
		t.Fatalf("ResolveCreate: %v", err)
	}
	upsRes, err := tbl.Upsert(createPlan, updPlan, Values{"title": "Dune"}, UpsertOptions{
		InsertSet: map[string]any{"publisher_id": "p1", "book_id": "b1"},
	})
	if err != nil {
		t.Fatalf("Upsert with mapped ResourceName failed: %v", err)
	}
	wantUpsert := `INSERT INTO "books" ("publisher_id", "book_id", "title") VALUES ($1, $2, $3) ON CONFLICT ("publisher_id", "book_id") DO UPDATE SET "title" = $4`
	if upsRes.Clause.SQL != wantUpsert {
		t.Errorf("Upsert SQL = %q\nwant  %q", upsRes.Clause.SQL, wantUpsert)
	}
}

func BenchmarkMaskUpdateSet(b *testing.B) {
	tbl, fs := newMaskTestFixture()
	updPlan, err := fs.ResolveUpdate(fields.MustParse("title,labels.env,labels.nested.region"))
	if err != nil {
		b.Fatal(err)
	}
	vals := Values{
		"title":                "Dune",
		"labels.env":           "prod",
		"labels.nested.region": "eu",
	}
	v1 := etag.MustNewStrong("v1")
	v2 := etag.MustNewStrong("v2")
	b.ReportAllocs()
	for b.Loop() {
		if _, err := tbl.UpdateSet(updPlan, vals, UpdateOptions{
			Offset:       2,
			ExpectedETag: v1,
			NewETag:      v2,
		}); err != nil {
			b.Fatal(err)
		}
	}
}
