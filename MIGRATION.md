# Upgrading from 0.3.x

This guide covers the changes on this branch. Pin a published release containing them before using its new arguments. Names below omit the `laravelforge_` prefix unless shown in HCL.

## Before the first plan

1. Save a protected state backup and preserve your provider lock file. Start with the **same configuration** and a normal refresh. Do not mix the provider upgrade with a server, site or certificate replacement.
2. Check root outputs and instance keys for the [new sensitive markings](#sensitive-values). Inspect any planned replacement before proceeding, especially for a [site](#updates-that-now-replace-an-object). The provider keeps existing addresses, import formats and scalar types. Some unsupported or ambiguous configurations now produce an actionable diagnostic.
3. Review the [operation inventory](API-COVERAGE.md) against the token and organization you intend to use. Account-specific behavior and live writes have not been verified. If an operation times out, [check the accepted ID and pending actions](#interrupted-creation) before considering another create.
4. Apply reviewed state changes, then plan again. Move deprecated addresses and switch secrets in separate steps. Old state versions, saved plans and logs may still contain secrets.

## Updates that now replace an object

0.3.1 planned an in-place update for the arguments below. Forge cannot change them on an existing object, so a different value now plans a replacement.

**Changing `site.name` or `site.zero_downtime_deployments` deletes the site in Forge and creates a new one. Its deployments, certificates and environment file are lost.** This can affect an unchanged configuration. If HCL says `zero_downtime_deployments = true` while Forge reports `false`, 0.3.1 showed an update on every plan that never took effect. The same configuration now plans to delete the site.

1. Before upgrading, set both arguments to the values Forge reports or remove them from HCL. An omitted argument does not cause a replacement.
2. Protect existing sites with `prevent_destroy`. A plan that would delete the site then fails. Keep the resource block in HCL, because removing it also removes this protection.
3. Look for the warning **Existing site will be deleted** in the first plan. Do not apply plans automatically during the upgrade.

```hcl
resource "laravelforge_site" "app" {
  # Existing arguments
  lifecycle {
    prevent_destroy = true
  }
}
```

These changes also plan a replacement now, without an extra warning:

| Argument                                                                        | Effect of a change                                                                                                                   |
| ------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------ |
| `daemon.processes`                                                              | Deletes the process and creates a new one.                                                                                           |
| `server_background_process.directory` and `server_background_process.processes` | Deletes the process and creates a new one.                                                                                           |
| `worker.directory`                                                              | Deletes the process and creates a new one.                                                                                           |
| `server_php_pool_config.user`                                                   | Manages the pool of the other user. Forge uses this value to select a pool, not to rename it. The previous pool file stays in place. |

## Interrupted creation

Forge may acknowledge a request before the object is ready. [External servers can take more than ten minutes](https://laravel.com/forge/docs/servers/laravel-vps). The provider waits up to 30 minutes for `server.is_ready` and uses the existing ten-minute limit for other creation polls. A shorter caller deadline can end the wait sooner.

If you see **Forge server confirmation interrupted**, **Forge creation not yet confirmed** or **Forge follow-up action not yet confirmed**, the provider has kept the ID from Forge. A warning allows Terraform to continue with the rest of the graph. Use a separate apply for dependencies that require a ready resource or a particular setting.

1. Leave the address and configuration in place. Check the ID in Forge and in state. During provisioning, configured inputs in state are the requested values. Computed fields may be incomplete.
2. Run a fresh plan with refresh enabled after Forge reports completion. Check the observed settings and apply only the remaining in-place changes. Keep write-only inputs available for these actions. Check for an empty plan afterward.
3. Investigate any unexpected replacement. If an object exists in Forge but its address is absent from state, verify its scope and import that object before retrying. Never import over an existing binding.

### Server creation before a ready read

Forge can accept the POST before any GET can confirm the server. Check which of these outcomes occurred before continuing.

- If Forge returned a valid server ID and a confirmation GET times out, loses its connection or returns 408, 429 or any 5xx, the provider keeps the ID with a warning. A 404 during the initial provisioning wait is polled until the deadline. The provider does not retry the POST.
- A denied, malformed or conflicting GET before the first matching `is_ready = true` read stops the apply. This includes a 401 or 403 **after earlier GETs reported `is_ready = false`**. Missing identifiers or a missing readiness flag also prevent confirmation.
- If the POST outcome is unknown or Forge returns no valid ID, inspect the organization in Forge to determine whether it created a server.

**If the address is absent from state, a new plan can propose another order.** Stop before applying it. Verify the original organization, ID, configuration and access in Forge. Import the intended server at the empty address using `organization/id`, then run a fresh plan. Never import over an existing binding.

### Ready servers with unconfirmed settings

Forge accepts `timezone`, `ip_address` and `private_ip_address` through a separate PUT after a matching read confirms `is_ready = true`. **Forge server settings not confirmed** names the affected fields and keeps the existing server bound. A rejected request, a lost connection or an invalid PUT response leaves the settings unverified. When the warning says the PUT was accepted, Forge acknowledged it but the following GET could not confirm all requested values.

A denied, malformed or mismatched response during this step cannot supply a different server ID or overwrite the verified state with another server's attributes. The provider keeps the configured inputs provisionally. A warning allows dependent resources to run in the same apply. Provision the server separately if those resources require verified settings.

Correct invalid input or permissions before continuing. Discard old plans. Refresh and review the plan. A partially successful PUT may leave only one field to update. An already effective change needs no update. A subsequent rejected update fails and leaves the server bound.

### Removing a stalled server

A server may remain at `is_ready = false` indefinitely, for example when a custom server's installation never ran. To abandon provisioning, verify the exact organization and server ID in Forge and in a protected state backup. **Deletion can destroy the machine and its data.**

If you need to keep a supported cloud server, set `preserve_at_provider = true` when creating it. After a CLI import or upgrade, check the saved state. For a confirmed server without this protection, review and apply the setting as a separate in-place update with no other changes. Editing HCL, importing with the CLI or refreshing alone does not save this choice.

The provider blocks changes to this option while confirmation is pending, including after an interrupted creation or an unconfirmed settings update. First review and save a complete refresh that confirms the same server is ready. The option is unavailable for custom servers and Laravel VPS. Deleting a Laravel VPS destroys its infrastructure.

A replacement also deletes the old server from Forge. Setting `true` on the replacement does not protect the old machine. **If the machine must survive, do not apply a deletion or replacement unless you have verified `true` in the previously saved state for the original organization and server ID.**

Check the organization, server ID and cloud account. Use Forge directly only if it explicitly offers to remove this server while keeping the machine. If preservation is unclear, stop. Verify both the removal in Forge and the continued existence of the correct machine at the cloud provider. Only then follow the [state recovery steps](#refresh-import-and-removal) for the removed Forge binding.

For a deliberate removal through the provider, follow these steps.

1. Reconcile dependencies carefully. Remove the intended server declaration and run a new plan with refresh enabled. Review a pure deletion of that exact server. Stop if the plan includes a creation or replacement.
2. On apply the provider reads the original server again at the saved organization and ID, even for a saved plan. A stalled server must have matching IDs, type `servers`, a consistent provider and server type, and an explicit `is_ready = false`. If this check fails or the server is now ready, the provider stops before DELETE. Check Forge and review a new plan.
3. Confirm the result in Forge before considering another order. If refresh keeps returning 404, follow the [state recovery steps](#refresh-import-and-removal).

While confirmation is pending, avoid `-refresh=false`, `-replace` and `taint`. The provider blocks replacement when the CLI passes the pending marker, including with `create_before_destroy`. A tainted instance can be planned as a new creation without that marker or the old ID. **Do not apply such a replacement.** If a taint was accidental, verify the binding and the actual server first. Back up state, clear only the unintended mark with [`terraform untaint ADDRESS`](https://developer.hashicorp.com/terraform/cli/commands/untaint) or [`tofu untaint ADDRESS`](https://opentofu.org/docs/cli/commands/untaint/), then review a fresh plan.

### Refresh, import and removal

Forge may briefly return 404 on a confirmation GET after it accepts a create or follow-up action. If Forge has already supplied a valid ID, the provider keeps it and warns. This also applies when Forge returns the team but its member list is temporarily unavailable. A failed membership lookup cannot establish that the team is gone.

While confirmation is pending, a 404 on refresh stops the plan and keeps the binding. A ready server with unconfirmed settings has this protection even when Forge rejected the settings PUT. A subsequent complete read of the same server exposes the actual settings. After that refresh is saved, a 404 on the server itself can again signal deletion.

A contradictory resource type or ID, a denied read or a final response missing identifying fields cannot confirm the object. For example, a database still installing may temporarily omit `name`. Once installation finishes, refresh requires a name and shows any real rename in the plan. Investigate an unexpected replacement before applying it.

If the object stays unavailable, check the organization, parent IDs, resource ID and token permissions. Confirm deletion independently in Forge. An invitation may already have been accepted. Only after confirming the object is gone, back up the state securely, verify the exact resource address and ID, and remove that binding through your normal state management process. A remaining declaration can then create a new object. Review the plan before applying it.

An imported server that Forge reports as `is_ready = false` has the same protection. Refresh warns and preserves the last configured name, addresses, timezone and tags while installation is in progress. A plan with no changes during this period does not confirm the settings. Wait until Forge reports readiness before applying changes. A first import lookup that finds no server has no prior provisioning state to preserve.

An asynchronous site or Supervisor PUT can return an empty acknowledgement or a job ID. If it explicitly identifies a different site or background process, the provider stops further actions and retains the original ID. Verify that object and its settings in Forge before applying further changes.

If Forge accepted a custom Supervisor configuration but its confirmation was interrupted, keep the same `config` or `config_wo` and revision available. After a successful refresh, the next apply resends the file in place. Removing that configuration still requires replacement because Forge cannot restore its generated file through an update.

For a background process, `unknown` and `backoff` leave an accepted start or stop unconfirmed. The recorded `running` value remains provisional. Wait for a stable status, then refresh. If the process is in the opposite state, the plan can reconcile it in place.

If a later refresh returns a matching object with a terminal status such as `fatal` or `failed`, the provider records the observed status, warns and clears the pending marker. Review the failure in Forge before choosing an in-place correction, replacement or removal. A refresh-only apply persists the observed status and clears the marker in saved state. A plan alone does not save that change.

For a load balancer that failed to install, Forge may have no backend endpoint. The provider keeps the known nodes until the site is ready. A site marked for removal cannot accept a new update. Check it in Forge before changing its configuration.

### Follow-up checks

| Resource                                                                             | What to check after a delayed confirmation                                                                                                                                                                                                                                                                           |
| ------------------------------------------------------------------------------------ | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `server`                                                                             | Wait for `is_ready` and check the settings listed in the warning.                                                                                                                                                                                                                                                    |
| `site`, `load_balancer_site`                                                         | Check installation, repository and balancing nodes. The site may still need its `deployment_retention` update.                                                                                                                                                                                                       |
| `server_background_process`, `daemon`, `worker`                                      | Forge does not return custom Supervisor files. If provisioning or confirmation of that PUT was interrupted, the next ready refresh schedules an in-place update with the configured file. A later interruption while starting or stopping a process preserves an already confirmed file. Check `running` separately. |
| `site_domain`, `ssl_certificate`                                                     | Check activation and the primary domain after refresh. A successful activation may leave only the promotion to apply. Complete external DNS or signing steps for the certificate.                                                                                                                                    |
| `database`, `database_user`, `server_backup_configuration`                           | Check installation and initial assignments. A sparse response while installing retains names and configured inputs.                                                                                                                                                                                                  |
| `firewall_rule`, `monitor`, `security_rule`, `server_ssh_key`, `server_php_version`  | Check the installed object and verify requested PHP defaults in Forge.                                                                                                                                                                                                                                               |
| `redirect_rule`, `webhook`, `scheduled_job`, `site_scheduled_job`, `org_team_invite` | Verify the retained ID before adding another rule, webhook, job or invitation.                                                                                                                                                                                                                                       |
| `nginx_template`, `recipe`, `team`, `site_heartbeat`, `org_storage_provider`         | Verify the object after an interrupted confirmation GET. For teams, also check members and invitations.                                                                                                                                                                                                              |

This recovery requires an unambiguous identity. A rejected creation, inconsistent identifier, malformed response or denied read still fails. A failed installation reported during the first poll and a rejected follow-up action other than the separate server settings PUT also remain errors. Inspect the resource before retrying or accepting a replacement plan.

For `org_role`, Forge creates the role first and takes its description in a separate PUT that also sends permissions. A failed PUT, failed permissions lookup or unexpected permission set stops the apply. Check effective access in Forge before assigning the role. Compare the returned ID with the current state and review any proposed replacement. If the role is missing from state, import `organization/role_id`. Never import over an existing binding. Team shares and role assignments also require explicit confirmation.

## Sensitive values

The following **existing attributes** now carry sensitive markings. This can break a plan even when the underlying values are unchanged. The table covers the upgrade from the prior schema. Additional sensitive attributes appear in the generated documentation.

| Type                        | Resource attributes       | Data source attributes |
| --------------------------- | ------------------------- | ---------------------- |
| `nginx_template`            | `content`                 | `content`              |
| `org_recipe_run`            | —                         | `output`               |
| `org_team_recipe_share`     | `script`                  | `script`               |
| `recipe`                    | `script`                  | `script`               |
| `server_background_process` | `config`                  | —                      |
| `server_log`                | —                         | `content`              |
| `server_php_cli_config`     | `config`, `configuration` | `configuration`        |
| `server_php_fpm_config`     | `configuration`           | `configuration`        |
| `server_php_pool_config`    | `config`, `configuration` | `configuration`        |
| `site_application_log`      | —                         | `content`              |
| `site_command`              | —                         | `command`              |
| `site_deploy_hook`          | `url`                     | `url`                  |
| `site_deploy_script`        | `content`                 | `content`              |
| `site_domain_nginx`         | `config`, `content`       | `content`              |
| `site_healthcheck`          | `healthcheck_endpoint`    | `healthcheck_endpoint` |
| `site_heartbeat`            | `ping_url`                | `ping_url`             |
| `site_laravel_maintenance`  | `secret`                  | —                      |
| `site_nginx`                | `config`                  | `config`               |
| `site_nginx_access_log`     | —                         | `content`              |
| `site_nginx_error_log`      | —                         | `content`              |
| `ssl_certificate`           | `certificate`             | —                      |
| `webhook`                   | `url`                     | `url`                  |

**Mark sensitive root outputs first.** Removing, renaming or narrowing an unmarked output can expose its saved value in the plan text, even if the new output contains only public fields. If possible, complete these steps before upgrading the provider. Keep each affected output's name and expression unchanged and add only `sensitive = true`.

```hcl
output "deploy_url" {
  value     = data.laravelforge_site_deploy_hook.app.url
  sensitive = true
}
```

1. Save a plan in a protected environment. Keep plan and state files, JSON output and logs private. The plan text can say `No changes.` even though the marking is still pending. Exit code 2 with `-detailed-exitcode` does not identify the change or authorize an apply.
2. Inspect the saved plan from a successful run. Apply that exact plan only if it marks the intended root outputs as sensitive, leaves their values unchanged and proposes no other actions.
3. After applying, confirm that the saved state shows `sensitive` as `true` for each original output name. Check the flags without printing `output` results or requesting individual values. Only then change, rename or remove outputs in a separate plan.

**Plan the upgrade with refresh enabled.** In a mock upgrade from 0.3.1, OpenTofu 1.13.14 reported the new sensitivity marking for `recipe.script` as `resource_drift`. The existing recipe's values were unchanged and `resource_changes` showed `no-op`. With `-refresh=false`, the same upgrade produced an unnecessary update plan. Never assume drift is harmless. Compare resource IDs and values before and after refresh and check the planned actions.

Keep [`for_each` keys](https://developer.hashicorp.com/terraform/language/meta-arguments/for_each) public, stable and known during planning. Use ordinary identifiers for `count` and conditional instance selection too. If your old keys were sensitive URLs, plan address moves to public keys separately. Avoid removing sensitivity from a whole object to force evaluation.

```hcl
variable "site_ids" {
  type = map(number)
}

data "laravelforge_site_deploy_hook" "by_site" {
  for_each     = var.site_ids
  organization = "example"
  server_id    = 100
  site_id      = each.value
}

output "deploy_urls" {
  value     = { for key, hook in data.laravelforge_site_deploy_hook.by_site : key => hook.url }
  sensitive = true
}
```

Sensitive values remain in plans and state. Protect the backend, plan files, JSON output and historical versions. The single `site_composer_credential.password` and `site_npm_credential.token` data source attributes still store returned values. Their collection counterparts always omit these fields. The `site_environment` data source reads the complete file.

For compatibility, the individual `scheduled_job`, `site_scheduled_job`, `server_background_process`, `daemon` and `worker` lookups still expose `command` as ordinary text. The same applies to `forge_recipe.script`. Avoid credentials in commands and scripts. Collections with `include_sensitive` omit operational contents by default. The `site` and `org_site_lookup` data sources require an explicit opt-in for deployment scripts, deployment URLs and healthcheck URLs.

## Write-only inputs

Use [OpenTofu 1.11 or later](https://opentofu.org/docs/language/ephemerality/write-only-attributes/) or [Terraform 1.11 or later](https://developer.hashicorp.com/terraform/language/manage-sensitive-data) for write-only arguments. Supply secrets through an ephemeral variable or another ephemeral source. Keep a positive, ordinary revision number in configuration and increment it when the secret changes. Composer and npm credentials also need a new revision for other in-place changes, as described below. Forge cannot prove the value on refresh. Changing only a write-only value cannot trigger a plan. A saved plan records the revision, not the secret, so the provider sends the value supplied at apply. Do not rely on `ignore_changes` for a write-only argument itself.

```hcl
variable "npm_token" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "laravelforge_site_npm_credential" "packages" {
  organization     = "example"
  server_id        = 100
  site_id          = 200
  registry         = "registry.npmjs.org"
  token_wo         = var.npm_token
  token_wo_version = 1
}
```

Use one representation per secret. Remove the stored argument when adding its write-only equivalent. Rotation and replacement depend on the operation.

| Resource                                             | Inputs and behavior                                                                                                                                                                                                                                            |
| ---------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `database`                                           | `password_wo` is used only when creating the initial `user`. It has no revision. Switching clears the current stored input without recreating the database or rotating the password.                                                                           |
| `database_user`                                      | `password_wo` and `password_wo_version` rotate the user password in place. Supply the complete `database_ids` set when rotating.                                                                                                                               |
| `database_password`                                  | `password_wo` and `password_wo_version` synchronize the password **stored by Forge** after you change it on the server. No database account is modified.                                                                                                       |
| `org_storage_provider`                               | Supply `access_key_wo` and `secret_key_wo` together with `credentials_wo_version`. Only a planned revision change sends the keys. A key-only update can confirm acceptance only.                                                                               |
| `security_rule`                                      | Each `credentials` entry has a `username`, write-only `password` and optional `password_version`. Supply a password for every new username. Increment its revision to rotate. Usernames and revisions can be stored in state.                                  |
| `server_background_process` and its aliases          | Use `config_wo` with `config_wo_version`. Removing a previously managed Supervisor configuration replaces the process to restore defaults.                                                                                                                     |
| `site`                                               | `private_deploy_key_wo` and `statamic_super_user_password_wo` each use a matching `_wo_version` argument. Changing an established revision replaces the site.                                                                                                  |
| `site_git`                                           | Pair `per_account_public_key` with `per_account_private_key_wo` and `per_account_private_key_wo_version`. A planned change to the public key or revision sends both keys. The private key and selected connection ID cannot be read back.                      |
| `site_composer_credential` and `site_npm_credential` | Use `password_wo` or `token_wo` with its `_wo_version`. Switching updates the credential in place. Forge requires the secret on every update, so increment the revision for `username` or `scopes` changes too, even when reusing the secret.                  |
| `site_environment`                                   | Use `environment_wo` and `encryption_key_wo` with independent matching versions. Migrating identical values avoids a write. Changing another option requires sending the entire file. A newer remote file blocks an overwrite until the file revision changes. |
| `site_laravel_maintenance`                           | `secret_wo` and `secret_wo_version` change the bypass secret by replacing the integration.                                                                                                                                                                     |
| `ssl_certificate`                                    | `existing_certificate_wo` contains `key` and `certificate`. The first `existing_certificate_wo_version` adopts existing material on import or migration. A later revision replaces the certificate.                                                            |

Review old state retention separately. Switching an input cannot remove it from an earlier snapshot.

### Composer and npm revisions

Without a revision change in the plan, the provider stops an in-place write of a credential that uses a write-only secret. The plan shows a warning when a `username` or `scopes` change keeps the same revision, because the CLI can still turn the change into a replacement. Creating or replacing a credential, and changes that Forge already has, are not affected.

- Set the first positive revision after an import or when switching from `password` or `token`. That writes the credential once.
- Do not list the revision in `ignore_changes`. The configured and planned revisions must match.
- An npm rotation with omitted `scopes` keeps the scopes that Forge currently reports. Use an explicit empty set to request clearing them.
- The legacy `password` and `token` arguments have no revision. The provider sends the planned value, which remains in state. State imported or carried over from 0.3.1 may contain a masked Composer password, because 0.3.1 replaced it with Forge's response on every refresh, not only on import. Before changing its `username`, supply the intended password or switch to `password_wo`.

## Resource addresses and imports

Existing aliases remain registered. Change the resource declaration and references together and add a [moved block](https://developer.hashicorp.com/terraform/language/modules/develop/refactoring). Use the matching old address for each object.

```hcl
moved {
  from = laravelforge_worker.queue
  to   = laravelforge_server_background_process.queue
}

moved {
  from = laravelforge_daemon.scheduler
  to   = laravelforge_server_background_process.scheduler
}

moved {
  from = laravelforge_org_server_credential.shared
  to   = laravelforge_org_team_server_credential_share.shared
}
```

- `daemon` also moves to `server_background_process`. Preserve its effective process name, count and directory. Review arguments omitted by Forge, including the association to a site, timing settings and Supervisor configuration.
- The deprecated **resource** `org_server_credential` shares an existing credential with a team. Migrate the binding to `org_team_server_credential_share` as shown above. The **data source** `org_server_credential` looks up the credential itself and replaces the deprecated `credential` lookup. Rename data source references directly. The `daemon` and `worker` data source aliases can likewise be replaced by `server_background_process`.
- If the CLI cannot move between types, first record the import ID. Under a state lock, remove only the old state address, then import the same object at the new address before applying. Do not destroy the live object or keep two owners. The import forms are `organization/server_id/background_process_id` and `organization/team_id/credential_id`.
- Use `server_ssh_key.user` in place of `username`. Both still report the same user. A public key is required on creation or replacement. Forge cannot recover the public key for an imported installation.
- Numeric IDs must be positive. Use raw organization slugs and IDs without URL encoding. A credential import takes the entire repository or registry after `organization/server_id/site_id/`, including an optional path. See the [resource examples](examples/resources/) for import commands.

## Certificates

The [SSL resource](docs/resources/ssl_certificate.md) upgrades prior state automatically. The ordinary import remains `organization/server_id/site_id/domain_id/certificate_id`. Keep the old HCL for the first refresh. With `-refresh=false` a CLI can report a one-time sensitivity change for the same certificate. That metadata change alone does not issue a certificate.

| Previous arguments                                                      | Current form                                                                                                                               |
| ----------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------ |
| `type = "new"`                                                          | `type = "letsencrypt"` unless CSR subject fields were supplied, in which case use `type = "csr"`.                                          |
| `domain`, `country`, `state`, `city`, `organization_name`, `department` | Place the same values in `csr`. Rename `organization_name` to `organization` inside the object. Add `sans` only when changing the request. |
| `key`, `certificate`                                                    | Under `type = "existing"` supply an `existing_certificate` object, or adopt the write-only pair described above.                           |
| `certificate_id` as the clone source                                    | Under `type = "clone"` use `clone = { certificate_id = source_id }`.                                                                       |
| Computed `existing`                                                     | Use the reported certificate type. For the domain name, use `laravelforge_site_domain`.                                                    |

Do not mix legacy and nested issuance arguments. A legacy CSR refresh may have left an empty domain. The provider treats that sentinel as absent and can recover the configured subject without reissuing. A first declaration of creation inputs unavailable on import generally records a local baseline. Changing a recorded request replaces the certificate. Changing `enable` alone switches activation in place. Only one certificate can be active per domain. DNS verification or external CSR signing may require another apply after installation.

Forge reports the installed certificate type but omits the clone source. If that source is known when importing, append `/clone/source_certificate_id`. For an existing import with an unknown origin, declare the installed target and the source separately. The following example retains installed certificate 400 and records source certificate 350.

```hcl
resource "laravelforge_ssl_certificate" "app" {
  organization = "example"
  server_id    = 100
  site_id      = 200
  domain_id    = 300
  type         = "clone"

  clone = { certificate_id = 350 }
  clone_transition = {
    action         = "adopt"
    certificate_id = 400
  }
}
```

Use `action = "replace"` only to request a new clone deliberately. Remove `clone_transition` after applying the decision and before changing the source. Never use `adopt` to suppress a planned replacement for another domain or certificate.

## Settings with shared ownership

### Saved plans and ignored changes

Updates follow the final plan, including values retained by `ignore_changes`. For many readable settings, the provider now also compares Forge with the plan before writing. It stops on a conflict, where 0.3.1 could overwrite a newer change unnoticed. After upgrading, discard old saved plans and create new ones with refresh enabled. If an update reports a conflict, inspect the object in Forge and review a new plan.

- Forge does not report database grants, security rule usernames or PHP memory limits. An empty follow-up plan cannot confirm them. Check them directly in Forge.
- `site_git`, `org_storage_provider`, `org_team_member` and the PHP settings, default versions and configuration files do not check for later changes in Forge before writing. Create a fresh plan right before applying changes to them.
- Reads and writes are separate requests. A change made between them can still be overwritten, so avoid concurrent edits during an apply.
- An ignored `organization`, `server_id` or `site_id` keeps the update on the original object. To move it, remove the lifecycle rule and review the replacement.

### Servers and sites

- New or replacement servers need `ubuntu_version` and the provisioning object matching `cloud_provider`. Forge currently accepts `24.04` and `26.04`. Old installations remain readable. The first declaration of provisioning options omitted by Forge establishes a local baseline. Later changes can replace the server. `add_key_to_source_control` defaults to false in this provider. Enable it explicitly to add a key to another service.
- `preserve_at_provider` is unsupported for custom servers and Laravel VPS. Deleting a Laravel VPS destroys its infrastructure. `server_archive` manages archive membership for eligible existing servers. Archiving revokes Forge access and leaves provider billing in place. Follow the [reconnection steps](https://laravel.com/forge/docs/servers/the-basics#unarchiving-servers) before removing the archive resource.
- A site needs a name at creation. Site type, PHP, directories, branch, push-to-deploy and release retention can change in place. The update API receives `root_path` for `root_directory`, `directory` for `web_directory` and `repository_branch` for `branch`. Retention uses the documented numeric range of 1–100. The schema also permits a string without defining a supported policy name. No policy names are inferred.
- Choose one owner for Git settings, either `site` or `site_git`. A Git switch applies to an existing repository. [Forge requires recreating a site](https://laravel.com/forge/docs/sites/the-basics) to connect its first repository. Specify `source_control_provider_id` when selecting among accounts. Supply a complete key pair for [custom deploy keys](https://laravel.com/forge/docs/sites/repository-access). Avoid embedded credentials in repository URLs.
- Manage push-to-deploy either through `site.push_to_deploy` or through `site_push_to_deploy`. Removing `site_git` leaves Git attached. A `site_deploy_hook` reads the current URL. Setting or changing `rotation_version` invalidates the previous URL. Imported healthchecks retain their endpoint on removal unless `clear_on_destroy` is enabled. Explicitly configured endpoints default to clearing on destroy.
- A `load_balancer_site` owns the site itself. `site_load_balancing` manages nodes on an existing site and leaves it intact when removed. Choose one node owner. Import an existing configuration before updating it. Forge does not return the method or keepalive limit. A PUT includes the planned method and any known planned limit, even if carried forward from state. Keep them explicit in HCL. Forge does not document what happens when the PUT omits the limit.
- Each node PUT replaces the list. An omitted `balancing` list normally preserves the latest nodes. For a known list, including one retained by `ignore_changes`, the provider checks the live nodes against the saved plan before updating. When ignoring a field by list index, specify the backend port and keep the same backend at that index. Review conflicts in a fresh plan with refresh enabled. Changes between the check and the PUT can still be overwritten.
- If Forge accepts a node PUT but confirmation fails, the change may already be in effect. A lost connection during the PUT or an unreadable response can also leave the outcome uncertain. Check the nodes in Forge and run a fresh plan with refresh enabled before applying again.
- `site` sends only planned changes. Deploy keys and passwords used for creation stay out of updates and state. A Git switch can already have succeeded when a later site update stops.
- `site_deploy_script` compares the current script with the plan before changing `auto_source` or the contents. `site_environment` needs the current file for option or key changes. If the file differs from Forge, reconcile it or increment `environment_wo_version` deliberately. Rotate the key separately with `encryption_key_wo_version`.
- A `server` update stays limited to planned changes. Omit `tags` to leave them unmanaged. Use an explicit empty set to request their removal.
- `site_domain.primary` uses the primary-domain action. Opt into `update_wordpress_urls` only when you intend to change the WordPress addresses. The `redirect_rule_order` resource joins redirect IDs to the ordered CSV export. Use distinct source, destination and type combinations. Removal leaves the rules intact.

### Databases, roles and teams

- `database.user`, its initial password and `backup_configuration_ids` are creation inputs. Use `database_user` to manage users and `server_backup_configuration.database_ids` to manage backup membership later. A recorded `database_user.read_only` setting cannot be modified through the API. Provision a separate user to change access safely.
- Forge omits database user grants on read. When rotating the user password, provide the complete `database_ids` set. An explicit `database_ids = []` requests removal of every assignment and can interrupt access, but the API does not guarantee complete revocation. After applying, check the actual assignments directly in Forge, including any databases the user should no longer access. Omitting grants without rotating the password stops managing them. No update reuses the previous password implicitly.
- To edit a `security_rule` imported or carried over from 0.3.1, supply the complete username list with passwords. Forge omits the list on read and 0.3.1 did not record it, even for rules it created. Without it, a change such as renaming the rule stops in the plan with **Missing credentials**. Every new or renamed username needs a password. Reordering entries does not rotate passwords.
- Automatic backups preserve newly discovered databases. To disable `include_new_databases`, first include all `effective_database_ids` in `database_ids`. Remove unwanted members in a later apply. Keep at least one database. If an import has no previous assignments, list every current database before removing any. The [backup documentation](https://laravel.com/forge/docs/resources/database-backups) permits minute precision, while the OpenAPI update contract lists only whole and half hours. Select a supported time or custom cron before editing a schedule at another minute. The provider never rounds it.
- A PUT may need the current effective bucket and directory. Review inherited storage settings carefully because resending them can pin an override. Specify the desired destination explicitly when switching storage providers. For `org_storage_provider`, omit `bucket` or `directory` to keep the default, or set it to `""` to clear it. Removing its key arguments stops tracking the keys without revoking them.
- `team.users` is authoritative. An empty set requests removing everyone. Omit it for individual `org_team_member` assignments or invitations. `team.invites` and `recipe.team_id` are creation-only. Use `org_team_invite` and `org_team_recipe_share` for later changes. Omitting the initial values stops tracking them locally.
- Configure all desired `org_role.permissions`, including mandatory permissions Forge retains. The API does not expose the role description. Team and role updates reread assignments and stop on incomplete or conflicting data. Sparse membership responses may omit the role. A missing relationship preserves the last managed role, while an explicit null confirms removal. Avoid concurrent changes between the read and PUT because Forge documents no conditional write here.

### PHP settings, processes and jobs

- Install PHP with `server_php_version`. Selecting a default on installation or enabling a default flag uses the CLI or site default setting. Turning the flag off cannot select another version. Manage ongoing defaults with `server_php_cli_version` and `server_php_site_version`. A patch upgrade is a separate manual action.
- `server_php_max_execution_time` and `server_php_max_upload_size` send only configured settings that change in the plan. Omitting an optional input leaves the server value in place.
- Set `memory_limit` through one PHP settings resource. Forge has no dedicated memory-limit read endpoint. Give each setting one owner, particularly OPcache. PHP configuration files, Nginx files, environment contents and deployment scripts remain on the server when their management ends.
- `server_background_process.running` uses only start and stop. A new process may run briefly before stopping. Forge omits Supervisor configuration and some creation inputs on reads. Keep those values in HCL. Avoid an independent process owner for a job created by a site integration.
- `scheduled_job` and `site_scheduled_job` use different endpoint scopes. A preset schedule ignores a legacy `cron` value. Use `frequency = "custom"` to manage the expression. Forge omits heartbeat creation settings. Append `/false`, `/true` or `/true/grace_period` to an import ID when known. Do not duplicate the Laravel Scheduler integration.
- Inertia lacks a disable endpoint. Removing `site_inertia` leaves it enabled. Other managed integrations disable on removal. For Octane and Laravel maintenance, an optional import suffix records the original server implementation or HTTP status code respectively.

## Reading the Forge contract

The provider uses the [organization-scoped Forge API](https://laravel.com/forge/docs/api-reference/introduction). The [legacy API](https://forge.laravel.com/api-documentation) is deprecated. Supply only the trusted base URL in `endpoint` or `FORGE_ENDPOINT`. Omit the API path, credentials, query and fragment. An unknown endpoint is now rejected to avoid falling back to the default host. Earlier imports continue to use their existing organization and numeric IDs.

The [Forge changelog](https://laravel.com/forge/docs/changelog) covers both dashboard changes and public API updates. The provider follows the published fields for activity feeds, source control connections, PHP settings, backups, site certificates, redirect order and WordPress primary-domain changes. It exposes PHP patch metadata, server readiness and event data. The current schema supplies neither a PHP security-advisory flag nor a server-handle write field. Notification preferences, patch upgrades, key regeneration and manual deployment or restore actions remain outside the managed lifecycle.

A list can span [cursor pages](https://laravel.com/forge/docs/api-reference/pagination). An individual lookup may use an additional documented list to resolve [relationships](https://laravel.com/forge/docs/api-reference/relationships) by exact ID. In particular, server deployment history covers recent entries only. Missing linkage and links-only responses leave optional values unknown to the provider. An explicit empty array confirms an empty collection. A denied optional lookup preserves the primary object. A denied primary read or an unverifiable scope required for a write stops the operation.

The [OpenAPI document](https://forge.laravel.com/api/docs.openapi) lists different scopes in `security.oauth2` and `x-permissions` for 18 operations, including Nginx reads, deployment keys, webhooks, VPCs, scheduler changes and team server shares. The [inventory](API-COVERAGE.md) records each discrepancy. Forge does not explain which entry takes precedence. An empty list gives no assurance of public access. If Forge returns 403, check the operation, organization membership and existing token permissions. The provider never requests broader access automatically.
