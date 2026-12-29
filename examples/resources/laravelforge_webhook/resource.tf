variable "webhook_url" {
  type      = string
  sensitive = true
}

# The URL is sensitive and will be stored in state.
resource "laravelforge_webhook" "example" {
  organization = "example"
  server_id    = 100
  site_id      = 200
  url          = var.webhook_url
}
