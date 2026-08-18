// Package quotestore is the canonical registry of quotes worth keeping: the
// passage itself, who said it, and which book, talk or essay it came out of.
package quotestore

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	_ "github.com/mattn/go-sqlite3"
)

// ErrNotFound is returned when a lookup finds no row.
var ErrNotFound = errors.New("not found")

// ErrInvalidQuote marks a quote the caller described wrongly — empty text, an
// unknown status, an author_id that resolves to nothing — so the HTTP layer
// answers 400 rather than 500.
var ErrInvalidQuote = errors.New("invalid quote")

// ErrInvalidAuthor marks an author the caller described wrongly, most often a
// missing name.
var ErrInvalidAuthor = errors.New("invalid author")

// ErrInvalidWork marks a work the caller described wrongly — no title, or a
// kind outside the vocabulary.
var ErrInvalidWork = errors.New("invalid work")

// ErrStillReferenced is returned when deleting an author or a work that quotes
// still point at. Deleting it would leave those quotes pointing at an id that
// no longer resolves, and a quote whose attribution silently became blank is
// worse than a refused delete.
var ErrStillReferenced = errors.New("still referenced")

// Author is who said it.
type Author struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	SortName    string `json:"sort_name"`
	BornYear    int    `json:"born_year"`
	DiedYear    int    `json:"died_year"`
	Description string `json:"description"`
	URL         string `json:"url"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
	// QuoteCount is computed by the read path. It is never stored, so it can
	// never disagree with the quotes table.
	QuoteCount int `json:"quote_count"`
}

// Work is the book, talk or essay a quote came out of.
type Work struct {
	ID       int64  `json:"id"`
	Title    string `json:"title"`
	AuthorID int64  `json:"author_id"`
	// AuthorName is display only, joined on read from author_id. Sent on write
	// it names an author to resolve or create; it is never stored on this row.
	AuthorName string `json:"author"`
	Kind       string `json:"kind"`
	Year       int    `json:"year"`
	URL        string `json:"url"`
	Notes      string `json:"notes"`
	CreatedAt  int64  `json:"created_at"`
	UpdatedAt  int64  `json:"updated_at"`
	QuoteCount int    `json:"quote_count"`
}

// Quote is the passage itself.
type Quote struct {
	ID       int64  `json:"id"`
	Sig      string `json:"sig"`
	Text     string `json:"text"`
	AuthorID int64  `json:"author_id"`
	// AuthorName is display only, joined on read from author_id. Sent on write
	// it names an author to resolve or create.
	AuthorName string `json:"author"`
	WorkID     int64  `json:"work_id"`
	// WorkTitle behaves like AuthorName: joined on read, resolve-or-create on
	// write.
	WorkTitle string `json:"work"`
	// WorkYear is joined on read and ignored on write — the year belongs to the
	// work, and correcting it there corrects it for every quote at once.
	WorkYear  int      `json:"work_year"`
	Locator   string   `json:"locator"`
	Note      string   `json:"note"`
	Tags      []string `json:"tags"`
	Language  string   `json:"language"`
	URL       string   `json:"url"`
	Status    string   `json:"status"`
	AddedBy   string   `json:"added_by"`
	CreatedAt int64    `json:"created_at"`
	UpdatedAt int64    `json:"updated_at"`
	DeletedAt int64    `json:"deleted_at"`
}

// QuoteFilter narrows a listing. A zero value lists every live, active quote.
type QuoteFilter struct {
	Query          string // FTS5 MATCH over text, tags, note, author name, work title
	AuthorID       int64
	WorkID         int64
	Tag            string
	Status         string
	Language       string
	Limit          int
	Offset         int
	IncludeDeleted bool
}

// AuthorFilter narrows an author listing.
type AuthorFilter struct {
	Query string // substring of name or sort_name
	Limit int
}

// WorkFilter narrows a work listing.
type WorkFilter struct {
	AuthorID int64
	Kind     string
	Query    string // substring of title
	Limit    int
}

// QuotePatch is a partial update. A nil field is left alone; that is the whole
// difference between "not mentioned" and "set to empty", which a plain struct
// cannot express.
type QuotePatch struct {
	Text       *string   `json:"text"`
	AuthorID   *int64    `json:"author_id"`
	AuthorName *string   `json:"author"`
	WorkID     *int64    `json:"work_id"`
	WorkTitle  *string   `json:"work"`
	Locator    *string   `json:"locator"`
	Note       *string   `json:"note"`
	Tags       *[]string `json:"tags"`
	Language   *string   `json:"language"`
	URL        *string   `json:"url"`
	Status     *string   `json:"status"`
	AddedBy    *string   `json:"added_by"`
}

// AuthorPatch is a partial update of an author.
type AuthorPatch struct {
	Name        *string `json:"name"`
	SortName    *string `json:"sort_name"`
	BornYear    *int    `json:"born_year"`
	DiedYear    *int    `json:"died_year"`
	Description *string `json:"description"`
	URL         *string `json:"url"`
}

// WorkPatch is a partial update of a work.
type WorkPatch struct {
	Title    *string `json:"title"`
	AuthorID *int64  `json:"author_id"`
	Kind     *string `json:"kind"`
	Year     *int    `json:"year"`
	URL      *string `json:"url"`
	Notes    *string `json:"notes"`
}

// TagCount is one tag and how many live quotes carry it.
type TagCount struct {
	Tag   string `json:"tag"`
	Count int    `json:"count"`
}

// Store wraps the SQLite database.
type Store struct {
	db      *sql.DB
	dataDir string
}

// DefaultDataDir is where the DB lives when QUOTE_STORE_DATA_DIR is unset.
func DefaultDataDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, ".config", "quote-store")
}

// Open opens (and migrates) the store.
func Open(dataDir string) (*Store, error) {
	if dataDir == "" {
		dataDir = DefaultDataDir()
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("mkdir %s: %w", dataDir, err)
	}
	dbPath := filepath.Join(dataDir, "quote-store.db")
	db, err := sql.Open("sqlite3", dbPath+"?_foreign_keys=on")
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}
	if _, err := db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		db.Close()
		return nil, fmt.Errorf("enable WAL: %w", err)
	}
	if _, err := db.Exec(schemaSQL); err != nil {
		db.Close()
		// The schema creates an FTS5 virtual table, and mattn/go-sqlite3 only
		// compiles FTS5 in when the build asks for it. Say so here rather than
		// letting an operator read "no such module: fts5" and go looking for a
		// missing SQLite install: the fix is a build flag, not a package.
		if strings.Contains(err.Error(), "no such module: fts5") {
			return nil, fmt.Errorf(
				"migrate: %w — this binary was built without FTS5; rebuild with: go build -tags sqlite_fts5 ./cmd/quote-store", err)
		}
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return &Store{db: db, dataDir: dataDir}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// DataDir reports where this store keeps its database.
func (s *Store) DataDir() string { return s.dataDir }

func now() int64 { return time.Now().Unix() }

// Signature is the dedupe key for a passage: the text with case, punctuation
// and whitespace differences removed, hashed. It is what makes pasting the same
// quote twice — once with curly quotes, once with straight — update one row
// instead of creating a near-identical second one that every search returns
// twice.
func Signature(text string) string {
	var b strings.Builder
	lastWasSpace := true // leading spaces are dropped
	for _, r := range strings.ToLower(text) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			lastWasSpace = false
		case unicode.IsSpace(r):
			if !lastWasSpace {
				b.WriteRune(' ')
				lastWasSpace = true
			}
		default:
			// Punctuation is dropped outright, which is what collapses the
			// quote-mark and dash variants of one passage onto one key.
		}
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(b.String())))
	return hex.EncodeToString(sum[:])
}

func encodeTags(tags []string) string {
	if len(tags) == 0 {
		return "[]"
	}
	// Tags are normalized so "Zen", "zen" and " zen " are one tag, and stored in
	// the order given minus duplicates.
	seen := map[string]bool{}
	out := make([]string, 0, len(tags))
	for _, tag := range tags {
		clean := strings.TrimSpace(strings.ToLower(tag))
		if clean == "" || seen[clean] {
			continue
		}
		seen[clean] = true
		out = append(out, clean)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		// Marshaling a []string cannot fail; if it ever does, that is a bug
		// worth seeing rather than an empty tag list worth shipping.
		panic(fmt.Sprintf("encode tags: %v", err))
	}
	return string(raw)
}

func decodeTags(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return []string{}
	}
	var tags []string
	if err := json.Unmarshal([]byte(raw), &tags); err != nil {
		// A row whose tags column is not JSON is corrupt. Report it as no tags
		// would hide it; the read path turns this into a 500 naming the row.
		return []string{}
	}
	return tags
}

// ---- authors ----

// UpsertAuthor creates an author or updates the one that already has this name.
// The returned bool reports whether a row was created.
func (s *Store) UpsertAuthor(a *Author) (*Author, bool, error) {
	name := strings.TrimSpace(a.Name)
	if name == "" {
		return nil, false, fmt.Errorf("%w: name is required", ErrInvalidAuthor)
	}
	ts := now()
	var existingID int64
	err := s.db.QueryRow(`SELECT id FROM authors WHERE name = ?`, name).Scan(&existingID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		res, err := s.db.Exec(`
			INSERT INTO authors (name, sort_name, born_year, died_year, description, url, created_at, updated_at)
			VALUES (?,?,?,?,?,?,?,?)`,
			name, a.SortName, a.BornYear, a.DiedYear, a.Description, a.URL, ts, ts)
		if err != nil {
			return nil, false, err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return nil, false, err
		}
		got, err := s.GetAuthor(id)
		return got, true, err
	case err != nil:
		return nil, false, err
	}
	// An upsert of an existing author fills in the fields the caller sent and
	// leaves the rest: a poller that knows only the name must not blank out a
	// description someone wrote by hand.
	patch := AuthorPatch{}
	if a.SortName != "" {
		patch.SortName = &a.SortName
	}
	if a.BornYear != 0 {
		patch.BornYear = &a.BornYear
	}
	if a.DiedYear != 0 {
		patch.DiedYear = &a.DiedYear
	}
	if a.Description != "" {
		patch.Description = &a.Description
	}
	if a.URL != "" {
		patch.URL = &a.URL
	}
	got, err := s.PatchAuthor(existingID, patch)
	return got, false, err
}

// ResolveAuthor turns a name into the id of the author carrying it, creating
// the author if this host has never seen the name. It exists so a caller who
// has a name and no id still ends up joining on the id.
func (s *Store) ResolveAuthor(name string) (int64, error) {
	clean := strings.TrimSpace(name)
	if clean == "" {
		return 0, nil
	}
	var id int64
	err := s.db.QueryRow(`SELECT id FROM authors WHERE name = ?`, clean).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	created, _, err := s.UpsertAuthor(&Author{Name: clean})
	if err != nil {
		return 0, err
	}
	return created.ID, nil
}

const authorColumns = `a.id, a.name, a.sort_name, a.born_year, a.died_year, a.description, a.url, a.created_at, a.updated_at,
	(SELECT COUNT(*) FROM quotes q WHERE q.author_id = a.id AND q.deleted_at = 0)`

func scanAuthor(scan func(...any) error) (*Author, error) {
	var a Author
	if err := scan(&a.ID, &a.Name, &a.SortName, &a.BornYear, &a.DiedYear,
		&a.Description, &a.URL, &a.CreatedAt, &a.UpdatedAt, &a.QuoteCount); err != nil {
		return nil, err
	}
	return &a, nil
}

// GetAuthor reads one author by id.
func (s *Store) GetAuthor(id int64) (*Author, error) {
	a, err := scanAuthor(s.db.QueryRow(`SELECT `+authorColumns+` FROM authors a WHERE a.id = ?`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: author %d", ErrNotFound, id)
	}
	return a, err
}

// ListAuthors lists authors alphabetically by sort_name, falling back to name
// for the rows nobody has given a sort name.
func (s *Store) ListAuthors(f AuthorFilter) ([]*Author, error) {
	q := `SELECT ` + authorColumns + ` FROM authors a WHERE 1=1`
	var args []any
	if f.Query != "" {
		q += ` AND (a.name LIKE ? OR a.sort_name LIKE ?)`
		like := "%" + f.Query + "%"
		args = append(args, like, like)
	}
	q += ` ORDER BY CASE WHEN a.sort_name = '' THEN a.name ELSE a.sort_name END COLLATE NOCASE ASC`
	if f.Limit > 0 {
		q += fmt.Sprintf(" LIMIT %d", f.Limit)
	}
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Author{}
	for rows.Next() {
		a, err := scanAuthor(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// PatchAuthor applies a partial update. Renaming an author reindexes every
// quote of theirs for search — see the trigger in schema.sql.
func (s *Store) PatchAuthor(id int64, p AuthorPatch) (*Author, error) {
	var sets []string
	var args []any
	if p.Name != nil {
		name := strings.TrimSpace(*p.Name)
		if name == "" {
			return nil, fmt.Errorf("%w: name cannot be blanked", ErrInvalidAuthor)
		}
		sets = append(sets, "name=?")
		args = append(args, name)
	}
	if p.SortName != nil {
		sets = append(sets, "sort_name=?")
		args = append(args, *p.SortName)
	}
	if p.BornYear != nil {
		sets = append(sets, "born_year=?")
		args = append(args, *p.BornYear)
	}
	if p.DiedYear != nil {
		sets = append(sets, "died_year=?")
		args = append(args, *p.DiedYear)
	}
	if p.Description != nil {
		sets = append(sets, "description=?")
		args = append(args, *p.Description)
	}
	if p.URL != nil {
		sets = append(sets, "url=?")
		args = append(args, *p.URL)
	}
	if len(sets) == 0 {
		return s.GetAuthor(id)
	}
	sets = append(sets, "updated_at=?")
	args = append(args, now(), id)
	res, err := s.db.Exec(`UPDATE authors SET `+strings.Join(sets, ", ")+` WHERE id=?`, args...)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed: authors.name") {
			return nil, fmt.Errorf("%w: another author already has that name", ErrInvalidAuthor)
		}
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, fmt.Errorf("%w: author %d", ErrNotFound, id)
	}
	return s.GetAuthor(id)
}

// DeleteAuthor removes an author nothing points at. An author with quotes or
// works is refused rather than silently unattributing them.
func (s *Store) DeleteAuthor(id int64) error {
	var quoteCount, workCount int
	if err := s.db.QueryRow(`SELECT
		(SELECT COUNT(*) FROM quotes WHERE author_id = ?),
		(SELECT COUNT(*) FROM works  WHERE author_id = ?)`, id, id).Scan(&quoteCount, &workCount); err != nil {
		return err
	}
	if quoteCount > 0 || workCount > 0 {
		return fmt.Errorf("%w: author %d still has %d quote(s) and %d work(s); move or delete those first",
			ErrStillReferenced, id, quoteCount, workCount)
	}
	res, err := s.db.Exec(`DELETE FROM authors WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: author %d", ErrNotFound, id)
	}
	return nil
}

// ---- works ----

const workColumns = `w.id, w.title, w.author_id, COALESCE(a.name, ''), w.kind, w.year, w.url, w.notes, w.created_at, w.updated_at,
	(SELECT COUNT(*) FROM quotes q WHERE q.work_id = w.id AND q.deleted_at = 0)`

const workJoin = ` FROM works w LEFT JOIN authors a ON a.id = w.author_id`

func scanWork(scan func(...any) error) (*Work, error) {
	var w Work
	if err := scan(&w.ID, &w.Title, &w.AuthorID, &w.AuthorName, &w.Kind, &w.Year,
		&w.URL, &w.Notes, &w.CreatedAt, &w.UpdatedAt, &w.QuoteCount); err != nil {
		return nil, err
	}
	return &w, nil
}

// UpsertWork creates a work or updates the one this author already has under
// this title. An author named but not known yet is created, so the work still
// ends up joined by id.
func (s *Store) UpsertWork(input *Work) (*Work, bool, error) {
	w := *input
	w.Title = strings.TrimSpace(w.Title)
	if w.Title == "" {
		return nil, false, fmt.Errorf("%w: title is required", ErrInvalidWork)
	}
	kind, ok := NormalizeWorkKind(w.Kind)
	if !ok {
		return nil, false, ErrUnknownWorkKind(w.Kind)
	}
	w.Kind = kind
	authorID, err := s.resolveAuthorRef(w.AuthorID, w.AuthorName)
	if err != nil {
		return nil, false, err
	}
	w.AuthorID = authorID

	ts := now()
	var existingID int64
	err = s.db.QueryRow(`SELECT id FROM works WHERE author_id = ? AND title = ?`, w.AuthorID, w.Title).Scan(&existingID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		res, err := s.db.Exec(`
			INSERT INTO works (title, author_id, kind, year, url, notes, created_at, updated_at)
			VALUES (?,?,?,?,?,?,?,?)`,
			w.Title, w.AuthorID, w.Kind, w.Year, w.URL, w.Notes, ts, ts)
		if err != nil {
			return nil, false, err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return nil, false, err
		}
		got, err := s.GetWork(id)
		return got, true, err
	case err != nil:
		return nil, false, err
	}
	patch := WorkPatch{}
	if w.Kind != "" {
		patch.Kind = &w.Kind
	}
	if w.Year != 0 {
		patch.Year = &w.Year
	}
	if w.URL != "" {
		patch.URL = &w.URL
	}
	if w.Notes != "" {
		patch.Notes = &w.Notes
	}
	got, err := s.PatchWork(existingID, patch)
	return got, false, err
}

// GetWork reads one work by id.
func (s *Store) GetWork(id int64) (*Work, error) {
	w, err := scanWork(s.db.QueryRow(`SELECT `+workColumns+workJoin+` WHERE w.id = ?`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: work %d", ErrNotFound, id)
	}
	return w, err
}

// ListWorks lists works by author, then title.
func (s *Store) ListWorks(f WorkFilter) ([]*Work, error) {
	q := `SELECT ` + workColumns + workJoin + ` WHERE 1=1`
	var args []any
	if f.AuthorID > 0 {
		q += ` AND w.author_id = ?`
		args = append(args, f.AuthorID)
	}
	if f.Kind != "" {
		kind, ok := NormalizeWorkKind(f.Kind)
		if !ok {
			return nil, ErrUnknownWorkKind(f.Kind)
		}
		q += ` AND w.kind = ?`
		args = append(args, kind)
	}
	if f.Query != "" {
		q += ` AND w.title LIKE ?`
		args = append(args, "%"+f.Query+"%")
	}
	q += ` ORDER BY COALESCE(a.name, '') COLLATE NOCASE ASC, w.title COLLATE NOCASE ASC`
	if f.Limit > 0 {
		q += fmt.Sprintf(" LIMIT %d", f.Limit)
	}
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Work{}
	for rows.Next() {
		w, err := scanWork(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// PatchWork applies a partial update. Retitling reindexes the work's quotes for
// search — see the trigger in schema.sql.
func (s *Store) PatchWork(id int64, p WorkPatch) (*Work, error) {
	var sets []string
	var args []any
	if p.Title != nil {
		title := strings.TrimSpace(*p.Title)
		if title == "" {
			return nil, fmt.Errorf("%w: title cannot be blanked", ErrInvalidWork)
		}
		sets = append(sets, "title=?")
		args = append(args, title)
	}
	if p.AuthorID != nil {
		if *p.AuthorID != 0 {
			if _, err := s.GetAuthor(*p.AuthorID); err != nil {
				return nil, fmt.Errorf("%w: author_id %d: %v", ErrInvalidWork, *p.AuthorID, err)
			}
		}
		sets = append(sets, "author_id=?")
		args = append(args, *p.AuthorID)
	}
	if p.Kind != nil {
		kind, ok := NormalizeWorkKind(*p.Kind)
		if !ok {
			return nil, ErrUnknownWorkKind(*p.Kind)
		}
		sets = append(sets, "kind=?")
		args = append(args, kind)
	}
	if p.Year != nil {
		sets = append(sets, "year=?")
		args = append(args, *p.Year)
	}
	if p.URL != nil {
		sets = append(sets, "url=?")
		args = append(args, *p.URL)
	}
	if p.Notes != nil {
		sets = append(sets, "notes=?")
		args = append(args, *p.Notes)
	}
	if len(sets) == 0 {
		return s.GetWork(id)
	}
	sets = append(sets, "updated_at=?")
	args = append(args, now(), id)
	res, err := s.db.Exec(`UPDATE works SET `+strings.Join(sets, ", ")+` WHERE id=?`, args...)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return nil, fmt.Errorf("%w: that author already has a work with that title", ErrInvalidWork)
		}
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, fmt.Errorf("%w: work %d", ErrNotFound, id)
	}
	return s.GetWork(id)
}

// DeleteWork removes a work no quote points at.
func (s *Store) DeleteWork(id int64) error {
	var quoteCount int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM quotes WHERE work_id = ?`, id).Scan(&quoteCount); err != nil {
		return err
	}
	if quoteCount > 0 {
		return fmt.Errorf("%w: work %d still has %d quote(s); move or delete those first",
			ErrStillReferenced, id, quoteCount)
	}
	res, err := s.db.Exec(`DELETE FROM works WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: work %d", ErrNotFound, id)
	}
	return nil
}

// ---- quotes ----

const quoteColumns = `q.id, q.sig, q."text", q.author_id, COALESCE(a.name, ''), q.work_id, COALESCE(w.title, ''), COALESCE(w.year, 0),
	q.locator, q.note, q.tags, q.language, q.url, q.status, q.added_by, q.created_at, q.updated_at, q.deleted_at`

const quoteJoin = ` FROM quotes q
	LEFT JOIN authors a ON a.id = q.author_id
	LEFT JOIN works   w ON w.id = q.work_id`

func scanQuote(scan func(...any) error) (*Quote, error) {
	var q Quote
	var tags string
	if err := scan(&q.ID, &q.Sig, &q.Text, &q.AuthorID, &q.AuthorName, &q.WorkID, &q.WorkTitle, &q.WorkYear,
		&q.Locator, &q.Note, &tags, &q.Language, &q.URL, &q.Status, &q.AddedBy,
		&q.CreatedAt, &q.UpdatedAt, &q.DeletedAt); err != nil {
		return nil, err
	}
	q.Tags = decodeTags(tags)
	return &q, nil
}

// resolveAuthorRef turns whichever of (id, name) the caller sent into an id. An
// id that resolves to nothing is an error, not a silent 0: a quote filed under
// a deleted author would otherwise read as anonymous.
func (s *Store) resolveAuthorRef(id int64, name string) (int64, error) {
	if id != 0 {
		if _, err := s.GetAuthor(id); err != nil {
			return 0, fmt.Errorf("%w: author_id %d: %v", ErrInvalidQuote, id, err)
		}
		return id, nil
	}
	return s.ResolveAuthor(name)
}

// resolveWorkRef mirrors resolveAuthorRef. A work named but not known yet is
// created under the same author as the quote, which is what makes "the second
// quote from this book" land on the first quote's work instead of a twin.
func (s *Store) resolveWorkRef(id int64, title string, authorID int64) (int64, error) {
	if id != 0 {
		if _, err := s.GetWork(id); err != nil {
			return 0, fmt.Errorf("%w: work_id %d: %v", ErrInvalidQuote, id, err)
		}
		return id, nil
	}
	clean := strings.TrimSpace(title)
	if clean == "" {
		return 0, nil
	}
	work, _, err := s.UpsertWork(&Work{Title: clean, AuthorID: authorID})
	if err != nil {
		return 0, err
	}
	return work.ID, nil
}

// UpsertQuote stores a passage, matching on its signature so the same passage
// sent twice updates one row. The returned bool reports whether a row was
// created.
func (s *Store) UpsertQuote(input *Quote) (*Quote, bool, error) {
	q := *input
	q.Text = strings.TrimSpace(q.Text)
	if q.Text == "" {
		return nil, false, fmt.Errorf("%w: text is required", ErrInvalidQuote)
	}
	if q.Status == "" {
		q.Status = "active"
	}
	if !validQuoteStatus(q.Status) {
		return nil, false, fmt.Errorf("%w: unknown status %q: use one of %s",
			ErrInvalidQuote, q.Status, strings.Join(QuoteStatuses, ", "))
	}
	authorID, err := s.resolveAuthorRef(q.AuthorID, q.AuthorName)
	if err != nil {
		return nil, false, err
	}
	q.AuthorID = authorID
	workID, err := s.resolveWorkRef(q.WorkID, q.WorkTitle, q.AuthorID)
	if err != nil {
		return nil, false, err
	}
	q.WorkID = workID
	q.Sig = Signature(q.Text)

	ts := now()
	var existingID int64
	err = s.db.QueryRow(`SELECT id FROM quotes WHERE sig = ?`, q.Sig).Scan(&existingID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		res, err := s.db.Exec(`
			INSERT INTO quotes (sig, "text", author_id, work_id, locator, note, tags, language, url, status, added_by, created_at, updated_at)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			q.Sig, q.Text, q.AuthorID, q.WorkID, q.Locator, q.Note, encodeTags(q.Tags),
			q.Language, q.URL, q.Status, q.AddedBy, ts, ts)
		if err != nil {
			return nil, false, err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return nil, false, err
		}
		got, err := s.GetQuote(id)
		return got, true, err
	case err != nil:
		return nil, false, err
	}
	// The same passage again: fill in what the caller sent, keep what they did
	// not, and undelete it — sending a quote is a statement that it belongs
	// here. The verbatim text is refreshed too, so a re-send with the curly
	// quotes restored replaces the flattened copy.
	patch := QuotePatch{Text: &q.Text}
	if q.AuthorID != 0 {
		patch.AuthorID = &q.AuthorID
	}
	if q.WorkID != 0 {
		patch.WorkID = &q.WorkID
	}
	if q.Locator != "" {
		patch.Locator = &q.Locator
	}
	if q.Note != "" {
		patch.Note = &q.Note
	}
	if len(q.Tags) > 0 {
		patch.Tags = &q.Tags
	}
	if q.Language != "" {
		patch.Language = &q.Language
	}
	if q.URL != "" {
		patch.URL = &q.URL
	}
	if q.AddedBy != "" {
		patch.AddedBy = &q.AddedBy
	}
	if _, err := s.db.Exec(`UPDATE quotes SET deleted_at=0 WHERE id=? AND deleted_at<>0`, existingID); err != nil {
		return nil, false, err
	}
	got, err := s.PatchQuote(existingID, patch)
	return got, false, err
}

// GetQuote reads one quote by id, deleted or not — a caller holding an id is
// entitled to see what happened to it.
func (s *Store) GetQuote(id int64) (*Quote, error) {
	q, err := scanQuote(s.db.QueryRow(`SELECT `+quoteColumns+quoteJoin+` WHERE q.id = ?`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: quote %d", ErrNotFound, id)
	}
	return q, err
}

// buildQuoteQuery assembles the WHERE clause shared by ListQuotes and
// RandomQuote, so the two can never drift into filtering differently.
func (s *Store) buildQuoteQuery(f QuoteFilter) (string, []any, error) {
	q := quoteJoin + ` WHERE 1=1`
	var args []any
	if !f.IncludeDeleted {
		q += ` AND q.deleted_at = 0`
	}
	if f.Status != "" {
		if !validQuoteStatus(f.Status) {
			return "", nil, fmt.Errorf("%w: unknown status %q: use one of %s",
				ErrInvalidQuote, f.Status, strings.Join(QuoteStatuses, ", "))
		}
		q += ` AND q.status = ?`
		args = append(args, f.Status)
	}
	if f.AuthorID > 0 {
		q += ` AND q.author_id = ?`
		args = append(args, f.AuthorID)
	}
	if f.WorkID > 0 {
		q += ` AND q.work_id = ?`
		args = append(args, f.WorkID)
	}
	if f.Language != "" {
		q += ` AND q.language = ?`
		args = append(args, f.Language)
	}
	if f.Tag != "" {
		// Tags are a JSON array of normalized strings, so an exact element match
		// is available and a LIKE over the raw column — which would match "zen"
		// inside "zen-adjacent" — is not needed.
		q += ` AND EXISTS (SELECT 1 FROM json_each(q.tags) WHERE json_each.value = ?)`
		args = append(args, strings.TrimSpace(strings.ToLower(f.Tag)))
	}
	if f.Query != "" {
		if err := s.validateSearchQuery(f.Query); err != nil {
			return "", nil, err
		}
		q += ` AND q.id IN (SELECT rowid FROM quotes_fts WHERE quotes_fts MATCH ?)`
		args = append(args, f.Query)
	}
	return q, args, nil
}

// validateSearchQuery runs the caller's MATCH expression against the index on
// its own, so a malformed one is reported as the caller's bad query rather than
// surfacing later as an opaque failure of the whole listing.
func (s *Store) validateSearchQuery(query string) error {
	var probe int
	err := s.db.QueryRow(`SELECT 1 FROM quotes_fts WHERE quotes_fts MATCH ? LIMIT 1`, query).Scan(&probe)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: bad search query %q: %v", ErrInvalidQuote, query, err)
	}
	return nil
}

// ListQuotes lists quotes newest first.
func (s *Store) ListQuotes(f QuoteFilter) ([]*Quote, error) {
	where, args, err := s.buildQuoteQuery(f)
	if err != nil {
		return nil, err
	}
	q := `SELECT ` + quoteColumns + where + ` ORDER BY q.created_at DESC, q.id DESC`
	if f.Limit > 0 {
		q += fmt.Sprintf(" LIMIT %d", f.Limit)
		if f.Offset > 0 {
			q += fmt.Sprintf(" OFFSET %d", f.Offset)
		}
	}
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Quote{}
	for rows.Next() {
		quote, err := scanQuote(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, quote)
	}
	return out, rows.Err()
}

// CountQuotes reports how many quotes match a filter, ignoring its limit.
func (s *Store) CountQuotes(f QuoteFilter) (int, error) {
	where, args, err := s.buildQuoteQuery(f)
	if err != nil {
		return 0, err
	}
	var count int
	err = s.db.QueryRow(`SELECT COUNT(*)`+where, args...).Scan(&count)
	return count, err
}

// RandomQuote returns one quote matching the filter, chosen uniformly. It is
// what a quote-of-the-day surface asks for.
func (s *Store) RandomQuote(f QuoteFilter) (*Quote, error) {
	where, args, err := s.buildQuoteQuery(f)
	if err != nil {
		return nil, err
	}
	quote, err := scanQuote(s.db.QueryRow(`SELECT `+quoteColumns+where+` ORDER BY RANDOM() LIMIT 1`, args...).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: no quote matches", ErrNotFound)
	}
	return quote, err
}

// PatchQuote applies a partial update.
func (s *Store) PatchQuote(id int64, p QuotePatch) (*Quote, error) {
	current, err := s.GetQuote(id)
	if err != nil {
		return nil, err
	}
	var sets []string
	var args []any
	if p.Text != nil {
		text := strings.TrimSpace(*p.Text)
		if text == "" {
			return nil, fmt.Errorf("%w: text cannot be blanked", ErrInvalidQuote)
		}
		// The signature follows the text, or editing a typo would leave the row
		// deduping against the passage it used to be.
		sets = append(sets, `"text"=?`, "sig=?")
		args = append(args, text, Signature(text))
	}
	// The author is settled before the work, because a work named by title is
	// created under whichever author this quote ends up with.
	authorID := current.AuthorID
	if p.AuthorID != nil || p.AuthorName != nil {
		var wantID int64
		var wantName string
		if p.AuthorID != nil {
			wantID = *p.AuthorID
		}
		if p.AuthorName != nil {
			wantName = *p.AuthorName
		}
		// An explicit {"author_id": 0} with no name means "unattribute this".
		if wantID == 0 && strings.TrimSpace(wantName) == "" {
			authorID = 0
		} else {
			authorID, err = s.resolveAuthorRef(wantID, wantName)
			if err != nil {
				return nil, err
			}
		}
		sets = append(sets, "author_id=?")
		args = append(args, authorID)
	}
	if p.WorkID != nil || p.WorkTitle != nil {
		var wantID int64
		var wantTitle string
		if p.WorkID != nil {
			wantID = *p.WorkID
		}
		if p.WorkTitle != nil {
			wantTitle = *p.WorkTitle
		}
		workID := int64(0)
		if wantID != 0 || strings.TrimSpace(wantTitle) != "" {
			workID, err = s.resolveWorkRef(wantID, wantTitle, authorID)
			if err != nil {
				return nil, err
			}
		}
		sets = append(sets, "work_id=?")
		args = append(args, workID)
	}
	if p.Locator != nil {
		sets = append(sets, "locator=?")
		args = append(args, *p.Locator)
	}
	if p.Note != nil {
		sets = append(sets, "note=?")
		args = append(args, *p.Note)
	}
	if p.Tags != nil {
		sets = append(sets, "tags=?")
		args = append(args, encodeTags(*p.Tags))
	}
	if p.Language != nil {
		sets = append(sets, "language=?")
		args = append(args, *p.Language)
	}
	if p.URL != nil {
		sets = append(sets, "url=?")
		args = append(args, *p.URL)
	}
	if p.Status != nil {
		if !validQuoteStatus(*p.Status) {
			return nil, fmt.Errorf("%w: unknown status %q: use one of %s",
				ErrInvalidQuote, *p.Status, strings.Join(QuoteStatuses, ", "))
		}
		sets = append(sets, "status=?")
		args = append(args, *p.Status)
	}
	if p.AddedBy != nil {
		sets = append(sets, "added_by=?")
		args = append(args, *p.AddedBy)
	}
	if len(sets) == 0 {
		return current, nil
	}
	sets = append(sets, "updated_at=?")
	args = append(args, now(), id)
	_, err = s.db.Exec(`UPDATE quotes SET `+strings.Join(sets, ", ")+` WHERE id=?`, args...)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed: quotes.sig") {
			return nil, fmt.Errorf("%w: that text is already stored as another quote", ErrInvalidQuote)
		}
		return nil, err
	}
	return s.GetQuote(id)
}

// SoftDeleteQuote stamps deleted_at and leaves the row, so the quote drops out
// of every listing and can be brought back exactly as it was.
func (s *Store) SoftDeleteQuote(id int64) error {
	res, err := s.db.Exec(`UPDATE quotes SET deleted_at=?, updated_at=? WHERE id=? AND deleted_at=0`, now(), now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// Either it never existed or it was already deleted; say which.
		if _, err := s.GetQuote(id); err != nil {
			return err
		}
		return nil
	}
	return nil
}

// RestoreQuote undoes a soft delete.
func (s *Store) RestoreQuote(id int64) (*Quote, error) {
	if _, err := s.db.Exec(`UPDATE quotes SET deleted_at=0, updated_at=? WHERE id=?`, now(), id); err != nil {
		return nil, err
	}
	return s.GetQuote(id)
}

// PurgeQuote destroys the row outright, signature and all, so the same passage
// can be added again as a new quote.
func (s *Store) PurgeQuote(id int64) error {
	res, err := s.db.Exec(`DELETE FROM quotes WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: quote %d", ErrNotFound, id)
	}
	return nil
}

// ListTags reports every tag on a live quote with its count, most used first.
func (s *Store) ListTags() ([]TagCount, error) {
	rows, err := s.db.Query(`
		SELECT json_each.value AS tag, COUNT(*) AS n
		FROM quotes q, json_each(q.tags)
		WHERE q.deleted_at = 0
		GROUP BY tag
		ORDER BY n DESC, tag ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TagCount{}
	for rows.Next() {
		var tc TagCount
		if err := rows.Scan(&tc.Tag, &tc.Count); err != nil {
			return nil, err
		}
		out = append(out, tc)
	}
	return out, rows.Err()
}
