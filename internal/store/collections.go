package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// A collection is a set of films and series that belong together, in an order
// (katalog-manager's migration 070). It is the catalog's, not a person's, but
// what a person is given of it is held to what they may be served (capFilter):
// a collection is there for them only when they may be served minTitles of its
// titles, its count and a title's place in it are counted over those alone,
// and any other collection is as one there is not.
//
// On a catalog without migration 070, or with a role that may not read its
// tables, there is no collection; they are read as soon as they are there,
// without a restart (schema.go).

// minTitles is how many of a collection's titles a person must be able to be
// served to be given the collection.
const minTitles = 2

// Collection is one collection of a page of them. Count is how many of its
// titles the person may be served.
type Collection struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Count       int    `json:"count"`
	HasPoster   bool   `json:"has_poster"`
	HasBackdrop bool   `json:"has_backdrop"`
}

// CollectionList is a page of collections; Total is how many the person is
// given in all.
type CollectionList struct {
	Collections []Collection `json:"collections"`
	Total       int          `json:"total"`
	Limit       int          `json:"limit"`
	Offset      int          `json:"offset"`
}

// CollectionDetail is a collection with its titles in its order, those the
// person may be served, each as a list answers it. Description is omitted when
// it has none.
type CollectionDetail struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Count       int    `json:"count"`
	HasPoster   bool   `json:"has_poster"`
	HasBackdrop bool   `json:"has_backdrop"`
	Items       []Item `json:"items"`
}

// ItemCollection is a collection a title is in: how many of its titles the
// person may be served, and the title's place among those, 1 for the first.
type ItemCollection struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Count    int    `json:"count"`
	Position int    `json:"position"`
}

// collectionColumns are the columns of migration 070's tables this service
// reads.
var collectionColumns = []struct {
	table string
	cols  []string
}{
	{"com_nalet_katalog_collections", []string{"id", "name", "description"}},
	{"com_nalet_katalog_collectionitems", []string{"collection_id", "item_id", "position"}},
	{"com_nalet_katalog_collectionartwork", []string{"collection_id", "kind", "bytes"}},
}

// collected reports whether the catalog keeps collections: it has the tables
// of migration 070 and this role may read them.
func (s *Store) collected(ctx context.Context) (bool, error) {
	for _, t := range collectionColumns {
		has, err := s.columns(ctx, t.table, t.cols...)
		if err != nil || !all(has, t.cols...) {
			return false, err
		}
	}
	return true, nil
}

// inCollections is where the titles i of the collections ci are read from,
// those the viewer of ctx may be served alone (capFilter), binding values with
// add. Every read of a collection's titles, or count of them, goes through it.
func (s *Store) inCollections(ctx context.Context, add func(any) string) (string, error) {
	held, err := s.capFilter(ctx, false, add)
	if err != nil {
		return "", err
	}
	if held == "" {
		held = "TRUE"
	}
	return `FROM com_nalet_katalog_collectionitems ci
		JOIN com_nalet_katalog_items i ON i.id = ci.item_id
		LEFT JOIN com_nalet_katalog_items par ON par.id = i.parent_id
		WHERE ` + held, nil
}

// collectionOrder is the order of a collection's titles.
const collectionOrder = `ci.position, ci.item_id`

// byCollectionName is the order collections c are listed in, whatever the
// database's locale: katalog-manager's.
const byCollectionName = `c.name COLLATE pg_catalog."und-x-icu", c.id`

// hasPicture is whether the collection c has a picture of the kind.
func hasPicture(kind string) string {
	return `EXISTS (SELECT 1 FROM com_nalet_katalog_collectionartwork a
		WHERE a.collection_id = c.id AND a.kind = '` + kind + `' AND octet_length(a.bytes) > 0)`
}

// ListCollections is a page of the collections the viewer of ctx is given, by
// name.
func (s *Store) ListCollections(ctx context.Context, limit, offset int) (CollectionList, error) {
	if s == nil || s.Pool == nil {
		return CollectionList{}, ErrNoPool
	}
	limit, offset = pageOf(limit, offset)
	out := CollectionList{Collections: []Collection{}, Limit: limit, Offset: offset}
	if ok, err := s.collected(ctx); err != nil || !ok {
		return out, err
	}
	var args []any
	add := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	titles, err := s.inCollections(ctx, add)
	if err != nil {
		return CollectionList{}, err
	}
	// The total stands beside each row of the page, and alone on a page past
	// the end, so that both are of one read.
	rows, err := s.Pool.Query(ctx, `
		WITH given AS (
			SELECT ci.collection_id AS id, count(*)::int AS titles
			`+titles+`
			GROUP BY ci.collection_id HAVING count(*) >= `+add(minTitles)+`
		), page AS (
			SELECT c.id, c.name, given.titles, row_number() OVER (ORDER BY `+byCollectionName+`) AS place
			FROM given JOIN com_nalet_katalog_collections c ON c.id = given.id
			ORDER BY place LIMIT `+add(limit)+` OFFSET `+add(offset)+`
		)
		SELECT n.total, c.id, c.name, c.titles, `+hasPicture("poster")+`, `+hasPicture("backdrop")+`
		FROM (SELECT count(*)::int AS total FROM given) n LEFT JOIN page c ON TRUE
		ORDER BY c.place`, args...)
	if err != nil {
		return CollectionList{}, fmt.Errorf("list collections: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			c        Collection
			id, name *string
			count    *int
		)
		if err := rows.Scan(&out.Total, &id, &name, &count, &c.HasPoster, &c.HasBackdrop); err != nil {
			return CollectionList{}, fmt.Errorf("list collections: %w", err)
		}
		if id == nil {
			continue // a page past the end
		}
		c.ID, c.Name, c.Count = *id, *name, *count
		out.Collections = append(out.Collections, c)
	}
	if err := rows.Err(); err != nil {
		return CollectionList{}, fmt.Errorf("list collections: %w", err)
	}
	return out, nil
}

// GetCollection is the collection id with its titles. ErrNotFound when there is
// none, and when the viewer of ctx is not given it: its titles are read first,
// so nothing else of such a collection is.
func (s *Store) GetCollection(ctx context.Context, id string) (CollectionDetail, error) {
	if s == nil || s.Pool == nil {
		return CollectionDetail{}, ErrNoPool
	}
	if ok, err := s.collected(ctx); err != nil {
		return CollectionDetail{}, err
	} else if !ok {
		return CollectionDetail{}, ErrNotFound
	}
	items, err := s.titlesOf(ctx, id)
	if err != nil {
		return CollectionDetail{}, fmt.Errorf("titles of collection %s: %w", id, err)
	}
	if len(items) < minTitles {
		return CollectionDetail{}, ErrNotFound
	}
	out := CollectionDetail{ID: id, Count: len(items), Items: items}
	err = s.Pool.QueryRow(ctx, `SELECT c.name, COALESCE(c.description, ''), `+hasPicture("poster")+`, `+hasPicture("backdrop")+`
		FROM com_nalet_katalog_collections c WHERE c.id = $1`, id).
		Scan(&out.Name, &out.Description, &out.HasPoster, &out.HasBackdrop)
	if errors.Is(err, pgx.ErrNoRows) {
		return CollectionDetail{}, ErrNotFound // deleted since its titles were read
	}
	if err != nil {
		return CollectionDetail{}, fmt.Errorf("collection %s: %w", id, err)
	}
	return out, s.withExternalIDs(ctx, out.Items)
}

// titlesOf are the titles of the collection id the viewer of ctx may be served,
// in its order.
func (s *Store) titlesOf(ctx context.Context, id string) ([]Item, error) {
	cols, _, err := s.itemSelect(ctx)
	if err != nil {
		return nil, err
	}
	args := []any{id}
	titles, err := s.inCollections(ctx, func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	})
	if err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT `+cols+` `+titles+` AND ci.collection_id = $1 ORDER BY `+collectionOrder, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Item, error) { return scanItem(r) })
}

// listCollectionsFor are the collections of the title itemID the viewer of ctx
// is given, by name; none for a title in none.
func (s *Store) listCollectionsFor(ctx context.Context, itemID string) ([]ItemCollection, error) {
	if ok, err := s.collected(ctx); err != nil || !ok {
		return nil, err
	}
	args := []any{itemID, minTitles}
	titles, err := s.inCollections(ctx, func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	})
	if err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT c.id, c.name, held.titles, held.place
		FROM (
			SELECT ci.collection_id, ci.item_id,
			       (count(*) OVER (PARTITION BY ci.collection_id))::int AS titles,
			       (row_number() OVER (PARTITION BY ci.collection_id ORDER BY `+collectionOrder+`))::int AS place
			`+titles+`
			  AND ci.collection_id IN (SELECT m.collection_id FROM com_nalet_katalog_collectionitems m WHERE m.item_id = $1)
		) held
		JOIN com_nalet_katalog_collections c ON c.id = held.collection_id
		WHERE held.item_id = $1 AND held.titles >= $2
		ORDER BY `+byCollectionName, args...)
	if err != nil {
		return nil, fmt.Errorf("collections of %s: %w", itemID, err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[ItemCollection])
	if err != nil {
		return nil, fmt.Errorf("collections of %s: %w", itemID, err)
	}
	return out, nil
}
