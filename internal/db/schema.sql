-- Schema for the Guillaume Gastronomic Gauge backend.
-- Applied idempotently on startup (CREATE TABLE IF NOT EXISTS).

-- Accounts that authenticate.
CREATE TABLE IF NOT EXISTS users (
    id            INTEGER PRIMARY KEY,
    username      TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,                 -- argon2id (phase 2)
    role          TEXT NOT NULL DEFAULT 'editor'
                  CHECK (role IN ('admin','editor')),
    created_at    TEXT NOT NULL DEFAULT (datetime('now')),
    last_login_at TEXT
);

-- Taste subjects ("Guillaume" is one profile).
CREATE TABLE IF NOT EXISTS profiles (
    id            INTEGER PRIMARY KEY,
    name          TEXT NOT NULL,
    slug          TEXT NOT NULL UNIQUE,
    owner_user_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
    created_at    TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE IF NOT EXISTS categories (
    id   INTEGER PRIMARY KEY,
    name TEXT NOT NULL UNIQUE
);

-- Global, shared food catalog. Food names are globally unique; the legacy data
-- has a few foods filed under two categories (e.g. Avocat as Fruit and Légume),
-- deduplicated at seed time (first occurrence wins, dropped entries are logged).
CREATE TABLE IF NOT EXISTS foods (
    id          INTEGER PRIMARY KEY,
    name        TEXT NOT NULL UNIQUE,
    category_id INTEGER NOT NULL REFERENCES categories(id),
    created_at  TEXT NOT NULL DEFAULT (datetime('now')),
    created_by  INTEGER REFERENCES users(id) ON DELETE SET NULL
);

CREATE TABLE IF NOT EXISTS food_aliases (
    id      INTEGER PRIMARY KEY,
    food_id INTEGER NOT NULL REFERENCES foods(id) ON DELETE CASCADE,
    alias   TEXT NOT NULL UNIQUE
);

-- Ratings per (profile, food). No row = not rated.
CREATE TABLE IF NOT EXISTS ratings (
    profile_id INTEGER NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
    food_id    INTEGER NOT NULL REFERENCES foods(id)    ON DELETE CASCADE,
    rating     INTEGER NOT NULL CHECK (rating BETWEEN 0 AND 5),
    updated_at TEXT NOT NULL DEFAULT (datetime('now')),
    updated_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
    PRIMARY KEY (profile_id, food_id)
);

-- Server-side suggestions (replaces per-visitor localStorage).
CREATE TABLE IF NOT EXISTS suggestions (
    id          INTEGER PRIMARY KEY,
    name        TEXT NOT NULL,
    category_id INTEGER REFERENCES categories(id),
    description TEXT,
    status      TEXT NOT NULL DEFAULT 'pending'
                CHECK (status IN ('pending','accepted','rejected')),
    created_at  TEXT NOT NULL DEFAULT (datetime('now')),
    reviewed_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
    reviewed_at TEXT
);

-- Game scores (day/month/all-time leaderboards are dated queries).
CREATE TABLE IF NOT EXISTS game_scores (
    id          INTEGER PRIMARY KEY,
    player_name TEXT NOT NULL,
    profile_id  INTEGER NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
    score       INTEGER NOT NULL,
    best_streak INTEGER NOT NULL,
    questions   INTEGER NOT NULL,
    played_at   TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX IF NOT EXISTS idx_scores_leaderboard
    ON game_scores (profile_id, played_at, score);

-- Server-side sessions (HttpOnly cookie, phase 2).
CREATE TABLE IF NOT EXISTS sessions (
    id         TEXT PRIMARY KEY,            -- random token
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    expires_at TEXT NOT NULL
);
