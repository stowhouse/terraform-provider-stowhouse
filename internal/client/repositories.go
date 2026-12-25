package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"time"
)

// Repository formats and types the contract names (RepositorySpec).
var (
	Formats = []string{
		"npm", "pypi", "go", "cargo", "apt", "rpm", "maven", "generic", "oci",
		"helm", "nuget", "conda", "rubygems", "terraform", "composer", "conan", "apk",
	}
	Types = []string{"proxy", "hosted", "group"}
)

// Repository is the contract's Repository: a repository with its
// specification as stored, defaults applied.
type Repository struct {
	Name   string          `json:"name"`
	Source string          `json:"source"`
	DryRun bool            `json:"dry_run"`
	Config *RepositorySpec `json:"config"`
	// Version is the runtime repository's version, also sent as its ETag;
	// 0 for a repository defined in the configuration file.
	Version   int64     `json:"version"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedBy string    `json:"updated_by"`
	UpdatedAt time.Time `json:"updated_at"`
	Problem   string    `json:"problem"`
	// UnknownFields are the fields of config this client does not have, as
	// dotted paths: replacing the object would erase them.
	UnknownFields []string `json:"-"`
}

// UnmarshalJSON decodes the object and notes the fields it does not know.
func (r *Repository) UnmarshalJSON(b []byte) error {
	type plain Repository
	if err := json.Unmarshal(b, (*plain)(r)); err != nil {
		return err
	}
	var raw struct {
		Config json.RawMessage `json:"config"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	r.UnknownFields = unknownFields(raw.Config, reflect.TypeFor[RepositorySpec]())
	return nil
}

// RepositorySpec is the contract's RepositorySpec. Durations are strings in
// the configuration file's syntax ("72h", "7d"); the server answers them in
// Go's form ("72h0m0s"). Every optional field is omitted when unset
// (omitzero), so an empty list is still sent: the server tells [] from
// absent.
//
// Fields marked read-only are refused on a runtime repository, but the
// server still answers them there, empty. They are here so that
// UnknownFields does not take them for settings an update would erase.
type RepositorySpec struct {
	Name          string         `json:"name"`
	Format        string         `json:"format"`
	Type          string         `json:"type"`
	Upstream      *UpstreamSpec  `json:"upstream,omitzero"`
	Go            *GoSpec        `json:"go,omitzero"`
	PyPI          *PyPISpec      `json:"pypi,omitzero"`
	Generic       *GenericSpec   `json:"generic,omitzero"`
	Apt           *AptSpec       `json:"apt,omitzero"`
	RPM           *RPMSpec       `json:"rpm,omitzero"`
	APK           *APKSpec       `json:"apk,omitzero"`
	Maven         *MavenSpec     `json:"maven,omitzero"`
	Terraform     *TerraformSpec `json:"terraform,omitzero"`
	Hosted        *HostedSpec    `json:"hosted,omitzero"`
	Group         *GroupSpec     `json:"group,omitzero"`
	OCI           *OCISpec       `json:"oci,omitzero"`
	Policy        []string       `json:"policy,omitzero"`
	DryRun        *bool          `json:"dry_run,omitzero"`
	AnonymousRead *bool          `json:"anonymous_read,omitzero"`
	Retention     *RetentionSpec `json:"retention,omitzero"`
	Quota         *QuotaSpec     `json:"quota,omitzero"`
	Cache         *CacheSpec     `json:"cache,omitzero"`
	// Replication is read, never written: only repositories in the
	// configuration file may replicate, and a request that sets it is
	// refused.
	Replication json.RawMessage `json:"replication,omitzero"`
}

// UpstreamSpec is the contract's UpstreamSpec, without the settings only the
// configuration file may hold.
type UpstreamSpec struct {
	URL              string           `json:"url,omitzero"`
	ArtifactHosts    []string         `json:"artifact_hosts,omitzero"`
	TokenRealmHosts  []string         `json:"token_realm_hosts,omitzero"`
	Include          []string         `json:"include,omitzero"`
	Exclude          []string         `json:"exclude,omitzero"`
	Offline          *bool            `json:"offline,omitzero"`
	Credentials      *CredentialsSpec `json:"credentials,omitzero"`
	Timeout          string           `json:"timeout,omitzero"`
	MetadataTTL      string           `json:"metadata_ttl,omitzero"`
	NegativeTTL      string           `json:"negative_ttl,omitzero"`
	MaxStale         string           `json:"max_stale,omitzero"`
	MaxMetadataBytes *int64           `json:"max_metadata_bytes,omitzero"`
	MaxArtifactBytes *int64           `json:"max_artifact_bytes,omitzero"`
	Breaker          *BreakerSpec     `json:"breaker,omitzero"`
}

// CredentialsSpec names what holds the upstream credentials on the server:
// an entry of its credentials directory, or environment variables. Never
// the values.
type CredentialsSpec struct {
	Name        string `json:"name,omitzero"`
	UsernameEnv string `json:"username_env,omitzero"`
	PasswordEnv string `json:"password_env,omitzero"`
	TokenEnv    string `json:"token_env,omitzero"`
}

// BreakerSpec is the upstream circuit breaker.
type BreakerSpec struct {
	FailureThreshold *int64 `json:"failure_threshold,omitzero"`
	OpenFor          string `json:"open_for,omitzero"`
}

// GoSpec is a go repository's block.
type GoSpec struct {
	SumDB           *SumDBSpec `json:"sumdb,omitzero"`
	PrivatePatterns []string   `json:"private_patterns,omitzero"`
}

// SumDBSpec is the checksum database a go proxy verifies against.
type SumDBSpec struct {
	Name      string `json:"name,omitzero"`
	URL       string `json:"url,omitzero"`
	PublicKey string `json:"public_key,omitzero"`
}

// PyPISpec is a pypi proxy's block.
type PyPISpec struct {
	ProjectList *bool `json:"project_list,omitzero"`
}

// GenericSpec is a generic proxy's block.
type GenericSpec struct {
	Immutable []string          `json:"immutable,omitzero"`
	Checksums map[string]string `json:"checksums,omitzero"`
}

// AptSpec is an apt repository's block.
type AptSpec struct {
	Distributions   []string `json:"distributions,omitzero"`
	Flat            []string `json:"flat,omitzero"`
	Architectures   []string `json:"architectures,omitzero"`
	Keys            []string `json:"keys,omitzero"`
	CheckValidUntil *bool    `json:"check_valid_until,omitzero"`
	Component       string   `json:"component,omitzero"`
	Components      []string `json:"components,omitzero"`
	SigningKey      string   `json:"signing_key,omitzero"`
	Contents        *bool    `json:"contents,omitzero"`
	ValidUntil      string   `json:"valid_until,omitzero"`
	KeyringFiles    []string `json:"keyring_files,omitzero"`   // read-only
	SigningKeyEnv   string   `json:"signing_key_env,omitzero"` // read-only
}

// RPMSpec is an rpm repository's block.
type RPMSpec struct {
	Keys           []string `json:"keys,omitzero"`
	VerifyRepomd   *bool    `json:"verify_repomd,omitzero"`
	FilterMetadata *bool    `json:"filter_metadata,omitzero"`
	Paths          []string `json:"paths,omitzero"`
	AllowSHA1      *bool    `json:"allow_sha1,omitzero"`
	SigningKey     string   `json:"signing_key,omitzero"`
	KeyringFiles   []string `json:"keyring_files,omitzero"`   // read-only
	SigningKeyEnv  string   `json:"signing_key_env,omitzero"` // read-only
}

// APKSpec is an apk repository's block.
type APKSpec struct {
	Keys          []string `json:"keys,omitzero"`
	FilterIndex   *bool    `json:"filter_index,omitzero"`
	SigningKey    string   `json:"signing_key,omitzero"`
	KeyFiles      []string `json:"key_files,omitzero"`       // read-only
	SigningKeyEnv string   `json:"signing_key_env,omitzero"` // read-only
}

// MavenSpec is a maven repository's block.
type MavenSpec struct {
	RequireChecksums *bool  `json:"require_checksums,omitzero"`
	VersionPolicy    string `json:"version_policy,omitzero"`
}

// TerraformSpec is a terraform repository's block.
type TerraformSpec struct {
	Hostname string `json:"hostname,omitzero"`
}

// HostedSpec is a hosted repository's block.
type HostedSpec struct {
	Deployment     string `json:"deployment,omitzero"`
	MaxUploadBytes *int64 `json:"max_upload_bytes,omitzero"`
}

// GroupSpec is a group repository's block.
type GroupSpec struct {
	Members        []string `json:"members,omitzero"`
	WritableMember string   `json:"writable_member,omitzero"`
	Exclusive      []string `json:"exclusive,omitzero"`
}

// OCISpec is an oci repository's block.
type OCISpec struct {
	ImmutableTags      []string `json:"immutable_tags,omitzero"`
	RedirectDownloads  *bool    `json:"redirect_downloads,omitzero"`
	IndexUpstreamSBOMs *bool    `json:"index_upstream_sboms,omitzero"`
}

// RetentionSpec is a repository's retention block.
type RetentionSpec struct {
	Packages           []string     `json:"packages,omitzero"`
	Versions           []string     `json:"versions,omitzero"`
	ReleaseType        string       `json:"release_type,omitzero"`
	KeepLast           *int64       `json:"keep_last,omitzero"`
	Order              string       `json:"order,omitzero"`
	KeepLastTags       *int64       `json:"keep_last_tags,omitzero"`
	KeepSnapshotBuilds *int64       `json:"keep_snapshot_builds,omitzero"`
	OlderThan          string       `json:"older_than,omitzero"`
	UnusedFor          string       `json:"unused_for,omitzero"`
	UntaggedAfter      string       `json:"untagged_after,omitzero"`
	Protect            *ProtectSpec `json:"protect,omitzero"`
	DryRun             *bool        `json:"dry_run,omitzero"`
	Audit              string       `json:"audit,omitzero"`
}

// ProtectSpec lists what retention never deletes.
type ProtectSpec struct {
	Packages []string  `json:"packages,omitzero"`
	Versions []string  `json:"versions,omitzero"`
	Tags     []string  `json:"tags,omitzero"`
	Digests  []string  `json:"digests,omitzero"`
	Builds   *int64    `json:"builds,omitzero"`
	Promoted *bool     `json:"promoted,omitzero"`
	DistTags *DistTags `json:"dist_tags,omitzero"`
}

// DistTags is protect.dist_tags: the string "all", or a list of npm
// dist-tags (a list may name a tag called "all").
type DistTags struct {
	All  bool
	Tags []string
}

// DistTagsAll is the scalar protecting every tagged version.
const DistTagsAll = "all"

// MarshalJSON encodes "all" or the list.
func (d DistTags) MarshalJSON() ([]byte, error) {
	if d.All {
		return json.Marshal(DistTagsAll)
	}
	if d.Tags == nil {
		return []byte("[]"), nil
	}
	return json.Marshal(d.Tags)
}

// UnmarshalJSON decodes "all" or a list of strings.
func (d *DistTags) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		if s != DistTagsAll {
			return fmt.Errorf("dist_tags: %q is neither %q nor a list", s, DistTagsAll)
		}
		*d = DistTags{All: true}
		return nil
	}
	var tags []string
	if err := json.Unmarshal(b, &tags); err != nil {
		return fmt.Errorf("dist_tags: %w", err)
	}
	if tags == nil {
		tags = []string{}
	}
	*d = DistTags{Tags: tags}
	return nil
}

// QuotaSpec is a hosted repository's quota block.
type QuotaSpec struct {
	MaxBytes   *int64           `json:"max_bytes,omitzero"`
	Namespaces map[string]int64 `json:"namespaces,omitzero"`
}

// CacheSpec is a proxy's cache budget.
type CacheSpec struct {
	MaxBytes      *int64 `json:"max_bytes,omitzero"`
	EvictInterval string `json:"evict_interval,omitzero"`
}

func repositoryPath(name string) string { return "/api/v1/repositories/" + url.PathEscape(name) }

// withVersion fills r.Version from the ETag when the body had none.
func withVersion(r *Repository, resp response) *Repository {
	if r.Version == 0 {
		r.Version = parseETag(resp.etag)
	}
	return r
}

// GetRepository reads one repository. A missing one is an error for which
// IsNotFound is true.
func (c *Client) GetRepository(ctx context.Context, name string) (*Repository, error) {
	var r Repository
	resp, err := c.do(ctx, http.MethodGet, repositoryPath(name), "", nil, &r)
	if err != nil {
		return nil, err
	}
	return withVersion(&r, resp), nil
}

// CreateRepository creates a runtime repository. A name already taken is
// an error with code exists.
func (c *Client) CreateRepository(ctx context.Context, spec *RepositorySpec) (*Repository, error) {
	var r Repository
	resp, err := c.do(ctx, http.MethodPost, "/api/v1/repositories", "", spec, &r)
	if err != nil {
		return nil, err
	}
	return withVersion(&r, resp), nil
}

// ReplaceRepository replaces a runtime repository at version. A version that
// is no longer current is an error for which IsStale is true, unless the
// stored repository is already exactly spec, which the server answers 200.
func (c *Client) ReplaceRepository(ctx context.Context, version int64, spec *RepositorySpec) (*Repository, error) {
	if version <= 0 {
		return nil, errors.New("replace repository: no version to send in If-Match")
	}
	var r Repository
	resp, err := c.do(ctx, http.MethodPut, repositoryPath(spec.Name), ifMatch(version), spec, &r)
	if err != nil {
		return nil, err
	}
	return withVersion(&r, resp), nil
}

// DeleteRepository deletes a runtime repository at version. Its stored
// content stays.
func (c *Client) DeleteRepository(ctx context.Context, name string, version int64) error {
	if version <= 0 {
		return errors.New("delete repository: no version to send in If-Match")
	}
	_, err := c.do(ctx, http.MethodDelete, repositoryPath(name), ifMatch(version), nil, nil)
	return err
}

// ListRepositories reads every repository, the configuration file's then
// the runtime ones by name. The API takes no filter: callers filter.
func (c *Client) ListRepositories(ctx context.Context) ([]Repository, error) {
	var out struct {
		Repositories []Repository `json:"repositories"`
	}
	if _, err := c.do(ctx, http.MethodGet, "/api/v1/repositories", "", nil, &out); err != nil {
		return nil, err
	}
	return out.Repositories, nil
}
