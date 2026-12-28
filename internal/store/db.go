package store

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Store wraps the pgx pool used by the read-only catalog API. The pool is
// intentionally configured to connect with the `cloud_katalog_ro` Postgres
// role (set in the connection string) so the read path can never accidentally
// mutate rows owned by katalog-manager-api.
//
// A read whose context carries a viewer's rating cap (WithMaxAge) leaves out
// every title the cap does not allow, as if the catalog did not hold it
// (ratings.go).
type Store struct {
	Pool *pgxpool.Pool

	// schema is what the store has learnt of the catalog's columns: which of
	// the ones a migration adds it may read yet (schema.go).
	schema catalogColumns

	// unrated is the catalog's setting that says whether a capped viewer is
	// served unrated titles, as last read (ratings.go).
	unrated unratedPolicy

	// search is what the store has learnt of katalog-manager's migration 049,
	// which the ranked search reads (search.go).
	search searchCatalog
}

// ErrNotFound is returned when an item or asset does not exist.
var ErrNotFound = errors.New("not found")

// ErrNoPool is returned when handlers are called against a Store whose pool
// has not been initialised (scaffold mode).
var ErrNoPool = errors.New("no pg pool configured")

// New opens a pgx pool against the given URL. If url is empty (scaffold mode)
// New returns a Store with a nil pool — handlers must check before use.
func New(ctx context.Context, url string) (*Store, error) {
	if url == "" {
		slog.Warn("KATALOG_API_PG_URL not set; running with no DB pool (scaffold mode)")
		return &Store{}, nil
	}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	s := &Store{}
	cfg.ConnConfig.Tracer = &s.schema // forgets the columns that are gone
	if s.Pool, err = pgxpool.NewWithConfig(ctx, cfg); err != nil {
		return nil, err
	}
	return s, nil
}

// Close releases the underlying pool, if any.
func (s *Store) Close() {
	if s == nil || s.Pool == nil {
		return
	}
	s.Pool.Close()
}

// Asset is a single playback asset row from com_nalet_katalog_playbackassets.
type Asset struct {
	Path      string `json:"path"`
	IsPrimary bool   `json:"isPrimary"`
}

// SubtitleAssetInfo is the on-disk record for one sidecar subtitle.
// Returned by SubtitleAsset for the stream services so they can open
// the file from the packages PVC without a Postgres round-trip per
// segment.
type SubtitleAssetInfo struct {
	ItemID string `json:"itemId"`
	Path   string `json:"path"`
	Format string `json:"format,omitempty"`
	Lang   string `json:"lang,omitempty"`
	// StyledPath and StyledFormat are the styled original the package keeps
	// beside the subtitle's file (migration 053): empty for a subtitle
	// without one, and on a catalog without it.
	StyledPath   string `json:"styledPath,omitempty"`
	StyledFormat string `json:"styledFormat,omitempty"`
}

// SubtitleAsset returns the disk path + format for one subtitle id.
// chino-stream / tv-stream / musig-stream call this with a stream
// token (same as Asset) to resolve a Subtitle.id from the item-detail
// response into a file on the packages PVC. Returns ErrNotFound when
// the id doesn't exist.
func (s *Store) SubtitleAsset(ctx context.Context, subID string) (SubtitleAssetInfo, error) {
	if s == nil || s.Pool == nil {
		return SubtitleAssetInfo{}, ErrNoPool
	}
	has, err := s.columns(ctx, "com_nalet_katalog_subtitleassets", "styledpath", "styledformat")
	if err != nil {
		return SubtitleAssetInfo{}, err
	}
	styled := `'', ''`
	if all(has, "styledpath", "styledformat") {
		styled = `COALESCE(styledpath, ''), COALESCE(styledformat, '')`
	}
	places, err := s.placesSQL(ctx)
	if err != nil {
		return SubtitleAssetInfo{}, err
	}
	var a SubtitleAssetInfo
	var at *string
	err = s.Pool.QueryRow(ctx,
		`SELECT item_id, path, COALESCE(format,''), COALESCE(lang,''), `+styled+`, `+places+`
		 FROM com_nalet_katalog_subtitleassets
		 WHERE id = $1`, subID).Scan(&a.ItemID, &a.Path, &a.Format, &a.Lang, &a.StyledPath, &a.StyledFormat, &at)
	if errors.Is(err, pgx.ErrNoRows) {
		return SubtitleAssetInfo{}, ErrNotFound
	}
	if err != nil {
		return a, err
	}
	return a, readPlaces(ctx, at)
}

// FontAssetInfo is a font file of a package as the stream services serve it:
// the item whose package holds it, its path and its format.
type FontAssetInfo struct {
	ItemID string `json:"itemId"`
	Path   string `json:"path"`
	Format string `json:"format,omitempty"`
}

// fontColumns are the columns of katalog-manager's migration 053 table of a
// package's fonts that this service reads.
var fontColumns = []string{"id", "item_id", "path", "format", "names", "ordinal"}

// FontAsset resolves a font's id (from the item detail's fonts[]) to its file
// on the share, as SubtitleAsset does a subtitle's. ErrNotFound for an id
// there is none of, and on a catalog without the fonts (migration 053).
func (s *Store) FontAsset(ctx context.Context, fontID string) (FontAssetInfo, error) {
	if s == nil || s.Pool == nil {
		return FontAssetInfo{}, ErrNoPool
	}
	has, err := s.columns(ctx, "com_nalet_katalog_fontassets", fontColumns...)
	if err != nil {
		return FontAssetInfo{}, err
	}
	if !all(has, fontColumns...) {
		return FontAssetInfo{}, ErrNotFound
	}
	places, err := s.placesSQL(ctx)
	if err != nil {
		return FontAssetInfo{}, err
	}
	var a FontAssetInfo
	var at *string
	err = s.Pool.QueryRow(ctx, `SELECT item_id, path, COALESCE(format, ''), `+places+`
		FROM com_nalet_katalog_fontassets WHERE id = $1`, fontID).Scan(&a.ItemID, &a.Path, &a.Format, &at)
	if errors.Is(err, pgx.ErrNoRows) {
		return FontAssetInfo{}, ErrNotFound
	}
	if err != nil {
		return a, err
	}
	return a, readPlaces(ctx, at)
}

// PrimaryAsset returns the primary playback asset for an item: the file it was
// taken in from. If no row has isprimary=true it falls back to the first of the
// item's files by path. Both read only the item's files, assets of kind
// primary (a row without a kind is one): never its package (kind packaged),
// nor an original that was retired once its package was recorded (kind
// original), whose file is gone. A covered episode's file is its holder's
// (covers.go), whatever it holds itself. Returns ErrNotFound when the item has
// no such asset.
func (s *Store) PrimaryAsset(ctx context.Context, itemID string) (Asset, error) {
	if s == nil || s.Pool == nil {
		return Asset{}, ErrNoPool
	}
	covering, err := s.covering(ctx)
	if err != nil {
		return Asset{}, err
	}
	places, err := s.placesSQL(ctx)
	if err != nil {
		return Asset{}, err
	}
	of := holderOf(covering, "$1")
	var a Asset
	var at *string
	err = s.Pool.QueryRow(ctx,
		`SELECT path, isprimary, `+places+` FROM com_nalet_katalog_playbackassets
		 WHERE item_id = `+of+` AND isprimary = true AND COALESCE(kind, 'primary') = 'primary' LIMIT 1`,
		itemID).Scan(&a.Path, &a.IsPrimary, &at)
	if err == nil {
		return a, readPlaces(ctx, at)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Asset{}, err
	}
	err = s.Pool.QueryRow(ctx,
		`SELECT path, isprimary, `+places+` FROM com_nalet_katalog_playbackassets
		 WHERE item_id = `+of+` AND COALESCE(kind, 'primary') = 'primary' ORDER BY path LIMIT 1`,
		itemID).Scan(&a.Path, &a.IsPrimary, &at)
	if errors.Is(err, pgx.ErrNoRows) {
		return Asset{}, ErrNotFound
	}
	if err != nil {
		return a, err
	}
	return a, readPlaces(ctx, at)
}
