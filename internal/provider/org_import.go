package provider

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
)

func validOrgSegment(s string) bool {
	return s != "" && s == strings.TrimSpace(s) && s != "." && s != ".." && !strings.ContainsAny(s, "/\\") && strings.IndexFunc(s, unicode.IsControl) < 0
}

func orgNumericID(s string) (int64, error) {
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id < 1 || strings.HasPrefix(s, "+") {
		return 0, fmt.Errorf("expected a positive numeric Forge ID")
	}
	return id, nil
}

// Validate every component before setting any attributes on the imported state.
func importOrgIDs(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse, fields ...string) {
	parts := strings.Split(req.ID, "/")
	if len(parts) != len(fields)+1 || !validOrgSegment(parts[0]) {
		resp.Diagnostics.AddError("Invalid import ID", "Expected organization/"+strings.Join(fields, "/")+".")
		return
	}
	ids := make([]int64, len(fields))
	for i, field := range fields {
		id, err := orgNumericID(parts[i+1])
		if err != nil {
			resp.Diagnostics.AddError("Invalid import ID", field+" must be a positive integer.")
			return
		}
		ids[i] = id
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("organization"), parts[0])...)
	for i, field := range fields {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(field), ids[i])...)
	}
}
