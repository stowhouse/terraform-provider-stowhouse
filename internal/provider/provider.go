// Package provider implements the stowhouse Terraform provider on
// terraform-plugin-framework.
package provider

import (
	"context"
	"net/url"
	"os"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/stowhouse/terraform-provider-stowhouse/internal/client"
)

// Environment variables the provider falls back to.
const (
	EnvEndpoint = "STOWHOUSE_ENDPOINT"
	EnvToken    = "STOWHOUSE_TOKEN"
)

var _ provider.Provider = (*stowhouseProvider)(nil)

type stowhouseProvider struct {
	version string
}

type providerModel struct {
	Endpoint types.String `tfsdk:"endpoint"`
	Token    types.String `tfsdk:"token"`
}

// New returns a constructor of the provider at version.
func New(version string) func() provider.Provider {
	return func() provider.Provider { return &stowhouseProvider{version: version} }
}

func (p *stowhouseProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "stowhouse"
	resp.Version = p.version
}

func (p *stowhouseProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a stowhouse installation through its admin API (/api/v1).",
		Attributes: map[string]schema.Attribute{
			"endpoint": schema.StringAttribute{
				Optional:    true,
				Description: "The installation's base URL, such as https://stowhouse.example.com. Defaults to " + EnvEndpoint + ".",
			},
			"token": schema.StringAttribute{
				Optional:    true,
				Sensitive:   true,
				Description: "A bearer token with the admin scope (or the viewer scope, for plans only). Defaults to " + EnvToken + ".",
			},
		},
	}
}

func (p *stowhouseProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var cfg providerModel
	if resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...); resp.Diagnostics.HasError() {
		return
	}
	if cfg.Endpoint.IsUnknown() {
		resp.Diagnostics.AddAttributeError(path.Root("endpoint"), "Unknown endpoint",
			"The endpoint must be known when the provider is configured; it cannot come from a resource not yet created.")
	}
	if cfg.Token.IsUnknown() {
		resp.Diagnostics.AddAttributeError(path.Root("token"), "Unknown token",
			"The token must be known when the provider is configured; it cannot come from a resource not yet created.")
	}
	if resp.Diagnostics.HasError() {
		return
	}
	endpoint := valueOrEnv(cfg.Endpoint, EnvEndpoint)
	token := valueOrEnv(cfg.Token, EnvToken)
	if endpoint == "" {
		resp.Diagnostics.AddAttributeError(path.Root("endpoint"), "Missing endpoint",
			"Set the provider's endpoint or "+EnvEndpoint+" to the stowhouse installation's base URL.")
	}
	if token == "" {
		resp.Diagnostics.AddAttributeError(path.Root("token"), "Missing token",
			"Set the provider's token or "+EnvToken+" to an admin API token.")
	}
	if resp.Diagnostics.HasError() {
		return
	}
	c, err := client.New(endpoint, token, "terraform-provider-stowhouse/"+p.version, client.DefaultTimeout)
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("endpoint"), "Invalid endpoint", err.Error())
		return
	}
	if u, err := url.Parse(endpoint); err == nil && u.Scheme == "http" && !isLoopback(u.Hostname()) {
		resp.Diagnostics.AddAttributeWarning(path.Root("endpoint"), "Token sent without encryption",
			"The endpoint is a plain http URL, so the API token can be read by anyone on the network path to it. Use https.")
	}
	resp.ResourceData = c
	resp.DataSourceData = c
}

func valueOrEnv(v types.String, env string) string {
	if !v.IsNull() && v.ValueString() != "" {
		return v.ValueString()
	}
	return os.Getenv(env)
}

func (p *stowhouseProvider) Resources(context.Context) []func() resource.Resource {
	return []func() resource.Resource{NewRepositoryResource, NewRuleResource, NewFederationRuleResource, NewTokenResource}
}

func (p *stowhouseProvider) DataSources(context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{NewRepositoryDataSource, NewRepositoriesDataSource}
}
