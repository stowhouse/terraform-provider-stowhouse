---
page_title: "stowhouse_rule Resource"
description: |-
  A policy rule, which repositories name in their policy.
---

# stowhouse_rule (Resource)

A policy rule of a stowhouse installation. A repository applies a rule by naming
it in its `policy` list. Rules defined in the server's configuration file are
read-only and cannot be managed or imported.

A rule that a repository still names cannot be deleted. Refer to rules as
`stowhouse_rule.x.name` in repositories, so that Terraform deletes them in the
right order.

## Parameters

A rule type with parameters takes them in one block named after it. Write that
block in `parameters` as JSON, with `jsonencode`:

```terraform
parameters = jsonencode({
  licence = { allow = ["MIT", "Apache-2.0"] }
})
```

The rule types and their parameters are described in
[the supply-chain guide of stowhouse](https://github.com/stowhouse/stowhouse/blob/main/docs/supply-chain.md).
The server checks the parameters when Terraform applies them.

Formatting, the order of keys, and empty values that the server leaves out (such
as `allow = []`) do not show as a change.

## Example Usage

```terraform
# Refuse versions published less than a week ago.
resource "stowhouse_rule" "min_age" {
  name    = "min-age"
  type    = "min-age"
  min_age = "7d"
}

# A rule type with parameters takes them in its block, as JSON.
resource "stowhouse_rule" "licences" {
  name     = "licences"
  type     = "licence"
  on_error = "fail-open"
  parameters = jsonencode({
    licence = {
      deny       = ["AGPL-3.0-only", "GPL-3.0-only"]
      on_unknown = "warn"
      exceptions = [{
        packages = ["@acme/*"]
        reason   = "our own packages"
      }]
    }
  })
}

resource "stowhouse_rule" "dependency_confusion" {
  name = "dependency-confusion"
  type = "dependency-confusion"
  parameters = jsonencode({
    dependency_confusion = {
      internal_names = ["@acme/*"]
      hosted_claims  = true
    }
  })
}

# Repositories name rules in their policy.
resource "stowhouse_repository" "npmjs" {
  name   = "npmjs"
  format = "npm"
  type   = "proxy"
  upstream = {
    url = "https://registry.npmjs.org"
  }
  policy = [
    stowhouse_rule.min_age.name,
    stowhouse_rule.licences.name,
    stowhouse_rule.dependency_confusion.name,
  ]
}
```

## Schema

### Required

- `name` (String) The rule's name and stable identifier: 1 to 64 of a-z 0-9 . _ - starting with a letter or digit. Changing it replaces the rule.
- `type` (String) A rule type the server has registered, such as osv-malicious, min-age, licence, dependency-confusion, vulnerability, osv-vulnerability, package-list, provenance or signature. wasm rules may be defined only in the configuration file.

### Optional

- `dry_run` (Boolean) Record the rule's verdict in the audit log and metrics but always allow. Default false.
- `min_age` (String) For type min-age (and only for it), the time since publication before a version is allowed: a duration such as "7d" or "72h".
- `on_error` (String) What the rule does when it cannot decide: fail-open or fail-closed. Default fail-closed.
- `packages` (List of String) Patterns of the only package names the rule judges. Unset, every package. Not for osv-malicious and dependency-confusion.
- `parameters` (String) The rule type's parameter block, as a JSON object keyed by the block's name: the RuleSpec's open part, such as jsonencode({ licence = { allow = ["MIT", "Apache-2.0"] } }). Formatting, key order and zero-valued fields the server omits do not make a difference; other values compare exactly. Omit it for a type without parameters.
- `stages` (List of String) The only stages the rule judges at: download (what listings show and downloads serve), publish or promote. Unset, every stage its type is judged at. Not for osv-malicious and dependency-confusion.

### Read-Only

- `created_at` (String) When the rule was created (RFC 3339).
- `created_by` (String) Who created the rule.
- `id` (String) The rule's name.
- `source` (String) Where the rule is defined: runtime for every managed one.
- `updated_at` (String) When the rule was last changed (RFC 3339).
- `updated_by` (String) Who last changed the rule.
- `used_by` (List of String) The repositories (from the configuration file and runtime ones) naming the rule.
- `version` (Number) The rule's version (its ETag), sent in If-Match on update and delete.

## Import

```shell
terraform import stowhouse_rule.licences licences
```

The import ID is the rule's name.
