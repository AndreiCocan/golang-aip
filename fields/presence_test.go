package fields

import (
	"encoding/json"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestOptionalBasics(t *testing.T) {
	unset := Unset[int]()
	if unset.IsSet() || !unset.IsZero() {
		t.Fatalf("Unset() IsSet=%v IsZero=%v", unset.IsSet(), unset.IsZero())
	}
	if v, ok := unset.Get(); ok || v != 0 {
		t.Errorf("Unset().Get() = (%v, %v), want (0, false)", v, ok)
	}
	if got := unset.Value(); got != 0 {
		t.Errorf("Unset().Value() = %v, want 0", got)
	}
	if got := unset.Or(7); got != 7 {
		t.Errorf("Unset().Or(7) = %v, want 7", got)
	}
	if got := unset.Ptr(); got != nil {
		t.Errorf("Unset().Ptr() = %v, want nil", got)
	}

	zeroSet := Set(0)
	if !zeroSet.IsSet() || zeroSet.IsZero() {
		t.Fatalf("Set(0) IsSet=%v IsZero=%v", zeroSet.IsSet(), zeroSet.IsZero())
	}
	if v, ok := zeroSet.Get(); !ok || v != 0 {
		t.Errorf("Set(0).Get() = (%v, %v), want (0, true)", v, ok)
	}
	if got := zeroSet.Or(7); got != 0 {
		t.Errorf("Set(0).Or(7) = %v, want 0", got)
	}
	p := zeroSet.Ptr()
	if p == nil || *p != 0 {
		t.Fatalf("Set(0).Ptr() = %v, want pointer to 0", p)
	}
	*p = 99
	if zeroSet.Value() != 0 {
		t.Error("mutating Ptr() mutated Optional value")
	}

	if zeroSet == unset {
		t.Error("Set(0) == Unset[int](), want distinct")
	}
	if FromPtr[int](nil) != unset {
		t.Error("FromPtr(nil) != Unset[int]()")
	}
	n := 42
	if got := FromPtr(&n); got != Set(42) {
		t.Errorf("FromPtr(&42) = %v, want Set(42)", got)
	}
}

func TestOptionalJSON(t *testing.T) {
	type payload struct {
		Rating Optional[int]    `json:"rating,omitzero"`
		Title  Optional[string] `json:"title,omitzero"`
	}

	tests := []struct {
		name     string
		in       payload
		wantJSON string
	}{
		{
			name:     "both_unset_omitted",
			in:       payload{},
			wantJSON: `{}`,
		},
		{
			name:     "explicit_zero_kept",
			in:       payload{Rating: Set(0), Title: Set("")},
			wantJSON: `{"rating":0,"title":""}`,
		},
		{
			name:     "non_zero_values",
			in:       payload{Rating: Set(5), Title: Set("Dune")},
			wantJSON: `{"rating":5,"title":"Dune"}`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			b, err := json.Marshal(tc.in)
			if err != nil {
				t.Fatalf("Marshal failed: %v", err)
			}
			if string(b) != tc.wantJSON {
				t.Errorf("Marshal() = %s, want %s", b, tc.wantJSON)
			}
			var decoded payload
			if err := json.Unmarshal(b, &decoded); err != nil {
				t.Fatalf("Unmarshal failed: %v", err)
			}
			if decoded != tc.in {
				t.Errorf("roundtrip got %+v, want %+v", decoded, tc.in)
			}
		})
	}

	rawUnset, err := json.Marshal(Unset[int]())
	if err != nil {
		t.Fatalf("Marshal(Unset) err: %v", err)
	}
	if string(rawUnset) != "null" {
		t.Errorf("Marshal(Unset) = %s, want null", rawUnset)
	}

	opt := Set(42)
	if err := json.Unmarshal([]byte("  \t\n null \r\n "), &opt); err != nil {
		t.Fatalf("Unmarshal(whitespace null) err: %v", err)
	}
	if opt != Unset[int]() {
		t.Errorf("after null unmarshal got %+v, want zero Unset", opt)
	}

	opt2 := Set(10)
	if err := json.Unmarshal([]byte(`"not-an-int"`), &opt2); err == nil {
		t.Fatal("Unmarshal(bad type) succeeded, want error")
	}
	if opt2 != Set(10) {
		t.Errorf("failed Unmarshal mutated opt2 to %+v", opt2)
	}

	var p2 payload
	if err := json.Unmarshal([]byte(`{"rating": 0, "title": null}`), &p2); err != nil {
		t.Fatalf("Unmarshal mixed err: %v", err)
	}
	want := payload{Rating: Set(0), Title: Unset[string]()}
	if diff := cmp.Diff(want, p2, cmp.AllowUnexported(Optional[int]{}, Optional[string]{})); diff != "" {
		t.Errorf("mixed unmarshal mismatch (-want +got):\n%s", diff)
	}
}

func BenchmarkOptionalJSON(b *testing.B) {
	type payload struct {
		Rating Optional[int]    `json:"rating,omitzero"`
		Title  Optional[string] `json:"title,omitzero"`
		Active Optional[bool]   `json:"active,omitzero"`
	}
	in := payload{
		Rating: Set(0),
		Title:  Set("Dune"),
		Active: Unset[bool](),
	}
	raw := []byte(`{"rating":0,"title":"Dune"}`)
	b.ReportAllocs()
	for b.Loop() {
		data, err := json.Marshal(in)
		if err != nil {
			b.Fatal(err)
		}
		var out payload
		if err := json.Unmarshal(raw, &out); err != nil {
			b.Fatal(err)
		}
		_ = data
	}
}
