package http

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/zaentrum/katalog-api/internal/store"
	"github.com/zaentrum/katalog-api/internal/store/storetest"
)

var askNames = http.Header{fileNames: {"1"}}

// volumes writes the lines katalog-manager writes of its volumes.
func volumes(t *testing.T, db *storetest.DB, places ...string) {
	t.Helper()
	db.Migrate083(t)
	for i := 0; i < len(places); i += 2 {
		db.Exec(t, `INSERT INTO com_nalet_katalog_volumes (name, place) VALUES ($1, $2)`, places[i], places[i+1])
	}
}

// Who asks for names is answered with every file by its volume and the path on
// it, wherever katalog-manager has its volumes, and the answer says so; the rest
// of it is as it was. Who does not is answered with the full paths.
func TestL_C38_FilesAreNamedForWhoAsks(t *testing.T) {
	for _, at := range []struct{ media, fast string }{
		{"/var/lib/katalog", "/var/lib/katalog-volumes/fast"},
		{"/srv/a", "/srv/b/deep"},
	} {
		db, h := aLibrary(t, at.media, at.fast)
		before := map[string]string{}
		for _, path := range fileRoutes {
			before[path] = whole(h, path, nil)
		}
		volumes(t, db, "media", at.media, "fast", at.fast)
		for _, path := range fileRoutes {
			if got := whole(h, path, nil); got != before[path] {
				t.Errorf("without the header, with 083:\n%s\nbefore\n%s", got, before[path])
			}
			want := strings.NewReplacer(at.fast+"/", "fast:/", at.media+"/", "media:/").Replace(before[path])
			want = strings.Replace(want, "charset=utf-8]]", "charset=utf-8] "+fileNames+":[1]]", 1)
			got := whole(h, path, askNames)
			if got != want || strings.Contains(got, at.media) || strings.Contains(got, at.fast) {
				t.Errorf("with the header:\n%s\nwant\n%s", got, want)
			}
			for _, value := range []string{"", "0", "true", "2"} {
				if got := whole(h, path, http.Header{fileNames: {value}}); got != before[path] {
					t.Errorf("%s: %q asks for names", path, value)
				}
			}
		}
	}
}

// logged is what was logged while do ran.
func logged(t *testing.T, do func()) string {
	t.Helper()
	var said bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&said, nil)))
	defer slog.SetDefault(before)
	do()
	return said.String()
}

// A table that goes while the service runs, as in a rollback, or a role that loses
// its right to it, costs no answer: the read is made once more without it, with
// full paths, and the names are back with the table. A read that fails so for
// another reason fails, after one more.
func TestL_C38_TheTableGoesWhileTheServiceRuns(t *testing.T) {
	db, h := aLibrary(t, "/srv/a", "/srv/b")
	volumes(t, db, "media", "/srv/a", "fast", "/srv/b")
	role, pool := db.Role(t)
	for _, table := range []string{"items", "itemversions", "playbackassets", "itemextras", "subtitleassets", "fontassets", "volumes"} {
		db.Exec(t, "GRANT SELECT ON com_nalet_katalog_"+table+" TO "+role)
	}
	full := map[string]string{}
	for _, path := range fileRoutes {
		full[path] = whole(h, path, nil)
	}
	for _, path := range fileRoutes { // each with a store that has met the table
		st, err := store.New(context.Background(), pool.Config().ConnString())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(st.Close)
		ro := router(t, st)
		names := whole(ro, path, askNames)
		if !strings.Contains(names, fileNames) {
			t.Fatalf("%s: %s", path, names)
		}
		for what, way := range map[string][2]string{
			"the right is taken": {"REVOKE SELECT ON com_nalet_katalog_volumes FROM " + role, "GRANT SELECT ON com_nalet_katalog_volumes TO " + role},
			"the table is gone": {"ALTER TABLE com_nalet_katalog_volumes RENAME TO volumes_away",
				"ALTER TABLE volumes_away RENAME TO com_nalet_katalog_volumes"},
		} {
			db.Exec(t, way[0])
			for range 2 {
				if got := whole(ro, path, askNames); got != full[path] {
					t.Errorf("%s, %s:\n%s\nwant\n%s", what, path, got, full[path])
				}
			}
			db.Exec(t, way[1])
			if got := whole(ro, path, askNames); got != names {
				t.Errorf("%s and is back, %s:\n%s\nwant\n%s", what, path, got, names)
			}
		}
	}

	reads := 0
	w := httptest.NewRecorder()
	answerFile(w, httptest.NewRequest(http.MethodGet, "/", nil), "a read", func(context.Context) (store.Asset, error) {
		reads++
		return store.Asset{}, fmt.Errorf("read: %w", &pgconn.PgError{Code: "42501"})
	}, assetFiles)
	if w.Code != http.StatusInternalServerError || reads != 2 {
		t.Errorf("%d after %d reads", w.Code, reads)
	}
}

// A catalog without the table, one whose lines are not written, one that lacks the
// line of a file's volume, and a role that may not read it name nothing: full
// paths and no header, as from an older service.
func TestL_C38_FullPathsWhereTheCatalogKeepsNoPlaces(t *testing.T) {
	db, h := aLibrary(t, "/var/lib/katalog", "/var/lib/katalog-volumes/fast")
	asBefore := func(when string, h http.Handler, paths ...string) {
		t.Helper()
		for _, path := range paths {
			if got, want := whole(h, path, askNames), whole(h, path, nil); got != want {
				t.Errorf("%s:\n%s\nwant\n%s", when, got, want)
			}
		}
	}
	asBefore("without the table", h, fileRoutes...)
	volumes(t, db)
	asBefore("without a line", h, fileRoutes...)
	volumes(t, db, "media", "/var/lib/katalog")
	// the film's original lies on fast: its whole answer keeps to full paths
	asBefore("without the line of fast", h, fileRoutes[0], fileRoutes[3])
	if got := whole(h, fileRoutes[1], askNames); !strings.Contains(got, `"dir":"media:/packages/`) {
		t.Errorf("an answer of media alone is not named: %s", got)
	}

	role, pool := db.Role(t)
	for _, table := range []string{"items", "itemversions", "playbackassets", "itemextras", "subtitleassets", "fontassets"} {
		db.Exec(t, "GRANT SELECT ON com_nalet_katalog_"+table+" TO "+role)
	}
	ro := router(t, &store.Store{Pool: pool})
	asBefore("for a role that may not read the table", ro, fileRoutes...)
	db.Exec(t, "GRANT SELECT ON com_nalet_katalog_volumes TO "+role)
	if got := whole(ro, fileRoutes[1], askNames); !strings.Contains(got, `"dir":"media:/packages/`) {
		t.Errorf("a role granted the table names nothing: %s", got)
	}
}

// An answer with a file that has no name has full paths and no header, whatever the
// others have: it plays from an older stream service as before. The log says its
// route and its id once, and never the path. One volume's file whose path begins
// like another's place is no file of it.
func TestL_C38_AnAnswerWithAFileWithoutANameHasFullPaths(t *testing.T) {
	db, h := aLibrary(t, "/srv/a", "/srv/ab")
	volumes(t, db, "media", "/srv/a")
	nameless.Clear()
	for name, at := range map[string]string{
		"a place that begins like the volume's": "/srv/ab/.work/incoming/A Film (2010).mkv",
		"a root outside every volume":           "/mnt/films/A Film (2010).mkv",
		"media's default place":                 "/var/lib/katalog/.work/incoming/A Film (2010).mkv",
		"a name that is no UTF-8 on the disk":   "/srv/a/Caf\uFFFD (2010).mkv",
		"no full path":                          "A Film (2010).mkv",
	} {
		db.Exec(t, `UPDATE com_nalet_katalog_playbackassets SET path = $1 WHERE id = 'a1'`, at)
		nameless.Clear()
		said := logged(t, func() {
			for range 2 {
				for _, path := range []string{fileRoutes[0], fileRoutes[3]} {
					got, want := whole(h, path, askNames), whole(h, path, nil)
					if got != want || !strings.Contains(got, at) {
						t.Errorf("%s: %s\nwant\n%s", name, got, want)
					}
				}
			}
		})
		if strings.Count(said, "\n") != 2 || strings.Count(said, aFilm) != 2 || !strings.Contains(said, "/api/v1/items/{id}/playback") ||
			!strings.Contains(said, "/api/v1/items/{id}/asset") || strings.Contains(said, "2010") || strings.Contains(said, "/srv") {
			t.Errorf("%s: the log says %s", name, said)
		}
	}
	db.Exec(t, `UPDATE com_nalet_katalog_itemextras SET packagepath = '/mnt/extras/x'`)
	if said := logged(t, func() { whole(h, "/api/v1/extras/"+anExtra+"/playback", askNames) }); !strings.Contains(said, anExtra) {
		t.Errorf("of an extra the log says %q", said)
	}
	if got := whole(h, fileRoutes[1], askNames); !strings.Contains(got, `"dir":"media:/packages/`) {
		t.Errorf("another title is named as before: %s", got)
	}
}

// Two volumes hold the same path: each file is named by its own.
func TestL_C38_TheSamePathOnTwoVolumes(t *testing.T) {
	db, h := aLibrary(t, "/srv/a", "/srv/b")
	volumes(t, db, "media", "/srv/a", "fast", "/srv/b")
	const same = "/.work/incoming/Same.mkv"
	db.Exec(t, `UPDATE com_nalet_katalog_playbackassets SET path = $1 WHERE id = 'a1'`, "/srv/b"+same)
	db.Exec(t, `UPDATE com_nalet_katalog_playbackassets SET path = $1 WHERE id = 'b1'`, "/srv/a"+same)
	for path, want := range map[string]string{fileRoutes[3]: `{"path":"fast:` + same + `","isPrimary":true}`,
		fileRoutes[4]: `{"path":"media:` + same + `","isPrimary":false}`} {
		if code, body := serve(h, path, askNames); code != 200 || body != want {
			t.Errorf("%s: %d %s, want %s", path, code, body, want)
		}
	}
}

// aPlace finds the fields that may say where a file lies, by their name.
var aPlace = regexp.MustCompile(`(?i)(path|dir|file|folder|root|url|place|location|uri)`)

// answers are the routes and what each answers. Those that say where a file lies
// give their files to answerFile.
var answers = map[string]struct {
	of    any
	files func(any) []*string
}{
	"GET /healthz":                          {of: map[string]string{}},
	"GET /api/v1/items/{id}/asset":          {&store.Asset{}, func(v any) []*string { return assetFiles(v.(*store.Asset)) }},
	"GET /api/v1/subtitles/{id}/asset":      {&store.SubtitleAssetInfo{}, func(v any) []*string { return subtitleFiles(v.(*store.SubtitleAssetInfo)) }},
	"GET /api/v1/fonts/{id}/asset":          {&store.FontAssetInfo{}, func(v any) []*string { return fontFiles(v.(*store.FontAssetInfo)) }},
	"GET /api/v1/items/{id}/playback":       {&store.Playback{}, func(v any) []*string { return playbackFiles(v.(*store.Playback)) }},
	"GET /api/v1/extras/{extraId}/playback": {&store.ExtraPlayback{}, func(v any) []*string { return extraFiles(v.(*store.ExtraPlayback)) }},
	"GET /api/v1/packaged-ids":              {of: map[string][]string{}},
	"GET /api/v1/visible":                   {of: map[string][]string{}},
	"GET /api/v1/search":                    {of: &store.SearchResult{}},
	"GET /api/v1/items":                     {of: &store.ListResult{}},
	"GET /api/v1/movies":                    {of: &store.ListResult{}},
	"GET /api/v1/series":                    {of: &store.ListResult{}},
	"GET /api/v1/episodes":                  {of: &store.ListResult{}},
	"GET /api/v1/albums":                    {of: &store.ListResult{}},
	"POST /api/v1/movies":                   {of: &store.ListResult{}},
	"POST /api/v1/series":                   {of: &store.ListResult{}},
	"GET /api/v1/genres":                    {of: map[string][]string{}},
	"GET /api/v1/people":                    {of: map[string][]store.Person{}},
	"GET /api/v1/people/{id}":               {of: &store.PersonDetail{}},
	"GET /api/v1/items/{id}":                {of: &store.Item{}},
	"GET /api/v1/collections":               {of: &store.CollectionList{}},
	"GET /api/v1/collections/{id}":          {of: &store.CollectionDetail{}},
	"GET /api/v1/series/{id}/episodes":      {of: map[string][]store.Item{}},
	"GET /api/v1/items/{id}/segments":       {of: map[string][]store.Segment{}},
	"GET /api/v1/items/{id}/similar":        {of: map[string][]store.Item{}},
	"GET /api/v1/holdings": {of: &struct {
		S *store.SeriesHoldings
		M *store.MovieHolding
		P *store.HoldingsPage
	}{}},
}

// noFile are the text fields named like a place that say none of a file.
var noFile = map[string]string{"url": "a trailer's address on the web", "birthplace": "where a person was born"}

// Every route is on the list above with what it answers, and every field that may
// say where a file lies is named by its route, or excepted with a reason.
func TestL_C38_EveryAnswersFilesAreNamed(t *testing.T) {
	mux := router(t, &store.Store{}).(chi.Routes)
	seen := map[string]bool{}
	err := chi.Walk(mux, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		route = method + " " + strings.ReplaceAll(route, "/*/", "/")
		if strings.HasSuffix(route, " /metrics") { // numbers, for every method
			return nil
		}
		seen[route] = true
		if _, ok := answers[route]; !ok {
			t.Errorf("the route %s is on no list: does its answer say where a file lies?", route)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for route, a := range answers {
		if !seen[route] {
			t.Errorf("no route %s", route)
		}
		v := reflect.ValueOf(a.of)
		n, places := 0, map[string]string{} // by the value put there
		if v.Kind() == reflect.Pointer {
			fill(v.Elem(), "", 0, &n, places)
		} else {
			filled := reflect.New(v.Type().Elem()).Elem()
			fill(filled, "", 0, &n, places)
		}
		if a.files != nil {
			for _, f := range a.files(a.of) {
				if _, ok := places[*f]; !ok {
					t.Errorf("%s names a field that is none of a file: %s", route, *f)
				}
				delete(places, *f)
			}
		}
		for _, field := range places {
			if noFile[field[strings.LastIndex(field, ".")+1:]] == "" {
				t.Errorf("%s: %s may say where a file lies, and is not named", route, field)
			}
		}
	}
}

// fill gives every text in v a value of its own, each pointer something to point
// to and each list an element, and notes in places those whose field is named like
// a place.
func fill(v reflect.Value, field string, deep int, n *int, places map[string]string) {
	if deep > 8 {
		return
	}
	switch v.Kind() {
	case reflect.String:
		*n++
		v.SetString(fmt.Sprintf("value %d", *n))
		if aPlace.MatchString(field[strings.LastIndex(field, ".")+1:]) {
			places[v.String()] = field
		}
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fill(v.Elem(), field, deep+1, n, places)
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fill(v.Index(0), field, deep+1, n, places)
	case reflect.Struct:
		for i := range v.NumField() {
			f := v.Type().Field(i)
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if !f.IsExported() || name == "-" {
				continue
			}
			if name == "" {
				name = f.Name
			}
			fill(v.Field(i), field+"."+name, deep+1, n, places)
		}
	}
}

// The two reads of an item's playback see the same volumes: one that gets its line
// between them has the answer read again.
func TestL_C38_AnAnswerIsOfOneTable(t *testing.T) {
	db, _ := aLibrary(t, "/srv/a", "/srv/b")
	volumes(t, db, "media", "/srv/a")
	st := &store.Store{Pool: db.Pool}
	reads := 0
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header = askNames.Clone()
	answerFile(w, req, "playback", func(ctx context.Context) (store.Playback, error) {
		reads++
		p, err := st.Playback(ctx, anOldFilm)
		if reads == 1 && err == nil {
			db.Exec(t, `INSERT INTO com_nalet_katalog_volumes (name, place) VALUES ('fast', '/srv/b')`)
			_, err = st.PrimaryAsset(ctx, aFilm)
		}
		return p, err
	}, playbackFiles)
	var p store.Playback
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil || reads != 2 || !strings.HasPrefix(p.Package.Dir, "media:/packages/") {
		t.Errorf("%d reads, %v, %s", reads, err, w.Body)
	}
}

// The documents say how names are asked for, and what a file without one gets.
// Nothing is refused for want of a name.
func TestL_C38_TheDocumentationNamesTheHeader(t *testing.T) {
	for _, file := range []string{"../../README.md", "../../api/openapi.yaml"} {
		text, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(strings.FieldsFunc(string(text), func(r rune) bool { return strings.ContainsRune(" `:\n", r) }), fileNames) ||
			!strings.Contains(strings.Join(strings.Fields(string(text)), " "), "has no name") || strings.Contains(string(text), "NO_VOLUME") {
			t.Errorf("%s does not say how a file is named", file)
		}
	}
}
