package provider

import (
	"github.com/hashicorp/terraform-plugin-framework/resource"
)

var siteHorizonIntegration = siteIntegration{slug: "horizon", label: "Laravel Horizon"}

// NewSiteHorizonResource enables Laravel Horizon on one site.
func NewSiteHorizonResource() resource.Resource {
	return &siteIntegrationResource{siteIntegration: siteHorizonIntegration}
}
