package auth

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// A verified bearer's libraries claim limits its person to the libraries it
// lists, on the request (Libraries); a bearer without the claim is limited to
// none; a claim that is no list of library ids, and an empty list, lets no
// library through, said once.
func TestTheBearersLibrariesRideOnTheRequest(t *testing.T) {
	var logged bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	malformedLibraries = sync.Once{}

	is := newIssuer(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	v, err := NewVerifier(ctx, is.URL, "chino")
	if err != nil {
		t.Fatal(err)
	}
	h := v.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ids, limited := Libraries(r.Context())
		if !limited {
			_, _ = w.Write([]byte("every library"))
			return
		}
		_, _ = w.Write([]byte("[" + strings.Join(ids, " ") + "]"))
	}))
	for extra, want := range map[string]string{
		``:                               "every library",
		`"libraries":["kids"]`:           "[kids]",
		`"libraries":["kids","shows-2"]`: "[kids shows-2]",
		`"libraries":[]`:                 "[]",
		`"libraries":null`:               "[]",
		`"libraries":"kids"`:             "[]",
		`"libraries":{"kids":true}`:      "[]",
		`"libraries":true`:               "[]",
		`"libraries":7`:                  "[]",
		`"libraries":["kids",7]`:         "[]",
		`"libraries":["kids",null]`:      "[]",
		`"libraries":["kids",""]`:        "[]",
		`"libraries":["Kids"]`:           "[]",
		`"libraries":["kids,shows"]`:     "[]",
		`"libraries":[["kids"]]`:         "[]",
		`"libraries":["` + strings.Repeat("k", 33) + `"]`: "[]",
		`"other":{"libraries":["kids"]}`:                  "every library",
	} {
		r := httptest.NewRequest(http.MethodGet, "/api/v1/movies", nil)
		r.Header.Set("Authorization", "Bearer "+is.token(t, extra))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK || w.Body.String() != want {
			t.Errorf("claims {%s}: %d %q, want %s", extra, w.Code, w.Body, want)
		}
	}
	if n := strings.Count(logged.String(), "no list of library ids"); n != 1 {
		t.Errorf("malformed claims said %d times, want once:\n%s", n, logged.String())
	}
	if _, limited := Libraries(context.Background()); limited {
		t.Error("a request without a bearer is limited")
	}
}
