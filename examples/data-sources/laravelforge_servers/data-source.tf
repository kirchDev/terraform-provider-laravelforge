data "laravelforge_servers" "example" {
  organization = "example"
  filters      = { region = "eu-west-1" }
  include      = ["tags", "phpVersions"]
  sort         = ["name"]
  page_size    = 50
}
