package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

type siteRepository struct {
	Provider *string `json:"provider"`
	URL      *string `json:"url"`
	Branch   *string `json:"branch"`
	Status   *string `json:"status"`
}

// SiteResource differs from both request bodies. In particular shared_paths
// is a map on read and an array of from/to objects on create.
type forgeSiteAttributes struct {
	Name             *string           `json:"name"`
	Type             *string           `json:"type"`
	PHPVersion       *string           `json:"php_version"`
	RootDirectory    *string           `json:"root_directory"`
	WebDirectory     *string           `json:"web_directory"`
	Status           *string           `json:"status"`
	URL              *string           `json:"url"`
	User             *string           `json:"user"`
	HTTPS            *bool             `json:"https"`
	Aliases          []json.RawMessage `json:"aliases"`
	DeploymentStatus *string           `json:"deployment_status"`
	QuickDeploy      *bool             `json:"quick_deploy"`
	Isolated         *bool             `json:"isolated"`
	SharedPaths      map[string]string `json:"shared_paths"`
	Repository       siteRepository    `json:"repository"`
	Database         *string           `json:"database"`
	Maintenance      struct {
		Enabled *bool   `json:"enabled"`
		Status  *string `json:"status"`
	} `json:"maintenance_mode"`
	ZeroDowntimeDeployments *bool   `json:"zero_downtime_deployments"`
	DeploymentRetention     *int64  `json:"deployment_retention"`
	DeploymentScript        *string `json:"deployment_script"`
	Wildcards               *bool   `json:"wildcards"`
	AppType                 *string `json:"app_type"`
	UsesEnvoyer             *bool   `json:"uses_envoyer"`
	DeploymentURL           *string `json:"deployment_url"`
	HealthcheckURL          *string `json:"healthcheck_url"`
	CreatedAt               *string `json:"created_at"`
	UpdatedAt               *string `json:"updated_at"`
}

type siteFields struct {
	Name                    types.String `tfsdk:"name"`
	Type                    types.String `tfsdk:"type"`
	PHPVersion              types.String `tfsdk:"php_version"`
	RootDirectory           types.String `tfsdk:"root_directory"`
	WebDirectory            types.String `tfsdk:"web_directory"`
	Status                  types.String `tfsdk:"status"`
	URL                     types.String `tfsdk:"url"`
	User                    types.String `tfsdk:"user"`
	HTTPS                   types.Bool   `tfsdk:"https"`
	Aliases                 types.List   `tfsdk:"aliases"`
	DeploymentStatus        types.String `tfsdk:"deployment_status"`
	PushToDeploy            types.Bool   `tfsdk:"push_to_deploy"`
	IsIsolated              types.Bool   `tfsdk:"is_isolated"`
	SharedPaths             types.Map    `tfsdk:"shared_paths"`
	SourceControlProvider   types.String `tfsdk:"source_control_provider"`
	Repository              types.String `tfsdk:"repository"`
	RepositoryURL           types.String `tfsdk:"repository_url"`
	RepositoryStatus        types.String `tfsdk:"repository_status"`
	Branch                  types.String `tfsdk:"branch"`
	Database                types.String `tfsdk:"database"`
	MaintenanceMode         types.Bool   `tfsdk:"maintenance_mode"`
	MaintenanceStatus       types.String `tfsdk:"maintenance_status"`
	ZeroDowntimeDeployments types.Bool   `tfsdk:"zero_downtime_deployments"`
	DeploymentRetention     types.Int64  `tfsdk:"deployment_retention"`
	AllowWildcardSubdomains types.Bool   `tfsdk:"allow_wildcard_subdomains"`
	AppType                 types.String `tfsdk:"app_type"`
	UsesEnvoyer             types.Bool   `tfsdk:"uses_envoyer"`
	CreatedAt               types.String `tfsdk:"created_at"`
	UpdatedAt               types.String `tfsdk:"updated_at"`
	Tags                    types.Set    `tfsdk:"tags"`
}

func siteReadPath(org types.String, id types.Int64) string {
	return fmt.Sprintf("/api/orgs/%s/sites/%d", url.PathEscape(org.ValueString()), id.ValueInt64())
}

func siteWritePath(org types.String, server, id types.Int64) string {
	return fmt.Sprintf("%s/sites/%d", serverPath(org, server), id.ValueInt64())
}

func readSite(ctx context.Context, c *client.Client, org types.String, serverID, id types.Int64, includeTags bool) (forgeSiteAttributes, client.RawResource, types.Int64, error) {
	var a forgeSiteAttributes
	endpoint := siteReadPath(org, id)
	if includeTags {
		endpoint += "?include=tags"
	}
	item, err := readTypedResource(ctx, c, endpoint, "sites")
	if err != nil {
		return a, item, serverID, err
	}
	n, err := orgNumericID(item.ID)
	if err != nil || n != id.ValueInt64() {
		return a, item, serverID, fmt.Errorf("unexpected site identifier in Forge response")
	}
	if !hasLinkage(item, "server") {
		if configured(serverID) {
			// A site resource is written through a server route but read at
			// organization scope. A sparse read alone cannot prove ownership.
			index := serverPath(org, serverID) + "/sites?include=server,tags"
			scoped, found, lookupErr := c.Find(ctx, index, item.ID)
			if client.InterruptedRead(lookupErr) {
				// Preserve the interruption for accepted-create recovery. A missing
				// collection or mismatched membership must remain a scope error.
				return a, item, serverID, fmt.Errorf("read site membership: %w", lookupErr)
			}
			if lookupErr != nil || !found {
				return a, item, serverID, fmt.Errorf("cannot verify membership of site %d on server %d. Check server:view access and the configured IDs", id.ValueInt64(), serverID.ValueInt64())
			}
			item, err = mergeRelationships(item, scoped, "server", "tags")
		} else {
			index := "/api/orgs/" + url.PathEscape(org.ValueString()) + "/sites?include=server,tags"
			item, err = withRelationships(ctx, c, index, item, "server", "tags")
		}
		if err != nil {
			return a, item, serverID, err
		}
	}
	if hasLinkage(item, "server") {
		link, err := relatedID(item, "server")
		if err != nil {
			return a, item, serverID, err
		}
		if link.IsNull() {
			if configured(serverID) {
				return a, item, serverID, fmt.Errorf("the Forge site is not attached to the requested server")
			}
		} else {
			n, err := orgNumericID(link.ValueString())
			if err != nil || configured(serverID) && serverID.ValueInt64() != n {
				return a, item, serverID, fmt.Errorf("the Forge site does not belong to the requested server")
			}
			serverID = types.Int64Value(n)
		}
	}
	err = item.Decode(&a)
	return a, item, serverID, err
}

// Keep credentials and signed query strings out of computed repository URLs.
func safeRepositoryURL(raw *string) types.String {
	if raw == nil {
		return types.StringNull()
	}
	u, err := url.Parse(*raw)
	if err != nil || u.Scheme == "" {
		// The scp-like Git form git@host:owner/project.git is not a URL.
		if strings.ContainsAny(*raw, "?#") || strings.Contains(*raw, "://") {
			return types.StringNull()
		}
		return types.StringValue(*raw)
	}
	u.RawQuery = ""
	u.Fragment = ""
	if u.Scheme != "ssh" {
		u.User = nil
	}
	if _, ok := u.User.Password(); ok {
		u.User = nil
	}
	return types.StringValue(u.String())
}

func repositoryName(provider, raw types.String) types.String {
	if !configured(raw) || provider.ValueString() == "custom" {
		return raw
	}
	name := raw.ValueString()
	if u, err := url.Parse(name); err == nil && u.Host != "" {
		name = strings.TrimPrefix(u.Path, "/")
	} else if strings.HasPrefix(name, "git@") {
		_, name, _ = strings.Cut(name, ":")
	}
	return types.StringValue(strings.TrimSuffix(name, ".git"))
}

// Alias items have no type in Forge's OpenAPI. Preserve non-string entries
// as JSON rather than guessing fields or dropping future structured aliases.
func siteAliases(ctx context.Context, aliases []json.RawMessage) (types.List, error) {
	if aliases == nil {
		return types.ListNull(types.StringType), nil
	}
	values := aliasStrings(aliases)
	out, d := types.ListValueFrom(ctx, types.StringType, values)
	if d.HasError() {
		return out, fmt.Errorf("invalid site aliases")
	}
	return out, nil
}

func (m *siteFields) set(ctx context.Context, item client.RawResource, a forgeSiteAttributes) error {
	tags, err := tagSet(ctx, item, m.Tags)
	if err != nil {
		return err
	}
	aliases, err := siteAliases(ctx, a.Aliases)
	if err != nil {
		return err
	}
	shared, d := types.MapValueFrom(ctx, types.StringType, a.SharedPaths)
	if d.HasError() {
		return fmt.Errorf("invalid shared paths in Forge response")
	}
	m.Tags = tags
	m.Aliases = aliases
	m.SharedPaths = shared
	m.Name = types.StringPointerValue(a.Name)
	// Forge can return null for type and PHP version even with a configured
	// value. Preserve those inputs on refresh. Imports start with null values.
	if a.Type != nil {
		m.Type = types.StringPointerValue(a.Type)
	}
	if a.PHPVersion != nil {
		m.PHPVersion = types.StringPointerValue(a.PHPVersion)
	}
	m.RootDirectory = types.StringPointerValue(a.RootDirectory)
	m.WebDirectory = types.StringPointerValue(a.WebDirectory)
	m.Status = types.StringPointerValue(a.Status)
	m.URL = types.StringPointerValue(a.URL)
	m.User = types.StringPointerValue(a.User)
	m.HTTPS = types.BoolPointerValue(a.HTTPS)
	m.DeploymentStatus = types.StringPointerValue(a.DeploymentStatus)
	m.PushToDeploy = types.BoolPointerValue(a.QuickDeploy)
	m.IsIsolated = types.BoolPointerValue(a.Isolated)
	m.SourceControlProvider = types.StringPointerValue(a.Repository.Provider)
	m.RepositoryURL = safeRepositoryURL(a.Repository.URL)
	m.Repository = repositoryName(m.SourceControlProvider, m.RepositoryURL)
	m.RepositoryStatus = types.StringPointerValue(a.Repository.Status)
	m.Branch = types.StringPointerValue(a.Repository.Branch)
	m.Database = types.StringPointerValue(a.Database)
	m.MaintenanceMode = types.BoolPointerValue(a.Maintenance.Enabled)
	m.MaintenanceStatus = types.StringPointerValue(a.Maintenance.Status)
	m.ZeroDowntimeDeployments = types.BoolPointerValue(a.ZeroDowntimeDeployments)
	m.DeploymentRetention = types.Int64PointerValue(a.DeploymentRetention)
	m.AllowWildcardSubdomains = types.BoolPointerValue(a.Wildcards)
	m.AppType = types.StringPointerValue(a.AppType)
	m.UsesEnvoyer = types.BoolPointerValue(a.UsesEnvoyer)
	m.CreatedAt = types.StringPointerValue(a.CreatedAt)
	m.UpdatedAt = types.StringPointerValue(a.UpdatedAt)
	return nil
}

func aliasStrings(aliases []json.RawMessage) []string {
	values := make([]string, len(aliases))
	for i, raw := range aliases {
		if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &values[i]) != nil {
			values[i] = string(raw)
		}
	}
	return values
}
