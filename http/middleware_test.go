package aiphttp

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/codes"
	"github.com/AndreiCocan/golang-aip/fields"
)

func TestNewMiddlewareValidation(t *testing.T) {
	tests := []struct {
		name string
		cfgs []MiddlewareConfig
	}{
		{"invalid domain", []MiddlewareConfig{{Errors: ErrorOptions{ErrorDomain: "bad domain"}}}},
		{"invalid default error domain", []MiddlewareConfig{{Errors: ErrorOptions{DefaultErrorDomain: "bad domain"}}}},
		{"invalid field mask domain", []MiddlewareConfig{{FieldMask: FieldMaskOptions{ErrorDomain: "bad domain"}}}},
		{"invalid max mask length", []MiddlewareConfig{{FieldMask: FieldMaskOptions{MaxLength: -1}}}},
		{"invalid mask precedence", []MiddlewareConfig{{FieldMask: FieldMaskOptions{Precedence: FieldMaskPrecedence(99)}}}},
		{"invalid mask sub-config validated even when disabled", []MiddlewareConfig{{DisableFieldMask: true, FieldMask: FieldMaskOptions{MaxLength: -1}}}},
		{"invalid locale max length", []MiddlewareConfig{{Locale: LocaleOptions{MaxLength: -1}}}},
		{"invalid locale sub-config validated even when disabled", []MiddlewareConfig{{DisableLocale: true, Locale: LocaleOptions{MaxItems: -1}}}},
		{"zero supported language", []MiddlewareConfig{{SupportedLanguages: []codes.Language{{}}}}},
		{"multiple configs rejected", []MiddlewareConfig{{}, {}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := NewMiddleware(tt.cfgs...); !errors.Is(err, ErrInvalidOption) {
				t.Fatalf("NewMiddleware() error = %v, want %v", err, ErrInvalidOption)
			}
		})
	}
}

func TestMiddlewareAndHandlerFlow(t *testing.T) {
	enUS := codes.MustParseLanguage("en-US")
	frFR := codes.MustParseLanguage("fr-FR")

	supported := []codes.Language{enUS, frFR}
	mw := MustNewMiddleware(MiddlewareConfig{
		Errors:             ErrorOptions{ErrorDomain: "library.googleapis.com"},
		SupportedLanguages: supported,
		DefaultLocale:      enUS,
	})
	supported[1] = enUS

	t.Run("extracts field mask and negotiated locale into core contexts", func(t *testing.T) {
		var gotMask fields.Mask
		var hasMask bool
		var gotLocale codes.Language
		var hasLocale bool

		h := mw(MustNewHandler(func(w http.ResponseWriter, r *http.Request) error {
			gotMask, hasMask = fields.MaskFromContext(r.Context())
			gotLocale, hasLocale = codes.LanguageFromContext(r.Context())
			w.WriteHeader(http.StatusOK)
			return nil
		}))

		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/books?$fields=title,author", nil)
		req.Header.Set(HeaderAcceptLanguage, "fr;q=0.9, en;q=0.5")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if !hasMask || !gotMask.Equal(fields.MustParse("title,author")) {
			t.Errorf("mask = (%v, %v)", gotMask, hasMask)
		}
		if !hasLocale || gotLocale != frFR {
			t.Errorf("locale = (%v, %v), want (%v, true)", gotLocale, hasLocale, frFR)
		}
	})

	t.Run("omitted field mask leaves context unset and uses default locale", func(t *testing.T) {
		var hasMask bool
		var gotLocale codes.Language
		var hasLocale bool

		h := mw(MustNewHandler(func(w http.ResponseWriter, r *http.Request) error {
			_, hasMask = fields.MaskFromContext(r.Context())
			gotLocale, hasLocale = codes.LanguageFromContext(r.Context())
			w.WriteHeader(http.StatusOK)
			return nil
		}))

		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/books", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if hasMask {
			t.Errorf("expected no mask in context when omitted")
		}
		if !hasLocale || gotLocale != enUS {
			t.Errorf("locale = (%v, %v), want (%v, true)", gotLocale, hasLocale, enUS)
		}
	})

	t.Run("malformed field mask short-circuits and inherits Errors.ErrorDomain", func(t *testing.T) {
		called := false
		h := mw(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			called = true
		}))

		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/books?$fields=title..bad", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if called {
			t.Fatalf("next handler should not be called on field mask error")
		}
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
		decoded, err := ReadError(rec.Body)
		if err != nil {
			t.Fatalf("ReadError() error = %v", err)
		}
		if decoded.Code() != aipstatus.CodeInvalidArgument || decoded.ErrorInfo().Domain != "library.googleapis.com" {
			t.Errorf("decoded = %v", decoded)
		}
	})

	t.Run("sub-config ErrorDomain overrides Errors.ErrorDomain", func(t *testing.T) {
		overrideMW := MustNewMiddleware(MiddlewareConfig{
			Errors:    ErrorOptions{ErrorDomain: "library.googleapis.com"},
			FieldMask: FieldMaskOptions{ErrorDomain: "masks.example.com"},
			Locale:    LocaleOptions{ErrorDomain: "locales.example.com"},
		})
		h := overrideMW(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))

		recMask := httptest.NewRecorder()
		h.ServeHTTP(recMask, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/books?$fields=title..bad", nil))
		decodedMask, err := ReadError(recMask.Body)
		if err != nil || decodedMask.ErrorInfo().Domain != "masks.example.com" {
			t.Errorf("mask domain = (%v, %v), want masks.example.com", decodedMask, err)
		}

		reqLocale := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/books", nil)
		reqLocale.Header.Set(HeaderAcceptLanguage, "en_US")
		recLocale := httptest.NewRecorder()
		h.ServeHTTP(recLocale, reqLocale)
		decodedLocale, err := ReadError(recLocale.Body)
		if err != nil || decodedLocale.ErrorInfo().Domain != "locales.example.com" {
			t.Errorf("locale domain = (%v, %v), want locales.example.com", decodedLocale, err)
		}
	})

	t.Run("DefaultErrorDomain rewrites default extraction error domain", func(t *testing.T) {
		defaultMW := MustNewMiddleware(MiddlewareConfig{
			Errors: ErrorOptions{DefaultErrorDomain: "library.example.com"},
		})
		h := defaultMW(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))

		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/books?$fields=title..bad", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		decoded, err := ReadError(rec.Body)
		if err != nil {
			t.Fatalf("ReadError() error = %v", err)
		}
		if decoded.ErrorInfo().Domain != "library.example.com" {
			t.Errorf("Domain = %q, want library.example.com", decoded.ErrorInfo().Domain)
		}
	})

	t.Run("malformed Accept-Language short-circuits with structured JSON error", func(t *testing.T) {
		called := false
		h := mw(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			called = true
		}))

		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/books", nil)
		req.Header.Set(HeaderAcceptLanguage, "en_US")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if called {
			t.Fatalf("next handler should not be called on locale error")
		}
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
		decoded, err := ReadError(rec.Body)
		if err != nil || decoded.ErrorInfo().Domain != "library.googleapis.com" {
			t.Errorf("decoded = (%v, %v), want domain library.googleapis.com", decoded, err)
		}
	})

	t.Run("disabled field mask and locale skip invalid headers", func(t *testing.T) {
		skipMW := MustNewMiddleware(MiddlewareConfig{DisableFieldMask: true, DisableLocale: true})
		called := false
		var hasLocale bool
		h := skipMW(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			called = true
			_, hasLocale = codes.LanguageFromContext(r.Context())
			w.WriteHeader(http.StatusNoContent)
		}))

		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/books?$fields=..bad..", nil)
		req.Header.Set(HeaderAcceptLanguage, "bad_tag")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if !called || rec.Code != http.StatusNoContent {
			t.Fatalf("called=%v code=%d", called, rec.Code)
		}
		if hasLocale {
			t.Errorf("expected no locale in context when DisableLocale is true")
		}
	})

	t.Run("defaults locale to en-US when Accept-Language and DefaultLocale are omitted", func(t *testing.T) {
		defaultMW := MustNewMiddleware()
		var gotLocale codes.Language
		var hasLocale bool
		h := defaultMW(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotLocale, hasLocale = codes.LanguageFromContext(r.Context())
			w.WriteHeader(http.StatusOK)
		}))

		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/books", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if !hasLocale || gotLocale != enUS {
			t.Errorf("locale = (%v, %v), want (%v, true)", gotLocale, hasLocale, enUS)
		}
	})

	t.Run("without supported languages picks top concrete non-excluded preference", func(t *testing.T) {
		openMW := MustNewMiddleware()
		var gotLocale codes.Language
		h := openMW(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotLocale, _ = codes.LanguageFromContext(r.Context())
			w.WriteHeader(http.StatusOK)
		}))

		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		req.Header.Set(HeaderAcceptLanguage, "fr-FR;q=0, en-US;q=0.7, *;q=0.5")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if gotLocale != enUS {
			t.Errorf("locale = %v, want %v", gotLocale, enUS)
		}

		reqExcl := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		reqExcl.Header.Set(HeaderAcceptLanguage, "fr-FR;q=0.8, fr-FR;q=0")
		recExcl := httptest.NewRecorder()
		h.ServeHTTP(recExcl, reqExcl)

		if gotLocale != enUS {
			t.Errorf("excluded locale = %v, want fallback %v", gotLocale, enUS)
		}
	})

	t.Run("NewHandler validates options and writes handler errors", func(t *testing.T) {
		if _, err := NewHandler(nil); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("NewHandler(nil) = %v, want %v", err, ErrInvalidOption)
		}
		if _, err := NewHandler(func(http.ResponseWriter, *http.Request) error { return nil }, ErrorOptions{ErrorDomain: "bad domain"}); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("NewHandler(bad domain) = %v, want %v", err, ErrInvalidOption)
		}
		if _, err := NewHandler(func(http.ResponseWriter, *http.Request) error { return nil }, ErrorOptions{DefaultErrorDomain: "bad domain"}); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("NewHandler(bad default domain) = %v, want %v", err, ErrInvalidOption)
		}
		if _, err := NewHandler(func(http.ResponseWriter, *http.Request) error { return nil }, ErrorOptions{}, ErrorOptions{}); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("NewHandler(multiple opts) = %v, want %v", err, ErrInvalidOption)
		}

		h := MustNewHandler(func(http.ResponseWriter, *http.Request) error {
			return aipstatus.MustNew(
				aipstatus.CodeNotFound,
				"Book not found.",
				aipstatus.ErrorInfo{Reason: "BOOK_NOT_FOUND", Domain: "library.googleapis.com"},
			)
		})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/books/1", nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", rec.Code)
		}
	})
}

func BenchmarkMiddleware(b *testing.B) {
	enUS := codes.MustParseLanguage("en-US")
	frFR := codes.MustParseLanguage("fr-FR")

	mw := MustNewMiddleware(MiddlewareConfig{
		SupportedLanguages: []codes.Language{enUS, frFR},
		DefaultLocale:      enUS,
	})
	handler := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fields.MaskFromContext(r.Context())
		_, _ = codes.LanguageFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequestWithContext(b.Context(), http.MethodGet, "/v1/books?$fields=name,title,author.name", nil)
	req.Header.Set(HeaderAcceptLanguage, "fr;q=0.9, en-US;q=0.5")

	b.ReportAllocs()
	for b.Loop() {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
	}
}
