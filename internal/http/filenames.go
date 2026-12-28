package http

import (
	"context"
	"log/slog"
	"net/http"
	"sync"

	"github.com/go-chi/chi/v5"

	"github.com/zaentrum/katalog-api/internal/store"
)

// fileNames asks for the files of an answer by name, media:/movies/…, with the
// value 1, and says in an answer that they are (change L.C38 of the
// specification). Without it, and where a file of the answer can't be named, they
// are full paths in katalog-manager's container.
const fileNames = "Zaentrum-File-Names"

// answerFile answers what read reads, whose paths files gives: named for who asks
// for names, where the catalog can name each of them. It is read once more when a
// table it reads is gone or may not be read any more, and up to three times when
// the volumes changed between two statements of it.
func answerFile[T any](w http.ResponseWriter, r *http.Request, op string, read func(context.Context) (T, error),
	files func(*T) []*string) {
	asked, again := r.Header.Get(fileNames) == "1", false
	for mixed := 0; ; {
		ctx, places := r.Context(), (*store.Places)(nil)
		if asked {
			ctx, places = store.WithPlaces(ctx)
		}
		v, err := read(ctx)
		if store.Outdated(err) && !again {
			again = true
			continue
		}
		if writeStoreErr(w, r, op, err) {
			return
		}
		if asked {
			if places.Mixed() && mixed < 3 {
				mixed++
				continue
			}
			named, nameless := places.Name(files(&v)...)
			if named {
				w.Header().Set(fileNames, "1")
			}
			if nameless {
				sayNameless(r)
			}
		}
		writeJSON(w, http.StatusOK, v)
		return
	}
}

// nameless are the answers said to have a file without a name.
var nameless sync.Map

// sayNameless says in the log, once, that a file of this answer has no name: by
// the route and the id it was asked with, and not where the file lies.
func sayNameless(r *http.Request) {
	route, id := chi.RouteContext(r.Context()).RoutePattern(), chi.URLParam(r, "id")
	if id == "" {
		id = chi.URLParam(r, "extraId")
	}
	if _, said := nameless.LoadOrStore(route+" "+id, true); !said {
		slog.Warn("a file has no name, as it lies on no volume of the catalog: the answer has full paths", "route", route, "id", id)
	}
}

// The paths of the answers that have any; the tests walk every route's answer and
// fail on one that is not here.

func assetFiles(a *store.Asset) []*string { return []*string{&a.Path} }

func subtitleFiles(a *store.SubtitleAssetInfo) []*string { return []*string{&a.Path, &a.StyledPath} }

func fontFiles(a *store.FontAssetInfo) []*string { return []*string{&a.Path} }

func playbackFiles(p *store.Playback) []*string {
	var files []*string
	if p.Package != nil {
		files = append(files, &p.Package.Dir)
	}
	for i := range p.Previous {
		files = append(files, &p.Previous[i].Dir)
	}
	if p.Original != nil {
		files = append(files, &p.Original.Path)
	}
	return files
}

func extraFiles(x *store.ExtraPlayback) []*string { return []*string{&x.Dir} }
