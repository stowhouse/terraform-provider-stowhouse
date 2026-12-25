package provider

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/stowhouse/terraform-provider-stowhouse/internal/client"
)

func expect(t *testing.T, state tftypes.Value, want map[string]string) {
	t.Helper()
	for p, w := range want {
		if got := attrAt(state, p); got != w {
			t.Errorf("%s = %s, want %s", p, got, w)
		}
	}
}

func expectDiag(t *testing.T, diags []*tfprotov6.Diagnostic, want string) {
	t.Helper()
	if !strings.Contains(diagText(diags), want) {
		t.Fatalf("diagnostics %q do not mention %q", diagText(diags), want)
	}
}

const proxyJSON = `{"name":"npmjs","format":"npm","type":"proxy",
 "upstream":{"url":"https://registry.npmjs.org","timeout":"30s"},
 "policy":%s,
 "retention":{"unused_for":"30d","dry_run":false}}`

func proxy(policy string) string { return strings.Replace(proxyJSON, "%s", policy, 1) }

func TestDriverProxyLifecycle(t *testing.T) {
	f := newFakeAPI(t)
	d := newDriver(t, f)
	null := tftypes.NewValue(d.typ, nil)

	d.setConfig(proxy(`["osv"]`))
	state, diags := d.apply(null)
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, state, map[string]string{
		"id": "npmjs", "version": "1", "source": "runtime",
		"upstream.timeout": "30s", "upstream.metadata_ttl": "5m0s", "upstream.breaker.failure_threshold": "5",
		"retention.unused_for": "30d", "retention.dry_run": "false", "dry_run": "<null>",
		"effective_dry_run": "false", "created_at": "2026-11-27T12:00:00Z",
	})

	// Update at the stored version.
	d.setConfig(proxy(`["osv","min-age"]`))
	state, diags = d.apply(state)
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, state, map[string]string{"version": "2", "policy": "[osv min-age]"})

	// Changed outside Terraform: refresh sees the new version and the
	// update is made against it.
	f.lock(func() { f.change("npmjs", func(s *client.RepositorySpec) { s.Policy = []string{"other"} }) })
	state = d.read(state)
	expect(t, state, map[string]string{"version": "3", "policy": "[other]"})
	state, diags = d.apply(state)
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, state, map[string]string{"version": "4", "policy": "[osv min-age]"})

	// Changed between refresh and apply: 412, and nothing is overwritten.
	d.setConfig(proxy(`["osv"]`))
	f.lock(func() {
		f.beforeWrite = func(f *fakeAPI) {
			f.change("npmjs", func(s *client.RepositorySpec) { s.Policy = []string{"sneaky"} })
		}
	})
	_, diags = d.apply(state)
	expectDiag(t, diags, "changed outside Terraform")
	expectDiag(t, diags, "refresh-only")
	f.lock(func() {
		if !strings.Contains(string(f.repos["npmjs"].spec), "sneaky") {
			t.Error("the concurrent change was overwritten")
		}
	})

	// A retried PUT whose body is already stored: 200 at a stale version.
	state = d.read(state)
	f.lock(func() {
		f.beforeWrite = func(f *fakeAPI) {
			f.change("npmjs", func(s *client.RepositorySpec) { s.Policy = []string{"osv"} })
		}
	})
	state, diags = d.apply(state)
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, state, map[string]string{"policy": "[osv]"})

	// Import by name: the server's spelling of durations, and a plan
	// that only rewrites them.
	imported, diags := d.importState("npmjs")
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, imported, map[string]string{"name": "npmjs", "retention.unused_for": "720h0m0s", "retention.dry_run": "<null>", "upstream.timeout": "30s"})

	// Deleted outside Terraform: read drops it from state.
	f.lock(func() { delete(f.repos, "npmjs") })
	if gone := d.read(state); !gone.IsNull() {
		t.Fatalf("read of a deleted repository: %s", gone)
	}
	state, diags = d.apply(null)
	if diags != nil {
		t.Fatal(diagText(diags))
	}

	// Delete at the stored version; a repository already gone is fine.
	if diags := d.destroy(state); hasError(diags) {
		t.Fatal(diagText(diags))
	}
	if diags := d.destroy(state); hasError(diags) {
		t.Fatal(diagText(diags))
	}
}

func TestDriverHostedAndGroup(t *testing.T) {
	f := newFakeAPI(t)
	d := newDriver(t, f)
	null := tftypes.NewValue(d.typ, nil)

	hosted := `{"name":"npm-internal","format":"npm","type":"hosted","dry_run":false,
	 "quota":{"max_bytes":1073741824},
	 "retention":{"keep_last":10,"older_than":"90d","protect":{"dist_tags":%s,"promoted":true}}}`
	d.setConfig(strings.Replace(hosted, "%s", `"all"`, 1))
	state, diags := d.apply(null)
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, state, map[string]string{
		"hosted.deployment": "disable_redeploy", "hosted.max_upload_bytes": "536870912",
		"dry_run": "false", "retention.protect.dist_tags": "all", "retention.older_than": "90d",
		"quota.max_bytes": "1073741824", "upstream": "<null>",
	})
	d.setConfig(strings.Replace(hosted, "%s", `["latest","all"]`, 1))
	state, diags = d.apply(state)
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, state, map[string]string{"retention.protect.dist_tags": "[latest all]"})

	// Refresh shows a change made outside Terraform.
	f.lock(func() {
		f.change("npm-internal", func(s *client.RepositorySpec) { *s.Quota.MaxBytes = 2048 })
	})
	expect(t, d.read(state), map[string]string{"quota.max_bytes": "2048", "version": "3"})
	d.setConfig(strings.Replace(hosted, "%s", `["latest","all"]`, 1))
	state, diags = d.apply(d.read(state))
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, state, map[string]string{"quota.max_bytes": "1073741824"})

	g := newDriver(t, f)
	g.setConfig(`{"name":"npm","format":"npm","type":"group","group":{"members":["npm-internal"],"writable_member":"npm-internal","exclusive":["@acme/*"]}}`)
	group, diags := g.apply(null)
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	expect(t, group, map[string]string{"group.members": "[npm-internal]", "group.writable_member": "npm-internal"})

	// A member of a group cannot be deleted first.
	expectDiag(t, d.destroy(state), "remove it there first")
	if diags := g.destroy(group); hasError(diags) {
		t.Fatal(diagText(diags))
	}
	if diags := d.destroy(state); hasError(diags) {
		t.Fatal(diagText(diags))
	}
}

func TestDriverErrors(t *testing.T) {
	f := newFakeAPI(t)
	f.fileRepos["from-file"] = true
	d := newDriver(t, f)
	null := tftypes.NewValue(d.typ, nil)

	d.setConfig(`{"name":"g","format":"generic","type":"hosted"}`)
	if _, diags := d.apply(null); diags != nil {
		t.Fatal(diagText(diags))
	}
	_, diags := d.apply(null)
	expectDiag(t, diags, "already exists")
	expectDiag(t, diags, "terraform import")

	d.setConfig(`{"name":"p","format":"npm","type":"proxy"}`)
	_, diags = d.apply(null)
	expectDiag(t, diags, "upstream.url")

	_, diags = d.importState("from-file")
	expectDiag(t, diags, "defined in the server's configuration file")
	_, diags = d.importState("missing")
	if diags != nil {
		t.Fatalf("import of a missing repository: %s", diagText(diags))
	}
}

// A setting made on a newer server, which this provider does not know, must
// stop an update rather than be erased by it.
func TestDriverUpdateRefusesToEraseUnknownSettings(t *testing.T) {
	f := newFakeAPI(t)
	d := newDriverFor(t, f, "stowhouse_federation_rule")
	rule := `{"name":"ci","issuer":"https://issuer.example.com","audience":"%s","claims":{"sub":["x"]},"repositories":["npm"]}`
	d.setConfig(strings.Replace(rule, "%s", "one", 1))
	state, diags := d.apply(tftypes.NewValue(d.typ, nil))
	if diags != nil {
		t.Fatal(diagText(diags))
	}
	f.changeObject(f.federation, "ci", func(m map[string]any) { m["from_the_future"] = []string{"10.0.0.0/8"} })
	state = d.read(state)
	d.setConfig(strings.Replace(rule, "%s", "two", 1))
	_, diags = d.apply(state)
	expectDiag(t, diags, "from_the_future")
	if !strings.Contains(string(f.federation["ci"].spec), "from_the_future") {
		t.Error("the update erased the setting")
	}
}
