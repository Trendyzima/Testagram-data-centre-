package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestDecodeJSONRequiresExactlyOneBoundedObject(t *testing.T) {
	t.Run("valid object", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"key":"feed.enabled","enabled":true,"public":false,"value":true}`))
		rec := httptest.NewRecorder()
		var input flagRequest
		if !decodeJSON(rec, req, &input) || input.Key != "feed.enabled" || !input.Enabled {
			t.Fatalf("decodeJSON rejected valid object: %#v", input)
		}
	})
	t.Run("trailing object", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"key":"feed.enabled","enabled":true,"public":false,"value":true}{"extra":true}`))
		rec := httptest.NewRecorder()
		var input flagRequest
		if decodeJSON(rec, req, &input) {
			t.Fatal("decodeJSON accepted a second trailing JSON value")
		}
	})
	t.Run("unknown field", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"key":"feed.enabled","enabled":true,"public":false,"value":true,"unexpected":1}`))
		rec := httptest.NewRecorder()
		var input flagRequest
		if decodeJSON(rec, req, &input) {
			t.Fatal("decodeJSON accepted an unknown field")
		}
	})
	t.Run("oversized body", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"key":"`+strings.Repeat("x", 1<<20)+`"}`))
		rec := httptest.NewRecorder()
		var input flagRequest
		if decodeJSON(rec, req, &input) {
			t.Fatal("decodeJSON accepted a body larger than 1 MiB")
		}
	})
}

func TestPlatformAuthorizationFailsClosed(t *testing.T) {
	server := &server{internal: "0123456789abcdef0123456789abcdef"}
	for _, tc := range []struct {
		name  string
		token string
		want  bool
	}{
		{name: "missing", want: false},
		{name: "wrong", token: "wrong-token", want: false},
		{name: "correct", token: "0123456789abcdef0123456789abcdef", want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/v1/config/set", nil)
			req.Header.Set("X-Testagram-API-Version", "1")
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			rec := httptest.NewRecorder()
			if got := server.authorize(rec, req); got != tc.want {
				t.Fatalf("authorize() = %v, want %v", got, tc.want)
			}
		})
	}
}


func TestPlatformMethodGuards(t *testing.T) {
	cases := []struct {
		name string
		handler http.HandlerFunc
		method string
		path string
		allow string
	}{
		{"config set", (&server{}).configSet, http.MethodGet, "/v1/config/set", http.MethodPost},
		{"events", (&server{}).events, http.MethodGet, "/v1/events", http.MethodPost},
		{"audit", (&server{}).audit, http.MethodGet, "/v1/audit", http.MethodPost},
		{"public config", (&server{}).publicConfig, http.MethodPost, "/v1/config/key", http.MethodGet},
		{"health", (&server{}).health, http.MethodPost, "/healthz", http.MethodGet},
		{"ready", (&server{}).readyz, http.MethodPost, "/readyz", http.MethodGet},
		{"metrics", (&server{}).metrics, http.MethodPost, "/metrics", http.MethodGet},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			rec := httptest.NewRecorder()
			tc.handler(rec, req)
			if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != tc.allow {
				t.Fatalf("got status=%d Allow=%q", rec.Code, rec.Header().Get("Allow"))
			}
		})
	}
}

func TestJSONObjectValidation(t *testing.T) {
	for _, tc := range []struct { raw string; want bool }{
		{ `{"ok":true}`, true },
		{ `[]`, false },
		{ `null`, false },
		{ `"text"`, false },
		{ "", false },
		{ `{`, false },
	} {
		if got := validJSONObject([]byte(tc.raw)); got != tc.want {
			t.Errorf("validJSONObject(%q)=%v, want %v", tc.raw, got, tc.want)
		}
	}
}

func TestPlatformUUIDValidation(t *testing.T) {
	for _, tc := range []struct {
		value string
		want bool
	}{
		{"550e8400-e29b-41d4-a716-446655440000", true},
		{"550E8400-E29B-41D4-A716-446655440000", true},
		{"not-a-uuid", false},
		{"550e8400e29b41d4a716446655440000", false},
		{"550e8400-e29b-41d4-a716-44665544000g", false},
	} {
		if got := validUUID(tc.value); got != tc.want {
			t.Errorf("validUUID(%q) = %v, want %v", tc.value, got, tc.want)
		}
	}
}

func TestPlatformIdempotencyKeyValidation(t *testing.T) {
	for _, tc := range []struct {
		key string
		want bool
	}{
		{"review:550e8400-e29b-41d4-a716-446655440001", true},
		{"request-0123456789abcdef", true},
		{"", false},
		{"contains space", false},
		{strings.Repeat("x", 161), false},
	} {
		if got := validIdempotencyKey(tc.key); got != tc.want {
			t.Errorf("validIdempotencyKey(%q) = %v, want %v", tc.key, got, tc.want)
		}
	}
}

func TestInternalTokenStrength(t *testing.T) {
	for _, tc := range []struct { token string; want bool }{
		{"0123456789abcdef0123456789abcdef", true},
		{"short", false},
		{" 0123456789abcdef0123456789abcdef", false},
		{"0123456789abcdef0123456789abc def", false},
	} {
		if got := validInternalToken(tc.token); got != tc.want {
			t.Errorf("validInternalToken(%q)=%v, want %v", tc.token, got, tc.want)
		}
	}
}


func TestPlatformRejectsNonObjectEventAndAuditPayloads(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef"
	s := &server{internal: token}
	cases := []struct {
		name string
		handler http.HandlerFunc
		path string
		body string
	}{
		{"event properties array", s.events, "/v1/events", `{"event_name":"test","properties":[]}`},
		{"event properties null", s.events, "/v1/events", `{"event_name":"test","properties":null}`},
		{"event invalid user UUID", s.events, "/v1/events", `{"idempotency_key":"event-uuid-test","event_name":"test","user_id":"not-a-uuid","properties":{}}`},
		{"audit invalid actor UUID", s.audit, "/v1/audit", `{"actor_id":"not-a-uuid","action":"create","resource_type":"post","resource_id":"p1","metadata":{}}`},
		{"audit metadata array", s.audit, "/v1/audit", `{"action":"create","resource_type":"post","resource_id":"p1","metadata":[]}`},
		{"audit blank resource", s.audit, "/v1/audit", `{"action":"create","resource_type":"post","resource_id":" ","metadata":{}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("X-Testagram-API-Version", "1")
			rec := httptest.NewRecorder()
			tc.handler(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("got status=%d body=%s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestPlatformAuthorizationRequiresVersionOne(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef"
	s := &server{internal: token}
	for _, tc := range []struct {
		name, version string
		want bool
	}{
		{name: "missing"},
		{name: "unsupported", version: "2"},
		{name: "correct", version: "1", want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/v1/events", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			if tc.version != "" {
				req.Header.Set("X-Testagram-API-Version", tc.version)
			}
			rec := httptest.NewRecorder()
			if got := s.authorize(rec, req); got != tc.want {
				t.Fatalf("authorize() = %v, want %v (status=%d)", got, tc.want, rec.Code)
			}
			if !tc.want && rec.Code != http.StatusBadRequest {
				t.Fatalf("unsupported version status=%d, want 400", rec.Code)
			}
		})
	}
}

func TestPlatformAuthorizationRequiresBearerScheme(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef"
	s := &server{internal: token}
	for _, header := range []string{token, "Basic " + token, "Bearer " + token + " extra"} {
		req := httptest.NewRequest(http.MethodPost, "/v1/events", nil)
		req.Header.Set("X-Testagram-API-Version", "1")
		req.Header.Set("Authorization", header)
		rec := httptest.NewRecorder()
		if s.authorize(rec, req) {
			t.Errorf("authorize accepted malformed Authorization header %q", header)
		}
	}
}

func TestPlatformKeyValidation(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  bool
	}{
		{"feed.enabled", true},
		{"notification:push", true},
		{"", false},
		{"bad key", false},
		{strings.Repeat("x", 161), false},
	} {
		if got := validKey(tc.value); got != tc.want {
			t.Errorf("validKey(%q) = %v, want %v", tc.value, got, tc.want)
		}
	}
}


func TestPlatformDatabaseWritesAndPublicConfigRead(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TEST_PLATFORM_DATABASE_URL"))
	if dsn == "" {
		t.Skip("TEST_PLATFORM_DATABASE_URL is not configured; PostgreSQL acceptance runs in VPS CI")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("open platform integration database: %v", err)
	}
	defer db.Close()
	if err := db.Ping(ctx); err != nil {
		t.Fatalf("ping platform integration database: %v", err)
	}

	const token = "platform-db-integration-token-0123456789"
	s := &server{db: db, internal: token}
	runID := fmt.Sprintf("%d", time.Now().UTC().UnixNano())
	flagKey := "ci.platform." + runID
	eventName := "ci.platform.integration." + runID
	resourceID := "platform-integration-" + runID
	value := json.RawMessage(`{"run_id":"` + runID + `","enabled":true}`)
	properties := json.RawMessage(`{"run_id":"` + runID + `","source":"integration-test"}`)
	metadata := json.RawMessage(`{"run_id":"` + runID + `","source":"integration-test"}`)

	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		_, _ = db.Exec(cleanupCtx, "DELETE FROM testagram_platform.audit_events WHERE resource_id=$1", resourceID)
		_, _ = db.Exec(cleanupCtx, "DELETE FROM testagram_platform.events WHERE event_name=$1", eventName)
		_, _ = db.Exec(cleanupCtx, "DELETE FROM testagram_platform.feature_flags WHERE key=$1", flagKey)
	}()

	request := func(handler http.HandlerFunc, method, path string, body []byte) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(string(body)))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-Testagram-API-Version", "1")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler(rec, req)
		return rec
	}

	flagBody, err := json.Marshal(flagRequest{
		Key: flagKey, Enabled: true, Public: true, Value: value,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec := request(s.configSet, http.MethodPost, "/v1/config/set", flagBody); rec.Code != http.StatusNoContent {
		t.Fatalf("config write status=%d body=%s, want 204", rec.Code, rec.Body.String())
	}

	configRec := httptest.NewRecorder()
	s.publicConfig(configRec, httptest.NewRequest(http.MethodGet, "/v1/config/"+flagKey, nil))
	if configRec.Code != http.StatusOK {
		t.Fatalf("public config status=%d body=%s, want 200", configRec.Code, configRec.Body.String())
	}
	var storedValue map[string]any
	if err := json.Unmarshal(configRec.Body.Bytes(), &storedValue); err != nil {
		t.Fatalf("decode public config response: %v", err)
	}
	if storedValue["run_id"] != runID || storedValue["enabled"] != true {
		t.Fatalf("public config returned unexpected value: %#v", storedValue)
	}

	eventBody, err := json.Marshal(eventRequest{
		IdempotencyKey: "platform-event:" + runID, EventName: eventName, SessionHash: "integration-session-hash", Properties: properties,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec := request(s.events, http.MethodPost, "/v1/events", eventBody); rec.Code != http.StatusNoContent {
		t.Fatalf("event write status=%d body=%s, want 204", rec.Code, rec.Body.String())
	}
	// A retry with the same stable key and payload is acknowledged without
	// creating a duplicate event.
	if rec := request(s.events, http.MethodPost, "/v1/events", eventBody); rec.Code != http.StatusNoContent {
		t.Fatalf("idempotent event retry status=%d body=%s, want 204", rec.Code, rec.Body.String())
	}
	// JSON key order and insignificant whitespace do not change logical identity.
	reformattedRetry, err := json.Marshal(eventRequest{
		IdempotencyKey: "platform-event:" + runID,
		EventName: eventName,
		SessionHash: "integration-session-hash",
		Properties: json.RawMessage(`{ "source": "integration-test", "run_id": "` + runID + `" }`),
	})
	if err != nil { t.Fatal(err) }
	if rec := request(s.events, http.MethodPost, "/v1/events", reformattedRetry); rec.Code != http.StatusNoContent {
		t.Fatalf("semantically identical event retry status=%d body=%s, want 204", rec.Code, rec.Body.String())
	}
	conflictingEvent := eventRequest{
		IdempotencyKey: "platform-event:" + runID,
		EventName: eventName,
		SessionHash: "integration-session-hash",
		Properties: json.RawMessage(`{"run_id":"` + runID + `","source":"different-payload"}`),
	}
	conflictBody, err := json.Marshal(conflictingEvent)
	if err != nil { t.Fatal(err) }
	if rec := request(s.events, http.MethodPost, "/v1/events", conflictBody); rec.Code != http.StatusConflict {
		t.Fatalf("reused idempotency key with different payload status=%d body=%s, want 409", rec.Code, rec.Body.String())
	}

	auditBody, err := json.Marshal(auditRequest{
		Action: "integration.write", ResourceType: "platform-test",
		ResourceID: resourceID, Metadata: metadata,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec := request(s.audit, http.MethodPost, "/v1/audit", auditBody); rec.Code != http.StatusNoContent {
		t.Fatalf("audit write status=%d body=%s, want 204", rec.Code, rec.Body.String())
	}

	var eventCount, auditCount int
	if err := db.QueryRow(ctx, "SELECT count(*) FROM testagram_platform.events WHERE event_name=$1 AND properties->>'run_id'=$2", eventName, runID).Scan(&eventCount); err != nil {
		t.Fatalf("read persisted platform event: %v", err)
	}
	if err := db.QueryRow(ctx, "SELECT count(*) FROM testagram_platform.audit_events WHERE resource_id=$1 AND metadata->>'run_id'=$2", resourceID, runID).Scan(&auditCount); err != nil {
		t.Fatalf("read persisted platform audit: %v", err)
	}
	if eventCount != 1 || auditCount != 1 {
		t.Fatalf("persisted event/audit counts = %d/%d, want 1/1", eventCount, auditCount)
	}
}

func TestPlatformDatabaseOutageReturnsServiceUnavailable(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TEST_PLATFORM_DATABASE_URL"))
	if dsn == "" {
		t.Skip("TEST_PLATFORM_DATABASE_URL is not configured; PostgreSQL acceptance runs in VPS CI")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("open platform outage database pool: %v", err)
	}
	db.Close()

	s := &server{db: db, internal: "platform-db-outage-token-0123456789"}
	cases := []struct {
		name    string
		handler http.HandlerFunc
		path    string
		body    string
	}{
		{"config", s.configSet, "/v1/config/set", `{"key":"ci.outage","enabled":true,"public":false,"value":true}`},
		{"event", s.events, "/v1/events", `{"idempotency_key":"ci-outage-event","event_name":"ci.outage","properties":{}}`},
		{"audit", s.audit, "/v1/audit", `{"action":"ci.outage","resource_type":"test","resource_id":"ci-outage","metadata":{}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
			req.Header.Set("Authorization", "Bearer platform-db-outage-token-0123456789")
			req.Header.Set("X-Testagram-API-Version", "1")
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			tc.handler(rec, req)
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("status=%d body=%s, want 503", rec.Code, rec.Body.String())
			}
		})
	}
}
