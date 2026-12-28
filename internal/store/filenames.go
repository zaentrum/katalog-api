package store

import (
	"context"
	"encoding/json"
	"maps"

	"github.com/zaentrum/katalog-api/internal/names"
)

// The paths of the records are full paths in katalog-manager's container. Who
// asks for names is told a file by its volume and the path on it (change L.C38 of
// the specification): this service mounts nothing, and reads where katalog-manager
// has each volume (its migration 083, com_nalet_katalog_volumes) in the statement
// that reads the path, so that the two belong together.

// Places are where katalog-manager has its volumes, as the statements of one
// answer read them.
type Places struct {
	at    map[string]string
	mixed bool
}

type placesKey struct{}

// WithPlaces is ctx of an answer whose files are to be named: what reads their
// paths notes the volumes' places in the Places it returns.
func WithPlaces(ctx context.Context) (context.Context, *Places) {
	p := &Places{}
	return context.WithValue(ctx, placesKey{}, p), p
}

// volumeColumns are the columns of migration 083's table this service reads.
var volumeColumns = []string{"name", "place"}

// placesSQL is the SQL of the volumes' places, a JSON object by name, for a
// statement that reads a path; NULL where the answer needs none, on a catalog
// without migration 083 and for a role that may not read its table.
func (s *Store) placesSQL(ctx context.Context) (string, error) {
	const none = "NULL::text"
	if ctx.Value(placesKey{}) == nil {
		return none, nil
	}
	has, err := s.columns(ctx, "com_nalet_katalog_volumes", volumeColumns...)
	if err != nil || !all(has, volumeColumns...) {
		return none, err
	}
	return `(SELECT jsonb_object_agg(v.name, v.place)::text FROM com_nalet_katalog_volumes v)`, nil
}

// readPlaces notes what placesSQL read.
func readPlaces(ctx context.Context, read *string) error {
	p, _ := ctx.Value(placesKey{}).(*Places)
	if p == nil || read == nil {
		return nil
	}
	at := map[string]string{}
	if err := json.Unmarshal([]byte(*read), &at); err != nil {
		return err
	}
	p.mixed = p.mixed || p.at != nil && !maps.Equal(p.at, at)
	p.at = at
	return nil
}

// Mixed reports whether two statements of the answer read different places: a
// volume got its line between them, and the answer is to be read again.
func (p *Places) Mixed() bool { return p.mixed }

// Name turns each of the paths, "" for none, into its file's name, or none of
// them: named is false, and the paths stay as they are, where katalog-manager
// keeps no places, and where one of the files has no name. That is nameless: it
// lies on none of the volumes, or its path can't be passed on as it is.
func (p *Places) Name(paths ...*string) (named, nameless bool) {
	if len(p.at) == 0 {
		return false, false
	}
	table, err := names.NewTable(p.at)
	if err != nil {
		// not a table katalog-manager writes: it names nothing
		return false, false
	}
	said := make([]string, len(paths))
	for i, path := range paths {
		if *path == "" {
			continue
		}
		if said[i], err = table.Name(*path); err != nil {
			return false, true
		}
	}
	for i, path := range paths {
		*path = said[i]
	}
	return true, false
}
