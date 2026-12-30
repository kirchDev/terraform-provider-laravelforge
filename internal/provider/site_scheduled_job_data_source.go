package provider

import (
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// NewSiteScheduledJobDataSource reads a job belonging to a Forge site.
func NewSiteScheduledJobDataSource() datasource.DataSource {
	return &scheduledJobDataSource{site: true}
}

type siteScheduledJobDataSourceModel struct {
	scheduledJobModel
	SiteID types.Int64 `tfsdk:"site_id"`
}
