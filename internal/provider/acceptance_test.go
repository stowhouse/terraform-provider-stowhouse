package provider

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/stowhouse/terraform-provider-stowhouse/internal/client"
)

// The acceptance tests run the provider through a Terraform CLI against a
// live stowhouse (ADR 0046 §9). They create and delete repositories there, so
// point them at a disposable installation, not a production one. They run
// only when TF_ACC is set (resource.Test skips otherwise) and skip cleanly
// when the endpoint or token is unset. The provider reads both from the
// environment, so the configurations carry no provider block.

// accPreCheck skips the test unless a live installation is configured.
func accPreCheck(t *testing.T) {
	t.Helper()
	for _, env := range []string{EnvEndpoint, EnvToken} {
		if os.Getenv(env) == "" {
			t.Skipf("%s is not set; the acceptance tests need a live stowhouse", env)
		}
	}
}

// accDestroyed fails when a repository still exists on the live installation.
func accDestroyed(s *terraform.State) error {
	c, err := client.New(os.Getenv(EnvEndpoint), os.Getenv(EnvToken), "terraform-provider-stowhouse/acceptance", client.DefaultTimeout)
	if err != nil {
		return err
	}
	for _, rs := range s.RootModule().Resources {
		if rs.Type != repoType {
			continue
		}
		_, err := c.GetRepository(context.Background(), rs.Primary.ID)
		if err == nil {
			return fmt.Errorf("repository %q still exists after destroy", rs.Primary.ID)
		}
		if !client.IsNotFound(err) {
			return err
		}
	}
	return nil
}

func TestAccRepository_hosted(t *testing.T) {
	accPreCheck(t)
	name := fmt.Sprintf("tfacc-%d", time.Now().UnixNano())
	const addr = "stowhouse_repository.acc"
	config := func(maxBytes int64) string {
		return fmt.Sprintf(`
resource "stowhouse_repository" "acc" {
  name   = %q
  format = "generic"
  type   = "hosted"
  quota  = { max_bytes = %d }
}
`, name, maxBytes)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		CheckDestroy:             accDestroyed,
		Steps: []resource.TestStep{
			{
				Config: config(1073741824),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "id", name),
					resource.TestCheckResourceAttr(addr, "source", "runtime"),
					resource.TestCheckResourceAttr(addr, "version", "1"),
					resource.TestCheckResourceAttr(addr, "quota.max_bytes", "1073741824"),
				),
			},
			{
				Config: config(2147483648),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "quota.max_bytes", "2147483648"),
					resource.TestCheckResourceAttrSet(addr, "version"),
				),
			},
			{
				ResourceName:      addr,
				ImportState:       true,
				ImportStateId:     name,
				ImportStateVerify: true,
			},
		},
	})
}
