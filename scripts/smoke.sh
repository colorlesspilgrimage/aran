#!/usr/bin/env bash
# End-to-end smoke test for a fresh aran control directory.
# Builds the binaries, boots serve on a free local port, logs in via the dev
# OTP flow, imports a CSV, ticks the engine, records a payment, checks health
# and metrics, and verifies the audit chain with aranctl.
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: scripts/smoke.sh [options]

Build aran + aranctl from this checkout and run an end-to-end smoke test
against an isolated temporary control directory.

Options:
  -h, --help      Show this help

Environment:
  SMOKE_KEEP=1    Keep the temporary data/log directory and print its path

Requires: go, curl, jq, tar. Exits non-zero on any failed step.
EOF
}

die() { printf 'smoke: FAIL: %s\n' "$*" >&2; exit 1; }
step() { printf '\n==> %s\n' "$*"; }
need() { command -v "$1" >/dev/null 2>&1 || die "missing required command: $1"; }

case "${1:-}" in
  -h|--help) usage; exit 0 ;;
  "") ;;
  *) usage >&2; die "unknown argument: $1" ;;
esac

need go
need curl
need jq
need tar

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
cd "$ROOT"

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/aran-smoke.XXXXXX")"
CONTROL_DIR="$TMP_DIR/data"
BIN_DIR="$TMP_DIR/bin"
LOG="$TMP_DIR/serve.log"
JAR="$TMP_DIR/cookies.txt"
mkdir -p "$CONTROL_DIR" "$BIN_DIR"

SRV_PID=""
cleanup() {
  rc=$?
  if [ -n "$SRV_PID" ] && kill -0 "$SRV_PID" 2>/dev/null; then
    kill "$SRV_PID" 2>/dev/null || true
    wait "$SRV_PID" 2>/dev/null || true
  fi
  if [ "$rc" -ne 0 ] && [ -f "$LOG" ]; then
    printf '\n--- last 50 lines of %s ---\n' "$LOG" >&2
    tail -n 50 "$LOG" >&2 || true
  fi
  if [ "${SMOKE_KEEP:-0}" = "1" ]; then
    printf 'smoke: kept temp dir %s\n' "$TMP_DIR" >&2
  else
    rm -rf "$TMP_DIR"
  fi
  exit "$rc"
}
trap cleanup EXIT

# --- build -----------------------------------------------------------------
step "Building aran and aranctl"
go build -o "$BIN_DIR/aran" ./cmd/aran
go build -o "$BIN_DIR/aranctl" ./cmd/aranctl
ARAN="$BIN_DIR/aran"
ARANCTL="$BIN_DIR/aranctl"

# --- bootstrap data --------------------------------------------------------
step "Creating user, org, and migrating databases"
EMAIL="smoke@example.test"
"$ARAN" admin create-user -control "$CONTROL_DIR/control.sqlite" -email "$EMAIL" -name "Smoke Test" >/dev/null
org_line="$("$ARAN" admin create-org -control "$CONTROL_DIR/control.sqlite" -name "Smoke Test Co" -owner-email "$EMAIL")"
ORG_ID="$(printf '%s' "$org_line" | cut -f1)"
[ -n "$ORG_ID" ] || die "could not determine org id from: $org_line"
"$ARAN" migrate -control "$CONTROL_DIR/control.sqlite" >/dev/null
printf '    org: %s\n' "$ORG_ID"

# --- pick a free port ------------------------------------------------------
PORT=""
for _ in $(seq 1 50); do
  cand=$(( 20000 + RANDOM % 20000 ))
  if ! (exec 3<>"/dev/tcp/127.0.0.1/$cand") 2>/dev/null; then
    PORT="$cand"
    break
  fi
done
[ -n "$PORT" ] || die "could not find a free local port"
BASE="http://127.0.0.1:$PORT"

# --- start server ----------------------------------------------------------
step "Starting serve on $BASE (-dev)"
"$ARAN" serve -addr "127.0.0.1:$PORT" -control "$CONTROL_DIR/control.sqlite" -dev >"$LOG" 2>&1 &
SRV_PID=$!

ready=0
for _ in $(seq 1 120); do
  if ! kill -0 "$SRV_PID" 2>/dev/null; then
    die "aran serve exited before becoming ready"
  fi
  code="$(curl -s -o /dev/null -w '%{http_code}' "$BASE/api/me" || true)"
  if [ "$code" = "401" ]; then
    ready=1
    break
  fi
  sleep 0.5
done
[ "$ready" = "1" ] || die "aran serve did not become ready"

# --- health check ----------------------------------------------------------
step "Checking GET /api/health"
hcode="$(curl -sS -o "$TMP_DIR/health.json" -w '%{http_code}' "$BASE/api/health")"
if [ "$hcode" = "200" ]; then
  jq -e . "$TMP_DIR/health.json" >/dev/null 2>&1 || die "health response is not valid JSON"
  printf '    health: 200 %s\n' "$(tr -d '\n' < "$TMP_DIR/health.json")"
elif [ "$hcode" = "404" ]; then
  printf '    health: 404 (route not present in this build; skipped)\n'
else
  die "GET /api/health returned HTTP $hcode"
fi

# --- OTP login -------------------------------------------------------------
step "Logging in via dev OTP flow"
code="$(curl -sS -o "$TMP_DIR/req.json" -w '%{http_code}' \
  -X POST -H 'Content-Type: application/json' \
  -d "{\"email\":\"$EMAIL\"}" "$BASE/api/auth/request-code")"
[ "$code" = "204" ] || die "request-code returned HTTP $code: $(cat "$TMP_DIR/req.json")"

OTP=""
for _ in $(seq 1 40); do
  OTP="$(sed -n "s|^aran dev: login code for ${EMAIL}: \([0-9][0-9]*\)$|\1|p" "$LOG" | tail -n 1)"
  [ -z "$OTP" ] && OTP="$(grep -oE '"code":"[0-9]{6}"' "$LOG" | tail -n 1 | grep -oE "[0-9]{6}")"
  [ -n "$OTP" ] && break
  sleep 0.25
done
[ -n "$OTP" ] || die "login code not found in dev log"

code="$(curl -sS -o "$TMP_DIR/verify.json" -w '%{http_code}' -c "$JAR" \
  -X POST -H 'Content-Type: application/json' \
  -d "{\"email\":\"$EMAIL\",\"code\":\"$OTP\"}" "$BASE/api/auth/verify")"
[ "$code" = "200" ] || die "verify returned HTTP $code: $(cat "$TMP_DIR/verify.json")"
grep -q 'aran_session' "$JAR" || die "session cookie was not set"

code="$(curl -sS -o "$TMP_DIR/me.json" -w '%{http_code}' -b "$JAR" "$BASE/api/me")"
[ "$code" = "200" ] || die "GET /api/me returned HTTP $code"
[ "$(jq -r '.user.email' "$TMP_DIR/me.json")" = "$EMAIL" ] || die "GET /api/me returned wrong user"

# --- CSV import ------------------------------------------------------------
step "Importing a CSV invoice"
cat > "$TMP_DIR/invoices.csv" <<'CSV'
number,debtor_name,debtor_kind,debtor_email,amount,due_date,issue_date,description,external_ref
SMOKE-1001,Acme Smoke LLC,business,ap@acme-smoke.test,1250.50,2024-01-15,2024-01-01,Smoke test invoice,smoke-1001
CSV
code="$(curl -sS -o "$TMP_DIR/import.json" -w '%{http_code}' -b "$JAR" \
  -H 'Content-Type: text/csv' --data-binary @"$TMP_DIR/invoices.csv" \
  "$BASE/api/orgs/$ORG_ID/import/invoices")"
[ "$code" = "200" ] || die "import returned HTTP $code: $(cat "$TMP_DIR/import.json")"
created="$(jq -r '.report.created' "$TMP_DIR/import.json")"
[ "$created" -ge 1 ] || die "import created $created invoices: $(cat "$TMP_DIR/import.json")"
printf '    imported %s invoice(s)\n' "$created"

code="$(curl -sS -o "$TMP_DIR/cases.json" -w '%{http_code}' -b "$JAR" \
  "$BASE/api/orgs/$ORG_ID/cases")"
[ "$code" = "200" ] || die "list cases returned HTTP $code"
CASE_ID="$(jq -r '.cases[0].id // empty' "$TMP_DIR/cases.json")"
[ -n "$CASE_ID" ] || die "no case created by import"

code="$(curl -sS -o "$TMP_DIR/case.json" -w '%{http_code}' -b "$JAR" \
  "$BASE/api/orgs/$ORG_ID/cases/$CASE_ID")"
[ "$code" = "200" ] || die "get case returned HTTP $code"
AMOUNT="$(jq -r '.invoice.amount_cents' "$TMP_DIR/case.json")"
DUE="$(jq -r '.invoice.due_date' "$TMP_DIR/case.json")"
[ "$AMOUNT" -gt 0 ] || die "unexpected invoice amount: $AMOUNT"

# --- tick ------------------------------------------------------------------
step "Running engine tick"
code="$(curl -sS -o "$TMP_DIR/tick.json" -w '%{http_code}' -b "$JAR" \
  -X POST -H 'Content-Type: application/json' -d '{}' \
  "$BASE/api/orgs/$ORG_ID/engine/tick")"
[ "$code" = "200" ] || die "engine tick returned HTTP $code: $(cat "$TMP_DIR/tick.json")"
jq -e '.report' "$TMP_DIR/tick.json" >/dev/null 2>&1 || die "tick response missing report"
printf '    tick: %s\n' "$(jq -c '.report' "$TMP_DIR/tick.json")"

# --- payment ---------------------------------------------------------------
step "Recording a full payment"
code="$(curl -sS -o "$TMP_DIR/payment.json" -w '%{http_code}' -b "$JAR" \
  -X POST -H 'Content-Type: application/json' \
  -d "{\"amount_cents\":$AMOUNT,\"paid_at\":\"$DUE\",\"method\":\"smoke\",\"reference\":\"SMOKE-PAY-1\"}" \
  "$BASE/api/orgs/$ORG_ID/cases/$CASE_ID/payments")"
[ "$code" = "201" ] || die "record payment returned HTTP $code: $(cat "$TMP_DIR/payment.json")"
jq -e '.payment.id' "$TMP_DIR/payment.json" >/dev/null 2>&1 || die "payment response missing payment"
PAID_STATE="$(jq -r '.case.state' "$TMP_DIR/payment.json")"
case "$PAID_STATE" in
  paid_*) printf '    case state: %s\n' "$PAID_STATE" ;;
  *) die "expected a paid_* case state, got: $PAID_STATE" ;;
esac

# --- metrics ---------------------------------------------------------------
step "Checking metrics"
code="$(curl -sS -o "$TMP_DIR/metrics.json" -w '%{http_code}' -b "$JAR" \
  "$BASE/api/orgs/$ORG_ID/metrics")"
[ "$code" = "200" ] || die "metrics returned HTTP $code: $(cat "$TMP_DIR/metrics.json")"
total="$(jq -r '.metrics.invoices_total' "$TMP_DIR/metrics.json")"
[ "$total" -ge 1 ] || die "metrics invoices_total = $total"
jq -e '.aging | type == "array"' "$TMP_DIR/metrics.json" >/dev/null 2>&1 || die "metrics response missing aging array"
printf '    metrics: invoices_total=%s recovered_cents=%s\n' \
  "$total" "$(jq -r '.metrics.recovered_cents' "$TMP_DIR/metrics.json")"

# --- audit verify ----------------------------------------------------------
step "Verifying audit chain with aranctl"
audit_out="$("$ARANCTL" audit verify -control "$CONTROL_DIR/control.sqlite" -org "$ORG_ID")"
[ "$audit_out" = "OK" ] || die "audit verify failed: $audit_out"
printf '    audit verify: %s\n' "$audit_out"

# --- stop server -----------------------------------------------------------
kill "$SRV_PID" 2>/dev/null || true
wait "$SRV_PID" 2>/dev/null || true
SRV_PID=""

printf '\nsmoke: PASS\n'
