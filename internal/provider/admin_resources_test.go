package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

const ruleConfig = `
resource "stowhouse_rule" "licences" {
  name = "licences"
  type = "licence"
  parameters = jsonencode({
    licence = {
      allow      = []
      deny       = ["GPL-3.0-only"]
      on_unknown = %q
    }
  })
}
`

func TestRuleLifecycle(t *testing.T) {
	requireTerraform(t)
	f := newFakeAPI(t)
	const addr = "stowhouse_rule.licences"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		CheckDestroy: func(*terraform.State) error {
			var err error
			f.lock(func() {
				if len(f.rules) != 0 {
					err = fmt.Errorf("rules left after destroy: %d", len(f.rules))
				}
			})
			return err
		},
		Steps: []resource.TestStep{
			// The server drops "allow": [] and answers its own spelling;
			// the plan after the apply is empty all the same.
			{
				Config: cfg(f, ruleConfig, "deny"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "id", "licences"),
					resource.TestCheckResourceAttr(addr, "version", "1"),
					resource.TestCheckResourceAttr(addr, "on_error", "fail-closed"),
					resource.TestCheckResourceAttr(addr, "dry_run", "false"),
					resource.TestCheckResourceAttr(addr, "used_by.#", "0"),
					resource.TestCheckNoResourceAttr(addr, "min_age"),
				),
			},
			{
				Config: cfg(f, ruleConfig, "warn"),
				Check:  resource.TestCheckResourceAttr(addr, "version", "2"),
			},
			// Import by name; parameters come back in the server's spelling.
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateId:           "licences",
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"parameters"},
			},
			// Drift between refresh and apply: 412.
			{
				PreConfig: func() {
					f.lock(func() {
						f.beforeWrite = func(f *fakeAPI) {
							f.changeObject(f.rules, "licences", func(m map[string]any) { m["dry_run"] = true })
						}
					})
				},
				Config:      cfg(f, ruleConfig, "allow"),
				ExpectError: regexp.MustCompile(`(?s)changed outside Terraform.*refresh-only`),
			},
			// Deleted outside Terraform: the plan creates it again.
			{
				PreConfig:          func() { f.lock(func() { delete(f.rules, "licences") }) },
				Config:             cfg(f, ruleConfig, "allow"),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config:      cfg(f, `resource "stowhouse_rule" "w" {`+"\n"+`name = "w"`+"\n"+`type = "wasm"`+"\n}\n"),
				ExpectError: regexp.MustCompile(`may load a WASM module`),
			},
			{
				Config: cfg(f, ruleConfig+`
resource "stowhouse_rule" "min_age" {
  name    = "min-age"
  type    = "min-age"
  min_age = "7d"
}
`, "allow"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(addr, "version"),
					resource.TestCheckResourceAttr("stowhouse_rule.min_age", "min_age", "7d"),
				),
			},
		},
	})
}

const federationConfig = `
resource "stowhouse_federation_rule" "ci" {
  name     = "ci"
  issuer   = "https://token.actions.githubusercontent.com"
  audience = %q
  claims = {
    repository_owner = ["acme"]
    ref              = ["refs/heads/main", "refs/tags/*"]
  }
  repositories       = ["npm-internal"]
  scopes             = ["read", "write"]
  max_token_lifetime = "30m"
}
`

func TestFederationRuleLifecycle(t *testing.T) {
	requireTerraform(t)
	f := newFakeAPI(t)
	const addr = "stowhouse_federation_rule.ci"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{
				Config: cfg(f, federationConfig, "https://stowhouse.example.com"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "version", "1"),
					resource.TestCheckResourceAttr(addr, "claims.repository_owner.0", "acme"),
					resource.TestCheckResourceAttr(addr, "claims.ref.#", "2"),
					resource.TestCheckResourceAttr(addr, "max_token_lifetime", "30m"),
					resource.TestCheckResourceAttr(addr, "shadowed", "false"),
				),
			},
			{
				Config: cfg(f, federationConfig, "stowhouse"),
				Check:  resource.TestCheckResourceAttr(addr, "version", "2"),
			},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateId:           "ci",
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"max_token_lifetime"},
			},
			{
				Config:      cfg(f, `resource "stowhouse_federation_rule" "bad" {`+"\n"+`name = "bad"`+"\n"+`issuer = "https://idp"`+"\n"+`audience = "a"`+"\n"+`claims = { sub = ["x"] }`+"\n"+`repositories = ["npm"]`+"\n"+`scopes = ["admin"]`+"\n}\n"),
				ExpectError: regexp.MustCompile(`repositories must\s+be \["\*"\]`),
			},
			{
				PreConfig: func() {
					f.lock(func() {
						f.beforeWrite = func(f *fakeAPI) {
							f.changeObject(f.federation, "ci", func(m map[string]any) { m["audience"] = "other" })
						}
					})
				},
				Config:      cfg(f, federationConfig, "https://stowhouse.example.com"),
				ExpectError: regexp.MustCompile(`Federation rule "ci" changed outside Terraform`),
			},
			// The harness destroys without refreshing, so a last step that
			// failed on drift would send the stale version at destroy. End on
			// a clean apply, which refreshes and corrects the drift.
			{
				Config: cfg(f, federationConfig, "https://stowhouse.example.com"),
				Check:  resource.TestCheckResourceAttr(addr, "audience", "https://stowhouse.example.com"),
			},
		},
	})
}

const robotConfig = `
resource "stowhouse_robot_token" "ci" {
  name         = %q
  repositories = ["npm-internal"]
  scopes       = %s
  expires_in   = "30d"
}
`

func TestRobotTokenLifecycle(t *testing.T) {
	requireTerraform(t)
	f := newFakeAPI(t)
	const addr = "stowhouse_robot_token.ci"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		CheckDestroy: func(*terraform.State) error {
			var err error
			f.lock(func() {
				for n := range f.tokens {
					if f.tokenNow(n).Active {
						err = fmt.Errorf("token %s still active after destroy", n)
					}
				}
			})
			return err
		},
		Steps: []resource.TestStep{
			// The token is unknown and sensitive in the plan, set once
			// created, and kept: the next plan is empty.
			{
				Config: cfg(f, robotConfig, "ci", `["read", "write"]`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectUnknownValue(addr, tfjsonpath.New("token")),
					plancheck.ExpectSensitiveValue(addr, tfjsonpath.New("token")),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "token", "stw_secret1"),
					resource.TestCheckResourceAttr(addr, "active", "true"),
					resource.TestCheckResourceAttr(addr, "expires_at", "2026-12-27T12:00:00Z"),
					resource.TestCheckResourceAttr(addr, "paths.#", "0"),
				),
			},
			{
				Config: cfg(f, robotConfig, "ci", `["read", "write"]`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(addr, plancheck.ResourceActionNoop),
				}},
				Check: resource.TestCheckResourceAttr(addr, "token", "stw_secret1"),
			},
			// Import by name: the token itself is not imported.
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateId:           "ci",
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"token", "expires_in"},
			},
			// Another argument replaces the token, under a new name since
			// names are never reused.
			{
				Config: cfg(f, robotConfig, "ci-2", `["read"]`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(addr, plancheck.ResourceActionDestroyBeforeCreate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "token", "stw_secret2"),
					func(*terraform.State) error {
						var err error
						f.lock(func() {
							if f.tokenNow("ci").Active {
								err = fmt.Errorf("the replaced token is still active")
							}
						})
						return err
					},
				),
			},
			{
				Config:      cfg(f, robotConfig, "ci-2", `["write"]`),
				ExpectError: regexp.MustCompile(`needs a new name`),
			},
			{
				Config: cfg(f, robotConfig, "ci-3", `["read"]`),
				Check:  resource.TestCheckResourceAttr(addr, "token", "stw_secret3"),
			},
			{
				Config:      cfg(f, robotConfig, "ci-4", `["admin"]`),
				ExpectError: regexp.MustCompile(`repositories must\s+be \["\*"\]`),
			},
			// Revoked outside Terraform: gone at refresh, so the plan
			// creates it again.
			{
				PreConfig:          func() { f.lock(func() { f.tokens["ci-3"].RevokedAt = fakeNow }) },
				Config:             cfg(f, robotConfig, "ci-3", `["read"]`),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

func TestRepositoryDataSources(t *testing.T) {
	requireTerraform(t)
	f := newFakeAPI(t)
	f.fileRepos["from-file"] = true
	config := `
resource "stowhouse_repository" "generic" {
  name   = "generic"
  format = "generic"
  type   = "hosted"
}

data "stowhouse_repository" "generic" {
  name = stowhouse_repository.generic.name
}

data "stowhouse_repository" "file" {
  name = "from-file"
}

data "stowhouse_repositories" "hosted" {
  type       = "hosted"
  depends_on = [stowhouse_repository.generic]
}

data "stowhouse_repositories" "generic" {
  format     = "generic"
  depends_on = [stowhouse_repository.generic]
}
`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{
				Config: cfg(f, config),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("data.stowhouse_repository.generic", "hosted.deployment", "disable_redeploy"),
					resource.TestCheckResourceAttr("data.stowhouse_repository.generic", "source", "runtime"),
					resource.TestCheckResourceAttr("data.stowhouse_repository.file", "source", "file"),
					resource.TestCheckResourceAttr("data.stowhouse_repositories.hosted", "names.#", "2"),
					resource.TestCheckResourceAttr("data.stowhouse_repositories.generic", "names.0", "generic"),
					resource.TestCheckResourceAttr("data.stowhouse_repositories.generic", "repositories.0.version", "1"),
				),
			},
			{
				Config:      cfg(f, `data "stowhouse_repository" "x" { name = "missing" }`),
				ExpectError: regexp.MustCompile(`no repository named "missing"`),
			},
		},
	})
}
