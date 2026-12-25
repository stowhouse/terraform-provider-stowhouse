# Security policy

## Reporting a vulnerability

Report it privately. Do not open a public issue, discussion or pull request
that describes it.

1. Open the repository's **Security** tab and choose **Report a
   vulnerability**
   ([direct link](https://github.com/stowhouse/terraform-provider-stowhouse/security/advisories/new)).
   The report is a private advisory that only you and the maintainers see.
2. If GitHub does not offer that button, open an issue that says only that
   you have a security report and need a private channel.

Report a vulnerability in the stowhouse server to
[its own repository](https://github.com/stowhouse/stowhouse/security/policy).

Never include a real token, a state file or a plan file: state holds the
robot tokens Terraform created.

## Supported versions

Only the [latest release](https://github.com/stowhouse/terraform-provider-stowhouse/releases/latest)
gets security fixes, in a new release.

## Using the provider securely

- Set the API token with the `STOWHOUSE_TOKEN` environment variable, not in a
  configuration file.
- Use an https endpoint. The provider sends the token to that endpoint only and
  does not follow redirects.
- Run `terraform plan` in CI with a token that has the `viewer` scope.
- Protect the state. A `stowhouse_robot_token` resource keeps the token in it.
