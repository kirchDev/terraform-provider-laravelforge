data "laravelforge_site_deployment_log" "example" {
  organization  = "example"
  server_id     = 100
  site_id       = 200
  deployment_id = 400
}
