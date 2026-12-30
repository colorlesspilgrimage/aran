#!/usr/bin/env bash
# Backup an aran data directory (control DB, per-org DBs, master key, rendered docs).
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: scripts/backup.sh [options] [CONTROL_DIR]

Create a timestamped tar.gz containing a consistent snapshot of an aran data
directory: control.sqlite, orgs/*.sqlite, master.key (mode 0600) and out/.

Arguments:
  CONTROL_DIR        Data directory holding control.sqlite (default: /data)

Options:
  -o, --out DIR      Directory to write archives to (default: ./backups)
  -k, --keep N       Keep only the N newest aran-backup-*.tar.gz archives in DIR
  -h, --help         Show this help

Environment:
  ARAN_BACKUP_DIR    Default output directory when --out is not given
                     (default: ./backups)

Uses `sqlite3 .backup` when the sqlite3 CLI is available; otherwise copies the
database plus its -wal and -shm files. The archive contains the master key, so
store it with the same care as the key itself (archive is created mode 0600).
EOF
}

log() { printf 'backup: %s\n' "$*" >&2; }
die() { printf 'backup: error: %s\n' "$*" >&2; exit 1; }

CONTROL_DIR=""
OUT_DIR="${ARAN_BACKUP_DIR:-./backups}"
KEEP=""

while [ "$#" -gt 0 ]; do
  case "$1" in
    -o|--out)
      [ "$#" -ge 2 ] || die "--out requires a directory"
      OUT_DIR="$2"
      shift 2
      ;;
    --out=*)
      OUT_DIR="${1#*=}"
      shift
      ;;
    -k|--keep)
      [ "$#" -ge 2 ] || die "--keep requires a positive integer"
      KEEP="$2"
      shift 2
      ;;
    --keep=*)
      KEEP="${1#*=}"
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    --)
      shift
      break
      ;;
    -*)
      die "unknown option: $1 (try --help)"
      ;;
    *)
      [ -z "$CONTROL_DIR" ] || die "unexpected argument: $1"
      CONTROL_DIR="$1"
      shift
      ;;
  esac
done

if [ "$#" -gt 0 ]; then
  [ -z "$CONTROL_DIR" ] || die "unexpected argument: $1"
  CONTROL_DIR="$1"
fi

[ -n "$CONTROL_DIR" ] || CONTROL_DIR="/data"
[ -d "$CONTROL_DIR" ] || die "control directory not found: $CONTROL_DIR"
CONTROL_DIR="$(cd "$CONTROL_DIR" && pwd)"
[ -f "$CONTROL_DIR/control.sqlite" ] || die "control.sqlite not found in $CONTROL_DIR"

if [ -n "$KEEP" ]; then
  case "$KEEP" in
    ''|*[!0-9]*) die "--keep must be a positive integer" ;;
  esac
  [ "$KEEP" -ge 1 ] || die "--keep must be at least 1"
fi

command -v tar >/dev/null 2>&1 || die "tar is required"
mkdir -p "$OUT_DIR"
OUT_DIR="$(cd "$OUT_DIR" && pwd)"

STAMP="$(date -u +%Y%m%d-%H%M%S)"
ARCHIVE="$OUT_DIR/aran-backup-$STAMP.tar.gz"
if [ -e "$ARCHIVE" ]; then
  ARCHIVE="$OUT_DIR/aran-backup-$STAMP-$$.tar.gz"
fi

STAGE="$(mktemp -d "${TMPDIR:-/tmp}/aran-backup.XXXXXX")"
cleanup() { rm -rf "$STAGE"; }
trap cleanup EXIT

snapshot_sqlite() {
  local src="$1" dst="$2"
  mkdir -p "$(dirname "$dst")"
  if command -v sqlite3 >/dev/null 2>&1; then
    local dst_q="${dst//\"/\\\"}"
    if printf '.timeout 10000\n.backup "%s"\n' "$dst_q" | sqlite3 "$src" >/dev/null 2>&1 && [ -s "$dst" ]; then
      return 0
    fi
    rm -f "$dst" "${dst}-wal" "${dst}-shm"
    log "warning: sqlite3 .backup failed for $src; falling back to file copy"
  fi
  cp -p "$src" "$dst"
  if [ -f "${src}-wal" ]; then cp -p "${src}-wal" "${dst}-wal"; fi
  if [ -f "${src}-shm" ]; then cp -p "${src}-shm" "${dst}-shm"; fi
}

log "snapshotting $CONTROL_DIR"
snapshot_sqlite "$CONTROL_DIR/control.sqlite" "$STAGE/control.sqlite"

if [ -d "$CONTROL_DIR/orgs" ]; then
  shopt -s nullglob
  org_dbs=("$CONTROL_DIR"/orgs/*.sqlite)
  shopt -u nullglob
  for db in "${org_dbs[@]}"; do
    snapshot_sqlite "$db" "$STAGE/orgs/$(basename "$db")"
  done
  log "included ${#org_dbs[@]} org database(s)"
fi

if [ -f "$CONTROL_DIR/master.key" ]; then
  cp -p "$CONTROL_DIR/master.key" "$STAGE/master.key"
  chmod 600 "$STAGE/master.key"
else
  log "warning: no master.key in $CONTROL_DIR (ARAN_MASTER_KEY or master-key-file may be used instead)"
fi

if [ -d "$CONTROL_DIR/out" ]; then
  mkdir -p "$STAGE/out"
  cp -a "$CONTROL_DIR/out/." "$STAGE/out/"
fi

umask 077
tar -czf "$ARCHIVE" -C "$STAGE" .
chmod 600 "$ARCHIVE"
log "wrote $ARCHIVE"

if [ -n "$KEEP" ]; then
  shopt -s nullglob
  archives=("$OUT_DIR"/aran-backup-*.tar.gz)
  shopt -u nullglob
  if [ "${#archives[@]}" -gt "$KEEP" ]; then
    while IFS= read -r old; do
      [ -n "$old" ] || continue
      rm -f -- "$old"
      log "pruned $old"
    done < <(ls -1t -- "${archives[@]}" 2>/dev/null | tail -n +"$((KEEP + 1))")
  fi
fi

printf '%s\n' "$ARCHIVE"
