// Package client is a minimal client for the new (org-scoped, JSON:API) Laravel
// Forge API.
//
// Shape verified against the live API (2026-06-06):
//   - Base URL: https://forge.laravel.com ; all paths under /api/orgs/{org}/...
//   - Auth: Authorization: Bearer <token>.
//   - READ responses are JSON:API: a single resource is
//     {"data": {"id": "<string>", "type": "...", "attributes": {...}}} and a
//     collection is {"data": [ <resource>, ... ], "links": ..., "meta": ...}.
//     The real fields live under "attributes" (where the numeric "id" also
//     appears); the resource-level "id" is a string.
//   - WRITE requests (create/update) send a FLAT JSON body (not JSON:API); the
//     response is JSON:API (often 202 Accepted, since Forge provisions async).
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

// DefaultEndpoint is the base URL of the Forge API.
const DefaultEndpoint = "https://forge.laravel.com"

// Client talks to the Laravel Forge API.
type Client struct {
	httpClient *http.Client
	endpoint   string
	token      string

	createLookupAttempts int
	createLookupInterval time.Duration
}

// New constructs a Client. An empty endpoint falls back to DefaultEndpoint.
func New(endpoint, token string) *Client {
	if endpoint == "" {
		endpoint = DefaultEndpoint
	}
	return &Client{
		httpClient:           &http.Client{Timeout: 60 * time.Second},
		endpoint:             strings.TrimRight(endpoint, "/"),
		token:                token,
		createLookupAttempts: 10,
		createLookupInterval: 2 * time.Second,
	}
}

// RawResource is a single JSON:API resource object.
type RawResource struct {
	ID         string          `json:"id"`
	Type       string          `json:"type"`
	Attributes json.RawMessage `json:"attributes"`
}

type resourceDoc struct {
	Data RawResource `json:"data"`
}

type collectionDoc struct {
	Data []RawResource `json:"data"`
}

type pageDoc struct {
	Data []RawResource `json:"data"`
	Meta struct {
		NextCursor *string `json:"next_cursor"`
	} `json:"meta"`
}

const maxListPages = 100

// Get fetches a single resource at path and, when attrs is non-nil, unmarshals
// its JSON:API attributes into it. Returns the resource-level (string) id.
func (c *Client) Get(ctx context.Context, path string, attrs any) (string, error) {
	var doc resourceDoc
	if err := c.do(ctx, http.MethodGet, path, nil, &doc); err != nil {
		return "", err
	}
	if attrs != nil && len(doc.Data.Attributes) > 0 {
		if err := json.Unmarshal(doc.Data.Attributes, attrs); err != nil {
			return doc.Data.ID, fmt.Errorf("decoding attributes for %s: %w", path, err)
		}
	}
	return doc.Data.ID, nil
}

// List fetches a collection at path and returns the raw resources. Each
// caller unmarshals RawResource.Attributes into its own type.
func (c *Client) List(ctx context.Context, path string) ([]RawResource, error) {
	var doc collectionDoc
	if err := c.do(ctx, http.MethodGet, path, nil, &doc); err != nil {
		return nil, err
	}
	return doc.Data, nil
}

// Write sends body as a FLAT JSON request (create/update) and, when attrs is
// non-nil, unmarshals the JSON:API response attributes into it. Returns the
// resource-level (string) id.
func (c *Client) Write(ctx context.Context, method, path string, body, attrs any) (string, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return "", err
		}
		r = bytes.NewReader(b)
	}
	var doc resourceDoc
	if err := c.do(ctx, method, path, r, &doc); err != nil {
		return "", err
	}
	if attrs != nil && len(doc.Data.Attributes) > 0 {
		if err := json.Unmarshal(doc.Data.Attributes, attrs); err != nil {
			return doc.Data.ID, fmt.Errorf("decoding attributes for %s: %w", path, err)
		}
	}
	return doc.Data.ID, nil
}

// Create POSTs body as a FLAT JSON request to the collection at path and
// returns the resource-level (string) id of the created resource, unmarshalling
// its attributes into attrs when non-nil.
//
// Many Forge create endpoints are async and answer 202 Accepted with an empty
// body (firewall rules, SSH keys, redirect rules, webhooks, database backups,
// …), so the response carries no id. Create then finds the new resource by
// listing the collection: it must be absent from a snapshot taken before the
// POST and its attributes must match every scalar field sent in body that the
// API echoes back. The list is retried for a short while, since the resource
// may not be visible the instant the 202 returns.
func (c *Client) Create(ctx context.Context, path string, body, attrs any) (string, error) {
	existing, snapshotErr := c.listIDs(ctx, path)
	if snapshotErr != nil {
		existing = nil
	}

	id, err := c.Write(ctx, http.MethodPost, path, body, attrs)
	if err != nil || id != "" {
		return id, err
	}

	want, err := comparableFields(body)
	if err != nil {
		return "", err
	}
	if existing == nil && len(want) == 0 {
		return "", fmt.Errorf("forge accepted POST %s without returning the created resource, and it cannot be told apart from existing ones (listing the collection before the create failed: %v)", path, snapshotErr)
	}

	for attempt := 0; attempt < c.createLookupAttempts; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(c.createLookupInterval):
			}
		}
		created, found, err := c.findCreated(ctx, path, existing, want)
		if err != nil {
			return "", err
		}
		if !found {
			continue
		}
		if attrs != nil && len(created.Attributes) > 0 {
			if err := json.Unmarshal(created.Attributes, attrs); err != nil {
				return created.ID, fmt.Errorf("decoding attributes for %s: %w", path, err)
			}
		}
		return created.ID, nil
	}
	return "", fmt.Errorf("forge accepted POST %s without returning the created resource, and no new matching resource appeared in the collection; it may still be provisioning, so check Forge and import it if it exists", path)
}

// findCreated scans the collection at path for resources that are not in
// existing (when known) and whose attributes match want, and returns the one
// with the highest id.
func (c *Client) findCreated(ctx context.Context, path string, existing map[string]bool, want map[string]string) (RawResource, bool, error) {
	resources, err := c.listAll(ctx, path)
	if err != nil {
		return RawResource{}, false, err
	}
	var best RawResource
	var bestID int64 = -1
	for _, res := range resources {
		if existing != nil && existing[res.ID] {
			continue
		}
		if !attributesMatch(res.Attributes, want) {
			continue
		}
		numericID, err := strconv.ParseInt(res.ID, 10, 64)
		if err != nil {
			continue
		}
		if numericID > bestID {
			best, bestID = res, numericID
		}
	}
	return best, bestID >= 0, nil
}

// listIDs returns the set of resource ids in the collection at path.
func (c *Client) listIDs(ctx context.Context, path string) (map[string]bool, error) {
	resources, err := c.listAll(ctx, path)
	if err != nil {
		return nil, err
	}
	ids := make(map[string]bool, len(resources))
	for _, res := range resources {
		ids[res.ID] = true
	}
	return ids, nil
}

// listAll fetches every page of the cursor-paginated collection at path.
func (c *Client) listAll(ctx context.Context, path string) ([]RawResource, error) {
	var all []RawResource
	cursor := ""
	for page := 0; page < maxListPages; page++ {
		pagePath := path
		if cursor != "" {
			separator := "?"
			if strings.Contains(path, "?") {
				separator = "&"
			}
			pagePath = path + separator + "page%5Bcursor%5D=" + url.QueryEscape(cursor)
		}
		var doc pageDoc
		if err := c.do(ctx, http.MethodGet, pagePath, nil, &doc); err != nil {
			return nil, err
		}
		all = append(all, doc.Data...)
		if doc.Meta.NextCursor == nil || *doc.Meta.NextCursor == "" {
			return all, nil
		}
		cursor = *doc.Meta.NextCursor
	}
	return all, nil
}

// comparableFields flattens the scalar fields of a create body into strings, so
// they can be compared with the attributes the API returns.
func comparableFields(body any) (map[string]string, error) {
	fields := map[string]string{}
	if body == nil {
		return fields, nil
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	decoded, err := decodeObject(encoded)
	if err != nil || decoded == nil {
		return fields, nil
	}
	for key, value := range decoded {
		if scalar, ok := scalarString(value); ok {
			fields[key] = scalar
		}
	}
	return fields, nil
}

// attributesMatch reports whether every field in want that the resource
// exposes has the same value. Fields the API does not echo back (write-only
// ones such as an SSH public key) are ignored.
func attributesMatch(raw json.RawMessage, want map[string]string) bool {
	attributes, err := decodeObject(raw)
	if err != nil {
		return false
	}
	for key, wanted := range want {
		value, present := attributes[key]
		if !present {
			continue
		}
		got, ok := scalarString(value)
		if !ok || got != wanted {
			return false
		}
	}
	return true
}

func decodeObject(data []byte) (map[string]any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var object map[string]any
	if err := decoder.Decode(&object); err != nil {
		return nil, err
	}
	return object, nil
}

func scalarString(value any) (string, bool) {
	switch typed := value.(type) {
	case string:
		return typed, true
	case json.Number:
		return typed.String(), true
	case bool:
		return strconv.FormatBool(typed), true
	default:
		return "", false
	}
}

// Delete issues a DELETE against path.
func (c *Client) Delete(ctx context.Context, path string) error {
	return c.do(ctx, http.MethodDelete, path, nil, nil)
}

// NotFound reports whether err is a 404 from the API (useful for Read to drop
// resources from state).
func NotFound(err error) bool {
	var e *APIError
	if errors.As(err, &e) {
		return e.StatusCode == http.StatusNotFound
	}
	return false
}

// APIError is a non-2xx API response.
type APIError struct {
	StatusCode int
	Method     string
	Path       string
	Body       string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("forge API %s %s: status %d: %s", e.Method, e.Path, e.StatusCode, e.Body)
}

// do performs an authenticated request and, when out is non-nil, decodes a 2xx
// JSON body into it.
func (c *Client) do(ctx context.Context, method, path string, body io.Reader, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.endpoint+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")

	res, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()

	data, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}

	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return &APIError{StatusCode: res.StatusCode, Method: method, Path: path, Body: strings.TrimSpace(string(data))}
	}

	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("decoding %s %s response: %w", method, path, err)
		}
	}
	return nil
}
