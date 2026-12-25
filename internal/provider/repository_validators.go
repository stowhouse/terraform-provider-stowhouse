package provider

import (
	"context"
	"fmt"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// The server reads some zeros as "not set" and answers something else than
// was sent, which Terraform would report as an error in the provider after
// the write. These validators refuse such a zero at plan time.

// positiveDuration refuses a zero or negative duration.
type positiveDuration struct{}

func (positiveDuration) Description(context.Context) string { return "must be positive" }

func (v positiveDuration) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v positiveDuration) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	// A value that does not parse is DurationValue's to report.
	if d, err := parseDuration(req.ConfigValue.ValueString()); err == nil && d <= 0 {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid duration",
			fmt.Sprintf("%q %s; leave the attribute out for the default.", req.ConfigValue.ValueString(), v.Description(ctx)))
	}
}

// artifactLimitFormats are the formats whose upstream.max_artifact_bytes
// the server replaces with the format's default when it is 0.
var artifactLimitFormats = []string{"cargo", "composer", "conan", "generic", "maven"}

// artifactLimit refuses upstream.max_artifact_bytes = 0 for those formats.
type artifactLimit struct{}

func (artifactLimit) Description(context.Context) string {
	return "must be positive for the formats that have a default limit"
}

func (v artifactLimit) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (artifactLimit) ValidateInt64(ctx context.Context, req validator.Int64Request, resp *validator.Int64Response) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() || req.ConfigValue.ValueInt64() != 0 {
		return
	}
	var format types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("format"), &format)...)
	if slices.Contains(artifactLimitFormats, format.ValueString()) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid limit",
			fmt.Sprintf("A %s repository always has a limit: 0 means its default. Leave the attribute out for the default, or set a positive number of bytes.", format.ValueString()))
	}
}
