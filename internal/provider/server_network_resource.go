package provider

import (
	"context"
	"fmt"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

// laravelforge_server_network manages a server's network/firewall membership:
// the set of other server IDs that this server can reach over the private
// network. It is a singleton per server — identity is the parent ids
// (organization + server_id), there is no own id.
//
//   - Read  : GET  .../servers/{server}/network -> JSON:API collection of the
//     ServerResource members; we extract each member's numeric attributes.id.
//   - Create/Update: PUT .../servers/{server}/network with a FLAT body
//     {"servers": [..ids..]} (202 Accepted, empty body — re-read for state).
//   - Delete: no destroy endpoint exists; we PUT an empty membership set so the
//     network is emptied when the resource is removed.

var (
	_ resource.ResourceWithValidateConfig = (*serverNetworkResource)(nil)
	_ resource.Resource                   = (*serverNetworkResource)(nil)
	_ resource.ResourceWithConfigure      = (*serverNetworkResource)(nil)
	_ resource.ResourceWithImportState    = (*serverNetworkResource)(nil)
)

// NewServerNetworkResource returns a new laravelforge_server_network resource.
func NewServerNetworkResource() resource.Resource {
	return &serverNetworkResource{}
}

type serverNetworkResource struct {
	client *client.Client
}

// serverNetworkMemberAttributes mirrors the subset of a member ServerResource's
// JSON:API "attributes" we care about: its numeric id.
type serverNetworkMemberAttributes struct {
	ID int64 `json:"id"`
}

type serverNetworkResourceModel struct {
	Organization types.String `tfsdk:"organization"`
	ServerID     types.Int64  `tfsdk:"server_id"`
	Servers      types.Set    `tfsdk:"servers"`
}

func (r *serverNetworkResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server_network"
}

func (r *serverNetworkResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages the complete private network membership of a Forge server. An empty set or a destroy clears this server's membership. Import as `organization/server_id`.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Validators:          segmentValidators(),
				MarkdownDescription: "Organization slug.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"server_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "ID of the server whose network membership is managed.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"servers": schema.SetAttribute{
				MarkdownDescription: "Set of server IDs that should be in this server's network.",
				ElementType:         types.Int64Type,
				Required:            true,
			},
		},
	}
}

func (r *serverNetworkResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config serverNetworkResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if !resp.Diagnostics.HasError() {
		validateServerAssignmentIDs("servers", config.Servers, &resp.Diagnostics)
	}
}

func (r *serverNetworkResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Resource Configure Type", fmt.Sprintf("Expected *client.Client, got: %T.", req.ProviderData))
		return
	}
	r.client = c
}

func (r *serverNetworkResource) networkPath(m *serverNetworkResourceModel) string {
	return fmt.Sprintf("/api/orgs/%s/servers/%d/network", url.PathEscape(m.Organization.ValueString()), m.ServerID.ValueInt64())
}

// writeMembership PUTs the desired set of member server IDs (flat body).
func (r *serverNetworkResource) writeMembership(ctx context.Context, m *serverNetworkResourceModel, ids []int64) error {
	body := map[string]any{"servers": ids}
	if _, err := r.client.Write(ctx, "PUT", r.networkPath(m), body, nil); err != nil {
		return err
	}
	expected, diags := types.SetValueFrom(ctx, types.Int64Type, ids)
	if diags.HasError() {
		return fmt.Errorf("invalid desired network membership")
	}
	return r.client.WaitFor(ctx, func() (bool, error) {
		if err := r.readInto(ctx, m); err != nil {
			return false, err
		}
		return expected.Equal(m.Servers), nil
	})
}

func (r *serverNetworkResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan serverNetworkResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ids, diags := serverNetworkSetToIDs(ctx, plan.Servers)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.writeMembership(ctx, &plan, ids); err != nil {
		resp.Diagnostics.AddError("Unable to set Forge server network", err.Error())
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *serverNetworkResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state serverNetworkResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.readInto(ctx, &state); err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Forge server network", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *serverNetworkResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan serverNetworkResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ids, diags := serverNetworkSetToIDs(ctx, plan.Servers)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.writeMembership(ctx, &plan, ids); err != nil {
		resp.Diagnostics.AddError("Unable to update Forge server network", err.Error())
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete empties the network. There is no destroy endpoint for this singleton;
// PUT-ing an empty membership set is the closest equivalent to removal.
func (r *serverNetworkResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state serverNetworkResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.writeMembership(ctx, &state, []int64{}); err != nil && !client.NotFound(err) {
		resp.Diagnostics.AddError("Unable to clear Forge server network", err.Error())
	}
}

// ImportState accepts "organization/server_id".
func (r *serverNetworkResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "server_id")
}

// readInto GETs the network membership collection for m and fills m.Servers
// with the member server IDs.
func (r *serverNetworkResource) readInto(ctx context.Context, m *serverNetworkResourceModel) error {
	members, err := readServerNetworkMembers(ctx, r.client, r.networkPath(m))
	if err != nil {
		return err
	}
	m.Servers = members
	return nil
}

// Network responses contain ServerResource objects. Accept either form of
// the identifier and fail closed on mismatches instead of dropping a member.
func readServerNetworkMembers(ctx context.Context, c *client.Client, endpoint string) (types.Set, error) {
	members, err := c.List(ctx, endpoint)
	if err != nil {
		return types.SetNull(types.Int64Type), err
	}
	seen := make(map[int64]bool, len(members))
	ids := make([]int64, 0, len(members))
	for _, raw := range members {
		var a serverNetworkMemberAttributes
		if err := raw.Decode(&a); err != nil {
			return types.SetNull(types.Int64Type), err
		}
		if raw.ID != "" {
			id, err := orgNumericID(raw.ID)
			if err != nil || (a.ID != 0 && a.ID != id) {
				return types.SetNull(types.Int64Type), fmt.Errorf("invalid or conflicting server network member IDs")
			}
			a.ID = id
		}
		if a.ID <= 0 {
			return types.SetNull(types.Int64Type), fmt.Errorf("missing valid server network member ID")
		}
		if !seen[a.ID] {
			seen[a.ID] = true
			ids = append(ids, a.ID)
		}
	}
	set, diags := types.SetValueFrom(ctx, types.Int64Type, ids)
	if diags.HasError() {
		return types.SetNull(types.Int64Type), fmt.Errorf("invalid Forge network membership")
	}
	return set, nil
}

func serverNetworkSetToIDs(ctx context.Context, s types.Set) ([]int64, diag.Diagnostics) {
	var diags diag.Diagnostics
	if s.IsNull() || s.IsUnknown() {
		diags.AddAttributeError(path.Root("servers"), "Missing network membership", "Provide a known set of server IDs. Use an empty set to remove all members.")
		return nil, diags
	}
	ids := make([]int64, 0, len(s.Elements()))
	diags.Append(s.ElementsAs(ctx, &ids, false)...)
	for _, id := range ids {
		if id <= 0 {
			diags.AddAttributeError(path.Root("servers"), "Invalid network member", "Server IDs must be positive integers.")
			break
		}
	}
	return ids, diags
}
