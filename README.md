# Terraform provider for stowhouse

This provider manages a [stowhouse](https://github.com/stowhouse/stowhouse)
installation, an open-source package and artifact manager, through its admin API.

| Resource | Manages |
|---|---|
| [`stowhouse_repository`](docs/resources/repository.md) | Proxy, hosted and group repositories |
| [`stowhouse_rule`](docs/resources/rule.md) | Policy rules, such as a minimum age or a licence list |
| [`stowhouse_federation_rule`](docs/resources/federation_rule.md) | Access for workloads that sign in with their own OIDC tokens |
| [`stowhouse_robot_token`](docs/resources/robot_token.md) | API tokens for CI and other automation |

The data sources [`stowhouse_repository`](docs/data-sources/repository.md) and
[`stowhouse_repositories`](docs/data-sources/repositories.md) read repositories,
also those defined in the server's configuration file.

The provider is pre-1.0: a minor release can change the schema.

It is built for and tested with stowhouse 0.12.0. An older server refuses a
setting it does not have. With a newer server, the provider refuses to update a
repository or federation rule that uses a setting it does not know, so that it
cannot erase it.

## Use

```terraform
terraform {
  required_providers {
    stowhouse = {
      source = "stowhouse/stowhouse"
    }
  }
}

provider "stowhouse" {
  endpoint = "https://stowhouse.example.com" # or STOWHOUSE_ENDPOINT
  # Set the token with STOWHOUSE_TOKEN, not here.
}

resource "stowhouse_rule" "min_age" {
  name    = "min-age"
  type    = "min-age"
  min_age = "7d"
}

resource "stowhouse_repository" "npmjs" {
  name   = "npmjs"
  format = "npm"
  type   = "proxy"
  upstream = {
    url = "https://registry.npmjs.org"
  }
  policy = [stowhouse_rule.min_age.name]
}

resource "stowhouse_repository" "npm_internal" {
  name   = "npm-internal"
  format = "npm"
  type   = "hosted"
}

# One URL for both. Packages you publish go to npm-internal.
resource "stowhouse_repository" "npm" {
  name   = "npm"
  format = "npm"
  type   = "group"
  group = {
    members         = [stowhouse_repository.npm_internal.name, stowhouse_repository.npmjs.name]
    writable_member = stowhouse_repository.npm_internal.name
  }
}
```

The token needs the `admin` scope. A token with the `viewer` scope can run
`terraform plan` only.

[docs/](docs/index.md) is the reference, and [examples/](examples) has more
configurations.

## Changes made outside Terraform

- A change made before Terraform refreshes shows in the plan.
- A change made between the refresh and the apply stops the apply with "changed
  outside Terraform". Nothing is overwritten. Plan again.
- If an object has a setting this version of the provider does not know, an
  update stops with an error that names it. Upgrade the provider.
- An object deleted outside Terraform is created again by the next apply.

## State holds secrets

A `stowhouse_robot_token` resource keeps the token in the state, because the
server shows it only once. Protect the state as you protect the token.

## More

[Contributing](CONTRIBUTING.md) · [Security policy](SECURITY.md) ·
[Releasing](RELEASING.md) · [Apache License 2.0](LICENSE)
