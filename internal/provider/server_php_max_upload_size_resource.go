package provider

import "github.com/hashicorp/terraform-plugin-framework/resource"

// NewServerPhpMaxUploadSizeResource manages PHP settings via the max-upload-size endpoint.
func NewServerPhpMaxUploadSizeResource() resource.Resource {
	return &serverPHPSettingsResource{primary: "max_upload_size"}
}
