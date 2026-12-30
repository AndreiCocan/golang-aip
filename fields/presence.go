package fields

import (
	"bytes"
	"encoding/json"
)

// Optional tracks explicit field presence for a value of type T, distinguishing
// an unset field from one explicitly set to T's zero value.
//
// The zero value of Optional[T] is unset and supports Go's json:",omitzero" tag
// via [Optional.IsZero]. When T is comparable, unset values always hold the zero
// value of T so equality comparisons with == behave consistently.
type Optional[T any] struct {
	value T
	set   bool
}

// Set returns an [Optional] containing v with presence marked true.
func Set[T any](v T) Optional[T] {
	return Optional[T]{value: v, set: true}
}

// Unset returns an unset [Optional] holding the zero value of T.
func Unset[T any]() Optional[T] {
	return Optional[T]{}
}

// FromPtr converts a pointer into an [Optional], returning [Unset] when p is nil
// and [Set](*p) otherwise.
func FromPtr[T any](p *T) Optional[T] {
	if p == nil {
		return Optional[T]{}
	}
	return Optional[T]{value: *p, set: true}
}

// IsSet reports whether o holds an explicitly set value.
func (o Optional[T]) IsSet() bool {
	return o.set
}

// IsZero reports whether o is unset, enabling json:",omitzero" to omit unset fields
// while still serializing explicitly set zero values.
func (o Optional[T]) IsZero() bool {
	return !o.set
}

// Get returns the stored value and true when o is set, or the zero value of T and false when unset.
func (o Optional[T]) Get() (T, bool) {
	if !o.set {
		var zero T
		return zero, false
	}
	return o.value, true
}

// Value returns the stored value when o is set, or the zero value of T when unset.
func (o Optional[T]) Value() T {
	if !o.set {
		var zero T
		return zero
	}
	return o.value
}

// Or returns the stored value when o is set, or fallback when unset.
func (o Optional[T]) Or(fallback T) T {
	if o.set {
		return o.value
	}
	return fallback
}

// Ptr returns a pointer to a copy of the stored value when o is set, or nil when unset.
func (o Optional[T]) Ptr() *T {
	if !o.set {
		return nil
	}
	v := o.value
	return &v
}

// MarshalJSON encodes o as JSON null when unset, or delegates to [json.Marshal]
// on the stored value when set.
func (o Optional[T]) MarshalJSON() ([]byte, error) {
	if !o.set {
		return []byte("null"), nil
	}
	return json.Marshal(o.value)
}

// UnmarshalJSON decodes JSON data into o. Whitespace-trimmed JSON null clears o to
// its zero unset state; any other JSON value is unmarshaled into T and marks o as set
// without mutating o on error.
func (o *Optional[T]) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		*o = Optional[T]{}
		return nil
	}
	var v T
	if err := json.Unmarshal(trimmed, &v); err != nil {
		return err
	}
	o.value = v
	o.set = true
	return nil
}
