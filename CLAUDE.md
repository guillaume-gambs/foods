# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

"Guillaume Gastronomic Gauge" - lets friends and family look up how much Guillaume likes a
given food, on a 0-5 rating scale.

**Mid-migration** from a static GitHub Pages site to a self-hosted Go + SQLite server (see
the roadmap in [README.md](README.md)). The frontend stays vanilla JS; it now reads
`/api/foods` instead of `foods.json` (with a fallback to the static file). The legacy
`foods.json` is the seed source, no longer the runtime source of truth.

UI text is in French. Per repo convention, code and documentation are written in English;
user-facing strings stay French.

## Commands

```bash
# Run the full stack locally (build + run, port 8090 by default; 8080 is often taken)
docker compose up -d --build
curl localhost:8090/api/healthz

# Run the server directly without Docker (Go 1.26+)
go build ./... && go vet ./...
go run ./cmd/server            # serves on :8080, db at ./data/aliment.db

# Tear down (keep data) / wipe the SQLite volume
docker compose down
docker compose down -v
```

Env vars (see [cmd/server/main.go](cmd/server/main.go)): `ADDR`, `DB_PATH`, `STATIC_DIR`,
`FOODS_JSON`, and `HOST_PORT` for compose. There are no Go tests yet.

## Deployment

Target: Docker, both local and on a Raspberry Pi 2 (ARMv7), behind the Pi's existing
HAProxy (TLS termination). Multi-arch image via `docker buildx` is still TODO. The SQLite
DB lives on a mounted volume (`/data`), never in the container layer.

The old GitHub Pages flow ([.github/workflows/main.yaml](.github/workflows/main.yaml),
publishing `html/` to `gh-pages`) predates this migration and will be retired.

## Architecture

### Backend (Go)

- [cmd/server/main.go](cmd/server/main.go) - entry point: opens the DB, seeds on first run, serves.
- [internal/db/](internal/db/) - opens SQLite (pragmas via DSN: WAL, foreign_keys, busy_timeout)
  and applies the embedded [schema.sql](internal/db/schema.sql) idempotently.
- [internal/seed/seed.go](internal/seed/seed.go) - one-time migration of `foods.json` into the
  DB when the `foods` table is empty. Food names are globally **unique**; the 7 legacy foods
  filed under two categories are deduped (first occurrence wins, dropped ones logged).
- [internal/server/server.go](internal/server/server.go) - read API + static file server.
  `/api/foods` returns the legacy `{name, category, rating}` shape (rating is an int or `""`)
  so the frontend swap stays trivial. **Not rated = no row in `ratings`** (the old `rating: ""`
  sentinel is gone server-side; it only survives in the JSON the API emits for compatibility).

Key schema idea: separate **`users`** (accounts that authenticate) from **`profiles`** (taste
subjects; Guillaume is one). Ratings are per `(profile, food)`; the food catalog is global.

### Frontend (`html/`, unchanged structure)

A single `FoodApp` class instantiated on `DOMContentLoaded`. Three modes coexist as
`.content-panel` divs; `switchMode()` toggles the `active` class. Wiring is by element `id`.

Frontend details:

- `script.js` loads one shared `this.foods` array from `/api/foods`. Renaming an element
  `id` in `index.html` requires the matching `getElementById` update in `script.js`.
- `rating` in the array is an integer `0`-`5` or the empty string `""` (unrated). This
  empty-string sentinel is still load-bearing **client-side**: it has its own emoji mapping,
  sorts first in filters, and is excluded from the game. Server-side, unrated = no `ratings` row.
- `styles.css` - rating colors keyed by class `rating-0` .. `rating-5` and `rating-empty`,
  applied per-row in `displayFoods()`.

### The three modes (all in `FoodApp`)

1. **Search/Explore** - `search()` filters `this.foods` by accent-insensitive text match
   (`removeAccents`) plus multi-select category and rating tag filters.
2. **Game/Guess** - binary like/dislike guess. The split is hardcoded in `makeGuess()`:
   ratings `0,1` = "dislike", `2,3,4,5` = "like". If you change the rating scale or this
   threshold, update both. Tracks score/streak/total in-memory; only `bestStreak` persists
   (localStorage key `best-streak`).
3. **Suggest** - lets visitors propose foods. Suggestions are stored only in the visitor's
   own localStorage (key `food-suggestions`), capped at 5 displayed. They are NOT sent
   anywhere and never reach `foods.json` - adding a real food is a manual edit to the JSON.

`emojiMappings` at the top of `script.js` is the single source of truth mapping each rating
(including `''`) to its emoji and French label; both display and game logic read from it.

## Notes

- `html/food-rating-game.html` is a standalone experimental page, not linked from the main
  app or the deploy flow.
- `public/` contains only a `.empty` placeholder and is unused by the live site.
