resource "laravelforge_site" "example" {
  organization               = "example"
  server_id                  = 100
  name                       = "app.example.com"
  type                       = "laravel"
  web_directory              = "/public"
  php_version                = "php86"
  repository                 = "example/app"
  branch                     = "main"
  source_control_provider    = "github"
  source_control_provider_id = 3
  push_to_deploy             = false
  deployment_retention       = 5
}
