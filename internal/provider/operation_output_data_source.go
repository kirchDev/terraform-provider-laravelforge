package provider

import (
	"context"
	"encoding/csv"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var _ datasource.DataSourceWithConfigure = (*operationOutputDataSource)(nil)

// Each definition selects a fixed GET route. Reading output never starts a
// command, deployment or any other one-off operation.
func NewSiteCommandOutputDataSource() datasource.DataSource {
	return &operationOutputDataSource{suffix: "site_command_output", description: "site command output", site: true, id: "command_id", route: "/commands/%d/output"}
}
func NewSiteDeploymentLogDataSource() datasource.DataSource {
	return &operationOutputDataSource{suffix: "site_deployment_log", description: "site deployment log", site: true, id: "deployment_id", route: "/deployments/%d/log"}
}
func NewServerEventOutputDataSource() datasource.DataSource {
	return &operationOutputDataSource{suffix: "server_event_output", description: "server event output", id: "event_id", route: "/events/%d/output"}
}
func NewRedirectRulesExportDataSource() datasource.DataSource {
	return &operationOutputDataSource{suffix: "redirect_rules_export", description: "site redirect rules as CSV", site: true, route: "/redirect-rules/export", csv: true}
}

type operationOutputDataSource struct {
	client                         *client.Client
	suffix, description, id, route string
	site, csv                      bool
}

func (d *operationOutputDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + d.suffix
}

func (d *operationOutputDataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := map[string]schema.Attribute{
		"organization": schema.StringAttribute{Validators: segmentValidators(), Required: true, MarkdownDescription: "Organization slug."},
		"server_id":    schema.Int64Attribute{Validators: positiveIDValidators(), Required: true, MarkdownDescription: "Server ID."},
	}
	if d.site {
		attrs["site_id"] = schema.Int64Attribute{Validators: positiveIDValidators(), Required: true, MarkdownDescription: "Site ID."}
	}
	if d.id != "" {
		attrs[d.id] = schema.Int64Attribute{Validators: positiveIDValidators(), Required: true, MarkdownDescription: "Numeric ID of the " + strings.TrimSuffix(d.id, "_id") + "."}
	}
	if d.csv {
		attrs["csv"] = schema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "Original CSV including the from,to,type header."}
	} else {
		attrs["output"] = schema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "Output recorded by Forge."}
	}
	resp.Schema = schema.Schema{Attributes: attrs, MarkdownDescription: "Reads " + d.description + ". Output can contain secrets. Protect access to the state file."}
	describeDataSourceAccess(ctx, d, resp)
}

func (d *operationOutputDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected data source client", fmt.Sprintf("Expected *client.Client, got %T.", req.ProviderData))
		return
	}
	d.client = c
}

func (d *operationOutputDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var org types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("organization"), &org)...)
	id := func(key string) types.Int64 {
		var v types.Int64
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(key), &v)...)
		if v.ValueInt64() < 1 {
			resp.Diagnostics.AddAttributeError(path.Root(key), "Invalid ID", "Use a positive Forge identifier.")
		}
		return v
	}
	server := id("server_id")
	endpoint := serverPath(org, server)
	if d.site {
		endpoint = siteWritePath(org, server, id("site_id"))
	}
	if d.id != "" {
		endpoint += fmt.Sprintf(d.route, id(d.id).ValueInt64())
	} else {
		endpoint += d.route
	}
	if resp.Diagnostics.HasError() {
		return
	}

	resp.State.Raw = req.Config.Raw
	if d.csv {
		raw, err := d.client.GetCSV(ctx, endpoint)
		if err != nil {
			resp.Diagnostics.AddError("Unable to export Forge redirect rules", err.Error())
			return
		}
		reader := csv.NewReader(strings.NewReader(strings.TrimPrefix(raw, "\uFEFF")))
		records, err := reader.ReadAll()
		if err != nil || len(records) == 0 || !slices.Equal(records[0], []string{"from", "to", "type"}) {
			resp.Diagnostics.AddError("Unexpected Forge redirect export", "Expected CSV with a from,to,type header and three columns.")
			return
		}
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("csv"), raw)...)
		return
	}
	var fields struct {
		Output *string `json:"output"`
	}
	if _, err := d.client.Get(ctx, endpoint, &fields); err != nil {
		resp.Diagnostics.AddError("Unable to read Forge "+d.description, err.Error())
		return
	}
	if fields.Output == nil {
		resp.Diagnostics.AddError("Unexpected Forge "+d.description, "Forge omitted the output field.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("output"), types.StringValue(*fields.Output))...)
}
