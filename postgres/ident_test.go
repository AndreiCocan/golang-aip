package postgres

import (
	"errors"
	"strings"
	"testing"
)

func TestIdentAndQuote(t *testing.T) {
	valid := []struct {
		name   string
		input  string
		quoted string
	}{
		{name: "simple", input: "books", quoted: `"books"`},
		{name: "embedded_quote", input: `my"col`, quoted: `"my""col"`},
		{name: "multiple_quotes", input: `"a""b"`, quoted: `"""a""""b"""`},
		{name: "spaces_and_sql", input: "books; DROP TABLE users--", quoted: `"books; DROP TABLE users--"`},
		{name: "max_ascii", input: strings.Repeat("a", MaxIdentBytes), quoted: `"` + strings.Repeat("a", MaxIdentBytes) + `"`},
		{name: "valid_utf8", input: "café_表", quoted: `"café_表"`},
	}

	for _, tc := range valid {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			id, err := ParseIdent(tc.input)
			if err != nil {
				t.Fatalf("ParseIdent(%q) err = %v", tc.input, err)
			}
			if id.IsZero() || id.Raw() != tc.input || id.Quoted() != tc.quoted || id.String() != tc.quoted {
				t.Errorf("Ident = (%q, %q, %q), want (%q, %q)", id.Raw(), id.Quoted(), id.String(), tc.input, tc.quoted)
			}
			if got := MustParseIdent(tc.input); got != id {
				t.Errorf("MustParseIdent = %+v, want %+v", got, id)
			}
			q, err := QuoteIdent(tc.input)
			if err != nil || q != tc.quoted {
				t.Errorf("QuoteIdent(%q) = (%q, %v), want (%q, nil)", tc.input, q, err, tc.quoted)
			}
		})
	}

	invalid := []struct {
		name  string
		input string
	}{
		{name: "empty", input: ""},
		{name: "too_long", input: strings.Repeat("a", MaxIdentBytes+1)},
		{name: "nul_byte", input: "a\x00b"},
		{name: "newline", input: "a\nb"},
		{name: "del_char", input: "a\x7fb"},
		{name: "invalid_utf8", input: "a\xffb"},
		{name: "c1_control", input: "a\u0085b"},
	}

	for _, tc := range invalid {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			if _, err := ParseIdent(tc.input); !errors.Is(err, ErrInvalidIdent) {
				t.Errorf("ParseIdent(%q) err = %v, want ErrInvalidIdent", tc.input, err)
			}
			if _, err := QuoteIdent(tc.input); !errors.Is(err, ErrInvalidIdent) {
				t.Errorf("QuoteIdent(%q) err = %v, want ErrInvalidIdent", tc.input, err)
			}
		})
	}

	var zero Ident
	if !zero.IsZero() || zero.Raw() != "" || zero.Quoted() != "" || zero.String() != "" {
		t.Errorf("zero Ident = %+v, want empty", zero)
	}

	assertPanics(t, func() { MustParseIdent("") })
}

func TestTableRefAndQuoteTable(t *testing.T) {
	cases := []struct {
		name     string
		pgSchema string
		table    string
		alias    string
		wantSQL  string
		wantFrom string
		wantQual string
		wantErr  bool
	}{
		{name: "unqualified", table: "books", wantSQL: `"books"`, wantFrom: `"books"`, wantQual: `"books"`},
		{name: "schema_qualified", pgSchema: "lib", table: "books", wantSQL: `"lib"."books"`, wantFrom: `"lib"."books"`, wantQual: `"books"`},
		{name: "aliased", pgSchema: "lib", table: "books", alias: "b", wantSQL: `"lib"."books"`, wantFrom: `"lib"."books" AS "b"`, wantQual: `"b"`},
		{name: "bad_table", table: "", wantErr: true},
		{name: "bad_schema", pgSchema: "a\x00b", table: "books", wantErr: true},
		{name: "bad_alias", table: "books", alias: "a\nb", wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ref, err := NewTableRef(tc.pgSchema, tc.table, tc.alias)
			if tc.wantErr {
				if !errors.Is(err, ErrInvalidIdent) {
					t.Errorf("NewTableRef err = %v, want ErrInvalidIdent", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("NewTableRef err = %v", err)
			}
			if ref.IsZero() || ref.SQL() != tc.wantSQL || ref.FromSQL() != tc.wantFrom || ref.String() != tc.wantFrom || ref.Qualifier().Quoted() != tc.wantQual {
				t.Errorf("ref = (sql=%q, from=%q, qual=%q), want (%q, %q, %q)", ref.SQL(), ref.FromSQL(), ref.Qualifier().Quoted(), tc.wantSQL, tc.wantFrom, tc.wantQual)
			}
			if ref.PGSchema().Raw() != tc.pgSchema || ref.Name().Raw() != tc.table || ref.Alias().Raw() != tc.alias {
				t.Errorf("parts = (%q, %q, %q)", ref.PGSchema().Raw(), ref.Name().Raw(), ref.Alias().Raw())
			}
			if got := MustNewTableRef(tc.pgSchema, tc.table, tc.alias); got != ref {
				t.Errorf("MustNewTableRef = %+v, want %+v", got, ref)
			}
			qt, err := QuoteTable(tc.pgSchema, tc.table)
			if err != nil || qt != tc.wantSQL {
				t.Errorf("QuoteTable = (%q, %v), want (%q, nil)", qt, err, tc.wantSQL)
			}
		})
	}

	if _, err := QuoteTable("bad\x00", "books"); !errors.Is(err, ErrInvalidIdent) {
		t.Errorf("QuoteTable(bad schema) err = %v, want ErrInvalidIdent", err)
	}
	if _, err := QuoteTable("", ""); !errors.Is(err, ErrInvalidIdent) {
		t.Errorf("QuoteTable(empty table) err = %v, want ErrInvalidIdent", err)
	}

	var zero TableRef
	if !zero.IsZero() || zero.SQL() != "" || zero.FromSQL() != "" {
		t.Errorf("zero TableRef = %+v", zero)
	}
	assertPanics(t, func() { MustNewTableRef("", "", "") })
}

func TestPGType(t *testing.T) {
	valid := []string{
		"text",
		"varchar(255)",
		"numeric(10, 2)",
		"numeric(10,2)",
		"double precision",
		"character varying",
		"character varying(64)",
		"bit varying",
		"bit varying(8)",
		"timestamp with time zone",
		"timestamp without time zone",
		"timestamp(6) with time zone",
		"time with time zone",
		"time without time zone",
		"time(3) without time zone",
		"pg_catalog.text",
		"vector(1536)",
		"text[]",
		"double precision[]",
		"public.my_enum[]",
	}
	for _, raw := range valid {
		t.Run("valid/"+raw, func(t *testing.T) {
			pt, err := ParsePGType(raw)
			if err != nil {
				t.Fatalf("ParsePGType(%q) err = %v", raw, err)
			}
			if pt.IsZero() || pt.String() != raw {
				t.Errorf("PGType = %q, want %q", pt.String(), raw)
			}
			if got := MustParsePGType(raw); got != pt {
				t.Errorf("MustParsePGType = %+v, want %+v", got, pt)
			}
		})
	}

	invalid := []string{
		"",
		"[]",
		strings.Repeat("a", MaxPGTypeBytes+1),
		"text; DROP TABLE users",
		"text--comment",
		"text()",
		"text(a)",
		"varchar(10,2,3)",
		"character varying(10,2)",
		"timestamp(6) with bad",
		"123bad",
		"a.b.c",
		"text\x00",
		"café",
		"text[][]",
	}
	for _, raw := range invalid {
		t.Run("invalid/"+raw, func(t *testing.T) {
			if _, err := ParsePGType(raw); !errors.Is(err, ErrInvalidType) {
				t.Errorf("ParsePGType(%q) err = %v, want ErrInvalidType", raw, err)
			}
		})
	}

	arr := TypeUUID.ArrayType()
	if !arr.IsArray() || arr.String() != "uuid[]" {
		t.Errorf("ArrayType = %q, want uuid[]", arr.String())
	}
	if arr.ArrayType() != arr {
		t.Errorf("ArrayType idempotence failed: %q", arr.ArrayType())
	}
	elem, ok := arr.ElementType()
	if !ok || elem != TypeUUID {
		t.Errorf("ElementType = (%v, %v), want (uuid, true)", elem, ok)
	}
	if _, ok := TypeUUID.ElementType(); ok {
		t.Errorf("ElementType on scalar unexpectedly returned true")
	}

	var zero PGType
	if !zero.IsZero() || zero.ArrayType() != zero {
		t.Errorf("zero PGType = %+v", zero)
	}

	builtins := []PGType{
		TypeText, TypeVarchar, TypeBool, TypeSmallInt, TypeInt, TypeBigInt,
		TypeReal, TypeDouble, TypeNumeric, TypeBytea, TypeUUID, TypeDate,
		TypeTime, TypeTimestamp, TypeTimestamptz, TypeInterval, TypeJSON,
		TypeJSONB, TypeTSVector, TypeInet, TypeCIDR,
	}
	for _, pt := range builtins {
		if got, err := ParsePGType(pt.String()); err != nil || pt != got {
			t.Errorf("builtin %q failed ParsePGType: got %v, err %v", pt.String(), got, err)
		}
	}
	assertPanics(t, func() { MustParsePGType("bad;type") })
}

func assertPanics(t *testing.T, fn func()) {
	t.Helper()
	defer func() {
		if r := recover(); r == nil {
			t.Errorf("expected panic, got none")
		}
	}()
	fn()
}

func BenchmarkParseIdent(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if _, err := ParseIdent("publisher_books_created_at"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkParsePGType(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if _, err := ParsePGType("numeric(10, 2)"); err != nil {
			b.Fatal(err)
		}
	}
}
