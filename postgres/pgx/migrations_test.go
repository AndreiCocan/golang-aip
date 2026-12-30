package aippgx

import (
	"errors"
	"io/fs"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/postgres"
)

func TestEmbeddedMigrationsMatchGeneratedSQL(t *testing.T) {
	idemBytes, err := fs.ReadFile(Migrations, "migrations/001_idempotency.sql")
	if err != nil {
		t.Fatalf("ReadFile(001_idempotency.sql) err = %v", err)
	}
	idemGen, err := IdempotencyMigrationSQL()
	if err != nil {
		t.Fatalf("IdempotencyMigrationSQL() err = %v", err)
	}
	if diff := cmp.Diff(strings.TrimSpace(string(idemBytes)), strings.TrimSpace(idemGen)); diff != "" {
		t.Errorf("001_idempotency.sql mismatch (-embedded +generated):\n%s", diff)
	}

	lroBytes, err := fs.ReadFile(Migrations, "migrations/002_lro.sql")
	if err != nil {
		t.Fatalf("ReadFile(002_lro.sql) err = %v", err)
	}
	lroGen, err := LROMigrationSQL()
	if err != nil {
		t.Fatalf("LROMigrationSQL() err = %v", err)
	}
	if diff := cmp.Diff(strings.TrimSpace(string(lroBytes)), strings.TrimSpace(lroGen)); diff != "" {
		t.Errorf("002_lro.sql mismatch (-embedded +generated):\n%s", diff)
	}
}

func TestMigrationSQLCustomTablesAndBoundedIdents(t *testing.T) {
	maxASCIIA := strings.Repeat("a", postgres.MaxIdentBytes-1) + "1"
	maxASCIIB := strings.Repeat("a", postgres.MaxIdentBytes-1) + "2"
	maxUTF8 := strings.Repeat("é", 31) + "a"

	cases := []struct {
		name     string
		pgSchema string
		table    string
	}{
		{name: "custom_schema", pgSchema: "app", table: "custom_ops"},
		{name: "quoted_special_chars", pgSchema: `my"schema`, table: `my"table 1`},
		{name: "max_ascii_63_a", pgSchema: "app", table: maxASCIIA},
		{name: "max_ascii_63_b", pgSchema: "app", table: maxASCIIB},
		{name: "max_utf8_63", pgSchema: "app", table: maxUTF8},
	}

	idemIdxByCase := make(map[string][]string)
	lroIdxByCase := make(map[string][]string)

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ref := postgres.MustNewTableRef(tc.pgSchema, tc.table, "")

			idemSQL, err := IdempotencyMigrationSQL(StoreConfig{Table: ref})
			if err != nil {
				t.Fatalf("IdempotencyMigrationSQL() err = %v", err)
			}
			if !strings.Contains(idemSQL, "CREATE TABLE IF NOT EXISTS "+ref.SQL()) {
				t.Errorf("IdempotencyMigrationSQL missing quoted table %s", ref.SQL())
			}
			idemIdxs := extractIndexNames(t, idemSQL)
			if len(idemIdxs) != 2 {
				t.Fatalf("IdempotencyMigrationSQL index count = %d, want 2", len(idemIdxs))
			}
			assertValidDistinctIdents(t, idemIdxs)
			idemIdxByCase[tc.name] = idemIdxs

			lroSQL, err := LROMigrationSQL(StoreConfig{Table: ref})
			if err != nil {
				t.Fatalf("LROMigrationSQL() err = %v", err)
			}
			if !strings.Contains(lroSQL, "CREATE TABLE IF NOT EXISTS "+ref.SQL()) {
				t.Errorf("LROMigrationSQL missing quoted table %s", ref.SQL())
			}
			lroIdxs := extractIndexNames(t, lroSQL)
			if len(lroIdxs) != 4 {
				t.Fatalf("LROMigrationSQL index count = %d, want 4", len(lroIdxs))
			}
			assertValidDistinctIdents(t, lroIdxs)
			lroIdxByCase[tc.name] = lroIdxs
		})
	}

	if cmp.Equal(idemIdxByCase["max_ascii_63_a"], idemIdxByCase["max_ascii_63_b"]) {
		t.Errorf("distinct 63-byte tables produced colliding idempotency index names: %v", idemIdxByCase["max_ascii_63_a"])
	}
	if cmp.Equal(lroIdxByCase["max_ascii_63_a"], lroIdxByCase["max_ascii_63_b"]) {
		t.Errorf("distinct 63-byte tables produced colliding LRO index names: %v", lroIdxByCase["max_ascii_63_a"])
	}
}

func TestMigrationSQLConfigValidation(t *testing.T) {
	aliased := postgres.MustNewTableRef("app", "ops", "o")

	invalidCfgs := [][]StoreConfig{
		{{Table: aliased}},
		{{Domain: &aipstatus.Domain{}}},
		{{}, {}},
	}
	for _, cfgs := range invalidCfgs {
		if _, err := IdempotencyMigrationSQL(cfgs...); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("IdempotencyMigrationSQL(%+v) err = %v, want ErrInvalidOption", cfgs, err)
		}
		if _, err := LROMigrationSQL(cfgs...); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("LROMigrationSQL(%+v) err = %v, want ErrInvalidOption", cfgs, err)
		}
	}

	if ddl, err := IdempotencyMigrationSQL(StoreConfig{}); err != nil || !strings.Contains(ddl, DefaultIdempotencyTable) {
		t.Errorf("IdempotencyMigrationSQL(zero cfg) = (%q, %v)", ddl, err)
	}
	if ddl, err := LROMigrationSQL(StoreConfig{}); err != nil || !strings.Contains(ddl, DefaultLROTable) {
		t.Errorf("LROMigrationSQL(zero cfg) = (%q, %v)", ddl, err)
	}
}

func extractIndexNames(t *testing.T, ddl string) []string {
	t.Helper()
	const prefix = "CREATE INDEX IF NOT EXISTS "
	var out []string
	for line := range strings.SplitSeq(ddl, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), prefix)
		if !ok {
			continue
		}
		rest = strings.TrimSpace(rest)
		if len(rest) < 2 || rest[0] != '"' || rest[len(rest)-1] != '"' {
			t.Fatalf("expected double-quoted index identifier, got %q", rest)
		}
		unquoted := strings.ReplaceAll(rest[1:len(rest)-1], `""`, `"`)
		out = append(out, unquoted)
	}
	return out
}

func assertValidDistinctIdents(t *testing.T, idents []string) {
	t.Helper()
	seen := make(map[string]struct{}, len(idents))
	for _, id := range idents {
		if !utf8.ValidString(id) {
			t.Errorf("index identifier %q is not valid UTF-8", id)
		}
		if len(id) > postgres.MaxIdentBytes {
			t.Errorf("index identifier %q length %d exceeds %d bytes", id, len(id), postgres.MaxIdentBytes)
		}
		if _, err := postgres.ParseIdent(id); err != nil {
			t.Errorf("postgres.ParseIdent(%q) err = %v", id, err)
		}
		if _, dup := seen[id]; dup {
			t.Errorf("duplicate index identifier %q", id)
		}
		seen[id] = struct{}{}
	}
}
