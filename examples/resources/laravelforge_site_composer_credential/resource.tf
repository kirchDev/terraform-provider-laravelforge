variable "site_composer_credential_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "laravelforge_site_composer_credential" "example" {
  organization        = "example"
  server_id           = 100
  site_id             = 200
  repository          = "repo.example.com"
  username            = "deploy"
  password_wo         = var.site_composer_credential_password
  password_wo_version = 1
}
