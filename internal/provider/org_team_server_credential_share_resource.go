package provider

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/resource"
)

var _ resource.ResourceWithMoveState = (*orgTeamServerCredentialShareResource)(nil)

// NewOrgTeamServerCredentialShareResource manages the same team-scoped share as
// the original org_server_credential resource, under an unambiguous name.
func NewOrgTeamServerCredentialShareResource() resource.Resource {
	return &orgTeamServerCredentialShareResource{}
}

type orgTeamServerCredentialShareResource struct {
	orgServerCredentialResource
}

func (r *orgTeamServerCredentialShareResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_org_team_server_credential_share"
}

func (r *orgTeamServerCredentialShareResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	r.orgServerCredentialResource.Schema(ctx, req, resp)
	resp.Schema.MarkdownDescription = credentialShareDescription
	resp.Schema.DeprecationMessage = ""
}

func (r *orgTeamServerCredentialShareResource) MoveState(ctx context.Context) []resource.StateMover {
	var source resource.SchemaResponse
	r.orgServerCredentialResource.Schema(ctx, resource.SchemaRequest{}, &source)
	return []resource.StateMover{{
		SourceSchema: &source.Schema,
		StateMover: func(ctx context.Context, req resource.MoveStateRequest, resp *resource.MoveStateResponse) {
			if req.SourceTypeName != "laravelforge_org_server_credential" || req.SourceSchemaVersion != 0 ||
				!strings.HasSuffix(strings.ToLower(req.SourceProviderAddress), "/kirchdev/laravelforge") {
				return
			}
			if req.SourceState == nil {
				resp.Diagnostics.AddError("Invalid credential share state", "The previous team credential share state could not be decoded.")
				return
			}
			var m orgServerCredentialResourceModel
			resp.Diagnostics.Append(req.SourceState.Get(ctx, &m)...)
			if resp.Diagnostics.HasError() {
				return
			}
			resp.Diagnostics.Append(resp.TargetState.Set(ctx, &m)...)
			resp.TargetPrivate = req.SourcePrivate
		},
	}}
}
