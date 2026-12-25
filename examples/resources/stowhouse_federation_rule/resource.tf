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
