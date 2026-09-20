# quote-store — API contract

`:8309`. Quotes, the authors who said them, and the works they came from.

Module `github.com/kayushkin/quote-store`, root package `quotestore`, binary
`cmd/quote-store`. Env: `QUOTE_STORE_ADDR` (default `:8309`),
`QUOTE_STORE_DATA_DIR` (default `~/.config/quote-store`). SQLite at
`<data dir>/quote-store.db`, WAL, `?_foreign_keys=on`.

Routes are rooted at `/`, the same as event-store and job-store. All timestamps
are epoch seconds (`INTEGER`, 0 = unset). Tags are a JSON-encoded `TEXT` column
in SQLite and a real JSON array over HTTP.

---

## The three tables

### `authors` — who said it

| Field | Meaning |
|---|---|
| `id` | what everything else joins on |
| `name` | as displayed, unique: `Alan Watts` |
| `sort_name` | for alphabetical listing: `Watts, Alan`. Empty falls back to `name` |
| `born_year` / `died_year` | 0 = unknown, negative = BCE |
| `description` | one line: who this person was |
| `url` | |
| `quote_count` | **computed on read**, never stored |

### `works` — the book, talk or essay

| Field | Meaning |
|---|---|
| `id` | |
| `title` | unique per author |
| `author_id` | 0 = unattributed |
| `author` | display only on read; on write it names an author to resolve or create |
| `kind` | one of the vocabulary below |
| `year` | first publication, 0 = unknown |
| `url`, `notes` | |
| `quote_count` | computed on read |

### `quotes` — the passage

| Field | Meaning |
|---|---|
| `id` | |
| `sig` | dedupe key: the text lowercased with punctuation and repeated whitespace removed, sha256'd. Assigned here, never sent |
| `text` | the passage, verbatim |
| `author_id` / `work_id` | 0 = none |
| `author` / `work` | display on read (joined), resolve-or-create on write |
| `work_year` | joined on read, **ignored on write** — the year belongs to the work |
| `locator` | where in the work: `ch. 2`, `p. 88`, `14:20` |
| `note` | your commentary, never the author's |
| `tags` | JSON array, lowercased and de-duplicated on write |
| `language` | BCP-47, set only when the quote is not in English |
| `url` | where you read it, when that is not the work's own URL |
| `status` | `active` \| `archived` |
| `added_by` | who or what added it |
| `deleted_at` | soft delete: 0 = live |

**Names are an index, never a join.** `author` and `work` come back on every read
for display, and the id columns are the only thing that points anywhere. Renaming
an author moves every quote of theirs with it.

---

## Vocabularies

`GET /work-kinds` serves both, so no UI builds a filter from the values the
current rows happen to use.

- **work kinds**: `book`, `essay`, `article`, `talk`, `interview`, `poem`,
  `song`, `film`, `letter`, `post`, `other`. A synonym resolves (`lecture` →
  `talk`, `novel` → `book`); an empty kind is allowed; anything else is a 400
  naming the whole list.
- **quote statuses**: `active`, `archived`.

---

## Routes

| Method | Path | Notes |
|---|---|---|
| GET | `/health` | |
| GET | `/settings` | every environment variable the service reads, as llm-bridge `msg.ServiceSettings`: the value in force, its default and where it came from. Read-only: no setting is editable and `PUT /settings/{key}` is not mounted |
| GET | `/work-kinds` | the two vocabularies |
| GET | `/tags` | every tag on a live quote, with counts, most used first |
| GET | `/quotes` | `q`, `author_id`, `work_id`, `tag`, `status`, `language`, `limit`, `offset`, `include_deleted`. Returns `{quotes, total}`, where `total` ignores limit/offset |
| POST | `/quotes` | upsert by signature. **201** created, **200** the same passage again |
| GET | `/quotes/random` | same filters as the listing; `?format=text` for plain text |
| GET | `/quotes/{id}` | readable even when deleted; `?format=text` |
| PATCH | `/quotes/{id}` | partial; an omitted field is left alone. `{"author_id":0}` unattributes |
| DELETE | `/quotes/{id}` | soft by default; `?hard=true` purges the row and frees its signature |
| POST | `/quotes/{id}/restore` | undoes a soft delete |
| GET/POST | `/authors` | POST upserts by name |
| GET/PATCH/DELETE | `/authors/{id}` | DELETE is **409** while quotes or works still point at it |
| GET/POST | `/works` | `author_id`, `kind`, `q`, `limit`. POST upserts by (author, title) |
| GET/PATCH/DELETE | `/works/{id}` | DELETE is **409** while quotes still point at it |

`q` is an FTS5 `MATCH` expression over the passage, its tags, its note, the
author's name and the work's title. A malformed expression is a **400** naming
the query, not a 500.

Status codes: **400** the caller described the record wrongly, **404** no such
row, **409** something still points at it, **500** this service's fault.

---

## Search index

`quotes_fts` is a content-carrying fts5 table, not an external-content one: two
of its columns (`author_name`, `work_title`) live in other tables, and an
external-content index can only mirror one content table. Triggers keep it true
on every write path, including an author rename and a work retitle — without
those two, a corrected name would stay searchable only under the old spelling.
