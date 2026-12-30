package ordering

import (
	"errors"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

func TestValueType(t *testing.T) {
	tests := []struct {
		vt        ValueType
		wantValid bool
		wantStr   string
	}{
		{vt: TypeUnspecified, wantValid: false, wantStr: "UNSPECIFIED"},
		{vt: TypeString, wantValid: true, wantStr: "STRING"},
		{vt: TypeInt64, wantValid: true, wantStr: "INT64"},
		{vt: TypeUint64, wantValid: true, wantStr: "UINT64"},
		{vt: TypeFloat64, wantValid: true, wantStr: "FLOAT64"},
		{vt: TypeBool, wantValid: true, wantStr: "BOOL"},
		{vt: TypeTimestamp, wantValid: true, wantStr: "TIMESTAMP"},
		{vt: TypeDuration, wantValid: true, wantStr: "DURATION"},
		{vt: TypeEnum, wantValid: true, wantStr: "ENUM"},
		{vt: TypeBytes, wantValid: true, wantStr: "BYTES"},
		{vt: TypeCustom, wantValid: true, wantStr: "CUSTOM"},
		{vt: ValueType(99), wantValid: false, wantStr: "VALUE_TYPE(99)"},
	}
	for _, tc := range tests {
		if got := tc.vt.Valid(); got != tc.wantValid {
			t.Errorf("ValueType(%d).Valid() = %v, want %v", tc.vt, got, tc.wantValid)
		}
		if got := tc.vt.String(); got != tc.wantStr {
			t.Errorf("ValueType(%d).String() = %q, want %q", tc.vt, got, tc.wantStr)
		}
	}
}

func TestPathsAndOptionalTypes(t *testing.T) {
	if got := Paths(); got != nil {
		t.Errorf("Paths() = %v, want nil", got)
	}
	specs := Paths("create_time", "author.name", "id")
	want := []FieldSpec{
		{Path: "create_time"},
		{Path: "author.name"},
		{Path: "id"},
	}
	if diff := cmp.Diff(want, specs); diff != "" {
		t.Errorf("Paths mismatch (-want +got):\n%s", diff)
	}

	s, err := NewSchema(SchemaConfig{
		Fields:       specs,
		DefaultOrder: "create_time desc",
		TieBreaker:   "id",
	})
	if err != nil {
		t.Fatalf("NewSchema(Paths) unexpected error: %v", err)
	}
	f, ok := s.Lookup("create_time")
	if !ok || f.Type() != TypeUnspecified {
		t.Errorf("Lookup(create_time) = (%v, %v), want TypeUnspecified", f, ok)
	}
	plan := s.MustParse("author.name desc")
	if plan.String() != "author.name desc, id" {
		t.Errorf("plan.String() = %q, want %q", plan.String(), "author.name desc, id")
	}
}

func TestNewSchemaErrors(t *testing.T) {
	tests := []struct {
		name    string
		cfg     SchemaConfig
		wantErr error
	}{
		{
			name:    "empty fields",
			cfg:     SchemaConfig{},
			wantErr: ErrInvalidSchema,
		},
		{
			name:    "empty path",
			cfg:     SchemaConfig{Fields: []FieldSpec{{Path: "", Type: TypeString}}},
			wantErr: ErrInvalidSchema,
		},
		{
			name:    "invalid utf8 path",
			cfg:     SchemaConfig{Fields: []FieldSpec{{Path: "a\xff", Type: TypeString}}},
			wantErr: ErrInvalidSchema,
		},
		{
			name:    "invalid path syntax",
			cfg:     SchemaConfig{Fields: []FieldSpec{{Path: "a..b", Type: TypeString}}},
			wantErr: ErrInvalidSchema,
		},
		{
			name:    "invalid path with spaces",
			cfg:     SchemaConfig{Fields: []FieldSpec{{Path: "a desc", Type: TypeString}}},
			wantErr: ErrInvalidSchema,
		},
		{
			name:    "duplicate path",
			cfg:     SchemaConfig{Fields: []FieldSpec{{Path: "id", Type: TypeString}, {Path: "id", Type: TypeInt64}}},
			wantErr: ErrInvalidSchema,
		},
		{
			name: "multi-segment path with DisableTraversal",
			cfg: SchemaConfig{
				Fields:           []FieldSpec{{Path: "author.name", Type: TypeString}},
				DisableTraversal: true,
			},
			wantErr: ErrInvalidSchema,
		},
		{
			name:    "undefined value type",
			cfg:     SchemaConfig{Fields: []FieldSpec{{Path: "id", Type: ValueType(99)}}},
			wantErr: ErrInvalidSchema,
		},
		{
			name:    "unspecified type with enum values",
			cfg:     SchemaConfig{Fields: []FieldSpec{{Path: "status", EnumValues: []string{"A"}}}},
			wantErr: ErrInvalidSchema,
		},
		{
			name:    "unspecified type with custom comparator",
			cfg:     SchemaConfig{Fields: []FieldSpec{{Path: "custom", Compare: func(_, _ Value) int { return 0 }}}},
			wantErr: ErrInvalidSchema,
		},
		{
			name:    "invalid nulls order",
			cfg:     SchemaConfig{Fields: []FieldSpec{{Path: "id", Type: TypeString, Nulls: NullsOrder(9)}}},
			wantErr: ErrInvalidSchema,
		},
		{
			name:    "enum without values",
			cfg:     SchemaConfig{Fields: []FieldSpec{{Path: "status", Type: TypeEnum}}},
			wantErr: ErrInvalidSchema,
		},
		{
			name:    "enum with empty value",
			cfg:     SchemaConfig{Fields: []FieldSpec{{Path: "status", Type: TypeEnum, EnumValues: []string{"ACTIVE", ""}}}},
			wantErr: ErrInvalidSchema,
		},
		{
			name:    "enum with invalid utf8 value",
			cfg:     SchemaConfig{Fields: []FieldSpec{{Path: "status", Type: TypeEnum, EnumValues: []string{"\xff"}}}},
			wantErr: ErrInvalidSchema,
		},
		{
			name:    "enum with duplicate value",
			cfg:     SchemaConfig{Fields: []FieldSpec{{Path: "status", Type: TypeEnum, EnumValues: []string{"A", "A"}}}},
			wantErr: ErrInvalidSchema,
		},
		{
			name:    "non-enum with enum values",
			cfg:     SchemaConfig{Fields: []FieldSpec{{Path: "name", Type: TypeString, EnumValues: []string{"A"}}}},
			wantErr: ErrInvalidSchema,
		},
		{
			name: "camelCase collision with canonical field",
			cfg: SchemaConfig{
				Fields: []FieldSpec{
					{Path: "create_time", Type: TypeTimestamp},
					{Path: "createTime", Type: TypeTimestamp},
				},
				CamelCaseAliases: true,
			},
			wantErr: ErrInvalidSchema,
		},
		{
			name: "camelCase collision between two snake fields",
			cfg: SchemaConfig{
				Fields: []FieldSpec{
					{Path: "a_b", Type: TypeString},
					{Path: "a__b", Type: TypeString},
				},
				CamelCaseAliases: true,
			},
			wantErr: ErrInvalidSchema,
		},
		{
			name: "camelCase collision on dotted path",
			cfg: SchemaConfig{
				Fields: []FieldSpec{
					{Path: "book_author.first_name", Type: TypeString},
					{Path: "bookAuthor.first_name", Type: TypeString},
				},
				CamelCaseAliases: true,
			},
			wantErr: ErrInvalidSchema,
		},
		{
			name: "default order whitespace only",
			cfg: SchemaConfig{
				Fields:       []FieldSpec{{Path: "id", Type: TypeString}},
				DefaultOrder: "   ",
			},
			wantErr: ErrInvalidSchema,
		},
		{
			name: "default order explicit asc rejected by strict syntax",
			cfg: SchemaConfig{
				Fields:       []FieldSpec{{Path: "id", Type: TypeString}},
				DefaultOrder: "id asc",
			},
			wantErr: ErrInvalidSchema,
		},
		{
			name: "default order unknown field",
			cfg: SchemaConfig{
				Fields:       []FieldSpec{{Path: "id", Type: TypeString}},
				DefaultOrder: "missing",
			},
			wantErr: ErrInvalidSchema,
		},
		{
			name: "default order alias duplicate",
			cfg: SchemaConfig{
				Fields:           []FieldSpec{{Path: "create_time", Type: TypeTimestamp}},
				CamelCaseAliases: true,
				DefaultOrder:     "create_time, createTime",
			},
			wantErr: ErrInvalidSchema,
		},
		{
			name: "tie-breaker whitespace only",
			cfg: SchemaConfig{
				Fields:     []FieldSpec{{Path: "id", Type: TypeString}},
				TieBreaker: "   ",
			},
			wantErr: ErrInvalidSchema,
		},
		{
			name: "tie-breaker unknown field",
			cfg: SchemaConfig{
				Fields:     []FieldSpec{{Path: "id", Type: TypeString}},
				TieBreaker: "unknown",
			},
			wantErr: ErrInvalidSchema,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewSchema(tc.cfg)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("NewSchema() err = %v, want %v", err, tc.wantErr)
			}
			if _, ok := errors.AsType[*aipstatus.Error](err); ok {
				t.Errorf("NewSchema error must not be *aipstatus.Error")
			}
		})
	}
}

func TestSchemaAccessorsAndNilSafety(t *testing.T) {
	var nilSchema *Schema
	if _, ok := nilSchema.Lookup("id"); ok {
		t.Errorf("nil Schema.Lookup = true, want false")
	}
	if got := slices.Collect(nilSchema.Fields()); len(got) != 0 {
		t.Errorf("nil Schema.Fields() = %v, want empty", got)
	}
	if !nilSchema.DefaultOrder().IsEmpty() || !nilSchema.TieBreaker().IsEmpty() {
		t.Errorf("nil Schema orders should be empty")
	}
	if nilSchema.CamelCaseAliases() || nilSchema.TraversalEnabled() || nilSchema.CrossParentAllowed() {
		t.Errorf("nil Schema booleans should all be false")
	}
	if _, err := nilSchema.Resolve(Order{}); !errors.Is(err, ErrInvalidSchema) {
		t.Errorf("nil Schema.Resolve err = %v, want ErrInvalidSchema", err)
	}
	if _, err := nilSchema.Parse(""); !errors.Is(err, ErrInvalidSchema) {
		t.Errorf("nil Schema.Parse err = %v, want ErrInvalidSchema", err)
	}

	var nilField *Field
	if nilField.Path() != "" || nilField.Len() != 0 || nilField.Type() != TypeUnspecified || nilField.Nulls() != NullsDefault || nilField.HasCustomComparator() {
		t.Errorf("unexpected nil Field values")
	}
	if _, ok := nilField.Segment(0); ok {
		t.Errorf("nil Field.Segment(0) = true, want false")
	}
	if got := slices.Collect(nilField.Segments()); len(got) != 0 {
		t.Errorf("nil Field.Segments() = %v, want empty", got)
	}
	if got := slices.Collect(nilField.EnumValues()); len(got) != 0 {
		t.Errorf("nil Field.EnumValues() = %v, want empty", got)
	}
	if _, ok := nilField.EnumIndex("A"); ok {
		t.Errorf("nil Field.EnumIndex = true, want false")
	}

	var nilPlan *Plan
	if !nilPlan.IsEmpty() || nilPlan.Len() != 0 || nilPlan.Schema() != nil || !nilPlan.Requested().IsEmpty() ||
		nilPlan.UsedDefault() || nilPlan.HasTieBreaker() || nilPlan.BestEffort() || nilPlan.String() != "" {
		t.Errorf("unexpected nil Plan values")
	}
	if _, ok := nilPlan.Clause(0); ok {
		t.Errorf("nil Plan.Clause(0) = true, want false")
	}
	if got := slices.Collect(nilPlan.Clauses()); len(got) != 0 {
		t.Errorf("nil Plan.Clauses() = %v, want empty", got)
	}

	var zeroClause Clause
	if zeroClause.Path() != "" || zeroClause.Len() != 0 || zeroClause.Direction() != Asc ||
		zeroClause.IsDesc() || zeroClause.Nulls() != NullsDefault || zeroClause.EffectiveNulls() != NullsLast ||
		zeroClause.Field() != nil || zeroClause.IsTieBreaker() || zeroClause.String() != "" {
		t.Errorf("unexpected zero Clause state")
	}

	enumInput := []string{"LOW", "MEDIUM", "HIGH"}
	schema := MustNewSchema(SchemaConfig{
		Fields: []FieldSpec{
			{Path: "create_time", Type: TypeTimestamp, Nulls: NullsLast},
			{Path: "priority", Type: TypeEnum, EnumValues: enumInput},
			{Path: "book_author.first_name", Type: TypeString},
			{Path: "a.b.c.d.e", Type: TypeInt64},
			{Path: "custom", Type: TypeCustom, Compare: func(_, _ Value) int { return 0 }},
			{Path: "id", Type: TypeString},
		},
		CamelCaseAliases: true,
		DefaultOrder:     "createTime desc",
		TieBreaker:       "id",
		AllowCrossParent: true,
	})
	enumInput[0] = "MUTATED"

	if !schema.CamelCaseAliases() || !schema.TraversalEnabled() || !schema.CrossParentAllowed() {
		t.Errorf("unexpected schema flags")
	}
	if got := schema.DefaultOrder().String(); got != "create_time desc" {
		t.Errorf("DefaultOrder() = %q, want %q", got, "create_time desc")
	}
	if got := schema.TieBreaker().String(); got != "id" {
		t.Errorf("TieBreaker() = %q, want %q", got, "id")
	}

	f, ok := schema.Lookup("priority")
	if !ok {
		t.Fatalf("Lookup(priority) = false")
	}
	if diff := cmp.Diff([]string{"LOW", "MEDIUM", "HIGH"}, slices.Collect(f.EnumValues())); diff != "" {
		t.Errorf("EnumValues() mismatch (-want +got):\n%s", diff)
	}
	if idx, ok := f.EnumIndex("HIGH"); !ok || idx != 2 {
		t.Errorf("EnumIndex(HIGH) = (%d, %v), want (2, true)", idx, ok)
	}
	if _, ok := f.EnumIndex("UNKNOWN"); ok {
		t.Errorf("EnumIndex(UNKNOWN) = true, want false")
	}

	for _, alias := range []string{"book_author.first_name", "bookAuthor.firstName", "book_author.firstName", "bookAuthor.first_name"} {
		gotField, ok := schema.Lookup(alias)
		if !ok || gotField.Path() != "book_author.first_name" {
			t.Errorf("Lookup(%q) = (%q, %v), want (book_author.first_name, true)", alias, gotField.Path(), ok)
		}
	}
	if _, ok := schema.Lookup("book__author.first_name"); ok {
		t.Errorf("Lookup(book__author.first_name) = true, want false")
	}

	deepField, ok := schema.Lookup("a.b.c.d.e")
	if !ok {
		t.Fatalf("Lookup(a.b.c.d.e) = false")
	}
	if diff := cmp.Diff([]string{"a", "b", "c", "d", "e"}, slices.Collect(deepField.Segments())); diff != "" {
		t.Errorf("deepField.Segments() mismatch (-want +got):\n%s", diff)
	}
	if seg, ok := deepField.Segment(4); !ok || seg != "e" {
		t.Errorf("deepField.Segment(4) = (%q, %v), want (e, true)", seg, ok)
	}

	customField, _ := schema.Lookup("custom")
	if !customField.HasCustomComparator() {
		t.Errorf("custom.HasCustomComparator() = false, want true")
	}
	if f.HasCustomComparator() {
		t.Errorf("priority.HasCustomComparator() = true, want false")
	}
}

func TestSchemaResolveAndParse(t *testing.T) {
	schema := MustNewSchema(SchemaConfig{
		Fields: []FieldSpec{
			{Path: "create_time", Type: TypeTimestamp, Nulls: NullsDefault},
			{Path: "priority", Type: TypeInt64, Nulls: NullsFirst},
			{Path: "author.name", Type: TypeString, Nulls: NullsLast},
			{Path: "f1", Type: TypeInt64},
			{Path: "f2", Type: TypeInt64},
			{Path: "f3", Type: TypeInt64},
			{Path: "f4", Type: TypeInt64},
			{Path: "f5", Type: TypeInt64},
			{Path: "f6", Type: TypeInt64},
			{Path: "id", Type: TypeString},
		},
		CamelCaseAliases: true,
		DefaultOrder:     "create_time desc",
		TieBreaker:       "id",
	})

	t.Run("empty input applies default and tie-breaker", func(t *testing.T) {
		plan, err := schema.Parse("")
		if err != nil {
			t.Fatalf("Parse('') unexpected error: %v", err)
		}
		if plan.IsEmpty() || plan.Len() != 2 {
			t.Fatalf("Len() = %d, want 2", plan.Len())
		}
		if plan.String() != "create_time desc, id" {
			t.Errorf("String() = %q, want %q", plan.String(), "create_time desc, id")
		}
		if !plan.UsedDefault() || !plan.HasTieBreaker() || plan.BestEffort() {
			t.Errorf("flags: usedDefault=%v hasTieBreaker=%v bestEffort=%v", plan.UsedDefault(), plan.HasTieBreaker(), plan.BestEffort())
		}
		if !plan.Requested().IsEmpty() {
			t.Errorf("Requested() = %q, want empty", plan.Requested().String())
		}
		if plan.Schema() != schema {
			t.Errorf("Schema() mismatch")
		}
		c0, _ := plan.Clause(0)
		c1, _ := plan.Clause(1)
		if c0.IsTieBreaker() || !c1.IsTieBreaker() {
			t.Errorf("IsTieBreaker flags: c0=%v c1=%v, want false, true", c0.IsTieBreaker(), c1.IsTieBreaker())
		}
		if c0.EffectiveNulls() != NullsFirst {
			t.Errorf("c0.EffectiveNulls() = %v, want FIRST", c0.EffectiveNulls())
		}
		if c1.EffectiveNulls() != NullsLast {
			t.Errorf("c1.EffectiveNulls() = %v, want LAST", c1.EffectiveNulls())
		}
	})

	t.Run("camelCase canonicalization and tie-breaker deduplication", func(t *testing.T) {
		plan, err := schema.Parse("createTime asc, id desc", ResolveOptions{Parse: ParseOptions{AllowExplicitAsc: true}})
		if err != nil {
			t.Fatalf("Parse unexpected error: %v", err)
		}
		if plan.String() != "create_time, id desc" {
			t.Errorf("String() = %q, want %q", plan.String(), "create_time, id desc")
		}
		if plan.UsedDefault() || plan.HasTieBreaker() {
			t.Errorf("UsedDefault=%v HasTieBreaker=%v, want false, false", plan.UsedDefault(), plan.HasTieBreaker())
		}
		if plan.Requested().String() != "createTime, id desc" {
			t.Errorf("Requested() = %q, want %q", plan.Requested().String(), "createTime, id desc")
		}
	})

	t.Run("post-canonicalization duplicate detection", func(t *testing.T) {
		_, err := schema.Parse("create_time, createTime desc", ResolveOptions{Field: "order_by"})
		assertStatusError(t, err, ErrDuplicateField, ReasonDuplicateField, "", "order_by")
	})

	t.Run("ResolveOptions Field and ErrorDomain propagate to Parse phase", func(t *testing.T) {
		_, err := schema.Parse("create_time asc", ResolveOptions{Field: "order_by", ErrorDomain: "example.com/books"})
		assertStatusError(t, err, ErrInvalidSyntax, ReasonInvalidSyntax, "example.com/books", "order_by")
	})

	t.Run("wildcard parent rejects non-empty order by default", func(t *testing.T) {
		_, err := schema.Parse("priority desc", ResolveOptions{WildcardParent: true, Field: "order_by"})
		assertStatusError(t, err, ErrCrossParentNotAllowed, ReasonCrossParentNotAllowed, "", "order_by")
	})

	t.Run("wildcard parent allows empty order as best effort", func(t *testing.T) {
		plan, err := schema.Parse("", ResolveOptions{WildcardParent: true})
		if err != nil {
			t.Fatalf("Parse empty with wildcard parent unexpected error: %v", err)
		}
		if !plan.BestEffort() || !plan.UsedDefault() || !plan.HasTieBreaker() {
			t.Errorf("flags: bestEffort=%v usedDefault=%v hasTieBreaker=%v", plan.BestEffort(), plan.UsedDefault(), plan.HasTieBreaker())
		}
		if plan.String() != "create_time desc, id" {
			t.Errorf("String() = %q, want %q", plan.String(), "create_time desc, id")
		}
	})

	t.Run("wildcard parent allowed via Resolve option", func(t *testing.T) {
		plan, err := schema.Parse("priority desc", ResolveOptions{WildcardParent: true, AllowCrossParent: true})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !plan.BestEffort() || plan.UsedDefault() || !plan.HasTieBreaker() {
			t.Errorf("flags: bestEffort=%v usedDefault=%v hasTieBreaker=%v", plan.BestEffort(), plan.UsedDefault(), plan.HasTieBreaker())
		}
		if plan.String() != "priority desc, id" {
			t.Errorf("String() = %q, want %q", plan.String(), "priority desc, id")
		}
	})

	t.Run("wildcard parent allowed via SchemaConfig", func(t *testing.T) {
		crossSchema := MustNewSchema(SchemaConfig{
			Fields:           []FieldSpec{{Path: "id", Type: TypeString}},
			AllowCrossParent: true,
		})
		plan, err := crossSchema.Parse("id desc", ResolveOptions{WildcardParent: true})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !plan.BestEffort() {
			t.Errorf("BestEffort() = false, want true")
		}
		nonWildcard, err := crossSchema.Parse("id desc")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if nonWildcard.BestEffort() {
			t.Errorf("BestEffort() without WildcardParent = true, want false")
		}
	})

	t.Run("unknown field error", func(t *testing.T) {
		_, err := schema.Parse("unknown_field", ResolveOptions{Field: "order_by", ErrorDomain: "example.com/api"})
		assertStatusError(t, err, ErrUnknownField, ReasonUnknownField, "example.com/api", "order_by")
	})

	t.Run("overflow clauses beyond inline cap", func(t *testing.T) {
		plan := schema.MustParse("f1, f2 desc, f3, f4, f5 desc, f6")
		if plan.Len() != 7 {
			t.Fatalf("Len() = %d, want 7", plan.Len())
		}
		got := make([]string, 0, plan.Len())
		for c := range plan.Clauses() {
			got = append(got, c.String())
		}
		want := []string{"f1", "f2 desc", "f3", "f4", "f5 desc", "f6", "id"}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("Clauses() mismatch (-want +got):\n%s", diff)
		}
		if c, ok := plan.Clause(6); !ok || c.Path() != "id" || !c.IsTieBreaker() || c.Field() == nil || c.Len() != 1 {
			t.Errorf("Clause(6) = (%+v, %v), want tie-breaker id", c, ok)
		}
		cAuthor := schema.MustParse("author.name")
		ca, _ := cAuthor.Clause(0)
		if seg, ok := ca.Segment(1); !ok || seg != "name" {
			t.Errorf("Clause.Segment(1) = (%q, %v), want (name, true)", seg, ok)
		}
		if diff := cmp.Diff([]string{"author", "name"}, slices.Collect(ca.Segments())); diff != "" {
			t.Errorf("Clause.Segments() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("large plan (>8 clauses) duplicate canonicalization and tie-breaker dedup", func(t *testing.T) {
		bigSchema := MustNewSchema(SchemaConfig{
			Fields: []FieldSpec{
				{Path: "f1", Type: TypeInt64},
				{Path: "f2", Type: TypeInt64},
				{Path: "f3", Type: TypeInt64},
				{Path: "f4", Type: TypeInt64},
				{Path: "f5", Type: TypeInt64},
				{Path: "f6", Type: TypeInt64},
				{Path: "f7", Type: TypeInt64},
				{Path: "f8", Type: TypeInt64},
				{Path: "create_time", Type: TypeTimestamp},
				{Path: "id", Type: TypeString},
			},
			CamelCaseAliases: true,
			TieBreaker:       "id, f1",
		})
		_, err := bigSchema.Parse("f1, f2, f3, f4, f5, f6, f7, f8, create_time, createTime desc")
		assertStatusError(t, err, ErrDuplicateField, ReasonDuplicateField, "", "")

		plan := bigSchema.MustParse("f1, f2, f3, f4, f5, f6, f7, f8, createTime desc")
		if plan.Len() != 10 || !plan.HasTieBreaker() {
			t.Fatalf("Len=%d HasTieBreaker=%v, want 10, true", plan.Len(), plan.HasTieBreaker())
		}
		if c, ok := plan.Clause(9); !ok || c.Path() != "id" {
			t.Errorf("Clause(9) = (%+v, %v), want id", c, ok)
		}
	})

	t.Run("DisableTraversal rejects dotted paths in Resolve", func(t *testing.T) {
		flatSchema := MustNewSchema(SchemaConfig{
			Fields:           []FieldSpec{{Path: "id", Type: TypeString}},
			DisableTraversal: true,
		})
		if flatSchema.TraversalEnabled() {
			t.Errorf("TraversalEnabled() = true, want false")
		}
		_, err := flatSchema.Resolve(MustParse("author.name"), ResolveOptions{Field: "order_by"})
		assertStatusError(t, err, ErrTraversalNotAllowed, ReasonTraversalNotAllowed, "", "order_by")
	})

	t.Run("empty plan when no default and no tie-breaker", func(t *testing.T) {
		minimal := MustNewSchema(SchemaConfig{Fields: []FieldSpec{{Path: "id", Type: TypeString}}})
		plan := minimal.MustResolve(Order{})
		if !plan.IsEmpty() || plan.Len() != 0 || plan.String() != "" || plan.UsedDefault() || plan.HasTieBreaker() {
			t.Errorf("unexpected non-empty plan: %+v", plan)
		}
	})
}

func TestSchemaResolveOptionErrors(t *testing.T) {
	schema := MustNewSchema(SchemaConfig{Fields: []FieldSpec{{Path: "id", Type: TypeString}}})
	if _, err := schema.Resolve(Order{}, ResolveOptions{}, ResolveOptions{}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("Resolve(>1 opts) = %v, want ErrInvalidOption", err)
	}
	if _, err := schema.Resolve(Order{}, ResolveOptions{Field: "  "}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("Resolve(Field:'  ') = %v, want ErrInvalidOption", err)
	}
	if _, err := schema.Resolve(Order{}, ResolveOptions{ErrorDomain: "bad domain"}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("Resolve(ErrorDomain) = %v, want ErrInvalidOption", err)
	}
	if _, err := schema.Parse("id", ResolveOptions{}, ResolveOptions{}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("Parse(>1 opts) = %v, want ErrInvalidOption", err)
	}
	if _, err := schema.Parse("id", ResolveOptions{Parse: ParseOptions{MaxFields: -1}}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("Parse(MaxFields:-1) = %v, want ErrInvalidOption", err)
	}
	if _, err := schema.Parse("id", ResolveOptions{Field: "  "}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("Parse(Field:'  ') = %v, want ErrInvalidOption", err)
	}
}

func TestMustPanicsInSchema(t *testing.T) {
	t.Run("MustNewSchema panics", func(t *testing.T) {
		defer func() {
			if recover() == nil {
				t.Fatalf("MustNewSchema did not panic")
			}
		}()
		_ = MustNewSchema(SchemaConfig{})
	})
	schema := MustNewSchema(SchemaConfig{Fields: []FieldSpec{{Path: "id", Type: TypeString}}})
	t.Run("MustResolve panics", func(t *testing.T) {
		defer func() {
			if recover() == nil {
				t.Fatalf("MustResolve did not panic")
			}
		}()
		_ = schema.MustResolve(MustParse("missing"))
	})
	t.Run("MustParse panics", func(t *testing.T) {
		defer func() {
			if recover() == nil {
				t.Fatalf("MustParse did not panic")
			}
		}()
		_ = schema.MustParse("missing")
	})
}

func BenchmarkSchemaResolve(b *testing.B) {
	schema := MustNewSchema(SchemaConfig{
		Fields: []FieldSpec{
			{Path: "create_time", Type: TypeTimestamp},
			{Path: "priority", Type: TypeInt64},
			{Path: "author.name", Type: TypeString},
			{Path: "id", Type: TypeString},
		},
		DefaultOrder: "create_time desc",
		TieBreaker:   "id",
	})
	order := MustParse("priority desc, author.name")
	b.ReportAllocs()
	for b.Loop() {
		plan, err := schema.Resolve(order)
		if err != nil || plan.Len() != 3 {
			b.Fatal(err)
		}
	}
}

func BenchmarkSchemaParse(b *testing.B) {
	schema := MustNewSchema(SchemaConfig{
		Fields: []FieldSpec{
			{Path: "create_time", Type: TypeTimestamp},
			{Path: "priority", Type: TypeInt64},
			{Path: "author.name", Type: TypeString},
			{Path: "id", Type: TypeString},
		},
		DefaultOrder: "create_time desc",
		TieBreaker:   "id",
	})
	b.ReportAllocs()
	for b.Loop() {
		plan, err := schema.Parse("priority desc, author.name")
		if err != nil || plan.Len() != 3 {
			b.Fatal(err)
		}
	}
}
