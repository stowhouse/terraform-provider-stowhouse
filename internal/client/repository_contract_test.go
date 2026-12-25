package client

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// notInClient are the contract's fields the client leaves out on purpose:
// the server refuses each on a runtime repository and never answers it for
// one, not even empty. A path covers everything below it.
var notInClient = []string{
	// How the server reaches an upstream is the operator's to decide.
	"upstream.proxy_url",
	"upstream.proxy_username_env",
	"upstream.proxy_password_env",
	"upstream.ca_file",
	"upstream.client_cert_file",
	"upstream.client_key_file",
	"upstream.forward_traceparent",
	// The server's own cloud identity.
	"upstream.credentials.aws_ecr",
	"upstream.credentials.google_artifact_registry",
	"upstream.credentials.azure_acr",
	// Environment variables holding signing keys: a runtime repository names
	// a signing_key instead.
	"apt.signing_key_envs",
	"rpm.signing_key_envs",
	"apk.signing_key_envs",
	"terraform.signing_key_env",
}

// covers reports whether one of paths is p or an object holding p.
func covers(paths []string, p string) bool {
	return slices.ContainsFunc(paths, func(q string) bool { return p == q || strings.HasPrefix(p, q+".") })
}

// leafFields are the JSON paths of typ's fields. A type that decodes itself,
// raw JSON included, is one leaf.
func leafFields(typ reflect.Type, prefix string) []string {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if !objectLike(typ) {
		return []string{prefix}
	}
	var out []string
	for i := range typ.NumField() {
		name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		out = append(out, leafFields(typ.Field(i).Type, strings.TrimPrefix(prefix+"."+name, "."))...)
	}
	return out
}

func contractFields(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile("testdata/repository_spec_fields.txt")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for line := range strings.Lines(string(b)) {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			out = append(out, line)
		}
	}
	return out
}

func TestRepositorySpecContract(t *testing.T) {
	contract := contractFields(t)
	fields := leafFields(reflect.TypeFor[RepositorySpec](), "")
	for _, p := range contract {
		has, excluded := covers(fields, p), covers(notInClient, p)
		switch {
		case !has && !excluded:
			t.Errorf("RepositorySpec lacks the contract's %s", p)
		case has && excluded:
			t.Errorf("%s is in RepositorySpec and in notInClient", p)
		}
	}
	for _, p := range slices.Concat(fields, notInClient) {
		if !slices.ContainsFunc(contract, func(q string) bool { return covers([]string{p}, q) }) {
			t.Errorf("the contract has no %s", p)
		}
	}
}

// What the server answers for a hosted apt repository, whose block holds
// the empty value of fields no runtime repository may set, must not stop an
// update.
func TestRuntimeRepositoryHasNoUnknownFields(t *testing.T) {
	const answer = `{"name":"debs","source":"runtime","config":{"name":"debs","format":"apt","type":"hosted","policy":[],
	 "apt":{"architectures":["amd64"],"check_valid_until":true,"component":"","components":[],"contents":false,
	  "distributions":["stable"],"flat":[],"keyring_files":[],"keys":[],"signing_key":"packages","signing_key_env":"","valid_until":"0s"},
	 "hosted":{"deployment":"disable_redeploy","max_upload_bytes":536870912}}}`
	var r Repository
	if err := json.Unmarshal([]byte(answer), &r); err != nil {
		t.Fatal(err)
	}
	if len(r.UnknownFields) > 0 {
		t.Errorf("unknown fields: %v", r.UnknownFields)
	}
}
