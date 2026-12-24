package store

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/zaentrum/katalog-api/internal/store/storetest"
)

// collection makes a collection of titles, in their order, its places spread
// as katalog-manager leaves them once titles went.
func collection(t *testing.T, db *storetest.DB, id, name string, titles ...string) {
	t.Helper()
	db.Exec(t, `INSERT INTO com_nalet_katalog_collections (id, name) VALUES ($1, $2)`, id, name)
	db.Exec(t, `INSERT INTO com_nalet_katalog_collectionitems (collection_id, item_id, position)
		SELECT $1, u.id, u.place * 7 FROM unnest($2::text[]) WITH ORDINALITY AS u(id, place)`, id, titles)
}

// givenTo is what ctx's person is given of collections: the ids of the list,
// the titles of the collection id (or that there is none), and the collections
// the title of is in.
func givenTo(t *testing.T, st *Store, ctx context.Context, id, of string) string {
	t.Helper()
	res, err := st.ListCollections(ctx, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Collections == nil || res.Total != len(res.Collections) {
		t.Errorf("%d of %v", res.Total, res.Collections)
	}
	var listed, titles, in []string
	for _, c := range res.Collections {
		listed = append(listed, c.ID)
	}
	c, err := st.GetCollection(ctx, id)
	if errors.Is(err, ErrNotFound) {
		titles = []string{"none"}
	} else if err != nil {
		t.Fatal(err)
	}
	for _, it := range c.Items {
		titles = append(titles, it.ID)
	}
	it, err := st.GetItemWithIncludes(ctx, of, ParseInclude("collections"))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range it.Collections {
		in = append(in, c.ID)
	}
	return strings.Join(listed, " ") + "; " + strings.Join(titles, " ") + "; " + strings.Join(in, " ")
}

// On a catalog without migration 070, and with a role that may not read one of
// its tables, there is no collection and nothing fails; they are read as soon
// as they are there and may be read, without a restart.
func TestLC14ACatalogWithoutCollections(t *testing.T) {
	st, db := open(t)
	ctx := context.Background()
	addItem(t, db, "m1", "movie", "One", 2001, 5)
	addItem(t, db, "m2", "movie", "Two", 2002, 5)
	const nothing, there = "; none; ", "c; m1 m2; c"
	if got := givenTo(t, st, ctx, "c", "m1"); got != nothing {
		t.Errorf("without migration 070: %q", got)
	}

	db.Migrate070(t)
	collection(t, db, "c", "A Set", "m1", "m2")
	if got := givenTo(t, st, ctx, "c", "m1"); got != there {
		t.Errorf("once 070 has run: %q", got)
	}

	role, pool := db.Role(t)
	reader := &Store{Pool: pool}
	db.Exec(t, `GRANT SELECT ON com_nalet_katalog_items, com_nalet_katalog_itemexternalids TO `+role)
	for _, table := range []string{"collections", "collectionitems", "collectionartwork"} {
		if got := givenTo(t, reader, ctx, "c", "m1"); got != nothing {
			t.Errorf("before the role may read %s: %q", table, got)
		}
		db.Exec(t, `GRANT SELECT ON com_nalet_katalog_`+table+` TO `+role)
	}
	if got := givenTo(t, reader, ctx, "c", "m1"); got != there {
		t.Errorf("once the role may read them: %q", got)
	}
}

// Collections are listed by name as katalog-manager lists them, small and
// capital letters and accents together, and say which pictures they have: an
// empty one is none, as the route that serves them answers it.
func TestLC14NamesAndPictures(t *testing.T) {
	st, db := open(t)
	db.Migrate070(t)
	addItem(t, db, "m1", "movie", "One", 2001, 5)
	addItem(t, db, "m2", "movie", "Two", 2002, 5)
	for id, name := range map[string]string{"1": "alpha", "2": "Beta", "3": "élan", "4": "Zulu", "5": "Éclair"} {
		collection(t, db, id, name, "m2", "m1")
	}
	db.Exec(t, `INSERT INTO com_nalet_katalog_collectionartwork (collection_id, kind, contenttype, bytes) VALUES
		('1', 'poster', 'image/png', 'x'), ('2', 'backdrop', 'image/png', 'x'), ('3', 'poster', 'image/png', ''),
		('4', 'poster', 'image/png', 'x'), ('4', 'backdrop', 'image/png', 'x')`)
	res, err := st.ListCollections(context.Background(), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := []Collection{{"1", "alpha", 2, true, false}, {"2", "Beta", 2, false, true}, {"5", "Éclair", 2, false, false},
		{"3", "élan", 2, false, false}, {"4", "Zulu", 2, true, true}}
	if !reflect.DeepEqual(res.Collections, want) {
		t.Errorf("%+v, want %+v", res.Collections, want)
	}
	for _, w := range want {
		c, err := st.GetCollection(context.Background(), w.ID)
		if err != nil || c.HasPoster != w.HasPoster || c.HasBackdrop != w.HasBackdrop || c.Name != w.Name {
			t.Errorf("%s: %+v (%v), want %+v", w.ID, c, err, w)
		}
	}
	it, err := st.GetItemWithIncludes(context.Background(), "m1", ParseInclude("genres, Collections"))
	if err != nil {
		t.Fatal(err)
	}
	var in []string
	for _, c := range it.Collections {
		in = append(in, c.Name)
	}
	if strings.Join(in, " ") != "alpha Beta Éclair élan Zulu" || it.Collections[0].Position != 2 {
		t.Errorf("a title's: %+v", it.Collections)
	}
}

// A title of a collection is as a list answers it, its identities with it, and
// is held to what it is held to by its id: one the catalog puts under a title
// of another library is counted for nobody who may not see both.
func TestLC14TitlesAreTheCatalogs(t *testing.T) {
	st, db := open(t)
	db.Migrate036(t)
	db.Migrate061(t)
	db.Migrate070(t)
	db.Exec(t, `INSERT INTO com_nalet_katalog_items (id, type, title, sorttitle, parent_id, library_id, min_age) VALUES
		('m1', 'movie', 'One', 'One', NULL, 'films', 6), ('m2', 'movie', 'Two', 'Two', NULL, 'films', 6),
		('box', 'series', 'Box', 'Box', NULL, 'shows', 6), ('m3', 'movie', 'Three', 'Three', 'box', 'films', 6)`)
	db.Exec(t, `INSERT INTO com_nalet_katalog_itemexternalids (id, item_id, source, externalid) VALUES
		('x1', 'm1', 'tmdb', '4711'), ('x2', 'm1', 'tmdb-collection', '99')`)
	collection(t, db, "c", "A Set", "m3", "m2", "m1")
	collection(t, db, "d", "B Set", "m3", "m2")

	ctx := context.Background()
	c, err := st.GetCollection(ctx, "c")
	if err != nil {
		t.Fatal(err)
	}
	list, err := st.ListItems(ctx, ListOpts{Type: "movie"})
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]Item{}
	for _, it := range list.Items {
		listed[it.ID] = it
	}
	for _, it := range c.Items {
		if !reflect.DeepEqual(it, listed[it.ID]) {
			t.Errorf("%+v, a list answers %+v", it, listed[it.ID])
		}
	}
	if got := c.Items[2].ExternalIDs["tmdb-collection"]; got != "99" {
		t.Errorf("the series of films of m1: %q", got)
	}

	films := WithLibraries(ctx, []string{"films"})
	if got := givenTo(t, st, films, "c", "m2"); got != "c; m2 m1; c" {
		t.Errorf("films: %q", got)
	}
	if got := givenTo(t, st, WithLibraries(ctx, []string{"films", "shows"}), "d", "m3"); got != "c d; m3 m2; c d" {
		t.Errorf("films and shows: %q", got)
	}
	if got := givenTo(t, st, WithMaxAge(ctx, 12), "d", "m3"); got != "c d; m3 m2; c d" {
		t.Errorf("an age limit: %q", got)
	}
}

// queryCount counts the queries of a pool.
type queryCount struct{ n atomic.Int64 }

func (q *queryCount) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	q.n.Add(1)
	return ctx
}
func (*queryCount) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// Each answer takes the same number of queries, whatever number of collections
// and titles it holds.
func TestLC14QueriesDoNotGrow(t *testing.T) {
	_, db := open(t)
	db.Migrate036(t)
	db.Migrate061(t)
	db.Migrate070(t)
	db.Exec(t, `INSERT INTO com_nalet_katalog_items (id, type, title, library_id, min_age)
		SELECT 'm' || n, 'movie', 'Title ' || n, 'films', 6 FROM generate_series(1, 60) n`)
	collection(t, db, "small", "Small", "m1", "m2")

	count := &queryCount{}
	cfg := db.Pool.Config()
	cfg.ConnConfig.Tracer = count
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	st := &Store{Pool: pool}
	ctx := WithMaxAge(WithLibraries(context.Background(), []string{"films"}), 12)
	queries := func(id, title string) (n [3]int64) {
		for i, ask := range []func() error{
			func() error { _, err := st.ListCollections(ctx, 200, 0); return err },
			func() error { _, err := st.GetCollection(ctx, id); return err },
			func() error { _, err := st.GetItemWithIncludes(ctx, title, IncludeOpts{Collections: true}); return err },
		} {
			before := count.n.Load()
			if err := ask(); err != nil {
				t.Fatal(err)
			}
			n[i] = count.n.Load() - before
		}
		return n
	}
	queries("small", "m1") // learns the catalog's columns
	few := queries("small", "m1")
	db.Exec(t, `INSERT INTO com_nalet_katalog_collections (id, name) SELECT 'c' || n, 'Set ' || n FROM generate_series(1, 50) n`)
	db.Exec(t, `INSERT INTO com_nalet_katalog_collectionitems (collection_id, item_id, position)
		SELECT 'c' || c, 'm' || m, m FROM generate_series(1, 50) c, generate_series(1, 60) m`)
	if many := queries("c1", "m1"); many != few {
		t.Errorf("queries of the list, a collection and a title: %v, with few of them %v", many, few)
	}
}
