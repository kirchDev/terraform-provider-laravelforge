variable "site_npm_credential_token" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "laravelforge_site_npm_credential" "example" {
  organization     = "example"
  server_id        = 100
  site_id          = 200
  registry         = "registry.npmjs.org"
  token_wo         = var.site_npm_credential_token
  token_wo_version = 1
}
