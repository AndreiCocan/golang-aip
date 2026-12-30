package codes_test

import (
	"context"
	"testing"

	"github.com/AndreiCocan/golang-aip/codes"
)

func TestLanguageContext(t *testing.T) {
	var nilCtx context.Context
	frFR := codes.MustParseLanguage("fr-FR")
	enUS := codes.MustParseLanguage("en-US")

	tests := []struct {
		name     string
		buildCtx func(context.Context) context.Context
		wantLang codes.Language
		wantOK   bool
	}{
		{
			name:     "nil context",
			buildCtx: func(context.Context) context.Context { return nilCtx },
			wantLang: codes.Language{},
			wantOK:   false,
		},
		{
			name:     "unset context",
			buildCtx: func(base context.Context) context.Context { return base },
			wantLang: codes.Language{},
			wantOK:   false,
		},
		{
			name:     "with language on nil parent",
			buildCtx: func(context.Context) context.Context { return codes.WithLanguage(nilCtx, frFR) },
			wantLang: frFR,
			wantOK:   true,
		},
		{
			name:     "with zero language explicitly attached",
			buildCtx: func(base context.Context) context.Context { return codes.WithLanguage(base, codes.Language{}) },
			wantLang: codes.Language{},
			wantOK:   true,
		},
		{
			name:     "with parsed language",
			buildCtx: func(base context.Context) context.Context { return codes.WithLanguage(base, enUS) },
			wantLang: enUS,
			wantOK:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := codes.LanguageFromContext(tt.buildCtx(t.Context()))
			if ok != tt.wantOK || got != tt.wantLang {
				t.Fatalf("LanguageFromContext() = (%v, %v), want (%v, %v)", got, ok, tt.wantLang, tt.wantOK)
			}
		})
	}

	t.Run("child shadows parent without mutating parent", func(t *testing.T) {
		parent := codes.WithLanguage(t.Context(), enUS)
		child := codes.WithLanguage(parent, frFR)

		gotParent, ok := codes.LanguageFromContext(parent)
		if !ok || gotParent != enUS {
			t.Fatalf("parent LanguageFromContext() = (%v, %v), want (%v, true)", gotParent, ok, enUS)
		}
		gotChild, ok := codes.LanguageFromContext(child)
		if !ok || gotChild != frFR {
			t.Fatalf("child LanguageFromContext() = (%v, %v), want (%v, true)", gotChild, ok, frFR)
		}
	})
}
