// Package client talks to the organization-scoped Laravel Forge API. Reads
// return JSON:API documents. Writes send unwrapped JSON request objects.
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
	"sync"
	"time"
)

// DefaultEndpoint is the base URL of the Forge API.
const DefaultEndpoint = "https://forge.laravel.com"

// Client talks to the Laravel Forge API.
type Client struct {
	httpClient    *http.Client
	endpoint      string
	token         string
	pollInterval  time.Duration
	creationLocks sync.Map // collection path -> chan struct{}
}

// New constructs a Client. An empty endpoint falls back to DefaultEndpoint.
func New(endpoint, token string) *Client {
	if endpoint == "" {
		endpoint = DefaultEndpoint
	}
	return &Client{
		httpClient: &http.Client{
			Timeout: 60 * time.Second,
			// A redirect could replay credentials or a write at an unintended URL.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		endpoint:     strings.TrimRight(endpoint, "/"),
		token:        token,
		pollInterval: time.Second,
	}
}

// Relationship preserves the distinction between an omitted relationship,
// a null to-one link, and an empty collection.
type Relationship struct {
	Data json.RawMessage `json:"data"`
}

// RawResource is one JSON:API resource with its page's included resources.
type RawResource struct {
	ID            string                  `json:"id"`
	Type          string                  `json:"type"`
	Attributes    json.RawMessage         `json:"attributes"`
	Relationships map[string]Relationship `json:"relationships"`
	Included      []RawResource           `json:"-"`
}

// Decode reads attributes only. Forge can return identifier-only resources.
func (r RawResource) Decode(attrs any) error {
	if attrs != nil && len(r.Attributes) > 0 {
		return decode(r.Attributes, attrs)
	}
	return nil
}

// Avoid quoting response values in diagnostics. Forge can echo passwords,
// private keys and application configuration even on validation failures.
func decode(data []byte, out any) error {
	err := json.Unmarshal(data, out)
	if err == nil {
		return nil
	}
	var mismatch *json.UnmarshalTypeError
	if errors.As(err, &mismatch) && mismatch.Field != "" {
		return fmt.Errorf("unexpected Forge response type for %s (expected %s)", mismatch.Field, mismatch.Type)
	}
	return errors.New("invalid JSON in Forge response")
}

type resourceDoc struct {
	Data     *RawResource  `json:"data"`
	Included []RawResource `json:"included"`
}

// GetResource fetches a resource, including relationships and compound data.
func (c *Client) GetResource(ctx context.Context, path string) (RawResource, error) {
	data, _, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return RawResource{}, err
	}
	return decodeResource(data)
}

func decodeResource(data []byte) (RawResource, error) {
	var doc resourceDoc
	if err := decode(data, &doc); err != nil {
		return RawResource{}, err
	}
	if doc.Data == nil {
		return RawResource{}, errors.New("expected a resource in the Forge response")
	}
	doc.Data.Included = doc.Included
	return *doc.Data, nil
}

// Get fetches a single resource and decodes its attributes when requested.
func (c *Client) Get(ctx context.Context, path string, attrs any) (string, error) {
	item, err := c.GetResource(ctx, path)
	if err != nil {
		return "", err
	}
	return item.ID, item.Decode(attrs)
}

// Write sends a flat JSON request. A successful asynchronous write can have
// an empty body. Callers that need a generated ID should use CreateAndFind
// when the endpoint only promises a 202 acknowledgement.
func (c *Client) Write(ctx context.Context, method, path string, body, attrs any) (string, error) {
	item, err := c.writeResource(ctx, method, path, body, attrs == nil)
	if err != nil {
		return "", err
	}
	return item.ID, item.Decode(attrs)
}

// CreateResource preserves the JSON:API type and attributes for callers that
// must validate a newly allocated identity before waiting for provisioning.
func (c *Client) CreateResource(ctx context.Context, path string, body any) (RawResource, error) {
	return c.writeResource(ctx, http.MethodPost, path, body, false)
}

// ErrConflictingUpdate marks an acknowledgement that explicitly identifies
// another resource of the same kind. The original operation is unconfirmed.
var ErrConflictingUpdate = errors.New("the asynchronous PUT returned a conflicting resource ID")

// UpdateAsync accepts an empty acknowledgement or a separate job document.
// Only a representation of the target resource asserts its identity. Never
// import response attributes or treat an unrelated job ID as a resource ID.
func (c *Client) UpdateAsync(ctx context.Context, path string, body any, kind string, id int64) error {
	data, err := c.writeJSON(ctx, http.MethodPut, path, body)
	if err != nil || len(data) == 0 {
		return err
	}
	var doc struct {
		Data json.RawMessage `json:"data"`
	}
	if err := decode(data, &doc); err != nil {
		return err
	}
	if len(doc.Data) == 0 || doc.Data[0] != '{' {
		return nil
	}
	var target struct {
		Type string          `json:"type"`
		ID   json.RawMessage `json:"id"`
	}
	if err := decode(doc.Data, &target); err != nil {
		return err
	}
	if target.Type != kind || len(target.ID) == 0 || bytes.Equal(target.ID, []byte("null")) {
		return nil
	}
	var actual json.Number
	if json.Unmarshal(target.ID, &actual) != nil || actual.String() != strconv.FormatInt(id, 10) {
		return ErrConflictingUpdate
	}
	return nil
}

// UpdateResource keeps the identity of a returned object available for
// validation. An empty successful acknowledgement still needs a GET.
func (c *Client) UpdateResource(ctx context.Context, path string, body any) (RawResource, error) {
	data, err := c.writeJSON(ctx, http.MethodPut, path, body)
	if err != nil || len(data) == 0 {
		return RawResource{}, err
	}
	// A nonempty success document is a claimed identity, not an empty
	// acknowledgement. Do not turn malformed data into an accepted PUT.
	item, err := decodeResource(data)
	if err != nil {
		return RawResource{}, err
	}
	if item.ID == "" || item.Type == "" {
		return RawResource{}, errors.New("expected an ID and type in the Forge PUT response")
	}
	return item, nil
}

func (c *Client) writeJSON(ctx context.Context, method, path string, body any) ([]byte, error) {
	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			return nil, errors.New("could not encode Forge request")
		}
	}
	data, _, err := c.do(ctx, method, path, payload)
	return data, err
}

func (c *Client) writeResource(ctx context.Context, method, path string, body any, allowCollection bool) (RawResource, error) {
	data, err := c.writeJSON(ctx, method, path, body)
	if err != nil || len(data) == 0 {
		return RawResource{}, err
	}
	var doc struct {
		Data json.RawMessage `json:"data"`
	}
	if err := decode(data, &doc); err != nil {
		return RawResource{}, err
	}
	if len(doc.Data) == 0 || bytes.Equal(doc.Data, []byte("null")) || (allowCollection && doc.Data[0] == '[') {
		return RawResource{}, nil
	}
	var item RawResource
	if err := decode(doc.Data, &item); err != nil {
		return RawResource{}, err
	}
	return item, nil
}

// Delete issues a DELETE against path.
func (c *Client) Delete(ctx context.Context, path string) error {
	_, _, err := c.do(ctx, http.MethodDelete, path, nil)
	return err
}

// NotFound reports whether err is a 404 from the API.
func NotFound(err error) bool {
	var e *APIError
	return errors.As(err, &e) && e.StatusCode == http.StatusNotFound
}

type transportError struct {
	method  string
	message string
	cause   error
}

func (e *transportError) Error() string { return e.message }
func (e *transportError) Unwrap() error { return e.cause }

// RequestFailed distinguishes HTTP and transport failures of a particular
// request from protocol errors such as a malformed success response.
func RequestFailed(err error, method string) bool {
	var api *APIError
	var transport *transportError
	return errors.As(err, &api) && api.Method == method ||
		errors.As(err, &transport) && transport.method == method
}

// InterruptedRead identifies a transport interruption, an inconclusive GET
// or a local wait that ended. It is only for readback after an accepted write
// with a known identity. Never retry a mutation based on this classification.
func InterruptedRead(err error) bool {
	var transport *transportError
	if errors.As(err, &transport) {
		return transport.method == http.MethodGet
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var api *APIError
	if !errors.As(err, &api) || api.Method != http.MethodGet {
		return false
	}
	// A gateway may return an unregistered 5xx. No server error on a
	// confirmation GET establishes that the preceding write was rejected.
	return api.StatusCode == http.StatusRequestTimeout || api.StatusCode == http.StatusTooManyRequests ||
		api.StatusCode >= 500 && api.StatusCode < 600
}

// APIError is a non-2xx API response. Never put response bodies in Error().
type APIError struct {
	StatusCode int
	Method     string
	Path       string
	Body       string
}

func (e *APIError) Error() string {
	path, _, _ := strings.Cut(e.Path, "?")
	message := fmt.Sprintf("forge API %s %s: status %d", e.Method, path, e.StatusCode)
	if status := http.StatusText(e.StatusCode); status != "" {
		message += " " + status
	}
	if e.StatusCode == http.StatusForbidden {
		message += ". Check access to this resource and the documented permissions for this operation."
	}
	return message
}

func (c *Client) do(ctx context.Context, method, path string, body []byte) ([]byte, int, error) {
	return c.doWithAccept(ctx, method, path, body, "application/json")
}

// GetCSV preserves the exact bytes of the read-only redirect export.
func (c *Client) GetCSV(ctx context.Context, path string) (string, error) {
	data, _, err := c.doWithAccept(ctx, http.MethodGet, path, nil, "text/csv")
	return string(data), err
}

func (c *Client) doWithAccept(ctx context.Context, method, path string, body []byte, accept string) ([]byte, int, error) {
	u, err := url.ParseRequestURI(path)
	if err != nil || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.Contains(path, "#") {
		return nil, 0, errors.New("expected a relative Forge API path")
	}
	for part := range strings.SplitSeq(u.Path, "/") {
		if part == "." || part == ".." {
			return nil, 0, errors.New("invalid Forge API path segment")
		}
	}
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, c.endpoint+path, bytes.NewReader(body))
		if err != nil {
			return nil, 0, errors.New("invalid Forge endpoint or request")
		}
		req.Header.Set("Authorization", "Bearer "+c.token)
		req.Header.Set("Accept", accept)
		req.Header.Set("Content-Type", "application/json")

		res, err := c.httpClient.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, 0, &transportError{method: method, message: ctx.Err().Error(), cause: ctx.Err()}
			}
			// net/url errors can include the endpoint and complete query.
			return nil, 0, &transportError{method: method, message: fmt.Sprintf("forge API %s %s: request failed, check endpoint and connectivity", method, u.EscapedPath())}
		}
		if res.StatusCode < 200 || res.StatusCode >= 300 {
			_ = res.Body.Close()
			apiErr := &APIError{StatusCode: res.StatusCode, Method: method, Path: u.EscapedPath()}
			if res.StatusCode != http.StatusTooManyRequests || method != http.MethodGet || attempt >= 2 {
				return nil, res.StatusCode, apiErr
			}
			delay := retryDelay(res.Header, time.Now(), attempt)
			if delay > 65*time.Second {
				return nil, res.StatusCode, apiErr
			}
			if err := pause(ctx, delay); err != nil {
				return nil, 0, err
			}
			continue
		}
		data, err := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if err != nil {
			return nil, res.StatusCode, &transportError{method: method, message: "could not read Forge response", cause: ctx.Err()}
		}
		if accept != "text/csv" {
			data = bytes.TrimSpace(data)
		}
		return data, res.StatusCode, nil
	}
}

func retryDelay(h http.Header, now time.Time, attempt int) time.Duration {
	if value := h.Get("Retry-After"); value != "" {
		if seconds, err := strconv.ParseUint(value, 10, 32); err == nil {
			return time.Duration(seconds) * time.Second
		}
		if when, err := http.ParseTime(value); err == nil {
			return max(0, when.Sub(now))
		}
	}
	if reset, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); err == nil && reset > now.Unix() {
		return time.Unix(reset, 0).Sub(now)
	}
	return time.Second << attempt
}
