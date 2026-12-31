# katalog-api

Read-only catalog REST API for the zaentrum platform. It reads the catalog's
Postgres tables and serves the platform's services — chino-api, chino-stream
and katalog-ingest — via OpenAPI 3.1; the apps reach it through chino-api.

## Status

Serves browse, a ranked search, item detail, people, what the library holds by identity
and the stream services' asset and playback lookups over the catalog tables;
`/healthz` and `/metrics` alongside.
The surface is described in [`api/openapi.yaml`](api/openapi.yaml).

## Design

- Catalog read/write split: this service is the **read** half; all writes go
  through `katalog-manager`.
- `katalog-api` only ever runs SELECTs, so it is stateless and scales out. The
  operator's chart runs it on the platform's database login; a read-only role
  of its own is up to the installation.

## Search

`GET /api/v1/search?q=` is one search of the catalog: its titles, films,
series and episodes ranked together by how they match the query, best first,
and the people whose names match it, ranked apart:
`{"items": [...], "people": [...]}`. `types=` names the types of title to
look at (`movie,series,episode`, the default), `limit=` how many titles
(30, at most 100), `people=` how many people (12, at most 50; 0 none). The
search is PostgreSQL's own — the normalized, trigram-indexed columns of
katalog-manager's migration 049 (`pg_trgm`, `unaccent`), on a catalog without
it the `search_vector` — and no search engine runs beside the database.

A title, a name and a plot are read normalized, as katalog-manager's
migration 049 indexes them: lower case, accents off, apostrophes dropped,
every other mark a space, and with the marks inside a word dropped too. So
"widows bay", "widow's bay" and "Widow´s Bay" are one, "leon" finds "Léon"
and "spiderman" "Spider-Man".

| Tier | `match` | The title, best first |
| --- | --- | --- |
| 1 | `exact` | is the query |
| 2 | `prefix` | begins with it, word by word: each word of the query begins the word of the title in its place ("wido", "widow b" → "Widow's Bay") |
| 3 | `words` | holds every word of it, each the beginning of a word, in any order ("widow" → "Black Widow") |
| 4 | `alternative` | ... a series' other name: the one the library files it under (046's `scantitle`) |
| 5 | as its title | an episode whose title matches as in 1–3, after every film and series; it names its `series` |
| 6 | `similar` | is close to it, a typo ("transilvarium" → "Hotel Transylvarium"): every word of the query begins a word of the title or is close to one as long or longer (pg_trgm's trigram similarity, 0.5; words of four characters and more; "transi" is no typo of "Tran", a word it has gone past); while no title matched in tiers 1–5, the last word, still being typed, may be close to the beginning of a word instead (five characters and more, the first four as typed; pg_trgm's word similarity 0.6, or a trigram similarity of 0.5 with as many letters of the word: "transi", "transilva" → "Hotel Transylvarium"); only while tiers 1–5 fill no page; films and series before episodes |
| 7 | `plot` | its plot holds every word, each the beginning of a word, or the word itself while a title matched in tier 6 ("transi" is not "transition"): only when no title matched in tiers 1–5 |

Within a tier: how close the title is to the query (trigram similarity; a
typo by how much of the query its title holds, word similarity), then the
rating, then the title. A query shorter than three characters reads the beginnings of titles
alone (tiers 1–2); a query is read up to its 200th character. A search ranks at most a few times the limit of each kind
of candidate (the shortest titles first), so a query that matches thousands
of titles ranks only the best of them.

An episode names its series, `{"id", "title", "matched"}`: `matched` says
the series matched the query by its own title in the same search, so a client
can show the two as one card. People are ranked by the same tiers of their
name (`alternative`: another name they are known by, 030's `alsoknownas`; no
plot; a typo of a whole word only, never of a word's beginning), within a
tier by the titles that credit them, then how close the name is, then the
name; a person credited on no title is not found. A viewer with a rating cap or
limited to some libraries is answered as by a catalog of the people their
titles name: the others take no place among the candidates and do not count
towards a full page, which would keep a typo from being looked for.

`GET /api/v1/movies?q=`, `/series?q=` and `/episodes?q=` without a filter or
an order of their own are ranked the same way within their type (the clients
before `/search` ask for films and series apart). With a filter or another
order, `q` matches a title, a series' other name or a plot, as normalized.

Until katalog-manager's 049 is in place (katalog-manager builds its indexes
in the background after it starts), a search matches as before 049: by the
catalog's `search_vector` column where there is one, else by the title, and
people as `GET /api/v1/people` finds them. The store looks at the catalog
again every 15 seconds until it is.

Measured on a generated catalog of 78,000 items and 16,000 people
(PostgreSQL 17 on one core of a development machine, from the query to the page): a search of
films and series answers in 1–3 ms, a one- to three-letter one in 4–13 ms,
the same with episodes in up to 25 ms; the people in 1–12 ms. A half-typed
word with a typo (tier 6's last word) answers in 2–9 ms, with episodes in up
to 25 ms.

## Lists

`GET /api/v1/movies`, `/series`, `/episodes`, `/albums` and `/items` list
titles a page at a time (`limit`, `offset`) with the `total` of the whole list,
in the order of `sort` (`title`, `newest`, `rating`, `year`), filtered by
`year_min`, `year_max`, `rating_min` and the two below. The order by title,
which also breaks the ties of `rating`, of `year`, of the most watched, of a
search and of a person's titles, is that of the sort title; a title without one
is ordered by its title in lower case.

Titles and names (genres, people, collections) are ordered in ICU's root order,
whatever the database's locale: "Ägypten" stands beside "A", not after "Z". The
database needs a PostgreSQL built with ICU, as the official images are.

- `genre`, a genre's name, repeated for several: a title of any of them is
  listed. At most 64 are read.
- `title_contains`: the titles whose title holds it, whatever the capitals,
  read up to its 200th character. It filters and ranks nothing, unlike `q`.

`GET /healthz`, which asks for no bearer, names these two as
`features.browse_filters`, so that a service in front of this one can tell an
older katalog-api, which reads one genre and no `title_contains`.

### Most watched

`POST /api/v1/movies` and `/series` give the list the `GET` of the same query
gives, ordered by how often each title was watched. The catalog holds no
viewings, so the caller sends them:

```json
{ "viewings": { "<film or episode id>": 3 }, "exclude": ["<id>"] }
```

A film ranks by its number. A series ranks by the viewings of its episodes
divided by the number of its episodes, to one decimal; specials (season 0) and
episodes the viewer may not see are left out of both. The most comes first,
never watched last, ties by title; each item says its number as
`times_watched`. `exclude` leaves titles out of the list and its `total`. It
only reads. `features.most_watched` of `/healthz` says a server takes it.

The whole list is ranked for every page: for films one join with what was sent,
for series an aggregate over every episode as well.

## Collections

A collection is a set of films and series that belong together, in an order
(katalog-manager's migration 070); katalog-manager keeps them.

| Route | Answers |
| --- | --- |
| `GET /api/v1/collections` | a page (`limit`, `offset`) by name: `id`, `name`, `count`, `has_poster`, `has_backdrop`; `total` |
| `GET /api/v1/collections/{id}` | the same of one, its `description`, and its titles in its order, `items`, each as a list answers it |
| `GET /api/v1/items/{id}?include=collections` | `collections`, those the title is in, by name: `id`, `name`, `count`, `position` |

- A person is given a collection only when they may be served two or more of
  its titles, by the rating cap and the libraries that hold every other route
  (the store's `capFilter`). `count`, `items` and `position`, the title's place,
  are of those titles alone. Any other collection is as one there is not: in no
  list and no total, and 404 by id.
- `description` is omitted when there is none, and `collections` when the title
  is in none.
- The pictures are katalog-manager's, at `/api/artwork/collection/{id}/poster`
  and `/backdrop`, under the same rule there.
- An answer is made for each request, with no validator and nothing kept.
- On a catalog without 070, or with a role that may not read its tables, the
  list is empty, every id is 404 and no title has collections. 070 gives every
  role that reads the items its tables.

Each answer takes the same number of queries whatever it holds. Measured on a
generated catalog of 100,000 titles and 2,500 collections, one of 501 titles
(PostgreSQL 17 on a development machine), for a person with a rating cap and
two of five libraries: a page of 50 collections in 42 ms, the largest
collection in 47 ms, a title in 94 collections in 54 ms (23 ms without them).

## Credits and people

- `GET /api/v1/items/{id}?include=people` lists a title's credits (`cast`):
  role by role in the order actor, creator, director, writer, producer,
  composer, cinematographer, editor, then any other role token
  alphabetically; within a role by billing order (unbilled last), then name.
  At most 20 actors and 10 people of every other role. Each entry is
  `person_id`, `name`, `role` and, when the catalog knows them, `job`,
  `character`, `order` (billing, 0 first) and `episode_count`.
- `GET /api/v1/people?q=` searches names; each result carries `credits` (the
  number of titles) and `has_profile`.
- `GET /api/v1/people/{id}` is the person, what the catalog knows about them
  (`sort_name`, `also_known_as`, `birth_date`, `death_date`, `birthplace`,
  `known_for_department`, `tmdb_person_id`, `imdb_id`), one `biography` with
  its `biography_lang`, `has_profile`, and their filmography with their
  `roles` on each title, newest first: by year, then by rating, then by
  title. The biography is in the language `?lang=` names,
  else the first of `Accept-Language`'s the catalog has, else English, else
  any.
- The portrait itself is served by katalog-manager at
  `/api/artwork/person/{id}/profile`; `has_profile` says whether there is one.

## Extras

`GET /api/v1/items/{id}?include=extras` lists a movie's or a series' extras
that play: bonus material that is a file of its own (a trailer, a teaser, a
featurette, a deleted scene, …), which katalog-manager packages for streaming
apart from the title (its migration 039, `com_nalet_katalog_itemextras`).

- An extra plays once it is packaged, until it is removed, unless it is
  hidden (the scanner hides one whose file went missing). While it is packaged anew, the package it had
  plays on.
- They come in the order a viewer sees them: by the place they are given
  (those without one last; nothing sets one yet), then as they were taken in,
  then by id.
- Each is `id`, `kind` and `title` (its label when one is set, which nothing
  does yet, else the title it was taken in with) and, when known, `language`
  (as taken in: BCP 47 or ISO 639-2, `en`, `eng`; `zxx` none) and
  `duration_ms`. A series' extra that belongs to a season names it in
  `season_number` (0 is the specials).
- `trailers` (`include=trailers`) stays the item's links to online videos;
  extras are apart from them.
- An item's extras come with the item: a viewer whose rating cap leaves the
  item out gets the 404 of an id there is not.

```json
"extras": [
  {"id": "1b5c2a8e-6f0d-4c3e-9a51-2d7f0c4b8e01", "kind": "trailer", "title": "Trailer", "language": "en", "duration_ms": 33000},
  {"id": "1b5c2a8e-6f0d-4c3e-9a51-2d7f0c4b8e04", "kind": "featurette", "title": "Specials", "duration_ms": 61000, "season_number": 0}
]
```

On a catalog without migration 039 an item has no extras. A read-only role
granted the catalog's tables before 039 created the extras table may not read
it until someone grants it (`GRANT SELECT ON com_nalet_katalog_itemextras TO
<role>`); until then an item has no extras either, rather than failing.

## Ratings and capped viewers

A kid's account is capped at an age. Every route behind the bearer serves a
viewer at the stricter of the bearer's `max_rating` claim (a whole number of
years) and the `max_rating` parameter a BFF passes (chino-api passes its
viewer's on every catalog request); a cap that is no whole number of years is
the strictest, 0, and a request with neither is served as before. A capped
viewer is served the titles rated at most the cap: a title's rating is
katalog-manager's (its migration 036), an admin's `min_age_override`, else for
an episode its series' rating, else the minimum age the title's certification
means. A title nothing rates is served to the capped only while the catalog's
setting `ratings.unrated_for_capped` says `show` (it hides by default; read
from the settings at most every 30 seconds, and hidden when the role may not
read them). Whatever the cap leaves out is as if the catalog did not hold it:
the lists leave it out of the page and the total, a person's filmography and
search leave it out (and find no one credited in none of what is left), and
`/items/{id}`, `/items/{id}/segments`, `/items/{id}/similar` and
`/series/{id}/episodes` answer it 404, as an id there is not. The cap is one
condition in each query, over the title's rating columns and its parent's
(joined by primary key); a list of films or series reads their own rating,
which katalog-manager's `idx_items_rated_age` indexes. On a catalog that rates
nothing yet, a capped viewer is served nothing. The one route behind the
bearer the cap does not filter is the holdings, which are the library's: a
capped request is refused them (see [Holdings by
identity](#holdings-by-identity)).

Every item says what it is rated: `min_age` (omitted when nothing rates it),
and `certification` with `certification_country`, the certification the age
comes from ("FSK 12" is `12` in `DE`), an episode's its series'.

A title asked for by id (`GET /api/v1/items/{id}`) says the language it was
made in, `original_language`, an ISO 639-2 code (katalog-manager's migration
069), an episode's its series'; omitted when nothing says it.

It says which match it has, too, and so does each of a series' episodes
(`GET /api/v1/series/{id}/episodes`): `match`, an episode's its series', with the
title's own last answer by an admin.

```json
{ "of": "6a1f…", "revision": 3, "answered": "checked", "at": "2026-01-02T03:04:05.123456Z" }
```

`of` is whose match it is: the title's own id, an episode's series', `""` for an
episode of no series; an episode that comes to another series has another match.
`revision` rises with each new match. `answered` is `checked` after an answer that
the match is right or that the file is a part of it, `corrected` for a title
described by hand, else null, as is `at` then. chino-api tells with `of`, `revision`
and `at` whether what somebody said of a title is still of the match it has;
katalog-manager compares the same three (`katalog_match_said` there and
`internal/store/match.go` here are changed together). It is omitted without
katalog-manager's migrations 090, 093 and 094 or the right to read their tables.
On a search's titles `match` is the tier instead. `features.match` of `/healthz`
says a server answers it.

`GET /api/v1/visible?ids=a,b&max_rating=12` answers which of the ids a viewer
at that cap may be served, `{"ids": [...]}` in their order. It is for the
requests a stream token authorizes, which carry the cap and no bearer, and like
the asset routes it takes no bearer: the Service is in-cluster only. It takes
`libraries` as well (below), beside the cap or alone; with neither it is 400.

## A person limited to some libraries

A title belongs to one library of the catalog (katalog-manager's migration 061,
`library_id`). A person may be limited to some: every route behind the bearer
serves them the titles of the libraries in the bearer's `libraries` claim (a
list of library ids) and in the `libraries` parameter a BFF passes (the ids
joined by commas). With both, a library has to be in both, so a parameter
never adds one. A request with neither sees every library, and each one added
later. A claim that is no list of library ids, an empty one, and a parameter
that is empty or holds anything else let no library through: nothing is
served, never everything.

A title of another library is as if the catalog did not hold it, on every route
the rating cap holds, and beside the cap: a list leaves it out of the page and
the total, and by id it is the 404 of an id there is not. Three things follow
from the libraries alone: `/genres` answers the genres of the titles the person
may be served, `/people/{id}` is 404 for a person none of whose titles they may
be served, and an item of no library (an album, a track) is served to nobody
who is limited. The holdings refuse a limited request (403), as a capped one.

An episode is in its series' library. Where the catalog says otherwise, or the
series is not there, it is served only to whom both libraries are given. A
title moved to another library is that library's from the next request.

An answer held to the libraries carries the header `X-Katalog-Held-To:
libraries`. A katalog-api from before the libraries ignores the parameter and
serves every title, without the header: so a BFF that limits a person takes an
answer only with it, and shows them nothing until every katalog-api it may
reach is this one or newer. On a catalog without migration 061, or a role that
may not read `library_id`, a limited person is served nothing, and the service
says so once.

## Playback lookups

The stream services find what they play through the catalog: katalog-manager
records every path of the library as it packages, so a stream service neither
computes a path nor walks the storage to learn what is packaged. These routes
are internal: like the asset routes they take no bearer (the Service is
in-cluster only, with no route out) and apply no rating cap and no person's
libraries, as a stream token already authorizes the request.

`GET /api/v1/items/{id}/playback` is where an item's package and its original
are:

```json
{"itemId": "f001aeff-9c18-4183-b51b-51403af2515e", "type": "movie",
 "package": {"versionId": "9a2e4f60-1b2c-4d3e-8f4a-5b6c7d8e9f00",
             "dir": "/var/lib/katalog/movies/f0/f001aeff-9c18-4183-b51b-51403af2515e/versions/9a2e4f60-1b2c-4d3e-8f4a-5b6c7d8e9f00",
             "record": "package.json", "completedAt": "2026-10-06T09:00:00Z"},
 "previous": [{"versionId": "77c1d2e3-f405-4a6b-9c8d-0e1f2a3b4c5d",
               "dir": "/var/lib/katalog/movies/f0/f001aeff-9c18-4183-b51b-51403af2515e/versions/77c1d2e3-f405-4a6b-9c8d-0e1f2a3b4c5d",
               "record": "package.json"}],
 "original": {"path": "/var/lib/katalog/.work/incoming/Sintel (2010).mkv", "sourceId": "0b6c6a52-8d1e-4f3a-9b2c-1d4e5f6a7b8c"},
 "pictureArea": {"frameWidth": 1920, "frameHeight": 1080, "x": 0, "y": 138, "width": 1920, "height": 804}}
```

- `package` is the package that plays: the item's complete version
  (katalog-manager's migration 040, `com_nalet_katalog_itemversions`), its
  folder, and the record in it to read the package by. `null` when the item
  has no package; a series has none.
- `previous` are the item's superseded versions that are not removed yet, the
  one superseded last first. A superseded version stays on the storage for a
  grace before it is removed, so a playback session started on it may finish
  on it.
- `original` is the file the item was taken in from (its primary asset), with
  the source it is (`sourceId`, `null` when the catalog does not say); `null`
  once it was retired after packaging, or when there is none.
- `pictureArea` is the part of the frame the picture fills, in pixels of the
  frame it was measured in. Many sources keep a full frame with a wider
  picture letterboxed inside it, black bars baked into the video (a 1920x1080
  frame whose picture is 1920x804 at y 138), or a narrower one pillarboxed; a
  player fits the area to the screen rather than the frame. The analyzer
  measures it and katalog-manager keeps it (its migration 054); it is the area
  measured of what the item plays now, as 054's view
  `com_nalet_katalog_currentpictureareas` holds it: its complete version, or
  an original that version was made of whose picture has the shape of the
  version's package (its frame's display aspect, with the pixel aspect the
  measurement read: an anamorphic original's area holds for its package of
  square pixels, one of another shape is measured again); for an item without
  one, its original (of
  its source, and of the size it has) or its package from before the
  library. Omitted when nothing is measured of
  that (a measurement pending, unknown or failed says nothing, and a row of a
  file the item no longer plays is none until the item is measured again),
  when the picture fills the whole frame, and for a series.
- `originalLanguage` is the language the item was made in, an ISO 639-2 code
  (`zxx` for one without dialogue), an episode's its series'; a stream service
  marks the audio tracks in it. Omitted when nothing says it.
- `coveredBy` is sent for an episode held in the file of another, its holder,
  whose package, previous versions, original and picture area these are (see
  [Episodes that share a file](#episodes-that-share-a-file)); omitted for
  every other item.
- 404 for an id of no item.

Before 040, and for an item packaged before the library, the package is the
folder of the item's packaged asset, read by its `manifest.json`, with no
version, no `completedAt` and nothing previous:

```json
{"itemId": "f001aeff-9c18-4183-b51b-51403af2515e", "type": "movie",
 "package": {"versionId": null, "dir": "/var/lib/katalog/packages/movies/f0/f001aeff-9c18-4183-b51b-51403af2515e",
             "record": "manifest.json"},
 "previous": [],
 "original": {"path": "/var/lib/katalog/media/Sintel (2010).mkv", "sourceId": null}}
```

`GET /api/v1/extras/{extraId}/playback` is where an extra's package is: its
folder, the record to read it by (`package.json` for an extra packaged into its
title's folder in the library, `manifest.json` for one in the package store),
the title it belongs to and when it was packaged. 404 unless the extra is
packaged and not removed; a hidden one, or one whose original went missing,
still plays by its id. Its `pictureArea` is the one measured of its package
(in the library, the package of its package id), and is omitted as an item's
is: a row of the package it had before it was packaged anew is none.

```json
{"extraId": "2b7c9e10-3d4f-4a5b-8c6d-7e8f9a0b1c2d", "itemId": "ea886f9b-0d06-4f0f-babb-d2a1162f9b01",
 "dir": "/var/lib/katalog/movies/ea/ea886f9b-0d06-4f0f-babb-d2a1162f9b01/extras/2b7c9e10-3d4f-4a5b-8c6d-7e8f9a0b1c2d",
 "record": "package.json", "packagedAt": "2026-10-06T11:00:00Z",
 "pictureArea": {"frameWidth": 1920, "frameHeight": 1080, "x": 0, "y": 132, "width": 1920, "height": 816}}
```

`GET /api/v1/packaged-ids` answers `{"ids": [...]}`: the movies and episodes
that have a packaged asset, in id order, before the library and in it alike.

`GET /api/v1/items/{id}/asset` answers the item's file: its primary asset, else
the first of its files by path. It never answers the item's package, nor an
original retired after packaging (whose file is gone): an item that has
nothing else is 404.

A read-only role granted the catalog's tables before 040 created the versions'
may not read them until it is granted them (`GRANT SELECT ON
com_nalet_katalog_itemversions TO <role>`; 040 grants `cloud_katalog_ro`).
Until then an item is answered from its packaged asset, which in the library
is its version's `package.json`, so the same folder plays, with nothing
previous. Likewise for 054's view (`GRANT SELECT ON
com_nalet_katalog_currentpictureareas TO <role>`; 054 grants
`cloud_katalog_ro`, and the view reads the table beneath it as its owner):
until then, and on a catalog without 054, the answers leave `pictureArea` out.

### Files by name

The paths in these answers (`dir`, `path`, `styledPath`) are full paths in
katalog-manager's container. A service that mounts a volume elsewhere asks for
names with the header `Zaentrum-File-Names: 1`: a file is then its volume and the
path on it, `media:/movies/f0/…`, and the answer carries the same header. This
service mounts nothing; it reads where katalog-manager has each volume in the
statement that reads the path (katalog-manager's migration 083,
`com_nalet_katalog_volumes`).

| The catalog | Asked with the header |
| --- | --- |
| has the line of each file's volume | names, and the header |
| has no such table or no lines; or the role may not read it | full paths, and no header |
| has lines, and a file of the answer has no name: it lies on none of their volumes, or its name on the disk is no UTF-8 | full paths for the whole answer, and no header; the log says the route and the id once |

An answer without the header, or from an older version, has full paths. An answer
to a request without the header is what it always was. 083 gives the table to
whoever may read the titles; else `GRANT SELECT ON com_nalet_katalog_volumes TO
<role>`. When the table goes while this service runs, the answer is read once
more, without it.

## Styled subtitles and fonts

A styled subtitle (an ASS or an SSA script) is packaged as every subtitle is,
its WebVTT file the one every client plays, and its package keeps the script
as it was beside it, with the fonts the original carried (katalog-manager's
migration 053). A player that draws styles (libass) reads the script and loads
the fonts; every other client is served what it was before.

- With `include=subtitles` a subtitle whose package keeps its script sends
  `styled_format`, the script's format (`ass`); the rest of its entry is as
  before. The item sends `fonts`, the fonts of the package it plays, in their
  order: each its `id`, its `format` (`ttf`, `otf`, `ttc`, `woff`, `woff2`;
  omitted for bytes that are none of them) and the `names` a style asks for
  it by. Omitted when the package carries none, and when none of the item's
  subtitles keeps a styled original: the fonts are for those alone.
- `GET /api/v1/subtitles/{id}/asset` answers, beside the subtitle's file,
  `styledPath` and `styledFormat`, the script's file and format, for a
  subtitle that has one.
- `GET /api/v1/fonts/{id}/asset` answers a font's file as the subtitle's
  asset route answers a subtitle's: `{"itemId", "path", "format"}`, 404 for an
  id of no font. Like the asset routes it takes no bearer.

```json
"subtitles": [
  {"id": "3c1f…", "lang": "en", "label": "English", "format": "webvtt", "default": true, "styled_format": "ass"}
],
"fonts": [
  {"id": "9b0e…", "format": "ttf", "names": ["Example Sans", "Example Sans Regular", "ExampleSans-Regular"]}
]
```

On a catalog without 053 no subtitle has a script, no item has fonts and no
font is found. A read-only role granted the catalog's tables before 053
created the fonts' table may not read it until it is granted it (`GRANT SELECT
ON com_nalet_katalog_fontassets TO <role>`; 053 grants `cloud_katalog_ro`);
until then an item has no fonts, rather than failing.

## Episodes that share a file

One file may hold two episodes or more (a double-length finale). It is never
split: it is packaged once, and plays for every episode it holds. The file
belongs to its holder, the first episode it holds, as do its source, its
versions and its package. Every other episode it holds, one it covers, keeps
an item of its own (its title, its numbers) and no file, and names the holder
(katalog-manager's migration 045, `com_nalet_katalog_items.coveredby`).

- Every read of an item says which file it shares: the item by id, the lists,
  a series' episodes and a person's filmography. A covered episode sends
  `coveredBy`, its holder's id; the holder sends `covers`, the ids of the
  other episodes its file holds, in episode order, and `episodeEnd`, the
  number of the last of them. Each is omitted on every other item, which is
  sent as before.

```json
{"items": [
  {"id": "a1b2c3d4-e5f6-4a7b-8c9d-0e1f2a3b4c5d", "type": "episode", "title": "Finale, Part One",
   "season_number": 1, "episode_number": 9, "parent_id": "3f6b2c1e-8d4a-4e7f-9b0c-5a1d2e3f4a5b",
   "covers": ["0c9d8e7f-6a5b-4c3d-9e1f-2a3b4c5d6e7f"], "episodeEnd": 10},
  {"id": "0c9d8e7f-6a5b-4c3d-9e1f-2a3b4c5d6e7f", "type": "episode", "title": "Finale, Part Two",
   "season_number": 1, "episode_number": 10, "parent_id": "3f6b2c1e-8d4a-4e7f-9b0c-5a1d2e3f4a5b",
   "coveredBy": "a1b2c3d4-e5f6-4a7b-8c9d-0e1f2a3b4c5d"}
], "total": 2}
```

- A covered episode plays its holder's file, and is playable exactly when the
  holder is: `/items/{id}/playback` answers it the holder's package, previous
  versions, original and picture area, and names the holder in `coveredBy`;
  `/items/{id}/asset` answers the holder's file; `/packaged-ids` lists it when
  the holder has a package. Whatever a covered episode holds itself is not
  read.
- Its subtitles (`include=subtitles`) and its segments (`include=segments`,
  `/items/{id}/segments`) are those of the file it plays, the holder's. The
  rest of it (its title, its numbers, its credits, its genres) is its own.
- The episodes a holder covers are found by 045's index on the column.

On a catalog without 045, or with a role that may not read the column, no
episode is covered and every answer is as before.

## Identities

Every item says the identities its title has outside the catalog, as
enrichment found them (the catalog's base table
`com_nalet_katalog_itemexternalids`): `externalIds`, for each source the
catalog keeps an id of it in, keyed as stored, that id. The sources in use are
`tmdb`, `tvdb` and `imdb` for a film or a series, `tmdb-collection` for a film
(the reference database's id of the series of films it belongs to, not the id
of a [collection](#collections) here), and `tmdb-episode` for an episode.

```json
{"id": "f001aeff-9c18-4183-b51b-51403af2515e", "type": "movie", "title": "A Film", "year": 2024,
 "externalIds": {"imdb": "tt0004711", "tmdb": "4711"}}
```

- On every read of an item: by id, the lists, a series' episodes, more like a
  title and a person's filmography. Omitted when the catalog keeps none, so
  such an item is sent as before.
- A row whose source or id is blank is none. Of two ids of one source the
  catalog keeps for a title (nothing stops it), the same one is sent every
  time.
- A role that may not read the table is served its items without them, until
  it may (`GRANT SELECT ON com_nalet_katalog_itemexternalids TO <role>`).

## When an episode was added

`GET /api/v1/series/{id}/episodes` says of each episode when the catalog got
it (6.C27), so that a caller can tell an episode that was there at a time from
one added since:

```json
{"id": "e26", "type": "episode", "title": "Later", "year": 2026, "added_at": "2026-11-05T18:30:00Z"}
```

`added_at` is the item's `createdat`, which the catalog keeps in UTC, as an
RFC 3339 time. It is omitted where the catalog holds none, and on every other
read. It is the date the catalog holds now: whatever katalog-manager writes to
`createdat` is what is sent.

## Holdings by identity

A service that thinks in those identities rather than in catalog ids, such as
an addon, asks what the library holds by them (the platform's
[ADR-0012](https://github.com/zaentrum/zaentrum/blob/main/docs/adr/0012-catalog-identity-for-addons.md)).
The holdings say what the library holds, and never what anyone wants.

`GET /api/v1/holdings?type=series&tmdb=97546` (or `tvdb=`, `imdb=`) answers
the series that carries the identity, season by season:

```json
{"seriesId": "3f6b2c1e-8d4a-4e7f-9b0c-5a1d2e3f4a5b", "title": "A Show", "year": 2020,
 "externalIds": {"imdb": "tt9208876", "tmdb": "97546", "tvdb": "362392"},
 "seasons": [
   {"season": 0, "episodes": [
     {"episode": 1, "itemId": "5e6f7a8b-9c0d-4e1f-8a2b-3c4d5e6f7a8b", "hasFile": true, "playable": true, "coveredBy": null}]},
   {"season": 1, "episodes": [
     {"episode": 1, "itemId": "7d6c5b4a-3e2f-4a1b-8c0d-9e8f7a6b5c4d", "hasFile": true, "playable": false, "coveredBy": null},
     {"episode": 9, "itemId": "a1b2c3d4-e5f6-4a7b-8c9d-0e1f2a3b4c5d", "hasFile": true, "playable": true, "coveredBy": null},
     {"episode": 10, "itemId": "0c9d8e7f-6a5b-4c3d-9e1f-2a3b4c5d6e7f", "hasFile": true, "playable": true,
      "coveredBy": "a1b2c3d4-e5f6-4a7b-8c9d-0e1f2a3b4c5d"}]}]}
```

- The seasons come in their order, the specials (0) among them, and each
  episode the catalog holds of the series in its season, in episode order. An
  episode without a season or an episode number has no place among them and
  is left out.
- `hasFile`: the catalog records a file for the episode, the file it was taken
  in from (as `/items/{id}/asset` answers it) or its package. An original
  retired after packaging is no file, but its package is.
- `playable`: the episode is packaged, as `/packaged-ids` says.
- A covered episode (see [Episodes that share a file](#episodes-that-share-a-file))
  names its holder in `coveredBy`, and its `hasFile` and `playable` are the
  holder's; `coveredBy` is `null` on every other episode.

`GET /api/v1/holdings?type=movie&tmdb=4711` (or `imdb=`) answers the movie:

```json
{"itemId": "f001aeff-9c18-4183-b51b-51403af2515e", "title": "A Film", "year": 2024,
 "externalIds": {"imdb": "tt0004711", "tmdb": "4711"}, "hasFile": true, "playable": true}
```

- One identity is enough, and one no title carries does not keep the others
  from finding it. Identities that name different titles are 400.
- A tmdb id names a title with its type: TMDB numbers films and shows apart.
- 404 when no title of the type carries any of the identities given.
- `year` is `null` when the catalog does not know it; `externalIds` are all
  the title's identities.
- A title the catalog holds twice (two series that carry one identity, as a
  show the scanner made twice) is answered as one: a series as the first of
  them made, with the episodes of each; a movie as the one that plays, else
  one with a file, else the first made.

`GET /api/v1/holdings?type=series` (or `type=movie`) pages every title of the
type, so a service can follow the whole library without copying it:

```json
{"items": [
   {"itemId": "3f6b2c1e-8d4a-4e7f-9b0c-5a1d2e3f4a5b", "title": "A Show", "year": 2020,
    "externalIds": {"imdb": "tt9208876", "tmdb": "97546", "tvdb": "362392"}, "heldEpisodes": 4}],
 "page": 1, "pageSize": 200, "total": 2}
```

- In id order, which renaming a title does not change. `page` from 1,
  `pageSize` 200 unless asked, at most 1000. `total` is how many titles of the
  type there are; page 1 is there when there are none, and a later page past
  the last is 400.
- A title the catalog keeps no identity of is listed with `externalIds: {}`.
- `heldEpisodes`, on a series only: how many of its episodes have a file, as
  its holdings count them.

A request the holdings cannot answer is 400 with `{"error": "..."}` saying
why: no `type` or another one; an identity the type is not looked up by
(`tvdb` for a movie); one empty or malformed (a tmdb or tvdb id is a number,
an imdb id `tt` and a number), or given twice with two values; identities that
name different titles; `page` or `pageSize` no whole number in range, a page
past the last, or either with an identity; and a parameter the holdings do not
take, so that a misspelt identity is not read as a request for the listing.
404 says which identities nothing carries. While the role may not read the
identities the holdings are 503, never an answer that nothing is held.

Who reads them is who reads the catalog: the route is behind the bearer like
every other read, and the verifier admits any token of the issuer for one of
`KATALOG_API_OIDC_AUDIENCE`'s audiences, a signed-in person's and an addon's
service account's (the realm role `zaentrum-addon`) alike. katalog-api checks
no role. An addon's client needs that audience on its tokens, as the bundled
realm's clients have `chino`.

The holdings are the library's, not a viewer's: no rating cap applies to them,
nor anything else that leaves a title out of a viewer's lists. So they are
never served to a request capped at an age: one whose bearer carries
`max_rating`, or that passes the `max_rating` parameter, is 403, as a capped
viewer is served nothing above the cap; and so is one limited to some
libraries, by the claim or the parameter `libraries`.

The identities have no index but their primary key, as katalog-manager creates
the table. So a lookup by identity reads the table once (a hash join of the
identities asked), and so does each page of the listing and each read of items
for the identities of all of them, in one query by their ids. An index on
`(source, externalid)` would serve the lookups, and one on `(item_id)` the
reads. A series' episodes are found by `parent_id`, which has no index either;
their files by `idx_playbackassets_item` (042), their holders by 045's index.

## Catalog schema

The tables belong to katalog-manager, which migrates them while this service
runs, so the two can roll out in either order. A column or table a migration
adds is read once the catalog has it and the role may SELECT it; until then
the field it fills is omitted from the response. A column found is
remembered; one missing is looked for again on the next request, so a
migration is picked up without a restart. A statement that is refused because a
table is gone or may not be read any more has all of them looked for again.

## Local development

```bash
go run ./cmd/server
curl localhost:8080/healthz
curl localhost:8080/api/v1/items
```

Set:

| Env | Default |
| --- | --- |
| `KATALOG_API_ADDR` | `:8080` |
| `KATALOG_API_PG_URL` | empty -> no DB |
| `KATALOG_API_OIDC_ISSUER` | your OIDC issuer's discovery URL |
| `KATALOG_API_OIDC_AUDIENCE` | `katalog` |

## Tests

```bash
go test ./...
```

The store and handler tests that need PostgreSQL are skipped unless
`KATALOG_API_TEST_DATABASE_URL` names a database in which they may create
and drop schemas and roles (each test makes its own schema, with the catalog
tables before and after the migrations it reads: 030, 032, 036, 038, 039, 040,
045, 046, 049, 053, 054, 061, 069, 070 and 083). CI runs them against PostgreSQL 16. The search's golden
queries (`internal/store/search_test.go`) rank a fixture catalog as a viewer
should see it.
A throwaway server:

```bash
initdb -D /tmp/pg-katalog-api -U postgres --auth=trust
pg_ctl -D /tmp/pg-katalog-api -o "-p 55434 -c listen_addresses=127.0.0.1" -l /tmp/pg-katalog-api.log start
KATALOG_API_TEST_DATABASE_URL='postgres://postgres@127.0.0.1:55434/postgres?sslmode=disable' go test ./...
pg_ctl -D /tmp/pg-katalog-api stop
```

It needs the `unaccent` and `pg_trgm` extensions (PostgreSQL contrib), as the
catalog does.

## Build the container

```bash
docker build -t zaentrum/katalog-api .
```

Build and push the image to your own registry and update the image reference
in the `k8s/` manifests for your environment.

## License

[MPL-2.0](LICENSE).
