package store

import (
	"context"
	"testing"
)

// Change 12.C10: a title asked for by id, and what a stream service is told of
// it, say the language it was made in; an episode's is its series'; a title
// nothing is known of says none, as every title does on a catalog without the
// column.
func Test12_C10ATitleSaysTheLanguageItWasMadeIn(t *testing.T) {
	st, db := open(t)
	addItem(t, db, "m1", "movie", "A Film", 2001, 7)
	addItem(t, db, "m2", "movie", "Named None", 2002, 7)
	addItem(t, db, "m3", "movie", "Never Read", 2003, 7)
	addItem(t, db, "s1", "series", "A Show", 2010, 8)
	db.Exec(t, `INSERT INTO com_nalet_katalog_items (id, type, title, parent_id) VALUES
		('season', 'season', 'Season 1', 's1'), ('e1', 'episode', 'Pilot', 's1'), ('e2', 'episode', 'Second', 'season')`)

	check := func(when string, want map[string]string) {
		t.Helper()
		for id, language := range want {
			it, err := st.GetItem(context.Background(), id)
			if err != nil {
				t.Fatalf("%s: item %s: %v", when, id, err)
			}
			p, err := st.Playback(context.Background(), id)
			if err != nil {
				t.Fatalf("%s: playback of %s: %v", when, id, err)
			}
			if it.OriginalLanguage != language || p.OriginalLanguage != language {
				t.Errorf("%s: %s: the item says %q, its playback %q, want %q",
					when, id, it.OriginalLanguage, p.OriginalLanguage, language)
			}
		}
	}

	check("before 069", map[string]string{"m1": "", "s1": "", "e1": ""})
	db.Migrate069(t) // while the service is up
	db.Exec(t, `UPDATE com_nalet_katalog_items SET originallanguage =
		CASE id WHEN 'm1' THEN 'deu' WHEN 'm2' THEN 'und' WHEN 's1' THEN 'jpn' END`)
	check("after 069", map[string]string{"m1": "deu", "m2": "", "m3": "", "s1": "jpn", "e1": "jpn", "e2": "jpn"})

	wire := playbackOf(t, st, "m3")
	if want := `{"itemId":"m3","type":"movie","package":null,"previous":[],"original":null}`; wire != want {
		t.Errorf("a title of no known language on the wire: %s, want %s", wire, want)
	}
}
