package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"html"
	"maps"
	"slices"
	"strings"
)

func code(s string) string {
	quote := strings.NewReplacer("|", "&#124;", "`", "&#96;", "\n", " ")
	return "`" + quote.Replace(html.EscapeString(s)) + "`"
}

func codeList(values []string) string {
	if len(values) == 0 {
		return "—"
	}
	out := make([]string, len(values))
	for i, value := range values {
		out[i] = code(value)
	}
	return strings.Join(out, ", ")
}

func sameScopes(a, b []string) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

func (op *operation) scopeNotes() (string, bool) {
	oauth := op.Security[0].OAuth2
	if sameScopes(oauth, op.Permissions) {
		return codeList(oauth), false
	}
	return "OAuth " + codeList(oauth) + "<br>x-permissions " + codeList(op.Permissions), true
}

func (op *operation) query() string {
	var names, filters []string
	for _, p := range op.Parameters {
		if p.In != "query" {
			continue
		}
		if strings.HasPrefix(p.Name, "filter[") {
			filters = append(filters, strings.TrimSuffix(strings.TrimPrefix(p.Name, "filter["), "]"))
			continue
		}
		name := code(p.Name)
		if p.Schema.Items != nil && len(p.Schema.Items.Enum) > 0 {
			var choices []string
			for _, choice := range p.Schema.Items.Enum {
				option := fmt.Sprint(choice)
				if p.Name == "sort" && strings.HasPrefix(option, "-") {
					continue
				}
				choices = append(choices, option)
			}
			name += " (" + codeList(choices) + ")"
		}
		names = append(names, name)
	}
	if len(filters) > 0 {
		names = append(names, "Filters "+codeList(filters))
	}
	if len(names) == 0 {
		return "—"
	}
	return strings.Join(names, "<br>")
}

func fieldShape(s definition) string {
	if ref := s.target(); ref != "" {
		return ref
	}
	if len(s.AnyOf) > 0 {
		var kinds []string
		for _, choice := range s.AnyOf {
			kinds = append(kinds, fieldShape(choice))
		}
		return strings.Join(kinds, " or ")
	}
	if s.Items != nil {
		return "list of " + fieldShape(*s.Items)
	}
	if len(s.Enum) > 0 && len(s.Enum) <= 12 {
		values := make([]string, len(s.Enum))
		for i, key := range s.Enum {
			values[i] = fmt.Sprint(key)
		}
		return strings.Join(values, " / ")
	}
	if kind := s.kind(); kind != "" && kind != "unsupported" {
		if bytes.Contains(s.Type, []byte(`"null"`)) && kind != "null" {
			return kind + "?"
		}
		return kind
	}
	return "unspecified"
}

type fieldInfo struct {
	shape    string
	required bool
}

// Combine request overlays before listing nested fields. For example, the
// server operation augments both hetzner and laravel in an inline allOf.
func (d *document) fieldIndex(schema definition) map[string]fieldInfo {
	fields := map[string]fieldInfo{}
	active := map[string]bool{}
	var collect func(definition, string)
	collect = func(s definition, prefix string) {
		if ref := s.Ref; ref != "" {
			// Recursive references still have a field of their named type.
			if active[ref] {
				return
			}
			active[ref] = true
			defer delete(active, ref)
		}
		s = d.resolve(s)
		for _, part := range s.AllOf {
			collect(part, prefix)
		}
		for key, prop := range s.Properties {
			name := prefix + key
			fields[name] = fieldInfo{shape: fieldShape(prop), required: fields[name].required || slices.Contains(s.Required, key)}
			if items := d.resolve(prop).Items; items != nil {
				prop = *items
				name += "[]"
			}
			if nested := d.resolve(prop); len(nested.Properties) > 0 || len(nested.AllOf) > 0 {
				collect(prop, name+".")
			}
		}
	}
	collect(schema, "")
	return fields
}

func (d *document) fields(schema definition) []string {
	fields := d.fieldIndex(schema)
	var result []string
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		label := name
		if fields[name].required {
			label += "*"
		}
		result = append(result, code(label)+" "+code(fields[name].shape))
	}
	return result
}

func (d *document) requestInventory(op operation) string {
	for _, mediaType := range []string{"application/json", "multipart/form-data"} {
		if body, ok := op.Body.Content[mediaType]; ok {
			request := strings.Join(d.fields(body.Schema), ", ")
			if mediaType == "multipart/form-data" {
				return "Multipart " + request
			}
			return request
		}
	}
	return "—"
}

func responseInventory(op operation, models map[string]bool) (string, error) {
	for _, status := range slices.Sorted(maps.Keys(op.Responses)) {
		if !strings.HasPrefix(status, "2") {
			continue
		}
		response := op.Responses[status]
		prefix := code(status) + " " + op.Mode
		if len(response.Content) == 0 {
			return prefix, nil
		}
		if _, ok := response.Content["text/csv"]; ok {
			return prefix + " CSV", nil
		}
		if obj, ok := response.Content["application/json"]; ok {
			return prefix + " " + codeList(slices.Sorted(maps.Keys(obj.Schema.Properties))), nil
		}
		data := response.Content["application/vnd.api+json"].Schema.Properties["data"]
		if data.Items != nil {
			prefix += " list"
			data = *data.Items
		}
		if data.Ref == "" {
			return "", fmt.Errorf("unknown response shape for %s", op.ID)
		}
		model := data.target()
		models[model] = true
		return prefix + " " + code(model), nil
	}
	return "", fmt.Errorf("missing success response for %s", op.ID)
}

func (entry binding) links() string {
	var links []string
	for _, name := range entry.resources {
		links = append(links, "R ["+code(name)+"](docs/resources/"+name+".md)")
	}
	for _, name := range entry.sources {
		links = append(links, "D ["+code(name)+"](docs/data-sources/"+name+".md)")
	}
	if entry.note != "" {
		links = append(links, entry.note)
	}
	return strings.Join(links, "<br>")
}

// Reject unmapped additions, stale operation IDs and documentation that
// describes a read-only data source as executing a mutation.
func (d *document) coverage(raw []byte) ([]byte, error) {
	catalog := bindings()
	resources, sources, models := map[string]bool{}, map[string]bool{}, map[string]bool{}
	var rows bytes.Buffer
	var operations, reads, manual, deprecated, differ int
	for _, route := range slices.Sorted(maps.Keys(d.Paths)) {
		methods := d.Paths[route]
		for _, method := range slices.Sorted(maps.Keys(methods)) {
			op := methods[method]
			entry, ok := catalog[op.ID]
			if !ok || op.ID == "" {
				return nil, fmt.Errorf("unmapped or duplicate operation %q on %s %s", op.ID, method, route)
			}
			if len(op.Security) != 1 || op.Security[0].OAuth2 == nil {
				return nil, fmt.Errorf("review changed security scheme on %s", op.ID)
			}
			if (method == "get") != (len(entry.sources) > 0) {
				return nil, fmt.Errorf("unexpected read mapping for %s %s", method, op.ID)
			}
			if entry.note == "" && len(entry.sources)+len(entry.resources) == 0 {
				return nil, fmt.Errorf("missing mapping for %s", op.ID)
			}
			if len(op.Body.Content) > 0 && d.requestInventory(op) == "—" {
				return nil, fmt.Errorf("unknown request shape for %s", op.ID)
			}
			delete(catalog, op.ID)
			operations++
			if method == "get" {
				reads++
			} else if len(entry.resources) == 0 {
				manual++
			}
			for _, name := range entry.resources {
				resources[name] = true
			}
			for _, name := range entry.sources {
				sources[name] = true
			}
			response, err := responseInventory(op, models)
			if err != nil {
				return nil, err
			}
			scopes, different := op.scopeNotes()
			if different {
				differ++
			}
			title := code(strings.ToUpper(method) + " " + route)
			if op.Deprecated {
				title += " **Deprecated**"
				deprecated++
			}
			fmt.Fprintf(&rows, "| %s | %s | %s | %s | %s | %s |\n", title, entry.links(), scopes, op.query(), d.requestInventory(op), response)
		}
	}
	if len(catalog) > 0 {
		return nil, fmt.Errorf("operations removed from Forge API: %v", slices.Sorted(maps.Keys(catalog)))
	}
	var out bytes.Buffer
	out.WriteString("<!-- Code generated by go run ./internal/apigen from Forge OpenAPI. DO NOT EDIT. -->\n\n# Forge API coverage\n\n")
	fmt.Fprintf(&out, "The [official Forge OpenAPI document](https://forge.laravel.com/api/docs.openapi) uses OpenAPI %s and reports API version %s. Its SHA-256 is %s.\n\n", code(d.OpenAPI), code(d.Info.Version), code(fmt.Sprintf("%x", sha256.Sum256(raw))))
	fmt.Fprintf(&out, "The provider exposes **%d resources** and **%d data sources**. The specification covers **%d paths** and **%d operations**, including %d reads, %d operations used for desired state and %d excluded operations. Forge marks %d operations as deprecated in this document.\n\n", len(resources), len(sources), len(d.Paths), operations, reads, operations-reads-manual, manual, deprecated)
	out.WriteString("Use the [migration guide](MIGRATION.md) for aliases, write-only arguments, sensitive state and lifecycle boundaries. See [contributing](CONTRIBUTING.md) to reproduce this inventory. The [legacy API](https://forge.laravel.com/api-documentation) is deprecated. This provider uses the [organization-scoped API](https://laravel.com/forge/docs/api-reference/introduction).\n\n")
	out.WriteString("## Reading the inventory\n\n")
	out.WriteString("- Paths are relative to `https://forge.laravel.com/api`. R links to managed resources and D links to data sources. Names omit the common `laravelforge_` prefix. A link identifies a consumer of the operation, including aliases. Some resources use other reads to verify membership or enrich sparse responses.\n")
	out.WriteString("- Input and response fields use the API spelling. The linked provider schemas give the Terraform names, defaults, supported options and sensitive attributes. An asterisk marks a field required by its immediate object. A question mark denotes a nullable scalar. Forge may apply further conditional validation. An unspecified type has no explicit schema type.\n")
	out.WriteString("- Collection filters use the `filters` map. Prefix a sortable key with `-` for descending order. The provider follows cursor pages. Count and existence expansions without response fields are listed as API options only. Package credentials never appear in collection results. Operational content requires `include_sensitive` on lists that support it.\n")
	fmt.Fprintf(&out, "- Permissions come from the operation's `security.oauth2` and `x-permissions` entries. The %d operations where they disagree show both values. Forge does not document precedence between the two entries. A dash means no listed scope or field. It does not imply public access. A token is still required. A failed primary read is an error. Optional relationship enrichment may remain unavailable without invalidating the primary object.\n\n", differ)
	writeFieldMappings(&out)
	out.WriteString("## Operations\n\n| Method and path | Provider use | Documented permissions | Query options | Request fields | Success response |\n| --- | --- | --- | --- | --- | --- |\n")
	out.Write(rows.Bytes())
	out.WriteString("\n## Response fields\n\nEach JSON:API resource carries its own `id` and `type`. This table lists the fields inside `attributes` and the available relationships. A link without data supplies no IDs. Terraform may preserve configured inputs that Forge omits on read.\n\n| Resource | Attributes | Relationships |\n| --- | --- | --- |\n")
	for _, name := range slices.Sorted(maps.Keys(models)) {
		schema, ok := d.Components.Schemas[name]
		if !ok {
			return nil, fmt.Errorf("unresolved response schema %s", name)
		}
		attrs := d.fields(schema.Properties["attributes"])
		var links []string
		for _, key := range slices.Sorted(maps.Keys(schema.Properties["relationships"].Properties)) {
			target, many := relationshipTarget(schema.Properties["relationships"].Properties[key])
			if many {
				target += "[]"
			}
			links = append(links, key+" → "+target)
		}
		fmt.Fprintf(&out, "| %s | %s | %s |\n", code(name), strings.Join(attrs, ", "), codeList(links))
	}
	out.WriteString("\n## Named choices\n\nThese are the named enums published by Forge. Resource-specific validation and compatibility aliases are documented on each provider page.\n\n| Schema | Values |\n| --- | --- |\n")
	for _, name := range slices.Sorted(maps.Keys(d.Components.Schemas)) {
		choices := d.Components.Schemas[name].Enum
		if len(choices) == 0 {
			continue
		}
		values := make([]string, len(choices))
		for i, v := range choices {
			values[i] = fmt.Sprint(v)
		}
		fmt.Fprintf(&out, "| %s | %s |\n", code(name), codeList(values))
	}
	return out.Bytes(), nil
}

// Describe the authorization hints on the data source itself. The two
// OpenAPI fields occasionally disagree. Neither is a live access check.
func (d *document) writeSourceScopes(out *bytes.Buffer) error {
	catalog := bindings()
	notes := map[string]string{}
	for _, methods := range d.Paths {
		op, ok := methods["get"]
		if !ok {
			continue
		}
		if len(op.Security) != 1 || op.Security[0].OAuth2 == nil {
			return fmt.Errorf("review changed security scheme on %s", op.ID)
		}
		oauth := op.Security[0].OAuth2
		note := fmt.Sprintf("documentedScopes(%q)", strings.Join(oauth, ", "))
		if !sameScopes(oauth, op.Permissions) {
			note = fmt.Sprintf("documentedScopes(%q,%q)", strings.Join(oauth, ", "), strings.Join(op.Permissions, ", "))
		}
		for _, name := range catalog[op.ID].sources {
			if old, ok := notes[name]; ok && old != note {
				return fmt.Errorf("document the additional read permissions for %s", name)
			}
			notes[name] = note
		}
	}
	out.WriteString("var dataSourceAccess = map[string]string{\n")
	for _, name := range slices.Sorted(maps.Keys(notes)) {
		fmt.Fprintf(out, "%q:%s,\n", name, notes[name])
	}
	out.WriteString("}\n\n")
	return nil
}
