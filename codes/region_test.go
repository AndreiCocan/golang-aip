package codes_test

import (
	"errors"
	"testing"

	"github.com/AndreiCocan/golang-aip/codes"
)

func TestParseRegion(t *testing.T) {
	tests := []struct {
		name        string
		input       string
		opts        []codes.RegionOptions
		want        string
		wantCountry bool
		wantGroup   bool
		wantPriv    bool
		wantErr     error
		wantReason  string
		wantOptErr  bool
	}{
		{name: "US uppercase", input: "US", want: "US", wantCountry: true},
		{name: "us lowercase default case-insensitive", input: "us", want: "US", wantCountry: true},
		{name: "CH", input: "CH", want: "CH", wantCountry: true},
		{name: "CLDR-46 CQ Sark", input: "CQ", want: "CQ", wantCountry: true},
		{name: "Kosovo XK accepted by default", input: "XK", want: "XK", wantCountry: true, wantPriv: true},
		{name: "UN M49 group 001", input: "001", want: "001", wantGroup: true},
		{name: "UN M49 group 150", input: "150", want: "150", wantGroup: true},
		{name: "UN M49 group 419", input: "419", want: "419", wantGroup: true},
		{name: "EU group", input: "EU", want: "EU", wantGroup: true},
		{name: "QO Outlying Oceania group", input: "QO", want: "QO", wantGroup: true, wantPriv: true},
		{name: "deprecated UK canonicalized to GB", input: "UK", want: "GB", wantCountry: true},
		{name: "deprecated BU canonicalized to MM", input: "BU", want: "MM", wantCountry: true},
		{name: "numeric 840 canonicalized to US", input: "840", want: "US", wantCountry: true},
		{name: "deprecated UK preserved", input: "UK", opts: []codes.RegionOptions{{DisableCanonicalizeDeprecated: true}}, want: "UK", wantCountry: true},
		{name: "deprecated BU preserved", input: "BU", opts: []codes.RegionOptions{{DisableCanonicalizeDeprecated: true}}, want: "BU", wantCountry: true},
		{name: "numeric 840 preserved", input: "840", opts: []codes.RegionOptions{{DisableCanonicalizeDeprecated: true}}, want: "840", wantCountry: true},
		{name: "private use AA allowed with option", input: "AA", opts: []codes.RegionOptions{{AllowPrivateUse: true}}, want: "AA", wantPriv: true},
		{name: "private use QM allowed with option", input: "QM", opts: []codes.RegionOptions{{AllowPrivateUse: true}}, want: "QM", wantPriv: true},
		{name: "private use XA allowed with option", input: "XA", opts: []codes.RegionOptions{{AllowPrivateUse: true}}, want: "XA", wantPriv: true},
		{name: "ZZ allowed with option", input: "ZZ", opts: []codes.RegionOptions{{AllowPrivateUse: true}}, want: "ZZ", wantPriv: true},
		{name: "countries only accepts US", input: "US", opts: []codes.RegionOptions{{CountriesOnly: true}}, want: "US", wantCountry: true},
		{name: "countries only accepts CQ", input: "CQ", opts: []codes.RegionOptions{{CountriesOnly: true}}, want: "CQ", wantCountry: true},
		{name: "countries only accepts XK", input: "XK", opts: []codes.RegionOptions{{CountriesOnly: true}}, want: "XK", wantCountry: true, wantPriv: true},
		{name: "countries only rejects 001", input: "001", opts: []codes.RegionOptions{{CountriesOnly: true}}, wantErr: codes.ErrInvalidRegion, wantReason: codes.ReasonInvalidRegion},
		{name: "countries only rejects EU", input: "EU", opts: []codes.RegionOptions{{CountriesOnly: true}}, wantErr: codes.ErrInvalidRegion, wantReason: codes.ReasonInvalidRegion},
		{name: "reject alpha-3 USA", input: "USA", wantErr: codes.ErrInvalidRegion, wantReason: codes.ReasonInvalidRegion},
		{name: "reject alpha-3 GBR", input: "GBR", wantErr: codes.ErrInvalidRegion, wantReason: codes.ReasonInvalidRegion},
		{name: "reject private use AA by default", input: "AA", wantErr: codes.ErrInvalidRegion, wantReason: codes.ReasonInvalidRegion},
		{name: "reject private use QM by default", input: "QM", wantErr: codes.ErrInvalidRegion, wantReason: codes.ReasonInvalidRegion},
		{name: "reject private use QZ by default", input: "QZ", wantErr: codes.ErrInvalidRegion, wantReason: codes.ReasonInvalidRegion},
		{name: "reject private use XA by default", input: "XA", wantErr: codes.ErrInvalidRegion, wantReason: codes.ReasonInvalidRegion},
		{name: "reject private use XZ by default", input: "XZ", wantErr: codes.ErrInvalidRegion, wantReason: codes.ReasonInvalidRegion},
		{name: "reject ZZ by default", input: "ZZ", wantErr: codes.ErrInvalidRegion, wantReason: codes.ReasonInvalidRegion},
		{name: "reject 999 by default", input: "999", wantErr: codes.ErrInvalidRegion, wantReason: codes.ReasonInvalidRegion},
		{name: "reject lowercase when case-sensitive", input: "us", opts: []codes.RegionOptions{{CaseSensitive: true}}, wantErr: codes.ErrInvalidRegion, wantReason: codes.ReasonInvalidRegion},
		{name: "reject empty", input: "", wantErr: codes.ErrInvalidRegion, wantReason: codes.ReasonInvalidRegion},
		{name: "reject whitespace", input: " US", wantErr: codes.ErrInvalidRegion, wantReason: codes.ReasonInvalidRegion},
		{name: "reject unknown 000", input: "000", wantErr: codes.ErrInvalidRegion, wantReason: codes.ReasonInvalidRegion},
		{name: "reject invalid UTF-8", input: "\xff\xfe", wantErr: codes.ErrInvalidUTF8, wantReason: codes.ReasonInvalidUTF8},
		{name: "zero option struct", input: "US", opts: []codes.RegionOptions{{}}, want: "US", wantCountry: true},
		{
			name:        "allowlist match after canonicalization",
			input:       "uk",
			opts:        []codes.RegionOptions{{Allowed: []string{"US", "GB"}}},
			want:        "GB",
			wantCountry: true,
		},
		{
			name:        "multiple option structs append allowlists",
			input:       "GB",
			opts:        []codes.RegionOptions{{Allowed: []string{"US"}}, {Allowed: []string{"GB"}}},
			want:        "GB",
			wantCountry: true,
		},
		{
			name:       "allowlist miss",
			input:      "FR",
			opts:       []codes.RegionOptions{{Allowed: []string{"US", "GB"}}},
			wantErr:    codes.ErrNotAllowed,
			wantReason: codes.ReasonNotAllowed,
		},
		{
			name:     "allowlist respects AllowPrivateUse",
			input:    "XA",
			opts:     []codes.RegionOptions{{AllowPrivateUse: true, Allowed: []string{"XA", "US"}}},
			want:     "XA",
			wantPriv: true,
		},
		{
			name:        "allowlist respects DisableCanonicalizeDeprecated",
			input:       "UK",
			opts:        []codes.RegionOptions{{DisableCanonicalizeDeprecated: true, Allowed: []string{"UK"}}},
			want:        "UK",
			wantCountry: true,
		},
		{
			name:       "allowlist invalid entry fails with ErrInvalidOption",
			input:      "US",
			opts:       []codes.RegionOptions{{Allowed: []string{"US", "USA"}}},
			wantOptErr: true,
		},
		{
			name:       "allowlist private-use entry without AllowPrivateUse fails",
			input:      "US",
			opts:       []codes.RegionOptions{{Allowed: []string{"US", "XA"}}},
			wantOptErr: true,
		},
		{
			name:       "conflicting CountriesOnly and AllowPrivateUse in single struct fails",
			input:      "US",
			opts:       []codes.RegionOptions{{CountriesOnly: true, AllowPrivateUse: true}},
			wantOptErr: true,
		},
		{
			name:       "conflicting CountriesOnly and AllowPrivateUse across structs fails",
			input:      "AA",
			opts:       []codes.RegionOptions{{AllowPrivateUse: true}, {CountriesOnly: true}},
			wantOptErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := codes.ParseRegion(tc.input, tc.opts...)
			if tc.wantOptErr {
				assertInvalidOption(t, err)
				return
			}
			if tc.wantErr != nil {
				assertStatusError(t, err, tc.wantReason, tc.wantErr, "", "")
				return
			}
			if err != nil {
				t.Fatalf("ParseRegion(%q) unexpected error: %v", tc.input, err)
			}
			if got.String() != tc.want {
				t.Errorf("String() = %q, want %q", got.String(), tc.want)
			}
			if got.IsZero() {
				t.Error("IsZero() = true, want false")
			}
			if got.IsCountry() != tc.wantCountry {
				t.Errorf("IsCountry() = %v, want %v", got.IsCountry(), tc.wantCountry)
			}
			if got.IsGroup() != tc.wantGroup {
				t.Errorf("IsGroup() = %v, want %v", got.IsGroup(), tc.wantGroup)
			}
			if got.IsPrivateUse() != tc.wantPriv {
				t.Errorf("IsPrivateUse() = %v, want %v", got.IsPrivateUse(), tc.wantPriv)
			}
		})
	}
}

func TestRegionZeroAndTextMarshaling(t *testing.T) {
	var zero codes.Region
	if !zero.IsZero() || zero.String() != "" || zero.IsCountry() || zero.IsGroup() || zero.IsPrivateUse() {
		t.Fatalf("unexpected zero Region state: %+v", zero)
	}
	b, err := zero.MarshalText()
	if err != nil || len(b) != 0 {
		t.Fatalf("zero.MarshalText() = (%q, %v), want empty nil", b, err)
	}

	r := codes.MustParseRegion("US")
	b, err = r.MarshalText()
	if err != nil || string(b) != "US" {
		t.Fatalf("MarshalText() = (%q, %v), want US", b, err)
	}

	var decoded codes.Region
	if err := decoded.UnmarshalText(b); err != nil || decoded != r {
		t.Fatalf("UnmarshalText(%q) = (%v, %v), want %v", b, decoded, err, r)
	}
	if err := decoded.UnmarshalText(nil); err != nil || !decoded.IsZero() {
		t.Fatalf("UnmarshalText(nil) = (%v, %v), want zero", decoded, err)
	}
	if err := decoded.UnmarshalText([]byte("USA")); !errors.Is(err, codes.ErrInvalidRegion) {
		t.Errorf("UnmarshalText(USA) = %v, want ErrInvalidRegion", err)
	}

	var nilRegion *codes.Region
	if err := nilRegion.UnmarshalText([]byte("US")); !errors.Is(err, codes.ErrInvalidRegion) {
		t.Errorf("nil.UnmarshalText() = %v, want ErrInvalidRegion", err)
	}

	defer func() {
		if recover() == nil {
			t.Fatal("MustParseRegion(invalid) did not panic")
		}
	}()
	codes.MustParseRegion("USA")
}

func BenchmarkParseRegion(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		r, err := codes.ParseRegion("US")
		if err != nil || r.String() != "US" {
			b.Fatal(err)
		}
	}
}
