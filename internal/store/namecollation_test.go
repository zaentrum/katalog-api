package store

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/zaentrum/katalog-api/internal/store/storetest"
)

// Names are ordered in ICU's root order, whatever the database's locale: an
// accented letter stands beside its plain one, not after "z", and a capital
// beside its small one.

// accented are names in the order they are listed in. Compared by their bytes
// they stand as "Zebra", "apple", "Ägypten", "Ångström", "Élan".
var accented = []string{"Ägypten", "Ångström", "apple", "Élan", "Zebra"}

// accentedCatalog is a catalog whose database compares text by its bytes, with
// a film, a person and a genre of each of the names, all else alike. The ids
// sort against the order listed. One film has no sort title.
func accentedCatalog(t *testing.T) (*Store, *storetest.DB) {
	t.Helper()
	st, db := open(t)
	byteOrdered(t, db)
	db.Exec(t, `ALTER TABLE com_nalet_katalog_people ALTER COLUMN name TYPE varchar(255) COLLATE "C"`)
	db.Exec(t, `ALTER TABLE com_nalet_katalog_genres ALTER COLUMN name TYPE varchar(80) COLLATE "C"`)
	db.Exec(t, `INSERT INTO com_nalet_katalog_items (id, type, title, sorttitle, year, rating) VALUES
		('hub', 'series', 'Hub', 'hub', 2000, 5.0)`)
	for i, name := range accented {
		id := fmt.Sprintf("m%d", len(accented)-i)
		db.Exec(t, `INSERT INTO com_nalet_katalog_items (id, type, title, sorttitle, year, rating)
			VALUES ($1, 'movie', $2::text, lower($2::text), 2000, 5.0)`, id, "Reel "+name)
		db.Exec(t, `INSERT INTO com_nalet_katalog_genres (id, name) VALUES ($1, $2)`, "g"+id, name)
		db.Exec(t, `INSERT INTO com_nalet_katalog_itemgenres (id, item_id, genre_id) VALUES ($1, 'hub', $2)`, "ig"+id, "g"+id)
		credit(t, db, "hub", name+" Person", "actor")
		credit(t, db, "m1", "Some One", "actor")
		credit(t, db, id, "Every Film", "director")
	}
	db.Exec(t, `UPDATE com_nalet_katalog_items SET sorttitle = NULL WHERE title = 'Reel Ångström'`)
	return st, db
}

// named is the titles without their first word, joined.
func named(items []Item) string {
	names := make([]string, len(items))
	for i, it := range items {
		names[i] = strings.TrimPrefix(it.Title, "Reel ")
	}
	return strings.Join(names, " ")
}

func TestTitlesAreOrderedByNameWhateverTheDatabasesLocale(t *testing.T) {
	ctx := context.Background()
	want := strings.Join(accented, " ")
	lists := func(t *testing.T, st *Store, cases map[string]ListOpts) {
		t.Helper()
		for name, opts := range cases {
			res, err := st.ListItems(ctx, opts)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if got := named(res.Items); got != want {
				t.Errorf("%s: %q, want %q", name, got, want)
			}
		}
	}
	filtered := ListOpts{Type: "movie", Query: "reel", TitleContains: "reel"}

	t.Run("lists", func(t *testing.T) {
		st, db := accentedCatalog(t)
		db.Exec(t, `ALTER TABLE com_nalet_katalog_items ADD COLUMN search_vector tsvector
			GENERATED ALWAYS AS (to_tsvector('simple', 'reel')) STORED`)
		lists(t, st, map[string]ListOpts{
			"by title":                  {Type: "movie"},
			"ties of the rating":        {Type: "movie", Sort: "rating"},
			"ties of the year":          {Type: "movie", Sort: "year"},
			"ties of a filtered search": filtered,
			"ties of a ranked search":   {Type: "movie", Query: "reel"},
			"ties of the most watched":  {Type: "movie", Viewings: map[string]int64{}},
		})

		person, err := st.GetPerson(ctx, personID("Every Film"), 10, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := named(person.Items); got != want {
			t.Errorf("ties of a person's titles: %q, want %q", got, want)
		}

		for _, limit := range []int{1, 2} {
			var got []Item
			for offset := 0; offset < len(accented); offset += limit {
				res, err := st.ListItems(ctx, ListOpts{Type: "movie", Limit: limit, Offset: offset})
				if err != nil {
					t.Fatal(err)
				}
				got = append(got, res.Items...)
			}
			if s := named(got); s != want {
				t.Errorf("pages of %d: %q, want %q", limit, s, want)
			}
		}
	})

	t.Run("with the search indexes", func(t *testing.T) {
		st, db := accentedCatalog(t)
		db.Migrate046(t)
		db.Migrate049(t)
		lists(t, st, map[string]ListOpts{"ties of a filtered search": filtered})
	})

	// The ranked search of a catalog with the search indexes ties titles that
	// are as close to the query by the title.
	t.Run("ranked with the search indexes", func(t *testing.T) {
		st, db := open(t)
		byteOrdered(t, db)
		db.Migrate046(t)
		db.Migrate049(t)
		db.Exec(t, `INSERT INTO com_nalet_katalog_items (id, type, title, sorttitle, rating) VALUES
			('m1', 'movie', 'Reel Zq', 'reel zq', 5.0), ('m2', 'movie', 'Reel Äq', 'reel äq', 5.0)`)
		res, err := st.SearchItems(ctx, SearchOpts{Query: "reel"})
		if err != nil {
			t.Fatal(err)
		}
		if got := named(res.Items); got != "Äq Zq" {
			t.Errorf("%q, want %q", got, "Äq Zq")
		}
	})
}

func TestGenresAndPeopleAreOrderedByNameWhateverTheDatabasesLocale(t *testing.T) {
	ctx := context.Background()
	want := strings.Join(accented, " ")
	people := strings.Join(accented, " Person, ") + " Person"
	st, _ := accentedCatalog(t)

	genres, err := st.ListGenres(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(genres, " "); got != want {
		t.Errorf("genres: %q, want %q", got, want)
	}

	it, err := st.GetItemWithIncludes(ctx, "hub", IncludeOpts{Genres: true, People: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(it.Genres, " "); got != want {
		t.Errorf("a title's genres: %q, want %q", got, want)
	}
	var cast []string
	for _, c := range it.Cast {
		cast = append(cast, c.Name)
	}
	if got := strings.Join(cast, ", "); got != people {
		t.Errorf("cast: %q, want %q", got, people)
	}

	found := func(name string, list []Person, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var got []string
		for _, p := range list {
			got = append(got, p.Name)
		}
		if s := strings.Join(got, ", "); s != people {
			t.Errorf("%s: %q, want %q", name, s, people)
		}
	}
	list, err := st.SearchPeople(ctx, "person", 10)
	found("people", list, err)
}

// The ranked search of people ties those as close to the query by their names.
func TestRankedPeopleAreTiedByNameWhateverTheDatabasesLocale(t *testing.T) {
	st, db := open(t)
	db.Exec(t, `ALTER TABLE com_nalet_katalog_people ALTER COLUMN name TYPE varchar(255) COLLATE "C"`)
	db.Migrate030(t)
	db.Migrate046(t)
	db.Migrate049(t)
	addItem(t, db, "m1", "movie", "Reel", 2000, 5.0)
	for _, name := range []string{"Zx Person", "Bx Person", "Äx Person"} {
		credit(t, db, "m1", name, "actor")
	}
	list, err := st.SearchPeopleRanked(context.Background(), "person", 10)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range list {
		got = append(got, p.Name)
	}
	if s := strings.Join(got, ", "); s != "Äx Person, Bx Person, Zx Person" {
		t.Errorf("%q, want %q", s, "Äx Person, Bx Person, Zx Person")
	}
}
