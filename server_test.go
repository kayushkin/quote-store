package quotestore

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	RegisterHandlers(mux, newTestStore(t))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func do(t *testing.T, srv *httptest.Server, method, path string, body any) (int, []byte) {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, srv.URL+path, reader)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer resp.Body.Close()
	buf := new(bytes.Buffer)
	if _, err := buf.ReadFrom(resp.Body); err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp.StatusCode, buf.Bytes()
}

func TestPostQuoteCreatesThenDeduplicates(t *testing.T) {
	srv := newTestServer(t)
	payload := map[string]any{
		"text":   wattsQuote,
		"author": "Alan Watts",
		"work":   "The Book: On the Taboo Against Knowing Who You Are",
		"tags":   []string{"self"},
	}
	status, body := do(t, srv, "POST", "/quotes", payload)
	if status != http.StatusCreated {
		t.Fatalf("first POST = %d: %s", status, body)
	}
	var first Quote
	if err := json.Unmarshal(body, &first); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if first.AuthorID == 0 || first.WorkID == 0 {
		t.Fatalf("author_id = %d, work_id = %d, want both resolved", first.AuthorID, first.WorkID)
	}

	status, body = do(t, srv, "POST", "/quotes", payload)
	if status != http.StatusOK {
		t.Fatalf("second POST = %d (want 200, the same quote again): %s", status, body)
	}
	status, body = do(t, srv, "GET", "/quotes", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /quotes = %d", status)
	}
	var list struct {
		Quotes []Quote `json:"quotes"`
		Total  int     `json:"total"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if list.Total != 1 || len(list.Quotes) != 1 {
		t.Fatalf("total = %d, len = %d, want 1 and 1", list.Total, len(list.Quotes))
	}
}

func TestTextFormatRendersTheAttribution(t *testing.T) {
	srv := newTestServer(t)
	status, body := do(t, srv, "POST", "/quotes", map[string]any{
		"text":    "As the ocean waves, the universe peoples.",
		"author":  "Alan Watts",
		"work":    "The Book",
		"locator": "ch. 1",
	})
	if status != http.StatusCreated {
		t.Fatalf("POST = %d: %s", status, body)
	}
	var q Quote
	if err := json.Unmarshal(body, &q); err != nil {
		t.Fatalf("decode: %v", err)
	}
	// The year belongs to the work, so setting it there shows up in every
	// quote's rendered attribution without touching the quotes.
	if status, body := do(t, srv, "PATCH", "/works/"+itoa(q.WorkID), map[string]any{"year": 1966}); status != http.StatusOK {
		t.Fatalf("PATCH work = %d: %s", status, body)
	}
	status, body = do(t, srv, "GET", "/quotes/"+itoa(q.ID)+"?format=text", nil)
	if status != http.StatusOK {
		t.Fatalf("GET text = %d: %s", status, body)
	}
	want := "— Alan Watts, The Book (1966), ch. 1"
	if !strings.Contains(string(body), want) {
		t.Fatalf("rendered text does not contain %q:\n%s", want, body)
	}
}

func TestBadInputIsFourHundredAndMissingRowIsFourOhFour(t *testing.T) {
	srv := newTestServer(t)
	if status, body := do(t, srv, "POST", "/quotes", map[string]any{"text": "  "}); status != http.StatusBadRequest {
		t.Fatalf("empty text = %d (want 400): %s", status, body)
	}
	if status, body := do(t, srv, "POST", "/quotes", map[string]any{"text": "A passage.", "status": "sideways"}); status != http.StatusBadRequest {
		t.Fatalf("unknown status = %d (want 400): %s", status, body)
	}
	if status, _ := do(t, srv, "GET", "/quotes/9999", nil); status != http.StatusNotFound {
		t.Fatalf("missing quote = %d, want 404", status)
	}
	if status, body := do(t, srv, "POST", "/works", map[string]any{"title": "X", "kind": "hieroglyph"}); status != http.StatusBadRequest {
		t.Fatalf("unknown work kind = %d (want 400): %s", status, body)
	}
}

func TestDeletingAnAuthorWithQuotesIsAConflict(t *testing.T) {
	srv := newTestServer(t)
	status, body := do(t, srv, "POST", "/quotes", map[string]any{"text": wattsQuote, "author": "Alan Watts"})
	if status != http.StatusCreated {
		t.Fatalf("setup POST /quotes = %d (want 201): %s", status, body)
	}
	var q Quote
	if err := json.Unmarshal(body, &q); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if status, body := do(t, srv, "DELETE", "/authors/"+itoa(q.AuthorID), nil); status != http.StatusConflict {
		t.Fatalf("DELETE author = %d (want 409): %s", status, body)
	}
}

func TestRandomIsNotReadAsAnID(t *testing.T) {
	srv := newTestServer(t)
	if status, _ := do(t, srv, "GET", "/quotes/random", nil); status != http.StatusNotFound {
		// An empty store has nothing to return, and that is a 404 from
		// RandomQuote — not a 404 from looking up a quote with id 0.
		t.Fatalf("GET /quotes/random on an empty store = %d, want 404", status)
	}
	if status, body := do(t, srv, "POST", "/quotes", map[string]any{"text": wattsQuote, "author": "Alan Watts"}); status != http.StatusCreated {
		t.Fatalf("setup POST /quotes = %d (want 201): %s", status, body)
	}
	status, body := do(t, srv, "GET", "/quotes/random", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /quotes/random = %d: %s", status, body)
	}
	var q Quote
	if err := json.Unmarshal(body, &q); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if q.Text != wattsQuote {
		t.Fatalf("random returned %q", q.Text)
	}
}

func TestDeleteIsReversibleAndHardDeleteIsNot(t *testing.T) {
	srv := newTestServer(t)
	status, body := do(t, srv, "POST", "/quotes", map[string]any{"text": wattsQuote})
	if status != http.StatusCreated {
		t.Fatalf("setup POST /quotes = %d (want 201): %s", status, body)
	}
	var q Quote
	if err := json.Unmarshal(body, &q); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if status, _ := do(t, srv, "DELETE", "/quotes/"+itoa(q.ID), nil); status != http.StatusOK {
		t.Fatalf("DELETE = %d", status)
	}
	if status, body := do(t, srv, "POST", "/quotes/"+itoa(q.ID)+"/restore", nil); status != http.StatusOK {
		t.Fatalf("restore = %d: %s", status, body)
	}
	if status, _ := do(t, srv, "DELETE", "/quotes/"+itoa(q.ID)+"?hard=true", nil); status != http.StatusOK {
		t.Fatalf("hard DELETE = %d", status)
	}
	if status, _ := do(t, srv, "GET", "/quotes/"+itoa(q.ID), nil); status != http.StatusNotFound {
		t.Fatalf("after a hard delete the row is still readable")
	}
}

func TestWorkKindsAreServedNotInferred(t *testing.T) {
	srv := newTestServer(t)
	status, body := do(t, srv, "GET", "/work-kinds", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /work-kinds = %d", status)
	}
	var got struct {
		WorkKinds     []string `json:"work_kinds"`
		QuoteStatuses []string `json:"quote_statuses"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	// Served from the vocabulary, so an empty store still answers with all of it.
	if len(got.WorkKinds) != len(WorkKinds) || len(got.QuoteStatuses) != len(QuoteStatuses) {
		t.Fatalf("work_kinds = %v, quote_statuses = %v", got.WorkKinds, got.QuoteStatuses)
	}
}

func itoa(id int64) string { return strconv.FormatInt(id, 10) }
