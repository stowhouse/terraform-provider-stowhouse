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
