package client

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestListPreservesScopeWhileFollowingCursors(t *testing.T) {
	var rec recorded
	pages := 0
	c := newServer(t, &rec, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/items" || q.Get("filter[name]") != "a+b" || q.Get("sort") != "-id" || q.Get("include") != "tags" || q.Has("unsafe") {
			t.Errorf("query scope changed: %s", r.URL)
		}
		pages++
		switch q.Get(cursorKey) {
		case "":
			_, _ = io.WriteString(w, `{"data":[{"id":"1","relationships":{"tags":{"data":[{"id":"8","type":"tags"}]}}}],"included":[{"id":"8","type":"tags","attributes":{"name":"red"}}],"meta":{"next_cursor":"a+b/c="}}`)
		case "a+b/c=":
			_, _ = io.WriteString(w, `{"data":[{"id":"2"}],"links":{"next":"https://other.invalid/new?unsafe=1&page[cursor]=c%2Bd"}}`)
		case "c+d":
			_, _ = io.WriteString(w, `{"data":[{"id":"3"}],"meta":{"next_cursor":null},"links":{"next":null}}`)
		default:
			t.Errorf("unexpected cursor %q", q.Get(cursorKey))
		}
	})
	items, err := c.List(t.Context(), "/items?filter[name]=a%2Bb&sort=-id&include=tags")
	if err != nil || len(items) != 3 || pages != 3 {
		t.Fatalf("got %d items over %d pages: %v", len(items), pages, err)
	}
	for i, item := range items {
		if item.ID != fmt.Sprint(i+1) {
			t.Errorf("unexpected item %d: %+v", i, item)
		}
	}
	if len(items[0].Included) != 1 || items[0].Included[0].ID != "8" || items[1].Included != nil ||
		string(items[0].Relationships["tags"].Data) != `[{"id":"8","type":"tags"}]` {
		t.Fatalf("lost page-specific relationships: %+v", items)
	}
}

func TestListRejectsPartialResults(t *testing.T) {
	for name, next := range map[string]string{
		"missing":  `{}`,
		"null":     `{"data":null}`,
		"object":   `{"data":{}}`,
		"cycle":    `{"data":[],"meta":{"next_cursor":"again"}}`,
		"bad link": `{"data":[],"links":{"next":"/other"}}`,
		"status":   "",
	} {
		t.Run(name, func(t *testing.T) {
			c := newServer(t, &recorded{}, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get(cursorKey) == "" {
					_, _ = io.WriteString(w, `{"data":[{"id":"1"}],"meta":{"next_cursor":"again"}}`)
					return
				}
				if next == "" {
					w.WriteHeader(http.StatusForbidden)
				}
				_, _ = io.WriteString(w, next)
			})
			if items, err := c.List(t.Context(), "/items"); err == nil || items != nil {
				t.Fatalf("expected complete failure, got %v, %v", items, err)
			}
		})
	}
}

func TestGetResourcePreservesRelationshipsAndRedactsDecodeErrors(t *testing.T) {
	c := newServer(t, &recorded{}, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":{"id":"99","attributes":{"number":"password-value"},"relationships":{"server":{"data":null}}},"included":[{"id":"10"}]}`)
	})
	r, err := c.GetResource(context.Background(), "/item")
	if err != nil || r.ID != "99" || len(r.Included) != 1 || string(r.Relationships["server"].Data) != "null" {
		t.Fatalf("compound resource: %+v, %v", r, err)
	}
	var fields struct {
		Number int `json:"number"`
	}
	if err := r.Decode(&fields); err == nil || strings.Contains(err.Error(), "password-value") {
		t.Errorf("expected a safe type error, got %v", err)
	}
}
func TestFindStopsOnMatchingPage(t *testing.T) {
	c := newServer(t, &recorded{}, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/items" || r.URL.Query().Get("include") != "tags" {
			t.Errorf("unexpected collection read %s %s", r.Method, r.URL)
		}
		switch r.URL.Query().Get(cursorKey) {
		case "":
			_, _ = io.WriteString(w, `{"data":[{"id":"12"}],"included":[{"id":"1","type":"tags"}],"meta":{"next_cursor":"a+b"}}`)
		case "a+b":
			_, _ = io.WriteString(w, `{"data":[{"id":"20"},{"id":"2","relationships":{"tags":{"data":[{"id":"9","type":"tags"}]}}}],"included":[{"id":"9","type":"tags"}],"meta":{"next_cursor":"further"}}`)
		case "further":
			w.WriteHeader(http.StatusForbidden)
		default:
			t.Errorf("unexpected cursor %q", r.URL.Query().Get(cursorKey))
		}
	})
	const path = "/items?include=tags"
	item, found, err := c.Find(t.Context(), path, "2")
	if err != nil || !found || item.ID != "2" || len(item.Included) != 1 || item.Included[0].ID != "9" ||
		string(item.Relationships["tags"].Data) != `[{"id":"9","type":"tags"}]` {
		t.Fatalf("expected exact match with page-local tags, got %+v, %t, %v", item, found, err)
	}
	if _, found, err := c.Find(t.Context(), path, "3"); err == nil || found || NotFound(err) {
		t.Fatalf("an incomplete search must surface the denied page, got %t, %v", found, err)
	}
}

func TestFindMissingID(t *testing.T) {
	c := newServer(t, &recorded{}, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":[{"id":"10"}]}`)
	})
	if _, found, err := c.Find(t.Context(), "/items", "1"); found || err != nil {
		t.Fatalf("expected a complete search with no match, got %t, %v", found, err)
	}
	if _, found, err := c.Find(t.Context(), "/items", ""); found || err == nil {
		t.Fatal("empty ID should be rejected")
	}
}
