# Guillaume Gastronomic Gauge

Ceci est un petit programme qui aide mes amis et ma famille à savoir si j'aime un aliment, plat....

Il s'agit d'un petit moteur de recherche dans lequel on tape un début de mot et cela affiche une note comprise entre 0 et 5.
On peut également filtrer par catégorie d'aliments, ou par note ou les deux.

## État actuel

- **En ligne** (foods.gambs.eu) : l'ancien site 100% statique, sur GitHub Pages.
- **Branche `feature/backend-go-sqlite`** : le serveur Go + SQLite et son frontend, pas
  encore déployés. Le workflow GitHub Pages y est supprimé : l'ancien site reste servi par la
  branche `gh-pages`, à garder jusqu'à ce que le domaine pointe vers le Pi.

## Cap visé

Passer d'un site statique à une **application client/serveur auto-hébergée sur Raspberry Pi 2**,
avec base de données, profils multiples, authentification et jeu à classements.

> Décision d'architecture : GitHub Pages ne peut pas héberger auth, base partagée,
> classements ni rate limiting. La cible devient un serveur tournant sur le Pi. Le
> frontend a été gardé : il lit une API au lieu de `foods.json`.

## Test (dev local actuel)

```bash
INIT_DB=true ADMIN_PASSWORD=change-me docker compose up -d --build   # http://localhost:8090
go test ./...
```

`INIT_DB=true` ne sert qu'à créer la base. Sans lui, le serveur refuse de démarrer si elle est absente :
un volume mal monté ne doit pas passer pour un site neuf.

`ADMIN_PASSWORD` ne sert qu'au premier démarrage ; sans lui, un mot de passe est généré et
écrit dans les logs. En production derrière HAProxy : `COOKIE_SECURE=true` et
`TRUST_PROXY=true` (avec `option forwardfor`).

Le port n'est ouvert que sur la machine elle-même : joint directement, le serveur croirait n'importe
quelle adresse `X-Forwarded-For`. Pour l'ouvrir au réseau local (test depuis un téléphone) :
`HOST_IP=0.0.0.0 docker compose up -d`, sans `TRUST_PROXY`. À faire aussi si HAProxy tourne dans un
autre conteneur, sauf si les deux partagent un réseau Docker.

Sans Docker, `go run ./cmd/server` utilise `data/aliment.db`. Pour mettre cette base, ou une
sauvegarde, dans le volume Docker :

```bash
sqlite3 data/aliment.db ".backup data/export.db"   # copie cohérente, même serveur allumé
docker compose down                                # indispensable : jamais sous un serveur allumé
docker compose create app
docker compose cp app:/data data/avant-restauration   # garde la base remplacée (dossier à créer neuf)
docker compose run --rm --user root --entrypoint rm app -f /data/aliment.db /data/aliment.db-wal /data/aliment.db-shm
docker compose cp data/export.db app:/data/aliment.db
docker compose run --rm --user root --entrypoint chown app 10001:10001 /data/aliment.db
docker compose up -d
```

Les fichiers `-wal` et `-shm` doivent partir avec l'ancienne base : laissés sur place, ils seraient
rejoués sur la base restaurée et l'abîmeraient.

## Mot de passe perdu

Un utilisateur s'adresse à un administrateur. Un administrateur en obtient un nouveau depuis le serveur, sans
l'arrêter ; ses sessions sont fermées et l'action est inscrite au journal :

```bash
sudo docker exec aliment /app/server reset-password admin   # sur le Pi
go run ./cmd/server reset-password admin                    # en local
```

La commande affiche un mot de passe temporaire, à changer aussitôt dans Paramètres. Après 5 échecs, la connexion
reste bloquée jusqu'à 15 minutes.

## Image pour le Raspberry Pi

L'image se construit sur le PC, sans émulateur : le binaire est compilé pour ARMv7 par le PC lui-même.

```bash
docker buildx build --platform linux/arm/v7 -t aliment:pi --load .
docker save -o aliment-pi.tar aliment:pi && scp aliment-pi.tar <pi>:
ssh <pi> 'sudo docker load -i aliment-pi.tar && cd /data/docker && sudo docker compose up -d aliment'
```

Sur le Pi, l'application est le service `aliment` de `/data/docker/docker-compose.yml`, avec `COOKIE_SECURE=true` et
`TRUST_PROXY=true`. Elle ne publie aucun port : seul HAProxy la joint, par le réseau Docker. Sa base est dans
`/data/docker/aliment/data`, qui doit appartenir à l'utilisateur 10001.

## Sauvegardes

`scripts/backup.sh` copie la base du conteneur, serveur allumé, vérifie la copie, garde les 30 dernières
et les envoie sur une autre machine. Sans `BACKUP_REMOTE`, elles restent sur la même carte SD que la
base, donc ne protègent pas d'une panne. Dans la crontab de root :

```cron
MAILTO=""
15 4 * * * BACKUP_SERVICE=aliment BACKUP_DIR=/data/docker/aliment/backups BACKUP_REMOTE=user@nas:backups/aliment /data/docker/aliment/scripts/backup.sh >> /data/docker/aliment/backup.log 2>&1
```

`rsync` doit être installé des deux côtés, avec une clé SSH sans mot de passe réservée à cet usage. Les
copies contiennent les emails et les empreintes des mots de passe. Pour restaurer, suivre la procédure
ci-dessus avec le fichier choisi. Faire aussi une sauvegarde avant chaque mise à jour.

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
- L'**admin** gère les comptes et n'a pas d'aliments à noter. Le profil Guillaume appartient au
  compte `guillaume`, créé au premier démarrage : son mot de passe se définit dans l'onglet Admin.
- L'admin peut prendre la place d'un utilisateur (*impersonate*) pour l'aider : mot de passe redemandé, 30 minutes au
  plus, jamais un autre admin, notes et suggestions seulement. Règles dans `internal/server/impersonate.go`.
- Sans prendre sa place, l'admin ne peut ni lire une liste privée ni modifier une note.
- Son mot de passe est redemandé pour supprimer un compte, réinitialiser un mot de passe, créer un compte par l'API
  et effacer le journal : une session volée ne suffit pas.
- Il crée aussi les profils (API), valide les suggestions, ajoute les aliments et nomme un chef aux familles qui n'en ont plus.
- **Audit honnête de l'impersonation** : quand l'admin agit en tant qu'un profil, le champ
  `updated_by` enregistre l'**admin réel**, pas le profil impersoné. La trace reflète qui
  a vraiment fait l'action.

## Schéma de base de données (SQLite)

> Proposition d'origine. Le schéma réel, avec l'historique des notes, les familles et les
> comptes en attente, est dans [schema.sql](internal/db/schema.sql).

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
- [x] Image ARMv7 construite sur le PC via `docker buildx`, testée sur le Pi

### Phase 2 - Authentification et profils

- [x] Jetons de session hachés (SHA-256), requêtes d'autres sites refusées, en-têtes de sécurité (CSP)
- [x] Comptes utilisateurs avec hash argon2id
- [x] Adresse email : obligatoire à l'inscription, unique, utilisable pour se connecter
- [ ] Envoi d'emails (SMTP) : vérifier l'adresse, mot de passe oublié sans passer par l'admin
- [x] Sessions par cookie HttpOnly + SameSite=Strict (Secure via `COOKIE_SECURE` en prod)
- [x] Plusieurs profils, un profil appartenant à un utilisateur
- [x] Rôle **editor** : se connecte sur son profil, ne modifie que ses propres notes
- [x] Rôle **admin** : crée les profils et les utilisateurs (API seulement, sans écran), peut *impersonate* un profil
- [x] Rôle **admin** : valider/rejeter les suggestions, ce qui ajoute les aliments
- [x] Impersonation tracée : `updated_by` = admin réel, pas le profil impersoné
- [x] Connexion / déconnexion dans l'UI (frontend)
- [x] Demande de compte depuis l'UI, approuvée ou refusée par un admin (crée le profil)
- [x] Changement de mot de passe, et réinitialisation par un admin (mot de passe temporaire)
- [x] Rôle **admin** : ajouter un aliment directement au catalogue
- [x] Rôle **admin** : lister, suspendre, réactiver et supprimer les comptes

### Phase 3 - Notation et suggestions

- [x] **Interface de notation en liste de smileys**, avec recherche dans la liste
- [x] Notation rapide carte par carte (glisser, flèches, touches 0 à 5) pour un profil vide
- [x] Historique des changements de note
- [x] Comparaison de deux profils
- [x] Familles : goûts communs et aliments à éviter, sur invitation, avec des rôles (chef, membre)
- [x] Amis, sur demande acceptée
- [x] Listes privées par défaut, visibles par la famille et les amis, ou publiques (page Paramètres).
      Celle de Guillaume est publique au départ : c'est l'objet du site
- [x] Suggestions stockées côté serveur, réservées aux utilisateurs connectés
- [x] Suggestion d'ajout quand un aliment recherché n'existe pas (ancien TODO)
- [x] Recherche tolérante : pluriels et une faute de frappe
- [x] Notation rapide : 40 aliments courants d'abord, les mêmes pour tous
- [x] Aliments courants manquants (poulet, pizza, œuf...) ajoutés à la base réelle, pas à `foods.json`
- [x] Workflow admin : transformer une suggestion acceptée en aliment du catalogue
- [ ] Gestion des alias d'aliments dans la recherche (ancien TODO)

### Après le déploiement, si les proches s'en servent

- [ ] **« Qui vient manger ? »** : cocher des personnes visibles (2 à 20) sans créer de famille et voir ce
      que tous aiment et ce qu'il faut éviter. `GET /api/compare` accepte déjà plusieurs profils
- [ ] **Allergies et régimes** : une ligne libre et facultative par profil. Donnée de santé : jamais
      publique par défaut, et affichée « à confirmer avec la personne »
- [ ] **Message « ton compte est accepté »** à copier après l'approbation, à défaut d'emails

### Phase 4 - Jeu amélioré

- [x] Jouer aux flèches du clavier ou en glissant la carte
- [ ] Enregistrer le nom du joueur et son score en base
- [ ] Classements : meilleur score du jour / du mois / all-time
- [x] Choisir la personne à deviner : famille, amis ou liste publique
- [x] Records (meilleure série par joueur et personne devinée) de la famille et des amis

### Phase 5 - Sécurité et exploitation

- [x] **Faille XSS** : plus aucune donnée injectée via `innerHTML` (helper `h()` de `ui.js`)
- [x] Rate limiting : 5 connexions ratées / 15 min (par IP et par identifiant), 5 demandes de
      compte / jour et par IP, 1 export / jour et par utilisateur, plus des plafonds sur toute l'API
- [x] Historique des demandes traitées (comptes, suggestions et chefs de famille)
- [ ] Rate limiting : soumission de scores (avec la phase 4)
- [x] Verrouillage de compte 15 min après 5 échecs de connexion. Contrepartie : n'importe qui peut
      bloquer ainsi un compte dont il connaît l'identifiant, admin compris
- [x] Protection CSRF sur les endpoints de modification
- [x] Validation des entrées + requêtes paramétrées (anti-injection SQL)
- [x] HTTPS : terminaison TLS par le HAProxy existant sur le Pi, qui transmet la vraie IP cliente
      (`X-Forwarded-For`) au rate limiting
- [x] Mise en service le 2026-12-28 : vraie base sur le Pi, `foods.gambs.eu` pointe vers lui
- [ ] Intégrité des scores : un score est soumis par le client donc falsifiable. Mitiger
      (état de jeu côté serveur ou session signée) ou assumer que c'est un jeu pour s'amuser
- [x] Script de sauvegarde vérifiée, avec rotation et copie hors du Pi (`scripts/backup.sh`)
- [ ] Le planifier sur le Pi et choisir la machine qui reçoit les copies
- [x] Démarrage refusé si la base est absente (`INIT_DB=true` pour en créer une)
- [x] `Cache-Control` : pages revérifiées à chaque visite, réponses de l'API jamais gardées
- [x] Journal des connexions et des actions, consultable par l'admin (90 jours, idée reprise de Gokapi)
- [x] Endpoint `/api/healthz` et export de ses données (ZIP : CSV et JSON)

## Licence

Voir [LICENSE](LICENSE).
