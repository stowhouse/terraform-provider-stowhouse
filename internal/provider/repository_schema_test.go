package provider

import (
	"context"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema"

	"github.com/stowhouse/terraform-provider-stowhouse/internal/client"
)

// serverChosen are the attributes that are optional and computed without a
// default: the server's value depends on the format, the type or another
// setting, so removing one plans no change. Keep the list short.
var serverChosen = []string{
	"go", "go.sumdb.public_key", "go.sumdb.url",
	"hosted", "hosted.max_upload_bytes",
	"maven", "maven.require_checksums",
	"upstream", "upstream.artifact_hosts", "upstream.max_artifact_bytes", "upstream.url",
}

// clientOnly are the client's fields that are read but cannot be set on a
// runtime repository, so the resource has no attribute for them.
var clientOnly = []string{
	"apk.key_files", "apk.signing_key_env", "apt.keyring_files", "apt.signing_key_env",
	"replication", "rpm.keyring_files", "rpm.signing_key_env",
}

func walkAttributes(attrs map[string]schema.Attribute, prefix string, visit func(path string, a schema.Attribute)) {
	for _, k := range slices.Sorted(maps.Keys(attrs)) {
		p := strings.TrimPrefix(prefix+"."+k, ".")
		visit(p, attrs[k])
		if n, ok := attrs[k].(schema.SingleNestedAttribute); ok {
			walkAttributes(n.Attributes, p, visit)
		}
	}
}

func hasDefault(t *testing.T, a schema.Attribute) bool {
	t.Helper()
	switch x := a.(type) {
	case schema.StringAttribute:
		return x.Default != nil
	case schema.Int64Attribute:
		return x.Default != nil
	case schema.BoolAttribute:
		return x.Default != nil
	case schema.ListAttribute:
		return x.Default != nil
	case schema.MapAttribute:
		return x.Default != nil
	case schema.DynamicAttribute:
		return x.Default != nil
	case schema.SingleNestedAttribute:
		return x.Default != nil
	}
	t.Fatalf("unexpected attribute type %T", a)
	return false
}

func TestRepositorySchema(t *testing.T) {
	s := repositorySchema()
	if diags := s.ValidateImplementation(context.Background()); diags.HasError() {
		t.Fatal(diags)
	}
	var chosen []string
	walkAttributes(s.Attributes, "", func(p string, a schema.Attribute) {
		desc := a.GetDescription()
		if desc == "" || !strings.HasSuffix(desc, ".") || strings.Contains(desc, "ADR") {
			t.Errorf("%s: description %q", p, desc)
		}
		if a.IsOptional() && a.IsComputed() && !hasDefault(t, a) {
			chosen = append(chosen, p)
			if !strings.HasSuffix(desc, serverNote) && !strings.HasSuffix(desc, serverBlockNote) {
				t.Errorf("%s: the description does not say that the server chooses the value", p)
			}
		}
	})
	if !slices.Equal(chosen, serverChosen) {
		t.Errorf("attributes without a default:\n got %v\nwant %v", chosen, serverChosen)
	}
}

// Every field of the client's specification is an attribute, and the
// other way round.
func TestRepositorySchemaMatchesClient(t *testing.T) {
	var fields []string
	var walk func(typ reflect.Type, prefix string)
	walk = func(typ reflect.Type, prefix string) {
		for typ.Kind() == reflect.Pointer {
			typ = typ.Elem()
		}
		if prefix != "" {
			fields = append(fields, prefix)
		}
		if typ.Kind() != reflect.Struct || typ == reflect.TypeFor[client.DistTags]() {
			return
		}
		for i := range typ.NumField() {
			name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
			walk(typ.Field(i).Type, strings.TrimPrefix(prefix+"."+name, "."))
		}
	}
	walk(reflect.TypeFor[client.RepositorySpec](), "")
	want := append([]string{}, clientOnly...)
	walkAttributes(repositorySchema().Attributes, "", func(p string, _ schema.Attribute) {
		if !metadataAttributes[p] {
			want = append(want, p)
		}
	})
	slices.Sort(fields)
	slices.Sort(want)
	if !slices.Equal(fields, want) {
		t.Errorf("client and schema differ:\nclient %v\nschema %v", fields, want)
	}
}
