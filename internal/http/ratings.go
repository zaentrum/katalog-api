package http

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/zaentrum/katalog-api/internal/auth"
	"github.com/zaentrum/katalog-api/internal/store"
)

// maxRatingParam is the query parameter a BFF passes its viewer's rating cap
// in, a whole number of years; chino-api passes it on every catalog request.
const maxRatingParam = "max_rating"

var wholeYears = regexp.MustCompile(`^[0-9]{1,9}$`)

// viewerCap is the rating cap a request is served at: the stricter of the
// verified bearer's max_rating claim (auth.MaxRating) and every max_rating
// parameter of it. A parameter that is no whole number of years (empty,
// signed, a fraction, a word) is the strictest cap, 0. ok is false when
// neither caps it: the request is served as before.
func viewerCap(r *http.Request) (age int, ok bool) {
	age, ok = auth.MaxRating(r.Context())
	for _, v := range r.URL.Query()[maxRatingParam] {
		n := 0
		if wholeYears.MatchString(v) {
			n, _ = strconv.Atoi(v)
		}
		if !ok || n < age {
			age, ok = n, true
		}
	}
	return age, ok
}

// capped puts the request's rating cap (viewerCap) and the libraries it is
// limited to (viewerLibraries) on its context, so that every read of the store
// it makes leaves out the titles they do not allow, as if the catalog did not
// hold them (store.WithMaxAge, store.WithLibraries): a list does not count
// them, and an item by id is 404, as one there is not.
func capped(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = heldToTheLibraries(w, r)
		if age, ok := viewerCap(r); ok {
			r = r.WithContext(store.WithMaxAge(r.Context(), age))
		}
		next.ServeHTTP(w, r)
	})
}

// maxVisibleIDs is how many titles one /visible request may ask about.
const maxVisibleIDs = 500

// Visible answers which of the titles a viewer capped at an age, or limited to
// some libraries, may be served, for a request a stream token authorizes,
// which carries both but no bearer: chino-api asks it before it proxies such a
// viewer's playback, artwork and subtitle requests, and to filter the lists it
// holds itself. ?ids= (comma-separated, at most maxVisibleIDs) are the titles,
// ?max_rating= the cap and ?libraries= the libraries, one of them or both:
// with neither the answer is 400. A cap that is no whole number of years is
// the strictest, 0, and libraries that are no list of library ids are none
// (viewerLibraries). The answer is {"ids": [...]}: the ids asked about, in
// their order, that name a title they allow; an id of no title is left out as
// one they leave out. Like the asset routes it takes no bearer: the Service is
// in-cluster only.
func (h *ItemsHandler) Visible(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if _, limited := viewerLibraries(r); !limited && !q.Has(maxRatingParam) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "max_rating or libraries is required"})
		return
	}
	r = heldToTheLibraries(w, r)
	var ids []string
	seen := map[string]bool{}
	for _, raw := range q["ids"] {
		for _, id := range strings.Split(raw, ",") {
			if id = strings.TrimSpace(id); id != "" && !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	if len(ids) > maxVisibleIDs {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "at most 500 ids at a time"})
		return
	}
	if len(ids) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"ids": []string{}})
		return
	}
	ctx := r.Context()
	if age, ok := viewerCap(r); ok {
		ctx = store.WithMaxAge(ctx, age)
	}
	visible, err := h.Store.Visible(ctx, ids)
	if writeStoreErr(w, r, "visible items", err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ids": visible})
}
