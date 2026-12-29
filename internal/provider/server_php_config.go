package provider

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var errMissingPHPVersion = errors.New("the requested PHP version is not installed on this server")

// Earlier releases documented a key for php_version. Forge addresses
// configuration files by installation ID, so resolve keys before any write.
func serverPHPFPMPath(ctx context.Context, c *client.Client, org string, serverID int64, version string) (string, error) {
	base := fmt.Sprintf("/api/orgs/%s/servers/%d/php/versions", url.PathEscape(org), serverID)
	if id, err := orgNumericID(version); err == nil && id > 0 {
		return fmt.Sprintf("%s/%d/configs/fpm", base, id), nil
	}
	if !validServerPHPKey(serverPHPKey(version)) {
		return "", errors.New("php_version must be an installation ID, a Forge key such as php86 or a release such as 8.6")
	}
	items, err := c.List(ctx, base)
	if err != nil {
		return "", err
	}
	var id int64
	for _, item := range items {
		var attributes serverPHPVersionAttributes
		if err := item.Decode(&attributes); err != nil {
			return "", err
		}
		if serverPHPDisplay(attributes.Version) != serverPHPDisplay(version) {
			continue
		}
		match := installedPHPID(item.ID)
		if match.IsNull() {
			return "", errors.New("invalid PHP installation ID in the Forge response")
		}
		if id != 0 && id != match.ValueInt64() {
			return "", errors.New("multiple installations match php_version, use a numeric installation ID")
		}
		id = match.ValueInt64()
	}
	if id == 0 {
		return "", errMissingPHPVersion
	}
	return fmt.Sprintf("%s/%d/configs/fpm", base, id), nil
}

func readServerPHPConfiguration(ctx context.Context, c *client.Client, endpoint string, user types.String) (types.String, error) {
	if configured(user) {
		endpoint += "?user=" + url.QueryEscape(user.ValueString())
	}
	var a struct {
		Configuration *string `json:"configuration"`
	}
	if _, err := c.Get(ctx, endpoint, &a); err != nil {
		return types.StringNull(), err
	}
	if a.Configuration == nil {
		return types.StringNull(), errors.New("missing PHP configuration in the Forge response")
	}
	return types.StringValue(*a.Configuration), nil
}

// Preserve the configured spelling when the server only normalizes line
// endings. Other changes, including empty files, must show up on refresh.
func serverPHPConfigurationState(prior, actual types.String) types.String {
	normalize := func(v types.String) string {
		return strings.TrimSuffix(strings.ReplaceAll(v.ValueString(), "\r\n", "\n"), "\n")
	}
	if configured(prior) && normalize(prior) == normalize(actual) {
		return prior
	}
	return actual
}

// A successful PUT only queues the file update. Wait for the scoped GET to
// reflect the change without copying sensitive file contents into diagnostics.
func writeServerPHPConfiguration(ctx context.Context, c *client.Client, endpoint string, config, user types.String) (types.String, error) {
	if !configured(config) || user.IsUnknown() {
		return types.StringNull(), errors.New("the PHP configuration and pool scope must be known before applying")
	}
	body := map[string]string{"config": config.ValueString()}
	if configured(user) {
		body["user"] = user.ValueString()
	}
	if _, err := c.Write(ctx, "PUT", endpoint, body, nil); err != nil {
		return types.StringNull(), err
	}
	var actual types.String
	err := c.WaitFor(ctx, func() (bool, error) {
		var err error
		actual, err = readServerPHPConfiguration(ctx, c, endpoint, user)
		if err != nil {
			return false, err
		}
		return config.Equal(serverPHPConfigurationState(config, actual)), nil
	})
	return actual, err
}
