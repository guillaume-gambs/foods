# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

"Guillaume Gastronomic Gauge" - lets friends and family look up how much Guillaume likes a
given food, on a 0-5 rating scale.

**Mid-migration** from a static GitHub Pages site to a self-hosted Go + SQLite server (see
the roadmap in [README.md](README.md)). The frontend stays vanilla JS; it now reads
`/api/foods` instead of `foods.json`. The legacy file, now `internal/seed/foods.json`, is embedded in the
binary and only seeds an empty database. Never put it back in `html/`: it holds ratings.

UI text is in French. Per repo convention, code and documentation are written in English;
user-facing strings stay French.

## Commands

```bash
# Run the full stack locally (build + run, port 8090 by default; 8080 is often taken)
INIT_DB=true docker compose up -d --build   # INIT_DB only the first time: creates the database
curl localhost:8090/api/healthz

# Run the server directly without Docker (Go 1.26+)
go build ./... && go vet ./...
go run ./cmd/server            # serves on :8080, db at ./data/aliment.db (must exist, or INIT_DB=true)
go run ./cmd/server reset-password admin   # prints a new password
go run ./cmd/server backup > copy.db   # consistent, checked copy, even while the server runs

# Tear down (keep data) / wipe the SQLite volume
docker compose down
docker compose down -v
```

Env vars (see [cmd/server/main.go](cmd/server/main.go)): `ADDR`, `DB_PATH`, `STATIC_DIR`, `INIT_DB`,
`ADMIN_USERNAME`, `ADMIN_PASSWORD` (first run only), `COOKIE_SECURE`, `TRUST_PROXY`
(rate limiting reads `X-Forwarded-For`), and `HOST_IP` and `HOST_PORT` for compose. Tests: `go test ./...`.

## Deployment

Target: Docker, both local and on a Raspberry Pi 2 (ARMv7), behind the Pi's existing
HAProxy (TLS termination). The ARM image is cross-compiled on the PC: keep the final stage of the
Dockerfile free of `RUN`, which would need an emulator. The SQLite DB lives on a mounted volume
(`/data`), never in the container layer. [scripts/backup.sh](scripts/backup.sh) is meant for cron.

The old static site is still served from the `gh-pages` branch: keep it until the domain moves to the Pi.

## Architecture

### Backend (Go)

- [cmd/server/main.go](cmd/server/main.go) - entry point: opens the DB, seeds on first run, serves.
- [internal/db/](internal/db/) - opens SQLite (pragmas via DSN: WAL, foreign_keys, busy_timeout)
  and applies the embedded [schema.sql](internal/db/schema.sql) idempotently. A column added to an
  existing table must also be listed in `migrate()`.
- [internal/seed/seed.go](internal/seed/seed.go) - one-time migration of `foods.json` into the
  DB when the `foods` table is empty. Food names are globally **unique**; the 7 legacy foods
  filed under two categories are deduped (first occurrence wins, dropped ones logged).
- [internal/server/server.go](internal/server/server.go) - read API + static file server.
  `/api/foods` returns the legacy `{name, category, rating}` shape (rating is an int or `""`)
  so the frontend swap stays trivial. **Not rated = no row in `ratings`** (the old `rating: ""`
  sentinel is gone server-side; it only survives in the JSON the API emits for compatibility).

- Other files of `internal/server/`:
  - shared: `middleware.go` (security headers, rate limit, session, impersonation guard), `http.go` (JSON,
    errors, `transact()`), `store.go` (`queryAll()`), `limit.go` (limits are set in `New()`), `events.go` (log)
  - accounts: `auth.go`, `register.go` (users are `pending` until an admin approves, which creates the
    profile), `users.go` (admin management, passwords), `email.go`, `impersonate.go`, `admin.go` (API only)
  - ratings: `ratings.go`, `foods.go`, `suggestions.go`, `export.go` (ZIP, one a day), `compare.go`
  - people: `visibility.go`, `families.go`, `heads.go` (requests for a new family head), `friends.go`,
    `records.go` (game)
  - `requests.go` (processed requests), `guide.go` (admin guide)
- `auth.EnsureProfileOwner()` creates the `guillaume` account.

Ratings are private by default. `visibleProfiles()` is the only place that decides who sees whose list
(self, accepted family or friend, public); any new endpoint exposing ratings must use it. Admins get no
privileged view and cannot write ratings: they must impersonate. Families and friendships need the other person's acceptance.

Users log in with their username or `email` (`email.go`). Emails are **not verified**: never use one to grant
access, and only show them to their user and to admins. New foods go through `addFood()` (`foods.go`).

Impersonation (`impersonate.go`): the admin's session is marked `acting_as`; `currentUser()` then returns the user.
The session is resolved once per request, by `withUser()`: never look it up again in a handler.
The page sends `X-Account-Id` (`apiFetch()` in `ui.js`): a tab left open after a change of account gets 401.
Writes are refused unless listed in `impersonationWrites`. Record `u.realID`, not `u.ID`, as author of a change.
Sessions are stored hashed: always go through `sessionID(r)`. The CSP forbids inline scripts.
`index.html` is public: admin-only text goes through the API (`guide.go`).

`logEvent()` feeds the admin log page; never pass it passwords or unknown usernames as typed.

Every rating change goes through `saveRating()`, which also writes `rating_history`.

Key schema idea: separate **`users`** (accounts that authenticate) from **`profiles`** (taste
subjects; Guillaume is one). Ratings are per `(profile, food)`; the food catalog is global.

### Frontend (`html/`)

A single `FoodApp` class instantiated on `DOMContentLoaded`: `script.js` holds the core and search;
`game.js`, `rating.js`, `social.js` (compare, families, friends), `account.js` (login, settings,
suggestions, admin) and `logs.js` add
methods to its prototype; `router.js` maps panels to `#/...` URLs (call `syncURL()` when the visible
state changes); `ui.js` has the shared helpers. Build DOM with `h()`, never with
`innerHTML`: names come from users. The modes coexist as
`.content-panel` divs; `switchMode()` toggles the `active` class. Wiring is by element `id`. Forms go through `onSubmit()`,
dialogs are native `<dialog>`s (`openModal()`), messages use `showToast()` (never `alert()` or `prompt()`), and `askPassword()` confirms sensitive admin actions.
Logging out reloads the page so that no private data stays in it.

Frontend details:

- `script.js` loads one shared `this.foods` array from `/api/foods`. Renaming an element
  `id` in `index.html` requires the matching `getElementById` update in `script.js`.
- `rating` in the array is an integer `0`-`5` or the empty string `""` (unrated). This
  empty-string sentinel is still load-bearing **client-side**: it has its own emoji mapping,
  sorts first in filters, and is excluded from the game. Server-side, unrated = no `ratings` row.
- `styles.css` - rating colors keyed by class `rating-0` .. `rating-5` and `rating-empty`,
  applied per-row in `displayFoods()`.

### Main modes

Admin accounts only get the admin panel, settings and guide (`ADMIN_MODES` in `router.js`); the panel is
split into views (`showAdminView()`: requests, suggestions, foods, users, history, logs).

1. **Search/Explore** - `search()` filters `this.foods` with `findFoods()` (start of words, ignoring accents and
   plurals, then one typo) plus multi-select category and rating tag filters, folded on phones.
2. **Game/Guess** - binary like/dislike guess. The split is hardcoded in `makeGuess()`:
   ratings `0,1` = "dislike", `2,3,4,5` = "like". If you change the rating scale or this
   threshold, update both. Tracks score/streak/total in-memory; only the best streak persists
   (`/api/records` when logged in, localStorage key `best-streak` for visitors).
3. **Suggest** - logged-in users propose foods; accepting one in the admin panel adds it to the catalog.
4. **Rate** - hidden for users without a profile, such as the admin; quick cards (default for an empty profile), list, history.
   The cards start with `STARTER_FOODS`, the same for everyone; its names must match the catalog.
5. **Compare / Families** - both read `/api/compare`; the aggregation is client-side in `social.js`.

Swipe (`attachSwipe()`) and keyboard (`handleKey()`) drive both the game and the quick cards.

`emojiMappings` at the top of `script.js` is the single source of truth mapping each rating
(including `''`) to its emoji and French label; both display and game logic read from it.

## Notes

- `public/` contains only a `.empty` placeholder and is unused by the live site.
