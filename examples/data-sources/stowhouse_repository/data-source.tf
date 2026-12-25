# A repository defined in the server's configuration file, which Terraform
# cannot manage but can name.
data "stowhouse_repository" "npmjs" {
  name = "npmjs"
}

resource "stowhouse_repository" "npm" {
  name   = "npm"
  format = data.stowhouse_repository.npmjs.format
  type   = "group"
  group = {
    members = [data.stowhouse_repository.npmjs.name]
  }
}
