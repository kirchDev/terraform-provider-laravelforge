package provider

import "github.com/hashicorp/terraform-plugin-framework/datasource"

// NewSitePulseDataSource reads the Laravel Pulse status of one site.
func NewSitePulseDataSource() datasource.DataSource {
	return &siteIntegrationDataSource{siteIntegration: sitePulseIntegration}
}
