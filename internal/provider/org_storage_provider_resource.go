package provider

import (
	"context"
	"fmt"
	"net/url"
	"strconv"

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

var (
	_ resource.Resource                   = (*orgStorageProviderResource)(nil)
	_ resource.ResourceWithValidateConfig = (*orgStorageProviderResource)(nil)
	_ resource.ResourceWithConfigure      = (*orgStorageProviderResource)(nil)
	_ resource.ResourceWithImportState    = (*orgStorageProviderResource)(nil)
)

// NewOrgStorageProviderResource returns a new laravelforge_org_storage_provider resource.
func NewOrgStorageProviderResource() resource.Resource {
	return &orgStorageProviderResource{}
}

type orgStorageProviderResource struct {
	client *client.Client
}

// orgStorageProviderAttributes mirrors the JSON:API "attributes" of a storage
// provider (read shape). Credentials (access_key/secret_key) are never returned.
type orgStorageProviderAttributes struct {
	Name         string  `json:"name"`
	Provider     string  `json:"provider"`
	ProviderName string  `json:"provider_name"`
	Region       *string `json:"region"`
	Bucket       *string `json:"bucket"`
	Directory    *string `json:"directory"`
	Endpoint     *string `json:"endpoint"`
	AssumeRole   *bool   `json:"assume_role"`
	InUse        bool    `json:"in_use"`
	CreatedAt    *string `json:"created_at"`
	UpdatedAt    *string `json:"updated_at"`
}

type orgStorageProviderResourceModel struct {
	Organization         types.String `tfsdk:"organization"`
	ID                   types.Int64  `tfsdk:"id"`
	Name                 types.String `tfsdk:"name"`
	CloudProvider        types.String `tfsdk:"cloud_provider"`
	ProviderName         types.String `tfsdk:"provider_name"`
	Region               types.String `tfsdk:"region"`
	Bucket               types.String `tfsdk:"bucket"`
	Directory            types.String `tfsdk:"directory"`
	Endpoint             types.String `tfsdk:"endpoint"`
	AccessKey            types.String `tfsdk:"access_key"`
	SecretKey            types.String `tfsdk:"secret_key"`
	AccessKeyWO          types.String `tfsdk:"access_key_wo"`
	SecretKeyWO          types.String `tfsdk:"secret_key_wo"`
	CredentialsWOVersion types.Int64  `tfsdk:"credentials_wo_version"`
	AssumeRole           types.Bool   `tfsdk:"assume_role"`
	InUse                types.Bool   `tfsdk:"in_use"`
	CreatedAt            types.String `tfsdk:"created_at"`
	UpdatedAt            types.String `tfsdk:"updated_at"`
}

func (r *orgStorageProviderResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_org_storage_provider"
}

func (r *orgStorageProviderResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a backup destination in a Forge organization. Import with `organization/id`. Configure a region for a built-in provider or an endpoint for custom S3-compatible storage. Use a key pair unless S3 uses an EC2 assumed role. Forge never returns the credentials. Configure both write-only keys and a positive revision to rotate them without storing them in state. Remove any backup configurations using this destination before deleting it.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Validators:          segmentValidators(),
				MarkdownDescription: "Organization slug.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"id": schema.Int64Attribute{
				MarkdownDescription: "Numeric ID of the storage provider.",
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Display name of the storage provider.",
				Required:            true,
			},
			"cloud_provider": schema.StringAttribute{
				MarkdownDescription: "Storage provider type (`s3`, `spaces`, `hetzner`, `ovh`, `scaleway`, `custom`).",
				Required:            true,
			},
			"provider_name": schema.StringAttribute{
				MarkdownDescription: "Human-readable provider name (e.g. `Amazon S3`).",
				Computed:            true,
			},
			"region": schema.StringAttribute{
				MarkdownDescription: "Storage region for a built-in provider.",
				Optional:            true,
				Computed:            true,
			},
			"bucket": schema.StringAttribute{
				MarkdownDescription: "Default bucket name. Omit to keep the current default or set to an empty string to clear it.",
				Optional:            true,
				Computed:            true,
			},
			"directory": schema.StringAttribute{
				MarkdownDescription: "Directory (path prefix) within the bucket. Omit to keep the current default or set to an empty string to clear it.",
				Optional:            true,
				Computed:            true,
			},
			"endpoint": schema.StringAttribute{
				MarkdownDescription: "Endpoint URL for a custom S3-compatible provider.",
				Optional:            true,
				Computed:            true,
			},
			"access_key": schema.StringAttribute{
				MarkdownDescription: "Access key. Sensitive but stored in state. Use `access_key_wo` to keep it out of state.",
				Optional:            true,
				Sensitive:           true,
			},
			"secret_key": schema.StringAttribute{
				MarkdownDescription: "Secret key. Sensitive but stored in state. Use `secret_key_wo` to keep it out of state.",
				Optional:            true,
				Sensitive:           true,
			},
			"access_key_wo": schema.StringAttribute{
				MarkdownDescription: "Write-only access key. Configure it with `secret_key_wo` and `credentials_wo_version` on clients supporting write-only arguments.",
				Optional:            true, Sensitive: true, WriteOnly: true,
			},
			"secret_key_wo": schema.StringAttribute{
				MarkdownDescription: "Write-only secret key. Configure it with `access_key_wo` and `credentials_wo_version` instead of state-backed credentials.",
				Optional:            true, Sensitive: true, WriteOnly: true,
			},
			"credentials_wo_version": schema.Int64Attribute{
				MarkdownDescription: "Positive revision for the write-only key pair. Increment it to send a new pair to Forge. A successful response acknowledges the request. The API cannot verify a key-only change on refresh.",
				Optional:            true,
			},
			"assume_role": schema.BoolAttribute{
				MarkdownDescription: "Whether to use an EC2 assumed IAM role instead of access/secret keys.",
				Optional:            true,
				Computed:            true,
			},
			"in_use": schema.BoolAttribute{
				MarkdownDescription: "Whether the storage provider is currently used by a backup configuration.",
				Computed:            true,
			},
			"created_at": schema.StringAttribute{MarkdownDescription: "Creation timestamp.", Computed: true},
			"updated_at": schema.StringAttribute{MarkdownDescription: "Last update timestamp.", Computed: true},
		},
	}
}

func (r *orgStorageProviderResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *orgStorageProviderResource) basePath(m *orgStorageProviderResourceModel) string {
	return fmt.Sprintf("/api/orgs/%s/storage-providers", url.PathEscape(m.Organization.ValueString()))
}

func (r *orgStorageProviderResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config orgStorageProviderResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	config.validate(&resp.Diagnostics, false, nil)
}

func (m orgStorageProviderResourceModel) validate(diags *diag.Diagnostics, applying bool, prior *orgStorageProviderResourceModel) {
	validateOrgName(m.Name, 255, diags)
	enumDiagnostic(diags, "cloud_provider", m.CloudProvider, "s3", "spaces", "hetzner", "ovh", "scaleway", "custom")
	if !m.Endpoint.IsNull() && !m.Endpoint.IsUnknown() {
		endpoint, err := url.Parse(m.Endpoint.ValueString())
		if err != nil || endpoint.Host == "" || (endpoint.Scheme != "https" && endpoint.Scheme != "http") || endpoint.User != nil {
			diags.AddAttributeError(path.Root("endpoint"), "Invalid storage endpoint", "Use an HTTP or HTTPS service URL without embedded credentials.")
		}
	}
	if m.AccessKey.IsUnknown() || m.SecretKey.IsUnknown() || m.AccessKeyWO.IsUnknown() || m.SecretKeyWO.IsUnknown() ||
		m.CredentialsWOVersion.IsUnknown() || prior != nil && prior.CredentialsWOVersion.IsUnknown() {
		if applying {
			diags.AddError("Unknown storage credentials", "Resolve the storage credentials and their revision before applying.")
		}
		return
	}
	if m.AccessKeyWO.IsNull() && m.SecretKeyWO.IsNull() && m.CredentialsWOVersion.IsNull() {
		return
	}
	if !m.AccessKey.IsNull() || !m.SecretKey.IsNull() {
		diags.AddError("Conflicting storage credentials", "Choose the write-only key pair or the state-backed access_key and secret_key.")
	}
	// A retained revision needs no write-only inputs in the update request.
	if prior != nil && m.CredentialsWOVersion.ValueInt64() > 0 && m.CredentialsWOVersion.Equal(prior.CredentialsWOVersion) {
		return
	}
	if m.AccessKeyWO.IsNull() || m.SecretKeyWO.IsNull() || m.CredentialsWOVersion.IsNull() ||
		m.CredentialsWOVersion.ValueInt64() <= 0 {
		diags.AddAttributeError(path.Root("credentials_wo_version"), "Invalid storage key revision", "Set access_key_wo, secret_key_wo, and a positive credentials_wo_version together.")
		return
	}
	if m.AccessKeyWO.ValueString() == "" || m.SecretKeyWO.ValueString() == "" {
		diags.AddError("Missing storage key", "Both write-only storage keys must be nonempty.")
	}
}

// Read write-only credentials from configuration. The planned values are null.
// A rename must not roll back credentials rotated elsewhere.
func (m orgStorageProviderResourceModel) body(prior *orgStorageProviderResourceModel) map[string]any {
	body := map[string]any{"name": m.Name.ValueString(), "provider": m.CloudProvider.ValueString()}
	for key, value := range map[string]types.String{
		"region": m.Region, "bucket": m.Bucket, "directory": m.Directory, "endpoint": m.Endpoint,
	} {
		if configured(value) {
			if (key == "bucket" || key == "directory") && value.ValueString() == "" {
				body[key] = nil
			} else {
				body[key] = value.ValueString()
			}
		}
	}
	role := m.AssumeRole
	if prior != nil && (role.IsNull() || role.IsUnknown()) && m.CloudProvider.Equal(prior.CloudProvider) {
		// Forge defaults the update flag to false. Preserve the observed
		// setting when editing an imported S3 destination.
		role = prior.AssumeRole
	}
	if !role.IsNull() && !role.IsUnknown() {
		body["assume_role"] = role.ValueBool()
		if prior != nil {
			// UpdateStorageConfigurationRequest also accepts this field.
			body["use_ec2_assumed_role"] = role.ValueBool()
		}
	}
	if !m.CredentialsWOVersion.IsNull() {
		if prior == nil || !m.CredentialsWOVersion.Equal(prior.CredentialsWOVersion) {
			body["access_key"] = m.AccessKeyWO.ValueString()
			body["secret_key"] = m.SecretKeyWO.ValueString()
		}
	} else if prior == nil || !m.AccessKey.Equal(prior.AccessKey) || !m.SecretKey.Equal(prior.SecretKey) {
		if !m.AccessKey.IsNull() && !m.AccessKey.IsUnknown() {
			body["access_key"] = m.AccessKey.ValueString()
		}
		if !m.SecretKey.IsNull() && !m.SecretKey.IsUnknown() {
			body["secret_key"] = m.SecretKey.ValueString()
		}
	}
	return body
}

func (r *orgStorageProviderResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var config orgStorageProviderResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	config.validate(&resp.Diagnostics, true, nil)
	if resp.Diagnostics.HasError() {
		return
	}
	body := config.body(nil)
	state := config
	state.AccessKeyWO, state.SecretKeyWO = types.StringNull(), types.StringNull()
	idStr, err := r.client.Write(ctx, "POST", r.basePath(&state), body, nil)
	if err != nil {
		resp.Diagnostics.AddError("Unable to create Forge storage provider", err.Error())
		return
	}
	id, err := orgNumericID(idStr)
	if err != nil {
		resp.Diagnostics.AddError("Unexpected storage provider ID", err.Error())
		return
	}
	state.ID = types.Int64Value(id)

	readErr := r.readInto(ctx, &state)
	if retainAcceptedCreate(ctx, req, resp, state.ID, types.StringNull(), readErr, "") {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	if readErr != nil {
		resp.Diagnostics.AddError("Unable to read storage provider after create", readErr.Error())
	}
}

func (r *orgStorageProviderResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state orgStorageProviderResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := r.readInto(ctx, &state)
	if retainPendingRead(ctx, req, resp, types.StringNull(), err) {
		return
	}
	if err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Forge storage provider", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *orgStorageProviderResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior orgStorageProviderResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.Organization.Equal(prior.Organization) || !plan.ID.Equal(prior.ID) {
		resp.Diagnostics.AddError("Storage provider identity changed", "An in-place update must target the storage provider in state.")
		return
	}
	// Optional computed values can include defaults observed at import. Use
	// configuration only to detect omissions, never to override the plan.
	want := plan
	for name, value := range map[string]*types.String{
		"region": &want.Region, "bucket": &want.Bucket, "directory": &want.Directory, "endpoint": &want.Endpoint,
	} {
		var raw types.String
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(name), &raw)...)
		if raw.IsNull() {
			*value = types.StringNull()
		}
	}
	if configured(plan.CredentialsWOVersion) && !plan.CredentialsWOVersion.Equal(prior.CredentialsWOVersion) {
		var config orgStorageProviderResourceModel
		resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
		if !config.Organization.Equal(plan.Organization) || !config.CredentialsWOVersion.Equal(plan.CredentialsWOVersion) {
			resp.Diagnostics.AddAttributeError(path.Root("credentials_wo_version"), "Storage key rotation does not match the plan", "The configured organization and credentials_wo_version must match the planned rotation.")
			return
		}
		want.AccessKeyWO, want.SecretKeyWO = config.AccessKeyWO, config.SecretKeyWO
	}
	want.validate(&resp.Diagnostics, true, &prior)
	if resp.Diagnostics.HasError() {
		return
	}
	body := want.body(&prior)
	// An imported IAM role is also part of the desired settings when the
	// update must repeat it to guard against Forge's default.
	if role, ok := body["assume_role"].(bool); ok {
		want.AssumeRole = types.BoolValue(role)
	}
	// Dropping only the local credential inputs does not revoke keys in Forge.
	if prior.matches(want) && body["access_key"] == nil && body["secret_key"] == nil {
		prior.AccessKey, prior.SecretKey = plan.AccessKey, plan.SecretKey
		prior.CredentialsWOVersion = plan.CredentialsWOVersion
		resp.Diagnostics.Append(resp.State.Set(ctx, &prior)...)
		return
	}
	plan.AccessKeyWO, plan.SecretKeyWO = types.StringNull(), types.StringNull()
	itemPath := fmt.Sprintf("%s/%d", r.basePath(&plan), plan.ID.ValueInt64())
	if _, err := r.client.Write(ctx, "PUT", itemPath, body, nil); err != nil {
		resp.Diagnostics.AddError("Unable to update Forge storage provider", err.Error())
		return
	}
	// Updates are asynchronous. Re-read the same ID until the planned
	// public fields are visible. Never re-send a write to check its status.
	if err := r.client.WaitFor(ctx, func() (bool, error) {
		observed := plan
		if err := r.readInto(ctx, &observed); err != nil {
			return false, err
		}
		if !observed.matches(want) {
			return false, nil
		}
		plan = observed
		return true, nil
	}); err != nil {
		resp.Diagnostics.AddError("Unable to confirm storage provider update", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *orgStorageProviderResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state orgStorageProviderResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	itemPath := fmt.Sprintf("%s/%d", r.basePath(&state), state.ID.ValueInt64())
	if err := r.client.DeleteAndWait(ctx, itemPath); err != nil {
		resp.Diagnostics.AddError("Unable to delete Forge storage provider", err.Error())
	}
}

// ImportState accepts "organization/id". Credentials are not importable.
func (r *orgStorageProviderResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "id")
}

// readInto GETs the storage provider identified by m and fills the
// computed/optional fields. Credentials are never returned, so access_key and
// secret_key are left untouched (preserving config/state values).
func (r *orgStorageProviderResource) readInto(ctx context.Context, m *orgStorageProviderResourceModel) error {
	itemPath := fmt.Sprintf("%s/%d", r.basePath(m), m.ID.ValueInt64())
	var a orgStorageProviderAttributes
	item, err := readTypedResource(ctx, r.client, itemPath, "storageProviders")
	if err != nil {
		return err
	}
	if item.ID != strconv.FormatInt(m.ID.ValueInt64(), 10) {
		return fmt.Errorf("unexpected storage provider ID in the Forge response")
	}
	if err := item.Decode(&a); err != nil {
		return err
	}
	if a.Name == "" || a.Provider == "" {
		return fmt.Errorf("missing storage provider name or provider in Forge response")
	}
	m.Name = types.StringValue(a.Name)
	m.CloudProvider = types.StringValue(a.Provider)
	m.ProviderName = types.StringValue(a.ProviderName)
	m.Region = types.StringPointerValue(a.Region)
	m.Bucket = storageDefaultString(m.Bucket, a.Bucket)
	m.Directory = storageDefaultString(m.Directory, a.Directory)
	m.Endpoint = types.StringPointerValue(a.Endpoint)
	m.AssumeRole = types.BoolPointerValue(a.AssumeRole)
	m.InUse = types.BoolValue(a.InUse)
	m.CreatedAt = types.StringPointerValue(a.CreatedAt)
	m.UpdatedAt = types.StringPointerValue(a.UpdatedAt)
	return nil
}

// Forge represents cleared defaults as null. Keep the equivalent explicit
// empty configuration stable while exposing null on imports.
func storageDefaultString(current types.String, value *string) types.String {
	if value == nil && configured(current) && current.ValueString() == "" {
		return current
	}
	return types.StringPointerValue(value)
}

func (m orgStorageProviderResourceModel) matches(config orgStorageProviderResourceModel) bool {
	matchesString := func(want, got types.String) bool {
		return want.IsNull() || want.IsUnknown() || want.Equal(got)
	}
	return m.Name.Equal(config.Name) && m.CloudProvider.Equal(config.CloudProvider) &&
		matchesString(config.Region, m.Region) && matchesString(config.Bucket, m.Bucket) &&
		matchesString(config.Directory, m.Directory) && matchesString(config.Endpoint, m.Endpoint) &&
		(config.AssumeRole.IsNull() || config.AssumeRole.IsUnknown() || config.AssumeRole.Equal(m.AssumeRole))
}
