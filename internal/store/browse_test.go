package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/zaentrum/katalog-api/internal/store/storetest"
)

// filterBarCatalog is a catalog of films and a series with their genres, years,
// ratings and the order they were added in.
func filterBarCatalog(t *testing.T) (*Store, *storetest.DB) {
	t.Helper()
	st, db := open(t)
	db.Exec(t, `INSERT INTO com_nalet_katalog_items (id, type, title, sorttitle, year, rating, description, createdat) VALUES
		('m1', 'movie', 'Night Train', 'night train', 2021, 6.0, 'A journey.', '2026-01-03'),
		('m2', 'movie', 'The Long Night', 'long night', 2001, 8.0, 'A siege.', '2026-01-01'),
		('m3', 'movie', 'Harbour', 'harbour', 2024, 7.0, 'A night at sea.', '2026-01-04'),
		('m4', 'movie', 'Midnight Sun', 'midnight sun', 1999, 9.0, 'Summer.', '2026-01-02'),
		('m5', 'movie', '100% Wolf_Pack\ It''s', '100 wolf pack', 2010, 5.0, 'Wolves.', '2026-01-05'),
		('s1', 'series', 'Night Shift', 'night shift', 2020, 7.5, 'A ward.', '2026-01-06'),
		('m6', 'movie', 'Élan', 'elan', 2015, 4.0, 'A skier.', '2026-01-07')`)
	db.Exec(t, `INSERT INTO com_nalet_katalog_genres (id, name) VALUES
		('g1', 'Drama'), ('g2', 'Comedy'), ('g3', 'Horror')`)
	db.Exec(t, `INSERT INTO com_nalet_katalog_itemgenres (id, item_id, genre_id) VALUES
		('a', 'm1', 'g1'), ('b', 'm2', 'g2'), ('c', 'm3', 'g3'),
		('d', 'm4', 'g1'), ('e', 'm4', 'g2'), ('f', 's1', 'g1')`)
	return st, db
}

// listed is the ids a list answers, in its order, and its total.
func listed(t *testing.T, st *Store, opts ListOpts) string {
	t.Helper()
	res, err := st.ListItems(context.Background(), opts)
	if err != nil {
		t.Fatalf("list %+v: %v", opts, err)
	}
	ids := make([]string, len(res.Items))
	for i, it := range res.Items {
		ids[i] = it.ID
	}
	return fmt.Sprintf("%s (%d)", strings.Join(ids, " "), res.Total)
}

// 5.C1: genres, a multi select, keeps the titles of any genre ticked, each
// title once, and a title of one of them alone as before.
func Test5C1ListKeepsTheTitlesOfAnyGenre(t *testing.T) {
	st, _ := filterBarCatalog(t)
	for _, c := range []struct {
		name string
		opts ListOpts
		want string
	}{
		{"one", ListOpts{Type: "movie", Genres: []string{"Drama"}}, "m4 m1 (2)"},
		{"two, a film of both once", ListOpts{Type: "movie", Genres: []string{"Drama", "Comedy"}}, "m2 m4 m1 (3)"},
		{"one the catalog lacks beside one it has", ListOpts{Type: "movie", Genres: []string{"Western", "Horror"}}, "m3 (1)"},
		{"none the catalog has", ListOpts{Type: "movie", Genres: []string{"Western"}}, " (0)"},
		{"a name is not a pattern", ListOpts{Type: "movie", Genres: []string{"%"}}, " (0)"},
		{"the shows' own", ListOpts{Type: "series", Genres: []string{"Drama", "Horror"}}, "s1 (1)"},
		{"with a decade", ListOpts{Type: "movie", Genres: []string{"Drama", "Comedy"}, YearMin: ptr(2000), YearMax: ptr(2009)}, "m2 (1)"},
		{"a page", ListOpts{Type: "movie", Genres: []string{"Drama", "Comedy"}, Limit: 2, Offset: 2}, "m1 (3)"},
	} {
		if got := listed(t, st, c.opts); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// 5.C1: the filter bar's search keeps the titles whose name holds what is
// typed, whatever the capitals, in the order chosen; no plot and no mark of a
// pattern counts.
func Test5C1TitleSearchKeepsTheChosenOrder(t *testing.T) {
	st, _ := filterBarCatalog(t)
	movies := func(o ListOpts) ListOpts { o.Type = "movie"; return o }
	for _, c := range []struct {
		name string
		opts ListOpts
		want string
	}{
		{"inside a word, any capitals, not the plot", movies(ListOpts{TitleContains: "nIGHt"}), "m2 m4 m1 (3)"},
		{"by title", movies(ListOpts{TitleContains: "night", Sort: "title"}), "m2 m4 m1 (3)"},
		{"by rating", movies(ListOpts{TitleContains: "night", Sort: "rating"}), "m4 m2 m1 (3)"},
		{"by year", movies(ListOpts{TitleContains: "night", Sort: "year"}), "m1 m2 m4 (3)"},
		{"newest added", movies(ListOpts{TitleContains: "night", Sort: "newest"}), "m1 m4 m2 (3)"},
		{"across words", movies(ListOpts{TitleContains: "ght tra"}), "m1 (1)"},
		{"the capital of an accented letter", movies(ListOpts{TitleContains: "éLA"}), "m6 (1)"},
		{"a percent sign is one", movies(ListOpts{TitleContains: "%"}), "m5 (1)"},
		{"an underscore is one", movies(ListOpts{TitleContains: "_"}), "m5 (1)"},
		{"a backslash is one", movies(ListOpts{TitleContains: `\`}), "m5 (1)"},
		{"a quote is text", movies(ListOpts{TitleContains: `It's`}), "m5 (1)"},
		{"SQL is text", movies(ListOpts{TitleContains: `') OR true --`}), " (0)"},
		{"the second page", movies(ListOpts{TitleContains: "night", Limit: 2, Offset: 2}), "m1 (3)"},
		{"the shows", ListOpts{Type: "series", TitleContains: "night"}, "s1 (1)"},
		{"every type", ListOpts{TitleContains: "night", Sort: "rating"}, "m4 m2 s1 m1 (4)"},
		{"with genres and a decade", movies(ListOpts{TitleContains: "night", Genres: []string{"Drama", "Comedy"}, YearMin: ptr(2000)}), "m2 m1 (2)"},
	} {
		if got := listed(t, st, c.opts); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// 5.C1: a q beside the filter bar's search or its genres is not ranked as a
// search, which reads neither: both filter the list.
func Test5C1AQueryBesideTheFiltersKeepsThem(t *testing.T) {
	st, db := filterBarCatalog(t)
	db.Migrate046(t)
	db.Migrate049(t)
	for _, c := range []struct {
		name string
		opts ListOpts
		want string
	}{
		{"with the title search", ListOpts{Type: "movie", Query: "night", TitleContains: "train"}, "m1 (1)"},
		{"a match of the plot, by its title", ListOpts{Type: "movie", Query: "night", TitleContains: "harb"}, "m3 (1)"},
		{"with genres", ListOpts{Type: "movie", Query: "night", Genres: []string{"Comedy", "Western"}}, "m2 (1)"},
	} {
		if got := listed(t, st, c.opts); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// 5.C1: the title search reads the whole list: it pages past the 400 titles a
// ranked search stops at, and its total counts them all.
func Test5C1TitleSearchPagesOverTheWholeList(t *testing.T) {
	st, db := open(t)
	db.Exec(t, `INSERT INTO com_nalet_katalog_items (id, type, title, sorttitle)
		SELECT 'm' || n, 'movie', 'Part ' || to_char(n, 'FM000'), 'part ' || to_char(n, 'FM000')
		FROM generate_series(1, 450) AS n`)
	res, err := st.ListItems(context.Background(), ListOpts{Type: "movie", TitleContains: "part", Limit: 48, Offset: 432})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range res.Items {
		got = append(got, it.ID)
	}
	want := make([]string, 0, 18)
	for n := 433; n <= 450; n++ {
		want = append(want, fmt.Sprintf("m%d", n))
	}
	if res.Total != 450 || !slices.Equal(got, want) {
		t.Errorf("the last page: %d titles of %d, %q", len(got), res.Total, got)
	}
}

// 5.C1: a capped viewer's title search and total leave out what the cap does.
func Test5C1TitleSearchHoldsTheCap(t *testing.T) {
	st, db := filterBarCatalog(t)
	db.Migrate036(t)
	db.Exec(t, `UPDATE com_nalet_katalog_items SET min_age = CASE id WHEN 'm1' THEN 6 ELSE 16 END`)
	res, err := st.ListItems(WithMaxAge(context.Background(), 12), ListOpts{Type: "movie", TitleContains: "night", Genres: []string{"Drama", "Comedy"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || res.Items[0].ID != "m1" || res.Total != 1 {
		t.Errorf("capped at 12: %+v (%d)", res.Items, res.Total)
	}
}
