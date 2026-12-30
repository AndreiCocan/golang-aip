package filtering

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

func testCheckerSchema(opts ...SchemaOptions) *Schema {
	fields := []FieldSpec{
		{Name: "name", Type: StringType()},
		{Name: "display_name", Type: StringType()},
		{Name: "age", Type: Int64Type()},
		{Name: "count", Type: Uint64Type()},
		{Name: "score", Type: Float64Type()},
		{Name: "active", Type: BoolType()},
		{Name: "create_time", Type: TimestampType()},
		{Name: "ttl", Type: DurationType()},
		{Name: "status", Type: EnumType("PENDING", "ACTIVE", "CLOSED")},
		{Name: "empty_msg", Type: MessageType()},
		{Name: "author", Type: MessageType(
			FieldSpec{Name: "first_name", Type: StringType()},
			FieldSpec{Name: "age", Type: Int64Type()},
			FieldSpec{Name: "address", Type: MessageType(
				FieldSpec{Name: "city", Type: StringType()},
			)},
			FieldSpec{Name: "tags", Type: RepeatedType(StringType())},
		)},
		{Name: "tags", Type: RepeatedType(StringType())},
		{Name: "nums", Type: RepeatedType(Int64Type())},
		{Name: "items", Type: RepeatedType(MessageType(
			FieldSpec{Name: "sku", Type: StringType()},
			FieldSpec{Name: "qty", Type: Int64Type()},
			FieldSpec{Name: "sub", Type: MessageType(
				FieldSpec{Name: "code", Type: Int64Type()},
			)},
		))},
		{Name: "labels", Type: MapType(TypeString, StringType())},
		{Name: "known_labels", Type: MapTypeWithKeys(TypeString, StringType(), "env", "region")},
		{Name: "int_map", Type: MapTypeWithKeys(TypeInt64, Int64Type(), "1", "2")},
		{Name: "uint_map", Type: MapTypeWithKeys(TypeUint64, StringType(), "10")},
		{Name: "bool_map", Type: MapTypeWithKeys(TypeBool, StringType(), "true", "false")},
		{Name: "msg_map", Type: MapTypeWithKeys(TypeString, MessageType(
			FieldSpec{Name: "owner", Type: StringType()},
			FieldSpec{Name: "level", Type: Int64Type()},
		), "primary")},
		{Name: "meta", Type: StructType()},
		{Name: "extra", Type: AnyType()},
	}
	var merged SchemaOptions
	if len(opts) > 0 {
		merged = opts[0]
	}
	merged.Functions = append([]FunctionSpec{
		{
			Name: "regex",
			Params: []ParamSpec{
				{Kind: ParamField, Type: TypeString},
				{Kind: ParamLiteral, Type: TypeString},
			},
			ReturnType: TypeBool,
		},
		{
			Name: "math.mem",
			Params: []ParamSpec{
				{Kind: ParamLiteral, Type: TypeString},
			},
			ReturnType: TypeInt64,
		},
		{
			Name: "cohort",
			Params: []ParamSpec{
				{Kind: ParamAny, Type: TypeString},
			},
			ReturnType: TypeInt64,
		},
		{
			Name: "any_in",
			Params: []ParamSpec{
				{Kind: ParamField, Type: TypeAny},
				{Kind: ParamLiteral, Type: TypeAny},
			},
			ReturnType: TypeBool,
			Variadic:   true,
		},
	}, merged.Functions...)
	return MustNewSchema(fields, merged)
}

func TestCheckEmptyAndNil(t *testing.T) {
	s := testCheckerSchema()

	f, err := s.Check(nil)
	if err != nil {
		t.Fatalf("s.Check(nil) error = %v", err)
	}
	if !f.IsEmpty() || f.Root() != nil || f.Schema() != s || f.AST() != nil || f.String() != "" {
		t.Errorf("unexpected empty Filter: %+v", f)
	}

	f, err = s.Parse("   ")
	if err != nil || !f.IsEmpty() || f.Source() != "   " {
		t.Fatalf("s.Parse whitespace = (%v, %v)", f, err)
	}

	var nilSchema *Schema
	if _, err := nilSchema.Check(MustParse("name = a")); !errors.Is(err, ErrInvalidSchema) {
		t.Errorf("nilSchema.Check(expr) = %v, want ErrInvalidSchema", err)
	}
	if _, err := nilSchema.Parse("name = a"); !errors.Is(err, ErrInvalidSchema) {
		t.Errorf("nilSchema.Parse(input) = %v, want ErrInvalidSchema", err)
	}
	if _, err := nilSchema.Parse("name = a", ParseOptions{}, ParseOptions{}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("nilSchema.Parse(>1 opts) = %v, want ErrInvalidOption", err)
	}

	var nilFilter *Filter
	if !nilFilter.IsEmpty() || nilFilter.Root() != nil || nilFilter.Schema() != nil || nilFilter.AST() != nil || nilFilter.Source() != "" || nilFilter.String() != "" {
		t.Errorf("nil Filter methods returned unexpected values")
	}
}

func TestSchemaParseLiteralsAndStrictParsing(t *testing.T) {
	s := testCheckerSchema()

	valid := []struct {
		input string
		check func(t *testing.T, f *Filter)
	}{
		{
			input: `create_time >= "2012-04-21T11:30:00-04:00"`,
			check: func(t *testing.T, f *Filter) {
				t.Helper()
				cmpNode := f.Root().(*CheckedCompare)
				want := time.Date(2012, 4, 21, 15, 30, 0, 0, time.UTC)
				got, ok := cmpNode.Value().AsTimestamp()
				if !ok || !got.Equal(want) || got.Location() != time.UTC {
					t.Errorf("timestamp = (%v, %v), want %v UTC", got, ok, want)
				}
			},
		},
		{
			input: `create_time = "2024-01-02T03:04:05.123456789Z"`,
			check: func(t *testing.T, f *Filter) {
				t.Helper()
				cmpNode := f.Root().(*CheckedCompare)
				got, ok := cmpNode.Value().AsTimestamp()
				if !ok || got.Nanosecond() != 123456789 {
					t.Errorf("timestamp = (%v, %v)", got, ok)
				}
			},
		},
		{
			input: `ttl = 20s AND ttl >= 1.2s AND ttl <= -0.000000001s AND ttl = "1.5s"`,
			check: func(t *testing.T, f *Filter) {
				t.Helper()
				and := f.Root().(*CheckedAnd)
				if and.Len() != 4 {
					t.Fatalf("expected 4 terms, got %d", and.Len())
				}
				d0, _ := and.Term(0).(*CheckedCompare).Value().AsDuration()
				d1, _ := and.Term(1).(*CheckedCompare).Value().AsDuration()
				d2, _ := and.Term(2).(*CheckedCompare).Value().AsDuration()
				d3, _ := and.Term(3).(*CheckedCompare).Value().AsDuration()
				if d0 != 20*time.Second || d1 != 1200*time.Millisecond || d2 != -time.Nanosecond || d3 != 1500*time.Millisecond {
					t.Errorf("durations = %v, %v, %v, %v", d0, d1, d2, d3)
				}
			},
		},
		{
			input: `score = 2.5 AND score > -2.5 AND score < 2.997e9 AND score = 42`,
			check: func(t *testing.T, f *Filter) {
				t.Helper()
				and := f.Root().(*CheckedAnd)
				f2, _ := and.Term(2).(*CheckedCompare).Value().AsFloat64()
				if f2 != 2.997e9 {
					t.Errorf("float = %v, want 2.997e9", f2)
				}
			},
		},
		{
			input: `age = -42 AND count = 100 AND active = true AND active != false`,
			check: func(t *testing.T, f *Filter) {
				t.Helper()
				and := f.Root().(*CheckedAnd)
				if and.Len() != 4 {
					t.Fatalf("expected 4 terms")
				}
			},
		},
		{
			input: `status = ACTIVE AND status != "CLOSED"`,
			check: func(t *testing.T, f *Filter) {
				t.Helper()
				and := f.Root().(*CheckedAnd)
				e0, ok := and.Term(0).(*CheckedCompare).Value().AsEnum()
				if !ok || e0 != "ACTIVE" {
					t.Errorf("enum = (%q, %v)", e0, ok)
				}
			},
		},
		{
			input: `name = null AND name != "null" AND author = null`,
			check: func(t *testing.T, f *Filter) {
				t.Helper()
				and := f.Root().(*CheckedAnd)
				if !and.Term(0).(*CheckedCompare).Value().IsNull() {
					t.Errorf("expected null value for unquoted null")
				}
				if str, ok := and.Term(1).(*CheckedCompare).Value().AsString(); !ok || str != "null" {
					t.Errorf("expected string literal \"null\", got (%q, %v)", str, ok)
				}
			},
		},
		{
			input: `name = "foo*" AND name < "*z"`,
			check: func(t *testing.T, f *Filter) {
				t.Helper()
				and := f.Root().(*CheckedAnd)
				c0 := and.Term(0).(*CheckedCompare)
				c1 := and.Term(1).(*CheckedCompare)
				if !c0.HasWildcard() || c0.Pattern().Kind() != WildcardPrefix {
					t.Errorf("expected prefix wildcard on =")
				}
				if c1.HasWildcard() {
					t.Errorf("ordering operator should not treat '*' as wildcard")
				}
			},
		},
	}

	for _, tc := range valid {
		f, err := s.Parse(tc.input)
		if err != nil {
			t.Errorf("s.Parse(%q) unexpected error: %v", tc.input, err)
			continue
		}
		if tc.check != nil {
			tc.check(t, f)
		}
	}

	invalid := []struct {
		name       string
		input      string
		wantErr    error
		wantReason string
	}{
		{name: "bad timestamp date only", input: `create_time = "2024-01-01"`, wantErr: ErrInvalidValue, wantReason: ReasonInvalidValue},
		{name: "bad timestamp lowercase t", input: `create_time = "2024-01-01t00:00:00Z"`, wantErr: ErrInvalidValue, wantReason: ReasonInvalidValue},
		{name: "bad timestamp trailing dot", input: `create_time = "2024-01-01T00:00:00.Z"`, wantErr: ErrInvalidValue, wantReason: ReasonInvalidValue},
		{name: "bad timestamp 10 frac digits", input: `create_time = "2024-01-01T00:00:00.1234567890Z"`, wantErr: ErrInvalidValue, wantReason: ReasonInvalidValue},
		{name: "bad duration minutes", input: `ttl = 5m`, wantErr: ErrInvalidValue, wantReason: ReasonInvalidValue},
		{name: "bad duration plus", input: `ttl = +5s`, wantErr: ErrInvalidValue, wantReason: ReasonInvalidValue},
		{name: "bad duration 10 frac digits", input: `ttl = 1.1234567890s`, wantErr: ErrInvalidValue, wantReason: ReasonInvalidValue},
		{name: "bad duration overflow", input: `ttl = 9223372037s`, wantErr: ErrInvalidValue, wantReason: ReasonInvalidValue},
		{name: "bad duration neg overflow", input: `ttl = -9223372036.854775809s`, wantErr: ErrInvalidValue, wantReason: ReasonInvalidValue},
		{name: "bad float NaN", input: `score = NaN`, wantErr: ErrInvalidValue, wantReason: ReasonInvalidValue},
		{name: "bad float Inf", input: `score = Inf`, wantErr: ErrInvalidValue, wantReason: ReasonInvalidValue},
		{name: "bad float -Inf", input: `score = -Inf`, wantErr: ErrInvalidValue, wantReason: ReasonInvalidValue},
		{name: "bad float hex", input: `score = 0x1p2`, wantErr: ErrInvalidValue, wantReason: ReasonInvalidValue},
		{name: "bad float underscore", input: `score = 1_000.5`, wantErr: ErrInvalidValue, wantReason: ReasonInvalidValue},
		{name: "bad float quoted", input: `score = "2.5"`, wantErr: ErrTypeMismatch, wantReason: ReasonTypeMismatch},
		{name: "bad int quoted", input: `age = "42"`, wantErr: ErrTypeMismatch, wantReason: ReasonTypeMismatch},
		{name: "bad int float", input: `age = 2.5`, wantErr: ErrInvalidValue, wantReason: ReasonInvalidValue},
		{name: "bad uint negative", input: `count = -1`, wantErr: ErrInvalidValue, wantReason: ReasonInvalidValue},
		{name: "bad bool uppercase", input: `active = TRUE`, wantErr: ErrInvalidValue, wantReason: ReasonInvalidValue},
		{name: "bad bool number", input: `active = 1`, wantErr: ErrInvalidValue, wantReason: ReasonInvalidValue},
		{name: "bad bool quoted", input: `active = "true"`, wantErr: ErrTypeMismatch, wantReason: ReasonTypeMismatch},
		{name: "bad enum wrong case", input: `status = active`, wantErr: ErrInvalidValue, wantReason: ReasonInvalidValue},
		{name: "bad enum unknown", input: `status = UNKNOWN`, wantErr: ErrInvalidValue, wantReason: ReasonInvalidValue},
		{name: "ordering on null", input: `age < null`, wantErr: ErrUnsupportedOperator, wantReason: ReasonUnsupportedOperator},
		{name: "ordering on bool default", input: `active < true`, wantErr: ErrUnsupportedOperator, wantReason: ReasonUnsupportedOperator},
		{name: "ordering on enum default", input: `status >= ACTIVE`, wantErr: ErrUnsupportedOperator, wantReason: ReasonUnsupportedOperator},
		{name: "equals on repeated", input: `tags = "a"`, wantErr: ErrUnsupportedOperator, wantReason: ReasonUnsupportedOperator},
		{name: "equals on map", input: `labels = "a"`, wantErr: ErrUnsupportedOperator, wantReason: ReasonUnsupportedOperator},
		{name: "equals non-null on message", input: `author = "a"`, wantErr: ErrUnsupportedOperator, wantReason: ReasonUnsupportedOperator},
	}

	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			_, err := s.Parse(tc.input)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("s.Parse(%q) error = %v, want %v", tc.input, err, tc.wantErr)
			}
			var st *aipstatus.Error
			if !errors.As(err, &st) {
				t.Fatalf("expected *aipstatus.Error, got %T", err)
			}
			if st.ErrorInfo().Reason != tc.wantReason {
				t.Errorf("Reason = %q, want %q", st.ErrorInfo().Reason, tc.wantReason)
			}
			if st.ErrorInfo().Metadata["line"] == "" || st.ErrorInfo().Metadata["column"] == "" {
				t.Errorf("expected position metadata, got %v", st.ErrorInfo().Metadata)
			}
		})
	}
}

func TestSchemaParseRepeatedMapAndTraversalRules(t *testing.T) {
	sStrict := testCheckerSchema()
	sOpenMaps := testCheckerSchema(SchemaOptions{UndefinedMapKeys: true})

	t.Run("repeated indexing and traversal", func(t *testing.T) {
		indexInputs := []string{
			`nums.0 = 42`,
			`nums.0:42`,
			`items.0.qty = 1`,
			`items.0.qty:1`,
			`items[0].qty = 1`,
			`items[0].qty:1`,
			`tags[0]:"a"`,
			`author.tags[0]:"a"`,
		}
		for _, in := range indexInputs {
			if _, err := sStrict.Parse(in); !errors.Is(err, ErrRepeatedIndexNotAllowed) {
				t.Errorf("sStrict.Parse(%q) = %v, want ErrRepeatedIndexNotAllowed", in, err)
			}
		}

		for _, in := range []string{`items.qty = 1`, `items.sub.code >= 5`} {
			if _, err := sStrict.Parse(in); !errors.Is(err, ErrRepeatedTraversal) {
				t.Errorf("sStrict.Parse(%q) = %v, want ErrRepeatedTraversal", in, err)
			}
		}

		for _, in := range []string{`items:*`, `nums:42`, `items.qty:1`, `items.sub.code:42`, `items.sub.code:*`, `items.sku:*`, `author:first_name`} {
			f, err := sStrict.Parse(in)
			if err != nil {
				t.Errorf("sStrict.Parse(%q) unexpected error: %v", in, err)
			}
			if f == nil || f.Root() == nil {
				t.Errorf("sStrict.Parse(%q) returned nil root", in)
			}
		}
		if _, err := sStrict.Parse(`items:42`); !errors.Is(err, ErrTypeMismatch) {
			t.Errorf("sStrict.Parse(items:42) = %v, want ErrTypeMismatch", err)
		}
	})

	t.Run("map traversal with MapTypeWithKeys and UndefinedMapKeys", func(t *testing.T) {
		okStrict := []string{
			`labels:*`,
			`labels:env`,
			`known_labels:*`,
			`known_labels:env`,
			`known_labels.env:*`,
			`known_labels.env:prod`,
			`known_labels.env = "prod"`,
			`int_map.1 = 10`,
			`uint_map.10 = "ten"`,
			`bool_map.true = "yes"`,
			`msg_map.primary.owner:alice`,
			`msg_map.primary.level >= 2`,
		}
		for _, in := range okStrict {
			if _, err := sStrict.Parse(in); err != nil {
				t.Errorf("sStrict.Parse(%q) unexpected error: %v", in, err)
			}
		}

		rejectStrict := []string{
			`labels.env = "prod"`,
			`labels.env:*`,
			`known_labels.other = "x"`,
			`known_labels:other`,
			`meta.k = 1`,
		}
		for _, in := range rejectStrict {
			if _, err := sStrict.Parse(in); !errors.Is(err, ErrUnknownField) {
				t.Errorf("sStrict.Parse(%q) = %v, want ErrUnknownField", in, err)
			}
		}

		for _, in := range []string{`labels.env = "prod"`, `labels.env:*`, `labels.env:prod`, `known_labels.other = "x"`, `meta.k = 1`, `extra.k = 2`} {
			if _, err := sOpenMaps.Parse(in); err != nil {
				t.Errorf("sOpenMaps.Parse(%q) unexpected error: %v", in, err)
			}
		}
	})

	t.Run("FieldPath ancestors and metadata", func(t *testing.T) {
		f := sStrict.MustParse(`author.address.city != "NYC"`)
		fp := f.Root().(*CheckedCompare).Field()
		if fp.Len() != 3 || fp.Root().Name() != "author" || fp.Leaf().Name() != "city" || !fp.HasNonPrimitiveAncestor() || fp.HasRepeated() || fp.HasMapKey() {
			t.Fatalf("unexpected FieldPath metadata: %+v", fp)
		}
		anc := slices.Collect(fp.Ancestors())
		gotAnc := make([]string, len(anc))
		for i, a := range anc {
			gotAnc[i] = a.String()
		}
		if diff := cmp.Diff([]string{"author", "author.address"}, gotAnc); diff != "" {
			t.Errorf("Ancestors mismatch (-want +got):\n%s", diff)
		}

		fMap := sStrict.MustParse(`msg_map.primary.owner = "Ada"`)
		fpMap := fMap.Root().(*CheckedCompare).Field()
		if !fpMap.HasMapKey() || !fpMap.HasNonPrimitiveAncestor() {
			t.Errorf("expected HasMapKey and HasNonPrimitiveAncestor")
		}
		ancMap := slices.Collect(fpMap.Ancestors())
		gotMapAnc := make([]string, len(ancMap))
		for i, a := range ancMap {
			gotMapAnc[i] = a.String()
		}
		if diff := cmp.Diff([]string{"msg_map", "msg_map.primary"}, gotMapAnc); diff != "" {
			t.Errorf("map Ancestors mismatch (-want +got):\n%s", diff)
		}
	})
}

func TestSchemaParseFeatureToggles(t *testing.T) {
	t.Run("DisableTraversal allows decimal and duration literals", func(t *testing.T) {
		s := testCheckerSchema(SchemaOptions{DisableTraversal: true})
		for _, in := range []string{`score > 2.5`, `score < -2.5`, `ttl <= 1.2s`, `ttl >= -1.2s`, `name = com.google`, `math.mem("30mb") >= 10`} {
			if _, err := s.Parse(in); err != nil {
				t.Errorf("s.Parse(%q) unexpected error: %v", in, err)
			}
		}
		for _, in := range []string{`author.first_name = "Ada"`, `known_labels.env = "prod"`, `regex(author.first_name, "^A")`} {
			if _, err := s.Parse(in); !errors.Is(err, ErrTraversalNotAllowed) {
				t.Errorf("s.Parse(%q) = %v, want ErrTraversalNotAllowed", in, err)
			}
		}
	})

	t.Run("DisableNegation blocks NOT and minus", func(t *testing.T) {
		s := testCheckerSchema(SchemaOptions{DisableNegation: true})
		for _, in := range []string{`NOT active = true`, `-active = true`, `tags:(NOT "a")`, `tags:(-"a")`} {
			if _, err := s.Parse(in); !errors.Is(err, ErrNegationNotAllowed) {
				t.Errorf("s.Parse(%q) = %v, want ErrNegationNotAllowed", in, err)
			}
		}
	})

	t.Run("DisableGlobalRestrictions allows bool functions", func(t *testing.T) {
		s := testCheckerSchema(SchemaOptions{DisableGlobalRestrictions: true})
		if _, err := s.Parse(`"hello"`); !errors.Is(err, ErrGlobalNotAllowed) {
			t.Errorf("expected ErrGlobalNotAllowed, got %v", err)
		}
		if _, err := s.Parse(`regex(name, "^ok$")`); err != nil {
			t.Errorf("expected bool function to succeed with DisableGlobalRestrictions, got %v", err)
		}
	})

	t.Run("DisableWildcards blocks wildcards but allows presence", func(t *testing.T) {
		s := testCheckerSchema(SchemaOptions{DisableWildcards: true})
		for _, in := range []string{`name = "foo*"`, `name != "*bar"`, `name = "*"`, `tags:"go*"`, `name:"foo*"`, `foo*`} {
			if _, err := s.Parse(in); !errors.Is(err, ErrWildcardNotAllowed) {
				t.Errorf("s.Parse(%q) = %v, want ErrWildcardNotAllowed", in, err)
			}
		}
		for _, in := range []string{`name:*`, `tags:*`, `labels:*`, `name = "a*b"`, `name = "plain"`} {
			if _, err := s.Parse(in); err != nil {
				t.Errorf("s.Parse(%q) unexpected error: %v", in, err)
			}
		}
	})

	t.Run("AllowBoolOrdering and AllowEnumOrdering", func(t *testing.T) {
		s := testCheckerSchema(SchemaOptions{AllowBoolOrdering: true, AllowEnumOrdering: true})
		if _, err := s.Parse(`active < true AND status >= ACTIVE`); err != nil {
			t.Errorf("unexpected error with ordering opt-ins: %v", err)
		}
	})

	t.Run("TypeAny ordering validation respects schema ordering options", func(t *testing.T) {
		extraFuncs := []FunctionSpec{
			{Name: "any_fn", ReturnType: TypeAny},
			{Name: "bool_fn", ReturnType: TypeBool},
			{Name: "enum_fn", ReturnType: TypeEnum},
		}

		sDefault := testCheckerSchema(SchemaOptions{Functions: extraFuncs})
		for _, in := range []string{
			`extra > true`,
			`any_fn() > true`,
			`extra < bool_fn()`,
			`any_fn() < bool_fn()`,
			`extra >= enum_fn()`,
			`any_fn() <= enum_fn()`,
		} {
			if _, err := sDefault.Parse(in); !errors.Is(err, ErrUnsupportedOperator) {
				t.Errorf("sDefault.Parse(%q) = %v, want ErrUnsupportedOperator", in, err)
			}
		}
		for _, in := range []string{
			`extra = true`,
			`any_fn() != false`,
			`extra = bool_fn()`,
			`any_fn() != bool_fn()`,
			`extra > 5`,
			`any_fn() <= 10`,
		} {
			if _, err := sDefault.Parse(in); err != nil {
				t.Errorf("sDefault.Parse(%q) unexpected error: %v", in, err)
			}
		}

		sOrdered := testCheckerSchema(SchemaOptions{
			Functions:         extraFuncs,
			AllowBoolOrdering: true,
			AllowEnumOrdering: true,
		})
		for _, in := range []string{
			`extra > true`,
			`any_fn() > true`,
			`extra < bool_fn()`,
			`any_fn() < bool_fn()`,
			`extra >= enum_fn()`,
			`any_fn() <= enum_fn()`,
		} {
			if _, err := sOrdered.Parse(in); err != nil {
				t.Errorf("sOrdered.Parse(%q) unexpected error: %v", in, err)
			}
		}
	})

	t.Run("CamelCaseAliases canonicalizes FieldPath", func(t *testing.T) {
		s := testCheckerSchema(SchemaOptions{CamelCaseAliases: true})
		f := s.MustParse(`displayName = "Ada" AND author.firstName = "Ada"`)
		and := f.Root().(*CheckedAnd)
		if got := and.Term(0).(*CheckedCompare).Field().String(); got != "display_name" {
			t.Errorf("got %q, want display_name", got)
		}
		if got := and.Term(1).(*CheckedCompare).Field().String(); got != "author.first_name" {
			t.Errorf("got %q, want author.first_name", got)
		}
	})
}

func TestSchemaParseCompositeDistributionAndMaxClauses(t *testing.T) {
	s := testCheckerSchema()

	f, err := s.Parse(`tags:("go" OR "rust") AND tags:(NOT "java") AND tags:(-"php")`)
	if err != nil {
		t.Fatalf("s.Parse composite failed: %v", err)
	}
	and := f.Root().(*CheckedAnd)
	if and.Len() != 3 {
		t.Fatalf("expected 3 top terms, got %d", and.Len())
	}
	if _, ok := and.Term(0).(*CheckedOr); !ok {
		t.Errorf("term 0 = %T, want *CheckedOr", and.Term(0))
	}
	if n1, ok := and.Term(1).(*CheckedNot); !ok || n1.Op() != NegationNot {
		t.Errorf("term 1 = %T, want *CheckedNot(NOT)", and.Term(1))
	}
	if n2, ok := and.Term(2).(*CheckedNot); !ok || n2.Op() != NegationMinus {
		t.Errorf("term 2 = %T, want *CheckedNot(-)", and.Term(2))
	}

	if _, err := s.Parse(`author:(first_name = "Ada" AND age >= 30)`); err != nil {
		t.Fatalf("nested message composite failed: %v", err)
	}

	if _, err := s.Parse(`tags:("a" OR "b" OR "c")`, ParseOptions{MaxClauses: 2}); !errors.Is(err, ErrTooManyClauses) {
		t.Errorf("expected ErrTooManyClauses, got %v", err)
	}
	if _, err := s.Check(MustParse(`tags:("a" OR "b" OR "c")`), ParseOptions{MaxClauses: 2, Source: `tags:("a" OR "b" OR "c")`}); !errors.Is(err, ErrTooManyClauses) {
		t.Errorf("s.Check expected ErrTooManyClauses, got %v", err)
	}
	if _, err := s.Parse(`name = "a"`, ParseOptions{MaxClauses: -1}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("MaxClauses:-1 = %v, want ErrInvalidOption", err)
	}
	if _, err := s.Check(MustParse(`name = "a"`), ParseOptions{}, ParseOptions{}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("s.Check(>1 opts) = %v, want ErrInvalidOption", err)
	}
}

func TestCheckedIRNilSafetyAndEnums(t *testing.T) {
	if !StepField.Valid() || !StepMapKey.Valid() || PathStepKind(9).Valid() {
		t.Errorf("unexpected PathStepKind.Valid")
	}
	if StepField.String() != "FIELD" || StepMapKey.String() != "MAP_KEY" || PathStepKind(9).String() != "PATH_STEP_KIND(9)" {
		t.Errorf("unexpected PathStepKind.String")
	}
	if !HasPresence.Valid() || !HasScalarValue.Valid() || HasKind(99).Valid() {
		t.Errorf("unexpected HasKind.Valid")
	}
	if HasPresence.String() != "PRESENCE" || HasRepeatedElement.String() != "REPEATED_ELEMENT" || HasRepeatedField.String() != "REPEATED_FIELD" || HasMapKey.String() != "MAP_KEY" || HasMapValue.String() != "MAP_VALUE" || HasStringMatch.String() != "STRING_MATCH" || HasScalarValue.String() != "SCALAR_VALUE" || HasKind(99).String() != "HAS_KIND(99)" {
		t.Errorf("unexpected HasKind.String")
	}
	if !CheckedArgField.Valid() || !CheckedArgCall.Valid() || CheckedArgKind(9).Valid() {
		t.Errorf("unexpected CheckedArgKind.Valid")
	}
	if CheckedArgField.String() != "FIELD" || CheckedArgValue.String() != "VALUE" || CheckedArgCall.String() != "CALL" || CheckedArgKind(9).String() != "CHECKED_ARG_KIND(9)" {
		t.Errorf("unexpected CheckedArgKind.String")
	}

	var nilAnd *CheckedAnd
	var nilOr *CheckedOr
	var nilNot *CheckedNot
	var nilCmp *CheckedCompare
	var nilHas *CheckedHas
	var nilCall *CheckedCall
	var nilGlobal *CheckedGlobal

	if nilAnd.Len() != 0 || nilAnd.IsSequence() || nilAnd.Term(0) != nil || !nilAnd.Span().IsZero() || len(slices.Collect(nilAnd.Terms())) != 0 {
		t.Errorf("nil CheckedAnd methods failed")
	}
	if nilOr.Len() != 0 || nilOr.Term(0) != nil || !nilOr.Span().IsZero() || len(slices.Collect(nilOr.Terms())) != 0 {
		t.Errorf("nil CheckedOr methods failed")
	}
	if nilNot.Op() != 0 || nilNot.Expr() != nil || !nilNot.Span().IsZero() {
		t.Errorf("nil CheckedNot methods failed")
	}
	if nilCmp.Comparator() != ComparatorUnspecified || nilCmp.LeftCall() != nil || nilCmp.RightCall() != nil || nilCmp.HasWildcard() || nilCmp.Field().Len() != 0 || !nilCmp.Span().IsZero() {
		t.Errorf("nil CheckedCompare methods failed")
	}
	if nilHas.Kind() != 0 || nilHas.IsPresence() || nilHas.HasWildcard() || nilHas.Field().Len() != 0 || !nilHas.Span().IsZero() {
		t.Errorf("nil CheckedHas methods failed")
	}
	if nilCall.Name() != "" || nilCall.Function() != nil || nilCall.ReturnType() != TypeUnspecified || nilCall.ArgLen() != 0 || len(slices.Collect(nilCall.Args())) != 0 || !nilCall.Span().IsZero() {
		t.Errorf("nil CheckedCall methods failed")
	}
	if nilGlobal.Value() != "" || nilGlobal.Quoted() || nilGlobal.HasWildcard() || !nilGlobal.Span().IsZero() {
		t.Errorf("nil CheckedGlobal methods failed")
	}

	t.Run("MustCheck panics", func(t *testing.T) {
		defer func() {
			if r := recover(); r == nil {
				t.Errorf("MustCheck did not panic")
			}
		}()
		var nilSchema *Schema
		_ = nilSchema.MustCheck(MustParse("a = 1"))
	})
	t.Run("MustParse panics", func(t *testing.T) {
		defer func() {
			if r := recover(); r == nil {
				t.Errorf("MustParse did not panic")
			}
		}()
		_ = testCheckerSchema().MustParse("a =")
	})
}

func TestSchemaParseFunctionsAndCheckOptions(t *testing.T) {
	s := testCheckerSchema()

	for _, in := range []string{
		`regex(name, "^ok$")`,
		`math.mem("30mb") >= 10`,
		`age <= cohort(author.first_name)`,
		`age = cohort("v1")`,
		`math.mem("30mb") = cohort(name)`,
		`any_in(age, 1, 2, 3)`,
	} {
		if _, err := s.Parse(in); err != nil {
			t.Errorf("s.Parse(%q) unexpected error: %v", in, err)
		}
	}

	errCases := []struct {
		input   string
		wantErr error
	}{
		{`unknown_fn(name)`, ErrUnknownFunction},
		{`math.mem("30mb")`, ErrTypeMismatch},
		{`regex(name)`, ErrInvalidFunctionArgs},
		{`regex("literal", "^a$")`, ErrInvalidFunctionArgs},
		{`regex(age, "^a$")`, ErrTypeMismatch},
		{`age = regex(name, "^a$")`, ErrTypeMismatch},
		{`math.mem((name)) >= 1`, ErrInvalidFunctionArgs},
	}
	for _, tc := range errCases {
		if _, err := s.Parse(tc.input); !errors.Is(err, tc.wantErr) {
			t.Errorf("s.Parse(%q) = %v, want %v", tc.input, err, tc.wantErr)
		}
	}

	expr := MustParse("missing = 1")
	_, err := s.Check(expr, ParseOptions{Source: "missing = 1", Field: "filter", ErrorDomain: "example.com/api"})
	if !errors.Is(err, ErrUnknownField) {
		t.Fatalf("s.Check error = %v, want ErrUnknownField", err)
	}
	var st *aipstatus.Error
	if !errors.As(err, &st) {
		t.Fatalf("expected *aipstatus.Error")
	}
	if st.ErrorInfo().Domain != "example.com/api" || st.ErrorInfo().Metadata["line"] != "1" || st.ErrorInfo().Metadata["column"] != "1" {
		t.Errorf("unexpected ErrorInfo: %+v", st.ErrorInfo())
	}
	br, ok := aipstatus.DetailAs[aipstatus.BadRequest](st)
	if !ok || len(br.FieldViolations) != 1 || br.FieldViolations[0].Field != "filter" {
		t.Errorf("unexpected BadRequest: %+v", br)
	}
}

func BenchmarkCheckSimple(b *testing.B) {
	s := testCheckerSchema()
	expr := MustParse(`status = "ACTIVE"`)
	b.ReportAllocs()
	for b.Loop() {
		f, err := s.Check(expr)
		if err != nil || f == nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCheckComplex(b *testing.B) {
	s := testCheckerSchema(SchemaOptions{UndefinedMapKeys: true})
	expr := MustParse(`(status = "ACTIVE" OR age >= 21) AND NOT active = false AND author.address.city = "London" AND labels.env:prod AND tags:("go" OR "rust")`)
	b.ReportAllocs()
	for b.Loop() {
		f, err := s.Check(expr)
		if err != nil || f == nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSchemaParse(b *testing.B) {
	s := testCheckerSchema(SchemaOptions{UndefinedMapKeys: true})
	const input = `(status = "ACTIVE" OR age >= 21) AND author.address.city = "London" AND labels.env:prod`
	b.ReportAllocs()
	for b.Loop() {
		f, err := s.Parse(input)
		if err != nil || f == nil {
			b.Fatal(err)
		}
	}
}
