# Releasing

A pushed `v*` tag runs `.github/workflows/release.yml`. It runs the checks of
`ci.yml` on the tagged commit. Then GoReleaser builds the provider zips, the
registry manifest and `SHA256SUMS`, signs `SHA256SUMS`, and creates the GitHub
release. The Terraform and OpenTofu registries read releases from GitHub.

## Tagging

1. Merge to `main` with CI green.
2. In the [stowhouse](https://github.com/stowhouse/stowhouse) repository, run the
   workflow **Terraform acceptance** with this repository's `main` as
   `provider_ref`. It runs the provider against a live server.
3. Tag and push:

   ```sh
   git tag -s v0.1.0 -m "v0.1.0"
   git push origin v0.1.0
   ```

4. Watch the Release workflow. The release must have the zips,
   `*_SHA256SUMS`, `*_SHA256SUMS.sig` and `*_manifest.json`.

Never move or reuse a tag: users' lock files record its checksums. Fix a bad
release with a new version.

`make release-check` builds everything into `dist/`, signs it with a throwaway
key and verifies the signature. CI runs it on every pull request.

## One-time setup

### Signing key

1. Make a dedicated key with a passphrase. It must be **RSA**: the
   [Terraform registry](https://developer.hashicorp.com/terraform/registry/providers/publishing)
   does not accept ECC keys, which GnuPG makes by default.

   ```sh
   gpg --quick-generate-key "stowhouse Terraform provider" rsa4096 sign never
   gpg --list-secret-keys --keyid-format long
   ```

2. Add two repository secrets (Settings, Secrets and variables, Actions):
   - `GPG_PRIVATE_KEY`: the output of `gpg --armor --export-secret-keys <fingerprint>`
   - `PASSPHRASE`: the key's passphrase

### Terraform registry

The repository must be public. An owner of the GitHub organisation signs in to
[registry.terraform.io](https://registry.terraform.io) with GitHub, then:

1. adds the public key (`gpg --armor --export <fingerprint>`) for the `stowhouse`
   namespace under User Settings, Signing Keys;
2. publishes the provider from this repository. The registry adds a webhook that
   tells it about later releases.

The provider's address is then `stowhouse/stowhouse`. Changing it later breaks
every configuration that names it.

### OpenTofu registry

Submit the provider, and then its public key, with the two issue forms of
[opentofu/registry](https://github.com/opentofu/registry). They accept only
submissions made on the website.
