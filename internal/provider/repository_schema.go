package provider

import (
	"maps"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/stowhouse/terraform-provider-stowhouse/internal/client"
)

// The specification attributes are named exactly as the contract's
// RepositorySpec fields (snake_case JSON), which convert.go relies on. What
// an attribute is follows from what the server answers when it is not set,
// so that removing it from a configuration, or changing it elsewhere, plans
// a change:
//
//   - opt*: the server leaves it out. Optional only.
//   - def*: the server answers one constant, whatever the repository.
//     Optional and computed, with that constant as the default. Durations
//     are in the server's spelling.
//   - srv*: the server's answer depends on the format, the type or another
//     setting. Optional and computed without a default, so a removal or an
//     outside change is not planned; the description says so.
//
// Settings the server refuses on every runtime repository are left out:
// those that name files, proxies or signing keys of the server, cloud
// credentials, and replication.

// metadataAttributes are the resource's attributes that are not part of
// the specification sent to the server.
var metadataAttributes = map[string]bool{
	"id": true, "version": true, "source": true, "effective_dry_run": true,
	"created_by": true, "created_at": true, "updated_by": true, "updated_at": true,
}

const (
	durationNote = " A duration such as `90s`, `1h30m` or `7d`."
	patternNote  = " In a pattern, `*` matches any characters except `/`, and `**` as a whole segment matches any number of segments: `@acme/*`, `releases/**`."
	// serverNote ends the description of every srv attribute.
	serverNote = " When it is not set, Terraform shows the server's value, and does not plan a change if that value was changed outside Terraform or if you remove the attribute from the configuration. To go back to the default, set it explicitly."
	// serverBlockNote ends the description of every srv block.
	serverBlockNote = " When the block is not set, the server fills it in and Terraform shows its values. Removing the block from the configuration might not plan a change; to go back to a default, set it explicitly."
)

func optString(desc string, v ...validator.String) schema.StringAttribute {
	return schema.StringAttribute{Optional: true, Description: desc, Validators: v}
}

// optDuration is a duration the server leaves out when it is zero, so "0"
// is refused: not setting it says the same.
func optDuration(desc string) schema.StringAttribute {
	return schema.StringAttribute{
		Optional: true, CustomType: DurationType{}, Description: desc + durationNote,
		Validators: []validator.String{positiveDuration{}},
	}
}

func optInt(desc string) schema.Int64Attribute {
	return schema.Int64Attribute{Optional: true, Description: desc}
}

func optBool(desc string) schema.BoolAttribute {
	return schema.BoolAttribute{Optional: true, Description: desc}
}

func optList(desc string) schema.ListAttribute {
	return schema.ListAttribute{Optional: true, ElementType: types.StringType, Description: desc}
}

func optMap(desc string, elem attr.Type) schema.MapAttribute {
	return schema.MapAttribute{Optional: true, ElementType: elem, Description: desc}
}

func optBlock(desc string, attrs map[string]schema.Attribute) schema.SingleNestedAttribute {
	return schema.SingleNestedAttribute{Optional: true, Description: desc, Attributes: attrs}
}

func defString(desc, def string, v ...validator.String) schema.StringAttribute {
	return schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(def), Description: desc, Validators: v}
}

func defDuration(desc, def string) schema.StringAttribute {
	return schema.StringAttribute{
		Optional: true, Computed: true, CustomType: DurationType{},
		Default: stringdefault.StaticString(def), Description: desc + durationNote,
	}
}

func defInt(desc string, def int64) schema.Int64Attribute {
	return schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(def), Description: desc}
}

func defBool(desc string, def bool) schema.BoolAttribute {
	return schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(def), Description: desc}
}

func defList(desc string, def ...string) schema.ListAttribute {
	elems := make([]attr.Value, 0, len(def))
	for _, s := range def {
		elems = append(elems, types.StringValue(s))
	}
	return schema.ListAttribute{
		Optional: true, Computed: true, ElementType: types.StringType, Description: desc,
		Default: listdefault.StaticValue(types.ListValueMust(types.StringType, elems)),
	}
}

// defBlock is a block the server fills with the constant values def.
func defBlock(desc string, attrs map[string]schema.Attribute, def map[string]attr.Value) schema.SingleNestedAttribute {
	at := make(map[string]attr.Type, len(attrs))
	for k, a := range attrs {
		at[k] = a.GetType()
	}
	return schema.SingleNestedAttribute{
		Optional: true, Computed: true, Description: desc, Attributes: attrs,
		Default: objectdefault.StaticValue(types.ObjectValueMust(at, maps.Clone(def))),
	}
}

func srvString(desc string) schema.StringAttribute {
	return schema.StringAttribute{Optional: true, Computed: true, Description: desc + serverNote}
}

func srvInt(desc string, v ...validator.Int64) schema.Int64Attribute {
	return schema.Int64Attribute{Optional: true, Computed: true, Description: desc + serverNote, Validators: v}
}

func srvBool(desc string) schema.BoolAttribute {
	return schema.BoolAttribute{Optional: true, Computed: true, Description: desc + serverNote}
}

func srvList(desc string) schema.ListAttribute {
	return schema.ListAttribute{Optional: true, Computed: true, ElementType: types.StringType, Description: desc + serverNote}
}

func srvBlock(desc string, attrs map[string]schema.Attribute) schema.SingleNestedAttribute {
	return schema.SingleNestedAttribute{Optional: true, Computed: true, Description: desc + serverBlockNote, Attributes: attrs}
}

func computedString(desc string, keep bool) schema.StringAttribute {
	a := schema.StringAttribute{Computed: true, Description: desc}
	if keep {
		a.PlanModifiers = []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	}
	return a
}

func repositorySchema() schema.Schema {
	return schema.Schema{
		Description: "A runtime repository of a stowhouse installation: a proxy, hosted or group repository of any format, " +
			"managed through the admin API. Repositories defined in the server's configuration file are read-only and cannot be managed here.",
		Attributes: map[string]schema.Attribute{
			"id": computedString("The repository's name.", true),
			"name": schema.StringAttribute{
				Required: true,
				Description: "The repository's name and stable identifier: 1 to 64 lowercase letters, digits, `.`, `_` and `-`, starting with a letter or digit. " +
					"Changing it replaces the repository.",
				Validators:    []validator.String{nameValidator{}},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"format": schema.StringAttribute{
				Required: true,
				Description: "The package format: npm, pypi, go, cargo, apt, rpm, maven, generic, oci, helm, nuget, conda, rubygems, terraform, composer, conan or apk. " +
					"go and cargo repositories cannot be groups.",
				Validators: []validator.String{oneOf(client.Formats)},
			},
			"type": schema.StringAttribute{
				Required: true,
				Description: "The repository type: proxy (fetches from an upstream registry and caches), hosted (stores what is published to it) " +
					"or group (serves several repositories of one format under one URL).",
				Validators: []validator.String{oneOf(client.Types)},
			},
			"policy": defList("Names of the policy rules applied to the repository, in order of evaluation. " +
				"Must be empty for a group, whose members apply their own rules, and for a generic proxy. Default [], no rules."),
			"dry_run": optBool("Policy dry-run mode. true evaluates and audits the policy rules but refuses nothing; false enforces them. " +
				"When it is not set, the repository inherits policy.dry_run of the server's configuration; see effective_dry_run."),
			"anonymous_read": optBool("Whether the repository can be read without credentials. true allows it, false refuses it. " +
				"A group can be read without credentials only when all its members can. " +
				"When it is not set, the repository inherits auth.anonymous_read of the server's configuration."),
			"upstream":  upstreamAttribute(),
			"go":        goAttribute(),
			"pypi":      pypiAttribute(),
			"generic":   genericAttribute(),
			"apt":       aptAttribute(),
			"rpm":       rpmAttribute(),
			"apk":       apkAttribute(),
			"maven":     mavenAttribute(),
			"terraform": terraformAttribute(),
			"oci":       ociAttribute(),
			"hosted":    hostedAttribute(),
			"group":     groupAttribute(),
			"retention": retentionAttribute(),
			"quota":     quotaAttribute(),
			"cache":     cacheAttribute(),
			"version": schema.Int64Attribute{
				Computed:    true,
				Description: "The repository's version, which changes with every write. Updates and deletes send it, so that they fail instead of overwriting a change made after Terraform last read the repository.",
			},
			"source":            computedString("Where the repository is defined: runtime (through the admin API) or file (in the server's configuration file). Always runtime for a managed repository.", true),
			"effective_dry_run": schema.BoolAttribute{Computed: true, Description: "The policy dry-run mode in effect: dry_run, or the server's policy.dry_run when dry_run is not set."},
			"created_by":        computedString("Who created the repository.", true),
			"created_at":        computedString("When the repository was created (RFC 3339).", true),
			"updated_by":        computedString("Who last changed the repository.", false),
			"updated_at":        computedString("When the repository was last changed (RFC 3339).", false),
		},
	}
}

func upstreamAttribute() schema.Attribute {
	breaker := map[string]schema.Attribute{
		"failure_threshold": defInt("The number of consecutive failures that opens the breaker; at least 1. Default 5.", 5),
		"open_for":          defDuration("How long the breaker stays open before one request is tried again; must be positive. Default 30s.", "30s"),
	}
	return srvBlock("The registry a proxy fetches from. Proxy repositories only. "+
		"Required, except for the formats that have a default url.", map[string]schema.Attribute{
		"url": srvString("The upstream registry's base URL, http or https, without user info, query or fragment. Required, except for these formats: " +
			"go (default https://proxy.golang.org), cargo (https://index.crates.io), maven (https://repo.maven.apache.org/maven2), " +
			"nuget (https://api.nuget.org/v3/index.json), rubygems (https://rubygems.org), composer (https://repo.packagist.org) and conan (https://center2.conan.io)."),
		"artifact_hosts": srvList("Hosts, besides the one in url, that artifact URLs in upstream metadata can point at: lowercase host names without scheme, port or path, contacted over https. " +
			"The default depends on the format and url: files.pythonhosted.org for pypi; static.crates.io for cargo; storage.googleapis.com for go with proxy.golang.org; " +
			"production.cloudfront.docker.com and production.cloudflare.docker.com for oci with Docker Hub; " +
			"api.github.com, codeload.github.com and packagist.org for composer with Packagist; otherwise []. Set [] to allow only the host in url."),
		"token_realm_hosts": optList("Hosts, besides the one in url, that the upstream can name as its token service, such as auth.docker.io for Docker Hub: " +
			"lowercase host names, contacted over https. They receive the credentials. Default none."),
		"include": optList("Patterns of the only package names the proxy serves; requests for other packages are refused, cached or not. Default none, which serves every package." + patternNote),
		"exclude": optList("Patterns of package names the proxy refuses, cached or not. A name that matches both include and exclude is refused. Default none." + patternNote),
		"offline": optBool("Whether to serve only what is cached, whatever its age, and never contact the upstream. " +
			"Requests for anything else get a 503, and retention and cache eviction delete nothing. Default false."),
		"credentials": optBlock("What the server authenticates to the upstream with. The attributes name where the server finds the secret; they never hold the secret itself. "+
			"Set name alone, or token_env alone, or username_env and password_env together. "+
			"Each environment variable must be listed in runtime_repositories.credential_env of the server's configuration (empty by default) and be set on every replica; "+
			"otherwise the server refuses the repository. Needs an https url, or http to a loopback host. When it is not set, access is anonymous.", map[string]schema.Attribute{
			"name": optString("The name of a credential in the server's upstream_credentials.dir. The credential's own file lists the hosts it can be sent to. " +
				"It does not need an entry in runtime_repositories.credential_env."),
			"username_env": optString("The name of the environment variable on the server that holds the username. Needs password_env."),
			"password_env": optString("The name of the environment variable on the server that holds the password. Needs username_env."),
			"token_env":    optString("The name of the environment variable on the server that holds a bearer token, sent as it is."),
		}),
		"timeout":            defDuration("The time limit of one upstream request, including reading the body; must be positive. Default 60s.", "1m0s"),
		"metadata_ttl":       defDuration("How long cached metadata is used before it is revalidated upstream. `0` revalidates on every request. Default 5m.", "5m0s"),
		"negative_ttl":       defDuration("How long an upstream 404 is cached. `0` does not cache it. Default 5m.", "5m0s"),
		"max_stale":          defDuration("How long after metadata_ttl cached metadata can still be served when the upstream fails. `0` never serves stale metadata. Default 24h.", "24h0m0s"),
		"max_metadata_bytes": defInt("The largest upstream metadata response accepted, in bytes. Default 0, no limit.", 0),
		"max_artifact_bytes": srvInt("The largest upstream artifact accepted, in bytes. The default depends on the format: 52428800 (50 MiB) for cargo, 524288000 (500 MiB) for composer, "+
			"2147483648 (2 GiB) for maven, 5368709120 (5 GiB) for generic and conan. For these formats it must be positive. "+
			"For every other format the default is 0, no limit.", artifactLimit{}),
		"breaker": defBlock("The circuit breaker: after a number of consecutive failures the server stops contacting the upstream for a while.", breaker, map[string]attr.Value{
			"failure_threshold": types.Int64Value(5),
			"open_for":          DurationValue{types.StringValue("30s")},
		}),
	})
}

// The public Go checksum database, which the server uses by default.
const (
	goSumDBName = "sum.golang.org"
	goSumDBURL  = "https://sum.golang.org"
	goSumDBKey  = "sum.golang.org+033de0ae+Ac4zctda0e5eza+HJyk9SxEdh+s3Ux18htTTAD8OuAn8"
)

func goAttribute() schema.Attribute {
	sumdb := map[string]schema.Attribute{
		"name":       defString("The checksum database's name. It must be the name in public_key. Default sum.golang.org.", goSumDBName),
		"url":        srvString("The checksum database's base URL. Required when name is not sum.golang.org, whose default is https://sum.golang.org."),
		"public_key": srvString("The checksum database's verifier key, in the form name+hash+key. Required when name is not sum.golang.org, whose key is the default."),
	}
	return srvBlock("Settings of a go proxy. Go proxies only.", map[string]schema.Attribute{
		"sumdb": defBlock("The checksum database that modules are verified against before they are cached or served. Default sum.golang.org.", sumdb, map[string]attr.Value{
			"name":       types.StringValue(goSumDBName),
			"url":        types.StringValue(goSumDBURL),
			"public_key": types.StringValue(goSumDBKey),
		}),
		"private_patterns": defList("Module path patterns, in the syntax of the go command's GOPRIVATE, of modules that are neither fetched nor looked up in the checksum database. " +
			"Requests for them get a 404. Default []."),
	})
}

func pypiAttribute() schema.Attribute {
	return optBlock("Settings of a pypi proxy. PyPI proxies only.", map[string]schema.Attribute{
		"project_list": optBool("Whether to serve the upstream's list of all projects at /simple/. Default false, which answers a 404 there; installers do not need the list."),
	})
}

func genericAttribute() schema.Attribute {
	return optBlock("Settings of a generic proxy. Generic proxies only. A path is a file's path below upstream.url, without a leading slash.", map[string]schema.Attribute{
		"immutable": optList("Patterns of the paths of files that never change. A cached copy is served without asking the upstream again. " +
			"Default none, which revalidates every file after upstream.metadata_ttl." + patternNote),
		"checksums": optMap("The SHA-256 of files, as 64 lowercase hexadecimal digits, by path. A file whose content does not match is refused. "+
			"A file listed here is also immutable. Default none.", types.StringType),
	})
}

func aptAttribute() schema.Attribute {
	return optBlock("Settings of an apt repository. Required for format apt, and only for it.", map[string]schema.Attribute{
		"distributions": defList("The distributions served, such as `bookworm`. A hosted or group repository needs at least one; a proxy needs this or flat. Default []."),
		"flat":          defList("Proxy only, instead of distributions: the directories of a flat repository (one without dists/), relative to upstream.url. `.` is the URL itself. Default []."),
		"architectures": defList("The Debian architectures. A hosted repository generates an index for each and needs at least one. "+
			"A proxy searches their indexes for architecture-independent packages. Do not list `all`, which is always included. Default [`amd64`].", "amd64"),
		"keys": defList("Proxy only, and required there: ASCII-armored OpenPGP public keys, one of which must have signed the upstream's Release. Default []."),
		"check_valid_until": defBool("Proxy only: whether to refuse a Release whose Valid-Until has passed. "+
			"Set false only for an archive that no longer changes. Default true.", true),
		"component":  optString("Hosted only: the one component of every distribution. Cannot be set together with components. When neither is set, the component is main."),
		"components": defList("Hosted only: the components of every distribution, when there are several. Cannot be set together with component. Default []."),
		"signing_key": optString("Hosted and group only, and required there: the name of the signing_keys entry in the server's configuration that signs the indexes. " +
			"The entry must allow this repository."),
		"contents":    defBool("Hosted only: whether to generate a Contents index, which lists the files of every package, for each architecture of each distribution. Default false.", false),
		"valid_until": defDuration("Hosted only: how long after signing a Release stays valid (its Valid-Until), from 1h to 366d. It is signed again before half of that has passed. Default `0`, which writes no Valid-Until.", "0s"),
	})
}

func rpmAttribute() schema.Attribute {
	return optBlock("Settings of an rpm repository. Required for format rpm, and only for it.", map[string]schema.Attribute{
		"keys": defList("Proxy only: ASCII-armored OpenPGP public keys, one of which must have signed the upstream's repomd.xml. Required unless verify_repomd is false, and then not allowed. Default []."),
		"verify_repomd": defBool("Proxy only: whether the signature of the upstream's repomd.xml is verified against keys. "+
			"Set false for an upstream that does not sign it; upstream.url must then be https. Default true.", true),
		"filter_metadata": defBool("Proxy only: whether to leave the versions that policy refuses out of the metadata. The repomd.xml served is then not signed, so clients must not set repo_gpgcheck. "+
			"false passes the upstream's metadata and signature through, and refused versions fail at download. Default true.", true),
		"paths": defList("Proxy only: the rpm repositories below upstream.url to serve, at most 64, each as the relative path of the directory that holds repodata/. " +
			"A path can contain the dnf variables $releasever and $basearch. Default [], which serves the one repository at upstream.url."),
		"allow_sha1": defBool("Proxy only: whether to serve files that the upstream lists with only a SHA-1 checksum, verified against it. Default false.", false),
		"signing_key": optString("Hosted and group only, and required there: the name of the signing_keys entry in the server's configuration that signs repomd.xml. " +
			"The entry must allow this repository."),
	})
}

func apkAttribute() schema.Attribute {
	return optBlock("Settings of an apk (Alpine) repository. Required for format apk, and only for it.", map[string]schema.Attribute{
		"keys": defList("Proxy only, and required there: RSA public keys in PEM form, one of which must have signed the upstream's indexes. Default []."),
		"filter_index": defBool("Proxy only: whether to leave the packages that policy refuses out of the index and sign it with signing_key. "+
			"false passes the upstream's index and signature through, and refused packages fail at download. Default true.", true),
		"signing_key": optString("The name of the signing_keys entry in the server's configuration, an RSA key, that signs the indexes. The entry must allow this repository. " +
			"Required, except for a proxy with filter_index false, where it is not allowed."),
	})
}

func mavenAttribute() schema.Attribute {
	return srvBlock("Settings of a maven repository. Only for format maven. The server fills it in for a proxy only.", map[string]schema.Attribute{
		"require_checksums": srvBool("Proxy only, and refused on other types: whether to refuse a file for which the upstream publishes no checksum. Default true for a proxy; not set for other types."),
		"version_policy": optString("The versions served and accepted: release (no SNAPSHOT versions), snapshot (only SNAPSHOT versions) or mixed (both). "+
			"When it is not set, a proxy uses release, and a hosted or group repository uses mixed.", oneOf{"release", "snapshot", "mixed"}),
	})
}

func terraformAttribute() schema.Attribute {
	return optBlock("Settings of a terraform proxy. Only for format terraform.", map[string]schema.Attribute{
		"hostname": optString("Proxy only: the host name of the upstream registry in provider source addresses, such as registry.terraform.io, with a port if it is not 443. " +
			"When it is not set, the host in upstream.url is used."),
	})
}

func ociAttribute() schema.Attribute {
	return optBlock("Settings of an oci repository. Only for format oci.", map[string]schema.Attribute{
		"immutable_tags": defList("Hosted only: patterns of tags that cannot be moved or deleted once pushed; `*` matches every tag. Default []."),
		"redirect_downloads": optBool("Hosted and proxy only: whether to answer the download of a blob with a redirect to a short-lived signed URL of the blob store. " +
			"Needs storage.blob.signed_urls in the server's configuration. Default false."),
		"index_upstream_sboms": optBool("Proxy only: whether to index the SBOMs that BuildKit attached to the images pulled, so that policy rules can use them to refuse an image. Default false."),
	})
}

func hostedAttribute() schema.Attribute {
	return srvBlock("Settings of a hosted repository. Hosted repositories only.", map[string]schema.Attribute{
		"deployment": defString("What happens when something that already exists is published again: allow_redeploy replaces it, disable_redeploy refuses it. "+
			"read_only refuses every publish and delete. Default disable_redeploy.", "disable_redeploy", oneOf{"allow_redeploy", "disable_redeploy", "read_only"}),
		"max_upload_bytes": srvInt("The largest file that can be uploaded, in bytes; for oci, the largest blob. Must be positive. " +
			"The default depends on the format: 10737418240 (10 GiB) for oci, 536870912 (512 MiB) for every other format."),
	})
}

func groupAttribute() schema.Attribute {
	return optBlock("The repositories a group serves. Required for type group, and only for it.", map[string]schema.Attribute{
		"members": schema.ListAttribute{
			Required: true, ElementType: types.StringType,
			Description: "Names of the member repositories, in the order they are asked; at least one. Each is a proxy or hosted repository of the group's format, not a group.",
		},
		"writable_member": optString("The hosted member that receives what is published to, or deleted from, the group. When it is not set, the group is read-only."),
		"exclusive": optList("Patterns of package names that only hosted members serve. The group never asks a proxy member for a matching name, " +
			"which prevents dependency confusion. Default none." + patternNote),
	})
}

func retentionAttribute() schema.Attribute {
	return optBlock("Deletes old content of a proxy or hosted repository. Content is deleted only when every criterion that is set agrees, and nothing in protect keeps it. "+
		"At least one criterion is required: unused_for for a proxy; keep_last_tags or untagged_after for hosted oci; keep_last, older_than, unused_for or (maven only) keep_snapshot_builds for every other hosted repository. "+
		"The server's own retention configuration decides when retention runs and whether a run deletes or only reports. When the block is not set, retention deletes nothing.", map[string]schema.Attribute{
		"packages": optList("Patterns of the package names the block applies to; for generic, file paths. Default none, which applies it to every package." + patternNote),
		"versions": optList("Hosted only, every format except generic: patterns of the versions (for oci, tags) the block applies to. Other versions are kept and not counted. " +
			"For oci it needs keep_last_tags. Default none, which applies the block to every version." + patternNote),
		"release_type": optString("Hosted npm, pypi, go, cargo, helm and maven only: limits the block to versions of one type, prerelease or release. Other versions are kept and not counted. "+
			"Needs keep_last, older_than or unused_for. release cannot be used with keep_snapshot_builds. When it is not set, the block applies to every version.", oneOf{"prerelease", "release"}),
		"keep_last": optInt("Criterion: keep the newest N versions of each package; for generic, the newest N files of each directory. At least 1."),
		"order": optString("Hosted npm and pypi only: how keep_last ranks versions, publish (by publish time) or version (by version number). "+
			"On other repositories only publish is allowed. When it is not set, publish is used.", oneOf{"publish", "version"}),
		"keep_last_tags":       optInt("Criterion for hosted oci: keep the newest N tags of each image, by the time each was last pushed. At least 1."),
		"keep_snapshot_builds": optInt("Criterion for hosted maven: keep the newest N timestamped builds of each SNAPSHOT version. From 1 to 100."),
		"older_than":           optDuration("Criterion: keep what was published less than this long ago."),
		"unused_for":           optDuration("Criterion: keep what was downloaded less than this long ago. At least 24h for a proxy and 7d for a hosted repository."),
		"untagged_after":       optDuration("Criterion for hosted oci: delete manifests that no kept tag reaches once they have not been used for this long. At least 1h."),
		"protect": optBlock("What retention never deletes, whatever the criteria say.", map[string]schema.Attribute{
			"packages": optList("Patterns of protected package names; for generic, file paths. Default none." + patternNote),
			"versions": optList("Hosted npm and pypi, and proxies: protected versions, compared exactly. Default none."),
			"tags":     optList("Hosted oci only: patterns of protected tags, such as `release-*`. Default none."),
			"digests":  optList("Hosted oci only: digests of protected manifests, each `sha256:` and 64 lowercase hexadecimal digits. Default none."),
			"builds":   optInt("Hosted only: protect what the last N builds of each build name recorded in the repository. From 1 to 1000. When it is not set, builds protect nothing."),
			"promoted": optBool("Hosted npm and pypi only: whether versions promoted into the repository are protected. When it is not set, they are."),
			"dist_tags": schema.DynamicAttribute{
				Optional:    true,
				Description: "Hosted npm only: `all` protects every version that has a dist-tag; a list protects only the versions with those dist-tags. When it is not set, every version with a dist-tag is protected.",
				Validators:  []validator.Dynamic{distTagsValidator{}},
			},
		}),
		"dry_run": optBool("Whether retention only reports what it would delete from this repository, even when the server's retention deletes. Default false."),
		"audit": optString("How deletions are audited: per_unit writes one event for each deleted version, file or manifest; per_package writes one event for each package and is allowed on proxies only. "+
			"When it is not set, per_unit is used.", oneOf{"per_unit", "per_package"}),
	})
}

func quotaAttribute() schema.Attribute {
	return optBlock("Limits the stored bytes of a hosted repository. Hosted repositories only. A publish that would exceed a limit is refused. "+
		"Set max_bytes, namespaces or both. When the block is not set, there is no limit.", map[string]schema.Attribute{
		"max_bytes": optInt("The limit of the whole repository, in bytes; positive. When it is not set, only the limits in namespaces apply."),
		"namespaces": optMap("Limits of single namespaces, in bytes, by namespace. Hosted npm, oci, generic and maven only. "+
			"A namespace is an npm scope with its `@` (`@acme`), the first path segment of an oci image name or generic path, or a maven groupId. "+
			"A namespace that is not listed has no limit of its own.", types.Int64Type),
	})
}

func cacheAttribute() schema.Attribute {
	return optBlock("Limits the cached bytes of a proxy. Proxy repositories only. A proxy over its budget is never refused a download; "+
		"the server deletes its least recently used content until it is at 90% of the budget. When the block is not set, there is no budget.", map[string]schema.Attribute{
		"max_bytes": schema.Int64Attribute{Required: true, Description: "The budget, in bytes; positive."},
		"evict_interval": optDuration("How often the server checks the proxy against its budget, at least 1m. It then also checks soon after a download takes the proxy over the budget. " +
			"When it is not set, content is deleted only by the server's retention runs that delete."),
	})
}
