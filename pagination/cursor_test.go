package pagination

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

func TestKeyKindValidAndString(t *testing.T) {
	tests := []struct {
		kind      KeyKind
		wantValid bool
		wantStr   string
	}{
		{KindNull, true, "NULL"},
		{KindBool, true, "BOOL"},
		{KindInt64, true, "INT64"},
		{KindUint64, true, "UINT64"},
		{KindFloat64, true, "FLOAT64"},
		{KindString, true, "STRING"},
		{KindBytes, true, "BYTES"},
		{KindTime, true, "TIME"},
		{KeyKind(99), false, "KEY_KIND(99)"},
	}

	for _, tc := range tests {
		if got := tc.kind.Valid(); got != tc.wantValid {
			t.Errorf("KeyKind(%d).Valid() = %v, want %v", tc.kind, got, tc.wantValid)
		}
		if got := tc.kind.String(); got != tc.wantStr {
			t.Errorf("KeyKind(%d).String() = %q, want %q", tc.kind, got, tc.wantStr)
		}
	}
}

func TestKeyValueConstructorsAccessorsAndEquality(t *testing.T) {
	var zero KeyValue
	if !zero.IsNull() || zero.Kind() != KindNull || !zero.Equal(NullKey()) {
		t.Fatalf("zero KeyValue = %+v, want NullKey", zero)
	}

	if v, ok := BoolKey(true).AsBool(); !ok || !v {
		t.Fatalf("BoolKey(true).AsBool() = (%v, %v), want (true, true)", v, ok)
	}
	if _, ok := BoolKey(true).AsInt64(); ok {
		t.Fatal("BoolKey.AsInt64() succeeded unexpectedly")
	}

	if v, ok := Int64Key(-42).AsInt64(); !ok || v != -42 {
		t.Fatalf("Int64Key(-42).AsInt64() = (%d, %v), want (-42, true)", v, ok)
	}
	if v, ok := Uint64Key(99).AsUint64(); !ok || v != 99 {
		t.Fatalf("Uint64Key(99).AsUint64() = (%d, %v), want (99, true)", v, ok)
	}
	if v, ok := Float64Key(3.25).AsFloat64(); !ok || v != 3.25 {
		t.Fatalf("Float64Key(3.25).AsFloat64() = (%v, %v), want (3.25, true)", v, ok)
	}
	if !Float64Key(math.NaN()).Equal(Float64Key(math.NaN())) {
		t.Fatal("NaN KeyValue should equal NaN KeyValue")
	}
	if v, ok := StringKey("abc").AsString(); !ok || v != "abc" {
		t.Fatalf("StringKey.AsString() = (%q, %v), want (abc, true)", v, ok)
	}

	src := []byte{1, 2, 3}
	bk := BytesKey(src)
	src[0] = 99
	gotBytes, ok := bk.AsBytes()
	if !ok || !bytes.Equal(gotBytes, []byte{1, 2, 3}) {
		t.Fatalf("BytesKey defensive copy failed: got %v, ok=%v", gotBytes, ok)
	}
	gotBytes[1] = 88
	gotBytes2, _ := bk.AsBytes()
	if !bytes.Equal(gotBytes2, []byte{1, 2, 3}) {
		t.Fatalf("AsBytes defensive copy failed: got %v", gotBytes2)
	}
	if !BytesKey(nil).Equal(BytesKey([]byte{})) {
		t.Fatal("BytesKey(nil) should equal BytesKey([]byte{})")
	}
	if b, ok := BytesKey(nil).AsBytes(); !ok || b == nil || len(b) != 0 {
		t.Fatalf("BytesKey(nil).AsBytes() = (%#v, %v), want (non-nil empty, true)", b, ok)
	}

	loc := time.FixedZone("EST", -5*3600)
	localTime := time.Date(2025, 6, 15, 10, 30, 0, 123456789, loc)
	nowWithMono := time.Now()
	tk := TimeKey(localTime)
	gotTime, ok := tk.AsTime()
	if !ok || !gotTime.Equal(localTime) || gotTime.Location() != time.UTC {
		t.Fatalf("TimeKey().AsTime() = (%v, %v), want UTC %v", gotTime, ok, localTime.UTC())
	}
	tkMono := TimeKey(nowWithMono)
	gotMono, _ := tkMono.AsTime()
	if gotMono != nowWithMono.UTC().Round(0) {
		t.Fatalf("TimeKey() did not strip monotonic clock: got %v", gotMono)
	}

	zeroTimeKey := TimeKey(time.Time{})
	if zeroTimeKey.IsNull() || zeroTimeKey.Kind() != KindTime {
		t.Fatalf("TimeKey(zero) must be KindTime, not KindNull: kind=%v", zeroTimeKey.Kind())
	}
	if zeroTimeKey.Equal(NullKey()) {
		t.Fatal("TimeKey(zero) must not equal NullKey()")
	}
	if zt, ok := zeroTimeKey.AsTime(); !ok || !zt.IsZero() {
		t.Fatalf("TimeKey(zero).AsTime() = (%v, %v), want (zero, true)", zt, ok)
	}

	if _, ok := NullKey().AsBool(); ok {
		t.Fatal("NullKey.AsBool() succeeded")
	}
	if _, ok := NullKey().AsUint64(); ok {
		t.Fatal("NullKey.AsUint64() succeeded")
	}
	if _, ok := NullKey().AsFloat64(); ok {
		t.Fatal("NullKey.AsFloat64() succeeded")
	}
	if _, ok := NullKey().AsString(); ok {
		t.Fatal("NullKey.AsString() succeeded")
	}
	if _, ok := NullKey().AsBytes(); ok {
		t.Fatal("NullKey.AsBytes() succeeded")
	}
	if _, ok := NullKey().AsTime(); ok {
		t.Fatal("NullKey.AsTime() succeeded")
	}
	if Int64Key(1).Equal(Uint64Key(1)) {
		t.Fatal("different KeyKind values must not be equal")
	}
}

func TestCursorZeroEqualAndClone(t *testing.T) {
	var zero Cursor
	if !zero.IsZero() {
		t.Fatal("zero Cursor.IsZero() = false, want true")
	}

	c := Cursor{
		Keys: []KeyValue{
			NullKey(),
			BoolKey(true),
			Int64Key(-7),
			Uint64Key(11),
			Float64Key(1.5),
			StringKey("hello"),
			BytesKey([]byte{4, 5}),
			TimeKey(time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC)),
		},
		Offset:        10,
		RemainingSkip: 3,
	}
	if c.IsZero() {
		t.Fatal("non-zero Cursor.IsZero() = true, want false")
	}

	cloned := c.Clone()
	if !c.Equal(cloned) {
		t.Fatal("cloned cursor not equal to original")
	}
	cloned.Keys[5] = StringKey("mutated")
	if c.Equal(cloned) {
		t.Fatal("mutating cloned.Keys affected original cursor")
	}
	if got, _ := c.Keys[5].AsString(); got != "hello" {
		t.Fatalf("original cursor key mutated: got %q", got)
	}
}

func TestFingerprintAndBuilder(t *testing.T) {
	var zero Fingerprint
	if !zero.IsZero() {
		t.Fatal("zero Fingerprint.IsZero() = false, want true")
	}
	if zero.Bytes() != nil {
		t.Fatalf("zero Fingerprint.Bytes() = %v, want nil", zero.Bytes())
	}
	if !NewFingerprint().IsZero() {
		t.Fatal("NewFingerprint() with no args should be zero")
	}
	if NewFingerprint("").IsZero() {
		t.Fatal("NewFingerprint(\"\") must be non-zero")
	}

	fp1 := NewFingerprint("ab", "c")
	fp2 := NewFingerprint("a", "bc")
	if fp1.Equal(fp2) {
		t.Fatal("NewFingerprint(\"ab\", \"c\") collided with NewFingerprint(\"a\", \"bc\")")
	}

	var b FingerprintBuilder
	if !b.Sum().IsZero() {
		t.Fatal("empty FingerprintBuilder.Sum() should be zero")
	}
	b.String("ab").String("c")
	if !b.Sum().Equal(fp1) {
		t.Fatal("FingerprintBuilder.String mismatch with NewFingerprint")
	}
	if !b.Sum().Equal(fp1) {
		t.Fatal("second FingerprintBuilder.Sum() changed result")
	}

	raw := fp1.Bytes()
	if len(raw) != 32 {
		t.Fatalf("len(fp1.Bytes()) = %d, want 32", len(raw))
	}
	raw[0] ^= 0xff
	if bytes.Equal(raw, fp1.Bytes()) {
		t.Fatal("Fingerprint.Bytes() did not return a defensive copy")
	}

	var b1, b2, b3 FingerprintBuilder
	f1 := b1.String("parent").Bool(true).Int64(42).Bytes([]byte{1, 2}).Sum()
	f2 := b2.String("parent").Bool(true).Int64(42).Bytes([]byte{1, 2}).Sum()
	f3 := b3.String("parent").Bool(false).Int64(42).Bytes([]byte{1, 2}).Sum()
	if !f1.Equal(f2) {
		t.Fatal("identical FingerprintBuilder sequences produced different fingerprints")
	}
	if f1.Equal(f3) {
		t.Fatal("different Bool values produced identical fingerprints")
	}

	var nilBuilder *FingerprintBuilder
	if nilBuilder.String("a").Bool(true).Int64(1).Bytes([]byte{1}) != nil {
		t.Fatal("nil FingerprintBuilder chaining should return nil")
	}
	if !nilBuilder.Sum().IsZero() {
		t.Fatal("nil FingerprintBuilder.Sum() should be zero")
	}
}

func TestPayloadBinaryRoundTripAndStrictBounds(t *testing.T) {
	expiry := time.Date(2026, 5, 1, 12, 0, 0, 987654321, time.UTC)
	fp := NewFingerprint("projects/1", "state=ACTIVE")
	cur := Cursor{
		Keys: []KeyValue{
			NullKey(),
			BoolKey(false),
			BoolKey(true),
			Int64Key(math.MinInt64),
			Int64Key(math.MaxInt64),
			Uint64Key(0),
			Uint64Key(math.MaxUint64),
			Float64Key(math.Copysign(0, -1)),
			Float64Key(math.Inf(1)),
			Float64Key(math.Inf(-1)),
			StringKey(""),
			StringKey("héllo 🌍"),
			BytesKey(nil),
			BytesKey([]byte{0x00, 0xff, 0x10}),
			TimeKey(time.Time{}),
			TimeKey(time.Date(2026, 3, 4, 5, 6, 7, 890123456, time.UTC)),
		},
		Offset:        123456,
		RemainingSkip: 789,
	}

	in := tokenPayload{
		cursor:         cur,
		expiresAt:      expiry,
		hasExpiry:      true,
		fingerprint:    fp,
		hasFingerprint: true,
	}
	encoded, err := encodePayload(in, DefaultMaxCursorKeys)
	if err != nil {
		t.Fatalf("encodePayload() error = %v", err)
	}
	got, err := decodePayload(encoded, DefaultMaxCursorKeys)
	if err != nil {
		t.Fatalf("decodePayload() error = %v", err)
	}
	if !got.hasExpiry || !got.expiresAt.Equal(expiry) {
		t.Fatalf("expiresAt = (%v, %v), want (%v, true)", got.expiresAt, got.hasExpiry, expiry)
	}
	if !got.hasFingerprint || !got.fingerprint.Equal(fp) {
		t.Fatalf("fingerprint mismatch: has=%v", got.hasFingerprint)
	}
	if !got.cursor.Equal(cur) {
		t.Fatalf("cursor mismatch:\ngot:  %+v\nwant: %+v", got.cursor, cur)
	}
	if zt, ok := got.cursor.Keys[14].AsTime(); !ok || !zt.IsZero() {
		t.Fatalf("zero time did not round-trip distinctly: (%v, %v)", zt, ok)
	}
	if got.cursor.Keys[14].IsNull() {
		t.Fatal("zero time decoded as NullKey")
	}

	invalidEncode := []struct {
		name    string
		payload tokenPayload
		maxKeys int
	}{
		{
			name:    "negative offset",
			payload: tokenPayload{cursor: Cursor{Offset: -1}},
			maxKeys: 8,
		},
		{
			name:    "negative remaining skip",
			payload: tokenPayload{cursor: Cursor{RemainingSkip: -1}},
			maxKeys: 8,
		},
		{
			name:    "too many keys",
			payload: tokenPayload{cursor: Cursor{Keys: []KeyValue{Int64Key(1), Int64Key(2)}}},
			maxKeys: 1,
		},
		{
			name:    "NaN float",
			payload: tokenPayload{cursor: Cursor{Keys: []KeyValue{Float64Key(math.NaN())}}},
			maxKeys: 8,
		},
		{
			name:    "invalid UTF-8 string",
			payload: tokenPayload{cursor: Cursor{Keys: []KeyValue{StringKey("\xff\xfe")}}},
			maxKeys: 8,
		},
		{
			name:    "unknown key kind",
			payload: tokenPayload{cursor: Cursor{Keys: []KeyValue{{kind: KeyKind(99)}}}},
			maxKeys: 8,
		},
	}

	for _, tc := range invalidEncode {
		t.Run("encode_"+tc.name, func(t *testing.T) {
			if _, err := encodePayload(tc.payload, tc.maxKeys); !errors.Is(err, ErrInvalidCursor) {
				t.Fatalf("encodePayload() error = %v, want %v", err, ErrInvalidCursor)
			}
		})
	}

	trailing := append(append([]byte(nil), encoded...), 0x00)
	invalidBool := []byte{payloadVersion, 0, 0, 0, 1, byte(KindBool), 0x02}
	invalidKind := []byte{payloadVersion, 0, 0, 0, 1, 0x7f}
	badTimeNanos := []byte{payloadVersion, 0, 0, 0, 1, byte(KindTime), 0}
	badTimeNanos = binary.AppendVarint(badTimeNanos, 1_000_000_000)
	negTimeNanos := []byte{payloadVersion, 0, 0, 0, 1, byte(KindTime), 0}
	negTimeNanos = binary.AppendVarint(negTimeNanos, -1)
	nanKey := []byte{payloadVersion, 0, 0, 0, 1, byte(KindFloat64)}
	nanKey = binary.BigEndian.AppendUint64(nanKey, math.Float64bits(math.NaN()))
	badUTF8Key := []byte{payloadVersion, 0, 0, 0, 1, byte(KindString), 2, 0xff, 0xfe}
	negOffsetOverflow := append([]byte{payloadVersion, 0}, binary.AppendUvarint(nil, math.MaxInt64+1)...)
	zeroFP := append([]byte{payloadVersion, payloadFlagHasFingerprint}, make([]byte, 32)...)
	zeroFP = append(zeroFP, 0, 0, 0)

	invalidDecode := []struct {
		name string
		raw  []byte
	}{
		{"empty", nil},
		{"unknown version", []byte{0x02, 0x00, 0, 0, 0}},
		{"unknown flags", []byte{payloadVersion, 0x80, 0, 0, 0}},
		{"trailing bytes", trailing},
		{"invalid bool byte", invalidBool},
		{"unknown key kind", invalidKind},
		{"invalid time nanos", badTimeNanos},
		{"negative time nanos", negTimeNanos},
		{"NaN float", nanKey},
		{"invalid UTF-8 string", badUTF8Key},
		{"offset overflows int64", negOffsetOverflow},
		{"zero fingerprint with flag set", zeroFP},
		{"key count exceeds max", []byte{payloadVersion, 0, 0, 0, 10}},
	}

	for _, tc := range invalidDecode {
		t.Run("decode_"+tc.name, func(t *testing.T) {
			if _, err := decodePayload(tc.raw, 4); !errors.Is(err, ErrInvalidToken) {
				t.Fatalf("decodePayload() error = %v, want %v", err, ErrInvalidToken)
			}
		})
	}

	t.Run("decode_key_count_exceeds_remaining_bytes", func(t *testing.T) {
		hugeKeyCount := binary.AppendUvarint([]byte{payloadVersion, 0, 0, 0}, 1<<19)
		if _, err := decodePayload(hugeKeyCount, 1<<20); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("decodePayload(keyCount > len(rest)) error = %v, want %v", err, ErrInvalidToken)
		}

		oneShort := binary.AppendUvarint([]byte{payloadVersion, 0, 0, 0}, 3)
		oneShort = append(oneShort, byte(KindNull), byte(KindNull))
		if _, err := decodePayload(oneShort, 1<<20); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("decodePayload(keyCount == len(rest)+1) error = %v, want %v", err, ErrInvalidToken)
		}
	})
}

func TestKeyValueBytesImmutabilityDiff(t *testing.T) {
	orig := []byte("alpha")
	k := BytesKey(orig)
	got, ok := k.AsBytes()
	if !ok {
		t.Fatal("AsBytes() returned false")
	}
	if diff := cmp.Diff([]byte("alpha"), got); diff != "" {
		t.Fatalf("AsBytes() mismatch (-want +got):\n%s", diff)
	}
}

func TestKeyFrom(t *testing.T) {
	type (
		myBool  bool
		myInt   int32
		myUint  uint16
		myFloat float32
		myStr   string
		myBytes []byte
	)

	bVal := true
	iVal := -12
	i8Val := int8(-8)
	i16Val := int16(-16)
	i32Val := int32(-32)
	i64Val := int64(-64)
	uVal := uint(12)
	u8Val := uint8(8)
	u16Val := uint16(16)
	u32Val := uint32(32)
	u64Val := uint64(64)
	upVal := uintptr(128)
	f32Val := float32(1.5)
	f64Val := 2.75
	sVal := "hello"
	bsVal := []byte{1, 2, 3}
	tsVal := time.Date(2026, 6, 1, 12, 0, 0, 0, time.FixedZone("UTC+2", 7200))
	durVal := 5 * time.Second
	kvVal := StringKey("wrapped")
	pStr := &sVal
	ppStr := &pStr
	pTS := &tsVal
	ppTS := &pTS
	pKV := &kvVal
	ppKV := &pKV

	v1 := 42
	p1 := &v1
	p2 := &p1
	p3 := &p2
	p4 := &p3
	p5 := &p4
	p6 := &p5
	p7 := &p6
	p8 := &p7
	p9 := &p8

	var nilInt *int
	np2 := &nilInt
	np3 := &np2
	np4 := &np3
	np5 := &np4
	np6 := &np5
	np7 := &np6
	np8 := &np7

	valid := []struct {
		name string
		in   any
		want KeyValue
	}{
		{"nil", nil, NullKey()},
		{"KeyValue", kvVal, kvVal},
		{"*KeyValue", &kvVal, kvVal},
		{"nil *KeyValue", (*KeyValue)(nil), NullKey()},
		{"bool", bVal, BoolKey(true)},
		{"*bool", &bVal, BoolKey(true)},
		{"nil *bool", (*bool)(nil), NullKey()},
		{"int", iVal, Int64Key(-12)},
		{"*int", &iVal, Int64Key(-12)},
		{"nil *int", (*int)(nil), NullKey()},
		{"int8", i8Val, Int64Key(-8)},
		{"*int8", &i8Val, Int64Key(-8)},
		{"nil *int8", (*int8)(nil), NullKey()},
		{"int16", i16Val, Int64Key(-16)},
		{"*int16", &i16Val, Int64Key(-16)},
		{"nil *int16", (*int16)(nil), NullKey()},
		{"int32", i32Val, Int64Key(-32)},
		{"*int32", &i32Val, Int64Key(-32)},
		{"nil *int32", (*int32)(nil), NullKey()},
		{"int64", i64Val, Int64Key(-64)},
		{"*int64", &i64Val, Int64Key(-64)},
		{"nil *int64", (*int64)(nil), NullKey()},
		{"uint", uVal, Uint64Key(12)},
		{"*uint", &uVal, Uint64Key(12)},
		{"nil *uint", (*uint)(nil), NullKey()},
		{"uint8", u8Val, Uint64Key(8)},
		{"*uint8", &u8Val, Uint64Key(8)},
		{"nil *uint8", (*uint8)(nil), NullKey()},
		{"uint16", u16Val, Uint64Key(16)},
		{"*uint16", &u16Val, Uint64Key(16)},
		{"nil *uint16", (*uint16)(nil), NullKey()},
		{"uint32", u32Val, Uint64Key(32)},
		{"*uint32", &u32Val, Uint64Key(32)},
		{"nil *uint32", (*uint32)(nil), NullKey()},
		{"uint64", u64Val, Uint64Key(64)},
		{"*uint64", &u64Val, Uint64Key(64)},
		{"nil *uint64", (*uint64)(nil), NullKey()},
		{"uintptr", upVal, Uint64Key(128)},
		{"*uintptr", &upVal, Uint64Key(128)},
		{"nil *uintptr", (*uintptr)(nil), NullKey()},
		{"float32", f32Val, Float64Key(1.5)},
		{"*float32", &f32Val, Float64Key(1.5)},
		{"nil *float32", (*float32)(nil), NullKey()},
		{"float64", f64Val, Float64Key(2.75)},
		{"*float64", &f64Val, Float64Key(2.75)},
		{"nil *float64", (*float64)(nil), NullKey()},
		{"string", sVal, StringKey("hello")},
		{"*string", &sVal, StringKey("hello")},
		{"nil *string", (*string)(nil), NullKey()},
		{"bytes", bsVal, BytesKey([]byte{1, 2, 3})},
		{"nil bytes", []byte(nil), BytesKey(nil)},
		{"*bytes", &bsVal, BytesKey([]byte{1, 2, 3})},
		{"nil *bytes", (*[]byte)(nil), NullKey()},
		{"time.Time", tsVal, TimeKey(tsVal)},
		{"*time.Time", &tsVal, TimeKey(tsVal)},
		{"nil *time.Time", (*time.Time)(nil), NullKey()},
		{"time.Duration", durVal, Int64Key(int64(durVal))},
		{"*time.Duration", &durVal, Int64Key(int64(durVal))},
		{"nil *time.Duration", (*time.Duration)(nil), NullKey()},
		{"defined bool", myBool(true), BoolKey(true)},
		{"defined int", myInt(-9), Int64Key(-9)},
		{"defined uint", myUint(9), Uint64Key(9)},
		{"defined float", myFloat(2.5), Float64Key(2.5)},
		{"defined string", myStr("abc"), StringKey("abc")},
		{"defined bytes", myBytes{9, 8}, BytesKey([]byte{9, 8})},
		{"pointer depth 2 string", ppStr, StringKey("hello")},
		{"pointer depth 2 time", ppTS, TimeKey(tsVal)},
		{"pointer depth 2 KeyValue", ppKV, kvVal},
		{"pointer depth 8 value", p8, Int64Key(42)},
		{"pointer depth 8 nil leaf", np8, NullKey()},
	}

	for _, tc := range valid {
		t.Run(tc.name, func(t *testing.T) {
			got, err := KeyFrom(tc.in)
			if err != nil {
				t.Fatalf("KeyFrom(%T) unexpected error: %v", tc.in, err)
			}
			if !got.Equal(tc.want) {
				t.Fatalf("KeyFrom(%T) = %+v, want %+v", tc.in, got, tc.want)
			}
		})
	}

	nan32 := float32(math.NaN())
	nan64 := math.NaN()
	badUTF8 := "\xff\xfe"
	invalid := []struct {
		name string
		in   any
	}{
		{"float32 NaN", nan32},
		{"*float32 NaN", &nan32},
		{"float64 NaN", nan64},
		{"*float64 NaN", &nan64},
		{"defined float NaN", myFloat(nan32)},
		{"invalid UTF-8 string", badUTF8},
		{"invalid UTF-8 *string", &badUTF8},
		{"invalid UTF-8 defined string", myStr(badUTF8)},
		{"KeyValue NaN", Float64Key(nan64)},
		{"KeyValue invalid UTF-8", StringKey(badUTF8)},
		{"KeyValue invalid kind", KeyValue{kind: KeyKind(99)}},
		{"pointer depth 9", p9},
		{"unsupported struct", struct{ X int }{1}},
		{"unsupported slice", []int{1, 2}},
		{"unsupported map", map[string]int{"a": 1}},
	}

	for _, tc := range invalid {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			if _, err := KeyFrom(tc.in); !errors.Is(err, ErrInvalidCursor) {
				t.Fatalf("KeyFrom(%T) error = %v, want ErrInvalidCursor", tc.in, err)
			}
		})
	}
}

func BenchmarkKeyFrom(b *testing.B) {
	s := "resource-12345"
	i := int64(42)
	ts := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		val  any
	}{
		{"string", s},
		{"int64", i},
		{"time", ts},
		{"ptr_string", &s},
		{"nil", nil},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := KeyFrom(tc.val); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
