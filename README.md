# Guillaume Gastronomic Gauge

Ceci est un petit programme qui aide mes amis et ma famille à savoir si j'aime un aliment, plat....

Il s'agit d'un petit moteur de recherche dans lequel on tape un début de mot et cela affiche une note comprise entre 0 et 5.
On peut également filtrer par catégorie d'aliments, ou par note ou les deux.

## État actuel

Site 100% statique (HTML/CSS/JS vanilla + `foods.json`) servi par nginx, déployé sur
GitHub Pages (foods.gambs.eu).

## Cap visé

Passer d'un site statique à une **application client/serveur auto-hébergée sur Raspberry Pi 2**,
avec base de données, profils multiples, authentification et jeu à classements.

> Décision d'architecture : GitHub Pages ne peut pas héberger auth, base partagée,
> classements ni rate limiting. La cible devient un serveur tournant sur le Pi. Le
> frontend actuel reste réutilisable (il appellera une API au lieu de lire `foods.json`).

## Test (dev local actuel)

### Build

```bash
docker build -t foods-like:v1 .
```

### Run

```bash
docker rm -f test-foods-like ; docker run -d -p 80:80 -v ./html:/usr/share/nginx/html/ --name test-foods-like foods-like:v1
```

On peut le tester sur http://localhost/

---

## Stack cible (proposition)

Contrainte forte : Raspberry Pi 2, ARMv7, 1 Go de RAM.

- **Backend : Go + SQLite** (`modernc.org/sqlite`, pur Go, sans CGO). Binaire statique,
  empreinte mémoire minimale. Le serveur Go sert directement le statique **et** l'API.
- **TLS : assuré par le HAProxy existant sur le Pi** (terminaison TLS + gestion du
  certificat). L'app écoute en HTTP derrière lui ; pas de reverse proxy supplémentaire.
  En local, on tourne en HTTP sans HAProxy.
- **Déploiement : Docker, en local comme sur le Pi** (un seul artefact pour les deux).
  Trois contraintes pour que ça tienne sur le Pi 2 (1 Go de RAM) :
  - **Image multi-arch** via `docker buildx` (`linux/amd64` pour le poste local,
    `linux/arm/v7` pour le Pi).
  - **Build multi-stage** : compilation du binaire Go puis image finale `scratch` ou
    `alpine` (~10-20 Mo). C'est ce qui rend Docker viable sur 1 Go de RAM.
  - **La base SQLite vit sur un volume monté depuis l'hôte**, jamais dans le conteneur
    (sinon perte des données à chaque conteneur neuf, et pas de sauvegarde possible).
  - Orchestration via `docker compose` (un seul service app).
- **Frontend : on garde le JS vanilla existant**, on remplace `fetch('foods.json')` par
  des appels `/api/...`.

Alternatives écartées : Node + better-sqlite3 (compilation native pénible sur ARMv7),
Python + FastAPI (image trop lourde pour ce Pi). Le binaire Go en image `scratch` est le
combo le plus léger sous Docker.

## Modèle de droits (décidé)

- Un **user** se connecte sur **son** profil et ne peut modifier que ses propres notes.
- L'**admin** peut *impersonate* (agir en tant qu'un autre profil), en plus de créer les
  profils, valider les suggestions et ajouter les aliments au catalogue.
- **Audit honnête de l'impersonation** : quand l'admin agit en tant qu'un profil, le champ
  `updated_by` enregistre l'**admin réel**, pas le profil impersoné. La trace reflète qui
  a vraiment fait l'action.

## Schéma de base de données (SQLite)

Principe directeur : **séparer les comptes (`users`, qui s'authentifient) des profils
(`profiles`, dont on note les goûts)**. Le catalogue d'aliments est global et partagé ;
les notes sont par couple (profil, aliment). "Non noté" = absence de ligne dans `ratings`
(le sentinel `rating: ""` actuel disparaît).

```sql
PRAGMA journal_mode = WAL;   -- meilleure concurrence lecture/écriture
PRAGMA foreign_keys = ON;

-- Comptes qui s'authentifient
CREATE TABLE users (
    id            INTEGER PRIMARY KEY,
    username      TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,                 -- argon2id
    role          TEXT NOT NULL DEFAULT 'editor'
                  CHECK (role IN ('admin','editor')),
    created_at    TEXT NOT NULL DEFAULT (datetime('now')),
    last_login_at TEXT
);

-- Sujets dont on note les goûts ("Guillaume" est un profil)
CREATE TABLE profiles (
    id            INTEGER PRIMARY KEY,
    name          TEXT NOT NULL,
    slug          TEXT NOT NULL UNIQUE,
    owner_user_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
    created_at    TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE categories (
    id   INTEGER PRIMARY KEY,
    name TEXT NOT NULL UNIQUE
);

-- Catalogue global et partagé
CREATE TABLE foods (
    id          INTEGER PRIMARY KEY,
    name        TEXT NOT NULL UNIQUE,
    category_id INTEGER NOT NULL REFERENCES categories(id),
    created_at  TEXT NOT NULL DEFAULT (datetime('now')),
    created_by  INTEGER REFERENCES users(id) ON DELETE SET NULL
);

-- Alias d'aliments (ancien TODO)
CREATE TABLE food_aliases (
    id      INTEGER PRIMARY KEY,
    food_id INTEGER NOT NULL REFERENCES foods(id) ON DELETE CASCADE,
    alias   TEXT NOT NULL UNIQUE
);

-- Notes par (profil, aliment). Absence de ligne = non noté.
CREATE TABLE ratings (
    profile_id INTEGER NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
    food_id    INTEGER NOT NULL REFERENCES foods(id)    ON DELETE CASCADE,
    rating     INTEGER NOT NULL CHECK (rating BETWEEN 0 AND 5),
    updated_at TEXT NOT NULL DEFAULT (datetime('now')),
    updated_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
    PRIMARY KEY (profile_id, food_id)
);

-- Suggestions côté serveur (remplace le localStorage actuel)
CREATE TABLE suggestions (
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

-- Scores du jeu (classements jour / mois / all-time par requête datée)
CREATE TABLE game_scores (
    id          INTEGER PRIMARY KEY,
    player_name TEXT NOT NULL,
    profile_id  INTEGER NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
    score       INTEGER NOT NULL,
    best_streak INTEGER NOT NULL,
    questions   INTEGER NOT NULL,
    played_at   TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX idx_scores_leaderboard ON game_scores (profile_id, played_at, score);

-- Sessions serveur (cookie HttpOnly)
CREATE TABLE sessions (
    id         TEXT PRIMARY KEY,            -- token aléatoire
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    expires_at TEXT NOT NULL
);
```

Les classements jour/mois/all-time sont de simples requêtes sur `game_scores` filtrées par
`played_at` (pas de table dédiée).

---

## Roadmap

### Phase 1 - Fondations (backend + données)

- [x] Mettre en place le serveur Go et le schéma SQLite ci-dessus
- [x] Script de migration `foods.json` -> base (catégories, aliments, notes du profil Guillaume)
- [x] API REST en lecture : `/api/healthz`, `/api/profiles`, `/api/categories`, `/api/foods`
- [x] API REST en écriture : `PUT /api/foods/:id/rating` (auth requise, voir phase 2)
- [x] Adapter le frontend pour consommer l'API au lieu de `foods.json`
- [x] Dockerfile multi-stage (binaire Go -> Alpine, ~21 Mo) + `docker compose`
      (un service app), base SQLite sur volume monté
- [ ] Build et publication multi-arch via `docker buildx` (`linux/amd64` + `linux/arm/v7`)

### Phase 2 - Authentification et profils

- [x] Comptes utilisateurs avec hash argon2id
- [x] Sessions par cookie HttpOnly + SameSite=Strict (Secure via `COOKIE_SECURE` en prod)
- [x] Plusieurs profils, un profil appartenant à un utilisateur
- [x] Rôle **editor** : se connecte sur son profil, ne modifie que ses propres notes
- [x] Rôle **admin** : crée les profils et les utilisateurs, peut *impersonate* un profil
- [ ] Rôle **admin** : valider/rejeter les suggestions, ajouter les aliments (dépend phase 3)
- [x] Impersonation tracée : `updated_by` = admin réel, pas le profil impersoné
- [ ] Connexion / déconnexion dans l'UI (frontend)

### Phase 3 - Notation et suggestions

- [ ] **Interface de notation en liste de smileys** pour un nouveau profil, avec recherche
      dans la liste (et virtualisation si la liste devient longue, pour le Pi)
- [ ] Suggestions stockées côté serveur (au lieu du localStorage par visiteur)
- [ ] Suggestion d'ajout quand un aliment recherché n'existe pas (ancien TODO)
- [ ] Workflow admin : transformer une suggestion acceptée en aliment du catalogue
- [ ] Gestion des alias d'aliments dans la recherche (ancien TODO)

### Phase 4 - Jeu amélioré

- [ ] Enregistrer le nom du joueur et son score en base
- [ ] Classements : meilleur score du jour / du mois / all-time
- [ ] Choisir le profil à deviner (le jeu actuel suppose un seul profil)

### Phase 5 - Sécurité et exploitation

- [ ] **Corriger la faille XSS existante** : `displayFoods()` / `displaySuggestions()`
      injectent du contenu via `innerHTML` (OK aujourd'hui car données de confiance,
      XSS stockée dès que des utilisateurs ajoutent des aliments) -> `textContent` / échappement
- [ ] Rate limiting : login (anti brute-force), suggestions, soumission de scores
- [ ] Verrouillage de compte après N échecs de connexion
- [ ] Protection CSRF sur les endpoints de modification
- [ ] Validation des entrées + requêtes paramétrées (anti-injection SQL)
- [ ] HTTPS : terminaison TLS par le HAProxy existant sur le Pi (app en HTTP derrière) ;
      penser à `X-Forwarded-For` pour que le rate limiting voie la vraie IP cliente
- [ ] Intégrité des scores : un score est soumis par le client donc falsifiable. Mitiger
      (état de jeu côté serveur ou session signée) ou assumer que c'est un jeu pour s'amuser
- [ ] **Sauvegardes SQLite régulières** (carte SD = point de défaillance du Pi) :
      `sqlite3 .backup` sur le volume monté, en cron + copie hors Pi
- [ ] Journalisation des accès et des modifications (`updated_by` déjà prévu au schéma)
- [ ] Endpoint `/health` et export CSV des données

## Licence

Voir [LICENSE](LICENSE).
