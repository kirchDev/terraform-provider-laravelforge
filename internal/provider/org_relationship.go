package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

// The invitation and predefined role detail endpoints can omit links. Only
// their indexes support the include parameter, so hydrate sparse responses
// by matching the original JSON:API ID and its page's included resources.
func orgWithRelationship(ctx context.Context, c *client.Client, base string, item client.RawResource, name string) (client.RawResource, error) {
	return withRelationships(ctx, c, base+"?include="+name, item, name)
}

func hasLinkage(item client.RawResource, name string) bool {
	return len(item.Relationships[name].Data) > 0
}

func optionalRelationshipError(err error) bool {
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	switch apiErr.StatusCode {
	case http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound, http.StatusUnprocessableEntity:
		return true
	default:
		return false
	}
}

// A sparse detail may be enriched only from an index that supports the
// requested relationships. A missing optional index must not hide the item.
func withRelationships(ctx context.Context, c *client.Client, index string, item client.RawResource, names ...string) (client.RawResource, error) {
	for _, name := range names {
		if hasLinkage(item, name) {
			continue
		}
		candidate, found, err := c.Find(ctx, index, item.ID)
		if optionalRelationshipError(err) {
			return item, nil
		}
		if err != nil {
			return item, fmt.Errorf("reading optional Forge relationships: %v", err)
		}
		if !found {
			return item, nil
		}
		return mergeRelationships(item, candidate, names...)
	}
	return item, nil
}

// Preserve explicit nulls, empty arrays and all detail attributes. Relationship
// identifiers must belong to this exact resource, never an adjacent record.
func mergeRelationships(item, candidate client.RawResource, names ...string) (client.RawResource, error) {
	if item.ID == "" || item.ID != candidate.ID || (item.Type != "" && candidate.Type != "" && item.Type != candidate.Type) {
		return item, fmt.Errorf("unexpected resource identity in Forge relationship index")
	}
	// Do not splice a related initiator or role from a different scope.
	for _, name := range []string{"server", "site", "team", "organization"} {
		if !hasLinkage(item, name) || !hasLinkage(candidate, name) {
			continue
		}
		own, err := relatedID(item, name)
		if err != nil {
			return item, err
		}
		linked, err := relatedID(candidate, name)
		if err != nil {
			return item, err
		}
		if !own.IsNull() && !linked.IsNull() && !own.Equal(linked) {
			return item, fmt.Errorf("unexpected %s identifier in Forge relationship index", name)
		}
	}
	if item.Relationships == nil {
		item.Relationships = make(map[string]client.Relationship)
	}
	for _, k := range names {
		if !hasLinkage(item, k) && hasLinkage(candidate, k) {
			item.Relationships[k] = candidate.Relationships[k]
		}
	}
	item.Included = append(candidate.Included, item.Included...)
	return item, nil
}

func verifyRelationshipID(item client.RawResource, name string, expected types.Int64) error {
	link, err := relatedID(item, name)
	if err != nil || link.IsNull() {
		return err
	}
	id, err := orgNumericID(link.ValueString())
	if err != nil || id != expected.ValueInt64() {
		return fmt.Errorf("unexpected %s identifier in Forge relationship", name)
	}
	return nil
}

// Forge can omit a relationship in sparse responses. An explicit null, on
// the other hand, means the role was removed.
func orgTeamRoleID(item client.RawResource, prior types.Int64) (types.Int64, error) {
	if !hasLinkage(item, "role") {
		return prior, nil
	}
	role, err := relatedID(item, "role")
	if err != nil || role.IsNull() {
		return types.Int64Null(), err
	}
	id, err := orgNumericID(role.ValueString())
	if err != nil {
		return types.Int64Null(), fmt.Errorf("expected a positive numeric Forge role ID")
	}
	return types.Int64Value(id), nil
}

// Preserve the difference between an omitted relationship and an empty array.
func orgRelationshipIDs(item client.RawResource, name string) ([]string, error) {
	rel := item.Relationships[name]
	if len(rel.Data) == 0 || string(rel.Data) == "null" {
		return nil, nil
	}
	var related []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rel.Data, &related); err != nil {
		return nil, fmt.Errorf("invalid Forge %s relationship: %w", name, err)
	}
	ids := make([]string, len(related))
	for i, link := range related {
		if link.ID == "" {
			return nil, fmt.Errorf("missing ID in Forge %s relationship", name)
		}
		ids[i] = link.ID
	}
	return ids, nil
}

func orgStringSet(ctx context.Context, values []string) (types.Set, error) {
	if values == nil {
		return types.SetNull(types.StringType), nil
	}
	set, diags := types.SetValueFrom(ctx, types.StringType, values)
	if diags.HasError() {
		return set, fmt.Errorf("invalid Forge values: %s", diags.Errors()[0].Summary())
	}
	return set, nil
}
