package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

func serverItemReady(status string) (bool, error) {
	switch strings.ToLower(status) {
	case "pending", "creating", "installing", "updating", "syncing", "provisioning", "starting", "restarting", "enabling", "disabling", "stopping", "restoring", "renewing", "uninstalling", "connecting", "securing", "backoff", "unknown":
		return false, nil
	case "fatal", "failed", "failed-unknown", "failed-runner", "error", "removing", "deleting":
		return false, fmt.Errorf("resource failed or is being removed in Forge")
	}
	return true, nil
}

const pendingCreationKey = "forge_pending_creation"

// Private values must be valid JSON. Preserve the original true marker for
// the first read. Only an unconfirmed Supervisor write needs its own retry
// on a later update because Forge never returns the custom configuration.
type confirmationPhase string

const (
	pendingInitial    confirmationPhase = "true"
	pendingAction     confirmationPhase = `"action"`
	pendingSupervisor confirmationPhase = `"supervisor"`
)

// A newly allocated ID may not be visible on a confirmation GET yet.
// Keep 404 out of InterruptedRead and never mistake a failed write or a
// missing ownership lookup for an interrupted confirmation.
func confirmationInterrupted(err error) bool {
	return client.InterruptedRead(err) || client.NotFound(err) && client.RequestFailed(err, http.MethodGet)
}

// A failed Create with a non-null state taints the accepted object. Use
// this only for an interrupted read after an unambiguous positive ID.
// Rejected writes, invalid responses and terminal statuses remain errors.
func retainAcceptedCreate(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse, id types.Int64, status types.String, err error, next string) bool {
	return retainInterruptedConfirmation(ctx, req, resp, id, status, err, pendingInitial, next)
}

func retainInterruptedConfirmation(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse, id types.Int64, status types.String, err error, phase confirmationPhase, next string) bool {
	// A conflicting asynchronous acknowledgement can only be raised by
	// a follow-up PUT on a resource already identified in a matching GET.
	conflict := phase != pendingInitial && errors.Is(err, client.ErrConflictingUpdate)
	if id.ValueInt64() < 1 || (!conflict && !confirmationInterrupted(err)) {
		return false
	}
	// No API calls below. Finish writing local state even if the poll was
	// cancelled. A sparse GET may already have overwritten required inputs
	// in the resource model, so start from the original typed plan.
	ctx = context.WithoutCancel(ctx)
	raw, transformErr := tftypes.Transform(req.Plan.Raw, func(p *tftypes.AttributePath, v tftypes.Value) (tftypes.Value, error) {
		if !v.IsKnown() {
			return tftypes.NewValue(v.Type(), nil), nil
		}
		// Write-only values normally appear only in Config. Explicitly exclude
		// them here too, including credentials nested inside lists.
		if _, ok := p.LastStep().(tftypes.AttributeName); ok && !v.IsNull() {
			a, lookupErr := req.Plan.Schema.AttributeAtTerraformPath(ctx, p)
			if lookupErr != nil {
				return v, lookupErr
			}
			if a != nil && a.IsWriteOnly() {
				return tftypes.NewValue(v.Type(), nil), nil
			}
		}
		return v, nil
	})
	if transformErr != nil {
		resp.Diagnostics.AddError("Unable to record accepted Forge resource", fmt.Sprintf("Forge accepted ID %d. Inspect and import it before retrying.", id.ValueInt64()))
		return true
	}
	resp.State.Raw = raw
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
	if configured(status) && status.ValueString() != "" {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("status"), status)...)
	}
	if resp.Private != nil {
		resp.Diagnostics.Append(resp.Private.SetKey(ctx, pendingCreationKey, []byte(phase))...)
	}
	summary := "Forge creation not yet confirmed"
	detail := fmt.Sprintf("Forge accepted ID %d, but confirmation stopped (%s).", id.ValueInt64(), err)
	if phase != pendingInitial {
		summary = "Forge follow-up action not yet confirmed"
		if conflict {
			detail = fmt.Sprintf("The follow-up PUT for ID %d returned a conflicting resource ID. No further action was attempted. Verify the original resource and settings in Forge.", id.ValueInt64())
		} else {
			detail = fmt.Sprintf("Forge accepted a follow-up action for ID %d, but the confirmation read stopped (%s). The requested settings have not been verified.", id.ValueInt64(), err)
		}
	}
	detail += " The ID and configured inputs have been retained. Wait for Forge and run a fresh plan before managing dependent resources. Do not submit a second creation request."
	if next != "" {
		detail += " " + next
	}
	resp.Diagnostics.AddWarning(summary, detail)
	return true
}

func pendingConfirmation(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) confirmationPhase {
	if req.Private == nil {
		return ""
	}
	pending, d := req.Private.GetKey(ctx, pendingCreationKey)
	resp.Diagnostics.Append(d...)
	return confirmationPhase(pending)
}

// A propagation 404 must never turn a known creation into a second POST.
// Once Forge returns a terminal status for this ID, publish it through the
// normal read path so the operator can still inspect or destroy the object.
func retainPendingRead(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse, status types.String, readErr error, extra ...types.String) bool {
	return retainCheckedRead(ctx, req, resp, true, status, readErr, extra...)
}

// Sparse attributes are acceptable while a known creation is in progress.
// Once it finishes, clearing a required identifier would force a replacement.
// Reject that response before releasing the binding or publishing any drift.
func retainCheckedRead(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse, complete bool, status types.String, readErr error, extra ...types.String) bool {
	pending := pendingConfirmation(ctx, req, resp) != ""
	if resp.Diagnostics.HasError() {
		return true
	}
	if readErr != nil {
		if !pending || !client.NotFound(readErr) {
			return false
		}
		resp.State = req.State
		resp.Diagnostics.AddError("Unable to confirm accepted Forge resource", "Forge returned 404 while creation or a follow-up action was unconfirmed. Verify the ID, scope and permissions in Forge, then refresh again. Only if the object is confirmed gone, back up state securely and remove the matching binding.")
		return true
	}
	if !pending && complete {
		return false
	}
	ready := true
	for _, observed := range append([]types.String{status}, extra...) {
		done, err := serverItemReady(observed.ValueString())
		if err != nil {
			ready = true
			if !complete {
				break
			}
			var id types.Int64
			resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
			if id.ValueInt64() < 1 {
				resp.Diagnostics.AddError("Invalid pending Forge resource ID", "Check the resource identity in Forge before changing its state.")
				return true
			}
			resp.Diagnostics.AddWarning("Forge resource reached a terminal status", fmt.Sprintf("Forge returned status %q for ID %d. The ID is retained. Inspect the resource in Forge and review a fresh plan before retrying settings or explicitly replacing or destroying it.", observed.ValueString(), id.ValueInt64()))
			break
		}
		ready = ready && done
	}
	if !complete && (!pending || ready) {
		resp.State = req.State
		resp.Diagnostics.AddError("Incomplete Forge resource", "Forge returned the expected ID without the required identifying attributes. Check the object in Forge and refresh again before making changes.")
		return true
	}
	if ready {
		if resp.Private != nil {
			resp.Diagnostics.Append(resp.Private.SetKey(ctx, pendingCreationKey, nil)...)
		}
		return false
	}
	retainProvisioningState(ctx, req, resp, status)
	return true
}

func retainProvisioningState(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse, status types.String) {
	resp.State = req.State
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("status"), status)...)
	resp.Diagnostics.AddWarning("Forge resource still provisioning", "The previous configuration is retained until Forge confirms the resource status. Wait for completion and run plan and apply again to reconcile any outstanding settings.")
}
