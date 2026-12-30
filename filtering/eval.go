package filtering

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"time"
)

var (
	// ErrMissingFunctionHandler reports that [Filter.Evaluate] encountered a
	// function call without a corresponding handler in [EvalOptions.Functions].
	ErrMissingFunctionHandler = errors.New("filtering: missing function handler")
	// ErrEvalTypeMismatch reports that a value returned by a [Resolver], [MapLookup],
	// or [FunctionHandler] does not match the type declared by the [Schema].
	ErrEvalTypeMismatch = errors.New("filtering: evaluation type mismatch")
)

// Resolver looks up canonical field values on a target resource during [Filter.Evaluate].
// Nested message fields may themselves implement Resolver or be map[string]any.
type Resolver interface {
	Resolve(name string) (any, bool)
}

// ResolverFunc adapts a plain function to the [Resolver] interface.
// A nil ResolverFunc safely resolves all fields as absent.
type ResolverFunc func(name string) (any, bool)

// Resolve calls f(name), or returns (nil, false) if f is nil.
func (f ResolverFunc) Resolve(name string) (any, bool) {
	if f == nil {
		return nil, false
	}
	return f(name)
}

// MapResolver implements [Resolver] backed by a map keyed by canonical field name.
// A nil MapResolver safely resolves all fields as absent.
type MapResolver map[string]any

// Resolve looks up name in m, returning (nil, false) if m is nil or name is absent.
func (m MapResolver) Resolve(name string) (any, bool) {
	if m == nil {
		return nil, false
	}
	v, ok := m[name]
	return v, ok
}

// MapLookup provides typed key lookup for custom map containers during [Filter.Evaluate].
type MapLookup interface {
	Lookup(key Value) (any, bool)
}

// FunctionHandler executes a schema-declared extension function during [Filter.Evaluate].
type FunctionHandler func(args []Value) (Value, error)

// EvalOptions configures extension function handlers and unset-ancestor
// evaluation semantics for [Filter.Evaluate].
//
// The zero value skips comparisons traversing through an unset non-primitive
// ancestor (evaluating them to false, even for "!="). Blank handler names, nil
// handlers, or passing more than one EvalOptions struct fail with
// [ErrInvalidOption].
type EvalOptions struct {
	// Functions maps registered function names to runtime handlers.
	Functions map[string]FunctionHandler
	// DisableUnsetAncestorSkip evaluates comparisons whose non-primitive
	// ancestor is unset against the leaf field's zero value instead of skipping them.
	DisableUnsetAncestorSkip bool
}

type evalConfig struct {
	handlers           map[string]FunctionHandler
	skipUnsetAncestors bool
}

func buildEvalConfig(opts []EvalOptions) (evalConfig, error) {
	if len(opts) > 1 {
		return evalConfig{}, fmt.Errorf("%w: at most one EvalOptions may be provided", ErrInvalidOption)
	}
	cfg := evalConfig{
		skipUnsetAncestors: true,
	}
	if len(opts) == 0 {
		return cfg, nil
	}
	o := opts[0]
	cfg.skipUnsetAncestors = !o.DisableUnsetAncestorSkip
	for name, fn := range o.Functions {
		if strings.TrimSpace(name) == "" {
			return evalConfig{}, fmt.Errorf("%w: function handler name must be non-empty", ErrInvalidOption)
		}
		if fn == nil {
			return evalConfig{}, fmt.Errorf("%w: function handler for %q must not be nil", ErrInvalidOption, name)
		}
	}
	cfg.handlers = o.Functions
	return cfg, nil
}

// Evaluate evaluates f in memory against target. A nil or empty [*Filter]
// matches every target and returns (true, nil) after validating opts.
//
// By default, comparisons traversing through an unset non-primitive ancestor
// (such as a nil nested message or missing map key) evaluate to false even for
// "!="; set [EvalOptions.DisableUnsetAncestorSkip] to compare against the leaf
// zero value instead. Invalid options or more than one [EvalOptions] return
// [ErrInvalidOption], missing function handlers return
// [ErrMissingFunctionHandler], and incompatible runtime values return
// [ErrEvalTypeMismatch].
func (f *Filter) Evaluate(target Resolver, opts ...EvalOptions) (bool, error) {
	cfg, err := buildEvalConfig(opts)
	if err != nil {
		return false, err
	}
	if f == nil || f.IsEmpty() {
		return true, nil
	}
	ev := evaluator{
		schema: f.schema,
		target: target,
		cfg:    cfg,
	}
	return ev.evalExpr(f.root)
}

type evaluator struct {
	schema *Schema
	target Resolver
	cfg    evalConfig
}

type resolvedSlot struct {
	raw    any
	val    Value
	hasVal bool
}

func (s resolvedSlot) isNil() bool {
	if s.hasVal {
		return s.val.isNull
	}
	return isNilAny(s.raw)
}

func (e *evaluator) evalExpr(expr CheckedExpr) (bool, error) {
	switch node := expr.(type) {
	case *CheckedAnd:
		for i := range node.Len() {
			ok, err := e.evalExpr(node.Term(i))
			if err != nil || !ok {
				return false, err
			}
		}
		return true, nil
	case *CheckedOr:
		for i := range node.Len() {
			ok, err := e.evalExpr(node.Term(i))
			if err != nil || ok {
				return ok, err
			}
		}
		return false, nil
	case *CheckedNot:
		ok, err := e.evalExpr(node.Expr())
		if err != nil {
			return false, err
		}
		return !ok, nil
	case *CheckedCompare:
		return e.evalCompare(node)
	case *CheckedHas:
		return e.evalHas(node)
	case *CheckedCall:
		val, err := e.evalCall(node)
		if err != nil {
			return false, err
		}
		b, ok := val.AsBool()
		if !ok {
			return false, fmt.Errorf("%w: function %q returned %s, expected BOOL", ErrEvalTypeMismatch, node.Name(), val.Type())
		}
		return b, nil
	case *CheckedGlobal:
		return e.evalGlobal(node)
	default:
		return false, fmt.Errorf("%w: unsupported checked node %T", ErrEvalTypeMismatch, expr)
	}
}

func (e *evaluator) evalCompare(node *CheckedCompare) (bool, error) {
	rhs, err := e.resolveCompareRHS(node)
	if err != nil {
		return false, err
	}
	if node.leftCall != nil {
		lhs, err := e.evalCall(node.leftCall)
		if err != nil {
			return false, err
		}
		return compareValues(lhs, rhs, node.op, node.pattern, node.HasWildcard(), nil)
	}

	slot, ancestorUnset, present, err := e.resolvePath(node.field)
	if err != nil {
		return false, err
	}
	if ancestorUnset && e.cfg.skipUnsetAncestors {
		return false, nil
	}
	if rhs.IsNull() {
		isNull := !present || slot.isNil()
		if node.op == ComparatorNotEquals {
			return !isNull, nil
		}
		return isNull, nil
	}
	leaf := node.field.Leaf()
	leafType := leaf.ValueType()
	if !present || slot.isNil() {
		if leafType == TypeAny || leafType == TypeMessage || leafType == TypeStruct {
			return false, nil
		}
		lhs := zeroValueForType(leafType)
		return compareValues(lhs, rhs, node.op, node.pattern, node.HasWildcard(), leaf.Field())
	}
	lhs, ok, err := coerceSlotToValue(slot, leafType)
	if err != nil {
		return false, err
	}
	if !ok {
		return false, nil
	}
	return compareValues(lhs, rhs, node.op, node.pattern, node.HasWildcard(), leaf.Field())
}

func (e *evaluator) resolveCompareRHS(node *CheckedCompare) (Value, error) {
	if node.rightCall != nil {
		return e.evalCall(node.rightCall)
	}
	return node.value, nil
}

func (e *evaluator) evalHas(node *CheckedHas) (bool, error) {
	switch node.kind {
	case HasPresence:
		return e.evalHasPresence(node.field)
	case HasRepeatedElement:
		return e.evalHasRepeatedElement(node)
	case HasRepeatedField:
		return e.evalHasRepeatedField(node)
	case HasMapKey:
		return e.evalHasMapKey(node.field, node.value)
	case HasMapValue:
		return e.evalHasMapValue(node)
	case HasStringMatch:
		return e.evalHasStringMatch(node)
	case HasScalarValue:
		return e.evalHasScalarValue(node)
	default:
		return false, fmt.Errorf("%w: unsupported has kind %s", ErrEvalTypeMismatch, node.kind)
	}
}

func (e *evaluator) evalHasPresence(fp FieldPath) (bool, error) {
	if fp.hasRepeatedAncestor() {
		return e.evalRepeatedPath(e.target, fp, 0, func(slot resolvedSlot, present bool) (bool, error) {
			if !present || slot.isNil() {
				return false, nil
			}
			if fp.Leaf().kind == StepMapKey {
				return true, nil
			}
			return isSlotPresent(slot, fp.Leaf().ValueType()), nil
		})
	}
	slot, ancestorUnset, present, err := e.resolvePath(fp)
	if err != nil {
		return false, err
	}
	if ancestorUnset || !present {
		return false, nil
	}
	if fp.Leaf().kind == StepMapKey {
		return !slot.isNil(), nil
	}
	return isSlotPresent(slot, fp.Leaf().ValueType()), nil
}

func (e *evaluator) evalHasRepeatedElement(node *CheckedHas) (bool, error) {
	slot, ancestorUnset, present, err := e.resolvePath(node.field)
	if err != nil || ancestorUnset || !present || slot.isNil() {
		return false, err
	}
	elemField := node.field.Leaf().Field().Elem()
	return sliceContainsValue(slot.raw, elemField.Type(), node.value, node.pattern, node.HasWildcard())
}

func (e *evaluator) evalHasRepeatedField(node *CheckedHas) (bool, error) {
	leaf := node.field.Leaf()
	leafType := leaf.ValueType()
	return e.evalRepeatedPath(e.target, node.field, 0, func(slot resolvedSlot, present bool) (bool, error) {
		if !present || slot.isNil() {
			return false, nil
		}
		switch leafType {
		case TypeRepeated:
			return sliceContainsValue(slot.raw, leaf.Field().Elem().Type(), node.value, node.pattern, node.HasWildcard())
		case TypeMap, TypeStruct:
			_, found, err := lookupMapSlot(slot.raw, node.value)
			return found, err
		default:
			v, ok, err := coerceSlotToValue(slot, leafType)
			if err != nil || !ok {
				return false, err
			}
			return matchHasValue(v, node.value, node.pattern, node.HasWildcard())
		}
	})
}

func (e *evaluator) evalRepeatedPath(container any, fp FieldPath, idx int, leafCheck func(resolvedSlot, bool) (bool, error)) (bool, error) {
	step := fp.Step(idx)
	slot, present, err := resolveStep(container, step)
	if err != nil || !present || slot.isNil() {
		return false, err
	}
	if idx == fp.Len()-1 {
		return leafCheck(slot, present)
	}
	if step.ValueType() == TypeRepeated {
		return e.forEachSliceElem(slot.raw, func(elem any) (bool, error) {
			return e.evalRepeatedPath(elem, fp, idx+1, leafCheck)
		})
	}
	if slot.hasVal {
		return false, nil
	}
	return e.evalRepeatedPath(slot.raw, fp, idx+1, leafCheck)
}

func (e *evaluator) forEachSliceElem(raw any, fn func(any) (bool, error)) (bool, error) {
	switch s := raw.(type) {
	case []Resolver:
		return forEachTypedSlice(s, fn)
	case []MapResolver:
		return forEachTypedSlice(s, fn)
	case []map[string]any:
		return forEachTypedSlice(s, fn)
	case []any:
		return forEachTypedSlice(s, fn)
	default:
		return forEachReflectSlice(raw, fn)
	}
}

func forEachTypedSlice[T any](s []T, fn func(any) (bool, error)) (bool, error) {
	for _, elem := range s {
		ok, err := fn(elem)
		if err != nil || ok {
			return ok, err
		}
	}
	return false, nil
}

func forEachReflectSlice(raw any, fn func(any) (bool, error)) (bool, error) {
	rv := reflect.ValueOf(raw)
	if !rv.IsValid() || (rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array) {
		return false, fmt.Errorf("%w: expected slice for repeated field, got %T", ErrEvalTypeMismatch, raw)
	}
	for i := range rv.Len() {
		ok, err := fn(rv.Index(i).Interface())
		if err != nil || ok {
			return ok, err
		}
	}
	return false, nil
}

func (e *evaluator) evalHasMapKey(fp FieldPath, key Value) (bool, error) {
	slot, ancestorUnset, present, err := e.resolvePath(fp)
	if err != nil || ancestorUnset || !present || slot.isNil() {
		return false, err
	}
	_, found, err := lookupMapSlot(slot.raw, key)
	return found, err
}

func (e *evaluator) evalHasMapValue(node *CheckedHas) (bool, error) {
	slot, ancestorUnset, present, err := e.resolvePath(node.field)
	if err != nil || ancestorUnset || !present || slot.isNil() {
		return false, err
	}
	v, ok, err := coerceSlotToValue(slot, node.field.Leaf().ValueType())
	if err != nil || !ok {
		return false, err
	}
	return matchHasValue(v, node.value, node.pattern, node.HasWildcard())
}

func (e *evaluator) evalHasStringMatch(node *CheckedHas) (bool, error) {
	slot, ancestorUnset, present, err := e.resolvePath(node.field)
	if err != nil || ancestorUnset || !present || slot.isNil() {
		return false, err
	}
	v, ok, err := coerceSlotToValue(slot, TypeString)
	if err != nil || !ok {
		return false, err
	}
	if node.HasWildcard() {
		return node.pattern.Match(v.str), nil
	}
	return strings.Contains(v.str, node.value.str), nil
}

func (e *evaluator) evalHasScalarValue(node *CheckedHas) (bool, error) {
	slot, ancestorUnset, present, err := e.resolvePath(node.field)
	if err != nil || ancestorUnset || !present || slot.isNil() {
		return false, err
	}
	v, ok, err := coerceSlotToValue(slot, node.field.Leaf().ValueType())
	if err != nil || !ok {
		return false, err
	}
	return matchHasValue(v, node.value, node.pattern, node.HasWildcard())
}

func (e *evaluator) evalCall(node *CheckedCall) (Value, error) {
	handler, ok := e.cfg.handlers[node.Name()]
	if !ok {
		return Value{}, fmt.Errorf("%w: %q", ErrMissingFunctionHandler, node.Name())
	}
	n := node.ArgLen()
	var stackArgs [4]Value
	var args []Value
	if n <= len(stackArgs) {
		args = stackArgs[:n]
	} else {
		args = make([]Value, n)
	}
	for i := range n {
		val, err := e.evalArg(node.Arg(i))
		if err != nil {
			return Value{}, err
		}
		args[i] = val
	}
	val, err := handler(args)
	if err != nil {
		return Value{}, err
	}
	if !val.IsNull() && node.ReturnType() != TypeAny && val.Type() != node.ReturnType() {
		return Value{}, fmt.Errorf("%w: function %q returned %s, expected %s", ErrEvalTypeMismatch, node.Name(), val.Type(), node.ReturnType())
	}
	return val, nil
}

func (e *evaluator) evalArg(arg CheckedArg) (Value, error) {
	switch arg.kind {
	case CheckedArgValue:
		return arg.value, nil
	case CheckedArgCall:
		return e.evalCall(arg.call)
	case CheckedArgField:
		slot, ancestorUnset, present, err := e.resolvePath(arg.field)
		if err != nil {
			return Value{}, err
		}
		if ancestorUnset || !present || slot.isNil() {
			return NullValue(), nil
		}
		v, ok, err := coerceSlotToValue(slot, arg.field.ValueType())
		if err != nil {
			return Value{}, err
		}
		if !ok {
			return NullValue(), nil
		}
		return v, nil
	default:
		return Value{}, fmt.Errorf("%w: unsupported argument kind %s", ErrEvalTypeMismatch, arg.kind)
	}
}

func (e *evaluator) evalGlobal(node *CheckedGlobal) (bool, error) {
	paths := e.schema.effectiveGlobalPaths()
	for i := range paths {
		ok, err := e.evalGlobalOnPath(paths[i], node)
		if err != nil {
			return false, err
		}
		if ok {
			return true, nil
		}
	}
	return false, nil
}

func (e *evaluator) evalGlobalOnPath(fp FieldPath, node *CheckedGlobal) (bool, error) {
	slot, ancestorUnset, present, err := e.resolvePath(fp)
	if err != nil || ancestorUnset || !present || slot.isNil() {
		return false, err
	}
	leaf := fp.Leaf().Field()
	if leaf.valueType == TypeRepeated {
		return globalMatchRepeated(slot.raw, leaf.elem, node)
	}
	return globalMatchScalarSlot(slot, leaf, node)
}

func globalMatchRepeated(raw any, elem *Field, node *CheckedGlobal) (bool, error) {
	if elem.valueType == TypeString {
		switch s := raw.(type) {
		case []string:
			for _, item := range s {
				if globalMatchString(item, node) {
					return true, nil
				}
			}
			return false, nil
		case []any:
			for _, item := range s {
				str, ok := item.(string)
				if ok && globalMatchString(str, node) {
					return true, nil
				}
			}
			return false, nil
		}
	}
	parsed, ok := tryParseGlobalValue(node.raw, elem)
	if !ok {
		return false, nil
	}
	return sliceContainsValue(raw, elem.valueType, parsed, node.pattern, node.HasWildcard())
}

func globalMatchScalarSlot(slot resolvedSlot, f *Field, node *CheckedGlobal) (bool, error) {
	if f.valueType == TypeString {
		v, ok, err := coerceSlotToValue(slot, TypeString)
		if err != nil || !ok {
			return false, err
		}
		return globalMatchString(v.str, node), nil
	}
	if f.valueType == TypeAny {
		v, ok, err := coerceSlotToValue(slot, TypeAny)
		if err != nil || !ok {
			return false, err
		}
		if v.kind == TypeString {
			return globalMatchString(v.str, node), nil
		}
		parsed, parsedOK := tryParseGlobalValueForType(node.raw, v.kind, nil)
		return parsedOK && v.Equal(parsed), nil
	}
	parsed, ok := tryParseGlobalValue(node.raw, f)
	if !ok {
		return false, nil
	}
	v, ok, err := coerceSlotToValue(slot, f.valueType)
	if err != nil || !ok {
		return false, err
	}
	return v.Equal(parsed), nil
}

func globalMatchString(s string, node *CheckedGlobal) bool {
	if node.HasWildcard() {
		return node.pattern.Match(s)
	}
	return strings.Contains(s, node.raw)
}

func tryParseGlobalValue(raw string, f *Field) (Value, bool) {
	return tryParseGlobalValueForType(raw, f.valueType, f)
}

func tryParseGlobalValueForType(raw string, t ValueType, f *Field) (Value, bool) {
	switch t {
	case TypeString:
		return StringValue(raw), true
	case TypeInt64:
		n, ok := parseStrictInt64(raw)
		return Int64Value(n), ok
	case TypeUint64:
		n, ok := parseStrictUint64(raw)
		return Uint64Value(n), ok
	case TypeFloat64:
		v, ok := parseStrictFloat64(raw)
		return Float64Value(v), ok
	case TypeBool:
		switch raw {
		case "true":
			return BoolValue(true), true
		case "false":
			return BoolValue(false), true
		default:
			return Value{}, false
		}
	case TypeEnum:
		if f != nil && !f.HasEnumValue(raw) {
			return Value{}, false
		}
		return EnumValue(raw), true
	case TypeTimestamp:
		ts, ok := parseStrictRFC3339(raw)
		return TimestampValue(ts), ok
	case TypeDuration:
		d, ok := parseStrictDuration(raw)
		return DurationValue(d), ok
	default:
		return Value{}, false
	}
}

func (e *evaluator) resolvePath(fp FieldPath) (resolvedSlot, bool, bool, error) {
	n := fp.Len()
	if n == 0 || e.target == nil {
		return resolvedSlot{}, n > 1, false, nil
	}
	var cur any = e.target
	for i := range n {
		step := fp.Step(i)
		slot, present, err := resolveStep(cur, step)
		if err != nil {
			return resolvedSlot{}, false, false, err
		}
		if i == n-1 {
			if !present && step.kind == StepMapKey {
				return resolvedSlot{}, true, false, nil
			}
			return slot, false, present, nil
		}
		if !present || slot.isNil() {
			return resolvedSlot{}, true, false, nil
		}
		if slot.hasVal {
			return resolvedSlot{}, false, false, fmt.Errorf("%w: cannot traverse scalar value at %q", ErrEvalTypeMismatch, step.Name())
		}
		cur = slot.raw
	}
	return resolvedSlot{}, false, false, nil
}

func resolveStep(container any, step PathStep) (resolvedSlot, bool, error) {
	if isNilAny(container) {
		return resolvedSlot{}, false, nil
	}
	if step.kind == StepMapKey {
		return lookupMapSlot(container, step.mapKey)
	}
	switch c := container.(type) {
	case MapResolver:
		v, ok := c[step.name]
		return resolvedSlot{raw: v}, ok, nil
	case Resolver:
		v, ok := c.Resolve(step.name)
		return resolvedSlot{raw: v}, ok, nil
	case map[string]any:
		v, ok := c[step.name]
		return resolvedSlot{raw: v}, ok, nil
	default:
		return resolvedSlot{}, false, fmt.Errorf("%w: expected Resolver or map[string]any for field %q, got %T", ErrEvalTypeMismatch, step.name, container)
	}
}

func lookupMapSlot(container any, key Value) (resolvedSlot, bool, error) {
	if isNilAny(container) {
		return resolvedSlot{}, false, nil
	}
	if m, ok := container.(MapLookup); ok {
		v, found := m.Lookup(key)
		return resolvedSlot{raw: v}, found, nil
	}
	if key.kind == TypeString {
		if slot, found, handled := lookupStringMapSlot(container, key.str); handled {
			return slot, found, nil
		}
	}
	if slot, found, handled := lookupNonStringMapSlot(container, key); handled {
		return slot, found, nil
	}
	return lookupMapSlotReflect(container, key)
}

func lookupStringMapSlot(container any, k string) (resolvedSlot, bool, bool) {
	switch m := container.(type) {
	case map[string]any:
		v, found := m[k]
		return resolvedSlot{raw: v}, found, true
	case map[string]string:
		v, found := m[k]
		return resolvedSlot{val: StringValue(v), hasVal: true}, found, true
	case map[string]int64:
		v, found := m[k]
		return resolvedSlot{val: Int64Value(v), hasVal: true}, found, true
	case map[string]int:
		v, found := m[k]
		return resolvedSlot{val: Int64Value(int64(v)), hasVal: true}, found, true
	case map[string]uint64:
		v, found := m[k]
		return resolvedSlot{val: Uint64Value(v), hasVal: true}, found, true
	case map[string]float64:
		v, found := m[k]
		return resolvedSlot{val: Float64Value(v), hasVal: true}, found, true
	case map[string]bool:
		v, found := m[k]
		return resolvedSlot{val: BoolValue(v), hasVal: true}, found, true
	case map[string]Resolver:
		v, found := m[k]
		return resolvedSlot{raw: v}, found, true
	case map[string]MapResolver:
		v, found := m[k]
		return resolvedSlot{raw: v}, found, true
	case map[string]map[string]any:
		v, found := m[k]
		return resolvedSlot{raw: v}, found, true
	case Resolver:
		v, found := m.Resolve(k)
		return resolvedSlot{raw: v}, found, true
	default:
		return resolvedSlot{}, false, false
	}
}

func lookupNonStringMapSlot(container any, key Value) (resolvedSlot, bool, bool) {
	switch m := container.(type) {
	case map[int64]any:
		k, ok := key.AsInt64()
		if !ok {
			return resolvedSlot{}, false, true
		}
		v, found := m[k]
		return resolvedSlot{raw: v}, found, true
	case map[int64]string:
		k, ok := key.AsInt64()
		if !ok {
			return resolvedSlot{}, false, true
		}
		v, found := m[k]
		return resolvedSlot{val: StringValue(v), hasVal: true}, found, true
	case map[int64]int64:
		k, ok := key.AsInt64()
		if !ok {
			return resolvedSlot{}, false, true
		}
		v, found := m[k]
		return resolvedSlot{val: Int64Value(v), hasVal: true}, found, true
	case map[uint64]string:
		k, ok := key.AsUint64()
		if !ok {
			return resolvedSlot{}, false, true
		}
		v, found := m[k]
		return resolvedSlot{val: StringValue(v), hasVal: true}, found, true
	case map[bool]string:
		k, ok := key.AsBool()
		if !ok {
			return resolvedSlot{}, false, true
		}
		v, found := m[k]
		return resolvedSlot{val: StringValue(v), hasVal: true}, found, true
	default:
		return resolvedSlot{}, false, false
	}
}

func lookupMapSlotReflect(container any, key Value) (resolvedSlot, bool, error) {
	rv := reflect.ValueOf(container)
	if !rv.IsValid() || rv.Kind() != reflect.Map {
		return resolvedSlot{}, false, fmt.Errorf("%w: expected map, got %T", ErrEvalTypeMismatch, container)
	}
	if rv.IsNil() {
		return resolvedSlot{}, false, nil
	}
	kv := reflect.ValueOf(key.Any())
	if !kv.IsValid() {
		return resolvedSlot{}, false, nil
	}
	keyType := rv.Type().Key()
	if !kv.Type().AssignableTo(keyType) {
		if !kv.Type().ConvertibleTo(keyType) {
			return resolvedSlot{}, false, fmt.Errorf("%w: map key type %s incompatible with %s", ErrEvalTypeMismatch, keyType, key.Type())
		}
		kv = kv.Convert(keyType)
	}
	val := rv.MapIndex(kv)
	if !val.IsValid() {
		return resolvedSlot{}, false, nil
	}
	return resolvedSlot{raw: val.Interface()}, true, nil
}

func sliceContainsValue(raw any, elemType ValueType, want Value, pat WildcardPattern, hasWildcard bool) (bool, error) {
	if isNilAny(raw) {
		return false, nil
	}
	switch s := raw.(type) {
	case []string:
		return sliceContainsString(s, elemType, want, pat, hasWildcard)
	case []int64:
		return sliceContainsSigned(s, elemType, want)
	case []int:
		return sliceContainsSigned(s, elemType, want)
	case []uint64:
		return sliceContainsUint64(s, elemType, want)
	case []float64:
		return sliceContainsFloat64(s, elemType, want)
	case []bool:
		return sliceContainsBool(s, elemType, want), nil
	case []time.Time:
		return sliceContainsTime(s, elemType, want), nil
	case []time.Duration:
		return sliceContainsDuration(s, elemType, want), nil
	case []Value:
		return sliceContainsValues(s, want, pat, hasWildcard)
	case []any:
		return sliceContainsAny(s, elemType, want, pat, hasWildcard)
	default:
		return sliceContainsValueReflect(raw, elemType, want, pat, hasWildcard)
	}
}

func sliceContainsString(s []string, elemType ValueType, want Value, pat WildcardPattern, hasWildcard bool) (bool, error) {
	for _, item := range s {
		v := StringValue(item)
		if elemType == TypeEnum {
			v = EnumValue(item)
		}
		ok, err := matchHasValue(v, want, pat, hasWildcard)
		if err != nil || ok {
			return ok, err
		}
	}
	return false, nil
}

func sliceContainsSigned[T ~int | ~int64](s []T, elemType ValueType, want Value) (bool, error) {
	switch elemType {
	case TypeInt64:
		if want.kind != TypeInt64 {
			return false, nil
		}
		for _, item := range s {
			if int64(item) == want.i64 {
				return true, nil
			}
		}
		return false, nil
	case TypeFloat64:
		if want.kind != TypeFloat64 {
			return false, nil
		}
		for _, item := range s {
			if float64(item) == want.f64 {
				return true, nil
			}
		}
		return false, nil
	case TypeAny:
		for _, item := range s {
			ok, err := matchHasValue(Int64Value(int64(item)), want, WildcardPattern{}, false)
			if err != nil || ok {
				return ok, err
			}
		}
		return false, nil
	default:
		return false, fmt.Errorf("%w: expected %s slice, got %T", ErrEvalTypeMismatch, elemType, s)
	}
}

func sliceContainsUint64(s []uint64, elemType ValueType, want Value) (bool, error) {
	switch elemType {
	case TypeUint64:
		return want.kind == TypeUint64 && slices.Contains(s, want.u64), nil
	case TypeFloat64:
		if want.kind != TypeFloat64 {
			return false, nil
		}
		for _, item := range s {
			if float64(item) == want.f64 {
				return true, nil
			}
		}
		return false, nil
	case TypeAny:
		for _, item := range s {
			ok, err := matchHasValue(Uint64Value(item), want, WildcardPattern{}, false)
			if err != nil || ok {
				return ok, err
			}
		}
		return false, nil
	default:
		return false, fmt.Errorf("%w: expected %s slice, got %T", ErrEvalTypeMismatch, elemType, s)
	}
}

func sliceContainsFloat64(s []float64, elemType ValueType, want Value) (bool, error) {
	switch elemType {
	case TypeFloat64:
		return want.kind == TypeFloat64 && slices.Contains(s, want.f64), nil
	case TypeAny:
		for _, item := range s {
			ok, err := matchHasValue(Float64Value(item), want, WildcardPattern{}, false)
			if err != nil || ok {
				return ok, err
			}
		}
		return false, nil
	default:
		return false, fmt.Errorf("%w: expected %s slice, got %T", ErrEvalTypeMismatch, elemType, s)
	}
}

func sliceContainsBool(s []bool, elemType ValueType, want Value) bool {
	return elemType == TypeBool && slices.Contains(s, want.b)
}

func sliceContainsTime(s []time.Time, elemType ValueType, want Value) bool {
	if elemType != TypeTimestamp {
		return false
	}
	for _, item := range s {
		if item.Equal(want.ts) {
			return true
		}
	}
	return false
}

func sliceContainsDuration(s []time.Duration, elemType ValueType, want Value) bool {
	return elemType == TypeDuration && slices.Contains(s, want.dur)
}

func sliceContainsValues(s []Value, want Value, pat WildcardPattern, hasWildcard bool) (bool, error) {
	for _, item := range s {
		ok, err := matchHasValue(item, want, pat, hasWildcard)
		if err != nil || ok {
			return ok, err
		}
	}
	return false, nil
}

func sliceContainsAny(s []any, elemType ValueType, want Value, pat WildcardPattern, hasWildcard bool) (bool, error) {
	for _, item := range s {
		v, ok, err := coerceAnyToValue(item, elemType)
		if err != nil {
			return false, err
		}
		if !ok {
			continue
		}
		matched, err := matchHasValue(v, want, pat, hasWildcard)
		if err != nil || matched {
			return matched, err
		}
	}
	return false, nil
}

func sliceContainsValueReflect(raw any, elemType ValueType, want Value, pat WildcardPattern, hasWildcard bool) (bool, error) {
	rv := reflect.ValueOf(raw)
	if !rv.IsValid() || (rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array) {
		return false, fmt.Errorf("%w: expected slice for repeated field, got %T", ErrEvalTypeMismatch, raw)
	}
	for i := range rv.Len() {
		v, ok, err := coerceAnyToValue(rv.Index(i).Interface(), elemType)
		if err != nil {
			return false, err
		}
		if !ok {
			continue
		}
		matched, err := matchHasValue(v, want, pat, hasWildcard)
		if err != nil || matched {
			return matched, err
		}
	}
	return false, nil
}

func isSlotPresent(slot resolvedSlot, t ValueType) bool {
	if slot.isNil() {
		return false
	}
	if slot.hasVal {
		return isValueNonDefault(slot.val)
	}
	switch t {
	case TypeRepeated:
		return collectionLen(slot.raw) > 0
	case TypeMap:
		return mapLen(slot.raw) > 0
	case TypeMessage, TypeStruct:
		return !isNilAny(slot.raw)
	case TypeAny:
		v, ok, err := coerceAnyToValue(slot.raw, TypeAny)
		if err == nil && ok {
			return isValueNonDefault(v)
		}
		return !isNilAny(slot.raw)
	default:
		v, ok, err := coerceAnyToValue(slot.raw, t)
		if err != nil || !ok {
			return false
		}
		return isValueNonDefault(v)
	}
}

func isValueNonDefault(v Value) bool {
	if v.isNull {
		return false
	}
	switch v.kind {
	case TypeString, TypeEnum:
		return v.str != ""
	case TypeInt64:
		return v.i64 != 0
	case TypeUint64:
		return v.u64 != 0
	case TypeFloat64:
		return v.f64 != 0
	case TypeBool:
		return v.b
	case TypeTimestamp:
		return !v.ts.IsZero()
	case TypeDuration:
		return v.dur != 0
	default:
		return false
	}
}

func collectionLen(raw any) int {
	switch s := raw.(type) {
	case []string:
		return len(s)
	case []int64:
		return len(s)
	case []int:
		return len(s)
	case []uint64:
		return len(s)
	case []float64:
		return len(s)
	case []bool:
		return len(s)
	case []time.Time:
		return len(s)
	case []time.Duration:
		return len(s)
	case []Value:
		return len(s)
	case []Resolver:
		return len(s)
	case []MapResolver:
		return len(s)
	case []map[string]any:
		return len(s)
	case []any:
		return len(s)
	default:
		rv := reflect.ValueOf(raw)
		if rv.IsValid() && (rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array) {
			return rv.Len()
		}
		return 0
	}
}

func mapLen(raw any) int {
	switch m := raw.(type) {
	case map[string]any:
		return len(m)
	case map[string]string:
		return len(m)
	case map[string]int64:
		return len(m)
	case map[string]int:
		return len(m)
	case map[string]uint64:
		return len(m)
	case map[string]float64:
		return len(m)
	case map[string]bool:
		return len(m)
	case map[string]Resolver:
		return len(m)
	case map[string]MapResolver:
		return len(m)
	case map[string]map[string]any:
		return len(m)
	case map[int64]any:
		return len(m)
	case map[int64]string:
		return len(m)
	case map[int64]int64:
		return len(m)
	case map[uint64]string:
		return len(m)
	case map[bool]string:
		return len(m)
	case MapResolver:
		return len(m)
	default:
		rv := reflect.ValueOf(raw)
		if rv.IsValid() && rv.Kind() == reflect.Map {
			return rv.Len()
		}
		return 0
	}
}

func zeroValueForType(t ValueType) Value {
	switch t {
	case TypeString:
		return StringValue("")
	case TypeInt64:
		return Int64Value(0)
	case TypeUint64:
		return Uint64Value(0)
	case TypeFloat64:
		return Float64Value(0)
	case TypeBool:
		return BoolValue(false)
	case TypeTimestamp:
		return TimestampValue(time.Time{})
	case TypeDuration:
		return DurationValue(0)
	case TypeEnum:
		return EnumValue("")
	default:
		return NullValue()
	}
}

func coerceSlotToValue(slot resolvedSlot, expected ValueType) (Value, bool, error) {
	if slot.hasVal {
		if expected == TypeAny || slot.val.kind == expected {
			return slot.val, true, nil
		}
		if expected == TypeEnum && slot.val.kind == TypeString {
			return EnumValue(slot.val.str), true, nil
		}
		if expected == TypeFloat64 && slot.val.kind == TypeInt64 {
			return Float64Value(float64(slot.val.i64)), true, nil
		}
		return Value{}, false, fmt.Errorf("%w: got %s, expected %s", ErrEvalTypeMismatch, slot.val.kind, expected)
	}
	return coerceAnyToValue(slot.raw, expected)
}

func coerceAnyToValue(raw any, expected ValueType) (Value, bool, error) {
	if isNilAny(raw) {
		return NullValue(), false, nil
	}
	if v, ok := raw.(Value); ok {
		return coerceValueToExpected(v, expected)
	}
	return coerceRawScalar(raw, expected)
}

func coerceValueToExpected(v Value, expected ValueType) (Value, bool, error) {
	if v.isNull {
		return NullValue(), false, nil
	}
	if expected == TypeAny || v.kind == expected {
		return v, true, nil
	}
	if expected == TypeEnum && v.kind == TypeString {
		return EnumValue(v.str), true, nil
	}
	return Value{}, false, fmt.Errorf("%w: got Value(%s), expected %s", ErrEvalTypeMismatch, v.kind, expected)
}

func coerceRawScalar(raw any, expected ValueType) (Value, bool, error) {
	switch expected {
	case TypeString:
		return coerceScalar(raw, asString, StringValue, "string")
	case TypeEnum:
		return coerceScalar(raw, asString, EnumValue, "enum string")
	case TypeInt64:
		return coerceScalar(raw, asInt64, Int64Value, "integer")
	case TypeUint64:
		return coerceScalar(raw, asUint64, Uint64Value, "unsigned integer")
	case TypeFloat64:
		return coerceScalar(raw, asFloat64, Float64Value, "float")
	case TypeBool:
		return coerceScalar(raw, asBool, BoolValue, "bool")
	case TypeTimestamp:
		return coerceScalar(raw, asTime, TimestampValue, "time.Time")
	case TypeDuration:
		return coerceScalar(raw, asDuration, DurationValue, "time.Duration")
	case TypeAny:
		return inferAnyValue(raw)
	default:
		return Value{}, false, fmt.Errorf("%w: cannot convert %T to %s", ErrEvalTypeMismatch, raw, expected)
	}
}

func coerceScalar[T any](raw any, extract func(any) (T, bool), wrap func(T) Value, want string) (Value, bool, error) {
	v, ok := extract(raw)
	if !ok {
		return Value{}, false, fmt.Errorf("%w: expected %s, got %T", ErrEvalTypeMismatch, want, raw)
	}
	return wrap(v), true, nil
}

func inferAnyValue(raw any) (Value, bool, error) {
	switch v := raw.(type) {
	case string:
		return StringValue(v), true, nil
	case *string:
		if v == nil {
			return NullValue(), false, nil
		}
		return StringValue(*v), true, nil
	case int:
		return Int64Value(int64(v)), true, nil
	case int8:
		return Int64Value(int64(v)), true, nil
	case int16:
		return Int64Value(int64(v)), true, nil
	case int32:
		return Int64Value(int64(v)), true, nil
	case int64:
		return Int64Value(v), true, nil
	case uint:
		return Uint64Value(uint64(v)), true, nil
	case uint8:
		return Uint64Value(uint64(v)), true, nil
	case uint16:
		return Uint64Value(uint64(v)), true, nil
	case uint32:
		return Uint64Value(uint64(v)), true, nil
	case uint64:
		return Uint64Value(v), true, nil
	case float32:
		return Float64Value(float64(v)), true, nil
	case float64:
		return Float64Value(v), true, nil
	case bool:
		return BoolValue(v), true, nil
	case time.Time:
		return TimestampValue(v), true, nil
	case time.Duration:
		return DurationValue(v), true, nil
	default:
		return Value{}, false, nil
	}
}

func asString(raw any) (string, bool) {
	switch v := raw.(type) {
	case string:
		return v, true
	case *string:
		if v == nil {
			return "", false
		}
		return *v, true
	default:
		return "", false
	}
}

func asInt64(raw any) (int64, bool) {
	switch v := raw.(type) {
	case int64:
		return v, true
	case int:
		return int64(v), true
	case int32:
		return int64(v), true
	case int16:
		return int64(v), true
	case int8:
		return int64(v), true
	case *int64:
		if v == nil {
			return 0, false
		}
		return *v, true
	default:
		return 0, false
	}
}

func asUint64(raw any) (uint64, bool) {
	switch v := raw.(type) {
	case uint64:
		return v, true
	case uint:
		return uint64(v), true
	case uint32:
		return uint64(v), true
	case uint16:
		return uint64(v), true
	case uint8:
		return uint64(v), true
	case *uint64:
		if v == nil {
			return 0, false
		}
		return *v, true
	default:
		return 0, false
	}
}

func asFloat64(raw any) (float64, bool) {
	switch v := raw.(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int64:
		return float64(v), true
	case int:
		return float64(v), true
	case int32:
		return float64(v), true
	case uint64:
		return float64(v), true
	case *float64:
		if v == nil {
			return 0, false
		}
		return *v, true
	default:
		return 0, false
	}
}

func asBool(raw any) (bool, bool) {
	switch v := raw.(type) {
	case bool:
		return v, true
	case *bool:
		if v == nil {
			return false, false
		}
		return *v, true
	default:
		return false, false
	}
}

func asTime(raw any) (time.Time, bool) {
	switch v := raw.(type) {
	case time.Time:
		return v, true
	case *time.Time:
		if v == nil {
			return time.Time{}, false
		}
		return *v, true
	default:
		return time.Time{}, false
	}
}

func asDuration(raw any) (time.Duration, bool) {
	switch v := raw.(type) {
	case time.Duration:
		return v, true
	case *time.Duration:
		if v == nil {
			return 0, false
		}
		return *v, true
	default:
		return 0, false
	}
}

func isNilAny(v any) bool {
	if v == nil {
		return true
	}
	switch x := v.(type) {
	case string, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64, bool, time.Time, time.Duration:
		return false
	case Value:
		return x.isNull
	case MapResolver:
		return x == nil
	case ResolverFunc:
		return x == nil
	case map[string]any:
		return x == nil
	case map[string]string:
		return x == nil
	case map[string]int64:
		return x == nil
	case map[string]Resolver:
		return x == nil
	case map[string]MapResolver:
		return x == nil
	case map[string]map[string]any:
		return x == nil
	case []string:
		return x == nil
	case []int64:
		return x == nil
	case []int:
		return x == nil
	case []uint64:
		return x == nil
	case []float64:
		return x == nil
	case []bool:
		return x == nil
	case []Resolver:
		return x == nil
	case []MapResolver:
		return x == nil
	case []map[string]any:
		return x == nil
	case []any:
		return x == nil
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Interface, reflect.Func, reflect.Chan:
		return rv.IsNil()
	default:
		return false
	}
}

func matchHasValue(lhs, rhs Value, pat WildcardPattern, hasWildcard bool) (bool, error) {
	if lhs.kind == TypeString && hasWildcard {
		return pat.Match(lhs.str), nil
	}
	if lhs.kind != rhs.kind {
		if lhs.kind.IsNumeric() && rhs.kind.IsNumeric() {
			cmpVal, ok := compareNumericValues(lhs, rhs)
			return ok && cmpVal == 0, nil
		}
		return false, nil
	}
	return lhs.Equal(rhs), nil
}

func isNaNValue(v Value) bool {
	return v.kind == TypeFloat64 && math.IsNaN(v.f64)
}

func compareValues(lhs, rhs Value, op Comparator, pat WildcardPattern, hasWildcard bool, field *Field) (bool, error) {
	if lhs.isNull || rhs.isNull {
		switch op {
		case ComparatorEquals:
			return lhs.isNull && rhs.isNull, nil
		case ComparatorNotEquals:
			return lhs.isNull != rhs.isNull, nil
		default:
			return false, nil
		}
	}
	if isNaNValue(lhs) || isNaNValue(rhs) {
		return op == ComparatorNotEquals, nil
	}
	if lhs.kind == TypeString && rhs.kind == TypeString && hasWildcard {
		matched := pat.Match(lhs.str)
		if op == ComparatorNotEquals {
			return !matched, nil
		}
		return matched, nil
	}
	if op == ComparatorEquals {
		if lhs.kind != rhs.kind && lhs.kind.IsNumeric() && rhs.kind.IsNumeric() {
			c, ok := compareNumericValues(lhs, rhs)
			return ok && c == 0, nil
		}
		return lhs.Equal(rhs), nil
	}
	if op == ComparatorNotEquals {
		if lhs.kind != rhs.kind && lhs.kind.IsNumeric() && rhs.kind.IsNumeric() {
			c, ok := compareNumericValues(lhs, rhs)
			return !ok || c != 0, nil
		}
		return !lhs.Equal(rhs), nil
	}
	c, ok, err := orderCompareValues(lhs, rhs, field)
	if err != nil || !ok {
		return false, err
	}
	switch op {
	case ComparatorLessThan:
		return c < 0, nil
	case ComparatorLessEquals:
		return c <= 0, nil
	case ComparatorGreaterThan:
		return c > 0, nil
	case ComparatorGreaterEquals:
		return c >= 0, nil
	default:
		return false, nil
	}
}

func orderCompareValues(lhs, rhs Value, field *Field) (int, bool, error) {
	if lhs.kind != rhs.kind {
		if lhs.kind.IsNumeric() && rhs.kind.IsNumeric() {
			c, ok := compareNumericValues(lhs, rhs)
			return c, ok, nil
		}
		return 0, false, nil
	}
	switch lhs.kind {
	case TypeString:
		return strings.Compare(lhs.str, rhs.str), true, nil
	case TypeInt64:
		return cmpOrdered(lhs.i64, rhs.i64), true, nil
	case TypeUint64:
		return cmpOrdered(lhs.u64, rhs.u64), true, nil
	case TypeFloat64:
		if math.IsNaN(lhs.f64) || math.IsNaN(rhs.f64) {
			return 0, false, nil
		}
		return cmpOrdered(lhs.f64, rhs.f64), true, nil
	case TypeTimestamp:
		return lhs.ts.Compare(rhs.ts), true, nil
	case TypeDuration:
		return cmpOrdered(lhs.dur, rhs.dur), true, nil
	case TypeBool:
		return cmpBool(lhs.b, rhs.b), true, nil
	case TypeEnum:
		if field == nil {
			return strings.Compare(lhs.str, rhs.str), true, nil
		}
		lo, lok := field.EnumOrdinal(lhs.str)
		ro, rok := field.EnumOrdinal(rhs.str)
		if !lok || !rok {
			return 0, false, fmt.Errorf("%w: unknown enum value %q for ordering", ErrEvalTypeMismatch, lhs.str)
		}
		return cmpOrdered(lo, ro), true, nil
	default:
		return 0, false, nil
	}
}

func compareNumericValues(lhs, rhs Value) (int, bool) {
	if lhs.kind == TypeFloat64 || rhs.kind == TypeFloat64 {
		lf, lok := numericToFloat64(lhs)
		rf, rok := numericToFloat64(rhs)
		if !lok || !rok || math.IsNaN(lf) || math.IsNaN(rf) {
			return 0, false
		}
		return cmpOrdered(lf, rf), true
	}
	if lhs.kind == TypeInt64 && rhs.kind == TypeUint64 {
		if lhs.i64 < 0 {
			return -1, true
		}
		return cmpOrdered(uint64(lhs.i64), rhs.u64), true
	}
	if lhs.kind == TypeUint64 && rhs.kind == TypeInt64 {
		if rhs.i64 < 0 {
			return 1, true
		}
		return cmpOrdered(lhs.u64, uint64(rhs.i64)), true
	}
	return 0, false
}

func numericToFloat64(v Value) (float64, bool) {
	switch v.kind {
	case TypeFloat64:
		return v.f64, true
	case TypeInt64:
		return float64(v.i64), true
	case TypeUint64:
		return float64(v.u64), true
	default:
		return 0, false
	}
}

func cmpOrdered[T ~int | ~int64 | ~uint64 | ~float64](a, b T) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func cmpBool(a, b bool) int {
	if a == b {
		return 0
	}
	if !a && b {
		return -1
	}
	return 1
}
