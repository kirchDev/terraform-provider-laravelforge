# Changelog

# 0.4.0 (2026-12-29)

## ⚠ BREAKING CHANGES

- **provider:** expand Forge API coverage and protect sensitive state (#74, [9db04a2](https://github.com/kirchdev/terraform-provider-laravelforge/commit/9db04a22af32d8b329939331f197f11e62aafedc))

## [0.3.1](https://github.com/kirchDev/terraform-provider-laravelforge/compare/v0.3.0...v0.3.1) (2026-10-12)


### Bug Fixes

* **deps:** move to go 1.27 ([d4b384e](https://github.com/kirchDev/terraform-provider-laravelforge/commit/d4b384e556676a3cf83c8804bfd9ecf8a61812bc))

## [0.3.0](https://github.com/kirchDev/terraform-provider-laravelforge/compare/v0.2.0...v0.3.0) (2026-10-12)


### ⚠ BREAKING CHANGES

* move to pnpm 12
* this repository now requires pnpm 12.

### Features

* **ci:** call the central workflow bodies instead of copying them ([13422b2](https://github.com/kirchDev/terraform-provider-laravelforge/commit/13422b2f93ce73a5008fcc24542fbc5b834e1aef))


### Bug Fixes

* **ci:** let the queue PR body wrap itself ([ffccb03](https://github.com/kirchDev/terraform-provider-laravelforge/commit/ffccb03b13ca016838e8f76792cd312c8ca07e1d))
* **ci:** pin the workflow bodies to v0.2.0 and drop paths-ignore ([a095134](https://github.com/kirchDev/terraform-provider-laravelforge/commit/a095134c35dd267585db878bd4ee839e5fde69c4))
* **ci:** pin the workflow bodies to v0.5.0 ([89caa21](https://github.com/kirchDev/terraform-provider-laravelforge/commit/89caa21715bbd648e256f724a9f014fc12e15165))
* **ci:** pin the workflow bodies to v0.7.0 ([a21ad03](https://github.com/kirchDev/terraform-provider-laravelforge/commit/a21ad03caf68949bf7681014d6c50c95f11617c1))
* **ci:** read the Queue App PEM from this owner's own -ci mirror ([8e04f5c](https://github.com/kirchDev/terraform-provider-laravelforge/commit/8e04f5c9d295b2c693d5989d946f2a72d35abf6d))
* **client:** check the response body close the linter flagged ([23bef42](https://github.com/kirchDev/terraform-provider-laravelforge/commit/23bef425c001d2ad0c71777195f25b5974e4b1cc))
* **config:** correct the codex policy match examples ([6af7bee](https://github.com/kirchDev/terraform-provider-laravelforge/commit/6af7bee6997889079c4fbbe2f44379d3e5bd5dd7))
* **deps:** move to go 1.26 and close 26 reachable vulnerabilities ([ef524df](https://github.com/kirchDev/terraform-provider-laravelforge/commit/ef524df5c7e385b1bcfc8b4c9702709aef284829))


### Reverts

* go back to pnpm 11.25.0 ([3a33970](https://github.com/kirchDev/terraform-provider-laravelforge/commit/3a3397079f6a446a89d0ad5860de1f268fa42cdc))


### Miscellaneous Chores

* move to pnpm 12 ([83af692](https://github.com/kirchDev/terraform-provider-laravelforge/commit/83af692959cecc5c4cb7da7ad62da74b3bb1a2c2))
* move to pnpm 12 ([7afabee](https://github.com/kirchDev/terraform-provider-laravelforge/commit/7afabee2c4a451fbffe3ed028291d0d27da1610d))

## [0.2.0](https://github.com/kirchDev/terraform-provider-laravelforge/compare/v0.1.0...v0.2.0) (2026-07-26)


### Features

* route questions, ideas and possible bugs to the Discord forum ([1fd53ec](https://github.com/kirchDev/terraform-provider-laravelforge/commit/1fd53ec96caff23b0e48134d8820da4082ac2cd8))


### Bug Fixes

* align dependabot labels to the stack: convention ([3b8b664](https://github.com/kirchDev/terraform-provider-laravelforge/commit/3b8b6647263b07fc9b02de74fbe3d199a2ef016c))
* align issue-template labels with the label catalog ([a3ffe21](https://github.com/kirchDev/terraform-provider-laravelforge/commit/a3ffe215eacf7023c4862d60c92e1b70cd8d2296))

## 0.1.0 (2026-06-07)


### Features

* Go provider — full coverage, tests, CI, and signed-release pipeline ([#3](https://github.com/kirchDev/terraform-provider-laravelforge/issues/3)) ([217aa8e](https://github.com/kirchDev/terraform-provider-laravelforge/commit/217aa8e61bebf77e9646097aee26ca6ac7054b33))


### Bug Fixes

* **dependabot:** use area:* labels so Dependabot PRs get labeled ([a47b47a](https://github.com/kirchDev/terraform-provider-laravelforge/commit/a47b47a756799c3fc4d068bc15b1f9e4bab5f758))
* **dependabot:** use area:* labels so Dependabot PRs get labeled ([84ddfea](https://github.com/kirchDev/terraform-provider-laravelforge/commit/84ddfeafdf90c507828cac56e3af086d099e52ee))


### Miscellaneous Chores

* release 0.1.0 ([a2bcf1e](https://github.com/kirchDev/terraform-provider-laravelforge/commit/a2bcf1e2786dca9a64a715500ad2a7a184918f93))

## Changelog

<!-- release-please populates this file from Conventional Commits on the first release. -->
