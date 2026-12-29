package main

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
)

// These are the non-identity mappings. The offline snapshot test resolves
// each path against the protocol schema as well as the published API.
type fieldMapping struct {
	kind, owners, wire, hcl, note string
}

var fieldMappings = []fieldMapping{
	{"Input", "server org_storage_provider", "provider", "cloud_provider", "Terraform reserves the provider argument."},
	{"Input", "org_storage_provider", "use_ec2_assumed_role", "assume_role", "The update request also carries the EC2 role flag."},
	{"Input", "server_ssh_key", "key", "public_key", "Public key material is sent on creation."},
	{"Input", "server_background_process daemon worker", "action", "running", "Start and stop only."},
	{"Input", "server_php_version", "php_version", "version", "Select the installed release when setting either default."},
	{"Input", "server_php_fpm_config", "config", "configuration", "The complete FPM configuration."},
	{"Input", "database_password", "password", "password_wo", "Write-only."},
	{"Input", "site", "root_path", "root_directory", "Site update."},
	{"Input", "site", "directory", "web_directory", "Site update."},
	{"Input", "site", "repository_branch", "branch", "Site update."},
	{"Input", "site", "shared_paths[].from", "shared_paths", "Map key."},
	{"Input", "site", "shared_paths[].to", "shared_paths", "Map value."},
	{"Input", "site", "private_deploy_key", "private_deploy_key_wo", "Write-only."},
	{"Input", "site", "statamic_super_user_password", "statamic_super_user_password_wo", "Write-only."},
	{"Input", "site_git", "per_account_private_key", "per_account_private_key_wo", "Write-only."},
	{"Input", "site_domain", "action", "enabled primary", "Enable, disable or make primary."},
	{"Input", "site_laravel_maintenance", "status", "status_code", "Maintenance response code."},
	{"Input", "ssl_certificate", "action", "enable", "Enable or disable the certificate."},
	{"Input", "ssl_certificate", "existing", "existing_certificate existing_certificate_wo", "Choose one input form. The nested key and certificate keep their names."},
	{"Input", "team", "users[].role", "users[].role_id", "The ID becomes the role object."},
	{"Input", "team", "invites[].role", "invites[].role_id", "The ID becomes the role object."},
	{"Detail", "site org_site_lookup", "wildcards", "allow_wildcard_subdomains", ""},
	{"Detail", "site org_site_lookup", "isolated", "is_isolated", ""},
	{"Detail", "site org_site_lookup", "quick_deploy", "push_to_deploy", ""},
	{"Detail", "site org_site_lookup", "maintenance_mode.enabled", "maintenance_mode", ""},
	{"Detail", "site org_site_lookup", "maintenance_mode.status", "maintenance_status", ""},
	{"Detail", "site org_site_lookup", "repository.provider", "source_control_provider", ""},
	{"Detail", "site org_site_lookup", "repository.branch", "branch", ""},
	{"Detail", "site org_site_lookup", "repository.url", "repository_url", "Credentials and query parameters are removed."},
	{"Detail", "site org_site_lookup", "repository.status", "repository_status", ""},
	{"Detail", "site_nginx", "content", "config", ""},
	{"Read", "BackupConfigurationResource ServerCredentialResource ServerResource StorageProviderResource", "provider", "cloud_provider", ""},
	{"Read", "VpcResource", "cidrBlock", "cidr_block", ""},
	{"Read", "VpcResource", "subnets[].cidrBlock", "subnets[].cidr_block", ""},
	{"List", "SiteResource", "repository.provider", "repository.source_control_provider", ""},
	{"List", "NpmCredentialResource", "token", "", "Excluded from inventory."},
	{"List", "ComposerCredentialResource", "password", "", "Excluded from inventory."},
}

func writeFieldMappings(out *bytes.Buffer) {
	out.WriteString("## Provider field names\n\n")
	out.WriteString("The following table covers renamed, flattened and intentionally excluded fields. Input and Detail name Terraform resource and individual data source types. Read applies to both detail and list responses of a Forge model. List applies to the items inside a collection. Other attributes normally keep their API names. Nested list items use `[]`. The [migration guide](MIGRATION.md) covers alternative write-only inputs and compatible aliases.\n\n")
	out.WriteString("| Use | Type or model | Forge field | Terraform field | Notes |\n| --- | --- | --- | --- | --- |\n")
	for _, m := range fieldMappings {
		fmt.Fprintf(out, "| %s | %s | %s | %s | %s |\n", m.kind, codeList(strings.Fields(m.owners)), code(m.wire), codeList(strings.Fields(m.hcl)), m.note)
	}
	out.WriteString("\n")
}

// Map children of an aliased object too. A team role is flattened to a
// single role_id, so any future sibling of role.id must be reviewed.
func projectedFields(kind, owner, model, key string) []string {
	for _, m := range fieldMappings {
		match := (m.kind == kind && slices.Contains(strings.Fields(m.owners), owner)) ||
			(kind != "Input" && m.kind == "Read" && slices.Contains(strings.Fields(m.owners), model))
		if !match {
			continue
		}
		if m.wire == key {
			return strings.Fields(m.hcl)
		}
		if m.kind == "Input" && m.owners == "team" && key == m.wire+".id" {
			return strings.Fields(m.hcl)
		}
		if m.kind == "Input" && m.owners == "ssl_certificate" && m.wire == "existing" && strings.HasPrefix(key, "existing.") {
			names := strings.Fields(m.hcl)
			for i := range names {
				names[i] += strings.TrimPrefix(key, "existing")
			}
			return names
		}
	}
	return []string{key}
}
