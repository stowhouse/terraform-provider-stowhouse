package provider

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	dschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	rschema "github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/stowhouse/terraform-provider-stowhouse/internal/client"
)

var (
	_ datasource.DataSourceWithConfigure = (*repositoryDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*repositoriesDataSource)(nil)
)

// NewRepositoryDataSource returns the stowhouse_repository data source.
func NewRepositoryDataSource() datasource.DataSource { return &repositoryDataSource{} }

// NewRepositoriesDataSource returns the stowhouse_repositories data source.
func NewRepositoriesDataSource() datasource.DataSource { return &repositoriesDataSource{} }

// repositoryDataSource reads one repository, from the configuration file
// or a runtime one, with the stowhouse_repository resource's attributes.
type repositoryDataSource struct {
	client *client.Client
}

func (d *repositoryDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_repository"
}

func (d *repositoryDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := computedAttributes(repositorySchema().Attributes)
	attrs["name"] = dschema.StringAttribute{Required: true, Description: "The repository's name.", Validators: []validator.String{nameValidator{}}}
	attrs["problem"] = dschema.StringAttribute{Computed: true, Description: "Why a stored repository is not applied; its specification is then unset."}
	resp.Schema = dschema.Schema{
		Description: "Reads one repository by name: a runtime one or one defined in the server's configuration file, " +
			"with the attributes of the stowhouse_repository resource. Settings that only the configuration file can hold, " +
			"such as an upstream's proxy, keyring files and replication, are not included. A viewer token suffices.",
		Attributes: attrs,
	}
}

func (d *repositoryDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = configuredClient(req.ProviderData, &resp.Diagnostics)
}

func (d *repositoryDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var name types.String
	if resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("name"), &name)...); resp.Diagnostics.HasError() {
		return
	}
	repo, err := d.client.GetRepository(ctx, name.ValueString())
	if err != nil {
		summary, detail := describe(kindRepository, "read", name.ValueString(), err)
		if client.IsNotFound(err) {
			detail = fmt.Sprintf("The server has no repository named %q.\n\n%s", name.ValueString(), err)
		}
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	m := map[string]any{"name": repo.Name}
	if repo.Config != nil {
		if m, err = specJSON(repo.Config); err != nil {
			resp.Diagnostics.AddError("Cannot read the repository", err.Error())
			return
		}
	}
	for k, v := range repositoryMeta(repo) {
		m[k] = v
	}
	m["problem"] = nullIfEmpty(repo.Problem)
	typ := resp.State.Schema.Type().TerraformType(ctx)
	val, err := valueFromJSON(typ, m, tftypes.NewValue(typ, nil))
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the repository", fmt.Sprintf("The server's answer does not fit the schema: %s", err))
		return
	}
	resp.State.Raw = val
}

// nullIfEmpty is s, or nil (null) when it is empty.
func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// computedAttributes turns resource attributes into computed data source
// attributes of the same types and descriptions.
func computedAttributes(in map[string]rschema.Attribute) map[string]dschema.Attribute {
	out := make(map[string]dschema.Attribute, len(in))
	for k, a := range in {
		desc := a.GetDescription()
		switch x := a.(type) {
		case rschema.StringAttribute:
			out[k] = dschema.StringAttribute{Computed: true, Description: desc, CustomType: x.CustomType}
		case rschema.Int64Attribute:
			out[k] = dschema.Int64Attribute{Computed: true, Description: desc}
		case rschema.BoolAttribute:
			out[k] = dschema.BoolAttribute{Computed: true, Description: desc}
		case rschema.ListAttribute:
			out[k] = dschema.ListAttribute{Computed: true, Description: desc, ElementType: x.ElementType}
		case rschema.MapAttribute:
			out[k] = dschema.MapAttribute{Computed: true, Description: desc, ElementType: x.ElementType}
		case rschema.DynamicAttribute:
			out[k] = dschema.DynamicAttribute{Computed: true, Description: desc}
		case rschema.SingleNestedAttribute:
			out[k] = dschema.SingleNestedAttribute{Computed: true, Description: desc, Attributes: computedAttributes(x.Attributes)}
		default:
			panic(fmt.Sprintf("computedAttributes: %s is a %T", k, a))
		}
	}
	return out
}

// repositoriesDataSource lists the repositories, optionally of one format
// or type. The API takes no filter, so the list is filtered here.
type repositoriesDataSource struct {
	client *client.Client
}

func (d *repositoriesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_repositories"
}

func (d *repositoriesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = dschema.Schema{
		Description: "Lists the repositories of the installation, from the configuration file then the runtime ones by name, " +
			"optionally only those of one format or type. A viewer token suffices.",
		Attributes: map[string]dschema.Attribute{
			"format": dschema.StringAttribute{
				Optional: true, Description: "Only repositories of this format: npm, pypi, go, cargo, apt, rpm, maven, generic, oci, helm, nuget, conda, rubygems, terraform, composer, conan or apk.",
				Validators: []validator.String{oneOf(client.Formats)},
			},
			"type": dschema.StringAttribute{
				Optional: true, Description: "Only repositories of this type: proxy, hosted or group.",
				Validators: []validator.String{oneOf(client.Types)},
			},
			"names": dschema.ListAttribute{
				Computed: true, ElementType: types.StringType,
				Description: "The names of the repositories listed, in order.",
			},
			"repositories": dschema.ListNestedAttribute{
				Computed:    true,
				Description: "The repositories listed, in order. Read one with the stowhouse_repository data source for its whole specification.",
				NestedObject: dschema.NestedAttributeObject{Attributes: map[string]dschema.Attribute{
					"name":              dschema.StringAttribute{Computed: true, Description: "The repository's name."},
					"format":            dschema.StringAttribute{Computed: true, Description: "Its format; unset when its specification cannot be read (see problem)."},
					"type":              dschema.StringAttribute{Computed: true, Description: "Its type; unset when its specification cannot be read (see problem)."},
					"source":            dschema.StringAttribute{Computed: true, Description: "file or runtime."},
					"version":           dschema.Int64Attribute{Computed: true, Description: "A runtime repository's version; 0 for one in the configuration file."},
					"effective_dry_run": dschema.BoolAttribute{Computed: true, Description: "The effective policy dry-run mode."},
					"problem":           dschema.StringAttribute{Computed: true, Description: "Why a stored repository is not applied."},
				}},
			},
		},
	}
}

func (d *repositoriesDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = configuredClient(req.ProviderData, &resp.Diagnostics)
}

func (d *repositoriesDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var format, typ types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("format"), &format)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("type"), &typ)...)
	if resp.Diagnostics.HasError() {
		return
	}
	repos, err := d.client.ListRepositories(ctx)
	if err != nil {
		summary, detail := describe(kindRepository, "list", "*", err)
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	names, list := []any{}, []any{}
	for _, r := range repos {
		var f, t any
		if r.Config != nil {
			f, t = r.Config.Format, r.Config.Type
		}
		if (!format.IsNull() && f != format.ValueString()) || (!typ.IsNull() && t != typ.ValueString()) {
			continue
		}
		names = append(names, r.Name)
		list = append(list, map[string]any{
			"name": r.Name, "format": f, "type": t, "source": r.Source,
			"version": json.Number(fmt.Sprint(r.Version)), "effective_dry_run": r.DryRun, "problem": nullIfEmpty(r.Problem),
		})
	}
	m := map[string]any{"names": names, "repositories": list}
	if !format.IsNull() {
		m["format"] = format.ValueString()
	}
	if !typ.IsNull() {
		m["type"] = typ.ValueString()
	}
	tt := resp.State.Schema.Type().TerraformType(ctx)
	val, err := valueFromJSON(tt, m, tftypes.NewValue(tt, nil))
	if err != nil {
		resp.Diagnostics.AddError("Cannot list the repositories", fmt.Sprintf("The server's answer does not fit the schema: %s", err))
		return
	}
	resp.State.Raw = val
}
