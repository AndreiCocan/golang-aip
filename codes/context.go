package codes

import "context"

type languageContextKey struct{}

// WithLanguage returns a derived context carrying lang.
// If ctx is nil, [context.Background] is used as the parent.
func WithLanguage(ctx context.Context, lang Language) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, languageContextKey{}, lang)
}

// LanguageFromContext returns the [Language] stored in ctx and true, or the zero
// [Language] and false when ctx is nil or carries no language.
func LanguageFromContext(ctx context.Context) (Language, bool) {
	if ctx == nil {
		return Language{}, false
	}
	lang, ok := ctx.Value(languageContextKey{}).(Language)
	if !ok {
		return Language{}, false
	}
	return lang, true
}
