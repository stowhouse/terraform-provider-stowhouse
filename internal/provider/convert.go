package provider

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"

	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// The repository resource's attributes have the contract's field names, so
// the specification is converted between Terraform values and JSON by walking
// the value against its type rather than field by field: a field added to
// the schema needs no conversion code. The typed client struct sits between
// the JSON and the wire, so a schema attribute the client does not know
// fails decoding (and the tests) instead of being dropped.

// toJSON converts a known, non-null Terraform value into a JSON-ready value.
// Null and unknown attributes of an object are left out: unknown ones are
// computed attributes the server fills in.
func toJSON(v tftypes.Value) (any, error) {
	switch t := v.Type().(type) {
	case tftypes.Object:
		var m map[string]tftypes.Value
		if err := v.As(&m); err != nil {
			return nil, err
		}
		out := make(map[string]any, len(m))
		for k, e := range m {
			if e.IsNull() || !e.IsKnown() {
				continue
			}
			j, err := toJSON(e)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", k, err)
			}
			out[k] = j
		}
		return out, nil
	case tftypes.Map:
		var m map[string]tftypes.Value
		if err := v.As(&m); err != nil {
			return nil, err
		}
		out := make(map[string]any, len(m))
		for k, e := range m {
			if !e.IsKnown() || e.IsNull() {
				return nil, fmt.Errorf("%s is unknown or null", k)
			}
			j, err := toJSON(e)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", k, err)
			}
			out[k] = j
		}
		return out, nil
	case tftypes.List, tftypes.Tuple, tftypes.Set:
		var elems []tftypes.Value
		if err := v.As(&elems); err != nil {
			return nil, err
		}
		out := make([]any, 0, len(elems))
		for i, e := range elems {
			if !e.IsKnown() || e.IsNull() {
				return nil, fmt.Errorf("element %d is unknown or null", i)
			}
			j, err := toJSON(e)
			if err != nil {
				return nil, err
			}
			out = append(out, j)
		}
		return out, nil
	default:
		switch {
		case t.Equal(tftypes.String):
			var s string
			err := v.As(&s)
			return s, err
		case t.Equal(tftypes.Bool):
			var b bool
			err := v.As(&b)
			return b, err
		case t.Equal(tftypes.Number):
			f := new(big.Float)
			if err := v.As(&f); err != nil {
				return nil, err
			}
			i, acc := f.Int64()
			if acc != big.Exact {
				return nil, fmt.Errorf("%s is not a whole number", f.Text('g', -1))
			}
			return i, nil
		}
	}
	return nil, fmt.Errorf("unsupported type %s", v.Type())
}

// fromJSON converts the JSON value j (present says whether its key was
// there) into a Terraform value of type typ. hint is the value Terraform
// planned or holds in state: the server leaves zero values out (false, 0,
// "", an empty block), so an absent field whose hint is that zero value keeps
// it rather than turning null and failing Terraform's consistency check.
func fromJSON(typ tftypes.Type, j any, present bool, hint tftypes.Value) (tftypes.Value, error) {
	known := hint.IsKnown() && !hint.IsNull()
	if !present || j == nil {
		if !known {
			return tftypes.NewValue(typ, nil), nil
		}
		if o, ok := typ.(tftypes.Object); ok {
			// A configured block the server answered without: keep
			// the block, with its zero-valued fields.
			return objectFromJSON(o, map[string]any{}, hint)
		}
		if isZero(hint) {
			return hint, nil
		}
		return tftypes.NewValue(typ, nil), nil
	}
	switch t := typ.(type) {
	case tftypes.Object:
		m, ok := j.(map[string]any)
		if !ok {
			return tftypes.Value{}, fmt.Errorf("want an object, got %T", j)
		}
		return objectFromJSON(t, m, hint)
	case tftypes.List:
		a, ok := j.([]any)
		if !ok {
			return tftypes.Value{}, fmt.Errorf("want a list, got %T", j)
		}
		var hints []tftypes.Value
		if known {
			_ = hint.As(&hints)
		}
		elems := make([]tftypes.Value, 0, len(a))
		for i, e := range a {
			h := tftypes.NewValue(t.ElementType, nil)
			if i < len(hints) {
				h = hints[i]
			}
			v, err := fromJSON(t.ElementType, e, true, h)
			if err != nil {
				return tftypes.Value{}, fmt.Errorf("[%d]: %w", i, err)
			}
			elems = append(elems, v)
		}
		return tftypes.NewValue(t, elems), nil
	case tftypes.Map:
		m, ok := j.(map[string]any)
		if !ok {
			return tftypes.Value{}, fmt.Errorf("want an object, got %T", j)
		}
		var hints map[string]tftypes.Value
		if known {
			_ = hint.As(&hints)
		}
		elems := make(map[string]tftypes.Value, len(m))
		for k, e := range m {
			h, ok := hints[k]
			if !ok {
				h = tftypes.NewValue(t.ElementType, nil)
			}
			v, err := fromJSON(t.ElementType, e, true, h)
			if err != nil {
				return tftypes.Value{}, fmt.Errorf("%s: %w", k, err)
			}
			elems[k] = v
		}
		return tftypes.NewValue(t, elems), nil
	}
	switch {
	case typ.Equal(tftypes.String):
		s, ok := j.(string)
		if !ok {
			return tftypes.Value{}, fmt.Errorf("want a string, got %T", j)
		}
		return tftypes.NewValue(typ, s), nil
	case typ.Equal(tftypes.Bool):
		b, ok := j.(bool)
		if !ok {
			return tftypes.Value{}, fmt.Errorf("want a bool, got %T", j)
		}
		return tftypes.NewValue(typ, b), nil
	case typ.Equal(tftypes.Number):
		n, ok := j.(json.Number)
		if !ok {
			return tftypes.Value{}, fmt.Errorf("want a number, got %T", j)
		}
		f, _, err := big.ParseFloat(n.String(), 10, 512, big.ToNearestEven)
		if err != nil {
			return tftypes.Value{}, err
		}
		return tftypes.NewValue(typ, f), nil
	case typ.Equal(tftypes.DynamicPseudoType):
		return dynamicFromJSON(j, hint)
	}
	return tftypes.Value{}, fmt.Errorf("unsupported type %s", typ)
}

func objectFromJSON(t tftypes.Object, m map[string]any, hint tftypes.Value) (tftypes.Value, error) {
	var hints map[string]tftypes.Value
	if hint.IsKnown() && !hint.IsNull() {
		_ = hint.As(&hints)
	}
	vals := make(map[string]tftypes.Value, len(t.AttributeTypes))
	for k, at := range t.AttributeTypes {
		h, ok := hints[k]
		if !ok {
			h = tftypes.NewValue(at, nil)
		}
		e, present := m[k]
		v, err := fromJSON(at, e, present, h)
		if err != nil {
			return tftypes.Value{}, fmt.Errorf("%s: %w", k, err)
		}
		vals[k] = v
	}
	return tftypes.NewValue(t, vals), nil
}

// dynamicFromJSON converts protect.dist_tags: "all" as a string, a list as a
// tuple of strings (what a literal list in configuration is), or as a list
// when that is what the configuration holds.
func dynamicFromJSON(j any, hint tftypes.Value) (tftypes.Value, error) {
	switch x := j.(type) {
	case string:
		return tftypes.NewValue(tftypes.String, x), nil
	case []any:
		elems := make([]tftypes.Value, 0, len(x))
		types := make([]tftypes.Type, 0, len(x))
		for _, e := range x {
			s, ok := e.(string)
			if !ok {
				return tftypes.Value{}, fmt.Errorf("want a list of strings, got %T", e)
			}
			elems = append(elems, tftypes.NewValue(tftypes.String, s))
			types = append(types, tftypes.String)
		}
		if hint.IsKnown() && !hint.IsNull() && hint.Type().Is(tftypes.List{}) {
			return tftypes.NewValue(tftypes.List{ElementType: tftypes.String}, elems), nil
		}
		return tftypes.NewValue(tftypes.Tuple{ElementTypes: types}, elems), nil
	}
	return tftypes.Value{}, fmt.Errorf("want a string or a list, got %T", j)
}

// isZero reports whether a known value is the zero value the server leaves
// out: false, 0, "", a duration of no length, an empty list or an empty map.
func isZero(v tftypes.Value) bool {
	t := v.Type()
	switch {
	case t.Equal(tftypes.String):
		var s string
		if v.As(&s) != nil {
			return false
		}
		// A duration of "0" is left out as well.
		d, err := parseDuration(s)
		return s == "" || (err == nil && d == 0)
	case t.Equal(tftypes.Bool):
		var b bool
		return v.As(&b) == nil && !b
	case t.Equal(tftypes.Number):
		f := new(big.Float)
		return v.As(&f) == nil && f.Sign() == 0
	case t.Is(tftypes.List{}):
		var elems []tftypes.Value
		return v.As(&elems) == nil && len(elems) == 0
	case t.Is(tftypes.Map{}):
		var elems map[string]tftypes.Value
		return v.As(&elems) == nil && len(elems) == 0
	}
	return false
}

// decodeStrict decodes JSON into out, refusing unknown fields.
func decodeStrict(b []byte, out any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(out)
}

// decodeLoose decodes JSON into a generic value, numbers as json.Number.
func decodeLoose(b []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var m map[string]any
	err := dec.Decode(&m)
	return m, err
}
