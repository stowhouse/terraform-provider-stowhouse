---
page_title: "stowhouse_repository Data Source"
description: |-
  Reads one repository by name, runtime or from the configuration file.
---

# stowhouse_repository (Data Source)

Reads one repository by name: a runtime one, or one defined in the
server's configuration file, which the `stowhouse_repository` resource
cannot manage. A `viewer` token suffices.

Its attributes are those of the `stowhouse_repository` resource, all
read-only, with the server's spelling (durations as `"168h0m0s"`) and
defaults, plus `problem`: why a stored repository is not applied, in which
case its specification is unset. A repository that does not exist is an
error.

Settings that only the configuration file can hold are not included: the HTTP
proxy, CA and client certificate of an upstream, keyring files, environment
variables with signing keys, cloud credentials and replication.

## Example Usage

```terraform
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
```

## Schema

### Required

- `name` (String) The repository's name.

### Read-Only

- `anonymous_read` (Boolean) Whether the repository can be read without credentials. true allows it, false refuses it. A group can be read without credentials only when all its members can. When it is not set, the repository inherits auth.anonymous_read of the server's configuration.
- `apk` (Attributes) Settings of an apk (Alpine) repository. Required for format apk, and only for it. (see [below for nested schema](#nestedatt--apk))
- `apt` (Attributes) Settings of an apt repository. Required for format apt, and only for it. (see [below for nested schema](#nestedatt--apt))
- `cache` (Attributes) Limits the cached bytes of a proxy. Proxy repositories only. A proxy over its budget is never refused a download; the server deletes its least recently used content until it is at 90% of the budget. When the block is not set, there is no budget. (see [below for nested schema](#nestedatt--cache))
- `created_at` (String) When the repository was created (RFC 3339).
- `created_by` (String) Who created the repository.
- `dry_run` (Boolean) Policy dry-run mode. true evaluates and audits the policy rules but refuses nothing; false enforces them. When it is not set, the repository inherits policy.dry_run of the server's configuration; see effective_dry_run.
- `effective_dry_run` (Boolean) The policy dry-run mode in effect: dry_run, or the server's policy.dry_run when dry_run is not set.
- `format` (String) The package format: npm, pypi, go, cargo, apt, rpm, maven, generic, oci, helm, nuget, conda, rubygems, terraform, composer, conan or apk. go and cargo repositories cannot be groups.
- `generic` (Attributes) Settings of a generic proxy. Generic proxies only. A path is a file's path below upstream.url, without a leading slash. (see [below for nested schema](#nestedatt--generic))
- `go` (Attributes) Settings of a go proxy. Go proxies only. When the block is not set, the server fills it in and Terraform shows its values. Removing the block from the configuration might not plan a change; to go back to a default, set it explicitly. (see [below for nested schema](#nestedatt--go))
- `group` (Attributes) The repositories a group serves. Required for type group, and only for it. (see [below for nested schema](#nestedatt--group))
- `hosted` (Attributes) Settings of a hosted repository. Hosted repositories only. When the block is not set, the server fills it in and Terraform shows its values. Removing the block from the configuration might not plan a change; to go back to a default, set it explicitly. (see [below for nested schema](#nestedatt--hosted))
- `id` (String) The repository's name.
- `maven` (Attributes) Settings of a maven repository. Only for format maven. The server fills it in for a proxy only. When the block is not set, the server fills it in and Terraform shows its values. Removing the block from the configuration might not plan a change; to go back to a default, set it explicitly. (see [below for nested schema](#nestedatt--maven))
- `oci` (Attributes) Settings of an oci repository. Only for format oci. (see [below for nested schema](#nestedatt--oci))
- `policy` (List of String) Names of the policy rules applied to the repository, in order of evaluation. Must be empty for a group, whose members apply their own rules, and for a generic proxy. Default [], no rules.
- `problem` (String) Why a stored repository is not applied; its specification is then unset.
- `pypi` (Attributes) Settings of a pypi proxy. PyPI proxies only. (see [below for nested schema](#nestedatt--pypi))
- `quota` (Attributes) Limits the stored bytes of a hosted repository. Hosted repositories only. A publish that would exceed a limit is refused. Set max_bytes, namespaces or both. When the block is not set, there is no limit. (see [below for nested schema](#nestedatt--quota))
- `retention` (Attributes) Deletes old content of a proxy or hosted repository. Content is deleted only when every criterion that is set agrees, and nothing in protect keeps it. At least one criterion is required: unused_for for a proxy; keep_last_tags or untagged_after for hosted oci; keep_last, older_than, unused_for or (maven only) keep_snapshot_builds for every other hosted repository. The server's own retention configuration decides when retention runs and whether a run deletes or only reports. When the block is not set, retention deletes nothing. (see [below for nested schema](#nestedatt--retention))
- `rpm` (Attributes) Settings of an rpm repository. Required for format rpm, and only for it. (see [below for nested schema](#nestedatt--rpm))
- `source` (String) Where the repository is defined: runtime (through the admin API) or file (in the server's configuration file). Always runtime for a managed repository.
- `terraform` (Attributes) Settings of a terraform proxy. Only for format terraform. (see [below for nested schema](#nestedatt--terraform))
- `type` (String) The repository type: proxy (fetches from an upstream registry and caches), hosted (stores what is published to it) or group (serves several repositories of one format under one URL).
- `updated_at` (String) When the repository was last changed (RFC 3339).
- `updated_by` (String) Who last changed the repository.
- `upstream` (Attributes) The registry a proxy fetches from. Proxy repositories only. Required, except for the formats that have a default url. When the block is not set, the server fills it in and Terraform shows its values. Removing the block from the configuration might not plan a change; to go back to a default, set it explicitly. (see [below for nested schema](#nestedatt--upstream))
- `version` (Number) The repository's version, which changes with every write. Updates and deletes send it, so that they fail instead of overwriting a change made after Terraform last read the repository.

<a id="nestedatt--apk"></a>
### Nested Schema for `apk`

#### Read-Only

- `filter_index` (Boolean) Proxy only: whether to leave the packages that policy refuses out of the index and sign it with signing_key. false passes the upstream's index and signature through, and refused packages fail at download. Default true.
- `keys` (List of String) Proxy only, and required there: RSA public keys in PEM form, one of which must have signed the upstream's indexes. Default [].
- `signing_key` (String) The name of the signing_keys entry in the server's configuration, an RSA key, that signs the indexes. The entry must allow this repository. Required, except for a proxy with filter_index false, where it is not allowed.

<a id="nestedatt--apt"></a>
### Nested Schema for `apt`

#### Read-Only

- `architectures` (List of String) The Debian architectures. A hosted repository generates an index for each and needs at least one. A proxy searches their indexes for architecture-independent packages. Do not list `all`, which is always included. Default [`amd64`].
- `check_valid_until` (Boolean) Proxy only: whether to refuse a Release whose Valid-Until has passed. Set false only for an archive that no longer changes. Default true.
- `component` (String) Hosted only: the one component of every distribution. Cannot be set together with components. When neither is set, the component is main.
- `components` (List of String) Hosted only: the components of every distribution, when there are several. Cannot be set together with component. Default [].
- `contents` (Boolean) Hosted only: whether to generate a Contents index, which lists the files of every package, for each architecture of each distribution. Default false.
- `distributions` (List of String) The distributions served, such as `bookworm`. A hosted or group repository needs at least one; a proxy needs this or flat. Default [].
- `flat` (List of String) Proxy only, instead of distributions: the directories of a flat repository (one without dists/), relative to upstream.url. `.` is the URL itself. Default [].
- `keys` (List of String) Proxy only, and required there: ASCII-armored OpenPGP public keys, one of which must have signed the upstream's Release. Default [].
- `signing_key` (String) Hosted and group only, and required there: the name of the signing_keys entry in the server's configuration that signs the indexes. The entry must allow this repository.
- `valid_until` (String) Hosted only: how long after signing a Release stays valid (its Valid-Until), from 1h to 366d. It is signed again before half of that has passed. Default `0`, which writes no Valid-Until. A duration such as `90s`, `1h30m` or `7d`.

<a id="nestedatt--cache"></a>
### Nested Schema for `cache`

#### Read-Only

- `evict_interval` (String) How often the server checks the proxy against its budget, at least 1m. It then also checks soon after a download takes the proxy over the budget. When it is not set, content is deleted only by the server's retention runs that delete. A duration such as `90s`, `1h30m` or `7d`.
- `max_bytes` (Number) The budget, in bytes; positive.

<a id="nestedatt--generic"></a>
### Nested Schema for `generic`

#### Read-Only

- `checksums` (Map of String) The SHA-256 of files, as 64 lowercase hexadecimal digits, by path. A file whose content does not match is refused. A file listed here is also immutable. Default none.
- `immutable` (List of String) Patterns of the paths of files that never change. A cached copy is served without asking the upstream again. Default none, which revalidates every file after upstream.metadata_ttl. In a pattern, `*` matches any characters except `/`, and `**` as a whole segment matches any number of segments: `@acme/*`, `releases/**`.

<a id="nestedatt--go"></a>
### Nested Schema for `go`

#### Read-Only

- `private_patterns` (List of String) Module path patterns, in the syntax of the go command's GOPRIVATE, of modules that are neither fetched nor looked up in the checksum database. Requests for them get a 404. Default [].
- `sumdb` (Attributes) The checksum database that modules are verified against before they are cached or served. Default sum.golang.org. (see [below for nested schema](#nestedatt--go--sumdb))

<a id="nestedatt--group"></a>
### Nested Schema for `group`

#### Read-Only

- `exclusive` (List of String) Patterns of package names that only hosted members serve. The group never asks a proxy member for a matching name, which prevents dependency confusion. Default none. In a pattern, `*` matches any characters except `/`, and `**` as a whole segment matches any number of segments: `@acme/*`, `releases/**`.
- `members` (List of String) Names of the member repositories, in the order they are asked; at least one. Each is a proxy or hosted repository of the group's format, not a group.
- `writable_member` (String) The hosted member that receives what is published to, or deleted from, the group. When it is not set, the group is read-only.

<a id="nestedatt--hosted"></a>
### Nested Schema for `hosted`

#### Read-Only

- `deployment` (String) What happens when something that already exists is published again: allow_redeploy replaces it, disable_redeploy refuses it. read_only refuses every publish and delete. Default disable_redeploy.
- `max_upload_bytes` (Number) The largest file that can be uploaded, in bytes; for oci, the largest blob. Must be positive. The default depends on the format: 10737418240 (10 GiB) for oci, 536870912 (512 MiB) for every other format. When it is not set, Terraform shows the server's value, and does not plan a change if that value was changed outside Terraform or if you remove the attribute from the configuration. To go back to the default, set it explicitly.

<a id="nestedatt--maven"></a>
### Nested Schema for `maven`

#### Read-Only

- `require_checksums` (Boolean) Proxy only, and refused on other types: whether to refuse a file for which the upstream publishes no checksum. Default true for a proxy; not set for other types. When it is not set, Terraform shows the server's value, and does not plan a change if that value was changed outside Terraform or if you remove the attribute from the configuration. To go back to the default, set it explicitly.
- `version_policy` (String) The versions served and accepted: release (no SNAPSHOT versions), snapshot (only SNAPSHOT versions) or mixed (both). When it is not set, a proxy uses release, and a hosted or group repository uses mixed.

<a id="nestedatt--oci"></a>
### Nested Schema for `oci`

#### Read-Only

- `immutable_tags` (List of String) Hosted only: patterns of tags that cannot be moved or deleted once pushed; `*` matches every tag. Default [].
- `index_upstream_sboms` (Boolean) Proxy only: whether to index the SBOMs that BuildKit attached to the images pulled, so that policy rules can use them to refuse an image. Default false.
- `redirect_downloads` (Boolean) Hosted and proxy only: whether to answer the download of a blob with a redirect to a short-lived signed URL of the blob store. Needs storage.blob.signed_urls in the server's configuration. Default false.

<a id="nestedatt--pypi"></a>
### Nested Schema for `pypi`

#### Read-Only

- `project_list` (Boolean) Whether to serve the upstream's list of all projects at /simple/. Default false, which answers a 404 there; installers do not need the list.

<a id="nestedatt--quota"></a>
### Nested Schema for `quota`

#### Read-Only

- `max_bytes` (Number) The limit of the whole repository, in bytes; positive. When it is not set, only the limits in namespaces apply.
- `namespaces` (Map of Number) Limits of single namespaces, in bytes, by namespace. Hosted npm, oci, generic and maven only. A namespace is an npm scope with its `@` (`@acme`), the first path segment of an oci image name or generic path, or a maven groupId. A namespace that is not listed has no limit of its own.

<a id="nestedatt--retention"></a>
### Nested Schema for `retention`

#### Read-Only

- `audit` (String) How deletions are audited: per_unit writes one event for each deleted version, file or manifest; per_package writes one event for each package and is allowed on proxies only. When it is not set, per_unit is used.
- `dry_run` (Boolean) Whether retention only reports what it would delete from this repository, even when the server's retention deletes. Default false.
- `keep_last_tags` (Number) Criterion for hosted oci: keep the newest N tags of each image, by the time each was last pushed. At least 1.
- `keep_last` (Number) Criterion: keep the newest N versions of each package; for generic, the newest N files of each directory. At least 1.
- `keep_snapshot_builds` (Number) Criterion for hosted maven: keep the newest N timestamped builds of each SNAPSHOT version. From 1 to 100.
- `older_than` (String) Criterion: keep what was published less than this long ago. A duration such as `90s`, `1h30m` or `7d`.
- `order` (String) Hosted npm and pypi only: how keep_last ranks versions, publish (by publish time) or version (by version number). On other repositories only publish is allowed. When it is not set, publish is used.
- `packages` (List of String) Patterns of the package names the block applies to; for generic, file paths. Default none, which applies it to every package. In a pattern, `*` matches any characters except `/`, and `**` as a whole segment matches any number of segments: `@acme/*`, `releases/**`.
- `protect` (Attributes) What retention never deletes, whatever the criteria say. (see [below for nested schema](#nestedatt--retention--protect))
- `release_type` (String) Hosted npm, pypi, go, cargo, helm and maven only: limits the block to versions of one type, prerelease or release. Other versions are kept and not counted. Needs keep_last, older_than or unused_for. release cannot be used with keep_snapshot_builds. When it is not set, the block applies to every version.
- `untagged_after` (String) Criterion for hosted oci: delete manifests that no kept tag reaches once they have not been used for this long. At least 1h. A duration such as `90s`, `1h30m` or `7d`.
- `unused_for` (String) Criterion: keep what was downloaded less than this long ago. At least 24h for a proxy and 7d for a hosted repository. A duration such as `90s`, `1h30m` or `7d`.
- `versions` (List of String) Hosted only, every format except generic: patterns of the versions (for oci, tags) the block applies to. Other versions are kept and not counted. For oci it needs keep_last_tags. Default none, which applies the block to every version. In a pattern, `*` matches any characters except `/`, and `**` as a whole segment matches any number of segments: `@acme/*`, `releases/**`.

<a id="nestedatt--rpm"></a>
### Nested Schema for `rpm`

#### Read-Only

- `allow_sha1` (Boolean) Proxy only: whether to serve files that the upstream lists with only a SHA-1 checksum, verified against it. Default false.
- `filter_metadata` (Boolean) Proxy only: whether to leave the versions that policy refuses out of the metadata. The repomd.xml served is then not signed, so clients must not set repo_gpgcheck. false passes the upstream's metadata and signature through, and refused versions fail at download. Default true.
- `keys` (List of String) Proxy only: ASCII-armored OpenPGP public keys, one of which must have signed the upstream's repomd.xml. Required unless verify_repomd is false, and then not allowed. Default [].
- `paths` (List of String) Proxy only: the rpm repositories below upstream.url to serve, at most 64, each as the relative path of the directory that holds repodata/. A path can contain the dnf variables $releasever and $basearch. Default [], which serves the one repository at upstream.url.
- `signing_key` (String) Hosted and group only, and required there: the name of the signing_keys entry in the server's configuration that signs repomd.xml. The entry must allow this repository.
- `verify_repomd` (Boolean) Proxy only: whether the signature of the upstream's repomd.xml is verified against keys. Set false for an upstream that does not sign it; upstream.url must then be https. Default true.

<a id="nestedatt--terraform"></a>
### Nested Schema for `terraform`

#### Read-Only

- `hostname` (String) Proxy only: the host name of the upstream registry in provider source addresses, such as registry.terraform.io, with a port if it is not 443. When it is not set, the host in upstream.url is used.

<a id="nestedatt--upstream"></a>
### Nested Schema for `upstream`

#### Read-Only

- `artifact_hosts` (List of String) Hosts, besides the one in url, that artifact URLs in upstream metadata can point at: lowercase host names without scheme, port or path, contacted over https. The default depends on the format and url: files.pythonhosted.org for pypi; static.crates.io for cargo; storage.googleapis.com for go with proxy.golang.org; production.cloudfront.docker.com and production.cloudflare.docker.com for oci with Docker Hub; api.github.com, codeload.github.com and packagist.org for composer with Packagist; otherwise []. Set [] to allow only the host in url. When it is not set, Terraform shows the server's value, and does not plan a change if that value was changed outside Terraform or if you remove the attribute from the configuration. To go back to the default, set it explicitly.
- `breaker` (Attributes) The circuit breaker: after a number of consecutive failures the server stops contacting the upstream for a while. (see [below for nested schema](#nestedatt--upstream--breaker))
- `credentials` (Attributes) What the server authenticates to the upstream with. The attributes name where the server finds the secret; they never hold the secret itself. Set name alone, or token_env alone, or username_env and password_env together. Each environment variable must be listed in runtime_repositories.credential_env of the server's configuration (empty by default) and be set on every replica; otherwise the server refuses the repository. Needs an https url, or http to a loopback host. When it is not set, access is anonymous. (see [below for nested schema](#nestedatt--upstream--credentials))
- `exclude` (List of String) Patterns of package names the proxy refuses, cached or not. A name that matches both include and exclude is refused. Default none. In a pattern, `*` matches any characters except `/`, and `**` as a whole segment matches any number of segments: `@acme/*`, `releases/**`.
- `include` (List of String) Patterns of the only package names the proxy serves; requests for other packages are refused, cached or not. Default none, which serves every package. In a pattern, `*` matches any characters except `/`, and `**` as a whole segment matches any number of segments: `@acme/*`, `releases/**`.
- `max_artifact_bytes` (Number) The largest upstream artifact accepted, in bytes. The default depends on the format: 52428800 (50 MiB) for cargo, 524288000 (500 MiB) for composer, 2147483648 (2 GiB) for maven, 5368709120 (5 GiB) for generic and conan. For these formats it must be positive. For every other format the default is 0, no limit. When it is not set, Terraform shows the server's value, and does not plan a change if that value was changed outside Terraform or if you remove the attribute from the configuration. To go back to the default, set it explicitly.
- `max_metadata_bytes` (Number) The largest upstream metadata response accepted, in bytes. Default 0, no limit.
- `max_stale` (String) How long after metadata_ttl cached metadata can still be served when the upstream fails. `0` never serves stale metadata. Default 24h. A duration such as `90s`, `1h30m` or `7d`.
- `metadata_ttl` (String) How long cached metadata is used before it is revalidated upstream. `0` revalidates on every request. Default 5m. A duration such as `90s`, `1h30m` or `7d`.
- `negative_ttl` (String) How long an upstream 404 is cached. `0` does not cache it. Default 5m. A duration such as `90s`, `1h30m` or `7d`.
- `offline` (Boolean) Whether to serve only what is cached, whatever its age, and never contact the upstream. Requests for anything else get a 503, and retention and cache eviction delete nothing. Default false.
- `timeout` (String) The time limit of one upstream request, including reading the body; must be positive. Default 60s. A duration such as `90s`, `1h30m` or `7d`.
- `token_realm_hosts` (List of String) Hosts, besides the one in url, that the upstream can name as its token service, such as auth.docker.io for Docker Hub: lowercase host names, contacted over https. They receive the credentials. Default none.
- `url` (String) The upstream registry's base URL, http or https, without user info, query or fragment. Required, except for these formats: go (default https://proxy.golang.org), cargo (https://index.crates.io), maven (https://repo.maven.apache.org/maven2), nuget (https://api.nuget.org/v3/index.json), rubygems (https://rubygems.org), composer (https://repo.packagist.org) and conan (https://center2.conan.io). When it is not set, Terraform shows the server's value, and does not plan a change if that value was changed outside Terraform or if you remove the attribute from the configuration. To go back to the default, set it explicitly.

<a id="nestedatt--go--sumdb"></a>
### Nested Schema for `go.sumdb`

#### Read-Only

- `name` (String) The checksum database's name. It must be the name in public_key. Default sum.golang.org.
- `public_key` (String) The checksum database's verifier key, in the form name+hash+key. Required when name is not sum.golang.org, whose key is the default. When it is not set, Terraform shows the server's value, and does not plan a change if that value was changed outside Terraform or if you remove the attribute from the configuration. To go back to the default, set it explicitly.
- `url` (String) The checksum database's base URL. Required when name is not sum.golang.org, whose default is https://sum.golang.org. When it is not set, Terraform shows the server's value, and does not plan a change if that value was changed outside Terraform or if you remove the attribute from the configuration. To go back to the default, set it explicitly.

<a id="nestedatt--retention--protect"></a>
### Nested Schema for `retention.protect`

#### Read-Only

- `builds` (Number) Hosted only: protect what the last N builds of each build name recorded in the repository. From 1 to 1000. When it is not set, builds protect nothing.
- `digests` (List of String) Hosted oci only: digests of protected manifests, each `sha256:` and 64 lowercase hexadecimal digits. Default none.
- `dist_tags` (Dynamic) Hosted npm only: `all` protects every version that has a dist-tag; a list protects only the versions with those dist-tags. When it is not set, every version with a dist-tag is protected.
- `packages` (List of String) Patterns of protected package names; for generic, file paths. Default none. In a pattern, `*` matches any characters except `/`, and `**` as a whole segment matches any number of segments: `@acme/*`, `releases/**`.
- `promoted` (Boolean) Hosted npm and pypi only: whether versions promoted into the repository are protected. When it is not set, they are.
- `tags` (List of String) Hosted oci only: patterns of protected tags, such as `release-*`. Default none.
- `versions` (List of String) Hosted npm and pypi, and proxies: protected versions, compared exactly. Default none.

<a id="nestedatt--upstream--breaker"></a>
### Nested Schema for `upstream.breaker`

#### Read-Only

- `failure_threshold` (Number) The number of consecutive failures that opens the breaker; at least 1. Default 5.
- `open_for` (String) How long the breaker stays open before one request is tried again; must be positive. Default 30s. A duration such as `90s`, `1h30m` or `7d`.

<a id="nestedatt--upstream--credentials"></a>
### Nested Schema for `upstream.credentials`

#### Read-Only

- `name` (String) The name of a credential in the server's upstream_credentials.dir. The credential's own file lists the hosts it can be sent to. It does not need an entry in runtime_repositories.credential_env.
- `password_env` (String) The name of the environment variable on the server that holds the password. Needs username_env.
- `token_env` (String) The name of the environment variable on the server that holds a bearer token, sent as it is.
- `username_env` (String) The name of the environment variable on the server that holds the username. Needs password_env.
