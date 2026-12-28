package http

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/zaentrum/katalog-api/internal/store"
)

// The stream services' playback lookups. Like the asset routes they take no
// bearer (the Service is in-cluster only) and apply no rating cap: a stream
// service asks them for what a stream token already authorizes.

// Playback answers where an item's package and its original are: GET
// /api/v1/items/{id}/playback. The package that plays (its folder, the
// version it is, the record to read it by), the superseded versions a running
// session may still be served from, the one superseded last first, the file it
// was taken in from while there is one, and the part of the frame its picture
// fills when bars were measured in what it plays. 404 for an id of no item.
func (h *ItemsHandler) Playback(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	answerFile(w, r, "playback", func(ctx context.Context) (store.Playback, error) { return h.Store.Playback(ctx, id) }, playbackFiles)
}

// ExtraPlayback answers where an extra's package is: GET
// /api/v1/extras/{extraId}/playback, its folder, the record to read it by, the
// title it belongs to, when it was packaged, and the part of the frame its
// picture fills when bars were measured in its package. 404 unless the extra
// is packaged and not removed.
func (h *ItemsHandler) ExtraPlayback(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "extraId")
	answerFile(w, r, "extra playback", func(ctx context.Context) (store.ExtraPlayback, error) { return h.Store.ExtraPlayback(ctx, id) }, extraFiles)
}

// PackagedIDs answers which movies and episodes have a package: GET
// /api/v1/packaged-ids, {"ids": [...]} in id order.
func (h *ItemsHandler) PackagedIDs(w http.ResponseWriter, r *http.Request) {
	ids, err := h.Store.PackagedIDs(r.Context())
	if writeStoreErr(w, r, "packaged ids", err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ids": ids})
}
