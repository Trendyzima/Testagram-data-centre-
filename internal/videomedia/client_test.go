package videomedia

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNewRejectsInvalidCredentialsAndURL(t *testing.T) {
	if _,err:=New("http://example.com","01234567890123456789012345678901",nil);err!=nil{t.Fatalf("constructor unexpectedly rejected URL: %v",err)}
	if _,err:=New("https://media.internal","short",nil);err==nil{t.Fatal("expected short token rejection")}
	if _,err:=New("https://media.internal/path",strings.Repeat("x",32),nil);err==nil{t.Fatal("expected path rejection")}
}
func TestValidObjectRejectsPathTraversalAndWrongNamespace(t *testing.T){
	owner:="123e4567-e89b-12d3-a456-426614174000"
	for _,key:=range []string{"../secret","users/"+owner+"/../../secret","users/"+owner+"/not-a-uuid"}{
		if err:=validObject(owner,"media-private",key,"video/mp4",1024);err==nil{t.Fatalf("accepted invalid key %q",key)}
	}
	if err:=validObject(owner,"identity-evidence-private","users/"+owner+"/0123456789abcdef0123456789abcdef","video/mp4",1024);err==nil{t.Fatal("accepted identity namespace")}
}
func TestUploadWaitsForProtectedStatusAndChecksDigest(t *testing.T){
	owner:="123e4567-e89b-12d3-a456-426614174000";key:="users/"+owner+"/0123456789abcdef0123456789abcdef"
	var server *httptest.Server
	server=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		switch r.URL.Path{
		case "/internal/v1/media/upload-url":
			w.Header().Set("Content-Type","application/json");io.WriteString(w,`{"upload_url":"https://provider.example/upload","expires_at":"`+time.Now().Add(time.Hour).UTC().Format(time.RFC3339)+`","max_bytes":4}`)
		case "/internal/v1/media/verify":
			w.Header().Set("Content-Type","application/json");io.WriteString(w,`{"status":"replication_pending","sha256":"9f64a747e1b97f131fabb6b447296c9b6f0201e79b0f9a5b5c4d8f5e0e2f6e9b"}`)
		case "/internal/v1/media/status":
			w.Header().Set("Content-Type","application/json");io.WriteString(w,`{"status":"protected","size_bytes":4,"sha256":"`+strings.Repeat("0",64)+`"}`)
		default: http.NotFound(w,r)
		}
	}));defer server.Close()
	c,err:=New("https://media.internal",strings.Repeat("t",32),server.Client());if err!=nil{t.Fatal(err)}
	c.base,_=urlParse(server.URL);c.pollInterval=time.Millisecond;c.pollTimeout=20*time.Millisecond
	_,err=c.Upload(context.Background(),owner,"media-private",key,"video/mp4",strings.NewReader("test"),4)
	if err==nil{t.Fatal("expected checksum mismatch to fail")}
}
func urlParse(raw string)(*url.URL,error){return url.Parse(raw)}
