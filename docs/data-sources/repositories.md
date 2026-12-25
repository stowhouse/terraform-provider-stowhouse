---
page_title: "stowhouse_repositories Data Source"
description: |-
  Lists the repositories, optionally of one format or type.
---

# stowhouse_repositories (Data Source)

Lists the repositories of the installation: those of the configuration
file, then the runtime ones by name. A `viewer` token suffices. The admin
API takes no filter, so `format` and `type` filter the list in the
provider.

## Example Usage

```terraform
# Every hosted npm repository, for a token that may publish to all of them.
data "stowhouse_repositories" "npm" {
  format = "npm"
  type   = "hosted"
}

resource "stowhouse_robot_token" "publish" {
  name         = "publish-npm"
  repositories = data.stowhouse_repositories.npm.names
  scopes       = ["read", "write"]
}
```

## Schema

### Optional

- `format` (String) Only repositories of this format: npm, pypi, go, cargo, apt, rpm, maven, generic, oci, helm, nuget, conda, rubygems, terraform, composer, conan or apk.
- `type` (String) Only repositories of this type: proxy, hosted or group.

### Read-Only

- `names` (List of String) The names of the repositories listed, in order.
- `repositories` (Attributes List) The repositories listed, in order. Read one with the stowhouse_repository data source for its whole specification. (see [below for nested schema](#nestedatt--repositories))

<a id="nestedatt--repositories"></a>
### Nested Schema for `repositories`

#### Read-Only

- `effective_dry_run` (Boolean) The effective policy dry-run mode.
- `format` (String) Its format; unset when its specification cannot be read (see problem).
- `name` (String) The repository's name.
- `problem` (String) Why a stored repository is not applied.
- `source` (String) file or runtime.
- `type` (String) Its type; unset when its specification cannot be read (see problem).
- `version` (Number) A runtime repository's version; 0 for one in the configuration file.
