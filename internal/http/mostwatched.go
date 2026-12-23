package http

import (
	"encoding/json"
	"net/http"
	"time"
)

// maxViewingsBody bounds the body of a most watched list: some hundred
// thousand titles' numbers, far more than a library holds.
const maxViewingsBody = 16 << 20

// viewingsBody is the body of a most watched list: how many times each title
// was watched, by id (an episode by its own id, never a series by its), when it
// was last viewed, where the caller wants the list to say it, and the titles to
// leave out of the list.
type viewingsBody struct {
	Viewings map[string]int64     `json:"viewings"`
	ViewedAt map[string]time.Time `json:"viewed_at"`
	Exclude  []string             `json:"exclude"`
}

// mostWatched answers POST /movies and /series (5.C23): the list the GET of
// the same query gives, filtered alike, in the order of the most watched by
// the viewings of the body, whatever sort says; each item says its number
// (times_watched). It writes nothing: it is a POST because the viewings are
// too long for a query. store/mostwatched.go says how titles are ranked.
func (h *ItemsHandler) mostWatched(itemType string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body viewingsBody
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxViewingsBody)).Decode(&body); err != nil {
			http.Error(w, "body is JSON: {\"viewings\": {id: number}, \"exclude\": [id]}", http.StatusBadRequest)
			return
		}
		opts := parseListOpts(r)
		opts.Type = itemType
		opts.Viewings = make(map[string]int64, len(body.Viewings))
		for id, n := range body.Viewings {
			if id = dbText(id); id != "" {
				opts.Viewings[id] = n
			}
		}
		if body.ViewedAt != nil {
			opts.ViewedAt = make(map[string]time.Time, len(body.ViewedAt))
			for id, at := range body.ViewedAt {
				if id = dbText(id); id != "" {
					opts.ViewedAt[id] = at
				}
			}
		}
		for _, id := range body.Exclude {
			if id = dbText(id); id != "" {
				opts.Exclude = append(opts.Exclude, id)
			}
		}
		res, err := h.Store.ListItems(r.Context(), opts)
		if writeStoreErr(w, r, "most watched "+itemType, err) {
			return
		}
		writeJSON(w, http.StatusOK, res)
	}
}
