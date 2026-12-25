---
page_title: "stowhouse_federation_rule Resource"
description: |-
  Access for workloads that sign in with their own OIDC tokens.
---

# stowhouse_federation_rule (Resource)

A workload identity federation rule. It lets a workload, such as a GitHub Actions
job or a Kubernetes pod, use its own OIDC token in place of a stored secret. A
token that `issuer` signed for `audience`, and whose claims match `claims`, gets
the rule's `repositories`, `scopes` and `paths`.

Rules defined in the server's configuration file are read-only and cannot be
managed or imported. A rule that reads files on the server (`jwks_file`,
`ca_file` or `bearer_token_file`) can only be defined there.

~> **Match claims that only your workloads have.** Every token the issuer signs
for the audience and whose claims match is admitted. For GitHub Actions, match
`repository_owner` or `repository` without wildcards. The server refuses a GitHub
Actions rule that does not pin the owner.

## Example Usage

```terraform
# GitHub Actions workflows of the acme organization's main branch may
# publish to npm-internal, with no stored secret.
resource "stowhouse_federation_rule" "github_actions" {
  name     = "github-actions"
  issuer   = "https://token.actions.githubusercontent.com"
  audience = "https://stowhouse.example.com"
  claims = {
    repository_owner = ["acme"]
    ref              = ["refs/heads/main"]
  }
  repositories       = ["npm-internal"]
  scopes             = ["read", "write"]
  max_token_lifetime = "15m"
}

# Pods of one Kubernetes service account may read every repository.
resource "stowhouse_federation_rule" "builds" {
  name     = "builds"
  issuer   = "https://oidc.cluster.example.com"
  audience = "stowhouse"
  jwks_url = "https://oidc.cluster.example.com/openid/v1/jwks"
  claims = {
    sub = ["system:serviceaccount:ci:builder"]
  }
  repositories = ["*"]
}
```

## Schema

### Required

- `audience` (String) Must be one of the token's aud values: an audience unique to this stowhouse, such as its base URL.
- `claims` (Map of List of String) Claim name to the patterns its value must match (one of them). At least one claim; iss, aud, exp, nbf and iat are checked by the rule's own fields.
- `issuer` (String) Must equal the token's iss exactly; https (http only for a loopback host). Its keys are found by discovery unless jwks_url is set.
- `name` (String) The rule's name, part of the principal (`oidc:<name>:<sub>`): 1 to 64 of a-z 0-9 . _ - starting with a letter or digit. Changing it replaces the rule.
- `repositories` (List of String) Repository names an admitted token may reach, or ["*"] for every one.

### Optional

- `allowed_cidrs` (List of String) The only address ranges the token is accepted from, such as "10.0.0.0/8" or "2001:db8::/32", without host bits and at most 32. Unset, every address.
- `jwks_url` (String) Where the issuer's JSON Web Key Set is read, skipping discovery; https (http only for a loopback host).
- `max_token_lifetime` (String) Refuses a token whose exp - iat is longer: a duration such as "15m", positive and at most 24h. Default 1h.
- `paths` (List of String) Path patterns limiting what the token reaches; none with the admin, viewer or replicate scope.
- `scopes` (List of String) read, write, delete, admin, viewer or replicate. Default ["read"]. admin and viewer need repositories ["*"].

### Read-Only

- `created_at` (String) When the rule was created (RFC 3339).
- `created_by` (String) Who created the rule.
- `id` (String) The rule's name.
- `shadowed` (Boolean) True when a rule in the configuration file has taken the name: the stored rule is not applied.
- `source` (String) Where the rule is defined: runtime for every managed one.
- `updated_at` (String) When the rule was last changed (RFC 3339).
- `updated_by` (String) Who last changed the rule.
- `version` (Number) The rule's version (its ETag), sent in If-Match on update and delete.

## Import

```shell
terraform import stowhouse_federation_rule.github_actions github-actions
```

The import ID is the rule's name.
