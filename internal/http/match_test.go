package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/zaentrum/katalog-api/internal/store"
	"github.com/zaentrum/katalog-api/internal/store/storetest"
)

// matchesOf are the match of each title by id and of the series' episodes, as sent;
// "" where none is.
func matchesOf(t *testing.T, h http.Handler) map[string]string {
	t.Helper()
	out := map[string]string{}
	read := func(path string, into any) {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		if err := json.Unmarshal(w.Body.Bytes(), into); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"m1", "m2", "s1", "e1", "e2", "sn", "al"} {
		var it struct{ Match json.RawMessage }
		read("/items/"+id, &it)
		out[id] = string(it.Match)
	}
	for _, series := range []string{"s1", "sn"} {
		var eps struct {
			Items []struct {
				ID    string
				Match json.RawMessage
			}
		}
		read("/series/"+series+"/episodes", &eps)
		if len(eps.Items) != 1 {
			t.Fatalf("%s: %d episodes", series, len(eps.Items))
		}
		out["listed "+eps.Items[0].ID] = string(eps.Items[0].Match)
	}
	return out
}

// K.C52: a title says which match it has and what was answered to it last, an
// episode its series' match with its own answer, by id and in the series' list, and
// nothing of a catalog that keeps none or does not let this role read it.
func TestKC52ATitleSaysWhichMatchItHas(t *testing.T) {
	db := storetest.Open(t)
	db.Exec(t, `INSERT INTO com_nalet_katalog_items (id, type, title, parent_id, seasonnumber, episodenumber) VALUES
		('m1', 'movie', 'A Film', NULL, NULL, NULL), ('m2', 'movie', 'Another Film', NULL, NULL, NULL),
		('s1', 'series', 'A Show', NULL, NULL, NULL), ('sn', 'season', 'Season 1', 's1', 1, NULL),
		('e1', 'episode', 'Pilot', 's1', 1, 1), ('e2', 'episode', 'Second', 'sn', 1, 2), ('al', 'album', 'A Record', NULL, NULL, NULL)`)
	role, pool := db.Role(t)
	db.Exec(t, `GRANT SELECT ON ALL TABLES IN SCHEMA `+db.Schema+` TO `+role)
	hd := &ItemsHandler{Store: &store.Store{Pool: pool}}
	r := chi.NewRouter()
	r.Get("/items/{id}", hd.Get)
	r.Get("/series/{id}/episodes", hd.SeriesEpisodes)
	want := func(when string, wanted map[string]string) {
		t.Helper()
		for id, got := range matchesOf(t, r) {
			if got != wanted[id] {
				t.Errorf("%s: %s has %q, want %q", when, id, got, wanted[id])
			}
		}
	}
	want("before the tables", nil)
	db.Migrate094(t)
	want("before the grant", nil)
	db.Exec(t, `GRANT SELECT ON com_nalet_katalog_matches TO `+role)
	want("before the second grant", nil)
	db.Exec(t, `GRANT SELECT ON com_nalet_katalog_matchanswers TO `+role)

	of := func(owner, rest string) string { return `{"of":"` + owner + `",` + rest + `}` }
	const none = `"revision":0,"answered":null,"at":null`
	ofShow := of("s1", none)
	want("without a match", map[string]string{"m1": of("m1", none), "m2": of("m2", none), "s1": ofShow, "e1": ofShow, "e2": ofShow, "listed e1": ofShow, "listed e2": ofShow})

	db.Exec(t, `INSERT INTO com_nalet_katalog_matches (item_id, tmdbid, revision, described) VALUES
		('m1', '7', 3, NULL), ('m2', NULL, 2, '2026-01-02 03:04:05.123456+01'), ('s1', '8', 4, NULL)`)
	three, four := of("m1", `"revision":3,"answered":null,"at":null`), of("s1", `"revision":4,"answered":null,"at":null`)
	byHand := of("m2", `"revision":2,"answered":"corrected","at":"2026-01-02T02:04:05.123456Z"`)
	want("with a match", map[string]string{"m1": three, "m2": byHand, "s1": four, "e1": four, "e2": four, "listed e1": four, "listed e2": four})

	// An answer is of its title alone, and stands whatever files the title has
	// now; of an answer and a description by hand the later one is said.
	db.Exec(t, `INSERT INTO com_nalet_katalog_matchanswers (item_id, answer, answeredat, owner, revision, files) VALUES
		('m1', 'RIGHT', '2026-02-02 03:04:05+00', 'm1', 1, '["gone"]'), ('m2', 'RIGHT', '2026-01-01 00:00:00+00', 'm2', 1, '[]'),
		('e2', 'PART', '2026-02-03 03:04:05.5+00', 's1', 4, '[]')`)
	part := of("s1", `"revision":4,"answered":"checked","at":"2026-02-03T03:04:05.5Z"`)
	want("answered", map[string]string{"m1": of("m1", `"revision":3,"answered":"checked","at":"2026-02-02T03:04:05Z"`), "m2": byHand,
		"s1": four, "e1": four, "e2": part, "listed e1": four, "listed e2": part})
	db.Exec(t, `UPDATE com_nalet_katalog_matchanswers SET answeredat = '2026-03-01 00:00:00+00' WHERE item_id = 'm2'`)
	if got := matchesOf(t, r)["m2"]; got != of("m2", `"revision":2,"answered":"checked","at":"2026-03-01T00:00:00Z"`) {
		t.Errorf("answered after it was described by hand: %s", got)
	}
}

// K.C52: an episode under another series says that one's match, though the
// revision is the same, and one of no series that it has none.
func TestKC52AnEpisodeUnderAnotherSeriesSaysAnotherMatch(t *testing.T) {
	db := storetest.Open(t)
	db.Migrate094(t)
	db.Exec(t, `INSERT INTO com_nalet_katalog_items (id, type, title, parent_id, seasonnumber, episodenumber) VALUES
		('s1', 'series', 'A Show', NULL, NULL, NULL), ('s2', 'series', 'Another Show', NULL, NULL, NULL), ('e1', 'episode', 'Pilot', 's1', 1, 1)`)
	db.Exec(t, `INSERT INTO com_nalet_katalog_matches (item_id, tmdbid, revision) VALUES ('s1', '8', 1), ('s2', '9', 1)`)
	hd := &ItemsHandler{Store: &store.Store{Pool: db.Pool}}
	r := chi.NewRouter()
	r.Get("/items/{id}", hd.Get)
	for _, c := range []struct{ under, of, revision string }{{"'s1'", "s1", "1"}, {"'s2'", "s2", "1"}, {"NULL", "", "0"}} {
		db.Exec(t, `UPDATE com_nalet_katalog_items SET parent_id = `+c.under+` WHERE id = 'e1'`)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/items/e1", nil))
		var it struct{ Match json.RawMessage }
		if err := json.Unmarshal(w.Body.Bytes(), &it); err != nil {
			t.Fatal(err)
		}
		if want := `{"of":"` + c.of + `","revision":` + c.revision + `,"answered":null,"at":null}`; string(it.Match) != want {
			t.Errorf("under %s: %s, want %s", c.under, it.Match, want)
		}
	}
}

// K.C52: a list says none of it, and a search's match is still how the title
// matched the query.
func TestKC52AListSaysNoMatchOfATitle(t *testing.T) {
	db := storetest.Open(t)
	db.Migrate094(t)
	db.Exec(t, `INSERT INTO com_nalet_katalog_items (id, type, title, sorttitle) VALUES ('m1', 'movie', 'A Film', 'A Film')`)
	db.Exec(t, `INSERT INTO com_nalet_katalog_matches (item_id, tmdbid, revision) VALUES ('m1', '7', 3)`)
	hd := &ItemsHandler{Store: &store.Store{Pool: db.Pool}}
	r := chi.NewRouter()
	r.Get("/movies", hd.listByType("movie"))
	body, _ := get(t, r, "/movies", nil)
	items, _ := body["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("%v", body)
	}
	if m, sent := items[0].(map[string]any)["match"]; sent {
		t.Errorf("a list's title says %v", m)
	}
}
