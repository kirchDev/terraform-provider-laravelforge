package client

import (
	"context"
	"errors"
	"net/http"
	"net/url"
)

type collectionDoc struct {
	Data     []RawResource `json:"data"`
	Included []RawResource `json:"included"`
	Meta     struct {
		NextCursor string `json:"next_cursor"`
	} `json:"meta"`
	Links struct {
		Next string `json:"next"`
	} `json:"links"`
}

const cursorKey = "page[cursor]"

// List reads all pages or returns an error. Rebuild the URL from the original
// path and filters so a links.next URL can never receive our bearer token or
// silently change the scope or ordering of a query.
func (c *Client) List(ctx context.Context, path string) ([]RawResource, error) {
	return c.collect(ctx, path, "")
}

// Find returns an exact ID and its own page's included resources. Stop at
// the matching page so enriching a single item does not download all history.
func (c *Client) Find(ctx context.Context, path, id string) (RawResource, bool, error) {
	if id == "" {
		return RawResource{}, false, errors.New("missing Forge resource ID")
	}
	result, err := c.collect(ctx, path, id)
	if err != nil || len(result) == 0 {
		return RawResource{}, false, err
	}
	return result[0], true, nil
}

func (c *Client) collect(ctx context.Context, path, stopID string) ([]RawResource, error) {
	u, err := url.ParseRequestURI(path)
	if err != nil {
		return nil, errors.New("invalid Forge collection path")
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil, errors.New("invalid Forge collection query")
	}
	seen := map[string]bool{query.Get(cursorKey): true}
	items := []RawResource{}
	for page := 0; page < 10000; page++ {
		data, _, err := c.do(ctx, http.MethodGet, path, nil)
		if err != nil {
			return nil, err
		}
		var doc collectionDoc
		if err := decode(data, &doc); err != nil {
			return nil, err
		}
		if doc.Data == nil {
			return nil, errors.New("expected a collection in the Forge response")
		}
		for _, item := range doc.Data {
			item.Included = doc.Included
			if stopID != "" {
				if stopID == item.ID {
					return []RawResource{item}, nil
				}
				continue
			}
			items = append(items, item)
		}
		cursor := doc.Meta.NextCursor
		if cursor == "" && doc.Links.Next != "" {
			next, err := url.Parse(doc.Links.Next)
			if err != nil || next.Query().Get(cursorKey) == "" {
				return nil, errors.New("invalid next page link in Forge response")
			}
			cursor = next.Query().Get(cursorKey)
		}
		if cursor == "" {
			return items, nil
		}
		if seen[cursor] {
			return nil, errors.New("repeated page cursor in Forge response")
		}
		seen[cursor] = true
		query.Set(cursorKey, cursor)
		u.RawQuery = query.Encode()
		path = u.RequestURI()
	}
	return nil, errors.New("the Forge collection exceeded the pagination limit")
}
