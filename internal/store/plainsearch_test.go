package store

import "testing"

// A catalog with neither the search indexes (migration 049) nor search_vector
// matches a title by its text. A search with a filter or an order of its own
// has no rank there, and is ordered by how the title matched and by its name.
func TestASearchWithAFilterNeedsNoSearchVector(t *testing.T) {
	st, db := open(t)
	db.Exec(t, `INSERT INTO com_nalet_katalog_items (id, type, title, sorttitle, year) VALUES
		('m1', 'movie', 'The Reel', 'the reel', 2000),
		('m2', 'movie', 'Reel Two', 'reel two', 2000),
		('m3', 'movie', 'Reel One', 'reel one', 2000),
		('m4', 'movie', 'Reel', 'reel', 2000),
		('m5', 'movie', 'Harbour', 'harbour', 2000)`)
	year := 2000
	for name, opts := range map[string]ListOpts{
		"a title filter": {Type: "movie", Query: "reel", TitleContains: "reel"},
		"a year":         {Type: "movie", Query: "reel", YearMin: &year},
		"of every type":  {Query: "reel"},
	} {
		if got, want := listed(t, st, opts), "m4 m3 m2 m1 (4)"; got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}
