package provider

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
)

// A known list in the plan is authoritative even when Apply.Config is
// empty or disagrees with it. Core only applies ignore_changes during planning.
func (r *siteLoadBalancingResource) updateNodes(ctx context.Context, plan *siteLoadBalancingResourceModel, prior siteLoadBalancingResourceModel, cfg tfsdk.Config, resp *resource.UpdateResponse) error {
	if !plan.Organization.Equal(prior.Organization) || !plan.ServerID.Equal(prior.ServerID) ||
		!plan.SiteID.Equal(prior.SiteID) || !validOrgSegment(plan.Organization.ValueString()) ||
		plan.ServerID.ValueInt64() <= 0 || plan.SiteID.ValueInt64() <= 0 {
		return fmt.Errorf("load-balancer site identity does not match the prior state")
	}
	if plan.BalancerMethod.ValueString() == "" {
		return fmt.Errorf("set balancer_method before updating nodes or keepalive. Forge cannot read the existing method")
	}
	if !configured(plan.Balancing) {
		return r.put(ctx, plan)
	}
	wanted, err := plannedBalancingNodes(ctx, plan.Balancing)
	if err != nil {
		return err
	}
	if len(wanted) != len(plan.Balancing.Elements()) {
		return fmt.Errorf("all balancing nodes must be known before applying the configuration")
	}
	var previous []siteLoadBalancingNode
	if !configured(prior.Balancing) || prior.Balancing.ElementsAs(ctx, &previous, false).HasError() {
		return fmt.Errorf("cannot verify the prior load-balancing nodes. Run a fresh plan with refresh enabled")
	}
	if err := checkBalancingAssignments(ctx, cfg, previous, wanted); err != nil {
		return err
	}
	current, err := fetchBalancingNodes(ctx, r.client, r.singletonPath(plan), true)
	if err != nil {
		return err
	}
	// Normalize order, then compare all fields exactly. Alignment alone
	// treats omitted ports and flags as wildcards and ignores node IDs.
	unchanged := alignBalancingNodes(current, previous) && slices.Equal(current, previous)
	ordered := slices.Clone(current)
	matches := alignBalancingNodes(ordered, wanted)
	if !unchanged && (!matches || !exactBalancingTarget(ordered, wanted, previous)) {
		// Only the fresh node observation is confirmed. Leave the prior
		// method, keepalive and site identity untouched on a rejected plan.
		if len(current) > 0 {
			resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("balancing"), current)...)
			resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("node_count"), int64(len(current)))...)
		}
		return fmt.Errorf("load-balancing nodes changed since planning. No PUT was sent. " +
			"Run a fresh plan with refresh enabled and review the nodes in Forge before applying again")
	}
	if matches {
		if plan.BalancerMethod.Equal(prior.BalancerMethod) && plan.BalancerKeepaliveMaxConnections.Equal(prior.BalancerKeepaliveMaxConnections) {
			return plan.setNodes(ctx, ordered)
		}
		// The PUT also requires nodes on a settings-only update. Preserve
		// the complete observation, including unconfigured optional fields.
		for i := range wanted {
			wanted[i].Port, wanted[i].Backup, wanted[i].Down = ordered[i].Port, ordered[i].Backup, ordered[i].Down
		}
	}
	return r.writeNodes(ctx, plan, wanted)
}

// ignore_changes applies to list indices, not backend identities. If an
// endpoint moved, an ignored field could belong to the previous occupant.
// Consult the raw configuration only to detect this ambiguity, never to write it.
func checkBalancingAssignments(ctx context.Context, cfg tfsdk.Config, previous, wanted []siteLoadBalancingNode) error {
	for i, n := range wanted {
		if configured(n.ID) && !slices.ContainsFunc(previous, func(old siteLoadBalancingNode) bool {
			return n.ID.Equal(old.ID) && n.ServerID.Equal(old.ServerID) && n.Port.Equal(old.Port)
		}) {
			return fmt.Errorf("balancing[%d] refers to a different node than the prior state. Run a fresh plan with refresh enabled", i)
		}
		if i >= len(previous) {
			continue
		}
		old := previous[i]
		if n.ServerID.Equal(old.ServerID) && n.Port.Equal(old.Port) {
			continue
		}
		var raw siteLoadBalancingNode
		if cfg.GetAttribute(ctx, path.Root("balancing").AtListIndex(i), &raw).HasError() || !maps.Equal(n.body(), raw.body()) {
			return fmt.Errorf("cannot verify the backend identity for balancing[%d] while ignoring individual fields. "+
				"Specify the port, review ignore_changes and run a fresh plan before moving a node", i)
		}
	}
	return nil
}

// An out-of-band edit may already have reached the planned target. Require
// every writable field and the identity of each retained backend to match.
func exactBalancingTarget(ordered, wanted, previous []siteLoadBalancingNode) bool {
	for _, old := range previous {
		if !configured(old.Port) || !configured(old.Backup) || !configured(old.Down) {
			return false
		}
	}
	for i, n := range wanted {
		if !configured(n.Port) || !configured(n.Backup) || !configured(n.Down) ||
			configured(n.ID) && !n.ID.Equal(ordered[i].ID) {
			return false
		}
		for _, old := range previous {
			sameEndpoint := old.ServerID.Equal(n.ServerID) && old.Port.Equal(n.Port)
			if sameEndpoint != old.ID.Equal(ordered[i].ID) {
				return false
			}
		}
	}
	return true
}
