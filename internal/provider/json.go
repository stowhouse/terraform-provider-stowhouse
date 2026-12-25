package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/attr/xattr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// JSONType is a string attribute holding a JSON object, for the parts of
// the contract it leaves open (a rule's parameter blocks). Configuration
// writes it with jsonencode; the server answers it with sorted keys and no
// spacing, and leaves out the fields its parameter structs tag omitempty
// when they hold their zero value (stowhouse config.MarshalRuleJSON). Two
// values are equal when they hold the same JSON, numbers compared exactly,
// except that a zero-valued field the server's answer leaves out is taken
// as omitted by it. The configured spelling is kept in state.
type JSONType struct {
	basetypes.StringType
}

var (
	_ basetypes.StringTypable                    = JSONType{}
	_ basetypes.StringValuableWithSemanticEquals = JSONValue{}
	_ xattr.ValidateableAttribute                = JSONValue{}
)

// Equal reports whether o is a JSONType.
func (t JSONType) Equal(o attr.Type) bool {
	_, ok := o.(JSONType)
	return ok
}

func (t JSONType) String() string { return "JSONType" }

// ValueFromString wraps a string value.
func (t JSONType) ValueFromString(_ context.Context, in basetypes.StringValue) (basetypes.StringValuable, diag.Diagnostics) {
	return JSONValue{StringValue: in}, nil
}

// ValueFromTerraform wraps a Terraform string.
func (t JSONType) ValueFromTerraform(ctx context.Context, in tftypes.Value) (attr.Value, error) {
	v, err := t.StringType.ValueFromTerraform(ctx, in)
	if err != nil {
		return nil, err
	}
	s, ok := v.(basetypes.StringValue)
	if !ok {
		return nil, fmt.Errorf("unexpected value type %T", v)
	}
	return JSONValue{StringValue: s}, nil
}

// ValueType returns JSONValue.
func (t JSONType) ValueType(context.Context) attr.Value { return JSONValue{} }

// JSONValue is a value of JSONType.
type JSONValue struct {
	basetypes.StringValue
}

// Type returns JSONType.
func (v JSONValue) Type(context.Context) attr.Type { return JSONType{} }

// Equal compares the spelling; StringSemanticEquals compares the objects.
func (v JSONValue) Equal(o attr.Value) bool {
	ov, ok := o.(JSONValue)
	return ok && v.StringValue.Equal(ov.StringValue)
}

// StringSemanticEquals reports whether v, the server's answer (the
// framework calls it on the new value), holds the same JSON as prior, the
// configured or stored value, once the zero-valued fields of prior that v
// leaves out are dropped. A field v has and prior lacks is a difference:
// the server omits fields, it never adds a zero.
func (v JSONValue) StringSemanticEquals(_ context.Context, prior basetypes.StringValuable) (bool, diag.Diagnostics) {
	p, ok := prior.(JSONValue)
	if !ok {
		return false, nil
	}
	answer, errA := decodeJSON(v.ValueString())
	configured, errB := decodeJSON(p.ValueString())
	return errA == nil && errB == nil && reflect.DeepEqual(dropOmitted(configured, answer), answer), nil
}

// ValidateAttribute refuses a value that is not a JSON object.
func (v JSONValue) ValidateAttribute(_ context.Context, req xattr.ValidateAttributeRequest, resp *xattr.ValidateAttributeResponse) {
	if v.IsNull() || v.IsUnknown() {
		return
	}
	if _, err := jsonObject(v.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid JSON", err.Error()+". Write it with jsonencode({ ... }).")
	}
}

// jsonObject decodes s, which must hold exactly one JSON object.
func jsonObject(s string) (map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader([]byte(s)))
	var m map[string]json.RawMessage
	if err := dec.Decode(&m); err != nil || m == nil {
		return nil, fmt.Errorf("not a JSON object")
	}
	if dec.More() {
		return nil, fmt.Errorf("more than one JSON value")
	}
	return m, nil
}

// decodeJSON decodes one JSON value, numbers as json.Number so that they
// compare exactly.
func decodeJSON(s string) (any, error) {
	dec := json.NewDecoder(bytes.NewReader([]byte(s)))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, fmt.Errorf("more than one JSON value")
	}
	return v, nil
}

// dropOmitted returns v without the object fields that hold a zero value
// (null, false, 0, "", [] or {}) and are absent from other at the same
// place: the fields the server's omitempty encoding left out.
func dropOmitted(v, other any) any {
	switch x := v.(type) {
	case map[string]any:
		om, _ := other.(map[string]any)
		out := make(map[string]any, len(x))
		for k, e := range x {
			oe, present := om[k]
			if !present && isZeroJSON(e) {
				continue
			}
			out[k] = dropOmitted(e, oe)
		}
		return out
	case []any:
		ol, _ := other.([]any)
		out := make([]any, len(x))
		for i, e := range x {
			var oe any
			if i < len(ol) {
				oe = ol[i]
			}
			out[i] = dropOmitted(e, oe)
		}
		return out
	case string:
		// The server answers a duration in Go's form ("7d" as "168h0m0s").
		if o, ok := other.(string); ok && sameDuration(x, o) {
			return o
		}
	}
	return v
}

// sameDuration reports whether answer is the server's spelling of the
// duration configured.
func sameDuration(configured, answer string) bool {
	d, err := parseDuration(configured)
	return err == nil && d.String() == answer
}

// isZeroJSON reports whether v, decoded with UseNumber, is the zero value
// omitempty leaves out.
func isZeroJSON(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case bool:
		return !x
	case json.Number:
		f, err := x.Float64()
		return err == nil && f == 0
	case string:
		// A duration of no length ("0") is left out as well.
		return x == "" || sameDuration(x, "0s")
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}
