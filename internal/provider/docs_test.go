package provider

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

var updateDocs = flag.Bool("update-docs", false, "rewrite the generated sections of docs/ (make docs)")

// The Terraform registry shows docs/ and nothing else of the repository.
// Two sections of every page are generated, so that they cannot fall behind:
// "Example Usage" from examples/, and "Schema" from the provider's schema.
func TestDocs(t *testing.T) {
	srv := providerserver.NewProtocol6(New("test")())()
	s, err := srv.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil || len(s.Diagnostics) > 0 {
		t.Fatalf("schema: %v %v", err, s.Diagnostics)
	}
	root := filepath.Join("..", "..")
	page := func(doc, example string, schema *tfprotov6.Schema) {
		t.Helper()
		file := filepath.Join(root, "docs", doc)
		old, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("every resource and data source needs a page: %v", err)
		}
		hcl, err := os.ReadFile(filepath.Join(root, "examples", example))
		if err != nil {
			t.Fatal(err)
		}
		text := setSection(t, file, string(old), "Example Usage", "```terraform\n"+strings.TrimSpace(string(hcl))+"\n```")
		text = setSection(t, file, text, "Schema", schemaDoc(schema.Block.Attributes))
		if regexp.MustCompile(`\bADR\b`).MatchString(text) {
			t.Errorf("%s: names a design record its readers do not have", file)
		}
		if text == string(old) {
			return
		}
		if !*updateDocs {
			t.Errorf("%s is out of date: run make docs", file)
			return
		}
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil { //nolint:gosec // a page of the public documentation
			t.Fatal(err)
		}
	}
	page("index.md", "provider/provider.tf", s.Provider)
	for name, schema := range s.ResourceSchemas {
		page("resources/"+strings.TrimPrefix(name, "stowhouse_")+".md", "resources/"+name+"/resource.tf", schema)
	}
	for name, schema := range s.DataSourceSchemas {
		page("data-sources/"+strings.TrimPrefix(name, "stowhouse_")+".md", "data-sources/"+name+"/data-source.tf", schema)
	}
}

// setSection replaces the body of the page's "## title" section.
func setSection(t *testing.T, file, text, title, body string) string {
	t.Helper()
	head := "\n## " + title + "\n"
	start := strings.Index(text, head)
	if start < 0 {
		t.Fatalf("%s has no section %q", file, title)
	}
	start += len(head)
	rest := ""
	if next := strings.Index(text[start:], "\n## "); next >= 0 {
		rest = text[start+next:]
	}
	return text[:start] + "\n" + body + "\n" + rest
}

type nestedDoc struct {
	path  string
	attrs []*tfprotov6.SchemaAttribute
}

// schemaDoc is the attribute reference, in the form of HashiCorp's
// tfplugindocs: grouped by required, optional and read-only, with the
// nested attributes below.
func schemaDoc(attrs []*tfprotov6.SchemaAttribute) string {
	var b strings.Builder
	queue := []nestedDoc{{attrs: attrs}}
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		heading := "###"
		if n.path != "" {
			fmt.Fprintf(&b, "<a id=\"nestedatt--%s\"></a>\n### Nested Schema for `%s`\n\n", strings.ReplaceAll(n.path, ".", "--"), n.path)
			heading = "####"
		}
		for _, group := range []struct {
			title string
			in    func(*tfprotov6.SchemaAttribute) bool
		}{
			{"Required", func(a *tfprotov6.SchemaAttribute) bool { return a.Required }},
			{"Optional", func(a *tfprotov6.SchemaAttribute) bool { return a.Optional }},
			{"Read-Only", func(a *tfprotov6.SchemaAttribute) bool { return a.Computed && !a.Optional }},
		} {
			var lines []string
			for _, a := range n.attrs {
				if !group.in(a) {
					continue
				}
				line := fmt.Sprintf("- `%s` (%s) %s", a.Name, typeDoc(a), a.Description)
				if a.NestedType != nil {
					p := strings.TrimPrefix(n.path+"."+a.Name, ".")
					line += fmt.Sprintf(" (see [below for nested schema](#nestedatt--%s))", strings.ReplaceAll(p, ".", "--"))
					queue = append(queue, nestedDoc{path: p, attrs: a.NestedType.Attributes})
				}
				lines = append(lines, line)
			}
			if len(lines) > 0 {
				slices.Sort(lines)
				fmt.Fprintf(&b, "%s %s\n\n%s\n\n", heading, group.title, strings.Join(lines, "\n"))
			}
		}
	}
	return strings.TrimSpace(b.String())
}

func typeDoc(a *tfprotov6.SchemaAttribute) string {
	s := "Attributes"
	if a.NestedType == nil {
		s = typeName(a.Type)
	} else if a.NestedType.Nesting == tfprotov6.SchemaObjectNestingModeList {
		s = "Attributes List"
	}
	if a.Sensitive {
		s += ", Sensitive"
	}
	return s
}

func typeName(t tftypes.Type) string {
	switch t := t.(type) {
	case tftypes.List:
		return "List of " + typeName(t.ElementType)
	case tftypes.Set:
		return "Set of " + typeName(t.ElementType)
	case tftypes.Map:
		return "Map of " + typeName(t.ElementType)
	case tftypes.Object:
		return "Object"
	}
	switch {
	case t.Equal(tftypes.Bool):
		return "Boolean"
	case t.Equal(tftypes.DynamicPseudoType):
		return "Dynamic"
	case t.Equal(tftypes.Number):
		return "Number"
	}
	return "String"
}
