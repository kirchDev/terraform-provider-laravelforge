package provider

import (
	"context"
	"fmt"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

// --- CRUD resource. The redirect-rules API has no update endpoint, so every
// configurable attribute (from/to/type) is RequiresReplace and Update is never
// invoked by the framework. ---

var (
	_ resource.Resource                   = (*redirectRuleResource)(nil)
	_ resource.ResourceWithConfigure      = (*redirectRuleResource)(nil)
	_ resource.ResourceWithValidateConfig = (*redirectRuleResource)(nil)
	_ resource.ResourceWithImportState    = (*redirectRuleResource)(nil)
)

// NewRedirectRuleResource returns a new laravelforge_redirect_rule resource.
func NewRedirectRuleResource() resource.Resource {
	return &redirectRuleResource{}
}

type redirectRuleResource struct {
	client *client.Client
}

type redirectRuleResourceModel struct {
	Organization types.String `tfsdk:"organization"`
	ServerID     types.Int64  `tfsdk:"server_id"`
	SiteID       types.Int64  `tfsdk:"site_id"`
	ID           types.Int64  `tfsdk:"id"`
	From         types.String `tfsdk:"from"`
	To           types.String `tfsdk:"to"`
	Type         types.String `tfsdk:"type"`
	Status       types.String `tfsdk:"status"`
	CreatedAt    types.String `tfsdk:"created_at"`
	UpdatedAt    types.String `tfsdk:"updated_at"`
}

func (r *redirectRuleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_redirect_rule"
}

func (r *redirectRuleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a redirect rule on a Laravel Forge site. Redirect rules have no update endpoint, so any change to `from`, `to`, or `type` forces replacement. Manage evaluation order with `laravelforge_redirect_rule_order`. Import with `organization/server_id/site_id/id`.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Validators:          segmentValidators(),
				MarkdownDescription: "Organization slug.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"server_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "Numeric ID of the server the site belongs to.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"site_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "Numeric ID of the site to create the redirect rule on.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"id": schema.Int64Attribute{
				MarkdownDescription: "Numeric ID of the redirect rule.",
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"from": schema.StringAttribute{
				MarkdownDescription: "Source path or Nginx pattern, up to 1000 characters. Create-only.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"to": schema.StringAttribute{
				MarkdownDescription: "Destination, up to 1000 characters. Create-only.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"type": schema.StringAttribute{
				MarkdownDescription: "Redirect type (`redirect` or `permanent`). Create-only.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"status":     schema.StringAttribute{MarkdownDescription: "Provisioning status (`installing`, `installed`, or `removing`).", Computed: true},
			"created_at": schema.StringAttribute{MarkdownDescription: "Creation timestamp.", Computed: true},
			"updated_at": schema.StringAttribute{MarkdownDescription: "Last update timestamp.", Computed: true},
		},
	}
}

func (r *redirectRuleResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg redirectRuleResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	validateSiteItemScope(&resp.Diagnostics, cfg.Organization, cfg.ServerID, cfg.SiteID)
	if resp.Diagnostics.HasError() {
		return
	}
	for name, value := range map[string]types.String{"from": cfg.From, "to": cfg.To} {
		if !value.IsUnknown() && (value.ValueString() == "" || utf8.RuneCountInString(value.ValueString()) > 1000) {
			resp.Diagnostics.AddAttributeError(path.Root(name), "Invalid redirect path", "Specify between 1 and 1000 characters.")
		}
	}
	if !cfg.Type.IsUnknown() && cfg.Type.ValueString() != "permanent" && cfg.Type.ValueString() != "redirect" {
		resp.Diagnostics.AddAttributeError(path.Root("type"), "Invalid redirect type", "Use permanent (301) or redirect (302).")
	}
}

func (r *redirectRuleResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *redirectRuleResource) basePath(m *redirectRuleResourceModel) string {
	return siteWritePath(m.Organization, m.ServerID, m.SiteID) + "/redirect-rules"
}

func (r *redirectRuleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan redirectRuleResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := map[string]any{
		"from": plan.From.ValueString(),
		"to":   plan.To.ValueString(),
		"type": plan.Type.ValueString(),
	}

	// Forge can accept the request without returning the created rule.
	idStr, err := r.client.CreateAndFind(ctx, r.basePath(&plan), body, func(row client.RawResource) (bool, error) {
		var rule redirectRuleAttributes
		if err := row.Decode(&rule); err != nil {
			return false, err
		}
		return rule.From == plan.From.ValueString() && rule.To == plan.To.ValueString() && rule.Type == plan.Type.ValueString(), nil
	})
	if err != nil {
		resp.Diagnostics.AddError("Unable to create Forge redirect rule", err.Error())
		return
	}
	id, err := orgNumericID(idStr)
	if err != nil || id < 1 {
		resp.Diagnostics.AddError("Unexpected redirect rule ID", "Forge did not return a positive rule ID.")
		return
	}
	plan.ID = types.Int64Value(id)

	err = r.client.WaitFor(ctx, func() (bool, error) {
		if err := r.readInto(ctx, &plan); err != nil {
			if client.NotFound(err) {
				return false, nil
			}
			return false, err
		}
		return serverItemReady(plan.Status.ValueString())
	})
	if err != nil {
		if retainAcceptedCreate(ctx, req, resp, plan.ID, plan.Status, err, "") {
			return
		}
		plan.Status, plan.CreatedAt, plan.UpdatedAt = types.StringNull(), types.StringNull(), types.StringNull()
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		resp.Diagnostics.AddError("Unable to read redirect rule after create", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *redirectRuleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state redirectRuleResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	validateSiteItemScope(&resp.Diagnostics, state.Organization, state.ServerID, state.SiteID, state.ID)
	if resp.Diagnostics.HasError() {
		return
	}

	err := r.readInto(ctx, &state)
	if retainCheckedRead(ctx, req, resp, state.From.ValueString() != "" && state.To.ValueString() != "" && state.Type.ValueString() != "", state.Status, err) {
		return
	}
	if err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Forge redirect rule", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update is never invoked: the redirect-rules API has no update endpoint, so
// every configurable attribute is RequiresReplace. It re-reads to keep state
// consistent should the framework ever call it.
func (r *redirectRuleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan redirectRuleResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read redirect rule after update", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *redirectRuleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state redirectRuleResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	validateSiteItemScope(&resp.Diagnostics, state.Organization, state.ServerID, state.SiteID, state.ID)
	if resp.Diagnostics.HasError() {
		return
	}
	itemPath := fmt.Sprintf("%s/%d", r.basePath(&state), state.ID.ValueInt64())
	if err := r.client.DeleteAndWait(ctx, itemPath); err != nil {
		resp.Diagnostics.AddError("Unable to delete Forge redirect rule", err.Error())
	}
}

// ImportState accepts "organization/server_id/site_id/redirect_rule_id".
func (r *redirectRuleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "server_id", "site_id", "id")
}

// readInto GETs the redirect rule identified by m and fills computed fields.
// Single reads are site-scoped (per the resource's links.self), matching create
// and delete.
func (r *redirectRuleResource) readInto(ctx context.Context, m *redirectRuleResourceModel) error {
	itemPath := fmt.Sprintf("%s/%d", r.basePath(m), m.ID.ValueInt64())
	var a redirectRuleAttributes
	if err := readNumericItem(ctx, r.client, itemPath, m.ID, &a, "redirect-rules"); err != nil {
		return err
	}
	m.From = types.StringValue(a.From)
	m.To = types.StringValue(a.To)
	m.Type = types.StringValue(a.Type)
	m.Status = types.StringValue(a.Status)
	m.CreatedAt = types.StringValue(a.CreatedAt)
	m.UpdatedAt = types.StringValue(a.UpdatedAt)
	return nil
}
