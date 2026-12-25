package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/stowhouse/terraform-provider-stowhouse/internal/client"
)

const licenceRule = `{"name":"licences","type":"licence","on_error":"fail-open",
 "parameters":"{\n  \"licence\": {\"deny\": [\"GPL-3.0-only\"], \"allow\": [], \"on_unknown\": \"%s\"}\n}"}`

func TestDriverRuleLifecycle(t *testing.T) {
	f := newFakeAPI(t)
	d := newDriverFor(t, f, "stowhouse_rule")
	null := tftypes.NewValue(d.typ, nil)

	// The server drops "allow": [] and reorders the keys; the configured
	// spelling stays in state and the next plan is empty.
	d.setConfig(strings.Replace(licenceRule, "%s", "deny", 1))
	state, diags := d.apply(null)
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, state, map[string]string{
		"id": "licences", "version": "1", "source": "runtime", "on_error": "fail-open", "dry_run": "false",
		"min_age": "<null>", "used_by": "[]", "created_at": "2026-11-27T12:00:00Z",
	})
	if p := attrAt(state, "parameters"); !strings.Contains(p, `"allow": []`) {
		t.Errorf("parameters not kept as configured: %s", p)
	}

	// A change of the parameters updates the rule at its version.
	d.setConfig(strings.Replace(licenceRule, "%s", "warn", 1))
	state, diags = d.apply(state)
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, state, map[string]string{"version": "2"})

	// Changed outside Terraform: refresh shows the server's spelling, and
	// the apply puts the configuration back.
	f.lock(func() {
		f.changeObject(f.rules, "licences", func(m map[string]any) { m["licence"] = map[string]any{"deny": []any{"AGPL-3.0-only"}} })
	})
	state = d.read(state)
	if p := attrAt(state, "parameters"); !strings.Contains(p, "AGPL") {
		t.Errorf("refresh did not show the change: %s", p)
	}
	if state, diags = d.apply(state); diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, state, map[string]string{"version": "4"})

	// Changed between refresh and apply: 412, nothing overwritten.
	d.setConfig(strings.Replace(licenceRule, "%s", "allow", 1))
	f.lock(func() {
		f.beforeWrite = func(f *fakeAPI) {
			f.changeObject(f.rules, "licences", func(m map[string]any) { m["on_error"] = "fail-closed" })
		}
	})
	_, diags = d.apply(state)
	expectDiag(t, diags, `Rule "licences" changed outside Terraform`)

	// A repository naming the rule: used_by shows it, and the rule cannot
	// be deleted first.
	r := newDriver(t, f)
	r.setConfig(`{"name":"npm-internal","format":"npm","type":"hosted","policy":["licences"]}`)
	repo, diags := r.apply(tftypes.NewValue(r.typ, nil))
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	state = d.read(state)
	expect(t, state, map[string]string{"used_by": "[npm-internal]"})
	expectDiag(t, d.destroy(state), "name this rule in their policy")
	if diags := r.destroy(repo); hasError(diags) {
		t.Fatal(diagText(diags))
	}

	// Import by name: the server's spelling of the parameters.
	imported, diags := d.importState("licences")
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, imported, map[string]string{"name": "licences", "type": "licence", "on_error": "fail-closed"})
	if p := attrAt(imported, "parameters"); !strings.HasPrefix(p, `{"licence":`) {
		t.Errorf("imported parameters: %s", p)
	}

	// Deleted outside Terraform: dropped from state at refresh.
	f.lock(func() { delete(f.rules, "licences") })
	if gone := d.read(state); !gone.IsNull() {
		t.Fatalf("read of a deleted rule: %s", gone)
	}
	if diags := d.destroy(state); hasError(diags) {
		t.Fatal(diagText(diags))
	}
}

func TestDriverMinAgeRuleAndValidation(t *testing.T) {
	f := newFakeAPI(t)
	f.fileRules["from-file"] = true
	d := newDriverFor(t, f, "stowhouse_rule")
	null := tftypes.NewValue(d.typ, nil)

	d.setConfig(`{"name":"min-age","type":"min-age","min_age":"7d"}`)
	state, diags := d.apply(null)
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, state, map[string]string{"min_age": "7d", "on_error": "fail-closed", "parameters": "<null>"})
	imported, diags := d.importState("min-age")
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, imported, map[string]string{"min_age": "168h0m0s"})

	for js, want := range map[string]string{
		`{"name":"a","type":"min-age"}`:                                        "Required for type min-age",
		`{"name":"a","type":"min-age","min_age":"0"}`:                          "Must be positive",
		`{"name":"a","type":"osv-malicious","min_age":"1d"}`:                   "Set only for type min-age",
		`{"name":"a","type":"wasm","parameters":"{\"wasm\":{}}"}`:              "configuration file may load a WASM module",
		`{"name":"a","type":"osv-malicious","on_error":"ignore"}`:              "must be one of: fail-open, fail-closed",
		`{"name":"a","type":"licence","parameters":"[1]"}`:                     "Invalid JSON",
		`{"name":"a","type":"licence","parameters":"{} {}"}`:                   "Invalid JSON",
		`{"name":"a","type":"licence","parameters":"{}"}`:                      "Holds no parameter block",
		`{"name":"a","type":"licence","parameters":"{\"dry_run\":{}}"}`:        "field of the rule itself",
		`{"name":"a","type":"licence","parameters":"{\"licence\":[\"MIT\"]}"}`: "must be a JSON object",
		`{"name":"A","type":"licence"}`:                                        "Invalid repository name",
	} {
		if _, diags := d.validate(js); !strings.Contains(diagText(diags), want) {
			t.Errorf("%s: diagnostics %q do not mention %q", js, diagText(diags), want)
		}
	}

	// The server's own refusal comes back with its field.
	d.setConfig(`{"name":"v","type":"vulnerability"}`)
	_, diags = d.apply(null)
	expectDiag(t, diags, "(field vulnerability)")

	_, diags = d.importState("from-file")
	expectDiag(t, diags, "defined in the server's configuration file")
	d.setConfig(`{"name":"from-file","type":"osv-malicious"}`)
	_, diags = d.apply(null)
	expectDiag(t, diags, `Rule "from-file" already exists`)
}

const githubRule = `{"name":"ci","issuer":"https://token.actions.githubusercontent.com","audience":"https://stowhouse.example.com",
 "claims":{"repository_owner":["acme"],"ref":["refs/heads/main","refs/tags/*"]},
 "repositories":["npm-internal"],"scopes":%s,"max_token_lifetime":"30m"}`

func TestDriverFederationRuleLifecycle(t *testing.T) {
	f := newFakeAPI(t)
	d := newDriverFor(t, f, "stowhouse_federation_rule")
	null := tftypes.NewValue(d.typ, nil)

	d.setConfig(strings.Replace(githubRule, "%s", `["read","write"]`, 1))
	state, diags := d.apply(null)
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, state, map[string]string{
		"id": "ci", "version": "1", "max_token_lifetime": "30m", "shadowed": "false", "paths": "<null>",
		"claims": "map[ref:[refs/heads/main refs/tags/*] repository_owner:[acme]]",
	})

	// Scopes left out of the configuration take the server's default.
	d.setConfig(strings.Replace(strings.Replace(githubRule, `,"scopes":%s`, "", 1), `"acme"`, `"acme","acme-labs"`, 1))
	state, diags = d.apply(state)
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, state, map[string]string{"version": "2", "max_token_lifetime": "30m", "scopes": "[read]"})

	// Drift between refresh and apply.
	d.setConfig(strings.Replace(githubRule, "%s", `["read"]`, 1))
	f.lock(func() {
		f.beforeWrite = func(f *fakeAPI) {
			f.changeObject(f.federation, "ci", func(m map[string]any) { m["audience"] = "other" })
		}
	})
	_, diags = d.apply(state)
	expectDiag(t, diags, `Federation rule "ci" changed outside Terraform`)
	state = d.read(state)
	expect(t, state, map[string]string{"audience": "other", "version": "3"})
	if state, diags = d.apply(state); diags != nil {
		t.Fatal(diagText(diags))
	}

	imported, diags := d.importState("ci")
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, imported, map[string]string{"claims": "map[ref:[refs/heads/main refs/tags/*] repository_owner:[acme]]", "scopes": "[read]"})
	_, diags = d.apply(null)
	expectDiag(t, diags, `Federation rule "ci" already exists`)

	f.lock(func() { delete(f.federation, "ci") })
	if gone := d.read(state); !gone.IsNull() {
		t.Fatalf("read of a deleted rule: %s", gone)
	}
	if diags := d.destroy(state); hasError(diags) {
		t.Fatal(diagText(diags))
	}

	base := `{"name":"x","issuer":%q,"audience":"stowhouse","claims":%s,"repositories":%s,"scopes":%s,"paths":%s}`
	for _, c := range []struct{ issuer, claims, repos, scopes, paths, want string }{
		{"http://idp.example", `{"sub":["a"]}`, `["*"]`, `["read"]`, `null`, "Invalid URL"},
		{"http://127.0.0.1:8080", `{}`, `["*"]`, `["read"]`, `null`, "At least one claim"},
		{"https://idp", `{"aud":["a"]}`, `["*"]`, `["read"]`, `null`, "checked by the rule's own fields"},
		{"https://idp", `{"sub":[]}`, `["*"]`, `["read"]`, `null`, "at least one pattern"},
		{"https://idp", `{"sub":["a"]}`, `["npm"]`, `["admin"]`, `null`, `repositories must be ["*"]`},
		{"https://idp", `{"sub":["a"]}`, `["*"]`, `["viewer"]`, `["a/*"]`, "Must be empty with the admin or viewer scope"},
		{"https://idp", `{"sub":["a"]}`, `["npm"]`, `["replicate"]`, `["a/*"]`, "copies whole repositories"},
	} {
		js := fmt.Sprintf(base, c.issuer, c.claims, c.repos, c.scopes, c.paths)
		if _, diags := d.validate(js); !strings.Contains(diagText(diags), c.want) {
			t.Errorf("%s: diagnostics %q do not mention %q", js, diagText(diags), c.want)
		}
	}
}

func TestDriverRobotTokenLifecycle(t *testing.T) {
	f := newFakeAPI(t)
	d := newDriverFor(t, f, "stowhouse_robot_token")
	null := tftypes.NewValue(d.typ, nil)

	d.setConfig(`{"name":"ci","repositories":["npm-internal"],"scopes":["read","write"],"expires_at":"2027-01-31T01:00:00+01:00"}`)
	// The token is unknown in the plan: it exists only once created.
	planned, diags := d.plan(null)
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, planned, map[string]string{"token": "<unknown>", "paths": "<unknown>"})
	state, diags := d.apply(null)
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, state, map[string]string{
		"id": "ci", "token": "stw_secret1", "active": "true", "paths": "[]", "scopes": "[read write]",
		"expires_at": "2027-01-31T01:00:00+01:00", "created_by": "test-token", "revoked_at": "<null>",
	})
	// Kept through a refresh, which the server answers without it.
	state = d.read(state)
	expect(t, state, map[string]string{"token": "stw_secret1"})

	// Every argument replaces the token, which needs a new name: the server
	// would refuse the old one after it was revoked.
	d.setConfig(`{"name":"ci","repositories":["npm-internal"],"scopes":["read"],"expires_at":"2027-01-31T01:00:00+01:00"}`)
	_, diags = d.plan(state)
	expectDiag(t, diags, "This plan changes scopes")
	d.setConfig(`{"name":"ci-2","repositories":["npm-internal"],"scopes":["read"],"expires_at":"2027-01-31T01:00:00+01:00"}`)
	_, replace, diags := d.planReplace(state)
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	if strings.Join(replace, ",") != `AttributeName("name"),AttributeName("scopes")` {
		t.Errorf("replace %v", replace)
	}

	// Import by name: everything but the token itself.
	imported, diags := d.importState("ci")
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, imported, map[string]string{"token": "<null>", "expires_at": "2027-01-31T00:00:00Z", "scopes": "[read write]"})

	// Revoked outside Terraform: gone at refresh; the name is not reused.
	f.lock(func() { f.tokens["ci"].RevokedAt = fakeNow })
	if gone := d.read(state); !gone.IsNull() {
		t.Fatalf("read of a revoked token: %s", gone)
	}
	d.setConfig(`{"name":"ci","repositories":["npm-internal"]}`)
	_, diags = d.apply(null)
	expectDiag(t, diags, "never reused")

	// Destroy revokes; a token already gone is fine.
	d.setConfig(`{"name":"deploy","repositories":["*"],"scopes":["viewer"],"expires_in":"30d"}`)
	state, diags = d.apply(null)
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, state, map[string]string{"expires_in": "30d", "expires_at": "2026-12-27T12:00:00Z", "token": "stw_secret2"})
	if diags := d.destroy(state); hasError(diags) {
		t.Fatal(diagText(diags))
	}
	f.lock(func() {
		if f.tokens["deploy"].RevokedAt.IsZero() {
			t.Error("destroy did not revoke the token")
		}
		delete(f.tokens, "deploy")
	})
	if diags := d.destroy(state); hasError(diags) {
		t.Fatal(diagText(diags))
	}

	for js, want := range map[string]string{
		`{"name":"a","repositories":["npm"],"scopes":["admin"]}`:                                    `repositories must be ["*"]`,
		`{"name":"a","repositories":["*"],"scopes":["viewer"],"paths":["x/*"]}`:                     "Must be empty with the admin or viewer scope",
		`{"name":"a","repositories":["npm"],"scopes":["replicate"],"paths":["x/*"]}`:                "copies whole repositories",
		`{"name":"a","repositories":["npm"],"scopes":["root"]}`:                                     "must be one of: read, write",
		`{"name":"a","repositories":["npm"],"scopes":["read","read"]}`:                              "listed twice",
		`{"name":"a","repositories":["npm"],"scopes":[]}`:                                           "omit it for the default",
		`{"name":"a","repositories":[]}`:                                                            "Required: repository names",
		`{"name":"a","repositories":["*","npm"]}`:                                                   "must be the only entry",
		`{"name":"a","repositories":["npm","npm"]}`:                                                 "listed twice",
		`{"name":"a","repositories":["Bad"]}`:                                                       "Invalid repository name",
		`{"name":"a","repositories":["npm"],"paths":["@acme//x"]}`:                                  "empty segment",
		`{"name":"a","repositories":["npm"],"paths":["a","a"]}`:                                     "listed twice",
		`{"name":"a","repositories":["npm"],"expires_at":"tomorrow"}`:                               "RFC 3339",
		`{"name":"a","repositories":["npm"],"expires_in":"0"}`:                                      "positive duration",
		`{"name":"a","repositories":["npm"],"expires_in":"1d","expires_at":"2027-01-01T00:00:00Z"}`: "not both",
	} {
		if _, diags := d.validate(js); !strings.Contains(diagText(diags), want) {
			t.Errorf("%s: diagnostics %q do not mention %q", js, diagText(diags), want)
		}
	}
}

func TestDriverRepositoryDataSources(t *testing.T) {
	f := newFakeAPI(t)
	f.fileRepos["from-file"] = true
	r := newDriver(t, f)
	r.setConfig(`{"name":"npmjs","format":"npm","type":"proxy","upstream":{"url":"https://registry.npmjs.org"},
	 "retention":{"protect":{"dist_tags":["latest"]}}}`)
	if _, diags := r.apply(tftypes.NewValue(r.typ, nil)); diags != nil {
		t.Fatal(diagText(diags))
	}
	r.setConfig(`{"name":"generic","format":"generic","type":"hosted"}`)
	if _, diags := r.apply(tftypes.NewValue(r.typ, nil)); diags != nil {
		t.Fatal(diagText(diags))
	}

	one, diags := readData(t, f, "stowhouse_repository", `{"name":"npmjs"}`)
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, one, map[string]string{
		"id": "npmjs", "format": "npm", "upstream.metadata_ttl": "5m0s", "version": "1", "source": "runtime",
		"retention.protect.dist_tags": "[latest]", "problem": "<null>",
	})
	file, diags := readData(t, f, "stowhouse_repository", `{"name":"from-file"}`)
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, file, map[string]string{"source": "file", "type": "hosted", "version": "0"})
	_, diags = readData(t, f, "stowhouse_repository", `{"name":"missing"}`)
	expectDiag(t, diags, `no repository named "missing"`)

	for js, want := range map[string]string{
		`{}`:                                   "[from-file generic npmjs]",
		`{"format":"npm"}`:                     "[from-file npmjs]",
		`{"type":"hosted"}`:                    "[from-file generic]",
		`{"type":"group"}`:                     "[]",
		`{"format":"generic","type":"hosted"}`: "[generic]",
	} {
		list, diags := readData(t, f, "stowhouse_repositories", js)
		if diags != nil {
			t.Fatal(diagText(diags))
		}
		expect(t, list, map[string]string{"names": want})
	}
	_, diags = readData(t, f, "stowhouse_repositories", `{"format":"svn"}`)
	expectDiag(t, diags, "must be one of")
}

// An explicit false the server keeps (a pointer it does not omit) is a
// change from unset: planned, sent and stored.
func TestDriverRuleExplicitFalse(t *testing.T) {
	f := newFakeAPI(t)
	d := newDriverFor(t, f, "stowhouse_rule")
	d.setConfig(`{"name":"sig","type":"signature","parameters":"{\"signature\":{\"keys\":[\"k\"]}}"}`)
	state, diags := d.apply(tftypes.NewValue(d.typ, nil))
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	d.setConfig(`{"name":"sig","type":"signature","parameters":"{\"signature\":{\"keys\":[\"k\"],\"index_covers_children\":false}}"}`)
	planned, diags := d.plan(state)
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	if planned.Equal(state) {
		t.Fatal("unset to an explicit false planned no change")
	}
	if state, diags = d.apply(state); diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, state, map[string]string{"version": "2"})
	f.lock(func() {
		if !strings.Contains(string(f.rules["sig"].spec), `"index_covers_children":false`) {
			t.Errorf("explicit false not sent: %s", f.rules["sig"].spec)
		}
	})
}

// Removing scopes or paths asks for the server's default, so it replaces a
// token that holds something else, and leaves alone one that holds the
// default. A replacement under the same name fails the plan. Removing the
// expiry keeps the one the token has.
func TestDriverRobotTokenRemovalReplaces(t *testing.T) {
	f := newFakeAPI(t)
	d := newDriverFor(t, f, "stowhouse_robot_token")
	d.setConfig(`{"name":"ci","repositories":["npm"],"scopes":["read","write"],"paths":["@acme/*"],"expires_at":"2027-01-31T00:00:00Z"}`)
	state, diags := d.apply(tftypes.NewValue(d.typ, nil))
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	for cfg, want := range map[string]string{
		`"repositories":["npm"],"paths":["@acme/*"],"expires_at":"2027-01-31T00:00:00Z"`:                                                          "scopes",
		`"repositories":["npm"],"scopes":["read","write"],"expires_at":"2027-01-31T00:00:00Z"`:                                                    "paths",
		`"repositories":["npm"],"scopes":["read","write"],"paths":["@acme/*"],"expires_in":"30d"`:                                                 "expires_in",
		`"repositories":["npm"],"scopes":["read","write"],"paths":["@acme/*"],"expires_at":"2027-01-31T00:00:00Z","allowed_cidrs":["10.0.0.0/8"]`: "allowed_cidrs",
		`"repositories":["npm"],"scopes":["read","write"],"paths":["@acme/*"]`:                                                                    "",
		`"repositories":["npm"],"scopes":["read","write"],"paths":["@acme/*"],"expires_at":"2027-01-31T00:00:00Z"`:                                "",
	} {
		d.setConfig(`{"name":"ci",` + cfg + `}`)
		if want == "" {
			d.expectNoChanges(state)
			continue
		}
		_, diags := d.plan(state)
		expectDiag(t, diags, "This plan changes "+want+",")
		d.setConfig(`{"name":"ci-2",` + cfg + `}`)
		planned, replace, diags := d.planReplace(state)
		if diags != nil {
			t.Fatal(diagText(diags))
		}
		if !slices.Contains(replace, `AttributeName("`+want+`")`) {
			t.Errorf("%s: replace %q lacks %q", cfg, replace, want)
		}
		switch want {
		case "scopes":
			expect(t, planned, map[string]string{"scopes": "[read]"})
		case "paths":
			expect(t, planned, map[string]string{"paths": "[]"})
		}
	}

	// A token holding the defaults: removing the arguments changes nothing.
	d.setConfig(`{"name":"plain","repositories":["npm"],"scopes":["read"],"paths":[]}`)
	plain, diags := d.apply(tftypes.NewValue(d.typ, nil))
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	d.setConfig(`{"name":"plain","repositories":["npm"]}`)
	d.expectNoChanges(plain)
	imported, diags := d.importState("plain")
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	d.expectNoChanges(imported)
}

// A server with a default lifetime gives a token an expiry nobody
// configured. That is not a change: replacing the token would revoke it.
func TestDriverRobotTokenServerDefaultLifetime(t *testing.T) {
	f := newFakeAPI(t)
	f.tokenLifetime = 90 * 24 * time.Hour
	d := newDriverFor(t, f, "stowhouse_robot_token")
	null := tftypes.NewValue(d.typ, nil)
	d.setConfig(`{"name":"ci","repositories":["npm"]}`)
	state, diags := d.apply(null)
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, state, map[string]string{"expires_at": "2027-02-25T12:00:00Z", "allowed_cidrs": "<null>"})

	d.setConfig(`{"name":"forever","repositories":["npm"],"expires_in":"never","allowed_cidrs":["10.0.0.0/8"]}`)
	state, diags = d.apply(null)
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, state, map[string]string{"expires_at": "<null>", "expires_in": "never", "allowed_cidrs": "[10.0.0.0/8]"})
	// Taking expires_in out is an update in place that changes no token.
	d.setConfig(`{"name":"forever","repositories":["npm"],"allowed_cidrs":["10.0.0.0/8"]}`)
	if state, diags = d.apply(state); diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, state, map[string]string{"expires_in": "<null>", "expires_at": "<null>", "token": "stw_secret2", "active": "true"})
}

func TestDriverRobotTokenRotatedAndUnmanageable(t *testing.T) {
	f := newFakeAPI(t)
	d := newDriverFor(t, f, "stowhouse_robot_token")
	d.setConfig(`{"name":"ci","repositories":["npm"]}`)
	state, diags := d.apply(tftypes.NewValue(d.typ, nil))
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	f.lock(func() { f.tokens["ci"].RotatedAt = fakeNow })
	resp, err := d.srv.ReadResource(context.Background(), &tfprotov6.ReadResourceRequest{TypeName: d.typeName, CurrentState: d.dv(state)})
	if err != nil || hasError(resp.Diagnostics) || !strings.Contains(diagText(resp.Diagnostics), "rotated outside Terraform") {
		t.Errorf("read of a rotated token: %v %s", err, diagText(resp.Diagnostics))
	}
	f.lock(func() {
		f.tokens["ci"].Grants = []client.TokenGrant{{Repositories: []string{"npm"}, Scopes: []string{"write"}}}
	})
	_, diags = d.importState("ci")
	expectDiag(t, diags, "has grants per repository")
	f.lock(func() { f.tokens["ci"].Grants, f.tokens["ci"].OwnerUserID = nil, 7 })
	_, diags = d.importState("ci")
	expectDiag(t, diags, "belongs to a user")
}

// What the configuration leaves out is the default, not whatever the
// server holds: a widened grant or a rule switched to dry run is a change
// to undo, and so is a setting taken out of the configuration.
func TestDriverUnsetIsTheDefault(t *testing.T) {
	f := newFakeAPI(t)
	d := newDriverFor(t, f, "stowhouse_federation_rule")
	base := `{"name":"ci","issuer":"https://idp.example","audience":"stowhouse","claims":{"sub":["x"]},"repositories":["*"]%s}`
	d.setConfig(strings.Replace(base, "%s", `,"scopes":["admin"],"max_token_lifetime":"2h","allowed_cidrs":["10.0.0.0/8"]`, 1))
	state, diags := d.apply(tftypes.NewValue(d.typ, nil))
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	d.setConfig(strings.Replace(base, "%s", "", 1))
	if state, diags = d.apply(state); diags != nil {
		t.Fatal(diagText(diags))
	}
	want := map[string]string{"scopes": "[read]", "max_token_lifetime": "1h0m0s", "allowed_cidrs": "<null>"}
	expect(t, state, want)
	f.lock(func() {
		f.changeObject(f.federation, "ci", func(m map[string]any) { m["scopes"] = []string{"admin"} })
	})
	if state, diags = d.apply(d.read(state)); diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, state, want)

	// The server reads 0 as unset, which would come back as 1h.
	if _, diags := d.validate(strings.Replace(base, "%s", `,"max_token_lifetime":"0"`, 1)); !strings.Contains(diagText(diags), "must be positive") {
		t.Errorf("a max_token_lifetime of 0: %s", diagText(diags))
	}

	r := newDriverFor(t, f, "stowhouse_rule")
	r.setConfig(`{"name":"age","type":"min-age","min_age":"7d","on_error":"fail-open","dry_run":true,"stages":["publish"],"packages":["@acme/*"]}`)
	if state, diags = r.apply(tftypes.NewValue(r.typ, nil)); diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, state, map[string]string{"stages": "[publish]", "packages": "[@acme/*]", "parameters": "<null>"})
	r.setConfig(`{"name":"age","type":"min-age","min_age":"7d"}`)
	if state, diags = r.apply(state); diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, state, map[string]string{"on_error": "fail-closed", "dry_run": "false", "stages": "<null>", "packages": "<null>"})
	if _, diags := r.validate(`{"name":"age","type":"min-age","min_age":"7d","stages":[]}`); !strings.Contains(diagText(diags), "must not be empty") {
		t.Errorf("empty stages: %s", diagText(diags))
	}
}

// An argument known only after apply may replace the token, so it needs a
// new name too; the same instant spelled differently does not replace it.
func TestDriverRobotTokenUnknownAndRespelledArguments(t *testing.T) {
	f := newFakeAPI(t)
	d := newDriverFor(t, f, "stowhouse_robot_token")
	d.setConfig(`{"name":"ci","repositories":["npm"],"expires_at":"2027-01-31T00:00:00Z"}`)
	state, diags := d.apply(tftypes.NewValue(d.typ, nil))
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	known := d.config
	for _, name := range []string{"expires_at", "repositories"} {
		var m map[string]tftypes.Value
		if err := known.As(&m); err != nil {
			t.Fatal(err)
		}
		m[name] = tftypes.NewValue(m[name].Type(), tftypes.UnknownValue)
		d.config = tftypes.NewValue(known.Type(), m)
		_, diags := d.plan(state)
		expectDiag(t, diags, "This plan changes "+name)
	}
	d.setConfig(`{"name":"ci","repositories":["npm"],"expires_at":"2027-01-31T01:00:00+01:00"}`)
	_, replace, diags := d.planReplace(state)
	if diags != nil || len(replace) > 0 {
		t.Fatalf("the same time replaces the token: %v %s", replace, diagText(diags))
	}
	if state, diags = d.apply(state); diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, state, map[string]string{"expires_at": "2027-01-31T01:00:00+01:00", "token": "stw_secret1", "active": "true"})
}

// A duration inside a rule's parameters comes back in Go's form.
func TestDriverRuleParameterDurations(t *testing.T) {
	for configured, answer := range map[string]string{
		`{"vulnerability":{"max_severity":"high","grace":"7d"}}`: `{"vulnerability":{"max_severity":"high","grace":"168h0m0s"}}`,
		`{"vulnerability":{"max_severity":"high","grace":"0"}}`:  `{"vulnerability":{"max_severity":"high"}}`,
	} {
		same, _ := JSONValue{types.StringValue(answer)}.StringSemanticEquals(context.Background(), JSONValue{types.StringValue(configured)})
		if !same {
			t.Errorf("%s and the server's %s differ", configured, answer)
		}
	}
	for configured, answer := range map[string]string{
		`{"v":{"grace":"7d"}}`: `{"v":{"grace":"24h0m0s"}}`,
		`{"v":{"grace":"x"}}`:  `{"v":{"grace":"0s"}}`,
	} {
		if same, _ := (JSONValue{types.StringValue(answer)}).StringSemanticEquals(context.Background(), JSONValue{types.StringValue(configured)}); same {
			t.Errorf("%s and %s are equal", configured, answer)
		}
	}
}
