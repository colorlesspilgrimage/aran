# Backup, Restore & Org Export Runbook

Three scripts live in `scripts/`:

| Script | Purpose |
|---|---|
| `scripts/backup.sh` | Full deployment backup: `control.sqlite`, `orgs/*.sqlite`, `master.key`, `out/` → timestamped `tar.gz` |
| `scripts/restore.sh` | Restore a backup archive into a data directory (refuses non-empty targets unless `--force`) |
| `scripts/export-org.sh` | Per-org handover archive: one org's SQLite file + its rendered docs + manifest → `zip` or `tar.gz` |

All three require bash and `tar`. `sqlite3` is required for `export-org.sh`
and strongly recommended for `backup.sh`; without it, `backup.sh` falls back
to copying each database with its `-wal`/`-shm` files (only consistent if the
service is stopped). `zip` is optional (used by `export-org.sh` when present,
otherwise it writes `tar.gz`).

Data layout and security context are in [`HOSTING.md`](HOSTING.md).

---

## 1. What gets backed up

`scripts/backup.sh [CONTROL_DIR]` snapshots:

```
control.sqlite          via sqlite3 .backup (or raw copy + -wal/-shm fallback)
orgs/*.sqlite           same, for every org database
master.key              copied from the control dir, chmod 0600
out/                    rendered legal docs and evidence bundles (recursive)
```

- Default `CONTROL_DIR` is `/data` (container path). For compose/bare-metal
  layouts pass `./data` or `/var/lib/aran`.
- Default output directory is `./backups` (override with `--out` /
  `ARAN_BACKUP_DIR`).
- Archive name: `aran-backup-<UTC yyyymmdd-HHMMSS>.tar.gz`, created with mode
  `0600`.
- The archive **contains `master.key`** when the key lives in the data
  directory. Anyone holding the archive can decrypt sealed org credentials.
  Store backups encrypted/offsite with access controls equal to the key.
- `--keep N` deletes older `aran-backup-*.tar.gz` files in the output
  directory, keeping the `N` newest. It only prunes files matching that
  pattern in the chosen output directory.

Exit status is non-zero if `control.sqlite` is missing, the output directory
or archive cannot be written, or arguments are invalid. The archive path is
printed on stdout (progress/warnings go to stderr), so it can be captured:

```bash
ARCHIVE="$(./scripts/backup.sh ./data --out ./backups --keep 14)"
```

### Consistency

- With `sqlite3` present, each database is copied through SQLite's online
  `.backup` API, which produces a consistent snapshot even while the service
  is running (WAL included).
- If `sqlite3` is missing or `.backup` fails, the script copies the database
  plus `-wal` and `-shm` after a warning. For a guaranteed-consistent
  filesystem copy without `sqlite3`, stop aran (or run `PRAGMA wal_checkpoint`)
  before backing up.
- `out/` is copied with `cp -a`; rendered documents are written atomically by
  docgen and are safe to copy while running.

---

## 2. Backing up

### Manual

```bash
# Full backup of ./data into ./backups, prune to the 14 newest
./scripts/backup.sh ./data --out ./backups --keep 14

# Default paths: /data -> ./backups
sudo ./scripts/backup.sh

# Or via make (CONTROL_DIR defaults to ./data)
make backup CONTROL_DIR=./data
```

### Cron example

```cron
# Nightly at 02:15, keep 30 days of archives
15 2 * * * cd /opt/aran && ./scripts/backup.sh ./data --out /var/backups/aran --keep 30 >> /var/log/aran-backup.log 2>&1
```

### Verify a backup

```bash
tar -tzf backups/aran-backup-*.tar.gz | head
# Expect ./control.sqlite, ./orgs/<org>.sqlite, ./master.key, ./out/...
stat -c '%a %n' backups/aran-backup-*.tar.gz     # 600
```

For a deeper check, restore into a scratch directory (below) and run SQLite
integrity checks:

```bash
sqlite3 scratch/control.sqlite 'PRAGMA integrity_check;'
for db in scratch/orgs/*.sqlite; do sqlite3 "$db" 'PRAGMA integrity_check;'; done
```

---

## 3. Restoring

Stop aran before restoring; SQLite files must not be replaced under a live
process.

```bash
docker compose stop aran          # or: systemctl stop aran

# Restore into an empty directory:
./scripts/restore.sh backups/aran-backup-20261230-224153.tar.gz /var/lib/aran

# Restore over an existing non-empty data directory (replaces its contents):
./scripts/restore.sh --force backups/aran-backup-20261230-224153.tar.gz /var/lib/aran

# Compose layout: restore into ./data, then fix ownership for the container uid
./scripts/restore.sh --force backups/aran-backup-20261230-224153.tar.gz ./data
sudo chown -R 10001:10001 ./data
```

Behaviour:

- Validates that the archive is a readable `tar.gz` before touching the
  target.
- Refuses a non-empty target directory unless `--force` / `-f` is passed.
  With `--force`, existing entries in the target are removed first, then the
  archive is extracted.
- Refuses to restore into `/`.
- Extracts with a restrictive umask and re-applies `chmod 600` to
  `master.key`.
- Prints the restored target path on stdout; progress goes to stderr.

After restoring:

```bash
docker compose start aran
# or: systemctl start aran
```

Verify:

```bash
# API reachable (401 unauthenticated, 200 if health route is present)
curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8080/api/me

# Audit chains intact per org
./aranctl audit verify -control ./data/control.sqlite -org <org_id>
# or inside the container:
docker compose run --rm aran aranctl audit verify -control /data/control.sqlite -org <org_id>
# -> OK
```

If the backup came from a different master-key setup (for example the key was
supplied via `ARAN_MASTER_KEY` and is not in the archive), provide the same
key when starting aran or sealed provider/mail/Treg secrets will fail to open.

### Disaster recovery outline

1. Stop aran.
2. Provision the host/container and restore the newest verified archive into
   the data directory (`scripts/restore.sh`).
3. Fix ownership (`chown -R 10001:10001` for containers) and permissions
   (`chmod 600 master.key`, data dir `0750`/`0700`).
4. Start aran (`docker compose up -d`, or systemd) and confirm logs show the
   listening address and worker ticks.
5. Run `aranctl audit verify` for each org and spot-check `/api/me` / UI.
6. Re-issue API tokens or Stripe webhooks only if their external secrets were
   rotated.

---

## 4. Per-org export for handover

`scripts/export-org.sh ORG_ID [CONTROL_DIR]` packages one org without other
tenants' data:

```
org.sqlite                 consistent snapshot of orgs/<ORG_ID>.sqlite
documents/<case_id>/       rendered legal docs/bundles under out/ for that
                           org's cases only (case ids read from org.sqlite)
MANIFEST.txt               org id, export timestamp, source, counts, file list
```

Usage:

```bash
# Default: zip if `zip` exists, otherwise tar.gz; output in current directory
./scripts/export-org.sh org_nxoqv6ghum6jrrlf44vimdjv5q ./data

# Explicit path and format
./scripts/export-org.sh org_nxoqv6ghum6jrrlf44vimdjv5q ./data \
  --format zip --out ./handover/acme-org.zip

./scripts/export-org.sh org_nxoqv6ghum6jrrlf44vimdjv5q ./data \
  --format tar.gz --out ./handover/acme-org.tar.gz
```

- Requires `sqlite3` (snapshot + case-id lookup) and `zip` for `--format zip`.
- The archive is created mode `0600` (it contains debtor/case data).
- Output path is printed on stdout; progress goes to stderr.
- The export does **not** include `master.key` or the control DB. A restored
  org needs a control DB entry (`org` + `membership`) or a full backup to be
  served by aran; for data handover/audit the `org.sqlite` file is complete
  and readable with `sqlite3`. Provider/mail/Treg credentials live in the
  control DB (sealed with the deployment master key), not in the org DB.

Inspect an export:

```bash
unzip -l handover/acme-org.zip
unzip -p handover/acme-org.zip MANIFEST.txt
unzip -p handover/acme-org.zip org.sqlite > /tmp/acme.sqlite
sqlite3 /tmp/acme.sqlite 'SELECT count(*) FROM invoice; SELECT count(*) FROM case_file;'
```

---

## 5. Tested commands (2026-12-30)

These commands were run against a fresh control directory created by
`scripts/smoke.sh` (one org, one case, one rendered doc under `out/`):

```bash
# Smoke test (builds binaries and bootstraps temp data) — PASS
SMOKE_KEEP=1 ./scripts/smoke.sh
# ...
# ==> Verifying audit chain with aranctl
#     audit verify: OK
# smoke: PASS

SRC=<temp>/data
ORG=<org id>
CASE=<case id>
mkdir -p "$SRC/out/$CASE" && echo "sample rendered doc" > "$SRC/out/$CASE/demand_letter.md"

# Backup
A1=$(./scripts/backup.sh "$SRC" --out <backup dir>)
# archive lists: ./control.sqlite, ./orgs/<org>.sqlite, ./master.key (mode 600),
#                ./out/<case>/demand_letter.md

# Restore into empty target
./scripts/restore.sh "$A1" <restore dir>
stat -c '%a %n' <restore dir>/master.key           # 600
sqlite3 <restore dir>/control.sqlite 'SELECT count(*) FROM org;'   # 1
sqlite3 "<restore dir>/orgs/$ORG.sqlite" 'SELECT count(*) FROM invoice;'  # 1

# Non-empty target without --force is refused (non-zero exit)
./scripts/restore.sh "$A1" <restore dir>
# restore: error: target directory is not empty: ... (use --force ...)

# Forced restore replaces contents
./scripts/restore.sh "$A1" <restore dir> --force

# Fallback copy works when sqlite3 fails/missing
PATH="<fake-bin-with-failing-sqlite3>:$PATH" ./scripts/backup.sh "$SRC" --out <backup dir>
# warning: sqlite3 .backup failed ...; falling back to file copy
# archive still contains control.sqlite and orgs/<org>.sqlite

# --keep pruning
./scripts/backup.sh "$SRC" --out <backup dir> --keep 2
# older aran-backup-*.tar.gz pruned; 2 remain

# Org export (zip and tar.gz)
./scripts/export-org.sh "$ORG" "$SRC" -o <dir>/org-export.zip
unzip -l <dir>/org-export.zip
# org.sqlite, documents/<case>/demand_letter.md, MANIFEST.txt
./scripts/export-org.sh "$ORG" "$SRC" --format tar.gz -o <dir>/org-export.tar.gz
```

`bash -n` was run on all four scripts (`backup.sh`, `restore.sh`,
`export-org.sh`, `smoke.sh`) with no syntax errors.
