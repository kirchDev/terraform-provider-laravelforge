package provider

import "github.com/hashicorp/terraform-plugin-framework/datasource"

// NewSiteLaravelMaintenanceDataSource reads the Laravel maintenance mode status of one site.
func NewSiteLaravelMaintenanceDataSource() datasource.DataSource {
	return &siteIntegrationDataSource{siteIntegration: siteLaravelMaintenanceIntegration}
}
