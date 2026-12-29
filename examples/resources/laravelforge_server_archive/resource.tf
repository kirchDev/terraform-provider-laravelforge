# The server keeps running and can still incur charges. Reconnect SSH after restoring it.
resource "laravelforge_server_archive" "example" {
  organization = "example"
  server_id    = 100
}
