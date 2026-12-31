package http

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/zaentrum/katalog-api/internal/auth"
	"github.com/zaentrum/katalog-api/internal/config"
	"github.com/zaentrum/katalog-api/internal/store"
)

// NewRouter wires the chi router with the standard middleware stack +
// the OIDC verifier + the read-only catalog handlers.
func NewRouter(cfg config.Config, st *store.Store, verifier *auth.Verifier) (http.Handler, error) {
	r := chi.NewRouter()
	r.Use(middleware.RealIP)
	r.Use(middleware.RequestID)
	r.Use(middleware.Recoverer)
	r.Use(middleware.Timeout(30 * 1e9)) // 30s

	// features names what this katalog-api takes that an older one does not,
	// for a service that offers it on: chino-api reads it here, without a
	// bearer. browse_filters: the lists take genre more than once and
	// title_contains (change 5.C1). most_watched: /movies and /series take a
	// POST that orders them by the viewings it sends (change 5.C23). match: a
	// title and a series' episodes say which match they have (change K.C52).
	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":   "ok",
			"features": map[string]bool{"browse_filters": true, "most_watched": true, "match": true},
		})
	})
	r.Handle("/metrics", promhttp.Handler())

	items := &ItemsHandler{Store: st}

	// Internal asset lookup: chino-stream / tv-stream / musig-stream call this
	// with a player-issued ?stream= token (not an OIDC bearer), so OIDC can't
	// validate. Security is enforced at the network layer — the Service is
	// ClusterIP and there's no Route, so only in-cluster pods reach it.
	// Service-to-service auth (Keycloak client_credentials) is the proper
	// long-term answer; deferred until the *-stream services need it for
	// per-tenant visibility filtering.
	r.Get("/api/v1/items/{id}/asset", items.Asset)
	// Same trust model for sidecar subtitle assets — the stream services
	// resolve a subtitle id (from the item-detail subtitles[] list) into
	// an on-disk path so they can serve the .vtt straight off the packages
	// PVC instead of round-tripping the bytes through katalog-api.
	r.Get("/api/v1/subtitles/{id}/asset", items.SubtitleAsset)
	// Same trust model for a font of a package (from the item detail's
	// fonts[]): the stream services resolve its id into its file, which a
	// player that draws styled subtitles loads.
	r.Get("/api/v1/fonts/{id}/asset", items.FontAsset)
	// Same trust model for where the stream services play from: an item's
	// package (the version complete now, or a package from before the
	// library), the superseded versions a running session may finish on, and
	// its original while it exists; an extra's package; and which movies and
	// episodes are packaged at all (the Zap pool). katalog-manager records
	// every path, so a stream service neither computes one nor walks the
	// storage.
	r.Get("/api/v1/items/{id}/playback", items.Playback)
	r.Get("/api/v1/extras/{extraId}/playback", items.ExtraPlayback)
	r.Get("/api/v1/packaged-ids", items.PackagedIDs)
	// Same trust model for the titles a viewer capped at an age, or limited
	// to some libraries, may be served (?ids=&max_rating=&libraries=):
	// chino-api asks it for such a viewer's requests that a stream token
	// authorizes, which carry no bearer.
	r.Get("/api/v1/visible", items.Visible)

	// Browse + detail surface for the product BFFs (chino-api, tv-api,
	// musig-api). OIDC-gated; each BFF relays the end-user's bearer
	// token verbatim. The shape of each endpoint mirrors what chino-api
	// historically consumed from manager-api's OData v4 service, but
	// the wire is now clean REST so future BFFs don't need an OData
	// client. Backed by `cloud_katalog_ro` (SELECT-only role).
	api := chi.NewRouter()
	api.Use(verifier.Middleware)
	// A viewer with a rating cap (the bearer's max_rating, or the parameter
	// a BFF passes) is served only what the cap allows, and one limited to
	// some libraries only their titles, on every route. A route added here
	// needs a line in libraryRoutes (libraries_test.go).
	api.Use(capped)

	// One search of the catalog: films, series and episodes ranked together
	// by how they match the query, and the people whose names match it.
	api.Get("/search", items.Search)
	// Cross-type browse. `?q=` matches a title, a series' other name or a
	// plot; on a type's list below, a query without a filter or an order of
	// its own is ranked as /search ranks it. The other params are filter
	// clauses.
	api.Get("/items", items.List)
	// Type-clamped browse — what chino-api / tv-api / musig-api hit
	// for their library shelves. Same parameter set as /items; the
	// type clamp lives in the handler factory.
	api.Get("/movies", items.listByType("movie"))
	api.Get("/series", items.listByType("series"))
	api.Get("/episodes", items.listByType("episode"))
	api.Get("/albums", items.listByType("album"))
	// Films and series in the order of the most watched, by the viewings the
	// BFF sends (change 5.C23).
	api.Post("/movies", items.mostWatched("movie"))
	api.Post("/series", items.mostWatched("series"))

	// Catalogue-wide vocabulary list, used by chino-web's filter chips.
	api.Get("/genres", items.Genres)

	// People (cast/crew) search + a person's filmography — powers the
	// "search an actor → see their films" flow. /people?q= matches names
	// (accent-insensitive); /people/{id} returns the person + the items
	// they're credited in.
	api.Get("/people", items.People)
	api.Get("/people/{id}", items.Person)

	// Single-item detail. `?include=` (genres, people, subtitles, trailers,
	// extras, segments, collections) folds the associations into one
	// round-trip instead of N follow-ups.
	api.Get("/items/{id}", items.Get)
	// The catalog's collections, and one with its titles (change L.C14): each
	// for the person who asks, of the titles they may be served alone.
	api.Get("/collections", items.Collections)
	api.Get("/collections/{id}", items.Collection)
	// Series → episodes association. Returns an empty `items` list (not
	// 404) when the series exists but has no episodes scanned yet.
	api.Get("/series/{id}/episodes", items.SeriesEpisodes)
	// MediaSegments for the player timeline + skip buttons.
	api.Get("/items/{id}/segments", items.Segments)
	// "More like this" — score candidates by shared genre + cast
	// against the source item. chino-web mounts this row at the
	// bottom of every movie/series detail page (#115).
	api.Get("/items/{id}/similar", items.Similar)

	// What the library holds, by the identities titles have outside it
	// (ADR-0012): a series season by season, a movie, or a page of every title
	// of a type. For a service that thinks in those identities and holds no
	// catalog ids, such as an addon's service account, or a signed-in person:
	// behind the bearer like every read above, and not behind capped. Holdings
	// are the library's, unfiltered, so the handler refuses a capped request
	// (403), and one limited to some libraries, instead of serving it more
	// than it may be served.
	r.With(verifier.Middleware).Get("/api/v1/holdings", items.Holdings)

	r.Mount("/api/v1", api)
	return r, nil
}
