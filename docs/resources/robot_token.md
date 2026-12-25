---
page_title: "stowhouse_robot_token Resource"
description: |-
  A robot token: a bearer token for automation.
---

# stowhouse_robot_token (Resource)

A robot token of a stowhouse installation: a bearer token for CI and other
automation, limited to `repositories`, `scopes` and, if set, `paths` and
`allowed_cidrs`.

## The token is in the state

The server shows the token (`token`, `stw_...`) only when it is created, so
Terraform keeps it in the state. Protect the state as you protect the token.
Pass the attribute to where it is used, such as a CI secret, instead of printing
it.

## Changing a token

A token cannot be changed. Terraform replaces it: it revokes the old token and
creates a new one.

**A replacement needs a new `name`.** The server never reuses a token's name, also
after revocation, so that the names in the audit log stay unambiguous. A plan
that changes an argument but not the name fails, because applying it would revoke
the working token and then fail to create the new one. Put a date in the name,
such as `deploy-2026-11`, and change it along with the other arguments. With
`lifecycle { create_before_destroy = true }` the new token exists before the old
one is revoked.

A value that is known only after apply counts as a change. Do not use
`terraform apply -replace` or `terraform taint` on a token: Terraform revokes it
and then cannot create it again under the same name.

Removing `scopes`, `paths` or `allowed_cidrs` from the configuration asks for the
default, so it replaces a token that has something else.

Destroying the resource revokes the token. If Terraform finds the token revoked
or expired, it drops it from the state, and the next plan creates it again. That
also needs a new name.

If somebody rotates the token's secret outside Terraform, the state still has the
old one. The provider warns about it at every refresh.

## Expiry

Set `expires_at` or `expires_in`, not both. With neither, the token gets the
server's default lifetime, and `expires_at` shows the result. Set
`expires_in = "never"` for a token that never expires; a server with a maximum
lifetime refuses it. Removing both arguments later does not change the token.

## Example Usage

```terraform
# A token for a deploy job that publishes to one hosted repository.
resource "stowhouse_robot_token" "deploy" {
  name         = "deploy-2026-11"
  repositories = ["npm-internal"]
  scopes       = ["read", "write"]
  paths        = ["@acme/*"]
  expires_in   = "90d"
}

# A read-only admin API token for terraform plan in CI and data sources.
resource "stowhouse_robot_token" "plan" {
  name         = "terraform-plan"
  repositories = ["*"]
  scopes       = ["viewer"]
  expires_at   = "2027-06-30T00:00:00Z"
}

# The token is sensitive: hand it to where it is used, such as a CI
# secret, rather than printing it.
output "deploy_token" {
  value     = stowhouse_robot_token.deploy.token
  sensitive = true
}
```

## Schema

### Required

- `name` (String) The token's name, its principal in the audit log: 1 to 64 of a-z 0-9 . _ - starting with a letter or digit. Never reused, also after revocation.
- `repositories` (List of String) Repository names the token may reach, or ["*"] for every one.

### Optional

- `allowed_cidrs` (List of String) The only address ranges the token is accepted from, such as "10.0.0.0/8" or "2001:db8::/32", without host bits and at most 32. Unset, every address.
- `expires_at` (String) When the token stops working, an RFC 3339 time such as "2027-01-31T00:00:00Z"; computed from expires_in when that is set. With both unset the token gets the server's default lifetime (for ever, unless the server sets one), which this then shows.
- `expires_in` (String) How long from its creation the token works, such as "720h" or "30d", or "never"; not with expires_at. The server does not keep it (it keeps expires_at), so an imported token has none.
- `paths` (List of String) Path patterns limiting what the token reaches; none with the admin, viewer or replicate scope.
- `scopes` (List of String) read, write, delete, admin, viewer or replicate; the server's default is ["read"]. admin and viewer need repositories ["*"] and no paths.

### Read-Only

- `active` (Boolean) Whether the token authenticates now. A token found revoked or expired is removed from state.
- `created_at` (String) When the token was created (RFC 3339).
- `created_by` (String) Who created the token.
- `id` (String) The token's name.
- `last_used_at` (String) When the token last authenticated (RFC 3339).
- `revoked_at` (String) When the token was revoked (RFC 3339); unset while it is not.
- `rotated_at` (String) When the token last got a new secret outside Terraform (RFC 3339); unset for never. The token in state is then the replaced one.
- `token` (String, Sensitive) The token itself (stw_...). The server shows it only when the token is created, so it is kept in state from the create; an imported token has none. Treat the state as a secret.

## Import

```shell
terraform import stowhouse_robot_token.plan terraform-plan
```

The import ID is the token's name. The server does not show the token again, so
`token` stays unset. It does not keep `expires_in` either: configure an imported
token with `expires_at`.

A revoked or expired token cannot be imported, nor can a user's personal token or
a token with different scopes for different repositories.
