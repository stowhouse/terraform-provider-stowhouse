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
