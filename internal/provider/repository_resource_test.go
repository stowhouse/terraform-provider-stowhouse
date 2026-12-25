package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/stowhouse/terraform-provider-stowhouse/internal/client"
)

var factories = map[string]func() (tfprotov6.ProviderServer, error){
	"stowhouse": providerserver.NewProtocol6WithError(New("test")()),
}

const proxyConfig = `
resource "stowhouse_repository" "npm" {
  name   = "npmjs"
  format = "npm"
  type   = "proxy"
  upstream = {
    url     = "https://registry.npmjs.org"
    timeout = "30s"
  }
  policy = %s
  retention = {
    unused_for = "30d"
    dry_run    = false
  }
}
`

func cfg(f *fakeAPI, body string, args ...any) string {
	if len(args) > 0 {
		body = fmt.Sprintf(body, args...)
	}
	return f.providerConfig() + body
}

func TestRepositoryLifecycle(t *testing.T) {
	requireTerraform(t)
	f := newFakeAPI(t)
	const addr = "stowhouse_repository.npm"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		CheckDestroy: func(*terraform.State) error {
			var err error
			f.lock(func() {
				if len(f.repos) != 0 {
					err = fmt.Errorf("repositories left after destroy: %d", len(f.repos))
				}
			})
			return err
		},
		Steps: []resource.TestStep{
			// Create: defaults come back as computed values, and the
			// configured "30d" survives the server's "720h0m0s".
			{
				Config: cfg(f, proxyConfig, `["osv"]`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "id", "npmjs"),
					resource.TestCheckResourceAttr(addr, "version", "1"),
					resource.TestCheckResourceAttr(addr, "source", "runtime"),
					resource.TestCheckResourceAttr(addr, "upstream.timeout", "30s"),
					resource.TestCheckResourceAttr(addr, "upstream.metadata_ttl", "5m0s"),
					resource.TestCheckResourceAttr(addr, "upstream.breaker.failure_threshold", "5"),
					resource.TestCheckResourceAttr(addr, "retention.unused_for", "30d"),
					resource.TestCheckResourceAttr(addr, "retention.dry_run", "false"),
					resource.TestCheckResourceAttr(addr, "policy.0", "osv"),
					resource.TestCheckNoResourceAttr(addr, "dry_run"),
					resource.TestCheckResourceAttr(addr, "effective_dry_run", "false"),
					resource.TestCheckResourceAttr(addr, "created_at", "2026-11-27T12:00:00Z"),
				),
			},
			// Update: PUT with If-Match at the stored version.
			{
				Config: cfg(f, proxyConfig, `["osv", "min-age"]`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "version", "2"),
					resource.TestCheckResourceAttr(addr, "policy.#", "2"),
					resource.TestCheckResourceAttr(addr, "upstream.timeout", "30s"),
				),
			},
			// Import by name. The server answers "720h0m0s" for "30d".
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateId:           "npmjs",
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"retention.unused_for", "retention.dry_run"},
			},
			// A change made outside Terraform is picked up at refresh and
			// overwritten by a plan made against it, not by a stale one.
			{
				PreConfig: func() {
					f.lock(func() {
						f.change("npmjs", func(s *client.RepositorySpec) { s.Policy = []string{"other"} })
					})
				},
				Config: cfg(f, proxyConfig, `["osv", "min-age"]`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "version", "4"),
					resource.TestCheckResourceAttr(addr, "policy.1", "min-age"),
				),
			},
			// Drift between refresh and apply: the PUT is stale (412)
			// and the apply fails with advice to refresh.
			{
				PreConfig: func() {
					f.lock(func() {
						f.beforeWrite = func(f *fakeAPI) {
							f.change("npmjs", func(s *client.RepositorySpec) { s.Policy = []string{"sneaky"} })
						}
					})
				},
				Config:      cfg(f, proxyConfig, `["osv"]`),
				ExpectError: regexp.MustCompile(`(?s)changed outside Terraform.*refresh-only`),
			},
			// A retried PUT whose body is already stored is answered 200
			// although its version is stale, and the apply succeeds.
			{
				PreConfig: func() {
					f.lock(func() {
						f.beforeWrite = func(f *fakeAPI) {
							f.change("npmjs", func(s *client.RepositorySpec) { s.Policy = []string{"osv"} })
						}
					})
				},
				Config: cfg(f, proxyConfig, `["osv"]`),
				Check:  resource.TestCheckResourceAttr(addr, "policy.#", "1"),
			},
			// Deleted outside Terraform: read drops it from state and the
			// plan creates it again.
			{
				PreConfig: func() {
					f.lock(func() { delete(f.repos, "npmjs") })
				},
				Config:             cfg(f, proxyConfig, `["osv"]`),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: cfg(f, proxyConfig, `["osv"]`),
				Check:  resource.TestCheckResourceAttr(addr, "version", "7"),
			},
		},
	})
	if !f.userAgents["terraform-provider-stowhouse/test"] {
		t.Errorf("user agents seen: %v", f.userAgents)
	}
}

func TestHostedAndGroupRepositories(t *testing.T) {
	requireTerraform(t)
	f := newFakeAPI(t)
	config := `
resource "stowhouse_repository" "hosted" {
  name   = "npm-internal"
  format = "npm"
  type   = "hosted"
  dry_run = false
  quota = { max_bytes = 1073741824 }
  retention = {
    keep_last  = 10
    older_than = "90d"
    protect = {
      dist_tags = %s
      promoted  = true
    }
  }
}

resource "stowhouse_repository" "group" {
  name   = "npm"
  format = "npm"
  type   = "group"
  group = {
    members         = [stowhouse_repository.hosted.name]
    writable_member = stowhouse_repository.hosted.name
    exclusive       = ["@acme/*"]
  }
}
`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{
				Config: cfg(f, config, `"all"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("stowhouse_repository.hosted", "hosted.deployment", "disable_redeploy"),
					resource.TestCheckResourceAttr("stowhouse_repository.hosted", "hosted.max_upload_bytes", "536870912"),
					resource.TestCheckResourceAttr("stowhouse_repository.hosted", "dry_run", "false"),
					resource.TestCheckResourceAttr("stowhouse_repository.hosted", "retention.protect.dist_tags", "all"),
					resource.TestCheckResourceAttr("stowhouse_repository.group", "group.members.0", "npm-internal"),
				),
			},
			{
				Config: cfg(f, config, `["latest", "all"]`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("stowhouse_repository.hosted", "retention.protect.dist_tags.#", "2"),
					resource.TestCheckResourceAttr("stowhouse_repository.hosted", "retention.protect.dist_tags.1", "all"),
				),
			},
			{
				ResourceName:            "stowhouse_repository.hosted",
				ImportState:             true,
				ImportStateId:           "npm-internal",
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"retention.older_than"},
			},
		},
	})
}

func TestRepositoryErrors(t *testing.T) {
	requireTerraform(t)
	f := newFakeAPI(t)
	f.fileRepos["from-file"] = true
	f.lock(func() {
		f.generation++
		f.repos["taken"] = &fakeRepo{spec: []byte(`{"name":"taken","format":"generic","type":"hosted"}`), version: f.generation}
	})
	one := func(name, typ, extra string) string {
		return cfg(f, `
resource "stowhouse_repository" "r" {
  name   = %q
  format = "npm"
  type   = %q
  %s
}
`, name, typ, extra)
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: one("taken", "hosted", ""), ExpectError: regexp.MustCompile(`(?s)already exists.*terraform import`)},
			{Config: one("Bad Name", "hosted", ""), ExpectError: regexp.MustCompile(`Invalid repository name`)},
			{Config: one("x", "mirror", ""), ExpectError: regexp.MustCompile(`must be one of: proxy, hosted, group`)},
			{Config: one("x", "proxy", ""), ExpectError: regexp.MustCompile(`upstream.url`)},
			{Config: one("x", "proxy", `upstream = { url = "https://x", timeout = "soon" }`), ExpectError: regexp.MustCompile(`Invalid duration`)},
			{Config: one("x", "hosted", `retention = { protect = { dist_tags = "some" } }`), ExpectError: regexp.MustCompile(`Invalid dist_tags`)},
			{Config: one("x", "hosted", `retention = { protect = { dist_tags = [1, true] } }`), ExpectError: regexp.MustCompile(`Invalid dist_tags`)},
			{
				Config:        one("from-file", "hosted", ""),
				ResourceName:  "stowhouse_repository.r",
				ImportState:   true,
				ImportStateId: "from-file",
				ExpectError:   regexp.MustCompile(`defined in the server's configuration file`),
			},
		},
	})
}

func TestProviderConfiguration(t *testing.T) {
	requireTerraform(t)
	f := newFakeAPI(t)
	res := `
resource "stowhouse_repository" "r" {
  name   = "g"
  format = "generic"
  type   = "hosted"
}
`
	t.Setenv(EnvEndpoint, f.srv.URL)
	t.Setenv(EnvToken, "test-token")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			// Endpoint and token from the environment.
			{Config: res, Check: resource.TestCheckResourceAttr("stowhouse_repository.r", "version", "1")},
			{Config: `provider "stowhouse" { token = "wrong" }` + res, ExpectError: regexp.MustCompile(`did not accept the token`)},
			{Config: `provider "stowhouse" { endpoint = "ftp://x" }` + res, ExpectError: regexp.MustCompile(`Invalid endpoint`)},
			{Config: `provider "stowhouse" { endpoint = "` + f.srv.URL + `/nothing" }` + res, ExpectError: regexp.MustCompile(`does not serve the stowhouse admin API`)},
			// Back to a working configuration, so the destroy succeeds.
			{Config: res, Check: resource.TestCheckResourceAttr("stowhouse_repository.r", "version", "1")},
		},
	})
}

func TestProviderNeedsEndpointAndToken(t *testing.T) {
	requireTerraform(t)
	t.Setenv(EnvEndpoint, "")
	t.Setenv(EnvToken, "")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{{
			Config:      `resource "stowhouse_repository" "r" {` + "\n" + `name = "g"` + "\n" + `format = "generic"` + "\n" + `type = "hosted"` + "\n}\n",
			ExpectError: regexp.MustCompile(`(?s)Missing endpoint.*Missing token`),
		}},
	})
}
