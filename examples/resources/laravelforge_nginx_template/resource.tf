variable "nginx_template_content" {
  type      = string
  sensitive = true
}

resource "laravelforge_nginx_template" "example" {
  organization = "example"
  server_id    = 100
  name         = "Application"
  content      = var.nginx_template_content
}
