-- Durable object ledger for creator video originals and generated assets.
-- Deliberately has no FK to videos: deletion outbox workers must still see every
-- provider object after the product metadata row has been deleted.
alter table testagram_video.videos
  add column if not exists original_sha256 text;

create table if not exists testagram_video.video_media_assets (
  asset_id uuid primary key default gen_random_uuid(),
  video_id uuid not null,
  owner_id uuid not null,
  namespace text not null check (namespace in ('media-public','media-private')),
  role text not null,
  object_key text not null,
  content_type text not null,
  size_bytes bigint not null check (size_bytes > 0),
  sha256 text not null check (sha256 ~ '^[0-9a-f]{64}$'),
  created_at timestamptz not null default now(),
  unique(video_id, role, object_key)
);
create index if not exists video_media_assets_cleanup_idx
  on testagram_video.video_media_assets(video_id, owner_id);

alter table testagram_video.video_media_assets enable row level security;
