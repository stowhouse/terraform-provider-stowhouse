package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/stowhouse/terraform-provider-stowhouse/internal/client"
)

var (
	_ resource.Resource                = (*repositoryResource)(nil)
	_ resource.ResourceWithConfigure   = (*repositoryResource)(nil)
	_ resource.ResourceWithImportState = (*repositoryResource)(nil)
)

// NewRepositoryResource returns the stowhouse_repository resource.
func NewRepositoryResource() resource.Resource { return &repositoryResource{} }

type repositoryResource struct {
	client *client.Client
}

func (r *repositoryResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_repository"
}

func (r *repositoryResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = repositorySchema()
}

func (r *repositoryResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = configuredClient(req.ProviderData, &resp.Diagnostics)
}

// configuredClient is the client the provider configured, or nil before it
// is configured.
func configuredClient(data any, diags *diag.Diagnostics) *client.Client {
	if data == nil {
		return nil
	}
	c, ok := data.(*client.Client)
	if !ok {
		diags.AddError("Unexpected provider data", fmt.Sprintf("got %T", data))
	}
	return c
}

func (r *repositoryResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	spec, diags := specFromValue(req.Plan.Raw)
	if resp.Diagnostics.Append(diags...); diags.HasError() {
		return
	}
	repo, err := r.client.CreateRepository(ctx, spec)
	if err != nil {
		summary, detail := describe(kindRepository, "create", spec.Name, err)
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	resp.Diagnostics.Append(setState(ctx, &resp.State, repo, req.Plan.Raw)...)
}

func (r *repositoryResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var name types.String
	if resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("name"), &name)...); resp.Diagnostics.HasError() {
		return
	}
	repo, err := r.client.GetRepository(ctx, name.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		summary, detail := describe(kindRepository, "read", name.ValueString(), err)
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	resp.Diagnostics.Append(setState(ctx, &resp.State, repo, req.State.Raw)...)
}

func (r *repositoryResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	spec, diags := specFromValue(req.Plan.Raw)
	if resp.Diagnostics.Append(diags...); diags.HasError() {
		return
	}
	version, diags := stateVersion(ctx, req.State)
	if resp.Diagnostics.Append(diags...); diags.HasError() {
		return
	}
	current, err := r.client.GetRepository(ctx, spec.Name)
	if err != nil {
		summary, detail := describe(kindRepository, "update", spec.Name, err)
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	if resp.Diagnostics.Append(refuseErasing(kindRepository, spec.Name, current.UnknownFields)...); resp.Diagnostics.HasError() {
		return
	}
	repo, err := r.client.ReplaceRepository(ctx, version, spec)
	if err != nil {
		summary, detail := describe(kindRepository, "update", spec.Name, err)
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	resp.Diagnostics.Append(setState(ctx, &resp.State, repo, req.Plan.Raw)...)
}

func (r *repositoryResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var name types.String
	if resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("name"), &name)...); resp.Diagnostics.HasError() {
		return
	}
	version, diags := stateVersion(ctx, req.State)
	if resp.Diagnostics.Append(diags...); diags.HasError() {
		return
	}
	err := r.client.DeleteRepository(ctx, name.ValueString(), version)
	if err != nil && !client.IsNotFound(err) {
		summary, detail := describe(kindRepository, "delete", name.ValueString(), err)
		resp.Diagnostics.AddError(summary, detail)
	}
}

// ImportState imports a repository by its name.
func (r *repositoryResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("name"), req, resp)
}

// refuseErasing fails an update of an object that holds settings this
// provider does not know: an update replaces the whole object, so it would
// erase them without the plan ever showing it.
func refuseErasing(k objectKind, name string, unknown []string) diag.Diagnostics {
	var diags diag.Diagnostics
	if len(unknown) > 0 {
		diags.AddError(fmt.Sprintf("Cannot update %s %q without losing settings", k.name, name),
			fmt.Sprintf("The server holds settings of this %s that this version of the provider does not know: %s. "+
				"An update replaces the whole %s, so it would erase them. Upgrade the provider to a version that has them, "+
				"or remove them on the server first.", k.name, strings.Join(unknown, ", "), k.name))
	}
	return diags
}

func stateVersion(ctx context.Context, state tfsdk.State) (int64, diag.Diagnostics) {
	var v types.Int64
	diags := state.GetAttribute(ctx, path.Root("version"), &v)
	return v.ValueInt64(), diags
}

// specFromValue builds the specification to send from a planned resource
// value: its non-metadata attributes, without the null and unknown ones.
func specFromValue(v tftypes.Value) (*client.RepositorySpec, diag.Diagnostics) {
	m, diags := planJSON(v, metadataAttributes, "repository")
	if diags.HasError() {
		return nil, diags
	}
	var spec client.RepositorySpec
	if err := decodeJSONMap(m, &spec); err != nil {
		diags.AddError("Cannot convert the planned repository", err.Error())
		return nil, diags
	}
	return &spec, diags
}

// planJSON converts a planned resource value into the JSON object of its
// specification: every attribute but the metadata ones, without the null
// and unknown ones (computed attributes the server fills in).
func planJSON(v tftypes.Value, metadata map[string]bool, what string) (map[string]any, diag.Diagnostics) {
	var diags diag.Diagnostics
	j, err := toJSON(v)
	if err != nil {
		diags.AddError("Cannot convert the planned "+what, err.Error())
		return nil, diags
	}
	m, ok := j.(map[string]any)
	if !ok {
		diags.AddError("Cannot convert the planned "+what, fmt.Sprintf("got %T", j))
		return nil, diags
	}
	for k := range metadata {
		delete(m, k)
	}
	return m, diags
}

// decodeJSONMap decodes m into the typed client struct out, refusing a key
// out does not know: a schema attribute the client does not send fails
// here (and in the tests) instead of being dropped.
func decodeJSONMap(m map[string]any, out any) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return decodeStrict(b, out)
}

// setState writes repo into state, using hint (the plan, or the prior state)
// for the zero values the server leaves out.
func setState(ctx context.Context, state *tfsdk.State, repo *client.Repository, hint tftypes.Value) diag.Diagnostics {
	if diags := checkManaged(kindRepository, repo.Name, repo.Source, repo.Config != nil, repo.Problem); diags.HasError() {
		return diags
	}
	return writeState(ctx, state, repo.Config, repositoryMeta(repo), hint, "repository")
}

// checkManaged refuses an object Terraform cannot manage: one defined in
// the server's configuration file, or a stored one the server cannot
// decode (hasConfig false).
func checkManaged(k objectKind, name, source string, hasConfig bool, problem string) diag.Diagnostics {
	var diags diag.Diagnostics
	if source != "" && source != "runtime" {
		diags.AddError(k.title()+" is read-only",
			fmt.Sprintf("%s %q is defined in the server's configuration file (source %q). "+
				"Only runtime %ss can be managed by Terraform; change it in the configuration file.", k.title(), name, source, k.name))
		return diags
	}
	if !hasConfig {
		diags.AddError("Stored "+k.name+" cannot be read",
			fmt.Sprintf("The server holds %s %q but cannot decode it: %s", k.name, name, problem))
	}
	return diags
}

// repositoryMeta are the metadata attributes of repo.
func repositoryMeta(repo *client.Repository) map[string]any {
	return map[string]any{
		"id": repo.Name, "version": json.Number(fmt.Sprint(repo.Version)), "source": repo.Source,
		"effective_dry_run": repo.DryRun, "created_by": repo.CreatedBy, "updated_by": repo.UpdatedBy,
		"created_at": timeString(repo.CreatedAt), "updated_at": timeString(repo.UpdatedAt),
	}
}

// writeState writes spec, a client specification struct, and the
// metadata attributes meta into state, using hint (the plan, or the prior
// state) for the zero values the server leaves out.
func writeState(ctx context.Context, state *tfsdk.State, spec any, meta map[string]any, hint tftypes.Value, what string) diag.Diagnostics {
	var diags diag.Diagnostics
	m, err := specJSON(spec)
	if err != nil {
		diags.AddError("Cannot read the "+what, err.Error())
		return diags
	}
	for k, v := range meta {
		m[k] = v
	}
	val, err := valueFromJSON(state.Schema.Type().TerraformType(ctx), m, hint)
	if err != nil {
		diags.AddError("Cannot read the "+what, fmt.Sprintf("The server's answer does not fit the schema: %s", err))
		return diags
	}
	state.Raw = val
	return diags
}

// specJSON converts a client specification struct into a generic JSON
// object, numbers as json.Number.
func specJSON(spec any) (map[string]any, error) {
	b, err := json.Marshal(spec)
	if err != nil {
		return nil, err
	}
	return decodeLoose(b)
}

// valueFromJSON converts m into a value of typ, which must be an object
// type.
func valueFromJSON(typ tftypes.Type, m map[string]any, hint tftypes.Value) (tftypes.Value, error) {
	obj, ok := typ.(tftypes.Object)
	if !ok {
		return tftypes.Value{}, fmt.Errorf("unexpected schema type %s", typ)
	}
	return objectFromJSON(obj, m, hint)
}

func timeString(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC().Format(time.RFC3339)
}

// objectKind names a kind of admin API object in diagnostics.
type objectKind struct {
	name       string // "repository"
	collection string // its collection under /api/v1
	inUse      string // what to do about a refused delete (409 in_use)
	exists     string // what to do about a taken name (409 exists); empty: import it
}

var (
	kindRepository = objectKind{name: "repository", collection: "repositories",
		inUse: "Another object names this repository (such as a group listing it as a member); remove it there first."}
	kindRule = objectKind{name: "rule", collection: "rules",
		inUse: "Repositories name this rule in their policy; remove it there first."}
	kindFederationRule = objectKind{name: "federation rule", collection: "federation"}
	kindToken          = objectKind{name: "robot token", collection: "tokens",
		exists: "The name of a robot token is never reused, also after it was revoked or expired, so that the audit log's principals stay unambiguous. Choose another name."}
)

func (k objectKind) title() string { return strings.ToUpper(k.name[:1]) + k.name[1:] }

// describe turns an API error into a diagnostic that says what to do, by the
// error's stable code.
func describe(k objectKind, op, name string, err error) (summary, detail string) {
	summary = fmt.Sprintf("Cannot %s %s %q", op, k.name, name)
	var e *client.Error
	if !errors.As(err, &e) {
		return summary, err.Error()
	}
	switch e.Code {
	case client.CodeStale:
		return fmt.Sprintf("%s %q changed outside Terraform", k.title(), name),
			"The " + k.name + " was changed since Terraform last read it, so the version this plan was made against is no longer current " +
				"and the server refused to overwrite the newer change (412 stale). Run `terraform apply -refresh-only` or `terraform plan` " +
				"to see the change, then apply again.\n\n" + e.Error()
	case client.CodeExists:
		if k.exists != "" {
			return fmt.Sprintf("%s %q already exists", k.title(), name), k.exists + "\n\n" + e.Error()
		}
		return fmt.Sprintf("%s %q already exists", k.title(), name),
			fmt.Sprintf("A %s named %q already exists on the server. To manage it with Terraform, import it: "+
				"terraform import <resource address> %s\n\n%s", k.name, name, name, e.Error())
	case client.CodeReadOnly:
		return fmt.Sprintf("%s %q is read-only", k.title(), name),
			"It is defined in the server's configuration file, or replicated from another server; change it there.\n\n" + e.Error()
	case client.CodeInUse:
		if k.inUse != "" {
			return summary, k.inUse + "\n\n" + e.Error()
		}
	case client.CodeDisabled:
		if k == kindRepository {
			return summary, "Runtime repositories are turned off on this server (runtime_repositories in its configuration).\n\n" + e.Error()
		}
		return summary, "This server does not manage " + k.name + "s through the admin API; check its configuration.\n\n" + e.Error()
	case client.CodeNoSuchEndpoint:
		return summary, "The endpoint does not serve the stowhouse admin API at /api/v1/" + k.collection + "; check the provider's endpoint and the server's version.\n\n" + e.Error()
	case client.CodeUnauthenticated:
		return summary, "The server did not accept the token; check the provider's token (or STOWHOUSE_TOKEN).\n\n" + e.Error()
	case client.CodeForbidden:
		return summary, "The token may not do this: changes need the admin scope (a viewer token only reads).\n\n" + e.Error()
	}
	return summary, e.Error()
}
