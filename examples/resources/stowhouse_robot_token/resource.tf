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
