// Package seed performs the one-time migration of the legacy foods.json file
// into the database: categories, foods, the "Guillaume" profile and its ratings.
package seed

import (
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"strings"
)

// GuillaumeSlug identifies the profile the legacy ratings belong to.
const GuillaumeSlug = "guillaume"

// foodsJSON is embedded rather than put next to the page: it holds ratings.
//
//go:embed foods.json
var foodsJSON []byte

// rawFood mirrors a legacy foods.json entry. Rating is either an integer 0-5
// or the empty string "" for unrated, so it is decoded loosely.
type rawFood struct {
	Name     string          `json:"name"`
	Category string          `json:"category"`
	Rating   json.RawMessage `json:"rating"`
}

// FromFoodsJSON seeds the database from the legacy foods.json if the foods
// table is empty. It is a no-op once data exists, so it is safe to call
// on every startup.
func FromFoodsJSON(db *sql.DB) error {
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM foods`).Scan(&count); err != nil {
		return fmt.Errorf("count foods: %w", err)
	}
	if count > 0 {
		return nil
	}

	var foods []rawFood
	if err := json.Unmarshal(foodsJSON, &foods); err != nil {
		return fmt.Errorf("parse foods.json: %w", err)
	}

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	profileID, err := insertProfile(tx, "Guillaume", GuillaumeSlug)
	if err != nil {
		return err
	}

	// Food names are globally unique. The legacy data files a few foods under
	// two categories; first occurrence wins and the rest are logged, not silently
	// dropped, so they can be reconciled later.
	categoryIDs := map[string]int64{}
	seenFood := map[string]bool{}
	for _, f := range foods {
		key := strings.ToLower(f.Name)
		if seenFood[key] {
			log.Printf("seed: skipping duplicate food %q (%s) - first occurrence kept", f.Name, f.Category)
			continue
		}
		seenFood[key] = true

		catID, ok := categoryIDs[f.Category]
		if !ok {
			catID, err = insertCategory(tx, f.Category)
			if err != nil {
				return err
			}
			categoryIDs[f.Category] = catID
		}

		var foodID int64
		res, err := tx.Exec(`INSERT INTO foods (name, category_id) VALUES (?, ?)`, f.Name, catID)
		if err != nil {
			return fmt.Errorf("insert food %q: %w", f.Name, err)
		}
		foodID, _ = res.LastInsertId()

		rating, ok := parseRating(f.Rating)
		if ok {
			if _, err := tx.Exec(
				`INSERT INTO ratings (profile_id, food_id, rating) VALUES (?, ?, ?)`,
				profileID, foodID, rating,
			); err != nil {
				return fmt.Errorf("insert rating for %q: %w", f.Name, err)
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit seed: %w", err)
	}
	return nil
}

func insertProfile(tx *sql.Tx, name, slug string) (int64, error) {
	res, err := tx.Exec(`INSERT INTO profiles (name, slug, is_public) VALUES (?, ?, 1)`, name, slug)
	if err != nil {
		return 0, fmt.Errorf("insert profile %q: %w", slug, err)
	}
	return res.LastInsertId()
}

func insertCategory(tx *sql.Tx, name string) (int64, error) {
	res, err := tx.Exec(`INSERT INTO categories (name) VALUES (?)`, name)
	if err != nil {
		return 0, fmt.Errorf("insert category %q: %w", name, err)
	}
	return res.LastInsertId()
}

// parseRating turns a legacy rating value into an int. It returns ok=false for
// the empty string (unrated), so no rating row is created.
func parseRating(raw json.RawMessage) (int, bool) {
	s := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	if s == "" {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, false
	}
	return n, true
}
