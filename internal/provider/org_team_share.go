package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

// Forge exposes no GET for an individual share. The team collection returns
// the shared object with the object's JSON:API ID, not a separate share ID.
func findOrgTeamShare(ctx context.Context, c *client.Client, path string, id int64) (client.RawResource, error) {
	items, err := c.List(ctx, path)
	if err != nil {
		return client.RawResource{}, err
	}
	want := strconv.FormatInt(id, 10)
	for _, item := range items {
		if item.ID == "" {
			return client.RawResource{}, fmt.Errorf("missing ID in the Forge team share index")
		}
		if item.ID == want {
			return item, nil
		}
	}
	return client.RawResource{}, &client.APIError{
		StatusCode: http.StatusNotFound, Method: http.MethodGet, Path: path,
		Body: fmt.Sprintf("resource %d is not shared with the team", id),
	}
}

// Some indexes return identifiers only. Verify the share first, then hydrate
// the underlying object from the organization only when necessary.
func readOrgTeamShare(ctx context.Context, c *client.Client, org string, teamID int64, group string, id int64) (client.RawResource, error) {
	base := "/api/orgs/" + url.PathEscape(org)
	share, err := findOrgTeamShare(ctx, c, fmt.Sprintf("%s/teams/%d/%s", base, teamID, group), id)
	if err != nil {
		return client.RawResource{}, err
	}
	if len(share.Attributes) > 0 && string(share.Attributes) != "null" {
		return share, nil
	}
	item, err := c.GetResource(ctx, fmt.Sprintf("%s/%s/%d", base, group, id))
	if err != nil {
		// Only the team index is authoritative for share membership.
		return client.RawResource{}, fmt.Errorf("reading details of a listed Forge team share: %v", err)
	}
	if item.ID != share.ID || len(item.Attributes) == 0 || string(item.Attributes) == "null" {
		return client.RawResource{}, fmt.Errorf("unexpected Forge response for team share %d", id)
	}
	if group == "servers" {
		share.Attributes = item.Attributes
		return mergeRelationships(share, item, "tags", "phpVersions")
	}
	return item, nil
}

// Share removal has no individual GET, so confirm absence via the same index
// used to refresh state. A missing team also means the share is gone.
func deleteOrgTeamShare(ctx context.Context, c *client.Client, base string, id int64) error {
	if err := c.Delete(ctx, fmt.Sprintf("%s/%d", base, id)); err != nil {
		if client.NotFound(err) {
			return nil
		}
		return err
	}
	return c.WaitFor(ctx, func() (bool, error) {
		_, err := findOrgTeamShare(ctx, c, base, id)
		if client.NotFound(err) {
			return true, nil
		}
		return false, err
	})
}

// Newly shared resources and pending invitations may take time to appear.
func waitForOrgTeamItem(ctx context.Context, c *client.Client, read func() error) error {
	return c.WaitFor(ctx, func() (bool, error) {
		err := read()
		if client.NotFound(err) {
			return false, nil
		}
		return err == nil, err
	})
}
