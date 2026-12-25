# A proxy of the public npm registry.
resource "stowhouse_repository" "npmjs" {
  name   = "npmjs"
  format = "npm"
  type   = "proxy"
  upstream = {
    url          = "https://registry.npmjs.org"
    metadata_ttl = "10m"
  }
  # Names of policy rules defined on the server, applied in order.
  policy = ["block-malicious"]
}

# A hosted repository for internal packages, with retention and a quota.
resource "stowhouse_repository" "npm_internal" {
  name   = "npm-internal"
  format = "npm"
  type   = "hosted"
  hosted = {
    deployment = "disable_redeploy"
  }
  quota = {
    max_bytes = 10737418240
  }
  retention = {
    keep_last  = 20
    older_than = "180d"
    protect = {
      dist_tags = "all"
    }
  }
}

# One URL serving both, publishing to the hosted member.
resource "stowhouse_repository" "npm" {
  name   = "npm"
  format = "npm"
  type   = "group"
  group = {
    members         = [stowhouse_repository.npm_internal.name, stowhouse_repository.npmjs.name]
    writable_member = stowhouse_repository.npm_internal.name
    exclusive       = ["@acme/*"]
  }
}

# A proxy of Docker Hub with a cache budget of 100 GiB, which signs in with a
# credential from the server's upstream_credentials.dir.
resource "stowhouse_repository" "dockerhub" {
  name   = "dockerhub"
  format = "oci"
  type   = "proxy"
  upstream = {
    url               = "https://registry-1.docker.io"
    token_realm_hosts = ["auth.docker.io"]
    credentials = {
      name = "dockerhub"
    }
  }
  cache = {
    max_bytes      = 107374182400
    evict_interval = "5m"
  }
}

# A hosted apt repository, signed with a key of the server's signing_keys.
resource "stowhouse_repository" "debs" {
  name   = "debs"
  format = "apt"
  type   = "hosted"
  apt = {
    distributions = ["bookworm"]
    architectures = ["amd64", "arm64"]
    signing_key   = "packages"
  }
}
