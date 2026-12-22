package http

import (
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/zaentrum/katalog-api/internal/store"
	"github.com/zaentrum/katalog-api/internal/store/storetest"
)

// 6.C27: on the wire, an episode of a series' list says added_at as an
// RFC 3339 time in UTC, and omits it where the catalog holds no date.
func Test6C27AddedAtOnTheWire(t *testing.T) {
	db := storetest.Open(t)
	db.Exec(t, `INSERT INTO com_nalet_katalog_items (id, type, title, parent_id, seasonnumber, episodenumber, createdat) VALUES
		('s1', 'series', 'Harbour Nights', NULL, NULL, NULL, NULL),
		('e1', 'episode', 'One', 's1', 1, 1, '2026-11-05 18:30:00'),
		('e2', 'episode', 'Two', 's1', 1, 2, NULL)`)
	hd := &ItemsHandler{Store: &store.Store{Pool: db.Pool}}
	r := chi.NewRouter()
	r.Get("/series/{id}/episodes", hd.SeriesEpisodes)

	body, _ := get(t, r, "/series/s1/episodes", nil)
	items, _ := body["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("%v, want two episodes", body)
	}
	if got := items[0].(map[string]any)["added_at"]; got != "2026-11-05T18:30:00Z" {
		t.Errorf("e1: added_at %v", got)
	}
	if got, sent := items[1].(map[string]any)["added_at"]; sent {
		t.Errorf("e2: added_at %v, want none", got)
	}
}
