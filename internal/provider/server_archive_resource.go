package provider

import (
	"context"
	"fmt"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*serverArchiveResource)(nil)
	_ resource.ResourceWithImportState = (*serverArchiveResource)(nil)
)

// NewServerArchiveResource manages archive membership, not the underlying VPS.
func NewServerArchiveResource() resource.Resource { return &serverArchiveResource{} }

type serverArchiveResource struct{ client *client.Client }

type serverArchiveResourceModel struct {
	Organization types.String `tfsdk:"organization"`
	ServerID     types.Int64  `tfsdk:"server_id"`
}

func (r *serverArchiveResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server_archive"
}

func (r *serverArchiveResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Archives an existing server. Forge loses access while your provider keeps billing for the server. Laravel VPS cannot be archived. Destroying this resource unarchives the server. Before destroy, follow the [Forge reconnection procedure](https://laravel.com/forge/docs/servers/the-basics#unarchiving-servers) to install a regenerated public key. This resource never rotates keys. Import with organization/server_id.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{Validators: segmentValidators(), Required: true, MarkdownDescription: "Organization slug.", PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"server_id":    schema.Int64Attribute{Validators: positiveIDValidators(), Required: true, MarkdownDescription: "ID of the existing server to archive.", PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()}},
		},
	}
}

func (r *serverArchiveResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected resource client", fmt.Sprintf("Expected *client.Client, got %T.", req.ProviderData))
		return
	}
	r.client = c
}

func archivedServer(ctx context.Context, c *client.Client, org types.String, id types.Int64) (bool, error) {
	items, err := c.List(ctx, serversPath(org)+"/archives")
	if err != nil {
		return false, err
	}
	for _, item := range items {
		n, err := orgNumericID(item.ID)
		if err != nil {
			return false, err
		}
		if n == id.ValueInt64() {
			return true, nil
		}
	}
	return false, nil
}

func (r *serverArchiveResource) wait(ctx context.Context, m serverArchiveResourceModel, archived bool) error {
	return r.client.WaitFor(ctx, func() (bool, error) {
		found, err := archivedServer(ctx, r.client, m.Organization, m.ServerID)
		return found == archived, err
	})
}

func (r *serverArchiveResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan serverArchiveResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !validOrgSegment(plan.Organization.ValueString()) || plan.ServerID.ValueInt64() < 1 {
		resp.Diagnostics.AddError("Invalid archive membership", "Provide an organization slug and a positive server ID.")
		return
	}
	found, err := archivedServer(ctx, r.client, plan.Organization, plan.ServerID)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read Forge server archive", err.Error())
		return
	}
	if found {
		resp.Diagnostics.AddError("Server already archived", "Import the existing archive membership using organization/server_id.")
		return
	}
	if _, err := r.client.Write(ctx, http.MethodPost, serversPath(plan.Organization)+"/archives", map[string]any{"server_id": plan.ServerID.ValueInt64()}, nil); err != nil {
		resp.Diagnostics.AddError("Unable to archive Forge server", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if err := r.wait(ctx, plan, true); err != nil {
		resp.Diagnostics.AddError("Unable to confirm server archival", err.Error())
	}
}

func (r *serverArchiveResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state serverArchiveResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	present, err := archivedServer(ctx, r.client, state.Organization, state.ServerID)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read Forge server archive", err.Error())
		return
	}
	if !present {
		resp.State.RemoveResource(ctx)
	}
}

func (r *serverArchiveResource) Update(_ context.Context, _ resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.AddError("Archive membership cannot be updated", "Changing the organization or server ID requires replacing the membership.")
}

func (r *serverArchiveResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state serverArchiveResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	endpoint := fmt.Sprintf("%s/archives/%d", serversPath(state.Organization), state.ServerID.ValueInt64())
	if err := r.client.Delete(ctx, endpoint); err != nil {
		if !client.NotFound(err) {
			resp.Diagnostics.AddError("Unable to unarchive Forge server", "Confirm that Forge's regenerated key was installed before unarchiving. "+err.Error())
		}
		return
	}
	if err := r.wait(ctx, state, false); err != nil {
		resp.Diagnostics.AddError("Unable to confirm server reconnection", err.Error())
	}
}

func (r *serverArchiveResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "server_id")
}
