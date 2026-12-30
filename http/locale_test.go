package aiphttp

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/codes"
)

func TestAcceptLanguages(t *testing.T) {
	enUS := codes.MustParseLanguage("en-US")
	fr := codes.MustParseLanguage("fr")
	langCmp := cmp.Comparer(func(a, b codes.Language) bool { return a == b })

	t.Run("nil request and invalid options", func(t *testing.T) {
		if _, err := AcceptLanguages(nil); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("AcceptLanguages(nil) = %v, want %v", err, ErrInvalidOption)
		}
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		for _, opts := range [][]LocaleOptions{
			{{MaxLength: -1}},
			{{MaxItems: -1}},
			{{ErrorDomain: "bad domain"}},
			{{}, {}},
		} {
			if _, err := AcceptLanguages(req, opts...); !errors.Is(err, ErrInvalidOption) {
				t.Errorf("AcceptLanguages(%+v) = %v, want %v", opts, err, ErrInvalidOption)
			}
		}
	})

	t.Run("absent and nil headers return nil", func(t *testing.T) {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		if prefs, err := AcceptLanguages(req, LocaleOptions{}); err != nil || prefs != nil {
			t.Fatalf("AcceptLanguages(absent) = (%v, %v), want (nil, nil)", prefs, err)
		}
		req.Header = nil
		if prefs, err := AcceptLanguages(req); err != nil || prefs != nil {
			t.Fatalf("AcceptLanguages(nil Header) = (%v, %v), want (nil, nil)", prefs, err)
		}
	})

	t.Run("single and multi-value headers with options", func(t *testing.T) {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		req.Header.Add(HeaderAcceptLanguage, "fr;q=0.5")
		req.Header.Add(HeaderAcceptLanguage, "en-US;q=0.9")

		got, err := AcceptLanguages(req)
		if err != nil {
			t.Fatalf("AcceptLanguages(multi) error = %v", err)
		}
		want := []codes.LanguagePreference{
			{Language: enUS, Quality: 0.9},
			{Language: fr, Quality: 0.5},
		}
		if diff := cmp.Diff(want, got, langCmp); diff != "" {
			t.Errorf("AcceptLanguages(multi) mismatch (-want +got):\n%s", diff)
		}

		reqIgnore := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		reqIgnore.Header.Set(HeaderAcceptLanguage, "bad_tag, en-US;q=0.7")
		got, err = AcceptLanguages(reqIgnore, LocaleOptions{IgnoreInvalid: true})
		if err != nil {
			t.Fatalf("AcceptLanguages(ignore) error = %v", err)
		}
		if diff := cmp.Diff([]codes.LanguagePreference{{Language: enUS, Quality: 0.7}}, got, langCmp); diff != "" {
			t.Errorf("AcceptLanguages(ignore) mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("validation errors carry field, domain, and codes sentinels", func(t *testing.T) {
		reqMulti := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		reqMulti.Header.Add(HeaderAcceptLanguage, "en-US")
		reqMulti.Header.Add(HeaderAcceptLanguage, "fr-FR")

		_, err := AcceptLanguages(reqMulti, LocaleOptions{MaxLength: 8, ErrorDomain: "api.example.com"})
		if !errors.Is(err, codes.ErrAcceptLanguageTooLong) {
			t.Fatalf("multi too long error = %v, want %v", err, codes.ErrAcceptLanguageTooLong)
		}
		info, _ := aipstatus.DetailAs[aipstatus.ErrorInfo](err)
		if info.Reason != codes.ReasonAcceptLanguageTooLong || info.Domain != "api.example.com" || info.Metadata["max_length"] != "8" {
			t.Errorf("ErrorInfo = %+v", info)
		}
		br, ok := aipstatus.DetailAs[aipstatus.BadRequest](err)
		if !ok || len(br.FieldViolations) != 1 || br.FieldViolations[0].Field != HeaderAcceptLanguage {
			t.Errorf("BadRequest = %+v", br)
		}

		reqSingle := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		reqSingle.Header.Set(HeaderAcceptLanguage, strings.Repeat("en,", 10))
		if _, err := AcceptLanguages(reqSingle, LocaleOptions{MaxLength: 10}); !errors.Is(err, codes.ErrAcceptLanguageTooLong) {
			t.Fatalf("single too long error = %v, want %v", err, codes.ErrAcceptLanguageTooLong)
		}

		reqItems := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		reqItems.Header.Set(HeaderAcceptLanguage, "en, fr, de")
		if _, err := AcceptLanguages(reqItems, LocaleOptions{MaxItems: 2}); !errors.Is(err, codes.ErrTooManyLanguages) {
			t.Fatalf("too many items error = %v, want %v", err, codes.ErrTooManyLanguages)
		}

		reqInvalid := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		reqInvalid.Header.Set(HeaderAcceptLanguage, "en_US")
		if _, err := AcceptLanguages(reqInvalid); !errors.Is(err, codes.ErrInvalidAcceptLanguage) {
			t.Fatalf("invalid entry error = %v, want %v", err, codes.ErrInvalidAcceptLanguage)
		}

		reqUTF8 := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		reqUTF8.Header.Set(HeaderAcceptLanguage, string([]byte{0xff}))
		if _, err := AcceptLanguages(reqUTF8); !errors.Is(err, codes.ErrInvalidUTF8) {
			t.Fatalf("invalid UTF-8 error = %v, want %v", err, codes.ErrInvalidUTF8)
		}
	})
}

func TestRequestLocale(t *testing.T) {
	enUS := codes.MustParseLanguage("en-US")
	frFR := codes.MustParseLanguage("fr-FR")

	tests := []struct {
		name      string
		header    string
		supported []codes.Language
		fallback  codes.Language
		want      codes.Language
		wantMatch bool
	}{
		{"absent falls back", "", []codes.Language{enUS, frFR}, enUS, enUS, false},
		{"negotiates highest quality match", "en-US;q=0.5, fr;q=0.9", []codes.Language{enUS, frFR}, enUS, frFR, true},
		{"honors q=0 exclusion", "fr;q=0, *;q=0.5", []codes.Language{frFR, enUS}, frFR, enUS, true},
		{"empty supported falls back", "fr-FR", nil, enUS, enUS, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
			if tt.header != "" {
				req.Header.Set(HeaderAcceptLanguage, tt.header)
			}
			got, matched, err := RequestLocale(req, tt.supported, tt.fallback)
			if err != nil {
				t.Fatalf("RequestLocale() error = %v", err)
			}
			if got != tt.want || matched != tt.wantMatch {
				t.Errorf("RequestLocale() = (%v, %v), want (%v, %v)", got, matched, tt.want, tt.wantMatch)
			}
		})
	}

	reqBad := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	reqBad.Header.Set(HeaderAcceptLanguage, "en_US")
	if _, _, err := RequestLocale(reqBad, []codes.Language{enUS}, enUS); !errors.Is(err, codes.ErrInvalidAcceptLanguage) {
		t.Fatalf("RequestLocale(invalid) = %v, want %v", err, codes.ErrInvalidAcceptLanguage)
	}
	if _, _, err := RequestLocale(reqBad, []codes.Language{enUS}, enUS, LocaleOptions{}, LocaleOptions{}); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("RequestLocale(multiple opts) = %v, want %v", err, ErrInvalidOption)
	}
}

func BenchmarkAcceptLanguages(b *testing.B) {
	req := httptest.NewRequestWithContext(b.Context(), http.MethodGet, "/v1/books", nil)
	req.Header.Set(HeaderAcceptLanguage, "fr-CA, fr;q=0.9, en-US;q=0.8, en;q=0.7")

	b.ReportAllocs()
	for b.Loop() {
		if _, err := AcceptLanguages(req); err != nil {
			b.Fatal(err)
		}
	}
}
