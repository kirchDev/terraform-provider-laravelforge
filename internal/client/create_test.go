package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// asyncForge emulates a Forge collection whose create endpoint answers 202
// Accepted with an empty body, as the live API does for firewall rules, SSH
// keys and similar async resources.
type asyncForge struct {
	mu sync.Mutex

	items        []RawResource
	created      RawResource
	hideForLists int
	pageSize     int
	posts        int
	listCalls    int
	createBody   string
}

func (f *asyncForge) client(t *testing.T) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	c := New(srv.URL, "secret-token")
	c.createLookupInterval = time.Millisecond
	return c
}

func (f *asyncForge) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	switch r.Method {
	case http.MethodPost:
		body, _ := io.ReadAll(r.Body)
		f.createBody = string(body)
		f.posts++
		w.WriteHeader(http.StatusAccepted)
	case http.MethodGet:
		f.listCalls++
		visible := append([]RawResource(nil), f.items...)
		if f.posts > 0 {
			if f.hideForLists > 0 {
				f.hideForLists--
			} else if f.created.ID != "" {
				visible = append(visible, f.created)
			}
		}
		f.writePage(w, r, visible)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (f *asyncForge) writePage(w http.ResponseWriter, r *http.Request, visible []RawResource) {
	start := 0
	if cursor := r.URL.Query().Get("page[cursor]"); cursor != "" {
		for i, res := range visible {
			if res.ID == cursor {
				start = i
			}
		}
	}
	end := len(visible)
	var next any
	if f.pageSize > 0 && start+f.pageSize < len(visible) {
		end = start + f.pageSize
		next = visible[end].ID
	}
	w.Header().Set("Content-Type", "application/vnd.api+json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"data":  visible[start:end],
		"links": map[string]any{},
		"meta":  map[string]any{"next_cursor": next},
	})
}

func rule(id, port, ip string) RawResource {
	attributes, _ := json.Marshal(map[string]any{
		"id":         json.Number(id),
		"name":       "SSH",
		"type":       "allow",
		"port":       port,
		"ip_address": ip,
		"status":     "installing",
	})
	return RawResource{ID: id, Type: "firewallRules", Attributes: attributes}
}

var ruleBody = map[string]any{"name": "SSH", "type": "allow", "port": "22", "ip_address": "203.0.113.7"}

type ruleAttributes struct {
	ID        int64  `json:"id"`
	Port      string `json:"port"`
	IPAddress string `json:"ip_address"`
	Status    string `json:"status"`
}

func TestCreateFindsTheResourceWhenForgeAnswers202WithoutBody(t *testing.T) {
	forge := &asyncForge{
		items:   []RawResource{rule("10", "22", "203.0.113.7"), rule("11", "80", "")},
		created: rule("12", "22", "203.0.113.7"),
	}
	c := forge.client(t)

	var attrs ruleAttributes
	id, err := c.Create(context.Background(), "/api/orgs/kirchdev/servers/1/firewall-rules", ruleBody, &attrs)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if id != "12" {
		t.Errorf("id = %q, want the new rule 12, not the identical existing rule 10", id)
	}
	if attrs.ID != 12 || attrs.Port != "22" || attrs.Status != "installing" {
		t.Errorf("attributes not decoded from the listed resource: %+v", attrs)
	}
	if forge.posts != 1 {
		t.Errorf("posts = %d, want exactly 1", forge.posts)
	}
	var sent map[string]any
	if err := json.Unmarshal([]byte(forge.createBody), &sent); err != nil || sent["port"] != "22" {
		t.Errorf("create body = %s", forge.createBody)
	}
}

func TestCreateIgnoresNewResourcesThatDoNotMatchTheBody(t *testing.T) {
	forge := &asyncForge{
		items:   []RawResource{rule("10", "22", "203.0.113.7")},
		created: rule("13", "22", "203.0.113.7"),
	}
	c := forge.client(t)
	forge.items = append(forge.items, rule("14", "443", ""))

	id, err := c.Create(context.Background(), "/api/orgs/kirchdev/servers/1/firewall-rules", ruleBody, nil)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if id != "13" {
		t.Errorf("id = %q, want 13 (14 was created concurrently with a different port)", id)
	}
}

func TestCreateWaitsUntilTheResourceIsListed(t *testing.T) {
	forge := &asyncForge{
		created:      rule("20", "22", "203.0.113.7"),
		hideForLists: 3,
	}
	c := forge.client(t)

	id, err := c.Create(context.Background(), "/api/orgs/kirchdev/servers/1/firewall-rules", ruleBody, nil)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if id != "20" {
		t.Errorf("id = %q, want 20", id)
	}
}

func TestCreateFollowsCursorPagination(t *testing.T) {
	forge := &asyncForge{
		items: []RawResource{
			rule("1", "80", ""), rule("2", "443", ""), rule("3", "22", "100.64.0.0/10"),
			rule("4", "22", "203.0.113.7"), rule("5", "8883", ""),
		},
		created:  rule("6", "22", "203.0.113.7"),
		pageSize: 2,
	}
	c := forge.client(t)

	id, err := c.Create(context.Background(), "/api/orgs/kirchdev/servers/1/firewall-rules", ruleBody, nil)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if id != "6" {
		t.Errorf("id = %q, want 6 from the last page", id)
	}
}

func TestCreateMatchesNumericAndWriteOnlyFields(t *testing.T) {
	attributes, _ := json.Marshal(map[string]any{"id": 31, "name": "deploy", "user": "forge", "server_id": 1173563})
	forge := &asyncForge{created: RawResource{ID: "31", Type: "sshKeys", Attributes: attributes}}
	c := forge.client(t)

	body := map[string]any{"name": "deploy", "user": "forge", "server_id": int64(1173563), "key": "ssh-ed25519 AAAA"}
	id, err := c.Create(context.Background(), "/api/orgs/kirchdev/servers/1173563/ssh-keys", body, nil)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if id != "31" {
		t.Errorf("id = %q, want 31", id)
	}
}

func TestCreateFailsWhenNothingNewAppears(t *testing.T) {
	forge := &asyncForge{items: []RawResource{rule("10", "22", "203.0.113.7")}}
	c := forge.client(t)
	c.createLookupAttempts = 3

	_, err := c.Create(context.Background(), "/api/orgs/kirchdev/servers/1/firewall-rules", ruleBody, nil)
	if err == nil {
		t.Fatal("Create returned no error although the resource never appeared")
	}
	if !strings.Contains(err.Error(), "/api/orgs/kirchdev/servers/1/firewall-rules") {
		t.Errorf("error does not name the collection: %v", err)
	}
	if forge.posts != 1 {
		t.Errorf("posts = %d, want 1: Create must never re-send the POST", forge.posts)
	}
}

func TestCreateUsesTheIDFromAResponseBody(t *testing.T) {
	var rec recorded
	posts := 0
	c := newServer(t, &rec, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `{"data":[],"meta":{"next_cursor":null}}`)
			return
		}
		posts++
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"data":{"id":"7","type":"sites","attributes":{"id":7,"name":"new.test"}}}`)
	})

	var attrs struct {
		Name string `json:"name"`
	}
	id, err := c.Create(context.Background(), "/api/orgs/kirchdev/servers/1/sites", map[string]any{"name": "new.test"}, &attrs)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if id != "7" || attrs.Name != "new.test" {
		t.Errorf("id=%q attrs=%+v", id, attrs)
	}
	if posts != 1 || rec.method != http.MethodPost {
		t.Errorf("posts=%d last=%s, want the POST response used as is", posts, rec.method)
	}
}

func TestCreateStillWorksWhenTheCollectionCannotBeListedFirst(t *testing.T) {
	posts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts++
			w.WriteHeader(http.StatusAccepted)
			return
		}
		if posts == 0 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []RawResource{rule("9", "22", "203.0.113.7")}})
	}))
	t.Cleanup(srv.Close)
	c := New(srv.URL, "tok")
	c.createLookupInterval = time.Millisecond

	id, err := c.Create(context.Background(), "/api/orgs/kirchdev/servers/1/firewall-rules", ruleBody, nil)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if id != "9" {
		t.Errorf("id = %q, want 9", id)
	}
}

func TestCreatePropagatesAPIErrorsWithoutLookingUp(t *testing.T) {
	listCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = io.WriteString(w, `{"message":"The port field is required."}`)
			return
		}
		listCalls++
		_, _ = io.WriteString(w, `{"data":[]}`)
	}))
	t.Cleanup(srv.Close)
	c := New(srv.URL, "tok")

	_, err := c.Create(context.Background(), "/api/orgs/kirchdev/servers/1/firewall-rules", ruleBody, nil)
	var apiErr *APIError
	if err == nil || !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("err = %v, want the 422 APIError", err)
	}
	if listCalls != 1 {
		t.Errorf("list calls = %d, want only the snapshot before the POST", listCalls)
	}
}
