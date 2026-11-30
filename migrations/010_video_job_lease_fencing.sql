-- Fence every processing worker to the exact claim generation it owns.
-- A worker that outlives its lease must not heartbeat or finalize a job
-- after another worker has reclaimed it.
alter table testagram_video.video_jobs
  add column if not exists lease_token uuid;

alter table testagram_video.video_media_cleanup_jobs
  add column if not exists lease_token uuid;
