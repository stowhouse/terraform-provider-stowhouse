package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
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
	_ resource.Resource                   = (*ruleResource)(nil)
	_ resource.ResourceWithConfigure      = (*ruleResource)(nil)
	_ resource.ResourceWithImportState    = (*ruleResource)(nil)
	_ resource.ResourceWithValidateConfig = (*ruleResource)(nil)
)

// Rule types the configuration knows about at plan time. The server's
// registry decides the rest: a type it does not know is its error.
const (
	ruleTypeMinAge = "min-age"
	// ruleTypeWASM may be defined only in the configuration file.
	ruleTypeWASM = "wasm"
)

// ruleMetadata are the stowhouse_rule attributes that are not part of the
// RuleSpec sent. parameters is part of it, but merged into the object
// rather than sent under its own key.
var ruleMetadata = map[string]bool{
	"id": true, "version": true, "source": true, "used_by": true,
	"created_by": true, "created_at": true, "updated_by": true, "updated_at": true,
}

// NewRuleResource returns the stowhouse_rule resource.
func NewRuleResource() resource.Resource { return &ruleResource{} }

type ruleResource struct {
	client *client.Client
}

func (r *ruleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_rule"
}

func (r *ruleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A runtime policy rule of a stowhouse installation, which repositories name in their policy. " +
			"Rules defined in the configuration file are read-only and cannot be managed here.",
		Attributes: map[string]schema.Attribute{
			"id": computedString("The rule's name.", true),
			"name": schema.StringAttribute{
				Required:      true,
				Description:   "The rule's name and stable identifier: 1 to 64 of a-z 0-9 . _ - starting with a letter or digit. Changing it replaces the rule.",
				Validators:    []validator.String{nameValidator{}},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"type": schema.StringAttribute{
				Required: true,
				Description: "A rule type the server has registered, such as osv-malicious, min-age, licence, dependency-confusion, " +
					"vulnerability, osv-vulnerability, package-list, provenance or signature. wasm rules may be defined only in the configuration file.",
			},
			"min_age": schema.StringAttribute{
				Optional: true, CustomType: DurationType{},
				Description: `For type min-age (and only for it), the time since publication before a version is allowed: a duration such as "7d" or "72h".`,
			},
			"on_error": schema.StringAttribute{
				Optional: true, Computed: true,
				Default:     stringdefault.StaticString("fail-closed"),
				Description: "What the rule does when it cannot decide: fail-open or fail-closed. Default fail-closed.",
				Validators:  []validator.String{oneOf(client.OnErrorValues)},
			},
			"dry_run": schema.BoolAttribute{
				Optional: true, Computed: true,
				Default:     booldefault.StaticBool(false),
				Description: "Record the rule's verdict in the audit log and metrics but always allow. Default false.",
			},
			"stages": schema.ListAttribute{
				Optional: true, ElementType: types.StringType,
				Description: "The only stages the rule judges at: download (what listings show and downloads serve), publish or promote. Unset, every stage its type is judged at. " +
					"Not for osv-malicious and dependency-confusion.",
				Validators: []validator.List{notEmpty{}},
			},
			"packages": schema.ListAttribute{
				Optional: true, ElementType: types.StringType,
				Description: "Patterns of the only package names the rule judges. Unset, every package. Not for osv-malicious and dependency-confusion.",
				Validators:  []validator.List{notEmpty{}},
			},
			"parameters": schema.StringAttribute{
				Optional: true, CustomType: JSONType{},
				Description: "The rule type's parameter block, as a JSON object keyed by the block's name: the RuleSpec's open " +
					`part, such as jsonencode({ licence = { allow = ["MIT", "Apache-2.0"] } }). Formatting, key order and zero-valued ` +
					"fields the server omits do not make a difference; other values compare exactly. Omit it for a type without parameters.",
			},
			"used_by": schema.ListAttribute{
				Computed: true, ElementType: types.StringType,
				Description: "The repositories (from the configuration file and runtime ones) naming the rule.",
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

func (r *ruleResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = configuredClient(req.ProviderData, &resp.Diagnostics)
}

// ValidateConfig runs the server's checks a plan can make: the type's own
// fields, and parameter blocks that are objects under keys that are not
// rule fields.
func (r *ruleResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var typ types.String
	var minAge DurationValue
	var params JSONValue
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("type"), &typ)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("min_age"), &minAge)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("parameters"), &params)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !typ.IsUnknown() && !typ.IsNull() && !minAge.IsUnknown() {
		switch t := typ.ValueString(); {
		case t == ruleTypeWASM:
			resp.Diagnostics.AddAttributeError(path.Root("type"), "Invalid rule type",
				"Only rules in the configuration file may load a WASM module: a runtime rule could otherwise make every node read a file its admin names.")
		case t == ruleTypeMinAge && minAge.IsNull():
			resp.Diagnostics.AddAttributeError(path.Root("min_age"), "Missing min_age", "Required for type min-age, and positive.")
		case t != ruleTypeMinAge && !minAge.IsNull():
			resp.Diagnostics.AddAttributeError(path.Root("min_age"), "Invalid min_age", "Set only for type min-age.")
		}
	}
	if !minAge.IsNull() && !minAge.IsUnknown() {
		if d, err := parseDuration(minAge.ValueString()); err == nil && d <= 0 {
			resp.Diagnostics.AddAttributeError(path.Root("min_age"), "Invalid min_age", "Must be positive.")
		}
	}
	if params.IsNull() || params.IsUnknown() {
		return
	}
	blocks, err := jsonObject(params.ValueString())
	if err != nil {
		return // reported by the type's validation
	}
	if len(blocks) == 0 {
		resp.Diagnostics.AddAttributeError(path.Root("parameters"), "Invalid parameters", "Holds no parameter block; omit it for a type without parameters.")
	}
	for _, k := range sortedKeys(blocks) {
		switch {
		case slices.Contains(client.RuleBaseFields, k):
			resp.Diagnostics.AddAttributeError(path.Root("parameters"), "Invalid parameters",
				fmt.Sprintf("%q is a field of the rule itself; set it as the attribute %s, not in parameters.", k, k))
		default:
			if _, err := jsonObject(string(blocks[k])); err != nil {
				resp.Diagnostics.AddAttributeError(path.Root("parameters"), "Invalid parameters",
					fmt.Sprintf("The parameter block %q must be a JSON object.", k))
			}
		}
	}
}

func (r *ruleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	spec, diags := ruleSpecFromValue(req.Plan.Raw)
	if resp.Diagnostics.Append(diags...); diags.HasError() {
		return
	}
	rule, err := r.client.CreateRule(ctx, spec)
	if err != nil {
		summary, detail := describe(kindRule, "create", spec.Name, err)
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	resp.Diagnostics.Append(setRuleState(ctx, &resp.State, rule, req.Plan.Raw)...)
}

func (r *ruleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var name types.String
	if resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("name"), &name)...); resp.Diagnostics.HasError() {
		return
	}
	rule, err := r.client.GetRule(ctx, name.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		summary, detail := describe(kindRule, "read", name.ValueString(), err)
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	resp.Diagnostics.Append(setRuleState(ctx, &resp.State, rule, req.State.Raw)...)
}

func (r *ruleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	spec, diags := ruleSpecFromValue(req.Plan.Raw)
	if resp.Diagnostics.Append(diags...); diags.HasError() {
		return
	}
	version, diags := stateVersion(ctx, req.State)
	if resp.Diagnostics.Append(diags...); diags.HasError() {
		return
	}
	rule, err := r.client.ReplaceRule(ctx, version, spec)
	if err != nil {
		summary, detail := describe(kindRule, "update", spec.Name, err)
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	resp.Diagnostics.Append(setRuleState(ctx, &resp.State, rule, req.Plan.Raw)...)
}

func (r *ruleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var name types.String
	if resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("name"), &name)...); resp.Diagnostics.HasError() {
		return
	}
	version, diags := stateVersion(ctx, req.State)
	if resp.Diagnostics.Append(diags...); diags.HasError() {
		return
	}
	err := r.client.DeleteRule(ctx, name.ValueString(), version)
	if err != nil && !client.IsNotFound(err) {
		summary, detail := describe(kindRule, "delete", name.ValueString(), err)
		resp.Diagnostics.AddError(summary, detail)
	}
}

// ImportState imports a rule by its name.
func (r *ruleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("name"), req, resp)
}

// ruleSpecFromValue builds the RuleSpec to send from a planned value: the
// typed attributes, with the parameter blocks merged in.
func ruleSpecFromValue(v tftypes.Value) (*client.RuleSpec, diag.Diagnostics) {
	m, diags := planJSON(v, ruleMetadata, "rule")
	if diags.HasError() {
		return nil, diags
	}
	params, _ := m["parameters"].(string)
	delete(m, "parameters")
	var spec client.RuleSpec
	err := decodeJSONMap(m, &spec)
	if err == nil && len(spec.Params) > 0 {
		err = fmt.Errorf("unknown rule fields %v", sortedKeys(spec.Params))
	}
	if err == nil && params != "" {
		spec.Params, err = jsonObject(params)
	}
	if err != nil {
		diags.AddError("Cannot convert the planned rule", err.Error())
		return nil, diags
	}
	return &spec, diags
}

// setRuleState writes rule into state; its parameter blocks become the
// parameters attribute.
func setRuleState(ctx context.Context, state *tfsdk.State, rule *client.Rule, hint tftypes.Value) diag.Diagnostics {
	if diags := checkManaged(kindRule, rule.Name, rule.Source, rule.Config != nil, rule.Problem); diags.HasError() {
		return diags
	}
	var diags diag.Diagnostics
	m, err := specJSON(rule.Config)
	if err == nil && len(rule.Config.Params) > 0 {
		var b []byte
		b, err = json.Marshal(rule.Config.Params)
		m["parameters"] = string(b)
	}
	if err != nil {
		diags.AddError("Cannot read the rule", err.Error())
		return diags
	}
	for k := range rule.Config.Params {
		delete(m, k)
	}
	usedBy := make([]any, 0, len(rule.UsedBy))
	for _, u := range rule.UsedBy {
		usedBy = append(usedBy, u)
	}
	meta := map[string]any{
		"id": rule.Name, "version": json.Number(fmt.Sprint(rule.Version)), "source": rule.Source, "used_by": usedBy,
		"created_by": rule.CreatedBy, "updated_by": rule.UpdatedBy,
		"created_at": timeString(rule.CreatedAt), "updated_at": timeString(rule.UpdatedAt),
	}
	return writeState(ctx, state, m, meta, hint, "rule")
}

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }
