package http

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/zaentrum/katalog-api/internal/store"
)

// Collections answers a page of the collections the person is given, by name:
// those they may be served two or more titles of. `limit` and `offset` are a
// list's (parseListOpts).
func (h *ItemsHandler) Collections(w http.ResponseWriter, r *http.Request) {
	page := parseListOpts(r)
	res, err := h.Store.ListCollections(r.Context(), page.Limit, page.Offset)
	if writeStoreErr(w, r, "list collections", err) {
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// Collection answers one collection with the titles of it the person may be
// served, in its order. 404 for an id of none, and for a collection they may
// not be served two titles of.
func (h *ItemsHandler) Collection(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if dbText(id) != id { // an id the database takes in no text is no collection's
		writeStoreErr(w, r, "get collection", store.ErrNotFound)
		return
	}
	c, err := h.Store.GetCollection(r.Context(), id)
	if writeStoreErr(w, r, "get collection", err) {
		return
	}
	writeJSON(w, http.StatusOK, c)
}
