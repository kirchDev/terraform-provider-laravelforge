package provider

import (
	"github.com/hashicorp/terraform-plugin-framework/resource"
)

var siteLaravelSchedulerIntegration = siteIntegration{slug: "laravel-scheduler", label: "Laravel Scheduler"}

// NewSiteLaravelSchedulerResource enables Laravel Scheduler on one site.
func NewSiteLaravelSchedulerResource() resource.Resource {
	return &siteIntegrationResource{siteIntegration: siteLaravelSchedulerIntegration}
}
