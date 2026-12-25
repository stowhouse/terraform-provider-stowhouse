// Package client is a small typed client for the stowhouse admin API
// (/api/v1), written against the contract in stowhouse's
// internal/api/openapi.yaml (ADR 0046). It covers only what the provider
// needs. Responses are decoded leniently: fields this client does not know
// are ignored, as the contract's additive-only policy asks of clients.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DefaultTimeout bounds one request when New is given no timeout.
const DefaultTimeout = 30 * time.Second

// maxResponseBytes caps how much of a response body is read. Admin API
// objects are configuration, far below this.
const maxResponseBytes = 4 << 20

// Client talks to one stowhouse installation with one bearer token. It
// never retries and never follows a redirect. When the response to an update
// is lost, the next apply sends it again and the API recognizes it as already
// applied (ADR 0046); a create whose response is lost has to be imported.
type Client struct {
	base      *url.URL
	token     string
	userAgent string
	http      *http.Client
}

// New returns a client for the installation at endpoint (its base URL, such
// as https://stowhouse.example.com), sending token as a bearer token.
func New(endpoint, token, userAgent string, timeout time.Duration) (*Client, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		// url.Error repeats the URL, which may hold a password.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, fmt.Errorf("endpoint: not a valid URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("endpoint %q: must be an http or https URL", u.Redacted())
	}
	if u.Host == "" {
		return nil, fmt.Errorf("endpoint %q: has no host", u.Redacted())
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("endpoint %q: must have no user info, query or fragment", u.Redacted())
	}
	u.Path = strings.TrimSuffix(u.Path, "/")
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	return &Client{
		base:      u,
		token:     token,
		userAgent: userAgent,
		http: &http.Client{
			Timeout: timeout,
			// A redirect could carry the token to plain http, and turns a
			// PUT or DELETE into a GET whose 200 looks like success.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// response is a decoded success: its status and ETag.
type response struct {
	status int
	etag   string
}

// do sends one request and decodes a 2xx JSON body into out (when out is not
// nil). Any other status is returned as an *Error.
func (c *Client) do(ctx context.Context, method, path string, ifMatch string, in, out any) (response, error) {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return response{}, fmt.Errorf("encode request: %w", err)
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base.String()+path, body)
	if err != nil {
		return response{}, err
	}
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if c.userAgent != "" {
		req.Header.Set("User-Agent", c.userAgent)
	}
	if ifMatch != "" {
		req.Header.Set("If-Match", ifMatch)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return response{}, fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return response{}, fmt.Errorf("%s %s: read response: %w", method, path, err)
	}
	if len(raw) > maxResponseBytes {
		return response{}, fmt.Errorf("%s %s: response larger than %d bytes", method, path, maxResponseBytes)
	}
	r := response{status: resp.StatusCode, etag: resp.Header.Get("ETag")}
	if loc := resp.Header.Get("Location"); resp.StatusCode >= 300 && resp.StatusCode <= 399 {
		return r, fmt.Errorf("%s %s: the server answered %d, a redirect to %q, which is not followed: set the endpoint to the URL that serves stowhouse",
			method, path, resp.StatusCode, loc)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return r, parseError(method, path, resp.StatusCode, raw)
	}
	if out != nil && resp.StatusCode != http.StatusNoContent {
		if err := json.Unmarshal(raw, out); err != nil {
			return r, fmt.Errorf("%s %s: decode response: %w", method, path, err)
		}
	}
	return r, nil
}

// ifMatch formats version as the strong entity tag If-Match takes.
func ifMatch(version int64) string { return `"` + strconv.FormatInt(version, 10) + `"` }

// parseETag reads a strong entity tag ("3") as a version; 0 when absent or
// not a version.
func parseETag(etag string) int64 {
	s := strings.TrimSuffix(strings.TrimPrefix(etag, `"`), `"`)
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v < 0 {
		return 0
	}
	return v
}

// Error codes of the admin API (the Error schema's code). The set only grows;
// a client compares against the ones it acts on.
const (
	CodeInvalid              = "invalid"
	CodeUnauthenticated      = "unauthenticated"
	CodeForbidden            = "forbidden"
	CodeNotFound             = "not_found"
	CodeNoSuchEndpoint       = "no_such_endpoint"
	CodeConflict             = "conflict"
	CodeExists               = "exists"
	CodeReadOnly             = "read_only"
	CodeDisabled             = "disabled"
	CodeInUse                = "in_use"
	CodeStale                = "stale"
	CodePreconditionRequired = "precondition_required"
	CodeRateLimited          = "rate_limited"
	CodeInternal             = "internal"
)

// Error is an admin API error response.
type Error struct {
	Method  string
	Path    string
	Status  int
	Code    string
	Message string
	Field   string
}

func (e *Error) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s: %d", e.Method, e.Path, e.Status)
	if e.Code != "" {
		fmt.Fprintf(&b, " %s", e.Code)
	}
	if e.Message != "" {
		fmt.Fprintf(&b, ": %s", e.Message)
	}
	if e.Field != "" {
		fmt.Fprintf(&b, " (field %s)", e.Field)
	}
	return b.String()
}

// statusCodes is the code a status implies when the body carries none: an
// older server, or a refusal by something in front of the API.
var statusCodes = map[int]string{
	http.StatusBadRequest:           CodeInvalid,
	http.StatusUnauthorized:         CodeUnauthenticated,
	http.StatusForbidden:            CodeForbidden,
	http.StatusConflict:             CodeConflict,
	http.StatusPreconditionFailed:   CodeStale,
	http.StatusPreconditionRequired: CodePreconditionRequired,
	http.StatusTooManyRequests:      CodeRateLimited,
	http.StatusInternalServerError:  CodeInternal,
}

func parseError(method, path string, status int, raw []byte) *Error {
	e := &Error{Method: method, Path: path, Status: status}
	var body struct {
		Error string `json:"error"`
		Field string `json:"field"`
		Code  string `json:"code"`
	}
	isAPIError := json.Unmarshal(raw, &body) == nil && body.Error != ""
	if isAPIError {
		e.Message, e.Field, e.Code = body.Error, body.Field, body.Code
	} else {
		e.Message = strings.TrimSpace(string(raw))
		if len(e.Message) > 200 {
			e.Message = e.Message[:200] + "..."
		}
	}
	if e.Code == "" {
		switch {
		case status == http.StatusNotFound && isAPIError:
			e.Code = CodeNotFound
		case status == http.StatusNotFound:
			// Not the admin API's answer: a wrong endpoint, or a proxy
			// in front of it. Never mistaken for an object that is gone.
			e.Code = CodeNoSuchEndpoint
		default:
			e.Code = statusCodes[status]
		}
	}
	return e
}

// HasCode reports whether err is an *Error with the given code.
func HasCode(err error, code string) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == code
}

// IsNotFound reports whether err says the object does not exist (404
// not_found); a 404 from an unknown route (no_such_endpoint) is not.
func IsNotFound(err error) bool { return HasCode(err, CodeNotFound) }

// IsStale reports whether err is a 412: the If-Match version is no longer
// current.
func IsStale(err error) bool { return HasCode(err, CodeStale) }
