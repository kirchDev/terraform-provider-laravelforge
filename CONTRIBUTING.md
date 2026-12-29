# Contributing to terraform-provider-laravelforge

Thanks for taking the time to contribute! 🛠️ This document covers what you need to get a PR landed.

## Code of Conduct

This project follows the [Contributor Covenant Code of Conduct](CODE_OF_CONDUCT.md). By participating, you agree to uphold it.

## Reporting issues

- **Bugs**: open a [Bug report](https://github.com/kirchDev/terraform-provider-laravelforge/issues/new?template=bug_report.yml) with a minimal reproduction if at all possible.
- **Feature requests**: open a [Feature request](https://github.com/kirchDev/terraform-provider-laravelforge/issues/new?template=feature_request.yml).
- **Questions & ideas, or something that might be a bug**: start in the [Discord forum](https://discord.kirch.dev/) — that's where the low-friction, unconfirmed stuff lives.
- **Security vulnerabilities**: **do not** open a public issue. Follow [SECURITY.md](SECURITY.md).

## Development setup

Use Go 1.27 with the `go1.27.5` toolchain from [go.mod](go.mod), golangci-lint 2.15.0 and govulncheck. Install Node 24 and the pnpm version pinned in [package.json](package.json). The mock acceptance suite needs an installed OpenTofu or Terraform CLI. Use version 1.11 or later for write-only arguments.

```bash
git clone https://github.com/kirchDev/terraform-provider-laravelforge.git
cd terraform-provider-laravelforge
git switch dev
pnpm install --frozen-lockfile
make build
```

## Running the suite

Set the CLI path before running any Go tests so the test harness can use the installed binary. The tests use local HTTP mocks. Leave `FORGE_TOKEN` and `FORGE_ENDPOINT` unset.

```bash
export TF_ACC_TERRAFORM_PATH="$(command -v tofu)"
export TF_ACC_PROVIDER_HOST=registry.opentofu.org

make build vet lint test testacc
go test -race ./...
make vuln
pnpm check
```

For Terraform, set `TF_ACC_TERRAFORM_PATH` to `"$(command -v terraform)"` and use `registry.terraform.io` for `TF_ACC_PROVIDER_HOST`. Run `gofmt -s -l .` and `tofu fmt -check -recursive examples` to check formatting. See the [Go and project checks](.github/workflows/ci.yml) and [GNUmakefile](GNUmakefile) for details.

## Reviewing the Forge API

The [OpenAPI document](https://forge.laravel.com/api/docs.openapi) is public. Download a local copy to the ignored path below. The generator and snapshot tests read that file without making API calls.

```bash
curl --fail --location --output .forge-openapi.json https://forge.laravel.com/api/docs.openapi
go run ./internal/apigen -spec .forge-openapi.json
FORGE_OPENAPI="$PWD/.forge-openapi.json" go test ./internal/apigen
```

Review the [operation inventory](API-COVERAGE.md), the [collection metadata](internal/provider/collections_gen.go) and the [Forge changelog](https://laravel.com/forge/docs/changelog) together. The generator rejects unclassified operations, removed mappings and unknown collection shapes. Review changed request fields, aliases, nullable values, scopes and deprecations against the implementation. A successful generation alone does not verify server behavior.

Keep [operation mappings](internal/apigen/operations.go) in sync with provider registrations. Include HTTP tests for request bodies, response identity, asynchronous completion and access errors. Check updates, imports and compatibility with prior state. Never add a real Forge token or run a provisioning action to test a pull request.

## Rendering documentation

Edit schema descriptions and the [examples](examples/). Then run `make docs` and include the generated pages in your change. The [documentation script](scripts/gen-docs.sh) builds the provider locally, loads it with a temporary CLI override and passes its schema to tfplugindocs. It needs `jq` and downloads the pinned documentation tool with Go. Override `TFPLUGINDOCS_VERSION` only to test another release. Generation does not query a Forge account.

## Branching & PRs

1. Branch from `dev` and open a pull request back to `dev`. Sign commits and use [Conventional Commits](https://www.conventionalcommits.org/), such as `feat(site): add Git configuration` or `fix(client): handle rate limits`. Mark breaking changes with `!` or a `BREAKING CHANGE:` footer.
2. Keep the change focused, include tests and update user documentation. Review the [PR template](.github/pull_request_template.md).
3. Leave the version and `CHANGELOG.md` to [bumpthis](bumpthis.toml). The [release-owned files check](.github/workflows/release-owned-files.yml) protects these files. Promotion from `dev` to `main` uses a separate reviewed PR and a merge commit. The [release workflow](.github/workflows/release.yml) runs on `main`.

## Style & quality gates

Husky runs the following on `git commit`:

- **JS / JSON / YAML / MD** → `oxlint` + `oxfmt`

If a hook fails, fix the issue and commit again. **Don't `--no-verify`** unless I explicitly ask.

> [!TIP]
> Run `pnpm check:fix` before opening a PR — saves a CI cycle.

## License

By contributing, you agree that your contributions will be licensed under the [MIT License](LICENSE).
