data "laravelforge_org_sites" "example" {
  organization = "example"
  filters      = { name = "app.example.com" }
  include      = ["server", "tags"]
}
