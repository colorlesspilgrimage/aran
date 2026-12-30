#!/usr/bin/env bash
# Export one org's SQLite database and its rendered documents for handover.
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: scripts/export-org.sh [options] ORG_ID [CONTROL_DIR]

Export one org as a portable archive containing:
  org.sqlite            consistent snapshot of orgs/<ORG_ID>.sqlite
  documents/<case_id>/  rendered docs and bundles under out/ for that org's cases
  MANIFEST.txt          org id, timestamp, source path and file list

Arguments:
  ORG_ID            Organization id (e.g. org_...)
  CONTROL_DIR       aran data directory (default: /data)

Options:
  -o, --out FILE    Output archive path
                    (default: ./aran-org-<ORG_ID>-<UTC timestamp>.zip|.tar.gz)
  -f, --format FMT  zip or tar.gz (default: zip when `zip` is installed,
                    otherwise tar.gz)
  -h, --help        Show this help

Requires the sqlite3 CLI to take a consistent snapshot and to find the org's
case ids (so another org's rendered documents are never included).
EOF
}

log() { printf 'export-org: %s\n' "$*" >&2; }
die() { printf 'export-org: error: %s\n' "$*" >&2; exit 1; }

ORG_ID=""
CONTROL_DIR=""
OUT=""
FORMAT=""

while [ "$#" -gt 0 ]; do
  case "$1" in
    -o|--out)
      [ "$#" -ge 2 ] || die "--out requires a file path"
      OUT="$2"
      shift 2
      ;;
    --out=*)
      OUT="${1#*=}"
      shift
      ;;
    -f|--format)
      [ "$#" -ge 2 ] || die "--format requires zip or tar.gz"
      FORMAT="$2"
      shift 2
      ;;
    --format=*)
      FORMAT="${1#*=}"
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
      if [ -z "$ORG_ID" ]; then
        ORG_ID="$1"
      elif [ -z "$CONTROL_DIR" ]; then
        CONTROL_DIR="$1"
      else
        die "unexpected argument: $1"
      fi
      shift
      ;;
  esac
done

while [ "$#" -gt 0 ]; do
  if [ -z "$ORG_ID" ]; then
    ORG_ID="$1"
  elif [ -z "$CONTROL_DIR" ]; then
    CONTROL_DIR="$1"
  else
    die "unexpected argument: $1"
  fi
  shift
done

[ -n "$ORG_ID" ] || { usage >&2; die "ORG_ID is required"; }
[ -n "$CONTROL_DIR" ] || CONTROL_DIR="/data"
case "$ORG_ID" in
  */*|*..*) die "invalid org id: $ORG_ID" ;;
esac
case "$FORMAT" in
  ""|zip|tar.gz) ;;
  *) die "--format must be zip or tar.gz" ;;
esac

[ -d "$CONTROL_DIR" ] || die "control directory not found: $CONTROL_DIR"
CONTROL_DIR="$(cd "$CONTROL_DIR" && pwd)"
SRC="$CONTROL_DIR/orgs/$ORG_ID.sqlite"
[ -f "$SRC" ] || die "org database not found: $SRC"
command -v sqlite3 >/dev/null 2>&1 || die "sqlite3 CLI is required (consistent snapshot + case id lookup)"

STAMP="$(date -u +%Y%m%d-%H%M%S)"
if [ -z "$FORMAT" ]; then
  if command -v zip >/dev/null 2>&1; then
    FORMAT="zip"
  else
    FORMAT="tar.gz"
  fi
fi
if [ "$FORMAT" = "zip" ] && ! command -v zip >/dev/null 2>&1; then
  die "zip is not installed (use --format tar.gz)"
fi
if [ -z "$OUT" ]; then
  OUT="./aran-org-$ORG_ID-$STAMP.$FORMAT"
fi
case "$OUT" in
  *."$FORMAT") ;;
  *) OUT="$OUT.$FORMAT" ;;
esac
OUT_DIR="$(dirname "$OUT")"
mkdir -p "$OUT_DIR"
OUT_ABS="$(cd "$OUT_DIR" && pwd)/$(basename "$OUT")"

STAGE="$(mktemp -d "${TMPDIR:-/tmp}/aran-export.XXXXXX")"
cleanup() { rm -rf "$STAGE"; }
trap cleanup EXIT

log "snapshotting org $ORG_ID"
if ! printf '.timeout 10000\n.backup "%s"\n' "$STAGE/org.sqlite" | sqlite3 "$SRC" >/dev/null 2>&1 || [ ! -s "$STAGE/org.sqlite" ]; then
  die "sqlite3 .backup failed for $SRC"
fi

case_ids="$(sqlite3 "$STAGE/org.sqlite" "SELECT id FROM case_file ORDER BY opened_at;")"
mkdir -p "$STAGE/documents"
doc_count=0
if [ -n "$case_ids" ]; then
  while IFS= read -r case_id; do
    [ -n "$case_id" ] || continue
    if [ -d "$CONTROL_DIR/out/$case_id" ]; then
      mkdir -p "$STAGE/documents/$case_id"
      cp -a "$CONTROL_DIR/out/$case_id/." "$STAGE/documents/$case_id/"
      doc_count=$((doc_count + 1))
    fi
  done <<< "$case_ids"
fi

{
  echo "org_id: $ORG_ID"
  echo "exported_at_utc: $(date -u +%Y-%m-%dT%H:%M:%SZ)"
  echo "source: $CONTROL_DIR"
  echo "cases: $(printf '%s\n' "$case_ids" | sed '/^$/d' | wc -l | tr -d ' ')"
  echo "document_dirs: $doc_count"
  echo "files:"
  (cd "$STAGE" && find . -type f ! -name MANIFEST.txt | LC_ALL=C sort | sed 's|^\./||')
} > "$STAGE/MANIFEST.txt"

umask 077
if [ "$FORMAT" = "zip" ]; then
  (cd "$STAGE" && zip -qr "$OUT_ABS" .)
else
  tar -czf "$OUT_ABS" -C "$STAGE" .
fi
chmod 600 "$OUT_ABS"
log "wrote $OUT_ABS ($doc_count case document dir(s))"
printf '%s\n' "$OUT_ABS"
