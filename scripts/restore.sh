#!/usr/bin/env bash
# Restore an aran backup archive created by scripts/backup.sh.
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: scripts/restore.sh [--force] ARCHIVE TARGET_DIR

Extract an aran backup archive (control.sqlite, orgs/*.sqlite, master.key,
out/) into TARGET_DIR.

Arguments:
  ARCHIVE       Path to an aran-backup-*.tar.gz archive
  TARGET_DIR    Destination data directory (created if missing)

Options:
  -f, --force   Replace the contents of TARGET_DIR if it is not empty
  -h, --help    Show this help

Refuses to overwrite a non-empty TARGET_DIR without --force. master.key is
re-chmodded to 0600 after extraction. Stop aran before restoring.
EOF
}

log() { printf 'restore: %s\n' "$*" >&2; }
die() { printf 'restore: error: %s\n' "$*" >&2; exit 1; }

FORCE=0
ARCHIVE=""
TARGET=""

while [ "$#" -gt 0 ]; do
  case "$1" in
    -f|--force)
      FORCE=1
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
      if [ -z "$ARCHIVE" ]; then
        ARCHIVE="$1"
      elif [ -z "$TARGET" ]; then
        TARGET="$1"
      else
        die "unexpected argument: $1"
      fi
      shift
      ;;
  esac
done

while [ "$#" -gt 0 ]; do
  if [ -z "$ARCHIVE" ]; then
    ARCHIVE="$1"
  elif [ -z "$TARGET" ]; then
    TARGET="$1"
  else
    die "unexpected argument: $1"
  fi
  shift
done

[ -n "$ARCHIVE" ] || { usage >&2; die "ARCHIVE is required"; }
[ -n "$TARGET" ] || { usage >&2; die "TARGET_DIR is required"; }
[ -f "$ARCHIVE" ] || die "archive not found: $ARCHIVE"
command -v tar >/dev/null 2>&1 || die "tar is required"

tar -tzf "$ARCHIVE" >/dev/null 2>&1 || die "not a readable tar.gz archive: $ARCHIVE"

mkdir -p "$TARGET"
TARGET_ABS="$(cd "$TARGET" && pwd)"
[ "$TARGET_ABS" != "/" ] || die "refusing to restore into /"

if [ -n "$(ls -A "$TARGET_ABS" 2>/dev/null)" ]; then
  if [ "$FORCE" -ne 1 ]; then
    die "target directory is not empty: $TARGET_ABS (use --force to replace its contents)"
  fi
  log "clearing existing contents of $TARGET_ABS"
  find "$TARGET_ABS" -mindepth 1 -maxdepth 1 -exec rm -rf -- {} +
fi

umask 077
tar -xzf "$ARCHIVE" -C "$TARGET_ABS"
if [ -f "$TARGET_ABS/master.key" ]; then
  chmod 600 "$TARGET_ABS/master.key"
fi

log "restored $ARCHIVE into $TARGET_ABS"
printf '%s\n' "$TARGET_ABS"
