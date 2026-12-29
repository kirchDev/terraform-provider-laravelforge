package provider

import "github.com/hashicorp/terraform-plugin-framework/datasource"

// NewSiteReverbDataSource reads the Laravel Reverb status of one site.
func NewSiteReverbDataSource() datasource.DataSource {
	return &siteIntegrationDataSource{siteIntegration: siteReverbIntegration}
}
