package quotestore

import (
	"errors"
	"strings"
	"testing"
)

// The passage this store was built for. Kept here as the fixture so the dedupe
// and search tests run against real prose rather than "foo bar".
const wattsQuote = `This feeling of being lonely and very temporary visitors in the universe is in flat contradiction to everything known about man (and all other living organisms) in the sciences. We do not "come into" this world; we come out of it, as leaves from a tree. As the ocean "waves," the universe "peoples."`

func newTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func mustUpsertWatts(t *testing.T, s *Store) *Quote {
	t.Helper()
	q, created, err := s.UpsertQuote(&Quote{
		Text:       wattsQuote,
		AuthorName: "Alan Watts",
		WorkTitle:  "The Book: On the Taboo Against Knowing Who You Are",
		Tags:       []string{"self", "ecology"},
	})
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if !created {
		t.Fatal("first upsert reported the quote already existed")
	}
	return q
}

func TestUpsertQuoteResolvesAuthorAndWorkByName(t *testing.T) {
	s := newTestStore(t)
	q := mustUpsertWatts(t, s)

	if q.AuthorID == 0 {
		t.Fatal("naming an author did not resolve to an author_id")
	}
	if q.WorkID == 0 {
		t.Fatal("naming a work did not resolve to a work_id")
	}
	if q.AuthorName != "Alan Watts" {
		t.Fatalf("author name = %q", q.AuthorName)
	}
	// The work must be filed under the same author, or "everything by Watts"
	// answers differently depending on which table you ask.
	work, err := s.GetWork(q.WorkID)
	if err != nil {
		t.Fatalf("get work: %v", err)
	}
	if work.AuthorID != q.AuthorID {
		t.Fatalf("work author_id = %d, quote author_id = %d", work.AuthorID, q.AuthorID)
	}
	if got := []string{"self", "ecology"}; !equalStrings(q.Tags, got) {
		t.Fatalf("tags = %v", q.Tags)
	}
}

func TestSameTextUpsertsOneRowDespiteQuoteMarksAndSpacing(t *testing.T) {
	s := newTestStore(t)
	first := mustUpsertWatts(t, s)

	// The same passage as it arrives from a different source: curly quotes,
	// collapsed line breaks, trailing space.
	variant := strings.ReplaceAll(wattsQuote, `"`, "“")
	variant = strings.ReplaceAll(variant, "the universe is", "the universe\n  is") + "  "
	second, created, err := s.UpsertQuote(&Quote{Text: variant, AuthorName: "Alan Watts"})
	if err != nil {
		t.Fatalf("second upsert: %v", err)
	}
	if created {
		t.Fatal("the same passage was stored a second time")
	}
	if second.ID != first.ID {
		t.Fatalf("second id = %d, first id = %d", second.ID, first.ID)
	}
	all, err := s.ListQuotes(QuoteFilter{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(all) != 1 {
		t.Fatalf("stored %d quotes, want 1", len(all))
	}
}

func TestSearchMatchesTextAuthorAndWork(t *testing.T) {
	s := newTestStore(t)
	mustUpsertWatts(t, s)

	for _, query := range []string{"peoples", "Watts", "Taboo", "ecology"} {
		got, err := s.ListQuotes(QuoteFilter{Query: query})
		if err != nil {
			t.Fatalf("search %q: %v", query, err)
		}
		if len(got) != 1 {
			t.Fatalf("search %q returned %d quotes, want 1", query, len(got))
		}
	}
	got, err := s.ListQuotes(QuoteFilter{Query: "kubernetes"})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("search for an absent word returned %d quotes", len(got))
	}
}

func TestRenamingAnAuthorReindexesTheirQuotes(t *testing.T) {
	s := newTestStore(t)
	q := mustUpsertWatts(t, s)

	newName := "Alan W. Watts"
	if _, err := s.PatchAuthor(q.AuthorID, AuthorPatch{Name: &newName}); err != nil {
		t.Fatalf("rename: %v", err)
	}
	got, err := s.ListQuotes(QuoteFilter{Query: `"Alan W. Watts"`})
	if err != nil {
		t.Fatalf("search new name: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("the new name found %d quotes, want 1", len(got))
	}
	if got[0].AuthorName != newName {
		t.Fatalf("joined author name = %q, want %q", got[0].AuthorName, newName)
	}
}

func TestRetitlingAWorkReindexesItsQuotes(t *testing.T) {
	s := newTestStore(t)
	q := mustUpsertWatts(t, s)

	// Retitled to a name sharing no word with the old one, because fts5 drops
	// punctuation: "The Book: On the Taboo" and "The Book on the Taboo"
	// tokenize the same and would prove nothing about reindexing.
	newTitle := "The Wisdom of Insecurity"
	if _, err := s.PatchWork(q.WorkID, WorkPatch{Title: &newTitle}); err != nil {
		t.Fatalf("retitle: %v", err)
	}
	// The old title was only ever an index entry; after the retitle it must not
	// be a way to find the quote, or search answers from history.
	stale, err := s.ListQuotes(QuoteFilter{Query: "Taboo"})
	if err != nil {
		t.Fatalf("search old title: %v", err)
	}
	if len(stale) != 0 {
		t.Fatalf("the old title still found %d quotes", len(stale))
	}
	fresh, err := s.ListQuotes(QuoteFilter{Query: "Insecurity"})
	if err != nil {
		t.Fatalf("search new title: %v", err)
	}
	if len(fresh) != 1 {
		t.Fatalf("the new title found %d quotes, want 1", len(fresh))
	}
}

func TestTagFilterMatchesWholeTagsOnly(t *testing.T) {
	s := newTestStore(t)
	if _, _, err := s.UpsertQuote(&Quote{Text: "A tagged passage.", Tags: []string{"Zen"}}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if _, _, err := s.UpsertQuote(&Quote{Text: "Another passage.", Tags: []string{"zen-adjacent"}}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	got, err := s.ListQuotes(QuoteFilter{Tag: "zen"})
	if err != nil {
		t.Fatalf("filter: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("tag zen matched %d quotes, want 1 (tags are normalized, and 'zen-adjacent' is a different tag)", len(got))
	}
	tags, err := s.ListTags()
	if err != nil {
		t.Fatalf("tags: %v", err)
	}
	if len(tags) != 2 {
		t.Fatalf("ListTags returned %d tags, want 2: %v", len(tags), tags)
	}
}

func TestSoftDeleteHidesAndRestoreBringsBack(t *testing.T) {
	s := newTestStore(t)
	q := mustUpsertWatts(t, s)

	if err := s.SoftDeleteQuote(q.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	live, err := s.ListQuotes(QuoteFilter{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(live) != 0 {
		t.Fatalf("a deleted quote is still listed")
	}
	withDeleted, err := s.ListQuotes(QuoteFilter{IncludeDeleted: true})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(withDeleted) != 1 {
		t.Fatal("include_deleted did not reveal the deleted quote")
	}
	// A caller holding the id can still read it, and read that it went.
	got, err := s.GetQuote(q.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.DeletedAt == 0 {
		t.Fatal("deleted_at was not stamped")
	}
	if _, err := s.RestoreQuote(q.ID); err != nil {
		t.Fatalf("restore: %v", err)
	}
	live, err = s.ListQuotes(QuoteFilter{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(live) != 1 {
		t.Fatal("restore did not bring the quote back")
	}
}

func TestResendingADeletedQuoteRevivesIt(t *testing.T) {
	s := newTestStore(t)
	q := mustUpsertWatts(t, s)
	if err := s.SoftDeleteQuote(q.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	again, created, err := s.UpsertQuote(&Quote{Text: wattsQuote})
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if created {
		t.Fatal("the signature of a deleted quote no longer deduped")
	}
	if again.DeletedAt != 0 {
		t.Fatal("re-sending a deleted quote left it deleted")
	}
}

func TestEditingTheTextMovesTheSignature(t *testing.T) {
	s := newTestStore(t)
	q := mustUpsertWatts(t, s)
	fixed := strings.Replace(wattsQuote, "very temporary", "temporary", 1)
	updated, err := s.PatchQuote(q.ID, QuotePatch{Text: &fixed})
	if err != nil {
		t.Fatalf("patch: %v", err)
	}
	if updated.Sig == q.Sig {
		t.Fatal("the signature did not follow the edited text")
	}
	if updated.Sig != Signature(fixed) {
		t.Fatal("the stored signature is not the signature of the stored text")
	}
}

func TestUnattributingAQuote(t *testing.T) {
	s := newTestStore(t)
	q := mustUpsertWatts(t, s)
	var none int64
	updated, err := s.PatchQuote(q.ID, QuotePatch{AuthorID: &none})
	if err != nil {
		t.Fatalf("patch: %v", err)
	}
	if updated.AuthorID != 0 || updated.AuthorName != "" {
		t.Fatalf("author_id = %d, author = %q, want unattributed", updated.AuthorID, updated.AuthorName)
	}
}

func TestDeletingAnAuthorWithQuotesIsRefused(t *testing.T) {
	s := newTestStore(t)
	q := mustUpsertWatts(t, s)
	err := s.DeleteAuthor(q.AuthorID)
	if !errors.Is(err, ErrStillReferenced) {
		t.Fatalf("delete author = %v, want ErrStillReferenced", err)
	}
}

func TestUnknownAuthorIDIsRefusedRatherThanStoredBlank(t *testing.T) {
	s := newTestStore(t)
	_, _, err := s.UpsertQuote(&Quote{Text: "Some passage.", AuthorID: 9999})
	if !errors.Is(err, ErrInvalidQuote) {
		t.Fatalf("upsert with a dangling author_id = %v, want ErrInvalidQuote", err)
	}
}

func TestUnknownWorkKindNamesTheVocabulary(t *testing.T) {
	s := newTestStore(t)
	_, _, err := s.UpsertWork(&Work{Title: "Something", Kind: "hieroglyph"})
	if !errors.Is(err, ErrInvalidWork) {
		t.Fatalf("upsert work = %v, want ErrInvalidWork", err)
	}
	for _, kind := range WorkKinds {
		if !strings.Contains(err.Error(), kind) {
			t.Fatalf("the error does not name %q: %v", kind, err)
		}
	}
	// A synonym resolves rather than failing.
	work, _, err := s.UpsertWork(&Work{Title: "A Talk", Kind: "Lecture"})
	if err != nil {
		t.Fatalf("upsert with a synonym: %v", err)
	}
	if work.Kind != "talk" {
		t.Fatalf("kind = %q, want talk", work.Kind)
	}
}

func TestRandomQuoteRespectsTheFilter(t *testing.T) {
	s := newTestStore(t)
	mustUpsertWatts(t, s)
	if _, _, err := s.UpsertQuote(&Quote{Text: "An untagged passage."}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	for i := 0; i < 20; i++ {
		got, err := s.RandomQuote(QuoteFilter{Tag: "ecology"})
		if err != nil {
			t.Fatalf("random: %v", err)
		}
		if got.Text != wattsQuote {
			t.Fatalf("random returned a quote outside the filter: %q", got.Text)
		}
	}
	if _, err := s.RandomQuote(QuoteFilter{Tag: "nothing-has-this"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("random over an empty filter = %v, want ErrNotFound", err)
	}
}

func TestBadSearchQueryIsTheCallersFault(t *testing.T) {
	s := newTestStore(t)
	mustUpsertWatts(t, s)
	_, err := s.ListQuotes(QuoteFilter{Query: `"unbalanced`})
	if !errors.Is(err, ErrInvalidQuote) {
		t.Fatalf("malformed MATCH = %v, want ErrInvalidQuote", err)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
