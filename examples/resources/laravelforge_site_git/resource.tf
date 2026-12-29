# The site must already have a Git repository. Use a single owner for branch changes.
resource "laravelforge_site_git" "example" {
  organization               = "example"
  server_id                  = 100
  site_id                    = 200
  source_control_provider    = "github"
  source_control_provider_id = 3
  repository                 = "example/app"
  branch                     = "main"
}
