package ordering

import (
	"bytes"
	"cmp"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	gocmp "github.com/google/go-cmp/cmp"
)

func TestValueConstructorsAndAccessors(t *testing.T) {
	n := NullValue()
	if !n.IsNull() || n.Type() != TypeUnspecified {
		t.Errorf("NullValue() = (isNull=%v, type=%s), want (true, UNSPECIFIED)", n.IsNull(), n.Type())
	}
	if _, ok := n.AsString(); ok {
		t.Errorf("NullValue().AsString() = true, want false")
	}
	if _, ok := n.AsInt64(); ok {
		t.Errorf("NullValue().AsInt64() = true, want false")
	}
	if _, ok := n.AsUint64(); ok {
		t.Errorf("NullValue().AsUint64() = true, want false")
	}
	if _, ok := n.AsFloat64(); ok {
		t.Errorf("NullValue().AsFloat64() = true, want false")
	}
	if _, ok := n.AsBool(); ok {
		t.Errorf("NullValue().AsBool() = true, want false")
	}
	if _, ok := n.AsTimestamp(); ok {
		t.Errorf("NullValue().AsTimestamp() = true, want false")
	}
	if _, ok := n.AsDuration(); ok {
		t.Errorf("NullValue().AsDuration() = true, want false")
	}
	if _, ok := n.AsEnum(); ok {
		t.Errorf("NullValue().AsEnum() = true, want false")
	}
	if _, ok := n.AsBytes(); ok {
		t.Errorf("NullValue().AsBytes() = true, want false")
	}
	if _, ok := n.AsCustom(); ok {
		t.Errorf("NullValue().AsCustom() = true, want false")
	}

	if v, ok := StringValue("abc").AsString(); !ok || v != "abc" {
		t.Errorf("StringValue = (%q, %v)", v, ok)
	}
	if v, ok := Int64Value(-42).AsInt64(); !ok || v != -42 {
		t.Errorf("Int64Value = (%d, %v)", v, ok)
	}
	if v, ok := Uint64Value(42).AsUint64(); !ok || v != 42 {
		t.Errorf("Uint64Value = (%d, %v)", v, ok)
	}
	if v, ok := Float64Value(3.5).AsFloat64(); !ok || v != 3.5 {
		t.Errorf("Float64Value = (%v, %v)", v, ok)
	}
	if v, ok := BoolValue(true).AsBool(); !ok || !v {
		t.Errorf("BoolValue = (%v, %v)", v, ok)
	}
	if v, ok := DurationValue(5 * time.Second).AsDuration(); !ok || v != 5*time.Second {
		t.Errorf("DurationValue = (%v, %v)", v, ok)
	}
	if v, ok := EnumValue("ACTIVE").AsEnum(); !ok || v != "ACTIVE" {
		t.Errorf("EnumValue = (%q, %v)", v, ok)
	}
	if v, ok := CustomValue(123).AsCustom(); !ok || v != 123 {
		t.Errorf("CustomValue = (%v, %v)", v, ok)
	}

	loc := time.FixedZone("UTC+2", 2*3600)
	tsWithMono := time.Now().In(loc)
	tsVal := TimestampValue(tsWithMono)
	gotTS, ok := tsVal.AsTimestamp()
	if !ok {
		t.Fatalf("TimestampValue.AsTimestamp() = false")
	}
	if gotTS.Location() != time.UTC {
		t.Errorf("TimestampValue location = %v, want UTC", gotTS.Location())
	}
	if strings.Contains(gotTS.String(), "m=") {
		t.Errorf("TimestampValue retained monotonic clock: %s", gotTS.String())
	}
	zeroTS, ok := TimestampValue(time.Time{}).AsTimestamp()
	if !ok || !zeroTS.IsZero() {
		t.Errorf("TimestampValue(zero) = (%v, %v), want zero", zeroTS, ok)
	}

	src := []byte{1, 2, 3}
	bv := BytesValue(src)
	src[0] = 99
	gotB, ok := bv.AsBytes()
	if !ok || !bytes.Equal(gotB, []byte{1, 2, 3}) {
		t.Fatalf("BytesValue did not clone input: got %v", gotB)
	}
	gotB[0] = 77
	gotB2, _ := bv.AsBytes()
	if !bytes.Equal(gotB2, []byte{1, 2, 3}) {
		t.Fatalf("AsBytes did not return defensive copy: got %v", gotB2)
	}

	nilBytes := BytesValue(nil)
	if nilBytes.IsNull() || nilBytes.Type() != TypeBytes {
		t.Errorf("BytesValue(nil) = (isNull=%v, type=%s), want (false, BYTES)", nilBytes.IsNull(), nilBytes.Type())
	}
	emptyB, ok := nilBytes.AsBytes()
	if !ok || emptyB == nil || len(emptyB) != 0 {
		t.Errorf("BytesValue(nil).AsBytes() = (%#v, %v), want non-nil empty slice", emptyB, ok)
	}
}

func TestCompareValues(t *testing.T) {
	t1 := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	t2 := time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		name    string
		a, b    Value
		want    int
		wantErr error
	}{
		{name: "both null", a: NullValue(), b: NullValue(), want: 0},
		{name: "null non-null", a: NullValue(), b: StringValue("a"), wantErr: ErrSortTypeMismatch},
		{name: "type mismatch", a: Int64Value(1), b: StringValue("1"), wantErr: ErrSortTypeMismatch},
		{name: "zero value unsupported", a: Value{}, b: Value{}, wantErr: ErrSortTypeMismatch},
		{name: "custom missing comparator", a: CustomValue(1), b: CustomValue(2), wantErr: ErrMissingComparator},
		{name: "string", a: StringValue("a"), b: StringValue("b"), want: -1},
		{name: "int64", a: Int64Value(10), b: Int64Value(2), want: 1},
		{name: "uint64", a: Uint64Value(2), b: Uint64Value(10), want: -1},
		{name: "float64 normal", a: Float64Value(1.5), b: Float64Value(1.5), want: 0},
		{name: "float64 NaN vs -Inf", a: Float64Value(math.NaN()), b: Float64Value(math.Inf(-1)), want: -1},
		{name: "float64 NaN vs NaN", a: Float64Value(math.NaN()), b: Float64Value(math.NaN()), want: 0},
		{name: "bool false < true", a: BoolValue(false), b: BoolValue(true), want: -1},
		{name: "bool true > false", a: BoolValue(true), b: BoolValue(false), want: 1},
		{name: "bool equal", a: BoolValue(true), b: BoolValue(true), want: 0},
		{name: "timestamp", a: TimestampValue(t1), b: TimestampValue(t2), want: -1},
		{name: "duration", a: DurationValue(time.Minute), b: DurationValue(time.Second), want: 1},
		{name: "bytes", a: BytesValue([]byte{1, 2}), b: BytesValue([]byte{1, 3}), want: -1},
		{name: "enum lexicographic fallback", a: EnumValue("A"), b: EnumValue("B"), want: -1},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := CompareValues(tc.a, tc.b)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("CompareValues() err = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("CompareValues() unexpected err = %v", err)
			}
			if got != tc.want {
				t.Errorf("CompareValues() = %d, want %d", got, tc.want)
			}
		})
	}
}

type testRecord struct {
	id       string
	priority int64
	score    *float64
	status   string
	created  time.Time
	dur      time.Duration
	active   bool
	raw      []byte
	tag      string
	seq      int
}

func extractTestRecord(r testRecord, path string) Value {
	switch path {
	case "id":
		return StringValue(r.id)
	case "priority":
		return Int64Value(r.priority)
	case "score":
		if r.score == nil {
			return NullValue()
		}
		return Float64Value(*r.score)
	case "status":
		if r.status == "" {
			return NullValue()
		}
		return EnumValue(r.status)
	case "create_time":
		return TimestampValue(r.created)
	case "duration":
		return DurationValue(r.dur)
	case "active":
		return BoolValue(r.active)
	case "payload":
		return BytesValue(r.raw)
	case "tag":
		return CustomValue(r.tag)
	default:
		return NullValue()
	}
}

func TestSortAllTypesAndNullsOrder(t *testing.T) {
	t1 := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	t2 := time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC)
	t3 := time.Date(2025, 1, 3, 0, 0, 0, 0, time.UTC)

	schema := MustNewSchema(SchemaConfig{
		Fields: []FieldSpec{
			{Path: "id", Type: TypeString},
			{Path: "priority", Type: TypeInt64},
			{Path: "score", Type: TypeFloat64, Nulls: NullsDefault},
			{Path: "status", Type: TypeEnum, EnumValues: []string{"URGENT", "NORMAL", "LOW"}},
			{Path: "create_time", Type: TypeTimestamp},
			{Path: "duration", Type: TypeDuration},
			{Path: "active", Type: TypeBool},
			{Path: "payload", Type: TypeBytes},
			{Path: "tag", Type: TypeCustom},
		},
		TieBreaker: "id",
	})

	t.Run("enum declaration order and tie-breaker", func(t *testing.T) {
		items := []testRecord{
			{id: "b", status: "LOW"},
			{id: "c", status: "URGENT"},
			{id: "a", status: "URGENT"},
			{id: "d", status: "NORMAL"},
		}
		plan := schema.MustParse("status")
		if err := Sort(items, plan, extractTestRecord); err != nil {
			t.Fatalf("Sort() unexpected err: %v", err)
		}
		got := make([]string, len(items))
		for i, r := range items {
			got[i] = r.id
		}
		if diff := gocmp.Diff([]string{"a", "c", "d", "b"}, got); diff != "" {
			t.Errorf("enum order mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("nulls default matches postgres (ASC -> LAST, DESC -> FIRST)", func(t *testing.T) {
		base := []testRecord{
			{id: "n1", score: nil},
			{id: "v2", score: new(2.0)},
			{id: "v1", score: new(1.0)},
			{id: "nan", score: new(math.NaN())},
		}

		ascItems := slices.Clone(base)
		if err := Sort(ascItems, schema.MustParse("score"), extractTestRecord); err != nil {
			t.Fatalf("Sort asc err: %v", err)
		}
		gotAsc := []string{ascItems[0].id, ascItems[1].id, ascItems[2].id, ascItems[3].id}
		if diff := gocmp.Diff([]string{"nan", "v1", "v2", "n1"}, gotAsc); diff != "" {
			t.Errorf("ASC nulls default mismatch (-want +got):\n%s", diff)
		}

		descItems := slices.Clone(base)
		if err := Sort(descItems, schema.MustParse("score desc"), extractTestRecord); err != nil {
			t.Fatalf("Sort desc err: %v", err)
		}
		gotDesc := []string{descItems[0].id, descItems[1].id, descItems[2].id, descItems[3].id}
		if diff := gocmp.Diff([]string{"n1", "v2", "v1", "nan"}, gotDesc); diff != "" {
			t.Errorf("DESC nulls default mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("explicit NullsFirst and NullsLast override direction", func(t *testing.T) {
		nullSchema := MustNewSchema(SchemaConfig{
			Fields: []FieldSpec{
				{Path: "score_first", Type: TypeFloat64, Nulls: NullsFirst},
				{Path: "score_last", Type: TypeFloat64, Nulls: NullsLast},
				{Path: "id", Type: TypeString},
			},
		})
		extract := func(r testRecord, path string) Value {
			if path == "id" {
				return StringValue(r.id)
			}
			if r.score == nil {
				return NullValue()
			}
			return Float64Value(*r.score)
		}

		items1 := []testRecord{{id: "a", score: new(float64(1))}, {id: "n", score: nil}, {id: "b", score: new(float64(2))}}
		if err := Sort(items1, nullSchema.MustParse("score_first"), extract); err != nil {
			t.Fatalf("Sort score_first err: %v", err)
		}
		if got := []string{items1[0].id, items1[1].id, items1[2].id}; !slices.Equal(got, []string{"n", "a", "b"}) {
			t.Errorf("score_first ASC = %v, want [n a b]", got)
		}

		items2 := []testRecord{{id: "a", score: new(float64(1))}, {id: "n", score: nil}, {id: "b", score: new(float64(2))}}
		if err := Sort(items2, nullSchema.MustParse("score_last desc"), extract); err != nil {
			t.Fatalf("Sort score_last desc err: %v", err)
		}
		if got := []string{items2[0].id, items2[1].id, items2[2].id}; !slices.Equal(got, []string{"b", "a", "n"}) {
			t.Errorf("score_last DESC = %v, want [b a n]", got)
		}
	})

	t.Run("timestamps durations bools bytes and stability", func(t *testing.T) {
		items := []testRecord{
			{id: "1", created: t2, dur: 2 * time.Second, active: true, raw: []byte{2}, seq: 1},
			{id: "2", created: t1, dur: 1 * time.Second, active: false, raw: []byte{1}, seq: 2},
			{id: "3", created: t3, dur: 3 * time.Second, active: true, raw: []byte{3}, seq: 3},
		}
		if err := Sort(items, schema.MustParse("create_time desc"), extractTestRecord); err != nil {
			t.Fatalf("Sort timestamp err: %v", err)
		}
		if got := []string{items[0].id, items[1].id, items[2].id}; !slices.Equal(got, []string{"3", "1", "2"}) {
			t.Errorf("create_time desc = %v, want [3 1 2]", got)
		}
		if err := Sort(items, schema.MustParse("duration"), extractTestRecord); err != nil {
			t.Fatalf("Sort duration err: %v", err)
		}
		if got := []string{items[0].id, items[1].id, items[2].id}; !slices.Equal(got, []string{"2", "1", "3"}) {
			t.Errorf("duration asc = %v, want [2 1 3]", got)
		}
		if err := Sort(items, schema.MustParse("payload desc"), extractTestRecord); err != nil {
			t.Fatalf("Sort payload err: %v", err)
		}
		if got := []string{items[0].id, items[1].id, items[2].id}; !slices.Equal(got, []string{"3", "1", "2"}) {
			t.Errorf("payload desc = %v, want [3 1 2]", got)
		}

		stableSchema := MustNewSchema(SchemaConfig{Fields: []FieldSpec{{Path: "active", Type: TypeBool}}})
		stableItems := []testRecord{
			{id: "a", active: true, seq: 1},
			{id: "b", active: false, seq: 2},
			{id: "c", active: true, seq: 3},
			{id: "d", active: false, seq: 4},
		}
		if err := Sort(stableItems, stableSchema.MustParse("active"), extractTestRecord); err != nil {
			t.Fatalf("Sort bool err: %v", err)
		}
		if got := []string{stableItems[0].id, stableItems[1].id, stableItems[2].id, stableItems[3].id}; !slices.Equal(got, []string{"b", "d", "a", "c"}) {
			t.Errorf("stable bool sort = %v, want [b d a c]", got)
		}
	})

	t.Run("custom comparator min-int reversal safety and override", func(t *testing.T) {
		minIntCmp := func(a, b Value) int {
			sa, _ := a.AsCustom()
			sb, _ := b.AsCustom()
			c := cmp.Compare(len(sa.(string)), len(sb.(string)))
			if c < 0 {
				return math.MinInt
			}
			if c > 0 {
				return math.MaxInt
			}
			return 0
		}
		items := []testRecord{
			{id: "1", tag: "a"},
			{id: "2", tag: "ccc"},
			{id: "3", tag: "bb"},
		}
		plan := schema.MustParse("tag desc")
		if err := Sort(items, plan, extractTestRecord, SortOptions{Comparators: map[string]ValueComparator{"tag": minIntCmp}}); err != nil {
			t.Fatalf("Sort custom desc err: %v", err)
		}
		if got := []string{items[0].id, items[1].id, items[2].id}; !slices.Equal(got, []string{"2", "3", "1"}) {
			t.Errorf("custom minInt desc = %v, want [2 3 1]", got)
		}

		res, err := Compare(plan, testRecord{tag: "a"}, testRecord{tag: "ccc"}, extractTestRecord, SortOptions{Comparators: map[string]ValueComparator{"tag": minIntCmp}})
		if err != nil {
			t.Fatalf("Compare custom err: %v", err)
		}
		if res != 1 {
			t.Errorf("Compare(a, ccc) desc with math.MinInt comparator = %d, want 1", res)
		}
	})

	t.Run("schema comparator overridden by SortOptions.Comparators", func(t *testing.T) {
		s := MustNewSchema(SchemaConfig{
			Fields: []FieldSpec{
				{
					Path: "display_name",
					Type: TypeString,
					Compare: func(a, b Value) int {
						sa, _ := a.AsString()
						sb, _ := b.AsString()
						return strings.Compare(strings.ToLower(sa), strings.ToLower(sb))
					},
				},
			},
			CamelCaseAliases: true,
		})
		extract := func(v string, _ string) Value { return StringValue(v) }
		plan := s.MustParse("displayName")

		items1 := []string{"b", "A", "c"}
		if err := Sort(items1, plan, extract); err != nil {
			t.Fatalf("Sort schema comparator err: %v", err)
		}
		if !slices.Equal(items1, []string{"A", "b", "c"}) {
			t.Errorf("case-insensitive sort = %v, want [A b c]", items1)
		}

		items2 := []string{"b", "A", "c"}
		reverseCmp := func(a, b Value) int {
			sa, _ := a.AsString()
			sb, _ := b.AsString()
			return strings.Compare(sb, sa)
		}
		if err := Sort(items2, plan, extract, SortOptions{Comparators: map[string]ValueComparator{"displayName": reverseCmp}}); err != nil {
			t.Fatalf("Sort override err: %v", err)
		}
		if !slices.Equal(items2, []string{"c", "b", "A"}) {
			t.Errorf("override sort = %v, want [c b A]", items2)
		}
	})
}

func TestSortAndCompareValidationRefinements(t *testing.T) {
	schema := MustNewSchema(SchemaConfig{
		Fields: []FieldSpec{
			{Path: "priority", Type: TypeInt64},
			{Path: "status", Type: TypeEnum, EnumValues: []string{"A", "B"}},
			{Path: "custom", Type: TypeCustom},
			{Path: "untyped"},
		},
	})

	t.Run("option and extract errors fail even on len <= 1 or empty plan", func(t *testing.T) {
		plan := schema.MustParse("priority")
		single := []int{1}
		noop := func(i int, _ string) Value { return Int64Value(int64(i)) }

		if err := Sort(single, plan, nil); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("Sort(nil extract) = %v, want ErrInvalidOption", err)
		}
		if err := Sort(single, nil, nil); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("Sort(nil plan, nil extract) = %v, want ErrInvalidOption", err)
		}
		if err := Sort(single, plan, noop, SortOptions{}, SortOptions{}); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("Sort(>1 opts) = %v, want ErrInvalidOption", err)
		}
		if err := Sort(single, plan, noop, SortOptions{Comparators: map[string]ValueComparator{"": func(_, _ Value) int { return 0 }}}); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("Sort(empty path comparator) = %v, want ErrInvalidOption", err)
		}
		if err := Sort(single, plan, noop, SortOptions{Comparators: map[string]ValueComparator{"priority": nil}}); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("Sort(nil comparator) = %v, want ErrInvalidOption", err)
		}
		if err := Sort(single, plan, noop, SortOptions{Comparators: map[string]ValueComparator{"unknown": func(_, _ Value) int { return 0 }}}); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("Sort(unknown path comparator) = %v, want ErrInvalidOption", err)
		}
		if err := Sort(single, nil, noop, SortOptions{Comparators: map[string]ValueComparator{"priority": func(_, _ Value) int { return 0 }}}); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("Sort(nil plan with comparator) = %v, want ErrInvalidOption", err)
		}
		if _, err := Compare(plan, 1, 2, nil); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("Compare(nil extract) = %v, want ErrInvalidOption", err)
		}
		if _, err := Compare(plan, 1, 2, noop, SortOptions{}, SortOptions{}); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("Compare(>1 opts) = %v, want ErrInvalidOption", err)
		}
		if _, err := Compare(plan, 1, 2, noop, SortOptions{Comparators: map[string]ValueComparator{"unknown": func(_, _ Value) int { return 0 }}}); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("Compare(unknown path) = %v, want ErrInvalidOption", err)
		}
	})

	t.Run("active TypeUnspecified clause rejected upfront without mutating items", func(t *testing.T) {
		untypedPlan := schema.MustParse("priority, untyped")
		noop := func(i int, _ string) Value { return Int64Value(int64(i)) }
		items := []int{3, 1, 2}
		if err := Sort(items, untypedPlan, noop); !errors.Is(err, ErrSortTypeMismatch) {
			t.Errorf("Sort(untyped active clause) = %v, want ErrSortTypeMismatch", err)
		}
		if !slices.Equal(items, []int{3, 1, 2}) {
			t.Errorf("Sort(untyped active clause) mutated items: %v", items)
		}
		if err := Sort([]int(nil), untypedPlan, noop); !errors.Is(err, ErrSortTypeMismatch) {
			t.Errorf("Sort(empty slice, untyped active clause) = %v, want ErrSortTypeMismatch", err)
		}
		if _, err := Compare(untypedPlan, 1, 2, noop); !errors.Is(err, ErrSortTypeMismatch) {
			t.Errorf("Compare(untyped active clause) = %v, want ErrSortTypeMismatch", err)
		}

		typedPlan := schema.MustParse("priority")
		if err := Sort(items, typedPlan, noop); err != nil {
			t.Fatalf("Sort(typed clause on schema with inactive untyped field) err = %v", err)
		}
		if !slices.Equal(items, []int{1, 2, 3}) {
			t.Errorf("Sort(typed clause) = %v, want [1 2 3]", items)
		}
	})

	t.Run("missing custom comparator fails even on empty slice or len 1 or non-tying Compare", func(t *testing.T) {
		plan := schema.MustParse("priority, custom")
		extract := func(i int, path string) Value {
			if path == "priority" {
				return Int64Value(int64(i))
			}
			return CustomValue(i)
		}

		if err := Sort([]int(nil), plan, extract); !errors.Is(err, ErrMissingComparator) {
			t.Errorf("Sort(empty slice) = %v, want ErrMissingComparator", err)
		}
		if err := Sort([]int{1}, plan, extract); !errors.Is(err, ErrMissingComparator) {
			t.Errorf("Sort(len 1) = %v, want ErrMissingComparator", err)
		}
		if _, err := Compare(plan, 1, 2, extract); !errors.Is(err, ErrMissingComparator) {
			t.Errorf("Compare(non-tying) = %v, want ErrMissingComparator", err)
		}
	})

	t.Run("pre-sort validation catches len 1 and never partially mutates items", func(t *testing.T) {
		plan := schema.MustParse("priority, status")
		type row struct {
			id       int
			priority Value
			status   Value
		}
		extract := func(r row, path string) Value {
			if path == "priority" {
				return r.priority
			}
			return r.status
		}

		singleBad := []row{{id: 1, priority: StringValue("wrong"), status: EnumValue("A")}}
		if err := Sort(singleBad, plan, extract); !errors.Is(err, ErrSortTypeMismatch) {
			t.Errorf("Sort(single bad type) = %v, want ErrSortTypeMismatch", err)
		}

		singleBadEnum := []row{{id: 1, priority: Int64Value(1), status: EnumValue("UNKNOWN")}}
		if err := Sort(singleBadEnum, plan, extract); !errors.Is(err, ErrSortTypeMismatch) {
			t.Errorf("Sort(single bad enum) = %v, want ErrSortTypeMismatch", err)
		}

		original := []row{
			{id: 1, priority: Int64Value(30), status: EnumValue("A")},
			{id: 2, priority: Int64Value(10), status: EnumValue("B")},
			{id: 3, priority: Int64Value(20), status: EnumValue("A")},
			{id: 4, priority: Int64Value(5), status: EnumValue("INVALID")},
		}
		items := slices.Clone(original)
		err := Sort(items, plan, extract)
		if !errors.Is(err, ErrSortTypeMismatch) {
			t.Fatalf("Sort(bad tail item) = %v, want ErrSortTypeMismatch", err)
		}
		for i := range original {
			if items[i].id != original[i].id {
				t.Fatalf("Sort partially mutated items on error: got order [%d,%d,%d,%d], want [1,2,3,4]",
					items[0].id, items[1].id, items[2].id, items[3].id)
			}
		}

		if _, err := Compare(plan, original[0], original[3], extract); !errors.Is(err, ErrSortTypeMismatch) {
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
		}
		if _, err := Compare(plan, original[0], row{id: 5, priority: Int64Value(30), status: EnumValue("INVALID")}, extract); !errors.Is(err, ErrSortTypeMismatch) {
			t.Errorf("Compare(bad enum) = %v, want ErrSortTypeMismatch", err)
		}
	})

	t.Run("nil or empty plan is no-op", func(t *testing.T) {
		noop := func(i int, _ string) Value { return Int64Value(int64(i)) }
		items := []int{3, 1, 2}
		if err := Sort(items, nil, noop); err != nil {
			t.Fatalf("Sort(nil plan) err: %v", err)
		}
		if !slices.Equal(items, []int{3, 1, 2}) {
			t.Errorf("Sort(nil plan) mutated items: %v", items)
		}
		res, err := Compare(nil, 3, 1, noop)
		if err != nil || res != 0 {
			t.Errorf("Compare(nil plan) = (%d, %v), want (0, nil)", res, err)
		}
	})

	t.Run("uint64 sorting and Compare equality", func(t *testing.T) {
		uSchema := MustNewSchema(SchemaConfig{Fields: []FieldSpec{{Path: "size", Type: TypeUint64}}})
		plan := uSchema.MustParse("size desc")
		extract := func(u uint64, _ string) Value { return Uint64Value(u) }
		items := []uint64{10, math.MaxUint64, 0, 5}
		if err := Sort(items, plan, extract); err != nil {
			t.Fatalf("Sort uint64 err: %v", err)
		}
		if !slices.Equal(items, []uint64{math.MaxUint64, 10, 5, 0}) {
			t.Errorf("uint64 desc = %v", items)
		}
		eq, err := Compare(plan, 7, 7, extract)
		if err != nil || eq != 0 {
			t.Errorf("Compare(7, 7) = (%d, %v), want (0, nil)", eq, err)
		}
	})

	t.Run("overflow clauses (>4) comparator resolution", func(t *testing.T) {
		s := MustNewSchema(SchemaConfig{
			Fields: []FieldSpec{
				{Path: "c1", Type: TypeInt64},
				{Path: "c2", Type: TypeInt64},
				{Path: "c3", Type: TypeInt64},
				{Path: "c4", Type: TypeInt64},
				{Path: "c5", Type: TypeCustom},
			},
		})
		plan := s.MustParse("c1, c2, c3, c4, c5 desc")
		extract := func(n int, path string) Value {
			if path == "c5" {
				return CustomValue(n)
			}
			return Int64Value(0)
		}
		items := []int{1, 3, 2}
		err := Sort(items, plan, extract, SortOptions{
			Comparators: map[string]ValueComparator{
				"c5": func(a, b Value) int {
					va, _ := a.AsCustom()
					vb, _ := b.AsCustom()
					return cmp.Compare(va.(int), vb.(int))
				},
			},
		})
		if err != nil {
			t.Fatalf("Sort overflow clauses err: %v", err)
		}
		if !slices.Equal(items, []int{3, 2, 1}) {
			t.Errorf("overflow sort = %v, want [3 2 1]", items)
		}
	})
}

func BenchmarkSort(b *testing.B) {
	schema := MustNewSchema(SchemaConfig{
		Fields: []FieldSpec{
			{Path: "priority", Type: TypeInt64},
			{Path: "name", Type: TypeString},
			{Path: "id", Type: TypeString},
		},
		TieBreaker: "id",
	})
	plan := schema.MustParse("priority desc, name")
	type item struct {
		priority int64
		name     string
		id       string
	}
	template := make([]item, 64)
	for i := range template {
		template[i] = item{
			priority: int64(i % 7),
			name:     "item",
			id:       string(rune('a' + (63-i)%26)),
		}
	}
	work := make([]item, len(template))
	extract := func(it item, path string) Value {
		switch path {
		case "priority":
			return Int64Value(it.priority)
		case "name":
			return StringValue(it.name)
		case "id":
			return StringValue(it.id)
		default:
			return NullValue()
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		copy(work, template)
		if err := Sort(work, plan, extract); err != nil {
			b.Fatal(err)
		}
	}
}
