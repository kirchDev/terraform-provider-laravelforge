package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

func configured(v attr.Value) bool {
	return v != nil && !v.IsNull() && !v.IsUnknown()
}

// requestFields receives an explicit allowlist of API field names. Null and
// computed values are omitted, while explicit false, zero and [] are sent.
func requestFields(fields map[string]attr.Value) (map[string]any, error) {
	out := make(map[string]any, len(fields))
	for name, value := range fields {
		if !configured(value) {
			continue
		}
		v, err := forgeValue(value)
		if err != nil {
			return nil, fmt.Errorf("invalid %s: %w", name, err)
		}
		out[name] = v
	}
	return out, nil
}

func forgeValue(value attr.Value) (any, error) {
	if !configured(value) {
		return nil, fmt.Errorf("expected a known, non-null element")
	}
	switch v := value.(type) {
	case types.String:
		return v.ValueString(), nil
	case types.Int64:
		return v.ValueInt64(), nil
	case types.Bool:
		return v.ValueBool(), nil
	case types.Object:
		return requestFields(v.Attributes())
	case interface{ Elements() []attr.Value }:
		items := v.Elements()
		values := make([]any, len(items))
		for i, item := range items {
			converted, err := forgeValue(item)
			if err != nil {
				return nil, fmt.Errorf("element %d: %w", i, err)
			}
			values[i] = converted
		}
		return values, nil
	default:
		return nil, fmt.Errorf("unsupported attribute type %T", value)
	}
}

// A changed computed fallback does not mean that the operator wants to
// overwrite it. Select only configured changes when issuing a partial PUT.
func changedFields(want, prior map[string]attr.Value) (map[string]any, error) {
	changes := make(map[string]attr.Value)
	for name, value := range want {
		if configured(value) && !value.Equal(prior[name]) {
			changes[name] = value
		}
	}
	return requestFields(changes)
}

func enumDiagnostic(d *diag.Diagnostics, name string, value types.String, choices ...string) {
	if configured(value) && !slices.Contains(choices, value.ValueString()) {
		d.AddAttributeError(path.Root(name), "Unsupported Forge value", "Choose one of "+strings.Join(choices, ", ")+".")
	}
}

func checkPHPVersion(d *diag.Diagnostics, value types.String) {
	enumDiagnostic(d, "php_version", value, "php5", "php56-old", "php56", "php70", "php71", "php72", "php73", "php74", "php80", "php81", "php82", "php83", "php84", "php85", "php86")
}

// tagSet resolves only the identifiers attached to this entity. A compound
// response can contain tags for other entities sharing the same page.
func tagSet(ctx context.Context, item client.RawResource, prior types.Set) (types.Set, error) {
	ids, err := orgRelationshipIDs(item, "tags")
	if err != nil {
		return types.SetNull(types.StringType), err
	}
	if ids == nil {
		if configured(prior) {
			return prior, nil
		}
		return types.SetNull(types.StringType), nil
	}
	names := make(map[string]string, len(ids))
	for _, id := range ids {
		names[id] = ""
	}
	for _, linked := range item.Included {
		if _, needed := names[linked.ID]; linked.Type != "tags" || !needed {
			continue
		}
		var tag struct {
			Name string `json:"name"`
		}
		if err := linked.Decode(&tag); err != nil {
			return types.SetNull(types.StringType), err
		}
		names[linked.ID] = tag.Name
	}
	result := make([]string, len(ids))
	for i, id := range ids {
		if names[id] == "" {
			// Tag IDs alone cannot produce a complete set of names. A lookup
			// remains useful without tags. Do not clear managed names on refresh.
			if !configured(prior) {
				return types.SetNull(types.StringType), nil
			}
			return types.SetNull(types.StringType), fmt.Errorf("missing included tag in Forge response")
		}
		result[i] = names[id]
	}
	return orgStringSet(ctx, result)
}

func relatedID(item client.RawResource, name string) (types.String, error) {
	link, ok := item.Relationships[name]
	if !ok || len(link.Data) == 0 || string(link.Data) == "null" {
		return types.StringNull(), nil
	}
	var target struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(link.Data, &target); err != nil || target.ID == "" {
		return types.StringNull(), fmt.Errorf("invalid Forge %s relationship", name)
	}
	return types.StringValue(target.ID), nil
}

// Preserve the configured spelling when Forge normalizes a file's line
// endings or adds a final newline. Other whitespace remains significant.
func sameFileContents(expected, actual string) bool {
	normalize := func(s string) string {
		return strings.TrimSuffix(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	}
	return normalize(expected) == normalize(actual)
}

func sameServerCommand(before, after string) bool {
	if sameFileContents(before, after) {
		return true
	}
	// Ignore trailing unescaped horizontal whitespace on a single line.
	// Preserve escaped spaces, script bodies and internal argument spacing.
	if strings.ContainsAny(before+after, "\r\n") {
		return false
	}
	trimmed := strings.TrimRight(before, " \t")
	return !strings.HasSuffix(trimmed, "\\") && trimmed == strings.TrimRight(after, " \t")
}
