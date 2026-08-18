package quotestore

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// RegisterHandlers wires all routes onto the mux. Routes are rooted at /, the
// same as event-store and job-store; dash is what puts them under a prefix.
func RegisterHandlers(mux *http.ServeMux, s *Store) {
	h := &handler{s: s}
	mux.HandleFunc("GET /health", h.health)
	mux.HandleFunc("GET /work-kinds", h.listWorkKinds)
	mux.HandleFunc("GET /tags", h.listTags)

	// /quotes/random is registered alongside /quotes/{id}; net/http prefers the
	// literal segment, so "random" is never read as an id.
	mux.HandleFunc("GET /quotes", h.listQuotes)
	mux.HandleFunc("POST /quotes", h.upsertQuote)
	mux.HandleFunc("GET /quotes/random", h.randomQuote)
	mux.HandleFunc("GET /quotes/{id}", h.getQuote)
	mux.HandleFunc("PATCH /quotes/{id}", h.patchQuote)
	mux.HandleFunc("DELETE /quotes/{id}", h.deleteQuote)
	mux.HandleFunc("POST /quotes/{id}/restore", h.restoreQuote)

	mux.HandleFunc("GET /authors", h.listAuthors)
	mux.HandleFunc("POST /authors", h.upsertAuthor)
	mux.HandleFunc("GET /authors/{id}", h.getAuthor)
	mux.HandleFunc("PATCH /authors/{id}", h.patchAuthor)
	mux.HandleFunc("DELETE /authors/{id}", h.deleteAuthor)

	mux.HandleFunc("GET /works", h.listWorks)
	mux.HandleFunc("POST /works", h.upsertWork)
	mux.HandleFunc("GET /works/{id}", h.getWork)
	mux.HandleFunc("PATCH /works/{id}", h.patchWork)
	mux.HandleFunc("DELETE /works/{id}", h.deleteWork)
}

type handler struct{ s *Store }

func (h *handler) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// listWorkKinds serves the canonical vocabulary in display order, so a UI
// builds its filter from this rather than from the kinds the current rows
// happen to use.
func (h *handler) listWorkKinds(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"work_kinds": WorkKinds, "quote_statuses": QuoteStatuses})
}

func (h *handler) listTags(w http.ResponseWriter, r *http.Request) {
	tags, err := h.s.ListTags()
	if respondStoreError(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tags": tags})
}

// ---- quotes ----

func quoteFilterFrom(r *http.Request) QuoteFilter {
	q := r.URL.Query()
	return QuoteFilter{
		Query:          q.Get("q"),
		AuthorID:       atoi64(q.Get("author_id")),
		WorkID:         atoi64(q.Get("work_id")),
		Tag:            q.Get("tag"),
		Status:         q.Get("status"),
		Language:       q.Get("language"),
		Limit:          int(atoi64(q.Get("limit"))),
		Offset:         int(atoi64(q.Get("offset"))),
		IncludeDeleted: isTrue(q.Get("include_deleted")),
	}
}

func (h *handler) listQuotes(w http.ResponseWriter, r *http.Request) {
	f := quoteFilterFrom(r)
	quotes, err := h.s.ListQuotes(f)
	if respondStoreError(w, err) {
		return
	}
	// total ignores limit and offset, so a pager knows how far it can page.
	total, err := h.s.CountQuotes(f)
	if respondStoreError(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"quotes": quotes, "total": total})
}

func (h *handler) upsertQuote(w http.ResponseWriter, r *http.Request) {
	var q Quote
	if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
		writeErr(w, http.StatusBadRequest, "bad json: "+err.Error())
		return
	}
	got, created, err := h.s.UpsertQuote(&q)
	if respondStoreError(w, err) {
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, got)
}

func (h *handler) getQuote(w http.ResponseWriter, r *http.Request) {
	got, err := h.s.GetQuote(atoi64(r.PathValue("id")))
	if respondStoreError(w, err) {
		return
	}
	respondQuote(w, r, got)
}

// randomQuote picks one quote matching the same filters as a listing. With
// ?format=text it answers the quote and its attribution as plain text, which is
// what a digest or a shell prompt wants.
func (h *handler) randomQuote(w http.ResponseWriter, r *http.Request) {
	got, err := h.s.RandomQuote(quoteFilterFrom(r))
	if respondStoreError(w, err) {
		return
	}
	respondQuote(w, r, got)
}

func (h *handler) patchQuote(w http.ResponseWriter, r *http.Request) {
	var p QuotePatch
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeErr(w, http.StatusBadRequest, "bad json: "+err.Error())
		return
	}
	got, err := h.s.PatchQuote(atoi64(r.PathValue("id")), p)
	if respondStoreError(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, got)
}

// deleteQuote soft-deletes by default, so the row keeps its signature and can
// be restored. ?hard=true destroys it outright.
func (h *handler) deleteQuote(w http.ResponseWriter, r *http.Request) {
	id := atoi64(r.PathValue("id"))
	var err error
	if isTrue(r.URL.Query().Get("hard")) {
		err = h.s.PurgeQuote(id)
	} else {
		err = h.s.SoftDeleteQuote(id)
	}
	if respondStoreError(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (h *handler) restoreQuote(w http.ResponseWriter, r *http.Request) {
	got, err := h.s.RestoreQuote(atoi64(r.PathValue("id")))
	if respondStoreError(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, got)
}

// ---- authors ----

func (h *handler) listAuthors(w http.ResponseWriter, r *http.Request) {
	authors, err := h.s.ListAuthors(AuthorFilter{
		Query: r.URL.Query().Get("q"),
		Limit: int(atoi64(r.URL.Query().Get("limit"))),
	})
	if respondStoreError(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"authors": authors})
}

func (h *handler) upsertAuthor(w http.ResponseWriter, r *http.Request) {
	var a Author
	if err := json.NewDecoder(r.Body).Decode(&a); err != nil {
		writeErr(w, http.StatusBadRequest, "bad json: "+err.Error())
		return
	}
	got, created, err := h.s.UpsertAuthor(&a)
	if respondStoreError(w, err) {
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, got)
}

func (h *handler) getAuthor(w http.ResponseWriter, r *http.Request) {
	got, err := h.s.GetAuthor(atoi64(r.PathValue("id")))
	if respondStoreError(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, got)
}

func (h *handler) patchAuthor(w http.ResponseWriter, r *http.Request) {
	var p AuthorPatch
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeErr(w, http.StatusBadRequest, "bad json: "+err.Error())
		return
	}
	got, err := h.s.PatchAuthor(atoi64(r.PathValue("id")), p)
	if respondStoreError(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, got)
}

func (h *handler) deleteAuthor(w http.ResponseWriter, r *http.Request) {
	id := atoi64(r.PathValue("id"))
	if err := h.s.DeleteAuthor(id); respondStoreError(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

// ---- works ----

func (h *handler) listWorks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	works, err := h.s.ListWorks(WorkFilter{
		AuthorID: atoi64(q.Get("author_id")),
		Kind:     q.Get("kind"),
		Query:    q.Get("q"),
		Limit:    int(atoi64(q.Get("limit"))),
	})
	if respondStoreError(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"works": works})
}

func (h *handler) upsertWork(w http.ResponseWriter, r *http.Request) {
	var work Work
	if err := json.NewDecoder(r.Body).Decode(&work); err != nil {
		writeErr(w, http.StatusBadRequest, "bad json: "+err.Error())
		return
	}
	got, created, err := h.s.UpsertWork(&work)
	if respondStoreError(w, err) {
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, got)
}

func (h *handler) getWork(w http.ResponseWriter, r *http.Request) {
	got, err := h.s.GetWork(atoi64(r.PathValue("id")))
	if respondStoreError(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, got)
}

func (h *handler) patchWork(w http.ResponseWriter, r *http.Request) {
	var p WorkPatch
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeErr(w, http.StatusBadRequest, "bad json: "+err.Error())
		return
	}
	got, err := h.s.PatchWork(atoi64(r.PathValue("id")), p)
	if respondStoreError(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, got)
}

func (h *handler) deleteWork(w http.ResponseWriter, r *http.Request) {
	id := atoi64(r.PathValue("id"))
	if err := h.s.DeleteWork(id); respondStoreError(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

// ---- shared ----

// respondQuote answers JSON, or plain text when the caller asked for it. The
// text form is the one thing this service renders, and only at this edge: the
// stored row holds the passage and the ids, never a pre-joined display line.
func respondQuote(w http.ResponseWriter, r *http.Request, q *Quote) {
	if r.URL.Query().Get("format") != "text" {
		writeJSON(w, http.StatusOK, q)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, RenderText(q))
}

// RenderText lays out a quote and its attribution for a plain-text surface: the
// passage, then an em-dash line naming whichever of author, work, year and
// locator are known. Nothing unknown is guessed at or filled with a placeholder.
func RenderText(q *Quote) string {
	var b strings.Builder
	b.WriteString(q.Text)
	var parts []string
	if q.AuthorName != "" {
		parts = append(parts, q.AuthorName)
	}
	if q.WorkTitle != "" {
		title := q.WorkTitle
		if q.WorkYear != 0 {
			title = fmt.Sprintf("%s (%d)", title, q.WorkYear)
		}
		parts = append(parts, title)
	}
	if q.Locator != "" {
		parts = append(parts, q.Locator)
	}
	if len(parts) > 0 {
		b.WriteString("\n\n— " + strings.Join(parts, ", "))
	}
	b.WriteString("\n")
	return b.String()
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		// The status line is already sent, so this cannot become an error
		// response. Say it out loud rather than leaving a truncated body to be
		// read as a client-side parse bug.
		fmt.Printf("quote-store: encode response: %v\n", err)
	}
}

func writeErr(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

// respondStoreError maps a store error onto a status code and reports whether
// it handled the request. A validation error is the caller's fault (400), a
// missing row is 404, a still-referenced parent is 409, and anything else is
// this service's fault (500) and says so.
func respondStoreError(w http.ResponseWriter, err error) bool {
	if err == nil {
		return false
	}
	switch {
	case errors.Is(err, ErrNotFound):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, ErrStillReferenced):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, ErrInvalidQuote), errors.Is(err, ErrInvalidAuthor), errors.Is(err, ErrInvalidWork):
		writeErr(w, http.StatusBadRequest, err.Error())
	default:
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
	return true
}

func atoi64(raw string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func isTrue(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}
