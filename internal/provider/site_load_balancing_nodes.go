package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

type siteLoadBalancingNode struct {
	ID       types.String `tfsdk:"id"`
	ServerID types.Int64  `tfsdk:"server_id"`
	Weight   types.Int64  `tfsdk:"weight"`
	Port     types.Int64  `tfsdk:"port"`
	Backup   types.Bool   `tfsdk:"backup"`
	Down     types.Bool   `tfsdk:"down"`
}

var siteLoadBalancingNodeType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"id":        types.StringType,
	"server_id": types.Int64Type,
	"weight":    types.Int64Type,
	"port":      types.Int64Type,
	"backup":    types.BoolType,
	"down":      types.BoolType,
}}

func (n siteLoadBalancingNode) validate() error {
	switch {
	case !n.ServerID.IsUnknown() && n.ServerID.ValueInt64() < 1:
		return fmt.Errorf("server_id must be a positive integer")
	case !n.Weight.IsUnknown() && n.Weight.ValueInt64() < 1:
		return fmt.Errorf("weight must be at least one")
	case !n.Port.IsNull() && !n.Port.IsUnknown() && (n.Port.ValueInt64() < 1 || n.Port.ValueInt64() > 65535):
		return fmt.Errorf("port must be between 1 and 65535")
	}
	return nil
}

func (n siteLoadBalancingNode) body() map[string]any {
	body := map[string]any{"server_id": n.ServerID.ValueInt64(), "weight": n.Weight.ValueInt64()}
	if !n.Port.IsNull() && !n.Port.IsUnknown() {
		body["port"] = n.Port.ValueInt64()
	}
	if !n.Backup.IsNull() && !n.Backup.IsUnknown() {
		body["backup"] = n.Backup.ValueBool()
	}
	if !n.Down.IsNull() && !n.Down.IsUnknown() {
		body["down"] = n.Down.ValueBool()
	}
	return body
}

func plannedBalancingNodes(ctx context.Context, value types.List) ([]siteLoadBalancingNode, error) {
	if value.IsNull() || value.IsUnknown() {
		return nil, nil
	}
	if len(value.Elements()) == 0 {
		return nil, fmt.Errorf("balancing must contain at least one node")
	}
	nodes := make([]siteLoadBalancingNode, 0, len(value.Elements()))
	for index, raw := range value.Elements() {
		if raw.IsUnknown() {
			continue
		}
		var node siteLoadBalancingNode
		if raw.IsNull() || raw.(types.Object).As(ctx, &node, basetypes.ObjectAsOptions{}).HasError() {
			return nil, fmt.Errorf("balancing[%d] must be a node object", index)
		}
		if err := node.validate(); err != nil {
			return nil, fmt.Errorf("balancing[%d]: %w", index, err)
		}
		nodes = append(nodes, node)
	}
	return nodes, nil
}

func readBalancingNodes(ctx context.Context, c *client.Client, endpoint string) ([]siteLoadBalancingNode, error) {
	return fetchBalancingNodes(ctx, c, endpoint, false)
}

// A PUT replaces the collection. Do not copy partial or ambiguous rows into
// a write, even if the caller only wants to change the balancing method.
func fetchBalancingNodes(ctx context.Context, c *client.Client, endpoint string, forWrite bool) ([]siteLoadBalancingNode, error) {
	rows, err := c.List(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	nodes := make([]siteLoadBalancingNode, 0, len(rows))
	ids := make(map[string]bool)
	endpoints := make(map[[2]int64]bool)
	for _, row := range rows {
		// The API leaves the type of server_id unspecified. Accept either
		// an integer or its JSON string representation without rounding.
		var a struct {
			ServerID json.Number `json:"server_id"`
			Weight   int64       `json:"weight"`
			Port     *int64      `json:"port"`
			Backup   *bool       `json:"backup"`
			Down     *bool       `json:"down"`
		}
		if err := row.Decode(&a); err != nil {
			return nil, err
		}
		id, err := a.ServerID.Int64()
		if err != nil {
			return nil, fmt.Errorf("invalid load-balancing server ID returned by Forge")
		}
		node := siteLoadBalancingNode{ID: types.StringValue(row.ID), ServerID: types.Int64Value(id), Weight: types.Int64Value(a.Weight), Port: types.Int64PointerValue(a.Port), Backup: types.BoolValue(a.Backup != nil && *a.Backup), Down: types.BoolValue(a.Down != nil && *a.Down)}
		if err := node.validate(); err != nil {
			return nil, fmt.Errorf("invalid load-balancing node from Forge: %w", err)
		}
		if forWrite {
			if strings.TrimSpace(row.ID) == "" || a.Port == nil || a.Backup == nil || a.Down == nil ||
				(row.Type != "" && row.Type != "loadBalancingNodes" && row.Type != "load-balancing-nodes") {
				return nil, fmt.Errorf("incomplete or unexpected load-balancing node from Forge")
			}
			key := [2]int64{id, *a.Port}
			if ids[row.ID] || endpoints[key] {
				return nil, fmt.Errorf("duplicate load-balancing node ID or server and port from Forge")
			}
			ids[row.ID], endpoints[key] = true, true
		}
		nodes = append(nodes, node)
	}
	return nodes, nil
}

// Forge can return nodes in database order. Match by server and optional
// port to preserve the configured order, keeping new or removed nodes visible.
func alignBalancingNodes(actual, want []siteLoadBalancingNode) bool {
	matches := len(actual) == len(want)
	for i, n := range want {
		if i >= len(actual) {
			return false
		}
		found := false
		for j := i; j < len(actual); j++ {
			if actual[j].ServerID.Equal(n.ServerID) && (n.Port.IsUnknown() || n.Port.IsNull() || n.Port.Equal(actual[j].Port)) {
				actual[i], actual[j] = actual[j], actual[i]
				found = true
				break
			}
		}
		matches = matches && found && actual[i].Weight.Equal(n.Weight) &&
			(n.Backup.IsUnknown() || n.Backup.IsNull() || n.Backup.Equal(actual[i].Backup)) &&
			(n.Down.IsUnknown() || n.Down.IsNull() || n.Down.Equal(actual[i].Down))
	}
	return matches
}
