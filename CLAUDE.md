# About quote-store

## What it owns

`:8309`. Quotes worth keeping, split into the three things a quote is: the passage (`quotes`), who said it (`authors`) and the book, talk or essay it came out of (`works`). A quote points at its author and its work by id, so renaming an author moves every quote of theirs instead of orphaning them. Routes are rooted at `/`, not `/api`. `CONTRACT.md` is the route table.

## Where this prompt lives

These sections are stored in agent-store as a project prompt collection and rendered, with identical text, to `AGENTS.md` and `CLAUDE.md` at the root of this repo, so that whichever file a harness reads it gets the same thing. Edit them on dash `/files`, or edit either rendered file: the 15-minute scan carries the edit back into the sections and out to the other file. The host prompt keeps one row for this repo with only what an agent elsewhere needs.

# How it works

## Passages dedupe on a signature

A passage's `sig` is its text lowercased with punctuation and repeated whitespace removed (`Signature` in `store.go`), so the same passage pasted twice with different quote marks lands on one row. `POST /quotes` is therefore an **upsert**: 201 when it made a row, 200 with the stored row when the signature already existed. It resolves or creates the author and the work by name in the same call. `PATCH /quotes/{id}` that changes the text recomputes the signature — otherwise fixing a typo would leave the row matching its old text.

## Search covers the passage and the names

`GET /quotes?q=…` is an fts5 index over the passage, its tags and note, **and** the author and work names. Triggers in `schema.sql` keep it true on every write path: insert, update and delete of a quote, and also an author rename (`authors_rename_reindexes_quotes`) and a work retitle (`works_retitle_reindexes_quotes`). A new write path that changes any indexed text needs a trigger too, or search goes stale without an error.

## Deleting and restoring

`DELETE /quotes/{id}` is reversible and `POST /quotes/{id}/restore` undoes it. `?hard=true` purges the row and frees its signature, so the same passage can be added again as a new row. `DELETE` on an author or a work that anything still points at is refused rather than silently unattributing the quotes.

## Rendering a quote as text

`GET /quotes/random?format=text` renders one passage with its attribution, for a digest or a shell prompt. `GET /work-kinds` serves the kinds a work may have and the statuses a quote may have; read them from there rather than restating them in a caller.

# Access and operations

## Who may call it

No authentication. The unit sets `QUOTE_STORE_ADDR=:8309`, so it listens on every interface, not only on localhost. dash proxies it unchanged at `/api/quotes/*` (`dash/server/api_quotes.go`, target from `QUOTE_STORE_URL`) to back its **Quotes** page (top navbar → 📖 Quotes): the passages with the attribution the store joined, tag chips that are both the tag list and the filter, an author filter, a shuffle and a small composer. Unit `quote-store.service`, binary `~/bin/quote-store`.

# Working in this repo

## Build, test and deploy

Module `github.com/kayushkin/quote-store`, root package `quotestore`, server in `cmd/quote-store`. SQLite at `~/.config/quote-store/quote-store.db` (WAL, foreign keys on). The two variables it reads, `QUOTE_STORE_ADDR` and `QUOTE_STORE_DATA_DIR`, are declared once in `settings.go` with llm-bridge `servicesettings` (hence `replace ../llm-bridge` in `go.mod`, which makes `deploy-gate` check that tree too) and served read-only at `GET /settings`. A new variable is declared there or `TestEveryEnvironmentVariableTheServiceReadsIsDeclared` fails, and a set `QUOTE_STORE_` variable that nobody declared stops the service at boot; `deploy.sh` checks the running service's environment for one before it stops it. Declare nothing `Editable` while the service has no operator gate. ⚠️ **Build and test with `-tags sqlite_fts5`** — it is not optional: without it the binary starts and dies at the first write. `deploy.sh` sets the tag, runs the tests, and checks after the restart that full-text search answers. The Quotes page has eight Playwright specs in `dash/e2e/quotes.spec.ts`. Pushes to `github.com/kayushkin/quote-store` (public).
