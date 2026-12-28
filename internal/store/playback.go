package store

import (
	"context"
	"errors"
	"fmt"
	"path"
	"time"

	"github.com/jackc/pgx/v5"
)

// The stream services find what they play through the catalog: katalog-manager
// owns every path of the library, and records them as it packages (the
// library's tables, its migration 040), so a stream service never computes a
// path, nor walks the storage to learn what is packaged.
//
// An item's package is one of its versions: the one complete now, until a
// newer one completes and supersedes it. A superseded version stays on the
// storage for a grace before it is removed, so a playback session started on
// it ends on it. A version's folder holds its record, package.json.
//
// Before 040, and for an item packaged before the library, the package is the
// folder of the item's packaged asset (kind packaged), the package store's,
// whose record is its manifest.json; it has no versions.
//
// Many sources keep a full frame with a wider picture letterboxed inside it,
// black bars baked into the video, or a narrower one pillarboxed. The players
// fit the picture's area to the screen rather than the frame, so the playback
// answers say it. The analyzer measures it, and katalog-manager keeps it, a
// movie, an episode or an extra a row (its migration 054,
// com_nalet_katalog_pictureareas). A row is of the file it was measured in,
// which the title may no longer play: its file replaced, an extra packaged
// anew. The view com_nalet_katalog_currentpictureareas holds the rows that are
// of what each title plays now, as katalog-manager decides it, and the area is
// read from it alone: an item's row is of its complete version or of an
// original the version was made of; that of an item without a complete
// version, of its original or of its package from before the library; an
// extra's, of its package.

// The record a package's folder holds: a version's package.json, else the
// package store's manifest.json.
const (
	recordPackage  = "package.json"
	recordManifest = "manifest.json"
)

// Playback is where an item's package and its original are, as the stream
// services read them. Package is the package that plays: the item's complete
// version, else its packaged asset's folder; nil when it has none, as a series
// never has. Previous are its superseded versions that are not removed, the
// one superseded last first: a session started on one of them is served from
// it until it ends. Original is the file the item was taken in from, while
// there is one; nil once it was retired, and for an item without one.
// PictureArea is the part of the frame its picture fills, as the analyzer
// measured it of what the item plays now; omitted when it measured none there,
// when the picture fills the whole frame, and for a series.
//
// A covered episode plays its holder's file (covers.go): CoveredBy names the
// holder, and its package, previous versions, original and picture area are
// the holder's. CoveredBy is omitted for every other item.
type Playback struct {
	ItemID      string       `json:"itemId"`
	Type        string       `json:"type"`
	CoveredBy   string       `json:"coveredBy,omitempty"`
	Package     *PackageRef  `json:"package"`
	Previous    []PackageRef `json:"previous"`
	Original    *Original    `json:"original"`
	PictureArea *PictureArea `json:"pictureArea,omitempty"`
	// OriginalLanguage is the language the item was made in
	// (originallanguage.go), an episode's its series', a covered episode's
	// too: a stream service marks the audio tracks in it. Omitted when
	// nothing says it.
	OriginalLanguage string `json:"originalLanguage,omitempty"`
}

// holder is the item whose file p plays: the holder of a covered episode,
// else the item itself.
func (p *Playback) holder() string {
	if p.CoveredBy != "" {
		return p.CoveredBy
	}
	return p.ItemID
}

// PackageRef is one package's folder (Dir) and the record in it the stream
// services read it by (Record: package.json or manifest.json). VersionID is
// the version it is, nil for a package from before the library. CompletedAt is
// when the complete version was completed; omitted for a previous version and
// for a package from before the library.
type PackageRef struct {
	VersionID   *string    `json:"versionId"`
	Dir         string     `json:"dir"`
	Record      string     `json:"record"`
	CompletedAt *time.Time `json:"completedAt,omitempty"`
}

// Original is the file an item was taken in from (its primary asset) and the
// source it is (040's sourceid), nil when the catalog does not say.
type Original struct {
	Path     string  `json:"path"`
	SourceID *string `json:"sourceId"`
}

// PictureArea is the part of a video's frame its picture fills, in pixels of
// the frame it was measured in: the frame as the video codes it, bars included
// (FrameWidth, FrameHeight), and the picture's area in it from its top left
// corner (X, Y, Width, Height), rounded outwards to even pixels. A picture
// letterboxed in a 1920x1080 frame is as wide as the frame and less high
// (1920x804 at y 138); one pillarboxed is as high and less wide.
type PictureArea struct {
	FrameWidth  int `json:"frameWidth"`
	FrameHeight int `json:"frameHeight"`
	X           int `json:"x"`
	Y           int `json:"y"`
	Width       int `json:"width"`
	Height      int `json:"height"`
}

// pictureAreaColumns are the columns of com_nalet_katalog_currentpictureareas,
// the view migration 054 creates, that a picture area is read from.
var pictureAreaColumns = []string{"id", "kind", "state", "framewidth", "frameheight", "areax", "areay", "areawidth", "areaheight"}

// pictureAreaOf returns the picture area of what id plays now, read from the
// view of the rows that are of what each title plays: id is an item of kind
// item (the item whose file plays, a covered episode's holder) or an extra of
// kind extra. It is nil when no area is measured of what plays: a row pending,
// unknown or failed says none, whatever it still holds from before (a measured
// one holds all of its area, as the table's check requires; one without it
// would be read as none all the same). It is nil too when the picture fills
// the whole frame, as there are no bars to leave out; and on a catalog without
// 054, or with a role that may not read the view yet (one created after the
// read-only role was granted its tables), whose view is read as soon as it is
// there and the role may read it, without a restart.
func (s *Store) pictureAreaOf(ctx context.Context, kind, id string) (*PictureArea, error) {
	has, err := s.columns(ctx, "com_nalet_katalog_currentpictureareas", pictureAreaColumns...)
	if err != nil {
		return nil, err
	}
	if !all(has, pictureAreaColumns...) {
		return nil, nil
	}
	var a PictureArea
	err = s.Pool.QueryRow(ctx, `
		SELECT framewidth, frameheight, areax, areay, areawidth, areaheight
		FROM com_nalet_katalog_currentpictureareas
		WHERE id = $1 AND kind = $2 AND state = 'measured'
		  AND num_nulls(framewidth, frameheight, areax, areay, areawidth, areaheight) = 0`,
		id, kind).Scan(&a.FrameWidth, &a.FrameHeight, &a.X, &a.Y, &a.Width, &a.Height)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("picture area of %s %s: %w", kind, id, err)
	}
	if a.X == 0 && a.Y == 0 && a.Width == a.FrameWidth && a.Height == a.FrameHeight {
		return nil, nil // the picture fills the frame
	}
	return &a, nil
}

// assetColumns040 are the columns migration 040 adds to a playback asset: the
// source and the version it is of.
var assetColumns040 = []string{"sourceid", "versionid"}

// versionColumns are the columns of com_nalet_katalog_itemversions, the table
// migration 040 creates, that an item's versions are read from.
var versionColumns = []string{"id", "item_id", "state", "dir", "completedat", "supersededat", "removedat"}

// Playback returns where the item itemID's package and original are, and the
// part of the frame its picture fills, or ErrNotFound when the catalog holds
// no such item. It applies no rating cap: the stream services ask it for what
// a stream token already authorizes. A covered episode is answered its
// holder's package, previous versions, original and picture area (covers.go),
// whatever it holds itself.
//
// On a catalog without migration 040, or with a role that may not read the
// versions yet (a table created after the read-only role was granted its
// tables), the package is the packaged asset's folder and there are no
// previous versions; the versions are read as soon as the table is there and
// the role may read it, without a restart. A packaged asset of a version is
// its package.json, so its folder plays the same until then. Without 054, or
// while the role may not read its view, there is no picture area, likewise.
func (s *Store) Playback(ctx context.Context, itemID string) (Playback, error) {
	if s == nil || s.Pool == nil {
		return Playback{}, ErrNoPool
	}
	has, err := s.columns(ctx, "com_nalet_katalog_playbackassets", assetColumns040...)
	if err != nil {
		return Playback{}, err
	}
	covering, err := s.covering(ctx)
	if err != nil {
		return Playback{}, err
	}
	col := func(name string) string {
		if has[name] {
			return "a." + name
		}
		return "NULL::text"
	}
	// The assets read are those of the item whose file plays: a covered
	// episode's holder's, any other item's own.
	holder, of := "NULL::text", "i.id"
	if covering {
		holder = "NULLIF(i.coveredby, '')"
		of = "COALESCE(" + holder + ", i.id)"
	}
	p := Playback{Previous: []PackageRef{}}
	places, err := s.placesSQL(ctx)
	if err != nil {
		return Playback{}, err
	}
	var coveredBy, origPath, origSource, pkgPath, pkgVersion, at *string
	// The original is the item's primary asset, marked primary and of kind
	// primary (a row without a kind is one); its packaged asset is the one
	// katalog-manager writes when it records the item's package (it keeps
	// one).
	err = s.Pool.QueryRow(ctx, `
		SELECT i.id, i.type, `+holder+`, o.path, o.sourceid, k.path, k.versionid, `+places+`
		FROM com_nalet_katalog_items i
		LEFT JOIN LATERAL (
			SELECT a.path, `+col("sourceid")+` AS sourceid
			FROM com_nalet_katalog_playbackassets a
			WHERE a.item_id = `+of+` AND a.isprimary AND COALESCE(a.kind, 'primary') = 'primary'
			ORDER BY a.path LIMIT 1
		) o ON true
		LEFT JOIN LATERAL (
			SELECT a.path, `+col("versionid")+` AS versionid
			FROM com_nalet_katalog_playbackassets a
			WHERE a.item_id = `+of+` AND a.kind = 'packaged'
			ORDER BY a.path LIMIT 1
		) k ON true
		WHERE i.id = $1`, itemID).Scan(&p.ItemID, &p.Type, &coveredBy, &origPath, &origSource, &pkgPath, &pkgVersion, &at)
	if errors.Is(err, pgx.ErrNoRows) {
		return Playback{}, ErrNotFound
	}
	if err == nil {
		err = readPlaces(ctx, at)
	}
	if err != nil {
		return Playback{}, fmt.Errorf("playback of %s: %w", itemID, err)
	}
	if coveredBy != nil {
		p.CoveredBy = *coveredBy
	}
	if origPath != nil {
		p.Original = &Original{Path: *origPath, SourceID: origSource}
	}
	if p.OriginalLanguage, err = s.originalLanguageOf(ctx, p.ItemID); err != nil {
		return Playback{}, err
	}
	if p.Type == "series" {
		return p, nil // a series is played by its episodes
	}
	if err := s.versionsOf(ctx, &p); err != nil {
		return Playback{}, err
	}
	if p.Package == nil && pkgPath != nil {
		p.Package = &PackageRef{VersionID: pkgVersion, Dir: path.Dir(*pkgPath), Record: recordOf(*pkgPath)}
	}
	if p.PictureArea, err = s.pictureAreaOf(ctx, "item", p.holder()); err != nil {
		return Playback{}, err
	}
	return p, nil
}

// versionsOf sets p's package to the complete version of the item whose file
// p plays (p.holder) and its previous ones to that item's superseded versions
// that are not removed, the one superseded last first (by the catalog's clock,
// which orders them as they were current; a version's completedat is its
// packager's), when the catalog has versions and this role may read them. A
// version without a folder is none to play.
func (s *Store) versionsOf(ctx context.Context, p *Playback) error {
	has, err := s.columns(ctx, "com_nalet_katalog_itemversions", versionColumns...)
	if err != nil {
		return err
	}
	if !all(has, versionColumns...) {
		return nil
	}
	places, err := s.placesSQL(ctx)
	if err != nil {
		return err
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT id, dir, state = 'complete', completedat, `+places+`
		FROM com_nalet_katalog_itemversions
		WHERE item_id = $1 AND dir IS NOT NULL
		  AND (state = 'complete' OR (state = 'superseded' AND removedat IS NULL))
		ORDER BY state = 'complete' DESC, supersededat DESC NULLS LAST, completedat DESC NULLS LAST, id`,
		p.holder())
	if err != nil {
		return fmt.Errorf("versions of %s: %w", p.holder(), err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			id, dir   string
			complete  bool
			completed *time.Time
			at        *string
		)
		if err := rows.Scan(&id, &dir, &complete, &completed, &at); err != nil {
			return err
		}
		if err := readPlaces(ctx, at); err != nil {
			return err
		}
		ref := PackageRef{VersionID: &id, Dir: dir, Record: recordPackage}
		switch {
		case !complete:
			p.Previous = append(p.Previous, ref)
		case p.Package == nil: // an item has one complete version
			if completed != nil {
				at := completed.UTC()
				ref.CompletedAt = &at
			}
			p.Package = &ref
		}
	}
	return rows.Err()
}

// recordOf is the record of the package whose packaged asset is at p: a
// version's package.json, else the package store's manifest.json.
func recordOf(p string) string {
	if path.Base(p) == recordPackage {
		return recordPackage
	}
	return recordManifest
}

// ExtraPlayback is where an extra's package is: its folder (Dir) and the
// record in it (Record: package.json for an extra packaged into the library,
// manifest.json for one in the package store), the title it belongs to
// (ItemID), and when it was packaged. PictureArea is the part of the frame its
// picture fills, as the analyzer measured it of that package; omitted when it
// measured none there, and when the picture fills the whole frame.
type ExtraPlayback struct {
	ExtraID     string       `json:"extraId"`
	ItemID      string       `json:"itemId"`
	Dir         string       `json:"dir"`
	Record      string       `json:"record"`
	PackagedAt  time.Time    `json:"packagedAt"`
	PictureArea *PictureArea `json:"pictureArea,omitempty"`
}

// extraPackageColumns are the columns of com_nalet_katalog_itemextras
// (migration 039) an extra's package is read from; extraPackageColumns040 adds
// 040's package id, which an extra packaged into the library has.
var (
	extraPackageColumns    = []string{"id", "item_id", "packagepath", "packagedat", "removedat"}
	extraPackageColumns040 = []string{"id", "item_id", "packagepath", "packagedat", "removedat", "packageid"}
)

// ExtraPlayback returns where the extra extraID's package is, and the part of
// the frame its picture fills. It is ErrNotFound unless the extra is packaged
// and not removed (a hidden one, and one whose original went missing, keep
// their package), as on a catalog without migration 039 or with a role that
// may not read the extras. Without 054, or while the role may not read its
// view, there is no picture area.
func (s *Store) ExtraPlayback(ctx context.Context, extraID string) (ExtraPlayback, error) {
	if s == nil || s.Pool == nil {
		return ExtraPlayback{}, ErrNoPool
	}
	has, err := s.columns(ctx, "com_nalet_katalog_itemextras", extraPackageColumns040...)
	if err != nil {
		return ExtraPlayback{}, err
	}
	if !all(has, extraPackageColumns...) {
		return ExtraPlayback{}, ErrNotFound
	}
	packageID := "NULL::text"
	if has["packageid"] {
		packageID = "packageid"
	}
	places, err := s.placesSQL(ctx)
	if err != nil {
		return ExtraPlayback{}, err
	}
	var (
		x       ExtraPlayback
		pid, at *string
	)
	err = s.Pool.QueryRow(ctx, `
		SELECT id, item_id, packagepath, packagedat, `+packageID+`, `+places+`
		FROM com_nalet_katalog_itemextras
		WHERE id = $1 AND packagedat IS NOT NULL AND removedat IS NULL AND packagepath IS NOT NULL`,
		extraID).Scan(&x.ExtraID, &x.ItemID, &x.Dir, &x.PackagedAt, &pid, &at)
	if errors.Is(err, pgx.ErrNoRows) {
		return ExtraPlayback{}, ErrNotFound
	}
	if err == nil {
		err = readPlaces(ctx, at)
	}
	if err != nil {
		return ExtraPlayback{}, fmt.Errorf("playback of extra %s: %w", extraID, err)
	}
	x.PackagedAt = x.PackagedAt.UTC()
	x.Record = recordManifest
	if pid != nil {
		x.Record = recordPackage
	}
	if x.PictureArea, err = s.pictureAreaOf(ctx, "extra", x.ExtraID); err != nil {
		return ExtraPlayback{}, err
	}
	return x, nil
}

// PackagedIDs returns the ids of the movies and episodes that have a package,
// in id order: those with a packaged asset, which katalog-manager writes when
// it records an item's package, before the library and in it alike. A covered
// episode has a package when its holder has (covers.go), whatever it holds
// itself.
func (s *Store) PackagedIDs(ctx context.Context) ([]string, error) {
	if s == nil || s.Pool == nil {
		return nil, ErrNoPool
	}
	covering, err := s.covering(ctx)
	if err != nil {
		return nil, err
	}
	of := "i.id"
	if covering {
		of = "COALESCE(NULLIF(i.coveredby, ''), i.id)"
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT i.id
		FROM com_nalet_katalog_items i
		WHERE i.type IN ('movie', 'episode') AND `+packagedSQL(of)+`
		ORDER BY i.id`)
	if err != nil {
		return nil, fmt.Errorf("packaged ids: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("packaged ids: %w", err)
	}
	if ids == nil {
		ids = []string{}
	}
	return ids, nil
}

// packagedSQL is the SQL that says whether the item of names (an SQL
// expression) has a package: a packaged asset, which katalog-manager writes
// when it records an item's package, before the library and in it alike. It
// is what the packaged ids are (PackagedIDs) and what plays in the holdings.
func packagedSQL(of string) string {
	return `EXISTS (SELECT 1 FROM com_nalet_katalog_playbackassets pk WHERE pk.item_id = ` + of +
		` AND pk.kind = 'packaged')`
}

// fileSQL is the SQL that says whether the item of names (an SQL expression)
// has a file in the library: the file it was taken in from, an asset of kind
// primary (a row without a kind is one), as /asset answers it; or its package
// (packagedSQL). An original retired after packaging, whose file is gone, is
// none.
func fileSQL(of string) string {
	return `EXISTS (SELECT 1 FROM com_nalet_katalog_playbackassets fa WHERE fa.item_id = ` + of +
		` AND COALESCE(fa.kind, 'primary') IN ('primary', 'packaged'))`
}
