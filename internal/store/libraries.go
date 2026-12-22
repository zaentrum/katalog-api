package store

import (
	"context"
	"log/slog"
	"strings"
	"sync"
)

// A title belongs to one library of the catalog (katalog-manager's migration
// 061, com_nalet_katalog_items.library_id): a movie to a movies library, a
// series with its seasons and its episodes to one shows library, an item of
// another type (a track, an album) to none. A person may be limited to some
// libraries (WithLibraries), and every read made for them leaves out every
// title of another library and every item of none, as the rating cap leaves
// out what it does not allow (capFilter).

const librariesKey ctxKey = 1

// libraryColumn is the column migration 061 adds to an item: its library.
const libraryColumn = "library_id"

// WithLibraries is ctx for a person limited to the libraries ids: every read
// of the store made with it leaves out the titles of any other library, and
// the items of none, as if the catalog did not hold them (an item by id is
// ErrNotFound). No ids: every title is left out.
func WithLibraries(ctx context.Context, ids []string) context.Context {
	return context.WithValue(ctx, librariesKey, append([]string{}, ids...))
}

// librariesOf are the libraries a read is limited to, none of them for an
// empty list; limited is false for a person who sees every library.
func librariesOf(ctx context.Context) (ids []string, limited bool) {
	ids, limited = ctx.Value(librariesKey).([]string)
	return ids, limited
}

var catalogWithoutLibraries sync.Once

// libraryFilter is the condition that keeps, of the items i (fromItems), the
// ones of the libraries ctx is limited to, binding values with add; "" for a
// person who sees every library. An episode is always in its series' library;
// one that is not, or whose series is not there, is kept only when both are in
// the person's libraries, so a catalog that says two things of an episode
// shows less, never more. top says the query lists titles without a parent
// alone (capFilter), which have only their own. On a catalog without
// libraries (no migration 061, or a role that may not read its column) a
// limited person is served nothing, and the service says so once.
func (s *Store) libraryFilter(ctx context.Context, top bool, add func(any) string) (string, error) {
	ids, limited := librariesOf(ctx)
	switch {
	case !limited:
		return "", nil
	case len(ids) == 0:
		return "FALSE", nil
	}
	has, err := s.columns(ctx, "com_nalet_katalog_items", libraryColumn)
	if err != nil {
		return "", err
	}
	if !has[libraryColumn] {
		catalogWithoutLibraries.Do(func() {
			slog.Warn("the catalog keeps no libraries (katalog-manager's migration 061, or SELECT on its column, is " +
				"missing): a person limited to some libraries is served nothing until it does")
		})
		return "FALSE", nil
	}
	in := " = ANY (" + add(ids) + "::text[])"
	if top {
		return "i.library_id" + in, nil
	}
	return "i.library_id" + in + " AND (i.parent_id IS NULL OR par.library_id" + in + ")", nil
}

// capFilter is the condition that keeps what the viewer of ctx may be served
// of the items i (fromItems), binding values with add: what the rating cap
// allows (ratingFilter) of the libraries the viewer is limited to
// (libraryFilter); "" for a viewer with neither. Every read of the store that
// answers with titles, or counts them, goes through it. top says the query
// lists titles without a parent alone (films, series).
func (s *Store) capFilter(ctx context.Context, top bool, add func(any) string) (string, error) {
	library, err := s.libraryFilter(ctx, top, add)
	if err != nil {
		return "", err
	}
	rating, err := s.ratingFilter(ctx, top, add)
	if err != nil {
		return "", err
	}
	var conds []string
	for _, c := range []string{library, rating} {
		if c != "" {
			conds = append(conds, c)
		}
	}
	return strings.Join(conds, " AND "), nil
}
