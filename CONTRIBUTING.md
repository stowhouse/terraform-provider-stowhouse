# Contributing

Report bugs and request features in the
[issues](https://github.com/stowhouse/terraform-provider-stowhouse/issues).
Report vulnerabilities privately, as the [security policy](SECURITY.md)
describes.

## Build and test

You need the Go version in `go.mod` and, for some tests, a `terraform` binary on
`PATH`. The Makefile installs every other tool at a pinned version into `./bin`.

```sh
make build    # dist/terraform-provider-stowhouse
make test     # unit tests with the race detector
make docs     # regenerate the example and schema sections of docs/
make check    # vet, lint, tests with a coverage floor, vulnerability scan
```

The tests need no stowhouse server. The client tests run against `httptest`
servers. The resource tests run against an in-memory fake of the admin API, once
through the plugin protocol in-process and once through a real Terraform CLI.
The CLI tests skip where the provider cannot listen on a unix socket, unless
`STOWHOUSE_REQUIRE_TERRAFORM=1` is set, as it is in CI.

`make test-acc` runs against a live server and creates and deletes repositories
there. Use a disposable installation. The
[stowhouse repository](https://github.com/stowhouse/stowhouse) can start one and
run the provider's checkout against it: `make e2e-terraform
TERRAFORM_PROVIDER_DIR=<path>`.

To try a local build, build it and point Terraform at the directory in
`~/.terraformrc`. Then run `terraform plan` without `terraform init`.

```terraform
provider_installation {
  dev_overrides {
    "stowhouse/stowhouse" = "/path/to/terraform-provider-stowhouse/dist"
  }
  direct {}
}
```

## Rules for changes

- Attributes have the names of the fields in the
  [admin API contract](https://github.com/stowhouse/stowhouse/blob/main/internal/api/openapi.yaml).
- An update replaces the whole object on the server, so a field the provider does
  not know must stop the update instead of being erased. Add new server fields to
  the client structs and the schema.
- An attribute left out of the configuration means the server's default, and a
  difference from it must show in the plan.
- New dependencies must be at least two weeks old and have a licence compatible
  with Apache-2.0.

Contributions are licensed under the Apache License 2.0 ([LICENSE](LICENSE)).
