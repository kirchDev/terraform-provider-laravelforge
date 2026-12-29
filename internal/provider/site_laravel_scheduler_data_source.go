package provider

import "github.com/hashicorp/terraform-plugin-framework/datasource"

// NewSiteLaravelSchedulerDataSource reads the Laravel Scheduler status of one site.
func NewSiteLaravelSchedulerDataSource() datasource.DataSource {
	return &siteIntegrationDataSource{siteIntegration: siteLaravelSchedulerIntegration}
}
