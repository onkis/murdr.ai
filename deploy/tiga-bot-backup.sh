#!/usr/bin/env bash
# Creates a consistent online SQLite backup and prunes backups older than
# TIGA_BACKUP_RETENTION_DAYS (default 14).
set -euo pipefail

backup_dir="/var/backups/tiga-bot"
retention_days="${TIGA_BACKUP_RETENTION_DAYS:-14}"
dest="${backup_dir}/tiga-$(date +%F-%H%M%S).db"

/usr/local/bin/tiga-bot-server admin backup "$dest"
find "$backup_dir" -maxdepth 1 -type f -name 'tiga-*.db' -mtime +"$retention_days" -delete
