package provider

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// driver calls the provider over the plugin protocol in-process, the way
// Terraform core does, and checks what core checks: an applied value must
// match every known planned value, and a plan right after an apply must be
// empty. The resource.UnitTest tests do the same with a real Terraform CLI,
// which needs local sockets some sandboxes refuse; these run anywhere.
type driver struct {
	t        *testing.T
	typeName string
	srv      tfprotov6.ProviderServer
	attrs    []*tfprotov6.SchemaAttribute
	typ      tftypes.Object
	config   tftypes.Value
}

const repoType = "stowhouse_repository"

func newDriver(t *testing.T, f *fakeAPI) *driver {
	t.Helper()
	return newDriverFor(t, f, repoType)
}

// newDriverFor returns a driver of the resource typeName.
func newDriverFor(t *testing.T, f *fakeAPI, typeName string) *driver {
	t.Helper()
	ctx := context.Background()
	srv := providerserver.NewProtocol6(New("test")())()
	s, err := srv.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{})
	if err != nil || len(s.Diagnostics) > 0 {
		t.Fatalf("schema: %v %v", err, s.Diagnostics)
	}
	pt := s.Provider.ValueType()
	pv := tftypes.NewValue(pt, map[string]tftypes.Value{
		"endpoint": tftypes.NewValue(tftypes.String, f.srv.URL),
		"token":    tftypes.NewValue(tftypes.String, "test-token"),
	})
	pdv, err := tfprotov6.NewDynamicValue(pt, pv)
	if err != nil {
		t.Fatal(err)
	}
	c, err := srv.ConfigureProvider(ctx, &tfprotov6.ConfigureProviderRequest{Config: &pdv})
	if err != nil || len(c.Diagnostics) > 0 {
		t.Fatalf("configure: %v %v", err, c.Diagnostics)
	}
	rs := s.ResourceSchemas[typeName]
	typ, ok := rs.ValueType().(tftypes.Object)
	if !ok {
		t.Fatal("resource type is not an object")
	}
	return &driver{t: t, typeName: typeName, srv: srv, attrs: rs.Block.Attributes, typ: typ}
}

func (d *driver) dv(v tftypes.Value) *tfprotov6.DynamicValue {
	d.t.Helper()
	dv, err := tfprotov6.NewDynamicValue(d.typ, v)
	if err != nil {
		d.t.Fatal(err)
	}
	return &dv
}

func (d *driver) val(dv *tfprotov6.DynamicValue) tftypes.Value {
	d.t.Helper()
	v, err := dv.Unmarshal(d.typ)
	if err != nil {
		d.t.Fatal(err)
	}
	return v
}

// setConfig sets the resource configuration from JSON with the attribute
// names; absent attributes are null.
func (d *driver) setConfig(js string) {
	d.t.Helper()
	v, diags := d.validate(js)
	if hasError(diags) {
		d.t.Fatalf("validate: %s", diagText(diags))
	}
	d.config = v
}

// validate validates a configuration given as in setConfig.
func (d *driver) validate(js string) (tftypes.Value, []*tfprotov6.Diagnostic) {
	d.t.Helper()
	m, err := decodeLoose([]byte(js))
	if err != nil {
		d.t.Fatal(err)
	}
	v, err := objectFromJSON(d.typ, m, tftypes.NewValue(d.typ, nil))
	if err != nil {
		d.t.Fatal(err)
	}
	vr, err := d.srv.ValidateResourceConfig(context.Background(), &tfprotov6.ValidateResourceConfigRequest{TypeName: d.typeName, Config: d.dv(v)})
	if err != nil {
		d.t.Fatal(err)
	}
	return v, vr.Diagnostics
}

func hasError(ds []*tfprotov6.Diagnostic) bool {
	for _, x := range ds {
		if x.Severity == tfprotov6.DiagnosticSeverityError {
			return true
		}
	}
	return false
}

func diagText(ds []*tfprotov6.Diagnostic) string {
	var b strings.Builder
	for _, x := range ds {
		b.WriteString(x.Summary + ": " + x.Detail + "\n")
	}
	return b.String()
}

// proposedNew is core's proposed new state: the configuration, with prior
// values for computed attributes the configuration leaves null.
func proposedNew(attrs []*tfprotov6.SchemaAttribute, prior, config tftypes.Value) tftypes.Value {
	var p, c map[string]tftypes.Value
	_ = config.As(&c)
	if !prior.IsNull() {
		_ = prior.As(&p)
	}
	out := map[string]tftypes.Value{}
	for _, a := range attrs {
		cv := c[a.Name]
		pv, ok := p[a.Name]
		if !ok {
			pv = tftypes.NewValue(cv.Type(), nil)
		}
		switch {
		case a.Computed && cv.IsNull():
			out[a.Name] = pv
		case a.NestedType != nil && !cv.IsNull():
			out[a.Name] = proposedNew(a.NestedType.Attributes, pv, cv)
		default:
			out[a.Name] = cv
		}
	}
	return tftypes.NewValue(config.Type(), out)
}

// compatible reports the first path where applied differs from a known
// planned value.
func compatible(planned, applied tftypes.Value, at string) string {
	if !planned.IsKnown() {
		return ""
	}
	if _, ok := planned.Type().(tftypes.Object); ok && !planned.IsNull() && !applied.IsNull() {
		var pm, am map[string]tftypes.Value
		_ = planned.As(&pm)
		_ = applied.As(&am)
		for k, pv := range pm {
			if bad := compatible(pv, am[k], at+"."+k); bad != "" {
				return bad
			}
		}
		return ""
	}
	if !planned.Equal(applied) {
		return at + ": planned " + planned.String() + ", applied " + applied.String()
	}
	return ""
}

// plan returns the planned state from prior for the current configuration.
func (d *driver) plan(prior tftypes.Value) (tftypes.Value, []*tfprotov6.Diagnostic) {
	d.t.Helper()
	planned, _, diags := d.planReplace(prior)
	return planned, diags
}

// planReplace is plan, also returning the attributes whose change
// replaces the resource.
func (d *driver) planReplace(prior tftypes.Value) (tftypes.Value, []string, []*tfprotov6.Diagnostic) {
	d.t.Helper()
	proposed := proposedNew(d.attrs, prior, d.config)
	resp, err := d.srv.PlanResourceChange(context.Background(), &tfprotov6.PlanResourceChangeRequest{
		TypeName: d.typeName, PriorState: d.dv(prior), ProposedNewState: d.dv(proposed), Config: d.dv(d.config),
	})
	if err != nil {
		d.t.Fatal(err)
	}
	if hasError(resp.Diagnostics) {
		return tftypes.Value{}, nil, resp.Diagnostics
	}
	var replace []string
	for _, p := range resp.RequiresReplace {
		replace = append(replace, p.String())
	}
	return d.val(resp.PlannedState), replace, nil
}

// apply plans and applies the configuration over prior; it fails the test
// when the result does not match the plan or a second plan is not empty.
func (d *driver) apply(prior tftypes.Value) (tftypes.Value, []*tfprotov6.Diagnostic) {
	d.t.Helper()
	planned, diags := d.plan(prior)
	if diags != nil {
		return tftypes.Value{}, diags
	}
	resp, err := d.srv.ApplyResourceChange(context.Background(), &tfprotov6.ApplyResourceChangeRequest{
		TypeName: d.typeName, PriorState: d.dv(prior), PlannedState: d.dv(planned), Config: d.dv(d.config),
	})
	if err != nil {
		d.t.Fatal(err)
	}
	if hasError(resp.Diagnostics) {
		return tftypes.Value{}, resp.Diagnostics
	}
	applied := d.val(resp.NewState)
	if bad := compatible(planned, applied, "resource"); bad != "" {
		d.t.Fatalf("provider produced inconsistent result after apply: %s", bad)
	}
	d.expectNoChanges(d.read(applied))
	return applied, nil
}

func (d *driver) expectNoChanges(state tftypes.Value) {
	d.t.Helper()
	again, diags := d.plan(state)
	if diags != nil {
		d.t.Fatalf("plan: %s", diagText(diags))
	}
	if !again.Equal(state) {
		d.t.Fatalf("plan after apply is not empty:\n state %s\n  plan %s", state, again)
	}
}

func (d *driver) read(state tftypes.Value) tftypes.Value {
	d.t.Helper()
	resp, err := d.srv.ReadResource(context.Background(), &tfprotov6.ReadResourceRequest{TypeName: d.typeName, CurrentState: d.dv(state)})
	if err != nil || hasError(resp.Diagnostics) {
		d.t.Fatalf("read: %v %s", err, diagText(resp.Diagnostics))
	}
	return d.val(resp.NewState)
}

func (d *driver) importState(id string) (tftypes.Value, []*tfprotov6.Diagnostic) {
	d.t.Helper()
	resp, err := d.srv.ImportResourceState(context.Background(), &tfprotov6.ImportResourceStateRequest{TypeName: d.typeName, ID: id})
	if err != nil {
		d.t.Fatal(err)
	}
	if hasError(resp.Diagnostics) {
		return tftypes.Value{}, resp.Diagnostics
	}
	r, err := d.srv.ReadResource(context.Background(), &tfprotov6.ReadResourceRequest{TypeName: d.typeName, CurrentState: resp.ImportedResources[0].State})
	if err != nil {
		d.t.Fatal(err)
	}
	if hasError(r.Diagnostics) {
		return tftypes.Value{}, r.Diagnostics
	}
	return d.val(r.NewState), nil
}

func (d *driver) destroy(prior tftypes.Value) []*tfprotov6.Diagnostic {
	d.t.Helper()
	null := tftypes.NewValue(d.typ, nil)
	resp, err := d.srv.ApplyResourceChange(context.Background(), &tfprotov6.ApplyResourceChangeRequest{
		TypeName: d.typeName, PriorState: d.dv(prior), PlannedState: d.dv(null), Config: d.dv(null),
	})
	if err != nil {
		d.t.Fatal(err)
	}
	return resp.Diagnostics
}

// readData reads the data source typeName with a configuration given as
// in setConfig.
func readData(t *testing.T, f *fakeAPI, typeName, js string) (tftypes.Value, []*tfprotov6.Diagnostic) {
	t.Helper()
	d := newDriver(t, f)
	ctx := context.Background()
	s, err := d.srv.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	typ, ok := s.DataSourceSchemas[typeName].ValueType().(tftypes.Object)
	if !ok {
		t.Fatalf("no data source %s", typeName)
	}
	m, err := decodeLoose([]byte(js))
	if err != nil {
		t.Fatal(err)
	}
	v, err := objectFromJSON(typ, m, tftypes.NewValue(typ, nil))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := tfprotov6.NewDynamicValue(typ, v)
	if err != nil {
		t.Fatal(err)
	}
	vr, err := d.srv.ValidateDataResourceConfig(ctx, &tfprotov6.ValidateDataResourceConfigRequest{TypeName: typeName, Config: &cfg})
	if err != nil {
		t.Fatal(err)
	}
	if hasError(vr.Diagnostics) {
		return tftypes.Value{}, vr.Diagnostics
	}
	resp, err := d.srv.ReadDataSource(ctx, &tfprotov6.ReadDataSourceRequest{TypeName: typeName, Config: &cfg})
	if err != nil {
		t.Fatal(err)
	}
	if hasError(resp.Diagnostics) {
		return tftypes.Value{}, resp.Diagnostics
	}
	out, err := resp.State.Unmarshal(typ)
	if err != nil {
		t.Fatal(err)
	}
	return out, nil
}

// attr returns the value at a dotted path of state, as a string.
func attrAt(v tftypes.Value, p string) string {
	for _, k := range strings.Split(p, ".") {
		var m map[string]tftypes.Value
		if v.IsNull() || v.As(&m) != nil {
			return "<null>"
		}
		v = m[k]
	}
	if v.IsNull() {
		return "<null>"
	}
	if !v.IsKnown() {
		return "<unknown>"
	}
	j, err := toJSON(v)
	if err != nil {
		return err.Error()
	}
	return fmt.Sprint(j)
}
