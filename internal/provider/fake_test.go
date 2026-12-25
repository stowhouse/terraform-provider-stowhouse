package provider

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stowhouse/terraform-provider-stowhouse/internal/client"
)

// fakeAPI is an in-memory admin API serving /api/v1/repositories, rules,
// federation and tokens as the contract describes them: versions as
// strong ETags that are never reused, If-Match on PUT and DELETE (428
// without, 412 stale), an already-applied PUT answered 200, defaults
// applied and durations answered in Go's form, errors with stable codes.
// Rules, federation rules and tokens are in fake_admin_test.go.
type fakeAPI struct {
	t   *testing.T
	srv *httptest.Server

	mu         sync.Mutex
	generation int64
	repos      map[string]*fakeRepo
	// fileRepos are names defined in the server's configuration file.
	fileRepos map[string]bool
	// beforeWrite, when set, runs (once) before the next PUT is handled,
	// to simulate a change made between Terraform's refresh and its apply.
	beforeWrite func(f *fakeAPI)
	userAgents  map[string]bool

	rules      map[string]*fakeObject
	federation map[string]*fakeObject
	fileRules  map[string]bool
	tokens     map[string]*client.Token
	secrets    int
	// tokenLifetime is the server's auth.default_token_lifetime.
	tokenLifetime time.Duration
}

type fakeRepo struct {
	spec    []byte // canonical JSON of the stored specification
	version int64
	created time.Time
}

func newFakeAPI(t *testing.T) *fakeAPI {
	f := &fakeAPI{
		t: t, repos: map[string]*fakeRepo{}, fileRepos: map[string]bool{}, userAgents: map[string]bool{},
		rules: map[string]*fakeObject{}, federation: map[string]*fakeObject{}, fileRules: map[string]bool{},
		tokens: map[string]*client.Token{},
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeAPI) providerConfig() string {
	return fmt.Sprintf("provider \"stowhouse\" {\n  endpoint = %q\n  token = \"test-token\"\n}\n", f.srv.URL)
}

func writeError(w http.ResponseWriter, status int, code, field, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg, "code": code, "field": field})
}

func (f *fakeAPI) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.userAgents[r.UserAgent()] = true
	if r.Header.Get("Authorization") != "Bearer test-token" {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "", "no identity")
		return
	}
	if f.serveAdmin(w, r) {
		return
	}
	name, isItem := strings.CutPrefix(r.URL.Path, "/api/v1/repositories/")
	switch {
	case r.URL.Path == "/api/v1/repositories" && r.Method == http.MethodGet:
		f.list(w)
	case r.URL.Path == "/api/v1/repositories" && r.Method == http.MethodPost:
		f.create(w, r)
	case isItem && r.Method == http.MethodGet:
		f.get(w, name)
	case isItem && r.Method == http.MethodPut:
		if hook := f.beforeWrite; hook != nil {
			f.beforeWrite = nil
			hook(f)
		}
		f.replace(w, r, name)
	case isItem && r.Method == http.MethodDelete:
		f.delete(w, r, name)
	default:
		writeError(w, http.StatusNotFound, "no_such_endpoint", "", "no such endpoint")
	}
}

// decode validates a request body and returns its canonical form, with the
// defaults the server applies.
func (f *fakeAPI) decode(w http.ResponseWriter, r *http.Request) (*client.RepositorySpec, []byte, bool) {
	if r.Header.Get("Content-Type") != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "", "not JSON")
		return nil, nil, false
	}
	b, _ := io.ReadAll(r.Body)
	var spec client.RepositorySpec
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&spec); err != nil {
		writeError(w, http.StatusBadRequest, "invalid", "", err.Error())
		return nil, nil, false
	}
	if spec.Replication != nil {
		writeError(w, http.StatusBadRequest, "invalid", "replication", "only repositories in the configuration file may replicate")
		return nil, nil, false
	}
	applyDefaults(&spec)
	if field, msg := refuse(&spec); field != "" {
		writeError(w, http.StatusBadRequest, "invalid", field, msg)
		return nil, nil, false
	}
	return &spec, f.canonical(&spec), true
}

// refuse is the part of the server's validation that catches a provider
// sending a default where the setting is not allowed.
func refuse(s *client.RepositorySpec) (field, msg string) {
	only := func(name string, set bool, format, typ string) {
		if set && field == "" && ((format != "" && s.Format != format) || (typ != "" && s.Type != typ)) {
			field, msg = name, "set only when format is "+format+" and type is "+typ
		}
	}
	only("upstream", s.Upstream != nil, "", "proxy")
	only("hosted", s.Hosted != nil, "", "hosted")
	only("group", s.Group != nil, "", "group")
	only("quota", s.Quota != nil, "", "hosted")
	only("cache", s.Cache != nil, "", "proxy")
	only("go", s.Go != nil, "go", "proxy")
	only("pypi", s.PyPI != nil, "pypi", "proxy")
	only("generic", s.Generic != nil, "generic", "proxy")
	only("apt", s.Apt != nil, "apt", "")
	only("rpm", s.RPM != nil, "rpm", "")
	only("apk", s.APK != nil, "apk", "")
	only("maven", s.Maven != nil, "maven", "")
	only("maven.require_checksums", s.Maven != nil && s.Maven.RequireChecksums != nil, "maven", "proxy")
	only("terraform", s.Terraform != nil, "terraform", "")
	only("oci", s.OCI != nil, "oci", "")
	if field == "" && s.Type == "proxy" && s.Upstream.URL == "" {
		return "upstream.url", "a proxy needs upstream.url"
	}
	return field, msg
}

func goDuration(s *string, def string) {
	if *s == "" {
		*s = def
	}
	if d, err := parseDuration(*s); err == nil {
		*s = d.String()
	}
}

// setDefault sets *p to def when it is nil.
func setDefault[T any](p **T, def T) {
	if *p == nil {
		*p = &def
	}
}

// setList sets a list the server always answers.
func setList(p *[]string, def ...string) {
	if *p == nil {
		*p = append([]string{}, def...)
	}
}

// omitZero drops a value the server leaves out when it is zero.
func omitZero[T comparable](p **T) {
	var zero T
	if *p != nil && **p == zero {
		*p = nil
	}
}

// omitDuration spells an optional duration as the server does, or drops it
// when it is zero.
func omitDuration(p *string) {
	if d, err := parseDuration(*p); err == nil {
		if *p = d.String(); d == 0 {
			*p = ""
		}
	}
}

func omitEmpty(ps ...*[]string) {
	for _, p := range ps {
		if len(*p) == 0 {
			*p = nil
		}
	}
}

// The defaults of a proxy's upstream that depend on its format (the
// server's applyRepositoryDefaults).
var (
	defaultURLs = map[string]string{
		"go": "https://proxy.golang.org", "cargo": "https://index.crates.io", "maven": "https://repo.maven.apache.org/maven2",
		"nuget": "https://api.nuget.org/v3/index.json", "rubygems": "https://rubygems.org",
		"composer": "https://repo.packagist.org", "conan": "https://center2.conan.io",
	}
	defaultArtifactBytes = map[string]int64{
		"cargo": 50 << 20, "maven": 2 << 30, "conan": 5 << 30, "composer": 500 << 20, "generic": 5 << 30,
	}
)

func defaultArtifactHosts(format, url string) []string {
	switch {
	case format == "pypi":
		return []string{"files.pythonhosted.org"}
	case format == "cargo":
		return []string{"static.crates.io"}
	case format == "go" && strings.HasPrefix(url, "https://proxy.golang.org"):
		return []string{"storage.googleapis.com"}
	case format == "oci" && strings.HasPrefix(url, "https://registry-1.docker.io"):
		return []string{"production.cloudfront.docker.com", "production.cloudflare.docker.com"}
	case format == "composer" && strings.HasPrefix(url, "https://repo.packagist.org"):
		return []string{"api.github.com", "codeload.github.com", "packagist.org"}
	}
	return nil
}

// applyDefaults turns a specification into what the server stores and
// answers for it (its config.MergeRuntimeRepository and
// MarshalRepositoryJSON): defaults filled in, durations in Go's form, and
// the zero values it leaves out left out.
func applyDefaults(s *client.RepositorySpec) {
	switch s.Type {
	case "proxy":
		proxyDefaults(s)
	case "hosted":
		if s.Hosted == nil {
			s.Hosted = &client.HostedSpec{}
		}
		if s.Hosted.Deployment == "" {
			s.Hosted.Deployment = "disable_redeploy"
		}
		limit := int64(512 << 20)
		if s.Format == "oci" {
			limit = 10 << 30
		}
		setDefault(&s.Hosted.MaxUploadBytes, limit)
	}
	setList(&s.Policy)
	formatDefaults(s)
	if g := s.Group; g != nil {
		omitEmpty(&g.Exclusive)
	}
	if q := s.Quota; q != nil {
		omitZero(&q.MaxBytes)
		if len(q.Namespaces) == 0 {
			q.Namespaces = nil
		}
	}
	if c := s.Cache; c != nil {
		omitDuration(&c.EvictInterval)
	}
	if rt := s.Retention; rt != nil {
		omitEmpty(&rt.Packages, &rt.Versions)
		omitZero(&rt.KeepLast)
		omitZero(&rt.KeepLastTags)
		omitZero(&rt.KeepSnapshotBuilds)
		omitZero(&rt.DryRun)
		omitDuration(&rt.OlderThan)
		omitDuration(&rt.UnusedFor)
		omitDuration(&rt.UntaggedAfter)
		if p := rt.Protect; p != nil {
			omitEmpty(&p.Packages, &p.Versions, &p.Tags, &p.Digests)
			omitZero(&p.Builds)
			if reflect.ValueOf(*p).IsZero() {
				rt.Protect = nil
			}
		}
	}
}

func proxyDefaults(s *client.RepositorySpec) {
	if s.Upstream == nil {
		s.Upstream = &client.UpstreamSpec{}
	}
	u := s.Upstream
	if u.URL == "" {
		u.URL = defaultURLs[s.Format]
	}
	goDuration(&u.Timeout, "60s")
	goDuration(&u.MetadataTTL, "5m")
	goDuration(&u.NegativeTTL, "5m")
	goDuration(&u.MaxStale, "24h")
	if u.Breaker == nil {
		u.Breaker = &client.BreakerSpec{}
	}
	setDefault(&u.Breaker.FailureThreshold, 5)
	goDuration(&u.Breaker.OpenFor, "30s")
	setList(&u.ArtifactHosts, defaultArtifactHosts(s.Format, u.URL)...)
	setDefault(&u.MaxMetadataBytes, 0)
	omitZero(&u.MaxArtifactBytes)
	setDefault(&u.MaxArtifactBytes, defaultArtifactBytes[s.Format])
	omitEmpty(&u.TokenRealmHosts, &u.Include, &u.Exclude)
	omitZero(&u.Offline)
	switch {
	case s.Format == "go" && s.Go == nil:
		s.Go = &client.GoSpec{}
	case s.Format == "maven" && s.Maven == nil:
		s.Maven = &client.MavenSpec{}
	case s.Format == "apt" && s.Apt == nil:
		s.Apt = &client.AptSpec{}
	case s.Format == "rpm" && s.RPM == nil:
		s.RPM = &client.RPMSpec{}
	case s.Format == "apk" && s.APK == nil:
		s.APK = &client.APKSpec{}
	}
	if s.Maven != nil {
		setDefault(&s.Maven.RequireChecksums, true)
	}
}

func formatDefaults(s *client.RepositorySpec) {
	if g := s.Go; g != nil {
		setList(&g.PrivatePatterns)
		if g.SumDB == nil || *g.SumDB == (client.SumDBSpec{}) {
			g.SumDB = &client.SumDBSpec{Name: goSumDBName}
		}
		if g.SumDB.Name == goSumDBName {
			if g.SumDB.URL == "" {
				g.SumDB.URL = goSumDBURL
			}
			if g.SumDB.PublicKey == "" {
				g.SumDB.PublicKey = goSumDBKey
			}
		}
	}
	if p := s.PyPI; p != nil {
		omitZero(&p.ProjectList)
	}
	if g := s.Generic; g != nil {
		omitEmpty(&g.Immutable)
		if len(g.Checksums) == 0 {
			g.Checksums = nil
		}
	}
	if a := s.Apt; a != nil {
		setList(&a.Architectures, "amd64")
		for _, l := range []*[]string{&a.Distributions, &a.Flat, &a.Keys, &a.Components, &a.KeyringFiles} {
			setList(l)
		}
		setDefault(&a.CheckValidUntil, true)
		setDefault(&a.Contents, false)
		goDuration(&a.ValidUntil, "0")
	}
	if r := s.RPM; r != nil {
		for _, l := range []*[]string{&r.Keys, &r.Paths, &r.KeyringFiles} {
			setList(l)
		}
		setDefault(&r.VerifyRepomd, true)
		setDefault(&r.FilterMetadata, true)
		setDefault(&r.AllowSHA1, false)
	}
	if a := s.APK; a != nil {
		setList(&a.Keys)
		setList(&a.KeyFiles)
		setDefault(&a.FilterIndex, true)
	}
	if o := s.OCI; o != nil {
		setList(&o.ImmutableTags)
		omitZero(&o.RedirectDownloads)
		omitZero(&o.IndexUpstreamSBOMs)
	}
}

// canonical is the JSON the server stores and answers for spec, which has
// its defaults applied. The server also answers some empty strings, which
// the client's struct leaves out.
func (f *fakeAPI) canonical(spec *client.RepositorySpec) []byte {
	b, err := json.Marshal(spec)
	if err != nil {
		f.t.Errorf("fake: marshal: %v", err)
	}
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		f.t.Errorf("fake: decode: %v", err)
	}
	for block, fields := range map[string][]string{
		"apt": {"component", "signing_key_env"}, "rpm": {"signing_key_env"}, "apk": {"signing_key_env"},
	} {
		if o, ok := m[block].(map[string]any); ok {
			for _, k := range fields {
				if _, set := o[k]; !set {
					o[k] = ""
				}
			}
		}
	}
	if b, err = json.Marshal(m); err != nil {
		f.t.Errorf("fake: marshal: %v", err)
	}
	return b
}

func (f *fakeAPI) answer(w http.ResponseWriter, status int, name string, repo *fakeRepo) {
	writeJSON(w, status, `"`+strconv.FormatInt(repo.version, 10)+`"`, f.repoJSON(name, repo))
}

func fileRepo(name string) map[string]any {
	return map[string]any{
		"name": name, "source": "file", "dry_run": false,
		"config": map[string]any{"name": name, "format": "npm", "type": "hosted"},
	}
}

func (f *fakeAPI) repoJSON(name string, repo *fakeRepo) map[string]any {
	var cfg map[string]any
	_ = json.Unmarshal(repo.spec, &cfg)
	return map[string]any{
		"name": name, "source": "runtime", "dry_run": cfg["dry_run"] == true, "config": cfg,
		"version": repo.version, "created_by": "test-token", "created_at": repo.created,
		"updated_by": "test-token", "updated_at": repo.created, "unknown_future_field": 1,
	}
}

// list answers every repository, the file's then the runtime ones by name.
func (f *fakeAPI) list(w http.ResponseWriter) {
	out := []any{}
	for _, n := range slices.Sorted(maps.Keys(f.fileRepos)) {
		out = append(out, fileRepo(n))
	}
	for _, n := range slices.Sorted(maps.Keys(f.repos)) {
		out = append(out, f.repoJSON(n, f.repos[n]))
	}
	writeJSON(w, http.StatusOK, "", map[string]any{"repositories": out})
}

func writeJSON(w http.ResponseWriter, status int, etag string, body any) {
	w.Header().Set("Content-Type", "application/json")
	if etag != "" {
		w.Header().Set("ETag", etag)
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func (f *fakeAPI) get(w http.ResponseWriter, name string) {
	if f.fileRepos[name] {
		writeJSON(w, http.StatusOK, "", fileRepo(name))
		return
	}
	repo, ok := f.repos[name]
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "", "no repository "+name)
		return
	}
	f.answer(w, http.StatusOK, name, repo)
}

func (f *fakeAPI) create(w http.ResponseWriter, r *http.Request) {
	spec, canon, ok := f.decode(w, r)
	if !ok {
		return
	}
	if _, exists := f.repos[spec.Name]; exists || f.fileRepos[spec.Name] {
		writeError(w, http.StatusConflict, "exists", "name", "repository "+spec.Name+" exists")
		return
	}
	f.generation++
	repo := &fakeRepo{spec: canon, version: f.generation, created: time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)}
	f.repos[spec.Name] = repo
	w.Header().Set("Location", "/api/v1/repositories/"+spec.Name)
	f.answer(w, http.StatusCreated, spec.Name, repo)
}

// precondition checks If-Match: 428 without it, 404 for a missing object.
func (f *fakeAPI) precondition(w http.ResponseWriter, r *http.Request, name string) (*fakeRepo, int64, bool) {
	if f.fileRepos[name] {
		writeError(w, http.StatusConflict, "read_only", "", "defined in the configuration file")
		return nil, 0, false
	}
	im := strings.Trim(r.Header.Get("If-Match"), `"`)
	v, err := strconv.ParseInt(im, 10, 64)
	if im == "" || im == "*" || err != nil {
		writeError(w, http.StatusPreconditionRequired, "precondition_required", "If-Match", "needs If-Match")
		return nil, 0, false
	}
	repo, ok := f.repos[name]
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "", "no repository "+name)
		return nil, 0, false
	}
	return repo, v, true
}

func (f *fakeAPI) replace(w http.ResponseWriter, r *http.Request, name string) {
	repo, v, ok := f.precondition(w, r, name)
	if !ok {
		return
	}
	spec, canon, ok := f.decode(w, r)
	if !ok {
		return
	}
	if spec.Name != name {
		writeError(w, http.StatusBadRequest, "invalid", "name", "a repository cannot be renamed")
		return
	}
	if v != repo.version {
		if bytes.Equal(canon, repo.spec) {
			f.answer(w, http.StatusOK, name, repo) // already applied
			return
		}
		writeError(w, http.StatusPreconditionFailed, "stale", "If-Match", "version is not current")
		return
	}
	f.generation++
	repo.spec, repo.version = canon, f.generation
	f.answer(w, http.StatusOK, name, repo)
}

func (f *fakeAPI) delete(w http.ResponseWriter, r *http.Request, name string) {
	repo, v, ok := f.precondition(w, r, name)
	if !ok {
		return
	}
	if v != repo.version {
		writeError(w, http.StatusPreconditionFailed, "stale", "If-Match", "version is not current")
		return
	}
	for other, o := range f.repos {
		if other != name && bytes.Contains(o.spec, []byte(`"members":`)) && bytes.Contains(o.spec, []byte(`"`+name+`"`)) {
			writeError(w, http.StatusConflict, "in_use", "", "named by group "+other)
			return
		}
	}
	delete(f.repos, name)
	w.WriteHeader(http.StatusNoContent)
}

// change rewrites a stored repository as someone outside Terraform would:
// a new version and, through edit, a different specification.
func (f *fakeAPI) change(name string, edit func(*client.RepositorySpec)) {
	repo := f.repos[name]
	var spec client.RepositorySpec
	if err := json.Unmarshal(repo.spec, &spec); err != nil {
		f.t.Fatal(err)
	}
	edit(&spec)
	applyDefaults(&spec)
	repo.spec = f.canonical(&spec)
	f.generation++
	repo.version = f.generation
}

// lock runs fn under the fake's lock, for test steps that reach into it.
func (f *fakeAPI) lock(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
}
