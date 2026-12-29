package provider

import (
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// NewSiteScheduledJobResource manages a scheduled job under a specific site.
func NewSiteScheduledJobResource() resource.Resource { return &scheduledJobResource{site: true} }

// The site endpoint has its own identity and exactly the same request and
// response fields as a server job. Keep site_id out of the server schema.
type siteScheduledJobResourceModel struct {
	scheduledJobResourceModel
	SiteID types.Int64 `tfsdk:"site_id"`
}

func (job *siteScheduledJobResourceModel) model(site bool) any {
	if site {
		return job
	}
	return &job.scheduledJobResourceModel
}

func scheduledJobSuffix(site bool) string {
	if site {
		return "_site_scheduled_job"
	}
	return "_scheduled_job"
}
