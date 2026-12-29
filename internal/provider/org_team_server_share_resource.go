package provider

import (
	"context"
	"fmt"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

// --- Link resource: shares an existing server with a team. ---
//
// There is no PUT/PATCH for a share, so every writable input
// (organization, team_id, server_id) is RequiresReplace: a change tears the
// share down and re-creates it. Create POSTs the flat ShareServerRequest
// ({server_id}) to the team's servers index; Read GETs that same index and
// looks for the shared server by id; Delete unshares via
// .../servers/{server_id}.

var (
	_ resource.Resource                = (*orgTeamServerShareResource)(nil)
	_ resource.ResourceWithConfigure   = (*orgTeamServerShareResource)(nil)
	_ resource.ResourceWithImportState = (*orgTeamServerShareResource)(nil)
)

// NewOrgTeamServerShareResource returns a new laravelforge_org_team_server_share resource.
func NewOrgTeamServerShareResource() resource.Resource {
	return &orgTeamServerShareResource{}
}

type orgTeamServerShareResource struct {
	client *client.Client
}

// orgTeamServerShareAttributes mirrors the scalar JSON:API "attributes" of the
// ServerResource returned by the share/index endpoints.
type orgTeamServerShareAttributes struct {
	ID               int64   `json:"id"`
	CredentialID     *int64  `json:"credential_id"`
	Name             string  `json:"name"`
	Slug             string  `json:"slug"`
	Type             string  `json:"type"`
	UbuntuVersion    *string `json:"ubuntu_version"`
	SSHPort          int64   `json:"ssh_port"`
	Provider         string  `json:"provider"`
	Identifier       *string `json:"identifier"`
	Size             string  `json:"size"`
	Region           string  `json:"region"`
	PHPVersion       *string `json:"php_version"`
	PHPCLIVersion    *string `json:"php_cli_version"`
	OpcacheStatus    *string `json:"opcache_status"`
	DatabaseType     *string `json:"database_type"`
	DBStatus         *string `json:"db_status"`
	RedisStatus      *string `json:"redis_status"`
	IPAddress        *string `json:"ip_address"`
	PrivateIPAddress *string `json:"private_ip_address"`
	Revoked          bool    `json:"revoked"`
	CreatedAt        string  `json:"created_at"`
	UpdatedAt        string  `json:"updated_at"`
	ConnectionStatus *string `json:"connection_status"`
	Timezone         string  `json:"timezone"`
	LocalPublicKey   *string `json:"local_public_key"`
	IsReady          bool    `json:"is_ready"`
}

type orgTeamServerShareModel struct {
	Organization     types.String `tfsdk:"organization"`
	TeamID           types.Int64  `tfsdk:"team_id"`
	ServerID         types.Int64  `tfsdk:"server_id"`
	Name             types.String `tfsdk:"name"`
	Slug             types.String `tfsdk:"slug"`
	Type             types.String `tfsdk:"type"`
	CloudProvider    types.String `tfsdk:"cloud_provider"`
	Region           types.String `tfsdk:"region"`
	Size             types.String `tfsdk:"size"`
	IPAddress        types.String `tfsdk:"ip_address"`
	PrivateIPAddress types.String `tfsdk:"private_ip_address"`
	PHPVersion       types.String `tfsdk:"php_version"`
	IsReady          types.Bool   `tfsdk:"is_ready"`
	CreatedAt        types.String `tfsdk:"created_at"`
	CredentialID     types.Int64  `tfsdk:"credential_id"`
	UbuntuVersion    types.String `tfsdk:"ubuntu_version"`
	SSHPort          types.Int64  `tfsdk:"ssh_port"`
	Identifier       types.String `tfsdk:"identifier"`
	PHPCLIVersion    types.String `tfsdk:"php_cli_version"`
	OpcacheStatus    types.String `tfsdk:"opcache_status"`
	DatabaseType     types.String `tfsdk:"database_type"`
	DBStatus         types.String `tfsdk:"db_status"`
	RedisStatus      types.String `tfsdk:"redis_status"`
	Revoked          types.Bool   `tfsdk:"revoked"`
	UpdatedAt        types.String `tfsdk:"updated_at"`
	ConnectionStatus types.String `tfsdk:"connection_status"`
	Timezone         types.String `tfsdk:"timezone"`
	LocalPublicKey   types.String `tfsdk:"local_public_key"`
	TagIDs           types.Set    `tfsdk:"tag_ids"`
	PHPVersionIDs    types.Set    `tfsdk:"php_version_ids"`
}

func (r *orgTeamServerShareResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_org_team_server_share"
}

func (r *orgTeamServerShareResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Shares a server with a Forge team. Destroying the share revokes access and leaves the server in Forge. Import with `organization/team_id/server_id`.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Validators:          segmentValidators(),
				MarkdownDescription: "Organization slug.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"team_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "ID of the team to share the server with.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"server_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "ID of the server to share with the team.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"name":               schema.StringAttribute{MarkdownDescription: "Server name.", Computed: true},
			"slug":               schema.StringAttribute{MarkdownDescription: "Server slug.", Computed: true},
			"type":               schema.StringAttribute{MarkdownDescription: "Server type (e.g. `app`, `web`, `database`).", Computed: true},
			"cloud_provider":     schema.StringAttribute{MarkdownDescription: "Underlying server provider (Forge API `provider`; renamed because `provider` is reserved in HCL).", Computed: true},
			"region":             schema.StringAttribute{MarkdownDescription: "Region the server runs in.", Computed: true},
			"size":               schema.StringAttribute{MarkdownDescription: "Server size / plan.", Computed: true},
			"ip_address":         schema.StringAttribute{MarkdownDescription: "Public IP address.", Computed: true},
			"private_ip_address": schema.StringAttribute{MarkdownDescription: "Private IP address.", Computed: true},
			"php_version":        schema.StringAttribute{MarkdownDescription: "Installed PHP version.", Computed: true},
			"is_ready":           schema.BoolAttribute{MarkdownDescription: "Whether the server has finished provisioning.", Computed: true},
			"created_at":         schema.StringAttribute{MarkdownDescription: "Creation timestamp.", Computed: true},
			"credential_id":      schema.Int64Attribute{MarkdownDescription: "ID of the provisioning credential.", Computed: true},
			"ubuntu_version":     schema.StringAttribute{MarkdownDescription: "Installed Ubuntu version.", Computed: true},
			"ssh_port":           schema.Int64Attribute{MarkdownDescription: "SSH port.", Computed: true},
			"identifier":         schema.StringAttribute{MarkdownDescription: "Cloud provider server identifier.", Computed: true},
			"php_cli_version":    schema.StringAttribute{MarkdownDescription: "PHP version used by the command line.", Computed: true},
			"opcache_status":     schema.StringAttribute{MarkdownDescription: "Current OPcache status.", Computed: true},
			"database_type":      schema.StringAttribute{MarkdownDescription: "Database engine.", Computed: true},
			"db_status":          schema.StringAttribute{MarkdownDescription: "Database service status.", Computed: true},
			"redis_status":       schema.StringAttribute{MarkdownDescription: "Redis service status.", Computed: true},
			"revoked":            schema.BoolAttribute{MarkdownDescription: "Whether Forge access has been revoked.", Computed: true},
			"updated_at":         schema.StringAttribute{MarkdownDescription: "Last update timestamp.", Computed: true},
			"connection_status":  schema.StringAttribute{MarkdownDescription: "Forge connection status.", Computed: true},
			"timezone":           schema.StringAttribute{MarkdownDescription: "Server time zone.", Computed: true},
			"local_public_key":   schema.StringAttribute{MarkdownDescription: "Public SSH key of the server.", Computed: true},
			"tag_ids":            schema.SetAttribute{MarkdownDescription: "Tag IDs when Forge includes the relationship.", Computed: true, ElementType: types.StringType},
			"php_version_ids":    schema.SetAttribute{MarkdownDescription: "PHP version IDs when Forge includes the relationship.", Computed: true, ElementType: types.StringType},
		},
	}
}

func (r *orgTeamServerShareResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *orgTeamServerShareResource) indexPath(m *orgTeamServerShareModel) string {
	return fmt.Sprintf("/api/orgs/%s/teams/%d/servers", url.PathEscape(m.Organization.ValueString()), m.TeamID.ValueInt64())
}

func (r *orgTeamServerShareResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var state orgTeamServerShareModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := map[string]any{"server_id": state.ServerID.ValueInt64()}
	if _, err := r.client.Write(ctx, "POST", r.indexPath(&state), body, nil); err != nil {
		resp.Diagnostics.AddError("Unable to share Forge server with team", err.Error())
		return
	}
	readErr := waitForOrgTeamItem(ctx, r.client, func() error { return r.readInto(ctx, &state) })
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	if readErr != nil {
		resp.Diagnostics.AddError("Unable to read team server share after create", readErr.Error())
	}
}

func (r *orgTeamServerShareResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state orgTeamServerShareModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.readInto(ctx, &state); err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Forge team server share", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update is unreachable: every input is RequiresReplace and there is no update
// endpoint. It exists only to satisfy the resource.Resource interface.
func (r *orgTeamServerShareResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan orgTeamServerShareModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *orgTeamServerShareResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state orgTeamServerShareModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := deleteOrgTeamShare(ctx, r.client, r.indexPath(&state), state.ServerID.ValueInt64()); err != nil {
		resp.Diagnostics.AddError("Unable to unshare Forge server from team", err.Error())
	}
}

// ImportState accepts "organization/team_id/server_id".
func (r *orgTeamServerShareResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "team_id", "server_id")
}

func (r *orgTeamServerShareResource) readInto(ctx context.Context, m *orgTeamServerShareModel) error {
	share, err := readOrgTeamShare(ctx, r.client, m.Organization.ValueString(), m.TeamID.ValueInt64(), "servers", m.ServerID.ValueInt64())
	if err != nil {
		return err
	}
	share, err = withRelationships(ctx, r.client, "/api/orgs/"+url.PathEscape(m.Organization.ValueString())+"/servers?include=tags,phpVersions", share, "tags", "phpVersions")
	if err != nil {
		return err
	}
	var a orgTeamServerShareAttributes
	if err := share.Decode(&a); err != nil {
		return err
	}
	if a.ID != 0 && a.ID != m.ServerID.ValueInt64() {
		return fmt.Errorf("inconsistent server IDs in the Forge team share")
	}
	for name, dest := range map[string]*types.Set{"tags": &m.TagIDs, "phpVersions": &m.PHPVersionIDs} {
		ids, err := orgRelationshipIDs(share, name)
		if err != nil {
			return err
		}
		*dest, err = orgStringSet(ctx, ids)
		if err != nil {
			return err
		}
	}
	m.Name = types.StringValue(a.Name)
	m.Slug = types.StringValue(a.Slug)
	m.Type = types.StringValue(a.Type)
	m.CloudProvider = types.StringValue(a.Provider)
	m.Region = types.StringValue(a.Region)
	m.Size = types.StringValue(a.Size)
	m.IPAddress = types.StringPointerValue(a.IPAddress)
	m.PrivateIPAddress = types.StringPointerValue(a.PrivateIPAddress)
	m.PHPVersion = types.StringPointerValue(a.PHPVersion)
	m.IsReady = types.BoolValue(a.IsReady)
	m.CreatedAt = types.StringValue(a.CreatedAt)
	m.CredentialID = types.Int64PointerValue(a.CredentialID)
	m.UbuntuVersion = types.StringPointerValue(a.UbuntuVersion)
	m.SSHPort = types.Int64Value(a.SSHPort)
	m.Identifier = types.StringPointerValue(a.Identifier)
	m.PHPCLIVersion = types.StringPointerValue(a.PHPCLIVersion)
	m.OpcacheStatus = types.StringPointerValue(a.OpcacheStatus)
	m.DatabaseType = types.StringPointerValue(a.DatabaseType)
	m.DBStatus = types.StringPointerValue(a.DBStatus)
	m.RedisStatus = types.StringPointerValue(a.RedisStatus)
	m.Revoked = types.BoolValue(a.Revoked)
	m.UpdatedAt = types.StringValue(a.UpdatedAt)
	m.ConnectionStatus = types.StringPointerValue(a.ConnectionStatus)
	m.Timezone = types.StringValue(a.Timezone)
	m.LocalPublicKey = types.StringPointerValue(a.LocalPublicKey)
	return nil
}
