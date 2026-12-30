package pagination

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"fmt"
	"hash"
	"math"
	"reflect"
	"slices"
	"strconv"
	"time"
	"unicode/utf8"
)

const (
	payloadVersion byte = 0x01

	payloadFlagHasExpiry      byte = 1 << 0
	payloadFlagHasFingerprint byte = 1 << 1
	payloadFlagAllMask             = payloadFlagHasExpiry | payloadFlagHasFingerprint

	maxNanos int64 = 999_999_999
)

const maxKeyPointerDepth = 8

var (
	fingerprintDomain = []byte("golang-aip/pagination/fingerprint/v1\x00")
	zeroFingerprint   Fingerprint
)

// KeyKind identifies the value type stored in a [KeyValue].
type KeyKind uint8

const (
	// KindNull represents an absent or SQL NULL cursor key value.
	KindNull KeyKind = iota
	// KindBool represents a boolean cursor key value.
	KindBool
	// KindInt64 represents a signed 64-bit integer cursor key value.
	KindInt64
	// KindUint64 represents an unsigned 64-bit integer cursor key value.
	KindUint64
	// KindFloat64 represents a 64-bit IEEE-754 floating-point cursor key value.
	KindFloat64
	// KindString represents a valid UTF-8 string cursor key value.
	KindString
	// KindBytes represents an opaque byte-slice cursor key value.
	KindBytes
	// KindTime represents a UTC timestamp cursor key value.
	KindTime
)

// Valid reports whether k is a defined [KeyKind] constant.
func (k KeyKind) Valid() bool {
	return k <= KindTime
}

// String returns the canonical uppercase name of k, or "KEY_KIND(n)" for undefined values.
func (k KeyKind) String() string {
	switch k {
	case KindNull:
		return "NULL"
	case KindBool:
		return "BOOL"
	case KindInt64:
		return "INT64"
	case KindUint64:
		return "UINT64"
	case KindFloat64:
		return "FLOAT64"
	case KindString:
		return "STRING"
	case KindBytes:
		return "BYTES"
	case KindTime:
		return "TIME"
	default:
		return "KEY_KIND(" + strconv.FormatUint(uint64(k), 10) + ")"
	}
}

// KeyValue is an immutable typed value carried in a [Cursor]'s keyset position.
// The zero value represents [NullKey].
type KeyValue struct {
	kind KeyKind
	b    bool
	i64  int64
	u64  uint64
	f64  float64
	str  string
	raw  []byte
	t    time.Time
}

// NullKey returns a [KeyValue] of kind [KindNull].
func NullKey() KeyValue {
	return KeyValue{kind: KindNull}
}

// BoolKey returns a [KeyValue] of kind [KindBool] holding v.
func BoolKey(v bool) KeyValue {
	return KeyValue{kind: KindBool, b: v}
}

// Int64Key returns a [KeyValue] of kind [KindInt64] holding v.
func Int64Key(v int64) KeyValue {
	return KeyValue{kind: KindInt64, i64: v}
}

// Uint64Key returns a [KeyValue] of kind [KindUint64] holding v.
func Uint64Key(v uint64) KeyValue {
	return KeyValue{kind: KindUint64, u64: v}
}

// Float64Key returns a [KeyValue] of kind [KindFloat64] holding v.
// NaN values are rejected when encoding a cursor with [ErrInvalidCursor].
func Float64Key(v float64) KeyValue {
	return KeyValue{kind: KindFloat64, f64: v}
}

// StringKey returns a [KeyValue] of kind [KindString] holding v.
// Invalid UTF-8 strings are rejected when encoding a cursor with [ErrInvalidCursor].
func StringKey(v string) KeyValue {
	return KeyValue{kind: KindString, str: v}
}

// BytesKey returns a [KeyValue] of kind [KindBytes] holding a defensive copy of v.
// A nil slice produces a non-null empty byte slice.
func BytesKey(v []byte) KeyValue {
	if len(v) == 0 {
		return KeyValue{kind: KindBytes, raw: []byte{}}
	}
	return KeyValue{kind: KindBytes, raw: slices.Clone(v)}
}

// TimeKey returns a [KeyValue] of kind [KindTime] holding v.
// Non-zero timestamps are normalized to UTC with monotonic clock readings stripped;
// a zero [time.Time] is preserved as [KindTime] distinct from [NullKey].
func TimeKey(v time.Time) KeyValue {
	if v.IsZero() {
		return KeyValue{kind: KindTime}
	}
	return KeyValue{kind: KindTime, t: v.UTC().Round(0)}
}

// KeyFrom converts a Go value v into a validated [KeyValue].
//
// It handles nil, [KeyValue], all built-in boolean, integer, unsigned integer,
// floating-point, string, byte-slice, [time.Time], and [time.Duration] values
// (converting durations to nanosecond int64 values) along with typed pointers
// directly without heap allocation for scalar types. Defined primitive or
// byte-slice types and pointer chains up to depth 8 are resolved via reflection,
// with nil pointers mapping to [NullKey].
//
// NaN floats, invalid UTF-8 strings, invalid [KeyValue] kinds, pointer chains
// deeper than 8, and unsupported types return an error wrapping [ErrInvalidCursor].
func KeyFrom(v any) (KeyValue, error) {
	switch x := v.(type) {
	case nil:
		return NullKey(), nil
	case KeyValue:
		return validateKeyValue(x)
	case bool:
		return BoolKey(x), nil
	case int:
		return Int64Key(int64(x)), nil
	case int8:
		return Int64Key(int64(x)), nil
	case int16:
		return Int64Key(int64(x)), nil
	case int32:
		return Int64Key(int64(x)), nil
	case int64:
		return Int64Key(x), nil
	case uint:
		return Uint64Key(uint64(x)), nil
	case uint8:
		return Uint64Key(uint64(x)), nil
	case uint16:
		return Uint64Key(uint64(x)), nil
	case uint32:
		return Uint64Key(uint64(x)), nil
	case uint64:
		return Uint64Key(x), nil
	case uintptr:
		return Uint64Key(uint64(x)), nil
	case float32:
		return float64KeyChecked(float64(x))
	case float64:
		return float64KeyChecked(x)
	case string:
		return stringKeyChecked(x)
	case []byte:
		return BytesKey(x), nil
	case time.Time:
		return TimeKey(x), nil
	case time.Duration:
		return Int64Key(int64(x)), nil
	default:
		return keyFromPointerOrReflect(v)
	}
}

func keyFromPointerOrReflect(v any) (KeyValue, error) {
	switch x := v.(type) {
	case *KeyValue:
		if x == nil {
			return NullKey(), nil
		}
		return validateKeyValue(*x)
	case *bool:
		if x == nil {
			return NullKey(), nil
		}
		return BoolKey(*x), nil
	case *int:
		return intPtrKey(x)
	case *int8:
		return intPtrKey(x)
	case *int16:
		return intPtrKey(x)
	case *int32:
		return intPtrKey(x)
	case *int64:
		return intPtrKey(x)
	case *uint:
		return uintPtrKey(x)
	case *uint8:
		return uintPtrKey(x)
	case *uint16:
		return uintPtrKey(x)
	case *uint32:
		return uintPtrKey(x)
	case *uint64:
		return uintPtrKey(x)
	case *uintptr:
		return uintPtrKey(x)
	case *float32:
		if x == nil {
			return NullKey(), nil
		}
		return float64KeyChecked(float64(*x))
	case *float64:
		if x == nil {
			return NullKey(), nil
		}
		return float64KeyChecked(*x)
	case *string:
		if x == nil {
			return NullKey(), nil
		}
		return stringKeyChecked(*x)
	case *[]byte:
		if x == nil {
			return NullKey(), nil
		}
		return BytesKey(*x), nil
	case *time.Time:
		if x == nil {
			return NullKey(), nil
		}
		return TimeKey(*x), nil
	case *time.Duration:
		if x == nil {
			return NullKey(), nil
		}
		return Int64Key(int64(*x)), nil
	default:
		return keyFromReflect(v)
	}
}

func intPtrKey[T ~int | ~int8 | ~int16 | ~int32 | ~int64](p *T) (KeyValue, error) {
	if p == nil {
		return NullKey(), nil
	}
	return Int64Key(int64(*p)), nil
}

func uintPtrKey[T ~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~uintptr](p *T) (KeyValue, error) {
	if p == nil {
		return NullKey(), nil
	}
	return Uint64Key(uint64(*p)), nil
}

func float64KeyChecked(f float64) (KeyValue, error) {
	if math.IsNaN(f) {
		return KeyValue{}, fmt.Errorf("%w: float key must not be NaN", ErrInvalidCursor)
	}
	return Float64Key(f), nil
}

func stringKeyChecked(s string) (KeyValue, error) {
	if !utf8.ValidString(s) {
		return KeyValue{}, fmt.Errorf("%w: string key must be valid UTF-8", ErrInvalidCursor)
	}
	return StringKey(s), nil
}

func validateKeyValue(k KeyValue) (KeyValue, error) {
	if !k.kind.Valid() {
		return KeyValue{}, fmt.Errorf("%w: unknown key kind %d", ErrInvalidCursor, k.kind)
	}
	if k.kind == KindFloat64 && math.IsNaN(k.f64) {
		return KeyValue{}, fmt.Errorf("%w: float key must not be NaN", ErrInvalidCursor)
	}
	if k.kind == KindString && !utf8.ValidString(k.str) {
		return KeyValue{}, fmt.Errorf("%w: string key must be valid UTF-8", ErrInvalidCursor)
	}
	return k, nil
}

func keyFromReflect(v any) (KeyValue, error) {
	rv := reflect.ValueOf(v)
	if !rv.IsValid() {
		return NullKey(), nil
	}
	for depth := 0; rv.Kind() == reflect.Pointer; depth++ {
		if depth >= maxKeyPointerDepth {
			return KeyValue{}, fmt.Errorf("%w: pointer indirection exceeds maximum depth of %d", ErrInvalidCursor, maxKeyPointerDepth)
		}
		if rv.IsNil() {
			return NullKey(), nil
		}
		rv = rv.Elem()
	}

	if rv.CanInterface() {
		switch x := rv.Interface().(type) {
		case time.Time:
			return TimeKey(x), nil
		case KeyValue:
			return validateKeyValue(x)
		}
	}

	switch rv.Kind() {
	case reflect.Bool:
		return BoolKey(rv.Bool()), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return Int64Key(rv.Int()), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return Uint64Key(rv.Uint()), nil
	case reflect.Float32, reflect.Float64:
		f := rv.Float()
		if math.IsNaN(f) {
			return KeyValue{}, fmt.Errorf("%w: float key must not be NaN", ErrInvalidCursor)
		}
		return Float64Key(f), nil
	case reflect.String:
		s := rv.String()
		if !utf8.ValidString(s) {
			return KeyValue{}, fmt.Errorf("%w: string key must be valid UTF-8", ErrInvalidCursor)
		}
		return StringKey(s), nil
	case reflect.Slice:
		if rv.Type().Elem().Kind() == reflect.Uint8 {
			return BytesKey(rv.Bytes()), nil
		}
	default:
	}
	return KeyValue{}, fmt.Errorf("%w: unsupported key type %T", ErrInvalidCursor, v)
}

// Kind returns the [KeyKind] of k.
func (k KeyValue) Kind() KeyKind {
	return k.kind
}

// IsNull reports whether k has kind [KindNull].
func (k KeyValue) IsNull() bool {
	return k.kind == KindNull
}

// AsBool returns the underlying boolean value if k has kind [KindBool].
func (k KeyValue) AsBool() (bool, bool) {
	if k.kind != KindBool {
		return false, false
	}
	return k.b, true
}

// AsInt64 returns the underlying int64 value if k has kind [KindInt64].
func (k KeyValue) AsInt64() (int64, bool) {
	if k.kind != KindInt64 {
		return 0, false
	}
	return k.i64, true
}

// AsUint64 returns the underlying uint64 value if k has kind [KindUint64].
func (k KeyValue) AsUint64() (uint64, bool) {
	if k.kind != KindUint64 {
		return 0, false
	}
	return k.u64, true
}

// AsFloat64 returns the underlying float64 value if k has kind [KindFloat64].
func (k KeyValue) AsFloat64() (float64, bool) {
	if k.kind != KindFloat64 {
		return 0, false
	}
	return k.f64, true
}

// AsString returns the underlying string value if k has kind [KindString].
func (k KeyValue) AsString() (string, bool) {
	if k.kind != KindString {
		return "", false
	}
	return k.str, true
}

// AsBytes returns a defensive copy of the underlying byte slice if k has kind [KindBytes].
func (k KeyValue) AsBytes() ([]byte, bool) {
	if k.kind != KindBytes {
		return nil, false
	}
	if len(k.raw) == 0 {
		return []byte{}, true
	}
	return slices.Clone(k.raw), true
}

// AsTime returns the underlying UTC timestamp if k has kind [KindTime].
func (k KeyValue) AsTime() (time.Time, bool) {
	if k.kind != KindTime {
		return time.Time{}, false
	}
	return k.t, true
}

// Equal reports whether k and other have the same kind and equal values.
func (k KeyValue) Equal(other KeyValue) bool {
	if k.kind != other.kind {
		return false
	}
	switch k.kind {
	case KindNull:
		return true
	case KindBool:
		return k.b == other.b
	case KindInt64:
		return k.i64 == other.i64
	case KindUint64:
		return k.u64 == other.u64
	case KindFloat64:
		return k.f64 == other.f64 || (math.IsNaN(k.f64) && math.IsNaN(other.f64))
	case KindString:
		return k.str == other.str
	case KindBytes:
		return bytes.Equal(k.raw, other.raw)
	case KindTime:
		return k.t.Equal(other.t)
	default:
		return false
	}
}

// Cursor holds the pagination resume position serialized inside an opaque page token,
// supporting keyset keys, non-negative offsets, and remaining degraded skip counts.
type Cursor struct {
	Keys          []KeyValue
	Offset        int64
	RemainingSkip int64
}

// IsZero reports whether c has no keys, zero offset, and zero remaining skip.
func (c Cursor) IsZero() bool {
	return len(c.Keys) == 0 && c.Offset == 0 && c.RemainingSkip == 0
}

// Equal reports whether c and other have identical offset, remaining skip, and key values.
func (c Cursor) Equal(other Cursor) bool {
	if c.Offset != other.Offset || c.RemainingSkip != other.RemainingSkip || len(c.Keys) != len(other.Keys) {
		return false
	}
	for i := range c.Keys {
		if !c.Keys[i].Equal(other.Keys[i]) {
			return false
		}
	}
	return true
}

// Clone returns a deep copy of c whose Keys slice can be mutated without affecting c.
func (c Cursor) Clone() Cursor {
	out := Cursor{
		Offset:        c.Offset,
		RemainingSkip: c.RemainingSkip,
	}
	if len(c.Keys) > 0 {
		out.Keys = make([]KeyValue, len(c.Keys))
		for i, k := range c.Keys {
			if k.kind == KindBytes {
				out.Keys[i] = BytesKey(k.raw)
			} else {
				out.Keys[i] = k
			}
		}
	}
	return out
}

// Fingerprint is a SHA-256 digest binding a page token to the immutable query
// parameters (such as parent, filter, and order_by) of a paginated request.
// The zero value represents an absent fingerprint.
type Fingerprint struct {
	sum [sha256.Size]byte
}

// NewFingerprint computes a domain-separated, length-prefixed [Fingerprint] over parts.
// Passing zero arguments returns the zero [Fingerprint].
func NewFingerprint(parts ...string) Fingerprint {
	if len(parts) == 0 {
		return Fingerprint{}
	}
	var b FingerprintBuilder
	for _, p := range parts {
		b.String(p)
	}
	return b.Sum()
}

// IsZero reports whether f is the zero [Fingerprint].
func (f Fingerprint) IsZero() bool {
	return subtle.ConstantTimeCompare(f.sum[:], zeroFingerprint.sum[:]) == 1
}

// Equal compares f and other in constant time.
func (f Fingerprint) Equal(other Fingerprint) bool {
	return subtle.ConstantTimeCompare(f.sum[:], other.sum[:]) == 1
}

// Bytes returns a defensive 32-byte copy of the digest, or nil if f is zero.
func (f Fingerprint) Bytes() []byte {
	if f.IsZero() {
		return nil
	}
	return slices.Clone(f.sum[:])
}

// FingerprintBuilder incrementally hashes typed request parameters into a [Fingerprint]
// using domain-separated, type-tagged, length-prefixed framing.
// The zero value is ready to use; calling methods on a nil receiver is a no-op.
type FingerprintBuilder struct {
	h hash.Hash
}

func (b *FingerprintBuilder) init() {
	if b.h == nil {
		b.h = sha256.New()
		b.h.Write(fingerprintDomain)
	}
}

// String appends a length-prefixed string parameter to b and returns b for chaining.
func (b *FingerprintBuilder) String(s string) *FingerprintBuilder {
	if b == nil {
		return nil
	}
	b.init()
	var hdr [9]byte
	hdr[0] = 0x01
	binary.BigEndian.PutUint64(hdr[1:], uint64(len(s)))
	b.h.Write(hdr[:])
	_, _ = b.h.Write([]byte(s))
	return b
}

// Bool appends a typed boolean parameter to b and returns b for chaining.
func (b *FingerprintBuilder) Bool(v bool) *FingerprintBuilder {
	if b == nil {
		return nil
	}
	b.init()
	var buf [2]byte
	buf[0] = 0x02
	if v {
		buf[1] = 1
	}
	b.h.Write(buf[:])
	return b
}

// Int64 appends a typed signed 64-bit integer parameter to b and returns b for chaining.
func (b *FingerprintBuilder) Int64(v int64) *FingerprintBuilder {
	if b == nil {
		return nil
	}
	b.init()
	var buf [9]byte
	buf[0] = 0x03
	_, _ = binary.Encode(buf[1:], binary.BigEndian, v)
	b.h.Write(buf[:])
	return b
}

// Bytes appends a length-prefixed byte-slice parameter to b and returns b for chaining.
func (b *FingerprintBuilder) Bytes(v []byte) *FingerprintBuilder {
	if b == nil {
		return nil
	}
	b.init()
	var hdr [9]byte
	hdr[0] = 0x04
	binary.BigEndian.PutUint64(hdr[1:], uint64(len(v)))
	b.h.Write(hdr[:])
	b.h.Write(v)
	return b
}

// Sum returns the [Fingerprint] of all parameters appended so far without mutating b.
// It returns the zero [Fingerprint] if b is nil or no parameters have been appended.
func (b *FingerprintBuilder) Sum() Fingerprint {
	if b == nil || b.h == nil {
		return Fingerprint{}
	}
	var fp Fingerprint
	b.h.Sum(fp.sum[:0])
	return fp
}

type tokenPayload struct {
	cursor         Cursor
	expiresAt      time.Time
	hasExpiry      bool
	fingerprint    Fingerprint
	hasFingerprint bool
}

func encodePayload(p tokenPayload, maxCursorKeys int) ([]byte, error) {
	if p.cursor.Offset < 0 {
		return nil, fmt.Errorf("%w: offset must not be negative", ErrInvalidCursor)
	}
	if p.cursor.RemainingSkip < 0 {
		return nil, fmt.Errorf("%w: remaining skip must not be negative", ErrInvalidCursor)
	}
	if len(p.cursor.Keys) > maxCursorKeys {
		return nil, fmt.Errorf("%w: cursor has %d keys, maximum is %d", ErrInvalidCursor, len(p.cursor.Keys), maxCursorKeys)
	}

	var flags byte
	if p.hasExpiry {
		flags |= payloadFlagHasExpiry
	}
	if p.hasFingerprint {
		flags |= payloadFlagHasFingerprint
	}

	buf := make([]byte, 0, 64)
	buf = append(buf, payloadVersion, flags)

	if p.hasExpiry {
		buf = appendEncodedTime(buf, p.expiresAt)
	}
	if p.hasFingerprint {
		buf = append(buf, p.fingerprint.sum[:]...)
	}

	buf = binary.AppendUvarint(buf, uint64(p.cursor.Offset))
	buf = binary.AppendUvarint(buf, uint64(p.cursor.RemainingSkip))
	buf = binary.AppendUvarint(buf, uint64(len(p.cursor.Keys)))

	for i, k := range p.cursor.Keys {
		var err error
		buf, err = appendEncodedKeyValue(buf, k, i)
		if err != nil {
			return nil, err
		}
	}
	return buf, nil
}

func appendEncodedTime(buf []byte, t time.Time) []byte {
	utc := t.UTC()
	buf = binary.AppendVarint(buf, utc.Unix())
	return binary.AppendVarint(buf, int64(utc.Nanosecond()))
}

func appendEncodedKeyValue(buf []byte, k KeyValue, index int) ([]byte, error) {
	if !k.kind.Valid() {
		return nil, fmt.Errorf("%w: key at index %d has unknown kind %d", ErrInvalidCursor, index, k.kind)
	}
	buf = append(buf, byte(k.kind))
	switch k.kind {
	case KindNull:
		return buf, nil
	case KindBool:
		if k.b {
			return append(buf, 1), nil
		}
		return append(buf, 0), nil
	case KindInt64:
		return binary.AppendVarint(buf, k.i64), nil
	case KindUint64:
		return binary.AppendUvarint(buf, k.u64), nil
	case KindFloat64:
		if math.IsNaN(k.f64) {
			return nil, fmt.Errorf("%w: key at index %d must not be NaN", ErrInvalidCursor, index)
		}
		return binary.BigEndian.AppendUint64(buf, math.Float64bits(k.f64)), nil
	case KindString:
		if !utf8.ValidString(k.str) {
			return nil, fmt.Errorf("%w: key at index %d must be valid UTF-8", ErrInvalidCursor, index)
		}
		buf = binary.AppendUvarint(buf, uint64(len(k.str)))
		return append(buf, k.str...), nil
	case KindBytes:
		buf = binary.AppendUvarint(buf, uint64(len(k.raw)))
		return append(buf, k.raw...), nil
	case KindTime:
		return appendEncodedTime(buf, k.t), nil
	default:
		return nil, fmt.Errorf("%w: key at index %d has unknown kind %d", ErrInvalidCursor, index, k.kind)
	}
}

func decodePayload(raw []byte, maxCursorKeys int) (tokenPayload, error) {
	if len(raw) < 2 {
		return tokenPayload{}, ErrInvalidToken
	}
	if raw[0] != payloadVersion {
		return tokenPayload{}, ErrInvalidToken
	}
	flags := raw[1]
	if flags&^payloadFlagAllMask != 0 {
		return tokenPayload{}, ErrInvalidToken
	}
	rest := raw[2:]

	var out tokenPayload
	if flags&payloadFlagHasExpiry != 0 {
		t, next, err := decodeTime(rest)
		if err != nil {
			return tokenPayload{}, err
		}
		out.hasExpiry = true
		out.expiresAt = t
		rest = next
	}
	if flags&payloadFlagHasFingerprint != 0 {
		if len(rest) < sha256.Size {
			return tokenPayload{}, ErrInvalidToken
		}
		copy(out.fingerprint.sum[:], rest[:sha256.Size])
		if out.fingerprint.IsZero() {
			return tokenPayload{}, ErrInvalidToken
		}
		out.hasFingerprint = true
		rest = rest[sha256.Size:]
	}

	offset, next, err := decodeNonNegativeInt64(rest)
	if err != nil {
		return tokenPayload{}, err
	}
	rest = next

	remainingSkip, next, err := decodeNonNegativeInt64(rest)
	if err != nil {
		return tokenPayload{}, err
	}
	rest = next

	if maxCursorKeys < 0 {
		return tokenPayload{}, ErrInvalidToken
	}
	keyCount, n := binary.Uvarint(rest)
	if n <= 0 {
		return tokenPayload{}, ErrInvalidToken
	}
	rest = rest[n:]
	if keyCount > math.MaxInt || int(keyCount) > maxCursorKeys || keyCount > uint64(len(rest)) {
		return tokenPayload{}, ErrInvalidToken
	}

	var keys []KeyValue
	if keyCount > 0 {
		keys = make([]KeyValue, 0, int(keyCount))
		for range keyCount {
			kv, next, err := decodeKeyValue(rest)
			if err != nil {
				return tokenPayload{}, err
			}
			keys = append(keys, kv)
			rest = next
		}
	}

	if len(rest) != 0 {
		return tokenPayload{}, ErrInvalidToken
	}

	out.cursor = Cursor{
		Keys:          keys,
		Offset:        offset,
		RemainingSkip: remainingSkip,
	}
	return out, nil
}

func decodeNonNegativeInt64(buf []byte) (int64, []byte, error) {
	v, n := binary.Uvarint(buf)
	if n <= 0 || v > math.MaxInt64 {
		return 0, nil, ErrInvalidToken
	}
	return int64(v), buf[n:], nil
}

func decodeTime(buf []byte) (time.Time, []byte, error) {
	sec, n := binary.Varint(buf)
	if n <= 0 {
		return time.Time{}, nil, ErrInvalidToken
	}
	rest := buf[n:]
	nsec, m := binary.Varint(rest)
	if m <= 0 || nsec < 0 || nsec > maxNanos {
		return time.Time{}, nil, ErrInvalidToken
	}
	t := time.Unix(sec, nsec).UTC()
	if t.IsZero() {
		t = time.Time{}
	}
	return t, rest[m:], nil
}

func decodeLengthPrefixedBytes(buf []byte) ([]byte, []byte, error) {
	size, n := binary.Uvarint(buf)
	if n <= 0 {
		return nil, nil, ErrInvalidToken
	}
	rest := buf[n:]
	if size > uint64(len(rest)) {
		return nil, nil, ErrInvalidToken
	}
	return rest[:size], rest[size:], nil
}

func decodeBoolKey(buf []byte) (KeyValue, []byte, error) {
	if len(buf) < 1 {
		return KeyValue{}, nil, ErrInvalidToken
	}
	switch buf[0] {
	case 0:
		return BoolKey(false), buf[1:], nil
	case 1:
		return BoolKey(true), buf[1:], nil
	default:
		return KeyValue{}, nil, ErrInvalidToken
	}
}

func decodeFloat64Key(buf []byte) (KeyValue, []byte, error) {
	if len(buf) < 8 {
		return KeyValue{}, nil, ErrInvalidToken
	}
	f := math.Float64frombits(binary.BigEndian.Uint64(buf[:8]))
	if math.IsNaN(f) {
		return KeyValue{}, nil, ErrInvalidToken
	}
	return Float64Key(f), buf[8:], nil
}

func decodeKeyValue(buf []byte) (KeyValue, []byte, error) {
	if len(buf) < 1 {
		return KeyValue{}, nil, ErrInvalidToken
	}
	kind := KeyKind(buf[0])
	rest := buf[1:]

	switch kind {
	case KindNull:
		return NullKey(), rest, nil
	case KindBool:
		return decodeBoolKey(rest)
	case KindInt64:
		v, n := binary.Varint(rest)
		if n <= 0 {
			return KeyValue{}, nil, ErrInvalidToken
		}
		return Int64Key(v), rest[n:], nil
	case KindUint64:
		v, n := binary.Uvarint(rest)
		if n <= 0 {
			return KeyValue{}, nil, ErrInvalidToken
		}
		return Uint64Key(v), rest[n:], nil
	case KindFloat64:
		return decodeFloat64Key(rest)
	case KindString:
		raw, next, err := decodeLengthPrefixedBytes(rest)
		if err != nil {
			return KeyValue{}, nil, err
		}
		s := string(raw)
		if !utf8.ValidString(s) {
			return KeyValue{}, nil, ErrInvalidToken
		}
		return StringKey(s), next, nil
	case KindBytes:
		raw, next, err := decodeLengthPrefixedBytes(rest)
		if err != nil {
			return KeyValue{}, nil, err
		}
		return BytesKey(raw), next, nil
	case KindTime:
		t, next, err := decodeTime(rest)
		if err != nil {
			return KeyValue{}, nil, err
		}
		return TimeKey(t), next, nil
	default:
		return KeyValue{}, nil, ErrInvalidToken
	}
}
