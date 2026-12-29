package provider

import "github.com/hashicorp/terraform-plugin-framework/resource"

// NewServerPHPMaxExecutionTimeResource manages PHP settings via the max-execution-time endpoint.
func NewServerPHPMaxExecutionTimeResource() resource.Resource {
	return &serverPHPSettingsResource{primary: "max_execution_time"}
}
