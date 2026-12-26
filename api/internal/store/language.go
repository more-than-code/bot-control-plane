package store

import (
	"context"
	"slices"

	"github.com/google/uuid"
)

// The language of the emails to a person (api-v1 v1.106, migration 0066, spec
// docs/spec-email-language.md). The names are the console's.
const (
	LanguageEnglish     = "en"
	LanguageSimplified  = "zh-CN"
	LanguageTraditional = "zh-TW"
)

// Languages are the ones an email can be written in.
var Languages = []string{LanguageEnglish, LanguageSimplified, LanguageTraditional}

// EmailLanguage is language if an email can be written in it, else English.
func EmailLanguage(language string) string {
	if slices.Contains(Languages, language) {
		return language
	}
	return LanguageEnglish
}

// LanguageStore is implemented by both stores.
type LanguageStore interface {
	// UserLanguage is the user's saved language, "" when none is.
	UserLanguage(ctx context.Context, userID uuid.UUID) (string, error)
	// SetUserLanguage saves one of Languages.
	SetUserLanguage(ctx context.Context, userID uuid.UUID, language string) error
}
