package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// proxyRepository is a getRepository 200 body as the contract's Repository
// schema shapes it: a runtime npm proxy with its defaults applied, plus a
// field this client does not know, which it must ignore (ADR 0046 section 2).
const proxyRepository = `{
  "name": "npmjs",
  "source": "runtime",
  "dry_run": false,
  "config": {
    "name": "npmjs", "format": "npm", "type": "proxy",
    "upstream": {
      "url": "https://registry.npmjs.org",
      "timeout": "1m0s", "metadata_ttl": "5m0s", "negative_ttl": "5m0s", "max_stale": "24h0m0s",
      "max_metadata_bytes": 0, "max_artifact_bytes": 0,
      "breaker": {"failure_threshold": 5, "open_for": "30s"},
      "credentials": {"token_env": "NPM_TOKEN"}
    },
    "policy": ["osv"],
    "retention": {"unused_for": "720h0m0s", "protect": {"dist_tags": "all", "versions": ["1.0.0"]}}
  },
  "version": 3,
  "created_by": "admin",
  "created_at": "2026-11-01T10:00:00Z",
  "updated_by": "admin",
  "updated_at": "2026-11-02T10:00:00Z",
  "a_future_field": {"ignored": true}
}`

type recorded struct {
	method, path, auth, ua, ifMatch, ctype string
	body                                   string
}

func server(t *testing.T, status int, etag, body string) (*Client, *recorded) {
	t.Helper()
	rec := &recorded{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		*rec = recorded{
			method: r.Method, path: r.URL.EscapedPath(), auth: r.Header.Get("Authorization"),
			ua: r.Header.Get("User-Agent"), ifMatch: r.Header.Get("If-Match"),
			ctype: r.Header.Get("Content-Type"), body: string(b),
		}
		if etag != "" {
			w.Header().Set("ETag", etag)
		}
		if body != "" {
			w.Header().Set("Content-Type", "application/json")
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	c, err := New(srv.URL+"/", "secret-token", "terraform-provider-stowhouse/test", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	return c, rec
}

func TestNewRejectsBadEndpoints(t *testing.T) {
	for _, e := range []string{"", "ftp://x", "http://", "https://u:p@x", "https://x/?q=1", "https://x/#f", "://"} {
		if _, err := New(e, "", "", 0); err == nil {
			t.Errorf("New(%q): want an error", e)
		}
	}
	c, err := New("https://stowhouse.example/base/", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if c.http.Timeout != DefaultTimeout || c.base.String() != "https://stowhouse.example/base" {
		t.Errorf("got timeout %v base %s", c.http.Timeout, c.base)
	}
}

func TestGetRepository(t *testing.T) {
	c, rec := server(t, http.StatusOK, `"3"`, proxyRepository)
	r, err := c.GetRepository(context.Background(), "npmjs")
	if err != nil {
		t.Fatal(err)
	}
	if rec.method != http.MethodGet || rec.path != "/api/v1/repositories/npmjs" {
		t.Errorf("request %s %s", rec.method, rec.path)
	}
	if rec.auth != "Bearer secret-token" || rec.ua != "terraform-provider-stowhouse/test" {
		t.Errorf("auth %q ua %q", rec.auth, rec.ua)
	}
	if r.Version != 3 || r.Source != "runtime" || r.Config.Upstream.Timeout != "1m0s" {
		t.Errorf("decoded %+v", r)
	}
	if *r.Config.Upstream.Breaker.FailureThreshold != 5 || r.Config.Upstream.Credentials.TokenEnv != "NPM_TOKEN" {
		t.Errorf("upstream %+v", r.Config.Upstream)
	}
	if d := r.Config.Retention.Protect.DistTags; d == nil || !d.All {
		t.Errorf("dist_tags %+v", d)
	}
	if !r.CreatedAt.Equal(time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("created_at %v", r.CreatedAt)
	}
}

func TestGetRepositoryEscapesNameAndFallsBackToETag(t *testing.T) {
	c, rec := server(t, http.StatusOK, `"7"`, `{"name":"a b","source":"runtime","dry_run":false,"config":null}`)
	r, err := c.GetRepository(context.Background(), "a b")
	if err != nil {
		t.Fatal(err)
	}
	if rec.path != "/api/v1/repositories/a%20b" {
		t.Errorf("path %s", rec.path)
	}
	if r.Version != 7 || r.Config != nil {
		t.Errorf("got %+v", r)
	}
}

func TestCreateRepositorySendsSpec(t *testing.T) {
	c, rec := server(t, http.StatusCreated, `"1"`, strings.Replace(proxyRepository, `"version": 3`, `"version": 1`, 1))
	zero := int64(0)
	spec := &RepositorySpec{
		Name: "npmjs", Format: "npm", Type: "proxy",
		Upstream:  &UpstreamSpec{URL: "https://registry.npmjs.org", ArtifactHosts: []string{}, MaxStale: "0", MaxArtifactBytes: &zero},
		Retention: &RetentionSpec{Protect: &ProtectSpec{DistTags: &DistTags{Tags: []string{"latest"}}}},
	}
	r, err := c.CreateRepository(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if r.Version != 1 || rec.method != http.MethodPost || rec.path != "/api/v1/repositories" || rec.ctype != "application/json" {
		t.Errorf("request %s %s %s, version %d", rec.method, rec.path, rec.ctype, r.Version)
	}
	if rec.ifMatch != "" {
		t.Errorf("create sent If-Match %q", rec.ifMatch)
	}
	want := `{"name":"npmjs","format":"npm","type":"proxy","upstream":{"url":"https://registry.npmjs.org","artifact_hosts":[],"max_stale":"0","max_artifact_bytes":0},"retention":{"protect":{"dist_tags":["latest"]}}}`
	if rec.body != want {
		t.Errorf("body\n got %s\nwant %s", rec.body, want)
	}
}

func TestReplaceAndDeleteSendIfMatch(t *testing.T) {
	c, rec := server(t, http.StatusOK, `"4"`, proxyRepository)
	if _, err := c.ReplaceRepository(context.Background(), 3, &RepositorySpec{Name: "npmjs", Format: "npm", Type: "proxy"}); err != nil {
		t.Fatal(err)
	}
	if rec.method != http.MethodPut || rec.ifMatch != `"3"` {
		t.Errorf("PUT %s If-Match %q", rec.method, rec.ifMatch)
	}
	c, rec = server(t, http.StatusNoContent, "", "")
	if err := c.DeleteRepository(context.Background(), "npmjs", 4); err != nil {
		t.Fatal(err)
	}
	if rec.method != http.MethodDelete || rec.ifMatch != `"4"` || rec.body != "" {
		t.Errorf("DELETE %s If-Match %q body %q", rec.method, rec.ifMatch, rec.body)
	}
	if _, err := c.ReplaceRepository(context.Background(), 0, &RepositorySpec{Name: "x"}); err == nil {
		t.Error("replace without a version: want an error")
	}
	if err := c.DeleteRepository(context.Background(), "x", 0); err == nil {
		t.Error("delete without a version: want an error")
	}
}

func TestErrorCodes(t *testing.T) {
	tests := []struct {
		status   int
		body     string
		wantCode string
	}{
		{404, `{"error":"no repository \"x\"","code":"not_found"}`, CodeNotFound},
		{404, `{"error":"no such endpoint","code":"no_such_endpoint"}`, CodeNoSuchEndpoint},
		{404, `404 page not found`, CodeNoSuchEndpoint},
		{404, `{"error":"no repository \"x\""}`, CodeNotFound},
		{409, `{"error":"repository \"x\" exists","code":"exists"}`, CodeExists},
		{409, `{"error":"defined in the configuration file","code":"read_only"}`, CodeReadOnly},
		{409, `{"error":"named by group g","field":"name","code":"in_use"}`, CodeInUse},
		{409, `{"error":"conflict"}`, CodeConflict},
		{412, `{"error":"version 3 is not current","field":"If-Match","code":"stale"}`, CodeStale},
		{412, ``, CodeStale},
		{428, `{"error":"needs If-Match","code":"precondition_required"}`, CodePreconditionRequired},
		{400, `{"error":"bad","field":"upstream.url","code":"invalid"}`, CodeInvalid},
		{401, `{"error":"no identity","code":"unauthenticated"}`, CodeUnauthenticated},
		{403, `{"error":"viewer","code":"forbidden"}`, CodeForbidden},
		{429, `{"error":"slow down","code":"rate_limited"}`, CodeRateLimited},
		{500, `{"error":"boom","code":"internal"}`, CodeInternal},
		{502, `bad gateway`, ""},
	}
	for _, tt := range tests {
		c, _ := server(t, tt.status, "", tt.body)
		_, err := c.GetRepository(context.Background(), "x")
		var e *Error
		if !errors.As(err, &e) {
			t.Fatalf("%d %s: got %v", tt.status, tt.body, err)
		}
		if e.Code != tt.wantCode || e.Status != tt.status {
			t.Errorf("%d %s: code %q status %d, want %q", tt.status, tt.body, e.Code, e.Status, tt.wantCode)
		}
		if !strings.Contains(e.Error(), "GET /api/v1/repositories/x") {
			t.Errorf("message %q", e.Error())
		}
	}
	c, _ := server(t, 404, "", `{"error":"no repository","code":"not_found"}`)
	_, err := c.GetRepository(context.Background(), "x")
	if !IsNotFound(err) || IsStale(err) {
		t.Errorf("IsNotFound/IsStale on %v", err)
	}
	c, _ = server(t, 404, "", `not the API`)
	_, err = c.GetRepository(context.Background(), "x")
	if IsNotFound(err) {
		t.Error("a 404 from outside the API must not read as not_found")
	}
	c, _ = server(t, 412, "", `{"error":"stale","field":"If-Match","code":"stale"}`)
	_, err = c.ReplaceRepository(context.Background(), 1, &RepositorySpec{Name: "x"})
	if !IsStale(err) || !strings.Contains(err.Error(), "(field If-Match)") {
		t.Errorf("IsStale on %v", err)
	}
	if HasCode(errors.New("plain"), CodeStale) {
		t.Error("HasCode on a plain error")
	}
}

func TestLongErrorBodyIsTruncated(t *testing.T) {
	c, _ := server(t, 502, "", strings.Repeat("x", 500))
	_, err := c.GetRepository(context.Background(), "x")
	if len(err.Error()) > 300 {
		t.Errorf("message not truncated: %d bytes", len(err.Error()))
	}
}

func TestTransportAndDecodeErrors(t *testing.T) {
	c, _ := server(t, http.StatusOK, "", `{not json`)
	if _, err := c.GetRepository(context.Background(), "x"); err == nil || !strings.Contains(err.Error(), "decode response") {
		t.Errorf("got %v", err)
	}
	c, _ = server(t, http.StatusOK, "", strings.Repeat(" ", maxResponseBytes+1))
	if _, err := c.GetRepository(context.Background(), "x"); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("got %v", err)
	}
	dead, err := New("http://127.0.0.1:1", "", "", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dead.GetRepository(context.Background(), "x"); err == nil {
		t.Error("want a transport error")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.GetRepository(ctx, "x"); err == nil {
		t.Error("want a context error")
	}
}

func TestTimeoutAppliesAndNoRetry(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		time.Sleep(200 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	c, err := New(srv.URL, "", "", 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateRepository(context.Background(), &RepositorySpec{Name: "x"}); err == nil {
		t.Fatal("want a timeout")
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("POST sent %d times, want 1", n)
	}
}

func TestDistTagsJSON(t *testing.T) {
	for in, want := range map[string]DistTags{
		`"all"`:          {All: true},
		`["latest","x"]`: {Tags: []string{"latest", "x"}},
		`["all"]`:        {Tags: []string{"all"}},
		`[]`:             {Tags: []string{}},
	} {
		var d DistTags
		if err := json.Unmarshal([]byte(in), &d); err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		if d.All != want.All || strings.Join(d.Tags, ",") != strings.Join(want.Tags, ",") || (d.Tags == nil) != (want.Tags == nil) {
			t.Errorf("%s: got %+v", in, d)
		}
		out, err := json.Marshal(d)
		if err != nil || string(out) != in {
			t.Errorf("%s: round trip %s %v", in, out, err)
		}
	}
	for _, bad := range []string{`"some"`, `3`, `[1]`} {
		var d DistTags
		if err := json.Unmarshal([]byte(bad), &d); err == nil {
			t.Errorf("%s: want an error", bad)
		}
	}
	if b, _ := json.Marshal(DistTags{}); string(b) != `[]` {
		t.Errorf("empty: %s", b)
	}
	if parseETag(`W/"3"`) != 0 || parseETag(`"-1"`) != 0 || parseETag(`3`) != 3 {
		t.Error("parseETag")
	}
}

// The admin token goes to the configured endpoint only, and a redirected
// write must not come back as a read that looks like success.
func TestRedirectsAreNotFollowed(t *testing.T) {
	for _, status := range []int{http.StatusMovedPermanently, http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		var followed atomic.Bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/elsewhere" {
				followed.Store(true)
				_, _ = w.Write([]byte(`{"name":"ci","active":true}`))
				return
			}
			http.Redirect(w, r, "/elsewhere", status)
		}))
		c, err := New(srv.URL, "secret", "", time.Second)
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.RevokeToken(context.Background(), "ci")
		srv.Close()
		if err == nil || !strings.Contains(err.Error(), "/elsewhere") {
			t.Errorf("%d: error %v, want one naming the redirect's target", status, err)
		}
		if followed.Load() {
			t.Errorf("%d: the redirect was followed", status)
		}
	}
}

func TestEndpointErrorsHideUserInfo(t *testing.T) {
	for _, endpoint := range []string{"https://user:hunter2@stowhouse.example.com", "ftp://user:hunter2@stowhouse.example.com", "https://user:hunter2@bad host",
		"https://user:hunt/er2hunter2@host", "bot:hunter2@host", "https://host/?token=hunter2"} {
		_, err := New(endpoint, "t", "", 0)
		if err == nil || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%v: want an error without the password", err)
		}
	}
}
