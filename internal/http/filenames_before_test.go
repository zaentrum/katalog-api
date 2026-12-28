package http

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/zaentrum/katalog-api/internal/store"
	"github.com/zaentrum/katalog-api/internal/store/storetest"
)

// The answers that say where a file lies, for who does not ask for names, lie in
// testdata/filenames-before.txt. They were made with the code of before this
// service knew names (25ae0eb), by this file in that tree:
//
//	KATALOG_API_WRITE_ANSWERS=<file> go test -run TestL_C38_AnswersWithoutTheHeader ./internal/http/

const answersBefore = "testdata/filenames-before.txt"

const (
	aFilm     = "f001aeff-9c18-4183-b51b-51403af2515e"
	anOldFilm = "ea886f9b-0d06-4f0f-babb-d2a1162f9b01"
	anExtra   = "2b7c9e10-3d4f-4a5b-8c6d-7e8f9a0b1c2d"
	aVersion  = "9a2e4f60-1b2c-4d3e-8f4a-5b6c7d8e9f00"
	anEarlier = "77c1d2e3-f405-4a6b-9c8d-0e1f2a3b4c5d"
)

// fileRoutes are requests of every route that answers a file.
var fileRoutes = []string{
	"/api/v1/items/" + aFilm + "/playback",
	"/api/v1/items/" + anOldFilm + "/playback",
	"/api/v1/extras/" + anExtra + "/playback",
	"/api/v1/items/" + aFilm + "/asset",
	"/api/v1/items/" + anOldFilm + "/asset",
	"/api/v1/subtitles/s1/asset",
	"/api/v1/subtitles/s2/asset",
	"/api/v1/fonts/f1/asset",
}

// aLibrary is a catalog with a film packaged in the library, the volume media at
// the place media, whose original waits on the volume fast at the place fast, and
// a film from before the library.
func aLibrary(t *testing.T, media, fast string) (*storetest.DB, http.Handler) {
	t.Helper()
	db := storetest.Open(t)
	db.Migrate053(t)
	db.Migrate054(t)
	dir := media + "/movies/f0/" + aFilm
	version := dir + "/versions/" + aVersion
	db.Exec(t, `INSERT INTO com_nalet_katalog_items (id, type, title) VALUES ($1, 'movie', 'A Film'), ($2, 'movie', 'An Old Film')`,
		aFilm, anOldFilm)
	db.Exec(t, `INSERT INTO com_nalet_katalog_itemversions (id, item_id, state, packageid, dir, completedat, supersededat) VALUES
		($1, $2, 'superseded', 'p1', $3, '2026-10-05 09:00:00+00', '2026-10-06 09:00:01+00'),
		($4, $2, 'complete',   'p2', $5, '2026-10-06 09:00:00+00', NULL)`,
		anEarlier, aFilm, dir+"/versions/"+anEarlier, aVersion, version)
	db.Exec(t, `INSERT INTO com_nalet_katalog_playbackassets (id, item_id, path, isprimary, kind, sourceid, versionid) VALUES
		('a1', $1, $2, true, 'primary', 's1', NULL), ('a2', $1, $3, false, 'packaged', NULL, $4)`,
		aFilm, fast+"/.work/incoming/A Film: the Ünd (2010).mkv", version+"/package.json", aVersion)
	db.Exec(t, `INSERT INTO com_nalet_katalog_playbackassets (id, item_id, path, isprimary, kind) VALUES
		('b1', $1, $2, false, 'primary'), ('b2', $1, $3, false, 'packaged')`,
		anOldFilm, media+"/media/An Old Film (1950).mkv", media+"/packages/movies/ea/"+anOldFilm+"/manifest.json")
	db.Exec(t, `INSERT INTO com_nalet_katalog_itemextras (id, item_id, kind, title, registeredby, state, packagepath, packagedat,
			packageid, recordedat)
		VALUES ($1, $2, 'featurette', 'Making Of', 'api', 'ready', $3, '2026-10-06 11:00:00+00', 'p4', now())`,
		anExtra, aFilm, dir+"/extras/"+anExtra)
	db.Exec(t, `INSERT INTO com_nalet_katalog_subtitleassets (id, item_id, path, format, lang, styledpath, styledformat) VALUES
		('s1', $1, $2, 'webvtt', 'en', $3, 'ass'), ('s2', $1, $4, 'webvtt', 'de', NULL, NULL)`,
		aFilm, version+"/subs/0.vtt", version+"/subs/0.ass", version+"/subs/1.vtt")
	db.Exec(t, `INSERT INTO com_nalet_katalog_fontassets (id, item_id, versionid, path, format, names, ordinal)
		VALUES ('f1', $1, $2, $3, 'ttf', '["Example Sans"]', 0)`, aFilm, aVersion, version+"/subs/fonts/0.ttf")
	return db, router(t, &store.Store{Pool: db.Pool})
}

// whole serves a GET of path and answers all of it: the status, the headers and
// the body as it is.
func whole(h http.Handler, path string, header http.Header) string {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for k, v := range header {
		req.Header[k] = v
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	var out strings.Builder
	fmt.Fprintf(&out, "> %s\n< %d %v\n%s\n", path, w.Code, w.Header(), w.Body.String())
	return out.String()
}

// Who does not ask for names is answered as before this service knew them, byte
// for byte.
func TestL_C38_AnswersWithoutTheHeaderAreAsBefore(t *testing.T) {
	_, h := aLibrary(t, "/var/lib/katalog", "/var/lib/katalog-volumes/fast")
	got := ""
	for _, path := range append([]string{"/api/v1/items/none/playback", "/api/v1/items/none/asset", "/api/v1/subtitles/none/asset",
		"/api/v1/fonts/none/asset", "/api/v1/extras/none/playback"}, fileRoutes...) {
		got += whole(h, path, nil)
	}
	if to := os.Getenv("KATALOG_API_WRITE_ANSWERS"); to != "" {
		if err := os.WriteFile(to, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(answersBefore)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("got\n%s\nbefore\n%s", got, want)
	}
}
