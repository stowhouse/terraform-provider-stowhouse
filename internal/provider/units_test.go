package provider

import (
	"context"
	"errors"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr/xattr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/stowhouse/terraform-provider-stowhouse/internal/client"
)

// EnvRequireTerraform makes the resource.UnitTest tests fail, rather than
// skip, when they cannot run Terraform (CI sets it).
const EnvRequireTerraform = "STOWHOUSE_REQUIRE_TERRAFORM"

// requireTerraform skips a test that drives the Terraform CLI where the
// provider cannot listen on the local socket the CLI reaches it through
// (some sandboxes refuse them), unless EnvRequireTerraform is set.
func requireTerraform(t *testing.T) {
	t.Helper()
	if os.Getenv(EnvRequireTerraform) != "" {
		return
	}
	dir, err := os.MkdirTemp("", "sock")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	l, err := (&net.ListenConfig{}).Listen(context.Background(), "unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Skipf("cannot listen on a unix socket (%v); the in-process driver tests cover this path. Set %s=1 to require it.", err, EnvRequireTerraform)
	}
	_ = l.Close()
}

func TestParseDuration(t *testing.T) {
	good := map[string]time.Duration{
		"0": 0, "90s": 90 * time.Second, "7d": 168 * time.Hour, "1d12h": 36 * time.Hour, "168h0m0s": 168 * time.Hour,
	}
	for s, want := range good {
		if got, err := parseDuration(s); err != nil || got != want {
			t.Errorf("%s: %v %v", s, got, err)
		}
	}
	for _, s := range []string{"", "soon", "xd", "1d-1h", "1dfoo", "999999999999d", "106751d23h47m17s"} {
		if _, err := parseDuration(s); err == nil {
			t.Errorf("%s: want an error", s)
		}
	}
}

func TestDurationValue(t *testing.T) {
	ctx := context.Background()
	a := DurationValue{types.StringValue("7d")}
	b := DurationValue{types.StringValue("168h0m0s")}
	if eq, _ := a.StringSemanticEquals(ctx, b); !eq {
		t.Error("7d and 168h0m0s should be equal")
	}
	if eq, _ := a.StringSemanticEquals(ctx, DurationValue{types.StringValue("1h")}); eq {
		t.Error("7d and 1h are not equal")
	}
	if eq, _ := a.StringSemanticEquals(ctx, types.StringValue("7d")); eq {
		t.Error("a plain string is not a duration")
	}
	if a.Equal(b) || !a.Equal(DurationValue{types.StringValue("7d")}) || a.Equal(types.StringValue("7d")) {
		t.Error("Equal compares spelling and type")
	}
	var resp xattr.ValidateAttributeResponse
	DurationValue{types.StringValue("later")}.ValidateAttribute(ctx, xattr.ValidateAttributeRequest{Path: path.Root("x")}, &resp)
	if !resp.Diagnostics.HasError() {
		t.Error("invalid duration accepted")
	}
	typ := DurationType{}
	if !typ.Equal(DurationType{}) || typ.Equal(types.StringType) || typ.String() != "DurationType" {
		t.Error("DurationType equality")
	}
	if _, ok := typ.ValueType(ctx).(DurationValue); !ok {
		t.Error("ValueType")
	}
	v, err := typ.ValueFromTerraform(ctx, tftypes.NewValue(tftypes.String, "5m"))
	if err != nil || v.(DurationValue).ValueString() != "5m" {
		t.Errorf("ValueFromTerraform: %v %v", v, err)
	}
	if _, err := typ.ValueFromTerraform(ctx, tftypes.NewValue(tftypes.Number, big.NewFloat(1))); err == nil {
		t.Error("ValueFromTerraform of a number")
	}
}

func TestDescribe(t *testing.T) {
	for code, want := range map[string]string{
		client.CodeStale:           "changed outside Terraform",
		client.CodeExists:          "terraform import",
		client.CodeReadOnly:        "configuration file",
		client.CodeInUse:           "remove it there first",
		client.CodeDisabled:        "turned off",
		client.CodeNoSuchEndpoint:  "does not serve",
		client.CodeUnauthenticated: "did not accept the token",
		client.CodeForbidden:       "admin scope",
		client.CodeInternal:        "500",
	} {
		s, d := describe(kindRepository, "update", "r", &client.Error{Method: "PUT", Path: "/p", Status: 500, Code: code})
		if !strings.Contains(s+" "+d, want) {
			t.Errorf("%s: %q %q", code, s, d)
		}
	}
	if s, d := describe(kindRepository, "read", "r", errors.New("dial: refused")); !strings.Contains(s, `"r"`) || d != "dial: refused" {
		t.Errorf("plain error: %q %q", s, d)
	}
}

func TestConvertEdges(t *testing.T) {
	if _, err := toJSON(tftypes.NewValue(tftypes.Number, big.NewFloat(1.5))); err == nil {
		t.Error("fraction accepted")
	}
	list := tftypes.List{ElementType: tftypes.String}
	if _, err := toJSON(tftypes.NewValue(list, []tftypes.Value{tftypes.NewValue(tftypes.String, nil)})); err == nil {
		t.Error("null element accepted")
	}
	strMap := tftypes.Map{ElementType: tftypes.String}
	if _, err := toJSON(tftypes.NewValue(strMap, map[string]tftypes.Value{"a": tftypes.NewValue(tftypes.String, nil)})); err == nil {
		t.Error("null map element accepted")
	}
	if _, err := toJSON(tftypes.NewValue(strMap, map[string]tftypes.Value{"a": tftypes.NewValue(tftypes.String, "x")})); err != nil {
		t.Errorf("map: %v", err)
	}
	if _, err := toJSON(tftypes.NewValue(tftypes.Set{ElementType: tftypes.Map{ElementType: tftypes.Bool}},
		[]tftypes.Value{tftypes.NewValue(tftypes.Map{ElementType: tftypes.Bool}, map[string]tftypes.Value{"a": tftypes.NewValue(tftypes.Bool, true)})})); err != nil {
		t.Errorf("set of maps: %v", err)
	}
	null := func(typ tftypes.Type) tftypes.Value { return tftypes.NewValue(typ, nil) }
	for _, c := range []struct {
		typ tftypes.Type
		j   any
	}{
		{tftypes.String, 1.0}, {tftypes.Bool, "x"}, {tftypes.Number, "x"}, {list, "x"}, {list, []any{1.0}},
		{tftypes.Object{AttributeTypes: map[string]tftypes.Type{"a": tftypes.String}}, "x"},
		{tftypes.Object{AttributeTypes: map[string]tftypes.Type{"a": tftypes.String}}, map[string]any{"a": 1.0}},
		{tftypes.DynamicPseudoType, 1.0}, {tftypes.DynamicPseudoType, []any{1.0}},
		{strMap, "x"}, {strMap, map[string]any{"a": 1.0}},
		{tftypes.Set{ElementType: tftypes.String}, []any{"a"}},
	} {
		if _, err := fromJSON(c.typ, c.j, true, null(c.typ)); err == nil {
			t.Errorf("%s from %v accepted", c.typ, c.j)
		}
	}
	// A configured list for dist_tags stays a list.
	hint := tftypes.NewValue(list, []tftypes.Value{})
	v, err := fromJSON(tftypes.DynamicPseudoType, []any{"a"}, true, hint)
	if err != nil || !v.Type().Is(tftypes.List{}) {
		t.Errorf("dist_tags list: %v %v", v, err)
	}
	// Absent with a non-zero hint is null; with a zero hint it is kept.
	one := tftypes.NewValue(tftypes.Number, big.NewFloat(1))
	if v, _ := fromJSON(tftypes.Number, nil, false, one); !v.IsNull() {
		t.Error("non-zero hint kept")
	}
	for _, z := range []tftypes.Value{
		tftypes.NewValue(tftypes.String, ""), tftypes.NewValue(tftypes.Number, big.NewFloat(0)), hint,
	} {
		if v, _ := fromJSON(z.Type(), nil, false, z); !v.Equal(z) {
			t.Errorf("zero hint %s dropped", z)
		}
	}
}

func TestValidators(t *testing.T) {
	ctx := context.Background()
	if oneOf([]string{"a"}).MarkdownDescription(ctx) != "must be one of: a" {
		t.Error("oneOf description")
	}
	if (nameValidator{}).MarkdownDescription(ctx) == "" || (distTagsValidator{}).MarkdownDescription(ctx) == "" {
		t.Error("descriptions")
	}
	for _, n := range []string{"a", "npm-internal", "a.b_c", strings.Repeat("a", 64)} {
		if !repositoryName.MatchString(n) {
			t.Errorf("%q refused", n)
		}
	}
	for _, n := range []string{"", "-a", "A", "a b", strings.Repeat("a", 65)} {
		if repositoryName.MatchString(n) {
			t.Errorf("%q accepted", n)
		}
	}
}

func TestJSONValue(t *testing.T) {
	ctx := context.Background()
	j := func(s string) JSONValue { return JSONValue{types.StringValue(s)} }
	// answer (the server's) against configured.
	for answer, configured := range map[string]string{
		`{"licence":{"deny":["MIT"]}}`:          `{"licence": {"allow": [], "deny": ["MIT"]}}`,
		`{"a":{},"b":{"k":1}}`:                  `{"b":{"k":1},"a":{"x":false,"y":0,"z":"","n":null,"o":{}}}`,
		`{"a":[{"p":["x"]}]}`:                   `{"a":[{"p":["x"],"r":""}]}`,
		`{"s":{"index_covers_children":false}}`: `{"s":{"index_covers_children":false}}`,
		`{"n":9007199254740993}`:                `{"n": 9007199254740993}`,
	} {
		if eq, _ := j(answer).StringSemanticEquals(ctx, j(configured)); !eq {
			t.Errorf("answer %s and configured %s should be equal", answer, configured)
		}
	}
	for answer, configured := range map[string]string{
		// Unset, then an explicit false the server keeps: a change.
		`{"s":{"index_covers_children":false}}`: `{"s":{}}`,
		`{"a":{"x":true}}`:                      `{"a":{}}`,
		`{"a":{}}`:                              `{"a":{"x":true}}`,
		`{"a":1}`:                               `{"a":2}`,
		`{"a":[1,2]}`:                           `{"a":[2,1]}`,
		`{"n":9007199254740993}`:                `{"n":9007199254740992}`,
		`{"a":1.0}`:                             `{"a":1}`,
		`not json`:                              `not json`,
		`{}`:                                    `{} {}`,
	} {
		if eq, _ := j(answer).StringSemanticEquals(ctx, j(configured)); eq {
			t.Errorf("answer %s and configured %s should differ", answer, configured)
		}
	}
	if eq, _ := j(`{}`).StringSemanticEquals(ctx, types.StringValue(`{}`)); eq {
		t.Error("a plain string is not JSON")
	}
	if j(`{}`).Equal(j(`{ }`)) || !j(`{}`).Equal(j(`{}`)) || j(`{}`).Equal(types.StringValue(`{}`)) {
		t.Error("Equal compares spelling and type")
	}
	for _, bad := range []string{`[]`, `null`, `{} {}`, `{`} {
		var resp xattr.ValidateAttributeResponse
		j(bad).ValidateAttribute(ctx, xattr.ValidateAttributeRequest{Path: path.Root("x")}, &resp)
		if !resp.Diagnostics.HasError() {
			t.Errorf("%s accepted", bad)
		}
	}
	typ := JSONType{}
	if !typ.Equal(JSONType{}) || typ.Equal(types.StringType) || typ.String() != "JSONType" {
		t.Error("JSONType equality")
	}
	if _, ok := typ.ValueType(ctx).(JSONValue); !ok {
		t.Error("ValueType")
	}
	if v, diags := typ.ValueFromString(ctx, types.StringValue("{}")); diags.HasError() || v.(JSONValue).ValueString() != "{}" {
		t.Error("ValueFromString")
	}
	v, err := typ.ValueFromTerraform(ctx, tftypes.NewValue(tftypes.String, "{}"))
	if err != nil || v.(JSONValue).ValueString() != "{}" {
		t.Errorf("ValueFromTerraform: %v %v", v, err)
	}
	if _, err := typ.ValueFromTerraform(ctx, tftypes.NewValue(tftypes.Number, big.NewFloat(1))); err == nil {
		t.Error("ValueFromTerraform of a number")
	}
}

func TestURLValidator(t *testing.T) {
	ctx := context.Background()
	for s, ok := range map[string]bool{
		"https://idp.example": true, "http://localhost:8080": true, "http://127.0.0.2": true, "http://[::1]:1": true,
		"http://idp.example": false, "https://u@idp": false, "https://idp/?q": false, "https://idp/#f": false, "idp": false, "mailto:x@y": false,
	} {
		var resp validator.StringResponse
		urlValidator{}.ValidateString(ctx, validator.StringRequest{Path: path.Root("x"), ConfigValue: types.StringValue(s)}, &resp)
		if resp.Diagnostics.HasError() == ok {
			t.Errorf("%s: accepted %v, want %v", s, !resp.Diagnostics.HasError(), ok)
		}
	}
	if (urlValidator{}).MarkdownDescription(ctx) == "" || (rfc3339Validator{}).MarkdownDescription(ctx) == "" {
		t.Error("descriptions")
	}
}

func TestCheckPathPattern(t *testing.T) {
	for _, p := range []string{"@acme/*", "acme-*", "releases/**", "**", "a/[bc]?/d", "caf�"} {
		if msg := checkPathPattern(p); msg != "" {
			t.Errorf("%q refused: %s", p, msg)
		}
	}
	for p, want := range map[string]string{
		"":                        "non-empty",
		"a b":                     "whitespace",
		"a\x01":                   "control",
		"bad\xff":                 "control",
		"/a":                      "empty segment",
		"a//b":                    "empty segment",
		"a/":                      "empty segment",
		"a**":                     "whole segment",
		"a/[":                     "not a valid pattern",
		strings.Repeat("a", 1025): "longer than 1024",
	} {
		if msg := checkPathPattern(p); !strings.Contains(msg, want) {
			t.Errorf("%q: %q, want %q", p, msg, want)
		}
	}
}

func TestZeroDurationsKeepTheirSpelling(t *testing.T) {
	for s, want := range map[string]bool{"": true, "0": true, "0s": true, "0d": true, "1s": false, "npm": false} {
		if got := isZero(tftypes.NewValue(tftypes.String, s)); got != want {
			t.Errorf("isZero(%q) = %v, want %v", s, got, want)
		}
	}
}
