data "laravelforge_server_background_process_log" "example" {
  organization          = "example"
  server_id             = 100
  background_process_id = 400
}
