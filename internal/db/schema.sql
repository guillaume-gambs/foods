-- Schema for the Guillaume Gastronomic Gauge backend.
-- Applied idempotently on startup (CREATE TABLE IF NOT EXISTS).

-- Accounts that authenticate.
CREATE TABLE IF NOT EXISTS users (
    id            INTEGER PRIMARY KEY,
    username      TEXT NOT NULL UNIQUE,
    email         TEXT,                          -- lowercase, unique (index in migrate), not verified
    password_hash TEXT NOT NULL,                 -- argon2id
    role          TEXT NOT NULL DEFAULT 'editor'
                  CHECK (role IN ('admin','editor')),
    -- Self-registered accounts stay 'pending' until an admin approves them.
    status        TEXT NOT NULL DEFAULT 'active'
                  CHECK (status IN ('pending','active')),
    display_name  TEXT,                          -- names the profile on approval
    suspended_at  TEXT,                          -- set = login blocked by an admin
    last_export_at TEXT,                         -- limits data exports to one a day
    created_at    TEXT NOT NULL DEFAULT (datetime('now')),
    last_login_at TEXT
);

-- Taste subjects ("Guillaume" is one profile).
CREATE TABLE IF NOT EXISTS profiles (
    id            INTEGER PRIMARY KEY,
    name          TEXT NOT NULL,
    slug          TEXT NOT NULL UNIQUE,
    is_public     INTEGER NOT NULL DEFAULT 0,    -- 0: only family and friends see the ratings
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

-- Log of account requests. Kept apart from users: a rejected request deletes
-- its user, and an account may be deleted later.
CREATE TABLE IF NOT EXISTS account_requests (
    id           INTEGER PRIMARY KEY,
    username     TEXT NOT NULL,
    display_name TEXT NOT NULL,
    status       TEXT NOT NULL DEFAULT 'pending'
                 CHECK (status IN ('pending','accepted','rejected')),
    requested_at TEXT NOT NULL DEFAULT (datetime('now')),
    reviewed_by  INTEGER REFERENCES users(id) ON DELETE SET NULL,
    reviewed_at  TEXT
);

-- Append-only log of rating changes. NULL = not rated.
CREATE TABLE IF NOT EXISTS rating_history (
    id         INTEGER PRIMARY KEY,
    profile_id INTEGER NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
    food_id    INTEGER NOT NULL REFERENCES foods(id)    ON DELETE CASCADE,
    old_rating INTEGER,
    new_rating INTEGER,
    changed_at TEXT NOT NULL DEFAULT (datetime('now')),
    changed_by INTEGER REFERENCES users(id) ON DELETE SET NULL
);
CREATE INDEX IF NOT EXISTS idx_history_profile ON rating_history (profile_id, id);

-- Groups of profiles whose tastes are viewed together.
CREATE TABLE IF NOT EXISTS families (
    id         INTEGER PRIMARY KEY,
    name       TEXT NOT NULL,
    created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
    created_at TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE TABLE IF NOT EXISTS family_members (
    family_id  INTEGER NOT NULL REFERENCES families(id) ON DELETE CASCADE,
    profile_id INTEGER NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
    role       TEXT NOT NULL DEFAULT 'member' CHECK (role IN ('head','member')),
    status     TEXT NOT NULL DEFAULT 'accepted' CHECK (status IN ('pending','accepted')),
    PRIMARY KEY (family_id, profile_id)
);

-- One row per pair of people, whoever asked.
CREATE TABLE IF NOT EXISTS friendships (
    requester_id INTEGER NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
    addressee_id INTEGER NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
    status       TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','accepted')),
    created_at   TEXT NOT NULL DEFAULT (datetime('now')),
    PRIMARY KEY (requester_id, addressee_id)
);

-- Members asking an admin for a head, when their family has none available.
CREATE TABLE IF NOT EXISTS head_requests (
    id           INTEGER PRIMARY KEY,
    family_id    INTEGER REFERENCES families(id) ON DELETE SET NULL,
    profile_id   INTEGER REFERENCES profiles(id) ON DELETE SET NULL,
    family_name  TEXT NOT NULL,                  -- names kept for the history
    member_name  TEXT NOT NULL,
    requested_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
    status       TEXT NOT NULL DEFAULT 'pending'
                 CHECK (status IN ('pending','accepted','rejected')),
    created_at   TEXT NOT NULL DEFAULT (datetime('now')),
    reviewed_by  INTEGER REFERENCES users(id) ON DELETE SET NULL,
    reviewed_at  TEXT
);
CREATE UNIQUE INDEX IF NOT EXISTS head_requests_pending ON head_requests(family_id) WHERE status = 'pending';

-- What happened on the server, for the admin log page. Pruned after 90 days.
CREATE TABLE IF NOT EXISTS event_log (
    id       INTEGER PRIMARY KEY AUTOINCREMENT,
    at       TEXT NOT NULL,
    category TEXT NOT NULL,
    message  TEXT NOT NULL,
    ip       TEXT NOT NULL DEFAULT ''
);

-- Server-side suggestions (logged-in users only, reviewed by an admin).
CREATE TABLE IF NOT EXISTS suggestions (
    id          INTEGER PRIMARY KEY,
    name        TEXT NOT NULL,
    category_id INTEGER REFERENCES categories(id),
    category_name TEXT,                          -- may name a category to create
    created_by  INTEGER REFERENCES users(id) ON DELETE SET NULL,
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

-- Best streak of each player at guessing each person's tastes.
CREATE TABLE IF NOT EXISTS game_records (
    player_id   INTEGER NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
    profile_id  INTEGER NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
    best_streak INTEGER NOT NULL,
    updated_at  TEXT NOT NULL DEFAULT (datetime('now')),
    PRIMARY KEY (player_id, profile_id)
);

-- Server-side sessions (HttpOnly cookie).
CREATE TABLE IF NOT EXISTS sessions (
    id         TEXT PRIMARY KEY,            -- SHA-256 of the random token in the cookie
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    expires_at TEXT NOT NULL,
    acting_as    INTEGER REFERENCES users(id) ON DELETE SET NULL, -- user impersonated by an admin
    acting_until TEXT
);
