// Command terraform-provider-stowhouse is the Terraform provider for
// stowhouse.
package main

import (
	"context"
	"flag"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/stowhouse/terraform-provider-stowhouse/internal/provider"
)

// version is set at build time (-ldflags "-X main.version=...").
var version = "dev"

func main() {
	var debug bool
	flag.BoolVar(&debug, "debug", false, "run the provider with support for debuggers such as delve")
	flag.Parse()

	err := providerserver.Serve(context.Background(), provider.New(version), providerserver.ServeOpts{
		Address: "registry.terraform.io/stowhouse/stowhouse",
		Debug:   debug,
	})
	if err != nil {
		log.Fatal(err)
	}
}
