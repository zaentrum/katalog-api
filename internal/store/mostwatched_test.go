package store

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/zaentrum/katalog-api/internal/store/storetest"
)

// mostWatchedPage is a page of a most watched list, each title with its number, and
// the list's total.
func mostWatchedPage(t *testing.T, st *Store, ctx context.Context, opts ListOpts) string {
	t.Helper()
	res, err := st.ListItems(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(res.Items))
	for i, it := range res.Items {
		if it.TimesWatched == nil {
			t.Fatalf("%s has no number", it.ID)
		}
		out[i] = fmt.Sprintf("%s=%g", it.ID, *it.TimesWatched)
	}
	return fmt.Sprintf("%s of %d", strings.Join(out, " "), res.Total)
}

// Films by their viewings, the never watched last, ties by title; filtered and
// paged as any list.
func Test5C23FilmsRankByTheirViewings(t *testing.T) {
	st, db := open(t)
	addItem(t, db, "a", "movie", "Anchor", 1975, 8)
	addItem(t, db, "b", "movie", "Beacon", 1995, 6)
	addItem(t, db, "c", "movie", "Compass", 1995, 7)
	addItem(t, db, "d", "movie", "Delta", 1995, 9)
	addItem(t, db, "e", "movie", "Ember", 2015, 9)
	db.Exec(t, `INSERT INTO com_nalet_katalog_genres (id, name) VALUES ('g', 'Drama')`)
	db.Exec(t, `INSERT INTO com_nalet_katalog_itemgenres (id, item_id, genre_id) VALUES ('ib', 'b', 'g'), ('id', 'd', 'g'), ('ie', 'e', 'g')`)
	ctx := context.Background()
	views := map[string]int64{"d": 3, "b": 1, "c": 1, "gone": 9, "a": 0}
	year := 1995
	for _, c := range []struct {
		name string
		opts ListOpts
		want string
	}{
		{"all", ListOpts{}, "d=3 b=1 c=1 a=0 e=0 of 5"},
		{"a page", ListOpts{Limit: 2, Offset: 2}, "c=1 a=0 of 5"},
		{"past the end", ListOpts{Offset: 7}, " of 5"},
		{"a sort beside it counts for nothing", ListOpts{Sort: "newest", Limit: 1}, "d=3 of 5"},
		{"a genre", ListOpts{Genres: []string{"Drama"}}, "d=3 b=1 e=0 of 3"},
		{"a decade", ListOpts{YearMin: &year, YearMax: &year}, "d=3 b=1 c=1 of 3"},
		{"a title search", ListOpts{TitleContains: "em"}, "e=0 of 1"},
		{"a query", ListOpts{Query: "beacon"}, "b=1 of 1"},
		{"left out", ListOpts{Exclude: []string{"d", "c"}}, "b=1 a=0 e=0 of 3"},
	} {
		c.opts.Type, c.opts.Viewings = "movie", views
		if got := mostWatchedPage(t, st, ctx, c.opts); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
	got := mostWatchedPage(t, st, ctx, ListOpts{Type: "movie", Viewings: map[string]int64{}})
	if want := "a=0 b=0 c=0 d=0 e=0 of 5"; got != want {
		t.Errorf("none watched: %s, want %s", got, want)
	}
}

// show adds a series and its episodes, "<id>-<season>-<number>".
func show(t *testing.T, db *storetest.DB, id, title string, episodes ...[2]int) {
	t.Helper()
	addItem(t, db, id, "series", title, 2000, 7)
	for _, e := range episodes {
		db.Exec(t, `INSERT INTO com_nalet_katalog_items (id, type, title, parent_id, seasonnumber, episodenumber)
			VALUES ($1, 'episode', 'x', $2, $3, $4)`, fmt.Sprintf("%s-%d-%d", id, e[0], e[1]), id, e[0], e[1])
	}
}

// A series ranks by its episodes' viewings divided by its episodes, to one
// decimal, specials left out of both; series that show the same number are
// tied, and a watched one comes before those never watched.
func Test5C23SeriesRankByViewingsPerEpisode(t *testing.T) {
	st, db := open(t)
	show(t, db, "a", "Anchor", [2]int{1, 1})
	// 2 of 3: 0.7.
	show(t, db, "b", "Beacon", [2]int{1, 1}, [2]int{1, 2}, [2]int{2, 1}, [2]int{0, 1})
	// 3 of 2: 1.5, more viewings than d and ranked before it.
	show(t, db, "c", "Compass", [2]int{1, 1}, [2]int{1, 2})
	// 29 of 19 is 1.526, shown as 1.5 as c's is: tied, and by title after it.
	var many [][2]int
	for i := range 19 {
		many = append(many, [2]int{1, i + 1})
	}
	show(t, db, "d", "Delta", many...)
	// 1 of 30: shown as 0, but watched.
	show(t, db, "e", "Ember", many...)
	for i := range 11 {
		db.Exec(t, `INSERT INTO com_nalet_katalog_items (id, type, title, parent_id, seasonnumber, episodenumber)
			VALUES ($1, 'episode', 'x', 'e', 2, $2)`, fmt.Sprintf("e-2-%d", i+1), i+1)
	}
	show(t, db, "f", "Fjord") // no episodes
	// An episode without a season is no special.
	show(t, db, "g", "Gale")
	db.Exec(t, `INSERT INTO com_nalet_katalog_items (id, type, title, parent_id) VALUES ('g-x', 'episode', 'x', 'g')`)
	views := map[string]int64{
		"b-1-1": 1, "b-2-1": 1, "b-0-1": 50,
		"c-1-1": 3,
		"d-1-1": 29,
		"e-1-1": 1,
		"g-x":   4,
		"a":     7, // a series has no viewing of its own
	}
	got := mostWatchedPage(t, st, context.Background(), ListOpts{Type: "series", Viewings: views})
	if want := "g=4 c=1.5 d=1.5 b=0.7 e=0 a=0 f=0 of 7"; got != want {
		t.Errorf("%s, want %s", got, want)
	}
	got = mostWatchedPage(t, st, context.Background(), ListOpts{Type: "series", Viewings: views, Limit: 2, Offset: 4})
	if want := "e=0 a=0 of 7"; got != want {
		t.Errorf("a page: %s, want %s", got, want)
	}
}

// A viewer capped at an age is listed only what the cap allows, and a series
// counts only the episodes it may see; so for one limited to some libraries.
func Test5C23ARankingHoldsTheViewersLimits(t *testing.T) {
	st, db := open(t)
	db.Migrate036(t)
	db.Migrate061(t)
	addItem(t, db, "m1", "movie", "Anchor", 2000, 7)
	addItem(t, db, "m2", "movie", "Beacon", 2000, 7)
	show(t, db, "s", "Compass", [2]int{1, 1}, [2]int{1, 2})
	show(t, db, "t", "Delta", [2]int{1, 1})
	db.Exec(t, `UPDATE com_nalet_katalog_items SET min_age = 6, library_id = 'kids'`)
	db.Exec(t, `UPDATE com_nalet_katalog_items SET min_age = 16 WHERE id = 'm1'`)
	db.Exec(t, `UPDATE com_nalet_katalog_items SET min_age_override = 16 WHERE id = 's-1-2'`)
	db.Exec(t, `UPDATE com_nalet_katalog_items SET library_id = 'other' WHERE id = 't' OR parent_id = 't'`)
	views := map[string]int64{"m1": 9, "m2": 1, "s-1-1": 1, "s-1-2": 8, "t-1-1": 3}
	capped := WithLibraries(WithMaxAge(context.Background(), 12), []string{"kids"})
	if got := mostWatchedPage(t, st, capped, ListOpts{Type: "movie", Viewings: views}); got != "m2=1 of 1" {
		t.Errorf("films: %s", got)
	}
	if got := mostWatchedPage(t, st, capped, ListOpts{Type: "series", Viewings: views}); got != "s=1 of 1" {
		t.Errorf("series: %s", got)
	}
	free := context.Background()
	if got := mostWatchedPage(t, st, free, ListOpts{Type: "series", Viewings: views}); got != "s=4.5 t=3 of 2" {
		t.Errorf("uncapped: %s", got)
	}
}

// The last viewings sent come back, a series' the latest of the episodes its
// number counts (no special, none the viewer may not see), with how many titles
// of the whole filtered list were watched, on every page. A list whose caller
// sent none says neither.
func Test16C32ARankingSaysTheLastViewingsAndHowManyWereWatched(t *testing.T) {
	st, db := open(t)
	db.Migrate036(t)
	addItem(t, db, "m1", "movie", "Anchor", 2000, 7)
	addItem(t, db, "m2", "movie", "Beacon", 1990, 7)
	addItem(t, db, "m3", "movie", "Compass", 2000, 7)
	show(t, db, "s", "Delta", [2]int{0, 1}, [2]int{1, 1}, [2]int{1, 2}, [2]int{1, 3})
	show(t, db, "t", "Ember", [2]int{1, 1})
	show(t, db, "u", "Fjord", [2]int{0, 1})
	db.Exec(t, `UPDATE com_nalet_katalog_items SET min_age = 6`)
	db.Exec(t, `UPDATE com_nalet_katalog_items SET min_age_override = 16 WHERE id = 's-1-3'`)
	day := func(d int) time.Time { return time.Date(2020, time.January, d, 12, 0, 0, 0, time.UTC) }
	views := map[string]int64{"m1": 1, "m2": 2, "s-0-1": 1, "s-1-1": 1, "s-1-2": 1, "s-1-3": 1, "u-0-1": 1}
	viewed := map[string]time.Time{"m1": day(1), "m2": day(2), "m3": day(9), "s-0-1": day(8),
		"s-1-1": day(4), "s-1-2": day(3), "s-1-3": day(7), "u-0-1": day(5)}
	page := func(ctx context.Context, opts ListOpts) string {
		t.Helper()
		opts.Viewings, opts.ViewedAt = views, viewed
		res, err := st.ListItems(ctx, opts)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, it := range res.Items {
			last := "-"
			if it.LastViewedAt != nil {
				last = fmt.Sprint(it.LastViewedAt.UTC().Day())
			}
			out = append(out, it.ID+"@"+last)
		}
		if res.Watched == nil {
			t.Fatalf("no number of watched titles")
		}
		return fmt.Sprintf("%s: %d of %d", strings.Join(out, " "), *res.Watched, res.Total)
	}
	year := 2000
	capped := WithMaxAge(context.Background(), 12)
	for _, c := range []struct {
		name, want string
		ctx        context.Context
		opts       ListOpts
	}{
		{"films", "m2@2 m1@1 m3@-: 2 of 3", context.Background(), ListOpts{Type: "movie"}},
		{"films, a page past the watched", "m3@-: 2 of 3", context.Background(), ListOpts{Type: "movie", Offset: 2}},
		{"films, filtered", "m1@1 m3@-: 1 of 2", context.Background(), ListOpts{Type: "movie", YearMin: &year}},
		{"series", "s@7 t@- u@-: 1 of 3", context.Background(), ListOpts{Type: "series"}},
		{"series, capped", "s@4: 1 of 3", capped, ListOpts{Type: "series", Limit: 1}},
		{"series, past the end", ": 1 of 3", context.Background(), ListOpts{Type: "series", Offset: 5}},
	} {
		if got := page(c.ctx, c.opts); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	res, err := st.ListItems(context.Background(), ListOpts{Type: "series", Viewings: views})
	if err != nil {
		t.Fatal(err)
	}
	if res.Watched != nil || res.Items[0].LastViewedAt != nil {
		t.Errorf("no last viewings sent: %v %v", res.Watched, res.Items[0].LastViewedAt)
	}
}
