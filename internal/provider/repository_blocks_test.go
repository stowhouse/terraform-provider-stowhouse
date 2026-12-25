package provider

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/stowhouse/terraform-provider-stowhouse/internal/client"
)

// stored is the specification the fake server holds for name.
func stored(t *testing.T, f *fakeAPI, name string) map[string]any {
	t.Helper()
	var m map[string]any
	f.lock(func() {
		if err := json.Unmarshal(f.repos[name].spec, &m); err != nil {
			t.Fatal(err)
		}
	})
	return m
}

func applyJSON(t *testing.T, d *driver, prior tftypes.Value, js string) tftypes.Value {
	t.Helper()
	d.setConfig(js)
	state, diags := d.apply(prior)
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	return state
}

// roundTrips are configurations of every block, in the server's spelling.
// Each is created, read, planned again without changes (driver.apply),
// imported, planned without changes, and updated.
var roundTrips = []struct {
	name, config string
	want         map[string]string
}{
	{"npm proxy with every upstream setting", `{"name":"r","format":"npm","type":"proxy","anonymous_read":false,"dry_run":true,
	  "upstream":{"url":"https://registry.example.com","artifact_hosts":["cdn.example.com"],"token_realm_hosts":["auth.example.com"],
	   "include":["@acme/*"],"exclude":["@acme/internal-*"],"offline":true,"credentials":{"name":"corp"},
	   "timeout":"30s","metadata_ttl":"0s","negative_ttl":"1m0s","max_stale":"72h0m0s","max_metadata_bytes":1024,"max_artifact_bytes":2048,
	   "breaker":{"failure_threshold":2,"open_for":"1m0s"}},
	  "cache":{"max_bytes":4096,"evict_interval":"5m0s"},"retention":{"unused_for":"720h0m0s","audit":"per_package"}}`,
		map[string]string{
			"anonymous_read": "false", "dry_run": "true", "upstream.credentials.name": "corp", "upstream.offline": "true",
			"upstream.metadata_ttl": "0s", "upstream.breaker.failure_threshold": "2", "cache.evict_interval": "5m0s",
		}},
	{"npm proxy with defaults", `{"name":"r","format":"npm","type":"proxy","upstream":{"url":"https://registry.example.com"}}`,
		map[string]string{
			"anonymous_read": "<null>", "dry_run": "<null>", "policy": "[]", "upstream.artifact_hosts": "[]", "upstream.max_artifact_bytes": "0",
			"upstream.max_metadata_bytes": "0", "upstream.timeout": "1m0s", "upstream.breaker.open_for": "30s", "upstream.include": "<null>",
			"hosted": "<null>", "go": "<null>", "maven": "<null>", "retention": "<null>",
		}},
	{"upstream credentials in the environment", `{"name":"r","format":"npm","type":"proxy",
	  "upstream":{"url":"https://registry.example.com","credentials":{"username_env":"USER_A","password_env":"PASS_A"},"breaker":{"open_for":"1m0s"}}}`,
		map[string]string{"upstream.credentials.username_env": "USER_A", "upstream.breaker.failure_threshold": "5"}},
	{"go proxy without blocks", `{"name":"r","format":"go","type":"proxy"}`,
		map[string]string{
			"upstream.url": "https://proxy.golang.org", "upstream.artifact_hosts": "[storage.googleapis.com]",
			"go.sumdb.name": goSumDBName, "go.private_patterns": "[]",
		}},
	{"go proxy with patterns", `{"name":"r","format":"go","type":"proxy","go":{"private_patterns":["*.corp.example.com"]}}`,
		map[string]string{"go.sumdb.public_key": goSumDBKey}},
	{"go proxy with a named sumdb", `{"name":"r","format":"go","type":"proxy","go":{"sumdb":{"name":"corp","url":"https://sum.example.com","public_key":"corp+1+k"}}}`,
		map[string]string{"go.sumdb.name": "corp"}},
	{"go proxy with an empty sumdb", `{"name":"r","format":"go","type":"proxy","go":{"sumdb":{}}}`,
		map[string]string{"go.sumdb.url": goSumDBURL}},
	{"cargo proxy", `{"name":"r","format":"cargo","type":"proxy"}`,
		map[string]string{"upstream.max_artifact_bytes": "52428800", "upstream.artifact_hosts": "[static.crates.io]"}},
	{"pypi proxy", `{"name":"r","format":"pypi","type":"proxy","upstream":{"url":"https://pypi.org"},"pypi":{"project_list":true}}`,
		map[string]string{"pypi.project_list": "true", "upstream.artifact_hosts": "[files.pythonhosted.org]"}},
	{"generic proxy", `{"name":"r","format":"generic","type":"proxy","upstream":{"url":"https://dl.example.com"},
	  "generic":{"immutable":["releases/**"],"checksums":{"tool.tgz":"` + strings.Repeat("ab", 32) + `"}}}`,
		map[string]string{"generic.immutable": "[releases/**]", "upstream.max_artifact_bytes": "5368709120"}},
	{"maven proxy", `{"name":"r","format":"maven","type":"proxy","maven":{"version_policy":"mixed"}}`,
		map[string]string{"maven.require_checksums": "true", "maven.version_policy": "mixed"}},
	{"maven proxy without blocks", `{"name":"r","format":"maven","type":"proxy"}`,
		map[string]string{"maven.require_checksums": "true", "maven.version_policy": "<null>"}},
	{"hosted maven", `{"name":"r","format":"maven","type":"hosted","maven":{"version_policy":"snapshot"},
	  "retention":{"keep_snapshot_builds":5,"versions":["1.*"],"release_type":"prerelease","keep_last":3},
	  "quota":{"max_bytes":1000,"namespaces":{"com.example":500}}}`,
		map[string]string{"maven.require_checksums": "<null>", "retention.keep_snapshot_builds": "5", "quota.namespaces": "map[com.example:500]"}},
	{"hosted npm", `{"name":"r","format":"npm","type":"hosted","hosted":{"deployment":"read_only"},"quota":{"namespaces":{"@acme":500}},
	  "retention":{"keep_last":3,"order":"version","older_than":"24h0m0s","protect":{"builds":3,"promoted":false,"packages":["a"],"versions":["1.0.0"],"dist_tags":["latest"]}}}`,
		map[string]string{
			"hosted.deployment": "read_only", "hosted.max_upload_bytes": "536870912", "quota.max_bytes": "<null>",
			"retention.order": "version", "retention.protect.builds": "3", "upstream": "<null>",
		}},
	{"apt proxy", `{"name":"r","format":"apt","type":"proxy","upstream":{"url":"https://deb.example.com"},
	  "apt":{"keys":["KEY"],"flat":["."],"check_valid_until":false}}`,
		map[string]string{"apt.flat": "[.]", "apt.distributions": "[]", "apt.architectures": "[amd64]", "apt.check_valid_until": "false"}},
	{"hosted apt", `{"name":"r","format":"apt","type":"hosted",
	  "apt":{"distributions":["stable"],"architectures":["amd64","arm64"],"components":["main","contrib"],"signing_key":"packages","contents":true,"valid_until":"168h0m0s"}}`,
		map[string]string{"apt.component": "<null>", "apt.signing_key": "packages", "apt.contents": "true", "apt.valid_until": "168h0m0s"}},
	{"hosted apt with one component", `{"name":"r","format":"apt","type":"hosted","apt":{"distributions":["stable"],"component":"extra","signing_key":"packages"}}`,
		map[string]string{"apt.component": "extra", "apt.components": "[]", "apt.valid_until": "0s", "apt.contents": "false"}},
	{"rpm proxy", `{"name":"r","format":"rpm","type":"proxy","upstream":{"url":"https://rpm.example.com"},
	  "rpm":{"verify_repomd":false,"filter_metadata":false,"paths":["$releasever/os"],"allow_sha1":true}}`,
		map[string]string{"rpm.verify_repomd": "false", "rpm.keys": "[]", "rpm.signing_key": "<null>"}},
	{"hosted rpm", `{"name":"r","format":"rpm","type":"hosted","rpm":{"signing_key":"packages"}}`,
		map[string]string{"rpm.verify_repomd": "true", "rpm.filter_metadata": "true", "rpm.paths": "[]"}},
	{"apk proxy", `{"name":"r","format":"apk","type":"proxy","upstream":{"url":"https://apk.example.com"},"apk":{"keys":["PEM"],"filter_index":false}}`,
		map[string]string{"apk.filter_index": "false"}},
	{"apk group", `{"name":"r","format":"apk","type":"group","apk":{"signing_key":"alpine"},"group":{"members":["a","b"]}}`,
		map[string]string{"apk.filter_index": "true", "apk.keys": "[]", "group.writable_member": "<null>"}},
	{"terraform proxy", `{"name":"r","format":"terraform","type":"proxy","upstream":{"url":"https://registry.terraform.io"},"terraform":{"hostname":"tf.example.com"}}`,
		map[string]string{"terraform.hostname": "tf.example.com"}},
	{"hosted oci", `{"name":"r","format":"oci","type":"hosted","oci":{"immutable_tags":["v*"],"redirect_downloads":true},
	  "retention":{"keep_last_tags":10,"untagged_after":"336h0m0s","versions":["pr-*"],"protect":{"tags":["latest"],"digests":["sha256:` + strings.Repeat("0", 64) + `"]}}}`,
		map[string]string{"hosted.max_upload_bytes": "10737418240", "oci.redirect_downloads": "true", "oci.index_upstream_sboms": "<null>"}},
	{"oci proxy", `{"name":"r","format":"oci","type":"proxy","upstream":{"url":"https://registry-1.docker.io"},"oci":{"index_upstream_sboms":true}}`,
		map[string]string{"oci.immutable_tags": "[]", "upstream.artifact_hosts": "[production.cloudfront.docker.com production.cloudflare.docker.com]"}},
	{"composer proxy", `{"name":"r","format":"composer","type":"proxy"}`,
		map[string]string{"upstream.max_artifact_bytes": "524288000"}},
	{"nuget proxy", `{"name":"r","format":"nuget","type":"proxy"}`, map[string]string{"upstream.url": "https://api.nuget.org/v3/index.json"}},
	{"conan proxy", `{"name":"r","format":"conan","type":"proxy"}`, map[string]string{"upstream.url": "https://center2.conan.io"}},
	{"rubygems proxy", `{"name":"r","format":"rubygems","type":"proxy"}`, map[string]string{"upstream.url": "https://rubygems.org"}},
	{"hosted helm", `{"name":"r","format":"helm","type":"hosted"}`, map[string]string{"hosted.deployment": "disable_redeploy"}},
	{"conda proxy", `{"name":"r","format":"conda","type":"proxy","upstream":{"url":"https://conda.example.com/forge"}}`, nil},
}

func TestDriverRepositoryBlocks(t *testing.T) {
	for _, tt := range roundTrips {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeAPI(t)
			d := newDriver(t, f)
			state := applyJSON(t, d, tftypes.NewValue(d.typ, nil), tt.config)
			expect(t, state, tt.want)

			imported, diags := d.importState("r")
			if diags != nil {
				t.Fatal(diagText(diags))
			}
			d.expectNoChanges(imported)

			// An update sends the block again; the server's empty answers
			// for settings it refuses must not block it.
			state = applyJSON(t, d, state, strings.Replace(tt.config, `{"name":"r",`, `{"name":"r","policy":["osv"],`, 1))
			expect(t, state, map[string]string{"policy": "[osv]", "version": "2"})
			for p, want := range tt.want {
				if p != "policy" {
					expect(t, state, map[string]string{p: want})
				}
			}
		})
	}
}

// Zero values the server leaves out stay as configured.
func TestDriverRepositoryConfiguredZeros(t *testing.T) {
	f := newFakeAPI(t)
	d := newDriver(t, f)
	null := tftypes.NewValue(d.typ, nil)
	state := applyJSON(t, d, null, `{"name":"r","format":"npm","type":"proxy","policy":[],
	  "upstream":{"url":"https://registry.example.com","include":[],"exclude":[],"token_realm_hosts":[],"offline":false,"metadata_ttl":"0"}}`)
	expect(t, state, map[string]string{"upstream.include": "[]", "upstream.offline": "false", "upstream.metadata_ttl": "0"})
	h := newDriver(t, f)
	state = applyJSON(t, h, null, `{"name":"h","format":"npm","type":"hosted","quota":{"max_bytes":0,"namespaces":{"@acme":1}},
	  "retention":{"keep_last":3,"keep_last_tags":0,"packages":[],"dry_run":false,"protect":{"tags":[],"builds":0}}}`)
	expect(t, state, map[string]string{"quota.max_bytes": "0", "retention.protect.tags": "[]", "retention.protect.builds": "0"})
}

// Taking a block or a setting out of the configuration takes it off the
// server.
func TestDriverRepositoryRemoval(t *testing.T) {
	f := newFakeAPI(t)
	d := newDriver(t, f)
	const minimal = `{"name":"r","format":"npm","type":"hosted"}`
	state := applyJSON(t, d, tftypes.NewValue(d.typ, nil), `{"name":"r","format":"npm","type":"hosted","policy":["osv"],
	  "dry_run":true,"anonymous_read":true,"quota":{"max_bytes":1000},"retention":{"keep_last":3,"older_than":"7d"}}`)

	d.setConfig(minimal)
	planned, diags := d.plan(state)
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	gone := map[string]string{"policy": "[]", "quota": "<null>", "retention": "<null>", "dry_run": "<null>", "anonymous_read": "<null>"}
	expect(t, planned, gone)
	state = applyJSON(t, d, state, minimal)
	expect(t, state, gone)
	m := stored(t, f, "r")
	for _, k := range []string{"quota", "retention", "dry_run", "anonymous_read"} {
		if v, ok := m[k]; ok {
			t.Errorf("the server still has %s = %v", k, v)
		}
	}
	if p, _ := m["policy"].([]any); len(p) != 0 {
		t.Errorf("the server still has policy %v", p)
	}

	// Each alone, and a setting within a block.
	for _, tt := range []struct{ with, without, path, want string }{
		{`"quota":{"max_bytes":1}`, ``, "quota", "<null>"},
		{`"retention":{"keep_last":3}`, ``, "retention", "<null>"},
		{`"policy":["osv"]`, ``, "policy", "[]"},
		{`"retention":{"keep_last":3,"older_than":"7d"}`, `"retention":{"keep_last":3}`, "retention.older_than", "<null>"},
		{`"retention":{"keep_last":3,"protect":{"builds":2}}`, `"retention":{"keep_last":3}`, "retention.protect", "<null>"},
		{`"hosted":{"deployment":"read_only"}`, `"hosted":{}`, "hosted.deployment", "disable_redeploy"},
	} {
		body := func(s string) string {
			if s == "" {
				return minimal
			}
			return strings.TrimSuffix(minimal, "}") + "," + s + "}"
		}
		state = applyJSON(t, d, state, body(tt.with))
		d.setConfig(body(tt.without))
		planned, diags := d.plan(state)
		if diags != nil {
			t.Fatal(diagText(diags))
		}
		expect(t, planned, map[string]string{tt.path: tt.want})
		state = applyJSON(t, d, state, body(tt.without))
		expect(t, state, map[string]string{tt.path: tt.want})
	}
}

func TestDriverRepositoryProxyDefaultsRestored(t *testing.T) {
	f := newFakeAPI(t)
	d := newDriver(t, f)
	state := applyJSON(t, d, tftypes.NewValue(d.typ, nil), `{"name":"r","format":"npm","type":"proxy",
	  "upstream":{"url":"https://registry.example.com","timeout":"5s","max_metadata_bytes":9,"include":["a"],"breaker":{"failure_threshold":9,"open_for":"9s"}}}`)
	state = applyJSON(t, d, state, `{"name":"r","format":"npm","type":"proxy","upstream":{"url":"https://registry.example.com"}}`)
	expect(t, state, map[string]string{
		"upstream.timeout": "1m0s", "upstream.max_metadata_bytes": "0", "upstream.include": "<null>",
		"upstream.breaker.failure_threshold": "5", "upstream.breaker.open_for": "30s",
	})
}

// A change made outside Terraform to something the configuration does not
// set is planned away.
func TestDriverRepositoryDrift(t *testing.T) {
	yes, bytes := true, int64(2048)
	for name, tt := range map[string]struct {
		edit       func(*client.RepositorySpec)
		path       string
		seen, want string
	}{
		"quota":          {func(s *client.RepositorySpec) { s.Quota = &client.QuotaSpec{MaxBytes: &bytes} }, "quota.max_bytes", "2048", "<null>"},
		"retention":      {func(s *client.RepositorySpec) { s.Retention = &client.RetentionSpec{KeepLast: &bytes} }, "retention.keep_last", "2048", "<null>"},
		"policy":         {func(s *client.RepositorySpec) { s.Policy = []string{"x"} }, "policy", "[x]", "[]"},
		"anonymous_read": {func(s *client.RepositorySpec) { s.AnonymousRead = &yes }, "anonymous_read", "true", "<null>"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeAPI(t)
			d := newDriver(t, f)
			state := applyJSON(t, d, tftypes.NewValue(d.typ, nil), `{"name":"r","format":"npm","type":"hosted"}`)
			f.lock(func() { f.change("r", tt.edit) })
			state = d.read(state)
			expect(t, state, map[string]string{tt.path: tt.seen})
			planned, diags := d.plan(state)
			if diags != nil {
				t.Fatal(diagText(diags))
			}
			expect(t, planned, map[string]string{tt.path: tt.want})
			state, diags = d.apply(state)
			if diags != nil {
				t.Fatal(diagText(diags))
			}
			expect(t, state, map[string]string{tt.path: tt.want})
		})
	}
}

func TestDriverRepositoryValidation(t *testing.T) {
	d := newDriver(t, newFakeAPI(t))
	const hosted, cargo = `{"name":"r","format":"npm","type":"hosted",`, `{"name":"r","format":"cargo","type":"proxy",`
	for js, want := range map[string]string{
		hosted + `"retention":{"keep_last":1,"older_than":"0"}}`:    "must be positive",
		hosted + `"retention":{"keep_last":1,"unused_for":"soon"}}`: "Invalid duration",
		hosted + `"retention":{"keep_last":1,"order":"newest"}}`:    "must be one of: publish, version",
		hosted + `"hosted":{"deployment":"never"}}`:                 "must be one of: allow_redeploy",
		hosted + `"group":{}}`:                                      "members",
		cargo + `"cache":{}}`:                                       "max_bytes",
		cargo + `"upstream":{"max_artifact_bytes":0}}`:              "always has a limit",
	} {
		_, diags := d.validate(js)
		expectDiag(t, diags, want)
	}
	for _, js := range []string{
		cargo + `"upstream":{"max_artifact_bytes":1}}`,
		`{"name":"r","format":"npm","type":"proxy","upstream":{"url":"https://x.example","max_artifact_bytes":0}}`,
	} {
		if _, diags := d.validate(js); hasError(diags) {
			t.Errorf("%s: %s", js, diagText(diags))
		}
	}
}
