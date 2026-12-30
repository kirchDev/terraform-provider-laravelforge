package provider

import (
	"github.com/hashicorp/terraform-plugin-framework/resource"
)

var siteInertiaIntegration = siteIntegration{slug: "inertia", label: "Inertia SSR"}

// NewSiteInertiaResource enables Inertia SSR on one site.
func NewSiteInertiaResource() resource.Resource {
	return &siteIntegrationResource{siteIntegration: siteInertiaIntegration}
}
