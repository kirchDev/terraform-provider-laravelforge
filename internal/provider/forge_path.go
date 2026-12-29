package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

type pathStringValidator struct {
	description string
	valid       func(string) bool
}

func (v pathStringValidator) Description(context.Context) string         { return v.description }
func (v pathStringValidator) MarkdownDescription(context.Context) string { return v.description }
func (v pathStringValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if !v.valid(req.ConfigValue.ValueString()) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid Forge identifier", v.description)
	}
}

func segmentValidators() []validator.String {
	return []validator.String{pathStringValidator{
		description: "Specify a non-empty path segment without surrounding whitespace, slashes, control characters or dot segments.",
		valid:       validOrgSegment,
	}}
}

func numericStringIDValidators() []validator.String {
	return []validator.String{pathStringValidator{description: "Specify a positive decimal Forge ID.", valid: func(s string) bool { _, err := orgNumericID(s); return err == nil }}}
}

// A Composer repository or npm registry may contain a URL or subpath.
// Forge treats the entire value as one escaped parameter, including slashes.
func validCredentialSegment(raw string) bool {
	s := normalizeNpmRegistry(raw)
	return s != "" && s != "." && s != ".." && !strings.Contains(s, `\`) && strings.IndexFunc(raw, unicode.IsControl) < 0
}

func credentialValidators() []validator.String {
	return []validator.String{pathStringValidator{description: "Specify a repository or registry host, optionally including a scheme and path.", valid: validCredentialSegment}}
}

type positiveIDValidator struct{}

func (positiveIDValidator) Description(context.Context) string {
	return "Specify a positive numeric Forge ID."
}
func (v positiveIDValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}
func (v positiveIDValidator) ValidateInt64(ctx context.Context, req validator.Int64Request, resp *validator.Int64Response) {
	if !req.ConfigValue.IsNull() && !req.ConfigValue.IsUnknown() && req.ConfigValue.ValueInt64() < 1 {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid Forge ID", v.Description(ctx))
	}
}

func positiveIDValidators() []validator.Int64 { return []validator.Int64{positiveIDValidator{}} }

// Some Forge responses omit the JSON:API type. A contradictory type is
// different: equal numeric IDs can identify unrelated resources.
func readTypedResource(ctx context.Context, c *client.Client, endpoint string, kinds ...string) (client.RawResource, error) {
	item, err := c.GetResource(ctx, endpoint)
	if err != nil {
		return client.RawResource{}, err
	}
	if item.Type != "" && len(kinds) > 0 && !slices.Contains(kinds, item.Type) {
		return client.RawResource{}, fmt.Errorf("unexpected resource type in Forge response")
	}
	return item, nil
}

// Match the primary resource before using any attributes, especially before
// follow-up mutations. Singleton endpoints and lookups by slug or repository
// have different identifier semantics and use their own checks.
func readNumericItem(ctx context.Context, c *client.Client, endpoint string, expected types.Int64, attrs any, kinds ...string) error {
	item, err := readTypedResource(ctx, c, endpoint, kinds...)
	if err != nil {
		return err
	}
	if id, err := orgNumericID(item.ID); err != nil || id != expected.ValueInt64() {
		return fmt.Errorf("unexpected item ID in Forge response")
	}
	return item.Decode(attrs)
}

func readStringItem(ctx context.Context, c *client.Client, endpoint string, expected types.String, attrs any) error {
	raw, err := c.Get(ctx, endpoint, attrs)
	if err != nil {
		return err
	}
	if raw == "" || raw != expected.ValueString() {
		return fmt.Errorf("unexpected item ID in Forge response")
	}
	return nil
}
