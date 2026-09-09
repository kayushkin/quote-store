# quote-store

`:8309`. The canonical registry of quotes worth keeping: the passage itself
(`quotes`), who said it (`authors`), and the book, talk or essay it came out of
(`works`).

Part of the store family alongside event-store `:8308` and job-store `:8311`,
and the same shape as both: one record type per table, ids handed out here and
joined on everywhere else, routes rooted at `/`.

## Why a store and not a note

A quote has structure a free-text note cannot carry: an author who may be
renamed, a work with one publication year, a locator inside it, and a passage
that must not be stored twice because it arrived once with curly quotes. That is
what `authors`, `works` and the signature-based dedupe are for. Search covers
the passage, its tags and note, and the names attached to it, so "that Watts line
about waves" finds it.

## Run it

```bash
./deploy.sh          # test, build, install the unit, start it, smoke-check
make check           # fmt, vet, test, build
```

The `sqlite_fts5` build tag is mandatory: a binary built without it starts and
then fails at the first write with `no such module: fts5`. `Makefile` and
`deploy.sh` both carry it, and `Open()` names it if a binary from elsewhere shows
up.

Env: `QUOTE_STORE_ADDR` (default `:8309`), `QUOTE_STORE_DATA_DIR`
(default `~/.config/quote-store`). SQLite at `<data dir>/quote-store.db`, WAL.

## Use it

```bash
# add a quote — the author and the work are named, resolved to ids, created if new
curl -s -X POST http://localhost:8309/quotes \
  -H 'Content-Type: application/json' \
  -d '{"text":"…","author":"Alan Watts","work":"The Book","tags":["self"]}'

curl -s "http://localhost:8309/quotes?q=universe"       # full-text search
curl -s "http://localhost:8309/quotes?author_id=1"      # everything by one author
curl -s "http://localhost:8309/quotes/random?format=text"
curl -s http://localhost:8309/tags
```

`CONTRACT.md` is the route table and the field-by-field reference.

## See it

dash proxies this store at `/api/quotes/*` and puts it on the top navbar as
**📖 Quotes** (`dash.kayushkin.com/quotes`): the passages with the attribution
this store joined, tag chips that are also the filter, an author filter, a
shuffle, and a composer that sends the author and work as names for this store
to resolve. Its browser coverage is `dash/e2e/quotes.spec.ts`.

## License

MIT — see [LICENSE](LICENSE).
