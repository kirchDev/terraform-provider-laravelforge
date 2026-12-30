// Command apigen builds provider metadata from a local Forge OpenAPI document.
// It never connects to Forge and does not need an API token.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"go/format"
	"log"
	"maps"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Keep the public Terraform vocabulary independent of API operation renames.
// The second name is the collection attribute on the data source.
var collectionNames = map[string][2]string{
	"organizations.servers.background-processes.index":       {"server_background_processes", "processes"},
	"organizations.servers.database.backups.index":           {"server_backup_configurations", "configurations"},
	"organizations.servers.database.backups.instances.index": {"server_backup_instances", "instances"},
	"organizations.servers.sites.commands.index":             {"site_commands", "commands"},
	"organizations.servers.database.schemas.index":           {"databases", "databases"},
	"organizations.servers.database.users.index":             {"database_users", "users"},
	"organizations.servers.deployments.index":                {"server_deployments", "deployments"},
	"organizations.servers.sites.webhooks.index":             {"webhooks", "webhooks"},
	"organizations.servers.sites.deployments.index":          {"site_deployments", "deployments"},
	"organizations.servers.firewall-rules.index":             {"firewall_rules", "rules"},
	"organizations.servers.monitors.index":                   {"monitors", "monitors"},
	"organizations.servers.nginx.templates.index":            {"nginx_templates", "templates"},
	"organizations.index":                                    {"organizations", "organizations"},
	"organizations.server-credentials.index":                 {"org_server_credentials", "credentials"},
	"organizations.server-credentials.vpcs.index":            {"org_server_credential_vpcs", "vpcs"},
	"providers.index":                                        {"providers", "providers"},
	"providers.sizes.index":                                  {"provider_sizes", "sizes"},
	"providers.regions.index":                                {"provider_regions", "regions"},
	"providers.regions.sizes.index":                          {"provider_region_sizes", "sizes"},
	"organizations.recipes.index":                            {"recipes", "recipes"},
	"organizations.recipes.runs.index":                       {"org_recipe_runs", "runs"},
	"organizations.teams.recipes.index":                      {"org_team_recipes", "recipes"},
	"forge-recipes.index":                                    {"forge_recipes", "recipes"},
	"organizations.servers.sites.redirect-rules.index":       {"redirect_rules", "rules"},
	"predefined-roles.index":                                 {"predefined_roles", "roles"},
	"permissions.index":                                      {"permissions", "permissions"},
	"organizations.roles.index":                              {"org_roles", "roles"},
	"organizations.roles.permissions.index":                  {"org_role_permissions", "permissions"},
	"organizations.servers.ssh-keys.index":                   {"server_ssh_keys", "keys"},
	"organizations.servers.scheduled-jobs.index":             {"scheduled_jobs", "jobs"},
	"organizations.servers.sites.scheduled-jobs.index":       {"site_scheduled_jobs", "jobs"},
	"organizations.servers.sites.security-rules.index":       {"security_rules", "rules"},
	"organizations.teams.server-credentials.index":           {"org_team_server_credentials", "credentials"},
	"organizations.events.index":                             {"org_events", "events"},
	"organizations.servers.index":                            {"servers", "servers"},
	"organizations.servers.archives.index":                   {"server_archives", "servers"},
	"organizations.servers.network.show":                     {"server_network_members", "servers"},
	"organizations.servers.events.index":                     {"server_events", "events"},
	"organizations.servers.php.versions.index":               {"server_php_versions", "versions"},
	"organizations.teams.servers.index":                      {"org_team_servers", "servers"},
	"sites.index":                                            {"sites", "sites"},
	"organizations.sites.index":                              {"org_sites", "sites"},
	"organizations.servers.sites.index":                      {"server_sites", "sites"},
	"organizations.servers.sites.certificates.index":         {"site_certificates", "certificates"},
	"organizations.servers.sites.domains.index":              {"site_domains", "domains"},
	"organizations.servers.sites.domains.configurations":     {"site_domain_configurations", "configurations"},
	"organizations.servers.sites.domains.certificates.index": {"ssl_certificates", "certificates"},
	"organizations.servers.sites.composer.credentials.index": {"site_composer_credentials", "credentials"},
	"organizations.servers.sites.npm.credentials.index":      {"site_npm_credentials", "credentials"},
	"organizations.servers.sites.load-balancing-nodes.index": {"site_load_balancing_nodes", "nodes"},
	"organizations.servers.sites.heartbeats.index":           {"site_heartbeats", "heartbeats"},
	"organizations.storage-providers.index":                  {"org_storage_providers", "providers"},
	"organizations.teams.index":                              {"teams", "teams"},
	"organizations.teams.members.index":                      {"org_team_members", "members"},
	"organizations.teams.invites.index":                      {"org_team_invites", "invites"},
}

var pathNames = map[string]string{
	"organization": "organization", "server": "server_id", "site": "site_id", "team": "team_id",
	"backupConfiguration": "backup_configuration_id", "credential": "credential_id", "region": "region",
	"provider": "provider_id", "providerRegion": "region_id", "recipe": "recipe_id", "role": "role_id", "domainRecord": "domain_id",
}

type definition struct {
	Ref        string                `json:"$ref"`
	Type       json.RawMessage       `json:"type"`
	Properties map[string]definition `json:"properties"`
	Items      *definition           `json:"items"`
	Enum       []any                 `json:"enum"`
	AnyOf      []definition          `json:"anyOf"`
	AllOf      []definition          `json:"allOf"`
	Required   []string              `json:"required"`
	Additional json.RawMessage       `json:"additionalProperties"`
}

type media struct {
	Schema definition `json:"schema"`
}
type message struct {
	Content     map[string]media `json:"content"`
	Description string           `json:"description"`
}
type parameter struct {
	Name     string     `json:"name"`
	In       string     `json:"in"`
	Schema   definition `json:"schema"`
	Required bool       `json:"required"`
}
type operation struct {
	ID          string             `json:"operationId"`
	Summary     string             `json:"summary"`
	Parameters  []parameter        `json:"parameters"`
	Responses   map[string]message `json:"responses"`
	Body        message            `json:"requestBody"`
	Deprecated  bool               `json:"deprecated"`
	Mode        string             `json:"x-processingMode"`
	Permissions []string           `json:"x-permissions"`
	Security    []struct {
		OAuth2 []string `json:"oauth2"`
	} `json:"security"`
}
type document struct {
	OpenAPI string `json:"openapi"`
	Info    struct {
		Version string `json:"version"`
	} `json:"info"`
	Paths      map[string]map[string]operation `json:"paths"`
	Components struct {
		Schemas map[string]definition `json:"schemas"`
	} `json:"components"`
}

func (s definition) kind() string {
	if len(s.Type) == 0 {
		return ""
	}
	var single string
	if err := json.Unmarshal(s.Type, &single); err == nil {
		return single
	}
	var names []string
	if err := json.Unmarshal(s.Type, &names); err != nil {
		return "unsupported"
	}
	names = slices.DeleteFunc(names, func(v string) bool { return v == "null" })
	if len(names) == 1 {
		return names[0]
	}
	return "unsupported"
}

func (s definition) target() string {
	return strings.TrimPrefix(s.Ref, "#/components/schemas/")
}

func (d *document) resolve(s definition) definition {
	if s.Ref == "" {
		return s
	}
	return d.Components.Schemas[s.target()]
}

func main() {
	spec := flag.String("spec", ".forge-openapi.json", "Path to the local Forge OpenAPI JSON document")
	out := flag.String("out", "internal/provider/collections_gen.go", "Destination for collection definitions")
	coverage := flag.String("coverage", "API-COVERAGE.md", "Destination for the operation and field inventory")
	flag.Parse()
	raw, err := os.ReadFile(*spec)
	if err != nil {
		log.Fatal(err)
	}
	var doc document
	if err := json.Unmarshal(raw, &doc); err != nil {
		log.Fatal(err)
	}
	code, err := doc.generate()
	if err != nil {
		log.Fatal(err)
	}
	inventory, err := doc.coverage(raw)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(*coverage, inventory, 0644); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(*out, code, 0644); err != nil {
		log.Fatal(err)
	}
}

func (d *document) generate() ([]byte, error) {
	var out bytes.Buffer
	out.WriteString("// Code generated by go run ./internal/apigen from Forge OpenAPI. DO NOT EDIT.\n\npackage provider\n\n")
	out.WriteString("import \"github.com/hashicorp/terraform-plugin-framework/datasource\"\n\n")
	out.WriteString("var collectionQueries = map[string]collectionQuery{\n")
	models := map[string]definition{}
	seen := map[string]bool{}
	for _, route := range slices.Sorted(maps.Keys(d.Paths)) {
		op := d.Paths[route]["get"]
		data := op.Responses["200"].Content["application/vnd.api+json"].Schema.Properties["data"]
		if data.kind() != "array" {
			continue
		}
		names, ok := collectionNames[op.ID]
		if !ok || data.Items == nil || data.Items.Ref == "" || seen[names[0]] {
			return nil, fmt.Errorf("unmapped or duplicate collection %s (%s)", op.ID, route)
		}
		seen[names[0]] = true
		model := data.Items.target()
		models[model] = d.resolve(*data.Items)
		var filters, sorts, includes, selectors []string
		pages := false
		for _, p := range op.Parameters {
			switch {
			case p.In == "path":
				key := pathNames[p.Name]
				if key == "" {
					return nil, fmt.Errorf("unmapped path parameter %s", p.Name)
				}
				route = strings.ReplaceAll(route, "{"+p.Name+"}", "{"+key+"}")
				selectors = append(selectors, key)
			case p.Name == "page[size]":
				pages = true
			case p.Name == "page[cursor]":
			case strings.HasPrefix(p.Name, "filter["):
				filters = append(filters, strings.TrimSuffix(strings.TrimPrefix(p.Name, "filter["), "]"))
			case p.Name == "sort" || p.Name == "include":
				if p.Schema.Items == nil {
					return nil, fmt.Errorf("missing options for %s on %s", p.Name, route)
				}
				for _, option := range p.Schema.Items.Enum {
					name := fmt.Sprint(option)
					if p.Name == "sort" {
						sorts = append(sorts, name)
					} else if !strings.HasSuffix(name, "Count") && !strings.HasSuffix(name, "Exists") {
						includes = append(includes, name)
					}
				}
			default:
				return nil, fmt.Errorf("unmapped parameter %s on %s", p.Name, route)
			}
		}
		fmt.Fprintf(&out, "%q:{ route:%q, model:%q, result:%q, pageSize:%t,", names[0], "/api"+route, model, names[1], pages)
		for _, opt := range []struct {
			name   string
			values []string
		}{{"selectors", selectors}, {"filters", filters}, {"sorts", sorts}, {"includes", includes}} {
			if len(opt.values) > 0 {
				fmt.Fprintf(&out, "%s:%#v,", opt.name, opt.values)
			}
		}
		out.WriteString("},\n")
	}
	if len(seen) != len(collectionNames) {
		return nil, fmt.Errorf("expected %d Forge collections, found %d", len(collectionNames), len(seen))
	}
	out.WriteString("}\n\n")
	if err := d.writeSourceScopes(&out); err != nil {
		return nil, err
	}
	if err := d.writeModels(&out, models); err != nil {
		return nil, err
	}
	out.WriteString("\nfunc collectionDataSources() []func() datasource.DataSource {\nreturn []func() datasource.DataSource{\n")
	for _, name := range slices.Sorted(maps.Keys(seen)) {
		fmt.Fprintf(&out, "New%sDataSource,\n", camel(name))
	}
	out.WriteString("}\n}\n")
	for _, name := range slices.Sorted(maps.Keys(seen)) {
		fmt.Fprintf(&out, "\nfunc New%sDataSource() datasource.DataSource { return newCollectionDataSource(%q) }\n", camel(name), name)
	}
	return format.Source(out.Bytes())
}

func camel(name string) string {
	var out strings.Builder
	for part := range strings.SplitSeq(name, "_") {
		switch part {
		case "ssl", "ssh", "php", "vpc", "vpcs", "npm":
			out.WriteString(strings.ToUpper(part))
		default:
			out.WriteString(strings.ToUpper(part[:1]) + part[1:])
		}
	}
	return out.String()
}

var lowerUpper = regexp.MustCompile(`([a-z0-9])([A-Z])`)

func snake(name string) string {
	return strings.ToLower(lowerUpper.ReplaceAllString(name, "${1}_${2}"))
}

func (d *document) writeModels(out *bytes.Buffer, models map[string]definition) error {
	// Related objects are included only one level deep. Avoid recursive site /
	// latestDeployment / site schemas and avoid materializing unrelated data.
	for _, key := range slices.Sorted(maps.Keys(models)) {
		model := models[key]
		for _, link := range model.Properties["relationships"].Properties {
			name, _ := relationshipTarget(link)
			if name == "" {
				return fmt.Errorf("unrecognized relationship on %s", key)
			}
			models[name] = d.Components.Schemas[name]
		}
	}
	out.WriteString("var collectionModels = map[string]collectionModel{\n")
	for _, name := range slices.Sorted(maps.Keys(models)) {
		model := models[name]
		attributes := model.Properties["attributes"].Properties
		if len(attributes) == 0 {
			return fmt.Errorf("missing resource fields on %s", name)
		}
		fmt.Fprintf(out, "%q:{fields: []collectionField{\n", name)
		if err := d.writeFields(out, name, attributes); err != nil {
			return err
		}
		out.WriteString("},")
		links := model.Properties["relationships"].Properties
		if len(links) > 0 {
			out.WriteString("relations: []collectionRelation{\n")
			for _, key := range slices.Sorted(maps.Keys(links)) {
				model, many := relationshipTarget(links[key])
				tfName := snake(key)
				id := tfName + "_id"
				if many {
					id = strings.TrimSuffix(tfName, "s") + "_ids"
				}
				if _, exists := attributes[id]; exists {
					id = ""
				}
				fmt.Fprintf(out, "{name:%q,wire:%q,model:%q,many:%t,id:%q},\n", tfName, key, model, many, id)
			}
			out.WriteString("},")
		}
		out.WriteString("},\n")
	}
	out.WriteString("}\n")
	return nil
}

func relationshipTarget(s definition) (string, bool) {
	data := s.Properties["data"]
	if data.Items != nil {
		return strings.TrimSuffix(data.Items.target(), "Identifier"), true
	}
	if len(data.AnyOf) > 0 {
		data = data.AnyOf[0]
	}
	return strings.TrimSuffix(data.target(), "Identifier"), false
}

// Passwords and package tokens are deliberately absent from inventories.
// Sensitive operational contents need an explicit include_sensitive opt-in.
func secretField(model, key string) bool {
	switch key {
	case "script", "output", "error_output", "command", "deployment_script", "deployment_url", "healthcheck_url", "ping_url", "content":
		return true
	case "url":
		return model == "DeploymentWebhookResource"
	}
	return false
}

func (d *document) writeFields(out *bytes.Buffer, model string, fields map[string]definition) error {
	for _, key := range slices.Sorted(maps.Keys(fields)) {
		if key == "password" || key == "token" || key == "id" && model == "ServerResource" {
			continue
		}
		field := d.resolve(fields[key])
		name := snake(key)
		if key == "provider" {
			name = "cloud_provider"
			if model == "SiteResource.repository" {
				name = "source_control_provider"
			}
		}
		fmt.Fprintf(out, "{name:%q,", name)
		if name != key {
			fmt.Fprintf(out, "wire:%q,", key)
		}
		if secretField(model, key) {
			out.WriteString("sensitive:true,")
		}
		kind := field.kind()
		if len(field.AnyOf) > 0 {
			kind = d.resolve(field.AnyOf[0]).kind()
		}
		if model == "SiteResource" && key == "php_version" && kind == "null" {
			kind = "string"
		}
		if model == "LoadBalancingNodeResource" && key == "server_id" && kind == "" {
			kind = "integer"
		}
		var nested map[string]definition
		switch kind {
		case "string", "integer", "boolean", "number":
		case "object":
			nested = field.Properties
			if len(nested) == 0 {
				var extra definition
				if err := json.Unmarshal(field.Additional, &extra); err != nil || extra.kind() != "string" {
					return fmt.Errorf("unsupported map %s.%s", model, key)
				}
				kind = "map"
			}
		case "array":
			if field.Items == nil {
				return fmt.Errorf("unsupported array %s.%s", model, key)
			}
			nested = field.Items.Properties
			switch {
			case len(nested) > 0:
				kind = "objects"
			case key == "database_ids":
				kind = "integers"
			case field.Items.kind() == "string" || key == "aliases":
				kind = "strings"
			default:
				return fmt.Errorf("unsupported list %s.%s", model, key)
			}
		default:
			return fmt.Errorf("unsupported field %s.%s (type %s)", model, key, strconv.Quote(kind))
		}
		fmt.Fprintf(out, "kind:%q,", kind)
		if len(nested) > 0 {
			out.WriteString("children:[]collectionField{\n")
			if err := d.writeFields(out, model+"."+key, nested); err != nil {
				return err
			}
			out.WriteString("},")
		}
		out.WriteString("},\n")
	}
	return nil
}
