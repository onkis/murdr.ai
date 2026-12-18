#!/usr/bin/env bash
# Creates a consistent online SQLite backup and prunes backups older than
# MURDR_BACKUP_RETENTION_DAYS (default 14).
set -euo pipefail

backup_dir="/var/backups/murdr"
retention_days="${MURDR_BACKUP_RETENTION_DAYS:-${TIGA_BACKUP_RETENTION_DAYS:-14}}"
dest="${backup_dir}/murdr-$(date +%F-%H%M%S).db"

/usr/local/bin/murdr-server admin backup "$dest"
find "$backup_dir" -maxdepth 1 -type f -name 'murdr-*.db' -mtime +"$retention_days" -delete
