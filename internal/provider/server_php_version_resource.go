package provider

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var (
	_ resource.ResourceWithValidateConfig = (*serverPHPVersionResource)(nil)
	_ resource.Resource                   = (*serverPHPVersionResource)(nil)
	_ resource.ResourceWithConfigure      = (*serverPHPVersionResource)(nil)
	_ resource.ResourceWithImportState    = (*serverPHPVersionResource)(nil)
)

// NewServerPhpVersionResource returns a new laravelforge_server_php_version resource.
func NewServerPhpVersionResource() resource.Resource {
	return &serverPHPVersionResource{}
}

type serverPHPVersionResource struct {
	client *client.Client
}

// serverPHPVersionAttributes mirrors the JSON:API "attributes" of an installed
// PHP version (read shape).
type serverPHPVersionAttributes struct {
	Version        string  `json:"version"`
	BinaryName     string  `json:"binary_name"`
	PatchVersion   *string `json:"patch_version"`
	PackageVersion *string `json:"package_version"`
	Status         string  `json:"status"`
	CreatedAt      string  `json:"created_at"`
	UpdatedAt      string  `json:"updated_at"`
}

type serverPHPVersionResourceModel struct {
	Organization   types.String `tfsdk:"organization"`
	ServerID       types.Int64  `tfsdk:"server_id"`
	ID             types.Int64  `tfsdk:"id"`
	Version        types.String `tfsdk:"version"`
	CLIDefault     types.Bool   `tfsdk:"cli_default"`
	SiteDefault    types.Bool   `tfsdk:"site_default"`
	BinaryName     types.String `tfsdk:"binary_name"`
	PatchVersion   types.String `tfsdk:"patch_version"`
	PackageVersion types.String `tfsdk:"package_version"`
	Status         types.String `tfsdk:"status"`
	CreatedAt      types.String `tfsdk:"created_at"`
	UpdatedAt      types.String `tfsdk:"updated_at"`
}

func (r *serverPHPVersionResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server_php_version"
}

func (r *serverPHPVersionResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Installs a PHP version on a Forge server. Import as `organization/server_id/php_version_id`. Use the separate CLI and site version resources to manage defaults continuously.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Validators:          segmentValidators(),
				MarkdownDescription: "Organization slug.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"server_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "ID of the server to install the PHP version on.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"version": schema.StringAttribute{
				MarkdownDescription: "Installation key such as `php86`. Dotted releases such as `8.6` are accepted. Changing the release reinstalls PHP.",
				Required:            true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIf(func(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
					resp.RequiresReplace = req.PlanValue.IsUnknown() || serverPHPDisplay(req.StateValue.ValueString()) != serverPHPDisplay(req.PlanValue.ValueString())
				}, "Changing the PHP release replaces the installation.", "Changing the PHP release replaces the installation.")},
			},
			"id": schema.Int64Attribute{
				MarkdownDescription: "Numeric ID of the installed PHP version.",
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"cli_default": schema.BoolAttribute{
				MarkdownDescription: "Make this the CLI default on installation or when enabled later. Disabling this flag does not choose another default.",
				Optional:            true,
			},
			"site_default": schema.BoolAttribute{
				MarkdownDescription: "Make this the default for new sites on installation or when enabled later. Disabling this flag does not choose another default.",
				Optional:            true,
			},

			"patch_version":   schema.StringAttribute{MarkdownDescription: "Installed patch release reported by the PHP binary, when available.", Computed: true},
			"package_version": schema.StringAttribute{MarkdownDescription: "Installed Debian package version including the package revision, when available.", Computed: true},
			"binary_name":     schema.StringAttribute{MarkdownDescription: "PHP binary name (e.g. `php8.6`).", Computed: true},
			"status":          schema.StringAttribute{MarkdownDescription: "Installation status.", Computed: true},
			"created_at":      schema.StringAttribute{MarkdownDescription: "Creation timestamp.", Computed: true},
			"updated_at":      schema.StringAttribute{MarkdownDescription: "Last update timestamp.", Computed: true},
		},
	}
}

func (r *serverPHPVersionResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	validateServerPHPVersion(ctx, req, resp, "version")
}

func (r *serverPHPVersionResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *serverPHPVersionResource) basePath(m *serverPHPVersionResourceModel) string {
	return fmt.Sprintf("/api/orgs/%s/servers/%d/php/versions", url.PathEscape(m.Organization.ValueString()), m.ServerID.ValueInt64())
}

func (r *serverPHPVersionResource) itemPath(m *serverPHPVersionResourceModel) string {
	return fmt.Sprintf("%s/%d", r.basePath(m), m.ID.ValueInt64())
}

func (r *serverPHPVersionResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan serverPHPVersionResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	key := serverPHPKey(plan.Version.ValueString())
	if !validServerPHPKey(key) {
		resp.Diagnostics.AddAttributeError(path.Root("version"), "Invalid PHP version", "Use a Forge PHP version key, for example php86.")
		return
	}
	body := map[string]any{"version": key}
	if !plan.CLIDefault.IsNull() && !plan.CLIDefault.IsUnknown() {
		body["cli_default"] = plan.CLIDefault.ValueBool()
	}
	if !plan.SiteDefault.IsNull() && !plan.SiteDefault.IsUnknown() {
		body["site_default"] = plan.SiteDefault.ValueBool()
	}

	idStr, err := r.client.CreateAndFind(ctx, r.basePath(&plan), body, func(item client.RawResource) (bool, error) {
		var a serverPHPVersionAttributes
		if err := item.Decode(&a); err != nil {
			return false, err
		}
		return serverPHPDisplay(a.Version) == serverPHPDisplay(key), nil
	})
	if err != nil {
		resp.Diagnostics.AddError("Unable to install Forge PHP version", err.Error())
		return
	}
	id, err := orgNumericID(idStr)
	if err != nil || id <= 0 {
		resp.Diagnostics.AddError("Unexpected PHP version ID", "Forge did not return a positive integer ID. Check Forge before retrying.")
		return
	}
	plan.ID = types.Int64Value(id)

	if err := waitForServerItem(ctx, r.client, &plan.Status, func() error { return r.readInto(ctx, &plan) }); err != nil {
		if retainAcceptedCreate(ctx, req, resp, plan.ID, plan.Status, err, "Verify the requested CLI and site defaults in Forge once installation finishes.") {
			return
		}
		preserveServerItem(ctx, resp, plan.Organization, plan.ServerID, plan.ID)
		resp.Diagnostics.AddError("Unable to read PHP version after install", err.Error())
		return
	}
	if err := r.confirmDefaults(ctx, nil, &plan); err != nil {
		// The installation already exists. Tainting it on a secondary read
		// failure would uninstall PHP from running applications on the next apply.
		resp.Diagnostics.AddWarning("Installed PHP, unable to confirm the requested default", err.Error()+". Verify the default in Forge or manage it with the dedicated CLI or site version resource.")
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *serverPHPVersionResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state serverPHPVersionResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := r.readInto(ctx, &state)
	if retainCheckedRead(ctx, req, resp, state.Version.ValueString() != "", state.Status, err) {
		return
	}
	if err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Forge PHP version", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// PUT on an installed version is a patch upgrade. Default changes belong
// to the dedicated endpoints and must never implicitly patch PHP.
func (r *serverPHPVersionResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var state, plan serverPHPVersionResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.confirmDefaults(ctx, &state, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to set Forge PHP default", err.Error())
		return
	}
	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to refresh Forge PHP version", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Installation accepts both flags in the initial POST. A subsequent change
// uses a separate asynchronous PUT. Confirm the selected release in either
// case without taking ongoing ownership of these server-wide defaults.
func (r *serverPHPVersionResource) confirmDefaults(ctx context.Context, prior, plan *serverPHPVersionResourceModel) error {
	installing := prior == nil
	if installing {
		prior = &serverPHPVersionResourceModel{}
	}
	root := serverPath(plan.Organization, plan.ServerID) + "/php/"
	version := plan.Version.ValueString()
	for _, field := range []struct {
		name          string
		before, after types.Bool
	}{
		{"cli-version", prior.CLIDefault, plan.CLIDefault},
		{"site-version", prior.SiteDefault, plan.SiteDefault},
	} {
		if !field.after.ValueBool() || field.before.ValueBool() {
			continue
		}
		endpoint := root + field.name
		if !installing {
			if err := setServerPHPDefault(ctx, r.client, endpoint, version); err != nil {
				return err
			}
		}
		if err := r.client.WaitFor(ctx, func() (bool, error) {
			var actual serverPHPVersionAttributes
			if _, err := r.client.Get(ctx, endpoint, &actual); err != nil {
				if client.NotFound(err) {
					return false, nil
				}
				return false, err
			}
			if actual.Version == "" {
				return false, fmt.Errorf("missing default version in Forge response")
			}
			if serverPHPDisplay(actual.Version) != serverPHPDisplay(version) {
				return false, nil
			}
			return serverItemReady(actual.Status)
		}); err != nil {
			return fmt.Errorf("confirming %s: %w", field.name, err)
		}
	}
	return nil
}

func (r *serverPHPVersionResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state serverPHPVersionResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteAndWait(ctx, r.itemPath(&state)); err != nil {
		resp.Diagnostics.AddError("Unable to uninstall Forge PHP version", err.Error())
	}
}

// ImportState accepts "organization/server_id/php_version_id".
func (r *serverPHPVersionResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "server_id", "id")
}

// readInto GETs the PHP version identified by m and fills the computed fields.
func (r *serverPHPVersionResource) readInto(ctx context.Context, m *serverPHPVersionResourceModel) error {
	var a serverPHPVersionAttributes
	if err := readNumericItem(ctx, r.client, r.itemPath(m), m.ID, &a, "phpVersions"); err != nil {
		return err
	}
	if a.Version == "" {
		m.Version = types.StringNull()
	} else if m.Version.IsNull() || serverPHPDisplay(m.Version.ValueString()) != serverPHPDisplay(a.Version) {
		m.Version = types.StringValue(serverPHPKey(a.Version))
	}
	m.BinaryName = types.StringValue(a.BinaryName)
	m.PatchVersion = types.StringPointerValue(a.PatchVersion)
	m.PackageVersion = types.StringPointerValue(a.PackageVersion)
	m.Status = types.StringValue(a.Status)
	m.CreatedAt = types.StringValue(a.CreatedAt)
	m.UpdatedAt = types.StringValue(a.UpdatedAt)
	return nil
}

// Forge accepts keys when installing, reports dotted versions on reads,
// and accepts dotted versions when changing the CLI or site default.
func serverPHPKey(value string) string {
	if strings.HasPrefix(value, "php") && strings.Contains(value, ".") {
		value = strings.TrimPrefix(value, "php")
	}
	if strings.HasPrefix(value, "php") {
		return value
	}
	if value == "5" || (len(value) == 3 && value[1] == '.') {
		return "php" + strings.ReplaceAll(value, ".", "")
	}
	return value
}

func validServerPHPKey(key string) bool {
	switch key {
	case "php5", "php56-old", "php56", "php70", "php71", "php72", "php73", "php74", "php80", "php81", "php82", "php83", "php84", "php85", "php86":
		return true
	}
	return false
}

func serverPHPDisplay(value string) string {
	key := serverPHPKey(value)
	if !validServerPHPKey(key) {
		return value
	}
	if key == "php5" {
		return "5"
	}
	return key[3:4] + "." + key[4:5]
}

func installedPHPID(id string) types.Int64 {
	parsed, err := orgNumericID(id)
	if err != nil || parsed <= 0 {
		return types.Int64Null()
	}
	return types.Int64Value(parsed)
}

func validateServerPHPVersion(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse, name string) {
	var version types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(name), &version)...)
	if resp.Diagnostics.HasError() || !configured(version) {
		return
	}
	key := serverPHPKey(version.ValueString())
	if !validServerPHPKey(key) || (name == "php_version" && key == "php5") {
		resp.Diagnostics.AddAttributeError(path.Root(name), "Unsupported PHP version", "Use a Forge release such as 8.6 or the corresponding installation key php86.")
	}
}

func setServerPHPDefault(ctx context.Context, c *client.Client, endpoint, version string) error {
	if !validServerPHPKey(serverPHPKey(version)) || serverPHPDisplay(version) == "5" {
		return fmt.Errorf("unsupported default PHP version, use 5.6, 7.0 to 7.4 or 8.0 to 8.6")
	}
	_, err := c.Write(ctx, "PUT", endpoint, map[string]string{"php_version": serverPHPDisplay(version)}, nil)
	return err
}
