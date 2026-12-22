package store

import (
	"context"
	"testing"
	"time"
)

// 6.C27: a series' episodes say when the catalog got each, an episode without
// a date says none, and no other read says one.
func Test6C27ASeriesEpisodesSayWhenTheyWereAdded(t *testing.T) {
	st, db := open(t)
	db.Exec(t, `INSERT INTO com_nalet_katalog_items (id, type, title, parent_id, seasonnumber, episodenumber, createdat) VALUES
		('s1', 'series', 'Harbour Nights', NULL, NULL, NULL, '2025-01-01 10:00:00'),
		('e1', 'episode', 'One', 's1', 1, 1, '2026-11-05 18:30:00.25'),
		('e2', 'episode', 'Two', 's1', 1, 2, NULL)`)
	ctx := context.Background()
	eps, err := st.ListEpisodesBySeries(ctx, "s1")
	if err != nil || len(eps) != 2 {
		t.Fatalf("episodes: %v %v, want two", eps, err)
	}
	want := time.Date(2026, 11, 5, 18, 30, 0, 250_000_000, time.UTC)
	if got := eps[0].AddedAt; got == nil || !got.Equal(want) {
		t.Errorf("e1 was added %v, want %v", got, want)
	}
	if got := eps[1].AddedAt; got != nil {
		t.Errorf("e2, without a date, was added %v", got)
	}
	it, err := st.GetItem(ctx, "e1")
	if err != nil || it.AddedAt != nil {
		t.Errorf("e1 by id: %v %v, want no date", it.AddedAt, err)
	}
}
