package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/zaentrum/katalog-api/internal/auth"
	"github.com/zaentrum/katalog-api/internal/auth/authtest"
	"github.com/zaentrum/katalog-api/internal/config"
	"github.com/zaentrum/katalog-api/internal/store"
	"github.com/zaentrum/katalog-api/internal/store/storetest"
)

// collectionCatalog is the service's router on a catalog of films, kids'
// films and shows, and the collections of them the tests of L.C14 ask for.
// Every collection's name and description hold the word of its id in capitals.
func collectionCatalog(t *testing.T) (http.Handler, *authtest.Issuer) {
	t.Helper()
	db := storetest.Open(t)
	db.Migrate030(t)
	db.Migrate032(t)
	db.Migrate036(t)
	db.Migrate045(t)
	db.Migrate046(t)
	db.Migrate049(t)
	db.Migrate061(t)
	db.Migrate070(t)
	db.Exec(t, `INSERT INTO com_nalet_katalog_items (id, type, title, sorttitle, library_id, min_age) VALUES
		('f6',  'movie',  'Film Six',      'a', 'films', 6),    ('f16', 'movie',  'Film Sixteen', 'b', 'films', 16),
		('fu',  'movie',  'Film Unrated',  'c', 'films', NULL), ('k0',  'movie',  'Kids Zero',    'd', 'kids',  0),
		('s6',  'series', 'Show Six',      'e', 'shows', 6),    ('s16', 'series', 'Show Sixteen', 'f', 'shows', 16),
		('g1',  'movie',  'Many One',      'g', 'films', 6),    ('g2',  'movie',  'Many Two',     'h', 'films', 6),
		('g3',  'movie',  'Many Three',    'i', 'films', 16),   ('x',   'movie',  'No Library',   'j', NULL,    6)`)
	db.Exec(t, `INSERT INTO com_nalet_katalog_collections (id, name, description)
		SELECT id, 'Set ' || upper(id), 'Text of ' || upper(id)
		FROM unnest(ARRAY['empty', 'single', 'pair', 'grown', 'mixed', 'many']) AS id`)
	db.Exec(t, `INSERT INTO com_nalet_katalog_collectionitems (collection_id, item_id, position)
		SELECT c, id, place * 10 FROM (VALUES
			('single', ARRAY['f6']),
			('pair',   ARRAY['k0', 'f6']),
			('grown',  ARRAY['f16', 's16', 'fu', 'f6']),
			('mixed',  ARRAY['s6', 'x', 'f16', 'k0', 'f6']),
			('many',   ARRAY['g3', 'g2', 's6', 'k0', 'g1', 'f6', 'f16', 'fu'])) AS v(c, ids),
			unnest(ids) WITH ORDINALITY AS u(id, place)`)
	db.Exec(t, `INSERT INTO com_nalet_katalog_collectionartwork (collection_id, kind, contenttype, bytes)
		SELECT id, 'poster', 'image/png', 'x' FROM com_nalet_katalog_collections`)

	iss := authtest.NewIssuer(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	verifier, err := auth.NewVerifier(ctx, iss.URL, "chino")
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewRouter(config.Config{}, &store.Store{Pool: db.Pool}, verifier)
	if err != nil {
		t.Fatal(err)
	}
	return h, iss
}

// Each person is given the collections they may be served two or more titles
// of, with those titles, their count and their places, on every route that says
// a word of a collection; any other is as one there is not, byte for byte, and
// no answer names it. All of them ask one server, twice over and in both
// orders, so an answer kept for one would reach another.
func TestLC14WhoIsGivenWhichCollection(t *testing.T) {
	h, iss := collectionCatalog(t)
	all := map[string]string{"pair": "k0 f6", "grown": "f16 s16 fu f6", "mixed": "s6 x f16 k0 f6", "many": "g3 g2 s6 k0 g1 f6 f16 fu"}
	people := []struct {
		who    string
		claims map[string]any
		param  string
		given  map[string]string // collection → its titles for them, in its order
	}{
		{"every library", nil, "", all},
		{"an admin", map[string]any{"realm_access": map[string]any{"roles": []string{"zaentrum-admin"}}}, "", all},
		{"an admin with an age limit", map[string]any{"max_rating": 6, "realm_access": map[string]any{"roles": []string{"zaentrum-admin"}}}, "",
			map[string]string{"pair": "k0 f6", "mixed": "s6 x k0 f6", "many": "g2 s6 k0 g1 f6"}},
		{"films", map[string]any{"libraries": []string{"films"}}, "",
			map[string]string{"grown": "f16 fu f6", "mixed": "f16 f6", "many": "g3 g2 g1 f6 f16 fu"}},
		{"films, by the parameter", nil, "libraries=films",
			map[string]string{"grown": "f16 fu f6", "mixed": "f16 f6", "many": "g3 g2 g1 f6 f16 fu"}},
		{"kids and shows", map[string]any{"libraries": []string{"kids", "shows"}}, "",
			map[string]string{"mixed": "s6 k0", "many": "s6 k0"}},
		{"kids", map[string]any{"libraries": []string{"kids"}}, "", nil},
		{"no library", map[string]any{"libraries": []string{}}, "", nil},
		{"a claim and a parameter that share none", map[string]any{"libraries": []string{"films"}}, "libraries=kids", nil},
		{"an age limit", map[string]any{"max_rating": 12}, "",
			map[string]string{"pair": "k0 f6", "mixed": "s6 x k0 f6", "many": "g2 s6 k0 g1 f6"}},
		{"an age limit, by the parameter", nil, "max_rating=12",
			map[string]string{"pair": "k0 f6", "mixed": "s6 x k0 f6", "many": "g2 s6 k0 g1 f6"}},
		{"the strictest age limit", map[string]any{"max_rating": 0}, "", nil},
		{"films and an age limit", map[string]any{"libraries": []string{"films"}, "max_rating": 12}, "",
			map[string]string{"many": "g2 g1 f6"}},
	}
	ids := []string{"empty", "single", "pair", "grown", "mixed", "many"}
	titles := []string{"f6", "f16", "fu", "k0", "s6", "s16", "g1", "g2", "g3", "x"}

	round := func() {
		for _, p := range people {
			ask := func(path string) *httptest.ResponseRecorder {
				if p.param != "" {
					sep := "?"
					if strings.Contains(path, "?") {
						sep = "&"
					}
					path += sep + p.param
				}
				r := httptest.NewRequest(http.MethodGet, path, nil)
				r.Header.Set("Authorization", "Bearer "+iss.Person(t, p.claims))
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				for id := range all {
					if _, ok := p.given[id]; !ok && strings.Contains(w.Body.String(), strings.ToUpper(id)) {
						t.Errorf("%s, %s: names the collection %s: %s", p.who, path, id, w.Body)
					}
				}
				for _, name := range []string{"ETag", "Last-Modified", "Cache-Control", "Expires", "Age"} {
					if v := w.Header().Get(name); v != "" {
						t.Errorf("%s, %s: %s %q, want nothing a cache could keep the answer by", p.who, path, name, v)
					}
				}
				return w
			}

			var want []map[string]any
			for _, id := range []string{"grown", "many", "mixed", "pair"} { // by name
				if held, ok := p.given[id]; ok {
					want = append(want, map[string]any{"id": id, "name": "Set " + strings.ToUpper(id),
						"count": float64(len(strings.Fields(held))), "has_poster": true, "has_backdrop": false})
				}
			}
			var list struct {
				Collections []map[string]any
				Total       int
			}
			w := ask("/api/v1/collections")
			if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || w.Code != http.StatusOK || list.Collections == nil {
				t.Fatalf("%s: %d %s (%v)", p.who, w.Code, w.Body, err)
			}
			if list.Total != len(want) || !slices.EqualFunc(list.Collections, want, func(a, b map[string]any) bool { return reflect.DeepEqual(a, b) }) {
				t.Errorf("%s: the collections %s, want %v", p.who, w.Body, want)
			}

			none := ask("/api/v1/collections/no-such-id")
			if none.Code != http.StatusNotFound {
				t.Errorf("%s: no such collection: %d", p.who, none.Code)
			}
			for _, id := range ids {
				w := ask("/api/v1/collections/" + id)
				held, ok := p.given[id]
				if !ok {
					if w.Code != none.Code || w.Body.String() != none.Body.String() || !reflect.DeepEqual(w.Header(), none.Header()) {
						t.Errorf("%s, %s: %d %q %v, want it as an id there is not", p.who, id, w.Code, w.Body, w.Header())
					}
					continue
				}
				var c struct {
					Name, Description string
					Count             int
					Items             []store.Item
				}
				if err := json.Unmarshal(w.Body.Bytes(), &c); err != nil {
					t.Fatalf("%s, %s: %d %s", p.who, id, w.Code, w.Body)
				}
				var got []string
				for _, it := range c.Items {
					got = append(got, it.ID)
				}
				if strings.Join(got, " ") != held || c.Count != len(got) || c.Description != "Text of "+strings.ToUpper(id) {
					t.Errorf("%s, %s: %s, want the titles %s", p.who, id, w.Body, held)
				}
			}

			for _, title := range titles {
				w := ask("/api/v1/items/" + title + "?include=collections")
				if w.Code == http.StatusNotFound {
					for id, held := range p.given {
						if slices.Contains(strings.Fields(held), title) {
							t.Errorf("%s: %s of %s is not served", p.who, title, id)
						}
					}
					continue
				}
				var want []store.ItemCollection
				for _, id := range []string{"grown", "many", "mixed", "pair"} {
					held := strings.Fields(p.given[id])
					if at := slices.Index(held, title); at >= 0 {
						want = append(want, store.ItemCollection{ID: id, Name: "Set " + strings.ToUpper(id), Count: len(held), Position: at + 1})
					}
				}
				var it store.Item
				if err := json.Unmarshal(w.Body.Bytes(), &it); err != nil || !reflect.DeepEqual(it.Collections, want) {
					t.Errorf("%s: %s is in %+v, want %+v", p.who, title, it.Collections, want)
				}
				if strings.Contains(ask("/api/v1/items/"+title).Body.String(), `"collections"`) {
					t.Errorf("%s: %s names its collections unasked", p.who, title)
				}
			}

			// What else reads the catalog names no collection that is not given.
			for _, path := range []string{"/api/v1/search?q=set", "/api/v1/items?q=set", "/api/v1/items", "/api/v1/genres", "/api/v1/people?q=set"} {
				if w := ask(path); w.Code != http.StatusOK {
					t.Errorf("%s, %s: %d", p.who, path, w.Code)
				}
			}
		}
	}
	round()
	slices.Reverse(people)
	round()

	// Without an account, and with an unreadable one, nothing is answered.
	for _, header := range []string{"", "Bearer nonsense"} {
		for _, path := range []string{"/api/v1/collections", "/api/v1/collections/pair", "/api/v1/collections/no-such-id", "/api/v1/items/f6?include=collections"} {
			r := httptest.NewRequest(http.MethodGet, path, nil)
			if header != "" {
				r.Header.Set("Authorization", header)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != http.StatusUnauthorized || strings.Contains(w.Body.String(), "Set") {
				t.Errorf("%s with %q: %d %s, want 401", path, header, w.Code, w.Body)
			}
		}
	}
}

// A page is a list's: 50 when no limit from 1 to 200 is asked, and total counts
// every collection the person is given, past the last page too. An id no text
// can hold is no collection's.
func TestLC14PagesOfCollections(t *testing.T) {
	h, iss := collectionCatalog(t)
	bearer := "Bearer " + iss.Person(t, nil)
	ask := func(path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Header.Set("Authorization", bearer)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for _, tc := range []struct {
		query         string
		ids           string
		limit, offset int
	}{
		{"", "grown many mixed pair", 50, 0},
		{"?limit=2", "grown many", 2, 0},
		{"?limit=2&offset=1", "many mixed", 2, 1},
		{"?limit=200&offset=3", "pair", 200, 3},
		{"?offset=4", "", 50, 4},
		{"?limit=201", "grown many mixed pair", 50, 0},
		{"?limit=0&offset=-1", "grown many mixed pair", 50, 0},
		{"?limit=many&offset=few", "grown many mixed pair", 50, 0},
	} {
		var res store.CollectionList
		w := ask("/api/v1/collections" + tc.query)
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
			t.Fatalf("%s: %d %s", tc.query, w.Code, w.Body)
		}
		var ids []string
		for _, c := range res.Collections {
			ids = append(ids, c.ID)
		}
		if strings.Join(ids, " ") != tc.ids || res.Total != 4 || res.Limit != tc.limit || res.Offset != tc.offset || res.Collections == nil {
			t.Errorf("%q: %s, want %s, %s from %s of 4", tc.query, w.Body, tc.ids, strconv.Itoa(tc.limit), strconv.Itoa(tc.offset))
		}
	}
	for _, id := range []string{"%00", "pair%00", "%ff"} {
		if w := ask("/api/v1/collections/" + id); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d %s, want 404", id, w.Code, w.Body)
		}
	}
}
