package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"time"
)

// FederationRule is the contract's FederationRule: a workload identity
// federation rule (ADR 0023) as stored.
type FederationRule struct {
	Name   string              `json:"name"`
	Source string              `json:"source"`
	Config *FederationRuleSpec `json:"config"`
	// Version is the runtime rule's version, also sent as its ETag; 0 for
	// a rule defined in the configuration file.
	Version   int64     `json:"version"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedBy string    `json:"updated_by"`
	UpdatedAt time.Time `json:"updated_at"`
	Problem   string    `json:"problem"`
	// Shadowed is a stored rule whose name a file rule has taken: not
	// applied.
	Shadowed bool `json:"shadowed"`
	// UnknownFields are the fields of config this client does not have, as
	// dotted paths: replacing the object would erase them.
	UnknownFields []string `json:"-"`
}

// UnmarshalJSON decodes the object and notes the fields it does not know.
func (r *FederationRule) UnmarshalJSON(b []byte) error {
	type plain FederationRule
	if err := json.Unmarshal(b, (*plain)(r)); err != nil {
		return err
	}
	var raw struct {
		Config json.RawMessage `json:"config"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	r.UnknownFields = unknownFields(raw.Config, reflect.TypeFor[FederationRuleSpec]())
	return nil
}

// FederationRuleSpec is the contract's FederationRuleSpec, without the
// fields naming files on the server's disk (jwks_file, ca_file,
// bearer_token_file), which a runtime rule may not set.
type FederationRuleSpec struct {
	Name             string                   `json:"name"`
	Issuer           string                   `json:"issuer"`
	Audience         string                   `json:"audience"`
	JWKSURL          string                   `json:"jwks_url,omitzero"`
	MaxTokenLifetime string                   `json:"max_token_lifetime,omitzero"`
	Claims           map[string]ClaimPatterns `json:"claims"`
	Repositories     []string                 `json:"repositories"`
	Scopes           []string                 `json:"scopes,omitzero"`
	Paths            []string                 `json:"paths,omitzero"`
	AllowedCIDRs     []string                 `json:"allowed_cidrs,omitzero"`
}

// ClaimPatterns are the patterns one claim may match. The server answers
// one pattern as a string; this client always sends a list.
type ClaimPatterns []string

// UnmarshalJSON decodes a string or a list of strings.
func (c *ClaimPatterns) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		*c = ClaimPatterns{}
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		*c = ClaimPatterns{s}
		return nil
	}
	var l []string
	if err := json.Unmarshal(b, &l); err != nil {
		return fmt.Errorf("claim patterns: want a string or a list of strings: %w", err)
	}
	*c = l
	return nil
}

func federationPath(name string) string { return "/api/v1/federation/" + url.PathEscape(name) }

func federationWithVersion(r *FederationRule, resp response) *FederationRule {
	if r.Version == 0 {
		r.Version = parseETag(resp.etag)
	}
	return r
}

// GetFederationRule reads one federation rule. A missing one is an error
// for which IsNotFound is true.
func (c *Client) GetFederationRule(ctx context.Context, name string) (*FederationRule, error) {
	var r FederationRule
	resp, err := c.do(ctx, http.MethodGet, federationPath(name), "", nil, &r)
	if err != nil {
		return nil, err
	}
	return federationWithVersion(&r, resp), nil
}

// CreateFederationRule creates a runtime federation rule. A name already
// taken is an error with code exists.
func (c *Client) CreateFederationRule(ctx context.Context, spec *FederationRuleSpec) (*FederationRule, error) {
	var r FederationRule
	resp, err := c.do(ctx, http.MethodPost, "/api/v1/federation", "", spec, &r)
	if err != nil {
		return nil, err
	}
	return federationWithVersion(&r, resp), nil
}

// ReplaceFederationRule replaces a runtime federation rule at version; see
// ReplaceRepository.
func (c *Client) ReplaceFederationRule(ctx context.Context, version int64, spec *FederationRuleSpec) (*FederationRule, error) {
	if version <= 0 {
		return nil, errors.New("replace federation rule: no version to send in If-Match")
	}
	var r FederationRule
	resp, err := c.do(ctx, http.MethodPut, federationPath(spec.Name), ifMatch(version), spec, &r)
	if err != nil {
		return nil, err
	}
	return federationWithVersion(&r, resp), nil
}

// DeleteFederationRule deletes a runtime federation rule at version.
func (c *Client) DeleteFederationRule(ctx context.Context, name string, version int64) error {
	if version <= 0 {
		return errors.New("delete federation rule: no version to send in If-Match")
	}
	_, err := c.do(ctx, http.MethodDelete, federationPath(name), ifMatch(version), nil, nil)
	return err
}
