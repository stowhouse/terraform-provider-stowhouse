package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"time"
)

// OnErrorValues are a rule's on_error values (RuleSpec.on_error).
var OnErrorValues = []string{"fail-open", "fail-closed"}

// RuleBaseFields are the RuleSpec's own fields. Every other key of a rule
// is a parameter block (the schema's additionalProperties), named by the
// rule type it belongs to.
var RuleBaseFields = []string{"name", "type", "min_age", "on_error", "dry_run", "stages", "packages"}

// Rule is the contract's Rule: a policy rule as stored.
type Rule struct {
	Name   string    `json:"name"`
	Source string    `json:"source"`
	Config *RuleSpec `json:"config"`
	// UsedBy are the repositories (file and runtime) naming the rule.
	UsedBy []string `json:"used_by"`
	// Version is the runtime rule's version, also sent as its ETag; 0 for
	// a rule defined in the configuration file.
	Version   int64     `json:"version"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedBy string    `json:"updated_by"`
	UpdatedAt time.Time `json:"updated_at"`
	Problem   string    `json:"problem"`
}

// RuleSpec is the contract's RuleSpec. The contract leaves the parameter
// blocks open (a rule type with parameters takes them in one block named
// after it, such as licence: {allow: [...]}), so they are kept as JSON in
// Params, keyed by block name, and sent beside the typed fields.
type RuleSpec struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	MinAge  string `json:"min_age,omitzero"`
	OnError string `json:"on_error,omitzero"`
	DryRun  *bool  `json:"dry_run,omitzero"`
	// Stages and Packages narrow what the rule judges; nil is everything.
	Stages   []string `json:"stages,omitzero"`
	Packages []string `json:"packages,omitzero"`
	// Params are the parameter blocks by key; nil or empty for a rule
	// without one.
	Params map[string]json.RawMessage `json:"-"`
}

// ruleFields is RuleSpec without its parameter blocks, for encoding.
type ruleFields struct {
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	MinAge   string   `json:"min_age,omitzero"`
	OnError  string   `json:"on_error,omitzero"`
	DryRun   *bool    `json:"dry_run,omitzero"`
	Stages   []string `json:"stages,omitzero"`
	Packages []string `json:"packages,omitzero"`
}

// MarshalJSON encodes the typed fields and the parameter blocks as one
// object.
func (s RuleSpec) MarshalJSON() ([]byte, error) {
	b, err := json.Marshal(ruleFields{Name: s.Name, Type: s.Type, MinAge: s.MinAge, OnError: s.OnError, DryRun: s.DryRun, Stages: s.Stages, Packages: s.Packages})
	if err != nil || len(s.Params) == 0 {
		return b, err
	}
	m := map[string]json.RawMessage{}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	for k, v := range s.Params {
		if slices.Contains(RuleBaseFields, k) {
			return nil, fmt.Errorf("rule parameter block %q is a rule field", k)
		}
		if !json.Valid(v) {
			return nil, fmt.Errorf("rule parameter block %q is not valid JSON", k)
		}
		m[k] = v
	}
	return json.Marshal(m)
}

// UnmarshalJSON decodes the typed fields and keeps every other key as a
// parameter block.
func (s *RuleSpec) UnmarshalJSON(b []byte) error {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	var f ruleFields
	if err := json.Unmarshal(b, &f); err != nil {
		return err
	}
	*s = RuleSpec{Name: f.Name, Type: f.Type, MinAge: f.MinAge, OnError: f.OnError, DryRun: f.DryRun, Stages: f.Stages, Packages: f.Packages}
	for k, v := range m {
		if slices.Contains(RuleBaseFields, k) || bytes.Equal(v, []byte("null")) {
			continue
		}
		if s.Params == nil {
			s.Params = map[string]json.RawMessage{}
		}
		s.Params[k] = v
	}
	return nil
}

func rulePath(name string) string { return "/api/v1/rules/" + url.PathEscape(name) }

func ruleWithVersion(r *Rule, resp response) *Rule {
	if r.Version == 0 {
		r.Version = parseETag(resp.etag)
	}
	return r
}

// GetRule reads one rule. A missing one is an error for which IsNotFound is
// true.
func (c *Client) GetRule(ctx context.Context, name string) (*Rule, error) {
	var r Rule
	resp, err := c.do(ctx, http.MethodGet, rulePath(name), "", nil, &r)
	if err != nil {
		return nil, err
	}
	return ruleWithVersion(&r, resp), nil
}

// CreateRule creates a runtime rule. A name already taken is an error with
// code exists.
func (c *Client) CreateRule(ctx context.Context, spec *RuleSpec) (*Rule, error) {
	var r Rule
	resp, err := c.do(ctx, http.MethodPost, "/api/v1/rules", "", spec, &r)
	if err != nil {
		return nil, err
	}
	return ruleWithVersion(&r, resp), nil
}

// ReplaceRule replaces a runtime rule at version; see ReplaceRepository.
func (c *Client) ReplaceRule(ctx context.Context, version int64, spec *RuleSpec) (*Rule, error) {
	if version <= 0 {
		return nil, errors.New("replace rule: no version to send in If-Match")
	}
	var r Rule
	resp, err := c.do(ctx, http.MethodPut, rulePath(spec.Name), ifMatch(version), spec, &r)
	if err != nil {
		return nil, err
	}
	return ruleWithVersion(&r, resp), nil
}

// DeleteRule deletes a runtime rule at version. It is refused (in_use)
// while repositories name it.
func (c *Client) DeleteRule(ctx context.Context, name string, version int64) error {
	if version <= 0 {
		return errors.New("delete rule: no version to send in If-Match")
	}
	_, err := c.do(ctx, http.MethodDelete, rulePath(name), ifMatch(version), nil, nil)
	return err
}
