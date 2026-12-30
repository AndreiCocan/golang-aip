package fields

import (
	"errors"
	"testing"
)

func TestParseBehavior(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    Behavior
		wantErr bool
	}{
		{name: "unspecified", input: "UNSPECIFIED", want: BehaviorUnspecified},
		{name: "proto_unspecified", input: "FIELD_BEHAVIOR_UNSPECIFIED", want: BehaviorUnspecified},
		{name: "optional", input: "OPTIONAL", want: BehaviorOptional},
		{name: "required", input: "REQUIRED", want: BehaviorRequired},
		{name: "output_only", input: "OUTPUT_ONLY", want: BehaviorOutputOnly},
		{name: "input_only", input: "INPUT_ONLY", want: BehaviorInputOnly},
		{name: "immutable", input: "IMMUTABLE", want: BehaviorImmutable},
		{name: "unordered_list", input: "UNORDERED_LIST", want: BehaviorUnorderedList},
		{name: "identifier", input: "IDENTIFIER", want: BehaviorIdentifier},
		{name: "empty", input: "", wantErr: true},
		{name: "lowercase", input: "optional", wantErr: true},
		{name: "unknown", input: "MUTABLE", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseBehavior(tc.input)
			if tc.wantErr {
				if !errors.Is(err, ErrInvalidBehavior) {
					t.Fatalf("ParseBehavior(%q) err = %v, want ErrInvalidBehavior", tc.input, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseBehavior(%q) unexpected err: %v", tc.input, err)
			}
			if got != tc.want {
				t.Errorf("ParseBehavior(%q) = %v, want %v", tc.input, got, tc.want)
			}
		})
	}
}

func TestBehaviorHas(t *testing.T) {
	combined := BehaviorRequired | BehaviorImmutable

	tests := []struct {
		name string
		b    Behavior
		flag Behavior
		want bool
	}{
		{name: "unspecified_has_unspecified", b: BehaviorUnspecified, flag: BehaviorUnspecified, want: true},
		{name: "optional_not_has_unspecified", b: BehaviorOptional, flag: BehaviorUnspecified, want: false},
		{name: "combined_has_required", b: combined, flag: BehaviorRequired, want: true},
		{name: "combined_has_immutable", b: combined, flag: BehaviorImmutable, want: true},
		{name: "combined_has_both", b: combined, flag: combined, want: true},
		{name: "required_not_has_combined", b: BehaviorRequired, flag: combined, want: false},
		{name: "combined_not_has_optional", b: combined, flag: BehaviorOptional, want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.b.Has(tc.flag); got != tc.want {
				t.Errorf("(%v).Has(%v) = %v, want %v", tc.b, tc.flag, got, tc.want)
			}
		})
	}
}

func TestBehaviorValidate(t *testing.T) {
	tests := []struct {
		name    string
		b       Behavior
		wantErr bool
	}{
		{name: "unspecified", b: BehaviorUnspecified},
		{name: "optional", b: BehaviorOptional},
		{name: "required", b: BehaviorRequired},
		{name: "output_only", b: BehaviorOutputOnly},
		{name: "input_only", b: BehaviorInputOnly},
		{name: "immutable", b: BehaviorImmutable},
		{name: "unordered_list", b: BehaviorUnorderedList},
		{name: "identifier", b: BehaviorIdentifier},
		{name: "required_immutable", b: BehaviorRequired | BehaviorImmutable},
		{name: "optional_immutable", b: BehaviorOptional | BehaviorImmutable},
		{name: "output_only_immutable", b: BehaviorOutputOnly | BehaviorImmutable},
		{name: "output_only_unordered_list", b: BehaviorOutputOnly | BehaviorUnorderedList},
		{name: "input_only_required", b: BehaviorInputOnly | BehaviorRequired},
		{name: "input_only_optional", b: BehaviorInputOnly | BehaviorOptional},
		{name: "input_only_immutable", b: BehaviorInputOnly | BehaviorImmutable},
		{name: "required_unordered_list", b: BehaviorRequired | BehaviorUnorderedList},
		{name: "optional_unordered_list", b: BehaviorOptional | BehaviorUnorderedList},
		{name: "identifier_immutable", b: BehaviorIdentifier | BehaviorImmutable},
		{name: "unknown_bit", b: Behavior(1 << 7), wantErr: true},
		{name: "required_and_optional", b: BehaviorRequired | BehaviorOptional, wantErr: true},
		{name: "output_only_and_input_only", b: BehaviorOutputOnly | BehaviorInputOnly, wantErr: true},
		{name: "output_only_and_required", b: BehaviorOutputOnly | BehaviorRequired, wantErr: true},
		{name: "output_only_and_optional", b: BehaviorOutputOnly | BehaviorOptional, wantErr: true},
		{name: "output_only_and_identifier", b: BehaviorOutputOnly | BehaviorIdentifier, wantErr: true},
		{name: "identifier_and_input_only", b: BehaviorIdentifier | BehaviorInputOnly, wantErr: true},
		{name: "identifier_and_required", b: BehaviorIdentifier | BehaviorRequired, wantErr: true},
		{name: "identifier_and_optional", b: BehaviorIdentifier | BehaviorOptional, wantErr: true},
		{name: "identifier_and_unordered_list", b: BehaviorIdentifier | BehaviorUnorderedList, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.b.Validate()
			if tc.wantErr {
				if !errors.Is(err, ErrInvalidBehavior) {
					t.Errorf("(%v).Validate() err = %v, want ErrInvalidBehavior", tc.b, err)
				}
				return
			}
			if err != nil {
				t.Errorf("(%v).Validate() unexpected err: %v", tc.b, err)
			}
		})
	}
}

func TestBehaviorPredicates(t *testing.T) {
	tests := []struct {
		name           string
		b              Behavior
		writableCreate bool
		writableUpdate bool
		readable       bool
	}{
		{name: "unspecified", b: BehaviorUnspecified, writableCreate: true, writableUpdate: true, readable: true},
		{name: "optional", b: BehaviorOptional, writableCreate: true, writableUpdate: true, readable: true},
		{name: "required", b: BehaviorRequired, writableCreate: true, writableUpdate: true, readable: true},
		{name: "output_only", b: BehaviorOutputOnly, writableCreate: false, writableUpdate: false, readable: true},
		{name: "input_only", b: BehaviorInputOnly, writableCreate: true, writableUpdate: true, readable: false},
		{name: "immutable", b: BehaviorImmutable, writableCreate: true, writableUpdate: false, readable: true},
		{name: "unordered_list", b: BehaviorUnorderedList, writableCreate: true, writableUpdate: true, readable: true},
		{name: "identifier", b: BehaviorIdentifier, writableCreate: false, writableUpdate: false, readable: true},
		{name: "required_immutable", b: BehaviorRequired | BehaviorImmutable, writableCreate: true, writableUpdate: false, readable: true},
		{name: "output_only_immutable", b: BehaviorOutputOnly | BehaviorImmutable, writableCreate: false, writableUpdate: false, readable: true},
		{name: "input_only_required", b: BehaviorInputOnly | BehaviorRequired, writableCreate: true, writableUpdate: true, readable: false},
		{name: "invalid_conflict", b: BehaviorRequired | BehaviorOptional, writableCreate: false, writableUpdate: false, readable: false},
		{name: "invalid_unknown_bit", b: Behavior(1 << 7), writableCreate: false, writableUpdate: false, readable: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.b.IsWritableOnCreate(); got != tc.writableCreate {
				t.Errorf("(%v).IsWritableOnCreate() = %v, want %v", tc.b, got, tc.writableCreate)
			}
			if got := tc.b.IsWritableOnUpdate(); got != tc.writableUpdate {
				t.Errorf("(%v).IsWritableOnUpdate() = %v, want %v", tc.b, got, tc.writableUpdate)
			}
			if got := tc.b.IsReadable(); got != tc.readable {
				t.Errorf("(%v).IsReadable() = %v, want %v", tc.b, got, tc.readable)
			}
		})
	}
}

func TestBehaviorString(t *testing.T) {
	tests := []struct {
		name string
		b    Behavior
		want string
	}{
		{name: "unspecified", b: BehaviorUnspecified, want: "UNSPECIFIED"},
		{name: "optional", b: BehaviorOptional, want: "OPTIONAL"},
		{name: "required_immutable", b: BehaviorRequired | BehaviorImmutable, want: "REQUIRED|IMMUTABLE"},
		{name: "unknown_only", b: Behavior(0x80), want: "BEHAVIOR(0x80)"},
		{name: "known_and_unknown", b: BehaviorOptional | Behavior(0x80), want: "OPTIONAL|BEHAVIOR(0x80)"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.b.String(); got != tc.want {
				t.Errorf("(%d).String() = %q, want %q", tc.b, got, tc.want)
			}
		})
	}
}
