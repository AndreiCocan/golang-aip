package values_test

import (
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/values"
)

func TestDisplayName(t *testing.T) {
	nfd63 := strings.Repeat("e\u0301", 63)
	nfc63 := strings.Repeat("\u00e9", 63)
	nfd64 := strings.Repeat("e\u0301", 64)

	tests := []struct {
		name       string
		input      string
		opts       []values.DisplayNameOptions
		want       string
		wantLen    int
		wantErr    error
		wantReason string
		wantOptErr bool
	}{
		{name: "simple ASCII", input: "My Book", want: "My Book", wantLen: 7},
		{name: "empty allowed by default", input: "", want: "", wantLen: 0},
		{name: "empty rejected with NonEmpty", input: "", opts: []values.DisplayNameOptions{{NonEmpty: true}}, wantErr: values.ErrInvalidDisplayName, wantReason: values.ReasonInvalidDisplayName},
		{name: "whitespace-only rejected with NonEmpty", input: "   ", opts: []values.DisplayNameOptions{{NonEmpty: true}}, wantErr: values.ErrInvalidDisplayName, wantReason: values.ReasonInvalidDisplayName},
		{name: "NFD normalized to NFC before 63 code-point count", input: nfd63, want: nfc63, wantLen: 63},
		{name: "NFD 64 composed exceeds 63", input: nfd64, wantErr: values.ErrDisplayNameTooLong, wantReason: values.ReasonDisplayNameTooLong},
		{name: "strict NFC rejects NFD", input: "estare\u0301", opts: []values.DisplayNameOptions{{StrictNFC: true}}, wantErr: values.ErrDisplayNameNotNFC, wantReason: values.ReasonDisplayNameNotNFC},
		{name: "strict NFC accepts NFC", input: "estar\u00e9", opts: []values.DisplayNameOptions{{StrictNFC: true}}, want: "estar\u00e9", wantLen: 6},
		{name: "DisableNFC preserves NFD", input: "estare\u0301", opts: []values.DisplayNameOptions{{DisableNFC: true}}, want: "estare\u0301", wantLen: 7},
		{name: "custom max length", input: "abcdef", opts: []values.DisplayNameOptions{{MaxLength: 5}}, wantErr: values.ErrDisplayNameTooLong, wantReason: values.ReasonDisplayNameTooLong},
		{name: "DisableMaxLength permits >63", input: strings.Repeat("a", 200), opts: []values.DisplayNameOptions{{DisableMaxLength: true}}, want: strings.Repeat("a", 200), wantLen: 200},
		{name: "invalid UTF-8 rejected", input: "abc\xff", wantErr: values.ErrInvalidUTF8, wantReason: values.ReasonInvalidUTF8},
		{name: "negative max length invalid", input: "a", opts: []values.DisplayNameOptions{{MaxLength: -1}}, wantOptErr: true},
		{name: "conflicting max length options", input: "a", opts: []values.DisplayNameOptions{{MaxLength: 10, DisableMaxLength: true}}, wantOptErr: true},
		{name: "conflicting max length options across structs", input: "a", opts: []values.DisplayNameOptions{{MaxLength: 10}, {DisableMaxLength: true}}, wantOptErr: true},
		{name: "conflicting NFC options", input: "a", opts: []values.DisplayNameOptions{{StrictNFC: true, DisableNFC: true}}, wantOptErr: true},
		{name: "conflicting NFC options across structs", input: "a", opts: []values.DisplayNameOptions{{StrictNFC: true}, {DisableNFC: true}}, wantOptErr: true},
		{name: "zero option struct", input: "Hello", opts: []values.DisplayNameOptions{{}}, want: "Hello", wantLen: 5},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := values.ParseDisplayName(tc.input, tc.opts...)
			valErr := values.ValidateDisplayName(tc.input, tc.opts...)
			if tc.wantOptErr {
				assertInvalidOption(t, err)
				assertInvalidOption(t, valErr)
				return
			}
			if tc.wantErr != nil {
				assertStatusError(t, err, aipstatus.CodeInvalidArgument, tc.wantReason, tc.wantErr, "", "")
				assertStatusError(t, valErr, aipstatus.CodeInvalidArgument, tc.wantReason, tc.wantErr, "", "")
				return
			}
			if err != nil || valErr != nil {
				t.Fatalf("unexpected errors: parse=%v validate=%v", err, valErr)
			}
			if got.String() != tc.want {
				t.Errorf("String() = %q, want %q", got.String(), tc.want)
			}
			if got.CodePointLen() != tc.wantLen {
				t.Errorf("CodePointLen() = %d, want %d", got.CodePointLen(), tc.wantLen)
			}
			if got.IsZero() != (tc.want == "") {
				t.Errorf("IsZero() = %v, want %v", got.IsZero(), tc.want == "")
			}
		})
	}
}

func TestDisplayNameZeroAndMarshaling(t *testing.T) {
	var zero values.DisplayName
	if !zero.IsZero() || zero.String() != "" || zero.CodePointLen() != 0 {
		t.Fatalf("unexpected zero DisplayName: %+v", zero)
	}
	b, err := zero.MarshalText()
	if err != nil || len(b) != 0 {
		t.Fatalf("zero.MarshalText() = (%q, %v), want empty nil", b, err)
	}

	dn := values.MustParseDisplayName("estare\u0301")
	b, err = dn.MarshalText()
	if err != nil || string(b) != "estar\u00e9" {
		t.Fatalf("MarshalText() = (%q, %v)", b, err)
	}
	var decoded values.DisplayName
	if err := decoded.UnmarshalText(b); err != nil || decoded != dn {
		t.Fatalf("UnmarshalText(%q) = (%v, %v), want %v", b, decoded, err, dn)
	}
	if err := decoded.UnmarshalText(nil); err != nil || !decoded.IsZero() {
		t.Fatalf("UnmarshalText(nil) = (%v, %v), want zero", decoded, err)
	}
	if err := decoded.UnmarshalText([]byte(strings.Repeat("a", 64))); !errors.Is(err, values.ErrDisplayNameTooLong) {
		t.Errorf("UnmarshalText(too long) = %v, want ErrDisplayNameTooLong", err)
	}

	var nilDN *values.DisplayName
	if err := nilDN.UnmarshalText([]byte("abc")); !errors.Is(err, values.ErrInvalidDisplayName) {
		t.Errorf("nil.UnmarshalText() = %v, want ErrInvalidDisplayName", err)
	}

	defer func() {
		if recover() == nil {
			t.Fatal("MustParseDisplayName(too long) did not panic")
		}
	}()
	values.MustParseDisplayName(strings.Repeat("a", 64))
}

func TestValidateAnnotationKey(t *testing.T) {
	maxName := strings.Repeat("a", values.MaxAnnotationNameLength)
	tooLongName := strings.Repeat("a", values.MaxAnnotationNameLength+1)
	maxPrefix := strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63) + "." + strings.Repeat("d", 61)
	if len(maxPrefix) != values.MaxAnnotationPrefixLength {
		t.Fatalf("test setup bug: len(maxPrefix) = %d, want %d", len(maxPrefix), values.MaxAnnotationPrefixLength)
	}
	tooLongPrefix := maxPrefix + "x"

	tests := []struct {
		name       string
		key        string
		opts       []values.AnnotationOptions
		wantErr    error
		wantReason string
	}{
		{name: "valid dot-namespaced key", key: "example.com/build-id"},
		{name: "valid multi-label prefix and special name chars", key: "app.kubernetes.io/part-of_v1.2"},
		{name: "valid max name and max prefix", key: maxPrefix + "/" + maxName},
		{name: "single char name", key: "a.b/x"},
		{name: "bare key rejected by default", key: "build-id", wantErr: values.ErrInvalidAnnotationKey, wantReason: values.ReasonInvalidAnnotationKey},
		{name: "single-label prefix rejected by default", key: "localhost/build-id", wantErr: values.ErrInvalidAnnotationKey, wantReason: values.ReasonInvalidAnnotationKey},
		{name: "bare key allowed with DisableDotNamespacedKeys", key: "build-id", opts: []values.AnnotationOptions{{DisableDotNamespacedKeys: true}}},
		{name: "single-label prefix allowed with DisableDotNamespacedKeys", key: "localhost/build-id", opts: []values.AnnotationOptions{{DisableDotNamespacedKeys: true}}},
		{name: "zero option struct", key: "example.com/build-id", opts: []values.AnnotationOptions{{}}},
		{name: "empty rejected", key: "", wantErr: values.ErrInvalidAnnotationKey, wantReason: values.ReasonInvalidAnnotationKey},
		{name: "multiple slashes rejected", key: "example.com/a/b", wantErr: values.ErrInvalidAnnotationKey, wantReason: values.ReasonInvalidAnnotationKey},
		{name: "uppercase prefix rejected", key: "Example.com/key", wantErr: values.ErrInvalidAnnotationKey, wantReason: values.ReasonInvalidAnnotationKey},
		{name: "underscore in prefix rejected", key: "ex_ample.com/key", wantErr: values.ErrInvalidAnnotationKey, wantReason: values.ReasonInvalidAnnotationKey},
		{name: "prefix label starts with hyphen", key: "-example.com/key", wantErr: values.ErrInvalidAnnotationKey, wantReason: values.ReasonInvalidAnnotationKey},
		{name: "prefix label ends with hyphen", key: "example-.com/key", wantErr: values.ErrInvalidAnnotationKey, wantReason: values.ReasonInvalidAnnotationKey},
		{name: "prefix empty label", key: "example..com/key", wantErr: values.ErrInvalidAnnotationKey, wantReason: values.ReasonInvalidAnnotationKey},
		{name: "prefix > 253 bytes", key: tooLongPrefix + "/key", wantErr: values.ErrInvalidAnnotationKey, wantReason: values.ReasonInvalidAnnotationKey},
		{name: "name > 63 bytes", key: "example.com/" + tooLongName, wantErr: values.ErrInvalidAnnotationKey, wantReason: values.ReasonInvalidAnnotationKey},
		{name: "name starts with hyphen", key: "example.com/-key", wantErr: values.ErrInvalidAnnotationKey, wantReason: values.ReasonInvalidAnnotationKey},
		{name: "name ends with dot", key: "example.com/key.", wantErr: values.ErrInvalidAnnotationKey, wantReason: values.ReasonInvalidAnnotationKey},
		{name: "name contains space", key: "example.com/my key", wantErr: values.ErrInvalidAnnotationKey, wantReason: values.ReasonInvalidAnnotationKey},
		{name: "invalid UTF-8 key", key: "example.com/\xff", wantErr: values.ErrInvalidUTF8, wantReason: values.ReasonInvalidUTF8},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := values.ValidateAnnotationKey(tc.key, tc.opts...)
			if tc.wantErr != nil {
				assertStatusError(t, err, aipstatus.CodeInvalidArgument, tc.wantReason, tc.wantErr, "", "")
				return
			}
			if err != nil {
				t.Fatalf("ValidateAnnotationKey(%q) unexpected error: %v", tc.key, err)
			}
		})
	}

	err := values.ValidateAnnotationKey("bad", values.AnnotationOptions{Field: "annotations", ErrorDomain: "api.example.com"})
	assertStatusError(t, err, aipstatus.CodeInvalidArgument, values.ReasonInvalidAnnotationKey, values.ErrInvalidAnnotationKey, "annotations", "api.example.com")
	assertInvalidOption(t, values.ValidateAnnotationKey("example.com/k", values.AnnotationOptions{Field: "   "}))
	assertInvalidOption(t, values.ValidateAnnotationKey("example.com/k", values.AnnotationOptions{ErrorDomain: "bad domain"}))
	assertInvalidOption(t, values.ValidateAnnotationKey("example.com/k", values.AnnotationOptions{MaxBytes: -1}))
}

func TestValidateAnnotations(t *testing.T) {
	if err := values.ValidateAnnotations(nil); err != nil {
		t.Fatalf("ValidateAnnotations(nil) = %v, want nil", err)
	}
	if err := values.ValidateAnnotations(map[string]string{}); err != nil {
		t.Fatalf("ValidateAnnotations(empty) = %v, want nil", err)
	}

	validMap := map[string]string{
		"example.com/a": "1",
		"example.com/b": "2",
	}
	if err := values.ValidateAnnotations(validMap); err != nil {
		t.Fatalf("ValidateAnnotations(valid) = %v, want nil", err)
	}

	if allocs := testing.AllocsPerRun(100, func() {
		if err := values.ValidateAnnotations(validMap); err != nil {
			t.Fatal(err)
		}
	}); allocs != 0 {
		t.Errorf("ValidateAnnotations(valid) allocs = %v, want 0", allocs)
	}

	if allocs := testing.AllocsPerRun(100, func() {
		if err := values.ValidateAnnotations(validMap, values.AnnotationOptions{MaxBytes: 1024, Field: "annotations"}); err != nil {
			t.Fatal(err)
		}
	}); allocs != 0 {
		t.Errorf("ValidateAnnotations(valid, single struct) allocs = %v, want 0", allocs)
	}

	multiBad := map[string]string{
		"z-bad":         "v",
		"a-bad":         "v",
		"m-bad":         "v",
		"example.com/x": "ok",
	}
	for range 25 {
		err := values.ValidateAnnotations(multiBad)
		assertStatusError(t, err, aipstatus.CodeInvalidArgument, values.ReasonInvalidAnnotationKey, values.ErrInvalidAnnotationKey, "", "")
		info, _ := aipstatus.DetailAs[aipstatus.ErrorInfo](err)
		if info.Metadata["annotation_key"] != "a-bad" {
			t.Fatalf("deterministic failing key = %q, want a-bad", info.Metadata["annotation_key"])
		}
	}

	badVal := map[string]string{"example.com/a": "bad\xff"}
	assertStatusError(t, values.ValidateAnnotations(badVal), aipstatus.CodeInvalidArgument, values.ReasonInvalidUTF8, values.ErrInvalidUTF8, "", "")

	badUTF8Key := map[string]string{"\xff": "v"}
	assertStatusError(t, values.ValidateAnnotations(badUTF8Key), aipstatus.CodeInvalidArgument, values.ReasonInvalidUTF8, values.ErrInvalidUTF8, "", "")

	exactBudget := map[string]string{"a.b/k": strings.Repeat("x", 15)}
	if err := values.ValidateAnnotations(exactBudget, values.AnnotationOptions{MaxBytes: 20}); err != nil {
		t.Fatalf("exact byte budget failed: %v", err)
	}
	assertStatusError(
		t,
		values.ValidateAnnotations(exactBudget, values.AnnotationOptions{MaxBytes: 19}),
		aipstatus.CodeInvalidArgument,
		values.ReasonAnnotationsTooLarge,
		values.ErrAnnotationsTooLarge,
		"",
		"",
	)

	multiEntryBudget := map[string]string{
		"a.b/k1": "1234",
		"a.b/k2": "5678",
	}
	if err := values.ValidateAnnotations(multiEntryBudget, values.AnnotationOptions{MaxBytes: 20}); err != nil {
		t.Fatalf("multi-entry exact byte budget failed: %v", err)
	}
	assertStatusError(
		t,
		values.ValidateAnnotations(multiEntryBudget, values.AnnotationOptions{MaxBytes: 19}),
		aipstatus.CodeInvalidArgument,
		values.ReasonAnnotationsTooLarge,
		values.ErrAnnotationsTooLarge,
		"",
		"",
	)
	assertStatusError(
		t,
		values.ValidateAnnotations(multiEntryBudget, values.AnnotationOptions{MaxBytes: 3}),
		aipstatus.CodeInvalidArgument,
		values.ReasonAnnotationsTooLarge,
		values.ErrAnnotationsTooLarge,
		"",
		"",
	)
	if err := values.ValidateAnnotations(multiEntryBudget, values.AnnotationOptions{MaxBytes: math.MaxInt}); err != nil {
		t.Fatalf("MaxInt byte budget failed: %v", err)
	}
	if err := values.ValidateAnnotations(map[string]string{"bare": "v"}, values.AnnotationOptions{DisableDotNamespacedKeys: true}, values.AnnotationOptions{Field: "annotations", ErrorDomain: "api.example.com"}); err != nil {
		t.Fatalf("ValidateAnnotations with DisableDotNamespacedKeys failed: %v", err)
	}
	badAndLarge := map[string]string{
		"a.b/k1": strings.Repeat("x", 20),
		"z-bad":  "v",
	}
	assertStatusError(
		t,
		values.ValidateAnnotations(badAndLarge, values.AnnotationOptions{MaxBytes: 10}),
		aipstatus.CodeInvalidArgument,
		values.ReasonInvalidAnnotationKey,
		values.ErrInvalidAnnotationKey,
		"",
		"",
	)

	assertInvalidOption(t, values.ValidateAnnotations(validMap, values.AnnotationOptions{MaxBytes: -1}))
}

func TestValidateQuantity(t *testing.T) {
	type celsius float64

	if err := values.ValidateQuantity(0); err != nil {
		t.Fatalf("ValidateQuantity(0) = %v", err)
	}
	if err := values.ValidateQuantity(int32(42), values.QuantityOptions[int32]{Min: 1, Max: 100}); err != nil {
		t.Fatalf("ValidateQuantity(42) = %v", err)
	}
	assertStatusError(t, values.ValidateQuantity(-1), aipstatus.CodeInvalidArgument, values.ReasonInvalidQuantity, values.ErrInvalidQuantity, "", "")
	if err := values.ValidateQuantity(-5, values.QuantityOptions[int]{AllowNegative: true, Min: -10, Max: -1}); err != nil {
		t.Fatalf("ValidateQuantity(-5) with AllowNegative = %v", err)
	}
	if err := values.ValidateQuantity(-5, values.QuantityOptions[int]{AllowNegative: true}, values.QuantityOptions[int]{Min: -10, Max: -1}); err != nil {
		t.Fatalf("ValidateQuantity(-5) merged structs = %v", err)
	}
	assertStatusError(t, values.ValidateQuantity(-11, values.QuantityOptions[int]{AllowNegative: true, Min: -10}), aipstatus.CodeInvalidArgument, values.ReasonInvalidQuantity, values.ErrInvalidQuantity, "", "")
	assertStatusError(t, values.ValidateQuantity(101, values.QuantityOptions[int]{Max: 100}), aipstatus.CodeInvalidArgument, values.ReasonInvalidQuantity, values.ErrInvalidQuantity, "", "")

	for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		assertStatusError(t, values.ValidateQuantity(bad, values.QuantityOptions[float64]{AllowNegative: true}), aipstatus.CodeInvalidArgument, values.ReasonInvalidQuantity, values.ErrInvalidQuantity, "", "")
	}
	for _, bad := range []celsius{celsius(math.NaN()), celsius(math.Inf(1)), celsius(math.Inf(-1))} {
		assertStatusError(t, values.ValidateQuantity(bad, values.QuantityOptions[celsius]{AllowNegative: true}), aipstatus.CodeInvalidArgument, values.ReasonInvalidQuantity, values.ErrInvalidQuantity, "", "")
	}
	if err := values.ValidateQuantity(celsius(-40.5), values.QuantityOptions[celsius]{AllowNegative: true, Min: -273.15}); err != nil {
		t.Fatalf("ValidateQuantity(celsius) = %v", err)
	}

	assertInvalidOption(t, values.ValidateQuantity(1.0, values.QuantityOptions[float64]{Min: math.NaN()}))
	assertInvalidOption(t, values.ValidateQuantity(1.0, values.QuantityOptions[float64]{Max: math.Inf(1)}))
	assertInvalidOption(t, values.ValidateQuantity(5, values.QuantityOptions[int]{Min: -1}))
	assertInvalidOption(t, values.ValidateQuantity(5, values.QuantityOptions[int]{Max: -1}))
	assertInvalidOption(t, values.ValidateQuantity(5, values.QuantityOptions[int]{Min: 10, Max: 5}))
}

func TestRepeatedFields(t *testing.T) {
	if err := values.ValidateRepeated([]string{"a", "b"}); err != nil {
		t.Fatalf("ValidateRepeated = %v", err)
	}
	if err := values.ValidateRepeated([]int(nil)); err != nil {
		t.Fatalf("ValidateRepeated(nil) = %v", err)
	}
	assertStatusError(t, values.ValidateRepeated([]string{}, values.RepeatedOptions{NonEmpty: true}), aipstatus.CodeInvalidArgument, values.ReasonInvalidRepeatedField, values.ErrInvalidRepeatedField, "", "")
	assertStatusError(t, values.ValidateRepeated(make([]int, 101)), aipstatus.CodeInvalidArgument, values.ReasonInvalidRepeatedField, values.ErrInvalidRepeatedField, "", "")
	if err := values.ValidateRepeated(make([]int, 150), values.RepeatedOptions{DisableMaxItems: true}); err != nil {
		t.Fatalf("ValidateRepeated(DisableMaxItems) = %v", err)
	}
	assertStatusError(t, values.ValidateRepeated([]string{"a"}, values.RepeatedOptions{MinItems: 2}), aipstatus.CodeInvalidArgument, values.ReasonInvalidRepeatedField, values.ErrInvalidRepeatedField, "", "")

	assertInvalidOption(t, values.ValidateRepeated([]int{}, values.RepeatedOptions{MinItems: -1}))
	assertInvalidOption(t, values.ValidateRepeated([]int{}, values.RepeatedOptions{MaxItems: -1}))
	assertInvalidOption(t, values.ValidateRepeated([]int{}, values.RepeatedOptions{MaxItems: 5, DisableMaxItems: true}))
	assertInvalidOption(t, values.ValidateRepeated([]int{}, values.RepeatedOptions{MaxItems: 5}, values.RepeatedOptions{DisableMaxItems: true}))
	assertInvalidOption(t, values.ValidateRepeated([]int{}, values.RepeatedOptions{MinItems: 5, MaxItems: 3}))

	backing := []string{"a", "b", "sentinel"}
	caller := backing[:2]
	added, err := values.AddElement(caller, "c")
	if err != nil {
		t.Fatalf("AddElement failed: %v", err)
	}
	if diff := cmp.Diff([]string{"a", "b", "c"}, added); diff != "" {
		t.Errorf("AddElement mismatch (-want +got):\n%s", diff)
	}
	if backing[2] != "sentinel" {
		t.Errorf("AddElement mutated caller backing array: got %q, want sentinel", backing[2])
	}

	_, err = values.AddElement(caller, "b")
	assertStatusError(t, err, aipstatus.CodeAlreadyExists, values.ReasonElementAlreadyExists, values.ErrElementAlreadyExists, "", "")

	_, err = values.AddElement(caller, "c", values.RepeatedOptions{MaxItems: 2})
	assertStatusError(t, err, aipstatus.CodeInvalidArgument, values.ReasonInvalidRepeatedField, values.ErrInvalidRepeatedField, "", "")

	orig := []string{"a", "b", "c"}
	origSnapshot := append([]string(nil), orig...)
	removed, err := values.RemoveElement(orig, "b")
	if err != nil {
		t.Fatalf("RemoveElement failed: %v", err)
	}
	if diff := cmp.Diff([]string{"a", "c"}, removed); diff != "" {
		t.Errorf("RemoveElement mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(origSnapshot, orig); diff != "" {
		t.Errorf("RemoveElement mutated caller backing slice (-want +got):\n%s", diff)
	}

	_, err = values.RemoveElement(orig, "missing")
	assertStatusError(t, err, aipstatus.CodeNotFound, values.ReasonElementNotFound, values.ErrElementNotFound, "", "")

	_, err = values.RemoveElement([]string{"only"}, "only", values.RepeatedOptions{NonEmpty: true})
	assertStatusError(t, err, aipstatus.CodeInvalidArgument, values.ReasonInvalidRepeatedField, values.ErrInvalidRepeatedField, "", "")
}

func BenchmarkValidateDisplayNameASCII(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if err := values.ValidateDisplayName("Production Cluster Primary"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkValidateAnnotations(b *testing.B) {
	ann := map[string]string{
		"example.com/build-id":  "abc123",
		"example.com/commit":    "deadbeef",
		"app.kubernetes.io/env": "prod",
	}
	b.ReportAllocs()
	for b.Loop() {
		if err := values.ValidateAnnotations(ann); err != nil {
			b.Fatal(err)
		}
	}
}
