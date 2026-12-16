package identity

import "context"

type languageKey struct{}

func WithLanguage(ctx context.Context, language string) context.Context {
	return context.WithValue(ctx, languageKey{}, language)
}

// SupportedLanguage lists the shared UI and mail languages. An optional
// profile locale is not limited to this set.
func SupportedLanguage(language string) bool {
	switch language {
	case "en", "ja", "es", "fr":
		return true
	}
	return false
}

func Language(ctx context.Context) string {
	if language, _ := ctx.Value(languageKey{}).(string); SupportedLanguage(language) {
		return language
	}
	return "en"
}
