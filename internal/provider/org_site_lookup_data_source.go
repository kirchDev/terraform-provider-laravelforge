package provider

import "github.com/hashicorp/terraform-plugin-framework/datasource"

// NewOrgSiteLookupDataSource retains the original organization-wide lookup
// name. Both site lookups use the same org-scoped Forge endpoint.
func NewOrgSiteLookupDataSource() datasource.DataSource {
	return &siteDataSource{suffix: "_org_site_lookup"}
}
