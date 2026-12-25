package provider

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stowhouse/terraform-provider-stowhouse/internal/client"
)

// fakeNow is the fake's clock: tokens expire relative to it.
var fakeNow = time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)

// fakeObject is a stored runtime rule or federation rule.
type fakeObject struct {
	spec    []byte // canonical JSON of the stored specification
	version int64
}

// fakeCollection is one versioned collection: rules or federation.
type fakeCollection struct {
	path  string // "/api/v1/rules"
	store map[string]*fakeObject
	file  map[string]bool
	// decode validates a body and returns its name and canonical form.
	decode func(f *fakeAPI, w http.ResponseWriter, b []byte) (string, []byte, bool)
	// object is the object's JSON (Rule or FederationRule) around config.
	object func(f *fakeAPI, name string, config map[string]any) map[string]any
	// inUse names what refers to the object, which refuses its delete.
	inUse func(f *fakeAPI, name string) string
}

func (f *fakeAPI) collections() []*fakeCollection {
	return []*fakeCollection{
		{
			path: "/api/v1/rules", store: f.rules, file: f.fileRules, decode: decodeFakeRule,
			object: func(f *fakeAPI, name string, cfg map[string]any) map[string]any {
				return map[string]any{"name": name, "config": cfg, "used_by": f.ruleUsers(name)}
			},
			inUse: func(f *fakeAPI, name string) string { return strings.Join(f.ruleUsers(name), ", ") },
		},
		{
			path: "/api/v1/federation", store: f.federation, file: map[string]bool{}, decode: decodeFakeFederation,
			object: func(_ *fakeAPI, name string, cfg map[string]any) map[string]any {
				// One claim pattern is answered as a string, as the
				// server's YAML-shaped encoding does.
				if claims, ok := cfg["claims"].(map[string]any); ok {
					for k, v := range claims {
						if l, ok := v.([]any); ok && len(l) == 1 {
							claims[k] = l[0]
						}
					}
				}
				return map[string]any{"name": name, "config": cfg, "shadowed": false}
			},
			inUse: func(*fakeAPI, string) string { return "" },
		},
	}
}

// ruleUsers are the repositories whose policy names rule.
func (f *fakeAPI) ruleUsers(rule string) []string {
	users := []string{}
	for _, n := range slices.Sorted(maps.Keys(f.repos)) {
		var s client.RepositorySpec
		if json.Unmarshal(f.repos[n].spec, &s) == nil && slices.Contains(s.Policy, rule) {
			users = append(users, n)
		}
	}
	return users
}

// serveAdmin serves rules, federation and tokens; false for another path.
func (f *fakeAPI) serveAdmin(w http.ResponseWriter, r *http.Request) bool {
	if name, ok := strings.CutPrefix(r.URL.Path, "/api/v1/tokens"); ok {
		f.serveTokens(w, r, strings.TrimPrefix(name, "/"))
		return true
	}
	for _, c := range f.collections() {
		rest, ok := strings.CutPrefix(r.URL.Path, c.path)
		if !ok || (rest != "" && !strings.HasPrefix(rest, "/")) {
			continue
		}
		name, err := url.PathUnescape(strings.TrimPrefix(rest, "/"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid", "name", "bad name")
			return true
		}
		switch {
		case rest == "" && r.Method == http.MethodPost:
			f.createObject(w, r, c)
		case rest != "" && r.Method == http.MethodGet:
			f.getObject(w, c, name)
		case rest != "" && r.Method == http.MethodPut:
			if hook := f.beforeWrite; hook != nil {
				f.beforeWrite = nil
				hook(f)
			}
			f.replaceObject(w, r, c, name)
		case rest != "" && r.Method == http.MethodDelete:
			f.deleteObject(w, r, c, name)
		default:
			writeError(w, http.StatusNotFound, "no_such_endpoint", "", "no such endpoint")
		}
		return true
	}
	return false
}

func (f *fakeAPI) readBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	if r.Header.Get("Content-Type") != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "", "not JSON")
		return nil, false
	}
	b, _ := io.ReadAll(r.Body)
	return b, true
}

func (f *fakeAPI) answerObject(w http.ResponseWriter, status int, c *fakeCollection, name string, o *fakeObject) {
	var cfg map[string]any
	_ = json.Unmarshal(o.spec, &cfg)
	body := c.object(f, name, cfg)
	maps.Copy(body, map[string]any{
		"source": "runtime", "version": o.version, "created_by": "test-token", "created_at": fakeNow,
		"updated_by": "test-token", "updated_at": fakeNow, "unknown_future_field": true,
	})
	writeJSON(w, status, `"`+strconv.FormatInt(o.version, 10)+`"`, body)
}

func (f *fakeAPI) getObject(w http.ResponseWriter, c *fakeCollection, name string) {
	if c.file[name] {
		body := c.object(f, name, map[string]any{"name": name, "type": "osv-malicious", "on_error": "fail-closed", "dry_run": false})
		body["source"] = "file"
		writeJSON(w, http.StatusOK, "", body)
		return
	}
	o, ok := c.store[name]
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "", "no object "+name)
		return
	}
	f.answerObject(w, http.StatusOK, c, name, o)
}

func (f *fakeAPI) createObject(w http.ResponseWriter, r *http.Request, c *fakeCollection) {
	b, ok := f.readBody(w, r)
	if !ok {
		return
	}
	name, canon, ok := c.decode(f, w, b)
	if !ok {
		return
	}
	if _, exists := c.store[name]; exists || c.file[name] {
		writeError(w, http.StatusConflict, "exists", "name", name+" exists")
		return
	}
	f.generation++
	o := &fakeObject{spec: canon, version: f.generation}
	c.store[name] = o
	f.answerObject(w, http.StatusCreated, c, name, o)
}

// objectPrecondition checks If-Match: 428 without it, 404 for a missing
// object.
func (f *fakeAPI) objectPrecondition(w http.ResponseWriter, r *http.Request, c *fakeCollection, name string) (*fakeObject, int64, bool) {
	if c.file[name] {
		writeError(w, http.StatusConflict, "read_only", "", "defined in the configuration file")
		return nil, 0, false
	}
	im := strings.Trim(r.Header.Get("If-Match"), `"`)
	v, err := strconv.ParseInt(im, 10, 64)
	if im == "" || err != nil {
		writeError(w, http.StatusPreconditionRequired, "precondition_required", "If-Match", "needs If-Match")
		return nil, 0, false
	}
	o, ok := c.store[name]
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "", "no object "+name)
		return nil, 0, false
	}
	return o, v, true
}

func (f *fakeAPI) replaceObject(w http.ResponseWriter, r *http.Request, c *fakeCollection, name string) {
	o, v, ok := f.objectPrecondition(w, r, c, name)
	if !ok {
		return
	}
	b, ok := f.readBody(w, r)
	if !ok {
		return
	}
	got, canon, ok := c.decode(f, w, b)
	if !ok {
		return
	}
	if got != name {
		writeError(w, http.StatusBadRequest, "invalid", "name", "cannot be renamed")
		return
	}
	if v != o.version {
		if bytes.Equal(canon, o.spec) {
			f.answerObject(w, http.StatusOK, c, name, o)
			return
		}
		writeError(w, http.StatusPreconditionFailed, "stale", "If-Match", "version is not current")
		return
	}
	f.generation++
	o.spec, o.version = canon, f.generation
	f.answerObject(w, http.StatusOK, c, name, o)
}

func (f *fakeAPI) deleteObject(w http.ResponseWriter, r *http.Request, c *fakeCollection, name string) {
	o, v, ok := f.objectPrecondition(w, r, c, name)
	if !ok {
		return
	}
	if v != o.version {
		writeError(w, http.StatusPreconditionFailed, "stale", "If-Match", "version is not current")
		return
	}
	if users := c.inUse(f, name); users != "" {
		writeError(w, http.StatusConflict, "in_use", "", "named by "+users)
		return
	}
	delete(c.store, name)
	w.WriteHeader(http.StatusNoContent)
}

// changeObject rewrites a stored object as someone outside Terraform would.
func (f *fakeAPI) changeObject(store map[string]*fakeObject, name string, edit func(map[string]any)) {
	o := store[name]
	var m map[string]any
	if err := json.Unmarshal(o.spec, &m); err != nil {
		f.t.Fatal(err)
	}
	edit(m)
	o.spec, _ = json.Marshal(m)
	f.generation++
	o.version = f.generation
}

// ruleBlocks are the runtime rule types and their parameter blocks ("" for
// none), as the server registers them.
var ruleBlocks = map[string]string{
	"osv-malicious": "", "min-age": "", "licence": "licence", "dependency-confusion": "dependency_confusion",
	"vulnerability": "vulnerability", "provenance": "provenance", "signature": "signature",
}

// keptZero are parameter fields the server encodes at their zero value:
// those its structs do not tag omitempty, and pointers (a false
// index_covers_children is not an unset one).
var keptZero = map[string]bool{"max_severity": true, "packages": true, "index_covers_children": true}

// decodeFakeRule validates a RuleSpec as the server does and returns its
// canonical form: on_error and dry_run always present, min_age in Go's
// form, and fields at their zero value left out of the parameter block.
func decodeFakeRule(_ *fakeAPI, w http.ResponseWriter, b []byte) (string, []byte, bool) {
	var spec client.RuleSpec
	if err := json.Unmarshal(b, &spec); err != nil {
		writeError(w, http.StatusBadRequest, "invalid", "", err.Error())
		return "", nil, false
	}
	block, known := ruleBlocks[spec.Type]
	bad := func(field, msg string) (string, []byte, bool) {
		writeError(w, http.StatusBadRequest, "invalid", field, msg)
		return "", nil, false
	}
	switch {
	case !repositoryName.MatchString(spec.Name):
		return bad("name", "bad name")
	case spec.Type == "wasm":
		return bad("type", "only rules in the configuration file may load a WASM module")
	case !known:
		return bad("type", "unknown rule type "+spec.Type)
	case spec.Type == "min-age" && spec.MinAge == "":
		return bad("min_age", "must be positive for type min-age")
	case spec.Type != "min-age" && spec.MinAge != "":
		return bad("min_age", "set only for type min-age")
	case spec.OnError != "" && !slices.Contains(client.OnErrorValues, spec.OnError):
		return bad("on_error", "bad on_error")
	case block != "" && spec.Params[block] == nil:
		return bad(block, "required for type "+spec.Type)
	}
	for k, v := range spec.Params {
		if k != block {
			return bad(k, "set only for its own type")
		}
		dec := json.NewDecoder(bytes.NewReader(v))
		dec.UseNumber()
		var m map[string]any
		if err := dec.Decode(&m); err != nil {
			return bad(k, "must be an object")
		}
		for f, x := range m {
			if isZeroJSON(x) && !keptZero[f] {
				delete(m, f)
			}
		}
		spec.Params[k], _ = json.Marshal(m)
	}
	if spec.OnError == "" {
		spec.OnError = "fail-closed"
	}
	if spec.DryRun == nil {
		spec.DryRun = new(bool)
	}
	goDuration(&spec.MinAge, "")
	if spec.MinAge == "0s" {
		spec.MinAge = ""
	}
	canon, _ := json.Marshal(&spec)
	return spec.Name, canon, true
}

// decodeFakeFederation validates a FederationRuleSpec as the server does
// and returns its canonical form, with the defaults.
func decodeFakeFederation(_ *fakeAPI, w http.ResponseWriter, b []byte) (string, []byte, bool) {
	var spec client.FederationRuleSpec
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&spec); err != nil {
		writeError(w, http.StatusBadRequest, "invalid", "", err.Error())
		return "", nil, false
	}
	if spec.Scopes == nil {
		spec.Scopes = []string{client.ScopeRead}
	}
	if msg, field := fakeGrants(spec.Repositories, spec.Scopes, spec.Paths); msg != "" {
		writeError(w, http.StatusBadRequest, "invalid", field, msg)
		return "", nil, false
	}
	switch {
	case !strings.HasPrefix(spec.Issuer, "https://"):
		writeError(w, http.StatusBadRequest, "invalid", "issuer", "must be https")
		return "", nil, false
	case len(spec.Claims) == 0:
		writeError(w, http.StatusBadRequest, "invalid", "claims", "at least one claim")
		return "", nil, false
	}
	goDuration(&spec.MaxTokenLifetime, "1h")
	canon, _ := json.Marshal(&spec)
	return spec.Name, canon, true
}

// fakeGrants is the server's grants validation, reduced to what the tests
// need: a message and field for the first problem.
func fakeGrants(repos, scopes, paths []string) (msg, field string) {
	all := len(repos) == 1 && repos[0] == client.AllRepositories
	switch {
	case len(repos) == 0:
		return "required", "repositories"
	case len(scopes) == 0:
		return "must not be empty", "scopes"
	case len(paths) > 0 && (slices.Contains(scopes, client.ScopeAdmin) || slices.Contains(scopes, client.ScopeViewer)):
		return "must be empty with the admin or viewer scope", "paths"
	case len(paths) > 0 && slices.Contains(scopes, client.ScopeReplicate):
		return "replicate copies whole repositories", "scopes"
	case !all && (slices.Contains(scopes, client.ScopeAdmin) || slices.Contains(scopes, client.ScopeViewer)):
		return `repositories must be ["*"]`, "scopes"
	}
	for _, s := range scopes {
		if !slices.Contains(client.Scopes, s) {
			return "unknown scope " + s, "scopes"
		}
	}
	return "", ""
}

func (f *fakeAPI) serveTokens(w http.ResponseWriter, r *http.Request, name string) {
	switch {
	case name == "" && r.Method == http.MethodGet:
		out := []client.Token{}
		for _, n := range slices.Sorted(maps.Keys(f.tokens)) {
			out = append(out, f.tokenNow(n))
		}
		writeJSON(w, http.StatusOK, "", map[string]any{"tokens": out})
	case name == "" && r.Method == http.MethodPost:
		f.createToken(w, r)
	case name != "" && (r.Method == http.MethodGet || r.Method == http.MethodDelete):
		t, ok := f.tokens[name]
		if !ok {
			writeError(w, http.StatusNotFound, "not_found", "", "no token "+name)
			return
		}
		if r.Method == http.MethodDelete && t.RevokedAt.IsZero() {
			t.RevokedAt = fakeNow
		}
		writeJSON(w, http.StatusOK, "", f.tokenNow(name))
	default:
		writeError(w, http.StatusNotFound, "no_such_endpoint", "", "no such endpoint")
	}
}

// tokenNow is the token name as the server shows it now.
func (f *fakeAPI) tokenNow(name string) client.Token {
	t := *f.tokens[name]
	t.Active = t.RevokedAt.IsZero() && (t.ExpiresAt.IsZero() || t.ExpiresAt.After(fakeNow))
	return t
}

func (f *fakeAPI) createToken(w http.ResponseWriter, r *http.Request) {
	b, ok := f.readBody(w, r)
	if !ok {
		return
	}
	var req client.TokenRequest
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid", "", err.Error())
		return
	}
	if req.Scopes == nil {
		req.Scopes = []string{client.ScopeRead}
	}
	if req.Paths == nil {
		req.Paths = []string{}
	}
	if msg, field := fakeGrants(req.Repositories, req.Scopes, req.Paths); msg != "" {
		writeError(w, http.StatusBadRequest, "invalid", field, msg)
		return
	}
	t := &client.Token{
		Name: req.Name, Repositories: req.Repositories, Scopes: req.Scopes, Paths: req.Paths, AllowedCIDRs: req.AllowedCIDRs,
		CreatedAt: fakeNow, CreatedBy: "test-token",
	}
	switch {
	case req.ExpiresAt != "" && req.ExpiresIn != "":
		writeError(w, http.StatusBadRequest, "invalid", "expires_in", "set expires_at or expires_in, not both")
		return
	case req.ExpiresAt != "":
		at, err := time.Parse(time.RFC3339, req.ExpiresAt)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid", "expires_at", "must be an RFC 3339 time")
			return
		}
		t.ExpiresAt = at.UTC()
	case req.ExpiresIn == client.ExpiresNever:
	case req.ExpiresIn != "":
		d, err := parseDuration(req.ExpiresIn)
		if err != nil || d <= 0 {
			writeError(w, http.StatusBadRequest, "invalid", "expires_in", "must be a positive duration")
			return
		}
		t.ExpiresAt = fakeNow.Add(d)
	case f.tokenLifetime > 0:
		t.ExpiresAt = fakeNow.Add(f.tokenLifetime)
	}
	if _, exists := f.tokens[req.Name]; exists {
		writeError(w, http.StatusConflict, "exists", "name", "token "+req.Name+" exists")
		return
	}
	f.tokens[req.Name] = t
	f.secrets++
	w.Header().Set("Location", "/api/v1/tokens/"+req.Name)
	writeJSON(w, http.StatusCreated, "", client.CreatedToken{Token: f.tokenNow(req.Name), Secret: fmt.Sprintf("stw_secret%d", f.secrets)})
}
