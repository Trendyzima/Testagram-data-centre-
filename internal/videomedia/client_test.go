package videomedia

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNewRejectsInvalidCredentialsAndPublicHTTP(t *testing.T) {
	if _,err:=New("http://example.com",strings.Repeat("x",32),nil);err==nil{t.Fatal("expected public HTTP rejection")}
	if _,err:=New("http://media:8096",strings.Repeat("x",32),nil);err!=nil{t.Fatalf("private Compose media service rejected: %v",err)}
	if _,err:=New("https://media.internal", "short",nil);err==nil{t.Fatal("expected short token rejection")}
	if _,err:=New("https://media.internal/path",strings.Repeat("x",32),nil);err==nil{t.Fatal("expected path rejection")}
}
func TestValidObjectRejectsPathTraversalAndWrongNamespace(t *testing.T){
	owner:="123e4567-e89b-12d3-a456-426614174000"
	key := "users/"+owner+"/0123456789abcdef0123456789abcdef"
	for _, contentType := range []string{"application/vnd.apple.mpegurl", "video/mp2t"} {
		if err := validObject(owner, "media-private", key, contentType, 1024); err != nil {
			t.Fatalf("valid HLS object type %q rejected: %v", contentType, err)
		}
	}
	for _,key:=range []string{"../secret","users/"+owner+"/../../secret","users/"+owner+"/not-a-uuid"}{
		if err:=validObject(owner,"media-private",key,"video/mp4",1024);err==nil{t.Fatalf("accepted invalid key %q",key)}
	}
	if err:=validObject(owner,"identity-evidence-private","users/"+owner+"/0123456789abcdef0123456789abcdef","video/mp4",1024);err==nil{t.Fatal("accepted identity namespace")}
}
func TestUploadRequiresReplicaProtectedChecksumMatch(t *testing.T){
	owner:="123e4567-e89b-12d3-a456-426614174000";key:="users/"+owner+"/0123456789abcdef0123456789abcdef"
	var server *httptest.Server
	server=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		switch r.URL.Path{
		case "/internal/v1/media/upload-url":
			w.Header().Set("Content-Type","application/json")
			io.WriteString(w,`{"intent_id":"test-intent","upload_url":"`+server.URL+`/provider-put","expires_at":"`+time.Now().Add(time.Hour).UTC().Format(time.RFC3339)+`","max_bytes":4,"primary":"backblaze_b2"}`)
		case "/provider-put":
			body,_:=io.ReadAll(r.Body);if string(body)!="test"{t.Errorf("unexpected uploaded bytes %q",body)};w.WriteHeader(http.StatusOK)
		case "/internal/v1/media/verify":
			w.Header().Set("Content-Type","application/json")
			io.WriteString(w,`{"status":"replication_pending","sha256":"9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"}`)
		case "/internal/v1/media/status":
			w.Header().Set("Content-Type","application/json")
			io.WriteString(w,`{"status":"protected","size_bytes":4,"sha256":"`+strings.Repeat("0",64)+`"}`)
		default: http.NotFound(w,r)
		}
	}));defer server.Close()
	c,err:=New(server.URL,strings.Repeat("t",32),server.Client());if err!=nil{t.Fatal(err)}
	c.pollInterval=time.Millisecond;c.pollTimeout=20*time.Millisecond
	_,err=c.Upload(context.Background(),owner,"media-private",key,"video/mp4",strings.NewReader("test"),4)
	if err==nil||!strings.Contains(err.Error(),"does not match"){t.Fatalf("expected protected checksum mismatch, got %v",err)}
}


func TestWaitProtectedRecoversInterruptedUploadAndReplicationFailure(t *testing.T) {
	owner := "123e4567-e89b-12d3-a456-426614174000"
	key := "users/" + owner + "/0123456789abcdef0123456789abcdef"
	digest := "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
	statuses := 0
	verifications := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/internal/v1/media/status":
			statuses++
			if statuses == 1 {
				io.WriteString(w, `{"status":"upload_pending","content_type":"video/mp4","size_bytes":4,"sha256":""}`)
			} else if statuses == 2 {
				io.WriteString(w, `{"status":"replication_failed","content_type":"video/mp4","size_bytes":4,"sha256":"`+digest+`"}`)
			} else {
				io.WriteString(w, `{"status":"protected","content_type":"video/mp4","size_bytes":4,"sha256":"`+digest+`"}`)
			}
		case "/internal/v1/media/verify":
			verifications++
			var in verifyRequest
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil { t.Errorf("decode verification request: %v", err) }
			if in.ContentType != "video/mp4" || in.SHA256 != digest || in.SizeBytes != 4 { t.Errorf("verification did not preserve object identity: %+v", in) }
			io.WriteString(w, `{"status":"replication_pending","sha256":"`+digest+`"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client, err := New(server.URL, strings.Repeat("t", 32), server.Client())
	if err != nil { t.Fatal(err) }
	client.pollInterval = time.Millisecond
	client.pollTimeout = time.Second
	if err := client.WaitProtected(context.Background(), owner, "media-public", key, 4, digest); err != nil { t.Fatal(err) }
	if statuses != 3 || verifications != 2 { t.Fatalf("status/verification calls = %d/%d, want 3/2", statuses, verifications) }
}


func TestValidObjectAcceptsMOVAndMKVOriginals(t *testing.T) {
	owner := "123e4567-e89b-12d3-a456-426614174000"
	key := "users/" + owner + "/0123456789abcdef0123456789abcdef"
	for _, contentType := range []string{"video/quicktime", "video/x-matroska"} {
		if err := validObject(owner, "media-public", key, contentType, 1024); err != nil {
			t.Errorf("valid source container %s rejected: %v", contentType, err)
		}
	}
}
