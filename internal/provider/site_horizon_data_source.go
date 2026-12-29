package provider

import "github.com/hashicorp/terraform-plugin-framework/datasource"

// NewSiteHorizonDataSource reads the Laravel Horizon status of one site.
func NewSiteHorizonDataSource() datasource.DataSource {
	return &siteIntegrationDataSource{siteIntegration: siteHorizonIntegration}
}
