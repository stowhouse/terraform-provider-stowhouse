package client

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// Token scopes the server accepts (ADR 0020, ADR 0046 section 8). The
// contract lists the first five; replicate (hosted replication) is
// accepted by the server's validation as well.
const (
	ScopeRead      = "read"
	ScopeWrite     = "write"
	ScopeDelete    = "delete"
	ScopeAdmin     = "admin"
	ScopeViewer    = "viewer"
	ScopeReplicate = "replicate"
)

// Scopes are every token scope, in the server's order.
var Scopes = []string{ScopeRead, ScopeWrite, ScopeDelete, ScopeAdmin, ScopeViewer, ScopeReplicate}

// AllRepositories is the repositories entry granting every repository.
const AllRepositories = "*"

// Token is the contract's Token: a robot token's grants and history, never
// its secret. A token has no version: it cannot be changed, only revoked.
type Token struct {
	Name         string    `json:"name"`
	Repositories []string  `json:"repositories"`
	Scopes       []string  `json:"scopes"`
	Paths        []string  `json:"paths"`
	AllowedCIDRs []string  `json:"allowed_cidrs,omitzero"`
	ExpiresAt    time.Time `json:"expires_at,omitzero"`
	CreatedAt    time.Time `json:"created_at"`
	CreatedBy    string    `json:"created_by"`
	RevokedAt    time.Time `json:"revoked_at,omitzero"`
	LastUsedAt   time.Time `json:"last_used_at,omitzero"`
	// Active is whether the token authenticates now: false once revoked
	// or expired.
	Active bool `json:"active"`
	// RotatedAt is when the token last got a new secret; zero for never.
	RotatedAt time.Time `json:"rotated_at,omitzero"`
	// Grants, when present, are what the token may do, and Repositories and
	// Scopes only their union.
	Grants []TokenGrant `json:"grants,omitzero"`
	// OwnerUserID is the user a personal token belongs to; 0 for a robot
	// token.
	OwnerUserID int64 `json:"owner_user_id,omitzero"`
}

// TokenGrant is scopes on repositories.
type TokenGrant struct {
	Repositories []string `json:"repositories"`
	Scopes       []string `json:"scopes"`
}

// CreatedToken is the answer to a create: the record and the token itself,
// which the server never shows again.
type CreatedToken struct {
	Token
	Secret string `json:"token"`
}

// TokenRequest is the contract's TokenRequest.
type TokenRequest struct {
	Name         string   `json:"name"`
	Repositories []string `json:"repositories"`
	Scopes       []string `json:"scopes,omitzero"`
	Paths        []string `json:"paths,omitzero"`
	AllowedCIDRs []string `json:"allowed_cidrs,omitzero"`
	// ExpiresAt is an RFC 3339 time, ExpiresIn a duration from now or
	// ExpiresNever; at most one.
	ExpiresAt string `json:"expires_at,omitzero"`
	ExpiresIn string `json:"expires_in,omitzero"`
}

// ExpiresNever is the ExpiresIn of a token that shall not expire. Without
// ExpiresAt and ExpiresIn the server's own default lifetime applies.
const ExpiresNever = "never"

func tokenPath(name string) string { return "/api/v1/tokens/" + url.PathEscape(name) }

// CreateToken creates a robot token. A name already taken, by a revoked
// token too, is an error with code exists.
func (c *Client) CreateToken(ctx context.Context, req *TokenRequest) (*CreatedToken, error) {
	var t CreatedToken
	if _, err := c.do(ctx, http.MethodPost, "/api/v1/tokens", "", req, &t); err != nil {
		return nil, err
	}
	return &t, nil
}

// GetToken reads one robot token. A revoked one is still answered, with
// Active false; a missing one is an error for which IsNotFound is true.
func (c *Client) GetToken(ctx context.Context, name string) (*Token, error) {
	var t Token
	if _, err := c.do(ctx, http.MethodGet, tokenPath(name), "", nil, &t); err != nil {
		return nil, err
	}
	return &t, nil
}

// ListTokens reads every robot token, revoked ones included.
func (c *Client) ListTokens(ctx context.Context) ([]Token, error) {
	var out struct {
		Tokens []Token `json:"tokens"`
	}
	if _, err := c.do(ctx, http.MethodGet, "/api/v1/tokens", "", nil, &out); err != nil {
		return nil, err
	}
	return out.Tokens, nil
}

// RevokeToken revokes a robot token; revoking a revoked one succeeds. The
// record stays, and its name is never reused.
func (c *Client) RevokeToken(ctx context.Context, name string) (*Token, error) {
	var t Token
	if _, err := c.do(ctx, http.MethodDelete, tokenPath(name), "", nil, &t); err != nil {
		return nil, err
	}
	return &t, nil
}
