<div align="center">

# 🏗️ terraform-provider-laravelforge

**Manage [Laravel Forge](https://forge.laravel.com) servers, sites and services with OpenTofu or Terraform**

[![Release](https://img.shields.io/github/v/release/kirchDev/terraform-provider-laravelforge?style=flat-square&label=release&color=10b981)](https://github.com/kirchDev/terraform-provider-laravelforge/releases/latest)
[![OpenTofu Registry](https://img.shields.io/badge/opentofu-kirchdev%2Flaravelforge-FFDA18?style=flat-square&logo=opentofu&logoColor=black)](https://search.opentofu.org/provider/kirchdev/laravelforge/latest)
[![Terraform Registry](https://img.shields.io/badge/terraform-kirchdev%2Flaravelforge-7b42bc?style=flat-square&logo=terraform&logoColor=white)](https://registry.terraform.io/providers/kirchDev/laravelforge/latest)
[![Tests](https://img.shields.io/github/actions/workflow/status/kirchDev/terraform-provider-laravelforge/ci.yml?branch=main&style=flat-square&label=tests)](https://github.com/kirchDev/terraform-provider-laravelforge/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/github/license/kirchDev/terraform-provider-laravelforge?style=flat-square&color=10b981)](LICENSE)

</div>

---

```hcl
resource "laravelforge_site" "app" {
  organization = "your-org"
  server_id    = 123456
  type         = "php"
  name         = "app.example.com"
}
```

That's it. Replace the organization and server ID to declare a PHP site on an existing Forge server.

> [!IMPORTANT]
> **Pre-1.0.** Review the [migration guide](MIGRATION.md) before upgrading. Some existing outputs now carry sensitive values. This branch includes features beyond the last release. Write operations are exercised against offline mocks. Review each plan before applying it to real infrastructure.

## 📦 Install & run

Start with a read-only lookup. The example pins a [released version](https://github.com/kirchDev/terraform-provider-laravelforge/releases/tag/v0.3.1) that supports this lookup. For newer resources, pin the release that contains them.

```hcl
terraform {
  required_providers {
    laravelforge = {
      source  = "kirchdev/laravelforge"
      version = "= 0.3.1"
    }
  }
}

provider "laravelforge" {}

data "laravelforge_current_user" "me" {}
```

Supply a [Forge API token](https://laravel.com/forge/docs/api-reference/introduction) through `FORGE_TOKEN`, then run the following commands. Terraform users can substitute `terraform` for `tofu`.

```bash
tofu init
tofu plan
```

## ✨ Features

- **🏗️ Provision infrastructure** — configure cloud or custom servers, PHP, databases, networking and backup schedules.
- **🚀 Deploy applications** — manage sites, Git settings, release retention, load balancing, background processes and scheduled jobs.
- **🔐 Control access** — manage teams, role assignments, site credentials and domain certificates. Use write-only arguments where supported.
- **🔍 Inspect an estate** — query paginated inventories with supported filters and relationship includes. Read deployment, command and job output without starting work.

## 🗄️ Provider schema

The [API coverage inventory](API-COVERAGE.md) maps each documented Forge operation to its provider pages, permissions and fields. This branch contains [64 resources](docs/resources/) and [148 data sources](docs/data-sources/), including compatibility aliases and 55 collection queries. One-off actions such as restarting a server remain outside the provider.

See [provider configuration](docs/index.md), [examples](examples/) and the [upgrade notes](MIGRATION.md). Protect access to plans and state files. A sensitive attribute is still stored in state.

## 🤝 Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) for the local test suite, API generation and pull request workflow. Use [Conventional Commits](https://www.conventionalcommits.org/).

> [!TIP]
> Run `make build vet lint test testacc` and `pnpm check` before opening a PR. The mock acceptance suite needs an installed CLI and uses a local Forge API double.

## 🛣️ Versioning

[Semantic Versioning](https://semver.org/) via [bumpthis](https://github.com/kirchDev/bumpthis) — see [CHANGELOG.md](CHANGELOG.md).

## 📄 License

[MIT](LICENSE) © [Titus Kirch](https://github.com/TitusKirch/) / [IT-Dienstleistungen Titus Kirch](https://kirch.dev)
