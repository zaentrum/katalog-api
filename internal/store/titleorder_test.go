package store

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/zaentrum/katalog-api/internal/store/storetest"
)

// A title whose sort title was emptied is listed where its title belongs: by
// its title in lower case, as sort titles are made.

// emptied are the two ways a sort title is empty.
var emptied = []struct{ name, value string }{{"none", "NULL"}, {"empty text", "''"}}

// byteOrdered makes the titles and sort titles compare by their bytes, as a
// database does whose locale orders no text: a capital before every small
// letter. So a title read without lower() stands in the wrong place here,
// whatever the test database's locale.
func byteOrdered(t *testing.T, db *storetest.DB) {
	t.Helper()
	db.Exec(t, `ALTER TABLE com_nalet_katalog_items
		ALTER COLUMN title TYPE varchar(255) COLLATE "C",
		ALTER COLUMN sorttitle TYPE varchar(255) COLLATE "C"`)
}

// emptiedCatalog holds, of films and of series, Alpha, Beta without a sort
// title and Gamma, alike in all a list orders by before the title. Their ids
// sort against their titles. One person is credited on each film.
func emptiedCatalog(t *testing.T, empty string) (*Store, *storetest.DB) {
	t.Helper()
	st, db := open(t)
	byteOrdered(t, db)
	db.Exec(t, `INSERT INTO com_nalet_katalog_items (id, type, title, sorttitle, year, rating) VALUES
		('m3', 'movie', 'Reel Alpha', 'reel alpha', 2000, 5.0),
		('m2', 'movie', 'Reel Beta', `+empty+`, 2000, 5.0),
		('m1', 'movie', 'Reel Gamma', 'reel gamma', 2000, 5.0),
		('s3', 'series', 'Show Alpha', 'show alpha', 2000, 5.0),
		('s2', 'series', 'Show Beta', `+empty+`, 2000, 5.0),
		('s1', 'series', 'Show Gamma', 'show gamma', 2000, 5.0)`)
	for _, id := range []string{"m1", "m2", "m3"} {
		credit(t, db, id, "Some One", "actor")
	}
	return st, db
}

func TestAnEmptiedSortTitleIsListedByTheTitle(t *testing.T) {
	const films, series = "m3 m2 m1 (3)", "s3 s2 s1 (3)"
	for _, e := range emptied {
		t.Run(e.name, func(t *testing.T) {
			st, db := emptiedCatalog(t, e.value)
			// What a search of a catalog without migration 049 reads; over the
			// title alone here, so that these titles rank alike.
			db.Exec(t, `ALTER TABLE com_nalet_katalog_items ADD COLUMN search_vector tsvector
				GENERATED ALWAYS AS (to_tsvector('simple', title)) STORED`)
			for _, c := range []struct {
				name string
				opts ListOpts
				want string
			}{
				{"by default", ListOpts{Type: "movie"}, films},
				{"by title", ListOpts{Type: "movie", Sort: "title"}, films},
				{"ties of the rating", ListOpts{Type: "movie", Sort: "rating"}, films},
				{"ties of the year", ListOpts{Type: "movie", Sort: "year"}, films},
				{"ties of a search with a filter", ListOpts{Type: "movie", Query: "reel", TitleContains: "reel"}, films},
				{"ties of a ranked search", ListOpts{Type: "movie", Query: "reel"}, films},
				{"ties of the most watched films", ListOpts{Type: "movie", Viewings: map[string]int64{}}, films},
				{"ties of the most watched series", ListOpts{Type: "series", Viewings: map[string]int64{}}, series},
			} {
				if got := listed(t, st, c.opts); got != c.want {
					t.Errorf("%s: %q, want %q", c.name, got, c.want)
				}
			}

			person, err := st.GetPerson(context.Background(), personID("Some One"), 10, nil)
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, it := range person.Items {
				ids = append(ids, it.ID)
			}
			if got := strings.Join(ids, " "); got != "m3 m2 m1" {
				t.Errorf("ties of a person's titles: %q, want %q", got, "m3 m2 m1")
			}
		})
	}
}

// Titles that share what they are ordered by, one by its sort title and others
// by their title, are each on one page: no title twice, none missed.
func TestPagesOfTitlesThatShareTheirPlace(t *testing.T) {
	st, db := open(t)
	byteOrdered(t, db)
	db.Exec(t, `INSERT INTO com_nalet_katalog_items (id, type, title, sorttitle, year, rating) VALUES
		('m7', 'movie', 'Reel Alpha', 'reel alpha', 2000, 5.0),
		('m5', 'movie', 'Reel Beta', NULL, 2000, 5.0),
		('m3', 'movie', 'REEL BETA', '', 2000, 5.0),
		('m6', 'movie', 'Reel Beta', 'reel beta', 2000, 5.0),
		('m2', 'movie', 'reel beta', NULL, 2000, 5.0),
		('m4', 'movie', 'Another Name', 'reel beta', 2000, 5.0),
		('m1', 'movie', 'Reel Gamma', 'reel gamma', 2000, 5.0)`)
	const want = "m7 m2 m3 m4 m5 m6 m1"
	for _, opts := range []ListOpts{
		{Type: "movie"},
		{Type: "movie", Sort: "rating"},
		{Type: "movie", Sort: "year"},
		{Type: "movie", Viewings: map[string]int64{}},
	} {
		for _, limit := range []int{1, 2, 3} {
			t.Run(fmt.Sprintf("sort %q viewings %v limit %d", opts.Sort, opts.Viewings != nil, limit), func(t *testing.T) {
				var got []string
				for offset := 0; offset < 7; offset += limit {
					opts.Limit, opts.Offset = limit, offset
					res, err := st.ListItems(context.Background(), opts)
					if err != nil {
						t.Fatal(err)
					}
					for _, it := range res.Items {
						got = append(got, it.ID)
					}
				}
				if s := strings.Join(got, " "); s != want {
					t.Errorf("pages %q, want %q", s, want)
				}
			})
		}
	}
}

// The ties of a search with a filter, on a catalog whose titles a search reads
// by their words (migration 049).
func TestAnEmptiedSortTitleTiesASearchByTheTitle(t *testing.T) {
	for _, e := range emptied {
		t.Run(e.name, func(t *testing.T) {
			st, db := emptiedCatalog(t, e.value)
			db.Migrate046(t)
			db.Migrate049(t)
			opts := ListOpts{Type: "movie", Query: "reel", TitleContains: "reel"}
			if got := listed(t, st, opts); got != "m3 m2 m1 (3)" {
				t.Errorf("%q, want %q", got, "m3 m2 m1 (3)")
			}
		})
	}
}
