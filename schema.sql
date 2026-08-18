PRAGMA foreign_keys = ON;

-- Create-only. Every statement here is IF NOT EXISTS, so this file is what an
-- empty database gets and nothing more: a column added to a table that already
-- exists on this host will never appear by editing this file. Those go in the
-- ensureColumn loop in Open(), and any index naming such a column goes in the
-- index loop that runs after it.

-- authors: who said it. A quote points at an author by id, never by name, so
-- renaming "Alan Watts" to "Alan W. Watts" moves every quote of his with it
-- instead of orphaning them. author_id 0 means genuinely unattributed — an
-- anonymous proverb — and is not the same as "we have not looked it up yet".
CREATE TABLE IF NOT EXISTS authors (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    name        TEXT UNIQUE NOT NULL,          -- as displayed: 'Alan Watts'
    sort_name   TEXT NOT NULL DEFAULT '',      -- for alphabetical listing: 'Watts, Alan'
    born_year   INTEGER NOT NULL DEFAULT 0,    -- 0 = unknown; negative = BCE
    died_year   INTEGER NOT NULL DEFAULT 0,
    description TEXT NOT NULL DEFAULT '',      -- one line: who this person was
    url         TEXT NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_authors_sort ON authors(sort_name);

-- works: the book, talk, essay or recording a quote came out of. Separate from
-- the author because one author has many works and a work has one canonical
-- year and URL — storing those on every quote would mean correcting the
-- publication year in fifty rows.
CREATE TABLE IF NOT EXISTS works (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    title       TEXT NOT NULL,
    author_id   INTEGER NOT NULL DEFAULT 0,
    kind        TEXT NOT NULL DEFAULT 'book',  -- see kind.go for the vocabulary
    year        INTEGER NOT NULL DEFAULT 0,    -- first publication; 0 = unknown
    url         TEXT NOT NULL DEFAULT '',
    notes       TEXT NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL,
    UNIQUE(author_id, title)
);
CREATE INDEX IF NOT EXISTS idx_works_author ON works(author_id);

-- quotes: the passage itself. sig is the dedupe memory — the normalized text
-- hashed — so pasting the same passage twice updates one row instead of
-- growing a second copy that search then returns twice.
CREATE TABLE IF NOT EXISTS quotes (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    sig         TEXT UNIQUE NOT NULL,          -- sha256 of the normalized text
    "text"      TEXT NOT NULL,                 -- the passage, verbatim
    author_id   INTEGER NOT NULL DEFAULT 0,
    work_id     INTEGER NOT NULL DEFAULT 0,
    locator     TEXT NOT NULL DEFAULT '',      -- where in the work: 'ch. 2', 'p. 88', '14:20'
    note        TEXT NOT NULL DEFAULT '',      -- your own commentary, never the author's
    tags        TEXT NOT NULL DEFAULT '',      -- JSON array
    language    TEXT NOT NULL DEFAULT '',      -- BCP-47, set only when not English
    url         TEXT NOT NULL DEFAULT '',      -- where you read it, if not the work's own URL
    status      TEXT NOT NULL DEFAULT 'active',-- 'active' | 'archived'
    added_by    TEXT NOT NULL DEFAULT '',      -- who or what added it
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL,
    deleted_at  INTEGER NOT NULL DEFAULT 0     -- soft delete: 0 = live
);
CREATE INDEX IF NOT EXISTS idx_quotes_author  ON quotes(author_id);
CREATE INDEX IF NOT EXISTS idx_quotes_work    ON quotes(work_id);
CREATE INDEX IF NOT EXISTS idx_quotes_status  ON quotes(status, deleted_at);
CREATE INDEX IF NOT EXISTS idx_quotes_created ON quotes(created_at);

-- Full-text search over the passage AND the names attached to it, because
-- "that Watts line about waves" is the way a quote is actually looked for.
--
-- This is a CONTENT-CARRYING fts5 table, not an external-content one: two of
-- its columns (author_name, work_title) live in other tables, and an
-- external-content index can only mirror columns of a single content table.
-- The names in here are a search index, never a join key — the id columns above
-- remain the only way a quote points at its author or work.
--
-- Requires a driver built with FTS5 compiled in. See Open(): a build without it
-- fails here, at boot, with a message naming the build tag.
CREATE VIRTUAL TABLE IF NOT EXISTS quotes_fts USING fts5(
    "text", tags, note, author_name, work_title
);

-- The triggers are what keep the index true. Every write path is covered,
-- including renaming an author or retitling a work: without those last two, a
-- corrected name would stay searchable only under the wrong spelling.
--
-- Ordinary DELETE and INSERT statements, not the fts5 'delete' command. That
-- command exists for external-content and contentless tables, which cannot read
-- their own rows back. This index carries its own content, so it deletes by
-- rowid like any other table — sending it the 'delete' command instead fails at
-- write time with a bare "SQL logic error".
CREATE TRIGGER IF NOT EXISTS quotes_fts_after_insert AFTER INSERT ON quotes BEGIN
    INSERT INTO quotes_fts(rowid, "text", tags, note, author_name, work_title)
    VALUES (new.id, new."text", new.tags, new.note,
            COALESCE((SELECT name  FROM authors WHERE id = new.author_id), ''),
            COALESCE((SELECT title FROM works   WHERE id = new.work_id),   ''));
END;

CREATE TRIGGER IF NOT EXISTS quotes_fts_after_delete AFTER DELETE ON quotes BEGIN
    DELETE FROM quotes_fts WHERE rowid = old.id;
END;

CREATE TRIGGER IF NOT EXISTS quotes_fts_after_update AFTER UPDATE ON quotes BEGIN
    DELETE FROM quotes_fts WHERE rowid = old.id;
    INSERT INTO quotes_fts(rowid, "text", tags, note, author_name, work_title)
    VALUES (new.id, new."text", new.tags, new.note,
            COALESCE((SELECT name  FROM authors WHERE id = new.author_id), ''),
            COALESCE((SELECT title FROM works   WHERE id = new.work_id),   ''));
END;

CREATE TRIGGER IF NOT EXISTS authors_rename_reindexes_quotes
AFTER UPDATE OF name ON authors WHEN new.name <> old.name BEGIN
    DELETE FROM quotes_fts WHERE rowid IN (SELECT id FROM quotes WHERE author_id = old.id);
    INSERT INTO quotes_fts(rowid, "text", tags, note, author_name, work_title)
    SELECT q.id, q."text", q.tags, q.note, new.name,
           COALESCE((SELECT title FROM works WHERE id = q.work_id), '')
    FROM quotes q WHERE q.author_id = old.id;
END;

CREATE TRIGGER IF NOT EXISTS works_retitle_reindexes_quotes
AFTER UPDATE OF title ON works WHEN new.title <> old.title BEGIN
    DELETE FROM quotes_fts WHERE rowid IN (SELECT id FROM quotes WHERE work_id = old.id);
    INSERT INTO quotes_fts(rowid, "text", tags, note, author_name, work_title)
    SELECT q.id, q."text", q.tags, q.note,
           COALESCE((SELECT name FROM authors WHERE id = q.author_id), ''), new.title
    FROM quotes q WHERE q.work_id = old.id;
END;
