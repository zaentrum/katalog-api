package store

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"

	"github.com/zaentrum/katalog-api/internal/store/storetest"
)

// shelvedCatalog is a catalog of a movie of the library films and one of kids,
// and a show of shows whose second episode the catalog puts into films.
func shelvedCatalog(t *testing.T, libraries bool) (*Store, *storetest.DB) {
	t.Helper()
	st, db := open(t)
	db.Exec(t, `INSERT INTO com_nalet_katalog_items (id, type, title, sorttitle, parent_id) VALUES
		('m-films', 'movie', 'One', 'One', NULL), ('m-kids', 'movie', 'Two', 'Two', NULL), ('s', 'series', 'Show', 'Show', NULL),
		('e1', 'episode', 'First', 'First', 's'), ('e2', 'episode', 'Second', 'Second', 's'), ('e3', 'episode', 'Third', 'Third', 'gone')`)
	if libraries {
		db.Migrate061(t)
		db.Exec(t, `UPDATE com_nalet_katalog_items i SET library_id = l.lib FROM (VALUES ('m-films', 'films'), ('m-kids', 'kids'),
			('s', 'shows'), ('e1', 'shows'), ('e2', 'films'), ('e3', 'shows')) AS l(id, lib) WHERE i.id = l.id`)
	}
	return st, db
}

// servedTo is the ids of the titles ctx's person is served, as a list's total
// counts them.
func servedTo(t *testing.T, st *Store, ctx context.Context) string {
	t.Helper()
	res, err := st.ListItems(ctx, ListOpts{Sort: "newest"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != len(res.Items) {
		t.Errorf("total %d of %d titles", res.Total, len(res.Items))
	}
	var ids []string
	for _, it := range res.Items {
		ids = append(ids, it.ID)
	}
	sort.Strings(ids)
	return strings.Join(ids, " ")
}

// An episode is served when its own library and its series' are both the
// person's, one whose series is not there to none; a title moved to another
// library is that library's from the next read; a catalog that does not rate
// its titles is held to the libraries all the same.
func TestAnEpisodeIsOfItsSeriesLibrary(t *testing.T) {
	st, db := shelvedCatalog(t, true)
	ctx := context.Background()
	for _, tc := range []struct {
		libraries []string
		want      string
	}{
		{[]string{"films"}, "m-films"},
		{[]string{"shows"}, "e1 s"},
		{[]string{"films", "shows"}, "e1 e2 m-films s"},
		{[]string{"nothing"}, ""},
		{[]string{}, ""},
		{nil, ""},
	} {
		if got := servedTo(t, st, WithLibraries(ctx, tc.libraries)); got != tc.want {
			t.Errorf("limited to %v: %q, want %q", tc.libraries, got, tc.want)
		}
	}
	if got := servedTo(t, st, ctx); got != "e1 e2 e3 m-films m-kids s" {
		t.Errorf("without a limit: %q", got)
	}

	db.Exec(t, `UPDATE com_nalet_katalog_items SET library_id = 'kids' WHERE id = 'm-films'`)
	if _, err := st.GetItem(WithLibraries(ctx, []string{"films"}), "m-films"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a title that left the person's library: %v, want ErrNotFound", err)
	}
	if _, err := st.GetItem(WithLibraries(ctx, []string{"kids"}), "m-films"); err != nil {
		t.Errorf("a title that came into the person's library: %v", err)
	}
}

// On a catalog without libraries, or one whose library column this role may
// not read, a limited person is served nothing and everyone else everything;
// they are read as soon as they are there and may be read, without a restart.
func TestACatalogWithoutLibrariesShowsALimitedPersonNothing(t *testing.T) {
	st, db := shelvedCatalog(t, false)
	ctx := context.Background()
	limited := WithLibraries(ctx, []string{"films", "kids", "shows"})
	if got := servedTo(t, st, limited); got != "" {
		t.Errorf("without migration 061: %q", got)
	}
	if got := servedTo(t, st, ctx); got != "e1 e2 e3 m-films m-kids s" {
		t.Errorf("without migration 061 and without a limit: %q", got)
	}

	role, pool := db.Role(t)
	reader := &Store{Pool: pool}
	db.Exec(t, `GRANT SELECT ON com_nalet_katalog_itemexternalids TO `+role)
	db.Exec(t, `GRANT SELECT (id, type, title, sorttitle, year, rating, description, tagline, durationms, seasonnumber,
		episodenumber, parent_id, createdat) ON com_nalet_katalog_items TO `+role)
	db.Migrate061(t)
	db.Exec(t, `UPDATE com_nalet_katalog_items SET library_id = 'films'`)
	if got := servedTo(t, reader, limited); got != "" {
		t.Errorf("a library column the role may not read: %q", got)
	}
	db.Exec(t, `GRANT SELECT ON com_nalet_katalog_items TO `+role)
	for name, s := range map[string]*Store{"the reader": reader, "the owner": st} {
		if got := servedTo(t, s, limited); got != "e1 e2 m-films m-kids s" {
			t.Errorf("%s, once it may read the libraries: %q", name, got)
		}
	}
}
