package client

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The fields of the server's other objects, from internal/api/openapi.yaml
// of stowhouse v0.12.0. RepositorySpec has a list of its own
// (repository_contract_test.go). Update them for a new server release: the
// test then names what the client lacks.
func TestContractFields(t *testing.T) {
	for _, c := range []struct {
		typ      reflect.Type
		contract string
		// omitted are left out on purpose.
		omitted string
	}{
		{
			typ: reflect.TypeFor[FederationRuleSpec](),
			contract: "allowed_cidrs audience bearer_token_file ca_file claims issuer jwks_file jwks_url " +
				"max_token_lifetime name paths repositories scopes",
			// Files on the server, which a runtime rule may not name.
			omitted: "bearer_token_file ca_file jwks_file",
		},
		{
			typ:      reflect.TypeFor[ruleFields](),
			contract: "dry_run min_age name on_error packages stages type",
		},
		{
			typ: reflect.TypeFor[Token](),
			contract: "active allowed_cidrs created_at created_by exceeds_max_lifetime expires_at grants last_used_at " +
				"name owner_user_id paths previous_secret_expires_at repositories revoked_at rotated_at scopes",
			// Information about the server's settings and a past rotation,
			// not about what the token may do.
			omitted: "exceeds_max_lifetime previous_secret_expires_at",
		},
		{
			typ:      reflect.TypeFor[TokenRequest](),
			contract: "allowed_cidrs expires_at expires_in grants name paths repositories scopes",
			// The resource has one set of scopes for all its repositories.
			omitted: "grants",
		},
		{
			typ:      reflect.TypeFor[TokenGrant](),
			contract: "repositories scopes",
		},
	} {
		contract, omitted := strings.Fields(c.contract), strings.Fields(c.omitted)
		var fields []string
		for i := range c.typ.NumField() {
			name, _, _ := strings.Cut(c.typ.Field(i).Tag.Get("json"), ",")
			fields = append(fields, name)
			if !slices.Contains(contract, name) {
				t.Errorf("%s: the contract has no %s", c.typ.Name(), name)
			}
		}
		for _, name := range contract {
			if slices.Contains(fields, name) == slices.Contains(omitted, name) {
				t.Errorf("%s: %s must be either a field or left out on purpose", c.typ.Name(), name)
			}
		}
	}
}
