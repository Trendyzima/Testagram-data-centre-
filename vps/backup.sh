#!/usr/bin/env bash
set -euo pipefail
umask 077

ROOT="${TESTAGRAM_ROOT:-/opt/testagram}"
ENV_FILE="${TESTAGRAM_FRESH_ENV_FILE:-$ROOT/vps/fresh.env}"
BACKUP_ROOT="${TESTAGRAM_BACKUP_ROOT:-/var/backups/testagram}"
BACKUP_REMOTE="${TESTAGRAM_BACKUP_REMOTE:-}"
AGE_RECIPIENT="${TESTAGRAM_BACKUP_AGE_RECIPIENT:-}"
POSTGRES_IMAGE="${POSTGRES_CLIENT_IMAGE:-postgres:17-alpine}"

for bin in docker age rsync sha256sum tar flock realpath; do
  command -v "$bin" >/dev/null 2>&1 || { echo "$bin is required" >&2; exit 1; }
done
test -f "$ENV_FILE" || { echo "Fresh environment file not found: $ENV_FILE" >&2; exit 1; }
set -a
. "$ENV_FILE"
set +a
POSTGRES_IMAGE="${POSTGRES_CLIENT_IMAGE:-postgres:17-alpine}"
test -n "${DATA_CENTRE_DATABASE_URL:-}" || { echo "DATA_CENTRE_DATABASE_URL is required" >&2; exit 1; }
MEDIA_DATABASE_URL="${MEDIA_DATABASE_URL:-}"
FEDERATION_DATABASE_URL="${FEDERATION_DATABASE_URL:-}"
media_enabled="$(printf '%s' "${FRESH_MEDIA_ENABLED:-${DATA_CENTRE_MEDIA_ENABLED:-false}}" | tr '[:upper:]' '[:lower:]')"
if [[ "$media_enabled" == true || "$media_enabled" == 1 ]]; then
  test -n "$MEDIA_DATABASE_URL" || { echo "MEDIA_DATABASE_URL is required while the Data Centre media profile is enabled" >&2; exit 1; }
fi
[[ -z "$MEDIA_DATABASE_URL" || "$MEDIA_DATABASE_URL" != "$DATA_CENTRE_DATABASE_URL" ]] || { echo "MEDIA_DATABASE_URL must be separate from DATA_CENTRE_DATABASE_URL" >&2; exit 1; }
[[ -z "$FEDERATION_DATABASE_URL" || "$FEDERATION_DATABASE_URL" != "$DATA_CENTRE_DATABASE_URL" ]] || { echo "FEDERATION_DATABASE_URL must be separate from DATA_CENTRE_DATABASE_URL" >&2; exit 1; }
[[ -z "$FEDERATION_DATABASE_URL" || "$FEDERATION_DATABASE_URL" != "$MEDIA_DATABASE_URL" ]] || { echo "FEDERATION_DATABASE_URL must be separate from MEDIA_DATABASE_URL" >&2; exit 1; }
test -n "$BACKUP_REMOTE" || { echo "TESTAGRAM_BACKUP_REMOTE must be user@host:/absolute/path" >&2; exit 1; }
test -n "$AGE_RECIPIENT" || { echo "TESTAGRAM_BACKUP_AGE_RECIPIENT must be an age public recipient" >&2; exit 1; }
case "$BACKUP_REMOTE" in *:/*) ;; *) echo "Remote must use user@host:/absolute/path syntax" >&2; exit 1 ;; esac

mkdir -p "$BACKUP_ROOT"
chmod 0700 "$BACKUP_ROOT"
exec 9>"$BACKUP_ROOT/.backup.lock"
flock -n 9 || { echo "Another Testagram backup is already running" >&2; exit 1; }
BACKUP_REAL="$(realpath "$BACKUP_ROOT")"
STAMP="$(date -u +%Y%m%dT%H%M%SZ)"
STAGE="$(mktemp -d "$BACKUP_ROOT/.stage-$STAMP.XXXXXX")"
ARCHIVE="$BACKUP_ROOT/testagram-$STAMP.tar.gz"
ENCRYPTED="$ARCHIVE.age"
cleanup() { rm -rf "$STAGE"; rm -f "$ARCHIVE" "$ENCRYPTED.partial"; }
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# Data Centre owns its infrastructure, media lifecycle and Federation protocol
# databases. Backend separately backs up product/social state.
dump_database() {
  local name="$1" url="$2"
  [[ -n "$url" ]] || return 0
  docker run --rm --network host -e "DATABASE_URL=$url" "$POSTGRES_IMAGE" \
    sh -ec 'pg_dump "$DATABASE_URL" --format=custom --no-owner --no-acl' > "$STAGE/$name.dump"
  test -s "$STAGE/$name.dump" || { echo "$name database dump is empty" >&2; exit 1; }
}
docker run --rm --network host -e "DATABASE_URL=$DATA_CENTRE_DATABASE_URL" "$POSTGRES_IMAGE" \
  sh -ec 'pg_dump "$DATABASE_URL" --format=custom --no-owner --no-acl' > "$STAGE/data-centre.dump"
test -s "$STAGE/data-centre.dump"
dump_database media "$MEDIA_DATABASE_URL"
dump_database federation "$FEDERATION_DATABASE_URL"

# Creator-video originals and HLS variants still use the Data Centre's local
# /media bind mount. Include that source tree in the encrypted offsite archive
# while the video service has not yet moved to the provider-backed lifecycle.
# Refuse symlinks so a media-tree entry cannot pull unrelated host files into
# the backup. B2/R2 provider objects remain a separately gated backup scope.
STORAGE_ROOT="${TESTAGRAM_STORAGE_ROOT:-/var/lib/testagram/storage}"
VIDEO_MEDIA_ROOT="${TESTAGRAM_VIDEO_MEDIA_ROOT:-$STORAGE_ROOT/media}"
local_video_media_included=false
local_video_media_bytes=0
local_video_media_files=0
if [[ -e "$VIDEO_MEDIA_ROOT" ]]; then
  [[ -d "$VIDEO_MEDIA_ROOT" && ! -L "$VIDEO_MEDIA_ROOT" ]] || { echo "Video media root must be a real directory, not a symlink" >&2; exit 1; }
  VIDEO_MEDIA_REAL="$(realpath "$VIDEO_MEDIA_ROOT")"
  [[ -z "$(find "$VIDEO_MEDIA_REAL" -type l -print -quit)" ]] || { echo "Symlinks are not permitted inside the video media backup tree" >&2; exit 1; }
  case "$STAGE/" in "$VIDEO_MEDIA_REAL/"*) echo "Backup staging directory must not be inside video media" >&2; exit 1 ;; esac
  case "$VIDEO_MEDIA_REAL/" in "$STAGE/"*) echo "Video media source must not be inside backup staging" >&2; exit 1 ;; esac
  tar -C "$VIDEO_MEDIA_REAL" -czf "$STAGE/video-media.tar.gz" .
  test -s "$STAGE/video-media.tar.gz" || { echo "Video media archive is empty" >&2; exit 1; }
  (cd "$VIDEO_MEDIA_REAL" && find . -type f -print0 | sort -z | xargs -0 -r sha256sum) > "$STAGE/video-media.sha256"
  local_video_media_bytes="$(du -sb "$VIDEO_MEDIA_REAL" | awk '{print $1}')"
  local_video_media_files="$(find "$VIDEO_MEDIA_REAL" -type f | wc -l | tr -d ' ')"
  local_video_media_included=true
fi

# Every PostgreSQL dump is checksummed before the encrypted archive is built.
(cd "$STAGE" && sha256sum ./*.dump > components.sha256)
test -s "$STAGE/components.sha256"

if [ -d /var/lib/testagram/storage/nodes ]; then
  tar -C /var/lib/testagram/storage -czf "$STAGE/node-state.tar.gz" nodes
fi
cat > "$STAGE/metadata.txt" <<EOF
created_at_utc=$STAMP
repository_commit=$(git -C "$ROOT" rev-parse HEAD 2>/dev/null || echo unknown)
data_centre_database=pg_dump-custom
media_database_included=$([[ -s "$STAGE/media.dump" ]] && echo true || echo false)
federation_database_included=$([[ -s "$STAGE/federation.dump" ]] && echo true || echo false)
backend_product_database=separate_backend_owned_backup_required
backup_scope=data_centre_and_service_metadata
neon_database_required=false
cross_database_atomic=not_atomic; coordinated_restore_requires_maintenance_window
media_bytes_included=false
provider_media_bytes_included=false
local_video_media_included=$local_video_media_included
local_video_media_bytes=$local_video_media_bytes
local_video_media_files=$local_video_media_files
external_identity_documents_included=false
media_bytes=local_video_volume_archived_separately; B2_R2_provider_objects_require_a_separate_provider-backed_archive
identity_verification_evidence=metadata_in_media_database; external evidence bytes not exported by this script
EOF
tar -C "$STAGE" -czf "$ARCHIVE" .
test -s "$ARCHIVE"
age -r "$AGE_RECIPIENT" -o "$ENCRYPTED.partial" "$ARCHIVE"
mv "$ENCRYPTED.partial" "$ENCRYPTED"
(cd "$BACKUP_ROOT" && sha256sum "$(basename "$ENCRYPTED")" > "$(basename "$ENCRYPTED").sha256")
chmod 0600 "$ENCRYPTED" "$ENCRYPTED.sha256"
rsync --archive --partial --protect-args "$ENCRYPTED" "$ENCRYPTED.sha256" "$BACKUP_REMOTE/"
# A successful rsync exit is not the same as proving the remote bytes match.
# Re-run rsync in checksum/dry-run mode; any listed difference means the
# offsite copy is incomplete or corrupt and this backup must not be reported
# as successful.
REMOTE_DRIFT="$STAGE/remote-drift.txt"
rsync --archive --checksum --dry-run --itemize-changes --out-format='%n' --protect-args "$ENCRYPTED" "$ENCRYPTED.sha256" "$BACKUP_REMOTE/" > "$REMOTE_DRIFT"
if [ -s "$REMOTE_DRIFT" ]; then
  echo "Offsite backup verification failed; remote files differ:" >&2
  cat "$REMOTE_DRIFT" >&2
  exit 1
fi

printf 'Encrypted Data Centre database backup created, transferred and checksum-verified: %s\n' "$ENCRYPTED"
printf 'Remote destination: %s\n' "$BACKUP_REMOTE"
printf 'Local video media included: %s (%s files, %s bytes).\n' "$local_video_media_included" "$local_video_media_files" "$local_video_media_bytes"
printf 'Note: B2/R2 provider objects and external identity verification documents remain outside this archive.\n'
