package client

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
)

// An update replaces the whole object, so a field the server holds and this
// client does not know would be erased by it. unknownFields finds them.

// unknownFields returns the dotted paths of raw's non-null fields that the
// struct typ does not have. A type with its own JSON decoding is not looked
// into.
func unknownFields(raw json.RawMessage, typ reflect.Type) []string {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if typ.Kind() == reflect.Slice {
		var elems []json.RawMessage
		if !objectLike(typ.Elem()) || json.Unmarshal(raw, &elems) != nil {
			return nil
		}
		var out []string
		for _, e := range elems {
			out = append(out, unknownFields(e, typ.Elem())...)
		}
		slices.Sort(out)
		return slices.Compact(out)
	}
	if !objectLike(typ) {
		return nil
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return nil
	}
	known := make(map[string]reflect.Type, typ.NumField())
	for i := range typ.NumField() {
		name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		known[name] = typ.Field(i).Type
	}
	var out []string
	for k, v := range fields {
		if string(v) == "null" {
			continue
		}
		t, ok := known[k]
		if !ok {
			out = append(out, k)
			continue
		}
		for _, sub := range unknownFields(v, t) {
			out = append(out, k+"."+sub)
		}
	}
	slices.Sort(out)
	return out
}

var unmarshaler = reflect.TypeFor[json.Unmarshaler]()

// objectLike reports whether typ is a struct decoded field by field.
func objectLike(typ reflect.Type) bool {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	return typ.Kind() == reflect.Struct && !reflect.PointerTo(typ).Implements(unmarshaler)
}
