package provider

import "github.com/hashicorp/terraform-plugin-framework/datasource"

// NewSiteInertiaDataSource reads the Inertia SSR status of one site.
func NewSiteInertiaDataSource() datasource.DataSource {
	return &siteIntegrationDataSource{siteIntegration: siteInertiaIntegration}
}
