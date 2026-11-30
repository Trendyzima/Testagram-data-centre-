package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/Trendyzima/Testagram-data-centre-/internal/videomedia"
	"log"
	"os"
	"os/exec"
	"strings"
	"strconv"
	"sync"
	"path/filepath"
	"time"
)

type job struct {
	ID      string
	VideoID string
	Kind    string
	Source  string
	OwnerID string
	Namespace string
	SourceSHA string
	SourceSize int64
	LeaseToken string
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--healthcheck" {
		var mediaClient *videomedia.Client
		var registrationClient *videomedia.RegistrationClient
		if enabled, parseErr := strconv.ParseBool(env("VIDEO_DURABLE_MEDIA_ENABLED", "false")); parseErr != nil { log.Fatal("VIDEO_DURABLE_MEDIA_ENABLED must be true or false") } else if enabled {
			var err error
			mediaClient, err = videomedia.New(mustEnv("VIDEO_MEDIA_API_URL"), mustEnv("VIDEO_MEDIA_INTERNAL_TOKEN"), nil)
			if err != nil { log.Fatal(err) }
			registrationClient, err = videomedia.NewRegistration(mustEnv("VIDEO_MEDIA_REGISTRATION_URL"), mustEnv("VIDEO_MEDIA_REGISTRATION_TOKEN"), nil)
			if err != nil { log.Fatal(err) }
		}
		if err := healthcheckWithServices(context.Background(), os.Getenv("DATABASE_URL"), env("VIDEO_MEDIA_ROOT", "/media"), mediaClient, registrationClient); err != nil {
			log.Printf("video worker readiness: %v", err)
			os.Exit(1)
		}
		return
	}

	db, err := pgxpool.New(context.Background(), mustEnv("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	root := env("VIDEO_MEDIA_ROOT", "/media")
	var mediaClient *videomedia.Client
	var registrationClient *videomedia.RegistrationClient
	if enabled, parseErr := strconv.ParseBool(env("VIDEO_DURABLE_MEDIA_ENABLED", "false")); parseErr != nil { log.Fatal("VIDEO_DURABLE_MEDIA_ENABLED must be true or false") } else if enabled {
		mediaClient, err = videomedia.New(mustEnv("VIDEO_MEDIA_API_URL"), mustEnv("VIDEO_MEDIA_INTERNAL_TOKEN"), nil)
		if err != nil { log.Fatal(err) }
		registrationClient, err = videomedia.NewRegistration(mustEnv("VIDEO_MEDIA_REGISTRATION_URL"), mustEnv("VIDEO_MEDIA_REGISTRATION_TOKEN"), nil)
		if err != nil { log.Fatal(err) }
	}
	lastOrphanReconcile := time.Time{}
	for {
		if time.Since(lastOrphanReconcile) >= time.Minute {
			if err := reconcileOrphanedDurableAssets(context.Background(), db); err != nil { log.Printf("video durable orphan reconciliation: %v", err) }
			lastOrphanReconcile = time.Now()
		}
		worked, cleanupErr := runOneMediaCleanupWithServices(context.Background(), db, root, mediaClient, registrationClient)
		if cleanupErr != nil {
			log.Printf("video media cleanup: %v", cleanupErr)
			time.Sleep(3 * time.Second)
			continue
		}
		if worked {
			continue
		}
		if err := runOneWithServices(context.Background(), db, root, mediaClient, registrationClient); err != nil {
			log.Printf("video job: %v", err)
			time.Sleep(3 * time.Second)
		} else {
			time.Sleep(500 * time.Millisecond)
		}
	}
}

func runOne(ctx context.Context, db *pgxpool.Pool, root string) error { return runOneWithMedia(ctx, db, root, nil) }

func runOneWithMedia(ctx context.Context, db *pgxpool.Pool, root string, media *videomedia.Client) error {
	return runOneWithServices(ctx, db, root, media, nil)
}

func runOneWithServices(ctx context.Context, db *pgxpool.Pool, root string, media *videomedia.Client, registration *videomedia.RegistrationClient) error {
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `update testagram_video.video_jobs set status='failed',lease_until=null,last_error=coalesce(last_error,'processing lease exhausted'),updated_at=now() where status='running' and lease_until<now() and attempts>=3`); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `update testagram_video.videos v set status='failed',processing_error='video processing lease exhausted',updated_at=now() where status in ('queued','processing') and exists (select 1 from testagram_video.video_jobs j where j.video_id=v.id and j.status='failed' and j.attempts>=3)`); err != nil {
		return err
	}
	var j job
	err = tx.QueryRow(ctx, `with picked as (
    select id from testagram_video.video_jobs
    where (status='queued' and available_at<=now()) or (status='running' and lease_until<now() and attempts<3)
    order by created_at for update skip locked limit 1
  )
  update testagram_video.video_jobs q
  set status='running',attempts=q.attempts+1,lease_token=gen_random_uuid(),lease_until=now()+interval '15 minutes',updated_at=now()
  from picked where q.id=picked.id
  returning q.id,q.video_id,q.kind,(select original_object_key from testagram_video.videos v where v.id=q.video_id),(select owner_id::text from testagram_video.videos v where v.id=q.video_id),(select case when visibility='private' then 'media-private' else 'media-public' end from testagram_video.videos v where v.id=q.video_id),(select coalesce(original_sha256,'') from testagram_video.videos v where v.id=q.video_id),(select original_size_bytes from testagram_video.videos v where v.id=q.video_id),q.lease_token::text`).Scan(&j.ID, &j.VideoID, &j.Kind, &j.Source, &j.OwnerID, &j.Namespace, &j.SourceSHA, &j.SourceSize, &j.LeaseToken)
	if err == pgx.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	stopHeartbeat := startVideoJobHeartbeat(ctx, db, j.ID, j.LeaseToken)
	defer stopHeartbeat()

	sourcePath := filepath.Join(root, j.Source)
	var workErr error
	if strings.HasPrefix(j.Source, "users/") {
		if media == nil {
			workErr = fmt.Errorf("durable source %s requires VIDEO_DURABLE_MEDIA_ENABLED", j.VideoID)
		} else {
			if tmp, err := os.CreateTemp("", "testagram-video-original-*"); err != nil {
				workErr = err
			} else {
				tmpPath := tmp.Name()
				n, digest, downloadErr := media.Download(ctx, j.OwnerID, j.OwnerID, j.Namespace, j.Source, tmp)
				closeErr := tmp.Close()
				if downloadErr != nil { workErr = fmt.Errorf("download durable video original: %w", downloadErr) } else if closeErr != nil { workErr = closeErr } else if n != j.SourceSize || digest != j.SourceSHA {
					workErr = fmt.Errorf("durable original checksum/size mismatch: got %d/%s want %d/%s", n, digest, j.SourceSize, j.SourceSHA)
				} else {
					sourcePath = tmpPath
					defer os.Remove(tmpPath)
				}
				if workErr != nil { _ = os.Remove(tmpPath) }
			}
		}
	}
	if workErr == nil {
		workErr = durableGeneratedAssetGate(media != nil, j.Kind)
	}
	if workErr == nil {
		switch j.Kind {
		case "poster": workErr = poster(root, j.VideoID, sourcePath)
		case "transcode": workErr = transcode(root, j.VideoID, sourcePath)
		default: workErr = fmt.Errorf("unknown job %s", j.Kind)
		}
	}
	if workErr == nil && media != nil {
		// Processing is never publication. Register every generated object as
		// private, regardless of the creator's requested visibility. The
		// authenticated Backend publish transaction is the only authority that
		// may promote the complete rendition set after moderation/state checks.
		workErr = persistGeneratedAssets(ctx, db, media, registration, root, j.VideoID, j.OwnerID, "media-public", generatedAssetVisibility(), j.Kind)
	}
	if workErr != nil {
		tag, updateErr := db.Exec(ctx, `update testagram_video.video_jobs set status=case when attempts>=3 then 'failed' else 'queued' end,available_at=now()+interval '30 seconds',last_error=$3,lease_token=null,lease_until=null,updated_at=now() where id=$1 and lease_token=$2 and status='running'`, j.ID, j.LeaseToken, workErr.Error())
		if updateErr != nil { return errors.Join(workErr, updateErr) }
		if tag.RowsAffected() != 1 { return fmt.Errorf("video job %s lease was lost before failure could be recorded: %w", j.ID, workErr) }
		_, _ = db.Exec(ctx, `update testagram_video.videos set status=case when exists (select 1 from testagram_video.video_jobs where video_id=$1 and attempts>=3 and status='failed') then 'failed' else 'queued' end,processing_error=$2,updated_at=now() where id=$1 and not exists (select 1 from testagram_video.video_jobs where video_id=$1 and status='running' and lease_until>now())`, j.VideoID, workErr.Error())
		var terminal bool
		if err := db.QueryRow(ctx, "select status='failed' and attempts>=3 from testagram_video.video_jobs where id=$1", j.ID).Scan(&terminal); err == nil && terminal {
			if cleanupErr := queueVideoMediaCleanup(ctx, db, j.VideoID); cleanupErr != nil { return errors.Join(workErr, cleanupErr) }
		}
		return workErr
	}
	tag, err := db.Exec(ctx, `update testagram_video.video_jobs set status='done',lease_token=null,lease_until=null,updated_at=now() where id=$1 and lease_token=$2 and status='running'`, j.ID, j.LeaseToken)
	if err != nil { return err }
	if tag.RowsAffected() != 1 { return fmt.Errorf("video job %s lease was lost before completion", j.ID) }
	if j.Kind == "poster" && media == nil {
		if _, err = db.Exec(ctx, `update testagram_video.videos set poster_object_key=$2,updated_at=now() where id=$1`, j.VideoID, filepath.Join("videos", "posters", j.VideoID, "poster.jpg")); err != nil { return err }
	}
	if j.Kind == "transcode" {
		if _, err = db.Exec(ctx, `update testagram_video.videos set status='processing',processing_error=null,updated_at=now() where id=$1`, j.VideoID); err != nil {
			return err
		}
	}
	_, err = db.Exec(ctx, `update testagram_video.videos v set status='ready',processing_error=null,updated_at=now() where v.id=$1 and exists (select 1 from testagram_video.video_jobs t where t.video_id=v.id and t.kind='transcode' and t.status='done') and exists (select 1 from testagram_video.video_jobs p where p.video_id=v.id and p.kind='poster' and p.status='done')`, j.VideoID)
	return err
}


// queueVideoMediaCleanup durably schedules cleanup after a terminal processing
// failure. The unique video_id makes retries idempotent; completed cleanup is
// never reopened, while a prior failed/pending intent is made immediately due.
func queueVideoMediaCleanup(ctx context.Context, db *pgxpool.Pool, videoID string) error {
	if strings.TrimSpace(videoID) == "" {
		return errors.New("video ID is required for media cleanup")
	}
	_, err := db.Exec(ctx, `
		insert into testagram_video.video_media_cleanup_jobs(video_id)
		values($1)
		on conflict(video_id) do update set
			status=case when testagram_video.video_media_cleanup_jobs.status='done'
				then 'done' else 'pending' end,
			attempts=case when testagram_video.video_media_cleanup_jobs.status='done'
				then testagram_video.video_media_cleanup_jobs.attempts else 0 end,
			available_at=now(),lease_token=null,lease_until=null,last_error=null,updated_at=now()
	`, videoID)
	return err
}

// runOneMediaCleanup claims one durable deletion intent. The outbox row is
// independent of the videos table, so a process crash after metadata deletion
// cannot lose the media cleanup request.
func runOneMediaCleanup(ctx context.Context, db *pgxpool.Pool, root string) (bool, error) { return runOneMediaCleanupWithMedia(ctx, db, root, nil) }

func runOneMediaCleanupWithMedia(ctx context.Context, db *pgxpool.Pool, root string, media *videomedia.Client) (bool, error) {
	return runOneMediaCleanupWithServices(ctx, db, root, media, nil)
}

func runOneMediaCleanupWithServices(ctx context.Context, db *pgxpool.Pool, root string, media *videomedia.Client, registration *videomedia.RegistrationClient) (bool, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `update testagram_video.video_media_cleanup_jobs
		set status='failed',lease_until=null,last_error=coalesce(last_error,'cleanup retry limit exhausted'),updated_at=now()
		where status='running' and lease_until<now() and attempts>=5`); err != nil {
		return false, err
	}

	var videoID string
	var attempts int
	var cleanupLeaseToken string
	err = tx.QueryRow(ctx, `with picked as (
		select q.video_id from testagram_video.video_media_cleanup_jobs q
		where ((q.status='pending' and q.available_at<=now())
		   or (q.status='running' and q.lease_until<now() and q.attempts<5))
		  and not exists (
			select 1 from testagram_video.video_jobs j
			where j.video_id=q.video_id and j.status='running' and j.lease_until>now()
		  )
		order by q.created_at for update of q skip locked limit 1
	)
	update testagram_video.video_media_cleanup_jobs q
	set status='running',attempts=q.attempts+1,lease_token=gen_random_uuid(),lease_until=now()+interval '20 minutes',updated_at=now()
	from picked where q.video_id=picked.video_id
	returning q.video_id::text,q.attempts,q.lease_token::text`).Scan(&videoID, &attempts, &cleanupLeaseToken)
	if err == pgx.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// Once cleanup owns the video, prevent queued or expired processing jobs
	// from being claimed again and recreating provider objects after deletion.
	if _, err := tx.Exec(ctx, `update testagram_video.video_jobs
		set status='failed',lease_until=null,last_error=coalesce(last_error,'video deleted during processing'),updated_at=now()
		where video_id=$1 and status in ('queued','running')`, videoID); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}

	if media == nil {
		var durableCount int
		if err := db.QueryRow(ctx, "select count(*) from testagram_video.video_media_assets where video_id=$1", videoID).Scan(&durableCount); err != nil {
			return true, err
		} else if durableCount > 0 {
			_ = videomedia.Remove(root, videoID)
			_, updateErr := db.Exec(ctx, "update testagram_video.video_media_cleanup_jobs set status='pending',attempts=greatest(attempts-1,0),available_at=now()+interval '1 minute',lease_token=null,lease_until=null,last_error='durable media client is disabled; cleanup deferred',updated_at=now() where video_id=$1 and lease_token=$2", videoID, cleanupLeaseToken)
			if updateErr != nil { return true, updateErr }
			return true, nil
		}
	}
	var removeErr error
	if media != nil {
		rows, queryErr := db.Query(ctx, "select owner_id::text,namespace,object_key,role from testagram_video.video_media_assets where video_id=$1", videoID)
		if queryErr != nil { removeErr = queryErr } else {
			type asset struct { owner, namespace, key, role string }
			assets := make([]asset, 0)
			for rows.Next() { var a asset; if scanErr := rows.Scan(&a.owner,&a.namespace,&a.key,&a.role); scanErr != nil { removeErr = scanErr; break }; assets = append(assets,a) }
			if rows.Err() != nil && removeErr == nil { removeErr = rows.Err() }; rows.Close()
			if removeErr == nil && registration != nil {
				cdnKeys := make([]string,0,len(assets))
				cdnOwner := ""
				for _,a := range assets { if a.role == "original" { continue }; if cdnOwner == "" { cdnOwner = a.owner }; if a.owner != cdnOwner { removeErr = errors.New("video media cleanup contains multiple owners"); break }; cdnKeys = append(cdnKeys,a.key) }
				if removeErr == nil && len(cdnKeys) > 0 {
					// Revoke all CDN records in one Backend transaction before
					// deleting any provider objects.
					if err := registration.RevokeAssets(ctx,cdnOwner,cdnKeys); err != nil { removeErr = fmt.Errorf("revoke video CDN assets: %w",err) }
				}
			}
			for _, a := range assets {
				if removeErr != nil { break }
				if err := media.DeleteAndWait(ctx,a.owner,a.owner,a.namespace,a.key); err != nil { removeErr = fmt.Errorf("delete durable asset %s: %w",a.key,err); break }
			}
			if removeErr == nil { _, removeErr = db.Exec(ctx,"delete from testagram_video.video_media_assets where video_id=$1",videoID) }
		}
	}
	if localErr := videomedia.Remove(root, videoID); localErr != nil && removeErr == nil { removeErr = localErr }
	if removeErr != nil {
		_, updateErr := db.Exec(ctx, `update testagram_video.video_media_cleanup_jobs
			set status=case when attempts>=5 then 'failed' else 'pending' end,
			available_at=now()+interval '30 seconds',lease_token=null,lease_until=null,last_error=left($3,2000),updated_at=now()
			where video_id=$1 and lease_token=$2`, videoID, cleanupLeaseToken, removeErr.Error())
		if updateErr != nil {
			return true, fmt.Errorf("remove video %s media: %v; persist retry state: %w", videoID, removeErr, updateErr)
		}
		return true, fmt.Errorf("remove video %s media (attempt %d): %w", videoID, attempts, removeErr)
	}
	tag, err := db.Exec(ctx, `update testagram_video.video_media_cleanup_jobs
		set status='done',lease_token=null,lease_until=null,last_error=null,updated_at=now() where video_id=$1 and lease_token=$2 and status='running'`, videoID, cleanupLeaseToken)
	if err != nil { return true, fmt.Errorf("mark video %s media cleanup complete: %w", videoID, err) }
	if tag.RowsAffected() != 1 { return true, fmt.Errorf("video %s cleanup lease was lost before completion", videoID) }
	return true, nil
}

func healthcheck(parent context.Context, databaseURL, root string) error { return healthcheckWithMedia(parent, databaseURL, root, nil) }

func healthcheckWithMedia(parent context.Context, databaseURL, root string, media *videomedia.Client) error {
	return healthcheckWithServices(parent, databaseURL, root, media, nil)
}

func healthcheckWithServices(parent context.Context, databaseURL, root string, media *videomedia.Client, registration *videomedia.RegistrationClient) error {
	if databaseURL == "" {
		return fmt.Errorf("DATABASE_URL is required")
	}
	ctx, cancel := context.WithTimeout(parent, 4*time.Second)
	defer cancel()

	db, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return fmt.Errorf("database configuration: %w", err)
	}
	defer db.Close()
	if err := db.Ping(ctx); err != nil {
		return fmt.Errorf("database readiness: %w", err)
	}
	if media != nil {
		if err := media.Ready(ctx); err != nil { return fmt.Errorf("durable media readiness: %w", err) }
		if registration == nil { return errors.New("Backend media registration client is required when durable media is enabled") }
		if err := registration.Ready(ctx); err != nil { return fmt.Errorf("Backend media registration readiness: %w", err) }
	}
	return checkMediaRoot(root)
}

func checkMediaRoot(root string) error {
	info, err := os.Stat(root)
	if err != nil {
		return fmt.Errorf("media root: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("media root %q is not a directory", root)
	}
	probe, err := os.CreateTemp(root, ".testagram-video-worker-healthcheck-*")
	if err != nil {
		return fmt.Errorf("media root is not writable: %w", err)
	}
	name := probe.Name()
	if err := probe.Close(); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("close media root healthcheck probe: %w", err)
	}
	if err := os.Remove(name); err != nil {
		return fmt.Errorf("remove media root healthcheck probe: %w", err)
	}
	return nil
}

func transcode(root, id, source string) error {
	out := filepath.Join(root, "videos", "hls", id)
	if err := os.MkdirAll(out, 0750); err != nil {
		return err
	}
	filter := "[0:v]split=3[v1][v2][v3];[v1]scale=w=426:h=240:force_original_aspect_ratio=decrease:force_divisible_by=2[v1o];[v2]scale=w=640:h=360:force_original_aspect_ratio=decrease:force_divisible_by=2[v2o];[v3]scale=w=1280:h=720:force_original_aspect_ratio=decrease:force_divisible_by=2[v3o]"
	args := []string{"-hide_banner", "-loglevel", "error", "-i", source, "-filter_complex", filter, "-map", "[v1o]", "-c:v:0", "h264", "-b:v:0", "500k", "-map", "[v2o]", "-c:v:1", "h264", "-b:v:1", "900k", "-map", "[v3o]", "-c:v:2", "h264", "-b:v:2", "2500k", "-f", "hls", "-hls_time", "4", "-hls_playlist_type", "vod", "-hls_flags", "independent_segments", "-master_pl_name", "master.m3u8", "-var_stream_map", "v:0,name:240p v:1,name:360p v:2,name:720p", filepath.Join(out, "%v.m3u8")}
	if hasAudio(source) {
		args = []string{"-hide_banner", "-loglevel", "error", "-i", source, "-filter_complex", filter, "-map", "[v1o]", "-map", "0:a:0", "-c:v:0", "h264", "-b:v:0", "500k", "-map", "[v2o]", "-map", "0:a:0", "-c:v:1", "h264", "-b:v:1", "900k", "-map", "[v3o]", "-map", "0:a:0", "-c:v:2", "h264", "-b:v:2", "2500k", "-c:a", "aac", "-b:a", "128k", "-f", "hls", "-hls_time", "4", "-hls_playlist_type", "vod", "-hls_flags", "independent_segments", "-master_pl_name", "master.m3u8", "-var_stream_map", "v:0,a:0,name:240p v:1,a:1,name:360p v:2,a:2,name:720p", filepath.Join(out, "%v.m3u8")}
	}
	return exec.Command("ffmpeg", args...).Run()
}
func hasAudio(source string) bool {
	out, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "a:0", "-show_entries", "stream=index", "-of", "csv=p=0", source).Output()
	return err == nil && len(out) > 0
}
func poster(root, id, source string) error {
	out := filepath.Join(root, "videos", "posters", id)
	if err := os.MkdirAll(out, 0750); err != nil {
		return err
	}
	return exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-i", source, "-frames:v", "1", "-vf", "scale=1280:-2", filepath.Join(out, "poster.jpg")).Run()
}
func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
func mustEnv(k string) string {
	v := os.Getenv(k)
	if v == "" {
		log.Fatalf("%s is required", k)
	}
	return v
}

func reconcileOrphanedDurableAssets(ctx context.Context, db *pgxpool.Pool) error {
	_, err := db.Exec(ctx, `
		insert into testagram_video.video_media_cleanup_jobs(video_id,status,attempts,available_at)
		select distinct a.video_id,'pending',0,now()
		from testagram_video.video_media_assets a
		left join testagram_video.videos v on v.id=a.video_id
		where v.id is null
		   or (v.status in ('uploading','queued','failed')
		       and v.created_at < now()-interval '10 minutes'
		       and not exists (select 1 from testagram_video.video_jobs j where j.video_id=a.video_id and j.status in ('queued','running')))
		on conflict(video_id) do nothing
	`)
	return err
}

func startVideoJobHeartbeat(parent context.Context, db *pgxpool.Pool, jobID, leaseToken string) func() {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				heartbeatCtx, heartbeatCancel := context.WithTimeout(ctx, 5*time.Second)
				tag, err := db.Exec(heartbeatCtx, "update testagram_video.video_jobs set lease_until=now()+interval '15 minutes',updated_at=now() where id=$1 and lease_token=$2 and status='running'", jobID, leaseToken)
				heartbeatCancel()
				if err != nil { log.Printf("video job lease heartbeat %s: %v", jobID, err) } else if tag.RowsAffected() != 1 { log.Printf("video job lease heartbeat %s: job is no longer running", jobID) }
			}
		}
	}()
	return func() { cancel(); <-done }
}

func generatedAssetVisibility() string { return "private" }

func durableGeneratedAssetGate(durableMediaEnabled bool, kind string) error {
	if !durableMediaEnabled { return nil }
	if kind != "poster" && kind != "transcode" { return fmt.Errorf("unknown video job %s", kind) }
	return nil
}

func generatedAssetContentType(path string) (string, error) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg": return "image/jpeg", nil
	case ".m3u8": return "application/vnd.apple.mpegurl", nil
	case ".ts": return "video/mp2t", nil
	default: return "", fmt.Errorf("unsupported generated video asset extension %q", filepath.Ext(path))
	}
}

func validateGeneratedOutput(output, kind string) error {
	if kind == "poster" {
		info, err := os.Stat(filepath.Join(output, "poster.jpg"))
		if err != nil { return fmt.Errorf("poster output missing: %w", err) }
		if !info.Mode().IsRegular() || info.Size() == 0 { return errors.New("poster output is empty or not a regular file") }
		return nil
	}
	master := filepath.Join(output, "master.m3u8")
	if info, err := os.Stat(master); err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return errors.New("HLS master playlist is missing or empty")
	}
	entries, err := os.ReadDir(output); if err != nil { return err }
	playlists := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".m3u8") { continue }
		playlists++
		data, err := os.ReadFile(filepath.Join(output, entry.Name())); if err != nil { return err }
		refs := 0
		for _, raw := range strings.Split(string(data), "\n") {
			line := strings.TrimSpace(raw)
			if line == "" || strings.HasPrefix(line, "#") { continue }
			if filepath.Base(line) != line || strings.ContainsAny(line, "\\\\?%") || strings.Contains(line, "..") {
				return fmt.Errorf("unsafe HLS playlist reference %q", line)
			}
			asset := filepath.Join(output, line)
			info, err := os.Stat(asset)
			if err != nil || !info.Mode().IsRegular() || info.Size() == 0 { return fmt.Errorf("HLS playlist %s references missing asset %s", entry.Name(), line) }
			if entry.Name() == "master.m3u8" && !strings.HasSuffix(line, ".m3u8") { return fmt.Errorf("HLS master references non-playlist asset %s", line) }
			if entry.Name() != "master.m3u8" && !strings.HasSuffix(line, ".ts") { return fmt.Errorf("HLS media playlist references unsupported segment %s", line) }
			refs++
		}
		if refs == 0 { return fmt.Errorf("HLS playlist %s contains no media references", entry.Name()) }
	}
	if playlists < 2 { return errors.New("HLS output must contain a master and at least one rendition playlist") }
	return nil
}

func persistGeneratedAssets(ctx context.Context, db *pgxpool.Pool, media *videomedia.Client, registration *videomedia.RegistrationClient, root, videoID, owner, namespace, visibility, kind string) error {
	if media == nil { return nil }
	if registration == nil { return errors.New("canonical Backend media registration is required for durable video assets") }
	var output string
	if kind == "poster" { output = filepath.Join(root, "videos", "posters", videoID) } else if kind == "transcode" { output = filepath.Join(root, "videos", "hls", videoID) } else { return fmt.Errorf("unknown generated asset kind %q", kind) }
	if err := validateGeneratedOutput(output, kind); err != nil { return err }
	paths := make([]string, 0, 128)
	if err := filepath.WalkDir(output, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil { return walkErr }
		if entry.IsDir() { return nil }
		if !entry.Type().IsRegular() { return fmt.Errorf("generated asset is not a regular file: %s", path) }
		paths = append(paths, path)
		return nil
	}); err != nil { return err }
	if len(paths) == 0 { return errors.New("generated video asset directory is empty") }

	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	jobs := make(chan string)
	var wg sync.WaitGroup
	var errMu sync.Mutex
	var firstErr error
	setErr := func(err error) {
		errMu.Lock()
		if firstErr == nil { firstErr = err; cancel() }
		errMu.Unlock()
	}
	workers := 8
	if len(paths) < workers { workers = len(paths) }
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for path := range jobs {
				if workCtx.Err() != nil { return }
				if err := persistGeneratedAsset(workCtx, db, media, registration, output, videoID, owner, namespace, visibility, kind, path); err != nil {
					setErr(err)
					return
				}
			}
		}()
	}
send:
	for _, path := range paths {
		select {
		case jobs <- path:
		case <-workCtx.Done():
			break send
		}
	}
	close(jobs)
	wg.Wait()
	if firstErr != nil { return firstErr }
	if err := ctx.Err(); err != nil { return err }
	return nil
}

func persistGeneratedAsset(ctx context.Context, db *pgxpool.Pool, media *videomedia.Client, registration *videomedia.RegistrationClient, output, videoID, owner, namespace, visibility, kind, path string) error {
	contentType, err := generatedAssetContentType(path)
	if err != nil { return err }
	f, err := os.Open(path)
	if err != nil { return err }
	h := sha256.New()
	info, statErr := f.Stat()
	if statErr != nil { f.Close(); return statErr }
	if _, err = io.Copy(h, f); err != nil { f.Close(); return err }
	if err = f.Close(); err != nil { return err }
	digest := hex.EncodeToString(h.Sum(nil))
	rel, err := filepath.Rel(output, path)
	if err != nil { return err }
	role := "hls:" + filepath.ToSlash(rel)
	if kind == "poster" { role = "poster" }
	keyHash := sha256.Sum256([]byte(videoID + "\x00" + role))
	key := fmt.Sprintf("users/%s/%x", owner, keyHash[:16])
	state, statusErr := media.Status(ctx, owner, namespace, key)
	if statusErr == nil && state.Status != "deleted" && state.Status != "delete_pending" {
		if state.SizeBytes != info.Size() { return fmt.Errorf("generated asset size collision for %s", role) }
		if state.Status == "protected" {
			if state.SHA256 != digest { return fmt.Errorf("protected generated asset content changed for %s", role) }
		} else if err := media.WaitProtected(ctx, owner, namespace, key, info.Size(), digest); err != nil { return err }
	} else {
		if statusErr != nil && !strings.Contains(statusErr.Error(), "HTTP 404") { return statusErr }
		f, err = os.Open(path)
		if err != nil { return err }
		_, uploadErr := media.Upload(ctx, owner, namespace, key, contentType, f, info.Size())
		closeErr := f.Close()
		if uploadErr != nil { return uploadErr }
		if closeErr != nil { return closeErr }
	}
	_, err = db.Exec(ctx, `insert into testagram_video.video_media_assets(video_id,owner_id,namespace,role,object_key,content_type,size_bytes,sha256)
		values($1,$2,$3,$4,$5,$6,$7,$8) on conflict(video_id,role,object_key) do nothing`, videoID, owner, namespace, role, key, contentType, info.Size(), digest)
	if err != nil { return fmt.Errorf("record protected generated asset %s: %w", role, err) }
	if err := registration.Register(ctx, videomedia.RegistrationAsset{OwnerID:owner,Key:key,Namespace:namespace,Visibility:visibility,ContentType:contentType,SizeBytes:info.Size(),SHA256:digest}); err != nil {
		return fmt.Errorf("register generated asset %s with Backend CDN: %w", role, err)
	}
	if kind == "poster" {
		if _, err := db.Exec(ctx, "update testagram_video.videos set poster_object_key=$2,updated_at=now() where id=$1", videoID, key); err != nil { return err }
	}
	return nil
}