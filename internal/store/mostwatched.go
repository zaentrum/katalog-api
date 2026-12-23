package store

import (
	"context"
	"time"
)

// 5.C23: films and series in the order of how often they were watched. The
// catalog holds no viewings: the caller, who keeps them, sends how many each
// title has (ListOpts.Viewings, an episode's its own), and the catalog, which
// knows what belongs to a series and what the viewer may see, ranks, filters
// and pages. A title's number is the one the list is ordered by:
//
//   - a film: its viewings;
//   - a series: the viewings of its episodes divided by the number of its
//     episodes, to one decimal. Specials (season 0) are left out of both, and
//     so is every episode the viewer may not see (capFilter).
//
// The most comes first, titles never watched last, and ties go by title as
// the title sort orders them. Series that show the same number are tied
// whatever their exact averages, so that number and order agree; one watched
// so little that its number is 0 still comes before those never watched.
//
// A caller that also sends when each title was last viewed (ListOpts.ViewedAt)
// is told each watched title's last viewing, a series' the latest among the
// episodes counted above, and how many titles of the list were watched: so it
// needs no series' episode list, and no page past the ones it shows.

// ranking is what a list's query needs to be in the order of the most watched:
// the join that reads each title's viewings, the columns of its number and of
// its last viewing, the condition a watched title meets, and the order.
type ranking struct {
	join, times, last, watched, order string
}

// mostWatched is what ListItems adds to a list of films or series to order it
// by opts.Viewings, binding values with add.
func (s *Store) mostWatched(ctx context.Context, opts ListOpts, add func(any) string) (ranking, error) {
	ids := make([]string, 0, len(opts.Viewings))
	counts := make([]int64, 0, len(opts.Viewings))
	viewed := make([]*time.Time, 0, len(opts.Viewings))
	for id, n := range opts.Viewings {
		if n > 0 {
			ids = append(ids, id)
			counts = append(counts, n)
			var last *time.Time
			if at, ok := opts.ViewedAt[id]; ok {
				last = &at
			}
			viewed = append(viewed, last)
		}
	}
	sent := "unnest(" + add(ids) + "::text[], " + add(counts) + "::bigint[], " +
		add(viewed) + "::timestamptz[]) AS v(id, n, seen)"
	const byTitle = ", i.sorttitle ASC NULLS LAST, i.id ASC"
	if opts.Type == "movie" {
		return ranking{
			join:    "LEFT JOIN " + sent + " ON v.id = i.id",
			times:   "COALESCE(v.n, 0)::float8",
			last:    "v.seen",
			watched: "v.n IS NOT NULL",
			order:   "COALESCE(v.n, 0) DESC" + byTitle,
		}, nil
	}
	// The episodes the viewer may see, held to its cap and libraries as the
	// series' episode list is.
	capped, err := s.capFilter(ctx, false, add)
	if err != nil {
		return ranking{}, err
	}
	if capped != "" {
		capped = " AND " + capped
	}
	join := `LEFT JOIN (
		SELECT i.parent_id AS id,
			round(sum(COALESCE(v.n, 0)) / count(*), 1) AS times,
			sum(COALESCE(v.n, 0)) > 0 AS watched,
			max(v.seen) AS seen
		` + fromItems + `
		LEFT JOIN ` + sent + ` ON v.id = i.id
		WHERE i.type = 'episode' AND i.seasonnumber IS DISTINCT FROM 0` + capped + `
		GROUP BY i.parent_id
	) w ON w.id = i.id`
	return ranking{
		join:    join,
		times:   "COALESCE(w.times, 0)::float8",
		last:    "w.seen",
		watched: "w.watched",
		order:   "COALESCE(w.watched, FALSE) DESC, COALESCE(w.times, 0) DESC" + byTitle,
	}, nil
}
