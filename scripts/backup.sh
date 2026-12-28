#!/bin/sh
# Backs up the database of the running container, then copies the backups to another
# machine. Meant for cron; see "Sauvegardes" in README.md.
#
#   BACKUP_DIR     where to keep them (default: data/backups/auto, in the repository)
#   BACKUP_KEEP    how many to keep (default: 30)
#   BACKUP_SERVICE name of the compose service (default: app)
#   BACKUP_REMOTE  rsync destination outside this machine, such as user@nas:backups/aliment
set -eu
umask 077
cd "$(dirname "$0")/.."

dir=${BACKUP_DIR:-data/backups/auto}
keep=${BACKUP_KEEP:-30}
service=${BACKUP_SERVICE:-app}
case $keep in
    '' | *[!0-9]* | 0) echo "BACKUP_KEEP must be a positive number" >&2; exit 1 ;;
esac

mkdir -p "$dir"
file="$dir/aliment-$(date +%Y-%m-%d-%H%M%S).db"
trap 'rm -f "$file.part"' EXIT
docker compose exec -T "$service" /app/server backup > "$file.part"
mv "$file.part" "$file"
echo "saved $file ($(wc -c < "$file") bytes)"

# Names sort by date. Only what this script created is ever removed.
ls "$dir" | grep -E '^aliment-[0-9]{4}-[0-9]{2}-[0-9]{2}-[0-9]{6}\.db$' | sort -r | tail -n "+$((keep + 1))" |
    while read -r old; do rm -f "$dir/$old"; done

if [ -z "${BACKUP_REMOTE:-}" ]; then
    echo "BACKUP_REMOTE is not set: the backups are only on this machine" >&2
    exit 0
fi
# Without --delete: losing the local copies must not remove the remote ones.
rsync -a "$dir/" "$BACKUP_REMOTE/"
