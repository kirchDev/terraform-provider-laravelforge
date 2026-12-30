package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var (
	_ datasource.DataSource              = (*predefinedRoleDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*predefinedRoleDataSource)(nil)
)

// NewPredefinedRoleDataSource returns a new laravelforge_predefined_role data source.
func NewPredefinedRoleDataSource() datasource.DataSource {
	return &predefinedRoleDataSource{}
}

type predefinedRoleDataSource struct {
	client *client.Client
}

// predefinedRoleAttributes mirrors the JSON:API "attributes" of a predefined role.
type predefinedRoleAttributes struct {
	Name      string  `json:"name"`
	CreatedAt *string `json:"created_at"`
	UpdatedAt *string `json:"updated_at"`
}

type predefinedRoleDataSourceModel struct {
	ID            types.Int64  `tfsdk:"id"`
	Name          types.String `tfsdk:"name"`
	Permissions   types.Set    `tfsdk:"permissions"`
	PermissionIDs types.Set    `tfsdk:"permission_ids"`
	CreatedAt     types.String `tfsdk:"created_at"`
	UpdatedAt     types.String `tfsdk:"updated_at"`
}

func (d *predefinedRoleDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_predefined_role"
}

func (d *predefinedRoleDataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Fetches a single built-in predefined role from the global Forge catalog by ID.",
		Attributes: map[string]schema.Attribute{
			"id":             schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "Numeric ID of the predefined role.", Required: true},
			"name":           schema.StringAttribute{MarkdownDescription: "Predefined role name.", Computed: true},
			"permissions":    schema.SetAttribute{MarkdownDescription: "Names of the permissions linked to this role, when available.", ElementType: types.StringType, Computed: true},
			"permission_ids": schema.SetAttribute{MarkdownDescription: "JSON:API IDs of the linked permissions, when available.", ElementType: types.StringType, Computed: true},
			"created_at":     schema.StringAttribute{MarkdownDescription: "Creation timestamp.", Computed: true},
			"updated_at":     schema.StringAttribute{MarkdownDescription: "Last-update timestamp.", Computed: true},
		},
	}
	describeDataSourceAccess(ctx, d, resp)
}

func (d *predefinedRoleDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Data Source Configure Type", fmt.Sprintf("Expected *client.Client, got: %T.", req.ProviderData))
		return
	}
	d.client = c
}

func (d *predefinedRoleDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data predefinedRoleDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Global catalog: predefined roles are not org-scoped.
	path := fmt.Sprintf("/api/predefined-roles/%d", data.ID.ValueInt64())
	role, err := d.client.GetResource(ctx, path)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read Forge predefined role", err.Error())
		return
	}
	if id, err := orgNumericID(role.ID); err != nil || id != data.ID.ValueInt64() {
		resp.Diagnostics.AddError("Unexpected predefined role", "Forge returned a different role identifier.")
		return
	}
	var a predefinedRoleAttributes
	if err := role.Decode(&a); err != nil {
		resp.Diagnostics.AddError("Unable to read Forge predefined role", err.Error())
		return
	}

	role, err = orgWithRelationship(ctx, d.client, "/api/predefined-roles", role, "permissions")
	if err != nil {
		resp.Diagnostics.AddError("Unable to read predefined role links", err.Error())
		return
	}
	ids, err := orgRelationshipIDs(role, "permissions")
	if err != nil {
		resp.Diagnostics.AddError("Unable to read predefined role links", err.Error())
		return
	}
	data.PermissionIDs, err = orgStringSet(ctx, ids)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read predefined role permission IDs", err.Error())
		return
	}
	data.Permissions, err = d.permissionNames(ctx, role, ids)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read predefined role permissions", err.Error())
		return
	}
	data.Name = types.StringValue(a.Name)
	data.CreatedAt = types.StringPointerValue(a.CreatedAt)
	data.UpdatedAt = types.StringPointerValue(a.UpdatedAt)

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

// A compound document may include unrelated permissions. Resolve only the IDs
// linked to this role. For identifier-only responses, read the catalog once.
func (d *predefinedRoleDataSource) permissionNames(ctx context.Context, role client.RawResource, ids []string) (types.Set, error) {
	if ids == nil {
		return types.SetNull(types.StringType), nil
	}
	byID := make(map[string]client.RawResource)
	for _, item := range role.Included {
		if item.Type == "permissions" && len(item.Attributes) > 0 {
			byID[item.ID] = item
		}
	}
	for _, id := range ids {
		if _, ok := byID[id]; ok {
			continue
		}
		catalog, err := d.client.List(ctx, "/api/permissions")
		if optionalRelationshipError(err) {
			return types.SetNull(types.StringType), nil
		}
		if err != nil {
			return types.SetNull(types.StringType), err
		}
		for _, item := range catalog {
			byID[item.ID] = item
		}
		break
	}
	permissions := make([]client.RawResource, 0, len(ids))
	for _, id := range ids {
		item, ok := byID[id]
		if !ok {
			// The permission catalog may be narrower than the role index.
			return types.SetNull(types.StringType), nil
		}
		permissions = append(permissions, item)
	}
	return orgPermissionNames(ctx, permissions)
}
