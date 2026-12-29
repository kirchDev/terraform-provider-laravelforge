package provider

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
)

func documentedScopes(oauth string, extension ...string) string {
	format := func(names string) string {
		if names == "" {
			return "no explicit scope"
		}
		return "`" + strings.ReplaceAll(names, ", ", "`, `") + "`"
	}
	const heading = "\n\n[Forge OpenAPI](https://forge.laravel.com/api/docs.openapi) lists "
	if len(extension) == 0 {
		return heading + format(oauth) + " for this read. A Forge API token is required."
	}
	return heading + format(oauth) + " under `security.oauth2` and " + format(extension[0]) + " under `x-permissions` for this read. The entries disagree. Check access with your administrator if Forge returns 403."
}

func describeDataSourceAccess(ctx context.Context, d datasource.DataSource, resp *datasource.SchemaResponse) {
	var meta datasource.MetadataResponse
	d.Metadata(ctx, datasource.MetadataRequest{}, &meta)
	resp.Schema.MarkdownDescription += dataSourceAccess[strings.TrimPrefix(meta.TypeName, "_")]
}
