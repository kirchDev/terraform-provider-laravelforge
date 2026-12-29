package provider

import (
	"github.com/hashicorp/terraform-plugin-framework/resource"
)

var sitePulseIntegration = siteIntegration{slug: "pulse", label: "Laravel Pulse"}

// NewSitePulseResource enables Laravel Pulse on one site.
func NewSitePulseResource() resource.Resource {
	return &siteIntegrationResource{siteIntegration: sitePulseIntegration}
}
