package provider

import "github.com/hashicorp/terraform-plugin-framework/datasource"

// NewSiteOctaneDataSource reads the Laravel Octane status of one site.
func NewSiteOctaneDataSource() datasource.DataSource {
	return &siteIntegrationDataSource{siteIntegration: siteOctaneIntegration}
}
