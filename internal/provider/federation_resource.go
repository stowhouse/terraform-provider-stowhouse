package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/stowhouse/terraform-provider-stowhouse/internal/client"
)

var (
	_ resource.Resource                   = (*federationRuleResource)(nil)
	_ resource.ResourceWithConfigure      = (*federationRuleResource)(nil)
	_ resource.ResourceWithImportState    = (*federationRuleResource)(nil)
	_ resource.ResourceWithValidateConfig = (*federationRuleResource)(nil)
)

// federationMetadata are the stowhouse_federation_rule attributes that
// are not part of the FederationRuleSpec sent.
var federationMetadata = map[string]bool{
	"id": true, "version": true, "source": true, "shadowed": true,
	"created_by": true, "created_at": true, "updated_by": true, "updated_at": true,
}

// NewFederationRuleResource returns the stowhouse_federation_rule resource.
func NewFederationRuleResource() resource.Resource { return &federationRuleResource{} }

type federationRuleResource struct {
	client *client.Client
}

func (r *federationRuleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_federation_rule"
}

func (r *federationRuleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A runtime workload identity federation rule: tokens an OIDC issuer signs for an audience, " +
			"whose claims match, are admitted with the rule's repositories, scopes and paths. A runtime rule reads nothing " +
			"from the server's disk (no jwks_file, ca_file or bearer_token_file); rules in the configuration file are read-only.",
		Attributes: map[string]schema.Attribute{
			"id": computedString("The rule's name.", true),
			"name": schema.StringAttribute{
				Required:      true,
				Description:   "The rule's name, part of the principal (`oidc:<name>:<sub>`): 1 to 64 of a-z 0-9 . _ - starting with a letter or digit. Changing it replaces the rule.",
				Validators:    []validator.String{nameValidator{}},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"issuer": schema.StringAttribute{
				Required:    true,
				Description: "Must equal the token's iss exactly; https (http only for a loopback host). Its keys are found by discovery unless jwks_url is set.",
				Validators:  []validator.String{urlValidator{}},
			},
			"audience": schema.StringAttribute{
				Required:    true,
				Description: "Must be one of the token's aud values: an audience unique to this stowhouse, such as its base URL.",
			},
			"jwks_url": schema.StringAttribute{
				Optional:    true,
				Description: "Where the issuer's JSON Web Key Set is read, skipping discovery; https (http only for a loopback host).",
				Validators:  []validator.String{urlValidator{}},
			},
			"max_token_lifetime": schema.StringAttribute{
				Optional: true, Computed: true, CustomType: DurationType{},
				// In the server's spelling, so that an imported rule shows no change.
				Default:     stringdefault.StaticString("1h0m0s"),
				Description: "Refuses a token whose exp - iat is longer: a duration such as \"15m\", positive and at most 24h. Default 1h.",
				Validators:  []validator.String{positiveDuration{}},
			},
			"claims": schema.MapAttribute{
				Required:    true,
				ElementType: types.ListType{ElemType: types.StringType},
				Description: "Claim name to the patterns its value must match (one of them). At least one claim; iss, aud, exp, nbf and iat are checked by the rule's own fields.",
			},
			"repositories": schema.ListAttribute{
				Required: true, ElementType: types.StringType,
				Description: `Repository names an admitted token may reach, or ["*"] for every one.`,
			},
			"scopes": schema.ListAttribute{
				Optional: true, Computed: true, ElementType: types.StringType,
				Default:     listdefault.StaticValue(types.ListValueMust(types.StringType, []attr.Value{types.StringValue(client.ScopeRead)})),
				Description: `read, write, delete, admin, viewer or replicate. Default ["read"]. admin and viewer need repositories ["*"].`,
			},
			"paths": schema.ListAttribute{
				Optional: true, ElementType: types.StringType,
				Description: "Path patterns limiting what the token reaches; none with the admin, viewer or replicate scope.",
			},
			"allowed_cidrs": schema.ListAttribute{
				Optional: true, ElementType: types.StringType,
				Description: "The only address ranges the token is accepted from, such as \"10.0.0.0/8\" or \"2001:db8::/32\", without host bits and at most 32. Unset, every address.",
				Validators:  []validator.List{notEmpty{}},
			},
			"shadowed": schema.BoolAttribute{
				Computed:    true,
				Description: "True when a rule in the configuration file has taken the name: the stored rule is not applied.",
			},
			"version": schema.Int64Attribute{
				Computed:    true,
				Description: "The rule's version (its ETag), sent in If-Match on update and delete.",
			},
			"source":     computedString("Where the rule is defined: runtime for every managed one.", true),
			"created_by": computedString("Who created the rule.", true),
			"created_at": computedString("When the rule was created (RFC 3339).", true),
			"updated_by": computedString("Who last changed the rule.", false),
			"updated_at": computedString("When the rule was last changed (RFC 3339).", false),
		},
	}
}

func (r *federationRuleResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = configuredClient(req.ProviderData, &resp.Diagnostics)
}

// ValidateConfig runs the server's checks of the grants and claims a plan
// can make.
func (r *federationRuleResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var g grantsConfig
	var claims types.Map
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("repositories"), &g.repositories)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("scopes"), &g.scopes)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("paths"), &g.paths)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("claims"), &claims)...)
	if resp.Diagnostics.HasError() {
		return
	}
	validateGrants(ctx, g, &resp.Diagnostics)
	if claims.IsNull() || claims.IsUnknown() {
		return
	}
	if len(claims.Elements()) == 0 {
		resp.Diagnostics.AddAttributeError(path.Root("claims"), "Invalid claims",
			"At least one claim must be matched (such as repository, or sub); without one, every token the issuer signs for the audience would be admitted.")
	}
	for _, name := range sortedKeys(claims.Elements()) {
		at := path.Root("claims").AtMapKey(name)
		switch name {
		case "iss", "aud", "exp", "nbf", "iat":
			resp.Diagnostics.AddAttributeError(at, "Invalid claim", name+" is checked by the rule's own fields; it cannot be matched here.")
			continue
		}
		if l, ok := claims.Elements()[name].(types.List); ok && !l.IsUnknown() && len(l.Elements()) == 0 {
			resp.Diagnostics.AddAttributeError(at, "Invalid claim", "Must list at least one pattern.")
		}
	}
}

func (r *federationRuleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	spec, diags := federationSpecFromValue(req.Plan.Raw)
	if resp.Diagnostics.Append(diags...); diags.HasError() {
		return
	}
	rule, err := r.client.CreateFederationRule(ctx, spec)
	if err != nil {
		summary, detail := describe(kindFederationRule, "create", spec.Name, err)
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	resp.Diagnostics.Append(setFederationState(ctx, &resp.State, rule, req.Plan.Raw)...)
}

func (r *federationRuleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var name types.String
	if resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("name"), &name)...); resp.Diagnostics.HasError() {
		return
	}
	rule, err := r.client.GetFederationRule(ctx, name.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		summary, detail := describe(kindFederationRule, "read", name.ValueString(), err)
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	resp.Diagnostics.Append(setFederationState(ctx, &resp.State, rule, req.State.Raw)...)
}

func (r *federationRuleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	spec, diags := federationSpecFromValue(req.Plan.Raw)
	if resp.Diagnostics.Append(diags...); diags.HasError() {
		return
	}
	version, diags := stateVersion(ctx, req.State)
	if resp.Diagnostics.Append(diags...); diags.HasError() {
		return
	}
	current, err := r.client.GetFederationRule(ctx, spec.Name)
	if err != nil {
		summary, detail := describe(kindFederationRule, "update", spec.Name, err)
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	if resp.Diagnostics.Append(refuseErasing(kindFederationRule, spec.Name, current.UnknownFields)...); resp.Diagnostics.HasError() {
		return
	}
	rule, err := r.client.ReplaceFederationRule(ctx, version, spec)
	if err != nil {
		summary, detail := describe(kindFederationRule, "update", spec.Name, err)
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	resp.Diagnostics.Append(setFederationState(ctx, &resp.State, rule, req.Plan.Raw)...)
}

func (r *federationRuleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var name types.String
	if resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("name"), &name)...); resp.Diagnostics.HasError() {
		return
	}
	version, diags := stateVersion(ctx, req.State)
	if resp.Diagnostics.Append(diags...); diags.HasError() {
		return
	}
	err := r.client.DeleteFederationRule(ctx, name.ValueString(), version)
	if err != nil && !client.IsNotFound(err) {
		summary, detail := describe(kindFederationRule, "delete", name.ValueString(), err)
		resp.Diagnostics.AddError(summary, detail)
	}
}

// ImportState imports a federation rule by its name.
func (r *federationRuleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("name"), req, resp)
}

func federationSpecFromValue(v tftypes.Value) (*client.FederationRuleSpec, diag.Diagnostics) {
	m, diags := planJSON(v, federationMetadata, "federation rule")
	if diags.HasError() {
		return nil, diags
	}
	var spec client.FederationRuleSpec
	if err := decodeJSONMap(m, &spec); err != nil {
		diags.AddError("Cannot convert the planned federation rule", err.Error())
		return nil, diags
	}
	return &spec, diags
}

func setFederationState(ctx context.Context, state *tfsdk.State, rule *client.FederationRule, hint tftypes.Value) diag.Diagnostics {
	if diags := checkManaged(kindFederationRule, rule.Name, rule.Source, rule.Config != nil, rule.Problem); diags.HasError() {
		return diags
	}
	meta := map[string]any{
		"id": rule.Name, "version": json.Number(fmt.Sprint(rule.Version)), "source": rule.Source, "shadowed": rule.Shadowed,
		"created_by": rule.CreatedBy, "updated_by": rule.UpdatedBy,
		"created_at": timeString(rule.CreatedAt), "updated_at": timeString(rule.UpdatedAt),
	}
	return writeState(ctx, state, rule.Config, meta, hint, "federation rule")
}

// urlValidator accepts an absolute https URL, or http for a loopback host,
// as the server does for issuers and key set URLs.
type urlValidator struct{}

func (urlValidator) Description(context.Context) string {
	return "an https URL (http only for a loopback host)"
}

func (v urlValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v urlValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	s := req.ConfigValue.ValueString()
	u, err := url.Parse(s)
	ok := err == nil && u.Host != "" && u.Opaque == "" && u.User == nil &&
		u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" && !strings.Contains(s, "#") &&
		(u.Scheme == "https" || (u.Scheme == "http" && isLoopback(u.Hostname())))
	if !ok {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid URL",
			fmt.Sprintf("%q must be %s, without user info, query or fragment.", s, v.Description(ctx)))
	}
}

// isLoopback is stowhouse's config.IsLoopbackHost: "localhost" or a
// loopback IP address.
func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
