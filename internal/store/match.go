package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// TitleMatch says which match a movie, a series or an episode has, an episode's
// its series', and what an admin last answered to it (katalog-manager's
// migrations 090, 093 and 094, change K.C52): what chino-api tells apart with
// whether somebody's "this is the wrong movie" is still of this match. It names
// neither the match nor who answered.
type TitleMatch struct {
	// Of is whose match it is: the title's own id, an episode's series', "" for an
	// episode of no series. Two series' matches can have the same revision.
	Of string `json:"of"`
	// Revision rises with each new match; 0 for a title that never had one.
	Revision int `json:"revision"`
	// Answered is "checked" after an answer that the match is right, or that the
	// file is a part of it; "corrected" once the title is described by hand; nil
	// where nobody answered.
	Answered *string `json:"answered"`
	// At is when, the title's last answer whatever became of its file since; nil
	// with Answered.
	At *time.Time `json:"at"`
}

const (
	matchesTable      = "com_nalet_katalog_matches"
	matchAnswersTable = "com_nalet_katalog_matchanswers"
)

var (
	matchColumns       = []string{"item_id", "revision", "described"}
	matchAnswerColumns = []string{"item_id", "answeredat"}
)

// withMatch sets the TitleMatch of each of items that is a movie, a series or an
// episode, in one query for all of them. It reads what katalog-manager's
// katalog_match_said does, by which the manager tells one match from another: the
// two are changed together. On a catalog without the tables, and while this role
// may not read them, no item says any; they are read as soon as it may, without a
// restart.
func (s *Store) withMatch(ctx context.Context, items []Item) error {
	if len(items) == 0 {
		return nil
	}
	for table, cols := range map[string][]string{matchesTable: matchColumns, matchAnswersTable: matchAnswerColumns} {
		if has, err := s.columns(ctx, table, cols...); err != nil || !all(has, cols...) {
			return err
		}
	}
	ids := make([]string, len(items))
	for i := range items {
		ids[i] = items[i].ID
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT i.id, COALESCE(o.id, ''), COALESCE(m.revision, 0), GREATEST(a.answeredat, m.described),
			COALESCE(m.described >= a.answeredat, m.described IS NOT NULL)
		FROM com_nalet_katalog_items i
		LEFT JOIN com_nalet_katalog_items p ON p.id = i.parent_id
		LEFT JOIN com_nalet_katalog_items g ON g.id = p.parent_id
		CROSS JOIN LATERAL (SELECT CASE WHEN i.type <> 'episode' THEN i.id
			WHEN p.type = 'series' THEN p.id WHEN g.type = 'series' THEN g.id END AS id) o
		LEFT JOIN `+matchesTable+` m ON m.item_id = o.id
		LEFT JOIN `+matchAnswersTable+` a ON a.item_id = i.id
		WHERE i.id = ANY($1::text[]) AND i.type IN ('movie', 'series', 'episode')`, ids)
	if err != nil {
		return fmt.Errorf("the match of %d items: %w", len(ids), err)
	}
	byItem := map[string]*TitleMatch{}
	var id, of string
	var revision int
	var at *time.Time
	var byHand bool
	if _, err := pgx.ForEachRow(rows, []any{&id, &of, &revision, &at, &byHand}, func() error {
		m := &TitleMatch{Of: of, Revision: revision}
		if at != nil {
			utc, answered := at.UTC(), "checked"
			if byHand {
				answered = "corrected"
			}
			m.At, m.Answered = &utc, &answered
		}
		byItem[id] = m
		return nil
	}); err != nil {
		return fmt.Errorf("the match of %d items: %w", len(ids), err)
	}
	for i := range items {
		items[i].TitleMatch = byItem[items[i].ID]
	}
	return nil
}
