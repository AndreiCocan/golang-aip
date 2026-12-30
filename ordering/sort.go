package ordering

import (
	"bytes"
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Value is an immutable typed field value returned by an extraction callback
// during [Compare] and [Sort], or compared directly with [CompareValues].
type Value struct {
	kind   ValueType
	isNull bool
	str    string
	i64    int64
	u64    uint64
	f64    float64
	b      bool
	ts     time.Time
	dur    time.Duration
	raw    []byte
	custom any
}

// NullValue returns a [Value] representing a missing or SQL NULL value.
func NullValue() Value {
	return Value{isNull: true}
}

// StringValue returns a [Value] holding string s.
func StringValue(s string) Value {
	return Value{kind: TypeString, str: s}
}

// Int64Value returns a [Value] holding signed integer n.
func Int64Value(n int64) Value {
	return Value{kind: TypeInt64, i64: n}
}

// Uint64Value returns a [Value] holding unsigned integer n.
func Uint64Value(n uint64) Value {
	return Value{kind: TypeUint64, u64: n}
}

// Float64Value returns a [Value] holding 64-bit floating-point number f.
func Float64Value(f float64) Value {
	return Value{kind: TypeFloat64, f64: f}
}

// BoolValue returns a [Value] holding boolean b.
func BoolValue(b bool) Value {
	return Value{kind: TypeBool, b: b}
}

// TimestampValue returns a [Value] holding timestamp t. Non-zero timestamps are
// normalized to UTC with monotonic clock readings stripped via t.UTC().Round(0).
func TimestampValue(t time.Time) Value {
	if !t.IsZero() {
		t = t.UTC().Round(0)
	}
	return Value{kind: TypeTimestamp, ts: t}
}

// DurationValue returns a [Value] holding duration d.
func DurationValue(d time.Duration) Value {
	return Value{kind: TypeDuration, dur: d}
}

// EnumValue returns a [Value] holding enum name.
func EnumValue(name string) Value {
	return Value{kind: TypeEnum, str: name}
}

// BytesValue returns a [Value] holding a defensive copy of b. A nil slice produces
// a non-null empty byte slice ([]byte{}).
func BytesValue(b []byte) Value {
	if len(b) == 0 {
		return Value{kind: TypeBytes, raw: []byte{}}
	}
	cp := make([]byte, len(b))
	copy(cp, b)
	return Value{kind: TypeBytes, raw: cp}
}

// CustomValue returns a [Value] holding an opaque application-defined value v.
func CustomValue(v any) Value {
	return Value{kind: TypeCustom, custom: v}
}

// Type returns the [ValueType] of v, or [TypeUnspecified] for null or zero values.
func (v Value) Type() ValueType {
	return v.kind
}

// IsNull reports whether v was constructed with [NullValue].
func (v Value) IsNull() bool {
	return v.isNull
}

// AsString returns the underlying string if v has type [TypeString].
func (v Value) AsString() (string, bool) {
	if v.kind != TypeString {
		return "", false
	}
	return v.str, true
}

// AsInt64 returns the underlying int64 if v has type [TypeInt64].
func (v Value) AsInt64() (int64, bool) {
	if v.kind != TypeInt64 {
		return 0, false
	}
	return v.i64, true
}

// AsUint64 returns the underlying uint64 if v has type [TypeUint64].
func (v Value) AsUint64() (uint64, bool) {
	if v.kind != TypeUint64 {
		return 0, false
	}
	return v.u64, true
}

// AsFloat64 returns the underlying float64 if v has type [TypeFloat64].
func (v Value) AsFloat64() (float64, bool) {
	if v.kind != TypeFloat64 {
		return 0, false
	}
	return v.f64, true
}

// AsBool returns the underlying bool if v has type [TypeBool].
func (v Value) AsBool() (bool, bool) {
	if v.kind != TypeBool {
		return false, false
	}
	return v.b, true
}

// AsTimestamp returns the underlying UTC timestamp if v has type [TypeTimestamp].
func (v Value) AsTimestamp() (time.Time, bool) {
	if v.kind != TypeTimestamp {
		return time.Time{}, false
	}
	return v.ts, true
}

// AsDuration returns the underlying duration if v has type [TypeDuration].
func (v Value) AsDuration() (time.Duration, bool) {
	if v.kind != TypeDuration {
		return 0, false
	}
	return v.dur, true
}

// AsEnum returns the underlying enum name if v has type [TypeEnum].
func (v Value) AsEnum() (string, bool) {
	if v.kind != TypeEnum {
		return "", false
	}
	return v.str, true
}

// AsBytes returns a defensive copy of the underlying byte slice if v has type [TypeBytes].
func (v Value) AsBytes() ([]byte, bool) {
	if v.kind != TypeBytes {
		return nil, false
	}
	if len(v.raw) == 0 {
		return []byte{}, true
	}
	cp := make([]byte, len(v.raw))
	copy(cp, v.raw)
	return cp, true
}

// AsCustom returns the underlying custom value if v has type [TypeCustom].
func (v Value) AsCustom() (any, bool) {
	if v.kind != TypeCustom {
		return nil, false
	}
	return v.custom, true
}

// ValueComparator orders two non-null [Value] inputs in ascending order, returning a
// negative number if a < b, zero if a == b, or a positive number if a > b.
// Null placement and descending direction reversal are handled by [Compare] and [Sort].
type ValueComparator func(a, b Value) int

// CompareValues compares two [Value] inputs using their natural ascending order:
// numeric, string, enum, and duration values use [cmp.Compare] (providing a total order
// for float64 NaN), timestamps use [time.Time.Compare], byte slices use [bytes.Compare],
// and booleans order false before true.
//
// Two null values compare equal (0, nil). Comparing a null with a non-null value, mismatched
// types, or uninitialized values returns [ErrSortTypeMismatch]. Comparing [TypeCustom] values
// returns [ErrMissingComparator].
func CompareValues(a, b Value) (int, error) {
	if a.isNull && b.isNull {
		return 0, nil
	}
	if a.isNull || b.isNull {
		return 0, fmt.Errorf("%w: cannot compare null with non-null value without a NullsOrder", ErrSortTypeMismatch)
	}
	if a.kind != b.kind {
		return 0, fmt.Errorf("%w: cannot compare %s with %s", ErrSortTypeMismatch, a.kind, b.kind)
	}
	switch a.kind {
	case TypeString, TypeEnum:
		return cmp.Compare(a.str, b.str), nil
	case TypeInt64:
		return cmp.Compare(a.i64, b.i64), nil
	case TypeUint64:
		return cmp.Compare(a.u64, b.u64), nil
	case TypeFloat64:
		return cmp.Compare(a.f64, b.f64), nil
	case TypeBool:
		return compareBool(a.b, b.b), nil
	case TypeTimestamp:
		return a.ts.Compare(b.ts), nil
	case TypeDuration:
		return cmp.Compare(a.dur, b.dur), nil
	case TypeBytes:
		return bytes.Compare(a.raw, b.raw), nil
	case TypeCustom:
		return 0, fmt.Errorf("%w: custom values require a ValueComparator", ErrMissingComparator)
	default:
		return 0, fmt.Errorf("%w: unsupported value type %s", ErrSortTypeMismatch, a.kind)
	}
}

func compareBool(a, b bool) int {
	if a == b {
		return 0
	}
	if !a {
		return -1
	}
	return 1
}

type clauseComparators struct {
	inline   [inlineClauseCap]ValueComparator
	overflow []ValueComparator
}

func (cc *clauseComparators) at(i int) ValueComparator {
	if i < inlineClauseCap {
		return cc.inline[i]
	}
	return cc.overflow[i-inlineClauseCap]
}

func (cc *clauseComparators) set(i int, fn ValueComparator) {
	if i < inlineClauseCap {
		cc.inline[i] = fn
		return
	}
	cc.overflow[i-inlineClauseCap] = fn
}

// SortOptions configures per-call comparator overrides for [Compare] and [Sort].
//
// Blank paths, nil comparators, paths absent from the plan's schema, or passing
// more than one SortOptions struct fail with [ErrInvalidOption].
type SortOptions struct {
	// Comparators overrides natural or schema-level comparators keyed by field
	// path (or camelCase alias when enabled on the schema).
	Comparators map[string]ValueComparator
}

func buildComparatorOverrides(plan *Plan, opts []SortOptions) (map[string]ValueComparator, error) {
	if len(opts) > 1 {
		return nil, fmt.Errorf("%w: at most one SortOptions may be provided", ErrInvalidOption)
	}
	var overrides map[string]ValueComparator
	if len(opts) == 0 || len(opts[0].Comparators) == 0 {
		return overrides, nil
	}
	overrides = make(map[string]ValueComparator, len(opts[0].Comparators))
	for path, fn := range opts[0].Comparators {
		if strings.TrimSpace(path) == "" {
			return nil, fmt.Errorf("%w: comparator field path must be non-empty", ErrInvalidOption)
		}
		if fn == nil {
			return nil, fmt.Errorf("%w: comparator for field %q must not be nil", ErrInvalidOption, path)
		}
		if plan == nil || plan.schema == nil {
			return nil, fmt.Errorf("%w: unknown comparator field path %q", ErrInvalidOption, path)
		}
		field, found := plan.schema.Lookup(path)
		if !found {
			return nil, fmt.Errorf("%w: unknown comparator field path %q", ErrInvalidOption, path)
		}
		overrides[field.path] = fn
	}
	return overrides, nil
}

func prepareSort(plan *Plan, extractNil bool, opts []SortOptions) (clauseComparators, error) {
	overrides, err := buildComparatorOverrides(plan, opts)
	if err != nil {
		return clauseComparators{}, err
	}
	if extractNil {
		return clauseComparators{}, fmt.Errorf("%w: extract function must not be nil", ErrInvalidOption)
	}

	var comps clauseComparators
	if plan == nil || plan.clauseCount == 0 {
		return comps, nil
	}
	if plan.clauseCount > inlineClauseCap {
		comps.overflow = make([]ValueComparator, plan.clauseCount-inlineClauseCap)
	}
	for i := range plan.clauseCount {
		f := plan.clauseAt(i).field
		if f.valueType == TypeUnspecified {
			return clauseComparators{}, fmt.Errorf("%w: field %q has unspecified type", ErrSortTypeMismatch, f.path)
		}
		fn := f.compare
		if ov, ok := overrides[f.path]; ok {
			fn = ov
		}
		if f.valueType == TypeCustom && fn == nil {
			return clauseComparators{}, fmt.Errorf("%w: field %q requires a custom comparator", ErrMissingComparator, f.path)
		}
		comps.set(i, fn)
	}
	return comps, nil
}

func validateClauseValue(v Value, f *Field) error {
	if v.isNull {
		return nil
	}
	if v.kind != f.valueType {
		return fmt.Errorf("%w: field %q expected %s, got %s", ErrSortTypeMismatch, f.path, f.valueType, v.kind)
	}
	if f.valueType == TypeEnum {
		if _, ok := f.enumIndex[v.str]; !ok {
			return fmt.Errorf("%w: field %q has unknown enum value %q", ErrSortTypeMismatch, f.path, v.str)
		}
	}
	return nil
}

func compareNullValues(aNull, bNull bool, eff NullsOrder) int {
	if aNull && bNull {
		return 0
	}
	if aNull {
		if eff == NullsFirst {
			return -1
		}
		return 1
	}
	if eff == NullsFirst {
		return 1
	}
	return -1
}

func compareClauseValues(va, vb Value, c Clause, customCmp ValueComparator) int {
	if va.isNull || vb.isNull {
		return compareNullValues(va.isNull, vb.isNull, c.EffectiveNulls())
	}

	var res int
	switch {
	case customCmp != nil:
		res = customCmp(va, vb)
	case c.field.valueType == TypeEnum:
		res = cmp.Compare(c.field.enumIndex[va.str], c.field.enumIndex[vb.str])
	default:
		res = compareNaturalSameType(va, vb)
	}

	if c.dir == Desc {
		if res < 0 {
			return 1
		}
		if res > 0 {
			return -1
		}
		return 0
	}
	if res < 0 {
		return -1
	}
	if res > 0 {
		return 1
	}
	return 0
}

func compareNaturalSameType(a, b Value) int {
	switch a.kind {
	case TypeString:
		return cmp.Compare(a.str, b.str)
	case TypeInt64:
		return cmp.Compare(a.i64, b.i64)
	case TypeUint64:
		return cmp.Compare(a.u64, b.u64)
	case TypeFloat64:
		return cmp.Compare(a.f64, b.f64)
	case TypeBool:
		return compareBool(a.b, b.b)
	case TypeTimestamp:
		return a.ts.Compare(b.ts)
	case TypeDuration:
		return cmp.Compare(a.dur, b.dur)
	case TypeBytes:
		return bytes.Compare(a.raw, b.raw)
	default:
		return 0
	}
}

// Compare orders a and b according to plan, returning -1, 0, or 1.
//
// For each clause in plan, extract is called with the clause's canonical field path.
// Enum fields are ordered by their schema declaration index, null placement follows
// [Clause.EffectiveNulls], and custom comparators from [FieldSpec.Compare] or
// [SortOptions.Comparators] override natural ordering. A nil or empty plan returns
// (0, nil) after validating options and extract.
//
// Invalid options, more than one [SortOptions], or a nil extract callback return
// [ErrInvalidOption]. A [TypeCustom] clause without a comparator returns
// [ErrMissingComparator]. Active [TypeUnspecified] clauses or extracted values
// that do not match the clause's declared type or enum set return
// [ErrSortTypeMismatch].
func Compare[T any](plan *Plan, a, b T, extract func(T, string) Value, opts ...SortOptions) (int, error) {
	comps, err := prepareSort(plan, extract == nil, opts)
	if err != nil {
		return 0, err
	}
	if plan == nil || plan.clauseCount == 0 {
		return 0, nil
	}
	for i := range plan.clauseCount {
		c := plan.clauseAt(i)
		va := extract(a, c.field.path)
		if err := validateClauseValue(va, c.field); err != nil {
			return 0, err
		}
		vb := extract(b, c.field.path)
		if err := validateClauseValue(vb, c.field); err != nil {
			return 0, err
		}
		if res := compareClauseValues(va, vb, c, comps.at(i)); res != 0 {
			return res, nil
		}
	}
	return 0, nil
}

// Sort stably sorts items in place according to plan using [slices.SortStableFunc].
//
// Options, extract, active [TypeUnspecified] clauses, custom comparator presence,
// and all extracted value types and enum members across items are validated before
// sorting begins, even when len(items) <= 1, so items is never partially mutated
// on error. A nil or empty plan leaves items unchanged after validating options
// and extract.
func Sort[T any](items []T, plan *Plan, extract func(T, string) Value, opts ...SortOptions) error {
	comps, err := prepareSort(plan, extract == nil, opts)
	if err != nil {
		return err
	}
	if plan == nil || plan.clauseCount == 0 {
		return nil
	}
	for idx := range items {
		item := items[idx]
		for ci := range plan.clauseCount {
			f := plan.clauseAt(ci).field
			if err := validateClauseValue(extract(item, f.path), f); err != nil {
				return err
			}
		}
	}
	if len(items) <= 1 {
		return nil
	}
	slices.SortStableFunc(items, func(a, b T) int {
		for ci := range plan.clauseCount {
			c := plan.clauseAt(ci)
			if res := compareClauseValues(extract(a, c.field.path), extract(b, c.field.path), c, comps.at(ci)); res != 0 {
				return res
			}
		}
		return 0
	})
	return nil
}
