package quotestore

import (
	"fmt"
	"regexp"
	"strings"
)

// WorkKinds is the canonical vocabulary for what a work is, in display order.
// GET /work-kinds serves it, so a UI builds its filter from this list rather
// than from the kinds the current rows happen to use: an empty kind still
// appears in the filter and a kind nobody uses any more never does.
var WorkKinds = []string{
	"book",
	"essay",
	"article",
	"talk",
	"interview",
	"poem",
	"song",
	"film",
	"letter",
	"post",
	"other",
}

// workKindSynonyms maps the words people actually write to the canonical kind.
// It is deliberately small: a label that matches nothing is rejected, not
// guessed at, so an unmapped word shows up as a 400 rather than silently
// landing in "other".
var workKindSynonyms = map[string]string{
	"novel":          "book",
	"nonfiction":     "book",
	"non fiction":    "book",
	"memoir":         "book",
	"treatise":       "book",
	"monograph":      "book",
	"paper":          "essay",
	"lecture":        "talk",
	"speech":         "talk",
	"sermon":         "talk",
	"seminar":        "talk",
	"podcast":        "interview",
	"conversation":   "interview",
	"blog":           "post",
	"blog post":      "post",
	"tweet":          "post",
	"newspaper":      "article",
	"magazine":       "article",
	"column":         "article",
	"poetry":         "poem",
	"verse":          "poem",
	"lyrics":         "song",
	"movie":          "film",
	"documentary":    "film",
	"correspondence": "letter",
	"unknown":        "other",
	"misc":           "other",
}

var labelSeparators = regexp.MustCompile(`[^a-z0-9]+`)

// normalizeLabel lowercases and collapses everything that is not a letter or a
// digit into a single space, so "Blog-Post" and "blog post" are one key.
func normalizeLabel(raw string) string {
	return strings.TrimSpace(labelSeparators.ReplaceAllString(strings.ToLower(raw), " "))
}

// NormalizeWorkKind resolves a caller's label to a canonical kind. It never
// guesses a default: an empty label resolves to the empty string (a work whose
// kind nobody has decided yet), and an unresolvable one reports false so the
// caller can answer 400 instead of storing a value no filter will ever match.
func NormalizeWorkKind(raw string) (string, bool) {
	label := normalizeLabel(raw)
	if label == "" {
		return "", true
	}
	for _, kind := range WorkKinds {
		if label == kind {
			return kind, true
		}
	}
	if kind, ok := workKindSynonyms[label]; ok {
		return kind, true
	}
	return "", false
}

// ErrUnknownWorkKind names the whole vocabulary, because the caller that sent a
// bad kind is usually a script whose author cannot see this file.
func ErrUnknownWorkKind(raw string) error {
	return fmt.Errorf("%w: unknown work kind %q — use one of: %s",
		ErrInvalidWork, raw, strings.Join(WorkKinds, ", "))
}

// QuoteStatuses is the vocabulary for a quote's status. "archived" is a quote
// you have deliberately retired from rotation; deleting it is a different act
// entirely, and the two are not collapsed.
var QuoteStatuses = []string{"active", "archived"}

func validQuoteStatus(status string) bool {
	for _, s := range QuoteStatuses {
		if status == s {
			return true
		}
	}
	return false
}
