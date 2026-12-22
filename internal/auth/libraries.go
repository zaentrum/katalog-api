package auth

import (
	"context"
	"encoding/json"
	"log/slog"
	"regexp"
	"sync"
)

// A person may be limited to some of the catalog's libraries: their access
// token carries the claim libraries, a list of library ids, and the catalog
// serves them the titles of those alone. A token without the claim limits its
// person to none: every library, and each one added later. A claim that is no
// list of library ids, or an empty one, lets no library through, so a claim
// gone wrong shows less, never more, and the service says so once.

// LibrariesClaim is the claim of an access token that limits its person to
// some libraries.
const LibrariesClaim = "libraries"

const librariesKey ctxKey = 1

var malformedLibraries sync.Once

// libraryID is a library's id as the catalog gives it: 1 to 32 lowercase
// letters, digits and hyphens, starting with a letter.
var libraryID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// LibraryID reports whether id has the shape of a library's id.
func LibraryID(id string) bool { return libraryID.MatchString(id) }

// Libraries are the ids of the libraries the verified bearer of ctx limits
// its person to, none of them for an empty list; limited is false for a
// request without a limit (no claim, or no bearer verified).
func Libraries(ctx context.Context) (ids []string, limited bool) {
	ids, limited = ctx.Value(librariesKey).([]string)
	return ids, limited
}

// WithLibraries is ctx for a person limited to the libraries ids, as the
// middleware puts a verified bearer's libraries on its request.
func WithLibraries(ctx context.Context, ids []string) context.Context {
	return context.WithValue(ctx, librariesKey, append([]string{}, ids...))
}

// withLibraries puts the libraries a token's claims carry on ctx: the claim's
// ids, none for a claim that is no list of library ids or an empty one,
// nothing without the claim.
func withLibraries(ctx context.Context, raw json.RawMessage, present bool) context.Context {
	if !present {
		return ctx
	}
	ids, ok := libraryIDs(raw)
	if !ok {
		malformedLibraries.Do(func() {
			slog.Warn("a libraries claim is no list of library ids: its person sees no library (said once)")
		})
	}
	return WithLibraries(ctx, ids)
}

// libraryIDs reads a JSON value as a list of library ids, at least one; none
// and false for anything else.
func libraryIDs(raw json.RawMessage) ([]string, bool) {
	var items []*string
	if len(raw) == 0 || raw[0] != '[' || json.Unmarshal(raw, &items) != nil || len(items) == 0 {
		return nil, false
	}
	ids := make([]string, len(items))
	for i, id := range items {
		if id == nil || !LibraryID(*id) {
			return nil, false
		}
		ids[i] = *id
	}
	return ids, true
}
