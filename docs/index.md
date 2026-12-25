---
page_title: "stowhouse Provider"
description: |-
  Manages a stowhouse installation through its admin API.
---

# stowhouse Provider

Manages a [stowhouse](https://github.com/stowhouse/stowhouse) installation, an
open-source package and artifact manager, through its admin API: repositories,
policy rules, workload identity federation rules and robot tokens.

Objects defined in the server's configuration file are read-only. Terraform can
manage only those created through the API.

This version is built for and tested with stowhouse 0.12.0. An older server
refuses a setting it does not have.

## Example Usage

```terraform
terraform {
  required_providers {
    stowhouse = {
      source = "stowhouse/stowhouse"
    }
  }
}

# endpoint and token may also come from STOWHOUSE_ENDPOINT and STOWHOUSE_TOKEN.
provider "stowhouse" {
  endpoint = "https://stowhouse.example.com"
}
```

## Authentication

The provider needs an API token with the `admin` scope. A token with the
`viewer` scope can run `terraform plan` but not apply. Set it with the
`STOWHOUSE_TOKEN` environment variable rather than in a configuration file.

The token is sent to the endpoint only: the provider does not follow redirects.
Use an https endpoint. With http the provider warns, because the token is then
readable on the network.

## Changes made outside Terraform

Updates and deletes name the version Terraform last read. If the object was
changed after that, the apply fails with "changed outside Terraform" and
overwrites nothing. Run `terraform plan` to see the change, then apply again.

An update replaces the whole object on the server. If the object has a setting
this version of the provider does not know, the update fails and names the
setting, because it would erase it. Upgrade the provider.

## Schema

### Optional

- `endpoint` (String) The installation's base URL, such as https://stowhouse.example.com. Defaults to STOWHOUSE_ENDPOINT.
- `token` (String, Sensitive) A bearer token with the admin scope (or the viewer scope, for plans only). Defaults to STOWHOUSE_TOKEN.
