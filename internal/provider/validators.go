package provider

import (
	"context"
	"fmt"
	pathpkg "path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/stowhouse/terraform-provider-stowhouse/internal/client"
)

// oneOf accepts a string from a fixed set.
type oneOf []string

func (v oneOf) Description(context.Context) string {
	return "must be one of: " + strings.Join(v, ", ")
}

func (v oneOf) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v oneOf) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if !slices.Contains(v, req.ConfigValue.ValueString()) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid value",
			fmt.Sprintf("%q %s.", req.ConfigValue.ValueString(), v.Description(ctx)))
	}
}

// notEmpty refuses an empty list where the server does: leaving the
// attribute out is how to ask for everything.
type notEmpty struct{}

func (notEmpty) Description(context.Context) string { return "must not be empty; omit it instead" }

func (v notEmpty) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v notEmpty) ValidateList(ctx context.Context, req validator.ListRequest, resp *validator.ListResponse) {
	if !req.ConfigValue.IsNull() && !req.ConfigValue.IsUnknown() && len(req.ConfigValue.Elements()) == 0 {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid value", "The list "+v.Description(ctx)+".")
	}
}

// repositoryName is the contract's name rule: 1 to 64 of a-z 0-9 . _ -,
// starting with a letter or digit.
var repositoryName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

type nameValidator struct{}

func (nameValidator) Description(context.Context) string {
	return "1 to 64 of a-z 0-9 . _ - starting with a letter or digit"
}

func (v nameValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v nameValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if !repositoryName.MatchString(req.ConfigValue.ValueString()) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid repository name",
			fmt.Sprintf("%q: a name is %s.", req.ConfigValue.ValueString(), v.Description(ctx)))
	}
}

// distTagsValidator accepts protect.dist_tags as the contract has it: the
// string "all", or a list of strings.
type distTagsValidator struct{}

func (distTagsValidator) Description(context.Context) string {
	return `"all", or a list of npm dist-tags`
}

func (v distTagsValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v distTagsValidator) ValidateDynamic(ctx context.Context, req validator.DynamicRequest, resp *validator.DynamicResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() || req.ConfigValue.IsUnderlyingValueUnknown() {
		return
	}
	bad := func() {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid dist_tags", "dist_tags must be "+v.Description(ctx)+".")
	}
	var elems []any
	switch u := req.ConfigValue.UnderlyingValue().(type) {
	case types.String:
		if u.ValueString() != "all" {
			bad()
		}
		return
	case basetypes.TupleValue:
		for _, e := range u.Elements() {
			elems = append(elems, e)
		}
	case basetypes.ListValue:
		for _, e := range u.Elements() {
			elems = append(elems, e)
		}
	default:
		bad()
		return
	}
	for _, e := range elems {
		if _, ok := e.(types.String); !ok {
			bad()
			return
		}
	}
}

// knownStrings returns the elements of a list of strings; known is false
// when the list or an element is unknown. A null list is known and empty.
func knownStrings(l types.List) (vals []string, known bool) {
	if l.IsUnknown() {
		return nil, false
	}
	if l.IsNull() {
		return nil, true
	}
	for _, e := range l.Elements() {
		s, ok := e.(types.String)
		if !ok || s.IsUnknown() {
			return nil, false
		}
		vals = append(vals, s.ValueString())
	}
	return vals, true
}

// grantsConfig are the repositories, scopes and paths of a robot token or
// a federation rule as configured.
type grantsConfig struct {
	repositories, scopes, paths types.List
}

// validateGrants is the server's validation of a token's grants (stowhouse
// config.grants, ADR 0020 and ADR 0046 section 8), run at plan time so a
// plan fails with the server's own rules before anything is created.
func validateGrants(ctx context.Context, g grantsConfig, diags *diag.Diagnostics) {
	repos, reposKnown := knownStrings(g.repositories)
	scopes, scopesKnown := knownStrings(g.scopes)
	paths, pathsKnown := knownStrings(g.paths)
	all := reposKnown && len(repos) == 1 && repos[0] == client.AllRepositories
	if reposKnown && !g.repositories.IsNull() {
		switch {
		case len(repos) == 0:
			diags.AddAttributeError(path.Root("repositories"), "Invalid repositories", `Required: repository names, or ["*"] for all.`)
		case slices.Contains(repos, client.AllRepositories) && len(repos) > 1:
			diags.AddAttributeError(path.Root("repositories"), "Invalid repositories", `"*" grants every repository and must be the only entry.`)
		}
		for i, r := range repos {
			switch {
			case r == client.AllRepositories:
			case !repositoryName.MatchString(r):
				diags.AddAttributeError(path.Root("repositories").AtListIndex(i), "Invalid repository name",
					fmt.Sprintf("%q: a name is %s.", r, nameValidator{}.Description(ctx)))
			case slices.Index(repos, r) < i:
				diags.AddAttributeError(path.Root("repositories").AtListIndex(i), "Invalid repositories", fmt.Sprintf("%q is listed twice.", r))
			}
		}
	}
	if !scopesKnown {
		return
	}
	if g.scopes.IsNull() {
		scopes = []string{client.ScopeRead}
	} else if len(scopes) == 0 {
		diags.AddAttributeError(path.Root("scopes"), "Invalid scopes", "Must not be empty; omit it for the default [read].")
	}
	for i, s := range scopes {
		at := path.Root("scopes").AtListIndex(i)
		switch {
		case !slices.Contains(client.Scopes, s):
			diags.AddAttributeError(at, "Invalid scope", fmt.Sprintf("%q %s.", s, oneOf(client.Scopes).Description(ctx)))
		case slices.Index(scopes, s) < i:
			diags.AddAttributeError(at, "Invalid scopes", fmt.Sprintf("%q is listed twice.", s))
		case (s == client.ScopeAdmin || s == client.ScopeViewer) && reposKnown && !all:
			diags.AddAttributeError(at, "Invalid scope",
				fmt.Sprintf(`%q reaches every repository through the admin API, so repositories must be ["*"].`, s))
		case s == client.ScopeReplicate && pathsKnown && len(paths) > 0:
			diags.AddAttributeError(at, "Invalid scope", fmt.Sprintf("%q copies whole repositories, so there may be no paths.", s))
		}
	}
	if pathsKnown && len(paths) > 0 && (slices.Contains(scopes, client.ScopeAdmin) || slices.Contains(scopes, client.ScopeViewer)) {
		diags.AddAttributeError(path.Root("paths"), "Invalid paths",
			"Must be empty with the admin or viewer scope: the admin API reads and manages every path, so patterns would limit nothing.")
	}
	for i, p := range paths {
		at := path.Root("paths").AtListIndex(i)
		if msg := checkPathPattern(p); msg != "" {
			diags.AddAttributeError(at, "Invalid path pattern", msg+".")
		} else if slices.Index(paths, p) < i {
			diags.AddAttributeError(at, "Invalid paths", fmt.Sprintf("%q is listed twice.", p))
		}
	}
}

// maxPathPatternLen bounds one path pattern (stowhouse
// config.MaxPathPatternLen).
const maxPathPatternLen = 1024

// checkPathPattern is stowhouse's config.checkPathPattern: "" for a valid
// token path pattern, else what is wrong. A pattern is 1 to
// maxPathPatternLen bytes with no whitespace or control characters, of
// '/'-separated non-empty segments, each "**" or a path.Match pattern not
// otherwise containing "**".
func checkPathPattern(p string) string {
	switch {
	case len(p) > maxPathPatternLen:
		return fmt.Sprintf("pattern is longer than %d bytes", maxPathPatternLen)
	case !isToken(p):
		return fmt.Sprintf("%q must be non-empty with no whitespace or control characters", p)
	}
	for seg := range strings.SplitSeq(p, "/") {
		switch {
		case seg == "":
			return fmt.Sprintf("%q has an empty segment: no leading, trailing or doubled '/'", p)
		case seg == "**":
		case strings.Contains(seg, "**"):
			return fmt.Sprintf("%q: \"**\" must be a whole segment, as in \"@acme/**\"", p)
		default:
			if _, err := pathpkg.Match(seg, ""); err != nil {
				return fmt.Sprintf("%q is not a valid pattern: %v", p, err)
			}
		}
	}
	return ""
}

// isToken is stowhouse's config.isToken: non-empty, valid UTF-8 (a
// literal U+FFFD aside), with no whitespace or control characters.
func isToken(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if r == unicode.ReplacementChar && !strings.HasPrefix(s[i:], "\uFFFD") {
			return false
		}
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return true
}
