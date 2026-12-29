package provider

import (
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// NewSiteScheduledJobOutputDataSource reads the output of a site job.
func NewSiteScheduledJobOutputDataSource() datasource.DataSource {
	return &scheduledJobOutputDataSource{site: true}
}

type siteScheduledJobOutputModel struct {
	scheduledJobOutputModel
	SiteID types.Int64 `tfsdk:"site_id"`
}
