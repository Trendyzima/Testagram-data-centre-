package videomedia

import (
	"context"
	"encoding/json"
	"fmt"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRegistrationClientRegistersAndRevokesCanonicalAssets(t *testing.T) {
	owner := "123e4567-e89b-12d3-a456-426614174000"
	key := "users/" + owner + "/0123456789abcdef0123456789abcdef"
	token := strings.Repeat("v", 32)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Testagram-Video-Media-Token") != token { t.Errorf("registration token missing or incorrect") }
		if r.URL.Path == "/internal/video/media-assets/readyz" && r.Method != http.MethodGet { t.Errorf("readiness method = %s, want GET",r.Method) }
		if r.URL.Path != "/internal/video/media-assets/readyz" && r.Method != http.MethodPost { t.Errorf("method = %s, want POST", r.Method) }
		w.Header().Set("Content-Type","application/json")
		switch r.URL.Path {
		case "/internal/video/media-assets/readyz":
			_,_ = w.Write([]byte(`{"ok":true,"status":"ready"}`))
		case "/internal/video/media-assets":
			var in RegistrationAsset
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil { t.Errorf("decode registration: %v",err) }
			if in.OwnerID != owner || in.Key != key || in.Namespace != "media-public" || in.Visibility != "private" || in.ContentType != "video/mp2t" || in.SizeBytes != 7 || in.SHA256 != strings.Repeat("a",64) { t.Errorf("unexpected registration: %+v",in) }
			_,_ = w.Write([]byte(`{"ok":true,"status":"ready"}`))
		case "/internal/video/media-assets/revoke":
			var in struct { OwnerID string `json:"owner_id"`; Keys []string `json:"keys"` }
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil { t.Errorf("decode revoke: %v",err) }
			if in.OwnerID != owner || len(in.Keys) != 1 || in.Keys[0] != key { t.Errorf("unexpected revoke: %+v",in) }
			_,_ = w.Write([]byte(`{"ok":true,"status":"deleted","assets":1}`))
		default:
			http.NotFound(w,r)
		}
	}))
	defer server.Close()
	client,err:=NewRegistration(server.URL,token,nil)
	if err!=nil{t.Fatal(err)}
	asset:=RegistrationAsset{OwnerID:owner,Key:key,Namespace:"media-public",Visibility:"private",ContentType:"video/mp2t",SizeBytes:7,SHA256:strings.Repeat("a",64)}
	if err:=client.Ready(context.Background());err!=nil{t.Fatal(err)}
	if err:=client.Register(context.Background(),asset);err!=nil{t.Fatal(err)}
	if err:=client.Revoke(context.Background(),owner,key);err!=nil{t.Fatal(err)}
}

func TestNewRegistrationRejectsPublicHTTPAndShortToken(t *testing.T) {
	if _,err:=NewRegistration("http://example.com",strings.Repeat("x",32),nil);err==nil{t.Fatal("public HTTP registration endpoint was accepted")}
	if _,err:=NewRegistration("http://api:8082","short",nil);err==nil{t.Fatal("short registration token was accepted")}
}

func TestRevokeAssetsChunksLargeHLSAssetSets(t *testing.T) {
	owner := "123e4567-e89b-12d3-a456-426614174000"
	keys := make([]string, 205)
	for i := range keys { keys[i] = fmt.Sprintf("users/%s/%032x", owner, i+1) }
	var batches []int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/video/media-assets/revoke" { http.NotFound(w, r); return }
		var in struct { OwnerID string `json:"owner_id"`; Keys []string `json:"keys"` }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil { t.Errorf("decode revoke batch: %v", err) }
		if in.OwnerID != owner { t.Errorf("owner = %q", in.OwnerID) }
		batches = append(batches, len(in.Keys))
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"ok":true,"status":"deleted","assets":%d}`, len(in.Keys))
	}))
	defer server.Close()
	client, err := NewRegistration(server.URL, strings.Repeat("v", 32), nil)
	if err != nil { t.Fatal(err) }
	if err := client.RevokeAssets(context.Background(), owner, keys); err != nil { t.Fatal(err) }
	if len(batches) != 3 || batches[0] != 100 || batches[1] != 100 || batches[2] != 5 {
		t.Fatalf("revocation batch sizes = %v, want [100 100 5]", batches)
	}
}

func TestPublishAssetsUsesCreatorSessionNotWorkerRegistrationToken(t *testing.T) {
	owner := "123e4567-e89b-12d3-a456-426614174000"
	creatorToken := "native-session-token-123456789"
	keys := []string{
		"users/" + owner + "/" + strings.Repeat("a", 32),
		"users/" + owner + "/" + strings.Repeat("b", 32),
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/video/media-assets/publish" || r.Method != http.MethodPost {
			t.Fatalf("unexpected publication request %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer "+creatorToken {
			t.Errorf("creator session not forwarded: %q", r.Header.Get("Authorization"))
		}
		if r.Header.Get("X-Testagram-Video-Media-Token") != "" {
			t.Error("worker registration token must not authorize publication")
		}
		var in struct { OwnerID string `json:"owner_id"`; Keys []string `json:"keys"` }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil { t.Fatal(err) }
		if in.OwnerID != owner || len(in.Keys) != len(keys) { t.Errorf("unexpected publication payload: %+v", in) }
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"ok":true,"status":"public","assets":%d}`, len(keys))
	}))
	defer server.Close()
	client, err := NewRegistration(server.URL, strings.Repeat("w", 32), nil)
	if err != nil { t.Fatal(err) }
	if err := client.PublishAssets(context.Background(), owner, keys, creatorToken); err != nil { t.Fatal(err) }
}
