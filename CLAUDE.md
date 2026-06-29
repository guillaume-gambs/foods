# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

"Guillaume Gastronomic Gauge" (deployed at foods.gambs.eu) - a single-page static site
that lets friends and family look up how much Guillaume likes a given food, on a 0-5
rating scale. There is no build step, no framework, and no backend: just HTML, CSS,
vanilla JS, and a JSON data file served by nginx.

UI text is in French. Per repo convention, code and documentation are written in English;
user-facing strings stay French.

## Commands

```bash
# Build the image
docker build -t foods-like:v1 .

# Run locally on http://localhost/
docker rm -f test-foods-like ; docker run -d -p 80:80 -v ./html:/usr/share/nginx/html/ --name test-foods-like foods-like:v1
```

The `-v ./html:...` volume mount means edits to files in `html/` are reflected on refresh
without rebuilding the image. There are no tests, linters, or package manager.

## Deployment

Push to `master` triggers `.github/workflows/main.yaml`, which publishes the contents of
`html/` to the `gh-pages` branch via `peaceiris/actions-gh-pages` (CNAME `foods.gambs.eu`).
The `html/` directory IS the deployed artifact - anything outside it is not served.

## Architecture

Everything live runs from `html/`:

- `foods.json` - the data source. Array of `{name, category, rating}`. `rating` is an
  integer `0`-`5`, or an empty string `""` for unrated foods. This empty-string sentinel
  is load-bearing: it has its own emoji mapping, sorts first in filters, and is excluded
  from the guessing game. Preserve it when editing.
- `script.js` - a single `FoodApp` class instantiated on `DOMContentLoaded`. It owns all
  three modes via one shared `this.foods` array loaded from `foods.json`.
- `index.html` - all three modes coexist as `.content-panel` divs; `switchMode()` toggles
  the `active` class. Wiring is by element `id`, so renaming an id in the HTML requires
  the matching `getElementById` update in `script.js`.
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
