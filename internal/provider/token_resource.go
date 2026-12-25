package provider

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/stowhouse/terraform-provider-stowhouse/internal/client"
)

var (
	_ resource.Resource                   = (*tokenResource)(nil)
	_ resource.ResourceWithConfigure      = (*tokenResource)(nil)
	_ resource.ResourceWithImportState    = (*tokenResource)(nil)
	_ resource.ResourceWithValidateConfig = (*tokenResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*tokenResource)(nil)
)

// NewTokenResource returns the stowhouse_robot_token resource.
func NewTokenResource() resource.Resource { return &tokenResource{} }

// A robot token cannot be changed, only created and revoked (ADR 0020,
// ADR 0046 section 3), so every configurable attribute replaces it. The
// token itself is in the create answer only: it is kept in state from
// there, and a token imported or read later has none.
type tokenResource struct {
	client *client.Client
}

type tokenModel struct {
	ID           types.String `tfsdk:"id"`
	Name         types.String `tfsdk:"name"`
	Repositories types.List   `tfsdk:"repositories"`
	Scopes       types.List   `tfsdk:"scopes"`
	Paths        types.List   `tfsdk:"paths"`
	AllowedCIDRs types.List   `tfsdk:"allowed_cidrs"`
	ExpiresAt    types.String `tfsdk:"expires_at"`
	ExpiresIn    types.String `tfsdk:"expires_in"`
	Token        types.String `tfsdk:"token"`
	Active       types.Bool   `tfsdk:"active"`
	CreatedAt    types.String `tfsdk:"created_at"`
	CreatedBy    types.String `tfsdk:"created_by"`
	RevokedAt    types.String `tfsdk:"revoked_at"`
	LastUsedAt   types.String `tfsdk:"last_used_at"`
	RotatedAt    types.String `tfsdk:"rotated_at"`
}

func (r *tokenResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_robot_token"
}

func replaceString() []planmodifier.String {
	return []planmodifier.String{stringplanmodifier.RequiresReplace()}
}

func (r *tokenResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A robot token of a stowhouse installation: a bearer token for CI and other automation. " +
			"A token cannot be changed: changing any argument revokes it and creates a new one under the new arguments, " +
			"and since a token's name is never reused, a replacement needs a new name. Destroying it revokes it. " +
			"Do not replace it with terraform apply -replace or terraform taint: that revokes the token and then fails to create it under the same name.",
		Attributes: map[string]schema.Attribute{
			"id": computedString("The token's name.", true),
			"name": schema.StringAttribute{
				Required:      true,
				Description:   "The token's name, its principal in the audit log: 1 to 64 of a-z 0-9 . _ - starting with a letter or digit. Never reused, also after revocation.",
				Validators:    []validator.String{nameValidator{}},
				PlanModifiers: replaceString(),
			},
			"repositories": schema.ListAttribute{
				Required: true, ElementType: types.StringType,
				Description:   `Repository names the token may reach, or ["*"] for every one.`,
				PlanModifiers: []planmodifier.List{listplanmodifier.RequiresReplace()},
			},
			"scopes": schema.ListAttribute{
				Optional: true, Computed: true, ElementType: types.StringType,
				Description:   `read, write, delete, admin, viewer or replicate; the server's default is ["read"]. admin and viewer need repositories ["*"] and no paths.`,
				PlanModifiers: []planmodifier.List{removalReplaces{def: []string{client.ScopeRead}}, listplanmodifier.RequiresReplace()},
			},
			"paths": schema.ListAttribute{
				Optional: true, Computed: true, ElementType: types.StringType,
				Description:   "Path patterns limiting what the token reaches; none with the admin, viewer or replicate scope.",
				PlanModifiers: []planmodifier.List{removalReplaces{def: []string{}}, listplanmodifier.RequiresReplace()},
			},
			"allowed_cidrs": schema.ListAttribute{
				Optional: true, ElementType: types.StringType,
				Description:   "The only address ranges the token is accepted from, such as \"10.0.0.0/8\" or \"2001:db8::/32\", without host bits and at most 32. Unset, every address.",
				Validators:    []validator.List{notEmpty{}},
				PlanModifiers: []planmodifier.List{listplanmodifier.RequiresReplace()},
			},
			"expires_at": schema.StringAttribute{
				Optional: true, Computed: true,
				Description: `When the token stops working, an RFC 3339 time such as "2027-01-31T00:00:00Z"; computed from expires_in when that is set. With both unset the token gets the server's default lifetime (for ever, unless the server sets one), which this then shows.`,
				Validators:  []validator.String{rfc3339Validator{}},
				PlanModifiers: []planmodifier.String{keepExpiry{}, stringplanmodifier.RequiresReplaceIf(
					func(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
						resp.RequiresReplace = !sameExpiry(req.StateValue, req.PlanValue)
					}, "Another time replaces the token.", "Another time replaces the token.")},
			},
			"expires_in": schema.StringAttribute{
				Optional: true,
				Description: `How long from its creation the token works, such as "720h" or "30d", or "never"; not with expires_at. ` +
					"The server does not keep it (it keeps expires_at), so an imported token has none.",
				Validators:    []validator.String{expiresInValidator{}},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIfConfigured()},
			},
			"token": schema.StringAttribute{
				Computed: true, Sensitive: true,
				Description: "The token itself (stw_...). The server shows it only when the token is created, so it is kept in state " +
					"from the create; an imported token has none. Treat the state as a secret.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"active": schema.BoolAttribute{
				Computed:    true,
				Description: "Whether the token authenticates now. A token found revoked or expired is removed from state.",
			},
			"created_at":   computedString("When the token was created (RFC 3339).", true),
			"created_by":   computedString("Who created the token.", true),
			"revoked_at":   computedString("When the token was revoked (RFC 3339); unset while it is not.", false),
			"last_used_at": computedString("When the token last authenticated (RFC 3339).", false),
			"rotated_at":   computedString("When the token last got a new secret outside Terraform (RFC 3339); unset for never. The token in state is then the replaced one.", false),
		},
	}
}

func (r *tokenResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = configuredClient(req.ProviderData, &resp.Diagnostics)
}

// ValidateConfig runs the server's checks of the grants and the expiry a
// plan can make.
func (r *tokenResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m tokenModel
	if resp.Diagnostics.Append(req.Config.Get(ctx, &m)...); resp.Diagnostics.HasError() {
		return
	}
	validateGrants(ctx, grantsConfig{repositories: m.Repositories, scopes: m.Scopes, paths: m.Paths}, &resp.Diagnostics)
	if !m.ExpiresAt.IsNull() && !m.ExpiresIn.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("expires_in"), "Conflicting expiry", "Set expires_at or expires_in, not both.")
	}
}

// ModifyPlan refuses a replacement under the same name. A name is never
// reused, so the apply would revoke the working token and then fail to
// create its successor.
func (r *tokenResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var before, after tokenModel
	resp.Diagnostics.Append(req.State.Get(ctx, &before)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &after)...)
	if resp.Diagnostics.HasError() || !before.Name.Equal(after.Name) {
		return
	}
	var changed []string
	for _, a := range []struct {
		name          string
		before, after attr.Value
	}{
		{"repositories", before.Repositories, after.Repositories},
		{"scopes", before.Scopes, after.Scopes},
		{"paths", before.Paths, after.Paths},
		{"allowed_cidrs", before.AllowedCIDRs, after.AllowedCIDRs},
	} {
		// An unknown value may turn out the same, but Terraform replaces the
		// token either way, and by then it is too late to refuse.
		if !a.before.Equal(a.after) {
			changed = append(changed, a.name)
		}
	}
	if !sameExpiry(before.ExpiresAt, after.ExpiresAt) {
		changed = append(changed, "expires_at")
	}
	// Taking expires_in out of the configuration leaves the token as it is.
	if e := after.ExpiresIn; !e.IsNull() && !before.ExpiresIn.Equal(e) {
		changed = append(changed, "expires_in")
	}
	if len(changed) == 0 {
		return
	}
	resp.Diagnostics.AddAttributeError(path.Root("name"), "A changed robot token needs a new name",
		fmt.Sprintf("This plan changes %s, which replaces the token, and a token's name is never reused: applying it would revoke %q "+
			"and then fail to create the new one. Change name as well, or set the arguments to what the token has. "+
			"A value that is known only after apply counts as a change.",
			strings.Join(changed, ", "), before.Name.ValueString()))
}

func (r *tokenResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan tokenModel
	if resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...); resp.Diagnostics.HasError() {
		return
	}
	tr := &client.TokenRequest{Name: plan.Name.ValueString()}
	resp.Diagnostics.Append(plan.Repositories.ElementsAs(ctx, &tr.Repositories, false)...)
	if !plan.Scopes.IsUnknown() && !plan.Scopes.IsNull() {
		resp.Diagnostics.Append(plan.Scopes.ElementsAs(ctx, &tr.Scopes, false)...)
	}
	if !plan.Paths.IsUnknown() && !plan.Paths.IsNull() {
		resp.Diagnostics.Append(plan.Paths.ElementsAs(ctx, &tr.Paths, false)...)
	}
	if !plan.AllowedCIDRs.IsNull() {
		resp.Diagnostics.Append(plan.AllowedCIDRs.ElementsAs(ctx, &tr.AllowedCIDRs, false)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.ExpiresAt.IsUnknown() {
		tr.ExpiresAt = plan.ExpiresAt.ValueString()
	}
	tr.ExpiresIn = plan.ExpiresIn.ValueString()
	created, err := r.client.CreateToken(ctx, tr)
	if err != nil {
		summary, detail := describe(kindToken, "create", tr.Name, err)
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	// The token exists now and its secret is in this answer only: whatever
	// goes wrong below, state is written with the secret, so that the
	// token is neither lost nor left unmanaged (an error leaves it
	// tainted, and the next apply revokes it).
	state := plan
	state.Token = types.StringValue(created.Secret)
	diags := state.fill(ctx, &created.Token, plan.ExpiresAt)
	if diags.HasError() {
		state.nullUnknown()
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	resp.Diagnostics.Append(diags...)
}

// Read refreshes the token; a revoked or expired one (active false) is gone
// for Terraform and is dropped from state, so the next apply creates it
// again (under a new name, since names are never reused).
func (r *tokenResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state tokenModel
	if resp.Diagnostics.Append(req.State.Get(ctx, &state)...); resp.Diagnostics.HasError() {
		return
	}
	t, err := r.client.GetToken(ctx, state.Name.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		summary, detail := describe(kindToken, "read", state.Name.ValueString(), err)
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	if !t.Active {
		resp.State.RemoveResource(ctx)
		return
	}
	if diags := checkManagedToken(t); diags.HasError() {
		resp.Diagnostics.Append(diags...)
		return
	}
	resp.Diagnostics.Append(state.fill(ctx, t, state.ExpiresAt)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	if !state.RotatedAt.IsNull() && !state.Token.IsNull() {
		resp.Diagnostics.AddAttributeWarning(path.Root("token"), "Robot token was rotated outside Terraform",
			fmt.Sprintf("Robot token %q got a new secret at %s, which only the answer to that request held. The token in state is the one from "+
				"its creation: it has stopped working, or will at the end of the rotation's overlap. Give the resource a new name to have Terraform create a token it knows.",
				t.Name, state.RotatedAt.ValueString()))
	}
}

// checkManagedToken refuses a token this resource cannot describe: read as
// one set of scopes on one set of repositories, a token with grants looks
// broader than it is, and its replacement would be.
func checkManagedToken(t *client.Token) diag.Diagnostics {
	var diags diag.Diagnostics
	switch {
	case t.OwnerUserID != 0:
		diags.AddError(fmt.Sprintf("Token %q belongs to a user", t.Name), "Personal tokens are managed by their owner; only robot tokens can be managed by Terraform.")
	case len(t.Grants) > 0:
		diags.AddError(fmt.Sprintf("Robot token %q has grants per repository", t.Name),
			"stowhouse_robot_token has one set of scopes for all its repositories, so it cannot manage a token whose scopes differ between them.")
	}
	return diags
}

// Update has nothing to send: every change of the token itself replaces it.
// It is called when expires_in is taken out of the configuration, or
// expires_at spells the same time differently.
func (r *tokenResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan tokenModel
	if resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...); resp.Diagnostics.HasError() {
		return
	}
	t, err := r.client.GetToken(ctx, plan.Name.ValueString())
	if err != nil {
		summary, detail := describe(kindToken, "read", plan.Name.ValueString(), err)
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	resp.Diagnostics.Append(plan.fill(ctx, t, plan.ExpiresAt)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete revokes the token. Revoking is idempotent, and one already gone
// is fine.
func (r *tokenResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var name types.String
	if resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("name"), &name)...); resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.client.RevokeToken(ctx, name.ValueString()); err != nil && !client.IsNotFound(err) {
		summary, detail := describe(kindToken, "revoke", name.ValueString(), err)
		resp.Diagnostics.AddError(summary, detail)
	}
}

// ImportState imports a token by its name (its id). The token itself is
// not imported: the server never shows it again.
func (r *tokenResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("name"), req, resp)
}

// fill sets the attributes the server answers from t. expiresAt is the
// configured or stored spelling, kept when it names the same instant.
func (m *tokenModel) fill(ctx context.Context, t *client.Token, expiresAt types.String) diag.Diagnostics {
	var diags, d diag.Diagnostics
	m.ID = types.StringValue(t.Name)
	m.Name = types.StringValue(t.Name)
	m.Repositories, d = types.ListValueFrom(ctx, types.StringType, nonNil(t.Repositories))
	diags.Append(d...)
	m.Scopes, d = types.ListValueFrom(ctx, types.StringType, nonNil(t.Scopes))
	diags.Append(d...)
	m.Paths, d = types.ListValueFrom(ctx, types.StringType, nonNil(t.Paths))
	diags.Append(d...)
	m.AllowedCIDRs = types.ListNull(types.StringType)
	if len(t.AllowedCIDRs) > 0 {
		m.AllowedCIDRs, d = types.ListValueFrom(ctx, types.StringType, t.AllowedCIDRs)
		diags.Append(d...)
	}
	switch {
	case t.ExpiresAt.IsZero():
		m.ExpiresAt = types.StringNull()
	case sameInstant(expiresAt, t.ExpiresAt):
		m.ExpiresAt = expiresAt
	default:
		m.ExpiresAt = types.StringValue(t.ExpiresAt.Format(time.RFC3339Nano))
	}
	m.Active = types.BoolValue(t.Active)
	m.CreatedAt = optTime(t.CreatedAt)
	m.CreatedBy = types.StringValue(t.CreatedBy)
	m.RevokedAt = optTime(t.RevokedAt)
	m.LastUsedAt = optTime(t.LastUsedAt)
	m.RotatedAt = optTime(t.RotatedAt)
	if m.Token.IsUnknown() {
		m.Token = types.StringNull()
	}
	return diags
}

// nullUnknown sets the attributes still unknown to null: state may hold
// no unknown value.
func (m *tokenModel) nullUnknown() {
	for _, l := range []*types.List{&m.Repositories, &m.Scopes, &m.Paths} {
		if l.IsUnknown() {
			*l = types.ListNull(types.StringType)
		}
	}
	for _, s := range []*types.String{&m.ID, &m.ExpiresAt, &m.CreatedAt, &m.CreatedBy, &m.RevokedAt, &m.LastUsedAt, &m.RotatedAt} {
		if s.IsUnknown() {
			*s = types.StringNull()
		}
	}
	if m.Active.IsUnknown() {
		m.Active = types.BoolNull()
	}
}

// removalReplaces plans an optional, computed list left out of the
// configuration: unchanged while the token holds the server's default
// def, and otherwise replaced by a token with the default, since removing
// the argument asks for the default. On create it leaves the value to the
// server.
type removalReplaces struct{ def []string }

func (m removalReplaces) Description(context.Context) string {
	return "Removing the argument replaces the token with one that has the server's default."
}

func (m removalReplaces) MarkdownDescription(ctx context.Context) string { return m.Description(ctx) }

func (m removalReplaces) PlanModifyList(ctx context.Context, req planmodifier.ListRequest, resp *planmodifier.ListResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() || !req.ConfigValue.IsNull() {
		return
	}
	def, diags := types.ListValueFrom(ctx, types.StringType, m.def)
	if resp.Diagnostics.Append(diags...); diags.HasError() {
		return
	}
	resp.PlanValue = def
	if !req.StateValue.Equal(def) {
		resp.RequiresReplace = true
	}
}

// keepExpiry plans expires_at when the configuration does not set it: the
// token keeps the expiry it has. The server gives a token without one its
// own default lifetime, so an expiry nobody configured is no change to make.
type keepExpiry struct{}

func (keepExpiry) Description(context.Context) string {
	return "Unset, the token keeps the expiry it has."
}

func (m keepExpiry) MarkdownDescription(ctx context.Context) string { return m.Description(ctx) }

func (keepExpiry) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if !req.State.Raw.IsNull() && !req.Plan.Raw.IsNull() && req.ConfigValue.IsNull() {
		resp.PlanValue = req.StateValue
	}
}

// expiresInValidator accepts what the server does for expires_in: a
// positive duration, or "never".
type expiresInValidator struct{}

func (expiresInValidator) Description(context.Context) string {
	return `a positive duration, such as "720h" or "30d", or "never"`
}

func (v expiresInValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v expiresInValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() || req.ConfigValue.ValueString() == client.ExpiresNever {
		return
	}
	if d, err := parseDuration(req.ConfigValue.ValueString()); err != nil || d <= 0 {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid expires_in", "Must be "+v.Description(ctx)+".")
	}
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func optTime(t time.Time) types.String {
	if t.IsZero() {
		return types.StringNull()
	}
	return types.StringValue(t.UTC().Format(time.RFC3339))
}

// sameInstant reports whether s is an RFC 3339 time equal to t.
func sameInstant(s types.String, t time.Time) bool {
	if s.IsNull() || s.IsUnknown() {
		return false
	}
	p, err := time.Parse(time.RFC3339, s.ValueString())
	return err == nil && p.Equal(t)
}

// sameExpiry reports whether two values of expires_at are the same time,
// however it is spelled, or both none.
func sameExpiry(a, b types.String) bool {
	if a.Equal(b) {
		return true
	}
	t, err := time.Parse(time.RFC3339, b.ValueString())
	return err == nil && sameInstant(a, t)
}

// rfc3339Validator accepts an RFC 3339 time, as the server does for
// expires_at.
type rfc3339Validator struct{}

func (rfc3339Validator) Description(context.Context) string {
	return `an RFC 3339 time, such as "2027-01-31T00:00:00Z"`
}

func (v rfc3339Validator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v rfc3339Validator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if _, err := time.Parse(time.RFC3339, req.ConfigValue.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid time", "Must be "+v.Description(ctx)+".")
	}
}
