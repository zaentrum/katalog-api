package http

import (
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/zaentrum/katalog-api/internal/auth"
	"github.com/zaentrum/katalog-api/internal/store"
)

// librariesParam is the query parameter a BFF passes the libraries its person
// is limited to in, their ids joined by commas; chino-api passes it on every
// catalog request of such a person.
const librariesParam = "libraries"

// heldToHeader is the header of an answer that was held to the libraries its
// person is limited to, heldToLibraries its value. A katalog-api from before
// the libraries takes no notice of the parameter and serves every library, so
// a BFF that passes it takes only an answer that carries the header.
const (
	heldToHeader    = "X-Katalog-Held-To"
	heldToLibraries = "libraries"
)

// viewerLibraries are the libraries a request is limited to: the ones in the
// verified bearer's libraries claim (auth.Libraries) and in every libraries
// parameter of it, so that a parameter never adds a library to the claim's. A
// parameter that is empty, or holds anything but library ids joined by
// commas, names none, and so does one a query names that can't be read whole
// (a bare ";" in it, a broken escape), which a reader of the query leaves out
// without a word. limited is false when neither limits it: the request is
// served every library.
func viewerLibraries(r *http.Request) (ids []string, limited bool) {
	ids, limited = auth.Libraries(r.Context())
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil && strings.Contains(r.URL.RawQuery, librariesParam) {
		return nil, true
	}
	for _, v := range query[librariesParam] {
		named := strings.Split(v, ",")
		if slices.ContainsFunc(named, func(id string) bool { return !auth.LibraryID(id) }) {
			named = nil
		}
		if limited {
			named = slices.DeleteFunc(named, func(id string) bool { return !slices.Contains(ids, id) })
		}
		ids, limited = named, true
	}
	return ids, limited
}

// heldToTheLibraries is r with the libraries it is limited to on its context
// (store.WithLibraries), its answer w marked as held to them; r itself for a
// request limited to none.
func heldToTheLibraries(w http.ResponseWriter, r *http.Request) *http.Request {
	ids, limited := viewerLibraries(r)
	if !limited {
		return r
	}
	w.Header().Set(heldToHeader, heldToLibraries)
	return r.WithContext(store.WithLibraries(r.Context(), ids))
}
