package provider

import (
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// Plan through the protocol so that the warning and the schema's replacement
// rules are checked together.
func TestSiteReplacementWarning(t *testing.T) {
	const name, downtime = "name", "zero_downtime_deployments"
	server, err := testAccProtoV6ProviderFactories()["laravelforge"]()
	if err != nil {
		t.Fatal(err)
	}
	schema, err := server.GetProviderSchema(t.Context(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	checkProtocolDiagnostics(t, schema.Diagnostics)
	block := schema.ResourceSchemas["laravelforge_site"]
	typ := block.ValueType()
	object := func(fields map[string]tftypes.Value) tftypes.Value {
		all := map[string]tftypes.Value{}
		for _, a := range block.Block.Attributes {
			all[a.Name] = tftypes.NewValue(a.Type, nil)
		}
		for k, v := range map[string]tftypes.Value{
			"organization": tftypes.NewValue(tftypes.String, "test"),
			"server_id":    tftypes.NewValue(tftypes.Number, 7),
			"type":         tftypes.NewValue(tftypes.String, "php"),
		} {
			all[k] = v
		}
		for k, v := range fields {
			all[k] = v
		}
		return tftypes.NewValue(typ, all)
	}
	text := func(v any) tftypes.Value { return tftypes.NewValue(tftypes.String, v) }
	flag := func(v any) tftypes.Value { return tftypes.NewValue(tftypes.Bool, v) }
	missing := tftypes.NewValue(typ, nil)
	existing := map[string]tftypes.Value{
		"id": tftypes.NewValue(tftypes.Number, 9), name: text("app.test"), downtime: flag(false),
	}
	type fields = map[string]tftypes.Value
	for title, tc := range map[string]struct {
		config           fields
		create, destroy  bool
		replaced, warned []string
	}{
		"omitted":               {config: fields{}},
		"unchanged":             {config: fields{name: text("app.test"), downtime: flag(false)}},
		"update in place":       {config: fields{name: text("app.test"), "php_version": text("php85")}},
		"renamed":               {config: fields{name: text("next.test")}, warned: []string{name}},
		"unknown name":          {config: fields{name: text(tftypes.UnknownValue)}, warned: []string{name}},
		"zero downtime":         {config: fields{name: text("app.test"), downtime: flag(true)}, warned: []string{downtime}},
		"both":                  {config: fields{name: text("next.test"), downtime: flag(true)}, warned: []string{name, downtime}},
		"replaced by isolation": {config: fields{name: text("app.test"), "is_isolated": flag(true)}, replaced: []string{"is_isolated"}},
		"create":                {config: fields{name: text("next.test"), downtime: flag(true)}, create: true},
		"destroy":               {config: fields{}, destroy: true},
	} {
		t.Run(title, func(t *testing.T) {
			prior, config, proposed := object(existing), object(tc.config), missing
			if tc.create {
				prior, proposed = missing, config
			} else if !tc.destroy {
				// Like the CLI, carry over the prior value of omitted computed attributes.
				merged := fields{}
				for _, set := range []fields{existing, tc.config} {
					for k, v := range set {
						merged[k] = v
					}
				}
				proposed = object(merged)
			}
			values := make([]*tfprotov6.DynamicValue, 0, 3)
			for _, v := range []tftypes.Value{prior, config, proposed} {
				value, err := tfprotov6.NewDynamicValue(typ, v)
				if err != nil {
					t.Fatal(err)
				}
				values = append(values, &value)
			}
			plan, err := server.PlanResourceChange(t.Context(), &tfprotov6.PlanResourceChangeRequest{
				TypeName: "laravelforge_site", PriorState: values[0], Config: values[1], ProposedNewState: values[2],
			})
			if err != nil {
				t.Fatal(err)
			}
			checkProtocolDiagnostics(t, plan.Diagnostics)
			var warned, replaced []string
			for _, d := range plan.Diagnostics {
				field := string(d.Attribute.Steps()[0].(tftypes.AttributeName))
				warned = append(warned, field)
				for _, want := range []string{"cannot change " + field, "deletes the site", "deployments", "certificates", "environment file", "prevent_destroy"} {
					if !strings.Contains(d.Detail, want) {
						t.Errorf("warning for %s does not mention %q: %s", field, want, d.Detail)
					}
				}
			}
			for _, p := range plan.RequiresReplace {
				replaced = append(replaced, string(p.Steps()[0].(tftypes.AttributeName)))
			}
			slices.Sort(warned)
			slices.Sort(replaced)
			if !slices.Equal(warned, tc.warned) {
				t.Errorf("warned about %v, expected %v", warned, tc.warned)
			}
			if want := append(slices.Clone(tc.warned), tc.replaced...); !slices.Equal(replaced, want) {
				t.Errorf("replacement paths %v, expected %v", replaced, want)
			}
		})
	}
}
