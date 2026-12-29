package provider

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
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
	_ resource.ResourceWithConfigure      = (*serverPHPSettingsResource)(nil)
	_ resource.ResourceWithImportState    = (*serverPHPSettingsResource)(nil)
	_ resource.ResourceWithValidateConfig = (*serverPHPSettingsResource)(nil)
)

// Forge uses the same UpdatePhpSettingsRequest for both settings endpoints.
// Each GET returns just its own setting. Keep the two existing addresses and
// their original required/optional behavior, and manage extra fields by opt-in.
type serverPHPSettingsResource struct {
	client  *client.Client
	primary string
}

type serverPHPSettings struct {
	Organization     types.String `tfsdk:"organization"`
	ServerID         types.Int64  `tfsdk:"server_id"`
	MaxExecutionTime types.Int64  `tfsdk:"max_execution_time"`
	MaxUploadSize    types.Int64  `tfsdk:"max_upload_size"`
	MemoryLimit      types.Int64  `tfsdk:"memory_limit"`
	Opcache          types.Bool   `tfsdk:"opcache"`
}

func (r *serverPHPSettingsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server_php_" + r.primary
}

func (r *serverPHPSettingsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	execution := r.primary == "max_execution_time"
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages PHP `" + r.primary + "` and optionally other server-wide PHP settings. Manage each setting in only one resource. Removing an optional input stops managing it and leaves the server value in place. Import as `organization/server_id`. Only `" + r.primary + "` can be recovered on import.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Validators:          segmentValidators(),
				MarkdownDescription: "Organization slug.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"server_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "ID of the server.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"max_execution_time": schema.Int64Attribute{
				MarkdownDescription: "Maximum PHP execution time in seconds, at least zero.",
				Required:            execution, Optional: !execution,
			},
			"max_upload_size": schema.Int64Attribute{
				MarkdownDescription: "Maximum PHP upload size in megabytes, at least zero.",
				Optional:            true, Computed: !execution,
			},
			"memory_limit": schema.Int64Attribute{
				MarkdownDescription: "PHP memory limit in megabytes, at least 125. Forge has no read endpoint for this value. State records the last configured value and cannot detect external changes.",
				Optional:            true,
			},
			"opcache": schema.BoolAttribute{
				MarkdownDescription: "Enable or disable PHP OPcache. Omit when using `laravelforge_server_php_opcache` on this server.",
				Optional:            true,
			},
		},
	}
}

func (r *serverPHPSettingsResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config serverPHPSettings
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	for _, field := range []struct {
		name    string
		value   types.Int64
		minimum int64
	}{
		{"max_execution_time", config.MaxExecutionTime, 0},
		{"max_upload_size", config.MaxUploadSize, 0},
		{"memory_limit", config.MemoryLimit, 125},
	} {
		if configured(field.value) && field.value.ValueInt64() < field.minimum {
			resp.Diagnostics.AddAttributeError(path.Root(field.name), "Invalid PHP setting", fmt.Sprintf("%s must be at least %d.", field.name, field.minimum))
		}
	}
}

func (r *serverPHPSettingsResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Resource Configure Type", fmt.Sprintf("Expected *client.Client, got %T.", req.ProviderData))
		return
	}
	r.client = c
}

func (m serverPHPSettings) endpoint(setting string) string {
	return fmt.Sprintf("/api/orgs/%s/servers/%d/php/%s", url.PathEscape(m.Organization.ValueString()), m.ServerID.ValueInt64(), strings.ReplaceAll(setting, "_", "-"))
}

func (m serverPHPSettings) fields() map[string]attr.Value {
	return map[string]attr.Value{
		"max_upload_size":    m.MaxUploadSize,
		"max_execution_time": m.MaxExecutionTime,
		"memory_limit":       m.MemoryLimit,
		"opcache":            m.Opcache,
	}
}

func (r *serverPHPSettingsResource) readInto(ctx context.Context, m *serverPHPSettings) error {
	if r.primary == "max_execution_time" || configured(m.MaxExecutionTime) {
		var a serverPHPMaxExecutionTimeAttributes
		if _, err := r.client.Get(ctx, m.endpoint("max_execution_time"), &a); err != nil {
			return err
		}
		m.MaxExecutionTime = types.Int64PointerValue(a.MaxExecutionTime)
	}
	if r.primary == "max_upload_size" || configured(m.MaxUploadSize) {
		var a serverPHPMaxUploadSizeAttributes
		if _, err := r.client.Get(ctx, m.endpoint("max_upload_size"), &a); err != nil {
			return err
		}
		m.MaxUploadSize = types.Int64PointerValue(a.MaxUploadSize)
	}
	if configured(m.Opcache) {
		enabled, err := readServerPHPOpcache(ctx, r.client, m.endpoint("opcache"))
		if err != nil {
			return err
		}
		m.Opcache = enabled
	}
	return nil
}

func (r *serverPHPSettingsResource) write(ctx context.Context, config, previous serverPHPSettings, plan *serverPHPSettings) error {
	// Configuration determines ownership, but ignore_changes can make the
	// planned values differ from the arguments in configuration.
	want := plan.fields()
	for name, value := range config.fields() {
		if !configured(value) {
			delete(want, name)
		}
	}
	body, err := changedFields(want, previous.fields())
	if err != nil {
		return err
	}
	if len(body) > 0 {
		if _, err := r.client.Write(ctx, "PUT", plan.endpoint(r.primary), body, nil); err != nil {
			return err
		}
	}
	return r.client.WaitFor(ctx, func() (bool, error) {
		actual := *plan
		if err := r.readInto(ctx, &actual); err != nil {
			return false, err
		}
		for name, value := range actual.fields() {
			if _, changed := body[name]; changed && name != "memory_limit" && !value.Equal(want[name]) {
				return false, nil
			}
		}
		// Only the upload limit can require a computed result. Leave concurrent
		// changes to untouched settings for the next refresh.
		if !configured(plan.MaxUploadSize) {
			plan.MaxUploadSize = actual.MaxUploadSize
		}
		return true, nil
	})
}

func (r *serverPHPSettingsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var config, plan serverPHPSettings
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, config, serverPHPSettings{}, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to set Forge PHP settings", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *serverPHPSettingsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state serverPHPSettings
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.readInto(ctx, &state); err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Forge PHP settings", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *serverPHPSettingsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var config, previous, plan serverPHPSettings
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &previous)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, config, previous, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to update Forge PHP settings", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// These settings always belong to the server. Forgetting them leaves them intact.
func (r *serverPHPSettingsResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}

func (r *serverPHPSettingsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "server_id")
}
