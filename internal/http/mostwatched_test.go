package http

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/zaentrum/katalog-api/internal/store"
	"github.com/zaentrum/katalog-api/internal/store/storetest"
)

// 5.C23: the POST ranks by the viewings of its body, with the filters of its
// query, says each number, 0 too, and takes no other body.
func Test5C23PostRanksByTheViewingsSent(t *testing.T) {
	db := storetest.Open(t)
	db.Exec(t, `INSERT INTO com_nalet_katalog_items (id, type, title, sorttitle, year) VALUES
		('a', 'movie', 'Anchor', 'Anchor', 1990), ('b', 'movie', 'Beacon', 'Beacon', 2000),
		('c', 'movie', 'Compass', 'Compass', 2000)`)
	hd := &ItemsHandler{Store: &store.Store{Pool: db.Pool}}
	r := chi.NewRouter()
	r.Post("/movies", hd.mostWatched("movie"))
	post := func(path, body string) (int, string) {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
		return w.Code, w.Body.String()
	}
	code, got := post("/movies?year_min=2000&limit=5&sort=title", `{"viewings":{"c":2,"a":5},"exclude":[]}`)
	c, b := strings.Index(got, `"id":"c"`), strings.Index(got, `"id":"b"`)
	if code != http.StatusOK || c < 0 || b < c || strings.Contains(got, `"id":"a"`) ||
		!strings.Contains(got, `"times_watched":2`) || !strings.Contains(got, `"times_watched":0`) ||
		!strings.Contains(got, `"total":2`) {
		t.Errorf("%d %s", code, got)
	}
	for _, body := range []string{"", "[]", `{"viewings":{"a":"x"}}`} {
		if code, got := post("/movies", body); code != http.StatusBadRequest {
			t.Errorf("%q: %d %s, want 400", body, code, got)
		}
	}
	// The last viewings, where sent, come back with how many were watched.
	code, got = post("/movies", `{"viewings":{"a":1},"viewed_at":{"a":"2020-01-02T10:00:00Z","\u0000":"2020-01-02T10:00:00Z"}}`)
	if code != http.StatusOK || !strings.Contains(got, `"last_viewed_at":"2020-01-02T`) || !strings.Contains(got, `"watched":1`) {
		t.Errorf("viewed_at: %d %s", code, got)
	}
	if code, got := post("/movies", `{"viewings":{"a":1},"viewed_at":{"a":"yesterday"}}`); code != http.StatusBadRequest {
		t.Errorf("viewed_at that is no time: %d %s, want 400", code, got)
	}
	// A NUL, which the database takes in no text, is no id.
	if code, got := post("/movies", `{"viewings":{"a\u0000":1},"exclude":["\u0000"]}`); code != http.StatusOK {
		t.Errorf("NUL: %d %s", code, got)
	}
}
