package http

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/zaentrum/katalog-api/internal/config"
)

// 5.C1: genre may be repeated: each genre once, the empty ones left out, at
// most maxListGenres; one value is read as before.
func Test5C1ListOptsReadEveryGenre(t *testing.T) {
	many := url.Values{}
	for i := range 80 {
		many.Add("genre", fmt.Sprint("g", i))
	}
	first := make([]string, 64)
	for i := range first {
		first[i] = fmt.Sprint("g", i)
	}
	for _, c := range []struct {
		name, query string
		want        []string
	}{
		{"none", "", nil},
		{"one", "genre=Sci-Fi+%26+Fantasy", []string{"Sci-Fi & Fantasy"}},
		{"empty", "genre=", nil},
		{"several, an empty one and one twice", "genre=Drama&genre=&genre=Comedy&genre=Drama", []string{"Drama", "Comedy"}},
		{"more than a list reads", many.Encode(), first},
	} {
		got := parseListOpts(httptest.NewRequest("GET", "/api/v1/movies?"+c.query, nil)).Genres
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// 5.C1: title_contains is read trimmed, up to its 200th character, without
// what the database takes in no text.
func Test5C1ListOptsReadTheTitleSearch(t *testing.T) {
	for _, c := range []struct{ name, value, want string }{
		{"none", "", ""},
		{"as typed, capitals kept", "The Long", "The Long"},
		{"spaces around", "  night ", "night"},
		{"spaces alone", "   ", ""},
		{"200 characters of two bytes", strings.Repeat("é", 250), strings.Repeat("é", 200)},
		{"a NUL and a byte that is no UTF-8", "ni\x00g\xffht", "night"},
	} {
		query := url.Values{"title_contains": {c.value}}.Encode()
		got := parseListOpts(httptest.NewRequest("GET", "/api/v1/movies?"+query, nil)).TitleContains
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// 5.C1: /healthz, which asks for no bearer, says that the lists take several
// genres and a title search: chino-api reads it before it offers the filter
// bar.
func Test5C1HealthzSaysBrowseFilters(t *testing.T) {
	h, err := NewRouter(config.Config{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	var body struct {
		Status   string          `json:"status"`
		Features map[string]bool `json:"features"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("%d %q: %v", w.Code, w.Body, err)
	}
	if w.Code != http.StatusOK || body.Status != "ok" || !body.Features["browse_filters"] {
		t.Errorf("%d %q, want status ok and features.browse_filters", w.Code, w.Body)
	}
}
