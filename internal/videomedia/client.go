package videomedia

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net"
	"net/url"
	"strings"
	"time"
)

type Client struct {
	base *url.URL
	token string
	http *http.Client
	pollInterval time.Duration
	pollTimeout time.Duration
}

type UploadResult struct {
	Key string
	Size int64
	SHA256 string
	Status string
}

type uploadRequest struct {
	OwnerID string `json:"owner_id"`
	Namespace string `json:"namespace"`
	Key string `json:"key"`
	ContentType string `json:"content_type"`
	SizeBytes int64 `json:"size_bytes"`
}
type uploadGrant struct {
	IntentID string `json:"intent_id"`
	UploadURL string `json:"upload_url"`
	ExpiresAt time.Time `json:"expires_at"`
	MaxBytes int64 `json:"max_bytes"`
	Primary string `json:"primary"`
}
type verifyRequest struct {
	uploadRequest
	SHA256 string `json:"sha256"`
}
type downloadRequest struct {
	RequesterID string `json:"requester_id"`
	OwnerID string `json:"owner_id"`
	Namespace string `json:"namespace"`
	Key string `json:"key"`
	Method string `json:"method,omitempty"`
}
type downloadGrant struct {
	URL string `json:"url"`
	Provider string `json:"provider"`
}
type mediaStatus struct {
	Status string `json:"status"`
	ContentType string `json:"content_type"`
	SizeBytes int64 `json:"size_bytes"`
	SHA256 string `json:"sha256"`
}

func New(baseURL, token string, hc *http.Client) (*Client, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	token = strings.TrimSpace(token)
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
		return nil, errors.New("video media API URL must be an absolute HTTP(S) origin")
	}
	if u.Scheme == "http" && !privateServiceHost(u.Hostname()) { return nil, errors.New("video media API must use HTTPS outside a private service network") }
	if len(token) < 32 || strings.ContainsAny(token, "\r\n") {
		return nil, errors.New("video media service token must contain at least 32 single-line characters")
	}
	if hc == nil {
		hc = &http.Client{Timeout: 2 * time.Hour, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	} else {
		copyClient := *hc
		copyClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		hc = &copyClient
	}
	return &Client{base:u, token:token, http:hc, pollInterval:2*time.Second, pollTimeout:15*time.Minute}, nil
}

func (c *Client) Upload(ctx context.Context, owner, namespace, key, contentType string, src io.Reader, size int64) (UploadResult, error) {
	if err := validObject(owner, namespace, key, contentType, size); err != nil { return UploadResult{}, err }
	in := uploadRequest{OwnerID:owner, Namespace:namespace, Key:key, ContentType:contentType, SizeBytes:size}
	var grant uploadGrant
	if err := c.post(ctx, "/upload-url", in, &grant); err != nil { return UploadResult{}, fmt.Errorf("create media upload grant: %w", err) }
	if grant.IntentID == "" || !validProviderURL(grant.UploadURL, grant.Primary) || grant.Primary != "backblaze_b2" || grant.MaxBytes != size || !grant.ExpiresAt.After(time.Now()) || grant.ExpiresAt.After(time.Now().Add(time.Hour+30*time.Second)) {
		return UploadResult{}, errors.New("media service returned an invalid upload grant")
	}
	hash := sha256.New()
	counted := &countReader{r: io.TeeReader(src, hash)}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, grant.UploadURL, counted)
	if err != nil { return UploadResult{}, err }
	req.Header.Set("Content-Type", contentType)
	req.ContentLength = size
	resp, err := c.http.Do(req)
	if err != nil { return UploadResult{}, fmt.Errorf("upload video object to primary provider: %w", err) }
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096)); resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 { return UploadResult{}, fmt.Errorf("primary provider upload returned HTTP %d", resp.StatusCode) }
	if counted.n != size { return UploadResult{}, fmt.Errorf("primary provider consumed %d bytes; expected %d", counted.n, size) }
	sum := hex.EncodeToString(hash.Sum(nil))
	var verified struct { Status string `json:"status"`; SHA256 string `json:"sha256"` }
	if err := c.post(ctx, "/verify", verifyRequest{uploadRequest:in, SHA256:sum}, &verified); err != nil {
		return UploadResult{}, fmt.Errorf("submit media checksum verification: %w", err)
	}
	if verified.SHA256 != sum || (verified.Status != "replication_pending" && verified.Status != "protected") {
		return UploadResult{}, errors.New("media service returned an invalid checksum verification result")
	}
	deadline := time.NewTimer(c.pollTimeout); defer deadline.Stop()
	ticker := time.NewTicker(c.pollInterval); defer ticker.Stop()
	for {
		state, err := c.Status(ctx, owner, namespace, key)
		if err != nil { return UploadResult{}, fmt.Errorf("read media protection status: %w", err) }
		if state.Status == "protected" {
			if state.SizeBytes != size || state.SHA256 != sum { return UploadResult{}, errors.New("protected media metadata does not match uploaded bytes") }
			return UploadResult{Key:key, Size:size, SHA256:sum, Status:state.Status}, nil
		}
		if state.Status == "replication_failed" || state.Status == "delete_pending" || state.Status == "deleted" {
			return UploadResult{}, fmt.Errorf("media object entered non-publishable state %q", state.Status)
		}
		select { case <-ctx.Done(): return UploadResult{}, ctx.Err(); case <-deadline.C: return UploadResult{}, errors.New("timed out waiting for verified media replicas"); case <-ticker.C: }
	}
}

func (c *Client) Status(ctx context.Context, owner, namespace, key string) (mediaStatus, error) {
	var out mediaStatus
	q:=url.Values{}; q.Set("owner_id",owner); q.Set("namespace",namespace); q.Set("key",key)
	err:=c.request(ctx,http.MethodGet,"/status?"+q.Encode(),nil,nil,&out)
	return out,err
}

// WaitProtected makes generated-asset retries idempotent: an object uploaded
// by an earlier lease is reused only after both provider replicas are verified.
func (c *Client) WaitProtected(ctx context.Context, owner, namespace, key string, size int64, digest string) error {
	deadline := time.NewTimer(c.pollTimeout)
	defer deadline.Stop()
	ticker := time.NewTicker(c.pollInterval)
	defer ticker.Stop()
	for {
		state, err := c.Status(ctx, owner, namespace, key)
		if err != nil { return fmt.Errorf("read generated media protection status: %w", err) }
		if state.SizeBytes != size {
			return errors.New("existing generated media object does not match expected size")
		}
		if state.Status == "protected" {
			if state.SHA256 != digest { return errors.New("protected generated media object SHA-256 does not match expected content") }
			return nil
		}
		if state.Status == "upload_pending" && state.SHA256 == "" {
			var result struct { Status string `json:"status"`; SHA256 string `json:"sha256"` }
			if err := c.post(ctx, "/verify", verifyRequest{uploadRequest: uploadRequest{OwnerID: owner, Namespace: namespace, Key: key, ContentType: state.ContentType, SizeBytes: size}, SHA256: digest}, &result); err != nil { return fmt.Errorf("recover interrupted generated media upload: %w", err) }
			if result.SHA256 != digest || result.Status != "replication_pending" && result.Status != "protected" { return errors.New("media service returned an invalid interrupted upload recovery result") }
			continue
		}
		if state.SHA256 != digest { return errors.New("existing generated media object SHA-256 does not match expected content") }
		if state.Status == "replication_failed" {
			var result struct { Status string `json:"status"`; SHA256 string `json:"sha256"` }
			if err := c.post(ctx, "/verify", verifyRequest{uploadRequest: uploadRequest{OwnerID: owner, Namespace: namespace, Key: key, ContentType: state.ContentType, SizeBytes: size}, SHA256: digest}, &result); err != nil { return fmt.Errorf("requeue generated media replication: %w", err) }
			if result.SHA256 != digest || result.Status != "replication_pending" && result.Status != "protected" { return errors.New("media service returned an invalid generated media retry result") }
			continue
		}
		if state.Status == "delete_pending" || state.Status == "deleted" {
			return fmt.Errorf("generated media object entered non-publishable state %q", state.Status)
		}
		select {
		case <-ctx.Done(): return ctx.Err()
		case <-deadline.C: return errors.New("timed out waiting for generated media replicas")
		case <-ticker.C:
		}
	}
}

func (c *Client) Download(ctx context.Context, requester, owner, namespace, key string, dst io.Writer) (int64, string, error) {
	var grant downloadGrant
	if err:=c.post(ctx,"/download-url",downloadRequest{RequesterID:requester,OwnerID:owner,Namespace:namespace,Key:key,Method:http.MethodGet},&grant);err!=nil{return 0,"",err}
	if !validProviderURL(grant.URL,grant.Provider)||(grant.Provider!="backblaze_b2"&&grant.Provider!="cloudflare_r2"){return 0,"",errors.New("media service returned an invalid provider download grant")}
	req,err:=http.NewRequestWithContext(ctx,http.MethodGet,grant.URL,nil);if err!=nil{return 0,"",err}
	resp,err:=c.http.Do(req);if err!=nil{return 0,"",err};defer resp.Body.Close()
	if resp.StatusCode!=http.StatusOK{return 0,"",fmt.Errorf("provider download returned HTTP %d",resp.StatusCode)}
	h:=sha256.New();n,err:=io.Copy(io.MultiWriter(dst,h),resp.Body)
	return n,hex.EncodeToString(h.Sum(nil)),err
}

func (c *Client) Delete(ctx context.Context, requester, owner, namespace, key string) error {
	var out struct{Status string `json:"status"`}
	err:=c.post(ctx,"/delete",downloadRequest{RequesterID:requester,OwnerID:owner,Namespace:namespace,Key:key},&out)
	if err!=nil{return err}
	if out.Status!="delete_pending"&&out.Status!="deleted"{return fmt.Errorf("unexpected media deletion state %q",out.Status)}
	return nil
}

func (c *Client) post(ctx context.Context,path string,in,out any)error{
	b,err:=json.Marshal(in);if err!=nil{return err}
	return c.request(ctx,http.MethodPost,path,bytes.NewReader(b),b,out)
}
func (c *Client) request(ctx context.Context,method,path string,body io.Reader,encoded []byte,out any)error{
	target:=*c.base;rel,err:=url.Parse(path);if err!=nil||rel.IsAbs()||rel.Host!=""{return errors.New("invalid media API path")}
	target.Path="/internal/v1/media"+rel.Path;target.RawQuery=rel.RawQuery
	req,err:=http.NewRequestWithContext(ctx,method,target.String(),body);if err!=nil{return err}
	req.Header.Set("Authorization","Bearer "+c.token);req.Header.Set("Accept","application/json");req.Header.Set("X-Testagram-API-Version","1")
	if encoded!=nil{req.Header.Set("Content-Type","application/json")}
	resp,err:=c.http.Do(req);if err!=nil{return err};defer resp.Body.Close()
	data,err:=io.ReadAll(io.LimitReader(resp.Body,64<<10));if err!=nil{return err}
	if resp.StatusCode<200||resp.StatusCode>=300{return fmt.Errorf("media API returned HTTP %d",resp.StatusCode)}
	if out!=nil{if err=json.Unmarshal(data,out);err!=nil{return errors.New("media API returned invalid JSON")}}
	return nil
}
func validProviderURL(raw, provider string)bool{
	u,err:=url.Parse(raw);if err!=nil||u.Scheme!="https"||u.Hostname()==""||u.User!=nil||u.Fragment!=""{return false}
	host:=strings.ToLower(strings.TrimSuffix(u.Hostname(),"."))
	if p:=u.Port();p!=""&&p!="443"&&!privateHost(host){return false}
	if privateHost(host){return true}
	switch provider {
	case "backblaze_b2": return host=="backblazeb2.com"||strings.HasSuffix(host,".backblazeb2.com")
	case "cloudflare_r2": return host=="r2.cloudflarestorage.com"||strings.HasSuffix(host,".r2.cloudflarestorage.com")
	default: return false
	}
}
func validObject(owner,namespace,key,contentType string,size int64)error{
	if len(owner)!=36||namespace!="media-public"&&namespace!="media-private"||size<1||size>5<<30{return errors.New("invalid durable video media identity or size")}
	parts:=strings.Split(key,"/");if len(parts)!=3||parts[0]!="users"||parts[1]!=owner||len(parts[2])!=32{return errors.New("invalid durable media object key")}
	if _,err:=hex.DecodeString(parts[2]);err!=nil{return errors.New("invalid durable media object key")}
	switch contentType{case "video/mp4","video/webm","video/quicktime","video/x-matroska","image/jpeg","application/vnd.apple.mpegurl","video/mp2t":return nil};return errors.New("unsupported durable video content type")
}

type countReader struct { r io.Reader; n int64 }
func (r *countReader) Read(p []byte)(int,error){ n,err:=r.r.Read(p);r.n+=int64(n);return n,err }
func privateHost(host string) bool {
	host=strings.ToLower(strings.TrimSpace(host))
	if host=="localhost" || strings.HasSuffix(host,".internal") { return true }
	ip:=net.ParseIP(host);return ip!=nil&&(ip.IsLoopback()||ip.IsPrivate()||ip.IsLinkLocalUnicast())
}

func (c *Client) DeleteAndWait(ctx context.Context, requester, owner, namespace, key string) error {
	if err := c.Delete(ctx, requester, owner, namespace, key); err != nil { return err }
	deadline := time.NewTimer(c.pollTimeout); defer deadline.Stop()
	ticker := time.NewTicker(c.pollInterval); defer ticker.Stop()
	for {
		state, err := c.Status(ctx, owner, namespace, key)
		if err != nil { return fmt.Errorf("read deletion state: %w", err) }
		if state.Status == "deleted" { return nil }
		if state.Status != "delete_pending" { return fmt.Errorf("unexpected deletion state %q", state.Status) }
		select { case <-ctx.Done(): return ctx.Err(); case <-deadline.C: return errors.New("timed out waiting for durable object deletion"); case <-ticker.C: }
	}
}

func privateServiceHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	return host == "media" || host == "api" || host == "localhost" || strings.HasSuffix(host, ".internal") || privateHost(host)
}

func (c *Client) Ready(ctx context.Context) error {
	var result struct { Status string `json:"status"`; Namespace string `json:"namespace"` }
	if err := c.request(ctx,http.MethodGet,"/readyz",nil,nil,&result); err != nil { return err }
	if result.Status != "ready" || result.Namespace != "media" { return errors.New("Data Centre media readiness returned an invalid state") }
	return nil
}
