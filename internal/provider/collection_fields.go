package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

type collectionModel struct {
	fields    []collectionField
	relations []collectionRelation
}

type collectionField struct {
	name, wire, kind string
	sensitive        bool
	children         []collectionField
}

type collectionRelation struct {
	name, wire, model, id string
	many                  bool
}

func (m collectionModel) sensitive(includes []string) bool {
	for _, field := range m.fields {
		if field.sensitive {
			return true
		}
	}
	for _, link := range m.relations {
		if slices.Contains(includes, link.wire) && collectionModels[link.model].sensitive(nil) {
			return true
		}
	}
	return false
}

func (m collectionModel) resultSchema(includes []string) schema.ListNestedAttribute {
	attrs := m.attributes()
	for _, rel := range m.relations {
		if rel.id != "" {
			if rel.many {
				attrs[rel.id] = schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "IDs of related " + collectionLabel(rel.name) + "."}
			} else {
				attrs[rel.id] = schema.StringAttribute{Computed: true, MarkdownDescription: "ID of the related " + collectionLabel(rel.name) + "."}
			}
		}
		if !slices.Contains(includes, rel.wire) {
			continue
		}
		fields := collectionModels[rel.model].attributes()
		desc := "Related objects returned when `include` contains `" + rel.wire + "`."
		if rel.many {
			attrs[rel.name] = schema.ListNestedAttribute{Computed: true, MarkdownDescription: desc, NestedObject: schema.NestedAttributeObject{Attributes: fields}}
		} else {
			attrs[rel.name] = schema.SingleNestedAttribute{Computed: true, MarkdownDescription: desc, Attributes: fields}
		}
	}
	return schema.ListNestedAttribute{Computed: true, MarkdownDescription: "Matching Forge resources in API order.", NestedObject: schema.NestedAttributeObject{Attributes: attrs}}
}

func (m collectionModel) attributes() map[string]schema.Attribute {
	attrs := collectionAttributes(m.fields)
	attrs["id"] = schema.StringAttribute{Computed: true, MarkdownDescription: "JSON:API resource ID."}
	return attrs
}

func collectionLabel(name string) string {
	words := strings.Split(name, "_")
	for i, word := range words {
		switch word {
		case "id", "ip", "cpu", "db", "cidr", "cli", "fpm", "php", "ssh", "ssl", "url", "https", "ram", "ttl", "dns", "vpc":
			words[i] = strings.ToUpper(word)
		case "ids", "cpus", "vpcs":
			words[i] = strings.ToUpper(strings.TrimSuffix(word, "s")) + "s"
		case "org":
			words[i] = "organization"
		case "composer", "envoyer", "forge", "horizon", "inertia", "laravel", "nginx", "octane", "pulse", "redis", "reverb", "ubuntu":
			words[i] = strings.ToUpper(word[:1]) + word[1:]
		case "opcache":
			words[i] = "OPcache"
		}
	}
	return strings.Join(words, " ")
}

func collectionFieldDescription(name string) string {
	switch name {
	case "created_at":
		return "Creation timestamp."
	case "updated_at":
		return "Last update timestamp."
	case "started_at":
		return "Start timestamp."
	case "ended_at", "finished_at":
		return "Completion timestamp."
	case "is_ready":
		return "Whether provisioning has finished."
	case "quick_deploy":
		return "Whether pushes trigger deployments."
	case "deployment_retention":
		return "Number of releases retained for zero-downtime deployments."
	case "include_new_databases":
		return "Whether Forge adds new databases to this backup schedule."
	case "assume_role":
		return "Whether the storage provider uses an assumed IAM role."
	case "url":
		return "URL returned by Forge."
	}
	label := collectionLabel(name)
	return strings.ToUpper(label[:1]) + label[1:] + "."
}

func collectionAttributes(fields []collectionField) map[string]schema.Attribute {
	result := make(map[string]schema.Attribute, len(fields))
	for _, f := range fields {
		desc := collectionFieldDescription(f.name)
		if f.sensitive {
			desc += " Returned only when `include_sensitive` is true."
		}
		switch f.kind {
		case "string":
			result[f.name] = schema.StringAttribute{Computed: true, Sensitive: f.sensitive, MarkdownDescription: desc}
		case "boolean":
			result[f.name] = schema.BoolAttribute{Computed: true, MarkdownDescription: desc}
		case "integer":
			result[f.name] = schema.Int64Attribute{Computed: true, MarkdownDescription: desc}
		case "number":
			result[f.name] = schema.NumberAttribute{Computed: true, MarkdownDescription: desc}
		case "strings":
			result[f.name] = schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: desc}
		case "integers":
			result[f.name] = schema.ListAttribute{Computed: true, ElementType: types.Int64Type, MarkdownDescription: desc}
		case "map":
			result[f.name] = schema.MapAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: desc}
		case "object":
			result[f.name] = schema.SingleNestedAttribute{Computed: true, MarkdownDescription: desc, Attributes: collectionAttributes(f.children)}
		case "objects":
			result[f.name] = schema.ListNestedAttribute{Computed: true, MarkdownDescription: desc, NestedObject: schema.NestedAttributeObject{Attributes: collectionAttributes(f.children)}}
		}
	}
	return result
}

// Project only allowlisted keys before conversion to Terraform. Keeping JSON
// numbers in their original representation avoids rounding large provider IDs.
func projectCollection(fields []collectionField, raw json.RawMessage, sensitive bool) (map[string]any, error) {
	var source map[string]json.RawMessage
	if len(raw) > 0 && json.Unmarshal(raw, &source) != nil {
		return nil, fmt.Errorf("expected a Forge attributes object")
	}
	result := make(map[string]any, len(fields))
	for _, field := range fields {
		if field.sensitive && !sensitive {
			continue
		}
		key := field.wire
		if key == "" {
			key = field.name
		}
		value, ok := source[key]
		if !ok || bytes.Equal(value, []byte("null")) {
			continue
		}
		v, err := field.project(value, sensitive)
		if err != nil {
			return nil, fmt.Errorf("invalid Forge field %s: %w", field.name, err)
		}
		result[field.name] = v
	}
	return result, nil
}

func (f collectionField) project(raw json.RawMessage, sensitive bool) (any, error) {
	switch f.kind {
	case "object":
		return projectCollection(f.children, raw, sensitive)
	case "objects":
		var items []json.RawMessage
		if json.Unmarshal(raw, &items) != nil {
			return nil, fmt.Errorf("expected a list of objects")
		}
		values := make([]map[string]any, len(items))
		for i, item := range items {
			value, err := projectCollection(f.children, item, sensitive)
			if err != nil {
				return nil, err
			}
			values[i] = value
		}
		return values, nil
	case "integer":
		var number json.Number
		if json.Unmarshal(raw, &number) != nil {
			return nil, fmt.Errorf("expected an integer")
		}
		n, err := number.Int64()
		if err != nil {
			return nil, fmt.Errorf("expected a 64-bit integer")
		}
		return n, nil
	case "integers":
		var numbers []json.Number
		if json.Unmarshal(raw, &numbers) != nil {
			return nil, fmt.Errorf("expected a list of IDs")
		}
		ids := make([]int64, len(numbers))
		for i, v := range numbers {
			id, err := v.Int64()
			if err != nil {
				return nil, fmt.Errorf("invalid numeric ID")
			}
			ids[i] = id
		}
		return ids, nil
	case "strings":
		if f.name == "aliases" {
			var items []json.RawMessage
			if json.Unmarshal(raw, &items) != nil {
				return nil, fmt.Errorf("expected a list of aliases")
			}
			return aliasStrings(items), nil
		}
	case "string":
		if f.name == "url" && !f.sensitive {
			var value string
			if json.Unmarshal(raw, &value) != nil {
				return nil, fmt.Errorf("expected a URL")
			}
			return safeRepositoryURL(&value).ValueStringPointer(), nil
		}
	}
	return raw, nil
}

func (m collectionModel) resource(item client.RawResource, sensitive bool) (map[string]any, error) {
	if item.ID == "" {
		return nil, fmt.Errorf("missing JSON:API resource ID")
	}
	projected, err := projectCollection(m.fields, item.Attributes, sensitive)
	if err != nil {
		return nil, err
	}
	projected["id"] = item.ID
	return projected, nil
}

type resourceIdentifier struct {
	ID   string `json:"id"`
	Type string `json:"type"`
}

// The default read exposes relationship identifiers. Only expand objects
// explicitly requested, using both type and ID within the current page.
func (rel collectionRelation) add(row map[string]any, item client.RawResource, req collectionRequest) error {
	link, ok := item.Relationships[rel.wire]
	if !ok || len(link.Data) == 0 || bytes.Equal(link.Data, []byte("null")) {
		return nil
	}
	var ids []resourceIdentifier
	if rel.many {
		if json.Unmarshal(link.Data, &ids) != nil {
			return fmt.Errorf("invalid %s relationship list", rel.wire)
		}
	} else {
		var id resourceIdentifier
		if json.Unmarshal(link.Data, &id) != nil {
			return fmt.Errorf("invalid %s relationship", rel.wire)
		}
		ids = []resourceIdentifier{id}
	}
	keys := make([]string, len(ids))
	expand := slices.Contains(req.include, rel.wire)
	objects := make([]map[string]any, len(ids))
	for i, id := range ids {
		if id.ID == "" {
			return fmt.Errorf("missing related %s identifier", rel.wire)
		}
		keys[i] = id.ID
		if !expand {
			continue
		}
		for _, candidate := range item.Included {
			if candidate.ID != id.ID || candidate.Type != id.Type {
				continue
			}
			v, err := collectionModels[rel.model].resource(candidate, req.sensitive)
			if err != nil {
				return err
			}
			objects[i] = v
			break
		}
		if objects[i] == nil {
			return fmt.Errorf("missing included %s resource", rel.wire)
		}
	}
	if rel.id != "" {
		if rel.many {
			row[rel.id] = keys
		} else {
			row[rel.id] = keys[0]
		}
	}
	if expand {
		if rel.many {
			row[rel.name] = objects
		} else {
			row[rel.name] = objects[0]
		}
	}
	return nil
}

func (m collectionModel) result(ctx context.Context, includes []string, req collectionRequest, items []client.RawResource) (attr.Value, error) {
	rows := make([]map[string]any, len(items))
	for i, item := range items {
		row, err := m.resource(item, req.sensitive)
		if err != nil {
			return nil, fmt.Errorf("resource %d: %w", i+1, err)
		}
		for _, rel := range m.relations {
			if err := rel.add(row, item, req); err != nil {
				return nil, fmt.Errorf("resource %d: %w", i+1, err)
			}
		}
		rows[i] = row
	}
	// The protocol decoder fills absent optional fields with typed nulls.
	// Avoid echoing raw input or conversion errors containing sensitive data.
	encoded, err := json.Marshal(rows)
	if err != nil {
		return nil, fmt.Errorf("unable to encode the Forge collection")
	}
	typ := m.resultSchema(includes).GetType()
	value, err := tftypes.ValueFromJSONWithOpts(encoded, typ.TerraformType(ctx), tftypes.ValueFromJSONOpts{})
	if err != nil {
		return nil, fmt.Errorf("unexpected field type in the Forge collection")
	}
	result, err := typ.ValueFromTerraform(ctx, value)
	if err != nil {
		return nil, fmt.Errorf("invalid Terraform value for the Forge collection")
	}
	return result, nil
}
