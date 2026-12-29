package provider

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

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
	_ resource.ResourceWithConfigure      = (*redirectRuleOrderResource)(nil)
	_ resource.ResourceWithImportState    = (*redirectRuleOrderResource)(nil)
	_ resource.ResourceWithValidateConfig = (*redirectRuleOrderResource)(nil)
)

// NewRedirectRuleOrderResource returns the site-scoped evaluation order.
func NewRedirectRuleOrderResource() resource.Resource {
	return &redirectRuleOrderResource{}
}

type redirectRuleOrderResource struct {
	client *client.Client
}

type redirectRuleOrderModel struct {
	Organization types.String `tfsdk:"organization"`
	ServerID     types.Int64  `tfsdk:"server_id"`
	SiteID       types.Int64  `tfsdk:"site_id"`
	Redirects    types.List   `tfsdk:"redirects"`
}

func (m redirectRuleOrderModel) basePath() string {
	return siteWritePath(m.Organization, m.ServerID, m.SiteID) + "/redirect-rules"
}

func (r *redirectRuleOrderResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_redirect_rule_order"
}

func (r *redirectRuleOrderResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages the order in which Forge evaluates a site's redirect rules. Use one order resource per site and reference the rule IDs. Import with `organization/server_id/site_id` to adopt the current order. Destroying this resource leaves the rules and their order intact.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{Validators: segmentValidators(), MarkdownDescription: "Organization slug.", Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"server_id":    schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "ID of the hosting server.", Required: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()}},
			"site_id":      schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "ID of the site whose redirects are ordered.", Required: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()}},
			"redirects":    schema.ListAttribute{MarkdownDescription: "Distinct redirect rule IDs in evaluation order. Include all rules to manage the complete order. With a subset, only the relative order of those rules is tracked. Rules must be distinguishable by source, destination and type in the ordered Forge CSV export.", Required: true, ElementType: types.Int64Type},
		},
	}
}

func (r *redirectRuleOrderResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *redirectRuleOrderResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg redirectRuleOrderModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	validateSiteItemScope(&resp.Diagnostics, cfg.Organization, cfg.ServerID, cfg.SiteID)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(validateRedirectOrder(cfg.Redirects)...)
	}
}

func validateRedirectOrder(order types.List) diag.Diagnostics {
	var diags diag.Diagnostics
	if order.IsUnknown() {
		return diags
	}
	if len(order.Elements()) == 0 {
		diags.AddAttributeError(path.Root("redirects"), "Empty redirect order", "Specify at least one redirect rule ID.")
	}
	seen := make(map[int64]bool)
	for i, value := range order.Elements() {
		if value.IsUnknown() {
			continue
		}
		id := value.(types.Int64).ValueInt64()
		if id <= 0 || seen[id] {
			diags.AddAttributeError(path.Root("redirects").AtListIndex(i), "Invalid redirect rule ID", "Each redirect rule ID must be positive and appear only once.")
		}
		seen[id] = true
	}
	return diags
}

var errRedirectSiteGone = errors.New("site redirect rules not found")

// The list supplies stable IDs but has no position field or documented
// default sort. Forge explicitly guarantees order in its CSV export. Join
// the two by all exported fields and fail safely on ambiguous identities.
func (r *redirectRuleOrderResource) order(ctx context.Context, m redirectRuleOrderModel) ([]int64, error) {
	rows, err := r.client.List(ctx, m.basePath())
	if client.NotFound(err) {
		return nil, errRedirectSiteGone
	}
	if err != nil {
		return nil, err
	}
	selected := make(map[int64]bool)
	for _, id := range m.Redirects.Elements() {
		selected[id.(types.Int64).ValueInt64()] = true
	}
	include := func(id int64) bool { return m.Redirects.IsNull() || selected[id] }
	byRule := make(map[[3]string]int64, len(rows))
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		id, err := orgNumericID(row.ID)
		if err != nil {
			return nil, fmt.Errorf("invalid redirect rule ID returned by Forge")
		}
		var a redirectRuleAttributes
		if err := row.Decode(&a); err != nil {
			return nil, err
		}
		key := [3]string{a.From, a.To, a.Type}
		if previous, ok := byRule[key]; ok && (include(previous) || include(id)) {
			return nil, fmt.Errorf("redirect rules %d and %d cannot be distinguished in the Forge export", previous, id)
		}
		byRule[key] = id
		if include(id) {
			ids = append(ids, id)
		}
	}
	if len(ids) < 2 {
		return ids, nil
	}
	export, err := r.client.GetCSV(ctx, m.basePath()+"/export")
	if err != nil {
		// A missing export does not mean that the site or its rules are gone.
		return nil, fmt.Errorf("could not read the ordered Forge redirect export: %w", err)
	}
	reader := csv.NewReader(strings.NewReader(strings.TrimPrefix(export, "\uFEFF")))
	header, err := reader.Read()
	if err != nil || !slices.Equal(header, []string{"from", "to", "type"}) {
		return nil, fmt.Errorf("expected a from,to,type header in the Forge redirect export")
	}
	ordered := make([]int64, 0, len(ids))
	for {
		record, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("invalid row in the Forge redirect export")
		}
		key := [3]string(record)
		id, ok := byRule[key]
		if ok && include(id) {
			delete(byRule, key)
			ordered = append(ordered, id)
		}
	}
	if len(ordered) != len(ids) {
		return nil, fmt.Errorf("the Forge redirect list and ordered export disagree; refresh after pending changes finish")
	}
	return ordered, nil
}

func (r *redirectRuleOrderResource) apply(ctx context.Context, plan redirectRuleOrderModel) diag.Diagnostics {
	diags := validateRedirectOrder(plan.Redirects)
	var ids []int64
	diags.Append(plan.Redirects.ElementsAs(ctx, &ids, false)...)
	if diags.HasError() {
		return diags
	}
	_, err := r.client.Write(ctx, "PUT", plan.basePath()+"/reorder", map[string]any{"redirects": ids}, nil)
	if err != nil {
		diags.AddError("Unable to reorder Forge redirect rules", err.Error())
		return diags
	}
	// The API silently ignores IDs outside this site. Never record success
	// unless each selected rule actually appears in the requested order.
	err = r.client.WaitFor(ctx, func() (bool, error) {
		got, err := r.order(ctx, plan)
		if err != nil {
			return false, err
		}
		if len(got) != len(ids) {
			return false, fmt.Errorf("expected %d redirect rules but found %d on this site; verify that every ID belongs to this site", len(ids), len(got))
		}
		return slices.Equal(got, ids), nil
	})
	if err != nil {
		diags.AddError("Unable to confirm Forge redirect rule order", err.Error())
	}
	return diags
}

func (r *redirectRuleOrderResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan redirectRuleOrderModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(r.apply(ctx, plan)...)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	}
}

func (r *redirectRuleOrderResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state redirectRuleOrderModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	validateSiteItemScope(&resp.Diagnostics, state.Organization, state.ServerID, state.SiteID)
	if resp.Diagnostics.HasError() {
		return
	}
	ids, err := r.order(ctx, state)
	if errors.Is(err, errRedirectSiteGone) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Unable to read Forge redirect rule order", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("redirects"), ids)...)
}

func (r *redirectRuleOrderResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan redirectRuleOrderModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(r.apply(ctx, plan)...)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	}
}

func (r *redirectRuleOrderResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}

func (r *redirectRuleOrderResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "server_id", "site_id")
}
