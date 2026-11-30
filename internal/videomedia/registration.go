package videomedia

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type RegistrationAsset struct {
	OwnerID string `json:"owner_id"`
	Key string `json:"key"`
	Namespace string `json:"namespace"`
	Visibility string `json:"visibility"`
	ContentType string `json:"content_type"`
	SizeBytes int64 `json:"size_bytes"`
	SHA256 string `json:"sha256"`
}

type RegistrationClient struct {
	endpoint *url.URL
	token string
	http *http.Client
}

func NewRegistration(baseURL, token string, hc *http.Client) (*RegistrationClient, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	token = strings.TrimSpace(token)
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
		return nil, errors.New("video media registration URL must be an absolute HTTP(S) origin")
	}
	if u.Scheme == "http" && !privateServiceHost(u.Hostname()) {
		return nil, errors.New("video media registration API must use HTTPS outside a private service network")
	}
	if len(token) < 32 || strings.ContainsAny(token, "\r\n") {
		return nil, errors.New("video media registration token must contain at least 32 single-line characters")
	}
	if hc == nil { hc = &http.Client{Timeout: 15*time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }} } else {
		copyClient := *hc
		copyClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		hc = &copyClient
	}
	return &RegistrationClient{endpoint:u,token:token,http:hc},nil
}

func (c *RegistrationClient) Ready(ctx context.Context) error {
	target := *c.endpoint
	target.Path = "/internal/video/media-assets/readyz"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil { return err }
	req.Header.Set("Accept","application/json")
	req.Header.Set("X-Testagram-Video-Media-Token",c.token)
	resp, err := c.http.Do(req)
	if err != nil { return fmt.Errorf("Backend media registration readiness: %w",err) }
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK { return fmt.Errorf("Backend media registration readiness returned HTTP %d",resp.StatusCode) }
	var result struct { OK bool `json:"ok"`; Status string `json:"status"` }
	if err := json.NewDecoder(io.LimitReader(resp.Body,16<<10)).Decode(&result); err != nil { return errors.New("Backend media registration readiness returned invalid JSON") }
	if !result.OK || result.Status != "ready" { return errors.New("Backend media registration is not ready") }
	return nil
}

func (c *RegistrationClient) Register(ctx context.Context, asset RegistrationAsset) error {
	var result struct { OK bool `json:"ok"`; Status string `json:"status"` }
	if err := c.post(ctx, "/internal/video/media-assets", asset, &result); err != nil { return fmt.Errorf("register canonical CDN media asset: %w",err) }
	if !result.OK || result.Status != "ready" { return errors.New("Backend returned an invalid canonical media registration result") }
	return nil
}

func (c *RegistrationClient) SetVisibility(ctx context.Context, owner, key, visibility string) error {
	return c.PromoteAssets(ctx, owner, []string{key}, visibility)
}

func (c *RegistrationClient) PromoteAssets(ctx context.Context, owner string, keys []string, visibility string) error {
	if visibility != "public" { return errors.New("video media visibility promotion only supports public publication") }
	var result struct {
		OK bool `json:"ok"`
		Status string `json:"status"`
		Assets int `json:"assets"`
	}
	in := map[string]any{"owner_id":owner,"keys":keys,"visibility":visibility}
	if err := c.post(ctx, "/internal/video/media-assets/visibility", in, &result); err != nil { return fmt.Errorf("promote canonical CDN media assets: %w",err) }
	if !result.OK || result.Status != "public" || result.Assets != len(keys) { return errors.New("Backend returned an invalid media visibility result") }
	return nil
}

func (c *RegistrationClient) Revoke(ctx context.Context, owner, key string) error {
	return c.RevokeAssets(ctx, owner, []string{key})
}

func (c *RegistrationClient) RevokeAssets(ctx context.Context, owner string, keys []string) error {
	var result struct {
		OK bool `json:"ok"`
		Status string `json:"status"`
		Assets int `json:"assets"`
	}
	in := map[string]any{"owner_id":owner,"keys":keys}
	if err := c.post(ctx, "/internal/video/media-assets/revoke", in, &result); err != nil { return fmt.Errorf("revoke canonical CDN media assets: %w",err) }
	if !result.OK || result.Status != "deleted" || result.Assets != len(keys) { return errors.New("Backend returned an invalid canonical media revocation result") }
	return nil
}

func (c *RegistrationClient) post(ctx context.Context, path string, in,out any) error {
	body,err:=json.Marshal(in);if err!=nil{return err}
	target:=*c.endpoint
	rel,err:=url.Parse(path);if err!=nil||rel.IsAbs()||rel.Host!=""{return errors.New("invalid video media registration path")}
	target.Path=rel.Path
	req,err:=http.NewRequestWithContext(ctx,http.MethodPost,target.String(),bytes.NewReader(body));if err!=nil{return err}
	req.Header.Set("Content-Type","application/json")
	req.Header.Set("Accept","application/json")
	req.Header.Set("X-Testagram-Video-Media-Token",c.token)
	resp,err:=c.http.Do(req);if err!=nil{return err};defer resp.Body.Close()
	if resp.StatusCode<200||resp.StatusCode>=300{return fmt.Errorf("Backend media registration returned HTTP %d",resp.StatusCode)}
	if err:=json.NewDecoder(io.LimitReader(resp.Body,16<<10)).Decode(out);err!=nil{return errors.New("Backend media registration returned invalid JSON")}
	return nil
}
