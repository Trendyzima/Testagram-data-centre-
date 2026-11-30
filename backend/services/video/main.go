package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/Trendyzima/Testagram-data-centre-/internal/videomedia"
)

type server struct {
	db                *pgxpool.Pool
	media             *videomedia.Client
	registration      *videomedia.RegistrationClient
	mediaDir          string
	publicCDNBaseURL  string
	authJWTSecret     []byte
	signKey           []byte
	uploadSlots       chan struct{}
	accountQuotaBytes int64
	minFreeBytes      int64
}
type channelInput struct {
	Handle      string `json:"handle"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

func main() {
	db, err := pgxpool.New(context.Background(), mustEnv("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	mediaDir := env("VIDEO_MEDIA_ROOT", "/media")
	accountQuotaBytes, err := positiveLimitEnv("VIDEO_ACCOUNT_QUOTA_BYTES", 20<<30)
	if err != nil {
		log.Fatal(err)
	}
	minFreeBytes, err := nonnegativeLimitEnv("VIDEO_MIN_FREE_BYTES", 2<<30)
	if err != nil {
		log.Fatal(err)
	}
	nativeAuthSecret := strings.TrimSpace(os.Getenv("TESTAGRAM_AUTH_JWT_SECRET"))
	if len(nativeAuthSecret) < 32 {
		log.Fatal("TESTAGRAM_AUTH_JWT_SECRET must contain at least 32 characters")
	}
	var mediaClient *videomedia.Client
	var registrationClient *videomedia.RegistrationClient
	if enabled, err := strconv.ParseBool(env("VIDEO_DURABLE_MEDIA_ENABLED", "false")); err != nil { log.Fatal("VIDEO_DURABLE_MEDIA_ENABLED must be true or false") } else if enabled {
		mediaClient, err = videomedia.New(mustEnv("VIDEO_MEDIA_API_URL"), mustEnv("VIDEO_MEDIA_INTERNAL_TOKEN"), nil)
		if err != nil { log.Fatal(err) }
		registrationClient, err = videomedia.NewRegistration(mustEnv("VIDEO_MEDIA_REGISTRATION_URL"), mustEnv("VIDEO_MEDIA_REGISTRATION_TOKEN"), nil)
		if err != nil { log.Fatal(err) }
	}
	publicCDNBaseURL := strings.TrimRight(strings.TrimSpace(os.Getenv("VIDEO_PUBLIC_CDN_BASE_URL")), "/")
	if mediaClient != nil && !strings.HasPrefix(publicCDNBaseURL, "https://") {
		log.Fatal("VIDEO_PUBLIC_CDN_BASE_URL must be an HTTPS origin when durable video media is enabled")
	}
	s := &server{
		db: db, media: mediaClient, registration: registrationClient, mediaDir: mediaDir, publicCDNBaseURL: publicCDNBaseURL,
		authJWTSecret: []byte(nativeAuthSecret),
		signKey: []byte(mustEnv("VIDEO_SIGNING_SECRET")), uploadSlots: make(chan struct{}, 2),
		accountQuotaBytes: accountQuotaBytes, minFreeBytes: minFreeBytes,
	}
	if len(s.signKey) < 32 {
		log.Fatal("VIDEO_SIGNING_SECRET must be at least 32 bytes")
	}
	if err := os.MkdirAll(mediaDir, 0750); err != nil {
		log.Fatal(err)
	}
	srv := &http.Server{Addr: env("VIDEO_ADDR", ":8790"), Handler: securityHeaders(s.routes()), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 2 * time.Hour, WriteTimeout: 2 * time.Hour, IdleTimeout: 120 * time.Second}
	log.Fatal(srv.ListenAndServe())
}

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", s.health)
	mux.HandleFunc("/readyz", s.ready)
	mux.HandleFunc("/v1/channels", s.channels)
	mux.HandleFunc("/v1/channels/", s.channelRoute)
	mux.HandleFunc("/v1/subscriptions", s.subscriptions)
	mux.HandleFunc("/v1/feed", s.feed)
	mux.HandleFunc("/v1/videos", s.videos)
	mux.HandleFunc("/v1/videos/", s.videoRoute)
	return mux
}

func (s *server) health(w http.ResponseWriter, r *http.Request) {
	jsonOut(w, 200, map[string]any{"ok": true, "service": "video"})
}
func (s *server) ready(w http.ResponseWriter, r *http.Request) {
	if err := s.db.Ping(r.Context()); err != nil {
		http.Error(w, "database unavailable", 503)
		return
	}
	if s.media != nil {
		if err := s.media.Ready(r.Context()); err != nil { http.Error(w, "durable media unavailable", 503); return }
		if s.publicCDNBaseURL == "" || s.registration == nil { http.Error(w, "public CDN registration unavailable", 503); return }
		if err := s.registration.Ready(r.Context()); err != nil { http.Error(w, "Backend CDN registration unavailable", 503); return }
	}
	jsonOut(w, 200, map[string]any{"ready": true})
}

func (s *server) channels(w http.ResponseWriter, r *http.Request) {
	user, ok := s.user(r)
	if !ok {
		http.Error(w, "unauthorized", 401)
		return
	}
	if r.Method == http.MethodGet {
		rows, err := s.db.Query(r.Context(), `select id::text,handle,name,description,subscriber_count,video_count,created_at,updated_at
			from testagram_video.channels where owner_id=$1 order by created_at desc,id desc limit 50`, user)
		if err != nil {
			http.Error(w, "channel list failed", 500)
			return
		}
		defer rows.Close()
		type channel struct {
			ID string `json:"id"`
			Handle string `json:"handle"`
			Name string `json:"name"`
			Description string `json:"description"`
			Subscribers int64 `json:"subscriber_count"`
			Videos int64 `json:"video_count"`
			CreatedAt time.Time `json:"created_at"`
			UpdatedAt time.Time `json:"updated_at"`
		}
		items := make([]channel, 0)
		for rows.Next() {
			var item channel
			if err := rows.Scan(&item.ID, &item.Handle, &item.Name, &item.Description, &item.Subscribers, &item.Videos, &item.CreatedAt, &item.UpdatedAt); err != nil {
				http.Error(w, "channel list failed", 500)
				return
			}
			items = append(items, item)
		}
		if err := rows.Err(); err != nil {
			http.Error(w, "channel list failed", 500)
			return
		}
		jsonOut(w, 200, map[string]any{"items": items})
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", 405)
		return
	}
	var in channelInput
	if json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in) != nil || !validHandle(in.Handle) || strings.TrimSpace(in.Name) == "" || len(in.Name) > 120 || len(in.Description) > 2000 {
		http.Error(w, "invalid channel", 400)
		return
	}
	var id string
	err := s.db.QueryRow(r.Context(), "insert into testagram_video.channels(owner_id,handle,name,description) values($1,$2,$3,$4) returning id", user, strings.ToLower(in.Handle), strings.TrimSpace(in.Name), strings.TrimSpace(in.Description)).Scan(&id)
	if err != nil {
		http.Error(w, "channel creation failed", 409)
		return
	}
	jsonOut(w, 201, map[string]string{"id": id})
}
func (s *server) subscriptions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := s.user(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	rows, err := s.db.Query(r.Context(), `select channel_id::text from testagram_video.subscriptions where user_id=$1 order by created_at desc,channel_id desc limit 5000`, user)
	if err != nil {
		http.Error(w, "subscriptions temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	defer rows.Close()
	items := make([]map[string]string, 0)
	for rows.Next() {
		var channelID string
		if err := rows.Scan(&channelID); err != nil {
			http.Error(w, "subscriptions temporarily unavailable", http.StatusServiceUnavailable)
			return
		}
		items = append(items, map[string]string{"channel_id": channelID})
	}
	if err := rows.Err(); err != nil {
		http.Error(w, "subscriptions temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	jsonOut(w, http.StatusOK, map[string]any{"items": items})
}

func (s *server) publicChannel(w http.ResponseWriter, r *http.Request, channelID string) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	channelID = strings.TrimSpace(channelID)
	if !validVideoUUID(channelID) {
		http.Error(w, "invalid channel ID", http.StatusBadRequest)
		return
	}
	type channel struct {
		ID string `json:"id"`
		Handle string `json:"handle"`
		Name string `json:"name"`
		Description string `json:"description"`
		Subscribers int64 `json:"subscriber_count"`
		VideoCount int64 `json:"video_count"`
		Videos []map[string]any `json:"videos"`
	}
	var result channel
	err := s.db.QueryRow(r.Context(), `
		select c.id::text,c.handle,c.name,c.description,c.subscriber_count,
		       (select count(*) from testagram_video.videos v where v.channel_id=c.id and v.visibility='public' and v.status='ready')
		from testagram_video.channels c where c.id=$1
	`, channelID).Scan(&result.ID, &result.Handle, &result.Name, &result.Description, &result.Subscribers, &result.VideoCount)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "channel temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	rows, err := s.db.Query(r.Context(), `
		select id::text,title,description,duration_ms,width,height,view_count,like_count,comment_count,published_at
		from testagram_video.videos
		where channel_id=$1 and visibility='public' and status='ready'
		order by published_at desc nulls last,created_at desc
		limit 50
	`, channelID)
	if err != nil {
		http.Error(w, "channel videos temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	defer rows.Close()
	result.Videos = make([]map[string]any, 0, 50)
	for rows.Next() {
		var id, title, description string
		var durationMS, views, likes, comments int64
		var width, height int
		var publishedAt *time.Time
		if err := rows.Scan(&id, &title, &description, &durationMS, &width, &height, &views, &likes, &comments, &publishedAt); err != nil {
			http.Error(w, "channel videos temporarily unavailable", http.StatusServiceUnavailable)
			return
		}
		result.Videos = append(result.Videos, map[string]any{
			"id": id, "channel_id": result.ID, "channel_name": result.Name,
			"channel_handle": result.Handle, "subscriber_count": result.Subscribers,
			"title": title, "description": description, "duration_ms": durationMS,
			"width": width, "height": height, "views": views, "likes": likes, "comments": comments,
			"published_at": publishedAt, "poster_url": "/api/video/uploads/" + id + "/poster",
		})
	}
	if err := rows.Err(); err != nil {
		http.Error(w, "channel videos temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	jsonOut(w, http.StatusOK, result)
}

func (s *server) channelRoute(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimPrefix(r.URL.Path, "/v1/channels/")
	parts := strings.Split(strings.Trim(p, "/"), "/")
	if len(parts) == 1 && parts[0] != "" {
		s.publicChannel(w, r, parts[0])
		return
	}
	if len(parts) != 2 || parts[1] != "subscribe" {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if r.Method != http.MethodPost && r.Method != http.MethodDelete {
		w.Header().Set("Allow", "POST, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	channelID := strings.TrimSpace(parts[0])
	if !validVideoUUID(channelID) {
		http.Error(w, "invalid channel ID", http.StatusBadRequest)
		return
	}
	user, ok := s.user(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	// Keep the subscription edge and its denormalized count in one transaction.
	// Repeated requests are idempotent: the unique edge is not duplicated and
	// the count is recomputed from canonical subscription rows before commit.
	tx, err := s.db.BeginTx(r.Context(), pgx.TxOptions{})
	if err != nil {
		http.Error(w, "subscribe temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	defer tx.Rollback(context.Background())
	var ownerID string
	if err := tx.QueryRow(r.Context(), "select owner_id from testagram_video.channels where id=$1 for update", channelID).Scan(&ownerID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "subscribe temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	if r.Method == http.MethodPost {
		if !canSubscribeToVideoChannel(ownerID, user) {
			http.Error(w, "creators cannot subscribe to their own channel", http.StatusConflict)
			return
		}
		if _, err := tx.Exec(r.Context(), `insert into testagram_video.subscriptions(channel_id,user_id) values($1,$2) on conflict do nothing`, channelID, user); err != nil {
			http.Error(w, "subscription temporarily unavailable", http.StatusServiceUnavailable)
			return
		}
	} else {
		if _, err := tx.Exec(r.Context(), `delete from testagram_video.subscriptions where channel_id=$1 and user_id=$2`, channelID, user); err != nil {
			http.Error(w, "subscription temporarily unavailable", http.StatusServiceUnavailable)
			return
		}
	}
	if _, err := tx.Exec(r.Context(), `update testagram_video.channels set subscriber_count=(select count(*) from testagram_video.subscriptions where channel_id=$1),updated_at=now() where id=$1`, channelID); err != nil {
		http.Error(w, "subscribe temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		http.Error(w, "subscribe temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	jsonOut(w, http.StatusOK, map[string]bool{"subscribed": r.Method == http.MethodPost})
}
func canSubscribeToVideoChannel(channelOwnerID, subscriberID string) bool {
	return strings.TrimSpace(channelOwnerID) != "" && strings.TrimSpace(subscriberID) != "" && channelOwnerID != subscriberID
}

func validVideoUUID(value string) bool {
	if len(value) != 36 || value[8] != '-' || value[13] != '-' || value[18] != '-' || value[23] != '-' {
		return false
	}
	return len(strings.ReplaceAll(value, "-", "")) == 32 && func() bool {
		_, err := hex.DecodeString(strings.ReplaceAll(value, "-", ""))
		return err == nil
	}()
}

func (s *server) feed(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", 405)
		return
	}
	rows, err := s.db.Query(r.Context(), `
		select v.id,v.channel_id,c.name,c.handle,c.subscriber_count,v.title,v.description,v.visibility,v.status,
		       v.duration_ms,v.width,v.height,v.view_count,v.like_count,v.comment_count,v.published_at
		from testagram_video.videos v
		join testagram_video.channels c on c.id=v.channel_id
		where v.visibility='public' and v.status='ready'
		order by v.published_at desc nulls last,v.created_at desc
		limit 50
	`)
	if err != nil {
		http.Error(w, "feed failed", 500)
		return
	}
	defer rows.Close()
	type item struct {
		ID          string     `json:"id"`
		ChannelID   string     `json:"channel_id"`
		ChannelName string     `json:"channel_name"`
		ChannelHandle string   `json:"channel_handle"`
		Subscribers int64       `json:"subscriber_count"`
		Title       string     `json:"title"`
		Description string     `json:"description"`
		Visibility  string     `json:"visibility"`
		Status      string     `json:"status"`
		DurationMS  int64      `json:"duration_ms"`
		Width       int        `json:"width"`
		Height      int        `json:"height"`
		Views       int64      `json:"views"`
		Likes       int64      `json:"likes"`
		Comments    int64      `json:"comments"`
		PublishedAt *time.Time `json:"published_at"`
		PosterURL string `json:"poster_url"`
	}
	out := make([]item, 0, 50)
	for rows.Next() {
		var v item
		if err := rows.Scan(&v.ID, &v.ChannelID, &v.ChannelName, &v.ChannelHandle, &v.Subscribers, &v.Title, &v.Description, &v.Visibility, &v.Status, &v.DurationMS, &v.Width, &v.Height, &v.Views, &v.Likes, &v.Comments, &v.PublishedAt); err != nil {
			http.Error(w, "feed failed", 500)
			return
		}
		v.PosterURL = "/api/video/uploads/" + v.ID + "/poster"
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		http.Error(w, "feed failed", 500)
		return
	}
	jsonOut(w, 200, out)
}
func (s *server) publicVideoReady(ctx context.Context, id string) bool {
	var ready bool
	err := s.db.QueryRow(ctx, `select exists(select 1 from testagram_video.videos where id=$1 and status='ready' and visibility <> 'private')`, id).Scan(&ready)
	return err == nil && ready
}
func (s *server) comments(w http.ResponseWriter, r *http.Request, id string) {
	if _, ok := s.user(r); !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if !s.publicVideoReady(r.Context(), id) {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodGet {
		rows, err := s.db.Query(r.Context(), `select id,user_id,body,created_at from testagram_video.comments where video_id=$1 order by created_at desc limit 100`, id)
		if err != nil {
			http.Error(w, "comments failed", 500)
			return
		}
		defer rows.Close()
		type comment struct {
			ID        string    `json:"id"`
			UserID    string    `json:"user_id"`
			Body      string    `json:"body"`
			CreatedAt time.Time `json:"created_at"`
		}
		out := make([]comment, 0, 100)
		for rows.Next() {
			var x comment
			if err := rows.Scan(&x.ID, &x.UserID, &x.Body, &x.CreatedAt); err != nil {
				http.Error(w, "comments failed", 500)
				return
			}
			out = append(out, x)
		}
		if err := rows.Err(); err != nil {
			http.Error(w, "comments failed", 500)
			return
		}
		jsonOut(w, 200, out)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", 405)
		return
	}
	user, ok := s.user(r)
	if !ok {
		http.Error(w, "unauthorized", 401)
		return
	}
	var in struct {
		Body string `json:"body"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in) != nil || strings.TrimSpace(in.Body) == "" || len(in.Body) > 4000 {
		http.Error(w, "invalid comment", 400)
		return
	}
	// Persist the comment and its aggregate counter in one statement so a
	// transient counter failure cannot leave the feed permanently inconsistent.
	_, err := s.db.Exec(r.Context(), `
		with inserted as (
			insert into testagram_video.comments(video_id,user_id,body)
			values($1,$2,$3)
			returning 1
		),
		updated as (
			update testagram_video.videos
			set comment_count=comment_count+1
			where id=$1 and exists(select 1 from inserted)
			returning 1
		)
		select exists(select 1 from inserted)
	`, id, user, strings.TrimSpace(in.Body))
	if err != nil {
		http.Error(w, "comment failed", http.StatusInternalServerError)
		return
	}
	jsonOut(w, 201, map[string]bool{"created": true})
}
func (s *server) videos(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		user, ok := s.user(r)
		if !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		rows, err := s.db.Query(r.Context(), `
			select v.id::text,v.channel_id::text,c.handle,c.name,v.title,v.description,
			       v.visibility,v.status,v.duration_ms,v.width,v.height,v.view_count,
			       v.like_count,v.comment_count,v.created_at,v.updated_at,v.published_at
			from testagram_video.videos v
			join testagram_video.channels c on c.id=v.channel_id
			where v.owner_id=$1
			order by v.created_at desc,v.id desc
			limit 100
		`, user)
		if err != nil {
			http.Error(w, "creator video list failed", http.StatusInternalServerError)
			return
		}
		defer rows.Close()
		type creatorVideo struct {
			ID string `json:"id"`
			ChannelID string `json:"channel_id"`
			ChannelHandle string `json:"channel_handle"`
			ChannelName string `json:"channel_name"`
			Title string `json:"title"`
			Description string `json:"description"`
			Visibility string `json:"visibility"`
			Status string `json:"status"`
			DurationMS int64 `json:"duration_ms"`
			Width int `json:"width"`
			Height int `json:"height"`
			Views int64 `json:"views"`
			Likes int64 `json:"likes"`
			Comments int64 `json:"comments"`
			CreatedAt time.Time `json:"created_at"`
			UpdatedAt time.Time `json:"updated_at"`
			PublishedAt *time.Time `json:"published_at"`
		}
		items := make([]creatorVideo, 0, 100)
		for rows.Next() {
			var item creatorVideo
			if err := rows.Scan(&item.ID,&item.ChannelID,&item.ChannelHandle,&item.ChannelName,
				&item.Title,&item.Description,&item.Visibility,&item.Status,&item.DurationMS,
				&item.Width,&item.Height,&item.Views,&item.Likes,&item.Comments,
				&item.CreatedAt,&item.UpdatedAt,&item.PublishedAt); err != nil {
				http.Error(w, "creator video list failed", http.StatusInternalServerError)
				return
			}
			items = append(items, item)
		}
		if err := rows.Err(); err != nil {
			http.Error(w, "creator video list failed", http.StatusInternalServerError)
			return
		}
		jsonOut(w, http.StatusOK, map[string]any{"items": items})
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := s.user(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	select {
	case s.uploadSlots <- struct{}{}:
		defer func() { <-s.uploadSlots }()
	default:
		http.Error(w, "upload capacity reached", http.StatusTooManyRequests)
		return
	}
	if err := ensureFreeDisk(s.mediaDir, s.minFreeBytes); err != nil {
		http.Error(w, "storage temporarily unavailable", http.StatusInsufficientStorage)
		return
	}
	// Reserve against the authenticated account before ParseMultipartForm can spill
	// attacker-controlled body bytes to temporary disk. Chunked uploads are rejected
	// because their worst-case reservation cannot be established safely in advance.
	if r.ContentLength <= 0 {
		http.Error(w, "Content-Length is required for video uploads", http.StatusLengthRequired)
		return
	}
	if r.ContentLength > 20<<30 {
		http.Error(w, "upload exceeds 20 GiB request limit", http.StatusRequestEntityTooLarge)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 20<<30)
	reservationID, err := s.reserveUploadIntent(r.Context(), user, r.ContentLength)
	if err != nil {
		if errors.Is(err, errVideoQuotaExceeded) {
			http.Error(w, "video storage quota exceeded", http.StatusInsufficientStorage)
			return
		}
		log.Printf("reserve video upload intent: %v", err)
		http.Error(w, "upload reservation failed", 500)
		return
	}
	videoID := ""
	reservationFinalized := false
	defer func() {
		if !reservationFinalized {
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			s.failVideoUpload(cleanupCtx, reservationID, videoID, "upload interrupted or rejected")
		}
	}()
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		http.Error(w, "multipart form required or upload too large", 400)
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	channelID, title, description, visibility := r.FormValue("channel_id"), strings.TrimSpace(r.FormValue("title")), r.FormValue("description"), r.FormValue("visibility")
	if visibility == "" {
		visibility = "private"
	}
	if title == "" || len(title) > 200 || (visibility != "private" && visibility != "unlisted" && visibility != "public") {
		http.Error(w, "invalid video metadata", 400)
		return
	}
	var owner string
	if err := s.db.QueryRow(r.Context(), "select owner_id from testagram_video.channels where id=$1", channelID).Scan(&owner); err != nil || owner != user {
		http.Error(w, "channel not found", 404)
		return
	}
	file, hdr, err := r.FormFile("video")
	if err != nil {
		http.Error(w, "video file required", 400)
		return
	}
	defer file.Close()
	if hdr.Size <= 0 || hdr.Size > 20<<30 {
		http.Error(w, "video file must be between 1 byte and 20 GiB", http.StatusRequestEntityTooLarge)
		return
	}
	// The current media-provider contract issues a single presigned PUT and
	// caps ordinary media at 5 GiB. Reject larger durable originals before
	// binding a video row or consuming provider credentials; multipart support
	// is required before the 20 GiB product limit can be restored in durable mode.
	if s.media != nil && !durableVideoSizeAllowed(hdr.Size) {
		http.Error(w, "durable video uploads currently support a maximum of 5 GiB; multipart media upload support is required for larger originals", http.StatusRequestEntityTooLarge)
		return
	}
	videoID, err = s.bindVideoUpload(r.Context(), reservationID, channelID, user, title, description, visibility, hdr.Size)
	if err != nil {
		log.Printf("bind video upload reservation: %v", err)
		http.Error(w, "upload reservation failed", 500)
		return
	}
	objectKey := ""
	mediaNamespace := ""
	mediaContentType := ""
	var copied int64
	var originalSHA string
	if s.media != nil {
		contentType := strings.TrimSpace(strings.Split(hdr.Header.Get("Content-Type"), ";")[0])
		if contentType == "" || contentType == "application/octet-stream" {
			switch strings.ToLower(filepath.Ext(hdr.Filename)) {
			case ".mp4": contentType = "video/mp4"
			case ".webm": contentType = "video/webm"
			case ".mov": contentType = "video/quicktime"
			case ".mkv": contentType = "video/x-matroska"
			}
		}
		if hdr.Size > 5<<30 {
			s.failVideoUpload(r.Context(), reservationID, videoID, "durable media object exceeds provider limit")
			reservationFinalized = true
			http.Error(w, "durable video uploads are limited to 5 GiB", http.StatusRequestEntityTooLarge)
			return
		}
		if contentType != "video/mp4" && contentType != "video/webm" && contentType != "video/quicktime" && contentType != "video/x-matroska" {
			s.failVideoUpload(r.Context(), reservationID, videoID, "unsupported durable video content type")
			reservationFinalized = true
			http.Error(w, "durable video uploads support MP4, WebM, MOV and MKV", http.StatusUnsupportedMediaType)
			return
		}
		mediaNamespace, mediaContentType = videoMediaNamespace(visibility), contentType
		objectKey = "users/" + user + "/" + strings.ReplaceAll(videoID, "-", "")
		result, uploadErr := s.media.Upload(r.Context(), user, mediaNamespace, objectKey, contentType, file, hdr.Size)
		if uploadErr != nil {
			log.Printf("durable original upload %s: %v", videoID, uploadErr)
			cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
			if cleanupErr := s.media.Delete(cleanupCtx, user, user, mediaNamespace, objectKey); cleanupErr != nil { log.Printf("cleanup ambiguous durable upload %s: %v", videoID, cleanupErr) }
			cleanupCancel()
			s.failVideoUpload(r.Context(), reservationID, videoID, "durable original upload or replica verification failed")
			reservationFinalized = true
			http.Error(w, "durable media storage is unavailable", http.StatusServiceUnavailable)
			return
		}
		copied, originalSHA = result.Size, result.SHA256
	} else {
		ext := safeExt(hdr)
		dir := filepath.Join(s.mediaDir, "videos", "originals", videoID)
		if err := os.MkdirAll(dir, 0750); err != nil {
			s.failVideoUpload(r.Context(), reservationID, videoID, "storage unavailable")
			reservationFinalized = true
			http.Error(w, "storage unavailable", 500)
			return
		}
		path := filepath.Join(dir, "source"+ext)
		dst, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0640)
		if err != nil {
			s.failVideoUpload(r.Context(), reservationID, videoID, "storage unavailable")
			reservationFinalized = true
			http.Error(w, "storage unavailable", 500)
			return
		}
		copied, copyErr := io.Copy(dst, io.LimitReader(file, (20<<30)+1))
		closeErr := dst.Close()
		if copyErr != nil || closeErr != nil || copied != hdr.Size {
			_ = os.Remove(path)
			s.failVideoUpload(r.Context(), reservationID, videoID, "upload failed or size mismatch")
			reservationFinalized = true
			http.Error(w, "upload failed or size mismatch", 500)
			return
		}
		objectKey = strings.TrimPrefix(path, s.mediaDir+"/")
	}
	if err = s.completeVideoUpload(r.Context(), reservationID, videoID, objectKey, copied, originalSHA, user, mediaNamespace, mediaContentType); err != nil {
		if s.media != nil && originalSHA != "" {
			cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
			if recordErr := s.recordDurableOrphan(cleanupCtx, reservationID, videoID, user, mediaNamespace, objectKey, mediaContentType, copied, originalSHA); recordErr != nil {
				log.Printf("record orphaned durable original %s: %v", videoID, recordErr)
				_ = s.media.Delete(cleanupCtx, user, user, mediaNamespace, objectKey)
			}
			cleanupCancel()
		} else {
			_ = os.Remove(filepath.Join(s.mediaDir, objectKey))
			s.failVideoUpload(r.Context(), reservationID, videoID, "upload metadata update failed")
		}
		reservationFinalized = true
		http.Error(w, "upload metadata update failed", 500)
		return
	}
	if _, err = s.db.Exec(r.Context(), "insert into testagram_video.video_jobs(video_id,kind) values($1,'transcode'),($1,'poster')", videoID); err != nil {
		if s.media != nil {
			cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
			if cleanupErr := s.queueVideoMediaCleanup(cleanupCtx, videoID); cleanupErr != nil { log.Printf("queue durable video cleanup %s: %v", videoID, cleanupErr); _ = s.media.Delete(cleanupCtx, user, user, mediaNamespace, objectKey) }
			cleanupCancel()
		} else {
			_ = os.Remove(filepath.Join(s.mediaDir, objectKey))
			s.failVideoUpload(r.Context(), reservationID, videoID, "job creation failed")
		}
		reservationFinalized = true
		http.Error(w, "queue failed", 500)
		return
	}
	reservationFinalized = true
	jsonOut(w, 202, map[string]string{"id": videoID, "status": "queued"})
}

var errVideoQuotaExceeded = errors.New("video account quota exceeded")

func positiveLimitEnv(name string, fallback int64) (int64, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value <= 0 {
		return 0, fmt.Errorf("%s must be a positive integer", name)
	}
	return value, nil
}
func nonnegativeLimitEnv(name string, fallback int64) (int64, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value < 0 {
		return 0, fmt.Errorf("%s must be a non-negative integer", name)
	}
	return value, nil
}
func quotaAllows(used, reserved, requested, limit int64) bool {
	if used < 0 || reserved < 0 || requested <= 0 || limit <= 0 || requested > limit {
		return false
	}
	remaining := limit - requested
	return used <= remaining && reserved <= remaining-used
}
func ensureFreeDisk(root string, minimum int64) error {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(root, &stat); err != nil {
		return err
	}
	free := int64(stat.Bavail) * int64(stat.Bsize)
	if free < minimum {
		return fmt.Errorf("free disk %d bytes is below required reserve %d bytes", free, minimum)
	}
	return nil
}
func (s *server) reserveUploadIntent(ctx context.Context, ownerID string, requestBytes int64) (string, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "select pg_advisory_xact_lock(hashtextextended($1,0))", ownerID); err != nil {
		return "", err
	}
	var used, reserved int64
	if err = tx.QueryRow(ctx, "select coalesce(sum(original_size_bytes),0) from testagram_video.videos where owner_id=$1 and status <> 'failed'", ownerID).Scan(&used); err != nil {
		return "", err
	}
	if err = tx.QueryRow(ctx, "select coalesce(sum(reserved_bytes),0) from testagram_video.video_upload_reservations where owner_id=$1 and status='reserved' and expires_at>now()", ownerID).Scan(&reserved); err != nil {
		return "", err
	}
	if !quotaAllows(used, reserved, requestBytes, s.accountQuotaBytes) {
		return "", errVideoQuotaExceeded
	}
	var reservationID string
	if err = tx.QueryRow(ctx, "insert into testagram_video.video_upload_reservations(owner_id,reserved_bytes,expires_at) values($1,$2,now()+interval '24 hours') returning reservation_id", ownerID, requestBytes).Scan(&reservationID); err != nil {
		return "", err
	}
	if err = tx.Commit(ctx); err != nil {
		return "", err
	}
	return reservationID, nil
}
func (s *server) bindVideoUpload(ctx context.Context, reservationID, channelID, ownerID, title, description, visibility string, size int64) (string, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	var reservedOwner string
	var reservedBytes int64
	if err = tx.QueryRow(ctx, "select owner_id,reserved_bytes from testagram_video.video_upload_reservations where reservation_id=$1 and status='reserved' and expires_at>now() for update", reservationID).Scan(&reservedOwner, &reservedBytes); err != nil {
		return "", err
	}
	if reservedOwner != ownerID || size <= 0 || size > reservedBytes {
		return "", errors.New("upload reservation owner or size mismatch")
	}
	var id string
	if err = tx.QueryRow(ctx, "insert into testagram_video.videos(channel_id,owner_id,title,description,visibility,status) values($1,$2,$3,$4,$5,'uploading') returning id", channelID, ownerID, title, description, visibility).Scan(&id); err != nil {
		return "", err
	}
	if _, err = tx.Exec(ctx, "update testagram_video.video_upload_reservations set video_id=$2,reserved_bytes=$3,updated_at=now() where reservation_id=$1", reservationID, id, size); err != nil {
		return "", err
	}
	if err = tx.Commit(ctx); err != nil {
		return "", err
	}
	return id, nil
}
func (s *server) completeVideoUpload(ctx context.Context, reservationID, id, key string, size int64, sha, owner, namespace, contentType string) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "update testagram_video.videos set original_object_key=$2,original_size_bytes=$3,original_sha256=nullif($4,''),status='queued',updated_at=now() where id=$1", id, key, size, sha); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, "update testagram_video.video_upload_reservations set status='completed',updated_at=now() where reservation_id=$1 and video_id=$2 and status='reserved'", reservationID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errors.New("active upload reservation was not found")
	}
	if sha != "" {
		if namespace == "" || contentType == "" { return errors.New("durable media metadata is incomplete") }
		if _, err = tx.Exec(ctx, "insert into testagram_video.video_media_assets(video_id,owner_id,namespace,role,object_key,content_type,size_bytes,sha256) values($1,$2,$3,'original',$4,$5,$6,$7)", id, owner, namespace, key, contentType, size, sha); err != nil { return err }
	}
	return tx.Commit(ctx)
}
func (s *server) failVideoUpload(ctx context.Context, reservationID, id, reason string) {
	if id != "" {
		_, _ = s.db.Exec(ctx, "update testagram_video.videos set status='failed',processing_error=$2,updated_at=now() where id=$1", id, reason)
	}
	_, _ = s.db.Exec(ctx, "update testagram_video.video_upload_reservations set status='released',updated_at=now() where reservation_id=$1 and status='reserved'", reservationID)
}

func (s *server) videoRoute(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimPrefix(r.URL.Path, "/v1/videos/")
	parts := strings.Split(strings.Trim(p, "/"), "/")
	if len(parts) == 1 && r.Method == http.MethodDelete {
		s.deleteVideo(w, r, parts[0])
		return
	}
	if len(parts) < 2 {
		http.Error(w, "not found", 404)
		return
	}
	id := parts[0]
	switch parts[1] {
	case "publish":
		s.publish(w, r, id)
	case "status":
		s.videoStatus(w, r, id)
	case "view":
		s.view(w, r, id)
	case "like":
		s.like(w, r, id)
	case "comments":
		s.comments(w, r, id)
	case "manifest":
		s.manifest(w, r, id)
	case "poster":
		s.posterDelivery(w, r, id)
	case "hls":
		if len(parts) == 3 {
			s.hls(w, r, id, parts[2])
		} else {
			http.Error(w, "not found", 404)
		}
	default:
		http.Error(w, "not found", 404)
	}
}
func (s *server) deleteVideo(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodDelete {
		w.Header().Set("Allow", "DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := s.user(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	tx, err := s.db.Begin(r.Context())
	if err != nil {
		http.Error(w, "delete unavailable", http.StatusInternalServerError)
		return
	}
	defer tx.Rollback(r.Context())

	var owner, channelID, status string
	err = tx.QueryRow(r.Context(),
		"select owner_id,channel_id,status from testagram_video.videos where id=$1 for update", id,
	).Scan(&owner, &channelID, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		// DELETE is idempotent for an authenticated caller. This also lets
		// staging verify cleanup support before it creates public test media.
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err != nil {
		http.Error(w, "delete unavailable", http.StatusInternalServerError)
		return
	}
	if owner != user {
		http.NotFound(w, r)
		return
	}
	// A queued or leased worker must never race deletion of its source file.
	// Only terminally processed videos can be removed by their owner.
	if status != "ready" && status != "failed" && status != "blocked" {
		http.Error(w, "video processing is still active", http.StatusConflict)
		return
	}
	var activeJob bool
	if err := tx.QueryRow(r.Context(),
		"select exists(select 1 from testagram_video.video_jobs where video_id=$1 and status in ('queued','running'))", id,
	).Scan(&activeJob); err != nil {
		http.Error(w, "delete unavailable", http.StatusInternalServerError)
		return
	}
	if activeJob {
		http.Error(w, "video processing is still active", http.StatusConflict)
		return
	}

	// Persist cleanup intent in the same transaction as metadata deletion.
	// The outbox deliberately has no FK to videos: it must survive the row delete.
	if _, err := tx.Exec(r.Context(), `
		insert into testagram_video.video_media_cleanup_jobs(video_id)
		values($1)
		on conflict(video_id) do update set
			status=case when testagram_video.video_media_cleanup_jobs.status='done'
				then 'done' else 'pending' end,
			attempts=case when testagram_video.video_media_cleanup_jobs.status='done'
				then testagram_video.video_media_cleanup_jobs.attempts else 0 end,
			available_at=now(),lease_until=null,last_error=null,updated_at=now()
	`, id); err != nil {
		http.Error(w, "video delete unavailable", http.StatusInternalServerError)
		return
	}
	// The outbox row and product metadata deletion commit atomically.
	if _, err := tx.Exec(r.Context(), "delete from testagram_video.videos where id=$1", id); err != nil {
		http.Error(w, "video delete failed", http.StatusInternalServerError)
		return
	}
	if _, err := tx.Exec(r.Context(),
		"update testagram_video.channels set video_count=(select count(*) from testagram_video.videos where channel_id=$1),updated_at=now() where id=$1", channelID,
	); err != nil {
		http.Error(w, "video delete failed", http.StatusInternalServerError)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		http.Error(w, "video delete failed", http.StatusInternalServerError)
		return
	}

	// Media deletion is asynchronous and durable. The private worker claims
	// the committed outbox row, removes all media trees, and retries failures.
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) videoStatus(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", 405)
		return
	}
	user, ok := s.user(r)
	if !ok {
		http.Error(w, "unauthorized", 401)
		return
	}
	var title, description, visibility, status string
	var duration int64
	var createdAt, updatedAt time.Time
	err := s.db.QueryRow(r.Context(), `select title,description,visibility,status,duration_ms,created_at,updated_at
		from testagram_video.videos where id=$1 and owner_id=$2`, id, user).
		Scan(&title, &description, &visibility, &status, &duration, &createdAt, &updatedAt)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	jsonOut(w, 200, map[string]any{
		"id": id, "title": title, "description": description, "visibility": visibility,
		"status": status, "duration_ms": duration, "created_at": createdAt, "updated_at": updatedAt,
	})
}

func (s *server) publish(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", 405)
		return
	}
	user, ok := s.user(r)
	if !ok {
		http.Error(w, "unauthorized", 401)
		return
	}
	var owner, status, previousVisibility string
	var previousPublishedAt *time.Time
	if err := s.db.QueryRow(r.Context(), "select owner_id,status,visibility,published_at from testagram_video.videos where id=$1", id).Scan(&owner, &status, &previousVisibility, &previousPublishedAt); err != nil || owner != user {
		http.Error(w, "not found", 404)
		return
	}
	if status != "ready" {
		http.Error(w, "video not ready", 409)
		return
	}
	if s.media != nil {
		if s.registration == nil { http.Error(w, "CDN registration unavailable", http.StatusServiceUnavailable); return }
		rows, err := s.db.Query(r.Context(), "select owner_id::text,object_key,role from testagram_video.video_media_assets where video_id=$1 and role <> 'original' order by role", id)
		if err != nil { http.Error(w, "video media ledger unavailable", http.StatusServiceUnavailable); return }
		type asset struct { owner,key,role string }
		assets := make([]asset,0)
		for rows.Next() { var a asset; if err := rows.Scan(&a.owner,&a.key,&a.role); err != nil { rows.Close(); http.Error(w,"video media ledger unavailable",http.StatusServiceUnavailable); return }; assets=append(assets,a) }
		rowsErr := rows.Err(); rows.Close()
		if rowsErr != nil { http.Error(w,"video media ledger unavailable",http.StatusServiceUnavailable); return }
		hasPoster, hasMaster, hasRendition, hasSegment := false, false, false, false
		for _, a := range assets {
			if a.owner != owner { http.Error(w, "video media ownership mismatch", http.StatusConflict); return }
			switch {
			case a.role == "poster": hasPoster = true
			case a.role == "hls:master.m3u8": hasMaster = true
			case strings.HasPrefix(a.role, "hls:") && strings.HasSuffix(a.role, ".m3u8"): hasRendition = true
			case strings.HasPrefix(a.role, "hls:") && strings.HasSuffix(a.role, ".ts"): hasSegment = true
			}
		}
		if !hasPoster || !hasMaster || !hasRendition || !hasSegment || len(assets) < 4 || len(assets) > 10000 {
			http.Error(w, "durable video renditions are incomplete or exceed the publication limit", http.StatusConflict)
			return
		}
		keys := make([]string, 0, len(assets))
		for _, a := range assets { keys = append(keys, a.key) }
		authorization := strings.Fields(strings.TrimSpace(r.Header.Get("Authorization")))
		if len(authorization) != 2 || !strings.EqualFold(authorization[0], "Bearer") {
			http.Error(w, "authenticated creator session required", http.StatusUnauthorized)
			return
		}
		// Commit the product's public state before promoting CDN assets. If the
		// Backend bridge fails, restore the previous product visibility. This
		// ordering prevents an asset-ledger promotion from succeeding while the
		// canonical video row remains private because its later update failed.
		if _, err := s.db.Exec(r.Context(), "update testagram_video.videos set visibility='public',published_at=coalesce(published_at,now()),updated_at=now() where id=$1", id); err != nil {
			http.Error(w, "publish failed", http.StatusInternalServerError)
			return
		}
		if err := s.registration.PublishAssets(r.Context(), owner, keys, authorization[1]); err != nil {
			rollbackCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_, rollbackErr := s.db.Exec(rollbackCtx, "update testagram_video.videos set visibility=$2,published_at=$3,updated_at=now() where id=$1", id, previousVisibility, previousPublishedAt)
			cancel()
			if rollbackErr != nil {
				log.Printf("video publication rollback %s failed: %v", id, rollbackErr)
			}
			log.Printf("video CDN publication %s: %v", id, err)
			http.Error(w, "video CDN publication unavailable", http.StatusServiceUnavailable)
			return
		}
	} else {
		if _, err := s.db.Exec(r.Context(), "update testagram_video.videos set visibility='public',published_at=coalesce(published_at,now()),updated_at=now() where id=$1", id); err != nil {
			http.Error(w, "publish failed", http.StatusInternalServerError)
			return
		}
	}
	jsonOut(w, 200, map[string]string{"status": "public"})
}
func (s *server) view(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", 405)
		return
	}
	session := strings.TrimSpace(r.Header.Get("X-Playback-Session"))
	if !validVideoPlaybackSession(session) {
		http.Error(w, "invalid playback session", http.StatusBadRequest)
		return
	}
	var status, visibility string
	if err := s.db.QueryRow(r.Context(), "select status,visibility from testagram_video.videos where id=$1", id).Scan(&status, &visibility); err != nil || status != "ready" || visibility == "private" {
		http.Error(w, "not available", 404)
		return
	}
	sum := sha256.Sum256([]byte(session))
	h := hex.EncodeToString(sum[:])
	// Keep the deduplication record and aggregate counter in one statement.
	// A failed counter update must not leave a durable session row that makes
	// a retry look successful while the public view_count remains stale.
	var counted bool
	err := s.db.QueryRow(r.Context(), `
		with inserted as (
			insert into testagram_video.video_views(video_id,session_hash)
			values($1,$2)
			on conflict do nothing
			returning 1
		),
		updated as (
			update testagram_video.videos
			set view_count=view_count+1
			where id=$1 and exists(select 1 from inserted)
			returning 1
		)
		select exists(select 1 from inserted)
	`, id, h).Scan(&counted)
	if err != nil {
		http.Error(w, "view failed", http.StatusInternalServerError)
		return
	}
	jsonOut(w, http.StatusAccepted, map[string]bool{"counted": counted})
}
func (s *server) like(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", 405)
		return
	}
	user, ok := s.user(r)
	if !ok {
		http.Error(w, "unauthorized", 401)
		return
	}
	if !s.publicVideoReady(r.Context(), id) {
		http.NotFound(w, r)
		return
	}
	// Insert the unique user/video edge and increment the denormalized counter
	// atomically. Retries after a successful like must not increment twice.
	_, err := s.db.Exec(r.Context(), `
		with inserted as (
			insert into testagram_video.video_likes(video_id,user_id)
			values($1,$2)
			on conflict do nothing
			returning 1
		),
		updated as (
			update testagram_video.videos
			set like_count=like_count+1
			where id=$1 and exists(select 1 from inserted)
			returning 1
		)
		select exists(select 1 from inserted)
	`, id, user)
	if err != nil {
		http.Error(w, "like failed", http.StatusInternalServerError)
		return
	}
	jsonOut(w, 200, map[string]bool{"liked": true})
}
func (s *server) manifest(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var status, visibility string
	if err := s.db.QueryRow(r.Context(), "select status,visibility from testagram_video.videos where id=$1", id).Scan(&status, &visibility); err != nil || status != "ready" || visibility == "private" {
		http.Error(w, "not available", 404)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/v1/videos/%s/hls/master.m3u8?token=%s", id, s.sign(id, time.Now().Add(6*time.Hour))), http.StatusTemporaryRedirect)
}
func (s *server) hls(w http.ResponseWriter, r *http.Request, id, file string) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	tokens := r.URL.Query()["token"]
	if len(r.URL.Query()) != 1 || len(tokens) != 1 || !validVideoHLSFilename(file) {
		http.Error(w, "invalid HLS request", http.StatusBadRequest)
		return
	}
	token := tokens[0]
	if !s.validToken(id, token) {
		http.Error(w, "forbidden", 403)
		return
	}
	if !s.publicVideoReady(r.Context(), id) {
		http.NotFound(w, r)
		return
	}
	if s.media != nil && strings.HasSuffix(file, ".ts") {
		var objectKey string
		if err := s.db.QueryRow(r.Context(), "select object_key from testagram_video.video_media_assets where video_id=$1 and role=$2", id, "hls:"+file).Scan(&objectKey); err != nil { http.NotFound(w,r); return }
		http.Redirect(w,r,s.publicCDNBaseURL+"/v1/"+objectKey,http.StatusTemporaryRedirect)
		return
	}
	path := filepath.Join(s.mediaDir, "videos", "hls", id, file)
	if s.media != nil {
		var owner, namespace, objectKey, expectedSHA string
		var expectedSize int64
		err := s.db.QueryRow(r.Context(), `select owner_id::text,namespace,object_key,size_bytes,sha256
			from testagram_video.video_media_assets where video_id=$1 and role=$2`, id, "hls:"+file).
			Scan(&owner, &namespace, &objectKey, &expectedSize, &expectedSHA)
		if err != nil { http.NotFound(w, r); return }
		tmp, err := os.CreateTemp("", "testagram-hls-playback-*")
		if err != nil { http.Error(w, "playback temporarily unavailable", http.StatusServiceUnavailable); return }
		tmpPath := tmp.Name()
		defer os.Remove(tmpPath)
		n, digest, downloadErr := s.media.Download(r.Context(), owner, owner, namespace, objectKey, tmp)
		closeErr := tmp.Close()
		if downloadErr != nil || closeErr != nil || n != expectedSize || digest != expectedSHA {
			log.Printf("durable HLS integrity failure video=%s asset=%s bytes=%d expected=%d", id, file, n, expectedSize)
			http.Error(w, "playback asset unavailable", http.StatusServiceUnavailable)
			return
		}
		path = tmpPath
	}
	if !strings.HasSuffix(file, ".m3u8") {
		if s.media != nil && strings.HasSuffix(file, ".ts") {
			var objectKey string
			if err := s.db.QueryRow(r.Context(), "select object_key from testagram_video.video_media_assets where video_id=$1 and role=$2", id, "hls:"+file).Scan(&objectKey); err != nil { http.NotFound(w,r); return }
			http.Redirect(w,r,s.publicCDNBaseURL+"/v1/"+objectKey,http.StatusTemporaryRedirect)
			return
		}
		if strings.HasSuffix(file, ".ts") { w.Header().Set("Content-Type", "video/mp2t") }
		w.Header().Set("Cache-Control", "private, max-age=300")
		http.ServeFile(w, r, path)
		return
	}
	data, err := os.ReadFile(path)
	if err != nil { http.NotFound(w, r); return }
	lines := strings.Split(string(data), "\n")
	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") { continue }
		if s.media != nil && strings.HasSuffix(line, ".ts") {
			var objectKey string
			if err := s.db.QueryRow(r.Context(), "select object_key from testagram_video.video_media_assets where video_id=$1 and role=$2", id, "hls:"+line).Scan(&objectKey); err != nil { http.Error(w,"durable HLS segment is not registered",http.StatusServiceUnavailable); return }
			lines[i] = s.publicCDNBaseURL + "/v1/" + objectKey
		} else if !strings.Contains(line, "?token=") {
			lines[i] = line + "?token=" + token
		}
	}
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	w.Header().Set("Cache-Control", "private, no-store")
	_, _ = w.Write([]byte(strings.Join(lines, "\n")))
}

func (s *server) posterDelivery(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead { w.Header().Set("Allow","GET, HEAD"); http.Error(w,"method not allowed",http.StatusMethodNotAllowed); return }
	if !s.publicVideoReady(r.Context(),id) { http.NotFound(w,r); return }
	if s.media != nil {
		var key string
		if err := s.db.QueryRow(r.Context(), "select object_key from testagram_video.video_media_assets where video_id=$1 and role='poster'", id).Scan(&key); err != nil { http.NotFound(w,r); return }
		if s.publicCDNBaseURL == "" { http.Error(w,"poster CDN unavailable",http.StatusServiceUnavailable); return }
		http.Redirect(w,r,s.publicCDNBaseURL+"/v1/"+key,http.StatusTemporaryRedirect)
		return
	}
	path := filepath.Join(s.mediaDir,"videos","posters",id,"poster.jpg")
	w.Header().Set("Content-Type","image/jpeg")
	http.ServeFile(w,r,path)
}

func validVideoPlaybackSession(session string) bool {
	if len(session) < 8 || len(session) > 128 {
		return false
	}
	for _, c := range session {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' ||
			c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func validVideoHLSFilename(file string) bool {
	if file == "" || len(file) > 128 || strings.Contains(file, "..") {
		return false
	}
	for _, c := range file {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' ||
			c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return strings.Contains(file, ".")
}

func (s *server) user(r *http.Request) (string, bool) {
	parts := strings.Fields(strings.TrimSpace(r.Header.Get("Authorization")))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || len(parts[1]) < 8 || len(parts[1]) > 8192 {
		return "", false
	}
	return s.nativeUser(r, parts[1])
}
func (s *server) sign(id string, exp time.Time) string {
	mac := hmac.New(sha256.New, s.signKey)
	_, _ = mac.Write([]byte(id + "|" + fmt.Sprint(exp.Unix())))
	return hex.EncodeToString(mac.Sum(nil)) + "." + fmt.Sprint(exp.Unix())
}
func (s *server) validToken(id, t string) bool {
	p := strings.Split(t, ".")
	if len(p) != 2 {
		return false
	}
	var exp int64
	if _, e := fmt.Sscan(p[1], &exp); e != nil || time.Now().Unix() > exp {
		return false
	}
	mac := hmac.New(sha256.New, s.signKey)
	_, _ = mac.Write([]byte(id + "|" + p[1]))
	return hmac.Equal([]byte(hex.EncodeToString(mac.Sum(nil))), []byte(p[0]))
}
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}
func jsonOut(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func validHandle(v string) bool {
	if len(v) < 3 || len(v) > 40 {
		return false
	}
	for _, c := range v {
		if !(c == '-' || c == '_' || c == '.' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}
func safeExt(h *multipart.FileHeader) string {
	ext := strings.ToLower(filepath.Ext(h.Filename))
	switch ext {
	case ".mp4", ".mov", ".mkv", ".webm":
		return ext
	}
	return ".bin"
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

func videoMediaNamespace(visibility string) string {
	if visibility == "private" { return "media-private" }
	return "media-public"
}

func (s *server) recordDurableOrphan(ctx context.Context, reservationID, videoID, owner, namespace, key, contentType string, size int64, sha string) error {
	tx, err := s.db.Begin(ctx)
	if err != nil { return err }
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "insert into testagram_video.video_media_assets(video_id,owner_id,namespace,role,object_key,content_type,size_bytes,sha256) values($1,$2,$3,'original',$4,$5,$6,$7) on conflict(video_id,role,object_key) do nothing", videoID,owner,namespace,key,contentType,size,sha); err != nil { return err }
	if _, err = tx.Exec(ctx, "insert into testagram_video.video_media_cleanup_jobs(video_id,status,attempts,available_at) values($1,'pending',0,now()) on conflict(video_id) do update set status='pending',attempts=0,available_at=now(),lease_until=null,last_error='orphaned durable upload',updated_at=now()", videoID); err != nil { return err }
	if _, err = tx.Exec(ctx, "update testagram_video.videos set status='failed',processing_error='upload metadata update failed',updated_at=now() where id=$1",videoID); err != nil { return err }
	if _, err = tx.Exec(ctx, "update testagram_video.video_upload_reservations set status='released',updated_at=now() where reservation_id=$1 and status='reserved'",reservationID); err != nil { return err }
	return tx.Commit(ctx)
}

func (s *server) queueVideoMediaCleanup(ctx context.Context, videoID string) error {
	_, err := s.db.Exec(ctx, "insert into testagram_video.video_media_cleanup_jobs(video_id,status,attempts,available_at) values($1,'pending',0,now()) on conflict(video_id) do update set status='pending',attempts=0,available_at=now(),lease_until=null,last_error='video job enqueue failed',updated_at=now()",videoID)
	if err != nil { return err }
	_, err = s.db.Exec(ctx, "update testagram_video.videos set status='failed',processing_error='video processing queue failed',updated_at=now() where id=$1",videoID)
	return err
}

const maxDurableVideoBytes int64 = 5 << 30

func durableVideoSizeAllowed(size int64) bool {
	return size > 0 && size <= maxDurableVideoBytes
}
