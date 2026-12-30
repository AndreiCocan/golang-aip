package filtering

import (
	"errors"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

func TestValueTypeMethods(t *testing.T) {
	tests := []struct {
		vt        ValueType
		valid     bool
		scalar    bool
		numeric   bool
		ordered   bool
		wantLabel string
	}{
		{TypeUnspecified, false, false, false, false, "UNSPECIFIED"},
		{TypeString, true, true, false, true, "STRING"},
		{TypeInt64, true, true, true, true, "INT64"},
		{TypeUint64, true, true, true, true, "UINT64"},
		{TypeFloat64, true, true, true, true, "FLOAT64"},
		{TypeBool, true, true, false, false, "BOOL"},
		{TypeTimestamp, true, true, false, true, "TIMESTAMP"},
		{TypeDuration, true, true, false, true, "DURATION"},
		{TypeEnum, true, true, false, false, "ENUM"},
		{TypeMessage, true, false, false, false, "MESSAGE"},
		{TypeRepeated, true, false, false, false, "REPEATED"},
		{TypeMap, true, false, false, false, "MAP"},
		{TypeStruct, true, false, false, false, "STRUCT"},
		{TypeAny, true, false, false, false, "ANY"},
		{ValueType(99), false, false, false, false, "VALUE_TYPE(99)"},
	}
	for _, tc := range tests {
		if tc.vt.Valid() != tc.valid {
			t.Errorf("%v.Valid() = %v, want %v", tc.vt, tc.vt.Valid(), tc.valid)
		}
		if tc.vt.IsScalar() != tc.scalar {
			t.Errorf("%v.IsScalar() = %v, want %v", tc.vt, tc.vt.IsScalar(), tc.scalar)
		}
		if tc.vt.IsNumeric() != tc.numeric {
			t.Errorf("%v.IsNumeric() = %v, want %v", tc.vt, tc.vt.IsNumeric(), tc.numeric)
		}
		if tc.vt.IsOrdered() != tc.ordered {
			t.Errorf("%v.IsOrdered() = %v, want %v", tc.vt, tc.vt.IsOrdered(), tc.ordered)
		}
		if tc.vt.String() != tc.wantLabel {
			t.Errorf("%v.String() = %q, want %q", tc.vt, tc.vt.String(), tc.wantLabel)
		}
	}
}

func TestParamKindAndWildcardKind(t *testing.T) {
	if !ParamAny.Valid() || !ParamField.Valid() || !ParamLiteral.Valid() || ParamKind(9).Valid() {
		t.Errorf("unexpected ParamKind.Valid results")
	}
	if ParamAny.String() != "ANY" || ParamField.String() != "FIELD" || ParamLiteral.String() != "LITERAL" || ParamKind(9).String() != "PARAM_KIND(9)" {
		t.Errorf("unexpected ParamKind.String results")
	}
	if !WildcardNone.Valid() || !WildcardContains.Valid() || WildcardKind(9).Valid() {
		t.Errorf("unexpected WildcardKind.Valid results")
	}
	if WildcardNone.String() != "NONE" || WildcardAny.String() != "ANY" || WildcardPrefix.String() != "PREFIX" || WildcardSuffix.String() != "SUFFIX" || WildcardContains.String() != "CONTAINS" || WildcardKind(9).String() != "WILDCARD_KIND(9)" {
		t.Errorf("unexpected WildcardKind.String results")
	}
}

func TestNewSchemaValidation(t *testing.T) {
	validFields := []FieldSpec{
		{Name: "title", Type: StringType()},
		{Name: "count", Type: Int64Type()},
		{Name: "total", Type: Uint64Type()},
		{Name: "score", Type: Float64Type()},
		{Name: "active", Type: BoolType()},
		{Name: "create_time", Type: TimestampType()},
		{Name: "ttl", Type: DurationType()},
		{Name: "state", Type: EnumType("ACTIVE", "INACTIVE")},
		{Name: "empty_msg", Type: MessageType()},
		{Name: "author", Type: MessageType(
			FieldSpec{Name: "given_name", Type: StringType()},
		)},
		{Name: "tags", Type: RepeatedType(StringType())},
		{Name: "items", Type: RepeatedType(MessageType(
			FieldSpec{Name: "id", Type: Int64Type()},
		))},
		{Name: "labels", Type: MapType(TypeString, StringType())},
		{Name: "ports", Type: MapTypeWithKeys(TypeInt64, StringType(), "80", "443")},
		{Name: "flags", Type: MapType(TypeBool, AnyType())},
		{Name: "counts", Type: MapType(TypeUint64, MessageType(FieldSpec{Name: "n", Type: Int64Type()}))},
		{Name: "meta", Type: StructType()},
		{Name: "payload", Type: AnyType()},
	}

	s, err := NewSchema(
		validFields,
		SchemaOptions{
			CamelCaseAliases:  true,
			UndefinedMapKeys:  true,
			GlobalFields:      []string{"title", "author.given_name", "tags", "title"},
			AllowBoolOrdering: true,
			AllowEnumOrdering: true,
			Functions: []FunctionSpec{
				{
					Name: "regex",
					Params: []ParamSpec{
						{Kind: ParamField, Type: TypeString},
						{Kind: ParamLiteral, Type: TypeString},
					},
					ReturnType: TypeBool,
				},
			},
		},
	)
	if err != nil {
		t.Fatalf("NewSchema unexpected error: %v", err)
	}
	if !s.CamelCaseAliases() || !s.UndefinedMapKeys() || !s.GlobalRestrictionsEnabled() || !s.WildcardsEnabled() || !s.NegationEnabled() || !s.TraversalEnabled() || !s.BoolOrderingEnabled() || !s.EnumOrderingEnabled() {
		t.Errorf("unexpected schema flags")
	}
	f, ok := s.Lookup("author.givenName")
	if !ok || f.Path() != "author.given_name" || f.Name() != "given_name" {
		t.Errorf("Lookup(author.givenName) = (%v, %v), want author.given_name", f, ok)
	}
	if f, ok := s.Lookup("createTime"); !ok || f.Name() != "create_time" {
		t.Errorf("Lookup(createTime) = (%v, %v), want create_time", f, ok)
	}
	if ports, ok := s.Lookup("ports"); !ok || !ports.HasDeclaredMapKeys() || !ports.HasMapKey("80") || ports.HasMapKey("8080") {
		t.Errorf("unexpected ports map field metadata")
	}
	if got := slices.Collect(s.GlobalFields()); len(got) != 3 {
		t.Errorf("GlobalFields len = %d, want 3 (deduplicated)", len(got))
	}
	if fn, ok := s.Function("regex"); !ok || fn.ParamLen() != 2 || fn.ReturnType() != TypeBool || fn.Variadic() {
		t.Errorf("unexpected Function(regex): %v %v", fn, ok)
	}

	errTests := []struct {
		name    string
		fields  []FieldSpec
		opts    []SchemaOptions
		wantErr error
	}{
		{name: "empty fields", fields: nil, wantErr: ErrInvalidSchema},
		{name: "empty field name", fields: []FieldSpec{{Name: "", Type: StringType()}}, wantErr: ErrInvalidSchema},
		{name: "invalid field name", fields: []FieldSpec{{Name: "1bad", Type: StringType()}}, wantErr: ErrInvalidSchema},
		{name: "duplicate sibling", fields: []FieldSpec{{Name: "a", Type: StringType()}, {Name: "a", Type: Int64Type()}}, wantErr: ErrInvalidSchema},
		{name: "invalid field type", fields: []FieldSpec{{Name: "a", Type: FieldType{}}}, wantErr: ErrInvalidSchema},
		{name: "empty enum", fields: []FieldSpec{{Name: "e", Type: EnumType()}}, wantErr: ErrInvalidSchema},
		{name: "empty enum value", fields: []FieldSpec{{Name: "e", Type: EnumType("")}}, wantErr: ErrInvalidSchema},
		{name: "duplicate enum value", fields: []FieldSpec{{Name: "e", Type: EnumType("A", "A")}}, wantErr: ErrInvalidSchema},
		{name: "invalid UTF8 enum", fields: []FieldSpec{{Name: "e", Type: EnumType("\xff")}}, wantErr: ErrInvalidSchema},
		{name: "nested repeated", fields: []FieldSpec{{Name: "r", Type: RepeatedType(RepeatedType(StringType()))}}, wantErr: ErrInvalidSchema},
		{name: "repeated map", fields: []FieldSpec{{Name: "r", Type: RepeatedType(MapType(TypeString, StringType()))}}, wantErr: ErrInvalidSchema},
		{name: "map float key", fields: []FieldSpec{{Name: "m", Type: MapType(TypeFloat64, StringType())}}, wantErr: ErrInvalidSchema},
		{name: "map repeated val", fields: []FieldSpec{{Name: "m", Type: MapType(TypeString, RepeatedType(StringType()))}}, wantErr: ErrInvalidSchema},
		{name: "map nested map val", fields: []FieldSpec{{Name: "m", Type: MapType(TypeString, MapType(TypeString, StringType()))}}, wantErr: ErrInvalidSchema},
		{name: "map with empty keys", fields: []FieldSpec{{Name: "m", Type: MapTypeWithKeys(TypeString, StringType())}}, wantErr: ErrInvalidSchema},
		{name: "map with duplicate key", fields: []FieldSpec{{Name: "m", Type: MapTypeWithKeys(TypeString, StringType(), "a", "a")}}, wantErr: ErrInvalidSchema},
		{name: "map with invalid int64 key", fields: []FieldSpec{{Name: "m", Type: MapTypeWithKeys(TypeInt64, StringType(), "abc")}}, wantErr: ErrInvalidSchema},
		{name: "map with invalid uint64 key", fields: []FieldSpec{{Name: "m", Type: MapTypeWithKeys(TypeUint64, StringType(), "-1")}}, wantErr: ErrInvalidSchema},
		{name: "map with invalid bool key", fields: []FieldSpec{{Name: "m", Type: MapTypeWithKeys(TypeBool, StringType(), "yes")}}, wantErr: ErrInvalidSchema},
		{
			name:    "multiple SchemaOptions structs",
			fields:  []FieldSpec{{Name: "a", Type: StringType()}},
			opts:    []SchemaOptions{{}, {}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "camelCase alias collides with sibling",
			fields:  []FieldSpec{{Name: "display_name", Type: StringType()}, {Name: "displayName", Type: StringType()}},
			opts:    []SchemaOptions{{CamelCaseAliases: true}},
			wantErr: ErrInvalidSchema,
		},
		{
			name:    "camelCase alias collides with another alias",
			fields:  []FieldSpec{{Name: "a_b", Type: StringType()}, {Name: "a__b", Type: StringType()}},
			opts:    []SchemaOptions{{CamelCaseAliases: true}},
			wantErr: ErrInvalidSchema,
		},
		{
			name:    "blank GlobalFields path",
			fields:  []FieldSpec{{Name: "a", Type: StringType()}},
			opts:    []SchemaOptions{{GlobalFields: []string{"  "}}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "conflicting GlobalFields and DisableGlobalRestrictions",
			fields:  []FieldSpec{{Name: "a", Type: StringType()}},
			opts:    []SchemaOptions{{GlobalFields: []string{"a"}, DisableGlobalRestrictions: true}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "unknown global field",
			fields:  []FieldSpec{{Name: "a", Type: StringType()}},
			opts:    []SchemaOptions{{GlobalFields: []string{"missing"}}},
			wantErr: ErrInvalidSchema,
		},
		{
			name:    "non-searchable global message field",
			fields:  []FieldSpec{{Name: "m", Type: MessageType(FieldSpec{Name: "x", Type: StringType()})}},
			opts:    []SchemaOptions{{GlobalFields: []string{"m"}}},
			wantErr: ErrInvalidSchema,
		},
		{
			name:    "invalid function name",
			fields:  []FieldSpec{{Name: "a", Type: StringType()}},
			opts:    []SchemaOptions{{Functions: []FunctionSpec{{Name: "bad..fn", ReturnType: TypeBool}}}},
			wantErr: ErrInvalidSchema,
		},
		{
			name:   "duplicate function",
			fields: []FieldSpec{{Name: "a", Type: StringType()}},
			opts: []SchemaOptions{{Functions: []FunctionSpec{
				{Name: "f", ReturnType: TypeBool},
				{Name: "f", ReturnType: TypeBool},
			}}},
			wantErr: ErrInvalidSchema,
		},
		{
			name:    "invalid function return type",
			fields:  []FieldSpec{{Name: "a", Type: StringType()}},
			opts:    []SchemaOptions{{Functions: []FunctionSpec{{Name: "f"}}}},
			wantErr: ErrInvalidSchema,
		},
		{
			name:    "variadic function with zero params",
			fields:  []FieldSpec{{Name: "a", Type: StringType()}},
			opts:    []SchemaOptions{{Functions: []FunctionSpec{{Name: "f", ReturnType: TypeBool, Variadic: true}}}},
			wantErr: ErrInvalidSchema,
		},
		{
			name:    "invalid function param kind",
			fields:  []FieldSpec{{Name: "a", Type: StringType()}},
			opts:    []SchemaOptions{{Functions: []FunctionSpec{{Name: "f", ReturnType: TypeBool, Params: []ParamSpec{{Kind: ParamKind(9), Type: TypeString}}}}}},
			wantErr: ErrInvalidSchema,
		},
		{
			name:    "invalid function param type",
			fields:  []FieldSpec{{Name: "a", Type: StringType()}},
			opts:    []SchemaOptions{{Functions: []FunctionSpec{{Name: "f", ReturnType: TypeBool, Params: []ParamSpec{{Kind: ParamAny, Type: TypeUnspecified}}}}}},
			wantErr: ErrInvalidSchema,
		},
	}

	for _, tc := range errTests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewSchema(tc.fields, tc.opts...)
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("NewSchema error = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestSchemaNilSafety(t *testing.T) {
	var s *Schema
	if _, ok := s.Lookup("a"); ok {
		t.Errorf("nil Schema.Lookup returned ok")
	}
	if _, ok := s.Function("f"); ok {
		t.Errorf("nil Schema.Function returned ok")
	}
	if len(slices.Collect(s.Fields())) != 0 || len(slices.Collect(s.Functions())) != 0 || len(slices.Collect(s.GlobalFields())) != 0 {
		t.Errorf("nil Schema iterators should be empty")
	}

	var f *Field
	if f.Name() != "" || f.Path() != "" || f.Type() != TypeUnspecified || f.Elem() != nil || f.ValueField() != nil || f.KeyType() != TypeUnspecified || f.HasChildren() || f.HasDeclaredMapKeys() || f.HasMapKey("k") || f.HasEnumValue("A") {
		t.Errorf("nil Field returned unexpected non-zero value")
	}
	if _, ok := f.Child("a"); ok {
		t.Errorf("nil Field.Child returned ok")
	}
	if len(slices.Collect(f.Children())) != 0 || len(slices.Collect(f.EnumValues())) != 0 || len(slices.Collect(f.MapKeys())) != 0 {
		t.Errorf("nil Field iterators should be empty")
	}

	var fn *Function
	if fn.Name() != "" || fn.ParamLen() != 0 || fn.ReturnType() != TypeUnspecified || fn.Variadic() || fn.Param(0) != (ParamSpec{}) {
		t.Errorf("nil Function returned unexpected non-zero value")
	}
	if len(slices.Collect(fn.Params())) != 0 {
		t.Errorf("nil Function.Params should be empty")
	}

	t.Run("MustNewSchema panics", func(t *testing.T) {
		defer func() {
			if r := recover(); r == nil {
				t.Errorf("MustNewSchema did not panic")
			}
		}()
		_ = MustNewSchema(nil)
	})
}

func TestValueConstructorsAndGetters(t *testing.T) {
	loc := time.FixedZone("EDT", -4*3600)
	ts := time.Date(2025, 3, 15, 10, 30, 0, 123000000, loc)
	tv := TimestampValue(ts)
	gotTS, ok := tv.AsTimestamp()
	if !ok || gotTS.Location() != time.UTC || !gotTS.Equal(ts) {
		t.Errorf("TimestampValue = (%v, %v), want normalized UTC", gotTS, ok)
	}
	zeroTV := TimestampValue(time.Time{})
	if z, ok := zeroTV.AsTimestamp(); !ok || !z.IsZero() {
		t.Errorf("zero TimestampValue = (%v, %v), want zero", z, ok)
	}

	vals := []struct {
		v       Value
		wantTyp ValueType
		wantStr string
	}{
		{StringValue("hi"), TypeString, `"hi"`},
		{Int64Value(-42), TypeInt64, "-42"},
		{Uint64Value(42), TypeUint64, "42"},
		{Float64Value(2.5), TypeFloat64, "2.5"},
		{BoolValue(true), TypeBool, "true"},
		{EnumValue("ACTIVE"), TypeEnum, "ACTIVE"},
		{tv, TypeTimestamp, "2025-03-15T14:30:00.123Z"},
		{DurationValue(1500 * time.Millisecond), TypeDuration, "1.5s"},
		{DurationValue(-2 * time.Second), TypeDuration, "-2s"},
		{DurationValue(time.Duration(math.MinInt64)), TypeDuration, "-9223372036.854775808s"},
		{NullValue(), TypeUnspecified, "null"},
	}
	for _, tc := range vals {
		if tc.v.Type() != tc.wantTyp {
			t.Errorf("%v.Type() = %v, want %v", tc.v, tc.v.Type(), tc.wantTyp)
		}
		if tc.v.String() != tc.wantStr {
			t.Errorf("%v.String() = %q, want %q", tc.v, tc.v.String(), tc.wantStr)
		}
		same := tc.v
		if !tc.v.Equal(same) {
			t.Errorf("%v not equal to itself", tc.v)
		}
	}
	if !NullValue().IsNull() || NullValue().Any() != nil {
		t.Errorf("NullValue invariants violated")
	}
	if s, ok := StringValue("x").AsString(); !ok || s != "x" {
		t.Errorf("AsString failed")
	}
	if _, ok := Int64Value(1).AsString(); ok {
		t.Errorf("AsString on int64 should fail")
	}
	if n, ok := Int64Value(-7).AsInt64(); !ok || n != -7 || Int64Value(-7).Any() != int64(-7) {
		t.Errorf("AsInt64 failed")
	}
	if n, ok := Uint64Value(7).AsUint64(); !ok || n != 7 || Uint64Value(7).Any() != uint64(7) {
		t.Errorf("AsUint64 failed")
	}
	if f, ok := Float64Value(1.25).AsFloat64(); !ok || f != 1.25 || Float64Value(1.25).Any() != 1.25 {
		t.Errorf("AsFloat64 failed")
	}
	if b, ok := BoolValue(true).AsBool(); !ok || !b || BoolValue(true).Any() != true {
		t.Errorf("AsBool failed")
	}
	if e, ok := EnumValue("A").AsEnum(); !ok || e != "A" || EnumValue("A").Any() != "A" {
		t.Errorf("AsEnum failed")
	}
	if d, ok := DurationValue(time.Second).AsDuration(); !ok || d != time.Second || DurationValue(time.Second).Any() != time.Second {
		t.Errorf("AsDuration failed")
	}
}

func TestWildcardPattern(t *testing.T) {
	tests := []struct {
		raw      string
		wantKind WildcardKind
		wantVal  string
		matches  []string
		misses   []string
	}{
		{raw: "", wantKind: WildcardNone, wantVal: "", matches: []string{""}, misses: []string{"a"}},
		{raw: "foo", wantKind: WildcardNone, wantVal: "foo", matches: []string{"foo"}, misses: []string{"foobar", "barfoo"}},
		{raw: "a*b", wantKind: WildcardNone, wantVal: "a*b", matches: []string{"a*b"}, misses: []string{"axb"}},
		{raw: "*", wantKind: WildcardAny, wantVal: "", matches: []string{"", "anything"}, misses: nil},
		{raw: "**", wantKind: WildcardAny, wantVal: "", matches: []string{"", "anything"}, misses: nil},
		{raw: "foo*", wantKind: WildcardPrefix, wantVal: "foo", matches: []string{"foo", "foobar"}, misses: []string{"xfoo"}},
		{raw: "*.foo", wantKind: WildcardSuffix, wantVal: ".foo", matches: []string{".foo", "bar.foo"}, misses: []string{"foo", ".foobar"}},
		{raw: "*foo*", wantKind: WildcardContains, wantVal: "foo", matches: []string{"foo", "xfooy"}, misses: []string{"bar"}},
	}
	for _, tc := range tests {
		p := ParseWildcard(tc.raw)
		if p.Kind() != tc.wantKind || p.Value() != tc.wantVal || p.Raw() != tc.raw || p.String() != tc.raw {
			t.Errorf("ParseWildcard(%q) = (%v, %q, %q), want (%v, %q)", tc.raw, p.Kind(), p.Value(), p.Raw(), tc.wantKind, tc.wantVal)
		}
		if p.IsWildcard() != (tc.wantKind != WildcardNone) {
			t.Errorf("ParseWildcard(%q).IsWildcard() = %v", tc.raw, p.IsWildcard())
		}
		for _, m := range tc.matches {
			if !p.Match(m) {
				t.Errorf("ParseWildcard(%q).Match(%q) = false, want true", tc.raw, m)
			}
		}
		for _, m := range tc.misses {
			if p.Match(m) {
				t.Errorf("ParseWildcard(%q).Match(%q) = true, want false", tc.raw, m)
			}
		}
	}
}

func BenchmarkNewSchema(b *testing.B) {
	fields := []FieldSpec{
		{Name: "id", Type: StringType()},
		{Name: "status", Type: EnumType("ACTIVE", "PAUSED", "ARCHIVED")},
		{Name: "priority", Type: Int64Type()},
		{Name: "score", Type: Float64Type()},
		{Name: "archived", Type: BoolType()},
		{Name: "create_time", Type: TimestampType()},
		{Name: "ttl", Type: DurationType()},
		{Name: "tags", Type: RepeatedType(StringType())},
		{Name: "labels", Type: MapTypeWithKeys(TypeString, StringType(), "env", "region")},
		{Name: "author", Type: MessageType(
			FieldSpec{Name: "given_name", Type: StringType()},
			FieldSpec{Name: "family_name", Type: StringType()},
		)},
	}
	b.ReportAllocs()
	for b.Loop() {
		s, err := NewSchema(fields, SchemaOptions{CamelCaseAliases: true})
		if err != nil || s == nil {
			b.Fatal(err)
		}
	}
}

var _ = cmp.Diff
