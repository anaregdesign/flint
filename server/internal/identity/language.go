package identity

import "context"

type languageKey struct{}

func WithLanguage(ctx context.Context, language string) context.Context {
	return context.WithValue(ctx, languageKey{}, language)
}

func Language(ctx context.Context) string {
	if ctx.Value(languageKey{}) == "ja" {
		return "ja"
	}
	return "en"
}
