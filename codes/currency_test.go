package codes_test

import (
	"errors"
	"testing"

	"github.com/AndreiCocan/golang-aip/codes"
)

func TestParseCurrency(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		opts       []codes.CurrencyOptions
		want       string
		wantErr    error
		wantReason string
		wantOptErr bool
	}{
		{name: "USD", input: "USD", want: "USD"},
		{name: "usd lowercase", input: "usd", want: "USD"},
		{name: "CHF", input: "CHF", want: "CHF"},
		{name: "EUR", input: "EUR", want: "EUR"},
		{name: "JPY", input: "JPY", want: "JPY"},
		{name: "XXX non-zero", input: "XXX", want: "XXX"},
		{name: "XTS test currency", input: "XTS", want: "XTS"},
		{name: "STN", input: "STN", want: "STN"},
		{name: "supplemental MRU", input: "MRU", want: "MRU"},
		{name: "supplemental SLE", input: "SLE", want: "SLE"},
		{name: "supplemental UYW", input: "UYW", want: "UYW"},
		{name: "supplemental VED", input: "VED", want: "VED"},
		{name: "supplemental VES", input: "VES", want: "VES"},
		{name: "supplemental XAD", input: "XAD", want: "XAD"},
		{name: "supplemental XCG", input: "XCG", want: "XCG"},
		{name: "supplemental ZWG", input: "ZWG", want: "ZWG"},
		{name: "supplemental lowercase zwg", input: "zwg", want: "ZWG"},
		{name: "reject lowercase when case-sensitive", input: "usd", opts: []codes.CurrencyOptions{{CaseSensitive: true}}, wantErr: codes.ErrInvalidCurrency, wantReason: codes.ReasonInvalidCurrency},
		{name: "reject unknown ZZZ", input: "ZZZ", wantErr: codes.ErrInvalidCurrency, wantReason: codes.ReasonInvalidCurrency},
		{name: "reject 2 letters", input: "US", wantErr: codes.ErrInvalidCurrency, wantReason: codes.ReasonInvalidCurrency},
		{name: "reject 4 letters", input: "USDD", wantErr: codes.ErrInvalidCurrency, wantReason: codes.ReasonInvalidCurrency},
		{name: "reject digits", input: "840", wantErr: codes.ErrInvalidCurrency, wantReason: codes.ReasonInvalidCurrency},
		{name: "reject empty", input: "", wantErr: codes.ErrInvalidCurrency, wantReason: codes.ReasonInvalidCurrency},
		{name: "reject whitespace", input: " USD", wantErr: codes.ErrInvalidCurrency, wantReason: codes.ReasonInvalidCurrency},
		{name: "reject invalid UTF-8", input: "\xff\xfe\xfd", wantErr: codes.ErrInvalidUTF8, wantReason: codes.ReasonInvalidUTF8},
		{name: "zero option struct", input: "USD", opts: []codes.CurrencyOptions{{}}, want: "USD"},
		{name: "allowlist match", input: "eur", opts: []codes.CurrencyOptions{{Allowed: []string{"USD", "EUR"}}}, want: "EUR"},
		{name: "multiple option structs append allowlist", input: "EUR", opts: []codes.CurrencyOptions{{Allowed: []string{"USD"}}, {Allowed: []string{"EUR"}}}, want: "EUR"},
		{name: "allowlist miss", input: "GBP", opts: []codes.CurrencyOptions{{Allowed: []string{"USD", "EUR"}}}, wantErr: codes.ErrNotAllowed, wantReason: codes.ReasonNotAllowed},
		{name: "allowlist invalid entry", input: "USD", opts: []codes.CurrencyOptions{{Allowed: []string{"USD", "ZZZ"}}}, wantOptErr: true},
		{name: "allowlist respects CaseSensitive", input: "USD", opts: []codes.CurrencyOptions{{CaseSensitive: true, Allowed: []string{"usd"}}}, wantOptErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := codes.ParseCurrency(tc.input, tc.opts...)
			if tc.wantOptErr {
				assertInvalidOption(t, err)
				return
			}
			if tc.wantErr != nil {
				assertStatusError(t, err, tc.wantReason, tc.wantErr, "", "")
				return
			}
			if err != nil {
				t.Fatalf("ParseCurrency(%q) unexpected error: %v", tc.input, err)
			}
			if got.String() != tc.want {
				t.Errorf("String() = %q, want %q", got.String(), tc.want)
			}
			if got.IsZero() {
				t.Error("IsZero() = true, want false")
			}
		})
	}
}

func TestCurrencyZeroAndTextMarshaling(t *testing.T) {
	var zero codes.Currency
	if !zero.IsZero() || zero.String() != "" {
		t.Fatalf("unexpected zero Currency: %+v", zero)
	}
	b, err := zero.MarshalText()
	if err != nil || len(b) != 0 {
		t.Fatalf("zero.MarshalText() = (%q, %v), want empty nil", b, err)
	}

	xxx := codes.MustParseCurrency("XXX")
	if xxx.IsZero() || xxx.String() != "XXX" {
		t.Fatalf("XXX currency: IsZero=%v String=%q", xxx.IsZero(), xxx.String())
	}

	b, err = xxx.MarshalText()
	if err != nil || string(b) != "XXX" {
		t.Fatalf("MarshalText() = (%q, %v), want XXX", b, err)
	}
	var decoded codes.Currency
	if err := decoded.UnmarshalText(b); err != nil || decoded != xxx {
		t.Fatalf("UnmarshalText(%q) = (%v, %v), want %v", b, decoded, err, xxx)
	}
	if err := decoded.UnmarshalText(nil); err != nil || !decoded.IsZero() {
		t.Fatalf("UnmarshalText(nil) = (%v, %v), want zero", decoded, err)
	}
	if err := decoded.UnmarshalText([]byte("ZZZ")); !errors.Is(err, codes.ErrInvalidCurrency) {
		t.Errorf("UnmarshalText(ZZZ) = %v, want ErrInvalidCurrency", err)
	}

	var nilCur *codes.Currency
	if err := nilCur.UnmarshalText([]byte("USD")); !errors.Is(err, codes.ErrInvalidCurrency) {
		t.Errorf("nil.UnmarshalText() = %v, want ErrInvalidCurrency", err)
	}

	defer func() {
		if recover() == nil {
			t.Fatal("MustParseCurrency(invalid) did not panic")
		}
	}()
	codes.MustParseCurrency("ZZZ")
}

func BenchmarkParseCurrency(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		c, err := codes.ParseCurrency("USD")
		if err != nil || c.String() != "USD" {
			b.Fatal(err)
		}
	}
}
