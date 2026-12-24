package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/zaentrum/katalog-api/internal/auth"
	"github.com/zaentrum/katalog-api/internal/auth/authtest"
	"github.com/zaentrum/katalog-api/internal/config"
	"github.com/zaentrum/katalog-api/internal/store"
	"github.com/zaentrum/katalog-api/internal/store/storetest"
)

// The libraries a request is limited to are the ones in the bearer's claim and
// in every libraries parameter; a parameter that is no list of library ids
// names none; without either it is limited to none.
func TestTheViewersLibraries(t *testing.T) {
	for _, tc := range []struct {
		claim []string // nil: no claim
		query string
		want  string
	}{
		{nil, "", "every library"},
		{nil, "?other=kids", "every library"},
		{nil, "?q=a;b", "every library"},
		{nil, "?libraries=kids", "kids"},
		{nil, "?libraries=kids,shows", "kids shows"},
		{[]string{"kids", "shows"}, "", "kids shows"},
		{[]string{"kids"}, "?libraries=kids,shows", "kids"}, // a parameter never adds a library
		{[]string{"kids"}, "?libraries=shows", ""},
		{[]string{"kids", "shows"}, "?libraries=shows,films", "shows"},
		{[]string{}, "?libraries=shows", ""},
		{[]string{}, "", ""},
		{nil, "?libraries=kids,shows&libraries=shows,films", "shows"},
		{nil, "?libraries=kids&libraries=", ""},
		{nil, "?libraries=", ""},
		{nil, "?libraries", ""},
		{nil, "?libraries=,", ""},
		{nil, "?libraries=kids,", ""},
		{nil, "?libraries=Kids", ""},
		{nil, "?libraries=kids%20", ""},
		{nil, "?libraries=*", ""},
		{nil, "?libraries=kids;shows", ""}, // which net/url leaves out of the query
		{nil, "?libraries=%zz", ""},
		{[]string{"kids"}, "?libraries=null", ""},
	} {
		r := httptest.NewRequest(http.MethodGet, "/api/v1/movies", nil)
		r.URL.RawQuery = strings.TrimPrefix(tc.query, "?")
		if tc.claim != nil {
			r = r.WithContext(auth.WithLibraries(r.Context(), tc.claim))
		}
		got := "every library"
		if ids, limited := viewerLibraries(r); limited {
			got = strings.Join(ids, " ")
		}
		if got != tc.want {
			t.Errorf("claim %v, %q: %q, want %q", tc.claim, tc.query, got, tc.want)
		}
	}
}

// libraryCatalog is the service's router on a catalog of two movies libraries
// and two shows libraries, its bearer routes behind a verifier of the issuer
// it answers. The titles of films and shows are named Seen, those of kids and
// kids-shows Hidden, and so are the album, which is in no library, and an
// episode of the hidden show the catalog puts into shows; Ada Example plays in
// all of them, Bea Hidden in a hidden one alone, as only a hidden one has the
// genre Hidden. searched says the catalog has the search's indexes.
func libraryCatalog(t *testing.T, searched bool) (http.Handler, *authtest.Issuer) {
	t.Helper()
	db := storetest.Open(t)
	db.Migrate030(t)
	db.Migrate032(t)
	db.Migrate036(t)
	db.Migrate040(t)
	db.Migrate045(t)
	db.Migrate046(t)
	if searched {
		db.Migrate049(t)
	}
	db.Migrate061(t)
	db.Migrate070(t)
	db.Exec(t, `INSERT INTO com_nalet_katalog_items (id, type, title, sorttitle, parent_id, library_id, year, min_age, seasonnumber, episodenumber) VALUES
		('m-seen',    'movie',   'Example Seen',           'a', NULL,       'films',      2001, 6,    NULL, NULL),
		('m-seen-2',  'movie',   'Example Seen Again',     'b', NULL,       'films',      2002, 16,   NULL, NULL),
		('m-hidden',  'movie',   'Example Hidden',         'c', NULL,       'kids',       2003, 6,    NULL, NULL),
		('s-seen',    'series',  'Example Seen Show',      'd', NULL,       'shows',      2004, 6,    NULL, NULL),
		('e-seen',    'episode', 'Example Seen Part',      'e', 's-seen',   'shows',      2004, NULL, 1,    1),
		('s-hidden',  'series',  'Example Hidden Show',    'f', NULL,       'kids-shows', 2005, 6,    NULL, NULL),
		('e-hidden',  'episode', 'Example Hidden Part',    'g', 's-hidden', 'kids-shows', 2005, NULL, 1,    1),
		('e-hidden-2','episode', 'Example Hidden Stray',   'h', 's-hidden', 'shows',      2005, NULL, 1,    2),
		('al-hidden', 'album',   'Example Hidden Album',   'i', NULL,       NULL,         2006, 6,    NULL, NULL)`)
	db.Exec(t, `INSERT INTO com_nalet_katalog_people (id, name) VALUES ('ada', 'Ada Example'), ('bea', 'Bea Hidden Example')`)
	db.Exec(t, `INSERT INTO com_nalet_katalog_itempeople (id, item_id, person_id, role)
		SELECT 'c-' || id, id, 'ada', 'actor' FROM com_nalet_katalog_items`)
	db.Exec(t, `INSERT INTO com_nalet_katalog_itempeople (id, item_id, person_id, role) VALUES ('c-bea', 'm-hidden', 'bea', 'actor')`)
	db.Exec(t, `INSERT INTO com_nalet_katalog_genres (id, name) VALUES ('drama', 'Drama'), ('secret', 'Hidden Genre')`)
	db.Exec(t, `INSERT INTO com_nalet_katalog_itemgenres (id, item_id, genre_id)
		SELECT 'g-' || id, id, 'drama' FROM com_nalet_katalog_items`)
	db.Exec(t, `INSERT INTO com_nalet_katalog_itemgenres (id, item_id, genre_id) VALUES ('g-secret', 'm-hidden', 'secret')`)
	db.Exec(t, `INSERT INTO com_nalet_katalog_itemexternalids (id, item_id, source, externalid) VALUES ('x1', 'm-seen', 'tmdb', '4711')`)

	db.Exec(t, `INSERT INTO com_nalet_katalog_collections (id, name, description) VALUES
		('c-seen', 'Seen Set', 'Of films'), ('c-other', 'Hidden Set', 'Hidden text')`)
	db.Exec(t, `INSERT INTO com_nalet_katalog_collectionitems (collection_id, item_id, position) VALUES
		('c-seen', 'm-hidden', 1), ('c-seen', 'm-seen', 2), ('c-seen', 'm-seen-2', 3),
		('c-other', 'm-hidden', 1), ('c-other', 's-hidden', 2), ('c-other', 'm-seen', 3)`)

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

// listed is a request that answers with titles, or with what is known of
// them: someone without a limit is answered with holds, a person limited to
// films and shows with seen and nothing Hidden, one limited to no library
// with neither.
type listed struct {
	path, holds, seen string
	searched          bool   // it needs the search's indexes
	body              string // of a POST
}

// libraryRoutes are the routes of the service, each with what holds it to the
// libraries of its person, or why nothing does: every route needs a decision
// here (TestEveryRouteIsHeldToTheLibraries).
var libraryRoutes = map[string]struct {
	// open is why a person's libraries do not apply to the route.
	open string
	// noBearer is a route that takes the libraries as a parameter alone.
	noBearer bool
	// lists are requests of the route that answer with titles.
	lists []listed
	// hidden are the titles (the people) of other libraries the route, one of
	// {id}, answers as one there is not; served is one it serves.
	hidden []string
	served string
	// refused is a request of the route that is 403 for a limited person.
	refused string
}{
	"/metrics":                              {open: "says how the service runs, nothing of a title"},
	"GET /healthz":                          {open: "says what the service takes, nothing of a title"},
	"GET /api/v1/items/{id}/asset":          {open: "in-cluster, of no person: chino-stream asks it for a title chino-api let through"},
	"GET /api/v1/subtitles/{id}/asset":      {open: "in-cluster, of no person: chino-stream asks it, and chino-api for the title to hold the subtitle to"},
	"GET /api/v1/fonts/{id}/asset":          {open: "in-cluster, of no person: chino-stream asks it, and chino-api for the title to hold the font to"},
	"GET /api/v1/items/{id}/playback":       {open: "in-cluster, of no person: chino-stream asks it for a title chino-api let through"},
	"GET /api/v1/extras/{extraId}/playback": {open: "in-cluster, of no person: chino-stream asks it for an extra of a title chino-api let through"},
	"GET /api/v1/packaged-ids":              {open: "in-cluster, of no person: chino-stream asks it, and chino-api filters its list"},
	"GET /api/v1/visible": {noBearer: true, lists: []listed{
		{path: "?max_rating=18&ids=m-seen,m-hidden,e-hidden,e-hidden-2,al-hidden,s-hidden", holds: "m-hidden", seen: "m-seen"}}},
	"GET /api/v1/search": {lists: []listed{
		{path: "?q=example", holds: "Hidden", seen: "Seen"},
		{path: "?q=example&types=movie,series", holds: "Hidden", seen: "Seen"},
		{path: "?q=ex", holds: "Hidden", seen: "Seen"},
		{path: "?q=exampel", holds: "Hidden", seen: "Seen", searched: true},
		{path: "?q=bea&types=series", holds: "Bea", seen: "[]"}}},
	"GET /api/v1/items": {lists: []listed{
		{path: "", holds: "Hidden", seen: "Seen"},
		{path: "?q=example&sort=newest", holds: "Hidden", seen: "Seen"},
		{path: "?genre=Drama", holds: "Hidden", seen: "Seen"},
		{path: "?title_contains=example", holds: "Hidden", seen: "Seen"}}},
	"GET /api/v1/movies": {lists: []listed{
		{path: "", holds: "Hidden", seen: "Seen"},
		{path: "?q=example", holds: "Hidden", seen: "Seen"},
		{path: "?q=example&year_min=1990", holds: "Hidden", seen: "Seen", searched: true}}},
	"POST /api/v1/movies": {lists: []listed{
		{path: "", holds: "Hidden", seen: "Seen", body: `{"viewings":{"m-seen":1,"m-hidden":5}}`},
		{path: "?q=example", holds: "Hidden", seen: "Seen", body: `{"viewings":{}}`}}},
	"POST /api/v1/series": {lists: []listed{
		{path: "", holds: "Hidden", seen: "Seen", body: `{"viewings":{"e-hidden":5}}`}}},
	"GET /api/v1/series": {lists: []listed{
		{path: "", holds: "Hidden", seen: "Seen"},
		{path: "?q=example", holds: "Hidden", seen: "Seen"}}},
	"GET /api/v1/episodes": {lists: []listed{
		{path: "", holds: "Hidden", seen: "Seen"},
		{path: "?q=example", holds: "Hidden", seen: "Seen"}}},
	"GET /api/v1/albums": {lists: []listed{{path: "", holds: "Hidden", seen: `"total":0`}}},
	"GET /api/v1/genres": {lists: []listed{{path: "", holds: "Hidden Genre", seen: `["Drama"]`}}},
	"GET /api/v1/people": {lists: []listed{{path: "?q=example", holds: "Bea Hidden", seen: `"credits":4`}}},
	"GET /api/v1/people/{id}": {hidden: []string{"bea"}, served: "ada",
		lists: []listed{{path: "", holds: "Hidden", seen: "Seen"}}},
	"GET /api/v1/items/{id}": {hidden: []string{"m-hidden", "s-hidden", "e-hidden", "e-hidden-2", "al-hidden"}, served: "e-seen"},
	"GET /api/v1/items/{id}/segments": {hidden: []string{"m-hidden", "s-hidden", "e-hidden", "e-hidden-2"},
		served: "m-seen"},
	"GET /api/v1/items/{id}/similar": {hidden: []string{"m-hidden", "s-hidden", "e-hidden"}, served: "m-seen",
		lists: []listed{{path: "", holds: "Hidden", seen: "Seen Again"}}},
	"GET /api/v1/series/{id}/episodes": {hidden: []string{"s-hidden"}, served: "s-seen",
		lists: []listed{{path: "", holds: "Seen Part", seen: "Seen Part"}}},
	"GET /api/v1/collections": {lists: []listed{
		{path: "", holds: "Hidden Set", seen: `"name":"Seen Set","count":2,`}}},
	"GET /api/v1/collections/{id}": {hidden: []string{"c-other"}, served: "c-seen",
		lists: []listed{{path: "", holds: "Example Hidden", seen: `"count":2,`}}},
	"GET /api/v1/holdings": {refused: "?type=movie"},
}

// Every route the service has is held to a person's libraries, or says why
// not: a route without a line in libraryRoutes fails here. A person limited
// by their bearer, by a parameter, or by both, is answered nothing of a title
// of another library, and a request for one as a request for one there is not,
// byte for byte; a person of no library is answered nothing. Each answer that
// was held to the libraries says so in its header, and no other does.
func TestEveryRouteIsHeldToTheLibraries(t *testing.T) {
	type person struct {
		who    string
		claims map[string]any
		param  string // the query parameter, "" for none
	}
	var (
		seen    = "films,shows"
		all     = "films,shows,kids,kids-shows"
		claim   = func(ids string) map[string]any { return map[string]any{"libraries": strings.Split(ids, ",")} }
		limited = []person{
			{"by the bearer", claim(seen), ""},
			{"by the parameter", nil, "libraries=" + seen},
			{"by both", claim(seen), "libraries=" + seen},
			{"by the bearer, the parameter naming more", claim(seen), "libraries=" + all},
			{"by the parameter, the bearer naming more", claim(all), "libraries=" + seen},
		}
		nothing = []person{
			{"an empty claim", map[string]any{"libraries": []string{}}, ""},
			{"a claim that is no list", map[string]any{"libraries": "films"}, ""},
			{"an empty parameter", nil, "libraries="},
			{"a broken parameter", nil, "libraries=films;shows"},
			{"a claim and a parameter that share none", claim(seen), "libraries=kids"},
			{"a library there is not", claim("no-such-library"), ""},
		}
	)
	for _, searched := range []bool{true, false} {
		h, iss := libraryCatalog(t, searched)
		send := func(p person, method, path, body string) *httptest.ResponseRecorder {
			if p.param != "" {
				sep := "?"
				if strings.Contains(path, "?") {
					sep = "&"
				}
				path += sep + p.param
			}
			r := httptest.NewRequest(method, path, strings.NewReader(body))
			r.Header.Set("Authorization", "Bearer "+iss.Person(t, p.claims))
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			return w
		}
		ask := func(p person, path string) *httptest.ResponseRecorder { return send(p, http.MethodGet, path, "") }

		mounted := map[string]bool{}
		if err := chi.Walk(h.(chi.Routes), func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
			route = strings.ReplaceAll(route, "/*/", "/")
			if _, any := libraryRoutes[route]; !any { // a route of every method is named without one
				route = method + " " + route
			}
			mounted[route] = true
			if _, ok := libraryRoutes[route]; !ok {
				t.Errorf("%s has no line in libraryRoutes: hold it to its person's libraries, or say why it need not be", route)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}

		for route, d := range libraryRoutes {
			if !mounted[route] {
				t.Errorf("%s is in libraryRoutes and is no route of the service", route)
			}
			if held := d.lists != nil || d.hidden != nil || d.refused != ""; held == (d.open != "") {
				t.Errorf("%s needs a proof or a reason, one of them", route)
			}
			method, pattern, _ := strings.Cut(route, " ")
			at := func(id string) string { return strings.Replace(pattern, "{id}", id, 1) }

			for _, l := range d.lists {
				if l.searched && !searched {
					continue
				}
				path := at(d.served) + l.path
				if w := send(person{}, method, path, l.body); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), l.holds) || w.Header().Get(heldToHeader) != "" {
					t.Errorf("%s, no limit: %d %v %s, want %s, and no word of the libraries", path, w.Code, w.Header(), w.Body, l.holds)
				}
				for _, p := range limited {
					if d.noBearer && !strings.HasSuffix(p.param, seen) {
						continue
					}
					w := send(p, method, path, l.body)
					body := w.Body.String()
					if w.Code != http.StatusOK || !strings.Contains(body, l.seen) || strings.Contains(strings.ToLower(body), "hidden") {
						t.Errorf("%s, limited %s: %d %s, want %s and nothing hidden", path, p.who, w.Code, body, l.seen)
					}
					if w.Header().Get(heldToHeader) != heldToLibraries {
						t.Errorf("%s, limited %s: does not say it was held to the libraries", path, p.who)
					}
				}
				for _, p := range nothing {
					if d.noBearer && (p.param == "" || p.claims != nil) {
						continue
					}
					w := send(p, method, path, l.body)
					if body := w.Body.String(); w.Code != http.StatusOK && w.Code != http.StatusNotFound || strings.Contains(body, `"id"`) ||
						strings.Contains(body, "-seen") || strings.Contains(body, "-hidden") || strings.Contains(body, "Drama") {
						t.Errorf("%s, %s: %d %s, want nothing", path, p.who, w.Code, body)
					}
				}
			}

			for _, id := range d.hidden {
				if w := ask(person{}, at(id)); w.Code != http.StatusOK {
					t.Errorf("%s, no limit: %d, want it", at(id), w.Code)
				}
				for _, p := range append(append([]person{}, limited...), nothing...) {
					there, none := ask(p, at(id)), ask(p, at("no-such-id"))
					if none.Code != http.StatusNotFound || there.Code != none.Code || there.Body.String() != none.Body.String() ||
						!reflect.DeepEqual(there.Header(), none.Header()) {
						t.Errorf("%s, %s: %d %q %v, want it as an id there is not: %d %q %v", at(id), p.who,
							there.Code, there.Body, there.Header(), none.Code, none.Body, none.Header())
					}
				}
			}
			if d.served != "" {
				for _, p := range limited {
					if w := ask(p, at(d.served)); w.Code != http.StatusOK {
						t.Errorf("%s, limited %s: %d %s, want it", at(d.served), p.who, w.Code, w.Body)
					}
				}
			}

			if d.refused != "" {
				if w := ask(person{}, at("")+d.refused); w.Code != http.StatusOK {
					t.Errorf("%s, no limit: %d %s", at("")+d.refused, w.Code, w.Body)
				}
				for _, p := range append(append([]person{}, limited...), nothing...) {
					if w := ask(p, at("")+d.refused); w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "Example") {
						t.Errorf("%s, %s: %d %s, want 403", at("")+d.refused, p.who, w.Code, w.Body)
					}
				}
			}
		}
	}
}

// /visible takes a cap, libraries or both, and with both a title has to be
// allowed by each; the totals and the credits count what both allow.
func TestTheCapAndTheLibrariesTogether(t *testing.T) {
	h, iss := libraryCatalog(t, true)
	for _, tc := range []struct{ path, want string }{
		{"/api/v1/visible?ids=m-seen,m-seen-2,m-hidden&libraries=films", `{"ids":["m-seen","m-seen-2"]}`},
		{"/api/v1/visible?ids=m-seen,m-seen-2,m-hidden&libraries=films&max_rating=12", `{"ids":["m-seen"]}`},
		{"/api/v1/visible?ids=m-seen,m-seen-2,m-hidden&libraries=&max_rating=12", `{"ids":[]}`},
		{"/api/v1/visible?ids=m-seen,m-seen-2,m-hidden&max_rating=12", `{"ids":["m-seen","m-hidden"]}`},
		{"/api/v1/movies?libraries=films&max_rating=12", `"total":1,`},
		{"/api/v1/movies?libraries=films", `"total":2,`},
		{"/api/v1/movies?libraries=films&q=example", `"total":2,`},
		{"/api/v1/items?libraries=films,shows&max_rating=12", `"total":3,`},
		{"/api/v1/people?q=ada&libraries=films,shows", `"credits":4,`},
		{"/api/v1/search?q=ada&libraries=films,shows&max_rating=12", `"credits":3,`},
	} {
		r := httptest.NewRequest(http.MethodGet, tc.path, nil)
		r.Header.Set("Authorization", "Bearer "+iss.Person(t, nil))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), tc.want) {
			t.Errorf("%s: %d %s, want %s", tc.path, w.Code, w.Body, tc.want)
		}
	}
}
