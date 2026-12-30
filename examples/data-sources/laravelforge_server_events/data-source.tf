data "laravelforge_server_events" "example" {
  organization = "example"
  server_id    = 100
  include      = ["initiator", "site"]
  sort         = ["-created_at"]
}
