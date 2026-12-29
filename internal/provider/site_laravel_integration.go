package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

// Forge exposes one status endpoint per site and integration. The JSON:API
// object is present even when the integration is disabled.
type siteIntegration struct {
	slug  string
	label string
}

func (i siteIntegration) typeSuffix() string {
	return "_site_" + strings.ReplaceAll(i.slug, "-", "_")
}

func (i siteIntegration) installedKey() string {
	name, _, _ := strings.Cut(i.slug, "-")
	return name + "_installed"
}

type siteIntegrationInput interface {
	GetAttribute(context.Context, path.Path, any) diag.Diagnostics
}

func (i siteIntegration) endpoint(ctx context.Context, input siteIntegrationInput, diags *diag.Diagnostics) string {
	var org types.String
	var serverID, siteID types.Int64
	diags.Append(input.GetAttribute(ctx, path.Root("organization"), &org)...)
	diags.Append(input.GetAttribute(ctx, path.Root("server_id"), &serverID)...)
	diags.Append(input.GetAttribute(ctx, path.Root("site_id"), &siteID)...)
	if !validOrgSegment(org.ValueString()) || serverID.ValueInt64() <= 0 || siteID.ValueInt64() <= 0 {
		diags.AddError("Invalid site integration path", "Provide an organization slug and positive server_id and site_id values.")
		return ""
	}
	return fmt.Sprintf("/api/orgs/%s/servers/%d/sites/%d/integrations/%s", url.PathEscape(org.ValueString()), serverID.ValueInt64(), siteID.ValueInt64(), i.slug)
}

// The API documents a mix of string and boolean flags. Older provider schemas
// also use strings for the scheduler's laravel_installed field. Preserve those
// Terraform types and handle either representation on the wire.
type siteIntegrationFlag string

func (f *siteIntegrationFlag) UnmarshalJSON(data []byte) error {
	var value string
	if len(data) > 0 && data[0] == '"' {
		if err := json.Unmarshal(data, &value); err != nil {
			return err
		}
	} else {
		value = string(data)
	}
	switch strings.ToLower(value) {
	case "true", "1", "enabled", "on", "yes", "false", "0", "disabled", "off", "no":
		*f = siteIntegrationFlag(value)
		return nil
	default:
		return errors.New("invalid Forge integration flag")
	}
}

func (f siteIntegrationFlag) enabled() bool {
	switch strings.ToLower(string(f)) {
	case "true", "1", "enabled", "on", "yes":
		return true
	default:
		return false
	}
}

type siteIntegrationStatus struct {
	ID               string              `json:"-"`
	RelatedID        types.Int64         `json:"-"`
	Enabled          siteIntegrationFlag `json:"enabled"`
	LaravelInstalled siteIntegrationFlag `json:"laravel_installed"`
	HorizonInstalled bool                `json:"horizon_installed"`
	InertiaInstalled bool                `json:"inertia_installed"`
	PulseInstalled   bool                `json:"pulse_installed"`
	OctaneInstalled  bool                `json:"octane_installed"`
	ReverbInstalled  bool                `json:"reverb_installed"`
	Port             *int64              `json:"port"`
	Host             *string             `json:"host"`
	Connections      *int64              `json:"connections"`
	Status           *string             `json:"status"`
}

func (i siteIntegration) read(ctx context.Context, c *client.Client, endpoint string) (siteIntegrationStatus, error) {
	var s siteIntegrationStatus
	item, err := c.GetResource(ctx, endpoint)
	if err != nil {
		return s, err
	}
	if err = item.Decode(&s); err != nil {
		return s, err
	}
	if item.ID == "" || s.Enabled == "" {
		return s, errors.New("missing integration ID or status in the Forge response")
	}
	s.ID = item.ID
	switch i.slug {
	case "laravel-maintenance":
	case "laravel-scheduler":
		s.RelatedID, err = siteIntegrationRelatedID(item, "job", "scheduledJobs")
	default:
		s.RelatedID, err = siteIntegrationRelatedID(item, "backgroundProcess", "backgroundProcesses")
	}
	return s, err
}

func siteIntegrationRelatedID(item client.RawResource, key, kind string) (types.Int64, error) {
	var id string
	if rel := item.Relationships[key]; len(rel.Data) > 0 {
		var linked *struct {
			ID   string `json:"id"`
			Type string `json:"type"`
		}
		if err := json.Unmarshal(rel.Data, &linked); err != nil {
			return types.Int64Null(), fmt.Errorf("invalid Forge %s relationship", key)
		}
		if linked == nil {
			return types.Int64Null(), nil
		}
		if linked.Type != "" && linked.Type != kind {
			return types.Int64Null(), fmt.Errorf("unexpected Forge %s relationship type", key)
		}
		id = linked.ID
	} else {
		// Only use a unique included resource when linkage is absent. An explicit
		// null relationship takes precedence over anything in included.
		for _, candidate := range item.Included {
			if candidate.Type != kind {
				continue
			}
			if id != "" && id != candidate.ID {
				return types.Int64Null(), fmt.Errorf("ambiguous Forge %s relationship", key)
			}
			id = candidate.ID
		}
		if id == "" {
			return types.Int64Null(), nil
		}
	}
	n, err := orgNumericID(id)
	if err != nil {
		return types.Int64Null(), fmt.Errorf("invalid Forge %s identifier", key)
	}
	return types.Int64Value(n), nil
}

func (s siteIntegrationStatus) transitioning() bool {
	return s.Status != nil && (*s.Status == "enabling" || *s.Status == "disabling")
}

// Keep the original Terraform attribute types. Reverb and Octane accept string
// ports when enabling the integration but return integer ports from GET.
func (i siteIntegration) setStatus(ctx context.Context, state *tfsdk.State, s siteIntegrationStatus, managed bool) diag.Diagnostics {
	var diags diag.Diagnostics
	set := func(key string, value any) { diags.Append(state.SetAttribute(ctx, path.Root(key), value)...) }
	set("id", types.StringValue(s.ID))
	switch i.slug {
	case "laravel-maintenance":
		set("enabled", types.BoolValue(s.Enabled.enabled()))
		set("laravel_installed", types.BoolValue(s.LaravelInstalled.enabled()))
		set("status", types.StringPointerValue(s.Status))
	case "laravel-scheduler":
		set("enabled", types.BoolValue(s.Enabled.enabled()))
		set("laravel_installed", types.StringValue(string(s.LaravelInstalled)))
		set("scheduled_job_id", s.RelatedID)
	default:
		set("enabled", types.StringValue(string(s.Enabled)))
		set("background_process_id", s.RelatedID)
		switch i.slug {
		case "horizon":
			set("horizon_installed", types.BoolValue(s.HorizonInstalled))
		case "inertia":
			set("inertia_installed", types.BoolValue(s.InertiaInstalled))
		case "pulse":
			set("pulse_installed", types.BoolValue(s.PulseInstalled))
		case "octane":
			set("octane_installed", types.BoolValue(s.OctaneInstalled))
		case "reverb":
			set("reverb_installed", types.BoolValue(s.ReverbInstalled))
		}
	}
	if i.slug == "octane" || i.slug == "reverb" {
		if managed {
			set("installed_port", types.Int64PointerValue(s.Port))
			if s.Port != nil {
				// Keep the configured spelling when it represents the same port.
				var original types.String
				diags.Append(state.GetAttribute(ctx, path.Root("port"), &original)...)
				n, err := strconv.ParseInt(original.ValueString(), 10, 64)
				if err != nil || n != *s.Port {
					set("port", types.StringValue(strconv.FormatInt(*s.Port, 10)))
				}
			}
		} else {
			set("port", types.Int64PointerValue(s.Port))
		}
	}
	if i.slug == "reverb" {
		if managed {
			set("installed_host", types.StringPointerValue(s.Host))
			set("installed_connections", types.Int64PointerValue(s.Connections))
		}
		if !managed {
			set("host", types.StringPointerValue(s.Host))
		} else if s.Host != nil {
			var original types.String
			diags.Append(state.GetAttribute(ctx, path.Root("host"), &original)...)
			if original.IsNull() || original.IsUnknown() || !strings.EqualFold(original.ValueString(), *s.Host) {
				set("host", types.StringValue(*s.Host))
			}
		}
		if !managed || s.Connections != nil {
			set("connections", types.Int64PointerValue(s.Connections))
		}
	}
	return diags
}
