package provider

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var (
	_ datasource.DataSourceWithConfigure      = (*collectionDataSource)(nil)
	_ datasource.DataSourceWithValidateConfig = (*collectionDataSource)(nil)
)

// The generator maps each operation to one fixed route and an allowlist of
// selectors and query arguments. No route or URL can be supplied from HCL.
type collectionQuery struct {
	route, model, result                string
	selectors, filters, sorts, includes []string
	pageSize                            bool
}

type collectionDataSource struct {
	client *client.Client
	name   string
	query  collectionQuery
	model  collectionModel
}

func newCollectionDataSource(name string) datasource.DataSource {
	q := collectionQueries[name]
	return &collectionDataSource{name: name, query: q, model: collectionModels[q.model]}
}

func (d *collectionDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + d.name
}

func (d *collectionDataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := map[string]schema.Attribute{}
	q := d.query
	for _, key := range q.selectors {
		switch key {
		case "organization":
			attrs[key] = schema.StringAttribute{Validators: segmentValidators(), Required: true, MarkdownDescription: "Organization slug."}
		case "region":
			attrs[key] = schema.StringAttribute{Validators: segmentValidators(), Required: true, MarkdownDescription: "Cloud provider region identifier."}
		default:
			attrs[key] = schema.Int64Attribute{Validators: positiveIDValidators(), Required: true, MarkdownDescription: "Numeric ID of the " + collectionLabel(strings.TrimSuffix(key, "_id")) + "."}
		}
	}
	if q.pageSize {
		attrs["page_size"] = schema.Int64Attribute{Optional: true, MarkdownDescription: "Items requested per page. Forge defaults to 30. The provider follows every cursor."}
	}
	if len(q.filters) > 0 {
		attrs["filters"] = schema.MapAttribute{Optional: true, ElementType: types.StringType, MarkdownDescription: "Forge filters keyed by " + strings.Join(q.filters, ", ") + ". Values are URL-encoded."}
	}
	if len(q.sorts) > 0 {
		attrs["sort"] = schema.ListAttribute{Optional: true, ElementType: types.StringType, MarkdownDescription: "Ordered sort fields. Prefix a field with a minus sign to reverse it. Allowed values are " + strings.Join(q.sorts, ", ") + "."}
	}
	if len(q.includes) > 0 {
		attrs["include"] = schema.SetAttribute{Optional: true, ElementType: types.StringType, MarkdownDescription: "Relationships to expand. Choose from " + strings.Join(q.includes, ", ") + ". Relationship IDs remain available without expansion when Forge supplies them."}
	}
	if d.model.sensitive(q.includes) {
		attrs["include_sensitive"] = schema.BoolAttribute{Optional: true, MarkdownDescription: "Allow potentially sensitive operational fields in state, including those on expanded relationships. Defaults to false. Protect state access."}
	}
	attrs[q.result] = d.model.resultSchema(q.includes)
	description := "Lists " + collectionLabel(d.name) + " from `" + q.route + "`. Results preserve Forge order and include all pages. Resource IDs use their JSON:API string representation."
	if q.model == "ComposerCredentialResource" || q.model == "NpmCredentialResource" {
		description += " Credential passwords and tokens are excluded."
	}
	resp.Schema = schema.Schema{Attributes: attrs, MarkdownDescription: description}
	describeDataSourceAccess(ctx, d, resp)
}

func (d *collectionDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

type collectionRequest struct {
	endpoint  string
	include   []string
	sensitive bool
}

func (d *collectionDataSource) request(ctx context.Context, cfg tfsdk.Config, diags *diag.Diagnostics) collectionRequest {
	q := d.query
	result := collectionRequest{endpoint: q.route}
	read := func(key string, value any) { diags.Append(cfg.GetAttribute(ctx, path.Root(key), value)...) }
	for _, key := range q.selectors {
		var segment string
		switch key {
		case "organization", "region":
			var v types.String
			read(key, &v)
			if v.IsUnknown() {
				continue
			}
			segment = v.ValueString()
			if !validOrgSegment(segment) {
				diags.AddAttributeError(path.Root(key), "Invalid Forge path component", "Provide a nonempty identifier without path separators.")
				continue
			}
		default:
			var id types.Int64
			read(key, &id)
			if id.IsUnknown() {
				continue
			}
			if id.ValueInt64() < 1 {
				diags.AddAttributeError(path.Root(key), "Invalid Forge ID", "Provide a positive numeric ID.")
				continue
			}
			segment = strconv.FormatInt(id.ValueInt64(), 10)
		}
		result.endpoint = strings.ReplaceAll(result.endpoint, "{"+key+"}", url.PathEscape(segment))
	}
	args := url.Values{}
	if q.pageSize {
		var size types.Int64
		read("page_size", &size)
		if configured(size) {
			if size.ValueInt64() < 1 {
				diags.AddAttributeError(path.Root("page_size"), "Invalid page size", "Provide a positive number of items.")
			}
			args.Set("page[size]", strconv.FormatInt(size.ValueInt64(), 10))
		}
	}
	if len(q.filters) > 0 {
		var filters types.Map
		read("filters", &filters)
		for key, value := range filters.Elements() {
			if !slices.Contains(q.filters, key) || value.IsNull() {
				diags.AddAttributeError(path.Root("filters").AtMapKey(key), "Invalid Forge filter", "Use a non-null value for one of "+strings.Join(q.filters, ", ")+".")
				continue
			}
			if !value.IsUnknown() {
				args.Set("filter["+key+"]", value.(types.String).ValueString())
			}
		}
	}
	if len(q.sorts) > 0 {
		var sort types.List
		read("sort", &sort)
		values := queryOptions("sort", sort, q.sorts, diags)
		if len(values) > 0 {
			args.Set("sort", strings.Join(values, ","))
		}
	}
	if len(q.includes) > 0 {
		var include types.Set
		read("include", &include)
		result.include = queryOptions("include", include, q.includes, diags)
		if len(result.include) > 0 {
			slices.Sort(result.include)
			args.Set("include", strings.Join(result.include, ","))
		}
	}
	if d.model.sensitive(q.includes) {
		var include types.Bool
		read("include_sensitive", &include)
		result.sensitive = include.ValueBool()
	}
	if len(args) > 0 {
		result.endpoint += "?" + args.Encode()
	}
	return result
}

func queryOptions(key string, options interface{ Elements() []attr.Value }, allowed []string, d *diag.Diagnostics) []string {
	var values []string
	for _, option := range options.Elements() {
		if option.IsUnknown() {
			continue
		}
		value := option.(types.String).ValueString()
		if !slices.Contains(allowed, value) {
			d.AddAttributeError(path.Root(key), "Unsupported Forge query option", "Choose values from "+strings.Join(allowed, ", ")+".")
			continue
		}
		values = append(values, value)
	}
	return values
}

func (d *collectionDataSource) ValidateConfig(ctx context.Context, req datasource.ValidateConfigRequest, resp *datasource.ValidateConfigResponse) {
	d.request(ctx, req.Config, &resp.Diagnostics)
}

func (d *collectionDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	cfg := d.request(ctx, req.Config, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	items, err := d.client.List(ctx, cfg.endpoint)
	if err != nil {
		resp.Diagnostics.AddError("Unable to list Forge resources", err.Error())
		return
	}
	value, err := d.model.result(ctx, d.query.includes, cfg, items)
	if err != nil {
		resp.Diagnostics.AddError("Invalid Forge collection response", err.Error())
		return
	}
	resp.State.Raw = req.Config.Raw
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(d.query.result), value)...)
}
