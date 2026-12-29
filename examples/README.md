# Laravel Forge examples

Each resource or data source snippet stands alone. Combine [the provider declaration](provider/provider.tf) with one snippet, pin a release that supports it, then replace the organization, resource IDs, hostnames and other sample values. Some features on this branch require a newer release than v0.3.1.

Use `FORGE_TOKEN` for authentication. Start with a read-only [current user lookup](data-sources/laravelforge_current_user/data-source.tf) or [a list of servers](data-sources/laravelforge_servers/data-source.tf). Review the [permissions and endpoint inventory](../API-COVERAGE.md). The [migration guide](../MIGRATION.md) covers write-only inputs, aliases and which resources own each setting.

## Before planning changes

- Read the resource's generated documentation and compare it with your existing configuration. Examples may manage the same setting through different resources. Choose a single owner.
- Provide every member of an authoritative list or set, including existing members you want to keep. Configuration files and scripts replace the entire value. Validate them before applying.
- Use OpenTofu or Terraform 1.11 or later for write-only arguments. Pass secrets through ephemeral variables and increment the corresponding revision when rotating them. Keep secrets out of version control. Sensitive values without write-only handling still enter state.
- Run `tofu init`, `tofu validate` and `tofu plan` in the directory containing your chosen configuration. Use `terraform` for Terraform. Inspect the complete plan before making changes. Creating servers can incur costs and removing resources can destroy infrastructure.

## Importing existing objects

Each resource directory includes a sample `import.sh` command. Substitute the actual resource address and import ID first. OpenTofu users can replace `terraform` with `tofu`. Check the resource documentation for optional suffixes and values Forge cannot recover on import. Back up state and inspect the next plan before applying.

The repository tests parse the sample commands and exercise the provider import protocol without executing the shell scripts.
