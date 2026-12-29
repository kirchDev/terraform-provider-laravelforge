variable "server_log_key" {
  type = string
}

# Use the key for the desired log on this server.
data "laravelforge_server_log" "example" {
  organization = "example"
  server_id    = 100
  key          = var.server_log_key
}
