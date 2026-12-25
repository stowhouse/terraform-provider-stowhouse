package client

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// licenceRule is a getRule 200 body as the contract's Rule schema shapes it.
const licenceRule = `{
  "name": "licences", "source": "runtime",
  "config": {"name": "licences", "type": "licence", "on_error": "fail-closed", "dry_run": false,
             "licence": {"deny": ["GPL-3.0-only"]}, "future": null},
  "used_by": ["npm-internal"], "version": 4,
  "created_by": "admin", "created_at": "2026-11-01T10:00:00Z", "a_future_field": 1
}`

func TestRules(t *testing.T) {
	c, rec := server(t, http.StatusOK, `"4"`, licenceRule)
	r, err := c.GetRule(context.Background(), "licences")
	if err != nil {
		t.Fatal(err)
	}
	if rec.path != "/api/v1/rules/licences" || r.Version != 4 || r.UsedBy[0] != "npm-internal" || r.Config.OnError != "fail-closed" {
		t.Errorf("got %s %+v", rec.path, r)
	}
	if string(r.Config.Params["licence"]) != `{"deny": ["GPL-3.0-only"]}` || len(r.Config.Params) != 1 || *r.Config.DryRun {
		t.Errorf("params %v", r.Config.Params)
	}

	c, rec = server(t, http.StatusCreated, `"1"`, strings.Replace(licenceRule, `"version": 4,`, "", 1))
	spec := &RuleSpec{Name: "licences", Type: "licence", Params: map[string]json.RawMessage{"licence": json.RawMessage(`{"deny":["GPL-3.0-only"]}`)}}
	r, err = c.CreateRule(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"licence":{"deny":["GPL-3.0-only"]},"name":"licences","type":"licence"}`; rec.body != want || rec.method != http.MethodPost || r.Version != 1 {
		t.Errorf("POST %s body %s version %d", rec.path, rec.body, r.Version)
	}
	c, rec = server(t, http.StatusOK, `"5"`, licenceRule)
	if _, err := c.ReplaceRule(context.Background(), 4, &RuleSpec{Name: "licences", Type: "osv-malicious"}); err != nil {
		t.Fatal(err)
	}
	if rec.method != http.MethodPut || rec.ifMatch != `"4"` || rec.body != `{"name":"licences","type":"osv-malicious"}` {
		t.Errorf("PUT %s If-Match %q body %s", rec.path, rec.ifMatch, rec.body)
	}
	c, rec = server(t, http.StatusNoContent, "", "")
	if err := c.DeleteRule(context.Background(), "licences", 5); err != nil || rec.ifMatch != `"5"` {
		t.Errorf("DELETE %v If-Match %q", err, rec.ifMatch)
	}
	if _, err := c.ReplaceRule(context.Background(), 0, spec); err == nil {
		t.Error("replace without a version")
	}
	if err := c.DeleteRule(context.Background(), "x", 0); err == nil {
		t.Error("delete without a version")
	}
	for _, bad := range []map[string]json.RawMessage{{"type": json.RawMessage(`{}`)}, {"licence": json.RawMessage(`{`)}} {
		if _, err := json.Marshal(RuleSpec{Name: "x", Params: bad}); err == nil {
			t.Errorf("marshal of %v", bad)
		}
	}
	var s RuleSpec
	if err := json.Unmarshal([]byte(`[1]`), &s); err == nil {
		t.Error("unmarshal of a list")
	}
	if err := json.Unmarshal([]byte(`{"name":1}`), &s); err == nil {
		t.Error("unmarshal of a numeric name")
	}
}

const githubRule = `{
  "name": "ci", "source": "runtime", "shadowed": false,
  "config": {"name": "ci", "issuer": "https://token.actions.githubusercontent.com", "audience": "stowhouse",
             "max_token_lifetime": "1h0m0s", "claims": {"repository_owner": "acme", "ref": ["refs/heads/main", "refs/tags/*"]},
             "repositories": ["*"], "scopes": ["read"]}
}`

func TestFederationRules(t *testing.T) {
	c, rec := server(t, http.StatusOK, `"2"`, githubRule)
	r, err := c.GetFederationRule(context.Background(), "ci")
	if err != nil {
		t.Fatal(err)
	}
	if rec.path != "/api/v1/federation/ci" || r.Version != 2 || r.Config.MaxTokenLifetime != "1h0m0s" {
		t.Errorf("got %s %+v", rec.path, r)
	}
	if got := r.Config.Claims; len(got["repository_owner"]) != 1 || got["repository_owner"][0] != "acme" || len(got["ref"]) != 2 {
		t.Errorf("claims %v", got)
	}
	c, rec = server(t, http.StatusCreated, `"1"`, githubRule)
	spec := &FederationRuleSpec{Name: "ci", Issuer: "https://idp", Audience: "a", Claims: map[string]ClaimPatterns{"sub": {"x"}}, Repositories: []string{"*"}}
	if _, err := c.CreateFederationRule(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	if want := `{"name":"ci","issuer":"https://idp","audience":"a","claims":{"sub":["x"]},"repositories":["*"]}`; rec.body != want || rec.path != "/api/v1/federation" {
		t.Errorf("POST %s body %s", rec.path, rec.body)
	}
	c, rec = server(t, http.StatusOK, `"3"`, githubRule)
	if _, err := c.ReplaceFederationRule(context.Background(), 2, spec); err != nil || rec.ifMatch != `"2"` || rec.method != http.MethodPut {
		t.Errorf("PUT %v If-Match %q", err, rec.ifMatch)
	}
	c, rec = server(t, http.StatusNoContent, "", "")
	if err := c.DeleteFederationRule(context.Background(), "ci", 3); err != nil || rec.ifMatch != `"3"` {
		t.Errorf("DELETE %v If-Match %q", err, rec.ifMatch)
	}
	if _, err := c.ReplaceFederationRule(context.Background(), 0, spec); err == nil {
		t.Error("replace without a version")
	}
	if err := c.DeleteFederationRule(context.Background(), "ci", 0); err == nil {
		t.Error("delete without a version")
	}
	var p ClaimPatterns
	if err := json.Unmarshal([]byte(`3`), &p); err == nil {
		t.Error("claim patterns from a number")
	}
	if err := json.Unmarshal([]byte(`null`), &p); err != nil || p == nil || len(p) != 0 {
		t.Errorf("claim patterns from null: %v %v", p, err)
	}
}

const ciRobot = `{"name": "ci", "repositories": ["npm"], "scopes": ["read"], "paths": [],
  "created_at": "2026-11-27T12:00:00Z", "created_by": "admin", "active": true%s}`

func TestTokens(t *testing.T) {
	c, rec := server(t, http.StatusCreated, "", strings.Replace(ciRobot, "%s", `, "token": "stw_x"`, 1))
	ct, err := c.CreateToken(context.Background(), &TokenRequest{Name: "ci", Repositories: []string{"npm"}, ExpiresIn: "30d"})
	if err != nil {
		t.Fatal(err)
	}
	if ct.Secret != "stw_x" || ct.Name != "ci" || !ct.Active || rec.ifMatch != "" {
		t.Errorf("created %+v", ct)
	}
	if want := `{"name":"ci","repositories":["npm"],"expires_in":"30d"}`; rec.body != want || rec.path != "/api/v1/tokens" {
		t.Errorf("POST %s body %s", rec.path, rec.body)
	}
	c, rec = server(t, http.StatusOK, "", strings.Replace(ciRobot, "%s", "", 1))
	tok, err := c.GetToken(context.Background(), "ci")
	if err != nil || rec.path != "/api/v1/tokens/ci" || tok.CreatedBy != "admin" {
		t.Errorf("get %v %s %+v", err, rec.path, tok)
	}
	c, _ = server(t, http.StatusOK, "", `{"tokens": [`+strings.Replace(ciRobot, "%s", "", 1)+`]}`)
	list, err := c.ListTokens(context.Background())
	if err != nil || len(list) != 1 {
		t.Errorf("list %v %v", list, err)
	}
	c, rec = server(t, http.StatusOK, "", strings.Replace(strings.Replace(ciRobot, "%s", `, "revoked_at": "2026-11-28T00:00:00Z"`, 1), `"active": true`, `"active": false`, 1))
	tok, err = c.RevokeToken(context.Background(), "ci")
	if err != nil || rec.method != http.MethodDelete || rec.ifMatch != "" || tok.Active || tok.RevokedAt.IsZero() {
		t.Errorf("revoke %v %s %+v", err, rec.method, tok)
	}
	c, _ = server(t, http.StatusOK, "", `{"repositories": [`+proxyRepository+`]}`)
	repos, err := c.ListRepositories(context.Background())
	if err != nil || len(repos) != 1 || repos[0].Version != 3 {
		t.Errorf("list repositories %v %v", repos, err)
	}

	// Every call reports API errors.
	c, _ = server(t, http.StatusForbidden, "", `{"error":"viewer","code":"forbidden"}`)
	ctx := context.Background()
	for _, call := range []func() error{
		func() error { _, err := c.CreateToken(ctx, &TokenRequest{}); return err },
		func() error { _, err := c.GetToken(ctx, "x"); return err },
		func() error { _, err := c.ListTokens(ctx); return err },
		func() error { _, err := c.RevokeToken(ctx, "x"); return err },
		func() error { _, err := c.ListRepositories(ctx); return err },
		func() error { _, err := c.GetRule(ctx, "x"); return err },
		func() error { _, err := c.CreateRule(ctx, &RuleSpec{}); return err },
		func() error { _, err := c.ReplaceRule(ctx, 1, &RuleSpec{}); return err },
		func() error { _, err := c.GetFederationRule(ctx, "x"); return err },
		func() error { _, err := c.CreateFederationRule(ctx, &FederationRuleSpec{}); return err },
		func() error { _, err := c.ReplaceFederationRule(ctx, 1, &FederationRuleSpec{}); return err },
	} {
		if err := call(); !HasCode(err, CodeForbidden) {
			t.Errorf("got %v", err)
		}
	}
}
