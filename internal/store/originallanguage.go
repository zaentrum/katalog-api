package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// A title's original language (katalog-manager's migration 069): the one it
// was made in, as the reference database says it, an ISO 639-2 code ("eng",
// "deu"; zxx for a title without dialogue). A movie and a series carry their
// own; an episode was made in its series', the series it is under or under a
// season of.

// originalLanguageColumn is the column 069 adds to the items.
const originalLanguageColumn = "originallanguage"

// originalLanguageOf is the original language of the item id, "" when nothing
// says it: none read yet, und (read, and the reference database names none),
// an episode of a series without one, a catalog without 069, or a role that
// may not read its column.
func (s *Store) originalLanguageOf(ctx context.Context, id string) (string, error) {
	has, err := s.columns(ctx, "com_nalet_katalog_items", originalLanguageColumn)
	if err != nil || !has[originalLanguageColumn] {
		return "", err
	}
	var language string
	err = s.Pool.QueryRow(ctx, `
		SELECT COALESCE(NULLIF(CASE
			WHEN i.type <> 'episode' THEN i.originallanguage
			WHEN par.type = 'series' THEN par.originallanguage
			ELSE up.originallanguage END, 'und'), '')
		FROM com_nalet_katalog_items i
		LEFT JOIN com_nalet_katalog_items par ON par.id = i.parent_id
		LEFT JOIN com_nalet_katalog_items up ON up.id = par.parent_id AND up.type = 'series'
		WHERE i.id = $1`, id).Scan(&language)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("original language of %s: %w", id, err)
	}
	return language, nil
}
