#!/usr/bin/env bash
set -euo pipefail
umask 077

BACKUP_FILE="${1:-}"
IDENTITY_FILE="${TESTAGRAM_BACKUP_AGE_IDENTITY_FILE:-}"
RESTORE_IMAGE="${TESTAGRAM_RESTORE_POSTGRES_IMAGE:-}"
for bin in docker age sha256sum tar; do
  command -v "$bin" >/dev/null 2>&1 || { echo "$bin is required" >&2; exit 1; }
done
test -n "$BACKUP_FILE" && test -f "$BACKUP_FILE" || { echo "Usage: TESTAGRAM_BACKUP_AGE_IDENTITY_FILE=/secure/age.key TESTAGRAM_RESTORE_POSTGRES_IMAGE='registry/image@sha256:...' $0 /path/to/backup.tar.gz.age" >&2; exit 2; }
test -n "$IDENTITY_FILE" && test -f "$IDENTITY_FILE" || { echo "TESTAGRAM_BACKUP_AGE_IDENTITY_FILE must point to the private age identity file" >&2; exit 1; }
test -n "$RESTORE_IMAGE" && [[ "$RESTORE_IMAGE" == *@sha256:* ]] || { echo "TESTAGRAM_RESTORE_POSTGRES_IMAGE must be an approved immutable image@sha256:digest" >&2; exit 1; }
BACKUP_FILE="$(realpath "$BACKUP_FILE")"
BACKUP_DIR="$(dirname "$BACKUP_FILE")"
CHECKSUM_FILE="$BACKUP_FILE.sha256"
test -f "$CHECKSUM_FILE" || { echo "Checksum sidecar missing: $CHECKSUM_FILE" >&2; exit 1; }
(cd "$BACKUP_DIR" && sha256sum -c "$(basename "$CHECKSUM_FILE")")

STAGE="$(mktemp -d)"
CONTAINER="testagram-restore-drill-$(date -u +%s)-$$"
PASS="$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')"
cleanup() { docker rm -f "$CONTAINER" >/dev/null 2>&1 || true; rm -rf "$STAGE"; }
trap cleanup EXIT INT TERM

age -d -i "$IDENTITY_FILE" -o "$STAGE/backup.tar.gz" "$BACKUP_FILE"
tar -tzf "$STAGE/backup.tar.gz" >/dev/null
tar -xzf "$STAGE/backup.tar.gz" -C "$STAGE"
test -s "$STAGE/data-centre.dump"
test -s "$STAGE/components.sha256" || { echo "Per-database checksum manifest missing" >&2; exit 1; }
(cd "$STAGE" && sha256sum -c components.sha256)
grep -qx 'backup_scope=data_centre_and_service_metadata' "$STAGE/metadata.txt" || { echo "Backup scope does not identify the Data Centre service databases" >&2; exit 1; }
grep -qx 'neon_database_required=false' "$STAGE/metadata.txt" || { echo "Legacy Neon database dependency is still present" >&2; exit 1; }
grep -qx 'media_bytes_included=false' "$STAGE/metadata.txt" || { echo "Unexpected media backup scope metadata" >&2; exit 1; }
grep -qx 'external_identity_documents_included=false' "$STAGE/metadata.txt" || { echo "Unexpected external identity-document backup scope metadata" >&2; exit 1; }
grep -Eq '^media_database_included=(true|false)$' "$STAGE/metadata.txt" || { echo "Media database inclusion state is missing" >&2; exit 1; }
grep -Eq '^federation_database_included=(true|false)
# Restore into a network-isolated disposable database. No public port is bound.
docker run -d --name "$CONTAINER" --network none -e "POSTGRES_PASSWORD=$PASS" "$RESTORE_IMAGE" >/dev/null
ready=0
for _ in $(seq 1 60); do
  if docker exec "$CONTAINER" pg_isready -U postgres -d postgres >/dev/null 2>&1; then ready=1; break; fi
  sleep 2
done
test "$ready" -eq 1 || { echo "Isolated restore database did not become ready" >&2; exit 1; }

restore_one() {
  local dump="$1" database="$2" count
  test -s "$STAGE/$dump.dump" || { echo "Required $dump database dump is missing" >&2; exit 1; }
  docker exec "$CONTAINER" createdb -U postgres "$database"
  docker cp "$STAGE/$dump.dump" "$CONTAINER:/tmp/$dump.dump" >/dev/null
  docker exec "$CONTAINER" pg_restore -U postgres -d "$database" --no-owner --no-acl --exit-on-error "/tmp/$dump.dump"
  count="$(docker exec "$CONTAINER" psql -U postgres -d "$database" -Atqc "SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE c.relkind IN ('r','p') AND n.nspname NOT IN ('pg_catalog','information_schema')")"
  test "$count" -gt 0 || { echo "Restore contains no user tables in $database" >&2; exit 1; }
}
restore_one data-centre testagram_data_centre_restore
if grep -qx 'media_database_included=true' "$STAGE/metadata.txt"; then
  restore_one media testagram_media_restore
  docker exec "$CONTAINER" psql -U postgres -d testagram_media_restore -Atqc "SELECT to_regclass('public.media_objects') IS NOT NULL AND to_regclass('public.media_outbox') IS NOT NULL" | grep -qx t
elif [ -e "$STAGE/media.dump" ]; then
  echo "Media dump exists but metadata says it was not included" >&2
  exit 1
fi
if grep -qx 'federation_database_included=true' "$STAGE/metadata.txt"; then
  restore_one federation testagram_federation_restore
elif [ -e "$STAGE/federation.dump" ]; then
  echo "Federation dump exists but metadata says it was not included" >&2
  exit 1
fi

echo "DATA CENTRE SERVICE DATABASE RESTORE DRILL PASSED"
echo "Data Centre infrastructure, configured media lifecycle and Federation databases restored in an isolated, network-disabled container."
echo "Backend product PostgreSQL is restored separately by the Backend repository's self-hosted restore drill."
echo "Local creator-video media was extracted into an isolated temporary directory and verified against per-file SHA-256 and file-count metadata."
echo "B2/R2 provider object bytes and external identity-evidence documents still require separate provider-backed backup and restore drills."
 "$STAGE/metadata.txt" || { echo "Federation database inclusion state is missing" >&2; exit 1; }
grep -Eq '^local_video_media_included=(true|false)
# Restore into a network-isolated disposable database. No public port is bound.
docker run -d --name "$CONTAINER" --network none -e "POSTGRES_PASSWORD=$PASS" "$RESTORE_IMAGE" >/dev/null
ready=0
for _ in $(seq 1 60); do
  if docker exec "$CONTAINER" pg_isready -U postgres -d postgres >/dev/null 2>&1; then ready=1; break; fi
  sleep 2
done
test "$ready" -eq 1 || { echo "Isolated restore database did not become ready" >&2; exit 1; }

restore_one() {
  local dump="$1" database="$2" count
  test -s "$STAGE/$dump.dump" || { echo "Required $dump database dump is missing" >&2; exit 1; }
  docker exec "$CONTAINER" createdb -U postgres "$database"
  docker cp "$STAGE/$dump.dump" "$CONTAINER:/tmp/$dump.dump" >/dev/null
  docker exec "$CONTAINER" pg_restore -U postgres -d "$database" --no-owner --no-acl --exit-on-error "/tmp/$dump.dump"
  count="$(docker exec "$CONTAINER" psql -U postgres -d "$database" -Atqc "SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE c.relkind IN ('r','p') AND n.nspname NOT IN ('pg_catalog','information_schema')")"
  test "$count" -gt 0 || { echo "Restore contains no user tables in $database" >&2; exit 1; }
}
restore_one data-centre testagram_data_centre_restore
if grep -qx 'media_database_included=true' "$STAGE/metadata.txt"; then
  restore_one media testagram_media_restore
  docker exec "$CONTAINER" psql -U postgres -d testagram_media_restore -Atqc "SELECT to_regclass('public.media_objects') IS NOT NULL AND to_regclass('public.media_outbox') IS NOT NULL" | grep -qx t
elif [ -e "$STAGE/media.dump" ]; then
  echo "Media dump exists but metadata says it was not included" >&2
  exit 1
fi
if grep -qx 'federation_database_included=true' "$STAGE/metadata.txt"; then
  restore_one federation testagram_federation_restore
elif [ -e "$STAGE/federation.dump" ]; then
  echo "Federation dump exists but metadata says it was not included" >&2
  exit 1
fi

echo "DATA CENTRE SERVICE DATABASE RESTORE DRILL PASSED"
echo "Data Centre infrastructure, configured media lifecycle and Federation databases restored in an isolated, network-disabled container."
echo "Backend product PostgreSQL is restored separately by the Backend repository's self-hosted restore drill."
echo "B2/R2 media object bytes and external identity-evidence documents still require provider-backed backup and restore drills."
 "$STAGE/metadata.txt" || { echo "Local video media inclusion state is missing" >&2; exit 1; }
grep -Eq '^local_video_media_files=[0-9]+
# Restore into a network-isolated disposable database. No public port is bound.
docker run -d --name "$CONTAINER" --network none -e "POSTGRES_PASSWORD=$PASS" "$RESTORE_IMAGE" >/dev/null
ready=0
for _ in $(seq 1 60); do
  if docker exec "$CONTAINER" pg_isready -U postgres -d postgres >/dev/null 2>&1; then ready=1; break; fi
  sleep 2
done
test "$ready" -eq 1 || { echo "Isolated restore database did not become ready" >&2; exit 1; }

restore_one() {
  local dump="$1" database="$2" count
  test -s "$STAGE/$dump.dump" || { echo "Required $dump database dump is missing" >&2; exit 1; }
  docker exec "$CONTAINER" createdb -U postgres "$database"
  docker cp "$STAGE/$dump.dump" "$CONTAINER:/tmp/$dump.dump" >/dev/null
  docker exec "$CONTAINER" pg_restore -U postgres -d "$database" --no-owner --no-acl --exit-on-error "/tmp/$dump.dump"
  count="$(docker exec "$CONTAINER" psql -U postgres -d "$database" -Atqc "SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE c.relkind IN ('r','p') AND n.nspname NOT IN ('pg_catalog','information_schema')")"
  test "$count" -gt 0 || { echo "Restore contains no user tables in $database" >&2; exit 1; }
}
restore_one data-centre testagram_data_centre_restore
if grep -qx 'media_database_included=true' "$STAGE/metadata.txt"; then
  restore_one media testagram_media_restore
  docker exec "$CONTAINER" psql -U postgres -d testagram_media_restore -Atqc "SELECT to_regclass('public.media_objects') IS NOT NULL AND to_regclass('public.media_outbox') IS NOT NULL" | grep -qx t
elif [ -e "$STAGE/media.dump" ]; then
  echo "Media dump exists but metadata says it was not included" >&2
  exit 1
fi
if grep -qx 'federation_database_included=true' "$STAGE/metadata.txt"; then
  restore_one federation testagram_federation_restore
elif [ -e "$STAGE/federation.dump" ]; then
  echo "Federation dump exists but metadata says it was not included" >&2
  exit 1
fi

echo "DATA CENTRE SERVICE DATABASE RESTORE DRILL PASSED"
echo "Data Centre infrastructure, configured media lifecycle and Federation databases restored in an isolated, network-disabled container."
echo "Backend product PostgreSQL is restored separately by the Backend repository's self-hosted restore drill."
echo "B2/R2 media object bytes and external identity-evidence documents still require provider-backed backup and restore drills."
 "$STAGE/metadata.txt" || { echo "Local video media file count is missing" >&2; exit 1; }
grep -Eq '^local_video_media_bytes=[0-9]+
# Restore into a network-isolated disposable database. No public port is bound.
docker run -d --name "$CONTAINER" --network none -e "POSTGRES_PASSWORD=$PASS" "$RESTORE_IMAGE" >/dev/null
ready=0
for _ in $(seq 1 60); do
  if docker exec "$CONTAINER" pg_isready -U postgres -d postgres >/dev/null 2>&1; then ready=1; break; fi
  sleep 2
done
test "$ready" -eq 1 || { echo "Isolated restore database did not become ready" >&2; exit 1; }

restore_one() {
  local dump="$1" database="$2" count
  test -s "$STAGE/$dump.dump" || { echo "Required $dump database dump is missing" >&2; exit 1; }
  docker exec "$CONTAINER" createdb -U postgres "$database"
  docker cp "$STAGE/$dump.dump" "$CONTAINER:/tmp/$dump.dump" >/dev/null
  docker exec "$CONTAINER" pg_restore -U postgres -d "$database" --no-owner --no-acl --exit-on-error "/tmp/$dump.dump"
  count="$(docker exec "$CONTAINER" psql -U postgres -d "$database" -Atqc "SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE c.relkind IN ('r','p') AND n.nspname NOT IN ('pg_catalog','information_schema')")"
  test "$count" -gt 0 || { echo "Restore contains no user tables in $database" >&2; exit 1; }
}
restore_one data-centre testagram_data_centre_restore
if grep -qx 'media_database_included=true' "$STAGE/metadata.txt"; then
  restore_one media testagram_media_restore
  docker exec "$CONTAINER" psql -U postgres -d testagram_media_restore -Atqc "SELECT to_regclass('public.media_objects') IS NOT NULL AND to_regclass('public.media_outbox') IS NOT NULL" | grep -qx t
elif [ -e "$STAGE/media.dump" ]; then
  echo "Media dump exists but metadata says it was not included" >&2
  exit 1
fi
if grep -qx 'federation_database_included=true' "$STAGE/metadata.txt"; then
  restore_one federation testagram_federation_restore
elif [ -e "$STAGE/federation.dump" ]; then
  echo "Federation dump exists but metadata says it was not included" >&2
  exit 1
fi

echo "DATA CENTRE SERVICE DATABASE RESTORE DRILL PASSED"
echo "Data Centre infrastructure, configured media lifecycle and Federation databases restored in an isolated, network-disabled container."
echo "Backend product PostgreSQL is restored separately by the Backend repository's self-hosted restore drill."
echo "B2/R2 media object bytes and external identity-evidence documents still require provider-backed backup and restore drills."
 "$STAGE/metadata.txt" || { echo "Local video media byte count is missing" >&2; exit 1; }
if grep -qx 'local_video_media_included=true' "$STAGE/metadata.txt"; then
  test -s "$STAGE/video-media.tar.gz" || { echo "Local video media archive is missing or empty" >&2; exit 1; }
  test -f "$STAGE/video-media.sha256" || { echo "Local video media checksum manifest is missing" >&2; exit 1; }
  mkdir -p "$STAGE/restored-video-media"
  tar -xzf "$STAGE/video-media.tar.gz" -C "$STAGE/restored-video-media"
  (cd "$STAGE/restored-video-media" && sha256sum -c "$STAGE/video-media.sha256")
  restored_video_files="$(find "$STAGE/restored-video-media" -type f | wc -l | tr -d ' ')"
  expected_video_files="$(sed -n 's/^local_video_media_files=//p' "$STAGE/metadata.txt")"
  [[ "$restored_video_files" == "$expected_video_files" ]] || { echo "Restored local video media file count does not match the backup manifest" >&2; exit 1; }
elif [ -e "$STAGE/video-media.tar.gz" ] || [ -e "$STAGE/video-media.sha256" ]; then
  echo "Local video media files exist but metadata says they were not included" >&2
  exit 1
fi

# Restore into a network-isolated disposable database. No public port is bound.
docker run -d --name "$CONTAINER" --network none -e "POSTGRES_PASSWORD=$PASS" "$RESTORE_IMAGE" >/dev/null
ready=0
for _ in $(seq 1 60); do
  if docker exec "$CONTAINER" pg_isready -U postgres -d postgres >/dev/null 2>&1; then ready=1; break; fi
  sleep 2
done
test "$ready" -eq 1 || { echo "Isolated restore database did not become ready" >&2; exit 1; }

restore_one() {
  local dump="$1" database="$2" count
  test -s "$STAGE/$dump.dump" || { echo "Required $dump database dump is missing" >&2; exit 1; }
  docker exec "$CONTAINER" createdb -U postgres "$database"
  docker cp "$STAGE/$dump.dump" "$CONTAINER:/tmp/$dump.dump" >/dev/null
  docker exec "$CONTAINER" pg_restore -U postgres -d "$database" --no-owner --no-acl --exit-on-error "/tmp/$dump.dump"
  count="$(docker exec "$CONTAINER" psql -U postgres -d "$database" -Atqc "SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE c.relkind IN ('r','p') AND n.nspname NOT IN ('pg_catalog','information_schema')")"
  test "$count" -gt 0 || { echo "Restore contains no user tables in $database" >&2; exit 1; }
}
restore_one data-centre testagram_data_centre_restore
if grep -qx 'media_database_included=true' "$STAGE/metadata.txt"; then
  restore_one media testagram_media_restore
  docker exec "$CONTAINER" psql -U postgres -d testagram_media_restore -Atqc "SELECT to_regclass('public.media_objects') IS NOT NULL AND to_regclass('public.media_outbox') IS NOT NULL" | grep -qx t
elif [ -e "$STAGE/media.dump" ]; then
  echo "Media dump exists but metadata says it was not included" >&2
  exit 1
fi
if grep -qx 'federation_database_included=true' "$STAGE/metadata.txt"; then
  restore_one federation testagram_federation_restore
elif [ -e "$STAGE/federation.dump" ]; then
  echo "Federation dump exists but metadata says it was not included" >&2
  exit 1
fi

echo "DATA CENTRE SERVICE DATABASE RESTORE DRILL PASSED"
echo "Data Centre infrastructure, configured media lifecycle and Federation databases restored in an isolated, network-disabled container."
echo "Backend product PostgreSQL is restored separately by the Backend repository's self-hosted restore drill."
echo "B2/R2 media object bytes and external identity-evidence documents still require provider-backed backup and restore drills."
