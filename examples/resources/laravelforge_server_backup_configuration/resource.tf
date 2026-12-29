# List all databases the schedule should cover. Use 00 or 30 for the minutes on updates.
resource "laravelforge_server_backup_configuration" "example" {
  organization          = "example"
  server_id             = 100
  name                  = "Nightly"
  storage_provider_id   = 500
  database_ids          = [401]
  frequency             = "daily"
  time                  = "02:30"
  retention             = 7
  include_new_databases = false
}
