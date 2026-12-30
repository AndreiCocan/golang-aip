package filtering

import (
	"errors"
	"math"
	"regexp"
	"testing"
	"time"
)

type customMapLookup map[string]string

func (m customMapLookup) Lookup(key Value) (any, bool) {
	k, ok := key.AsString()
	if !ok {
		return nil, false
	}
	v, found := m[k]
	return v, found
}

func testEvalRow() MapResolver {
	return MapResolver{
		"name":         "Main.java",
		"display_name": "Victor Hugo",
		"age":          int64(35),
		"count":        uint64(100),
		"score":        float64(9.5),
		"active":       true,
		"create_time":  time.Date(2025, 1, 15, 12, 0, 0, 0, time.UTC),
		"ttl":          30 * time.Second,
		"status":       "ACTIVE",
		"author": MapResolver{
			"first_name": "Ada",
			"age":        int64(36),
			"address": MapResolver{
				"city": "London",
			},
			"tags": []string{"math", "computing"},
		},
		"tags": []string{"go", "systems", "cloud"},
		"nums": []int64{10, 20, 42},
		"items": []MapResolver{
			{"sku": "book", "qty": int64(2), "sub": MapResolver{"code": int64(101)}},
			{"sku": "pen", "qty": int64(5), "sub": MapResolver{"code": int64(202)}},
		},
		"labels":       map[string]string{"env": "prod", "region": "us-east1"},
		"known_labels": map[string]string{"env": "prod", "region": "us-east1"},
		"int_map":      map[int64]int64{1: 10, 2: 20},
		"uint_map":     map[uint64]string{10: "ten"},
		"bool_map":     map[bool]string{true: "yes"},
		"msg_map": map[string]MapResolver{
			"primary": {"owner": "alice", "level": int64(3)},
		},
		"meta":  map[string]any{"k": "v", "n": int64(7)},
		"extra": int64(99),
	}
}

func TestEvaluateEmptyAndNil(t *testing.T) {
	s := testCheckerSchema()
	var nilFilter *Filter
	if ok, err := nilFilter.Evaluate(testEvalRow()); err != nil || !ok {
		t.Errorf("nil.Evaluate() = (%v, %v), want (true, nil)", ok, err)
	}
	if _, err := nilFilter.Evaluate(testEvalRow(), EvalOptions{}, EvalOptions{}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("nil.Evaluate(>1 opts) = %v, want ErrInvalidOption", err)
	}
	emptyFilter := s.MustParse("")
	if ok, err := emptyFilter.Evaluate(testEvalRow()); err != nil || !ok {
		t.Errorf("empty.Evaluate() = (%v, %v), want (true, nil)", ok, err)
	}
	f := s.MustParse(`name = "x"`)
	if ok, err := f.Evaluate(nil); err != nil || ok {
		t.Errorf("Evaluate(nil target) = (%v, %v), want (false, nil)", ok, err)
	}
}

func TestEvaluateComparisonsAndOperators(t *testing.T) {
	s := testCheckerSchema(SchemaOptions{
		UndefinedMapKeys:  true,
		AllowBoolOrdering: true,
		AllowEnumOrdering: true,
	})
	row := testEvalRow()

	tests := []struct {
		filter string
		want   bool
	}{
		{`name = "Main.java"`, true},
		{`name != "Main.java"`, false},
		{`name = "*.java"`, true},
		{`name = "Main*"`, true},
		{`name = "*ain.ja*"`, true},
		{`name = "*"`, true},
		{`name != "*.go"`, true},
		{`name != "*.java"`, false},
		{`name > "A"`, true},
		{`age = 35 AND count >= 100 AND score > 9.0`, true},
		{`age < 30 OR score >= 9.5`, true},
		{`NOT active = false AND -age = 10`, true},
		{`create_time >= "2025-01-15T07:00:00-05:00"`, true},
		{`create_time > "2025-01-15T12:00:00Z"`, false},
		{`ttl = 30s AND ttl > 1.5s`, true},
		{`status = ACTIVE AND status > PENDING AND status < CLOSED`, true},
		{`active > false`, true},
		{`author.first_name = "Ada" AND author.address.city = "London"`, true},
		{`author != null`, true},
		{`empty_msg = null`, true},
		{`tags:* AND labels:* AND author:* AND author.first_name:*`, true},
		{`empty_msg:*`, false},
		{`tags:"go" AND tags:"sys*" AND NOT tags:"rust"`, true},
		{`nums:42 AND NOT nums:99`, true},
		{`items.sku:"pen" AND items.qty:5 AND items.sub.code:202 AND items.sub.code:*`, true},
		{`items.sub.code:999`, false},
		{`labels:env AND labels.env:* AND labels.env:prod AND labels.env:"pr*"`, true},
		{`labels:missing`, false},
		{`int_map.1 = 10 AND uint_map.10 = "ten" AND bool_map.true = "yes"`, true},
		{`msg_map.primary.owner:alice AND msg_map.primary.level >= 3`, true},
		{`meta.k = "v" AND meta.n = 7 AND extra = 99`, true},
		{`name:".java" AND name:"*.java"`, true},
		{`name:".go"`, false},
		{`age:35`, true},
		{`tags:("rust" OR "go") AND tags:(NOT "java") AND tags:(-"php")`, true},
		{`author:(first_name = "Ada" AND age = 36)`, true},
		{`Victor Hugo`, true},
		{`"Victor*" AND 35`, true},
		{`nonexistent_term`, false},
	}

	for _, tc := range tests {
		t.Run(tc.filter, func(t *testing.T) {
			f := s.MustParse(tc.filter)
			got, err := f.Evaluate(row)
			if err != nil {
				t.Fatalf("Evaluate(%q) error = %v", tc.filter, err)
			}
			if got != tc.want {
				t.Errorf("Evaluate(%q) = %v, want %v", tc.filter, got, tc.want)
			}
		})
	}
}

func TestEvaluateUnsetAncestors(t *testing.T) {
	s := testCheckerSchema(SchemaOptions{UndefinedMapKeys: true})
	row := MapResolver{
		"name":   "item",
		"labels": map[string]string{"region": "us"},
	}

	skipCases := []string{
		`author.first_name = "Ada"`,
		`author.first_name != "Ada"`,
		`author.first_name = ""`,
		`author.address.city != "NYC"`,
		`labels.env != "prod"`,
		`labels.env = ""`,
	}
	for _, raw := range skipCases {
		f := s.MustParse(raw)
		got, err := f.Evaluate(row)
		if err != nil {
			t.Fatalf("Evaluate(%q) error = %v", raw, err)
		}
		if got {
			t.Errorf("Evaluate(%q) with unset ancestor = true, want false", raw)
		}
	}

	fNotEq := s.MustParse(`author.first_name != "Ada"`)
	got, err := fNotEq.Evaluate(row, EvalOptions{DisableUnsetAncestorSkip: true})
	if err != nil || !got {
		t.Errorf("Evaluate with DisableUnsetAncestorSkip = (%v, %v), want (true, nil)", got, err)
	}

	fTopScalar := s.MustParse(`display_name != "Ada"`)
	got, err = fTopScalar.Evaluate(row)
	if err != nil || !got {
		t.Errorf("top-level unset scalar != should be true, got (%v, %v)", got, err)
	}
}

func TestEvaluateFunctionsAndResolvers(t *testing.T) {
	s := testCheckerSchema(SchemaOptions{GlobalFields: []string{"display_name", "tags"}})
	row := testEvalRow()

	regexHandler := func(args []Value) (Value, error) {
		str, _ := args[0].AsString()
		pat, _ := args[1].AsString()
		matched, err := regexp.MatchString(pat, str)
		if err != nil {
			return Value{}, err
		}
		return BoolValue(matched), nil
	}
	memHandler := func(args []Value) (Value, error) {
		raw, _ := args[0].AsString()
		if raw == "30mb" {
			return Int64Value(30), nil
		}
		return Int64Value(0), nil
	}
	cohortHandler := func(args []Value) (Value, error) {
		u, _ := args[0].AsString()
		return Int64Value(int64(len(u)) * 15), nil
	}

	f := s.MustParse(`regex(name, "^Main\\.java$") AND math.mem("30mb") >= 20 AND age <= cohort(author.first_name)`)
	got, err := f.Evaluate(
		row,
		EvalOptions{
			Functions: map[string]FunctionHandler{
				"regex":    regexHandler,
				"math.mem": memHandler,
				"cohort":   cohortHandler,
			},
		},
	)
	if err != nil || !got {
		t.Fatalf("Evaluate functions = (%v, %v), want (true, nil)", got, err)
	}

	if _, err := f.Evaluate(row); !errors.Is(err, ErrMissingFunctionHandler) {
		t.Errorf("expected ErrMissingFunctionHandler, got %v", err)
	}

	if _, err := f.Evaluate(row, EvalOptions{Functions: map[string]FunctionHandler{"": regexHandler}}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("empty handler name = %v, want ErrInvalidOption", err)
	}
	if _, err := f.Evaluate(row, EvalOptions{Functions: map[string]FunctionHandler{"regex": nil}}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("nil handler = %v, want ErrInvalidOption", err)
	}

	fGlobal := s.MustParse(`"Victor"`)
	if ok, err := fGlobal.Evaluate(row); err != nil || !ok {
		t.Errorf("restricted global field match = (%v, %v), want (true, nil)", ok, err)
	}
	fGlobalMiss := s.MustParse(`"Main.java"`)
	if ok, err := fGlobalMiss.Evaluate(row); err != nil || ok {
		t.Errorf("field excluded from GlobalFields should not match, got (%v, %v)", ok, err)
	}

	fnTarget := ResolverFunc(func(name string) (any, bool) {
		if name == "known_labels" {
			return customMapLookup{"env": "prod"}, true
		}
		return nil, false
	})
	fMapLookup := s.MustParse(`known_labels:env AND known_labels.env = "prod"`)
	if ok, err := fMapLookup.Evaluate(fnTarget); err != nil || !ok {
		t.Errorf("ResolverFunc + MapLookup = (%v, %v), want (true, nil)", ok, err)
	}

	badRow := MapResolver{"age": "not-a-number"}
	if _, err := s.MustParse(`age = 10`).Evaluate(badRow); !errors.Is(err, ErrEvalTypeMismatch) {
		t.Errorf("expected ErrEvalTypeMismatch, got %v", err)
	}

	sOrd := testCheckerSchema(SchemaOptions{AllowEnumOrdering: true})
	badEnumRow := MapResolver{"status": "UNKNOWN_RUNTIME"}
	if _, err := sOrd.MustParse(`status >= ACTIVE`).Evaluate(badEnumRow); !errors.Is(err, ErrEvalTypeMismatch) {
		t.Errorf("unknown runtime enum ordering = %v, want ErrEvalTypeMismatch", err)
	}

	type myIntSlice []int32
	type myMap map[string]int32
	sReflect := testCheckerSchema(SchemaOptions{UndefinedMapKeys: true})
	reflectRow := MapResolver{
		"nums":   myIntSlice{1, 2, 42},
		"labels": myMap{"env": 7},
	}
	if ok, err := sReflect.MustParse(`nums:42`).Evaluate(reflectRow); err != nil || !ok {
		t.Errorf("reflect slice has = (%v, %v), want (true, nil)", ok, err)
	}
	if ok, err := sReflect.MustParse(`labels:env`).Evaluate(reflectRow); err != nil || !ok {
		t.Errorf("reflect map key has = (%v, %v), want (true, nil)", ok, err)
	}
}

func TestEvaluateFloatNaN(t *testing.T) {
	s := testCheckerSchema(SchemaOptions{
		Functions: []FunctionSpec{
			{Name: "nan_fn", ReturnType: TypeFloat64},
		},
	})
	nanOpts := EvalOptions{
		Functions: map[string]FunctionHandler{
			"nan_fn": func([]Value) (Value, error) {
				return Float64Value(math.NaN()), nil
			},
		},
	}
	row := MapResolver{
		"score": math.NaN(),
		"extra": math.NaN(),
	}

	tests := []struct {
		filter string
		want   bool
	}{
		{`score = 5.0`, false},
		{`score != 5.0`, true},
		{`score < 5.0`, false},
		{`score <= 5.0`, false},
		{`score > 5.0`, false},
		{`score >= 5.0`, false},
		{`score = nan_fn()`, false},
		{`score != nan_fn()`, true},
		{`score <= nan_fn()`, false},
		{`extra = 5`, false},
		{`extra != 5`, true},
		{`extra < 5`, false},
		{`extra <= 5`, false},
		{`extra > 5`, false},
		{`extra >= 5`, false},
		{`extra:5`, false},
		{`extra = 5.0`, false},
		{`extra != 5.0`, true},
		{`extra < 5.0`, false},
		{`extra <= 5.0`, false},
		{`extra > 5.0`, false},
		{`extra >= 5.0`, false},
	}

	for _, tc := range tests {
		t.Run(tc.filter, func(t *testing.T) {
			f := s.MustParse(tc.filter)
			got, err := f.Evaluate(row, nanOpts)
			if err != nil {
				t.Fatalf("Evaluate(%q) error = %v", tc.filter, err)
			}
			if got != tc.want {
				t.Errorf("Evaluate(%q) = %v, want %v", tc.filter, got, tc.want)
			}
		})
	}
}

func TestEvaluateNumericSliceTypeMismatch(t *testing.T) {
	s := MustNewSchema([]FieldSpec{
		{Name: "int_list", Type: RepeatedType(Int64Type())},
		{Name: "uint_list", Type: RepeatedType(Uint64Type())},
		{Name: "float_list", Type: RepeatedType(Float64Type())},
		{Name: "any_list", Type: RepeatedType(AnyType())},
	})

	mismatchCases := []struct {
		name   string
		filter string
		row    MapResolver
	}{
		{name: "uint64 slice for int64 field", filter: `int_list:1`, row: MapResolver{"int_list": []uint64{1}}},
		{name: "max uint64 slice for int64 field", filter: `int_list:-1`, row: MapResolver{"int_list": []uint64{math.MaxUint64}}},
		{name: "float64 slice for int64 field", filter: `int_list:1`, row: MapResolver{"int_list": []float64{1.9}}},
		{name: "any slice uint64 for int64 field", filter: `int_list:1`, row: MapResolver{"int_list": []any{uint64(1)}}},
		{name: "any slice float64 for int64 field", filter: `int_list:1`, row: MapResolver{"int_list": []any{float64(1.9)}}},
		{name: "int slice for uint64 field", filter: `uint_list:1`, row: MapResolver{"uint_list": []int{1}}},
		{name: "int64 slice for uint64 field", filter: `uint_list:1`, row: MapResolver{"uint_list": []int64{1}}},
		{name: "negative int64 slice for uint64 field", filter: `uint_list:1`, row: MapResolver{"uint_list": []int64{-1}}},
		{name: "float64 slice for uint64 field", filter: `uint_list:1`, row: MapResolver{"uint_list": []float64{1.9}}},
		{name: "any slice int64 for uint64 field", filter: `uint_list:1`, row: MapResolver{"uint_list": []any{int64(1)}}},
		{name: "any slice float64 for uint64 field", filter: `uint_list:1`, row: MapResolver{"uint_list": []any{float64(1.9)}}},
	}

	for _, tc := range mismatchCases {
		t.Run(tc.name, func(t *testing.T) {
			f := s.MustParse(tc.filter)
			if _, err := f.Evaluate(tc.row); !errors.Is(err, ErrEvalTypeMismatch) {
				t.Errorf("Evaluate(%q) error = %v, want ErrEvalTypeMismatch", tc.filter, err)
			}
		})
	}

	validCases := []struct {
		name   string
		filter string
		row    MapResolver
		want   bool
	}{
		{name: "int slice for int64 field", filter: `int_list:42`, row: MapResolver{"int_list": []int{1, 42}}, want: true},
		{name: "int64 slice for int64 field", filter: `int_list:42`, row: MapResolver{"int_list": []int64{42}}, want: true},
		{name: "uint64 slice for uint64 field", filter: `uint_list:42`, row: MapResolver{"uint_list": []uint64{42}}, want: true},
		{name: "int slice for float64 field", filter: `float_list:42`, row: MapResolver{"float_list": []int{42}}, want: true},
		{name: "uint64 slice for float64 field", filter: `float_list:42`, row: MapResolver{"float_list": []uint64{42}}, want: true},
		{name: "float64 slice for float64 field", filter: `float_list:42.5`, row: MapResolver{"float_list": []float64{42.5}}, want: true},
		{name: "uint64 slice for any field", filter: `any_list:5`, row: MapResolver{"any_list": []uint64{5}}, want: true},
		{name: "float64 slice for any field", filter: `any_list:5`, row: MapResolver{"any_list": []float64{5.0}}, want: true},
		{name: "NaN float64 slice for any field", filter: `any_list:5`, row: MapResolver{"any_list": []float64{math.NaN()}}, want: false},
	}

	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			f := s.MustParse(tc.filter)
			got, err := f.Evaluate(tc.row)
			if err != nil {
				t.Fatalf("Evaluate(%q) error = %v", tc.filter, err)
			}
			if got != tc.want {
				t.Errorf("Evaluate(%q) = %v, want %v", tc.filter, got, tc.want)
			}
		})
	}
}

func TestEvaluateFunctionReturnTypeValidation(t *testing.T) {
	s := testCheckerSchema(SchemaOptions{
		Functions: []FunctionSpec{
			{Name: "any_fn", ReturnType: TypeAny},
		},
	})
	row := testEvalRow()

	fLeft := s.MustParse(`math.mem("30mb") >= 20`)
	if _, err := fLeft.Evaluate(row, EvalOptions{Functions: map[string]FunctionHandler{
		"math.mem": func([]Value) (Value, error) {
			return StringValue("30"), nil
		},
	}}); !errors.Is(err, ErrEvalTypeMismatch) {
		t.Errorf("mismatched left function return = %v, want ErrEvalTypeMismatch", err)
	}

	fRight := s.MustParse(`age <= cohort(author.first_name)`)
	if _, err := fRight.Evaluate(row, EvalOptions{Functions: map[string]FunctionHandler{
		"cohort": func([]Value) (Value, error) {
			return BoolValue(true), nil
		},
	}}); !errors.Is(err, ErrEvalTypeMismatch) {
		t.Errorf("mismatched right function return = %v, want ErrEvalTypeMismatch", err)
	}

	fNull := s.MustParse(`math.mem("30mb") = null`)
	if ok, err := fNull.Evaluate(row, EvalOptions{Functions: map[string]FunctionHandler{
		"math.mem": func([]Value) (Value, error) {
			return NullValue(), nil
		},
	}}); err != nil || !ok {
		t.Errorf("NullValue function return = (%v, %v), want (true, nil)", ok, err)
	}

	fAny := s.MustParse(`any_fn() = "ok"`)
	if ok, err := fAny.Evaluate(row, EvalOptions{Functions: map[string]FunctionHandler{
		"any_fn": func([]Value) (Value, error) {
			return StringValue("ok"), nil
		},
	}}); err != nil || !ok {
		t.Errorf("TypeAny function return = (%v, %v), want (true, nil)", ok, err)
	}
}

func TestEvaluateNullValueFromResolver(t *testing.T) {
	s := testCheckerSchema()
	target := ResolverFunc(func(name string) (any, bool) {
		if name == "name" {
			return NullValue(), true
		}
		return nil, false
	})

	tests := []struct {
		filter string
		want   bool
	}{
		{`name = null`, true},
		{`name != null`, false},
		{`name != "Ada"`, true},
		{`name = ""`, true},
		{`name:*`, false},
	}

	for _, tc := range tests {
		t.Run(tc.filter, func(t *testing.T) {
			f := s.MustParse(tc.filter)
			got, err := f.Evaluate(target)
			if err != nil {
				t.Fatalf("Evaluate(%q) error = %v", tc.filter, err)
			}
			if got != tc.want {
				t.Errorf("Evaluate(%q) = %v, want %v", tc.filter, got, tc.want)
			}
		})
	}
}

func TestEvaluateRepeatedMapKeyPresenceZeroValue(t *testing.T) {
	s := MustNewSchema([]FieldSpec{
		{Name: "items", Type: RepeatedType(MessageType(
			FieldSpec{Name: "attrs", Type: MapType(TypeString, StringType())},
			FieldSpec{Name: "counts", Type: MapType(TypeString, Int64Type())},
			FieldSpec{Name: "dyn", Type: MapType(TypeString, AnyType())},
		))},
	}, SchemaOptions{UndefinedMapKeys: true})

	row := MapResolver{
		"items": []MapResolver{
			{
				"attrs":  map[string]string{"k": ""},
				"counts": map[string]int64{"n": 0},
				"dyn":    map[string]any{"nilkey": nil, "zero": ""},
			},
		},
	}

	tests := []struct {
		filter string
		want   bool
	}{
		{`items.attrs.k:*`, true},
		{`items.attrs.missing:*`, false},
		{`items.counts.n:*`, true},
		{`items.counts.missing:*`, false},
		{`items.dyn.nilkey:*`, false},
		{`items.dyn.zero:*`, true},
	}

	for _, tc := range tests {
		t.Run(tc.filter, func(t *testing.T) {
			f := s.MustParse(tc.filter)
			got, err := f.Evaluate(row)
			if err != nil {
				t.Fatalf("Evaluate(%q) error = %v", tc.filter, err)
			}
			if got != tc.want {
				t.Errorf("Evaluate(%q) = %v, want %v", tc.filter, got, tc.want)
			}
		})
	}
}

func BenchmarkEvaluateSimple(b *testing.B) {
	s := testCheckerSchema()
	f := s.MustParse(`status = "ACTIVE"`)
	row := testEvalRow()
	b.ReportAllocs()
	for b.Loop() {
		ok, err := f.Evaluate(row)
		if err != nil || !ok {
			b.Fatal(err)
		}
	}
}

func BenchmarkEvaluateComplex(b *testing.B) {
	s := testCheckerSchema(SchemaOptions{UndefinedMapKeys: true})
	f := s.MustParse(`(status = "ACTIVE" OR age >= 40) AND NOT active = false AND score > 5.0 AND tags:"go" AND labels.env:prod`)
	row := testEvalRow()
	b.ReportAllocs()
	for b.Loop() {
		ok, err := f.Evaluate(row)
		if err != nil || !ok {
			b.Fatal(err)
		}
	}
}

func BenchmarkEvaluateTraversal(b *testing.B) {
	s := testCheckerSchema(SchemaOptions{UndefinedMapKeys: true})
	f := s.MustParse(`author.address.city = "London" AND msg_map.primary.level >= 3 AND items.sub.code:202`)
	row := testEvalRow()
	b.ReportAllocs()
	for b.Loop() {
		ok, err := f.Evaluate(row)
		if err != nil || !ok {
			b.Fatal(err)
		}
	}
}
